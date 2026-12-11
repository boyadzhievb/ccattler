// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package store

import (
	"context"
	"errors"
	"maps"
	"strconv"
	"sync"
	"time"
)

// Watch, overflow and compaction cases of the store contract suite
// (contract_test.go has the framework).

// concurrentWatchWriters and concurrentWatchChangesPerWriter: four writers
// commit 100 changes each (spec scenario "Concurrent writers").
const (
	concurrentWatchWriters          = 4
	concurrentWatchChangesPerWriter = 100
)

// watchInFlightShareOfChannel: the concurrent-writer case keeps at most
// 1/watchInFlightShareOfChannel of the watch channel's capacity in flight.
const watchInFlightShareOfChannel = 2

// overflowIdleBound is how long the idle-store overflow case waits for the
// marker after the consumer has read every held event.
const overflowIdleBound = 2 * time.Second

// overflowIdleInterval is how long the two-gap case keeps the store idle
// between its gaps (spec: at least 1 second), expecting no event.
const overflowIdleInterval = time.Second

// overflowGapsOnOneWatch is how many gaps the two-gap case makes on one watch.
const overflowGapsOnOneWatch = 2

// overflowOncePerGapRounds is how many rounds the once-per-gap case runs on
// one watch; with a 256-slot channel they stay under etcd's write burst.
const overflowOncePerGapRounds = 3

// overflowFreedSlots is how many held changes the once-per-gap case reads
// before its later change: room for the marker and the change together.
const overflowFreedSlots = 2

// overflowSentinelKey is written after the fill, outside the overflowed
// watch's prefix, to know the store has sent every fill event.
const overflowSentinelKey = "/overflow-sentinel"

// resyncWriterCommits is how many changes the resync case's writer commits.
const resyncWriterCommits = 300

// resyncWriterKeyCount is how many keys the resync writer cycles through.
const resyncWriterKeyCount = 10

// resyncDeleteEvery makes every third resync change a delete.
const resyncDeleteEvery = 3

// checkWatchMatchesKeyOrPrefix: a key watch gets only its key, a prefix
// watch only keys under the prefix.
func checkWatchMatchesKeyOrPrefix(t contractT, fixture storeContractFixture) {
	stateStore := fixture.stateStore
	keyWatch := openWatchFromNextRevision(t, t.Context(), stateStore, "/a", false)
	prefixWatch := openWatchFromNextRevision(t, t.Context(), stateStore, "/a/", true)
	mustPut(t, stateStore, "/a", "v1")
	mustPut(t, stateStore, "/a/1", "v1")
	mustPut(t, stateStore, "/ab", "v1")
	mustPut(t, stateStore, "/a", "end")
	mustPut(t, stateStore, "/a/end", "end")
	expectPutEvent(t, keyWatch, "/a", "v1")
	expectPutEvent(t, keyWatch, "/a", "end")
	expectPutEvent(t, prefixWatch, "/a/1", "v1")
	expectPutEvent(t, prefixWatch, "/a/end", "end")
}

// checkWatchOrdersConcurrentWriters: a prefix watch gets every change of four
// concurrent writers once, in strictly ascending revision order.
func checkWatchOrdersConcurrentWriters(t contractT, fixture storeContractFixture) {
	stateStore := fixture.stateStore
	watchChannel := openWatchFromNextRevision(t, t.Context(), stateStore, "/w/", true)
	totalChanges := concurrentWatchWriters * concurrentWatchChangesPerWriter
	// The writers keep at most half the channel uncommitted to the consumer, so
	// a consumer that keeps up never overflows; overflow has its own cases.
	inFlightChanges := make(chan struct{}, cap(watchChannel)/watchInFlightShareOfChannel)
	consumerDone := make(chan struct{})
	receivedEvents := make(chan []Event, 1)
	go func() {
		defer close(consumerDone)
		receivedEvents <- collectEventsUntil(watchChannel, totalChanges, contractEventTimeout, func() {
			releaseInFlightSlot(inFlightChanges)
		})
	}()
	var writersDone sync.WaitGroup
	for writerIndex := range concurrentWatchWriters {
		writersDone.Go(func() { writePutDeletePairs(t, stateStore, writerIndex, inFlightChanges, consumerDone) })
	}
	writersDone.Wait()
	events := <-receivedEvents
	if len(events) != totalChanges {
		t.Fatalf("watch received %d events, want %d", len(events), totalChanges)
	}
	seenChanges := map[string]bool{}
	for eventIndex, event := range events {
		if event.Type != EventPut && event.Type != EventDelete {
			t.Fatalf("event %d is %s, want a put or delete", eventIndex, describeContractEvent(event))
		}
		if eventIndex > 0 && event.Fact.Revision <= events[eventIndex-1].Fact.Revision {
			t.Errorf("event %d at revision %d after one at %d", eventIndex, event.Fact.Revision, events[eventIndex-1].Fact.Revision)
		}
		changeIdentity := event.Fact.Key + "@" + strconv.FormatInt(event.Fact.Revision, 10)
		if seenChanges[changeIdentity] {
			t.Errorf("change %s delivered twice", changeIdentity)
		}
		seenChanges[changeIdentity] = true
	}
}

// writePutDeletePairs commits concurrentWatchChangesPerWriter changes on the
// writer's own key: a put and a delete in turn. Each change first takes a slot
// in inFlightChanges, which the consumer frees; it stops when the consumer has.
func writePutDeletePairs(t contractT, stateStore StateStore, writerIndex int, inFlightChanges chan<- struct{}, consumerDone <-chan struct{}) {
	key := "/w/writer-" + strconv.Itoa(writerIndex)
	takeSlot := func() bool {
		select {
		case inFlightChanges <- struct{}{}:
			return true
		case <-consumerDone:
			return false
		}
	}
	for changeIndex := 0; changeIndex < concurrentWatchChangesPerWriter; changeIndex += 2 {
		if !takeSlot() {
			return
		}
		if _, putError := stateStore.Put(t.Context(), key, []byte(strconv.Itoa(changeIndex))); putError != nil {
			t.Errorf("writer %d: Put: %v", writerIndex, putError)
			return
		}
		if !takeSlot() {
			return
		}
		if deleteError := stateStore.Delete(t.Context(), key); deleteError != nil {
			t.Errorf("writer %d: Delete: %v", writerIndex, deleteError)
			return
		}
	}
}

// collectEventsUntil reads up to wantCount events as fast as it can, with one
// deadline for the whole read and no timer per event, calling onEvent (if not
// nil) after each; it stops early when the channel closes. Markers count as
// events, so a caller that wants only changes sees an unexpected marker.
func collectEventsUntil(watchChannel <-chan Event, wantCount int, timeout time.Duration, onEvent func()) []Event {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	events := make([]Event, 0, wantCount)
	for len(events) < wantCount {
		select {
		case event, open := <-watchChannel:
			if !open {
				return events
			}
			events = append(events, event)
			if onEvent != nil {
				onEvent()
			}
		case <-deadline.C:
			return events
		}
	}
	return events
}

// receiveWithin returns the next event, or false when the channel closes or
// nothing arrives within the timeout.
func receiveWithin(watchChannel <-chan Event, timeout time.Duration) (Event, bool) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case event, open := <-watchChannel:
		return event, open
	case <-timer.C:
		return Event{}, false
	}
}

// expectChannelClosed fails the case unless watchChannel closes within
// contractEventTimeout: an event and a timeout are both failures, told apart.
// It reports whether the channel closed.
func expectChannelClosed(t contractT, watchChannel <-chan Event, situation string) bool {
	t.Helper()
	timer := time.NewTimer(contractEventTimeout)
	defer timer.Stop()
	select {
	case event, open := <-watchChannel:
		if open {
			t.Errorf("%s: got %s, want the channel closed", situation, describeContractEvent(event))
		}
		return !open
	case <-timer.C:
		t.Errorf("%s: the channel did not close within %s", situation, contractEventTimeout)
		return false
	}
}

// checkWatchCarriesPreviousValueAndDeletes: put, update and delete arrive
// with the previous value where there was one.
func checkWatchCarriesPreviousValueAndDeletes(t contractT, fixture storeContractFixture) {
	stateStore := fixture.stateStore
	const key = "/prev/k"
	watchChannel := openWatchFromNextRevision(t, t.Context(), stateStore, key, false)
	mustPut(t, stateStore, key, "v1")
	mustPut(t, stateStore, key, "v2")
	if deleteError := stateStore.Delete(t.Context(), key); deleteError != nil {
		t.Fatalf("Delete: %v", deleteError)
	}
	if createEvent := expectPutEvent(t, watchChannel, key, "v1"); createEvent.Prev != nil {
		t.Errorf("create event has previous %q, want none", createEvent.Prev.Value)
	}
	if updateEvent := expectPutEvent(t, watchChannel, key, "v2"); updateEvent.Prev == nil || string(updateEvent.Prev.Value) != "v1" {
		t.Errorf("update event previous %v, want v1", updateEvent.Prev)
	}
	deleteEvent := receiveContractEvent(t, watchChannel, "delete")
	if deleteEvent.Type != EventDelete || deleteEvent.Fact.Key != key {
		t.Errorf("got %s, want a delete of %s", describeContractEvent(deleteEvent), key)
	}
	if deleteEvent.Prev == nil || string(deleteEvent.Prev.Value) != "v2" {
		t.Errorf("delete event previous %v, want v2", deleteEvent.Prev)
	}
}

// checkWatchClosesOnCancel: cancelling the watch's context closes its
// channel, and a later write is not delivered.
func checkWatchClosesOnCancel(t contractT, fixture storeContractFixture) {
	stateStore := fixture.stateStore
	watchContext, cancelWatch := context.WithCancel(t.Context())
	watchChannel := openWatchFromNextRevision(t, watchContext, stateStore, "/cancel/k", false)
	cancelWatch()
	if !expectChannelClosed(t, watchChannel, "after cancel") {
		t.Fatalf("the watch channel stayed open after cancel")
	}
	mustPut(t, stateStore, "/cancel/k", "after cancel")
	if event, open := <-watchChannel; open {
		t.Errorf("a write after cancel was delivered: %s", describeContractEvent(event))
	}
}

// checkWatchFromRevisionReplaysTheGap: scan, writes, then a watch from the
// scan's revision + 1 delivers the gap and then live changes, each once.
func checkWatchFromRevisionReplaysTheGap(t contractT, fixture storeContractFixture) {
	stateStore := fixture.stateStore
	mustPut(t, stateStore, "/s/seed", "seed")
	mustPut(t, stateStore, "/s/kept", "before")
	scanResult, scanError := stateStore.ScanWithRevision(t.Context(), "/s/")
	if scanError != nil {
		t.Fatalf("ScanWithRevision: %v", scanError)
	}
	mustPut(t, stateStore, "/s/kept", "overwritten")
	mustPut(t, stateStore, "/s/a", "a")
	mustPut(t, stateStore, "/outside/x", "not under the prefix")
	mustPut(t, stateStore, "/s/b", "b")
	mustPut(t, stateStore, "/s/c", "c")
	if deleteError := stateStore.Delete(t.Context(), "/s/seed"); deleteError != nil {
		t.Fatalf("Delete: %v", deleteError)
	}
	watchChannel, watchError := stateStore.Watch(t.Context(), "/s/", WatchOption{Prefix: true, StartRevision: scanResult.Revision + 1})
	if watchError != nil {
		t.Fatalf("Watch: %v", watchError)
	}
	keyWatchChannel, keyWatchError := stateStore.Watch(t.Context(), "/s/b", WatchOption{StartRevision: scanResult.Revision + 1})
	if keyWatchError != nil {
		t.Fatalf("exact-key Watch: %v", keyWatchError)
	}
	mustPut(t, stateStore, "/s/d", "d")
	expectPutEvent(t, keyWatchChannel, "/s/b", "b")
	expectNoContractEvent(t, keyWatchChannel, "on the exact-key watch after /s/b")
	expectPutEvent(t, watchChannel, "/s/kept", "overwritten")
	expectPutEvent(t, watchChannel, "/s/a", "a")
	expectPutEvent(t, watchChannel, "/s/b", "b")
	expectPutEvent(t, watchChannel, "/s/c", "c")
	if deleteEvent := receiveContractEvent(t, watchChannel, "replayed delete"); deleteEvent.Type != EventDelete || deleteEvent.Fact.Key != "/s/seed" {
		t.Errorf("got %s, want the delete of /s/seed", describeContractEvent(deleteEvent))
	}
	expectPutEvent(t, watchChannel, "/s/d", "d")
	expectNoContractEvent(t, watchChannel, "after the replay and the live change")
}

// checkWatchFromNextRevisionWaits: a watch from the next revision receives
// nothing until the next write, then that write.
func checkWatchFromNextRevisionWaits(t contractT, fixture storeContractFixture) {
	stateStore := fixture.stateStore
	mustPut(t, stateStore, "/n/seed", "seed")
	watchChannel := openWatchFromNextRevision(t, t.Context(), stateStore, "/n/", true)
	expectNoContractEvent(t, watchChannel, "before the next write")
	mustPut(t, stateStore, "/n/k", "next")
	expectPutEvent(t, watchChannel, "/n/k", "next")
}

// fillWatchPastItsChannel opens a prefix watch, commits twice its channel's
// capacity under prefix without reading, and returns once the channel is full
// and the store has sent every fill event (a sentinel on another watch arrived).
func fillWatchPastItsChannel(t contractT, stateStore StateStore, prefix string) (<-chan Event, []int64) {
	t.Helper()
	overflowWatch := openWatchFromNextRevision(t, t.Context(), stateStore, prefix, true)
	sentinelWatch := openWatchFromNextRevision(t, t.Context(), stateStore, overflowSentinelKey, false)
	return overflowWatch, stallWatchPastItsChannel(t, stateStore, overflowWatch, sentinelWatch, prefix, 2*cap(overflowWatch))
}

// stallWatchPastItsChannel commits fillCount puts under keyPrefix (more than
// the channel holds) while overflowWatch's consumer reads nothing, retrying a
// rate-limited put. It returns their revisions once the channel is full and
// the store has sent every one: a sentinel put, valued keyPrefix so each gap
// writes a new value, arrived on sentinelWatch.
func stallWatchPastItsChannel(t contractT, stateStore StateStore, overflowWatch <-chan Event, sentinelWatch <-chan Event, keyPrefix string, fillCount int) []int64 {
	t.Helper()
	channelCapacity := cap(overflowWatch)
	fillRevisions := make([]int64, 0, fillCount)
	for fillIndex := range fillCount {
		fillRevisions = append(fillRevisions, mustPutRetryingRateLimit(t, stateStore, keyPrefix+strconv.Itoa(fillIndex), "fill"))
	}
	waitForContractCondition(t, "the overflowed watch's channel to fill", func() bool { return len(overflowWatch) == channelCapacity })
	mustPutRetryingRateLimit(t, stateStore, overflowSentinelKey, keyPrefix)
	expectPutEvent(t, sentinelWatch, overflowSentinelKey, keyPrefix)
	return fillRevisions
}

// mustPutRetryingRateLimit puts key = value, retrying while the store answers
// ErrWriteRateLimited (which tells callers to retry), and returns the
// revision; any other error fails the case.
func mustPutRetryingRateLimit(t contractT, stateStore StateStore, key string, value string) int64 {
	t.Helper()
	for {
		revision, putError := stateStore.Put(t.Context(), key, []byte(value))
		if errors.Is(putError, ErrWriteRateLimited) {
			continue
		}
		if putError != nil {
			t.Fatalf("Put(%s): %v", key, putError)
		}
		return revision
	}
}

// waitForContractCondition polls condition until it holds, failing the case
// after contractEventTimeout.
func waitForContractCondition(t contractT, description string, condition func() bool) {
	t.Helper()
	deadline := time.NewTimer(contractEventTimeout)
	defer deadline.Stop()
	pollTicker := time.NewTicker(contractPollInterval)
	defer pollTicker.Stop()
	for !condition() {
		select {
		case <-deadline.C:
			t.Fatalf("waited %s for %s", contractEventTimeout, description)
		case <-pollTicker.C:
		}
	}
}

// readHeldFillEvents reads the events the full channel held and checks they
// are the first fill changes, in order.
func readHeldFillEvents(t contractT, overflowWatch <-chan Event, fillRevisions []int64) {
	t.Helper()
	expectFillPuts(t, overflowWatch, fillRevisions[:cap(overflowWatch)])
}

// expectFillPuts reads one event per revision and checks each is the fill put
// at that revision, in order.
func expectFillPuts(t contractT, overflowWatch <-chan Event, wantRevisions []int64) {
	t.Helper()
	for heldIndex, wantRevision := range wantRevisions {
		event := receiveContractEvent(t, overflowWatch, "held fill event")
		if event.Type != EventPut || event.Fact.Revision != wantRevision {
			t.Fatalf("held event %d is %s, want the fill put at revision %d", heldIndex, describeContractEvent(event), wantRevision)
		}
	}
}

// checkOverflowMarkerPrecedesLaterChanges: after events were dropped, the
// consumer reads EventOverflow before any later change.
func checkOverflowMarkerPrecedesLaterChanges(t contractT, fixture storeContractFixture) {
	stateStore := fixture.stateStore
	overflowWatch, fillRevisions := fillWatchPastItsChannel(t, stateStore, "/overflow/")
	readHeldFillEvents(t, overflowWatch, fillRevisions)
	mustPut(t, stateStore, "/overflow/later", "later")
	if markerEvent := receiveContractEvent(t, overflowWatch, "after the held events"); markerEvent.Type != EventOverflow {
		t.Fatalf("after the held events: got %s, want EventOverflow", describeContractEvent(markerEvent))
	}
	for {
		event := receiveContractEvent(t, overflowWatch, "the later change")
		if event.Fact.Key == "/overflow/later" {
			return
		}
	}
}

// checkOverflowMarkerReachesIdleWatcher: after events were dropped and nothing
// else is committed, the consumer still reads EventOverflow within a bound
// (M305 D1; a known gap on both backends until M305).
func checkOverflowMarkerReachesIdleWatcher(t contractT, fixture storeContractFixture) {
	stateStore := fixture.stateStore
	overflowWatch, fillRevisions := fillWatchPastItsChannel(t, stateStore, "/overflow/")
	readHeldFillEvents(t, overflowWatch, fillRevisions)
	expectOverflowMarkerWithoutWrite(t, overflowWatch, "idle store")
}

// expectOverflowMarkerWithoutWrite fails the case unless the next event is
// EventOverflow, arriving within overflowIdleBound with no further write.
func expectOverflowMarkerWithoutWrite(t contractT, overflowWatch <-chan Event, situation string) {
	t.Helper()
	markerEvent, received := receiveWithin(overflowWatch, overflowIdleBound)
	if !received {
		t.Fatalf("%s: no EventOverflow within %s after the %d held events", situation, overflowIdleBound, cap(overflowWatch))
	}
	if markerEvent.Type != EventOverflow {
		t.Fatalf("%s: got %s after the held events, want EventOverflow", situation, describeContractEvent(markerEvent))
	}
}

// checkOverflowMarkerReachesIdleWatcherAgain: two gaps on one watch, with an
// idle interval between them and nothing committed after either; the
// consumer keeps reading the same channel and reads, in order, the first
// gap's held changes, one marker, nothing while idle, the second gap's held
// changes, one marker, and then a later change (M305 D1 property 5).
func checkOverflowMarkerReachesIdleWatcherAgain(t contractT, fixture storeContractFixture) {
	stateStore := fixture.stateStore
	overflowWatch := openWatchFromNextRevision(t, t.Context(), stateStore, "/again/", true)
	sentinelWatch := openWatchFromNextRevision(t, t.Context(), stateStore, overflowSentinelKey, false)
	gapFillCount := cap(overflowWatch) + 1
	for gapIndex := range overflowGapsOnOneWatch {
		situation := "idle store, gap " + strconv.Itoa(gapIndex+1)
		if gapIndex > 0 {
			expectNoContractEventFor(t, overflowWatch, overflowIdleInterval, "the idle interval after the first marker")
		}
		gapPrefix := "/again/gap-" + strconv.Itoa(gapIndex+1) + "-"
		fillRevisions := stallWatchPastItsChannel(t, stateStore, overflowWatch, sentinelWatch, gapPrefix, gapFillCount)
		readHeldFillEvents(t, overflowWatch, fillRevisions)
		expectOverflowMarkerWithoutWrite(t, overflowWatch, situation)
	}
	mustPutRetryingRateLimit(t, stateStore, "/again/last", "last")
	expectPutEvent(t, overflowWatch, "/again/last", "last")
	expectNoContractEvent(t, overflowWatch, "after the last change")
}

// checkOverflowMarkerSentOncePerGap: in each round a stalled consumer frees
// two slots, one more change is committed while the store may be retrying
// the marker, and the consumer reads the rest of the held changes, exactly
// one marker, then the later change, and nothing else (M305 D1 property 4).
func checkOverflowMarkerSentOncePerGap(t contractT, fixture storeContractFixture) {
	stateStore := fixture.stateStore
	overflowWatch := openWatchFromNextRevision(t, t.Context(), stateStore, "/once/", true)
	sentinelWatch := openWatchFromNextRevision(t, t.Context(), stateStore, overflowSentinelKey, false)
	channelCapacity := cap(overflowWatch)
	for roundIndex := range overflowOncePerGapRounds {
		roundPrefix := "/once/round-" + strconv.Itoa(roundIndex) + "-"
		fillRevisions := stallWatchPastItsChannel(t, stateStore, overflowWatch, sentinelWatch, roundPrefix, channelCapacity+1)
		expectFillPuts(t, overflowWatch, fillRevisions[:overflowFreedSlots])
		laterKey := roundPrefix + "later"
		mustPutRetryingRateLimit(t, stateStore, laterKey, "later")
		expectFillPuts(t, overflowWatch, fillRevisions[overflowFreedSlots:channelCapacity])
		if markerEvent := receiveContractEvent(t, overflowWatch, "the round's marker"); markerEvent.Type != EventOverflow {
			t.Fatalf("round %d: got %s after the held changes, want one EventOverflow", roundIndex, describeContractEvent(markerEvent))
		}
		if laterEvent := receiveContractEvent(t, overflowWatch, "the later change"); laterEvent.Type != EventPut || laterEvent.Fact.Key != laterKey {
			t.Fatalf("round %d: got %s after the marker, want the put of %s", roundIndex, describeContractEvent(laterEvent), laterKey)
		}
		expectNoContractEventFor(t, overflowWatch, overflowIdleBound, "round "+strconv.Itoa(roundIndex)+" after the later change")
	}
}

// checkTransactionAtLimitReachesCaughtUpWatcher: a watcher that has read
// every earlier event receives all puts of one transaction at the operation
// limit, in revision order and without EventOverflow (M305 D2).
func checkTransactionAtLimitReachesCaughtUpWatcher(t contractT, fixture storeContractFixture) {
	stateStore := fixture.stateStore
	transactionWatch := openWatchFromNextRevision(t, t.Context(), stateStore, "/t/", true)
	sentinelWatch := openWatchFromNextRevision(t, t.Context(), stateStore, overflowSentinelKey, false)
	mustPut(t, stateStore, "/t/first", "first")
	expectPutEvent(t, transactionWatch, "/t/first", "first")
	transactionPuts := contractPutOperations("/t/transaction-", TransactionOperationLimit)
	if !mustTransaction(t, stateStore, nil, transactionPuts, nil) {
		t.Fatalf("the transaction of %d puts reported failure", TransactionOperationLimit)
	}
	waitForContractCondition(t, "the transaction's events to reach the watch", func() bool {
		return len(transactionWatch) >= min(TransactionOperationLimit, cap(transactionWatch))
	})
	mustPut(t, stateStore, overflowSentinelKey, "transaction sent")
	expectPutEvent(t, sentinelWatch, overflowSentinelKey, "transaction sent")
	if heldCount := len(transactionWatch); heldCount != TransactionOperationLimit {
		t.Fatalf("the caught-up watch (channel capacity %d) holds %d of the transaction's %d puts",
			cap(transactionWatch), heldCount, TransactionOperationLimit)
	}
	wantKeys := make(map[string]bool, TransactionOperationLimit)
	for _, transactionPut := range transactionPuts {
		wantKeys[transactionPut.Key] = true
	}
	var previousRevision int64
	for eventIndex := range TransactionOperationLimit {
		event := receiveContractEvent(t, transactionWatch, "a transaction put")
		if event.Type != EventPut || !wantKeys[event.Fact.Key] || event.Fact.Revision < previousRevision {
			t.Fatalf("event %d is %s, want a not yet received put of the transaction at revision %d or later",
				eventIndex, describeContractEvent(event), previousRevision)
		}
		delete(wantKeys, event.Fact.Key)
		previousRevision = event.Fact.Revision
	}
	expectNoContractEvent(t, transactionWatch, "after the transaction's puts")
}

// checkWatchFromCompactedRevisionIsCompacted: a watch from a compacted
// revision receives EventCompacted and its channel closes.
func checkWatchFromCompactedRevisionIsCompacted(t contractT, fixture storeContractFixture) {
	stateStore := fixture.stateStore
	firstRevision := mustPut(t, stateStore, "/compacted/a", "a")
	compactedRevision := mustPut(t, stateStore, "/compacted/b", "b")
	fixture.harness.compactThrough(t, stateStore, compactedRevision)
	for _, startRevision := range []int64{firstRevision, compactedRevision} {
		watchChannel, watchError := stateStore.Watch(t.Context(), "/compacted/", WatchOption{Prefix: true, StartRevision: startRevision})
		if watchError != nil {
			t.Fatalf("Watch from %d: %v", startRevision, watchError)
		}
		if event := receiveContractEvent(t, watchChannel, "watch from a compacted revision"); event.Type != EventCompacted {
			t.Errorf("watch from compacted revision %d: got %s, want EventCompacted", startRevision, describeContractEvent(event))
		}
		expectChannelClosed(t, watchChannel, "watch from "+strconv.FormatInt(startRevision, 10)+" after EventCompacted")
	}
}

// checkResyncAfterCompactionConverges: a consumer whose watch was compacted
// rescans and rewatches while a writer commits, and ends equal to the store.
func checkResyncAfterCompactionConverges(t contractT, fixture storeContractFixture) {
	stateStore := fixture.stateStore
	seedRevision := mustPut(t, stateStore, "/r/seed", "seed")
	writerLastRevision := make(chan int64, 1)
	writerError := make(chan error, 1)
	// The writer commits as fast as it can, with no limit on the changes the
	// consumer has not read yet (M305 D3): an overflow during the resync must
	// reach the consumer as a marker, also after the writer's last change.
	go func() {
		lastRevision, writeError := writeResyncChanges(t.Context(), stateStore)
		writerError <- writeError
		writerLastRevision <- lastRevision
	}()
	fixture.harness.compactThrough(t, stateStore, seedRevision)
	compactedWatch, watchError := stateStore.Watch(t.Context(), "/r/", WatchOption{Prefix: true, StartRevision: seedRevision})
	if watchError != nil {
		t.Fatalf("Watch: %v", watchError)
	}
	if event := receiveContractEvent(t, compactedWatch, "watch from the compacted seed revision"); event.Type != EventCompacted {
		t.Fatalf("got %s, want EventCompacted", describeContractEvent(event))
	}
	consumerCopy := followPrefixUntil(t, stateStore, "/r/", writerLastRevision)
	if writeError := <-writerError; writeError != nil {
		t.Fatalf("resync writer: %v", writeError)
	}
	finalFacts, scanError := stateStore.Scan(t.Context(), "/r/")
	if scanError != nil {
		t.Fatalf("final Scan: %v", scanError)
	}
	if finalCopy := factValuesByKey(finalFacts); !maps.Equal(consumerCopy, finalCopy) {
		t.Errorf("consumer copy %v, want the final scan %v", consumerCopy, finalCopy)
	}
}

// writeResyncChanges commits resyncWriterCommits changes under /r/, ending
// with a put, as fast as it can, and returns the revision of that last put.
// A delete of a missing key makes no event and is skipped. It does not touch
// the test.
func writeResyncChanges(ctx context.Context, stateStore StateStore) (int64, error) {
	var lastRevision int64
	for commitIndex := range resyncWriterCommits {
		key := "/r/key-" + strconv.Itoa(commitIndex%resyncWriterKeyCount)
		isLast := commitIndex == resyncWriterCommits-1
		if commitIndex%resyncDeleteEvery == resyncDeleteEvery-1 && !isLast {
			if deleteError := stateStore.Delete(ctx, key); deleteError != nil && !errors.Is(deleteError, ErrKeyNotFound) {
				return lastRevision, deleteError
			}
			continue
		}
		revision, putError := stateStore.Put(ctx, key, []byte(strconv.Itoa(commitIndex)))
		if putError != nil {
			return lastRevision, putError
		}
		lastRevision = revision
	}
	return lastRevision, nil
}

// followPrefixUntil is a consumer as the Watch contract describes it: scan,
// watch from the scan's revision + 1, apply events, and rescan on
// EventOverflow or EventCompacted. It returns its copy once it has seen the
// writer's last revision.
func followPrefixUntil(t contractT, stateStore StateStore, prefix string, writerLastRevision <-chan int64) map[string]string {
	t.Helper()
	var consumerCopy map[string]string
	var observedRevision int64
	var watchChannel <-chan Event
	var cancelWatch context.CancelFunc = func() {}
	defer func() { cancelWatch() }()
	resync := func() {
		cancelWatch()
		scanResult, scanError := stateStore.ScanWithRevision(t.Context(), prefix)
		if scanError != nil {
			t.Fatalf("resync ScanWithRevision: %v", scanError)
		}
		consumerCopy, observedRevision = factValuesByKey(scanResult.Facts), scanResult.Revision
		var watchContext context.Context
		watchContext, cancelWatch = context.WithCancel(t.Context())
		openedWatch, watchError := stateStore.Watch(watchContext, prefix, WatchOption{Prefix: true, StartRevision: observedRevision + 1})
		if watchError != nil {
			t.Fatalf("resync Watch: %v", watchError)
		}
		watchChannel = openedWatch
	}
	resync()
	lastRevision := int64(-1)
	for lastRevision < 0 || observedRevision < lastRevision {
		select {
		case lastRevision = <-writerLastRevision:
			continue
		case event, open := <-watchChannel:
			if !open || event.Type == EventOverflow || event.Type == EventCompacted {
				resync()
				continue
			}
			applyEventToCopy(consumerCopy, event)
			observedRevision = event.Fact.Revision
		case <-time.After(contractEventTimeout):
			t.Fatalf("consumer at revision %d did not reach the writer's last revision %d", observedRevision, lastRevision)
		}
	}
	return consumerCopy
}

// releaseInFlightSlot frees one taken slot, if any is taken.
func releaseInFlightSlot(inFlightChanges chan struct{}) {
	select {
	case <-inFlightChanges:
	default:
	}
}

// applyEventToCopy applies one put or delete to a consumer's copy.
func applyEventToCopy(consumerCopy map[string]string, event Event) {
	if event.Type == EventDelete {
		delete(consumerCopy, event.Fact.Key)
		return
	}
	consumerCopy[event.Fact.Key] = string(event.Fact.Value)
}

// factValuesByKey maps facts to their values by key.
func factValuesByKey(facts []Fact) map[string]string {
	valuesByKey := make(map[string]string, len(facts))
	for _, fact := range facts {
		valuesByKey[fact.Key] = string(fact.Value)
	}
	return valuesByKey
}
