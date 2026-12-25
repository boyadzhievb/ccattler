// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// network_namespace.go bounds the creation of a network namespace: one that hangs holds only its own instance
// (M360 D13).
package runtime

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
)

// networkNamespaceTimeout bounds the wait for a namespace.
const networkNamespaceTimeout = 10 * time.Second

// errNamespaceCreationPending means an earlier creation for the ID has not ended.
var errNamespaceCreationPending = errors.New("an earlier creation of its network namespace has not ended")

// namespaceCreation is the state of one creation, guarded by the runtime's mutex.
type namespaceCreation struct {
	finished  bool // finished is true when the operation returned.
	abandoned bool // abandoned is true when its caller stopped waiting.
}

// creationPending reports whether a creation for the ID has not ended.
func (containerdRuntime *ContainerdRuntime) creationPending(instanceID string) bool {
	containerdRuntime.mutex.Lock()
	defer containerdRuntime.mutex.Unlock()
	return containerdRuntime.creations[instanceID] != nil
}

// createNamespaceWithin creates the instance's namespace or gives up after the limit. An operation given up on
// stays noted until it ended, and a namespace it still creates is removed.
func (containerdRuntime *ContainerdRuntime) createNamespaceWithin(ctx context.Context, instanceID string, path string) error {
	creation := &namespaceCreation{}
	containerdRuntime.mutex.Lock()
	if containerdRuntime.creations[instanceID] != nil {
		containerdRuntime.mutex.Unlock()
		return errNamespaceCreationPending
	}
	if containerdRuntime.creations == nil {
		containerdRuntime.creations = make(map[string]*namespaceCreation)
	}
	containerdRuntime.creations[instanceID] = creation
	containerdRuntime.mutex.Unlock()

	result := make(chan error, 1)
	go containerdRuntime.runNamespaceCreation(instanceID, path, creation, result)
	limit := time.NewTimer(containerdRuntime.namespaceTimeout)
	defer limit.Stop()
	select {
	case createError := <-result:
		return createError
	case <-ctx.Done():
	case <-limit.C:
	}
	containerdRuntime.mutex.Lock()
	finished := creation.finished
	creation.abandoned = !finished
	containerdRuntime.mutex.Unlock()
	if finished {
		return <-result
	}
	return fmt.Errorf("%w: waited %s", errNamespaceCreationPending, containerdRuntime.namespaceTimeout)
}

// runNamespaceCreation runs the operation and, when nobody waits any more, removes what it made.
func (containerdRuntime *ContainerdRuntime) runNamespaceCreation(instanceID string, path string,
	creation *namespaceCreation, result chan<- error) {
	createError := containerdRuntime.host.createNamespace(path)
	containerdRuntime.mutex.Lock()
	creation.finished = true
	abandoned := creation.abandoned
	containerdRuntime.mutex.Unlock()
	if abandoned && createError == nil {
		if removeError := containerdRuntime.host.removeNamespace(path); removeError != nil {
			logging.Default().Warn("a late network namespace is not removed", "instance", instanceID, "error", removeError.Error())
		}
	}
	containerdRuntime.mutex.Lock()
	delete(containerdRuntime.creations, instanceID)
	containerdRuntime.mutex.Unlock()
	result <- createError
}
