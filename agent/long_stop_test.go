// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// long_stop_test.go: a stop holds up no other instance of the machine, and a short one ends in its cycle
// (M381, spec instance-stop).
package agent

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/types"
)

// stopCause is one way in which the agent comes to stop the instance that takes long.
type stopCause struct {
	name string // name is the case's name.
	// prepare runs before the instances start; nil means nothing.
	prepare func(t *testing.T, cluster *exclusiveCluster, node *exclusiveNode)
	// trigger makes the agent stop the instance.
	trigger func(t *testing.T, cluster *exclusiveCluster, node *exclusiveNode, instanceID string)
}

// stopCauses lists every cause of a stop.
func stopCauses() []stopCause {
	return []stopCause{
		{name: "scaled away", trigger: func(t *testing.T, cluster *exclusiveCluster, _ *exclusiveNode, instanceID string) {
			removePlacementOf(t, cluster.store, volumeGateNodeID, instanceID)
		}},
		{name: "replaced after a failed probe", trigger: func(t *testing.T, cluster *exclusiveCluster, _ *exclusiveNode, instanceID string) {
			cluster.put(t, types.KeyDerivedInstanceControllerStopped(instanceID), "true")
		}},
		{name: "moved to another machine", trigger: func(t *testing.T, cluster *exclusiveCluster, _ *exclusiveNode, instanceID string) {
			movePlacementOf(t, cluster.store, instanceID, volumeGateNodeID, "node-2")
		}},
		{name: "new configuration", trigger: func(t *testing.T, cluster *exclusiveCluster, _ *exclusiveNode, _ string) {
			cluster.put(t, types.KeyDesiredServiceConfigEnv(longStopService, "MODE"), "other")
		}},
		{name: "new resources", prepare: prepareForNewResources,
			trigger: func(t *testing.T, cluster *exclusiveCluster, _ *exclusiveNode, _ string) {
				cluster.put(t, types.KeyDesiredServiceResourcesCPU(longStopService), "200m")
			}},
		{name: "later incarnation", trigger: func(t *testing.T, cluster *exclusiveCluster, _ *exclusiveNode, instanceID string) {
			cluster.put(t, types.KeyDerivedInstanceIncarnation(instanceID), "1")
		}},
	}
}

// prepareForNewResources gives the service resources and a runtime that cannot resize a running container.
func prepareForNewResources(t *testing.T, cluster *exclusiveCluster, node *exclusiveNode) {
	t.Helper()
	node.runtime.mutex.Lock()
	node.runtime.resizeUnsupported = true
	node.runtime.mutex.Unlock()
	cluster.put(t, types.KeyDesiredServiceResourcesCPU(longStopService), "100m")
}

// TestLongStopHoldsUpNoOtherInstance: spec instance-stop, "Others go on during a long stop".
func TestLongStopHoldsUpNoOtherInstance(t *testing.T) {
	t.Parallel()
	for _, cause := range stopCauses() {
		t.Run(cause.name, func(t *testing.T) {
			t.Parallel()
			assertOthersGoOnDuring(t, cause)
		})
	}
}

// assertOthersGoOnDuring stops slow-aaaa for the cause and, while it shuts down, places a second instance and
// removes a third.
func assertOthersGoOnDuring(t *testing.T, cause stopCause) {
	t.Helper()
	cluster, node := newLongStopCluster(t)
	if cause.prepare != nil {
		cause.prepare(t, cluster, node)
	}
	cluster.placeInstance(t, "slow-aaaa", longStopService)
	cluster.placeInstance(t, "web-cccc", quickService)
	runAgentLoop(t, node.nodeAgent)
	cluster.waitUntilRunning(t, node, "slow-aaaa")
	cluster.waitUntilRunning(t, node, "web-cccc")

	node.runtime.ignoreStopSignal("slow-aaaa")
	cause.trigger(t, cluster, node, "slow-aaaa")
	waitFor(t, longStopSetupLimit, "the stop of slow-aaaa", func() bool { return node.runtime.gracefulStopCount("slow-aaaa") > 0 })

	cluster.placeInstance(t, "web-bbbb", quickService)
	removePlacementOf(t, cluster.store, volumeGateNodeID, "web-cccc")
	if !eventuallyWithin(longStopOthersLimit, func() bool {
		return node.runtime.isRunning("web-bbbb") && !node.runtime.isRunning("web-cccc")
	}) {
		t.Errorf("during the stop of slow-aaaa, after %s: web-bbbb runs %v, web-cccc runs %v; want true and false",
			longStopOthersLimit, node.runtime.isRunning("web-bbbb"), node.runtime.isRunning("web-cccc"))
	}
	if !node.runtime.isRunning("slow-aaaa") {
		t.Error("slow-aaaa has no container any more: the others did not have to go on beside its stop")
	}
}

// TestSeveralLongStopsRunTogether: spec instance-stop, "Several long stops", with 2 s in place of 5 s.
func TestSeveralLongStopsRunTogether(t *testing.T) {
	t.Parallel()
	const need, limit = 2 * time.Second, 4 * time.Second
	cluster, node := newLongStopCluster(t)
	instanceIDs := []string{"slow-aaaa", "slow-bbbb", "slow-cccc"}
	for _, instanceID := range instanceIDs {
		cluster.placeInstance(t, instanceID, longStopService)
	}
	runAgentLoop(t, node.nodeAgent)
	for _, instanceID := range instanceIDs {
		cluster.waitUntilRunning(t, node, instanceID)
		node.runtime.endsAfter(instanceID, need)
	}
	for _, instanceID := range instanceIDs {
		removePlacementOf(t, cluster.store, volumeGateNodeID, instanceID)
	}
	if !eventuallyWithin(limit, func() bool { return len(node.runtime.runningOf(instanceIDs)) == 0 }) {
		t.Errorf("after %s still running: %v", limit, node.runtime.runningOf(instanceIDs))
	}
	if killed := node.runtime.killedInstances(); len(killed) != 0 {
		t.Errorf("killed: %v; want none", killed)
	}
}

// runningOf returns those of the instances that have a running container.
func (recording *intervalRuntime) runningOf(instanceIDs []string) []string {
	var running []string
	for _, instanceID := range instanceIDs {
		if recording.isRunning(instanceID) {
			running = append(running, instanceID)
		}
	}
	return running
}

// TestLongPreStopHoldsUpNoOtherInstance: spec instance-stop, "A long hook"; the hook lasts until the test
// releases it.
func TestLongPreStopHoldsUpNoOtherInstance(t *testing.T) {
	t.Parallel()
	cluster, node := newLongStopCluster(t)
	scripted := cluster.useScriptedRuntime(node)
	scripted.hookRelease = make(chan struct{})
	cluster.put(t, types.KeyDesiredServiceLifecyclePreStop(longStopService), "drain")
	cluster.placeInstance(t, "slow-aaaa", longStopService)
	runAgentLoop(t, node.nodeAgent)
	cluster.waitUntilRunning(t, node, "slow-aaaa")

	removePlacementOf(t, cluster.store, volumeGateNodeID, "slow-aaaa")
	select {
	case <-scripted.hookStarted:
	case <-time.After(longStopSetupLimit):
		t.Fatal("the pre_stop hook did not run")
	}
	cluster.placeInstance(t, "web-bbbb", quickService)
	if !eventuallyWithin(longStopOthersLimit, func() bool { return node.runtime.isRunning("web-bbbb") }) {
		t.Errorf("web-bbbb does not run %s into the hook of slow-aaaa", longStopOthersLimit)
	}
	periods, plainStops := node.runtime.stopsOf("slow-aaaa")
	if len(periods) != 0 || plainStops != 0 {
		t.Errorf("slow-aaaa was signalled while its hook ran: %v graceful, %d plain", periods, plainStops)
	}
	close(scripted.hookRelease)
	if !eventuallyWithin(longStopOthersLimit, func() bool { return !node.runtime.isRunning("slow-aaaa") }) {
		t.Error("slow-aaaa is not stopped after its hook has ended")
	}
}

// TestFailedLongStopIsRetried: spec instance-stop, "The stop is not confirmed": the pauses grow, the first
// deadline stays, the hook runs once, and another instance does not wait for an attempt.
func TestFailedLongStopIsRetried(t *testing.T) {
	t.Parallel()
	const attemptDuration, baseDelay, failures = 4 * time.Second, 500 * time.Millisecond, 2
	const othersLimit = 2500 * time.Millisecond // above the 1 s a cycle waits for its stops
	cluster, node := newLongStopCluster(t)
	scripted := cluster.useScriptedRuntime(node)
	scripted.stopDuration, scripted.failingStops = attemptDuration, failures
	node.nodeAgent.stopRetryBaseDelay = baseDelay
	cluster.put(t, types.KeyDesiredServiceLifecyclePreStop(longStopService), "drain")
	cluster.placeInstance(t, "slow-aaaa", longStopService)
	runAgentLoop(t, node.nodeAgent)
	cluster.waitUntilRunning(t, node, "slow-aaaa")

	removePlacementOf(t, cluster.store, volumeGateNodeID, "slow-aaaa")
	waitFor(t, longStopSetupLimit, "the first attempt", func() bool { return node.runtime.gracefulStopCount("slow-aaaa") > 0 })
	cluster.placeInstance(t, "web-bbbb", quickService)
	if !eventuallyWithin(othersLimit, func() bool { return node.runtime.isRunning("web-bbbb") }) {
		t.Errorf("web-bbbb waits for an attempt of %s to end", attemptDuration)
	}
	waitFor(t, longStopSetupLimit*3, "slow-aaaa gone", func() bool { return !node.runtime.isRunning("slow-aaaa") })
	assertRetried(t, scripted, "slow-aaaa", failures, baseDelay)
}

// assertRetried fails unless the stop was tried once more than it failed, with growing pauses, the time left of
// the first deadline, and one hook.
func assertRetried(t *testing.T, scripted *scriptedRuntime, instanceID string, failures int, baseDelay time.Duration) {
	t.Helper()
	begun, ended, hookRuns := scripted.attempts()
	periods, _ := scripted.stopsOf(instanceID)
	if len(begun) != failures+1 || len(periods) != failures+1 || len(ended) != failures {
		t.Fatalf("%d attempts, %d failed, periods %v; want %d attempts", len(begun), len(ended), periods, failures+1)
	}
	for index := range failures {
		if pause := begun[index+1].Sub(ended[index]); pause < baseDelay<<index {
			t.Errorf("pause %d was %s, want at least %s", index+1, pause, baseDelay<<index)
		}
		if periods[index+1] >= periods[index]-scripted.stopDuration {
			t.Errorf("attempt %d got %s after %s: not the time left of the first deadline", index+2, periods[index+1], periods[index])
		}
	}
	if periods[0] != longStopPeriod || hookRuns != 1 {
		t.Errorf("first period %s and %d hooks, want %s and 1", periods[0], hookRuns, longStopPeriod)
	}
}

// TestShortStopEndsInItsCycle: spec instance-stop, "A container without a stop period". The stop takes 100 ms,
// so that a cycle that does not wait for it is seen.
func TestShortStopEndsInItsCycle(t *testing.T) {
	t.Parallel()
	for _, restarted := range []bool{false, true} {
		t.Run(map[bool]string{false: "scaled away", true: "new configuration"}[restarted], func(t *testing.T) {
			t.Parallel()
			cluster, node := newLongStopCluster(t)
			cluster.useScriptedRuntime(node).plainStopDelay = 100 * time.Millisecond
			cluster.placeInstance(t, "web-aaaa", quickService)
			runVolumeGateCycles(t, node.nodeAgent, 2)
			if !node.runtime.isRunning("web-aaaa") {
				t.Fatal("setup: web-aaaa does not run")
			}
			if restarted {
				cluster.put(t, types.KeyDesiredServiceConfigEnv(quickService, "MODE"), "other")
			} else {
				removePlacementOf(t, cluster.store, volumeGateNodeID, "web-aaaa")
			}
			runVolumeGateCycles(t, node.nodeAgent, 1)
			assertStoppedInItsCycle(t, cluster, node, restarted)
		})
	}
}

// assertStoppedInItsCycle fails unless the one cycle has the stop's result: the container gone, and stopped
// recorded, or for a restart in place running again after one more cycle.
func assertStoppedInItsCycle(t *testing.T, cluster *exclusiveCluster, node *exclusiveNode, restarted bool) {
	t.Helper()
	if _, statusError := node.runtime.Status(context.Background(), "web-aaaa"); !errors.Is(statusError, runtime.ErrNotFound) {
		t.Fatalf("after the cycle that stops it, the container is still there: %v", statusError)
	}
	if !restarted {
		if state := cluster.state("web-aaaa"); state != types.InstanceStopped {
			t.Errorf("state after the cycle is %q, want stopped", state)
		}
		return
	}
	runVolumeGateCycles(t, node.nodeAgent, 1)
	if !node.runtime.isRunning("web-aaaa") || cluster.state("web-aaaa") != types.InstanceRunning {
		t.Errorf("one cycle after its stop web-aaaa is %q and not running again", cluster.state("web-aaaa"))
	}
}

// TestStopWaitIsSharedByTheCycle: spec instance-stop, "Many stops that all take long".
func TestStopWaitIsSharedByTheCycle(t *testing.T) {
	t.Parallel()
	const instanceCount, cycleLimit = 20, 3 * time.Second
	cluster, node := newLongStopCluster(t)
	instanceIDs := make([]string, 0, instanceCount)
	for index := range instanceCount {
		instanceIDs = append(instanceIDs, fmt.Sprintf("slow-%04d", index))
		cluster.placeInstance(t, instanceIDs[index], longStopService)
	}
	runVolumeGateCycles(t, node.nodeAgent, 2)
	for _, instanceID := range instanceIDs {
		node.runtime.ignoreStopSignal(instanceID)
		removePlacementOf(t, cluster.store, volumeGateNodeID, instanceID)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	began := time.Now()
	go func() { ended <- node.nodeAgent.executeReconciliationCycle(ctx) }()
	select {
	case cycleError := <-ended:
		t.Cleanup(cancel)
		if cycleError != nil {
			t.Fatal(cycleError)
		}
	case <-time.After(cycleLimit):
		cancel()
		<-ended
		t.Fatalf("the cycle is still held up after %s by %d stops", time.Since(began), instanceCount)
	}
	if !eventuallyWithin(time.Second, func() bool { return node.runtime.gracefulStops(instanceIDs) == instanceCount }) {
		t.Errorf("%d stops were begun, want %d", node.runtime.gracefulStops(instanceIDs), instanceCount)
	}
}

// gracefulStops returns how many stops with a grace period the instances have had together.
func (recording *intervalRuntime) gracefulStops(instanceIDs []string) int {
	total := 0
	for _, instanceID := range instanceIDs {
		total += recording.gracefulStopCount(instanceID)
	}
	return total
}
