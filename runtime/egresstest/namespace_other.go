// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

//go:build !linux

package egresstest

import "testing"

// RunInPrivateNetwork skips the calling test: private network namespaces need Linux. It is here for test files
// that are built on every system.
func RunInPrivateNetwork(t *testing.T, _ string) bool {
	t.Helper()
	t.Skip("private network namespaces need Linux")
	return false
}
