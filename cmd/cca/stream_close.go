// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// stream_close.go recognizes the close frame the API server sends before it
// ends a stream whose credentials or access changed (M216) or that may have
// missed events (M296, M310), so cca watch, cca events --follow and cca audit
// --follow say why and exit non-zero; so does a stream that ends without one.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

const (
	// sseCloseFrameEvent is the event line of the server's close frame.
	sseCloseFrameEvent = "event: closed"
	// sseMaxLineBytes is the longest SSE line the CLI reads (a fact value
	// such as a config file can be large).
	sseMaxLineBytes = 4 << 20
	// sseInitialLineBufferBytes is the scanner's starting buffer; it grows up
	// to sseMaxLineBytes.
	sseInitialLineBufferBytes = 64 << 10
	// bytesPerMebibyte converts sseMaxLineBytes to MiB for its error message.
	bytesPerMebibyte = 1 << 20
	// remoteStreamEndWithoutCloseFrame reports a stream that ended remotely
	// with no close frame: a lost connection or a stopped server (M310 D4).
	remoteStreamEndWithoutCloseFrame = "stream ended unexpectedly without a close frame; reconnect"
)

// streamCloseTracker follows SSE lines and remembers the close frame's reason.
type streamCloseTracker struct {
	closeFramePending bool   // closeFramePending is set after the close event line.
	closeReason       string // closeReason is the reason the server sent, "" if none.
}

// newSSELineScanner reads SSE lines up to sseMaxLineBytes long.
func newSSELineScanner(streamBody io.Reader) *bufio.Scanner {
	lineScanner := bufio.NewScanner(streamBody)
	lineScanner.Buffer(make([]byte, 0, sseInitialLineBufferBytes), sseMaxLineBytes)
	return lineScanner
}

// observe reports whether line belongs to the close frame; such lines are not
// events and must not be printed.
func (tracker *streamCloseTracker) observe(line string) bool {
	if line == sseCloseFrameEvent {
		tracker.closeFramePending = true
		return true
	}
	if !tracker.closeFramePending || !strings.HasPrefix(line, "data: ") {
		return false
	}
	tracker.closeFramePending = false
	var closeFrame struct {
		Reason string `json:"reason"` // Reason is the generic close reason.
	}
	if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &closeFrame) != nil || closeFrame.Reason == "" {
		closeFrame.Reason = "closed by the server"
	}
	tracker.closeReason = closeFrame.Reason
	return true
}

// exitOnStreamEnd runs after the read loop and always exits 1, since a follow
// stream has no normal end: with the server's close reason, the scanner's own
// line limit (a local error), or else a remote end without a close frame
// (M310 D4). The events read before it are already printed.
func (tracker *streamCloseTracker) exitOnStreamEnd(scanError error) {
	switch {
	case tracker.closeReason != "":
		fmt.Fprintf(os.Stderr, "stream ended by the server: %s\n", tracker.closeReason)
	case errors.Is(scanError, bufio.ErrTooLong):
		fmt.Fprintf(os.Stderr, "stream line longer than %d MiB\n", sseMaxLineBytes/bytesPerMebibyte)
	default:
		fmt.Fprintln(os.Stderr, remoteStreamEndWithoutCloseFrame)
	}
	os.Exit(1)
}
