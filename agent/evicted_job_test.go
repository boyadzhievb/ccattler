// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// evicted_job_test.go checks that a drain does not complete a job that never ran (M368 D9).
package agent

import (
	"context"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/types"
)

// declareJob stores a job with one completion and returns its name.
func declareJob(t *testing.T, cluster *exclusiveCluster) string {
	t.Helper()
	cluster.put(t, types.KeyDesiredJob("backup"), "")
	cluster.put(t, types.KeyDesiredJobImage("backup"), "backup:1")
	cluster.put(t, types.KeyDesiredJobCompletions("backup"), "1")
	return "backup"
}

// declareCronJob stores a cronjob that is due in every minute, adds its controller with a clock that stands
// still and returns the name of the one job it makes.
func declareCronJob(t *testing.T, cluster *exclusiveCluster) string {
	t.Helper()
	moment := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	cronController := controllers.NewCronController()
	cronController.Now = func() time.Time { return moment }
	cluster.controllers = append(cluster.controllers, cronController)
	cluster.put(t, types.KeyDesiredCronJob("nightly"), "")
	cluster.put(t, types.KeyDesiredCronJobSchedule("nightly"), "* * * * *")
	cluster.put(t, types.KeyDesiredCronJobImage("nightly"), "backup:1")
	cluster.put(t, types.KeyDesiredCronJobCompletions("nightly"), "1")
	return "nightly-20260101-1200"
}

// jobCluster returns two nodes with a two-instance stateless service and the declared job, created and placed
// before any agent has run, and the job's name.
func jobCluster(t *testing.T, declare func(t *testing.T, cluster *exclusiveCluster) string) (*exclusiveCluster, string) {
	t.Helper()
	cluster := newReplicatedCluster(t, "2", "node-1", "node-2")
	cluster.controllers = append(cluster.controllers, controllers.NewJobController())
	addDrainController(cluster)
	jobName := declare(t, cluster)
	cluster.outpaceAgents(t)
	return cluster, jobName
}

// jobStateWithoutDrain returns what the job's instance is shown as when no node is ever drained.
func jobStateWithoutDrain(t *testing.T, declare func(t *testing.T, cluster *exclusiveCluster) string) string {
	t.Helper()
	cluster, jobName := jobCluster(t, declare)
	cluster.settle(t)
	return cluster.value(types.KeyObservedInstanceState(jobName + "-0"))
}

// TestJobEvictedBeforeStartIsNotComplete: a job's instance evicted before its container existed keeps waiting
// and its job is not complete; the stateless instance beside it is replaced (M368 D9).
func TestJobEvictedBeforeStartIsNotComplete(t *testing.T) {
	for name, declare := range map[string]func(t *testing.T, cluster *exclusiveCluster) string{
		"job": declareJob, "cronjob": declareCronJob} {
		t.Run(name, func(t *testing.T) {
			cluster, jobName := jobCluster(t, declare)
			var jobInstanceID, serviceInstanceID string
			for _, instanceID := range instanceIDs(t, cluster) {
				if cluster.value(types.KeyDerivedJobInstanceOwner(instanceID)) == jobName {
					jobInstanceID = instanceID
				}
			}
			nodeID := cluster.value(types.KeyPlacementInstance(jobInstanceID))
			for _, instanceID := range instanceIDs(t, cluster) {
				if instanceID != jobInstanceID && cluster.value(types.KeyPlacementInstance(instanceID)) == nodeID {
					serviceInstanceID = instanceID
				}
			}
			if jobInstanceID == "" || serviceInstanceID == "" {
				t.Fatalf("setup: job instance %q, service instance %q on %q", jobInstanceID, serviceInstanceID, nodeID)
			}

			drainNode(t, cluster, nodeID)

			if state := cluster.value(types.KeyObservedInstanceState(jobInstanceID)); state != string(types.InstancePending) {
				t.Errorf("the job's instance is %q, want pending", state)
			}
			if status := cluster.value(types.KeyDerivedJobStatus(jobName)); status == "complete" {
				t.Error("the job is complete, it never ran")
			}
			if starts := cluster.nodes[nodeID].runtime.startCount(jobInstanceID); starts != 0 {
				t.Errorf("the job was started %d times", starts)
			}
			if state := cluster.value(types.KeyObservedInstanceState(serviceInstanceID)); state != string(types.InstanceStopped) {
				t.Errorf("the service instance is %q, want stopped", state)
			}
			if running := runningContainers(t, cluster); running != 2 {
				t.Errorf("%d containers run, want the service's two", running)
			}

			enableNode(t, cluster, nodeID)

			assertNoDrainFacts(t, cluster, nodeID)
			want := jobStateWithoutDrain(t, declare)
			if got := cluster.value(types.KeyObservedInstanceState(jobInstanceID)); got != want {
				t.Errorf("after enabling the job's instance is %q, without a drain %q", got, want)
			}
			if status := cluster.value(types.KeyDerivedJobStatus(jobName)); status == "complete" {
				t.Error("the job is complete, it never ran")
			}
		})
	}

	for name, testCase := range map[string]struct {
		state      types.InstanceState // state is what the instance is shown as.
		unreadable bool                // unreadable makes the job marker unreadable.
	}{
		"marker_unreadable":         {state: types.InstancePending, unreadable: true},
		"running_without_container": {state: types.InstanceRunning},
	} {
		t.Run(name, func(t *testing.T) {
			factStore := evictedStore(t, testCase.state)
			ownerKey := types.KeyDerivedJobInstanceOwner(evictedID)
			agentStore := oneKeyUnreadableStore{StateStore: factStore}
			if testCase.unreadable {
				agentStore.key = ownerKey
			} else if _, putError := factStore.Put(context.Background(), ownerKey, []byte("backup")); putError != nil {
				t.Fatal(putError)
			}

			runVolumeGateCycles(t, New(evictedNode, agentStore, newOwnershipRuntime(&ownershipEventLog{})), 1)

			if got := readFactValue(context.Background(), factStore, types.KeyObservedInstanceState(evictedID)); got != string(testCase.state) {
				t.Errorf("state = %q, want %q", got, testCase.state)
			}
		})
	}
}
