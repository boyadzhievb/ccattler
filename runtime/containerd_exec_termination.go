// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// containerd_exec_termination.go stops a containerd debug exec at its output
// limit or when its caller gives up (M311 D6): the exec's termination set is
// signalled, the streams are drained to EOF, and the agent's stream ends are
// closed when EOF does not come within the cleanup deadline.
package runtime

import (
	"context"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	containerd "github.com/containerd/containerd/v2/client"
	"github.com/containerd/containerd/v2/pkg/cio"

	"github.com/boyadzhievb/ccattler/types"
)

// execOutputWatcher reports when containerd's copy of an exec's streams ended and can close the agent's ends.
type execOutputWatcher struct {
	processIO cio.IO        // processIO is the exec's stream copy
	copyDone  chan struct{} // copyDone is closed when the copy ended: by EOF on both streams, or by release
	released  atomic.Bool   // released is true when the agent closed its stream ends first; that end is not an EOF
}

// startExecOutputWatcher waits for the stream copy in a goroutine that ends with the copy.
func startExecOutputWatcher(processIO cio.IO) *execOutputWatcher {
	outputWatcher := &execOutputWatcher{processIO: processIO, copyDone: make(chan struct{})}
	go func() {
		processIO.Wait()
		close(outputWatcher.copyDone)
	}()
	return outputWatcher
}

// release closes the agent's stream ends, so no reader waits for an EOF that never comes, and waits a
// bounded time for the copy goroutines to end.
func (outputWatcher *execOutputWatcher) release() {
	select {
	case <-outputWatcher.copyDone:
		return // the copy already ended by itself
	default:
	}
	outputWatcher.released.Store(true)
	outputWatcher.processIO.Cancel()
	releaseTimer := time.NewTimer(execOutputReleaseTimeout)
	defer releaseTimer.Stop()
	select {
	case <-outputWatcher.copyDone:
	case <-releaseTimer.C:
	}
}

// reachedEOF reports whether the copy ended by EOF on both streams; a copy that ended because the agent
// released its stream ends is never an EOF.
func (outputWatcher *execOutputWatcher) reachedEOF() bool {
	select {
	case <-outputWatcher.copyDone:
		return !outputWatcher.released.Load()
	default:
		return false
	}
}

// containerdExecTerminator stops one containerd exec: on both the output limit and the caller's cancellation.
type containerdExecTerminator struct {
	task            containerd.Task    // task is the container's running task; its PID is the init
	execProcess     containerd.Process // execProcess is the exec being stopped
	outputWatcher   *execOutputWatcher // outputWatcher watches and releases the exec's streams
	outputCapture   *execOutputCapture // outputCapture receives the cleanup state
	stopContext     context.Context    // stopContext carries the containerd namespace and outlives the caller's cancellation
	marker          string             // marker is the exec's CCA_EXEC_ID value
	execStartTicks  uint64             // execStartTicks is the boot-clock time before the exec started
	cleanupDeadline time.Duration      // cleanupDeadline bounds the cleanup; execCleanupDeadline in production
	stopSequence    *execStopSequence  // stopSequence runs the stop once and lets the exec wait for it
	processMutex    sync.Mutex         // processMutex guards the two recorded fields below
	processID       int                // processID is the exec's first process as the runtime reported it after the start
	processTicks    uint64             // processTicks is that process's start time, read right after the start
}

// requestStop starts the stop sequence once without blocking the caller (the output copy or a cancelled context).
func (terminator *containerdExecTerminator) requestStop() {
	terminator.stopSequence.start(terminator.run)
}

// recordRuntimeProcess records the exec's first process and its start time right after the exec started, so
// a PID reused later no longer matches.
func (terminator *containerdExecTerminator) recordRuntimeProcess() {
	processID := int(terminator.execProcess.Pid())
	statFields, statError := readProcessStat(procDirectory, processID)
	if processID <= 0 || statError != nil {
		return
	}
	terminator.processMutex.Lock()
	defer terminator.processMutex.Unlock()
	terminator.processID, terminator.processTicks = processID, statFields.startTicks
}

// runningRuntimeProcess returns the recorded first process while the runtime still reports the exec running.
func (terminator *containerdExecTerminator) runningRuntimeProcess(requestContext context.Context) (int, uint64) {
	terminator.processMutex.Lock()
	processID, processTicks := terminator.processID, terminator.processTicks
	terminator.processMutex.Unlock()
	execStatus, statusError := terminator.execProcess.Status(requestContext)
	if statusError != nil || execStatus.Status != containerd.Running {
		return 0, 0
	}
	return processID, processTicks
}

// awaitOutputEnd waits until the exec's streams ended or its stop sequence finished. While a sequence runs
// it neither releases the streams nor records a state: the bounded sequence owns both. With no sequence, an
// end without EOF after the cleanup deadline releases the streams and is recorded incomplete, never success.
func (terminator *containerdExecTerminator) awaitOutputEnd() {
	deadlineTimer := time.NewTimer(terminator.cleanupDeadline)
	defer deadlineTimer.Stop()
	select {
	case <-terminator.outputWatcher.copyDone:
	case <-terminator.stopSequence.finished:
	case <-deadlineTimer.C:
		if !terminator.stopSequence.hasStarted() {
			terminator.outputCapture.setCleanup(types.ExecCleanupIncomplete)
			terminator.outputWatcher.release()
		}
	}
	terminator.stopSequence.await()
}

// run is the stop sequence: start the sweep of the exec's termination set and wait for it until the
// deadline, ask the runtime to kill the exec, wait for EOF and for the set to be gone until the deadline,
// release the streams when EOF did not come, and record the state. A sweep that did not finish by the
// deadline is abandoned, so the sequence never waits for it.
func (terminator *containerdExecTerminator) run() {
	deadline := time.Now().Add(terminator.cleanupDeadline)
	cleanupContext, cancelCleanup := context.WithDeadline(terminator.stopContext, deadline)
	defer cancelCleanup()
	var sweep *execProcessSweep
	sweepStarted := true
	if execProcessInspectionSupported {
		sweep, sweepStarted = terminator.startProcessSweep(cleanupContext)
	}
	terminator.completeStop(deadline, sweep, sweepStarted)
}

// completeStop is the rest of the stop sequence once the sweep started (sweep is nil without one): wait for
// the sweep until the deadline and abandon it if it did not finish, ask the runtime to kill the exec, wait
// for EOF and for the set to be gone, release the streams when EOF did not come, and record the state.
func (terminator *containerdExecTerminator) completeStop(deadline time.Time, sweep *execProcessSweep, sweepStarted bool) {
	processesRemain, knownIncomplete := func() bool { return false }, !sweepStarted
	if sweep != nil {
		defer sweep.abandon()
		processesRemain = sweep.processesRemain
		if sweep.awaitTerminated(deadline) {
			knownIncomplete = sweep.incomplete
		} else {
			knownIncomplete = true
			sweep.abandon() // kills what it stopped before the runtime kill below
		}
	}
	killContext, cancelKill := context.WithTimeout(terminator.stopContext, execRuntimeKillTimeout)
	_ = terminator.execProcess.Kill(killContext, syscall.SIGKILL)
	cancelKill()
	terminator.finishCleanup(deadline, processesRemain, knownIncomplete)
}

// finishCleanup waits for EOF and for the set to be gone until deadline, releases the streams when EOF did
// not come, and records the state. Only a real EOF counts: a copy ended by a release does not.
func (terminator *containerdExecTerminator) finishCleanup(deadline time.Time, processesRemain func() bool, knownIncomplete bool) {
	_, processesGone := awaitExecCleanup(deadline, terminator.outputWatcher.copyDone, processesRemain)
	terminator.outputWatcher.release()
	streamsDone := terminator.outputWatcher.reachedEOF()
	terminator.outputCapture.setCleanup(classifyExecCleanup(execProcessInspectionSupported, knownIncomplete, streamsDone, processesGone))
}

// startProcessSweep builds the exec's identity and starts its sweep. sweepStarted is false when the set cannot
// be built, in which case only the streams are awaited and the cleanup is incomplete.
func (terminator *containerdExecTerminator) startProcessSweep(requestContext context.Context) (sweep *execProcessSweep, sweepStarted bool) {
	initProcessID := int(terminator.task.Pid())
	runtimeProcessID, runtimeProcessTicks := terminator.runningRuntimeProcess(requestContext)
	identity, identityError := buildExecTerminationIdentity(terminator.marker, terminator.execStartTicks,
		runtimeProcessID, runtimeProcessTicks, initProcessID)
	if identityError != nil {
		return nil, false
	}
	sweep, sweepError := newExecProcessSweep(identity)
	if sweepError != nil {
		return nil, false
	}
	sweep.start()
	return sweep, true
}
