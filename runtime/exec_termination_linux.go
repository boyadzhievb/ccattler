// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

//go:build linux

package runtime

import (
	"errors"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
)

// execProcessInspectionSupported is true where the agent can read the container's processes and signal them by pidfd.
const execProcessInspectionSupported = true

// pidfdExecSignaller signals through pidfds, so a PID that was reused cannot receive the signal. The pidfd
// opened and verified for a SIGSTOP is kept, so the later SIGKILL goes through it without looking the PID up again.
type pidfdExecSignaller struct {
	procRoot           string              // procRoot is the host's /proc directory
	containerNamespace fileKey             // containerNamespace is the container's PID namespace; no process outside it is signalled
	mutex              sync.Mutex          // mutex guards held
	held               map[int]heldProcess // held maps a stopped process to the pidfd opened and verified for it
}

// heldProcess is a pidfd the signaller opened and verified, with the start time it verified.
type heldProcess struct {
	descriptor int    // descriptor is the open pidfd
	startTicks uint64 // startTicks is the start time checked when it was opened
}

// newExecProcessSignaller returns the signaller for the container whose init is initProcessID.
func newExecProcessSignaller(procRoot string, initProcessID int) (execProcessSignaller, error) {
	containerNamespace, namespaceError := readFileKey(processPath(procRoot, initProcessID, "ns/pid"))
	if namespaceError != nil {
		return nil, namespaceError
	}
	return &pidfdExecSignaller{procRoot: procRoot, containerNamespace: containerNamespace, held: map[int]heldProcess{}}, nil
}

// signalProcess signals processID. A pidfd kept from the SIGSTOP of the same process and start time is used
// as it is; otherwise one is opened and, after the start time and PID namespace are read again, used. A
// process that is gone or changed is left alone.
func (signaller *pidfdExecSignaller) signalProcess(processID int, expectedStartTicks uint64, signal syscall.Signal) error {
	signaller.mutex.Lock()
	defer signaller.mutex.Unlock()
	processDescriptor, isHeld := signaller.heldDescriptor(processID, expectedStartTicks)
	if !isHeld {
		var openError error
		if processDescriptor, openError = signaller.openVerifiedProcess(processID, expectedStartTicks); processDescriptor < 0 {
			return openError
		}
	}
	sendError := unix.PidfdSendSignal(processDescriptor, signal, nil, 0)
	if signal == syscall.SIGSTOP && sendError == nil {
		signaller.held[processID] = heldProcess{descriptor: processDescriptor, startTicks: expectedStartTicks}
	} else {
		delete(signaller.held, processID)
		_ = unix.Close(processDescriptor)
	}
	if sendError != nil && !errors.Is(sendError, unix.ESRCH) {
		return sendError
	}
	return nil
}

// heldDescriptor returns the kept pidfd of processID when it was verified with startTicks.
func (signaller *pidfdExecSignaller) heldDescriptor(processID int, startTicks uint64) (int, bool) {
	kept, isHeld := signaller.held[processID]
	return kept.descriptor, isHeld && kept.startTicks == startTicks
}

// openVerifiedProcess opens a pidfd and checks again that the process still has the start time and PID
// namespace the termination read. It returns -1 (with the error, nil for a process that is gone or changed)
// when the process must not be signalled.
func (signaller *pidfdExecSignaller) openVerifiedProcess(processID int, expectedStartTicks uint64) (int, error) {
	processDescriptor, openError := unix.PidfdOpen(processID, 0)
	if openError != nil {
		if errors.Is(openError, unix.ESRCH) {
			return -1, nil
		}
		return -1, openError
	}
	statFields, statError := readProcessStat(signaller.procRoot, processID)
	if statError != nil || statFields.startTicks != expectedStartTicks {
		_ = unix.Close(processDescriptor)
		return -1, nil
	}
	processNamespace, namespaceError := readFileKey(processPath(signaller.procRoot, processID, "ns/pid"))
	if namespaceError != nil || processNamespace != signaller.containerNamespace {
		_ = unix.Close(processDescriptor)
		return -1, nil
	}
	return processDescriptor, nil
}

// Close closes every pidfd kept for a stopped process. It is safe to call more than once.
func (signaller *pidfdExecSignaller) Close() error {
	signaller.mutex.Lock()
	defer signaller.mutex.Unlock()
	for processID, kept := range signaller.held {
		_ = unix.Close(kept.descriptor)
		delete(signaller.held, processID)
	}
	return nil
}
