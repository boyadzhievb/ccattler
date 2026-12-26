// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"context"
	"slices"
	"strconv"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// seedDrainFacts stores what a finished drain of the node leaves behind, with one mark per instance.
func seedDrainFacts(t *testing.T, factStore store.StateStore, nodeID string, instanceIDs ...string) []string {
	t.Helper()
	keys := []string{types.KeyDerivedNodeDrainStarted(nodeID), types.KeyDerivedNodeDrainInitiator(nodeID),
		types.KeyDerivedNodeDrainComplete(nodeID)}
	for _, instanceID := range instanceIDs {
		keys = append(keys, types.KeyDerivedNodeDrainEvict(nodeID, instanceID))
	}
	for _, key := range keys {
		writeChanges(t, factStore, []Change{{Type: store.OpPut, Key: key, Value: []byte("true")}})
	}
	return keys
}

// drainedNode and disabledNode are what setNodeState takes for a node the
// administrator drained or disabled, which goes on reporting.
const (
	drainedNode  types.NodeState = "draining"
	disabledNode types.NodeState = "disabled"
)

// setNodeState makes the node drained or disabled, or reports the given state
// with no decision of the administrator.
func setNodeState(t *testing.T, factStore store.StateStore, nodeID string, state types.NodeState) {
	t.Helper()
	decision := Change{Type: store.OpDelete, Key: types.KeyDesiredNodeAdministrativeState(nodeID)}
	if state == drainedNode || state == disabledNode {
		decision = Change{Type: store.OpPut, Key: decision.Key, Value: []byte(state)}
		state = types.NodeAlive
	}
	writeChanges(t, factStore, []Change{decision, {Type: store.OpPut, Key: types.KeyObservedNodeState(nodeID), Value: []byte(state)}})
}

// keysUnder returns the keys under the prefix.
func keysUnder(t *testing.T, factStore store.StateStore, prefix string) []string {
	t.Helper()
	facts, scanError := factStore.Scan(context.Background(), prefix)
	if scanError != nil {
		t.Fatal(scanError)
	}
	keys := make([]string, 0, len(facts))
	for _, fact := range facts {
		keys = append(keys, fact.Key)
	}
	slices.Sort(keys)
	return keys
}

// runDrainCycle runs one cycle of the drain controller through the runner.
func runDrainCycle(t *testing.T, factStore store.StateStore) {
	t.Helper()
	runner := NewRunner(factStore)
	if cycleError := runner.executeReconciliationCycle(context.Background(), NewDrainController(), nil); cycleError != nil {
		t.Fatal(cycleError)
	}
}

// TestDrainFactsStayUntilNodeIsAlive: spec node-drain, "Node still draining, disabled or unreachable" (M368).
// node-10 is alive next to node-1 all along: only its facts go.
func TestDrainFactsStayUntilNodeIsAlive(t *testing.T) {
	for name, state := range map[string]types.NodeState{"draining": drainedNode, "disabled": disabledNode,
		"unreachable": types.NodeUnreachable, "unreadable": "al1ve", "empty": "", "missing": "missing"} {
		t.Run(name, func(t *testing.T) {
			factStore := store.NewMemoryStore()
			defer func() { _ = factStore.Close() }()
			kept := seedDrainFacts(t, factStore, "node-1", "db-0")
			seedDrainFacts(t, factStore, "node-10", "db-1")
			if state != "missing" {
				setNodeState(t, factStore, "node-1", state)
			}
			setNodeState(t, factStore, "node-10", types.NodeAlive)

			runDrainCycle(t, factStore)

			slices.Sort(kept)
			got := keysUnder(t, factStore, types.ScanDerivedNodes)
			if state == drainedNode {
				got = slices.DeleteFunc(got, func(key string) bool { return !slices.Contains(kept, key) })
			}
			if !slices.Equal(got, kept) {
				t.Errorf("drain facts are %v, want %v", got, kept)
			}
		})
	}
}

// TestDrainMarkWrittenAfterEnableIsRemoved: spec node-drain, "Enabled while the drain is still evicting" (M368).
func TestDrainMarkWrittenAfterEnableIsRemoved(t *testing.T) {
	for _, markLast := range []bool{true, false} {
		t.Run("mark_last_"+strconv.FormatBool(markLast), func(t *testing.T) {
			factStore := store.NewMemoryStore()
			defer func() { _ = factStore.Close() }()
			seedLossService(t, factStore, true, "db-0")
			setNodeState(t, factStore, "node-1", drainedNode)
			writeChanges(t, factStore, []Change{
				{Type: store.OpPut, Key: types.KeyPlacementInstance("db-0"), Value: []byte("node-1")},
				{Type: store.OpPut, Key: types.KeyObservedInstanceState("db-0"), Value: []byte(types.InstanceRunning)}})
			// The controller reads while the node still drains.
			changes := reconcileStore(t, NewDrainController(), factStore)
			if len(changes) == 0 {
				t.Fatal("setup: nothing is evicted")
			}
			if markLast {
				setNodeState(t, factStore, "node-1", types.NodeAlive)
				writeChanges(t, factStore, changes)
			} else {
				writeChanges(t, factStore, changes)
				setNodeState(t, factStore, "node-1", types.NodeAlive)
			}

			runDrainCycle(t, factStore)

			// db-0 is shown running, so its mark stays until its agent stopped it (D8).
			mark := []string{types.KeyDerivedNodeDrainEvict("node-1", "db-0")}
			if got := keysUnder(t, factStore, types.ScanDerivedNodes); !slices.Equal(got, mark) {
				t.Errorf("drain facts are %v, want only %v", got, mark)
			}
			writeChanges(t, factStore, []Change{{Type: store.OpPut, Key: types.KeyObservedInstanceState("db-0"),
				Value: []byte(types.InstancePending)}})
			runDrainCycle(t, factStore)
			if got := keysUnder(t, factStore, types.ScanDerivedNodes); len(got) != 0 {
				t.Errorf("left: %v", got)
			}
		})
	}
}

// TestManyDrainMarksAreRemovedInSteps: spec node-drain, "Many marks" (M368). Another node's drain goes on in the
// first cycle, and no cycle changes more than one transaction holds.
func TestManyDrainMarksAreRemovedInSteps(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer func() { _ = factStore.Close() }()
	var instanceIDs []string
	for index := range 2*MaxTransactionChanges + 7 {
		instanceIDs = append(instanceIDs, "old-"+strconv.Itoa(1000+index))
	}
	seedDrainFacts(t, factStore, "node-1", instanceIDs...)
	setNodeState(t, factStore, "node-1", types.NodeAlive)
	setNodeState(t, factStore, "node-2", drainedNode)
	writeChanges(t, factStore, []Change{
		{Type: store.OpPut, Key: types.KeyPlacementInstance("web-a"), Value: []byte("node-2")},
		{Type: store.OpPut, Key: types.KeyObservedInstanceState("web-a"), Value: []byte(types.InstanceRunning)},
		{Type: store.OpPut, Key: types.KeyObservedInstanceService("web-a"), Value: []byte("web")}})

	changes := reconcileStore(t, NewDrainController(), factStore)
	if len(changes) != MaxTransactionChanges || changes[0].Key != types.KeyDerivedNodeDrainEvict("node-2", "web-a") {
		t.Fatalf("%d changes beginning with %v, want the eviction first and %d in all", len(changes), changes, MaxTransactionChanges)
	}
	if again := reconcileStore(t, NewDrainController(), factStore); !slices.EqualFunc(changes, again,
		func(first, second Change) bool { return first.Key == second.Key }) {
		t.Error("the same facts give another order")
	}
	for range 3 {
		runDrainCycle(t, factStore)
	}
	if got := keysUnder(t, factStore, "derived/node/node-1/"); len(got) != 0 {
		t.Errorf("%d facts left", len(got))
	}
	if factValue(factStore, types.KeyDerivedNodeDrainEvict("node-2", "web-a")) == "" {
		t.Error("node-2's eviction is gone")
	}
}

// TestMarkOfEnabledNodeDoesNotCompleteAnotherDrain: a leftover mark of an alive node does not stand for an
// instance that is now on a draining one: it is evicted at once and the drain is not reported complete (M368).
func TestMarkOfEnabledNodeDoesNotCompleteAnotherDrain(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer func() { _ = factStore.Close() }()
	setNodeState(t, factStore, "node-1", types.NodeAlive)
	setNodeState(t, factStore, "node-2", drainedNode)
	writeChanges(t, factStore, []Change{
		{Type: store.OpPut, Key: types.KeyDerivedNodeDrainEvict("node-1", "db-0"), Value: []byte("true")},
		{Type: store.OpPut, Key: types.KeyPlacementInstance("db-0"), Value: []byte("node-2")},
		{Type: store.OpPut, Key: types.KeyObservedInstanceState("db-0"), Value: []byte(types.InstanceRunning)},
		{Type: store.OpPut, Key: types.KeyObservedInstanceService("db-0"), Value: []byte("db")}})

	runDrainCycle(t, factStore)

	want := []string{types.KeyDerivedNodeDrainEvict("node-2", "db-0")}
	if got := keysUnder(t, factStore, types.ScanDerivedNodes); !slices.Equal(got, want) {
		t.Errorf("drain facts are %v, want %v", got, want)
	}
}

// drainingBeforeCommitStore drains the node again right before the first transaction.
type drainingBeforeCommitStore struct {
	store.StateStore
	drain func() // drain writes what "cca drain" writes; nil once done.
}

// Transaction drains first, then commits.
func (racing *drainingBeforeCommitStore) Transaction(ctx context.Context, compares []store.Compare,
	success []store.Op, failure []store.Op) (bool, error) {
	if racing.drain != nil {
		racing.drain()
		racing.drain = nil
	}
	return racing.StateStore.Transaction(ctx, compares, success, failure)
}

// TestNewDrainWinsOverCleanup: a drain started between the controller's read and its commit keeps its facts
// (M368 D1, the runner's compare on each deleted key).
func TestNewDrainWinsOverCleanup(t *testing.T) {
	memory := store.NewMemoryStore()
	defer func() { _ = memory.Close() }()
	kept := seedDrainFacts(t, memory, "node-1", "db-0")
	setNodeState(t, memory, "node-1", types.NodeAlive)
	racing := &drainingBeforeCommitStore{StateStore: memory, drain: func() {
		setNodeState(t, memory, "node-1", drainedNode)
		writeChanges(t, memory, []Change{{Type: store.OpPut, Key: types.KeyDerivedNodeDrainStarted("node-1"), Value: []byte("2")}})
	}}

	runDrainCycle(t, racing)

	slices.Sort(kept)
	if got := keysUnder(t, memory, types.ScanDerivedNodes); !slices.Equal(got, kept) {
		t.Errorf("drain facts are %v, want %v", got, kept)
	}
	if got := factValue(memory, types.KeyDerivedNodeDrainStarted("node-1")); got != "2" {
		t.Errorf("started = %q, want the new drain's", got)
	}
}
