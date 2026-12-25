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

// decideExclusiveAttach applies the decision table of M326 design decision 2 (M320 decision 3 plus the
// claim) to one record read, for instance instanceID on node nodeID. An attach decision covers both the
// attach of a free volume and the claim of one attached or detaching on this node. For a wait it also
// returns the reason that names what the instance waits for.
func decideExclusiveAttach(record *types.ExclusiveVolumeRecord, nodeID string, instanceID string, nodeLocal bool) (exclusiveAttachDecision, string) {
	volumeName := record.VolumeName
	if dataNode := record.DataNode(); nodeLocal && dataNode != "" && dataNode != nodeID {
		return exclusiveAttachWait, fmt.Sprintf("volume %s holds its data on node %s", volumeName, dataNode)
	}
	state, recordedNode := record.State(), record.Node()
	attachedHere := state == types.VolumeAttached && recordedNode == nodeID && record.MountPath() != ""
	switch {
	case attachedHere && record.Instance() == instanceID:
		return exclusiveAttachReady, ""
	case attachedHere, state == types.VolumeDetaching && recordedNode == nodeID:
		return exclusiveAttachAttach, "" // a claim: the record names another instance or none
	case state == types.VolumeAttached && recordedNode != "" && recordedNode != nodeID:
		return exclusiveAttachWait, fmt.Sprintf("volume %s is attached to node %s", volumeName, recordedNode)
	case state == types.VolumeDetaching && recordedNode != "":
		return exclusiveAttachWait, fmt.Sprintf("volume %s is being detached from node %s", volumeName, recordedNode)
	case state == types.VolumeDetaching:
		return exclusiveAttachWait, fmt.Sprintf("volume %s is being detached and its node is not recorded", volumeName)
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
	if waitReason, checkError := nodeAgent.checkVolumesFree(ctx, instanceInfo, declaredVolumes); checkError != nil || waitReason != "" {
		return waitReason, checkError
	}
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
	volumeProvider, providerError := nodeAgent.lookupStorageProvider(ctx, volumeName)
	if providerError != nil {
		return "", providerError
	}
	if volumeProvider.SupportsSharedAttach() {
		return "", nodeAgent.attachSharedVolumeForInstance(ctx, volumeProvider, volumeName, instanceInfo.id)
	}
	decision, waitReason := decideExclusiveAttach(record, nodeAgent.nodeID, instanceInfo.id, volumeProvider.NodeLocal())
	if decision == exclusiveAttachWait {
		logging.Default().Warn("volume not attachable here, not starting instance",
			"volume", volumeName, "instance", instanceInfo.id, "reason", waitReason)
		return waitReason, nil
	}
	if ownershipReason := nodeAgent.exclusiveOwnershipReason(ctx, instanceInfo, record); ownershipReason != "" {
		return ownershipReason, nil
	}
	if decision == exclusiveAttachReady {
		nodeAgent.restoreMissingVolumeFacts(ctx, instanceInfo, volumeProvider, record)
		return "", nil
	}
	return nodeAgent.attachExclusiveVolumeForInstance(ctx, instanceInfo, volumeProvider, record)
}

// attachExclusiveVolumeForInstance attaches an exclusive volume at the provider and saves the whole record
// in one transaction (M320 decisions 1, 2 and 8); it is also the claim of M326 decision 2. Without a scanned
// placement it claims nothing. Where the record names this node as the data node of a node-local volume it
// never creates the directory and checks the recorded host path (decision 3). A refused transaction undoes
// a provider attach it made and returns a reason; an error leaves the outcome unknown, so the attach stays
// and the next cycle rereads the record.
func (nodeAgent *Agent) attachExclusiveVolumeForInstance(ctx context.Context, instanceInfo placedInstanceInfo, volumeProvider storage.StorageProvider, record *types.ExclusiveVolumeRecord) (string, error) {
	volumeName := record.VolumeName
	placementGuards := placementGuard(nodeAgent.nodeID, instanceInfo)
	if len(placementGuards) == 0 {
		return fmt.Sprintf("the placement of the instance is not known, volume %s is not claimed", volumeName), nil
	}
	if !nodeAgent.mountReadingValid && !nodeAgent.mountPace.due() {
		return mountScanWaitReason, nil // the claim asks the mounts: nothing is attached that could not be undone
	}
	dataRecordedHere := record.DataNode() == nodeAgent.nodeID
	providerHeldBefore := nodeAgent.providerHoldsVolumeHere(ctx, volumeProvider, volumeName)
	mountPath, waitReason, attachError := nodeAgent.attachAtProvider(ctx, volumeProvider, record, dataRecordedHere, providerHeldBefore)
	if attachError != nil || waitReason != "" {
		return waitReason, attachError
	}
	// The directory is known only now for a volume never attached here: ask again before the claim.
	if holderReason := nodeAgent.volumeHolderReason(ctx, instanceInfo, volumeName, mountPath); holderReason != "" {
		nodeAgent.undoProviderAttach(ctx, volumeProvider, volumeName, providerHeldBefore, mountPath)
		return holderReason, nil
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
	nodeAgent.undoProviderAttach(ctx, volumeProvider, volumeName, providerHeldBefore, mountPath)
	return fmt.Sprintf("volume %s changed while it was being attached, or the instance moved; retrying", volumeName), nil
}

// attachAtProvider runs the provider calls of an attach. A node-local volume whose data is recorded here is
// never created (an empty directory would pose as its data): a missing directory or a host path that differs
// from the recorded one is a wait with a reason naming the path, and a path mismatch undoes the attach.
func (nodeAgent *Agent) attachAtProvider(ctx context.Context, volumeProvider storage.StorageProvider, record *types.ExclusiveVolumeRecord, dataRecordedHere bool, providerHeldBefore bool) (string, string, error) {
	volumeName := record.VolumeName
	noCreate := dataRecordedHere && volumeProvider.NodeLocal()
	if !noCreate {
		if createError := volumeProvider.CreateVolume(ctx, volumeName, 0); createError != nil {
			return "", "", fmt.Errorf("creating volume %s: %w", volumeName, createError)
		}
	}
	mountPath, attachError := volumeProvider.AttachVolume(ctx, volumeName, nodeAgent.nodeID)
	if attachError != nil && noCreate {
		return "", fmt.Sprintf("volume %s cannot be attached on this node, where its data is recorded: %v", volumeName, attachError), nil
	}
	if attachError != nil {
		return "", "", fmt.Errorf("attaching volume %s: %w", volumeName, attachError)
	}
	if recordedPath := record.MountPath(); dataRecordedHere && recordedPath != "" && mountPath != recordedPath {
		nodeAgent.undoProviderAttach(ctx, volumeProvider, volumeName, providerHeldBefore, mountPath, recordedPath)
		return "", fmt.Sprintf("volume %s is recorded at %s but this node's provider has it at %s", volumeName, recordedPath, mountPath), nil
	}
	return mountPath, "", nil
}

// providerHoldsVolumeHere reports whether the provider already has the volume attached to this node, which
// an undo must not detach: another instance on this node may mount it. A provider that cannot answer
// (IsAttached fails) counts as holding it, so nothing is undone on an unknown.
func (nodeAgent *Agent) providerHoldsVolumeHere(ctx context.Context, volumeProvider storage.StorageProvider, volumeName string) bool {
	attached, attachedNodeID, checkError := volumeProvider.IsAttached(ctx, volumeName)
	return checkError != nil || (attached && attachedNodeID == nodeAgent.nodeID)
}

// undoProviderAttach detaches a volume this attempt attached, unless the provider already held it here or
// could not say (providerHoldsVolumeHere), or a container has one of its host paths: it never detaches an
// attachment it did not acquire, nor one under a running container.
func (nodeAgent *Agent) undoProviderAttach(ctx context.Context, volumeProvider storage.StorageProvider, volumeName string, providerHeldBefore bool, hostPaths ...string) {
	if providerHeldBefore || nodeAgent.isStillMounted(ctx, volumeName, hostPaths...) {
		return
	}
	if detachError := volumeProvider.DetachVolume(ctx, volumeName, nodeAgent.nodeID); detachError != nil {
		logging.Default().Warn("failed to undo the attach of a refused claim", "volume", volumeName, "error", detachError.Error())
	}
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

// repairRunningInstanceVolumeFacts restores the home node and locality of the exclusive volumes of a running
// instance and reclaims an old record for it, once per instance per agent process (M320 decision 7, M326
// decision 9). It marks the instance done only when every volume needs nothing, is attached elsewhere, or was
// repaired or reclaimed; a refusal or an error leaves it due for the next cycle.
func (nodeAgent *Agent) repairRunningInstanceVolumeFacts(ctx context.Context, instanceInfo placedInstanceInfo, view cycleView) {
	if nodeAgent.storageProvider == nil || nodeAgent.volumeRepairsChecked[instanceInfo.id] {
		return
	}
	declaredVolumes, readError := nodeAgent.lookupServiceVolumeMountsFromStore(ctx, instanceInfo.service)
	if readError != nil {
		return // the next cycle reads again
	}
	allDone := true
	for _, volumeName := range sortedVolumeNames(declaredVolumes) {
		allDone = nodeAgent.repairRunningVolumeFacts(ctx, instanceInfo, volumeName, view) && allDone
	}
	if allDone {
		nodeAgent.volumeRepairsChecked[instanceInfo.id] = true
	}
}

// isReclaimableByRunningInstance reports whether a record on this node shows its data here but names no
// current claimant (M326 decision 9): available or detaching, or attached naming no instance or one that is
// not placed here this cycle. A record of another node, or without a node or host path, is never reclaimed.
func (nodeAgent *Agent) isReclaimableByRunningInstance(record *types.ExclusiveVolumeRecord, view cycleView) bool {
	if record.Node() != nodeAgent.nodeID || record.MountPath() == "" {
		return false
	}
	switch record.State() {
	case types.VolumeAvailable, types.VolumeDetaching:
		return true
	case types.VolumeAttached:
		return record.Instance() == "" || !view.isPlaced(record.Instance())
	default:
		return false
	}
}

// repairRunningVolumeFacts repairs or reclaims one volume of a running instance; true when nothing is left to
// do. A record attached here and naming this instance only gets its missing home node and locality (M320).
func (nodeAgent *Agent) repairRunningVolumeFacts(ctx context.Context, instanceInfo placedInstanceInfo, volumeName string, view cycleView) bool {
	record, readError := types.ReadExclusiveVolumeRecord(ctx, nodeAgent.store, volumeName)
	if readError != nil {
		return false
	}
	volumeProvider := nodeAgent.storageProviderForVolume(ctx, volumeName)
	if volumeProvider.SupportsSharedAttach() || record.Node() != nodeAgent.nodeID {
		return true
	}
	if record.State() == types.VolumeAttached && record.Instance() == instanceInfo.id {
		return nodeAgent.restoreMissingVolumeFacts(ctx, instanceInfo, volumeProvider, record)
	}
	if !nodeAgent.isReclaimableByRunningInstance(record, view) {
		return record.State() != types.VolumeAttached || nodeAgent.restoreMissingVolumeFacts(ctx, instanceInfo, volumeProvider, record)
	}
	// No claim while the overlap is unknown or the volume is conflicted or used by another (M358).
	if !nodeAgent.volumeOverlapChecked {
		return false
	}
	if _, conflicted := nodeAgent.volumeConflicts[volumeName]; conflicted {
		return false
	}
	if nodeAgent.volumeHolderReason(ctx, instanceInfo, volumeName, record.MountPath()) != "" {
		return false
	}
	waitReason, attachError := nodeAgent.attachExclusiveVolumeForInstance(ctx, instanceInfo, volumeProvider, record)
	if attachError != nil || waitReason != "" {
		logging.Default().Warn("running instance could not reclaim its volume record, retrying next cycle",
			"agent", nodeAgent.nodeID, "instance", instanceInfo.id, "volume", volumeName, "reason", waitReason)
		return false
	}
	return true
}
