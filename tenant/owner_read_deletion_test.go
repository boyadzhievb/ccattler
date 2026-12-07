// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package tenant

import (
	"context"
	"maps"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// ownerUnreadableStore fails every read that would return failingServiceName's
// owner fact with errOwnerReadFailed: its Get and every Scan whose prefix
// covers it ("" = every read works).
type ownerUnreadableStore struct {
	store.StateStore          // StateStore serves every other read and write
	failingServiceName string // failingServiceName is the service whose owner cannot be read
}

// Get fails for the owner fact of failingServiceName and reads anything else.
func (unreadableStore *ownerUnreadableStore) Get(ctx context.Context, factKey string) (*store.Fact, error) {
	if unreadableStore.failingServiceName != "" && factKey == types.KeyDesiredServiceOwner(unreadableStore.failingServiceName) {
		return nil, errOwnerReadFailed
	}
	return unreadableStore.StateStore.Get(ctx, factKey)
}

// Scan fails when its prefix covers the owner fact of failingServiceName.
func (unreadableStore *ownerUnreadableStore) Scan(ctx context.Context, prefix string) ([]store.Fact, error) {
	if unreadableStore.failingServiceName != "" &&
		strings.HasPrefix(types.KeyDesiredServiceOwner(unreadableStore.failingServiceName), prefix) {
		return nil, errOwnerReadFailed
	}
	return unreadableStore.StateStore.Scan(ctx, prefix)
}

// deletingTenantServices are payments' services in the deletion test.
var deletingTenantServices = []string{"checkout", "orders"}

// seedDeletingTenant writes payments (being deleted) with checkout and orders
// it owns, each with desired and effective facts and an export.
func seedDeletingTenant(t *testing.T) *store.MemoryStore {
	t.Helper()
	ctx := context.Background()
	memoryStore := store.NewMemoryStore()
	t.Cleanup(func() { _ = memoryStore.Close() })
	putFact := func(factKey string, factValue string) { _, _ = memoryStore.Put(ctx, factKey, []byte(factValue)) }
	putFact(types.KeyDesiredTenant("payments"), "")
	putFact(types.KeyDesiredTenantQuotaInstances("payments"), "100")
	putFact(types.KeyDesiredTenantState("payments"), string(TenantDeleting))
	for _, serviceName := range deletingTenantServices {
		putFact(types.KeyDesiredService(serviceName), "")
		putFact(types.KeyDesiredServiceImage(serviceName), "nginx:1.28")
		putFact(types.KeyDesiredServiceOwner(serviceName), "payments")
		putFact(types.KeyEffectiveServiceInstances(serviceName), "1")
		putFact(types.KeyExportService(serviceName), "payments")
	}
	return memoryStore
}

// storedFactValues returns every stored key with its value.
func storedFactValues(t *testing.T, memoryStore *store.MemoryStore) map[string]string {
	t.Helper()
	allFacts, scanError := memoryStore.Scan(context.Background(), "")
	if scanError != nil {
		t.Fatal(scanError)
	}
	factValues := make(map[string]string, len(allFacts))
	for _, fact := range allFacts {
		factValues[fact.Key] = string(fact.Value)
	}
	return factValues
}

// assertServicesRemovedWhole checks that no desired, effective or export fact
// of the deleting tenant's services is left.
func assertServicesRemovedWhole(t *testing.T, runName string, memoryStore *store.MemoryStore) {
	t.Helper()
	for _, serviceName := range deletingTenantServices {
		for _, removedKey := range []string{types.KeyDesiredService(serviceName), types.KeyDesiredServiceImage(serviceName),
			types.KeyDesiredServiceOwner(serviceName), types.KeyEffectiveServiceInstances(serviceName)} {
			if remainingFact, _ := memoryStore.Get(context.Background(), removedKey); remainingFact != nil {
				t.Errorf("%s with readable owners: %s is still there", runName, removedKey)
			}
		}
	}
}

// TestOwnerReadErrorDeletesNothing: spec service-ownership, "An owner read
// error deletes nothing". While orders' owner cannot be read, garbage
// collection and tenant deletion of payments delete no fact and report the
// error; once the read works, checkout and orders are removed whole.
func TestOwnerReadErrorDeletesNothing(t *testing.T) {
	ctx := context.Background()
	runs := map[string]func(factStore store.StateStore) error{
		"garbage collection": func(factStore store.StateStore) error {
			_, collectError := NewGarbageCollector(factStore, NewTenantRegistry(factStore)).DeleteTenantResources(ctx, "payments")
			return collectError
		},
		"tenant deletion": func(factStore store.StateStore) error {
			_, deleteError := NewTenantLifecycle(factStore, NewTenantRegistry(factStore)).DeleteTenant(ctx, "payments")
			return deleteError
		},
	}
	for runName, runDeletion := range runs {
		memoryStore := seedDeletingTenant(t)
		factsBefore := storedFactValues(t, memoryStore)
		failingStore := &ownerUnreadableStore{StateStore: memoryStore, failingServiceName: "orders"}
		if runError := runDeletion(failingStore); runError == nil {
			t.Errorf("%s with orders' owner unreadable reported no error", runName)
		}
		if factsAfter := storedFactValues(t, memoryStore); !maps.Equal(factsAfter, factsBefore) {
			t.Errorf("%s with orders' owner unreadable changed the store:\nbefore %v\nafter  %v", runName, factsBefore, factsAfter)
		}

		failingStore.failingServiceName = "" // the owner read works again
		if runError := runDeletion(failingStore); runError != nil {
			t.Errorf("%s with readable owners: %v", runName, runError)
		}
		assertServicesRemovedWhole(t, runName, memoryStore)
	}
}
