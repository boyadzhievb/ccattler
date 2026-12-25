// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// overlappingTriple returns a one-node cluster where three placed instances already have the volume, as an
// earlier version left them, and a record in the given state naming the first.
func overlappingTriple(t *testing.T, state types.VolumeState) (*exclusiveCluster, *exclusiveNode) {
	t.Helper()
	cluster := newExclusiveCluster(t, true, volumeGateNodeID)
	ensureDirectory(t, cluster.hostPath())
	node := cluster.nodes[volumeGateNodeID]
	for _, instanceID := range []string{waitOldID, waitNewID, waitThirdID} {
		cluster.place(t, instanceID, exclusiveService)
		node.startContainerDirectly(t, instanceID, cluster.hostPath())
	}
	plantRecordClaimedBy(t, cluster.store, state, volumeGateNodeID, waitOldID, cluster.hostPath(), types.VolumeLocalityNode)
	return cluster, node
}

// TestAgentHandOverNeverChoosesAmongSeveral: spec volume-attachment, "Two other containers remain", from an
// attached record and, for the pending-release sweep, from a detaching one.
func TestAgentHandOverNeverChoosesAmongSeveral(t *testing.T) {
	for _, state := range []types.VolumeState{types.VolumeAttached, types.VolumeDetaching} {
		t.Run(string(state), func(t *testing.T) {
			cluster, node := overlappingTriple(t, state)
			if state == types.VolumeDetaching {
				node.runtime.exit(waitOldID)
				if stopError := node.runtime.SimulatorRuntime.Stop(context.Background(), waitOldID); stopError != nil {
					t.Fatal(stopError)
				}
			} else {
				cluster.cycles(t)
			}
			removePlacementOf(t, cluster.store, volumeGateNodeID, waitOldID)
			cluster.cycles(t)

			assertRecordIs(t, cluster.store, state, volumeGateNodeID, waitOldID, cluster.hostPath())
			assertConflictNames(t, cluster, true, waitNewID, waitThirdID)

			node.runtime.exit(waitNewID)
			node.runtime.exit(waitThirdID)
			cluster.restartAgent(t, volumeGateNodeID)
			cluster.cycles(t)

			for _, instanceID := range []string{waitNewID, waitThirdID} {
				if starts := node.runtime.startCount(instanceID); starts != 1 {
					t.Errorf("%s was started %d times, want only the planted start", instanceID, starts)
				}
			}
			assertRecordIs(t, cluster.store, state, volumeGateNodeID, waitOldID, cluster.hostPath())
			if conflict, found := storedConflict(cluster); !found || !conflict.UnknownOwner {
				t.Errorf("conflict = %+v (stored %v), want it kept with an unknown owner", conflict, found)
			}

			removePlacementOf(t, cluster.store, volumeGateNodeID, waitNewID)
			started := runCyclesUntil(t, node.nodeAgent, func() bool { return node.runtime.startCount(waitThirdID) > 1 })
			if !started {
				t.Error("the one instance still wanted does not start")
			}
			if conflict, found := storedConflict(cluster); found {
				t.Errorf("the conflict is still there: %+v", conflict)
			}
		})
	}
}

// TestUnknownOwnerStaysUnknown: an overlap found on a conflict with an unknown owner does not give it one.
func TestUnknownOwnerStaysUnknown(t *testing.T) {
	cluster, _ := overlappingPair(t)
	conflict := types.VolumeConflict{HostPath: cluster.hostPath(), Instances: []string{waitOldID, waitNewID}, UnknownOwner: true}
	cluster.put(t, types.KeyObservedNodeVolumeConflict(volumeGateNodeID, attachRepairVolumeName), string(conflict.Encode()))
	cluster.cycles(t)

	assertConflictNames(t, cluster, true, waitOldID, waitNewID)
}

// TestAgentWaitingInstanceRunsNoInitSteps: a setup step, such as a database migration, must not run while
// another container has the volume, and runs once when the instance starts.
func TestAgentWaitingInstanceRunsNoInitSteps(t *testing.T) {
	cluster, node := runningOldInstance(t)
	cluster.put(t, types.KeyDesiredServiceInitStep(exclusiveService, 0), "")
	cluster.put(t, types.KeyDesiredServiceInitStepExec(exclusiveService, 0), "migrate")
	cluster.place(t, waitNewID, exclusiveService)
	cluster.cycles(t)

	if runs := len(node.runtime.ExecInitCalls); runs != 0 {
		t.Errorf("the init step ran %d times while the instance waits, want 0", runs)
	}
	removePlacementOf(t, cluster.store, volumeGateNodeID, waitOldID)
	cluster.cycles(t)
	if runs := len(node.runtime.ExecInitCalls); runs != 1 || !node.runtime.isRunning(waitNewID) {
		t.Errorf("the init step ran %d times, running %v, want once and running", runs, node.runtime.isRunning(waitNewID))
	}
}

// TestAgentHeartbeatsDuringFirstCycle: a stop that takes long in the first cycle must not stop the
// heartbeat, or the node is taken as failed.
func TestAgentHeartbeatsDuringFirstCycle(t *testing.T) {
	cluster := newExclusiveCluster(t, true, volumeGateNodeID)
	node := cluster.nodes[volumeGateNodeID]
	node.startContainerDirectly(t, waitForeignID, "/mnt/elsewhere")
	stopEntered, releaseStop := make(chan struct{}, 1), make(chan struct{})
	node.runtime.onStop = func(string) {
		stopEntered <- struct{}{}
		<-releaseStop
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	heartbeats, watchError := cluster.store.Watch(ctx, types.KeyLeaseNode(volumeGateNodeID), store.WatchOption{})
	if watchError != nil {
		t.Fatal(watchError)
	}
	node.nodeAgent.SetHeartbeatInterval(time.Millisecond)
	agentDone := make(chan struct{})
	go func() {
		defer close(agentDone)
		_ = node.nodeAgent.Run(ctx)
	}()
	defer func() {
		close(releaseStop)
		cancel()
		<-agentDone
	}()

	select {
	case <-stopEntered:
	case <-ctx.Done():
		t.Fatal("setup: the first cycle did not stop the stale container")
	}
	for len(heartbeats) > 0 {
		<-heartbeats
	}
	for received := range 3 {
		select {
		case <-heartbeats:
		case <-time.After(2 * time.Second):
			t.Fatalf("%d heartbeats while the first cycle was blocked, want them to continue", received)
		}
	}
}

// TestAgentStopBudgetFitsServiceManager: the waits of the agent's own stop leave room inside the service
// manager's 90 s: 5 s for the loop, the plan, the longest grace period and 10 s after the kill.
func TestAgentStopBudgetFitsServiceManager(t *testing.T) {
	const serviceManagerLimit, loopWait, killWait = 90 * time.Second, 5 * time.Second, 10 * time.Second
	if total := loopWait + agentStopPlanTimeout + agentStopGraceLimit + killWait; total >= serviceManagerLimit {
		t.Errorf("the agent's stop may take %s, want less than %s", total, serviceManagerLimit)
	}
}

// TestNodeAddressIgnoresVolumeConflicts: a volume named like a node attribute does not become a node.
func TestNodeAddressIgnoresVolumeConflicts(t *testing.T) {
	addresses := buildNodeAddressMap([]store.Fact{
		{Key: types.KeyObservedNodeAddress("node-1"), Value: []byte("10.0.0.1")},
		{Key: types.KeyObservedNodeVolumeConflict("node-1", "address"), Value: []byte("{}")},
	})
	if len(addresses) != 1 || addresses["node-1"] != "10.0.0.1" {
		t.Errorf("addresses = %v, want only node-1", addresses)
	}
}
