# Tasks

Milestone M285. Test-only (`skip_specs`); see proposal.md.

## 1. Test first

- [ ] 1.1 The guard test: every `TestDeterministicPlanVerification` case whose controller has an injectable clock
  sets it. Record it failing on the current test file (rollout, warm-zero).
- [ ] 1.2 Record the rollout and warm-zero cases failing under a temporary ticking default clock (mutation; revert
  after).

## 2. Fix

- [ ] 2.1 Freeze the rollout and warm-zero clocks; one package-level test constant for the frozen time replaces the
  repeated literal. 1.1 and 1.2 go green.

## 3. Checks

- [ ] 3.1 gofmt, golangci-lint, and `go test -race -count=200 -run TestDeterministicPlanVerification ./controllers/`.
- [ ] 3.2 Independent review: `code-reviewer` with a patterns review (at most two rounds; the main session stops
  after each and waits for the user's go).
- [ ] 3.3 A full Deploy Testbed run that passes (job summary `full run`), which may be shared with the next
  milestone; record the run ID.

## Workflow follow-up

- Release with `scripts/release.sh M285 <version>` (or together with the next milestone), then archive (no spec sync).
