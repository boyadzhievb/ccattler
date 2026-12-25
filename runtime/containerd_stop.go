// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// containerd_stop.go answers the questions a volume's safety depends on (M358): is a container really gone,
// and which containers have which host paths mounted. Only the runtime's own answer counts.
package runtime

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"syscall"
	"time"

	containerd "github.com/containerd/containerd/v2/client"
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
// kills at once.
func (containerdRuntime *ContainerdRuntime) stopInstance(ctx context.Context, instanceID string, gracePeriod time.Duration) error {
	namespacedCtx := containerdRuntime.containerdContext(ctx)
	containers, lookupError := containerdRuntime.findInstanceContainers(namespacedCtx, instanceID)
	if lookupError != nil {
		return MarkStopNotAttempted(lookupError)
	}
	for _, container := range containers {
		if removeError := containerdRuntime.removeContainer(namespacedCtx, container, gracePeriod); removeError != nil {
			return fmt.Errorf("stop %s: %w", instanceID, removeError)
		}
	}
	if len(containers) > 0 {
		remaining, confirmError := containerdRuntime.findInstanceContainers(namespacedCtx, instanceID)
		if confirmError != nil {
			return fmt.Errorf("confirm the removal: %w", confirmError)
		}
		if len(remaining) > 0 {
			return fmt.Errorf("stop %s: container %s still exists after its removal", instanceID, remaining[0].ID())
		}
	}
	containerdRuntime.cleanupCNIState(ctx, instanceID)
	containerdRuntime.removeContainerResources(ctx, instanceID)
	return nil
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

// ContainerMounts reports every container of the namespace with the host paths its own specification
// bind-mounts (M358 D1). A failed read is an error, never a shorter list.
func (containerdRuntime *ContainerdRuntime) ContainerMounts(ctx context.Context) ([]ContainerMounts, error) {
	namespacedCtx := containerdRuntime.containerdContext(ctx)
	containers, listError := containerdRuntime.listContainers(namespacedCtx)
	if listError != nil {
		return nil, fmt.Errorf("list containers: %w", listError)
	}
	found := make([]ContainerMounts, len(containers))
	readErrors := make([]error, len(containers))
	queryEachContainer(namespacedCtx, containerdRuntime.callTimeout, containers,
		func(containerContext context.Context, index int, container containerd.Container) {
			found[index], readErrors[index] = readContainerdMounts(containerContext, container)
		})
	var reports []ContainerMounts
	for index, container := range containers {
		if errdefs.IsNotFound(readErrors[index]) {
			continue // removed since the list
		}
		if readErrors[index] != nil {
			return nil, fmt.Errorf("read mounts of container %s: %w", container.ID(), readErrors[index])
		}
		reports = append(reports, found[index])
	}
	sortContainerMounts(reports)
	return reports, nil
}

// readContainerdMounts reads one container's bind mount sources, identity and process state. The first
// two come from containerd's metadata; a process state that cannot be read counts as alive.
func readContainerdMounts(namespacedCtx context.Context, container containerd.Container) (ContainerMounts, error) {
	containerSpec, specError := container.Spec(namespacedCtx)
	if specError != nil {
		return ContainerMounts{}, specError
	}
	if containerSpec == nil {
		return ContainerMounts{}, errors.New("container has no specification")
	}
	labels, labelError := container.Labels(namespacedCtx)
	if labelError != nil {
		return ContainerMounts{}, labelError
	}
	state, stateError := readContainerTask(namespacedCtx, container)
	if stateError != nil {
		logging.Default().Warn("cannot read the task state, the container's mounts count as in use",
			"container", container.ID(), "error", stateError.Error())
	}
	report := ContainerMounts{ContainerName: container.ID(), InstanceID: establishedInstance(container.ID(), labels),
		ProcessGone: stateError == nil && state.processGone()}
	for _, mount := range containerSpec.Mounts {
		if mount.Type == "bind" || slices.Contains(mount.Options, "rbind") || slices.Contains(mount.Options, "bind") {
			report.HostPaths = append(report.HostPaths, mount.Source)
		}
	}
	slices.Sort(report.HostPaths)
	return report, nil
}
