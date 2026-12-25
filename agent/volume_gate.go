// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"maps"
	"sort"
	"strings"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

const (
	// volumeWaitReasonPrefix starts every status reason of an instance waiting for its volumes (M316 D2).
	volumeWaitReasonPrefix = "waiting for volumes: "

	// mountScanWaitReason is the wait while a new look at the containers' mounts is not due yet (M358).
	mountScanWaitReason = "the next look at the containers' mounts is not due yet"

	// noStorageBackendReason is the status reason of an instance with volumes on an agent without a storage backend (M316 D2).
	noStorageBackendReason = "waiting for storage: this node's agent has no storage backend " +
		"(start cca agent with --storage-backend and --storage-dir)"

	// unreadableVolumeDeclarationsReason is the status reason prefix when the volume declarations cannot be read (M316 D2).
	unreadableVolumeDeclarationsReason = volumeWaitReasonPrefix + "cannot read the service's volume declarations: "
)

// checkVolumeStartGate decides whether an instance may be started with respect
// to its volumes, before any work with side effects (M316 D1). It returns the
// service's volume declarations, read once, and false when the start is refused:
// the declarations cannot be read, or they exist and the agent has no backend.
func (nodeAgent *Agent) checkVolumeStartGate(ctx context.Context, instanceInfo placedInstanceInfo) (map[string]string, bool) {
	declaredVolumes, readError := nodeAgent.lookupServiceVolumeMountsFromStore(ctx, instanceInfo.service)
	if readError != nil {
		return nil, nodeAgent.refuseVolumeStart(ctx, instanceInfo, nil, unreadableVolumeDeclarationsReason+readError.Error())
	}
	if len(declaredVolumes) > 0 && nodeAgent.storageProvider == nil {
		return nil, nodeAgent.refuseVolumeStart(ctx, instanceInfo, declaredVolumes, noStorageBackendReason)
	}
	return declaredVolumes, true
}

// refuseVolumeStart keeps the instance's state as it was, writes the reason
// (guarded; an unchanged reason is dropped) and logs one warning when the
// reason differs from the last one logged. A recorded running or starting state
// becomes pending in the same write. Always returns false (no start).
func (nodeAgent *Agent) refuseVolumeStart(ctx context.Context, instanceInfo placedInstanceInfo, declaredVolumes map[string]string, reason string) bool {
	if nodeAgent.volumeStartRefusals[instanceInfo.id] != reason {
		logging.Default().Warn("instance not started: its volumes cannot be mounted",
			"agent", nodeAgent.nodeID, "instance", instanceInfo.id, "service", instanceInfo.service,
			"volumes", strings.Join(sortedVolumeNames(declaredVolumes), ","), "reason", reason)
	}
	if nodeAgent.publishRefusalReason(ctx, instanceInfo, reason) {
		nodeAgent.volumeStartRefusals[instanceInfo.id] = reason
	}
	return false
}

// publishRefusalReason writes the refusal's reason. A recorded running or
// starting state becomes pending in the same CAS write that never overwrites a
// concurrent stopped (M241 2i.1); any other state stays, only the reason is
// written (M316 2.4).
func (nodeAgent *Agent) publishRefusalReason(ctx context.Context, instanceInfo placedInstanceInfo, reason string) bool {
	stateFact, readError := nodeAgent.store.Get(ctx, types.KeyObservedInstanceState(instanceInfo.id))
	if readError == nil {
		recordedState := types.InstanceState(stateFact.Value)
		if recordedState == types.InstanceRunning || recordedState == types.InstanceStarting {
			return nodeAgent.publishInstanceStateUnlessStopped(ctx, instanceInfo, types.InstancePending,
				[]store.Op{statusReasonChange(instanceInfo.id, reason)})
		}
	}
	return nodeAgent.publishStatusReason(ctx, instanceInfo, reason)
}

// ensureVolumesReadyForStart attaches the declared volumes to this node and
// returns true when all of them are ready. When one is not, it publishes the
// reason ("waiting for volumes: ...") naming what the start waits for.
func (nodeAgent *Agent) ensureVolumesReadyForStart(ctx context.Context, instanceInfo placedInstanceInfo, declaredVolumes map[string]string) bool {
	notReadyReason, attachError := nodeAgent.ensureVolumesAttachedForInstance(ctx, instanceInfo, declaredVolumes)
	return nodeAgent.reportVolumeWait(ctx, instanceInfo, notReadyReason, attachError)
}

// areVolumesFreeBeforeSetup asks, before any setup step runs, whether the instance may have its volumes: a
// waiting instance runs none, such as a database migration (M358). The start asks again before the claim.
func (nodeAgent *Agent) areVolumesFreeBeforeSetup(ctx context.Context, instanceInfo placedInstanceInfo, declaredVolumes map[string]string) bool {
	notReadyReason, checkError := nodeAgent.checkVolumesFree(ctx, instanceInfo, declaredVolumes)
	return nodeAgent.reportVolumeWait(ctx, instanceInfo, notReadyReason, checkError)
}

// reportVolumeWait returns true when there is nothing to wait for, else publishes the reason; a waiting
// instance recorded running or starting becomes pending, so that it gets no traffic (M358).
func (nodeAgent *Agent) reportVolumeWait(ctx context.Context, instanceInfo placedInstanceInfo, notReadyReason string, attachError error) bool {
	if attachError != nil {
		logging.Default().Error("volume error", "agent", nodeAgent.nodeID, "instance", instanceInfo.id, "error", attachError.Error())
		notReadyReason = attachError.Error()
	}
	if notReadyReason == "" {
		return true
	}
	if notReadyReason == mountScanWaitReason && nodeAgent.isAlreadyExplained(ctx, instanceInfo.id) {
		return false // the reason it has says more, and nothing was looked at since
	}
	nodeAgent.publishRefusalReason(ctx, instanceInfo, volumeWaitReasonPrefix+notReadyReason)
	return false
}

// isAlreadyExplained reports whether the instance is shown as not running, with a reason for it.
func (nodeAgent *Agent) isAlreadyExplained(ctx context.Context, instanceID string) bool {
	stateFact, stateError := nodeAgent.store.Get(ctx, types.KeyObservedInstanceState(instanceID))
	if stateError == nil {
		state := types.InstanceState(stateFact.Value)
		if state == types.InstanceRunning || state == types.InstanceStarting {
			return false
		}
	}
	reasonFact, reasonError := nodeAgent.store.Get(ctx, types.KeyObservedInstanceStatusReason(instanceID))
	return reasonError == nil && len(reasonFact.Value) > 0
}

// warnRunningInstanceWithoutStorage logs one warning for a running instance
// whose service declares volumes while this agent has no storage backend. It
// reads the declarations once per instance, writes nothing and stops nothing (M316 D4).
func (nodeAgent *Agent) warnRunningInstanceWithoutStorage(ctx context.Context, instanceInfo placedInstanceInfo) {
	if nodeAgent.storageProvider != nil || nodeAgent.volumeWarningsChecked[instanceInfo.id] {
		return
	}
	declaredVolumes, readError := nodeAgent.lookupServiceVolumeMountsFromStore(ctx, instanceInfo.service)
	if readError != nil {
		return // the next cycle reads again
	}
	nodeAgent.volumeWarningsChecked[instanceInfo.id] = true
	if len(declaredVolumes) == 0 {
		return
	}
	logging.Default().Warn("running instance declares volumes but this agent has no storage backend: its next start will be refused",
		"agent", nodeAgent.nodeID, "instance", instanceInfo.id, "service", instanceInfo.service,
		"volumes", strings.Join(sortedVolumeNames(declaredVolumes), ","))
}

// cleanupStaleVolumeGateState drops the per-instance volume gate entries of
// instances no longer placed on this node.
func (nodeAgent *Agent) cleanupStaleVolumeGateState(desiredByID map[string]bool) {
	maps.DeleteFunc(nodeAgent.volumeStartRefusals, func(instanceID string, _ string) bool {
		return !desiredByID[instanceID]
	})
	maps.DeleteFunc(nodeAgent.volumeWarningsChecked, func(instanceID string, _ bool) bool {
		return !desiredByID[instanceID]
	})
	maps.DeleteFunc(nodeAgent.volumeRepairsChecked, func(instanceID string, _ bool) bool {
		return !desiredByID[instanceID]
	})
}

// sortedVolumeNames returns the volume names of a declaration map in sorted order.
func sortedVolumeNames(declaredVolumes map[string]string) []string {
	volumeNames := make([]string, 0, len(declaredVolumes))
	for volumeName := range declaredVolumes {
		volumeNames = append(volumeNames, volumeName)
	}
	sort.Strings(volumeNames)
	return volumeNames
}
