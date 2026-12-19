// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package scheduler

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// graceTestPeriod is the grace period the unit tests of the hold use.
const graceTestPeriod = 10 * time.Second

// graceTestStart is the fixed time T the hold tests start from.
var graceTestStart = time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

// newGraceTestScheduler returns a scheduler with a 10 s grace period whose
// clock reads *now, so a test steps time without sleeping.
func newGraceTestScheduler(now *time.Time) *Scheduler {
	return &Scheduler{
		placementGracePeriod: graceTestPeriod,
		currentTime:          func() time.Time { return *now },
	}
}

// graceStartFact returns the stored grace start fact for the time, in Unix
// milliseconds.
func graceStartFact(startedAt time.Time) struct{ k, v string } {
	return kv(types.KeyDerivedSchedulerInitialPlacementGraceStartedAt(), strconv.FormatInt(startedAt.UnixMilli(), 10))
}

// pendingWebInstanceFacts returns the facts of a pending instance of the
// service web.
func pendingWebInstanceFacts(instanceID string) []struct{ k, v string } {
	return []struct{ k, v string }{
		kv(types.KeyObservedInstanceService(instanceID), "web"),
		kv(types.KeyObservedInstanceState(instanceID), "pending"),
	}
}

// aliveNodeFacts returns the facts of count alive nodes node-1 to node-N.
func aliveNodeFacts(count int) []struct{ k, v string } {
	var entries []struct{ k, v string }
	for index := 1; index <= count; index++ {
		entries = append(entries, kv(types.KeyObservedNodeState("node-"+strconv.Itoa(index)), "alive"))
	}
	return entries
}

// combineEntries joins fact entry lists into one buildFacts input.
func combineEntries(entryLists ...[]struct{ k, v string }) []store.Fact {
	var combined []struct{ k, v string }
	for _, entries := range entryLists {
		combined = append(combined, entries...)
	}
	return buildFacts(combined...)
}

// reconcileAt runs one scheduler cycle at the given time.
func reconcileAt(t *testing.T, placementScheduler *Scheduler, now *time.Time, at time.Time, facts []store.Fact) []controllers.Change {
	t.Helper()
	*now = at
	changes, reconcileError := placementScheduler.Reconcile(context.Background(), facts)
	if reconcileError != nil {
		t.Fatal(reconcileError)
	}
	return changes
}

// hasDeleteOf reports whether the changes delete the key.
func hasDeleteOf(changes []controllers.Change, key string) bool {
	for _, change := range changes {
		if change.Key == key && change.Type == store.OpDelete {
			return true
		}
	}
	return false
}

// assertGraceStartWritten fails unless the changes put the grace start as the time.
func assertGraceStartWritten(t *testing.T, changes []controllers.Change, want time.Time) {
	t.Helper()
	got, written := putValueOf(changes, types.KeyDerivedSchedulerInitialPlacementGraceStartedAt())
	if !written || got != strconv.FormatInt(want.UnixMilli(), 10) {
		t.Errorf("grace start = %q (written %v), want %d", got, written, want.UnixMilli())
	}
}

// assertGraceStartNotWritten fails if the changes put or delete the grace start.
func assertGraceStartNotWritten(t *testing.T, changes []controllers.Change) {
	t.Helper()
	for _, change := range changes {
		if change.Key == types.KeyDerivedSchedulerInitialPlacementGraceStartedAt() {
			t.Errorf("unexpected %v of the grace start: %q", change.Type, change.Value)
		}
	}
}

// assertNotPlaced fails if the changes place anything.
func assertNotPlaced(t *testing.T, changes []controllers.Change) {
	t.Helper()
	if placements := filterPlacementChanges(changes); len(placements) != 0 {
		t.Errorf("placed during the hold: %v", placements)
	}
}

// assertUnplacedReason fails unless the changes put the reason for the instance.
func assertUnplacedReason(t *testing.T, changes []controllers.Change, instanceID string, want types.UnplacedReason) {
	t.Helper()
	if got, _ := putValueOf(changes, types.KeyDerivedSchedulerUnplacedReason(instanceID)); got != string(want) {
		t.Errorf("unplaced reason of %s = %q, want %s", instanceID, got, want)
	}
}

// TestSchedulerHoldsFirstPlacementAndRecordsGraceStart: spec initial-placement,
// "Hold on a fresh cluster".
func TestSchedulerHoldsFirstPlacementAndRecordsGraceStart(t *testing.T) {
	var now time.Time
	placementScheduler := newGraceTestScheduler(&now)
	facts := combineEntries(aliveNodeFacts(3), pendingWebInstanceFacts("web-1"))

	changes := reconcileAt(t, placementScheduler, &now, graceTestStart, facts)
	assertNotPlaced(t, changes)
	assertGraceStartWritten(t, changes, graceTestStart)
}

// TestSchedulerPlacesOnceGracePeriodHasPassed: spec initial-placement,
// "Placement after the grace period".
func TestSchedulerPlacesOnceGracePeriodHasPassed(t *testing.T) {
	var now time.Time
	placementScheduler := newGraceTestScheduler(&now)
	facts := combineEntries(aliveNodeFacts(3), pendingWebInstanceFacts("web-1"),
		[]struct{ k, v string }{graceStartFact(graceTestStart)})

	changes := reconcileAt(t, placementScheduler, &now, graceTestStart.Add(graceTestPeriod), facts)
	if _, placed := putValueOf(changes, types.KeyPlacementInstance("web-1")); !placed {
		t.Error("web-1 was not placed once the grace period had passed")
	}
}

// TestRestartedSchedulerContinuesStoredGracePeriod: spec initial-placement, "A
// restarted scheduler continues the hold".
func TestRestartedSchedulerContinuesStoredGracePeriod(t *testing.T) {
	var now time.Time
	restartedScheduler := newGraceTestScheduler(&now)
	facts := combineEntries(aliveNodeFacts(2), pendingWebInstanceFacts("web-1"),
		[]struct{ k, v string }{graceStartFact(graceTestStart)})

	heldChanges := reconcileAt(t, restartedScheduler, &now, graceTestStart.Add(8*time.Second), facts)
	assertNotPlaced(t, heldChanges)
	assertGraceStartNotWritten(t, heldChanges)

	placedChanges := reconcileAt(t, restartedScheduler, &now, graceTestStart.Add(graceTestPeriod), facts)
	if _, placed := putValueOf(placedChanges, types.KeyPlacementInstance("web-1")); !placed {
		t.Error("web-1 was not placed at T + 10 s")
	}
}

// TestSchedulerBoundsFutureOrUnreadableGraceStart: spec initial-placement, "A
// start in the future or unreadable".
func TestSchedulerBoundsFutureOrUnreadableGraceStart(t *testing.T) {
	testCases := []struct {
		name        string // name describes the stored value.
		storedStart string // storedStart is the stored started_at value.
	}{
		{name: "one hour in the future", storedStart: strconv.FormatInt(graceTestStart.Add(time.Hour).UnixMilli(), 10)},
		{name: "not a number", storedStart: "yesterday"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			var now time.Time
			placementScheduler := newGraceTestScheduler(&now)
			facts := combineEntries(aliveNodeFacts(2), pendingWebInstanceFacts("web-1"),
				[]struct{ k, v string }{kv(types.KeyDerivedSchedulerInitialPlacementGraceStartedAt(), testCase.storedStart)})

			changes := reconcileAt(t, placementScheduler, &now, graceTestStart, facts)
			assertNotPlaced(t, changes)
			assertGraceStartWritten(t, changes, graceTestStart)

			rewrittenFacts := combineEntries(aliveNodeFacts(2), pendingWebInstanceFacts("web-1"),
				[]struct{ k, v string }{graceStartFact(graceTestStart)})
			laterChanges := reconcileAt(t, placementScheduler, &now, graceTestStart.Add(graceTestPeriod), rewrittenFacts)
			if _, placed := putValueOf(laterChanges, types.KeyPlacementInstance("web-1")); !placed {
				t.Error("web-1 was not placed at T + 10 s after the start was rewritten")
			}
		})
	}
}

// TestSchedulerStartsNoHoldForInvalidRequestsOnly: spec initial-placement,
// "Invalid requests alone start no hold".
func TestSchedulerStartsNoHoldForInvalidRequestsOnly(t *testing.T) {
	var now time.Time
	placementScheduler := newGraceTestScheduler(&now)
	facts := combineEntries(aliveNodeFacts(3),
		[]struct{ k, v string }{
			kv(types.KeyObservedInstanceService("bad-1"), "bad"),
			kv(types.KeyObservedInstanceState("bad-1"), "pending"),
			kv(types.KeyDesiredServiceResourcesCPU("bad"), "not-a-quantity"),
		})

	changes := reconcileAt(t, placementScheduler, &now, graceTestStart, facts)
	assertGraceStartNotWritten(t, changes)
	assertUnplacedReason(t, changes, "bad-1", types.UnplacedInvalidResourceRequest)
}

// TestSchedulerDoesNotHoldWithExistingPlacementsAndDeletesGraceStart: spec
// initial-placement, "Existing placements mean no hold".
func TestSchedulerDoesNotHoldWithExistingPlacementsAndDeletesGraceStart(t *testing.T) {
	var now time.Time
	placementScheduler := newGraceTestScheduler(&now)
	facts := combineEntries(aliveNodeFacts(2), pendingWebInstanceFacts("web-2"),
		[]struct{ k, v string }{
			kv(types.KeyObservedInstanceService("web-1"), "web"),
			kv(types.KeyObservedInstanceState("web-1"), "running"),
			kv(types.KeyPlacementInstance("web-1"), "node-1"),
			graceStartFact(graceTestStart),
		})

	changes := reconcileAt(t, placementScheduler, &now, graceTestStart.Add(time.Second), facts)
	if _, placed := putValueOf(changes, types.KeyPlacementInstance("web-2")); !placed {
		t.Error("web-2 was not placed in the same cycle")
	}
	if !hasDeleteOf(changes, types.KeyDerivedSchedulerInitialPlacementGraceStartedAt()) {
		t.Error("the leftover grace start was not deleted")
	}
}

// TestSchedulerDoesNotRestartGracePeriodAfterItEnded: spec initial-placement,
// "No hold starts again after it ended with no node" and "The real reason after
// the hold".
func TestSchedulerDoesNotRestartGracePeriodAfterItEnded(t *testing.T) {
	var now time.Time
	placementScheduler := newGraceTestScheduler(&now)
	facts := combineEntries(pendingWebInstanceFacts("web-1"),
		[]struct{ k, v string }{graceStartFact(graceTestStart)})

	for _, cycleTime := range []time.Time{graceTestStart.Add(11 * time.Second), graceTestStart.Add(26 * time.Second)} {
		changes := reconcileAt(t, placementScheduler, &now, cycleTime, facts)
		assertUnplacedReason(t, changes, "web-1", types.UnplacedNoNodes)
		assertGraceStartNotWritten(t, changes)
	}

	// The same expired start with a node alive places at once: no new hold.
	withNodeFacts := combineEntries(aliveNodeFacts(1), pendingWebInstanceFacts("web-1"),
		[]struct{ k, v string }{graceStartFact(graceTestStart)})
	placedChanges := reconcileAt(t, placementScheduler, &now, graceTestStart.Add(27*time.Second), withNodeFacts)
	if _, placed := putValueOf(placedChanges, types.KeyPlacementInstance("web-1")); !placed {
		t.Error("web-1 was not placed on the new node after the hold had ended")
	}
}

// TestSchedulerStartsNewGracePeriodAfterWaitingInstancesWereGone: spec
// initial-placement, "A new hold after the waiting instances are gone".
func TestSchedulerStartsNewGracePeriodAfterWaitingInstancesWereGone(t *testing.T) {
	var now time.Time
	placementScheduler := newGraceTestScheduler(&now)

	goneFacts := combineEntries(aliveNodeFacts(2), []struct{ k, v string }{graceStartFact(graceTestStart)})
	goneChanges := reconcileAt(t, placementScheduler, &now, graceTestStart.Add(time.Minute), goneFacts)
	if !hasDeleteOf(goneChanges, types.KeyDerivedSchedulerInitialPlacementGraceStartedAt()) {
		t.Error("the grace start was not deleted after the waiting instances were gone")
	}

	newInstanceTime := graceTestStart.Add(2 * time.Minute)
	newFacts := combineEntries(aliveNodeFacts(2), pendingWebInstanceFacts("web-2"))
	newChanges := reconcileAt(t, placementScheduler, &now, newInstanceTime, newFacts)
	assertGraceStartWritten(t, newChanges, newInstanceTime)
	assertNotPlaced(t, newChanges)
}

// TestHeldInstanceReportsGracePeriodReason: spec initial-placement, "Reason
// while held, with alive nodes".
func TestHeldInstanceReportsGracePeriodReason(t *testing.T) {
	var now time.Time
	placementScheduler := newGraceTestScheduler(&now)
	facts := combineEntries(aliveNodeFacts(3), pendingWebInstanceFacts("web-1"),
		[]struct{ k, v string }{graceStartFact(graceTestStart)})

	changes := reconcileAt(t, placementScheduler, &now, graceTestStart.Add(time.Second), facts)
	assertUnplacedReason(t, changes, "web-1", types.UnplacedInitialPlacementGracePeriod)
}

// TestHeldInstanceReportsGracePeriodReasonWithoutNodes: spec initial-placement,
// "Reason while held, with no alive node".
func TestHeldInstanceReportsGracePeriodReasonWithoutNodes(t *testing.T) {
	var now time.Time
	placementScheduler := newGraceTestScheduler(&now)
	facts := combineEntries(pendingWebInstanceFacts("web-1"),
		[]struct{ k, v string }{graceStartFact(graceTestStart)})

	changes := reconcileAt(t, placementScheduler, &now, graceTestStart.Add(time.Second), facts)
	assertUnplacedReason(t, changes, "web-1", types.UnplacedInitialPlacementGracePeriod)
}

// TestHeldInstanceWithUnreadableRequestKeepsInvalidReason: spec
// initial-placement, "An unreadable request keeps its own reason". web-1 keeps
// the hold active, so api-1's own reason is what the test isolates.
func TestHeldInstanceWithUnreadableRequestKeepsInvalidReason(t *testing.T) {
	var now time.Time
	placementScheduler := newGraceTestScheduler(&now)
	facts := combineEntries(aliveNodeFacts(2), pendingWebInstanceFacts("web-1"),
		[]struct{ k, v string }{
			kv(types.KeyObservedInstanceService("api-1"), "api"),
			kv(types.KeyObservedInstanceState("api-1"), "pending"),
			kv(types.KeyDesiredServiceResourcesCPU("api"), "not-a-quantity"),
			graceStartFact(graceTestStart),
		})

	changes := reconcileAt(t, placementScheduler, &now, graceTestStart.Add(time.Second), facts)
	assertUnplacedReason(t, changes, "api-1", types.UnplacedInvalidResourceRequest)
	assertUnplacedReason(t, changes, "web-1", types.UnplacedInitialPlacementGracePeriod)
}

// TestSchedulerReportsGraceDeadlineOnlyWhileHolding: spec initial-placement,
// "Deadline reported only while holding".
func TestSchedulerReportsGraceDeadlineOnlyWhileHolding(t *testing.T) {
	var now time.Time
	placementScheduler := newGraceTestScheduler(&now)
	facts := combineEntries(aliveNodeFacts(2), pendingWebInstanceFacts("web-1"),
		[]struct{ k, v string }{graceStartFact(graceTestStart)})

	reconcileAt(t, placementScheduler, &now, graceTestStart.Add(2*time.Second), facts)
	if got, want := placementScheduler.NextReconcileDeadline(), graceTestStart.Add(graceTestPeriod); !got.Equal(want) {
		t.Errorf("deadline while holding = %v, want %v", got, want)
	}

	reconcileAt(t, placementScheduler, &now, graceTestStart.Add(graceTestPeriod), facts)
	if got := placementScheduler.NextReconcileDeadline(); !got.IsZero() {
		t.Errorf("deadline after the hold = %v, want none", got)
	}
}
