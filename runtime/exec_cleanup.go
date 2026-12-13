// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// exec_cleanup.go holds what both runtimes share when a debug exec is stopped
// at its output limit (M311 D6): the one-shot stop sequence, the host-side
// process sweep, the bounded wait for EOF, and the cleanup state.
package runtime

import (
	"errors"
	"sync"
	"time"

	"github.com/boyadzhievb/ccattler/types"
)

const (
	// execDeleteTimeout bounds the runtime's delete of a stopped exec, which blocks while a writer holds the pipe.
	// Worst case of the stop path: execCleanupDeadline 5 s + one poll overshoot 20 ms + execOutputReleaseTimeout
	// 1 s + this 2 s = 8.02 s, under the 10 s return bound.
	execDeleteTimeout = 2 * time.Second
	// execOutputReleaseTimeout bounds the wait for the copy goroutines after the agent closed its stream ends.
	execOutputReleaseTimeout = time.Second
)

// errExecTerminationUnavailable means no exec start time or init process was known, so no set can be built.
var errExecTerminationUnavailable = errors.New("exec termination: start time or init process unknown")

// execStopSequence runs one stop sequence at most once, off the goroutine that asked for it, so the output
// copy keeps draining while the exec is being stopped.
type execStopSequence struct {
	mutex    sync.Mutex    // mutex guards started
	started  bool          // started is true once a sequence was launched
	finished chan struct{} // finished is closed when the launched sequence returns
}

// newExecStopSequence returns a sequence that has not started.
func newExecStopSequence() *execStopSequence {
	return &execStopSequence{finished: make(chan struct{})}
}

// start launches run in a goroutine unless a sequence already started; it never blocks.
func (stopSequence *execStopSequence) start(run func()) {
	stopSequence.mutex.Lock()
	defer stopSequence.mutex.Unlock()
	if stopSequence.started {
		return
	}
	stopSequence.started = true
	go func() {
		defer close(stopSequence.finished)
		run()
	}()
}

// hasStarted reports whether a sequence was launched.
func (stopSequence *execStopSequence) hasStarted() bool {
	stopSequence.mutex.Lock()
	defer stopSequence.mutex.Unlock()
	return stopSequence.started
}

// await waits for the launched sequence to return; it returns at once when none was launched.
func (stopSequence *execStopSequence) await() {
	stopSequence.mutex.Lock()
	started := stopSequence.started
	stopSequence.mutex.Unlock()
	if started {
		<-stopSequence.finished
	}
}

// execProcessSweep terminates the processes of one exec and says whether they are gone.
type execProcessSweep struct {
	identity  execTerminationIdentity // identity names the exec and its container
	signaller execProcessSignaller    // signaller sends the signals through pidfds
}

// newExecProcessSweep prepares a sweep for the exec of identity.
func newExecProcessSweep(identity execTerminationIdentity) (*execProcessSweep, error) {
	signaller, signallerError := newExecProcessSignaller(procDirectory, identity.ContainerInitProcessID)
	if signallerError != nil {
		return nil, signallerError
	}
	return &execProcessSweep{identity: identity, signaller: signaller}, nil
}

// terminate stops the exec's termination set and reports whether the cleanup is already known incomplete.
func (sweep *execProcessSweep) terminate() bool {
	outcome, terminateError := terminateExecProcessSet(procDirectory, sweep.identity, sweep.signaller)
	return outcome.CleanupIncomplete || terminateError != nil
}

// processesRemain reports whether any process of the exec's set still runs.
func (sweep *execProcessSweep) processesRemain() bool {
	return execProcessesRemain(procDirectory, sweep.identity)
}

// buildExecTerminationIdentity completes an exec's identity with the container's shim, the init's parent.
func buildExecTerminationIdentity(marker string, execStartTicks uint64, runtimeProcessID int, runtimeStartTicks uint64,
	initProcessID int) (execTerminationIdentity, error) {
	if execStartTicks == 0 || initProcessID <= 0 {
		return execTerminationIdentity{}, errExecTerminationUnavailable
	}
	initStat, statError := readProcessStat(procDirectory, initProcessID)
	if statError != nil {
		return execTerminationIdentity{}, statError
	}
	return execTerminationIdentity{Marker: marker, RuntimeProcessID: runtimeProcessID, RuntimeProcessStartTicks: runtimeStartTicks,
		ExecStartTicks: execStartTicks, ContainerInitProcessID: initProcessID, ShimProcessID: initStat.parentID}, nil
}

// awaitExecCleanup waits until the exec's streams ended and its processes are gone, or the deadline passes,
// and says which of the two happened. It polls /proc through processesRemain at execCleanupPollInterval.
func awaitExecCleanup(deadline time.Time, streamsEnded <-chan struct{}, processesRemain func() bool) (streamsDone bool, processesGone bool) {
	pollTimer := time.NewTimer(execCleanupPollInterval)
	defer pollTimer.Stop()
	for {
		processesGone = processesGone || !processesRemain()
		select {
		case <-streamsEnded:
			streamsDone = true
		default:
		}
		if (streamsDone && processesGone) || !time.Now().Before(deadline) {
			return streamsDone, processesGone
		}
		pollTimer.Reset(execCleanupPollInterval)
		select {
		case <-streamsEnded:
			streamsDone = true
		case <-pollTimer.C:
		}
	}
}

// classifyExecCleanup turns what the stop observed into the reported state: unsupported without process
// inspection, complete only when the streams ended, the processes are gone and nothing was known incomplete.
func classifyExecCleanup(inspectionSupported bool, knownIncomplete bool, streamsDone bool, processesGone bool) types.ExecCleanupState {
	switch {
	case !inspectionSupported:
		return types.ExecCleanupUnsupported
	case knownIncomplete || !streamsDone || !processesGone:
		return types.ExecCleanupIncomplete
	default:
		return types.ExecCleanupComplete
	}
}
