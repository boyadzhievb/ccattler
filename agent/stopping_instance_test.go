// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"maps"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/types"
)

// stoppingTestDeadline is 07:04:05 UTC, given in another zone so that the messages have to convert it.
var stoppingTestDeadline = time.Date(2026, 12, 31, 9, 4, 5, 0, time.FixedZone("test", 2*60*60))

// TestKillDeadlineMessagesReadExactly holds the three messages that name a stop's latest end to their full text;
// the published one must also be a pending reason, on which the events depend.
func TestKillDeadlineMessagesReadExactly(t *testing.T) {
	ctx := context.Background()
	cluster, node := newLongStopCluster(t)
	cluster.placeInstance(t, "slow-aaaa", longStopService)
	placed, _, _, _, scanError := node.nodeAgent.scanPlacementsForThisNode(ctx)
	if scanError != nil || len(placed) != 1 {
		t.Fatalf("placements %v, %v", placed, scanError)
	}
	stop := &runningStop{deadline: stoppingTestDeadline}

	check := func(name string, got string, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s:\n got %q\nwant %q", name, got, want)
		}
	}
	check("stop under way", stop.underWay().Error(),
		"it is being stopped, killed at the latest at 07:04:05 UTC")

	node.nodeAgent.publishBeingStopped(ctx, placed[0], stop)
	published := cluster.value(types.KeyObservedInstanceStatusReason("slow-aaaa"))
	check("published reason", published, "being stopped before its restart, killed at the latest at 07:04:05 UTC")
	if !types.IsPendingReason(published) {
		t.Errorf("the published reason %q is not a pending reason", published)
	}

	plantRecordClaimedBy(t, cluster.store, types.VolumeAttached, volumeGateNodeID, "db-aaaa", t.TempDir(), types.VolumeLocalityNode)
	record, readError := types.ReadExclusiveVolumeRecord(ctx, cluster.store, attachRepairVolumeName)
	if readError != nil {
		t.Fatal(readError)
	}
	node.nodeAgent.runningStops["db-aaaa"] = stop
	check("volume wait", node.nodeAgent.unconfirmedStopReason(ctx, "db-bbbb", record), "volume "+attachRepairVolumeName+
		" is still used by db-aaaa, which is being stopped, killed at the latest at 07:04:05 UTC")
}

// TestMayHaveContainer covers the predicate the cleanups ask.
func TestMayHaveContainer(t *testing.T) {
	cases := []struct {
		name     string // name describes the case.
		listed   bool   // listed puts the instance's container in the cycle's listing.
		stopping bool   // stopping gives it a stop beside the loop.
		want     bool   // want is the predicate's answer.
	}{
		{"listed", true, false, true},
		{"being stopped and not listed", false, true, true},
		{"listed and being stopped", true, true, true},
		{"neither", false, false, false},
	}
	for _, testCase := range cases {
		_, node := newLongStopCluster(t)
		var statuses []runtime.Status
		if testCase.listed {
			statuses = []runtime.Status{{ID: "slow-aaaa"}}
		}
		if testCase.stopping {
			node.nodeAgent.runningStops["slow-aaaa"] = &runningStop{}
		}
		if got := node.nodeAgent.mayHaveContainer(newCycleView(nil, statuses), "slow-aaaa"); got != testCase.want {
			t.Errorf("%s: %v, want %v", testCase.name, got, testCase.want)
		}
	}
}

// stoppingCleanup is one cleanup that has to leave an instance alone while it is being stopped.
type stoppingCleanup struct {
	name  string // name is the cleanup.
	clean func(t *testing.T, cluster *exclusiveCluster, node *exclusiveNode) (touched func() bool)
}

// stoppingCleanups seeds, for each cleanup, something of db-aaaa, which has no container and no placement, runs
// the cleanup and returns what tells whether it acted on it.
var stoppingCleanups = []stoppingCleanup{
	{"evicted instance without a container", func(t *testing.T, cluster *exclusiveCluster, node *exclusiveNode) func() bool {
		cluster.put(t, types.KeyObservedInstanceState("db-aaaa"), string(types.InstanceRunning))
		node.nodeAgent.publishStoppedWithoutContainer(context.Background(), []string{"db-aaaa"}, newCycleView(nil, nil))
		return func() bool { return cluster.state("db-aaaa") == types.InstanceStopped }
	}},
	{"shared attachment", func(t *testing.T, cluster *exclusiveCluster, node *exclusiveNode) func() bool {
		key := types.KeyObservedVolumeAttachment(attachRepairVolumeName, volumeGateNodeID, "db-aaaa")
		cluster.put(t, key, t.TempDir())
		record, readError := types.ReadExclusiveVolumeRecord(context.Background(), cluster.store, attachRepairVolumeName)
		if readError != nil {
			t.Fatal(readError)
		}
		node.nodeAgent.sweepVolumeRecord(context.Background(), record, newCycleView(nil, nil))
		return func() bool { return cluster.value(key) == "" }
	}},
	{"detaching exclusive release", func(t *testing.T, cluster *exclusiveCluster, node *exclusiveNode) func() bool {
		plantRecordClaimedBy(t, cluster.store, types.VolumeDetaching, volumeGateNodeID, "db-aaaa", t.TempDir(),
			types.VolumeLocalityNode)
		record, readError := types.ReadExclusiveVolumeRecord(context.Background(), cluster.store, attachRepairVolumeName)
		if readError != nil {
			t.Fatal(readError)
		}
		node.nodeAgent.sweepVolumeRecord(context.Background(), record, newCycleView(nil, nil))
		stateKey := types.KeyObservedVolumeState(attachRepairVolumeName)
		return func() bool { return cluster.value(stateKey) != string(types.VolumeDetaching) }
	}},
	{"instance without a container", func(t *testing.T, cluster *exclusiveCluster, node *exclusiveNode) func() bool {
		cluster.placeInstance(t, "db-aaaa", exclusiveService)
		cluster.put(t, types.KeyObservedInstanceState("db-aaaa"), string(types.InstanceRunning))
		placed, _, incarnations, settled, scanError := node.nodeAgent.scanPlacementsForThisNode(context.Background())
		if scanError != nil {
			t.Fatal(scanError)
		}
		view := newCycleView(placed, nil)
		view.incarnations, view.settledStates = incarnations, settled
		node.nodeAgent.recordMissingContainers(context.Background(), view, nil)
		return func() bool { return cluster.state("db-aaaa") == types.InstancePending }
	}},
	{"failed stop of an unlisted container", func(_ *testing.T, _ *exclusiveCluster, node *exclusiveNode) func() bool {
		node.nodeAgent.failedStop("db-aaaa")
		node.nodeAgent.forgetUnlistedStops(nil)
		return func() bool { return node.nodeAgent.failedStops["db-aaaa"] == nil }
	}},
}

// TestCleanupsLeaveAStoppingInstanceAlone runs each cleanup on an instance that is not listed, once while it is
// being stopped and once not, the latter showing that the cleanup would have acted (M381 D2).
func TestCleanupsLeaveAStoppingInstanceAlone(t *testing.T) {
	for _, cleanup := range stoppingCleanups {
		for _, stopping := range []bool{true, false} {
			cluster, node := newLongStopCluster(t)
			if stopping {
				node.nodeAgent.runningStops["db-aaaa"] = &runningStop{}
			}
			if touched := cleanup.clean(t, cluster, node)(); touched == stopping {
				t.Errorf("%s, being stopped %v: acted %v", cleanup.name, stopping, touched)
			}
		}
	}
}

// TestInstancesToKeep checks the set of the later sweeps and that the placed set stays as it was.
func TestInstancesToKeep(t *testing.T) {
	_, node := newLongStopCluster(t)
	node.nodeAgent.runningStops["slow-aaaa"] = &runningStop{}
	placedByID := map[string]bool{"quick-aaaa": true}
	kept := node.nodeAgent.instancesToKeep(placedByID)
	if want := map[string]bool{"quick-aaaa": true, "slow-aaaa": true}; !maps.Equal(kept, want) {
		t.Errorf("kept %v, want %v", kept, want)
	}
	if len(placedByID) != 1 {
		t.Errorf("the placed set changed: %v", placedByID)
	}
}
