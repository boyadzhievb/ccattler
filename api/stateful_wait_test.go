// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// TestManualGCKeepsStatefulInstanceOfUnreachableNode: spec stateful-identity, "Garbage collection is no way
// around", for cca gc instances (M356).
func TestManualGCKeepsStatefulInstanceOfUnreachableNode(t *testing.T) {
	for _, testCase := range []struct {
		name      string          // name of the case
		nodeState types.NodeState // nodeState is the state of the instance's node
		stateful  bool            // stateful says whether the service is declared stateful
		collected bool            // collected is whether the instance is deleted
	}{
		{name: "stateful_unreachable", nodeState: types.NodeUnreachable, stateful: true},
		{name: "stateful_alive", nodeState: types.NodeAlive, stateful: true, collected: true},
		{name: "stateless_unreachable", nodeState: types.NodeUnreachable, collected: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newManualGCFixture(t, map[string]string{"web-s1": "web"})
			facts := map[string]string{types.KeyObservedNodeState(fixtureNodeID): string(testCase.nodeState)}
			if testCase.stateful {
				facts[types.KeyEffectiveServiceStateful("web")] = "true"
			}
			putFacts(t, fixture.rawStore, facts)

			if got := slices.Contains(fixture.runManualGC(t), "web-s1"); got != testCase.collected {
				t.Errorf("collected = %v, want %v", got, testCase.collected)
			}
			_, placementError := fixture.rawStore.Get(context.Background(), types.KeyPlacementInstance("web-s1"))
			if (placementError != nil) != testCase.collected {
				t.Errorf("placement read error = %v", placementError)
			}
		})
	}
}

// TestUnreachableStatefulInstanceStatusReason: spec stateful-identity, "shown as failed with a reason that
// names the node" (M356).
func TestUnreachableStatefulInstanceStatusReason(t *testing.T) {
	fixture := newManualGCFixture(t, map[string]string{"web-0": "web"}, "web-0")
	factStore := fixture.rawStore
	putFacts(t, factStore, map[string]string{
		types.KeyEffectiveServiceStateful("web"):           "true",
		types.KeyObservedNodeState(fixtureNodeID):          string(types.NodeUnreachable),
		types.KeyDerivedInstanceNodeFailure("web-0"):       "true",
		types.KeyObservedInstanceStatusReason("web-0"):     "running",
		types.KeyDerivedInstanceControllerStopped("web-0"): "",
	})
	wantReason := "waiting for node " + fixtureNodeID + ", which is unreachable"

	snapshot, loadError := loadStatusFactSnapshot(context.Background(), factStore)
	if loadError != nil {
		t.Fatal(loadError)
	}
	instance, readError := types.ReadInstance(context.Background(), factStore, "web-0")
	if readError != nil {
		t.Fatal(readError)
	}
	shown := buildInstanceStatus(snapshot, *instance)
	if shown.State != string(types.InstanceFailed) || !strings.Contains(shown.StatusReason, wantReason) {
		t.Errorf("status shows %q: %q", shown.State, shown.StatusReason)
	}
	described, describeError := buildInstanceDescribe(context.Background(), factStore, types.NewEventLog(factStore, 10), "web-0")
	if describeError != nil || !strings.Contains(described.StatusReason, wantReason) {
		t.Errorf("describe instance: %v %+v", describeError, described)
	}
	for _, summary := range collectInstancesPlacedOnNode(context.Background(), factStore, fixtureNodeID) {
		if !strings.Contains(summary.StatusReason, wantReason) {
			t.Errorf("describe node shows %q", summary.StatusReason)
		}
	}

	putFacts(t, factStore, map[string]string{
		types.KeyObservedNodeState(fixtureNodeID):    string(types.NodeAlive),
		types.KeyDerivedInstanceNodeFailure("web-0"): "",
	})
	if reason, _ := instanceStatusReason(storeFactReader(context.Background(), factStore), *instance); reason != "running" {
		t.Errorf("after the node is back the reason is %q, want the recorded one", reason)
	}
}

// TestInstanceStatusNamesAwaitedNode: the status says in a field of its own which node an instance waits for
// (M356, finding N2).
func TestInstanceStatusNamesAwaitedNode(t *testing.T) {
	fixture := newManualGCFixture(t, map[string]string{"web-0": "web"}, "web-0")
	for _, testCase := range []struct {
		nodeState types.NodeState // nodeState is the state of the instance's node
		want      bool            // want is whether the field names the node
	}{{nodeState: types.NodeUnreachable, want: true}, {nodeState: types.NodeAlive}} {
		putFacts(t, fixture.rawStore, map[string]string{types.KeyEffectiveServiceStateful("web"): "true",
			types.KeyObservedNodeState(fixtureNodeID): string(testCase.nodeState)})
		snapshot, loadError := loadStatusFactSnapshot(context.Background(), fixture.rawStore)
		if loadError != nil {
			t.Fatal(loadError)
		}
		instance, readError := types.ReadInstance(context.Background(), fixture.rawStore, "web-0")
		if readError != nil {
			t.Fatal(readError)
		}
		encoded, encodeError := json.Marshal(buildInstanceStatus(snapshot, *instance))
		if encodeError != nil {
			t.Fatal(encodeError)
		}
		field := `"waiting_for_node":"` + fixtureNodeID + `"`
		if strings.Contains(string(encoded), field) != testCase.want {
			t.Errorf("node %s: %s", testCase.nodeState, encoded)
		}
	}
}

// factReadCounter counts the single-fact reads.
type factReadCounter struct {
	store.StateStore
	reads atomic.Int64 // reads counts the Get calls
}

// Get counts the read.
func (counter *factReadCounter) Get(ctx context.Context, key string) (*store.Fact, error) {
	counter.reads.Add(1)
	return counter.StateStore.Get(ctx, key)
}

// describeReads returns how many single facts cca describe service and node read with the instance count.
func describeReads(t *testing.T, instanceCount int) (int64, int64) {
	t.Helper()
	ctx := context.Background()
	memoryStore := store.NewMemoryStore()
	defer func() { _ = memoryStore.Close() }()
	facts := map[string]string{types.KeyDesiredService("web"): "", types.KeyDesiredServiceImage("web"): "web:1",
		types.KeyEffectiveServiceStateful("web"): "true", types.KeyObservedNodeState("node-1"): string(types.NodeUnreachable)}
	for index := range instanceCount {
		instanceID := "web-" + strconv.Itoa(index)
		facts[types.KeyObservedInstanceService(instanceID)] = "web"
		facts[types.KeyObservedInstanceState(instanceID)] = string(types.InstanceRunning)
		facts[types.KeyObservedInstanceOrdinal(instanceID)] = strconv.Itoa(index)
		facts[types.KeyObservedInstanceRestarts(instanceID)] = "1"
		facts[types.KeyObservedInstanceCreatedAt(instanceID)] = "2026-12-26T00:00:00Z"
		facts[types.KeyPlacementInstance(instanceID)] = "node-1"
	}
	putFacts(t, memoryStore, facts)
	if writeError := types.WriteNode(ctx, memoryStore, types.Node{ID: "node-1", State: types.NodeUnreachable}); writeError != nil {
		t.Fatal(writeError)
	}
	eventLog := types.NewEventLog(memoryStore, 10)

	serviceCounter := &factReadCounter{StateStore: memoryStore}
	service, serviceError := buildServiceDescribe(ctx, serviceCounter, eventLog, "web")
	nodeCounter := &factReadCounter{StateStore: memoryStore}
	node, nodeError := buildNodeDescribe(ctx, nodeCounter, eventLog, "node-1")
	if serviceError != nil || nodeError != nil {
		t.Fatal(serviceError, nodeError)
	}
	for _, summaries := range [][]DescribeInstanceSummary{service.Instances, node.Instances} {
		if len(summaries) != instanceCount || !strings.Contains(summaries[0].StatusReason, "waiting for node node-1") ||
			summaries[0].Restarts != "1" || summaries[0].CreatedAt == "" {
			t.Fatalf("summaries %+v", summaries)
		}
	}
	return serviceCounter.reads.Load(), nodeCounter.reads.Load()
}

// TestDescribeReadsPerInstance: describing a service or node reads no more facts one by one per instance than
// before M356, which read four (patterns finding P2).
func TestDescribeReadsPerInstance(t *testing.T) {
	const instanceCount, readsPerInstanceBeforeM356 = 20, 4
	serviceReads, nodeReads := describeReads(t, instanceCount)
	doubledServiceReads, doubledNodeReads := describeReads(t, 2*instanceCount)
	for name, difference := range map[string]int64{"service": doubledServiceReads - serviceReads, "node": doubledNodeReads - nodeReads} {
		if difference > instanceCount*readsPerInstanceBeforeM356 {
			t.Errorf("describe %s reads %d facts per instance, want at most %d",
				name, difference/instanceCount, readsPerInstanceBeforeM356)
		}
	}
}
