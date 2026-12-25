// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// lossAdvance moves the controllers' clock far past the node lease timeout.
const lossAdvance = time.Hour

// stopInstanceFact stores what "cca restart" stores for one instance.
func stopInstanceFact(t *testing.T, cluster *exclusiveCluster, instanceID string) {
	t.Helper()
	cluster.put(t, types.KeyObservedInstanceState(instanceID), string(types.InstanceStopped))
}

// TestExclusiveVolumeNeverHasTwoRunningContainers: spec persistent-volumes, "Every way to a new container".
// The real controllers and agent run step by step; every container's start and confirmed end are recorded.
func TestExclusiveVolumeNeverHasTwoRunningContainers(t *testing.T) {
	for _, testCase := range []struct {
		name     string                                                                        // name of the path
		stateful bool                                                                          // stateful keeps the instance ID
		replace  func(t *testing.T, cluster *exclusiveCluster, node *exclusiveNode, id string) // replace takes the path
		image    string                                                                        // image the last container runs
		// failedStart makes the first start fail instead of replacing a running instance.
		failedStart bool
	}{
		{name: "restart_same_id", stateful: true, image: exclusiveImage,
			replace: func(t *testing.T, cluster *exclusiveCluster, _ *exclusiveNode, id string) {
				stopInstanceFact(t, cluster, id)
			}},
		{name: "restart_new_id", image: exclusiveImage,
			replace: func(t *testing.T, cluster *exclusiveCluster, _ *exclusiveNode, id string) {
				stopInstanceFact(t, cluster, id)
			}},
		{name: "rollout", image: exclusiveNewImage,
			replace: func(t *testing.T, cluster *exclusiveCluster, _ *exclusiveNode, _ string) {
				cluster.put(t, types.KeyDesiredServiceImage(exclusiveService), exclusiveNewImage)
			}},
		{name: "rollback", image: exclusiveImage,
			replace: func(t *testing.T, cluster *exclusiveCluster, _ *exclusiveNode, _ string) {
				cluster.put(t, types.KeyDesiredServiceImage(exclusiveService), exclusiveBrokenImage)
				cluster.settle(t)
				cluster.clockOffset += lossAdvance // past the progress deadline
			}},
		{name: "failed_start", image: exclusiveImage, failedStart: true},
		{name: "failed_startup_probe", image: exclusiveImage,
			replace: func(t *testing.T, cluster *exclusiveCluster, _ *exclusiveNode, id string) {
				cluster.put(t, types.KeyObservedInstanceProbeState(id, types.ProbeStartup), string(types.StartupProbeFailed))
			}},
		{name: "failed_liveness_probe", image: exclusiveImage,
			replace: func(t *testing.T, cluster *exclusiveCluster, _ *exclusiveNode, id string) {
				cluster.put(t, types.KeyObservedInstanceProbeState(id, types.ProbeLiveness), string(types.LivenessProbeUnhealthy))
			}},
		{name: "scale_to_zero_and_back", image: exclusiveImage,
			replace: func(t *testing.T, cluster *exclusiveCluster, _ *exclusiveNode, _ string) {
				cluster.put(t, types.KeyEffectiveServiceInstances(exclusiveService), "0")
				cluster.reconcileControllers(t) // the agent is slower than the controllers
				cluster.put(t, types.KeyEffectiveServiceInstances(exclusiveService), "1")
			}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			cluster := newExclusiveCluster(t, true, volumeGateNodeID)
			if testCase.stateful {
				cluster.put(t, types.KeyEffectiveServiceStateful(exclusiveService), "true")
			}
			if testCase.failedStart {
				cluster.nodes[volumeGateNodeID].runtime.failNextStarts(1)
				cluster.settle(t)
			} else {
				firstID, node := cluster.startFirstInstance(t)
				testCase.replace(t, cluster, node, firstID)
				cluster.outpaceAgents(t)
				cluster.settle(t)
			}

			cluster.recorder.assertNoOverlap(t)
			cluster.assertOneRunsWithImage(t, testCase.image)
			if containers := len(cluster.recorder.snapshot()); !testCase.failedStart && containers < 2 {
				t.Errorf("only %d container ran: the path made no new container", containers)
			}
		})
	}
}

// TestExclusiveVolumeAcrossNodeLoss: spec persistent-volumes, "The machine is lost and returns", with a
// network-backed exclusive volume. The node stops reporting, is unreachable, and comes back.
func TestExclusiveVolumeAcrossNodeLoss(t *testing.T) {
	for _, testCase := range []struct {
		name    string // name of the case
		stopped bool   // stopped means the node's agent stopped its containers before it went silent
	}{
		{name: "containers_kept"},
		{name: "containers_stopped", stopped: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			cluster := newExclusiveCluster(t, false, "node-1", "node-2")
			firstID, lostNode := cluster.startFirstInstance(t)

			if testCase.stopped {
				if stopError := lostNode.runtime.Stop(t.Context(), firstID); stopError != nil {
					t.Fatal(stopError)
				}
			}
			lostNode.down = true
			cluster.clockOffset += lossAdvance
			cluster.settle(t)
			cluster.recorder.assertNoOverlap(t)

			if containers := len(cluster.recorder.snapshot()); containers != 1 {
				t.Errorf("%d containers ran while the node was not confirmed lost, want only the first", containers)
			}

			lostNode.down = false
			if testCase.stopped {
				cluster.restartAgent(t, lostNode.runtime.nodeID) // the agent that stopped its containers comes back as a new process
			}
			cluster.settle(t)

			cluster.recorder.assertNoOverlap(t)
			cluster.assertOneRunsWithImage(t, exclusiveImage)
		})
	}
}

// TestUnreachableNodeKeepsExclusiveVolume: spec volume-attachment, "Unreachable, then back". The subcases
// that need M356's confirmation of a loss (local, returns_before_move, loss_confirmed) are added with it.
func TestUnreachableNodeKeepsExclusiveVolume(t *testing.T) {
	t.Run("returns", func(t *testing.T) {
		cluster := newExclusiveCluster(t, false, "node-1", "node-2")
		_, lostNode := cluster.startFirstInstance(t)
		recordBefore := snapshotVolumeRecord(t, cluster.store, attachRepairVolumeName)

		lostNode.down = true
		cluster.clockOffset += lossAdvance
		cluster.settle(t)

		assertVolumeRecordUnchanged(t, recordBefore, snapshotVolumeRecord(t, cluster.store, attachRepairVolumeName))
		facts, scanError := cluster.store.Scan(t.Context(), types.ScanObservedInstances)
		if scanError != nil {
			t.Fatal(scanError)
		}
		if !slices.ContainsFunc(facts, func(fact store.Fact) bool {
			return strings.HasSuffix(fact.Key, "/status-reason") && strings.Contains(string(fact.Value), lostNode.runtime.nodeID)
		}) {
			t.Error("no waiting instance's reason names the unreachable node")
		}
		lostNode.down = false
		cluster.step(t)
		cluster.recorder.assertNoOverlap(t)
	})
}
