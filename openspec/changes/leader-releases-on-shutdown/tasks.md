# Tasks

Milestone M377. The proposal was requested by the user on 2026-12-28; **implementation waits for the user's go.** Requirements set by the user: a fresh, time-limited context for the release; controllers stopped and awaited even if the release fails; a regression test with a context-aware store that checks both the release and the end of the controllers. v1.121.2-beta is not released before this change is implemented and independently verified and the Test workflow has passed on that pushed HEAD.

## 1. Tests first

- [ ] 1.1 Flow "A leader hands over when it stops" in `design/runtime-invariant-flows.md`. Verify: the order and the limits match design D1 to D5.
- [ ] 1.2 The Go tests of the spec in `controllers/`, with a store that refuses cancelled contexts on reads, writes, transactions and watches. Verify: `TestStoppedLeaderReleasesLeaseAndControllers`, `TestControllersEndWhenReleaseFails/*`, `TestLeaseIsHeldUntilControllersEnd` and `TestHangingControllerKeepsLease` are recorded failing on the base commit for their stated reason. Tests that already pass there are named as guards.
- [ ] 1.3 The etcd tests: `TestStoppedLeaderReleasesLeaseAndControllersOnEtcd`, `TestStandbyLeadsSoonAfterNormalStopOnEtcd`, `TestServerProcessReleasesLeadershipOnSIGTERM`, `TestSecondSignalEndsWaitingServer`. Verify: the first three are recorded failing on the base commit.

## 2. Implementation

- [ ] 2.1 D1, D2, D3 and D6 in `controllers/`. Verify: the tests of 1.2 and the first two of 1.3 pass with `-race`; the existing leader and HA runner tests pass unchanged.
- [ ] 2.2 D4 and D5 in `cmd/cca/command_server.go`. Verify: the process tests of 1.3 and `TestAPIOnlyServerStopsWithoutHandover` pass.
- [ ] 2.3 `HA_GRAPH.md` (release, stop, constraints 1 and 3, constants), and `website/operations/` where the stop or the upgrade of a server is described. Verify: `TestDocCrossCheck*` pass.

## 3. Verification and closing (main session)

- [ ] 3.1 Lint, `go test -race` for controllers and cmd/cca with the etcd tests, integration package, every requirement read against the code. `TestConversionOnlyAfterLeadershipOnEtcd` leaves no controller running (the cause of the failure in run 52190444343). Verify: results recorded here.
- [ ] 3.2 cca-iso, old and new build, `systemctl restart` of the leading server several times: duration of the stop, lease present or not after the stop, time until the controllers run. Verify: with the new build no lease is left and the controllers run within 5 s of the new process's start.
- [ ] 3.3 `code-reviewer` (correctness, then patterns with data structures and algorithms) and `security-audit`. At most two rounds, stopping after each for the user. Verify: every finding recorded here as fixed or rejected.
- [ ] 3.4 Pushed by the user; the Test workflow passes on the HEAD that contains this change. Verify: run ID.
- [ ] 3.5 Full Deploy Testbed run on a commit with this change, started by the user. Verify: run ID and `full run` in its summary.
