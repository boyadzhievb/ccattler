// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// container_paused_test.go: nerdctl's runtime keeps a paused container at a start (M374 R1).
package runtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestStartKeepsAPausedContainer: a start neither stops nor removes it, and waits.
func TestStartKeepsAPausedContainer(t *testing.T) {
	for _, state := range []string{"paused", "pausing"} {
		t.Run(state, func(t *testing.T) {
			directory := t.TempDir()
			commands := filepath.Join(directory, "commands")
			script := "#!/bin/sh\necho \"$*\" >> " + commands + "\n" +
				"for last; do :; done\n[ \"$1\" = inspect ] && echo \"$last|false|10.0.0.2|0|" + state + "\"\nexit 0\n"
			scriptPath := filepath.Join(directory, "nerdctl")
			if writeError := os.WriteFile(scriptPath, []byte(script), 0o700); writeError != nil { //nolint:gosec // a test script
				t.Fatal(writeError)
			}
			containerRuntime := NewContainerRuntime()
			containerRuntime.containerCommand = scriptPath
			containerRuntime.OwnerLockDirectory = filepath.Join(directory, "locks")
			if claimError := containerRuntime.ClaimOwner(strings.Repeat("a", 32)); claimError != nil {
				t.Fatal(claimError)
			}
			defer func() { _ = containerRuntime.Close() }()
			containerRuntime.containerIDs["web-a"] = strings.Repeat("e", 64)
			startError := containerRuntime.Start(context.Background(), Spec{ID: "web-a", ServiceName: "web", Image: "web:1"})
			var waiting *StartError
			if !errors.As(startError, &waiting) || waiting.PreviousContainer != StartMustWait {
				t.Errorf("start: %v; want one that waits", startError)
			}
			ran, readError := os.ReadFile(commands) // #nosec G304 — the test's own file
			if readError != nil {
				t.Fatal(readError)
			}
			for _, line := range strings.Split(string(ran), "\n") {
				if verb, _, _ := strings.Cut(line, " "); verb == "stop" || verb == "rm" || verb == "run" {
					t.Errorf("ran %q", line)
				}
			}
		})
	}
}
