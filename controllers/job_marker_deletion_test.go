// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/api"
	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/tenant"
	"github.com/boyadzhievb/ccattler/types"
)

// markerJobInstanceID is the stopped job instance the deletion paths remove.
const markerJobInstanceID = "checkout-j1"

// TestJobMarkerIsDeletedOnlyWithItsMapping: design D7 (decision A,
// 2026-12-08). Instance GC, /api/gc and the tenant garbage collector delete a
// job instance's marker only together with its mapping. That no other code
// deletes the marker alone is enforced by the server's guarded store (D11,
// types/TestGuardedStoreRefusesMarkerDeleteWithoutMapping), which replaced
// this test's source scan; /api/gc and the collector run over that guard here.
func TestJobMarkerIsDeletedOnlyWithItsMapping(t *testing.T) {
	t.Run("instance GC", assertInstanceGCDeletesMarkerWithMapping)
	t.Run("manual GC", assertManualGCDeletesMarkerWithMapping)
	t.Run("tenant GC", assertTenantGCDeletesMarkerWithMapping)
}

// stoppedJobInstanceFacts are a stopped job instance named like service
// checkout: mapping, marker and the usual instance facts.
func stoppedJobInstanceFacts() map[string]string {
	return map[string]string{
		types.KeyObservedInstance(markerJobInstanceID):        "",
		types.KeyObservedInstanceService(markerJobInstanceID): "checkout",
		types.KeyObservedInstanceState(markerJobInstanceID):   string(types.InstanceStopped),
		types.KeyDerivedJobInstanceOwner(markerJobInstanceID): "checkout",
		types.KeyDerivedInstanceImage(markerJobInstanceID):    "nginx:1.28",
		types.KeyPlacementInstance(markerJobInstanceID):       "node-1",
	}
}

// assertInstanceGCDeletesMarkerWithMapping: instance GC's changes delete the
// marker in the same atomic group as the mapping.
func assertInstanceGCDeletesMarkerWithMapping(t *testing.T) {
	var scannedFacts []store.Fact
	for factKey, factValue := range stoppedJobInstanceFacts() {
		scannedFacts = append(scannedFacts, store.Fact{Key: factKey, Value: []byte(factValue)})
	}
	// The runner hands controllers key-sorted scans; store.FactsWithPrefix relies on it.
	slices.SortFunc(scannedFacts, func(left, right store.Fact) int { return strings.Compare(left.Key, right.Key) })
	instanceGC := controllers.NewInstanceGCController()
	instanceGC.NowFunc = func() time.Time { return time.Now().Add(instanceGC.RetentionPeriod) }
	changes, reconcileError := instanceGC.Reconcile(context.Background(), scannedFacts)
	if reconcileError != nil {
		t.Fatal(reconcileError)
	}
	groupByDeletedKey := make(map[string]string)
	for _, change := range changes {
		if change.Type == store.OpDelete {
			groupByDeletedKey[change.Key] = change.Group
		}
	}
	markerGroup, deletesMarker := groupByDeletedKey[types.KeyDerivedJobInstanceOwner(markerJobInstanceID)]
	mappingGroup, deletesMapping := groupByDeletedKey[types.KeyObservedInstanceService(markerJobInstanceID)]
	if !deletesMarker || !deletesMapping || markerGroup == "" || markerGroup != mappingGroup {
		t.Errorf("instance GC deletes marker %v (group %q) and mapping %v (group %q), want both in one group",
			deletesMarker, markerGroup, deletesMapping, mappingGroup)
	}
}

// newRecordingStore seeds a memory store and returns it with a recording
// store (controllers.TransactionRecordingStore) over its guarded wrapper, as
// the server's components see it, to check how the marker is deleted.
func newRecordingStore(t *testing.T, seedFacts map[string]string) (*store.MemoryStore, *controllers.TransactionRecordingStore) {
	t.Helper()
	memoryStore := store.NewMemoryStore()
	t.Cleanup(func() { memoryStore.Close() })
	for factKey, factValue := range seedFacts {
		if _, putError := memoryStore.Put(context.Background(), factKey, []byte(factValue)); putError != nil {
			t.Fatal(putError)
		}
	}
	return memoryStore, &controllers.TransactionRecordingStore{StateStore: types.NewJobMarkerGuardedStore(memoryStore)}
}

// assertManualGCDeletesMarkerWithMapping: POST /api/gc deletes the marker
// only inside a transaction that also deletes the mapping.
func assertManualGCDeletesMarkerWithMapping(t *testing.T) {
	memoryStore, recordingStore := newRecordingStore(t, stoppedJobInstanceFacts())
	apiServer := api.NewServer(recordingStore)
	apiAuthorizer := security.NewAPIAuthorizer()
	apiAuthorizer.Grant("user:gc-admin", security.CapabilityClusterAdmin, security.ScopeCluster)
	apiServer.SetAPIAuthorizer(apiAuthorizer)
	gcAdmin := security.Principal{Kind: security.PrincipalKindUser, Name: "gc-admin"}
	request := httptest.NewRequest(http.MethodPost, "/api/gc", nil)
	request = request.WithContext(security.WithPrincipal(security.WithPrincipalStruct(request.Context(), gcAdmin), "user:gc-admin"))
	responseRecorder := httptest.NewRecorder()
	apiServer.Handler().ServeHTTP(responseRecorder, request)
	if responseRecorder.Code != http.StatusOK {
		t.Fatalf("POST /api/gc: HTTP %d %s", responseRecorder.Code, responseRecorder.Body.String())
	}
	assertMarkerDeletedWithMapping(t, "/api/gc", memoryStore, recordingStore)
}

// assertTenantGCDeletesMarkerWithMapping: deleting tenant payments, which
// owns checkout, deletes the job instance's marker only inside a transaction
// that also deletes the mapping.
func assertTenantGCDeletesMarkerWithMapping(t *testing.T) {
	tenantFacts := stoppedJobInstanceFacts()
	tenantFacts[types.KeyDesiredTenant("payments")] = ""
	tenantFacts[types.KeyDesiredTenantState("payments")] = "active"
	tenantFacts[types.KeyDesiredService("checkout")] = ""
	tenantFacts[types.KeyDesiredServiceOwner("checkout")] = "payments"
	memoryStore, recordingStore := newRecordingStore(t, tenantFacts)
	if _, deleteError := tenant.NewGarbageCollector(recordingStore, tenant.NewTenantRegistry(recordingStore)).DeleteTenantResources(context.Background(), "payments"); deleteError != nil {
		t.Fatal(deleteError)
	}
	assertMarkerDeletedWithMapping(t, "tenant GC", memoryStore, recordingStore)
}

// deletedKeysOf returns the keys a transaction's operations delete.
func deletedKeysOf(operations []store.Op) []string {
	var deletedKeys []string
	for _, operation := range operations {
		if operation.Type == store.OpDelete {
			deletedKeys = append(deletedKeys, operation.Key)
		}
	}
	return deletedKeys
}

// assertMarkerDeletedWithMapping checks a deletion path's record: the marker
// was deleted, never by a direct Delete, and only in a transaction that also
// deleted the mapping.
func assertMarkerDeletedWithMapping(t *testing.T, pathName string, memoryStore *store.MemoryStore, recordingStore *controllers.TransactionRecordingStore) {
	t.Helper()
	markerKey, mappingKey := types.KeyDerivedJobInstanceOwner(markerJobInstanceID), types.KeyObservedInstanceService(markerJobInstanceID)
	if slices.Contains(recordingStore.DirectDeletes(), markerKey) {
		t.Errorf("%s deleted the marker with a direct Delete", pathName)
	}
	markerDeleted := false
	for _, operations := range recordingStore.SentTransactions() {
		deletedKeys := deletedKeysOf(operations)
		if slices.Contains(deletedKeys, markerKey) {
			markerDeleted = true
			if !slices.Contains(deletedKeys, mappingKey) {
				t.Errorf("%s deleted the marker in a transaction without the mapping: %v", pathName, deletedKeys)
			}
		}
	}
	if _, getError := memoryStore.Get(context.Background(), markerKey); !markerDeleted || getError == nil {
		t.Errorf("%s did not delete the stopped job instance's marker (in a transaction %v)", pathName, markerDeleted)
	}
}
