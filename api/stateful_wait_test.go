// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/types"
)

// TestManualGCKeepsStatefulInstanceOfUnreachableNode: spec stateful-identity, "Garbage collection is no way
// around", for cca gc instances (M356).
func TestManualGCKeepsStatefulInstanceOfUnreachableNode(t *testing.T) {
	for _, testCase := range []struct {
		name      string          // name of the case
		nodeState types.NodeState // nodeState is the state of the instance's node
		stateful  bool            // stateful says whether the service is declared stateful
		collected bool            // collected is whether the instance is deleted
	}{
		{name: "stateful_unreachable", nodeState: types.NodeUnreachable, stateful: true},
		{name: "stateful_alive", nodeState: types.NodeAlive, stateful: true, collected: true},
		{name: "stateless_unreachable", nodeState: types.NodeUnreachable, collected: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newManualGCFixture(t, map[string]string{"web-s1": "web"})
			facts := map[string]string{types.KeyObservedNodeState(fixtureNodeID): string(testCase.nodeState)}
			if testCase.stateful {
				facts[types.KeyEffectiveServiceStateful("web")] = "true"
			}
			putFacts(t, fixture.rawStore, facts)

			if got := slices.Contains(fixture.runManualGC(t), "web-s1"); got != testCase.collected {
				t.Errorf("collected = %v, want %v", got, testCase.collected)
			}
			_, placementError := fixture.rawStore.Get(context.Background(), types.KeyPlacementInstance("web-s1"))
			if (placementError != nil) != testCase.collected {
				t.Errorf("placement read error = %v", placementError)
			}
		})
	}
}

// TestUnreachableStatefulInstanceStatusReason: spec stateful-identity, "shown as failed with a reason that
// names the node" (M356).
func TestUnreachableStatefulInstanceStatusReason(t *testing.T) {
	fixture := newManualGCFixture(t, map[string]string{"web-0": "web"}, "web-0")
	factStore := fixture.rawStore
	putFacts(t, factStore, map[string]string{
		types.KeyEffectiveServiceStateful("web"):           "true",
		types.KeyObservedNodeState(fixtureNodeID):          string(types.NodeUnreachable),
		types.KeyDerivedInstanceNodeFailure("web-0"):       "true",
		types.KeyObservedInstanceStatusReason("web-0"):     "running",
		types.KeyDerivedInstanceControllerStopped("web-0"): "",
	})
	wantReason := "waiting for node " + fixtureNodeID + ", which is unreachable"

	snapshot, loadError := loadStatusFactSnapshot(context.Background(), factStore)
	if loadError != nil {
		t.Fatal(loadError)
	}
	instance, readError := types.ReadInstance(context.Background(), factStore, "web-0")
	if readError != nil {
		t.Fatal(readError)
	}
	shown := buildInstanceStatus(snapshot, *instance)
	if shown.State != string(types.InstanceFailed) || !strings.Contains(shown.StatusReason, wantReason) {
		t.Errorf("status shows %q: %q", shown.State, shown.StatusReason)
	}
	described, describeError := buildInstanceDescribe(context.Background(), factStore, types.NewEventLog(factStore, 10), "web-0")
	if describeError != nil || !strings.Contains(described.StatusReason, wantReason) {
		t.Errorf("describe instance: %v %+v", describeError, described)
	}
	for _, summary := range collectInstancesPlacedOnNode(context.Background(), factStore, fixtureNodeID) {
		if !strings.Contains(summary.StatusReason, wantReason) {
			t.Errorf("describe node shows %q", summary.StatusReason)
		}
	}

	putFacts(t, factStore, map[string]string{
		types.KeyObservedNodeState(fixtureNodeID):    string(types.NodeAlive),
		types.KeyDerivedInstanceNodeFailure("web-0"): "",
	})
	if reason := instanceStatusReason(storeFactReader(context.Background(), factStore), *instance); reason != "running" {
		t.Errorf("after the node is back the reason is %q, want the recorded one", reason)
	}
}
