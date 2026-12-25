// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package runtime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

// ErrNotFound is returned when a workload lookup fails because the requested
// workload ID has never been registered with the runtime.
var ErrNotFound = errors.New("workload not found")

// ErrResizeUnsupported is returned by Resize when the runtime does not support
// live resource updates. The caller should stop and restart the workload.
var ErrResizeUnsupported = errors.New("live resize not supported")

// SimulatorRuntime is a fake runtime for testing and semantic validation.
// It tracks workload state in memory without launching any real processes or
// containers, allowing the full reconciliation loop to be exercised cheaply.
type SimulatorRuntime struct {
	mutex            sync.Mutex                    // mutex guards concurrent access to the workloads map.
	workloads        map[string]*simulatedWorkload // workloads maps workload IDs to their simulated state.
	ExecFailures     map[string]bool               // ExecFailures is a set of workload IDs whose Exec calls should return an error.
	ExecInitFailures map[string]int                // ExecInitFailures maps command strings to the remaining failure count. Decremented on each call.
	StartFailures    map[string]string             // StartFailures maps workload IDs to error reasons returned by Start.
	ExecCalls        []ExecCall                    // ExecCalls records all Exec calls for test verification.
	ExecInitCalls    []ExecInitCall                // ExecInitCalls records all ExecInit calls for test verification.
	PulledImages     []string                      // PulledImages records image references passed to PullImage for test verification.
	PullCredentials  map[string]string             // PullCredentials maps image references to the credentials used during pull.
	PullFailures     map[string]string             // PullFailures maps image references to error reasons returned by PullImage.
	ReconcileDelay   time.Duration                 // ReconcileDelay adds artificial latency to Start and List to simulate slow operations.
}

// simulatedWorkload holds the in-memory state of a single workload managed by
// the SimulatorRuntime. No real process backs this — only bookkeeping.
type simulatedWorkload struct {
	workloadSpec Spec   // workloadSpec is the most recently applied specification for this workload.
	isRunning    bool   // isRunning tracks whether the workload is considered alive.
	exitCode     int    // exitCode is set when the workload is killed (e.g. 137 for OOM).
	errorMessage string // errorMessage describes why the workload died.
}

// NewSimulatorRuntime creates and returns a SimulatorRuntime with an empty
// workload registry, ready for use in tests or simulation scenarios.
func NewSimulatorRuntime() *SimulatorRuntime {
	return &SimulatorRuntime{
		workloads: make(map[string]*simulatedWorkload),
	}
}

// Start marks the workload described by spec as running. If the workload already
// exists, its spec is updated and it is marked running (idempotent). If it does
// not exist, a new entry is created. When a StartFailures entry exists for the
// workload ID, Start returns a StartError instead (simulating image pull failure
// or other start-time errors).
func (simulator *SimulatorRuntime) Start(_ context.Context, spec Spec) error {
	if simulator.ReconcileDelay > 0 {
		time.Sleep(simulator.ReconcileDelay)
	}
	simulator.mutex.Lock()
	defer simulator.mutex.Unlock()

	if failureReason, shouldFail := simulator.StartFailures[spec.ID]; shouldFail {
		return &StartError{ID: spec.ID, Reason: failureReason}
	}

	if workload, ok := simulator.workloads[spec.ID]; ok {
		workload.isRunning = true
		workload.exitCode = 0
		workload.errorMessage = ""
		workload.workloadSpec = spec
		return nil
	}
	simulator.workloads[spec.ID] = &simulatedWorkload{workloadSpec: spec, isRunning: true}
	return nil
}

// Stop marks the workload identified by id as not running with a clean exit
// (exit code 0, no error). If the workload does not exist, this is a no-op.
func (simulator *SimulatorRuntime) Stop(_ context.Context, id string) error {
	simulator.mutex.Lock()
	defer simulator.mutex.Unlock()

	delete(simulator.workloads, id)
	return nil
}

// StopWithGracePeriod stops a simulated workload. The grace period is ignored
// in simulation since there is no real process to signal.
func (simulator *SimulatorRuntime) StopWithGracePeriod(ctx context.Context, instanceID string, _ time.Duration) error {
	return simulator.Stop(ctx, instanceID)
}

// Status returns the current simulated state of the workload identified by id.
// Returns ErrNotFound if the workload has never been started. When a workload
// has been killed via KillWorkload, the returned Status includes the exit code
// and error message.
func (simulator *SimulatorRuntime) Status(_ context.Context, id string) (Status, error) {
	simulator.mutex.Lock()
	defer simulator.mutex.Unlock()

	workload, ok := simulator.workloads[id]
	if !ok {
		return Status{}, ErrNotFound
	}
	return Status{
		ID:       id,
		Running:  workload.isRunning,
		ExitCode: workload.exitCode,
		Error:    workload.errorMessage,
	}, nil
}

// InjectStartFailure registers a start failure for the given workload ID so
// that subsequent Start calls return a StartError with the given reason. This
// method is safe to call while the runtime is being used concurrently by an
// agent goroutine.
func (simulator *SimulatorRuntime) InjectStartFailure(instanceID string, reason string) {
	simulator.mutex.Lock()
	defer simulator.mutex.Unlock()
	if simulator.StartFailures == nil {
		simulator.StartFailures = make(map[string]string)
	}
	simulator.StartFailures[instanceID] = reason
}

// KillWorkload simulates a workload being killed (e.g. OOM kill with exit code
// 137). The workload is marked as not running with the given exit code and error
// message, which the agent records as an exit and restarts in place (Flow 33).
func (simulator *SimulatorRuntime) KillWorkload(id string, exitCode int, errorMessage string) {
	simulator.mutex.Lock()
	defer simulator.mutex.Unlock()

	workload, ok := simulator.workloads[id]
	if !ok {
		return
	}
	workload.isRunning = false
	workload.exitCode = exitCode
	workload.errorMessage = errorMessage
}

// Exec simulates running a command in the context of a workload. In the
// simulator, this always succeeds if the workload exists and is running,
// and returns ErrNotFound otherwise.
func (simulator *SimulatorRuntime) Exec(_ context.Context, id string, execSpec ExecSpec) error {
	simulator.mutex.Lock()
	defer simulator.mutex.Unlock()

	workload, ok := simulator.workloads[id]
	if !ok {
		return ErrNotFound
	}
	if !workload.isRunning {
		return &StartError{ID: id, Reason: "workload not running"}
	}
	if simulator.ExecFailures[id] {
		return &StartError{ID: id, Reason: "exec probe failed (injected)"}
	}
	simulator.ExecCalls = append(simulator.ExecCalls, ExecCall{InstanceID: id, Command: execSpec.Command})
	return nil
}

// ExecCapture simulates running a command and capturing its output under the
// given policy. Returns a synthetic response indicating success, or
// ErrNotFound if not running.
func (simulator *SimulatorRuntime) ExecCapture(_ context.Context, instanceID string, execSpec ExecSpec, policy ExecCapturePolicy) (ExecCaptureResult, error) {
	outputCapture, policyError := newExecOutputCapture(policy)
	if policyError != nil {
		return ExecCaptureResult{}, policyError
	}
	simulator.mutex.Lock()
	defer simulator.mutex.Unlock()

	workload, exists := simulator.workloads[instanceID]
	if !exists {
		return ExecCaptureResult{}, ErrNotFound
	}
	if !workload.isRunning {
		return ExecCaptureResult{}, &StartError{ID: instanceID, Reason: "workload not running"}
	}
	if simulator.ExecFailures[instanceID] {
		return ExecCaptureResult{}, &StartError{ID: instanceID, Reason: "exec probe failed (injected)"}
	}
	_, _ = fmt.Fprintf(outputCapture, "[simulated] exec %q in %s\n", execProcessArgs(execSpec), instanceID)
	return outputCapture.result(), nil
}

// ClearPullFailure removes a previously injected pull failure so subsequent
// PullImage calls for this image succeed. Safe for concurrent use.
func (simulator *SimulatorRuntime) ClearPullFailure(imageReference string) {
	simulator.mutex.Lock()
	defer simulator.mutex.Unlock()
	delete(simulator.PullFailures, imageReference)
}

// PullImage simulates pulling a container image. If a PullFailures entry
// exists for this image, returns an error. Otherwise records the pull
// and any credentials used.
func (simulator *SimulatorRuntime) PullImage(_ context.Context, imageReference string, credentials string) error {
	simulator.mutex.Lock()
	defer simulator.mutex.Unlock()
	if reason, shouldFail := simulator.PullFailures[imageReference]; shouldFail {
		return fmt.Errorf("pull failed: %s", reason)
	}
	simulator.PulledImages = append(simulator.PulledImages, imageReference)
	if credentials != "" {
		if simulator.PullCredentials == nil {
			simulator.PullCredentials = make(map[string]string)
		}
		simulator.PullCredentials[imageReference] = credentials
	}
	return nil
}

// IsImageCached returns true if the image was previously pulled in this simulator.
func (simulator *SimulatorRuntime) IsImageCached(_ context.Context, imageReference string) bool {
	simulator.mutex.Lock()
	defer simulator.mutex.Unlock()
	for _, pulledImage := range simulator.PulledImages {
		if pulledImage == imageReference {
			return true
		}
	}
	return false
}

// ExecInit runs an initialization command against an image in the simulator.
// The simulator records the call. If ExecInitFailures has a positive count for
// the command, the call fails and the count is decremented.
func (simulator *SimulatorRuntime) ExecInit(_ context.Context, image string, execSpec ExecSpec) error {
	simulator.mutex.Lock()
	defer simulator.mutex.Unlock()
	simulator.ExecInitCalls = append(simulator.ExecInitCalls, ExecInitCall{Image: image, Command: execSpec.Command, Env: execSpec.Env, ConfigFiles: execSpec.ConfigFiles, SecretMounts: execSpec.SecretMounts})
	if remaining, shouldFail := simulator.ExecInitFailures[execSpec.Command]; shouldFail && remaining > 0 {
		simulator.ExecInitFailures[execSpec.Command] = remaining - 1
		return fmt.Errorf("simulated init failure for %q", execSpec.Command)
	}
	return nil
}

// ExecCall records a call to Exec for test verification.
type ExecCall struct {
	InstanceID string // InstanceID is the workload ID passed to Exec.
	Command    string // Command is the shell command passed to Exec.
}

// GetExecCalls returns a snapshot of recorded Exec calls. Safe for concurrent use.
func (simulator *SimulatorRuntime) GetExecCalls() []ExecCall {
	simulator.mutex.Lock()
	defer simulator.mutex.Unlock()
	result := make([]ExecCall, len(simulator.ExecCalls))
	copy(result, simulator.ExecCalls)
	return result
}

// ExecInitCall records a call to ExecInit for test verification.
type ExecInitCall struct {
	Image        string            // Image is the OCI image reference passed to ExecInit.
	Command      string            // Command is the shell command passed to ExecInit.
	Env          map[string]string // Env holds the environment variables passed to ExecInit.
	ConfigFiles  map[string]string // ConfigFiles holds the secret/connection file mounts passed to ExecInit.
	SecretMounts map[string]string // SecretMounts holds the read-only secret mounts passed to ExecInit.
}

// Stats returns simulated resource usage for the workload. For running
// workloads, it returns the spec's requested CPU and memory as usage (i.e.
// simulated 100% utilization of requested resources). For stopped workloads,
// zero values are returned.
func (simulator *SimulatorRuntime) Stats(_ context.Context, id string) (ResourceStats, error) {
	simulator.mutex.Lock()
	defer simulator.mutex.Unlock()

	workload, exists := simulator.workloads[id]
	if !exists {
		return ResourceStats{}, ErrNotFound
	}
	if !workload.isRunning {
		return ResourceStats{}, nil
	}
	return ResourceStats{
		CPUMillicores: workload.workloadSpec.CPUm,
		MemoryBytes:   workload.workloadSpec.MemoryB,
	}, nil
}

// Logs returns an empty reader for simulated workloads.
func (simulator *SimulatorRuntime) Logs(_ context.Context, id string, options LogsOptions) (io.ReadCloser, error) {
	if options.Previous {
		return nil, ErrPreviousLogNotAvailable
	}
	simulator.mutex.Lock()
	defer simulator.mutex.Unlock()

	if _, ok := simulator.workloads[id]; !ok {
		return nil, ErrNotFound
	}
	return io.NopCloser(strings.NewReader("")), nil
}

// Resize updates the resource allocation of a simulated workload in place.
// The simulator supports live resize by simply updating the workload spec.
func (simulator *SimulatorRuntime) Resize(_ context.Context, id string, cpuMillicores int64, memoryBytes int64) error {
	simulator.mutex.Lock()
	defer simulator.mutex.Unlock()

	workload, exists := simulator.workloads[id]
	if !exists {
		return ErrNotFound
	}
	workload.workloadSpec.CPUm = cpuMillicores
	workload.workloadSpec.MemoryB = memoryBytes
	return nil
}

// ContainerMounts reports every simulated workload with the host paths of its spec.
func (simulator *SimulatorRuntime) ContainerMounts(_ context.Context) ([]ContainerMounts, error) {
	simulator.mutex.Lock()
	defer simulator.mutex.Unlock()

	reports := make([]ContainerMounts, 0, len(simulator.workloads))
	for id, workload := range simulator.workloads {
		reports = append(reports, ContainerMounts{ContainerName: id, InstanceID: id, ProcessGone: !workload.isRunning,
			HostPaths: sortedHostPaths(workload.workloadSpec.VolumeMounts)})
	}
	sortContainerMounts(reports)
	return reports, nil
}

// List returns the status of every workload the simulator has ever seen,
// including those that have been stopped.
func (simulator *SimulatorRuntime) List(_ context.Context) ([]Status, error) {
	if simulator.ReconcileDelay > 0 {
		time.Sleep(simulator.ReconcileDelay)
	}
	simulator.mutex.Lock()
	defer simulator.mutex.Unlock()

	var result []Status
	for id, workload := range simulator.workloads {
		result = append(result, Status{
			ID:       id,
			Running:  workload.isRunning,
			ExitCode: workload.exitCode,
			Error:    workload.errorMessage,
		})
	}
	return result, nil
}
