// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package store

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"
)

// Memory-only tests. The behaviour every backend shares is in the store
// contract suite (contract_test.go); these check absolute revisions of a fresh
// memory store and its watcher list and locks (M304 task 2.1 mapping).

var testContext = context.Background()

func TestPutAndGet(t *testing.T) {
	memoryStore := NewMemoryStore()
	defer memoryStore.Close()

	rev, err := memoryStore.Put(testContext, "/service/web", []byte("nginx"))
	if err != nil {
		t.Fatal(err)
	}
	if rev != 1 {
		t.Fatalf("expected revision 1, got %d", rev)
	}

	retrievedFact, err := memoryStore.Get(testContext, "/service/web")
	if err != nil {
		t.Fatal(err)
	}
	if string(retrievedFact.Value) != "nginx" {
		t.Fatalf("expected nginx, got %s", retrievedFact.Value)
	}
	if retrievedFact.Revision != 1 {
		t.Fatalf("expected revision 1, got %d", retrievedFact.Revision)
	}
	if retrievedFact.CreateRevision != 1 {
		t.Fatalf("expected create revision 1, got %d", retrievedFact.CreateRevision)
	}
}

func TestPutOverwrite(t *testing.T) {
	memoryStore := NewMemoryStore()
	defer memoryStore.Close()

	memoryStore.Put(testContext, "/service/web", []byte("v1"))
	memoryStore.Put(testContext, "/service/web", []byte("v2"))

	retrievedFact, _ := memoryStore.Get(testContext, "/service/web")
	if string(retrievedFact.Value) != "v2" {
		t.Fatalf("expected v2, got %s", retrievedFact.Value)
	}
	if retrievedFact.Revision != 2 {
		t.Fatalf("expected revision 2, got %d", retrievedFact.Revision)
	}
	if retrievedFact.CreateRevision != 1 {
		t.Fatalf("create revision should stay 1, got %d", retrievedFact.CreateRevision)
	}
}

func TestRevision(t *testing.T) {
	memoryStore := NewMemoryStore()
	defer memoryStore.Close()

	rev, _ := memoryStore.Revision(testContext)
	if rev != 0 {
		t.Fatalf("expected revision 0, got %d", rev)
	}

	memoryStore.Put(testContext, "/a", []byte("1"))
	memoryStore.Put(testContext, "/b", []byte("2"))

	rev, _ = memoryStore.Revision(testContext)
	if rev != 2 {
		t.Fatalf("expected revision 2, got %d", rev)
	}
}

func TestWatchContextCancellationUnregisters(t *testing.T) {
	memoryStore := NewMemoryStore()
	defer memoryStore.Close()

	watchCtx, watchCancel := context.WithCancel(context.Background())
	eventChannel, err := memoryStore.Watch(watchCtx, "/", WatchOption{Prefix: true})
	if err != nil {
		t.Fatal(err)
	}

	// Verify watcher count is 1.
	memoryStore.eventMutex.Lock()
	watcherCount := len(memoryStore.activeWatchers)
	memoryStore.eventMutex.Unlock()
	if watcherCount != 1 {
		t.Fatalf("expected 1 watcher, got %d", watcherCount)
	}

	// Cancel context and wait briefly for cleanup goroutine.
	watchCancel()
	time.Sleep(50 * time.Millisecond)

	// Channel should be closed.
	_, open := <-eventChannel
	if open {
		t.Fatal("channel should be closed after context cancellation")
	}

	// Watcher should be unregistered.
	memoryStore.eventMutex.Lock()
	watcherCount = len(memoryStore.activeWatchers)
	memoryStore.eventMutex.Unlock()
	if watcherCount != 0 {
		t.Fatalf("expected 0 watchers after cancel, got %d", watcherCount)
	}
}

// TestConcurrentPutGetSafety hammers the store with concurrent reads and writes
// to verify the mutex prevents data corruption under contention.
func TestConcurrentPutGetSafety(t *testing.T) {
	memoryStore := NewMemoryStore()
	defer memoryStore.Close()

	const goroutineCount = 10
	const operationsPerGoroutine = 200

	var waitGroup sync.WaitGroup
	waitGroup.Add(goroutineCount * 2)

	for workerIndex := range goroutineCount {
		key := fmt.Sprintf("/concurrent/%d", workerIndex)

		go func() {
			defer waitGroup.Done()
			for iteration := range operationsPerGoroutine {
				value := fmt.Sprintf("value-%d", iteration)
				memoryStore.Put(testContext, key, []byte(value))
			}
		}()

		go func() {
			defer waitGroup.Done()
			for range operationsPerGoroutine {
				fact, err := memoryStore.Get(testContext, key)
				if err == ErrKeyNotFound {
					continue
				}
				if err != nil {
					t.Errorf("unexpected error from Get: %v", err)
					return
				}
				if len(fact.Value) == 0 {
					t.Error("Got empty value from store")
					return
				}
			}
		}()
	}

	waitGroup.Wait()

	for workerIndex := range goroutineCount {
		key := fmt.Sprintf("/concurrent/%d", workerIndex)
		fact, err := memoryStore.Get(testContext, key)
		if err != nil {
			t.Fatalf("key %s missing after concurrent writes: %v", key, err)
		}
		expectedFinalValue := fmt.Sprintf("value-%d", operationsPerGoroutine-1)
		if string(fact.Value) != expectedFinalValue {
			t.Fatalf("key %s: expected final value %q, got %q", key, expectedFinalValue, string(fact.Value))
		}
	}
}

// TestConcurrentWatchersAndWrites creates multiple watchers and concurrent
// writers to verify no deadlocks or panics under contention.
func TestConcurrentWatchersAndWrites(t *testing.T) {
	memoryStore := NewMemoryStore()
	defer memoryStore.Close()

	const watcherCount = 5
	const writerCount = 5
	const writesPerWriter = 100

	eventChannels := make([]<-chan Event, watcherCount)
	for watcherIndex := range watcherCount {
		channel, err := memoryStore.Watch(testContext, fmt.Sprintf("/multi/%d/", watcherIndex%2), WatchOption{Prefix: true})
		if err != nil {
			t.Fatalf("watch %d failed: %v", watcherIndex, err)
		}
		eventChannels[watcherIndex] = channel
	}

	var writeWaitGroup sync.WaitGroup
	writeWaitGroup.Add(writerCount)
	for writer := range writerCount {
		go func(writerID int) {
			defer writeWaitGroup.Done()
			for iteration := range writesPerWriter {
				bucket := writerID % 2
				key := fmt.Sprintf("/multi/%d/writer-%d-%d", bucket, writerID, iteration)
				memoryStore.Put(testContext, key, []byte("v"))
			}
		}(writer)
	}

	writeWaitGroup.Wait()

	for watcherIndex, channel := range eventChannels {
		drained := 0
		for {
			select {
			case _, open := <-channel:
				if !open {
					t.Fatalf("watcher %d channel closed", watcherIndex)
				}
				drained++
			default:
				goto nextWatcher
			}
		}
	nextWatcher:
		if drained == 0 {
			t.Errorf("watcher %d received 0 events", watcherIndex)
		}
	}
}
