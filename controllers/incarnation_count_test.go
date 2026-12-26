// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"context"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// TestReCreationIsCountedOnce: M339, the instance controller evaluates the same
// facts twice before it sees its own write: the number grows by one. New IDs
// get none, and an ID with only the agent's copy still grows.
func TestReCreationIsCountedOnce(t *testing.T) {
	const recordedKey, startedKey = "derived/instance/db-0/incarnation", "observed/instance/db-0/incarnation"
	cases := []struct {
		name         string            // name names the case.
		earlierFacts map[string]string // earlierFacts are db-0's facts before the reconcile.
		wantRecorded string            // wantRecorded is derived incarnation afterwards ("": none).
	}{
		{name: "new ID gets no number", wantRecorded: ""},
		{name: "first re-creation", earlierFacts: map[string]string{
			types.KeyObservedInstanceService("db-0"): "db", types.KeyObservedInstanceState("db-0"): "stopped"}, wantRecorded: "1"},
		{name: "stopped with incarnation 1", earlierFacts: map[string]string{
			types.KeyObservedInstanceService("db-0"): "db", types.KeyObservedInstanceState("db-0"): "stopped",
			recordedKey: "1", startedKey: "1"}, wantRecorded: "2"},
		{name: "failed by its node", earlierFacts: map[string]string{
			types.KeyObservedInstanceService("db-0"): "db", types.KeyObservedInstanceState("db-0"): "running",
			types.KeyDerivedInstanceControllerStopped("db-0"): "true", recordedKey: "4"}, wantRecorded: "5"},
		{name: "only the observed copy is left", earlierFacts: map[string]string{startedKey: "3"}, wantRecorded: "4"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			ctx := context.Background()
			factStore := store.NewMemoryStore()
			t.Cleanup(func() { factStore.Close() })
			factStore.Put(ctx, types.KeyEffectiveServiceInstances("db"), []byte("1"))
			factStore.Put(ctx, types.KeyEffectiveServiceStateful("db"), []byte("true"))
			for key, value := range testCase.earlierFacts {
				factStore.Put(ctx, key, []byte(value))
			}
			instanceController := NewInstanceController()
			controllerRunner := NewRunner(factStore, instanceController)
			scannedFacts, scanError := controllerRunner.scanFactsForController(ctx, instanceController)
			if scanError != nil {
				t.Fatal(scanError)
			}
			store.SortFacts(scannedFacts) // as the runner does before a reconcile
			committed := 0
			for range 2 {
				changes, reconcileError := instanceController.Reconcile(ctx, scannedFacts)
				if reconcileError != nil {
					t.Fatal(reconcileError)
				}
				changes, capError := controllerRunner.validateAndCapChanges(instanceController.Name(), changes, nil)
				if capError != nil {
					t.Fatal(capError)
				}
				compares, operations, buildError := controllerRunner.buildReconciliationTransaction(instanceController.Name(), changes, nil, scannedFacts)
				if buildError != nil {
					t.Fatal(buildError)
				}
				succeeded, transactionError := factStore.Transaction(ctx, compares, operations, nil)
				if transactionError != nil {
					t.Fatal(transactionError)
				}
				if succeeded {
					committed++
				}
			}
			// A fresh evaluation of the committed facts changes no number.
			if cycleError := controllerRunner.executeReconciliationCycle(ctx, instanceController, nil); cycleError != nil {
				t.Fatal(cycleError)
			}
			if committed != 1 {
				t.Errorf("committed %d evaluations of the same facts, want 1", committed)
			}
			recorded := ""
			if fact, getError := factStore.Get(ctx, recordedKey); getError == nil {
				recorded = string(fact.Value)
			}
			if recorded != testCase.wantRecorded {
				t.Errorf("recorded incarnation = %q, want %q", recorded, testCase.wantRecorded)
			}
		})
	}
}
