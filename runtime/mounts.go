// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package runtime

import "sort"

// ContainerMounts is one container of a runtime with the host paths it has mounted (M358 D1). Every
// container counts, also one the agent knows nothing about. A name or a copied label establishes nothing.
type ContainerMounts struct {
	ContainerName string   // ContainerName is the runtime's name of the container.
	InstanceID    string   // InstanceID is set only when the runtime established the container as that instance's main one.
	ProcessGone   bool     // ProcessGone is true when the runtime confirms the process has exited or there is none.
	HostPaths     []string // HostPaths lists the mounted host paths, sorted.
	Unreadable    bool     // Unreadable is true when the container cannot be read: it may mount any path.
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

// sortContainerMounts orders the containers by name, so equal states give equal reports.
func sortContainerMounts(containers []ContainerMounts) {
	sort.Slice(containers, func(left, right int) bool { return containers[left].ContainerName < containers[right].ContainerName })
}
