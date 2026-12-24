# Tasks

Milestone M341. The motivation is in proposal.md.

- **Requirements:** specs/deploy-test-runs/spec.md.
- **Decisions:** design.md D1–D5.
- **Base commit:** the commit that adds this change.
- **Evidence:** each ticked task records its evidence under its checkbox: the command and its result, a commit, or a
  run ID.

Who does what (CLAUDE.md):

- **The `lead-developer` subagent** (Sonnet, effort medium) implements groups 1 and 3 with `openspec-apply-change`.
- **The main session:**
  - writes the records (group 0);
  - runs the cca-iso experiments (group 2), because they need the testbed and the user-approved workload changes;
  - verifies after each hand-back (group 4);
  - runs the closing checks (group 5) and handles the reviews.
- **The user** approves the sizing result (2.5), pushes, and dispatches the Deploy Testbed run.

Rules:

- **No rerun until green.** A DAG-load run that fails is a result. A check that fails and then passes without a
  change is recorded as a test bug.
- **Workload changes on cca-iso go only through a copy of `airflow.cca` and `cca apply`.** Nothing is changed in a
  running container by hand. A copy only changes values the base file declares (M244).
- **The deploy VMs stay shut down** and nothing is pushed or dispatched until the user says so (approval 7).

## 0. Records (main session, before apply)

- [x] 0.1 milestones.md, Phase 341: link `openspec/changes/airflow-worker-memory/` and set the status to "proposal in
  review, not approved for implementation". Correct the OOM kill counts from 63 and 75 to 107 and 121 (kernel
  journal) in milestones.md and in M336's tasks.md 2.5.
  - Verify: `grep -n "airflow-worker-memory" milestones.md` finds the link, `grep -n "63 and 75" milestones.md
    openspec/changes/airflow-webserver-startup-margin/tasks.md` finds only the corrected wording, and
    `openspec validate airflow-worker-memory --strict` passes.
  - Evidence (main session, 2026-12-20, commit 5bd71cb8): the link is at milestones.md:2391 and :2424; "63 and 75"
    remains only in the correction notes (milestones.md:2403, M336 tasks.md:214); `openspec validate
    airflow-worker-memory --strict` → "Change 'airflow-worker-memory' is valid". Status since set to "approved
    2026-12-20, in implementation" (0.2).
- [x] 0.2 The user approves the proposal, specs and design (D1–D5): the cca-iso experiments of group 2, and D5's
  order and shared closing run. Record the date and the user's words here.
  - Evidence: the user, 2026-12-20: "approved, record the webserver memory as an observation". Recorded in
    design.md "Recorded decisions" and milestones.md Phase 341 (the webserver observation, not filed).

## 1. Tests first, recorded failing (lead-developer)

- [x] 1.1 `integration/airflow_worker_memory_test.go`:
  - `TestAirflowWorkerMemoryShortfallReportsRequiredMemory`, the arithmetic boundary: exact m(c) passes, one MiB
    less fails, the message names service, concurrency, limit and required memory;
  - `TestE2EAirflowWorkerMemoryCoversDeclaredConcurrency`, with B and T as provisional named constants from the 2.5
    figures (D3).

  Verify: `go test ./integration/ -run 'AirflowWorkerMemory' -count=1`. The E2E test fails on the committed
  1536Mi / 4, and fails naming the setting when the concurrency line is removed from a temporary copy. Record both
  outputs.
  - Evidence (lead-developer, 2026-12-20, not committed): `go test ./integration/ -run 'AirflowWorkerMemory' -count=1
    -v` (full output `/tmp/claude-1000/s/115174800497/scratchpad/t11.txt`):
    `TestE2EAirflowWorkerMemoryCoversDeclaredConcurrency` FAIL: "service worker: memory limit 1536 MiB is below the
    2432 MiB required for AIRFLOW__CELERY__WORKER_CONCURRENCY 4 (1.25 x (762 + 4 x 286) MiB, rounded up to 128 MiB)".
    `TestAirflowWorkerMemoryShortfallReportsRequiredMemory` PASS (m(1)=1408, m(4)=2432, m(8)=3840; exact passes, one MiB
    less fails). Missing concurrency: `TestAirflowWorkerMemoryMissingConcurrencyNamesSetting` PASS: a temporary copy
    without the concurrency line gives "service worker does not declare AIRFLOW__CELERY__WORKER_CONCURRENCY".
    B = 762 MiB and T = 286 MiB are provisional named constants (comments say so; task 3.1 replaces them).
- [x] 1.2 `TestNodeMemoryShortfallReportsFreeMemoryPerNode`, and the guard's memory reporting expectations in
  `integration/node_cpu_budget_test.go` (D4). Record the committed workloads' violation list as the base list.
  Verify: `go test ./integration/ -run 'NodeMemoryShortfall|DefaultWorkloadsFit' -count=1 -v`. The unit test fails
  before the reporting exists. The guard names `worker-surge-1` with its memory request and each node's free memory.
  - Evidence (lead-developer, 2026-12-20, not committed): `placedWorkload` gained `memoryMiB`; unplaced instances are
    `unplacedInstance` values described by `describeUnplacedInstance`. The unit test did not compile before the
    reporting existed (`describeUnplacedInstance` undefined); it passes now. `go test ./integration/ -run
    'NodeMemoryShortfall|DefaultWorkloadsFit' -count=1 -v` (full output `.../scratchpad/t12.txt`), guard still red on
    M336's CPU rules. **Base list (committed workloads), 3 violations (messages refreshed by rework V2):**
    1. `[rollout of "scheduler"]` scheduler-surge-1 not placed: 500m CPU, 1536 MiB; the scheduler sees ctrl 700m /
       902 MiB (short: memory), worker-1 550m / 1222 MiB (short: memory), worker-2 300m / 454 MiB (short: cpu and
       memory); workload budget free 100m / 350m / 100m.
    2. `[rollout of "webserver"]` node cca-deploy-worker-1: requests 1950m + reserve 200m exceed 2000m (CPU, M336).
    3. `[rollout of "worker"]` worker-surge-1 not placed: 1000m CPU, 1536 MiB; the scheduler sees ctrl 700m / 902 MiB,
       worker-1 550m / 1222 MiB, worker-2 300m / 454 MiB (short: cpu and memory on all three); workload budget free
       100m / 350m / 100m.
    Rework V2 (main-session round 1): the first message reported free CPU as workload budget minus requests, which the
    scheduler does not see (it showed worker-1 350m where the scheduler sees 550m and only memory blocks). Now it
    reports per node what the scheduler sees, which resource is short, and the budget-free CPU separately. Red first:
    the updated `TestNodeMemoryShortfallReportsFreeMemoryPerNode` failed against the old message (`.../scratchpad/
    v2-red.txt`), then passed (full guard output `.../scratchpad/t12b.txt`).
    The steady state reports no violation. The 1000m-webserver variant stays red as before.
- [x] 1.3 `test/e2e/airflow_dag_load_selftest.sh` and its Go wrapper. The recorded-sample cases are the spec's
  failure scenarios: OOM kill with every run succeeding, a failed run without OOM, concurrency not reached, cleanup
  left over. Verify: the wrapper fails before the judgement code exists. Record the output.
  - Evidence (lead-developer, 2026-12-20, not committed): wrapper `TestE2EAirflowDagLoadJudgementReadsTheEvidence`
    (`integration/airflow_contention_selftest_test.go`). Before `airflow_dag_load.sh` existed: `go test ./integration/
    -run AirflowDagLoadJudgement -count=1 -v` FAIL, "airflow_dag_load.sh: No such file or directory ... judge_dag_load:
    command not found" (`.../scratchpad/t13.txt`). Cases: pass; OOM with every run successful; failed run without OOM;
    concurrency not reached (and single mode not requiring it); cleanup left over; cleanup judged before OOM; cleanup
    check missing; no run recorded. Green after 3.2, see there.
  - Rework V1 (main-session round 1): three cases added, recorded failing first (`.../scratchpad/v1-red.txt`: "fewer runs
    than triggered", "unknown expected run count", "failed trigger" each got PASS, want FAIL), green after the rework
    (3.2).

## 2. Measurements on cca-iso (main session, after 0.2 and 3.2)

- [x] 2.1 Cluster check: 16 of 16 instances healthy, every DAG paused, no backlog, the webserver at the explicit
  120 s left by M336's 2.2. Record `cca status` and the check's cleanup verification.
  - Evidence (main session, 2026-12-20, read-only; script `m341-2.1-check.sh` run as root on cca-iso-ctrl, output
    in the session scratchpad `m341-2.1.txt`): `cca get instances` shows 16 of 16 `1/1 running`, 0 restarts; workers
    worker-15f44ea3ab (cca-iso-worker-1) and worker-d976a07ba8 (cca-iso-worker-2), scheduler on worker-2, webserver on
    ctrl. Cleanup counts as the check verifies them: unpaused_dags 0, active_runs 0, active_task_instances 0, no
    `m341` runs yet, Celery active/reserved/scheduled empty on both workers, redis_queued 0. Webserver
    `AIRFLOW__WEBSERVER__WEB_SERVER_MASTER_TIMEOUT` = 120; worker concurrency 4 (committed 1536Mi / 4). The three
    deploy VMs are `shut off` (kept, approval 7).
- [x] 2.2 `--single` run: one run per representative DAG on the committed workers. Each DAG must succeed alone.
  Record any DAG dropped from the set, with its task log; at least five DAGs must remain (design.md failure cases).
  - First run (main session, 2026-12-20 23:09, check at commit 4aa55464 copied to `bojan@m4800:~/m336-iso/m341/`,
    output `runs/2.2-single`, log and host CPU in `~/ccattler-handoff/m336/iso-cluster/exp-m341/2.2/`). Interim DB
    read at 23:57 (`m341-run-states.sh`): 7 of 9 DAGs `success`, every task on try 1, none dropped:
    example_bash_operator 230 s (5 success, 2 skipped by design), example_complex 1253 s (37), example_task_group
    239 s (9), example_xcom 237 s (6), example_dynamic_task_mapping 233 s (4), tutorial 232 s (3);
    tutorial_taskflow_api running, example_setup_teardown pending. Final result: see the run log (session ended
    before it; m4800 powered off).
  - Final state (main session, 2026-12-22, read-only; `m341-2.1-check.sh` and `m341-run-states.sh`): the run was
    stopped by the user at 00:02 (exit 130), before its judgement. **Correction: 7 of 9 DAGs ran, all `success` with
    every task on try 1** (the interim read above had 6 finished; tutorial_taskflow_api finished since, 388 s).
    example_branch_operator and example_setup_teardown were never triggered, so 2.2 stays open for them. The
    interrupt cleanup worked: 0 unpaused DAGs, 0 active runs or tasks, Celery and Redis empty; 16 of 16 running.
  - Kernel journal for the run window (21:09-22:04 UTC): 0 OOM kills on all three nodes. One DAG at a time does not
    reproduce the kills.
  - For 2.3 onward: m4800's power cycle replaced worker-d976a07ba8 with worker-c486d629ff (cca-iso-worker-2). On
    2026-12-21 between 10:08 and 10:52 UTC, containerd and the agent restarted on every node (etcd too on ctrl),
    within minutes of `unattended-upgrade` runs; on worker-2 this restarted the worker container. The apt timers are
    still active, so a measurement must not overlap them (next: 2026-12-22 23:42 UTC, then 02:08-06:51 UTC).
  - Not valid as memory evidence: finding V3 (4.2) left the node samplers empty, so the check's verdict is FAIL
    ("no samples") whatever the DAGs did. Per-DAG success comes from the Airflow DB and stands.
  - Observation for 2.3/2.4: every task takes about 40 s, even an `echo` (Airflow task process start on a 1000m
    worker). The 3 × 3 load (81 DAG runs, about 800 tasks) would take about 1.5–2 h on two workers and exceed the
    3600 s drain limit with one worker at c = 2. Open question to the user before 2.3: a time-boxed load (about one
    pass of the DAG set per wave, slots busy for about 15 min) instead of 3 × 3; that changes D2 and needs a
    recorded decision.
  - Second run (main session, 2026-12-22 20:43-21:13, check at 18134979 with DAG_SET cut to the two DAGs not run
    before, output in `~/ccattler-handoff/m336/iso-cluster/exp-m341/2.2-rest/`): example_branch_operator and
    example_setup_teardown `success`, cleanup all zero. **All 9 DAGs succeed alone; none dropped.** The check itself
    said FAIL "no cgroup samples for worker-15f44ea3ab" because of V4 (4.2), not because of the cluster. With V4 fixed,
    the same evidence judges PASS: peak working set 1409 / 1432 MiB of 1536, 0 OOM kills, at most 2 tasks at once,
    CPU average 83m / 69m, host CPU 28.8% average, 44.6% peak.
- [x] 2.3 Red first: the DAG-load check (15-minute load, design.md "Recorded decisions" 2026-12-22) on the committed 1536Mi / concurrency 4. Expected FAIL on OOM kills.
  Record the per-worker report and the host CPU.
  - Evidence (main session, 2026-12-22 21:15-21:44, check at 41483712, `--load-minutes 15`, 2 passes, output in
    `~/ccattler-handoff/m336/iso-cluster/exp-m341/2.3-committed/`): **FAIL on OOM kills, as expected**, exit 1.
    worker-15f44ea3ab (worker-1): 1 kill, peak working set 1535 of 1536 MiB, CPU average 108m, peak 1100m, 4.3 %
    throttled. worker-c486d629ff (worker-2): 68 kills, peak working set 1535 MiB, CPU average 134m, peak 1100m, 12.0 %
    throttled. The kernel journals show the same 1 and 68 kills (`airflow task su`, about 245 MiB anonymous each).
    12 of 18 DAG runs failed; cleanup all zero. Host CPU 30.8 % average, 50.1 % peak.
  - Two readings to keep in mind: the "running" count is from the Airflow DB, where killed tasks stay `running` for a
    while (worker-2 showed 8 at concurrency 4), so it is an upper bound when kills happen; and worker-1 only
    reached 3 of 4, so 4.3 must show both workers at the declared concurrency.
  - Repeated on the fixed DNS build (M342; main session, 2026-12-23 13:59-14:22, same check and settings, output in
    `~/ccattler-handoff/m336/iso-cluster/exp-m341/2.3-dnsfix/`): **still FAIL on OOM kills, 78 of them.**
    worker-309ac3872e (worker-2): 56 kills, peak working set 1534 of 1536 MiB, CPU average 566m, 65.4 % throttled.
    worker-c6c0e83284 (worker-1): 22 kills, 1527 MiB, 586m, 76.5 % throttled. Both reached 4 of 4 tasks. 5 passes; 38 of
    45 runs `success`, 7 `failed`; cleanup all zero. Host CPU 47.5 % average, 69.9 % peak. Median task time 2.7 s (40.8 s
    before the fix). This run replaces the first one as the baseline.
- [x] 2.4 Sizing runs (D2): worker at `instances 1`, `memory 2560Mi`, concurrency 2, 3 and 4, one run each. Record
  B, peak working set per run, T, and m(c) for each c. Then run M336's guard with the worker at m(c) for each c, and
  record which c fit the steady state and the worker rollout without new violations elsewhere. The worker rollout
  is judged on memory only (user decision 2026-12-20, design.md "Recorded decisions"): no node short of memory for
  the extra worker; its CPU shortfall is recorded and left to M336 task 3.7.
  - Baseline pass (main session, 2026-12-22 21:46-23:41, one worker, 2560Mi, concurrency 2, `runs/2.4-c2-single`): 8 of
    9 DAGs `success`; 0 OOM kills; peak working set 1089 MiB; working set idle after the pass about 562 MiB.
    example_complex failed on `create_tag_template_result`: it waited over 10 minutes for a slot, Airflow requeued it
    ("Task stuck in queued") while it was starting, and then ended its own running copy with SIGTERM. Not memory.
  - **Product defect found, outside M341's scope, waiting for the user's decision: DNS lookups of service names stall
    for 5 s or more in every container.** The node's DNS forwarder caches replies by name only, not by record type
    (`network/dns_forwarder.go`, `handleForwardedQuery`, `dnsCache.get/put`; since M146). After an A lookup, the AAAA
    query for the same name gets the cached A reply; the resolver discards it and waits for its timeout. Measured in
    the worker and the scheduler: `metadata-db` A only 0.007 s, A and AAAA 5.0-15.0 s; the forwarder answers the AAAA
    query with 1 answer where the control plane's DNS server sends none. External names are affected too
    (example.com AAAA got the 2 cached A answers).
    By code reading, a cached AAAA reply would equally be given to an A query.
    Effect here: a task holds its slot for about 133 s while the worker averages 79m CPU. So task durations, queue
    waits and the load's length on cca-iso are distorted; the memory samples are real, but how many tasks overlap in
    their peak is not representative. Evidence: `~/ccattler-handoff/m336/iso-cluster/exp-m341/dns-aaaa/`.
  - Concurrency 2, 15-minute load (main session, 2026-12-22 23:41 - 2026-12-23 02:04, `2.4-c2-load`, 1 pass): **FAIL**.
    0 OOM kills, peak working set 1120 MiB of 2560, at most 2 tasks at once, CPU average 68m. The load did not drain in
    3600 s: 7 of 9 runs `success`, example_setup_teardown `failed`, example_complex still running with 3 tasks
    `failed`. The causes of these task failures were not checked. **Not usable for sizing** (DNS stalls above).
    Concurrency 3 and 4 were not run (skipped: too close to the nodes' upgrade timers).
  - Restore checked 2026-12-23 02:15: `cca diff` of the committed configuration shows 0 changes, 16/16 running, all DAGs
    paused. **Left over:** example_complex run `m341-load-20261222234148-p1` is `running` with one task `scheduled`;
    it cannot go on while the DAG is paused. Clear it before the next check, whose cleanup judgement would count it.
  - Evidence of both 2.4 runs and the sizing script: `~/ccattler-handoff/m336/iso-cluster/exp-m341/2.4-c2/`.
  - **Repeated on the fixed DNS build** (M342; main session, 2026-12-23 14:22-15:50, one worker, 2560Mi, evidence in
    `~/ccattler-handoff/m336/iso-cluster/exp-m341/2.4-dnsfix-*`). No OOM kill and every DAG run `success` in all four
    runs; cleanup all zero. B = 478 MiB (median of the last 50 s of the `--single` run).

    | c | Peak working set | (peak - B) / c | Seconds with c tasks at once | CPU average | Throttled | m(c), T = 322 |
    |---|---|---|---|---|---|---|
    | 2 | 1094 MiB | 308 | 48 | 660m | 80.3 % | 1408 MiB |
    | 3 | 1442 MiB | 322 | 14 | 704m | 85.5 % | 1920 MiB |
    | 4 | 1643 MiB | 292 | 7 | 749m | 85.9 % | 2304 MiB |

  - Guard with the worker at m(c), "files as committed" case, rollout judged on memory only. **No c >= 2 fits:**
    - c = 4: the second worker is not placed even in the steady state.
    - c = 3: steady state fits; no node has memory for the rollout's extra worker (most free: 902 MiB); new violation:
      the webserver rollout's extra instance is not placed (memory).
    - c = 2: steady state fits, no new violation; the rollout's extra worker needs 1408 MiB, the freest node has 1350.
    - What-if, outside the rule: c = 2 at 1344 MiB leaves 1414 MiB free on worker-1, so the rollout fits on memory;
      also at 1280. Margin at 1344: 1.23 x the measured peak, 1.20 x (B + 2T).
    - The scheduler rollout is short of memory (1536 MiB) with the committed files too, and stays so at c = 2.
  - The c = 3 run's check verdict was FAIL ("at most 2 tasks at once"). Airflow's own task times show 3 at once for
    14 s, so the peak is used here. Finding V6 on the check: one count takes 11-18 s or more and a task now about 2 s, so
    the 5 s sampling misses overlaps.
  - Limit of these runs (V7): the load was lighter than D2 assumes ("every slot stays busy"). Triggering one pass took
    about 5 minutes, the backlog was often empty, and the worker ran no task for about half the time. A longer full
    overlap could peak higher. The verification run (4.3) needs a check that keeps the slots busy.
  - Restore checked 15:51: `cca diff` 0 changes, 16/16 running, two workers at 1536Mi / 4.
- [x] 2.5 The user approves the worker memory and concurrency from the 2.4 table. Record the date and the user's
  words. If no c ≥ 2 fits, stop here with the table (D2).
  - 2026-12-23: no c >= 2 fitted the rule. The user answered "Go" to: "do you approve concurrency 2 at 1344 MiB with the
    smaller margin, fixing the load check, and then applying that size to the two Airflow workers on cca-iso for a
    15-minute test?" Recorded in design.md. An OOM kill in that test goes back to the user before any size change.

## 3. The corrected workload and the check (lead-developer; 3.2 right after group 1, 3.1 and 3.3 after 2.5)

- [x] 3.1 `test/e2e/workloads/airflow.cca`: the worker's approved memory and `AIRFLOW__CELERY__WORKER_CONCURRENCY`,
  with a comment naming M341 and the sizing runs. Set the measured B and T in the D3 test, with comments as the spec
  requires.
  Verify: `go test ./integration/ -run 'AirflowWorkerMemory|NodeMemoryShortfall|DefaultWorkloadsFit' -count=1 -v`.
  The memory test passes, the guard's steady state places every instance, `[rollout of "worker"]` names no node short
  of memory (its CPU shortfall stays, for M336 task 3.7; design.md "Recorded decisions"), and no rollout case reports
  a violation missing from the base list (1.2).
  - Evidence (lead-developer, 2026-12-23, not committed): test constants B 478, T 322, headroom 1.19, rounding 64 MiB
    (m(2) = 1344) recorded red on the committed 1536Mi / 4 ("below the 2112 MiB required", `m341-35/red-memory.txt`),
    then the worker set to 1344Mi / 2: the memory tests pass. The guard stays red with the same 19 violations (same
    cases, instances and nodes) as before the change; the worker rollout is now short of CPU only on
    cca-deploy-worker-1 (1414 MiB free for 1344). `golangci-lint run ./integration/...` 0 issues, `gofmt` clean.
- [x] 3.2 `test/e2e/airflow_dag_load.sh` (D1): modes, sampling, judgement, cleanup, trap, `timeout` on every
  `cca exec`. Verify: the self-test from 1.3 passes, and `bash -n` and `shellcheck` are clean. Runs right after
  group 1, before group 2 (user decision 2026-12-20, design.md "Recorded decisions").
  - Evidence (lead-developer, 2026-12-20, not committed, never run against a cluster): `test/e2e/airflow_dag_load.sh`
    (modes `--single`, `--waves W --runs R`, `--workers`; 1 s node cgroup sampler; 5 s running-task count per hostname;
    judgement cleanup, OOM, run state, concurrency; cleanup limit 3600 s; trap `emergency_cleanup`; remote `timeout` on
    every `cca exec`; Redis queue through the worker's Python client). In `test/e2e`: `bash -n airflow_dag_load.sh`
    clean, `shellcheck -x airflow_dag_load.sh airflow_dag_load_selftest.sh` clean, `bash
    airflow_dag_load_selftest.sh` "all passed" (10 checks), `go test ./integration/ -run
    'AirflowDagLoad|AirflowContention' -count=1` ok. The node sampler body was also run locally against a fake cgroup
    tree (12 tab-separated columns). Untested until a cca-iso run: the ssh quoting of the sampler start, `celery
    inspect --json` parsing, `HOST_CPU_COMMAND`. Not done here (3.3): `design/TESTING.md`, `CI_GRAPH.md`.
  - Rework V1 (2026-12-20): run IDs carry a per-invocation stamp (`m341-<mode>-<YYYYmmddHHMMSS>-w<wave>-r<n>`), used when
    triggering and as the `PY_RUN_STATES` prefix, so a second invocation never meets the first one's runs or a
    DagRunAlreadyExists. A failed trigger is recorded in `trigger-failures.txt` (DAG, run ID, reason; `PY_TRIGGER` now
    reports each failing DAG), stops the load, still runs the cleanup (the EXIT trap pauses the DAGs) and fails with
    "trigger failed: DAG x run y (reason)". `judge_run_states` also requires `expected-runs.txt` (waves x runs x DAGs;
    DAG count in single mode) to equal the recorded runs: "N DAG runs recorded, M expected"; a missing count fails.
    `--waves` and `--runs` must be positive numbers. Checks: `bash -n` and `shellcheck -x` clean on both scripts, self-test
    13 checks all passed, `go test ./integration/ -run 'AirflowWorkerMemory|NodeMemoryShortfall|DefaultWorkloadsFit|
    AirflowDagLoad' -count=1 -v`: the DagLoad wrapper, NodeMemoryShortfall and the shortfall/missing-setting tests
    pass; the two intended red tests (`TestE2EAirflowWorkerMemoryCoversDeclaredConcurrency`,
    `TestE2EDefaultWorkloadsFitNodeCPUAfterPlatformReserve`) still fail. gofmt and `golangci-lint run ./integration/...`
    clean. Not run against a cluster.
- [x] 3.4 Rework before the rest of group 2 (user decision 2026-12-22, design.md "Recorded decisions"): V3 (the sampler
  uses the cgroup name `<service>-<id>`, with a self-test on a real `/api/status` record) and the time-boxed load
  (`--load-minutes`, replacing `--waves` and `--runs`). Verify: the new self-test cases are recorded failing first and
  then pass; `bash -n` and `shellcheck -x` clean; the Go wrapper passes.
  - Evidence (lead-developer, 2026-12-22, base 110cf781, not committed): `discover_workers` names instances
    `<service>-<id>` (`running_instance_rows`), used for the sampler, evidence files, `cca exec` and reports;
    `--workers` takes those names and fails on one that matches no running worker. `--load-minutes N` (default 15)
    replaces `--waves`/`--runs` (`load_pass_decision`, `run_timed_load`; run IDs `m341-load-<stamp>-p<pass>`;
    `expected-runs.txt` = passes attempted x DAGs, written before each pass). Sampler hard limit is now 9000 s plus
    the load time (9900 s by default). Red first: the self-test with its new cases on the unchanged script, 23
    failures, exit 1 (session scratchpad `m341-34/red.txt`; the worker case printed "no cgroup samples for
    15f44ea3ab"). Green: 36 cases, "all passed" (`m341-34/green.txt`). `bash -n` and, from `test/e2e`,
    `shellcheck -x` clean on both scripts. `go test ./integration/ -run
    'AirflowDagLoad|AirflowContention|AirflowWorkerMemory|NodeMemoryShortfall|DocCrossCheck' -count=1`: only the
    intended red `TestE2EAirflowWorkerMemoryCoversDeclaredConcurrency` fails. No Go file changed. Not run against a
    cluster: the load loop, `--workers` and the sampler with the new names are untested live.
  - Rework V4 (lead-developer, 2026-12-22, on 18134979, not committed): `fetch_node_samples` split every worker from
    each node's raw file, so the second node removed the first node's `samples-<worker>.tsv`. It now splits only the
    workers placed on the fetched node. Red first: 5 new cases fail, exit 1 (session scratchpad `m341-v4/red.txt`,
    "no cgroup samples for worker-aaa"). Green: 44 cases, "all passed" (`m341-v4/green.txt`; two nodes, one node, a
    silent node). `bash -n`, `shellcheck -x` and `go test ./integration/ -run 'AirflowDagLoad|AirflowContention'
    -count=1` pass. The fix itself was not run against a cluster.
- [x] 3.5 (lead-developer) The load check, V6 and V7 (design.md "Recorded decisions" 2026-12-23): the load driver in one
  long-lived process, the overlap from Airflow's own task times. Verify: new self-test cases recorded failing first, then
  passing; `bash -n` and `shellcheck -x` clean; the Go wrapper passes. The live proof is 4.3.
  - Evidence (lead-developer, 2026-12-23, on a2985074, not committed, never run against a cluster): one driver
    (`PY_LOAD_DRIVER`) polls every 2 s in slices (no new poll after 75 s, ends itself at 120 s; `cca exec` limit 180 s);
    `load_pass_decision` is pure Python; `PY_TASK_TIMES` and `worker_task_overlap` replace the live count. `cca exec`
    returns output only when the command ends, so each pass is also logged before its trigger to
    `/tmp/<run ID base>.passes` in the scheduler container, which the check reads after a failed slice (unreadable:
    expected count unknown). The first failed slice ends the load. The driver refuses to trigger a paused DAG. Red
    first: 30 failures on the unchanged script (session scratchpad `m341-35/red.txt`). Green: 62 cases, "all passed";
    `bash -n` and `shellcheck -x` clean; `TestE2EAirflowDagLoadJudgementReadsTheEvidence` passes.
- [x] 3.3 Documentation: `design/TESTING.md` (the hand-run check, how to run it, what it changes) and
  `design/graphs/CI_GRAPH.md` (the script and its self-test). Verify: `go test ./integration/ -run 'DocCrossCheck'
  -count=1` passes.

## 4. Main-session verification (after each hand-back)

- [x] 4.1 Run the tests and lint myself, not from the report: `gofmt -l`, `golangci-lint run ./integration/...`,
  `go test ./integration/ -count=1`, `shellcheck` on both scripts. Record the results.
  - Evidence (main session, 2026-12-20, after the group 1 + 3.2 hand-back, uncommitted tree on 56e81c6c):
    `gofmt -l integration/` empty; `golangci-lint run ./integration/...` → 0 issues; `bash -n` and `shellcheck -x`
    (from test/e2e) clean on both scripts. `go test ./integration/ -count=1` → FAIL with exactly three red tests, all
    expected: `TestE2EAirflowWorkerMemoryCoversDeclaredConcurrency` (M341 red first, 1536 < 2432 MiB),
    `TestE2EDefaultWorkloadsFitNodeCPUAfterPlatformReserve` (M336 red, base list of 1.2) and
    `TestE2EWorkloadStartupWindowHoldsApplicationAttempts` (M336 red first, webserver timeout not declared).
    Passing: `TestAirflowWorkerMemoryShortfallReportsRequiredMemory`, `TestAirflowWorkerMemoryMissingConcurrencyNamesSetting`,
    `TestNodeMemoryShortfallReportsFreeMemoryPerNode`, `TestE2EAirflowDagLoadJudgementReadsTheEvidence`.
- [x] 4.2 Read the implementation against every requirement and scenario in the spec, and look for reachable cases
  the spec or tests missed. Record the findings here.
  - Round 1 (main session, 2026-12-20), after the group 1 + 3.2 hand-back:
    - **V1, fixed (High): a second run of the check on the same cluster judges the previous run's DAG runs.** Run IDs
      are fixed (`m341-waves-w1-r0` ...; `airflow_dag_load.sh` `run_waves`/`run_single`). Airflow refuses a duplicate
      run ID per DAG (`DagRunAlreadyExists`); the trigger failure is not checked (`| tail -n 1`, no `set -e`), and
      `PY_RUN_STATES` selects `m341-<mode>%`, so it reads the old runs. Tasks 2.3, 2.4 (three runs) and 4.3 all run
      the check on cca-iso in turn: from the second run on the result comes from stale runs. Fix: a per-invocation
      stamp in the run IDs; a failed trigger fails the check; `judge_run_states` requires the expected number of runs
      (waves × runs × DAGs, or DAGs in single mode), with a self-test case for fewer runs than triggered.
    - **V2, fixed (Medium): the unplaced-instance message gives free CPU after the platform reserve, but the scheduler
      sees 2000m.** `describeUnplacedInstance` subtracts from the workload budget (1400m / 1800m). In the base list,
      `scheduler-surge-1` (500m, 1536 MiB) shows worker-1 at "350m / 1222 MiB", so CPU reads as a blocker too, while
      the scheduler sees 550m free there and memory alone blocks it. D4 asks for a message that makes a memory
      shortfall readable. Fix: report what the scheduler sees (capacity minus placed requests) and, separately or
      labelled, the budget figure.
    - Checked, no finding: m(c) arithmetic (m(4) = 2432, m(8) = 3840 by hand); the guard's CPU rules and test name
      unchanged; judgement order cleanup → OOM → run state → concurrency; a worker with no samples fails (empty
      per-instance files are removed, then "no cgroup samples"); every `cca exec` under `timeout`; Redis through the
      worker's Python client; hostnames: 2.5 recorded `TaskInstance.hostname` = instance ID, which `hostname` in the
      container prints, and a mismatch fails loudly ("ran at most 0 tasks"), not silently.
  - Round 2 (main session, 2026-12-20), after the V1/V2 rework: V1 and V2 verified fixed in the code.
    - V1: `RUN_ID_BASE` = `m341-<mode>-<stamp>` is used for every trigger and as the `PY_RUN_STATES` prefix;
      `trigger_runs` records each failed trigger (also a failed `cca exec` with no Python output) and stops the load,
      while `run_load` still drains and runs the verified cleanup; `judge_run_states` fails on a trigger failure, a
      missing expected count, or recorded ≠ expected runs. The three new self-test cases were recorded failing
      (`v1-red.txt`: PASS where FAIL was wanted) and pass now (13 checks).
    - V2: per node the message gives what the scheduler sees free (capacity − placed CPU, advertised − placed memory),
      the short resource(s), and the budget-free CPU separately; the updated unit test failed on the old message
      (`v2-red.txt`) and passes now.
    - Rerun myself: gofmt clean, `golangci-lint run ./integration/...` 0 issues, `bash -n` and `shellcheck -x` clean,
      `go test ./integration/ -count=1` → the same three expected red tests only (M341 memory, M336 guard, M336
      startup window). 4.2 stays open: it is repeated after the 3.1 hand-back.
  - Round 3 (main session, 2026-12-20, from the first live run, 2.2): **V3 (High), open, rework not yet approved
    by the user.** `discover_workers` takes `.id` from `/api/status`, which is the short instance ID
    (`15f44ea3ab`, `"service":"worker"`), and passes it to `start_node_sampler`. The cgroup directory is
    `/sys/fs/cgroup/ccattler/worker-15f44ea3ab` (service-id; also the container hostname), so the sampler's
    `[ -r "$directory/memory.current" ] || continue` skips every worker and `/tmp/m341-sampler.tsv` stays empty on
    both nodes. Impact: no memory, OOM or CPU evidence; `judge_oom_kills` fails "no samples" (it does not pass on
    empty data). The self-test missed it because its fixtures assume the full name. Fix direction: sample
    `<service>-<id>` (or the recorded hostname), and a self-test fixture shaped like the real `/api/status`
    record. Evidence: `status-worker-fields.sh` output, node `ps` showing the sampler argument `15f44ea3ab`, the
    `find /sys/fs/cgroup/ccattler` listing. Other paths seen working live: status fetch, hostname via `cca exec`,
    unpause, trigger (no trigger failures), backlog poll, running-tasks count (prints only hosts with running
    tasks), host CPU sampling. Cleanup, drain and the judgement are to be read from the 2.2 run log.
  - Round 4 (main session, 2026-12-22), after the 3.4 hand-back: **V3 fixed in the code; live proof is the next 2.2
    run.** Rerun myself: self-test 36 cases pass; the same self-test on the 110cf781 script gives 23 failures;
    `bash -n` and `shellcheck -x` clean; the 3.4 Go selection fails only on the intended red memory test. Every use of
    the worker and scheduler names read: all take `<service>-<id>`, which `parseExecArgs` accepts. No finding.
    Subagent's burst risk (a slow scheduler hides a new pass from the backlog): not seen live, the 2.2 log shows the
    tasks at the first poll after each trigger; an overrun drain fails the cleanup check, not silently. `--workers` on
    a subset counts only those slots: not used in group 2, where 2.4 runs with one worker instance.
  - Round 5 (main session, 2026-12-22, from the live 2.2 run): V3 proven live (both node samplers wrote about 1700
    samples). **V4 (High), fixed: with workers on two nodes the first worker's samples were deleted.**
    `fetch_node_samples` split every node's file for all workers, so node 2 emptied and removed worker 1's file; the
    check could only fail. Missed in round 4 ("No finding"), and by a self-test with one node. Fixed by splitting only
    the workers placed on the fetched node. Verified: 44 self-test cases pass, 5 fail on 18134979, lint clean, Go
    wrapper ok, and the fixed functions replayed on the live evidence judge both workers.
  - Round 6 (main session, 2026-12-23), after the 3.5 and 3.1 hand-back: no finding. Rerun myself: self-test 62 cases
    pass, 30 failures with the old script; `bash -n`, `shellcheck -x`, `gofmt` and `golangci-lint` clean; the memory test
    passes on 1344Mi / 2. The guard's violations are the known ones (scheduler rollout memory, webserver rollout CPU,
    worker rollout); the worker rollout is short of CPU only on cca-deploy-worker-1. Read: pass logged before it is
    triggered, first bad slice ends the load, driver ends itself below the `cca exec` limit, overlap ends before starts at
    equal times. Not proven until 4.3: the driver against a real Airflow, and whether it keeps the slots busy.
  - Round 7 (main session, 2026-12-24), after 4.5 and 3.3: no finding. The new figures and the documentation match the spec
    and the recorded runs; m(1), m(2), m(4), m(8) checked by hand (960, 1344, 2176, 3840). Lint 0 issues;
    `go test ./integration/`: only the two M336 tests are red.
- [x] 4.3 Verification run on cca-iso: apply the corrected `airflow.cca` (it rolls the workers one at a time: record
  that both new workers are placed). Then run the DAG-load check (15-minute load). Expected PASS: every run succeeds, 0 OOM
  kills on both workers, concurrency reached. Record the per-worker report and the host CPU.

  - 2026-12-23 18:02-18:27, workers at 1344Mi / 2, DNS build of e487ebed, output in
    `~/ccattler-handoff/m336/iso-cluster/exp-m341/4.3/`: **PASS.** 7 passes, 63 of 63 runs `success`, no failed task, 0 OOM
    kills, cleanup all zero, host CPU 52.5 % average, 60.9 % peak. The configuration stays applied, 16/16 running.

    | Worker | Node | Peak working set | p99 | Limit | CPU average | Throttled | Both slots busy |
    |---|---|---|---|---|---|---|---|
    | worker-6f9a9692a5 | worker-2 | 1184 MiB | 1048 MiB | 1344 MiB | 766m | 69.7 % | 63 s |
    | worker-ccccfdb51c | worker-1 | 1213 MiB | 1043 MiB | 1344 MiB | 792m | 83.8 % | 68 s |

  - The workers were stopped before the new ones started, not rolled one at a time: a rolling update lacks CPU (M336 3.7).
  - The reworked check works live (V6). V7 is only partly solved: 7 passes instead of 3 to 5, but both slots still ran tasks
    together for only about 65 s. The workers are at their CPU limit much of the time.
  - **Open, user decision: the margin is smaller than approved.** The peak is 1213 MiB, not the 1094 MiB of the sizing
    run, so T for c = 2 is 368 MiB, above the 322 used. 1344 MiB is 1.11 x this peak; the approved factor 1.19 would ask
    for 1472 MiB. The largest size that leaves memory for a worker rollout is 1379 MiB. The memory test still uses 322
    and passes; it must not be cited as proof of the margin until this is decided.

- [x] 4.4 (main session) The 45-minute load on cca-iso at 1344Mi / 2, judged by the user's rule (design.md, last recorded
  decision). Report per worker: peak memory, OOM kills, failures, how long two tasks ran at once, CPU throttling.
  - 2026-12-23 19:06-19:58, no setting changed (`cca diff` 0 changes before and after), output and scripts in
    `~/ccattler-handoff/m336/iso-cluster/exp-m341/4.4/`: **accepted by the user's rule.** 20 passes, 180 of 180 runs
    `success`, no failed task, 0 OOM kills, cleanup all zero, host CPU 55.9 % average, 66.0 % peak.

    | | worker-6f9a9692a5 (worker-2) | worker-ccccfdb51c (worker-1) |
    |---|---|---|
    | Peak working set of 1344 MiB | **1250 MiB** | 1117 MiB |
    | p99 / median with both slots in use | 1106 / 782 MiB | 1068 / 777 MiB |
    | Both slots in use (Celery log) | 2811 s | 2809 s |
    | One slot / none, between first and last task | 35 s / 23 s | 44 s / 11 s |
    | Tasks run; median slot time | 738; 6.9 s | 722; 7.1 s |
    | Two tasks in Airflow's `running` state | 150 s | 138 s |
    | CPU average / share of periods throttled | 867m / 72.1 % | 900m / 88.5 % |

  - The peak is within the 1274 MiB set beforehand, and two-task use is far above the 5 minutes. It did not climb with
    time: the highest value came after 11 minutes; per quarter hour 1250, 1126, 1119, 1236 and 1104, 1110, 1117, 1100 MiB.
  - Each task holds a slot for about 7 s but is `running` in Airflow for about 1.3 s; the rest is process start and end,
    which also uses memory. So the statement in 2.4 (V7) and 4.3 that the slots were mostly idle was wrong for 4.4's
    kind of load: Airflow's times understate slot use. The 2.4 and 4.3 runs were not re-evaluated.
  - **The measured margin is now 7 % (1344 / 1250 = 1.075), not 11 %.** On worker-2 total memory, file cache included,
    touched the limit once (`memory.peak` 1344) without a kill.
  - CPU: both workers ran near their one-CPU limit, which slows and staggers tasks. More worker CPU (M336 3.7) can change
    the peak, so this load is repeated after any change of the worker's CPU.
- [x] 4.5 (lead-developer, when M341 resumes after M348) Correct the figures to the largest measured peak: T = 386 MiB
  ((1250 - 478) / 2), headroom factor 1.07, so m(2) = 1344 with 64 MiB rounding. In
  `integration/airflow_worker_memory_test.go`, the spec's 1.19 and the comment in `airflow.cca`. The test is still red
  on 1536Mi / 4.
  - 2026-12-24: done. On 1536Mi / 4 the test fails with "below the 2176 MiB required"; on 1344Mi / 2 it passes.

## 5. Closing (after M336's task 2.5 rerun and M339, per D5)

- [ ] 5.1 Lint and the full unit tests: `gofmt -l .`, `golangci-lint run ./...`, `go test ./... -count=1`. Record the
  results.
- [ ] 5.2 Independent review (CLAUDE.md): `code-reviewer` (Opus, effort high) on the M341 diff against this change,
  plus the patterns review against design/Anti-pattern.md and its references (anti-patterns, GoF patterns, data
  structures and algorithms). Record each finding as fixed or rejected, with one line of reasoning. At most two
  rounds, stopping after each for the user's go.
- [ ] 5.3 The closing full Deploy Testbed run, shared with M336 and M335 (D5). Its job summary says `full run`.
  Record the run ID.
- [ ] 5.4 After 5.3, and with the user's approval at that time, the DAG-load check once on the deploy cluster.
  Expected PASS. Record the report.

## Workflow follow-up

- Archive the change (syncing its spec) when M341 is released; release through `scripts/release.sh`.
- Remove the cca-iso cluster and its NFS export only when the user authorizes it.
