// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/store"
)

// streamMissedFacts is how many facts are committed past a stalled stream's
// held events. More than one, so the first missed fact was offered to the
// stalled stream before the fan-out probe sees the last.
const streamMissedFacts = 3

// streamFactsAfterReaderCaughtUp is how many more numbered facts the writer
// commits after the reader has taken the held events, while the stream ends.
const streamFactsAfterReaderCaughtUp = 8

// stallStreamPastItsHeldEvents opens a stalled stream of streamKind and
// commits more numbered facts than it holds, each offered to it before the
// next. Returns the stream, the fan-out probe and the next fact number.
func stallStreamPastItsHeldEvents(ctx context.Context, t *testing.T, harness *apiStreamHarness,
	streamKind apiStreamKind) (*openedAPIStream, <-chan store.Event, int) {
	t.Helper()
	stream := harness.openStream(ctx, t, streamKind.route, true)
	probeChannel := harness.subscribeFanOutProbe(ctx, t, streamKind)
	committedFacts := streamKind.heldEvents + streamMissedFacts
	for factIndex := range committedFacts {
		harness.commitNumberedFact(ctx, t, streamKind, factIndex, probeChannel)
	}
	return stream, probeChannel, committedFacts
}

// assertStreamEndsOnIdleStoreAfterMissedEvents: the reader of streamKind
// stalls past its held events and nothing is written after; resumed, it gets
// the held facts in order, then the close frame within the bound.
func assertStreamEndsOnIdleStoreAfterMissedEvents(t *testing.T, streamKind apiStreamKind) {
	ctx, cancel := context.WithTimeout(context.Background(), ownershipWatchTimeout)
	defer cancel()
	harness := newIdleStoreStreamHarness(t)
	stream, _, _ := stallStreamPastItsHeldEvents(ctx, t, harness, streamKind)
	stream.writer.releaseFlushes()
	stream.requireFlushes(t, streamKind.heldEvents, "the resumed reader")
	if !stream.endsWithin(streamCloseAfterHeldEventsBound) {
		t.Fatalf("idle store: %s stayed open %s after the %d held events, with no close frame; body tail:\n%s",
			streamKind.route, streamCloseAfterHeldEventsBound, streamKind.heldEvents, stream.bodyTail())
	}
	if !stream.endsWithMissedEventsCloseFrame() {
		t.Errorf("%s ended without the close frame %q; body tail:\n%s", streamKind.route, missedEventsCloseFrame(), stream.bodyTail())
	}
	if delivered := stream.deliveredFactNumbers(t); !slices.Equal(delivered, consecutiveFactNumbers(streamKind.heldEvents)) {
		t.Errorf("%s delivered facts %v, want the %d held facts in order", streamKind.route, delivered, streamKind.heldEvents)
	}
}

// TestClusterWatchEndsOnIdleStoreAfterMissedEvents: spec api-watch-streams,
// "Cluster-scope watch on an idle store" (M310). A stalled cluster
// /api/watch through the multiplexer misses facts, then nothing is written;
// resumed, it ends with the close frame within 2 seconds.
func TestClusterWatchEndsOnIdleStoreAfterMissedEvents(t *testing.T) {
	assertStreamEndsOnIdleStoreAfterMissedEvents(t, clusterWatchStreamKind())
}

// TestEventStreamEndsOnIdleStoreAfterMissedEvents: spec api-watch-streams,
// "Event stream on an idle store" (M310): the same for /api/events/stream.
func TestEventStreamEndsOnIdleStoreAfterMissedEvents(t *testing.T) {
	assertStreamEndsOnIdleStoreAfterMissedEvents(t, eventStreamKind())
}

// TestAuditFollowEndsOnIdleStoreAfterMissedEvents: spec api-watch-streams,
// "Audit follow on an idle store" (M310): the same for /api/audit?follow=true
// on its own audit store watch.
func TestAuditFollowEndsOnIdleStoreAfterMissedEvents(t *testing.T) {
	assertStreamEndsOnIdleStoreAfterMissedEvents(t, auditFollowStreamKind())
}

// TestEventStreamsSendNothingAfterMissedEvents: spec api-watch-streams,
// "Writes continue after the gap" (M310). The writer keeps committing while
// a stalled stream misses facts and resumes: the held facts in order, then
// the close frame, and no fact committed after the first missed one.
func TestEventStreamsSendNothingAfterMissedEvents(t *testing.T) {
	for _, streamKind := range apiStreamKinds() {
		t.Run(streamKind.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), ownershipWatchTimeout)
			defer cancel()
			harness := newIdleStoreStreamHarness(t)
			stream, probeChannel, nextFact := stallStreamPastItsHeldEvents(ctx, t, harness, streamKind)
			stream.writer.releaseFlushes()
			for range streamKind.heldEvents { // the writer keeps going while the reader takes the held facts
				stream.requireFlushes(t, 1, "the resumed reader")
				harness.commitNumberedFact(ctx, t, streamKind, nextFact, probeChannel)
				nextFact++
			}
			for range streamFactsAfterReaderCaughtUp {
				harness.commitNumberedFact(ctx, t, streamKind, nextFact, probeChannel)
				nextFact++
			}
			streamEnded := stream.endsWithin(streamCloseAfterHeldEventsBound)
			for _, factNumber := range stream.deliveredFactNumbers(t) {
				if factNumber >= streamKind.heldEvents {
					t.Errorf("%s delivered fact %d, committed after the first missed fact %d", streamKind.route, factNumber, streamKind.heldEvents)
					break
				}
			}
			switch {
			case !streamEnded:
				t.Errorf("%s stayed open %s after the held facts, with no close frame; body tail:\n%s",
					streamKind.route, streamCloseAfterHeldEventsBound, stream.bodyTail())
			case !stream.endsWithMissedEventsCloseFrame():
				t.Errorf("%s ended without the close frame; body tail:\n%s", streamKind.route, stream.bodyTail())
			}
			if delivered := stream.deliveredFactNumbers(t); len(delivered) < streamKind.heldEvents ||
				!slices.Equal(delivered[:streamKind.heldEvents], consecutiveFactNumbers(streamKind.heldEvents)) {
				t.Errorf("%s delivered facts %v, want the %d held facts first, in order", streamKind.route, delivered, streamKind.heldEvents)
			}
		})
	}
}

// TestEventStreamsEndOnStoreMarker: spec api-watch-streams, "The store
// reports an overflow or a compaction" (M310). The store watch behind each
// stream delivers a fact, then the marker, then a later fact: the stream
// ends with the close frame and never delivers the later fact.
func TestEventStreamsEndOnStoreMarker(t *testing.T) {
	storeMarkers := []struct {
		name      string          // name is the marker's part of the sub-case name
		eventType store.EventType // eventType is the marker the store watch delivers
	}{
		{"overflow", store.EventOverflow},
		{"compaction", store.EventCompacted},
	}
	for _, streamKind := range apiStreamKinds() {
		for _, storeMarker := range storeMarkers {
			t.Run(streamKind.name+" "+storeMarker.name, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), ownershipWatchTimeout)
				defer cancel()
				harness, watchStore := newControlledStreamHarness(t)
				stream := harness.openStream(ctx, t, streamKind.route, false)
				storeWatch := watchStore.awaitOpenedWatch(ctx, t)
				storeWatch.inject(ctx, t, store.Event{Type: store.EventPut, Fact: streamKind.numberedFact(0)})
				stream.requireFlushes(t, 1, "the fact before the marker")
				storeWatch.inject(ctx, t, store.Event{Type: storeMarker.eventType})
				// Offered after the marker: a stream that ended on it has cancelled
				// its store watch, which then takes nothing (M310 harness fix).
				storeWatch.injectUnlessEnded(ctx, t, store.Event{Type: store.EventPut, Fact: streamKind.numberedFact(1)})
				if !stream.endsWithin(streamCloseAfterHeldEventsBound) {
					t.Errorf("%s stayed open %s after the store's %s marker, with no close frame; body tail:\n%s",
						streamKind.route, streamCloseAfterHeldEventsBound, storeMarker.name, stream.bodyTail())
				} else if !stream.endsWithMissedEventsCloseFrame() {
					t.Errorf("%s ended without the close frame; body tail:\n%s", streamKind.route, stream.bodyTail())
				}
				if delivered := stream.deliveredFactNumbers(t); !slices.Equal(delivered, []int{0}) {
					t.Errorf("%s delivered facts %v, want only fact 0 (fact 1 came after the marker)", streamKind.route, delivered)
				}
			})
		}
	}
}

// TestEventStreamsEndWhenTheirWatchCloses: spec api-watch-streams, "The
// watch channel closes" (M310). The store watch behind each stream delivers
// a fact and then closes while the client still reads: the stream ends with
// the close frame, not with a bare end of stream.
func TestEventStreamsEndWhenTheirWatchCloses(t *testing.T) {
	for _, streamKind := range apiStreamKinds() {
		t.Run(streamKind.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), ownershipWatchTimeout)
			defer cancel()
			harness, watchStore := newControlledStreamHarness(t)
			stream := harness.openStream(ctx, t, streamKind.route, false)
			storeWatch := watchStore.awaitOpenedWatch(ctx, t)
			storeWatch.inject(ctx, t, store.Event{Type: store.EventPut, Fact: streamKind.numberedFact(0)})
			stream.requireFlushes(t, 1, "the fact before the watch closed")
			storeWatch.end()
			switch {
			case !stream.endsWithin(streamCloseAfterHeldEventsBound):
				t.Errorf("%s stayed open %s after its store watch closed, with no close frame; body tail:\n%s",
					streamKind.route, streamCloseAfterHeldEventsBound, stream.bodyTail())
			case !stream.endsWithMissedEventsCloseFrame():
				t.Errorf("%s ended without the close frame (a bare end of stream); body tail:\n%s", streamKind.route, stream.bodyTail())
			}
		})
	}
}

// TestClusterWatchesRecoverWhenTheSharedWatchEnds: spec api-watch-streams,
// "The shared watch of a prefix ends" (M310 D1). Two cluster /api/watch
// streams share one store watch, which ends by itself: both end with the
// close frame, and a third stream opened afterwards receives a new fact.
func TestClusterWatchesRecoverWhenTheSharedWatchEnds(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), ownershipWatchTimeout)
	defer cancel()
	harness, watchStore := newControlledStreamHarness(t)
	streamKind := clusterWatchStreamKind()
	earlierStreams := []*openedAPIStream{
		harness.openStream(ctx, t, streamKind.route, false),
		harness.openStream(ctx, t, streamKind.route, false),
	}
	sharedWatch := watchStore.awaitOpenedWatch(ctx, t)
	harness.commitNumberedFact(ctx, t, streamKind, 0, nil)
	for _, earlierStream := range earlierStreams {
		earlierStream.requireFlushes(t, 1, "a stream on the live shared watch")
	}
	sharedWatch.end()
	closeDeadline := time.Now().Add(streamCloseAfterHeldEventsBound) // one bound for both streams
	for streamIndex, earlierStream := range earlierStreams {
		switch {
		case !earlierStream.endsWithin(time.Until(closeDeadline)):
			t.Errorf("stream %d stayed open %s after the shared watch ended, with no close frame; body tail:\n%s",
				streamIndex+1, streamCloseAfterHeldEventsBound, earlierStream.bodyTail())
		case !earlierStream.endsWithMissedEventsCloseFrame():
			t.Errorf("stream %d ended without the close frame; body tail:\n%s", streamIndex+1, earlierStream.bodyTail())
		}
	}
	thirdStream := harness.openStream(ctx, t, streamKind.route, false)
	harness.commitNumberedFact(ctx, t, streamKind, 1, nil)
	if receivedFlushes := thirdStream.receiveFlushes(1, streamCloseAfterHeldEventsBound); receivedFlushes != 1 {
		t.Fatalf("the third stream received no event within %s of fact 1 (store watches opened for it: %d; 0 means it joined the ended shared watch); body tail:\n%s",
			streamCloseAfterHeldEventsBound, len(watchStore.openedWatches), thirdStream.bodyTail())
	}
	if delivered := thirdStream.deliveredFactNumbers(t); !slices.Equal(delivered, []int{1}) {
		t.Errorf("the third stream delivered facts %v, want [1]", delivered)
	}
}

// TestClusterWatchLaggingReaderDoesNotAffectOthers: spec api-watch-streams,
// "One reader stalls, another keeps reading" (M310 D1). Of two cluster
// /api/watch streams, the stalled one ends with the close frame; the other
// receives every fact in revision order and stays open.
func TestClusterWatchLaggingReaderDoesNotAffectOthers(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), ownershipWatchTimeout)
	defer cancel()
	harness := newIdleStoreStreamHarness(t)
	streamKind := clusterWatchStreamKind()
	stalledStream := harness.openStream(ctx, t, streamKind.route, true)
	readingStream := harness.openStream(ctx, t, streamKind.route, false)
	committedFacts := streamKind.heldEvents + streamMissedFacts + 1 // more than a stream holds, then one more
	for factIndex := range committedFacts {
		harness.commitNumberedFact(ctx, t, streamKind, factIndex, nil)
		readingStream.requireFlushes(t, 1, "the reading stream")
	}
	stalledStream.writer.releaseFlushes()
	stalledStream.requireFlushes(t, streamKind.heldEvents, "the resumed stalled stream")
	switch {
	case !stalledStream.endsWithin(streamCloseAfterHeldEventsBound):
		t.Errorf("the stalled stream stayed open %s after its %d held facts, with no close frame; body tail:\n%s",
			streamCloseAfterHeldEventsBound, streamKind.heldEvents, stalledStream.bodyTail())
	case !stalledStream.endsWithMissedEventsCloseFrame():
		t.Errorf("the stalled stream ended without the close frame; body tail:\n%s", stalledStream.bodyTail())
	}
	if delivered := readingStream.deliveredFactNumbers(t); !slices.Equal(delivered, consecutiveFactNumbers(committedFacts)) {
		t.Errorf("the reading stream delivered facts %v, want all %d in revision order", delivered, committedFacts)
	}
	if readingStream.hasEnded() || strings.Contains(readingStream.writer.capturedBody(), "event: closed") {
		t.Errorf("the reading stream ended; body tail:\n%s", readingStream.bodyTail())
	}
}

// TestClusterWatchReceivesTransactionAtLimitWhole: spec api-watch-streams,
// "Transaction at the operation limit" (M310 D2). A caught-up cluster
// /api/watch with a slow client gets one transaction of
// TransactionOperationLimit puts: all of them, in order, and stays open.
func TestClusterWatchReceivesTransactionAtLimitWhole(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), ownershipWatchTimeout)
	defer cancel()
	harness := newIdleStoreStreamHarness(t)
	streamKind := clusterWatchStreamKind()
	stream := harness.openStream(ctx, t, streamKind.route, false)
	barrierSeen := awaitFanOutOfKey(ctx, t, harness, streamKind, streamKind.numberedFact(store.TransactionOperationLimit+1).Key)
	harness.commitNumberedFact(ctx, t, streamKind, 0, nil)
	stream.requireFlushes(t, 1, "the first fact (caught up)")

	// The client is slow: the handler holds its next write until the whole
	// transaction was fanned out.
	stream.writer.holdFlushes()
	transactionPuts := make([]store.Op, 0, store.TransactionOperationLimit)
	for factIndex := 1; factIndex <= store.TransactionOperationLimit; factIndex++ {
		numberedFact := streamKind.numberedFact(factIndex)
		transactionPuts = append(transactionPuts, store.Op{Type: store.OpPut, Key: numberedFact.Key, Value: numberedFact.Value})
	}
	if _, transactionError := harness.factStore.Transaction(ctx, nil, transactionPuts, nil); transactionError != nil {
		t.Fatal(transactionError)
	}
	harness.commitNumberedFact(ctx, t, streamKind, store.TransactionOperationLimit+1, nil) // the fan-out barrier
	select {
	case <-barrierSeen:
	case <-ctx.Done():
		t.Fatal("the fan-out probe never saw the barrier fact after the transaction")
	}
	stream.writer.releaseFlushes()

	stream.receiveFlushes(store.TransactionOperationLimit+1, streamCloseAfterHeldEventsBound)
	var transactionFacts []int
	for _, factNumber := range stream.deliveredFactNumbers(t) {
		if factNumber >= 1 && factNumber <= store.TransactionOperationLimit {
			transactionFacts = append(transactionFacts, factNumber)
		}
	}
	if wantFacts := consecutiveFactNumbers(store.TransactionOperationLimit + 1)[1:]; !slices.Equal(transactionFacts, wantFacts) {
		t.Errorf("the stream delivered %d of the transaction's %d puts: %v", len(transactionFacts), store.TransactionOperationLimit, transactionFacts)
	}
	if stream.hasEnded() || strings.Contains(stream.writer.capturedBody(), "event: closed") {
		t.Errorf("the caught-up stream ended on the transaction; body tail:\n%s", stream.bodyTail())
	}
}

// awaitFanOutOfKey subscribes a probe to the stream kind's shared watch,
// drained in its own goroutine, and returns a channel closed once the probe
// received barrierKey: every earlier event was offered to every subscriber.
func awaitFanOutOfKey(ctx context.Context, t *testing.T, harness *apiStreamHarness, streamKind apiStreamKind, barrierKey string) <-chan struct{} {
	t.Helper()
	probeChannel := harness.subscribeFanOutProbe(ctx, t, streamKind)
	barrierSeen := make(chan struct{})
	go func() {
		for probeEvent := range probeChannel {
			if probeEvent.Fact.Key == barrierKey {
				close(barrierSeen)
				break
			}
		}
		for range probeChannel { // keep draining until the probe's context ends
		}
	}()
	return barrierSeen
}
