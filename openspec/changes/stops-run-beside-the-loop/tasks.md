# Tasks

Milestone M381. **Proposal and implementation approved by the user on 2026-12-31**, with the four decisions at the end of design.md as recommended.

## 1. Tests first

- [ ] 1.1 Flow 50, with references in Flows 41 and 43. Verify: read against design D1 to D7; `TestDocCrossCheck*`.
- [ ] 1.2 The Go tests of the spec, on the harness of `agent/exclusive_volume_harness_test.go`. Verify: each test of new behaviour recorded failing on the base commit for its reason; the others (`TestShortStopEndsInItsCycle`,
  `TestStopEndsAfterTheMoveIsComplete`, `TestAgentStopDuringALongStop`) pass there and catch one broken version each.
- [ ] 1.3 Whether a stop with M374's start mark can wait for a stop period under the machine's start lock. Verify: a test of the containerd runtime with a marked container that runs; if it can, the user decides before 2.1.
- [ ] 1.4 The testbed check `deploy-run:long-stop-holds-up-nothing` with its self-test. Verify: it FAILS on cca-iso with the present build, leaves nothing behind in either result, and says "not proven" when its situation did not arise.

## 2. Implementation (lead-developer)

- [ ] 2.1 D1, D2 and D4: the stop beside the loop and the taking up of its result. Verify: `TestLongStopHoldsUpNoOtherInstance`, `TestSeveralLongStopsRunTogether`, `TestLongPreStopHoldsUpNoOtherInstance`, `TestFailedLongStopIsRetried`,
  `TestStopEndsAfterTheMoveIsComplete` with `-race`; the tests of M326, M339, M358 and M374 pass unchanged.
- [ ] 2.2 D3: the shared wait of the cycle. Verify: `TestShortStopEndsInItsCycle`, `TestStopWaitIsSharedByTheCycle`; `go test ./agent` needs no longer than before.
- [ ] 2.3 D5 and D6: the instance that stays, and the reasons. Verify: `TestReplacementWaitsForARunningStop`, `TestInstancePlacedAgainDuringItsStop`, `TestRestartInPlaceLeavesServiceFirst`.
- [ ] 2.4 D7: the agent's own stop. Verify: `TestAgentStopDuringALongStop`, `TestAgentRestartedDuringALongStop`; the tests of M379 pass unchanged.
- [ ] 2.5 `CALL_GRAPH.md`, `INSTANCE_LIFECYCLE_GRAPH.md`, `design/TESTING.md`, the changelog text in the milestone's row. Verify: `TestDocCrossCheck*`, read against the code.

## 3. Verification and closing (main session)

- [ ] 3.1 Lint, the whole suite with `-race`, every requirement read against the code, reachable cases the spec missed. Verify: commands and results here.
- [ ] 3.2 cca-iso, present and new build: a service that ignores its stop signal, with another instance placed, one scaled away and one restarted meanwhile; an exclusive volume; the agent stopped and killed during the stop. Verify: times
  of each run.
- [ ] 3.3 cca-iso: memory of a machine while two Airflow workers overlap for the whole stop period. Verify: free memory and kills by the kernel; reported to the user.
- [ ] 3.4 Independent review: `code-reviewer` for correctness, then for patterns, data structures and algorithms. Verify: verdicts, each finding fixed or rejected here with its reason.
- [ ] 3.5 Pushed by the user; the Test workflow passes. Verify: run ID.
- [ ] 3.6 Full Deploy Testbed run on a commit with M376 and M381, started by the user. Verify: run ID, `full run` in its summary, `deploy-run:long-stop-holds-up-nothing` and `deploy-run:egress-after-flush` passed.

## Workflow follow-up

- Release and archive with the user, together with M376 if one run closes both.
