// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"context"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// projectorReplayChannelSize is the small watch channel of the replay test.
const projectorReplayChannelSize = 4

// projectorReplayTimeout bounds each wait of the replay test; it covers the
// projector's reconnect backoff.
const projectorReplayTimeout = 3 * watchReconnectBackoff

// projectorReplayEventLogSize is the event log capacity of the replay test.
const projectorReplayEventLogSize = 100

// projectorReplayPollInterval is how often a wait re-checks its condition.
const projectorReplayPollInterval = 10 * time.Millisecond

// recordedWatch is one Watch call a watchGateStore saw.
type recordedWatch struct {
	options store.WatchOption // options are the call's watch options
	ctx     context.Context   // ctx is the context the caller passed
}

// watchGateStore records every Watch call and its context. The first watch
// can be closed by the test; a watch from a past revision waits for the
// gate, so the test can write history before the replay is taken.
type watchGateStore struct {
	store.StateStore                    // StateStore serves every call
	mutex            sync.Mutex         // mutex guards the fields below
	watches          []recordedWatch    // watches are the Watch calls so far
	closeFirstWatch  context.CancelFunc // closeFirstWatch ends the first watch's store channel
	replayGate       chan struct{}      // replayGate is closed to let watches from a past revision through
}

// Watch records the call; it closes over the first watch so the test can end
// it, and holds a watch from a past revision until replayGate is closed.
func (gateStore *watchGateStore) Watch(ctx context.Context, key string, options store.WatchOption) (<-chan store.Event, error) {
	gateStore.mutex.Lock()
	gateStore.watches = append(gateStore.watches, recordedWatch{options: options, ctx: ctx})
	innerContext := ctx
	if len(gateStore.watches) == 1 {
		innerContext, gateStore.closeFirstWatch = context.WithCancel(ctx)
	}
	gateStore.mutex.Unlock()
	if options.StartRevision > 0 {
		select {
		case <-gateStore.replayGate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return gateStore.StateStore.Watch(innerContext, key, options)
}

// recordedWatches returns the Watch calls so far.
func (gateStore *watchGateStore) recordedWatches() []recordedWatch {
	gateStore.mutex.Lock()
	defer gateStore.mutex.Unlock()
	return append([]recordedWatch(nil), gateStore.watches...)
}

// waitForConditionWithin polls check until it holds, failing the test with
// description after timeout.
func waitForConditionWithin(t *testing.T, timeout time.Duration, description string, check func() bool) {
	t.Helper()
	deadline := time.After(timeout)
	pollTicker := time.NewTicker(projectorReplayPollInterval)
	defer pollTicker.Stop()
	for !check() {
		select {
		case <-deadline:
			t.Fatalf("timed out after %s waiting for %s", timeout, description)
		case <-pollTicker.C:
		}
	}
}

// waitForProjectorCondition polls check until it holds, failing the test with
// description after projectorReplayTimeout.
func waitForProjectorCondition(t *testing.T, description string, check func() bool) {
	t.Helper()
	waitForConditionWithin(t, projectorReplayTimeout, description, check)
}

// receiveMergedKey reads mergedChannel until an event for key arrives,
// failing the test after projectorReplayTimeout.
func receiveMergedKey(t *testing.T, mergedChannel <-chan store.Event, key string) {
	t.Helper()
	deadline := time.After(projectorReplayTimeout)
	for {
		select {
		case event := <-mergedChannel:
			if event.Fact.Key == key {
				return
			}
		case <-deadline:
			t.Fatalf("timed out after %s waiting for %s on the merged channel", projectorReplayTimeout, key)
		}
	}
}

// TestEventProjectorResyncsWhenReplayOverflows: spec fact-store-watches,
// "Event projector gets the marker as the first event of a re-opened watch"
// (M298 D4, D5). The re-opened watch's replay does not fit its channel: the
// projector resyncs, cancels that watch and follows a fact written afterwards.
func TestEventProjectorResyncsWhenReplayOverflows(t *testing.T) {
	memoryStore := store.NewMemoryStore()
	defer memoryStore.Close()
	memoryStore.SetWatchChannelBufferSize(projectorReplayChannelSize)
	gateStore := &watchGateStore{StateStore: memoryStore, replayGate: make(chan struct{})}
	eventLog := types.NewEventLog(memoryStore, projectorReplayEventLogSize)
	projector := NewEventProjector(gateStore, eventLog)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	watchPrefix := types.PrefixObserved + "/instance/"
	mergedChannel := make(chan store.Event, defaultMergedEventBuffer)
	go projector.watchPrefixWithReconnect(ctx, watchPrefix, mergedChannel)

	waitForProjectorCondition(t, "the first watch", func() bool { return len(gateStore.recordedWatches()) == 1 })
	firstKey := types.KeyObservedInstanceState("before")
	_, _ = memoryStore.Put(ctx, firstKey, []byte(types.InstanceRunning))
	receiveMergedKey(t, mergedChannel, firstKey)
	gateStore.mutex.Lock()
	gateStore.closeFirstWatch()
	gateStore.mutex.Unlock()
	waitForProjectorCondition(t, "the re-opened watch from a past revision", func() bool {
		watches := gateStore.recordedWatches()
		return len(watches) == 2 && watches[1].options.StartRevision > 0
	})
	for writeIndex := range projectorReplayChannelSize + 1 {
		_, _ = memoryStore.Put(ctx, types.KeyObservedInstanceState("missed-"+strconv.Itoa(writeIndex)), []byte(types.InstanceRunning))
	}
	close(gateStore.replayGate)

	waitForProjectorCondition(t, "the projector's resync after the overflowed replay", func() bool {
		resyncEvents, _ := eventLog.Query(ctx, "projector.resync", 10)
		return len(resyncEvents) == 1
	})
	waitForProjectorCondition(t, "the overflowed watch's context cancelled", func() bool {
		return gateStore.recordedWatches()[1].ctx.Err() != nil
	})
	waitForProjectorCondition(t, "a new watch after the resync", func() bool { return len(gateStore.recordedWatches()) == 3 })
	afterKey := types.KeyObservedInstanceState("after")
	_, _ = memoryStore.Put(ctx, afterKey, []byte(types.InstanceRunning))
	receiveMergedKey(t, mergedChannel, afterKey)
}
