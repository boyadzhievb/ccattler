// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

//go:build etcd_integration

package controllers

import (
	"context"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/store/etcdtest"
)

// handoverSlack is the scheduling time allowed beside one renewal interval.
const handoverSlack = time.Second

// leaseReadStore tells when its server has read the lease.
type leaseReadStore struct {
	store.StateStore
	read chan struct{} // read receives the first read of the lease.
}

// Get reads and, for the lease, reports it.
func (watched leaseReadStore) Get(ctx context.Context, key string) (*store.Fact, error) {
	fact, getError := watched.StateStore.Get(ctx, key)
	if key == leaderLeaseKey {
		select {
		case watched.read <- struct{}{}:
		default:
		}
	}
	return fact, getError
}

// openEtcdStore opens one server's connection to the test etcd.
func openEtcdStore(t *testing.T, server *etcdtest.Server) store.StateStore {
	t.Helper()
	factStore, openError := store.NewEtcdStore(store.EtcdStoreConfig{Endpoints: []string{server.ClientURL()}, KeyPrefix: "/handover-test/"})
	if openError != nil {
		t.Fatal(openError)
	}
	t.Cleanup(func() { _ = factStore.Close() })
	return factStore
}

// TestStoppedLeaderReleasesLeaseAndControllersOnEtcd: spec leader-election, "Normal stop", on a real etcd.
func TestStoppedLeaderReleasesLeaseAndControllersOnEtcd(t *testing.T) {
	testStoppedLeaderReleases(t, openEtcdStore(t, etcdtest.Start(t)))
}

// TestStandbyLeadsSoonAfterNormalStopOnEtcd: spec leader-election, "Next leader", with the production times.
func TestStandbyLeadsSoonAfterNormalStopOnEtcd(t *testing.T) {
	captureLogs(t)
	server := etcdtest.Start(t)
	leaderStore := openEtcdStore(t, server)
	standbyStore := leaseReadStore{StateStore: openEtcdStore(t, server), read: make(chan struct{}, 1)}
	probe := newStopProbe(false)
	leader := startLeader(t, leaderStore, probe, func(election *LeaderElection) {
		election.renewInterval = defaultLeaderLeaseRenewInterval
	})
	standbyLeads := make(chan struct{})
	standby := NewLeaderElection(standbyStore, LeaderElectionConfig{NodeID: "cp-2",
		OnAcquired: func() { close(standbyLeads) }})
	standbyContext, stopStandby := context.WithCancel(context.Background())
	standbyEnded := make(chan struct{})
	go func() { defer close(standbyEnded); _ = standby.Run(standbyContext) }()
	t.Cleanup(func() { stopStandby(); waitClosed(t, standbyEnded, "the standby to end") })

	waitClosed(t, standbyStore.read, "the standby to see the lease held")

	leader.stopAndWait(t, shutdownTestDeadline)
	released := time.Now()

	select {
	case <-standbyLeads:
		t.Logf("the standby led %s after the release", time.Since(released))
	case <-time.After(defaultLeaderLeaseRenewInterval + handoverSlack):
		t.Fatalf("the standby did not lead within %s of the stop", defaultLeaderLeaseRenewInterval+handoverSlack)
	}
}
