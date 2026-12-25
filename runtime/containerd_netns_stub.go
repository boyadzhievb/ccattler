// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

//go:build !linux

package runtime

import "fmt"

// createNetworkNamespace is a stub for non-Linux platforms. Container
// networking requires Linux kernel namespaces.
func createNetworkNamespace(netnsPath string) error {
	return fmt.Errorf("network namespaces are only supported on Linux (%s)", netnsPath)
}

// deleteNetworkNamespace is a no-op stub for non-Linux platforms.
func deleteNetworkNamespace(string) error { return nil }

// namespaceHasProcess cannot be answered on this platform.
func namespaceHasProcess(netnsPath string) (bool, error) {
	return false, fmt.Errorf("network namespaces are only supported on Linux (%s)", netnsPath)
}
