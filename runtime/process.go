// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package runtime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
)

// defaultSIGTERMGracePeriod is the time the process runtime waits after sending
// SIGTERM before escalating to SIGKILL during graceful shutdown.
const defaultSIGTERMGracePeriod = 10 * time.Second

// processKillWaitTimeout is how long a stop waits for the process to end after SIGKILL.
const processKillWaitTimeout = 10 * time.Second

// ProcessRuntime runs workloads as OS processes on the local machine.
// The Spec.Image field is interpreted as a shell command string
// (e.g. "python3 -m http.server 8080"), which is split on whitespace
// and executed directly (no shell involved).
type ProcessRuntime struct {
	mutex       sync.Mutex                 // mutex guards concurrent access to the processes map.
	processes   map[string]*managedProcess // processes maps workload IDs to their managed process state.
	gracePeriod time.Duration              // gracePeriod is the time to wait between SIGTERM and SIGKILL during shutdown.
}

// managedProcess tracks a single OS process launched by the ProcessRuntime,
// including its specification, exec handle, and completion state.
type managedProcess struct {
	workloadSpec     Spec          // workloadSpec is the specification that was used to start this process.
	command          *exec.Cmd     // command is the exec handle for the running OS process.
	completionSignal chan struct{} // completionSignal is closed when the process exits, signaling waiters.
	exitError        error         // exitError holds the error returned by cmd.Wait, or nil if the process exited cleanly.
}

// NewProcessRuntime creates a ProcessRuntime with an empty process registry
// and a default 10-second grace period for graceful shutdown.
func NewProcessRuntime() *ProcessRuntime {
	return &ProcessRuntime{
		processes:   make(map[string]*managedProcess),
		gracePeriod: defaultSIGTERMGracePeriod,
	}
}

// SetGracePeriod configures the duration the runtime waits after sending
// SIGTERM before escalating to SIGKILL when stopping a process.
func (processRuntime *ProcessRuntime) SetGracePeriod(d time.Duration) {
	processRuntime.gracePeriod = d
}

// Start launches the workload described by spec as an OS process. If the
// workload is already running, this is a no-op (idempotent). The Spec.Image
// field is split on whitespace to form the command and arguments. Returns a
// StartError if the command is empty or fails to launch.
func (processRuntime *ProcessRuntime) Start(_ context.Context, spec Spec) error {
	processRuntime.mutex.Lock()
	defer processRuntime.mutex.Unlock()

	if process, ok := processRuntime.processes[spec.ID]; ok {
		if process.isRunning() {
			return nil
		}
	}

	args := strings.Fields(spec.Image)
	if len(args) == 0 {
		return &StartError{ID: spec.ID, Reason: "empty command"}
	}

	if strings.Contains(args[0], "..") {
		return &StartError{ID: spec.ID, Reason: "command contains path traversal"}
	}
	shellMetacharacters := ";|&$`'\"\\><()"
	for _, argument := range args {
		if strings.ContainsAny(argument, shellMetacharacters) {
			return &StartError{ID: spec.ID, Reason: fmt.Sprintf("argument %q contains shell metacharacter", argument)}
		}
	}

	if _, lookupError := exec.LookPath(args[0]); lookupError != nil {
		if strings.Contains(args[0], ":") {
			return &StartError{
				ID:     spec.ID,
				Reason: fmt.Sprintf("%q looks like a container image, not a local command — use 'cca run-container' instead", args[0]),
			}
		}
		return &StartError{
			ID:     spec.ID,
			Reason: fmt.Sprintf("executable %q not found in $PATH", args[0]),
		}
	}

	command := exec.Command(args[0], args[1:]...) //nolint:gosec // process runtime executes user-specified commands
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr

	for envKey, envValue := range spec.Env {
		if !isValidEnvVarName(envKey) {
			continue
		}
		command.Env = append(command.Env, envKey+"="+envValue)
	}
	if len(spec.Env) > 0 {
		command.Env = append(os.Environ(), command.Env...)
	}

	if err := command.Start(); err != nil {
		return &StartError{ID: spec.ID, Reason: err.Error()}
	}

	managedProc := &managedProcess{
		workloadSpec:     spec,
		command:          command,
		completionSignal: make(chan struct{}),
	}
	go func() {
		managedProc.exitError = command.Wait()
		close(managedProc.completionSignal)
	}()

	processRuntime.processes[spec.ID] = managedProc
	return nil
}

// Stop gracefully terminates the process identified by id: SIGTERM, the runtime's grace period, then
// SIGKILL. It returns nil only when the process has ended; then the workload is forgotten.
func (processRuntime *ProcessRuntime) Stop(_ context.Context, id string) error {
	return processRuntime.stopProcess(id, processRuntime.gracePeriod)
}

// StopWithGracePeriod stops the process like Stop with a custom grace period.
func (processRuntime *ProcessRuntime) StopWithGracePeriod(_ context.Context, instanceID string, gracePeriod time.Duration) error {
	return processRuntime.stopProcess(instanceID, gracePeriod)
}

// stopProcess ends the workload's process and forgets it. A process that survives SIGKILL, or cannot be
// signalled, is a failed stop and stays tracked (M358).
func (processRuntime *ProcessRuntime) stopProcess(instanceID string, gracePeriod time.Duration) error {
	processRuntime.mutex.Lock()
	process, processExists := processRuntime.processes[instanceID]
	processRuntime.mutex.Unlock()
	if !processExists {
		return nil
	}

	if process.isRunning() {
		exited, signalError := process.signalAndAwaitExit(syscall.SIGTERM, gracePeriod)
		if signalError == nil && !exited {
			exited, signalError = process.signalAndAwaitExit(syscall.SIGKILL, processKillWaitTimeout)
		}
		if signalError != nil {
			return fmt.Errorf("stop %s: %w", instanceID, signalError)
		}
		if !exited {
			return fmt.Errorf("stop %s: process did not end within %s after SIGKILL", instanceID, processKillWaitTimeout)
		}
	}

	processRuntime.mutex.Lock()
	defer processRuntime.mutex.Unlock()
	if processRuntime.processes[instanceID] == process {
		delete(processRuntime.processes, instanceID)
	}
	return nil
}

// signalAndAwaitExit sends the signal and waits up to timeout; true means the process has ended.
func (managedProc *managedProcess) signalAndAwaitExit(stopSignal syscall.Signal, timeout time.Duration) (bool, error) {
	signalError := managedProc.command.Process.Signal(stopSignal)
	if signalError != nil && !errors.Is(signalError, os.ErrProcessDone) {
		return false, fmt.Errorf("signal process with %s: %w", stopSignal, signalError)
	}
	waitTimer := time.NewTimer(timeout)
	defer waitTimer.Stop()
	select {
	case <-managedProc.completionSignal:
		return true, nil
	case <-waitTimer.C:
		return false, nil
	}
}

// ContainerMounts reports every process the runtime tracks with the host paths of its spec. A process has
// no mounts of its own, and processes of an earlier agent run are not tracked.
func (processRuntime *ProcessRuntime) ContainerMounts(_ context.Context) ([]ContainerMounts, error) {
	processRuntime.mutex.Lock()
	defer processRuntime.mutex.Unlock()

	reports := make([]ContainerMounts, 0, len(processRuntime.processes))
	for id, process := range processRuntime.processes {
		reports = append(reports, ContainerMounts{ContainerName: id, InstanceID: id, ProcessGone: !process.isRunning(),
			HostPaths: sortedHostPaths(process.workloadSpec.VolumeMounts)})
	}
	sortContainerMounts(reports)
	return reports, nil
}

// Status returns the current observed state of the process identified by id,
// including its PID and exit code. Returns ErrNotFound if the workload has
// never been started.
func (processRuntime *ProcessRuntime) Status(_ context.Context, id string) (Status, error) {
	processRuntime.mutex.Lock()
	defer processRuntime.mutex.Unlock()

	process, ok := processRuntime.processes[id]
	if !ok {
		return Status{}, ErrNotFound
	}

	processStatus := Status{
		ID:  id,
		PID: process.command.Process.Pid,
	}

	if process.isRunning() {
		processStatus.Running = true
	} else {
		if process.command.ProcessState != nil {
			processStatus.ExitCode = process.command.ProcessState.ExitCode()
		}
		if process.exitError != nil {
			processStatus.Error = process.exitError.Error()
		}
	}

	return processStatus, nil
}

// List returns the current state of every process the runtime has launched,
// including those that have already exited.
func (processRuntime *ProcessRuntime) List(_ context.Context) ([]Status, error) {
	processRuntime.mutex.Lock()
	defer processRuntime.mutex.Unlock()

	var result []Status
	for id, process := range processRuntime.processes {
		processStatus := Status{ID: id, PID: process.command.Process.Pid}
		if process.isRunning() {
			processStatus.Running = true
		} else if process.command.ProcessState != nil {
			processStatus.ExitCode = process.command.ProcessState.ExitCode()
		}
		result = append(result, processStatus)
	}
	return result, nil
}

// Exec runs a command in the context of a workload's environment. The command
// is executed as a shell subprocess with the workload's environment variables.
func (processRuntime *ProcessRuntime) Exec(ctx context.Context, id string, execSpec ExecSpec) error {
	processRuntime.mutex.Lock()
	process, ok := processRuntime.processes[id]
	processRuntime.mutex.Unlock()

	if !ok {
		return ErrNotFound
	}

	args := strings.Fields(execSpec.Command)
	if len(args) == 0 {
		return fmt.Errorf("empty exec command for workload %s", id)
	}

	command := exec.CommandContext(ctx, args[0], args[1:]...) //nolint:gosec // process runtime executes user-specified commands
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr

	if ok && process.workloadSpec.Env != nil {
		command.Env = os.Environ()
		for envKey, envValue := range process.workloadSpec.Env {
			command.Env = append(command.Env, envKey+"="+envValue)
		}
	}

	return command.Run()
}

// ExecInit runs an initialization command directly on the host. For the process
// runtime, init commands execute in the same environment as the workload.
func (processRuntime *ProcessRuntime) ExecInit(ctx context.Context, image string, execSpec ExecSpec) error {
	commandParts := strings.Fields(execSpec.Command)
	if len(commandParts) == 0 {
		return fmt.Errorf("empty init exec command")
	}
	command := exec.CommandContext(ctx, commandParts[0], commandParts[1:]...) //nolint:gosec // process runtime executes user-specified commands
	if len(execSpec.Env) > 0 {
		command.Env = os.Environ()
		for envKey, envValue := range execSpec.Env {
			command.Env = append(command.Env, envKey+"="+envValue)
		}
	}
	return command.Run()
}

// Stats returns the resource usage of the process identified by id. On
// supported platforms, it reads RSS memory from the OS process state.
// CPU usage is approximated from user+system time since process start.
func (processRuntime *ProcessRuntime) Stats(_ context.Context, id string) (ResourceStats, error) {
	processRuntime.mutex.Lock()
	process, exists := processRuntime.processes[id]
	processRuntime.mutex.Unlock()

	if !exists {
		return ResourceStats{}, ErrNotFound
	}
	if !process.isRunning() {
		return ResourceStats{}, nil
	}

	// Check whether the process has exited via the completion signal rather
	// than reading command.ProcessState directly, which races with Wait().
	select {
	case <-process.completionSignal:
		return ResourceStats{}, nil
	default:
	}

	return readProcessStats(process.command.Process.Pid)
}

// Logs returns a reader with a message indicating that log capture is not
// available for the process runtime (output goes to parent stdout/stderr).
// Resize is not supported by the process runtime — OS processes do not have
// adjustable resource limits. The caller should stop and restart the process.
func (processRuntime *ProcessRuntime) Resize(_ context.Context, _ string, _ int64, _ int64) error {
	return ErrResizeUnsupported
}

// Logs returns a reader that streams the captured stdout/stderr of the process
// identified by id. If follow is true, the reader blocks for new output.
func (processRuntime *ProcessRuntime) Logs(_ context.Context, id string, options LogsOptions) (io.ReadCloser, error) {
	if options.Previous {
		return nil, ErrPreviousLogNotAvailable
	}
	processRuntime.mutex.Lock()
	defer processRuntime.mutex.Unlock()

	if _, ok := processRuntime.processes[id]; !ok {
		return nil, ErrNotFound
	}
	return io.NopCloser(strings.NewReader("log capture not available for process runtime\n")), nil
}

// StopAll gracefully stops every process the runtime is tracking. It is
// typically called during application shutdown to clean up child processes.
func (processRuntime *ProcessRuntime) StopAll(ctx context.Context) {
	processRuntime.mutex.Lock()
	ids := make([]string, 0, len(processRuntime.processes))
	for id := range processRuntime.processes {
		ids = append(ids, id)
	}
	processRuntime.mutex.Unlock()

	for _, id := range ids {
		if stopError := processRuntime.Stop(ctx, id); stopError != nil {
			logging.Default().Error("failed to stop process", "process", id, "error", stopError.Error())
		}
	}
}

// isRunning reports whether the managed process is still executing. It checks
// the completionSignal channel without blocking — if it is closed, the process
// has exited.
func (managedProc *managedProcess) isRunning() bool {
	select {
	case <-managedProc.completionSignal:
		return false
	default:
		return true
	}
}

// StartError represents a failure to launch a workload. It captures the
// workload ID, a human-readable reason for the failure, and whether the
// workload's own process could not start (M238).
type StartError struct {
	ID            string // ID is the workload identifier that failed to start.
	Reason        string // Reason is a human-readable description of why the start failed.
	ProcessFailed bool   // ProcessFailed is true when the runtime could not exec the workload's process (bad entrypoint, missing binary); the agent then backs off in place.
	ProcessError  string // ProcessError is the runtime's short description of why the process could not start (runc's `exec: "…": …`), shown as the exit reason; may be empty.
	// PreviousContainer says why the instance's earlier container stops the start, "" when it does not (M358).
	PreviousContainer PreviousContainerProblem
	// UnansweredAddress is the container's address when nothing answered there; the Reason says so (M367).
	UnansweredAddress string
}

// PreviousContainerProblem is why an earlier container of the instance stops a start.
type PreviousContainerProblem string

// The problems with an earlier container.
const (
	// PreviousContainerNotLookedUp means the runtime could not say what there is: the instance waits.
	PreviousContainerNotLookedUp PreviousContainerProblem = "not looked up"

	// PreviousContainerNotRemoved means the earlier container is there and its removal is not confirmed.
	PreviousContainerNotRemoved PreviousContainerProblem = "not removed"

	// PreviousNetworkNotReleased means an earlier container's network is not released: the instance waits (M360).
	PreviousNetworkNotReleased PreviousContainerProblem = "network not released"

	// StartMustWait means the start of a container without a network waits for the reason as it is (M374).
	StartMustWait PreviousContainerProblem = "start waits"
)

// errPreviousNotRemoved marks the failed removal of an earlier container.
var errPreviousNotRemoved = errors.New("remove the previous container")

// errPreviousKept marks a start that waits because the earlier container is paused and no start ends it.
var errPreviousKept = errors.New("the previous container is paused and is kept")

// previousContainerStartError is the failed start over an earlier container: not removed, else not looked up.
func previousContainerStartError(instanceID string, previousError error) *StartError {
	problem := PreviousContainerNotLookedUp
	switch {
	case errors.Is(previousError, errPreviousNotRemoved):
		problem = PreviousContainerNotRemoved
	case errors.Is(previousError, errPreviousKept):
		problem = StartMustWait
	}
	return &StartError{ID: instanceID, Reason: previousError.Error(), PreviousContainer: problem}
}

// Error returns a formatted error string including the workload ID and failure reason.
func (startError *StartError) Error() string {
	return "failed to start " + startError.ID + ": " + startError.Reason
}

// ErrStartNotSettled is the refusal to touch an instance whose start did not end after the agent's stop (M374).
var ErrStartNotSettled = errors.New("the start of this instance has not settled: nothing of it is removed")
