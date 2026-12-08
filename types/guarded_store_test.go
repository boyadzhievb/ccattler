// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types

import (
	"context"
	"errors"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
)

// TestGuardedStoreRefusesMarkerDeleteWithoutMapping: spec service-ownership,
// "The store refuses a job marker delete without its mapping" (design D11).
// A direct marker Delete and a transaction branch (success or failure) that
// deletes the marker without the same instance's mapping are refused and
// write nothing; a branch deleting both is accepted.
func TestGuardedStoreRefusesMarkerDeleteWithoutMapping(t *testing.T) {
	markerKey, mappingKey := KeyDerivedJobInstanceOwner("j1"), KeyObservedInstanceService("j1")
	otherMappingKey, placementKey := KeyObservedInstanceService("j2"), KeyPlacementInstance("j1")
	markerDelete := store.Op{Type: store.OpDelete, Key: markerKey}
	refusedCases := map[string]func(guardedStore store.StateStore) error{
		"direct delete": func(guardedStore store.StateStore) error {
			return guardedStore.Delete(context.Background(), markerKey)
		},
		"success branch without the mapping": func(guardedStore store.StateStore) error {
			_, transactionError := guardedStore.Transaction(context.Background(), nil,
				[]store.Op{markerDelete, {Type: store.OpDelete, Key: placementKey}}, nil)
			return transactionError
		},
		"success branch with another instance's mapping": func(guardedStore store.StateStore) error {
			_, transactionError := guardedStore.Transaction(context.Background(), nil,
				[]store.Op{markerDelete, {Type: store.OpDelete, Key: otherMappingKey}}, nil)
			return transactionError
		},
		"failure branch without the mapping (mapping only on success)": func(guardedStore store.StateStore) error {
			_, transactionError := guardedStore.Transaction(context.Background(), []store.Compare{{Key: mappingKey, Revision: 0}},
				[]store.Op{{Type: store.OpDelete, Key: mappingKey}}, []store.Op{markerDelete, {Type: store.OpDelete, Key: placementKey}})
			return transactionError
		},
	}
	for caseName, runOperation := range refusedCases {
		memoryStore, guardedStore := newSeededGuardedStore(t)
		revisionBefore, _ := memoryStore.Revision(context.Background())
		if operationError := runOperation(guardedStore); !errors.Is(operationError, ErrJobMarkerDeleteWithoutMapping) {
			t.Errorf("%s: error %v, want ErrJobMarkerDeleteWithoutMapping", caseName, operationError)
		}
		if revisionAfter, _ := memoryStore.Revision(context.Background()); revisionAfter != revisionBefore {
			t.Errorf("%s: a refused operation wrote (revision %d → %d)", caseName, revisionBefore, revisionAfter)
		}
	}

	memoryStore, guardedStore := newSeededGuardedStore(t)
	succeeded, transactionError := guardedStore.Transaction(context.Background(), nil,
		[]store.Op{markerDelete, {Type: store.OpDelete, Key: mappingKey}, {Type: store.OpDelete, Key: placementKey}}, nil)
	if transactionError != nil || !succeeded {
		t.Fatalf("a branch deleting marker and mapping: succeeded %v, error %v; want accepted", succeeded, transactionError)
	}
	for _, deletedKey := range []string{markerKey, mappingKey, placementKey} {
		if fact, _ := memoryStore.Get(context.Background(), deletedKey); fact != nil {
			t.Errorf("accepted transaction left %s", deletedKey)
		}
	}
}

// newSeededGuardedStore returns a memory store holding job instance j1's
// marker, mapping and placement and j2's mapping, and its guarded wrapper.
func newSeededGuardedStore(t *testing.T) (*store.MemoryStore, store.StateStore) {
	t.Helper()
	memoryStore := store.NewMemoryStore()
	t.Cleanup(func() { memoryStore.Close() })
	for factKey, factValue := range map[string]string{
		KeyDerivedJobInstanceOwner("j1"): "checkout", KeyObservedInstanceService("j1"): "checkout",
		KeyPlacementInstance("j1"): "node-1", KeyObservedInstanceService("j2"): "checkout",
	} {
		if _, putError := memoryStore.Put(context.Background(), factKey, []byte(factValue)); putError != nil {
			t.Fatal(putError)
		}
	}
	return memoryStore, NewJobMarkerGuardedStore(memoryStore)
}
