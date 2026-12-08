// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// gcAdmin is the cluster.admin user who runs cca gc instances.
const gcAdmin = "gc-admin"

// manualGCFixture is a production-wired server whose fact store writes go
// through a scriptedStore, so a test can fail a delete or change a key
// right after the GC scans.
type manualGCFixture struct {
	*teamVisibilityServer                // teamVisibilityServer holds the server and readers
	factFaults            *scriptedStore // factFaults sits between the audited store and the memory store
}

// newManualGCFixture seeds instances (state stopped unless listed in
// runningInstances) of the given services and wires the server.
func newManualGCFixture(t *testing.T, instanceServices map[string]string, runningInstances ...string) *manualGCFixture {
	t.Helper()
	rawStore := store.NewMemoryStore()
	t.Cleanup(func() { rawStore.Close() })
	seedFacts := map[string]string{types.KeyDesiredService("checkout"): "", types.KeyDesiredServiceOwner("checkout"): "payments"}
	for instanceID, serviceName := range instanceServices {
		for _, instanceKey := range instanceFamilyKeys(instanceID) {
			seedFacts[instanceKey] = "1"
		}
		seedFacts[types.KeyObservedInstance(instanceID)] = ""
		seedFacts[types.KeyObservedInstanceService(instanceID)] = serviceName
		seedFacts[types.KeyObservedInstanceState(instanceID)] = string(types.InstanceStopped)
		if slices.Contains(runningInstances, instanceID) {
			seedFacts[types.KeyObservedInstanceState(instanceID)] = string(types.InstanceRunning)
		}
		seedFacts[types.KeyPlacementInstance(instanceID)] = fixtureNodeID
	}
	putFacts(t, rawStore, seedFacts)
	factFaults := newScriptedStore(rawStore)
	fixture := &manualGCFixture{teamVisibilityServer: wireTeamVisibilityServer(rawStore, factFaults), factFaults: factFaults}
	fixture.apiAuthorizer.Grant("user:"+gcAdmin, security.CapabilityClusterAdmin, security.ScopeCluster)
	return fixture
}

// runManualGC posts /api/gc as the admin and returns the deleted instance IDs.
func (fixture *manualGCFixture) runManualGC(t *testing.T) []string {
	t.Helper()
	response := serveAsUser(fixture.apiServer, gcAdmin, http.MethodPost, "/api/gc", "")
	if response.Code != http.StatusOK {
		t.Fatalf("POST /api/gc: HTTP %d %s", response.Code, response.Body.String())
	}
	var gcResponse gcResponseBody
	if decodeError := json.Unmarshal(response.Body.Bytes(), &gcResponse); decodeError != nil {
		t.Fatal(decodeError)
	}
	if gcResponse.Deleted != len(gcResponse.InstanceIDs) {
		t.Errorf("gc response counts %d deleted but lists %v", gcResponse.Deleted, gcResponse.InstanceIDs)
	}
	return gcResponse.InstanceIDs
}

// presentKeys returns, of keys, those still in the store.
func (fixture *manualGCFixture) presentKeys(keys []string) []string {
	var present []string
	for _, key := range keys {
		if _, getError := fixture.rawStore.Get(context.Background(), key); getError == nil {
			present = append(present, key)
		}
	}
	return present
}

// TestManualGCRemovesEachInstanceInOneTransaction: spec service-ownership,
// "Manual GC never leaves a job's mapping without its marker". The stopped
// job instance checkout-j1's mapping delete fails: every one of its keys
// stays, it is not reported as deleted, and the payments reader still gets
// none of its facts. The stopped instance web-s1 beside it is removed whole.
func TestManualGCRemovesEachInstanceInOneTransaction(t *testing.T) {
	const removableInstanceID = "web-s1"
	fixture := newManualGCFixture(t, map[string]string{jobInstanceID: "checkout", removableInstanceID: "web"})
	putFacts(t, fixture.rawStore, map[string]string{types.KeyDerivedJobInstanceOwner(jobInstanceID): "checkout"})
	jobKeys := append(instanceFamilyKeys(jobInstanceID), types.KeyDerivedJobInstanceOwner(jobInstanceID))
	fixture.factFaults.failKey(types.KeyObservedInstanceService(jobInstanceID), true)

	deletedInstanceIDs := fixture.runManualGC(t)
	if slices.Contains(deletedInstanceIDs, jobInstanceID) {
		t.Errorf("gc reported %s deleted although its deletion failed: %v", jobInstanceID, deletedInstanceIDs)
	}
	if present := fixture.presentKeys(jobKeys); len(present) != len(jobKeys) {
		t.Errorf("after a failed deletion %d of %d keys of %s remain (%v), want every one", len(present), len(jobKeys), jobInstanceID, present)
	}
	if !slices.Contains(deletedInstanceIDs, removableInstanceID) {
		t.Errorf("gc did not report %s deleted: %v", removableInstanceID, deletedInstanceIDs)
	}
	// Telemetry is not an instance GC key (instance GC's group leaves it too).
	removableKeys := slices.DeleteFunc(instanceFamilyKeys(removableInstanceID), func(instanceKey string) bool {
		return instanceKey == types.KeyObservedInstanceCPU(removableInstanceID)
	})
	if present := fixture.presentKeys(removableKeys); len(present) != 0 {
		t.Errorf("after gc %s keys remain: %v", removableInstanceID, present)
	}
	for _, jobKey := range jobKeys {
		if code := readStateKeyCode(fixture.apiServer, paymentsReader, jobKey); code == http.StatusOK {
			t.Errorf("payments reader got the job instance's %s after gc", jobKey)
		}
	}
}

// TestManualGCSkipsInstanceChangedSinceScan: spec service-ownership, "A
// stale manual GC scan deletes nothing that changed". Right after gc scans,
// the stopped instance's state moves on, or its mapping is re-written: the
// instance is left whole and not reported as deleted.
func TestManualGCSkipsInstanceChangedSinceScan(t *testing.T) {
	const staleInstanceID = "checkout-s2"
	changes := map[string]func(rawStore store.StateStore){
		"state moves on": func(rawStore store.StateStore) {
			_, _ = rawStore.Put(context.Background(), types.KeyObservedInstanceState(staleInstanceID), []byte(types.InstanceStarting))
		},
		"mapping re-written": func(rawStore store.StateStore) {
			_ = rawStore.Delete(context.Background(), types.KeyObservedInstanceService(staleInstanceID))
			_, _ = rawStore.Put(context.Background(), types.KeyObservedInstanceService(staleInstanceID), []byte("checkout"))
		},
	}
	for subtestName, changeAfterScan := range changes {
		t.Run(subtestName, func(t *testing.T) {
			fixture := newManualGCFixture(t, map[string]string{staleInstanceID: "checkout"})
			// The placement scan is gc's last read before it deletes.
			fixture.factFaults.runAfterScan(types.ScanPlacements, func() { changeAfterScan(fixture.rawStore) })
			deletedInstanceIDs := fixture.runManualGC(t)
			if slices.Contains(deletedInstanceIDs, staleInstanceID) {
				t.Errorf("gc reported %s deleted although it changed after the scan: %v", staleInstanceID, deletedInstanceIDs)
			}
			if present := fixture.presentKeys(instanceFamilyKeys(staleInstanceID)); len(present) != len(instanceFamilyKeys(staleInstanceID)) {
				t.Errorf("after gc %d of %d keys of %s remain: %v", len(present), len(instanceFamilyKeys(staleInstanceID)), staleInstanceID, present)
			}
		})
	}
}

// TestManualGCCollectsOnlyTheExactInstancesKeys: spec service-ownership,
// "Manual GC collects only the exact instance's keys". gc removes the
// stopped instance a1 and leaves every key of the running a10 (a guard: the
// boundary already holds on the base commit).
func TestManualGCCollectsOnlyTheExactInstancesKeys(t *testing.T) {
	fixture := newManualGCFixture(t, map[string]string{"a1": "orders", "a10": "orders"}, "a10")
	putFacts(t, fixture.rawStore, map[string]string{types.KeyEffectiveServiceInstances("orders"): "1"})
	if deletedInstanceIDs := fixture.runManualGC(t); !slices.Equal(deletedInstanceIDs, []string{"a1"}) {
		t.Errorf("gc deleted %v, want exactly [a1]", deletedInstanceIDs)
	}
	if present := fixture.presentKeys(instanceFamilyKeys("a10")); len(present) != len(instanceFamilyKeys("a10")) {
		t.Errorf("after gc of a1 only %d of %d keys of a10 remain: %v", len(present), len(instanceFamilyKeys("a10")), present)
	}
}
