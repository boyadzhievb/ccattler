# Design: placement-grace-deadline (M330)

## Context

The scheduler holds the first placement on a cluster with no placements for `initialPlacementGracePeriod` (10 s,
scheduler/scheduler.go:30, M135), so agents can register before instances are spread. Today:
- **The start is in memory.** `shouldDeferInitialPlacement` (:197) keeps it in `Scheduler.firstPendingSeenAt`. It
  resets the field when the hold ends, so with no alive node the next cycle starts a new hold.
- **Held instances get the wrong reason.** `emitUnplacedDemandFacts` (:1022) still runs for them, and
  `classifyUnplacedReason` (:1085) gives `no_nodes` or `insufficient_capacity`. `controllers/clusterscale.go:282`
  counts both as demand.
- **Nothing wakes the scheduler at the deadline.** The runner (controllers/runner.go) runs a controller on a
  watched change, after a 50 ms debounce, and on the 30 s resync ticker (:31, :363). No controller can ask to run
  at a time it names. CONTROLLER_DATA_FLOW_GRAPH.md already records another wait that depends on the resync (a
  rollout's `min_healthy_time`).

Evidence (milestones.md, Phase 330):
- **Demo:** the hold ended after 30 s.
- **Deploy cluster, 2026-12-19:** it ended after 10.016 s, because some watched fact changed 16 ms after the
  deadline.

Decisions D1 (the new reason, also with no alive nodes) and D2 (a runner deadline) are the user's, 2026-12-19. They
asked that deadlines be recomputed from persisted facts after a restart, that the runner's change be checked for
extra cycles and writes, and for tests of an unchanged store, no alive nodes, an event before the deadline, and
shutdown.

The user reviewed the proposal on 2026-12-19 and approved it for a local commit, not for implementation. That review
added these clarifications, worked into D2, D3, the failure table and the migration plan:
- the definition of a placeable instance;
- cleanup when the waiting instances are deleted;
- the throttle's meaning and its tests;
- both directions of clock skew;
- a one-time upgrade boundary;
- D2's deadline semantics across controllers, with a multi-controller test.

## Goals / Non-Goals

**Goals:**
- **The right reason:** a held instance reports `initial_placement_grace_period`, and cluster scaling ignores it.
- **A real deadline:** the hold ends at its deadline on any cluster, through a general runner mechanism that
  controllers can opt into.
- **A persisted start:** a hold continues across a restart or a leader change, and ends at most once.

**Non-Goals:**
- Moving other time-based waits (rollout `min_healthy_time`, the progress deadline) onto the new mechanism.
- Changing the 10 s length, or when a hold applies.
- Persisting the runner's timers. A runner learns each deadline again from the controller's first cycle.

## Decisions

### D1 — The new reason (user decision 2026-12-19)

- **The constant:** `types.UnplacedInitialPlacementGracePeriod UnplacedReason = "initial_placement_grace_period"` in
  types/state.go, with a comment.
- **The classification:** `emitUnplacedDemandFacts` gets a `holding bool`. Order in `classifyUnplacedReason`:
  1. `invalid_resource_request` first, as today: it is a config error, unrelated to timing.
  2. Then, while holding, `initial_placement_grace_period`.
  3. Then the reasons of today, `no_nodes` included.
- **Cluster scaling** already counts only `insufficient_capacity` and `no_nodes` (clusterscale.go:282), so it needs
  no change. `TestClusterAutoscaleIgnoresGracePeriodReason` guards it and is expected to pass on the base.
- **Other reader:** the rollout controller only turns the reason into "waiting for …" text (rollout_plan.go:240). It
  needs no change.
- **Rejected:** writing no unplaced fact while holding (option B). Operators would see nothing explaining the wait.

### D2 — A controller can report its next deadline (user decision 2026-12-19)

- **The interface,** in controllers/controller.go, next to `DeltaController`:
  `DeadlineController interface { Controller; NextReconcileDeadline() time.Time }`. A zero time means no deadline.
  The runner calls the method after every cycle, from the same goroutine that ran the cycle. The implementation
  takes the controller's own mutex.
- **In `runReconcileSelectLoop`:** one `*time.Timer` per controller loop, and a nil channel when there is no
  deadline.
  - **Arming:** on entry (after the initial cycle in `runControllerLoop`) and after every cycle, whatever started
    it, the loop calls `rearmControllerDeadline`. It stops the old timer, and for a non-zero deadline arms
    `max(deadline − now, minimumDeadlineWakeDelay)`. The new constant `minimumDeadlineWakeDelay` is 50 ms, a
    named constant of its own. It's a bounded throttle for overdue deadlines: a controller that keeps reporting a
    passed deadline still gets cycles, but no two deadline wakes come less than 50 ms after the cycle before. It
    doesn't stop a misbehaving controller from asking again; that's a bug in the controller.
  - **One pending wake:** stopping the old timer before arming the new one means a controller never has more than
    one pending deadline wake. Reporting the same deadline after several watch-triggered cycles re-arms the same
    single timer and adds no wake. With go.mod at Go 1.26, timer channels follow the Go 1.23 semantics: after `Stop`
    or `Reset`, no stale value is received, so no manual drain is needed.
  - **A deadline that passes during a cycle is not lost** (the user's acceptance condition, 2026-12-19).
    - A fire that lands while a cycle runs is dropped by the re-arm. That's safe because the timer is always re-armed
      from the report of the cycle that just finished.
    - If that cycle evaluated the grace period before the deadline, it still held, so it reports the same deadline,
      now passed. The runner arms the minimum delay, and a cycle follows about 50 ms later.
    - If the cycle saw the deadline as passed, it acted on it and reports no deadline.
    - So the dropped fire is never the only record of the deadline. The deadline lives in the controller's report,
      not in the timer. `TestRunnerDeadlinePassedDuringRunningCycleIsNotLost` covers it.
  - **When the timer fires:** the loop drains the delta buffer and runs a full cycle (`deltaEvents` nil), exactly as
    on a resync. It is the same `executeReconciliationCycle`: one snapshot read, input key guards, conflict retry.
    A proposal of nothing commits nothing.
  - **Shutdown:** `ctx.Done()` comes first in the select, and the timer is stopped by `defer`. When the loop restarts
    after a lost watch, the timer is created again from the next cycle's report.
- **Deadline semantics across controllers** (clarified by the user, 2026-12-19):
  - Each controller has one registered deadline. Its next report replaces it, and a report of no deadline clears
    it.
  - One controller's report never touches another's. The runner already runs each controller in its own loop
    (`runControllerLoop`, one goroutine per controller), so the registration and its timer live in that loop. Every
    controller is woken at its own deadline, which means the earliest registered deadline across all controllers is
    always the first deadline wake. Example: A reports 10:10 and B reports 10:05. B wakes at 10:05, A at 10:10, and
    if A later moves to 10:20, B's 10:05 is unaffected.
  - A deadline wake runs only the controller whose deadline it is. The others don't run, which answers the user's
    concern about unneeded controller activity.
  - A single runner-wide timer over the minimum of all deadlines would give the same wake times. It would need
    shared state across the controller goroutines and a dispatch step, for nothing gained, so I rejected it.
  - `TestRunnerKeepsEachControllerDeadlineSeparately` covers it.
- **Earliest wins within a controller** is that controller's job: it reports its earliest outstanding deadline.
  A deadline that no longer applies is cleared by the next report, not left to fire.
- **Controllers without the interface** never get a timer: `rearmControllerDeadline` returns at once after the type
  check. That path is the only change they see.
- **Rejected:** changing `Controller.Reconcile` to return a requeue time, as controller-runtime does. It would touch
  every controller and test. An optional interface follows `DeltaController` and `PostCommitController`.
- **Rejected:** shortening the resync interval. Every controller would pay for one hold.

### D3 — The grace start is a fact

- **The key:** `derived/scheduler/initial_placement_grace/started_at`. The value is Unix milliseconds in decimal,
  like `derived/instance/{id}/drain_since`. There is a key function and a scan prefix
  `types.ScanDerivedSchedulerInitialPlacementGrace`, added to `Scheduler.Watch()`: the runner passes only watched
  prefixes to `Reconcile`. The scheduler's own put wakes it once, which is harmless: the next cycle changes
  nothing.
- **`shouldDeferInitialPlacement`** becomes `decideInitialPlacementHold(facts, placements, placeableUnplaced, now)`,
  which returns `(holding bool, deadline time.Time, changes []Change)`. `firstPendingSeenAt` is removed.

  | State | Holding | Change |
  |---|---|---|
  | placements exist, or no placeable instance waits | no | delete the fact if present |
  | grace period ≤ 0 (`SetPlacementGracePeriod(0)`, chaos) | no | delete the fact if present |
  | fact missing, unreadable or later than now | yes, deadline now + grace | put now |
  | now < start + grace | yes, deadline start + grace | none |
  | now ≥ start + grace | no | none: the fact stays until placement begins |

- **Placeable instances only** (approved by the user, 2026-12-19).
  - Placeable means the scheduling requirements are readable, valid and evaluable. It doesn't mean a node can take
    the instance now. In code, that's `placeableUnplaced` from `excludeInvalidRequestInstances` (scheduler.go:139):
    unplaced instances without `derived/scheduler/invalid_resource_request/{id}`.
  - So:
    - with no alive node, an instance is placeable and is held with the grace reason;
    - with valid requirements but too little capacity, or an unsatisfiable constraint, it is held as well;
    - with an invalid request, it is not placeable, starts no hold, and keeps `invalid_resource_request`
      (`TestSchedulerStartsNoHoldForInvalidRequestsOnly`).
  - Today the hold counts every unplaced instance, so this change narrows it.
- **Deleted instances:** `started_at` is one fact per cluster, not per instance. When the waiting instances are
  deleted, the first row of the table applies: no placeable instance waits, so the next cycle deletes the fact. The
  per-instance unplaced facts of deleted instances are removed by `cleanupStaleUnplacedFacts`, as today.
  `TestSchedulerStartsNewGracePeriodAfterWaitingInstancesWereGone` covers it.
- **Not restarting** after the hold ends follows from the last row of the table. The fact stays, so a cluster with
  no node keeps `no_nodes`, and the autoscaler sees steady demand. This fixes the hold restarting every 10 s.
- **The clock:** the hold uses the scheduler's injected clock. `currentRebalanceTime` becomes
  `currentSchedulerTime`, used by the hold and the rebalance cooldown, so tests can step time without sleeping.
- **The deadline report:** `Reconcile` stores the deadline it computed (zero when not holding) in a field under
  `schedulerMutex`. `NextReconcileDeadline` returns it. It is recomputed from facts in every cycle, so nothing
  depends on it surviving.
- **Logs:** the existing WARN "initial placement grace period started" is logged when the scheduler writes the
  fact. The INFO "grace period expired, proceeding with placement" is logged in the first cycle that stops holding
  after one that held. An in-memory `heldInPreviousCycle` field serves the logs only. The deploy-cluster check reads
  these two lines.

### D4 — Tests

- **The runner,** `controllers/runner_deadline_test.go`: the ten runner tests of specs/controller-runner,
  including the multi-controller test and the single-wake test, with fake `DeadlineController`s that count and
  timestamp their cycles, on the memory store, with the resync set to 1 h.
  Timings are wide enough for `-race` on CI: a tolerance of 200 ms on a 300 ms deadline. Tests assert counts only
  after a quiet window, inside `waitFor` where the count changes over time.
- **The scheduler,** `scheduler/initial_placement_test.go`: the scheduler unit tests of specs/initial-placement,
  with the injected clock, calling `Reconcile` on built facts.
- **The real runner and scheduler,** `scheduler/initial_placement_runner_test.go`:
  `TestRunnerPlacesHeldInstancesAtGraceDeadlineWithoutStoreChanges` and
  `TestRunnerReportsNoNodesAtGraceDeadlineThenPlacesOnNewNode`. The store is in memory, the resync is 1 h, the
  grace period 1 s, with the real clock, and there are no agents: node facts are written once, so nothing else
  writes.
- **Cluster scaling,** in clusterscale_test.go: `TestClusterAutoscaleIgnoresGracePeriodReason`.
- **The simulated cluster,** `cmd/cca/simulated_cluster_grace_test.go`: `TestSimulatedClusterAddsNoNodesDuringGracePeriod`.
  It builds the controller set the demos use (`coreControllers` plus cluster scaling with
  `SimulatorInfraProvider`), three simulated nodes with agents, and a grace period of 1 s. It applies four
  instances, waits until all are `running`, and checks that no `observed/node/auto-node-*` was written. This is the
  demo defect as a test: on the base it fails with the auto-nodes.
- **No test sets the grace period to zero,** except the existing ones that already do.

## Failure cases

| Case | Behaviour |
|---|---|
| Server restarts or leader changes during a hold | The new scheduler reads `started_at` and holds until start + grace. The new runner arms the timer from its first cycle |
| Server down longer than the grace period during a hold | At start the hold has passed and the first cycle places normally, on nodes still marked alive. The node failure controller marks a node without heartbeats `unreachable` after the lease timeout, as today |
| New leader's clock is behind (the start reads as future) | Rewritten as now, which in effect restarts the hold: it lasts at most one more grace period. Accepted (user, 2026-12-19): the hold is an optimisation, not a safety property |
| New leader's clock is ahead | The remaining hold is shortened by the skew, to none at worst. Accepted on the same grounds |
| `started_at` unreadable | Rewritten as now, with a WARN naming the value |
| Store error in the snapshot read | No reconcile and no commit (reconciliation-consistency). The runner still asks for the deadline, which is the last computed one, so the timer retries at the deadline or after 50 ms |
| Commit conflict | The runner's retry reruns `Reconcile`. The deadline comes from the last attempt |
| Controller keeps reporting a passed deadline (bug) | At most one cycle per `minimumDeadlineWakeDelay` (50 ms), and `TestRunnerPassedDeadlineIsRateLimited` covers it |
| Runner context cancelled | Timer stopped; no cycle after cancel |
| All pending instances removed during a hold | Next cycle deletes `started_at`. A later first instance starts a new hold |

## Store keys and fencing

| Key | Writer | Readers | Fencing |
|---|---|---|---|
| `derived/scheduler/initial_placement_grace/started_at` (new) | scheduler only | scheduler | Single writer, and only the leader runs controllers (HARunner). It is written in the runner's transaction with its input key guards, as `derived/scheduler/rebalanced/` is |
| `derived/scheduler/unplaced/{id}/reason` (one more value) | scheduler only | cluster scaling, rollout (text only) | unchanged |

## Change budget

The grace put or delete is one change. It counts in the shared bookkeeping budget,
`maxSchedulerBookkeepingChangesPerCycle` (40), and is taken first, before unplaced puts. So the scheduler's
worst case per cycle stays within `MaxTransactionChanges` (60) as stated in scheduler.go:44:
- **A hold cycle:** no placements, no preemptions (they need placements), no moves.
- **The delete cycle:** it runs once placements exist, and bookkeeping including the delete stays ≤ 40.

The runner adds no writes of its own.

## Flow

A new **Flow 42: Initial placement hold and its deadline (M330)** in design/runtime-invariant-flows.md. It covers:
- apply → the first cycle writes `started_at` and the held reasons, and reports the deadline;
- the runner timer → the deadline cycle places, or writes `no_nodes`;
- placement → the delete;
- restart → the hold continues.

Graphs to update: SCHEDULING_GRAPH.md (the hold, the reason, the deadline, the watch list), and
CONTROLLER_DATA_FLOW_GRAPH.md §1 (the runner's deadline timer, the new constant, and the `min_healthy_time` note,
which should point at the new mechanism as a possible follow-up).

## Risks / Trade-offs

- **[Runner change touches every controller]** → The timer exists only for `DeadlineController` implementers, and
  `TestRunnerControllerWithoutDeadlinesRunsOnlyOnEventsAndResync` covers the unchanged path. The full Deploy
  Testbed run exercises all controllers.
- **[Timing tests flaky under -race]** → Wide tolerances, an injected clock where possible, and real time only in the
  runner and integration tests. A test that fails and passes without a code change is recorded as a test bug, not
  rerun until green.
- **[One more watched prefix]** → The scheduler wakes once per hold for its own write. That is negligible.
- **[Leftover fact after the hold]** → Intended (D3). It goes away at the first placement or when nothing waits.

## Migration Plan

- **Upgrading during a hold** is a one-time compatibility case (user, 2026-12-19). The old in-memory start is lost,
  and the new code writes `started_at` at its first cycle, so that one hold lasts up to one more grace period. On a
  cluster with placements, no hold applies.
- **After the upgrade:** once `started_at` exists, a later server restart or leader change continues the hold from
  the stored start (`TestRestartedSchedulerContinuesStoredGracePeriod`). Agent restarts don't touch the fact. Only
  the rows of the D3 table rewrite it.
- **Rollback:** an older binary ignores the leftover fact. It is under the scheduler's own prefix and harmless.
