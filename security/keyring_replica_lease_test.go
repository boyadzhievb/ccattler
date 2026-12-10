// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package security

import (
	"context"
	"sync"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// replicaReportTestTicks is how many reporter ticks the store-without-leases test runs.
const replicaReportTestTicks = 3

// leaseRecordingStore wraps a store and records its lease calls.
type leaseRecordingStore struct {
	store.StateStore
	mutex              sync.Mutex // guards the recorded calls
	grantCalls         int        // how often GrantLease was called
	renewedLeaseIDs    []int64    // the lease of every RenewLease call
	putWithLeaseLeases []int64    // the lease of every PutWithLease call
}

// GrantLease records the call and forwards it.
func (recordingStore *leaseRecordingStore) GrantLease(ctx context.Context, ttlSeconds int64) (int64, error) {
	recordingStore.mutex.Lock()
	recordingStore.grantCalls++
	recordingStore.mutex.Unlock()
	return recordingStore.StateStore.GrantLease(ctx, ttlSeconds)
}

// RenewLease records the lease and forwards the call.
func (recordingStore *leaseRecordingStore) RenewLease(ctx context.Context, leaseID int64) (int64, error) {
	recordingStore.mutex.Lock()
	recordingStore.renewedLeaseIDs = append(recordingStore.renewedLeaseIDs, leaseID)
	recordingStore.mutex.Unlock()
	return recordingStore.StateStore.RenewLease(ctx, leaseID)
}

// PutWithLease records the lease and forwards the call.
func (recordingStore *leaseRecordingStore) PutWithLease(ctx context.Context, key string, value []byte, leaseID int64) (int64, error) {
	recordingStore.mutex.Lock()
	recordingStore.putWithLeaseLeases = append(recordingStore.putWithLeaseLeases, leaseID)
	recordingStore.mutex.Unlock()
	return recordingStore.StateStore.PutWithLease(ctx, key, value, leaseID)
}

// newReplicaReportTestCodec opens a keyring codec on the recording store.
func newReplicaReportTestCodec(t *testing.T, recordingStore *leaseRecordingStore) *KeyringEnvelopeCodec {
	t.Helper()
	keyringCodec, codecError := NewKeyringEnvelopeCodec(context.Background(), recordingStore, newTestKeyProvider(t), nil)
	if codecError != nil {
		t.Fatal(codecError)
	}
	return keyringCodec
}

// TestKeyringReplicaReportWithoutLeaseSupport: on a store without leases the
// report is a plain fact, RenewLease is never called, and no PutWithLease names
// a lease other than 0 (spec secret-keyring, "Store without leases").
func TestKeyringReplicaReportWithoutLeaseSupport(t *testing.T) {
	ctx := context.Background()
	recordingStore := &leaseRecordingStore{StateStore: store.NewMemoryStore()}
	keyringCodec := newReplicaReportTestCodec(t, recordingStore)
	var leaseID int64
	for range replicaReportTestTicks {
		leaseID = keyringCodec.publishKeyringReplicaReport(ctx, "cp-1", "v-test", leaseID)
	}
	reportFact, getError := recordingStore.Get(ctx, types.KeyObservedKeyringReplica("cp-1"))
	if getError != nil {
		t.Fatalf("report not written: %v", getError)
	}
	if reportFact.LeaseID != 0 {
		t.Errorf("report stored with lease %d, want none", reportFact.LeaseID)
	}
	if len(recordingStore.renewedLeaseIDs) != 0 {
		t.Errorf("RenewLease called with %v, want never", recordingStore.renewedLeaseIDs)
	}
	for _, putLeaseID := range recordingStore.putWithLeaseLeases {
		if putLeaseID != 0 {
			t.Errorf("PutWithLease named lease %d, which the store did not grant", putLeaseID)
		}
	}
}
