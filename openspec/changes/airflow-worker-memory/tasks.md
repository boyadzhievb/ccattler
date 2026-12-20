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

- [ ] 1.1 `integration/airflow_worker_memory_test.go`:
  - `TestAirflowWorkerMemoryShortfallReportsRequiredMemory`, the arithmetic boundary: exact m(c) passes, one MiB
    less fails, the message names service, concurrency, limit and required memory;
  - `TestE2EAirflowWorkerMemoryCoversDeclaredConcurrency`, with B and T as provisional named constants from the 2.5
    figures (D3).

  Verify: `go test ./integration/ -run 'AirflowWorkerMemory' -count=1`. The E2E test fails on the committed
  1536Mi / 4, and fails naming the setting when the concurrency line is removed from a temporary copy. Record both
  outputs.
- [ ] 1.2 `TestNodeMemoryShortfallReportsFreeMemoryPerNode`, and the guard's memory reporting expectations in
  `integration/node_cpu_budget_test.go` (D4). Record the committed workloads' violation list as the base list.
  Verify: `go test ./integration/ -run 'NodeMemoryShortfall|DefaultWorkloadsFit' -count=1 -v`. The unit test fails
  before the reporting exists. The guard names `worker-surge-1` with its memory request and each node's free memory.
- [ ] 1.3 `test/e2e/airflow_dag_load_selftest.sh` and its Go wrapper. The recorded-sample cases are the spec's
  failure scenarios: OOM kill with every run succeeding, a failed run without OOM, concurrency not reached, cleanup
  left over. Verify: the wrapper fails before the judgement code exists. Record the output.

## 2. Measurements on cca-iso (main session, after 0.2 and 3.2)

- [ ] 2.1 Cluster check: 16 of 16 instances healthy, every DAG paused, no backlog, the webserver at the explicit
  120 s left by M336's 2.2. Record `cca status` and the check's cleanup verification.
- [ ] 2.2 `--single` run: one run per representative DAG on the committed workers. Each DAG must succeed alone.
  Record any DAG dropped from the set, with its task log; at least five DAGs must remain (design.md failure cases).
- [ ] 2.3 Red first: the DAG-load check (3 × 3) on the committed 1536Mi / concurrency 4. Expected FAIL on OOM kills.
  Record the per-worker report and the host CPU.
- [ ] 2.4 Sizing runs (D2): worker at `instances 1`, `memory 2560Mi`, concurrency 2, 3 and 4, one run each. Record
  B, peak working set per run, T, and m(c) for each c. Then run M336's guard with the worker at m(c) for each c, and
  record which c fit the steady state and the worker rollout without new violations elsewhere.
- [ ] 2.5 The user approves the worker memory and concurrency from the 2.4 table. Record the date and the user's
  words. If no c ≥ 2 fits, stop here with the table (D2).

## 3. The corrected workload and the check (lead-developer; 3.2 right after group 1, 3.1 and 3.3 after 2.5)

- [ ] 3.1 `test/e2e/workloads/airflow.cca`: the worker's approved memory and `AIRFLOW__CELERY__WORKER_CONCURRENCY`,
  with a comment naming M341 and the sizing runs. Set the measured B and T in the D3 test, with comments as the spec
  requires.
  Verify: `go test ./integration/ -run 'AirflowWorkerMemory|NodeMemoryShortfall|DefaultWorkloadsFit' -count=1 -v`.
  The memory test passes, the guard's steady state and `[rollout of "worker"]` cases place every instance, and no
  rollout case reports a violation missing from the base list (1.2).
- [ ] 3.2 `test/e2e/airflow_dag_load.sh` (D1): modes, sampling, judgement, cleanup, trap, `timeout` on every
  `cca exec`. Verify: the self-test from 1.3 passes, and `bash -n` and `shellcheck` are clean. Runs right after
  group 1, before group 2 (user decision 2026-12-20, design.md "Recorded decisions").
- [ ] 3.3 Documentation: `design/TESTING.md` (the hand-run check, how to run it, what it changes) and
  `design/graphs/CI_GRAPH.md` (the script and its self-test). Verify: `go test ./integration/ -run 'DocCrossCheck'
  -count=1` passes.

## 4. Main-session verification (after each hand-back)

- [ ] 4.1 Run the tests and lint myself, not from the report: `gofmt -l`, `golangci-lint run ./integration/...`,
  `go test ./integration/ -count=1`, `shellcheck` on both scripts. Record the results.
- [ ] 4.2 Read the implementation against every requirement and scenario in the spec, and look for reachable cases
  the spec or tests missed. Record the findings here.
- [ ] 4.3 Verification run on cca-iso: apply the corrected `airflow.cca` (it rolls the workers one at a time: record
  that both new workers are placed). Then run the DAG-load check (3 × 3). Expected PASS: every run succeeds, 0 OOM
  kills on both workers, concurrency reached. Record the per-worker report and the host CPU.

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
