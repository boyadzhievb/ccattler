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
	"strings"

	"github.com/boyadzhievb/ccattler/logging"
)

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
// untracked instance use it. It returns, per instance, why a container that may be its own is not taken up.
func (containerRuntime *ContainerRuntime) recoverOwnContainers(ctx context.Context) (map[string]error, error) {
	ownerID := containerRuntime.claimedOwner()
	if ownerID == "" {
		return nil, nil
	}
	listed, listError := containerRuntime.listContainers(ctx, "", "label="+containerLabelOwner+"="+ownerID)
	if listError != nil {
		return nil, listError
	}
	containerRuntime.reportUnownedContainers(ctx, listed)
	tracked := containerRuntime.trackedByContainer()
	listed = slices.DeleteFunc(listed, func(container listedNerdctlContainer) bool { return tracked[container.id] != "" })
	listed, inspected, failures := containerRuntime.inspectAll(ctx, listed)
	candidates := make(map[string][]string)
	var unreadable []listedNerdctlContainer
	for index, container := range listed {
		if failures[index] != nil {
			unreadable = append(unreadable, container)
		} else if instanceID, isOwn := ownInstance(inspected[index], ownerID); isOwn && inspected[index].ID == container.id {
			candidates[instanceID] = append(candidates[instanceID], container.id)
		}
	}
	problems := containerRuntime.trackRecovered(candidates)
	for _, container := range unreadable {
		if InstanceIDPattern.MatchString(container.instanceID) {
			problems[container.instanceID] = fmt.Errorf("cannot read container %s, which may be the one of %s",
				container.displayName(), container.instanceID)
		}
	}
	return problems, nil
}

// trackRecovered tracks every instance with exactly one candidate; several claimants are not recovered.
func (containerRuntime *ContainerRuntime) trackRecovered(candidates map[string][]string) map[string]error {
	containerRuntime.mutex.Lock()
	defer containerRuntime.mutex.Unlock()
	problems := make(map[string]error)
	for _, instanceID := range slices.Sorted(maps.Keys(candidates)) {
		containerIDs := slices.Sorted(slices.Values(candidates[instanceID]))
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
	labelled, listError := containerRuntime.listContainers(ctx, "", "label="+containerLabelInstanceID)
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
	problems, recoveryError := containerRuntime.recoverOwnContainers(ctx)
	if recoveryError != nil {
		return "", fmt.Errorf("look up the container of %s: %w", instanceID, recoveryError)
	}
	if containerID := containerRuntime.trackedContainer(instanceID); containerID != "" {
		return containerID, nil
	}
	if problem := problems[instanceID]; problem != nil {
		return "", problem
	}
	return "", ErrNotFound
}
