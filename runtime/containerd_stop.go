// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// containerd_stop.go answers the questions a volume's safety depends on (M358): is a container really gone,
// and which containers have which host paths mounted. Only the runtime's own answer counts.
package runtime

import (
	"context"
	"fmt"
	"slices"
	"syscall"
	"time"

	containerd "github.com/containerd/containerd/v2/client"
	"github.com/containerd/containerd/v2/pkg/namespaces"
	"github.com/containerd/errdefs"
	"github.com/moby/sys/signal"

	"github.com/boyadzhievb/ccattler/logging"
)

// containerdKillWaitTimeout is how long a stop waits for the process to end after SIGKILL.
const containerdKillWaitTimeout = 10 * time.Second

// defaultStopSignalName is the stop signal of an image that names none.
const defaultStopSignalName = "SIGTERM"

// containerdContainerStore is the part of the containerd client that stop, status and mount reports use.
type containerdContainerStore interface {
	// Containers lists the containers that match the filters.
	Containers(ctx context.Context, filters ...string) ([]containerd.Container, error)
	// NamespaceService lists the namespaces of the containerd, for the mount report only.
	NamespaceService() namespaces.Store
}

// establishedInstance returns the instance whose main container this is, "" for any other: the instance label
// is well-formed and the ID, unique in the namespace, is the one Start gives that instance and service (M358).
func establishedInstance(containerID string, labels map[string]string) string {
	instanceID := labels[containerLabelInstanceID]
	if !InstanceIDPattern.MatchString(instanceID) || containerID != buildContainerName(labels[containerLabelServiceName], instanceID) {
		return ""
	}
	return instanceID
}

// findInstanceContainers returns the instance's own containers among those labelled with its ID: a copied
// label makes none its own. No error and no container means the runtime confirms that there is none.
func (containerdRuntime *ContainerdRuntime) findInstanceContainers(namespacedCtx context.Context,
	instanceID string) ([]containerd.Container, error) {
	containers, listError := containerdRuntime.listContainers(namespacedCtx,
		fmt.Sprintf("labels.%q==%q", containerLabelInstanceID, instanceID))
	if listError != nil {
		return nil, fmt.Errorf("lookup containers of %s: %w", instanceID, listError)
	}
	var own []containerd.Container
	for _, container := range containers {
		labels, labelError := askContainerd(namespacedCtx, containerdRuntime.callTimeout,
			func(callContext context.Context) (map[string]string, error) { return container.Labels(callContext) })
		if errdefs.IsNotFound(labelError) {
			continue // removed since the list
		}
		if labelError != nil {
			return nil, fmt.Errorf("lookup containers of %s: labels of %s: %w", instanceID, container.ID(), labelError)
		}
		if establishedInstance(container.ID(), labels) == instanceID {
			own = append(own, container)
		}
	}
	return own, nil
}

// listContainers lists containers within the call limit.
func (containerdRuntime *ContainerdRuntime) listContainers(namespacedCtx context.Context,
	filters ...string) ([]containerd.Container, error) {
	return askContainerd(namespacedCtx, containerdRuntime.callTimeout,
		func(callContext context.Context) ([]containerd.Container, error) {
			return containerdRuntime.containerStore.Containers(callContext, filters...)
		})
}

// containerdTaskState is what containerd says about a container's process.
type containerdTaskState struct {
	task   containerd.Task   // task is nil when the container has none.
	status containerd.Status // status is the task's status; zero without a task.
}

// processGone reports whether containerd confirms there is no live process: the task has stopped, or there
// is no task ("not found"). A paused, created or unknown task counts as alive (M358 D1).
func (state containerdTaskState) processGone() bool {
	return state.task == nil || state.status.Status == containerd.Stopped
}

// readContainerTask returns the container's task and status; only "not found" means there is no task. The
// caller's context bounds both questions together.
func readContainerTask(namespacedCtx context.Context, container containerd.Container) (containerdTaskState, error) {
	task, taskError := container.Task(namespacedCtx, nil)
	if errdefs.IsNotFound(taskError) {
		return containerdTaskState{}, nil
	}
	if taskError != nil {
		return containerdTaskState{}, fmt.Errorf("lookup task: %w", taskError)
	}
	taskStatus, statusError := task.Status(namespacedCtx)
	if errdefs.IsNotFound(statusError) {
		return containerdTaskState{}, nil
	}
	if statusError != nil {
		return containerdTaskState{}, fmt.Errorf("read task status: %w", statusError)
	}
	return containerdTaskState{task: task, status: taskStatus}, nil
}

// Stop kills the container of the instance and removes it. It succeeds only when containerd confirms that
// the container and its process are gone; after a failed stop the instance stays tracked (M358 D3).
func (containerdRuntime *ContainerdRuntime) Stop(ctx context.Context, instanceID string) error {
	return containerdRuntime.stopInstance(ctx, instanceID, 0)
}

// StopWithGracePeriod sends the image's stop signal, waits up to gracePeriod, then kills, with the same
// confirmation as Stop (M358 D5).
func (containerdRuntime *ContainerdRuntime) StopWithGracePeriod(ctx context.Context, instanceID string,
	gracePeriod time.Duration) error {
	return containerdRuntime.stopInstance(ctx, instanceID, boundedGracePeriod(gracePeriod))
}

// stopInstance removes every container of the instance, then asks containerd again. A gracePeriod of zero
// kills at once. A start under way is waited for, one that did not settle is left alone (M374 D1).
func (containerdRuntime *ContainerdRuntime) stopInstance(ctx context.Context, instanceID string, gracePeriod time.Duration) error {
	allowStarts, holdError := containerdRuntime.holdOffStarts(ctx, instanceID)
	if holdError != nil {
		return MarkStopNotAttempted(fmt.Errorf("stop %s: %w", instanceID, holdError))
	}
	defer allowStarts()
	namespacedCtx := containerdRuntime.containerdContext(ctx)
	containers, lookupError := containerdRuntime.findInstanceContainers(namespacedCtx, instanceID)
	if lookupError != nil {
		return MarkStopNotAttempted(lookupError)
	}
	leftover, leftoverError := containerdRuntime.mayHaveLeftover(namespacedCtx, instanceID, containers)
	if leftoverError != nil {
		return MarkStopNotAttempted(leftoverError)
	}
	var removeError error
	if leftover {
		removeError = containerdRuntime.stopWithLeftover(namespacedCtx, instanceID, containers, gracePeriod)
	} else {
		removeError = containerdRuntime.removeAndConfirm(namespacedCtx, instanceID, containers, gracePeriod)
	}
	if removeError != nil {
		return removeError
	}
	// The container is gone: a network that cannot be released now is no failed stop, the sweep tries again.
	containerdRuntime.releaseNetworkOrLog(ctx, instanceID)
	containerdRuntime.removeContainerResources(ctx, instanceID)
	return nil
}

// holdOffStarts waits, at most stopStartWaitTimeout (10 s), until no start of the instance and no cleanup of one
// is under way, and keeps one from beginning. The wait ends when this process gives the start up, which it does
// startSettleTimeout (5 s) after the agent was asked to stop.
func (containerdRuntime *ContainerdRuntime) holdOffStarts(ctx context.Context, instanceID string) (func(), error) {
	if containerdRuntime.isUnsettled(instanceID) {
		return nil, ErrStartNotSettled
	}
	if !InstanceIDPattern.MatchString(instanceID) {
		return func() {}, nil // no container is such an ID's
	}
	waitContext, cancelWait := context.WithTimeout(ctx, containerdRuntime.stopStartWait)
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		containerdRuntime.cancelWhenUnsettled(waitContext, cancelWait, instanceID)
	}()
	defer func() {
		cancelWait()
		<-watched
	}()
	allowStarts, lockError := containerdRuntime.host.lockStart(waitContext, containerdRuntime.host.lockDirectory,
		instanceLockPrefix+instanceID, false)
	switch {
	case lockError == nil:
		return allowStarts, nil
	case containerdRuntime.isUnsettled(instanceID):
		return nil, ErrStartNotSettled
	default:
		return nil, fmt.Errorf("a start of it is under way: %w", lockError)
	}
}

// removeAndConfirm removes the containers, then asks containerd whether the instance has none left.
func (containerdRuntime *ContainerdRuntime) removeAndConfirm(namespacedCtx context.Context, instanceID string,
	containers []containerd.Container, gracePeriod time.Duration) error {
	if removeError := containerdRuntime.removeEach(namespacedCtx, instanceID, containers, gracePeriod); removeError != nil {
		return removeError
	}
	if len(containers) == 0 {
		return nil
	}
	return containerdRuntime.confirmNoContainer(namespacedCtx, instanceID)
}

// removeEach removes the containers one after the other.
func (containerdRuntime *ContainerdRuntime) removeEach(namespacedCtx context.Context, instanceID string,
	containers []containerd.Container, gracePeriod time.Duration) error {
	for _, container := range containers {
		if removeError := containerdRuntime.removeContainer(namespacedCtx, container, gracePeriod); removeError != nil {
			return fmt.Errorf("stop %s: %w", instanceID, removeError)
		}
	}
	return nil
}

// confirmNoContainer succeeds when containerd says that the instance has no container.
func (containerdRuntime *ContainerdRuntime) confirmNoContainer(namespacedCtx context.Context, instanceID string) error {
	remaining, confirmError := containerdRuntime.findInstanceContainers(namespacedCtx, instanceID)
	if confirmError != nil {
		return fmt.Errorf("confirm the removal: %w", confirmError)
	}
	if len(remaining) > 0 {
		return fmt.Errorf("stop %s: container %s still exists after its removal", instanceID, remaining[0].ID())
	}
	return nil
}

// mayHaveLeftover reports whether a stop must verify more than containerd's answer: a container without a task,
// a mark, or something of the instance that containerd does not know (M374 D4).
func (containerdRuntime *ContainerdRuntime) mayHaveLeftover(namespacedCtx context.Context, instanceID string,
	containers []containerd.Container) (bool, error) {
	if _, marked, markError := containerdRuntime.readStartMark(instanceID); marked || markError != nil {
		return true, nil
	}
	for _, container := range containers {
		if taskless, lookupError := containerdRuntime.hasNoTask(namespacedCtx, container); taskless || lookupError != nil {
			return taskless, lookupError
		}
	}
	if len(containers) > 0 {
		return false, nil
	}
	forgotten, findError := containerdRuntime.forgottenOf(namespacedCtx, instanceID)
	return len(forgotten) > 0, findError
}

// hasNoTask reports whether containerd says that the container has no task. A look-up that is not answered says
// neither: it is an error.
func (containerdRuntime *ContainerdRuntime) hasNoTask(namespacedCtx context.Context,
	container containerd.Container) (bool, error) {
	_, taskError := askContainerd(namespacedCtx, containerdRuntime.callTimeout,
		func(callContext context.Context) (containerd.Task, error) { return container.Task(callContext, nil) })
	if errdefs.IsNotFound(taskError) {
		return true, nil
	}
	if taskError != nil {
		return false, fmt.Errorf("lookup task of %s: %w", container.ID(), taskError)
	}
	return false, nil
}

// stopWithLeftover removes the containers that have a task as usual, then judges and removes the leftover, then
// removes the containers without one: their record stays while something of them is there (M374 D4). With a
// valid mark the containers with a task are acted on under the start lock only; a proven never-started one
// gets no stop period (M381 D8).
func (containerdRuntime *ContainerdRuntime) stopWithLeftover(namespacedCtx context.Context, instanceID string,
	containers []containerd.Container, gracePeriod time.Duration) error {
	cleanup, tasked, taskless, sortError := containerdRuntime.sortByTask(namespacedCtx, instanceID, containers)
	if sortError != nil {
		return MarkStopNotAttempted(fmt.Errorf("stop %s: %w", instanceID, sortError))
	}
	attempted := false
	removeTasked := func() error {
		attempted = attempted || len(tasked) > 0
		withPeriod := tasked
		if gracePeriod > 0 {
			withPeriod = containerdRuntime.mayHaveRun(namespacedCtx, cleanup, tasked)
		}
		return containerdRuntime.removeEach(namespacedCtx, instanceID, withPeriod, gracePeriod)
	}
	if _, marked, _ := containerdRuntime.readStartMark(instanceID); marked {
		cleanup.first = removeTasked
	} else if removeError := removeTasked(); removeError != nil {
		return removeError
	}
	cleanupError := containerdRuntime.cleanUpLeftover(namespacedCtx, cleanup, func() error {
		if removeError := containerdRuntime.removeEach(namespacedCtx, instanceID, taskless, 0); removeError != nil {
			return removeError
		}
		return containerdRuntime.confirmNoContainer(namespacedCtx, instanceID)
	})
	switch {
	case cleanupError == nil:
		return nil
	case !attempted:
		return MarkStopNotAttempted(fmt.Errorf("stop %s: %w", instanceID, cleanupError))
	default:
		return fmt.Errorf("stop %s: %w", instanceID, cleanupError)
	}
}

// mayHaveRun leaves out the containers that M374's proof shows to have never started: no program of theirs
// could use a stop period, so the removal of leftovers proves them again and ends them at once, or keeps them
// (M381 D8). Whatever is not proven stays in, to be stopped with its signal and whole period.
func (containerdRuntime *ContainerdRuntime) mayHaveRun(namespacedCtx context.Context, cleanup leftoverCleanup,
	tasked []containerd.Container) []containerd.Container {
	mark, marked, markError := containerdRuntime.readStartMark(cleanup.instanceID)
	if !marked || markError != nil {
		return tasked
	}
	return slices.DeleteFunc(slices.Clone(tasked), func(container containerd.Container) bool {
		state, stateError := containerdRuntime.readLeftoverState(namespacedCtx, container.ID())
		if stateError != nil {
			return false
		}
		_, proofError := containerdRuntime.proveNeverStarted(namespacedCtx, cleanup, mark, container.ID(), state)
		return proofError == nil
	})
}

// sortByTask divides the instance's containers by whether they have a task, and reads for the cleanup their
// names and the directories they mount.
func (containerdRuntime *ContainerdRuntime) sortByTask(namespacedCtx context.Context, instanceID string,
	containers []containerd.Container) (leftoverCleanup, []containerd.Container, []containerd.Container, error) {
	cleanup := leftoverCleanup{instanceID: instanceID}
	var tasked, taskless []containerd.Container
	for _, container := range containers {
		cleanup.names = append(cleanup.names, container.ID())
		report, readError := askContainerd(namespacedCtx, containerdRuntime.callTimeout,
			func(callContext context.Context) (ContainerMounts, error) {
				return readOneContainerMounts(callContext, container)
			})
		if readError != nil {
			return cleanup, nil, nil, readError
		}
		cleanup.hostPaths = append(cleanup.hostPaths, report.HostPaths...)
		noTask, lookupError := containerdRuntime.hasNoTask(namespacedCtx, container)
		if lookupError != nil {
			return cleanup, nil, nil, lookupError
		}
		if noTask {
			taskless = append(taskless, container)
		} else {
			tasked = append(tasked, container)
		}
	}
	return cleanup, tasked, taskless, nil
}

// removeContainer ends the container's process, deletes the task, then the container with its snapshot.
// "Not found" at any step means that step is already done.
func (containerdRuntime *ContainerdRuntime) removeContainer(namespacedCtx context.Context, container containerd.Container,
	gracePeriod time.Duration) error {
	limit := containerdRuntime.callTimeout
	task, taskError := askContainerd(namespacedCtx, limit, func(callContext context.Context) (containerd.Task, error) {
		return container.Task(callContext, nil)
	})
	if taskError != nil && !errdefs.IsNotFound(taskError) {
		return MarkStopNotAttempted(fmt.Errorf("lookup task: %w", taskError))
	}
	if taskError == nil {
		if endError := containerdRuntime.endTask(namespacedCtx, container, task, gracePeriod); endError != nil {
			return endError
		}
	}
	return containerdRuntime.deleteEnded(namespacedCtx, container, task, taskError == nil)
}

// deleteEnded deletes the ended task, when there is one, then the container with its snapshot.
func (containerdRuntime *ContainerdRuntime) deleteEnded(namespacedCtx context.Context, container containerd.Container,
	task containerd.Task, hasTask bool) error {
	limit := containerdRuntime.callTimeout
	if hasTask {
		deleteError := tellContainerd(namespacedCtx, limit, func(callContext context.Context) error {
			_, taskDeleteError := task.Delete(callContext)
			return taskDeleteError
		})
		if deleteError != nil && !errdefs.IsNotFound(deleteError) {
			return fmt.Errorf("delete task: %w", deleteError)
		}
	}
	deleteError := tellContainerd(namespacedCtx, limit, func(callContext context.Context) error {
		return container.Delete(callContext, containerd.WithSnapshotCleanup)
	})
	if deleteError != nil && !errdefs.IsNotFound(deleteError) {
		return fmt.Errorf("delete container: %w", deleteError)
	}
	return nil
}

// endTask ends the task's process: with a gracePeriod the image's stop signal first, then SIGKILL, which also
// follows at once when the graceful attempt fails for any cause. The kill's outcome decides.
func (containerdRuntime *ContainerdRuntime) endTask(namespacedCtx context.Context, container containerd.Container,
	task containerd.Task, gracePeriod time.Duration) error {
	var gracefulError error
	if gracePeriod > 0 {
		stopSignal := containerdRuntime.imageStopSignal(namespacedCtx, container)
		exited, attemptError := containerdRuntime.signalAndAwaitExit(namespacedCtx, task, stopSignal, gracePeriod)
		if exited {
			return nil
		}
		gracefulError = attemptError
	}
	exited, killError := containerdRuntime.signalAndAwaitExit(namespacedCtx, task, syscall.SIGKILL, containerdRuntime.killWaitTimeout)
	if exited {
		if gracefulError != nil {
			logging.Default().Warn("the graceful stop failed, the container was killed",
				"container", container.ID(), "error", gracefulError.Error())
		}
		return nil
	}
	if killError == nil {
		killError = fmt.Errorf("process did not end within %s after SIGKILL", containerdRuntime.killWaitTimeout)
	}
	if gracefulError != nil {
		return fmt.Errorf("%w; then %w", gracefulError, killError)
	}
	return killError
}

// signalAndAwaitExit sends the signal and waits up to timeout; true means containerd reported the exit, or has
// no such task. Without a registered wait only SIGKILL is still sent, and the exit stays unconfirmed.
func (containerdRuntime *ContainerdRuntime) signalAndAwaitExit(namespacedCtx context.Context, task containerd.Task,
	stopSignal syscall.Signal, timeout time.Duration) (bool, error) {
	// The wait lasts as long as this context, so only its registration gets the call limit.
	waitContext, cancelWait := context.WithCancel(namespacedCtx)
	defer cancelWait()
	unanswered := time.AfterFunc(containerdRuntime.callTimeout, cancelWait)
	exitChannel, waitError := task.Wait(waitContext)
	unanswered.Stop()
	if errdefs.IsNotFound(waitError) {
		return true, nil
	}
	if waitError != nil && stopSignal != syscall.SIGKILL {
		return false, fmt.Errorf("wait for task before signal %d: %w", stopSignal, waitError)
	}
	signalError := tellContainerd(namespacedCtx, containerdRuntime.callTimeout, func(callContext context.Context) error {
		return task.Kill(callContext, stopSignal)
	})
	if signalError != nil && !errdefs.IsNotFound(signalError) {
		return false, fmt.Errorf("kill task with signal %d: %w", stopSignal, signalError)
	}
	if waitError != nil {
		return false, fmt.Errorf("wait for task after signal %d: %w", stopSignal, waitError)
	}
	return awaitExit(namespacedCtx, exitChannel, timeout)
}

// awaitExit waits up to timeout for the exit containerd reports.
func awaitExit(namespacedCtx context.Context, exitChannel <-chan containerd.ExitStatus, timeout time.Duration) (bool, error) {
	waitTimer := time.NewTimer(timeout)
	defer waitTimer.Stop()
	select {
	case exitStatus := <-exitChannel:
		if exitError := exitStatus.Error(); exitError != nil {
			return false, fmt.Errorf("wait for task exit: %w", exitError)
		}
		return true, nil
	case <-waitTimer.C:
		return false, nil
	case <-namespacedCtx.Done():
		return false, namespacedCtx.Err()
	}
}

// imageStopSignal returns the stop signal the container's image names, read from the image itself so that
// containers of earlier versions work. SIGTERM when it names none or cannot be read (logged).
func (containerdRuntime *ContainerdRuntime) imageStopSignal(namespacedCtx context.Context,
	container containerd.Container) syscall.Signal {
	stopSignal, readError := askContainerd(namespacedCtx, containerdRuntime.callTimeout,
		func(callContext context.Context) (syscall.Signal, error) {
			return readImageStopSignal(callContext, container)
		})
	if readError != nil {
		logging.Default().Warn("cannot read the image's stop signal, using SIGTERM",
			"container", container.ID(), "error", readError.Error())
		return syscall.SIGTERM
	}
	return stopSignal
}

// highestSignalNumber is the last signal Linux has; the realtime signals end there.
const highestSignalNumber = 64

// readImageStopSignal reads and parses the image config's stop signal; a number that is no signal is an error.
func readImageStopSignal(namespacedCtx context.Context, container containerd.Container) (syscall.Signal, error) {
	image, imageError := container.Image(namespacedCtx)
	if imageError != nil {
		return 0, fmt.Errorf("lookup image: %w", imageError)
	}
	signalName, configError := containerd.GetOCIStopSignal(namespacedCtx, image, defaultStopSignalName)
	if configError != nil {
		return 0, fmt.Errorf("read image config: %w", configError)
	}
	stopSignal, parseError := signal.ParseSignal(signalName)
	if parseError == nil && (stopSignal < 1 || stopSignal > highestSignalNumber) {
		parseError = fmt.Errorf("invalid signal: %s", signalName)
	}
	return stopSignal, parseError
}
