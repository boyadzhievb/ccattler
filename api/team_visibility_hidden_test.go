// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"net/http"
	"slices"
	"sort"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// TestUnattributedFamiliesAreHiddenFromTeamReaders: spec service-ownership,
// "Infrastructure and other activity are hidden". Every family that belongs
// to no service (nodes with images, events, routes, volumes, jobs, tenants,
// cloud including an owned service's load balancer, scheduler, subnets, DNS)
// returns nothing to the payments reader from a scan, 404 for a single key
// and no event on a watch; the cluster reader gets them all.
func TestUnattributedFamiliesAreHiddenFromTeamReaders(t *testing.T) {
	fixture := newTeamVisibilityServer(t)
	hiddenPrefixes := make([]string, 0, len(unattributedFamilyKeys))
	for hiddenPrefix := range unattributedFamilyKeys {
		hiddenPrefixes = append(hiddenPrefixes, hiddenPrefix)
	}
	sort.Strings(hiddenPrefixes)
	for _, hiddenPrefix := range hiddenPrefixes {
		hiddenKey := unattributedFamilyKeys[hiddenPrefix]
		if code, gotKeys := readStateKeys(t, fixture.apiServer, paymentsReader, hiddenPrefix); len(gotKeys) != 0 {
			t.Errorf("payments scan of %s: HTTP %d keys %v, want none", hiddenPrefix, code, gotKeys)
		}
		if code := readStateKeyCode(fixture.apiServer, paymentsReader, hiddenKey); code != http.StatusNotFound {
			t.Errorf("payments read of %s: HTTP %d, want 404", hiddenKey, code)
		}
		if _, gotKeys := readStateKeys(t, fixture.apiServer, clusterReader, hiddenPrefix); !slices.Contains(gotKeys, hiddenKey) {
			t.Errorf("cluster scan of %s is missing %s: %v", hiddenPrefix, hiddenKey, gotKeys)
		}
		if code := readStateKeyCode(fixture.apiServer, clusterReader, hiddenKey); code != http.StatusOK {
			t.Errorf("cluster read of %s: HTTP %d, want 200", hiddenKey, code)
		}
		assertTeamWatchDeliversNothing(t, fixture, hiddenPrefix, hiddenKey)
		assertClusterWatchDelivers(t, fixture, hiddenPrefix, hiddenKey)
	}
	if code, gotKeys := readStateKeys(t, fixture.apiServer, paymentsReader, types.ScanObservedNodes); len(gotKeys) != 0 {
		t.Errorf("payments scan of the node images: HTTP %d keys %v, want none", code, gotKeys)
	}
}

// assertTeamWatchDeliversNothing watches hiddenPrefix as the payments
// reader, rewrites hiddenKey, then ends the stream with a missed-event
// signal: the stream must deliver no fact event before it ends.
func assertTeamWatchDeliversNothing(t *testing.T, fixture *teamVisibilityServer, hiddenPrefix string, hiddenKey string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), ownershipWatchTimeout)
	defer cancel()
	code, events := openWatchStream(t, ctx, fixture.apiServer, paymentsReader, hiddenPrefix)
	if code != http.StatusOK {
		t.Fatalf("payments watch of %s: HTTP %d", hiddenPrefix, code)
	}
	_, _ = fixture.rawStore.Put(ctx, hiddenKey, []byte("changed"))
	fixture.lookupStore.injectMissedEvent()
	collected, _ := collectUntil(ctx, events, func(event sseWatchEvent) bool { return event.Type != "closed" })
	if deliveredKeys := eventKeys(collected); len(deliveredKeys) != 0 {
		t.Errorf("payments watch of %s delivered %v", hiddenPrefix, deliveredKeys)
	}
}

// assertClusterWatchDelivers watches hiddenPrefix as the cluster reader and
// checks that a rewrite of hiddenKey arrives.
func assertClusterWatchDelivers(t *testing.T, fixture *teamVisibilityServer, hiddenPrefix string, hiddenKey string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), ownershipWatchTimeout)
	defer cancel()
	if code, events := openWatchStream(t, ctx, fixture.apiServer, clusterReader, hiddenPrefix); code == http.StatusOK {
		_, _ = fixture.rawStore.Put(ctx, hiddenKey, []byte("cluster-sees"))
		if _, reached := collectUntil(ctx, events, isStopEvent(hiddenKey, "cluster-sees")); !reached {
			t.Errorf("cluster watch of %s did not deliver %s", hiddenPrefix, hiddenKey)
		}
	}
}

// TestInstanceWithoutReadableServiceIsHidden: spec service-ownership, "An
// instance without a readable service mapping is hidden". orphan-o1 has no
// mapping; checkout-e1's mapping read and checkout-e2's job marker read fail
// with a store error. The payments reader gets none of their facts from
// single keys, scans or watches; the cluster reader gets them.
func TestInstanceWithoutReadableServiceIsHidden(t *testing.T) {
	t.Run("missing mapping", func(t *testing.T) {
		fixture := newTeamVisibilityServer(t)
		orphanPlacement := types.KeyPlacementInstance(orphanInstanceID)
		assertInstanceHiddenFromPayments(t, fixture, orphanInstanceID, orphanPlacement)
		assertNewInstanceEventHidden(t, fixture, func() { _, _ = fixture.rawStore.Put(context.Background(), orphanPlacement, []byte("node-2")) }, orphanPlacement)
	})
	for subtestName, failingKey := range map[string]func(string) string{
		"mapping read fails":    types.KeyObservedInstanceService,
		"job marker read fails": types.KeyDerivedJobInstanceOwner,
	} {
		t.Run(subtestName, func(t *testing.T) {
			fixture := newTeamVisibilityServer(t)
			const unreadableInstanceID = "checkout-e1"
			putFacts(t, fixture.rawStore, map[string]string{types.KeyObservedInstance(unreadableInstanceID): "",
				types.KeyObservedInstanceService(unreadableInstanceID): "checkout", types.KeyPlacementInstance(unreadableInstanceID): fixtureNodeID})
			fixture.lookupStore.failKey(failingKey(unreadableInstanceID), true)
			unreadablePlacement := types.KeyPlacementInstance(unreadableInstanceID)
			if code := readStateKeyCode(fixture.apiServer, paymentsReader, unreadablePlacement); code != http.StatusNotFound {
				t.Errorf("payments read of %s: HTTP %d, want 404", unreadablePlacement, code)
			}
			if code := readStateKeyCode(fixture.apiServer, clusterReader, unreadablePlacement); code != http.StatusOK {
				t.Errorf("cluster read of %s: HTTP %d, want 200", unreadablePlacement, code)
			}
			// In a scan the mapping and marker are read by the scans: a
			// failed one fails the whole scan.
			for _, failingScan := range []string{types.ScanObservedInstances, types.ScanDerivedInstances} {
				fixture.lookupStore.failPrefix(failingScan, true)
				if code, gotKeys := readStateKeys(t, fixture.apiServer, paymentsReader, types.ScanPlacements); code == http.StatusOK || slices.Contains(gotKeys, unreadablePlacement) {
					t.Errorf("payments scan with %s failing: HTTP %d keys %v, want an error and none of %s", failingScan, code, gotKeys, unreadableInstanceID)
				}
				fixture.lookupStore.failPrefix(failingScan, false)
			}
			const laterInstanceID = "checkout-e2"
			fixture.lookupStore.failKey(failingKey(laterInstanceID), true)
			assertNewInstanceEventHidden(t, fixture, func() {
				_, _ = fixture.rawStore.Transaction(context.Background(), nil, []store.Op{
					{Type: store.OpPut, Key: types.KeyObservedInstanceService(laterInstanceID), Value: []byte("checkout")},
					{Type: store.OpPut, Key: types.KeyPlacementInstance(laterInstanceID), Value: []byte(fixtureNodeID)},
				}, nil)
			}, types.KeyPlacementInstance(laterInstanceID))
		})
	}
}

// assertInstanceHiddenFromPayments checks that the payments reader gets no
// fact of instanceID from a single key or a scan, and the cluster reader does.
func assertInstanceHiddenFromPayments(t *testing.T, fixture *teamVisibilityServer, instanceID string, instanceKey string) {
	t.Helper()
	if code := readStateKeyCode(fixture.apiServer, paymentsReader, instanceKey); code != http.StatusNotFound {
		t.Errorf("payments read of %s: HTTP %d, want 404", instanceKey, code)
	}
	for _, familyPrefix := range instanceFamilyPrefixes {
		_, gotKeys := readStateKeys(t, fixture.apiServer, paymentsReader, familyPrefix)
		for _, gotKey := range gotKeys {
			if slices.Contains(instanceFamilyKeys(instanceID), gotKey) {
				t.Errorf("payments scan of %s returned %s of %s", familyPrefix, gotKey, instanceID)
			}
		}
	}
	if code := readStateKeyCode(fixture.apiServer, clusterReader, instanceKey); code != http.StatusOK {
		t.Errorf("cluster read of %s: HTTP %d, want 200", instanceKey, code)
	}
	if _, clusterKeys := readStateKeys(t, fixture.apiServer, clusterReader, types.ScanPlacements); !slices.Contains(clusterKeys, instanceKey) {
		t.Errorf("cluster scan of %s is missing %s", types.ScanPlacements, instanceKey)
	}
}

// assertNewInstanceEventHidden watches placement/instance/ as the payments
// reader, runs change, then writes checkout-a1's stop event: hiddenKey must
// not be delivered (the stream either ends there or goes on to the stop).
func assertNewInstanceEventHidden(t *testing.T, fixture *teamVisibilityServer, change func(), hiddenKey string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), ownershipWatchTimeout)
	defer cancel()
	code, events := openWatchStream(t, ctx, fixture.apiServer, paymentsReader, types.ScanPlacements)
	if code != http.StatusOK {
		t.Fatalf("payments watch: HTTP %d", code)
	}
	change()
	stopKey := types.KeyPlacementInstance(checkoutInstanceID)
	_, _ = fixture.rawStore.Put(ctx, stopKey, []byte("stop"))
	collected, _ := collectUntil(ctx, events, func(event sseWatchEvent) bool {
		return event.Type == "closed" || isStopEvent(stopKey, "stop")(event) || event.Key == hiddenKey
	})
	for _, event := range collected {
		if event.Key == hiddenKey {
			t.Errorf("payments watch delivered %s %s", event.Type, hiddenKey)
		}
	}
}

// TestWatchInstanceFactsFollowOwnerChange: spec service-ownership, "Instance
// facts follow an owner change during a watch". A payments watch on
// observed/instance/ gets checkout-a1's state while payments owns checkout,
// and none written after the owner changes to frontend.
func TestWatchInstanceFactsFollowOwnerChange(t *testing.T) {
	fixture := newTeamVisibilityServer(t)
	const ordersInstanceID = "orders-c3"
	putFacts(t, fixture.rawStore, map[string]string{types.KeyDesiredService("orders"): "", types.KeyDesiredServiceOwner("orders"): "payments",
		types.KeyObservedInstance(ordersInstanceID): "", types.KeyObservedInstanceService(ordersInstanceID): "orders"})
	ctx, cancel := context.WithTimeout(context.Background(), ownershipWatchTimeout)
	defer cancel()
	code, events := openWatchStream(t, ctx, fixture.apiServer, paymentsReader, types.ScanObservedInstances)
	if code != http.StatusOK {
		t.Fatalf("payments watch: HTTP %d", code)
	}
	stateKey := types.KeyObservedInstanceState(checkoutInstanceID)
	_, _ = fixture.rawStore.Put(ctx, stateKey, []byte("before"))
	if _, reached := collectUntil(ctx, events, isStopEvent(stateKey, "before")); !reached {
		t.Fatalf("payments watch missed checkout-a1's state while payments owned checkout")
	}
	_, _ = fixture.rawStore.Put(ctx, types.KeyDesiredServiceOwner("checkout"), []byte("frontend"))
	_, _ = fixture.rawStore.Put(ctx, stateKey, []byte("after"))
	stopKey := types.KeyObservedInstanceState(ordersInstanceID)
	_, _ = fixture.rawStore.Put(ctx, stopKey, []byte("stop"))
	collected, reachedStop := collectUntil(ctx, events, isStopEvent(stopKey, "stop"))
	for _, event := range collected {
		if event.Key == stateKey {
			t.Errorf("payments watch got checkout-a1's %s = %s written after checkout moved to frontend", event.Type, event.Value)
		}
	}
	if !reachedStop {
		t.Errorf("payments watch ended before orders' stop event: %v", eventKeys(collected))
	}
}

// TestInstanceAttributionLookupsWriteNoAuditEntries: spec service-ownership,
// "Instance lookups write no audit entries". Wired as in production, the
// payments reader's scan of placement/instance/, single-key read and watch
// add only their own request entries; the mapping, marker and owner lookups
// add none.
func TestInstanceAttributionLookupsWriteNoAuditEntries(t *testing.T) {
	fixture := newTeamVisibilityServer(t)
	checkoutPlacement, webPlacement := types.KeyPlacementInstance(checkoutInstanceID), types.KeyPlacementInstance(webInstanceID)
	entriesBefore := len(fixture.auditLog.Entries())
	if _, gotKeys := readStateKeys(t, fixture.apiServer, paymentsReader, types.ScanPlacements); !slices.Contains(gotKeys, checkoutPlacement) || slices.Contains(gotKeys, webPlacement) {
		t.Errorf("payments scan of placement/instance/: keys %v, want checkout-a1's and not web-b2's", gotKeys)
	}
	if newEntries := auditEntriesSince(fixture.auditLog, entriesBefore); !slices.Equal(newEntries, []string{"scan " + types.ScanPlacements}) {
		t.Errorf("payments scan: entries written %v, want only its own scan", newEntries)
	}
	entriesBefore = len(fixture.auditLog.Entries())
	if code := readStateKeyCode(fixture.apiServer, paymentsReader, checkoutPlacement); code != http.StatusOK {
		t.Errorf("payments read of %s: HTTP %d, want 200", checkoutPlacement, code)
	}
	if newEntries := auditEntriesSince(fixture.auditLog, entriesBefore); !slices.Equal(newEntries, []string{"get " + checkoutPlacement}) {
		t.Errorf("payments key read: entries written %v, want only its own get", newEntries)
	}

	ctx, cancel := context.WithTimeout(context.Background(), ownershipWatchTimeout)
	defer cancel()
	entriesBefore = len(fixture.auditLog.Entries())
	code, events := openWatchStream(t, ctx, fixture.apiServer, paymentsReader, types.ScanPlacements)
	if code != http.StatusOK {
		t.Fatalf("payments watch: HTTP %d", code)
	}
	const laterInstanceID = "checkout-a7"
	_, _ = fixture.rawStore.Transaction(ctx, nil, []store.Op{
		{Type: store.OpPut, Key: types.KeyObservedInstanceService(laterInstanceID), Value: []byte("checkout")},
		{Type: store.OpPut, Key: types.KeyPlacementInstance(laterInstanceID), Value: []byte("stop")},
	}, nil)
	if _, reached := collectUntil(ctx, events, isStopEvent(types.KeyPlacementInstance(laterInstanceID), "stop")); !reached {
		t.Errorf("payments watch did not deliver %s's placement", laterInstanceID)
	}
	if newEntries := auditEntriesSince(fixture.auditLog, entriesBefore); len(newEntries) != 0 {
		t.Errorf("payments watch: entries written %v, want none", newEntries)
	}
}
