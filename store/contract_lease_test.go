// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package store

import (
	"context"
	"errors"
	"time"
)

// Lease and close cases of the store contract suite (contract_test.go has the
// framework). A backend supports leases fully or reports it has none (D7).

// declarationProbeLeaseTTLSeconds is the TTL the declaration case asks for.
const declarationProbeLeaseTTLSeconds = 60

// leaseExpiryGrace is how long after its TTL a lease may take to expire.
const leaseExpiryGrace = 5 * time.Second

// leaseRenewalPeriods is how many TTLs the renewal case keeps its lease alive.
const leaseRenewalPeriods = 3

// ungrantedLeaseID is a lease ID no backend in the suite has granted.
const ungrantedLeaseID int64 = 0x5eed_c0de_0001

// mustGrantLease grants a lease of ttlSeconds or fails the case.
func mustGrantLease(t contractT, stateStore StateStore, ttlSeconds int64) int64 {
	t.Helper()
	leaseID, grantError := stateStore.GrantLease(t.Context(), ttlSeconds)
	if grantError != nil {
		t.Fatalf("GrantLease(%d): %v", ttlSeconds, grantError)
	}
	return leaseID
}

// putLeasedKeyAndWatch grants the shortest lease, puts key with it, and
// returns the lease and a watch on key from the next revision.
func putLeasedKeyAndWatch(t contractT, fixture storeContractFixture, key string) (int64, <-chan Event) {
	t.Helper()
	stateStore := fixture.stateStore
	leaseID := mustGrantLease(t, stateStore, fixture.harness.shortestLeaseTTLSeconds)
	if _, putError := stateStore.PutWithLease(t.Context(), key, []byte("leased"), leaseID); putError != nil {
		t.Fatalf("PutWithLease: %v", putError)
	}
	if fact := mustGetFact(t, stateStore, key); fact.LeaseID != leaseID {
		t.Errorf("%s reports lease %d, want %d", key, fact.LeaseID, leaseID)
	}
	return leaseID, openWatchFromNextRevision(t, t.Context(), stateStore, key, false)
}

// expectKeyDeleted waits for a delete of key on the watch, then checks Get
// reports ErrKeyNotFound.
func expectKeyDeleted(t contractT, stateStore StateStore, watchChannel <-chan Event, key string, within time.Duration) {
	t.Helper()
	event, received := receiveWithin(watchChannel, within)
	if !received || event.Type != EventDelete || event.Fact.Key != key {
		t.Fatalf("within %s: got %s (received %v), want a delete of %s", within, describeContractEvent(event), received, key)
	}
	if _, getError := stateStore.Get(t.Context(), key); !errors.Is(getError, ErrKeyNotFound) {
		t.Errorf("Get(%s) after the delete event: %v, want ErrKeyNotFound", key, getError)
	}
}

// checkLeaseSupportMatchesDeclaration: GrantLease returns an ID other than 0
// exactly when the harness declares lease support.
func checkLeaseSupportMatchesDeclaration(t contractT, fixture storeContractFixture) {
	leaseID := mustGrantLease(t, fixture.stateStore, declarationProbeLeaseTTLSeconds)
	if grantedLease := leaseID != 0; grantedLease != fixture.harness.supportsLeases {
		t.Errorf("GrantLease returned lease %d; the harness declares lease support %v", leaseID, fixture.harness.supportsLeases)
	}
	if leaseID != 0 && fixture.harness.supportsLeases {
		if revokeError := fixture.stateStore.RevokeLease(t.Context(), leaseID); revokeError != nil {
			t.Errorf("RevokeLease: %v", revokeError)
		}
	}
}

// checkLeaseExpiryDeletesKeys: an unrenewed lease expires and deletes its key
// with a delete event.
func checkLeaseExpiryDeletesKeys(t contractT, fixture storeContractFixture) {
	const key = "/lease/expiry"
	_, watchChannel := putLeasedKeyAndWatch(t, fixture, key)
	ttl := time.Duration(fixture.harness.shortestLeaseTTLSeconds) * time.Second
	expectKeyDeleted(t, fixture.stateStore, watchChannel, key, ttl+leaseExpiryGrace)
}

// checkLeaseRenewalKeepsKeys: a lease renewed within each TTL keeps its key
// for leaseRenewalPeriods TTLs.
func checkLeaseRenewalKeepsKeys(t contractT, fixture storeContractFixture) {
	const key = "/lease/renewed"
	stateStore := fixture.stateStore
	leaseID, watchChannel := putLeasedKeyAndWatch(t, fixture, key)
	ttl := time.Duration(fixture.harness.shortestLeaseTTLSeconds) * time.Second
	renewalTicker := time.NewTicker(ttl / 2)
	defer renewalTicker.Stop()
	renewalEnd := time.NewTimer(leaseRenewalPeriods * ttl)
	defer renewalEnd.Stop()
	for renewing := true; renewing; {
		select {
		case <-renewalTicker.C:
			if _, renewError := stateStore.RenewLease(t.Context(), leaseID); renewError != nil {
				t.Fatalf("RenewLease: %v", renewError)
			}
		case event := <-watchChannel:
			t.Fatalf("while renewing: got %s, want no change", describeContractEvent(event))
		case <-renewalEnd.C:
			renewing = false
		}
	}
	if fact := mustGetFact(t, stateStore, key); fact.LeaseID != leaseID {
		t.Errorf("after renewals %s reports lease %d, want %d", key, fact.LeaseID, leaseID)
	}
}

// checkLeaseRevokeDeletesKeys: revoking a lease deletes its key at once, with
// a delete event.
func checkLeaseRevokeDeletesKeys(t contractT, fixture storeContractFixture) {
	const key = "/lease/revoked"
	leaseID, watchChannel := putLeasedKeyAndWatch(t, fixture, key)
	if revokeError := fixture.stateStore.RevokeLease(t.Context(), leaseID); revokeError != nil {
		t.Fatalf("RevokeLease: %v", revokeError)
	}
	if _, getError := fixture.stateStore.Get(t.Context(), key); !errors.Is(getError, ErrKeyNotFound) {
		t.Errorf("Get(%s) right after RevokeLease: %v, want ErrKeyNotFound", key, getError)
	}
	expectKeyDeleted(t, fixture.stateStore, watchChannel, key, contractEventTimeout)
}

// checkNoLeaseSupportIsReported: a store without leases grants lease 0
// without advancing the revision, and a put with lease 0 is a plain put.
func checkNoLeaseSupportIsReported(t contractT, fixture storeContractFixture) {
	stateStore := fixture.stateStore
	mustPut(t, stateStore, "/no-lease/seed", "seed")
	revisionBefore := mustRevision(t, stateStore)
	if leaseID := mustGrantLease(t, stateStore, declarationProbeLeaseTTLSeconds); leaseID != 0 {
		t.Errorf("GrantLease on a store without leases returned %d, want 0", leaseID)
	}
	if revisionAfter := mustRevision(t, stateStore); revisionAfter != revisionBefore {
		t.Errorf("GrantLease moved the revision from %d to %d", revisionBefore, revisionAfter)
	}
	if _, putError := stateStore.PutWithLease(t.Context(), "/no-lease/k", []byte("v"), 0); putError != nil {
		t.Fatalf("PutWithLease with lease 0: %v", putError)
	}
	if fact := mustGetFact(t, stateStore, "/no-lease/k"); string(fact.Value) != "v" || fact.LeaseID != 0 {
		t.Errorf("after PutWithLease with lease 0: %q with lease %d, want v with none", fact.Value, fact.LeaseID)
	}
}

// checkUngrantedLeaseIsRefused: RenewLease and PutWithLease with a lease the
// store never granted return errors and write nothing.
func checkUngrantedLeaseIsRefused(t contractT, fixture storeContractFixture) {
	stateStore := fixture.stateStore
	mustPut(t, stateStore, "/ungranted/seed", "seed")
	revisionBefore := mustRevision(t, stateStore)
	if renewedTTL, renewError := stateStore.RenewLease(t.Context(), ungrantedLeaseID); renewError == nil {
		t.Errorf("RenewLease of an ungranted lease: TTL %d, no error", renewedTTL)
	}
	if putRevision, putError := stateStore.PutWithLease(t.Context(), "/ungranted/k", []byte("v"), ungrantedLeaseID); putError == nil {
		t.Errorf("PutWithLease with an ungranted lease: written at revision %d, no error", putRevision)
	}
	if revisionAfter := mustRevision(t, stateStore); revisionAfter != revisionBefore {
		t.Errorf("revision %d after the refused lease calls, want %d", revisionAfter, revisionBefore)
	}
	if _, getError := stateStore.Get(t.Context(), "/ungranted/k"); !errors.Is(getError, ErrKeyNotFound) {
		t.Errorf("Get of the key put with an ungranted lease: %v, want ErrKeyNotFound", getError)
	}
}

// checkClosedStoreRefusesWork: after Close every operation returns
// ErrStoreClosed and the open watch's channel is closed.
func checkClosedStoreRefusesWork(t contractT, fixture storeContractFixture) {
	stateStore := fixture.stateStore
	mustPut(t, stateStore, "/closed/k", "v")
	openWatch := openWatchFromNextRevision(t, t.Context(), stateStore, "/closed/", true)
	if closeError := stateStore.Close(); closeError != nil {
		t.Fatalf("Close: %v", closeError)
	}
	ctx := t.Context()
	_, getError := stateStore.Get(ctx, "/closed/k")
	_, putError := stateStore.Put(ctx, "/closed/k", []byte("v2"))
	deleteError := stateStore.Delete(ctx, "/closed/k")
	_, scanError := stateStore.Scan(ctx, "/closed/")
	_, transactionError := stateStore.Transaction(ctx, nil, []Op{{Type: OpPut, Key: "/closed/t", Value: []byte("v")}}, nil)
	_, watchError := stateStore.Watch(context.Background(), "/closed/", WatchOption{Prefix: true})
	_, revisionError := stateStore.Revision(ctx)
	operationErrors := map[string]error{"Get": getError, "Put": putError, "Delete": deleteError,
		"Scan": scanError, "Transaction": transactionError, "Watch": watchError, "Revision": revisionError}
	for _, operationName := range []string{"Get", "Put", "Delete", "Scan", "Transaction", "Watch", "Revision"} {
		if !errors.Is(operationErrors[operationName], ErrStoreClosed) {
			t.Errorf("%s after Close: %v, want ErrStoreClosed", operationName, operationErrors[operationName])
		}
	}
	if event, open := receiveWithin(openWatch, contractEventTimeout); open {
		t.Errorf("open watch after Close: got %s, want the channel closed", describeContractEvent(event))
	}
}
