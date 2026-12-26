// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// markReadStore counts Gets and fails those of keys with failSuffix.
type markReadStore struct {
	store.StateStore
	reads      int    // reads counts the Get calls
	failSuffix string // failSuffix makes a Get of such a key fail; "" fails none
}

// Get counts the read and fails it when asked to.
func (counting *markReadStore) Get(ctx context.Context, key string) (*store.Fact, error) {
	counting.reads++
	if counting.failSuffix != "" && strings.HasSuffix(key, counting.failSuffix) {
		return nil, errors.New("store unavailable")
	}
	return counting.StateStore.Get(ctx, key)
}

// TestNodeFailureMarkAndStatefulInstance: the mark does not stop the stateful instance that is placed on the
// node, and everything else acts as before (M356, correctness finding C3).
func TestNodeFailureMarkAndStatefulInstance(t *testing.T) {
	const id = "db-0"
	mark := types.KeyDerivedInstanceNodeFailure(id)
	stopped := types.KeyDerivedInstanceControllerStopped(id)
	declared := types.KeyEffectiveServiceStateful("db")
	for _, testCase := range []struct {
		name       string   // name of the case
		keys       []string // keys are set to "true"
		ordinal    bool     // ordinal gives the instance an ordinal
		failSuffix string   // failSuffix makes reads of such keys fail
		runs       bool     // runs is whether the agent still counts the instance as one to run
	}{
		{name: "declared stateful", keys: []string{mark, declared}, runs: true},
		{name: "ordinal", keys: []string{mark}, ordinal: true, runs: true},
		{name: "stateless", keys: []string{mark}},
		{name: "stateful and controller_stopped", keys: []string{mark, declared, stopped}},
		{name: "stateful and evicted", keys: []string{mark, declared, types.KeyDerivedNodeDrainEvict("node-1", id)}},
		{name: "unreadable stateful fact", keys: []string{mark, declared}, failSuffix: "/stateful", runs: true},
		{name: "unreadable ordinal", keys: []string{mark}, ordinal: true, failSuffix: "/ordinal", runs: true},
		{name: "no mark", keys: []string{declared}, runs: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			ctx := context.Background()
			memoryStore := store.NewMemoryStore()
			defer func() { _ = memoryStore.Close() }()
			facts := map[string]string{types.ScanPlacementsForNode("node-1") + id: id,
				types.KeyObservedInstanceService(id): "db"}
			for _, key := range testCase.keys {
				facts[key] = "true"
			}
			if testCase.ordinal {
				facts[types.KeyObservedInstanceOrdinal(id)] = "0"
			}
			for key, value := range facts {
				if _, putError := memoryStore.Put(ctx, key, []byte(value)); putError != nil {
					t.Fatal(putError)
				}
			}
			nodeAgent := New("node-1", &markReadStore{StateStore: memoryStore, failSuffix: testCase.failSuffix},
				runtime.NewSimulatorRuntime())

			placed, scanError := nodeAgent.findInstancesPlacedOnThisNode(ctx)
			if scanError != nil {
				t.Fatal(scanError)
			}
			if runs := len(placed) == 1; runs != testCase.runs {
				t.Errorf("instance to run = %v, want %v", runs, testCase.runs)
			}
		})
	}

	t.Run("no extra reads without the mark", func(t *testing.T) {
		memoryStore := store.NewMemoryStore()
		defer func() { _ = memoryStore.Close() }()
		counting := &markReadStore{StateStore: memoryStore}
		New("node-1", counting, runtime.NewSimulatorRuntime()).isInstanceMarkedForSkip(context.Background(), id)
		if counting.reads != 2 {
			t.Errorf("%d reads for an unmarked instance, want 2", counting.reads)
		}
	})
}

// TestReturningNodeKeepsItsStatefulContainer: a node that comes back keeps the container that waited, whether
// its agent acts before or after the controllers clear the mark (M356, C3).
func TestReturningNodeKeepsItsStatefulContainer(t *testing.T) {
	instanceID := statefulInstanceID("0")
	for _, agentFirst := range []bool{true, false} {
		name := "controllers_first"
		if agentFirst {
			name = "agent_first"
		}
		t.Run(name, func(t *testing.T) {
			cluster := newExclusiveCluster(t, false, "node-1", "node-2")
			declareStateful(t, cluster)
			_, lostNode := cluster.startFirstInstance(t)
			before := identityOf(cluster, instanceID)
			startedAt := cluster.value(types.KeyObservedInstanceStartedAt(instanceID))
			lostNode.down = true
			cluster.clockOffset += lossAdvance
			cluster.settle(t)
			if cluster.value(types.KeyDerivedInstanceNodeFailure(instanceID)) == "" {
				t.Fatal("setup: the instance is not marked")
			}

			lostNode.down = false
			if agentFirst {
				runVolumeGateCycles(t, lostNode.nodeAgent, 3)
				assertRuns(t, cluster, instanceID)
				if _, stops := lostNode.runtime.stopsOf(instanceID); stops != 0 {
					t.Errorf("the agent stopped the container %d times", stops)
				}
			}
			cluster.settle(t)

			assertRuns(t, cluster, instanceID)
			after := identityOf(cluster, instanceID)
			if after != before || cluster.value(types.KeyObservedInstanceStartedAt(instanceID)) != startedAt {
				t.Errorf("the container changed: %+v, was %+v", after, before)
			}
			if _, stops := lostNode.runtime.stopsOf(instanceID); stops != 0 {
				t.Errorf("the container was stopped %d times", stops)
			}
			cluster.recorder.assertNoOverlap(t)
		})
	}
}
