# stateful-identity Specification Delta

## Purpose

States which ID an instance of a stateful service has after a loss, when a loss counts as permanent, and which instances a scale-down
removes, so that a name such as `db-0` always means the same place in the service and never two running instances.

## ADDED Requirements

### Requirement: A replacement after a permanent loss keeps the ordinal
When an instance of a stateful service is lost for good, its replacement SHALL have the same ordinal ID as a new incarnation. No other
ID SHALL be created for it, and the service's other instances SHALL keep their ID, container and address. (M356.)

#### Scenario: Every cause of a permanent failure
- **GIVEN** a stateful service with `db-0`, `db-1` and `db-2` running
- **WHEN** `db-1`, in turn, ends in `failed`, fails its startup probe, and stays unhealthy past the drain period
- **THEN** `db-1` runs again with a higher incarnation and a new container on its node, no fact with another ID appears, and `db-0` and `db-2` keep their
  container and address
- Test: `TestPermanentLossKeepsOrdinal/failed`, `/startup_probe`, `/liveness_probe`

#### Scenario: The lost instance had a random ID
- **GIVEN** a stateful service with one instance that an earlier version gave a random ID
- **WHEN** that instance fails for good
- **THEN** its replacement is `db-0`
- Test: `TestPermanentLossKeepsOrdinal/random_id_becomes_ordinal`

#### Scenario: The controller works twice on the same facts
- **GIVEN** a lost `db-0`, and two evaluations of the same store revision, or a controller restart between the steps
- **WHEN** both are written
- **THEN** exactly one new incarnation of `db-0` exists
- Test: `TestPermanentLossIsReplacedOnce`

#### Scenario: Stateless service
- **GIVEN** a stateless service with an instance that failed for good
- **WHEN** it is replaced
- **THEN** the replacement has a new random ID, as before
- Test: `TestStatelessReplacementUnchanged`

### Requirement: A container that only exits is not a loss
A container that exits SHALL be restarted in place under its ID and incarnation, with the restart counted. A replacement that reuses an ID
SHALL still be limited by the crash-loop back-off and the circuit breaker. (M356.)

#### Scenario: The process exits
- **GIVEN** a running `db-0`
- **WHEN** its process exits
- **THEN** it runs again as `db-0` with the same incarnation, one restart more, and no replacement
- Test: `TestExitedStatefulContainerIsNotReplaced`

#### Scenario: A replacement that keeps failing
- **GIVEN** a `db-0` that fails for good each time it is created
- **WHEN** the controllers run for the time of several back-off steps
- **THEN** the times between its incarnations grow as for a stateless service, up to the circuit breaker (both only with M365; until then the test asserts that both are limited alike)
- Test: `TestStatefulReplacementRespectsBackoff`

### Requirement: An unreachable machine is not a permanent loss
A stateful instance on a node that is only unreachable SHALL keep its ID, incarnation and placement, and SHALL NOT be created elsewhere, however
long it lasts. It SHALL be shown as failed with a reason that names the node and that it waits for it, and, once it exists, the command that confirms the loss. (M356.)

#### Scenario: The machine returns
- **GIVEN** `db-0` on node X, unreachable for longer than the limit and, in turn, its container kept running, was stopped with the agent, or the
  machine restarted
- **WHEN** X reports again
- **THEN** `db-0` runs on X with the same ID, its volume and data, and at no time did two containers of `db-0` run
- Test: `TestUnreachableNodeKeepsStatefulInstance/container_kept`, `/container_stopped`, `/machine_restarted`

#### Scenario: The machine never returns
- **GIVEN** the same `db-0`, and X does not return
- **WHEN** the controllers and the scheduler run for much longer than the limit
- **THEN** no other instance of the service is created, the incarnation does not grow, and the reason is shown
- Test: `TestUnreachableNodeKeepsStatefulInstance/never_returns`

#### Scenario: Garbage collection is no way around
- **GIVEN** `db-1` stopped by a scale-down, or its service deleted, while its node X is unreachable and not confirmed as lost
- **WHEN** the garbage collection runs, also by `cca gc instances`, and the service wants `db-1` again
- **THEN** `db-1` is created on X only
- Test: `TestUnreachableNodeKeepsStatefulInstance/not_collected`

#### Scenario: The deploy cluster's node-failure test
- **GIVEN** `redis-0` on the machine whose agent the test stops for more than the limit
- **WHEN** the test has started the agent again
- **THEN** Redis is ready again as `redis-0`, and the later volume check passes
- Test: `deploy-run:stateful-identity-after-node-loss`

### Requirement: An administrator can confirm that a machine is lost
`cca confirm-node-lost <node-id>` SHALL be accepted only for an unreachable node, from a caller with the cluster-wide capability to manage nodes. It
SHALL first name the instances and volumes concerned, say that the machine must be off and stay off, and ask for the node's name. The
confirmation SHALL be stored and audited with caller and time. (M356.)

#### Scenario: Audited and visible
- **GIVEN** an unreachable node X with stateful instances and volumes
- **WHEN** an administrator confirms its loss
- **THEN** the text before the question names them, the audit log has one entry with caller, node and time, and the node is shown as confirmed lost
- Test: `TestConfirmNodeLostIsAuditedAndVisible`

#### Scenario: Confirmed, data not on that machine
- **GIVEN** `db-0` on the unreachable node X, without a volume or with one that is not local to X
- **WHEN** the loss of X is confirmed
- **THEN** `db-0` is created once on another node as a new incarnation
- Test: `TestConfirmedNodeLoss/recreated_elsewhere`

#### Scenario: Confirmed, data on that machine
- **GIVEN** `db-0` with a local volume on X
- **WHEN** the loss of X is confirmed
- **THEN** `db-0` waits, its reason says that its data is on X, and it never starts with an empty volume
- **AND** a later ordinal of the service that has to be created waits until `db-0` runs
- Test: `TestConfirmedNodeLoss/local_volume_waits`, `/later_ordinal_waits`

#### Scenario: Confirmed, but the volume is not free
- **GIVEN** `db-0` with an exclusive network volume, X confirmed as lost and, in turn, X reporting again before the volume has moved, and another
  container on the target node that has the volume mounted
- **WHEN** the controllers and the agents run
- **THEN** `db-0` exists as pending and does not start, and its reason names who holds the volume
- Test: `TestConfirmedNodeLoss/does_not_bypass_volume_ownership`

#### Scenario: A confirmed machine returns
- **GIVEN** `db-0` re-created on Y after the loss of X was confirmed, and X returns with the old container
- **WHEN** X's agent reconciles
- **THEN** it removes the old container and writes no fact of `db-0`, and X gets no new instance, however long, until an administrator enables it
- Test: `TestConfirmedNodeLoss/returns_later`

#### Scenario: The confirmation itself changes nothing else
- **GIVEN** an unreachable node X with stateful instances, exclusive and node-local volumes
- **WHEN** its loss is confirmed and no controller has run yet
- **THEN** only the confirmation and its audit entry were written; every placement, volume record, instance and address is as before
- Test: `TestConfirmedNodeLoss/confirmation_only_records`

#### Scenario: The node reported after it was confirmed
- **GIVEN** a confirmed loss of X, and X reporting again before, in turn, the transition of `db-0` or the move of its volume is written
- **WHEN** that write is tried
- **THEN** it is refused as a whole; before the transition `db-0` stays on X, after it the volume is moved only once X's agent has released it
- Test: `TestConfirmedNodeLoss/returns_before_transition`, `/returns_before_volume_move`

#### Scenario: Readmission by hand
- **GIVEN** X back after a confirmed loss and, in turn, no new heartbeat, no cleanup report for this confirmation, an old container still there, and all of
  it in order
- **WHEN** an administrator runs `cca enable-node X`
- **THEN** it is refused with the reason and the container's name, and only in the last case is the confirmation removed and X gets instances again
- Test: `TestEnableNodeAfterConfirmedLoss/no_heartbeat`, `/no_report`, `/container_left`, `/accepted`

#### Scenario: A node that is cut off cannot start from old facts
- **GIVEN** an agent whose last successful heartbeat is older than the limit
- **WHEN** it reaches the store again and its heartbeat write fails
- **THEN** it starts and recovers no container until a heartbeat is written, and then reads its placements anew
- Test: `TestReturningAgentReportsBeforeStarting`

#### Scenario: Refused
- **GIVEN** in turn a node that is alive, an unknown node, a caller without the capability, and a wrong name on the second question
- **WHEN** the loss is confirmed
- **THEN** it is refused with the reason and nothing is written
- Test: `TestConfirmNodeLostRefusals`

### Requirement: Scale-down of a stateful service removes the intended instances
Scale-down SHALL reach the wanted count. It SHALL stop instances without an ordinal ID first, in ID order, then the highest ordinals. It SHALL
stop the only remaining instance only when the wanted count is 0, and none while there are no more than wanted. The same facts SHALL
always give the same choice. Survivors SHALL keep ID, container, address and volume. (M356.)

#### Scenario: Only ordinal IDs
- **GIVEN** `db-0`, `db-1` and `db-2` running
- **WHEN** the service is scaled to 2 and then to 0
- **THEN** `db-2` stops, then `db-1`, then `db-0`
- Test: `TestStatefulScaleDownSelection/only_ordinals`

#### Scenario: Only random IDs
- **GIVEN** one or two running instances with random IDs
- **WHEN** the service is scaled to 0
- **THEN** none is left running
- Test: `TestStatefulScaleDownSelection/only_random`

#### Scenario: Mixed
- **GIVEN** in turn `db-0`, `db-1` and a random ID scaled to 2, `db-0` and a random ID scaled to 1, and `db-0`, `db-1` and two random IDs scaled to 3, to 1 and
  to 0
- **WHEN** the scale-down is done
- **THEN** the random-ID instances went first in ID order, then `db-1`, and `db-0` only at 0; the survivors kept their containers
- Test: `TestStatefulScaleDownSelection/mixed_to_two`, `/mixed_to_one`, `/two_random`

#### Scenario: The random instance holds the volume
- **GIVEN** a running random-ID instance with the service's exclusive volume, and `db-0` waiting for it
- **WHEN** the service is scaled to 1
- **THEN** the random one stops, and `db-0` starts with the same data after that container is confirmed gone
- Test: `TestStatefulScaleDownSelection/random_holds_volume`

#### Scenario: Same facts, same choice
- **GIVEN** a mixed set, evaluated many times with its facts in different order
- **WHEN** the instance controller selects
- **THEN** it selects the same instances each time
- Test: `TestStatefulScaleDownIsDeterministic`

#### Scenario: Zero must be requested
- **GIVEN** a running stateful service whose wanted count is, in turn, set to 0, missing, and unreadable
- **WHEN** the instance controller reconciles
- **THEN** all instances stop only in the first case
- Test: `TestStatefulScaleToZeroOnlyWhenRequested`

#### Scenario: The only instance has a random ID
- **GIVEN** one running instance with a random ID, which may hold the only data
- **WHEN** the service is applied again or scaled to 1
- **THEN** it keeps running with the same container
- Test: `TestStatefulScaleDownSelection/last_random_kept`
