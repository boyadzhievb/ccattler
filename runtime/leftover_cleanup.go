// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// leftover_cleanup.go removes what an interrupted start left, only with affirmative proof that the container is
// CCattler's and was created and never started (M374 D2), and verifies that its volumes are free (D4).
package runtime

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	containerd "github.com/containerd/containerd/v2/client"
	"github.com/containerd/containerd/v2/pkg/oci"

	"github.com/boyadzhievb/ccattler/logging"
)

// ExclusivePathFilter returns those host paths that are directories of exclusive volumes.
type ExclusivePathFilter func(ctx context.Context, hostPaths []string) ([]string, error)

// SetExclusivePathFilter names the exclusive volumes; without a filter every mounted directory counts as one.
func (containerdRuntime *ContainerdRuntime) SetExclusivePathFilter(filter ExclusivePathFilter) {
	containerdRuntime.exclusivePaths = filter
}

// leftoverCleanup is one cleanup of an instance's leftover.
type leftoverCleanup struct {
	instanceID string   // instanceID is the instance.
	expected   string   // expected is its container's name when the caller knows the service, else "".
	names      []string // names are the containers containerd has for it.
	hostPaths  []string // hostPaths are the directories those containers mount.
	// first, when set, runs as soon as the start lock is held, before anything is judged.
	first func() error
}

// cleanUpLeftover removes the proven leftover, verifies the mounts, runs finish and removes the mark last. With
// a mark or anything left it holds the start lock all along and judges only what it reads after it has it.
func (containerdRuntime *ContainerdRuntime) cleanUpLeftover(ctx context.Context, cleanup leftoverCleanup,
	finish func() error) error {
	suspected, suspectError := containerdRuntime.leftoverSuspected(ctx, cleanup)
	if suspectError != nil {
		return suspectError
	}
	if !suspected { // nothing to judge or end: the mounts alone are verified (M374 D4)
		if mountError := containerdRuntime.confirmUnmounted(ctx, cleanup.hostPaths); mountError != nil {
			return mountError
		}
		return finish()
	}
	tryOnce, cancelTry := context.WithCancel(ctx)
	cancelTry() // an ended context: the lock is tried once and never waited for
	unlockStart, lockError := containerdRuntime.host.lockStart(tryOnce, containerdRuntime.host.lockDirectory,
		startLockFile, true)
	if lockError != nil {
		return fmt.Errorf("%w: a container start on this machine is under way: %w", errLeftoverKept, lockError)
	}
	defer unlockStart()
	if cleanup.first != nil {
		if firstError := cleanup.first(); firstError != nil {
			return firstError
		}
	}
	hostPaths, removeError := containerdRuntime.removeProvenLeftovers(ctx, cleanup)
	if removeError != nil {
		return removeError
	}
	if mountError := containerdRuntime.confirmUnmounted(ctx, hostPaths); mountError != nil {
		return mountError
	}
	if finishError := finish(); finishError != nil {
		return finishError
	}
	return containerdRuntime.withdrawMarkAndSnapshot(ctx, cleanup.instanceID)
}

// removeProvenLeftovers ends every leftover of the instance, under the network lock, and returns the
// directories whose mounts are to be verified.
func (containerdRuntime *ContainerdRuntime) removeProvenLeftovers(ctx context.Context,
	cleanup leftoverCleanup) ([]string, error) {
	lockContext, cancelLock := context.WithTimeout(ctx, containerdRuntime.releaseTimeout)
	defer cancelLock()
	unlockNetwork, lockError := lockNetwork(lockContext, containerdRuntime.host.lockDirectory, true)
	if lockError != nil {
		return nil, lockError
	}
	defer unlockNetwork()
	mark, marked, markError := containerdRuntime.readStartMark(cleanup.instanceID)
	namespacedCtx := containerdRuntime.containerdContext(ctx)
	forgotten, findError := containerdRuntime.forgottenOf(namespacedCtx, cleanup.instanceID)
	if findError != nil {
		return nil, findError
	}
	unended, unendedError := containerdRuntime.unendedContainers(namespacedCtx, cleanup.instanceID)
	if unendedError != nil {
		return nil, unendedError
	}
	names := append(slices.Clone(cleanup.names), mark.ContainerName, cleanup.expected)
	hostPaths := unionOfPaths(cleanup.hostPaths, mark.HostPaths)
	for _, container := range forgotten {
		names = append(names, container.name)
		hostPaths = unionOfPaths(hostPaths, container.hostPaths)
	}
	names = slices.DeleteFunc(unionOfPaths(names, nil), func(name string) bool { return name == "" })
	for _, name := range names {
		state, stateError := containerdRuntime.readLeftoverState(ctx, name)
		if stateError != nil {
			return nil, stateError
		}
		if state.gone() && !unended[name] {
			continue
		}
		hostPaths = unionOfPaths(hostPaths, state.record.hostPaths)
		var proofError error
		var created containerd.Container // created is containerd's own, with a task that was not started.
		switch {
		case markError != nil:
			proofError = markError
		case !marked:
			proofError = errors.New("no mark shows that it never started")
		default:
			created, proofError = containerdRuntime.proveNeverStarted(ctx, cleanup, mark, name, state)
		}
		if proofError != nil {
			return nil, containerdRuntime.keptLeftover(cleanup.instanceID, name, proofError)
		}
		if removeError := containerdRuntime.removeLeftover(ctx, name, created); removeError != nil {
			return nil, containerdRuntime.keptLeftover(cleanup.instanceID, name, removeError)
		}
		logging.Default().Info("removed what an interrupted start left", "instance", cleanup.instanceID, "container", name)
	}
	if markError != nil {
		return nil, fmt.Errorf("%w: %w", errLeftoverKept, markError)
	}
	return hostPaths, nil
}

// ownContainers returns the instance's containers in containerd with what it says of their tasks. A look-up
// that is not answered fails the whole reading: it says neither that a task ended nor that there is none.
func (containerdRuntime *ContainerdRuntime) ownContainers(namespacedCtx context.Context,
	instanceID string) ([]containerd.Container, []containerdTaskState, error) {
	containers, lookupError := containerdRuntime.findInstanceContainers(namespacedCtx, instanceID)
	if lookupError != nil {
		return nil, nil, lookupError
	}
	states := make([]containerdTaskState, len(containers))
	for index, container := range containers {
		state, stateError := askContainerd(namespacedCtx, containerdRuntime.callTimeout,
			func(callContext context.Context) (containerdTaskState, error) {
				return readContainerTask(callContext, container)
			})
		if stateError != nil {
			return nil, nil, fmt.Errorf("the task of %s cannot be read: %w", container.ID(), stateError)
		}
		states[index] = state
	}
	return containers, states, nil
}

// hasNotEnded reports whether the task waits for its start or is suspended: it has a process that a start must
// not end without the mark's proof. An unknown state is not such a one.
func (state containerdTaskState) hasNotEnded() bool {
	if state.task == nil {
		return false
	}
	switch state.status.Status {
	case containerd.Created, containerd.Paused, containerd.Pausing:
		return true
	}
	return false
}

// unendedContainers names the instance's containers whose task has not ended and does not run.
func (containerdRuntime *ContainerdRuntime) unendedContainers(namespacedCtx context.Context,
	instanceID string) (map[string]bool, error) {
	containers, states, lookupError := containerdRuntime.ownContainers(namespacedCtx, instanceID)
	if lookupError != nil {
		return nil, lookupError
	}
	unended := make(map[string]bool, len(containers))
	for index, container := range containers {
		if states[index].hasNotEnded() {
			unended[container.ID()] = true
		}
	}
	return unended, nil
}

// taskedContainers names the instance's containers that containerd runs or has seen exit: they are no leftover.
func (containerdRuntime *ContainerdRuntime) taskedContainers(namespacedCtx context.Context,
	instanceID string) (map[string]bool, error) {
	containers, states, lookupError := containerdRuntime.ownContainers(namespacedCtx, instanceID)
	if lookupError != nil {
		return nil, lookupError
	}
	tasked := make(map[string]bool, len(containers))
	for index, container := range containers {
		tasked[container.ID()] = states[index].task != nil && !states[index].hasNotEnded()
	}
	return tasked, nil
}

// RemoveUnstarted removes the instance's container whose task has not ended, as a start does: only with proof
// that its workload never started. It succeeds only when no such container is left.
func (containerdRuntime *ContainerdRuntime) RemoveUnstarted(ctx context.Context, instanceID string,
	serviceName string) error {
	if containerdRuntime.isUnsettled(instanceID) {
		return ErrStartNotSettled
	}
	if startError := containerdRuntime.clearBeforeStart(ctx, Spec{ID: instanceID, ServiceName: serviceName}); startError != nil {
		return startError
	}
	unended, lookupError := containerdRuntime.unendedContainers(containerdRuntime.containerdContext(ctx), instanceID)
	if lookupError != nil {
		return lookupError
	}
	if len(unended) > 0 {
		return fmt.Errorf("its container still has a task that did not end: %w", errLeftoverKept)
	}
	return nil
}

// keptLeftover is the reason of a leftover that stays, led by the process that lives in the namespace.
func (containerdRuntime *ContainerdRuntime) keptLeftover(instanceID string, containerName string, cause error) error {
	path := containerdRuntime.namespacePath(instanceID)
	if processes, readError := containerdRuntime.host.leftovers.namespaceProcesses(path); readError == nil && len(processes) > 0 {
		return fmt.Errorf("a process still lives in %s: %w: %w", path, errLeftoverKept, cause)
	}
	return fmt.Errorf("an interrupted start left container %s: %w: %w", containerName, errLeftoverKept, cause)
}

// proveNeverStarted succeeds only when the mark and every reading agree that this container was created and
// never started (M374 D2). The container is returned when containerd still has it with its unstarted task.
func (containerdRuntime *ContainerdRuntime) proveNeverStarted(ctx context.Context, cleanup leftoverCleanup,
	mark startMark, containerName string, state leftoverState) (containerd.Container, error) {
	if mark.ContainerName != containerName || (cleanup.expected != "" && mark.ContainerName != cleanup.expected) {
		return nil, fmt.Errorf("the mark speaks for container %s", mark.ContainerName)
	}
	if _, recorded, readError := containerdRuntime.readRecord(cleanup.instanceID); readError != nil || !recorded {
		return nil, errors.Join(errors.New("no network record names its namespace"), readError)
	}
	created, containerError := containerdRuntime.proveNoOtherContainer(ctx, cleanup.instanceID, mark, containerName)
	if containerError != nil {
		return nil, containerError
	}
	if processError := containerdRuntime.proveOnlyRuntimeInit(cleanup.instanceID, state); processError != nil {
		return nil, processError
	}
	return created, containerdRuntime.proveRuntimeState(mark, state)
}

// proveNoOtherContainer succeeds when a complete reading of containerd shows no other container that uses the
// namespace, and of the instance none, or only its own without a task or with the mark's unstarted one.
func (containerdRuntime *ContainerdRuntime) proveNoOtherContainer(ctx context.Context, instanceID string,
	mark startMark, containerName string) (containerd.Container, error) {
	reports, readError := containerdRuntime.readContainerdMounts(ctx)
	if readError == nil {
		readError = unreadableReport(reports)
	}
	if readError != nil {
		return nil, readError
	}
	for _, report := range reports {
		own := report.Namespace == containerdNamespace && report.ContainerName == containerName
		if !own && (isContainerOf(report, instanceID) || (report.NetworkNamespacePath != "" &&
			containerdRuntime.isNamespaceOf(report.NetworkNamespacePath, instanceID))) {
			return nil, fmt.Errorf("%w: %s", errContainerExists, report.DisplayName())
		}
	}
	namespacedCtx := containerdRuntime.containerdContext(ctx)
	containers, states, lookupError := containerdRuntime.ownContainers(namespacedCtx, instanceID)
	if lookupError != nil {
		return nil, lookupError
	}
	var created containerd.Container
	for index, container := range containers {
		switch {
		case states[index].task == nil:
		case states[index].status.Status != containerd.Created || container.ID() != containerName:
			return nil, fmt.Errorf("%w with a task: %s", errContainerExists, container.ID())
		default:
			if attemptError := containerdRuntime.proveAttempt(namespacedCtx, container, mark); attemptError != nil {
				return nil, attemptError
			}
			created = container
		}
	}
	return created, nil
}

// errAnotherStart is a container that does not carry the mark's attempt number.
var errAnotherStart = errors.New("it is the container of another start than the mark's")

// proveAttempt succeeds when the container's own annotation is the mark's attempt number.
func (containerdRuntime *ContainerdRuntime) proveAttempt(namespacedCtx context.Context, container containerd.Container,
	mark startMark) error {
	containerSpec, specError := askContainerd(namespacedCtx, containerdRuntime.callTimeout,
		func(callContext context.Context) (*oci.Spec, error) { return container.Spec(callContext) })
	if specError != nil {
		return fmt.Errorf("read the specification of %s: %w", container.ID(), specError)
	}
	if containerSpec == nil || containerSpec.Annotations[startAttemptAnnotation] != mark.Attempt {
		return errAnotherStart
	}
	return nil
}

// proveOnlyRuntimeInit succeeds when every process of the namespace is in the container's cgroup, and every
// process of the cgroup is still runc's own init.
func (containerdRuntime *ContainerdRuntime) proveOnlyRuntimeInit(instanceID string, state leftoverState) error {
	path := containerdRuntime.namespacePath(instanceID)
	processes, readError := containerdRuntime.host.leftovers.namespaceProcesses(path)
	if readError != nil {
		return fmt.Errorf("whether a process uses %s is unknown: %w", path, readError)
	}
	for _, process := range processes {
		if !slices.Contains(state.processes, process) {
			return fmt.Errorf("process %d in the namespace is not the container's", process)
		}
	}
	for _, process := range state.processes {
		isInit, initError := containerdRuntime.host.leftovers.isRuntimeInit(process)
		if initError != nil || !isInit {
			return errors.Join(fmt.Errorf("process %d is not the runtime's waiting process", process), initError)
		}
	}
	return nil
}

// proveRuntimeState succeeds when runc's state belongs to the marked start, shows no workload and is old enough.
func (containerdRuntime *ContainerdRuntime) proveRuntimeState(mark startMark, state leftoverState) error {
	record := state.record
	switch {
	case !state.recorded:
		return errors.New("the runtime has no state of it")
	case record.attempt != mark.Attempt:
		return errAnotherStart
	case record.status == runtimeCreated && len(state.processes) == 1 && state.processes[0] == record.pid:
	case record.status == runtimeStopped && len(state.processes) == 0:
	default:
		return fmt.Errorf("the runtime's state is %q with %d processes", record.status, len(state.processes))
	}
	if age := containerdRuntime.host.now().Sub(record.created); age < leftoverMinimumAge {
		return fmt.Errorf("it is only %s old, containerd may still be cleaning up", age.Truncate(time.Second))
	}
	return nil
}

// removeLeftover ends the waiting process, through containerd when it still has the task, else by removing
// runc's state, and reads again: no process, cgroup or state may be left.
func (containerdRuntime *ContainerdRuntime) removeLeftover(ctx context.Context, containerName string,
	created containerd.Container) error {
	var removeError error
	if created != nil {
		removeError = containerdRuntime.removeContainer(containerdRuntime.containerdContext(ctx), created, 0)
	} else {
		removeError = containerdRuntime.host.leftovers.removeRuntimeRecord(ctx, containerName)
	}
	if removeError != nil {
		return &failedRemovalError{cause: removeError}
	}
	state, readError := containerdRuntime.readLeftoverState(ctx, containerName)
	if readError != nil {
		return &failedRemovalError{cause: readError}
	}
	if !state.gone() || state.cgroup {
		return &failedRemovalError{cause: fmt.Errorf("something of %s is left after its removal", containerName)}
	}
	return nil
}

// mountCheck is a judgement that waits for the mounts of its directories.
type mountCheck struct {
	hostPaths []string // hostPaths are the directories it depends on.
	// judge takes those of them that are mounted exclusive volumes, or why that is not known.
	judge func(mounted []string, readError error)
}

// exclusiveAmong returns those of the directories that are exclusive volumes'; without a filter all are.
func (containerdRuntime *ContainerdRuntime) exclusiveAmong(ctx context.Context, hostPaths []string) ([]string, error) {
	if len(hostPaths) == 0 || containerdRuntime.exclusivePaths == nil {
		return hostPaths, nil
	}
	exclusive, filterError := containerdRuntime.exclusivePaths(ctx, hostPaths)
	if filterError != nil {
		return nil, fmt.Errorf("which directories are exclusive volumes cannot be read: %w", filterError)
	}
	return exclusive, nil
}

// mountedAmong returns those of the directories that are mounted outside the machine's own mount namespace.
func (containerdRuntime *ContainerdRuntime) mountedAmong(ctx context.Context, hostPaths []string) ([]string, error) {
	if len(hostPaths) == 0 {
		return nil, nil
	}
	mounted, mountError := containerdRuntime.host.leftovers.mountedElsewhere(ctx, hostPaths)
	if mountError != nil {
		return nil, fmt.Errorf("the mounts cannot be read: %w", mountError)
	}
	return mounted, nil
}

// judgeByMounts asks once which of all the directories are exclusive volumes' and reads the mounts of those
// once, and judges every check from that. Nothing of it is kept; what cannot be read reaches who depends on it.
func (containerdRuntime *ContainerdRuntime) judgeByMounts(ctx context.Context, checks []mountCheck) {
	var all []string
	for _, check := range checks {
		all = append(all, check.hostPaths...)
	}
	exclusive, filterError := containerdRuntime.exclusiveAmong(ctx, unionOfPaths(all, nil))
	var mounted []string
	var mountError error
	if filterError == nil {
		mounted, mountError = containerdRuntime.mountedAmong(ctx, exclusive)
	}
	isExclusive, isMounted := setOf(exclusive), setOf(mounted)
	for _, check := range checks {
		own := pathsIn(check.hostPaths, isExclusive)
		switch {
		case len(check.hostPaths) > 0 && filterError != nil:
			check.judge(nil, filterError)
		case len(own) > 0 && mountError != nil:
			check.judge(nil, mountError)
		default:
			check.judge(pathsIn(own, isMounted), nil)
		}
	}
}

// setOf returns the paths as a set.
func setOf(paths []string) map[string]bool {
	set := make(map[string]bool, len(paths))
	for _, path := range paths {
		set[path] = true
	}
	return set
}

// pathsIn returns those of the paths that the set has, in their order.
func pathsIn(paths []string, set map[string]bool) []string {
	var found []string
	for _, path := range paths {
		if set[path] {
			found = append(found, path)
		}
	}
	return found
}

// confirmUnmounted succeeds when no exclusive volume among the directories is mounted outside the machine's own
// mount namespace; what cannot be read is no yes.
func (containerdRuntime *ContainerdRuntime) confirmUnmounted(ctx context.Context, hostPaths []string) error {
	exclusive, filterError := containerdRuntime.exclusiveAmong(ctx, hostPaths)
	if filterError != nil {
		return filterError
	}
	mounted, mountError := containerdRuntime.mountedAmong(ctx, exclusive)
	if mountError != nil {
		return mountError
	}
	if len(mounted) > 0 {
		return fmt.Errorf("an interrupted start's volume is still mounted: %s", strings.Join(mounted, " "))
	}
	return nil
}

// clearBeforeStart removes what an interrupted start left under the ID before a new container is made; until
// then the start waits. A removal that failed is tried again after the pauses releases have.
func (containerdRuntime *ContainerdRuntime) clearBeforeStart(ctx context.Context, spec Spec) *StartError {
	cleanup := leftoverCleanup{instanceID: spec.ID, expected: buildContainerName(spec.ServiceName, spec.ID)}
	suspected, suspectError := containerdRuntime.leftoverSuspected(ctx, cleanup)
	if suspectError == nil && !suspected {
		return nil
	}
	pauses, started := &containerdRuntime.leftoverPauses, time.Now()
	if suspectError == nil {
		suspectError = pauses.admitRelease(spec.ID, containerdRuntime.host.now(), containerdRuntime.releaseBudget)
	}
	if suspectError == nil {
		suspectError = containerdRuntime.cleanUpLeftover(ctx, cleanup, func() error { return nil })
		var failedRemoval *failedRemovalError
		switch {
		case errors.As(suspectError, &failedRemoval):
			pauses.charge(time.Since(started), containerdRuntime.host.now())
			pauses.noteFailedRelease(spec.ID, suspectError.Error(), true, containerdRuntime.host.now())
		default:
			pauses.forgetRelease(spec.ID)
		}
	}
	if suspectError == nil {
		return nil
	}
	return containerdRuntime.startWaitError(spec.ID, suspectError)
}

// leftoverSuspected is the first look: a mark, or something left under one of the names or for the instance. It
// only decides whether to judge; the judgement reads again under the lock.
func (containerdRuntime *ContainerdRuntime) leftoverSuspected(ctx context.Context, cleanup leftoverCleanup) (bool, error) {
	if _, marked, markError := containerdRuntime.readStartMark(cleanup.instanceID); marked || markError != nil {
		return true, nil
	}
	tasked, taskedError := containerdRuntime.taskedContainers(containerdRuntime.containerdContext(ctx), cleanup.instanceID)
	if taskedError != nil {
		return false, taskedError
	}
	// runc has a state of every container with a task: containerd's own running or exited one is no leftover.
	for _, name := range append(slices.Clone(cleanup.names), cleanup.expected) {
		if name == "" || tasked[name] {
			continue
		}
		state, stateError := containerdRuntime.readLeftoverState(ctx, name)
		if stateError != nil || !state.gone() {
			return stateError == nil, stateError
		}
	}
	forgotten, findError := containerdRuntime.forgottenOf(containerdRuntime.containerdContext(ctx), cleanup.instanceID)
	return len(forgotten) > 0, findError
}

// startWaitError is a start that waits, also for a container without a network of its own.
func (containerdRuntime *ContainerdRuntime) startWaitError(instanceID string, cause error) *StartError {
	if containerdRuntime.networkCIDR != "" {
		return networkWaitError(instanceID, cause)
	}
	return &StartError{ID: instanceID, Reason: cause.Error(), PreviousContainer: StartMustWait}
}
