// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

//go:build !linux

package runtime

import "errors"

// execProcessInspectionSupported is false off Linux: the container's processes cannot be read or signalled.
const execProcessInspectionSupported = false

// errExecProcessInspectionUnsupported is returned where no signaller exists.
var errExecProcessInspectionUnsupported = errors.New("exec process inspection is only supported on Linux")

// newExecProcessSignaller has no implementation off Linux.
func newExecProcessSignaller(string, int) (execProcessSignaller, error) {
	return nil, errExecProcessInspectionUnsupported
}
