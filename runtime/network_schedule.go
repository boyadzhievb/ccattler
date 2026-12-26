// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// network_schedule.go decides when a release or an address allocation is tried: pauses after failures, the time
// failing ones may take per cycle, and who comes first (M360 D11). One mechanism for both.
package runtime

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/boyadzhievb/ccattler/backoff"
	"github.com/boyadzhievb/ccattler/types"
)

// errNetworkBudgetSpent means nothing more is tried now: failing attempts have used the cycle's time.
var errNetworkBudgetSpent = errors.New("failing network releases and allocations have used the time of this cycle; tried later")

// attemptState is the history of one instance's releases, or of its allocations.
type attemptState struct {
	attempts  int       // attempts counts the failed ones; 0 is a release that only waits for the sweep.
	notBefore time.Time // notBefore is when the pause after the last failure ends.
	failedAt  time.Time // failedAt is when the last failed attempt ended.
	reason    string    // reason is why it failed.
	// unanswered is the address that did not answer when that is why an allocation failed (M367).
	unanswered string
	removal    bool // removal is set when the removal failed, not the proof: releases wait out the pause.
	askedIn    int  // askedIn is one more than the cycle it last asked for its turn in, 0 never.
	waiting    bool // waiting is set while a queued release has not had its turn.
}

// fail counts one more failure and starts the pause after it, from now.
func (state *attemptState) fail(reason string, now time.Time) {
	state.attempts++
	state.failedAt = now
	state.notBefore = now.Add(backoff.Delay(networkRetryBaseDelay, networkRetryMaxDelay, state.attempts))
	state.reason = reason
}

// comesBefore orders failed instances: fewest attempts, then longest waiting, then ID.
func (state *attemptState) comesBefore(instanceID string, other *attemptState, otherID string) bool {
	if state.attempts != other.attempts {
		return state.attempts < other.attempts
	}
	if order := state.failedAt.Compare(other.failedAt); order != 0 {
		return order < 0
	}
	return instanceID < otherID
}

// networkSchedule is the state of one agent process's attempts. Instances that have not failed always come
// first: a failed one is tried only when none of them was turned away in this or the previous cycle.
type networkSchedule struct {
	scheduleMutex sync.Mutex               // scheduleMutex guards the fields below.
	releases      map[string]*attemptState // releases are the queued and failed releases, by instance ID.
	allocations   map[string]*attemptState // allocations are the failed allocations, by instance ID.
	cycle         int                      // cycle counts the cycles.
	turnedAwayIn  int                      // turnedAwayIn is one more than the cycle an unfailed one was last refused in.
	spent         time.Duration            // spent is the time failed attempts took in this cycle.
	spentSince    time.Time                // spentSince is when the first of them ended.
}

// recent reports whether a cycle noted as one more than itself is this cycle or the previous one.
func (schedule *networkSchedule) recent(noted int) bool { return noted != 0 && noted >= schedule.cycle }

// admitRelease says why the ID is not to be released now, nil when it is: its removal's pause is not over, or
// it is not its turn, and then it is queued for the sweep.
func (schedule *networkSchedule) admitRelease(instanceID string, now time.Time, budget time.Duration) error {
	schedule.scheduleMutex.Lock()
	defer schedule.scheduleMutex.Unlock()
	if state := schedule.releases[instanceID]; state != nil && state.removal && now.Before(state.notBefore) {
		return errors.New(state.reason)
	}
	refusal := schedule.admit(instanceID, now, budget)
	if refusal != nil {
		schedule.queue(instanceID).waiting = true
	}
	return refusal
}

// admitAllocation says why the ID's address is not to be allocated now, nil when it is. Whatever holds back an
// instance whose address did not answer, that stays its reason.
func (schedule *networkSchedule) admitAllocation(instanceID string, now time.Time, budget time.Duration) error {
	schedule.scheduleMutex.Lock()
	defer schedule.scheduleMutex.Unlock()
	state := schedule.allocations[instanceID]
	var refusal error
	if state != nil && now.Before(state.notBefore) {
		refusal = errors.New(state.reason)
	} else {
		refusal = schedule.admit(instanceID, now, budget)
	}
	if refusal != nil && state != nil && state.unanswered != "" {
		return &unansweredAddressError{address: state.unanswered}
	}
	return refusal
}

// admit refuses when the cycle's time is used up, and refuses a failed instance while others are to come first.
// The caller holds the mutex.
func (schedule *networkSchedule) admit(instanceID string, now time.Time, budget time.Duration) error {
	if schedule.spent > 0 && now.Sub(schedule.spentSince) >= networkBudgetRefill {
		schedule.nextCycle() // no sweep ends a cycle in this process
	}
	failed := schedule.failedState(instanceID)
	if failed != nil {
		failed.askedIn = schedule.cycle + 1
	}
	if schedule.spent >= budget {
		if failed == nil {
			schedule.turnedAwayIn = schedule.cycle + 1
		}
		return errNetworkBudgetSpent
	}
	if failed != nil && (schedule.recent(schedule.turnedAwayIn) || schedule.anotherComesFirst(instanceID, failed, now)) {
		return fmt.Errorf("%s; it is tried again after others", failed.reason)
	}
	return nil
}

// failedState is the instance's history with the most failures, nil when it has none. The caller holds the mutex.
func (schedule *networkSchedule) failedState(instanceID string) *attemptState {
	var failed *attemptState
	for _, state := range []*attemptState{schedule.releases[instanceID], schedule.allocations[instanceID]} {
		if state != nil && state.attempts > 0 && (failed == nil || state.attempts > failed.attempts) {
			failed = state
		}
	}
	return failed
}

// rank is what orders the turns of a queued release, for the sweep's choice as for admit: the worse of its
// release and allocation history (D17). The caller holds the mutex.
func (schedule *networkSchedule) rank(instanceID string) *attemptState {
	if failed := schedule.failedState(instanceID); failed != nil {
		return failed
	}
	return schedule.releases[instanceID]
}

// anotherComesFirst reports whether a failed instance whose pause is over, and that still asks, ranks before.
// The caller holds the mutex.
func (schedule *networkSchedule) anotherComesFirst(instanceID string, own *attemptState, now time.Time) bool {
	for _, states := range []map[string]*attemptState{schedule.releases, schedule.allocations} {
		for otherID := range states {
			other := schedule.failedState(otherID)
			if otherID != instanceID && other != nil && !now.Before(other.notBefore) &&
				schedule.recent(other.askedIn) && other.comesBefore(otherID, own, instanceID) {
				return true
			}
		}
	}
	return false
}

// charge counts the time a failed attempt took against the cycle's budget.
func (schedule *networkSchedule) charge(taken time.Duration, now time.Time) {
	schedule.scheduleMutex.Lock()
	defer schedule.scheduleMutex.Unlock()
	if schedule.spent == 0 {
		schedule.spentSince = now
	}
	schedule.spent += taken
}

// endCycle gives the next cycle its whole time.
func (schedule *networkSchedule) endCycle() {
	schedule.scheduleMutex.Lock()
	defer schedule.scheduleMutex.Unlock()
	schedule.nextCycle()
}

// nextCycle starts a new cycle. The caller holds the mutex.
func (schedule *networkSchedule) nextCycle() {
	schedule.cycle++
	schedule.spent = 0
}

// queue returns the ID's release history, made if needed. The caller holds the mutex.
func (schedule *networkSchedule) queue(instanceID string) *attemptState {
	if schedule.releases == nil {
		schedule.releases = make(map[string]*attemptState)
	}
	if schedule.releases[instanceID] == nil {
		schedule.releases[instanceID] = &attemptState{}
	}
	return schedule.releases[instanceID]
}

// queueRelease queues the ID for the sweep.
func (schedule *networkSchedule) queueRelease(instanceID string) {
	schedule.scheduleMutex.Lock()
	defer schedule.scheduleMutex.Unlock()
	schedule.queue(instanceID)
}

// forgetRelease drops the ID's release history: released, or nothing to release.
func (schedule *networkSchedule) forgetRelease(instanceID string) {
	schedule.scheduleMutex.Lock()
	defer schedule.scheduleMutex.Unlock()
	delete(schedule.releases, instanceID)
}

// noteFailedRelease counts a failed release. The other kind of failure starts its own pauses.
func (schedule *networkSchedule) noteFailedRelease(instanceID string, reason string, removal bool, now time.Time) {
	schedule.scheduleMutex.Lock()
	defer schedule.scheduleMutex.Unlock()
	state := schedule.queue(instanceID)
	if removal != state.removal {
		state.removal, state.attempts = removal, 0
	}
	state.waiting = false
	state.fail(reason, now)
}

// noteAllocation forgets the ID's history after a success, and counts a failure after a wait.
func (schedule *networkSchedule) noteAllocation(instanceID string, allocationError error, now time.Time) {
	schedule.scheduleMutex.Lock()
	defer schedule.scheduleMutex.Unlock()
	if allocationError == nil {
		delete(schedule.allocations, instanceID)
		return
	}
	if schedule.allocations == nil {
		schedule.allocations = make(map[string]*attemptState)
	}
	if schedule.allocations[instanceID] == nil {
		schedule.allocations[instanceID] = &attemptState{}
	}
	state := schedule.allocations[instanceID]
	state.fail(allocationError.Error(), now)
	var startError *StartError
	state.unanswered = ""
	if errors.As(allocationError, &startError) {
		state.unanswered = startError.UnansweredAddress
	}
}

// forgetFinished drops the allocation histories of instances that will not run here again.
func (schedule *networkSchedule) forgetFinished(ctx context.Context, judge InstanceJudge) {
	schedule.scheduleMutex.Lock()
	allocating := slices.Sorted(maps.Keys(schedule.allocations))
	schedule.scheduleMutex.Unlock()
	judging, cancel := context.WithTimeout(ctx, networkSweepCycleBudget)
	defer cancel()
	for _, instanceID := range allocating {
		if judgeWithin(judging, judge, instanceID).Verdict == InstanceFinished {
			schedule.scheduleMutex.Lock()
			delete(schedule.allocations, instanceID)
			schedule.scheduleMutex.Unlock()
		}
	}
}

// due returns the releases to run now: at most the limit, in the order of their turns. All of them wait until
// theirs has come.
func (schedule *networkSchedule) due(now time.Time) []string {
	schedule.scheduleMutex.Lock()
	defer schedule.scheduleMutex.Unlock()
	var due []string
	for instanceID, state := range schedule.releases {
		if !now.Before(state.notBefore) {
			due = append(due, instanceID)
			state.waiting = true
		}
	}
	slices.SortFunc(due, func(left, right string) int {
		if schedule.rank(left).comesBefore(left, schedule.rank(right), right) {
			return -1
		}
		return 1 // no two entries share an ID
	})
	return due[:min(len(due), networkSweepReleaseLimit)]
}

// waitingReleases returns the IDs whose queued release has not had its turn and never failed, sorted.
func (schedule *networkSchedule) waitingReleases() []string {
	schedule.scheduleMutex.Lock()
	defer schedule.scheduleMutex.Unlock()
	var waiting []string
	for _, instanceID := range slices.Sorted(maps.Keys(schedule.releases)) {
		if state := schedule.releases[instanceID]; state.waiting && state.attempts == 0 {
			waiting = append(waiting, instanceID)
		}
	}
	return waiting
}

// failedReleases describes the releases that failed, by ID.
func (schedule *networkSchedule) failedReleases() []types.NetworkLeftover {
	schedule.scheduleMutex.Lock()
	defer schedule.scheduleMutex.Unlock()
	var failed []types.NetworkLeftover
	for _, instanceID := range slices.Sorted(maps.Keys(schedule.releases)) {
		if state := schedule.releases[instanceID]; state.attempts > 0 {
			failed = append(failed, types.NetworkLeftover{Name: instanceID, Reason: state.reason})
		}
	}
	return failed
}
