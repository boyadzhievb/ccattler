// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/store"
)

// recoveryContender is one agent of the concurrent recovery test.
type recoveryContender struct {
	nodeID      string             // nodeID is the node of the agent.
	nodeAgent   *Agent             // nodeAgent is the agent.
	faultStore  *volumeFaultStore  // faultStore is the agent's logging view of the shared store.
	gateRuntime *volumeGateRuntime // gateRuntime counts this agent's starts.
	directory   string             // directory is the host path this agent's provider would record.
	info        placedInstanceInfo // info is the placement this agent read: current for the placed node, from before the move for the other.
	barrier     *commitBarrier     // barrier holds this agent's attach commit; nil when the agent commits freely.
	finished    chan struct{}      // finished is closed when the agent's reconcile call returned.
}

// newRecoveryContender returns an agent of nodeID on the shared store with its own local-path provider;
// its attach commit is held at a barrier.
func newRecoveryContender(t *testing.T, nodeID string, sharedStore store.StateStore, info placedInstanceInfo) *recoveryContender {
	t.Helper()
	contender := &recoveryContender{
		nodeID: nodeID, faultStore: &volumeFaultStore{StateStore: sharedStore}, gateRuntime: newVolumeGateRuntime(),
		info: info, finished: make(chan struct{}),
	}
	contender.nodeAgent, contender.directory = newLocalPathAgentOnNode(t, nodeID, contender.faultStore, contender.gateRuntime)
	contender.barrier = newCommitBarrier(isAttachCommit(attachRepairVolumeName))
	contender.faultStore.setBeforeTransaction(contender.barrier.hook)
	return contender
}

// reconcileInBackground runs the agent's reconcile of the instance in its own goroutine.
func (contender *recoveryContender) reconcileInBackground() {
	go func() {
		defer close(contender.finished)
		contender.nodeAgent.reconcileDesiredInstance(context.Background(), contender.info)
	}()
}

// waitHeldOrFinished waits until the contender's commit is held, or its reconcile ended (a base
// without the transaction never holds); it fails the test after attachmentBarrierTimeout.
func (contender *recoveryContender) waitHeldOrFinished(t *testing.T) {
	t.Helper()
	select {
	case <-contender.barrier.arrived:
	case <-contender.finished:
	case <-time.After(attachmentBarrierTimeout):
		t.Fatalf("agent %s neither reached its commit nor finished", contender.nodeID)
	}
}

// waitFinished waits until the contender's reconcile returned.
func (contender *recoveryContender) waitFinished(t *testing.T) {
	t.Helper()
	select {
	case <-contender.finished:
	case <-time.After(attachmentBarrierTimeout):
		t.Fatalf("agent %s did not finish", contender.nodeID)
	}
}

// TestAgentConcurrentRecoveryOnlyPlacedNodeClaims: spec volume-attachment, "Two
// agents recover the same record". The test plants the persisted state an older agent leaves (attached, no node); it does
// not reproduce the interruption. Agent B holds the placement it read before the instance moved
// from B to A. Both agents are held at their attach commit, so both read the record before either
// commits; they are then released in each order and together. The winner must be A, the placed
// node; B must attempt the attach transaction, be refused, commit nothing and start nothing. It
// runs on every store backend.
func TestAgentConcurrentRecoveryOnlyPlacedNodeClaims(t *testing.T) {
	for _, backend := range concurrentRecoveryBackends() {
		for _, testCase := range []struct {
			name         string // name of the commit order
			releaseOrder string // releaseOrder is "placed_first", "stale_first" or "together"
		}{
			{name: "placed_node_commits_first", releaseOrder: "placed_first"},
			{name: "stale_node_commits_first", releaseOrder: "stale_first"},
			{name: "commits_released_together", releaseOrder: "together"},
		} {
			t.Run(backend.name+"/"+testCase.name, func(t *testing.T) {
				runConcurrentRecovery(t, backend.openStore(t), testCase.releaseOrder)
			})
		}
	}
}

// releaseContenders lets the held commits run in the given order, waiting for the first agent to
// finish before the second is released unless both go together.
func releaseContenders(t *testing.T, placedNode *recoveryContender, staleNode *recoveryContender, releaseOrder string) {
	t.Helper()
	switch releaseOrder {
	case "placed_first":
		close(placedNode.barrier.release)
		placedNode.waitFinished(t)
		close(staleNode.barrier.release)
	case "stale_first":
		close(staleNode.barrier.release)
		staleNode.waitFinished(t)
		close(placedNode.barrier.release)
	default:
		close(placedNode.barrier.release)
		close(staleNode.barrier.release)
	}
}

// assertStaleNodeWasRefused fails unless the stale node attempted the attach transaction, was
// refused, committed no transaction and wrote nothing to the record outside a transaction.
func assertStaleNodeWasRefused(t *testing.T, staleNode *recoveryContender) {
	t.Helper()
	attempts := 0
	for _, write := range staleNode.faultStore.writesTouchingVolume(attachRepairVolumeName) {
		switch {
		case write.kind != "transaction":
			t.Errorf("stale node %s wrote to the record with a %s of %v, want only a refused transaction", staleNode.nodeID, write.kind, write.keys)
		case write.outcome == "committed":
			t.Errorf("stale node %s committed a transaction on %v, want none", staleNode.nodeID, write.keys)
		case write.outcome == "refused":
			attempts++
		}
	}
	if attempts == 0 {
		t.Errorf("stale node %s attempted no attach transaction that the store refused, want at least one", staleNode.nodeID)
	}
}

// runConcurrentRecovery plays one commit order on a fresh shared store and asserts that node A won.
func runConcurrentRecovery(t *testing.T, sharedStore store.StateStore, releaseOrder string) {
	t.Helper()
	seedVolumeGateInstance(t, sharedStore, attachRepairVolumeName)
	plantAttachedWithoutNode(t, sharedStore)
	staleRevision := movePlacementTo(t, sharedStore, volumeGateNodeID, attachmentOtherNodeID)
	placedRevision := movePlacementTo(t, sharedStore, attachmentOtherNodeID, volumeGateNodeID)
	placedNode := newRecoveryContender(t, volumeGateNodeID, sharedStore,
		placedInstanceInfo{id: volumeGateInstanceID, service: volumeGateServiceName, placementRevision: placedRevision})
	staleNode := newRecoveryContender(t, attachmentOtherNodeID, sharedStore,
		placedInstanceInfo{id: volumeGateInstanceID, service: volumeGateServiceName, placementRevision: staleRevision})
	contenders := []*recoveryContender{placedNode, staleNode}

	for _, contender := range contenders {
		contender.reconcileInBackground()
	}
	for _, contender := range contenders {
		contender.waitHeldOrFinished(t)
	}
	releaseContenders(t, placedNode, staleNode, releaseOrder)
	for _, contender := range contenders {
		contender.waitFinished(t)
	}

	assertRecordAttachedHere(t, sharedStore, placedNode.directory)
	if starts := placedNode.gateRuntime.startCount(volumeGateInstanceID); starts != 1 {
		t.Errorf("placed node %s: runtime Start called %d times, want 1", placedNode.nodeID, starts)
	}
	if starts := staleNode.gateRuntime.startCount(volumeGateInstanceID); starts != 0 {
		t.Errorf("stale node %s: runtime Start called %d times, want 0", staleNode.nodeID, starts)
	}
	assertStaleNodeWasRefused(t, staleNode)
	recordAfterRace := snapshotVolumeRecord(t, sharedStore, attachRepairVolumeName)
	for cycleIndex := 0; cycleIndex < volumeGateCycleCount; cycleIndex++ {
		if cycleError := staleNode.nodeAgent.executeReconciliationCycle(context.Background()); cycleError != nil {
			t.Fatal(cycleError)
		}
	}
	assertVolumeRecordUnchanged(t, recordAfterRace, snapshotVolumeRecord(t, sharedStore, attachRepairVolumeName))
	if starts := staleNode.gateRuntime.startCount(volumeGateInstanceID); starts != 0 {
		t.Errorf("stale node %s: runtime Start called %d times in later cycles, want 0", staleNode.nodeID, starts)
	}
}
