// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"context"
	"slices"
	"sync"

	"github.com/boyadzhievb/ccattler/store"
)

// transaction_recording_store_test.go holds the one recording store of the
// controllers tests, exported only to the test binary (Go's export_test
// pattern) so the internal runner tests and the external job-marker tests
// share it (M266+M298 review round 1, P3a).

// TransactionRecordingStore records the success branch of every Transaction
// call and the key of every direct Delete, then delegates, so a test sees
// what was sent to the store (unchanged puts and deletes included).
type TransactionRecordingStore struct {
	store.StateStore              // StateStore serves every call
	recordMutex      sync.Mutex   // recordMutex guards the records below
	transactions     [][]store.Op // transactions are the success branches sent so far
	directDeletes    []string     // directDeletes are the keys deleted by Delete
}

// Transaction records the call's success branch, then delegates.
func (recordingStore *TransactionRecordingStore) Transaction(ctx context.Context, compares []store.Compare, onSuccess []store.Op, onFailure []store.Op) (bool, error) {
	recordingStore.recordMutex.Lock()
	recordingStore.transactions = append(recordingStore.transactions, slices.Clone(onSuccess))
	recordingStore.recordMutex.Unlock()
	return recordingStore.StateStore.Transaction(ctx, compares, onSuccess, onFailure)
}

// Delete records the key, then delegates.
func (recordingStore *TransactionRecordingStore) Delete(ctx context.Context, factKey string) error {
	recordingStore.recordMutex.Lock()
	recordingStore.directDeletes = append(recordingStore.directDeletes, factKey)
	recordingStore.recordMutex.Unlock()
	return recordingStore.StateStore.Delete(ctx, factKey)
}

// SentTransactions returns the success branches sent so far.
func (recordingStore *TransactionRecordingStore) SentTransactions() [][]store.Op {
	recordingStore.recordMutex.Lock()
	defer recordingStore.recordMutex.Unlock()
	return slices.Clone(recordingStore.transactions)
}

// DirectDeletes returns the keys deleted by Delete so far.
func (recordingStore *TransactionRecordingStore) DirectDeletes() []string {
	recordingStore.recordMutex.Lock()
	defer recordingStore.recordMutex.Unlock()
	return slices.Clone(recordingStore.directDeletes)
}
