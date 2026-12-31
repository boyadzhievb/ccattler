// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// running_stops.go runs stops beside the agent's loop (M381, Flow 50). The loop decides how an instance is
// stopped and takes up the result; only the pre_stop hook and the runtime's stop run in a goroutine, which
// gets values only and writes nothing but the outcome of its own entry.
package agent

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/types"
)

const (
	// sharedStopWaitLimit is how long a cycle waits, in all, for the stops it began.
	sharedStopWaitLimit = time.Second

	// agentEndStopsWaitLimit is how long the ending loop waits for the stops it cancelled; the service that
	// runs the agent gives the loop 5 s.
	agentEndStopsWaitLimit = 3 * time.Second

	// preStopHook is the hook that runs before a container is stopped.
	preStopHook = "pre_stop"

	// postStartHook is the hook that runs after a container was started.
	postStartHook = "post_start"
)

// errStopUnderWay marks the answer about a container whose stop has not ended yet: nothing follows it.
var errStopUnderWay = errors.New("the container is being stopped")

// stopUnderWayError is errStopUnderWay with the latest time of the container's end.
type stopUnderWayError struct {
	deadline time.Time // deadline is when the container is killed at the latest.
}

// Error says that the container is being stopped and until when.
func (underWay stopUnderWayError) Error() string {
	return "it is being stopped, " + types.KillDeadlinePhrase(underWay.deadline)
}

// Is makes errors.Is recognise errStopUnderWay.
func (underWay stopUnderWayError) Is(target error) bool { return target == errStopUnderWay }

// runningStop is a stop beside the loop, from its beginning until the loop has taken up its result.
type runningStop struct {
	gracePeriod time.Duration      // gracePeriod is the time between the stop signal and the kill.
	retried     bool               // retried is true when an earlier attempt set the kill deadline.
	deadline    time.Time          // deadline is when the container is killed at the latest, hook included.
	begunCycle  uint64             // begunCycle is the reconciliation cycle that began it.
	cancel      context.CancelFunc // cancel ends the goroutine's context.
	onRemoved   func()             // onRemoved runs in the loop once a restart in place has its removal confirmed.
	ended       chan struct{}      // ended is closed by the goroutine after it wrote the two fields below.
	started     time.Time          // started is when the runtime's stop began, after the hook.
	outcome     error              // outcome is what the runtime's stop returned.
}

// hasEnded reports whether the goroutine has left its result.
func (stop *runningStop) hasEnded() bool {
	select {
	case <-stop.ended:
		return true
	default:
		return false
	}
}

// underWay is the error that stands for the result while there is none.
func (stop *runningStop) underWay() error { return stopUnderWayError{deadline: stop.deadline} }

// stopOrder is everything the goroutine of a stop gets to work with.
type stopOrder struct {
	nodeID      string        // nodeID names the agent in the logs.
	instanceID  string        // instanceID is the instance to stop.
	hookCommand string        // hookCommand is the pre_stop hook to run first; empty for none.
	gracePeriod time.Duration // gracePeriod is the time between the stop signal and the kill.
	graceful    bool          // graceful is false for an immediate kill.
}

// carryOutStop runs the hook and the runtime's stop, leaves the result in the entry and wakes the loop.
func carryOutStop(ctx context.Context, runtimeAdapter runtime.Runtime, order stopOrder, stop *runningStop, wake chan<- struct{}) {
	defer func() {
		stop.cancel()
		close(stop.ended)
		select {
		case wake <- struct{}{}:
		default:
		}
	}()
	if order.hookCommand != "" {
		runLifecycleHook(ctx, runtimeAdapter, order.nodeID, order.instanceID, preStopHook, order.hookCommand)
	}
	stop.started = time.Now()
	stop.outcome = stopContainer(ctx, runtimeAdapter, order.instanceID, order.gracePeriod, order.graceful)
}

// ensureStopBegun returns the instance's stop beside the loop, beginning one when there is none. A first
// attempt gets the period due, a later one the time left of the first one's (M358); all is read here.
func (nodeAgent *Agent) ensureStopBegun(ctx context.Context, instanceID string, serviceName string, hookCommand string) *runningStop {
	if stop := nodeAgent.runningStops[instanceID]; stop != nil {
		return stop
	}
	order := stopOrder{nodeID: nodeAgent.nodeID, instanceID: instanceID, hookCommand: hookCommand}
	stop := &runningStop{begunCycle: nodeAgent.reconcileCycleCount, ended: make(chan struct{})}
	if failed := nodeAgent.failedStops[instanceID]; failed != nil && !failed.killDeadline.IsZero() {
		stop.retried = true
		order.gracePeriod, order.graceful = max(0, time.Until(failed.killDeadline)), true
	} else {
		order.gracePeriod, order.graceful = nodeAgent.stopGracePeriod(ctx, instanceID, serviceName, nodeAgent.currentReadings())
	}
	stop.gracePeriod = order.gracePeriod
	stop.deadline = time.Now().Add(order.gracePeriod)
	if hookCommand != "" {
		stop.deadline = stop.deadline.Add(lifecycleHookTimeout)
	}
	stopContext, cancelStop := context.WithCancel(context.WithoutCancel(ctx))
	stop.cancel = cancelStop
	nodeAgent.runningStops[instanceID] = stop
	nodeAgent.invalidateContainerMounts()
	go carryOutStop(stopContext, nodeAgent.runtime, order, stop, nodeAgent.stopEnded)
	return stop
}

// awaitStopsTogether gives the cycle its shared wait and has its passes begin stops without waiting; the
// returned function ends that. Outside it a call waits for its single stop itself: only tests do that, never
// production stop handling, the agent's own stop (stopInParallel) included.
func (nodeAgent *Agent) awaitStopsTogether() func() {
	nodeAgent.stopWaitLeft, nodeAgent.stopsAwaitedTogether = sharedStopWaitLimit, true
	return func() { nodeAgent.stopWaitLeft, nodeAgent.stopsAwaitedTogether = sharedStopWaitLimit, false }
}

// awaitStops waits for those of the stops that this cycle began, within what is left of its shared wait.
func (nodeAgent *Agent) awaitStops(ctx context.Context, stops ...*runningStop) {
	if nodeAgent.stopWaitLeft <= 0 {
		return
	}
	began := time.Now()
	limit := time.NewTimer(nodeAgent.stopWaitLeft)
	defer limit.Stop()
	for _, stop := range stops {
		if stop.begunCycle != nodeAgent.reconcileCycleCount {
			continue
		}
		select {
		case <-stop.ended:
		case <-ctx.Done():
			return
		case <-limit.C:
			nodeAgent.stopWaitLeft = 0
			return
		}
	}
	nodeAgent.stopWaitLeft -= time.Since(began)
}

// takeUpStop forgets an ended stop and returns its result. The first attempt that reached the container sets
// the kill deadline; one that did not changes nothing (M358).
func (nodeAgent *Agent) takeUpStop(instanceID string, stop *runningStop) error {
	delete(nodeAgent.runningStops, instanceID)
	nodeAgent.invalidateContainerMounts()
	if !stop.retried && !runtime.StopNotAttempted(stop.outcome) {
		nodeAgent.failedStop(instanceID).killDeadline = stop.started.Add(stop.gracePeriod) // forgotten once confirmed gone
	}
	return stop.outcome
}

// stopAheadOfStart waits for the stop of the instance's own earlier container before the start that follows
// it in the same cycle, and confirms the removal (M381 D3).
func (nodeAgent *Agent) stopAheadOfStart(ctx context.Context, instanceID string, serviceName string) error {
	if nodeAgent.deferredStopError(instanceID) == nil {
		nodeAgent.awaitStops(ctx, nodeAgent.ensureStopBegun(ctx, instanceID, serviceName, ""))
	}
	return nodeAgent.stopAndConfirm(ctx, instanceID, serviceName)
}

// followRunningStop is the cycle's whole treatment of a placed instance with a stop beside the loop: it is
// neither started nor reported as running until its container is confirmed gone (M381 D5).
func (nodeAgent *Agent) followRunningStop(ctx context.Context, instanceInfo placedInstanceInfo, stop *runningStop) {
	if instanceInfo.incarnation.unreadable {
		return // nothing is published without it (M339)
	}
	if !stop.hasEnded() {
		nodeAgent.publishBeingStopped(ctx, instanceInfo, stop)
		return
	}
	nodeAgent.removeBeforeRestart(ctx, instanceInfo)
}

// publishBeingStopped takes an instance that stays here out of service and says until when its old container
// is there (M381 D6).
func (nodeAgent *Agent) publishBeingStopped(ctx context.Context, instanceInfo placedInstanceInfo, stop *runningStop) {
	nodeAgent.publishRefusalReason(ctx, instanceInfo, types.BeingStoppedReason(stop.deadline))
}

// isBeingStopped reports whether the instance has a stop beside the loop that is not taken up yet.
func (nodeAgent *Agent) isBeingStopped(instanceID string) bool {
	return nodeAgent.runningStops[instanceID] != nil
}

// mayHaveContainer reports whether the instance has a container in the cycle's listing or is still being
// stopped: what a cleanup then leaves alone (M381 D2).
func (nodeAgent *Agent) mayHaveContainer(view cycleView, instanceID string) bool {
	return view.hasContainer(instanceID) || nodeAgent.isBeingStopped(instanceID)
}

// instancesToKeep returns the instances the cycle's later sweeps leave alone: those placed here and those
// still being stopped (M381 D2).
func (nodeAgent *Agent) instancesToKeep(placedByID map[string]bool) map[string]bool {
	keptByID := maps.Clone(placedByID)
	for instanceID := range nodeAgent.runningStops {
		keptByID[instanceID] = true
	}
	return keptByID
}

// stoppingInstances returns a copy of the IDs with a stop beside the loop, safe to read from any goroutine.
func (nodeAgent *Agent) stoppingInstances() map[string]bool {
	stopping := make(map[string]bool, len(nodeAgent.runningStops))
	for instanceID := range nodeAgent.runningStops {
		stopping[instanceID] = true
	}
	return stopping
}

// endStops ends the context of every stop beside the loop and waits for them, at most agentEndStopsWaitLimit:
// the agent's own stop then stops their containers like all others (M381 D7).
func (nodeAgent *Agent) endStops() {
	for _, stop := range nodeAgent.runningStops {
		stop.cancel()
	}
	limit := time.NewTimer(agentEndStopsWaitLimit)
	defer limit.Stop()
	for _, instanceID := range slices.Sorted(maps.Keys(nodeAgent.runningStops)) {
		select {
		case <-nodeAgent.runningStops[instanceID].ended:
		case <-limit.C:
			logging.Default().Warn("stops have not ended, the agent's own stop goes on beside them", "agent", nodeAgent.nodeID)
			return
		}
	}
}
