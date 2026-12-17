// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"testing"

	"github.com/boyadzhievb/ccattler/types"
)

// TestAgentTwoInstancesOnOneNodeMountExclusiveVolume: spec persistent-volumes, "Two instances on the same
// node". An exclusive volume belongs to one node, and every instance placed on it whose service declares the
// volume may mount it: both containers start with the recorded host path, and the record names one of them.
// It passes on the base commit and guards the one-node model (no instance-level exclusivity).
func TestAgentTwoInstancesOnOneNodeMountExclusiveVolume(t *testing.T) {
	fixture := newOwnershipFixture(t)
	seedOwnershipInstance(t, fixture.memoryStore, ownershipOtherConsumerID, ownershipOtherService, volumeGateNodeID)
	ownedNode := newOwnershipNode(t, volumeGateNodeID, fixture.memoryStore, fixture.events, true)

	ownedNode.startInstance(t, ownershipFirstInstanceID)
	ownedNode.startInstance(t, ownershipOtherConsumerID)

	for _, instanceID := range []string{ownershipFirstInstanceID, ownershipOtherConsumerID} {
		if mounts := ownedNode.ownedRuntime.lastStartedVolumeMounts(instanceID); mounts[ownedNode.directory()] != attachRepairContainerPath {
			t.Errorf("instance %s started with mounts %v, want %s at %s", instanceID, mounts, ownedNode.directory(), attachRepairContainerPath)
		}
	}
	assertRecordValues(t, fixture.memoryStore, map[string]string{
		types.KeyObservedVolumeState(attachRepairVolumeName):     string(types.VolumeAttached),
		types.KeyObservedVolumeNode(attachRepairVolumeName):      volumeGateNodeID,
		types.KeyObservedVolumeMountPath(attachRepairVolumeName): ownedNode.directory(),
	})
	claimant := readFactValue(context.Background(), fixture.memoryStore, types.KeyObservedVolumeInstance(attachRepairVolumeName))
	if claimant != ownershipFirstInstanceID && claimant != ownershipOtherConsumerID {
		t.Errorf("the record names instance %q, want one of the two", claimant)
	}
}

// TestAgentExclusiveVolumeAttachesOnOneNodeOnly: spec persistent-volumes, "Two nodes". A network-backed
// exclusive volume (the simulator provider, one provider per agent as in production) has instances on
// node-1 and node-2. In either order and with both attach commits held until both agents have read, exactly
// one node attaches and starts; the other writes nothing to the record, starts nothing and names the first.
func TestAgentExclusiveVolumeAttachesOnOneNodeOnly(t *testing.T) {
	for _, order := range []string{"first", "second", "together"} {
		t.Run(order, func(t *testing.T) {
			fixture, firstNode, secondNode := networkOwnershipNodes(t)
			nodes := []*ownershipNode{firstNode, secondNode}
			infos := []placedInstanceInfo{
				placedInfoOf(t, fixture.memoryStore, volumeGateNodeID, ownershipFirstInstanceID, volumeGateServiceName),
				placedInfoOf(t, fixture.memoryStore, attachmentOtherNodeID, ownershipOtherConsumerID, ownershipOtherService),
			}
			if order != "together" {
				winner := map[string]int{"first": 0, "second": 1}[order]
				nodes[winner].startInstance(t, infos[winner].id)
				assertWaitsNamingNode(t, fixture, nodes[1-winner], infos[1-winner].id, nodes[winner].nodeID)
				assertRecordClaimedBy(t, fixture.memoryStore, nodes[winner], infos[winner].id)
				return
			}

			race := startAttachRace(t, []raceContender{reconcileContender(firstNode, infos[0]), reconcileContender(secondNode, infos[1])})
			race.release(t, order)

			winner := race.winnerIndex(t)
			assertRecordClaimedBy(t, fixture.memoryStore, nodes[winner], infos[winner].id)
			race.assertLoserWaitsForWinner(t, fixture.memoryStore, winner)
		})
	}
}
