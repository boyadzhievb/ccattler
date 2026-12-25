// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"testing"
)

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
