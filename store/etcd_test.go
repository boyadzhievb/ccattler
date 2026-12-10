// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

//go:build etcd_integration

package store

import (
	"context"
	"testing"

	"github.com/boyadzhievb/ccattler/store/etcdtest"
)

// etcd-only tests. The behaviour every backend shares is in the store contract
// suite (contract_test.go, harness in contract_etcd_test.go); each test here
// runs against an etcd of its own started by store/etcdtest (M304 task 2.5).

// createTestEtcdStore opens an EtcdStore under keyPrefix on etcdServer and
// closes it when the test ends.
func createTestEtcdStore(t *testing.T, etcdServer *etcdtest.Server, keyPrefix string) *EtcdStore {
	t.Helper()
	etcdStore, connectionError := NewEtcdStore(EtcdStoreConfig{Endpoints: []string{etcdServer.ClientURL()}, KeyPrefix: keyPrefix})
	if connectionError != nil {
		t.Fatalf("NewEtcdStore(%s): %v", keyPrefix, connectionError)
	}
	t.Cleanup(func() { _ = etcdStore.Close() })
	return etcdStore
}

// TestEtcdKeyPrefixIsolation: two stores with different key prefixes on one
// etcd write the same key without seeing each other's value.
func TestEtcdKeyPrefixIsolation(testInstance *testing.T) {
	etcdServer := etcdtest.Start(testInstance, etcdtest.WithName("prefix-isolation"))
	storeA := createTestEtcdStore(testInstance, etcdServer, "/ccattler-test/PrefixIsolation-A/")
	storeB := createTestEtcdStore(testInstance, etcdServer, "/ccattler-test/PrefixIsolation-B/")

	ctx := context.Background()

	storeA.Put(ctx, "/service/web/image", []byte("nginx:1.27"))
	storeB.Put(ctx, "/service/web/image", []byte("nginx:1.28"))

	factA, _ := storeA.Get(ctx, "/service/web/image")
	factB, _ := storeB.Get(ctx, "/service/web/image")

	if string(factA.Value) != "nginx:1.27" {
		testInstance.Fatalf("store A should have 'nginx:1.27', got '%s'", string(factA.Value))
	}
	if string(factB.Value) != "nginx:1.28" {
		testInstance.Fatalf("store B should have 'nginx:1.28', got '%s'", string(factB.Value))
	}
}
