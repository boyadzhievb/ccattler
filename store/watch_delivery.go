// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package store

// defaultWatchChannelCapacity, 256, is every store's watch channel capacity
// (M305 D2). At least twice TransactionOperationLimit, so one transaction at
// the limit reaches a caught-up watcher whole. It does not keep concurrent
// writes or a slow consumer from overflowing a watch; EventOverflow reports that.
const defaultWatchChannelCapacity = 2 * TransactionOperationLimit

// watchEventSender sends one event to a watch consumer without blocking.
type watchEventSender interface {
	// trySend delivers event and reports false when the consumer's buffer is full.
	trySend(event Event) bool
}

// bufferedWatchChannel is a watch's buffered event channel as a watchEventSender.
type bufferedWatchChannel chan Event

// trySend delivers event when the channel has room, without blocking.
func (watchChannel bufferedWatchChannel) trySend(event Event) bool {
	select {
	case watchChannel <- event:
		return true
	default:
		return false
	}
}

// sendOwedOverflowMarker sends only the owed EventOverflow marker, without
// blocking, and reports whether it went in. Used by deliverWatchEvent and by
// the memory store's retry loop, so an owed marker arrives without a later
// write (M305 D1); the caller clears its owed state when this returns true.
func sendOwedOverflowMarker(sender watchEventSender) bool {
	return sender.trySend(Event{Type: EventOverflow})
}

// deliverWatchEvent sends event after an owed EventOverflow marker. While the
// marker is owed and cannot be sent, event is dropped too and the marker stays
// owed (M230); it also arrives without a later event (sendOwedOverflowMarker).
// Returns whether the marker is still owed and whether event was dropped.
func deliverWatchEvent(sender watchEventSender, event Event, overflowOwed bool) (stillOwed bool, eventDropped bool) {
	if overflowOwed && !sendOwedOverflowMarker(sender) {
		return true, true
	}
	if !sender.trySend(event) {
		return true, true
	}
	return false, false
}
