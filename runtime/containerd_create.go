// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// containerd_create.go creates an instance's container: the two questions of a start that need a real containerd.
package runtime

import (
	"context"

	containerd "github.com/containerd/containerd/v2/client"
	"github.com/containerd/containerd/v2/pkg/oci"
)

// containerCreator is the part of containerd that a start creates a container with.
type containerCreator interface {
	// findImage returns the locally stored image.
	findImage(namespacedCtx context.Context, reference string) (containerd.Image, error)
	// createContainer creates the container and its snapshot, without a task.
	createContainer(namespacedCtx context.Context, spec Spec, image containerd.Image, netnsPath string,
		logFilePath string) (containerd.Container, error)
	// hasSnapshot reports whether the snapshot exists.
	hasSnapshot(namespacedCtx context.Context, key string) (bool, error)
	// removeSnapshot removes the snapshot; one that is not there is removed.
	removeSnapshot(namespacedCtx context.Context, key string) error
}

// findImage returns the image from the containerd image store.
func (containerdRuntime *ContainerdRuntime) findImage(namespacedCtx context.Context, reference string) (containerd.Image, error) {
	return containerdRuntime.client.GetImage(namespacedCtx, reference)
}

// createContainer creates the instance's container with its labels and OCI specification.
func (containerdRuntime *ContainerdRuntime) createContainer(namespacedCtx context.Context, spec Spec, image containerd.Image,
	netnsPath string, logFilePath string) (containerd.Container, error) {
	containerName := buildContainerName(spec.ServiceName, spec.ID)
	// Image config first: the options after it override its args and add to its env.
	ociSpecOptions := append([]oci.SpecOpts{oci.WithImageConfig(image)}, containerdRuntime.buildOCISpecOptions(spec, netnsPath)...)
	return containerdRuntime.client.NewContainer(
		namespacedCtx,
		containerName,
		containerd.WithImage(image),
		containerd.WithNewSnapshot(containerSnapshotKey(containerName), image),
		containerd.WithNewSpec(ociSpecOptions...),
		containerd.WithContainerLabels(map[string]string{
			containerLabelInstanceID:  spec.ID,
			containerLabelServiceName: spec.ServiceName,
			containerLabelLogPath:     logFilePath,
		}),
	)
}
