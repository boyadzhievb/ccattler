// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

//go:build !etcd_integration

package agent

import (
	"testing"

	"github.com/boyadzhievb/ccattler/store"
)

// recoveryStoreBackend is a store implementation the concurrent recovery test runs against.
type recoveryStoreBackend struct {
	name      string                              // name is the subtest name.
	openStore func(t *testing.T) store.StateStore // openStore returns a fresh store that is closed with the test.
}

// concurrentRecoveryBackends lists the stores the test runs on: the memory store here;
// the etcd_integration build adds etcd (volume_recovery_etcd_test.go).
func concurrentRecoveryBackends() []recoveryStoreBackend {
	return []recoveryStoreBackend{{name: "memory", openStore: openMemoryRecoveryStore}}
}
