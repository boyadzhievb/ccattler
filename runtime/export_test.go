// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package runtime

// The fake containerd store, for the tests in package runtime_test that drive it through the agent.

// NewFakeContainerd returns an empty fake store and a ContainerdRuntime that reads it.
var NewFakeContainerd = newFakeContainerd

// FakeContainerd is the fake containerd store.
type FakeContainerd = fakeContainerd

// Put adds a running container with the ID, labels and mounted host paths, as anyone on the machine can.
func (fake *fakeContainerd) Put(containerID string, labels map[string]string, hostPaths ...string) {
	container := fake.add(containerID, hostPaths...)
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	delete(fake.containers, container.name)
	container.name, container.labels = containerID, labels
	container.instanceID = labels[containerLabelInstanceID]
	fake.containers[containerID] = container
}

// Remove takes a container away.
func (fake *fakeContainerd) Remove(containerID string) {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	delete(fake.containers, containerID)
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
