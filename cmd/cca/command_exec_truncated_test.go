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

// execTruncatedNote is the stderr note of an exec whose output passed the 4 MiB limit and whose cleanup completed.
const execTruncatedNote = "exec output truncated at 4 MiB: the command was stopped"

// execTruncatedPrefix starts the note of every cleanup state.
const execTruncatedPrefix = "exec output truncated at 4 MiB"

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
// and the cleanup reach the client". cca exec prints the kept output, then on
// stderr one note per cleanup state, and exits 1 for a truncated answer; the
// incomplete and unsupported notes name their state, the complete one does
// not; an answer that was not truncated exits 0 without a note.
func TestExecReportsTruncatedOutput(t *testing.T) {
	execArgs := []string{"exec", "web-a1", "--", "yes"}
	truncatedCases := []struct {
		name         string
		cleanup      string
		wantContains []string // wantContains must all be in the stderr note
		wantAbsent   []string // wantAbsent must not be in it
	}{
		{"complete", "complete", []string{execTruncatedNote}, []string{"incomplete", "unsupported"}},
		{"incomplete", "incomplete", []string{execTruncatedPrefix, "cleanup incomplete"}, []string{"cleanup unsupported"}},
		{"unsupported", "unsupported", []string{execTruncatedPrefix, "cleanup unsupported"}, []string{"cleanup incomplete"}},
	}
	for _, testCase := range truncatedCases {
		t.Run(testCase.name, func(t *testing.T) {
			api := startExecAPI(t, `{"node_id":"worker-1","instance_id":"web-a1","exit_code":1,"output":"y\ny\n","truncated":true,`+
				`"cleanup":"`+testCase.cleanup+`"}`)
			environment := []string{"CCA_API=" + api.URL, "CCA_TOKEN=test-token", "HOME=" + t.TempDir()}
			stdoutContent, stderrContent, exitCode := runCCAWithEnv(t, environment, execArgs...)
			if stdoutContent != "y\ny\n" {
				t.Errorf("stdout %q, want the kept output", stdoutContent)
			}
			for _, wanted := range testCase.wantContains {
				if !strings.Contains(stderrContent, wanted) {
					t.Errorf("stderr %q, want it to contain %q", stderrContent, wanted)
				}
			}
			for _, unwanted := range testCase.wantAbsent {
				if strings.Contains(stderrContent, unwanted) {
					t.Errorf("stderr %q must not contain %q", stderrContent, unwanted)
				}
			}
			if exitCode != 1 {
				t.Errorf("exit %d, want 1", exitCode)
			}
		})
	}
	t.Run("not truncated", func(t *testing.T) {
		api := startExecAPI(t, `{"node_id":"worker-1","instance_id":"web-a1","exit_code":0,"output":"web-a1\n"}`)
		environment := []string{"CCA_API=" + api.URL, "CCA_TOKEN=test-token", "HOME=" + t.TempDir()}
		stdoutContent, stderrContent, exitCode := runCCAWithEnv(t, environment, execArgs...)
		if stdoutContent != "web-a1\n" || exitCode != 0 || strings.Contains(stderrContent, execTruncatedPrefix) {
			t.Errorf("exit %d stdout %q stderr %q, want 0, the output, no note", exitCode, stdoutContent, stderrContent)
		}
	})
}
