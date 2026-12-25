// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package main_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestOldNerdctlIsRefusedWhenTheRuntimeIsSelected: both commands that use the nerdctl runtime exit at once with
// the found and the needed version, and run nothing else of nerdctl (M358).
func TestOldNerdctlIsRefusedWhenTheRuntimeIsSelected(t *testing.T) {
	configurationPath := filepath.Join(t.TempDir(), "web.cca")
	if writeError := os.WriteFile(configurationPath, []byte("service web {\n  image nginx:1.27\n  instances 1\n}\n"), 0o600); writeError != nil {
		t.Fatal(writeError)
	}
	for name, args := range map[string][]string{
		"agent":         {"agent", "--node-id", "node-1", "--runtime", "container", "--store", "memory"},
		"run-container": {"run-container", configurationPath},
	} {
		t.Run(name, func(t *testing.T) {
			directory := t.TempDir()
			calls := filepath.Join(directory, "calls")
			script := "#!/bin/sh\necho \"$*\" >> " + calls + "\necho 'nerdctl version 2.1.6'\n"
			if writeError := os.WriteFile(filepath.Join(directory, "nerdctl"), []byte(script), 0o700); writeError != nil { //nolint:gosec // an executable fake
				t.Fatal(writeError)
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			command := exec.CommandContext(ctx, ccaBinaryPath, args...) //nolint:gosec // test runs the binary under test
			command.Env = append(os.Environ(), "PATH="+directory+string(os.PathListSeparator)+os.Getenv("PATH"))
			output, runError := command.CombinedOutput()
			var exitError *exec.ExitError
			if !errors.As(runError, &exitError) || exitError.ExitCode() != 1 {
				t.Fatalf("want exit 1, got %v: %s", runError, output)
			}
			for _, text := range []string{"2.1.6", "2.4.0 or newer", "--runtime containerd",
				"stop the agent and remove or resolve"} {
				if !strings.Contains(string(output), text) {
					t.Errorf("the message does not name %q: %s", text, output)
				}
			}
			if asked, _ := os.ReadFile(calls); strings.TrimSpace(string(asked)) != "--version" { //nolint:gosec // the fake's log
				t.Errorf("more than the version was asked: %q", asked)
			}
		})
	}
}
