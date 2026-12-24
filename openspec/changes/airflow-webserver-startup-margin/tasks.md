# Tasks

Milestone M336. The motivation is in proposal.md.

- **Requirements:** specs/deploy-test-runs/spec.md.
- **Decisions:** design.md D1–D4.
- **Base commit:** the commit that adds this change.
- **Evidence:** each ticked task records its evidence under its checkbox: the command and its result, a commit, or a
  run ID.

Who does what (CLAUDE.md):

- **The `lead-developer` subagent** (Sonnet, effort medium) implements groups 1 and 3 with `openspec-apply-change`.
- **The main session:**
  - writes the records (group 0);
  - runs the contention measurements on the deploy cluster (group 2), because they need the testbed and the
    user-approved workload restarts;
  - verifies after each hand-back (group 4);
  - runs the closing checks (group 5) and handles the reviews.
- **The user** pushes and dispatches the Deploy Testbed run.

Rules:

- **Run 50639280033 stays recorded as failed.** It is never rerun or overwritten.
- **No rerun until green.** A contended start that fails is a result. A check that fails and then passes without a
  change is recorded as a test bug.
- **The contention check changes nothing but the restarts.** No resource limit or Airflow setting is changed on the
  cluster by hand. Each candidate configuration is applied only through the workload file and `cca apply`.

## 0. Records (main session, before apply)

- [x] 0.1 milestones.md, Phase 336: link `openspec/changes/airflow-webserver-startup-margin/` and set the status to
  "proposal in review, not approved for implementation".
  - Verify: `grep -n "airflow-webserver-startup-margin" milestones.md` finds the link, and
    `openspec validate airflow-webserver-startup-margin --strict` passes.
  - Evidence (main session, 2026-12-20): the link and status are in the M336 header and the Phase 336 closing line,
    and the index row says "proposal in review, not approved for implementation". `openspec validate
    airflow-webserver-startup-margin --strict` → "Change 'airflow-webserver-startup-margin' is valid".
- [x] 0.2 The user approves the proposal, specs and design (D1–D4), including the contention check's restarts and
  CPU load on the deploy cluster (D2), and answers D4's open question. Record the date and the user's words here.
  - Evidence (2026-12-20), the user: "Approve M336 for implementation, including the deploy-cluster contention test.
    Approve D4: one full Deploy Testbed run can close both M336 and M335." "Implementation and testing are approved.
    Push and release are not yet authorized."
  - D1 is fixed at 1000m with an explicit 120 s timeout, and D2 has additional requirements. Both are quoted in
    design.md, "Recorded decisions".
- [x] 0.3 Open with the user: the requirement that "the resource-budget checks must continue to verify that this
  configuration fits the actual deployment, including required platform overhead". No such check exists today, and
  placement reserves no CPU for the platform (design.md, "Recorded decisions"). Record the answer here. Task 3.3
  depends on it.
  - Answer (the user, 2026-12-20): "Approve A in M336 and file B as a separate product bug milestone".
    - A per-node check: requests on node + reserve ≤ capacity, for the complete expected placement, plus a
      supplementary cluster-wide check.
    - Budgets: ctrl 600m reserve / 1400m for workloads, workers 200m / 1800m, recorded as testbed assumptions.
    - "The guard must reject the current configuration until its workload allocation or placement is corrected. Do
      not weaken the reserve."
  - Recorded in design.md D5 and in the spec's new capacity requirement. B is filed as M338 in milestones.md.
- [x] 0.4 Open with the user:
  - how the guard derives "the complete expected placement" (D5 proposes running the production scheduler, plus a
    rollout surge);
  - which correction of allocation or placement to make (D5 arithmetic: 50m of slack at 1000m);
  - the correction of the spec scenario "Growing the probes to fit a larger timeout breaks the deadline" (it holds
    only above 245 s).
  - Answer (the user, 2026-12-20): "approve the real-scheduler guard with rollout surge, measure the Airflow workers
    before selecting the resource fix, correct the 245-second boundary, and proceed with the pre-fix contention
    test." The details are in design.md, "Recorded decisions, second round".
  - The correction of allocation or placement is chosen after 2.4. "Do not change the workload configuration yet."
  - The spec scenario is corrected, and the change is still strict-valid.
- [x] 0.5 Third-round decisions recorded (user, 2026-12-20, after the 500m baseline), in design.md "Recorded
  decisions, third round": D2 kept as a regression check with its limitation stated; D3 allowance 90 s, boundary
  215/216 s; metadata-db and Redis declared stateful first; worker requests not lowered without measured job load;
  2.2 approved as a diagnostic on the isolated test cluster. No push or release approval.

## 1. Tests first (lead-developer)

- [x] 1.1 Write `TestE2EWorkloadStartupWindowHoldsApplicationAttempts` and
  `TestStartupWindowViolationsFlagOversizedApplicationTimeout` in `integration/`, next to M335's guard (design D3).
  The cases:
  - the Airflow webserver without the timeout setting is flagged, naming the service and the setting;
  - timeout 120 s with today's probes fits (370 s ≤ 600 s);
  - timeout 240 s does not fit (2 × 300 + 10 = 610 s > 600 s), naming the two-attempt time and the window;
  - raising the failure threshold so that 240 s fits makes M335's budget exceed 720 s.
  - Verify: `go test ./integration -run 'StartupWindow|EndpointReadyDeadline' -count=1`. Record it failing on the base
    commit: the workload declares no timeout.
  - Evidence (lead-developer, 2026-12-20): `integration/startup_window_application_test.go`; M335's workload parsing
    is now shared helpers (`globTestWorkloadFiles`, `parseTestWorkloadFile`). Red on the base workload:
    `--- FAIL: TestE2EWorkloadStartupWindowHoldsApplicationAttempts ... airflow.cca: service webserver:
    AIRFLOW__WEBSERVER__WEB_SERVER_MASTER_TIMEOUT is not set; declare the application startup timeout`; the other
    tests pass. golangci-lint 0 issues, `-race` run ok.
  - Finding: the 4th case as written does not hold. 240 s with threshold 61 fits the window (610 s) and M335's
    budget is 710 s, within 720 s. The test therefore has both: 240 s / 61 fits both, and 300 s / threshold 73
    (window 730 s) gives 830 s, above 720 s. Main session to confirm the spec text.
- [x] 1.2 Write `test/e2e/airflow_startup_contention.sh` as design D2 specifies:
  - three starts;
  - the load on the new instance's node, stopped by a trap;
  - the 25% idle check;
  - the master start-to-workers measurement;
  - restart count and endpoint checks;
  - a PASS/FAIL summary, with a non-zero exit status on FAIL.
  - It gets a `--help`, and `bash -n` and shellcheck run clean.
  - Verify: `bash -n test/e2e/airflow_startup_contention.sh` and shellcheck pass; `--help` prints usage. Its real run
    is group 2.
  - Evidence (lead-developer, 2026-12-20): `bash -n` ok, `shellcheck -x` clean, `--help` exits 0. Not run against any
    cluster. Untested assumptions for group 2: `cca logs --instance ID --timestamps [--previous]` accepts those flags
    together, and the Gunicorn master is found with `pgrep -n -f "gunicorn: master"` (newest on the node).
- [x] 1.3 Boundary cases 245 s (fits: threshold 62, budget 720 s) and 246 s (rejected: threshold 63, budget 730 s)
  in `TestStartupWindowViolationsFlagOversizedApplicationTimeout`, by the conservative calculation (spec scenario
  "Application timeouts up to 245 s fit the deadline, above 245 s are rejected").
  - Evidence (lead-developer, 2026-12-20): three new cases in `integration/startup_window_application_test.go`:
    245 s / threshold 62 fits the window (620 s) and M335's budget (720 s); 246 s / threshold 62 needs 622 s in 620 s
    (window violation naming `10m22s`/`10m20s`); 246 s / threshold 63 fits the window but the budget is 730 s
    (M335 deadline flagged). 240/300 cases kept. `go test ./integration -race -run StartupWindowViolations` ok.
- [x] 1.4 Third round: D3 pre-start allowance 90 s; boundary cases 215 s (fits: threshold 62, budget 720 s) and
  216 s (rejected: threshold 63, budget 730 s) replace 245/246; 120 s still fits (430 s ≤ 600 s). Spec scenario
  "Application timeouts up to 215 s fit the deadline, above 215 s are rejected".
  - Evidence (lead-developer, 2026-12-20): `airflowWebserverPreStartAllowance` = 90 s (named constant, comment with the
    37 s / 53 s / 71 s measurements and the user decision). Cases: 120 s fits (430 s in 600 s), 205 s fits (600 s,
    largest for threshold 60), 240 s needs 670 s in 600 s, 215 s/threshold 62 fits both (620 s, budget 720 s),
    216 s/62 needs 622 s in 620 s, 216 s/63 breaks the deadline (730 s), 300 s/79 breaks it (890 s). `go test
    ./integration -run StartupWindowViolations` ok. The workload-file test stays red until 3.1.

## 2. Measurements on the deploy cluster (main session)

- [ ] 2.1 Red: run the contention check against the current configuration (500m, timeout 120 s default) on a cluster
  deployed from the base commit. Record each start's boot time, margin, idle CPU and outcome. Expected: it fails the
  margin (the replacement in run 50639280033 needed 110 s of 120 s at 8% steal). A pass is recorded as such and
  returned to the user before continuing.
  - Script bug found in the live baseline (2026-12-20): attempt 1 recorded boot=-37s, because `pgrep -n -f "gunicorn: master"` matched the ssh shell itself, so the 60 s check could never fail. Fixed: the boot time is now "Starting gunicorn" to the Nth "Booting worker" line of the same retained log; a missing line or a negative result fails the attempt. Offline proof: `test/e2e/airflow_startup_contention_selftest.sh` (38 s, missing line, negative, 61 s over the limit) all PASS; `shellcheck -x` clean. Attempt 1's recorded boot value is invalid.
  - **Result (2026-12-20, kept deploy cluster from run 50639280033, 500m, timeout 120 s default): PASS on all three
    attempts; it did not reproduce the failure. Returned to the user, not continued.**
    - Evidence: `bojan@m4800:~/m336-contention/baseline-500m-182821/attempt-{1,2,3}` (webserver.log, idle-samples.tsv,
      timings.txt, rollout.txt, old-instance-ids.txt); console in the session scratchpad.
    - The script's boot values (-37/-42/-39 s) are the pgrep bug above; recomputed from the retained logs ("Starting
      gunicorn" to the 2nd "Booting worker"): 38 s, 37 s, 36 s, limit 60 s.

      | Attempt | Instance | Idle | Container start → master start | Master → workers | Startup probe after container start | Outcome |
      |---|---|---|---|---|---|---|
      | 1 | ef0d51aaf9 | 0.2% | not recorded (instance gone) | 38 s | not recorded | ready, 0 restarts |
      | 2 | 48332373dd | 0.2% | 71 s (16:33:18 → 16:34:29) | 37 s | 120 s | ready, 0 restarts |
      | 3 | 23c18f1a43 | 0.2% | 53 s (16:37:16 → 16:38:09) | 36 s | 97 s | ready, 0 restarts |

    - Container start times from `cca describe instance` events ("is now running" after init/step/2); init steps
      took a further 85 s before that and are outside the attempt window.
    - Finding for D3: attempt 2's pre-start time, 71 s, exceeds the 60 s pre-start allowance (measured 37 s without
      contention). At 120 s the condition still holds (2 × 191 + 10 = 392 s ≤ 600 s), but the allowance constant is
      a frozen design value: changing it is the user's decision.
    - Guest-level load (0.2% idle) slowed the master to workers by about 37 s, far inside the 120 s master timeout;
      run 50639280033 needed 110 s at 8% host steal. This is the documented limitation: VM-level contention is not
      host CPU steal.
    - Cleanup verified on cca-deploy-ctrl: no load processes, pid file gone; every service running, the webserver
      ready, 0 restarts.
- [x] 2.2 Timeout-alone baseline (design D1 d): 500m with timeout 240 s, applied through the workload file on the
  test cluster only, not committed. Record the result and why it does not meet the requirement.
  - **Result 2026-12-20, diagnostic only** (isolated cluster cca-iso, 192.168.126.0/24, built from 4072ca75; runbook
    and all data in `~/ccattler-handoff/m336/iso-cluster/`, `exp-2.2/`). 240 s reached the container (`printenv` =
    240). `airflow_startup_contention.sh` exit 0: attempts 1/2/3 PASS, Gunicorn workers booted in 39/39/40 s, idle
    0.3%; startup probe ready after 223/193/193 s; no WORKER TIMEOUT. Host (8 CPUs) busy avg 57.9%, peak 66.5%; ctrl
    VM avg 2082m of 2000m (saturated); cca-docs avg 174m.
  - **Why (d) does not meet the requirement:** boots of 39-40 s are close to the 120 s run's 36-38 s (2.1), so the
    240 s timeout was never exercised: this contention did not reproduce the failure of run 50639280033, and the pass
    says nothing about the margin under host contention (D2: a pass does not prove 500m is sufficient). By design D1,
    500m keeps the webserver throttled for its whole life; a longer timeout only moves the cliff.
  - **Restore:** re-applying the repo `airflow.cca` left 240 s in desired state and in the container (open bug M244:
    apply never removes deleted fields). Restored with an explicit `"120"` (`airflow-2.2-restore120.cca`, iso cluster
    only); `printenv` = 120, all 16 instances 1/1. 240 s is in no commit.
- [ ] 2.3 The decided configuration, 1000m with 120 s (user decision 2026-12-20). Candidates (b) and (c) are not
  measured.
  - Record the three starts and the measured pre-start time at 1000m. That pre-start time confirms or corrects D3's
    60 s allowance.
  - If it fails, stop and return to the user.
  - Every attempt's logs and CPU samples are kept in the check's output directory and named here (D2).
- [ ] 2.4 Read-only measurement of both Airflow workers (user decision 2026-12-20), before the CPU fix is chosen:
  - actual and peak CPU, and cgroup throttling (`cpu.stat` nr_periods, nr_throttled, throttled_usec);
  - how close they come to the 1000m request;
  - over representative activity (DAG runs the workload schedules), not only idle time.

  Record the evidence. The requests are chosen with headroom for contention, not set to the average. No workload
  change.
  - Evidence (main session, 2026-12-20, read-only, on the cluster kept from run 50639280033).
    - Method: /proc and the cgroup files, sampled every 5 s for 300 s. Script and raw output are in
      `/tmp/claude-1000/s/037592847644/scratchpad/m336-workers/`.
    - Both workers have cpu.max `100000 100000` (1000m) and have been up about 94 min since 14:52.

      | Worker | CPU used since start | Throttled periods | Window average | Window peak (5 s) | Spikes |
      |---|---|---|---|---|---|
      | worker-1 (5bc9a51bdc) | 315.3 s, about 56m average | 181 of 16676, 1.85 s in all | 44m | 449m | 5 |
      | worker-2 (ffe0ad04d5) | 306.3 s, about 54m average | 127 of 16734, 1.06 s in all | 45m | 442m | 5 |

    - The window contained 3 and 0 throttled periods. memory.peak was about 820 MiB on each.
    - **The spikes are the probe, not the work.** They come exactly every 60 s, the period of the liveness probe
      `celery … inspect ping`, which runs inside the worker's cgroup and costs about 2.2 CPU-seconds each time.
      During startup the same probe runs every 10 s, which is about 220m sustained from the probe alone.
    - **The limitation: this is not representative task load.** The testbed runs no DAGs: the example DAGs are loaded
      but paused at creation, and nothing triggers them. So the workers' only activity is their boot and their probes.
      The CPU of a task-running worker cannot be measured read-only.
    - Neither worker comes near its 1000m request except during the probe's 5 s spikes (about 440m). Throttling over
      their lifetime, boot included, totals 1–2 s.
- [ ] 2.5 Worker CPU under representative DAG activity (user decision 2026-12-20, fourth round), on the isolated test
  cluster, never the deploy cluster, separate from 2.2: average and peak CPU, throttling, duration of sustained use,
  and whether both workers execute tasks. Enough real DAG activity to exercise the workers. Afterwards the DAG is
  paused, the measurements kept, and no backlog or continuing workload remains (verified). Worker requests unchanged
  until the user reviews the evidence.
  - **Blocked by M341** (user decision 2026-12-20, design.md sixth round): rerun only after M341 is fixed and
    verified, then measure both workers' CPU and throttling again, choose the requests (3.7), and re-run the capacity
    guard including rollout surge.
  - **Measured 2026-12-20, OPEN: worker memory OOM blocks a valid result** (data in `exp-2.5/`, `analysis.txt`). Nine
    stock example DAGs (`airflow-2.5-ctrl.sh`), 3 waves × 3 runs each, 5 s cgroup samples. Load window 1761 s (tasks
    ran 18:35-18:59 UTC, then retries). Worker concurrency 4, limit 1000m:
    - worker-15f44ea3ab: avg 179m, p95 565m, peak 1000m, 18.1% of CFS periods throttled (114 s), >= 900m for 10 s
      (longest 5 s); 35 success, 9 failed.
    - worker-d976a07ba8: avg 175m, p95 548m, peak 903m, 15.8% throttled (89 s), >= 900m for 5 s; 33 success, 9 failed.
    - Idle baseline 35m / 45m. Host busy avg 44.2%, peak 70.6%; cca-docs avg 173m.
  - **Both workers hit their 1536Mi memory limit** (`memory.peak` = `memory.max`): 107 and 121 memory-cgroup OOM kills
    of `airflow task supervisor` processes, 18:37-18:58 UTC (Celery return code 9). Corrected 2026-12-20 from the
    worker VMs' kernel journals; the 63 and 75 first recorded were incomplete. Result: 137 failed, 665
    upstream_failed, 109 success, so most planned work never ran and the CPU figures are a lower bound. Workers
    themselves stayed up (0 restarts).
  - **Cleanup verified:** all DAGs paused (`unpaused_dags= []`), 0 running or queued runs, task backlog 0, Celery
    active/reserved/scheduled empty on both workers, no Redis list keys (queues empty). `cca exec redis -- redis-cli
    llen default` hung for 3 min and was stopped; the queue check used the Redis client in a worker container instead.
  - Setup note: applying all four workloads at once left one worker unplaced (`insufficient_capacity`, memory); they
    were re-applied one at a time as `cluster_test.sh` does (`reorder-small-workloads.sh`).

## 3. The fix (lead-developer)

- [ ] 3.1 Set the chosen `cpu` and an explicit `AIRFLOW__WEBSERVER__WEB_SERVER_MASTER_TIMEOUT` on the webserver in
  `test/e2e/workloads/airflow.cca`, with a comment naming M336 and the measured margin.
  - Verify: the group-1 tests pass, M335's guard still reports 700 s, and every workload file is still covered
    (the glob count is unchanged).
- [ ] 3.2 design/TESTING.md: describe the contention check, when to run it (any change to the Airflow workload's
  CPU, workers or timeouts) and its pass rule.
  - Verify: the section exists and names the script and the 25% / half-timeout thresholds.
  - Progress (lead-developer, 2026-12-20, not ticked): `design/TESTING.md` has the section, naming the script, the
    25% idle and half-timeout rules, and the D2 limitation (guest-level load is not host CPU steal; 500m passed at
    0.2% idle; regression check, not proof of sufficiency). The script header says the same.

- [ ] 3.3 The capacity guard: `TestE2EDefaultWorkloadsFitNodeCPUAfterPlatformReserve` and
  `TestNodeCPUBudgetViolationsReportOvercommittedNode` (spec requirement "The default deploy workloads fit each
  node's CPU after the platform reserve", design D5).
  - Written red first: it must fail on the 1000m configuration until allocation or placement is corrected.
  - Placement uses the real scheduler (user decision 2026-12-20, design.md "Recorded decisions, second round"):
    - every default workload declaration;
    - the three deploy nodes with their real identities at 2000m;
    - the deploy environment's placement inputs and constraints.
    Then it checks the sum on each node against its budget, plus the cluster-wide total. There is no test-only
    placement algorithm.
  - Rollout peak: the old instance stays while its replacement starts. The size of the overlap comes from
    CCattler's real `max_extra` calculation, exceptions included, not a hardcoded one instance.
  - Evidence (lead-developer, 2026-12-20): ticked as written (red first, per-node guard and real scheduler in
    place). It is NOT green on the committed files: see the 500m result below. Log in
    `/tmp/claude-1000/s/037592847644/scratchpad/m336-capacity-guard-run.txt`.
    - Files: `integration/node_cpu_budget_test.go` (both tests; `parseTestWorkloadFileAST` split out of
      `parseTestWorkloadFile` in `endpoint_ready_deadline_test.go`). Default set read from `DEFAULT_WORKLOADS` in
      `select_deploy_checks.sh` (airflow, whoami, whoami-multiport, gate-tls), compiled with `lang.Compile` (gates
      dropped: they read run-time certificates and carry no CPU). Nodes cca-deploy-ctrl/-worker-1/-worker-2 at 2000m,
      3142Mi, no labels, `newTestScheduler` (grace 0). `scheduler.Reconcile` runs to a fixpoint after each service,
      services in apply order (airflow file order first); only first placements are applied, rebalance moves are not.
    - Surge: `rolloutSurgeInstanceCount` calls `types.ResolveRolloutPacing` (exported, the function the rollout
      controller calls) with the kind from `types.WorkloadKindOf` and `update { max_extra }`; stateful and per-node
      services get 0. The extraction of the update policy and kind from facts is unexported in `controllers`, so the
      test reads them from the parsed declaration instead. The workloads declare no `stateful` and no `max_extra`, so
      every service surges by 1 (25 % of 1-2 instances, rounded up); metadata-db and redis (volumes) are not
      `stateful` and also surge.
    - Steady state at 500m (committed files) passes and equals run 50639280033's placement: ctrl 1300/1400m,
      worker-1 1450/1800m, worker-2 1700/1800m.
    - Rollout peak at 500m FAILS (5 services): metadata-db surge -> worker-1 1950/1800m; redis surge -> worker-2
      1950/1800m; webserver surge -> worker-1 1950/1800m; scheduler and worker surge instances are left unplaced
      (insufficient capacity: the scheduler finds no node with the CPU and memory); whoami/tls-* surges fit
      (worker-2 1800/1800m at most).
    - Webserver at 1000m (override in the test, workload file untouched) FAILS, as expected: steady state ctrl 1350,
      worker-1 1600, worker-2 2000/1800m (webserver-1 1000m + worker-2 1000m); with the metadata-db rollout ctrl
      1850/1400m and the cluster 6450m > 6000m; the webserver's own surge is unplaced. Red line:
      `node cca-deploy-worker-2: workload requests 2000m + platform reserve 200m = 2200m exceed capacity 2000m
      (workload budget 1800m); placed: webserver-1 1000m, worker-2 1000m`.
    - `TestNodeCPUBudgetViolationsReportOvercommittedNode` passes (per-node only; cluster only; both).
    - The "webserver at 1000m" table case asserts the guard reports it; task 3.4 revisits that case once the
      allocation or placement is corrected. golangci-lint ./integration/... 0 issues; `-race` run done.
- [ ] 3.4 Apply the correction the user chose (third round): declare metadata-db and Redis `stateful` in
  `test/e2e/workloads/airflow.cca`. Verify, with tests and recorded evidence:
  - the volume declarations and data paths are unchanged (diff shows only the stateful lines);
  - stateful identity and ordinals are correct (the instance names the stateful path gives them);
  - a rollout of either creates no additional instance (`ResolveRolloutPacing` gives max_extra 0, and the guard's
    surge case places none);
  - the capacity guard's 500m and 1000m cases rerun with the new declarations; record per-node numbers.
  The capacity guard passes without lowering any reserve. Worker requests are not lowered (needs measured job load).
  Whether 1000m fits is returned to the user.
  - Evidence (lead-developer, 2026-12-20), NOT ticked: both `stateful` lines are in `airflow.cca` and every test
    below passes, but one finding blocks the tick (below). Tests: `integration/airflow_stateful_databases_test.go`.
    - Volumes unchanged: compiled `desired/volume/pgdata|redisdata` size/persistent and
      `desired/service/{metadata-db,redis}/volume/...` mount paths (`/var/lib/postgresql/data`, `/data`) equal the
      pre-change values; the diff of `airflow.cca` is the two `stateful` lines only. The agent resolves a service's
      declared volumes by service name (`lookupServiceVolumeMountsFromStore`), so the mounted volume stays
      `pgdata`/`redisdata`.
    - Side effect: `StatefulVolumeController` adds per-ordinal declarations `metadata-db-0-pgdata` (10Gi) and
      `redis-0-redisdata` (1Gi), persistent, which nothing mounts. Not a change of the used binding; for the user to know.
    - Ordinals: the real `InstanceController` creates exactly `metadata-db-0` and `redis-0` (was `{svc}-{n}` from the
      random-ID path); stateful DNS gives `metadata-db-0.cca.local`.
    - Rollout: `ResolveRolloutPacing(stateful, 1)` = max_extra 0, max_unavailable 1; `rolloutSurgeInstanceCount` = 0;
      the guard's rollout of either service equals the steady placement.
    - **Blocking finding:** `test/e2e/volume_recreation_checks.sh` (M316, runs in every full run) restarts the redis
      instance and waits for a running redis instance with a DIFFERENT ID (`volume_check_running_instance
      "$old_instance_id"`). A stateful redis is recreated as the same ordinal `redis-0`, so that check would find no
      other instance and fail. The user decides: adapt the check to the same-ID replacement, or leave redis out of
      `stateful`.
    - Guard rerun (request/budget, ctrl 1400, worker-1 1800, worker-2 1800), log
      `/tmp/claude-1000/s/037592847644/scratchpad/m336-capacity-guard-run2.txt`:
      500m steady 1300 / 1450 / 1700 (fits). 500m rollouts: webserver surge worker-1 1950; scheduler and worker
      surge instances unplaced (metadata-db and redis surges are gone). Three violations remain at 500m.
      1000m webserver steady 1350 / 1600 / 2000 (worker-2 over); with a whoami or whoami-multiport rollout ctrl 1450
      and the cluster 6050m > 6000m; scheduler, webserver and worker surges unplaced. Still red; no reserve or worker
      request was changed.
    - User decision 2026-12-20 (fourth round): option A, Redis stays stateful and task 3.5 adapts the M316 check.
- [x] 3.5 Adapt `test/e2e/volume_recreation_checks.sh` (M316) to a stateful Redis (design "Recorded decisions,
  fourth round"), keeping every assertion: same stable ID `redis-0` before and after; the container runtime identity
  changes (recreation, not the old container); the new container has `/var/lib/cca/volumes/redisdata` at `/data`;
  the marker written before is readable after; the volume record is `attached` and names the current instance. Never
  only "running with the same ID". Offline self-test for the new decision logic; shellcheck clean.
  - Evidence (lead-developer, 2026-12-20): `test/e2e/volume_recreation_checks.sh` now waits for the SAME ID with a new
    runtime identity (`volume_check_runtime_identity` = containerd `CreatedAt` | task PID; the agent `rm -f`s the old
    container, runtime/container.go:418, and `run -d --name` makes a new one, :232-258). A different running ID
    fails at once; an unchanged identity fails after 180 s. The old different-ID path
    (`volume_check_wait_for_replacement`, `volume_check_task_is_running`) is removed. Pure
    `volume_check_recreation_failure_reason` checks ID, identity, record attached naming the instance and its node,
    bind source = host path, marker read back. Self-test `volume_recreation_checks_selftest.sh` (13 cases) wired as
    `TestE2EVolumeRecreationDecisionLogic`; it fails when the identity comparison is removed (`got '', want 'not
    recreated'`). `shellcheck -x` clean, golangci-lint 0 issues. Not run on a cluster: the ctr output fields
    (`containers info` `.CreatedAt`, `tasks list` columns) are assumed from the existing calls and need the closing
    run.
- [ ] 3.6 Examine the per-ordinal volumes the stateful declarations add (`metadata-db-0-pgdata` 10Gi,
  `redis-0-redisdata` 1Gi, unmounted): metadata-only, or do they affect volume accounting, quotas, storage allocation
  or reconciliation? Evidence from the code paths (and the closing run's `cca get volumes`), recorded before M336
  closes.
- [ ] 3.7 Choose the Airflow worker CPU requests from 2.5's measurements, after the user reviews the evidence. Then
  rerun the capacity guard (steady and every rollout surge) with the 1000m webserver.
  - Options prepared (main session, 2026-12-24), nothing changed, user decision open. Guard run on a copy with the real
    scheduler; scripts and output in `~/ccattler-handoff/m336/cpu-options/`. All options below: metadata-db 250m, Redis 100m,
    scheduler memory 1024Mi, workers updated one at a time (`max_extra 0`). Budgets 1400 / 1800 / 1800m.

    | Option | Webserver | Each worker | Scheduler | Steady ctrl / worker-1 / worker-2 | Every update fits |
    |---|---|---|---|---|---|
    | A | 500m | 1000m | 500m | 1050 / 1300 / 1700m | yes |
    | B | 750m | 750m | 750m | 1300 / 1050 / 1700m | yes |
    | C | 1000m | 500m | 750m | 1300 / 800 / 1700m | yes |

    1000m webserver with 750m workers does not fit: worker-2 gets 1950m in the steady state.
  - Read on cca-iso (idle, about 11 h since the last start): the **scheduler uses 501m of 500m and was throttled in 94 % of its
    periods** (370,555 of 394,693); memory peak 816 of 1536 MiB. metadata-db 48m, Redis 6m, neither throttled. Usage of these
    three under DAG load is not measured.
  - Workers under the 45-minute load (M341 4.4): 867m and 900m on average, 72 % and 88 % of periods throttled.
  - **Trials on cca-iso, 2026-12-24** (clean host; data in `~/ccattler-handoff/m336/cpu-options/trial/results/`). Option G is
    option A with metadata-db at 500m and a 300 s DAG file interval. C was not run: same scheduler and database CPU as B.

    | | B | G |
    |---|---|---|
    | Webserver starts | 35 / 36 / 35 s | 36 / 36 / 36 s |
    | Tasks in the 45-minute load | 949, 0 failed | 1387 (171 of 171 runs), 0 failed |
    | Out-of-memory kills | 0 | 0 |
    | Scheduler, throttled periods (target at most 25 %) | 67 %, **missed** | 52 %, **missed** |
    | metadata-db, throttled periods | 42 % (at 250m), **missed** | 2.3 % (at 500m) |
    | Scheduler memory used, of 1024 MiB | 841 MiB | 796 MiB |

  - G, one-at-a-time worker update under load: one worker always running, longest pause 12 s, 36 of 36 runs succeeded.
  - G, discovery: changed DAG files were noticed in 5 and 6 s; a brand-new file was not measured.
  - **User decision 2026-12-24: option G, permanent**, with the scheduler's missed CPU target recorded as an accepted
    compromise, not a pass (design.md, "Recorded decision, 2026-12-24"). The 1000m webserver is dropped.
  - Capacity tests on the committed file (46cfd89c, 2026-12-24): `TestE2EDefaultWorkloadsFitNodeCPUAfterPlatformReserve` and
    `TestE2EWorkloadStartupWindowHoldsApplicationAttempts` pass.
  - **Local closing check on cca-iso, 2026-12-24: FAILED, kept as failed** (file of 46cfd89c; data in `results/C46/`). Starts of 60, 61
    and 62 s, limit 60 s; node idle 0.2 / 0.4 / 0.4 %; every start became ready, 0 restarts. The 15-minute load did not run.
    - The deploy cluster was running on the same host. CPU between "Starting gunicorn" and the last worker (`boot.py`):

      | Trial | Deploy cluster | Boot | CPU time needed | CPU rate | Node steal |
      |---|---|---|---|---|---|
      | B, first | running | 75-76 s | 29.9-30.5 s | 393-403m | 4.3 % |
      | B, repeated | shut down | 35-36 s | 17.0-17.2 s | 472-493m | 0 % |
      | G | shut down | 36 s | 16.5-17.2 s | 459-477m | 0.1 % |
      | Committed file | running | 60-62 s | 28.6-29.3 s | 473-477m | 3.9-4.7 % |

    - So the webserver got the same CPU rate as in G's trial, but the same start cost about 1.7 times the CPU time: the host's CPU did
      less work per second. The workload file is not the likely cause; it differs from G's trial only in the scheduler's memory.
      Not separated: shared physical cores, heat (96 C, thermal throttling counted) and steal booked as CPU time.
    - **What it shows:** with a second cluster busy on the host, 500m does not keep the start within half of the 120 s timeout.
    - Attempt 1 needed 5 minutes more before the webserver started: `airflow db migrate` hung until its 300 s limit, then passed (M355).
  - **Local check repeated with the deploy cluster shut down, 2026-12-24: passed** (user approval; same file, scripts, CPU pressure and
    60 s limit; data in `results/C46-single/`). It covers a host that runs one cluster. It does not replace the failed result above.
    - Starts: 38, 35 and 37 s; node idle 0.1 / 0.3 / 0.4 %; 16.0-18.1 s of CPU at 458-475m, node steal 0.1 %; 0 restarts.
    - 15-minute load: 63 of 63 runs succeeded; 588 tasks succeeded on the first try, 98 skipped by their workflow, 0 failed, 0 retried.
      29.1 tasks/min (G: 29.4). No memory kill in the kernel logs or the containers' counters.

      | Container | Limit | Average CPU | Throttled periods | Peak memory |
      |---|---|---|---|---|
      | scheduler | 500m, 1152 MiB | 288m | **51.5 %** (target 25 %, accepted miss) | 773 MiB |
      | worker on worker-2 | 1000m, 1344 MiB | 796m | 70.7 % | 1207 MiB |
      | worker on ctrl | 1000m, 1344 MiB | 689m | 45.9 % | 1306 MiB (1206 without cache) |
      | PostgreSQL | 500m | 162m | 1.9 % | 118 MiB |
      | Redis | 100m | 5m | 0 % | 11 MiB |
    - Start 1 again needed 5 minutes more before the webserver started: `airflow db migrate` hung until its limit (M355). Not changed.
    - Deploy cluster restored: same machines and disks, 3 nodes, 16/16 ready, webserver 200 after 274 s. Its webserver was replaced once (M347).

## 4. Main-session verification

- [ ] 4.1 Run the tests and lint myself: `gofmt -l`, golangci-lint, `go test ./integration -count=1`, shellcheck. Check
  that the group-1 tests fail with the fix reverted.
- [ ] 4.2 Read the implementation against every requirement and scenario. Look for reachable cases the tests miss,
  and record the findings here.
  - **3.5 verified (main session, 2026-12-20):** `shellcheck -x` clean (run from `test/e2e`);
    `go test ./integration -race -count=1 -run 'VolumeRecreation|AirflowContention|ServiceLoops'` ok. The diff keeps
    the five assertions (same ID, changed runtime identity `CreatedAt|task pid`, bind source = host path at `/data`,
    marker read back, record `attached` naming the instance on its node).
  - **Finding F1 (product defect, blocks the closing run): a restart of a stateful instance on the same image does
    not recreate its container.** `POST /api/restart` (api/server.go:913) only writes `observed/instance/redis-0/state
    = stopped`. The instance controller drops stopped IDs from the active set and at once re-creates the ordinal
    (`createNextStatefulInstance`, controllers/instance.go:442: state `pending`, incarnation facts deleted, same
    placement). The agent skips a stopped instance only while it sees `stopped` (agent/agent.go:717), runs every 1 s
    (`defaultAgentReconcileInterval`, agent/agent.go:35) and watches placements, not states, so it next sees
    `redis-0` placed and pending with its container still running and adopts it. Only an image change replaces the
    container (`replaceContainerOnAnotherImage`, M241). Probe (real InstanceController, scheduler, rollout
    controller, three simulator agents at 50 ms, uncommitted; copy in
    `/tmp/claude-1000/s/037592847644/scratchpad/m336-stateful-restart-probe_test.go.txt`): after `stopped`, redis-0
    went back to `running` with `started_at` missing for 30 s, so no new start happened. The adapted M316 check
    would therefore fail with "not recreated", correctly. The same path serves `cca rollout restart` of a stateful
    service. A running instance without `started_at` is a second symptom.
  - **3.6 evidence (main session, 2026-12-20, from the code; the closing run's `cca get volumes` still to add): the
  per-ordinal volumes are inert records.**
  - `StatefulVolumeController` writes `desired/volume/{svc}-{ord}-{vol}` (size, persistent); `StorageController`
    (controllers/storage.go:227) adds `observed/volume/...` in state `available` with the size. They show in
    `cca get volumes` and `/api/status`.
  - Nothing provisions them: the agent attaches only the volumes the service mounts
    (`lookupServiceVolumeMountsFromStore`, agent/volume_attach.go:216); the scheduler pins only mounted volumes
    (`applyVolumeHomeNodeConstraints`, scheduler/scheduler.go:2062); resize, replication and migration act on size
    changes, replicas or attachments these records do not have.
  - Quota: `countTenantVolumes` (tenant/quota.go:189) counts volume names by tenant prefix; airflow's are unscoped,
    so they count for no tenant. For a tenant-scoped stateful service each ordinal volume would count toward the
    tenant's volume quota (outside M336). No storage-size accounting exists.
  - Never deleted: `StatefulVolumeController` has no delete path, so removing the service or the `stateful` keyword
    leaves both records behind (outside M336; to be filed with F1 if the user agrees).

## 5. Closing

- [ ] 5.1 Push CI green (the user pushes). Record the run IDs.
- [ ] 5.2 Green: the contention check on the fixed configuration, from the pushed commit, passes three consecutive
  starts. Record the output.
- [ ] 5.3 Independent review: `code-reviewer` for correctness, then the patterns review against
  design/Anti-pattern.md and its data-structures and algorithms references. Record each finding as fixed or
  rejected.
- [ ] 5.4 One full Deploy Testbed run closes both M336 and M335 (user decision 2026-12-20). The user dispatches it.
  It must:
  - run every check group and replay case, with the default workloads and without WordPress;
  - use the corrected Airflow configuration;
  - show the webserver ready;
  - pass M335's endpoint-readiness wait and VIP checks within 720 s.

  Record the run ID, the summary's "full run" line, the commit, and the webserver's ready time. A partial run, or a
  run with the old Airflow configuration, does not count.

## Workflow follow-up

- After 5.4 passes: release (with M335 if the user decides one run closes both), archive this change and sync its
  specs.
- Then M317's full closing Deploy Testbed run (M317 task 5.4).
- Observation for the user, outside M336: the WordPress-inclusive workload option requests 6450m of the cluster's
  6000m before this change.
