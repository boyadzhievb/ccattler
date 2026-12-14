// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// container_exec_termination.go stops a debug exec run through the nerdctl
// client at its output limit (M311 D6): the exec's processes are signalled in
// the container while the client keeps draining, and the client is killed only
// when it did not end by itself within the cleanup deadline.
package runtime

import (
	"bytes"
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/boyadzhievb/ccattler/types"
)

// containerExecTerminator stops one nerdctl exec at its output limit.
type containerExecTerminator struct {
	containerRuntime *ContainerRuntime  // containerRuntime runs `inspect` to find the container's init
	containerName    string             // containerName is the container the exec runs in
	outputCapture    *execOutputCapture // outputCapture receives the cleanup state
	marker           string             // marker is the exec's CCA_EXEC_ID value
	execStartTicks   uint64             // execStartTicks is the boot-clock time before the client started
	clientEnded      chan struct{}      // clientEnded is closed when the nerdctl client returned
	stopClient       func()             // stopClient kills the client's process group through its context
	stopSequence     *execStopSequence  // stopSequence runs the stop once and lets the exec wait for it
}

// requestStop starts the stop sequence once without blocking the output copy.
func (terminator *containerExecTerminator) requestStop() {
	terminator.stopSequence.start(terminator.run)
}

// inspectsHostProcesses is false when the container command is lima: the container's processes are in a VM.
func (terminator *containerExecTerminator) inspectsHostProcesses() bool {
	return execProcessInspectionSupported && terminator.containerRuntime.containerCommand != limaContainerCommand
}

// run is the stop sequence. Without process inspection the client is stopped at once and the cleanup is
// unsupported. Otherwise the sweep runs while the client drains; the client is killed only after the deadline.
func (terminator *containerExecTerminator) run() {
	if !terminator.inspectsHostProcesses() {
		terminator.stopClient()
		terminator.outputCapture.setCleanup(types.ExecCleanupUnsupported)
		return
	}
	deadline := time.Now().Add(execCleanupDeadline)
	processesRemain, knownIncomplete := func() bool { return false }, false
	sweep, sweepStarted := terminator.startProcessSweep(deadline)
	if sweep != nil {
		defer sweep.abandon()
		processesRemain = sweep.processesRemain
		if sweep.awaitTerminated(deadline) {
			knownIncomplete = sweep.incomplete
		} else {
			knownIncomplete = true
			sweep.abandon() // SIGKILLs what the sweep stopped, before the cleanup wait and the stopClient below
		}
	}
	knownIncomplete = knownIncomplete || !sweepStarted
	streamsDone, processesGone := awaitExecCleanup(deadline, terminator.clientEnded, processesRemain)
	if !streamsDone {
		terminator.stopClient()
	}
	terminator.outputCapture.setCleanup(classifyExecCleanup(true, knownIncomplete, streamsDone, processesGone))
}

// startProcessSweep finds the container's init through nerdctl, then starts the sweep of the exec's termination
// set. sweepStarted is false when the set cannot be built; only the client's end is awaited then.
func (terminator *containerExecTerminator) startProcessSweep(deadline time.Time) (sweep *execProcessSweep, sweepStarted bool) {
	initProcessID, inspectError := terminator.readInitProcessID(deadline)
	if inspectError != nil {
		return nil, false
	}
	identity, identityError := buildExecTerminationIdentity(terminator.marker, terminator.execStartTicks, 0, 0, initProcessID)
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

// readInitProcessID asks nerdctl for the container's init PID, within the cleanup deadline.
func (terminator *containerExecTerminator) readInitProcessID(deadline time.Time) (int, error) {
	inspectContext, cancelInspect := context.WithDeadline(context.Background(), deadline)
	defer cancelInspect()
	inspectCommand := terminator.containerRuntime.buildExecCommand(inspectContext, "inspect", "--format", "{{.State.Pid}}", terminator.containerName)
	var inspectOutput bytes.Buffer
	inspectCommand.Stdout = &inspectOutput
	if runError := inspectCommand.Run(); runError != nil {
		return 0, runError
	}
	return strconv.Atoi(strings.TrimSpace(inspectOutput.String()))
}
