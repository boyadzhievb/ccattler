// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package store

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

// deliverWatchEvent sends event after an owed EventOverflow marker. While the
// marker is owed and cannot be sent, event is dropped too and the marker stays
// owed, so no event reaches the consumer before it learns of the loss (M230).
// Returns whether the marker is still owed and whether event was dropped.
func deliverWatchEvent(sender watchEventSender, event Event, overflowOwed bool) (stillOwed bool, eventDropped bool) {
	if overflowOwed && !sender.trySend(Event{Type: EventOverflow}) {
		return true, true
	}
	if !sender.trySend(event) {
		return true, true
	}
	return false, false
}
