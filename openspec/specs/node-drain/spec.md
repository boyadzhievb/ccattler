# node-drain Specification

## Purpose
States what the drain of a node leaves behind and what ends it.

## Requirements

### Requirement: Enabling a node ends its drain
Once a node is `alive`, the facts of its earlier drain SHALL be removed: the eviction mark of every instance and the drain's start, initiator and completion. The mark of an instance that is still shown `running` SHALL be removed once it has stopped. On a node in any other state they SHALL stay. An instance that was held back only by its mark SHALL start again on its node under its ID, by the agent's
normal start with the rules for exclusive volumes (M358) and for addresses (M360). (M368.)

#### Scenario: Stateful instance after a drain
- **GIVEN** a stateful instance that was evicted by a drain and waits as `pending` on its node
- **WHEN** the administrator runs `cca enable-node`
- **THEN** the mark is gone and the instance runs on that node under the same ID
- Test: `TestEnabledNodeRunsDrainedStatefulInstance`; on cca-iso by hand (recorded in tasks.md)

#### Scenario: Node still draining, disabled or unreachable
- **WHEN** the node's state is `draining`, `disabled` or `unreachable`, or cannot be read
- **THEN** its marks stay and no evicted instance starts
- Test: `TestDrainFactsStayUntilNodeIsAlive/*`

#### Scenario: Enabled while the drain is still evicting
- **GIVEN** an eviction mark that is written at the same moment as the node is enabled
- **WHEN** both are committed, in either order
- **THEN** the mark is gone in the end
- Test: `TestDrainMarkWrittenAfterEnableIsRemoved`

#### Scenario: Drained again
- **GIVEN** a node that was drained and enabled
- **WHEN** it is drained again
- **THEN** its instances are evicted again, and it is complete only when none is active
- Test: `TestSecondDrainEvictsAgain`

#### Scenario: Volume of the evicted instance is used elsewhere
- **GIVEN** an exclusive volume that another instance claims when the node is enabled
- **WHEN** the mark is removed
- **THEN** the instance waits with M358's reason and its container is not started
- Test: `TestEnabledNodeRespectsVolumeOwnership`

#### Scenario: Stateless instance after a drain
- **GIVEN** a stopped stateless instance that was evicted and replaced elsewhere
- **WHEN** the node is enabled
- **THEN** it does not run again
- Test: `TestEnabledNodeDoesNotReviveReplacedInstance`

#### Scenario: Many marks
- **GIVEN** more marks than one transaction may hold
- **WHEN** the node is enabled
- **THEN** all are removed over several cycles, and other nodes' drains go on
- Test: `TestManyDrainMarksAreRemovedInSteps`

### Requirement: A drain keeps the running instances a budget asks for
While a node drains, an instance of a service with a disruption budget SHALL count as available only when it is `running` and is not being evicted. A drain SHALL NOT evict an available instance when fewer than `min_available`, or more than `max_unavailable` missing ones, would be left. Evicting an instance that is not
available SHALL need no budget. The rule SHALL be the same for stateful and stateless services. (M368, B1.)

#### Scenario: Two nodes drained one after the other
- **GIVEN** 3 instances on 3 nodes with `min_available 2`; the first node was drained and enabled, and its instance does not run yet
- **WHEN** the second node is drained
- **THEN** its running instance stays until the first one runs, and at no time fewer than 2 run
- Test: `TestConsecutiveDrainsKeepMinAvailable/*` (stateful, stateless; enabled at once, or some cycles before)

#### Scenario: Two nodes drained at the same time
- **WHEN** both drain together
- **THEN** at no time fewer than `min_available` instances run
- Test: `TestConsecutiveDrainsKeepMinAvailable/both_at_once`

#### Scenario: Instance that does not run on a draining node
- **GIVEN** a budget with nothing left, and an instance on the draining node that is `pending`, `starting` or waits to restart
- **WHEN** the node drains
- **THEN** that instance is evicted, and no running one
- Test: `TestDrainEvictsNotRunningInstanceWithoutBudget`

#### Scenario: Never more evictions of running instances than before
- **WHEN** the same facts are given with any mix of states, marks and budgets
- **THEN** a running instance is evicted only if the budget is kept counting running instances alone
- Test: `TestDrainNeverEvictsRunningBelowBudget`

#### Scenario: Drain cancelled while an instance is being stopped
- **GIVEN** an instance that its agent is stopping for a drain, still shown `running`, and `min_available 2` of 3
- **WHEN** its node is enabled and another node is drained
- **THEN** no further running instance is evicted until the first one runs again or is replaced, and its mark is gone in the end
- Test: `TestStoppingInstanceIsNotAvailableAfterEnable`

#### Scenario: Evicted before its container existed
- **GIVEN** a stateless instance that is evicted while it is `pending` and has no container
- **WHEN** its agent sees the mark
- **THEN** it becomes `stopped` and is replaced on another node; a stateful one stays `pending` on its node
- Test: `TestEvictedBeforeStartIsReplaced/*` (also: container state not readable, stateful fact not readable: nothing is written)

#### Scenario: Job evicted before it ran
- **GIVEN** an instance of a job, or of a cronjob's job, that has no container yet
- **WHEN** its node is drained
- **THEN** the instance keeps waiting, and the job is never reported `complete` without having run
- Test: `TestJobEvictedBeforeStartIsNotComplete/*` (also: job marker not readable)

### Requirement: An agent restart does not hold up a drain
An evicted instance that was started before SHALL leave its node also when its agent was stopped or restarted meanwhile and it is therefore `pending` without a container. (M379.)

#### Scenario: Drain and agent restart at the same time
- **GIVEN** a stateful instance that ran, whose agent was stopped, and whose node is drained while the agent is down
- **WHEN** the agent starts again
- **THEN** the instance becomes `stopped` without being started there, and goes on as after any eviction
- Test: `TestDrainDuringAgentRestartGoesOn/stateful`

#### Scenario: Never started
- **GIVEN** a stateful instance that never had a container, on a drained node whose agent is restarted
- **WHEN** the agent sees the mark
- **THEN** it stays `pending`, as before
- Test: `TestDrainDuringAgentRestartGoesOn/never_started`

#### Scenario: Instance of a job
- **GIVEN** an instance of a job that ran when its agent was stopped, on a node that is drained meanwhile
- **WHEN** the agent starts again
- **THEN** the job is not reported `complete` because of it
- Test: `TestDrainDuringAgentRestartGoesOn/job`
