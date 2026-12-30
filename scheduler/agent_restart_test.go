// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// agent_restart_test.go checks that an instance pending for an agent restart is not chosen meanwhile (M379 D8).
package scheduler

import (
	"context"
	"slices"
	"testing"

	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// TestRebalanceDoesNotMovePendingInstance: a pending instance is not moved, the running ones beside it are.
func TestRebalanceDoesNotMovePendingInstance(t *testing.T) {
	facts := buildRebalanceFitFacts(6, "8192")
	for index := range facts {
		if facts[index].Key == types.KeyObservedInstanceState("web-00") {
			facts[index].Value = []byte(types.InstancePending)
		}
	}

	moved := reconcileRebalanceFitFacts(t, facts)

	if len(moved) == 0 {
		t.Fatal("setup: nothing is moved")
	}
	if slices.Contains(moved, "web-00") {
		t.Errorf("moved %v, want the pending web-00 left where it is", moved)
	}
}

// TestSchedulerDoesNotPreemptPendingInstance: a pending instance is no preemption victim, a running one is.
func TestSchedulerDoesNotPreemptPendingInstance(t *testing.T) {
	for victimState, wantStopped := range map[string]bool{"running": true, "pending": false} {
		if got := preemptsVictim(t, victimState); got != wantStopped {
			t.Errorf("a %s instance preempted = %v, want %v", victimState, got, wantStopped)
		}
	}
}

// preemptsVictim reports whether the scheduler stops the low-priority instance in the state for an urgent one.
func preemptsVictim(t *testing.T, victimState string) bool {
	t.Helper()
	facts := buildFacts(
		kv(types.KeyDesiredServicePriority("urgent"), "900"),
		kv(types.KeyDesiredServiceResourcesMemory("urgent"), "768Mi"),
		kv(types.KeyObservedInstanceService("urgent-1"), "urgent"),
		kv(types.KeyObservedInstanceState("urgent-1"), "pending"),
		kv(types.KeyDesiredServicePriority("medium"), "10"),
		kv(types.KeyDesiredServiceResourcesMemory("medium"), "1Gi"),
		kv(types.KeyObservedInstanceService("medium-1"), "medium"),
		kv(types.KeyObservedInstanceState("medium-1"), victimState),
		kv(types.KeyPlacementInstance("medium-1"), "node-1"),
		kv(types.KeyObservedNodeState("node-1"), "alive"),
		kv(types.KeyObservedNodeAvailableCPU("node-1"), "4000"),
		kv(types.KeyObservedNodeAvailableMemory("node-1"), "1024"),
	)

	changes, reconcileError := newTestScheduler().Reconcile(context.Background(), facts)

	if reconcileError != nil {
		t.Fatal(reconcileError)
	}
	return slices.ContainsFunc(changes, func(change controllers.Change) bool {
		return change.Type == store.OpPut && change.Key == types.KeyDerivedInstanceControllerStopped("medium-1")
	})
}
