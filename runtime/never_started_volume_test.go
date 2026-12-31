// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// never_started_volume_test.go: a container that never started and cannot be ended keeps its exclusive volume,
// through the agent and the controllers (M381 D8, boundaries 4 and 5).
package runtime_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
	"github.com/boyadzhievb/ccattler/types/volumetest"
)

// neverStartedStopLimit is how long the stop of the proven container may take.
const neverStartedStopLimit = 5 * time.Second

// createdTaskVolume is newVolumeLeftover with a task that containerd knows and that was not started.
func createdTaskVolume(t *testing.T) *volumeLeftover {
	t.Helper()
	ctx := context.Background()
	cluster := newNetworkCluster(t)
	if writeError := types.WriteDesiredVolume(ctx, cluster.store, "data", "1Gi", true); writeError != nil {
		t.Fatal(writeError)
	}
	if writeError := volumetest.WriteObservedVolume(ctx, cluster.store,
		types.Volume{Name: "data", Size: "1Gi", State: types.VolumeAvailable}); writeError != nil {
		t.Fatal(writeError)
	}
	cluster.put(t, types.KeyDesiredServiceVolume("db", "data"), "/data")
	cluster.deploy(t, "db", "1", false)
	var instanceID string
	cluster.until(t, "db runs", func() bool {
		instanceID = cluster.instanceOf("db")
		return instanceID != "" && cluster.running(instanceID)
	})
	record, readError := types.ReadExclusiveVolumeRecord(ctx, cluster.store, "data")
	if readError != nil || record.MountPath() == "" {
		t.Fatalf("volume record: %v", readError)
	}
	cluster.stop()
	if stopError := cluster.machine.NewRuntime().Stop(ctx, instanceID); stopError != nil {
		t.Fatal(stopError)
	}
	cluster.machine.InterruptWithCreatedTask(runtime.Spec{ID: instanceID, ServiceName: "db", Image: "db:1",
		VolumeMounts: map[string]string{record.MountPath(): "/data"}})
	cluster.machine.Advance(settledAge)
	cluster.machine.IgnoreWindowChange("db-" + instanceID)
	return &volumeLeftover{networkCluster: cluster, instanceID: instanceID, volumePath: record.MountPath()}
}

// scaleAwayBeforeAgent has the controllers scale db away and deploy report, which wants the same volume, while
// no agent runs, so that the next agent only stops db and never tries to start it.
func (cluster *volumeLeftover) scaleAwayBeforeAgent(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	cluster.put(t, types.KeyEffectiveServiceInstances("db"), "0")
	cluster.put(t, types.KeyDesiredServiceVolume("report", "data"), "/data")
	cluster.deploy(t, "report", "1", false)
	for range 3 {
		for _, controller := range cluster.controllers {
			facts, scanError := cluster.store.Scan(ctx, "")
			if scanError != nil {
				t.Fatal(scanError)
			}
			changes, reconcileError := controller.Reconcile(ctx, facts)
			if reconcileError != nil {
				t.Fatal(reconcileError)
			}
			for _, change := range changes {
				if change.Type != store.OpDelete {
					cluster.put(t, change.Key, string(change.Value))
				} else if deleteError := cluster.store.Delete(ctx, change.Key); deleteError != nil &&
					!errors.Is(deleteError, store.ErrKeyNotFound) {
					t.Fatal(deleteError)
				}
			}
		}
	}
	cluster.startAgent(t)
}

// TestNeverStartedContainerKeepsItsVolumeUntilGone: spec instance-stop, "It cannot be ended": the stop fails
// with the cause, and through the agent the volume stays claimed until all of the container is gone.
func TestNeverStartedContainerKeepsItsVolumeUntilGone(t *testing.T) {
	cases := map[string]struct {
		fail  func(cluster *volumeLeftover, failing bool) // fail arranges the obstacle, or removes it.
		cause string                                      // cause is what the stop's error must name.
	}{
		"the kill fails": {func(cluster *volumeLeftover, failing bool) { cluster.machine.FailKill(failing) }, "kill task"},
		"the removal fails": {func(cluster *volumeLeftover, failing bool) {
			cluster.machine.FailContainerDelete(failing)
		}, "delete container"},
		"the volume is mounted elsewhere": {func(cluster *volumeLeftover, failing bool) {
			cluster.machine.Mount(cluster.volumePath, failing)
		}, "mounted"},
	}
	for name, testCase := range cases {
		t.Run(name+"/reported", func(t *testing.T) {
			cluster := createdTaskVolume(t)
			testCase.fail(cluster, true)
			stopContext, cancelStop := context.WithTimeout(context.Background(), neverStartedStopLimit)
			defer cancelStop()
			stopError := cluster.machine.NewRuntime().StopWithGracePeriod(stopContext, cluster.instanceID, time.Hour)
			if stopError == nil || !strings.Contains(stopError.Error(), testCase.cause) {
				t.Errorf("stop: %v; want a failure that names %q", stopError, testCase.cause)
			}
		})
		t.Run(name+"/kept", func(t *testing.T) {
			cluster := createdTaskVolume(t)
			testCase.fail(cluster, true)
			cluster.scaleAwayBeforeAgent(t)
			cluster.assertVolumeKept(t)
			testCase.fail(cluster, false)
			cluster.awaitHandOver(t)
		})
	}
}
