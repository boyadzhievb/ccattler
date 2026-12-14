// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package runtime

import (
	"context"
	"os"
	"os/exec"
	goruntime "runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	containerd "github.com/containerd/containerd/v2/client"

	"github.com/boyadzhievb/ccattler/types"
)

// TestExecTerminationStatsOnlyAnonymousPipeLinks: spec exec-output-capture, "Another exec and the container
// are not touched". A descriptor is stat-ed only when its link text names an anonymous pipe, so a file on a
// filesystem that can block is never reached. The stat stub counts its calls by link text.
func TestExecTerminationStatsOnlyAnonymousPipeLinks(t *testing.T) {
	originalStat := descriptorStat
	t.Cleanup(func() { descriptorStat = originalStat })
	var pipeStats, otherStats atomic.Int32
	descriptorStat = func(path string, statBuffer *syscall.Stat_t) error {
		linkText, linkError := os.Readlink(path)
		if linkError != nil || !strings.HasPrefix(linkText, anonymousPipeLinkPrefix) {
			otherStats.Add(1)
			return syscall.ENOENT
		}
		pipeStats.Add(1)
		*statBuffer = syscall.Stat_t{Ino: 7, Mode: syscall.S_IFIFO}
		return nil
	}
	builder := newProcTreeBuilder(t)
	// The fixture reader maps FIFO links; this test wants the recorded link text as the kernel would show it.
	descriptorReadLink = os.Readlink
	builder.hold(descriptorShimProcessID, 10, "pipe:[7]", descriptorReadOnlyFlags)
	builder.hold(descriptorShimProcessID, 11, "anon_inode:[eventpoll]", descriptorReadOnlyFlags)
	builder.hold(descriptorShimProcessID, 12, "/mnt/nfs/data.log", descriptorReadOnlyFlags)
	builder.hold(descriptorFirstProcessID, 1, "pipe:[7]", descriptorWriteOnlyFlags)
	builder.hold(descriptorFirstProcessID, 3, "/mnt/nfs/data.log", descriptorWriteOnlyFlags)
	builder.hold(descriptorFirstProcessID, 4, "socket:[99]", descriptorReadWriteFlags)
	recordingSignaller := &recordingExecSignaller{}
	if _, terminateError := terminateExecProcessSet(builder.root, descriptorTestIdentity(), recordingSignaller); terminateError != nil {
		t.Fatalf("terminateExecProcessSet: %v", terminateError)
	}
	if otherStats.Load() != 0 {
		t.Errorf("%d descriptors that are not anonymous pipes were stat-ed, want none", otherStats.Load())
	}
	if pipeStats.Load() == 0 {
		t.Errorf("no anonymous pipe was stat-ed: the check passes vacuously")
	}
}

// blockingStopRuntimeProcess is a containerd process whose only used call is Kill; it records the call.
type blockingStopRuntimeProcess struct {
	containerd.Process             // Process is nil: any other call is a test bug
	killed             atomic.Bool // killed is true once the runtime was asked to kill the exec
}

// Kill records the runtime kill request.
func (process *blockingStopRuntimeProcess) Kill(context.Context, syscall.Signal, ...containerd.KillOpts) error {
	process.killed.Store(true)
	return nil
}

// blockAfterStopSignaller records signals like recordingExecSignaller and makes the next descriptor stat block
// once the first SIGSTOP went out, so the sweep blocks in its second pass with processes already stopped.
type blockAfterStopSignaller struct {
	recordingExecSignaller              // the embedded recorder keeps the signal list
	mutex                  sync.Mutex   // mutex guards the embedded records against the abandoning goroutine
	blockStat              *atomic.Bool // blockStat is set after the first SIGSTOP
}

// signalProcess records the request and arms the block after a SIGSTOP.
func (signaller *blockAfterStopSignaller) signalProcess(processID int, expectedStartTicks uint64, signal syscall.Signal) error {
	signaller.mutex.Lock()
	defer signaller.mutex.Unlock()
	if signal == syscall.SIGSTOP {
		signaller.blockStat.Store(true)
	}
	return signaller.recordingExecSignaller.signalProcess(processID, expectedStartTicks, signal)
}

// signalled returns a copy of the records.
func (signaller *blockAfterStopSignaller) signalled() []execProcessSignalRecord {
	signaller.mutex.Lock()
	defer signaller.mutex.Unlock()
	return append([]execProcessSignalRecord(nil), signaller.records...)
}

// TestContainerdStopNeverWaitsForABlockedSweep: spec exec-output-capture, "Cleanup that cannot finish is
// reported, bounded". The sweep stops two processes in its first pass and then blocks forever reading a
// descriptor (a hung filesystem). The stop sequence returns by its deadline with cleanup incomplete, the
// runtime kills the exec, both stopped processes receive SIGKILL, and the sweep, when it wakes, signals nothing.
func TestContainerdStopNeverWaitsForABlockedSweep(t *testing.T) {
	const stopDeadline = 300 * time.Millisecond
	const returnSlack = 3 * time.Second
	builder := newProcTreeBuilder(t)
	execPipe := addControlProcess(t, builder)
	originalStat := descriptorStat
	var sweep *execProcessSweep
	releaseStat := make(chan struct{})
	var releaseOnce sync.Once
	wakeSweep := func() { releaseOnce.Do(func() { close(releaseStat) }) }
	var blockStat atomic.Bool
	blockedStat := make(chan struct{}) // closed when the sweep is blocked inside its second pass
	var blockedOnce sync.Once
	var lateProcessStats atomic.Int32 // lateProcessStats counts descriptor stats of the process added while the sweep is blocked
	lateProcessPrefix := "/" + strconv.Itoa(descriptorSecondProcessID) + "/fd/"
	t.Cleanup(func() {
		wakeSweep() // wake the abandoned sweep, then wait until it ended before the stub goes away
		<-sweep.exited
		descriptorStat = originalStat
	})
	descriptorStat = func(path string, statBuffer *syscall.Stat_t) error {
		if strings.Contains(path, lateProcessPrefix) {
			lateProcessStats.Add(1)
		}
		if blockStat.Load() {
			blockedOnce.Do(func() { close(blockedStat) })
			<-releaseStat
		}
		return originalStat(path, statBuffer)
	}
	signaller := &blockAfterStopSignaller{blockStat: &blockStat}
	sweep = &execProcessSweep{procRoot: builder.root, identity: descriptorTestIdentity(), signaller: signaller,
		control: newExecSweepControl(), terminated: make(chan struct{}), exited: make(chan struct{})}
	processIO := &neverEndingProcessIO{cancelled: make(chan struct{})}
	outputCapture, captureError := newExecOutputCapture(StopAtLimitPolicy(MaxDebugExecOutputBytes))
	if captureError != nil {
		t.Fatal(captureError)
	}
	runtimeProcess := &blockingStopRuntimeProcess{}
	terminator := &containerdExecTerminator{execProcess: runtimeProcess, outputWatcher: startExecOutputWatcher(processIO),
		outputCapture: outputCapture, stopContext: context.Background(), cleanupDeadline: stopDeadline, stopSequence: newExecStopSequence()}

	startTime := time.Now()
	sweep.start()
	<-blockedStat // the first stat of pass 2 is the shim's, so no process is listed yet and a later one will be
	terminator.completeStop(startTime.Add(stopDeadline), sweep, true)
	if elapsed := time.Since(startTime); elapsed > stopDeadline+returnSlack {
		t.Errorf("the stop took %v with a blocked sweep, want about %v", elapsed, stopDeadline)
	}
	if got := outputCapture.result().Cleanup; got != types.ExecCleanupIncomplete {
		t.Errorf("cleanup %q, want %q", got, types.ExecCleanupIncomplete)
	}
	if !runtimeProcess.killed.Load() {
		t.Errorf("the runtime was never asked to kill the exec")
	}
	killed := map[int]bool{}
	for _, record := range signaller.signalled() {
		if record.signal == syscall.SIGKILL {
			killed[record.processID] = true
		}
	}
	for _, stoppedID := range []int{descriptorFirstProcessID, descriptorControlProcess} {
		if !killed[stoppedID] {
			t.Errorf("process %d was stopped before the sweep blocked and never received SIGKILL (killed: %v)", stoppedID, killed)
		}
	}
	// While the sweep is blocked, a newer process joins the exec's pipe. It is a member the woken sweep would
	// stop if it were not abandoned.
	builder.addProcess(descriptorSecondProcessID, "yes", descriptorInitProcessID, descriptorSecondProcessID, descriptorTestNewerTicks,
		"ns-container", "")
	builder.hold(descriptorSecondProcessID, 1, execPipe, descriptorWriteOnlyFlags)
	signalsAtReturn := len(signaller.signalled())
	wakeSweep()
	<-sweep.exited
	if lateProcessStats.Load() == 0 {
		t.Errorf("the woken sweep never read the late process: the check below would pass vacuously")
	}
	if signalsAfterWake := signaller.signalled()[signalsAtReturn:]; len(signalsAfterWake) != 0 {
		t.Errorf("the abandoned sweep sent %d signals after the stop returned: %+v", len(signalsAfterWake), signalsAfterWake)
	}
}

// nerdctlSweepStackMarker is the stack text of a sweep goroutine that has not returned.
const nerdctlSweepStackMarker = "execProcessSweep).run"

// sweepGoroutineAlive reports whether a termination sweep goroutine still exists in this process.
func sweepGoroutineAlive() bool {
	stackBuffer := make([]byte, 1<<20)
	return strings.Contains(string(stackBuffer[:goruntime.Stack(stackBuffer, true)]), nerdctlSweepStackMarker)
}

// TestNerdctlStopNeverWaitsForABlockedSweep: spec exec-output-capture, "Cleanup that cannot finish is
// reported, bounded". The nerdctl stop sequence runs with a fake nerdctl whose container init is a child of
// this test (so this test is the shim) and a sweep that blocks in its first descriptor stat. The stop returns
// by the cleanup deadline with cleanup incomplete and the client stopped. Safety: the marker is carried by no
// process and, once released, the stat stub reports every descriptor as gone, so the sweep can associate and
// signal nothing; the test refuses to run as root.
func TestNerdctlStopNeverWaitsForABlockedSweep(t *testing.T) {
	const returnSlack = 3 * time.Second
	const exitWait = 10 * time.Second
	if os.Geteuid() == 0 {
		t.Skip("the sweep reads the real /proc: never run as root")
	}
	pipeReader, pipeWriter, pipeError := os.Pipe() // gives the shim (this process) a pipe: link to read
	if pipeError != nil {
		t.Fatal(pipeError)
	}
	t.Cleanup(func() { _ = pipeReader.Close(); _ = pipeWriter.Close() })
	initCommand := exec.Command("sleep", "60")
	if startError := initCommand.Start(); startError != nil {
		t.Fatal(startError)
	}
	t.Cleanup(func() { _ = initCommand.Process.Kill(); _ = initCommand.Wait() })
	scriptPath := t.TempDir() + "/fake-nerdctl"
	scriptText := "#!/bin/sh\necho " + strconv.Itoa(initCommand.Process.Pid) + "\n"
	if writeError := os.WriteFile(scriptPath, []byte(scriptText), 0o700); writeError != nil { //nolint:gosec // the test's own fake client
		t.Fatal(writeError)
	}
	releaseStat := make(chan struct{})
	var releaseOnce sync.Once
	wakeSweep := func() { releaseOnce.Do(func() { close(releaseStat) }) }
	blockedStat := make(chan struct{}) // closed inside the stub when the sweep is blocked in its first stat
	var statCalls atomic.Int32
	originalStat, originalReadLink := descriptorStat, descriptorReadLink
	var linkCalls atomic.Int32 // linkCalls orders the sweep's reads of descriptorReadLink before its restoration
	stopReturned := make(chan struct{})
	t.Cleanup(func() {
		wakeSweep()
		<-stopReturned
		if waitUntil(exitWait, func() bool { return !sweepGoroutineAlive() }) {
			_ = statCalls.Load() // pairs with the stub's last Add: the sweep's reads of descriptorStat happen before this
			_ = linkCalls.Load()
			descriptorStat, descriptorReadLink = originalStat, originalReadLink // only after the sweep goroutine exited
		} else {
			t.Errorf("the sweep goroutine did not exit after release; descriptorStat left stubbed")
		}
	})
	descriptorReadLink = func(path string) (string, error) {
		linkCalls.Add(1)
		return originalReadLink(path)
	}
	descriptorStat = func(string, *syscall.Stat_t) error {
		if statCalls.Add(1) == 1 {
			close(blockedStat)
			<-releaseStat
		}
		return syscall.ENOENT // never lets the sweep associate a real process
	}
	outputCapture, captureError := newExecOutputCapture(StopAtLimitPolicy(MaxDebugExecOutputBytes))
	if captureError != nil {
		t.Fatal(captureError)
	}
	var clientStopped atomic.Bool
	terminator := &containerExecTerminator{containerRuntime: &ContainerRuntime{containerCommand: scriptPath}, containerName: "blocked-sweep-test",
		outputCapture: outputCapture, marker: "m311-blocked-sweep-" + strconv.Itoa(os.Getpid()) + "-" + strconv.FormatInt(time.Now().UnixNano(), 36),
		execStartTicks: 1, clientEnded: make(chan struct{}), stopClient: func() { clientStopped.Store(true) }, stopSequence: newExecStopSequence()}

	startTime := time.Now()
	go func() {
		defer close(stopReturned)
		terminator.requestStop()
		terminator.stopSequence.await()
	}()
	select {
	case <-blockedStat:
	case <-time.After(execCleanupDeadline):
		t.Fatalf("the sweep never reached its first descriptor stat: the check would pass vacuously")
	}
	select {
	case <-stopReturned:
	case <-time.After(execCleanupDeadline + returnSlack):
		t.Fatalf("the stop was still waiting for the blocked sweep %v after it began, want about %v", time.Since(startTime), execCleanupDeadline)
	}
	if got := outputCapture.result().Cleanup; got != types.ExecCleanupIncomplete {
		t.Errorf("cleanup %q, want %q", got, types.ExecCleanupIncomplete)
	}
	if !clientStopped.Load() {
		t.Errorf("the client that never ended was not stopped")
	}
}
