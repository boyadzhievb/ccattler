// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package store

import (
	"context"
	"strconv"
	"testing"
	"time"
)

// replayTestChannelSize is the small watch channel of the replay tests.
const replayTestChannelSize = 4

// replayTestTimeout bounds every wait for a replayed event or marker.
const replayTestTimeout = 2 * time.Second

// replayTestPrefix is the prefix the replay tests write and watch.
const replayTestPrefix = "p/"

// writeReplayHistory writes writeCount facts under replayTestPrefix after a
// first unrelated write and returns the revision of the first of them.
func writeReplayHistory(t *testing.T, ctx context.Context, memoryStore *MemoryStore, writeCount int) int64 {
	t.Helper()
	baseRevision, _ := memoryStore.Put(ctx, "other/key", []byte("v"))
	for writeIndex := range writeCount {
		if _, putError := memoryStore.Put(ctx, replayTestPrefix+strconv.Itoa(writeIndex), []byte("v")); putError != nil {
			t.Fatal(putError)
		}
	}
	return baseRevision + 1
}

// receiveReplayEvent returns the next event of eventChannel, failing the test
// when none arrives within replayTestTimeout.
func receiveReplayEvent(t *testing.T, eventChannel <-chan Event, description string) Event {
	t.Helper()
	select {
	case event := <-eventChannel:
		return event
	case <-time.After(replayTestTimeout):
		t.Fatalf("no event within %s: %s", replayTestTimeout, description)
		return Event{}
	}
}

// assertWholeReplay reads writeCount events and checks they are the writes in
// revision order, with no marker and nothing after them.
func assertWholeReplay(t *testing.T, eventChannel <-chan Event, writeCount int) {
	t.Helper()
	for writeIndex := range writeCount {
		event := receiveReplayEvent(t, eventChannel, "replay event "+strconv.Itoa(writeIndex))
		if wantKey := replayTestPrefix + strconv.Itoa(writeIndex); event.Type != EventPut || event.Fact.Key != wantKey {
			t.Fatalf("replay event %d = type %d key %q, want a put of %s", writeIndex, event.Type, event.Fact.Key, wantKey)
		}
	}
	select {
	case extraEvent := <-eventChannel:
		t.Errorf("event after the whole replay: type %d key %q", extraEvent.Type, extraEvent.Fact.Key)
	default:
	}
}

// TestWatchReplayLongerThanBufferSignalsOverflow: spec fact-store-watches,
// "A watch from a past revision delivers its whole replay or only an overflow
// marker" (M298 D4). Below or at the channel's capacity the replay is whole;
// above it the watch gets only EventOverflow, at once, then live events.
func TestWatchReplayLongerThanBufferSignalsOverflow(t *testing.T) {
	openReplayWatch := func(t *testing.T, writeCount int) (*MemoryStore, <-chan Event) {
		t.Helper()
		memoryStore := NewMemoryStore()
		t.Cleanup(func() { memoryStore.Close() })
		memoryStore.SetWatchChannelBufferSize(replayTestChannelSize)
		startRevision := writeReplayHistory(t, t.Context(), memoryStore, writeCount)
		eventChannel, watchError := memoryStore.Watch(t.Context(), replayTestPrefix, WatchOption{Prefix: true, StartRevision: startRevision})
		if watchError != nil {
			t.Fatal(watchError)
		}
		return memoryStore, eventChannel
	}
	t.Run("below capacity", func(t *testing.T) {
		_, eventChannel := openReplayWatch(t, replayTestChannelSize-1)
		assertWholeReplay(t, eventChannel, replayTestChannelSize-1)
	})
	t.Run("exactly capacity", func(t *testing.T) {
		_, eventChannel := openReplayWatch(t, replayTestChannelSize)
		assertWholeReplay(t, eventChannel, replayTestChannelSize)
	})
	t.Run("longer than capacity, idle store", func(t *testing.T) {
		_, eventChannel := openReplayWatch(t, replayTestChannelSize+1)
		if firstEvent := receiveReplayEvent(t, eventChannel, "overflow marker on an idle store"); firstEvent.Type != EventOverflow {
			t.Fatalf("first event = type %d key %q, want EventOverflow", firstEvent.Type, firstEvent.Fact.Key)
		}
		select {
		case replayEvent := <-eventChannel:
			t.Errorf("event after the marker on an idle store: type %d key %q (no replay event may follow)", replayEvent.Type, replayEvent.Fact.Key)
		default:
		}
	})
	t.Run("live events follow the marker", func(t *testing.T) {
		memoryStore, eventChannel := openReplayWatch(t, replayTestChannelSize+1)
		const liveKey = replayTestPrefix + "live"
		_, _ = memoryStore.Put(t.Context(), liveKey, []byte("v"))
		if firstEvent := receiveReplayEvent(t, eventChannel, "overflow marker"); firstEvent.Type != EventOverflow {
			t.Fatalf("first event = type %d key %q, want EventOverflow", firstEvent.Type, firstEvent.Fact.Key)
		}
		if liveEvent := receiveReplayEvent(t, eventChannel, "live event after the marker"); liveEvent.Fact.Key != liveKey {
			t.Errorf("event after the marker = type %d key %q, want the live put of %s", liveEvent.Type, liveEvent.Fact.Key, liveKey)
		}
	})
}

// TestSetWatchChannelBufferSizeKeepsRoomForTheMarker: D4, a buffer size below
// 1 is raised to 1, so an overflowed replay's marker always fits.
func TestSetWatchChannelBufferSizeKeepsRoomForTheMarker(t *testing.T) {
	for _, requestedSize := range []int{0, -3} {
		memoryStore := NewMemoryStore()
		memoryStore.SetWatchChannelBufferSize(requestedSize)
		startRevision := writeReplayHistory(t, t.Context(), memoryStore, 2)
		eventChannel, watchError := memoryStore.Watch(t.Context(), replayTestPrefix, WatchOption{Prefix: true, StartRevision: startRevision})
		if watchError != nil {
			t.Fatal(watchError)
		}
		if cap(eventChannel) != 1 {
			t.Errorf("buffer size %d: channel capacity %d, want 1", requestedSize, cap(eventChannel))
		}
		if firstEvent := receiveReplayEvent(t, eventChannel, "marker in a one-event channel"); firstEvent.Type != EventOverflow {
			t.Errorf("buffer size %d: first event type %d, want EventOverflow", requestedSize, firstEvent.Type)
		}
		memoryStore.Close()
	}
}
