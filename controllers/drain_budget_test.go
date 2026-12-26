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

// budgetCase is one service "db" with instances spread over the draining node-1 and node-2 and the alive node-3.
type budgetCase struct {
	nodes          []string              // nodes[i] is where instance db-i is placed.
	states         []types.InstanceState // states[i] is its observed state.
	marks          []string              // marks[i] is the node whose eviction mark names it, "" for none.
	minAvailable   int                   // minAvailable is the budget, 0 for none.
	maxUnavailable int                   // maxUnavailable is the budget, 0 for none.
	desired        int                   // desired is the desired instance count, 0 for none.
}

// facts returns the case's facts, sorted as the runner passes them.
func (testCase budgetCase) facts() []store.Fact {
	values := map[string]string{types.KeyObservedNodeState("node-1"): string(types.NodeAlive),
		types.KeyDesiredNodeAdministrativeState("node-1"): string(types.NodeAdministrativeDraining),
		types.KeyDesiredNodeAdministrativeState("node-2"): string(types.NodeAdministrativeDraining),
		types.KeyObservedNodeState("node-2"):              string(types.NodeAlive),
		types.KeyObservedNodeState("node-3"):              string(types.NodeAlive)}
	for index, node := range testCase.nodes {
		instanceID := "db-" + strconv.Itoa(index)
		values[types.KeyPlacementInstance(instanceID)] = node
		values[types.KeyObservedInstanceService(instanceID)] = "db"
		values[types.KeyObservedInstanceState(instanceID)] = string(testCase.states[index])
		if testCase.marks[index] != "" {
			values[types.KeyDerivedNodeDrainEvict(testCase.marks[index], instanceID)] = "true"
		}
	}
	for key, value := range map[string]int{types.KeyDesiredServiceDisruptionMinAvailable("db"): testCase.minAvailable,
		types.KeyDesiredServiceDisruptionMaxUnavailable("db"): testCase.maxUnavailable,
		types.KeyDesiredServiceInstances("db"):                testCase.desired} {
		if value > 0 {
			values[key] = strconv.Itoa(value)
		}
	}
	facts := make([]store.Fact, 0, len(values))
	for key, value := range values {
		facts = append(facts, store.Fact{Key: key, Value: []byte(value)})
	}
	store.SortFacts(facts)
	return facts
}

// allows says whether the budget lets one of count available instances go.
func (testCase budgetCase) allows(count int) bool {
	switch {
	case testCase.minAvailable > 0:
		return count-1 >= testCase.minAvailable
	case testCase.maxUnavailable > 0 && testCase.desired > 0:
		return testCase.desired-count+1 <= testCase.maxUnavailable
	}
	return true
}

// oracle returns the instances to be evicted from node-1 and node-2, in one cycle. With countAll every active
// instance counts, as before M368 D6; else only the running ones that no mark names, and the others go first.
func (testCase budgetCase) oracle(countAll bool) []int {
	active := func(index int) bool { return isActiveInstanceState(testCase.states[index]) }
	evicted := func(index int) bool { return testCase.marks[index] == "node-1" || testCase.marks[index] == "node-2" }
	counts := func(index int) bool {
		if countAll {
			return active(index) && !evicted(index)
		}
		return testCase.states[index] == types.InstanceRunning && testCase.marks[index] == ""
	}
	count := 0
	for index := range testCase.states {
		if counts(index) {
			count++
		}
	}
	var chosen []int
	for _, node := range []string{"node-1", "node-2"} {
		pick := -1
		for index := range testCase.states {
			if testCase.nodes[index] != node || !active(index) || evicted(index) {
				continue
			}
			if pick < 0 || (!countAll && testCase.states[pick] == types.InstanceRunning && testCase.states[index] != types.InstanceRunning) {
				pick = index
			}
		}
		needsBudget := pick >= 0 && (countAll || testCase.states[pick] == types.InstanceRunning)
		if pick < 0 || (needsBudget && !testCase.allows(count)) {
			continue
		}
		chosen = append(chosen, pick)
		if countAll || counts(pick) {
			count--
		}
	}
	return chosen
}

// evictedInstances returns the indexes of the instances the drain controller marks, sorted.
func (testCase budgetCase) evictedInstances(t *testing.T) []int {
	t.Helper()
	changes, reconcileError := NewDrainController().Reconcile(context.Background(), testCase.facts())
	if reconcileError != nil {
		t.Fatal(reconcileError)
	}
	var evicted []int
	for _, change := range changes {
		for index, node := range testCase.nodes {
			if change.Type == store.OpPut && change.Key == types.KeyDerivedNodeDrainEvict(node, "db-"+strconv.Itoa(index)) {
				evicted = append(evicted, index)
			}
		}
	}
	slices.Sort(evicted)
	return evicted
}

// combinations returns every list of length entries out of choices.
func combinations[T any](choices []T, length int) [][]T {
	lists := [][]T{nil}
	for range length {
		var longer [][]T
		for _, list := range lists {
			for _, choice := range choices {
				longer = append(longer, append(slices.Clone(list), choice))
			}
		}
		lists = longer
	}
	return lists
}

// TestDrainNeverEvictsRunningBelowBudget: spec node-drain, "Never more evictions of running instances than
// before" (M368 D6): every state, mark and budget of three instances, against the oracle and the old count.
func TestDrainNeverEvictsRunningBelowBudget(t *testing.T) {
	states := []types.InstanceState{types.InstanceRunning, types.InstancePending, types.InstanceStarting,
		types.InstanceCrashLoopBackoff, types.InstanceStopped}
	budgets := []budgetCase{{}, {minAvailable: 1}, {minAvailable: 2}, {minAvailable: 3},
		{maxUnavailable: 1, desired: 3}, {maxUnavailable: 2, desired: 3}, {maxUnavailable: 1}}
	cases, failures := 0, 0
	for _, nodes := range [][]string{{"node-1", "node-1", "node-2"}, {"node-1", "node-2", "node-3"}} {
		for _, stateList := range combinations(states, len(nodes)) {
			for _, marks := range combinations([]string{"", "node-1", "node-3"}, len(nodes)) {
				for _, budget := range budgets {
					budget.nodes, budget.states, budget.marks = nodes, stateList, marks
					cases++
					got, want, before := budget.evictedInstances(t), budget.oracle(false), budget.oracle(true)
					slices.Sort(want)
					newStop := slices.ContainsFunc(got, func(index int) bool {
						return budget.states[index] == types.InstanceRunning && !slices.Contains(before, index)
					})
					if slices.Equal(got, want) && !newStop {
						continue
					}
					if failures++; failures <= 5 {
						t.Errorf("%+v: evicted %v, want %v, the old count evicted %v", budget, got, want, before)
					}
				}
			}
		}
	}
	if failures > 0 {
		t.Errorf("%d of %d cases wrong", failures, cases)
	}
}

// TestDrainEvictsNotRunningInstanceWithoutBudget: spec node-drain, "Instance that does not run on a draining
// node" (M368 D6): it goes before a running one with a lower ID, also when nothing is left of the budget.
func TestDrainEvictsNotRunningInstanceWithoutBudget(t *testing.T) {
	for _, state := range []types.InstanceState{types.InstancePending, types.InstanceStarting, types.InstanceCrashLoopBackoff} {
		for name, testCase := range map[string]budgetCase{"min_available": {minAvailable: 2},
			"max_unavailable": {maxUnavailable: 1, desired: 3}} {
			t.Run(name+"_"+string(state), func(t *testing.T) {
				testCase.nodes = []string{"node-1", "node-1", "node-3"}
				testCase.states = []types.InstanceState{types.InstanceRunning, state, types.InstanceRunning}
				testCase.marks = []string{"", "", ""}

				if got := testCase.evictedInstances(t); !slices.Equal(got, []int{1}) {
					t.Errorf("evicted %v, want only db-1", got)
				}
			})
		}
	}
}

// TestInstanceWithRemovedMarkIsNotAvailable: an alive node's mark is about to be removed, but its agent may still
// stop the instance: it is shown running and does not count (M368 D6).
func TestInstanceWithRemovedMarkIsNotAvailable(t *testing.T) {
	running := types.InstanceRunning
	testCase := budgetCase{minAvailable: 2, nodes: []string{"node-3", "node-1", "node-3"},
		states: []types.InstanceState{running, running, running}, marks: []string{"node-3", "", ""}}

	if got := testCase.evictedInstances(t); len(got) != 0 {
		t.Errorf("evicted %v, want none: db-0 may be stopping", got)
	}
}

// TestMarkElsewhereDoesNotKeepInstanceOutOfBudget: an enabled node's mark naming a running instance that is
// placed on another node goes at once, and the instance counts again (M368 D8).
func TestMarkElsewhereDoesNotKeepInstanceOutOfBudget(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer func() { _ = factStore.Close() }()
	running := types.InstanceRunning
	testCase := budgetCase{minAvailable: 2, nodes: []string{"node-3", "node-2", "node-3"},
		states: []types.InstanceState{running, running, running}, marks: []string{"node-4", "", ""}}
	for _, fact := range testCase.facts() {
		writeChanges(t, factStore, []Change{{Type: store.OpPut, Key: fact.Key, Value: fact.Value}})
	}
	setNodeState(t, factStore, "node-4", types.NodeAlive)

	runDrainCycle(t, factStore)
	runDrainCycle(t, factStore)

	if got := factValue(factStore, types.KeyDerivedNodeDrainEvict("node-4", "db-0")); got != "" {
		t.Error("the mark of db-0 on node-4 is still there")
	}
	if got := factValue(factStore, types.KeyDerivedNodeDrainEvict("node-2", "db-1")); got == "" {
		t.Error("db-1 is not evicted: db-0 does not count")
	}
}
