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

// overlongStreamLineBytes is one byte more than the CLI's 4 MiB SSE line limit.
const overlongStreamLineBytes = 4<<20 + 1

// overlongLineMessage is what the CLI prints for an SSE line over its limit.
const overlongLineMessage = "stream line longer than 4 MiB"

// TestStreamCommandsReportOverlongLineAsLocalError (M310 D4): a data line over
// the scanner's limit ends cca watch, events --follow and audit --follow with
// the local error and exit 1, never as a remote end without a close frame.
func TestStreamCommandsReportOverlongLineAsLocalError(t *testing.T) {
	overlongLineAPI := httptest.NewServer(http.HandlerFunc(func(responseWriter http.ResponseWriter, _ *http.Request) {
		responseWriter.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(responseWriter, "data: "+strings.Repeat("x", overlongStreamLineBytes)+"\n\n")
	}))
	t.Cleanup(overlongLineAPI.Close)
	for _, commandArgs := range [][]string{{"watch", "desired"}, {"events", "--follow"}, {"audit", "--follow"}} {
		t.Run(strings.Join(commandArgs, " "), func(t *testing.T) {
			environment := []string{"CCA_API=" + overlongLineAPI.URL, "CCA_TOKEN=test-token", "HOME=" + t.TempDir()}
			_, stderrContent, exitCode := runCCAWithEnv(t, environment, commandArgs...)
			if exitCode != 1 || !strings.Contains(stderrContent, overlongLineMessage) {
				t.Errorf("exit %d stderr %q, want 1 and %q", exitCode, stderrContent, overlongLineMessage)
			}
			if strings.Contains(stderrContent, streamEndedWithoutCloseFrameMessage) {
				t.Errorf("the local line limit was reported as a remote end: %q", stderrContent)
			}
		})
	}
}
