// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types

import (
	"slices"
	"strings"

	"github.com/boyadzhievb/ccattler/store"
)

// serviceVolumeKeySegment is the path segment of desired/service/{name}/volume/{volume}.
const serviceVolumeKeySegment = "volume"

// volumeAccessKeySegment is the path segment of observed/volume/{name}/access.
const volumeAccessKeySegment = "access"

// SplitServiceVolumeKey returns the service and volume of a
// desired/service/{name}/volume/{volume} key; false for any other key.
func SplitServiceVolumeKey(factKey string) (serviceName string, volumeName string, mountsVolume bool) {
	serviceName, fieldPath, _ := SplitServiceFactKey(factKey, ScanDesiredServices)
	fieldRoot, volumeName, hasVolumeName := strings.Cut(fieldPath, "/")
	if fieldRoot != serviceVolumeKeySegment || !hasVolumeName || volumeName == "" || strings.Contains(volumeName, "/") {
		return "", "", false
	}
	return serviceName, volumeName, true
}

// ExclusiveVolumesByService returns, by service, the sorted volumes it mounts that are not observed as shared:
// a volume without a recorded access mode counts as exclusive (M358). facts must cover both prefixes.
func ExclusiveVolumesByService(facts []store.Fact) map[string][]string {
	sharedVolumeNames := make(map[string]bool)
	for _, fact := range store.FactsWithPrefix(facts, ScanObservedVolumes) {
		volumeName, attribute, _ := strings.Cut(strings.TrimPrefix(fact.Key, ScanObservedVolumes), "/")
		if attribute == volumeAccessKeySegment && VolumeAccessMode(fact.Value) == VolumeAccessShared {
			sharedVolumeNames[volumeName] = true
		}
	}
	exclusiveVolumes := make(map[string][]string)
	for _, fact := range store.FactsWithPrefix(facts, ScanDesiredServices) {
		serviceName, volumeName, mountsVolume := SplitServiceVolumeKey(fact.Key)
		if mountsVolume && !sharedVolumeNames[volumeName] {
			exclusiveVolumes[serviceName] = append(exclusiveVolumes[serviceName], volumeName)
		}
	}
	for _, volumeNames := range exclusiveVolumes {
		slices.Sort(volumeNames)
	}
	return exclusiveVolumes
}
