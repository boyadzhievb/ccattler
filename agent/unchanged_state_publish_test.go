// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/boyadzhievb/ccattler/network"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// unchangedPublishCycleCount is how many quiet agent cycles the M266 test runs.
const unchangedPublishCycleCount = 5

// recordedTransaction is one Transaction call a transactionCountingStore saw.
type recordedTransaction struct {
	compares []store.Compare // compares are the call's guards
	puts     []store.Op      // puts are the puts of its success branch
}

// transactionCountingStore records every Transaction call and its puts, so a
// test sees the writes etcd would get, unchanged puts included.
type transactionCountingStore struct {
	store.StateStore                       // StateStore serves every call
	mutex            sync.Mutex            // mutex guards transactions
	transactions     []recordedTransaction // transactions are the calls seen so far
}

// Transaction records the call, then delegates.
func (countingStore *transactionCountingStore) Transaction(ctx context.Context, compares []store.Compare, onSuccess []store.Op, onFailure []store.Op) (bool, error) {
	var puts []store.Op
	for _, operation := range onSuccess {
		if operation.Type == store.OpPut {
			puts = append(puts, operation)
		}
	}
	countingStore.mutex.Lock()
	countingStore.transactions = append(countingStore.transactions, recordedTransaction{compares: slices.Clone(compares), puts: puts})
	countingStore.mutex.Unlock()
	return countingStore.StateStore.Transaction(ctx, compares, onSuccess, onFailure)
}

// takeTransactions returns the calls recorded so far and forgets them.
func (countingStore *transactionCountingStore) takeTransactions() []recordedTransaction {
	countingStore.mutex.Lock()
	defer countingStore.mutex.Unlock()
	recorded := countingStore.transactions
	countingStore.transactions = nil
	return recorded
}

// publishTransactionsOf returns the state publishes among transactions: the
// calls that compare instanceID's state revision.
func publishTransactionsOf(transactions []recordedTransaction, instanceID string) []recordedTransaction {
	stateKey := types.KeyObservedInstanceState(instanceID)
	var publishes []recordedTransaction
	for _, transaction := range transactions {
		if slices.ContainsFunc(transaction.compares, func(compare store.Compare) bool { return compare.Key == stateKey }) {
			publishes = append(publishes, transaction)
		}
	}
	return publishes
}

// putsOfKey returns the puts of key in transactions.
func putsOfKey(transactions []recordedTransaction, key string) []store.Op {
	var keyPuts []store.Op
	for _, transaction := range transactions {
		for _, put := range transaction.puts {
			if put.Key == key {
				keyPuts = append(keyPuts, put)
			}
		}
	}
	return keyPuts
}

// setupSettledRunningInstance starts web-1's container on node-1, stores it
// running there with storedState, runs one agent cycle so every published
// fact is settled, and returns the store, the counting wrapper and the agent.
func setupSettledRunningInstance(t *testing.T, storedState types.InstanceState) (*store.MemoryStore, *transactionCountingStore, *Agent) {
	t.Helper()
	ctx := context.Background()
	memoryStore := store.NewMemoryStore()
	t.Cleanup(func() { memoryStore.Close() })
	simulatorRuntime := runtime.NewSimulatorRuntime()
	_ = simulatorRuntime.Start(ctx, runtime.Spec{ID: "web-1", ServiceName: "web", Image: "test-image:latest"})
	setupInstanceInStore(ctx, memoryStore, "web", "web-1", "node-1", "")
	_ = memoryStore.Delete(ctx, types.KeyObservedInstanceIP("web-1"))
	_, _ = memoryStore.Put(ctx, types.KeyObservedInstanceState("web-1"), []byte(types.InstanceRunning))
	_, _ = memoryStore.Put(ctx, types.KeyObservedInstanceNode("web-1"), []byte("node-1"))
	countingStore := &transactionCountingStore{StateStore: memoryStore}
	nodeAgent := New("node-1", countingStore, simulatorRuntime)
	nodeAgent.SetNetworkProvider(network.NewSimulatorNetworkProvider())
	if cycleError := nodeAgent.executeReconciliationCycle(ctx); cycleError != nil {
		t.Fatal(cycleError)
	}
	_, _ = memoryStore.Put(ctx, types.KeyObservedInstanceState("web-1"), []byte(storedState))
	countingStore.takeTransactions()
	return memoryStore, countingStore, nodeAgent
}

// TestAgentDoesNotRewriteUnchangedInstanceState: spec fact-store-writes, "The
// agent writes an instance's state and node only when they change" (M266 D1).
// Quiet cycles of a running instance put neither state nor node and send no
// publish; a changed state or IP is written alone, still guarded.
func TestAgentDoesNotRewriteUnchangedInstanceState(t *testing.T) {
	stateKey, nodeKey := types.KeyObservedInstanceState("web-1"), types.KeyObservedInstanceNode("web-1")
	t.Run("running instance, nothing changes", func(t *testing.T) {
		_, countingStore, nodeAgent := setupSettledRunningInstance(t, types.InstanceRunning)
		for range unchangedPublishCycleCount {
			if cycleError := nodeAgent.executeReconciliationCycle(context.Background()); cycleError != nil {
				t.Fatal(cycleError)
			}
		}
		transactions := countingStore.takeTransactions()
		if statePuts, nodePuts := putsOfKey(transactions, stateKey), putsOfKey(transactions, nodeKey); len(statePuts)+len(nodePuts) > 0 {
			t.Errorf("%d quiet cycles put the state %d times and the node %d times, want 0", unchangedPublishCycleCount, len(statePuts), len(nodePuts))
		}
		if publishes := publishTransactionsOf(transactions, "web-1"); len(publishes) > 0 {
			t.Errorf("%d quiet cycles sent %d publish transactions, want 0", unchangedPublishCycleCount, len(publishes))
		}
	})
	t.Run("changed state is written", func(t *testing.T) {
		memoryStore, countingStore, nodeAgent := setupSettledRunningInstance(t, types.InstanceStarting)
		if cycleError := nodeAgent.executeReconciliationCycle(context.Background()); cycleError != nil {
			t.Fatal(cycleError)
		}
		transactions := countingStore.takeTransactions()
		statePuts := putsOfKey(transactions, stateKey)
		if len(statePuts) != 1 || string(statePuts[0].Value) != string(types.InstanceRunning) {
			t.Errorf("state puts = %v, want one put of running", statePuts)
		}
		if nodePuts := putsOfKey(transactions, nodeKey); len(nodePuts) > 0 {
			t.Errorf("the node was put %d times, want 0 (it already names node-1)", len(nodePuts))
		}
		if storedState := readFactValue(context.Background(), memoryStore, stateKey); storedState != string(types.InstanceRunning) {
			t.Errorf("stored state = %q, want running", storedState)
		}
	})
	t.Run("only the changed fact is written", func(t *testing.T) {
		memoryStore, countingStore, nodeAgent := setupSettledRunningInstance(t, types.InstanceRunning)
		ipKey := types.KeyObservedInstanceIP("web-1")
		publishedIP := readFactValue(context.Background(), memoryStore, ipKey)
		_, _ = memoryStore.Put(context.Background(), ipKey, []byte("10.9.9.9"))
		if cycleError := nodeAgent.executeReconciliationCycle(context.Background()); cycleError != nil {
			t.Fatal(cycleError)
		}
		publishes := publishTransactionsOf(countingStore.takeTransactions(), "web-1")
		if len(publishes) != 1 {
			t.Fatalf("%d publish transactions, want 1", len(publishes))
		}
		if putKeys := changeKeys(publishes[0].puts); !slices.Equal(putKeys, []string{ipKey}) {
			t.Errorf("publish put %v, want only %s", putKeys, ipKey)
		}
		placementKey := types.KeyPlacementNodeInstance("node-1", "web-1")
		if !slices.ContainsFunc(publishes[0].compares, func(compare store.Compare) bool { return compare.Key == placementKey }) {
			t.Errorf("publish compares %v, want the placement guard on %s", publishes[0].compares, placementKey)
		}
		if storedIP := readFactValue(context.Background(), memoryStore, ipKey); storedIP != publishedIP {
			t.Errorf("stored IP = %q, want %q republished", storedIP, publishedIP)
		}
	})
}
