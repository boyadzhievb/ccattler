// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package tenant

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// errInjectedInstanceFailure is the store error the tenant GC test injects.
var errInjectedInstanceFailure = errors.New("injected instance write failure")

// tenantGCJobInstanceID and tenantGCServiceInstanceID are the payments
// instances the tenant GC test deletes: a job instance named like service
// checkout (with its marker) and a service instance.
const (
	tenantGCJobInstanceID     = "checkout-j1"
	tenantGCServiceInstanceID = "checkout-a1"
)

// tenantGCFaultStore fails every write touching failingInstanceID, records
// direct deletes, and runs afterDerivedScan once after the derived/instance/
// scan.
type tenantGCFaultStore struct {
	store.StateStore             // StateStore is the memory store
	failingInstanceID string     // failingInstanceID's transactions and deletes fail ("" = none)
	afterDerivedScan  func()     // afterDerivedScan runs once after the first derived/instance/ scan
	recordMutex       sync.Mutex // recordMutex guards directDeletes
	directDeletes     []string   // directDeletes are the keys passed to Delete
}

// isInstanceKey reports whether factKey belongs to instanceID.
func isInstanceKey(factKey string, instanceID string) bool {
	return instanceID != "" && (strings.Contains(factKey, "/"+instanceID+"/") || strings.HasSuffix(factKey, "/"+instanceID))
}

// Scan runs the scan, then the derived/instance/ hook once.
func (faultStore *tenantGCFaultStore) Scan(ctx context.Context, prefix string) ([]store.Fact, error) {
	scannedFacts, scanError := faultStore.StateStore.Scan(ctx, prefix)
	if prefix == types.ScanDerivedInstances && faultStore.afterDerivedScan != nil {
		hook := faultStore.afterDerivedScan
		faultStore.afterDerivedScan = nil
		hook()
	}
	return scannedFacts, scanError
}

// Delete records the key and fails it for the failing instance.
func (faultStore *tenantGCFaultStore) Delete(ctx context.Context, factKey string) error {
	faultStore.recordMutex.Lock()
	faultStore.directDeletes = append(faultStore.directDeletes, factKey)
	faultStore.recordMutex.Unlock()
	if isInstanceKey(factKey, faultStore.failingInstanceID) && strings.HasSuffix(factKey, "/service") {
		return errInjectedInstanceFailure
	}
	return faultStore.StateStore.Delete(ctx, factKey)
}

// Transaction fails when an op touches the failing instance.
func (faultStore *tenantGCFaultStore) Transaction(ctx context.Context, compares []store.Compare, onSuccess []store.Op, onFailure []store.Op) (bool, error) {
	for _, operation := range onSuccess {
		if isInstanceKey(operation.Key, faultStore.failingInstanceID) {
			return false, errInjectedInstanceFailure
		}
	}
	return faultStore.StateStore.Transaction(ctx, compares, onSuccess, onFailure)
}

// seedTenantGCInstances stores tenant payments, its service checkout and
// both instances; it returns each instance's keys.
func seedTenantGCInstances(t *testing.T, memoryStore *store.MemoryStore) map[string][]string {
	t.Helper()
	ctx := context.Background()
	seedFacts := map[string]string{
		types.KeyDesiredTenant("payments"):                      "",
		types.KeyDesiredTenantState("payments"):                 "active",
		types.KeyDesiredService("checkout"):                     "",
		types.KeyDesiredServiceImage("checkout"):                "nginx:1.28",
		types.KeyDesiredServiceOwner("checkout"):                "payments",
		types.KeyDerivedJobInstanceOwner(tenantGCJobInstanceID): "checkout",
	}
	instanceKeys := make(map[string][]string)
	for _, instanceID := range []string{tenantGCJobInstanceID, tenantGCServiceInstanceID} {
		perInstance := map[string]string{
			types.KeyObservedInstanceService(instanceID): "checkout",
			types.KeyObservedInstanceState(instanceID):   string(types.InstanceStopped),
			types.KeyDerivedInstanceImage(instanceID):    "nginx:1.28",
			types.KeyPlacementInstance(instanceID):       "node-1",
		}
		for factKey, factValue := range perInstance {
			seedFacts[factKey] = factValue
			instanceKeys[instanceID] = append(instanceKeys[instanceID], factKey)
		}
	}
	instanceKeys[tenantGCJobInstanceID] = append(instanceKeys[tenantGCJobInstanceID], types.KeyDerivedJobInstanceOwner(tenantGCJobInstanceID))
	for factKey, factValue := range seedFacts {
		if _, putError := memoryStore.Put(ctx, factKey, []byte(factValue)); putError != nil {
			t.Fatal(putError)
		}
	}
	return instanceKeys
}

// presentKeys returns the keys of factKeys still stored.
func presentKeys(memoryStore *store.MemoryStore, factKeys []string) []string {
	var present []string
	for _, factKey := range factKeys {
		if fact, _ := memoryStore.Get(context.Background(), factKey); fact != nil {
			present = append(present, factKey)
		}
	}
	return present
}

// storedKeyCount returns how many facts the store holds.
func storedKeyCount(t *testing.T, memoryStore *store.MemoryStore) int {
	t.Helper()
	allFacts, scanError := memoryStore.Scan(context.Background(), "")
	if scanError != nil {
		t.Fatal(scanError)
	}
	return len(allFacts)
}

// TestTenantGCDeletesEachInstanceInOneTransaction: design D7 (decision A,
// 2026-12-08). The tenant garbage collector deletes each instance (marker,
// mapping and its other facts) in its own transaction fenced on the scanned
// revisions, never by single deletes: a failed transaction leaves that
// instance whole and uncounted, and a change after the scan leaves the
// changed instance whole.
func TestTenantGCDeletesEachInstanceInOneTransaction(t *testing.T) {
	t.Run("failed instance transaction", func(t *testing.T) {
		memoryStore := store.NewMemoryStore()
		defer memoryStore.Close()
		instanceKeys := seedTenantGCInstances(t, memoryStore)
		faultStore := &tenantGCFaultStore{StateStore: memoryStore, failingInstanceID: tenantGCJobInstanceID}
		keysBefore := storedKeyCount(t, memoryStore)
		result, collectError := NewGarbageCollector(faultStore, NewTenantRegistry(faultStore)).DeleteTenantResources(context.Background(), "payments")
		if collectError != nil {
			t.Fatal(collectError)
		}
		if remaining := presentKeys(memoryStore, instanceKeys[tenantGCJobInstanceID]); len(remaining) != len(instanceKeys[tenantGCJobInstanceID]) {
			t.Errorf("after a failed transaction %d of %d keys of %s remain (%v), want all", len(remaining),
				len(instanceKeys[tenantGCJobInstanceID]), tenantGCJobInstanceID, remaining)
		}
		if remaining := presentKeys(memoryStore, instanceKeys[tenantGCServiceInstanceID]); len(remaining) != 0 {
			t.Errorf("%s keys remain after its transaction: %v", tenantGCServiceInstanceID, remaining)
		}
		if removed := keysBefore - storedKeyCount(t, memoryStore); result.TotalKeysDeleted != removed {
			t.Errorf("TotalKeysDeleted %d, but %d keys were removed (a failed instance's keys are not counted)", result.TotalKeysDeleted, removed)
		}
		for _, deletedKey := range faultStore.directDeletes {
			if isInstanceKey(deletedKey, tenantGCJobInstanceID) || isInstanceKey(deletedKey, tenantGCServiceInstanceID) {
				t.Errorf("instance key %s was deleted by a single Delete, not in its instance's transaction", deletedKey)
			}
		}
	})

	t.Run("stale scan", func(t *testing.T) {
		memoryStore := store.NewMemoryStore()
		defer memoryStore.Close()
		instanceKeys := seedTenantGCInstances(t, memoryStore)
		faultStore := &tenantGCFaultStore{StateStore: memoryStore, afterDerivedScan: func() {
			_, _ = memoryStore.Put(context.Background(), types.KeyObservedInstanceState(tenantGCServiceInstanceID), []byte(types.InstanceStarting))
		}}
		if _, collectError := NewGarbageCollector(faultStore, NewTenantRegistry(faultStore)).DeleteTenantResources(context.Background(), "payments"); collectError != nil {
			t.Fatal(collectError)
		}
		if remaining := presentKeys(memoryStore, instanceKeys[tenantGCServiceInstanceID]); len(remaining) != len(instanceKeys[tenantGCServiceInstanceID]) {
			t.Errorf("%s changed after the scan, but %d of %d keys remain (%v), want all", tenantGCServiceInstanceID, len(remaining),
				len(instanceKeys[tenantGCServiceInstanceID]), remaining)
		}
		if remaining := presentKeys(memoryStore, instanceKeys[tenantGCJobInstanceID]); len(remaining) != 0 {
			t.Errorf("unchanged %s keys remain: %v", tenantGCJobInstanceID, remaining)
		}
	})
}
