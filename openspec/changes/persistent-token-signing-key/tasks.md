# Tasks

Milestone M283. Design: [design.md](design.md). Spec: [api-token-signing](specs/api-token-signing/spec.md).
Graphs to read before the code: design/graphs/AUTHN_GRAPH.md and design/graphs/SECRETS_GRAPH.md.

## 1. Tests first (each recorded failing before any implementation)

- [x] 1.1 Bootstrap: `TestTokenSigningKeyConcurrentFirstStartConverges` (memory store, plus `etcd_integration` with
  the real-etcd harness) and `TestTokenSigningKeyLostRaceLoadsWinner`.
  — 2026-11-26: security/token_signing_key_test.go, `…ConvergesOnEtcd` in token_signing_key_etcd_test.go (own etcd
  from ETCD_BIN); red on c017fe7: build failed (undefined LoadOrCreateTokenSigningIdentity).
- [x] 1.2 Restart and replicas: `TestUserTokenSurvivesServerRestart`, `TestUserTokenAcceptedByOtherReplica` and
  `TestJWKSIdenticalAcrossReplicas`. Two API servers on one store; the issuer and JWKS are compared.
  — cmd/cca/server_token_signing_test.go, through the production wiring; red on c017fe7: build failed.
- [x] 1.3 Issuer and fail-closed:
  - `TestServerRefusesDifferentTokenIssuerURL`;
  - `TestServerRefusesStartWhenSigningKeyMissing`;
  - `TestServerRefusesCorruptSigningKey`;
  - `TestServerRefusesSigningKeyWithWrongRootKey`.

  Each also asserts that the store is unchanged.
  — cmd/cca/server_token_signing_test.go (full-store snapshot before and after); red on c017fe7: build failed.
- [x] 1.4 Key ID: `TestInternalAuthenticatorSelectsKeyByKid`, `TestJWKSPublishesEveryKey` and
  `TestInternalAuthenticatorRefusesUnknownKid` (a two-key set written to the store directly).
  — security/token_signing_key_test.go (unknown kid, no kid, K1's kid signed by another key); red: build failed.
- [x] 1.5 Keyring operations: `TestKEKRotationRewrapsTokenSigningKey`, `TestKEKRetirementWaitsForTokenSigningKey` and
  `TestLegacyMigrationMovesTokenSigningKeyToV2`.
  — controllers/keyring_token_signing_test.go, plus `TestKeyringOperationsCoverTokenSigningKey` (watch and write
  domains) and security `TestLegacyRetirementGateCountsTokenSigningKey`; red: build failed, then behaviourally red
  after 2.2 and before 2.3 ("sealed with KEK 1", "KEK 1 retiring while … KEK 1", "still v1", gate `[]`).
- [x] 1.6 Confinement, lifetime and revocation: `TestTokenSigningKeyNeverExposed`,
  `TestUserTokenTTLAboveMaximumRefused` and `TestDeletedUserTokenRefusedAfterRestart`.
  — api/token_signing_confinement_test.go (every registered route, keyring reads, log, audit, store; 10 encodings)
  and cmd/cca; red: build failed; the TTL test also behaviourally red before 2.4 (25h minted, 200).

## 2. Implementation

- [x] 2.1 Store keys (types/keys_secret.go) and `loadOrCreateTokenSigningIdentity` (new
  security/token_signing_key.go), following D1 and D2. It is called after the keyring is ready and before the
  controllers and the API start. 1.1 and 1.3 go green.
  — exported `security.LoadOrCreateTokenSigningIdentity`; one Scan of keyring/token-signing/ per read, re-read after
  the create transaction (won or lost); called in executeServerCommand on API replicas only.
- [x] 2.2 `TokenSigningIdentity`; the issuers built with `New*IssuerWithKey`; a key resolver in `OIDCAuthenticator`;
  JWKS and discovery from the key set and the stored issuer; the `--token-issuer-url` flag (D3). 1.2 and 1.4 go
  green.
  — `JWTVerificationKeyResolver` (identity: kid map; external OIDC: one key, any kid); `NewWorkloadTokenIssuer` and
  `NewUserTokenIssuer` removed (no production caller left).
- [x] 2.3 `encryptedStorePrefixes`, the KEK-rotation and legacy-migration watches and write domains (D4). 1.5 goes
  green.
  — `storedEnvelopeArea` shared by both planners and countV1Envelopes; retirement scans encryptedStorePrefixes.
- [x] 2.4 `--max-user-token-ttl` in `handleUserToken` (D5); key confinement. 1.6 goes green.
  — `parseUserTokenTTL`; the flag refuses values below the 8h default, so the spec's 8h default always holds.
- [x] 2.5 Deploy check `deploy-run:user-token-survives-restart`:
  - the deploy test creates an `e2e-admin` user with a direct `--capability cluster.admin` grant and mints a
    token;
  - it calls `cca status` with `CCA_TOKEN` before and after the existing `cca-server` restart of gate-tls T12
    (test/e2e/gate_tls_checks.sh, `gate_tls_check_restart_stability`).

  The HA check `ha:user-token-cross-replica` goes in vm-ha/ha_test.sh: a token from replica 1 is accepted by replica
  2. It is verified on the next E2E HA run (per the user's rule).
  - **Changed 2026-11-26 (main session):** the reference was cluster_test.sh:2157. That restart is in the `--upgrade`
    Step 7, which deploy-testbed.yml never runs, so the check could not appear in the full run (3.3). The check moved
    to T12's restart, which the default gate-tls group runs.
  — 2026-11-26: done in gate_tls_checks.sh. The token is minted into a root-only file on the control node, 0600, and
    read into CCA_TOKEN by the remote shell, so it is never printed or in an argv. Cleanup removes the file and the
    user. shellcheck: no new findings. Stub harness (scratchpad m283-harness.txt): PASS when the token works; FAIL
    with cleanup when it is refused after the restart. The HA check is ha_test.sh Check 6b, which also compares
    /oidc/jwks.
- [x] 2.6 Docs and graphs:
  - AUTHN_GRAPH and SECRETS_GRAPH;
  - Flow 37 in runtime-invariant-flows.md;
  - website/installation.md: replace the M280 note at step 3, and add `--max-user-token-ttl`;
  - design/security-model.md: no rotation command yet; a leaked key needs re-initialization until then;
  - the changelog text in the milestones.md row: tokens issued before this release must be re-created once.
  — done, plus design/cli-reference.md; the row already had the re-create sentence, the two flags were added.

## 3. Checks

- [x] 3.1 gofmt, golangci-lint, `go test -count=1 ./...`, the `etcd_integration` tests, and -race on security, api and
  cmd/cca.
  — 2026-11-26: gofmt clean; golangci-lint 0 issues (also with the etcd_integration tag); go test ./... all ok;
  etcd_integration security + cmd/cca ok; -race on security, api, cmd/cca ok; -race -count=30 on the race tests ok.
- [x] 3.2 Independent review: `code-reviewer` with a patterns review against design/Anti-pattern.md, plus
  `security-audit`.
  Two rounds:
  - **Round 1 (3b):** one MEDIUM (SA1-M1) plus LOWs, fixed in the rework (3c).
  - **Round 2, the last (3d):** both approve with LOW only; two small fixes in f8f99d7, the rest recorded.
  - **At most two rounds.** After each round the main session stops, reports the verdict and its classification of
    each finding (fix, record or cut), and waits for the user's go.
  - **LOW findings are recorded** unless they are real defects in this milestone's goal.
  - **Stop-time hook findings are recorded only.**
- [x] 3.3 One full Deploy Testbed run (job summary `full run`) whose log shows `deploy-run:user-token-survives-restart`
  passed; record the run ID.
  **Run 46421105196** (manual, on 6d165eb, 2026-11-30): completed success.
  - **Summary:** RUN_KIND full, DEPLOY_OUTCOME success, REPLAY_OUTCOME success.
  - **The token check:** "PASS (deploy-run:user-token-survives-restart): the token minted before the cca-server
    restart works after it".
  - **Gate TLS:** checks T1–T19 passed. Log saved as scratchpad run-46421105196.log.
  - **The HA check `ha:user-token-cross-replica`** is verified on the next E2E HA run (the user's rule).

**Main session (2026-11-26), on the implementation report:**
- **Accepted, the agent's choices:**
  - `--max-user-token-ttl` cannot be below the 8 h default;
  - only API replicas load the identity (`--controllers-only` skips it);
  - the external OIDC authenticator keeps one key and ignores `kid`, as before.
- **Recorded, out of scope:**
  - `/oidc/jwks` and `/.well-known/openid-configuration` require authentication (api/server.go:313, :335: the
    exempt paths are `/healthz`, `/metrics` and `/api/enroll`), although OIDC expects them public. Nothing outside
    the cluster uses them today, since `CredentialBrokerController` has no production caller. To be fixed with the
    credential-broker or federation follow-up.
  - `WorkloadTokenIssuer.PublicKey()` now has only test callers (minor dead code); `KeyID()` and
    `UserTokenIssuer.PublicKey()` were test-only already. Same follow-up.

### 3b. Review round 1 (2026-11-26, on c017fe7..75646c4)

**security-audit:** no CRITICAL or HIGH findings.
- **What holds, checked in the code and in runs:** bootstrap, fail-closed loading, selection by kid, the issuer
  refusal, M216 revocation, the keyring operations and the TTL limit.
- **Red:** the new tests fail to build on c017fe7; with the D4/D5 changes removed, the 6 keyring and TTL tests fail.
- **Mutations refused:** `alg` none or HS256, a foreign key under the active kid, an unknown, missing or non-string
  kid. Deleting the marker, the marker and `active`, or `active` alone refuses startup. A lost race always loads the
  winner's key.
- **Evidence:** the evidence file (scratchpad m283-security-audit-r1.txt) was lost in a scratchpad reset; the
  findings below are copied from the audit's report.

**code-reviewer** (rerun 2026-11-27; m283-code-review-r1.txt; Codex job review-mwysipfk-6e2lvt): request changes, for
SA1-M1 only.
- **No new HIGH or MEDIUM.** What holds: bootstrap, the lost-race re-read, fail-closed, kid selection, the start order,
  HA, and the rotation and migration watches and write domains.
- **Tests:** the M283 tests pass on HEAD; the `etcd_integration` tier passes on a downloaded, SHA-checked etcd
  v3.5.36.
- **The deploy check** runs in the default full run (deploy-testbed.yml:13 → cluster_test.sh:1946 →
  gate_tls_checks.sh:610) and can pass.
- **Codex's 2 findings** both equal SA1-L5.

More findings (all LOW):

| ID | Finding | Proposed handling |
|---|---|---|
| SA1-M1, more evidence | On a legacy-key cluster, an API replica without secret-master.key can neither create nor open the v1 signing key, so the API refuses to start (server_secret_keys.go:60, envelope_codec.go:116-117). Before M283 only secret operations failed there | The same fix: always seal v2 |
| CR1-L1 (CONFIRMED by mutation) | The cmd/cca tests rebuild the start sequence (server_token_signing_test.go:84-105). Removing `attachTokenSigningIdentity` (command_server.go:655) passes every unit test; removing `SetMaxUserTokenTTL` (server_token_signing.go:81) is caught by nothing, so a custom `--max-user-token-ttl` could be silently ignored | Fix: test through the production start path |
| CR1-L2 (CONFIRMED by mutation) | No test for an unreadable non-active key; skipping its open error (token_signing_key.go:182-186) passes | Fix, with SA1-L2 |
| CR1-L3 (CONFIRMED) | The proposal promises a real-etcd restart case; only concurrent start exists (token_signing_key_etcd_test.go:105) | Fix: add the restart case |
| CR1-L4 (CONFIRMED, pre-existing) | `parseUserTokenTTL` accepts "-1h" and "0s", which `MintUserToken` turns into 8 h | Record |
| CR1 style (CONFIRMED) | Receivers `identity`, `signingArea` and `singleKey` don't match their types (a CLAUDE.md rule); the same internal-authenticator config is built by hand in 3 places instead of `BuildInternalTokenAuthenticator` | Fix: rule violations, in the same rework |

| ID | Finding | Proposed handling (waits for the user's go) |
|---|---|---|
| SA1-M1 (MEDIUM, CONFIRMED) | On a cluster still on the legacy secret key, the signing key is sealed as a v1 envelope with the legacy key (token_signing_key.go:131 → `SealEnvelopeForKey`, envelope_codec.go:111-120). A probe decrypted the private key with the legacy key alone. Legacy clusters install secret-master.key on nodes, and nodes have full etcd access until M181, so a compromised node can take the signing key. v1 envelopes are also not bound to their store key | Fix: always seal the signing key as v2 with the active KEK, which exists in legacy mode too. Agents never read it. A test proves a legacy-mode cluster stores a v2 envelope |
| SA1-L1 (CONFIRMED by mutation) | No test covers "key/* present, marker missing": disabling `refuseWithoutMarker` (:109) leaves every test green | Fix: the test for this failure-table row |
| SA1-L2 (CONFIRMED by mutation) | Removing the kid-matches-key check (:212) or the P-256 check, or falling back to the active key for an unknown kid (:235), leaves the tests green. The code is correct today | Fix: three small tests |
| SA1-L3 (CONFIRMED, by design) | Deleting all of `keyring/token-signing/` makes the next start create a new identity (D6 cannot tell it apart from a first start after an upgrade); no audit record of creation | Record. Possibly an audit record or log line on creation |
| SA1-L4 (CONFIRMED) | `--max-user-token-ttl` has no upper bound (server_token_signing.go:34): 87600h is accepted | Record, or a cap |
| SA1-L5 (CONFIRMED) | Test scripts: gate_tls_checks.sh:524 exits without cleanup on a failed restart; ha_test.sh:261 puts the token in an ssh argv; ha_test.sh:257 aborts under `set -e` before cleanup | Fix: they are this milestone's own check scripts, and the argv leak breaks its own rule |

**User decision (2026-11-27, "a"):** wait for the weekly usage reset (Nov 29, 20:00 Europe/Sofia), then run the
round-1 rework as proposed above (every Fix row; the Record rows stay recorded) and review round 2 (the last)
back to back.

**By-hand check on a real host (main session, 2026-11-27; iteration evidence, not the closing run).**
- **Host and build:** a fresh Debian 13 VM (192.168.100.103), set up by the guide with a `cca` build of master
  230cb72 (code as at 75646c4).
- **Identity:** the server logged "Token signing identity loaded (kid BbZCiiub84s, issuer https://debian1:9770)".
- **The guide's step 3:**
  - `cca user create tester`, a direct `--capability cluster.admin` grant, then
    `export CCA_TOKEN=$(sudo cca user token tester --ttl 1h)`;
  - `cca status` without sudo succeeded (exit 0);
  - after `systemctl restart cca-server`, the same token succeeded again (exit 0), and the server loaded the same kid.
- **TTL limit:** `cca user token tester --ttl 25h` was refused: "ttl 25h0m0s is above the maximum user token
  lifetime 24h0m0s (cca server --max-user-token-ttl)".

### 3c. Rework round 1 (2026-11-30, lead-developer, on d3da97f)

Evidence in the scratchpad: m283-r1-red-security.txt, m283-r1-mutations.txt (each mutation applied, the test run,
the file restored), m283-r1-harness.txt, m283-r1-shellcheck.txt, m283-r1-gotest.txt, m283-r1-race.txt,
m283-r1-etcd.txt.

| Row | Change | Red | Green |
|---|---|---|---|
| SA1-M1 | `KeyringEnvelopeCodec.SealEnvelopeV2ForKey` (active KEK in every legacy state); `createTokenSigningIdentity` uses it; the identity functions take `*KeyringEnvelopeCodec` | `TestTokenSigningKeySealedV2OnLegacyCluster` "not a v2 envelope"; `TestTokenSigningKeyNeverUsesLegacyKey` "seal … wrap DEK: the legacy key must never be used" | both pass; reverting the seal call fails both again |
| SA1-M1, replica without secret-master.key | Not done as written: see the note below | — | — |
| SA1-M1, migration tests | `TestLegacyMigrationMovesTokenSigningKeyToV2` and `TestLegacyRetirementGateCountsTokenSigningKey` kept; they now write the v1 envelope directly (a pre-rework M283 build's key, the only source left), since creation is v2 | — | pass |
| SA1-L1 | `TestTokenSigningRefusesStateWithoutMarker` (marker lost; marker and active lost), store unchanged | mutation `refuseWithoutMarker` → nil: both cases fail (one creates a new identity) | pass |
| SA1-L2 | `TestTokenSigningRefusesKeyOfAnotherKid`, `TestTokenSigningRefusesNonP256Key` (P-384, Ed25519), `TestTokenSigningUnknownKidNeverUsesActiveKey` | kid check off, curve check off, unknown kid → active key: each caught by its test | pass |
| CR1-L2 | `TestTokenSigningRefusesUnreadableNonActiveKey` | skipping a non-active key's open error: caught | pass |
| CR1-L1 | `buildClusterAPIServer` (newStatusAPIServer + attachTokenSigningIdentity) is the production constructor in `configureAndStartAPIServer` and in the cmd/cca token tests; `launchStatusAPIServer` split into `newStatusAPIServer` + `serveStatusAPIServer`; new `TestMaxUserTokenTTLFlagApplied` (48h flag: 30h minted, 49h refused) | removing the attach call: 3 tests fail (503 "user token issuer not configured", JWKS 404); removing `SetMaxUserTokenTTL`: `TestMaxUserTokenTTLFlagApplied` fails | pass |
| CR1-L3 | `TestUserTokenSurvivesServerRestartOnEtcd` (new etcd client and codec, same kid and issuer, token accepted) | absent on the base; mutation "ignore the marker on the first read": fails | pass on etcd v3.5.36 |
| SA1-L5 | gate_tls_checks.sh: a failed restart goes through `user_token_restart_fail`; `USER_TOKEN_RESTART_PENDING` plus `user_token_restart_cleanup_on_exit`, called by cluster_test.sh's EXIT `cleanup`. ha_test.sh Check 6b: token minted into a root-only file on ctrl-1 and used there against ctrl-2's API (the CLI sends no client certificate); every step is a condition; cleanup removes the file and the user | stub harness on HEAD: restart failure and an unexpected exit leave the file and the user (0 removals); ha mint failure aborts the script before cleanup | harness: all 6 gate scenarios and 3 HA scenarios clean up once; no token in any ssh argv; shellcheck: no new findings except 4 SC2317 notes in the trap function `cleanup`, the class every line of it already has |
| CR1 style | receivers `tokenSigningIdentity`, `tokenSigningArea`, `singleVerificationKey`; the 3 hand-built internal configs (security/authn_local_user_test.go, api/stream_reauthorization_test.go, integration/user_lifecycle_test.go) use `BuildInternalTokenAuthenticator`; api gets one helper `newTestTokenSigningIdentity` (also used by the confinement test) | — | pass |

**Not done, needs a decision (SA1-M1 second test):** "a legacy-mode API replica without secret-master.key starts and
signs" contradicts M177: `NewKeyringEnvelopeCodec` refuses a replica without the legacy key while `keyring/legacy`
is present or migrating (security/envelope_codec.go:65), tested by `TestKeyringRefusesMissingOrWrongKeys`. So that
replica already could not start before M283; the claim in CR1's row ("before M283 only secret operations failed")
does not hold. In its place, `TestTokenSigningKeyNeverUsesLegacyKey` proves the signing key never depends on the
legacy key (a legacy provider that refuses and counts every use: create, restart, sign, verify, 0 uses).

**Checks:** gofmt clean; golangci-lint 0 issues (also `--build-tags etcd_integration`); `go test -count=1 ./...` ok;
-race on security, api, cmd/cca ok; `etcd_integration` on security and cmd/cca ok with ETCD_BIN etcd v3.5.36
(binary SHA-256 9027d254…c39c30e6; the store package's etcd tests need an etcd already on localhost:2379, not
ETCD_BIN, and were not part of this check); `openspec validate persistent-token-signing-key --strict` valid.

**Main session (2026-11-30): the open SA1-M1 test is resolved without a decision.**
- **The reviewer's premise was wrong:** an API replica without secret-master.key on a legacy-mode keyring could
  never start, before or after M283. Confirmed in the code: `NewKeyringEnvelopeCodec` refuses it
  (security/envelope_codec.go:65, M177), and `TestKeyringRefusesMissingOrWrongKeys` covers that.
- **The test that matters is `TestTokenSigningKeyNeverUsesLegacyKey`:** create, restart, sign and verify with 0
  legacy-key uses, which is SA1-M1's actual requirement. M177's start refusal is unchanged.

### 3d. Review round 2, the last (2026-11-30, on d3da97f..3a6fef2)

**security-audit:** no CRITICAL, HIGH or MEDIUM findings (m283-security-audit-r2.txt).
- **SA1-M1 closed:** a probe across all four legacy states shows a v2 envelope sealed with the active KEK that the
  legacy key cannot open. `SealEnvelopeV2ForKey` has one production caller and is not on `SecretEnvelopeCodec`.
- **Every Fix row caught its mutation;** the script harness cleaned up on every path, including SIGTERM.

**code-reviewer:** approve (m283-m287-code-review.txt; Codex job review-mx34txth-tckoar). All 3b Fix rows are closed;
the start order is better than before; the Go, real-etcd and lint checks pass.

| ID | Finding | Handling |
|---|---|---|
| SA2-L1 / CR2-A1 (CONFIRMED by mutation) | `configureAndStartAPIServer` (command_server.go:649) could call `newStatusAPIServer` instead of `buildClusterAPIServer` and no unit test fails; only T12 and HA 6b would catch it | Record (the deploy check covers it) |
| SA2-L2 / CR2-A2 (CONFIRMED) | ha_test.sh has no EXIT trap: a signal during Check 6b leaves the root-only 1h token file and the user on ctrl-1 | Record |
| SA2-L3 (PLAUSIBLE) | If T12's restart fails, cleanup removes the token file but cannot delete e2e-admin while the server is down | Record |
| CR2-A3 (CONFIRMED, doc) | SECRETS_GRAPH.md:75 names `OpenEnvelopeForKey [:125]`; it is now at :133 | Proposed: fix |
| CR2-A4 (CONFIRMED, style) | token_signing_failclosed_test.go:35/41/47: receiver `refusingProvider` on type `refusingLegacyKeyProvider` | Proposed: fix |

## Workflow follow-up

- Release with `scripts/release.sh M283 <version>`, then archive (sync `api-token-signing`).
