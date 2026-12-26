// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// drain_end_test.go drives a drain and the enabling of the node through the real controllers, scheduler and
// agents (M368).
package agent

import (
	"slices"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/types"
)

// addDrainController adds the drain controller to the cluster's controllers.
func addDrainController(cluster *exclusiveCluster) {
	cluster.controllers = append(cluster.controllers, controllers.NewDrainController())
}

// drainNode writes what "cca drain" writes and lets the cluster act.
func drainNode(t *testing.T, cluster *exclusiveCluster, nodeID string) {
	t.Helper()
	cluster.put(t, types.KeyObservedNodeState(nodeID), string(types.NodeDraining))
	cluster.put(t, types.KeyDerivedNodeDrainStarted(nodeID), "1")
	cluster.put(t, types.KeyDerivedNodeDrainInitiator(nodeID), "user:cli")
	cluster.settle(t)
}

// enableNode writes what "cca enable-node" writes and lets the cluster act.
func enableNode(t *testing.T, cluster *exclusiveCluster, nodeID string) {
	t.Helper()
	cluster.put(t, types.KeyObservedNodeState(nodeID), string(types.NodeAlive))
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

	cluster.put(t, types.KeyObservedNodeState(before.node), string(types.NodeDraining))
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
