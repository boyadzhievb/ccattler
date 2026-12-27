// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"errors"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// unscannableStore fails the scans of one prefix.
type unscannableStore struct {
	store.StateStore        // StateStore does the rest.
	prefix           string // prefix is the scan that fails.
}

// Scan fails for the configured prefix.
func (unscannable *unscannableStore) Scan(ctx context.Context, prefix string) ([]store.Fact, error) {
	if prefix == unscannable.prefix {
		return nil, errors.New("deadline exceeded")
	}
	return unscannable.StateStore.Scan(ctx, prefix)
}

// TestDataPlanePassReportsFailures: spec node-network, what counts as a successful setup: everything was
// read and programmed. A fact that cannot be used is skipped and does not count.
func TestDataPlanePassReportsFailures(t *testing.T) {
	cases := map[string]struct {
		spoil func(*testing.T, *startFixture) // spoil breaks one thing.
		fails bool                            // fails is whether the pass counts as failed.
	}{
		"all well":          {func(*testing.T, *startFixture) {}, false},
		"programming fails": {func(_ *testing.T, fixture *startFixture) { fixture.plane.fail(errNetworkBroken) }, true},
		"a port fact is no number": {func(t *testing.T, fixture *startFixture) {
			fixture.put(t, types.KeyNetworkVIPServicePort("web"), "eighty")
		}, false},
		"the service addresses cannot be read": {func(_ *testing.T, fixture *startFixture) {
			fixture.nodeAgent.dataPlaneReconciler.factStore = &unscannableStore{fixture.store, types.ScanNetworkVIPs}
		}, true},
		"the routes cannot be read": {func(_ *testing.T, fixture *startFixture) {
			fixture.nodeAgent.dataPlaneReconciler.factStore = &unscannableStore{fixture.store, types.ScanDesiredRoutes}
		}, true},
		"the backends cannot be read": {func(_ *testing.T, fixture *startFixture) {
			fixture.nodeAgent.dataPlaneReconciler.factStore = &unscannableStore{fixture.store, types.ScanEndpoints + "web/"}
		}, true},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			fixture := newStartFixture(t, startLongWait)
			fixture.addRemoteBackend(t, "web-remote", startRemoteIP)
			testCase.spoil(t, fixture)
			passError := fixture.nodeAgent.dataPlaneReconciler.Reconcile(context.Background())
			if failed := passError != nil; failed != testCase.fails {
				t.Errorf("pass error = %v, want failed %v", passError, testCase.fails)
			}
		})
	}
}

// TestUnusablePeerDoesNotHoldInitStepsOverVXLAN: a peer whose recorded address or subnet cannot be used is
// skipped and no failure; a command that fails on this machine is one.
func TestUnusablePeerDoesNotHoldInitStepsOverVXLAN(t *testing.T) {
	fakeNetworkCommands(t, 2)
	vxlanReconciler := NewVXLANReconciler(startNodeID, store.NewMemoryStore(), "127.0.0.1", "10.100.0.0/16")
	cases := map[string]struct {
		peer  peerNodeInfo // peer is the recorded node.
		fails bool         // fails is whether the pass counts as failed.
	}{
		"unusable subnet":  {peerNodeInfo{nodeID: "b", advertiseAddress: "192.0.2.2", subnetCIDR: "none"}, false},
		"unusable address": {peerNodeInfo{nodeID: "b", advertiseAddress: "none", subnetCIDR: "10.100.2.0/24"}, false},
		"a command fails":  {peerNodeInfo{nodeID: "b", advertiseAddress: "192.0.2.2", subnetCIDR: "10.100.2.0/24"}, true},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			passError := vxlanReconciler.programPeerRoutes(context.Background(), []peerNodeInfo{testCase.peer})
			if failed := passError != nil; failed != testCase.fails {
				t.Errorf("error = %v, want failed %v", passError, testCase.fails)
			}
		})
	}
}
