# Design

## Context

See proposal.md (Why) for the failure. The constraints that shape the approach:

- **The limit is the request.** The worker's `memory 1536Mi` becomes both the scheduler's placement request and the
  container's `memory.max` (runtime-invariant-flows.md §10, "Resource Limit Effective/Desired Fallback"; unchanged
  by this change). More memory per worker means more placement room per worker.
- **Node memory.** Each deploy VM (4096 MB) advertises 3142 MiB: its total minus max(768 MiB, total / 10)
  (`agent/capacity.go`). The default workloads request 6848 MiB of the 9426 MiB total. Airflow alone requests 6400:
  metadata-db 512, redis 256, webserver 1024, scheduler 1536 and two workers at 1536.
- **Rollouts start the new instance before stopping the old one** (user decision, no-outage rollouts). A worker
  rollout needs one node with room for one more worker. M336's guard (`integration/node_cpu_budget_test.go`, work in
  progress) runs the production scheduler on the default workloads. On the committed files it already reports
  `worker-surge-1 was not placed` and `scheduler-surge-1 was not placed`.
- **Where the memory goes.** Celery prefork runs one child process per concurrency slot. In Airflow 2.10 each task
  forks an `airflow task supervisor` from that child, and the supervisor forks the task runner. In 2.5 the killed
  supervisors held about 230-250 MB anonymous and 50 MB file memory each. After the load, an idle worker held 762
  and 866 MiB, page cache included. The scheduler peaked at 852 of 1536 MiB with no kill.
- **The isolated cluster cca-iso** (3 × 2 vCPU / 4 GiB, the same workloads; `~/ccattler-handoff/m336/iso-cluster/`)
  is where M336's 2.2 and 2.5 ran. It stays the place for experiments that change workload state. The deploy VMs stay
  shut down until the closing run (approval 7).

## Goals / Non-Goals

**Goals:** a measured worker size (memory and concurrency) that runs representative DAG activity without OOM kills
and fits the deploy nodes, including during a worker rollout; a check that proves it by running DAGs; a build-time
test that keeps memory and concurrency coupled.

**Non-Goals:** worker CPU (M336, task 3.7); the scheduler's and webserver's sizes; making DAG load part of every
Deploy Testbed run; reducing Airflow's per-task memory through other Airflow settings. That last one is not needed
if a sized configuration fits. D2 says what happens if none fits.

## Decisions

### D1: A hand-run DAG-load check, derived from the 2.5 scripts

`test/e2e/airflow_dag_load.sh` mirrors M336's `airflow_startup_contention.sh`: the same node access (`node_ssh.sh`,
`vmherd ssh`), the same environment overrides (`CTRL_NODE`, `CTRL_IP`, `VMHERD_DIR`, ...), deploy-cluster
defaults, an `--output-directory`, PASS or FAIL with a non-zero exit, and never in CI. It folds the four 2.5 scripts
into one:

- **Driving Airflow.** Python inside the scheduler container (`cca exec`), as `airflow-2.5-ctrl.sh` does:
  `DagModel.set_is_paused` and `trigger_dag` with run IDs `m341-<mode>-w<wave>-r<n>`, and state counts from the
  metadata DB. Airflow has no API basic auth in this workload, and the CLI is slower per call.
- **Sampling.** A sampler on each worker's node, every 1 s: the worker cgroup's `memory.current`, `memory.peak`,
  `memory.stat` (`anon`, `inactive_file`), `memory.events` (`oom_kill`) and `cpu.stat`. The 2.5 sampler read every
  5 s and no memory; 1 s is cheap for six files and catches short peaks. Working set = `memory.current −
  inactive_file`, the cAdvisor definition Kubernetes uses for eviction.
- **Concurrency reached.** Every 5 s the scheduler-container helper counts running task instances per hostname. The
  check passes the load only when each worker's maximum reaches the declared concurrency. Otherwise it reports "load
  not valid for concurrency N" and fails, like M336's "load too light".
- **Modes.**
  - `--single`: one run per DAG, sequentially, on an idle cluster. It confirms each DAG succeeds without load. A DAG
    that fails there is dropped from the set and recorded.
  - `--waves W --runs R` (default 3 × 3, 180 s apart, as in 2.5).
  - `--workers` lists the worker instances to sample (default: every running `worker` instance).
- **Judgement**, in this order:
  1. cleanup is always verified;
  2. any `oom_kill` increase fails, even when every run succeeded;
  3. any run not in success fails;
  4. concurrency not reached fails.

  The report gives per worker: peak memory, peak working set, limit, OOM kills, average and peak CPU, and throttled
  %. It also gives the host CPU of the experiment host when the check runs on cca-iso (approval 7 requires it next
  to every contention measurement).
- **Cleanup**: pause all, wait (limit 3600 s) until no run or task is active, then verify the Airflow DB, Celery
  `inspect active/reserved/scheduled`, and the Redis queue length (via the worker's Python Redis client:
  `redis-cli` through `cca exec` hung in 2.5, unexplained).
- **Self-test** `airflow_dag_load_selftest.sh`: offline judgement over recorded samples (the four failure scenarios
  in the spec), run in CI by a Go wrapper. This is the same pattern as `airflow_startup_contention_selftest.sh`.

*Alternatives:*
- A check group in every full Deploy Testbed run. Rejected for now: it adds 20-30 minutes and load that M336's
  checks and timings were not designed around. It can be proposed separately once this check has a record.
- Keeping the 2.5 scripts outside the repo. Rejected: M336's 2.5 rerun and later sizing need a reviewed,
  reproducible check.

### D2: Sizing rule

**Sizing runs on cca-iso** (tasks.md group 2):

- The worker service is temporarily at `instances 1` and `memory 2560Mi`, so the limit does not cap what is measured.
  One worker of 2560 fits beside Redis and the small workloads on a worker node.
- Concurrency c ∈ {2, 3, 4}, one run each, with the representative waves. The default 3 × 3 kept the backlog above
  50 tasks in 2.5, so every slot stays busy.
- **Baseline B** = the worker's working set after start and one `--single` pass, idle.
- **Per-task amount T** = the largest (peak working set(c) − B) / c over the three runs. This is conservative: it
  takes the worst slot cost, not the average.

**Rule:**

- Memory limit **m(c) = 1.25 × (B + c × T)**, rounded up to a multiple of 128 MiB.
- The chosen concurrency is the **highest c ∈ {4, 3, 2}** for which, with workers at m(c), M336's capacity guard
  places every instance in the steady state and in the worker rollout, and no other rollout case gets a new
  violation.
- The user approves the values before they are committed (the M336 pattern: measurement first, user decision on the
  requests).
- **If no c ≥ 2 fits, the work stops and goes back to the user** with the measured table. Options then include
  concurrency 1, larger deploy VMs (an infrastructure change), fewer default workloads, or a different Airflow task
  execution setting. None is chosen in advance.

*Why 1.25:* the kernel kills at the limit. The sizing runs sample at 1 s but still miss sub-second peaks, and stock
example DAGs are small. Kubernetes guidance for memory limits is a measured working set plus a margin of the same
order.

*Alternatives:*
- Fixed concurrency 4 with memory raised to fit: no node has room even for today's worker rollout.
- Concurrency lowered without measurement: ruled out by the user.
- Celery `worker_autoscale`: concurrency would vary with load, and memory cannot be sized for it without measuring
  its maximum anyway.
- `worker_max_memory_per_child`: Celery recycles a child after its task. It does not stop the OOM kill during the
  task.

### D3: A build-time test couples memory to concurrency

`integration/airflow_worker_memory_test.go`:

- `TestE2EAirflowWorkerMemoryCoversDeclaredConcurrency` reads the worker service of `test/e2e/workloads/airflow.cca`.
  It requires `AIRFLOW__CELERY__WORKER_CONCURRENCY` to be declared, and requires
  memory ≥ m(concurrency) with B and T as named constants.
- The constants' comments name the sizing runs (date, Airflow 2.10.5, the DAG set) and call them testbed assumptions.
- `TestAirflowWorkerMemoryShortfallReportsRequiredMemory` unit-tests the arithmetic at its boundary.

B and T are written only after the sizing runs. Until then the test exists with the formula and is recorded red
against the committed 1536Mi / 4 using the 2.5 figures as provisional bounds. The final red-first record uses the
measured constants.

*Alternative:* none cheaper. The milestone exists because nothing tied memory to concurrency; the workload's comment
alone did not.

### D4: The capacity guard names memory

M336's guard already counts unplaced instances as violations, but it does not say why. It is extended:

- `placedWorkload` gains the memory request in MiB.
- For each unplaced instance, the violation states its CPU and memory requests and each node's free CPU and memory
  after the instances placed there. That makes a memory shortfall readable.
- `TestNodeMemoryShortfallReportsFreeMemoryPerNode` unit-tests that message.
- The guard's name stays `TestE2EDefaultWorkloadsFitNodeCPUAfterPlatformReserve`, which M336's spec names.

The guard file is M336's uncommitted design. Its CPU rules (reserves 600m / 200m) are not touched. M341 adds only
the memory reporting and its own expectations: steady state and worker rollout fit, nothing worse elsewhere.

*Alternative:* a separate memory guard. Rejected: it would duplicate the production-scheduler placement M336
already builds, and placement decides memory and CPU together.

### D5: Order, closing run and release (for the user to confirm)

- **Implementation:** the tests (red first), the check and its self-test. Then the cca-iso single-run, red-first and
  sizing runs, the user's choice, the corrected workload, and the cca-iso verification run.
- **M336** then reruns its task 2.5 with this check on the corrected workers and chooses the CPU requests.
- **Master cannot pass CI** until M336's red guard is green: the worker CPU (3.7) and the allocation fix (3.4) both
  wait on M341. So M341 cannot be released on its own run.
- **Proposed:** one full Deploy Testbed run closes M341, M336 and M335 together, after M339, as D4 of M336 already
  does for M335.
  - After that run, the DAG-load check runs once by hand on the deploy cluster. It changes workload state there, so
    that run is approved separately at the time.
  - The releases follow the release process; whether as one bundle is decided at release.

## Failure cases

| Case | What happens |
|---|---|
| A DAG fails in `--single` mode | Dropped from the representative set; the reason (task log) recorded in tasks.md; the set must keep at least five DAGs, else stop and ask |
| A sizing run OOM-kills at 2560Mi | The run is invalid for sizing; recorded; the next run raises the temporary limit to what still fits one node (3142 − placed) or stops and asks |
| No c ≥ 2 fits the guard | Stop; measured table to the user (D2) |
| The worker at `instances 1` is not placed during sizing | Placement on cca-iso is checked before each run; if needed, scale small workloads as in `reorder-small-workloads.sh`; recorded |
| Cleanup times out (3600 s) | The check fails, the DAGs stay paused; remaining runs and tasks reported; nothing is deleted from the Airflow DB |
| `cca exec` hangs | Every `cca exec` in the check runs under `timeout` (as the M336 check bounds its load); a hang is a FAIL with the command named |
| The check is interrupted | Trap: stop samplers, pause all DAGs, print what may still be active |
| Applying a sizing copy of airflow.cca leaves an old value (M244) | Sizing copies only change values that the base file declares (instances, memory, concurrency), never remove a line; each run verifies the worker's environment and `memory.max` before starting |

## Store keys

The change writes no store key. The check reads `/api/status` and the instance facts under `observed/instance/`
through the admin API, as M336's check does. It changes cluster state only through `cca apply` of a sizing copy of
the workload, on cca-iso. On the deploy cluster it changes only DAG state inside Airflow. No controller or agent
output changes, so the change budget and etcd transaction limit are not affected.

## Risks / Trade-offs

- [Stock example DAGs are small] → They are the representative load the user approved for 2.5. The 1.25 headroom
  and the per-slot maximum (not the average) cover heavier tasks within reason. Real DAGs are outside the testbed's
  scope.
- [A lower concurrency halves worker throughput] → The deploy testbed runs no DAGs today. The check proves the
  chosen concurrency is actually reached and succeeds.
- [The sizing worker at `instances 1` places differently than two workers] → Memory per worker is independent of the
  instance count. The verification run uses the real two-worker configuration and must pass.
- [M336's guard file is uncommitted design work] → M341 changes only the reporting and adds its expectations. M336's
  reviewers see both in the shared closing review.
- [cca-iso shares the host with cca-docs] → Host CPU is recorded with every run (approval 7). Memory measurements are
  per cgroup and do not depend on host contention.

## Migration Plan

Workload-file change only. A running cluster picks it up through `cca apply` of `airflow.cca`, which rolls the
workers one at a time. That rollout is exactly the case the guard checks. Rollback: apply the previous file.

## Recorded decisions (2026-12-20, the user)

- **Approved** as proposed: "approved, record the webserver memory as an observation". This covers D1–D5, the cca-iso
  experiments of tasks.md group 2 (copies of `airflow.cca` through `cca apply`, including one worker at 2560Mi), the
  hand-run check staying out of Deploy Testbed runs, and the closing full run shared with M336 and M335 after M339.
- **Webserver memory:** its 1024Mi `memory.peak` = `memory.max` in M336's 2.5 run (no kill) is recorded as an
  observation in milestones.md Phase 341. It is not filed and not in M341's scope.
- **Task order (2026-12-20, the user: "yes, move 3.2 ahead and record it"):** tasks.md 3.2, the DAG-load check script
  with its passing self-test, runs right after group 1 and before the cca-iso runs of group 2, which use the check.
  This matches D5's order. Tasks 3.1 (the corrected workload) and 3.3 (documentation) stay after the sizing
  approval (2.5). The task numbers are unchanged.
- **Run IDs carry a per-invocation stamp (2026-12-20, the user: "yes, send V1 and V2 back for rework"):** D1's run
  IDs `m341-<mode>-w<wave>-r<n>` become `m341-<mode>-<stamp>-w<wave>-r<n>`, a failed trigger fails the check, and the
  judgement requires the expected number of runs (main-session verification V1, tasks.md 4.2). Without the stamp a
  second invocation on the same cluster judged the first one's runs.
- **Sizing judges the worker rollout on memory only (2026-12-20, the user: "yes, judge on memory only and record
  it"):** with V2's message the guard shows the extra worker of a rollout is also short of CPU on every node (it
  requests 1000m; the scheduler sees 700m, 550m and 300m free). So no memory and concurrency choice can satisfy D2's
  "the guard places every instance in the worker rollout" while the worker CPU request is unchanged, and that request
  is M336's task 3.7. For tasks.md 2.4 and 3.1 a candidate fits when the steady state places every instance, no node
  is short of memory for the rollout's extra worker, and no other case gets a new violation. The rollout's CPU
  shortfall is recorded and left to M336 3.7; M341 does not change any CPU request.
- **V3 rework and a time-boxed load (2026-12-22, the user: "approved, send the sampler fix and use the 15-minute
  load"):** (1) finding V3 (tasks.md 4.2) goes back for rework. (2) The 3 x 3 waves of D1 and D2 are replaced by a load
  of about 15 minutes, because every task takes about 40 s and 3 x 3 (about 800 tasks) needs 1.5-2 h per run and more
  than the 3600 s drain limit with one worker at concurrency 2.
  - How: the check triggers one pass (one run of every DAG in the set) at the start, and another whenever the task
    backlog has fallen to the workers' total slots, until 15 minutes have passed. Then it triggers nothing more and
    waits for every triggered run to finish. `--load-minutes N` (default 15) replaces `--waves` and `--runs`.
  - The first pass always completes, so every DAG runs under load at least once. By estimate (about 89 tasks a pass) one
    worker needs about 30 minutes for it at concurrency 2, and about 20 at 3.
  - Unchanged: the judgement and its order, the 1.25 margin, m(c) and the selection rule.
  - Accepted risk: a memory peak that appears only after a long time under load can be missed.
- **Worker size (2026-12-23, the user: "Go"):** concurrency 2 at 1344 MiB. No c >= 2 fitted D2's rule: at c = 2 it asks
  for 1408 MiB and the freest node has 1350 free for a worker rollout. 1344 is 1.198 x (B + 2T) with B = 478 and
  T = 322 MiB, and 1.23 x the measured peak (1094). So the headroom factor becomes 1.19 and the result is rounded up to
  64 MiB instead of 128: m(2) = 1344. The memory test and the spec use these values. Alternative not taken: larger VMs.
- **Load check rework (2026-12-23, the user: "Go", same message):** V6, the check counted running tasks with a new
  Python process per count (11-18 s or more for each) and missed short overlaps. V7, polls and triggers cost the same, on
  a scheduler limited to half a CPU, so the backlog was often empty and the workers idled about half the time.
  - One driver process in the scheduler container polls and triggers. It runs in slices shorter than the `cca exec`
    limit, so a hang stays bounded. It triggers the next pass when fewer than twice the total slots are scheduled,
    queued or running, with at most three passes unfinished, so a slow scheduler is not flooded.
  - The overlap comes from the start and end times and hostname in Airflow's database, read once after the load. The live
    count is removed. A retried task keeps only its last times, so the overlap can be too low, never too high.
  - The report adds, per worker, how long all its slots were busy. It is reported, not judged.
  - The order of the judgement, the 15 minutes and the DAG set are unchanged.
- **Margin decision by a 45-minute load (2026-12-23, the user: "Approved on both"):** the current size (1344 MiB, two
  tasks) is not changed during the test. "If there are no kills or failures and peak memory stays close to the observed
  1213 MiB, accept the current size for this test workload, document the measured 11% margin, and correct the sizing
  figures. This is an explicit acceptance of a smaller margin". If memory climbs materially above that peak or a task is
  killed: one task per worker. No memory beyond the update budget. "If the two-task concurrency period is again too short
  to exercise the workload meaningfully, call the result inconclusive rather than treating it as a pass."
  - Limits set by the main session before the run started, reported to the user: "close" is a peak of at most 1274 MiB
    (5 % above 1213) on each worker; "meaningful" is at least 5 minutes in total, per worker, with both slots holding a
    task process (`airflow task supervisor`, counted every 2 s, so the task's startup counts too). Airflow's own task
    times are reported next to it.
  - Result (2026-12-23): the rule is met, so 1344 MiB with two tasks is accepted for this test workload, with a measured
    margin of 7 % above the highest peak (1250 MiB). It is an accepted small margin, not proof of headroom under other
    workloads.
  - Figures corrected with that peak (2026-12-24): 386 MiB per task, (1250 - 478) / 2, and factor 1.07 replace 322 and 1.19.
