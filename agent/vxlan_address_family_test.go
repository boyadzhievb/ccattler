// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/network"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// privateNetworkVariable marks the run of a test that already has a network of its own.
const privateNetworkVariable = "CCA_TEST_PRIVATE_NETWORK"

// TestUnusablePeerWithoutIPv4IsSkipped: a peer whose address or subnet is not IPv4 gets no command and is no
// failure; the peers beside it are programmed (F4, spec "One known node cannot be used").
func TestUnusablePeerWithoutIPv4IsSkipped(t *testing.T) {
	commandLog := fakeNetworkCommands(t, 0)
	vxlanReconciler := NewVXLANReconciler(startNodeID, store.NewMemoryStore(), "192.0.2.1", "10.100.0.0/16")
	peers := []peerNodeInfo{
		{nodeID: "b", advertiseAddress: "192.0.2.2", subnetCIDR: "10.100.2.0/24"},
		{nodeID: "c", advertiseAddress: "fd00::3", subnetCIDR: "10.100.3.0/24"},
		{nodeID: "d", advertiseAddress: "::ffff:192.0.2.4", subnetCIDR: "10.100.4.0/24"},
		{nodeID: "e", advertiseAddress: "192.0.2.5", subnetCIDR: "fd00:5::/64"},
		{nodeID: "f", advertiseAddress: "192.0.2.6", subnetCIDR: "10.100.6.0/24"},
	}
	if passError := vxlanReconciler.programPeerRoutes(context.Background(), peers); passError != nil {
		t.Fatal(passError)
	}
	content, readError := os.ReadFile(commandLog) //nolint:gosec // the test's own file
	if readError != nil {
		t.Fatal(readError)
	}
	for _, wanted := range []string{"dst 192.0.2.2", "10.100.2.0/24", "dst 192.0.2.6", "10.100.6.0/24"} {
		if !strings.Contains(string(content), wanted) {
			t.Errorf("no command with %q:\n%s", wanted, content)
		}
	}
	for _, unwanted := range []string{"fd00::3", "10.100.3.", "192.0.2.4", "10.100.4.", "192.0.2.5", "fd00:5"} {
		if strings.Contains(string(content), unwanted) {
			t.Errorf("a command with %q:\n%s", unwanted, content)
		}
	}
}

// TestUnusableOwnAddressStaysAFailure: a node whose own address is not IPv4 cannot reach the others, so
// skipping them must not count as a successful setup.
func TestUnusableOwnAddressStaysAFailure(t *testing.T) {
	fakeNetworkCommands(t, 0)
	vxlanReconciler := NewVXLANReconciler(startNodeID, store.NewMemoryStore(), "fd00::1", "10.100.0.0/16")
	peer := peerNodeInfo{nodeID: "c", advertiseAddress: "fd00::3", subnetCIDR: "10.100.3.0/24"}
	if passError := vxlanReconciler.programPeerRoutes(context.Background(), []peerNodeInfo{peer}); passError == nil {
		t.Error("the setup counts as successful although this node has no IPv4 address")
	}
}

// runInPrivateNetwork runs the calling test again in an unprivileged network namespace with the real ip,
// bridge and iptables. It returns true inside; without such a namespace the test is skipped.
func runInPrivateNetwork(t *testing.T) bool {
	t.Helper()
	if os.Getenv(privateNetworkVariable) != "" {
		return true
	}
	t.Setenv("PATH", os.Getenv("PATH")+":/usr/sbin:/sbin")
	probe := exec.Command("unshare", "-rn", "sh", "-c",
		"ip link add probe0 type vxlan id 1 dstport 4789 && iptables -t nat -N CCA_PROBE && bridge -V")
	if output, probeError := probe.CombinedOutput(); probeError != nil {
		t.Skipf("no unprivileged network namespace with ip, bridge and iptables: %v: %s", probeError, output)
	}
	// -test.run matches a subtest part by part.
	parts := strings.Split(t.Name(), "/")
	for index, part := range parts {
		parts[index] = "^" + regexp.QuoteMeta(part) + "$"
	}
	again := exec.Command("unshare", "-rn", os.Args[0], "-test.run="+strings.Join(parts, "/"), "-test.v") //nolint:gosec // this test binary
	again.Env = append(os.Environ(), privateNetworkVariable+"=1")
	output, runError := again.CombinedOutput()
	if runError != nil {
		t.Errorf("in the private network: %v\n%s", runError, output)
	}
	return false
}

// TestLongNameAndIPv6PeerDoNotHoldInitSteps: with a 63-character service and a node with an IPv6 address the
// network of a node is set up, and the waiting init step runs (F1, F4).
func TestLongNameAndIPv6PeerDoNotHoldInitSteps(t *testing.T) {
	if !runInPrivateNetwork(t) {
		return
	}
	for _, command := range []string{"link add lan0 type dummy", "addr add 192.0.2.1/24 dev lan0", "link set lan0 up"} {
		if output, runError := exec.Command("ip", strings.Fields(command)...).CombinedOutput(); runError != nil { //nolint:gosec // test setup
			t.Fatalf("ip %s: %v: %s", command, runError, output)
		}
	}
	fixture := newStartFixture(t, startShortWait)
	provider := network.NewIptablesDataPlane()
	fixture.nodeAgent.SetDataPlaneProvider(provider)
	fixture.nodeAgent.SetVXLANReconciler(NewVXLANReconciler(startNodeID, fixture.store, "192.0.2.1", "10.100.0.0/16"))
	serviceName := strings.Repeat("s", 63)
	if _, writeError := types.WriteServiceVIP(context.Background(), fixture.store,
		types.ServiceVIP{Service: serviceName, VIP: "10.200.0.1", Port: 80}); writeError != nil {
		t.Fatal(writeError)
	}
	for nodeID, address := range map[string]string{startPeerID: "192.0.2.2", "node-c": "fd00::3"} {
		fixture.put(t, types.KeyLeaseNode(nodeID), strconv.FormatInt(time.Now().Add(time.Hour).UnixMilli(), 10))
		fixture.put(t, types.KeyObservedNodeAddress(nodeID), address)
	}
	fixture.put(t, types.KeyNetworkNodeSubnet(startNodeID), "10.100.1.0/24")
	fixture.put(t, types.KeyNetworkNodeSubnet(startPeerID), "10.100.2.0/24")
	fixture.put(t, types.KeyNetworkNodeSubnet("node-c"), "10.100.3.0/24")
	fixture.put(t, types.KeyObservedInstanceNode("web-remote"), startPeerID)
	fixture.put(t, types.KeyObservedInstanceIP("web-remote"), startRemoteIP)
	fixture.put(t, types.KeyEndpoint(serviceName, "web-remote", 80), startRemoteIP+":80")
	fixture.placeInstance(t, "app-1", "app", "migrate")
	fixture.run(t)

	deadline := time.Now().Add(startTestLimit)
	for !fixture.isRunning("app-1") {
		if time.Now().After(deadline) {
			t.Fatalf("the instance does not run: %s", fixture.read(types.KeyObservedInstanceStatusReason("app-1")))
		}
		<-time.After(startPassInterval)
	}
}
