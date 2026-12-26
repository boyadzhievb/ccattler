// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// group_node_loss_test.go drives a drain and a node failure of a service group
// through the real controllers, scheduler and agents (M370).
package agent

import (
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/types"
)

// groupSidecarService is the second service of the group under test.
const groupSidecarService = "proxy"

// newGroupCluster returns a cluster of two nodes with a group of two services, one instance each.
func newGroupCluster(t *testing.T) *exclusiveCluster {
	t.Helper()
	cluster := newReplicatedCluster(t, "1", "node-1", "node-2")
	cluster.put(t, types.KeyDesiredServiceImage(groupSidecarService), exclusiveImage)
	cluster.put(t, types.KeyDesiredServiceUpdateMinHealthyTime(groupSidecarService), "0s")
	cluster.put(t, types.KeyEffectiveServiceInstances(groupSidecarService), "1")
	cluster.put(t, types.KeyDesiredGroupProcess("frontend", exclusiveService), "true")
	cluster.put(t, types.KeyDesiredGroupProcess("frontend", groupSidecarService), "true")
	addDrainController(cluster)
	return cluster
}

// containersOn counts the running containers on the node.
func containersOn(t *testing.T, cluster *exclusiveCluster, nodeID string) int {
	t.Helper()
	statuses, listError := cluster.nodes[nodeID].runtime.List(t.Context())
	if listError != nil {
		t.Fatal(listError)
	}
	running := 0
	for _, status := range statuses {
		if status.Running {
			running++
		}
	}
	return running
}

// groupNode returns the node that runs both services' containers, "" for none.
func groupNode(t *testing.T, cluster *exclusiveCluster) string {
	t.Helper()
	for _, nodeID := range cluster.nodeIDs {
		if containersOn(t, cluster, nodeID) == 2 {
			return nodeID
		}
	}
	return ""
}

// TestGroupFollowsDrainAndNodeFailure: after its node is drained or dies, the whole group runs on the other node.
func TestGroupFollowsDrainAndNodeFailure(t *testing.T) {
	losses := map[string]func(t *testing.T, cluster *exclusiveCluster, nodeID string){
		"drain": drainNode,
		"node failure": func(t *testing.T, cluster *exclusiveCluster, nodeID string) {
			cluster.nodes[nodeID].down = true
			cluster.clockOffset += time.Hour
			cluster.settle(t)
		},
	}
	for name, lose := range losses {
		t.Run(name, func(t *testing.T) {
			cluster := newGroupCluster(t)
			cluster.settle(t)
			before := groupNode(t, cluster)
			if before == "" {
				t.Fatal("setup: the group does not run together")
			}
			other := map[string]string{"node-1": "node-2", "node-2": "node-1"}[before]

			lose(t, cluster, before)

			if running := containersOn(t, cluster, other); running != 2 {
				t.Errorf("%d containers run on %s, want both members", running, other)
			}
		})
	}
}

// TestGroupMemberWaitsForRunningSibling: while a member runs on the disabled node, the failed one's
// replacement waits, so the group is not split; it starts after enable-node.
func TestGroupMemberWaitsForRunningSibling(t *testing.T) {
	cluster := newGroupCluster(t)
	cluster.settle(t)
	node := groupNode(t, cluster)
	if node == "" {
		t.Fatal("setup: the group does not run together")
	}
	disableNode(t, cluster, node)
	var failed string
	for _, instanceID := range instanceIDs(t, cluster) {
		if cluster.value(types.KeyObservedInstanceService(instanceID)) == groupSidecarService {
			failed = instanceID
		}
	}
	cluster.put(t, types.KeyObservedInstanceState(failed), string(types.InstanceFailed))
	cluster.settle(t)

	for _, nodeID := range cluster.nodeIDs {
		if nodeID != node && containersOn(t, cluster, nodeID) != 0 {
			t.Errorf("a member runs on %s while its sibling runs on %s", nodeID, node)
		}
	}
	enableNode(t, cluster, node)
	if running := containersOn(t, cluster, node); running != 2 {
		t.Errorf("%d containers run on %s after enable-node, want 2", running, node)
	}
}
