# service-rollout Specification Delta

## ADDED Requirements

### Requirement: A service with an exclusive volume is replaced in place
A rollout of a service that mounts an exclusive volume SHALL create no extra instance and SHALL replace one instance at a time, whether
or not the service is `stateful`. A service whose volumes are all shared SHALL be rolled out as before. (M358.)

#### Scenario: A stateless database
- **GIVEN** a 1-instance service with a local volume, without `stateful` and with no `update` block
- **WHEN** its image changes
- **THEN** no second instance is created while the old one is wanted, the rollout reaches `complete`, and no two containers had the volume
- Test: `TestRolloutWithExclusiveVolumeReplacesInPlace/completes`

#### Scenario: The new image does not work
- **GIVEN** the same service and an image whose process exits at once
- **WHEN** the rollout fails and rolls back
- **THEN** the previous image runs again on the same volume, and no two containers had the volume
- Test: `TestRolloutWithExclusiveVolumeReplacesInPlace/rolls_back`

#### Scenario: No interruption allowed
- **GIVEN** the same service with `max_unavailable 0`
- **WHEN** its image changes
- **THEN** the old instance keeps running, and the rollout's reason says that an exclusive volume cannot be replaced without an interruption
- Test: `TestRolloutWithExclusiveVolumeReplacesInPlace/max_unavailable_zero`

#### Scenario: Shared storage keeps its extra instance
- **GIVEN** a 1-instance service whose only volume is on NFS
- **WHEN** its image changes
- **THEN** the new instance is healthy before the old one is stopped
- Test: `TestRolloutWithSharedVolumeStillSurges`

## MODIFIED Requirements

### Requirement: Old instances are replaced within max_unavailable
When a service's desired image differs from the image of some of its instances, the rollout controller SHALL stop old-image instances so that expected minus healthy instances never exceeds `max_unavailable` (unset: 25 % down; unset `max_extra`: 25 % up). It SHALL stop healthy old instances only while at least one new-image instance is healthy (see "A new instance counts only once it stays healthy"), or while none has been created yet, and SHALL pick them in instance-ID order.

#### Scenario: Paced and deterministic
- **GIVEN** a service with 4 running instances on image `a`, `max_unavailable 1`, whose desired image changes to `b`
- **WHEN** the rollout controller reconciles twice on the same facts
- **THEN** both times it proposes stopping exactly one instance, the one with the lowest instance ID
- Test: `TestRolloutStopsOldInstancesInIDOrder`

#### Scenario: Stopped and not-yet-healthy instances count against the budget
- **GIVEN** a service with 4 expected instances, `max_unavailable 1`, two running old instances, one healthy new instance and one pending new instance
- **WHEN** the rollout controller reconciles
- **THEN** it stops no old instance, because one of the 4 is already not healthy
- Test: `TestRolloutCountsUnavailableCapacityAgainstMaxUnavailable`

#### Scenario: Defaults surge a one-instance service
- **GIVEN** a 1-instance service without an exclusive volume and with no `update` block whose desired image changes
- **WHEN** the rollout controller reconciles before the new instance is healthy
- **THEN** a surge of one instance is allowed and the old instance is not stopped; once the new instance is healthy the old one is stopped
- Test: `TestRolloutDefaultsSurgeSingleInstanceService`

#### Scenario: Stateful and per-node services do not surge
- **GIVEN** a 1-instance stateful service and a per-node service on 3 nodes, both with no `update` block, whose desired image changes
- **WHEN** the instance and rollout controllers reconcile until the rollout ends
- **THEN** no extra ordinal or extra instance is created, instances are replaced one at a time, and both rollouts reach `complete`; each per-node replacement is placed on the node its stopped predecessor left
- Test: `TestRolloutStatefulAndPerNodeDefaultsReplaceInPlace`, `TestPerNodePlacesReplacementOnNodeOfStoppedInstance`, `TestPerNodeRolloutReplacesEveryNode`

#### Scenario: Per-node replacement that requests resources
- **GIVEN** a per-node rollout whose instances each request most of their node's CPU
- **WHEN** an old instance is stopped
- **THEN** its replacement is placed on the same node, because the scheduler stops counting a stopped instance's requests (and its spread) from the stop request on, and the rollout completes
- Test: `TestPerNodeReplacementWithResourcesFitsBesideStoppedInstance`, `TestPerNodeRolloutWithResourceRequestsReplacesEveryNode`, `TestSpreadIgnoresStoppedInstance`

#### Scenario: A stop survives the agent's publish and a surplus instance is never placed
- **GIVEN** a per-node rollout with resource requests where the agent publishes `running` for an old instance from a read taken before the rollout stopped it, and the instance controller marks a new instance surplus (`controller_stopped`)
- **WHEN** the agent publishes and the scheduler places
- **THEN** the agent's publish does not overwrite `stopped`, the scheduler neither places the surplus instance nor counts it on a node, and the rollout completes with exactly one instance per node
- Test: `TestAgentNeverOverwritesConcurrentStop`, `TestSchedulerTreatsControllerStoppedAsStopped`, `TestPerNodeResourceRolloutSurvivesStaleStateOverwrite`

#### Scenario: Requests released before the container is gone (accepted trade-off)
- **GIVEN** an instance marked stopped whose container may still run its pre_stop hook (≤ 30 s), its `termination_grace_period` (user-set, no upper limit) and the SIGKILL wait (≤ 10 s)
- **WHEN** the scheduler places another instance that fits only without the stopped instance's requests
- **THEN** it places it on that node: until the container is gone the node's real usage can exceed its accounted requests. Every stop path opens this window (rollouts, `cca stop`, `cca restart`, up to 2x a node's requests), per-node rollouts open it on every node, and overlapping rollouts add up per node. Releasing only once the agent has seen the container gone is M246.
- Test: `TestStoppedInstanceRequestsReleasedBeforeContainerIsGone`

#### Scenario: Per-node replacement starts before the old instance stops
- **GIVEN** a per-node rollout, of a service without an exclusive volume, that stops the old instance on a node and places its
  replacement there
- **WHEN** the node's agent reconciles
- **THEN** it starts the new instance before it stops the old one, so the node is never without the service for the pull, start and grace period
- Test: `TestAgentStartsPerNodeReplacementBeforeStoppingOldInstance`

#### Scenario: Disruption budget of a per-node service
- **GIVEN** a per-node service on 3 nodes (no desired instance count), `max_unavailable 2` and `disruption { min_available 2 }`
- **WHEN** the rollout controller reconciles, and `cca describe service` runs
- **THEN** it stops one instance at a time, and describe shows 3 desired instances and max_unavailable 1
- Test: `TestRolloutDisruptionBudgetUsesExpectedCountForPerNode`, `TestDescribePerNodeServiceUsesExpectedCount`

#### Scenario: A rollback can always move
- **GIVEN** a 3-instance service with default pacing, two instances on the new image running, which rolls back
- **WHEN** the instance and rollout controllers reconcile
- **THEN** the rollback replaces the new-image instances and reaches `rolled-back`
- Test: `TestRolloutRollbackWithDefaultPacingCompletes`

#### Scenario: No surplus instance at the end
- **GIVEN** a 1-instance stateless service with default pacing whose rollout has stopped its last old instance, a 5-instance service on defaults, or a 3-instance service with `max_extra 2`
- **WHEN** the instance and rollout controllers reconcile until the rollout ends
- **THEN** exactly one new instance is created per old one (the surge never exceeds the old instances left) and no instance is scaled down
- Test: `TestRolloutSurgeEndsWithLastOldInstance`, `TestInstanceControllerSurgesOnlyForRemainingOldInstances`

#### Scenario: Unavailable instances use up the budget
- **GIVEN** a rollout with `max_unavailable 2` where one instance of the new image is in `crash-loop-backoff` and a healthy new-image instance is running
- **WHEN** the rollout controller reconciles
- **THEN** it stops one healthy old instance, not two
- Test: `TestRolloutCountsAllUnavailableInstancesAgainstMaxUnavailable`
