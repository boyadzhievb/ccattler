// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"context"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/agent"
	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/network"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// held is one step of the shutdown that waits until the test releases it.
type held struct {
	begun   chan struct{} // begun is closed when the step starts.
	release chan struct{} // release lets the step end.
}

// wait marks the step begun and holds it.
func (step held) wait() {
	close(step.begun)
	<-step.release
}

// slowDataPlane is a data plane whose cleanup is held.
type slowDataPlane struct {
	network.DataPlaneProvider
	cleanup held // cleanup holds Cleanup.
}

// ReconcileVIPDataPlane does nothing.
func (slow slowDataPlane) ReconcileVIPDataPlane(context.Context, []network.ServiceVIPConfig) error {
	return nil
}

// ReconcileRouteDataPlane does nothing.
func (slow slowDataPlane) ReconcileRouteDataPlane(context.Context, []network.RouteDataPlaneConfig) error {
	return nil
}

// Cleanup is held.
func (slow slowDataPlane) Cleanup(context.Context) error {
	slow.cleanup.wait()
	return nil
}

// slowStopRuntime holds the stop.
type slowStopRuntime struct {
	*runtime.SimulatorRuntime
	stop held // stop holds the stop of the one container.
}

// Stop holds, then stops.
func (slow slowStopRuntime) Stop(ctx context.Context, instanceID string) error {
	slow.stop.wait()
	return slow.SimulatorRuntime.Stop(ctx, instanceID)
}

// StopWithGracePeriod is the same held stop.
func (slow slowStopRuntime) StopWithGracePeriod(ctx context.Context, instanceID string, _ time.Duration) error {
	return slow.Stop(ctx, instanceID)
}

// TestShutdownLongerThanTheLeaseIsNotAMachineLoss: between the end of Run and the end of the shutdown, a slow
// data plane cleanup and a slow stop included, no heartbeat is missing for longer than the lease, so the node is
// never taken as unreachable; afterwards the heartbeats end.
func TestShutdownLongerThanTheLeaseIsNotAMachineLoss(t *testing.T) {
	const lease = 200 * time.Millisecond
	ctx := context.Background()
	factStore := store.NewMemoryStore()
	t.Cleanup(func() { _ = factStore.Close() })
	if writeError := types.WriteNode(ctx, factStore, types.Node{ID: "node-1", State: types.NodeAlive}); writeError != nil {
		t.Fatal(writeError)
	}
	newHeld := func() held { return held{begun: make(chan struct{}), release: make(chan struct{})} }
	runtimeAdapter := slowStopRuntime{SimulatorRuntime: runtime.NewSimulatorRuntime(), stop: newHeld()}
	if startError := runtimeAdapter.Start(ctx, runtime.Spec{ID: "db-aaaa", Image: "postgres:16"}); startError != nil {
		t.Fatal(startError)
	}
	if _, writeError := types.WritePlacement(ctx, factStore, types.Placement{InstanceID: "db-aaaa", NodeID: "node-1"}); writeError != nil {
		t.Fatal(writeError)
	}
	dataPlane := slowDataPlane{cleanup: newHeld()}
	nodeAgent := agent.New("node-1", factStore, runtimeAdapter)
	nodeAgent.SetHeartbeatInterval(10 * time.Millisecond)
	nodeAgent.SetDataPlaneProvider(dataPlane)
	runContext, stopRun := context.WithCancel(ctx)
	runEnded := make(chan struct{})
	go func() { defer close(runEnded); _ = nodeAgent.Run(runContext) }()
	stopRun()
	<-runEnded
	shutdownEnded := make(chan struct{})
	go func() { defer close(shutdownEnded); performAgentShutdownCleanup(nodeAgent, runtimeAdapter) }()

	failureController := controllers.NewNodeFailureController()
	failureController.LeaseTimeout = lease
	for _, step := range []held{dataPlane.cleanup, runtimeAdapter.stop} {
		<-step.begun
		assertNotLost(t, factStore, failureController, 3*lease)
		close(step.release)
	}
	<-shutdownEnded
	last, _ := factStore.Get(ctx, types.KeyLeaseNode("node-1"))
	<-time.After(lease)
	if after, _ := factStore.Get(ctx, types.KeyLeaseNode("node-1")); string(after.Value) != string(last.Value) {
		t.Error("heartbeats go on after the shutdown")
	}
}

// assertNotLost runs the node failure controller for the duration and fails as soon as it would act.
func assertNotLost(t *testing.T, factStore store.StateStore, failureController *controllers.NodeFailureController, duration time.Duration) {
	t.Helper()
	check := time.NewTicker(20 * time.Millisecond)
	defer check.Stop()
	for deadline := time.After(duration); ; {
		select {
		case <-deadline:
			return
		case <-check.C:
			facts, _ := factStore.Scan(context.Background(), "")
			if changes, _ := failureController.Reconcile(context.Background(), facts); len(changes) != 0 {
				t.Errorf("the node is taken as lost during its own shutdown: %s", changes[0].Key)
				return
			}
		}
	}
}

// recordingDataPlane says what the instance was shown as when the rules were removed.
type recordingDataPlane struct {
	slowDataPlane
	stateAtCleanup *string          // stateAtCleanup receives the instance's state at the removal.
	factStore      store.StateStore // factStore holds the state.
}

// Cleanup records the state.
func (recording recordingDataPlane) Cleanup(ctx context.Context) error {
	if fact, readError := recording.factStore.Get(ctx, types.KeyObservedInstanceState("db-aaaa")); readError == nil {
		*recording.stateAtCleanup = string(fact.Value)
	}
	return nil
}

// TestStoppingAgentLeavesServicesBeforeTheNetworkIsRemoved: spec service-traffic, "Order of the stop", on the
// command's own shutdown: the instance is pending before the node's network rules are removed (M379).
func TestStoppingAgentLeavesServicesBeforeTheNetworkIsRemoved(t *testing.T) {
	ctx := context.Background()
	factStore := store.NewMemoryStore()
	t.Cleanup(func() { _ = factStore.Close() })
	runtimeAdapter := runtime.NewSimulatorRuntime()
	if startError := runtimeAdapter.Start(ctx, runtime.Spec{ID: "db-aaaa", Image: "postgres:16"}); startError != nil {
		t.Fatal(startError)
	}
	if _, writeError := types.WritePlacement(ctx, factStore, types.Placement{InstanceID: "db-aaaa", NodeID: "node-1"}); writeError != nil {
		t.Fatal(writeError)
	}
	if _, writeError := factStore.Put(ctx, types.KeyObservedInstanceState("db-aaaa"), []byte(types.InstanceRunning)); writeError != nil {
		t.Fatal(writeError)
	}
	stateAtCleanup := ""
	nodeAgent := agent.New("node-1", factStore, runtimeAdapter)
	nodeAgent.SetDataPlaneProvider(recordingDataPlane{stateAtCleanup: &stateAtCleanup, factStore: factStore})

	performAgentShutdownCleanup(nodeAgent, runtimeAdapter)

	if stateAtCleanup != string(types.InstancePending) {
		t.Errorf("the instance was %q when the network rules were removed, want pending", stateAtCleanup)
	}
}
