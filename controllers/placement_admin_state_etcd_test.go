// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

//go:build etcd_integration

package controllers_test

import (
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/store/etcdtest"
)

// TestPlacementLosesAgainstDisableOnEtcd: the refusal against a real etcd,
// whose compare of a missing key differs from the memory store's.
func TestPlacementLosesAgainstDisableOnEtcd(t *testing.T) {
	for _, scenario := range lossScenarios() {
		t.Run(scenario.name, func(t *testing.T) {
			server := etcdtest.Start(t)
			factStore, openError := store.NewEtcdStore(store.EtcdStoreConfig{Endpoints: []string{server.ClientURL()}, KeyPrefix: "/placement-test/"})
			if openError != nil {
				t.Fatal(openError)
			}
			t.Cleanup(func() { _ = factStore.Close() })
			testPlacementLoses(t, factStore, scenario, "disabled")
		})
	}
}
