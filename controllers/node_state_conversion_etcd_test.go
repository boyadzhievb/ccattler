// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

//go:build etcd_integration

package controllers

import (
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/store/etcdtest"
	"github.com/boyadzhievb/ccattler/types"
)

// TestNodeStateConversionOnEtcd: the conversion's compares and writes on a real etcd (M370 D9).
func TestNodeStateConversionOnEtcd(t *testing.T) {
	server := etcdtest.Start(t)
	factStore, openError := store.NewEtcdStore(store.EtcdStoreConfig{Endpoints: []string{server.ClientURL()}, KeyPrefix: "/conversion-test/"})
	if openError != nil {
		t.Fatal(openError)
	}
	t.Cleanup(func() { _ = factStore.Close() })
	testConvertOldStates(t, factStore)
}

// TestConversionOnlyAfterLeadershipOnEtcd: the old server's report ends with its real lease (M370 D12).
func TestConversionOnlyAfterLeadershipOnEtcd(t *testing.T) {
	server := etcdtest.Start(t)
	factStore, openError := store.NewEtcdStore(store.EtcdStoreConfig{Endpoints: []string{server.ClientURL()}, KeyPrefix: "/upgrade-test/"})
	if openError != nil {
		t.Fatal(openError)
	}
	t.Cleanup(func() { _ = factStore.Close() })
	testConversionOnlyAfterLeadership(t, factStore, func() {}, func() {
		leaseID, grantError := factStore.GrantLease(t.Context(), oldReportLeaseSeconds)
		if grantError != nil {
			t.Fatal(grantError)
		}
		if _, putError := factStore.PutWithLease(t.Context(), types.KeyObservedKeyringReplica("cp-old"), []byte(olderReport), leaseID); putError != nil {
			t.Fatal(putError)
		}
	})
}

// oldReportLeaseSeconds is the TTL of the old server's report on etcd.
const oldReportLeaseSeconds = 3
