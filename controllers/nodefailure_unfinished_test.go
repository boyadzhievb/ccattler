// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"fmt"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// TestNodeFailureMarksEveryUnfinishedInstance: on a dead node everything but a stopped or failed instance
// is marked, within the cycle's limit (M370).
func TestNodeFailureMarksEveryUnfinishedInstance(t *testing.T) {
	states := map[types.InstanceState]bool{
		types.InstancePending: true, types.InstanceStarting: true, types.InstanceRunning: true,
		types.InstancePulling: true, types.InstanceImagePullBackoff: true, types.InstanceWaitingForSecrets: true,
		types.InstanceCrashLoopBackoff: true, types.InstanceFailed: false, types.InstanceStopped: false,
	}
	var facts []store.Fact
	for state := range states {
		instanceID := "web-" + string(state)
		facts = append(facts, store.Fact{Key: types.KeyPlacementInstance(instanceID), Value: []byte("node-1")},
			store.Fact{Key: types.KeyObservedInstanceState(instanceID), Value: []byte(state)})
	}
	store.SortFacts(facts)

	marked := make(map[string]bool)
	for _, change := range markInstancesOnUnreachableNodesAsFailed(facts, map[string]bool{"node-1": true}, len(states)) {
		marked[change.Key] = true
	}
	for state, want := range states {
		if got := marked[types.KeyDerivedInstanceNodeFailure("web-"+string(state))]; got != want {
			t.Errorf("an instance in %s: marked=%v, want %v", state, got, want)
		}
	}
	controller := NewNodeFailureController()
	controller.MaxTotalChangesPerCycle = 3
	facts = append(facts, store.Fact{Key: types.KeyLeaseNode("node-1"), Value: []byte(fmt.Sprint(time.Now().Add(-time.Hour).UnixMilli()))},
		store.Fact{Key: types.KeyObservedNodeState("node-1"), Value: []byte(types.NodeUnreachable)})
	store.SortFacts(facts)
	changes, reconcileError := controller.Reconcile(t.Context(), facts)
	if reconcileError != nil || len(changes) != 3 {
		t.Errorf("%d changes, %v; want the limit of 3", len(changes), reconcileError)
	}
}
