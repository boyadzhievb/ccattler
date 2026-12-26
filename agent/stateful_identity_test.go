// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// statefulInstanceID returns the ID of the service's instance with the ordinal.
func statefulInstanceID(ordinal string) string {
	return exclusiveService + "-" + ordinal
}

// newStatefulCluster returns a cluster of the nodes with a stateful service of the given size and no volume.
func newStatefulCluster(t *testing.T, replicas string, nodeIDs ...string) *exclusiveCluster {
	t.Helper()
	cluster := newReplicatedCluster(t, replicas, nodeIDs...)
	declareStateful(t, cluster)
	return cluster
}

// newReplicatedCluster returns a cluster of the nodes with a stateless service of the given size and no volume.
func newReplicatedCluster(t *testing.T, replicas string, nodeIDs ...string) *exclusiveCluster {
	t.Helper()
	cluster := &exclusiveCluster{store: store.NewMemoryStore(), recorder: &intervalRecorder{}, events: &ownershipEventLog{},
		nodes: make(map[string]*exclusiveNode), nodeIDs: nodeIDs}
	t.Cleanup(func() { _ = cluster.store.Close() })
	cluster.buildControllers()
	cluster.put(t, types.KeyDesiredServiceImage(exclusiveService), exclusiveImage)
	cluster.put(t, types.KeyDesiredServiceUpdateMinHealthyTime(exclusiveService), "0s")
	cluster.put(t, types.KeyEffectiveServiceInstances(exclusiveService), replicas)
	for _, nodeID := range nodeIDs {
		cluster.addNode(t, nodeID)
	}
	return cluster
}

// declareStateful stores the facts a stateful service has.
func declareStateful(t *testing.T, cluster *exclusiveCluster) {
	t.Helper()
	cluster.put(t, types.KeyDesiredServiceStateful(exclusiveService), "true")
	cluster.put(t, types.KeyEffectiveServiceStateful(exclusiveService), "true")
}

// instanceIDs returns the sorted IDs of every instance any observed, derived or placement fact names.
func instanceIDs(t *testing.T, cluster *exclusiveCluster) []string {
	t.Helper()
	found := make(map[string]bool)
	for _, prefix := range []string{types.ScanObservedInstances, types.ScanDerivedInstances, types.ScanPlacements} {
		facts, scanError := cluster.store.Scan(context.Background(), prefix)
		if scanError != nil {
			t.Fatal(scanError)
		}
		for _, fact := range facts {
			instanceID, _, _ := strings.Cut(strings.TrimPrefix(fact.Key, prefix), "/")
			found[instanceID] = true
		}
	}
	ids := make([]string, 0, len(found))
	for instanceID := range found {
		ids = append(ids, instanceID)
	}
	slices.Sort(ids)
	return ids
}

// instanceIdentity is what a test compares of an instance before and after.
type instanceIdentity struct {
	incarnation string // incarnation is derived/instance/{id}/incarnation.
	node        string // node is the placement.
	address     string // address is the observed IP.
	starts      int    // starts is how often the node's runtime was asked to start it.
}

// identityOf reads the instance's identity.
func identityOf(cluster *exclusiveCluster, instanceID string) instanceIdentity {
	identity := instanceIdentity{incarnation: cluster.value(types.KeyDerivedInstanceIncarnation(instanceID)),
		node: cluster.value(types.KeyPlacementInstance(instanceID)), address: cluster.value(types.KeyObservedInstanceIP(instanceID))}
	if node := cluster.nodes[identity.node]; node != nil {
		identity.starts = node.runtime.startCount(instanceID)
	}
	return identity
}

// assertRuns fails unless the instance's node has a running container of it.
func assertRuns(t *testing.T, cluster *exclusiveCluster, instanceID string) {
	t.Helper()
	node := cluster.nodes[cluster.value(types.KeyPlacementInstance(instanceID))]
	if node == nil {
		t.Errorf("%s is not placed", instanceID)
		return
	}
	status, statusError := node.runtime.Status(context.Background(), instanceID)
	if statusError != nil || !status.Running {
		t.Errorf("%s does not run on its node (%v)", instanceID, statusError)
	}
	if state := cluster.value(types.KeyObservedInstanceState(instanceID)); state != string(types.InstanceRunning) {
		t.Errorf("%s is recorded %q, want running", instanceID, state)
	}
}

// TestPermanentLossKeepsOrdinal: spec stateful-identity, "Every cause of a permanent failure" and
// "The lost instance had a random ID" (M356).
func TestPermanentLossKeepsOrdinal(t *testing.T) {
	lost := statefulInstanceID("1")
	for _, testCase := range []struct {
		name string // name of the cause
		key  string // key is the fact that says the instance is lost for good
		fact string // fact is its value
	}{
		{name: "failed", key: types.KeyObservedInstanceState(lost), fact: string(types.InstanceFailed)},
		{name: "startup_probe", key: types.KeyObservedInstanceProbeState(lost, types.ProbeStartup), fact: string(types.StartupProbeFailed)},
		{name: "liveness_probe", key: types.KeyObservedInstanceProbeState(lost, types.ProbeLiveness), fact: string(types.LivenessProbeUnhealthy)},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			cluster := newStatefulCluster(t, "3", "node-1", "node-2")
			cluster.settle(t)
			ids := []string{statefulInstanceID("0"), lost, statefulInstanceID("2")}
			before := make(map[string]instanceIdentity)
			for _, instanceID := range ids {
				assertRuns(t, cluster, instanceID)
				before[instanceID] = identityOf(cluster, instanceID)
			}

			cluster.put(t, testCase.key, testCase.fact)
			cluster.settle(t)

			if got := instanceIDs(t, cluster); !slices.Equal(got, ids) {
				t.Fatalf("instances are %v, want %v", got, ids)
			}
			for _, instanceID := range ids {
				assertRuns(t, cluster, instanceID)
				after := identityOf(cluster, instanceID)
				if instanceID != lost {
					if after != before[instanceID] {
						t.Errorf("%s changed from %+v to %+v", instanceID, before[instanceID], after)
					}
					continue
				}
				if after.node != before[instanceID].node || after.incarnation == before[instanceID].incarnation ||
					after.starts != before[instanceID].starts+1 {
					t.Errorf("%s went from %+v to %+v, want a new incarnation and one new container on its node",
						instanceID, before[instanceID], after)
				}
			}
		})
	}

	t.Run("random_id_becomes_ordinal", func(t *testing.T) {
		const randomID = "4b144f1e7f"
		cluster := newStatefulCluster(t, "1", "node-1", "node-2")
		cluster.put(t, types.KeyObservedInstance(randomID), "")
		cluster.put(t, types.KeyObservedInstanceService(randomID), exclusiveService)
		cluster.put(t, types.KeyObservedInstanceState(randomID), string(types.InstancePending))
		cluster.settle(t)
		assertRuns(t, cluster, randomID)

		cluster.put(t, types.KeyObservedInstanceState(randomID), string(types.InstanceFailed))
		cluster.settle(t)

		if got, want := instanceIDs(t, cluster), []string{randomID, statefulInstanceID("0")}; !slices.Equal(got, want) {
			t.Fatalf("instances are %v, want %v", got, want)
		}
		assertRuns(t, cluster, statefulInstanceID("0"))
		for nodeID, node := range cluster.nodes {
			if status, statusError := node.runtime.Status(context.Background(), randomID); statusError == nil && status.Running {
				t.Errorf("%s still runs on %s", randomID, nodeID)
			}
		}
	})
}

// TestExitedStatefulContainerIsNotReplaced: spec stateful-identity, "The process exits" (M356).
func TestExitedStatefulContainerIsNotReplaced(t *testing.T) {
	cluster := newStatefulCluster(t, "1", "node-1", "node-2")
	cluster.settle(t)
	instanceID := statefulInstanceID("0")
	before := identityOf(cluster, instanceID)
	node := cluster.nodes[before.node]
	node.nodeAgent.crashLoopBaseDelay = time.Nanosecond

	node.runtime.exit(instanceID)
	cluster.settle(t)

	after := identityOf(cluster, instanceID)
	assertRuns(t, cluster, instanceID)
	if after.incarnation != before.incarnation || after.node != before.node || after.starts != before.starts+1 {
		t.Errorf("went from %+v to %+v, want the same incarnation started once more", before, after)
	}
	if restarts := cluster.value(types.KeyObservedInstanceRestarts(instanceID)); restarts != "1" {
		t.Errorf("restarts = %q, want 1", restarts)
	}
	if got := instanceIDs(t, cluster); !slices.Equal(got, []string{instanceID}) {
		t.Errorf("instances are %v, want only %s", got, instanceID)
	}
}

// TestUnreachableNodeKeepsStatefulInstance: spec stateful-identity, "The machine returns", "The machine
// never returns" and "Garbage collection is no way around" (M356).
func TestUnreachableNodeKeepsStatefulInstance(t *testing.T) {
	instanceID := statefulInstanceID("0")
	for _, testCase := range []struct {
		name string                                             // name of what happens to the machine
		lose func(t *testing.T, node *exclusiveNode, id string) // lose is what happens as it goes silent
		// restarted means the machine comes back with a new agent process.
		restarted bool
	}{
		{name: "container_kept", lose: func(*testing.T, *exclusiveNode, string) {}},
		{name: "container_stopped", restarted: true, lose: func(t *testing.T, node *exclusiveNode, id string) {
			if stopError := node.runtime.Stop(t.Context(), id); stopError != nil {
				t.Fatal(stopError)
			}
		}},
		{name: "machine_restarted", restarted: true, lose: func(_ *testing.T, node *exclusiveNode, id string) {
			node.runtime.exit(id) // the container is left without a process
		}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			cluster := newExclusiveCluster(t, false, "node-1", "node-2")
			declareStateful(t, cluster)
			startedID, lostNode := cluster.startFirstInstance(t)
			if startedID != instanceID {
				t.Fatalf("setup: the first instance is %s", startedID)
			}
			before := identityOf(cluster, instanceID)

			testCase.lose(t, lostNode, instanceID)
			lostNode.down = true
			cluster.clockOffset += lossAdvance
			cluster.settle(t)
			assertWaitsFor(t, cluster, instanceID, before)

			lostNode.down = false
			if testCase.restarted {
				cluster.restartAgent(t, lostNode.runtime.nodeID)
				cluster.nodes[lostNode.runtime.nodeID].nodeAgent.crashLoopBaseDelay = time.Nanosecond
			}
			cluster.settle(t)

			cluster.recorder.assertNoOverlap(t)
			assertRuns(t, cluster, instanceID)
			after := identityOf(cluster, instanceID)
			if after.incarnation != before.incarnation || after.node != before.node {
				t.Errorf("came back as %+v, was %+v", after, before)
			}
			if got := instanceIDs(t, cluster); !slices.Equal(got, []string{instanceID}) {
				t.Errorf("instances are %v, want only %s", got, instanceID)
			}
		})
	}

	t.Run("never_returns", func(t *testing.T) {
		cluster := newExclusiveCluster(t, false, "node-1", "node-2")
		declareStateful(t, cluster)
		_, lostNode := cluster.startFirstInstance(t)
		before := identityOf(cluster, instanceID)
		lostNode.down = true
		for range 5 {
			cluster.clockOffset += lossAdvance
			cluster.settle(t)
		}
		assertWaitsFor(t, cluster, instanceID, before)
		cluster.recorder.assertNoOverlap(t)
	})

	// An instance that had already failed when its machine went silent gets no node_failure mark.
	t.Run("failed_before_the_loss", func(t *testing.T) {
		cluster := newStatefulCluster(t, "1", "node-1", "node-2")
		cluster.settle(t)
		before := identityOf(cluster, instanceID)
		cluster.nodes[before.node].down = true
		cluster.put(t, types.KeyObservedInstanceState(instanceID), string(types.InstanceFailed))
		cluster.clockOffset += lossAdvance
		cluster.settle(t)
		assertWaitsFor(t, cluster, instanceID, before)
	})

	t.Run("not_collected", func(t *testing.T) {
		cluster := newStatefulCluster(t, "2", "node-1", "node-2")
		collector := controllers.NewInstanceGCController()
		collector.RetentionPeriod = 0
		cluster.controllers = append(cluster.controllers, collector)
		cluster.settle(t)
		second := statefulInstanceID("1")
		before := identityOf(cluster, second)
		cluster.nodes[before.node].down = true
		cluster.clockOffset += lossAdvance
		cluster.settle(t)

		cluster.put(t, types.KeyEffectiveServiceInstances(exclusiveService), "1")
		cluster.settle(t)
		if node := cluster.value(types.KeyPlacementInstance(second)); node != before.node {
			t.Fatalf("after the scale-down %s is placed on %q, want %q", second, node, before.node)
		}
		cluster.put(t, types.KeyEffectiveServiceInstances(exclusiveService), "2")
		cluster.settle(t)
		for nodeID, node := range cluster.nodes {
			if nodeID != before.node && node.runtime.startCount(second) > 0 {
				t.Errorf("%s was started on %s while %s may still run it", second, nodeID, before.node)
			}
		}
		if node := cluster.value(types.KeyPlacementInstance(second)); node != before.node {
			t.Errorf("%s is placed on %q, want %q", second, node, before.node)
		}
	})
}

// assertWaitsFor fails unless the instance keeps its incarnation and placement, has no other container and no
// other instance of the service exists, while it is marked as failed with its node.
func assertWaitsFor(t *testing.T, cluster *exclusiveCluster, instanceID string, before instanceIdentity) {
	t.Helper()
	after := identityOf(cluster, instanceID)
	if after.incarnation != before.incarnation || after.node != before.node {
		t.Errorf("while its node is unreachable %s went from %+v to %+v", instanceID, before, after)
	}
	if got := instanceIDs(t, cluster); !slices.Equal(got, []string{instanceID}) {
		t.Errorf("instances are %v, want only %s", got, instanceID)
	}
	for nodeID, node := range cluster.nodes {
		if nodeID != before.node && node.runtime.startCount(instanceID) > 0 {
			t.Errorf("%s was started on %s", instanceID, nodeID)
		}
	}
	if stopped := cluster.value(types.KeyDerivedInstanceControllerStopped(instanceID)); stopped != "" {
		t.Errorf("%s is marked controller_stopped while it waits", instanceID)
	}
}
