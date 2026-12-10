// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

//go:build etcd_integration

package store

import (
	"testing"

	"github.com/boyadzhievb/ccattler/store/etcdtest"
	clientv3 "go.etcd.io/etcd/client/v3"
)

// contractEtcdKeyPrefix is the daemons' default --store-prefix, so the suite
// runs the etcd store as clusters do.
const contractEtcdKeyPrefix = "/ccattler/"

// contractEtcdShortestLeaseTTLSeconds is etcd's minimum lease TTL with the
// default heartbeat (100 ms) and election timeout (1 s): 1.5 s, rounded up.
const contractEtcdShortestLeaseTTLSeconds = 2

// contractEtcdCompactionScratchKey is written so the compaction revision
// exists: etcd compacts only up to its current revision.
const contractEtcdCompactionScratchKey = "/contract-compaction-scratch"

// init registers the etcd harness: every case runs against a real etcd of its own.
func init() {
	storeContractHarnesses["etcd"] = storeContractHarness{
		openStore:               openEtcdContractStore,
		compactThrough:          compactEtcdContractStore,
		supportsLeases:          true,
		shortestLeaseTTLSeconds: contractEtcdShortestLeaseTTLSeconds,
	}
}

// openEtcdContractStore starts an etcd for the case and opens an EtcdStore on
// it with the production constructor.
func openEtcdContractStore(t *testing.T) StateStore {
	etcdServer := etcdtest.Start(t, etcdtest.WithName("store-contract"))
	etcdStore, openError := NewEtcdStore(EtcdStoreConfig{Endpoints: []string{etcdServer.ClientURL()}, KeyPrefix: contractEtcdKeyPrefix})
	if openError != nil {
		t.Fatalf("NewEtcdStore: %v", openError)
	}
	t.Cleanup(func() { _ = etcdStore.Close() })
	return etcdStore
}

// compactEtcdContractStore compacts etcd so every revision up to and
// including revision is gone: etcd keeps the compaction revision itself, so
// it compacts at revision + 1 (written first when it does not exist yet).
func compactEtcdContractStore(t contractT, stateStore StateStore, revision int64) {
	t.Helper()
	etcdStore, isEtcdStore := stateStore.(*EtcdStore)
	if !isEtcdStore {
		t.Fatalf("the etcd harness got a %T", stateStore)
	}
	if mustRevision(t, stateStore) <= revision {
		mustPut(t, stateStore, contractEtcdCompactionScratchKey, "compaction")
	}
	if _, compactError := etcdStore.etcdClient.Compact(t.Context(), revision+1, clientv3.WithCompactPhysical()); compactError != nil {
		t.Fatalf("Compact(%d): %v", revision+1, compactError)
	}
}
