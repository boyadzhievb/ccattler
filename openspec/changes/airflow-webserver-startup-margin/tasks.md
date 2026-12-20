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
- [ ] 0.3 Open with the user: the requirement that "the resource-budget checks must continue to verify that this
  configuration fits the actual deployment, including required platform overhead". No such check exists today, and
  placement reserves no CPU for the platform (design.md, "Recorded decisions"). Record the answer here. Task 3.3
  depends on it.

## 1. Tests first (lead-developer)

- [ ] 1.1 Write `TestE2EWorkloadStartupWindowHoldsApplicationAttempts` and
  `TestStartupWindowViolationsFlagOversizedApplicationTimeout` in `integration/`, next to M335's guard (design D3).
  The cases:
  - the Airflow webserver without the timeout setting is flagged, naming the service and the setting;
  - timeout 120 s with today's probes fits (370 s ≤ 600 s);
  - timeout 240 s does not fit (2 × 300 + 10 = 610 s > 600 s), naming the two-attempt time and the window;
  - raising the failure threshold so that 240 s fits makes M335's budget exceed 720 s.
  - Verify: `go test ./integration -run 'StartupWindow|EndpointReadyDeadline' -count=1`. Record it failing on the base
    commit: the workload declares no timeout.
- [ ] 1.2 Write `test/e2e/airflow_startup_contention.sh` as design D2 specifies:
  - three starts;
  - the load on the new instance's node, stopped by a trap;
  - the 25% idle check;
  - the master start-to-workers measurement;
  - restart count and endpoint checks;
  - a PASS/FAIL summary, with a non-zero exit status on FAIL.
  - It gets a `--help`, and `bash -n` and shellcheck run clean.
  - Verify: `bash -n test/e2e/airflow_startup_contention.sh` and shellcheck pass; `--help` prints usage. Its real run
    is group 2.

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

## 3. The fix (lead-developer)

- [ ] 3.1 Set the chosen `cpu` and an explicit `AIRFLOW__WEBSERVER__WEB_SERVER_MASTER_TIMEOUT` on the webserver in
  `test/e2e/workloads/airflow.cca`, with a comment naming M336 and the measured margin.
  - Verify: the group-1 tests pass, M335's guard still reports 700 s, and every workload file is still covered
    (the glob count is unchanged).
- [ ] 3.2 design/TESTING.md: describe the contention check, when to run it (any change to the Airflow workload's
  CPU, workers or timeouts) and its pass rule.
  - Verify: the section exists and names the script and the 25% / half-timeout thresholds.

- [ ] 3.3 The platform-overhead capacity check, as the user decides in 0.3. Not started before that answer.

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
