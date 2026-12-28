// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// containerd_start.go starts an instance's container. What an earlier container left under its ID is removed
// first, and what a failed start created is released again (M360 D6). A stop of the agent limits a start and
// does not cancel it (M374 D1).
package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	containerd "github.com/containerd/containerd/v2/client"
	"github.com/containerd/containerd/v2/pkg/cio"
	"github.com/containerd/errdefs"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/types"
)

// startSettleTimeout is how long a start under way goes on after the agent was asked to stop.
const startSettleTimeout = 5 * time.Second

// stopStartWaitTimeout is how long a stop waits for a start of the same instance that is under way.
const stopStartWaitTimeout = 10 * time.Second

// stoppedStartReason is why a start ends because the agent was asked to stop.
const stoppedStartReason = "the agent is stopping: the workload was not started"

// --- Runtime interface: Phase D (lifecycle) ---

// Start creates and starts a container from the given spec via the containerd
// gRPC API, with its snapshot, log file, task and, when networkCIDR is
// configured, its own network. Idempotent — returns nil if already running.
func (containerdRuntime *ContainerdRuntime) Start(ctx context.Context, spec Spec) error {
	if _, mountError := sortedSecretMountBindings(spec.SecretMounts); mountError != nil {
		return &StartError{ID: spec.ID, Reason: mountError.Error()}
	}
	if containerdRuntime.isUnsettled(spec.ID) {
		return containerdRuntime.startWaitError(spec.ID, ErrStartNotSettled)
	}
	if ctx.Err() != nil {
		return stoppedStartError(spec.ID)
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
	// Before the run log: a start that waits keeps the previous run's log.
	if leftoverError := containerdRuntime.clearBeforeStart(ctx, spec); leftoverError != nil {
		return leftoverError
	}
	if networkError := containerdRuntime.prepareNetwork(ctx, spec.ID); networkError != nil {
		return networkError
	}
	logFilePath, logError := containerdRuntime.prepareRunLog(spec.ID)
	if logError != nil {
		return &StartError{ID: spec.ID, Reason: fmt.Sprintf("create log dir: %v", logError)}
	}
	return containerdRuntime.startMarked(ctx, spec, image, logFilePath)
}

// launchedContainer is what the steps of one start made.
type launchedContainer struct {
	container      containerd.Container // container is the created one, nil without.
	address        string               // address is the one the network gave it.
	allocationTime time.Duration        // allocationTime is what a failed address allocation took, 0 without one.
	// ownSnapshot says that this start asked for the container and found no snapshot already under its key.
	ownSnapshot bool
}

// startMarked marks the container as not started, under the shared start lock, and creates and starts it. A
// start that does not settle after a stop keeps the lock and everything it made (M374 D1, D2).
func (containerdRuntime *ContainerdRuntime) startMarked(ctx context.Context, spec Spec, image containerd.Image,
	logFilePath string) error {
	mark, markError := newStartMark(spec)
	if markError != nil {
		return &StartError{ID: spec.ID, Reason: markError.Error()}
	}
	spec.startAttempt = mark.Attempt
	unlock, lockError := containerdRuntime.lockForStart(ctx, spec.ID)
	if lockError != nil {
		return containerdRuntime.startWaitError(spec.ID, lockError)
	}
	keepLock := false
	defer func() {
		if !keepLock {
			unlock()
		}
	}()
	if writeError := containerdRuntime.writeStartMark(mark); writeError != nil {
		return containerdRuntime.startWaitError(spec.ID, writeError)
	}
	settling, endSettling := outliveStop(ctx, containerdRuntime.startSettleLimit)
	defer endSettling()
	launched, startError := containerdRuntime.launch(ctx, settling, spec, image, logFilePath)
	if startError == nil {
		containerdRuntime.trackStarted(spec, launched.address)
		return nil
	}
	if ctx.Err() != nil && settling.Err() != nil {
		keepLock = true
		containerdRuntime.leaveUnsettled(spec.ID, unlock)
		return startError
	}
	containerdRuntime.discardFailedStart(ctx, spec.ID, mark.ContainerName, launched)
	return startError
}

// lockForStart takes the instance's lock alone, so that no stop of it removes anything until the start has
// settled, and then the start lock that every start shares (M374 D1, D2).
func (containerdRuntime *ContainerdRuntime) lockForStart(ctx context.Context, instanceID string) (func(), error) {
	lockContext, cancelLock := context.WithTimeout(ctx, containerdRuntime.releaseTimeout)
	defer cancelLock()
	directory := containerdRuntime.host.lockDirectory
	unlockInstance, lockError := containerdRuntime.host.lockStart(lockContext, directory, instanceLockPrefix+instanceID, true)
	if lockError != nil {
		return nil, lockError
	}
	unlockStart, lockError := containerdRuntime.host.lockStart(lockContext, directory, startLockFile, false)
	if lockError != nil {
		unlockInstance()
		return nil, lockError
	}
	return func() {
		unlockStart()
		unlockInstance()
	}, nil
}

// stoppedStartError is the start that ends without its workload because the agent was asked to stop.
func stoppedStartError(instanceID string) *StartError {
	return &StartError{ID: instanceID, Reason: stoppedStartReason}
}

// outliveStop returns a context that ends only limit after ctx has ended, and never without that.
func outliveStop(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	settling, cancel := context.WithCancel(context.WithoutCancel(ctx))
	unwatch := context.AfterFunc(ctx, func() {
		limitTimer := time.NewTimer(limit)
		defer limitTimer.Stop()
		select {
		case <-limitTimer.C:
			cancel()
		case <-settling.Done():
		}
	})
	return settling, func() {
		unwatch()
		cancel()
	}
}

// leaveUnsettled remembers a start that did not end in time: nothing of it is removed by this process, and its
// lock is held until the process ends.
func (containerdRuntime *ContainerdRuntime) leaveUnsettled(instanceID string, unlock func()) {
	containerdRuntime.mutex.Lock()
	defer containerdRuntime.mutex.Unlock()
	if containerdRuntime.unsettledStarts == nil {
		containerdRuntime.unsettledStarts = make(map[string]func())
	}
	containerdRuntime.unsettledStarts[instanceID] = unlock
	if containerdRuntime.startGivenUp != nil {
		close(containerdRuntime.startGivenUp) // the stops that wait for it
		containerdRuntime.startGivenUp = nil
	}
	logging.Default().Warn("the start did not end after the stop, nothing of it is removed; the next agent deals with it",
		"instance", instanceID, "limit", containerdRuntime.startSettleLimit.String())
}

// watchUnsettled reports whether a start of the instance did not end, and returns what is closed when a start
// is given up; both from one reading, so that none goes unnoticed.
func (containerdRuntime *ContainerdRuntime) watchUnsettled(instanceID string) (<-chan struct{}, bool) {
	containerdRuntime.mutex.Lock()
	defer containerdRuntime.mutex.Unlock()
	if containerdRuntime.startGivenUp == nil {
		containerdRuntime.startGivenUp = make(chan struct{})
	}
	return containerdRuntime.startGivenUp, containerdRuntime.unsettledStarts[instanceID] != nil
}

// cancelWhenUnsettled cancels the wait as soon as a start of the instance is given up; it ends with the wait.
func (containerdRuntime *ContainerdRuntime) cancelWhenUnsettled(waitContext context.Context,
	cancelWait context.CancelFunc, instanceID string) {
	for {
		givenUp, unsettled := containerdRuntime.watchUnsettled(instanceID)
		if unsettled {
			cancelWait()
			return
		}
		select {
		case <-givenUp:
		case <-waitContext.Done():
			return
		}
	}
}

// isUnsettled reports whether a start of the instance did not end.
func (containerdRuntime *ContainerdRuntime) isUnsettled(instanceID string) bool {
	containerdRuntime.mutex.Lock()
	defer containerdRuntime.mutex.Unlock()
	return containerdRuntime.unsettledStarts[instanceID] != nil
}

// launch creates the container with its network and starts its workload, within settling. ctx says whether
// the agent was asked to stop: then no further step is begun.
func (containerdRuntime *ContainerdRuntime) launch(ctx context.Context, settling context.Context, spec Spec,
	image containerd.Image, logFilePath string) (launchedContainer, error) {
	var launched launchedContainer
	namespacedCtx := containerdRuntime.containerdContext(settling)
	newContainer, netnsPath, createError := containerdRuntime.createWithNamespace(ctx, namespacedCtx, spec, image, logFilePath,
		&launched.ownSnapshot)
	if createError != nil {
		return launched, createError
	}
	launched.container = newContainer
	started := time.Now()
	address, addressError := containerdRuntime.attachNetwork(settling, ctx, spec, netnsPath)
	if addressError != nil {
		launched.allocationTime = time.Since(started)
		return launched, addressError
	}
	launched.address = address
	return launched, containerdRuntime.runTask(ctx, settling, spec.ID, newContainer, netnsPath, logFilePath)
}

// discardFailedStart removes what a failed or stopped start made, each call with a time of its own, and then
// its snapshot and the mark, when nothing of the container is left.
func (containerdRuntime *ContainerdRuntime) discardFailedStart(ctx context.Context, instanceID string,
	containerName string, launched launchedContainer) {
	cleanupContext := context.WithoutCancel(ctx)
	var deleteError error
	if launched.container != nil {
		// The container goes first: a network is never released while its container exists.
		deleteError = tellContainerd(containerdRuntime.containerdContext(cleanupContext), containerdRuntime.callTimeout,
			func(callContext context.Context) error {
				return launched.container.Delete(callContext, containerd.WithSnapshotCleanup)
			})
	}
	extent := containerdRuntime.failedStartExtent(instanceID)
	if ctx.Err() != nil {
		extent = releaseNetworkOnly // a stop is no failure: the instance keeps its address
	}
	containerdRuntime.releaseOrLog(cleanupContext, instanceID, extent)
	if launched.allocationTime > 0 { // after the cleanup, which is not to be held up by the time just used
		containerdRuntime.sweeper.charge(launched.allocationTime, containerdRuntime.host.now())
	}
	if deleteError != nil {
		logging.Default().Warn("the container of the failed start is not deleted", "instance", instanceID,
			"error", deleteError.Error())
		return
	}
	// Without a container this start asked for no task: nothing of it can be anywhere.
	var state leftoverState
	var stateError error
	if launched.container != nil {
		state, stateError = containerdRuntime.readLeftoverState(cleanupContext, containerName)
	}
	if stateError == nil && state.gone() {
		if launched.ownSnapshot {
			stateError = containerdRuntime.withdrawMarkAndSnapshot(cleanupContext, instanceID)
		} else {
			stateError = containerdRuntime.withdrawStartMark(instanceID)
		}
	}
	if stateError != nil {
		logging.Default().Warn("the start mark is kept", "instance", instanceID, "error", stateError.Error())
	}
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
	if blocked := containerdRuntime.allocationBlocked(instanceID); blocked != nil {
		return networkWaitError(instanceID, blocked)
	}
	return nil
}

// networkWaitError is the start that waits for its network.
func networkWaitError(instanceID string, cause error) *StartError {
	startError := &StartError{ID: instanceID, Reason: cause.Error(), PreviousContainer: PreviousNetworkNotReleased}
	var unanswered *unansweredAddressError
	if errors.As(cause, &unanswered) {
		startError.UnansweredAddress = unanswered.address
	}
	return startError
}

// releaseNetworkOrLog releases the instance's network and keeps its address.
func (containerdRuntime *ContainerdRuntime) releaseNetworkOrLog(ctx context.Context, instanceID string) {
	containerdRuntime.releaseOrLog(ctx, instanceID, releaseNetworkOnly)
}

// releaseOrLog releases to the extent; a failure is logged and tried again by the sweep.
func (containerdRuntime *ContainerdRuntime) releaseOrLog(ctx context.Context, instanceID string, extent releaseExtent) {
	if releaseError := containerdRuntime.releaseExtentOf(ctx, instanceID, extent); releaseError != nil {
		logging.Default().Warn("the network is not released", "instance", instanceID, "error", releaseError.Error())
	}
}

// createWithNamespace writes the network record, creates the namespace and then the container, holding the
// network lock shared so that no release judges the steps between (D1, D7). The path is "" without a network.
func (containerdRuntime *ContainerdRuntime) createWithNamespace(ctx context.Context, namespacedCtx context.Context, spec Spec,
	image containerd.Image, logFilePath string, ownSnapshot *bool) (containerd.Container, string, error) {
	netnsPath := ""
	if containerdRuntime.networkCIDR != "" {
		lockContext, cancelLock := context.WithTimeout(namespacedCtx, containerdRuntime.releaseTimeout)
		defer cancelLock()
		unlock, lockError := lockNetwork(lockContext, containerdRuntime.host.lockDirectory, false)
		if lockError != nil {
			return nil, "", networkWaitError(spec.ID, lockError)
		}
		defer unlock()
		if _, _, readError := containerdRuntime.readRecord(spec.ID); readError != nil {
			return nil, "", networkWaitError(spec.ID, readError)
		}
		if recordError := containerdRuntime.writeNetworkRecord(spec.ID, recordedAddress{}); recordError != nil {
			return nil, "", &StartError{ID: spec.ID, Reason: recordError.Error()}
		}
		netnsPath = containerdRuntime.namespacePath(spec.ID)
		netnsError := containerdRuntime.createNamespaceWithin(namespacedCtx, spec.ID, netnsPath)
		if errors.Is(netnsError, errNamespaceCreationPending) {
			return nil, "", networkWaitError(spec.ID, netnsError)
		}
		if netnsError != nil {
			return nil, "", &StartError{ID: spec.ID, Reason: fmt.Sprintf("create netns: %v", netnsError)}
		}
	}
	if ctx.Err() != nil {
		return nil, "", stoppedStartError(spec.ID)
	}
	newContainer, createError := containerdRuntime.creator.createContainer(namespacedCtx, spec, image, netnsPath, logFilePath)
	*ownSnapshot = !errdefs.IsAlreadyExists(createError) // one that was there before is not this start's to remove
	if createError != nil {
		return nil, "", &StartError{ID: spec.ID, Reason: fmt.Sprintf("create container: %v", createError)}
	}
	return newContainer, netnsPath, nil
}

// attachNetwork gives the container's namespace its network and returns the address, "" without a network.
// The wait for its answer, which creates nothing, ends with answering.
func (containerdRuntime *ContainerdRuntime) attachNetwork(ctx context.Context, answering context.Context, spec Spec,
	netnsPath string) (string, error) {
	if netnsPath == "" {
		return "", nil
	}
	address, setupError := containerdRuntime.setUpNetwork(ctx, answering, spec.ID, netnsPath)
	if setupError != nil {
		return "", setupError
	}
	containerdRuntime.writeAssignedHosts(spec, address)
	return address, nil
}

// runTask creates and starts the container's task within settling, withdrawing the never-ran proof and the
// mark just before the start. After an error no task is left, unless the step did not settle.
func (containerdRuntime *ContainerdRuntime) runTask(ctx context.Context, settling context.Context, instanceID string,
	newContainer containerd.Container, netnsPath string, logFilePath string) error {
	namespacedCtx := containerdRuntime.containerdContext(settling)
	if ctx.Err() != nil {
		return stoppedStartError(instanceID)
	}
	task, taskError := newContainer.NewTask(namespacedCtx, cio.LogFile(logFilePath))
	if taskError != nil {
		return newContainerdTaskStartError(instanceID, containerdTaskPhaseCreate, taskError)
	}
	if refusal := containerdRuntime.withdrawBeforeStart(ctx, instanceID, netnsPath); refusal != nil {
		if settling.Err() == nil {
			containerdRuntime.killUnstartedTask(context.WithoutCancel(namespacedCtx), instanceID, task)
		}
		return refusal
	}
	if startError := task.Start(namespacedCtx); startError != nil {
		if settling.Err() == nil {
			_ = tellContainerd(context.WithoutCancel(namespacedCtx), containerdRuntime.callTimeout,
				func(callContext context.Context) error {
					_, deleteError := task.Delete(callContext)
					return deleteError
				})
		}
		return newContainerdTaskStartError(instanceID, containerdTaskPhaseStart, startError)
	}
	return nil
}

// withdrawBeforeStart takes back what says that no workload ran, durably, just before the workload's start is
// asked for. It refuses the start when that fails or the agent was asked to stop.
func (containerdRuntime *ContainerdRuntime) withdrawBeforeStart(ctx context.Context, instanceID string,
	netnsPath string) error {
	if ctx.Err() != nil {
		return stoppedStartError(instanceID)
	}
	if netnsPath != "" {
		if withdrawError := containerdRuntime.withdrawNeverRan(instanceID); withdrawError != nil {
			return networkWaitError(instanceID, withdrawError)
		}
	}
	if withdrawError := containerdRuntime.withdrawStartMark(instanceID); withdrawError != nil {
		return containerdRuntime.startWaitError(instanceID, withdrawError)
	}
	if ctx.Err() != nil {
		return stoppedStartError(instanceID)
	}
	return nil
}

// killUnstartedTask removes a task that was created and will not be started: containerd deletes such a task,
// and then its container, only once its process is killed.
func (containerdRuntime *ContainerdRuntime) killUnstartedTask(namespacedCtx context.Context, instanceID string,
	task containerd.Task) {
	limited, cancel := context.WithTimeout(namespacedCtx, containerdRuntime.callTimeout)
	defer cancel()
	if _, deleteError := task.Delete(limited, containerd.WithProcessKill); deleteError != nil {
		logging.Default().Warn("the unstarted task is not deleted", "instance", instanceID, "error", deleteError.Error())
	}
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
