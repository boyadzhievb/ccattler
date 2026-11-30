# Tasks

Milestone M284. Spec: [secret-keyring](specs/secret-keyring/spec.md). Graph: design/graphs/SECRETS_GRAPH.md
("Secret keyring and envelope codec").

## 1. Test first

- [x] 1.1 `TestKeyringBootstrapToleratesConcurrentWinner`: a store wrapper commits another replica's bootstrap
  between `ensureKeyring`'s read of `keyring/active` and its scan of `keyring/`. Record it failing with "keyring is
  incomplete" on the current code.
  - **Red (base 5a66174, 2026-11-30):** `keyringWinnerCommittingStore` runs the winner's `NewKeyringEnvelopeCodec`
    before the first `keyring/` scan. `go test -count=1 -run TestKeyringBootstrapToleratesConcurrentWinner
    ./security/` → FAIL: "the replica that lost the race refused to start: keyring is incomplete (keyring/active
    missing, 5 other keyring keys exist) …".

## 2. Fix

- [x] 2.1 The refusal decides from one scan of `keyring/`: `keyring/active` present in that scan → no refusal, load
  the keyring. Keys present with `active` missing, or v2 envelopes without a keyring → refuse, as today. 1.1 goes
  green; `TestKeyringRefusesRebootstrapOverExistingData` stays green. Update the SECRETS_GRAPH bootstrap line.
  - **Green:** `refuseKeyringRebootstrap` returns `(keyringAlreadyCreated, error)`; `keyring/active` in its scan →
    `true`, and `ensureKeyring` returns without a bootstrap transaction (`NewKeyringEnvelopeCodec` then loads it).
    The other refusals are unchanged. 1.1 and `TestKeyringRefusesRebootstrapOverExistingData` pass (also
    `-race -count=50`). SECRETS_GRAPH bootstrap line updated.
- [x] 2.2 Check M283's `LoadOrCreateTokenSigningIdentity` for the same pattern (expected: already a single scan and a
  re-read); record the result.
  - **No change needed:** each attempt decides marker present / refuse / create from one `readTokenSigningArea`
    scan of `keyring/token-signing/`, and re-reads after its create transaction (security/token_signing_key.go:55-105);
    there is no separate check read before the scan. `TestTokenSigningKeyLostRaceLoadsWinner` covers the stale read.

## 3. Checks

- [x] 3.1 gofmt, golangci-lint, `go test -count=1 ./...`, and
  `go test -race -count=200 -run TestKeyringConcurrentBootstrapAgrees ./security/`, plus its `etcd_integration`
  variant if one exists.
  - **2026-11-30, uncommitted diff on 5a66174:** `gofmt -l .` empty; `golangci-lint run ./...` exit 0; `go vet ./...`
    exit 0; `go test -count=1 ./...` exit 0; `go test -race -count=200 -run TestKeyringConcurrentBootstrapAgrees
    ./security/` → ok (1.5s). The test has no `etcd_integration` variant (only token_signing_key_etcd_test.go is
    tagged), so none was run.
- [ ] 3.2 Independent review: `code-reviewer` with a patterns review, plus `security-audit`.
  - **At most two rounds.** The main session stops after each, reports, and waits for the user's go.
  - **LOW findings are recorded.**
- [ ] 3.3 One full Deploy Testbed run (job summary `full run`); record the run ID.

## Workflow follow-up

- Release with `scripts/release.sh M284 <version>`, then archive (sync `secret-keyring`).
