// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/storage"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
	"github.com/boyadzhievb/ccattler/types/volumetest"
)

// sharedProvider is a storage provider whose volumes many may use at once.
type sharedProvider struct{ storage.StorageProvider }

// SupportsSharedAttach says yes.
func (sharedProvider) SupportsSharedAttach() bool { return true }

// TestExclusiveVolumePaths: only the directories of volumes that are not shared are checked for mounts before a
// leftover counts as gone (M374 D4).
func TestExclusiveVolumePaths(t *testing.T) {
	ctx := context.Background()
	for name, testCase := range map[string]struct {
		shared bool     // shared says the provider shares its volumes.
		want   []string // want are the exclusive directories.
	}{
		"exclusive volume": {want: []string{"/volumes/data"}},
		"shared volume":    {shared: true},
	} {
		t.Run(name, func(t *testing.T) {
			factStore := store.NewMemoryStore()
			defer func() { _ = factStore.Close() }()
			if writeError := volumetest.WriteObservedVolume(ctx, factStore, types.Volume{Name: "data", Size: "1Gi",
				State: types.VolumeAttached, MountPath: "/volumes/data"}); writeError != nil {
				t.Fatal(writeError)
			}
			provider, providerError := storage.NewLocalPathStorageProvider(t.TempDir())
			if providerError != nil {
				t.Fatal(providerError)
			}
			nodeAgent := New("node-1", factStore, nil)
			if testCase.shared {
				nodeAgent.SetStorageProvider(sharedProvider{provider})
			} else {
				nodeAgent.SetStorageProvider(provider)
			}
			paths, readError := nodeAgent.exclusiveVolumePaths(ctx, []string{"/logs/web-a/config/hosts", "/volumes/data"})
			if readError != nil || !slices.Equal(paths, testCase.want) {
				t.Errorf("paths %v, error %v; want %v", paths, readError, testCase.want)
			}
		})
	}
}

// waitingStartRuntime refuses every start because it must wait, as a container without a network of its own
// does for a leftover (M374).
type waitingStartRuntime struct {
	runtime.Runtime // Runtime serves everything else.
}

// Start fails with the mark.
func (waitingStartRuntime) Start(_ context.Context, spec runtime.Spec) error {
	return &runtime.StartError{ID: spec.ID, Reason: "what an interrupted start left is kept",
		PreviousContainer: runtime.StartMustWait}
}

// TestStartThatMustWaitStaysPending: the instance is pending with the reason, not failed.
func TestStartThatMustWaitStaysPending(t *testing.T) {
	cluster := newExclusiveCluster(t, true, volumeGateNodeID)
	nodeAgent := New(volumeGateNodeID, cluster.store, waitingStartRuntime{Runtime: runtime.NewSimulatorRuntime()})
	placePlainInstance(t, cluster, "web-aaaa")
	cluster.put(t, types.KeyDerivedInstanceIncarnation("web-aaaa"), "1")
	runVolumeGateCycles(t, nodeAgent, releaseCycleCount)
	state := cluster.value(types.KeyObservedInstanceState("web-aaaa"))
	reason := cluster.value(types.KeyObservedInstanceStatusReason("web-aaaa"))
	if state != string(types.InstancePending) || reason != "what an interrupted start left is kept" {
		t.Errorf("state %q, reason %q", state, reason)
	}
}

// unreadableTypeStore cannot read the type of a volume.
type unreadableTypeStore struct{ store.StateStore }

// Get fails for a volume's observed type.
func (failing unreadableTypeStore) Get(ctx context.Context, key string) (*store.Fact, error) {
	if key == types.KeyObservedVolumeType("data") {
		return nil, errors.New("the store does not answer")
	}
	return failing.StateStore.Get(ctx, key)
}

// TestUnreadableVolumeTypeCountsAsExclusive: whether the volume is shared is not known, so its mounts are checked.
func TestUnreadableVolumeTypeCountsAsExclusive(t *testing.T) {
	ctx := context.Background()
	factStore := store.NewMemoryStore()
	defer func() { _ = factStore.Close() }()
	if writeError := volumetest.WriteObservedVolume(ctx, factStore, types.Volume{Name: "data", Size: "1Gi",
		State: types.VolumeAttached, MountPath: "/volumes/data"}); writeError != nil {
		t.Fatal(writeError)
	}
	provider, providerError := storage.NewLocalPathStorageProvider(t.TempDir())
	if providerError != nil {
		t.Fatal(providerError)
	}
	nodeAgent := New("node-1", unreadableTypeStore{factStore}, nil)
	nodeAgent.SetStorageProvider(sharedProvider{provider})
	nodeAgent.SetLocalStorageProvider(sharedProvider{provider})
	paths, readError := nodeAgent.exclusiveVolumePaths(ctx, []string{"/volumes/data"})
	if readError != nil || !slices.Equal(paths, []string{"/volumes/data"}) {
		t.Errorf("paths %v, error %v", paths, readError)
	}
}
