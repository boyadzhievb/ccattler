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

// execTruncatedNote is the stderr note of an exec whose output passed the 4 MiB limit.
const execTruncatedNote = "exec output truncated at 4 MiB: the command was stopped"

// startExecAPI serves instance web-a1's placement on worker-1 and answers its
// exec with answerBody, as the API proxy relays the agent's answer.
func startExecAPI(t *testing.T, answerBody string) *httptest.Server {
	t.Helper()
	apiMux := http.NewServeMux()
	apiMux.HandleFunc("/api/state", func(responseWriter http.ResponseWriter, _ *http.Request) {
		responseWriter.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(responseWriter, `[{"key":"placement/instance/web-a1","value":"worker-1"}]`)
	})
	apiMux.HandleFunc("/api/node/debug/worker-1/exec", func(responseWriter http.ResponseWriter, _ *http.Request) {
		responseWriter.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(responseWriter, answerBody)
	})
	server := httptest.NewServer(apiMux)
	t.Cleanup(server.Close)
	return server
}

// TestExecReportsTruncatedOutput: spec exec-output-capture, "The truncation
// reaches the client". cca exec prints the kept output, then the note on
// stderr, and exits 1 for a truncated answer; an answer that was not
// truncated exits 0 without the note.
func TestExecReportsTruncatedOutput(t *testing.T) {
	execArgs := []string{"exec", "web-a1", "--", "yes"}
	t.Run("truncated", func(t *testing.T) {
		api := startExecAPI(t, `{"node_id":"worker-1","instance_id":"web-a1","exit_code":1,"output":"y\ny\n","truncated":true}`)
		environment := []string{"CCA_API=" + api.URL, "CCA_TOKEN=test-token", "HOME=" + t.TempDir()}
		stdoutContent, stderrContent, exitCode := runCCAWithEnv(t, environment, execArgs...)
		if stdoutContent != "y\ny\n" {
			t.Errorf("stdout %q, want the kept output", stdoutContent)
		}
		if !strings.Contains(stderrContent, execTruncatedNote) {
			t.Errorf("stderr %q, want %q", stderrContent, execTruncatedNote)
		}
		if exitCode != 1 {
			t.Errorf("exit %d, want 1", exitCode)
		}
	})
	t.Run("not truncated", func(t *testing.T) {
		api := startExecAPI(t, `{"node_id":"worker-1","instance_id":"web-a1","exit_code":0,"output":"web-a1\n"}`)
		environment := []string{"CCA_API=" + api.URL, "CCA_TOKEN=test-token", "HOME=" + t.TempDir()}
		stdoutContent, stderrContent, exitCode := runCCAWithEnv(t, environment, execArgs...)
		if stdoutContent != "web-a1\n" || exitCode != 0 || strings.Contains(stderrContent, execTruncatedNote) {
			t.Errorf("exit %d stdout %q stderr %q, want 0, the output, no note", exitCode, stdoutContent, stderrContent)
		}
	})
}
