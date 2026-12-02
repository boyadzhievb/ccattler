# Proposal

## Why

Milestone **M292 — Push E2E Runs Show Green Without Testing** (testbed, found 2026-12-01; first in the queue by user
decision, "fix e2e first").

The first step of `e2e.yml`, "Skip next to the HA VM set", ends a push run without testing and the run still
reports success (12–46 seconds, "Run e2e cluster test: skipped"). Every push run from 2026-11-30 to f4f3093 did
this; the last push run that ran the cluster test was 42893527947 (1c5e42e, 2026-11-10). A green E2E check reads as
evidence, and these were not.

**User decision (2026-12-02, "remove HA!"):** E2E has nothing to do with HA. The HA set is run by hand when needed.

## What Changes

- **`e2e.yml` always runs the cluster test.** The skip step and the conditions that depend on it are removed. A
  push run and a manual run both run `cluster_test.sh --env lan` on the bridged-LAN cluster. If the run can't (for
  example the host has no room for the LAN VMs), it fails and shows red, never green.
- **A test keeps it that way:** a Go test reads `e2e.yml` and fails when the cluster-test step can be skipped (an
  `if:` on it, or a step that ends the job early).
- **Spec `deploy-test-runs`:** the push requirement is replaced by one that says a push run always runs the cluster
  test, without the two skip scenarios.
- **Docs:** design/graphs/CI_GRAPH.md (§2 row and §3 flow) and design/TESTING.md (the push-run paragraph) drop the
  skip.
- **Out of scope:** `e2e-ha.yml` and the HA set (run by hand, unchanged); m4800 stays manual-only (2026-11-30).

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `deploy-test-runs`: "A code push starts a fast run on the E2E testbed" is removed (OpenSpec can't drop its skip
  scenarios in place) and replaced by "A code push starts an E2E run that always runs the cluster test".

## Impact

- `.github/workflows/e2e.yml`, a new test in `integration/`, design/graphs/CI_GRAPH.md, design/TESTING.md.
- No product code changes.

## Proof

- **Test that fails first:** `TestE2EWorkflowAlwaysRunsClusterTest` on today's `e2e.yml` (the step has an `if:`).
- **The first code push after the change:** its `e2e.yml` run shows "Run e2e cluster test" executed, not skipped,
  with its result. The run ID is recorded.
- **Closing run:** a full Deploy Testbed run (M231 rule).
- **Review:** `code-reviewer`, at most two rounds.
