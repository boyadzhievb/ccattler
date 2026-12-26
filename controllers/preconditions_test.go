// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
)

// scriptedController returns fixed changes from a full and a delta reconcile.
type scriptedController struct {
	full  []Change // full is what Reconcile proposes.
	delta []Change // delta is what ReconcileDelta proposes.
}

// Name returns a name without a declared write domain.
func (scripted *scriptedController) Name() string { return "scripted-test" }

// Watch returns the prefixes of the preconditions and of the changes.
func (scripted *scriptedController) Watch() []string { return []string{"desired/", "out/"} }

// Reconcile returns the full changes.
func (scripted *scriptedController) Reconcile(context.Context, []store.Fact) ([]Change, error) {
	return scripted.full, nil
}

// ReconcileDelta returns the delta changes.
func (scripted *scriptedController) ReconcileDelta(context.Context, []store.Fact, []store.Event) ([]Change, error) {
	return scripted.delta, nil
}

// put returns a put change in groupID that requires the keys to be missing.
func put(groupID, key string, requiredMissing ...string) Change {
	change := Change{Type: store.OpPut, Key: key, Value: []byte("v"), Group: groupID}
	for _, requiredKey := range requiredMissing {
		change.Preconditions = append(change.Preconditions, store.Compare{Key: requiredKey})
	}
	return change
}

// runScripted runs one cycle and returns the stored keys under out/.
func runScripted(t *testing.T, factStore *store.MemoryStore, controller Controller, deltaEvents []store.Event) map[string]bool {
	t.Helper()
	if cycleError := NewRunner(factStore, controller).executeReconciliationCycle(context.Background(), controller, deltaEvents); cycleError != nil {
		t.Fatal(cycleError)
	}
	facts, scanError := factStore.Scan(context.Background(), "out/")
	if scanError != nil {
		t.Fatal(scanError)
	}
	written := map[string]bool{}
	for _, fact := range facts {
		written[fact.Key] = true
	}
	return written
}

// newStoreWithBlocker returns a store that holds desired/blocker and out/same.
func newStoreWithBlocker(t *testing.T) *store.MemoryStore {
	t.Helper()
	factStore := store.NewMemoryStore()
	t.Cleanup(func() { _ = factStore.Close() })
	for _, key := range []string{"desired/blocker", "out/same"} {
		if _, putError := factStore.Put(context.Background(), key, []byte("v")); putError != nil {
			t.Fatal(putError)
		}
	}
	return factStore
}

// TestPreconditionRefusesTheWholeGroup: an unmet precondition of one change
// keeps its group out, also when that change itself is filtered out.
func TestPreconditionRefusesTheWholeGroup(t *testing.T) {
	cases := []struct {
		name    string   // name is how the precondition is carried.
		changes []Change // changes is the proposal.
	}{
		{"one member", []Change{put("g", "out/a", "desired/blocker"), put("g", "out/b")}},
		{"ungrouped", []Change{put("", "out/a", "desired/blocker")}},
		{"member dropped as unchanged", []Change{put("g", "out/same", "desired/blocker"), put("g", "out/b")}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			written := runScripted(t, newStoreWithBlocker(t), &scriptedController{full: testCase.changes}, nil)
			if len(written) != 1 {
				t.Errorf("written %v, want only out/same", written)
			}
		})
	}
}

// TestPreconditionOfDroppedChangeStays: a change outside the write domain is
// dropped, its precondition still holds for the rest of its group.
func TestPreconditionOfDroppedChangeStays(t *testing.T) {
	factStore := newStoreWithBlocker(t)
	changes := []Change{put("g", "outside/a", "desired/blocker"), put("g", "placement/instance/x")}
	controller := &namedController{scriptedController{full: changes}}
	runScripted(t, factStore, controller, nil)
	if _, getError := factStore.Get(context.Background(), "placement/instance/x"); !errors.Is(getError, store.ErrKeyNotFound) {
		t.Errorf("placement written without the group's precondition: %v", getError)
	}
}

// namedController is a scripted controller with the scheduler's write domain.
type namedController struct{ scriptedController }

// Name returns the scheduler's name.
func (named *namedController) Name() string { return "scheduler" }

// TestDeltaPathHonoursPreconditions: a refused delta proposal is planned again
// by the full reconcile.
func TestDeltaPathHonoursPreconditions(t *testing.T) {
	controller := &scriptedController{
		delta: []Change{put("", "out/refused", "desired/blocker")},
		full:  []Change{put("", "out/full", "desired/nothing")},
	}
	written := runScripted(t, newStoreWithBlocker(t), controller, []store.Event{{Type: store.EventPut}})
	if written["out/refused"] || !written["out/full"] {
		t.Errorf("written %v, want out/full and not out/refused", written)
	}
}

// TestContradictingPreconditionsAreAnError: two revisions for one key, or one
// that contradicts the change's own compare, commit nothing.
func TestContradictingPreconditionsAreAnError(t *testing.T) {
	other := put("h", "out/b")
	other.Preconditions = []store.Compare{{Key: "desired/blocker", Revision: 9}}
	ownKey := put("", "out/same")
	ownKey.Value = []byte("changed")
	ownKey.Preconditions = []store.Compare{{Key: "out/same"}}
	for name, changes := range map[string][]Change{
		"two changes": {put("g", "out/a", "desired/blocker"), other},
		"own key":     {ownKey},
	} {
		t.Run(name, func(t *testing.T) {
			factStore := newStoreWithBlocker(t)
			controller := &scriptedController{full: changes}
			cycleError := NewRunner(factStore, controller).executeReconciliationCycle(context.Background(), controller, nil)
			if !errors.Is(cycleError, errContradictingPreconditions) {
				t.Fatalf("error %v, want contradicting preconditions", cycleError)
			}
		})
	}
}

// placementGroups returns groups of two puts, each requiring its own keys.
func placementGroups(groupCount, keysPerGroup int) []Change {
	var changes []Change
	for group := range groupCount {
		groupID := fmt.Sprintf("g%02d", group)
		var required []string
		for index := range keysPerGroup {
			required = append(required, fmt.Sprintf("desired/node/%s-%d", groupID, index))
		}
		changes = append(changes, put(groupID, "out/"+groupID+"/a", required...), put(groupID, "out/"+groupID+"/b", required...))
	}
	return changes
}

// TestCappingCountsPreconditions: preconditions take room in the transaction,
// whole groups wait, and without preconditions the cap is as before.
func TestCappingCountsPreconditions(t *testing.T) {
	cases := []struct {
		name         string // name is the shape of the proposal.
		keysPerGroup int    // keysPerGroup is the distinct precondition keys per group.
		wantWritten  int    // wantWritten is the changes the first cycle commits.
	}{
		{"none", 0, MaxTransactionChanges},
		{"one per group", 1, 50},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			factStore := newStoreWithBlocker(t)
			controller := &scriptedController{full: placementGroups(30, testCase.keysPerGroup)}
			// 25 groups: 50 changes * 2 + 25 keys = 125; 26 groups would be 130.
			if written := runScripted(t, factStore, controller, nil); len(written)-1 != testCase.wantWritten {
				t.Errorf("%d written, want %d", len(written)-1, testCase.wantWritten)
			}
		})
	}
}

// TestGroupThatNeverFitsIsAnError: a group whose preconditions can never fit
// is reported, not committed without them.
func TestGroupThatNeverFitsIsAnError(t *testing.T) {
	controller := &scriptedController{full: placementGroups(1, etcdTransactionOperationLimit)}
	factStore := newStoreWithBlocker(t)
	if cycleError := NewRunner(factStore, controller).executeReconciliationCycle(context.Background(), controller, nil); cycleError == nil {
		t.Fatal("want an error for a group that can never be committed")
	}
}
