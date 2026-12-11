// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package security

import (
	"context"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// keyringMarkerRounds is how many marker rounds the test runs (spec
// fact-store-watches: two, with an idle interval between them).
const keyringMarkerRounds = 2

// keyringMarkerFirstNewKEKVersion is the KEK version the first round adds;
// the keyring starts with version 1.
const keyringMarkerFirstNewKEKVersion = 2

// keyringMarkerIdleInterval is the idle interval before each marker, during
// which the codec must not see the missed change (spec: at least 1 second).
// keyringRefreshFallbackInterval (60 s) is far beyond the test's waits.
const keyringMarkerIdleInterval = time.Second

// keyringMarkerActionTimeout bounds the wait for a refresh after a marker.
const keyringMarkerActionTimeout = 5 * time.Second

// keyringMarkerPollInterval is how often a wait re-checks its condition.
const keyringMarkerPollInterval = 10 * time.Millisecond

// markerControlledKeyringStore serves every call from the memory store except
// Watch, which returns a channel the test controls, so a keyring change
// produces no event. It counts reads of keyring/legacy, the last read of a
// keyring refresh, so the test knows when a refresh has read the store.
type markerControlledKeyringStore struct {
	store.StateStore                   // StateStore serves every call but Watch
	controlledChannel chan store.Event // controlledChannel is what every Watch returns
	watchCallCount    atomic.Int32     // watchCallCount counts Watch calls
	legacyStateReads  atomic.Int32     // legacyStateReads counts completed reads of keyring/legacy
}

// Watch records the call and returns the controlled channel.
func (controlledStore *markerControlledKeyringStore) Watch(_ context.Context, _ string, _ store.WatchOption) (<-chan store.Event, error) {
	controlledStore.watchCallCount.Add(1)
	return controlledStore.controlledChannel, nil
}

// Get reads from the memory store and counts completed reads of keyring/legacy.
func (controlledStore *markerControlledKeyringStore) Get(ctx context.Context, key string) (*store.Fact, error) {
	fact, getError := controlledStore.StateStore.Get(ctx, key)
	if key == types.KeyKeyringLegacy {
		controlledStore.legacyStateReads.Add(1)
	}
	return fact, getError
}

// waitForKeyringCondition polls condition until it holds or timeout passes,
// and reports whether it held.
func waitForKeyringCondition(timeout time.Duration, condition func() bool) bool {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	pollTicker := time.NewTicker(keyringMarkerPollInterval)
	defer pollTicker.Stop()
	for !condition() {
		select {
		case <-deadline.C:
			return condition()
		case <-pollTicker.C:
		}
	}
	return true
}

// TestKeyringWatchRefreshesOnOverflowMarker: spec fact-store-watches, "A
// trigger-only consumer runs a full cycle on every overflow marker",
// scenario "Keyring codec" (M305 D5). A new active KEK is committed with no
// event for it, the keyring watch delivers EventOverflow, and the codec's
// refresh makes it the active KEK; twice, with an idle interval between, on
// one watch.
func TestKeyringWatchRefreshesOnOverflowMarker(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	memoryStore := store.NewMemoryStore()
	defer memoryStore.Close()
	controlledStore := &markerControlledKeyringStore{StateStore: memoryStore, controlledChannel: make(chan store.Event, 1)}
	keyringCodec, codecError := NewKeyringEnvelopeCodec(ctx, controlledStore, newTestKeyProvider(t), nil)
	if codecError != nil {
		t.Fatal(codecError)
	}
	readsBeforeWatch := controlledStore.legacyStateReads.Load()
	watchDone := make(chan error, 1)
	go func() { watchDone <- keyringCodec.RunKeyringWatch(ctx) }()
	defer func() {
		cancel()
		if watchError := <-watchDone; watchError != nil {
			t.Errorf("RunKeyringWatch: %v", watchError)
		}
	}()
	// The refresh after subscribing has read the store once it read keyring/legacy.
	if !waitForKeyringCondition(keyringMarkerActionTimeout, func() bool { return controlledStore.legacyStateReads.Load() > readsBeforeWatch }) {
		t.Fatalf("RunKeyringWatch did not refresh after subscribing within %s", keyringMarkerActionTimeout)
	}
	activeVersion := func() int { return keyringCodec.currentSnapshot().activeKEKVersion }
	for roundIndex := range keyringMarkerRounds {
		newVersion := keyringMarkerFirstNewKEKVersion + roundIndex
		previousVersion := activeVersion()
		commitActiveKEKWithoutEvent(t, ctx, memoryStore, keyringCodec, newVersion)
		if waitForKeyringCondition(keyringMarkerIdleInterval, func() bool { return activeVersion() == newVersion }) {
			t.Fatalf("round %d: KEK %d became active before the marker; only the marker may trigger the refresh", roundIndex, newVersion)
		}
		controlledStore.controlledChannel <- store.Event{Type: store.EventOverflow}
		if !waitForKeyringCondition(keyringMarkerActionTimeout, func() bool { return activeVersion() == newVersion }) {
			t.Fatalf("round %d: active KEK %d within %s after EventOverflow (was %d), want %d",
				roundIndex, activeVersion(), keyringMarkerActionTimeout, previousVersion, newVersion)
		}
	}
	if watchCalls := controlledStore.watchCallCount.Load(); watchCalls != 1 {
		t.Errorf("the codec opened %d keyring watches, want 1", watchCalls)
	}
}

// commitActiveKEKWithoutEvent writes KEK kekVersion, its state and
// keyring/active directly to the memory store, so no watch event reports it.
func commitActiveKEKWithoutEvent(t *testing.T, ctx context.Context, memoryStore store.StateStore, keyringCodec *KeyringEnvelopeCodec, kekVersion int) {
	t.Helper()
	wrappedKEK, wrapError := keyringCodec.CreateWrappedKEK(ctx)
	if wrapError != nil {
		t.Fatal(wrapError)
	}
	keyringWrites := []store.Op{
		{Type: store.OpPut, Key: types.KeyKeyringKEK(kekVersion), Value: wrappedKEK},
		{Type: store.OpPut, Key: types.KeyKeyringKEKState(kekVersion), Value: []byte(KEKVersionActive)},
		{Type: store.OpPut, Key: types.KeyKeyringActive, Value: []byte(strconv.Itoa(kekVersion))},
	}
	if _, transactionError := memoryStore.Transaction(ctx, nil, keyringWrites, nil); transactionError != nil {
		t.Fatal(transactionError)
	}
}
