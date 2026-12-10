// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// teamReplayChannelSize is the small store watch channel of the replay test.
const teamReplayChannelSize = 4

// teamReplayPollInterval is how often the test re-checks the watch context.
const teamReplayPollInterval = 10 * time.Millisecond

// TestTeamWatchEndsWhenReplayOverflows: spec fact-store-watches, "Team watch
// whose replay does not fit" (M298 D4, D5). More placement changes than the
// store watch channel holds land between the payments stream's snapshot and
// its store watch: the stream delivers none, ends with the close frame and
// its store watch's context is cancelled.
func TestTeamWatchEndsWhenReplayOverflows(t *testing.T) {
	rawStore := store.NewMemoryStore()
	t.Cleanup(func() { rawStore.Close() })
	rawStore.SetWatchChannelBufferSize(teamReplayChannelSize)
	seedTeamVisibilityFacts(t, rawStore)
	fixture := wireTeamVisibilityServer(rawStore, rawStore)
	ctx, cancel := context.WithTimeout(context.Background(), ownershipWatchTimeout)
	defer cancel()
	placementKey := types.KeyPlacementInstance(checkoutInstanceID)
	// The last snapshot read is the mapping scan; the store watch follows it.
	fixture.lookupStore.runAfterScan(types.ScanObservedInstances, func() {
		for writeIndex := range teamReplayChannelSize + 1 {
			_, _ = rawStore.Put(ctx, placementKey, []byte("node-moved-"+strconv.Itoa(writeIndex)))
		}
	})
	code, events := openWatchStream(t, ctx, fixture.apiServer, paymentsReader, types.ScanPlacements)
	if code != http.StatusOK {
		t.Fatalf("payments watch: HTTP %d", code)
	}
	collected, closed := collectUntil(ctx, events, func(event sseWatchEvent) bool { return event.Type == "closed" })
	if deliveredKeys := eventKeys(collected); len(deliveredKeys) > 0 {
		t.Errorf("payments stream delivered %d replay events before its end, want none: %v", len(deliveredKeys), deliveredKeys)
	}
	if !closed || closeReasonOf(collected) != string(streamClosedEventsMayBeMissed) {
		t.Fatalf("payments stream did not end with the close frame %q: %v", streamClosedEventsMayBeMissed, collected)
	}
	teamWatchContext := teamStoreWatchContext(t, fixture.lookupStore)
	pollTicker := time.NewTicker(teamReplayPollInterval)
	defer pollTicker.Stop()
	for teamWatchContext.Err() == nil {
		select {
		case <-ctx.Done():
			t.Fatal("the team stream ended but its store watch's context was not cancelled")
		case <-pollTicker.C:
		}
	}
}

// teamStoreWatchContext returns the context of the one store watch the team
// stream opened from a past revision on the lookup store.
func teamStoreWatchContext(t *testing.T, lookupStore *scriptedStore) context.Context {
	t.Helper()
	lookupStore.mutex.Lock()
	defer lookupStore.mutex.Unlock()
	var watchContexts []context.Context
	for watchIndex, startRevision := range lookupStore.startRevisions {
		if startRevision > 0 {
			watchContexts = append(watchContexts, lookupStore.watchContexts[watchIndex])
		}
	}
	if len(watchContexts) != 1 {
		t.Fatalf("the team stream opened %d store watches from a past revision, want 1", len(watchContexts))
	}
	return watchContexts[0]
}
