// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package store

import (
	"context"
	"runtime"
	"strconv"
	"testing"
	"time"
)

// The memory store's retry loop for owed EventOverflow markers (M305 D1,
// required properties 1 and 2): it never blocks writes, stops when nothing is
// owed, and exits cleanly when the watch ends or the store closes.

// retryTestChannelCapacity is the watch channel capacity of these tests.
const retryTestChannelCapacity = 2

// retryTestWriteCount is how many writes the non-blocking case commits while
// the marker is owed: many times the channel, many retry intervals' worth.
const retryTestWriteCount = 500

// retryTestWriteBound is how long those writes may take in total.
const retryTestWriteBound = 5 * time.Second

// overflowMarkerRetryIsRunning reads the loop's running flag under eventMutex.
func overflowMarkerRetryIsRunning(memoryStore *MemoryStore) bool {
	memoryStore.eventMutex.Lock()
	defer memoryStore.eventMutex.Unlock()
	return memoryStore.overflowMarkerRetryRunning
}

// startOwingWatch opens a prefix watch with a small channel and overflows it,
// so the store owes it a marker and the retry loop runs. It returns the
// watch, its cancel function, and the goroutine count before the watch.
func startOwingWatch(t *testing.T, memoryStore *MemoryStore) (<-chan Event, context.CancelFunc, int) {
	t.Helper()
	goroutinesBefore := runtime.NumGoroutine()
	watchContext, cancelWatch := context.WithCancel(context.Background())
	t.Cleanup(cancelWatch)
	overflowWatch, watchError := memoryStore.Watch(watchContext, "/retry/", WatchOption{Prefix: true})
	if watchError != nil {
		t.Fatal(watchError)
	}
	for writeIndex := range retryTestChannelCapacity + 1 { // the last write is dropped
		if _, putError := memoryStore.Put(t.Context(), "/retry/"+strconv.Itoa(writeIndex), []byte("v")); putError != nil {
			t.Fatal(putError)
		}
	}
	if !overflowMarkerRetryIsRunning(memoryStore) {
		t.Fatal("no retry loop running after the watch overflowed")
	}
	return overflowWatch, cancelWatch, goroutinesBefore
}

// waitForRetryLoopExit waits until the loop has stopped and the goroutine
// count is back at goroutinesBefore.
func waitForRetryLoopExit(t *testing.T, memoryStore *MemoryStore, goroutinesBefore int) {
	t.Helper()
	waitForContractCondition(t, "the retry loop to stop", func() bool {
		return !overflowMarkerRetryIsRunning(memoryStore)
	})
	waitForContractCondition(t, "the goroutine count to return to "+strconv.Itoa(goroutinesBefore), func() bool {
		return runtime.NumGoroutine() <= goroutinesBefore
	})
}

// TestMemoryOverflowRetryStopsWhenNothingIsOwed: once the consumer frees a
// slot the loop sends the marker, after the held events, and then stops.
func TestMemoryOverflowRetryStopsWhenNothingIsOwed(t *testing.T) {
	memoryStore := NewMemoryStore()
	memoryStore.SetWatchChannelBufferSize(retryTestChannelCapacity)
	defer memoryStore.Close()
	overflowWatch, cancelWatch, goroutinesBefore := startOwingWatch(t, memoryStore)
	for heldIndex := range retryTestChannelCapacity {
		if heldEvent := receiveContractEvent(t, overflowWatch, "held event"); heldEvent.Fact.Key != "/retry/"+strconv.Itoa(heldIndex) {
			t.Fatalf("held event %d has key %q", heldIndex, heldEvent.Fact.Key)
		}
	}
	if markerEvent := receiveContractEvent(t, overflowWatch, "the owed marker"); markerEvent.Type != EventOverflow {
		t.Fatalf("event after the held ones has type %d, want EventOverflow", markerEvent.Type)
	}
	waitForContractCondition(t, "the retry loop to stop", func() bool {
		return !overflowMarkerRetryIsRunning(memoryStore)
	})
	cancelWatch()
	waitForRetryLoopExit(t, memoryStore, goroutinesBefore)
}

// TestMemoryOverflowRetryStopsWhenTheWatchEnds: a consumer that never reads
// cancels its watch while the marker is owed; the loop exits.
func TestMemoryOverflowRetryStopsWhenTheWatchEnds(t *testing.T) {
	memoryStore := NewMemoryStore()
	memoryStore.SetWatchChannelBufferSize(retryTestChannelCapacity)
	defer memoryStore.Close()
	_, cancelWatch, goroutinesBefore := startOwingWatch(t, memoryStore)
	cancelWatch()
	waitForRetryLoopExit(t, memoryStore, goroutinesBefore)
}

// TestMemoryOverflowRetryStopsWhenTheStoreCloses: the store closes while the
// marker is owed to a consumer that never reads. The loop exits and never
// sends on the closed channel (a send would panic); the channel only closes.
func TestMemoryOverflowRetryStopsWhenTheStoreCloses(t *testing.T) {
	memoryStore := NewMemoryStore()
	memoryStore.SetWatchChannelBufferSize(retryTestChannelCapacity)
	overflowWatch, cancelWatch, goroutinesBefore := startOwingWatch(t, memoryStore)
	if closeError := memoryStore.Close(); closeError != nil {
		t.Fatal(closeError)
	}
	cancelWatch()
	waitForRetryLoopExit(t, memoryStore, goroutinesBefore)
	receivedCount := 0
	for receivedEvent := range overflowWatch {
		if receivedEvent.Type != EventPut {
			t.Errorf("closed watch held an event of type %d, want only the held puts", receivedEvent.Type)
		}
		receivedCount++
	}
	if receivedCount != retryTestChannelCapacity {
		t.Errorf("closed watch held %d events, want %d", receivedCount, retryTestChannelCapacity)
	}
}

// TestMemoryWritesCompleteWhileMarkerIsOwed: a consumer that never reads owes
// a marker the whole time, and writes still complete promptly (property 1).
func TestMemoryWritesCompleteWhileMarkerIsOwed(t *testing.T) {
	memoryStore := NewMemoryStore()
	memoryStore.SetWatchChannelBufferSize(retryTestChannelCapacity)
	defer memoryStore.Close()
	startOwingWatch(t, memoryStore)
	writesDone := make(chan error, 1)
	go func() {
		for writeIndex := range retryTestWriteCount {
			if _, putError := memoryStore.Put(t.Context(), "/retry/later-"+strconv.Itoa(writeIndex), []byte("v")); putError != nil {
				writesDone <- putError
				return
			}
		}
		writesDone <- nil
	}()
	select {
	case writeError := <-writesDone:
		if writeError != nil {
			t.Fatal(writeError)
		}
	case <-time.After(retryTestWriteBound):
		t.Fatalf("%d writes did not complete within %s while a marker was owed", retryTestWriteCount, retryTestWriteBound)
	}
	if !overflowMarkerRetryIsRunning(memoryStore) {
		t.Error("the retry loop stopped while the marker is still owed")
	}
}
