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
	if !isKnownExclusive(snapshot, volumeStatus) {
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

// isKnownExclusive reports whether the facts say the volume is exclusive: its recorded access mode, else an
// attachment to one node or an exclusive type. The decoded access mode defaults to exclusive, also for a
// never attached NFS volume (M358).
func isKnownExclusive(snapshot *statusFactSnapshot, volumeStatus *VolumeStatus) bool {
	if access, recorded := snapshot.value(types.KeyObservedVolumeAccess(volumeStatus.Name)); recorded && access != "" {
		return types.VolumeAccessMode(access) != types.VolumeAccessShared
	}
	if volumeStatus.Node != "" {
		return true // a shared attachment records the access mode, an exclusive one names its node
	}
	volumeType, recorded := snapshot.value(types.KeyObservedVolumeType(volumeStatus.Name))
	return recorded && volumeType != "" && volumeType != sharedVolumeType
}
