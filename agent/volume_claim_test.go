// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"os"
	"testing"

	"github.com/boyadzhievb/ccattler/types"
)

const (
	// claimCycleCount is how many cycles a claim test runs to show that a refusal or a wait is stable.
	claimCycleCount = 10

	// claimConcurrentUsedBytes is what a concurrent writer saves into the record in the conflict test.
	claimConcurrentUsedBytes = "123"
)

// assertRecordKeysUnchangedExcept fails for every key of the record whose value differs between the
// snapshots, except the keys in changed.
func assertRecordKeysUnchangedExcept(t *testing.T, before map[string]volumeRecordEntry, after map[string]volumeRecordEntry, changed ...string) {
	t.Helper()
	allowedChanges := make(map[string]bool, len(changed))
	for _, key := range changed {
		allowedChanges[key] = true
	}
	for key, beforeEntry := range before {
		if afterEntry, stillThere := after[key]; !allowedChanges[key] && (!stillThere || afterEntry.value != beforeEntry.value) {
			t.Errorf("record key %s changed from %q to %q", key, beforeEntry.value, afterEntry.value)
		}
	}
}

// TestAgentReplacementClaimsAttachmentBeforeOldStops: spec volume-attachment, "The replacement starts before
// the old instance stops". One transaction saves attached and the replacement while the old container runs;
// node, host path, home node and locality keep their values; after the old instance is removed the record
// still names the replacement.
func TestAgentReplacementClaimsAttachmentBeforeOldStops(t *testing.T) {
	fixture, ownedNode := startedOwnershipNode(t, true)
	seedOwnershipInstance(t, fixture.memoryStore, ownershipReplacementInstanceID, volumeGateServiceName, volumeGateNodeID)
	recordBefore := snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName)
	ownedNode.faultStore.resetWriteLog()

	ownedNode.startInstance(t, ownershipReplacementInstanceID)

	assertSingleRecordTransaction(t, ownedNode.faultStore)
	assertRecordIs(t, fixture.memoryStore, types.VolumeAttached, volumeGateNodeID, ownershipReplacementInstanceID, ownedNode.directory())
	assertRecordKeysUnchangedExcept(t, recordBefore, snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName),
		types.KeyObservedVolumeInstance(attachRepairVolumeName))
	if mounts := ownedNode.ownedRuntime.lastStartedVolumeMounts(ownershipReplacementInstanceID); mounts[ownedNode.directory()] != attachRepairContainerPath {
		t.Errorf("the replacement started with mounts %v, want the recorded host path at %s", mounts, attachRepairContainerPath)
	}
	if !ownedNode.ownedRuntime.isRunning(ownershipFirstInstanceID) || ownedNode.ownedRuntime.stopCount(ownershipFirstInstanceID) != 0 {
		t.Error("the old instance does not keep running while the replacement starts")
	}

	removePlacementOf(t, fixture.memoryStore, volumeGateNodeID, ownershipFirstInstanceID)
	ownedNode.runCycles(t, releaseCycleCount)
	assertRecordIs(t, fixture.memoryStore, types.VolumeAttached, volumeGateNodeID, ownershipReplacementInstanceID, ownedNode.directory())
	if !ownedNode.ownedRuntime.isRunning(ownershipReplacementInstanceID) {
		t.Error("the replacement does not keep running after the old instance was removed")
	}
}

// TestAgentClaimRetriesAfterConflict: spec volume-attachment, "The claim conflicts with another writer".
// Another writer changes a key of the record before the claim commits: the claim is refused, the record keeps
// the other writer's values, the replacement does not start in that cycle, and the next cycle decides again.
func TestAgentClaimRetriesAfterConflict(t *testing.T) {
	fixture, ownedNode := startedOwnershipNode(t, true)
	seedOwnershipInstance(t, fixture.memoryStore, ownershipReplacementInstanceID, volumeGateServiceName, volumeGateNodeID)
	var recordAfterOtherWriter map[string]volumeRecordEntry
	interceptor := newCommitInterceptor(isCommitPuttingState(attachRepairVolumeName, types.VolumeAttached, ownershipReplacementInstanceID), func() error {
		plantVolumeRecord(t, fixture.memoryStore, map[string]string{types.KeyObservedVolumeUsedBytes(attachRepairVolumeName): claimConcurrentUsedBytes})
		recordAfterOtherWriter = snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName)
		return nil
	})
	ownedNode.faultStore.setBeforeTransaction(interceptor.hook)

	for cycleIndex := 0; cycleIndex < attachmentCycleLimit && !interceptor.hasFired(); cycleIndex++ {
		ownedNode.runCycles(t, 1)
		if !interceptor.hasFired() && ownedNode.ownedRuntime.startCount(ownershipReplacementInstanceID) > 0 {
			t.Fatal("the replacement started without a claim transaction")
		}
	}

	if !interceptor.hasFired() {
		t.Fatal("the replacement never attempted a claim")
	}
	if starts := ownedNode.ownedRuntime.startCount(ownershipReplacementInstanceID); starts != 0 {
		t.Errorf("runtime Start for the replacement called %d times in the cycle of the refused claim, want 0", starts)
	}
	assertVolumeRecordUnchanged(t, recordAfterOtherWriter, snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName))

	ownedNode.startInstance(t, ownershipReplacementInstanceID)
	assertRecordIs(t, fixture.memoryStore, types.VolumeAttached, volumeGateNodeID, ownershipReplacementInstanceID, ownedNode.directory())
}

// TestAgentStartClaimsDetachingRecordOnSameNode: spec volume-attachment, "A consumer starts while a release
// is unfinished". The test plants the persisted state of a release that did not finish (detaching on this
// node, naming a stopped instance); it does not reproduce the interruption. The starting instance claims the
// volume, and nothing detaches it at the provider or saves available.
func TestAgentStartClaimsDetachingRecordOnSameNode(t *testing.T) {
	fixture := newOwnershipFixture(t)
	ownedNode := newOwnershipNode(t, volumeGateNodeID, fixture.memoryStore, fixture.events, false)
	plantRecordClaimedBy(t, fixture.memoryStore, types.VolumeDetaching, volumeGateNodeID, ownershipStoppedInstanceID,
		ownershipSimulatorMountPath, types.VolumeLocalityNetwork)
	ownedNode.faultStore.resetWriteLog()

	started := runCyclesUntil(t, ownedNode.nodeAgent, func() bool { return ownedNode.ownedRuntime.startCount(ownershipFirstInstanceID) > 0 })
	ownedNode.runCycles(t, releaseCycleCount)

	if !started {
		t.Fatal("the instance did not start on a detaching record of its own node")
	}
	assertRecordIs(t, fixture.memoryStore, types.VolumeAttached, volumeGateNodeID, ownershipFirstInstanceID, ownershipSimulatorMountPath)
	if mounts := ownedNode.ownedRuntime.lastStartedVolumeMounts(ownershipFirstInstanceID); mounts[ownershipSimulatorMountPath] != attachRepairContainerPath {
		t.Errorf("the instance started with mounts %v, want the volume mounted", mounts)
	}
	if detaches := ownedNode.ownedProvider.detachCount(attachRepairVolumeName); detaches != 0 {
		t.Errorf("provider DetachVolume called %d times, want 0", detaches)
	}
	if putsStateAvailable(ownedNode.faultStore, attachRepairVolumeName) {
		t.Error("available was saved for the stopped instance")
	}
}

// TestAgentCreatesVolumeDirectoryOnlyOnFirstProvisioning: spec volume-attachment, "Only a volume's first
// provisioning creates its directory", on the local-path provider with a temporary volume root. The records
// of "missing" and "different_path" are planted: they are the state an earlier attach or release leaves.
func TestAgentCreatesVolumeDirectoryOnlyOnFirstProvisioning(t *testing.T) {
	t.Run("first_provisioning", func(t *testing.T) {
		fixture := newOwnershipFixture(t)
		ownedNode := newOwnershipNode(t, volumeGateNodeID, fixture.memoryStore, fixture.events, true)

		ownedNode.startInstance(t, ownershipFirstInstanceID)

		if _, statError := os.Stat(ownedNode.directory()); statError != nil {
			t.Errorf("the directory of a first provisioning was not created: %v", statError)
		}
		assertRecordIs(t, fixture.memoryStore, types.VolumeAttached, volumeGateNodeID, ownershipFirstInstanceID, ownedNode.directory())
		assertRecordValues(t, fixture.memoryStore, map[string]string{types.KeyObservedVolumeHomeNode(attachRepairVolumeName): volumeGateNodeID})
		assertStartedWithVolumeDirectory(t, ownedNode.ownedRuntime.volumeGateRuntime, ownedNode.directory())
	})
	t.Run("missing", func(t *testing.T) {
		fixture := newOwnershipFixture(t)
		ownedNode := newOwnershipNode(t, volumeGateNodeID, fixture.memoryStore, fixture.events, true)
		plantRecordClaimedBy(t, fixture.memoryStore, types.VolumeAvailable, volumeGateNodeID, "", ownedNode.directory(), types.VolumeLocalityNode)
		recordBefore := snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName)

		ownedNode.runCycles(t, claimCycleCount)

		if _, statError := os.Stat(ownedNode.directory()); !os.IsNotExist(statError) {
			t.Errorf("the directory at %s exists (%v), want it not created", ownedNode.directory(), statError)
		}
		assertVolumeRecordUnchanged(t, recordBefore, snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName))
		assertNoRuntimeStart(t, ownedNode.ownedRuntime.volumeGateRuntime)
		if !reasonNames(fixture.memoryStore, ownershipFirstInstanceID, ownedNode.directory()) {
			t.Errorf("the reason %q does not name the path %s", statusReasonOfSeededInstance(fixture.memoryStore), ownedNode.directory())
		}
	})
	t.Run("different_path", func(t *testing.T) {
		const recordedPath = "/previous/storage/data"
		fixture := newOwnershipFixture(t)
		ownedNode := newOwnershipNode(t, volumeGateNodeID, fixture.memoryStore, fixture.events, true)
		ensureDirectory(t, ownedNode.directory())
		plantRecordClaimedBy(t, fixture.memoryStore, types.VolumeAvailable, volumeGateNodeID, "", recordedPath, types.VolumeLocalityNode)
		recordBefore := snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName)

		ownedNode.runCycles(t, claimCycleCount)

		assertVolumeRecordUnchanged(t, recordBefore, snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName))
		assertNoRuntimeStart(t, ownedNode.ownedRuntime.volumeGateRuntime)
		if !reasonNames(fixture.memoryStore, ownershipFirstInstanceID, recordedPath, ownedNode.directory()) {
			t.Errorf("the reason %q does not name both paths %s and %s", statusReasonOfSeededInstance(fixture.memoryStore), recordedPath, ownedNode.directory())
		}
	})
}

// TestAgentWaitsOnUnknownVolumeState: spec volume-attachment, "An agent waits on a volume state it does not
// use". The states are written as literal values, so that the test compiles and runs on the base commit (the
// previous release, which does not know detaching). The records are planted. A state the agent does not use
// keeps every key of the record, starts nothing and names the state. The same holds for detaching on another
// node.
func TestAgentWaitsOnUnknownVolumeState(t *testing.T) {
	for _, testCase := range []struct {
		name       string // name of the subcase
		state      string // state is the literal state value planted
		reasonText string // reasonText is what the reason must contain; empty means it is not checked
	}{
		{name: "unknown", state: "resizing", reasonText: "resizing"},
		{name: "detaching_other_node", state: "detaching"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newOwnershipFixture(t)
			ownedNode := newOwnershipNode(t, volumeGateNodeID, fixture.memoryStore, fixture.events, false)
			plantRecordClaimedBy(t, fixture.memoryStore, types.VolumeState(testCase.state), attachmentOtherNodeID, ownershipStoppedInstanceID,
				ownershipSimulatorMountPath, types.VolumeLocalityNetwork)
			recordBefore := snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName)

			ownedNode.runCycles(t, claimCycleCount)

			assertVolumeRecordUnchanged(t, recordBefore, snapshotVolumeRecord(t, fixture.memoryStore, attachRepairVolumeName))
			assertNoRuntimeStart(t, ownedNode.ownedRuntime.volumeGateRuntime)
			if testCase.reasonText != "" && !reasonNames(fixture.memoryStore, ownershipFirstInstanceID, testCase.reasonText) {
				t.Errorf("the reason %q does not name the state %s", statusReasonOfSeededInstance(fixture.memoryStore), testCase.reasonText)
			}
		})
	}
}
