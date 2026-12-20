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
- [ ] 1.3 Boundary cases 245 s (fits: threshold 62, budget 720 s) and 246 s (rejected: threshold 63, budget 730 s)
  in `TestStartupWindowViolationsFlagOversizedApplicationTimeout`, by the conservative calculation (spec scenario
  "Application timeouts up to 245 s fit the deadline, above 245 s are rejected").

## 2. Measurements on the deploy cluster (main session)

- [ ] 2.1 Red: run the contention check against the current configuration (500m, timeout 120 s default) on a cluster
  deployed from the base commit. Record each start's boot time, margin, idle CPU and outcome. Expected: it fails the
  margin (the replacement in run 50639280033 needed 110 s of 120 s at 8% steal). A pass is recorded as such and
  returned to the user before continuing.
- [ ] 2.2 Timeout-alone baseline (design D1 d): 500m with timeout 240 s, applied through the workload file on the
  test cluster only, not committed. Record the result and why it does not meet the requirement.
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

## 3. The fix (lead-developer)

- [ ] 3.1 Set the chosen `cpu` and an explicit `AIRFLOW__WEBSERVER__WEB_SERVER_MASTER_TIMEOUT` on the webserver in
  `test/e2e/workloads/airflow.cca`, with a comment naming M336 and the measured margin.
  - Verify: the group-1 tests pass, M335's guard still reports 700 s, and every workload file is still covered
    (the glob count is unchanged).
- [ ] 3.2 design/TESTING.md: describe the contention check, when to run it (any change to the Airflow workload's
  CPU, workers or timeouts) and its pass rule.
  - Verify: the section exists and names the script and the 25% / half-timeout thresholds.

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
- [ ] 3.4 Apply the correction the user chooses from 2.4's measurements (worker requests, test instances, or
  placement constraints). The capacity guard passes without lowering any reserve.

## 4. Main-session verification

- [ ] 4.1 Run the tests and lint myself: `gofmt -l`, golangci-lint, `go test ./integration -count=1`, shellcheck. Check
  that the group-1 tests fail with the fix reverted.
- [ ] 4.2 Read the implementation against every requirement and scenario. Look for reachable cases the tests miss,
  and record the findings here.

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
