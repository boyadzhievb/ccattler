// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/boyadzhievb/ccattler/storage"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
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
	if writeError := types.WriteObservedVolume(context.Background(), factStore, types.Volume{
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

// TestAgentRetriesExclusiveAttachAfterHostPathWriteFailure: spec
// persistent-volumes, "The host path write fails once". The path write fails
// once, nothing starts then, the next cycle repairs it, one start follows.
func TestAgentRetriesExclusiveAttachAfterHostPathWriteFailure(t *testing.T) {
	memoryStore := store.NewMemoryStore()
	defer memoryStore.Close()
	reasonKey := types.KeyObservedInstanceStatusReason(volumeGateInstanceID)
	faultStore := &volumeFaultStore{StateStore: memoryStore, countedWriteKey: reasonKey}
	gateRuntime := newVolumeGateRuntime()
	seedVolumeGateInstance(t, memoryStore, attachRepairVolumeName)
	faultStore.failPuts(types.KeyObservedVolumeMountPath(attachRepairVolumeName), 1)
	nodeAgent, volumeDirectory := newAttachRepairAgent(t, faultStore, gateRuntime)

	startedAtCycle := -1
	for cycleIndex := 0; cycleIndex < attachRepairMaxCycles && startedAtCycle < 0; cycleIndex++ {
		runVolumeGateCycles(t, nodeAgent, 1)
		if gateRuntime.startCount(volumeGateInstanceID) > 0 {
			startedAtCycle = cycleIndex
		} else if cycleIndex == 0 && readFactValue(context.Background(), memoryStore, types.KeyObservedVolumeMountPath(attachRepairVolumeName)) != "" {
			t.Fatal("the host path was recorded although its write failed")
		}
	}

	if startedAtCycle < 0 {
		t.Fatalf("the instance was not started within %d cycles", attachRepairMaxCycles)
	}
	assertStartedWithVolumeDirectory(t, gateRuntime, volumeDirectory)
	faultStore.resetWriteCount()
	runVolumeGateCycles(t, nodeAgent, volumeGateCycleCount)
	if writes := faultStore.writeCount(); writes != 0 {
		t.Errorf("status reason written %d times after the start, want 0", writes)
	}
	if starts := gateRuntime.startCount(volumeGateInstanceID); starts != 1 {
		t.Errorf("runtime Start called %d times in total, want 1", starts)
	}
}

// TestAgentRepairsHalfWrittenExclusiveAttachment: spec persistent-volumes, "An
// attachment already recorded without a host path". The directory exists.
func TestAgentRepairsHalfWrittenExclusiveAttachment(t *testing.T) {
	memoryStore := store.NewMemoryStore()
	defer memoryStore.Close()
	gateRuntime := newVolumeGateRuntime()
	seedVolumeGateInstance(t, memoryStore, attachRepairVolumeName)
	recordHalfWrittenAttachment(t, memoryStore)
	nodeAgent, volumeDirectory := newAttachRepairAgent(t, memoryStore, gateRuntime)
	markerPath := filepath.Join(volumeDirectory, attachRepairMarkerName)
	if mkdirError := os.MkdirAll(volumeDirectory, 0750); mkdirError != nil {
		t.Fatal(mkdirError)
	}
	if writeError := os.WriteFile(markerPath, []byte(attachRepairMarkerContent), 0600); writeError != nil {
		t.Fatal(writeError)
	}

	runVolumeGateCycles(t, nodeAgent, 3)

	assertStartedWithVolumeDirectory(t, gateRuntime, volumeDirectory)
	if marker, readError := os.ReadFile(markerPath); /* #nosec G304 -- test temp path */ readError != nil || string(marker) != attachRepairMarkerContent {
		t.Errorf("marker file after the repair = %q, %v, want %q kept", marker, readError, attachRepairMarkerContent)
	}
	if recorded := readFactValue(context.Background(), memoryStore, types.KeyObservedVolumeMountPath(attachRepairVolumeName)); recorded != volumeDirectory {
		t.Errorf("recorded host path = %q, want %q", recorded, volumeDirectory)
	}
}

// TestAgentAttachReturnsVolumeRecordWriteError: spec persistent-volumes,
// "Saving the attachment fails". Each record write (state, node, host path)
// that fails is returned, the volume is not ready and nothing starts.
func TestAgentAttachReturnsVolumeRecordWriteError(t *testing.T) {
	for _, testCase := range []struct {
		name      string // name of the subcase
		failedKey string // failedKey is the record whose write fails
	}{
		{name: "state", failedKey: types.KeyObservedVolumeState(attachRepairVolumeName)},
		{name: "node", failedKey: types.KeyObservedVolumeNode(attachRepairVolumeName)},
		{name: "host path", failedKey: types.KeyObservedVolumeMountPath(attachRepairVolumeName)},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			memoryStore := store.NewMemoryStore()
			defer memoryStore.Close()
			faultStore := &volumeFaultStore{StateStore: memoryStore}
			gateRuntime := newVolumeGateRuntime()
			seedVolumeGateInstance(t, memoryStore, attachRepairVolumeName)
			faultStore.failPuts(testCase.failedKey, volumeFaultFailForever)
			nodeAgent, _ := newAttachRepairAgent(t, faultStore, gateRuntime)
			instanceInfo := placedInstanceInfo{id: volumeGateInstanceID, service: volumeGateServiceName}

			volumesReady, attachError := nodeAgent.ensureVolumesAttachedForInstance(context.Background(), instanceInfo,
				map[string]string{attachRepairVolumeName: attachRepairContainerPath})

			if volumesReady || attachError == nil {
				t.Errorf("ensureVolumesAttachedForInstance = (%v, %v), want (false, an error)", volumesReady, attachError)
			}
			runVolumeGateCycles(t, nodeAgent, volumeGateCycleCount)
			if starts := gateRuntime.startCount(volumeGateInstanceID); starts != 0 {
				t.Errorf("runtime Start called %d times with the %s write failing, want 0", starts, testCase.name)
			}
		})
	}
}
