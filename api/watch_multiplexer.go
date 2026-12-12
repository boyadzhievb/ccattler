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
// the provided context is cancelled. A subscriber that falls behind gets
// the events it holds, then one store.EventOverflow, then nothing more
// (M310 D1): its consumer ends its stream on the marker.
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

	subscriberChannel := make(chan store.Event, store.WatchChannelCapacity)
	subscriptionID, laggedSignal := shared.addSubscriber(subscriberChannel)
	multiplexer.mutex.Unlock()

	go func() {
		awaitSubscriptionEnd(ctx, subscriberChannel, laggedSignal)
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

// awaitSubscriptionEnd waits until ctx ends. When the fan-out ends the
// subscriber first (laggedSignal closed), it sends the one EventOverflow
// after the held events, blocking but also on ctx; the fan-out never sends
// after laggedSignal, so this goroutine is then the channel's only sender.
func awaitSubscriptionEnd(ctx context.Context, subscriberChannel chan<- store.Event, laggedSignal <-chan struct{}) {
	select {
	case <-ctx.Done():
		return
	case <-laggedSignal:
	}
	select {
	case subscriberChannel <- store.Event{Type: store.EventOverflow}:
	case <-ctx.Done():
		return
	}
	<-ctx.Done()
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

// addSubscriber registers a new subscriber channel and returns its ID and
// the signal the fan-out closes when it ends the subscriber.
func (shared *sharedPrefixWatcher) addSubscriber(eventChannel chan store.Event) (int64, <-chan struct{}) {
	subscriberID := shared.nextSubscriberID.Add(1)
	laggedSignal := make(chan struct{})
	shared.mutex.Lock()
	shared.subscribers[subscriberID] = &watchSubscriber{eventChannel: eventChannel, laggedSignal: laggedSignal}
	shared.mutex.Unlock()
	return subscriberID, laggedSignal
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
	// eventChannel receives the subscriber's events; the fan-out sends only
	// until it closes laggedSignal, the subscriber's goroutine only after.
	eventChannel chan store.Event
	// laggedSignal is closed by the fan-out when it ends the subscriber.
	laggedSignal chan struct{}
	// ended is set when the fan-out ended the subscriber; it is never offered
	// another event. Only the fan-out goroutine reads or writes it.
	ended bool
}

// offerEvent sends event to the subscriber without blocking and reports
// whether it went in. Only the fan-out goroutine calls it.
func (subscriber *watchSubscriber) offerEvent(event store.Event) bool {
	select {
	case subscriber.eventChannel <- event:
		return true
	default:
		return false
	}
}

// endSubscription marks the subscriber ended and closes its laggedSignal, so
// its goroutine sends the one EventOverflow (M310 D1). Only the fan-out
// goroutine calls it; a second call does nothing.
func (subscriber *watchSubscriber) endSubscription() {
	if subscriber.ended {
		return
	}
	subscriber.ended = true
	close(subscriber.laggedSignal)
}

// fanOutEvents reads from the store watch channel and offers each event to
// every subscriber that is not ended. The first event a subscriber's full
// channel cannot take ends that subscriber (endSubscription); the others are
// not affected.
func (shared *sharedPrefixWatcher) fanOutEvents(storeChannel <-chan store.Event) {
	for event := range storeChannel {
		shared.mutex.RLock()
		for _, subscriber := range shared.subscribers {
			if subscriber.ended || subscriber.offerEvent(event) {
				continue
			}
			subscriber.endSubscription()
			logging.Default().Info("watch subscriber fell behind, ending its stream", "prefix", shared.prefix, "key", event.Fact.Key)
		}
		shared.mutex.RUnlock()
	}
}
