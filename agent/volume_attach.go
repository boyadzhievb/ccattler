// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"fmt"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/storage"
	"github.com/boyadzhievb/ccattler/types"
)

// exclusiveAttachDecision is what the agent does with an exclusive volume's record (M320 decision 3).
type exclusiveAttachDecision string

// The decisions of the attach table.
const (
	// exclusiveAttachWait leaves the record alone and keeps the instance waiting.
	exclusiveAttachWait exclusiveAttachDecision = "wait"

	// exclusiveAttachReady means the volume is attached here with a host path.
	exclusiveAttachReady exclusiveAttachDecision = "ready"

	// exclusiveAttachAttach means the provider attach and the one attach transaction are due.
	exclusiveAttachAttach exclusiveAttachDecision = "attach"
)

// decideExclusiveAttach applies the decision table of M320 design decision 3 to
// one record read. For a wait it also returns the reason that names what the
// instance waits for.
func decideExclusiveAttach(record *types.ExclusiveVolumeRecord, nodeID string, nodeLocal bool) (exclusiveAttachDecision, string) {
	volumeName := record.VolumeName
	if dataNode := record.DataNode(); nodeLocal && dataNode != "" && dataNode != nodeID {
		return exclusiveAttachWait, fmt.Sprintf("volume %s holds its data on node %s", volumeName, dataNode)
	}
	switch state := record.State(); {
	case state == types.VolumeAttached && record.Node() == nodeID && record.MountPath() != "":
		return exclusiveAttachReady, ""
	case state == types.VolumeAttached && record.Node() != "" && record.Node() != nodeID:
		return exclusiveAttachWait, fmt.Sprintf("volume %s is attached to node %s", volumeName, record.Node())
	case state == types.VolumeAttached, state == types.VolumeAvailable, state == types.VolumeMigrating:
		return exclusiveAttachAttach, ""
	default:
		return exclusiveAttachWait, fmt.Sprintf("volume %s has no usable state (%q)", volumeName, state)
	}
}

// volumeLocalityOf returns the locality a provider's volumes have.
func volumeLocalityOf(volumeProvider storage.StorageProvider) types.VolumeLocality {
	if volumeProvider.NodeLocal() {
		return types.VolumeLocalityNode
	}
	return types.VolumeLocalityNetwork
}

// ensureVolumesAttachedForInstance attaches the declared volumes to this node,
// in name order. It returns the reason the start must wait ("" when every volume
// is ready), or an error when a read or write failed; both keep the instance
// from starting and are retried next cycle. declaredVolumes is read once by the gate.
func (nodeAgent *Agent) ensureVolumesAttachedForInstance(ctx context.Context, instanceInfo placedInstanceInfo, declaredVolumes map[string]string) (string, error) {
	for _, volumeName := range sortedVolumeNames(declaredVolumes) {
		notReadyReason, attachError := nodeAgent.ensureVolumeAttached(ctx, instanceInfo, volumeName)
		if attachError != nil || notReadyReason != "" {
			return notReadyReason, attachError
		}
	}
	return "", nil
}

// ensureVolumeAttached reads the volume's record once and acts on it: shared
// volumes attach per instance (Flow 14), exclusive ones follow the decision table.
func (nodeAgent *Agent) ensureVolumeAttached(ctx context.Context, instanceInfo placedInstanceInfo, volumeName string) (string, error) {
	record, readError := types.ReadExclusiveVolumeRecord(ctx, nodeAgent.store, volumeName)
	if readError != nil {
		return "", readError
	}
	if record.State() == "" {
		return fmt.Sprintf("volume %s has no recorded state", volumeName), nil
	}
	volumeProvider := nodeAgent.storageProviderForVolume(ctx, volumeName)
	if volumeProvider.SupportsSharedAttach() {
		return "", nodeAgent.attachSharedVolumeForInstance(ctx, volumeProvider, volumeName, instanceInfo.id)
	}
	decision, waitReason := decideExclusiveAttach(record, nodeAgent.nodeID, volumeProvider.NodeLocal())
	switch decision {
	case exclusiveAttachWait:
		logging.Default().Warn("volume not attachable here, not starting instance",
			"volume", volumeName, "instance", instanceInfo.id, "reason", waitReason)
		return waitReason, nil
	case exclusiveAttachReady:
		nodeAgent.restoreMissingVolumeFacts(ctx, instanceInfo, volumeProvider, record)
		return "", nil
	}
	return nodeAgent.attachExclusiveVolumeForInstance(ctx, instanceInfo, volumeProvider, record)
}

// attachExclusiveVolumeForInstance attaches an exclusive volume at the provider
// and saves the whole record in one transaction (M320 decisions 1, 2 and 8).
// Without a scanned placement it claims nothing. A refused transaction undoes
// the provider attach and returns a reason; an error leaves the outcome unknown,
// so the attach stays and the next cycle rereads the record.
func (nodeAgent *Agent) attachExclusiveVolumeForInstance(ctx context.Context, instanceInfo placedInstanceInfo, volumeProvider storage.StorageProvider, record *types.ExclusiveVolumeRecord) (string, error) {
	volumeName := record.VolumeName
	placementGuards := placementGuard(nodeAgent.nodeID, instanceInfo)
	if len(placementGuards) == 0 {
		return fmt.Sprintf("the placement of the instance is not known, volume %s is not claimed", volumeName), nil
	}
	if createError := volumeProvider.CreateVolume(ctx, volumeName, 0); createError != nil {
		return "", fmt.Errorf("creating volume %s: %w", volumeName, createError)
	}
	mountPath, attachError := volumeProvider.AttachVolume(ctx, volumeName, nodeAgent.nodeID)
	if attachError != nil {
		return "", fmt.Errorf("attaching volume %s: %w", volumeName, attachError)
	}
	usedBytes, capacityBytes, _ := volumeProvider.VolumeUsage(ctx, volumeName)
	compares, operations := types.BuildVolumeAttachTransaction(record, types.ExclusiveVolumeAttachment{
		NodeID: nodeAgent.nodeID, InstanceID: instanceInfo.id, MountPath: mountPath,
		UsedBytes: usedBytes, CapacityBytes: capacityBytes, Locality: volumeLocalityOf(volumeProvider),
	}, placementGuards)
	committed, transactionError := nodeAgent.store.Transaction(ctx, compares, operations, nil)
	if transactionError != nil {
		return "", fmt.Errorf("saving the attachment of volume %s: %w", volumeName, transactionError)
	}
	if committed {
		return "", nil
	}
	if detachError := volumeProvider.DetachVolume(ctx, volumeName, nodeAgent.nodeID); detachError != nil {
		logging.Default().Warn("failed to undo the attach of a refused claim", "volume", volumeName, "error", detachError.Error())
	}
	return fmt.Sprintf("volume %s changed while it was being attached, or the instance moved; retrying", volumeName), nil
}

// restoreMissingVolumeFacts saves a missing home node (node-local) and a missing
// locality on a record attached to this node, in one conditional transaction
// (M320 decision 7). It returns true when the record needs nothing or the
// repair committed; a refusal or an error returns false so a later cycle retries.
func (nodeAgent *Agent) restoreMissingVolumeFacts(ctx context.Context, instanceInfo placedInstanceInfo, volumeProvider storage.StorageProvider, record *types.ExclusiveVolumeRecord) bool {
	placementGuards := placementGuard(nodeAgent.nodeID, instanceInfo)
	if len(placementGuards) == 0 {
		return false
	}
	compares, operations, needed := types.BuildVolumeRepairTransaction(record, nodeAgent.nodeID, volumeLocalityOf(volumeProvider), placementGuards)
	if !needed {
		return true
	}
	committed, transactionError := nodeAgent.store.Transaction(ctx, compares, operations, nil)
	if transactionError != nil {
		logging.Default().Error("failed to restore the home node and locality of a volume",
			"volume", record.VolumeName, "error", transactionError.Error())
		return false
	}
	return committed
}

// repairRunningInstanceVolumeFacts restores the home node and locality of the
// exclusive volumes of a running instance, once per instance per agent process
// (M320 decision 7). It marks the instance done only when every volume needs
// nothing, is attached elsewhere, or was repaired.
func (nodeAgent *Agent) repairRunningInstanceVolumeFacts(ctx context.Context, instanceInfo placedInstanceInfo) {
	if nodeAgent.storageProvider == nil || nodeAgent.volumeRepairsChecked[instanceInfo.id] {
		return
	}
	declaredVolumes, readError := nodeAgent.lookupServiceVolumeMountsFromStore(ctx, instanceInfo.service)
	if readError != nil {
		return // the next cycle reads again
	}
	allDone := true
	for _, volumeName := range sortedVolumeNames(declaredVolumes) {
		allDone = nodeAgent.repairRunningVolumeFacts(ctx, instanceInfo, volumeName) && allDone
	}
	if allDone {
		nodeAgent.volumeRepairsChecked[instanceInfo.id] = true
	}
}

// repairRunningVolumeFacts repairs one volume of a running instance; true when nothing is left to do.
func (nodeAgent *Agent) repairRunningVolumeFacts(ctx context.Context, instanceInfo placedInstanceInfo, volumeName string) bool {
	record, readError := types.ReadExclusiveVolumeRecord(ctx, nodeAgent.store, volumeName)
	if readError != nil {
		return false
	}
	volumeProvider := nodeAgent.storageProviderForVolume(ctx, volumeName)
	if volumeProvider.SupportsSharedAttach() || record.State() != types.VolumeAttached || record.Node() != nodeAgent.nodeID {
		return true
	}
	return nodeAgent.restoreMissingVolumeFacts(ctx, instanceInfo, volumeProvider, record)
}
