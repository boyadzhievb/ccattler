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

// findInstanceContainers returns the containers labelled with the instance ID, filtered by containerd in one
// call. No error and no container means the runtime confirms that there is none.
func (containerdRuntime *ContainerdRuntime) findInstanceContainers(namespacedCtx context.Context,
	instanceID string) ([]containerd.Container, error) {
	containers, listError := containerdRuntime.containerStore.Containers(namespacedCtx,
		fmt.Sprintf("labels.%q==%q", containerLabelInstanceID, instanceID))
	if listError != nil {
		return nil, fmt.Errorf("lookup containers of %s: %w", instanceID, listError)
	}
	return containers, nil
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

// readContainerTask returns the container's task and status; only "not found" means there is no task.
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
	return containerdRuntime.stopInstance(ctx, instanceID, gracePeriod)
}

// stopInstance removes every container of the instance, then asks containerd again. A gracePeriod of zero
// kills at once.
func (containerdRuntime *ContainerdRuntime) stopInstance(ctx context.Context, instanceID string, gracePeriod time.Duration) error {
	namespacedCtx := containerdRuntime.containerdContext(ctx)
	containers, lookupError := containerdRuntime.findInstanceContainers(namespacedCtx, instanceID)
	if lookupError != nil {
		return lookupError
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
	task, taskError := container.Task(namespacedCtx, nil)
	if taskError != nil && !errdefs.IsNotFound(taskError) {
		return fmt.Errorf("lookup task: %w", taskError)
	}
	if taskError == nil {
		if endError := containerdRuntime.endTask(namespacedCtx, container, task, gracePeriod); endError != nil {
			return endError
		}
		if _, deleteError := task.Delete(namespacedCtx); deleteError != nil && !errdefs.IsNotFound(deleteError) {
			return fmt.Errorf("delete task: %w", deleteError)
		}
	}
	deleteError := container.Delete(namespacedCtx, containerd.WithSnapshotCleanup)
	if deleteError != nil && !errdefs.IsNotFound(deleteError) {
		return fmt.Errorf("delete container: %w", deleteError)
	}
	return nil
}

// endTask ends the task's process: with a gracePeriod the image's stop signal first, then SIGKILL. It
// fails when containerd does not report the process as ended.
func (containerdRuntime *ContainerdRuntime) endTask(namespacedCtx context.Context, container containerd.Container,
	task containerd.Task, gracePeriod time.Duration) error {
	exitChannel, waitError := task.Wait(namespacedCtx)
	if errdefs.IsNotFound(waitError) {
		return nil
	}
	if waitError != nil {
		return fmt.Errorf("wait for task: %w", waitError)
	}
	if gracePeriod > 0 {
		exited, signalError := signalAndAwaitExit(namespacedCtx, task, exitChannel,
			imageStopSignal(namespacedCtx, container), gracePeriod)
		if signalError != nil || exited {
			return signalError
		}
	}
	exited, killError := signalAndAwaitExit(namespacedCtx, task, exitChannel, syscall.SIGKILL, containerdRuntime.killWaitTimeout)
	if killError != nil {
		return killError
	}
	if !exited {
		return fmt.Errorf("process did not end within %s after SIGKILL", containerdRuntime.killWaitTimeout)
	}
	return nil
}

// signalAndAwaitExit sends the signal and waits up to timeout; true means containerd reported the exit.
// A "not found" signal error means the process has already ended, which the exit channel then reports.
func signalAndAwaitExit(namespacedCtx context.Context, task containerd.Task, exitChannel <-chan containerd.ExitStatus,
	stopSignal syscall.Signal, timeout time.Duration) (bool, error) {
	if signalError := task.Kill(namespacedCtx, stopSignal); signalError != nil && !errdefs.IsNotFound(signalError) {
		return false, fmt.Errorf("kill task with signal %d: %w", stopSignal, signalError)
	}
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
func imageStopSignal(namespacedCtx context.Context, container containerd.Container) syscall.Signal {
	stopSignal, readError := readImageStopSignal(namespacedCtx, container)
	if readError != nil {
		logging.Default().Warn("cannot read the image's stop signal, using SIGTERM",
			"container", container.ID(), "error", readError.Error())
		return syscall.SIGTERM
	}
	return stopSignal
}

// readImageStopSignal reads and parses the image config's stop signal.
func readImageStopSignal(namespacedCtx context.Context, container containerd.Container) (syscall.Signal, error) {
	image, imageError := container.Image(namespacedCtx)
	if imageError != nil {
		return 0, fmt.Errorf("lookup image: %w", imageError)
	}
	signalName, configError := containerd.GetOCIStopSignal(namespacedCtx, image, defaultStopSignalName)
	if configError != nil {
		return 0, fmt.Errorf("read image config: %w", configError)
	}
	return signal.ParseSignal(signalName)
}

// ContainerMounts reports every container of the namespace with the host paths its own specification
// bind-mounts (M358 D1). A failed read is an error, never a shorter list.
func (containerdRuntime *ContainerdRuntime) ContainerMounts(ctx context.Context) ([]ContainerMounts, error) {
	namespacedCtx := containerdRuntime.containerdContext(ctx)
	containers, listError := containerdRuntime.containerStore.Containers(namespacedCtx)
	if listError != nil {
		return nil, fmt.Errorf("list containers: %w", listError)
	}
	var reports []ContainerMounts
	for _, container := range containers {
		report, readError := readContainerdMounts(namespacedCtx, container)
		if errdefs.IsNotFound(readError) {
			continue // removed since the list
		}
		if readError != nil {
			return nil, fmt.Errorf("read mounts of container %s: %w", container.ID(), readError)
		}
		reports = append(reports, report)
	}
	sortContainerMounts(reports)
	return reports, nil
}

// readContainerdMounts reads one container's bind mount sources, instance label and process state.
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
		return ContainerMounts{}, stateError
	}
	report := ContainerMounts{ContainerName: container.ID(), InstanceID: labels[containerLabelInstanceID], ProcessGone: state.processGone()}
	for _, mount := range containerSpec.Mounts {
		if mount.Type == "bind" || slices.Contains(mount.Options, "rbind") || slices.Contains(mount.Options, "bind") {
			report.HostPaths = append(report.HostPaths, mount.Source)
		}
	}
	slices.Sort(report.HostPaths)
	return report, nil
}
