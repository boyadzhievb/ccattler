// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// containerd_mounts.go reports the mounts of every container of every namespace of the containerd (M358).
// It only reads: the runtime acts in its own namespace alone.
package runtime

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	containerd "github.com/containerd/containerd/v2/client"
	"github.com/containerd/containerd/v2/pkg/namespaces"
	"github.com/containerd/containerd/v2/pkg/oci"
	"github.com/containerd/errdefs"
	specs "github.com/opencontainers/runtime-spec/specs-go"

	"github.com/boyadzhievb/ccattler/logging"
)

// namespaceMounts is the mount report of one namespace.
type namespaceMounts struct {
	reports    []ContainerMounts // reports are the namespace's containers.
	unreadable map[string]error  // unreadable are those that cannot be read, by display name.
	listError  error             // listError is set when the containers could not be listed.
}

// ContainerMounts reports every container of every namespace with the host paths its own specification
// bind-mounts (M358 D1). A failed list is an error, never a shorter report; a container that cannot be read
// is reported as unreadable.
func (containerdRuntime *ContainerdRuntime) ContainerMounts(ctx context.Context) ([]ContainerMounts, error) {
	names, namespaceError := containerdRuntime.listNamespaces(ctx)
	if namespaceError != nil {
		return nil, namespaceError
	}
	results := make([]namespaceMounts, len(names))
	forEachBounded(len(names), func(index int) {
		results[index] = containerdRuntime.readNamespaceMounts(ctx, names[index])
	})
	var reports []ContainerMounts
	unreadable := make(map[string]error)
	for index, result := range results {
		if result.listError != nil {
			return nil, fmt.Errorf("list containers of namespace %s: %w", names[index], result.listError)
		}
		reports = append(reports, result.reports...)
		maps.Copy(unreadable, result.unreadable)
	}
	containerdRuntime.unreadableWarnings.update(unreadable)
	sortContainerMounts(reports)
	return reports, nil
}

// listNamespaces returns the namespaces to report, the own one always among them. An empty answer while the
// own namespace holds containers is no complete view.
func (containerdRuntime *ContainerdRuntime) listNamespaces(ctx context.Context) ([]string, error) {
	names, listError := askContainerd(ctx, containerdRuntime.callTimeout,
		func(callContext context.Context) ([]string, error) {
			return containerdRuntime.containerStore.NamespaceService().List(callContext)
		})
	if listError != nil {
		return nil, fmt.Errorf("list namespaces: %w", listError)
	}
	if len(names) == 0 {
		own, ownError := containerdRuntime.listContainers(containerdRuntime.containerdContext(ctx))
		if ownError != nil {
			return nil, fmt.Errorf("list containers: %w", ownError)
		}
		if len(own) > 0 {
			return nil, errors.New("list namespaces: the answer is empty although containers exist")
		}
	}
	names = append(names, containerdNamespace)
	slices.Sort(names)
	return slices.Compact(names), nil
}

// readNamespaceMounts reads the containers of one namespace. Only in the own namespace can one be an
// instance's container.
func (containerdRuntime *ContainerdRuntime) readNamespaceMounts(ctx context.Context, namespace string) namespaceMounts {
	namespacedCtx := namespaces.WithNamespace(ctx, namespace)
	containers, listError := containerdRuntime.listContainers(namespacedCtx)
	if listError != nil {
		return namespaceMounts{listError: listError}
	}
	found := make([]ContainerMounts, len(containers))
	readErrors := make([]error, len(containers))
	queryEachContainer(namespacedCtx, containerdRuntime.callTimeout, containers,
		func(containerContext context.Context, index int, container containerd.Container) {
			found[index], readErrors[index] = readContainerdMounts(containerContext, container)
		})
	result := namespaceMounts{unreadable: make(map[string]error)}
	for index, container := range containers {
		report := found[index]
		if errdefs.IsNotFound(readErrors[index]) {
			continue // removed since the list
		}
		if readErrors[index] != nil {
			report = ContainerMounts{Unreadable: true}
		}
		report.Namespace, report.ContainerName = namespace, container.ID()
		if report.OtherNamespace = namespace != containerdNamespace; report.OtherNamespace {
			report.InstanceID = ""
		}
		if readErrors[index] != nil {
			result.unreadable[report.DisplayName()] = readErrors[index]
		}
		result.reports = append(result.reports, report)
	}
	return result
}

// networkNamespacePath returns the network namespace the specification joins, "" when it names none.
func networkNamespacePath(containerSpec *oci.Spec) string {
	if containerSpec.Linux == nil {
		return ""
	}
	for _, namespace := range containerSpec.Linux.Namespaces {
		if namespace.Type == specs.NetworkNamespace {
			return namespace.Path
		}
	}
	return ""
}

// readContainerdMounts reads one container's bind mount sources, identity and process state. The first
// two come from containerd's metadata; a process state that cannot be read counts as alive.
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
		logging.Default().Warn("cannot read the task state, the container's mounts count as in use",
			"container", container.ID(), "error", stateError.Error())
	}
	report := ContainerMounts{InstanceID: establishedInstance(container.ID(), labels),
		LabelledInstanceID: labels[containerLabelInstanceID], NetworkNamespacePath: networkNamespacePath(containerSpec),
		ProcessGone: stateError == nil && state.processGone()}
	for _, mount := range containerSpec.Mounts {
		if mount.Type == "bind" || slices.Contains(mount.Options, "rbind") || slices.Contains(mount.Options, "bind") {
			report.HostPaths = append(report.HostPaths, mount.Source)
		}
	}
	slices.Sort(report.HostPaths)
	return report, nil
}
