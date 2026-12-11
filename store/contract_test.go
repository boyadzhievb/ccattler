// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"
)

// The store contract suite (M304, spec fact-store-contract): one case table run
// against every store backend through a harness per backend. The memory
// harness registers here; the etcd harness in contract_etcd_test.go (tagged).

// contractEventTimeout bounds how long a case waits for one expected event.
const contractEventTimeout = 10 * time.Second

// contractQuietPeriod is how long a case watches for an event that must not come.
const contractQuietPeriod = 300 * time.Millisecond

// contractPollInterval is the wait between polls of a condition a case waits for.
const contractPollInterval = 5 * time.Millisecond

// contractT is what a contract case needs from its test. *testing.T satisfies
// it, and so does the known-gap recorder, which runs a case without failing
// the test (M304 D2, D6).
type contractT interface {
	Helper()
	Errorf(format string, arguments ...any)
	Fatalf(format string, arguments ...any)
	Logf(format string, arguments ...any)
	Cleanup(cleanupFunction func())
	Context() context.Context
}

// storeContractHarness opens one backend's stores for the suite.
type storeContractHarness struct {
	openStore               func(t *testing.T) StateStore                            // a fresh, isolated store, closed by the test's cleanup
	compactThrough          func(t contractT, stateStore StateStore, revision int64) // removes the history up to and including revision
	supportsLeases          bool                                                     // whether the backend declares lease support (D7)
	shortestLeaseTTLSeconds int64                                                    // the shortest TTL the backend allows, with leases
}

// contractCaseScope says on which backends a case runs, by declared lease support.
type contractCaseScope int

const (
	// runsOnEveryBackend: the case runs on every backend.
	runsOnEveryBackend contractCaseScope = iota
	// runsWithLeases: the case runs on backends declared with leases.
	runsWithLeases
	// runsWithoutLeases: the case runs on backends declared without leases.
	runsWithoutLeases
)

// storeContractFixture is what a case gets: the store under test and its harness.
type storeContractFixture struct {
	stateStore StateStore           // the fresh store the case runs on
	harness    storeContractHarness // the backend's harness, for compaction and lease declarations
}

// storeContractCase is one named guarantee; the names are the ones the spec cites.
type storeContractCase struct {
	name  string                                          // the case name the spec cites
	scope contractCaseScope                               // on which backends it runs
	run   func(t contractT, fixture storeContractFixture) // the check
}

// appliesTo reports whether the case runs on a backend with the given harness.
func (contractCase storeContractCase) appliesTo(harness storeContractHarness) bool {
	switch contractCase.scope {
	case runsOnEveryBackend:
		return true
	case runsWithLeases:
		return harness.supportsLeases
	case runsWithoutLeases:
		return !harness.supportsLeases
	default:
		return false
	}
}

// storeContractHarnesses maps each backend name (the --store value) to its
// harness. Keyed by name so the cases run before store.Backend exists (design.md,
// decision of 2026-12-10).
var storeContractHarnesses = map[string]storeContractHarness{
	"memory": {
		openStore:      openMemoryContractStore,
		compactThrough: compactMemoryContractStore,
		supportsLeases: false,
	},
}

// storeContractCases is the case table, one entry per spec scenario.
var storeContractCases = []storeContractCase{
	{name: "MissingKeyIsNotFound", run: checkMissingKeyIsNotFound},
	{name: "ScanReturnsPrefixSortedByKey", run: checkScanReturnsPrefixSortedByKey},
	{name: "UnchangedPlainPutIsSkipped", run: checkUnchangedPlainPutIsSkipped},
	{name: "ValuesAreCopies", run: checkValuesAreCopies},
	{name: "TransactionSharesOneRevision", run: checkTransactionSharesOneRevision},
	{name: "FailedCompareWritesNothing", run: checkFailedCompareWritesNothing},
	{name: "SnapshotReadSeesOneRevision", run: checkSnapshotReadSeesOneRevision},
	{name: "TransactionAppliesSuccessOps", run: checkTransactionAppliesSuccessOps},
	{name: "TransactionAppliesFailureOps", run: checkTransactionAppliesFailureOps},
	{name: "TransactionCreateIfAbsent", run: checkTransactionCreateIfAbsent},
	{name: "TransactionOperationLimit", run: checkTransactionOperationLimit},
	{name: "ConcurrentCompareAndSwapLosesNoUpdate", run: checkConcurrentCompareAndSwapLosesNoUpdate},
	{name: "TransactionUnchangedPutIsWritten", run: checkTransactionUnchangedPutIsWritten},
	{name: "WatchMatchesKeyOrPrefix", run: checkWatchMatchesKeyOrPrefix},
	{name: "WatchOrdersConcurrentWriters", run: checkWatchOrdersConcurrentWriters},
	{name: "WatchCarriesPreviousValueAndDeletes", run: checkWatchCarriesPreviousValueAndDeletes},
	{name: "WatchClosesOnCancel", run: checkWatchClosesOnCancel},
	{name: "WatchFromRevisionReplaysTheGap", run: checkWatchFromRevisionReplaysTheGap},
	{name: "WatchFromNextRevisionWaits", run: checkWatchFromNextRevisionWaits},
	{name: "OverflowMarkerPrecedesLaterChanges", run: checkOverflowMarkerPrecedesLaterChanges},
	{name: "OverflowMarkerReachesIdleWatcher", run: checkOverflowMarkerReachesIdleWatcher},
	{name: "OverflowMarkerReachesIdleWatcherAgain", run: checkOverflowMarkerReachesIdleWatcherAgain},
	{name: "OverflowMarkerSentOncePerGap", run: checkOverflowMarkerSentOncePerGap},
	{name: "TransactionAtLimitReachesCaughtUpWatcher", run: checkTransactionAtLimitReachesCaughtUpWatcher},
	{name: "WatchFromCompactedRevisionIsCompacted", run: checkWatchFromCompactedRevisionIsCompacted},
	{name: "ResyncAfterCompactionConverges", run: checkResyncAfterCompactionConverges},
	{name: "LeaseSupportMatchesDeclaration", run: checkLeaseSupportMatchesDeclaration},
	{name: "LeaseExpiryDeletesKeys", scope: runsWithLeases, run: checkLeaseExpiryDeletesKeys},
	{name: "LeaseRenewalKeepsKeys", scope: runsWithLeases, run: checkLeaseRenewalKeepsKeys},
	{name: "LeaseRevokeDeletesKeys", scope: runsWithLeases, run: checkLeaseRevokeDeletesKeys},
	{name: "NoLeaseSupportIsReported", scope: runsWithoutLeases, run: checkNoLeaseSupportIsReported},
	{name: "UngrantedLeaseIsRefused", run: checkUngrantedLeaseIsRefused},
	{name: "ClosedStoreRefusesWork", run: checkClosedStoreRefusesWork},
}

// TestStoreContract runs every case on every registered backend harness, as
// TestStoreContract/<backend>/<case>, each case on a fresh store. A case
// listed as a known gap must fail on its backend (D6).
func TestStoreContract(t *testing.T) {
	backendNames := sortedContractHarnessNames()
	for _, validationError := range validateKnownGaps(storeContractKnownGaps, storeContractCases, productionBackendNames()) {
		t.Error(validationError)
	}
	gapsByKey := knownGapsByKey(storeContractKnownGaps)
	for _, backendName := range backendNames {
		harness := storeContractHarnesses[backendName]
		t.Run(backendName, func(t *testing.T) {
			for _, contractCase := range storeContractCases {
				if !contractCase.appliesTo(harness) {
					continue
				}
				t.Run(contractCase.name, func(t *testing.T) {
					fixture := storeContractFixture{stateStore: harness.openStore(t), harness: harness}
					knownGap, isKnownGap := gapsByKey[contractGapKey{backendName: backendName, caseName: contractCase.name}]
					if !isKnownGap {
						contractCase.run(t, fixture)
						return
					}
					if gapError := checkKnownGapStillOpen(t, contractCase, fixture, knownGap); gapError != nil {
						t.Error(gapError)
					}
				})
			}
		})
	}
}

// sortedContractHarnessNames returns the harness names in a fixed order.
func sortedContractHarnessNames() []string {
	backendNames := make([]string, 0, len(storeContractHarnesses))
	for backendName := range storeContractHarnesses {
		backendNames = append(backendNames, backendName)
	}
	slices.Sort(backendNames)
	return backendNames
}

// openMemoryContractStore returns a fresh memory store with default settings.
func openMemoryContractStore(t *testing.T) StateStore {
	memoryStore := NewMemoryStore()
	t.Cleanup(func() { _ = memoryStore.Close() })
	return memoryStore
}

// memoryCompactionScratchPrefix is where the memory harness writes the events
// that push older history out of the ring.
const memoryCompactionScratchPrefix = "/contract-compaction-scratch/"

// compactMemoryContractStore evicts the memory store's history through
// revision: the ring holds defaultEventHistoryCapacity events, so as many
// newer events push every older one out.
func compactMemoryContractStore(t contractT, stateStore StateStore, revision int64) {
	t.Helper()
	ctx := t.Context()
	for scratchIndex := range defaultEventHistoryCapacity {
		scratchKey := memoryCompactionScratchPrefix + strconv.Itoa(scratchIndex%contractScratchKeyCount)
		if _, putError := stateStore.Put(ctx, scratchKey, []byte(strconv.Itoa(scratchIndex))); putError != nil {
			t.Fatalf("compaction scratch put: %v", putError)
		}
	}
	if currentRevision := mustRevision(t, stateStore); currentRevision-defaultEventHistoryCapacity < revision {
		t.Fatalf("memory compaction through %d: store at %d has not evicted it", revision, currentRevision)
	}
}

// contractScratchKeyCount is how many distinct scratch keys compaction cycles through.
const contractScratchKeyCount = 16

// mustRevision returns the store revision or fails the case.
func mustRevision(t contractT, stateStore StateStore) int64 {
	t.Helper()
	revision, revisionError := stateStore.Revision(t.Context())
	if revisionError != nil {
		t.Fatalf("Revision: %v", revisionError)
	}
	return revision
}

// mustPut puts key = value and returns the revision, or fails the case.
func mustPut(t contractT, stateStore StateStore, key string, value string) int64 {
	t.Helper()
	revision, putError := stateStore.Put(t.Context(), key, []byte(value))
	if putError != nil {
		t.Fatalf("Put(%s): %v", key, putError)
	}
	return revision
}

// mustGetFact returns key's fact or fails the case.
func mustGetFact(t contractT, stateStore StateStore, key string) *Fact {
	t.Helper()
	fact, getError := stateStore.Get(t.Context(), key)
	if getError != nil {
		t.Fatalf("Get(%s): %v", key, getError)
	}
	return fact
}

// mustTransaction runs a transaction and returns whether its compares held,
// or fails the case on an error.
func mustTransaction(t contractT, stateStore StateStore, compares []Compare, onSuccess []Op, onFailure []Op) bool {
	t.Helper()
	succeeded, transactionError := stateStore.Transaction(t.Context(), compares, onSuccess, onFailure)
	if transactionError != nil {
		t.Fatalf("Transaction: %v", transactionError)
	}
	return succeeded
}

// openWatchFromNextRevision watches key (or the prefix) from the revision
// after the current one, so every later write is covered on every backend.
func openWatchFromNextRevision(t contractT, ctx context.Context, stateStore StateStore, key string, prefix bool) <-chan Event {
	t.Helper()
	watchChannel, watchError := stateStore.Watch(ctx, key, WatchOption{Prefix: prefix, StartRevision: mustRevision(t, stateStore) + 1})
	if watchError != nil {
		t.Fatalf("Watch(%s): %v", key, watchError)
	}
	return watchChannel
}

// receiveContractEvent returns the next event, failing the case when the
// channel closes or nothing arrives within contractEventTimeout.
func receiveContractEvent(t contractT, watchChannel <-chan Event, description string) Event {
	t.Helper()
	timeout := time.NewTimer(contractEventTimeout)
	defer timeout.Stop()
	select {
	case event, open := <-watchChannel:
		if !open {
			t.Fatalf("%s: the watch channel closed", description)
		}
		return event
	case <-timeout.C:
		t.Fatalf("%s: no event within %s", description, contractEventTimeout)
	}
	return Event{}
}

// expectNoContractEvent fails the case if an event arrives within contractQuietPeriod.
func expectNoContractEvent(t contractT, watchChannel <-chan Event, description string) {
	t.Helper()
	expectNoContractEventFor(t, watchChannel, contractQuietPeriod, description)
}

// expectNoContractEventFor fails the case if an event arrives within quietDuration.
func expectNoContractEventFor(t contractT, watchChannel <-chan Event, quietDuration time.Duration, description string) {
	t.Helper()
	quietPeriod := time.NewTimer(quietDuration)
	defer quietPeriod.Stop()
	select {
	case event, open := <-watchChannel:
		t.Errorf("%s: got %s (channel open %v), want no event", description, describeContractEvent(event), open)
	case <-quietPeriod.C:
	}
}

// expectPutEvent receives one event and checks it is a put of key with value.
func expectPutEvent(t contractT, watchChannel <-chan Event, key string, value string) Event {
	t.Helper()
	event := receiveContractEvent(t, watchChannel, "put of "+key)
	if event.Type != EventPut || event.Fact.Key != key || string(event.Fact.Value) != value {
		t.Errorf("got %s, want a put of %s = %q", describeContractEvent(event), key, value)
	}
	return event
}

// describeContractEvent renders an event for a failure message.
func describeContractEvent(event Event) string {
	typeNames := map[EventType]string{EventPut: "put", EventDelete: "delete", EventOverflow: "overflow", EventCompacted: "compacted"}
	return fmt.Sprintf("%s %s=%q@%d", typeNames[event.Type], event.Fact.Key, event.Fact.Value, event.Fact.Revision)
}

// checkMissingKeyIsNotFound: Get and Delete of a missing key are
// ErrKeyNotFound and leave the revision unchanged.
func checkMissingKeyIsNotFound(t contractT, fixture storeContractFixture) {
	stateStore := fixture.stateStore
	mustPut(t, stateStore, "/present", "value")
	mustPut(t, stateStore, "/deleted", "value")
	if deleteError := stateStore.Delete(t.Context(), "/deleted"); deleteError != nil {
		t.Fatalf("Delete of an existing key: %v", deleteError)
	}
	if _, getError := stateStore.Get(t.Context(), "/deleted"); !errors.Is(getError, ErrKeyNotFound) {
		t.Errorf("Get after Delete: %v, want ErrKeyNotFound", getError)
	}
	revisionBefore := mustRevision(t, stateStore)
	if _, getError := stateStore.Get(t.Context(), "/missing"); !errors.Is(getError, ErrKeyNotFound) {
		t.Errorf("Get of a missing key: %v, want ErrKeyNotFound", getError)
	}
	if deleteError := stateStore.Delete(t.Context(), "/missing"); !errors.Is(deleteError, ErrKeyNotFound) {
		t.Errorf("Delete of a missing key: %v, want ErrKeyNotFound", deleteError)
	}
	if revisionAfter := mustRevision(t, stateStore); revisionAfter != revisionBefore {
		t.Errorf("revision %d after missing-key Get and Delete, want %d", revisionAfter, revisionBefore)
	}
}

// checkScanReturnsPrefixSortedByKey: a scan returns only its prefix's keys,
// sorted; each put returns a revision above every earlier one.
func checkScanReturnsPrefixSortedByKey(t contractT, fixture storeContractFixture) {
	stateStore := fixture.stateStore
	var previousRevision int64
	for _, key := range []string{"/a/2", "/a/1", "/ab/1", "/b/1"} {
		revision := mustPut(t, stateStore, key, "value-of-"+key)
		if revision <= previousRevision {
			t.Errorf("Put(%s) returned revision %d, not above the previous %d", key, revision, previousRevision)
		}
		previousRevision = revision
	}
	scannedFacts, scanError := stateStore.Scan(t.Context(), "/a/")
	if scanError != nil {
		t.Fatalf("Scan: %v", scanError)
	}
	var scannedKeys []string
	for _, fact := range scannedFacts {
		scannedKeys = append(scannedKeys, fact.Key)
		if string(fact.Value) != "value-of-"+fact.Key {
			t.Errorf("Scan returned %s = %q", fact.Key, fact.Value)
		}
	}
	if !slices.Equal(scannedKeys, []string{"/a/1", "/a/2"}) {
		t.Errorf("Scan(/a/) returned keys %v, want [/a/1 /a/2]", scannedKeys)
	}
	if storeRevision := mustRevision(t, stateStore); storeRevision != previousRevision {
		t.Errorf("Revision() = %d, want the last put's %d", storeRevision, previousRevision)
	}
	if emptyFacts, emptyError := stateStore.Scan(t.Context(), "/nothing/"); emptyError != nil || len(emptyFacts) != 0 {
		t.Errorf("Scan of an empty prefix: %v (%v), want no facts", emptyFacts, emptyError)
	}
}

// checkUnchangedPlainPutIsSkipped: a plain put of the same value returns the
// fact's revision, keeps it, and delivers no event.
func checkUnchangedPlainPutIsSkipped(t contractT, fixture storeContractFixture) {
	stateStore := fixture.stateStore
	const key = "/unchanged/k"
	originalRevision := mustPut(t, stateStore, key, "v")
	watchChannel := openWatchFromNextRevision(t, t.Context(), stateStore, key, false)
	if storedFact := mustGetFact(t, stateStore, key); storedFact.Key != key || string(storedFact.Value) != "v" ||
		storedFact.Revision != originalRevision || storedFact.CreateRevision != originalRevision {
		t.Errorf("Get after Put = %s=%q rev %d create %d, want %s=v rev %d create %d", storedFact.Key, storedFact.Value,
			storedFact.Revision, storedFact.CreateRevision, key, originalRevision, originalRevision)
	}
	if repeatedRevision := mustPut(t, stateStore, key, "v"); repeatedRevision != originalRevision {
		t.Errorf("unchanged Put returned %d, want the fact's revision %d", repeatedRevision, originalRevision)
	}
	if fact := mustGetFact(t, stateStore, key); fact.Revision != originalRevision {
		t.Errorf("fact revision %d after an unchanged Put, want %d", fact.Revision, originalRevision)
	}
	if storeRevision := mustRevision(t, stateStore); storeRevision != originalRevision {
		t.Errorf("store revision %d after an unchanged Put, want %d", storeRevision, originalRevision)
	}
	changedRevision := mustPut(t, stateStore, key, "v2")
	if changedFact := mustGetFact(t, stateStore, key); changedRevision <= originalRevision ||
		changedFact.Revision != changedRevision || changedFact.CreateRevision != originalRevision {
		t.Errorf("changed Put: revision %d (fact %d, create %d), want above %d with create %d",
			changedRevision, changedFact.Revision, changedFact.CreateRevision, originalRevision, originalRevision)
	}
	firstEvent := expectPutEvent(t, watchChannel, key, "v2")
	if firstEvent.Prev == nil || string(firstEvent.Prev.Value) != "v" {
		t.Errorf("first event after the unchanged Put has previous %v, want v (so no event came between)", firstEvent.Prev)
	}
}

// checkValuesAreCopies: changing a slice the caller put, or one Get or Scan
// returned, does not change the stored value.
func checkValuesAreCopies(t contractT, fixture storeContractFixture) {
	stateStore := fixture.stateStore
	const key = "/copies/k"
	putValue := []byte("original")
	if _, putError := stateStore.Put(t.Context(), key, putValue); putError != nil {
		t.Fatalf("Put: %v", putError)
	}
	putValue[0] = 'X'
	gotFact := mustGetFact(t, stateStore, key)
	if string(gotFact.Value) != "original" {
		t.Fatalf("Get after changing the put slice: %q, want original", gotFact.Value)
	}
	gotFact.Value[0] = 'Y'
	scannedFacts, scanError := stateStore.Scan(t.Context(), "/copies/")
	if scanError != nil || len(scannedFacts) != 1 {
		t.Fatalf("Scan: %v %v", scannedFacts, scanError)
	}
	if string(scannedFacts[0].Value) != "original" {
		t.Errorf("Scan after changing the Get slice: %q, want original", scannedFacts[0].Value)
	}
	scannedFacts[0].Value[0] = 'Z'
	if finalFact := mustGetFact(t, stateStore, key); string(finalFact.Value) != "original" {
		t.Errorf("Get after changing the Scan slice: %q, want original", finalFact.Value)
	}
}

// checkTransactionSharesOneRevision: all operations of one transaction carry
// one revision, the store revision afterwards, also the delete event's.
func checkTransactionSharesOneRevision(t contractT, fixture storeContractFixture) {
	stateStore := fixture.stateStore
	doomedRevision := mustPut(t, stateStore, "/txn/k3", "doomed")
	watchChannel := openWatchFromNextRevision(t, t.Context(), stateStore, "/txn/", true)
	if !mustTransaction(t, stateStore, []Compare{{Key: "/txn/k3", Revision: doomedRevision}}, []Op{
		{Type: OpPut, Key: "/txn/k1", Value: []byte("one")},
		{Type: OpPut, Key: "/txn/k2", Value: []byte("two")},
		{Type: OpDelete, Key: "/txn/k3"},
	}, nil) {
		t.Fatalf("a compare on the key the transaction deletes failed")
	}
	storeRevision := mustRevision(t, stateStore)
	if storeRevision != doomedRevision+1 {
		t.Errorf("store revision %d after one transaction, want exactly %d", storeRevision, doomedRevision+1)
	}
	if _, getError := stateStore.Get(t.Context(), "/txn/k3"); !errors.Is(getError, ErrKeyNotFound) {
		t.Errorf("Get of the key the transaction deleted: %v, want ErrKeyNotFound", getError)
	}
	for _, key := range []string{"/txn/k1", "/txn/k2"} {
		if fact := mustGetFact(t, stateStore, key); fact.Revision != storeRevision {
			t.Errorf("%s at revision %d, want the store revision %d", key, fact.Revision, storeRevision)
		}
	}
	for range 3 {
		event := receiveContractEvent(t, watchChannel, "transaction event")
		if event.Fact.Revision != storeRevision {
			t.Errorf("transaction event %s, want revision %d", describeContractEvent(event), storeRevision)
		}
	}
}

// checkFailedCompareWritesNothing: a failed compare without failure
// operations leaves the store revision unchanged.
func checkFailedCompareWritesNothing(t contractT, fixture storeContractFixture) {
	stateStore := fixture.stateStore
	factRevision := mustPut(t, stateStore, "/failed/k", "v1")
	revisionBefore := mustRevision(t, stateStore)
	succeeded := mustTransaction(t, stateStore, []Compare{{Key: "/failed/k", Revision: factRevision + 1}},
		[]Op{{Type: OpPut, Key: "/failed/k", Value: []byte("v2")}}, nil)
	if succeeded {
		t.Errorf("a compare at the wrong revision succeeded")
	}
	if revisionAfter := mustRevision(t, stateStore); revisionAfter != revisionBefore {
		t.Errorf("store revision %d after a failed compare, want %d", revisionAfter, revisionBefore)
	}
}

// snapshotWriterCommits is how many transactions the snapshot case's writer commits.
const snapshotWriterCommits = 200

// snapshotKeyCreators is how many writers create keys during the snapshot
// case, as the moved TestScanWithRevisionConsistency ran.
const snapshotKeyCreators = 5

// checkSnapshotReadSeesOneRevision: a read of two prefixes at one revision
// never mixes two of a concurrent writer's transactions.
func checkSnapshotReadSeesOneRevision(t contractT, fixture storeContractFixture) {
	stateStore := fixture.stateStore
	stopCreators := make(chan struct{})
	var creatorsDone sync.WaitGroup
	defer func() { close(stopCreators); creatorsDone.Wait() }()
	for creatorIndex := range snapshotKeyCreators {
		creatorsDone.Go(func() { createSnapshotKeysUntilStopped(t.Context(), stateStore, creatorIndex, stopCreators) })
	}
	writerDone := make(chan error, 1)
	go func() {
		for commitIndex := range snapshotWriterCommits {
			value := []byte(strconv.Itoa(commitIndex))
			transactionError := ErrWriteRateLimited
			for errors.Is(transactionError, ErrWriteRateLimited) {
				_, transactionError = stateStore.Transaction(t.Context(), nil, []Op{
					{Type: OpPut, Key: "/snap/one/x", Value: value}, {Type: OpPut, Key: "/snap/two/x", Value: value}}, nil)
			}
			if transactionError != nil {
				writerDone <- transactionError
				return
			}
		}
		writerDone <- nil
	}()
	readsWithFacts := 0
	for writerFinished := false; !writerFinished; {
		select {
		case writerError := <-writerDone:
			if writerError != nil {
				t.Fatalf("snapshot writer: %v", writerError)
			}
			writerFinished = true
		default:
		}
		if checkOneSnapshotRead(t, stateStore) {
			readsWithFacts++
		}
	}
	if readsWithFacts == 0 {
		t.Errorf("no snapshot read saw the writer's facts")
	}
}

// createSnapshotKeysUntilStopped is one of the key creators of the snapshot
// case (the load of the moved TestScanWithRevisionConsistency): it puts new
// keys under /snap/created/ until stopped. Errors are ignored (rate limiting).
func createSnapshotKeysUntilStopped(ctx context.Context, stateStore StateStore, creatorIndex int, stop <-chan struct{}) {
	for keyIndex := 0; ; keyIndex++ {
		select {
		case <-stop:
			return
		default:
		}
		key := "/snap/created/" + strconv.Itoa(creatorIndex) + "-" + strconv.Itoa(keyIndex)
		_, _ = stateStore.Put(ctx, key, []byte("x"))
	}
}

// checkOneSnapshotRead reads both prefixes at one revision and checks they
// come from one transaction; it reports whether the read saw facts.
func checkOneSnapshotRead(t contractT, stateStore StateStore) bool {
	t.Helper()
	scanResult, scanError := stateStore.ScanPrefixesAtOneRevision(t.Context(), []string{"/snap/one/", "/snap/two/"})
	if scanError != nil {
		t.Fatalf("ScanPrefixesAtOneRevision: %v", scanError)
	}
	if len(scanResult.Facts) == 0 {
		return false
	}
	if len(scanResult.Facts) != 2 {
		t.Fatalf("snapshot read returned %d facts, want 2: %v", len(scanResult.Facts), scanResult.Facts)
	}
	firstFact, secondFact := scanResult.Facts[0], scanResult.Facts[1]
	if firstFact.Revision != secondFact.Revision || string(firstFact.Value) != string(secondFact.Value) {
		t.Errorf("snapshot read mixed revisions: %s=%q@%d and %s=%q@%d", firstFact.Key, firstFact.Value,
			firstFact.Revision, secondFact.Key, secondFact.Value, secondFact.Revision)
	}
	if firstFact.Revision > scanResult.Revision {
		t.Errorf("snapshot read at revision %d returned a fact at %d", scanResult.Revision, firstFact.Revision)
	}
	checkOneScanWithRevision(t, stateStore)
	return true
}

// checkOneScanWithRevision: a single-prefix ScanWithRevision under the writer
// returns no fact newer than the revision it reports.
func checkOneScanWithRevision(t contractT, stateStore StateStore) {
	t.Helper()
	scanResult, scanError := stateStore.ScanWithRevision(t.Context(), "/snap/")
	if scanError != nil {
		t.Fatalf("ScanWithRevision: %v", scanError)
	}
	for _, fact := range scanResult.Facts {
		if fact.Revision > scanResult.Revision {
			t.Errorf("ScanWithRevision at revision %d returned %s at %d", scanResult.Revision, fact.Key, fact.Revision)
		}
	}
}

// checkTransactionAppliesSuccessOps: a holding compare applies the success operations.
func checkTransactionAppliesSuccessOps(t contractT, fixture storeContractFixture) {
	stateStore := fixture.stateStore
	factRevision := mustPut(t, stateStore, "/success/k", "v1")
	if !mustTransaction(t, stateStore, []Compare{{Key: "/success/k", Revision: factRevision}},
		[]Op{{Type: OpPut, Key: "/success/k", Value: []byte("v2")}}, nil) {
		t.Fatalf("a compare at the fact's revision failed")
	}
	if fact := mustGetFact(t, stateStore, "/success/k"); string(fact.Value) != "v2" {
		t.Errorf("after the transaction: %q, want v2", fact.Value)
	}
}

// checkTransactionAppliesFailureOps: a failing compare applies only the
// failure operations.
func checkTransactionAppliesFailureOps(t contractT, fixture storeContractFixture) {
	stateStore := fixture.stateStore
	mustPut(t, stateStore, "/failure/other", "advance the revision")
	factRevision := mustPut(t, stateStore, "/failure/k", "v1")
	if mustTransaction(t, stateStore, []Compare{{Key: "/failure/k", Revision: factRevision - 1}},
		[]Op{{Type: OpPut, Key: "/failure/k", Value: []byte("v2")}},
		[]Op{{Type: OpPut, Key: "/failure/f", Value: []byte("1")}}) {
		t.Errorf("a compare at revision %d succeeded on a fact at %d", factRevision-1, factRevision)
	}
	if fact := mustGetFact(t, stateStore, "/failure/k"); string(fact.Value) != "v1" {
		t.Errorf("k = %q after a failed compare, want v1", fact.Value)
	}
	if fact := mustGetFact(t, stateStore, "/failure/f"); string(fact.Value) != "1" {
		t.Errorf("f = %q after a failed compare, want 1", fact.Value)
	}
}

// createIfAbsentWriters is how many transactions race to create one key.
const createIfAbsentWriters = 2

// checkTransactionCreateIfAbsent: of two concurrent create-if-absent
// transactions on one key, exactly one succeeds.
func checkTransactionCreateIfAbsent(t contractT, fixture storeContractFixture) {
	stateStore := fixture.stateStore
	startTogether := make(chan struct{})
	results := make([]bool, createIfAbsentWriters)
	var writersDone sync.WaitGroup
	for writerIndex := range createIfAbsentWriters {
		writersDone.Go(func() {
			<-startTogether
			succeeded, transactionError := stateStore.Transaction(t.Context(), []Compare{{Key: "/create/k", Revision: 0}},
				[]Op{{Type: OpPut, Key: "/create/k", Value: []byte("writer-" + strconv.Itoa(writerIndex))}}, nil)
			if transactionError != nil {
				t.Errorf("writer %d: %v", writerIndex, transactionError)
			}
			results[writerIndex] = succeeded
		})
	}
	close(startTogether)
	writersDone.Wait()
	winnerIndex := slices.Index(results, true)
	if winnerIndex < 0 || slices.Index(results[winnerIndex+1:], true) >= 0 {
		t.Fatalf("create-if-absent results %v, want exactly one success", results)
	}
	if fact := mustGetFact(t, stateStore, "/create/k"); string(fact.Value) != "writer-"+strconv.Itoa(winnerIndex) {
		t.Errorf("k = %q, want the winner writer-%d", fact.Value, winnerIndex)
	}
	if mustTransaction(t, stateStore, []Compare{{Key: "/create/k", Revision: 0}},
		[]Op{{Type: OpPut, Key: "/create/k", Value: []byte("late")}}, nil) {
		t.Errorf("a later create-if-absent on an existing key succeeded")
	}
	if fact := mustGetFact(t, stateStore, "/create/k"); string(fact.Value) != "writer-"+strconv.Itoa(winnerIndex) {
		t.Errorf("k = %q after the later create, want writer-%d kept", fact.Value, winnerIndex)
	}
}

// contractPutOperations builds count puts under prefix.
func contractPutOperations(prefix string, count int) []Op {
	operations := make([]Op, 0, count)
	for operationIndex := range count {
		operations = append(operations, Op{Type: OpPut, Key: prefix + strconv.Itoa(operationIndex), Value: []byte("v")})
	}
	return operations
}

// checkTransactionOperationLimit: one operation over the limit is refused with
// ErrTransactionTooLarge and writes nothing; exactly the limit succeeds.
func checkTransactionOperationLimit(t contractT, fixture storeContractFixture) {
	stateStore := fixture.stateStore
	revisionBefore := mustRevision(t, stateStore)
	overLimitSucceeded, overLimitError := stateStore.Transaction(t.Context(), nil, contractPutOperations("/limit/over/", TransactionOperationLimit+1), nil)
	if !errors.Is(overLimitError, ErrTransactionTooLarge) || overLimitSucceeded {
		t.Errorf("transaction of %d operations: succeeded %v, %v; want false and ErrTransactionTooLarge",
			TransactionOperationLimit+1, overLimitSucceeded, overLimitError)
	}
	if revisionAfter := mustRevision(t, stateStore); revisionAfter != revisionBefore {
		t.Errorf("store revision %d after a refused transaction, want %d", revisionAfter, revisionBefore)
	}
	if !mustTransaction(t, stateStore, nil, contractPutOperations("/limit/at/", TransactionOperationLimit), nil) {
		t.Fatalf("transaction of exactly %d operations reported failure", TransactionOperationLimit)
	}
	atLimitFacts, scanError := stateStore.Scan(t.Context(), "/limit/at/")
	if scanError != nil || len(atLimitFacts) != TransactionOperationLimit {
		t.Errorf("after the at-limit transaction: %d facts (%v), want %d", len(atLimitFacts), scanError, TransactionOperationLimit)
	}
	checkCompareAndOperationCountTogether(t, stateStore)
}

// checkCompareAndOperationCountTogether: compares count toward the limit with
// the operations; half the limit of each succeeds, one compare more is refused.
func checkCompareAndOperationCountTogether(t contractT, stateStore StateStore) {
	t.Helper()
	halfLimit := TransactionOperationLimit / 2
	absentKeyCompares := func(prefix string, count int) []Compare {
		compares := make([]Compare, 0, count)
		for compareIndex := range count {
			compares = append(compares, Compare{Key: prefix + strconv.Itoa(compareIndex), Revision: 0})
		}
		return compares
	}
	revisionBefore := mustRevision(t, stateStore)
	mixedOverSucceeded, mixedOverError := stateStore.Transaction(t.Context(), absentKeyCompares("/limit/mixed-over/", halfLimit+1),
		contractPutOperations("/limit/mixed-over/", halfLimit), nil)
	if !errors.Is(mixedOverError, ErrTransactionTooLarge) || mixedOverSucceeded {
		t.Errorf("%d compares + %d puts: succeeded %v, %v; want false and ErrTransactionTooLarge",
			halfLimit+1, halfLimit, mixedOverSucceeded, mixedOverError)
	}
	if revisionAfter := mustRevision(t, stateStore); revisionAfter != revisionBefore {
		t.Errorf("store revision %d after a refused mixed transaction, want %d", revisionAfter, revisionBefore)
	}
	if !mustTransaction(t, stateStore, absentKeyCompares("/limit/mixed-at/", halfLimit),
		contractPutOperations("/limit/mixed-at/", halfLimit), nil) {
		t.Errorf("%d compares + %d puts on absent keys reported failure", halfLimit, halfLimit)
	}
}

// checkTransactionUnchangedPutIsWritten: a put of an unchanged value inside a
// transaction gets a new revision and a watch event.
func checkTransactionUnchangedPutIsWritten(t contractT, fixture storeContractFixture) {
	stateStore := fixture.stateStore
	const key = "/txn-unchanged/k"
	originalRevision := mustPut(t, stateStore, key, "v")
	watchChannel := openWatchFromNextRevision(t, t.Context(), stateStore, key, false)
	mustTransaction(t, stateStore, nil, []Op{{Type: OpPut, Key: key, Value: []byte("v")}}, nil)
	if fact := mustGetFact(t, stateStore, key); fact.Revision <= originalRevision || fact.CreateRevision != originalRevision {
		t.Errorf("fact revision %d (create %d) after an unchanged transactional put, want above %d with create %d",
			fact.Revision, fact.CreateRevision, originalRevision, originalRevision)
	}
	expectPutEvent(t, watchChannel, key, "v")
}

// compareAndSwapWriters and compareAndSwapIncrements: eight writers add 1 fifty
// times each to one counter (spec scenario "Eight writers increment one counter").
const (
	compareAndSwapWriters    = 8
	compareAndSwapIncrements = 50
)

// compareAndSwapCounterKey is the counter the compare-and-swap writers increment.
const compareAndSwapCounterKey = "/cas/counter"

// checkConcurrentCompareAndSwapLosesNoUpdate: concurrent read-compare-write
// increments lose no update, and no two successes read the same revision.
func checkConcurrentCompareAndSwapLosesNoUpdate(t contractT, fixture storeContractFixture) {
	stateStore := fixture.stateStore
	mustPut(t, stateStore, compareAndSwapCounterKey, "0")
	readRevisionsByWriter := make([][]int64, compareAndSwapWriters)
	var writersDone sync.WaitGroup
	for writerIndex := range compareAndSwapWriters {
		writersDone.Go(func() {
			readRevisionsByWriter[writerIndex] = incrementCounterByCompareAndSwap(t, stateStore, writerIndex)
		})
	}
	writersDone.Wait()
	successfulReadRevisions := map[int64]bool{}
	for _, readRevisions := range readRevisionsByWriter {
		for _, readRevision := range readRevisions {
			if successfulReadRevisions[readRevision] {
				t.Errorf("two successful transactions compared revision %d", readRevision)
			}
			successfulReadRevisions[readRevision] = true
		}
	}
	wantTotal := compareAndSwapWriters * compareAndSwapIncrements
	if counterFact := mustGetFact(t, stateStore, compareAndSwapCounterKey); string(counterFact.Value) != strconv.Itoa(wantTotal) {
		t.Errorf("counter = %s after %d increments", counterFact.Value, wantTotal)
	}
	if len(successfulReadRevisions) != wantTotal {
		t.Errorf("%d distinct successful read revisions, want %d", len(successfulReadRevisions), wantTotal)
	}
}

// incrementCounterByCompareAndSwap adds 1 compareAndSwapIncrements times,
// retrying on a failed compare or a rate-limited write (which ErrWriteRateLimited
// tells callers to retry), and returns the revision each success compared.
func incrementCounterByCompareAndSwap(t contractT, stateStore StateStore, writerIndex int) []int64 {
	var successfulReadRevisions []int64
	ctx := t.Context()
	for len(successfulReadRevisions) < compareAndSwapIncrements {
		counterFact, getError := stateStore.Get(ctx, compareAndSwapCounterKey)
		if getError != nil {
			t.Errorf("writer %d: Get: %v", writerIndex, getError)
			return successfulReadRevisions
		}
		counterValue, parseError := strconv.Atoi(string(counterFact.Value))
		if parseError != nil {
			t.Errorf("writer %d: counter %q: %v", writerIndex, counterFact.Value, parseError)
			return successfulReadRevisions
		}
		succeeded, transactionError := stateStore.Transaction(ctx,
			[]Compare{{Key: compareAndSwapCounterKey, Revision: counterFact.Revision}},
			[]Op{{Type: OpPut, Key: compareAndSwapCounterKey, Value: []byte(strconv.Itoa(counterValue + 1))}}, nil)
		if errors.Is(transactionError, ErrWriteRateLimited) {
			continue
		}
		if transactionError != nil {
			t.Errorf("writer %d: Transaction: %v", writerIndex, transactionError)
			return successfulReadRevisions
		}
		if succeeded {
			successfulReadRevisions = append(successfulReadRevisions, counterFact.Revision)
		}
	}
	return successfulReadRevisions
}
