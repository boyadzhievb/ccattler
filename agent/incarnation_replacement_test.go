// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"errors"
	"maps"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// incarnationInstanceID is the stateful instance the M339 tests re-create.
const incarnationInstanceID = "db-0"

// The incarnation keys of db-0, spelled out so the tests also run on a base
// without them.
const (
	recordedIncarnationKey = "derived/instance/" + incarnationInstanceID + "/incarnation"
	startedIncarnationKey  = "observed/instance/" + incarnationInstanceID + "/incarnation"
)

// recordingRuntime is a simulator runtime that counts starts and stops, can
// fail stops and can run a hook inside Start, Status or Stats.
type recordingRuntime struct {
	*runtime.SimulatorRuntime                              // SimulatorRuntime holds the workloads.
	mutex                     sync.Mutex                   // mutex guards the fields below.
	startCount                int                          // startCount counts successful Start calls.
	stopCount                 int                          // stopCount counts stop attempts.
	stopError                 error                        // stopError, when set, fails every stop.
	startHook                 func(int)                    // startHook runs before a start, with the start's number.
	statusHook                func()                       // statusHook runs once, before the next Status.
	statsHook                 func(*runtime.ResourceStats) // statsHook runs once, after the next Stats sample.
}

// Stats takes the sample, then runs the stats hook once, which may change what
// runs before the caller sees the sample.
func (recorder *recordingRuntime) Stats(ctx context.Context, instanceID string) (runtime.ResourceStats, error) {
	sample, statsError := recorder.SimulatorRuntime.Stats(ctx, instanceID)
	recorder.mutex.Lock()
	statsHook := recorder.statsHook
	recorder.statsHook = nil
	recorder.mutex.Unlock()
	if statsHook != nil {
		statsHook(&sample)
	}
	return sample, statsError
}

// Start counts the start after running the start hook.
func (recorder *recordingRuntime) Start(ctx context.Context, spec runtime.Spec) error {
	recorder.mutex.Lock()
	recorder.startCount++
	startNumber, startHook := recorder.startCount, recorder.startHook
	recorder.mutex.Unlock()
	if startHook != nil {
		startHook(startNumber)
	}
	return recorder.SimulatorRuntime.Start(ctx, spec)
}

// StopWithGracePeriod counts the stop and fails it while stopError is set.
func (recorder *recordingRuntime) StopWithGracePeriod(ctx context.Context, instanceID string, gracePeriod time.Duration) error {
	if stopError := recorder.countStop(); stopError != nil {
		return stopError
	}
	return recorder.SimulatorRuntime.StopWithGracePeriod(ctx, instanceID, gracePeriod)
}

// Stop counts the stop and fails it while stopError is set.
func (recorder *recordingRuntime) Stop(ctx context.Context, instanceID string) error {
	if stopError := recorder.countStop(); stopError != nil {
		return stopError
	}
	return recorder.SimulatorRuntime.Stop(ctx, instanceID)
}

// countStop counts a stop attempt and returns the injected error.
func (recorder *recordingRuntime) countStop() error {
	recorder.mutex.Lock()
	defer recorder.mutex.Unlock()
	recorder.stopCount++
	return recorder.stopError
}

// Status runs the status hook once, then delegates.
func (recorder *recordingRuntime) Status(ctx context.Context, instanceID string) (runtime.Status, error) {
	recorder.mutex.Lock()
	statusHook := recorder.statusHook
	recorder.statusHook = nil
	recorder.mutex.Unlock()
	if statusHook != nil {
		statusHook()
	}
	return recorder.SimulatorRuntime.Status(ctx, instanceID)
}

// counts returns the numbers of starts and stop attempts so far.
func (recorder *recordingRuntime) counts() (int, int) {
	recorder.mutex.Lock()
	defer recorder.mutex.Unlock()
	return recorder.startCount, recorder.stopCount
}

// incarnationFixture is one node with one placed stateful instance, whose
// agent the test drives cycle by cycle.
type incarnationFixture struct {
	t         *testing.T         // t is the running test.
	ctx       context.Context    // ctx is the test's context.
	factStore *store.MemoryStore // factStore is the shared store.
	recorder  *recordingRuntime  // recorder is the node's runtime.
	nodeAgent *Agent             // nodeAgent is node-1's agent.
}

// newIncarnationFixture places db-0 on node-1 with the given recorded
// incarnation (0: no key) and runs one cycle, which starts it.
func newIncarnationFixture(t *testing.T, incarnation int) *incarnationFixture {
	t.Helper()
	fixture := &incarnationFixture{t: t, ctx: context.Background(), factStore: store.NewMemoryStore(),
		recorder: &recordingRuntime{SimulatorRuntime: runtime.NewSimulatorRuntime()}}
	t.Cleanup(func() { fixture.factStore.Close() })
	fixture.nodeAgent = New("node-1", fixture.factStore, fixture.recorder)
	fixture.nodeAgent.stopRetryBaseDelay = 0 // cycles run back to back: a failed stop is due again at once
	fixture.put(types.KeyDesiredServiceImage("db"), "redis:7")
	types.WriteInstance(fixture.ctx, fixture.factStore, types.Instance{ID: incarnationInstanceID, Service: "db", State: types.InstancePending})
	types.WritePlacement(fixture.ctx, fixture.factStore, types.Placement{InstanceID: incarnationInstanceID, NodeID: "node-1"})
	if incarnation > 0 {
		fixture.put(recordedIncarnationKey, strconv.Itoa(incarnation))
	}
	fixture.cycle()
	fixture.expectState(types.InstanceRunning)
	return fixture
}

// put writes one fact.
func (fixture *incarnationFixture) put(key string, value string) {
	fixture.t.Helper()
	if _, putError := fixture.factStore.Put(fixture.ctx, key, []byte(value)); putError != nil {
		fixture.t.Fatal(putError)
	}
}

// fact returns the value of key, "" when it is missing.
func (fixture *incarnationFixture) fact(key string) string {
	return readFactValue(fixture.ctx, fixture.factStore, key)
}

// cycle runs one reconciliation cycle of the agent.
func (fixture *incarnationFixture) cycle() {
	fixture.t.Helper()
	if cycleError := fixture.nodeAgent.executeReconciliationCycle(fixture.ctx); cycleError != nil {
		fixture.t.Fatal(cycleError)
	}
}

// expectState checks db-0's observed state.
func (fixture *incarnationFixture) expectState(want types.InstanceState) {
	fixture.t.Helper()
	if state := fixture.fact(types.KeyObservedInstanceState(incarnationInstanceID)); state != string(want) {
		fixture.t.Fatalf("state = %q, want %q", state, want)
	}
}

// expectCounts checks the starts and stop attempts so far.
func (fixture *incarnationFixture) expectCounts(wantStarts int, wantStops int) {
	fixture.t.Helper()
	if starts, stops := fixture.recorder.counts(); starts != wantStarts || stops != wantStops {
		fixture.t.Fatalf("starts, stops = %d, %d, want %d, %d", starts, stops, wantStarts, wantStops)
	}
}

// recreate writes what the instance controller's re-creation of db-0 writes:
// the next incarnation, no facts of the earlier one, and the new state.
func (fixture *incarnationFixture) recreate(state types.InstanceState) {
	fixture.t.Helper()
	previousNumber, _ := strconv.Atoi(fixture.fact(recordedIncarnationKey))
	operations := []store.Op{
		{Type: store.OpPut, Key: recordedIncarnationKey, Value: []byte(strconv.Itoa(previousNumber + 1))},
		{Type: store.OpPut, Key: types.KeyObservedInstanceState(incarnationInstanceID), Value: []byte(string(state))},
	}
	for _, staleKey := range []string{
		types.KeyObservedInstanceRestarts(incarnationInstanceID), types.KeyObservedInstanceCreatedAt(incarnationInstanceID),
		types.KeyObservedInstanceStartedAt(incarnationInstanceID), types.KeyObservedInstanceLastExit(incarnationInstanceID),
		types.KeyObservedInstanceExitReason(incarnationInstanceID),
		types.KeyObservedInstanceProbeState(incarnationInstanceID, types.ProbeReadiness),
	} {
		operations = append(operations, store.Op{Type: store.OpDelete, Key: staleKey})
	}
	if _, transactionError := fixture.factStore.Transaction(fixture.ctx, nil, operations, nil); transactionError != nil {
		fixture.t.Fatal(transactionError)
	}
}

// instanceFacts returns every agent-written fact of db-0.
func (fixture *incarnationFixture) instanceFacts() map[string]string {
	fixture.t.Helper()
	snapshot := snapshotInstanceFacts(fixture.t, fixture.ctx, fixture.factStore, incarnationInstanceID)
	for _, prefix := range []string{types.ScanObservedTelemetryInstances, types.KeyNetworkAllocation(incarnationInstanceID)} {
		facts, scanError := fixture.factStore.Scan(fixture.ctx, prefix)
		if scanError != nil {
			fixture.t.Fatal(scanError)
		}
		for _, fact := range facts {
			snapshot[fact.Key] = string(fact.Value)
		}
	}
	return snapshot
}

// TestAgentReplacesContainerOfEarlierIncarnation: M339, db-0 re-created while
// the agent never saw stopped: the old container is stopped and a new one runs.
func TestAgentReplacesContainerOfEarlierIncarnation(t *testing.T) {
	fixture := newIncarnationFixture(t, 0)
	firstStartedAt := fixture.fact(types.KeyObservedInstanceStartedAt(incarnationInstanceID))
	fixture.recreate(types.InstancePending)

	fixture.cycle() // stops the old container
	fixture.expectCounts(1, 1)
	fixture.expectState(types.InstancePending)
	fixture.cycle() // starts the new one
	fixture.cycle()

	fixture.expectCounts(2, 1)
	fixture.expectState(types.InstanceRunning)
	if startedAt := fixture.fact(types.KeyObservedInstanceStartedAt(incarnationInstanceID)); startedAt == "" || startedAt == firstStartedAt {
		t.Errorf("started_at = %q, want a new one", startedAt)
	}
	if node := fixture.fact(types.KeyObservedInstanceNode(incarnationInstanceID)); node != "node-1" {
		t.Errorf("node = %q, want node-1", node)
	}
	if restarts := fixture.fact(types.KeyObservedInstanceRestarts(incarnationInstanceID)); restarts != "" {
		t.Errorf("restarts = %q, want none", restarts)
	}
	if started := fixture.fact(startedIncarnationKey); started != "1" {
		t.Errorf("observed incarnation = %q, want 1", started)
	}
	// The number is kept in memory too: losing the observed copy replaces nothing.
	if deleteError := fixture.factStore.Delete(fixture.ctx, startedIncarnationKey); deleteError != nil {
		t.Fatal(deleteError)
	}
	fixture.cycle()
	fixture.expectCounts(2, 1)
}

// TestAgentReplacesContainerWhenRestartedDuringStart: M339, db-0 re-created
// again while its new container starts: the last re-creation gets the
// container that stays, and nothing further is started.
func TestAgentReplacesContainerWhenRestartedDuringStart(t *testing.T) {
	fixture := newIncarnationFixture(t, 0)
	fixture.recorder.startHook = func(startNumber int) {
		if startNumber == 2 {
			fixture.recreate(types.InstancePending)
		}
	}
	fixture.recreate(types.InstancePending)
	fixture.cycle() // stops the first container
	fixture.cycle() // starts the second, re-created during the start
	fixture.expectState(types.InstancePending)
	for range 4 {
		fixture.cycle()
	}

	fixture.expectCounts(3, 2)
	fixture.expectState(types.InstanceRunning)
	if started := fixture.fact(startedIncarnationKey); started != "2" {
		t.Errorf("observed incarnation = %q, want 2", started)
	}
}

// TestAgentRetriesReplacingContainerAfterStopError: M339, a failing stop is
// retried; no second container starts and running is not published.
func TestAgentRetriesReplacingContainerAfterStopError(t *testing.T) {
	fixture := newIncarnationFixture(t, 0)
	fixture.recorder.stopError = errors.New("injected stop failure")
	fixture.recreate(types.InstancePending)
	for range 3 {
		fixture.cycle()
	}
	fixture.expectCounts(1, 3)
	fixture.expectState(types.InstancePending)

	fixture.recorder.stopError = nil
	fixture.cycle()
	fixture.cycle()
	fixture.expectCounts(2, 4)
	fixture.expectState(types.InstanceRunning)
}

// incarnationReadFailingStore fails every read of db-0's recorded incarnation.
type incarnationReadFailingStore struct {
	store.StateStore // StateStore serves every other call.
}

// Get fails for the recorded incarnation key, else delegates.
func (failing incarnationReadFailingStore) Get(ctx context.Context, key string) (*store.Fact, error) {
	if key == recordedIncarnationKey {
		return nil, errors.New("injected read failure")
	}
	return failing.StateStore.Get(ctx, key)
}

// TestAgentLeavesInstanceWithUnreadableIncarnation: M339, while the incarnation
// cannot be read the container keeps running and no fact of it changes, also
// when the instance is stopped.
func TestAgentLeavesInstanceWithUnreadableIncarnation(t *testing.T) {
	fixture := newIncarnationFixture(t, 1)
	fixture.nodeAgent = New("node-1", incarnationReadFailingStore{fixture.factStore}, fixture.recorder)
	for _, state := range []types.InstanceState{types.InstancePending, types.InstanceStopped} {
		fixture.recreate(state)
		factsBefore := fixture.instanceFacts()
		fixture.cycle()
		fixture.expectCounts(1, 0)
		if facts := fixture.instanceFacts(); !maps.Equal(facts, factsBefore) {
			t.Errorf("state %s: facts = %v, want unchanged %v", state, facts, factsBefore)
		}
	}
}

// TestAgentKeepsContainerWithoutIncarnation: M339, an instance without a
// recorded incarnation (created before the upgrade) is never replaced.
func TestAgentKeepsContainerWithoutIncarnation(t *testing.T) {
	fixture := newIncarnationFixture(t, 0)
	fixture.cycle()
	fixture.nodeAgent = New("node-1", fixture.factStore, fixture.recorder) // the upgraded agent
	fixture.cycle()
	fixture.cycle()
	fixture.expectCounts(1, 0)
	fixture.expectState(types.InstanceRunning)
}

// TestAgentReplacesContainerWithUnknownIncarnation: M339, the first restart
// after an upgrade replaces the container, whose incarnation nobody recorded,
// exactly once.
func TestAgentReplacesContainerWithUnknownIncarnation(t *testing.T) {
	fixture := newIncarnationFixture(t, 0)
	fixture.nodeAgent = New("node-1", fixture.factStore, fixture.recorder)
	fixture.recreate(types.InstancePending)
	for range 4 {
		fixture.cycle()
	}
	fixture.expectCounts(2, 1)
	fixture.expectState(types.InstanceRunning)
}

// TestInPlaceRestartKeepsIncarnation: M339, a crash is restarted in place: the
// recorded incarnation stays and the restart is counted.
func TestInPlaceRestartKeepsIncarnation(t *testing.T) {
	fixture := newIncarnationFixture(t, 1)
	fixture.nodeAgent.crashLoopBaseDelay = time.Nanosecond
	fixture.nodeAgent.crashLoopMaxDelay = time.Nanosecond
	fixture.recorder.KillWorkload(incarnationInstanceID, 1, "")
	fixture.cycle() // records the exit
	fixture.cycle() // restarts in place
	fixture.cycle()

	fixture.expectCounts(2, 0)
	fixture.expectState(types.InstanceRunning)
	if restarts := fixture.fact(types.KeyObservedInstanceRestarts(incarnationInstanceID)); restarts != "1" {
		t.Errorf("restarts = %q, want 1", restarts)
	}
	if recorded := fixture.fact(recordedIncarnationKey); recorded != "1" {
		t.Errorf("recorded incarnation = %q, want 1", recorded)
	}
}

// TestIncarnationSurvivesAgentAndControllerRestart: M339, a restarted agent and
// a restarted instance controller change no incarnation and replace nothing.
func TestIncarnationSurvivesAgentAndControllerRestart(t *testing.T) {
	fixture := newIncarnationFixture(t, 1)
	fixture.put(startedIncarnationKey, "1")
	fixture.put(types.KeyEffectiveServiceInstances("db"), "1")
	fixture.put(types.KeyEffectiveServiceStateful("db"), "true")

	fixture.nodeAgent = New("node-1", fixture.factStore, fixture.recorder)
	fixture.cycle()
	instanceController := controllers.NewInstanceController()
	allFacts, scanError := fixture.factStore.Scan(fixture.ctx, "")
	if scanError != nil {
		t.Fatal(scanError)
	}
	changes, reconcileError := instanceController.Reconcile(fixture.ctx, allFacts)
	if reconcileError != nil {
		t.Fatal(reconcileError)
	}
	if len(changes) != 0 {
		t.Errorf("restarted instance controller proposed %v, want nothing", changes)
	}
	fixture.cycle()

	fixture.expectCounts(1, 0)
	if recorded := fixture.fact(recordedIncarnationKey); recorded != "1" {
		t.Errorf("recorded incarnation = %q, want 1", recorded)
	}
}

// TestAgentDoesNotPublishEarlierIncarnation: M339, db-0 re-created while the
// agent publishes its old container: nothing of it lands on the new one.
func TestAgentDoesNotPublishEarlierIncarnation(t *testing.T) {
	t.Run("state", func(t *testing.T) {
		fixture := newIncarnationFixture(t, 0)
		var factsAfterRecreation map[string]string
		fixture.recorder.statusHook = func() { // after the cycle's scan and list, before its publish
			fixture.recreate(types.InstancePending)
			factsAfterRecreation = fixture.instanceFacts()
		}
		fixture.cycle()
		if facts := fixture.instanceFacts(); factsAfterRecreation == nil || !maps.Equal(facts, factsAfterRecreation) {
			t.Fatalf("facts after the cycle = %v, want %v", facts, factsAfterRecreation)
		}
		fixture.cycle()
		fixture.expectState(types.InstancePending)
		fixture.cycle()
		fixture.expectState(types.InstanceRunning)
		fixture.expectCounts(2, 1)
	})
	t.Run("probe result and telemetry", func(t *testing.T) {
		fixture := newIncarnationFixture(t, 0)
		listener, port := startTestHTTPServer(t, 200)
		t.Cleanup(func() { listener.Close() })
		writeHTTPProbeConfig(fixture.ctx, fixture.factStore, "db", types.ProbeReadiness, port, "/", 0, 3, 1)
		fixture.put(types.KeyObservedInstanceIP(incarnationInstanceID), "127.0.0.1")
		fixture.recreate(types.InstancePending)
		factsAfterRecreation := fixture.instanceFacts()

		fixture.nodeAgent.probeScheduler.ExecuteProbePass(fixture.ctx, fixture.nodeAgent.findInstancesPlacedOnThisNode)
		fixture.nodeAgent.nodeReporter.CollectAndReportTelemetry(fixture.ctx)

		if facts := fixture.instanceFacts(); !maps.Equal(facts, factsAfterRecreation) {
			t.Fatalf("facts after probes and telemetry of the old container = %v, want %v", facts, factsAfterRecreation)
		}
	})
	t.Run("telemetry sampled before the replacement", func(t *testing.T) {
		fixture := newIncarnationFixture(t, 0)
		var factsOfNewContainer map[string]string
		fixture.recorder.statsHook = func(oldSample *runtime.ResourceStats) {
			oldSample.OOMKillCount = 7 // only the old container was ever OOM killed
			fixture.recreate(types.InstancePending)
			fixture.cycle() // stops the old container
			fixture.cycle() // starts and publishes the new one
			fixture.expectState(types.InstanceRunning)
			factsOfNewContainer = fixture.instanceFacts()
		}

		fixture.nodeAgent.nodeReporter.CollectAndReportTelemetry(fixture.ctx)

		if facts := fixture.instanceFacts(); factsOfNewContainer == nil || !maps.Equal(facts, factsOfNewContainer) {
			t.Fatalf("facts after the old container's sample = %v, want %v", facts, factsOfNewContainer)
		}
	})
}

// delayedWrite is one kind of agent write about db-0.
type delayedWrite struct {
	name    string                                        // name names the kind of write.
	prepare func(*incarnationFixture)                     // prepare adds the facts the write would change.
	write   func(*incarnationFixture, placedInstanceInfo) // write performs it as observed by info's scan.
}

// delayedWrites are the kinds of write the agent makes about an instance.
func delayedWrites() []delayedWrite {
	instanceID := incarnationInstanceID
	return []delayedWrite{
		{name: "state", write: func(fixture *incarnationFixture, info placedInstanceInfo) {
			fixture.nodeAgent.publishInstanceStateToStore(fixture.ctx, info, types.InstanceStarting, "10.0.0.9", nil)
		}},
		{name: "start facts", write: func(fixture *incarnationFixture, info placedInstanceInfo) {
			fixture.nodeAgent.startInstanceAndPublishState(fixture.ctx, info, "redis:7", "old-hash",
				runtime.Spec{ID: instanceID, ServiceName: "db", Image: "redis:7"})
		}},
		{name: "carried start facts", write: func(fixture *incarnationFixture, info placedInstanceInfo) {
			fixture.nodeAgent.uncommittedStartFacts[instanceID] = []store.Op{instanceImageChange(instanceID, "redis:old")}
			fixture.nodeAgent.publishRunningInstance(fixture.ctx, info, "")
		}},
		{name: "probe result", write: func(fixture *incarnationFixture, info placedInstanceInfo) {
			fixture.nodeAgent.probeScheduler.writeProbeState(fixture.ctx, info, types.ProbeReadiness, string(types.ReadinessProbeReady))
		}},
		{name: "health", write: func(fixture *incarnationFixture, info placedInstanceInfo) {
			fixture.nodeAgent.probeScheduler.writeInstanceFact(fixture.ctx, info, types.KeyObservedInstanceHealth(instanceID), "unhealthy")
		}},
		{name: "probe progress delete", prepare: func(fixture *incarnationFixture) {
			fixture.put(types.KeyObservedInstanceProbeProgress(instanceID), "{}")
		}, write: func(fixture *incarnationFixture, info placedInstanceInfo) {
			fixture.nodeAgent.probeScheduler.publishProbeProgress(fixture.ctx, info, nil, nil, nil, &instanceProbeState{})
		}},
		{name: "cleanup delete", prepare: func(fixture *incarnationFixture) {
			fixture.put(types.KeyObservedInstancePullStatus(instanceID), "{}")
		}, write: func(fixture *incarnationFixture, info placedInstanceInfo) {
			fixture.nodeAgent.instanceFacts.deleteUnlessPlacedElsewhere(fixture.ctx, instanceID, info.incarnation,
				types.KeyObservedInstancePullStatus(instanceID))
		}},
		{name: "status reason", write: func(fixture *incarnationFixture, info placedInstanceInfo) {
			fixture.nodeAgent.publishStatusReason(fixture.ctx, info, "old reason")
		}},
		{name: "volume refusal", write: func(fixture *incarnationFixture, info placedInstanceInfo) {
			fixture.nodeAgent.publishRefusalReason(fixture.ctx, info, "waiting for volumes: old")
		}},
		{name: "pull status clear", prepare: func(fixture *incarnationFixture) {
			fixture.put(types.KeyObservedInstancePullStatus(instanceID), "{}")
		}, write: func(fixture *incarnationFixture, info placedInstanceInfo) {
			fixture.nodeAgent.clearPullStatusFromStore(fixture.ctx, info)
		}},
		{name: "restart count", write: func(fixture *incarnationFixture, info placedInstanceInfo) {
			fixture.nodeAgent.incrementRestartCountInStore(fixture.ctx, info)
		}},
		{name: "crash-loop exit", write: func(fixture *incarnationFixture, info placedInstanceInfo) {
			fixture.nodeAgent.recordInstanceStartFailure(fixture.ctx, info, "old exit")
		}},
		{name: "created-at", write: func(fixture *incarnationFixture, info placedInstanceInfo) {
			fixture.nodeAgent.createInstanceCreatedAtOnce(fixture.ctx, info)
		}},
	}
}

// TestStoreRefusesDelayedFactsOfEarlierIncarnation: M339, every kind of write
// observed before db-0 was re-created is refused by the store, also when the
// incarnation key did not exist yet and the state reads pending or running.
func TestStoreRefusesDelayedFactsOfEarlierIncarnation(t *testing.T) {
	for _, incarnation := range []int{0, 1} {
		for _, stateAfter := range []types.InstanceState{types.InstancePending, types.InstanceRunning} {
			for _, delayed := range delayedWrites() {
				t.Run(delayed.name+" from "+strconv.Itoa(incarnation)+" while "+string(stateAfter), func(t *testing.T) {
					fixture := newIncarnationFixture(t, incarnation)
					info := scannedInstanceInfo(t, fixture.ctx, fixture.nodeAgent, incarnationInstanceID)
					fixture.recreate(stateAfter)
					if delayed.prepare != nil {
						delayed.prepare(fixture)
					}
					factsBefore := fixture.instanceFacts()
					delayed.write(fixture, info)
					if facts := fixture.instanceFacts(); !maps.Equal(facts, factsBefore) {
						t.Errorf("facts = %v, want unchanged %v", facts, factsBefore)
					}
				})
			}
		}
		for _, removal := range []string{"stopped", "pending after a move"} {
			t.Run(removal+" from "+strconv.Itoa(incarnation), func(t *testing.T) {
				fixture := newIncarnationFixture(t, incarnation)
				if removal != "stopped" {
					types.WritePlacement(fixture.ctx, fixture.factStore, types.Placement{InstanceID: incarnationInstanceID, NodeID: "node-2"})
				}
				var factsBefore map[string]string
				fixture.nodeAgent.teardownStaleInstance(fixture.ctx, incarnationInstanceID, newCycleView(nil, nil), func() error {
					// Re-created during pre_stop and the grace period. A moved instance reads
					// running again (the target published it), the stopped one pending.
					if removal == "stopped" {
						fixture.recreate(types.InstancePending)
					} else {
						fixture.recreate(types.InstanceRunning)
					}
					factsBefore = fixture.instanceFacts()
					return nil
				})
				if facts := fixture.instanceFacts(); !maps.Equal(facts, factsBefore) {
					t.Errorf("facts = %v, want unchanged %v", facts, factsBefore)
				}
			})
		}
	}
	t.Run("stopped, re-created before the removal", func(t *testing.T) {
		fixture := newIncarnationFixture(t, 1)
		fixture.recreate(types.InstancePending)
		fixture.nodeAgent.teardownStaleInstance(fixture.ctx, incarnationInstanceID, newCycleView(nil, nil), func() error { return nil })
		fixture.expectState(types.InstancePending)
	})
}

// restartDB re-creates db-0 and runs the cycles that replace its container.
func (fixture *incarnationFixture) restartDB() {
	fixture.t.Helper()
	fixture.recreate(types.InstancePending)
	fixture.cycle() // stops the old container
	fixture.cycle() // starts the new one
}

// restoreIncarnations sets the recorded and observed numbers back, as an older
// store snapshot or a re-created ID leaves them ("": no key).
func (fixture *incarnationFixture) restoreIncarnations(recorded string, observed string) {
	fixture.t.Helper()
	for key, value := range map[string]string{recordedIncarnationKey: recorded, startedIncarnationKey: observed} {
		if value != "" {
			fixture.put(key, value)
		} else if deleteError := fixture.factStore.Delete(fixture.ctx, key); deleteError != nil && !errors.Is(deleteError, store.ErrKeyNotFound) {
			fixture.t.Fatal(deleteError)
		}
	}
}

// serveReadiness gives db an HTTP readiness probe that passes after
// successThreshold passes.
func (fixture *incarnationFixture) serveReadiness(successThreshold int) {
	fixture.t.Helper()
	listener, port := startTestHTTPServer(fixture.t, 200)
	fixture.t.Cleanup(func() { listener.Close() })
	writeHTTPProbeConfig(fixture.ctx, fixture.factStore, "db", types.ProbeReadiness, port, "/", time.Nanosecond, 3, successThreshold)
}

// probe runs one probe pass against db-0 and returns its readiness fact.
func (fixture *incarnationFixture) probe() string {
	fixture.t.Helper()
	fixture.put(types.KeyObservedInstanceIP(incarnationInstanceID), "127.0.0.1")
	fixture.nodeAgent.probeScheduler.ExecuteProbePass(fixture.ctx, fixture.nodeAgent.findInstancesPlacedOnThisNode)
	return fixture.fact(types.KeyObservedInstanceProbeState(incarnationInstanceID, types.ProbeReadiness))
}

// expectReported checks that probes and telemetry still report db-0.
func (fixture *incarnationFixture) expectReported() {
	fixture.t.Helper()
	for _, key := range []string{types.KeyObservedInstanceProbeState(incarnationInstanceID, types.ProbeReadiness),
		types.KeyObservedInstanceCPU(incarnationInstanceID)} {
		if deleteError := fixture.factStore.Delete(fixture.ctx, key); deleteError != nil && !errors.Is(deleteError, store.ErrKeyNotFound) {
			fixture.t.Fatal(deleteError)
		}
	}
	if readiness := fixture.probe(); readiness != string(types.ReadinessProbeReady) {
		fixture.t.Fatalf("readiness = %q, want %q", readiness, types.ReadinessProbeReady)
	}
	fixture.nodeAgent.nodeReporter.CollectAndReportTelemetry(fixture.ctx)
	if fixture.fact(types.KeyObservedInstanceCPU(incarnationInstanceID)) == "" {
		fixture.t.Fatal("no telemetry reported")
	}
}

// TestAgentAdoptsLowerRecordedIncarnation: M339 review round 1, the recorded
// number falls back (store restored, or the ID collected and created again):
// the container is kept and reported, and the next re-creation replaces it.
func TestAgentAdoptsLowerRecordedIncarnation(t *testing.T) {
	cases := []struct {
		name           string // name names the case.
		recorded       string // recorded is the number after the reset ("": none).
		observed       string // observed is the agent's published copy after it.
		agentRestarted bool   // agentRestarted loses the agent's memory with the reset.
	}{
		{name: "observed equal", recorded: "2", observed: "2"},
		{name: "observed higher", recorded: "2", observed: "3"},
		{name: "observed lower", recorded: "2", observed: "1"},
		{name: "observed missing", recorded: "2"},
		{name: "observed higher, agent restarted", recorded: "2", observed: "3", agentRestarted: true},
		{name: "no number, observed higher", observed: "3"},
		{name: "no number, observed higher, agent restarted", observed: "3", agentRestarted: true},
		{name: "no number, facts collected"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newIncarnationFixture(t, 1)
			fixture.serveReadiness(1)
			fixture.restartDB()
			fixture.restartDB() // recorded 3
			fixture.restoreIncarnations(testCase.recorded, testCase.observed)
			if testCase.agentRestarted {
				fixture.nodeAgent = New("node-1", fixture.factStore, fixture.recorder)
			}

			fixture.cycle()
			fixture.cycle()
			fixture.expectCounts(3, 2)
			fixture.expectReported()
			if observed := fixture.fact(startedIncarnationKey); observed != testCase.recorded {
				t.Errorf("observed incarnation = %q, want %q", observed, testCase.recorded)
			}

			fixture.restartDB()
			fixture.cycle()
			fixture.expectCounts(4, 3)
			fixture.expectReported()
		})
	}
}

// TestAgentAdoptsLowerIncarnationOfExitedContainer: M339 review round 1, a
// container that exited after the reset is still replaced at once, uncounted,
// by the next re-creation.
func TestAgentAdoptsLowerIncarnationOfExitedContainer(t *testing.T) {
	fixture := newIncarnationFixture(t, 1)
	fixture.restartDB()
	fixture.restartDB()
	fixture.restoreIncarnations("1", "1")
	fixture.nodeAgent.crashLoopBaseDelay = time.Hour
	fixture.nodeAgent.crashLoopMaxDelay = time.Hour
	fixture.recorder.KillWorkload(incarnationInstanceID, 1, "")
	fixture.cycle() // records the exit of the kept container and waits
	fixture.expectState(types.InstanceCrashLoopBackoff)

	fixture.recreate(types.InstancePending)
	fixture.cycle()

	fixture.expectCounts(4, 2)
	fixture.expectState(types.InstanceRunning)
	if restarts := fixture.fact(types.KeyObservedInstanceRestarts(incarnationInstanceID)); restarts != "" {
		t.Errorf("restarts = %q, want none", restarts)
	}
}

// TestAgentDropsStartFactsOfHigherIncarnation: M339 review round 1, start facts
// kept for a number the store no longer has are never written.
func TestAgentDropsStartFactsOfHigherIncarnation(t *testing.T) {
	fixture := newIncarnationFixture(t, 1)
	fixture.restartDB()
	fixture.nodeAgent.uncommittedStartFacts[incarnationInstanceID] = []store.Op{
		instanceImageChange(incarnationInstanceID, "redis:old"),
		{Type: store.OpPut, Key: startedIncarnationKey, Value: []byte("2")},
	}
	fixture.restoreIncarnations("1", "1")

	fixture.cycle()
	fixture.cycle()

	fixture.expectCounts(2, 1)
	fixture.expectState(types.InstanceRunning)
	if image := fixture.fact(types.KeyObservedInstanceImage(incarnationInstanceID)); image != "redis:7" {
		t.Errorf("observed image = %q, want redis:7", image)
	}
	if observed := fixture.fact(startedIncarnationKey); observed != "1" {
		t.Errorf("observed incarnation = %q, want 1", observed)
	}
	if kept := len(fixture.nodeAgent.uncommittedStartFacts[incarnationInstanceID]); kept != 0 {
		t.Errorf("%d start facts still kept", kept)
	}
}

// TestProbeTrackersStartOverForNewContainer: M339, passes counted on the old
// container do not count for the new one.
func TestProbeTrackersStartOverForNewContainer(t *testing.T) {
	fixture := newIncarnationFixture(t, 1)
	fixture.serveReadiness(2)
	if readiness := fixture.probe(); readiness == string(types.ReadinessProbeReady) {
		t.Fatalf("ready after one pass, want two")
	}
	fixture.restartDB()

	if readiness := fixture.probe(); readiness == string(types.ReadinessProbeReady) {
		t.Fatalf("new container ready after one pass of its own, want two")
	}
	if readiness := fixture.probe(); readiness != string(types.ReadinessProbeReady) {
		t.Fatalf("readiness = %q after two passes, want ready", readiness)
	}
}
