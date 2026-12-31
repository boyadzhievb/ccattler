// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// outdated_state.go records as pending the instances whose recorded running or starting state is about to be,
// or already is, outdated: at the agent's stop and at the beginning of a cycle (M379 D1, D5).
package agent

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

const (
	// failedRecordRetryInterval is the pause between two tries to record what a first pass could not.
	failedRecordRetryInterval = 500 * time.Millisecond

	// failedRecordRetryLimit bounds those tries together, so that the node's starts are not held up longer.
	failedRecordRetryLimit = 5 * time.Second
)

// recordPendingWithReason makes a placed instance recorded running or starting pending with the reason, in a
// write that compares state, placement and incarnation. False when it could not be read or written (an unreadable
// incarnation too: nothing is published without it, M339); true when the instance is no longer placed here.
func (nodeAgent *Agent) recordPendingWithReason(ctx context.Context, instanceID string, reason types.PendingReason) bool {
	instanceInfo, readError := nodeAgent.instanceFacts.readCurrentPlacement(ctx, instanceID)
	if errors.Is(readError, store.ErrKeyNotFound) {
		return true
	}
	if readError != nil || instanceInfo.incarnation.unreadable {
		return false
	}
	return nodeAgent.publishInstanceStateUnlessStopped(ctx, instanceInfo, types.InstancePending,
		[]store.Op{statusReasonChange(instanceID, string(reason))}, types.InstanceRunning, types.InstanceStarting)
}

// isEndedContainer reports whether the listed container's workload has exited, as after a reboot: not one that
// runs, cannot be read, was left by an interrupted start, waits to be started or is paused (M374).
func isEndedContainer(status runtime.Status) bool {
	return !status.Running && !status.StateUnknown && !status.Leftover && !status.Unended
}

// recordMissingContainers records every placed instance without a container, whose scanned state may be running
// or starting, before anything is started; an evicted one is ended by the rules of its drain (M368). Until that
// once succeeded, an ended container counts as none unless this process started it; failures are retried (D5).
func (nodeAgent *Agent) recordMissingContainers(ctx context.Context, view cycleView, evictedIDs []string) {
	evicted := make(map[string]bool, len(evictedIDs))
	for _, instanceID := range evictedIDs {
		evicted[instanceID] = true
	}
	reason, workers := types.PendingReasonNoContainer, 1
	if !nodeAgent.containerlessRecorded { // the first pass may concern every instance, as after a power loss
		reason, workers = types.PendingReasonNoContainerAfterStart, pendingRecordWorkers
	}
	var missing []string
	for _, instanceID := range slices.Sorted(maps.Keys(view.incarnations)) {
		if status, listed := view.containers[instanceID]; listed {
			_, startedHere := nodeAgent.crashLoopBackoffs[instanceID] // its exit belongs to the back-off (Flow 33)
			if nodeAgent.containerlessRecorded || startedHere || !isEndedContainer(status) {
				continue
			}
		}
		// Not mayHaveContainer: a listed container that has ended is recorded here too.
		if !evicted[instanceID] && !view.settledStates[instanceID] && !nodeAgent.isBeingStopped(instanceID) {
			missing = append(missing, instanceID)
		}
	}
	failed := nodeAgent.recordPendingConcurrently(ctx, missing, reason, workers)
	if !nodeAgent.containerlessRecorded { // before any start: another's init step may take minutes
		failed = nodeAgent.retryFailedRecords(ctx, failed, reason)
	}
	nodeAgent.containerlessRecorded = nodeAgent.containerlessRecorded || len(failed) == 0
}

// retryFailedRecords records the instances again every failedRecordRetryInterval, for at most
// failedRecordRetryLimit, hanging store calls included, and returns those still not recorded.
func (nodeAgent *Agent) retryFailedRecords(ctx context.Context, failed []string, reason types.PendingReason) []string {
	if len(failed) == 0 {
		return nil
	}
	retryContext, cancelRetries := context.WithTimeout(ctx, failedRecordRetryLimit)
	defer cancelRetries()
	retryTicker := time.NewTicker(failedRecordRetryInterval)
	defer retryTicker.Stop()
	for len(failed) > 0 && retryContext.Err() == nil {
		select {
		case <-retryContext.Done():
		case <-retryTicker.C:
			failed = nodeAgent.recordPendingConcurrently(retryContext, failed, reason, pendingRecordWorkers)
		}
	}
	if len(failed) > 0 && ctx.Err() == nil {
		logging.Default().Warn("instances without a container could not be recorded as pending, trying again next cycle",
			"agent", nodeAgent.nodeID, "instances", strconv.Itoa(len(failed)))
	}
	return failed
}
