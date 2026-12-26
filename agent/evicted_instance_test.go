// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// evicted_instance_test.go checks what the agent writes for an evicted instance without a container (M368 D7).
package agent

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// evictedID is the instance of the D7 tests and evictedNode its node.
const (
	evictedID   = "web-1"
	evictedNode = "node-1"
)

// evictedStore returns a store with the instance placed on the node, marked, and in the state.
func evictedStore(t *testing.T, state types.InstanceState) *store.MemoryStore {
	t.Helper()
	factStore := store.NewMemoryStore()
	t.Cleanup(func() { _ = factStore.Close() })
	for key, value := range map[string]string{
		types.KeyPlacementNodeInstance(evictedNode, evictedID): "",
		types.KeyPlacementInstance(evictedID):                  evictedNode,
		types.KeyObservedInstanceService(evictedID):            "web",
		types.KeyObservedInstanceState(evictedID):              string(state),
		types.KeyDerivedNodeDrainEvict(evictedNode, evictedID): "true",
		types.KeyDesiredServiceImage("web"):                    "web:1",
	} {
		if _, putError := factStore.Put(context.Background(), key, []byte(value)); putError != nil {
			t.Fatal(putError)
		}
	}
	return factStore
}

// recreatingStore re-creates the instance right after the agent has read its eviction mark.
type recreatingStore struct {
	store.StateStore
}

// Get reads, then gives the instance its next incarnation.
func (recreating recreatingStore) Get(ctx context.Context, key string) (*store.Fact, error) {
	fact, readError := recreating.StateStore.Get(ctx, key)
	if key == types.KeyDerivedNodeDrainEvict(evictedNode, evictedID) {
		if _, putError := recreating.Put(ctx, types.KeyDerivedInstanceIncarnation(evictedID), []byte("2")); putError != nil {
			return nil, putError
		}
	}
	return fact, readError
}

// TestEvictedBeforeStartIsReplaced: spec node-drain, "Evicted before its container existed" (M368 D7).
func TestEvictedBeforeStartIsReplaced(t *testing.T) {
	for _, state := range []types.InstanceState{types.InstancePending, types.InstancePulling,
		types.InstanceImagePullBackoff, types.InstanceWaitingForSecrets} {
		t.Run("stateless_"+string(state), func(t *testing.T) {
			factStore := evictedStore(t, state)
			runtime := newOwnershipRuntime(&ownershipEventLog{})

			runVolumeGateCycles(t, New(evictedNode, factStore, runtime), 1)

			if got := readFactValue(context.Background(), factStore, types.KeyObservedInstanceState(evictedID)); got != string(types.InstanceStopped) {
				t.Errorf("state = %q, want stopped", got)
			}
			if starts := runtime.startCount(evictedID); starts != 0 {
				t.Errorf("started %d times", starts)
			}
		})
	}

	for name, arrange := range map[string]func(t *testing.T, factStore *store.MemoryStore, node *intervalRuntime) store.StateStore{
		"stateful_stays_pending": func(t *testing.T, factStore *store.MemoryStore, _ *intervalRuntime) store.StateStore {
			_, _ = factStore.Put(context.Background(), types.KeyEffectiveServiceStateful("web"), []byte("true"))
			return factStore
		},
		"stateful_unreadable": func(_ *testing.T, factStore *store.MemoryStore, _ *intervalRuntime) store.StateStore {
			return oneKeyUnreadableStore{StateStore: factStore, key: types.KeyEffectiveServiceStateful("web")}
		},
		"state_unreadable": func(_ *testing.T, factStore *store.MemoryStore, _ *intervalRuntime) store.StateStore {
			return oneKeyUnreadableStore{StateStore: factStore, key: types.KeyObservedInstanceState(evictedID)}
		},
		"container_state_unreadable": func(t *testing.T, factStore *store.MemoryStore, node *intervalRuntime) store.StateStore {
			startContainerFor(t, node, evictedID)
			node.setStateUnknown(evictedID)
			node.failStopOf(evictedID, errStopRefused)
			return factStore
		},
		"recreated_meanwhile": func(_ *testing.T, factStore *store.MemoryStore, _ *intervalRuntime) store.StateStore {
			return recreatingStore{StateStore: factStore}
		},
	} {
		t.Run(name, func(t *testing.T) {
			factStore := evictedStore(t, types.InstancePending)
			node := newIntervalRuntime(evictedNode, &intervalRecorder{}, &ownershipEventLog{})
			agentStore := arrange(t, factStore, node)

			runVolumeGateCycles(t, New(evictedNode, agentStore, node), 1)

			if got := readFactValue(context.Background(), factStore, types.KeyObservedInstanceState(evictedID)); got != string(types.InstancePending) {
				t.Errorf("state = %q, want pending", got)
			}
		})
	}

	t.Run("replaced_on_another_node", func(t *testing.T) {
		cluster := newReplicatedCluster(t, "1", "node-1", "node-2")
		addDrainController(cluster)
		cluster.outpaceAgents(t) // created and placed, no agent has run
		instanceID := instanceIDs(t, cluster)[0]
		drained := cluster.value(types.KeyPlacementInstance(instanceID))

		drainNode(t, cluster, drained)

		if state := cluster.value(types.KeyObservedInstanceState(instanceID)); state != string(types.InstanceStopped) {
			t.Errorf("the evicted instance is %q, want stopped", state)
		}
		if running := runningContainers(t, cluster); running != 1 {
			t.Fatalf("%d containers run, want the replacement", running)
		}
		if statuses, _ := cluster.nodes[drained].runtime.List(t.Context()); len(statuses) != 0 {
			t.Errorf("%s has containers %v", drained, statuses)
		}
	})
}

// startContainerFor starts a container of the instance in the node's runtime.
func startContainerFor(t *testing.T, node *intervalRuntime, instanceID string) {
	t.Helper()
	(&exclusiveNode{runtime: node}).startContainerDirectly(t, instanceID, t.TempDir())
}

// stoppedWriteFailingStore fails every transaction that writes an instance stopped, while failing is set.
type stoppedWriteFailingStore struct {
	store.StateStore
	failing bool // failing makes those transactions return an error.
}

// Transaction refuses the stopped write while failing.
func (failingStore *stoppedWriteFailingStore) Transaction(ctx context.Context, compares []store.Compare,
	success []store.Op, failure []store.Op) (bool, error) {
	if failingStore.failing && slices.ContainsFunc(success, func(operation store.Op) bool {
		return string(operation.Value) == string(types.InstanceStopped)
	}) {
		return false, errors.New("the store does not answer")
	}
	return failingStore.StateStore.Transaction(ctx, compares, success, failure)
}

// TestUnwrittenStopAfterRemovalIsRepaired: a stateful instance whose container the eviction removed but whose
// "stopped" was never written runs again after its node is enabled (M368 D8).
func TestUnwrittenStopAfterRemovalIsRepaired(t *testing.T) {
	for name, agentRestarts := range map[string]bool{"write_fails": false, "agent_restarted_in_between": true} {
		t.Run(name, func(t *testing.T) {
			cluster := newStatefulCluster(t, "1", "node-1", "node-2")
			addDrainController(cluster)
			cluster.settle(t)
			instanceID := statefulInstanceID("0")
			nodeID := cluster.value(types.KeyPlacementInstance(instanceID))
			node := cluster.nodes[nodeID]
			failingStore := &stoppedWriteFailingStore{StateStore: cluster.store, failing: true}
			node.nodeAgent = New(nodeID, failingStore, node.runtime)
			node.nodeAgent.stopRetryBaseDelay = 0

			drainNode(t, cluster, nodeID)

			assertStopped(t, cluster, instanceID)
			if state := cluster.value(types.KeyObservedInstanceState(instanceID)); state != string(types.InstanceRunning) {
				t.Fatalf("setup: the removed instance is %q, want running", state)
			}
			if agentRestarts {
				cluster.restartAgent(t, nodeID)
			} else {
				failingStore.failing = false
			}

			enableNode(t, cluster, nodeID)

			assertNoDrainFacts(t, cluster, nodeID)
			assertRuns(t, cluster, instanceID)
		})
	}
}
