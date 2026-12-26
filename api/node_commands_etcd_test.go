// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

//go:build etcd_integration

package api

import (
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/store/etcdtest"
)

// TestConcurrentNodeCommandsOnEtcd: the commands' conflicts against a real etcd (M370 D6).
func TestConcurrentNodeCommandsOnEtcd(t *testing.T) {
	testConcurrentNodeCommands(t, newEtcdNodeStore)
}

// newEtcdNodeStore returns a store of its own etcd that the test closes.
func newEtcdNodeStore(t *testing.T) store.StateStore {
	t.Helper()
	server := etcdtest.Start(t)
	factStore, openError := store.NewEtcdStore(store.EtcdStoreConfig{Endpoints: []string{server.ClientURL()}, KeyPrefix: "/command-test/"})
	if openError != nil {
		t.Fatal(openError)
	}
	t.Cleanup(func() { _ = factStore.Close() })
	return factStore
}

// TestNodeCommandDuringConversionOnEtcd: enable-node and the conversion on a real etcd (M370 D9).
func TestNodeCommandDuringConversionOnEtcd(t *testing.T) {
	testNodeCommandDuringConversion(t, newEtcdNodeStore)
}
