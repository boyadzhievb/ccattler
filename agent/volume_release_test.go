// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/boyadzhievb/ccattler/storage"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

const (
	// releaseCycleCount is how many cycles a release test runs to show that a state is stable or that a release finishes.
	releaseCycleCount = 5

	// releaseForeignInstanceID is an instance another writer puts into the record.
	releaseForeignInstanceID = "gate-9"
)

// startedOwnershipNode returns a fixture and an agent of node-1 that has started the seeded instance
// gate-1, so the record says attached to node-1 naming it.
func startedOwnershipNode(t *testing.T, localPath bool) (*ownershipFixture, *ownershipNode) {
	t.Helper()
	fixture := newOwnershipFixture(t)
	ownedNode := newOwnershipNode(t, volumeGateNodeID, fixture.memoryStore, fixture.events, localPath)
	ownedNode.startInstance(t, ownershipFirstInstanceID)
	return fixture, ownedNode
}

// assertReleasedRecord fails unless the record is available on node-1 with no instance, keeping the host path.
func assertReleasedRecord(t *testing.T, factStore store.StateStore, hostPath string) {
	t.Helper()
	assertRecordIs(t, factStore, types.VolumeAvailable, volumeGateNodeID, "", hostPath)
}

// TestAgentStoppedInstanceCannotReleaseOthersAttachment: spec volume-attachment, "A stopping instance
// releases only its own attachment". The test plants the persisted state of a record naming another
// instance, another node, or no instance; it does not reproduce how that state came about. The stopping
// instance leaves every key of the record as it is, and the volume stays attached at the provider.
func TestAgentStoppedInstanceCannotReleaseOthersAttachment(t *testing.T) {
	for _, testCase := range []struct {
		name  string                                         // name of the subcase
		plant func(t *testing.T, factStore store.StateStore) // plant changes the record the first instance made
		extra bool                                           // extra starts a real replacement before the record is planted
	}{
		{name: "other_instance", extra: true, plant: func(t *testing.T, factStore store.StateStore) {
			plantVolumeRecord(t, factStore, map[string]string{types.KeyObservedVolumeInstance(attachRepairVolumeName): ownershipReplacementInstanceID})
		}},
		{name: "other_node", plant: func(t *testing.T, factStore store.StateStore) {
			plantVolumeRecord(t, factStore, map[string]string{types.KeyObservedVolumeNode(attachRepairVolumeName): attachmentOtherNodeID})
		}},
		{name: "no_instance", plant: func(t *testing.T, factStore store.StateStore) {
			plantVolumeRecord(t, factStore, map[string]string{types.KeyObservedVolumeState(attachRepairVolumeName): string(types.VolumeAvailable)})
			deleteVolumeKeys(t, factStore, types.KeyObservedVolumeInstance(attachRepairVolumeName))
		}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			fixture, ownedNode := startedOwnershipNode(t, true)
			if testCase.extra {
				seedOwnershipInstance(t, fixture.memoryStore, ownershipReplacementInstanceID, volumeGateServiceName, volumeGateNodeID)
				ownedNode.plantRunningContainer(t, ownershipReplacementInstanceID) // left running by an earlier version (M358)
			}
			testCase.plant(t, fixture.memoryStore)
			recordBefore := snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName)
			ownedNode.faultStore.resetWriteLog()

			removePlacementOf(t, fixture.memoryStore, volumeGateNodeID, ownershipFirstInstanceID)
			ownedNode.runCycles(t, releaseCycleCount)

			if stops := ownedNode.ownedRuntime.stopCount(ownershipFirstInstanceID); stops != 1 {
				t.Errorf("runtime Stop for the old instance called %d times, want 1 (it is removed)", stops)
			}
			assertVolumeRecordUnchanged(t, recordBefore, snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName))
			if writes := ownedNode.faultStore.writesTouchingVolume(attachRepairVolumeName); len(writes) != 0 {
				t.Errorf("%d writes to the record, want 0: %v", len(writes), writes)
			}
			if detaches := ownedNode.ownedProvider.detachCount(attachRepairVolumeName); detaches != 0 {
				t.Errorf("provider DetachVolume called %d times, want 0", detaches)
			}
			if testCase.extra && (!ownedNode.ownedRuntime.isRunning(ownershipReplacementInstanceID) ||
				ownedNode.ownedRuntime.stopCount(ownershipReplacementInstanceID) != 0) {
				t.Error("the replacement does not keep running with its mount")
			}
		})
	}
}

// TestAgentReleaseDetachesAfterContainerStops: spec volume-attachment, "The order of a release". The record
// says detaching when the runtime's stop is called, the provider detach follows the stop, and the record then
// says available with no instance, keeping node, host path, home node and locality.
func TestAgentReleaseDetachesAfterContainerStops(t *testing.T) {
	fixture, ownedNode := startedOwnershipNode(t, true)
	var recordAtStop map[string]volumeRecordEntry
	ownedNode.ownedRuntime.setOnStop(func(instanceID string) {
		if instanceID == ownershipFirstInstanceID {
			recordAtStop = snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName)
		}
	})

	removePlacementOf(t, fixture.memoryStore, volumeGateNodeID, ownershipFirstInstanceID)
	ownedNode.runCycles(t, releaseCycleCount)

	stopIndex, detachIndex := fixture.events.indexOf("stop "+ownershipFirstInstanceID), fixture.events.indexOf("detach "+attachRepairVolumeName)
	if stopIndex < 0 || detachIndex < 0 || detachIndex < stopIndex {
		t.Errorf("the provider detach (event %d) must follow the container stop (event %d)", detachIndex, stopIndex)
	}
	for key, want := range map[string]string{
		types.KeyObservedVolumeState(attachRepairVolumeName):    string(types.VolumeDetaching),
		types.KeyObservedVolumeNode(attachRepairVolumeName):     volumeGateNodeID,
		types.KeyObservedVolumeInstance(attachRepairVolumeName): ownershipFirstInstanceID,
	} {
		if got := recordAtStop[key].value; got != want {
			t.Errorf("when the runtime stop was called, %s = %q, want %q", key, got, want)
		}
	}
	assertReleasedRecord(t, fixture.memoryStore, ownedNode.directory())
	assertRecordValues(t, fixture.memoryStore, map[string]string{
		types.KeyObservedVolumeHomeNode(attachRepairVolumeName): volumeGateNodeID,
		types.KeyObservedVolumeLocality(attachRepairVolumeName): string(types.VolumeLocalityNode),
	})
}

// networkOwnershipNodes returns a fixture with the simulator provider on node-1 (the agent that started the
// seeded instance) and on node-2, where instance gate-3 of service web declares the volume. One provider per
// agent, as in production: only the store keeps the volume on one node.
func networkOwnershipNodes(t *testing.T) (*ownershipFixture, *ownershipNode, *ownershipNode) {
	t.Helper()
	fixture := newOwnershipFixture(t)
	seedOwnershipInstance(t, fixture.memoryStore, ownershipOtherConsumerID, ownershipOtherService, attachmentOtherNodeID)
	firstNode := newOwnershipNode(t, volumeGateNodeID, fixture.memoryStore, fixture.events, false)
	secondNode := newOwnershipNode(t, attachmentOtherNodeID, fixture.memoryStore, fixture.events, false)
	return fixture, firstNode, secondNode
}

// assertWaitsNamingNode fails unless the waiting node's agent leaves the record as it is, starts nothing and
// publishes a reason that names nodeID.
func assertWaitsNamingNode(t *testing.T, fixture *ownershipFixture, waitingNode *ownershipNode, instanceID string, nodeID string) {
	t.Helper()
	recordBefore := snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName)
	startsBefore := waitingNode.ownedRuntime.startCount(instanceID)
	waitingNode.faultStore.resetWriteLog()
	waitingNode.runCycles(t, releaseCycleCount)
	if writes := waitingNode.faultStore.writesTouchingVolume(attachRepairVolumeName); len(writes) != 0 {
		t.Errorf("%s wrote to the record %d times while it waits, want 0: %v", waitingNode.nodeID, len(writes), writes)
	}
	assertVolumeRecordUnchanged(t, recordBefore, snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName))
	if starts := waitingNode.ownedRuntime.startCount(instanceID); starts != startsBefore {
		t.Errorf("runtime Start on %s called %d times, want %d", waitingNode.nodeID, starts, startsBefore)
	}
	if !reasonNames(fixture.memoryStore, instanceID, nodeID) {
		t.Errorf("the reason on %s is %q, want it to name %s", waitingNode.nodeID,
			readFactValue(context.Background(), fixture.memoryStore, types.KeyObservedInstanceStatusReason(instanceID)), nodeID)
	}
}

// TestAgentReleaseRetriedAfterProviderDetachFails: spec volume-attachment, "The provider detach fails". A
// network-backed volume stays detaching on node-1 while its provider detach fails; node-2 waits and names
// node-1; once the detach succeeds node-1 saves available and node-2 attaches and starts.
func TestAgentReleaseRetriedAfterProviderDetachFails(t *testing.T) {
	fixture, firstNode, secondNode := networkOwnershipNodes(t)
	firstNode.startInstance(t, ownershipFirstInstanceID)
	firstNode.ownedProvider.failDetach(errors.New("provider detach failed"))

	removePlacementOf(t, fixture.memoryStore, volumeGateNodeID, ownershipFirstInstanceID)
	firstNode.runCycles(t, releaseCycleCount)

	assertRecordIs(t, fixture.memoryStore, types.VolumeDetaching, volumeGateNodeID, ownershipFirstInstanceID, ownershipSimulatorMountPath)
	assertWaitsNamingNode(t, fixture, secondNode, ownershipOtherConsumerID, volumeGateNodeID)

	firstNode.ownedProvider.failDetach(nil)
	firstNode.runCycles(t, releaseCycleCount)
	assertReleasedRecord(t, fixture.memoryStore, ownershipSimulatorMountPath)
	if !runCyclesUntil(t, secondNode.nodeAgent, func() bool { return secondNode.ownedRuntime.startCount(ownershipOtherConsumerID) > 0 }) {
		t.Fatal("the instance on node-2 did not start after the release finished")
	}
	assertRecordIs(t, fixture.memoryStore, types.VolumeAttached, attachmentOtherNodeID, ownershipOtherConsumerID, ownershipSimulatorMountPath)
}

// TestAgentFinishesInterruptedReleaseAfterRestart: spec volume-attachment, "The agent crashes after removing
// the container" and "A crash leaves the release unfinished while a consumer runs on the node". Each subtest
// plants the persisted state such a crash leaves (the record detaching, no container of the old instance); it
// does not reproduce the crash. The restarted agent has a fresh provider.
func TestAgentFinishesInterruptedReleaseAfterRestart(t *testing.T) {
	for _, providerHoldsVolume := range []struct {
		name   string // name of the subcase
		attach bool   // attach makes the restarted provider still hold the volume (the crash came before its detach)
	}{{name: "before_provider_detach", attach: true}, {name: "after_provider_detach"}} {
		t.Run(providerHoldsVolume.name, func(t *testing.T) {
			fixture, _, secondNode := networkOwnershipNodes(t)
			removePlacementOf(t, fixture.memoryStore, volumeGateNodeID, ownershipFirstInstanceID)
			plantRecordClaimedBy(t, fixture.memoryStore, types.VolumeDetaching, volumeGateNodeID, ownershipFirstInstanceID,
				ownershipSimulatorMountPath, types.VolumeLocalityNetwork)
			assertWaitsNamingNode(t, fixture, secondNode, ownershipOtherConsumerID, volumeGateNodeID)

			restartedNode := newOwnershipNode(t, volumeGateNodeID, fixture.memoryStore, fixture.events, false)
			ctx := context.Background()
			if createError := restartedNode.ownedProvider.CreateVolume(ctx, attachRepairVolumeName, 0); createError != nil {
				t.Fatal(createError)
			}
			if providerHoldsVolume.attach {
				if _, attachError := restartedNode.ownedProvider.AttachVolume(ctx, attachRepairVolumeName, volumeGateNodeID); attachError != nil {
					t.Fatal(attachError)
				}
			}
			restartedNode.faultStore.resetWriteLog()
			restartedNode.runCycles(t, releaseCycleCount)

			assertReleasedRecord(t, fixture.memoryStore, ownershipSimulatorMountPath)
			if detaches := restartedNode.ownedProvider.detachCount(attachRepairVolumeName); detaches == 0 {
				t.Error("the restarted agent did not repeat the provider detach")
			}
			if restartedNode.ownedProvider.isAttachedToNode(attachRepairVolumeName, volumeGateNodeID) {
				t.Error("the provider still holds the volume on node-1")
			}
			assertFinalizeComparesRecord(t, restartedNode.faultStore)
			if !runCyclesUntil(t, secondNode.nodeAgent, func() bool { return secondNode.ownedRuntime.startCount(ownershipOtherConsumerID) > 0 }) {
				t.Fatal("the instance on node-2 did not start after the restarted agent finished the release")
			}
			assertRecordIs(t, fixture.memoryStore, types.VolumeAttached, attachmentOtherNodeID, ownershipOtherConsumerID, ownershipSimulatorMountPath)
		})
	}
	t.Run("consumer_running", func(t *testing.T) {
		fixture := newOwnershipFixture(t)
		seedOwnershipInstance(t, fixture.memoryStore, ownershipOtherConsumerID, ownershipOtherService, volumeGateNodeID)
		removePlacementOf(t, fixture.memoryStore, volumeGateNodeID, ownershipFirstInstanceID)
		ownedNode := newOwnershipNode(t, volumeGateNodeID, fixture.memoryStore, fixture.events, false)
		ownedNode.startInstance(t, ownershipOtherConsumerID)
		plantRecordClaimedBy(t, fixture.memoryStore, types.VolumeDetaching, volumeGateNodeID, ownershipFirstInstanceID,
			ownershipSimulatorMountPath, types.VolumeLocalityNetwork)

		ownedNode.startAgentProcess(t)
		ownedNode.faultStore.resetWriteLog()
		ownedNode.runCycles(t, releaseCycleCount)

		assertRecordIs(t, fixture.memoryStore, types.VolumeAttached, volumeGateNodeID, ownershipOtherConsumerID, ownershipSimulatorMountPath)
		if putsStateAvailable(ownedNode.faultStore, attachRepairVolumeName) {
			t.Error("available was saved while a consumer runs on the node")
		}
		if !ownedNode.ownedRuntime.isRunning(ownershipOtherConsumerID) || ownedNode.ownedRuntime.stopCount(ownershipOtherConsumerID) != 0 {
			t.Error("the consumer does not keep running with the mount")
		}
		if starts := ownedNode.ownedRuntime.startCount(ownershipOtherConsumerID); starts != 1 {
			t.Errorf("runtime Start for the consumer called %d times, want 1", starts)
		}
	})
}

// assertFinalizeComparesRecord checks every logged write that saves available: none may be a plain put, every
// transaction among them, whatever its outcome, must compare every key of the volume's record
// (types.ExclusiveVolumeRecordKeys), and at least one must have committed. A later bypass (a plain put or a
// partial compare after a correct finalize) therefore fails it too.
func assertFinalizeComparesRecord(t *testing.T, faultStore *volumeFaultStore) {
	t.Helper()
	committed := false
	for _, write := range faultStore.writesTouchingVolume(attachRepairVolumeName) {
		if write.puts[types.KeyObservedVolumeState(attachRepairVolumeName)] != string(types.VolumeAvailable) {
			continue
		}
		if write.kind != "transaction" {
			t.Errorf("available was saved by a %s, want a transaction", write.kind)
			continue
		}
		committed = committed || write.outcome == "committed"
		comparedKeys := make(map[string]bool, len(write.compareKeys))
		for _, key := range write.compareKeys {
			comparedKeys[key] = true
		}
		for _, key := range types.ExclusiveVolumeRecordKeys(attachRepairVolumeName) {
			if !comparedKeys[key] {
				t.Errorf("a transaction that saved available (%s) does not compare %s", write.outcome, key)
			}
		}
	}
	if !committed {
		t.Error("no committed transaction saved available")
	}
}

// TestAgentKeepsDetachingWhileContainerRuns: spec volume-attachment, "The container keeps running after the
// stop". The runtime's stop fails and leaves the container running: the record stays detaching, available is
// never saved, and once the stop succeeds the release finishes.
func TestAgentKeepsDetachingWhileContainerRuns(t *testing.T) {
	fixture, ownedNode := startedOwnershipNode(t, true)
	ownedNode.ownedRuntime.failStopOf(ownershipFirstInstanceID, errors.New("the runtime cannot remove the container"))
	ownedNode.faultStore.resetWriteLog()

	removePlacementOf(t, fixture.memoryStore, volumeGateNodeID, ownershipFirstInstanceID)
	ownedNode.runCycles(t, releaseCycleCount)

	assertRecordIs(t, fixture.memoryStore, types.VolumeDetaching, volumeGateNodeID, ownershipFirstInstanceID, ownedNode.directory())
	if putsStateAvailable(ownedNode.faultStore, attachRepairVolumeName) {
		t.Error("available was saved while the container still runs")
	}
	if !ownedNode.ownedRuntime.isRunning(ownershipFirstInstanceID) {
		t.Fatal("setup: the failing stop did not leave the container running")
	}

	ownedNode.ownedRuntime.failStopOf(ownershipFirstInstanceID, nil)
	ownedNode.runCycles(t, releaseCycleCount)
	assertReleasedRecord(t, fixture.memoryStore, ownedNode.directory())
}

// TestAgentReleaseRefusedWhenRecordChanged: spec volume-attachment, "The record changes during the release"
// and "A key outside the ownership changes before the release is saved". Another writer changes the record
// before the release's detaching write, and before its available write. A change of ownership is refused
// and never overwritten, and the provider is not detached again. A change of only the size
// (size_before_available) keeps the release pending: the same cycle writes no other available, and a later cycle
// finalizes from a fresh read of the whole record.
func TestAgentReleaseRefusedWhenRecordChanged(t *testing.T) {
	for _, testCase := range []struct {
		name         string                                 // name of the subcase
		interceptOn  func([]store.Compare, []store.Op) bool // interceptOn selects the release write that is preceded by the other writer
		otherWriter  map[string]string                      // otherWriter is what the other writer saves
		otherWriterN string                                 // otherWriterN describes the other writer in a failure message
		sizeOnly     bool                                   // sizeOnly says the other writer changes no ownership key, so the release must finish
	}{
		{name: "before_detaching", interceptOn: isCommitPuttingState(attachRepairVolumeName, types.VolumeDetaching, ""),
			otherWriter:  map[string]string{types.KeyObservedVolumeInstance(attachRepairVolumeName): releaseForeignInstanceID},
			otherWriterN: "a claim by another instance"},
		{name: "before_available", interceptOn: isCommitPuttingState(attachRepairVolumeName, types.VolumeAvailable, ""),
			otherWriter: map[string]string{
				types.KeyObservedVolumeState(attachRepairVolumeName):    string(types.VolumeAttached),
				types.KeyObservedVolumeInstance(attachRepairVolumeName): releaseForeignInstanceID,
			}, otherWriterN: "a claim of the volume after the container stopped"},
		{name: "size_before_available", interceptOn: isCommitPuttingState(attachRepairVolumeName, types.VolumeAvailable, ""),
			otherWriter:  map[string]string{types.KeyObservedVolumeSize(attachRepairVolumeName): releaseChangedSize},
			otherWriterN: "a resize of the volume", sizeOnly: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			fixture, ownedNode := startedOwnershipNode(t, true)
			var recordAfterOtherWriter map[string]volumeRecordEntry
			interceptor := newCommitInterceptor(testCase.interceptOn, func() error {
				plantVolumeRecord(t, fixture.memoryStore, testCase.otherWriter)
				recordAfterOtherWriter = snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName)
				return nil
			})
			ownedNode.faultStore.setBeforeTransaction(interceptor.hook)

			removePlacementOf(t, fixture.memoryStore, volumeGateNodeID, ownershipFirstInstanceID)
			if !runCyclesUntil(t, ownedNode.nodeAgent, interceptor.hasFired) {
				t.Fatalf("the release never reached the write that %s precedes", testCase.otherWriterN)
			}
			writesAtRefusal := len(ownedNode.faultStore.writesTouchingVolume(attachRepairVolumeName))
			detachesAtRefusal := ownedNode.ownedProvider.detachCount(attachRepairVolumeName)
			if testCase.sizeOnly {
				assertRefusedFinalizeIsNotRepeatedInCycle(t, ownedNode.faultStore)
			}
			ownedNode.runCycles(t, releaseCycleCount)

			if testCase.sizeOnly {
				assertSizeOnlyReleaseFinishedFromFreshRead(t, fixture.memoryStore, ownedNode, recordAfterOtherWriter)
				return
			}
			assertVolumeRecordUnchanged(t, recordAfterOtherWriter, snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName))
			if writes := len(ownedNode.faultStore.writesTouchingVolume(attachRepairVolumeName)); writes != writesAtRefusal {
				t.Errorf("%d writes to the record after the refusal, want none", writes-writesAtRefusal)
			}
			if detaches := ownedNode.ownedProvider.detachCount(attachRepairVolumeName); detaches != detachesAtRefusal {
				t.Errorf("provider DetachVolume called %d more times after the refusal, want 0", detaches-detachesAtRefusal)
			}
		})
	}
}

// releaseChangedSize is the size another writer saves into the record in the size-only subcase.
const releaseChangedSize = "2Gi"

// availableWrites returns the logged writes of the volume's record that put state available.
func availableWrites(faultStore *volumeFaultStore) []loggedStoreWrite {
	var writes []loggedStoreWrite
	for _, write := range faultStore.writesTouchingVolume(attachRepairVolumeName) {
		if write.puts[types.KeyObservedVolumeState(attachRepairVolumeName)] == string(types.VolumeAvailable) {
			writes = append(writes, write)
		}
	}
	return writes
}

// assertRefusedFinalizeIsNotRepeatedInCycle fails unless the cycle of the refusal holds exactly one write of
// available, a transaction the store refused.
func assertRefusedFinalizeIsNotRepeatedInCycle(t *testing.T, faultStore *volumeFaultStore) {
	t.Helper()
	writes := availableWrites(faultStore)
	if len(writes) != 1 || writes[0].kind != "transaction" || writes[0].outcome != "refused" {
		t.Errorf("writes of available in the cycle of the refusal = %v, want exactly one refused transaction", writes)
	}
}

// assertSizeOnlyReleaseFinishedFromFreshRead fails unless a later cycle committed a finalize that compares all
// 16 record keys with the size at the revision after the other writer's change (so it was built from a fresh
// read, never resent), and the record ends available with the new size and the rest unchanged.
func assertSizeOnlyReleaseFinishedFromFreshRead(t *testing.T, factStore store.StateStore, ownedNode *ownershipNode, recordAfterOtherWriter map[string]volumeRecordEntry) {
	t.Helper()
	writes := availableWrites(ownedNode.faultStore)
	if len(writes) < 2 || writes[len(writes)-1].outcome != "committed" {
		t.Fatalf("writes of available = %v, want the refused one and a later committed one", writes)
	}
	finalize := writes[len(writes)-1]
	for _, key := range types.ExclusiveVolumeRecordKeys(attachRepairVolumeName) {
		want := recordAfterOtherWriter[key].revision
		if got, compared := finalize.compareRevisions[key]; !compared || got != want {
			t.Errorf("the finalize compares %s at revision %d (compared %v), want %d", key, got, compared, want)
		}
	}
	assertReleasedRecord(t, factStore, ownedNode.directory())
	assertRecordValues(t, factStore, map[string]string{
		types.KeyObservedVolumeSize(attachRepairVolumeName):     releaseChangedSize,
		types.KeyObservedVolumeHomeNode(attachRepairVolumeName): volumeGateNodeID,
		types.KeyObservedVolumeLocality(attachRepairVolumeName): string(types.VolumeLocalityNode),
	})
	if ownedNode.ownedProvider.isAttachedToNode(attachRepairVolumeName, volumeGateNodeID) {
		t.Error("the provider still holds the volume on node-1")
	}
}

// TestAgentReleaseTransactionFailureStopsTeardown: spec volume-attachment, "The store fails the release".
// The transaction that saves detaching fails once: the record keeps every value, the runtime's stop is not
// called in that cycle, and a later cycle saves detaching, removes the instance and finishes the release.
func TestAgentReleaseTransactionFailureStopsTeardown(t *testing.T) {
	fixture, ownedNode := startedOwnershipNode(t, true)
	recordBefore := snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName)
	interceptor := newCommitInterceptor(isCommitPuttingState(attachRepairVolumeName, types.VolumeDetaching, ""),
		func() error { return errors.New("store unavailable") })
	ownedNode.faultStore.setBeforeTransaction(interceptor.hook)

	removePlacementOf(t, fixture.memoryStore, volumeGateNodeID, ownershipFirstInstanceID)
	ownedNode.runCycles(t, 1)

	if stops := ownedNode.ownedRuntime.stopCount(ownershipFirstInstanceID); stops != 0 {
		t.Errorf("runtime Stop called %d times in the cycle of the failed transaction, want 0", stops)
	}
	if !interceptor.hasFired() {
		t.Error("the release never attempted the transaction that saves detaching")
	}
	assertVolumeRecordUnchanged(t, recordBefore, snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName))

	ownedNode.runCycles(t, releaseCycleCount)
	assertReleasedRecord(t, fixture.memoryStore, ownedNode.directory())
	if ownedNode.ownedRuntime.isRunning(ownershipFirstInstanceID) {
		t.Error("the old instance was not removed by a later cycle")
	}
}

// startedWithSecondConsumer returns a started first instance and a second consumer (gate-3, service web) on
// node-1 whose running container is planted in the runtime, as an earlier version left it: this version never
// starts a second consumer (M358). The record names the first instance.
func startedWithSecondConsumer(t *testing.T) (*ownershipFixture, *ownershipNode) {
	t.Helper()
	fixture, ownedNode := startedOwnershipNode(t, true)
	seedOwnershipInstance(t, fixture.memoryStore, ownershipOtherConsumerID, ownershipOtherService, volumeGateNodeID)
	ownedNode.plantRunningContainer(t, ownershipOtherConsumerID)
	ownedNode.runCycles(t, 2) // the running branch checks the second consumer's volume once
	plantVolumeRecord(t, fixture.memoryStore, map[string]string{types.KeyObservedVolumeInstance(attachRepairVolumeName): ownershipFirstInstanceID})
	return fixture, ownedNode
}

// TestAgentHandsOverAttachmentToInstanceOnSameNode: spec volume-attachment, "Hand-over to an instance on the
// same node". One transaction saves attached and the other consumer; node, host path and home node keep their
// values; the provider is not detached and the other consumer keeps running.
func TestAgentHandsOverAttachmentToInstanceOnSameNode(t *testing.T) {
	fixture, ownedNode := startedWithSecondConsumer(t)
	ownedNode.faultStore.resetWriteLog()

	removePlacementOf(t, fixture.memoryStore, volumeGateNodeID, ownershipFirstInstanceID)
	ownedNode.runCycles(t, releaseCycleCount)

	assertRecordIs(t, fixture.memoryStore, types.VolumeAttached, volumeGateNodeID, ownershipOtherConsumerID, ownedNode.directory())
	assertRecordValues(t, fixture.memoryStore, map[string]string{types.KeyObservedVolumeHomeNode(attachRepairVolumeName): volumeGateNodeID})
	assertSingleRecordTransaction(t, ownedNode.faultStore)
	if detaches := ownedNode.ownedProvider.detachCount(attachRepairVolumeName); detaches != 0 {
		t.Errorf("provider DetachVolume called %d times, want 0", detaches)
	}
	if !ownedNode.ownedRuntime.isRunning(ownershipOtherConsumerID) || ownedNode.ownedRuntime.stopCount(ownershipOtherConsumerID) != 0 {
		t.Error("the other consumer does not keep running with the mount")
	}
	if ownedNode.ownedRuntime.isRunning(ownershipFirstInstanceID) {
		t.Error("the old instance was not removed")
	}
}

// TestAgentHandOverRefusedWhenTargetChanged: spec volume-attachment, "The other instance stops qualifying
// before the commit". The other consumer is placed elsewhere, or its declaration is deleted, between the read
// and the hand-over commit: the hand-over is refused, the record keeps its values and the old container
// stays in that cycle; the next cycle releases the volume (checked only in the placement_moved and
// declaration_removed subcases), in the latter only once the target's container, which mounts it, is gone. The mount_path_changed subcase changes only the record's host path: the
// hand-over is refused, the record keeps the other writer's values, and neither instance is stopped or restarted.
func TestAgentHandOverRefusedWhenTargetChanged(t *testing.T) {
	for _, testCase := range []struct {
		name     string                                         // name of the subcase
		change   func(t *testing.T, factStore store.StateStore) // change makes the other consumer stop qualifying, or changes the record
		onlyPath bool                                           // onlyPath says only mount_path changes between the read and the commit: the refused cycle keeps the other writer's values and stops or restarts neither the old instance nor the target
	}{
		{name: "placement_moved", change: func(t *testing.T, factStore store.StateStore) {
			movePlacementOf(t, factStore, ownershipOtherConsumerID, volumeGateNodeID, attachmentOtherNodeID)
		}},
		{name: "declaration_removed", change: func(t *testing.T, factStore store.StateStore) {
			deleteVolumeKeys(t, factStore, types.KeyDesiredServiceVolume(ownershipOtherService, attachRepairVolumeName))
		}},
		{name: "mount_path_changed", onlyPath: true, change: func(t *testing.T, factStore store.StateStore) {
			plantVolumeRecord(t, factStore, map[string]string{types.KeyObservedVolumeMountPath(attachRepairVolumeName): "/other/recorded/path"})
		}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			fixture, ownedNode := startedWithSecondConsumer(t)
			var recordAfterChange map[string]volumeRecordEntry
			interceptor := newCommitInterceptor(isCommitPuttingState(attachRepairVolumeName, types.VolumeAttached, ownershipOtherConsumerID), func() error {
				testCase.change(t, fixture.memoryStore)
				recordAfterChange = snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName)
				return nil
			})
			ownedNode.faultStore.setBeforeTransaction(interceptor.hook)

			removePlacementOf(t, fixture.memoryStore, volumeGateNodeID, ownershipFirstInstanceID)
			ownedNode.runCycles(t, 1)

			if !interceptor.hasFired() {
				t.Fatal("the release never attempted the hand-over")
			}
			assertVolumeRecordUnchanged(t, recordAfterChange, snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName))
			if stops := ownedNode.ownedRuntime.stopCount(ownershipFirstInstanceID); stops != 0 {
				t.Errorf("runtime Stop for the old instance called %d times in the refused cycle, want 0", stops)
			}
			if testCase.onlyPath {
				// The target is neither stopped nor restarted by the refusal.
				if stops, starts := ownedNode.ownedRuntime.stopCount(ownershipOtherConsumerID), ownedNode.ownedRuntime.startCount(ownershipOtherConsumerID); stops != 0 || starts != 1 {
					t.Errorf("target Stop %d times and Start %d times, want 0 and 1", stops, starts)
				}
				return
			}

			ownedNode.runCycles(t, releaseCycleCount)
			if testCase.name == "declaration_removed" {
				// The target still has the volume mounted: the claim and the provider attach stay (M358).
				assertRecordIs(t, fixture.memoryStore, types.VolumeDetaching, volumeGateNodeID, ownershipFirstInstanceID, ownedNode.directory())
				if detaches := ownedNode.ownedProvider.detachCount(attachRepairVolumeName); detaches != 0 {
					t.Errorf("provider DetachVolume called %d times while a container has the volume, want 0", detaches)
				}
				removePlacementOf(t, fixture.memoryStore, volumeGateNodeID, ownershipOtherConsumerID)
				ownedNode.runCycles(t, releaseCycleCount)
			}
			assertReleasedRecord(t, fixture.memoryStore, ownedNode.directory())
		})
	}
}

// movePlacementOf moves an instance's placement from one node to another.
func movePlacementOf(t *testing.T, factStore store.StateStore, instanceID string, fromNodeID string, toNodeID string) {
	t.Helper()
	removePlacementOf(t, factStore, fromNodeID, instanceID)
	if _, writeError := types.WritePlacement(context.Background(), factStore, types.Placement{InstanceID: instanceID, NodeID: toNodeID}); writeError != nil {
		t.Fatal(writeError)
	}
}

// TestAgentReleaseFindsVolumesWithoutInstanceServiceKey: spec volume-attachment, "Instance GC deleted the
// instance's service fact first". The old instance holds an exclusive volume and an attachment of a shared
// volume, and observed/instance/{id}/service is gone: both are still released.
func TestAgentReleaseFindsVolumesWithoutInstanceServiceKey(t *testing.T) {
	const sharedVolumeName = "shared-data"
	fixture := newOwnershipFixture(t)
	ctx := context.Background()
	plantVolumeRecord(t, fixture.memoryStore, map[string]string{
		types.KeyDesiredServiceVolume(volumeGateServiceName, sharedVolumeName): "/data/shared",
		types.KeyObservedVolumeState(sharedVolumeName):                         string(types.VolumeAvailable),
		types.KeyObservedVolumeSize(sharedVolumeName):                          "1Gi",
		types.KeyObservedVolumeType(attachRepairVolumeName):                    "local",
		types.KeyDesiredVolumeType(attachRepairVolumeName):                     "local",
	})
	nfsProvider, nfsError := storage.NewNFSStorageProvider(t.TempDir())
	localBaseDirectory := t.TempDir()
	localProvider, localError := storage.NewLocalPathStorageProvider(localBaseDirectory)
	if nfsError != nil || localError != nil {
		t.Fatal(nfsError, localError)
	}
	faultStore := &volumeFaultStore{StateStore: fixture.memoryStore}
	gateRuntime := newVolumeGateRuntime()
	nodeAgent := New(volumeGateNodeID, faultStore, gateRuntime)
	nodeAgent.SetStorageProvider(nfsProvider)
	nodeAgent.SetLocalStorageProvider(localProvider)
	if !runCyclesUntil(t, nodeAgent, func() bool { return gateRuntime.startCount(ownershipFirstInstanceID) > 0 }) {
		t.Fatal("setup: the instance was not started")
	}
	attachmentKey := types.KeyObservedVolumeAttachment(sharedVolumeName, volumeGateNodeID, ownershipFirstInstanceID)
	if _, getError := fixture.memoryStore.Get(ctx, attachmentKey); getError != nil {
		t.Fatalf("setup: the shared attachment was not recorded: %v", getError)
	}
	deleteVolumeKeys(t, fixture.memoryStore, types.KeyObservedInstanceService(ownershipFirstInstanceID))

	removePlacementOf(t, fixture.memoryStore, volumeGateNodeID, ownershipFirstInstanceID)
	runVolumeGateCycles(t, nodeAgent, releaseCycleCount)

	assertReleasedRecord(t, fixture.memoryStore, filepath.Join(localBaseDirectory, attachRepairVolumeName))
	if _, getError := fixture.memoryStore.Get(ctx, attachmentKey); getError == nil {
		t.Errorf("%s still exists after the release", attachmentKey)
	}
}

// TestAgentVolumeReadFailureStopsTeardown: spec volume-attachment, "The volume records cannot be read". While
// every read under observed/volume/ fails (Get, Scan and the one-revision scan), the old instance is not
// stopped, the record is not written and no container starts; once reads succeed, the old instance is removed
// and the volume released. On the base commit this test panics on a nil fact (agent/agent.go:2023): it is run
// alone there (tasks.md 1.2, exception).
func TestAgentVolumeReadFailureStopsTeardown(t *testing.T) {
	fixture, ownedNode := startedOwnershipNode(t, true)
	recordBefore := snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName)
	startsBefore := ownedNode.ownedRuntime.startCount(ownershipFirstInstanceID)
	ownedNode.faultStore.failReadsUnder(types.ScanObservedVolumes)
	ownedNode.faultStore.resetWriteLog()

	removePlacementOf(t, fixture.memoryStore, volumeGateNodeID, ownershipFirstInstanceID)
	ownedNode.runCycles(t, releaseCycleCount)

	if stops := ownedNode.ownedRuntime.stopCount(ownershipFirstInstanceID); stops != 0 {
		t.Errorf("runtime Stop called %d times while the volume records cannot be read, want 0", stops)
	}
	if starts := ownedNode.ownedRuntime.startCount(ownershipFirstInstanceID); starts != startsBefore {
		t.Errorf("runtime Start called %d times while reads fail, want %d", starts, startsBefore)
	}
	assertVolumeRecordUnchanged(t, recordBefore, snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName))
	if writes := ownedNode.faultStore.writesTouchingVolume(attachRepairVolumeName); len(writes) != 0 {
		t.Errorf("%d writes to the record while reads fail, want 0: %v", len(writes), writes)
	}

	ownedNode.faultStore.failReadsUnder("")
	ownedNode.runCycles(t, releaseCycleCount)
	assertReleasedRecord(t, fixture.memoryStore, ownedNode.directory())
	if ownedNode.ownedRuntime.isRunning(ownershipFirstInstanceID) {
		t.Error("the old instance was not removed once reads succeeded")
	}
}

// TestAgentRefusedHandOverUndoesOnlyItsOwnAttach: spec volume-attachment, "The other instance stops qualifying
// before the commit". A hand-over from a detaching record plants the persisted state a crash leaves (detaching
// naming a gone instance) and attaches at the provider first; a refused hand-over detaches again only what it
// attached itself. If the provider already held the volume on this node, it still holds it; if it did not, the
// attach is undone, but only once no container has the volume mounted (M358); if IsAttached cannot answer, nothing is undone (the volume may support a running consumer).
func TestAgentRefusedHandOverUndoesOnlyItsOwnAttach(t *testing.T) {
	for _, testCase := range []struct {
		name            string // name of the subcase
		heldBefore      bool   // heldBefore says the provider holds the volume on node-1 before the hand-over
		isAttachedFails bool   // isAttachedFails makes IsAttached return an error
		wantHeldAfter   bool   // wantHeldAfter says the provider still holds the volume after the refusal
		wantDetaches    int    // wantDetaches is how often DetachVolume is called
	}{
		{name: "held_before", heldBefore: true, wantHeldAfter: true, wantDetaches: 0},
		{name: "not_held_before", heldBefore: false, wantHeldAfter: false, wantDetaches: 1},
		{name: "is_attached_fails", heldBefore: false, isAttachedFails: true, wantHeldAfter: true, wantDetaches: 0},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newOwnershipFixture(t)
			seedOwnershipInstance(t, fixture.memoryStore, ownershipOtherConsumerID, ownershipOtherService, volumeGateNodeID)
			removePlacementOf(t, fixture.memoryStore, volumeGateNodeID, ownershipFirstInstanceID)
			ownedNode := newOwnershipNode(t, volumeGateNodeID, fixture.memoryStore, fixture.events, false)
			ownedNode.startInstance(t, ownershipOtherConsumerID)
			ownedNode.runCycles(t, 2) // the once-per-process reclaim of the running consumer is done
			plantRecordClaimedBy(t, fixture.memoryStore, types.VolumeDetaching, volumeGateNodeID, ownershipFirstInstanceID,
				ownershipSimulatorMountPath, types.VolumeLocalityNetwork)
			if !testCase.heldBefore {
				if detachError := ownedNode.ownedProvider.StorageProvider.DetachVolume(context.Background(), attachRepairVolumeName, volumeGateNodeID); detachError != nil {
					t.Fatal(detachError)
				}
			}
			if testCase.isAttachedFails {
				ownedNode.ownedProvider.failIsAttached(errors.New("provider cannot answer"))
			}
			interceptor := newCommitInterceptor(isCommitPuttingState(attachRepairVolumeName, types.VolumeAttached, ownershipOtherConsumerID), func() error {
				plantVolumeRecord(t, fixture.memoryStore, map[string]string{types.KeyObservedVolumeSize(attachRepairVolumeName): releaseChangedSize})
				return nil
			})
			ownedNode.faultStore.setBeforeTransaction(interceptor.hook)
			ownedNode.nodeAgent.markReleasePending(attachRepairVolumeName) // due: the next cycle sweeps

			ownedNode.runCycles(t, 1)

			if !interceptor.hasFired() {
				t.Fatal("the sweep never attempted the hand-over")
			}
			assertRecordIs(t, fixture.memoryStore, types.VolumeDetaching, volumeGateNodeID, ownershipFirstInstanceID, ownershipSimulatorMountPath)
			if testCase.name == "not_held_before" {
				// The target has the volume mounted: the attach stays until its container is gone (M358).
				if detaches := ownedNode.ownedProvider.detachCount(attachRepairVolumeName); detaches != 0 ||
					!ownedNode.ownedProvider.isAttachedToNode(attachRepairVolumeName, volumeGateNodeID) {
					t.Errorf("provider DetachVolume called %d times while the target runs, want 0 and the attach kept", detaches)
				}
				removePlacementOf(t, fixture.memoryStore, volumeGateNodeID, ownershipOtherConsumerID)
				ownedNode.runCycles(t, releaseCycleCount)
				assertRecordIs(t, fixture.memoryStore, types.VolumeAvailable, volumeGateNodeID, "", ownershipSimulatorMountPath)
			}
			if detaches := ownedNode.ownedProvider.detachCount(attachRepairVolumeName); detaches != testCase.wantDetaches {
				t.Errorf("provider DetachVolume called %d times, want %d", detaches, testCase.wantDetaches)
			}
			if held := ownedNode.ownedProvider.isAttachedToNode(attachRepairVolumeName, volumeGateNodeID); held != testCase.wantHeldAfter {
				t.Errorf("provider holds the volume on node-1 = %v, want %v", held, testCase.wantHeldAfter)
			}
		})
	}
}
