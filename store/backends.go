// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package store

import (
	"fmt"
	"strings"
)

// Backend names a store implementation `cca server` and `cca agent` can
// select with --store. Backends lists them; the contract suite runs on each
// (M304 D1).
type Backend string

const (
	// BackendMemory is the in-process MemoryStore (tests and `cca run`).
	BackendMemory Backend = "memory"
	// BackendEtcd is the EtcdStore every cluster runs on.
	BackendEtcd Backend = "etcd"
)

// Backends returns every backend the daemons accept, in a fixed order.
func Backends() []Backend {
	return []Backend{BackendMemory, BackendEtcd}
}

// BackendNames returns the accepted backends as "memory, etcd", for flag
// help and error messages.
func BackendNames() string {
	backendNames := make([]string, 0, len(Backends()))
	for _, backend := range Backends() {
		backendNames = append(backendNames, string(backend))
	}
	return strings.Join(backendNames, ", ")
}

// ParseBackend returns the backend named name, or an error that names the
// value and lists the accepted backends.
func ParseBackend(name string) (Backend, error) {
	for _, backend := range Backends() {
		if string(backend) == name {
			return backend, nil
		}
	}
	return "", fmt.Errorf("unknown store backend %q (accepted: %s)", name, BackendNames())
}
