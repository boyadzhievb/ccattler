// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// long_stop_result_test.go: nothing follows a stop before the container is gone, a stop under way is visible,
// and the agent's own stop includes it (M381, spec instance-stop).
package agent

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// reasonWrites collects every value written as the instance's status reason.
func (cluster *exclusiveCluster) reasonWrites(t *testing.T, instanceID string) func() []string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	key := types.KeyObservedInstanceStatusReason(instanceID)
	events, watchError := cluster.store.Watch(ctx, key, store.WatchOption{Prefix: true})
	if watchError != nil {
		t.Fatal(watchError)
	}
	var written []string
	return func() []string {
		for {
			select {
			case event := <-events:
				written = append(written, string(event.Fact.Value))
			default:
				return written
			}
		}
	}
}

// namesAll reports whether the text contains every part.
func namesAll(text string, parts ...string) bool {
	return !slices.ContainsFunc(parts, func(part string) bool { return !strings.Contains(text, part) })
}

// volumeOwner returns the instance the volume's record names.
func (cluster *exclusiveCluster) volumeOwner(t *testing.T) string {
	t.Helper()
	record, readError := types.ReadExclusiveVolumeRecord(context.Background(), cluster.store, attachRepairVolumeName)
	if readError != nil {
		t.Fatal(readError)
	}
	return record.Instance()
}

// TestReplacementWaitsForARunningStop: spec instance-stop, "The volume is still in use" and "Waiting for the
// volume", with 5 s in place of 10 s.
func TestReplacementWaitsForARunningStop(t *testing.T) {
	t.Parallel()
	const need, startLimit = 5 * time.Second, 2 * time.Second
	cluster, node := newLongStopCluster(t)
	seedOwnershipInstance(t, cluster.store, "db-aaaa", exclusiveService, volumeGateNodeID)
	runAgentLoop(t, node.nodeAgent)
	cluster.waitUntilRunning(t, node, "db-aaaa")

	node.runtime.endsAfter("db-aaaa", need)
	reasons := cluster.reasonWrites(t, "db-bbbb")
	removePlacementOf(t, cluster.store, volumeGateNodeID, "db-aaaa")
	waitFor(t, longStopSetupLimit, "the stop of db-aaaa", func() bool { return node.runtime.gracefulStopCount("db-aaaa") > 0 })
	seedOwnershipInstance(t, cluster.store, "db-bbbb", exclusiveService, volumeGateNodeID)

	waiting := []string{attachRepairVolumeName, "db-aaaa", "being stopped", "killed at the latest at", "UTC"}
	reasonKey := types.KeyObservedInstanceStatusReason("db-bbbb")
	if !eventuallyWithin(need/2, func() bool { return namesAll(cluster.value(reasonKey), waiting...) }) {
		t.Errorf("reason of db-bbbb during the stop is %q, want it to name %v", cluster.value(reasonKey), waiting)
	}
	if owner := cluster.volumeOwner(t); node.runtime.isRunning("db-aaaa") && owner != "db-aaaa" {
		t.Errorf("the volume names %q while the container of db-aaaa is there", owner)
	}
	waitFor(t, need+longStopSetupLimit, "db-aaaa gone", func() bool { return !node.runtime.isRunning("db-aaaa") })
	if !eventuallyWithin(startLimit, func() bool { return node.runtime.isRunning("db-bbbb") }) {
		t.Errorf("db-bbbb does not run %s after db-aaaa is gone: %q", startLimit, cluster.value(reasonKey))
	}
	cluster.recorder.assertNoOverlap(t)
	named := slices.DeleteFunc(slices.Clone(reasons()), func(reason string) bool { return !namesAll(reason, waiting...) })
	if len(named) != 1 {
		t.Errorf("the reason was written %d times, want once: %v", len(named), named)
	}
}

// TestInstancePlacedAgainDuringItsStop: spec instance-stop, "The instance comes back to the machine".
func TestInstancePlacedAgainDuringItsStop(t *testing.T) {
	t.Parallel()
	const need, recordLimit = 5 * time.Second, 2500 * time.Millisecond
	cluster, node := newLongStopCluster(t)
	cluster.placeInstance(t, "slow-aaaa", longStopService)
	runAgentLoop(t, node.nodeAgent)
	cluster.waitUntilRunning(t, node, "slow-aaaa")

	node.runtime.endsAfter("slow-aaaa", need)
	removePlacementOf(t, cluster.store, volumeGateNodeID, "slow-aaaa")
	waitFor(t, longStopSetupLimit, "the stop of slow-aaaa", func() bool { return node.runtime.gracefulStopCount("slow-aaaa") > 0 })
	cluster.placeAgain(t, "slow-aaaa")

	notRunning := func() bool { return cluster.state("slow-aaaa") != types.InstanceRunning }
	if !eventuallyWithin(recordLimit, notRunning) {
		t.Errorf("placed again during its stop, slow-aaaa is still recorded as running after %s", recordLimit)
	} else if !holdsFor(need-recordLimit-time.Second/2, func() bool {
		return notRunning() || !node.runtime.isRunning("slow-aaaa")
	}) {
		t.Error("slow-aaaa was recorded as running again while its old container was there")
	}
	waitFor(t, need+longStopSetupLimit, "slow-aaaa started again", func() bool {
		return node.runtime.startCount("slow-aaaa") == 2 && cluster.state("slow-aaaa") == types.InstanceRunning
	})
	periods, plainStops := node.runtime.stopsOf("slow-aaaa")
	if len(periods) != 1 || plainStops != 0 {
		t.Errorf("stop signals: %v graceful, %d plain; want one in all", periods, plainStops)
	}
	cluster.recorder.assertNoOverlap(t)
}

// TestStopEndsAfterTheMoveIsComplete: spec instance-stop, "The instance runs on another machine meanwhile".
func TestStopEndsAfterTheMoveIsComplete(t *testing.T) {
	t.Parallel()
	const need = 1500 * time.Millisecond
	cluster, node := newLongStopCluster(t)
	cluster.placeInstance(t, "slow-aaaa", longStopService)
	runAgentLoop(t, node.nodeAgent)
	cluster.waitUntilRunning(t, node, "slow-aaaa")

	node.runtime.endsAfter("slow-aaaa", need)
	movePlacementOf(t, cluster.store, "slow-aaaa", volumeGateNodeID, "node-2")
	waitFor(t, longStopSetupLimit, "the stop of slow-aaaa", func() bool { return node.runtime.gracefulStopCount("slow-aaaa") > 0 })
	target := map[string]string{
		types.KeyObservedInstanceNode("slow-aaaa"):                             "node-2",
		types.KeyObservedInstanceIP("slow-aaaa"):                               "10.100.2.7",
		types.KeyObservedInstanceProbeState("slow-aaaa", types.ProbeReadiness): "passing",
		types.KeyObservedInstanceState("slow-aaaa"):                            string(types.InstanceRunning),
	}
	for key, value := range target {
		cluster.put(t, key, value)
	}
	waitFor(t, need+longStopSetupLimit, "slow-aaaa gone", func() bool { return !node.runtime.isRunning("slow-aaaa") })
	unchanged := func() bool {
		for key, value := range target {
			if cluster.value(key) != value {
				return false
			}
		}
		return true
	}
	if !holdsFor(time.Second/2, unchanged) {
		for key, value := range target {
			t.Logf("%s = %q, the other machine wrote %q", key, cluster.value(key), value)
		}
		t.Error("the end of the stop changed what the other machine recorded")
	}
}

// startServiceInService lets the controllers create the one instance of the slow service, with an endpoint, and
// returns its ID.
func startServiceInService(t *testing.T, cluster *exclusiveCluster, node *exclusiveNode) string {
	t.Helper()
	cluster.controllers = append(cluster.controllers, controllers.NewEndpointController())
	cluster.put(t, types.KeyEffectiveServiceInstances(exclusiveService), "0")
	cluster.put(t, types.KeyEffectiveServiceInstances(longStopService), "1")
	cluster.put(t, types.KeyDesiredServiceExpose(longStopService, 5432), "")
	node.nodeAgent.SetNetworkProvider(&staticNetworkProvider{allocatedIP: "127.0.0.1"})
	cluster.settle(t)
	instanceIDs := cluster.instanceIDs(t)
	if len(instanceIDs) != 1 || cluster.endpointCount(t) != 1 {
		t.Fatalf("setup: instances %v and %d endpoints, want one of each", instanceIDs, cluster.endpointCount(t))
	}
	return instanceIDs[0]
}

// instanceIDs returns the IDs of the instances that have a recorded state.
func (cluster *exclusiveCluster) instanceIDs(t *testing.T) []string {
	t.Helper()
	facts, scanError := cluster.store.Scan(context.Background(), types.ScanObservedInstances)
	if scanError != nil {
		t.Fatal(scanError)
	}
	var instanceIDs []string
	for _, fact := range facts {
		if instanceID, isState := strings.CutSuffix(strings.TrimPrefix(fact.Key, types.ScanObservedInstances), "/state"); isState {
			instanceIDs = append(instanceIDs, instanceID)
		}
	}
	return instanceIDs
}

// endpointCount returns how many endpoints there are.
func (cluster *exclusiveCluster) endpointCount(t *testing.T) int {
	t.Helper()
	facts, scanError := cluster.store.Scan(context.Background(), types.ScanEndpoints)
	if scanError != nil {
		t.Fatal(scanError)
	}
	return len(facts)
}

// TestRestartInPlaceLeavesServiceFirst: spec instance-stop, "Restarted in place".
func TestRestartInPlaceLeavesServiceFirst(t *testing.T) {
	t.Parallel()
	const need, recordLimit = 3 * time.Second, 1500 * time.Millisecond
	cluster, node := newLongStopCluster(t)
	instanceID := startServiceInService(t, cluster, node)
	node.runtime.endsAfter(instanceID, need)
	runAgentLoop(t, node.nodeAgent)
	cluster.put(t, types.KeyDesiredServiceConfigEnv(longStopService, "MODE"), "other")

	reasonKey := types.KeyObservedInstanceStatusReason(instanceID)
	waiting := []string{"being stopped before its restart", "killed at the latest at", "UTC"}
	if !eventuallyWithin(recordLimit, func() bool {
		return cluster.state(instanceID) == types.InstancePending && namesAll(cluster.value(reasonKey), waiting...)
	}) {
		t.Errorf("during its stop %s is %q with reason %q, want pending naming %v", instanceID,
			cluster.state(instanceID), cluster.value(reasonKey), waiting)
	}
	cluster.reconcileControllers(t)
	cluster.reconcileControllers(t)
	if !node.runtime.isRunning(instanceID) || cluster.endpointCount(t) != 0 {
		t.Errorf("old container runs %v with %d endpoints, want true with none", node.runtime.isRunning(instanceID), cluster.endpointCount(t))
	}
	if instanceIDs := cluster.instanceIDs(t); !slices.Equal(instanceIDs, []string{instanceID}) {
		t.Errorf("instances during the stop: %v, want only %s", instanceIDs, instanceID)
	}
	waitFor(t, need+longStopSetupLimit, instanceID+" running again", func() bool {
		return node.runtime.startCount(instanceID) == 2 && cluster.state(instanceID) == types.InstanceRunning
	})
	cluster.reconcileControllers(t)
	if cluster.endpointCount(t) != 1 {
		t.Errorf("%d endpoints after the restart, want 1", cluster.endpointCount(t))
	}
}

// startLongStop runs an agent with one instance that ignores its stop signal and begins to stop it.
func startLongStop(t *testing.T) (*exclusiveCluster, *exclusiveNode, *agentLoop) {
	t.Helper()
	cluster, node := newLongStopCluster(t)
	cluster.placeInstance(t, "slow-aaaa", longStopService)
	loop := runAgentLoop(t, node.nodeAgent)
	cluster.waitUntilRunning(t, node, "slow-aaaa")
	node.runtime.ignoreStopSignal("slow-aaaa")
	removePlacementOf(t, cluster.store, volumeGateNodeID, "slow-aaaa")
	waitFor(t, longStopSetupLimit, "the stop of slow-aaaa", func() bool { return node.runtime.gracefulStopCount("slow-aaaa") > 0 })
	return cluster, node, loop
}

// TestAgentStopDuringALongStop: spec instance-stop, "The agent is stopped during a long stop".
func TestAgentStopDuringALongStop(t *testing.T) {
	t.Parallel()
	_, node, loop := startLongStop(t)
	began := time.Now()
	loop.end(t)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		node.nodeAgent.StopAllWorkloads(context.Background())
	}()
	select {
	case <-stopped:
	case <-time.After(longStopAgentEndLimit):
		t.Fatalf("the agent has not ended %s after it was asked to stop", time.Since(began))
	}
	if running, listError := node.runtime.List(context.Background()); listError != nil || len(running) != 0 {
		t.Errorf("containers left after the agent's stop: %v (%v)", running, listError)
	}
}

// TestAgentRestartedDuringALongStop: spec instance-stop, "The agent is killed during a long stop".
func TestAgentRestartedDuringALongStop(t *testing.T) {
	t.Parallel()
	cluster, node, loop := startLongStop(t)
	loop.end(t)
	if !node.runtime.isRunning("slow-aaaa") {
		t.Fatal("setup: the killed agent left no container")
	}
	restarted := cluster.restartAgent(t, volumeGateNodeID)
	runAgentLoop(t, restarted.nodeAgent)
	waitFor(t, longStopSetupLimit, "the new agent's stop", func() bool { return node.runtime.gracefulStopCount("slow-aaaa") == 2 })
	if periods, _ := node.runtime.stopsOf("slow-aaaa"); periods[1] != longStopPeriod {
		t.Errorf("the new agent gave %s, want a whole period %s", periods[1], longStopPeriod)
	}
	cluster.placeInstance(t, "web-bbbb", quickService)
	if !eventuallyWithin(longStopOthersLimit, func() bool { return node.runtime.isRunning("web-bbbb") }) {
		t.Errorf("web-bbbb waits %s for the stop of the new agent", longStopOthersLimit)
	}
}
