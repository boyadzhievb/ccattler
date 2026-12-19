// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package scheduler

import (
	"context"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

const (
	// graceRunnerTestPeriod is the grace period of the runner-driven hold tests.
	graceRunnerTestPeriod = time.Second

	// graceRunnerTestTolerance is the slack after the deadline for the wake,
	// wide enough for -race on CI (design.md D4).
	graceRunnerTestTolerance = 500 * time.Millisecond
)

// startGraceRunnerTestScheduler runs the real runner with a scheduler on a
// memory store, with a 1 h resync so only the watch and the scheduler's
// reported deadline can start a cycle, and no agents writing.
func startGraceRunnerTestScheduler(t *testing.T) (context.Context, *store.MemoryStore) {
	t.Helper()
	factStore := store.NewMemoryStore()
	t.Cleanup(func() { _ = factStore.Close() })
	ctx, cancel := context.WithCancel(context.Background())

	placementScheduler := &Scheduler{placementGracePeriod: graceRunnerTestPeriod}
	controllerRunner := controllers.NewRunner(factStore, placementScheduler)
	controllerRunner.SetDebounce(schedulerRunnerPollInterval)
	controllerRunner.SetResyncInterval(time.Hour)
	runnerDone := make(chan struct{})
	go func() {
		defer close(runnerDone)
		_ = controllerRunner.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-runnerDone
	})
	return ctx, factStore
}

// writeAliveGraceTestNode writes one alive node with room for web-1.
func writeAliveGraceTestNode(ctx context.Context, t *testing.T, factStore *store.MemoryStore, nodeID string) {
	t.Helper()
	nodeError := types.WriteNode(ctx, factStore, types.Node{
		ID: nodeID, State: types.NodeAlive,
		CapacityCPU: 4000, CapacityMemory: 8192, AvailableCPU: 4000, AvailableMemory: 8192,
	})
	if nodeError != nil {
		t.Fatal(nodeError)
	}
}

// writePendingGraceTestInstance writes web-1 as a pending instance.
func writePendingGraceTestInstance(ctx context.Context, t *testing.T, factStore *store.MemoryStore) {
	t.Helper()
	for _, entry := range []struct{ key, value string }{
		{types.KeyObservedInstanceService("web-1"), "web"},
		{types.KeyObservedInstanceState("web-1"), "pending"},
	} {
		if _, putError := factStore.Put(ctx, entry.key, []byte(entry.value)); putError != nil {
			t.Fatal(putError)
		}
	}
}

// storedValueOrEmpty returns the stored value of the key, empty when absent.
func storedValueOrEmpty(ctx context.Context, factStore *store.MemoryStore, key string) string {
	fact, getError := factStore.Get(ctx, key)
	if getError != nil {
		return ""
	}
	return string(fact.Value)
}

// TestRunnerPlacesHeldInstancesAtGraceDeadlineWithoutStoreChanges: spec
// initial-placement, "Placement at the deadline on an unchanged store".
func TestRunnerPlacesHeldInstancesAtGraceDeadlineWithoutStoreChanges(t *testing.T) {
	ctx, factStore := startGraceRunnerTestScheduler(t)
	for _, nodeID := range []string{"node-1", "node-2", "node-3"} {
		writeAliveGraceTestNode(ctx, t, factStore, nodeID)
	}
	holdStartedBefore := time.Now()
	writePendingGraceTestInstance(ctx, t, factStore)

	waitForStoreCondition(t, "web-1 is placed at the grace deadline", func() bool {
		return storedValueOrEmpty(ctx, factStore, types.KeyPlacementInstance("web-1")) != ""
	})
	if elapsed := time.Since(holdStartedBefore); elapsed > graceRunnerTestPeriod+graceRunnerTestTolerance {
		t.Errorf("web-1 was placed %v after the hold started, want within %v", elapsed, graceRunnerTestPeriod+graceRunnerTestTolerance)
	}
}

// TestRunnerReportsNoNodesAtGraceDeadlineThenPlacesOnNewNode: spec
// initial-placement, "Placement at the deadline with no node, then a node
// arrives".
func TestRunnerReportsNoNodesAtGraceDeadlineThenPlacesOnNewNode(t *testing.T) {
	ctx, factStore := startGraceRunnerTestScheduler(t)
	holdStartedBefore := time.Now()
	writePendingGraceTestInstance(ctx, t, factStore)

	reasonKey := types.KeyDerivedSchedulerUnplacedReason("web-1")
	waitForStoreCondition(t, "web-1's reason becomes no_nodes at the deadline", func() bool {
		return storedValueOrEmpty(ctx, factStore, reasonKey) == string(types.UnplacedNoNodes)
	})
	elapsed := time.Since(holdStartedBefore)
	if elapsed < graceRunnerTestPeriod-graceRunnerTestTolerance || elapsed > graceRunnerTestPeriod+graceRunnerTestTolerance {
		t.Errorf("no_nodes reported %v after the hold started, want about %v (the grace reason holds until then)",
			elapsed, graceRunnerTestPeriod)
	}
	startedBefore := storedValueOrEmpty(ctx, factStore, types.KeyDerivedSchedulerInitialPlacementGraceStartedAt())

	nodeWrittenAt := time.Now()
	writeAliveGraceTestNode(ctx, t, factStore, "node-1")
	waitForStoreCondition(t, "web-1 is placed on the new node", func() bool {
		return storedValueOrEmpty(ctx, factStore, types.KeyPlacementInstance("web-1")) == "node-1"
	})
	if placedAfter := time.Since(nodeWrittenAt); placedAfter >= graceRunnerTestPeriod {
		t.Errorf("web-1 was placed %v after the node arrived, want less than a new hold of %v", placedAfter, graceRunnerTestPeriod)
	}
	if startedAfter := storedValueOrEmpty(ctx, factStore, types.KeyDerivedSchedulerInitialPlacementGraceStartedAt()); startedAfter != "" && startedAfter != startedBefore {
		t.Errorf("grace start changed from %q to %q: a new hold began", startedBefore, startedAfter)
	}
}
