// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"errors"
	"testing"

	"github.com/boyadzhievb/ccattler/types"
)

const (
	releaseSecondNodeID = "node-2"            // releaseSecondNodeID is the node of the waiting instance.
	releaseNetworkPath  = "/mnt/volumes/data" // releaseNetworkPath is the simulator provider's path of the volume.
)

// unwantedPair returns two nodes where node-1 still runs two containers on the network volume, the record
// naming the first, and an instance on node-2 waits. Neither container is wanted any more.
func unwantedPair(t *testing.T) (*exclusiveCluster, *exclusiveNode, *exclusiveNode) {
	t.Helper()
	cluster := newExclusiveCluster(t, false, volumeGateNodeID, releaseSecondNodeID)
	node, secondNode := cluster.nodes[volumeGateNodeID], cluster.nodes[releaseSecondNodeID]
	for _, instanceID := range []string{waitOldID, waitNewID} {
		cluster.place(t, instanceID, exclusiveService)
		node.startContainerDirectly(t, instanceID, releaseNetworkPath)
	}
	plantRecordClaimedBy(t, cluster.store, types.VolumeAttached, volumeGateNodeID, waitOldID, releaseNetworkPath, types.VolumeLocalityNetwork)
	cluster.cycles(t)
	seedOwnershipInstance(t, cluster.store, waitThirdID, exclusiveService, releaseSecondNodeID)
	return cluster, node, secondNode
}

// cycleBoth runs cycles of both agents and fails when the waiting instance runs while wantWaiting is set.
func cycleBoth(t *testing.T, node *exclusiveNode, secondNode *exclusiveNode, wantWaiting bool) {
	t.Helper()
	for range releaseCycleCount {
		runVolumeGateCycles(t, node.nodeAgent, 1)
		runVolumeGateCycles(t, secondNode.nodeAgent, 1)
	}
	if running := secondNode.runtime.isRunning(waitThirdID); running == wantWaiting {
		t.Fatalf("the instance on the second node runs = %v, want %v", running, !wantWaiting)
	}
}

// TestAgentNeverReleasesVolumeInUse: spec volume-attachment, "A volume still used on the node". Two containers
// that are no longer wanted have a network volume: the second node starts only after both have ended.
func TestAgentNeverReleasesVolumeInUse(t *testing.T) {
	for _, testCase := range []struct {
		name     string // name describes the case.
		stuckID  string // stuckID is the container whose stop fails, so it is removed second.
		restarts bool   // restarts replaces the agent between the two removals.
	}{
		{name: "named_owner_removed_first", stuckID: waitNewID},
		{name: "other_removed_first", stuckID: waitOldID},
		{name: "named_owner_removed_first_agent_restarted", stuckID: waitNewID, restarts: true},
		{name: "other_removed_first_agent_restarted", stuckID: waitOldID, restarts: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			cluster, node, secondNode := unwantedPair(t)
			node.runtime.failStopOf(testCase.stuckID, errors.New("injected stop failure"))
			removePlacementOf(t, cluster.store, volumeGateNodeID, waitOldID)
			removePlacementOf(t, cluster.store, volumeGateNodeID, waitNewID)
			cycleBoth(t, node, secondNode, true)
			if testCase.restarts {
				node = cluster.restartAgent(t, volumeGateNodeID)
				cycleBoth(t, node, secondNode, true)
			}
			if state := cluster.value(types.KeyObservedVolumeState(attachRepairVolumeName)); state == string(types.VolumeAvailable) {
				t.Error("the volume is available while a container has it")
			}

			node.runtime.failStopOf(testCase.stuckID, nil)
			cycleBoth(t, node, secondNode, false)
		})
	}
}

// TestAgentKeepsClaimWhenMountsUnreadableAfterRemoval: the mounts are read after the container is removed; an
// unreadable report keeps the claim until it can be read.
func TestAgentKeepsClaimWhenMountsUnreadableAfterRemoval(t *testing.T) {
	cluster, node, secondNode := unwantedPair(t)
	node.runtime.exit(waitNewID)
	if stopError := node.runtime.SimulatorRuntime.Stop(context.Background(), waitNewID); stopError != nil {
		t.Fatal(stopError)
	}
	removePlacementOf(t, cluster.store, volumeGateNodeID, waitNewID)
	node.runtime.setOnStop(func(string) { node.runtime.setMountsError(errors.New("injected mount report failure")) })
	removePlacementOf(t, cluster.store, volumeGateNodeID, waitOldID)
	cycleBoth(t, node, secondNode, true)

	node.runtime.setOnStop(nil)
	node.runtime.setMountsError(nil)
	cycleBoth(t, node, secondNode, false)
}
