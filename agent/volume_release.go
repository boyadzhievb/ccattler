// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// cycleView is what one reconciliation cycle read about this node: the instances placed here and the
// containers the runtime listed. The volume release and the sweep decide from it and read neither again
// (M326 decision 4).
type cycleView struct {
	placed     []placedInstanceInfo      // placed lists the instances placed on this node, sorted by ID.
	placedByID map[string]bool           // placedByID is the set of the IDs in placed.
	containers map[string]runtime.Status // containers maps an instance ID to its container, running or exited.
	// incarnations holds what the placement scan read for every instance placed here, desired or not (M339).
	incarnations map[string]instanceIncarnation
	// settledStates holds those the scan read as neither running nor starting, or without a state (M379 D5).
	settledStates map[string]bool
}

// newCycleView builds the view of a cycle from its placement result and its runtime list.
func newCycleView(placed []placedInstanceInfo, containerStatuses []runtime.Status) cycleView {
	view := cycleView{placed: append([]placedInstanceInfo(nil), placed...),
		placedByID: make(map[string]bool, len(placed)), containers: make(map[string]runtime.Status, len(containerStatuses))}
	sort.Slice(view.placed, func(left, right int) bool { return view.placed[left].id < view.placed[right].id })
	for _, instanceInfo := range placed {
		view.placedByID[instanceInfo.id] = true
	}
	for _, containerStatus := range containerStatuses {
		view.containers[containerStatus.ID] = containerStatus
	}
	return view
}

// isPlaced reports whether the instance was placed on this node when the cycle read the placements.
func (view cycleView) isPlaced(instanceID string) bool { return view.placedByID[instanceID] }

// hasContainer reports whether the runtime listed a container (running or exited) of the instance.
func (view cycleView) hasContainer(instanceID string) bool {
	_, listed := view.containers[instanceID]
	return listed
}

// volumeConsumer is an instance on this node that can take over a volume: placed here, with a container,
// and declared by its service, with the revisions a hand-over compares.
type volumeConsumer struct {
	instanceID          string // instanceID is the consumer.
	placementRevision   int64  // placementRevision is the revision of placement/node/{self}/{instanceID} the cycle read.
	declarationKey      string // declarationKey is desired/service/{service}/volume/{volume}.
	declarationRevision int64  // declarationRevision is that key's revision at the read.
}

// volumeSuccession is what may happen to an exclusive record whose instance leaves this node.
type volumeSuccession string

// The successions.
const (
	// successionRelease means no other container uses the volume: it is released.
	successionRelease volumeSuccession = "release"

	// successionHandOver means exactly one other container has it: the record names that instance.
	successionHandOver volumeSuccession = "hand_over"

	// successionKept means nobody is named and nothing is detached: several containers or instances could be
	// the owner, or the one user cannot be named.
	successionKept volumeSuccession = "kept"
)

// consumersOf returns the instances of the cycle, other than excludedInstanceID, that have a container and
// declare the volume. An instance without a container is never one: it could be stopped without ever being
// torn down, leaving a claim nobody releases. A failed declaration read is an error: the teardown stops.
func (nodeAgent *Agent) consumersOf(ctx context.Context, view cycleView, excludedInstanceID string, volumeName string) ([]volumeConsumer, error) {
	var consumers []volumeConsumer
	for _, instanceInfo := range view.placed {
		if instanceInfo.id == excludedInstanceID || !view.hasContainer(instanceInfo.id) || instanceInfo.placementRevision <= 0 {
			continue
		}
		declarationKey := types.KeyDesiredServiceVolume(instanceInfo.service, volumeName)
		declarationFact, readError := nodeAgent.store.Get(ctx, declarationKey)
		if errors.Is(readError, store.ErrKeyNotFound) {
			continue
		}
		if readError != nil {
			return nil, fmt.Errorf("reading the volume declaration of %s: %w", instanceInfo.service, readError)
		}
		consumers = append(consumers, volumeConsumer{instanceID: instanceInfo.id, placementRevision: instanceInfo.placementRevision,
			declarationKey: declarationKey, declarationRevision: declarationFact.Revision})
	}
	return consumers, nil
}

// selectSuccession decides who follows leavingInstanceID on the volume. It never chooses among several: that
// is recorded as a conflict with an unknown owner (M358).
func (nodeAgent *Agent) selectSuccession(ctx context.Context, view cycleView, leavingInstanceID string,
	record *types.ExclusiveVolumeRecord) (volumeSuccession, volumeConsumer, error) {
	volumeName := record.VolumeName
	consumers, consumerError := nodeAgent.consumersOf(ctx, view, leavingInstanceID, volumeName)
	if consumerError != nil {
		return successionKept, volumeConsumer{}, consumerError
	}
	reports, mountError := nodeAgent.readVolumeMounts(ctx, record.MountPath())
	if errors.Is(mountError, errMountScanNotDue) {
		return successionKept, volumeConsumer{}, nil // the release stays pending until a look is due
	}
	if mountError != nil {
		return successionKept, volumeConsumer{}, fmt.Errorf("reading the container mounts: %w", mountError)
	}
	if unreadable := append(unreadableContainers(reports), unansweredContainers(reports)...); len(unreadable) > 0 {
		logging.Default().Warn("cannot read a container that may have the volume mounted, it stays claimed and attached",
			"agent", nodeAgent.nodeID, "volume", volumeName, "containers", strings.Join(unreadable, ","))
		return successionKept, volumeConsumer{}, nil
	}
	users := slices.DeleteFunc(containersUsing(reports, record.MountPath()), func(user string) bool { return user == leavingInstanceID })
	contenders := users
	if len(users) == 1 {
		index := slices.IndexFunc(consumers, func(consumer volumeConsumer) bool { return consumer.instanceID == users[0] })
		switch {
		case index >= 0:
			return successionHandOver, consumers[index], nil
		case len(consumers) > 0:
			return successionKept, volumeConsumer{}, nil // the one user cannot be named
		}
		return successionRelease, volumeConsumer{}, nil // no instance is left to take the volume (M326)
	}
	if len(users) == 0 {
		for _, consumer := range consumers {
			contenders = append(contenders, consumer.instanceID)
		}
	}
	if len(contenders) > 1 {
		slices.Sort(contenders)
		nodeAgent.recordVolumeConflict(ctx, volumeName,
			types.VolumeConflict{HostPath: record.MountPath(), Instances: contenders, UnknownOwner: true})
		return successionKept, volumeConsumer{}, nil
	}
	unresolved, unresolvedError := nodeAgent.hasUnresolvedOwner(ctx, volumeName)
	switch {
	case unresolvedError != nil || unresolved:
		return successionKept, volumeConsumer{}, unresolvedError
	case len(consumers) == 1:
		return successionHandOver, consumers[0], nil
	default:
		return successionRelease, volumeConsumer{}, nil
	}
}

// hasUnresolvedOwner reports whether a conflict with an unknown owner still has several instances that want
// the volume: until then nobody is named and nothing is released.
func (nodeAgent *Agent) hasUnresolvedOwner(ctx context.Context, volumeName string) (bool, error) {
	conflicts, conflictError := nodeAgent.loadVolumeConflicts(ctx)
	if conflictError != nil || !conflicts[volumeName].UnknownOwner {
		return false, conflictError
	}
	candidates, candidateError := nodeAgent.volumeCandidates(ctx, volumeName)
	return len(candidates) > 1, candidateError
}

// volumeReleasePlan lists what a stale instance still holds after step A: the exclusive volumes whose
// release finishes after its container is gone, and the shared volumes whose attachment must be deleted.
type volumeReleasePlan struct {
	exclusiveVolumes []string // exclusiveVolumes are the volumes detaching on this node and naming the instance.
	sharedVolumes    []string // sharedVolumes are the volumes with an attachment of this node and instance.
}

// planVolumeReleases is volume step A of the teardown of instanceID (M326 decision 4): one read of every
// volume record, then for each exclusive volume the instance holds a hand-over to another consumer on this node,
// or the release transaction that saves detaching. It returns false when the teardown must stop with the
// container kept: a failed read, a refused or failed transaction. The next cycle decides again from fresh reads.
func (nodeAgent *Agent) planVolumeReleases(ctx context.Context, instanceID string, view cycleView) (volumeReleasePlan, bool) {
	var plan volumeReleasePlan
	records, readError := types.ReadVolumeRecords(ctx, nodeAgent.store)
	if readError != nil {
		logging.Default().Warn("cannot read the volume records, leaving the stale instance until the next cycle",
			"agent", nodeAgent.nodeID, "instance", instanceID, "error", readError.Error())
		return plan, false
	}
	for _, record := range records {
		if slices.Contains(record.AttachmentInstancesOnNode(nodeAgent.nodeID), instanceID) {
			plan.sharedVolumes = append(plan.sharedVolumes, record.VolumeName)
		}
		if record.Node() != nodeAgent.nodeID || record.Instance() != instanceID ||
			(record.State() != types.VolumeAttached && record.State() != types.VolumeDetaching) {
			continue
		}
		holdsRelease, proceed := nodeAgent.releaseOrHandOverVolume(ctx, record, instanceID, view)
		if !proceed {
			return plan, false
		}
		if holdsRelease {
			plan.exclusiveVolumes = append(plan.exclusiveVolumes, record.VolumeName)
		}
	}
	return plan, true
}

// releaseOrHandOverVolume decides one exclusive volume of a leaving instance: a hand-over, the release
// transaction (skipped when the record already says detaching), or nothing, kept and looked at again. The first
// result says the release must be finished after the container is gone; the second, that the teardown goes on.
func (nodeAgent *Agent) releaseOrHandOverVolume(ctx context.Context, record *types.ExclusiveVolumeRecord, instanceID string, view cycleView) (bool, bool) {
	succession, consumer, selectError := nodeAgent.selectSuccession(ctx, view, instanceID, record)
	if selectError != nil {
		logging.Default().Warn("cannot select a consumer of the volume, leaving the stale instance until the next cycle",
			"agent", nodeAgent.nodeID, "instance", instanceID, "volume", record.VolumeName, "error", selectError.Error())
		return false, false
	}
	switch succession {
	case successionHandOver:
		return false, nodeAgent.handOverVolume(ctx, record, consumer) != handOverRefused
	case successionKept:
		nodeAgent.keptVolumeClaimants[record.VolumeName] = instanceID
		nodeAgent.markReleasePending(record.VolumeName)
		return false, true
	}
	if record.State() == types.VolumeDetaching {
		return true, true
	}
	compares, operations := types.BuildVolumeReleaseTransaction(record)
	committed, transactionError := nodeAgent.store.Transaction(ctx, compares, operations, nil)
	if transactionError != nil || !committed {
		logging.Default().Warn("the release of the volume was not saved, leaving the stale instance until the next cycle",
			"agent", nodeAgent.nodeID, "instance", instanceID, "volume", record.VolumeName, "committed", strconv.FormatBool(committed), "error", fmt.Sprint(transactionError))
		return false, false
	}
	return true, true
}

// handOverOutcome is the result of a hand-over of a volume to another instance on this node.
type handOverOutcome string

// The outcomes of a hand-over.
const (
	// handOverDone means the record names the consumer now.
	handOverDone handOverOutcome = "done"

	// handOverPending means the record stays detaching because the provider attach failed; the sweep retries.
	handOverPending handOverOutcome = "pending"

	// handOverRefused means the record, the placement or the declaration changed, or the store failed.
	handOverRefused handOverOutcome = "refused"
)

// handOverVolume saves state attached and the consumer in one transaction that also compares the consumer's
// placement and declaration (M326 decision 5). From attached the provider stays attached. From detaching the
// provider may already have detached, so it attaches first; a refused hand-over undoes that attach.
func (nodeAgent *Agent) handOverVolume(ctx context.Context, record *types.ExclusiveVolumeRecord, consumer volumeConsumer) handOverOutcome {
	volumeName := record.VolumeName
	compares, operations, built := types.BuildVolumeHandOverTransaction(record, nodeAgent.nodeID, consumer.instanceID,
		consumer.placementRevision, consumer.declarationKey, consumer.declarationRevision)
	if !built {
		return handOverRefused
	}
	volumeProvider := nodeAgent.storageProviderForVolume(ctx, volumeName)
	providerHeldBefore := true
	if record.State() == types.VolumeDetaching {
		providerHeldBefore = nodeAgent.providerHoldsVolumeHere(ctx, volumeProvider, volumeName)
		if _, attachError := volumeProvider.AttachVolume(ctx, volumeName, nodeAgent.nodeID); attachError != nil {
			logging.Default().Warn("cannot attach the volume again for the hand-over, it stays detaching",
				"agent", nodeAgent.nodeID, "volume", volumeName, "instance", consumer.instanceID, "error", attachError.Error())
			nodeAgent.markReleasePending(volumeName)
			return handOverPending
		}
	}
	committed, transactionError := nodeAgent.store.Transaction(ctx, compares, operations, nil)
	if transactionError != nil || !committed {
		nodeAgent.undoProviderAttach(ctx, volumeProvider, volumeName, providerHeldBefore, record.MountPath())
		logging.Default().Warn("the hand-over of the volume was not saved",
			"agent", nodeAgent.nodeID, "volume", volumeName, "instance", consumer.instanceID, "committed", strconv.FormatBool(committed), "error", fmt.Sprint(transactionError))
		return handOverRefused
	}
	nodeAgent.clearReleasePending(volumeName)
	return handOverDone
}

// finishVolumeReleases is volume step B after the container removal: when the container is gone it finishes
// each exclusive release and deletes each shared attachment; otherwise every volume stays pending.
func (nodeAgent *Agent) finishVolumeReleases(ctx context.Context, instanceID string, plan volumeReleasePlan, removalError error) {
	containerGone := removalError == nil // the caller has confirmed it
	for _, volumeName := range plan.exclusiveVolumes {
		if !containerGone {
			nodeAgent.markReleasePending(volumeName)
			continue
		}
		nodeAgent.finishExclusiveRelease(ctx, volumeName, instanceID)
	}
	for _, volumeName := range plan.sharedVolumes {
		if !containerGone {
			nodeAgent.markReleasePending(volumeName)
			continue
		}
		nodeAgent.deleteSharedAttachment(ctx, volumeName, instanceID)
	}
}

// finishExclusiveRelease runs steps 4 to 6 of a release (M326 decision 6): a fresh read that must still say
// detaching on this node naming the instance, no container using the volume (M358), the provider detach, and
// the finalize transaction. Any failure,
// a refused finalize included, leaves the record detaching and the volume pending (dated by the cycle, so it is
// not repeated in the same cycle); a later sweep rereads the whole record. Another owner or state found by
// that read ends the release with no provider call and no write.
func (nodeAgent *Agent) finishExclusiveRelease(ctx context.Context, volumeName string, instanceID string) {
	record, readError := types.ReadExclusiveVolumeRecord(ctx, nodeAgent.store, volumeName)
	if readError != nil {
		nodeAgent.markReleasePending(volumeName)
		return
	}
	if record.State() != types.VolumeDetaching || record.Node() != nodeAgent.nodeID || record.Instance() != instanceID {
		nodeAgent.clearReleasePending(volumeName)
		return
	}
	if nodeAgent.isStillMounted(ctx, volumeName, record.MountPath()) {
		nodeAgent.markReleasePending(volumeName)
		return
	}
	volumeProvider := nodeAgent.storageProviderForVolume(ctx, volumeName)
	if detachError := volumeProvider.DetachVolume(ctx, volumeName, nodeAgent.nodeID); detachError != nil {
		logging.Default().Error("failed to detach volume, it stays detaching", "volume", volumeName, "node", nodeAgent.nodeID, "error", detachError.Error())
		nodeAgent.markReleasePending(volumeName)
		return
	}
	compares, operations := types.BuildVolumeReleaseFinalizeTransaction(record)
	committed, transactionError := nodeAgent.store.Transaction(ctx, compares, operations, nil)
	if transactionError != nil {
		logging.Default().Error("failed to save the released volume, it stays detaching", "volume", volumeName, "error", transactionError.Error())
		nodeAgent.markReleasePending(volumeName)
		return
	}
	if !committed {
		// Any key of the record may have changed, not only the owner's (a resize, a snapshot name): the volume stays
		// pending and a later cycle's sweep reads the whole record again and decides from it. Nothing is resent.
		logging.Default().Info("the record changed before the release was saved, the sweep decides again from a fresh read",
			"agent", nodeAgent.nodeID, "volume", volumeName)
		nodeAgent.markReleasePending(volumeName)
		return
	}
	nodeAgent.clearReleasePending(volumeName)
}

// deleteSharedAttachment deletes this node's attachment of a shared volume for the instance, and detaches the
// volume from this node when no attachment of the node is left (Flow 14). A failure leaves it pending, and so
// does a container that still has the volume when this is the node's last attachment (M358).
func (nodeAgent *Agent) deleteSharedAttachment(ctx context.Context, volumeName string, instanceID string) {
	if nodeAgent.isLastAttachmentInUse(ctx, volumeName, instanceID) {
		nodeAgent.markReleasePending(volumeName)
		return
	}
	if deleteError := nodeAgent.store.Delete(ctx, types.KeyObservedVolumeAttachment(volumeName, nodeAgent.nodeID, instanceID)); deleteError != nil {
		logging.Default().Error("failed to delete volume attachment", "volume", volumeName, "instance", instanceID, "error", deleteError.Error())
		nodeAgent.markReleasePending(volumeName)
		return
	}
	remainingAttachments, scanError := nodeAgent.store.Scan(ctx, types.ScanObservedVolumeNodeAttachments(volumeName, nodeAgent.nodeID))
	if scanError != nil {
		nodeAgent.markReleasePending(volumeName)
		return
	}
	if len(remainingAttachments) == 0 {
		volumeProvider := nodeAgent.storageProviderForVolume(ctx, volumeName)
		if detachError := volumeProvider.DetachVolume(ctx, volumeName, nodeAgent.nodeID); detachError != nil {
			logging.Default().Error("failed to detach volume", "volume", volumeName, "node", nodeAgent.nodeID, "error", detachError.Error())
			nodeAgent.markReleasePending(volumeName)
			return
		}
	}
	nodeAgent.clearReleasePending(volumeName)
}

// isLastAttachmentInUse reports whether the instance holds this node's only attachment of the shared volume
// while a container still has it, or that cannot be read: then neither the key nor the provider is touched.
func (nodeAgent *Agent) isLastAttachmentInUse(ctx context.Context, volumeName string, instanceID string) bool {
	attachments, scanError := nodeAgent.store.Scan(ctx, types.ScanObservedVolumeNodeAttachments(volumeName, nodeAgent.nodeID))
	if scanError != nil {
		return true
	}
	ownKey := types.KeyObservedVolumeAttachment(volumeName, nodeAgent.nodeID, instanceID)
	if len(attachments) != 1 || attachments[0].Key != ownKey {
		return false
	}
	return nodeAgent.isSharedPathMounted(ctx, volumeName, string(attachments[0].Value))
}

// markReleasePending records that a volume's release did not finish in this cycle; the sweep retries it from
// the next cycle on.
func (nodeAgent *Agent) markReleasePending(volumeName string) {
	nodeAgent.pendingVolumeReleases[volumeName] = nodeAgent.reconcileCycleCount
}

// clearReleasePending forgets a volume whose release finished or ended.
func (nodeAgent *Agent) clearReleasePending(volumeName string) {
	delete(nodeAgent.pendingVolumeReleases, volumeName)
	delete(nodeAgent.keptVolumeClaimants, volumeName)
}
