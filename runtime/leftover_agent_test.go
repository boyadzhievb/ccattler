// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// leftover_agent_test.go drives interrupted starts through the agent and the controllers (M374): the instance
// keeps its ID and address, and a leftover keeps its exclusive volume until it is gone.
package runtime_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/types"
	"github.com/boyadzhievb/ccattler/types/volumetest"
)

// settledAge is more than the age a leftover must have before it is judged.
const settledAge = 16 * time.Second

// TestInstanceStartsAfterInterruptedStart: an instance whose agent was stopped or killed while it created the
// container runs again under its ID and with its address, and was never failed.
func TestInstanceStartsAfterInterruptedStart(t *testing.T) {
	for _, ending := range []string{"killed", "stopped", "killed before the container"} {
		t.Run(ending, func(t *testing.T) {
			cluster := newNetworkCluster(t)
			instanceID := cluster.runOne(t)
			address := cluster.machine.Address(instanceID)
			switch ending {
			case "stopped":
				cancel := cluster.cancel
				cluster.machine.OnStep(func(step string) {
					if step == "task" {
						cancel()
					}
				})
				cluster.machine.Exit(instanceID)
				cluster.untilStopped(t)
			case "killed before the container":
				cluster.stop()
				if stopError := cluster.machine.NewRuntime().Stop(context.Background(), instanceID); stopError != nil {
					t.Fatal(stopError)
				}
				cluster.machine.InterruptBeforeContainer(runtime.Spec{ID: instanceID, ServiceName: "web", Image: "web:1"})
				if !cluster.machine.Snapshot("web-" + instanceID + "-snap") {
					t.Fatal("no snapshot is left")
				}
			default:
				cluster.stop()
				if stopError := cluster.machine.NewRuntime().Stop(context.Background(), instanceID); stopError != nil {
					t.Fatal(stopError)
				}
				cluster.machine.Interrupt(runtime.Spec{ID: instanceID, ServiceName: "web", Image: "web:1"})
				cluster.machine.Advance(settledAge)
			}
			cluster.machine.OnStep(nil)
			cluster.startAgent(t)
			cluster.until(t, "the instance runs again", func() bool {
				return cluster.machine.TaskRunning("web-"+instanceID) && cluster.running(instanceID)
			})
			cluster.assertSameInstances(t, instanceID)
			if restarts := cluster.restarts(instanceID); ending == "killed" && restarts != "" {
				t.Errorf("restarts %q: a container that never ran was counted as an exit", restarts)
			}
			if after := cluster.machine.Address(instanceID); !slices.Equal(after, address) {
				t.Errorf("address %v, want %v", after, address)
			}
			if cluster.machine.Alive("web-" + instanceID) {
				t.Error("the left process lives on")
			}
		})
	}
}

// untilStopped lets the agent's cycles go on until a cancellation ends its loop, then waits for it.
func (cluster *networkCluster) untilStopped(t *testing.T) {
	t.Helper()
	deadline := time.After(30 * time.Second)
	ended := make(chan struct{})
	stop := cluster.stop
	stepped := cluster.stepped
	go func() {
		for {
			select {
			case stepped.proceed <- struct{}{}:
			case <-stepped.listed:
			case <-ended:
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	}()
	cancelled := make(chan struct{})
	cluster.machine.OnStep(chainCancel(cluster.cancel, cancelled))
	select {
	case <-cancelled:
	case <-deadline:
		t.Fatal("the start was not reached")
	}
	stop()
	close(ended)
}

// chainCancel returns a hook that asks the agent to stop when a task is created, and says so.
func chainCancel(cancel context.CancelFunc, cancelled chan struct{}) func(string) {
	done := false
	return func(step string) {
		if step == "task" && !done {
			done = true
			cancel()
			close(cancelled)
		}
	}
}

// volumeLeftover is a cluster whose stateful instance of db, with an exclusive volume, was interrupted.
type volumeLeftover struct {
	*networkCluster
	instanceID string // instanceID is the interrupted instance.
	volumePath string // volumePath is the volume's directory.
}

// newVolumeLeftover runs db with a volume, then kills an agent while it creates the container anew.
func newVolumeLeftover(t *testing.T, keepsContainer bool) *volumeLeftover {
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
	cluster.machine.KeepContainer(keepsContainer)
	cluster.machine.Interrupt(runtime.Spec{ID: instanceID, ServiceName: "db", Image: "db:1",
		VolumeMounts: map[string]string{record.MountPath(): "/data"}})
	cluster.machine.Advance(settledAge)
	return &volumeLeftover{networkCluster: cluster, instanceID: instanceID, volumePath: record.MountPath()}
}

// replace scales db away and deploys report, which wants the same volume.
func (cluster *volumeLeftover) replace(t *testing.T) {
	t.Helper()
	cluster.put(t, types.KeyEffectiveServiceInstances("db"), "0")
	cluster.put(t, types.KeyDesiredServiceVolume("report", "data"), "/data")
	cluster.deploy(t, "report", "1", false)
	cluster.startAgent(t)
}

// assertVolumeKept steps a while and fails if report ever runs on the volume.
func (cluster *volumeLeftover) assertVolumeKept(t *testing.T) {
	t.Helper()
	for range 12 {
		cluster.step(t)
		if instanceID := cluster.instanceOf("report"); instanceID != "" && cluster.running(instanceID) {
			t.Fatalf("report runs on the volume while db's leftover is there; reason %q", cluster.reason(instanceID))
		}
	}
}

// awaitHandOver steps until report runs.
func (cluster *volumeLeftover) awaitHandOver(t *testing.T) {
	t.Helper()
	cluster.until(t, "report runs on the volume", func() bool {
		instanceID := cluster.instanceOf("report")
		return instanceID != "" && cluster.running(instanceID)
	})
}

// instanceOf returns the ID of an instance of the service, "" without one.
func (cluster *networkCluster) instanceOf(service string) string {
	facts, scanError := cluster.store.Scan(context.Background(), "placement/instance/")
	if scanError != nil {
		return ""
	}
	for _, fact := range facts {
		instanceID := strings.TrimPrefix(fact.Key, "placement/instance/")
		if cluster.value(types.KeyObservedInstanceService(instanceID)) == service ||
			cluster.value("derived/instance/"+instanceID+"/service") == service {
			return instanceID
		}
	}
	return ""
}

// reason returns the instance's status reason.
func (cluster *networkCluster) reason(instanceID string) string {
	return cluster.value(types.KeyObservedInstanceStatusReason(instanceID))
}

// TestLeftoverKeepsVolumeClaimed: no other instance starts on the volume of a leftover until its process and its
// container are gone and the volume is mounted nowhere else.
func TestLeftoverKeepsVolumeClaimed(t *testing.T) {
	t.Run("forgotten_process", func(t *testing.T) {
		cluster := newVolumeLeftover(t, false)
		if forgetError := cluster.machine.ForgetMark(cluster.instanceID); forgetError != nil {
			t.Fatal(forgetError)
		}
		cluster.replace(t)
		cluster.assertVolumeKept(t)
		if !cluster.machine.Alive("db-" + cluster.instanceID) {
			t.Fatal("a process without proof was ended")
		}
		cluster.machine.EndLeftover("db-" + cluster.instanceID)
		cluster.awaitHandOver(t)
	})
	t.Run("container_remains", func(t *testing.T) {
		cluster := newVolumeLeftover(t, true)
		cluster.machine.FailContainerDelete(true)
		cluster.replace(t)
		cluster.assertVolumeKept(t)
		if cluster.machine.Alive("db-" + cluster.instanceID) {
			t.Error("the proven never-started process still lives")
		}
		cluster.machine.FailContainerDelete(false)
		cluster.awaitHandOver(t)
	})
	t.Run("still_mounted", func(t *testing.T) {
		cluster := newVolumeLeftover(t, false)
		cluster.machine.Mount(cluster.volumePath, true)
		cluster.replace(t)
		cluster.assertVolumeKept(t)
		if cluster.machine.Alive("db-" + cluster.instanceID) {
			t.Error("the proven never-started process still lives")
		}
		cluster.machine.Mount(cluster.volumePath, false)
		cluster.awaitHandOver(t)
	})
	t.Run("unreadable/containers", func(t *testing.T) {
		cluster := newVolumeLeftover(t, false)
		cluster.machine.FailContainerList(true)
		if stopError := cluster.machine.NewRuntime().Stop(context.Background(), cluster.instanceID); stopError == nil {
			t.Fatal("stopped without reading the containers")
		}
		if !cluster.machine.Alive("db-" + cluster.instanceID) {
			t.Error("the process was ended")
		}
	})
	for _, reading := range []string{"cgroup", "record", "mounts"} {
		t.Run("unreadable/"+reading, func(t *testing.T) {
			cluster := newVolumeLeftover(t, false)
			cluster.machine.Unreadable(reading, true)
			cluster.replace(t)
			cluster.assertVolumeKept(t)
			cluster.machine.Unreadable(reading, false)
			cluster.awaitHandOver(t)
		})
	}
}
