// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/types"
)

// isVolumeSweepDue reports whether the sweep must read the volume records: on the first cycle of an agent
// process (it finishes what a crash left), and while a release from an earlier cycle is pending. A release
// that went pending in this very cycle waits for the next one.
func (nodeAgent *Agent) isVolumeSweepDue() bool {
	if !nodeAgent.volumeSweepDone {
		return true
	}
	for _, pendingSince := range nodeAgent.pendingVolumeReleases {
		if pendingSince < nodeAgent.reconcileCycleCount {
			return true
		}
	}
	return false
}

// finishPendingVolumeReleases is the sweep at the end of a cycle (M326 decision 8). With one read of every
// volume record it finishes the releases that a crash or a failure left on this node: a record detaching and
// naming an instance without a container is handed to a consumer on this node, or released; a shared
// attachment of an instance that is neither placed here nor has a container is deleted. A failed read changes
// nothing and is retried next cycle.
func (nodeAgent *Agent) finishPendingVolumeReleases(ctx context.Context, view cycleView) {
	if nodeAgent.storageProvider == nil || !nodeAgent.isVolumeSweepDue() {
		return
	}
	records, readError := types.ReadVolumeRecords(ctx, nodeAgent.store)
	if readError != nil {
		logging.Default().Warn("cannot read the volume records for the release sweep, retrying next cycle",
			"agent", nodeAgent.nodeID, "error", readError.Error())
		return
	}
	nodeAgent.volumeSweepDone = true
	openVolumes := make(map[string]bool)
	for _, record := range records {
		if nodeAgent.sweepVolumeRecord(ctx, record, view) {
			openVolumes[record.VolumeName] = true
		}
	}
	for volumeName, pendingSince := range nodeAgent.pendingVolumeReleases {
		if !openVolumes[volumeName] && pendingSince < nodeAgent.reconcileCycleCount {
			nodeAgent.clearReleasePending(volumeName) // the record no longer needs this node's release
		}
	}
}

// sweepVolumeRecord finishes what one record needs from this node's sweep. It returns true when the record
// still has teardown work of this node that the sweep acted on or deferred in this cycle: a shared attachment it
// deleted or left to the next cycle, or a detaching exclusive release. An attachment of an instance that is placed
// here or has a container is no pending work (another instance using the volume), so it keeps no entry.
func (nodeAgent *Agent) sweepVolumeRecord(ctx context.Context, record *types.ExclusiveVolumeRecord, view cycleView) bool {
	volumeName := record.VolumeName
	open := false
	for _, instanceID := range record.AttachmentInstancesOnNode(nodeAgent.nodeID) {
		if view.isPlaced(instanceID) || nodeAgent.mayHaveContainer(view, instanceID) {
			continue
		}
		open = true
		if nodeAgent.releasedThisCycle(volumeName) {
			continue
		}
		nodeAgent.deleteSharedAttachment(ctx, volumeName, instanceID)
	}
	claimant := record.Instance()
	if record.Node() != nodeAgent.nodeID || claimant == "" || !nodeAgent.isLeftForSweep(record, view) {
		return open
	}
	if nodeAgent.mayHaveContainer(view, claimant) || nodeAgent.releasedThisCycle(volumeName) {
		return true // the claimant's own teardown owns the release, or this cycle's step B just tried it
	}
	holdsRelease, proceed := nodeAgent.releaseOrHandOverVolume(ctx, record, claimant, view)
	switch {
	case !proceed:
		nodeAgent.markReleasePending(volumeName)
	case holdsRelease:
		nodeAgent.finishExclusiveRelease(ctx, volumeName, claimant)
	}
	return true
}

// releasedThisCycle reports whether the volume's release went pending in the current cycle, so the sweep
// does not repeat the same failing call in the same cycle.
func (nodeAgent *Agent) releasedThisCycle(volumeName string) bool {
	pendingSince, pending := nodeAgent.pendingVolumeReleases[volumeName]
	return pending && pendingSince == nodeAgent.reconcileCycleCount
}

// isLeftForSweep reports whether the record waits for a release no teardown will make: a detaching one, or an
// attached one naming an instance no longer placed here, if this process kept it for that instance, or if it is a
// network volume, as after the agent stopped its containers and the machine came back (M358 D8).
func (nodeAgent *Agent) isLeftForSweep(record *types.ExclusiveVolumeRecord, view cycleView) bool {
	if record.State() == types.VolumeDetaching {
		return true
	}
	kept := nodeAgent.keptVolumeClaimants[record.VolumeName] == record.Instance()
	return record.State() == types.VolumeAttached && !view.isPlaced(record.Instance()) &&
		(kept || types.IsNetworkLocality(record.Locality()))
}
