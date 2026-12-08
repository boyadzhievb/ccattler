// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package integration

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"sort"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/api"
	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/tenant"
	"github.com/boyadzhievb/ccattler/types"
)

// Instances of the deleter comparison: a1 is the stopped instance every
// deleter removes, a10 its running neighbour of another tenant (same text
// prefix), and oversized a stopped instance with more facts than one
// transaction holds.
const (
	deleterInstanceID   = "a1"
	neighbourInstanceID = "a10"
	oversizedInstanceID = "big1"
	// oversizedDerivedFieldCount gives oversized more compares and deletes than one transaction allows.
	oversizedDerivedFieldCount = 70
)

// deleterInstanceKeys returns every key of a stopped instance of service
// checkout on node-1: root, observed and derived fields (job marker
// included), allocation, placement and node index.
func deleterInstanceKeys(instanceID string, state types.InstanceState) map[string]string {
	return map[string]string{
		types.KeyObservedInstance(instanceID):                "",
		types.KeyObservedInstanceService(instanceID):         "checkout",
		types.KeyObservedInstanceState(instanceID):           string(state),
		types.KeyDerivedInstanceImage(instanceID):            "nginx:1.28",
		types.KeyDerivedJobInstanceOwner(instanceID):         "checkout",
		types.KeyNetworkAllocation(instanceID):               "10.100.0.9",
		types.KeyPlacementInstance(instanceID):               "node-1",
		types.KeyPlacementNodeInstance("node-1", instanceID): "",
	}
}

// seedDeleterStore stores tenant payments owning checkout, frontend owning
// web, a1 and oversized (checkout, stopped) and a10 (web, running).
func seedDeleterStore(t *testing.T) (*store.MemoryStore, map[string][]string) {
	t.Helper()
	memoryStore := store.NewMemoryStore()
	t.Cleanup(func() { memoryStore.Close() })
	seedFacts := map[string]string{
		types.KeyDesiredTenant("payments"): "", types.KeyDesiredTenantState("payments"): "active",
		types.KeyDesiredService("checkout"): "", types.KeyDesiredServiceOwner("checkout"): "payments",
		types.KeyDesiredService("web"): "", types.KeyDesiredServiceOwner("web"): "frontend",
	}
	instanceKeys := map[string]map[string]string{
		deleterInstanceID:   deleterInstanceKeys(deleterInstanceID, types.InstanceStopped),
		neighbourInstanceID: deleterInstanceKeys(neighbourInstanceID, types.InstanceRunning),
		oversizedInstanceID: deleterInstanceKeys(oversizedInstanceID, types.InstanceStopped),
	}
	instanceKeys[neighbourInstanceID][types.KeyObservedInstanceService(neighbourInstanceID)] = "web"
	for fieldIndex := range oversizedDerivedFieldCount {
		instanceKeys[oversizedInstanceID][fmt.Sprintf("%s%s/field-%03d", types.ScanDerivedInstances, oversizedInstanceID, fieldIndex)] = "x"
	}
	keysByInstance := make(map[string][]string, len(instanceKeys))
	for instanceID, keyValues := range instanceKeys {
		maps.Copy(seedFacts, keyValues)
		keysByInstance[instanceID] = slices.Sorted(maps.Keys(keyValues))
	}
	for factKey, factValue := range seedFacts {
		if _, putError := memoryStore.Put(context.Background(), factKey, []byte(factValue)); putError != nil {
			t.Fatal(putError)
		}
	}
	return memoryStore, keysByInstance
}

// presentInstanceKeys returns the keys of instanceKeys still stored.
func presentInstanceKeys(memoryStore *store.MemoryStore, instanceKeys []string) []string {
	var present []string
	for _, instanceKey := range instanceKeys {
		if fact, _ := memoryStore.Get(context.Background(), instanceKey); fact != nil {
			present = append(present, instanceKey)
		}
	}
	return present
}

// runManualGC posts /api/gc as a cluster admin.
func runManualGC(t *testing.T, memoryStore *store.MemoryStore) {
	t.Helper()
	apiServer := api.NewServer(memoryStore)
	apiAuthorizer := security.NewAPIAuthorizer()
	apiAuthorizer.Grant("user:gc-admin", security.CapabilityClusterAdmin, security.ScopeCluster)
	apiServer.SetAPIAuthorizer(apiAuthorizer)
	request := httptest.NewRequest(http.MethodPost, "/api/gc", nil)
	request = request.WithContext(security.WithPrincipal(security.WithPrincipalStruct(request.Context(),
		security.Principal{Kind: security.PrincipalKindUser, Name: "gc-admin"}), "user:gc-admin"))
	recorder := httptest.NewRecorder()
	apiServer.Handler().ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("POST /api/gc: HTTP %d %s", recorder.Code, recorder.Body.String())
	}
}

// TestInstanceDeletersRemoveTheSameKeys: spec service-ownership, "Every
// instance deleter removes the same keys" (design D12). Instance GC, /api/gc
// and the tenant collector each remove exactly a1's keys and none of a10's;
// the instance too large for one transaction is left whole (instance GC
// proposes it as one change group, which the runner never splits).
func TestInstanceDeletersRemoveTheSameKeys(t *testing.T) {
	t.Run("instance GC", func(t *testing.T) {
		memoryStore, keysByInstance := seedDeleterStore(t)
		scannedFacts, _ := memoryStore.Scan(context.Background(), "")
		instanceGC := controllers.NewInstanceGCController()
		instanceGC.NowFunc = func() time.Time { return time.Now().Add(instanceGC.RetentionPeriod) }
		changes, reconcileError := instanceGC.Reconcile(context.Background(), scannedFacts)
		if reconcileError != nil {
			t.Fatal(reconcileError)
		}
		keysByGroup := make(map[string][]string)
		for _, change := range changes {
			if change.Type == store.OpDelete {
				keysByGroup[change.Group] = append(keysByGroup[change.Group], change.Key)
			}
		}
		var a1Keys []string
		for _, groupKeys := range keysByGroup {
			sort.Strings(groupKeys)
			if slices.Contains(groupKeys, types.KeyObservedInstanceState(deleterInstanceID)) {
				a1Keys = groupKeys
			}
			if slices.Contains(groupKeys, types.KeyObservedInstanceState(oversizedInstanceID)) && len(groupKeys) != len(keysByInstance[oversizedInstanceID]) {
				t.Errorf("instance GC split %s: one group holds %d of its %d keys", oversizedInstanceID, len(groupKeys), len(keysByInstance[oversizedInstanceID]))
			}
		}
		if !slices.Equal(a1Keys, keysByInstance[deleterInstanceID]) {
			t.Errorf("instance GC selects %v for %s, want %v", a1Keys, deleterInstanceID, keysByInstance[deleterInstanceID])
		}
	})
	deleterRuns := map[string]func(t *testing.T, memoryStore *store.MemoryStore){
		"manual GC": runManualGC,
		"tenant collector": func(t *testing.T, memoryStore *store.MemoryStore) {
			if _, deleteError := tenant.NewGarbageCollector(memoryStore, tenant.NewTenantRegistry(memoryStore)).DeleteTenantResources(context.Background(), "payments"); deleteError != nil {
				t.Fatal(deleteError)
			}
		},
	}
	for deleterName, runDeleter := range deleterRuns {
		t.Run(deleterName, func(t *testing.T) {
			memoryStore, keysByInstance := seedDeleterStore(t)
			runDeleter(t, memoryStore)
			if remaining := presentInstanceKeys(memoryStore, keysByInstance[deleterInstanceID]); len(remaining) != 0 {
				t.Errorf("%s left %s keys %v", deleterName, deleterInstanceID, remaining)
			}
			if remaining := presentInstanceKeys(memoryStore, keysByInstance[neighbourInstanceID]); len(remaining) != len(keysByInstance[neighbourInstanceID]) {
				t.Errorf("%s removed neighbour %s keys: %d of %d remain", deleterName, neighbourInstanceID, len(remaining), len(keysByInstance[neighbourInstanceID]))
			}
			if remaining := presentInstanceKeys(memoryStore, keysByInstance[oversizedInstanceID]); len(remaining) != len(keysByInstance[oversizedInstanceID]) {
				t.Errorf("%s split %s: %d of %d keys remain, want all", deleterName, oversizedInstanceID, len(remaining), len(keysByInstance[oversizedInstanceID]))
			}
		})
	}
}
