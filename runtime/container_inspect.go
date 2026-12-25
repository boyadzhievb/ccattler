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
	"slices"
	"strings"
	"sync"

	"github.com/boyadzhievb/ccattler/logging"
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
	id   string // id is the full container ID.
	name string // name is nerdctl's name of the container, empty without one.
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

// listContainers returns all containers, running or not, narrowed by a `ps --filter` expression when set.
func (containerRuntime *ContainerRuntime) listContainers(ctx context.Context, filter string) ([]listedNerdctlContainer, error) {
	listContext, cancelList := context.WithTimeout(ctx, nerdctlCommandTimeout)
	defer cancelList()
	args := []string{"ps", "-a", "--no-trunc", "--format", "{{.ID}}\t{{json .Names}}\t{{json (.Label \"" + containerLabelInstanceID + "\")}}"}
	if filter != "" {
		args = append(args, "--filter", filter)
	}
	output, listError := containerRuntime.runNerdctl(listContext, args...)
	if listError != nil {
		return nil, fmt.Errorf("%w: %w", errContainerList, listError)
	}
	containers, decodeError := decodeContainerList(output)
	if decodeError != nil {
		return nil, fmt.Errorf("%w: %w", errContainerList, decodeError)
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
func (containerRuntime *ContainerRuntime) inspectNative(ctx context.Context, containerID string) (nativeContainer, error) {
	inspectContext, cancelInspect := context.WithTimeout(ctx, nerdctlCommandTimeout)
	defer cancelInspect()
	output, inspectError := containerRuntime.runNerdctl(inspectContext, "container", "inspect", "--mode", "native", containerID)
	if inspectError != nil {
		return nativeContainer{}, inspectError
	}
	var found []nativeContainer
	if decodeError := json.Unmarshal([]byte(output), &found); decodeError != nil {
		return nativeContainer{}, fmt.Errorf("decode inspect of %s: %w", containerID, decodeError)
	}
	if len(found) != 1 || found[0].ID != containerID {
		return nativeContainer{}, fmt.Errorf("inspect of %s answers about another container", containerID)
	}
	return found[0], nil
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

// inspectAll inspects the listed containers. A failed one that is no longer listed is dropped; the others
// that failed keep their error.
func (containerRuntime *ContainerRuntime) inspectAll(ctx context.Context, listed []listedNerdctlContainer) (
	[]listedNerdctlContainer, []nativeContainer, []error) {
	inspected := make([]nativeContainer, len(listed))
	failures := make([]error, len(listed))
	forEachBounded(len(listed), func(index int) {
		inspected[index], failures[index] = containerRuntime.inspectNative(ctx, listed[index].id)
	})
	kept := 0
	for index := range listed {
		if failures[index] != nil {
			if exists, listError := containerRuntime.containerExists(ctx, listed[index].id); listError == nil && !exists {
				continue // removed since the list
			}
		}
		listed[kept], inspected[kept], failures[kept] = listed[index], inspected[index], failures[index]
		kept++
	}
	return listed[:kept], inspected[:kept], failures[:kept]
}

// ContainerMounts reports every container nerdctl lists with the host paths it mounts (M358 D1). One that
// cannot be read is reported as unreadable; a failed list is an error, never a shorter report.
func (containerRuntime *ContainerRuntime) ContainerMounts(ctx context.Context) ([]ContainerMounts, error) {
	listed, listError := containerRuntime.listContainers(ctx, "")
	if listError != nil {
		return nil, listError
	}
	listed, inspected, failures := containerRuntime.inspectAll(ctx, listed)
	instanceByContainer := containerRuntime.trackedByContainer()
	reports := make([]ContainerMounts, 0, len(listed))
	unreadable := make(map[string]error)
	for index, container := range listed {
		report, readError := mountsOfInspection(inspected[index], failures[index])
		if readError != nil {
			unreadable[container.id] = readError
		}
		report.ContainerName, report.InstanceID = container.displayName(), instanceByContainer[container.id]
		reports = append(reports, report)
	}
	containerRuntime.warnUnreadable(listed, unreadable)
	sortContainerMounts(reports)
	return reports, nil
}

// warnUnreadable logs a container that cannot be read once, until it has been read again.
func (containerRuntime *ContainerRuntime) warnUnreadable(listed []listedNerdctlContainer, unreadable map[string]error) {
	containerRuntime.mutex.Lock()
	defer containerRuntime.mutex.Unlock()
	warned := make(map[string]bool, len(unreadable))
	for _, container := range listed {
		readError := unreadable[container.id]
		if readError == nil {
			continue
		}
		if !containerRuntime.unreadableWarned[container.id] {
			logging.Default().Warn("cannot read a container, it may have any volume mounted",
				"container", container.displayName(), "error", readError.Error())
		}
		warned[container.id] = true
	}
	containerRuntime.unreadableWarned = warned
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
