# Tasks

Milestone M379. **Proposal and implementation approved by the user on 2026-12-29**; the decisions are at the end of design.md.

## 1. Tests first

- [x] 1.1 Flows 41 and 47 altered: order of the stop, the correction at the beginning of a cycle, the evicted instance that was started. Verify: read against design D1 to D7; `TestDocCrossCheck*`.
  - Done (2026-12-29): Flow 41 (order of the stop, correction at the beginning of a cycle), Flow 47 (evicted instance that was started). Written after the tests and the code, not before them as the order asked. `go test ./...` with `TestDocCrossCheck*`: passed.
- [x] 1.2 The Go tests of the three specs, and one for each reader in design D8 that has none. Verify: each test of new behaviour recorded failing on the base commit for its reason; those that describe today's behaviour
  (`never_started`, `TestAdoptedContainersStayInService`, `TestUnreadableContainersChangeNoState`, `TestWarmZeroStillBecomesInactive`, `TestInstancesOfAStoppedAgentAreReplaced`) catch one broken version each.
  - Done (2026-12-29). Tests: `agent/agent_stop_traffic_test.go`, `agent/outdated_state_test.go`, `controllers/agent_restart_test.go`, `scheduler/agent_restart_test.go`, `cmd/cca/command_agent_shutdown_test.go`. D8 readers that had a test already: drain budget, scale-down, memory eviction, stateful creation; new tests for node failure, rollout, rebalancing, preemption, credentials.
  - Base a9175b04 (separate worktree, product code unchanged), exit 1. Failed, each with its reason: `TestStoppingAgentLeavesServicesFirst` both (states `running`, endpoints present, "the stop took 0s"); `TestStoppingAgentDoesNotWaitForever/server_does_not_work`; `TestStoppingAgentFitsServiceManagerLimit` ("cleanup began after -1ns and the stop after 0s"); `TestStoppingAgentWithoutEndpointsDoesNotWait`; `TestPendingForAgentRestartIsNotReplaced` both ("running", want pending); `TestAgentRestartReasonIsInTheEvents` both (no `instance.pending` event); `TestInstancesWithoutContainerArePendingBeforeAnyStart` ('is "running", recorded []'); `TestAdoptedContainerDropsTheRestartReason`; `TestEndedContainerIsPendingInFirstCycleOnly`; `TestOutdatedCorrectionIsRefused` all 4 (no attempt to record pending); `TestDrainDuringAgentRestartGoesOn/stateful`, `/job` (running while the agent is down); `TestWarmZeroStaysActiveDuringRestart` ("inactive"); `TestStoppingAgentLeavesServicesBeforeTheNetworkIsRemoved` (`running` when the rules were removed).
  - Passed on the base (today's behaviour), each with a broken version that it caught, restored afterwards: `TestStoppingAgentDoesNotWaitForever/store_does_not_answer*` (withdrawal not bounded), `TestStoppingAgentLeavesOtherStates`, `TestInstancesOfAStoppedAgentAreReplaced`, `TestAdoptedContainersStayInService`, `TestUnreadableContainersChangeNoState`, `TestDrainDuringAgentRestartGoesOn/never_started`, `TestWarmZeroStillBecomesInactive`, the reader tests of node failure, credentials, rollout, rebalancing, preemption, `TestOtherStatusReasonsMakeNoEvent`.
  - Corrected after the implementation, then the base run repeated with the final files: one assertion on an instance that already says `starting`, one test that moved a fixed seeded ID, a preemption test whose node was too small ever to preempt. No assertion was weakened.
  - `TestStoppingAgentFitsServiceManagerLimit` reading of "a store that does not answer": writes and endpoint reads hang, plan reads answer, because with no read at all the 60 s period cannot be read (the container then gets the 30 s default, covered by `DoesNotWaitForever/store_does_not_answer`).
- [x] 1.3 The testbed check `deploy-run:agent-restart-traffic` with its self-test. Verify: it FAILS on cca-iso with v1.121.4-beta, leaves nothing behind in either result, and says "not proven" when its situation did not arise.
  - Written (2026-12-29): `test/e2e/agent_restart_traffic_checks.sh`, `workloads/agent-restart-traffic.cca` and `agent-restart-hold.cca`, Step 5.11e of `cluster_test.sh` (deploy cluster only: the control node is the third node with an agent), cleanup also in the exit handler. `agent_restart_traffic_checks_selftest.sh`: all passed; `shellcheck -x` clean; in CI through `TestE2EAgentRestartTrafficJudgementReadsTheEvidence`.
  - Done on cca-iso (through a wrapper with that cluster's node names): with v1.121.4-beta's code it FAILED, 58 of 450, nothing left behind (2026-12-29); with the final build it passed, and it said "not proven" when the second
    instance of its service did not start (worker-2's agent was held up by another stop), again with nothing left behind (2026-12-30). Not yet run in its place in `cluster_test.sh`: 3.5.

## 2. Implementation

- [x] 2.1 D5 and D6: the correction at the beginning of a cycle, evicted instances. Verify: their tests; the tests of M368, M374 and Flow 33 pass unchanged.
  - Implemented (2026-12-29): `agent/outdated_state.go`, `agent/evicted_instance.go`. The tests of D5 and D6 pass and the tests of M368, M374 and Flow 33 pass unchanged (`go test ./agent`).
  - **Decided by the user on 2026-12-29: evicted instances are left to the drain's rules (design, decision 5).** The conflict was: spec service-traffic and D5 record "every instance placed on its node" that has no container; M368 keeps an evicted job's instance and an evicted instance whose write failed `running`, and two of its tests (`TestUnwrittenStopAfterRemovalIsRepaired`, `TestJobEvictedBeforeStartIsNotComplete/running_without_container`) fail with the literal reading. Provisionally the correction at the beginning of a cycle skips evicted instances; the stop (D2) includes them. Consequence: an evicted job recorded running without a container stays `running`, and an evicted stateful one recorded `starting` stays so, as before.
- [x] 2.2 D1 to D4: the stop. Verify: their tests; `TestAgentStopBudgetFitsServiceManager` and `TestShutdownLongerThanTheLeaseIsNotAMachineLoss` pass unchanged.
  - Done (2026-12-29): `agent/service_withdrawal.go`, `agent/instance_stop.go`, `cmd/cca/command_agent.go`. Their tests, `TestAgentStopBudgetFitsServiceManager` and `TestShutdownLongerThanTheLeaseIsNotAMachineLoss` pass unchanged (`go test ./...`). Settle time: 3.2.
  - `go test -race` agent, controllers, cmd/cca: passed. The first run found a data race in `TestStoppingAgentFitsServiceManagerLimit` (the test read what the hanging cleanup goroutine wrote); the test now passes the time through a channel, same assertions.
- [x] 2.3 D7: warm-zero. Verify: its tests.
  - Done (2026-12-29): `controllers/warmzero.go`; `TestWarmZeroStaysActiveDuringRestart`, `TestWarmZeroStillBecomesInactive/*` and the existing warm-zero tests pass. From D7 as written: a warm-zero service whose instance stays `pending` or `crash-loop-backoff` and has no recorded request now stays active.
- [x] 2.4 D10: the reason in the events. Verify: its test; the existing tests of the event projector pass unchanged.
  - Done (2026-12-29): `controllers/event_projector.go`; `TestAgentRestartReasonIsInTheEvents/*`, `TestOtherStatusReasonsMakeNoEvent` and the existing projector tests pass.
- [x] 2.5 `CALL_GRAPH.md`, `INSTANCE_LIFECYCLE_GRAPH.md`, `design/TESTING.md`, `website/operations/upgrading.md`, the changelog text in the milestone's row. Verify: `TestDocCrossCheck*`, read against the code.
  - Done (2026-12-29): `CALL_GRAPH.md`, `INSTANCE_LIFECYCLE_GRAPH.md`, `CONTROLLER_DATA_FLOW_GRAPH.md` (warm-zero watches `derived/instance/`), `design/TESTING.md`, `upgrading.md`, the milestone's index row. `TestDocCrossCheck*` passed.

## 3. Verification and closing (main session)

- [x] 3.1 Lint, `-race` for agent, controllers and cmd/cca, integration; every requirement read against the code; reachable cases the specs missed. Verify: commands and results here.
  - 2026-12-29, main session, working tree over a9175b04: `go test -count=1 ./...` exit 0; `-race` agent, controllers, cmd/cca ok; `golangci-lint run` 0 issues; the check's self-test all passed. Code read against every
    requirement: one deviation, evicted instances (2.1). Found beyond the specs: the 2 s are cut short without a log line when the 5 s end during them.
  - 2026-12-30, main session, final code (4 s, 50 at a time): `go test -count=1 ./...` exit 0; `golangci-lint run` 0 issues; `gofmt`, `shellcheck -x`, the check's self-test and `openspec validate --strict` ok; `-race` agent (all 473
    tests, in 4 parts), controllers, cmd/cca ok. Since the reading of 2026-12-29 only the two constants and one test's limits changed; read against decision 7: no deviation.
- [x] 3.2 cca-iso, old and new build, with the measurement of M379: nftables, iptables, eBPF; restart with and without a running init step; reboot; power loss; `kill -9`; upgrade node by node; a drain during a restart;
  duration of the stop with 100 instances on a node. Verify: failed connections and durations of each run.
  - **Open validation item (user, 2026-12-29):** are 2 s after the endpoints are gone enough for the other nodes? Measured for nftables, iptables and eBPF separately: the time from the last endpoint's removal to the last
    new connection that reached the old container. A data plane that needs longer is reported to the user before anything is changed.
  - **First measurement, 2026-12-29** (build `c83c497ddec5`, working tree; old build = v1.121.4-beta's product code; ctrl eBPF, worker-1 nftables, worker-2 iptables; about 390 new connections per service and node in
    40 s; `~/ccattler-handoff/m379-2026-12-29/impl/`). Failed connections, both services together:

    | Restarted | Build | eBPF | nftables | iptables |
    |---|---|---|---|---|
    | worker-1, init step running | old | 357 of 772 | - | 372 of 784 |
    | worker-2 | old | 426 of 770 (1) | 433 of 784 (1) | - |
    | worker-1, init step running | new | 0 of 772 | - | 14 of 788, within 1.2 s |
    | worker-2 | new | 0 of 778 | 0 of 790 | - |
    | worker-1 | new | 0 of 776 | - | 7 of 782, within 0.7 s |
    | worker-1, `kill -9` | new | 0 of 776 | - | 0 of 786 |

    (1) Not a clean run: worker-1 was still outdated from the run before, so both instances were missing for a while.
  - **iptables needs longer than 2 s.** Its network pass took 4.4 s on average, 5.1 s at most (nftables 1.7 and 3.2, eBPF 1.3 and 2.0; 40 s each), because it runs separate commands for every service address, here 47.
  - **The 5 s limit is reached on this cluster:** from the stop to the end of the old containers 3.8, 5.2 and 5.6 s. Its etcd is slow ("took too long" 3116 times in 10 minutes), so the writes and the endpoints' removal
    alone took up to about 5 s. nftables and eBPF had no failure in these runs, but only one or two runs each.
  - **Upgrade node by node, 2026-12-29** (old build -> `b8bae697d3fc`): as in the migration plan. The old agents stop in the old way: 45 to 60 of 436 to 588 connections failed per service and observer, for about 10 s, until the
    new agent corrected the states; the instances themselves ran again only 14 to 20 s later, without a failure in between.
  - **Defect found by the testbed check, 2026-12-29** (`b8bae697d3fc`, eBPF): 9 of 450 connections failed. The agent recorded its 11 instances one after another; with this slow etcd that took over 4 s, and the 5 s ended
    before the endpoints were gone (logged). In the implementation, not in the design: the writes must be concurrent, instances with an endpoint first. Back to `lead-developer`.
  - The check itself: the two instances of its service could land on one node; it now places them one after the other with the other nodes disabled. On cca-iso worker-2 has 98 % of its processor time requested, so the check
    runs there with copies of its services without `resources`, and with the leftover `tls-*` services scaled to 0.
  - **Writes concurrent, 2026-12-29** (`ab80b4d5e5a1`; 16 at a time, instances with an endpoint first): the endpoints were gone about 1 s after the stop, before up to 5 s. Restarts of worker-1 and worker-2: eBPF 0 of 772 and 0
    of 776, nftables 0 of 784, iptables 5 of 786 (within 0.5 s, M380).
  - **The testbed check:** v1.121.4-beta's code FAILED, 58 of 450, nothing left behind. This build: passed 5 times with 0 of 450, two of them with extra load on the control VM and on the whole host; failed once with 7.
  - **Cause of the failures, reproduced (5 of 450, `migrate2.txt`): 2 s are too short when the node that makes the connections is overloaded.** While Airflow's `db migrate` ran on the control node, one eBPF pass there took
    3.3 s. Endpoints gone 20:57:38.56; the full 2 s waited; tunnel removed 40.87; passes of the control node ended at 40.47 (begun before the removal) and 42.13; the failed connections were made between 41.4 and 42.0.
    It would have needed about 3.6 s. **Decided by the user on 2026-12-30: 4 s within the 5 s** (design, decision 7).
  - Host during these runs: load 10 to 11 on 8 processors, two clusters; control VM without idle time, 8 to 14 % steal.
  - `go test -race -count=1 ./agent/` on the final code ok (455 s).
  - **4 s, 2026-12-30.** With 4 s the full wait no longer fitted into the 5 s for 100 instances and 50 ms per store call (`TestStoppingAgentWithdrawalKeepsSettleTime` failed: 3.15 s). Test and limit unchanged; 50 instances are now
    recorded at a time instead of 16 (last endpoint gone after 0.6 s, 4.65 s in all). `TestStoppingAgentLeavesServicesFirst` wants 4 to 5 s and failed with the 2 s.
  - **Final build `a0ba78b2bfdc` on cca-iso, 2026-12-30** (`~/ccattler-handoff/m379-2026-12-30/`; same data planes; failed connections, both services together):

    | worker-1 or 2 | from eBPF | from nftables | from iptables |
    |---|---|---|---|
    | worker-1's agent restarted | 0 of 488 | - | 0 of 494 |
    | worker-2's agent restarted | 0 of 488 | 0 of 496 | - |
    | worker-1 rebooted | 0 of 1268 | - | 0 of 1286 |
    | worker-1's agent killed (`kill -9`) | 0 of 430 | - | 0 of 436 |
    | worker-1 loses power | 178 of 1270, for 17.5 s | - | 162 of 1288, for 17 s |

    Power loss is as designed: the failures end when the new agent corrects the states (09:20:44), 12 s before the containers run again.
  - **Overloaded node (decision 7):** the testbed check during `db migrate` passed 3 times with 0 of 450; in the last, 4 busy loops kept the connecting node at 0 % idle with 7 to 14 waiting processes during the restart. In the
    run before it the loops had ended too early. The host itself had less load than on 2026-12-29 (about 4 instead of 10 to 11).
  - **Drain of worker-1 while its agent was down:** every instance was evicted at once and `stopped` 4 s after the new agent's start. The stateful ones were created again and waited, `pending`, for the drained node; a drain with the
    agent running does the same (compared).
  - **100 instances with an endpoint on worker-1** (nftables; `d-many*.txt`): all `pending`; the agent had ended 30.7 s after the stop, below the 90 s. The last endpoint was gone only 3 to 5 s after the stop (the slow etcd of
    this cluster), so the 4 s were cut short, which was logged. During the parallel stops 15 containers' networks were not released in time (network lock); after the restart all 100 ran again, 107 networks for 107 containers.
    Not compared with the old build. Connections were not measured in this run.
  - **Seen, not caused by M379:** (1) a stateful instance waiting for its drained node keeps its old status reason, `running` after an ordinary drain; (2) an ordinary stop with a long stop period holds up the agent's whole cycle: Airflow's
    `worker` (600 s) kept worker-2 from starting anything for over 4 minutes. Like M359, but for a stop; filed as M381 (user, 2026-12-30);
    (3) `cpu` below 10m is accepted but never starts (`cpu.max: invalid argument`, the kernel's smallest quota is 1 ms); filed as M382 (user, 2026-12-30).
- [x] 3.3 `code-reviewer` (correctness with one Codex run, then patterns with data structures and algorithms) and `security-audit`. At most two rounds, stopping after each for the user. Verify: every finding recorded here
  as fixed or rejected.
  - **Round 1, 2026-12-30** (final code, uncommitted, over a9175b04). `code-reviewer` correctness: approve, one Low (the Codex run's only finding). Patterns: changes requested, one Medium, three code rules. `security-audit`: pass, no
    finding. Checked in the code by the main session. **User, 2026-12-30:** the four fixes approved, R2 accepted as a narrow exception, then cca-iso again and round 2, limited to these changes:

    | Finding | Checked | Proposed |
    |---|---|---|
    | P1 Medium: `recordMissingContainers` reads the store 3 times per cycle, one after another, for every placed instance without a container, also `stopped` and `failed` ones (reviewer's count, 100 of them: 400 -> 700 reads per cycle) | real; the placement scan has already read the state | fix: keep the scanned state in `cycleView`, take only `running`, `starting` or unread ones; test that counts the reads |
    | C1 Low: an unreadable incarnation counts as recorded, so the first pass ends too early and an ended container of that instance stays `running` until its start | real (`agent/outdated_state.go:25`) | fix: return false; test |
    | R1: third copy of "scale to 0 and wait" in the testbed checks | real | fix: shared shell helper |
    | R2: two functions over 80 lines grew by 1 and 3 lines | real, both were over the limit before | **accepted exception (user, 2026-12-30), for this bug fix only:** `executeReconciliationCycle` 140 -> 141 lines, `classifyWatchEventAsSemanticEvent` 111 -> 114; not split |
    | R3: `WarmZeroController.Watch` has no doc comment | real | fix |

    Tests on the base: the new-behaviour tests fail there for their reasons; the 4 tests of `endpoint_settle_test.go` and `withdrawal_concurrency_test.go` use new names and do not compile there.
    Design D8, cloud credentials: no effect today, `NewCredentialBrokerController` is called only by tests; filed as M383 (user, 2026-12-30).
    **The four fixes, 2026-12-30** (`lead-developer`; read and run again by the main session: full suite, lint, race tests of agent, controllers and cmd/cca, three check self-tests, all pass; `shellcheck -x -P SCRIPTDIR` clean):
    - P1: reads per cycle for 100 `stopped` or `pending` instances without a container, state/incarnation/placement: 200/200/100 -> 100/100/0 (`TestRecordingAddsNoReadForASettledState`, fails without the fix).
    - C1: `TestUnreadIncarnationKeepsFirstPassOpen`, fails without the fix. R1: `test/e2e/scale_down_wait.sh`, used by the three checks. R3: done.
    - **C1 was not complete with that:** a failed read was made good only in the next cycle. A temporary test showed the instance still `running`, with its endpoint, while the first cycle started another one; an init step
      there can take minutes. **Decided by the user on 2026-12-30:** repeat the failed records for at most 5 s before the first start (design, decision 8), then cca-iso and round 2.
    - **The repeat of failed records, 2026-12-30** (`lead-developer`; read by the main session): `retryFailedRecords` (`agent/outdated_state.go`), first pass only, every 500 ms for at most 5 s, a hanging store call included; an instance
      whose placement is gone is no failure. New `agent/record_retry_test.go`; without the repeat its tests fail (the instance "running" with its endpoint when the first init step begins). `TestUnreadIncarnationKeepsFirstPassOpen` now
      fails the read for the whole first cycle; no expectation weakened. Main session: `go test ./...`, lint, gofmt, openspec, self-test, race tests of agent (480), controllers, cmd/cca: all exit 0.
      `executeReconciliationCycle` still 141 lines. Not bounded by the 5 s: the first try of each record, as every other store call of a cycle.
    - **cca-iso, build `5d7532effd1a`, 2026-12-30** (`~/ccattler-handoff/m379-round2-2026-12-30/`; failed connections, both services together):

      | worker-1 or 2 | from eBPF | from nftables | from iptables |
      |---|---|---|---|
      | worker-1's agent restarted, an init step running | 0 of 1172 | - | 0 of 1188 |
      | worker-2's agent restarted, an init step running | 0 of 1172 | 0 of 1186 | - |
      | worker-1 rebooted | 0 of 1752 | - | 0 of 1776 |

    - **Testbed check: PASS, 0 of 450**, in its third run. The first two said "not proven", each for a cause found before the next run: M355 (`airflow db migrate` hung for 300 s, worker-1 started nothing else), and M381 (Airflow's
      `worker` was being stopped, worker-2 started nothing else), both after the reboot run. The check and the build were not changed. Seen again is noted in both milestones.
    - **Store reads per cycle, made by the recording** (a build that counts them by caller, not committed; 61 placed instances without a container): state/incarnation/placement 61/61/61 before the fixes, 0/0/0 now.
    - **Injected failure:** worker-1 loses power, another instance's 40 s init step runs in the first cycle, the reads of `m379p-0`'s incarnation fail. Failed connections of that service, 75 s measured; without a failure about 90:

      | | from eBPF | from iptables | |
      |---|---|---|---|
      | before the fixes, 2 reads fail | 324 of 730 | 361 of 743 | its endpoint stayed, failures until the end of the measurement |
      | now, 2 reads fail | 89 of 730 | 84 of 743 | endpoint gone 3 s after the first failed read, before the other instance's step ended |
      | now, reads fail for 30 s | 356 of 730 | 365 of 743 | first start 5.4 s after the first failed read, one warning; recorded in the next cycle (known limit, decision 8) |

    - **Seen, not caused by M379:** after a power loss 4 connections from the iptables node failed up to 40 s after the endpoint was gone; each had the source port of an attempt that had failed during the outage, so connection tracking
      still sent it to the old container.
  - **Round 2 (last), 2026-12-30**, only the changes since round 1: `code-reviewer` correctness **approve**, no finding, with one Codex run (approve, no finding); patterns with data structures and algorithms **approve**, no finding;
    `security-audit` **pass**, no finding. Each fix undone alone makes at least one new test fail; 6 of the 7 new tests fail on round 1's code, `TestUnreadStateIsRecordedLater` passes there (it guards the new skipping of settled states).
    - Two doc mismatches, fixed by the main session (user, 2026-12-30): decision 8 said that later cycles never repeat, but they do until one has recorded everything; CALL_GRAPH named `currentPlacement` instead of `readCurrentPlacement`.
    - Noted, not changed: for a status answer that is not JSON two testbed checks now wait until their time limit before they fail, instead of failing at once; the agent's tests have several similar failing or counting test stores.
- [x] 3.4 Pushed by the user; the Test workflow passes. Verify: run ID.
  - Done (2026-12-30): Test run 52791175560 on `d6401ad1`, all jobs passed (test, lint, build, audit, govulncheck). On the same push also E2E Cluster Test 52791175638, CodeQL 52791175440, Trivy 52791175570, Pages 52791175508: passed.
- [x] 3.5 Full Deploy Testbed run on the same commit, started by the user. Verify: run ID and `full run` in its summary.
  - Done (2026-12-30): run 52828894099 on `d6401ad1`, passed, a full run (default workloads, no check group skipped, every replay case: 51 passed, 0 failed, 0 skipped). `deploy-run:agent-restart-traffic` ran in its place in
    `cluster_test.sh` for the first time: 0 of 450 new connections failed.
