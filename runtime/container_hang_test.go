// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

//go:build !windows

package runtime

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestNerdctlStopAndRemoveAreBounded: a nerdctl stop and rm that never return are given up after the grace
// period and the margin, and the container that is still listed makes it a failure with a spent grace period.
func TestNerdctlStopAndRemoveAreBounded(t *testing.T) {
	script := filepath.Join(t.TempDir(), "nerdctl")
	body := "#!/bin/sh\n[ \"$1\" = ps ] && { echo cca-aaa; exit 0; }\nsleep 30\n"
	if writeError := os.WriteFile(script, []byte(body), 0o700); writeError != nil { //nolint:gosec // an executable fake of nerdctl
		t.Fatal(writeError)
	}
	containerRuntime := &ContainerRuntime{containerCommand: script, removalMargin: 100 * time.Millisecond,
		containerNames: map[string]string{"aaa": "cca-aaa"}, trackedContainers: map[string]bool{"aaa": true}}
	ctx := patientContext(t)
	started := time.Now()
	stopError := containerRuntime.StopWithGracePeriod(ctx, "aaa", 100*time.Millisecond)
	assertGaveUp(t, ctx, started, hangTestPatience)
	if stopError == nil || !GracePeriodSpent(stopError) || !containerRuntime.trackedContainers["aaa"] {
		t.Fatalf("stop: %v, tracked %v", stopError, containerRuntime.trackedContainers["aaa"])
	}
}
