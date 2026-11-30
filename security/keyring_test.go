// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package security

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// newTestKeyProvider returns a local key provider over a fresh random key.
func newTestKeyProvider(t *testing.T) KeyProvider {
	t.Helper()
	randomKey, generateError := GenerateMasterKey()
	if generateError != nil {
		t.Fatal(generateError)
	}
	keyProvider, providerError := NewLocalKeyProvider(randomKey)
	if providerError != nil {
		t.Fatal(providerError)
	}
	return keyProvider
}

// readTestMigrationState returns the persisted migration state.
func readTestMigrationState(t *testing.T, factStore store.StateStore) KeyringMigrationState {
	t.Helper()
	migrationStatus, readError := readKeyringMigrationStatus(context.Background(), factStore)
	if readError != nil {
		t.Fatal(readError)
	}
	return migrationStatus.State
}

// writeTestLegacyKeyState overwrites the authoritative keyring state.
func writeTestLegacyKeyState(t *testing.T, factStore store.StateStore, legacyKeyState LegacyKeyState) {
	t.Helper()
	if _, putError := factStore.Put(context.Background(), types.KeyKeyringLegacy, []byte(legacyKeyState)); putError != nil {
		t.Fatal(putError)
	}
}

// TestKeyringFreshClusterWritesV2BoundToStoreKey verifies a fresh cluster
// (no legacy key, no envelopes) starts with migration completed, seals v2 and
// binds each envelope to its store key.
func TestKeyringFreshClusterWritesV2BoundToStoreKey(t *testing.T) {
	ctx := context.Background()
	factStore := store.NewMemoryStore()
	keyringCodec, codecError := NewKeyringEnvelopeCodec(ctx, factStore, newTestKeyProvider(t), nil)
	if codecError != nil {
		t.Fatalf("codec: %v", codecError)
	}
	if migrationState := readTestMigrationState(t, factStore); migrationState != KeyringMigrationCompleted {
		t.Errorf("fresh migration state = %s, want completed", migrationState)
	}
	legacyFact, _ := factStore.Get(ctx, types.KeyKeyringLegacy)
	if LegacyKeyState(legacyFact.Value) != LegacyKeyNone {
		t.Errorf("legacy state = %s, want none", legacyFact.Value)
	}
	envelope, sealError := keyringCodec.SealEnvelopeForKey(ctx, "secrets/db", []byte("hunter2"))
	if sealError != nil {
		t.Fatal(sealError)
	}
	if !isEnvelopeV2(envelope) {
		t.Fatal("fresh cluster sealed a v1 envelope")
	}
	if opened, openError := keyringCodec.OpenEnvelopeForKey(ctx, "secrets/db", envelope); openError != nil || string(opened) != "hunter2" {
		t.Fatalf("open = %q, %v", opened, openError)
	}
	if _, openError := keyringCodec.OpenEnvelopeForKey(ctx, "secrets/other", envelope); openError == nil {
		t.Error("envelope opened under a different store key (AAD not bound)")
	}
}

// TestKeyringUpgradeKeepsV1UntilMigration verifies an upgraded cluster with
// v1 secrets records the legacy key, keeps writing v1 and still opens v1,
// then writes v2 once the migration state is in_progress.
func TestKeyringUpgradeKeepsV1UntilMigration(t *testing.T) {
	ctx := context.Background()
	factStore := store.NewMemoryStore()
	legacyKeyProvider := newTestKeyProvider(t)
	legacyStore := NewSecretStore(factStore, legacyOnlyEnvelopeCodec{keyProvider: legacyKeyProvider})
	if putError := legacyStore.PutSecret(ctx, "db", []byte("old-value")); putError != nil {
		t.Fatal(putError)
	}
	keyringCodec, codecError := NewKeyringEnvelopeCodec(ctx, factStore, newTestKeyProvider(t), legacyKeyProvider)
	if codecError != nil {
		t.Fatalf("codec: %v", codecError)
	}
	if migrationState := readTestMigrationState(t, factStore); migrationState != KeyringMigrationNotStarted {
		t.Errorf("upgrade migration state = %s, want not_started", migrationState)
	}
	upgradedStore := NewSecretStore(factStore, keyringCodec)
	if value, getError := upgradedStore.GetSecret(ctx, "db"); getError != nil || string(value) != "old-value" {
		t.Fatalf("v1 secret after upgrade = %q, %v", value, getError)
	}
	beforeGate, _ := keyringCodec.SealEnvelopeForKey(ctx, "secrets/new", []byte("v"))
	if isEnvelopeV2(beforeGate) {
		t.Error("v2 written before the migration gate")
	}
	writeTestLegacyKeyState(t, factStore, LegacyKeyMigrating)
	if refreshError := keyringCodec.Refresh(ctx); refreshError != nil {
		t.Fatal(refreshError)
	}
	afterGate, _ := keyringCodec.SealEnvelopeForKey(ctx, "secrets/new", []byte("v"))
	if !isEnvelopeV2(afterGate) {
		t.Error("v1 written after the migration started")
	}
}

// TestKeyringRefusesMissingOrWrongKeys verifies the startup refusals: secrets
// without a legacy key, a keyring that still needs the legacy key, and a
// different root key (root_check).
func TestKeyringRefusesMissingOrWrongKeys(t *testing.T) {
	ctx := context.Background()
	withSecrets := store.NewMemoryStore()
	withSecrets.Put(ctx, SecretStorePrefix+"db", []byte("v1-envelope"))
	if _, codecError := NewKeyringEnvelopeCodec(ctx, withSecrets, newTestKeyProvider(t), nil); codecError == nil {
		t.Error("secrets without the legacy key accepted")
	}

	upgradedStore := store.NewMemoryStore()
	rootKeyProvider := newTestKeyProvider(t)
	if _, codecError := NewKeyringEnvelopeCodec(ctx, upgradedStore, rootKeyProvider, newTestKeyProvider(t)); codecError != nil {
		t.Fatal(codecError)
	}
	if _, codecError := NewKeyringEnvelopeCodec(ctx, upgradedStore, rootKeyProvider, nil); codecError == nil {
		t.Error("replica without the legacy key accepted while the keyring still needs it")
	}
	if _, codecError := NewKeyringEnvelopeCodec(ctx, upgradedStore, newTestKeyProvider(t), newTestKeyProvider(t)); !errors.Is(codecError, ErrKeyringRootCheckFailed) {
		t.Errorf("different root key error = %v, want ErrKeyringRootCheckFailed", codecError)
	}
}

// TestLegacyKeyCannotOpenKeyringMaterial verifies decision R1: the legacy key
// cannot unwrap a KEK, open root_check or open a v2 envelope.
func TestLegacyKeyCannotOpenKeyringMaterial(t *testing.T) {
	ctx := context.Background()
	factStore := store.NewMemoryStore()
	legacyKeyProvider := newTestKeyProvider(t)
	keyringCodec, codecError := NewKeyringEnvelopeCodec(ctx, factStore, newTestKeyProvider(t), legacyKeyProvider)
	if codecError != nil {
		t.Fatal(codecError)
	}
	kekFact, _ := factStore.Get(ctx, types.KeyKeyringKEK(keyringFirstKEKVersion))
	if _, unwrapError := legacyKeyProvider.UnwrapKey(ctx, kekFact.Value); unwrapError == nil {
		t.Error("legacy key unwrapped a KEK")
	}
	rootCheckFact, _ := factStore.Get(ctx, types.KeyKeyringRootCheck)
	if _, unwrapError := legacyKeyProvider.UnwrapKey(ctx, rootCheckFact.Value); unwrapError == nil {
		t.Error("legacy key opened root_check")
	}
	writeTestLegacyKeyState(t, factStore, LegacyKeyMigrating)
	_ = keyringCodec.Refresh(ctx)
	v2Envelope, _ := keyringCodec.SealEnvelopeForKey(ctx, "secrets/db", []byte("value"))
	if _, openError := OpenEnvelope(ctx, legacyKeyProvider, v2Envelope); openError == nil {
		t.Error("legacy key opened a v2 envelope")
	}
}

// TestKeyringRetiredLegacyRefusesV1 verifies v1 envelopes are refused once
// the legacy key is retired.
func TestKeyringRetiredLegacyRefusesV1(t *testing.T) {
	ctx := context.Background()
	factStore := store.NewMemoryStore()
	legacyKeyProvider := newTestKeyProvider(t)
	keyringCodec, codecError := NewKeyringEnvelopeCodec(ctx, factStore, newTestKeyProvider(t), legacyKeyProvider)
	if codecError != nil {
		t.Fatal(codecError)
	}
	v1Envelope, _ := keyringCodec.SealEnvelopeForKey(ctx, "secrets/db", []byte("value"))
	factStore.Put(ctx, types.KeyKeyringLegacy, []byte(LegacyKeyRetired))
	_ = keyringCodec.Refresh(ctx)
	if _, openError := keyringCodec.OpenEnvelopeForKey(ctx, "secrets/db", v1Envelope); openError == nil || !strings.Contains(openError.Error(), "retired") {
		t.Errorf("v1 after retirement: %v, want refusal", openError)
	}
}

// TestKeyringConcurrentBootstrapAgrees verifies replicas bootstrapping at the
// same time end with one keyring: each opens the other's envelopes.
func TestKeyringConcurrentBootstrapAgrees(t *testing.T) {
	ctx := context.Background()
	factStore := store.NewMemoryStore()
	rootKeyProvider := newTestKeyProvider(t)
	codecs := make([]*KeyringEnvelopeCodec, 4)
	var waitGroup sync.WaitGroup
	for replicaIndex := range codecs {
		waitGroup.Add(1)
		go func(replicaIndex int) {
			defer waitGroup.Done()
			keyringCodec, codecError := NewKeyringEnvelopeCodec(ctx, factStore, rootKeyProvider, nil)
			if codecError != nil {
				t.Errorf("replica %d: %v", replicaIndex, codecError)
				return
			}
			codecs[replicaIndex] = keyringCodec
		}(replicaIndex)
	}
	waitGroup.Wait()
	if t.Failed() {
		return
	}
	envelope, _ := codecs[0].SealEnvelopeForKey(ctx, "secrets/db", []byte("shared"))
	for replicaIndex, keyringCodec := range codecs {
		if opened, openError := keyringCodec.OpenEnvelopeForKey(ctx, "secrets/db", envelope); openError != nil || string(opened) != "shared" {
			t.Errorf("replica %d cannot open replica 0's envelope: %v", replicaIndex, openError)
		}
	}
}

// TestEnvelopeFormatDetection verifies v1 envelopes (and base64 text) are
// never mistaken for v2.
func TestEnvelopeFormatDetection(t *testing.T) {
	ctx := context.Background()
	v1Envelope, _ := SealEnvelope(ctx, newTestKeyProvider(t), []byte("value"))
	if isEnvelopeV2(v1Envelope) {
		t.Error("v1 envelope detected as v2")
	}
	if isEnvelopeV2([]byte(base64.StdEncoding.EncodeToString(v1Envelope))) {
		t.Error("base64 text detected as v2")
	}
	if _, _, _, parseError := parseEnvelopeV2(append(append([]byte{}, envelopeV2Magic...), envelopeV2Format)); parseError == nil {
		t.Error("truncated v2 header accepted")
	}
}

// TestKeyringReplicaReportPublished verifies a replica publishes its version
// and active KEK at observed/keyring/replica/{node}.
func TestKeyringReplicaReportPublished(t *testing.T) {
	ctx := context.Background()
	factStore := store.NewMemoryStore()
	keyringCodec, codecError := NewKeyringEnvelopeCodec(ctx, factStore, newTestKeyProvider(t), nil)
	if codecError != nil {
		t.Fatal(codecError)
	}
	keyringCodec.publishKeyringReplicaReport(ctx, "cp-1", "v-test", 0)
	reportFact, getError := factStore.Get(ctx, types.KeyObservedKeyringReplica("cp-1"))
	if getError != nil {
		t.Fatal(getError)
	}
	var report keyringReplicaReport
	if unmarshalError := json.Unmarshal(reportFact.Value, &report); unmarshalError != nil {
		t.Fatal(unmarshalError)
	}
	if report.Version != "v-test" || report.ActiveKEKVersion != keyringFirstKEKVersion || report.RootCheck != keyringReplicaReportRootCheckOK || report.LegacyKeyState != LegacyKeyNone {
		t.Errorf("report = %+v", report)
	}
}

// TestKeyringRefusesRebootstrapOverExistingData verifies security finding F2:
// a missing keyring/active never leads to a new keyring over a partial one or
// over v2 envelopes (which would become unreadable).
func TestKeyringRefusesRebootstrapOverExistingData(t *testing.T) {
	ctx := context.Background()
	rootKeyProvider := newTestKeyProvider(t)

	partialKeyring := store.NewMemoryStore()
	if _, codecError := NewKeyringEnvelopeCodec(ctx, partialKeyring, rootKeyProvider, nil); codecError != nil {
		t.Fatal(codecError)
	}
	originalKEK, _ := partialKeyring.Get(ctx, types.KeyKeyringKEK(keyringFirstKEKVersion))
	partialKeyring.Delete(ctx, types.KeyKeyringActive)
	if _, codecError := NewKeyringEnvelopeCodec(ctx, partialKeyring, rootKeyProvider, newTestKeyProvider(t)); codecError == nil || !strings.Contains(codecError.Error(), "keyring is incomplete") {
		t.Errorf("rebootstrap over a partial keyring: %v", codecError)
	}
	if currentKEK, _ := partialKeyring.Get(ctx, types.KeyKeyringKEK(keyringFirstKEKVersion)); string(currentKEK.Value) != string(originalKEK.Value) {
		t.Error("KEK 1 was overwritten")
	}

	lostKeyring := store.NewMemoryStore()
	firstCodec, _ := NewKeyringEnvelopeCodec(ctx, lostKeyring, rootKeyProvider, nil)
	_ = NewSecretStore(lostKeyring, firstCodec).PutSecret(ctx, "db", []byte("v2-value"))
	keyringFacts, _ := lostKeyring.Scan(ctx, types.PrefixKeyring+"/")
	for _, keyringFact := range keyringFacts {
		lostKeyring.Delete(ctx, keyringFact.Key)
	}
	if _, codecError := NewKeyringEnvelopeCodec(ctx, lostKeyring, rootKeyProvider, newTestKeyProvider(t)); codecError == nil || !strings.Contains(codecError.Error(), "v2 secret envelopes exist") {
		t.Errorf("rebootstrap over v2 envelopes: %v", codecError)
	}
}

// keyringWinnerCommittingStore lets another replica commit its whole keyring
// bootstrap right before this replica's first scan of keyring/, the M284
// interleaving: keyring/active was read absent, the scan sees it present.
type keyringWinnerCommittingStore struct {
	store.StateStore              // StateStore is the shared store.
	commitWinnerOnce sync.Once    // commitWinnerOnce fires the winner's bootstrap once.
	commitWinner     func() error // commitWinner runs the other replica's whole bootstrap.
	winnerError      error        // winnerError is the winner's bootstrap error.
}

// Scan lets the winner commit before the first keyring/ scan, then forwards.
func (racingStore *keyringWinnerCommittingStore) Scan(ctx context.Context, prefix string) ([]store.Fact, error) {
	if prefix == types.PrefixKeyring+"/" {
		racingStore.commitWinnerOnce.Do(func() { racingStore.winnerError = racingStore.commitWinner() })
	}
	return racingStore.StateStore.Scan(ctx, prefix)
}

// TestKeyringBootstrapToleratesConcurrentWinner verifies a replica that read
// keyring/active as absent just before another replica committed the keyring
// starts with that keyring instead of refusing it as incomplete (M284).
func TestKeyringBootstrapToleratesConcurrentWinner(t *testing.T) {
	ctx := context.Background()
	sharedStore := store.NewMemoryStore()
	defer sharedStore.Close()
	rootKeyProvider := newTestKeyProvider(t)
	var winnerCodec *KeyringEnvelopeCodec
	racingStore := &keyringWinnerCommittingStore{StateStore: sharedStore}
	racingStore.commitWinner = func() error {
		var winnerError error
		winnerCodec, winnerError = NewKeyringEnvelopeCodec(ctx, sharedStore, rootKeyProvider, nil)
		return winnerError
	}

	loserCodec, loserError := NewKeyringEnvelopeCodec(ctx, racingStore, rootKeyProvider, nil)
	if racingStore.winnerError != nil {
		t.Fatalf("winner: %v", racingStore.winnerError)
	}
	if winnerCodec == nil {
		t.Fatal("the winner's bootstrap never ran between the read of keyring/active and the scan")
	}
	if loserError != nil {
		t.Fatalf("the replica that lost the race refused to start: %v", loserError)
	}
	envelope, sealError := winnerCodec.SealEnvelopeForKey(ctx, "secrets/db", []byte("shared"))
	if sealError != nil {
		t.Fatal(sealError)
	}
	if opened, openError := loserCodec.OpenEnvelopeForKey(ctx, "secrets/db", envelope); openError != nil || string(opened) != "shared" {
		t.Errorf("the losing replica cannot open the winner's envelope: %v", openError)
	}
}

// winnerHookPoint says when keyringSigningWinnerStore lets the winner commit
// around this replica's scan of the signing-key envelopes.
type winnerHookPoint string

const (
	// winnerBeforeSigningKeyScan commits the winner just before that scan.
	winnerBeforeSigningKeyScan winnerHookPoint = "before the signing-key envelope scan"
	// winnerAfterSigningKeyScan commits the winner after that scan returns,
	// between the envelope scans and the keyring/ scan.
	winnerAfterSigningKeyScan winnerHookPoint = "after the envelope scans, before the keyring/ scan"
)

// keyringSigningWinnerStore lets another replica commit its keyring and its
// first token signing key (a v2 envelope, M283) around this replica's scan of
// keyring/token-signing/key/, the second M284 window (review SA1).
type keyringSigningWinnerStore struct {
	store.StateStore                 // StateStore is the shared store.
	hookPoint        winnerHookPoint // hookPoint is when the winner commits.
	commitWinnerOnce sync.Once       // commitWinnerOnce fires the winner's start once.
	commitWinner     func() error    // commitWinner runs the other replica's keyring and signing-key start.
	winnerError      error           // winnerError is the winner's start error.
}

// Scan fires the winner at hookPoint around the signing-key envelope scan.
func (racingStore *keyringSigningWinnerStore) Scan(ctx context.Context, prefix string) ([]store.Fact, error) {
	commitWinner := func() { racingStore.winnerError = racingStore.commitWinner() }
	if prefix != types.ScanTokenSigningKeys {
		return racingStore.StateStore.Scan(ctx, prefix)
	}
	if racingStore.hookPoint == winnerBeforeSigningKeyScan {
		racingStore.commitWinnerOnce.Do(commitWinner)
	}
	facts, scanError := racingStore.StateStore.Scan(ctx, prefix)
	if racingStore.hookPoint == winnerAfterSigningKeyScan {
		racingStore.commitWinnerOnce.Do(commitWinner)
	}
	return facts, scanError
}

// TestKeyringBootstrapToleratesWinnerSigningKey verifies a replica starts with
// the winner's keyring when the winner commits the keyring and its v2 signing
// key around this replica's envelope scans; it never asks for a backup restore.
func TestKeyringBootstrapToleratesWinnerSigningKey(t *testing.T) {
	for _, hookPoint := range []winnerHookPoint{winnerBeforeSigningKeyScan, winnerAfterSigningKeyScan} {
		t.Run(string(hookPoint), func(t *testing.T) {
			ctx := context.Background()
			sharedStore := store.NewMemoryStore()
			defer sharedStore.Close()
			rootKeyProvider := newTestKeyProvider(t)
			var winnerCodec *KeyringEnvelopeCodec
			racingStore := &keyringSigningWinnerStore{StateStore: sharedStore, hookPoint: hookPoint}
			racingStore.commitWinner = func() error {
				var winnerError error
				if winnerCodec, winnerError = NewKeyringEnvelopeCodec(ctx, sharedStore, rootKeyProvider, nil); winnerError != nil {
					return winnerError
				}
				_, winnerError = LoadOrCreateTokenSigningIdentity(ctx, sharedStore, winnerCodec, "", "https://winner:9770")
				return winnerError
			}

			loserCodec, loserError := NewKeyringEnvelopeCodec(ctx, racingStore, rootKeyProvider, nil)
			if racingStore.winnerError != nil {
				t.Fatalf("winner: %v", racingStore.winnerError)
			}
			if winnerCodec == nil {
				t.Fatal("the winner never ran around the signing-key envelope scan")
			}
			if loserError != nil {
				t.Fatalf("the replica that lost the race refused to start: %v", loserError)
			}
			envelope, sealError := winnerCodec.SealEnvelopeForKey(ctx, "secrets/db", []byte("shared"))
			if sealError != nil {
				t.Fatal(sealError)
			}
			if opened, openError := loserCodec.OpenEnvelopeForKey(ctx, "secrets/db", envelope); openError != nil || string(opened) != "shared" {
				t.Errorf("the losing replica cannot open the winner's envelope: %v", openError)
			}
		})
	}
}
