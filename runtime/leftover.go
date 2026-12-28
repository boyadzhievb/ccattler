// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// leftover.go is what an interrupted container start can leave behind: runc's waiting process, its cgroup and
// runc's state, which containerd has forgotten (M374). Here it is found, reported and kept visible.
package runtime

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	// startAttemptAnnotation is the container annotation that carries a start's attempt number (M374 D2).
	startAttemptAnnotation = "io.ccattler.start-attempt"

	// leftoverMinimumAge is how old runc's state must be before it is removed: containerd's late cleanup by ID
	// ran 5 s after the interruption, three times its limit is waited (M374 D2).
	leftoverMinimumAge = 15 * time.Second
)

// runtimeStatusName is what runc says a container's state is.
type runtimeStatusName string

// The states of runc's that a leftover can be judged in.
const (
	runtimeCreated runtimeStatusName = "created" // runtimeCreated is waiting for the start of its workload.
	runtimeStopped runtimeStatusName = "stopped" // runtimeStopped has no process.
	runtimeRunning runtimeStatusName = "running" // runtimeRunning has a workload.
)

// runtimeRecord is what runc keeps about one container.
type runtimeRecord struct {
	status    runtimeStatusName // status is the state runc reports.
	pid       int               // pid is the container's first process, 0 without one.
	attempt   string            // attempt is the start's attempt number from the annotations, "" without one.
	created   time.Time         // created is when runc created the container.
	netnsPath string            // netnsPath is the network namespace it joins, "" without one.
	hostPaths []string          // hostPaths are the bind mount sources, sorted.
}

// leftoverHost is the machine as far as a leftover of an interrupted start lives on it.
type leftoverHost struct {
	// listRuntimeRecords names every container runc has a state of.
	listRuntimeRecords func() ([]string, error)
	// readRuntimeRecord reads one; false only when runc has none.
	readRuntimeRecord func(ctx context.Context, containerName string) (runtimeRecord, bool, error)
	// removeRuntimeRecord is "runc delete --force".
	removeRuntimeRecord func(ctx context.Context, containerName string) error
	// cgroupProcesses lists the processes of the container's cgroup; false without a cgroup.
	cgroupProcesses func(containerName string) ([]int, bool, error)
	// namespaceProcesses lists who lives in a network namespace.
	namespaceProcesses func(netnsPath string) ([]int, error)
	// isRuntimeInit reports whether the process is runc's own, waiting to start the workload.
	isRuntimeInit func(pid int) (bool, error)
	// mountedElsewhere returns those directories that are mounted outside the machine's own mount namespace.
	mountedElsewhere func(ctx context.Context, hostPaths []string) ([]string, error)
}

// leftoverState is what the machine shows of one container name, apart from containerd.
type leftoverState struct {
	processes []int         // processes are those of its cgroup.
	cgroup    bool          // cgroup says the cgroup exists.
	record    runtimeRecord // record is runc's state.
	recorded  bool          // recorded says runc has one.
}

// gone reports whether no process is left and runc has no state (M374 D4).
func (state leftoverState) gone() bool { return len(state.processes) == 0 && !state.recorded }

// readLeftoverState reads the cgroup and runc's state of the container name.
func (containerdRuntime *ContainerdRuntime) readLeftoverState(ctx context.Context, containerName string) (leftoverState, error) {
	var state leftoverState
	processes, cgroup, processError := containerdRuntime.host.leftovers.cgroupProcesses(containerName)
	if processError != nil {
		return state, fmt.Errorf("the processes of %s cannot be read: %w", containerName, processError)
	}
	record, recorded, recordError := containerdRuntime.host.leftovers.readRuntimeRecord(ctx, containerName)
	if recordError != nil {
		return state, fmt.Errorf("the runtime's state of %s cannot be read: %w", containerName, recordError)
	}
	return leftoverState{processes: processes, cgroup: cgroup, record: record, recorded: recorded}, nil
}

// forgottenContainer is one that containerd does not know and of which something is still there.
type forgottenContainer struct {
	instanceID string   // instanceID is its instance, "" when nothing names it.
	name       string   // name is the container's name.
	hostPaths  []string // hostPaths are the directories it has, or may have, mounted.
	readError  error    // readError says why it cannot be judged, nil when it can.
}

// findForgotten returns what is left of containers that containerd does not know, from runc's states and the
// marks. known are containerd's containers. A mark with nothing behind it is not reported.
func (containerdRuntime *ContainerdRuntime) findForgotten(ctx context.Context,
	known map[string]bool, alsoJudge ...mountCheck) ([]forgottenContainer, error) {
	candidates, readError := containerdRuntime.forgottenCandidates(known)
	if readError != nil {
		return nil, readError
	}
	return containerdRuntime.examineEach(ctx, candidates, alsoJudge...), nil
}

// forgottenCandidates names every container of a mark or a runc state, except the known ones; nothing is asked
// about any of them yet.
func (containerdRuntime *ContainerdRuntime) forgottenCandidates(
	known map[string]bool) (map[string]forgottenContainer, error) {
	names, listError := containerdRuntime.host.leftovers.listRuntimeRecords()
	if listError != nil {
		return nil, fmt.Errorf("list the runtime's states: %w", listError)
	}
	marked, markError := containerdRuntime.markedInstances()
	if markError != nil {
		return nil, markError
	}
	found := make(map[string]forgottenContainer)
	for _, instanceID := range marked {
		mark, _, readError := containerdRuntime.readStartMark(instanceID)
		name := mark.ContainerName
		if readError != nil {
			name = buildContainerName("", instanceID)
		}
		found[name] = forgottenContainer{instanceID: instanceID, name: name, hostPaths: mark.HostPaths, readError: readError}
	}
	for _, name := range names {
		if _, listed := found[name]; !listed && !strings.HasPrefix(name, initContainerNamePrefix) {
			found[name] = forgottenContainer{name: name}
		}
	}
	maps.DeleteFunc(found, func(name string, _ forgottenContainer) bool { return known[name] })
	return found, nil
}

// examineEach returns those candidates of which something is left, in the order of their names. Those that
// depend on mounts are judged from one reading, with the checks the caller adds (M374 D4).
func (containerdRuntime *ContainerdRuntime) examineEach(ctx context.Context,
	candidates map[string]forgottenContainer, alsoJudge ...mountCheck) []forgottenContainer {
	names := slices.Sorted(maps.Keys(candidates))
	examined := make([]forgottenContainer, len(names))
	left := make([]bool, len(names))
	checks := alsoJudge
	for index, name := range names {
		var byMounts bool
		examined[index], left[index], byMounts = containerdRuntime.examineForgotten(ctx, candidates[name])
		if byMounts {
			checks = append(checks, mountCheck{hostPaths: examined[index].hostPaths,
				judge: func(mounted []string, mountError error) {
					if mountError != nil {
						examined[index].readError, left[index] = mountError, true
						return
					}
					examined[index].hostPaths, left[index] = mounted, len(mounted) > 0
				}})
		}
	}
	containerdRuntime.judgeByMounts(ctx, checks)
	var forgotten []forgottenContainer
	for index, container := range examined {
		if left[index] {
			forgotten = append(forgotten, container)
		}
	}
	return forgotten
}

// examineForgotten completes one candidate and reports whether something of it is left: a process, a state of
// runc's, or an answer that cannot be read. byMounts says that only the mounts of its volumes can tell.
func (containerdRuntime *ContainerdRuntime) examineForgotten(ctx context.Context,
	container forgottenContainer) (examined forgottenContainer, left bool, byMounts bool) {
	state, stateError := containerdRuntime.readLeftoverState(ctx, container.name)
	if container.readError != nil { // a damaged mark: left only while something lives for the instance
		processes, processError := containerdRuntime.host.leftovers.namespaceProcesses(
			containerdRuntime.namespacePath(container.instanceID))
		return container, stateError != nil || !state.gone() || (processError == nil && len(processes) > 0), false
	}
	if stateError != nil {
		container.readError = stateError
		return container, true, false
	}
	if container.instanceID == "" {
		container.instanceID = instanceOfRecord(container.name, state.record)
	}
	container.hostPaths = unionOfPaths(container.hostPaths, state.record.hostPaths)
	if !state.gone() {
		return container, true, false
	}
	return container, false, true
}

// instanceOfRecord names the instance of a state without a mark: by the network namespace it joins, or by the
// name of a container without a service.
func instanceOfRecord(containerName string, record runtimeRecord) string {
	for _, name := range []string{filepath.Base(record.netnsPath), containerName} {
		instanceID, isNamed := strings.CutPrefix(name, namespaceNamePrefix)
		if isNamed && InstanceIDPattern.MatchString(instanceID) {
			return instanceID
		}
	}
	return ""
}

// unionOfPaths returns every path of both, sorted and without repeats.
func unionOfPaths(first []string, second []string) []string {
	union := slices.Concat(first, second)
	slices.Sort(union)
	return slices.Compact(union)
}

// forgottenOf returns what is left of the instance's containers that containerd does not know. containers are
// those containerd has for it.
func (containerdRuntime *ContainerdRuntime) forgottenOf(namespacedCtx context.Context,
	instanceID string) ([]forgottenContainer, error) {
	forgotten, findError := containerdRuntime.findUnlisted(namespacedCtx, nil)
	if findError != nil {
		return nil, findError
	}
	return slices.DeleteFunc(forgotten, func(container forgottenContainer) bool {
		return container.instanceID != instanceID
	}), nil
}

// findUnlisted is findForgotten with containerd asked for every container of the own namespace, only when
// there is a candidate besides the listed ones. A container containerd has is asked nothing of runc.
func (containerdRuntime *ContainerdRuntime) findUnlisted(namespacedCtx context.Context,
	listed map[string]bool) ([]forgottenContainer, error) {
	candidates, readError := containerdRuntime.forgottenCandidates(listed)
	if readError != nil || len(candidates) == 0 {
		return nil, readError
	}
	containers, listError := containerdRuntime.listContainers(namespacedCtx)
	if listError != nil {
		return nil, fmt.Errorf("list containers: %w", listError)
	}
	for _, container := range containers {
		delete(candidates, container.ID())
	}
	return containerdRuntime.examineEach(namespacedCtx, candidates), nil
}

// leftoverStatus is the status of an instance of which only a leftover is there.
func leftoverStatus(container forgottenContainer) Status {
	status := Status{ID: container.instanceID, Leftover: true}
	if container.readError != nil {
		status.StateUnknown, status.Error = true, container.readError.Error()
	}
	return status
}

// forgottenMounts reports a forgotten container in the mount report: its directories count as used by a live
// process until nothing is left of it (M374 D4).
func forgottenMounts(container forgottenContainer) ContainerMounts {
	return ContainerMounts{InstanceID: container.instanceID, LabelledInstanceID: container.instanceID,
		ContainerName: container.name, Namespace: containerdNamespace, HostPaths: container.hostPaths,
		Unreadable: container.readError != nil}
}

// errLeftoverKept is why a start that cannot clean up its leftover waits; the cause says which proof is missing.
var errLeftoverKept = errors.New("what an interrupted start left is kept")
