// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package store

import (
	"slices"
	"strconv"
	"testing"
)

// scriptedWatchSender accepts or refuses each send by a fixed script, so a
// test can free a consumer's buffer slot exactly between two sends.
type scriptedWatchSender struct {
	acceptBySend []bool      // acceptBySend says, per send attempt, whether the consumer has room
	attempts     int         // attempts counts send attempts so far
	received     []EventType // received lists the types of the accepted events, in order
}

// trySend follows the script; attempts beyond it are refused.
func (sender *scriptedWatchSender) trySend(event Event) bool {
	accepted := sender.attempts < len(sender.acceptBySend) && sender.acceptBySend[sender.attempts]
	sender.attempts++
	if accepted {
		sender.received = append(sender.received, event.Type)
	}
	return accepted
}

// TestWatchOverflowMarkerPrecedesLaterEvents: the delivery order both stores
// use (memory broadcastEventLocked, etcd forwardEtcdWatchEvents). After a dropped
// event, no later event reaches the consumer before EventOverflow: when the
// marker send finds the buffer full and a slot frees before the event's send,
// the event is dropped too and the marker stays owed.
func TestWatchOverflowMarkerPrecedesLaterEvents(t *testing.T) {
	testCases := []struct {
		caseName     string
		overflowOwed bool
		acceptBySend []bool
		wantReceived []EventType
		wantOwed     bool
		wantDropped  bool
	}{
		{"nothing owed, room", false, []bool{true}, []EventType{EventPut}, false, false},
		{"nothing owed, full", false, []bool{false}, nil, true, true},
		{"marker owed, room for both", true, []bool{true, true}, []EventType{EventOverflow, EventPut}, false, false},
		{"marker owed, room for the marker only", true, []bool{true, false}, []EventType{EventOverflow}, true, true},
		{"marker owed, full, then a slot frees", true, []bool{false, true}, nil, true, true},
	}
	for _, testCase := range testCases {
		sender := &scriptedWatchSender{acceptBySend: testCase.acceptBySend}
		stillOwed, eventDropped := deliverWatchEvent(sender, Event{Type: EventPut, Fact: Fact{Key: "desired/service/checkout/image"}}, testCase.overflowOwed)
		if !slices.Equal(sender.received, testCase.wantReceived) || stillOwed != testCase.wantOwed || eventDropped != testCase.wantDropped {
			t.Errorf("%s: received %v, marker owed %v, event dropped %v; want %v, %v, %v", testCase.caseName,
				sender.received, stillOwed, eventDropped, testCase.wantReceived, testCase.wantOwed, testCase.wantDropped)
		}
	}
}

// TestMemoryWatchSendsOverflowBeforeNextEvent drives the memory store end to
// end: a watcher whose buffer filled gets EventOverflow first once it reads
// again, then the next event.
func TestMemoryWatchSendsOverflowBeforeNextEvent(t *testing.T) {
	memoryStore := NewMemoryStore()
	defer memoryStore.Close()
	ctx := t.Context()
	eventChannel, watchError := memoryStore.Watch(ctx, "k/", WatchOption{Prefix: true})
	if watchError != nil {
		t.Fatal(watchError)
	}
	bufferSize := cap(eventChannel)
	for writeIndex := range bufferSize + 1 { // the last write is dropped
		_, _ = memoryStore.Put(ctx, "k/"+strconv.Itoa(writeIndex), []byte("v"))
	}
	for range bufferSize {
		<-eventChannel
	}
	_, _ = memoryStore.Put(ctx, "k/after", []byte("v"))
	if markerEvent := <-eventChannel; markerEvent.Type != EventOverflow {
		t.Fatalf("first event after the drop has type %d, want EventOverflow", markerEvent.Type)
	}
	if nextEvent := <-eventChannel; nextEvent.Fact.Key != "k/after" {
		t.Errorf("event after the marker is %q, want k/after", nextEvent.Fact.Key)
	}
}

// TestSendOwedOverflowMarkerOncePerGap: the marker-only send (M305 D1) is
// refused while the channel is full and goes in once a slot frees. After it,
// the gap is closed: a later event goes in without a second marker, so the
// channel holds exactly one marker for the gap, after the held events.
func TestSendOwedOverflowMarkerOncePerGap(t *testing.T) {
	const channelCapacity = 4
	watchChannel := make(bufferedWatchChannel, channelCapacity)
	overflowOwed := false
	for writeIndex := range channelCapacity + 1 { // the last event is dropped
		overflowOwed, _ = deliverWatchEvent(watchChannel, Event{Type: EventPut, Fact: Fact{Key: "k/" + strconv.Itoa(writeIndex)}}, overflowOwed)
	}
	if !overflowOwed {
		t.Fatal("no marker owed after the channel overflowed")
	}
	if sendOwedOverflowMarker(watchChannel) {
		t.Fatal("marker sent while the channel is full")
	}
	firstHeld, secondHeld := <-watchChannel, <-watchChannel
	if !sendOwedOverflowMarker(watchChannel) {
		t.Fatal("marker refused after two slots freed")
	}
	overflowOwed = false
	overflowOwed, laterDropped := deliverWatchEvent(watchChannel, Event{Type: EventPut, Fact: Fact{Key: "k/later"}}, overflowOwed)
	if overflowOwed || laterDropped {
		t.Fatalf("later event: marker owed %v, dropped %v; want neither", overflowOwed, laterDropped)
	}
	close(watchChannel)
	receivedKeys := []string{firstHeld.Fact.Key, secondHeld.Fact.Key}
	for receivedEvent := range watchChannel {
		if receivedEvent.Type == EventOverflow {
			receivedKeys = append(receivedKeys, "marker")
			continue
		}
		receivedKeys = append(receivedKeys, receivedEvent.Fact.Key)
	}
	wantKeys := []string{"k/0", "k/1", "k/2", "k/3", "marker", "k/later"}
	if !slices.Equal(receivedKeys, wantKeys) {
		t.Errorf("received %q, want %q", receivedKeys, wantKeys)
	}
}
