// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"bytes"
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/tenant"
	"github.com/boyadzhievb/ccattler/types"
)

// streamCaptureWriter is an http.ResponseWriter and http.Flusher that a watch
// stream writes to from its own goroutine; it signals every flush.
type streamCaptureWriter struct {
	mutex   sync.Mutex    // mutex guards body against the test goroutine
	header  http.Header   // header holds the response headers
	body    bytes.Buffer  // body holds everything the stream wrote
	flushed chan struct{} // flushed receives one value per Flush
}

// newStreamCaptureWriter returns a writer whose flush signals never block.
func newStreamCaptureWriter() *streamCaptureWriter {
	return &streamCaptureWriter{header: make(http.Header), flushed: make(chan struct{}, 4*store.WatchChannelCapacity)}
}

// Header returns the response headers.
func (writer *streamCaptureWriter) Header() http.Header { return writer.header }

// WriteHeader ignores the status code.
func (writer *streamCaptureWriter) WriteHeader(int) {}

// Write appends to the captured body.
func (writer *streamCaptureWriter) Write(data []byte) (int, error) {
	writer.mutex.Lock()
	defer writer.mutex.Unlock()
	return writer.body.Write(data)
}

// Flush signals that one event was written.
func (writer *streamCaptureWriter) Flush() { writer.flushed <- struct{}{} }

// capturedBody returns what the stream wrote so far.
func (writer *streamCaptureWriter) capturedBody() string {
	writer.mutex.Lock()
	defer writer.mutex.Unlock()
	return writer.body.String()
}

// runTeamStream runs streamWatchEventsAsSSE for team payments in a goroutine
// and returns a channel closed when the stream ends. Instance attributions
// (M296) are read from factStore.
func runTeamStream(ctx context.Context, eventChannel <-chan store.Event, writer *streamCaptureWriter, ownerMemo *tenant.ServiceOwnerMemo, factStore store.StateStore) <-chan struct{} {
	streamEnded := make(chan struct{})
	streamFilter := tenant.NewTeamStreamFilter([]string{"payments"}, ownerMemo, tenant.NewInstanceAttributionMemo(factStore))
	go func() {
		defer close(streamEnded)
		streamWatchEventsAsSSE(ctx, eventChannel, writer, writer, newWatchEventStream(writer, writer, streamFilter))
	}()
	return streamEnded
}

// fanOutBarrierService names a service, owned by no team, whose fact is
// written only to tell when the multiplexer finished fanning out the writes
// before it.
const fanOutBarrierService = "fanout-barrier"

// fanOutProbeExpectation says how putAndAwaitFanOut reads the probe.
type fanOutProbeExpectation string

const (
	// probeSkipsToKey skips puts of other keys until the put of the written key.
	probeSkipsToKey fanOutProbeExpectation = "skip to the key"
	// probeRequiresNextEvent requires the probe's very next event to be the put
	// of the written key: the probe misses no event.
	probeRequiresNextEvent fanOutProbeExpectation = "require the next event"
)

// putAndAwaitFanOut writes key and waits until the multiplexer delivered it
// to probeChannel, a subscriber the test drains after every write, read as
// expectation says. Fails the test on a non-put, a closed probe, a wrong next
// event (probeRequiresNextEvent), or when ctx ends first.
func putAndAwaitFanOut(ctx context.Context, t *testing.T, factStore store.StateStore, probeChannel <-chan store.Event, key, value string,
	expectation fanOutProbeExpectation) {
	t.Helper()
	if _, putError := factStore.Put(ctx, key, []byte(value)); putError != nil {
		t.Fatalf("put %s: %v", key, putError)
	}
	for {
		select {
		case probeEvent, probeOpen := <-probeChannel:
			if !probeOpen || probeEvent.Type != store.EventPut {
				t.Fatalf("the fan-out probe got event type %d while waiting for %s", probeEvent.Type, key)
			}
			if probeEvent.Fact.Key == key {
				return
			}
			if expectation == probeRequiresNextEvent {
				t.Fatalf("the fan-out probe got the put of %q, want the put of %q next", probeEvent.Fact.Key, key)
			}
		case <-ctx.Done():
			t.Fatalf("the multiplexer did not deliver %s to the fan-out probe", key)
		}
	}
}

// TestTeamWatchEndsWhenEventsAreMissed: spec service-ownership, "A team watch
// that misses an event ends". A team/payments stream ends when the watch
// multiplexer dropped an event for it (here checkout's move to frontend), or
// the store sends overflow or compaction; checkout's later facts never reach
// it. A stream opened after the move delivers no checkout fact.
func TestTeamWatchEndsWhenEventsAreMissed(t *testing.T) {
	leakedFact := types.KeyDesiredServiceConfigEnv("checkout", "AFTER_MOVE")
	t.Run("dropped by the multiplexer", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), ownershipWatchTimeout)
		defer cancel()
		factStore := store.NewMemoryStore()
		defer factStore.Close()
		_, _ = factStore.Put(ctx, types.KeyDesiredServiceOwner("checkout"), []byte("payments"))
		watchMultiplexer := NewWatchMultiplexer(factStore)
		eventChannel, subscribeError := watchMultiplexer.Subscribe(ctx, types.ScanDesiredServices)
		if subscribeError != nil {
			t.Fatal(subscribeError)
		}
		// fanOutProbe shares the stalled reader's store watch; the test reads
		// it after every write, so it never fills.
		fanOutProbe, probeError := watchMultiplexer.Subscribe(ctx, types.ScanDesiredServices)
		if probeError != nil {
			t.Fatal(probeError)
		}
		ownerMemo, memoError := tenant.NewStreamServiceOwnerMemo(ctx, factStore, types.ScanDesiredServices)
		if memoError != nil {
			t.Fatal(memoError)
		}
		// The reader is stalled: checkout's own facts fill its buffer, so the
		// move to frontend is dropped for it.
		for factIndex := range store.WatchChannelCapacity + 16 {
			putAndAwaitFanOut(ctx, t, factStore, fanOutProbe, types.KeyDesiredServiceConfigEnv("checkout", "K"+strconv.Itoa(factIndex)), "v", probeSkipsToKey)
		}
		putAndAwaitFanOut(ctx, t, factStore, fanOutProbe, types.KeyDesiredServiceOwner("checkout"), "frontend", probeSkipsToKey)
		// The fan-out offers one event to every subscriber before it reads the
		// next, so once the probe has this later write, the stalled reader was
		// offered the move (and missed it) before its stream starts.
		putAndAwaitFanOut(ctx, t, factStore, fanOutProbe, types.KeyDesiredServiceImage(fanOutBarrierService), "barrier", probeSkipsToKey)
		writer := newStreamCaptureWriter()
		streamEnded := runTeamStream(ctx, eventChannel, writer, ownerMemo, factStore)
		for range store.WatchChannelCapacity { // the buffered events are delivered
			select {
			case <-writer.flushed:
			case <-ctx.Done():
				t.Fatalf("the stream delivered fewer than %d buffered events", store.WatchChannelCapacity)
			}
		}
		_, _ = factStore.Put(ctx, leakedFact, []byte("frontend-only"))
		select {
		case <-streamEnded:
		case <-ctx.Done():
			t.Error("the team stream did not end after the multiplexer dropped an event for it")
		}
		cancel()
		<-streamEnded
		if strings.Contains(writer.capturedBody(), leakedFact) {
			t.Errorf("payments stream got %s written after checkout moved to frontend", leakedFact)
		}
	})
	for subtestName, missedEventType := range map[string]store.EventType{"store overflow": store.EventOverflow, "store compaction": store.EventCompacted} {
		t.Run(subtestName, func(t *testing.T) {
			assertTeamStreamEndsOn(t, missedEventType, leakedFact)
		})
	}
	t.Run("new stream after the move", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), ownershipWatchTimeout)
		defer cancel()
		factStore := store.NewMemoryStore()
		defer factStore.Close()
		_, _ = factStore.Put(ctx, types.KeyDesiredServiceOwner("checkout"), []byte("frontend"))
		ownerMemo, memoError := tenant.NewStreamServiceOwnerMemo(ctx, factStore, types.ScanDesiredServices)
		if memoError != nil {
			t.Fatal(memoError)
		}
		eventChannel := make(chan store.Event, 1)
		eventChannel <- store.Event{Type: store.EventPut, Fact: store.Fact{Key: leakedFact, Value: []byte("frontend-only")}}
		close(eventChannel)
		writer := newStreamCaptureWriter()
		<-runTeamStream(ctx, eventChannel, writer, ownerMemo, factStore)
		if strings.Contains(writer.capturedBody(), leakedFact) {
			t.Errorf("a payments stream opened after the move got %s", leakedFact)
		}
	})
}

// assertTeamStreamEndsOn feeds a team/payments stream checkout's fact, a
// store event of missedEventType and a fact written after checkout moved to
// frontend; the stream must end without delivering the last one.
func assertTeamStreamEndsOn(t *testing.T, missedEventType store.EventType, leakedFact string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), ownershipWatchTimeout)
	defer cancel()
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	_, _ = factStore.Put(ctx, types.KeyDesiredServiceOwner("checkout"), []byte("payments"))
	ownerMemo, memoError := tenant.NewStreamServiceOwnerMemo(ctx, factStore, types.ScanDesiredServices)
	if memoError != nil {
		t.Fatal(memoError)
	}
	eventChannel := make(chan store.Event, 3) // never closed: only the missed event may end the stream
	eventChannel <- store.Event{Type: store.EventPut, Fact: store.Fact{Key: types.KeyDesiredServiceImage("checkout"), Value: []byte("v1")}}
	eventChannel <- store.Event{Type: missedEventType}
	eventChannel <- store.Event{Type: store.EventPut, Fact: store.Fact{Key: leakedFact, Value: []byte("frontend-only")}}
	writer := newStreamCaptureWriter()
	streamEnded := runTeamStream(ctx, eventChannel, writer, ownerMemo, factStore)
	select {
	case <-streamEnded:
	case <-ctx.Done():
		t.Errorf("the team stream did not end on store event type %d", missedEventType)
	}
	cancel()
	<-streamEnded
	if strings.Contains(writer.capturedBody(), leakedFact) {
		t.Errorf("event type %d: the team stream delivered %s after the missed event", missedEventType, leakedFact)
	}
}
