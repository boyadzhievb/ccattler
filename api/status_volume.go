// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"slices"
	"strings"

	"github.com/boyadzhievb/ccattler/types"
)

// sharedVolumeType is the storage type every backend of which attaches to several instances.
const sharedVolumeType = "nfs"

// collectVolumeConflicts returns the containers of every recorded volume conflict by volume, sorted (M358 D7).
func collectVolumeConflicts(snapshot *statusFactSnapshot) map[string][]string {
	conflicts := make(map[string][]string)
	for _, fact := range snapshot.factsUnder(types.ScanObservedNodes) {
		nodeID, attribute, _ := strings.Cut(strings.TrimPrefix(fact.Key, types.ScanObservedNodes), "/")
		volumeName, isConflict := strings.CutPrefix(fact.Key, types.ScanObservedNodeVolumeConflicts(nodeID))
		if attribute == "" || !isConflict {
			continue
		}
		conflicts[volumeName] = append(conflicts[volumeName], types.DecodeVolumeConflict(fact.Value).Instances...)
	}
	for volumeName := range conflicts {
		slices.Sort(conflicts[volumeName])
	}
	return conflicts
}

// describeVolumeContention names who wants an exclusive volume when several instances do, also while the
// agents are of an earlier version, and replaces the owner by the containers of a recorded conflict.
func describeVolumeContention(snapshot *statusFactSnapshot, volumeStatus *VolumeStatus, allInstances []types.Instance, conflicting []string) {
	if len(conflicting) > 0 {
		volumeStatus.Conflict, volumeStatus.Instance, volumeStatus.Instances = conflicting, "", conflicting
	}
	recordedType, _ := snapshot.value(types.KeyObservedVolumeType(volumeStatus.Name))
	if volumeStatus.Access == string(types.VolumeAccessShared) || (volumeStatus.Access == "" && recordedType == sharedVolumeType) {
		return
	}
	var contenders []string
	for _, instance := range allInstances {
		if instance.State == types.InstanceStopped {
			continue
		}
		if _, placed := snapshot.value(types.KeyPlacementInstance(instance.ID)); !placed {
			continue
		}
		if _, declares := snapshot.value(types.KeyDesiredServiceVolume(instance.Service, volumeStatus.Name)); declares {
			contenders = append(contenders, instance.ID)
		}
	}
	if len(contenders) > 1 {
		slices.Sort(contenders)
		volumeStatus.Contenders = contenders
	}
}
