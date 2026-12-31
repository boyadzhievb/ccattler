// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// container_inspect.go reads nerdctl containers by ID: the list, the native inspection and the mount report.
// Mounts come from the container's specification, which no label influences (M358).
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/containerd/containerd/v2/pkg/identifiers"
)

// nerdctlParallelInspects is how many containers are inspected at once, so that one that hangs costs one time
// limit and not one for every container after it.
const nerdctlParallelInspects = 8

// nerdctlStoppedStatus is the native process state of a container whose process has ended.
const nerdctlStoppedStatus = "stopped"

// errContainerList marks a failed list of the containers, without which nothing is known about any of them.
var errContainerList = errors.New("cannot list the containers")

// listedNerdctlContainer is one container of the list.
type listedNerdctlContainer struct {
	namespace string // namespace was named to nerdctl to list it, "" for the runtime's own.
	id        string // id is the full container ID.
	name      string // name is nerdctl's name of the container, empty without one.
	// instanceID is the container's instance label. It only marks a state as unknown, it never leads to an action.
	instanceID string
}

// displayName is the name, or the ID of a nameless container.
func (listed listedNerdctlContainer) displayName() string {
	if listed.name != "" {
		return listed.name
	}
	return listed.id
}

// nativeContainer is the part of `nerdctl container inspect --mode native` that is read.
type nativeContainer struct {
	ID     string            // ID is the full container ID.
	Labels map[string]string // Labels are containerd's labels of the container, "nerdctl/name" among them.
	Spec   *struct {
		Mounts []nativeMount `json:"mounts"` // Mounts are the specification's mounts.
	} // Spec is the OCI specification.
	Process *struct {
		Status struct {
			Status string // Status is "stopped" for an ended process.
		} // Status is the task's state.
	} // Process is the task; absent without one.
}

// nativeMount is one mount of a specification.
type nativeMount struct {
	Source  string   `json:"source"`  // Source is the host path.
	Type    string   `json:"type"`    // Type is "bind" or e.g. "none" with a bind option.
	Options []string `json:"options"` // Options of the mount.
}

// namespaceFlag is nerdctl's global flag that selects a containerd namespace. Only reads use it.
const namespaceFlag = "--namespace"

// inNamespace prefixes a reading command with the namespace; "" leaves the runtime's own.
func inNamespace(namespace string, args ...string) []string {
	if namespace == "" {
		return args
	}
	return append([]string{namespaceFlag, namespace}, args...)
}

// listNamespaces returns the containerd's namespaces. A name containerd itself would refuse fails the list.
func (containerRuntime *ContainerRuntime) listNamespaces(ctx context.Context) ([]string, error) {
	listContext, cancelList := context.WithTimeout(ctx, nerdctlCommandTimeout)
	defer cancelList()
	output, listError := containerRuntime.runNerdctl(listContext, "namespace", "ls", "-q")
	if listError != nil {
		return nil, fmt.Errorf("list namespaces: %w", listError)
	}
	names := strings.Fields(output)
	for _, name := range names {
		if refused := identifiers.Validate(name); refused != nil {
			return nil, fmt.Errorf("list namespaces: %w", refused)
		}
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}

// listContainers returns all containers of a namespace ("" the own), running or not, narrowed by a
// `ps --filter` expression when set.
func (containerRuntime *ContainerRuntime) listContainers(ctx context.Context, namespace string,
	filter string) ([]listedNerdctlContainer, error) {
	listContext, cancelList := context.WithTimeout(ctx, nerdctlCommandTimeout)
	defer cancelList()
	args := []string{"ps", "-a", "--no-trunc", "--format", "{{.ID}}\t{{json .Names}}\t{{json (.Label \"" + containerLabelInstanceID + "\")}}"}
	if filter != "" {
		args = append(args, "--filter", filter)
	}
	output, listError := containerRuntime.runNerdctl(listContext, inNamespace(namespace, args...)...)
	if listError != nil {
		return nil, fmt.Errorf("%w: %w", errContainerList, listError)
	}
	containers, decodeError := decodeContainerList(output)
	if decodeError != nil {
		return nil, fmt.Errorf("%w: %w", errContainerList, decodeError)
	}
	for index := range containers {
		containers[index].namespace = namespace
	}
	return containers, nil
}

// decodeContainerList reads the list's lines of an ID, a JSON name and a JSON instance label. Both are
// escaped, so that one with a line break, which an image can set, stays on its line. A line that cannot be read
// fails the whole list.
func decodeContainerList(output string) ([]listedNerdctlContainer, error) {
	var containers []listedNerdctlContainer
	for _, line := range strings.Split(output, "\n") {
		if line = strings.TrimRight(line, "\r"); line == "" {
			continue
		}
		columns := strings.Split(line, "\t")
		var container listedNerdctlContainer
		if len(columns) != 3 || columns[0] == "" || json.Unmarshal([]byte(columns[1]), &container.name) != nil ||
			json.Unmarshal([]byte(columns[2]), &container.instanceID) != nil {
			return nil, fmt.Errorf("unreadable list line %q", line)
		}
		container.id = columns[0]
		containers = append(containers, container)
	}
	return containers, nil
}

// inspectNative reads one container by ID; the answer must be that container.
func (containerRuntime *ContainerRuntime) inspectNative(ctx context.Context, namespace string,
	containerID string) (nativeContainer, error) {
	inspectContext, cancelInspect := context.WithTimeout(ctx, nerdctlCommandTimeout)
	defer cancelInspect()
	output, inspectError := containerRuntime.runNerdctl(inspectContext,
		inNamespace(namespace, "container", "inspect", "--mode", "native", containerID)...)
	if inspectError != nil {
		return nativeContainer{}, inspectError
	}
	var found []nativeContainer
	if decodeError := json.Unmarshal([]byte(output), &found); decodeError != nil {
		return nativeContainer{}, fmt.Errorf("decode inspect of %s: %w", containerID, decodeError)
	}
	// nerdctl answers about every container whose ID starts with the asked one; only the exact one is it.
	own := slices.IndexFunc(found, func(container nativeContainer) bool { return container.ID == containerID })
	if own < 0 {
		return nativeContainer{}, fmt.Errorf("inspect of %s answers about another container", containerID)
	}
	return found[own], nil
}

// forEachBounded runs work for every index, nerdctlParallelInspects at a time, and waits for all.
func forEachBounded(count int, work func(index int)) {
	var running sync.WaitGroup
	slots := make(chan struct{}, nerdctlParallelInspects)
	for index := range count {
		slots <- struct{}{}
		running.Add(1)
		go func() {
			defer running.Done()
			defer func() { <-slots }()
			work(index)
		}()
	}
	running.Wait()
}

// batchInspectAllowance is the time each further container adds to the limit of one inspection of many.
const batchInspectAllowance = 100 * time.Millisecond

// inspectBatch inspects the containers of one namespace with one call and fills those it answers about, matched
// by exact ID. It returns those without an answer, and whether the call ran out of time.
func (containerRuntime *ContainerRuntime) inspectBatch(ctx context.Context, namespace string,
	listed []listedNerdctlContainer, indexes []int, inspected []nativeContainer) ([]int, bool) {
	limit := nerdctlCommandTimeout + time.Duration(len(indexes))*batchInspectAllowance
	batchContext, cancelBatch := context.WithTimeout(ctx, limit)
	defer cancelBatch()
	args := []string{"container", "inspect", "--mode", "native"}
	for _, index := range indexes {
		args = append(args, listed[index].id)
	}
	output, inspectError := containerRuntime.runNerdctl(batchContext, inNamespace(namespace, args...)...)
	var found []nativeContainer
	if inspectError != nil || json.Unmarshal([]byte(output), &found) != nil {
		return indexes, errors.Is(batchContext.Err(), context.DeadlineExceeded)
	}
	byID := make(map[string]nativeContainer, len(found))
	for _, container := range found {
		byID[container.ID] = container
	}
	var unanswered []int
	for _, index := range indexes {
		if container, answered := byID[listed[index].id]; answered {
			inspected[index] = container
		} else {
			unanswered = append(unanswered, index)
		}
	}
	return unanswered, false
}

// inspectNamespace inspects the containers of one namespace together. After a failed or incomplete answer it
// lists the namespace again, marks those that are gone and asks once more; it returns those still unanswered.
func (containerRuntime *ContainerRuntime) inspectNamespace(ctx context.Context, listed []listedNerdctlContainer,
	indexes []int, inspected []nativeContainer, gone []bool) []int {
	namespace := listed[indexes[0]].namespace
	unanswered, timedOut := containerRuntime.inspectBatch(ctx, namespace, listed, indexes, inspected)
	if len(unanswered) == 0 || timedOut {
		return unanswered
	}
	present, listError := containerRuntime.listContainers(ctx, namespace, "")
	if listError != nil {
		return unanswered // nothing is dropped on a failed list
	}
	stillListed := make(map[string]bool, len(present))
	for _, container := range present {
		stillListed[container.id] = true
	}
	var remaining []int
	for _, index := range unanswered {
		if stillListed[listed[index].id] {
			remaining = append(remaining, index)
		} else {
			gone[index] = true
		}
	}
	if len(remaining) == 0 {
		return nil
	}
	unanswered, _ = containerRuntime.inspectBatch(ctx, namespace, listed, remaining, inspected)
	return unanswered
}

// inspectAll inspects the listed containers, one call per namespace, then one by one those it got no answer
// about. A failed one that is no longer listed is dropped; the others that failed keep their error.
func (containerRuntime *ContainerRuntime) inspectAll(ctx context.Context, listed []listedNerdctlContainer) (
	[]listedNerdctlContainer, []nativeContainer, []error) {
	inspected := make([]nativeContainer, len(listed))
	failures := make([]error, len(listed))
	gone := make([]bool, len(listed))
	byNamespace := make(map[string][]int)
	for index, container := range listed {
		byNamespace[container.namespace] = append(byNamespace[container.namespace], index)
	}
	namespaces := slices.Sorted(maps.Keys(byNamespace))
	unanswered := make([][]int, len(namespaces))
	forEachBounded(len(namespaces), func(index int) {
		unanswered[index] = containerRuntime.inspectNamespace(ctx, listed, byNamespace[namespaces[index]], inspected, gone)
	})
	single := slices.Concat(unanswered...)
	forEachBounded(len(single), func(position int) {
		index := single[position]
		inspected[index], failures[index] = containerRuntime.inspectNative(ctx, listed[index].namespace, listed[index].id)
		if failures[index] != nil {
			exists, listError := containerRuntime.containerExists(ctx, listed[index].namespace, listed[index].id)
			gone[index] = listError == nil && !exists // removed since the list
		}
	})
	kept := 0
	for index := range listed {
		if gone[index] {
			continue
		}
		listed[kept], inspected[kept], failures[kept] = listed[index], inspected[index], failures[index]
		kept++
	}
	return listed[:kept], inspected[:kept], failures[:kept]
}

// ContainerMounts reports every container of every namespace of the containerd with the host paths it
// mounts (M358 D1). One that cannot be read is reported as unreadable; a failed list is an error, never a
// shorter report.
func (containerRuntime *ContainerRuntime) ContainerMounts(ctx context.Context) ([]ContainerMounts, error) {
	ownIDs, listed, listError := containerRuntime.listEveryNamespace(ctx)
	if listError != nil {
		return nil, listError
	}
	listed, inspected, failures := containerRuntime.inspectAll(ctx, listed)
	instanceByContainer := containerRuntime.trackedByContainer()
	holders := make(map[string]int, len(listed)) // holders counts the namespaces with a container ID.
	for _, container := range listed {
		holders[container.id]++
	}
	reports := make([]ContainerMounts, 0, len(listed))
	unreadable := make(map[string]error)
	for index, container := range listed {
		report, readError := mountsOfInspection(inspected[index], failures[index])
		report.Namespace, report.ContainerName = container.namespace, container.displayName()
		report.OtherNamespace = !ownIDs[container.id]
		// An ID that two namespaces hold makes neither an instance's own: they cannot be told apart.
		if !report.OtherNamespace && holders[container.id] == 1 {
			report.InstanceID = instanceByContainer[container.id]
		}
		if readError != nil {
			unreadable[report.DisplayName()] = readError
		}
		reports = append(reports, report)
	}
	containerRuntime.unreadableWarnings.update(unreadable)
	sortContainerMounts(reports)
	return reports, nil
}

// listEveryNamespace returns the IDs of the runtime's own namespace and the containers of all namespaces.
// An empty list of namespaces while the own one holds containers is no complete view.
func (containerRuntime *ContainerRuntime) listEveryNamespace(ctx context.Context) (map[string]bool,
	[]listedNerdctlContainer, error) {
	own, ownError := containerRuntime.listContainers(ctx, "", "")
	if ownError != nil {
		return nil, nil, ownError
	}
	names, namespaceError := containerRuntime.listNamespaces(ctx)
	if namespaceError != nil {
		return nil, nil, namespaceError
	}
	if len(names) == 0 && len(own) > 0 {
		return nil, nil, errors.New("list namespaces: the answer is empty although containers exist")
	}
	lists := make([][]listedNerdctlContainer, len(names))
	failures := make([]error, len(names))
	forEachBounded(len(names), func(index int) {
		lists[index], failures[index] = containerRuntime.listContainers(ctx, names[index], "")
	})
	if failed := errors.Join(failures...); failed != nil {
		return nil, nil, failed
	}
	ownIDs := make(map[string]bool, len(own))
	for _, container := range own {
		ownIDs[container.id] = true
	}
	all := slices.Concat(lists...)
	listed := make(map[string]bool, len(all))
	for _, container := range all {
		listed[container.id] = true
	}
	for _, container := range own {
		if !listed[container.id] {
			all = append(all, container) // the own namespace was not among those listed
		}
	}
	return ownIDs, all, nil
}

// readExistingHolders returns the IDs under which existing containers of any namespace can hold rules of the
// plugin: nerdctl's "namespace-ID", and the instance label, which names containerd's own containers.
func (containerRuntime *ContainerRuntime) readExistingHolders(ctx context.Context) (map[string]bool, error) {
	_, listed, listError := containerRuntime.listEveryNamespace(ctx)
	if listError != nil {
		return nil, listError
	}
	existing := make(map[string]bool, 2*len(listed))
	for _, container := range listed {
		existing[container.namespace+"-"+container.id] = true
		existing[container.instanceID] = true
	}
	return existing, nil
}

// mountsOfInspection reads an inspection's bind mount sources and process state. A failed or incomplete one is
// unreadable.
func mountsOfInspection(inspected nativeContainer, inspectError error) (ContainerMounts, error) {
	if inspectError == nil && (inspected.Spec == nil || inspected.Spec.Mounts == nil) {
		inspectError = errors.New("the inspection names no mounts")
	}
	if inspectError != nil {
		return ContainerMounts{Unreadable: true}, inspectError
	}
	report := ContainerMounts{ProcessGone: inspected.Process != nil && inspected.Process.Status.Status == nerdctlStoppedStatus}
	for _, mount := range inspected.Spec.Mounts {
		if mount.Source != "" && (mount.Type == "bind" || slices.Contains(mount.Options, "rbind") || slices.Contains(mount.Options, "bind")) {
			report.HostPaths = append(report.HostPaths, mount.Source)
		}
	}
	slices.Sort(report.HostPaths)
	return report, nil
}
