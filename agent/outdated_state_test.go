// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// outdated_state_test.go checks what an agent corrects before it starts anything, and drains over an agent
// restart (M379 D5, D6).
package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// removeContainers removes the containers behind the agent's back, as a power loss does.
func removeContainers(t *testing.T, node *exclusiveNode, ids []string) {
	t.Helper()
	for _, instanceID := range ids {
		if stopError := node.runtime.SimulatorRuntime.Stop(t.Context(), instanceID); stopError != nil {
			t.Fatal(stopError)
		}
	}
}

// startHookRuntime calls a hook before every init step and container start.
type startHookRuntime struct {
	*intervalRuntime
	hook func(step string) // hook is told what is about to run.
}

// Start tells the hook, then starts.
func (hooked startHookRuntime) Start(ctx context.Context, spec runtime.Spec) error {
	hooked.hook("start " + spec.ID)
	return hooked.intervalRuntime.Start(ctx, spec)
}

// ExecInit tells the hook, then runs the init step.
func (hooked startHookRuntime) ExecInit(ctx context.Context, image string, spec runtime.ExecSpec) error {
	hooked.hook("init")
	return hooked.intervalRuntime.ExecInit(ctx, image, spec)
}

// TestInstancesWithoutContainerArePendingBeforeAnyStart: spec service-traffic, "Another instance's init step
// runs": every instance without a container is pending and without endpoint before the first step begins.
func TestInstancesWithoutContainerArePendingBeforeAnyStart(t *testing.T) {
	cluster := restartCluster(t, "4", false, true)
	node, ids := cluster.nodes["node-1"], instancesOn(t, cluster, "node-1")
	withInit := ids[0]
	cluster.put(t, types.KeyDesiredServiceImage("web"), "web:1")
	cluster.put(t, types.KeyDesiredServiceInitStep("web", 0), "")
	cluster.put(t, types.KeyDesiredServiceInitStepExec("web", 0), "migrate")
	cluster.put(t, types.KeyObservedInstanceService(withInit), "web")
	removeContainers(t, node, ids)
	node = cluster.restartAgent(t, "node-1")
	var steps, written []string
	node.nodeAgent.store = writeRecordingStore{StateStore: cluster.store, written: &written}
	node.nodeAgent.runtime = startHookRuntime{intervalRuntime: node.runtime, hook: func(step string) {
		if steps = append(steps, step); len(steps) > 1 {
			return
		}
		for _, instanceID := range ids { // the one being started may already say "starting"
			state := cluster.value(types.KeyObservedInstanceState(instanceID))
			reason := types.KeyObservedInstanceStatusReason(instanceID) + "=" + wantStartReason
			if state != string(types.InstancePending) || !slices.Contains(written, reason) {
				t.Errorf("%s: %s is %q, recorded %v, want pending with %q", step, instanceID, state, written, wantStartReason)
			}
		}
		cluster.publishNetwork(t)
		if left := endpointedOf(cluster.store, ids); len(left) != 0 {
			t.Errorf("%s: %v still have an endpoint", step, left)
		}
	}}

	runVolumeGateCycles(t, node.nodeAgent, 1)

	if !slices.Contains(steps, "init") {
		t.Fatalf("setup: the init step of %s did not run: %v", withInit, steps)
	}
	for _, instanceID := range ids {
		if state := cluster.value(types.KeyObservedInstanceState(instanceID)); state != "running" {
			t.Errorf("%s is %q after its start, want running", instanceID, state)
		}
	}
}

// recordedWrites guards writeRecordingStore.written: a first pass records instances concurrently.
var recordedWrites sync.Mutex

// writeRecordingStore records every committed state and status reason of an instance.
type writeRecordingStore struct {
	store.StateStore
	written *[]string // written collects "key=value" of those puts.
}

// Transaction commits and records the puts.
func (recording writeRecordingStore) Transaction(ctx context.Context, compares []store.Compare, onSuccess []store.Op, onFailure []store.Op) (bool, error) {
	swapped, transactionError := recording.StateStore.Transaction(ctx, compares, onSuccess, onFailure)
	recordedWrites.Lock()
	defer recordedWrites.Unlock()
	for _, change := range onSuccess {
		if swapped && change.Type == store.OpPut && (strings.HasSuffix(change.Key, "/state") || strings.HasSuffix(change.Key, "/status-reason")) {
			*recording.written = append(*recording.written, change.Key+"="+string(change.Value))
		}
	}
	return swapped, transactionError
}

// pendingStates returns the recorded writes of a pending state.
func pendingStates(written []string) []string {
	var found []string
	for _, write := range written {
		if strings.HasSuffix(write, "/state=pending") {
			found = append(found, write)
		}
	}
	return found
}

// TestAdoptedContainersStayInService: spec service-traffic, "Killed agent": the next agent changes no state.
func TestAdoptedContainersStayInService(t *testing.T) {
	cluster := restartCluster(t, "4", false, true)
	ids := instancesOn(t, cluster, "node-1")
	node := cluster.restartAgent(t, "node-1")
	var written []string
	node.nodeAgent.store = writeRecordingStore{StateStore: cluster.store, written: &written}

	runVolumeGateCycles(t, node.nodeAgent, 2)
	cluster.publishNetwork(t)

	if len(written) != 0 {
		t.Errorf("states or reasons were written: %v", written)
	}
	if got := endpointedOf(cluster.store, ids); len(got) != len(ids) {
		t.Errorf("endpoints of %v, want all of %v", got, ids)
	}
}

// TestAdoptedContainerDropsTheRestartReason: an agent killed during its wait leaves running containers pending;
// the next one records them running and no longer says that it is stopping.
func TestAdoptedContainerDropsTheRestartReason(t *testing.T) {
	cluster := restartCluster(t, "2", false, false)
	instanceID := instancesOn(t, cluster, "node-1")[0]
	cluster.put(t, types.KeyObservedInstanceState(instanceID), string(types.InstancePending))
	cluster.put(t, types.KeyObservedInstanceStatusReason(instanceID), wantStoppingReason)
	node := cluster.restartAgent(t, "node-1")

	runVolumeGateCycles(t, node.nodeAgent, 1)

	state := cluster.value(types.KeyObservedInstanceState(instanceID))
	if reason := cluster.value(types.KeyObservedInstanceStatusReason(instanceID)); state != "running" || reason != "running" {
		t.Errorf("%q with reason %q, want running, running", state, reason)
	}
}

// unreadableListRuntime answers List with an error or with a changed status.
type unreadableListRuntime struct {
	*intervalRuntime
	listError error                        // listError, when set, is what List returns.
	change    func(status *runtime.Status) // change alters every listed status.
}

// List fails or changes the statuses.
func (unreadable unreadableListRuntime) List(ctx context.Context) ([]runtime.Status, error) {
	if unreadable.listError != nil {
		return nil, unreadable.listError
	}
	statuses, listError := unreadable.intervalRuntime.List(ctx)
	for index := range statuses {
		unreadable.change(&statuses[index])
	}
	return statuses, listError
}

// TestUnreadableContainersChangeNoState: spec service-traffic, "Containers cannot be read", and the
// containers that exist without running (M374).
func TestUnreadableContainersChangeNoState(t *testing.T) {
	for name, testCase := range map[string]struct {
		listError error                        // listError is what the runtime's list returns.
		change    func(status *runtime.Status) // change alters the listed containers.
	}{
		"runtime_does_not_answer": {listError: errors.New("runtime does not answer")},
		"state_unknown":           {change: func(status *runtime.Status) { status.Running, status.StateUnknown = false, true }},
		"leftover":                {change: func(status *runtime.Status) { status.Running, status.Leftover = false, true }},
		"waiting_or_paused":       {change: func(status *runtime.Status) { status.Running, status.Unended = false, true }},
	} {
		t.Run(name, func(t *testing.T) {
			cluster := restartCluster(t, "2", false, false)
			node := cluster.restartAgent(t, "node-1")
			var written []string
			node.nodeAgent.store = writeRecordingStore{StateStore: cluster.store, written: &written}
			node.nodeAgent.runtime = unreadableListRuntime{intervalRuntime: node.runtime,
				listError: testCase.listError, change: testCase.change}

			_ = node.nodeAgent.executeReconciliationCycle(context.Background())

			if recorded := pendingStates(written); len(recorded) != 0 {
				t.Errorf("recorded %v", recorded)
			}
		})
	}
}

// TestEndedContainerIsPendingInFirstCycleOnly: after a reboot the first cycle records an ended container, also
// when an earlier first cycle failed; later an ended container belongs to the back-off and a missing one is named.
func TestEndedContainerIsPendingInFirstCycleOnly(t *testing.T) {
	cluster := restartCluster(t, "4", false, false)
	ids := instancesOn(t, cluster, "node-1")
	exited, gone := ids[0], ids[1]
	node := cluster.restartAgent(t, "node-1")
	node.runtime.exit(exited)
	var written []string
	node.nodeAgent.store = writeRecordingStore{StateStore: cluster.store, written: &written}
	node.nodeAgent.runtime = unreadableListRuntime{intervalRuntime: node.runtime, listError: errors.New("not yet")}
	if cycleError := node.nodeAgent.executeReconciliationCycle(context.Background()); cycleError == nil {
		t.Fatal("setup: the cycle did not fail")
	}
	node.nodeAgent.runtime = node.runtime

	runVolumeGateCycles(t, node.nodeAgent, 1)

	wantFirst := []string{types.KeyObservedInstanceState(exited) + "=pending",
		types.KeyObservedInstanceStatusReason(exited) + "=" + wantStartReason}
	for _, want := range wantFirst {
		if !slices.Contains(written, want) {
			t.Errorf("first cycle: %v lacks %s", written, want)
		}
	}

	written = nil
	node.runtime.exit(exited)
	removeContainers(t, node, []string{gone})
	runVolumeGateCycles(t, node.nodeAgent, 1)

	if got := pendingStates(written); !slices.Equal(got, []string{types.KeyObservedInstanceState(gone) + "=pending"}) {
		t.Errorf("later cycle: pending written as %v, want only for the missing container of %s", got, gone)
	}
	if want := types.KeyObservedInstanceStatusReason(gone) + "=" + wantMissingReason; !slices.Contains(written, want) {
		t.Errorf("later cycle: %v lacks %s", written, want)
	}
}

// meanwhileStore makes a change right before the agent's first write of a pending state.
type meanwhileStore struct {
	store.StateStore
	change func() // change is what another component does.
	done   *bool  // done is set once change has run.
}

// Transaction runs change before the first write of a pending state.
func (meanwhile meanwhileStore) Transaction(ctx context.Context, compares []store.Compare, onSuccess []store.Op, onFailure []store.Op) (bool, error) {
	for _, operation := range onSuccess {
		if !*meanwhile.done && string(operation.Value) == string(types.InstancePending) {
			*meanwhile.done = true
			meanwhile.change()
		}
	}
	return meanwhile.StateStore.Transaction(ctx, compares, onSuccess, onFailure)
}

// TestOutdatedCorrectionIsRefused: spec service-traffic, "Moved or stopped meanwhile".
func TestOutdatedCorrectionIsRefused(t *testing.T) {
	changes := map[string]struct {
		change func(t *testing.T, cluster *exclusiveCluster, instanceID string) // change happens before the write.
		want   types.InstanceState                                              // want is the newer state.
	}{
		"moved": {want: types.InstanceRunning, change: func(t *testing.T, cluster *exclusiveCluster, instanceID string) {
			if deleteError := types.DeletePlacement(t.Context(), cluster.store, "node-1", instanceID); deleteError != nil {
				t.Fatal(deleteError)
			}
			moved := types.Placement{InstanceID: instanceID, NodeID: "node-2"}
			if _, writeError := types.WritePlacement(t.Context(), cluster.store, moved); writeError != nil {
				t.Fatal(writeError)
			}
		}},
		"stopped": {want: types.InstanceStopped, change: func(t *testing.T, cluster *exclusiveCluster, instanceID string) {
			cluster.put(t, types.KeyObservedInstanceState(instanceID), string(types.InstanceStopped))
		}},
	}
	for changeName, testCase := range changes {
		for _, moment := range []string{"stopping", "starting"} {
			t.Run(changeName+"_while_"+moment, func(t *testing.T) {
				cluster := newReplicatedCluster(t, "1", "node-1", "node-2")
				cluster.nodes["node-2"].down = true
				cluster.settle(t)
				instanceID := instanceIDs(t, cluster)[0]
				node := cluster.nodes["node-1"]
				if moment == "starting" {
					removeContainers(t, node, []string{instanceID})
					node = cluster.restartAgent(t, "node-1")
				}
				done := false
				node.nodeAgent.store = meanwhileStore{StateStore: cluster.store, done: &done,
					change: func() { testCase.change(t, cluster, instanceID) }}

				if moment == "starting" {
					runVolumeGateCycles(t, node.nodeAgent, 1)
				} else {
					node.nodeAgent.StopAllWorkloads(context.Background())
				}

				if !done {
					t.Fatal("the agent did not try to record the instance as pending")
				}
				if got := cluster.value(types.KeyObservedInstanceState(instanceID)); got != string(testCase.want) {
					t.Errorf("state = %q, want %q", got, testCase.want)
				}
			})
		}
	}
}

// drainedDuringRestart stops the node's agent, drains the node and starts the next agent for one cycle.
func drainedDuringRestart(t *testing.T, cluster *exclusiveCluster, nodeID string, instanceID string) *exclusiveNode {
	t.Helper()
	stopNode(t, cluster, nodeID)
	drainNode(t, cluster, nodeID)
	if got := cluster.value(types.KeyObservedInstanceState(instanceID)); got != string(types.InstancePending) {
		t.Errorf("while the agent is down the instance is %q, want pending", got)
	}
	node := startNode(t, cluster, nodeID)
	runVolumeGateCycles(t, node.nodeAgent, 1)
	return node
}

// TestDrainDuringAgentRestartGoesOn: spec node-drain, "An agent restart does not hold up a drain".
func TestDrainDuringAgentRestartGoesOn(t *testing.T) {
	t.Run("stateful", func(t *testing.T) {
		cluster := newStatefulCluster(t, "1", "node-1", "node-2")
		addDrainController(cluster)
		cluster.settle(t)
		instanceID := instanceIDs(t, cluster)[0]
		nodeID := cluster.value(types.KeyPlacementInstance(instanceID))
		starts := cluster.nodes[nodeID].runtime.startCount(instanceID)

		node := drainedDuringRestart(t, cluster, nodeID, instanceID)

		if got := cluster.value(types.KeyObservedInstanceState(instanceID)); got != string(types.InstanceStopped) {
			t.Errorf("state = %q, want stopped", got)
		}
		cluster.settle(t)
		if got := node.runtime.startCount(instanceID); got != starts {
			t.Errorf("started %d times on the drained node, want %d", got, starts)
		}
	})

	t.Run("never_started", func(t *testing.T) {
		cluster := newStatefulCluster(t, "1", "node-1", "node-2")
		addDrainController(cluster)
		cluster.outpaceAgents(t) // created and placed, no agent has run
		instanceID := instanceIDs(t, cluster)[0]
		nodeID := cluster.value(types.KeyPlacementInstance(instanceID))
		drainOnly(t, cluster, nodeID)
		cluster.reconcileControllers(t)
		node := cluster.restartAgent(t, nodeID)

		runVolumeGateCycles(t, node.nodeAgent, 2)

		if got := cluster.value(types.KeyObservedInstanceState(instanceID)); got != string(types.InstancePending) {
			t.Errorf("state = %q, want pending", got)
		}
		if cluster.value(types.KeyDerivedNodeDrainEvict(nodeID, instanceID)) == "" {
			t.Error("setup: the instance is not evicted")
		}
	})

	t.Run("job", func(t *testing.T) {
		cluster, jobName := jobCluster(t, declareJob)
		cluster.settle(t)
		instanceID := jobName + "-0"
		nodeID := cluster.value(types.KeyPlacementInstance(instanceID))
		// The harness has no job image for the agent: the facts of a job that runs are written here.
		cluster.nodes[nodeID].startContainerDirectly(t, instanceID, "/mnt/scratch")
		cluster.put(t, types.KeyObservedInstanceState(instanceID), string(types.InstanceRunning))
		cluster.put(t, types.KeyObservedInstanceStartedAt(instanceID), "2026-01-01T00:00:00Z")

		drainedDuringRestart(t, cluster, nodeID, instanceID)
		cluster.settle(t)

		if got := cluster.value(types.KeyObservedInstanceState(instanceID)); got != string(types.InstancePending) {
			t.Errorf("state = %q, want pending", got)
		}
		if got := cluster.value(types.KeyDerivedJobStatus(jobName)); got == "complete" {
			t.Errorf("the job is %q", got)
		}
	})
}

// readTallyStore counts the reads of single keys and can fail some of them.
type readTallyStore struct {
	store.StateStore
	mutex *sync.Mutex           // mutex guards reads.
	reads map[string]int        // reads counts the Get calls per key.
	fails func(key string) bool // fails says which reads fail.
}

// Get counts the read and fails it when fails says so.
func (tally readTallyStore) Get(ctx context.Context, key string) (*store.Fact, error) {
	tally.mutex.Lock()
	tally.reads[key]++
	tally.mutex.Unlock()
	if tally.fails != nil && tally.fails(key) {
		return nil, errors.New("read failed")
	}
	return tally.StateStore.Get(ctx, key)
}

// placedWithoutContainer returns an agent with count instances placed on it in the state, none of which has a
// container or an image to start one from, and the store that tallies its reads.
func placedWithoutContainer(t *testing.T, count int, state types.InstanceState) (*Agent, readTallyStore) {
	t.Helper()
	memory := store.NewMemoryStore()
	t.Cleanup(func() { _ = memory.Close() })
	for index := range count {
		instanceID := fmt.Sprintf("web-%03d", index)
		for key, value := range map[string]string{
			types.KeyPlacementNodeInstance("node-1", instanceID): instanceID,
			types.KeyObservedInstanceState(instanceID):           string(state),
			types.KeyObservedInstanceService(instanceID):         "web",
		} {
			if _, putError := memory.Put(t.Context(), key, []byte(value)); putError != nil {
				t.Fatal(putError)
			}
		}
	}
	tally := readTallyStore{StateStore: memory, mutex: &sync.Mutex{}, reads: map[string]int{}}
	return New("node-1", tally, runtime.NewSimulatorRuntime()), tally
}

// TestRecordingAddsNoReadForASettledState: a whole cycle reads the state of a stopped or pending instance
// without a container in the placement scan, and recording reads nothing for it.
func TestRecordingAddsNoReadForASettledState(t *testing.T) {
	for state, wantStateReads := range map[types.InstanceState]int{types.InstanceStopped: 1, types.InstancePending: 1} {
		t.Run(string(state), func(t *testing.T) {
			const count = 100
			nodeAgent, tally := placedWithoutContainer(t, count, state)

			runVolumeGateCycles(t, nodeAgent, 1)

			var stateReads, incarnationReads, placementReads int
			for index := range count {
				instanceID := fmt.Sprintf("web-%03d", index)
				stateReads += tally.reads[types.KeyObservedInstanceState(instanceID)]
				incarnationReads += tally.reads[types.KeyDerivedInstanceIncarnation(instanceID)]
				placementReads += tally.reads[types.KeyPlacementNodeInstance("node-1", instanceID)]
			}
			if stateReads != count*wantStateReads || incarnationReads != count || placementReads != 0 {
				t.Errorf("reads of state, incarnation, placement = %d, %d, %d, want %d, %d, 0",
					stateReads, incarnationReads, placementReads, count*wantStateReads, count)
			}
		})
	}
}

// TestUnreadStateIsRecordedLater: an instance whose state cannot be read is queued, so the first pass is not
// complete, and the next cycle records it.
func TestUnreadStateIsRecordedLater(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		nodeAgent, tally := placedWithoutContainer(t, 1, types.InstanceRunning)
		stateKey := types.KeyObservedInstanceState("web-000")
		failing := tally
		failing.fails = func(key string) bool { return key == stateKey }
		nodeAgent.store = failing

		runVolumeGateCycles(t, nodeAgent, 1)

		if nodeAgent.containerlessRecorded {
			t.Error("the first pass is complete although the state could not be read")
		}
		nodeAgent.store = tally
		runVolumeGateCycles(t, nodeAgent, 1)
		if got := readFactValue(t.Context(), tally.StateStore, stateKey); got != string(types.InstancePending) {
			t.Errorf("state = %q, want pending", got)
		}
	})
}

// TestUnreadIncarnationKeepsFirstPassOpen: spec service-traffic: an instance recorded running with an ended
// container, whose incarnation cannot be read after an agent start, is pending before anything starts it.
func TestUnreadIncarnationKeepsFirstPassOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := restartCluster(t, "4", false, false)
		exited := instancesOn(t, cluster, "node-1")[0]
		node := cluster.restartAgent(t, "node-1")
		node.runtime.exit(exited)
		incarnationKey := types.KeyDerivedInstanceIncarnation(exited)
		broken := true // for the whole first cycle, its retries included
		tally := readTallyStore{StateStore: cluster.store, mutex: &sync.Mutex{}, reads: map[string]int{},
			fails: func(key string) bool { return broken && key == incarnationKey }}
		var written []string
		node.nodeAgent.store = writeRecordingStore{StateStore: tally, written: &written}
		node.nodeAgent.instanceFacts.factStore = node.nodeAgent.store
		stateRecord := types.KeyObservedInstanceState(exited) + "=pending"
		reasonRecord := types.KeyObservedInstanceStatusReason(exited) + "=" + wantStartReason
		starts := 0
		node.nodeAgent.runtime = startHookRuntime{intervalRuntime: node.runtime, hook: func(step string) {
			if step != "start "+exited {
				return
			}
			starts++
			if !slices.Contains(written, stateRecord) || !slices.Contains(written, reasonRecord) {
				t.Errorf("%s: recorded %v, want pending with %q first", step, written, wantStartReason)
			}
		}}

		runVolumeGateCycles(t, node.nodeAgent, 1)

		if node.nodeAgent.containerlessRecorded || starts != 0 || slices.Contains(written, stateRecord) {
			t.Errorf("first cycle: complete %v, %d starts, written %v, want an open pass and nothing done",
				node.nodeAgent.containerlessRecorded, starts, written)
		}
		broken = false
		runVolumeGateCycles(t, node.nodeAgent, 1)
		if !node.nodeAgent.containerlessRecorded || !slices.Contains(written, stateRecord) || !slices.Contains(written, reasonRecord) {
			t.Errorf("second cycle: complete %v, written %v, want %s and %s",
				node.nodeAgent.containerlessRecorded, written, stateRecord, reasonRecord)
		}
	})
}
