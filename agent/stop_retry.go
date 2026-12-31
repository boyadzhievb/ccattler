// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// stop_retry.go remembers the stops that are not confirmed (M358): their retries are spaced, so that one stuck
// container does not hold up the node's loop in every cycle, and the waiting replacement is told why.
package agent

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/boyadzhievb/ccattler/backoff"
	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/types"
)

const (
	// failedStopBaseDelay is the wait before the second attempt of a stop that was not confirmed.
	failedStopBaseDelay = 5 * time.Second

	// failedStopMaximumDelay is the longest wait between two attempts.
	failedStopMaximumDelay = 30 * time.Second
)

// failedStop is one container whose removal was asked for and is not confirmed. An agent restart forgets it,
// so the grace period is given again.
type failedStop struct {
	attempts   int       // attempts counts the unconfirmed stops.
	retryAfter time.Time // retryAfter is when the next attempt may run.
	failure    error     // failure is the last attempt's error.
	// killDeadline is when the grace period of the first attempt that reached the container ends; zero until one did.
	killDeadline time.Time
}

// failedStop returns the instance's record, a new one when there is none.
func (nodeAgent *Agent) failedStop(instanceID string) *failedStop {
	failed := nodeAgent.failedStops[instanceID]
	if failed == nil {
		failed = &failedStop{}
		nodeAgent.failedStops[instanceID] = failed
	}
	return failed
}

// noteStopOutcome remembers an unconfirmed stop, or forgets the instance once it is confirmed gone.
func (nodeAgent *Agent) noteStopOutcome(instanceID string, stopError error) {
	if stopError == nil {
		delete(nodeAgent.failedStops, instanceID)
		return
	}
	failed := nodeAgent.failedStop(instanceID)
	failed.attempts++
	delay := backoff.Delay(nodeAgent.stopRetryBaseDelay, failedStopMaximumDelay, failed.attempts)
	failed.retryAfter = time.Now().Add(delay)
	failed.failure = stopError
	logging.Default().Warn("stop not confirmed, the container counts as running",
		"agent", nodeAgent.nodeID, "instance", instanceID, "attempt", strconv.Itoa(failed.attempts),
		"next_attempt_in", delay.String(), "error", stopError.Error())
}

// deferredStopError returns the last failure while the instance's next stop attempt is not due yet, else nil.
func (nodeAgent *Agent) deferredStopError(instanceID string) error {
	failed := nodeAgent.failedStops[instanceID]
	if failed == nil || !time.Now().Before(failed.retryAfter) {
		return nil
	}
	return failed.failure
}

// forgetUnlistedStops drops the failures of containers the runtime no longer lists, except of one whose stop
// is beside the loop and not taken up yet (M381).
func (nodeAgent *Agent) forgetUnlistedStops(listed []runtime.Status) {
	maps.DeleteFunc(nodeAgent.failedStops, func(instanceID string, _ *failedStop) bool {
		return !nodeAgent.isBeingStopped(instanceID) &&
			!slices.ContainsFunc(listed, func(status runtime.Status) bool { return status.ID == instanceID })
	})
}

// unconfirmedStopReason says that the volume waits for a previous container that is being stopped or whose
// stop is not confirmed: one that mounts its directory or that its record names. Empty when there is none.
func (nodeAgent *Agent) unconfirmedStopReason(ctx context.Context, instanceID string, record *types.ExclusiveVolumeRecord) string {
	if len(nodeAgent.failedStops) == 0 && len(nodeAgent.runningStops) == 0 {
		return ""
	}
	holders := []string{record.Instance()}
	if reports, readError := nodeAgent.readVolumeMounts(ctx, record.MountPath()); readError == nil {
		holders = append(containersUsing(reports, record.MountPath()), holders...)
	}
	for _, holder := range holders {
		if holder == instanceID {
			continue
		}
		if stop := nodeAgent.runningStops[holder]; stop != nil {
			return fmt.Sprintf("volume %s is still used by %s, which is being stopped, %s",
				record.VolumeName, holder, types.KillDeadlinePhrase(stop.deadline))
		}
		if nodeAgent.failedStops[holder] != nil {
			return fmt.Sprintf("volume %s is still used by %s: its stop is not confirmed", record.VolumeName, holder)
		}
	}
	return ""
}
