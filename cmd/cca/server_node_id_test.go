// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// TestServerAPINamesItsOwnReport: the API server cca server builds skips its own report, which the
// version before may have written, when it asks for older servers (M370 D12).
func TestServerAPINamesItsOwnReport(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer func() { _ = factStore.Close() }()
	for key, value := range map[string]string{
		types.KeyObservedNodeState("node-1"):      string(types.NodeAlive),
		types.KeyObservedKeyringReplica("cp-new"): `{"version":"1.121.1"}`,
	} {
		if _, putError := factStore.Put(t.Context(), key, []byte(value)); putError != nil {
			t.Fatal(putError)
		}
	}
	rootKey, keyError := security.GenerateMasterKey()
	if keyError != nil {
		t.Fatal(keyError)
	}
	rootKeyProvider, providerError := security.NewLocalKeyProvider(rootKey)
	if providerError != nil {
		t.Fatal(providerError)
	}
	keyringCodec, codecError := security.NewKeyringEnvelopeCodec(t.Context(), factStore, rootKeyProvider, nil)
	if codecError != nil {
		t.Fatal(codecError)
	}
	parsedConfig := parseTokenSigningTestServerArgs(t, "--node-id", "cp-new")
	identity, identityError := loadServerTokenSigningIdentity(t.Context(), factStore, keyringCodec, parsedConfig)
	if identityError != nil {
		t.Fatal(identityError)
	}
	testServer := httptest.NewServer(buildClusterAPIServer(factStore, nil, identity, parsedConfig).Handler())
	defer testServer.Close()

	response, postError := http.Post(testServer.URL+"/api/node/disable", "application/json", strings.NewReader(`{"node_id":"node-1"}`))
	if postError != nil {
		t.Fatal(postError)
	}
	_ = response.Body.Close()

	if response.StatusCode != http.StatusOK {
		t.Errorf("answer %d, want the server's own report skipped", response.StatusCode)
	}
}
