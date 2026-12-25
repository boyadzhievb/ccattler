// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package runtime

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"runtime/pprof"
	"strings"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/types"
)

// fakeNerdctlScript stands in for nerdctl, and for `lima` (which is called as
// `lima nerdctl ...`): the last argument is the mode of the test command.
// Every call's arguments are appended to $FAKE_NERDCTL_DIR/calls.log. Output is capped at 256 MiB per writer so a runtime that fails to
// stop it ends the test instead of filling the machine. The process IDs of
// the command and of its background child go to $FAKE_NERDCTL_DIR.
const fakeNerdctlScript = `#!/bin/sh
case "$*" in *"ps -a "*) # the question whether the tracked container exists
  printf '%s\t""\t""\n' "$(printf 'e%.0s' $(seq 64))"; exit 0 ;;
esac
for argument in "$@"; do mode="$argument"; done
echo "$@" >> "$FAKE_NERDCTL_DIR/calls.log"
case "$mode" in
endless)
  echo $$ > "$FAKE_NERDCTL_DIR/parent.pid"
  sh -c 'echo $$ > "$FAKE_NERDCTL_DIR/child.pid"; yes | head -c 268435456' &
  yes | head -c 268435456
  ;;
big-exit-0)
  head -c 5242880 /dev/zero
  exit 0
  ;;
big-exit-1)
  head -c 5242880 /dev/zero
  printf 'TAILMARK'
  exit 1
  ;;
endless-until-timeout)
  yes
  ;;
esac
`

// Bounds of the nerdctl runtime tests.
const (
	// nerdctlTestReturnDeadline is how long a stopped capture may take to return (spec: 10 seconds).
	nerdctlTestReturnDeadline = 10 * time.Second
	// nerdctlTestSettleDeadline is how long processes and goroutines get to disappear after the call returned.
	nerdctlTestSettleDeadline = 5 * time.Second
	// nerdctlTestPollInterval is the polling step while waiting for a condition.
	nerdctlTestPollInterval = 20 * time.Millisecond
	// nerdctlTestProbeTimeout is the probe timeout of the endless-output case.
	nerdctlTestProbeTimeout = time.Second
	// nerdctlTestTailBytes is the probe tail size, as the agent's maxProbeOutputLogBytes.
	nerdctlTestTailBytes = 512
)

// newFakeNerdctlRuntime returns a container runtime whose nerdctl is the fake
// script, tracking instance "exec-1", and the directory for the PID files.
func newFakeNerdctlRuntime(t *testing.T) (*ContainerRuntime, string) {
	t.Helper()
	return newFakeContainerCommandRuntime(t, "nerdctl")
}

// newFakeContainerCommandRuntime returns a container runtime whose container
// command is the fake script under commandName, tracking instance "exec-1",
// and the directory for the PID files. "nerdctl" is called by its path;
// "lima" is found on the PATH, as buildExecCommand calls it by name.
func newFakeContainerCommandRuntime(t *testing.T, commandName string) (*ContainerRuntime, string) {
	t.Helper()
	fakeDirectory := t.TempDir()
	scriptPath := filepath.Join(fakeDirectory, commandName)
	if writeError := os.WriteFile(scriptPath, []byte(fakeNerdctlScript), 0o700); writeError != nil { //nolint:gosec // test script must be executable
		t.Fatal(writeError)
	}
	t.Setenv("FAKE_NERDCTL_DIR", fakeDirectory)
	containerRuntime := NewContainerRuntime()
	containerRuntime.containerCommand = scriptPath
	if commandName == "lima" {
		t.Setenv("PATH", fakeDirectory+string(os.PathListSeparator)+os.Getenv("PATH"))
		containerRuntime.containerCommand = commandName
	}
	containerRuntime.containerIDs["exec-1"] = strings.Repeat("e", 64)
	return containerRuntime, fakeDirectory
}

// waitUntil polls condition every nerdctlTestPollInterval until it holds or deadline passes.
func waitUntil(deadline time.Duration, condition func() bool) bool {
	deadlineTimer := time.NewTimer(deadline)
	defer deadlineTimer.Stop()
	pollTicker := time.NewTicker(nerdctlTestPollInterval)
	defer pollTicker.Stop()
	for !condition() {
		select {
		case <-deadlineTimer.C:
			return condition()
		case <-pollTicker.C:
		}
	}
	return true
}

// processIsGone reports whether the process in pidFile no longer runs: it has
// no /proc entry, or only a zombie awaiting its parent's wait.
func processIsGone(pidFile string) bool {
	pidText, readError := os.ReadFile(pidFile) //nolint:gosec // test reads a PID file it created
	if readError != nil {
		return false // the script has not written it yet
	}
	statPath := "/proc/" + strings.TrimSpace(string(pidText)) + "/stat"
	statContent, statError := os.ReadFile(statPath) //nolint:gosec // test reads /proc of a PID it started
	if statError != nil {
		return true
	}
	closeParenthesis := bytes.LastIndexByte(statContent, ')')
	return closeParenthesis >= 0 && strings.HasPrefix(strings.TrimSpace(string(statContent[closeParenthesis+1:])), "Z")
}

// execCopyGoroutineCount counts goroutines inside os/exec's output copying.
func execCopyGoroutineCount() int {
	var goroutineDump bytes.Buffer
	_ = pprof.Lookup("goroutine").WriteTo(&goroutineDump, 1)
	return strings.Count(goroutineDump.String(), "os/exec.(*Cmd).Start.func")
}

// execMarkerArgumentPattern is the exec's marker as it appears on the nerdctl
// command line: `-e CCA_EXEC_ID=<128 random bits as 32 hex digits>`.
var execMarkerArgumentPattern = regexp.MustCompile(`(^| )-e CCA_EXEC_ID=[0-9a-f]{32}( |$)`)

// TestContainerRuntimeDebugExecStopsAtOutputLimit: spec exec-output-capture,
// "The nerdctl command line and a host without process inspection". The
// command and its background child write without end; the capture returns
// within 10 seconds with 4 MiB marked truncated, both processes are gone and
// reaped, and no capture goroutine is left. The exec command line carries the
// exec's marker variable; through `lima` the cleanup is reported unsupported.
func TestContainerRuntimeDebugExecStopsAtOutputLimit(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("reads process state from /proc")
	}
	for _, commandName := range []string{"nerdctl", "lima"} {
		t.Run(commandName, func(t *testing.T) {
			containerRuntime, fakeDirectory := newFakeContainerCommandRuntime(t, commandName)
			captureContext, cancelCapture := context.WithTimeout(context.Background(), nerdctlTestReturnDeadline)
			defer cancelCapture()

			startTime := time.Now()
			captured, captureError := containerRuntime.ExecCapture(captureContext, "exec-1", ExecSpec{Args: []string{"endless"}},
				StopAtLimitPolicy(MaxDebugExecOutputBytes))
			if captureError != nil {
				t.Fatalf("a stop at the limit is not an error, got %v after %v", captureError, time.Since(startTime))
			}
			if len(captured.Output) != MaxDebugExecOutputBytes || !captured.Truncated {
				t.Errorf("kept %d bytes truncated=%v, want 4 MiB truncated", len(captured.Output), captured.Truncated)
			}
			if commandName == "lima" && captured.Cleanup != types.ExecCleanupUnsupported {
				t.Errorf("cleanup %q through lima, want %q: the host's process namespace is not inspectable", captured.Cleanup, types.ExecCleanupUnsupported)
			}
			for _, pidName := range []string{"parent.pid", "child.pid"} {
				pidFile := filepath.Join(fakeDirectory, pidName)
				if !waitUntil(nerdctlTestSettleDeadline, func() bool { return processIsGone(pidFile) }) {
					pidText, _ := os.ReadFile(pidFile) //nolint:gosec // test reads a PID file it created
					t.Errorf("%s: process %s is still running", pidName, strings.TrimSpace(string(pidText)))
				}
			}
			if !waitUntil(nerdctlTestSettleDeadline, func() bool { return execCopyGoroutineCount() == 0 }) {
				t.Errorf("%d capture goroutines are left", execCopyGoroutineCount())
			}
			execCall := fakeExecCallLine(t, fakeDirectory)
			if !execMarkerArgumentPattern.MatchString(execCall) {
				t.Errorf("exec command line %q carries no `-e CCA_EXEC_ID=<32 hex digits>` marker", execCall)
			}
		})
	}
}

// fakeExecCallLine returns the logged arguments of the fake command's exec call.
func fakeExecCallLine(t *testing.T, fakeDirectory string) string {
	t.Helper()
	callsLog, readError := os.ReadFile(filepath.Join(fakeDirectory, "calls.log")) //nolint:gosec // test reads a log it created
	if readError != nil {
		t.Fatalf("the fake command logged no call: %v", readError)
	}
	for _, callLine := range strings.Split(string(callsLog), "\n") {
		if strings.Contains(callLine, " exec ") || strings.HasPrefix(callLine, "exec ") {
			return callLine
		}
	}
	t.Fatalf("the fake command was never called with exec: %q", callsLog)
	return ""
}

// TestContainerRuntimeProbeCaptureFollowsExitStatus: spec exec-output-capture,
// "A probe with large output follows its exit status, on each runtime". The
// keep-tail policy never stops the command for its output: exit 0 passes,
// exit 1 fails with the last 512 bytes, and endless output ends at the timeout.
func TestContainerRuntimeProbeCaptureFollowsExitStatus(t *testing.T) {
	probePolicy := KeepTailPolicy(nerdctlTestTailBytes)
	t.Run("exit 0 passes", func(t *testing.T) {
		containerRuntime, _ := newFakeNerdctlRuntime(t)
		captured, captureError := containerRuntime.ExecCapture(context.Background(), "exec-1", ExecSpec{Args: []string{"big-exit-0"}}, probePolicy)
		if captureError != nil || len(captured.Output) != nerdctlTestTailBytes {
			t.Errorf("error %v with %d bytes, want success keeping %d", captureError, len(captured.Output), nerdctlTestTailBytes)
		}
	})
	t.Run("exit 1 keeps tail", func(t *testing.T) {
		containerRuntime, _ := newFakeNerdctlRuntime(t)
		captured, captureError := containerRuntime.ExecCapture(context.Background(), "exec-1", ExecSpec{Args: []string{"big-exit-1"}}, probePolicy)
		if captureError == nil || len(captured.Output) != nerdctlTestTailBytes || !strings.HasSuffix(string(captured.Output), "TAILMARK") {
			t.Errorf("error %v with tail %q, want a failure keeping the last %d bytes", captureError, captured.Output, nerdctlTestTailBytes)
		}
	})
	t.Run("endless output ends at timeout", func(t *testing.T) {
		containerRuntime, _ := newFakeNerdctlRuntime(t)
		timeoutContext, cancelTimeout := context.WithTimeout(context.Background(), nerdctlTestProbeTimeout)
		defer cancelTimeout()
		startTime := time.Now()
		captured, captureError := containerRuntime.ExecCapture(timeoutContext, "exec-1", ExecSpec{Args: []string{"endless-until-timeout"}}, probePolicy)
		if captureError == nil || len(captured.Output) > nerdctlTestTailBytes || time.Since(startTime) > nerdctlTestReturnDeadline {
			t.Errorf("error %v with %d bytes after %v, want a failure at the timeout within the tail", captureError, len(captured.Output), time.Since(startTime))
		}
	})
}
