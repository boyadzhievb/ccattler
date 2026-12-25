// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// container_stop.go holds what the nerdctl runtime says about existing containers: confirmed stops, status
// and mount reports (M358). A failed nerdctl call never counts as "the container is gone".
package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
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
		return "", fmt.Errorf("nerdctl %s: %w: %s", args[0], runError, strings.TrimSpace(errorOutput.String()))
	}
	return output.String(), nil
}

// listContainerNames returns the names of all containers, running or not.
func (containerRuntime *ContainerRuntime) listContainerNames(ctx context.Context) ([]string, error) {
	listContext, cancelList := context.WithTimeout(ctx, nerdctlCommandTimeout)
	defer cancelList()
	output, listError := containerRuntime.runNerdctl(listContext, "ps", "-a", "--format", "{{.Names}}")
	if listError != nil {
		return nil, listError
	}
	return strings.Fields(output), nil
}

// containerExists asks for the list of containers; false is nerdctl's own answer that there is none.
func (containerRuntime *ContainerRuntime) containerExists(ctx context.Context, containerName string) (bool, error) {
	names, listError := containerRuntime.listContainerNames(ctx)
	if listError != nil {
		return false, listError
	}
	return slices.Contains(names, containerName), nil
}

// inspectContainer returns the inspect output of one container, or ErrNotFound when nerdctl lists none.
func (containerRuntime *ContainerRuntime) inspectContainer(ctx context.Context, containerName string, format string) (string, error) {
	inspectContext, cancelInspect := context.WithTimeout(ctx, nerdctlCommandTimeout)
	defer cancelInspect()
	output, inspectError := containerRuntime.runNerdctl(inspectContext, "inspect", "--format", format, containerName)
	if inspectError == nil {
		return strings.TrimSpace(output), nil
	}
	exists, listError := containerRuntime.containerExists(ctx, containerName)
	if listError != nil {
		return "", errors.Join(inspectError, listError)
	}
	if !exists {
		return "", ErrNotFound
	}
	return "", inspectError
}

// removeContainerConfirmed stops and removes a container and then asks whether it is gone: only that answer
// makes it a success. The errors of stop and rm are reported when it is still there.
func (containerRuntime *ContainerRuntime) removeContainerConfirmed(ctx context.Context, containerName string,
	stopTimeout time.Duration) error {
	stopError := containerRuntime.runRemovalStep(ctx, stopTimeout, "stop", "-t", strconv.Itoa(int(stopTimeout.Seconds())), containerName)
	removeError := containerRuntime.runRemovalStep(ctx, stopTimeout, "rm", "-f", containerName)
	failure := containerRuntime.confirmRemoval(ctx, containerName, stopError, removeError)
	// nerdctl's errors do not say whether a signal was sent: only commands that never ran are no attempt.
	if errors.Is(stopError, errNerdctlNotRun) && errors.Is(removeError, errNerdctlNotRun) {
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
func (containerRuntime *ContainerRuntime) confirmRemoval(ctx context.Context, containerName string,
	stopError error, removeError error) error {
	exists, listError := containerRuntime.containerExists(ctx, containerName)
	if listError != nil {
		return fmt.Errorf("confirm the removal of %s: %w", containerName, errors.Join(listError, stopError, removeError))
	}
	if exists {
		return fmt.Errorf("container %s still exists after its removal: %w", containerName,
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
	containerRuntime.mutex.Lock()
	containerName := containerRuntime.resolveContainerName(instanceID)
	containerRuntime.mutex.Unlock()
	if removeError := containerRuntime.removeContainerConfirmed(ctx, containerName, gracePeriod); removeError != nil {
		return removeError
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
	delete(containerRuntime.trackedContainers, instanceID)
	delete(containerRuntime.containerNames, instanceID)
	delete(containerRuntime.instanceHostPorts, instanceID)
}

// removeExitedContainer removes a tracked container that does not run, so Start can create a fresh one. It
// returns true when the container runs. Without a confirmed removal no other container starts.
func (containerRuntime *ContainerRuntime) removeExitedContainer(ctx context.Context, instanceID string) (bool, error) {
	containerRuntime.mutex.Lock()
	defer containerRuntime.mutex.Unlock()
	if !containerRuntime.trackedContainers[instanceID] {
		return false, nil
	}
	containerName := containerRuntime.resolveContainerName(instanceID)
	state, inspectError := containerRuntime.inspectContainer(ctx, containerName, "{{.State.Running}}")
	switch {
	case errors.Is(inspectError, ErrNotFound):
	case inspectError != nil:
		return false, fmt.Errorf("look up the previous container: %w", inspectError)
	case state == "true":
		return true, nil
	default:
		if removeError := containerRuntime.removeContainerConfirmed(ctx, containerName, nerdctlStopTimeout); removeError != nil {
			return false, fmt.Errorf("remove the previous container: %w", removeError)
		}
	}
	containerRuntime.forgetLocked(instanceID)
	return false, nil
}

// adoptOrRemoveExistingContainer handles a container left over from a previous agent run: a running one is
// adopted (true), a stopped one removed. An unanswered question or removal is an error. Mutex held.
func (containerRuntime *ContainerRuntime) adoptOrRemoveExistingContainer(ctx context.Context, instanceID string,
	containerName string) (bool, error) {
	state, inspectError := containerRuntime.inspectContainer(ctx, containerName, "{{.State.Running}}")
	switch {
	case errors.Is(inspectError, ErrNotFound):
		return false, nil
	case inspectError != nil:
		return false, fmt.Errorf("look up container %s: %w", containerName, inspectError)
	case state == "true":
		logging.Default().Info("adopting running container from previous agent run", "instance", instanceID, "container", containerName)
		containerRuntime.trackedContainers[instanceID] = true
		containerRuntime.containerNames[instanceID] = containerName
		return true, nil
	}
	if removeError := containerRuntime.removeContainerConfirmed(ctx, containerName, nerdctlStopTimeout); removeError != nil {
		return false, fmt.Errorf("remove the previous container: %w", removeError)
	}
	return false, nil
}

// Status returns the current state of the workload's container from `nerdctl inspect`. ErrNotFound only when
// nerdctl lists no such container; a question it cannot answer is another error.
func (containerRuntime *ContainerRuntime) Status(ctx context.Context, id string) (Status, error) {
	containerRuntime.mutex.Lock()
	defer containerRuntime.mutex.Unlock()

	containerName := containerRuntime.resolveContainerName(id)
	rawOutput, inspectError := containerRuntime.inspectContainer(ctx, containerName,
		"{{.State.Running}}|{{.NetworkSettings.IPAddress}}|{{.State.ExitCode}}")
	if inspectError != nil {
		return Status{}, inspectError
	}
	outputParts := strings.SplitN(rawOutput, "|", 3)
	if len(outputParts) < 2 {
		return Status{}, fmt.Errorf("unexpected nerdctl inspect output for %s: %q", id, rawOutput)
	}
	status := Status{ID: id, Running: outputParts[0] == "true", IP: outputParts[1]}
	if len(outputParts) > 2 {
		if exitCode, parseError := strconv.Atoi(outputParts[2]); parseError == nil {
			status.ExitCode = exitCode
		}
	}
	if !status.Running && status.ExitCode != 0 {
		status.Error = containerRuntime.outOfMemoryReason(ctx, containerName)
	}
	return status, nil
}

// outOfMemoryReason returns "OOMKilled" when nerdctl says the container was, else "".
func (containerRuntime *ContainerRuntime) outOfMemoryReason(ctx context.Context, containerName string) string {
	killed, inspectError := containerRuntime.inspectContainer(ctx, containerName, "{{.State.OOMKilled}}")
	if inspectError == nil && killed == "true" {
		return "OOMKilled"
	}
	return ""
}

// List returns the status of every tracked container. One that no longer exists is listed as not running;
// an unanswered question fails the list.
func (containerRuntime *ContainerRuntime) List(ctx context.Context) ([]Status, error) {
	if discoveryError := containerRuntime.trackEarlierContainers(ctx); discoveryError != nil {
		return nil, fmt.Errorf("list containers: %w", discoveryError)
	}
	containerRuntime.mutex.Lock()
	ids := make([]string, 0, len(containerRuntime.trackedContainers))
	for id := range containerRuntime.trackedContainers {
		ids = append(ids, id)
	}
	containerRuntime.mutex.Unlock()
	slices.Sort(ids)

	var result []Status
	for _, id := range ids {
		status, statusError := containerRuntime.Status(ctx, id)
		if errors.Is(statusError, ErrNotFound) {
			status = Status{ID: id}
		} else if statusError != nil {
			return nil, fmt.Errorf("list containers: %w", statusError)
		}
		result = append(result, status)
	}
	return result, nil
}

// SetServiceNameLookup sets how the service of an instance is read.
func (containerRuntime *ContainerRuntime) SetServiceNameLookup(lookup func(ctx context.Context, instanceID string) string) {
	containerRuntime.serviceNameLookup = lookup
}

// earlierContainerFormat prints a container's name, instance label and service label.
const earlierContainerFormat = "{{.Names}}\t{{.Label \"" + containerLabelInstanceID + "\"}}\t{{.Label \"" +
	containerLabelServiceName + "\"}}"

// trackEarlierContainers takes up the containers an earlier agent process started, with one list call (M358).
func (containerRuntime *ContainerRuntime) trackEarlierContainers(ctx context.Context) error {
	listContext, cancelList := context.WithTimeout(ctx, nerdctlCommandTimeout)
	defer cancelList()
	output, listError := containerRuntime.runNerdctl(listContext, "ps", "-a",
		"--filter", "label="+containerLabelInstanceID, "--format", earlierContainerFormat)
	if listError != nil {
		return listError
	}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Split(strings.TrimSpace(line), "\t")
		if len(fields) < 2 || fields[1] == "" {
			continue
		}
		containerName, instanceID, labelledService := fields[0], fields[1], ""
		if len(fields) > 2 {
			labelledService = fields[2]
		}
		containerRuntime.mutex.Lock()
		_, tracked := containerRuntime.trackedContainers[instanceID]
		containerRuntime.mutex.Unlock()
		if tracked || !containerRuntime.isMainContainer(ctx, containerName, instanceID, labelledService) {
			continue
		}
		containerRuntime.mutex.Lock()
		containerRuntime.trackedContainers[instanceID] = true
		containerRuntime.containerNames[instanceID] = containerName
		containerRuntime.mutex.Unlock()
	}
	return nil
}

// isMainContainer reports whether the name is exactly the one this runtime gives the instance's main container,
// with the service from the container's label or from the store. Any other container is none of the agent's.
func (containerRuntime *ContainerRuntime) isMainContainer(ctx context.Context, containerName string, instanceID string,
	labelledService string) bool {
	if containerName == buildContainerName("", instanceID) || containerName == buildContainerName(labelledService, instanceID) {
		return true
	}
	return containerRuntime.serviceNameLookup != nil &&
		containerName == buildContainerName(containerRuntime.serviceNameLookup(ctx, instanceID), instanceID)
}

// nerdctlInspection is the part of `nerdctl inspect` output a mount report reads.
type nerdctlInspection struct {
	State *struct {
		Status string // Status is "exited" for a container whose process has ended.
	} // State is the process state.
	Config *struct {
		Labels map[string]string // Labels are the container's labels.
	} // Config carries the labels.
	Mounts json.RawMessage // Mounts lists the container's mounts; null means none, absent means not told.
}

// nerdctlMount is one entry of an inspection's mounts.
type nerdctlMount struct {
	Source string // Source is the mounted host path.
}

// nerdctlExitedStatus is the inspect state of a container whose process has ended.
const nerdctlExitedStatus = "exited"

// ContainerMounts reports every container nerdctl lists with the host paths it mounts (M358 D1). A failed
// or incomplete read is an error, never a shorter list.
func (containerRuntime *ContainerRuntime) ContainerMounts(ctx context.Context) ([]ContainerMounts, error) {
	names, listError := containerRuntime.listContainerNames(ctx)
	if listError != nil {
		return nil, listError
	}
	var reports []ContainerMounts
	for _, containerName := range names {
		output, inspectError := containerRuntime.inspectContainer(ctx, containerName, "{{json .}}")
		if errors.Is(inspectError, ErrNotFound) {
			continue // removed since the list
		}
		if inspectError != nil {
			return nil, fmt.Errorf("read mounts of container %s: %w", containerName, inspectError)
		}
		report, parseError := parseContainerMounts(containerName, output)
		if parseError != nil {
			return nil, parseError
		}
		if report.InstanceID != "" && !containerRuntime.isMainContainer(ctx, containerName, report.InstanceID, report.serviceName) {
			report.InstanceID = "" // a copied label: the container is named by its own name
		}
		reports = append(reports, report)
	}
	sortContainerMounts(reports)
	return reports, nil
}

// parseContainerMounts reads one container's inspect JSON.
func parseContainerMounts(containerName string, output string) (ContainerMounts, error) {
	var inspection nerdctlInspection
	if decodeError := json.Unmarshal([]byte(output), &inspection); decodeError != nil {
		return ContainerMounts{}, fmt.Errorf("decode inspect of %s: %w", containerName, decodeError)
	}
	if inspection.State == nil || len(inspection.Mounts) == 0 {
		return ContainerMounts{}, fmt.Errorf("inspect of %s names no state or no mounts", containerName)
	}
	report := ContainerMounts{ContainerName: containerName, ProcessGone: inspection.State.Status == nerdctlExitedStatus}
	if inspection.Config != nil {
		report.InstanceID = inspection.Config.Labels[containerLabelInstanceID]
		report.serviceName = inspection.Config.Labels[containerLabelServiceName]
	}
	var mounts []nerdctlMount
	if decodeError := json.Unmarshal(inspection.Mounts, &mounts); decodeError != nil {
		return ContainerMounts{}, fmt.Errorf("decode mounts of %s: %w", containerName, decodeError)
	}
	for _, mount := range mounts {
		if mount.Source != "" {
			report.HostPaths = append(report.HostPaths, mount.Source)
		}
	}
	slices.Sort(report.HostPaths)
	return report, nil
}
