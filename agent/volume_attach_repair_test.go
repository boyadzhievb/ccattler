// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/storage"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
	"github.com/boyadzhievb/ccattler/types/volumetest"
)

const (
	// attachRepairVolumeName is the exclusive volume the attach repair tests declare.
	attachRepairVolumeName = "data"

	// attachRepairContainerPath is where the service declares the volume to be mounted.
	attachRepairContainerPath = "/data/data"

	// attachRepairMarkerName and attachRepairMarkerContent are the data file a repair must leave in place.
	attachRepairMarkerName    = "marker.txt"
	attachRepairMarkerContent = "data written before the interrupted attach"

	// attachRepairMaxCycles bounds how many cycles a test waits for the start.
	attachRepairMaxCycles = 10
)

// newAttachRepairAgent returns an agent on this node with the real local-path
// provider on a temp directory, and the volume's directory the start must mount.
func newAttachRepairAgent(t *testing.T, factStore store.StateStore, gateRuntime *volumeGateRuntime) (*Agent, string) {
	t.Helper()
	baseDirectory := t.TempDir()
	storageProvider, providerError := storage.NewLocalPathStorageProvider(baseDirectory)
	if providerError != nil {
		t.Fatal(providerError)
	}
	nodeAgent := newVolumeGateAgent(factStore, gateRuntime, false)
	nodeAgent.SetStorageProvider(storageProvider)
	return nodeAgent, filepath.Join(baseDirectory, attachRepairVolumeName)
}

// recordHalfWrittenAttachment overwrites the volume's record as an interrupted
// attach leaves it: attached to this node and instance, no host path.
func recordHalfWrittenAttachment(t *testing.T, factStore store.StateStore) {
	t.Helper()
	if writeError := volumetest.WriteObservedVolume(context.Background(), factStore, types.Volume{
		Name: attachRepairVolumeName, Size: "1Gi", State: types.VolumeAttached,
		Node: volumeGateNodeID, Instance: volumeGateInstanceID,
	}); writeError != nil {
		t.Fatal(writeError)
	}
}

// assertStartedWithVolumeDirectory fails unless the runtime started the
// instance once, with the volume's directory mounted at the declared path.
func assertStartedWithVolumeDirectory(t *testing.T, gateRuntime *volumeGateRuntime, volumeDirectory string) {
	t.Helper()
	if starts := gateRuntime.startCount(volumeGateInstanceID); starts != 1 {
		t.Fatalf("runtime Start called %d times, want 1", starts)
	}
	if mounts := gateRuntime.lastStartedVolumeMounts(volumeGateInstanceID); len(mounts) != 1 || mounts[volumeDirectory] != attachRepairContainerPath {
		t.Errorf("started with mounts %v, want only %q at %s", mounts, volumeDirectory, attachRepairContainerPath)
	}
}

// TestAgentRepairsHalfWrittenExclusiveAttachment: spec persistent-volumes, "An
// attachment already recorded without a host path". The test plants the
// persisted state an older agent leaves when it stops between its separate
// writes (attached to this node and instance, no host path); it does not
// reproduce the interruption. The directory exists, and the repair saves the
// whole record in one transaction.
func TestAgentRepairsHalfWrittenExclusiveAttachment(t *testing.T) {
	memoryStore := store.NewMemoryStore()
	defer memoryStore.Close()
	faultStore := &volumeFaultStore{StateStore: memoryStore}
	gateRuntime := newVolumeGateRuntime()
	seedVolumeGateInstance(t, memoryStore, attachRepairVolumeName)
	recordHalfWrittenAttachment(t, memoryStore)
	nodeAgent, volumeDirectory := newAttachRepairAgent(t, faultStore, gateRuntime)
	markerPath := filepath.Join(volumeDirectory, attachRepairMarkerName)
	if mkdirError := os.MkdirAll(volumeDirectory, 0750); mkdirError != nil {
		t.Fatal(mkdirError)
	}
	if writeError := os.WriteFile(markerPath, []byte(attachRepairMarkerContent), 0600); writeError != nil {
		t.Fatal(writeError)
	}
	faultStore.resetWriteLog()

	runVolumeGateCycles(t, nodeAgent, 3)

	assertStartedWithVolumeDirectory(t, gateRuntime, volumeDirectory)
	if marker, readError := os.ReadFile(markerPath); /* #nosec G304 -- test temp path */ readError != nil || string(marker) != attachRepairMarkerContent {
		t.Errorf("marker file after the repair = %q, %v, want %q kept", marker, readError, attachRepairMarkerContent)
	}
	assertSingleRecordTransaction(t, faultStore)
	assertRecordAttachedHere(t, memoryStore, volumeDirectory)
}

// TestAgentAttachTransactionFailureSavesNoPartialRecord: spec persistent-volumes,
// "An attachment transaction fails" (user decision D3; it replaces the per-write failure tests).
// The attach transaction fails once: no key of the record changes, nothing starts, the reason says
// the instance waits for volumes; a later cycle saves the whole record and starts once.
func TestAgentAttachTransactionFailureSavesNoPartialRecord(t *testing.T) {
	memoryStore := store.NewMemoryStore()
	defer memoryStore.Close()
	reasonKey := types.KeyObservedInstanceStatusReason(volumeGateInstanceID)
	faultStore := &volumeFaultStore{StateStore: memoryStore, countedWriteKey: reasonKey}
	gateRuntime := newVolumeGateRuntime()
	seedVolumeGateInstance(t, memoryStore, attachRepairVolumeName)
	nodeAgent, volumeDirectory := newAttachRepairAgent(t, faultStore, gateRuntime)
	recordBefore := snapshotVolumeRecord(t, memoryStore, attachRepairVolumeName)
	interceptor := newCommitInterceptor(isAttachCommit(attachRepairVolumeName), func() error { return errors.New("store unavailable") })
	faultStore.setBeforeTransaction(interceptor.hook)

	attempted := runCyclesUntil(t, nodeAgent, interceptor.hasFired)

	if !attempted {
		t.Fatal("the attach never reached a commit transaction")
	}
	assertVolumeRecordUnchanged(t, recordBefore, snapshotVolumeRecord(t, memoryStore, attachRepairVolumeName))
	if starts := gateRuntime.startCount(volumeGateInstanceID); starts != 0 {
		t.Errorf("runtime Start called %d times in the cycle of the failed transaction, want 0", starts)
	}
	if reason := readFactValue(context.Background(), memoryStore, reasonKey); !strings.Contains(reason, "waiting for volumes") {
		t.Errorf("status reason = %q, want it to say the instance waits for volumes", reason)
	}

	if !runCyclesUntil(t, nodeAgent, func() bool { return gateRuntime.startCount(volumeGateInstanceID) > 0 }) {
		t.Fatalf("the instance was not started within %d cycles after the transaction recovered", attachRepairMaxCycles)
	}
	assertStartedWithVolumeDirectory(t, gateRuntime, volumeDirectory)
	assertRecordAttachedHere(t, memoryStore, volumeDirectory)
	faultStore.resetWriteCount()
	runVolumeGateCycles(t, nodeAgent, volumeGateCycleCount)
	if writes := faultStore.writeCount(); writes != 0 {
		t.Errorf("status reason written %d times after the start, want 0", writes)
	}
	if starts := gateRuntime.startCount(volumeGateInstanceID); starts != 1 {
		t.Errorf("runtime Start called %d times in total, want 1", starts)
	}
}
