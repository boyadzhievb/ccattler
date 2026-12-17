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

// raceContender is one agent of an attach race: what it runs and which of its commits is held.
type raceContender struct {
	node       *ownershipNode                         // node is the agent's node.
	instanceID string                                 // instanceID is the instance whose claim of the volume is raced.
	run        func()                                 // run drives the agent until it commits or gives up.
	commit     func([]store.Compare, []store.Op) bool // commit selects the commit that is held.
}

// attachRace is one play of agents that all read the volume's record before any commits.
type attachRace struct {
	contenders []raceContender  // contenders are the agents, in release order "first" then "second".
	barriers   []*commitBarrier // barriers hold each agent's commit.
	finished   []chan struct{}  // finished are closed when an agent's run returned.
	reached    []bool           // reached tells whether an agent held a commit at its barrier.
}

// reconcileContender returns a contender that reconciles one placed instance through reconcileDesiredInstance
// and whose held commit is its attach.
func reconcileContender(ownedNode *ownershipNode, info placedInstanceInfo) raceContender {
	return raceContender{node: ownedNode, instanceID: info.id, commit: isAttachCommit(attachRepairVolumeName),
		run: func() { ownedNode.nodeAgent.reconcileDesiredInstance(context.Background(), info) }}
}

// startAttachRace runs each contender in its own goroutine with its commit held at a barrier, and returns when
// every agent either holds its commit or finished without one (the base commit's reclaim never commits).
func startAttachRace(t *testing.T, contenders []raceContender) *attachRace {
	t.Helper()
	race := &attachRace{contenders: contenders, reached: make([]bool, len(contenders))}
	for _, contender := range contenders {
		barrier := newCommitBarrier(contender.commit)
		contender.node.faultStore.setBeforeTransaction(barrier.hook)
		race.barriers = append(race.barriers, barrier)
		finished := make(chan struct{})
		race.finished = append(race.finished, finished)
		go func(run func()) {
			defer close(finished)
			run()
		}(contender.run)
	}
	for index, contender := range contenders {
		select {
		case <-race.barriers[index].arrived:
			race.reached[index] = true
		case <-race.finished[index]:
			race.reached[index] = len(race.barriers[index].arrived) > 0
		case <-time.After(attachmentBarrierTimeout):
			t.Fatalf("agent %s neither reached its commit nor finished", contender.node.nodeID)
		}
	}
	return race
}

// waitFinished waits until the agent at index returned from its run.
func (race *attachRace) waitFinished(t *testing.T, index int) {
	t.Helper()
	select {
	case <-race.finished[index]:
	case <-time.After(attachmentBarrierTimeout):
		t.Fatalf("agent %s did not finish", race.contenders[index].node.nodeID)
	}
}

// release lets the held commits run: "first" and "second" release one agent and wait for it before the other;
// "together" releases both at once. A barrier that holds nothing is released too, so no goroutine hangs.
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
	for index, contender := range race.contenders {
		starts := contender.node.ownedRuntime.startCount(contender.instanceID)
		switch {
		case starts == 1 && winner < 0:
			winner = index
		case starts != 0:
			t.Errorf("agent %s started its instance %d times, the other already started one", contender.node.nodeID, starts)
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
	loserContender := race.contenders[1-winner]
	loserNode, loserInstanceID := loserContender.node, loserContender.instanceID
	assertNoCommittedRecordWrite(t, loserNode)
	if loserNode.ownedProvider.isAttachedToNode(attachRepairVolumeName, loserNode.nodeID) {
		t.Errorf("the losing agent %s did not undo its provider attach", loserNode.nodeID)
	}
	recordAfterRace := snapshotVolumeRecord(t, factStore, attachRepairVolumeName)
	loserNode.runCycles(t, releaseCycleCount)
	assertVolumeRecordUnchanged(t, recordAfterRace, snapshotVolumeRecord(t, factStore, attachRepairVolumeName))
	if starts := loserNode.ownedRuntime.startCount(loserInstanceID); starts != 0 {
		t.Errorf("the losing agent %s started its instance %d times, want 0", loserNode.nodeID, starts)
	}
	if !reasonNames(factStore, loserInstanceID, race.contenders[winner].node.nodeID) {
		t.Errorf("the reason of the losing instance is %q, want it to name %s", readFactValue(context.Background(), factStore,
			types.KeyObservedInstanceStatusReason(loserInstanceID)), race.contenders[winner].node.nodeID)
	}
}

// assertNoCommittedRecordWrite fails when the node's logged writes include a committed write to the record.
func assertNoCommittedRecordWrite(t *testing.T, ownedNode *ownershipNode) {
	t.Helper()
	for _, write := range ownedNode.faultStore.writesTouchingVolume(attachRepairVolumeName) {
		if write.outcome == "committed" || write.kind != "transaction" {
			t.Errorf("agent %s wrote to the record (%s, %s): %v", ownedNode.nodeID, write.kind, write.outcome, write.keys)
		}
	}
}

// assertRecordClaimedBy fails unless the record says attached to the winner's node, naming its instance.
func assertRecordClaimedBy(t *testing.T, factStore store.StateStore, winnerNode *ownershipNode, winnerInstanceID string) {
	t.Helper()
	assertRecordIs(t, factStore, types.VolumeAttached, winnerNode.nodeID, winnerInstanceID, ownershipSimulatorMountPath)
}

// countCommittedRecordTransactions counts the committed transactions to the record in the nodes' write logs.
func countCommittedRecordTransactions(nodes ...*ownershipNode) int {
	committed := 0
	for _, ownedNode := range nodes {
		for _, write := range ownedNode.faultStore.writesTouchingVolume(attachRepairVolumeName) {
			if write.kind == "transaction" && write.outcome == "committed" {
				committed++
			}
		}
	}
	return committed
}

// TestAgentConcurrentReclaimOneWins: spec volume-attachment, "Two agents attempt the recovery" (user decision
// 2026-12-17, option B). The test plants the persisted state an older agent leaves after a replacement: a
// network-backed volume available on node-1 with its host path and home node, naming the stopped instance
// gate-0, while R (gate-1) runs on node-1 and S (gate-3, another service) is placed on node-2. A newly started
// agent of node-1 reclaims the record for R (through the running branch of the cycle) while node-2's agent
// attaches it for S. Both read, then both commit: A first, B first, and together, on every store backend.
// Exactly one conditional transaction commits. When A wins the record names R; B is refused, undoes its
// provider attach, starts nothing and waits naming node-1. When B wins the record names S and A writes nothing
// more. Qualification: the B-wins case shows only that the store arbitrates between the two record writes. It
// does not show that R gave up its mount, and it is no proof that two nodes may mount the volume at once. The
// limitation is the simulator's: it is the only provider of network-backed exclusive volumes, and a node-local
// volume would make B wait for node A instead.
func TestAgentConcurrentReclaimOneWins(t *testing.T) {
	for _, backend := range concurrentRecoveryBackends() {
		for _, order := range []string{"first", "second", "together"} {
			t.Run(backend.name+"/"+order, func(t *testing.T) {
				runReclaimRace(t, backend.openStore(t), order)
			})
		}
	}
}

// runReclaimRace plays one release order of the reclaim race on a fresh shared store.
func runReclaimRace(t *testing.T, sharedStore store.StateStore, order string) {
	t.Helper()
	seedVolumeGateInstance(t, sharedStore, attachRepairVolumeName)
	seedOwnershipInstance(t, sharedStore, ownershipOtherConsumerID, ownershipOtherService, attachmentOtherNodeID)
	events := &ownershipEventLog{}
	nodeA := newOwnershipNode(t, volumeGateNodeID, sharedStore, events, false)
	nodeA.startInstance(t, ownershipFirstInstanceID)
	plantRecordClaimedBy(t, sharedStore, types.VolumeAvailable, volumeGateNodeID, ownershipStoppedInstanceID,
		ownershipSimulatorMountPath, types.VolumeLocalityNetwork)
	plantVolumeRecord(t, sharedStore, map[string]string{types.KeyObservedVolumeHomeNode(attachRepairVolumeName): volumeGateNodeID})
	nodeA.startAgentProcess(t)
	nodeB := newOwnershipNode(t, attachmentOtherNodeID, sharedStore, events, false)
	nodeA.faultStore.resetWriteLog()
	infoB := placedInfoOf(t, sharedStore, attachmentOtherNodeID, ownershipOtherConsumerID, ownershipOtherService)
	var cycleError error
	contenderA := raceContender{node: nodeA, instanceID: ownershipFirstInstanceID,
		commit: isCommitPuttingState(attachRepairVolumeName, types.VolumeAttached, ownershipFirstInstanceID),
		run:    func() { cycleError = nodeA.nodeAgent.executeReconciliationCycle(context.Background()) }}
	contenderB := reconcileContender(nodeB, infoB)
	contenderB.commit = isCommitPuttingState(attachRepairVolumeName, types.VolumeAttached, ownershipOtherConsumerID)

	race := startAttachRace(t, []raceContender{contenderA, contenderB})
	if !race.reached[0] {
		t.Errorf("A's reclaim never reached its commit")
	}
	race.release(t, order)

	if cycleError != nil {
		t.Fatalf("A's cycle: %v", cycleError)
	}
	if committed := countCommittedRecordTransactions(nodeA, nodeB); committed != 1 {
		t.Errorf("%d transactions committed to the record, want exactly 1", committed)
	}
	assertReclaimRaceOutcome(t, sharedStore, race, order)
}

// assertReclaimRaceOutcome checks the winner against the release order and the loser's behaviour.
func assertReclaimRaceOutcome(t *testing.T, sharedStore store.StateStore, race *attachRace, order string) {
	t.Helper()
	nodeA, nodeB := race.contenders[0].node, race.contenders[1].node
	winnerNode := readFactValue(context.Background(), sharedStore, types.KeyObservedVolumeNode(attachRepairVolumeName))
	switch winnerNode {
	case nodeA.nodeID:
		if order == "second" {
			t.Error("A won although B's commit was released first")
		}
		assertRecordClaimedBy(t, sharedStore, nodeA, ownershipFirstInstanceID)
		race.assertLoserWaitsForWinner(t, sharedStore, 0)
	case nodeB.nodeID:
		if order == "first" {
			t.Error("B won although A's commit was released first")
		}
		assertRecordClaimedBy(t, sharedStore, nodeB, ownershipOtherConsumerID)
		assertNoCommittedRecordWrite(t, nodeA)
		recordAfterRace := snapshotVolumeRecord(t, sharedStore, attachRepairVolumeName)
		nodeA.faultStore.resetWriteLog()
		nodeA.runCycles(t, releaseCycleCount)
		assertVolumeRecordUnchanged(t, recordAfterRace, snapshotVolumeRecord(t, sharedStore, attachRepairVolumeName))
		if writes := nodeA.faultStore.writesTouchingVolume(attachRepairVolumeName); len(writes) != 0 {
			t.Errorf("A wrote to the record %d times in later cycles, want 0: %v", len(writes), writes)
		}
	default:
		t.Errorf("the record names node %q, want %s or %s", winnerNode, nodeA.nodeID, nodeB.nodeID)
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

// TestAgentLeavesStaleRecordWithoutConsumer: spec volume-attachment, "A stale record with no consumer on its
// node is left alone" (user condition 4). The test plants the persisted state an older agent leaves: a
// node-local volume with its data on node-1, `available` naming a stopped instance, or `attached` naming an
// instance that is not placed. No instance on node-1 declares the volume; an instance on node-2 does. The agent
// of node-1 starts a new process and runs several cycles, node-2's agent reconciles. Uncertain ownership
// moves and discards nothing: every key of the record keeps its value, nothing writes it, node-1's provider
// is never detached, node-2 starts nothing and names node-1.
func TestAgentLeavesStaleRecordWithoutConsumer(t *testing.T) {
	for _, testCase := range []struct {
		name  string            // name of the subcase
		plant map[string]string // plant is what the older agent left in the record
	}{
		{name: "available_naming_stopped", plant: map[string]string{
			types.KeyObservedVolumeState(attachRepairVolumeName):    string(types.VolumeAvailable),
			types.KeyObservedVolumeInstance(attachRepairVolumeName): ownershipStoppedInstanceID,
		}},
		{name: "attached_naming_unplaced", plant: map[string]string{
			types.KeyObservedVolumeState(attachRepairVolumeName):    string(types.VolumeAttached),
			types.KeyObservedVolumeInstance(attachRepairVolumeName): ownershipStoppedInstanceID,
		}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newOwnershipFixture(t)
			removePlacementOf(t, fixture.memoryStore, volumeGateNodeID, ownershipFirstInstanceID)
			seedOwnershipInstance(t, fixture.memoryStore, ownershipOtherConsumerID, ownershipOtherService, attachmentOtherNodeID)
			nodeN := newOwnershipNode(t, volumeGateNodeID, fixture.memoryStore, fixture.events, true)
			nodeM := newOwnershipNode(t, attachmentOtherNodeID, fixture.memoryStore, fixture.events, true)
			ensureDirectory(t, nodeN.directory())
			plantRecordClaimedBy(t, fixture.memoryStore, types.VolumeAvailable, volumeGateNodeID, ownershipStoppedInstanceID,
				nodeN.directory(), types.VolumeLocalityNode)
			plantVolumeRecord(t, fixture.memoryStore, testCase.plant)
			recordBefore := snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName)
			nodeN.faultStore.resetWriteLog()

			nodeN.runCycles(t, releaseCycleCount)
			assertWaitsNamingNode(t, fixture, nodeM, ownershipOtherConsumerID, volumeGateNodeID)

			assertVolumeRecordUnchanged(t, recordBefore, snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName))
			if writes := nodeN.faultStore.writesTouchingVolume(attachRepairVolumeName); len(writes) != 0 {
				t.Errorf("node-1 wrote to the record %d times, want 0: %v", len(writes), writes)
			}
			if detaches := nodeN.ownedProvider.detachCount(attachRepairVolumeName); detaches != 0 {
				t.Errorf("node-1's provider DetachVolume called %d times, want 0", detaches)
			}
		})
	}
}
