// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"context"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/store"
)

// overflowMarkerRunnerPrefix is the prefix the marker test's controller watches.
const overflowMarkerRunnerPrefix = "desired/overflow-marker-test/"

// overflowMarkerRunnerRounds is how many marker rounds the test runs (spec:
// two, with an idle interval between them).
const overflowMarkerRunnerRounds = 2

// overflowMarkerRunnerIdleInterval is the idle interval before each marker,
// during which no cycle may run (spec: at least 1 second).
const overflowMarkerRunnerIdleInterval = time.Second

// overflowMarkerRunnerCycleTimeout bounds the wait for a cycle.
const overflowMarkerRunnerCycleTimeout = 5 * time.Second

// overflowMarkerRunnerResyncInterval keeps the runner's forced resync far
// beyond the test, so every cycle after the initial one is the marker's.
const overflowMarkerRunnerResyncInterval = time.Hour

// overflowMarkerCycleBuffer is the capacity of the recorded-cycle channel.
const overflowMarkerCycleBuffer = 16

// markerControlledWatchStore serves every call from the memory store except
// Watch, which returns a channel the test controls: a change committed to
// the store produces no event, and the test sends the markers.
type markerControlledWatchStore struct {
	store.StateStore                   // StateStore serves every call but Watch
	controlledChannel chan store.Event // controlledChannel is what every Watch returns
	watchCallCount    atomic.Int32     // watchCallCount counts Watch calls
}

// Watch records the call and returns the controlled channel.
func (controlledStore *markerControlledWatchStore) Watch(_ context.Context, _ string, _ store.WatchOption) (<-chan store.Event, error) {
	controlledStore.watchCallCount.Add(1)
	return controlledStore.controlledChannel, nil
}

// cycleRecordingController records the fact keys of every Reconcile call.
type cycleRecordingController struct {
	recordedCycles chan []string // recordedCycles receives each cycle's fact keys
}

// Name names the recording controller.
func (recorder *cycleRecordingController) Name() string { return "overflow-marker-recorder" }

// Watch returns the one prefix the test controls.
func (recorder *cycleRecordingController) Watch() []string {
	return []string{overflowMarkerRunnerPrefix}
}

// Reconcile records the keys of the facts the cycle read and proposes nothing.
func (recorder *cycleRecordingController) Reconcile(_ context.Context, facts []store.Fact) ([]Change, error) {
	factKeys := make([]string, 0, len(facts))
	for _, fact := range facts {
		factKeys = append(factKeys, fact.Key)
	}
	recorder.recordedCycles <- factKeys
	return nil, nil
}

// TestRunnerRunsFullCycleOnEveryOverflowMarker: spec fact-store-watches, "A
// trigger-only consumer runs a full cycle on every overflow marker",
// scenario "Controller runner" (M305 D5). A fact is committed with no event
// for it, the watch delivers EventOverflow, and the controller's next cycle
// reads the fact; twice, with an idle interval between, on one watch.
func TestRunnerRunsFullCycleOnEveryOverflowMarker(t *testing.T) {
	memoryStore := store.NewMemoryStore()
	defer memoryStore.Close()
	controlledStore := &markerControlledWatchStore{StateStore: memoryStore, controlledChannel: make(chan store.Event, 1)}
	recorder := &cycleRecordingController{recordedCycles: make(chan []string, overflowMarkerCycleBuffer)}
	controllerRunner := NewRunner(controlledStore, recorder)
	controllerRunner.SetResyncInterval(overflowMarkerRunnerResyncInterval)
	ctx, cancel := context.WithCancel(context.Background())
	runnerDone := make(chan struct{})
	go func() {
		defer close(runnerDone)
		_ = controllerRunner.Run(ctx)
	}()
	defer func() { cancel(); <-runnerDone }()
	if _, received := receiveRecordedCycle(recorder.recordedCycles, overflowMarkerRunnerCycleTimeout); !received {
		t.Fatalf("no initial cycle within %s", overflowMarkerRunnerCycleTimeout)
	}
	for roundIndex := range overflowMarkerRunnerRounds {
		missedKey := overflowMarkerRunnerPrefix + "missed-" + strconv.Itoa(roundIndex)
		if _, putError := memoryStore.Put(ctx, missedKey, []byte("committed without an event")); putError != nil {
			t.Fatal(putError)
		}
		if strayCycle, ran := receiveRecordedCycle(recorder.recordedCycles, overflowMarkerRunnerIdleInterval); ran {
			t.Fatalf("round %d: a cycle ran before the marker (facts %v); only the marker may trigger it", roundIndex, strayCycle)
		}
		controlledStore.controlledChannel <- store.Event{Type: store.EventOverflow}
		markerCycle, ran := receiveRecordedCycle(recorder.recordedCycles, overflowMarkerRunnerCycleTimeout)
		if !ran {
			t.Fatalf("round %d: no cycle within %s after EventOverflow", roundIndex, overflowMarkerRunnerCycleTimeout)
		}
		if !slices.Contains(markerCycle, missedKey) {
			t.Fatalf("round %d: the marker's cycle read %v, want it to include %s", roundIndex, markerCycle, missedKey)
		}
	}
	if watchCalls := controlledStore.watchCallCount.Load(); watchCalls != 1 {
		t.Errorf("the runner opened %d watches, want 1: it must keep its watch after a marker", watchCalls)
	}
}

// receiveRecordedCycle returns the next recorded cycle, or false when none
// arrives within timeout.
func receiveRecordedCycle(recordedCycles <-chan []string, timeout time.Duration) ([]string, bool) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case factKeys := <-recordedCycles:
		return factKeys, true
	case <-timer.C:
		return nil, false
	}
}
