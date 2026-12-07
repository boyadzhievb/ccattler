// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// Package api implements the CCattler HTTP API server.
package api

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/store"
)

// defaultWatchSubscriberBuffer is the channel buffer size for each watch
// subscriber. A subscriber whose buffer is full misses events and is told so
// with a missed-events signal (watchSubscriber), so this should be
// large enough to absorb short bursts.
const defaultWatchSubscriberBuffer = 64

// WatchMultiplexer shares store watch connections across multiple API
// subscribers watching the same prefix. Instead of each SSE client opening
// its own store.Watch (which maps 1:1 to an etcd watch), the multiplexer
// opens one watch per unique prefix and fans events out to all subscribers.
// This reduces etcd watch load as API replicas scale horizontally.
type WatchMultiplexer struct {
	// factStore is the backing state store for creating watches.
	factStore store.StateStore
	// sharedWatchers maps watch prefix → shared watcher instance.
	sharedWatchers map[string]*sharedPrefixWatcher
	mutex          sync.Mutex
}

// NewWatchMultiplexer creates a multiplexer backed by the given store.
func NewWatchMultiplexer(factStore store.StateStore) *WatchMultiplexer {
	return &WatchMultiplexer{
		factStore:      factStore,
		sharedWatchers: make(map[string]*sharedPrefixWatcher),
	}
}

// Subscribe returns an event channel for the given prefix. If another
// subscriber is already watching the same prefix, events are shared from
// a single underlying store watch. The returned channel is closed when
// the provided context is cancelled. A subscriber that does not consume
// the channel misses events and then receives a store.EventOverflow event.
func (multiplexer *WatchMultiplexer) Subscribe(ctx context.Context, prefix string) (<-chan store.Event, error) {
	multiplexer.mutex.Lock()

	shared, exists := multiplexer.sharedWatchers[prefix]
	if !exists {
		var startError error
		shared, startError = multiplexer.createSharedWatcher(prefix)
		if startError != nil {
			multiplexer.mutex.Unlock()
			return nil, startError
		}
		multiplexer.sharedWatchers[prefix] = shared
	}

	subscriberChannel := make(chan store.Event, defaultWatchSubscriberBuffer)
	subscriptionID := shared.addSubscriber(subscriberChannel)
	multiplexer.mutex.Unlock()

	go func() {
		<-ctx.Done()
		shared.removeSubscriber(subscriptionID)
		close(subscriberChannel)

		multiplexer.mutex.Lock()
		if shared.subscriberCount() == 0 {
			shared.stop()
			delete(multiplexer.sharedWatchers, prefix)
		}
		multiplexer.mutex.Unlock()
	}()

	return subscriberChannel, nil
}

// ActiveWatchCount returns the number of unique prefixes with active shared watches.
func (multiplexer *WatchMultiplexer) ActiveWatchCount() int {
	multiplexer.mutex.Lock()
	defer multiplexer.mutex.Unlock()
	return len(multiplexer.sharedWatchers)
}

// createSharedWatcher opens a store watch for the prefix and starts a
// fan-out goroutine. Must be called with multiplexer.mutex held.
func (multiplexer *WatchMultiplexer) createSharedWatcher(prefix string) (*sharedPrefixWatcher, error) {
	watchContext, cancelWatch := context.WithCancel(context.Background())

	storeChannel, watchError := multiplexer.factStore.Watch(watchContext, prefix, store.WatchOption{Prefix: true})
	if watchError != nil {
		cancelWatch()
		return nil, watchError
	}

	shared := &sharedPrefixWatcher{
		prefix:      prefix,
		subscribers: make(map[int64]*watchSubscriber),
		cancelWatch: cancelWatch,
	}

	go shared.fanOutEvents(storeChannel)

	return shared, nil
}

// sharedPrefixWatcher holds a single store watch and fans events to multiple
// subscriber channels. When the last subscriber disconnects, the underlying
// store watch is cancelled by the multiplexer.
type sharedPrefixWatcher struct {
	// prefix is the watched key prefix.
	prefix string
	// subscribers maps subscription ID → subscriber.
	subscribers map[int64]*watchSubscriber
	// nextSubscriberID is the monotonically increasing subscription counter.
	nextSubscriberID atomic.Int64
	// cancelWatch cancels the underlying store watch context.
	cancelWatch context.CancelFunc
	mutex       sync.RWMutex
}

// addSubscriber registers a new subscriber channel and returns its ID.
func (shared *sharedPrefixWatcher) addSubscriber(eventChannel chan store.Event) int64 {
	subscriberID := shared.nextSubscriberID.Add(1)
	shared.mutex.Lock()
	shared.subscribers[subscriberID] = &watchSubscriber{eventChannel: eventChannel}
	shared.mutex.Unlock()
	return subscriberID
}

// removeSubscriber removes a subscriber by ID.
func (shared *sharedPrefixWatcher) removeSubscriber(subscriberID int64) {
	shared.mutex.Lock()
	delete(shared.subscribers, subscriberID)
	shared.mutex.Unlock()
}

// subscriberCount returns the number of active subscribers.
func (shared *sharedPrefixWatcher) subscriberCount() int {
	shared.mutex.RLock()
	defer shared.mutex.RUnlock()
	return len(shared.subscribers)
}

// stop cancels the underlying store watch.
func (shared *sharedPrefixWatcher) stop() {
	shared.cancelWatch()
}

// watchSubscriber is one subscriber of a shared prefix watch.
type watchSubscriber struct {
	// eventChannel receives the subscriber's events.
	eventChannel chan store.Event
	// missedEvents is set when an event was dropped for a full eventChannel
	// and cleared once the missed-events signal was sent. Only the fan-out
	// goroutine reads or writes it.
	missedEvents bool
}

// missedEventsSignal is the event a subscriber receives after it missed
// events; consumers treat it as the store's own overflow (resync or end).
var missedEventsSignal = store.Event{Type: store.EventOverflow}

// deliverEvent sends event to the subscriber without blocking. After a
// dropped event the subscriber first gets missedEventsSignal, so it never
// receives later events without learning that some were lost (M230).
func (subscriber *watchSubscriber) deliverEvent(event store.Event, prefix string) {
	if subscriber.missedEvents {
		select {
		case subscriber.eventChannel <- missedEventsSignal:
			subscriber.missedEvents = false
		default:
			return // still full: this event is missed too, the signal is still owed
		}
	}
	select {
	case subscriber.eventChannel <- event:
	default:
		subscriber.missedEvents = true
		logging.Default().Warn("watch subscriber channel full, dropping event", "prefix", prefix, "key", event.Fact.Key)
	}
}

// fanOutEvents reads from the store watch channel and distributes each event
// to all subscriber channels (deliverEvent: a full channel misses the event
// and is told so before its next one).
func (shared *sharedPrefixWatcher) fanOutEvents(storeChannel <-chan store.Event) {
	for event := range storeChannel {
		shared.mutex.RLock()
		for _, subscriber := range shared.subscribers {
			subscriber.deliverEvent(event, shared.prefix)
		}
		shared.mutex.RUnlock()
	}
}
