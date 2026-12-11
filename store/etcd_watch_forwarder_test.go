// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

//go:build etcd_integration

package store

import (
	"bytes"
	"context"
	"runtime"
	"testing"

	"github.com/boyadzhievb/ccattler/store/etcdtest"
)

// forwarderFunctionName names the etcd watch forwarder in goroutine stacks.
const forwarderFunctionName = "store.(*EtcdStore).forwardEtcdWatchEvents"

// goroutineStackBufferSize is the buffer for one dump of every goroutine's stack.
const goroutineStackBufferSize = 1 << 22

// countForwarderGoroutines counts the goroutines running the etcd forwarder.
func countForwarderGoroutines() int {
	stackDump := make([]byte, goroutineStackBufferSize)
	stackDump = stackDump[:runtime.Stack(stackDump, true)]
	forwarderCount := 0
	for _, goroutineStack := range bytes.Split(stackDump, []byte("\n\n")) {
		if bytes.Contains(goroutineStack, []byte(forwarderFunctionName)) {
			forwarderCount++
		}
	}
	return forwarderCount
}

// TestEtcdForwarderReturnsWhenAWatchOwingAMarkerIsCancelled (M305 D1,
// required property 3): a consumer that never reads overflows its watch, so
// the forwarder waits to offer the owed marker; cancelling the watch ends the
// forwarder, which closes the channel after the held events and no marker.
func TestEtcdForwarderReturnsWhenAWatchOwingAMarkerIsCancelled(t *testing.T) {
	etcdStore := createTestEtcdStore(t, etcdtest.Start(t, etcdtest.WithName("forwarder-cancel")), "/ccattler-test/ForwarderCancel/")
	forwardersBefore := countForwarderGoroutines()
	watchContext, cancelWatch := context.WithCancel(t.Context())
	defer cancelWatch()
	overflowWatch, watchError := etcdStore.Watch(watchContext, "/f/", WatchOption{Prefix: true})
	if watchError != nil {
		t.Fatal(watchError)
	}
	sentinelWatch := openWatchFromNextRevision(t, t.Context(), etcdStore, overflowSentinelKey, false)
	// The last fill write is dropped, so the marker is owed when this returns.
	stallWatchPastItsChannel(t, etcdStore, overflowWatch, sentinelWatch, "/f/", cap(overflowWatch)+1)
	if forwardersNow := countForwarderGoroutines(); forwardersNow != forwardersBefore+2 {
		t.Fatalf("%d forwarders run with two watches open, want %d", forwardersNow, forwardersBefore+2)
	}
	cancelWatch()
	waitForContractCondition(t, "the cancelled watch's forwarder to return", func() bool {
		return countForwarderGoroutines() == forwardersBefore+1 // the sentinel watch's forwarder remains
	})
	heldCount := 0
	for heldEvent := range overflowWatch {
		if heldEvent.Type != EventPut {
			t.Errorf("cancelled watch held an event of type %d, want only the held puts", heldEvent.Type)
		}
		heldCount++
	}
	if heldCount != cap(overflowWatch) {
		t.Errorf("cancelled watch held %d events, want %d", heldCount, cap(overflowWatch))
	}
}
