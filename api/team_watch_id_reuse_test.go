// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// reusedInstanceID is the stateful instance ID a job named checkout reuses.
const reusedInstanceID = "checkout-0"

// visibilityChangedReason is the close reason when an instance's
// attribution changes under an open team stream (design D9).
const visibilityChangedReason = "visibility changed; reconnect"

// idReuseWatchTimeout bounds the streams of one ID reuse case.
const idReuseWatchTimeout = 15 * time.Second

// idReuseCollectTimeout bounds the final read of one stream: a stream that
// never ends is read this long, so every stream gets its own time.
const idReuseCollectTimeout = 2 * time.Second

// reuseWatch is one watched prefix with the checkout-0 fact the stateful
// instance writes first (cached by the stream) and the job writes later.
type reuseWatch struct {
	prefix   string // prefix is the watch prefix
	factKey  string // factKey is checkout-0's fact under the prefix
	jobValue string // jobValue is the value the job instance writes
}

// reuseWatches are the job instance's placement, IP and telemetry streams.
var reuseWatches = []reuseWatch{
	{prefix: types.ScanPlacements, factKey: types.KeyPlacementInstance(reusedInstanceID), jobValue: "job-node"},
	{prefix: types.ScanNetworkAllocations, factKey: types.KeyNetworkAllocation(reusedInstanceID), jobValue: "10.100.9.9"},
	{prefix: types.ScanObservedTelemetryInstances, factKey: types.KeyObservedInstanceCPU(reusedInstanceID), jobValue: "999"},
}

// TestTeamWatchHidesJobThatReusesAnInstanceID: spec service-ownership, "A job
// that reuses an instance ID is never shown through a watch" (design D9, in
// its order). Payments streams have delivered the stateful checkout-0; a job
// named checkout then commits its creation transaction for that ID (marker
// written, mapping overwritten, not re-created) and writes its placement,
// IP and telemetry. No stream delivers any of them, and each ends with the
// "visibility changed" close frame. In the second case checkout-0 was
// deleted (GC) before the job reused the ID.
func TestTeamWatchHidesJobThatReusesAnInstanceID(t *testing.T) {
	for _, statefulDeletedFirst := range []bool{false, true} {
		caseName := "stateful instance live"
		if statefulDeletedFirst {
			caseName = "stateful instance deleted first"
		}
		t.Run(caseName, func(t *testing.T) {
			fixture := newTeamVisibilityServer(t)
			putFacts(t, fixture.rawStore, statefulInstanceFacts("stateful"))
			ctx, cancel := context.WithTimeout(context.Background(), idReuseWatchTimeout)
			defer cancel()
			streams := make([]<-chan sseWatchEvent, len(reuseWatches))
			for watchIndex, watch := range reuseWatches {
				_, streams[watchIndex] = openWatchStream(t, ctx, fixture.apiServer, paymentsReader, watch.prefix)
				putFacts(t, fixture.rawStore, map[string]string{watch.factKey: "stateful-seen"})
				if _, cached := collectUntil(ctx, streams[watchIndex], isStopEvent(watch.factKey, "stateful-seen")); !cached {
					t.Fatalf("stream %s never delivered the stateful %s", watch.prefix, watch.factKey)
				}
			}
			if statefulDeletedFirst {
				deleteStatefulInstance(t, fixture.rawStore)
			}
			commitJobReusingInstanceID(t, fixture.rawStore)
			for _, watch := range reuseWatches {
				putFacts(t, fixture.rawStore, map[string]string{watch.factKey: watch.jobValue})
			}
			for watchIndex, watch := range reuseWatches {
				collectContext, cancelCollect := context.WithTimeout(ctx, idReuseCollectTimeout)
				events, _ := collectUntil(collectContext, streams[watchIndex], func(event sseWatchEvent) bool { return event.Type == "closed" })
				cancelCollect()
				for _, event := range events {
					if event.Type == "put" && (event.Value == watch.jobValue || event.Key == types.KeyDerivedJobInstanceOwner(reusedInstanceID)) {
						t.Errorf("stream %s delivered the job instance's %s=%s", watch.prefix, event.Key, event.Value)
					}
				}
				if reason := closeReasonOf(events); reason != visibilityChangedReason {
					t.Errorf("stream %s ended with close reason %q, want %q (events %v)", watch.prefix, reason, visibilityChangedReason, eventKeys(events))
				}
			}
		})
	}
}

// statefulInstanceFacts are checkout-0's facts as the stateful instance of
// checkout (owner payments), every value tagged.
func statefulInstanceFacts(valueTag string) map[string]string {
	instanceFacts := map[string]string{
		types.KeyObservedInstance(reusedInstanceID):        "",
		types.KeyObservedInstanceService(reusedInstanceID): "checkout",
		types.KeyObservedInstanceState(reusedInstanceID):   string(types.InstanceRunning),
	}
	for _, watch := range reuseWatches {
		instanceFacts[watch.factKey] = valueTag
	}
	return instanceFacts
}

// deleteStatefulInstance removes all of checkout-0's facts in one
// transaction, as instance GC does.
func deleteStatefulInstance(t *testing.T, rawStore store.StateStore) {
	t.Helper()
	var deletes []store.Op
	for _, factKey := range slices.Sorted(mapKeys(statefulInstanceFacts(""))) {
		deletes = append(deletes, store.Op{Type: store.OpDelete, Key: factKey})
	}
	if _, deleteError := rawStore.Transaction(context.Background(), nil, deletes, nil); deleteError != nil {
		t.Fatal(deleteError)
	}
}

// commitJobReusingInstanceID commits the job controller's creation
// transaction for checkout-0: the marker, the mapping (overwritten when the
// stateful instance is still there) and the state.
func commitJobReusingInstanceID(t *testing.T, rawStore store.StateStore) {
	t.Helper()
	creation := []store.Op{
		{Type: store.OpPut, Key: types.KeyDerivedJobInstanceOwner(reusedInstanceID), Value: []byte("checkout")},
		{Type: store.OpPut, Key: types.KeyObservedInstanceService(reusedInstanceID), Value: []byte("checkout")},
		{Type: store.OpPut, Key: types.KeyObservedInstanceState(reusedInstanceID), Value: []byte(types.InstancePending)},
	}
	if _, creationError := rawStore.Transaction(context.Background(), nil, creation, nil); creationError != nil {
		t.Fatal(creationError)
	}
}

// mapKeys returns the keys of a string map, for sorting.
func mapKeys(values map[string]string) func(func(string) bool) {
	return func(yield func(string) bool) {
		for key := range values {
			if !yield(key) {
				return
			}
		}
	}
}
