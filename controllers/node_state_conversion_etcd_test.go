// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

//go:build etcd_integration

package controllers

import (
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/store/etcdtest"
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
