// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// container_stop.go holds what the nerdctl runtime does with existing containers: confirmed stops and status
// (M358). It acts on container IDs only. A failed nerdctl call never counts as "the container is gone".
package runtime

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// nerdctlStopTimeout is how long a plain stop gives the container before nerdctl kills it.
const nerdctlStopTimeout = 10 * time.Second

// nerdctlPipeDelay is how long the output of an ended nerdctl command is still read.
const nerdctlPipeDelay = time.Second

// errNerdctlNotRun marks a nerdctl command whose process never started.
var errNerdctlNotRun = errors.New("nerdctl did not run")

// runNerdctl runs one nerdctl command and returns its standard output; the error carries its stderr.
func (containerRuntime *ContainerRuntime) runNerdctl(ctx context.Context, args ...string) (string, error) {
	command := containerRuntime.buildExecCommand(ctx, args...)
	var output, errorOutput bytes.Buffer
	command.Stdout = &output
	command.Stderr = &errorOutput
	command.WaitDelay = nerdctlPipeDelay // a killed nerdctl's children must not hold the pipes open
	if runError := command.Run(); runError != nil {
		if command.Process == nil {
			runError = fmt.Errorf("%w: %w", errNerdctlNotRun, runError)
		}
		verb := args[0]
		if verb == namespaceFlag && len(args) > 2 {
			verb = args[2] + " of namespace " + args[1]
		}
		return "", fmt.Errorf("nerdctl %s: %w: %s", verb, runError, strings.TrimSpace(errorOutput.String()))
	}
	return output.String(), nil
}

// containerExists asks the list for this one container; an inspect error alone says nothing about existence.
func (containerRuntime *ContainerRuntime) containerExists(ctx context.Context, namespace string,
	containerID string) (bool, error) {
	// Only this one is asked for: one broken container makes the list of all containers fail.
	containers, listError := containerRuntime.listContainers(ctx, namespace, "id="+containerID)
	if listError != nil {
		return false, listError
	}
	return slices.ContainsFunc(containers, func(listed listedNerdctlContainer) bool { return listed.id == containerID }), nil
}

// nerdctlCreatedStatus is the status of a container that never had, or no longer has, a process.
const nerdctlCreatedStatus = "created"

// nerdctlNotRunningStatuses are the inspect statuses that prove a container does not run, as nerdctl gives
// them. Any other, and an empty one (a task that does not answer), proves nothing.
var nerdctlNotRunningStatuses = map[string]bool{
	"exited": true, "restarting": true, nerdctlCreatedStatus: true, "paused": true, "pausing": true,
}

// inspectContainer returns the inspect output of the container with exactly this ID, or ErrNotFound when
// nerdctl lists none. nerdctl answers about every container whose ID starts with it.
func (containerRuntime *ContainerRuntime) inspectContainer(ctx context.Context, containerID string, format string) (string, error) {
	inspectContext, cancelInspect := context.WithTimeout(ctx, nerdctlCommandTimeout)
	defer cancelInspect()
	output, inspectError := containerRuntime.runNerdctl(inspectContext, "inspect", "--format", "{{.ID}}|"+format, containerID)
	if inspectError == nil {
		for _, line := range strings.Split(output, "\n") {
			if answer, own := strings.CutPrefix(line, containerID+"|"); own {
				return strings.TrimSpace(answer), nil
			}
		}
		inspectError = fmt.Errorf("inspect of %s answers about another container", containerID)
	}
	exists, listError := containerRuntime.containerExists(ctx, "", containerID)
	if listError != nil {
		return "", errors.Join(inspectError, listError)
	}
	if !exists {
		return "", ErrNotFound
	}
	return "", inspectError
}

// removeContainerConfirmed stops and removes a container and then asks whether it is gone: only that answer
// makes it a success. Each command follows the question whether exactly this ID exists: without it, nerdctl
// would act on a container whose ID only starts with it.
func (containerRuntime *ContainerRuntime) removeContainerConfirmed(ctx context.Context, containerID string,
	stopTimeout time.Duration) error {
	if exists, listError := containerRuntime.containerExists(ctx, "", containerID); listError != nil || !exists {
		return notAttempted(containerID, listError)
	}
	stopError := containerRuntime.runRemovalStep(ctx, stopTimeout, "stop", "-t", strconv.Itoa(int(math.Ceil(stopTimeout.Seconds()))), containerID)
	exists, listError := containerRuntime.containerExists(ctx, "", containerID)
	if listError != nil {
		return fmt.Errorf("remove %s: %w", containerID, errors.Join(listError, stopError))
	}
	if !exists {
		return nil
	}
	removeError := containerRuntime.runRemovalStep(ctx, stopTimeout, "rm", "-f", containerID)
	failure := containerRuntime.confirmRemoval(ctx, containerID, stopError, removeError)
	// nerdctl's errors do not say whether a signal was sent: only commands that never ran are no attempt.
	if errors.Is(stopError, errNerdctlNotRun) && errors.Is(removeError, errNerdctlNotRun) {
		return MarkStopNotAttempted(failure)
	}
	return failure
}

// notAttempted is the outcome of a removal that sent no command: success for a container that is gone, else
// the failed question about it. As for stop and rm, only a nerdctl that never ran counts as no attempt.
func notAttempted(containerID string, listError error) error {
	if listError == nil {
		return nil
	}
	failure := fmt.Errorf("remove %s: %w", containerID, listError)
	if errors.Is(listError, errNerdctlNotRun) {
		return MarkStopNotAttempted(failure)
	}
	return failure
}

// runRemovalStep runs nerdctl stop or rm with a time limit: the grace period, the plain stop's time and the
// command limit.
func (containerRuntime *ContainerRuntime) runRemovalStep(ctx context.Context, gracePeriod time.Duration, args ...string) error {
	margin := containerRuntime.removalMargin
	if margin == 0 {
		margin = nerdctlStopTimeout + nerdctlCommandTimeout
	}
	stepContext, cancelStep := context.WithTimeout(ctx, gracePeriod+margin)
	defer cancelStep()
	_, stepError := containerRuntime.runNerdctl(stepContext, args...)
	return stepError
}

// confirmRemoval asks whether the container is gone; if not, the errors of stop and rm are reported.
func (containerRuntime *ContainerRuntime) confirmRemoval(ctx context.Context, containerID string,
	stopError error, removeError error) error {
	exists, listError := containerRuntime.containerExists(ctx, "", containerID)
	if listError != nil {
		return fmt.Errorf("confirm the removal of %s: %w", containerID, errors.Join(listError, stopError, removeError))
	}
	if exists {
		return fmt.Errorf("container %s still exists after its removal: %w", containerID,
			errors.Join(stopError, removeError, errors.New("remove not confirmed")))
	}
	return nil
}

// Stop terminates and removes the container of the workload. It returns nil only when nerdctl confirms the
// container is gone; after a failed stop the workload stays tracked (M358).
func (containerRuntime *ContainerRuntime) Stop(ctx context.Context, id string) error {
	return containerRuntime.StopWithGracePeriod(ctx, id, nerdctlStopTimeout)
}

// StopWithGracePeriod is Stop with a custom time between the image's stop signal, which nerdctl sends, and
// SIGKILL.
func (containerRuntime *ContainerRuntime) StopWithGracePeriod(ctx context.Context, instanceID string, gracePeriod time.Duration) error {
	// The mutex is not held while nerdctl waits, so that several containers can be stopped at once.
	containerID, lookupError := containerRuntime.containerID(ctx, instanceID)
	if lookupError != nil && !errors.Is(lookupError, ErrNotFound) {
		return MarkStopNotAttempted(lookupError)
	}
	if lookupError == nil {
		if removeError := containerRuntime.removeContainerConfirmed(ctx, containerID, boundedGracePeriod(gracePeriod)); removeError != nil {
			return removeError
		}
	}
	containerRuntime.mutex.Lock()
	defer containerRuntime.mutex.Unlock()
	containerRuntime.forgetLocked(instanceID)
	return nil
}

// forgetLocked drops the tracking state and config files of a removed container. Called with the mutex held.
func (containerRuntime *ContainerRuntime) forgetLocked(instanceID string) {
	if configTempDir, hasConfigFiles := containerRuntime.configFileTempDirectories[instanceID]; hasConfigFiles {
		_ = os.RemoveAll(configTempDir)
		delete(containerRuntime.configFileTempDirectories, instanceID)
	}
	delete(containerRuntime.containerIDs, instanceID)
	delete(containerRuntime.instanceHostPorts, instanceID)
}

// removeExitedContainer removes a tracked container that does not run, so Start can create a fresh one. It
// returns true when the container runs. Without a confirmed removal no other container starts.
func (containerRuntime *ContainerRuntime) removeExitedContainer(ctx context.Context, instanceID string) (bool, error) {
	containerRuntime.mutex.Lock()
	defer containerRuntime.mutex.Unlock()
	containerID := containerRuntime.containerIDs[instanceID]
	if containerID == "" {
		return false, nil
	}
	previous, inspectError := containerRuntime.containerStatus(ctx, instanceID, containerID)
	switch {
	case errors.Is(inspectError, ErrNotFound):
	case inspectError != nil:
		return false, fmt.Errorf("look up the previous container: %w", inspectError)
	case previous.StateUnknown:
		return false, fmt.Errorf("look up the previous container: %s", previous.Error)
	case previous.Running:
		return true, nil
	default:
		if removeError := containerRuntime.removeContainerConfirmed(ctx, containerID, nerdctlStopTimeout); removeError != nil {
			return false, fmt.Errorf("%w: %w", errPreviousNotRemoved, removeError)
		}
	}
	containerRuntime.forgetLocked(instanceID)
	return false, nil
}

// Status returns the current state of the workload's container from `nerdctl inspect`. ErrNotFound only when
// this agent has no such container; a question nerdctl cannot answer is another error.
func (containerRuntime *ContainerRuntime) Status(ctx context.Context, id string) (Status, error) {
	containerID, lookupError := containerRuntime.containerID(ctx, id)
	if lookupError != nil {
		return Status{}, lookupError
	}
	return containerRuntime.containerStatus(ctx, id, containerID)
}

// containerStatus reads the state of the instance's container.
func (containerRuntime *ContainerRuntime) containerStatus(ctx context.Context, instanceID string, containerID string) (Status, error) {
	rawOutput, inspectError := containerRuntime.inspectContainer(ctx, containerID,
		"{{.State.Running}}|{{.NetworkSettings.IPAddress}}|{{.State.ExitCode}}|{{.State.Status}}")
	if inspectError != nil {
		return Status{}, inspectError
	}
	outputParts := strings.SplitN(rawOutput, "|", 4)
	if len(outputParts) < 2 {
		return Status{}, fmt.Errorf("unexpected nerdctl inspect output for %s: %q", instanceID, rawOutput)
	}
	status := Status{ID: instanceID, Running: outputParts[0] == "true", IP: outputParts[1]}
	if len(outputParts) > 2 {
		if exitCode, parseError := strconv.Atoi(outputParts[2]); parseError == nil {
			status.ExitCode = exitCode
		}
	}
	if !status.Running {
		state := ""
		if len(outputParts) > 3 {
			state = outputParts[3]
		}
		if state == "" && containerRuntime.isListedAsCreated(ctx, containerID) {
			state = nerdctlCreatedStatus
		}
		if !nerdctlNotRunningStatuses[state] {
			status.StateUnknown, status.Error = true, unknownTaskStatusReason
			return status, nil
		}
	}
	if !status.Running && status.ExitCode != 0 {
		status.Error = containerRuntime.outOfMemoryReason(ctx, containerID)
	}
	return status, nil
}

// isListedAsCreated reports whether `ps` shows the container as "Created", which it does for one without a
// task and not for one whose task does not answer ("Unknown"). False when `ps` cannot tell.
func (containerRuntime *ContainerRuntime) isListedAsCreated(ctx context.Context, containerID string) bool {
	listContext, cancelList := context.WithTimeout(ctx, nerdctlCommandTimeout)
	defer cancelList()
	output, listError := containerRuntime.runNerdctl(listContext, "ps", "-a", "--no-trunc",
		"--filter", "id="+containerID, "--format", "{{.ID}}\t{{.Status}}")
	return listError == nil && slices.Contains(strings.Split(strings.TrimSpace(output), "\n"), containerID+"\tCreated")
}

// outOfMemoryReason returns "OOMKilled" when nerdctl says the container was, else "".
func (containerRuntime *ContainerRuntime) outOfMemoryReason(ctx context.Context, containerID string) string {
	killed, inspectError := containerRuntime.inspectContainer(ctx, containerID, "{{.State.OOMKilled}}")
	if inspectError == nil && killed == "true" {
		return "OOMKilled"
	}
	return ""
}

// List returns the status of every tracked and recovered container. One that no longer exists is not running,
// one that cannot be inspected has an unknown state; a failed list of the containers fails.
func (containerRuntime *ContainerRuntime) List(ctx context.Context) ([]Status, error) {
	problems, recoveryError := containerRuntime.recoverOwnContainers(ctx)
	if recoveryError != nil {
		return nil, fmt.Errorf("list containers: %w", recoveryError)
	}
	containerRuntime.mutex.Lock()
	containerIDs := maps.Clone(containerRuntime.containerIDs)
	containerRuntime.mutex.Unlock()
	instanceIDs := slices.Sorted(maps.Keys(containerIDs))

	result := make([]Status, len(instanceIDs))
	failures := make([]error, len(instanceIDs))
	forEachBounded(len(instanceIDs), func(index int) {
		result[index], failures[index] = containerRuntime.containerStatus(ctx, instanceIDs[index], containerIDs[instanceIDs[index]])
	})
	for index, failure := range failures {
		switch {
		case failure == nil:
		case errors.Is(failure, errContainerList):
			return nil, fmt.Errorf("list containers: %w", failure)
		case errors.Is(failure, ErrNotFound):
			result[index] = Status{ID: instanceIDs[index]}
		default:
			result[index] = Status{ID: instanceIDs[index], StateUnknown: true, Error: failure.Error()}
		}
	}
	// An instance whose container may be there but is not established is listed, so that nothing acts for it.
	for _, instanceID := range slices.Sorted(maps.Keys(problems)) {
		if containerIDs[instanceID] == "" {
			result = append(result, Status{ID: instanceID, StateUnknown: true, Error: problems[instanceID].Error()})
		}
	}
	return result, nil
}
