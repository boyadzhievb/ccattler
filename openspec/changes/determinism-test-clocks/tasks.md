# Tasks

Milestone M285. Test-only (`skip_specs`); see proposal.md.

## 1. Test first

- [x] 1.1 The guard test: every `TestDeterministicPlanVerification` case whose controller has an injectable clock
  sets it. Record it failing on the current test file (rollout, warm-zero).
  - Result: `TestDeterministicPlanCasesFreezeClocks` (controllers/write_domain_test.go) reflects over each case's
    `func() time.Time` fields; nil or `time.Now` fails (design.md D2). Red on the unfrozen file:
    `go test -count=1 -run TestDeterministicPlan ./controllers/` → FAIL, `case "rollout": clock field
    RolloutController.Now is not frozen`, `case "warm-zero": clock field WarmZeroController.timeNow is not frozen`.
- [x] 1.2 Record the rollout and warm-zero cases failing under a temporary ticking default clock (mutation; revert
  after).
  - Result: mutation script swaps both constructors' `time.Now` for per-controller clocks ticking 1 s per call, runs
    `go test -count=1 -run TestDeterministicPlanVerification ./controllers/`, then `git checkout`s both files. Red:
    `rollout` iteration 1 differs (`rollout/failures` timestamps), `warm-zero` iteration 0 `[]` vs iteration 1
    `activation/state="inactive"`. Warm-zero needed clock-dependent facts first (design.md D1). After revert
    `git status --short` lists only the test file.

## 2. Fix

- [x] 2.1 Freeze the rollout and warm-zero clocks; one package-level test constant for the frozen time replaces the
  repeated literal. 1.1 and 1.2 go green.
  - Result: `deterministicPlanFrozenTime` (a var; `time.Time` cannot be const) and `deterministicPlanFrozenClock`
    replace all four copies of the literal (both determinism and write-domain cases); rollout and warm-zero set it.
    Guard and determinism tests PASS; the 1.2 mutation rerun → `ok`, production files unchanged.

## 3. Checks

- [x] 3.1 gofmt, golangci-lint, and `go test -race -count=200 -run TestDeterministicPlanVerification ./controllers/`.
  - Result: `gofmt -l controllers/` empty; `golangci-lint run ./controllers/...` 0 issues;
    `go test -race -count=200 -run TestDeterministicPlanVerification ./controllers/` ok (2.7 s);
    `go test ./controllers/` ok.
- [x] 3.2 Independent review: `code-reviewer` with a patterns review (at most two rounds; the main session stops
  after each and waits for the user's go).
  Round 1 (2026-11-30, on fc6493a): APPROVE, no HIGH/MEDIUM; Codex adversarial-review approved with no findings.
  The reviewer reproduced 1.1 and 1.2 red with `go test -overlay` (no repository edits), verified D2 (all nine
  constructor clocks default to `time.Now` directly) and D1 (the warm-zero case reaches the clock read).
  `-race -count=200 -run TestDeterministicPlan`, `go test ./controllers/`, gofmt and golangci-lint all clean.
  LOWs, recorded, not fixed (both checked in the code):
  - L1 write_domain_test.go:294: the guard sees only top-level fields typed exactly `func() time.Time`; a nested,
    embedded or named-type clock (or a wrapper closure, D2) would slip past. None exists today.
  - L2 out of scope: credential_broker.go:158,234, keyring_migration.go:84 and route_tls.go:281 read the wall clock
    with no injectable field. None is a determinism case today; a future case for one could not be frozen.
  User decision (2026-11-30): M285 approved, no second round. L1 accepted as a guard limit, kept visible in the
  guard's doc comment; L2 stays outside M285, and those four reads remain determinism gaps this change does not
  cover.
- [x] 3.3 A full Deploy Testbed run that passes (job summary `full run`), which may be shared with the next
  milestone; record the run ID.
  Run 46481715000 on 0d2fed1 (2026-11-30): success; RUN_KIND full, DEPLOY_OUTCOME and REPLAY_OUTCOME success;
  gate TLS T1–T19 passed. The two caddy-sync SKIPs are the standing M281 deferral. The only later code commit,
  1367c2f, adds a test doc comment.

## Workflow follow-up

- Release with `scripts/release.sh M285 <version>` (or together with the next milestone), then archive (no spec sync).
