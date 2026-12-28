// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"context"
	"sync"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// stopControllersTimeout is the longest to wait for the runner to shut down
// before giving up. Prevents deadlock if a controller hangs.
const stopControllersTimeout = 10 * time.Second

// HARunner is a high-availability controller runner that integrates leader
// election with the reconciliation loop. Multiple HARunner instances can run
// on different control-plane nodes — only the elected leader actively
// reconciles. When leadership changes, controllers are started or stopped
// automatically.
//
// Controllers remain stateless: all state lives in the shared fact store.
// Failover is automatic — when a leader dies, its lease expires, a standby
// acquires leadership, and controllers resume from current store state.
type HARunner struct {
	// factStore is the shared state store.
	factStore store.StateStore
	// controllers are the reconciliation controllers to run.
	controllers []Controller
	// election manages leader lease acquisition and renewal.
	election *LeaderElection
	// metrics collects reconciliation performance data.
	metrics *MetricsCollector
	// runner is the active controller runner (nil when not leader).
	runner *Runner
	// cancelRunner stops the active controller runner.
	cancelRunner context.CancelFunc
	// eventLog is an optional event log passed to the inner runner.
	eventLog *types.EventLog
	// runnerDone is closed when the runner goroutine exits, signaling
	// that all controller goroutines have terminated.
	runnerDone chan struct{}
	// leadershipPrecondition runs, retried with preconditionBackoff, each time
	// this node becomes leader, before the controllers start (required, R5-I1).
	leadershipPrecondition ControllerPrecondition
	// preconditionBackoff is the retry back-off of leadershipPrecondition;
	// tests use short delays.
	preconditionBackoff preconditionRetryBackoff
	mutex               sync.Mutex
}

// SetEventLog attaches an event log to the HA runner. When the runner becomes
// leader, it passes this log to the inner Runner so the event projector starts.
func (haRunner *HARunner) SetEventLog(eventLog *types.EventLog) {
	haRunner.eventLog = eventLog
}

// NewHARunner creates a high-availability runner for the given controllers.
// The nodeID identifies this control-plane replica; only the elected leader
// runs controllers, each time after leadershipPrecondition succeeds. The
// precondition is required: a nil Check panics (a wiring error, R5-I1).
func NewHARunner(
	factStore store.StateStore,
	nodeID string,
	metrics *MetricsCollector,
	leadershipPrecondition ControllerPrecondition,
	controllerList ...Controller,
) *HARunner {
	if leadershipPrecondition.Check == nil {
		panic("controllers: NewHARunner needs a leadership precondition (got a nil Check)")
	}
	haRunner := &HARunner{
		factStore:              factStore,
		controllers:            controllerList,
		metrics:                metrics,
		leadershipPrecondition: leadershipPrecondition,
		preconditionBackoff:    defaultPreconditionRetryBackoff(),
	}

	haRunner.election = NewLeaderElection(factStore, LeaderElectionConfig{
		NodeID:     nodeID,
		OnAcquired: haRunner.startControllers,
		OnLost:     haRunner.stopControllers,
		OnStopping: haRunner.stopControllersWithin,
		OlderServers: func(ctx context.Context) ([]string, error) {
			return security.OlderServers(ctx, factStore, nodeID)
		},
	})

	return haRunner
}

// Run runs the leader election until ctx is cancelled; the leader runs the controllers. It returns
// ErrControllersStillRunning when they did not end and the process has to end (M377).
func (haRunner *HARunner) Run(ctx context.Context) error {
	haRunner.awaitPendingOperation()
	return haRunner.election.Run(ctx)
}

// awaitPendingOperation blocks until any in-flight start/stop completes.
func (haRunner *HARunner) awaitPendingOperation() {
	haRunner.mutex.Lock()
	defer haRunner.mutex.Unlock()
}

// IsLeader returns whether this node is the active leader.
func (haRunner *HARunner) IsLeader() bool {
	return haRunner.election.IsLeader()
}

// Metrics returns the metrics collector for this runner.
func (haRunner *HARunner) Metrics() *MetricsCollector {
	return haRunner.metrics
}

// startControllers is called when this node acquires leadership. In a
// background goroutine it runs the leadership precondition, retried with
// back-off, and only then the controllers (M243 D9). Never blocks the
// election loop.
func (haRunner *HARunner) startControllers() {
	haRunner.mutex.Lock()
	defer haRunner.mutex.Unlock()

	if haRunner.cancelRunner != nil {
		return
	}

	// Leadership loss cancels this context: it ends the precondition retry, or
	// the controllers once they run.
	controllerCtx, cancelFunc := context.WithCancel(context.Background())
	haRunner.cancelRunner = cancelFunc

	controllerRunner := NewRunner(haRunner.factStore, haRunner.controllers...)
	controllerRunner.SetMetricsCollector(haRunner.metrics)
	if haRunner.eventLog != nil {
		controllerRunner.SetEventLog(haRunner.eventLog)
	}
	haRunner.runner = controllerRunner
	runnerDone := make(chan struct{})
	haRunner.runnerDone = runnerDone
	go func() {
		defer close(runnerDone)
		runAfterPreconditionSucceeds(controllerCtx, haRunner.leadershipPrecondition, haRunner.preconditionBackoff, func() {
			logging.Default().Info("controllers started (leader)", "component", "ha-runner")
			if err := controllerRunner.Run(controllerCtx); err != nil && controllerCtx.Err() == nil {
				logging.Default().Error("controller error", "component", "ha-runner", "error", err.Error())
			}
		})
	}()
}

// stopControllers is called when this node loses leadership. It cancels the
// controllers and waits for them, so that they no longer commit when the new
// leader starts its own.
func (haRunner *HARunner) stopControllers() {
	haRunner.stopControllersWithin(stopControllersTimeout)
}

// stopControllersWithin cancels the controllers and waits at most stopWait for all of their
// goroutines; it reports whether they ended (true also when none ran).
func (haRunner *HARunner) stopControllersWithin(stopWait time.Duration) bool {
	haRunner.mutex.Lock()
	defer haRunner.mutex.Unlock()

	if haRunner.cancelRunner == nil {
		return true
	}
	haRunner.cancelRunner()
	ended := true
	select {
	case <-haRunner.runnerDone:
		logging.Default().Info("controllers stopped", "component", "ha-runner")
	case <-time.After(stopWait):
		ended = false
		logging.Default().Error("controllers did not stop in time", "component", "ha-runner", "waited", stopWait.String())
	}
	haRunner.cancelRunner = nil
	haRunner.runner = nil
	haRunner.runnerDone = nil
	return ended
}
