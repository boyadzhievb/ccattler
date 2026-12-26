// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// drain_end_test.go drives a drain and the enabling of the node through the real controllers, scheduler and
// agents (M368).
package agent

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// addDrainController adds the drain controller to the cluster's controllers.
func addDrainController(cluster *exclusiveCluster) {
	cluster.controllers = append(cluster.controllers, controllers.NewDrainController())
}

// drainNode writes what "cca drain" writes and lets the cluster act.
func drainNode(t *testing.T, cluster *exclusiveCluster, nodeID string) {
	t.Helper()
	cluster.put(t, types.KeyDesiredNodeAdministrativeState(nodeID), string(types.NodeAdministrativeDraining))
	cluster.put(t, types.KeyDerivedNodeDrainStarted(nodeID), "1")
	cluster.put(t, types.KeyDerivedNodeDrainInitiator(nodeID), "user:cli")
	cluster.settle(t)
}

// drainOnly records the draining decision and nothing else; no controller acts yet.
func drainOnly(t *testing.T, cluster *exclusiveCluster, nodeID string) {
	t.Helper()
	cluster.put(t, types.KeyDesiredNodeAdministrativeState(nodeID), string(types.NodeAdministrativeDraining))
}

// allowNode deletes the administrative state, as "cca enable-node" does; nothing acts yet.
func allowNode(t *testing.T, cluster *exclusiveCluster, nodeID string) {
	t.Helper()
	deleteError := cluster.store.Delete(t.Context(), types.KeyDesiredNodeAdministrativeState(nodeID))
	if deleteError != nil && !errors.Is(deleteError, store.ErrKeyNotFound) {
		t.Fatal(deleteError)
	}
}

// enableNode writes what "cca enable-node" writes and lets the cluster act.
func enableNode(t *testing.T, cluster *exclusiveCluster, nodeID string) {
	t.Helper()
	allowNode(t, cluster, nodeID)
	cluster.settle(t)
}

// assertNoDrainFacts fails when anything of the node's drain is left.
func assertNoDrainFacts(t *testing.T, cluster *exclusiveCluster, nodeID string) {
	t.Helper()
	for _, key := range []string{types.KeyDerivedNodeDrainStarted(nodeID), types.KeyDerivedNodeDrainInitiator(nodeID),
		types.KeyDerivedNodeDrainComplete(nodeID)} {
		if value := cluster.value(key); value != "" {
			t.Errorf("%s is still %q", key, value)
		}
	}
	for _, instanceID := range instanceIDs(t, cluster) {
		if cluster.value(types.KeyDerivedNodeDrainEvict(nodeID, instanceID)) != "" {
			t.Errorf("the eviction mark of %s is still there", instanceID)
		}
	}
}

// assertStopped fails when any node has a running container of the instance.
func assertStopped(t *testing.T, cluster *exclusiveCluster, instanceID string) {
	t.Helper()
	for nodeID, node := range cluster.nodes {
		if status, statusError := node.runtime.Status(t.Context(), instanceID); statusError == nil && status.Running {
			t.Errorf("%s runs on %s", instanceID, nodeID)
		}
	}
}

// drainedStatefulCluster returns a cluster whose one stateful instance was evicted by a drain of its node.
func drainedStatefulCluster(t *testing.T) (*exclusiveCluster, string, instanceIdentity) {
	t.Helper()
	cluster := newStatefulCluster(t, "1", "node-1", "node-2")
	addDrainController(cluster)
	cluster.settle(t)
	instanceID := statefulInstanceID("0")
	assertRuns(t, cluster, instanceID)
	before := identityOf(cluster, instanceID)
	drainNode(t, cluster, before.node)
	assertStopped(t, cluster, instanceID)
	if state := cluster.value(types.KeyObservedInstanceState(instanceID)); state != string(types.InstancePending) {
		t.Fatalf("setup: the evicted instance is %q, want pending", state)
	}
	return cluster, instanceID, before
}

// TestEnabledNodeRunsDrainedStatefulInstance: spec node-drain, "Stateful instance after a drain" (M368).
func TestEnabledNodeRunsDrainedStatefulInstance(t *testing.T) {
	cluster, instanceID, before := drainedStatefulCluster(t)

	enableNode(t, cluster, before.node)

	assertNoDrainFacts(t, cluster, before.node)
	assertRuns(t, cluster, instanceID)
	if after := identityOf(cluster, instanceID); after.node != before.node {
		t.Errorf("runs on %s, was on %s", after.node, before.node)
	}
	if got := instanceIDs(t, cluster); !slices.Equal(got, []string{instanceID}) {
		t.Errorf("instances are %v, want only %s", got, instanceID)
	}
}

// TestSecondDrainEvictsAgain: spec node-drain, "Drained again" (M368).
func TestSecondDrainEvictsAgain(t *testing.T) {
	cluster, instanceID, before := drainedStatefulCluster(t)
	enableNode(t, cluster, before.node)
	assertRuns(t, cluster, instanceID)

	drainOnly(t, cluster, before.node)
	cluster.reconcileControllers(t)
	if cluster.value(types.KeyDerivedNodeDrainComplete(before.node)) != "" {
		t.Error("the second drain counts as complete while the instance is active")
	}
	if cluster.value(types.KeyDerivedNodeDrainEvict(before.node, instanceID)) == "" {
		t.Error("the instance is not marked again")
	}
	cluster.settle(t)

	assertStopped(t, cluster, instanceID)
	if cluster.value(types.KeyDerivedNodeDrainEvict(before.node, instanceID)) == "" {
		t.Error("the mark of the second drain is gone")
	}
}

// TestEnabledNodeRespectsVolumeOwnership: spec node-drain, "Volume of the evicted instance is used elsewhere"
// (M368 D3, M358).
func TestEnabledNodeRespectsVolumeOwnership(t *testing.T) {
	cluster := newExclusiveCluster(t, false, "node-1", "node-2")
	declareStateful(t, cluster)
	addDrainController(cluster)
	instanceID, node := cluster.startFirstInstance(t)
	nodeID := node.runtime.nodeID
	drainNode(t, cluster, nodeID)
	assertStopped(t, cluster, instanceID)
	cluster.put(t, types.KeyDesiredServiceImage("other"), exclusiveImage)
	cluster.put(t, types.KeyDesiredServiceVolume("other", attachRepairVolumeName), exclusiveMountPath)
	cluster.put(t, types.KeyEffectiveServiceInstances("other"), "1")
	cluster.settle(t)
	claimant := cluster.value(types.KeyObservedVolumeInstance(attachRepairVolumeName))
	if claimant == "" || claimant == instanceID {
		t.Fatalf("setup: the volume is claimed by %q, want the other instance", claimant)
	}
	starts := node.runtime.startCount(instanceID)

	enableNode(t, cluster, nodeID)

	assertNoDrainFacts(t, cluster, nodeID)
	assertStopped(t, cluster, instanceID)
	if got := node.runtime.startCount(instanceID); got != starts {
		t.Errorf("%s was started %d more times", instanceID, got-starts)
	}
	reason := cluster.value(types.KeyObservedInstanceStatusReason(instanceID))
	if !strings.HasPrefix(reason, volumeWaitReasonPrefix) || !strings.Contains(reason, attachRepairVolumeName) {
		t.Errorf("reason %q, want it to wait for the volume that %s has", reason, claimant)
	}
	cluster.recorder.assertNoOverlap(t)
}

// TestEnabledNodeDoesNotReviveReplacedInstance: spec node-drain, "Stateless instance after a drain" (M368).
func TestEnabledNodeDoesNotReviveReplacedInstance(t *testing.T) {
	cluster := newExclusiveCluster(t, false, "node-1", "node-2")
	addDrainController(cluster)
	instanceID, node := cluster.startFirstInstance(t)
	nodeID := node.runtime.nodeID
	drainNode(t, cluster, nodeID)
	assertStopped(t, cluster, instanceID)
	replacements := cluster.recorder.running()
	if len(replacements) != 1 || replacements[0].nodeID == nodeID {
		t.Fatalf("setup: not replaced elsewhere: %+v", replacements)
	}
	starts := node.runtime.startCount(instanceID)

	enableNode(t, cluster, nodeID)

	assertNoDrainFacts(t, cluster, nodeID)
	assertStopped(t, cluster, instanceID)
	if got := node.runtime.startCount(instanceID); got != starts {
		t.Errorf("%s was started %d more times", instanceID, got-starts)
	}
	cluster.recorder.assertNoOverlap(t)
}

// budgetCluster returns three nodes with three running instances under "min_available 2".
func budgetCluster(t *testing.T, stateful bool) *exclusiveCluster {
	t.Helper()
	cluster := newReplicatedCluster(t, "3", "node-1", "node-2", "node-3")
	if stateful {
		declareStateful(t, cluster)
	}
	cluster.put(t, types.KeyDesiredServiceInstances(exclusiveService), "3")
	cluster.put(t, types.KeyDesiredServiceDisruptionMinAvailable(exclusiveService), "2")
	addDrainController(cluster)
	cluster.settle(t)
	if running := runningContainers(t, cluster); running != 3 {
		t.Fatalf("setup: %d containers run, want 3", running)
	}
	return cluster
}

// runningContainers counts the running containers of all nodes.
func runningContainers(t *testing.T, cluster *exclusiveCluster) int {
	t.Helper()
	running := 0
	for _, node := range cluster.nodes {
		statuses, listError := node.runtime.List(t.Context())
		if listError != nil {
			t.Fatal(listError)
		}
		for _, status := range statuses {
			if status.Running {
				running++
			}
		}
	}
	return running
}

// stepKeeping steps the controllers and then each given node's agent, and fails as soon as fewer than two
// containers run.
func stepKeeping(t *testing.T, cluster *exclusiveCluster, steps int, agentNodeIDs ...string) {
	t.Helper()
	for range steps {
		cluster.reconcileControllers(t)
		for _, nodeID := range agentNodeIDs {
			runVolumeGateCycles(t, cluster.nodes[nodeID].nodeAgent, 1)
			if running := runningContainers(t, cluster); running < 2 {
				t.Fatalf("only %d containers run under min_available 2", running)
			}
		}
	}
}

// assertDrainComplete fails unless the drain of the node is reported complete.
func assertDrainComplete(t *testing.T, cluster *exclusiveCluster, nodeID string) {
	t.Helper()
	if cluster.value(types.KeyDerivedNodeDrainComplete(nodeID)) != "true" {
		t.Errorf("the drain of %s is not complete", nodeID)
	}
}

// nodesOfTwoInstances returns the first two nodes that have a container.
func nodesOfTwoInstances(t *testing.T, cluster *exclusiveCluster) (string, string) {
	t.Helper()
	var occupied []string
	for _, nodeID := range cluster.nodeIDs {
		if statuses, listError := cluster.nodes[nodeID].runtime.List(t.Context()); listError == nil && len(statuses) > 0 {
			occupied = append(occupied, nodeID)
		}
	}
	if len(occupied) < 2 {
		t.Fatalf("setup: the instances are on %v only", occupied)
	}
	return occupied[0], occupied[1]
}

// TestConsecutiveDrainsKeepMinAvailable: spec node-drain, "Two nodes drained one after the other" and "Two nodes
// drained at the same time" (M368 D6). The running containers are counted after every agent cycle.
func TestConsecutiveDrainsKeepMinAvailable(t *testing.T) {
	for _, kind := range []string{"stateful", "stateless"} {
		for name, controllerPassesBetween := range map[string]int{"enabled_at_once": 0, "enabled_cycles_before": 3} {
			t.Run(kind+"_"+name, func(t *testing.T) {
				cluster := budgetCluster(t, kind == "stateful")
				first, second := nodesOfTwoInstances(t, cluster)
				drainOnly(t, cluster, first)
				stepKeeping(t, cluster, 2, first) // only its agent acts: the evicted instance does not run yet
				allowNode(t, cluster, first)
				for range controllerPassesBetween {
					cluster.reconcileControllers(t)
				}
				drainOnly(t, cluster, second)
				others := slices.DeleteFunc(slices.Clone(cluster.nodeIDs), func(nodeID string) bool { return nodeID == first })
				stepKeeping(t, cluster, 6, others...) // the first node's agent is slow

				stepKeeping(t, cluster, exclusiveSettleSteps, cluster.nodeIDs...)

				assertDrainComplete(t, cluster, second)
			})
		}
		t.Run(kind+"_enabled_mid_stop", func(t *testing.T) {
			checkStoppingInstanceAfterEnable(t, kind == "stateful")
		})
		t.Run("both_at_once/"+kind, func(t *testing.T) {
			cluster := budgetCluster(t, kind == "stateful")
			first, second := nodesOfTwoInstances(t, cluster)
			drainOnly(t, cluster, first)
			drainOnly(t, cluster, second)

			stepKeeping(t, cluster, exclusiveSettleSteps, cluster.nodeIDs...)

			if kind == "stateful" { // the evicted instance runs only on its own node: that node is enabled again
				if cluster.value(types.KeyDerivedNodeDrainComplete(second)) != "" {
					t.Error("the second drain is complete while the budget blocks it")
				}
				allowNode(t, cluster, first)
				stepKeeping(t, cluster, exclusiveSettleSteps, cluster.nodeIDs...)
			} else {
				assertDrainComplete(t, cluster, first)
			}
			assertDrainComplete(t, cluster, second)
		})
	}
}

// checkStoppingInstanceAfterEnable enables a drained node while its agent is inside the stop of the evicted
// instance, drains a second node and counts the running containers after every agent cycle.
func checkStoppingInstanceAfterEnable(t *testing.T, stateful bool) {
	t.Helper()
	cluster := budgetCluster(t, stateful)
	first, second := nodesOfTwoInstances(t, cluster)
	statuses, listError := cluster.nodes[first].runtime.List(t.Context())
	if listError != nil || len(statuses) != 1 {
		t.Fatalf("setup: %s has %v (%v), want one container", first, statuses, listError)
	}
	stopping := statuses[0].ID
	entered, proceed, finished := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	cluster.nodes[first].runtime.setOnStop(func(string) {
		close(entered)
		<-proceed
	})
	drainOnly(t, cluster, first)
	cluster.reconcileControllers(t)
	go func() { finished <- cluster.nodes[first].nodeAgent.executeReconciliationCycle(context.Background()) }()
	<-entered

	allowNode(t, cluster, first)
	drainOnly(t, cluster, second)
	others := slices.DeleteFunc(slices.Clone(cluster.nodeIDs), func(nodeID string) bool { return nodeID == first })
	stepKeeping(t, cluster, 6, others...)
	if state := cluster.value(types.KeyObservedInstanceState(stopping)); state != string(types.InstanceRunning) {
		t.Errorf("setup: the stopping instance is %q, want running", state)
	}
	if cluster.value(types.KeyDerivedNodeDrainEvict(first, stopping)) == "" {
		t.Error("the mark of the instance that is being stopped is gone")
	}

	close(proceed)
	if cycleError := <-finished; cycleError != nil {
		t.Fatal(cycleError)
	}
	cluster.nodes[first].runtime.setOnStop(nil)
	if running := runningContainers(t, cluster); running < 2 {
		t.Fatalf("only %d containers run after the stop", running)
	}
	stepKeeping(t, cluster, exclusiveSettleSteps, cluster.nodeIDs...)

	assertDrainComplete(t, cluster, second)
	if cluster.value(types.KeyDerivedNodeDrainEvict(first, stopping)) != "" {
		t.Error("the mark is still there")
	}
}

// TestStoppingInstanceIsNotAvailableAfterEnable: spec node-drain, "Drain cancelled while an instance is being
// stopped" (M368 D8).
func TestStoppingInstanceIsNotAvailableAfterEnable(t *testing.T) {
	checkStoppingInstanceAfterEnable(t, true)
}

// disableNode writes what "cca disable-node" writes and lets the cluster act.
func disableNode(t *testing.T, cluster *exclusiveCluster, nodeID string) {
	t.Helper()
	cluster.put(t, types.KeyDesiredNodeAdministrativeState(nodeID), string(types.NodeAdministrativeDisabled))
	cluster.settle(t)
}
