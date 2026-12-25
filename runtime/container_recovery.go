// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// container_recovery.go takes up the containers an earlier process of this agent started. Only a container
// whose owner label, instance label, name and ID all agree is recovered; any other is never acted on (M358).
package runtime

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/boyadzhievb/ccattler/logging"
)

// minimumRecoveryVersion is the first nerdctl whose images cannot set nerdctl's own labels, such as the name.
var minimumRecoveryVersion = [3]int{2, 4, 0}

// unrecoveredContainers is why a look-up could not take up containers that may be some instance's.
type unrecoveredContainers struct {
	problems   map[string]error // problems maps an instance to why its container is not recovered.
	unreadable []string         // unreadable names the containers of this owner that cannot be inspected.
}

// of returns why the instance's container may exist although none was recovered, nil when it does not.
func (unrecovered unrecoveredContainers) of(instanceID string) error {
	if problem := unrecovered.problems[instanceID]; problem != nil {
		return problem
	}
	for _, name := range unrecovered.unreadable {
		if strings.HasSuffix(name, "-"+instanceID) {
			return fmt.Errorf("cannot read container %s, which may be the one of %s", name, instanceID)
		}
	}
	return nil
}

// versionAtLeast reports whether a nerdctl version such as "v2.4.5" is minimum or newer. A pre-release of the
// minimum is older; what cannot be read is too old.
func versionAtLeast(version string, minimum [3]int) bool {
	core, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(version), "v"), "+")
	core, _, preRelease := strings.Cut(core, "-")
	parts := strings.Split(core, ".")
	if len(parts) != len(minimum) {
		return false
	}
	var numbers [3]int
	for index, part := range parts {
		number, parseError := strconv.Atoi(part)
		if parseError != nil {
			return false
		}
		numbers[index] = number
	}
	order := slices.Compare(numbers[:], minimum[:])
	return order > 0 || (order == 0 && !preRelease)
}

// canRecover reports whether the installed nerdctl is new enough for recovery; asked once per process.
func (containerRuntime *ContainerRuntime) canRecover(ctx context.Context) (bool, error) {
	containerRuntime.mutex.Lock()
	known := containerRuntime.recoverySupported
	containerRuntime.mutex.Unlock()
	if known != nil {
		return *known, nil
	}
	versionContext, cancelVersion := context.WithTimeout(ctx, nerdctlCommandTimeout)
	defer cancelVersion()
	version, versionError := containerRuntime.runNerdctl(versionContext, "version", "--format", "{{.Client.Version}}")
	if versionError != nil {
		return false, fmt.Errorf("read the nerdctl version: %w", versionError)
	}
	supported := versionAtLeast(version, minimumRecoveryVersion)
	if !supported {
		logging.Default().Warn("nerdctl older than 2.4.0: containers of an earlier agent process are not taken up",
			"version", strings.TrimSpace(version))
	}
	containerRuntime.mutex.Lock()
	containerRuntime.recoverySupported = &supported
	containerRuntime.mutex.Unlock()
	return supported, nil
}

// trackedByContainer returns the tracked instances by their container ID.
func (containerRuntime *ContainerRuntime) trackedByContainer() map[string]string {
	containerRuntime.mutex.Lock()
	defer containerRuntime.mutex.Unlock()
	instances := make(map[string]string, len(containerRuntime.containerIDs))
	for instanceID, containerID := range containerRuntime.containerIDs {
		instances[containerID] = instanceID
	}
	return instances
}

// trackedContainer returns the instance's container ID, "" when it is not tracked.
func (containerRuntime *ContainerRuntime) trackedContainer(instanceID string) string {
	containerRuntime.mutex.Lock()
	defer containerRuntime.mutex.Unlock()
	return containerRuntime.containerIDs[instanceID]
}

// ownInstance returns the instance whose main container this is, false unless the whole identity agrees: the
// owner label, a well-formed instance ID and the name this runtime gives that instance's container.
func ownInstance(inspected nativeContainer, ownerID string) (string, bool) {
	instanceID := inspected.Labels[containerLabelInstanceID]
	if inspected.Labels[containerLabelOwner] != ownerID || !fullContainerIDPattern.MatchString(inspected.ID) ||
		!InstanceIDPattern.MatchString(instanceID) {
		return "", false
	}
	return instanceID, inspected.Labels["nerdctl/name"] == buildContainerName(inspected.Labels[containerLabelServiceName], instanceID)
}

// recoverOwnContainers takes up the untracked containers of this owner; List, Start and the look-up of an
// untracked instance use it. An old nerdctl takes up nothing: each own container is then a problem.
func (containerRuntime *ContainerRuntime) recoverOwnContainers(ctx context.Context) (unrecoveredContainers, error) {
	var unrecovered unrecoveredContainers
	ownerID := containerRuntime.claimedOwner()
	if ownerID == "" {
		return unrecovered, nil
	}
	supported, versionError := containerRuntime.canRecover(ctx)
	if versionError != nil {
		return unrecovered, versionError
	}
	listed, listError := containerRuntime.listContainers(ctx, "label="+containerLabelOwner+"="+ownerID)
	if listError != nil {
		return unrecovered, listError
	}
	containerRuntime.reportUnownedContainers(ctx, listed)
	tracked := containerRuntime.trackedByContainer()
	listed = slices.DeleteFunc(listed, func(container listedNerdctlContainer) bool { return tracked[container.id] != "" })
	listed, inspected, failures := containerRuntime.inspectAll(ctx, listed)
	candidates := make(map[string][]string)
	for index, container := range listed {
		if failures[index] != nil {
			unrecovered.unreadable = append(unrecovered.unreadable, container.name)
		} else if instanceID, isOwn := ownInstance(inspected[index], ownerID); isOwn && inspected[index].ID == container.id {
			candidates[instanceID] = append(candidates[instanceID], container.id)
		}
	}
	if supported {
		unrecovered.problems = containerRuntime.trackRecovered(candidates)
	} else {
		unrecovered.problems = tooOldToRecover(candidates, listed)
	}
	return unrecovered, nil
}

// tooOldToRecover names, per instance, the own containers that an old nerdctl cannot take up.
func tooOldToRecover(candidates map[string][]string, listed []listedNerdctlContainer) map[string]error {
	names := make(map[string]string, len(listed))
	for _, container := range listed {
		names[container.id] = container.displayName()
	}
	problems := make(map[string]error, len(candidates))
	for instanceID, containerIDs := range candidates {
		found := make([]string, 0, len(containerIDs))
		for _, containerID := range containerIDs {
			found = append(found, names[containerID])
		}
		slices.Sort(found)
		problems[instanceID] = fmt.Errorf("nerdctl older than 2.4.0 cannot take up container %s, "+
			"remove it or upgrade nerdctl", strings.Join(found, ", "))
	}
	return problems
}

// trackRecovered tracks every instance with exactly one candidate; several claimants are not recovered.
func (containerRuntime *ContainerRuntime) trackRecovered(candidates map[string][]string) map[string]error {
	containerRuntime.mutex.Lock()
	defer containerRuntime.mutex.Unlock()
	problems := make(map[string]error)
	for _, instanceID := range slices.Sorted(maps.Keys(candidates)) {
		containerIDs := candidates[instanceID]
		switch {
		case containerRuntime.containerIDs[instanceID] != "":
		case len(containerIDs) > 1:
			problems[instanceID] = fmt.Errorf("%d containers claim instance %s: %s",
				len(containerIDs), instanceID, strings.Join(containerIDs, ", "))
			logging.Default().Warn("none of the containers is taken up", "error", problems[instanceID].Error())
		default:
			logging.Default().Info("taking up a container of an earlier agent process",
				"instance", instanceID, "container", containerIDs[0])
			containerRuntime.containerIDs[instanceID] = containerIDs[0]
		}
	}
	return problems
}

// reportUnownedContainers logs, once per process, every container with an instance label that is not this
// owner's: it is left alone, and its mounts keep their volumes claimed.
func (containerRuntime *ContainerRuntime) reportUnownedContainers(ctx context.Context, owned []listedNerdctlContainer) {
	containerRuntime.mutex.Lock()
	reported := containerRuntime.unownedReported
	containerRuntime.mutex.Unlock()
	if reported {
		return
	}
	labelled, listError := containerRuntime.listContainers(ctx, "label="+containerLabelInstanceID)
	if listError != nil {
		return // the next look-up tries again
	}
	isOwned := make(map[string]bool, len(owned))
	for _, container := range owned {
		isOwned[container.id] = true
	}
	for _, container := range labelled {
		if !isOwned[container.id] {
			logging.Default().Warn("container is not this agent's (of an earlier version or another agent), it is left alone",
				"container", container.displayName(), "id", container.id)
		}
	}
	containerRuntime.mutex.Lock()
	containerRuntime.unownedReported = true
	containerRuntime.mutex.Unlock()
}

// containerID returns the container to act on for the instance: the tracked one, else a recovered one.
// ErrNotFound means this agent has none; another error that it cannot tell.
func (containerRuntime *ContainerRuntime) containerID(ctx context.Context, instanceID string) (string, error) {
	if containerID := containerRuntime.trackedContainer(instanceID); containerID != "" {
		return containerID, nil
	}
	unrecovered, recoveryError := containerRuntime.recoverOwnContainers(ctx)
	if recoveryError != nil {
		return "", fmt.Errorf("look up the container of %s: %w", instanceID, recoveryError)
	}
	if containerID := containerRuntime.trackedContainer(instanceID); containerID != "" {
		return containerID, nil
	}
	if problem := unrecovered.of(instanceID); problem != nil {
		return "", problem
	}
	return "", ErrNotFound
}
