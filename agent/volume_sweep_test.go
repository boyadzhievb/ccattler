// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"errors"
	"testing"

	"github.com/boyadzhievb/ccattler/storage"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// TestAgentVolumeSweepReadsOnlyWhenDue: the release sweep (M326 decision 8) reads the volume records once on
// the first cycle of an agent process and then not at all while no release is pending. While a release is
// pending (the provider detach fails) it reads once per cycle, and once the release finished it stops.
func TestAgentVolumeSweepReadsOnlyWhenDue(t *testing.T) {
	fixture := newOwnershipFixture(t)
	ownedNode := newOwnershipNode(t, volumeGateNodeID, fixture.memoryStore, fixture.events, true)
	ownedNode.faultStore.resetWriteLog()

	ownedNode.runCycles(t, 1)
	if scans := ownedNode.faultStore.allRecordsScanCount(); scans != 1 {
		t.Errorf("volume record scans in the first cycle = %d, want 1", scans)
	}
	ownedNode.runCycles(t, releaseCycleCount)
	if scans := ownedNode.faultStore.allRecordsScanCount(); scans != 1 {
		t.Errorf("volume record scans after %d quiet cycles = %d, want still 1", releaseCycleCount, scans)
	}

	ownedNode.ownedProvider.failDetach(errors.New("provider detach failed"))
	removePlacementOf(t, fixture.memoryStore, volumeGateNodeID, ownershipFirstInstanceID)
	ownedNode.runCycles(t, 1)
	scansAfterTeardown := ownedNode.faultStore.allRecordsScanCount()
	ownedNode.runCycles(t, releaseCycleCount)
	if scans := ownedNode.faultStore.allRecordsScanCount() - scansAfterTeardown; scans != releaseCycleCount {
		t.Errorf("volume record scans in %d cycles with a pending release = %d, want one per cycle", releaseCycleCount, scans)
	}

	ownedNode.ownedProvider.failDetach(nil)
	ownedNode.runCycles(t, 1)
	assertReleasedRecord(t, fixture.memoryStore, ownedNode.directory())
	scansAfterRelease := ownedNode.faultStore.allRecordsScanCount()
	ownedNode.runCycles(t, releaseCycleCount)
	if scans := ownedNode.faultStore.allRecordsScanCount() - scansAfterRelease; scans != 0 {
		t.Errorf("volume record scans after the release finished = %d, want 0", scans)
	}
	if got := readFactValue(t.Context(), fixture.memoryStore, types.KeyObservedVolumeState(attachRepairVolumeName)); got != string(types.VolumeAvailable) {
		t.Errorf("state = %q, want %q", got, types.VolumeAvailable)
	}
}

// TestAgentSharedVolumePendingEntryClearsWhileAnotherInstanceUsesIt: design.md "Patterns review 9.3" decision 1
// (reviewer's 20-cycle probe). Instances X and Y on one node share an NFS volume. X is removed and its
// attachment deleted, but the follow-up scan of the node's attachments fails once, so the volume goes pending.
// The store then heals while Y keeps running. Another instance using the volume is not pending teardown work
// of X: the entry clears, Y's attachment stays, the provider is never detached, and the sweep reads all
// records at most once after the heal.
func TestAgentSharedVolumePendingEntryClearsWhileAnotherInstanceUsesIt(t *testing.T) {
	const sharedCycleCount = 20
	memoryStore := store.NewMemoryStore()
	t.Cleanup(func() { _ = memoryStore.Close() })
	seedVolumeGateInstance(t, memoryStore, attachRepairVolumeName)
	seedOwnershipInstance(t, memoryStore, ownershipOtherConsumerID, ownershipOtherService, volumeGateNodeID)
	nfsProvider, providerError := storage.NewNFSStorageProvider(t.TempDir())
	if providerError != nil {
		t.Fatal(providerError)
	}
	ownedProvider := newOwnershipProvider(nfsProvider, &ownershipEventLog{})
	faultStore := &volumeFaultStore{StateStore: memoryStore}
	gateRuntime := newVolumeGateRuntime()
	nodeAgent := New(volumeGateNodeID, faultStore, gateRuntime)
	nodeAgent.SetStorageProvider(ownedProvider)
	for _, instanceID := range []string{ownershipFirstInstanceID, ownershipOtherConsumerID} {
		if !runCyclesUntil(t, nodeAgent, func() bool { return gateRuntime.startCount(instanceID) > 0 }) {
			t.Fatalf("setup: %s was not started", instanceID)
		}
	}
	removedAttachment := types.KeyObservedVolumeAttachment(attachRepairVolumeName, volumeGateNodeID, ownershipFirstInstanceID)
	survivingAttachment := types.KeyObservedVolumeAttachment(attachRepairVolumeName, volumeGateNodeID, ownershipOtherConsumerID)
	for _, key := range []string{removedAttachment, survivingAttachment} {
		if readFactValue(t.Context(), memoryStore, key) == "" {
			t.Fatalf("setup: attachment %s was not recorded", key)
		}
	}

	faultStore.failReadsUnder(types.ScanObservedVolumeNodeAttachments(attachRepairVolumeName, volumeGateNodeID))
	removePlacementOf(t, memoryStore, volumeGateNodeID, ownershipFirstInstanceID)
	runVolumeGateCycles(t, nodeAgent, 1)
	faultStore.failReadsUnder("")
	if _, pending := nodeAgent.pendingVolumeReleases[attachRepairVolumeName]; !pending {
		t.Fatal("setup: the failed attachment scan did not leave the volume pending")
	}
	faultStore.resetWriteLog()
	runVolumeGateCycles(t, nodeAgent, sharedCycleCount)

	if _, pending := nodeAgent.pendingVolumeReleases[attachRepairVolumeName]; pending {
		t.Errorf("the volume is still pending after %d healthy cycles", sharedCycleCount)
	}
	if readFactValue(t.Context(), memoryStore, survivingAttachment) == "" {
		t.Error("the surviving instance's attachment was deleted")
	}
	if detaches := ownedProvider.detachCount(attachRepairVolumeName); detaches != 0 {
		t.Errorf("provider DetachVolume called %d times while the second instance uses the volume, want 0", detaches)
	}
	if scans := faultStore.allRecordsScanCount(); scans > 1 {
		t.Errorf("full reads of observed/volume/ after the heal = %d, want at most 1", scans)
	}
}
