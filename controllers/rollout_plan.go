// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/boyadzhievb/ccattler/types"
)

// rolloutReasonMaxLength caps rollout/reason and rollout/rollback_reason so a
// long status reason never makes a large fact (M241 D7).
const rolloutReasonMaxLength = 300

// rolloutStatusReasonRetrySeparator separates an exit from the agent's back-off
// note in a status reason ("exited with code 1; restarting in 40s").
const rolloutStatusReasonRetrySeparator = "; "

// rolloutHealthyAtTimeFormat is how the waiting reason shows when a running
// instance becomes healthy; a time, unlike a countdown, never goes stale
// between passes (testbed 4.1 finding c).
const rolloutHealthyAtTimeFormat = "15:04:05 UTC"

// rolloutCreatedAtClockSkewAllowance is how much earlier than rollout/started_at
// an instance's created-at may be and still count as the rollout's own: the
// agent stamps created-at, the controller started_at (D13).
const rolloutCreatedAtClockSkewAllowance = 30 * time.Second

// rolloutHealthRule decides when a running instance counts as healthy for a
// rollout: it has run for min_healthy_time since its last start, and its
// readiness probe passes when the service has one (M241 D10).
type rolloutHealthRule struct {
	minHealthyTime   time.Duration // minHealthyTime is update { min_healthy_time }, rolloutDefaultMinHealthyTime when unset.
	requireReadiness bool          // requireReadiness is true when the service declares a readiness probe.
	now              time.Time     // now is the controller clock of the pass.
}

// evaluate returns whether the instance is healthy and, for a running instance
// that is not yet, what it waits for: its start on the recorded image, the time
// it becomes healthy or its readiness. An instance without started_at counts at
// once (agents before D10) once it was started on its recorded image (2e.1).
func (healthRule rolloutHealthRule) evaluate(instanceInfo rolloutInstanceInfo) (bool, string) {
	if instanceInfo.state != types.InstanceRunning {
		return false, ""
	}
	if !instanceInfo.isStartedOnRecordedImage() {
		// A recreated ID whose old container still runs: the agent has not
		// started this incarnation yet, whatever its state says (testbed T1).
		return false, fmt.Sprintf("still runs %q, not yet started on %s", instanceInfo.observedImage, instanceInfo.recordedImage)
	}
	if !instanceInfo.startedAt.IsZero() {
		if healthyAt := instanceInfo.startedAt.Add(healthRule.minHealthyTime); healthyAt.After(healthRule.now) {
			return false, "until " + healthyAt.UTC().Format(rolloutHealthyAtTimeFormat)
		}
	}
	if healthRule.requireReadiness && instanceInfo.readiness != string(types.ReadinessProbeReady) {
		readinessState := instanceInfo.readiness
		if readinessState == "" {
			readinessState = string(types.ReadinessProbeUnknown)
		}
		return false, "readiness " + readinessState
	}
	return true, ""
}

// rolloutClassification is one service's instances split by image (D3, D4, D11).
type rolloutClassification struct {
	oldInstances     []rolloutInstanceInfo // oldInstances run another image than the desired one, sorted by ID.
	newInstances     []rolloutInstanceInfo // newInstances run (or will run) the desired image, sorted by ID.
	healthyNewCount  int                   // healthyNewCount counts new instances that are healthy (D10).
	healthyOldCount  int                   // healthyOldCount counts old instances that are running (D11).
	failureCount     int                   // failureCount is restarts plus failed new instances of this rollout (D3, D13).
	failingInstances []rolloutInstanceInfo // failingInstances are the new instances that add to failureCount.
	notHealthyIDs    []string              // notHealthyIDs lists the active instances of any image that are not healthy.
}

// classifyRolloutInstances splits the active instances (sorted by ID) into old
// and new image, marks each healthy or not (D10), counts healthy instances of
// both images (D11) and the failures of new instances created since
// failuresSince (zero: all, D13). An instance without an image yet is new.
func classifyRolloutInstances(instances []rolloutInstanceInfo, desiredImage string, healthRule rolloutHealthRule, failuresSince time.Time) rolloutClassification {
	var classification rolloutClassification
	for _, instanceInfo := range instances {
		if instanceInfo.state == types.InstanceStopped {
			continue
		}
		instanceInfo.healthy, instanceInfo.healthWait = healthRule.evaluate(instanceInfo)
		if instanceInfo.image != "" && instanceInfo.image != desiredImage {
			// An old instance is healthy while it runs: it already ran its window (D11).
			instanceInfo.healthy = instanceInfo.state == types.InstanceRunning
			if instanceInfo.healthy {
				classification.healthyOldCount++
			} else {
				classification.notHealthyIDs = append(classification.notHealthyIDs, instanceInfo.id)
			}
			classification.oldInstances = append(classification.oldInstances, instanceInfo)
			continue
		}
		classification.newInstances = append(classification.newInstances, instanceInfo)
		if instanceInfo.healthy {
			classification.healthyNewCount++
		} else {
			classification.notHealthyIDs = append(classification.notHealthyIDs, instanceInfo.id)
		}
		if instanceInfo.nodeFailure || !isCreatedSince(instanceInfo, failuresSince) || !instanceInfo.isStartedOnRecordedImage() ||
			instanceInfo.failureWeight() == 0 {
			continue
		}
		classification.failureCount += instanceInfo.failureWeight()
		classification.failingInstances = append(classification.failingInstances, instanceInfo)
	}
	return classification
}

// isStartedOnRecordedImage reports whether the agent last started the instance
// on its recorded image (no recorded image: an older server, always true).
// Until then its state, restarts and exits are its previous image's: it is
// neither healthy nor failing on the recorded image (M241 2e.1, 2f.2).
func (instanceInfo rolloutInstanceInfo) isStartedOnRecordedImage() bool {
	return instanceInfo.recordedImage == "" || instanceInfo.observedImage == instanceInfo.recordedImage
}

// isCreatedSince reports whether the instance belongs to the rollout that
// started at failuresSince: created then or later (within the clock skew
// allowance), or without a known start or creation time (D13).
func isCreatedSince(instanceInfo rolloutInstanceInfo, failuresSince time.Time) bool {
	if failuresSince.IsZero() || instanceInfo.createdAt.IsZero() {
		return true
	}
	return !instanceInfo.createdAt.Before(failuresSince.Add(-rolloutCreatedAtClockSkewAllowance))
}

// isFinished reports whether the rollout reached its image: no old instance is
// left, every new instance is healthy (D10), and at least expectedCount are, so
// a replacement that is not created, started or settled yet keeps it going.
func (classification rolloutClassification) isFinished(expectedCount int) bool {
	if len(classification.oldInstances) > 0 || classification.healthyNewCount < expectedCount {
		return false
	}
	return classification.healthyNewCount == len(classification.newInstances)
}

// countHealthyOldOnImage counts healthy old instances on the given image, the
// healthy instances of the target a rollback goes back to.
func (classification rolloutClassification) countHealthyOldOnImage(image string) int {
	var healthyCount int
	for _, instanceInfo := range classification.oldInstances {
		if instanceInfo.image == image && instanceInfo.healthy {
			healthyCount++
		}
	}
	return healthyCount
}

// isUnavailableForRollout reports whether an instance of any image is down for
// a reason of its own: failed, crash-looping, failing to pull, or on a lost
// node (D4). Pending, pulling, starting and waiting instances are not.
func isUnavailableForRollout(instanceInfo rolloutInstanceInfo) bool {
	if instanceInfo.nodeFailure {
		return true
	}
	switch instanceInfo.state {
	case types.InstanceFailed, types.InstanceCrashLoopBackoff, types.InstanceImagePullBackoff:
		return true
	default:
		return false
	}
}

// rolloutStopPlan is the outcome of one pass's stop decision.
type rolloutStopPlan struct {
	stoppedIDs       []string // stoppedIDs are the old instances to stop, unhealthy first, each group in ID order.
	budgetUsedUp     bool     // budgetUsedUp is true when healthy old instances wait only for max_unavailable.
	maxUnavailable   int      // maxUnavailable is the effective budget of the pass.
	unavailableCount int      // unavailableCount is expected minus healthy instances of any image (D11).
	expectedCount    int      // expectedCount is the instance count the budget is measured against.
}

// planOldInstanceStops stops every unavailable old instance without budget,
// except those on a lost node (the failure controller's, B2; stopped ones
// are not old instances any more), then healthy old instances while expected − healthy stays within
// max_unavailable (D11), only while a new instance is healthy or none exists.
func planOldInstanceStops(classification rolloutClassification, maxUnavailable int, expectedCount int) rolloutStopPlan {
	if expectedCount <= 0 {
		expectedCount = len(classification.oldInstances) + len(classification.newInstances)
	}
	plan := rolloutStopPlan{maxUnavailable: maxUnavailable, expectedCount: expectedCount,
		unavailableCount: expectedCount - classification.healthyNewCount - classification.healthyOldCount}
	var healthyOldIDs []string
	for _, instanceInfo := range classification.oldInstances {
		switch {
		case instanceInfo.nodeFailure:
			continue
		case isUnavailableForRollout(instanceInfo):
			plan.stoppedIDs = append(plan.stoppedIDs, instanceInfo.id)
		default:
			healthyOldIDs = append(healthyOldIDs, instanceInfo.id)
		}
	}
	replacementsPending := len(classification.newInstances) > 0 || len(plan.stoppedIDs) > 0
	if classification.healthyNewCount == 0 && replacementsPending {
		return plan
	}
	stopBudget := maxUnavailable - plan.unavailableCount
	if stopBudget <= 0 && len(healthyOldIDs) > 0 {
		plan.budgetUsedUp = true
		return plan
	}
	plan.stoppedIDs = append(plan.stoppedIDs, healthyOldIDs[:min(max(stopBudget, 0), len(healthyOldIDs))]...)
	return plan
}

// buildRolloutReason returns what the rollout waits for, the first match of:
// paused; a rollback whose image also fails; the lowest-ID new instance not
// healthy yet (its state, status or scheduler reason, or what a running one
// still waits for, D10); max_unavailable used up (D11; at 0 by configuration
// it waits for an extra instance, D14).
// Otherwise it says how many old instances are left to replace (D7).
func buildRolloutReason(serviceInput rolloutServiceInput, classification rolloutClassification, stopPlan rolloutStopPlan, currentState types.RolloutState) string {
	if serviceInput.paused {
		return fmt.Sprintf("paused with %d old-image instances left", len(classification.oldInstances))
	}
	if currentState != types.RolloutRolling && classification.failureCount > 0 {
		return fmt.Sprintf("rolling back, but the previous image also fails: %d failures on %s",
			classification.failureCount, serviceInput.desiredImage)
	}
	for _, instanceInfo := range classification.newInstances {
		if instanceInfo.healthy || instanceInfo.nodeFailure {
			continue
		}
		if instanceInfo.state == types.InstanceRunning {
			return fmt.Sprintf("waiting for %s to stay healthy (%s)", instanceInfo.id, instanceInfo.healthWait)
		}
		return "waiting for " + describeWaitingInstance(instanceInfo, serviceInput.unplacedInstances[instanceInfo.id])
	}
	if stopPlan.budgetUsedUp && stopPlan.maxUnavailable == 0 && serviceInput.exclusiveVolume != "" {
		return fmt.Sprintf("exclusive volume %s cannot be replaced without an interruption: max_unavailable is 0", serviceInput.exclusiveVolume)
	}
	if stopPlan.budgetUsedUp && len(classification.newInstances) == 0 {
		return fmt.Sprintf("waiting for the first new-image instance (max_unavailable %d, max_extra %d)",
			stopPlan.maxUnavailable, serviceInput.maxExtra)
	}
	if stopPlan.budgetUsedUp && stopPlan.maxUnavailable == 0 {
		return "max_unavailable 0: waiting for an extra instance to become healthy"
	}
	if stopPlan.budgetUsedUp {
		return fmt.Sprintf("max_unavailable %d used up: %d of %d expected instances not healthy (%s)", stopPlan.maxUnavailable,
			stopPlan.unavailableCount, stopPlan.expectedCount, strings.Join(classification.notHealthyIDs, ", "))
	}
	return fmt.Sprintf("replacing %d old-image instances", len(classification.oldInstances))
}

// describeWaitingInstance names a new instance that is not running: the
// scheduler's unplaced reason and requirements when it cannot be placed,
// otherwise its state and status reason.
func describeWaitingInstance(instanceInfo rolloutInstanceInfo, unplaced *unplacedDemandEntry) string {
	if unplaced != nil && unplaced.reason != "" {
		description := fmt.Sprintf("%s unplaced: %s", instanceInfo.id, unplaced.reason)
		if unplaced.requirements.CPU > 0 || unplaced.requirements.Memory > 0 {
			description += fmt.Sprintf(" (cpu %dm, memory %dMi)", unplaced.requirements.CPU, unplaced.requirements.Memory)
		}
		return description
	}
	description := fmt.Sprintf("%s %s", instanceInfo.id, instanceInfo.state)
	if instanceInfo.statusReason != "" {
		description += ": " + instanceInfo.statusReason
	}
	return description
}

// describeWorstFailingInstance returns how the failing instance with the most
// restarts (lowest ID on a tie; a failed one counts one more) last exited, for
// the rollback reason: its last_exit, kept across restarts (testbed 4.1 a),
// else its status reason without the back-off note, else its exit reason.
func describeWorstFailingInstance(failingInstances []rolloutInstanceInfo) string {
	if len(failingInstances) == 0 {
		return "no exit reason recorded"
	}
	sortedInstances := slices.Clone(failingInstances)
	sort.SliceStable(sortedInstances, func(leftIndex, rightIndex int) bool {
		return sortedInstances[leftIndex].failureWeight() > sortedInstances[rightIndex].failureWeight()
	})
	worstInstance := sortedInstances[0]
	if worstInstance.lastExit != "" {
		return worstInstance.lastExit
	}
	exitReason, _, _ := strings.Cut(worstInstance.statusReason, rolloutStatusReasonRetrySeparator)
	if exitReason == "" || worstInstance.state == types.InstanceRunning {
		exitReason = worstInstance.exitReason
	}
	if exitReason == "" {
		exitReason = string(worstInstance.state)
	}
	return exitReason
}

// failureWeight is how much an instance adds to the failure count: its
// restarts, plus one when it is failed.
func (instanceInfo rolloutInstanceInfo) failureWeight() int {
	if instanceInfo.state == types.InstanceFailed {
		return instanceInfo.restarts + 1
	}
	return instanceInfo.restarts
}

// mostCommonImage returns the image most old instances run, the previous image
// of a new rollout; a tie goes to the image that sorts first (D5).
func mostCommonImage(oldInstances []rolloutInstanceInfo) string {
	instanceCountByImage := make(map[string]int)
	for _, instanceInfo := range oldInstances {
		instanceCountByImage[instanceInfo.image]++
	}
	var commonestImage string
	for _, image := range sortedMapKeys(instanceCountByImage) {
		if instanceCountByImage[image] > instanceCountByImage[commonestImage] {
			commonestImage = image
		}
	}
	return commonestImage
}

// truncateRolloutReason cuts a reason to rolloutReasonMaxLength bytes on a
// character boundary, marking the cut with "...".
func truncateRolloutReason(reason string) string {
	if len(reason) <= rolloutReasonMaxLength {
		return reason
	}
	const truncationMarker = "..."
	cutIndex := rolloutReasonMaxLength - len(truncationMarker)
	for cutIndex > 0 && !utf8.RuneStart(reason[cutIndex]) {
		cutIndex--
	}
	return reason[:cutIndex] + truncationMarker
}
