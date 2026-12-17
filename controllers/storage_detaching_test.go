// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"context"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
	"github.com/boyadzhievb/ccattler/types/volumetest"
)

// TestStorageControllerMigratesDetachingLikeAttached: spec volume-attachment, "The storage controller
// migrates a detaching volume like an attached one". A detaching network volume on an unreachable node is
// migrated as an attached one; a detaching node-local volume without a home node is left alone (M320's
// safeguard), over several cycles.
func TestStorageControllerMigratesDetachingLikeAttached(t *testing.T) {
	t.Run("network", func(t *testing.T) {
		stateStore := store.NewMemoryStore()
		defer stateStore.Close()
		ctx := context.Background()
		types.WriteDesiredVolume(ctx, stateStore, "pgdata", "100Gi", true)
		volumetest.WriteObservedVolume(ctx, stateStore, types.Volume{
			Name: "pgdata", Size: "100Gi", State: types.VolumeDetaching,
			Node: "node-1", Instance: "aaa", MountPath: "/mnt/volumes/pgdata",
		})
		seedNetworkLocality(t, stateStore, "pgdata")
		writeUnreachableNode(t, stateStore, "node-1")

		changeMap := changesByKey(helperCollectStorageControllerChanges(t, stateStore))

		if string(changeMap[types.KeyObservedVolumeState("pgdata")].Value) != string(types.VolumeMigrating) {
			t.Errorf("state change = %q, want %q", changeMap[types.KeyObservedVolumeState("pgdata")].Value, types.VolumeMigrating)
		}
		if string(changeMap[types.KeyObservedVolumeMigrationSource("pgdata")].Value) != "node-1" {
			t.Errorf("migration source = %q, want node-1", changeMap[types.KeyObservedVolumeMigrationSource("pgdata")].Value)
		}
		for _, removedKey := range []string{types.KeyObservedVolumeNode("pgdata"), types.KeyObservedVolumeInstance("pgdata"), types.KeyObservedVolumeMountPath("pgdata")} {
			if changeMap[removedKey].Type != store.OpDelete {
				t.Errorf("expected %s to be deleted by the migration", removedKey)
			}
		}
	})
	t.Run("no_home_node", func(t *testing.T) {
		stateStore := store.NewMemoryStore()
		defer stateStore.Close()
		ctx := context.Background()
		types.WriteDesiredVolume(ctx, stateStore, "pgdata", "100Gi", true)
		volumetest.WriteObservedVolume(ctx, stateStore, types.Volume{
			Name: "pgdata", Size: "100Gi", State: types.VolumeDetaching,
			Node: "node-1", Instance: "aaa", MountPath: "/mnt/volumes/pgdata",
		})
		stateStore.Put(ctx, types.KeyObservedVolumeLocality("pgdata"), []byte(types.VolumeLocalityNode))
		writeUnreachableNode(t, stateStore, "node-1")

		guardedKeys := storageMigrationGuardedKeys("pgdata")
		for cycleIndex := 0; cycleIndex < 5; cycleIndex++ {
			changes := helperCollectStorageControllerChanges(t, stateStore)
			for _, change := range changes {
				if guardedKeys[change.Key] {
					t.Errorf("cycle %d: the controller proposes a change to %s", cycleIndex, change.Key)
				}
			}
			applyStorageChanges(t, stateStore, changes)
		}
	})
}

// writeUnreachableNode records a node the storage controller sees as unreachable.
func writeUnreachableNode(t *testing.T, stateStore store.StateStore, nodeID string) {
	t.Helper()
	if writeError := types.WriteNode(context.Background(), stateStore, types.Node{
		ID: nodeID, State: types.NodeUnreachable,
		CapacityCPU: 4000, CapacityMemory: 8192, AvailableCPU: 4000, AvailableMemory: 8192,
	}); writeError != nil {
		t.Fatal(writeError)
	}
}
