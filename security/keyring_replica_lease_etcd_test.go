// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

//go:build etcd_integration

package security

import (
	"context"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/store/etcdtest"
	"github.com/boyadzhievb/ccattler/types"
	clientv3 "go.etcd.io/etcd/client/v3"
)

// TestKeyringReplicaReportIsLeasedOnEtcd: on a real etcd the report carries a
// lease etcd knows, and the second tick renews that lease instead of granting a
// new one (spec secret-keyring, "Store with leases").
func TestKeyringReplicaReportIsLeasedOnEtcd(t *testing.T) {
	ctx := context.Background()
	etcdServer := etcdtest.Start(t, etcdtest.WithName("keyring-replica-report"))
	etcdStore, openError := store.NewEtcdStore(store.EtcdStoreConfig{Endpoints: []string{etcdServer.ClientURL()}})
	if openError != nil {
		t.Fatal(openError)
	}
	t.Cleanup(func() { _ = etcdStore.Close() })
	recordingStore := &leaseRecordingStore{StateStore: etcdStore}
	keyringCodec := newReplicaReportTestCodec(t, recordingStore)
	firstLeaseID := keyringCodec.publishKeyringReplicaReport(ctx, "cp-1", "v-test", 0)
	secondLeaseID := keyringCodec.publishKeyringReplicaReport(ctx, "cp-1", "v-test", firstLeaseID)
	if firstLeaseID == 0 || secondLeaseID != firstLeaseID {
		t.Fatalf("leases %d then %d, want one granted lease kept by renewal", firstLeaseID, secondLeaseID)
	}
	if recordingStore.grantCalls != 1 || len(recordingStore.renewedLeaseIDs) != 1 || recordingStore.renewedLeaseIDs[0] != firstLeaseID {
		t.Errorf("%d grants, renewals %v; want one grant and one renewal of %d", recordingStore.grantCalls, recordingStore.renewedLeaseIDs, firstLeaseID)
	}
	reportFact, getError := etcdStore.Get(ctx, types.KeyObservedKeyringReplica("cp-1"))
	if getError != nil || reportFact.LeaseID != firstLeaseID {
		t.Fatalf("report %v (%v), want it under lease %d", reportFact, getError, firstLeaseID)
	}
	timeToLive, ttlError := etcdServer.Client().TimeToLive(ctx, clientv3.LeaseID(firstLeaseID))
	if ttlError != nil || timeToLive.TTL <= 0 {
		t.Errorf("etcd does not know lease %d: TTL %v, %v", firstLeaseID, timeToLive, ttlError)
	}
}
