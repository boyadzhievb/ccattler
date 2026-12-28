// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package runtime

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"slices"
	"time"

	containerd "github.com/containerd/containerd/v2/client"
)

// The fake containerd store, for the tests in package runtime_test that drive it through the agent.

// NewFakeContainerd returns an empty fake store and a ContainerdRuntime that reads it.
var NewFakeContainerd = newFakeContainerd

// FakeContainerd is the fake containerd store.
type FakeContainerd = fakeContainerd

// Put adds a running container of the own namespace with the ID, labels and mounted host paths.
func (fake *fakeContainerd) Put(containerID string, labels map[string]string, hostPaths ...string) {
	fake.PutIn(containerdNamespace, containerID, labels, hostPaths...)
}

// PutIn adds a running container to a namespace, as anyone on the machine can.
func (fake *fakeContainerd) PutIn(namespace string, containerID string, labels map[string]string, hostPaths ...string) {
	container := fake.add(containerID, hostPaths...)
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	delete(fake.containers, container.name)
	container.name, container.labels, container.namespace = containerID, labels, namespace
	container.instanceID = labels[containerLabelInstanceID]
	fake.containers[containerKey(namespace, containerID)] = container
}

// Remove takes a container of the own namespace away.
func (fake *fakeContainerd) Remove(containerID string) {
	fake.RemoveIn(containerdNamespace, containerID)
}

// RemoveIn takes a container of a namespace away.
func (fake *fakeContainerd) RemoveIn(namespace string, containerID string) {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	delete(fake.containers, containerKey(namespace, containerID))
}

// FailNamespaces makes the list of namespaces fail, or work again.
func (fake *fakeContainerd) FailNamespaces(failing bool) { fake.fail(failNamespaceList, failing) }

// FailListOf makes the container list of one namespace fail, or work again.
func (fake *fakeContainerd) FailListOf(namespace string, failing bool) {
	fake.fail(failList+":"+namespace, failing)
}

// BreakIn makes the specification of a container of a namespace unreadable.
func (fake *fakeContainerd) BreakIn(namespace string, containerID string) {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	fake.containers[containerKey(namespace, containerID)].noSpec = true
}

// Writes returns the namespaces of the writes outside the own one.
func (fake *fakeContainerd) Writes() []string {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	return slices.Clone(fake.writes)
}

// Running counts the containers with a running process that mount the host path.
func (fake *fakeContainerd) Running(hostPath string) int {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	count := 0
	for _, container := range fake.containers {
		for _, mounted := range container.hostPaths {
			if mounted == hostPath && container.task != nil && container.task.status == "running" {
				count++
			}
		}
	}
	return count
}

// FailTaskLookup makes looking up a container's task fail, or work again.
func (fake *fakeContainerd) FailTaskLookup(failing bool) { fake.fail(failTaskLookup, failing) }

// The fake machine of the network tests, for the tests in package runtime_test that drive it through the agent.

// FakeMachine is the machine whose plugins behave as the real ones.
type FakeMachine = fakeMachine

// NewFakeMachine returns an empty machine.
var NewFakeMachine = newFakeMachine

// NewRuntime returns the runtime of a new agent process on the machine.
func (machine *fakeMachine) NewRuntime() *ContainerdRuntime { return machine.newRuntime() }

// Holds lists everything the machine has of the ID.
func (machine *fakeMachine) Holds(instanceID string) []string { return machine.holds(instanceID) }

// Address returns the addresses reserved for the ID.
func (machine *fakeMachine) Address(instanceID string) []string {
	return machine.reservations(instanceID)
}

// Adds counts the plugin's add calls for the ID.
func (machine *fakeMachine) Adds(instanceID string) int {
	machine.mutex.Lock()
	defer machine.mutex.Unlock()
	count := 0
	for _, entry := range machine.log {
		if entry == "add "+instanceID {
			count++
		}
	}
	return count
}

// Exit ends the process of the instance's container.
func (machine *fakeMachine) Exit(instanceID string) { machine.exit(instanceID) }

// PowerOff is a hard power loss.
func (machine *fakeMachine) PowerOff() { machine.powerOff() }

// Leftover leaves what an earlier version left of a container that is gone.
func (machine *fakeMachine) Leftover(instanceID string) { machine.leftover(instanceID) }

// Stranger puts a namespace with the ID's name and no record on the machine.
func (machine *fakeMachine) Stranger(instanceID string) string {
	path := machine.namespace(instanceID)
	if writeError := os.WriteFile(path, nil, 0o600); writeError != nil {
		machine.t.Error(writeError)
	}
	return path
}

// Unstranger removes it again.
func (machine *fakeMachine) Unstranger(instanceID string) {
	_ = os.Remove(machine.namespace(instanceID))
}

// BreakPlugin makes the delete of one ID never return; false makes it work again.
func (machine *fakeMachine) BreakPlugin(instanceID string, hangs bool) {
	machine.mutex.Lock()
	defer machine.mutex.Unlock()
	delete(machine.plugin, instanceID)
	if hangs {
		machine.plugin[instanceID] = pluginHangs
	}
}

// FailPlugin makes the delete of one ID fail without releasing, or work again.
func (machine *fakeMachine) FailPlugin(instanceID string, fails bool) {
	machine.mutex.Lock()
	defer machine.mutex.Unlock()
	delete(machine.plugin, instanceID)
	if fails {
		machine.plugin[instanceID] = pluginFails
	}
}

// LimitAddresses gives the allocator a smaller range.
func (machine *fakeMachine) LimitAddresses(count int) {
	machine.mutex.Lock()
	defer machine.mutex.Unlock()
	machine.rangeSize = count
}

// Advance moves the machine's time forward.
func (machine *fakeMachine) Advance(duration time.Duration) { machine.advance(duration) }

// Containerd returns the machine's containerd.
func (machine *fakeMachine) Containerd() *FakeContainerd { return machine.store }

// Silence makes no container answer a connect, or answer again.
func (machine *fakeMachine) Silence(silent bool) {
	var silence error
	if silent {
		silence = context.DeadlineExceeded
	}
	machine.setDialError(silence)
}

// Deletes counts the plugin's delete calls for the ID.
func (machine *fakeMachine) Deletes(instanceID string) int { return machine.deletes(instanceID) }

// Interrupt starts the spec in an agent process that is killed while the task is created.
func (machine *fakeMachine) Interrupt(spec Spec) { machine.interrupt(spec) }

// KeepContainer says whether containerd keeps the container of a killed creation.
func (machine *fakeMachine) KeepContainer(keeps bool) {
	machine.change(func() { machine.keepsContainer = keeps })
}

// OnStep runs the hook at every step of a start and a release.
func (machine *fakeMachine) OnStep(hook func(step string)) {
	machine.change(func() { machine.onStep = hook })
}

// TaskRunning reports whether containerd has the container with a running task.
func (machine *fakeMachine) TaskRunning(name string) bool {
	machine.store.mutex.Lock()
	defer machine.store.mutex.Unlock()
	container := machine.store.containers[name]
	return container != nil && container.task != nil && container.task.status == containerd.Running
}

// Alive reports whether the process left of the container still lives.
func (machine *fakeMachine) Alive(name string) bool {
	left := machine.leftoverOf(name)
	return left != nil && left.alive
}

// EndLeftover ends the leftover as a person or a restart of the machine does.
func (machine *fakeMachine) EndLeftover(name string) {
	machine.change(func() { delete(machine.left, name) })
}

// Mount says whether the host path is mounted in another mount namespace.
func (machine *fakeMachine) Mount(path string, mounted bool) {
	machine.change(func() { machine.mounted[path] = mounted })
}

// Unreadable makes a reading of leftovers fail, or work again.
func (machine *fakeMachine) Unreadable(reading string, failing bool) {
	machine.change(func() { machine.unreadable[reading] = failing })
}

// ForgetMark removes the instance's mark, as if an earlier version had started it.
func (machine *fakeMachine) ForgetMark(instanceID string) error {
	if removeError := os.Remove(machine.markPath(instanceID)); !errors.Is(removeError, fs.ErrNotExist) {
		return removeError
	}
	return nil
}

// FailContainerList makes the list of containers fail, or work again.
func (machine *fakeMachine) FailContainerList(failing bool) { machine.store.fail(failList, failing) }

// FailContainerDelete makes the removal of containers fail, or work again.
func (machine *fakeMachine) FailContainerDelete(failing bool) {
	machine.store.fail(failContainerDelete, failing)
}

// KillAt starts the spec in an agent process that dies at the step.
func (machine *fakeMachine) KillAt(step string, spec Spec) {
	machine.change(func() { machine.dies = step })
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		defer func() { _ = recover() }()
		_ = machine.newRuntime().Start(context.Background(), spec)
	}()
	<-ended
	machine.change(func() { machine.dies = "" })
}

// TaskInfo returns the status and number of signals of the container's task, and the task itself.
func (machine *fakeMachine) TaskInfo(name string) (containerd.ProcessStatus, int, any) {
	machine.store.mutex.Lock()
	defer machine.store.mutex.Unlock()
	container := machine.store.containers[name]
	if container == nil || container.task == nil {
		return "", 0, nil
	}
	return container.task.status, len(container.task.signals), container.task
}

// Pause suspends the container's task, as an operator can.
func (machine *fakeMachine) Pause(name string) {
	machine.store.mutex.Lock()
	defer machine.store.mutex.Unlock()
	machine.store.containers[name].task.status = containerd.Paused
}

// HasContainer reports whether containerd has a container of the name.
func (machine *fakeMachine) HasContainer(name string) bool {
	machine.store.mutex.Lock()
	defer machine.store.mutex.Unlock()
	return machine.store.containers[name] != nil
}
