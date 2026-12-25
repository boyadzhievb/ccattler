// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package integration

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/agent"
	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/network"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// testNetworkName is used by container integration tests to avoid
// colliding with the "cca-net" network used by the live run-container command.
const testNetworkName = "cca-test-net"

// detectTestContainerCommand returns the container CLI to use for tests,
// checking nerdctl and lima in order. Returns empty string if none found.
func detectTestContainerCommand() string {
	if _, err := exec.LookPath("nerdctl"); err == nil {
		return "nerdctl"
	}
	if _, err := exec.LookPath("lima"); err == nil {
		return "lima"
	}
	return ""
}

// buildTestContainerExecCommand builds an exec.Cmd for the detected container runtime.
func buildTestContainerExecCommand(containerCommand string, args ...string) *exec.Cmd {
	if containerCommand == "lima" {
		limaArgs := append([]string{"nerdctl"}, args...)
		return exec.Command("lima", limaArgs...) //nolint:gosec // test runs container commands
	}
	return exec.Command(containerCommand, args...) //nolint:gosec // test runs container commands
}

// skipIfContainerUnavailable skips the test when nerdctl (or lima nerdctl) is
// not installed or not responding.
func skipIfContainerUnavailable(t *testing.T) string {
	t.Helper()
	containerCommand := detectTestContainerCommand()
	if containerCommand == "" {
		t.Skip("no container runtime found (nerdctl/lima), skipping container integration test")
	}
	infoCommand := buildTestContainerExecCommand(containerCommand, "info")
	if err := infoCommand.Run(); err != nil {
		t.Skipf("%s runtime not responding, skipping container integration test", containerCommand)
	}
	return containerCommand
}

// TestContainerGetsIPAndServesConfigFile is a full end-to-end integration test
// that deploys an nginx container through the CCattler control plane, verifies
// it receives an IP from the cluster network, mounts a custom index.html via
// config file materialization, and confirms the page content via HTTP from a
// curl container on the same network. Requires nerdctl to be installed and
// running; skipped automatically when nerdctl is unavailable.
func TestContainerGetsIPAndServesConfigFile(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container integration test in short mode")
	}
	containerCommand := skipIfContainerUnavailable(t)

	factStore := store.NewMemoryStore()

	ctx, cancel := context.WithCancel(context.Background())

	// Register a single node with sufficient capacity.
	localNodeID := "test-node"
	types.WriteNode(ctx, factStore, types.Node{
		ID: localNodeID, State: types.NodeAlive,
		CapacityCPU: 4000, CapacityMemory: 8192,
		AvailableCPU: 4000, AvailableMemory: 8192,
	})

	// Start controllers.
	instanceController := controllers.NewInstanceController()
	schedulerController := newTestScheduler()
	endpointController := controllers.NewEndpointController()
	failureController := controllers.NewFailureController()
	networkController := controllers.NewNetworkController()

	controllerRunner := controllers.NewRunner(factStore, instanceController,
		schedulerController, endpointController, failureController, networkController)
	controllerRunner.SetDebounce(10 * time.Millisecond)
	startRunner(t, factStore, ctx, cancel, controllerRunner)

	// Create ContainerRuntime with a dedicated test nerdctl network.
	containerRuntime := runtime.NewContainerRuntime()
	if claimError := containerRuntime.ClaimOwner(strings.Repeat("a", 32)); claimError != nil {
		t.Fatal(claimError)
	}
	t.Cleanup(func() { _ = containerRuntime.Close() })
	containerRuntime.SetNetwork(testNetworkName, network.DefaultClusterCIDR)
	t.Cleanup(func() { containerRuntime.StopAll(context.Background()) })

	// Create a network provider for IP allocation.
	simulatorNetworkProvider := network.NewSimulatorNetworkProvider()

	// Create and start the node agent with ContainerRuntime.
	nodeAgent := agent.New(localNodeID, factStore, containerRuntime)
	nodeAgent.SetNetworkProvider(simulatorNetworkProvider)
	nodeAgent.SetInterval(100 * time.Millisecond)
	nodeAgent.SetHeartbeatInterval(100 * time.Millisecond)
	go nodeAgent.Run(ctx)

	// Define the custom HTML content for the nginx index page.
	customPageContent := "<h1>CCattler Config File Test</h1>"

	// Write desired state: nginx with exposed port and custom index.html.
	factStore.Put(ctx, types.KeyDesiredServiceImage("nginx-test"), []byte("nginx:1.28"))
	factStore.Put(ctx, types.KeyDesiredServiceExpose("nginx-test", 80), []byte(""))
	factStore.Put(ctx, types.KeyDesiredServiceConfigFile("nginx-test",
		"/usr/share/nginx/html/index.html"), []byte(customPageContent))
	factStore.Put(ctx, types.KeyEffectiveServiceInstances("nginx-test"), []byte("1"))

	// Wait for the instance to become running with an allocated IP.
	var allocatedInstanceIP string
	waitFor(t, 30*time.Second, "nginx instance running with allocated IP", func() bool {
		allInstances, _ := types.ListInstances(ctx, factStore)
		for _, instance := range allInstances {
			if instance.Service == "nginx-test" && instance.State == types.InstanceRunning &&
				instance.IP != "" && instance.IP != "127.0.0.1" {
				allocatedInstanceIP = instance.IP
				return true
			}
		}
		return false
	})

	t.Logf("nginx container running at IP %s", allocatedInstanceIP)

	// Verify the IP is from the expected cluster subnet.
	if !strings.HasPrefix(allocatedInstanceIP, "10.100.") {
		t.Errorf("expected IP in 10.100.x.y subnet, got %s", allocatedInstanceIP)
	}

	// Give nginx a moment to finish binding port 80 inside the container.
	time.Sleep(2 * time.Second)

	// Verify the custom page content by running a curl container on the same
	// container network. This works on all platforms including macOS where
	// container IPs on bridge networks are not reachable from the host.
	curlTargetURL := fmt.Sprintf("http://%s:80/", allocatedInstanceIP)
	curlCommand := buildTestContainerExecCommand(containerCommand, "run", "--rm",
		"--network", testNetworkName,
		"curlimages/curl:latest",
		"-s", "-f", "--max-time", "5",
		curlTargetURL)
	var curlStdout bytes.Buffer
	var curlStderr bytes.Buffer
	curlCommand.Stdout = &curlStdout
	curlCommand.Stderr = &curlStderr

	if err := curlCommand.Run(); err != nil {
		t.Fatalf("curl to nginx at %s failed: %v\nstderr: %s", curlTargetURL, err, curlStderr.String())
	}

	responseBody := curlStdout.String()
	if !strings.Contains(responseBody, "CCattler Config File Test") {
		t.Errorf("expected custom index.html content in response, got:\n%s", responseBody)
	}

	t.Logf("nginx served custom config file content at %s:80", allocatedInstanceIP)
}
