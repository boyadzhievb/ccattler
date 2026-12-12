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

// logStreamCutMessage is what cca logs prints when the server cuts a log
// stream after the 200 (M311 D3).
const logStreamCutMessage = "log stream ended unexpectedly; reconnect"

// logStreamTestLine is the one log line the test server sends before it ends
// or cuts the stream.
const logStreamTestLine = "web-a1 log line 1"

// startLogStreamAPI serves instance web-a1's placement on worker-1 and its
// followed logs: one line, then a clean end, or with cutMidBody an aborted
// response (the connection is closed without the chunked terminator).
func startLogStreamAPI(t *testing.T, cutMidBody bool) *httptest.Server {
	t.Helper()
	apiMux := http.NewServeMux()
	apiMux.HandleFunc("/api/state", func(responseWriter http.ResponseWriter, _ *http.Request) {
		responseWriter.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(responseWriter, `[{"key":"placement/instance/web-a1","value":"worker-1"}]`)
	})
	apiMux.HandleFunc("/api/node/debug/worker-1/logs", func(responseWriter http.ResponseWriter, _ *http.Request) {
		responseWriter.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(responseWriter, logStreamTestLine+"\n")
		_ = http.NewResponseController(responseWriter).Flush()
		if cutMidBody {
			panic(http.ErrAbortHandler)
		}
	})
	server := httptest.NewServer(apiMux)
	t.Cleanup(server.Close)
	return server
}

// TestLogsReportsAStreamCutByTheServer: spec service-ownership, "The CLI
// reports a cut stream" (M311 D3). cca logs -f prints the line, then the
// message, and exits 1 on a cut stream; a clean end exits 0 without it.
func TestLogsReportsAStreamCutByTheServer(t *testing.T) {
	logsArgs := []string{"logs", "--instance", "web-a1", "-f"}
	t.Run("cut stream", func(t *testing.T) {
		cuttingAPI := startLogStreamAPI(t, true)
		environment := []string{"CCA_API=" + cuttingAPI.URL, "CCA_TOKEN=test-token", "HOME=" + t.TempDir()}
		stdoutContent, stderrContent, exitCode := runCCAWithEnv(t, environment, logsArgs...)
		if !strings.Contains(stdoutContent, logStreamTestLine) {
			t.Errorf("the line before the cut was not printed:\n%s", stdoutContent)
		}
		if !strings.Contains(stderrContent, logStreamCutMessage) {
			t.Errorf("stderr %q, want %q", stderrContent, logStreamCutMessage)
		}
		if exitCode != 1 {
			t.Errorf("exit %d, want 1", exitCode)
		}
	})
	t.Run("clean end", func(t *testing.T) {
		endingAPI := startLogStreamAPI(t, false)
		environment := []string{"CCA_API=" + endingAPI.URL, "CCA_TOKEN=test-token", "HOME=" + t.TempDir()}
		stdoutContent, stderrContent, exitCode := runCCAWithEnv(t, environment, logsArgs...)
		if exitCode != 0 || strings.Contains(stderrContent, logStreamCutMessage) {
			t.Errorf("clean end: exit %d stderr %q, want 0 without %q", exitCode, stderrContent, logStreamCutMessage)
		}
		if !strings.Contains(stdoutContent, logStreamTestLine) {
			t.Errorf("the line was not printed:\n%s", stdoutContent)
		}
	})
}
