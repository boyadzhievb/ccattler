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
- [x] 3.2 Independent review: `code-reviewer` with a patterns review, plus `security-audit`.
  Two rounds:
  - **Round 1 (3a):** one MEDIUM for the goal, fixed in the rework (3b).
  - **Round 2, the last (3c below):** both approve, LOW only, recorded.
  - **At most two rounds.** The main session stops after each, reports, and waits for the user's go.
  - **LOW findings are recorded.**
- [x] 3.3 One full Deploy Testbed run (job summary `full run`); record the run ID.
  **Run 46462205354** (manual, on 1cdb48e, 2026-11-30): completed success.
  - **Summary:** RUN_KIND full, DEPLOY_OUTCOME success, REPLAY_OUTCOME success.
  - **Checks:** gate TLS T1–T19 passed; `deploy-run:user-token-survives-restart` passed.
  - Log saved as scratchpad run-46462205354.log.

### 3a. Review round 1 (2026-11-30, on 5a66174..2e0188d)

- **security-audit:** no security regression. A forged `keyring/active` still fails closed in `Refresh` and the
  root check; the real refusals are unchanged; the new test fails on 5a66174 as recorded.
- **code-reviewer:** approve.
  - Mutations caught: the active-marker check, and "any keys" turned into "already created".
  - `-race -count=200` and `-cpu=1,2,8` stress pass.
  - Codex's one finding was rejected: a lost compare returns `(false, nil)` (store/etcd.go:423), not an error.

| ID | Finding | Proposed handling (waits for the user's go) |
|---|---|---|
| SA1 (MEDIUM for the goal, LOW for security; CONFIRMED with a deterministic test) / CR1 (LOW, PLAUSIBLE) | A second window remains between the `keyring/` scan and the envelope scans (keyring.go:137-153). Since M283 every API replica's first start writes a v2 signing-key envelope (`keyring/token-signing/key/`, in `encryptedStorePrefixes`). A winner can commit the keyring and its signing key between the loser's empty `keyring/` scan and its envelope scan, and the loser refuses with "v2 secret envelopes exist but the keyring is missing … restore from backup". It fails closed, and a restart clears it, but it breaks the spec's "every replica SHALL load it". The auditor's `TestM284AuditEnvelopeScanWindow` (scratchpad m284-audit-head) fails on HEAD | **Fix:** scan the envelope prefixes first and `keyring/` last. Envelopes exist only after a keyring, so a later `keyring/` scan without `active` proves those envelopes have no keyring. Add the auditor's deterministic test as `TestKeyringBootstrapToleratesWinnerSigningKey` (red first) |
| CR2 (LOW, suggestion) | `refuseKeyringRebootstrap` also reports "already created" now, so the name no longer fits | **Fix**, in the same edit: rename, e.g. `inspectExistingKeyring` |
| Note | The main session's premise "envelopes only come through the API" was wrong: M283 writes one at every first start | Recorded |

### 3b. Rework round 1 (2026-11-30, user go; uncommitted on a6609f4)

- **SA1/CR1, fixed:** `inspectExistingKeyring` scans `encryptedStorePrefixes` first and `keyring/` last.
  `keyring/active` in that later scan → already created, whatever the envelope scan saw. The refusals are unchanged:
  keys without `active`, v2 envelopes with no keyring keys, and v1 envelopes without the legacy key.
  - **Red on 2e0188d code** (a6609f4 changed only tasks.md): `TestKeyringBootstrapToleratesWinnerSigningKey`, based
    on the auditor's test, is table-driven over two hook points. In `before the signing-key envelope scan`, the
    winner runs its codec plus `LoadOrCreateTokenSigningIdentity`. It FAILED with "v2 secret envelopes exist but the
    keyring is missing … restore the keyring from an etcd backup". The `after the envelope scans, before the
    keyring/ scan` case is the window that the new order opens. It passed on the old order, as expected.
  - **Green:** both subtests pass. `TestKeyringBootstrapToleratesConcurrentWinner` and
    `TestKeyringRefusesRebootstrapOverExistingData` stay green.
- **CR2, fixed:** `refuseKeyringRebootstrap` is renamed to `inspectExistingKeyring`. Both SECRETS_GRAPH lines are
  updated, along with the order of the scans.
- **Checks:** `gofmt -l .` empty; `golangci-lint run ./...` exit 0; `go test -count=1 ./...` exit 0;
  `go test -race -count=200 -run 'TestKeyringConcurrentBootstrapAgrees|TestKeyringBootstrapTolerates' ./security/`
  → ok (7.3s).

### 3c. Review round 2, the last (2026-11-30, on a6609f4..946962a)

**security-audit:** no security finding; the round-1 window is closed.
- **Every interleaving:** `TestM284AuditR2EveryInterleaving` commits the winner before each of the loser's 10 store
  calls, with and without the legacy key. All pass on HEAD; on 2e0188d it fails at the secrets/, credentials/ and
  token-signing/key/ scans.
- **Fail-closed:** a planted `keyring/active` alone fails the root check; a winner with another root key gives
  `ErrKeyringRootCheckFailed`.
- **Evidence:** `-race -count=100` passes (scratchpad m284-audit-r2-*).

**code-reviewer:** approve.
- **Mutations caught:** reverting the scan order, and checking the v2 refusal before `active`.
- **Stress:** `-race -count=200 -cpu=1,2,8` on the keyring tests passes. The rename is complete.
- **Codex** approves with no findings.

| ID | Finding | Handling |
|---|---|---|
| SA2-L1 (PLAUSIBLE, pre-existing) | The bootstrap transaction compares only the keyring keys, never the envelope areas. An envelope written after this replica's envelope scan (e.g. a v1 envelope from an old-version replica during an upgrade, on a replica without the legacy key) is still missed; the new order lengthens that gap by one scan. No legitimate v2 writer exists without a keyring | Record |
| CR2-L1 (CONFIRMED) | The "after the envelope scans" subtest passes with either order (it guards the window the new order opens), and it assumes `types.ScanTokenSigningKeys` stays last in `encryptedStorePrefixes` (keyring.go:78) | Record |

## Workflow follow-up

- Release with `scripts/release.sh M284 <version>`, then archive (sync `secret-keyring`).
