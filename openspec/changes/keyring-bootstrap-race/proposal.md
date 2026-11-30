# Proposal

## Why

Milestone **M284 — Concurrent First Start Can Refuse a Complete Keyring** (bug; milestone by user decision,
2026-11-25). Found as `TestKeyringConcurrentBootstrapAgrees` failing once under full-suite load during M280 rework 3.
It passes alone.

The race, confirmed in the code (design/graphs/SECRETS_GRAPH.md "Secret keyring and envelope codec";
security/keyring.go:108-118):
1. `ensureKeyring` reads `keyring/active` and finds it absent.
2. `refuseKeyringRebootstrap` then scans `keyring/` in a separate read.
3. If another replica commits its bootstrap transaction between those two reads, the scan sees a complete keyring,
   including `keyring/active`. The code still returns "keyring is incomplete (keyring/active missing …); restore
   the keyring from an etcd backup", and the replica refuses to start.

When two control-plane replicas start for the first time at the same moment, one can fail with a misleading
"restore from backup" error. A bootstrap transaction that loses is already harmless: `Transaction` returns false
without an error and the replica loads the winner's keyring. Only the check-then-act read is wrong.

## What Changes

- **The refusal decides from one scan of `keyring/`.**
  - If that scan contains `keyring/active`, another replica has just bootstrapped: no refusal, and the start goes on
    to load that keyring.
  - The real refusal stays exactly as it is: keyring keys present with `keyring/active` missing in the same scan,
    or v2 envelopes without a keyring.
- **A deterministic test** reproduces the race with a store wrapper that commits the other replica's bootstrap
  between the read of `keyring/active` and the scan. It fails before the fix.
- **The existing concurrent test** is stressed under `-race`, so the flaky failure no longer appears.

## Capabilities

### New Capabilities
- `secret-keyring`: how replicas create and load the secret keyring at first start.

### Modified Capabilities
- (none)

## Impact

- **Code:** security/keyring.go (`ensureKeyring`, `refuseKeyringRebootstrap`) and its tests.
- **Graphs:** SECRETS_GRAPH (the bootstrap line).
- **Out of scope:** M283's signing-key bootstrap already re-reads with a single scan after its transaction (M283 D2).
  It is checked here only for the same pattern; no change is expected.

## Proof

- **Red-first:** `TestKeyringBootstrapToleratesConcurrentWinner`, deterministic with the store hook.
  `TestKeyringRefusesRebootstrapOverExistingData` stays green: the real refusal is unchanged.
- **Stress:** `TestKeyringConcurrentBootstrapAgrees` passes with `-race -count=200`, and with `etcd_integration`
  against a real etcd if it has a variant there.
- **Review:** `code-reviewer` plus `security-audit` (keyring code). At most two rounds; the main session stops after
  each and waits for the user's go.
- **One full Deploy Testbed run** (job summary `full run`).
