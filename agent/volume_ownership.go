// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// volume_ownership.go decides whether an instance may have an exclusive volume now (M358): the runtime's
// mounts are the lock between containers, the volume record the lock between nodes.
package agent

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/storage"
	"github.com/boyadzhievb/ccattler/types"
)

// readContainerMounts returns the runtime's mount report. One reading serves until a container is started or
// stopped (invalidateContainerMounts), so no decision rests on a reading taken before either. After a slow scan
// a new one may not be due yet: errMountScanNotDue, never an older reading (M358).
func (nodeAgent *Agent) readContainerMounts(ctx context.Context) ([]runtime.ContainerMounts, error) {
	if !nodeAgent.mountReadingValid && !nodeAgent.mountPace.due() {
		return nil, errMountScanNotDue
	}
	return nodeAgent.scanForOwnership(ctx)
}

// scanForOwnership is the scan the pace counts: it decides when the next one is due.
func (nodeAgent *Agent) scanForOwnership(ctx context.Context) ([]runtime.ContainerMounts, error) {
	if nodeAgent.mountReadingValid {
		return nodeAgent.mountReading, nil
	}
	started := nodeAgent.mountPace.now()
	reports, readError := nodeAgent.scanContainerMounts(ctx)
	nodeAgent.mountPace.finished(nodeAgent.reconcileCycleCount, started)
	return reports, readError
}

// scanContainerMounts reads the mounts whether a scan is due or not and leaves the pace as it is: for the grace
// period of a stop, which must neither wait for a scan nor put off the next one of a waiting instance (M358).
func (nodeAgent *Agent) scanContainerMounts(ctx context.Context) ([]runtime.ContainerMounts, error) {
	if nodeAgent.mountReadingValid {
		return nodeAgent.mountReading, nil
	}
	reports, readError := nodeAgent.runtime.ContainerMounts(ctx)
	if readError != nil {
		return nil, readError
	}
	nodeAgent.mountReading, nodeAgent.mountReadingValid = reports, true
	return reports, nil
}

// invalidateContainerMounts drops the reading: a container was started or stopped, or a cycle begins.
func (nodeAgent *Agent) invalidateContainerMounts() {
	nodeAgent.mountReading, nodeAgent.mountReadingValid = nil, false
}

// scanAgainForRelease drops the reading before the last question of a release and, in a cycle that has scanned
// already, takes the new one at once (M358).
func (nodeAgent *Agent) scanAgainForRelease(ctx context.Context) {
	nodeAgent.invalidateContainerMounts()
	if nodeAgent.mountPace.scannedIn(nodeAgent.reconcileCycleCount) {
		_, _ = nodeAgent.scanForOwnership(ctx) // a failure is read and reported by the caller
	}
}

// isStillMounted reports whether any container, with or without a process, has one of the host paths: the last
// question before a detach or a release. "Mounted" or unreadable may come from the cycle's reading; "free" only
// from a new one (M358).
func (nodeAgent *Agent) isStillMounted(ctx context.Context, volumeName string, hostPaths ...string) bool {
	if nodeAgent.mountReadingValid && nodeAgent.isMountedInReading(ctx, volumeName, hostPaths) {
		return true
	}
	nodeAgent.scanAgainForRelease(ctx)
	return nodeAgent.isMountedInReading(ctx, volumeName, hostPaths)
}

// isMountedInReading answers isStillMounted from the current reading; a failed or not due one counts as mounted.
func (nodeAgent *Agent) isMountedInReading(ctx context.Context, volumeName string, hostPaths []string) bool {
	for _, hostPath := range hostPaths {
		reports, readError := nodeAgent.readVolumeMounts(ctx, hostPath)
		if errors.Is(readError, errMountScanNotDue) {
			return true
		}
		if readError != nil {
			logging.Default().Warn("cannot read the container mounts, the volume stays claimed and attached",
				"agent", nodeAgent.nodeID, "volume", volumeName, "error", readError.Error())
			return true
		}
		if containers := containersMounting(reports, hostPath); len(containers) > 0 {
			logging.Default().Info("the volume is still mounted, it stays claimed and attached",
				"agent", nodeAgent.nodeID, "volume", volumeName, "containers", strings.Join(containers, ","))
			return true
		}
	}
	return false
}

// isSharedPathMounted is isStillMounted for a shared volume: the paths are compared as text, so that no
// directory of a shared volume is looked up.
func (nodeAgent *Agent) isSharedPathMounted(ctx context.Context, volumeName string, hostPath string) bool {
	if nodeAgent.mountReadingValid && len(containersMounting(nodeAgent.mountReading, hostPath)) > 0 {
		return true
	}
	nodeAgent.scanAgainForRelease(ctx)
	reports, readError := nodeAgent.readContainerMounts(ctx)
	if errors.Is(readError, errMountScanNotDue) {
		return true
	}
	if readError != nil {
		logging.Default().Warn("cannot read the container mounts, the volume stays attached",
			"agent", nodeAgent.nodeID, "volume", volumeName, "error", readError.Error())
		return true
	}
	return len(containersMounting(reports, hostPath)) > 0
}

// pathsOverlap reports whether one host path is the other, or lies inside it: a container that mounts a
// parent or a child of the volume's directory uses the volume.
func pathsOverlap(leftPath string, rightPath string) bool {
	left, right := filepath.Clean(leftPath), filepath.Clean(rightPath)
	separator := string(filepath.Separator)
	return left == right || strings.HasPrefix(left, strings.TrimSuffix(right, separator)+separator) ||
		strings.HasPrefix(right, strings.TrimSuffix(left, separator)+separator)
}

// containersUsing names the containers with a live process that mount the host path: who may start depends on
// it. One entry per container, never merged: the instance it is established as, else
// "container/NAMESPACE/NAME" ("container/NAME" without namespaces). Sorted.
func containersUsing(reports []runtime.ContainerMounts, hostPath string) []string {
	var users []string
	for _, report := range reports {
		if report.ProcessGone || report.Unreadable || !mountsPath(report, hostPath) {
			continue
		}
		name := report.InstanceID
		if name == "" {
			name = types.ForeignContainerPrefix + report.DisplayName()
		}
		users = append(users, name)
	}
	slices.Sort(users)
	return users
}

// otherUsers returns the users besides the instance's one own container.
func otherUsers(users []string, instanceID string) []string {
	if index := slices.Index(users, instanceID); index >= 0 {
		return slices.Concat(users[:index], users[index+1:])
	}
	return users
}

// containersMounting names every container that mounts the host path, also one without a process: whether the
// volume may be released depends on it. Container names, sorted.
func containersMounting(reports []runtime.ContainerMounts, hostPath string) []string {
	var containers []string
	for _, report := range reports {
		if mountsPath(report, hostPath) {
			containers = append(containers, report.DisplayName())
		}
	}
	slices.Sort(containers)
	return containers
}

// unreadableContainers names the containers whose mounts cannot be read: each may have any volume. Sorted.
func unreadableContainers(reports []runtime.ContainerMounts) []string {
	var containers []string
	for _, report := range reports {
		if report.Unreadable {
			containers = append(containers, report.DisplayName())
		}
	}
	slices.Sort(containers)
	return containers
}

// unansweredContainers names the containers without a process that may have any volume mounted because a
// mounted path does not answer. Sorted.
func unansweredContainers(reports []runtime.ContainerMounts) []string {
	var containers []string
	for _, report := range reports {
		if report.UnansweredMount {
			containers = append(containers, report.DisplayName())
		}
	}
	slices.Sort(containers)
	return containers
}

// mountsPath reports whether the container has the host path, or a parent or child of it, mounted. One whose
// mounts cannot be read counts as mounting every path.
func mountsPath(report runtime.ContainerMounts, hostPath string) bool {
	if hostPath != "" && (report.Unreadable || report.UnansweredMount) {
		return true
	}
	return hostPath != "" && slices.ContainsFunc(report.HostPaths, func(mounted string) bool {
		return pathsOverlap(mounted, hostPath)
	})
}

// lookupStorageProvider returns the volume's provider; an error when its type cannot be read, so that a
// volume is never taken as shared on an unknown.
func (nodeAgent *Agent) lookupStorageProvider(ctx context.Context, volumeName string) (storage.StorageProvider, error) {
	if nodeAgent.localStorageProvider == nil {
		return nodeAgent.storageProvider, nil
	}
	volumeType, readError := nodeAgent.readVolumeType(ctx, volumeName)
	if readError != nil {
		return nil, readError
	}
	if volumeType == localVolumeType {
		return nodeAgent.localStorageProvider, nil
	}
	return nodeAgent.storageProvider, nil
}

// volumeCandidates returns the sorted IDs of the instances that should run here and declare the volume.
func (nodeAgent *Agent) volumeCandidates(ctx context.Context, volumeName string) ([]string, error) {
	placed := nodeAgent.placedThisCycle
	if placed == nil {
		scanned, scanError := nodeAgent.findInstancesPlacedOnThisNode(ctx)
		if scanError != nil {
			return nil, scanError
		}
		placed = scanned
	}
	declaresByService := make(map[string]bool)
	var candidates []string
	for _, instanceInfo := range placed {
		declares, known := declaresByService[instanceInfo.service]
		if !known {
			declaredVolumes, readError := nodeAgent.lookupServiceVolumeMountsFromStore(ctx, instanceInfo.service)
			if readError != nil {
				return nil, readError
			}
			_, declares = declaredVolumes[volumeName]
			declaresByService[instanceInfo.service] = declares
		}
		if declares {
			candidates = append(candidates, instanceInfo.id)
		}
	}
	slices.Sort(candidates)
	return candidates, nil
}

// exclusiveOwnershipReason says why the instance must not have the exclusive volume of the record now, ""
// when it may: a stored conflict, another container on the volume's directory, or another recorded owner.
func (nodeAgent *Agent) exclusiveOwnershipReason(ctx context.Context, instanceInfo placedInstanceInfo,
	record *types.ExclusiveVolumeRecord) string {
	volumeName := record.VolumeName
	conflicts, readError := nodeAgent.loadVolumeConflicts(ctx)
	if readError != nil {
		return fmt.Sprintf("volume %s: cannot read the recorded conflicts: %v", volumeName, readError)
	}
	holderReason := nodeAgent.volumeHolderReason(ctx, instanceInfo, volumeName, record.MountPath())
	if holderReason != "" && holderReason != mountScanWaitReason {
		return holderReason
	}
	if conflict, conflicted := conflicts[volumeName]; conflicted {
		return describeConflict(volumeName, conflict)
	}
	if holderReason != "" {
		return holderReason
	}
	return nodeAgent.recordedOwnerReason(ctx, instanceInfo, record)
}

// volumeHolderReason says which other container has the volume's directory mounted, "" when none. Mounts
// that cannot be read count as in use. Two or more users are recorded as a conflict. The instance's own
// container that waits or is paused is removed only with proof that it never ran (M374), any other stopped first.
func (nodeAgent *Agent) volumeHolderReason(ctx context.Context, instanceInfo placedInstanceInfo, volumeName string, hostPath string) string {
	if hostPath == "" {
		return ""
	}
	reports, readError := nodeAgent.readVolumeMounts(ctx, hostPath)
	if errors.Is(readError, errMountScanNotDue) {
		return mountScanWaitReason
	}
	if readError != nil {
		return fmt.Sprintf("volume %s: cannot read which containers have it mounted: %v", volumeName, readError)
	}
	users := containersUsing(reports, hostPath)
	if len(users) > 1 {
		nodeAgent.recordVolumeConflict(ctx, volumeName, types.VolumeConflict{HostPath: hostPath, Instances: users})
	}
	others := otherUsers(users, instanceInfo.id)
	if len(others) > 0 {
		return fmt.Sprintf("volume %s is in use by %s", volumeName, strings.Join(others, ", "))
	}
	if unreadable := unreadableContainers(reports); len(unreadable) > 0 {
		return fmt.Sprintf("volume %s: cannot read container %s, which may have it mounted", volumeName, strings.Join(unreadable, ", "))
	}
	if len(users) == 0 {
		return ""
	}
	ownStatus, statusError := nodeAgent.runtime.Status(ctx, instanceInfo.id)
	switch {
	case statusError != nil && !errors.Is(statusError, runtime.ErrNotFound):
		return fmt.Sprintf("volume %s: cannot look up the previous container of %s: %v", volumeName, instanceInfo.id, statusError)
	case statusError == nil && ownStatus.StateUnknown:
		return fmt.Sprintf("volume %s: the state of the previous container of %s is unknown: %s", volumeName, instanceInfo.id, ownStatus.Error)
	case statusError == nil && ownStatus.Running:
		return "" // already running: the start is a no-op
	case statusError == nil && ownStatus.Unended:
		return nodeAgent.removeUnstartedContainer(ctx, instanceInfo, volumeName)
	}
	if stopError := nodeAgent.stopAheadOfStart(ctx, instanceInfo.id, instanceInfo.service); stopError != nil {
		return fmt.Sprintf("volume %s is still used by the previous container of %s: %v", volumeName, instanceInfo.id, stopError)
	}
	return ""
}

// removeUnstartedContainer has the runtime remove the instance's own container that waits or is paused, which
// it does only with proof; else the volume stays with it and the reason says why (M374).
func (nodeAgent *Agent) removeUnstartedContainer(ctx context.Context, instanceInfo placedInstanceInfo, volumeName string) string {
	remover, canRemove := nodeAgent.runtime.(runtime.UnstartedRemover)
	if !canRemove {
		return fmt.Sprintf("volume %s: the previous container of %s is paused or not started and is kept", volumeName, instanceInfo.id)
	}
	if removeError := remover.RemoveUnstarted(ctx, instanceInfo.id, instanceInfo.service); removeError != nil {
		return fmt.Sprintf("volume %s is still used by the previous container of %s, which is kept: %v", volumeName,
			instanceInfo.id, removeError)
	}
	nodeAgent.invalidateContainerMounts()
	nodeAgent.mountPace.allowNow() // what held the volume is gone
	return ""
}

// recordedOwnerReason applies the record's owner: only the recorded instance may start while it is wanted
// here. A record attached or detaching without an instance has an unknown owner, so that of several
// candidates none starts; no order among them proves ownership.
func (nodeAgent *Agent) recordedOwnerReason(ctx context.Context, instanceInfo placedInstanceInfo, record *types.ExclusiveVolumeRecord) string {
	volumeName, state, owner := record.VolumeName, record.State(), record.Instance()
	if (state != types.VolumeAttached && state != types.VolumeDetaching) || owner == instanceInfo.id {
		return ""
	}
	candidates, readError := nodeAgent.volumeCandidates(ctx, volumeName)
	if readError != nil {
		return fmt.Sprintf("volume %s: cannot read which instances declare it: %v", volumeName, readError)
	}
	if owner != "" {
		if slices.Contains(candidates, owner) {
			return fmt.Sprintf("volume %s belongs to %s", volumeName, owner)
		}
		return ""
	}
	if !slices.ContainsFunc(candidates, func(candidate string) bool { return candidate != instanceInfo.id }) {
		return ""
	}
	conflict := types.VolumeConflict{HostPath: record.MountPath(), Instances: candidates, UnknownOwner: true}
	nodeAgent.recordVolumeConflict(ctx, volumeName, conflict)
	return describeConflict(volumeName, conflict)
}

// describeConflict is the reason shown for a conflicted volume.
func describeConflict(volumeName string, conflict types.VolumeConflict) string {
	if conflict.UnknownOwner {
		return fmt.Sprintf("volume %s has no recorded owner and is wanted by %s: none of them starts",
			volumeName, strings.Join(conflict.Instances, ", "))
	}
	return fmt.Sprintf("volume %s conflict: mounted by %s", volumeName, strings.Join(conflict.Instances, ", "))
}

// checkVolumesFree asks for every exclusive volume of the instance, before any of them is claimed, whether it
// may have it: a claim on one volume while another is held elsewhere would block that volume for others.
func (nodeAgent *Agent) checkVolumesFree(ctx context.Context, instanceInfo placedInstanceInfo, declaredVolumes map[string]string) (string, error) {
	for _, volumeName := range sortedVolumeNames(declaredVolumes) {
		record, readError := types.ReadExclusiveVolumeRecord(ctx, nodeAgent.store, volumeName)
		if readError != nil {
			return "", readError
		}
		volumeProvider, providerError := nodeAgent.lookupStorageProvider(ctx, volumeName)
		if providerError != nil {
			return "", providerError
		}
		if record.State() == "" {
			return fmt.Sprintf("volume %s has no recorded state", volumeName), nil
		}
		if volumeProvider.SupportsSharedAttach() {
			continue
		}
		if stopReason := nodeAgent.unconfirmedStopReason(ctx, instanceInfo.id, record); stopReason != "" {
			return stopReason, nil
		}
		decision, waitReason := decideExclusiveAttach(record, nodeAgent.nodeID, instanceInfo.id, volumeProvider.NodeLocal())
		if decision == exclusiveAttachWait {
			return waitReason, nil
		}
		if ownershipReason := nodeAgent.exclusiveOwnershipReason(ctx, instanceInfo, record); ownershipReason != "" {
			return ownershipReason, nil
		}
	}
	return "", nil
}

// isReplacementImageReady makes the recorded image available before the running container of an instance with
// an exclusive volume is stopped, so the download does not lengthen the interval without a container. The
// old container is not published as pulling: it still serves.
func (nodeAgent *Agent) isReplacementImageReady(ctx context.Context, instanceInfo placedInstanceInfo) bool {
	imagePuller, supportsPull := nodeAgent.runtime.(runtime.ImagePuller)
	if !supportsPull || !nodeAgent.declaresExclusiveVolume(ctx, instanceInfo.service) {
		return true
	}
	image := nodeAgent.lookupInstanceImageFromStore(ctx, instanceInfo)
	if image == "" {
		return false
	}
	if nodeAgent.decideImagePull(ctx, imagePuller, instanceInfo.service, image) != imagePullNeeded {
		return true
	}
	if nodeAgent.isImagePullDeferred(instanceInfo.id) {
		return false
	}
	secretValues, secretsReady := nodeAgent.prepareInstanceSecretMaterial(ctx, instanceInfo)
	if !secretsReady {
		return false
	}
	credentials := nodeAgent.resolveImagePullCredentials(ctx, instanceInfo.service, secretValues)
	if pullError := nodeAgent.pullInstanceImage(ctx, imagePuller, instanceInfo.id, image, credentials); pullError != nil {
		nodeAgent.countImagePullFailure(instanceInfo.id, pullError.Error())
		nodeAgent.publishStatusReason(ctx, instanceInfo, "cannot pull image "+image+", the running container is kept: "+pullError.Error())
		return false
	}
	return true
}

// exclusiveVolumePaths returns those host paths that are, hold or lie in the directory of a recorded volume
// that is not shared. The runtime asks before it calls a leftover of an interrupted start gone (M374 D4).
func (nodeAgent *Agent) exclusiveVolumePaths(ctx context.Context, hostPaths []string) ([]string, error) {
	if nodeAgent.storageProvider == nil {
		return nil, nil
	}
	records, readError := types.ReadVolumeRecords(ctx, nodeAgent.store)
	if readError != nil {
		return nil, readError
	}
	records = slices.DeleteFunc(slices.Clone(records), func(record *types.ExclusiveVolumeRecord) bool {
		volumeProvider, providerError := nodeAgent.lookupStorageProvider(ctx, record.VolumeName)
		return record.MountPath() == "" || (providerError == nil && volumeProvider.SupportsSharedAttach())
	})
	var exclusive []string
	for _, hostPath := range hostPaths {
		if slices.ContainsFunc(records, func(record *types.ExclusiveVolumeRecord) bool {
			return pathsOverlap(hostPath, record.MountPath())
		}) {
			exclusive = append(exclusive, hostPath)
		}
	}
	return exclusive, nil
}
