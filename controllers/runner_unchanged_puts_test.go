// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
)

// The keys of the unchanged-put test controller (spec fact-store-writes).
const (
	unchangedPutTestPrefix = "derived/x/"  // unchangedPutTestPrefix is what the controller watches
	unchangedPutTestKey    = "derived/x/a" // unchangedPutTestKey is stored with the value the controller proposes
	newPutTestKey          = "derived/x/b" // newPutTestKey is absent before the reconcile
)

// operationRecordingStore records the success branch of every Transaction
// call, so a test sees what the runner sent, unchanged puts included.
type operationRecordingStore struct {
	store.StateStore              // StateStore serves every call
	mutex            sync.Mutex   // mutex guards transactions
	transactions     [][]store.Op // transactions are the success branches sent so far
}

// Transaction records the call's operations, then delegates.
func (recordingStore *operationRecordingStore) Transaction(ctx context.Context, compares []store.Compare, onSuccess []store.Op, onFailure []store.Op) (bool, error) {
	recordingStore.mutex.Lock()
	recordingStore.transactions = append(recordingStore.transactions, slices.Clone(onSuccess))
	recordingStore.mutex.Unlock()
	return recordingStore.StateStore.Transaction(ctx, compares, onSuccess, onFailure)
}

// sentTransactions returns the success branches sent so far.
func (recordingStore *operationRecordingStore) sentTransactions() [][]store.Op {
	recordingStore.mutex.Lock()
	defer recordingStore.mutex.Unlock()
	return slices.Clone(recordingStore.transactions)
}

// unchangedPutController proposes fixed changes under derived/x/ and counts
// its post-commit runs (a PostCommitController with a pending operation).
type unchangedPutController struct {
	proposedChanges []Change // proposedChanges is what every Reconcile returns
	postCommitRuns  int      // postCommitRuns counts ExecutePostCommitOperations calls
}

// Name returns the test controller's name.
func (controller *unchangedPutController) Name() string { return "unchanged-put-test" }

// Watch returns derived/x/.
func (controller *unchangedPutController) Watch() []string { return []string{unchangedPutTestPrefix} }

// Reconcile returns the fixed changes.
func (controller *unchangedPutController) Reconcile(_ context.Context, _ []store.Fact) ([]Change, error) {
	return slices.Clone(controller.proposedChanges), nil
}

// ExecutePostCommitOperations counts the run of the pending operation.
func (controller *unchangedPutController) ExecutePostCommitOperations(_ context.Context) error {
	controller.postCommitRuns++
	return nil
}

// TestRunnerDropsUnchangedPuts: spec fact-store-writes, "The runner does not
// commit unchanged puts" (M266 D2). A put of a scanned key with its stored
// value is dropped; when nothing is left no transaction is sent and the
// pending post-commit operation still runs.
func TestRunnerDropsUnchangedPuts(t *testing.T) {
	setupRunner := func(t *testing.T, proposedChanges []Change) (*store.MemoryStore, *operationRecordingStore, *unchangedPutController, *Runner, <-chan store.Event) {
		t.Helper()
		memoryStore := store.NewMemoryStore()
		t.Cleanup(func() { memoryStore.Close() })
		_, _ = memoryStore.Put(t.Context(), unchangedPutTestKey, []byte("1"))
		eventChannel, watchError := memoryStore.Watch(t.Context(), unchangedPutTestPrefix, store.WatchOption{Prefix: true})
		if watchError != nil {
			t.Fatal(watchError)
		}
		recordingStore := &operationRecordingStore{StateStore: memoryStore}
		controller := &unchangedPutController{proposedChanges: proposedChanges}
		return memoryStore, recordingStore, controller, NewRunner(recordingStore, controller), eventChannel
	}
	unchangedPut := Change{Type: store.OpPut, Key: unchangedPutTestKey, Value: []byte("1")}
	t.Run("unchanged and new put", func(t *testing.T) {
		memoryStore, recordingStore, controller, runner, eventChannel := setupRunner(t,
			[]Change{unchangedPut, {Type: store.OpPut, Key: newPutTestKey, Value: []byte("2")}})
		if _, reconcileError := runner.attemptSingleReconciliation(t.Context(), controller, nil); reconcileError != nil {
			t.Fatal(reconcileError)
		}
		for transactionIndex, operations := range recordingStore.sentTransactions() {
			if slices.ContainsFunc(operations, func(operation store.Op) bool { return operation.Key == unchangedPutTestKey }) {
				t.Errorf("transaction %d sent a put of the unchanged %s", transactionIndex, unchangedPutTestKey)
			}
		}
		if storedFact, getError := memoryStore.Get(t.Context(), newPutTestKey); getError != nil || string(storedFact.Value) != "2" {
			t.Errorf("%s not written: %v", newPutTestKey, getError)
		}
		for pending := true; pending; {
			select {
			case event := <-eventChannel:
				if event.Fact.Key == unchangedPutTestKey {
					t.Errorf("watch event for the unchanged %s", unchangedPutTestKey)
				}
			default:
				pending = false
			}
		}
	})
	t.Run("nothing left", func(t *testing.T) {
		_, recordingStore, controller, runner, eventChannel := setupRunner(t, []Change{unchangedPut})
		if _, reconcileError := runner.attemptSingleReconciliation(t.Context(), controller, nil); reconcileError != nil {
			t.Fatal(reconcileError)
		}
		if sent := recordingStore.sentTransactions(); len(sent) > 0 {
			t.Errorf("%d transactions sent for only unchanged puts, want 0: %v", len(sent), sent)
		}
		if controller.postCommitRuns != 1 {
			t.Errorf("post-commit operations ran %d times, want 1", controller.postCommitRuns)
		}
		select {
		case event := <-eventChannel:
			t.Errorf("watch event for %s: the controller would wake itself", event.Fact.Key)
		default:
		}
	})
}
