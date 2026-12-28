// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// unended_agent_test.go: the instance's own container whose process waits or is paused is never ended by a start
// without proof, also with an exclusive volume; asked-for stops end it as before (M374 R1).
package runtime_test

import (
	"context"
	"slices"
	"testing"

	containerd "github.com/containerd/containerd/v2/client"

	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/types"
	"github.com/boyadzhievb/ccattler/types/volumetest"
)

// unendedVolumeCluster is db with an exclusive volume whose container was left in one state, and no agent.
type unendedVolumeCluster struct {
	*networkCluster
	instanceID string // instanceID is db's instance.
	name       string // name is its container.
}

// newUnendedCluster runs db with a volume, stops the agent and leaves the container as leave says.
func newUnendedCluster(t *testing.T, leave func(cluster *unendedVolumeCluster, spec runtime.Spec)) *unendedVolumeCluster {
	t.Helper()
	ctx := context.Background()
	cluster := &unendedVolumeCluster{networkCluster: newNetworkCluster(t)}
	if writeError := types.WriteDesiredVolume(ctx, cluster.store, "data", "1Gi", true); writeError != nil {
		t.Fatal(writeError)
	}
	if writeError := volumetest.WriteObservedVolume(ctx, cluster.store,
		types.Volume{Name: "data", Size: "1Gi", State: types.VolumeAvailable}); writeError != nil {
		t.Fatal(writeError)
	}
	cluster.put(t, types.KeyDesiredServiceVolume("db", "data"), "/data")
	cluster.deploy(t, "db", "1", false)
	cluster.until(t, "db runs", func() bool {
		cluster.instanceID = cluster.instanceOf("db")
		return cluster.instanceID != "" && cluster.running(cluster.instanceID)
	})
	cluster.name = "db-" + cluster.instanceID
	record, readError := types.ReadExclusiveVolumeRecord(ctx, cluster.store, "data")
	if readError != nil || record.MountPath() == "" {
		t.Fatalf("volume record: %v", readError)
	}
	cluster.stop()
	leave(cluster, runtime.Spec{ID: cluster.instanceID, ServiceName: "db", Image: "db:1",
		VolumeMounts: map[string]string{record.MountPath(): "/data"}})
	cluster.machine.Advance(settledAge)
	return cluster
}

// killedAt replaces the running container by one of a start that was killed at the step.
func killedAt(t *testing.T, step string) func(*unendedVolumeCluster, runtime.Spec) {
	return func(cluster *unendedVolumeCluster, spec runtime.Spec) {
		if stopError := cluster.machine.NewRuntime().Stop(context.Background(), cluster.instanceID); stopError != nil {
			t.Fatal(stopError)
		}
		cluster.machine.KillAt(step, spec)
	}
}

// paused suspends the running container.
func paused(cluster *unendedVolumeCluster, _ runtime.Spec) { cluster.machine.Pause(cluster.name) }

// assertKeptAndClaimed fails unless the container is untouched, the instance waits with a reason and the volume
// is still its own.
func (cluster *unendedVolumeCluster) assertKeptAndClaimed(t *testing.T, status containerd.ProcessStatus, task any,
	signals int) {
	t.Helper()
	after, sent, same := cluster.machine.TaskInfo(cluster.name)
	if same != task || sent != signals || after != status {
		t.Fatalf("the container was touched: %q, %d signals, same task %v", after, sent, same == task)
	}
	state := cluster.value(types.KeyObservedInstanceState(cluster.instanceID))
	if state != string(types.InstancePending) || cluster.reason(cluster.instanceID) == "" {
		t.Errorf("state %q, reason %q; want pending with one", state, cluster.reason(cluster.instanceID))
	}
	record, readError := types.ReadExclusiveVolumeRecord(context.Background(), cluster.store, "data")
	if readError != nil || record.Instance() != cluster.instanceID {
		t.Errorf("the volume is not claimed by %s: %v", cluster.instanceID, readError)
	}
	pending := []string{cluster.instanceID + "=" + string(types.InstancePending)}
	if instances := cluster.instances(t); !slices.Equal(instances, pending) || len(cluster.failed) > 0 {
		t.Errorf("instances %v; ever failed: %v", instances, cluster.failed)
	}
	if restarts := cluster.restarts(cluster.instanceID); restarts != "" {
		t.Errorf("restarts %q: nothing exited", restarts)
	}
}

// TestUnprovenContainerWithVolumeIsKept: created and paused containers without proof stay, and are ended by a
// stop that is asked for: a scale down and a stop of the runtime.
func TestUnprovenContainerWithVolumeIsKept(t *testing.T) {
	cases := map[string]func(*testing.T) func(*unendedVolumeCluster, runtime.Spec){
		"created without a mark": func(t *testing.T) func(*unendedVolumeCluster, runtime.Spec) {
			return killedAt(t, "task-start-asked")
		},
		"paused without a mark": func(*testing.T) func(*unendedVolumeCluster, runtime.Spec) { return paused },
	}
	for name, leave := range cases {
		for _, stop := range []string{"scale down", "stop of the runtime"} {
			t.Run(name+"/"+stop, func(t *testing.T) {
				cluster := newUnendedCluster(t, leave(t))
				status, signals, task := cluster.machine.TaskInfo(cluster.name)
				cluster.startAgent(t)
				cluster.steps(t)
				cluster.assertKeptAndClaimed(t, status, task, signals)
				if stop == "scale down" {
					cluster.put(t, types.KeyEffectiveServiceInstances("db"), "0")
					cluster.until(t, "it is removed", func() bool { return !cluster.machine.HasContainer(cluster.name) })
					return
				}
				cluster.stop()
				if stopError := cluster.machine.NewRuntime().Stop(context.Background(), cluster.instanceID); stopError != nil {
					t.Fatal(stopError)
				}
				if cluster.machine.HasContainer(cluster.name) {
					t.Error("an asked-for stop left the container")
				}
			})
		}
	}
}

// TestContainerWithVolumeHealsOrIsReplaced: with a valid mark the created container is removed and the instance
// runs under its ID; an exited one is replaced as before.
func TestContainerWithVolumeHealsOrIsReplaced(t *testing.T) {
	cases := map[string]func(*testing.T) func(*unendedVolumeCluster, runtime.Spec){
		"created with a mark": func(t *testing.T) func(*unendedVolumeCluster, runtime.Spec) {
			return killedAt(t, "task-created")
		},
		"exited": func(*testing.T) func(*unendedVolumeCluster, runtime.Spec) {
			return func(cluster *unendedVolumeCluster, _ runtime.Spec) { cluster.machine.Exit(cluster.instanceID) }
		},
	}
	for name, leave := range cases {
		t.Run(name, func(t *testing.T) {
			cluster := newUnendedCluster(t, leave(t))
			_, _, task := cluster.machine.TaskInfo(cluster.name)
			cluster.startAgent(t)
			cluster.until(t, "a new container runs", func() bool {
				_, _, now := cluster.machine.TaskInfo(cluster.name)
				return now != task && cluster.machine.TaskRunning(cluster.name) && cluster.running(cluster.instanceID)
			})
			cluster.assertSameInstances(t, cluster.instanceID)
		})
	}
}

// TestPausedContainerIsNoExit: a paused container of an instance that has exited before counts no further exit.
func TestPausedContainerIsNoExit(t *testing.T) {
	cluster := newNetworkCluster(t)
	instanceID := cluster.runOne(t)
	cluster.machine.Exit(instanceID)
	cluster.until(t, "it runs again", func() bool {
		return cluster.machine.TaskRunning("web-"+instanceID) && cluster.running(instanceID) &&
			cluster.restarts(instanceID) == "1"
	})
	cluster.machine.Pause("web-" + instanceID)
	cluster.steps(t)
	state := cluster.value(types.KeyObservedInstanceState(instanceID))
	if state != string(types.InstancePending) || cluster.restarts(instanceID) != "1" {
		t.Errorf("state %q, restarts %q, reason %q; want pending and no further exit", state,
			cluster.restarts(instanceID), cluster.reason(instanceID))
	}
}
