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
	processesRemain, knownIncomplete := terminator.terminateProcessSet(deadline)
	streamsDone, processesGone := awaitExecCleanup(deadline, terminator.clientEnded, processesRemain)
	if !streamsDone {
		terminator.stopClient()
	}
	terminator.outputCapture.setCleanup(classifyExecCleanup(true, knownIncomplete, streamsDone, processesGone))
}

// terminateProcessSet finds the container's init through nerdctl, then signals the exec's termination set. It
// returns how to check that the set is gone and whether the cleanup is already known incomplete.
func (terminator *containerExecTerminator) terminateProcessSet(deadline time.Time) (func() bool, bool) {
	noProcessesToWatch := func() bool { return false }
	initProcessID, inspectError := terminator.readInitProcessID(deadline)
	if inspectError != nil {
		return noProcessesToWatch, true
	}
	identity, identityError := buildExecTerminationIdentity(terminator.marker, terminator.execStartTicks, 0, 0, initProcessID)
	if identityError != nil {
		return noProcessesToWatch, true
	}
	sweep, sweepError := newExecProcessSweep(identity)
	if sweepError != nil {
		return noProcessesToWatch, true
	}
	return sweep.processesRemain, sweep.terminate()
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
