# Proposal

## Why

Milestone **M285 — The Rollout Determinism Test Reads the Wall Clock** (test bug, found in M280 rework 4, 2026-11-25;
milestone by user decision).

`TestDeterministicPlanVerification` (controllers/write_domain_test.go) runs each controller twice on the same facts
and requires identical output. Two of its cases build controllers whose clock defaults to the wall clock and never
freeze it:
- **rollout:** `NewRolloutController()` sets `Now: time.Now` (controllers/rollout.go:58). It failed once under
  `-race`, with timestamps one second apart.
- **warm-zero:** `NewWarmZeroController()` sets `timeNow: time.Now` (controllers/warmzero.go:27). It hasn't failed
  yet, but has the same flaw.

The failure and autoscale cases already freeze their clocks, each with its own copy of the same
`time.Date(2026, 9, 22, 12, 0, 0, 0, time.UTC)` literal.

This is a test bug: the controllers are deterministic for a given clock, so production code does not change.

## What Changes

- **The rollout and warm-zero cases freeze their clocks,** as the failure and autoscale cases do.
- **One package-level test constant** for the frozen time replaces the repeated literal.
- **A guard test:** every `TestDeterministicPlanVerification` case whose controller has an injectable clock must set
  it. For example, build each case's controller and compare its clock against `time.Now` by calling it twice across
  a sleep-free tick, or list the clock-bearing controllers explicitly. The implementer picks the simplest robust
  form. That way a new case can't reintroduce the bug.

## Capabilities

### New Capabilities
- (none; test-only change, `skip_specs`)

### Modified Capabilities
- (none)

## Impact

controllers/write_domain_test.go only. No production code.

## Proof

- **Red first:** with a ticking clock injected as the controllers' default (a temporary mutation, recorded), the
  rollout and warm-zero cases fail before the fix and pass after it. The guard test fails on the current test file.
- `go test -race -count=200 -run TestDeterministicPlanVerification ./controllers/` passes.
- **Review:** `code-reviewer`, one round, at most two; the main session stops after each.
- **Closing run:** a code change in tests only, so the next full Deploy Testbed run that passes closes it. It can be
  shared with the next milestone.
