// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// long_stop_harness_test.go runs an agent's loop beside the test, on the exclusive-volume harness, so that a
// test can change what is placed on the machine while a stop is under way (M381, Flow 50).
package agent

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/types"
)

const (
	// longStopService is the service without a volume whose instances take long to stop.
	longStopService = "slow"

	// quickService is the service without a volume and without a stop period.
	quickService = "web"

	// longStopPeriod is the termination_grace_period of longStopService; no test waits for its end.
	longStopPeriod = 600 * time.Second

	// longStopLoopInterval is the loop's tick in these tests, so that many cycles run during a stop.
	longStopLoopInterval = 50 * time.Millisecond

	// longStopSetupLimit is how long a test waits for what is no bound of a requirement.
	longStopSetupLimit = 5 * time.Second

	// longStopOthersLimit is how long another instance may take to start or stop during a long stop.
	longStopOthersLimit = 3 * time.Second

	// longStopAgentEndLimit is how long the agent's loop may take to end.
	longStopAgentEndLimit = 6 * time.Second

	// longStopPollInterval is how often a condition is looked at.
	longStopPollInterval = 10 * time.Millisecond
)

// eventuallyWithin reports whether the condition holds within the limit, which is not stretched in CI: the
// limit is what the requirement states.
func eventuallyWithin(limit time.Duration, condition func() bool) bool {
	deadline := time.After(limit)
	poll := time.NewTicker(longStopPollInterval)
	defer poll.Stop()
	for !condition() {
		select {
		case <-deadline:
			return condition()
		case <-poll.C:
		}
	}
	return true
}

// holdsFor reports whether the condition holds every time it is looked at during the duration.
func holdsFor(duration time.Duration, condition func() bool) bool {
	return !eventuallyWithin(duration, func() bool { return !condition() })
}

// newLongStopCluster returns a one-node cluster with the service that stops slowly and the quick one.
func newLongStopCluster(t *testing.T) (*exclusiveCluster, *exclusiveNode) {
	t.Helper()
	cluster := newExclusiveCluster(t, true, volumeGateNodeID)
	cluster.put(t, types.KeyDesiredServiceImage(longStopService), exclusiveImage)
	cluster.put(t, types.KeyDesiredServiceImage(quickService), exclusiveImage)
	cluster.put(t, types.KeyDesiredServiceTerminationGracePeriod(longStopService), longStopPeriod.String())
	return cluster, cluster.nodes[volumeGateNodeID]
}

// placeInstance adds a pending instance of the service and places it on the node.
func (cluster *exclusiveCluster) placeInstance(t *testing.T, instanceID string, service string) {
	t.Helper()
	instance := types.Instance{ID: instanceID, Service: service, State: types.InstancePending}
	if writeError := types.WriteInstance(context.Background(), cluster.store, instance); writeError != nil {
		t.Fatal(writeError)
	}
	cluster.placeAgain(t, instanceID)
}

// placeAgain writes only the instance's placement on the node, as a scheduler does for a known ID.
func (cluster *exclusiveCluster) placeAgain(t *testing.T, instanceID string) {
	t.Helper()
	placement := types.Placement{InstanceID: instanceID, NodeID: volumeGateNodeID}
	if _, writeError := types.WritePlacement(context.Background(), cluster.store, placement); writeError != nil {
		t.Fatal(writeError)
	}
}

// state returns the instance's recorded state.
func (cluster *exclusiveCluster) state(instanceID string) types.InstanceState {
	return types.InstanceState(cluster.value(types.KeyObservedInstanceState(instanceID)))
}

// waitUntilRunning waits until the instance has a container and is recorded as running.
func (cluster *exclusiveCluster) waitUntilRunning(t *testing.T, node *exclusiveNode, instanceID string) {
	t.Helper()
	waitFor(t, longStopSetupLimit, instanceID+" running", func() bool {
		return node.runtime.isRunning(instanceID) && cluster.state(instanceID) == types.InstanceRunning
	})
}

// endsAfter makes the instance's container take the duration to end after its stop signal; longer than the
// stop period means that it ignores the signal.
func (recording *intervalRuntime) endsAfter(instanceID string, duration time.Duration) {
	recording.mutex.Lock()
	defer recording.mutex.Unlock()
	recording.shutdownNeeds[instanceID] = duration
}

// ignoreStopSignal makes the instance's container ignore its stop signal.
func (recording *intervalRuntime) ignoreStopSignal(instanceID string) {
	recording.endsAfter(instanceID, 2*longStopPeriod)
}

// gracefulStopCount returns how many stops with a grace period the instance has had.
func (recording *intervalRuntime) gracefulStopCount(instanceID string) int {
	periods, _ := recording.stopsOf(instanceID)
	return len(periods)
}

// killedInstances returns the containers that were stopped with less time than they need.
func (recording *intervalRuntime) killedInstances() []string {
	recording.mutex.Lock()
	defer recording.mutex.Unlock()
	return slices.Clone(recording.killed)
}

// agentLoop is an agent's Run beside the test.
type agentLoop struct {
	cancel context.CancelFunc // cancel asks the agent to stop.
	ended  chan struct{}      // ended is closed when Run has returned.
}

// runAgentLoop runs the agent until the test ends it, or until the test ends.
func runAgentLoop(t *testing.T, nodeAgent *Agent) *agentLoop {
	t.Helper()
	nodeAgent.interval = longStopLoopInterval
	ctx, cancel := context.WithCancel(context.Background())
	loop := &agentLoop{cancel: cancel, ended: make(chan struct{})}
	go func() {
		defer close(loop.ended)
		_ = nodeAgent.Run(ctx)
	}()
	t.Cleanup(func() { loop.end(t) })
	return loop
}

// end asks the agent to stop and waits for Run to return.
func (loop *agentLoop) end(t *testing.T) {
	t.Helper()
	loop.cancel()
	select {
	case <-loop.ended:
	case <-time.After(longStopAgentEndLimit):
		t.Errorf("the agent's loop did not end within %s", longStopAgentEndLimit)
	}
}

// scriptedRuntime is the interval runtime whose hooks and stops a test can hold up or fail.
type scriptedRuntime struct {
	*intervalRuntime               // intervalRuntime runs the workloads and records the stops.
	plainStopDelay   time.Duration // plainStopDelay is how long a stop without a grace period takes.
	hookStarted      chan struct{} // hookStarted is closed when the first hook runs.
	hookRelease      chan struct{} // hookRelease, when closed, lets the hooks end; nil lets them end at once.
	stopDuration     time.Duration // stopDuration is how long each failing stop takes.
	scriptMutex      sync.Mutex    // scriptMutex guards the fields below.
	failingStops     int           // failingStops is how many graceful stops still end with an error.
	hookRuns         int           // hookRuns counts the hooks.
	attemptsBegun    []time.Time   // attemptsBegun is when each graceful stop began.
	attemptsEnded    []time.Time   // attemptsEnded is when each failing stop ended.
}

// useScriptedRuntime replaces the node's agent by one on a scripted runtime over the same containers.
func (cluster *exclusiveCluster) useScriptedRuntime(node *exclusiveNode) *scriptedRuntime {
	scripted := &scriptedRuntime{intervalRuntime: node.runtime, hookStarted: make(chan struct{})}
	provider := node.nodeAgent.storageProvider
	node.nodeAgent = New(volumeGateNodeID, cluster.store, scripted)
	node.nodeAgent.SetStorageProvider(provider)
	return scripted
}

// Exec counts the hook and holds it until it is released.
func (scripted *scriptedRuntime) Exec(ctx context.Context, instanceID string, execSpec runtime.ExecSpec) error {
	scripted.scriptMutex.Lock()
	scripted.hookRuns++
	first := scripted.hookRuns == 1
	scripted.scriptMutex.Unlock()
	if first {
		close(scripted.hookStarted)
	}
	if scripted.hookRelease == nil {
		return nil
	}
	select {
	case <-scripted.hookRelease:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Stop takes plainStopDelay, then stops.
func (scripted *scriptedRuntime) Stop(ctx context.Context, instanceID string) error {
	select {
	case <-time.After(scripted.plainStopDelay):
	case <-ctx.Done():
		return ctx.Err()
	}
	return scripted.intervalRuntime.Stop(ctx, instanceID)
}

// StopWithGracePeriod records the attempt; a failing one takes stopDuration and leaves the container.
func (scripted *scriptedRuntime) StopWithGracePeriod(ctx context.Context, instanceID string, gracePeriod time.Duration) error {
	scripted.scriptMutex.Lock()
	scripted.attemptsBegun = append(scripted.attemptsBegun, time.Now())
	failing := scripted.failingStops > 0
	scripted.failingStops--
	scripted.scriptMutex.Unlock()
	if !failing {
		return scripted.intervalRuntime.StopWithGracePeriod(ctx, instanceID, gracePeriod)
	}
	scripted.mutex.Lock()
	scripted.gracePeriods[instanceID] = append(scripted.gracePeriods[instanceID], gracePeriod)
	scripted.mutex.Unlock()
	select {
	case <-time.After(scripted.stopDuration):
	case <-ctx.Done():
		return ctx.Err()
	}
	scripted.scriptMutex.Lock()
	defer scripted.scriptMutex.Unlock()
	scripted.attemptsEnded = append(scripted.attemptsEnded, time.Now())
	return context.DeadlineExceeded
}

// attempts returns when the graceful stops began and the failing ones ended, and how many hooks ran.
func (scripted *scriptedRuntime) attempts() ([]time.Time, []time.Time, int) {
	scripted.scriptMutex.Lock()
	defer scripted.scriptMutex.Unlock()
	return slices.Clone(scripted.attemptsBegun), slices.Clone(scripted.attemptsEnded), scripted.hookRuns
}
