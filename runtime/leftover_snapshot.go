// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// leftover_snapshot.go removes the snapshot of a marked container that does not exist. containerd makes it
// before the container, so an interrupted or failed creation leaves it, and its key is taken (M374 D4).
package runtime

import (
	"context"
	"fmt"

	containerd "github.com/containerd/containerd/v2/client"
	"github.com/containerd/containerd/v2/core/containers"
	"github.com/containerd/containerd/v2/core/snapshots"
	"github.com/containerd/containerd/v2/defaults"
	"github.com/containerd/errdefs"
)

// containerSnapshotKey is the key of the snapshot of the container with that name.
func containerSnapshotKey(containerName string) string {
	return containerName + "-snap"
}

// snapshotService is the snapshotter that new containers of the namespace get their snapshots from.
func (containerdRuntime *ContainerdRuntime) snapshotService(namespacedCtx context.Context) (snapshots.Snapshotter, error) {
	name, labelError := containerdRuntime.client.GetLabel(namespacedCtx, defaults.DefaultSnapshotterNSLabel)
	if labelError != nil {
		return nil, fmt.Errorf("read the snapshotter's name: %w", labelError)
	}
	if name == "" {
		name = defaults.DefaultSnapshotter
	}
	return containerdRuntime.client.SnapshotService(name), nil
}

// hasSnapshot reports whether containerd has the snapshot; only "not found" means it has not.
func (containerdRuntime *ContainerdRuntime) hasSnapshot(namespacedCtx context.Context, key string) (bool, error) {
	service, serviceError := containerdRuntime.snapshotService(namespacedCtx)
	if serviceError != nil {
		return false, serviceError
	}
	_, statError := service.Stat(namespacedCtx, key)
	if errdefs.IsNotFound(statError) {
		return false, nil
	}
	return statError == nil, statError
}

// removeSnapshot removes the snapshot; one that is not there is removed.
func (containerdRuntime *ContainerdRuntime) removeSnapshot(namespacedCtx context.Context, key string) error {
	service, serviceError := containerdRuntime.snapshotService(namespacedCtx)
	if serviceError != nil {
		return serviceError
	}
	if removeError := service.Remove(namespacedCtx, key); removeError != nil && !errdefs.IsNotFound(removeError) {
		return removeError
	}
	return nil
}

// snapshotInUse reports whether any container of the namespace names the snapshot as its own.
func (containerdRuntime *ContainerdRuntime) snapshotInUse(namespacedCtx context.Context, key string) (bool, error) {
	all, listError := containerdRuntime.listContainers(namespacedCtx)
	if listError != nil {
		return false, fmt.Errorf("list the containers that may use snapshot %s: %w", key, listError)
	}
	for _, container := range all {
		info, infoError := askContainerd(namespacedCtx, containerdRuntime.callTimeout,
			func(callContext context.Context) (containers.Container, error) {
				return container.Info(callContext, containerd.WithoutRefreshedMetadata)
			})
		if errdefs.IsNotFound(infoError) {
			continue
		}
		if infoError != nil {
			return false, fmt.Errorf("which snapshot %s uses cannot be read: %w", container.ID(), infoError)
		}
		if info.SnapshotKey == key {
			return true, nil
		}
	}
	return false, nil
}

// removeMarkedSnapshot removes the marked container's snapshot and confirms it gone. While a container uses it,
// it is that container's and stays. The caller holds the start lock and has read the mark under it.
func (containerdRuntime *ContainerdRuntime) removeMarkedSnapshot(ctx context.Context, containerName string) error {
	namespacedCtx := containerdRuntime.containerdContext(ctx)
	key := containerSnapshotKey(containerName)
	used, useError := containerdRuntime.snapshotInUse(namespacedCtx, key)
	if useError != nil || used {
		return useError
	}
	removeError := tellContainerd(namespacedCtx, containerdRuntime.callTimeout, func(callContext context.Context) error {
		return containerdRuntime.creator.removeSnapshot(callContext, key)
	})
	if removeError != nil {
		return &failedRemovalError{cause: fmt.Errorf("remove snapshot %s: %w", key, removeError)}
	}
	found, findError := askContainerd(namespacedCtx, containerdRuntime.callTimeout,
		func(callContext context.Context) (bool, error) {
			return containerdRuntime.creator.hasSnapshot(callContext, key)
		})
	if findError != nil {
		return &failedRemovalError{cause: fmt.Errorf("confirm snapshot %s removed: %w", key, findError)}
	}
	if found {
		return &failedRemovalError{cause: fmt.Errorf("snapshot %s is left after its removal", key)}
	}
	return nil
}

// withdrawMarkAndSnapshot takes back the instance's mark, after the snapshot of the container it names is gone.
// Without a valid mark no snapshot is removed. The caller holds the start lock.
func (containerdRuntime *ContainerdRuntime) withdrawMarkAndSnapshot(ctx context.Context, instanceID string) error {
	mark, marked, markError := containerdRuntime.readStartMark(instanceID)
	if markError != nil {
		return markError
	}
	if marked {
		if removeError := containerdRuntime.removeMarkedSnapshot(ctx, mark.ContainerName); removeError != nil {
			return removeError
		}
	}
	return containerdRuntime.withdrawStartMark(instanceID)
}
