// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// leftover_fake_test.go is what an interrupted start leaves on the fake machine, as seen on cca-iso with
// containerd 2.2.2 and runc 1.4.0: runc's waiting process, its cgroup and runc's state (M374).
package runtime

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"time"

	containerd "github.com/containerd/containerd/v2/client"
	"github.com/containerd/errdefs"
)

// taskKilled makes the agent process die while containerd creates the task, leaving the leftover behind.
const taskKilled = "task-leftover"

// strayPID is the PID of a process that belongs to no container.
const strayPID = 9999

// The readings of a leftover that can be made to fail.
const (
	unreadableRecords   = "records"
	unreadableRecord    = "record"
	unreadableCgroup    = "cgroup"
	unreadableProcesses = "namespace-processes"
	unreadableInit      = "init"
	unreadableMounts    = "mounts"
)

// errUnreadable is the error of a reading that is made to fail.
var errUnreadable = errors.New("permission denied")

// fakeLeftover is one container as runc and the kernel know it.
type fakeLeftover struct {
	record  runtimeRecord // record is runc's state.
	pid     int           // pid is its process.
	alive   bool          // alive says the process lives.
	notInit bool          // notInit says the process is no longer runc's own init.
	stated  bool          // stated says runc has a state of it.
	cgroup  bool          // cgroup says its cgroup exists.
}

// fakeLeftovers are the leftovers of a fake machine, all guarded by the machine's mutex.
type fakeLeftovers struct {
	left          map[string]*fakeLeftover // left are the containers runc knows, by name.
	unreadable    map[string]bool          // unreadable names the readings that fail.
	mounted       map[string]bool          // mounted are the host paths mounted outside the machine's namespace.
	removeFails   bool                     // removeFails makes "runc delete" fail.
	snapshots     map[string]bool          // snapshots are containerd's, by key.
	snapshotFails bool                     // snapshotFails has a snapshot's removal fail.
	snapshotStays bool                     // snapshotStays has a removal report success and keep the snapshot.
	snapshotCalls int                      // snapshotCalls counts the removals asked for.
	removalLeaves bool                     // removalLeaves has a removal report success and change nothing.
	cgroupStays   bool                     // cgroupStays has a removal leave the empty cgroup.
	removals      []string                 // removals are the names "runc delete" was asked for.
	stuck         string                   // stuck names the step that only ends with its context.
	pids          int                      // pids numbers the processes.
	// keepsContainer says containerd keeps the container of a killed creation, without a task.
	keepsContainer bool
}

// newFakeLeftovers returns a machine's leftovers: none.
func newFakeLeftovers() fakeLeftovers {
	return fakeLeftovers{left: map[string]*fakeLeftover{}, unreadable: map[string]bool{}, mounted: map[string]bool{}, pids: 100}
}

// leaveBehind is what a cancelled creation of a task leaves: the process, its cgroup and runc's state.
func (machine *fakeMachine) leaveBehind(container *fakeContainer) {
	now := machine.now()
	machine.mutex.Lock()
	defer machine.mutex.Unlock()
	machine.pids++
	machine.left[container.name] = &fakeLeftover{pid: machine.pids, alive: true, stated: true, cgroup: true,
		record: runtimeRecord{status: runtimeCreated, pid: machine.pids, attempt: container.attempt, created: now,
			netnsPath: container.netnsPath, hostPaths: slices.Clone(container.hostPaths)}}
}

// forget drops the container and its snapshot from containerd.
func (machine *fakeMachine) forget(name string) {
	machine.dropSnapshot(name + "-snap")
	machine.store.mutex.Lock()
	defer machine.store.mutex.Unlock()
	delete(machine.store.containers, name)
}

// dieAtTaskCreation ends the calling goroutine, as the kill of the agent process does: the leftover stays,
// containerd knows nothing of the container, and only what the kernel releases is released.
func (machine *fakeMachine) dieAtTaskCreation(container *fakeContainer) {
	machine.leaveBehind(container)
	if !machine.keepsContainer {
		machine.forget(container.name)
	}
	goruntime.Goexit()
}

// interrupt starts the instance in an agent process that is killed while the task is created.
func (machine *fakeMachine) interrupt(spec Spec) {
	machine.mutex.Lock()
	machine.dies = taskKilled
	machine.mutex.Unlock()
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_ = machine.newRuntime().Start(context.Background(), spec)
	}()
	<-ended
}

// leftoverOf returns the leftover of the instance of service web, nil without one.
func (machine *fakeMachine) leftoverOf(name string) *fakeLeftover {
	machine.mutex.Lock()
	defer machine.mutex.Unlock()
	return machine.left[name]
}

// removalCount is how often "runc delete" was asked.
func (machine *fakeMachine) removalCount() int {
	machine.mutex.Lock()
	defer machine.mutex.Unlock()
	return len(machine.removals)
}

// change runs a change of the machine's leftovers under its mutex.
func (machine *fakeMachine) change(change func()) {
	machine.mutex.Lock()
	defer machine.mutex.Unlock()
	change()
}

// failReading returns the error of a reading that is to fail.
func (machine *fakeMachine) failReading(reading string) error {
	if machine.unreadable[reading] {
		return errUnreadable
	}
	return nil
}

// taskPID is the process of a running task that containerd has.
const taskPID = 7000

// stateOfTask is runc's state of a container that containerd has with a task, as runc keeps one for each.
func (machine *fakeMachine) stateOfTask(name string) (runtimeRecord, []int, bool) {
	if machine.store == nil {
		return runtimeRecord{}, nil, false
	}
	machine.store.mutex.Lock()
	defer machine.store.mutex.Unlock()
	container := machine.store.containers[name]
	if container == nil || container.task == nil {
		return runtimeRecord{}, nil, false
	}
	record := runtimeRecord{status: runtimeStopped, attempt: container.attempt, netnsPath: container.netnsPath,
		hostPaths: slices.Clone(container.hostPaths)}
	switch container.task.status {
	case containerd.Running:
		record.status = runtimeRunning
	case containerd.Created:
		record.status = runtimeCreated
	case containerd.Paused:
		record.status = "paused"
	default:
		return record, nil, true
	}
	record.pid = taskPID
	return record, []int{taskPID}, true
}

// stateOfCreatedTask is the state of a container whose task is created and not started, if there is one.
func (machine *fakeMachine) stateOfCreatedTask() (runtimeRecord, []int, bool) {
	for _, name := range machine.taskNames() {
		if record, processes, tasked := machine.stateOfTask(name); tasked && record.status == runtimeCreated {
			return record, processes, true
		}
	}
	return runtimeRecord{}, nil, false
}

// taskNames are the containers that have a task.
func (machine *fakeMachine) taskNames() []string {
	if machine.store == nil {
		return nil
	}
	machine.store.mutex.Lock()
	defer machine.store.mutex.Unlock()
	var names []string
	for name, container := range machine.store.containers {
		if container.task != nil && !strings.Contains(name, "/") { // another namespace has its own states
			names = append(names, name)
		}
	}
	return names
}

// leftoverHost returns the leftovers as a runtime sees them.
func (machine *fakeMachine) leftoverHost() leftoverHost {
	return leftoverHost{
		listRuntimeRecords: func() ([]string, error) {
			names := machine.taskNames()
			machine.mutex.Lock()
			defer machine.mutex.Unlock()
			for _, name := range slices.Sorted(maps.Keys(machine.left)) {
				if machine.left[name].stated {
					names = append(names, name)
				}
			}
			slices.Sort(names)
			return slices.Compact(names), machine.failReading(unreadableRecords)
		},
		readRuntimeRecord: func(_ context.Context, name string) (runtimeRecord, bool, error) {
			taskRecord, _, tasked := machine.stateOfTask(name)
			machine.mutex.Lock()
			defer machine.mutex.Unlock()
			left := machine.left[name]
			if failure := machine.failReading(unreadableRecord); failure == nil && left == nil && tasked {
				return taskRecord, true, nil
			}
			if failure := machine.failReading(unreadableRecord); failure != nil || left == nil || !left.stated {
				return runtimeRecord{}, false, failure
			}
			return left.record, true, nil
		},
		removeRuntimeRecord: func(_ context.Context, name string) error {
			machine.mutex.Lock()
			defer machine.mutex.Unlock()
			machine.removals = append(machine.removals, name)
			if machine.removeFails {
				return fmt.Errorf("runc delete %s: device or resource busy", name)
			}
			switch {
			case machine.cgroupStays:
				machine.left[name].alive, machine.left[name].stated = false, false
			case !machine.removalLeaves:
				delete(machine.left, name)
			}
			return nil
		},
		cgroupProcesses: func(name string) ([]int, bool, error) {
			_, taskProcesses, tasked := machine.stateOfTask(name)
			machine.mutex.Lock()
			defer machine.mutex.Unlock()
			left := machine.left[name]
			if failure := machine.failReading(unreadableCgroup); failure == nil && left == nil && tasked {
				return taskProcesses, true, nil
			}
			if failure := machine.failReading(unreadableCgroup); failure != nil || left == nil || !left.cgroup {
				return nil, false, failure
			}
			if !left.alive {
				return nil, true, nil
			}
			return []int{left.pid}, true, nil
		},
		namespaceProcesses: func(path string) ([]int, error) {
			machine.mutex.Lock()
			defer machine.mutex.Unlock()
			var processes []int
			for _, left := range machine.left {
				if left.alive && left.record.netnsPath == path {
					processes = append(processes, left.pid)
				}
			}
			if machine.processes[path] {
				processes = append(processes, strayPID)
			}
			slices.Sort(processes)
			return processes, machine.failReading(unreadableProcesses)
		},
		isRuntimeInit: func(pid int) (bool, error) {
			_, _, created := machine.stateOfCreatedTask()
			machine.mutex.Lock()
			defer machine.mutex.Unlock()
			isInit := pid == taskPID && created
			for _, left := range machine.left {
				isInit = isInit || (left.pid == pid && left.alive && !left.notInit)
			}
			return isInit, machine.failReading(unreadableInit)
		},
		mountedElsewhere: func(_ context.Context, hostPaths []string) ([]string, error) {
			machine.mutex.Lock()
			defer machine.mutex.Unlock()
			var mounted []string
			for _, path := range hostPaths {
				if machine.mounted[path] {
					mounted = append(mounted, path)
				}
			}
			return mounted, machine.failReading(unreadableMounts)
		},
	}
}

// startDirectory is where the fake machine keeps the marks.
func (machine *fakeMachine) startDirectory() string { return filepath.Join(machine.root, "starts") }

// markPath is the mark's file of the instance.
func (machine *fakeMachine) markPath(instanceID string) string {
	return filepath.Join(machine.startDirectory(), instanceID+".json")
}

// marked reports whether the instance has a mark.
func (machine *fakeMachine) marked(instanceID string) bool {
	_, statError := os.Stat(machine.markPath(instanceID))
	return statError == nil
}

// stall blocks a step that is to end only with its context, and reports whether it was one.
func (machine *fakeMachine) stall(ctx context.Context, step string) bool {
	machine.mutex.Lock()
	stuck := machine.stuck == step
	machine.mutex.Unlock()
	if stuck {
		select {
		case <-ctx.Done():
		case <-time.After(10 * time.Second):
		}
	}
	return stuck
}

// snapshotLeftovers returns the leftovers at this moment.
func (machine *fakeMachine) snapshotLeftovers() []fakeLeftover {
	machine.mutex.Lock()
	defer machine.mutex.Unlock()
	var left []fakeLeftover
	for _, found := range machine.left {
		left = append(left, *found)
	}
	return left
}

// noLeftovers is a machine on which nothing is left of any container.
func noLeftovers() leftoverHost {
	machine := &fakeMachine{fakeLeftovers: newFakeLeftovers()}
	return machine.leftoverHost()
}

// prepareSnapshot makes the snapshot of a new container; a key can be used once.
func (machine *fakeMachine) prepareSnapshot(key string) error {
	machine.mutex.Lock()
	defer machine.mutex.Unlock()
	if machine.snapshots[key] {
		return fmt.Errorf("snapshot %q: %w", key, errdefs.ErrAlreadyExists)
	}
	if machine.snapshots == nil {
		machine.snapshots = make(map[string]bool)
	}
	machine.snapshots[key] = true
	return nil
}

// dropSnapshot deletes the snapshot.
func (machine *fakeMachine) dropSnapshot(key string) {
	machine.mutex.Lock()
	defer machine.mutex.Unlock()
	delete(machine.snapshots, key)
}

// hasSnapshot says whether containerd has the snapshot.
func (machine *fakeMachine) hasSnapshot(_ context.Context, key string) (bool, error) {
	machine.mutex.Lock()
	defer machine.mutex.Unlock()
	return machine.snapshots[key], nil
}

// removeSnapshot removes the snapshot, or does what the knobs say.
func (machine *fakeMachine) removeSnapshot(ctx context.Context, key string) error {
	if machine.stall(ctx, "snapshot-remove") {
		return ctx.Err()
	}
	machine.mutex.Lock()
	defer machine.mutex.Unlock()
	machine.snapshotCalls++
	if machine.snapshotFails {
		return errors.New("snapshot is busy")
	}
	if !machine.snapshotStays {
		delete(machine.snapshots, key)
	}
	return nil
}

// Snapshot reports whether the snapshot exists.
func (machine *fakeMachine) Snapshot(key string) bool {
	found, _ := machine.hasSnapshot(context.Background(), key)
	return found
}

// InterruptBeforeContainer starts the instance in an agent process that is killed after the snapshot was made
// and before the container was written.
func (machine *fakeMachine) InterruptBeforeContainer(spec Spec) {
	machine.change(func() {
		machine.onStep = func(step string) {
			if step == "snapshot" {
				goruntime.Goexit()
			}
		}
	})
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_ = machine.newRuntime().Start(context.Background(), spec)
	}()
	<-ended
	machine.change(func() { machine.onStep = nil })
}
