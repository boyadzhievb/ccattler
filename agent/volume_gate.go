// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"sort"
	"strings"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

const (
	// volumeWaitReasonPrefix starts every status reason of an instance waiting for its volumes (M316 D2).
	volumeWaitReasonPrefix = "waiting for volumes: "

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
	if nodeAgent.publishStatusReason(ctx, instanceInfo, reason, nodeAgent.pendingStateChangeForRefusal(ctx, instanceInfo)...) {
		nodeAgent.volumeStartRefusals[instanceInfo.id] = reason
	}
	return false
}

// pendingStateChangeForRefusal returns the put that sets the state to pending
// when the state recorded now is running or starting: a refused instance has no
// running container, so it must not look routable (M316 2.4). Any other state,
// such as a pulling written earlier in this cycle, stays. One store read.
func (nodeAgent *Agent) pendingStateChangeForRefusal(ctx context.Context, instanceInfo placedInstanceInfo) []store.Op {
	stateKey := types.KeyObservedInstanceState(instanceInfo.id)
	stateFact, readError := nodeAgent.store.Get(ctx, stateKey)
	if readError != nil {
		return nil
	}
	if recordedState := types.InstanceState(stateFact.Value); recordedState != types.InstanceRunning && recordedState != types.InstanceStarting {
		return nil
	}
	return []store.Op{{Type: store.OpPut, Key: stateKey, Value: []byte(types.InstancePending)}}
}

// ensureVolumesReadyForStart publishes "waiting for volumes" and attaches the
// declared volumes to this node. Returns true when all of them are ready.
func (nodeAgent *Agent) ensureVolumesReadyForStart(ctx context.Context, instanceInfo placedInstanceInfo, declaredVolumes map[string]string) bool {
	nodeAgent.publishStatusReason(ctx, instanceInfo, "waiting for volumes")
	volumesReady, attachError := nodeAgent.ensureVolumesAttachedForInstance(ctx, instanceInfo, declaredVolumes)
	if attachError != nil {
		logging.Default().Error("volume error", "agent", nodeAgent.nodeID, "instance", instanceInfo.id, "error", attachError.Error())
	}
	return volumesReady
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
	for instanceID := range nodeAgent.volumeStartRefusals {
		if !desiredByID[instanceID] {
			delete(nodeAgent.volumeStartRefusals, instanceID)
		}
	}
	for instanceID := range nodeAgent.volumeWarningsChecked {
		if !desiredByID[instanceID] {
			delete(nodeAgent.volumeWarningsChecked, instanceID)
		}
	}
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
