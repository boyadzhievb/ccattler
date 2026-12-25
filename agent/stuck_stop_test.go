// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/types"
)

// errStopUnanswered is what a bounded stop of a stuck container returns.
var errStopUnanswered = errors.New("lookup task: containerd did not answer within 5s")

// stuckStopSetup runs one instance with the volume, makes its stop fail and replaces its placement.
func stuckStopSetup(t *testing.T, stopError error) (*exclusiveCluster, *exclusiveNode) {
	t.Helper()
	cluster := newExclusiveCluster(t, true, volumeGateNodeID)
	node := cluster.nodes[volumeGateNodeID]
	cluster.place(t, "db-aaaa", exclusiveService)
	cluster.cycles(t)
	node.nodeAgent.stopRetryBaseDelay = failedStopBaseDelay // the production spacing
	node.runtime.failStopOf("db-aaaa", stopError)
	removePlacementOf(t, cluster.store, volumeGateNodeID, "db-aaaa")
	cluster.place(t, "db-bbbb", exclusiveService)
	return cluster, node
}

// makeStopRetriesDue lets the next cycle try every unconfirmed stop again.
func makeStopRetriesDue(nodeAgent *Agent) {
	for _, failed := range nodeAgent.failedStops {
		failed.retryAfter = time.Time{}
	}
}

// TestStuckStopReportsTheReplacementAndSparesOthers: while a stop is not confirmed the replacement's reason
// names the volume, the old container and the unconfirmed stop, other instances start and are observed, the
// stop is not repeated in every cycle, and once the runtime answers the old one ends before the new one starts.
func TestStuckStopReportsTheReplacementAndSparesOthers(t *testing.T) {
	cluster, node := stuckStopSetup(t, errStopUnanswered)
	cluster.cycles(t)
	cluster.put(t, types.KeyDesiredServiceImage("web"), exclusiveImage)
	if writeError := types.WriteInstance(context.Background(), cluster.store,
		types.Instance{ID: "web-cccc", Service: "web", State: types.InstancePending}); writeError != nil {
		t.Fatal(writeError)
	}
	if _, writeError := types.WritePlacement(context.Background(), cluster.store,
		types.Placement{InstanceID: "web-cccc", NodeID: volumeGateNodeID}); writeError != nil {
		t.Fatal(writeError)
	}
	cluster.cycles(t)

	cluster.assertNeverStarted(t, "db-bbbb", attachRepairVolumeName, "db-aaaa", "not confirmed")
	if got := cluster.value(types.KeyObservedInstanceState("web-cccc")); got != string(types.InstanceRunning) {
		t.Errorf("the other instance is %q while a stop hangs", got)
	}
	if periods, plain := node.runtime.stopsOf("db-aaaa"); len(periods)+plain != 1 {
		t.Errorf("the stuck container was stopped %d times before the retry was due", len(periods)+plain)
	}

	node.runtime.failStopOf("db-aaaa", nil)
	makeStopRetriesDue(node.nodeAgent)
	cluster.cycles(t)
	if node.runtime.isRunning("db-aaaa") || !node.runtime.isRunning("db-bbbb") || node.runtime.startCount("db-bbbb") != 1 {
		t.Errorf("after the runtime answered: old runs %v, new runs %v", node.runtime.isRunning("db-aaaa"), node.runtime.isRunning("db-bbbb"))
	}
	if len(node.nodeAgent.failedStops) != 0 {
		t.Errorf("the confirmed stop is still remembered: %v", node.nodeAgent.failedStops)
	}
}

// TestStopRetryKillsOnlyAfterAnAttempt: an attempt that reached the container starts its grace period; a retry
// gets the time left of it, none once it has passed. One that never reached the container changes nothing: not
// attempted before, it is followed by a whole graceful stop again (user decisions 2026-12-25).
func TestStopRetryKillsOnlyAfterAnAttempt(t *testing.T) {
	unreached := runtime.MarkStopNotAttempted(errStopUnanswered)
	const passed, left, whole = "none", "the time left", "the whole period" // what an attempt gets
	tests := []struct {
		name       string   // name of the case.
		stopErrors []error  // stopErrors are what the attempts return.
		expire     bool     // expire lets the deadline pass after each attempt.
		periods    []string // periods are what the attempts get.
	}{
		{name: "a signal was tried, its time passed", stopErrors: []error{errStopUnanswered, errStopUnanswered, errStopUnanswered},
			expire: true, periods: []string{whole, passed, passed}},
		{name: "a signal was tried, within its time", stopErrors: []error{errStopUnanswered, errStopUnanswered, errStopUnanswered},
			periods: []string{whole, left, left}},
		{name: "failed before any signal", stopErrors: []error{unreached, unreached, unreached},
			expire: true, periods: []string{whole, whole, whole}},
		{name: "not attempted twice, then attempted", stopErrors: []error{unreached, unreached, errStopUnanswered, errStopUnanswered},
			periods: []string{whole, whole, whole, left}},
		{name: "attempted, then unreached", stopErrors: []error{errStopUnanswered, unreached, unreached},
			periods: []string{whole, left, left}},
		{name: "attempted, then unreached, its time passed", stopErrors: []error{errStopUnanswered, unreached, unreached},
			expire: true, periods: []string{whole, passed, passed}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cluster, node := stuckStopSetup(t, test.stopErrors[0])
			for _, stopError := range test.stopErrors {
				node.runtime.failStopOf("db-aaaa", stopError)
				makeStopRetriesDue(node.nodeAgent)
				runVolumeGateCycles(t, node.nodeAgent, 1)
				if failed := node.nodeAgent.failedStops["db-aaaa"]; test.expire && failed != nil && !failed.killDeadline.IsZero() {
					failed.killDeadline = time.Now().Add(-time.Second)
				}
			}
			var got []string
			periods, _ := node.runtime.stopsOf("db-aaaa")
			for _, period := range periods {
				switch {
				case period == exclusiveStopGracePeriod:
					got = append(got, whole)
				case period == 0:
					got = append(got, passed)
				case period > exclusiveStopGracePeriod-10*time.Second:
					got = append(got, left)
				default:
					got = append(got, period.String())
				}
			}
			if !slices.Equal(got, test.periods) {
				t.Errorf("the attempts got %v (%v), want %v", got, periods, test.periods)
			}
			cluster.assertNeverStarted(t, "db-bbbb", "db-aaaa", "not confirmed")
		})
	}
}

// TestStopRetriesBackOff: the waits between the attempts double up to 30 s.
func TestStopRetriesBackOff(t *testing.T) {
	nodeAgent := New(volumeGateNodeID, nil, runtime.NewSimulatorRuntime())
	for _, want := range []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 30 * time.Second, 30 * time.Second} {
		before := time.Now()
		nodeAgent.noteStopOutcome("aaa", errStopUnanswered)
		if got := nodeAgent.failedStops["aaa"].retryAfter.Sub(before); got < want || got > want+time.Second {
			t.Fatalf("the wait is %s, want %s", got, want)
		}
		if nodeAgent.deferredStopError("aaa") == nil {
			t.Fatal("the next attempt is due at once")
		}
	}
}

// TestUnconfirmedRemovalRetriesAreSpaced: the same spacing where the instance stays on the node.
func TestUnconfirmedRemovalRetriesAreSpaced(t *testing.T) {
	cluster := newExclusiveCluster(t, true, volumeGateNodeID)
	node := cluster.nodes[volumeGateNodeID]
	cluster.place(t, "db-aaaa", exclusiveService)
	cluster.cycles(t)
	node.nodeAgent.stopRetryBaseDelay = failedStopBaseDelay
	node.runtime.failStopOf("db-aaaa", errStopUnanswered)
	node.runtime.exit("db-aaaa")
	info := placedInfoOf(t, cluster.store, volumeGateNodeID, "db-aaaa", exclusiveService)
	for range 4 {
		node.nodeAgent.removeBeforeRestart(context.Background(), info)
	}
	if periods, plain := node.runtime.stopsOf("db-aaaa"); len(periods)+plain != 1 {
		t.Errorf("%d stops in four retries within the wait, want 1", len(periods)+plain)
	}
}

// TestAgentStopHasATotalLimit: the whole stop, stuck containers included, ends below the service manager's
// limit, and one stuck container does not delay the others.
func TestAgentStopHasATotalLimit(t *testing.T) {
	cluster := newExclusiveCluster(t, true, volumeGateNodeID)
	node := cluster.nodes[volumeGateNodeID]
	cluster.place(t, "db-aaaa", exclusiveService)
	cluster.cycles(t)
	var deadline time.Time
	observed := &deadlineRuntime{intervalRuntime: node.runtime, deadline: &deadline}
	node.nodeAgent.runtime = observed
	node.nodeAgent.StopAllWorkloads(context.Background())
	if remaining := time.Until(deadline); deadline.IsZero() || remaining > agentStopTotalLimit {
		t.Errorf("the stop's deadline is %s away, want at most %s", remaining, agentStopTotalLimit)
	}
	if total := 5*time.Second + agentStopTotalLimit; total >= 90*time.Second {
		t.Errorf("the loop's end and the stop take up to %s", total)
	}
}

// deadlineRuntime records the deadline a graceful stop is given.
type deadlineRuntime struct {
	*intervalRuntime
	deadline *time.Time // deadline receives the context's deadline.
}

// StopWithGracePeriod records the deadline, then stops.
func (observed *deadlineRuntime) StopWithGracePeriod(ctx context.Context, instanceID string, gracePeriod time.Duration) error {
	*observed.deadline, _ = ctx.Deadline()
	return observed.intervalRuntime.StopWithGracePeriod(ctx, instanceID, gracePeriod)
}
