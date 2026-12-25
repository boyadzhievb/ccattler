// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package runtime

import "slices"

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
