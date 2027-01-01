# Tasks

Milestone M381. **Proposal and implementation approved by the user on 2026-12-31**, with the four decisions at the end of design.md as recommended.

## 1. Tests first

- [x] 1.1 Flow 50, with references in Flows 41 and 43. Verify: read against design D1 to D7; `TestDocCrossCheck*`.
  Result: Flow 50 added, marked not implemented; Flows 41 and 43 refer to it. `go test ./integration ./api -run
  'TestDocCrossCheck'`: ok.
- [x] 1.2 The Go tests of the spec, on the harness of `agent/exclusive_volume_harness_test.go`. Verify: each test of new behaviour recorded failing on the base commit for its reason; the others (`TestShortStopEndsInItsCycle`,
  `TestStopEndsAfterTheMoveIsComplete`, `TestAgentStopDuringALongStop`) pass there and catch one broken version each.
  Result: `agent/long_stop_{harness_,,result_}test.go`. `go test ./agent -race -v` of these tests on a copy of 1f99250b:
  9 FAIL, each on its requirement (others not started or stopped, cycle held up, reason missing, still `running`), and
  `TestShortStopEndsInItsCycle`, `TestStopEndsAfterTheMoveIsComplete`, `TestAgentStopDuringALongStop` PASS; no race. Each of
  the three FAILED against its broken version (stop not waited for; no node check in `markMovedInstancePending`; stop on a
  context without cancel). Times are scaled down where the requirement does not depend on them.
- [x] 1.3 Whether a stop with M374's start mark can wait for a stop period under the machine's start lock. Verify: a test of the containerd runtime with a marked container that runs; if it can, the user decides before 2.1.
  Result: **it can happen; the user decides before 2.1.** A running task with a mark: not made by a start (the mark is
  withdrawn before `task.Start`). A task left `created` with its mark by a killed start: stopped with the grace period
  under `container-start.lock`. `go test ./runtime -run 'TestStartMarkIsGone|TestStopOfAMarkedContainer'`: ok. On local
  runc 1.1.15, a `created` container ignored WINCH, USR1 and signal 37, and ended on TERM, INT and QUIT.
- [x] 1.4 The testbed check `deploy-run:long-stop-holds-up-nothing` with its self-test. Verify: it FAILS on cca-iso with the present build, leaves nothing behind in either result, and says "not proven" when its situation did not arise.
  Open: the run on cca-iso. Written: `test/e2e/long_stop_checks.sh`, its self-test (`all passed`, shellcheck clean),
  `workloads/long-stop-check.cca`, Step 5.11g in `cluster_test.sh`, `TestE2ELongStopJudgementReadsTheEvidence` (ok).
  - Run by the main session on cca-iso (2026-12-31, build b53887eac5e4, product code of 3c4d15ce): FAILED as wanted, "another instance placed on cca-iso-worker-1 is 'pending' after 46 s of the stop, not running", 65 s in all; no instance, no process
    and no disabled node left. Output: `~/ccattler-handoff/m381-2026-12-31/results/check-before.txt`.
- Main session, 2026-12-31: the tests of 1.2 read against every scenario, nothing missing; the finding of 1.3 confirmed in the code. In addition: a start waits up to 15 s for that lock (`lockForStart`), so each start on the machine would hold up
  the loop for that long. **Decided by the user on 2026-12-31: option A, design D8.**

## 2. Implementation (lead-developer)

- [x] 2.1 D1, D2 and D4: the stop beside the loop and the taking up of its result. Verify: `TestLongStopHoldsUpNoOtherInstance`, `TestSeveralLongStopsRunTogether`, `TestLongPreStopHoldsUpNoOtherInstance`, `TestFailedLongStopIsRetried`,
  `TestStopEndsAfterTheMoveIsComplete` with `-race`; the tests of M326, M339, M358 and M374 pass unchanged.
  Result: `agent/running_stops.go` and the callers. The five tests PASS in `go test -race -count=1 ./agent` (ok,
  294 s, no race), which holds the M326, M339 and M358 tests, and in `./...` with the M374 tests in `runtime`; none of
  those was changed.
- [x] 2.2 D3: the shared wait of the cycle. Verify: `TestShortStopEndsInItsCycle`, `TestStopWaitIsSharedByTheCycle`; `go test ./agent` needs no longer than before.
  Result: `awaitStopsTogether`, `takeUpShortStops`; both tests PASS. `go test -count=1 ./agent` run alone: base
  184.1 s, this tree without the new long-stop tests 181.6 s.
- [x] 2.3 D5 and D6: the instance that stays, and the reasons. Verify: `TestReplacementWaitsForARunningStop`, `TestInstancePlacedAgainDuringItsStop`, `TestRestartInPlaceLeavesServiceFirst`.
  Result: `followRunningStop`, `removeForRestart`, `publishBeingStopped`, `unconfirmedStopReason`; the three tests PASS
  with `-race`.
- [x] 2.4 D7: the agent's own stop. Verify: `TestAgentStopDuringALongStop`, `TestAgentRestartedDuringALongStop`; the tests of M379 pass unchanged.
  Result: `endStops` (deferred in `Run`, waits at most 3 s); both tests PASS with `-race`, the M379 tests unchanged.
- [x] 2.6 D8 (user's amendment, 2026-12-31), tests first: `TestNeverStartedContainerIsKilledAtOnce`, `TestUnprovenContainerKeepsItsStopPeriod`, `TestNeverStartedContainerKeepsItsVolumeUntilGone`, and the second part of the testbed check,
  `deploy-run:unstarted-container-holds-up-nothing`. `TestStopOfAMarkedContainerHoldsTheStartLock` recorded the behaviour before D8; its case of the created task changes to expect the kill, by the user's decision. Verify: the proven case recorded
  failing before the change; every test of M358 and M374 passes unchanged.
  Result: `mayHaveRun` (`runtime/containerd_stop.go`). Recorded failing before the change:
  `TestNeverStartedContainerIsKilledAtOnce` (deadline exceeded, signals WINCH then KILL, containers left) and the
  "mounted elsewhere" case of the volume test. After it, the three tests PASS (5 cases without proof, 6 with a volume);
  `go test -race -count=1 ./runtime` ok (265 s). `TestStopOfAMarkedContainerHoldsTheStartLock`: only its created-task
  case now expects the kill and no held start, because of the user's decision of 2026-12-31 (option A); the running
  case is unchanged. Second testbed check written, self-test `all passed`, shellcheck clean.
  **Open: neither part of D8 has run on a cluster or with runc 1.4.0 (3.7).**
  Testbed check corrected (main session's run on cca-iso, old build: it failed on the container, but the witness, placed
  before the agent's start, never met the lock): the witness is scaled once the stop can have begun, must run within 15 s,
  and the agent's journal must have no start that gave up on a start lock. Self-test `all passed`; not yet rerun on a
  cluster.
- [x] 2.5 `CALL_GRAPH.md`, `INSTANCE_LIFECYCLE_GRAPH.md`, `design/TESTING.md`, the changelog text in the milestone's row. Verify: `TestDocCrossCheck*`, read against the code.
  Result: the two graphs and `NETWORK_GRAPH.md`, Flow 50 (now with D8), `TESTING.md`, the row in `milestones.md`;
  `TestDocCrossCheck*` ok, `openspec validate --strict` valid, `golangci-lint ./...` 0 issues, `go test ./...` ok.

## 3. Verification and closing (main session)

- [x] 3.1 Lint, the whole suite with `-race`, every requirement read against the code, reachable cases the spec missed. Verify: commands and results here.
  Main session, 2026-12-31, on the uncommitted tree: `go test -race -count=1 ./...` 21 packages ok, no race (`race1.txt`); `golangci-lint` 0 issues, gofmt clean, shellcheck and self-test ok. The whole product change read against D1 to D8 and every
  scenario, no defect found. Looked at in particular: callbacks of the runtime into the agent (the judge holds a copy and is asked by the sweep only), an instance placed again during its stop (changed secrets are read again), repeated reasons (not
  written again). Two notes, both recorded and not changed: `executeReconciliationCycle` has 141 lines (140 before); "cleaning up stopped stale container" is logged once more when the result is taken up.
- [x] 3.2 cca-iso, present and new build: a service that ignores its stop signal, with another instance placed, one scaled away and one restarted meanwhile; an exclusive volume; the agent stopped and killed during the stop. Verify: times
  of each run.
  cca-iso, build 3eb5ca594123 (this tree, `-tags ebpf`), 2026-12-31: `deploy-run:long-stop-holds-up-nothing` PASS, another instance ran 8 s into a stop of 120 s; before (b53887eac5e4) FAILED, still pending after 46 s. Nothing left. Also with
  Airflow: a replacement was running while the old worker's stop was under way. Cycle times after an agent restart are the same in both builds (4 to 8 s, `cycles.txt`). An earlier PASS with a build without eBPF does not count: the control node's agent
  did not start with it (fault of the test build). Outputs: `~/ccattler-handoff/m381-2026-12-31/results/` (`check-before.txt`, `both-after.txt`).
- [x] 3.3 cca-iso: memory of a machine while two Airflow workers overlap for the whole stop period. Verify: free memory and kills by the kernel; reported to the user.
  cca-iso worker-1 (3910 MiB), 2026-12-31: old worker held (its cgroup frozen, idle), new one started beside it: 572 + 539 MiB, 1626 MiB of the machine still available, no OOM kill (`memory5.txt`). Not measured: two workers that both run two tasks.
  Upper bound from their limits: 2 x 1344 MiB, which together with the webserver (1024 MiB) and the system can exceed a testbed machine of 4096 MiB. Attempts to hold a busy worker (up to 979 MiB) showed that Celery ends by itself after about 32 s,
  exit status 0. **To be reported to the user before the release.**
- [x] 3.4 Independent review: `code-reviewer` for correctness, then for patterns, data structures and algorithms. Verify: verdicts, each finding fixed or rejected here with its reason.
  Round 1, 2026-12-31, both on the uncommitted tree:
  - **Correctness: APPROVE**, no Critical, High or Medium finding. New tests fail on the base where the spec says new behaviour; whole `./agent` with `-race` ok; random test with 24 seeds, 2 nodes and failing stops: no two containers with the volume.
    Codex ran once; its one finding (`onRemoved` skipped after a long stop) rejected: `removeForRestart` gets the same entry back and runs it, shown by a test. A dead container record without a task (named by lead-developer) is reachable after a
    failed start, but harmless (no process, no mount) and not made worse. The testbed scripts were not reviewed.
  - **Patterns, data structures and algorithms: REQUEST CHANGES**, 4 Medium, each confirmed by the main session in the code, none about behaviour; data structures and algorithms fitting:
    P1 `stopsAwaitedTogether`: its second branch is reached by tests only; P2 the "killed at the latest at" text is built in 3 places and `IsPendingReason` depends on its form without a test; P3 "has a container or is being stopped" is repeated in the
    sweeps; P4 outdated text in `TESTING.md`, two graphs and design D8 (runc 1.4.0).
  - **Decided by the user 2026-12-31:** fix P2, P3 and P4, keep P1's path and tests with a comment, no second review round. Done by `lead-developer`; structure, texts in documents and tests only, no change of behaviour:
    P1 kept: the comments say that only tests wait for a single stop outside a cycle's passes (checked: every production call is inside them, the agent's own stop uses `stopInParallel`). P2 fixed: `types.KillDeadlinePhrase` is the one place,
    `types.BeingStoppedReason` and `IsPendingReason` share their parts; exact texts held by `TestKillDeadlineMessagesReadExactly`, `TestIsPendingReason`. P3 fixed: `mayHaveContainer`, and `instancesToKeep` for the later sweeps;
    `recordMissingContainers` asks `isBeingStopped` only, as it also records a listed container that has ended; `TestMayHaveContainer`, `TestCleanupsLeaveAStoppingInstanceAlone`, `TestInstancesToKeep`. P4 fixed.
  - **Main-session verification 2026-12-31:** diff read, earlier tests unchanged; `go test -race -count=1 ./...` all ok, no race; golangci-lint 0 issues; self-test all passed. Five mutations on a copy (time zone, phrase, recogniser's separator, predicate and
    `recordMissingContainers` without the stop half) each fail the test meant for them. cca-iso, build 4df2444c8c21, runc 1.4.0-0ubuntu1: `deploy-run:long-stop-holds-up-nothing` PASS (8 s into the stop) and
    `deploy-run:unstarted-container-holds-up-nothing` PASS (no start refused). Seen before the checks, not M381: a setup step of `webserver` held up two starts on worker-2 for 5 minutes (M359).
- [x] 3.5 Pushed by the user; the Test workflow passes. Verify: run ID. Done (fda52462): Test 53050043002, CodeQL 53050042937 and Trivy 53050042935 passed.
  E2E Cluster Test 53050042878 FAILED on `deploy-run:extra-node-address` (M375's check): container to service address, no answer. Classified as a **product defect that is older than M376 and M381**, shown on cca-iso on 2027-01-01: a container gets no
  answer from a service address when the address picks that same container. Same result with v1.121.5-beta (07987345af67) and this build (4df2444c8c21), 16 calls from an instance of a service with 3: only its own answers are missing (4 to 8 of 16), on eBPF, nftables
  and iptables. With `hairpin_mode` on for its bridge port all 16 answer on nftables and iptables, not on eBPF. The check takes the lowest instance ID as its client, so it meets this only when that is a `whoami` instance. Not fixed here: filed as M384.
- [x] 3.6 Full Deploy Testbed run on a commit with M376 and M381, started by the user. Verify: run ID, `full run` in its summary, `deploy-run:long-stop-holds-up-nothing` and `deploy-run:egress-after-flush` passed.
  Run 53050112752 (fda52462, eBPF, started by hand) PASSED: `RUN_KIND: full`, no check group skipped, replay 51 passed, 0 failed, 0 skipped. `deploy-run:long-stop-holds-up-nothing` PASS (5 s into the stop), `deploy-run:unstarted-container-holds-up-nothing` PASS
  (container gone 3 s after the agent's start, no start refused), `deploy-run:egress-after-flush` PASS. All 44 tests named in the specs of M376 and M381 pass (2027-01-01). **Closed by the user's decision (2027-01-01)**; not released yet.
- [x] 3.7 D8 with the testbed's own runtime (runc 1.4.0; the finding was made with 1.1.15): on cca-iso, before and after, a created container with its mark, an image with stop signal WINCH and a long stop period; another instance placed
  meanwhile. Verify: whether runc 1.4.0 ignores the signal, how long the other start and the agent's loop wait, `runc --version` of the nodes; the same without the mark.
  cca-iso worker-1, runc 1.4.0-0ubuntu1, `wordpress:6-apache` (SIGWINCH), 2026-12-31. **runc 1.4.0 ignores the signal as well** (before D1 and D8 the container was still there after 63 s, `unstarted-before.txt`).
  - D1 without D8 (variant build 3a30b11697c7): FAILED for its reason: the agent's loop stood still for 15.5 s and the other start was refused, "container-start.lock is held" (`unstarted-no-d8.txt`).
  - With D8 (3eb5ca594123): PASS twice, container removed about 1 s after its stop began, no start refused (`both-after.txt`, `debug-run.txt`).
  - With D8 and the mark taken away: the whole period, 46 s for a configured 45 s (`no-mark.txt`).
  - The check's limit for the witness was raised from 15 to 40 s by the main session: a healthy run needed 15 s on this machine. A lock wait is told by the agent's journal, not by the limit.
  - Known limit: a container whose runc state is younger than 15 s cannot be proven and keeps its period (M374's rule, not widened).

## Workflow follow-up

- Release and archive with the user, together with M376 if one run closes both.
