// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

//go:build !linux

package runtime

import (
	"context"
	"errors"
)

// errLeftoversNeedLinux is the answer of every question about a leftover on this platform.
var errLeftoversNeedLinux = errors.New("leftovers of container starts can be read on Linux only")

// newMachineLeftoverHost returns a host on which nothing can be read but runc's states, of which there are none.
func newMachineLeftoverHost() leftoverHost {
	states := runcStates{directory: runcStateDirectory}
	return leftoverHost{
		listRuntimeRecords:  states.list,
		readRuntimeRecord:   states.read,
		removeRuntimeRecord: states.remove,
		cgroupProcesses:     func(string) ([]int, bool, error) { return nil, false, errLeftoversNeedLinux },
		namespaceProcesses:  func(string) ([]int, error) { return nil, errLeftoversNeedLinux },
		isRuntimeInit:       func(int) (bool, error) { return false, errLeftoversNeedLinux },
		mountedElsewhere:    func(context.Context, []string) ([]string, error) { return nil, errLeftoversNeedLinux },
	}
}
