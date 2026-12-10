// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package store

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// -----------------------------------------------------------------------
// Memory watch-history tests. The watch behaviour every backend shares
// (gap replay, overflow, compaction, resync) is in the store contract suite
// (contract_watch_test.go); these check the memory history ring and the
// memory-only start-revision cases (M304 task 2.1 mapping).
// -----------------------------------------------------------------------

// TestWatchFromRevisionZeroSkipsReplay verifies that StartRevision=0
// behaves identically to the original Watch — no historical replay.
func TestWatchFromRevisionZeroSkipsReplay(t *testing.T) {
	memoryStore := NewMemoryStore()
	defer memoryStore.Close()

	ctx := context.Background()

	memoryStore.Put(ctx, "/key/a", []byte("v1"))
	memoryStore.Put(ctx, "/key/b", []byte("v2"))

	eventChannel, err := memoryStore.Watch(ctx, "/key/", WatchOption{
		Prefix:        true,
		StartRevision: 0,
	})
	if err != nil {
		t.Fatal(err)
	}

	// No historical events should be delivered.
	select {
	case event := <-eventChannel:
		t.Fatalf("expected no events for StartRevision=0, got %+v", event)
	case <-time.After(100 * time.Millisecond):
	}

	// But new writes should still trigger events.
	memoryStore.Put(ctx, "/key/c", []byte("v3"))
	liveEvents := drainEvents(t, eventChannel, 1, 500*time.Millisecond)
	if len(liveEvents) != 1 {
		t.Fatalf("expected 1 live event, got %d", len(liveEvents))
	}
}

// TestEventHistoryBufferWraparound verifies that the ring buffer correctly
// handles wraparound, evicting old entries and preserving recent ones.
func TestEventHistoryBufferWraparound(t *testing.T) {
	buffer := newEventHistoryBuffer(10)

	// Fill buffer exactly.
	for revision := int64(1); revision <= 10; revision++ {
		buffer.append(revision, Event{
			Type: EventPut,
			Fact: Fact{Key: fmt.Sprintf("/key/%d", revision), Revision: revision},
		})
	}

	// All 10 entries should be available.
	events, available := buffer.eventsFromRevision(1)
	if !available {
		t.Fatal("expected events from revision 1 to be available")
	}
	if len(events) != 10 {
		t.Fatalf("expected 10 events, got %d", len(events))
	}

	// Add 5 more — oldest 5 should be evicted.
	for revision := int64(11); revision <= 15; revision++ {
		buffer.append(revision, Event{
			Type: EventPut,
			Fact: Fact{Key: fmt.Sprintf("/key/%d", revision), Revision: revision},
		})
	}

	// Revision 1 through 5 should be compacted.
	_, available = buffer.eventsFromRevision(1)
	if available {
		t.Fatal("revision 1 should be compacted after wraparound")
	}
	_, available = buffer.eventsFromRevision(5)
	if available {
		t.Fatal("revision 5 should be compacted after wraparound")
	}

	// Revision 6 onward should still be available.
	events, available = buffer.eventsFromRevision(6)
	if !available {
		t.Fatal("revision 6 should still be available")
	}
	if len(events) != 10 {
		t.Fatalf("expected 10 events (revisions 6-15), got %d", len(events))
	}
	if events[0].Fact.Revision != 6 {
		t.Fatalf("first event should be revision 6, got %d", events[0].Fact.Revision)
	}
	if events[9].Fact.Revision != 15 {
		t.Fatalf("last event should be revision 15, got %d", events[9].Fact.Revision)
	}
}

// TestEventHistoryBufferEmpty verifies that querying an empty buffer
// returns no events and reports available.
func TestEventHistoryBufferEmpty(t *testing.T) {
	buffer := newEventHistoryBuffer(10)

	events, available := buffer.eventsFromRevision(1)
	if !available {
		t.Fatal("empty buffer should report available (no events to miss)")
	}
	if len(events) != 0 {
		t.Fatalf("empty buffer should return 0 events, got %d", len(events))
	}
}

// TestWatchFromFutureRevisionReturnsEmpty verifies that requesting a start
// revision beyond the current revision returns no replayed events but
// still delivers future live events.
func TestWatchFromFutureRevisionReturnsEmpty(t *testing.T) {
	memoryStore := NewMemoryStore()
	defer memoryStore.Close()

	ctx := context.Background()

	memoryStore.Put(ctx, "/key/a", []byte("v1"))
	currentRevision, _ := memoryStore.Revision(ctx)

	// Request a revision far in the future.
	eventChannel, err := memoryStore.Watch(ctx, "/key/", WatchOption{
		Prefix:        true,
		StartRevision: currentRevision + 100,
	})
	if err != nil {
		t.Fatal(err)
	}

	// No replay events should arrive.
	select {
	case event := <-eventChannel:
		if event.Type != EventPut {
			t.Fatalf("unexpected event type from future revision watch: %d", event.Type)
		}
		t.Fatalf("expected no replay events for future revision, got %+v", event)
	case <-time.After(100 * time.Millisecond):
	}

	// Live events should still work.
	memoryStore.Put(ctx, "/key/b", []byte("v2"))
	liveEvents := drainEvents(t, eventChannel, 1, 500*time.Millisecond)
	if len(liveEvents) != 1 {
		t.Fatalf("expected 1 live event, got %d", len(liveEvents))
	}
}

// TestWatchFromRevisionWithTransaction verifies that events from
// transactional writes are captured in the history and replayed correctly.
func TestWatchFromRevisionWithTransaction(t *testing.T) {
	memoryStore := NewMemoryStore()
	defer memoryStore.Close()

	ctx := context.Background()

	memoryStore.Put(ctx, "/txn/counter", []byte("0"))
	scanResult, _ := memoryStore.ScanWithRevision(ctx, "/txn/")
	scanRevision := scanResult.Revision
	counterFact, _ := memoryStore.Get(ctx, "/txn/counter")

	// Transactional write after scan.
	memoryStore.Transaction(ctx,
		[]Compare{{Key: "/txn/counter", Revision: counterFact.Revision}},
		[]Op{
			{Type: OpPut, Key: "/txn/counter", Value: []byte("1")},
			{Type: OpPut, Key: "/txn/result", Value: []byte("success")},
		},
		nil,
	)

	// Watch from scan — should see both transaction writes.
	eventChannel, _ := memoryStore.Watch(ctx, "/txn/", WatchOption{
		Prefix:        true,
		StartRevision: scanRevision + 1,
	})

	events := drainEvents(t, eventChannel, 2, 500*time.Millisecond)
	if len(events) != 2 {
		t.Fatalf("expected 2 transaction events, got %d", len(events))
	}

	// Both events should share the same revision (atomic transaction).
	if events[0].Fact.Revision != events[1].Fact.Revision {
		t.Errorf("transaction events should share revision: %d vs %d",
			events[0].Fact.Revision, events[1].Fact.Revision)
	}
}

// TestEventTypeStringCoverage verifies all event types are distinguishable.
func TestEventTypeStringCoverage(t *testing.T) {
	types := []EventType{EventPut, EventDelete, EventOverflow, EventCompacted}
	seen := make(map[EventType]bool)
	for _, eventType := range types {
		if seen[eventType] {
			t.Errorf("duplicate event type value: %d", eventType)
		}
		seen[eventType] = true
	}
}

// drainEvents reads up to expectedCount events from the channel within the
// given timeout. Returns whatever was collected.
func drainEvents(t *testing.T, eventChannel <-chan Event, expectedCount int, timeout time.Duration) []Event {
	t.Helper()
	var collectedEvents []Event
	timer := time.After(timeout)

	for len(collectedEvents) < expectedCount {
		select {
		case event, open := <-eventChannel:
			if !open {
				return collectedEvents
			}
			if event.Type == EventOverflow || event.Type == EventCompacted {
				continue
			}
			collectedEvents = append(collectedEvents, event)
		case <-timer:
			return collectedEvents
		}
	}
	return collectedEvents
}
