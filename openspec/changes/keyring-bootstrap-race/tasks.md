# Tasks

Milestone M284. Spec: [secret-keyring](specs/secret-keyring/spec.md). Graph: design/graphs/SECRETS_GRAPH.md
("Secret keyring and envelope codec").

## 1. Test first

- [ ] 1.1 `TestKeyringBootstrapToleratesConcurrentWinner`: a store wrapper commits another replica's bootstrap
  between `ensureKeyring`'s read of `keyring/active` and its scan of `keyring/`. Record it failing with "keyring is
  incomplete" on the current code.

## 2. Fix

- [ ] 2.1 The refusal decides from one scan of `keyring/`: `keyring/active` present in that scan → no refusal, load
  the keyring. Keys present with `active` missing, or v2 envelopes without a keyring → refuse, as today. 1.1 goes
  green; `TestKeyringRefusesRebootstrapOverExistingData` stays green. Update the SECRETS_GRAPH bootstrap line.
- [ ] 2.2 Check M283's `LoadOrCreateTokenSigningIdentity` for the same pattern (expected: already a single scan and a
  re-read); record the result.

## 3. Checks

- [ ] 3.1 gofmt, golangci-lint, `go test -count=1 ./...`, and
  `go test -race -count=200 -run TestKeyringConcurrentBootstrapAgrees ./security/`, plus its `etcd_integration`
  variant if one exists.
- [ ] 3.2 Independent review: `code-reviewer` with a patterns review, plus `security-audit`.
  - **At most two rounds.** The main session stops after each, reports, and waits for the user's go.
  - **LOW findings are recorded.**
- [ ] 3.3 One full Deploy Testbed run (job summary `full run`); record the run ID.

## Workflow follow-up

- Release with `scripts/release.sh M284 <version>`, then archive (sync `secret-keyring`).
