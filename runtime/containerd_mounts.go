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

// ContainerMounts reports every container of every namespace with the host paths it bind-mounts (M358 D1),
// and what an interrupted start left that containerd does not know (M374 D4). A failed list is an error.
func (containerdRuntime *ContainerdRuntime) ContainerMounts(ctx context.Context) ([]ContainerMounts, error) {
	reports, readError := containerdRuntime.readContainerdMounts(ctx)
	if readError != nil {
		return nil, readError
	}
	listed := make(map[string]bool, len(reports))
	var checks []mountCheck // checks wait for the one reading of the mounts that the forgotten ones share.
	for index := range reports {
		if reports[index].Namespace == containerdNamespace {
			listed[reports[index].ContainerName] = true
			if check, waits := containerdRuntime.keepLeftoverUse(ctx, &reports[index]); waits {
				checks = append(checks, check)
			}
		}
	}
	forgotten, findError := containerdRuntime.findForgotten(ctx, listed, checks...)
	if findError != nil {
		return nil, findError
	}
	for _, container := range forgotten {
		reports = append(reports, forgottenMounts(container))
	}
	sortContainerMounts(reports)
	return reports, nil
}

// keepLeftoverUse takes back "the process is gone" for a container without a task, or a marked one, of which a
// process or a state of runc's is there or cannot be read. Else an exclusive volume's mount decides, which the
// returned check judges (M374 D4).
func (containerdRuntime *ContainerdRuntime) keepLeftoverUse(ctx context.Context,
	report *ContainerMounts) (mountCheck, bool) {
	if !report.ProcessGone {
		return mountCheck{}, false
	}
	mark, marked, markError := containerdRuntime.readStartMark(report.InstanceID)
	if !report.taskless && !marked && markError == nil {
		return mountCheck{}, false // an exited container of containerd's, as ever
	}
	state, stateError := containerdRuntime.readLeftoverState(ctx, report.ContainerName)
	if markError != nil || stateError != nil || !state.gone() {
		report.ProcessGone = false
		return mountCheck{}, false
	}
	return mountCheck{hostPaths: unionOfPaths(report.HostPaths, mark.HostPaths),
		judge: func(mounted []string, readError error) {
			report.ProcessGone = readError == nil && len(mounted) == 0
		}}, true
}

// readContainerdMounts is the report of containerd's own containers alone.
func (containerdRuntime *ContainerdRuntime) readContainerdMounts(ctx context.Context) ([]ContainerMounts, error) {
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
			found[index], readErrors[index] = readOneContainerMounts(containerContext, container)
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

// readOneContainerMounts reads one container's bind mount sources, identity and process state. The first
// two come from containerd's metadata; a process state that cannot be read counts as alive.
func readOneContainerMounts(namespacedCtx context.Context, container containerd.Container) (ContainerMounts, error) {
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
		ProcessGone: stateError == nil && state.processGone(), taskless: stateError == nil && state.task == nil}
	for _, mount := range containerSpec.Mounts {
		if mount.Type == "bind" || slices.Contains(mount.Options, "rbind") || slices.Contains(mount.Options, "bind") {
			report.HostPaths = append(report.HostPaths, mount.Source)
		}
	}
	slices.Sort(report.HostPaths)
	return report, nil
}
