// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package main_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// startClosingStreamAPI serves every stream route with one event and then,
// when sendCloseFrame is set, the server's close frame.
func startClosingStreamAPI(t *testing.T, sendCloseFrame bool) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(responseWriter http.ResponseWriter, _ *http.Request) {
		responseWriter.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(responseWriter, `data: {"key":"desired/service/web","value":"x","timestamp":"2026-11-15T10:00:00Z","kind":"put","target":"web","action":"get","principal":"user:alice"}`+"\n\n")
		if sendCloseFrame {
			_, _ = io.WriteString(responseWriter, "event: closed\ndata: {\"reason\":\"access changed\"}\n\n")
		}
	}))
	t.Cleanup(server.Close)
	return server
}

// streamEndedWithoutCloseFrameMessage is what the CLI prints when a stream
// ends remotely without the server's close frame (M310 D4).
const streamEndedWithoutCloseFrameMessage = "stream ended unexpectedly without a close frame; reconnect"

// TestStreamCommandsReportEndWithoutCloseFrame: spec api-watch-streams, "The
// stream ends without a close frame" (M310 D4). A stream that sends one event
// and then ends with no close frame: cca watch, events --follow and audit
// --follow print the event, then the message on stderr, and exit 1.
func TestStreamCommandsReportEndWithoutCloseFrame(t *testing.T) {
	streamCommands := []struct {
		name        string   // name is the sub-case name from the spec
		commandArgs []string // commandArgs are the cca arguments
	}{
		{"watch", []string{"watch", "desired"}},
		{"events --follow", []string{"events", "--follow"}},
		{"audit --follow", []string{"audit", "--follow"}},
	}
	for _, streamCommand := range streamCommands {
		t.Run(streamCommand.name, func(t *testing.T) {
			plainEndAPI := startClosingStreamAPI(t, false)
			environment := []string{"CCA_API=" + plainEndAPI.URL, "CCA_TOKEN=test-token", "HOME=" + t.TempDir()}
			stdoutContent, stderrContent, exitCode := runCCAWithEnv(t, environment, streamCommand.commandArgs...)
			if !strings.Contains(stdoutContent, "web") {
				t.Errorf("the event before the end was not printed:\n%s", stdoutContent)
			}
			if !strings.Contains(stderrContent, streamEndedWithoutCloseFrameMessage) {
				t.Errorf("stderr %q, want %q", stderrContent, streamEndedWithoutCloseFrameMessage)
			}
			if exitCode != 1 {
				t.Errorf("exit %d, want 1", exitCode)
			}
		})
	}
}

// TestStreamCommandsReportServerClose (M216): when the server ends a stream
// with its close frame, cca watch, events --follow and audit --follow print
// the event, then the reason on stderr, and exit 1; a stream that just ends
// also exits 1, with the M310 D4 message (approved by the user 2026-12-11,
// reversing M216's exit 0).
func TestStreamCommandsReportServerClose(t *testing.T) {
	streamCommands := [][]string{
		{"watch", "desired"},
		{"events", "--follow"},
		{"audit", "--follow"},
	}
	for _, commandArgs := range streamCommands {
		t.Run(strings.Join(commandArgs, " "), func(t *testing.T) {
			closingAPI := startClosingStreamAPI(t, true)
			environment := []string{"CCA_API=" + closingAPI.URL, "CCA_TOKEN=test-token", "HOME=" + t.TempDir()}
			stdoutContent, stderrContent, exitCode := runCCAWithEnv(t, environment, commandArgs...)
			if exitCode != 1 || !strings.Contains(stderrContent, "stream ended by the server: access changed") {
				t.Errorf("exit %d stderr %q, want 1 and the close reason", exitCode, stderrContent)
			}
			if strings.Contains(stdoutContent, "event: closed") {
				t.Errorf("the close frame was printed as an event:\n%s", stdoutContent)
			}
			if !strings.Contains(stdoutContent, "web") {
				t.Errorf("the event before the close frame was not printed:\n%s", stdoutContent)
			}

			plainEndAPI := startClosingStreamAPI(t, false)
			plainEnvironment := []string{"CCA_API=" + plainEndAPI.URL, "CCA_TOKEN=test-token", "HOME=" + t.TempDir()}
			if _, plainStderr, plainExit := runCCAWithEnv(t, plainEnvironment, commandArgs...); plainExit != 1 ||
				!strings.Contains(plainStderr, streamEndedWithoutCloseFrameMessage) {
				t.Errorf("stream without a close frame: exit %d stderr %q, want 1 and %q", plainExit, plainStderr, streamEndedWithoutCloseFrameMessage)
			}
		})
	}
}
