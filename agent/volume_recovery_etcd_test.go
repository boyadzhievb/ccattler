// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

//go:build etcd_integration

package agent

import (
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/store/etcdtest"
)

// recoveryStoreBackend is a store implementation the concurrent recovery test runs against.
type recoveryStoreBackend struct {
	name      string                              // name is the subtest name.
	openStore func(t *testing.T) store.StateStore // openStore returns a fresh store that is closed with the test.
}

// concurrentRecoveryBackends lists the stores the test runs on: memory and a real etcd.
func concurrentRecoveryBackends() []recoveryStoreBackend {
	return []recoveryStoreBackend{
		{name: "memory", openStore: openMemoryRecoveryStore},
		{name: "etcd", openStore: openEtcdRecoveryStore},
	}
}

// openEtcdRecoveryStore starts an etcd for the test and opens an EtcdStore on it.
func openEtcdRecoveryStore(t *testing.T) store.StateStore {
	t.Helper()
	etcdServer := etcdtest.Start(t, etcdtest.WithName("volume-recovery"))
	etcdStore, connectionError := store.NewEtcdStore(store.EtcdStoreConfig{
		Endpoints: []string{etcdServer.ClientURL()}, KeyPrefix: "/ccattler-test/VolumeRecovery/"})
	if connectionError != nil {
		t.Fatalf("NewEtcdStore: %v", connectionError)
	}
	t.Cleanup(func() { _ = etcdStore.Close() })
	return etcdStore
}
