// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package runtime

import (
	"sort"
	"sync"

	"github.com/boyadzhievb/ccattler/logging"
)

// ContainerMounts is one container of a runtime with the host paths it has mounted (M358 D1). Every
// container of every containerd namespace counts, also one the agent knows nothing about (M358).
type ContainerMounts struct {
	Namespace     string   // Namespace is the containerd namespace holding it, "" for a runtime without namespaces.
	ContainerName string   // ContainerName is the runtime's name of the container.
	InstanceID    string   // InstanceID is set only when the runtime established the container as that instance's main one.
	ProcessGone   bool     // ProcessGone is true when the runtime confirms the process has exited or there is none.
	HostPaths     []string // HostPaths lists the mounted host paths, sorted.
	Unreadable    bool     // Unreadable is true when the container cannot be read: it may mount any path.
	// UnansweredMount is true for a container without a process with a mounted path that cannot be looked up:
	// it may have any volume mounted, which keeps a release waiting and no start.
	UnansweredMount      bool
	LabelledInstanceID   string // LabelledInstanceID is the instance the label names, established or not (M360).
	NetworkNamespacePath string // NetworkNamespacePath is the namespace the container joins, "" when unknown (M360).
	// OtherNamespace is true for a container outside the namespace the runtime acts in: it is no instance's own.
	OtherNamespace bool
	taskless       bool // taskless is true when containerd says that the container has no task (M374).
}

// DisplayName is the container's name, after its namespace when it has one.
func (mounts ContainerMounts) DisplayName() string {
	if mounts.Namespace == "" {
		return mounts.ContainerName
	}
	return mounts.Namespace + "/" + mounts.ContainerName
}

// sortedHostPaths returns the host paths of a spec's volume mounts, sorted.
func sortedHostPaths(volumeMounts map[string]string) []string {
	hostPaths := make([]string, 0, len(volumeMounts))
	for hostPath := range volumeMounts {
		hostPaths = append(hostPaths, hostPath)
	}
	sort.Strings(hostPaths)
	return hostPaths
}

// sortContainerMounts orders the containers by namespace and name, so equal states give equal reports.
func sortContainerMounts(containers []ContainerMounts) {
	sort.Slice(containers, func(left, right int) bool { return containers[left].DisplayName() < containers[right].DisplayName() })
}

// unreadableWarnings logs a container that cannot be read once, until it has been read again.
type unreadableWarnings struct {
	mutex  sync.Mutex      // mutex guards warned.
	warned map[string]bool // warned holds the display names already logged.
}

// update logs the new ones among the containers that cannot be read now, keyed by display name.
func (warnings *unreadableWarnings) update(unreadable map[string]error) {
	warnings.mutex.Lock()
	defer warnings.mutex.Unlock()
	warned := make(map[string]bool, len(unreadable))
	for name, readError := range unreadable {
		if !warnings.warned[name] {
			logging.Default().Warn("cannot read a container, it may have any volume mounted",
				"container", name, "error", readError.Error())
		}
		warned[name] = true
	}
	warnings.warned = warned
}
