// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// agent_stop_traffic_test.go checks that a stopping agent takes its instances out of service first (M379).
package agent

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/network"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// The reasons the spec names, written out so that a changed text is noticed.
const (
	wantStoppingReason = "node agent stopping or restarting"    // wantStoppingReason is given at the stop.
	wantStartReason    = "no container found after agent start" // wantStartReason is given by a first cycle.
	wantMissingReason  = "no container found"                   // wantMissingReason is given by a later cycle.
	restartPort        = 5432                                   // restartPort is the port the service exposes.
)

// restartCluster returns settled nodes node-1 and node-2 whose service instances run and have endpoints.
func restartCluster(t *testing.T, replicas string, stateful bool, exposed bool) *exclusiveCluster {
	t.Helper()
	cluster := newReplicatedCluster(t, replicas, "node-1", "node-2")
	if stateful {
		declareStateful(t, cluster)
	}
	if exposed {
		cluster.put(t, types.KeyDesiredServiceExpose(exclusiveService, restartPort), "")
	}
	cluster.settle(t)
	for index, instanceID := range instanceIDs(t, cluster) {
		cluster.put(t, types.KeyObservedInstanceIP(instanceID), "10.100.1."+string(rune('1'+index)))
	}
	cluster.publishNetwork(t)
	return cluster
}

// instancesOn returns the sorted IDs of the instances placed on the node.
func instancesOn(t *testing.T, cluster *exclusiveCluster, nodeID string) []string {
	t.Helper()
	var ids []string
	for _, instanceID := range instanceIDs(t, cluster) {
		if cluster.value(types.KeyPlacementInstance(instanceID)) == nodeID {
			ids = append(ids, instanceID)
		}
	}
	return ids
}

// endpointedOf returns the instances among ids that have an endpoint in the store.
func endpointedOf(factStore store.StateStore, ids []string) []string {
	facts, _ := factStore.Scan(context.Background(), types.ScanEndpoints)
	var found []string
	for _, fact := range facts {
		if _, instanceID, _, isEndpoint := types.SplitServiceEndpointKey(fact.Key); isEndpoint && slices.Contains(ids, instanceID) {
			found = append(found, instanceID)
		}
	}
	return found
}

// serveEndpoints runs the endpoint controller every 100 ms, as the server does, until the returned function.
func serveEndpoints(factStore store.StateStore) func() {
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		controller := controllers.NewEndpointController()
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			facts, _ := factStore.Scan(ctx, "")
			changes, _ := controller.Reconcile(ctx, facts)
			for _, change := range changes {
				if change.Type == store.OpDelete {
					_ = factStore.Delete(ctx, change.Key)
				} else {
					_, _ = factStore.Put(ctx, change.Key, change.Value)
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return func() { cancel(); <-ended }
}

// observingRuntime calls observe before a container is stopped and records the deadline of a graceful stop.
type observingRuntime struct {
	*intervalRuntime
	observe   func(step string)        // observe is told what is about to happen.
	remaining map[string]time.Duration // remaining is the time a graceful stop had left when it began.
}

// Stop tells observe, then stops.
func (observing *observingRuntime) Stop(ctx context.Context, instanceID string) error {
	observing.observe("stop " + instanceID)
	return observing.intervalRuntime.Stop(ctx, instanceID)
}

// StopWithGracePeriod tells observe, records the time left, then stops.
func (observing *observingRuntime) StopWithGracePeriod(ctx context.Context, instanceID string, gracePeriod time.Duration) error {
	observing.observe("stop " + instanceID)
	deadline, _ := ctx.Deadline()
	observing.mutex.Lock()
	observing.remaining[instanceID] = time.Until(deadline)
	observing.mutex.Unlock()
	return observing.intervalRuntime.StopWithGracePeriod(ctx, instanceID, gracePeriod)
}

// observeStops makes the node's agent stop containers through an observingRuntime.
func observeStops(node *exclusiveNode, observe func(string)) *observingRuntime {
	var oneAtATime sync.Mutex
	serialized := func(step string) {
		oneAtATime.Lock()
		defer oneAtATime.Unlock()
		observe(step)
	}
	observing := &observingRuntime{intervalRuntime: node.runtime, observe: serialized, remaining: make(map[string]time.Duration)}
	node.nodeAgent.runtime = observing
	return observing
}

// cleanupDataPlane is a data plane whose removal of the rules is observed and can hang.
type cleanupDataPlane struct {
	network.DataPlaneProvider
	observe func(step string) // observe is told that the removal begins.
	release chan struct{}     // release, when set, holds the removal until closed, whatever its context says.
}

// Cleanup tells observe and waits for release.
func (dataPlane cleanupDataPlane) Cleanup(context.Context) error {
	dataPlane.observe("cleanup")
	if dataPlane.release != nil {
		<-dataPlane.release
	}
	return nil
}

// hangingStore answers a call only when hangs says no; else when its context ends.
type hangingStore struct {
	store.StateStore
	hangs func(operation string, key string) bool // hangs says which calls are not answered.
}

// wait blocks until the context ends, when the call is one that is not answered.
func (hanging hangingStore) wait(ctx context.Context, operation string, key string) error {
	if !hanging.hangs(operation, key) {
		return nil
	}
	<-ctx.Done()
	return ctx.Err()
}

// Get hangs or reads.
func (hanging hangingStore) Get(ctx context.Context, key string) (*store.Fact, error) {
	if waitError := hanging.wait(ctx, "get", key); waitError != nil {
		return nil, waitError
	}
	return hanging.StateStore.Get(ctx, key)
}

// Scan hangs or scans.
func (hanging hangingStore) Scan(ctx context.Context, prefix string) ([]store.Fact, error) {
	if waitError := hanging.wait(ctx, "scan", prefix); waitError != nil {
		return nil, waitError
	}
	return hanging.StateStore.Scan(ctx, prefix)
}

// Put hangs or writes.
func (hanging hangingStore) Put(ctx context.Context, key string, value []byte) (int64, error) {
	if waitError := hanging.wait(ctx, "put", key); waitError != nil {
		return 0, waitError
	}
	return hanging.StateStore.Put(ctx, key, value)
}

// Transaction hangs or commits.
func (hanging hangingStore) Transaction(ctx context.Context, compares []store.Compare, onSuccess []store.Op, onFailure []store.Op) (bool, error) {
	if waitError := hanging.wait(ctx, "transaction", ""); waitError != nil {
		return false, waitError
	}
	return hanging.StateStore.Transaction(ctx, compares, onSuccess, onFailure)
}

// assertPending fails unless every instance is pending with the reason.
func assertPending(t *testing.T, cluster *exclusiveCluster, ids []string, reason string, moment string) {
	t.Helper()
	for _, instanceID := range ids {
		state := cluster.value(types.KeyObservedInstanceState(instanceID))
		got := cluster.value(types.KeyObservedInstanceStatusReason(instanceID))
		if state != string(types.InstancePending) || got != reason {
			t.Errorf("%s: %s is %q with reason %q, want pending with %q", moment, instanceID, state, got, reason)
		}
	}
}

// assertAllStopped fails when a container of the node still runs.
func assertAllStopped(t *testing.T, node *exclusiveNode, ids []string) {
	t.Helper()
	for _, instanceID := range ids {
		if node.runtime.isRunning(instanceID) {
			t.Errorf("%s still runs", instanceID)
		}
	}
}

// TestStoppingAgentLeavesServicesFirst: spec service-traffic, "Order of the stop" and "The only instance of a
// service": pending, with a reason and without endpoint, before the first rule and container are removed.
func TestStoppingAgentLeavesServicesFirst(t *testing.T) {
	for name, replicas := range map[string]string{"with_instances_elsewhere": "4", "only_instance": "1"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cluster := restartCluster(t, replicas, false, true)
				nodeID := cluster.value(types.KeyPlacementInstance(instanceIDs(t, cluster)[0]))
				node, ids := cluster.nodes[nodeID], instancesOn(t, cluster, nodeID)
				if len(endpointedOf(cluster.store, ids)) != len(ids) {
					t.Fatalf("setup: %v of %v have an endpoint", endpointedOf(cluster.store, ids), ids)
				}
				var steps []string
				observe := func(step string) {
					steps = append(steps, step)
					assertPending(t, cluster, ids, wantStoppingReason, step)
					if left := endpointedOf(cluster.store, ids); len(left) != 0 {
						t.Errorf("%s: %v still have an endpoint", step, left)
					}
				}
				observeStops(node, observe)
				node.nodeAgent.SetDataPlaneProvider(cleanupDataPlane{observe: observe})
				defer serveEndpoints(cluster.store)()

				began := time.Now()
				node.nodeAgent.StopAllWorkloads(context.Background())

				if elapsed := time.Since(began); elapsed < 4*time.Second || elapsed > 5*time.Second {
					t.Errorf("the stop took %s, want the removal of the endpoints and 4 s", elapsed)
				}
				if len(steps) != len(ids)+1 || steps[0] != "cleanup" {
					t.Errorf("steps = %v, want the cleanup and then %d stops", steps, len(ids))
				}
				assertAllStopped(t, node, ids)
			})
		})
	}
}

// TestStoppingAgentDoesNotWaitForever: spec service-traffic, "Nobody removes the endpoints".
func TestStoppingAgentDoesNotWaitForever(t *testing.T) {
	for name, testCase := range map[string]struct {
		hangs       func(operation string, key string) bool // hangs says what the store does not answer.
		wantPending bool                                    // wantPending is whether the state can be recorded.
	}{
		"server_does_not_work":  {hangs: func(string, string) bool { return false }, wantPending: true},
		"store_does_not_answer": {hangs: func(string, string) bool { return true }},
		"store_does_not_answer_writes": {hangs: func(operation string, _ string) bool {
			return operation == "put" || operation == "transaction"
		}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cluster := restartCluster(t, "4", false, true)
				node, ids := cluster.nodes["node-1"], instancesOn(t, cluster, "node-1")
				began := time.Now()
				var firstStop time.Duration
				observing := observeStops(node, func(string) {
					if firstStop == 0 {
						firstStop = time.Since(began)
					}
				})
				cluster.put(t, types.KeyDesiredServiceTerminationGracePeriod(exclusiveService), "45s")
				node.nodeAgent.store = hangingStore{StateStore: cluster.store, hangs: testCase.hangs}

				node.nodeAgent.StopAllWorkloads(context.Background())

				if firstStop > 5*time.Second {
					t.Errorf("the first container was stopped after %s, want at most 5 s", firstStop)
				}
				assertAllStopped(t, node, ids)
				for instanceID, remaining := range observing.remaining {
					if periods, _ := node.runtime.stopsOf(instanceID); len(periods) != 1 || remaining < periods[0]+10*time.Second {
						t.Errorf("%s: periods %v with %s left, want one whole period", instanceID, periods, remaining)
					}
				}
				if testCase.wantPending {
					assertPending(t, cluster, ids, wantStoppingReason, "after the stop")
				}
			})
		})
	}
}

// TestStoppingAgentFitsServiceManagerLimit: spec service-traffic, "Everything takes as long as it may": no
// write or endpoint read is answered, the cleanup hangs, and a container needs the longest stop period.
func TestStoppingAgentFitsServiceManagerLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const loopWait, serviceManagerLimit, killWait = 5 * time.Second, 90 * time.Second, 10 * time.Second
		cluster := restartCluster(t, "2", false, true)
		node, ids := cluster.nodes["node-1"], instancesOn(t, cluster, "node-1")
		cluster.put(t, types.KeyDesiredServiceTerminationGracePeriod(exclusiveService), "10m")
		cluster.put(t, types.KeyDesiredServiceVolume(exclusiveService, attachRepairVolumeName), exclusiveMountPath)
		node.runtime.shutdownNeeds[ids[0]] = agentStopGraceLimit
		began := time.Now()
		var firstStop time.Duration
		observing := observeStops(node, func(string) { firstStop = time.Since(began) })
		release := make(chan struct{})
		defer close(release)
		cleanupTimes := make(chan time.Duration, 1) // a channel: the hanging cleanup goroutine outlives the stop
		node.nodeAgent.SetDataPlaneProvider(cleanupDataPlane{release: release,
			observe: func(string) { cleanupTimes <- time.Since(began) }})
		node.nodeAgent.store = hangingStore{StateStore: cluster.store, hangs: func(operation string, key string) bool {
			return operation == "put" || operation == "transaction" || key == types.ScanEndpoints
		}}

		node.nodeAgent.StopAllWorkloads(context.Background())

		cleanupBegan := time.Duration(-1)
		select {
		case cleanupBegan = <-cleanupTimes:
		default:
		}
		if cleanupBegan != 5*time.Second || firstStop != 10*time.Second {
			t.Errorf("cleanup began after %s and the stop after %s, want 5 s and 10 s", cleanupBegan, firstStop)
		}
		if total := loopWait + time.Since(began); total >= serviceManagerLimit {
			t.Errorf("the agent ended after %s, want less than %s", total, serviceManagerLimit)
		}
		periods, _ := node.runtime.stopsOf(ids[0])
		if len(periods) != 1 || periods[0] != agentStopGraceLimit || len(node.runtime.killed) != 0 {
			t.Errorf("periods %v, killed %v, want the whole %s", periods, node.runtime.killed, agentStopGraceLimit)
		}
		if remaining := observing.remaining[ids[0]]; remaining < agentStopGraceLimit+killWait {
			t.Errorf("the stop had %s left, want the period and the kill", remaining)
		}
		assertAllStopped(t, node, ids)
	})
}

// TestStoppingAgentWithoutEndpointsDoesNotWait: spec service-traffic, "Nothing to wait for".
func TestStoppingAgentWithoutEndpointsDoesNotWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := restartCluster(t, "2", false, false)
		node, ids := cluster.nodes["node-1"], instancesOn(t, cluster, "node-1")
		began := time.Now()

		node.nodeAgent.StopAllWorkloads(context.Background())

		if elapsed := time.Since(began); elapsed != 0 {
			t.Errorf("the stop waited %s although no instance had an endpoint", elapsed)
		}
		assertPending(t, cluster, ids, wantStoppingReason, "after the stop")
		assertAllStopped(t, node, ids)
	})
}

// TestStoppingAgentLeavesOtherStates: only a recorded running or starting state is replaced; a failed, stopped
// or backing-off instance keeps its state and its reason.
func TestStoppingAgentLeavesOtherStates(t *testing.T) {
	states := []types.InstanceState{types.InstanceFailed, types.InstanceStopped, types.InstanceCrashLoopBackoff,
		types.InstancePulling, types.InstancePending}
	for _, state := range states {
		t.Run(string(state), func(t *testing.T) {
			cluster := restartCluster(t, "2", false, false)
			node, instanceID := cluster.nodes["node-1"], instancesOn(t, cluster, "node-1")[0]
			cluster.put(t, types.KeyObservedInstanceState(instanceID), string(state))
			cluster.put(t, types.KeyObservedInstanceStatusReason(instanceID), "earlier")

			node.nodeAgent.StopAllWorkloads(context.Background())

			got := cluster.value(types.KeyObservedInstanceState(instanceID))
			if reason := cluster.value(types.KeyObservedInstanceStatusReason(instanceID)); got != string(state) || reason != "earlier" {
				t.Errorf("%q with reason %q, want %q unchanged", got, reason, state)
			}
		})
	}
}

// stopNode stops the node's agent in an orderly way and leaves it down.
func stopNode(t *testing.T, cluster *exclusiveCluster, nodeID string) {
	t.Helper()
	cluster.nodes[nodeID].nodeAgent.StopAllWorkloads(context.Background())
	cluster.nodes[nodeID].down = true
}

// startNode starts a new agent process on the node, without running a cycle.
func startNode(t *testing.T, cluster *exclusiveCluster, nodeID string) *exclusiveNode {
	t.Helper()
	node := cluster.restartAgent(t, nodeID)
	node.down = false
	return node
}

// TestPendingForAgentRestartIsNotReplaced: spec service-traffic, "Restart within the node's lease".
func TestPendingForAgentRestartIsNotReplaced(t *testing.T) {
	for name, stateful := range map[string]bool{"stateless": false, "stateful": true} {
		t.Run(name, func(t *testing.T) {
			cluster := restartCluster(t, "2", stateful, false)
			nodeID := cluster.value(types.KeyPlacementInstance(instanceIDs(t, cluster)[0]))
			before, ids := instanceIDs(t, cluster), instancesOn(t, cluster, nodeID)

			stopNode(t, cluster, nodeID)
			cluster.outpaceAgents(t)

			assertPending(t, cluster, ids, wantStoppingReason, "while the agent is down")
			if now := instanceIDs(t, cluster); !slices.Equal(now, before) {
				t.Errorf("instances %v, want %v: nothing is replaced", now, before)
			}
			startNode(t, cluster, nodeID)
			cluster.settle(t)
			if now := instanceIDs(t, cluster); !slices.Equal(now, before) {
				t.Errorf("instances after the start %v, want %v", now, before)
			}
			for _, instanceID := range ids {
				state := cluster.value(types.KeyObservedInstanceState(instanceID))
				if placed := cluster.value(types.KeyPlacementInstance(instanceID)); state != "running" || placed != nodeID {
					t.Errorf("%s is %q on %q, want running on %s", instanceID, state, placed, nodeID)
				}
			}
		})
	}
}

// TestInstancesOfAStoppedAgentAreReplaced: spec service-traffic, "The agent is not restarted": past the lease
// stateless instances are replaced, a stateful one waits for its node.
func TestInstancesOfAStoppedAgentAreReplaced(t *testing.T) {
	for name, stateful := range map[string]bool{"stateless": false, "stateful": true} {
		t.Run(name, func(t *testing.T) {
			cluster := restartCluster(t, "2", stateful, false)
			nodeID := cluster.value(types.KeyPlacementInstance(instanceIDs(t, cluster)[0]))
			before, lost := instanceIDs(t, cluster), instancesOn(t, cluster, nodeID)

			stopNode(t, cluster, nodeID)
			cluster.clockOffset = time.Hour
			cluster.settle(t)

			var running []string
			for _, instanceID := range instanceIDs(t, cluster) {
				placed := cluster.value(types.KeyPlacementInstance(instanceID))
				if cluster.value(types.KeyObservedInstanceState(instanceID)) == "running" && placed != nodeID {
					running = append(running, instanceID)
				}
			}
			if stateful {
				for _, instanceID := range lost {
					if placed := cluster.value(types.KeyPlacementInstance(instanceID)); placed != nodeID {
						t.Errorf("stateful %s moved to %q, want it to wait for %s", instanceID, placed, nodeID)
					}
				}
				if !slices.Equal(instanceIDs(t, cluster), before) {
					t.Errorf("stateful instances %v, want %v", instanceIDs(t, cluster), before)
				}
				return
			}
			if len(running) != 2 {
				t.Errorf("%v run on other nodes, want 2 (before %v)", running, before)
			}
		})
	}
}

// heldWatchStore keeps the events of every watch until it is released, as a slow projector sees them.
type heldWatchStore struct {
	store.StateStore
	release chan struct{} // release lets the held events through.
}

// Watch forwards the events only after release.
func (held heldWatchStore) Watch(ctx context.Context, key string, options store.WatchOption) (<-chan store.Event, error) {
	source, watchError := held.StateStore.Watch(ctx, key, options)
	if watchError != nil {
		return nil, watchError
	}
	forwarded := make(chan store.Event)
	go func() {
		var kept []store.Event
		release := held.release
		for {
			var next chan store.Event
			var first store.Event
			if release == nil && len(kept) > 0 {
				next, first = forwarded, kept[0]
			}
			select {
			case <-ctx.Done():
				return
			case <-release:
				release = nil
			case event, open := <-source:
				if !open {
					source = nil
					continue
				}
				kept = append(kept, event)
			case next <- first:
				kept = kept[1:]
			}
		}
	}()
	return forwarded, nil
}

// TestAgentRestartReasonIsInTheEvents: spec service-traffic, "What operators see": the events name the reason,
// also when the instance has started again before they are written.
func TestAgentRestartReasonIsInTheEvents(t *testing.T) {
	for name, testCase := range map[string]struct {
		interrupt func(t *testing.T, cluster *exclusiveCluster, ids []string) // interrupt ends the first agent.
		want      string                                                      // want is the reason in the events.
	}{
		"stopping": {want: wantStoppingReason, interrupt: func(t *testing.T, cluster *exclusiveCluster, _ []string) {
			stopNode(t, cluster, "node-1")
		}},
		"found_missing": {want: wantStartReason, interrupt: func(t *testing.T, cluster *exclusiveCluster, ids []string) {
			for _, instanceID := range ids {
				if stopError := cluster.nodes["node-1"].runtime.SimulatorRuntime.Stop(t.Context(), instanceID); stopError != nil {
					t.Fatal(stopError)
				}
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cluster := restartCluster(t, "2", false, false)
				ids := instancesOn(t, cluster, "node-1")
				eventLog := types.NewEventLog(cluster.store, 100)
				release := make(chan struct{})
				projector := controllers.NewEventProjector(heldWatchStore{StateStore: cluster.store, release: release}, eventLog)
				ctx, cancel := context.WithCancel(context.Background())
				projectorEnded := make(chan struct{})
				go func() { defer close(projectorEnded); _ = projector.Run(ctx) }()
				defer func() { cancel(); <-projectorEnded }()
				synctest.Wait()

				testCase.interrupt(t, cluster, ids)
				startNode(t, cluster, "node-1")
				cluster.settle(t)
				close(release)
				synctest.Wait()

				events, queryError := eventLog.Query(ctx, "instance.pending", 100)
				if queryError != nil {
					t.Fatal(queryError)
				}
				for _, instanceID := range ids {
					if !slices.ContainsFunc(events, func(event types.SystemEvent) bool {
						return strings.HasSuffix(event.Target, instanceID) && strings.Contains(event.Detail, testCase.want)
					}) {
						t.Errorf("no instance.pending event of %s names %q: %+v", instanceID, testCase.want, events)
					}
				}
			})
		})
	}
}
