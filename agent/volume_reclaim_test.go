// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// attachRace is one play of two agents that both read the volume's record before either commits its attach.
type attachRace struct {
	nodes    []*ownershipNode     // nodes are the two agents, in release order "first" then "second".
	infos    []placedInstanceInfo // infos are the placements the agents read.
	barriers []*commitBarrier     // barriers hold each agent's attach commit.
	finished []chan struct{}      // finished are closed when an agent's reconcile call returned.
}

// startAttachRace runs the reconcile of each instance in its own goroutine, with the attach commit of each agent
// held at a barrier, and returns when both agents reached their commit or finished.
func startAttachRace(t *testing.T, nodes []*ownershipNode, infos []placedInstanceInfo) *attachRace {
	t.Helper()
	race := &attachRace{nodes: nodes, infos: infos}
	for index, ownedNode := range nodes {
		barrier := newCommitBarrier(isAttachCommit(attachRepairVolumeName))
		ownedNode.faultStore.setBeforeTransaction(barrier.hook)
		race.barriers = append(race.barriers, barrier)
		finished := make(chan struct{})
		race.finished = append(race.finished, finished)
		go func(raceIndex int) {
			defer close(finished)
			race.nodes[raceIndex].nodeAgent.reconcileDesiredInstance(context.Background(), race.infos[raceIndex])
		}(index)
	}
	for index := range nodes {
		select {
		case <-race.barriers[index].arrived:
		case <-race.finished[index]:
		case <-time.After(attachmentBarrierTimeout):
			t.Fatalf("agent %s neither reached its commit nor finished", nodes[index].nodeID)
		}
	}
	return race
}

// waitFinished waits until the agent at index returned from its reconcile call.
func (race *attachRace) waitFinished(t *testing.T, index int) {
	t.Helper()
	select {
	case <-race.finished[index]:
	case <-time.After(attachmentBarrierTimeout):
		t.Fatalf("agent %s did not finish", race.nodes[index].nodeID)
	}
}

// release lets the held commits run: "first" and "second" release one agent and wait for it before the other;
// "together" releases both at once.
func (race *attachRace) release(t *testing.T, order string) {
	t.Helper()
	switch order {
	case "first":
		close(race.barriers[0].release)
		race.waitFinished(t, 0)
		close(race.barriers[1].release)
	case "second":
		close(race.barriers[1].release)
		race.waitFinished(t, 1)
		close(race.barriers[0].release)
	default:
		close(race.barriers[0].release)
		close(race.barriers[1].release)
	}
	race.waitFinished(t, 0)
	race.waitFinished(t, 1)
}

// winnerIndex returns the index of the one agent that started its instance; the test fails unless exactly one did.
func (race *attachRace) winnerIndex(t *testing.T) int {
	t.Helper()
	winner := -1
	for index, ownedNode := range race.nodes {
		starts := ownedNode.ownedRuntime.startCount(race.infos[index].id)
		switch {
		case starts == 1 && winner < 0:
			winner = index
		case starts != 0:
			t.Errorf("agent %s started its instance %d times, the other already started one", ownedNode.nodeID, starts)
		}
	}
	if winner < 0 {
		t.Fatal("no agent started its instance")
	}
	return winner
}

// assertLoserWaitsForWinner fails unless the loser committed nothing to the record, undid its provider attach,
// started nothing, and in later cycles waits with a reason that names the winner's node.
func (race *attachRace) assertLoserWaitsForWinner(t *testing.T, factStore store.StateStore, winner int) {
	t.Helper()
	loser := 1 - winner
	loserNode, loserInfo := race.nodes[loser], race.infos[loser]
	for _, write := range loserNode.faultStore.writesTouchingVolume(attachRepairVolumeName) {
		if write.outcome == "committed" {
			t.Errorf("the losing agent %s committed a write to the record: %v", loserNode.nodeID, write.keys)
		}
	}
	if loserNode.ownedProvider.isAttachedToNode(attachRepairVolumeName, loserNode.nodeID) {
		t.Errorf("the losing agent %s did not undo its provider attach", loserNode.nodeID)
	}
	recordAfterRace := snapshotVolumeRecord(t, factStore, attachRepairVolumeName)
	loserNode.runCycles(t, releaseCycleCount)
	assertVolumeRecordUnchanged(t, recordAfterRace, snapshotVolumeRecord(t, factStore, attachRepairVolumeName))
	if starts := loserNode.ownedRuntime.startCount(loserInfo.id); starts != 0 {
		t.Errorf("the losing agent %s started its instance %d times, want 0", loserNode.nodeID, starts)
	}
	if !reasonNames(factStore, loserInfo.id, race.nodes[winner].nodeID) {
		t.Errorf("the reason of the losing instance is %q, want it to name %s", readFactValue(context.Background(), factStore,
			types.KeyObservedInstanceStatusReason(loserInfo.id)), race.nodes[winner].nodeID)
	}
}

// assertRecordClaimedBy fails unless the record says attached to the winner's node, naming its instance.
func assertRecordClaimedBy(t *testing.T, factStore store.StateStore, winnerNode *ownershipNode, winnerInfo placedInstanceInfo) {
	t.Helper()
	assertRecordIs(t, factStore, types.VolumeAttached, winnerNode.nodeID, winnerInfo.id, ownershipSimulatorMountPath)
}

// TestAgentConcurrentReclaimOneWins: spec volume-attachment, "Two agents attempt the recovery". The test
// plants a network-backed record available naming a stopped instance (the persisted state an older agent
// leaves) and two instances of two services on two nodes. Both agents read the record, then both commit,
// released in each order and together, on every store backend. Exactly one transaction commits; the other is
// refused, undoes its provider attach, saves nothing, starts nothing and waits naming the winner's node.
func TestAgentConcurrentReclaimOneWins(t *testing.T) {
	for _, backend := range concurrentRecoveryBackends() {
		for _, order := range []string{"first", "second", "together"} {
			t.Run(backend.name+"/"+order, func(t *testing.T) {
				sharedStore := backend.openStore(t)
				seedVolumeGateInstance(t, sharedStore, attachRepairVolumeName)
				seedOwnershipInstance(t, sharedStore, ownershipOtherConsumerID, ownershipOtherService, attachmentOtherNodeID)
				plantVolumeRecord(t, sharedStore, map[string]string{
					types.KeyObservedVolumeState(attachRepairVolumeName):    string(types.VolumeAvailable),
					types.KeyObservedVolumeInstance(attachRepairVolumeName): ownershipStoppedInstanceID,
				})
				events := &ownershipEventLog{}
				firstNode := newOwnershipNode(t, volumeGateNodeID, sharedStore, events, false)
				secondNode := newOwnershipNode(t, attachmentOtherNodeID, sharedStore, events, false)
				infos := []placedInstanceInfo{
					placedInfoOf(t, sharedStore, volumeGateNodeID, ownershipFirstInstanceID, volumeGateServiceName),
					placedInfoOf(t, sharedStore, attachmentOtherNodeID, ownershipOtherConsumerID, ownershipOtherService),
				}

				race := startAttachRace(t, []*ownershipNode{firstNode, secondNode}, infos)
				race.release(t, order)

				winner := race.winnerIndex(t)
				assertRecordClaimedBy(t, sharedStore, race.nodes[winner], infos[winner])
				committed := 0
				for _, ownedNode := range race.nodes {
					for _, write := range ownedNode.faultStore.writesTouchingVolume(attachRepairVolumeName) {
						if write.outcome == "committed" {
							committed++
						}
					}
				}
				if committed != 1 {
					t.Errorf("%d transactions committed to the record, want exactly 1", committed)
				}
				race.assertLoserWaitsForWinner(t, sharedStore, winner)
			})
		}
	}
}

// TestAgentReclaimsLegacyRecordOfRunningInstance: spec volume-attachment, "A running instance after an
// upgrade". Each subtest plants the persisted state an older agent leaves after a replacement (the running
// instance has the volume mounted; the record names an instance that is not placed here): it does not
// reproduce how the older agent wrote it. An agent of this version claims the record for the running
// instance without restarting it, and later cycles write nothing.
func TestAgentReclaimsLegacyRecordOfRunningInstance(t *testing.T) {
	for _, testCase := range []struct {
		name  string            // name of the subcase
		plant map[string]string // plant is what the older agent left in the record
	}{
		{name: "available_naming_stopped", plant: map[string]string{
			types.KeyObservedVolumeState(attachRepairVolumeName):    string(types.VolumeAvailable),
			types.KeyObservedVolumeInstance(attachRepairVolumeName): ownershipStoppedInstanceID,
		}},
		{name: "attached_naming_unplaced", plant: map[string]string{
			types.KeyObservedVolumeInstance(attachRepairVolumeName): ownershipStoppedInstanceID,
		}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			fixture, ownedNode := startedOwnershipNode(t, true)
			plantVolumeRecord(t, fixture.memoryStore, testCase.plant)

			ownedNode.startAgentProcess(t)
			ownedNode.faultStore.resetWriteLog()
			ownedNode.runCycles(t, releaseCycleCount)

			assertRecordIs(t, fixture.memoryStore, types.VolumeAttached, volumeGateNodeID, ownershipFirstInstanceID, ownedNode.directory())
			assertRecordValues(t, fixture.memoryStore, map[string]string{types.KeyObservedVolumeHomeNode(attachRepairVolumeName): volumeGateNodeID})
			if starts, stops := ownedNode.ownedRuntime.startCount(ownershipFirstInstanceID), ownedNode.ownedRuntime.stopCount(ownershipFirstInstanceID); starts != 1 || stops != 0 {
				t.Errorf("runtime Start called %d times and Stop %d times for the running instance, want 1 and 0", starts, stops)
			}
			recordAfterReclaim := snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName)
			ownedNode.faultStore.resetWriteLog()
			ownedNode.runCycles(t, releaseCycleCount)
			assertVolumeRecordUnchanged(t, recordAfterReclaim, snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName))
			if writes := ownedNode.faultStore.writesTouchingVolume(attachRepairVolumeName); len(writes) != 0 {
				t.Errorf("%d later writes to the record, want 0: %v", len(writes), writes)
			}
		})
	}
}

// TestAgentNeverReclaimsRecordOfAnotherNode: spec volume-attachment, "A record on another node naming a
// stopped instance". The test plants a network-backed record attached to node-2 naming a stopped instance:
// the agent of node-1 writes nothing, starts nothing and names node-2. It passes on the base commit, which
// already keeps the instance waiting; it guards the reclaim.
func TestAgentNeverReclaimsRecordOfAnotherNode(t *testing.T) {
	fixture := newOwnershipFixture(t)
	ownedNode := newOwnershipNode(t, volumeGateNodeID, fixture.memoryStore, fixture.events, false)
	plantRecordClaimedBy(t, fixture.memoryStore, types.VolumeAttached, attachmentOtherNodeID, ownershipStoppedInstanceID,
		ownershipSimulatorMountPath, types.VolumeLocalityNetwork)

	assertWaitsNamingNode(t, fixture, ownedNode, ownershipFirstInstanceID, attachmentOtherNodeID)
}
