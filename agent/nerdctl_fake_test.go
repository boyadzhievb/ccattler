// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/types"
)

// fakeNerdctl is the state of runtime/testdata/nerdctl, installed first on the test's PATH. Its containers are
// directories, so they outlive the runtime that started them, as real ones outlive a killed agent.
type fakeNerdctl struct {
	locks string // locks is the directory of the runtimes' owner lock files.
	state string // state holds the containers, the version and the logs.
	added int    // added counts the containers put there by the test, for their IDs.
}

// fakeContainer is one container a test puts into the fake.
type fakeContainer struct {
	name   string   // name is its nerdctl/name label; empty for a nameless container.
	labels []string // labels are "key=value" entries.
	mounts []string // mounts are the mounted host paths.
	native string   // native overrides what the native inspect prints, with %s for the ID.
	broken bool     // broken makes every inspect of it fail.
	// corrupt makes every list that includes it fail, and its inspection names no specification.
	corrupt bool
}

// installFakeNerdctl puts a fake nerdctl 2.4.5 without containers on the PATH; lock files go to a test directory.
func installFakeNerdctl(t *testing.T) *fakeNerdctl {
	t.Helper()
	fake := &fakeNerdctl{state: t.TempDir(), locks: filepath.Join(t.TempDir(), "locks")}
	script, readError := os.ReadFile(filepath.Join("..", "runtime", "testdata", "nerdctl"))
	fake.must(t, readError)
	binaries := t.TempDir()
	fake.must(t, os.WriteFile(filepath.Join(binaries, "nerdctl"), script, 0o700)) //nolint:gosec // an executable
	fake.must(t, os.Mkdir(filepath.Join(fake.state, "c"), 0o700))
	fake.setVersion(t, "v2.4.5")
	t.Setenv("PATH", binaries+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("CCA_FAKE_NERDCTL_STATE", fake.state)
	return fake
}

// setVersion sets what `nerdctl version` prints as the client version.
func (fake *fakeNerdctl) setVersion(t *testing.T, version string) {
	t.Helper()
	fake.must(t, os.WriteFile(filepath.Join(fake.state, "version"), []byte(version+"\n"), 0o600))
}

// add puts a running container there, which no CCattler agent started, and returns its ID.
func (fake *fakeNerdctl) add(t *testing.T, container fakeContainer) string {
	t.Helper()
	fake.added++
	containerID := fmt.Sprintf("%064x", fake.added)
	directory := filepath.Join(fake.state, "c", containerID)
	fake.must(t, os.Mkdir(directory, 0o700))
	files := map[string]string{"name": container.name, "labels": lines(container.labels), "mounts": lines(container.mounts),
		"running": "true\n", "status": "running\n"}
	if container.native != "" {
		files["inspect.json"] = fmt.Sprintf(container.native, containerID)
	}
	if container.broken {
		files["broken"] = ""
	}
	if container.corrupt {
		files["corrupt"] = ""
	}
	for name, content := range files {
		fake.must(t, os.WriteFile(filepath.Join(directory, name), []byte(content), 0o600))
	}
	return containerID
}

// idOf returns the ID of the container with the name, "" without one.
func (fake *fakeNerdctl) idOf(name string) string {
	directories, _ := filepath.Glob(filepath.Join(fake.state, "c", "*"))
	for _, directory := range directories {
		if content, readError := os.ReadFile(filepath.Join(directory, "name")); readError == nil && string(content) == name { //nolint:gosec // the fake's own files
			return filepath.Base(directory)
		}
	}
	return ""
}

// remove takes a container away without a log entry, as an administrator's rm would.
func (fake *fakeNerdctl) remove(t *testing.T, containerID string) {
	t.Helper()
	fake.must(t, os.RemoveAll(filepath.Join(fake.state, "c", containerID)))
}

// breakContainer makes every inspect of the container fail.
func (fake *fakeNerdctl) breakContainer(t *testing.T, containerID string) {
	t.Helper()
	fake.must(t, os.WriteFile(filepath.Join(fake.state, "c", containerID, "broken"), nil, 0o600))
}

// exit ends the container's process; the container stays.
func (fake *fakeNerdctl) exit(t *testing.T, containerID string) {
	t.Helper()
	fake.must(t, os.WriteFile(filepath.Join(fake.state, "c", containerID, "running"), []byte("false\n"), 0o600))
	fake.must(t, os.WriteFile(filepath.Join(fake.state, "c", containerID, "status"), []byte("stopped\n"), 0o600))
}

// exists reports whether the container is still there.
func (fake *fakeNerdctl) exists(containerID string) bool {
	_, statError := os.Stat(filepath.Join(fake.state, "c", containerID))
	return statError == nil
}

// names lists the container names, sorted.
func (fake *fakeNerdctl) names() []string {
	directories, _ := filepath.Glob(filepath.Join(fake.state, "c", "*"))
	var names []string
	for _, directory := range directories {
		content, _ := os.ReadFile(filepath.Join(directory, "name")) //nolint:gosec // the fake's own files
		names = append(names, string(content))
	}
	slices.Sort(names)
	return names
}

// log returns the runs, execs, stops and removals in order, such as "stop web-1".
func (fake *fakeNerdctl) log() []string {
	return fake.readLines("log")
}

// gracePeriods returns the -t values of the stops in order.
func (fake *fakeNerdctl) gracePeriods() []string {
	return fake.readLines("graces")
}

// readLines returns the lines of one of the fake's files.
func (fake *fakeNerdctl) readLines(name string) []string {
	content, _ := os.ReadFile(filepath.Join(fake.state, name)) //nolint:gosec // the fake's own files
	return strings.FieldsFunc(string(content), func(character rune) bool { return character == '\n' })
}

// must fails the test on an error of the fake's own files.
func (fake *fakeNerdctl) must(t *testing.T, fileError error) {
	t.Helper()
	if fileError != nil {
		t.Fatal(fileError)
	}
}

// lines joins the entries, each ended by a newline.
func lines(entries []string) string {
	var joined strings.Builder
	for _, entry := range entries {
		joined.WriteString(entry + "\n")
	}
	return joined.String()
}

// nerdctlNode is one node of an exclusive cluster whose agent uses the nerdctl runtime on a fake.
type nerdctlNode struct {
	fake    *fakeNerdctl              // fake is the nerdctl of the node.
	cluster *exclusiveCluster         // cluster holds the facts.
	runtime *runtime.ContainerRuntime // runtime is the current agent's.
	agent   *Agent                    // agent is the current agent process.
}

// newNerdctlNode returns a cluster with a fresh fake, the exclusive service and one without volumes ("web").
func newNerdctlNode(t *testing.T) *nerdctlNode {
	t.Helper()
	node := &nerdctlNode{fake: installFakeNerdctl(t), cluster: newExclusiveCluster(t, true, volumeGateNodeID)}
	node.cluster.put(t, types.KeyDesiredServiceImage(plainService), exclusiveImage)
	node.newProcess(t)
	return node
}

// plainService is a service without volumes.
const plainService = "web"

// newProcess replaces the agent by a new process: a runtime that knows no container, the same containers and
// facts. The old process has ended, so its runtime is closed.
func (node *nerdctlNode) newProcess(t *testing.T) {
	t.Helper()
	if closer, closes := any(node.runtime).(io.Closer); closes && node.runtime != nil {
		node.fake.must(t, closer.Close())
	}
	node.runtime, node.agent = node.secondProcess(t)
}

// secondProcess returns another agent for the same node and facts, leaving the current one alive.
func (node *nerdctlNode) secondProcess(t *testing.T) (*runtime.ContainerRuntime, *Agent) {
	t.Helper()
	provider := node.cluster.restartAgent(t, volumeGateNodeID).nodeAgent.storageProvider
	containerRuntime := runtime.NewContainerRuntime()
	containerRuntime.OwnerLockDirectory = node.fake.locks
	nodeAgent := New(volumeGateNodeID, node.cluster.store, containerRuntime)
	nodeAgent.stopRetryBaseDelay = 0
	nodeAgent.SetStorageProvider(provider)
	return containerRuntime, nodeAgent
}

// place places an instance of the service on the node; plainService gets no volume declaration.
func (node *nerdctlNode) place(t *testing.T, instanceID string, service string) {
	t.Helper()
	if service != plainService {
		node.cluster.place(t, instanceID, service)
		return
	}
	placePlainInstance(t, node.cluster, instanceID)
}

// placePlainInstance places an instance of the service without volumes on the first node.
func placePlainInstance(t *testing.T, cluster *exclusiveCluster, instanceID string) {
	t.Helper()
	ctx := context.Background()
	cluster.put(t, types.KeyDesiredServiceImage(plainService), exclusiveImage)
	instance := types.Instance{ID: instanceID, Service: plainService, State: types.InstancePending}
	if writeError := types.WriteInstance(ctx, cluster.store, instance); writeError != nil {
		t.Fatal(writeError)
	}
	if _, writeError := types.WritePlacement(ctx, cluster.store, types.Placement{InstanceID: instanceID, NodeID: volumeGateNodeID}); writeError != nil {
		t.Fatal(writeError)
	}
}

// unplace removes the instance's placement.
func (node *nerdctlNode) unplace(t *testing.T, instanceIDs ...string) {
	t.Helper()
	for _, instanceID := range instanceIDs {
		removePlacementOf(t, node.cluster.store, volumeGateNodeID, instanceID)
	}
}

// cycles runs the current agent's cycles.
func (node *nerdctlNode) cycles(t *testing.T) {
	t.Helper()
	runVolumeGateCycles(t, node.agent, releaseCycleCount)
}

// state returns the instance's observed state.
func (node *nerdctlNode) state(instanceID string) types.InstanceState {
	return types.InstanceState(node.cluster.value(types.KeyObservedInstanceState(instanceID)))
}

// assertUntouched fails when a container is gone, or the log names a stop, removal or exec of one of the names.
func (node *nerdctlNode) assertUntouched(t *testing.T, containerIDs []string, names ...string) {
	t.Helper()
	for _, containerID := range containerIDs {
		if !node.fake.exists(containerID) {
			t.Errorf("the foreign container %s is gone", containerID)
		}
	}
	for _, event := range node.fake.log() {
		verb, subject, _ := strings.Cut(event, " ")
		if verb != "run" && slices.Contains(names, subject) {
			t.Errorf("a foreign container was acted on: %q in %v", event, node.fake.log())
		}
	}
}

// assertWaiting fails unless the instance is pending with a reason that holds every text.
func (node *nerdctlNode) assertWaiting(t *testing.T, instanceID string, texts ...string) {
	t.Helper()
	reason := node.cluster.value(types.KeyObservedInstanceStatusReason(instanceID))
	if node.state(instanceID) != types.InstancePending {
		t.Errorf("%s is %q (%q), want pending", instanceID, node.state(instanceID), reason)
	}
	for _, text := range texts {
		if !strings.Contains(reason, text) {
			t.Errorf("the reason of %s is %q, want it to name %q", instanceID, reason, text)
		}
	}
}
