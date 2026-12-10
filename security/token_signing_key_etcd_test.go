// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

//go:build etcd_integration

package security

import (
	"context"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/store/etcdtest"
)

// tokenSigningEtcdKeyPrefix namespaces the test's keys inside the test etcd.
const tokenSigningEtcdKeyPrefix = "/ccattler-token-signing-test/" //nolint:gosec // G101: a store key prefix, not a credential

// startTokenSigningTestEtcd starts a real etcd for the test with the shared
// harness (store/etcdtest) and returns its client URL.
func startTokenSigningTestEtcd(t *testing.T) string {
	t.Helper()
	return etcdtest.Start(t, etcdtest.WithName("token-signing-test")).ClientURL()
}

// openTokenSigningTestEtcdStore connects one replica's store, with its own
// etcd client, to the test etcd; the harness has already waited for etcd.
func openTokenSigningTestEtcdStore(t *testing.T, clientURL string) *store.EtcdStore {
	t.Helper()
	etcdStore, connectError := store.NewEtcdStore(store.EtcdStoreConfig{Endpoints: []string{clientURL},
		KeyPrefix: tokenSigningEtcdKeyPrefix})
	if connectError != nil {
		t.Fatalf("connect to etcd at %s: %v", clientURL, connectError)
	}
	t.Cleanup(func() { _ = etcdStore.Close() })
	return etcdStore
}

// TestTokenSigningKeyConcurrentFirstStartConvergesOnEtcd is the real-etcd
// tier of TestTokenSigningKeyConcurrentFirstStartConverges: four replicas,
// each with its own etcd client, start at once on an empty keyring area.
func TestTokenSigningKeyConcurrentFirstStartConvergesOnEtcd(t *testing.T) {
	clientURL := startTokenSigningTestEtcd(t)
	rootKeyProvider := newTestKeyProvider(t)
	replicaCodecs := make([]*KeyringEnvelopeCodec, tokenSigningTestReplicaCount)
	replicaStores := make([]store.StateStore, tokenSigningTestReplicaCount)
	for replicaIndex := range replicaCodecs {
		replicaStores[replicaIndex] = openTokenSigningTestEtcdStore(t, clientURL)
		keyringCodec, codecError := NewKeyringEnvelopeCodec(context.Background(), replicaStores[replicaIndex], rootKeyProvider, nil)
		if codecError != nil {
			t.Fatal(codecError)
		}
		replicaCodecs[replicaIndex] = keyringCodec
	}
	identities := startTokenSigningReplicasOnStores(t, replicaStores, replicaCodecs)
	if t.Failed() {
		return
	}
	assertReplicasConvergedOnOneIdentity(t, replicaStores[0], identities)
}

// TestUserTokenSurvivesServerRestartOnEtcd is the real-etcd tier of the
// restart case (CR1-L3): a replica creates the identity and mints a token,
// closes its etcd client; a restarted replica, with a new client and a new
// keyring codec, loads the same kid and issuer and accepts the token.
func TestUserTokenSurvivesServerRestartOnEtcd(t *testing.T) {
	ctx := context.Background()
	clientURL := startTokenSigningTestEtcd(t)
	rootKeyProvider := newTestKeyProvider(t)
	firstStore := openTokenSigningTestEtcdStore(t, clientURL)
	firstCodec, codecError := NewKeyringEnvelopeCodec(ctx, firstStore, rootKeyProvider, nil)
	if codecError != nil {
		t.Fatal(codecError)
	}
	firstIdentity, firstError := LoadOrCreateTokenSigningIdentity(ctx, firstStore, firstCodec, "", tokenSigningTestIssuerURL)
	if firstError != nil {
		t.Fatal(firstError)
	}
	userRevision := putTestUser(t, firstStore, "alice")
	token, mintError := firstIdentity.BuildUserTokenIssuer().MintUserToken("alice", "", nil, time.Hour, userRevision)
	if mintError != nil {
		t.Fatal(mintError)
	}
	if closeError := firstStore.Close(); closeError != nil {
		t.Fatal(closeError)
	}

	restartedStore := openTokenSigningTestEtcdStore(t, clientURL)
	restartedCodec, restartError := NewKeyringEnvelopeCodec(ctx, restartedStore, rootKeyProvider, nil)
	if restartError != nil {
		t.Fatal(restartError)
	}
	restartedIdentity, loadError := LoadOrCreateTokenSigningIdentity(ctx, restartedStore, restartedCodec, "", "https://restarted:9770")
	if loadError != nil {
		t.Fatal(loadError)
	}
	if restartedIdentity.ActiveKeyID() != firstIdentity.ActiveKeyID() || restartedIdentity.IssuerURL() != tokenSigningTestIssuerURL {
		t.Fatalf("restarted replica: kid %s issuer %s; want kid %s issuer %s", restartedIdentity.ActiveKeyID(),
			restartedIdentity.IssuerURL(), firstIdentity.ActiveKeyID(), tokenSigningTestIssuerURL)
	}
	result, authError := authenticateBearerToken(restartedIdentity.BuildInternalTokenAuthenticator(restartedStore), token)
	if authError != nil || result == nil || result.Principal != "user:alice" {
		t.Fatalf("token after the restart: %+v, %v; want user:alice", result, authError)
	}
}
