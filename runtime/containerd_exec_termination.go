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
	"syscall"
	"time"

	containerd "github.com/containerd/containerd/v2/client"
	"github.com/containerd/containerd/v2/pkg/cio"

	"github.com/boyadzhievb/ccattler/types"
)

// execOutputWatcher reports when containerd's copy of an exec's streams ended and can close the agent's ends.
type execOutputWatcher struct {
	processIO cio.IO        // processIO is the exec's stream copy
	copyDone  chan struct{} // copyDone is closed when both streams reached EOF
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
	outputWatcher.processIO.Cancel()
	releaseTimer := time.NewTimer(execOutputReleaseTimeout)
	defer releaseTimer.Stop()
	select {
	case <-outputWatcher.copyDone:
	case <-releaseTimer.C:
	}
}

// containerdExecTerminator stops one containerd exec: on both the output limit and the caller's cancellation.
type containerdExecTerminator struct {
	task           containerd.Task    // task is the container's running task; its PID is the init
	execProcess    containerd.Process // execProcess is the exec being stopped
	outputWatcher  *execOutputWatcher // outputWatcher watches and releases the exec's streams
	outputCapture  *execOutputCapture // outputCapture receives the cleanup state
	stopContext    context.Context    // stopContext carries the containerd namespace and outlives the caller's cancellation
	marker         string             // marker is the exec's CCA_EXEC_ID value
	execStartTicks uint64             // execStartTicks is the boot-clock time before the exec started
	stopSequence   *execStopSequence  // stopSequence runs the stop once and lets the exec wait for it
	processMutex   sync.Mutex         // processMutex guards the two recorded fields below
	processID      int                // processID is the exec's first process as the runtime reported it after the start
	processTicks   uint64             // processTicks is that process's start time, read right after the start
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

// awaitOutputEnd waits until the exec's streams ended, its stop sequence finished, or the cleanup deadline
// passed without EOF. In the last case the stream ends are released and, with no stop sequence running, the
// cleanup is recorded incomplete: an end without EOF is never reported as success.
func (terminator *containerdExecTerminator) awaitOutputEnd() {
	deadlineTimer := time.NewTimer(execCleanupDeadline)
	defer deadlineTimer.Stop()
	select {
	case <-terminator.outputWatcher.copyDone:
	case <-terminator.stopSequence.finished:
	case <-deadlineTimer.C:
		terminator.outputCapture.setCleanup(types.ExecCleanupIncomplete)
		terminator.outputWatcher.release()
	}
	terminator.stopSequence.await()
}

// run is the stop sequence: signal the termination set, ask the runtime to kill the exec, wait for EOF and
// for the set to be gone until the deadline, release the streams when EOF did not come, and record the state.
func (terminator *containerdExecTerminator) run() {
	deadline := time.Now().Add(execCleanupDeadline)
	cleanupContext, cancelCleanup := context.WithDeadline(terminator.stopContext, deadline)
	defer cancelCleanup()
	processesRemain, knownIncomplete := func() bool { return false }, false
	if execProcessInspectionSupported {
		processesRemain, knownIncomplete = terminator.terminateProcessSet(cleanupContext)
	}
	_ = terminator.execProcess.Kill(cleanupContext, syscall.SIGKILL)
	streamsDone, processesGone := awaitExecCleanup(deadline, terminator.outputWatcher.copyDone, processesRemain)
	if !streamsDone {
		terminator.outputWatcher.release()
	}
	terminator.outputCapture.setCleanup(classifyExecCleanup(execProcessInspectionSupported, knownIncomplete, streamsDone, processesGone))
}

// terminateProcessSet signals the exec's termination set. It returns how to check that the set is gone and
// whether the cleanup is already known incomplete; when the set cannot be built, only the streams are awaited.
func (terminator *containerdExecTerminator) terminateProcessSet(requestContext context.Context) (func() bool, bool) {
	noProcessesToWatch := func() bool { return false }
	initProcessID := int(terminator.task.Pid())
	runtimeProcessID, runtimeProcessTicks := terminator.runningRuntimeProcess(requestContext)
	identity, identityError := buildExecTerminationIdentity(terminator.marker, terminator.execStartTicks,
		runtimeProcessID, runtimeProcessTicks, initProcessID)
	if identityError != nil {
		return noProcessesToWatch, true
	}
	sweep, sweepError := newExecProcessSweep(identity)
	if sweepError != nil {
		return noProcessesToWatch, true
	}
	return sweep.processesRemain, sweep.terminate()
}
