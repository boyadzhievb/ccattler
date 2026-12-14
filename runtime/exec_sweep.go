// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// exec_sweep.go runs the termination sweep of one exec so the stop sequence
// never waits for it past the cleanup deadline (M311 D6, bounded sweep): a sweep
// that blocks in the kernel is abandoned, and the processes it already stopped
// still receive SIGKILL.
package runtime

import (
	"sort"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// execSweepControl records what a sweep stopped and lets the stop sequence abandon it. Every signal goes
// through it under its mutex, so after abandonment the sweep sends nothing new.
type execSweepControl struct {
	mutex        sync.Mutex     // mutex serializes signals, the stopped record and abandonment
	stoppedTicks map[int]uint64 // stoppedTicks maps each process the sweep stopped to the start time it verified
	abandoned    bool           // abandoned is true once the stop sequence left the sweep behind
	killed       bool           // killed is true once the stopped processes received SIGKILL
}

// newExecSweepControl returns a control with nothing stopped.
func newExecSweepControl() *execSweepControl {
	return &execSweepControl{stoppedTicks: map[int]uint64{}}
}

// isAbandoned reports whether the stop sequence left the sweep behind.
func (control *execSweepControl) isAbandoned() bool {
	control.mutex.Lock()
	defer control.mutex.Unlock()
	return control.abandoned
}

// hasStopped reports whether the sweep already stopped processID.
func (control *execSweepControl) hasStopped(processID int) bool {
	control.mutex.Lock()
	defer control.mutex.Unlock()
	_, stopped := control.stoppedTicks[processID]
	return stopped
}

// signal sends signal unless the sweep was abandoned, records a SIGSTOP, and reports whether the signal failed.
func (control *execSweepControl) signal(signaller execProcessSignaller, processID int, startTicks uint64, signal syscall.Signal) bool {
	control.mutex.Lock()
	defer control.mutex.Unlock()
	if control.abandoned {
		return false
	}
	if signal == syscall.SIGSTOP {
		control.stoppedTicks[processID] = startTicks
	}
	return signaller.signalProcess(processID, startTicks, signal) != nil
}

// killStopped sends SIGKILL to every process the sweep stopped, once, and reports whether a signal failed.
// After abandonment it sends nothing: the stop sequence's abandon already killed them.
func (control *execSweepControl) killStopped(signaller execProcessSignaller) bool {
	control.mutex.Lock()
	defer control.mutex.Unlock()
	if control.abandoned || control.killed {
		return false
	}
	control.killed = true
	return control.killStoppedLocked(signaller)
}

// killStoppedLocked sends SIGKILL to the stopped processes in ascending order; the caller holds the mutex.
func (control *execSweepControl) killStoppedLocked(signaller execProcessSignaller) bool {
	stoppedIDs := make([]int, 0, len(control.stoppedTicks))
	for stoppedID := range control.stoppedTicks {
		stoppedIDs = append(stoppedIDs, stoppedID)
	}
	sort.Ints(stoppedIDs)
	failed := false
	for _, stoppedID := range stoppedIDs {
		failed = signaller.signalProcess(stoppedID, control.stoppedTicks[stoppedID], syscall.SIGKILL) != nil || failed
	}
	return failed
}

// abandon leaves the sweep behind. Processes it stopped and did not yet kill receive SIGKILL, through the
// same signaller, which rechecks start time and namespace; the sweep then sends nothing more.
func (control *execSweepControl) abandon(signaller execProcessSignaller) {
	control.mutex.Lock()
	defer control.mutex.Unlock()
	if !control.abandoned && !control.killed {
		control.killStoppedLocked(signaller)
	}
	control.abandoned = true
}

// execProcessSweep terminates the processes of one exec off the stop sequence's goroutine.
type execProcessSweep struct {
	procRoot   string                  // procRoot is the host's /proc directory the sweep reads
	identity   execTerminationIdentity // identity names the exec and its container
	signaller  execProcessSignaller    // signaller sends the signals through pidfds
	control    *execSweepControl       // control records what was stopped and carries the abandonment
	terminated chan struct{}           // terminated is closed when the signals were sent
	incomplete bool                    // incomplete is the sweep's own verdict; valid once terminated is closed
	gone       atomic.Bool             // gone is true once a poll found no process of the set left
	// exited is closed when the sweep's goroutine returns; an abandoned sweep may end much later. No production
	// code receives from it: the sweep tests wait on it before restoring shared test state and before checking
	// that no signal followed a wake. Do not remove it or replace it with a timing-based wait.
	exited chan struct{}
}

// newExecProcessSweep prepares a sweep for the exec of identity.
func newExecProcessSweep(identity execTerminationIdentity) (*execProcessSweep, error) {
	signaller, signallerError := newExecProcessSignaller(procDirectory, identity.ContainerInitProcessID)
	if signallerError != nil {
		return nil, signallerError
	}
	return &execProcessSweep{procRoot: procDirectory, identity: identity, signaller: signaller, control: newExecSweepControl(), terminated: make(chan struct{}), exited: make(chan struct{})}, nil
}

// start runs the sweep in its own goroutine: signal the set, then poll until it is gone or abandoned.
func (sweep *execProcessSweep) start() {
	go sweep.run()
}

// run signals the termination set, closes terminated, then polls /proc until no process of the set is left.
// An abandoned sweep stops at its next step and writes nothing the stop sequence reads afterwards.
func (sweep *execProcessSweep) run() {
	defer close(sweep.exited)
	outcome, terminateError := runExecProcessSweep(sweep.procRoot, sweep.identity, sweep.signaller, sweep.control)
	sweep.incomplete = outcome.CleanupIncomplete || terminateError != nil
	close(sweep.terminated)
	for !sweep.control.isAbandoned() {
		if !execProcessesRemain(sweep.procRoot, sweep.identity) {
			sweep.gone.Store(true)
			return
		}
		time.Sleep(execCleanupPollInterval)
	}
}

// awaitTerminated waits until the signals were sent or deadline passes, and reports which happened.
func (sweep *execProcessSweep) awaitTerminated(deadline time.Time) bool {
	waitTimer := time.NewTimer(time.Until(deadline))
	defer waitTimer.Stop()
	select {
	case <-sweep.terminated:
		return true
	case <-waitTimer.C:
		return false
	}
}

// processesRemain reports whether a process of the set may still run; it never reads /proc itself, so it
// cannot block.
func (sweep *execProcessSweep) processesRemain() bool {
	return !sweep.gone.Load()
}

// abandon leaves a sweep that did not finish behind, kills what it stopped, and releases the signaller's
// descriptors. Calling it on a finished sweep only stops the polling.
func (sweep *execProcessSweep) abandon() {
	sweep.control.abandon(sweep.signaller)
	if closer, closable := sweep.signaller.(interface{ Close() error }); closable {
		_ = closer.Close()
	}
}
