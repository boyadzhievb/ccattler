// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/scheduler"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// administrativeStateKey is the literal key of a node's administrative state,
// spelled out so that the test reads it as the API writes it (M370 D1).
func administrativeStateKey(nodeID string) string {
	return "desired/node/" + nodeID + "/administrative_state"
}

// disablingStore runs beforeCommit once, between the scheduler's snapshot and
// its first commit, and records what each commit did.
type disablingStore struct {
	store.StateStore

	beforeCommit func()   // beforeCommit is the command that lands in between; nil after it ran.
	outcomes     []bool   // outcomes holds each commit's success.
	errors       []error  // errors holds each commit's error.
	unguarded    []string // unguarded lists placements committed without their node's compare.
}

// Transaction runs the pending command first, then commits.
func (disabling *disablingStore) Transaction(ctx context.Context, compares []store.Compare, onSuccess, onFailure []store.Op) (bool, error) {
	if command := disabling.beforeCommit; command != nil {
		disabling.beforeCommit = nil
		command()
	}
	compared := map[string]bool{}
	for _, comparison := range compares {
		compared[comparison.Key] = true
	}
	for _, operation := range onSuccess {
		isPlacement := operation.Type == store.OpPut && strings.HasPrefix(operation.Key, types.ScanPlacements)
		if isPlacement && !compared[administrativeStateKey(string(operation.Value))] {
			disabling.unguarded = append(disabling.unguarded, operation.Key)
		}
	}
	succeeded, transactionError := disabling.StateStore.Transaction(ctx, compares, onSuccess, onFailure)
	disabling.outcomes = append(disabling.outcomes, succeeded)
	disabling.errors = append(disabling.errors, transactionError)
	return succeeded, transactionError
}

// seedFacts writes the facts, in any order.
func seedFacts(t *testing.T, factStore store.StateStore, facts map[string]string) {
	t.Helper()
	for key, value := range facts {
		if _, putError := factStore.Put(context.Background(), key, []byte(value)); putError != nil {
			t.Fatal(putError)
		}
	}
}

// addNode adds an alive node with the given CPU to the facts.
func addNode(facts map[string]string, nodeID string, cpuMillicores int) {
	facts[types.KeyObservedNodeState(nodeID)] = "alive"
	facts[types.KeyObservedNodeAvailableCPU(nodeID)] = fmt.Sprint(cpuMillicores)
	facts[types.KeyObservedNodeAvailableMemory(nodeID)] = "8192"
}

// addInstance adds an instance, placed on nodeID unless it is empty.
func addInstance(facts map[string]string, instanceID, serviceName, state, nodeID string) {
	facts[types.KeyObservedInstanceService(instanceID)] = serviceName
	facts[types.KeyObservedInstanceState(instanceID)] = state
	if nodeID != "" {
		facts[types.KeyPlacementInstance(instanceID)] = nodeID
		facts[types.KeyPlacementNodeInstance(nodeID, instanceID)] = ""
	}
}

// runSchedulerCycle runs one cycle of a new scheduler with no grace period.
func runSchedulerCycle(t *testing.T, factStore store.StateStore, attempts int) {
	t.Helper()
	placementScheduler := scheduler.NewScheduler()
	placementScheduler.SetPlacementGracePeriod(0)
	controllerRunner := controllers.NewRunner(factStore, placementScheduler)
	controllerRunner.SetMaxReconciliationAttempts(attempts)
	if cycleError := controllerRunner.ExecuteCycleForTest(context.Background(), placementScheduler); cycleError != nil {
		t.Fatal(cycleError)
	}
}

// storedValue returns the value under key and whether the key exists.
func storedValue(t *testing.T, factStore store.StateStore, key string) (string, bool) {
	t.Helper()
	fact, getError := factStore.Get(context.Background(), key)
	if errors.Is(getError, store.ErrKeyNotFound) {
		return "", false
	}
	if getError != nil {
		t.Fatal(getError)
	}
	return string(fact.Value), true
}

// keysNaming returns the placement keys that point at nodeID.
func keysNaming(t *testing.T, factStore store.StateStore, nodeID string) []string {
	t.Helper()
	facts, scanError := factStore.Scan(context.Background(), types.PrefixPlacement+"/")
	if scanError != nil {
		t.Fatal(scanError)
	}
	var keys []string
	for _, fact := range facts {
		if string(fact.Value) == nodeID || strings.HasPrefix(fact.Key, types.ScanPlacementsForNode(nodeID)) {
			keys = append(keys, fact.Key)
		}
	}
	return keys
}

// lossScenario is one decision that a disable or drain overtakes.
type lossScenario struct {
	name     string                                         // name is the decision.
	facts    func() map[string]string                       // facts is the cluster before it.
	disabled string                                         // disabled is the node taken out before the commit.
	refused  func(t *testing.T, factStore store.StateStore) // refused checks that nothing of the decision was written.
	replaced func(t *testing.T, factStore store.StateStore) // replaced checks the next cycle's decision.
}

// firstPlacementFacts is one pending instance and two empty nodes.
func firstPlacementFacts() map[string]string {
	facts := map[string]string{}
	addNode(facts, "node-1", 4000)
	addNode(facts, "node-2", 4000)
	addInstance(facts, "web-1", "web", "pending", "")
	return facts
}

// groupPlacementFacts is one pending instance of a group and two empty nodes.
func groupPlacementFacts() map[string]string {
	facts := firstPlacementFacts()
	facts[types.KeyDesiredGroupProcess("frontend", "web")] = "true"
	return facts
}

// moveFacts is five running instances of a rebalancing service on node-1.
func moveFacts() map[string]string {
	facts := map[string]string{types.KeyDesiredServicePlacementRebalance("web"): "true"}
	addNode(facts, "node-1", 4000)
	addNode(facts, "node-2", 4000)
	for index := 1; index <= 5; index++ {
		addInstance(facts, fmt.Sprintf("web-%d", index), "web", "running", "node-1")
	}
	return facts
}

// preemptionFacts is two full nodes and a pending instance of higher priority.
func preemptionFacts() map[string]string {
	facts := map[string]string{
		types.KeyDesiredServicePriority("cache"):     "100",
		types.KeyDesiredServiceResourcesCPU("cache"): "1000m",
		types.KeyDesiredServicePriority("web"):       "800",
		types.KeyDesiredServiceResourcesCPU("web"):   "500m",
	}
	addNode(facts, "node-1", 1000)
	addNode(facts, "node-2", 1000)
	addInstance(facts, "cache-a", "cache", "running", "node-1")
	addInstance(facts, "cache-b", "cache", "running", "node-2")
	addInstance(facts, "web-1", "web", "pending", "")
	return facts
}

// expectPlacedOnNode2 checks that web-1 is on node-2 and nothing names node-1.
func expectPlacedOnNode2(t *testing.T, factStore store.StateStore) {
	t.Helper()
	if nodeID, _ := storedValue(t, factStore, types.KeyPlacementInstance("web-1")); nodeID != "node-2" {
		t.Errorf("web-1 on %q, want node-2", nodeID)
	}
	if keys := keysNaming(t, factStore, "node-1"); len(keys) != 0 {
		t.Errorf("placement on the node out of use: %v", keys)
	}
}

// expectUnplaced checks that nothing of web-1's placement was written.
func expectUnplaced(t *testing.T, factStore store.StateStore) {
	t.Helper()
	for _, nodeID := range []string{"node-1", "node-2"} {
		if keys := keysNaming(t, factStore, nodeID); len(keys) != 0 {
			t.Errorf("a refused decision wrote %v", keys)
		}
	}
}

// expectNotMoved checks that no instance left node-1 and no move was recorded.
func expectNotMoved(t *testing.T, factStore store.StateStore) {
	t.Helper()
	if keys := keysNaming(t, factStore, "node-2"); len(keys) != 0 {
		t.Errorf("moved onto the node out of use: %v", keys)
	}
	if count := len(keysNaming(t, factStore, "node-1")); count != 10 {
		t.Errorf("%d placement keys name node-1, want all 10", count)
	}
	recorded, scanError := factStore.Scan(context.Background(), types.ScanDerivedSchedulerRebalanced)
	if scanError != nil || len(recorded) != 0 {
		t.Errorf("move times %v (%v), want none", recorded, scanError)
	}
}

// expectVictims checks which of the two cache instances are asked to stop.
func expectVictims(wantA, wantB bool) func(t *testing.T, factStore store.StateStore) {
	return func(t *testing.T, factStore store.StateStore) {
		t.Helper()
		_, stoppedA := storedValue(t, factStore, types.KeyDerivedInstanceControllerStopped("cache-a"))
		_, stoppedB := storedValue(t, factStore, types.KeyDerivedInstanceControllerStopped("cache-b"))
		if stoppedA != wantA || stoppedB != wantB {
			t.Errorf("stopped: cache-a %v cache-b %v, want %v %v", stoppedA, stoppedB, wantA, wantB)
		}
	}
}

// lossScenarios are the scheduler's decisions that name a target node.
func lossScenarios() []lossScenario {
	return []lossScenario{
		{"first placement", firstPlacementFacts, "node-1", expectUnplaced, expectPlacedOnNode2},
		{"group placement", groupPlacementFacts, "node-1", expectUnplaced, expectPlacedOnNode2},
		{"move", moveFacts, "node-2", expectNotMoved, expectNotMoved},
		{"preemption", preemptionFacts, "node-1", expectVictims(false, false), expectVictims(false, true)},
	}
}

// testPlacementLoses runs one scenario against factStore: the command lands
// after the snapshot, the commit is refused, the next cycle decides anew.
func testPlacementLoses(t *testing.T, factStore store.StateStore, scenario lossScenario, administrativeState string) {
	t.Helper()
	seedFacts(t, factStore, scenario.facts())
	disabling := &disablingStore{StateStore: factStore}
	disabling.beforeCommit = func() {
		seedFacts(t, factStore, map[string]string{administrativeStateKey(scenario.disabled): administrativeState})
	}
	runSchedulerCycle(t, disabling, 1)
	if len(disabling.outcomes) != 1 || disabling.outcomes[0] || disabling.errors[0] != nil {
		t.Fatalf("commits %v %v, want one refused", disabling.outcomes, disabling.errors)
	}
	scenario.refused(t, factStore)

	runSchedulerCycle(t, disabling, 1)
	for index, succeeded := range disabling.outcomes[1:] {
		if !succeeded || disabling.errors[index+1] != nil {
			t.Fatalf("the next cycle conflicts again: %v %v", disabling.outcomes, disabling.errors)
		}
	}
	scenario.replaced(t, factStore)
}

// TestPlacementLosesAgainstDisable: spec node-administration, "Disabled while
// an instance is being placed", for every decision that names a target node.
func TestPlacementLosesAgainstDisable(t *testing.T) {
	for _, scenario := range lossScenarios() {
		for _, administrativeState := range []string{"disabled", "draining", "not-known-here"} {
			t.Run(scenario.name+"/"+administrativeState, func(t *testing.T) {
				factStore := store.NewMemoryStore()
				defer factStore.Close()
				testPlacementLoses(t, factStore, scenario, administrativeState)
			})
		}
	}
}

// TestPlacementAfterDisableAndEnableBetween: a node taken out and enabled again
// between the snapshot and the commit is a valid target; no conflict.
func TestPlacementAfterDisableAndEnableBetween(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	seedFacts(t, factStore, firstPlacementFacts())
	disabling := &disablingStore{StateStore: factStore}
	disabling.beforeCommit = func() {
		seedFacts(t, factStore, map[string]string{administrativeStateKey("node-1"): "disabled"})
		if deleteError := factStore.Delete(context.Background(), administrativeStateKey("node-1")); deleteError != nil {
			t.Fatal(deleteError)
		}
	}
	runSchedulerCycle(t, disabling, 1)
	if nodeID, _ := storedValue(t, factStore, types.KeyPlacementInstance("web-1")); nodeID != "node-1" {
		t.Errorf("web-1 on %q, want node-1", nodeID)
	}
}

// TestNodeOutOfUseGetsNothing: a node already out of use in the snapshot is no
// candidate, and a cycle that conflicts is retried within the same cycle.
func TestNodeOutOfUseGetsNothing(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	seedFacts(t, factStore, firstPlacementFacts())
	seedFacts(t, factStore, map[string]string{administrativeStateKey("node-1"): "disabled"})
	runSchedulerCycle(t, factStore, 1)
	expectPlacedOnNode2(t, factStore)
}

// TestManyPlacementsStayWithinTransactionLimit: one precondition per target
// node; groups that do not fit wait for a later cycle, none is dropped.
func TestManyPlacementsStayWithinTransactionLimit(t *testing.T) {
	for _, nodeCount := range []int{1, 30} {
		t.Run(fmt.Sprintf("%d nodes", nodeCount), func(t *testing.T) {
			factStore := store.NewMemoryStore()
			defer factStore.Close()
			facts := map[string]string{}
			for index := range nodeCount {
				addNode(facts, fmt.Sprintf("node-%02d", index), 4000)
			}
			for index := range 30 {
				addInstance(facts, fmt.Sprintf("web-%02d", index), "web", "pending", "")
			}
			seedFacts(t, factStore, facts)
			recording := &disablingStore{StateStore: factStore}
			for range 4 {
				runSchedulerCycle(t, recording, 1)
			}
			for index, succeeded := range recording.outcomes {
				if !succeeded || recording.errors[index] != nil {
					t.Fatalf("commit %d: %v %v", index, succeeded, recording.errors[index])
				}
			}
			if len(recording.unguarded) != 0 {
				t.Errorf("placements committed without their precondition: %v", recording.unguarded)
			}
			placed, scanError := factStore.Scan(context.Background(), types.ScanPlacements)
			if scanError != nil || len(placed) != 30 {
				t.Fatalf("%d placed (%v), want 30", len(placed), scanError)
			}
		})
	}
}

// TestGroupWaitsForItsNodeOutOfUse: a new member does not join the group's
// node once that node is drained, disabled or unreachable.
func TestGroupWaitsForItsNodeOutOfUse(t *testing.T) {
	for _, key := range []string{administrativeStateKey("node-1"), types.KeyObservedNodeState("node-1")} {
		t.Run(key, func(t *testing.T) {
			factStore := store.NewMemoryStore()
			defer factStore.Close()
			facts := groupPlacementFacts()
			facts[types.KeyDesiredGroupProcess("frontend", "proxy")] = "true"
			addInstance(facts, "proxy-1", "proxy", "running", "node-1")
			seedFacts(t, factStore, facts)
			seedFacts(t, factStore, map[string]string{key: "disabled"})
			runSchedulerCycle(t, factStore, 1)
			if nodeID, placed := storedValue(t, factStore, types.KeyPlacementInstance("web-1")); placed {
				t.Errorf("web-1 placed on %q, want it to wait", nodeID)
			}
		})
	}
}

// TestGroupJoinsTheUsableOfTwoNodes: a split group's new member joins the
// member's node that may get instances.
func TestGroupJoinsTheUsableOfTwoNodes(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	facts := groupPlacementFacts()
	facts[types.KeyDesiredGroupProcess("frontend", "proxy")] = "true"
	addInstance(facts, "proxy-1", "proxy", "running", "node-1")
	addInstance(facts, "proxy-2", "proxy", "running", "node-2")
	facts[administrativeStateKey("node-1")] = "disabled"
	seedFacts(t, factStore, facts)
	runSchedulerCycle(t, factStore, 1)
	if nodeID, _ := storedValue(t, factStore, types.KeyPlacementInstance("web-1")); nodeID != "node-2" {
		t.Errorf("web-1 on %q, want node-2", nodeID)
	}
}
