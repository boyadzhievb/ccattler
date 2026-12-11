// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// overflowMarkerRounds is how many marker rounds the trigger-only tests run
// (spec fact-store-watches: two, with an idle interval between them).
const overflowMarkerRounds = 2

// overflowMarkerIdleInterval is the idle interval before each marker, during
// which the consumer must not act on the missed change (spec: at least 1 s).
const overflowMarkerIdleInterval = time.Second

// overflowMarkerActionTimeout bounds the wait for the consumer to act after a marker.
const overflowMarkerActionTimeout = 5 * time.Second

// overflowMarkerPollInterval is how often a wait re-checks its condition.
const overflowMarkerPollInterval = 10 * time.Millisecond

// overflowMarkerAgentInterval keeps the agent's periodic cycle far beyond the
// test, so a cycle after the initial one can only be the marker's.
const overflowMarkerAgentInterval = time.Hour

// markerControlledWatchStore serves every call from the memory store except
// Watch, which returns a channel the test controls per watched key: a change
// committed to the store produces no event, and the test sends the markers.
type markerControlledWatchStore struct {
	store.StateStore                               // StateStore serves every call but Watch
	controlledChannels map[string]chan store.Event // controlledChannels holds the channel Watch returns per key
	watchCallCount     atomic.Int32                // watchCallCount counts Watch calls
}

// newMarkerControlledWatchStore wraps memoryStore with one controlled channel
// per watched key.
func newMarkerControlledWatchStore(memoryStore store.StateStore, watchedKeys ...string) *markerControlledWatchStore {
	controlledChannels := make(map[string]chan store.Event, len(watchedKeys))
	for _, watchedKey := range watchedKeys {
		controlledChannels[watchedKey] = make(chan store.Event, 1)
	}
	return &markerControlledWatchStore{StateStore: memoryStore, controlledChannels: controlledChannels}
}

// Watch records the call and returns the key's controlled channel; a key the
// test did not set up is an error.
func (controlledStore *markerControlledWatchStore) Watch(_ context.Context, key string, _ store.WatchOption) (<-chan store.Event, error) {
	controlledStore.watchCallCount.Add(1)
	controlledChannel, isControlled := controlledStore.controlledChannels[key]
	if !isControlled {
		return nil, errors.New("watch of an uncontrolled key " + key)
	}
	return controlledChannel, nil
}

// waitForAgentTestCondition polls condition until it holds or timeout passes,
// and reports whether it held.
func waitForAgentTestCondition(timeout time.Duration, condition func() bool) bool {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	pollTicker := time.NewTicker(overflowMarkerPollInterval)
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

// TestAgentRunsFullCycleOnEveryOverflowMarker: spec fact-store-watches, "A
// trigger-only consumer runs a full cycle on every overflow marker",
// scenario "Node agent" (M305 D5). A placement for the node is committed with
// no event for it, the placement watch delivers EventOverflow, and the
// agent's next cycle starts the placed instance; twice, with an idle interval
// between, on one watch.
func TestAgentRunsFullCycleOnEveryOverflowMarker(t *testing.T) {
	const nodeID = "node-1"
	memoryStore := store.NewMemoryStore()
	defer memoryStore.Close()
	placementPrefix := types.ScanPlacementsForNode(nodeID)
	controlledStore := newMarkerControlledWatchStore(memoryStore, placementPrefix)
	simulatorRuntime := runtime.NewSimulatorRuntime()
	ctx, cancel := context.WithCancel(context.Background())
	nodeAgent := New(nodeID, controlledStore, simulatorRuntime)
	nodeAgent.SetInterval(overflowMarkerAgentInterval)
	if _, putError := memoryStore.Put(ctx, types.KeyDesiredServiceImage("web"), []byte("nginx:1.28")); putError != nil {
		t.Fatal(putError)
	}
	agentDone := make(chan struct{})
	go func() {
		defer close(agentDone)
		_ = nodeAgent.Run(ctx)
	}()
	defer func() { cancel(); <-agentDone }()
	// The initial cycle runs before the placement watch is opened.
	if !waitForAgentTestCondition(overflowMarkerActionTimeout, func() bool { return controlledStore.watchCallCount.Load() == 1 }) {
		t.Fatalf("the agent did not open its placement watch within %s", overflowMarkerActionTimeout)
	}
	isStarted := func(instanceID string) bool {
		status, statusError := simulatorRuntime.Status(ctx, instanceID)
		return statusError == nil && status.Running
	}
	for roundIndex := range overflowMarkerRounds {
		instanceID := "web-missed-" + strconv.Itoa(roundIndex)
		if writeError := types.WriteInstance(ctx, memoryStore, types.Instance{ID: instanceID, Service: "web", State: types.InstancePending}); writeError != nil {
			t.Fatal(writeError)
		}
		if _, writeError := types.WritePlacement(ctx, memoryStore, types.Placement{InstanceID: instanceID, NodeID: nodeID}); writeError != nil {
			t.Fatal(writeError)
		}
		if waitForAgentTestCondition(overflowMarkerIdleInterval, func() bool { return isStarted(instanceID) }) {
			t.Fatalf("round %d: %s started before the marker; only the marker may trigger the cycle", roundIndex, instanceID)
		}
		controlledStore.controlledChannels[placementPrefix] <- store.Event{Type: store.EventOverflow}
		if !waitForAgentTestCondition(overflowMarkerActionTimeout, func() bool { return isStarted(instanceID) }) {
			t.Fatalf("round %d: the agent did not start %s within %s after EventOverflow", roundIndex, instanceID, overflowMarkerActionTimeout)
		}
	}
	if watchCalls := controlledStore.watchCallCount.Load(); watchCalls != 1 {
		t.Errorf("the agent opened %d placement watches, want 1: it must keep its watch after a marker", watchCalls)
	}
}

// overflowMarkerGateNames are the gates whose TLS facts the gate key syncer
// test commits, one per marker round.
var overflowMarkerGateNames = [overflowMarkerRounds]string{"shop", "billing"}

// overflowMarkerSyncTimeout bounds the wait for the sync a marker triggers:
// the change debounce plus a margin, far below gateKeyFallbackFetchInterval.
const overflowMarkerSyncTimeout = gateKeyChangeDebounce + overflowMarkerActionTimeout

// overflowMarkerCycleBufferForGates is the capacity of the recorded-delivery
// channel, so the fetcher never blocks the syncer.
const overflowMarkerCycleBufferForGates = 16

// storeBackedGateKeyFetcher answers each fetch from the memory store's current
// gate TLS facts, as the API's delivery does: a gate is delivered when its
// derived tls/cert fact exists. It records the gate names of every delivery.
type storeBackedGateKeyFetcher struct {
	factStore      store.StateStore                // factStore holds the gate TLS facts
	issuedPairs    map[string]DeliveredGateKeyPair // issuedPairs holds a valid pair per gate name
	deliveredGates chan []string                   // deliveredGates receives each delivery's gate names
}

// FetchGateKeys delivers the pair of every gate whose tls/cert fact exists now.
func (fetcher *storeBackedGateKeyFetcher) FetchGateKeys(ctx context.Context) (*GateKeyDelivery, error) {
	delivery := &GateKeyDelivery{}
	var gateNames []string
	for _, gateName := range overflowMarkerGateNames {
		if _, getError := fetcher.factStore.Get(ctx, types.KeyDerivedRouteTLSCert(gateName)); getError != nil {
			continue
		}
		delivery.Gates = append(delivery.Gates, fetcher.issuedPairs[gateName])
		gateNames = append(gateNames, gateName)
	}
	fetcher.deliveredGates <- gateNames
	return delivery, nil
}

// receiveDeliveredGates returns the next delivery's gate names, or false when
// no fetch happens within timeout.
func receiveDeliveredGates(deliveredGates <-chan []string, timeout time.Duration) ([]string, bool) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case gateNames := <-deliveredGates:
		return gateNames, true
	case <-timer.C:
		return nil, false
	}
}

// TestGateKeySyncerSyncsOnOverflowMarker: spec fact-store-watches, "A
// trigger-only consumer runs a full cycle on every overflow marker",
// scenario "Gate key syncer" (M305 D5, task 2.10). After the syncer's first
// sync, a gate's TLS fact is committed with no event for it and a route watch
// delivers EventOverflow; the sync the marker triggers delivers that gate
// within seconds, not after the 5-minute fallback. Twice, with an idle
// interval between, once on each route watch.
func TestGateKeySyncerSyncsOnOverflowMarker(t *testing.T) {
	memoryStore := store.NewMemoryStore()
	defer memoryStore.Close()
	controlledStore := newMarkerControlledWatchStore(memoryStore, types.ScanDesiredRoutes, types.ScanDerivedRoutes)
	fetcher := &storeBackedGateKeyFetcher{
		factStore:      memoryStore,
		issuedPairs:    make(map[string]DeliveredGateKeyPair, len(overflowMarkerGateNames)),
		deliveredGates: make(chan []string, overflowMarkerCycleBufferForGates),
	}
	for _, gateName := range overflowMarkerGateNames {
		fetcher.issuedPairs[gateName] = issueTestGateKeyPair(t, gateName, gateName+".example.com")
	}
	ctx, cancel := context.WithCancel(context.Background())
	syncerDone := make(chan struct{})
	go func() {
		defer close(syncerDone)
		NewGateKeySyncer("node-1", controlledStore, fetcher, NewGateKeyCache(t.TempDir())).Run(ctx)
	}()
	defer func() { cancel(); <-syncerDone }()
	if firstDelivery, fetched := receiveDeliveredGates(fetcher.deliveredGates, overflowMarkerActionTimeout); !fetched || len(firstDelivery) != 0 {
		t.Fatalf("first sync: fetched %v, gates %v; want one sync with no gate", fetched, firstDelivery)
	}
	markerWatchKeys := [overflowMarkerRounds]string{types.ScanDesiredRoutes, types.ScanDerivedRoutes}
	for roundIndex, gateName := range overflowMarkerGateNames {
		if _, putError := memoryStore.Put(ctx, types.KeyDerivedRouteTLSCert(gateName), []byte("issued")); putError != nil {
			t.Fatal(putError)
		}
		if strayDelivery, fetched := receiveDeliveredGates(fetcher.deliveredGates, overflowMarkerIdleInterval); fetched {
			t.Fatalf("round %d: a sync ran before the marker (gates %v); only the marker may trigger it", roundIndex, strayDelivery)
		}
		controlledStore.controlledChannels[markerWatchKeys[roundIndex]] <- store.Event{Type: store.EventOverflow}
		markerDelivery, fetched := receiveDeliveredGates(fetcher.deliveredGates, overflowMarkerSyncTimeout)
		if !fetched {
			t.Fatalf("round %d: no sync within %s after EventOverflow on %s (fallback fetch: %s)",
				roundIndex, overflowMarkerSyncTimeout, markerWatchKeys[roundIndex], gateKeyFallbackFetchInterval)
		}
		if !slices.Contains(markerDelivery, gateName) {
			t.Fatalf("round %d: the marker's sync delivered %v, want it to include %s", roundIndex, markerDelivery, gateName)
		}
	}
	if watchCalls := controlledStore.watchCallCount.Load(); watchCalls != int32(len(markerWatchKeys)) {
		t.Errorf("the syncer opened %d route watches, want %d: it must keep its watches after a marker", watchCalls, len(markerWatchKeys))
	}
}
