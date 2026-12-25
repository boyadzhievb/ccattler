// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package runtime

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime/pprof"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/types"
)

// Bounds and names of the exec termination contract suite (M311 exec-output-capture, D6).
const (
	// execTerminationReturnDeadline is how long a debug exec at its limit may take to return (spec: 10 seconds).
	execTerminationReturnDeadline = 10 * time.Second
	// execTerminationSettleDeadline is how long processes and goroutines get to disappear after a call returned.
	execTerminationSettleDeadline = 5 * time.Second
	// execTerminationHelperTimeout bounds every helper exec (process listing, touch, kill).
	execTerminationHelperTimeout = 30 * time.Second
	// execTerminationHelperTailBytes is the tail a helper exec keeps; helpers never write more.
	execTerminationHelperTailBytes = 1 << 20
	// execTerminationLongRunningExecTimeout bounds the concurrent exec B that runs until the test ends it.
	execTerminationLongRunningExecTimeout = 60 * time.Second
	// execTerminationHolderMarker is the last argument of the exec the host-side holder test looks for.
	execTerminationHolderMarker = "ccaholder"
	// execTerminationBystanderArgument names the yes that runs in the container outside any exec.
	execTerminationBystanderArgument = "bystander"
	// execTerminationEscapedArgument names the yes that leaves the session and the pipes.
	execTerminationEscapedArgument = "escaped"
	// execTerminationScanMarker is in the command line of the process listing exec, so a listing skips itself.
	execTerminationScanMarker = "ccaprocscan"
)

// containerProcessListScript prints "<pid> <state> <command line>" for every process in the container's
// own /proc. Processes without a command line (zombies) are skipped.
const containerProcessListScript = `for entry in /proc/[0-9]*; do pid=${entry#/proc/}; ` +
	`cmd=$(tr '\0' ' ' < $entry/cmdline 2>/dev/null); [ -n "$cmd" ] || continue; ` +
	`state=$(sed -n 's/^State:[[:space:]]*\(.\).*/\1/p' $entry/status 2>/dev/null); echo "$pid $state $cmd"; done`

// imageToolCheckScript fails, naming the tool, when the test image lacks a tool the suite needs.
const imageToolCheckScript = `for tool in setsid env yes sleep tr sed touch kill cat test rm; do ` +
	`command -v $tool >/dev/null || { echo "test image lacks $tool"; exit 1; }; done; sleep 0.1`

// captureGoroutineMarkers identify a goroutine that belongs to an exec capture: the os/exec output copy of a
// nerdctl client, containerd's stream copy, or the runtime's own capture functions.
var captureGoroutineMarkers = []string{
	"os/exec.(*Cmd).Start.func", "containerd/v2/pkg/cio", "containerd/fifo",
	".ExecCapture(", ".execInContainer(", ".awaitExecExit(", "execOutputCapture",
}

// execTerminationSubject is one real runtime the termination suite runs against.
type execTerminationSubject struct {
	name                    string       // name labels the runtime in messages and instance IDs
	containerRuntime        Runtime      // containerRuntime starts and stops the test containers
	execCapturer            ExecCapturer // execCapturer is the same runtime's debug exec
	reportsRuntimeProcessID bool         // reportsRuntimeProcessID is true when the runtime reports the exec's first process ID (containerd)
}

// containerProcess is one process read from the container's /proc.
type containerProcess struct {
	ProcessID   int      // ProcessID is the PID inside the container
	State       string   // State is the one-letter state from /proc/<pid>/status (R, S, T, ...)
	CommandLine string   // CommandLine is the arguments joined by spaces
	Arguments   []string // Arguments is the command line split on spaces
}

// runExecTerminationSuite runs every ExecTermination sub-case against subject. Each sub-case starts and
// removes its own container and fails when a capture goroutine outlives it.
func runExecTerminationSuite(t *testing.T, subject execTerminationSubject) {
	t.Run("ExecTermination", func(t *testing.T) {
		cases := []struct {
			name string
			body func(*testing.T, execTerminationSubject)
		}{
			{"SameSessionWriters", testExecTerminationSameSessionWriters},
			{"NewSessionPipeHolders", testExecTerminationNewSessionPipeHolders},
			{"ConcurrentExecIsolation", testExecTerminationConcurrentExecIsolation},
			{"NewSessionRedirectEscapes", testExecTerminationNewSessionRedirectEscapes},
			{"UnattributableProcessesUntouched", testExecTerminationUnattributableProcessesUntouched},
			{"IncompleteCleanupReported", testExecTerminationIncompleteCleanupReported},
		}
		for _, testCase := range cases {
			t.Run(testCase.name, func(t *testing.T) {
				goroutinesBefore := captureGoroutineCount()
				defer requireNoLeftoverCaptureGoroutines(t, goroutinesBefore)
				testCase.body(t, subject)
			})
		}
	})
}

// captureGoroutineCount counts goroutines that are inside an exec capture.
func captureGoroutineCount() int {
	var goroutineDump bytes.Buffer
	_ = pprof.Lookup("goroutine").WriteTo(&goroutineDump, 2)
	count := 0
	for _, stack := range strings.Split(goroutineDump.String(), "\n\n") {
		for _, marker := range captureGoroutineMarkers {
			if strings.Contains(stack, marker) {
				count++
				break
			}
		}
	}
	return count
}

// requireNoLeftoverCaptureGoroutines fails when, after the settle deadline, more capture goroutines run
// than before the sub-case.
func requireNoLeftoverCaptureGoroutines(t *testing.T, goroutinesBefore int) {
	t.Helper()
	if !waitUntil(execTerminationSettleDeadline, func() bool { return captureGoroutineCount() <= goroutinesBefore }) {
		t.Errorf("%d capture goroutines are left (%d before the sub-case)", captureGoroutineCount(), goroutinesBefore)
	}
}

// skipIfNoNerdctl skips the test unless a nerdctl binary is on the PATH.
func skipIfNoNerdctl(t *testing.T) {
	t.Helper()
	if _, lookupError := exec.LookPath("nerdctl"); lookupError != nil {
		t.Skipf("nerdctl not available: %v", lookupError)
	}
}

// skipIfNotRoot skips the test unless it runs as root.
func skipIfNotRoot(t *testing.T) {
	t.Helper()
	currentUser, userError := user.Current()
	if userError == nil && currentUser.Uid != "0" {
		t.Skip("exec termination tests require root")
	}
}

// TestContainerRuntimeConformanceWithNerdctl runs the exec termination suite against the real nerdctl
// runtime over containerd. It skips without root, containerd or nerdctl.
func TestContainerRuntimeConformanceWithNerdctl(t *testing.T) {
	skipIfNotRoot(t)
	skipIfNoContainerd(t)
	skipIfNoNerdctl(t)
	containerRuntime := NewContainerRuntime()
	if claimError := containerRuntime.ClaimOwner(strings.Repeat("a", 32)); claimError != nil {
		t.Fatal(claimError)
	}
	t.Cleanup(func() { _ = containerRuntime.Close() })
	pullContext, cancelPull := context.WithTimeout(context.Background(), execTerminationHelperTimeout*4)
	defer cancelPull()
	if pullError := containerRuntime.PullImage(pullContext, containerdTestImage, ""); pullError != nil {
		t.Fatalf("failed to pull test image %s: %v", containerdTestImage, pullError)
	}
	runExecTerminationSuite(t, execTerminationSubject{
		name: "nerdctl", containerRuntime: containerRuntime, execCapturer: containerRuntime, reportsRuntimeProcessID: false,
	})
}

// startTerminationContainer removes any container left by an earlier run, starts a container whose main
// command is command, waits until its /proc can be listed, and removes it when the sub-case ends. It also
// fails when the test image lacks a tool the suite needs.
func startTerminationContainer(t *testing.T, subject execTerminationSubject, label string, command []string) string {
	t.Helper()
	instanceID := fmt.Sprintf("etx-%s-%s", subject.name, label)
	testContext := context.Background()
	_ = subject.containerRuntime.Stop(testContext, instanceID)
	spec := containerdTestSpec(instanceID)
	spec.Command = command
	if startError := subject.containerRuntime.Start(testContext, spec); startError != nil {
		t.Fatalf("%s: start %s: %v", subject.name, instanceID, startError)
	}
	t.Cleanup(func() { _ = subject.containerRuntime.Stop(context.Background(), instanceID) })
	if !waitUntil(execTerminationSettleDeadline, func() bool { return len(tryListContainerProcesses(subject, instanceID)) > 0 }) {
		t.Fatalf("%s: container %s never showed a process in its /proc", subject.name, instanceID)
	}
	toolOutput, toolError := runHelperExec(subject, instanceID, "sh", "-c", imageToolCheckScript)
	if toolError != nil {
		t.Fatalf("%s: the test image %s cannot run this suite: %s %v", subject.name, containerdTestImage, toolOutput, toolError)
	}
	return instanceID
}

// runHelperExec runs a short command in the container under the keep-tail policy, which never stops it.
func runHelperExec(subject execTerminationSubject, instanceID string, args ...string) (string, error) {
	helperContext, cancelHelper := context.WithTimeout(context.Background(), execTerminationHelperTimeout)
	defer cancelHelper()
	captured, captureError := subject.execCapturer.ExecCapture(helperContext, instanceID, ExecSpec{Args: args},
		KeepTailPolicy(execTerminationHelperTailBytes))
	return string(captured.Output), captureError
}

// tryListContainerProcesses reads the container's /proc through an exec; it returns nil when the exec fails.
func tryListContainerProcesses(subject execTerminationSubject, instanceID string) []containerProcess {
	listing, listError := runHelperExec(subject, instanceID, "sh", "-c", containerProcessListScript, execTerminationScanMarker)
	if listError != nil {
		return nil
	}
	var processes []containerProcess
	for _, listingLine := range strings.Split(listing, "\n") {
		fields := strings.Fields(listingLine)
		if len(fields) < 3 || strings.Contains(listingLine, execTerminationScanMarker) {
			continue
		}
		processID, parseError := strconv.Atoi(fields[0])
		if parseError != nil {
			continue
		}
		processes = append(processes, containerProcess{
			ProcessID: processID, State: fields[1], CommandLine: strings.Join(fields[2:], " "), Arguments: fields[2:],
		})
	}
	return processes
}

// listContainerProcesses is tryListContainerProcesses that fails the test when the listing fails.
func listContainerProcesses(t *testing.T, subject execTerminationSubject, instanceID string) []containerProcess {
	t.Helper()
	processes := tryListContainerProcesses(subject, instanceID)
	if len(processes) == 0 {
		t.Fatalf("%s: the container's /proc could not be listed", subject.name)
	}
	return processes
}

// selectProcesses returns the processes for which matches is true.
func selectProcesses(processes []containerProcess, matches func(containerProcess) bool) []containerProcess {
	var selected []containerProcess
	for _, process := range processes {
		if matches(process) {
			selected = append(selected, process)
		}
	}
	return selected
}

// isYesWithArguments matches a `yes` process with exactly the given arguments.
func isYesWithArguments(arguments ...string) func(containerProcess) bool {
	return func(process containerProcess) bool {
		return len(process.Arguments) == len(arguments)+1 && process.Arguments[0] == "yes" &&
			strings.Join(process.Arguments[1:], " ") == strings.Join(arguments, " ")
	}
}

// isExecOfCommand matches the processes a shell command string started: yes, sleep 600, or a shell whose
// command line holds the command text.
func isExecOfCommand(commandText string) func(containerProcess) bool {
	return func(process containerProcess) bool {
		return process.Arguments[0] == "yes" || strings.HasPrefix(process.CommandLine, "sleep 600") ||
			strings.Contains(process.CommandLine, commandText)
	}
}

// waitForNoProcess waits until no container process matches, and fails with the survivors otherwise.
func waitForNoProcess(t *testing.T, subject execTerminationSubject, instanceID string, description string, matches func(containerProcess) bool) {
	t.Helper()
	var survivors []containerProcess
	if !waitUntil(execTerminationSettleDeadline, func() bool {
		survivors = selectProcesses(tryListContainerProcesses(subject, instanceID), matches)
		return len(survivors) == 0
	}) {
		t.Errorf("%s: %s remains in the container: %+v", subject.name, description, survivors)
	}
}

// requireNoProcessNow takes one listing, right after a call that reported cleanup complete, and fails when a
// process of the exec is in it: complete means the processes are gone when the call returns, with no settle wait.
func requireNoProcessNow(t *testing.T, subject execTerminationSubject, instanceID string, description string, matches func(containerProcess) bool) {
	t.Helper()
	if survivors := selectProcesses(listContainerProcesses(t, subject, instanceID), matches); len(survivors) != 0 {
		t.Errorf("%s: cleanup was reported complete but %s remains in the container: %+v", subject.name, description, survivors)
	}
}

// runDebugExecAtLimit runs args as a debug exec under the stop-at-limit policy and returns what it kept and
// how long it took and the instant it returned. A call that fails or passes the return deadline fails the test.
func runDebugExecAtLimit(t *testing.T, subject execTerminationSubject, instanceID string,
	args ...string) (ExecCaptureResult, time.Duration, time.Time) {
	t.Helper()
	limitContext, cancelLimit := context.WithTimeout(context.Background(), execTerminationReturnDeadline)
	defer cancelLimit()
	startTime := time.Now()
	captured, captureError := subject.execCapturer.ExecCapture(limitContext, instanceID, ExecSpec{Args: args},
		StopAtLimitPolicy(MaxDebugExecOutputBytes))
	returnedAt := time.Now()
	elapsed := returnedAt.Sub(startTime)
	if captureError != nil {
		t.Fatalf("%s: %v: a stop at the limit is not an error, got %v after %v", subject.name, args, captureError, elapsed)
	}
	return captured, elapsed, returnedAt
}

// requireTruncatedWithCleanup checks 4 MiB kept, marked truncated, returned in time, with cleanup wantCleanup.
func requireTruncatedWithCleanup(t *testing.T, subject execTerminationSubject, description string, captured ExecCaptureResult,
	elapsed time.Duration, wantCleanup types.ExecCleanupState) {
	t.Helper()
	if len(captured.Output) != MaxDebugExecOutputBytes || !captured.Truncated {
		t.Errorf("%s: %s kept %d bytes truncated=%v, want 4 MiB truncated", subject.name, description, len(captured.Output), captured.Truncated)
	}
	if captured.Cleanup != wantCleanup {
		t.Errorf("%s: %s reported cleanup %q, want %q", subject.name, description, captured.Cleanup, wantCleanup)
	}
	if elapsed >= execTerminationReturnDeadline {
		t.Errorf("%s: %s took %v, want under %v", subject.name, description, elapsed, execTerminationReturnDeadline)
	}
}

// removeProcesses kills the matching container processes, as the test cleaning up a documented survivor, and
// waits until they are gone.
func removeProcesses(t *testing.T, subject execTerminationSubject, instanceID string, description string, matches func(containerProcess) bool) {
	t.Helper()
	killArguments := []string{"kill", "-9"}
	for _, process := range selectProcesses(tryListContainerProcesses(subject, instanceID), matches) {
		killArguments = append(killArguments, strconv.Itoa(process.ProcessID))
	}
	if len(killArguments) > 2 {
		_, _ = runHelperExec(subject, instanceID, killArguments...)
	}
	waitForNoProcess(t, subject, instanceID, description+" after the test removed it", matches)
}

// requireSurvivorUntouched checks that a documented survivor runs and was not stopped by a signal: a process
// the agent signalled with SIGSTOP would show state T.
func requireSurvivorUntouched(t *testing.T, subject execTerminationSubject, instanceID string, description string, matches func(containerProcess) bool) {
	t.Helper()
	survivors := selectProcesses(listContainerProcesses(t, subject, instanceID), matches)
	if len(survivors) == 0 {
		t.Errorf("%s: %s is gone, want it running (the documented limitation); the agent must not signal it", subject.name, description)
		return
	}
	for _, survivor := range survivors {
		if survivor.State == "T" || survivor.State == "t" || survivor.State == "Z" {
			t.Errorf("%s: %s is in state %s, want it running: the agent must not signal it", subject.name, description, survivor.State)
		}
	}
}

// testExecTerminationSameSessionWriters: spec "The command and its same-session writers stop, on each
// runtime". It holds the checks of the containerd test DebugExecStopsAtOutputLimit (`sh -c 'yes & yes'`).
func testExecTerminationSameSessionWriters(t *testing.T, subject execTerminationSubject) {
	instanceID := startTerminationContainer(t, subject, "samesession", []string{"sleep", "3600"})
	for _, shellCommand := range []string{"yes & yes", "sleep 600 & yes", "yes & exec yes"} {
		captured, elapsed, _ := runDebugExecAtLimit(t, subject, instanceID, "sh", "-c", shellCommand)
		requireTruncatedWithCleanup(t, subject, shellCommand, captured, elapsed, types.ExecCleanupComplete)
		requireNoProcessNow(t, subject, instanceID, "a process of `"+shellCommand+"`", isExecOfCommand(shellCommand))
	}
}

// testExecTerminationNewSessionPipeHolders: spec "Pipe holders in a new session stop, also after the first
// process exits".
func testExecTerminationNewSessionPipeHolders(t *testing.T, subject execTerminationSubject) {
	instanceID := startTerminationContainer(t, subject, "newsession", []string{"sleep", "3600"})
	for _, shellCommand := range []string{"setsid yes & exec yes", "setsid yes & exit 0"} {
		captured, elapsed, _ := runDebugExecAtLimit(t, subject, instanceID, "sh", "-c", shellCommand)
		requireTruncatedWithCleanup(t, subject, shellCommand, captured, elapsed, types.ExecCleanupComplete)
		requireNoProcessNow(t, subject, instanceID, "a yes of `"+shellCommand+"`", isExecOfCommand(shellCommand))
	}
}

// concurrentExecBScript is exec B: it writes a line every 100 ms until /tmp/b-stop exists, and says whether
// the line was written before or after exec A finished.
const concurrentExecBScript = `touch /tmp/b-started; while [ ! -e /tmp/b-stop ]; do ` +
	`if [ -e /tmp/b-after-a ]; then echo b-after; touch /tmp/b-printed-after; else echo b-before; fi; sleep 0.1; done; echo b-done`

// concurrentMainScript is the container's main process: it writes to the container log and counts its rounds.
const concurrentMainScript = `i=0; while :; do i=$((i+1)); echo mainlog; echo $i > /tmp/main-count; sleep 1; done`

// testExecTerminationConcurrentExecIsolation: spec "Another exec and the container are not touched".
func testExecTerminationConcurrentExecIsolation(t *testing.T, subject execTerminationSubject) {
	instanceID := startTerminationContainer(t, subject, "isolation", []string{"sh", "-c", concurrentMainScript})
	type execAnswer struct {
		captured ExecCaptureResult
		err      error
	}
	answers := make(chan execAnswer, 1)
	go func() {
		longContext, cancelLong := context.WithTimeout(context.Background(), execTerminationLongRunningExecTimeout)
		defer cancelLong()
		captured, captureError := subject.execCapturer.ExecCapture(longContext, instanceID,
			ExecSpec{Args: []string{"sh", "-c", concurrentExecBScript}}, StopAtLimitPolicy(MaxDebugExecOutputBytes))
		answers <- execAnswer{captured, captureError}
	}()
	isExecB := func(process containerProcess) bool { return strings.Contains(process.CommandLine, "b-printed-after") }
	if !waitUntil(execTerminationSettleDeadline, func() bool {
		return len(selectProcesses(tryListContainerProcesses(subject, instanceID), isExecB)) > 0
	}) {
		t.Fatal("exec B did not start")
	}

	captured, elapsed, _ := runDebugExecAtLimit(t, subject, instanceID,
		"sh", "-c", "(setsid yes A &); yes >/proc/1/fd/1 & exec yes")
	if len(captured.Output) != MaxDebugExecOutputBytes || !captured.Truncated || elapsed >= execTerminationReturnDeadline {
		t.Errorf("exec A kept %d bytes truncated=%v in %v, want 4 MiB truncated in time", len(captured.Output), captured.Truncated, elapsed)
	}
	waitForNoProcess(t, subject, instanceID, "a process of exec A", func(process containerProcess) bool {
		return process.Arguments[0] == "yes"
	})
	processesAfterA := listContainerProcesses(t, subject, instanceID)
	if len(selectProcesses(processesAfterA, isExecB)) == 0 {
		t.Errorf("exec B's shell was stopped by exec A's termination")
	}
	if len(selectProcesses(processesAfterA, func(process containerProcess) bool {
		return process.ProcessID == 1 && strings.Contains(process.CommandLine, "mainlog")
	})) == 0 {
		t.Errorf("the container's main process is gone after exec A")
	}
	requireMainProcessStillWriting(t, subject, instanceID)

	_, touchError := runHelperExec(subject, instanceID, "touch", "/tmp/b-after-a")
	if touchError != nil {
		t.Fatalf("mark exec A as finished: %v", touchError)
	}
	if !waitUntil(execTerminationSettleDeadline, func() bool {
		_, testError := runHelperExec(subject, instanceID, "test", "-e", "/tmp/b-printed-after")
		return testError == nil
	}) {
		t.Errorf("exec B wrote no line after exec A finished")
	}
	if _, stopError := runHelperExec(subject, instanceID, "touch", "/tmp/b-stop"); stopError != nil {
		t.Fatalf("stop exec B: %v", stopError)
	}
	answer := <-answers
	if answer.err != nil || !strings.Contains(string(answer.captured.Output), "b-after") ||
		!strings.HasSuffix(string(answer.captured.Output), "b-done\n") {
		t.Errorf("exec B ended with error %v and output tail %q, want a capture that kept receiving lines until b-done",
			answer.err, tailOf(answer.captured.Output, 64))
	}
}

// requireMainProcessStillWriting checks that the container's main loop keeps counting after exec A.
func requireMainProcessStillWriting(t *testing.T, subject execTerminationSubject, instanceID string) {
	t.Helper()
	readCount := func() int {
		countText, readError := runHelperExec(subject, instanceID, "cat", "/tmp/main-count")
		if readError != nil {
			return -1
		}
		count, _ := strconv.Atoi(strings.TrimSpace(countText))
		return count
	}
	countAfterA := readCount()
	if !waitUntil(execTerminationSettleDeadline, func() bool { return readCount() > countAfterA }) {
		t.Errorf("the container's main process wrote no new log line after exec A (count stayed at %d)", countAfterA)
	}
}

// tailOf returns the last limit bytes of output as text.
func tailOf(output []byte, limit int) string {
	if len(output) > limit {
		output = output[len(output)-limit:]
	}
	return string(output)
}

// testExecTerminationNewSessionRedirectEscapes: spec "A process that leaves the session and the pipes is
// outside the guarantee". The survivor is recorded as the documented limitation, not as a termination.
func testExecTerminationNewSessionRedirectEscapes(t *testing.T, subject execTerminationSubject) {
	instanceID := startTerminationContainer(t, subject, "escape", []string{"sleep", "3600"})
	captured, elapsed, _ := runDebugExecAtLimit(t, subject, instanceID,
		"sh", "-c", `(setsid sh -c "exec yes `+execTerminationEscapedArgument+` >/dev/null 2>&1" &); exec yes`)
	requireTruncatedWithCleanup(t, subject, "the redirecting escape", captured, elapsed, types.ExecCleanupComplete)
	requireNoProcessNow(t, subject, instanceID, "the foreground yes", isYesWithArguments())
	escaped := isYesWithArguments(execTerminationEscapedArgument)
	requireSurvivorUntouched(t, subject, instanceID, "`yes "+execTerminationEscapedArgument+"` (documented limitation)", escaped)
	removeProcesses(t, subject, instanceID, "`yes "+execTerminationEscapedArgument+"`", escaped)
}

// bystanderMainScript starts a yes outside any exec, then becomes the container's long-running main process.
const bystanderMainScript = `yes ` + execTerminationBystanderArgument + ` >/dev/null & exec sleep 3600`

// Commands of the unattributable-writer cases. The wrapping shell records the writer's exit status in the
// container, so the test can tell SIGPIPE (141) from any signal the agent might send.
const (
	// execTerminationWriterStatusPath is the file where the wrapping shell records the unmarked writer's exit status.
	execTerminationWriterStatusPath = "/tmp/writer-status"
	// execTerminationGoneFirstProcessScript leaves a writer without marker after the first process is gone.
	execTerminationGoneFirstProcessScript = `setsid env -i sh -c "yes; echo \$? >` + execTerminationWriterStatusPath + `" & exit 0`
	// execTerminationClearedMarkerScript is a first process that clears its own marker and runs the writer.
	execTerminationClearedMarkerScript = `yes; echo $? >` + execTerminationWriterStatusPath
	// execTerminationSigpipeStatus is the shell status of a command ended by SIGPIPE (128 + 13).
	execTerminationSigpipeStatus = "141"
)

// execTerminationWriterStatusDeadline is how long the unmarked writer gets, after the debug exec returned, to
// end with a recorded status.
const execTerminationWriterStatusDeadline = 30 * time.Second

// execTerminationStatStartTicksIndex is the position of the start time (field 22) among the /proc/<pid>/stat
// fields that follow the command name's closing parenthesis (they begin with field 3).
const execTerminationStatStartTicksIndex = 22 - 3

// execTerminationWriterStatusPollInterval is the pause between two looks at the recorded writer status.
const execTerminationWriterStatusPollInterval = 200 * time.Millisecond

// readWriterStatus returns the trimmed status the wrapping shell recorded, or "" when none is recorded yet.
func readWriterStatus(subject execTerminationSubject, instanceID string) string {
	statusText, _ := runHelperExec(subject, instanceID, "sh", "-c", "cat "+execTerminationWriterStatusPath+" 2>/dev/null; exit 0")
	return strings.TrimSpace(statusText)
}

// resetWriterStatus removes the recorded status and fails when that does not work, so one case's status can
// never satisfy the next case.
func resetWriterStatus(t *testing.T, subject execTerminationSubject, instanceID string) {
	t.Helper()
	if _, removeError := runHelperExec(subject, instanceID, "rm", "-f", execTerminationWriterStatusPath); removeError != nil {
		t.Fatalf("%s: removing %s failed: %v", subject.name, execTerminationWriterStatusPath, removeError)
	}
	if leftover := readWriterStatus(subject, instanceID); leftover != "" {
		t.Fatalf("%s: %s still holds %q after its removal", subject.name, execTerminationWriterStatusPath, leftover)
	}
}

// requireUnmarkedWriterNotStopped fails when an unmarked yes is stopped (state T or t). It may be absent or a
// zombie: it may already have died of SIGPIPE.
func requireUnmarkedWriterNotStopped(t *testing.T, subject execTerminationSubject, instanceID string, writer func(containerProcess) bool) {
	t.Helper()
	for _, survivor := range selectProcesses(listContainerProcesses(t, subject, instanceID), writer) {
		if survivor.State == "T" || survivor.State == "t" {
			t.Errorf("%s: the unmarked yes is in state %s: the agent must not signal it", subject.name, survivor.State)
		}
	}
}

// readWriterWaitChannel reads the kernel wait channel of a container process; empty output is an error.
func readWriterWaitChannel(subject execTerminationSubject, instanceID string, processID int) (string, error) {
	waitChannel, execError := runHelperExec(subject, instanceID, "sh", "-c", "cat /proc/"+strconv.Itoa(processID)+"/wchan")
	if execError != nil || strings.TrimSpace(waitChannel) == "" {
		return "", fmt.Errorf("wchan of pid %d unreadable: %q %v", processID, waitChannel, execError)
	}
	return strings.TrimSpace(waitChannel), nil
}

// describeStuckWriter names the state and wait channel of the still running writers, for a failure message.
func describeStuckWriter(subject execTerminationSubject, instanceID string, writers []containerProcess) string {
	var description strings.Builder
	for _, writer := range writers {
		waitChannel, _ := readWriterWaitChannel(subject, instanceID, writer.ProcessID)
		fmt.Fprintf(&description, " [pid %d state %s wchan %q]", writer.ProcessID, writer.State, waitChannel)
	}
	return description.String()
}

// requireWriterBlockedOnPipe checks the still present writers are not stopped and wait to write to the
// pipe (state S, wchan containing pipe_write), then logs the documented limitation.
func requireWriterBlockedOnPipe(t *testing.T, subject execTerminationSubject, instanceID string, running []containerProcess) {
	t.Helper()
	for _, writer := range running {
		waitChannel, readError := readWriterWaitChannel(subject, instanceID, writer.ProcessID)
		if readError != nil || writer.State != "S" || !strings.Contains(waitChannel, "pipe_write") {
			t.Errorf("%s: the unmarked yes is neither ended by SIGPIPE nor blocked writing to the pipe:%s (%v)",
				subject.name, describeStuckWriter(subject, instanceID, running), readError)
			return
		}
	}
	t.Logf("%s: documented attribution limitation, not cleanup: the unmarked yes is still blocked writing to the pipe:%s",
		subject.name, describeStuckWriter(subject, instanceID, running))
}

// requireWriterOutcome waits until windowEnd for the status the wrapping shell records and requires 141
// (SIGPIPE); the writer is never stopped. At the window's end a writer still present is a failure, or, with
// blockedAllowed, passes when blocked writing to the pipe. It never signals the writer.
func requireWriterOutcome(t *testing.T, subject execTerminationSubject, instanceID string, writer func(containerProcess) bool,
	windowEnd time.Time, blockedAllowed bool) {
	t.Helper()
	var recordedStatus string
	if waitUntilWithInterval(time.Until(windowEnd), execTerminationWriterStatusPollInterval, func() bool {
		recordedStatus = readWriterStatus(subject, instanceID)
		if recordedStatus == "" && blockedAllowed {
			requireUnmarkedWriterNotStopped(t, subject, instanceID, writer)
		}
		return recordedStatus != ""
	}) {
		if recordedStatus != execTerminationSigpipeStatus {
			t.Errorf("%s: the unmarked yes ended with status %s, want %s (SIGPIPE); 128+N means killed by signal N, "+
				"e.g. 137 SIGKILL, 143 SIGTERM", subject.name, recordedStatus, execTerminationSigpipeStatus)
		}
		return
	}
	running := selectProcesses(tryListContainerProcesses(subject, instanceID), writer)
	switch {
	case len(running) == 0:
		t.Errorf("%s: the writer ended without a recorded status (its wrapping shell was signalled)", subject.name)
	case blockedAllowed:
		requireWriterBlockedOnPipe(t, subject, instanceID, running)
	default:
		t.Errorf("%s: the unmarked yes is still running after %v: stuck on a pipe that was never released:%s",
			subject.name, execTerminationWriterStatusDeadline, describeStuckWriter(subject, instanceID, running))
	}
}

// waitUntilWithInterval polls condition every interval until it holds or the remaining time has passed.
func waitUntilWithInterval(remaining time.Duration, interval time.Duration, condition func() bool) bool {
	deadlineTimer := time.NewTimer(remaining)
	defer deadlineTimer.Stop()
	pollTicker := time.NewTicker(interval)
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

// hostStartTicks returns field 22 of the host's /proc/<pid>/stat, read after the last ')' of the command name.
func hostStartTicks(processID int) (string, bool) {
	content, readError := os.ReadFile("/proc/" + strconv.Itoa(processID) + "/stat") //nolint:gosec // test reads the host /proc
	if readError != nil {
		return "", false
	}
	text := string(content)
	fields := strings.Fields(text[strings.LastIndex(text, ")")+1:])
	if len(fields) < execTerminationStatStartTicksIndex+1 {
		return "", false
	}
	return fields[execTerminationStatStartTicksIndex], true
}

// hostProcessesInPIDNamespace maps the host PID of every process whose PID namespace link is namespaceLink to its start ticks.
func hostProcessesInPIDNamespace(namespaceLink string) map[int]string {
	members := make(map[int]string)
	linkPaths, _ := filepath.Glob("/proc/[0-9]*/ns/pid")
	for _, linkPath := range linkPaths {
		target, linkError := os.Readlink(linkPath)
		if linkError != nil || target != namespaceLink {
			continue
		}
		processID, parseError := strconv.Atoi(strings.Split(linkPath, "/")[2])
		if startTicks, found := hostStartTicks(processID); parseError == nil && found {
			members[processID] = startTicks
		}
	}
	return members
}

// remainingNamespaceMembers returns the recorded host PIDs that still run with the same start ticks; a PID
// with other start ticks is a reused PID, not a leftover.
func remainingNamespaceMembers(namespaceLink string, recorded map[int]string) []int {
	var leftovers []int
	for processID, startTicks := range hostProcessesInPIDNamespace(namespaceLink) {
		if recorded[processID] == startTicks {
			leftovers = append(leftovers, processID)
		}
	}
	sort.Ints(leftovers)
	return leftovers
}

// requireContainerStoppedWithNothingLeft records the container's host processes by PID namespace, stops the
// container, and requires that none of them remains and that Status no longer finds the container.
func requireContainerStoppedWithNothingLeft(t *testing.T, subject execTerminationSubject, instanceID string) {
	t.Helper()
	namespaceText, namespaceError := runHelperExec(subject, instanceID, "readlink", "/proc/self/ns/pid")
	namespaceLink := strings.TrimSpace(namespaceText)
	if namespaceError != nil || namespaceLink == "" {
		t.Fatalf("%s: the container's PID namespace could not be read: %q %v", subject.name, namespaceText, namespaceError)
	}
	recorded := hostProcessesInPIDNamespace(namespaceLink)
	if len(recorded) == 0 {
		t.Fatalf("%s: no host process found in PID namespace %q: the check would pass vacuously", subject.name, namespaceLink)
	}
	recordedProcessIDs := make([]int, 0, len(recorded))
	for processID := range recorded {
		recordedProcessIDs = append(recordedProcessIDs, processID)
	}
	sort.Ints(recordedProcessIDs)
	t.Logf("%s: PID namespace %s holds host PIDs %v before the stop", subject.name, namespaceLink, recordedProcessIDs)
	if stopError := subject.containerRuntime.Stop(context.Background(), instanceID); stopError != nil {
		t.Errorf("%s: stop %s: %v", subject.name, instanceID, stopError)
	}
	var leftovers []int
	if !waitUntil(execTerminationSettleDeadline, func() bool {
		leftovers = remainingNamespaceMembers(namespaceLink, recorded)
		_, statusError := subject.containerRuntime.Status(context.Background(), instanceID)
		return len(leftovers) == 0 && errors.Is(statusError, ErrNotFound)
	}) {
		_, statusError := subject.containerRuntime.Status(context.Background(), instanceID)
		t.Errorf("%s: after stop, host processes %v of %s remain (recorded %v); Status error %v, want ErrNotFound",
			subject.name, leftovers, namespaceLink, recorded, statusError)
	}
}

// testExecTerminationUnattributableProcessesUntouched: spec "A process that can no longer be attributed is
// not guessed at". The survivor is the documented limitation, never a termination: it may end by SIGPIPE,
// never by an agent signal. removeProcesses is only a safety net after the checks.
func testExecTerminationUnattributableProcessesUntouched(t *testing.T, subject execTerminationSubject) {
	instanceID := startTerminationContainer(t, subject, "unattributable", []string{"sh", "-c", bystanderMainScript})
	bystander := isYesWithArguments(execTerminationBystanderArgument)
	unmarkedWriter := isYesWithArguments()
	goroutinesBefore := captureGoroutineCount()

	t.Run("first process gone, writer unmarked", func(t *testing.T) {
		resetWriterStatus(t, subject, instanceID)
		defer removeProcesses(t, subject, instanceID, "the unmarked yes", unmarkedWriter)
		captured, elapsed, returnedAt := runDebugExecAtLimit(t, subject, instanceID, "sh", "-c", execTerminationGoneFirstProcessScript)
		requireTruncatedWithCleanup(t, subject, "the unmarked writer", captured, elapsed, types.ExecCleanupIncomplete)
		requireUnmarkedWriterNotStopped(t, subject, instanceID, unmarkedWriter)
		requireSurvivorUntouched(t, subject, instanceID, "the yes outside any exec", bystander)
		requireNoLeftoverCaptureGoroutines(t, goroutinesBefore) // the writer may already have ended
		requireWriterOutcome(t, subject, instanceID, unmarkedWriter, returnedAt.Add(execTerminationWriterStatusDeadline), false)
	})
	t.Run("first process clears its own marker", func(t *testing.T) {
		resetWriterStatus(t, subject, instanceID)
		defer removeProcesses(t, subject, instanceID, "the unmarked yes", unmarkedWriter)
		captured, elapsed, returnedAt := runDebugExecAtLimit(t, subject, instanceID, "env", "-i", "sh", "-c", execTerminationClearedMarkerScript)
		if subject.reportsRuntimeProcessID {
			requireTruncatedWithCleanup(t, subject, "env -i yes by runtime PID", captured, elapsed, types.ExecCleanupComplete)
			requireNoProcessNow(t, subject, instanceID, "the command stopped through its runtime PID", unmarkedWriter)
		} else {
			requireTruncatedWithCleanup(t, subject, "env -i yes without a runtime PID", captured, elapsed, types.ExecCleanupIncomplete)
			requireUnmarkedWriterNotStopped(t, subject, instanceID, unmarkedWriter)
			requireNoLeftoverCaptureGoroutines(t, goroutinesBefore) // the writer may already have ended
			requireWriterOutcome(t, subject, instanceID, unmarkedWriter, returnedAt.Add(execTerminationWriterStatusDeadline), true)
		}
		requireSurvivorUntouched(t, subject, instanceID, "the yes outside any exec", bystander)
		requireContainerStoppedWithNothingLeft(t, subject, instanceID)
	})
}

// holderExecScript announces itself, waits for the go file, then writes without end.
const holderExecScript = `touch /tmp/ccaholder-ready; while [ ! -e /tmp/ccaholder-go ]; do sleep 0.1; done; exec yes`

// hostProcessIDWithLastArgument finds the host PID of the process whose command line is `sh -c <script> <marker>`.
func hostProcessIDWithLastArgument(marker string) (int, bool) {
	cmdlinePaths, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	for _, cmdlinePath := range cmdlinePaths {
		content, readError := os.ReadFile(cmdlinePath) //nolint:gosec // test reads the host /proc
		if readError != nil {
			continue
		}
		arguments := strings.Split(strings.TrimRight(string(content), "\x00"), "\x00")
		if len(arguments) == 4 && arguments[0] == "sh" && arguments[1] == "-c" && arguments[3] == marker {
			processID, parseError := strconv.Atoi(strings.Split(cmdlinePath, "/")[2])
			return processID, parseError == nil
		}
	}
	return 0, false
}

// testExecTerminationIncompleteCleanupReported: spec "Cleanup that cannot finish is reported, bounded". The
// test process, which is outside the container, holds a write end of the exec's stdout pipe.
func testExecTerminationIncompleteCleanupReported(t *testing.T, subject execTerminationSubject) {
	instanceID := startTerminationContainer(t, subject, "incomplete", []string{"sleep", "3600"})
	type execAnswer struct {
		captured ExecCaptureResult
		elapsed  time.Duration
	}
	answers := make(chan execAnswer, 1)
	go func() {
		captured, elapsed := runDebugExecAtLimitFromGoroutine(subject, instanceID,
			"sh", "-c", holderExecScript, execTerminationHolderMarker)
		answers <- execAnswer{captured, elapsed}
	}()
	var holderProcessID int
	if !waitUntil(execTerminationSettleDeadline, func() bool {
		processID, found := hostProcessIDWithLastArgument(execTerminationHolderMarker)
		holderProcessID = processID
		return found
	}) {
		t.Fatal("the exec's shell never appeared in the host's /proc")
	}
	holderFile, openError := os.OpenFile(fmt.Sprintf("/proc/%d/fd/1", holderProcessID), os.O_WRONLY, 0) //nolint:gosec // test holds the exec's stdout pipe open
	if openError != nil {
		t.Fatalf("cannot hold the exec's stdout pipe from the host: %v", openError)
	}
	t.Cleanup(func() { _ = holderFile.Close() }) // closed after the goroutine check: the pipe stays held while it runs
	if _, goError := runHelperExec(subject, instanceID, "touch", "/tmp/ccaholder-go"); goError != nil {
		t.Fatalf("release the exec: %v", goError)
	}
	answer := <-answers
	requireTruncatedWithCleanup(t, subject, "an exec whose stdout pipe a host process holds", answer.captured, answer.elapsed,
		types.ExecCleanupIncomplete)
}

// runDebugExecAtLimitFromGoroutine is runDebugExecAtLimit for a goroutine: it cannot fail the test, so a
// failed call returns an empty result with the elapsed time and the test's checks report it.
func runDebugExecAtLimitFromGoroutine(subject execTerminationSubject, instanceID string, args ...string) (ExecCaptureResult, time.Duration) {
	limitContext, cancelLimit := context.WithTimeout(context.Background(), execTerminationReturnDeadline)
	defer cancelLimit()
	startTime := time.Now()
	captured, _ := subject.execCapturer.ExecCapture(limitContext, instanceID, ExecSpec{Args: args}, StopAtLimitPolicy(MaxDebugExecOutputBytes))
	return captured, time.Since(startTime)
}
