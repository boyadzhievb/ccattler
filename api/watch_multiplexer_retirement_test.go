// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// retirementRaceIterations is how often the retirement race test runs a
// Subscribe concurrently with a retirement (tasks.md 2.3: 1000 times).
const retirementRaceIterations = 1000

// handOpenedStoreWatches is a StateStore whose Watch hands out a channel the
// test feeds and closes itself; every other method is the inner store's.
type handOpenedStoreWatches struct {
	store.StateStore                    // StateStore serves every method but Watch
	mutex            sync.Mutex         // mutex guards openedChannels
	openedChannels   []chan store.Event // openedChannels holds every watch channel, in opening order
}

// Watch opens a test-fed watch channel and records it.
func (watchStore *handOpenedStoreWatches) Watch(context.Context, string, store.WatchOption) (<-chan store.Event, error) {
	watchChannel := make(chan store.Event, 1)
	watchStore.mutex.Lock()
	watchStore.openedChannels = append(watchStore.openedChannels, watchChannel)
	watchStore.mutex.Unlock()
	return watchChannel, nil
}

// openedWatches returns the channels opened so far.
func (watchStore *handOpenedStoreWatches) openedWatches() []chan store.Event {
	watchStore.mutex.Lock()
	defer watchStore.mutex.Unlock()
	return append([]chan store.Event(nil), watchStore.openedChannels...)
}

// storeWatchRetirement is one way the race test makes a store watch report a
// gap, named for failure messages.
type storeWatchRetirement struct {
	name   string                              // name names the cause in failure messages
	retire func(watchChannel chan store.Event) // retire makes watchChannel report the gap
}

// storeWatchRetirements are the causes the race test rotates through: the
// store channel closes, or it delivers EventOverflow or EventCompacted.
var storeWatchRetirements = []storeWatchRetirement{
	{name: "closed channel", retire: func(watchChannel chan store.Event) { close(watchChannel) }},
	{name: "EventOverflow", retire: func(watchChannel chan store.Event) { watchChannel <- store.Event{Type: store.EventOverflow} }},
	{name: "EventCompacted", retire: func(watchChannel chan store.Event) { watchChannel <- store.Event{Type: store.EventCompacted} }},
}

// receiveMultiplexerEvent returns the next event on eventChannel, failing the
// test when none arrives within the bound or the channel closes.
func receiveMultiplexerEvent(t *testing.T, eventChannel <-chan store.Event, description string) store.Event {
	t.Helper()
	select {
	case event, open := <-eventChannel:
		if !open {
			t.Fatalf("%s: the channel closed", description)
		}
		return event
	case <-time.After(streamCloseAfterHeldEventsBound):
		t.Fatalf("%s: no event within the bound", description)
		return store.Event{}
	}
}

// drainUntilClosed reads eventChannel until it closes, failing the test after the bound.
func drainUntilClosed(t *testing.T, eventChannel <-chan store.Event, description string) {
	t.Helper()
	deadline := time.After(streamCloseAfterHeldEventsBound)
	for {
		select {
		case _, open := <-eventChannel:
			if !open {
				return
			}
		case <-deadline:
			t.Fatalf("%s: the channel did not close within the bound", description)
		}
	}
}

// TestWatchMultiplexerSubscribeRacesRetirement: a Subscribe running
// concurrently with a retirement is either ended with the old watcher, or
// joins a fresh store watch and receives its later event; the fresh watcher
// stays registered after the old one's last subscriber leaves (M310 D1).
func TestWatchMultiplexerSubscribeRacesRetirement(t *testing.T) {
	joinedFreshWatcher := 0
	for iteration := range retirementRaceIterations {
		if runSubscribeRetirementRace(t, storeWatchRetirements[iteration%len(storeWatchRetirements)]) {
			joinedFreshWatcher++
		}
		if t.Failed() {
			t.Fatalf("iteration %d failed", iteration)
		}
	}
	t.Logf("%d of %d racing subscribers joined a fresh watcher, the rest were ended with the old one", joinedFreshWatcher, retirementRaceIterations)
}

// runSubscribeRetirementRace runs one Subscribe against one retirement and
// reports whether the racing subscriber joined a fresh watcher; a failure
// names the retirement cause.
func runSubscribeRetirementRace(t *testing.T, retirement storeWatchRetirement) bool {
	defer func() {
		if t.Failed() {
			t.Logf("retirement cause: %s", retirement.name)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), ownershipWatchTimeout)
	defer cancel()
	innerStore := store.NewMemoryStore()
	defer innerStore.Close()
	watchStore := &handOpenedStoreWatches{StateStore: innerStore}
	multiplexer := NewWatchMultiplexer(watchStore)
	oldContext, cancelOld := context.WithCancel(ctx)
	defer cancelOld()
	oldChannel := subscribeOrFail(oldContext, t, multiplexer, types.ScanDesiredServices)
	oldStoreWatch := watchStore.openedWatches()[0]

	racingContext, cancelRacing := context.WithCancel(ctx)
	defer cancelRacing()
	var racingChannel <-chan store.Event
	var racingSubscribeError error
	var raceGroup sync.WaitGroup
	raceGroup.Go(func() { retirement.retire(oldStoreWatch) })
	raceGroup.Go(func() {
		racingChannel, racingSubscribeError = multiplexer.Subscribe(racingContext, types.ScanDesiredServices)
	})
	raceGroup.Wait()
	if racingSubscribeError != nil {
		t.Fatalf("racing subscribe: %v", racingSubscribeError)
	}

	if marker := receiveMultiplexerEvent(t, oldChannel, "old subscriber"); marker.Type != store.EventOverflow {
		t.Fatalf("old subscriber: type %d, want EventOverflow", marker.Type)
	}
	openedWatches := watchStore.openedWatches()
	defer func() {
		for _, freshWatch := range openedWatches[1:] {
			close(freshWatch)
		}
	}()
	if len(openedWatches) == 1 {
		if marker := receiveMultiplexerEvent(t, racingChannel, "racing subscriber on the old watcher"); marker.Type != store.EventOverflow {
			t.Fatalf("racing subscriber joined the retired watcher but got type %d, want EventOverflow", marker.Type)
		}
		return false
	}
	laterFact := store.Fact{Key: laggingSubscriberFactKey(0), Value: []byte("v")}
	openedWatches[1] <- store.Event{Type: store.EventPut, Fact: laterFact}
	if laterEvent := receiveMultiplexerEvent(t, racingChannel, "racing subscriber on the fresh watcher"); laterEvent.Fact.Key != laterFact.Key {
		t.Fatalf("racing subscriber got type %d key %q, want the fresh watcher's put of %q", laterEvent.Type, laterEvent.Fact.Key, laterFact.Key)
	}
	cancelOld()
	drainUntilClosed(t, oldChannel, "old subscriber")
	if activeWatches := multiplexer.ActiveWatchCount(); activeWatches != 1 {
		t.Fatalf("after the old watcher's last subscriber left: %d registered watchers, want the fresh one", activeWatches)
	}
	return true
}
