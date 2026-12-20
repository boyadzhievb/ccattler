// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package main_test

import (
	"bufio"
	"context"
	"errors"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	// storageDemoBinaryDiscoveryDeadline mirrors the shipped discovery deadline (command_demo_storage.go): 60 s.
	storageDemoBinaryDiscoveryDeadline = 60 * time.Second

	// storageDemoBinaryKillDelay mirrors the shipped pause before the kill: 5 s.
	storageDemoBinaryKillDelay = 5 * time.Second

	// storageDemoBinaryFailoverDeadline mirrors the shipped failover deadline: 90 s.
	storageDemoBinaryFailoverDeadline = 90 * time.Second

	// storageDemoBinaryMargin is added to the sum of the deadlines for process start and slow hosts.
	storageDemoBinaryMargin = 30 * time.Second

	// storageDemoBinaryCompletionLine is what the demo prints when the failover is shown.
	storageDemoBinaryCompletionLine = "Failover complete"

	// storageDemoBinaryExitLimit bounds the wait for the process to exit after SIGINT.
	storageDemoBinaryExitLimit = 15 * time.Second
)

// TestStorageDemoCommandShowsVolumeFailover: spec demo-commands, "The shipped
// command, with its real timings". It runs the built binary, waits for the
// completion line within the shipped deadlines, interrupts it, and expects exit 0.
func TestStorageDemoCommandShowsVolumeFailover(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the shipped demo timings, about 90 s")
	}
	totalLimit := storageDemoBinaryDiscoveryDeadline + storageDemoBinaryKillDelay +
		storageDemoBinaryFailoverDeadline + storageDemoBinaryMargin
	runContext, cancelRun := context.WithTimeout(context.Background(), totalLimit+storageDemoBinaryExitLimit)
	defer cancelRun()

	demoCommand := exec.CommandContext(runContext, ccaBinaryPath, "demo-storage") //nolint:gosec // test helper runs the binary under test
	demoStdout, pipeError := demoCommand.StdoutPipe()
	if pipeError != nil {
		t.Fatal(pipeError)
	}
	demoCommand.Stderr = demoCommand.Stdout
	if startError := demoCommand.Start(); startError != nil {
		t.Fatal(startError)
	}

	completionSeen := make(chan struct{})
	outputEnded := make(chan struct{})
	var outputLines []string // outputLines is every line the demo printed, read only after outputEnded closes.
	go func() {
		defer close(outputEnded)
		lineScanner := bufio.NewScanner(demoStdout)
		signalled := false
		for lineScanner.Scan() {
			outputLines = append(outputLines, lineScanner.Text())
			if !signalled && strings.Contains(lineScanner.Text(), storageDemoBinaryCompletionLine) {
				signalled = true
				close(completionSeen)
			}
		}
	}()

	completionTimer := time.NewTimer(totalLimit)
	defer completionTimer.Stop()
	select {
	case <-completionSeen:
	case <-outputEnded:
		waitError := demoCommand.Wait()
		t.Fatalf("the demo ended without a %q line (wait: %v):\n%s", storageDemoBinaryCompletionLine, waitError, strings.Join(outputLines, "\n"))
	case <-completionTimer.C:
		_ = demoCommand.Process.Kill()
		<-outputEnded
		_ = demoCommand.Wait()
		t.Fatalf("no %q line within %v:\n%s", storageDemoBinaryCompletionLine, totalLimit, strings.Join(outputLines, "\n"))
	}

	if signalError := demoCommand.Process.Signal(syscall.SIGINT); signalError != nil {
		t.Fatal(signalError)
	}
	<-outputEnded
	if waitError := demoCommand.Wait(); waitError != nil {
		var exitError *exec.ExitError
		if errors.As(waitError, &exitError) {
			t.Fatalf("exit status %d after SIGINT, want 0", exitError.ExitCode())
		}
		t.Fatalf("wait: %v", waitError)
	}
}
