// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package volumetest

import (
	"context"
	"errors"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// failingTransactionStore fails every Transaction, as a store outage would.
type failingTransactionStore struct {
	store.StateStore // StateStore serves every other call.
}

// Transaction always fails.
func (failingTransactionStore) Transaction(context.Context, []store.Compare, []store.Op, []store.Op) (bool, error) {
	return false, errors.New("store unavailable")
}

// TestWriteObservedVolumeFailedTransactionLeavesNoKey: a failed write saves no key of the record (M320
// decision 9): tests that plant a record with the helper plant it atomically.
func TestWriteObservedVolumeFailedTransactionLeavesNoKey(t *testing.T) {
	memoryStore := store.NewMemoryStore()
	defer memoryStore.Close()

	writeError := WriteObservedVolume(context.Background(), failingTransactionStore{memoryStore},
		types.Volume{Name: "data", Size: "1Gi", State: types.VolumeAvailable})

	if writeError == nil {
		t.Fatal("WriteObservedVolume returned no error for a failing transaction")
	}
	if facts, scanError := memoryStore.Scan(context.Background(), types.KeyObservedVolume("data")); scanError != nil || len(facts) != 0 {
		t.Errorf("keys left behind = %v, %v, want none", facts, scanError)
	}
}
