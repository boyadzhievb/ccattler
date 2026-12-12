// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/tenant"
)

// factStreamKind names an API event stream in the log line of its end.
type factStreamKind string

const (
	factStreamClusterWatch factStreamKind = "cluster watch" // factStreamClusterWatch is /api/watch at cluster scope
	factStreamTeamWatch    factStreamKind = "team watch"    // factStreamTeamWatch is /api/watch for a team (M296)
	factStreamEvents       factStreamKind = "event stream"  // factStreamEvents is /api/events/stream
	factStreamAuditFollow  factStreamKind = "audit follow"  // factStreamAuditFollow is /api/audit?follow=true
)

// errStreamMissedEvents ends a stream whose watch delivered EventOverflow or
// EventCompacted: events may have been lost before the next one (M310 D3).
var errStreamMissedEvents = errors.New("the watch reported missed events")

// errStreamWatchChannelClosed ends a stream whose watch closed while the
// request was still open: later events would be lost (M296 D5, M310 D3).
var errStreamWatchChannelClosed = errors.New("the store watch closed")

// factEventStream is what one API event stream adds to the shared SSE loop:
// its kind for the log and its writer for an event that is not a marker.
type factEventStream struct {
	// kind names the stream in the log line of its end.
	kind factStreamKind
	// writeEvent writes event as SSE when the stream shows it; an error ends
	// the stream with the close frame for that error.
	writeEvent func(requestContext context.Context, event store.Event) error
}

// isMissedEventsSignal reports whether event says the watch lost events: the
// store's overflow or compaction, or the multiplexer's EventOverflow for a
// lagging subscriber (M310 D1).
func isMissedEventsSignal(event store.Event) bool {
	return event.Type == store.EventOverflow || event.Type == store.EventCompacted
}

// streamWatchEventsAsSSE is the one SSE loop of every API event stream (M310
// D3): a marker or the channel closing while the request is open ends the
// stream with the close frame; every other event goes to the stream's writer,
// whose error ends it too. The end of the request ends it silently.
func streamWatchEventsAsSSE(requestContext context.Context, eventChannel <-chan store.Event, responseWriter http.ResponseWriter, flusher http.Flusher,
	eventStream factEventStream) {
	for {
		select {
		case <-requestContext.Done():
			logging.Default().Info("api event stream ended", "stream", string(eventStream.kind), "reason", "request ended")
			return
		case event, open := <-eventChannel:
			endCause := errStreamWatchChannelClosed
			if open && isMissedEventsSignal(event) {
				endCause = errStreamMissedEvents
			} else if open {
				endCause = eventStream.writeEvent(requestContext, event)
			}
			if endCause == nil {
				continue
			}
			if requestContext.Err() != nil {
				logging.Default().Info("api event stream ended", "stream", string(eventStream.kind), "reason", "request ended")
				return
			}
			endEventStream(responseWriter, flusher, eventStream.kind, endCause)
			return
		}
	}
}

// endEventStream logs why a stream ends and sends the close frame, so the
// client sees a forced end, never a normal end of stream: "visibility
// changed" for a changed instance attribution (M296 D9), otherwise "events
// may have been missed" (M296 D5, M310 D3).
func endEventStream(responseWriter http.ResponseWriter, flusher http.Flusher, streamKind factStreamKind, endCause error) {
	closeReason := streamClosedEventsMayBeMissed
	if errors.Is(endCause, tenant.ErrTeamStreamVisibilityChanged) {
		closeReason = streamClosedVisibilityChanged
	}
	logging.Default().Info("api event stream ended", "stream", string(streamKind), "reason", string(closeReason), "detail", endCause.Error())
	writeSSECloseFrame(responseWriter, flusher, closeReason)
}

// newWatchEventStream returns the /api/watch stream: a nil streamFilter is
// the cluster scope, which writes every readable fact event; a team stream
// also needs its filter's yes, and ends on the filter's error (M296 D5).
func newWatchEventStream(responseWriter http.ResponseWriter, flusher http.Flusher, streamFilter *tenant.TeamStreamFilter) factEventStream {
	if streamFilter == nil {
		return factEventStream{kind: factStreamClusterWatch, writeEvent: func(_ context.Context, event store.Event) error {
			if isReadableFactKey(event.Fact.Key) {
				writeWatchEventAsSSE(responseWriter, flusher, event)
			}
			return nil
		}}
	}
	return factEventStream{kind: factStreamTeamWatch, writeEvent: func(requestContext context.Context, event store.Event) error {
		visible, admitError := streamFilter.AdmitEvent(requestContext, event)
		if admitError != nil {
			return admitError
		}
		if visible && isReadableFactKey(event.Fact.Key) {
			writeWatchEventAsSSE(responseWriter, flusher, event)
		}
		return nil
	}}
}

// writeWatchEventAsSSE writes one fact event as an SSE data line.
func writeWatchEventAsSSE(responseWriter http.ResponseWriter, flusher http.Flusher, event store.Event) {
	eventType := "put"
	if event.Type == store.EventDelete {
		eventType = "delete"
	}
	writeSSEDataLine(responseWriter, flusher, struct {
		Type     string `json:"type"`
		Key      string `json:"key"`
		Value    string `json:"value"`
		Revision int64  `json:"revision"`
	}{
		Type:     eventType,
		Key:      event.Fact.Key,
		Value:    string(event.Fact.Value),
		Revision: event.Fact.Revision,
	})
}

// writeSSEDataLine writes payload as one JSON SSE data line and flushes it.
func writeSSEDataLine(responseWriter http.ResponseWriter, flusher http.Flusher, payload any) {
	payloadBytes, _ := json.Marshal(payload)
	_, _ = fmt.Fprintf(responseWriter, "data: %s\n\n", payloadBytes)
	flusher.Flush()
}
