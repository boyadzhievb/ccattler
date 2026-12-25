// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"errors"
	"testing"

	"github.com/boyadzhievb/ccattler/types"
)

// deadlinesToStall is how many times the progress deadline passes: one rolls back, the next stalls.
const deadlinesToStall = 3

// twoInstancesOnLocalVolume returns a settled cluster of a two-instance service on one local volume, with the
// running and the waiting instance.
func twoInstancesOnLocalVolume(t *testing.T) (*exclusiveCluster, string, string) {
	t.Helper()
	cluster := newExclusiveCluster(t, true, volumeGateNodeID)
	cluster.put(t, types.KeyEffectiveServiceInstances(exclusiveService), "2")
	runningID, _ := cluster.startFirstInstance(t)
	facts, scanError := cluster.store.Scan(t.Context(), types.ScanPlacementsForNode(volumeGateNodeID))
	if scanError != nil || len(facts) != 2 {
		t.Fatalf("setup: %d placements (%v), want 2", len(facts), scanError)
	}
	for _, fact := range facts {
		if instanceID := fact.Key[len(types.ScanPlacementsForNode(volumeGateNodeID)):]; instanceID != runningID {
			return cluster, runningID, instanceID
		}
	}
	t.Fatal("setup: no waiting instance")
	return nil, "", ""
}

// TestTwoInstancesOnLocalVolumeCannotRollOut records today's behaviour (spec service-rollout, "Old instances are
// replaced within max_unavailable"): the waiting instance uses up the budget, so the rollout rolls back and stalls.
func TestTwoInstancesOnLocalVolumeCannotRollOut(t *testing.T) {
	cluster, runningID, _ := twoInstancesOnLocalVolume(t)
	cluster.put(t, types.KeyDesiredServiceImage(exclusiveService), exclusiveNewImage)
	cluster.outpaceAgents(t)
	cluster.settle(t)
	for range deadlinesToStall {
		cluster.clockOffset += lossAdvance
		cluster.settle(t)
	}

	cluster.recorder.assertNoOverlap(t)
	if intervals := cluster.recorder.snapshot(); len(intervals) != 1 || intervals[0].instanceID != runningID || len(cluster.recorder.running()) != 1 {
		t.Errorf("%d containers ran, want only the first one, running all the time", len(intervals))
	}
	if state := rolloutStateOf(cluster); state != types.RolloutStalled {
		t.Errorf("rollout state %q, want %q", state, types.RolloutStalled)
	}
	if desired := cluster.value(types.KeyDesiredServiceImage(exclusiveService)); desired != exclusiveImage {
		t.Errorf("desired image %q, want it reverted to %q", desired, exclusiveImage)
	}
}

// TestScaleToOneThenUpdateCompletes: what the upgrade text tells the user: set instances 1, then update.
func TestScaleToOneThenUpdateCompletes(t *testing.T) {
	cluster, _, _ := twoInstancesOnLocalVolume(t)
	cluster.put(t, types.KeyEffectiveServiceInstances(exclusiveService), "1")
	cluster.settle(t)
	cluster.put(t, types.KeyDesiredServiceImage(exclusiveService), exclusiveNewImage)
	cluster.outpaceAgents(t)
	cluster.settle(t)

	cluster.recorder.assertNoOverlap(t)
	cluster.assertOneRunsWithImage(t, exclusiveNewImage)
	if state := rolloutStateOf(cluster); state != types.RolloutComplete {
		t.Errorf("rollout state %q, want %q", state, types.RolloutComplete)
	}
}

// TestScaleDownStoppingTheRunningOneWaitsForItsEnd: scale-down from two to one that stops the running instance.
// The selection is written directly, as today's picks the pending one here. The other starts only after the end.
func TestScaleDownStoppingTheRunningOneWaitsForItsEnd(t *testing.T) {
	cluster, runningID, waitingID := twoInstancesOnLocalVolume(t)
	node := cluster.nodes[volumeGateNodeID]
	node.runtime.failStopOf(runningID, errors.New("injected stop failure"))
	cluster.put(t, types.KeyDerivedInstanceControllerStopped(runningID), "true")
	cluster.put(t, types.KeyEffectiveServiceInstances(exclusiveService), "1")
	cluster.settle(t)
	if starts := node.runtime.startCount(waitingID); starts != 0 {
		t.Fatalf("the waiting instance was started %d times before the running one ended", starts)
	}

	node.runtime.failStopOf(runningID, nil)
	cluster.settle(t)
	cluster.recorder.assertNoOverlap(t)
	if open := cluster.recorder.running(); len(open) != 1 || open[0].instanceID != waitingID {
		t.Errorf("%d containers run, want only %s", len(open), waitingID)
	}
}
