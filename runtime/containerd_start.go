// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// containerd_start.go starts an instance's container. What an earlier container left in the network under its ID
// is released first, and what a failed start created is released again (M360 D6).
package runtime

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	containerd "github.com/containerd/containerd/v2/client"
	"github.com/containerd/containerd/v2/pkg/cio"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/types"
)

// --- Runtime interface: Phase D (lifecycle) ---

// Start creates and starts a container from the given spec via the containerd
// gRPC API, with its snapshot, log file, task and, when networkCIDR is
// configured, its own network. Idempotent — returns nil if already running.
func (containerdRuntime *ContainerdRuntime) Start(ctx context.Context, spec Spec) error {
	if _, mountError := sortedSecretMountBindings(spec.SecretMounts); mountError != nil {
		return &StartError{ID: spec.ID, Reason: mountError.Error()}
	}
	containerdRuntime.mutex.Lock()
	tracked := containerdRuntime.trackedContainers[spec.ID] != ""
	containerdRuntime.mutex.Unlock()
	if tracked {
		running, removeError := containerdRuntime.removeExitedContainer(ctx, spec.ID)
		if removeError != nil {
			return previousContainerStartError(spec.ID, removeError)
		}
		if running {
			return nil
		}
	}

	namespacedCtx := containerdRuntime.containerdContext(ctx)
	image, getImageError := containerdRuntime.creator.findImage(namespacedCtx, spec.Image)
	if getImageError != nil {
		return &StartError{ID: spec.ID, Reason: fmt.Sprintf("image not found: %s", spec.Image)}
	}
	logFilePath, logError := containerdRuntime.prepareRunLog(spec.ID)
	if logError != nil {
		return &StartError{ID: spec.ID, Reason: fmt.Sprintf("create log dir: %v", logError)}
	}
	if networkError := containerdRuntime.prepareNetwork(ctx, spec.ID); networkError != nil {
		return networkError
	}

	newContainer, netnsPath, createError := containerdRuntime.createWithNamespace(namespacedCtx, spec, image, logFilePath)
	if createError != nil {
		containerdRuntime.releaseNetworkOrLog(ctx, spec.ID)
		return createError
	}
	assignedIP, runError := containerdRuntime.connectAndRun(ctx, spec, newContainer, netnsPath, logFilePath)
	if runError != nil {
		// The container goes first: a network is never released while its container exists.
		_ = newContainer.Delete(namespacedCtx, containerd.WithSnapshotCleanup)
		containerdRuntime.releaseNetworkOrLog(ctx, spec.ID)
		return runError
	}
	containerdRuntime.trackStarted(spec, assignedIP)
	return nil
}

// prepareRunLog returns the run's log file, keeping the run before as the previous log.
func (containerdRuntime *ContainerdRuntime) prepareRunLog(instanceID string) (string, error) {
	logFilePath := instanceRunLogPath(containerdRuntime.logDirectory, instanceID)
	if mkdirError := os.MkdirAll(filepath.Dir(logFilePath), 0750); mkdirError != nil {
		return "", mkdirError
	}
	// The shim appends to the log file: keep the run before as the previous
	// log and start this run with an empty one (M234).
	if rotateError := rotateInstanceRunLog(containerdRuntime.logDirectory, instanceID); rotateError != nil {
		logging.Default().Warn("previous run log not kept", "instance", instanceID, "error", rotateError.Error())
	}
	return logFilePath, nil
}

// prepareNetwork releases what an earlier container left under the ID. When that is not possible or not
// proven, the start waits: the error is not a failure of the instance.
func (containerdRuntime *ContainerdRuntime) prepareNetwork(ctx context.Context, instanceID string) error {
	if containerdRuntime.networkCIDR == "" {
		return nil
	}
	if initError := containerdRuntime.ensureCNIInitialized(); initError != nil {
		return &StartError{ID: instanceID, Reason: fmt.Sprintf("CNI init: %v", initError)}
	}
	if releaseError := containerdRuntime.releaseNetwork(ctx, instanceID); releaseError != nil {
		return networkWaitError(instanceID, releaseError)
	}
	return nil
}

// networkWaitError is the start that waits for its network.
func networkWaitError(instanceID string, cause error) *StartError {
	return &StartError{ID: instanceID, Reason: cause.Error(), PreviousContainer: PreviousNetworkNotReleased}
}

// releaseNetworkOrLog releases the instance's network; a failure is logged and tried again by the sweep.
func (containerdRuntime *ContainerdRuntime) releaseNetworkOrLog(ctx context.Context, instanceID string) {
	if releaseError := containerdRuntime.releaseNetwork(ctx, instanceID); releaseError != nil {
		logging.Default().Warn("the network is not released", "instance", instanceID, "error", releaseError.Error())
	}
}

// createWithNamespace writes the network record, creates the namespace and then the container, holding the
// network lock shared so that no release judges the steps between (D1, D7). The path is "" without a network.
func (containerdRuntime *ContainerdRuntime) createWithNamespace(namespacedCtx context.Context, spec Spec,
	image containerd.Image, logFilePath string) (containerd.Container, string, error) {
	netnsPath := ""
	if containerdRuntime.networkCIDR != "" {
		lockContext, cancelLock := context.WithTimeout(namespacedCtx, containerdRuntime.releaseTimeout)
		defer cancelLock()
		unlock, lockError := lockNetwork(lockContext, containerdRuntime.host.lockDirectory, false)
		if lockError != nil {
			return nil, "", networkWaitError(spec.ID, lockError)
		}
		defer unlock()
		if recordError := containerdRuntime.writeNetworkRecord(spec.ID); recordError != nil {
			return nil, "", &StartError{ID: spec.ID, Reason: recordError.Error()}
		}
		netnsPath = containerdRuntime.namespacePath(spec.ID)
		if netnsError := containerdRuntime.host.createNamespace(netnsPath); netnsError != nil {
			return nil, "", &StartError{ID: spec.ID, Reason: fmt.Sprintf("create netns: %v", netnsError)}
		}
	}
	newContainer, createError := containerdRuntime.creator.createContainer(namespacedCtx, spec, image, netnsPath, logFilePath)
	if createError != nil {
		return nil, "", &StartError{ID: spec.ID, Reason: fmt.Sprintf("create container: %v", createError)}
	}
	return newContainer, netnsPath, nil
}

// connectAndRun sets up the container's network and starts its task, returning the address. After an error no
// task is left.
func (containerdRuntime *ContainerdRuntime) connectAndRun(ctx context.Context, spec Spec, newContainer containerd.Container,
	netnsPath string, logFilePath string) (string, error) {
	namespacedCtx := containerdRuntime.containerdContext(ctx)
	assignedIP := ""
	if netnsPath != "" {
		cniResult, setupError := containerdRuntime.cniNetwork.Setup(ctx, spec.ID, netnsPath)
		if setupError != nil {
			return "", &StartError{ID: spec.ID, Reason: fmt.Sprintf("CNI setup: %v", setupError)}
		}
		assignedIP = extractIPFromCNIResult(cniResult)
		containerdRuntime.writeAssignedHosts(spec, assignedIP)
	}

	task, taskError := newContainer.NewTask(namespacedCtx, cio.LogFile(logFilePath))
	if taskError != nil {
		return "", newContainerdTaskStartError(spec.ID, containerdTaskPhaseCreate, taskError)
	}
	if startError := task.Start(namespacedCtx); startError != nil {
		_, _ = task.Delete(namespacedCtx)
		return "", newContainerdTaskStartError(spec.ID, containerdTaskPhaseStart, startError)
	}
	return assignedIP, nil
}

// writeAssignedHosts rewrites the container's hosts file when CNI gave another address than the spec names.
func (containerdRuntime *ContainerdRuntime) writeAssignedHosts(spec Spec, assignedIP string) {
	if spec.ServiceName == "" || assignedIP == "" || assignedIP == spec.IP {
		return
	}
	hostsContent := generateHostsFile(types.ContainerHostname(spec.ServiceName, spec.ID), assignedIP)
	hostsHostPath := filepath.Join(containerdRuntime.logDirectory, spec.ID, "config", "hosts")
	_ = os.WriteFile(hostsHostPath, []byte(hostsContent), 0644) // #nosec G306
}

// trackStarted records the started container, its address and its port mappings.
func (containerdRuntime *ContainerdRuntime) trackStarted(spec Spec, assignedIP string) {
	containerdRuntime.mutex.Lock()
	defer containerdRuntime.mutex.Unlock()
	containerdRuntime.trackedContainers[spec.ID] = buildContainerName(spec.ServiceName, spec.ID)
	if assignedIP != "" {
		containerdRuntime.containerAddresses[spec.ID] = assignedIP
	}
	portMappings := make(map[int]int, len(spec.Ports))
	for _, containerPort := range spec.Ports {
		portMappings[containerPort] = containerPort
	}
	if len(portMappings) > 0 {
		containerdRuntime.instanceHostPorts[spec.ID] = portMappings
	}
}
