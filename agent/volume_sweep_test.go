// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"errors"
	"testing"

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
