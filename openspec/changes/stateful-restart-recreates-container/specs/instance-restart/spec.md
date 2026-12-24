## ADDED Requirements

### Requirement: Re-creating an instance ID replaces its container
When an instance is re-created under an ID that already existed, the agent SHALL stop the container of the earlier
incarnation and start a new one. This SHALL hold when the instance's ID, node and image are unchanged and when the agent never
observed the state `stopped`. The instance's exclusive volumes SHALL stay attached to it with their data. (M339.)

#### Scenario: Restart that the agent never sees as stopped
- **GIVEN** a running stateful instance `db-0`
- **WHEN** it is set to `stopped` and re-created as `pending` between two reconcile cycles of the agent
- **THEN** the runtime stops the old container and starts a new one, and `db-0` becomes `running` with a new `started_at` on
  the same node
- Test: `TestAgentReplacesContainerOfEarlierIncarnation`, `TestStatefulRestartRecreatesContainerOnSameImage`

#### Scenario: Restart through the API and the rollout command
- **GIVEN** a one-instance stateful service with real controllers, scheduler and agents
- **WHEN** `POST /api/restart` is called for `db-0`, and later `POST /api/rollout/restart` for its service
- **THEN** each call leads to exactly one new container start under the ID `db-0`
- Test: `TestStatefulRestartRecreatesContainerOnSameImage` (one case per call)

#### Scenario: Two restarts before the first is finished
- **GIVEN** a restart of `db-0` whose new container is still starting
- **WHEN** `db-0` is restarted again
- **THEN** the container that ends up running was started for the last re-creation, and no further start follows
- Test: `TestAgentReplacesContainerWhenRestartedDuringStart`

#### Scenario: The old container cannot be stopped
- **GIVEN** a re-created `db-0` whose old container the runtime fails to stop
- **WHEN** the agent reconciles again
- **THEN** it tries again, starts no second container meanwhile, and does not publish `running`
- Test: `TestAgentRetriesReplacingContainerAfterStopError`

#### Scenario: Volume and data survive
- **GIVEN** a stateful Redis with an exclusive local volume that holds a marker file
- **WHEN** `cca restart redis-0` is run
- **THEN** the container's runtime identity changes, the instance ID does not, the volume is attached naming `redis-0`, the
  marker file is still there, and the instance becomes ready
- Test: `deploy-run:volume-survives-recreation`

### Requirement: Facts of an earlier incarnation are never published for the new one
A fact the agent observed on the container of an earlier incarnation SHALL NOT be written after the instance is re-created. The
incarnation SHALL be part of what the agent writes with, and the store SHALL refuse the write in the same transaction when it
is no longer the current one; a check in the agent alone is not enough. (M339.)

#### Scenario: Re-creation while the agent publishes
- **GIVEN** an agent that listed `db-0`'s container as running
- **WHEN** `db-0` is re-created before the agent publishes its state or a probe result
- **THEN** the write is refused, and `db-0` stays `pending` until its new container runs
- Test: `TestAgentDoesNotPublishEarlierIncarnation`

#### Scenario: A delayed observation of the old container
- **GIVEN** a state, probe result and start facts observed on incarnation n of `db-0`
- **WHEN** they are written after `db-0` was re-created as n+1, also when the state reads `pending` or `running` again
- **THEN** the store refuses each write and no fact of `db-0` changes
- Test: `TestStoreRefusesDelayedFactsOfEarlierIncarnation` (one case per kind of write)

#### Scenario: The next ordinal waits for the new container
- **GIVEN** a stateful service with 2 instances, both stopped by `POST /api/rollout/restart`
- **WHEN** `db-0` is re-created
- **THEN** `db-1` is re-created only after `db-0`'s new container runs
- Test: `TestStatefulRolloutRestartWaitsForNewContainer`

### Requirement: Only a re-creation changes the incarnation
The incarnation SHALL grow by one when the instance controller re-creates a stopped or failed instance under its ID, and at no
other time. A restart of an agent or of the control plane, a change of leader, an upgrade, an in-place restart after a crash and
ordinary reconciliation SHALL NOT change it. (M339.)

#### Scenario: Restarts of CCattler itself
- **GIVEN** a running `db-0` with incarnation 1
- **WHEN** its agent restarts, then the controllers restart, and both reconcile again
- **THEN** the incarnation is still 1, and no container is replaced because of the incarnation
- Test: `TestIncarnationSurvivesAgentAndControllerRestart`

#### Scenario: A crash is not a re-creation
- **GIVEN** a running `db-0` with incarnation 1
- **WHEN** its container exits and the agent restarts it in place
- **THEN** the incarnation is still 1 and the restart is counted as today
- Test: `TestInPlaceRestartKeepsIncarnation`

#### Scenario: One re-creation, evaluated twice
- **GIVEN** a stopped `db-0` with incarnation 1
- **WHEN** the instance controller evaluates the same facts twice before it sees its own write
- **THEN** the incarnation ends at 2, not 3
- Test: `TestReCreationIsCountedOnce`

### Requirement: Instances without a recorded incarnation keep running
An upgrade of the server or the agents SHALL NOT by itself replace a container. (M339.)

#### Scenario: Upgrade without a restart
- **GIVEN** running instances created before this change, so without an incarnation
- **WHEN** the new agent reconciles them
- **THEN** no container is replaced for a missing incarnation
- Test: `TestAgentKeepsContainerWithoutIncarnation`

#### Scenario: First restart after the upgrade
- **GIVEN** such an instance `db-0`
- **WHEN** it is restarted
- **THEN** its container is replaced once
- Test: `TestAgentReplacesContainerWithUnknownIncarnation`
