// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
)

// snapshotTestAlphaPrefix and snapshotTestBetaPrefix are the two prefixes the
// M265 snapshot tests watch; snapshotTestAlphaKey and snapshotTestBetaKey are
// the facts an atomic change sets together.
const (
	snapshotTestAlphaPrefix = "alpha/"
	snapshotTestBetaPrefix  = "beta/"
	snapshotTestAlphaKey    = "alpha/item"
	snapshotTestBetaKey     = "beta/item"
)

// atomicChangeInjectionPoint names where, within the runner's read of a
// controller's watched prefixes, the interleaving store commits its change.
type atomicChangeInjectionPoint string

const (
	// injectBeforeFirstPrefix commits when the read starts, before any prefix is read.
	injectBeforeFirstPrefix atomicChangeInjectionPoint = "before the first prefix"
	// injectBetweenPrefixes commits after alpha/ is read and before beta/ is
	// (per-prefix reads), or concurrently with the one snapshot read.
	injectBetweenPrefixes atomicChangeInjectionPoint = "between prefixes"
	// injectAfterLastPrefix commits after every prefix is read, before the read returns.
	injectAfterLastPrefix atomicChangeInjectionPoint = "after the last prefix"
)

// interleavingStore wraps a store and, once, commits alpha/item=2 and
// beta/item=2 in one transaction at its injection point inside the runner's
// read call. It counts the injections so a test can prove the write happened.
type interleavingStore struct {
	store.StateStore
	// injectionPoint is where in the read the atomic change is committed.
	injectionPoint atomicChangeInjectionPoint
	// armed is true until the change has been injected once.
	armed atomic.Bool
	// injectionsDuringRead counts atomic changes committed inside a read call.
	injectionsDuringRead atomic.Int32
}

// newInterleavingStore wraps innerStore, armed to inject once at injectionPoint.
func newInterleavingStore(innerStore store.StateStore, injectionPoint atomicChangeInjectionPoint) *interleavingStore {
	interleaving := &interleavingStore{StateStore: innerStore, injectionPoint: injectionPoint}
	interleaving.armed.Store(true)
	return interleaving
}

// commitAtomicChangeOnce commits alpha/item=2 and beta/item=2 in one
// transaction the first time it is called, and records the injection.
func (interleaving *interleavingStore) commitAtomicChangeOnce(ctx context.Context) {
	if !interleaving.armed.CompareAndSwap(true, false) {
		return
	}
	committed, transactionError := interleaving.Transaction(ctx, nil, []store.Op{
		{Type: store.OpPut, Key: snapshotTestAlphaKey, Value: []byte("2")},
		{Type: store.OpPut, Key: snapshotTestBetaKey, Value: []byte("2")},
	}, nil)
	if transactionError == nil && committed {
		interleaving.injectionsDuringRead.Add(1)
	}
}

// ScanWithRevision injects at the per-prefix read points (the read before
// M265): before alpha/, before beta/, or after beta/.
func (interleaving *interleavingStore) ScanWithRevision(ctx context.Context, prefix string) (*store.ScanResult, error) {
	injectBeforeThisPrefix := (interleaving.injectionPoint == injectBeforeFirstPrefix && prefix == snapshotTestAlphaPrefix) ||
		(interleaving.injectionPoint == injectBetweenPrefixes && prefix == snapshotTestBetaPrefix)
	if injectBeforeThisPrefix {
		interleaving.commitAtomicChangeOnce(ctx)
	}
	scanResult, scanError := interleaving.StateStore.ScanWithRevision(ctx, prefix)
	if interleaving.injectionPoint == injectAfterLastPrefix && prefix == snapshotTestBetaPrefix {
		interleaving.commitAtomicChangeOnce(ctx)
	}
	return scanResult, scanError
}

// ScanPrefixesAtOneRevision injects inside the one snapshot read: before it
// is delegated, concurrently with it, or after it returned and before this
// call returns. The concurrent writer always finishes before the call returns.
func (interleaving *interleavingStore) ScanPrefixesAtOneRevision(ctx context.Context, prefixes []string) (*store.ScanResult, error) {
	switch interleaving.injectionPoint {
	case injectBeforeFirstPrefix:
		interleaving.commitAtomicChangeOnce(ctx)
		return interleaving.StateStore.ScanPrefixesAtOneRevision(ctx, prefixes)
	case injectBetweenPrefixes:
		var concurrentWriter sync.WaitGroup
		concurrentWriter.Add(1)
		go func() {
			defer concurrentWriter.Done()
			interleaving.commitAtomicChangeOnce(ctx)
		}()
		scanResult, scanError := interleaving.StateStore.ScanPrefixesAtOneRevision(ctx, prefixes)
		concurrentWriter.Wait()
		return scanResult, scanError
	default:
		scanResult, scanError := interleaving.StateStore.ScanPrefixesAtOneRevision(ctx, prefixes)
		interleaving.commitAtomicChangeOnce(ctx)
		return scanResult, scanError
	}
}

// factSetRecordingController watches alpha/ and beta/ and records every fact
// set the runner gives it. It proposes no changes.
type factSetRecordingController struct {
	// recordMutex guards recordedFactSets.
	recordMutex sync.Mutex
	// recordedFactSets holds the facts of each Reconcile call, in call order.
	recordedFactSets [][]store.Fact
}

// Name returns the recording controller's name.
func (recordingController *factSetRecordingController) Name() string {
	return "snapshot-recorder"
}

// Watch returns the two prefixes an atomic change spans.
func (recordingController *factSetRecordingController) Watch() []string {
	return []string{snapshotTestAlphaPrefix, snapshotTestBetaPrefix}
}

// Reconcile records a copy of the facts and proposes nothing.
func (recordingController *factSetRecordingController) Reconcile(_ context.Context, facts []store.Fact) ([]Change, error) {
	recordingController.recordMutex.Lock()
	defer recordingController.recordMutex.Unlock()
	recordingController.recordedFactSets = append(recordingController.recordedFactSets, append([]store.Fact(nil), facts...))
	return nil, nil
}

// factValueByKey returns the value of key in facts, or "" when absent.
func factValueByKey(facts []store.Fact, key string) string {
	for _, fact := range facts {
		if fact.Key == key {
			return string(fact.Value)
		}
	}
	return ""
}

// TestReconcileNeverSeesHalfOfAnAtomicChange commits alpha/item and beta/item
// together at each point of the runner's read and asserts every reconcile sees
// both old or both new values, never one of each (M265, C1).
func TestReconcileNeverSeesHalfOfAnAtomicChange(t *testing.T) {
	for _, injectionPoint := range []atomicChangeInjectionPoint{
		injectBeforeFirstPrefix, injectBetweenPrefixes, injectAfterLastPrefix,
	} {
		t.Run(string(injectionPoint), func(t *testing.T) {
			ctx := context.Background()
			memoryStore := store.NewMemoryStore()
			defer memoryStore.Close()
			memoryStore.Put(ctx, snapshotTestAlphaKey, []byte("1"))
			memoryStore.Put(ctx, snapshotTestBetaKey, []byte("1"))

			interleaving := newInterleavingStore(memoryStore, injectionPoint)
			recordingController := &factSetRecordingController{}
			controllerRunner := NewRunner(interleaving, recordingController)

			if cycleError := controllerRunner.executeReconciliationCycle(ctx, recordingController, nil); cycleError != nil {
				t.Fatalf("reconcile failed: %v", cycleError)
			}

			if injections := interleaving.injectionsDuringRead.Load(); injections != 1 {
				t.Fatalf("expected the atomic change injected once during the read, got %d", injections)
			}
			alphaFact, _ := memoryStore.Get(ctx, snapshotTestAlphaKey)
			betaFact, _ := memoryStore.Get(ctx, snapshotTestBetaKey)
			if string(alphaFact.Value) != "2" || string(betaFact.Value) != "2" {
				t.Fatalf("injected change not committed: alpha=%s beta=%s", alphaFact.Value, betaFact.Value)
			}

			recordingController.recordMutex.Lock()
			defer recordingController.recordMutex.Unlock()
			if len(recordingController.recordedFactSets) == 0 {
				t.Fatal("controller was never reconciled")
			}
			for reconcileIndex, factSet := range recordingController.recordedFactSets {
				alphaValue := factValueByKey(factSet, snapshotTestAlphaKey)
				betaValue := factValueByKey(factSet, snapshotTestBetaKey)
				if alphaValue != betaValue {
					t.Errorf("reconcile %d saw half of an atomic change: alpha/item=%s beta/item=%s",
						reconcileIndex, alphaValue, betaValue)
				}
			}
		})
	}
}

// errSnapshotReadUnavailable is the read failure failingReadStore returns.
var errSnapshotReadUnavailable = errors.New("store read unavailable")

// failingReadStore fails every read of watched prefixes while failing is set.
type failingReadStore struct {
	store.StateStore
	// failing makes every prefix read return errSnapshotReadUnavailable.
	failing atomic.Bool
	// failedReads counts the reads refused while failing.
	failedReads atomic.Int32
}

// ScanWithRevision fails while failing is set, else delegates.
func (failingStore *failingReadStore) ScanWithRevision(ctx context.Context, prefix string) (*store.ScanResult, error) {
	if failingStore.failing.Load() {
		failingStore.failedReads.Add(1)
		return nil, errSnapshotReadUnavailable
	}
	return failingStore.StateStore.ScanWithRevision(ctx, prefix)
}

// ScanPrefixesAtOneRevision fails while failing is set, else delegates.
func (failingStore *failingReadStore) ScanPrefixesAtOneRevision(ctx context.Context, prefixes []string) (*store.ScanResult, error) {
	if failingStore.failing.Load() {
		failingStore.failedReads.Add(1)
		return nil, errSnapshotReadUnavailable
	}
	return failingStore.StateStore.ScanPrefixesAtOneRevision(ctx, prefixes)
}

// snapshotFailureWriterController watches alpha/ and beta/ and always proposes
// one fact, so a commit after a failed read would be visible.
type snapshotFailureWriterController struct {
	// reconcileCalls counts Reconcile invocations.
	reconcileCalls atomic.Int32
}

// Name returns the writer controller's name.
func (writerController *snapshotFailureWriterController) Name() string {
	return "snapshot-failure-writer"
}

// Watch returns the two prefixes the snapshot tests use.
func (writerController *snapshotFailureWriterController) Watch() []string {
	return []string{snapshotTestAlphaPrefix, snapshotTestBetaPrefix}
}

// Reconcile proposes writing test/written.
func (writerController *snapshotFailureWriterController) Reconcile(_ context.Context, _ []store.Fact) ([]Change, error) {
	writerController.reconcileCalls.Add(1)
	return []Change{{Type: store.OpPut, Key: "test/written", Value: []byte("yes")}}, nil
}

// TestReconcileCommitsNothingWhenSnapshotReadFails asserts a failed read of the
// watched prefixes reports the error, commits nothing and never calls
// Reconcile, and that the next cycle commits once the store answers (M265).
func TestReconcileCommitsNothingWhenSnapshotReadFails(t *testing.T) {
	ctx := context.Background()
	memoryStore := store.NewMemoryStore()
	defer memoryStore.Close()
	memoryStore.Put(ctx, snapshotTestAlphaKey, []byte("1"))

	failingStore := &failingReadStore{StateStore: memoryStore}
	failingStore.failing.Store(true)
	writerController := &snapshotFailureWriterController{}
	controllerRunner := NewRunner(failingStore, writerController)

	cycleError := controllerRunner.executeReconciliationCycle(ctx, writerController, nil)
	if !errors.Is(cycleError, errSnapshotReadUnavailable) {
		t.Fatalf("expected the read error reported, got %v", cycleError)
	}
	if failingStore.failedReads.Load() == 0 {
		t.Fatal("the failing read was never made")
	}
	if calls := writerController.reconcileCalls.Load(); calls != 0 {
		t.Fatalf("Reconcile ran %d times after a failed read", calls)
	}
	if _, getError := memoryStore.Get(ctx, "test/written"); !errors.Is(getError, store.ErrKeyNotFound) {
		t.Fatalf("a fact was committed after a failed read: %v", getError)
	}

	failingStore.failing.Store(false)
	if retryError := controllerRunner.executeReconciliationCycle(ctx, writerController, nil); retryError != nil {
		t.Fatalf("reconcile after the store answers failed: %v", retryError)
	}
	if _, getError := memoryStore.Get(ctx, "test/written"); getError != nil {
		t.Fatalf("expected the fact written once the store answers: %v", getError)
	}
}
