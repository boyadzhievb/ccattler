// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

//go:build etcd_integration

package store

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	clientv3 "go.etcd.io/etcd/client/v3"
)

// Sizes of the response-too-large test: the client accepts responses up to
// smallReceiveLimitBytes; each prefix holds about 60% of that, so each fits
// alone and both together don't.
const (
	smallReceiveLimitBytes      = 64 * 1024
	oversizedPrefixFactCount    = 6
	oversizedPrefixValueBytes   = smallReceiveLimitBytes / 10
	snapshotTestEtcdDialTimeout = 5 * time.Second
)

// readCountingKV wraps an etcd client's KV and counts every Get, Txn and Do,
// so a test can prove how many reads a store call made.
type readCountingKV struct {
	clientv3.KV
	// readCalls counts Get, Txn and Do calls.
	readCalls atomic.Int32
}

// Get counts the call and delegates.
func (countingKV *readCountingKV) Get(ctx context.Context, key string, options ...clientv3.OpOption) (*clientv3.GetResponse, error) {
	countingKV.readCalls.Add(1)
	return countingKV.KV.Get(ctx, key, options...)
}

// Txn counts the call and delegates.
func (countingKV *readCountingKV) Txn(ctx context.Context) clientv3.Txn {
	countingKV.readCalls.Add(1)
	return countingKV.KV.Txn(ctx)
}

// Do counts the call and delegates.
func (countingKV *readCountingKV) Do(ctx context.Context, operation clientv3.Op) (clientv3.OpResponse, error) {
	countingKV.readCalls.Add(1)
	return countingKV.KV.Do(ctx, operation)
}

// createCountingEtcdStore builds an etcd store whose client counts reads and
// accepts responses up to receiveLimitBytes (0: the client default).
func createCountingEtcdStore(t *testing.T, testName string, receiveLimitBytes int) (*EtcdStore, *readCountingKV) {
	t.Helper()
	etcdClient, clientError := clientv3.New(clientv3.Config{
		Endpoints:          []string{testEtcdEndpoint()},
		DialTimeout:        snapshotTestEtcdDialTimeout,
		MaxCallRecvMsgSize: receiveLimitBytes,
	})
	if clientError != nil {
		t.Fatalf("etcd client: %v", clientError)
	}
	countingKV := &readCountingKV{KV: etcdClient.KV}
	etcdClient.KV = countingKV
	uniquePrefix := fmt.Sprintf("/ccattler-test/%s/%d/", testName, time.Now().UnixNano())
	return NewEtcdStoreFromClient(etcdClient, uniquePrefix), countingKV
}

// TestEtcdScanPrefixesSeesOneRevisionUnderConcurrentWriter is the etcd case of
// TestScanPrefixesSeesOneRevisionUnderConcurrentWriter: the writer's commit
// revision is its own transaction's header revision.
func TestEtcdScanPrefixesSeesOneRevisionUnderConcurrentWriter(t *testing.T) {
	etcdStore, connectionError := createTestEtcdStore("ScanPrefixesConcurrentWriter")
	if connectionError != nil {
		t.Fatalf("failed to create etcd store: %v", connectionError)
	}
	defer cleanupTestEtcdStore(t, etcdStore)
	seedSnapshotFillerFacts(t, etcdStore)

	commitCounters := func(counterValue int) (int64, error) {
		encodedValue := strconv.Itoa(counterValue)
		transactionResponse, commitError := etcdStore.etcdClient.Txn(testContext).Then(
			clientv3.OpPut(etcdStore.prefixedKey(snapshotAlphaCounterKey), encodedValue),
			clientv3.OpPut(etcdStore.prefixedKey(snapshotBetaCounterKey), encodedValue),
		).Commit()
		if commitError != nil {
			return 0, commitError
		}
		return transactionResponse.Header.Revision, nil
	}
	seedRevision, seedError := commitCounters(0)
	if seedError != nil {
		t.Fatalf("seed counters: %v", seedError)
	}

	reads, commits := runSnapshotReadsUnderWriter(t, etcdStore, commitCounters)
	verifyReadsMatchCommits(t, append([]counterCommit{{revision: seedRevision, counterValue: 0}}, commits...), reads)
}

// TestEtcdScanPrefixesRefusesMoreThanTheOperationLimit asserts etcd refuses
// 129 prefixes before any read, with the count and the limit in the error, and
// returns no facts for an empty list.
func TestEtcdScanPrefixesRefusesMoreThanTheOperationLimit(t *testing.T) {
	etcdStore, countingKV := createCountingEtcdStore(t, "ScanPrefixesLimit", 0)
	defer cleanupTestEtcdStore(t, etcdStore)
	if _, putError := etcdStore.Put(testContext, "alpha/item", []byte("1")); putError != nil {
		t.Fatalf("seed: %v", putError)
	}

	overLimitPrefixes := make([]string, snapshotOverLimitPrefixSize)
	for prefixIndex := range overLimitPrefixes {
		overLimitPrefixes[prefixIndex] = fmt.Sprintf("prefix-%03d/", prefixIndex)
	}
	countingKV.readCalls.Store(0)
	scanResult, scanError := etcdStore.ScanPrefixesAtOneRevision(testContext, overLimitPrefixes)
	if scanError == nil || scanResult != nil {
		t.Fatalf("expected %d prefixes refused with no result, got %+v, %v", len(overLimitPrefixes), scanResult, scanError)
	}
	if !strings.Contains(scanError.Error(), strconv.Itoa(snapshotOverLimitPrefixSize)) ||
		!strings.Contains(scanError.Error(), strconv.Itoa(MaxPrefixesPerSnapshotRead)) {
		t.Fatalf("error %q does not name the count and the limit", scanError)
	}
	if readCalls := countingKV.readCalls.Load(); readCalls != 0 {
		t.Fatalf("a refused read made %d etcd calls", readCalls)
	}

	emptyResult, emptyError := etcdStore.ScanPrefixesAtOneRevision(testContext, nil)
	if emptyError != nil {
		t.Fatalf("empty prefix list failed: %v", emptyError)
	}
	if len(emptyResult.Facts) != 0 {
		t.Fatalf("empty prefix list returned %d facts", len(emptyResult.Facts))
	}
}

// TestEtcdScanPrefixesFailsWholeWhenResponseTooLarge asserts that a snapshot
// whose response exceeds the client's receive limit fails whole: an error, no
// facts, and exactly one etcd call (no fall-back to one read per prefix).
func TestEtcdScanPrefixesFailsWholeWhenResponseTooLarge(t *testing.T) {
	etcdStore, countingKV := createCountingEtcdStore(t, "ScanPrefixesTooLarge", smallReceiveLimitBytes)
	defer cleanupTestEtcdStore(t, etcdStore)

	oversizedValue := []byte(strings.Repeat("x", oversizedPrefixValueBytes))
	for factIndex := 0; factIndex < oversizedPrefixFactCount; factIndex++ {
		for _, prefix := range []string{snapshotAlphaPrefix, snapshotBetaPrefix} {
			if _, putError := etcdStore.Put(testContext, fmt.Sprintf("%sbig/%02d", prefix, factIndex), oversizedValue); putError != nil {
				t.Fatalf("seed: %v", putError)
			}
		}
	}
	for _, prefix := range []string{snapshotAlphaPrefix, snapshotBetaPrefix} {
		if _, aloneError := etcdStore.ScanWithRevision(testContext, prefix); aloneError != nil {
			t.Fatalf("prefix %s alone must fit the receive limit: %v", prefix, aloneError)
		}
	}

	countingKV.readCalls.Store(0)
	scanResult, scanError := etcdStore.ScanPrefixesAtOneRevision(testContext, []string{snapshotAlphaPrefix, snapshotBetaPrefix})
	if scanError == nil {
		t.Fatalf("expected the combined read over the receive limit to fail, got %d facts", len(scanResult.Facts))
	}
	if scanResult != nil {
		t.Fatalf("a failed read returned a result: %d facts", len(scanResult.Facts))
	}
	if readCalls := countingKV.readCalls.Load(); readCalls != 1 {
		t.Fatalf("expected exactly one etcd read and no fall-back, got %d", readCalls)
	}
}
