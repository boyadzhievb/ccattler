// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// laggingSubscriberExtraWrites is how many facts beyond one subscriber buffer
// the lagging-subscriber tests write, so the stalled subscriber misses some.
const laggingSubscriberExtraWrites = 8

// multiplexerConditionPollInterval is how often a multiplexer test re-checks
// a condition it waits for (goroutine count, registered watchers).
const multiplexerConditionPollInterval = 10 * time.Millisecond

// laggingSubscriberFactKey returns the key of numbered fact factIndex.
func laggingSubscriberFactKey(factIndex int) string {
	return types.KeyDesiredServiceImage("lagging-" + strconv.Itoa(factIndex))
}

// subscribeOrFail subscribes prefix on multiplexer and fails the test on error.
func subscribeOrFail(ctx context.Context, t *testing.T, multiplexer *WatchMultiplexer, prefix string) <-chan store.Event {
	t.Helper()
	eventChannel, subscribeError := multiplexer.Subscribe(ctx, prefix)
	if subscribeError != nil {
		t.Fatalf("subscribe %s: %v", prefix, subscribeError)
	}
	return eventChannel
}

// putAndExpectNextEvent writes key and requires probeChannel's next event to
// be its put: the probe, drained after every write, misses no event.
func putAndExpectNextEvent(ctx context.Context, t *testing.T, factStore store.StateStore, probeChannel <-chan store.Event, key string) {
	t.Helper()
	if _, putError := factStore.Put(ctx, key, []byte("v")); putError != nil {
		t.Fatalf("put %s: %v", key, putError)
	}
	select {
	case probeEvent := <-probeChannel:
		if probeEvent.Type != store.EventPut || probeEvent.Fact.Key != key {
			t.Fatalf("the reading subscriber got type %d key %q, want the put of %q", probeEvent.Type, probeEvent.Fact.Key, key)
		}
	case <-ctx.Done():
		t.Fatalf("the reading subscriber did not receive %s", key)
	}
}

// overflowStalledSubscriber writes one subscriber buffer plus extra facts,
// each the next event on probeChannel, so a subscriber nobody reads misses events.
// Returns the number of facts written.
func overflowStalledSubscriber(ctx context.Context, t *testing.T, factStore store.StateStore, probeChannel <-chan store.Event) int {
	t.Helper()
	writtenFacts := store.WatchChannelCapacity + laggingSubscriberExtraWrites
	for factIndex := range writtenFacts {
		putAndExpectNextEvent(ctx, t, factStore, probeChannel, laggingSubscriberFactKey(factIndex))
	}
	return writtenFacts
}

// waitForMultiplexerCondition polls condition until it holds or the bound
// passes, then fails the test naming what it waited for.
func waitForMultiplexerCondition(t *testing.T, description string, condition func() bool) {
	t.Helper()
	deadline := time.After(streamCloseAfterHeldEventsBound)
	ticker := time.NewTicker(multiplexerConditionPollInterval)
	defer ticker.Stop()
	for !condition() {
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for %s", description)
		case <-ticker.C:
		}
	}
}

// TestWatchMultiplexerEndsLaggingSubscriberAfterHeldEvents: a stalled
// subscriber reads its held events in order, then one EventOverflow with no
// further write, then nothing under later writes; another subscriber of the
// same prefix receives every event (M310 D1).
func TestWatchMultiplexerEndsLaggingSubscriberAfterHeldEvents(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), ownershipWatchTimeout)
	defer cancel()
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	multiplexer := NewWatchMultiplexer(factStore)
	stalledChannel := subscribeOrFail(ctx, t, multiplexer, types.ScanDesiredServices)
	probeChannel := subscribeOrFail(ctx, t, multiplexer, types.ScanDesiredServices)

	writtenFacts := overflowStalledSubscriber(ctx, t, factStore, probeChannel)
	for factIndex := range store.WatchChannelCapacity {
		heldEvent := <-stalledChannel
		if heldEvent.Type != store.EventPut || heldEvent.Fact.Key != laggingSubscriberFactKey(factIndex) {
			t.Fatalf("held event %d: type %d key %q, want the put of %q", factIndex, heldEvent.Type, heldEvent.Fact.Key, laggingSubscriberFactKey(factIndex))
		}
	}
	select {
	case markerEvent := <-stalledChannel:
		if markerEvent.Type != store.EventOverflow {
			t.Fatalf("after the held events: type %d key %q, want EventOverflow", markerEvent.Type, markerEvent.Fact.Key)
		}
	case <-time.After(streamCloseAfterHeldEventsBound):
		t.Fatal("idle store: no EventOverflow within the bound after the held events")
	}

	for factIndex := writtenFacts; factIndex < writtenFacts+laggingSubscriberExtraWrites; factIndex++ {
		putAndExpectNextEvent(ctx, t, factStore, probeChannel, laggingSubscriberFactKey(factIndex))
	}
	// The fan-out offers each event to every subscriber before it reads the
	// next, so once the probe has the later writes, none can still reach the
	// ended subscriber.
	select {
	case laterEvent := <-stalledChannel:
		t.Fatalf("the ended subscriber received type %d key %q after its marker", laterEvent.Type, laterEvent.Fact.Key)
	default:
	}
}

// TestWatchMultiplexerCancelWhileMarkerWaitsClosesChannel: a subscriber whose
// marker waits for a free slot ends when its context is cancelled; its
// channel closes and no goroutine is left behind.
func TestWatchMultiplexerCancelWhileMarkerWaitsClosesChannel(t *testing.T) {
	goroutinesBefore := runtime.NumGoroutine()
	ctx, cancel := context.WithTimeout(context.Background(), ownershipWatchTimeout)
	defer cancel()
	factStore := store.NewMemoryStore()
	multiplexer := NewWatchMultiplexer(factStore)
	stalledContext, cancelStalled := context.WithCancel(ctx)
	stalledChannel := subscribeOrFail(stalledContext, t, multiplexer, types.ScanDesiredServices)
	probeContext, cancelProbe := context.WithCancel(ctx)
	probeChannel := subscribeOrFail(probeContext, t, multiplexer, types.ScanDesiredServices)
	overflowStalledSubscriber(ctx, t, factStore, probeChannel)

	cancelStalled() // the marker waits: the stalled channel is still full
	receivedEvents := 0
	for range stalledChannel {
		receivedEvents++
	}
	if receivedEvents < store.WatchChannelCapacity {
		t.Errorf("the cancelled subscriber's channel closed after %d events, want its %d held ones first", receivedEvents, store.WatchChannelCapacity)
	}
	cancelProbe()
	waitForMultiplexerCondition(t, "the shared watcher to be removed", func() bool { return multiplexer.ActiveWatchCount() == 0 })
	factStore.Close()
	waitForMultiplexerCondition(t, "the goroutine count to return to "+strconv.Itoa(goroutinesBefore), func() bool {
		return runtime.NumGoroutine() <= goroutinesBefore
	})
}
