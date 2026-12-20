// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"bytes"
	"context"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

const (
	// storageDemoTestGracePeriod is the scheduler grace period in the tests; above zero so a grace period is crossed.
	storageDemoTestGracePeriod = time.Second

	// storageDemoTestLeaseTimeout is the node lease in the tests (heartbeat 200 ms, ten times smaller).
	storageDemoTestLeaseTimeout = 2 * time.Second

	// storageDemoTestHeartbeat is the agent heartbeat in the tests.
	storageDemoTestHeartbeat = 200 * time.Millisecond

	// storageDemoTestResync is the runner resync in the tests.
	storageDemoTestResync = time.Second

	// storageDemoTestPollInterval is how often the scenario reads facts in the tests.
	storageDemoTestPollInterval = 100 * time.Millisecond

	// storageDemoTestKillDelay is the pause before the kill in the tests.
	storageDemoTestKillDelay = 200 * time.Millisecond

	// storageDemoTestDeadline is the discovery and failover deadline of a run that must succeed:
	// grace 1 s + resync 1 s + lease 2 s + resync 1 s = 5 s, six times that for a loaded CI host.
	storageDemoTestDeadline = 30 * time.Second

	// storageDemoTestNoPlacementCPU is a node CPU capacity below postgres's 1000m request.
	storageDemoTestNoPlacementCPU = 900

	// storageDemoTestShortDeadline is a deadline that expires after the grace period and a resync (about 2 s).
	storageDemoTestShortDeadline = 4 * time.Second

	// storageDemoTestCompletionMarker starts the completion line of a finished failover.
	storageDemoTestCompletionMarker = "Failover complete"

	// storageDemoTestFailureMarker starts the failure line of a demo that did not show the failover.
	storageDemoTestFailureMarker = "Storage demo failed:"

	// storageDemoTestInterruptAfter is when the interrupt test ends its context: after the apply, before any placement runs.
	storageDemoTestInterruptAfter = 500 * time.Millisecond

	// storageDemoTestRunLimit bounds one whole demo run in a test.
	storageDemoTestRunLimit = 2 * time.Minute
)

// storageDemoKilledNodePattern finds the node the demo announced it would kill.
var storageDemoKilledNodePattern = regexp.MustCompile(`Killing (node-\d)`)

// newStorageDemoTestTimings returns shortened timings on a fresh store; the
// caller cancels the context first and closes the store after.
func newStorageDemoTestTimings(testContext *testing.T) storageDemoTimings {
	testContext.Helper()
	factStore := store.NewMemoryStore()
	testContext.Cleanup(func() { _ = factStore.Close() })
	return storageDemoTimings{
		discoveryDeadline:      storageDemoTestDeadline,
		failoverDeadline:       storageDemoTestDeadline,
		killDelay:              storageDemoTestKillDelay,
		pollInterval:           storageDemoTestPollInterval,
		placementGracePeriod:   storageDemoTestGracePeriod,
		nodeLeaseTimeout:       storageDemoTestLeaseTimeout,
		agentHeartbeatInterval: storageDemoTestHeartbeat,
		runnerResyncInterval:   storageDemoTestResync,
		factStore:              factStore,
	}
}

// newStorageDemoTestContext returns a context bounded by storageDemoTestRunLimit.
func newStorageDemoTestContext(testContext *testing.T) context.Context {
	testContext.Helper()
	demoContext, cancel := context.WithTimeout(context.Background(), storageDemoTestRunLimit)
	testContext.Cleanup(cancel)
	return demoContext
}

// TestStorageDemoCompletesVolumeFailover: spec demo-commands, "Postgres fails
// over to another demo node" and "Postgres runs only after the initial
// placement grace period".
func TestStorageDemoCompletesVolumeFailover(t *testing.T) {
	demoContext := newStorageDemoTestContext(t)
	timings := newStorageDemoTestTimings(t)
	var demoOutput bytes.Buffer

	// The first instance pgdata names is the pre-kill postgres; the watch starts before the demo.
	var firstInstanceMutex sync.Mutex
	firstVolumeInstanceID := "" // firstVolumeInstanceID is the first non-empty pgdata instance ever written.
	volumeInstanceEvents, volumeWatchError := timings.factStore.Watch(demoContext,
		types.KeyObservedVolumeInstance(storageDemoVolumeName), store.WatchOption{Prefix: true})
	if volumeWatchError != nil {
		t.Fatal(volumeWatchError)
	}
	go func() {
		for volumeInstanceEvent := range volumeInstanceEvents {
			firstInstanceMutex.Lock()
			if firstVolumeInstanceID == "" && volumeInstanceEvent.Type == store.EventPut {
				firstVolumeInstanceID = string(volumeInstanceEvent.Fact.Value)
			}
			firstInstanceMutex.Unlock()
		}
	}()

	outcome, scenarioError := runStorageDemoScenario(demoContext, timings, &demoOutput)
	if scenarioError != nil {
		t.Fatalf("scenario failed: %v\noutput:\n%s", scenarioError, demoOutput.String())
	}
	if outcome.failedNodeID == "" {
		t.Fatalf("no node was killed\noutput:\n%s", demoOutput.String())
	}
	var completionLine string
	for _, outputLine := range strings.Split(demoOutput.String(), "\n") {
		if strings.Contains(outputLine, storageDemoTestCompletionMarker) {
			completionLine = outputLine
		}
	}
	if completionLine == "" {
		t.Fatalf("no %q line in the output:\n%s", storageDemoTestCompletionMarker, demoOutput.String())
	}

	failedNode, readNodeError := types.ReadNode(demoContext, timings.factStore, outcome.failedNodeID)
	if readNodeError != nil || failedNode.State != types.NodeUnreachable {
		t.Fatalf("killed node %s: state %v, error %v; want unreachable", outcome.failedNodeID, failedNode, readNodeError)
	}
	volumeNodeFact, volumeNodeError := timings.factStore.Get(demoContext, types.KeyObservedVolumeNode(storageDemoVolumeName))
	if volumeNodeError != nil {
		t.Fatalf("read volume node: %v", volumeNodeError)
	}
	newNodeID := string(volumeNodeFact.Value)
	if newNodeID == outcome.failedNodeID {
		t.Fatalf("pgdata is still attached on the failed node %s", newNodeID)
	}
	assertNewPostgresRunsWithVolume(t, demoContext, timings.factStore, firstVolumeInstanceIDSnapshot(&firstInstanceMutex, &firstVolumeInstanceID), outcome.failedNodeID)
	if outcome.replacementNodeID != newNodeID {
		t.Fatalf("outcome names replacement node %q, pgdata is attached on %q", outcome.replacementNodeID, newNodeID)
	}
	for _, expectedName := range []string{storageDemoVolumeName, outcome.failedNodeID, newNodeID} {
		if !strings.Contains(completionLine, expectedName) {
			t.Errorf("completion line %q does not name %q", completionLine, expectedName)
		}
	}
	if strings.Contains(demoOutput.String(), storageDemoTestFailureMarker) {
		t.Errorf("the output reports a failure:\n%s", demoOutput.String())
	}
}

// firstVolumeInstanceIDSnapshot reads the watched first pgdata instance ID under its mutex.
func firstVolumeInstanceIDSnapshot(instanceMutex *sync.Mutex, firstInstanceID *string) string {
	instanceMutex.Lock()
	defer instanceMutex.Unlock()
	return *firstInstanceID
}

// assertNewPostgresRunsWithVolume checks from the store alone that pgdata names
// a node and an instance, and that the instance is a postgres instance other
// than the first one, is running, and is placed on pgdata's node, a demo node
// other than the failed one.
func assertNewPostgresRunsWithVolume(t *testing.T, demoContext context.Context, factStore store.StateStore, firstInstanceID, failedNodeID string) {
	t.Helper()
	volume, volumeError := types.ReadObservedVolume(demoContext, factStore, storageDemoVolumeName)
	if volumeError != nil {
		t.Fatalf("read volume: %v", volumeError)
	}
	if firstInstanceID == "" {
		t.Fatal("the watch never saw pgdata attached to a first instance")
	}
	if volume.Instance == "" || volume.Instance == firstInstanceID {
		t.Fatalf("pgdata names instance %q, the first instance was %q; want a new one", volume.Instance, firstInstanceID)
	}
	if !storageDemoNodeSet[volume.Node] || volume.Node == failedNodeID {
		t.Fatalf("pgdata is on node %q; want a demo node other than %s", volume.Node, failedNodeID)
	}
	allInstances, listError := types.ListInstances(demoContext, factStore)
	if listError != nil {
		t.Fatal(listError)
	}
	for _, instance := range allInstances {
		if instance.ID != volume.Instance {
			continue
		}
		if instance.Service != storageDemoServiceName || instance.State != types.InstanceRunning {
			t.Fatalf("instance %s: service %q state %q; want a running postgres", instance.ID, instance.Service, instance.State)
		}
		placementFact, placementError := factStore.Get(demoContext, types.KeyPlacementInstance(instance.ID))
		if placementError != nil || string(placementFact.Value) != volume.Node {
			t.Fatalf("instance %s placement %v (error %v); want %s", instance.ID, placementFact, placementError, volume.Node)
		}
		return
	}
	t.Fatalf("pgdata names instance %s, which is not in the store", volume.Instance)
}

// TestStorageDemoRegistersOnlyItsOwnNodes: spec demo-commands, "No node is
// added during the initial placement grace period or after it". The watch
// starts before the demo, so a node written and deleted in between is seen.
func TestStorageDemoRegistersOnlyItsOwnNodes(t *testing.T) {
	demoContext := newStorageDemoTestContext(t)
	timings := newStorageDemoTestTimings(t)
	allowedNodeIDs := map[string]bool{"node-1": true, "node-2": true, "node-3": true}

	var seenMutex sync.Mutex
	seenNodeIDs := map[string]bool{}        // seenNodeIDs holds every node ID in an observed/node key ever written.
	seenPlacementNodes := map[string]bool{} // seenPlacementNodes holds every node a placement ever named.
	nodeEvents, nodeWatchError := timings.factStore.Watch(demoContext, types.ScanObservedNodes, store.WatchOption{Prefix: true})
	if nodeWatchError != nil {
		t.Fatal(nodeWatchError)
	}
	placementEvents, placementWatchError := timings.factStore.Watch(demoContext, types.ScanPlacements, store.WatchOption{Prefix: true})
	if placementWatchError != nil {
		t.Fatal(placementWatchError)
	}
	go func() {
		for nodeEvent := range nodeEvents {
			if nodeEvent.Type != store.EventPut {
				continue
			}
			nodeID, _, _ := strings.Cut(strings.TrimPrefix(nodeEvent.Fact.Key, types.ScanObservedNodes), "/")
			seenMutex.Lock()
			seenNodeIDs[nodeID] = true
			seenMutex.Unlock()
		}
	}()
	go func() {
		for placementEvent := range placementEvents {
			if placementEvent.Type == store.EventPut {
				seenMutex.Lock()
				seenPlacementNodes[string(placementEvent.Fact.Value)] = true
				seenMutex.Unlock()
			}
		}
	}()

	var demoOutput bytes.Buffer
	if _, scenarioError := runStorageDemoScenario(demoContext, timings, &demoOutput); scenarioError != nil {
		t.Fatalf("scenario failed: %v\noutput:\n%s", scenarioError, demoOutput.String())
	}

	seenMutex.Lock()
	defer seenMutex.Unlock()
	for nodeID := range seenNodeIDs {
		if !allowedNodeIDs[nodeID] {
			t.Errorf("the store held a node %q besides node-1, node-2 and node-3", nodeID)
		}
	}
	for nodeID := range seenPlacementNodes {
		if !allowedNodeIDs[nodeID] {
			t.Errorf("a placement named node %q besides node-1, node-2 and node-3", nodeID)
		}
	}
	if len(seenPlacementNodes) == 0 {
		t.Error("no placement was written, so the test observed nothing")
	}
}

// TestStorageDemoFailsWhenPostgresNeverRuns: spec demo-commands, "Postgres
// never runs". Every node's CPU is below postgres's request.
func TestStorageDemoFailsWhenPostgresNeverRuns(t *testing.T) {
	demoContext := newStorageDemoTestContext(t)
	timings := newStorageDemoTestTimings(t)
	timings.nodeCapacityCPU = storageDemoTestNoPlacementCPU
	timings.discoveryDeadline = storageDemoTestShortDeadline
	var demoOutput bytes.Buffer

	exitCode := runStorageDemoCommand(demoContext, timings, &demoOutput)

	if exitCode != storageDemoFailureExitCode {
		t.Fatalf("exit code %d, want %d\noutput:\n%s", exitCode, storageDemoFailureExitCode, demoOutput.String())
	}
	for _, expectedText := range []string{storageDemoTestFailureMarker + " postgres not running", "state=", "placement="} {
		if !strings.Contains(demoOutput.String(), expectedText) {
			t.Errorf("output lacks %q:\n%s", expectedText, demoOutput.String())
		}
	}
	if strings.Contains(demoOutput.String(), storageDemoTestCompletionMarker) {
		t.Errorf("the output has a completion line:\n%s", demoOutput.String())
	}
}

// TestStorageDemoFailsWhenFailoverDoesNotComplete: spec demo-commands, "The
// failover does not complete in time". The failover deadline is shorter than
// the node lease timeout (30 s, the default), so the node stays alive.
func TestStorageDemoFailsWhenFailoverDoesNotComplete(t *testing.T) {
	demoContext := newStorageDemoTestContext(t)
	timings := newStorageDemoTestTimings(t)
	timings.nodeLeaseTimeout = 0
	timings.failoverDeadline = storageDemoTestShortDeadline
	var demoOutput bytes.Buffer

	exitCode := runStorageDemoCommand(demoContext, timings, &demoOutput)

	if exitCode != storageDemoFailureExitCode {
		t.Fatalf("exit code %d, want %d\noutput:\n%s", exitCode, storageDemoFailureExitCode, demoOutput.String())
	}
	killedNodeMatch := storageDemoKilledNodePattern.FindStringSubmatch(demoOutput.String())
	if killedNodeMatch == nil {
		t.Fatalf("no kill announcement in the output:\n%s", demoOutput.String())
	}
	expectedFailureLine := storageDemoTestFailureMarker + " node not unreachable: " + killedNodeMatch[1]
	if !strings.Contains(demoOutput.String(), expectedFailureLine) {
		t.Errorf("output lacks %q:\n%s", expectedFailureLine, demoOutput.String())
	}
	if strings.Contains(demoOutput.String(), storageDemoTestCompletionMarker) {
		t.Errorf("the output has a completion line:\n%s", demoOutput.String())
	}
}

// TestStorageDemoInterruptedBeforeFailoverReportsNeither: spec demo-commands,
// "Interrupted before the end". The context ends 500 ms (storageDemoTestInterruptAfter) in, before any
// failover; exit status 0, and neither the completion nor the failure line.
func TestStorageDemoInterruptedBeforeFailoverReportsNeither(t *testing.T) {
	interruptContext, cancel := context.WithTimeout(context.Background(), storageDemoTestInterruptAfter)
	defer cancel()
	timings := newStorageDemoTestTimings(t)
	var demoOutput bytes.Buffer

	exitCode := runStorageDemoCommand(interruptContext, timings, &demoOutput)

	if exitCode != 0 {
		t.Errorf("exit code %d, want 0\noutput:\n%s", exitCode, demoOutput.String())
	}
	for _, unexpectedText := range []string{storageDemoTestCompletionMarker, storageDemoTestFailureMarker} {
		if strings.Contains(demoOutput.String(), unexpectedText) {
			t.Errorf("an interrupted demo printed %q:\n%s", unexpectedText, demoOutput.String())
		}
	}
}
