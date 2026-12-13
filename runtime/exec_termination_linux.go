// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

//go:build linux

package runtime

import (
	"errors"
	"syscall"

	"golang.org/x/sys/unix"
)

// execProcessInspectionSupported is true where the agent can read the container's processes and signal them by pidfd.
const execProcessInspectionSupported = true

// pidfdExecSignaller signals through pidfds, so a PID that was reused cannot receive the signal.
type pidfdExecSignaller struct {
	procRoot           string  // procRoot is the host's /proc directory
	containerNamespace fileKey // containerNamespace is the container's PID namespace; no process outside it is signalled
}

// newExecProcessSignaller returns the signaller for the container whose init is initProcessID.
func newExecProcessSignaller(procRoot string, initProcessID int) (execProcessSignaller, error) {
	containerNamespace, namespaceError := readFileKey(processPath(procRoot, initProcessID, "ns/pid"))
	if namespaceError != nil {
		return nil, namespaceError
	}
	return &pidfdExecSignaller{procRoot: procRoot, containerNamespace: containerNamespace}, nil
}

// signalProcess opens a pidfd, checks again that the process still has the start time and PID namespace the
// termination read, then signals through the pidfd. A process that is gone or changed is left alone.
func (signaller *pidfdExecSignaller) signalProcess(processID int, expectedStartTicks uint64, signal syscall.Signal) error {
	processDescriptor, openError := unix.PidfdOpen(processID, 0)
	if errors.Is(openError, unix.ESRCH) {
		return nil
	}
	if openError != nil {
		return openError
	}
	defer func() { _ = unix.Close(processDescriptor) }()
	statFields, statError := readProcessStat(signaller.procRoot, processID)
	if statError != nil || statFields.startTicks != expectedStartTicks {
		return nil
	}
	processNamespace, namespaceError := readFileKey(processPath(signaller.procRoot, processID, "ns/pid"))
	if namespaceError != nil || processNamespace != signaller.containerNamespace {
		return nil
	}
	if sendError := unix.PidfdSendSignal(processDescriptor, signal, nil, 0); sendError != nil && !errors.Is(sendError, unix.ESRCH) {
		return sendError
	}
	return nil
}
