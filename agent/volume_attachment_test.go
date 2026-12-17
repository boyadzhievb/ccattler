// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// attachmentFixture is one agent on a shared store with a seeded exclusive volume and instance.
type attachmentFixture struct {
	memoryStore *store.MemoryStore // memoryStore is the real store under the fault wrapper.
	faultStore  *volumeFaultStore  // faultStore is the agent's view of the store; it logs the writes.
	gateRuntime *volumeGateRuntime // gateRuntime counts the starts of the agent's runtime.
	nodeAgent   *Agent             // nodeAgent is the agent under test.
	directory   string             // directory is the volume directory its local-path provider records (empty for a simulator agent).
}

// newAttachmentFixture seeds the instance and its available volume, and returns an agent of
// nodeID with the local-path provider (localPath) or the simulator provider.
func newAttachmentFixture(t *testing.T, nodeID string, localPath bool) *attachmentFixture {
	t.Helper()
	memoryStore := store.NewMemoryStore()
	t.Cleanup(func() { _ = memoryStore.Close() })
	fixture := &attachmentFixture{
		memoryStore: memoryStore,
		faultStore:  &volumeFaultStore{StateStore: memoryStore},
		gateRuntime: newVolumeGateRuntime(),
	}
	seedVolumeGateInstance(t, memoryStore, attachRepairVolumeName)
	if nodeID != volumeGateNodeID {
		movePlacementTo(t, memoryStore, volumeGateNodeID, nodeID)
	}
	if localPath {
		fixture.nodeAgent, fixture.directory = newLocalPathAgentOnNode(t, nodeID, fixture.faultStore, fixture.gateRuntime)
	} else {
		fixture.nodeAgent = newVolumeGateAgent(fixture.faultStore, fixture.gateRuntime, true)
	}
	return fixture
}

// plantAttachedWithoutNode plants the persisted state an older agent leaves when it stops between its
// separate writes: state attached and a size, no node, instance or host path. It does not
// reproduce the interruption (M320 D4).
func plantAttachedWithoutNode(t *testing.T, factStore store.StateStore) {
	t.Helper()
	plantVolumeRecord(t, factStore, map[string]string{types.KeyObservedVolumeState(attachRepairVolumeName): string(types.VolumeAttached)})
}

// assertRecordAttachedHere fails unless the record names node-1, the seeded instance and the
// directory as its host path, with the home node and locality of a node-local volume.
func assertRecordAttachedHere(t *testing.T, factStore store.StateStore, directory string) {
	t.Helper()
	assertRecordValues(t, factStore, map[string]string{
		types.KeyObservedVolumeState(attachRepairVolumeName):     string(types.VolumeAttached),
		types.KeyObservedVolumeNode(attachRepairVolumeName):      volumeGateNodeID,
		types.KeyObservedVolumeInstance(attachRepairVolumeName):  volumeGateInstanceID,
		types.KeyObservedVolumeMountPath(attachRepairVolumeName): directory,
		types.KeyObservedVolumeHomeNode(attachRepairVolumeName):  volumeGateNodeID,
		types.KeyObservedVolumeLocality(attachRepairVolumeName):  string(types.VolumeLocalityNode),
	})
}

// TestAgentAttachSavesWholeRecordInOneTransaction: spec volume-attachment, "An
// exclusive attachment is saved in one write". One transaction carries the whole record and
// every key of the record is compared with the placement.
func TestAgentAttachSavesWholeRecordInOneTransaction(t *testing.T) {
	for _, testCase := range []struct {
		name         string // name of the subcase
		localPath    bool   // localPath selects the node-local provider; otherwise the simulator
		wantHome     string // wantHome is the home node; empty means absent
		wantLocality string // wantLocality is the locality fact
	}{
		{name: "node_local", localPath: true, wantHome: volumeGateNodeID, wantLocality: string(types.VolumeLocalityNode)},
		{name: "network", localPath: false, wantHome: "", wantLocality: string(types.VolumeLocalityNetwork)},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newAttachmentFixture(t, volumeGateNodeID, testCase.localPath)
			fixture.faultStore.resetWriteLog()

			started := runCyclesUntil(t, fixture.nodeAgent, func() bool { return fixture.gateRuntime.startCount(volumeGateInstanceID) > 0 })

			if !started {
				t.Fatal("the instance was not started")
			}
			recordTransaction := assertSingleRecordTransaction(t, fixture.faultStore)
			comparedKeys := make(map[string]bool)
			for _, key := range recordTransaction.compareKeys {
				comparedKeys[key] = true
			}
			for _, key := range types.ExclusiveVolumeRecordKeys(attachRepairVolumeName) {
				if !comparedKeys[key] {
					t.Errorf("the attach transaction does not compare %s", key)
				}
			}
			if placementKey := types.KeyPlacementNodeInstance(volumeGateNodeID, volumeGateInstanceID); !comparedKeys[placementKey] {
				t.Errorf("the attach transaction does not compare %s", placementKey)
			}
			assertRecordValues(t, fixture.memoryStore, map[string]string{
				types.KeyObservedVolumeState(attachRepairVolumeName):           string(types.VolumeAttached),
				types.KeyObservedVolumeNode(attachRepairVolumeName):            volumeGateNodeID,
				types.KeyObservedVolumeInstance(attachRepairVolumeName):        volumeGateInstanceID,
				types.KeyObservedVolumeHomeNode(attachRepairVolumeName):        testCase.wantHome,
				types.KeyObservedVolumeLocality(attachRepairVolumeName):        testCase.wantLocality,
				types.KeyObservedVolumeMigrationSource(attachRepairVolumeName): "",
			})
			hostPath := readFactValue(context.Background(), fixture.memoryStore, types.KeyObservedVolumeMountPath(attachRepairVolumeName))
			if hostPath == "" || (testCase.localPath && hostPath != fixture.directory) {
				t.Errorf("recorded host path = %q, want %q", hostPath, fixture.directory)
			}
			if starts := fixture.gateRuntime.startCount(volumeGateInstanceID); starts != 1 {
				t.Errorf("runtime Start called %d times, want 1", starts)
			}
		})
	}
}

// TestAgentAttachRefusedWhenRecordChangedAfterRead: spec volume-attachment, "The
// record changes between the read and the commit". The test plants the persisted state an
// older agent leaves (attached, no node); another writer then changes one key
// before the agent's commit. The agent saves nothing and starts nothing.
func TestAgentAttachRefusedWhenRecordChangedAfterRead(t *testing.T) {
	for _, testCase := range []struct {
		name        string            // name of the subcase
		otherWriter map[string]string // otherWriter is what another writer stores before the commit
		wantsAttach bool              // wantsAttach says the next cycle attaches on the new record (the type change does not name another node)
	}{
		{name: "node_written", otherWriter: map[string]string{types.KeyObservedVolumeNode(attachRepairVolumeName): attachmentOtherNodeID}},
		{name: "home_node_created", otherWriter: map[string]string{types.KeyObservedVolumeHomeNode(attachRepairVolumeName): attachmentOtherNodeID}},
		{name: "type_changed", otherWriter: map[string]string{types.KeyObservedVolumeType(attachRepairVolumeName): "network"}, wantsAttach: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newAttachmentFixture(t, volumeGateNodeID, true)
			plantAttachedWithoutNode(t, fixture.memoryStore)
			var recordAfterOtherWriter map[string]volumeRecordEntry
			interceptor := newCommitInterceptor(isAttachCommit(attachRepairVolumeName), func() error {
				plantVolumeRecord(t, fixture.memoryStore, testCase.otherWriter)
				recordAfterOtherWriter = snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName)
				return nil
			})
			fixture.faultStore.setBeforeTransaction(interceptor.hook)

			reachedCommit := runCyclesUntil(t, fixture.nodeAgent, interceptor.hasFired)

			if !reachedCommit {
				t.Fatal("the attach never reached a commit transaction")
			}
			assertVolumeRecordUnchanged(t, recordAfterOtherWriter, snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName))
			assertNoRuntimeStart(t, fixture.gateRuntime)
			if testCase.wantsAttach {
				runCyclesUntil(t, fixture.nodeAgent, func() bool { return fixture.gateRuntime.startCount(volumeGateInstanceID) > 0 })
				assertRecordAttachedHere(t, fixture.memoryStore, fixture.directory)
				return
			}
			runVolumeGateCycles(t, fixture.nodeAgent, volumeGateCycleCount)
			assertVolumeRecordUnchanged(t, recordAfterOtherWriter, snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName))
			assertNoRuntimeStart(t, fixture.gateRuntime)
		})
	}
}

// TestAgentAttachRefusedAfterPlacementMoved: spec volume-attachment, "The instance
// moved off this node before the commit". The placement moves between the agent's read and its commit.
func TestAgentAttachRefusedAfterPlacementMoved(t *testing.T) {
	fixture := newAttachmentFixture(t, volumeGateNodeID, true)
	var recordAfterMove map[string]volumeRecordEntry
	interceptor := newCommitInterceptor(isAttachCommit(attachRepairVolumeName), func() error {
		movePlacementTo(t, fixture.memoryStore, volumeGateNodeID, attachmentOtherNodeID)
		recordAfterMove = snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName)
		return nil
	})
	fixture.faultStore.setBeforeTransaction(interceptor.hook)

	reachedCommit := runCyclesUntil(t, fixture.nodeAgent, interceptor.hasFired)

	if !reachedCommit {
		t.Fatal("the attach never reached a commit transaction")
	}
	runVolumeGateCycles(t, fixture.nodeAgent, volumeGateCycleCount)
	assertVolumeRecordUnchanged(t, recordAfterMove, snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName))
	assertNoRuntimeStart(t, fixture.gateRuntime)
}

// TestAgentRecoversLegacyRecordAttachedToNoNode: spec volume-attachment, "Legacy
// record attached to no node". The test plants the persisted state an older agent leaves when it
// stops between its writes; it does not reproduce the interruption.
func TestAgentRecoversLegacyRecordAttachedToNoNode(t *testing.T) {
	fixture := newAttachmentFixture(t, volumeGateNodeID, true)
	plantAttachedWithoutNode(t, fixture.memoryStore)
	fixture.faultStore.resetWriteLog()

	started := runCyclesUntil(t, fixture.nodeAgent, func() bool { return fixture.gateRuntime.startCount(volumeGateInstanceID) > 0 })

	if !started {
		t.Fatal("the instance was not started: the record attached to no node was not recovered")
	}
	assertSingleRecordTransaction(t, fixture.faultStore)
	assertRecordAttachedHere(t, fixture.memoryStore, fixture.directory)
	assertStartedWithVolumeDirectory(t, fixture.gateRuntime, fixture.directory)
}

// TestAgentRecordReadFailureIsNotMissingNode: spec volume-attachment, "The record
// cannot be read". The test plants the persisted state an older agent leaves (attached, no node);
// while reads of the record fail, nothing is written or started and the reason names the failure.
func TestAgentRecordReadFailureIsNotMissingNode(t *testing.T) {
	fixture := newAttachmentFixture(t, volumeGateNodeID, true)
	plantAttachedWithoutNode(t, fixture.memoryStore)
	recordBefore := snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName)
	fixture.faultStore.resetWriteLog()
	fixture.faultStore.failReadsUnder(types.KeyObservedVolume(attachRepairVolumeName))

	runVolumeGateCycles(t, fixture.nodeAgent, volumeGateCycleCount)

	if writes := fixture.faultStore.writesTouchingVolume(attachRepairVolumeName); len(writes) != 0 {
		t.Errorf("%d writes to the record while its reads fail, want 0: %v", len(writes), writes)
	}
	assertVolumeRecordUnchanged(t, recordBefore, snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName))
	assertNoRuntimeStart(t, fixture.gateRuntime)
	if reason := statusReasonOfSeededInstance(fixture.memoryStore); !strings.Contains(reason, "store unavailable") {
		t.Errorf("status reason = %q, want it to name the read failure %q", reason, "store unavailable")
	}

	fixture.faultStore.failReadsUnder("")
	started := runCyclesUntil(t, fixture.nodeAgent, func() bool { return fixture.gateRuntime.startCount(volumeGateInstanceID) > 0 })
	if !started {
		t.Fatal("the record was not recovered once reads succeeded")
	}
	assertRecordAttachedHere(t, fixture.memoryStore, fixture.directory)
}

// TestAgentNodeLocalAttachFollowsDataNode: spec volume-attachment, "A node-local
// volume attaches only on the node that holds its data". The records here are planted: each is
// a state an older agent leaves, with no home node.
func TestAgentNodeLocalAttachFollowsDataNode(t *testing.T) {
	t.Run("data_elsewhere", func(t *testing.T) {
		for _, testCase := range []struct {
			name    string            // name of the subcase
			planted map[string]string // planted is the record left by an older agent
		}{
			{name: "node_available", planted: map[string]string{
				types.KeyObservedVolumeNode(attachRepairVolumeName): attachmentOtherNodeID,
			}},
			{name: "node_attached", planted: map[string]string{
				types.KeyObservedVolumeState(attachRepairVolumeName):     string(types.VolumeAttached),
				types.KeyObservedVolumeNode(attachRepairVolumeName):      attachmentOtherNodeID,
				types.KeyObservedVolumeInstance(attachRepairVolumeName):  "other-1",
				types.KeyObservedVolumeMountPath(attachRepairVolumeName): "/elsewhere/data",
			}},
			{name: "migration_source_only", planted: map[string]string{
				types.KeyObservedVolumeState(attachRepairVolumeName):           string(types.VolumeMigrating),
				types.KeyObservedVolumeMigrationSource(attachRepairVolumeName): attachmentOtherNodeID,
			}},
		} {
			t.Run(testCase.name, func(t *testing.T) {
				fixture := newAttachmentFixture(t, volumeGateNodeID, true)
				plantVolumeRecord(t, fixture.memoryStore, testCase.planted)
				recordBefore := snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName)
				fixture.faultStore.resetWriteLog()

				runVolumeGateCycles(t, fixture.nodeAgent, volumeGateCycleCount)

				assertVolumeRecordUnchanged(t, recordBefore, snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName))
				assertNoRuntimeStart(t, fixture.gateRuntime)
				if reason := statusReasonOfSeededInstance(fixture.memoryStore); !strings.Contains(reason, attachmentOtherNodeID) {
					t.Errorf("status reason = %q, want it to name node %s", reason, attachmentOtherNodeID)
				}
			})
		}
	})
	t.Run("data_here", func(t *testing.T) {
		fixture := newAttachmentFixture(t, volumeGateNodeID, true)
		plantVolumeRecord(t, fixture.memoryStore, map[string]string{types.KeyObservedVolumeNode(attachRepairVolumeName): volumeGateNodeID})
		fixture.faultStore.resetWriteLog()

		started := runCyclesUntil(t, fixture.nodeAgent, func() bool { return fixture.gateRuntime.startCount(volumeGateInstanceID) > 0 })

		if !started {
			t.Fatal("the instance was not started on the node that holds the data")
		}
		assertSingleRecordTransaction(t, fixture.faultStore)
		assertRecordAttachedHere(t, fixture.memoryStore, fixture.directory)
	})
}

// startInstanceThenForgetLocality starts the seeded instance with an agent of this version, then
// removes the home node and locality: the persisted state an agent from before M320 leaves for a
// running instance. It does not reproduce how an older agent wrote it. It returns the running
// runtime and the fresh agent (a restarted process) on a logging store.
func startInstanceThenForgetLocality(t *testing.T, localPath bool) (*attachmentFixture, *Agent) {
	t.Helper()
	fixture := newAttachmentFixture(t, volumeGateNodeID, localPath)
	fixture.faultStore = &volumeFaultStore{StateStore: fixture.memoryStore}
	if !runCyclesUntil(t, fixture.nodeAgent, func() bool { return fixture.gateRuntime.startCount(volumeGateInstanceID) > 0 }) {
		t.Fatal("setup: the instance was not started")
	}
	deleteVolumeKeys(t, fixture.memoryStore,
		types.KeyObservedVolumeHomeNode(attachRepairVolumeName), types.KeyObservedVolumeLocality(attachRepairVolumeName))
	var restartedAgent *Agent
	if localPath {
		restartedAgent, _ = newLocalPathAgentOnNode(t, volumeGateNodeID, fixture.faultStore, fixture.gateRuntime)
	} else {
		restartedAgent = newVolumeGateAgent(fixture.faultStore, fixture.gateRuntime, true)
	}
	return fixture, restartedAgent
}

// TestAgentRestoresMissingHomeNodeOfRunningInstance: spec volume-attachment, "A
// missing home node is restored". The test plants the persisted state of a running instance from before
// M320 (attached with a host path, no home node, no locality); the restarted agent restores them
// without restarting the container, and later cycles neither write nor read the record.
func TestAgentRestoresMissingHomeNodeOfRunningInstance(t *testing.T) {
	for _, testCase := range []struct {
		name         string // name of the subcase
		localPath    bool   // localPath selects the node-local provider; otherwise the simulator
		wantHome     string // wantHome is the home node; empty means absent
		wantLocality string // wantLocality is the locality fact
	}{
		{name: "node_local", localPath: true, wantHome: volumeGateNodeID, wantLocality: string(types.VolumeLocalityNode)},
		{name: "network", localPath: false, wantHome: "", wantLocality: string(types.VolumeLocalityNetwork)},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			fixture, restartedAgent := startInstanceThenForgetLocality(t, testCase.localPath)
			startsBefore := fixture.gateRuntime.startCount(volumeGateInstanceID)

			runVolumeGateCycles(t, restartedAgent, 3)

			assertRecordValues(t, fixture.memoryStore, map[string]string{
				types.KeyObservedVolumeHomeNode(attachRepairVolumeName): testCase.wantHome,
				types.KeyObservedVolumeLocality(attachRepairVolumeName): testCase.wantLocality,
			})
			fixture.faultStore.resetWriteLog()
			runVolumeGateCycles(t, restartedAgent, volumeGateCycleCount)
			if writes := fixture.faultStore.writesTouchingVolume(attachRepairVolumeName); len(writes) != 0 {
				t.Errorf("%d later writes to the record, want 0: %v", len(writes), writes)
			}
			if scans := fixture.faultStore.recordScanCount(attachRepairVolumeName); scans != 0 {
				t.Errorf("the record was read %d times after the repair, want 0", scans)
			}
			if starts := fixture.gateRuntime.startCount(volumeGateInstanceID); starts != startsBefore {
				t.Errorf("runtime Start called %d times after the repair, want %d", starts, startsBefore)
			}
			if stops := fixture.gateRuntime.stopCount(volumeGateInstanceID); stops != 0 {
				t.Errorf("runtime Stop called %d times, want 0", stops)
			}
		})
	}
}

// TestAgentHomeNodeRepairIsConditional: spec volume-attachment, "The record changed
// before the repair". The test plants the persisted state of a running instance from before M320; another
// writer changes the record before the repair's commit, which is then refused and does not overwrite.
func TestAgentHomeNodeRepairIsConditional(t *testing.T) {
	for _, testCase := range []struct {
		name         string            // name of the subcase
		otherWriter  map[string]string // otherWriter is what another writer stores before the commit
		wantHomeNode string            // wantHomeNode is the home node at the end; empty means absent
	}{
		{name: "home_node_recorded_first", otherWriter: map[string]string{types.KeyObservedVolumeHomeNode(attachRepairVolumeName): attachmentOtherNodeID}, wantHomeNode: attachmentOtherNodeID},
		{name: "node_changed", otherWriter: map[string]string{types.KeyObservedVolumeNode(attachRepairVolumeName): attachmentOtherNodeID}, wantHomeNode: ""},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			fixture, restartedAgent := startInstanceThenForgetLocality(t, true)
			var recordAfterOtherWriter map[string]volumeRecordEntry
			interceptor := newCommitInterceptor(isHomeNodeCommit(attachRepairVolumeName), func() error {
				plantVolumeRecord(t, fixture.memoryStore, testCase.otherWriter)
				recordAfterOtherWriter = snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName)
				return nil
			})
			fixture.faultStore.setBeforeTransaction(interceptor.hook)

			reachedRepair := runCyclesUntil(t, restartedAgent, interceptor.hasFired)

			if !reachedRepair {
				t.Fatal("the agent never committed a home node repair")
			}
			assertVolumeRecordUnchanged(t, recordAfterOtherWriter, snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName))
			runVolumeGateCycles(t, restartedAgent, volumeGateCycleCount)
			assertRecordValues(t, fixture.memoryStore, map[string]string{types.KeyObservedVolumeHomeNode(attachRepairVolumeName): testCase.wantHomeNode})
		})
	}
}

// TestAgentDetachSavesRecordInOneTransaction: spec volume-attachment, "A detach is
// saved in one unconditional write". The detach saves state and size in one transaction, or nothing.
func TestAgentDetachSavesRecordInOneTransaction(t *testing.T) {
	startedFixture := func(t *testing.T) *attachmentFixture {
		fixture := newAttachmentFixture(t, volumeGateNodeID, true)
		if !runCyclesUntil(t, fixture.nodeAgent, func() bool { return fixture.gateRuntime.startCount(volumeGateInstanceID) > 0 }) {
			t.Fatal("setup: the instance was not started")
		}
		return fixture
	}
	t.Run("committed", func(t *testing.T) {
		fixture := startedFixture(t)
		recordBefore := snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName)
		fixture.faultStore.resetWriteLog()

		fixture.nodeAgent.detachVolumesForInstance(context.Background(), volumeGateInstanceID)

		assertSingleRecordTransaction(t, fixture.faultStore)
		recordAfter := snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName)
		if state := recordAfter[types.KeyObservedVolumeState(attachRepairVolumeName)].value; state != string(types.VolumeAvailable) {
			t.Errorf("state after the detach = %q, want %q", state, types.VolumeAvailable)
		}
		for key, beforeEntry := range recordBefore {
			if afterEntry := recordAfter[key]; afterEntry.value != beforeEntry.value && key != types.KeyObservedVolumeState(attachRepairVolumeName) {
				t.Errorf("record key %s changed from %q to %q by the detach", key, beforeEntry.value, afterEntry.value)
			}
		}
	})
	t.Run("failed", func(t *testing.T) {
		fixture := startedFixture(t)
		recordBefore := snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName)
		interceptor := newCommitInterceptor(isDetachCommit(attachRepairVolumeName), func() error { return errors.New("store unavailable") })
		fixture.faultStore.setBeforeTransaction(interceptor.hook)

		fixture.nodeAgent.detachVolumesForInstance(context.Background(), volumeGateInstanceID)

		if !interceptor.hasFired() {
			t.Error("the detach never reached a commit transaction")
		}
		assertVolumeRecordUnchanged(t, recordBefore, snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName))
	})
}
