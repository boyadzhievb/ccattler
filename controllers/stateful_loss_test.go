// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// seedLossService stores a one-instance service and its failed instance, as the controllers leave them.
func seedLossService(t *testing.T, factStore store.StateStore, stateful bool, instanceID string) {
	t.Helper()
	facts := map[string]string{
		types.KeyEffectiveServiceInstances("db"):    "1",
		types.KeyDesiredServiceImage("db"):          "postgres:16",
		types.KeyObservedInstance(instanceID):       "",
		types.KeyObservedInstanceService("db-0"):    "db",
		types.KeyObservedInstanceState("db-0"):      string(types.InstanceFailed),
		types.KeyDerivedInstanceIncarnation("db-0"): "1",
	}
	if stateful {
		facts[types.KeyEffectiveServiceStateful("db")] = "true"
		facts[types.KeyObservedInstanceOrdinal("db-0")] = "0"
	}
	for key, value := range facts {
		if _, putError := factStore.Put(context.Background(), key, []byte(value)); putError != nil {
			t.Fatal(putError)
		}
	}
}

// reconcileStore runs one controller over everything in the store, without writing.
func reconcileStore(t *testing.T, controller Controller, factStore store.StateStore) []Change {
	t.Helper()
	facts, scanError := factStore.Scan(context.Background(), "")
	if scanError != nil {
		t.Fatal(scanError)
	}
	changes, reconcileError := controller.Reconcile(context.Background(), facts)
	if reconcileError != nil {
		t.Fatal(reconcileError)
	}
	return changes
}

// writeChanges stores a controller's changes.
func writeChanges(t *testing.T, factStore store.StateStore, changes []Change) {
	t.Helper()
	for _, change := range changes {
		if change.Type == store.OpDelete {
			if deleteError := factStore.Delete(context.Background(), change.Key); deleteError != nil && !errors.Is(deleteError, store.ErrKeyNotFound) {
				t.Fatal(deleteError)
			}
			continue
		}
		if _, putError := factStore.Put(context.Background(), change.Key, change.Value); putError != nil {
			t.Fatal(putError)
		}
	}
}

// serviceInstances returns the sorted IDs of the observed instances.
func serviceInstances(t *testing.T, factStore store.StateStore) []string {
	t.Helper()
	facts, scanError := factStore.Scan(context.Background(), types.ScanObservedInstances)
	if scanError != nil {
		t.Fatal(scanError)
	}
	return sortedMapKeys(types.GroupFactFieldsByID(types.ScanObservedInstances, facts, nil))
}

// factValue returns the fact's value, "" when there is none.
func factValue(factStore store.StateStore, key string) string {
	fact, getError := factStore.Get(context.Background(), key)
	if getError != nil {
		return ""
	}
	return string(fact.Value)
}

// TestPermanentLossIsReplacedOnce: spec stateful-identity, "The controller works twice on the same facts" (M356).
func TestPermanentLossIsReplacedOnce(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer func() { _ = factStore.Close() }()
	seedLossService(t, factStore, true, "db-0")
	writeChanges(t, factStore, []Change{{Type: store.OpPut, Key: types.KeyDerivedInstanceDrainSince("db-0"), Value: []byte("1")}})

	// Two evaluations of the same facts, both written; then a new controller, as after a restart.
	first := reconcileStore(t, NewFailureController(), factStore)
	second := reconcileStore(t, NewFailureController(), factStore)
	writeChanges(t, factStore, first)
	writeChanges(t, factStore, second)
	writeChanges(t, factStore, reconcileStore(t, NewFailureController(), factStore))

	first = reconcileStore(t, NewInstanceController(), factStore)
	second = reconcileStore(t, NewInstanceController(), factStore)
	writeChanges(t, factStore, first)
	writeChanges(t, factStore, second)
	writeChanges(t, factStore, reconcileStore(t, NewInstanceController(), factStore))

	if got := factValue(factStore, types.KeyDerivedInstanceDrainSince("db-0")); got != "" {
		t.Errorf("the new incarnation kept the old drain start %q", got)
	}
	if got := serviceInstances(t, factStore); !slices.Equal(got, []string{"db-0"}) {
		t.Errorf("instances are %v, want only db-0", got)
	}
	if got := factValue(factStore, types.KeyDerivedInstanceIncarnation("db-0")); got != "2" {
		t.Errorf("incarnation = %q, want 2", got)
	}
	if got := factValue(factStore, types.KeyObservedInstanceState("db-0")); got != string(types.InstancePending) {
		t.Errorf("state = %q, want pending", got)
	}
}

// TestStatelessReplacementUnchanged: spec stateful-identity, "Stateless service" (M356).
func TestStatelessReplacementUnchanged(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer func() { _ = factStore.Close() }()
	seedLossService(t, factStore, false, "db-0")
	failureController := NewFailureController()
	failureController.NewID = func() string { return "bbb" }

	writeChanges(t, factStore, reconcileStore(t, failureController, factStore))

	if got := serviceInstances(t, factStore); !slices.Equal(got, []string{"bbb", "db-0"}) {
		t.Fatalf("instances are %v, want the old one and the replacement bbb", got)
	}
	if got := factValue(factStore, types.KeyDerivedInstanceControllerStopped("db-0")); got != "true" {
		t.Errorf("controller_stopped = %q", got)
	}
	if got := factValue(factStore, types.KeyObservedInstanceState("bbb")); got != string(types.InstancePending) {
		t.Errorf("replacement state = %q, want pending", got)
	}
}

// replacementTimes lets every new incarnation or replacement of the service fail at once, for an hour of
// the controller's clock, and returns the seconds at which one was made.
func replacementTimes(t *testing.T, stateful bool) []int {
	t.Helper()
	factStore := store.NewMemoryStore()
	defer func() { _ = factStore.Close() }()
	seedLossService(t, factStore, stateful, "db-0")
	currentTime := time.Unix(1_000_000, 0)
	failureController := NewFailureController()
	failureController.NowFunc = func() time.Time { return currentTime }
	created := 0
	failureController.NewID = func() string { created++; return "r" + strconv.Itoa(created) }

	var times []int
	for second := 0; second < 3600; second += 5 {
		currentTime = time.Unix(1_000_000, 0).Add(time.Duration(second) * time.Second)
		writeChanges(t, factStore, reconcileStore(t, failureController, factStore))
		writeChanges(t, factStore, reconcileStore(t, NewInstanceController(), factStore))
		for _, instanceID := range serviceInstances(t, factStore) {
			if factValue(factStore, types.KeyObservedInstanceState(instanceID)) != string(types.InstancePending) {
				continue
			}
			if stateful && instanceID != "db-0" {
				t.Fatalf("a stateful service got the instance %s", instanceID)
			}
			times = append(times, second)
			writeChanges(t, factStore, []Change{{Type: store.OpPut, Key: types.KeyObservedInstanceState(instanceID),
				Value: []byte(types.InstanceFailed)}})
		}
	}
	return times
}

// TestStatefulReplacementRespectsBackoff: spec stateful-identity, "A replacement that keeps failing". Until
// M365 it asserts that stateful and stateless replacements are limited alike.
func TestStatefulReplacementRespectsBackoff(t *testing.T) {
	stateful, stateless := replacementTimes(t, true), replacementTimes(t, false)
	if !slices.Equal(stateful, stateless) {
		t.Errorf("stateful replacements at %v, stateless at %v", stateful, stateless)
	}
	if len(stateful) < 3 || len(stateful) > 40 {
		t.Errorf("%d replacements in an hour, want them limited by back-off and circuit breaker: %v", len(stateful), stateful)
	}
}

// TestRunnerKeepsWaitingStatefulInstance runs the failure and GC controllers through the runner, which gives
// each only what it watches: a stateful instance whose node cannot say what it runs is left as it is (M356).
func TestRunnerKeepsWaitingStatefulInstance(t *testing.T) {
	for _, testCase := range []struct {
		name  string            // name of the case
		facts map[string]string // facts say why the node cannot be asked, and what would be done otherwise
	}{
		{name: "unreachable_node", facts: map[string]string{types.KeyObservedNodeState("node-1"): string(types.NodeUnreachable)}},
		{name: "mark_not_yet_cleared", facts: map[string]string{types.KeyObservedNodeState("node-1"): string(types.NodeAlive),
			types.KeyDerivedInstanceNodeFailure("db-0"): "true"}},
		{name: "stopped_on_unreachable_node", facts: map[string]string{types.KeyObservedNodeState("node-1"): string(types.NodeUnreachable),
			types.KeyDerivedInstanceControllerStopped("db-0"): "true", types.KeyEffectiveServiceInstances("db"): "0"}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			factStore := store.NewMemoryStore()
			defer func() { _ = factStore.Close() }()
			seedLossService(t, factStore, true, "db-0")
			testCase.facts[types.KeyPlacementInstance("db-0")] = "node-1"
			for key, value := range testCase.facts {
				writeChanges(t, factStore, []Change{{Type: store.OpPut, Key: key, Value: []byte(value)}})
			}
			stopMarker := factValue(factStore, types.KeyDerivedInstanceControllerStopped("db-0"))
			collector := NewInstanceGCController()
			collector.RetentionPeriod = 0
			runner := NewRunner(factStore)

			for _, controller := range []Controller{NewFailureController(), collector} {
				if cycleError := runner.executeReconciliationCycle(context.Background(), controller, nil); cycleError != nil {
					t.Fatal(cycleError)
				}
			}

			if got := factValue(factStore, types.KeyDerivedInstanceControllerStopped("db-0")); got != stopMarker {
				t.Errorf("controller_stopped = %q, was %q", got, stopMarker)
			}
			if got := serviceInstances(t, factStore); !slices.Equal(got, []string{"db-0"}) {
				t.Errorf("instances are %v, want only db-0", got)
			}
		})
	}
}
