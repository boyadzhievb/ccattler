// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// instanceDeletionOperations deletes every seeded key of instanceID in one
// transaction, the mapping first, as instance GC's group does.
func instanceDeletionOperations(instanceID string) []store.Op {
	deletions := []store.Op{{Type: store.OpDelete, Key: types.KeyObservedInstanceService(instanceID)}}
	for _, instanceKey := range instanceFamilyKeys(instanceID) {
		if instanceKey != types.KeyObservedInstanceService(instanceID) {
			deletions = append(deletions, store.Op{Type: store.OpDelete, Key: instanceKey})
		}
	}
	return deletions
}

// TestTeamWatchStartupHasNoGap: spec service-ownership, "Changes between
// snapshot and subscription are delivered". Between the payments stream's
// snapshot and its subscription, checkout-a1's mapping is deleted, then the
// instance, and checkout-b2 and web-c9 are placed. The stream delivers
// checkout-a1's placement delete and checkout-b2's put, and nothing of web.
func TestTeamWatchStartupHasNoGap(t *testing.T) {
	fixture := newTeamVisibilityServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), ownershipWatchTimeout)
	defer cancel()
	const placedInstanceID, otherTenantInstanceID = "checkout-b2", "web-c9"
	var changeOnce sync.Once
	commitStartupChanges := func() {
		changeOnce.Do(func() {
			_ = fixture.rawStore.Delete(ctx, types.KeyObservedInstanceService(checkoutInstanceID))
			_, _ = fixture.rawStore.Transaction(ctx, nil, instanceDeletionOperations(checkoutInstanceID), nil)
			for instanceID, serviceName := range map[string]string{placedInstanceID: "checkout", otherTenantInstanceID: "web"} {
				_, _ = fixture.rawStore.Transaction(ctx, nil, []store.Op{
					{Type: store.OpPut, Key: types.KeyObservedInstanceService(instanceID), Value: []byte(serviceName)},
					{Type: store.OpPut, Key: types.KeyPlacementInstance(instanceID), Value: []byte(fixtureNodeID)},
				}, nil)
			}
		})
	}
	// The last snapshot read is the mapping scan; the subscription follows it.
	fixture.lookupStore.runAfterScan(types.ScanObservedInstances, commitStartupChanges)
	code, events := openWatchStream(t, ctx, fixture.apiServer, paymentsReader, types.ScanPlacements)
	if code != http.StatusOK {
		t.Fatalf("payments watch: HTTP %d", code)
	}
	hookRanInSnapshot := fixture.lookupStore.scannedPrefixCount(types.ScanObservedInstances) > 0
	commitStartupChanges() // a stream without that snapshot gets the changes after it opened
	stopKey := types.KeyPlacementInstance(placedInstanceID)
	_, _ = fixture.rawStore.Put(ctx, stopKey, []byte("stop"))
	collected, reachedStop := collectUntil(ctx, events, isStopEvent(stopKey, "stop"))
	deliveredKeys := eventKeys(collected)
	for _, wantEvent := range []string{"delete " + types.KeyPlacementInstance(checkoutInstanceID), "put " + stopKey} {
		if !slices.Contains(deliveredKeys, wantEvent) {
			t.Errorf("payments stream missed %q: %v", wantEvent, deliveredKeys)
		}
	}
	for _, event := range collected {
		if event.Key == types.KeyPlacementInstance(otherTenantInstanceID) {
			t.Errorf("payments stream delivered web-c9's %s", event.Type)
		}
	}
	if !reachedStop {
		t.Errorf("payments stream ended before checkout-b2's stop event: %v", deliveredKeys)
	}
	if !hookRanInSnapshot {
		t.Errorf("the stream read no mapping snapshot before it subscribed: the startup changes landed after the subscription")
	}
}

// scannedPrefixCount returns how often prefix was scanned.
func (scripted *scriptedStore) scannedPrefixCount(prefix string) int {
	scripted.mutex.Lock()
	defer scripted.mutex.Unlock()
	return scripted.scannedPrefixes[prefix]
}

// TestTeamWatchFollowsOwnedInstanceUntilDeleted: spec service-ownership, "A
// team watch follows its instance until it is deleted". A payments watch is
// opened before checkout-n1 exists; checkout-n1 is placed, then removed with
// all its facts, its mapping first, in one transaction. The stream delivers
// the put and the delete, and no web-b2 event.
func TestTeamWatchFollowsOwnedInstanceUntilDeleted(t *testing.T) {
	for _, watchPrefix := range []string{types.ScanPlacements, types.ScanObservedInstances} {
		t.Run(watchPrefix, func(t *testing.T) {
			fixture := newTeamVisibilityServer(t)
			ctx, cancel := context.WithTimeout(context.Background(), ownershipWatchTimeout)
			defer cancel()
			code, events := openWatchStream(t, ctx, fixture.apiServer, paymentsReader, watchPrefix)
			if code != http.StatusOK {
				t.Fatalf("payments watch: HTTP %d", code)
			}
			const newInstanceID = "checkout-n1"
			creation := []store.Op{{Type: store.OpPut, Key: types.KeyObservedInstanceService(newInstanceID), Value: []byte("checkout")}}
			for _, instanceKey := range instanceFamilyKeys(newInstanceID) {
				if instanceKey != types.KeyObservedInstanceService(newInstanceID) {
					creation = append(creation, store.Op{Type: store.OpPut, Key: instanceKey, Value: []byte("placed")})
				}
			}
			_, _ = fixture.rawStore.Transaction(ctx, nil, creation, nil)
			watchedKey := keysUnder(watchPrefix, instanceFamilyKeys(newInstanceID))[0]
			if _, reached := collectUntil(ctx, events, isStopEvent(watchedKey, "placed")); !reached {
				t.Fatalf("payments stream did not deliver %s's put", newInstanceID)
			}
			for _, webKey := range keysUnder(watchPrefix, instanceFamilyKeys(webInstanceID)) {
				changedValue := "changed"
				if webKey == types.KeyObservedInstanceService(webInstanceID) {
					changedValue = "web" // re-written, not moved: a moved instance ends the stream (D9)
				}
				_, _ = fixture.rawStore.Put(ctx, webKey, []byte(changedValue))
			}
			_, _ = fixture.rawStore.Transaction(ctx, nil, instanceDeletionOperations(newInstanceID), nil)
			stopKey := types.KeyObservedInstanceState(checkoutInstanceID)
			if watchPrefix == types.ScanPlacements {
				stopKey = types.KeyPlacementInstance(checkoutInstanceID)
			}
			_, _ = fixture.rawStore.Put(ctx, stopKey, []byte("stop"))
			collected, reachedStop := collectUntil(ctx, events, isStopEvent(stopKey, "stop"))
			deliveredKeys := eventKeys(collected)
			for _, deletedKey := range keysUnder(watchPrefix, instanceFamilyKeys(newInstanceID)) {
				if !slices.Contains(deliveredKeys, "delete "+deletedKey) {
					t.Errorf("payments stream missed the delete of %s: %v", deletedKey, deliveredKeys)
				}
			}
			for _, event := range collected {
				if slices.Contains(instanceFamilyKeys(webInstanceID), event.Key) {
					t.Errorf("payments stream delivered web-b2's %s %s", event.Type, event.Key)
				}
			}
			if !reachedStop {
				t.Errorf("payments stream ended before the stop event: %v", deliveredKeys)
			}
		})
	}
}

// TestTeamWatchEndsOnVisibilityLookupError: spec service-ownership, "A lookup
// error ends a team watch". A payments watch on observed/instance/ sees
// checkout-e5 created while its owner, mapping or job marker read fails: the
// stream ends without delivering it. A watch opened once the store answers
// delivers checkout-e5's later facts.
func TestTeamWatchEndsOnVisibilityLookupError(t *testing.T) {
	const failingInstanceID = "checkout-e5"
	for subtestName, failingKey := range map[string]string{
		"owner read fails":      types.KeyDesiredServiceOwner("checkout"),
		"mapping read fails":    types.KeyObservedInstanceService(failingInstanceID),
		"job marker read fails": types.KeyDerivedJobInstanceOwner(failingInstanceID),
	} {
		t.Run(subtestName, func(t *testing.T) {
			fixture := newTeamVisibilityServer(t)
			ctx, cancel := context.WithTimeout(context.Background(), ownershipWatchTimeout)
			defer cancel()
			code, events := openWatchStream(t, ctx, fixture.apiServer, paymentsReader, types.ScanObservedInstances)
			if code != http.StatusOK {
				t.Fatalf("payments watch: HTTP %d", code)
			}
			fixture.lookupStore.failKey(failingKey, true)
			_, _ = fixture.rawStore.Transaction(ctx, nil, []store.Op{
				{Type: store.OpPut, Key: types.KeyObservedInstanceService(failingInstanceID), Value: []byte("checkout")},
				{Type: store.OpPut, Key: types.KeyObservedInstanceState(failingInstanceID), Value: []byte("running")},
			}, nil)
			collected, _ := collectUntil(ctx, events, func(sseWatchEvent) bool { return false })
			for _, event := range collected {
				if slices.Contains([]string{types.KeyObservedInstanceService(failingInstanceID), types.KeyObservedInstanceState(failingInstanceID)}, event.Key) {
					t.Errorf("payments stream delivered %s %s although its lookup failed", event.Type, event.Key)
				}
			}
			if ctx.Err() != nil {
				t.Fatalf("payments stream did not end after the lookup failed: %v", eventKeys(collected))
			}

			fixture.lookupStore.failKey(failingKey, false)
			retryContext, cancelRetry := context.WithTimeout(context.Background(), ownershipWatchTimeout)
			defer cancelRetry()
			_, retryEvents := openWatchStream(t, retryContext, fixture.apiServer, paymentsReader, types.ScanObservedInstances)
			laterKey := types.KeyObservedInstanceState(failingInstanceID)
			_, _ = fixture.rawStore.Put(retryContext, laterKey, []byte("later"))
			if retried, reached := collectUntil(retryContext, retryEvents, isStopEvent(laterKey, "later")); !reached {
				t.Errorf("a payments watch opened after the store answered missed %s: %v", laterKey, eventKeys(retried))
			}
		})
	}
}

// TestForcedTeamWatchEndSendsCloseFrame: spec service-ownership, "The server
// reports why a team watch ended". A payments watch on observed/instance/
// that misses an event, and one whose visibility lookup fails, each end with
// an "event: closed" frame saying events may have been missed.
func TestForcedTeamWatchEndSendsCloseFrame(t *testing.T) {
	forcedEnds := map[string]func(fixture *teamVisibilityServer){
		"missed event": func(fixture *teamVisibilityServer) {
			_, _ = fixture.rawStore.Put(context.Background(), types.KeyObservedInstanceState(checkoutInstanceID), []byte("seen"))
			fixture.lookupStore.injectMissedEvent()
		},
		"lookup failed": func(fixture *teamVisibilityServer) {
			fixture.lookupStore.failKey(types.KeyObservedInstanceService("checkout-f1"), true)
			_, _ = fixture.rawStore.Put(context.Background(), types.KeyObservedInstanceService("checkout-f1"), []byte("checkout"))
		},
	}
	for subtestName, forceEnd := range forcedEnds {
		t.Run(subtestName, func(t *testing.T) {
			fixture := newTeamVisibilityServer(t)
			ctx, cancel := context.WithTimeout(context.Background(), ownershipWatchTimeout)
			defer cancel()
			code, events := openWatchStream(t, ctx, fixture.apiServer, paymentsReader, types.ScanObservedInstances)
			if code != http.StatusOK {
				t.Fatalf("payments watch: HTTP %d", code)
			}
			forceEnd(fixture)
			collected, _ := collectUntil(ctx, events, func(sseWatchEvent) bool { return false })
			if ctx.Err() != nil {
				t.Fatalf("the payments stream did not end: %v", eventKeys(collected))
			}
			if len(collected) == 0 || collected[len(collected)-1].Type != "closed" || closeReasonOf(collected) != forcedTeamStreamEndReason {
				t.Errorf("the stream ended with %+v, want a last \"event: closed\" frame with reason %q", collected, forcedTeamStreamEndReason)
			}
		})
	}
}
