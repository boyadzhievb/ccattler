// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package store

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// Keys and sizes of the M265 concurrent-writer tests: the writer sets
// snapshotAlphaCounterKey and snapshotBetaCounterKey to the same value in one
// transaction; filler facts make each read cover more than two keys.
const (
	snapshotAlphaPrefix         = "alpha/"
	snapshotBetaPrefix          = "beta/"
	snapshotAlphaCounterKey     = "alpha/counter"
	snapshotBetaCounterKey      = "beta/counter"
	snapshotFillerFactsPerKey   = 50
	snapshotReadsUnderWriter    = 500
	snapshotMinimumValuesSeen   = 2
	snapshotOverLimitPrefixSize = MaxPrefixesPerSnapshotRead + 1
)

// counterCommit is one writer commit: the counter value and its revision.
type counterCommit struct {
	// revision is the store revision of the commit.
	revision int64
	// counterValue is the value both counters were set to.
	counterValue int
}

// counterRead is what one snapshot read saw: both counters and its revision.
type counterRead struct {
	// revision is the revision the read reported.
	revision int64
	// alphaValue is alpha/counter as read.
	alphaValue string
	// betaValue is beta/counter as read.
	betaValue string
}

// counterReadFromSnapshot extracts both counters and the revision of a read.
func counterReadFromSnapshot(scanResult *ScanResult) counterRead {
	observedRead := counterRead{revision: scanResult.Revision}
	for _, fact := range scanResult.Facts {
		switch fact.Key {
		case snapshotAlphaCounterKey:
			observedRead.alphaValue = string(fact.Value)
		case snapshotBetaCounterKey:
			observedRead.betaValue = string(fact.Value)
		}
	}
	return observedRead
}

// verifyReadsMatchCommits asserts every read saw equal counters whose value is
// that of the writer's last commit at or before the read's revision, and that
// the reads saw at least two values, so the writer ran during the reads.
func verifyReadsMatchCommits(t *testing.T, commits []counterCommit, reads []counterRead) {
	t.Helper()
	sort.Slice(commits, func(left, right int) bool { return commits[left].revision < commits[right].revision })
	distinctValues := make(map[string]bool)
	for readIndex, observedRead := range reads {
		if observedRead.alphaValue != observedRead.betaValue {
			t.Fatalf("read %d at revision %d saw a mixed state: alpha=%s beta=%s",
				readIndex, observedRead.revision, observedRead.alphaValue, observedRead.betaValue)
		}
		lastCommitIndex := sort.Search(len(commits), func(commitIndex int) bool {
			return commits[commitIndex].revision > observedRead.revision
		}) - 1
		if lastCommitIndex < 0 {
			t.Fatalf("read %d reported revision %d, before the first commit %d", readIndex, observedRead.revision, commits[0].revision)
		}
		if expectedValue := strconv.Itoa(commits[lastCommitIndex].counterValue); observedRead.alphaValue != expectedValue {
			t.Fatalf("read %d at revision %d saw counter %s, but the last commit at or before it set %s",
				readIndex, observedRead.revision, observedRead.alphaValue, expectedValue)
		}
		distinctValues[observedRead.alphaValue] = true
	}
	if len(distinctValues) < snapshotMinimumValuesSeen {
		t.Fatalf("the reads saw %d counter values; the writer never committed during the reads", len(distinctValues))
	}
}

// seedSnapshotFillerFacts writes filler facts under both prefixes.
func seedSnapshotFillerFacts(t *testing.T, stateStore StateStore) {
	t.Helper()
	for fillerIndex := 0; fillerIndex < snapshotFillerFactsPerKey; fillerIndex++ {
		for _, prefix := range []string{snapshotAlphaPrefix, snapshotBetaPrefix} {
			if _, putError := stateStore.Put(testContext, fmt.Sprintf("%sfiller/%03d", prefix, fillerIndex), []byte("x")); putError != nil {
				t.Fatalf("seed filler: %v", putError)
			}
		}
	}
}

// runSnapshotReadsUnderWriter reads both prefixes snapshotReadsUnderWriter
// times while commitCounters runs in a goroutine until the reads end. It
// returns the reads and the writer's commits.
func runSnapshotReadsUnderWriter(t *testing.T, stateStore StateStore, commitCounters func(counterValue int) (int64, error)) ([]counterRead, []counterCommit) {
	t.Helper()
	readsDone := make(chan struct{})
	writerResult := make(chan []counterCommit, 1)
	writerFailure := make(chan error, 1)
	go func() {
		var commits []counterCommit
		for counterValue := 1; ; counterValue++ {
			select {
			case <-readsDone:
				writerResult <- commits
				return
			default:
			}
			commitRevision, commitError := commitCounters(counterValue)
			if commitError != nil {
				writerFailure <- commitError
				writerResult <- commits
				return
			}
			commits = append(commits, counterCommit{revision: commitRevision, counterValue: counterValue})
		}
	}()

	reads := make([]counterRead, 0, snapshotReadsUnderWriter)
	for readIndex := 0; readIndex < snapshotReadsUnderWriter; readIndex++ {
		scanResult, scanError := stateStore.ScanPrefixesAtOneRevision(testContext, []string{snapshotAlphaPrefix, snapshotBetaPrefix})
		if scanError != nil {
			close(readsDone)
			<-writerResult
			t.Fatalf("snapshot read %d failed: %v", readIndex, scanError)
		}
		reads = append(reads, counterReadFromSnapshot(scanResult))
	}
	close(readsDone)
	commits := <-writerResult
	select {
	case commitError := <-writerFailure:
		t.Fatalf("writer failed: %v", commitError)
	default:
	}
	return reads, commits
}

// TestScanPrefixesSeesOneRevisionUnderConcurrentWriter reads alpha/ and beta/
// together while a writer sets both counters in one transaction, and asserts
// every read is the complete state at its reported revision (M265, C1).
func TestScanPrefixesSeesOneRevisionUnderConcurrentWriter(t *testing.T) {
	memoryStore := NewMemoryStore()
	defer memoryStore.Close()
	seedSnapshotFillerFacts(t, memoryStore)

	// The writer is the only one: the revision after its commit is the commit's.
	commitCounters := func(counterValue int) (int64, error) {
		encodedValue := []byte(strconv.Itoa(counterValue))
		if _, transactionError := memoryStore.Transaction(testContext, nil, []Op{
			{Type: OpPut, Key: snapshotAlphaCounterKey, Value: encodedValue},
			{Type: OpPut, Key: snapshotBetaCounterKey, Value: encodedValue},
		}, nil); transactionError != nil {
			return 0, transactionError
		}
		return memoryStore.Revision(testContext)
	}
	seedRevision, seedError := commitCounters(0)
	if seedError != nil {
		t.Fatalf("seed counters: %v", seedError)
	}

	reads, commits := runSnapshotReadsUnderWriter(t, memoryStore, commitCounters)
	verifyReadsMatchCommits(t, append([]counterCommit{{revision: seedRevision, counterValue: 0}}, commits...), reads)
}

// assertOverLimitSnapshotReadRefused asserts a read of one prefix more than
// MaxPrefixesPerSnapshotRead is refused with no result and an error naming
// the count and the limit (M265 D3).
func assertOverLimitSnapshotReadRefused(t *testing.T, stateStore StateStore) {
	t.Helper()
	overLimitPrefixes := make([]string, snapshotOverLimitPrefixSize)
	for prefixIndex := range overLimitPrefixes {
		overLimitPrefixes[prefixIndex] = fmt.Sprintf("prefix-%03d/", prefixIndex)
	}
	scanResult, scanError := stateStore.ScanPrefixesAtOneRevision(testContext, overLimitPrefixes)
	if scanError == nil {
		t.Fatalf("expected %d prefixes refused, got %d facts", len(overLimitPrefixes), len(scanResult.Facts))
	}
	if scanResult != nil {
		t.Fatalf("a refused read returned a result: %+v", scanResult)
	}
	if !strings.Contains(scanError.Error(), strconv.Itoa(snapshotOverLimitPrefixSize)) ||
		!strings.Contains(scanError.Error(), strconv.Itoa(MaxPrefixesPerSnapshotRead)) {
		t.Fatalf("error %q does not name the count %d and the limit %d",
			scanError, snapshotOverLimitPrefixSize, MaxPrefixesPerSnapshotRead)
	}
}

// assertEmptySnapshotReadReturnsNoFacts asserts an empty prefix list reads
// successfully and returns no facts.
func assertEmptySnapshotReadReturnsNoFacts(t *testing.T, stateStore StateStore) {
	t.Helper()
	emptyResult, emptyError := stateStore.ScanPrefixesAtOneRevision(testContext, nil)
	if emptyError != nil {
		t.Fatalf("empty prefix list failed: %v", emptyError)
	}
	if len(emptyResult.Facts) != 0 {
		t.Fatalf("empty prefix list returned %d facts", len(emptyResult.Facts))
	}
}

// TestScanPrefixesRefusesMoreThanTheOperationLimit asserts a read over more
// prefixes than etcd serves in one transaction is refused with an error that
// names the count and the limit, and that an empty list returns no facts.
func TestScanPrefixesRefusesMoreThanTheOperationLimit(t *testing.T) {
	memoryStore := NewMemoryStore()
	defer memoryStore.Close()
	memoryStore.Put(testContext, "alpha/item", []byte("1"))

	assertOverLimitSnapshotReadRefused(t, memoryStore)
	assertEmptySnapshotReadReturnsNoFacts(t, memoryStore)
}

// TestScanPrefixesReturnsPrefixesInOrder asserts the facts come prefix by
// prefix in the order given, each prefix sorted by key, and that facts under
// overlapping prefixes are returned once per prefix, as per-prefix scans did.
func TestScanPrefixesReturnsPrefixesInOrder(t *testing.T) {
	memoryStore := NewMemoryStore()
	defer memoryStore.Close()
	for _, key := range []string{"beta/b", "beta/a", "alpha/z", "alpha/y"} {
		memoryStore.Put(testContext, key, []byte("v"))
	}

	scanResult, scanError := memoryStore.ScanPrefixesAtOneRevision(testContext, []string{"beta/", "alpha/", "alpha/z"})
	if scanError != nil {
		t.Fatalf("snapshot read failed: %v", scanError)
	}
	var returnedKeys []string
	for _, fact := range scanResult.Facts {
		returnedKeys = append(returnedKeys, fact.Key)
	}
	expectedKeys := []string{"beta/a", "beta/b", "alpha/y", "alpha/z", "alpha/z"}
	if strings.Join(returnedKeys, ",") != strings.Join(expectedKeys, ",") {
		t.Fatalf("expected keys %v, got %v", expectedKeys, returnedKeys)
	}
	currentRevision, _ := memoryStore.Revision(testContext)
	if scanResult.Revision != currentRevision {
		t.Fatalf("expected revision %d, got %d", currentRevision, scanResult.Revision)
	}
}
