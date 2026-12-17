// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
	"github.com/boyadzhievb/ccattler/types/volumetest"
)

// ctx is the context of the observed volume tests.
var ctx = context.Background()

// TestObservedVolumeRoundTrip verifies that a Volume can be written to and
// read back from the fact store with all fields preserved.
func TestObservedVolumeRoundTrip(t *testing.T) {
	stateStore := store.NewMemoryStore()
	defer stateStore.Close()

	volume := types.Volume{
		Name:      "pgdata",
		Size:      "100Gi",
		State:     types.VolumeAttached,
		Node:      "node-1",
		Instance:  "aaa",
		MountPath: "/mnt/volumes/pgdata",
	}
	if err := volumetest.WriteObservedVolume(ctx, stateStore, volume); err != nil {
		t.Fatal(err)
	}

	readBackVolume, err := types.ReadObservedVolume(ctx, stateStore, "pgdata")
	if err != nil {
		t.Fatal(err)
	}
	if readBackVolume.Name != "pgdata" {
		t.Errorf("name: got %s, want pgdata", readBackVolume.Name)
	}
	if readBackVolume.Size != "100Gi" {
		t.Errorf("size: got %s, want 100Gi", readBackVolume.Size)
	}
	if readBackVolume.State != types.VolumeAttached {
		t.Errorf("state: got %s, want attached", readBackVolume.State)
	}
	if readBackVolume.Node != "node-1" {
		t.Errorf("node: got %s, want node-1", readBackVolume.Node)
	}
	if readBackVolume.Instance != "aaa" {
		t.Errorf("instance: got %s, want aaa", readBackVolume.Instance)
	}
	if readBackVolume.MountPath != "/mnt/volumes/pgdata" {
		t.Errorf("mount_path: got %s, want /mnt/volumes/pgdata", readBackVolume.MountPath)
	}
}

// TestListObservedVolumes verifies that ListObservedVolumes returns all
// volumes with their fields correctly populated.
func TestListObservedVolumes(t *testing.T) {
	stateStore := store.NewMemoryStore()
	defer stateStore.Close()

	volumetest.WriteObservedVolume(ctx, stateStore, types.Volume{Name: "pgdata", Size: "100Gi", State: types.VolumeAttached, Node: "node-1"})
	volumetest.WriteObservedVolume(ctx, stateStore, types.Volume{Name: "cache", Size: "10Gi", State: types.VolumeAvailable})

	volumes, err := types.ListObservedVolumes(ctx, stateStore)
	if err != nil {
		t.Fatal(err)
	}
	if len(volumes) != 2 {
		t.Fatalf("expected 2 volumes, got %d", len(volumes))
	}

	volumesByName := make(map[string]types.Volume)
	for _, volume := range volumes {
		volumesByName[volume.Name] = volume
	}
	if volumesByName["pgdata"].State != types.VolumeAttached {
		t.Errorf("pgdata state: got %s, want attached", volumesByName["pgdata"].State)
	}
	if volumesByName["cache"].State != types.VolumeAvailable {
		t.Errorf("cache state: got %s, want available", volumesByName["cache"].State)
	}
}

// TestDeleteObservedVolumeRemovesAllFacts verifies that DeleteObservedVolume
// removes all observed-state facts for a volume.
func TestDeleteObservedVolumeRemovesAllFacts(t *testing.T) {
	stateStore := store.NewMemoryStore()
	defer stateStore.Close()

	volumetest.WriteObservedVolume(ctx, stateStore, types.Volume{
		Name: "pgdata", Size: "100Gi", State: types.VolumeAttached,
		Node: "node-1", Instance: "aaa", MountPath: "/mnt/volumes/pgdata",
	})

	types.DeleteObservedVolume(ctx, stateStore, "pgdata")

	_, err := types.ReadObservedVolume(ctx, stateStore, "pgdata")
	if err == nil {
		t.Error("expected error reading deleted volume")
	}
}

// TestSharedVolumeAttachmentsRoundTrip verifies the read and list codecs parse
// the access marker and per-instance attachments, sorted, and that the
// summary reports every node and instance.
func TestSharedVolumeAttachmentsRoundTrip(t *testing.T) {
	stateStore := store.NewMemoryStore()
	defer stateStore.Close()
	ctx := context.Background()

	volumetest.WriteObservedVolume(ctx, stateStore, types.Volume{Name: "shared-data", Size: "1Gi", State: types.VolumeAttached})
	stateStore.Put(ctx, types.KeyObservedVolumeAccess("shared-data"), []byte(types.VolumeAccessShared))
	stateStore.Put(ctx, types.KeyObservedVolumeAttachment("shared-data", "node-2", "inst-b"), []byte("/mnt/nfs/shared-data"))
	stateStore.Put(ctx, types.KeyObservedVolumeAttachment("shared-data", "node-1", "inst-c"), []byte("/mnt/nfs/shared-data"))
	stateStore.Put(ctx, types.KeyObservedVolumeAttachment("shared-data", "node-1", "inst-a"), []byte("/mnt/nfs/shared-data"))
	volumetest.WriteObservedVolume(ctx, stateStore, types.Volume{Name: "pgdata", Size: "1Gi", State: types.VolumeAttached, Node: "node-3", Instance: "inst-p", MountPath: "/mnt/local/pgdata"})

	expectedAttachments := []types.VolumeAttachment{
		{Node: "node-1", Instance: "inst-a", MountPath: "/mnt/nfs/shared-data"},
		{Node: "node-1", Instance: "inst-c", MountPath: "/mnt/nfs/shared-data"},
		{Node: "node-2", Instance: "inst-b", MountPath: "/mnt/nfs/shared-data"},
	}

	readVolume, readError := types.ReadObservedVolume(ctx, stateStore, "shared-data")
	if readError != nil {
		t.Fatal(readError)
	}
	if readVolume.Access != types.VolumeAccessShared || !reflect.DeepEqual(readVolume.Attachments, expectedAttachments) {
		t.Errorf("read: access=%s attachments=%+v", readVolume.Access, readVolume.Attachments)
	}

	listedVolumes, listError := types.ListObservedVolumes(ctx, stateStore)
	if listError != nil {
		t.Fatal(listError)
	}
	volumesByName := make(map[string]types.Volume)
	for _, listedVolume := range listedVolumes {
		volumesByName[listedVolume.Name] = listedVolume
	}
	if !reflect.DeepEqual(volumesByName["shared-data"].Attachments, expectedAttachments) {
		t.Errorf("list: attachments=%+v", volumesByName["shared-data"].Attachments)
	}

	nodeIDs, instanceIDs, mountPaths := volumesByName["shared-data"].AttachmentSummary()
	if !reflect.DeepEqual(nodeIDs, []string{"node-1", "node-2"}) ||
		!reflect.DeepEqual(instanceIDs, []string{"inst-a", "inst-b", "inst-c"}) ||
		!reflect.DeepEqual(mountPaths, []string{"/mnt/nfs/shared-data"}) {
		t.Errorf("shared summary: nodes=%v instances=%v mounts=%v", nodeIDs, instanceIDs, mountPaths)
	}

	exclusiveVolume := volumesByName["pgdata"]
	if exclusiveVolume.Access != types.VolumeAccessExclusive {
		t.Errorf("exclusive access = %q, want exclusive", exclusiveVolume.Access)
	}
	nodeIDs, instanceIDs, mountPaths = exclusiveVolume.AttachmentSummary()
	if !reflect.DeepEqual(nodeIDs, []string{"node-3"}) || !reflect.DeepEqual(instanceIDs, []string{"inst-p"}) ||
		!reflect.DeepEqual(mountPaths, []string{"/mnt/local/pgdata"}) {
		t.Errorf("exclusive summary: nodes=%v instances=%v mounts=%v", nodeIDs, instanceIDs, mountPaths)
	}
}
