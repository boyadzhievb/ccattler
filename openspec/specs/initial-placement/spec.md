# initial-placement Specification

## Purpose

States when the scheduler holds the first placement on a cluster with no placements, how long the hold lasts,
measured from a persisted start, what the held instances report while they wait, and that cluster scaling does not
count them, so a hold neither outlives its deadline nor reads as a capacity shortage.

## Requirements

### Requirement: The first placement waits for the grace period, measured from a persisted start
When no instance has a placement and at least one placeable instance is `pending`, the scheduler SHALL place nothing
until the grace period has passed since `derived/scheduler/initial_placement_grace/started_at`. If that fact is
missing, unreadable or later than the current time when the scheduler would hold, it SHALL write it with the current
time (Unix milliseconds). Once the grace period has passed, the scheduler SHALL place as it does without a hold.

#### Scenario: Hold on a fresh cluster
- **GIVEN** three alive nodes, no placements, no `started_at` fact, a grace period of 10 s, and `web-1` `pending`
- **WHEN** the scheduler reconciles at time T
- **THEN** it writes no placement, and writes `started_at` = T
- Test: `TestSchedulerHoldsFirstPlacementAndRecordsGraceStart`

#### Scenario: Placement after the grace period
- **GIVEN** the same facts with `started_at` = T
- **WHEN** the scheduler reconciles at T + 10 s
- **THEN** it places `web-1` on an alive node
- Test: `TestSchedulerPlacesOnceGracePeriodHasPassed`

#### Scenario: A restarted scheduler continues the hold
- **GIVEN** `started_at` = T stored, no placements, `web-1` `pending`, and a newly created scheduler, as after a
  server restart or a leader change
- **WHEN** it reconciles at T + 8 s, and again at T + 10 s
- **THEN** it places nothing and leaves `started_at` unchanged at T + 8 s, and places `web-1` at T + 10 s
- Test: `TestRestartedSchedulerContinuesStoredGracePeriod`

#### Scenario: A start in the future or unreadable
- **GIVEN** `started_at` holds a time 1 h after now, or a value that is not a number, and `web-1` `pending` with no
  placements
- **WHEN** the scheduler reconciles at time T
- **THEN** in both cases it rewrites `started_at` = T and places nothing, and a cycle at T + 10 s places `web-1`
- Test: `TestSchedulerBoundsFutureOrUnreadableGraceStart`

### Requirement: The grace start lives until placement begins or nothing waits
The scheduler SHALL delete `derived/scheduler/initial_placement_grace/started_at` once an instance has a placement
or no placeable instance is `pending` without one, also when the waiting instances were deleted, and SHALL NOT start
a new hold while the fact exists. A placeable instance is one whose scheduling requirements are readable and valid,
whether or not any node can take it now; an instance with an invalid resource request is not placeable.

#### Scenario: Invalid requests alone start no hold
- **GIVEN** three alive nodes, no placements, no `started_at`, and only `bad-1` `pending`, whose resource request is
  invalid
- **WHEN** the scheduler reconciles
- **THEN** it writes no `started_at`, and `bad-1`'s reason stays `invalid_resource_request`
- Test: `TestSchedulerStartsNoHoldForInvalidRequestsOnly`

#### Scenario: Existing placements mean no hold
- **GIVEN** `web-1` placed on `node-1`, `web-2` `pending`, and a leftover `started_at`
- **WHEN** the scheduler reconciles
- **THEN** it places `web-2` in the same cycle and deletes `started_at`
- Test: `TestSchedulerDoesNotHoldWithExistingPlacementsAndDeletesGraceStart`

#### Scenario: No hold starts again after it ended with no node
- **GIVEN** no alive node, no placements, `web-1` `pending`, and `started_at` more than 10 s ago
- **WHEN** the scheduler reconciles, and reconciles again 15 s later with the same facts
- **THEN** both cycles write reason `no_nodes` for `web-1`, and `started_at` is not rewritten
- Test: `TestSchedulerDoesNotRestartGracePeriodAfterItEnded`

#### Scenario: A new hold after the waiting instances are gone
- **GIVEN** a hold that ended with `started_at` stored, then every pending instance is removed
- **WHEN** the scheduler reconciles, and later a new instance becomes `pending` with still no placements
- **THEN** the first cycle deletes `started_at`, and the later one writes a new `started_at` and places nothing
- Test: `TestSchedulerStartsNewGracePeriodAfterWaitingInstancesWereGone`

### Requirement: Held instances report the grace period as their unplaced reason
While a hold is active, the scheduler SHALL write `derived/scheduler/unplaced/{id}/reason` =
`initial_placement_grace_period` for every held instance, whether or not any node is alive. An instance whose
service has an unreadable resource request SHALL keep `invalid_resource_request`. When the hold ends, the scheduler
SHALL write the reason that placement finds for each instance that is still unplaced.

#### Scenario: Reason while held, with alive nodes
- **GIVEN** three alive nodes with room, no placements, and `web-1` `pending` in an active hold
- **WHEN** the scheduler reconciles
- **THEN** `derived/scheduler/unplaced/web-1/reason` is `initial_placement_grace_period`
- Test: `TestHeldInstanceReportsGracePeriodReason`

#### Scenario: Reason while held, with no alive node
- **GIVEN** no alive node, no placements, and `web-1` `pending` in an active hold
- **WHEN** the scheduler reconciles
- **THEN** the reason is `initial_placement_grace_period`, not `no_nodes`
- Test: `TestHeldInstanceReportsGracePeriodReasonWithoutNodes`

#### Scenario: An unreadable request keeps its own reason
- **GIVEN** an active hold, and `api-1` `pending` whose service's stored CPU request cannot be parsed
- **WHEN** the scheduler reconciles
- **THEN** `api-1`'s reason is `invalid_resource_request`
- Test: `TestHeldInstanceWithUnreadableRequestKeepsInvalidReason`

#### Scenario: The real reason after the hold
- **GIVEN** a hold that has just ended, no alive node, and `web-1` `pending`
- **WHEN** the scheduler reconciles
- **THEN** `web-1`'s reason becomes `no_nodes`
- Test: `TestSchedulerDoesNotRestartGracePeriodAfterItEnded`

### Requirement: Cluster scaling does not count instances held by the grace period
The cluster-autoscale controller SHALL NOT count an unplaced-demand fact with reason `initial_placement_grace_period`
as demand for a node.

#### Scenario: Held instances ask for no node
- **GIVEN** `derived/scheduler/unplaced/web-1/reason` = `initial_placement_grace_period` with requirements, and
  `web-1` `pending` with no placement
- **WHEN** the cluster-autoscale controller reconciles
- **THEN** it writes no capacity request
- Test: `TestClusterAutoscaleIgnoresGracePeriodReason`

#### Scenario: A simulated cluster gets no extra nodes from a hold
- **GIVEN** an in-memory cluster run with the scheduler (grace period above zero), the cluster autoscaler with the
  simulator provider, and three nodes with agents and room for every instance
- **WHEN** a config with four instances is applied and the run waits until all four are `running`
- **THEN** no `auto-node-*` node fact was ever written, and every instance runs on one of the three nodes
- Test: `TestSimulatedClusterAddsNoNodesDuringGracePeriod`

### Requirement: The scheduler asks to be reconciled at the grace deadline
While a hold is active, the scheduler SHALL report the end of the grace period as its next reconcile deadline to the
controller runner, and SHALL report no deadline otherwise. Run by the real runner on a store where nothing changes,
the held instances SHALL be placed at the deadline, not at the next periodic resync.

#### Scenario: Deadline reported only while holding
- **GIVEN** `started_at` = T and an active hold, then a cycle after the hold has ended
- **WHEN** the runner asks the scheduler for its next deadline after each cycle
- **THEN** it gets T + grace period after the first cycle, and no deadline after the second
- Test: `TestSchedulerReportsGraceDeadlineOnlyWhileHolding`

#### Scenario: Placement at the deadline on an unchanged store
- **GIVEN** the real runner with a resync interval of 1 h, an in-memory store with three alive nodes, a grace period
  of 1 s, and `web-1` `pending`, and no other writer
- **WHEN** the runner runs the scheduler
- **THEN** `web-1` gets a placement within 1 s + 500 ms of the hold's start
- Test: `TestRunnerPlacesHeldInstancesAtGraceDeadlineWithoutStoreChanges`

#### Scenario: Placement at the deadline with no node, then a node arrives
- **GIVEN** the same runner and store with no alive node, and `web-1` `pending`
- **WHEN** the deadline passes, and later a node becomes alive
- **THEN** within 1 s + 500 ms of the hold's start, `web-1`'s reason is `no_nodes`; after the node becomes alive,
  `web-1` is placed on it without a new hold
- Test: `TestRunnerReportsNoNodesAtGraceDeadlineThenPlacesOnNewNode`
