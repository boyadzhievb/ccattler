# Tasks

Milestone M330. See proposal.md.
- **Requirements:** specs/initial-placement/spec.md and specs/controller-runner/spec.md.
- **Decisions:** design.md D1–D4. D1 and D2 are the user's decisions of 2026-12-19.
- **Base commit:** the commit that adds this change.
- **Evidence:** each ticked task records its evidence under its checkbox: command and result, commit, or run ID.

Who does what (CLAUDE.md):
- **The `lead-developer` subagent** (Sonnet, effort medium) implements groups 1–4 with `openspec-apply-change`.
- **The main session:** writes the records (group 0), verifies after each hand-back (group 5), runs the closing
  checks (group 6), and handles the reviews and the release.
- **The user** pushes and dispatches the Deploy Testbed run.

Rules for every test:
- **Inside the wait:** every assertion on a fact or a count that changes over time is inside the `waitFor` that checks
  it. Counts that must stay put are checked after a stated quiet window.
- **The grace period stays on:** no new test sets the grace period to zero.
- **No rerun until green:** a timing test that fails and passes without a code change is recorded as a test bug.

## 0. Records (main session, before apply)

- [x] 0.1 milestones.md, Phase 330: link `openspec/changes/placement-grace-deadline/`, the status (proposal in
  review, not approved for implementation), and the user's decisions D1 and D2 of 2026-12-19. Verify:
  `grep -n "placement-grace-deadline" milestones.md` finds the link; `openspec validate placement-grace-deadline
  --strict` passes.
  - **Done 2026-12-19:** milestones.md Phase 330 links the change; `openspec validate placement-grace-deadline
    --strict` reports "Change 'placement-grace-deadline' is valid".
  - **The user's review, 2026-12-19:** "Approved for local commit ... Keep task 0.2 open. This approval is for the
    proposal and milestone documentation only, **not implementation**."
  - **What the review approved, with conditions:**
    - placeable instances only, defined as valid, readable and evaluable requirements;
    - the expired start kept until the first placement, and cleaned up when the waiting instances are deleted;
    - only the start time persisted;
    - the 50 ms throttle, with tests for no tight loop, no duplicate wake, and the minimum interval;
    - clock skew in both directions, documented;
    - the upgrade as a one-time compatibility case.
  - **Clarification required before the commit:** D2's semantics across controllers, with a multi-controller test.
  - **Worked into the change before the commit:**
    - the spec requirement "Each controller has one registered deadline", with
      `TestRunnerKeepsEachControllerDeadlineSeparately`;
    - "An overdue deadline is throttled, and wakes are not queued twice", with
      `TestRunnerSameDeadlineReportedRepeatedlyWakesOnce`;
    - the placeable definition, with `TestSchedulerStartsNoHoldForInvalidRequestsOnly`;
    - design.md D2, D3, the failure table and the migration plan.
- [x] 0.2 The user approves the change for implementation. Record the date and the user's words. Apply starts only
  after this.
  - **Approved 2026-12-19:** "**M330 implementation is approved.** ... Proceed with M330 task 0.2 and implementation
    groups 1–6."
  - **Confirmed in the same message:**
    - each controller has its own deadline and timer;
    - at most one pending wake per controller;
    - placeable uses the existing scheduler filter;
    - the start persists until placement and is removed when the waiting instances are deleted;
    - the clock-skew and upgrade behaviour.
  - **Added acceptance condition:** a deadline that passes while a watch-triggered cycle runs must not lose its
    wake. Recorded before apply as a scenario in specs/controller-runner (under "An overdue deadline is
    throttled"), with `TestRunnerDeadlinePassedDuringRunningCycleIsNotLost`, and in design.md D2.
  - **Boundaries:** M330 before M329; no M329 implementation; main-session verification before the reviews; no
    push or release implied.

## 1. Tests first, recorded failing (lead-developer)

- [x] 1.1 Scaffolding without behaviour change, so the group 1 tests compile on the base:
  - the `DeadlineController` interface (design.md D2), which the runner does not use yet;
  - `types.UnplacedInitialPlacementGracePeriod`, the new key function and scan prefix (D1, D3), unused by the
    scheduler;
  - `Scheduler.NextReconcileDeadline()` returning the zero time;
  - `currentRebalanceTime` renamed `currentSchedulerTime`.

  Verify: `go build ./...` passes, and `go test ./scheduler/ ./controllers/ -count=1` passes unchanged.
  - **Done 2026-12-19, commit 59b9d54f:** `go build ./...` passes; `go test ./scheduler/ ./controllers/ ./types/
    -count=1` passes unchanged; `golangci-lint run ./...` 0 issues.
- [x] 1.2 Runner tests in `controllers/runner_deadline_test.go`, one per scenario in specs/controller-runner.
  Record each on the 1.1 commit: it fails on an assertion (not a build error), with its first failing assertion.
  Or it passes, with the reason; `TestRunnerControllerWithoutDeadlinesRunsOnlyOnEventsAndResync` is expected to
  pass, as a guard. Verify: `go test ./controllers/ -run 'TestRunner.*Deadline|TestRunnerControllerWithout' -count=1
  -v`, with the output saved and its path recorded.
  - **Tests in `controllers/runner_deadline_test.go`; output `/tmp/claude-1000/s/067747076047/scratchpad/m330/runner_tests_base.txt`, run with no runner
    change (the 1.1 behaviour).** First failing assertion of each:
    - `TestRunnerReconcilesControllerAtReportedDeadline`: "timed out waiting for: deadline-basic runs 2 cycles".
    - `TestRunnerWatchedChangeBeforeDeadlineRunsAtOnceAndKeepsReportedDeadline`: "deadline-watch runs 3 cycles"
      (the watch-started second cycle passes; the deadline cycle never comes).
    - `TestRunnerControllerWithoutDeadlinesRunsOnlyOnEventsAndResync`: **passes**, the expected guard.
    - `TestRunnerKeepsEachControllerDeadlineSeparately`: "deadline-a runs 3 cycles".
    - `TestRunnerReplacesDeadlineWithNewestReport`: the nearer-deadline case fails with "deadline-replace runs 3
      cycles"; the no-deadline case **passes** (guard: with no timer nothing runs at the 2 s mark either).
    - `TestRunnerPassedDeadlineIsRateLimited`: "cycles in 1 s = 1, want between 5 and 21". The lower bound
      (5 cycles) is mine, from design.md D2 ("still gets cycles"), so the test fails on the base; the upper bound
      and the 50 ms gap are the spec's.
    - `TestRunnerDeadlinePassedDuringRunningCycleIsNotLost`: "deadline-in-cycle runs 3 cycles".
    - `TestRunnerSameDeadlineReportedRepeatedlyWakesOnce`: "deadline-once runs 5 cycles".
    - `TestRunnerDeadlineCycleWithoutChangesCommitsNothing`: "deadline-quiet runs 2 cycles".
    - `TestRunnerShutdownStopsPendingDeadline`: **passes** on the base: no timer exists, so none can fire after the
      cancel; it guards task 2.1.
  - The tests use a local `deadlineTestMinimumDelay` (50 ms) because `minimumDeadlineWakeDelay` does not exist
    before 2.1; 2.1 switches them to the production constant.
- [x] 1.3 Scheduler tests in `scheduler/initial_placement_test.go` and `scheduler/initial_placement_runner_test.go`,
  and `TestClusterAutoscaleIgnoresGracePeriodReason` in clusterscale_test.go, one per scenario in
  specs/initial-placement. Record each as in 1.2. The cluster-scaling test is expected to pass, as a guard. Verify:
  the saved `-v` output.
  - **Output `/tmp/claude-1000/s/067747076047/scratchpad/m330/scheduler_tests_base.txt`.** Tests in `scheduler/initial_placement_test.go`,
    `scheduler/initial_placement_runner_test.go` and `controllers/clusterscale_test.go`. First failing assertion:
    - `TestSchedulerHoldsFirstPlacementAndRecordsGraceStart`: "grace start = "" (written false)".
    - `TestSchedulerPlacesOnceGracePeriodHasPassed`: "web-1 was not placed once the grace period had passed" (the
      base ignores the stored start and holds from its own first call).
    - `TestRestartedSchedulerContinuesStoredGracePeriod`: "web-1 was not placed at T + 10 s".
    - `TestSchedulerBoundsFutureOrUnreadableGraceStart`: both cases, "grace start = "" (written false)".
    - `TestSchedulerStartsNoHoldForInvalidRequestsOnly`: **passes** on the base: the base persists nothing and the
      reason is `invalid_resource_request` either way. It guards the narrowing of "placeable" in 3.1.
    - `TestSchedulerDoesNotHoldWithExistingPlacementsAndDeletesGraceStart`: "the leftover grace start was not
      deleted".
    - `TestSchedulerDoesNotRestartGracePeriodAfterItEnded`: the two `no_nodes` cycles pass on the base; it fails on
      a last step I added, "web-1 was not placed on the new node after the hold had ended" (a fresh scheduler
      starts a new in-memory hold).
    - `TestSchedulerStartsNewGracePeriodAfterWaitingInstancesWereGone`: "the grace start was not deleted after the
      waiting instances were gone".
    - `TestHeldInstanceReportsGracePeriodReason`: reason is "insufficient_capacity".
    - `TestHeldInstanceReportsGracePeriodReasonWithoutNodes`: reason is "no_nodes".
    - `TestHeldInstanceWithUnreadableRequestKeepsInvalidReason`: web-1's reason is "insufficient_capacity" (the
      `api-1` assertion on `invalid_resource_request` passes).
    - `TestSchedulerReportsGraceDeadlineOnlyWhileHolding`: "deadline while holding = 0001-01-01".
    - `TestRunnerPlacesHeldInstancesAtGraceDeadlineWithoutStoreChanges`: "timed out waiting for: web-1 is placed
      at the grace deadline".
    - `TestRunnerReportsNoNodesAtGraceDeadlineThenPlacesOnNewNode`: "no_nodes reported 10ms after the hold started,
      want about 1s".
    - `TestClusterAutoscaleIgnoresGracePeriodReason`: **passes**, the expected guard.
- [x] 1.4 `TestSimulatedClusterAddsNoNodesDuringGracePeriod` in `cmd/cca/simulated_cluster_grace_test.go` (design.md
  D4). Record it failing on the base with `auto-node-*` facts written. Verify: the saved `-v` output.

  - **Output `/tmp/claude-1000/s/067747076047/scratchpad/m330/simulated_cluster_base.txt`:** fails on the base with "auto-node facts were written during the
    hold, before every instance ran: 28 keys, first observed/node/auto-node-1". (Without the early check the run
    reached 4 auto-nodes and the hold ended only after 30 s, the resync.) The controller set is `coreControllers()`
    plus `NewClusterAutoscaleController(infra.NewSimulatorInfraProvider(...))`, the set of the local demos; the
    grace period is set to 1 s on the scheduler in that list.
## 2. Runner deadline (lead-developer)

- [x] 2.1 D2: `rearmControllerDeadline`, the per-loop timer, the `minimumDeadlineWakeDelay` constant with its
  comment, a deadline cycle run as a full cycle, and the timer stopped on shutdown. Verify: every 1.2 test passes;
  `go test -race ./controllers/ -count=1` passes.
  - **Done 2026-12-19 (commit 938f8dd4):** `deadlineWakeTimer` in controllers/runner.go with
    `rearmControllerDeadline`, `minimumDeadlineWakeDelay` (50 ms), a deadline wake that runs a full cycle (shared
    with the resync in `runFullCycleAfterDrain`), the timer stopped by `defer`. The group 1.2 tests now use the
    production constant. All 10 pass: `go test ./controllers/ -run 'TestRunner.*Deadline|TestRunnerControllerWithout'
    -count=1 -v`; under `-race`, output `/tmp/claude-1000/s/067747076047/scratchpad/m330/runner_tests_green_race.txt`; `go test -race ./controllers/ -count=1`
    ok.
- [x] 2.2 Check the unchanged path: no extra allocation or timer for controllers without the interface. Run
  `go test ./controllers/ -run TestRunnerControllerWithout -count=5`, and read the diff of
  `runReconcileSelectLoop`. Record both.

  - **Result:** `go test ./controllers/ -run TestRunnerControllerWithout -count=5` ok. Diff of
    `runReconcileSelectLoop`: `newDeadlineWakeTimer` returns a nil pointer for a controller without the interface
    (one type assertion per loop start, no timer, no allocation); each method is a nil-receiver return; the select
    gets one more case on `pendingWake()`, a nil channel for such a controller, which never fires; the resync
    branch moved into `runFullCycleAfterDrain`, same calls and log text.
## 3. Scheduler hold (lead-developer)

- [x] 3.1 D3: `decideInitialPlacementHold` from the persisted start, following the table in design.md, with the
  grace change first in the bookkeeping budget. The scan prefix is added to `Watch()`. `firstPendingSeenAt` is
  removed, and the start and expiry logs follow D3. Verify: the 1.3 tests of the hold and of the start's lifetime
  pass.
  - **Done 2026-12-19 (commit 4afda393):** `decideInitialPlacementHold`
    in scheduler/scheduler.go follows the D3 table; the grace put or delete comes first in the bookkeeping budget
    (`bookkeepingBudget = 40 - len(hold.changes)`); `Watch()` has the new prefix; `firstPendingSeenAt` is gone;
    the start and expiry logs follow D3. The new key's prefix is also added to the scheduler's write domain in
    controllers/topological_sort.go (without it the runner drops the put). The 1.3 hold and lifetime tests pass,
    output `/tmp/claude-1000/s/067747076047/scratchpad/m330/scheduler_tests_green.txt`.
  - **Two existing tests changed, because they encoded the in-memory start:** `TestControllerInterface` (13 watch
    prefixes, one more) and `TestGracePeriodExpiresAndPlaces` (now feeds the written start back as a stored fact
    and steps an injected clock instead of `time.Sleep`). No other existing test changed.
- [x] 3.2 D1: the `holding` input to `emitUnplacedDemandFacts` and `classifyUnplacedReason`, in the order of D1.
  Verify: the 1.3 reason tests pass.
  - **Done (same commit):** `emitUnplacedDemandFacts` and `classifyUnplacedReason` take `holding`; the order is
    invalid request, then the grace reason, then today's reasons. The 1.3 reason tests pass.
- [x] 3.3 The deadline report: `NextReconcileDeadline` returns the deadline of the last cycle. Verify: the two
  runner-and-scheduler tests and `TestSimulatedClusterAddsNoNodesDuringGracePeriod` pass;
  `go test -race ./scheduler/ ./controllers/ ./cmd/cca/ -count=1` passes.

  - **Done (same commit):** `Reconcile` stores the computed deadline under `schedulerMutex`;
    `NextReconcileDeadline` returns it. `go test ./controllers/ ./scheduler/ ./cmd/cca/ ./types/ -count=1` ok;
    `go test -race ./controllers/ ./scheduler/ ./cmd/cca/ -count=1` ok; `golangci-lint run ./...` 0 issues;
    `TestSimulatedClusterAddsNoNodesDuringGracePeriod` passes (was failing with 28 auto-node keys on the base).
## 4. Documentation and graphs (lead-developer)

- [x] 4.1 Flow 42 in design/runtime-invariant-flows.md (design.md "Flow"). In design/scheduler-rebalancing.md §1:
  the persisted start, the deadline and the reason, replacing "0 in tests" where it is now wrong.
  design/etcd-schema.md: the new key and its writer, and the scheduler's watch row. Verify: every function named
  exists (`grep -n "func <name>"`).
  - **Done 2026-12-19 (commit c7e978ea):** Flow 42 appended to design/runtime-invariant-flows.md
    (and a clause at the scheduler line of the unplaced reasons); design/scheduler-rebalancing.md §1 (persisted
    start, deadline, reason, "placeable", upgrade; "0 in tests" now reads "most unit tests set 0");
    design/etcd-schema.md (the key in the derived tree and the scheduler's watch row). Every function named exists:
    `grep -n "func .*<name>("` finds one definition each for `decideInitialPlacementHold`, `findStoredFactValue`,
    `NextReconcileDeadline`, `currentSchedulerTime`, `rearmControllerDeadline`, `newDeadlineWakeTimer`,
    `runFullCycleAfterDrain`, `pendingWake`.
- [x] 4.2 SCHEDULING_GRAPH.md (the hold tree, the classification order, the watch prefixes) and
  CONTROLLER_DATA_FLOW_GRAPH.md §1 (the deadline timer, the constant table, and the `min_healthy_time` note). Verify:
  the line numbers cited match the code at the closing commit.
  - **Done (same commit):** SCHEDULING_GRAPH.md: the hold tree, the classification order, the watch prefix, the
    writes, deletes and reads tables, the reverse index and constants, and the line numbers of the §1 tree and the
    functions I touched, taken from the code at this commit. CONTROLLER_DATA_FLOW_GRAPH.md §1: the select-loop tree
    with the deadline timer, `minimumDeadlineWakeDelay` in the constants table, every runner line number shifted by
    this change, the scheduler's watch and write lists and its write-domain row, and the `min_healthy_time` note
    pointing at `DeadlineController` as a possible follow-up. The other line numbers of SCHEDULING_GRAPH.md §2-§6
    were not re-derived. They were not touched by this change, and the main session's closing pass should re-check
    them against the closing commit.
- [x] 4.3 Lists of unplaced reasons: design/milestones/m78-capacity-state-machine.md is history, so leave it. Update
  any current doc that lists the reasons; record which files were checked.

  - **Checked** (`grep -rln "insufficient_capacity\|unsatisfiable_constraint\|no_nodes"` over `*.md`): milestones.md,
    milestones-archive.md and design/milestones/m78-capacity-state-machine.md are history, left alone; the
    design/dsl-reference.md:156 and openspec/specs/{resource-requests,service-rollout} uses name one reason in
    one scenario, not the list, left alone; design/scheduler-rebalancing.md, runtime-invariant-flows.md and both
    graphs updated. Go code that lists reasons: clusterscale.go:282 (allow-list, no change) and the rollout text
    (no change).
## 5. Main-session verification after each hand-back (CLAUDE.md, user decision 2026-12-13)

- [x] 5.1 The main session itself:
  - runs `go test -race ./controllers/ ./scheduler/ ./cmd/cca/ -count=1`, gofmt and golangci-lint, rather than
    relying on the report;
  - reads the implementation against every requirement and scenario in both specs, and against D1–D4, the failure
    table and the budget section;
  - looks for reachable cases the spec or tests missed, at least:
    - a watch-loss restart of the controller loop with a deadline pending;
    - a conflict retry in the deadline cycle;
    - an HA leader change during a hold;
    - a hold whose only pending services have unreadable requests;
    - the timer firing during the debounce of a watch trigger;
    - the timer firing while a cycle runs: a stale fire must not become a second wake;
    - two controllers with deadlines: one controller's report or wake must not touch the other's;
  - records its findings here, each fixed or rejected with one line of reasoning.

  **Main-session verification, 2026-12-19,** at 9370b616, after the lead-developer hand-back. Outputs are in
  /tmp/claude-1000/s/067747076047/scratchpad/m330/verify/.

  Checks run by the main session:
  - `gofmt -l` on the changed Go files: empty.
  - `golangci-lint run ./...`: 0 issues.
  - `go test -race ./controllers/ ./scheduler/ ./cmd/cca/ ./types/ -count=1`: all ok (`race.txt`).
  - Repeat runs:
    - the 10 runner deadline tests, `go test -race ... -count=5`: ok (`runner_repeat.txt`);
    - the scheduler grace tests, `-race -count=5`: ok (`sched_repeat.txt`);
    - `TestSimulatedClusterAddsNoNodesDuringGracePeriod`, `-count=3`: ok (`sim_repeat.txt`).

  Read against the specs and design:
  - runner.go `deadlineWakeTimer`: re-armed first in every loop iteration; nil for controllers without the
    interface; one `time.Timer`, so one pending wake; full cycle of that controller only; stopped by `defer`.
  - scheduler.go `decideInitialPlacementHold`: matches the D3 table, uses the existing filter
    (`placeableUnplaced`), and its change goes first in the 40-change budget. The reason ranks after
    `invalid_resource_request`. `NextReconcileDeadline` and `Reconcile` both hold `schedulerMutex`.
  - Other readers of the reason: rollout_plan.go `describeWaitingInstance` prints it generically, and
    clusterscale.go:282 is an allow-list. No other code switches on unplaced reasons.

  Cases checked:
  - **Watch-loss restart:** the loop returns, `defer` stops the timer, and the restarted loop arms it from the
    first cycle's report. OK.
  - **Conflict retry:** `Reconcile` reruns, and the deadline is the last attempt's. OK.
  - **HA leader change:** the new leader's scheduler reads the stored `started_at`
    (`TestRestartedSchedulerContinuesStoredGracePeriod`). OK.
  - **Only unreadable requests pending:** no hold (`TestSchedulerStartsNoHoldForInvalidRequestsOnly`). OK.
  - **Timer fires during the debounce:** the cycle after the debounce starts after the deadline and sees it as
    passed. The re-arm drops the fire. OK.
  - **Timer fires during a cycle:** covered by `TestRunnerDeadlinePassedDuringRunningCycleIsNotLost`. OK.
  - **Two controllers:** each loop has its own timer (`TestRunnerKeepsEachControllerDeadlineSeparately`). OK.

  Findings:
  - **Fixed (885bb04a, lead-developer rework):** SCHEDULING_GRAPH.md reverse-index rows of touched functions cited
    stale lines: `emitUnplacedDemandFacts` :1022 instead of :1091, `classifyUnplacedReason` :1077 instead of
    :1149, and their neighbours. Rechecked against the code: all match.
  - **Rejected as out of scope:** the other stale reverse-index rows of SCHEDULING_GRAPH.md. There were 80 at the
    base 7e10f702 and 72 at 9370b616, so this drift predates M330.
  - **Accepted as designed (failure table, "Store error in the snapshot read"):** suppose the snapshot read keeps
    failing after the grace deadline has passed, as during an etcd outage that starts during a hold. `Reconcile`
    is not called, the last deadline stays, and the scheduler retries every 50 ms, logging two errors per attempt
    until the store returns. The approved design states this retry. No change without the user's decision.
  - **Accepted, stricter than the spec scenario:**
    - `TestRunnerPassedDeadlineIsRateLimited` also requires at least 5 cycles in 1 s;
    - `TestSchedulerDoesNotRestartGracePeriodAfterItEnded` adds a last step that places at once once a node is
      alive.

    Both tighten the scenario and weaken nothing.
  - **Accepted, needed and in scope:** controllers/topological_sort.go:90 adds the new prefix to the scheduler's
    write domain. Without it, the runner drops the put. That is how the "single writer" fencing in design.md is
    enforced.
  - **Accepted:** two existing tests changed, `TestControllerInterface` (13 watch prefixes) and
    `TestGracePeriodExpiresAndPlaces` (injected clock instead of the in-memory start). They encoded the removed
    in-memory start.

## 6. Closing checks

- [x] 6.1 Lint and unit tests: `gofmt -l` prints nothing; `golangci-lint run ./...` and `golangci-lint run
  --build-tags etcd_integration ./...` report 0 issues; `go test ./... -count=1` and
  `go test -race -short -tags etcd_integration ./... -count=1` pass (the tag needs `ETCD_BIN`). `openspec validate
  placement-grace-deadline --strict` passes. Record the commit and the results.

  **Run 2026-12-19 at 4ce96cc9 by the main session.** Outputs are in
  /tmp/claude-1000/s/067747076047/scratchpad/m330/verify/.
  - `gofmt -l $(git ls-files '*.go')`: empty.
  - `golangci-lint run ./...`: 0 issues.
  - `golangci-lint run --build-tags etcd_integration ./...`: 0 issues.
  - `openspec validate placement-grace-deadline --strict`: valid.
  - `go test ./... -count=1`: exit 0, 21 packages ok (`full2.txt`).
    - The first attempt (`full.txt`) failed `TestCLIServerDependentCommands/get_nodes`. This was a test-environment
      fault caused by the main session itself: two `cca demo-distributed` runs of 6.2 were listening on
      127.0.0.1:9770 at the same time. The test's CLI therefore read the demo's node-1..3 instead of the test
      server's `local` node. Nothing in the code changed:
      - `go test ./cmd/cca/ -count=1` alone passed (`cmdcca_rerun.txt`);
      - the full rerun with no demo running passed (`full2.txt`).
  - **Open:** `go test -race -short -tags etcd_integration ./... -count=1` was not run. There is no etcd binary on
    this machine (`ETCD_BIN` unset, no `etcd` on `PATH`). It is left to CI `test.yml`, which provides `ETCD_BIN`, on
    the user's push. 6.1 stays unticked until that job passes.
  - **Closed 2026-12-19:** CI Test run 50521484792 on 301dd7da (after the push) passed. Its step "Test with race
    detector (with the etcd tier)" ran `go test -race -short -count=1 -timeout=10m -tags etcd_integration ./...`:
    0 `--- FAIL`, and controllers, scheduler and cmd/cca all ok. The lint, build, govulncheck and audit jobs also
    passed. Log: ~/ccattler-handoff/m330/test-50521484792.log.
- [x] 6.2 Manual run: `cca demo-distributed`, built from the closing commit and run until its instances are
  `running`, writes no `auto-node-*`. Record the output path and the count of `auto-node` lines, which must be 0.

  **Run 2026-12-19:** the binary was built from 4ce96cc9, and `timeout 60 cca demo-distributed` was run
  (`demo_distributed.txt`).
  - It printed 0 `auto-node` lines.
  - The hold started at 17:28:31.685 and expired at 17:28:41.690 (10.005 s).
  - In the final status, 10 of 10 instances are `running` on node-2 and node-3. node-1 is `unreachable`, because the
    demo kills it on purpose.

  For comparison, the base binary (7e10f702) printed 252 `auto-node` lines and grew to 9 nodes
  (`demo_distributed_base.txt`).
- [x] 6.3 Independent review: `code-reviewer` (Opus, effort high) reviews the milestone diff against both specs, the
  design and this checklist. It runs the group 1 tests on the base commit and confirms that the ones recorded failing
  fail there. Then comes the patterns review against design/Anti-pattern.md and its references. `security-audit`
  is not required: nothing in this change touches auth, secrets, enrollment or the network. At most two rounds;
  after each round the main session stops and waits for the user's go. Each finding is recorded as fixed or
  rejected, with one line of reasoning.

  **Round 1 (2026-12-19, range 7e10f702..e65aea28, code-reviewer Opus high, two runs in parallel).** Reports and
  outputs are in /tmp/claude-1000/s/067747076047/scratchpad/m330/review1/ (`correctness.md`, `patterns.md`,
  `base_*.txt`, `head_race_*.txt`).
  - **Correctness: APPROVE, no admitted finding.** The Codex adversarial review (`--base 7e10f702 --scope branch`)
    approved with 0 findings.
    - On the base, the recorded tests fail as recorded: 8 runner tests (including
      `TestRunnerDeadlinePassedDuringRunningCycleIsNotLost`), 13 scheduler tests, and the simulated cluster ("28
      keys, first observed/node/auto-node-1"). The 4 guards pass.
    - The base used was 59b9d54f plus the bbe3898b tests, because 1.2 records on the 1.1 commit and the tests do
      not compile on 7e10f702. The main session checked the outputs: 8+13+1 FAIL, 33 PASS on head with `-race`,
      and the 4 packages ok.
    - The reviewer traced the in-cycle timer fire in the runner code itself, not only in the test: the late fire
      is dropped by `Reset` (Go 1.26 timers), and the re-arm from the cycle's report restores the wake.
  - **Patterns: REQUEST CHANGES, 5 findings, all maintainability.** None affects correctness. Codex approved with
    0. The main session confirmed each one in the code:
    - **P1 (confirmed):** the one-shot `decide` closure (`if cycleIndex == 0`) is copied 7 times in
      controllers/runner_deadline_test.go (:222, :251, :318, :432, :471, :506, :536). The fixed-deadline closure is
      copied at :245-261 and :465-481. Fix: helper functions that return the closures.
    - **P2 (confirmed):** `waitForCondition` (runner_deadline_test.go:171) is a third copy of
      `waitForProjectorCondition` (event_projector_replay_overflow_test.go:76) and of `waitForStoreCondition`
      (scheduler), with a hard-coded 5 ms poll. Fix: reuse the existing helper, or one shared helper.
    - **P3 (confirmed):** the placed-instance assertion is copied 5 times in scheduler/initial_placement_test.go
      (:142, :160, :189, :227, :254), next to `assertNotPlaced`. Fix: `assertPlaced`.
    - **P4 (confirmed):** the receiver `wakeTimer` of `deadlineWakeTimer` shadows its field `wakeTimer`, so the code
      reads `wakeTimer.wakeTimer` (controllers/runner.go:416-429). Fix: rename the receiver to `deadlineTimer`.
    - **P5 (confirmed):** CONTROLLER_DATA_FLOW_GRAPH.md:847 still lists `runReconcileSelectLoop (watch/resync)` as
      a caller of `executeReconciliationCycle`. The resync and deadline paths now call it from
      `runFullCycleAfterDrain` (runner.go:491).
  - **User decision (2026-12-19):** "yes, fix P1–P5 and run the round 2 patterns check".

  **Rework 7f19eedc (lead-developer):** P1–P5 are fixed, as follows:
  - P1: `deadlineAfterFirstCycle` and `fixedDeadlineUntilPassed` replace the copied closures;
  - P2: `waitForConditionWithin` in event_projector_replay_overflow_test.go, using the named 10 ms poll constant;
  - P3: `assertPlaced`;
  - P4: the receiver is renamed `deadlineTimer`;
  - P5: the graph row now names the watch path and `runFullCycleAfterDrain` (resync, deadline).

  **Main-session check:**
  - `gofmt -l controllers scheduler`: empty.
  - `golangci-lint run ./...`: 0 issues.
  - `go test -race ./controllers/ ./scheduler/ ./cmd/cca/ -count=1`: all ok (verify/`rework_race.txt`).
  - Reading the diff: the only change in runner.go is the receiver rename. Each helper computes the same deadline
    and the same "passed" value as the closure it replaces, and no assertion was removed. Polling went from 5 ms to
    10 ms, which no timing assertion depends on: the gaps come from the cycle start times the controller records.

  **Round 2 (patterns, rework diff fba055c5..7f19eedc only; code-reviewer Opus high): APPROVE, no admitted
  finding.**
  - P1–P5 are all resolved. There is no behaviour change and no test is weakened.
  - The Codex adversarial review (`--base fba055c5 --scope branch`) approved with 0 findings.
  - Report: /tmp/claude-1000/s/067747076047/scratchpad/m330/review2/patterns.md.
  - This was the last of the two allowed review rounds, so 6.3 is closed.
- [x] 6.4 A full Deploy Testbed run (the job summary says `full run`) on the closing commit, dispatched by the user.
  Record the run ID and the result. From `cca-deploy-ctrl`'s `cca-server` journal of that run, record the
  "initial placement grace period started" and "grace period expired" lines. The expiry must come within 1 s of
  start + 10 s.

  **Closing run: Deploy Testbed Cluster 50521513059.** The user dispatched it 2026-12-19 18:08Z on 301dd7da
  (checkout 301dd7da6471, binary built from source in the run). Log: ~/ccattler-handoff/m330/run-50521513059.log.
  - **Result:** success.
    - `run_kind=full`: workload `airflow,whoami,whoami-multiport,gate-tls` (the default), `skip_checks=` empty,
      `run_adversarial=true`, `adversarial_cases=` empty (every case).
    - The run summary reports RUN_KIND full, DEPLOY_OUTCOME success and REPLAY_OUTCOME success.
    - The adversarial replay reports "51 passed, 0 failed, 0 skipped". There is no FAIL marker in the log.
  - **`cca-server` journal on cca-deploy-ctrl since 18:00Z:**
    ```
    18:10:03.095 WARN  scheduler: initial placement grace period started duration=10s pending_instances=1 alive_nodes=3 stored_start=
    18:10:13.096 INFO  scheduler: grace period expired, proceeding with placement pending_instances=6 alive_nodes=3
    ```
    - The journal timestamps are 18:10:03.095654 and 18:10:13.097191, so the expiry comes at start + 10.0015 s,
      within the required 1 s. The `stored_start=` field exists only in M330, which confirms the build.
    - 0 `auto-node` lines in that journal.
  - **Other push CI on 301dd7da, all success:** Test 50521484792, E2E Cluster Test 50521484751, CodeQL 50521484747,
    Trivy 50521484772, Pages 50521484759.

## Workflow follow-up

- Release with `scripts/release.sh M330 <version>`, or bundled with M329 if the user decides so, then archive this
  change with its specs synced.
