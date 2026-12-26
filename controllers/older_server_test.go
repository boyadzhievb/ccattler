// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// older_server_test.go drives an upgrade server by server on one store: no newer server leads or
// converts a node while a server of an earlier version reports (M370 D12).
package controllers

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

const (
	// olderReport is the keyring report of a server before M370.
	olderReport = `{"version":"1.121.1","active_kek_version":1,"legacy_key_state":"retired","root_check":"ok"}`
	// currentReport is the report of a server that knows the administrative state.
	currentReport = `{"version":"1.122.0","active_kek_version":1,"legacy_key_state":"retired","root_check":"ok","node_administrative_state":true}`
)

// unreadableReportsStore fails every scan of the server reports.
type unreadableReportsStore struct{ store.StateStore }

// Scan fails for the reports.
func (unreadable unreadableReportsStore) Scan(ctx context.Context, prefix string) ([]store.Fact, error) {
	if prefix == types.ScanObservedKeyringReplicas {
		return nil, errors.New("injected scan error")
	}
	return unreadable.StateStore.Scan(ctx, prefix)
}

// newUpgradeStore returns a store with a disabled and a drained node in the old form.
func newUpgradeStore(t *testing.T, factStore store.StateStore) store.StateStore {
	t.Helper()
	seedOldNode(t, factStore, "node-1", "disabled", 0)
	seedOldNode(t, factStore, "node-2", "draining", 0)
	return factStore
}

// putReport writes a server's report.
func putReport(t *testing.T, factStore store.StateStore, serverID string, report string) {
	t.Helper()
	putFactValues(t, factStore, map[string]string{types.KeyObservedKeyringReplica(serverID): report})
}

// newServerElection is the election of the HA runner cmd/cca wires for the server "cp-new".
func newServerElection(factStore store.StateStore) *LeaderElection {
	haRunner := NewHARunner(factStore, "cp-new", NewMetricsCollector(), LeadershipConversionsPrecondition(factStore))
	haRunner.election.onAcquired = nil
	return haRunner.election
}

// assertNotConverted fails unless both nodes are as the old version left them.
func assertNotConverted(t *testing.T, factStore store.StateStore) {
	t.Helper()
	assertNodeFacts(t, factStore, "node-1", "disabled", "")
	assertNodeFacts(t, factStore, "node-2", "draining", "")
}

// TestNewServerWaitsForOlderServers: spec node-administration, "New standby beside an old leader".
func TestNewServerWaitsForOlderServers(t *testing.T) {
	for name, testCase := range map[string]struct {
		prepare    func(t *testing.T, factStore store.StateStore) // prepare writes reports and leases.
		unreadable bool                                           // unreadable fails the scan of the reports.
		leads      bool                                           // leads is whether the new server leads.
	}{
		"old leader": {prepare: func(t *testing.T, factStore store.StateStore) {
			putReport(t, factStore, "cp-old", olderReport)
			putLeaderLease(t, factStore, "cp-old", 0)
		}},
		"old leader stopped, lease expired": {prepare: func(t *testing.T, factStore store.StateStore) {
			putReport(t, factStore, "cp-old", olderReport)
			putLeaderLease(t, factStore, "cp-old", time.Hour)
		}},
		"old server without controllers": {prepare: func(t *testing.T, factStore store.StateStore) {
			putReport(t, factStore, "cp-api", olderReport)
		}},
		"undecodable report": {prepare: func(t *testing.T, factStore store.StateStore) {
			putReport(t, factStore, "cp-odd", "not json")
		}},
		"unreadable reports": {prepare: func(*testing.T, store.StateStore) {}, unreadable: true},
		"report ended": {prepare: func(t *testing.T, factStore store.StateStore) {
			putLeaderLease(t, factStore, "cp-old", time.Hour)
		}, leads: true},
		"own old report": {prepare: func(t *testing.T, factStore store.StateStore) {
			putReport(t, factStore, "cp-new", olderReport)
		}, leads: true},
		"current servers": {prepare: func(t *testing.T, factStore store.StateStore) {
			putReport(t, factStore, "cp-2", currentReport)
		}, leads: true},
		"one server alone": {prepare: func(*testing.T, store.StateStore) {}, leads: true},
	} {
		t.Run(name, func(t *testing.T) {
			memory := store.NewMemoryStore()
			defer func() { _ = memory.Close() }()
			factStore := newUpgradeStore(t, memory)
			testCase.prepare(t, factStore)
			if testCase.unreadable {
				factStore = unreadableReportsStore{StateStore: factStore}
			}
			election := newServerElection(factStore)

			election.tryAcquireOrRenew(t.Context())
			election.tryAcquireOrRenew(t.Context())

			if election.IsLeader() != testCase.leads {
				t.Errorf("leads = %v, want %v", election.IsLeader(), testCase.leads)
			}
			assertNotConverted(t, memory)
		})
	}
}

// putLeaderLease writes the lease of serverID, renewed age ago.
func putLeaderLease(t *testing.T, factStore store.StateStore, serverID string, age time.Duration) {
	t.Helper()
	putFactValues(t, factStore, map[string]string{
		leaderLeaseKey: strconv.FormatInt(time.Now().Add(-age).UnixMilli(), 10), leaderLeaseHolderKey: serverID})
}

// TestLeaderGoesOnBesideOlderServer: a leader that already leads renews when an older server appears.
func TestLeaderGoesOnBesideOlderServer(t *testing.T) {
	memory := store.NewMemoryStore()
	defer func() { _ = memory.Close() }()
	election := newServerElection(memory)
	election.tryAcquireOrRenew(t.Context())
	putReport(t, memory, "cp-old", olderReport)
	before := readValue(memory, leaderLeaseKey)
	time.Sleep(2 * time.Millisecond)

	election.tryAcquireOrRenew(t.Context())

	if !election.IsLeader() || readValue(memory, leaderLeaseKey) == before {
		t.Error("the leader did not go on renewing")
	}
}

// TestHeldBackLeadershipIsLoggedOnce: the older server is named once per change, not on every tick.
func TestHeldBackLeadershipIsLoggedOnce(t *testing.T) {
	var output strings.Builder
	previous := logging.Default()
	logging.SetDefault(logging.New(&output, logging.LevelInfo, logging.FormatHuman))
	defer logging.SetDefault(previous)
	memory := store.NewMemoryStore()
	defer func() { _ = memory.Close() }()
	putReport(t, memory, "cp-old", olderReport)
	election := newServerElection(memory)

	for range 3 {
		election.tryAcquireOrRenew(t.Context())
	}

	if count := strings.Count(output.String(), "cp-old"); count != 1 {
		t.Errorf("cp-old is logged %d times: %s", count, output.String())
	}
}

// TestConversionOnlyAfterLeadership: spec node-administration, "Leader upgraded last".
func TestConversionOnlyAfterLeadership(t *testing.T) {
	memory := store.NewMemoryStore()
	defer func() { _ = memory.Close() }()
	testConversionOnlyAfterLeadership(t, memory, func() {
		if deleteError := memory.Delete(context.Background(), types.KeyObservedKeyringReplica("cp-old")); deleteError != nil {
			t.Fatal(deleteError)
		}
	}, func() { putReport(t, memory, "cp-old", olderReport) })
}

// testConversionOnlyAfterLeadership starts a new server beside an old one, ends the old one's report and
// checks the facts the first controller reads.
func testConversionOnlyAfterLeadership(t *testing.T, factStore store.StateStore, endReport func(), startReport func()) {
	t.Helper()
	newUpgradeStore(t, factStore)
	startReport()
	putLeaderLease(t, factStore, "cp-old", time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	RunControllersAfterResourceMigration(ctx, factStore, func() {}) // what a server does when it starts
	assertNotConverted(t, factStore)
	firstFacts := make(chan map[string]types.NodeAvailability, 1)
	probe := NewCustomController("first-facts", []string{types.ScanObservedNodes, types.ScanDesiredNodes},
		func(_ context.Context, facts *FactMap) ([]Change, error) {
			select {
			case firstFacts <- types.ParseNodeAvailability(facts.Raw()):
			default:
			}
			return nil, nil
		})
	haRunner := NewHARunner(factStore, "cp-new", NewMetricsCollector(), LeadershipConversionsPrecondition(factStore), probe)
	haRunner.election.renewInterval = 20 * time.Millisecond
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		_ = haRunner.Run(ctx)
	}()
	defer func() { cancel(); <-finished }()

	select {
	case <-firstFacts:
		t.Fatal("controllers ran while the old server reports")
	case <-time.After(200 * time.Millisecond):
	}
	assertNotConverted(t, factStore)
	endReport()

	select {
	case availabilities := <-firstFacts:
		for nodeID, decision := range map[string]types.NodeAdministrativeState{
			"node-1": types.NodeAdministrativeDisabled, "node-2": types.NodeAdministrativeDraining} {
			availability := availabilities[nodeID]
			if availability.AdministrativeState != decision || availability.Liveness != types.NodeAlive || availability.MayGetInstances() {
				t.Errorf("the first controller reads %s as %+v", nodeID, availability)
			}
		}
	case <-time.After(migrationTestTimeout):
		t.Fatal("the new server never led")
	}
}
