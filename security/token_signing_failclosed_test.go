// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package security

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"errors"
	"maps"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// errRefusingLegacyKeyProvider is returned by refusingLegacyKeyProvider.
var errRefusingLegacyKeyProvider = errors.New("test: the legacy key must never be used for the token signing key")

// refusingLegacyKeyProvider stands in for secret-master.key on a legacy-mode
// replica and refuses, and counts, every use: the signing key must never
// depend on it (SA1-M1).
type refusingLegacyKeyProvider struct {
	useCount atomic.Int64 // useCount counts WrapKey and UnwrapKey calls.
}

// WrapKey counts the call and refuses it.
func (refusingLegacyKeyProvider *refusingLegacyKeyProvider) WrapKey(context.Context, []byte) ([]byte, error) {
	refusingLegacyKeyProvider.useCount.Add(1)
	return nil, errRefusingLegacyKeyProvider
}

// UnwrapKey counts the call and refuses it.
func (refusingLegacyKeyProvider *refusingLegacyKeyProvider) UnwrapKey(context.Context, []byte) ([]byte, error) {
	refusingLegacyKeyProvider.useCount.Add(1)
	return nil, errRefusingLegacyKeyProvider
}

// ProviderName names the stand-in.
func (refusingLegacyKeyProvider *refusingLegacyKeyProvider) ProviderName() string {
	return "refusing-legacy"
}

// putSealedTokenSigningKey seals privateKeyDER as a v2 envelope bound to
// key/{keyID} and puts it, whatever key the DER holds.
func putSealedTokenSigningKey(t *testing.T, factStore store.StateStore, keyringCodec *KeyringEnvelopeCodec, keyID string, privateKeyDER []byte) {
	t.Helper()
	sealedKey, sealError := keyringCodec.SealEnvelopeV2ForKey(types.KeyTokenSigningKey(keyID), privateKeyDER)
	if sealError != nil {
		t.Fatal(sealError)
	}
	if _, putError := factStore.Put(context.Background(), types.KeyTokenSigningKey(keyID), sealedKey); putError != nil {
		t.Fatal(putError)
	}
}

// putTokenSigningMarkerAndActive writes the marker and active = keyID.
func putTokenSigningMarkerAndActive(t *testing.T, factStore store.StateStore, keyID string) {
	t.Helper()
	ctx := context.Background()
	markerJSON := `{"issuer_url":"` + tokenSigningTestIssuerURL + `","created":"` + time.Now().UTC().Format(time.RFC3339) + `"}`
	factStore.Put(ctx, types.KeyTokenSigningInitialized, []byte(markerJSON))
	factStore.Put(ctx, types.KeyTokenSigningActive, []byte(keyID))
}

// snapshotTokenSigningTestStore returns every key and value in the store.
func snapshotTokenSigningTestStore(t *testing.T, factStore store.StateStore) map[string]string {
	t.Helper()
	facts, scanError := factStore.Scan(context.Background(), "")
	if scanError != nil {
		t.Fatal(scanError)
	}
	snapshot := make(map[string]string, len(facts))
	for _, fact := range facts {
		snapshot[fact.Key] = string(fact.Value)
	}
	return snapshot
}

// assertTokenSigningLoadRefused loads the identity, expects an error that
// contains wantText, and checks the refused start left the store unchanged.
func assertTokenSigningLoadRefused(t *testing.T, factStore store.StateStore, keyringCodec *KeyringEnvelopeCodec, wantText string) {
	t.Helper()
	storeBefore := snapshotTokenSigningTestStore(t, factStore)
	identity, loadError := LoadOrCreateTokenSigningIdentity(context.Background(), factStore, keyringCodec, "", "https://other:9770")
	if loadError == nil || !strings.Contains(loadError.Error(), wantText) {
		t.Fatalf("load = %v, %v; want a refusal containing %q", identity, loadError, wantText)
	}
	if storeAfter := snapshotTokenSigningTestStore(t, factStore); !maps.Equal(storeBefore, storeAfter) {
		t.Fatalf("the refused start changed the store: %d keys before, %d after", len(storeBefore), len(storeAfter))
	}
}

// TestTokenSigningKeySealedV2OnLegacyCluster: on a cluster still on the
// legacy secret key, the signing key is a v2 envelope under the active KEK,
// and the legacy key alone cannot open it (SA1-M1).
func TestTokenSigningKeySealedV2OnLegacyCluster(t *testing.T) {
	ctx := context.Background()
	fixture := newMigrationTestFixture(t, 1)
	identity, loadError := LoadOrCreateTokenSigningIdentity(ctx, fixture.factStore, fixture.keyringCodec, "", tokenSigningTestIssuerURL)
	if loadError != nil {
		t.Fatal(loadError)
	}
	keyFact, getError := fixture.factStore.Get(ctx, types.KeyTokenSigningKey(identity.ActiveKeyID()))
	if getError != nil {
		t.Fatal(getError)
	}
	if !isEnvelopeV2(keyFact.Value) {
		t.Fatal("the signing key on a legacy-mode cluster is not a v2 envelope")
	}
	kekVersion, _, _, parseError := parseEnvelopeV2(keyFact.Value)
	if activeVersion := fixture.keyringCodec.currentSnapshot().activeKEKVersion; parseError != nil || kekVersion != activeVersion {
		t.Fatalf("signing key sealed with KEK %d (%v), want the active KEK %d", kekVersion, parseError, activeVersion)
	}
	if _, legacyOpenError := OpenEnvelope(ctx, fixture.legacyKeyProvider, keyFact.Value); legacyOpenError == nil {
		t.Fatal("the legacy key alone opened the signing key")
	}
}

// TestTokenSigningKeyNeverUsesLegacyKey: on a legacy-mode cluster a replica
// whose legacy key refuses every use still creates, loads and signs with the
// identity, on its first start and after a restart (SA1-M1).
func TestTokenSigningKeyNeverUsesLegacyKey(t *testing.T) {
	ctx := context.Background()
	factStore := store.NewMemoryStore()
	rootKeyProvider := newTestKeyProvider(t)
	legacyKeyProvider := &refusingLegacyKeyProvider{}
	firstCodec, codecError := NewKeyringEnvelopeCodec(ctx, factStore, rootKeyProvider, legacyKeyProvider)
	if codecError != nil {
		t.Fatal(codecError)
	}
	if legacyState := firstCodec.currentSnapshot().legacyKeyState; legacyState != LegacyKeyPresent {
		t.Fatalf("keyring/legacy = %s, want present (legacy mode)", legacyState)
	}
	firstIdentity, firstError := LoadOrCreateTokenSigningIdentity(ctx, factStore, firstCodec, "", tokenSigningTestIssuerURL)
	if firstError != nil {
		t.Fatalf("first start on a legacy-mode cluster: %v", firstError)
	}
	restartedCodec, restartError := NewKeyringEnvelopeCodec(ctx, factStore, rootKeyProvider, legacyKeyProvider)
	if restartError != nil {
		t.Fatal(restartError)
	}
	restartedIdentity, loadError := LoadOrCreateTokenSigningIdentity(ctx, factStore, restartedCodec, "", "https://other:9770")
	if loadError != nil || restartedIdentity.ActiveKeyID() != firstIdentity.ActiveKeyID() {
		t.Fatalf("restart on a legacy-mode cluster: %v, %v; want kid %s", restartedIdentity, loadError, firstIdentity.ActiveKeyID())
	}
	userRevision := putTestUser(t, factStore, "alice")
	token, mintError := restartedIdentity.BuildUserTokenIssuer().MintUserToken("alice", "", nil, time.Hour, userRevision)
	if mintError != nil {
		t.Fatal(mintError)
	}
	if result, authError := authenticateBearerToken(firstIdentity.BuildInternalTokenAuthenticator(factStore), token); authError != nil || result == nil {
		t.Fatalf("token from the restarted replica: %+v, %v", result, authError)
	}
	if useCount := legacyKeyProvider.useCount.Load(); useCount != 0 {
		t.Fatalf("the legacy key was used %d times for the signing key, want 0", useCount)
	}
}

// TestTokenSigningRefusesStateWithoutMarker: with the marker lost, an area
// that still holds a key, or a key and the active kid, refuses the start
// and never creates a new identity (failure table; SA1-L1).
func TestTokenSigningRefusesStateWithoutMarker(t *testing.T) {
	lostKeys := map[string][]string{
		"marker lost":            {types.KeyTokenSigningInitialized},
		"marker and active lost": {types.KeyTokenSigningInitialized, types.KeyTokenSigningActive},
	}
	for caseName, deletedKeys := range lostKeys {
		t.Run(caseName, func(t *testing.T) {
			keyringCodec, factStore := newFreshKeyringCodec(t)
			if _, createError := LoadOrCreateTokenSigningIdentity(context.Background(), factStore, keyringCodec, "", tokenSigningTestIssuerURL); createError != nil {
				t.Fatal(createError)
			}
			for _, deletedKey := range deletedKeys {
				if deleteError := factStore.Delete(context.Background(), deletedKey); deleteError != nil {
					t.Fatal(deleteError)
				}
			}
			assertTokenSigningLoadRefused(t, factStore, keyringCodec, "without its marker")
		})
	}
}

// TestTokenSigningRefusesKeyOfAnotherKid: key/{K1} holding K2's private key,
// sealed for key/{K1}, refuses the start (SA1-L2, kid matches key).
func TestTokenSigningRefusesKeyOfAnotherKid(t *testing.T) {
	keyringCodec, factStore := newFreshKeyringCodec(t)
	namedKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	heldKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	namedKeyID := computeKeyID(&namedKey.PublicKey)
	heldKeyDER, _ := x509.MarshalPKCS8PrivateKey(heldKey)
	putSealedTokenSigningKey(t, factStore, keyringCodec, namedKeyID, heldKeyDER)
	putTokenSigningMarkerAndActive(t, factStore, namedKeyID)
	assertTokenSigningLoadRefused(t, factStore, keyringCodec, "holds the key of kid "+computeKeyID(&heldKey.PublicKey))
}

// TestTokenSigningRefusesNonP256Key: a stored P-384 ECDSA key or an Ed25519
// key, each under its own key ID, refuses the start (SA1-L2, P-256 check).
func TestTokenSigningRefusesNonP256Key(t *testing.T) {
	p384Key, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	_, ed25519Key, _ := ed25519.GenerateKey(rand.Reader)
	wrongKeys := map[string]struct {
		privateKey any    // privateKey is the stored key.
		keyID      string // keyID is the kid it is stored under.
	}{
		"P-384":   {privateKey: p384Key, keyID: computeKeyID(&p384Key.PublicKey)},
		"Ed25519": {privateKey: ed25519Key, keyID: "ed25519-kid"},
	}
	for caseName, wrongKey := range wrongKeys {
		t.Run(caseName, func(t *testing.T) {
			keyringCodec, factStore := newFreshKeyringCodec(t)
			privateKeyDER, marshalError := x509.MarshalPKCS8PrivateKey(wrongKey.privateKey)
			if marshalError != nil {
				t.Fatal(marshalError)
			}
			putSealedTokenSigningKey(t, factStore, keyringCodec, wrongKey.keyID, privateKeyDER)
			putTokenSigningMarkerAndActive(t, factStore, wrongKey.keyID)
			assertTokenSigningLoadRefused(t, factStore, keyringCodec, "is not an ECDSA P-256 key")
		})
	}
}

// TestTokenSigningUnknownKidNeverUsesActiveKey: a token signed by the active
// key but naming an unknown kid is refused, and the resolver returns no key
// for that kid (SA1-L2, no fallback to the active key).
func TestTokenSigningUnknownKidNeverUsesActiveKey(t *testing.T) {
	keySet := newTwoKeyTokenSigningSet(t)
	identity, loadError := LoadOrCreateTokenSigningIdentity(context.Background(), keySet.factStore, keySet.keyringCodec, "", "https://ignored:9770")
	if loadError != nil {
		t.Fatal(loadError)
	}
	if verificationKey, resolveError := identity.VerificationKeyForKeyID("unknown-kid"); resolveError == nil || verificationKey != nil {
		t.Fatalf("unknown kid resolved to %v (%v), want an error and no key", verificationKey, resolveError)
	}
	userRevision := putTestUser(t, keySet.factStore, "alice")
	claims := map[string]interface{}{"iss": tokenSigningTestIssuerURL, "sub": "alice", "aud": userTokenAudience,
		"exp": time.Now().Add(time.Hour).Unix(), UserRecordRevisionClaim: userRevision}
	activeSigner := NewUserTokenIssuerWithKey(tokenSigningTestIssuerURL, keySet.activeKey)
	unknownKidToken, signError := activeSigner.signJWT(map[string]string{"alg": "ES256", "typ": "JWT", "kid": "unknown-kid"}, claims)
	if signError != nil {
		t.Fatal(signError)
	}
	if result, authError := authenticateBearerToken(identity.BuildInternalTokenAuthenticator(keySet.factStore), unknownKidToken); authError == nil || result != nil {
		t.Fatalf("active-key token with an unknown kid accepted: %+v", result)
	}
}

// TestTokenSigningRefusesUnreadableNonActiveKey: a corrupt envelope of K1,
// which no longer signs, stops the start naming key/{K1} (CR1-L2).
func TestTokenSigningRefusesUnreadableNonActiveKey(t *testing.T) {
	keySet := newTwoKeyTokenSigningSet(t)
	olderKeyStoreKey := types.KeyTokenSigningKey(computeKeyID(&keySet.olderKey.PublicKey))
	keyFact, getError := keySet.factStore.Get(context.Background(), olderKeyStoreKey)
	if getError != nil {
		t.Fatal(getError)
	}
	corruptEnvelope := append([]byte(nil), keyFact.Value...)
	corruptEnvelope[len(corruptEnvelope)-1] ^= 0xff
	keySet.factStore.Put(context.Background(), olderKeyStoreKey, corruptEnvelope)
	assertTokenSigningLoadRefused(t, keySet.factStore, keySet.keyringCodec, "open "+olderKeyStoreKey)
}
