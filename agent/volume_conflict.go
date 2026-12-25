// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// volume_conflict.go keeps observed/node/{node}/volume_conflict/{volume} (M358 D7): an existing overlap is
// reported and not disrupted, and ends only when the runtime confirms it.
package agent

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// loadVolumeConflicts returns this node's conflicts, read from the store once per agent process: only this
// agent writes them, so its copy is the current one.
func (nodeAgent *Agent) loadVolumeConflicts(ctx context.Context) (map[string]types.VolumeConflict, error) {
	if nodeAgent.volumeConflicts != nil {
		return nodeAgent.volumeConflicts, nil
	}
	prefix := types.ScanObservedNodeVolumeConflicts(nodeAgent.nodeID)
	facts, scanError := nodeAgent.store.Scan(ctx, prefix)
	if scanError != nil {
		return nil, scanError
	}
	conflicts := make(map[string]types.VolumeConflict, len(facts))
	for _, fact := range facts {
		conflicts[strings.TrimPrefix(fact.Key, prefix)] = types.DecodeVolumeConflict(fact.Value)
	}
	nodeAgent.volumeConflicts = conflicts
	return conflicts, nil
}

// recordVolumeConflict saves a conflict that differs from the stored one. After a failed write the next cycle
// looks for the overlap again.
func (nodeAgent *Agent) recordVolumeConflict(ctx context.Context, volumeName string, conflict types.VolumeConflict) {
	conflicts, readError := nodeAgent.loadVolumeConflicts(ctx)
	if readError != nil {
		nodeAgent.volumeOverlapChecked = false
		return
	}
	stored, exists := conflicts[volumeName]
	conflict.UnknownOwner = conflict.UnknownOwner || stored.UnknownOwner // an unknown owner is never dropped
	if exists && string(stored.Encode()) == string(conflict.Encode()) {
		return
	}
	if _, putError := nodeAgent.store.Put(ctx, types.KeyObservedNodeVolumeConflict(nodeAgent.nodeID, volumeName), conflict.Encode()); putError != nil {
		logging.Default().Error("failed to record the volume conflict", "agent", nodeAgent.nodeID, "volume", volumeName, "error", putError.Error())
		nodeAgent.volumeOverlapChecked = false
		return
	}
	conflicts[volumeName] = conflict
	logging.Default().Warn("conflict on an exclusive volume: no further container gets it",
		"agent", nodeAgent.nodeID, "volume", volumeName, "instances", strings.Join(conflict.Instances, ","),
		"unknown_owner", strconv.FormatBool(conflict.UnknownOwner))
}

// conflictCheckPaths returns the volumes to look at, with their directory on this node: the exclusive volumes
// recorded here and the conflicted ones.
func (nodeAgent *Agent) conflictCheckPaths(ctx context.Context, records []*types.ExclusiveVolumeRecord,
	conflicts map[string]types.VolumeConflict) map[string]string {
	paths := make(map[string]string, len(conflicts))
	for volumeName, conflict := range conflicts {
		paths[volumeName] = conflict.HostPath
	}
	for _, record := range records {
		if record.Node() != nodeAgent.nodeID || record.MountPath() == "" {
			continue
		}
		volumeProvider, providerError := nodeAgent.lookupStorageProvider(ctx, record.VolumeName)
		if providerError == nil && volumeProvider.SupportsSharedAttach() {
			continue
		}
		paths[record.VolumeName] = record.MountPath()
	}
	return paths
}

// reconcileVolumeConflicts runs before the starts of a cycle: in the first cycles of a process until the
// runtime has answered once, and while a conflict is stored. A new version never creates an overlap (D10), so
// otherwise nothing is read. A failed read keeps every conflict.
func (nodeAgent *Agent) reconcileVolumeConflicts(ctx context.Context) {
	if nodeAgent.storageProvider == nil {
		return
	}
	conflicts, conflictError := nodeAgent.loadVolumeConflicts(ctx)
	if conflictError != nil || (nodeAgent.volumeOverlapChecked && len(conflicts) == 0) {
		return
	}
	if len(conflicts) == 0 && !nodeAgent.hasTwoContainersWithMounts(ctx) {
		return // no overlap is possible: the records are not read
	}
	records, readError := types.ReadVolumeRecords(ctx, nodeAgent.store)
	if readError != nil {
		return
	}
	paths := nodeAgent.conflictCheckPaths(ctx, records, conflicts)
	if len(paths) == 0 {
		nodeAgent.volumeOverlapChecked = true
		return
	}
	nodeAgent.volumeOverlapChecked = true // every failure below leaves it open
	for _, volumeName := range slices.Sorted(maps.Keys(paths)) {
		reports, mountError := nodeAgent.readVolumeMounts(ctx, paths[volumeName])
		if mountError != nil {
			if !errors.Is(mountError, errMountScanNotDue) {
				logging.Default().Warn("cannot read the mounts, the conflict is left as it is",
					"agent", nodeAgent.nodeID, "volume", volumeName, "error", mountError.Error())
			}
			nodeAgent.volumeOverlapChecked = false
			continue
		}
		allReadable := len(unreadableContainers(reports)) == 0
		if !allReadable {
			nodeAgent.volumeOverlapChecked = false
		}
		nodeAgent.reconcileVolumeConflict(ctx, volumeName, paths[volumeName], containersUsing(reports, paths[volumeName]), allReadable)
	}
}

// hasTwoContainersWithMounts reports whether two live containers mount host paths, the least an overlap needs.
// Fewer settles the check for this process; unreadable mounts leave it open.
func (nodeAgent *Agent) hasTwoContainersWithMounts(ctx context.Context) bool {
	reports, readError := nodeAgent.readContainerMounts(ctx)
	if errors.Is(readError, errMountScanNotDue) {
		return false
	}
	if readError != nil {
		logging.Default().Warn("cannot read the mounts, looking for an overlap again next cycle", "agent", nodeAgent.nodeID, "error", readError.Error())
		return false
	}
	withMounts := 0
	for _, report := range reports {
		if !report.ProcessGone && len(report.HostPaths) > 0 {
			withMounts++
		}
	}
	nodeAgent.volumeOverlapChecked = withMounts < 2 && len(unreadableContainers(reports)) == 0
	return withMounts >= 2
}

// reconcileVolumeConflict records, keeps or ends one volume's conflict. It ends only when at most one
// container uses the volume, all can be read and, for an unknown owner, at most one instance wants it.
func (nodeAgent *Agent) reconcileVolumeConflict(ctx context.Context, volumeName string, hostPath string, users []string,
	allReadable bool) {
	conflict, conflicted := nodeAgent.volumeConflicts[volumeName]
	switch {
	case len(users) > 1:
		conflict = types.VolumeConflict{HostPath: hostPath, Instances: users}
		nodeAgent.recordVolumeConflict(ctx, volumeName, conflict)
		nodeAgent.publishConflictReasons(ctx, volumeName, conflict)
		return
	case !conflicted || !allReadable:
		return
	}
	cause := "at most one container has it mounted: " + strings.Join(users, ",")
	if conflict.UnknownOwner {
		candidates, candidateError := nodeAgent.volumeCandidates(ctx, volumeName)
		if candidateError != nil || len(candidates) > 1 {
			return
		}
		cause = "at most one instance wants it: " + strings.Join(candidates, ",")
	}
	if deleteError := nodeAgent.store.Delete(ctx, types.KeyObservedNodeVolumeConflict(nodeAgent.nodeID, volumeName)); deleteError != nil {
		logging.Default().Error("failed to remove the ended volume conflict", "agent", nodeAgent.nodeID, "volume", volumeName, "error", deleteError.Error())
		return
	}
	delete(nodeAgent.volumeConflicts, volumeName)
	logging.Default().Info("volume conflict ended", "agent", nodeAgent.nodeID, "volume", volumeName, "cause", cause)
	nodeAgent.clearConflictReasons(ctx, volumeName, users)
}

// publishConflictReasons shows the conflict on the instances of this node whose containers are in it. One
// that does not run gets the same text from its start path.
func (nodeAgent *Agent) publishConflictReasons(ctx context.Context, volumeName string, conflict types.VolumeConflict) {
	for _, instanceInfo := range nodeAgent.placedThisCycle {
		if !slices.Contains(conflict.Instances, instanceInfo.id) {
			continue
		}
		changes := dropNoOpChanges(ctx, nodeAgent.store, []store.Op{statusReasonChange(instanceInfo.id, describeConflict(volumeName, conflict))})
		if len(changes) > 0 {
			nodeAgent.instanceFacts.writeGuarded(ctx, instanceInfo, changes...)
		}
	}
}

// clearConflictReasons sets the reason of the one container left back to running.
func (nodeAgent *Agent) clearConflictReasons(ctx context.Context, volumeName string, users []string) {
	for _, instanceInfo := range nodeAgent.placedThisCycle {
		if !slices.Contains(users, instanceInfo.id) {
			continue
		}
		reasonFact, readError := nodeAgent.store.Get(ctx, types.KeyObservedInstanceStatusReason(instanceInfo.id))
		if readError == nil && strings.HasPrefix(string(reasonFact.Value), "volume "+volumeName+" conflict") {
			nodeAgent.publishStatusReason(ctx, instanceInfo, "running")
		}
	}
}
