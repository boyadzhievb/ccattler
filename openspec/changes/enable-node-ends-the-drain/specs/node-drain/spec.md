# node-drain Specification Delta

## Purpose
States what the drain of a node leaves behind and what ends it.

## ADDED Requirements

### Requirement: Enabling a node ends its drain
Once a node is `alive`, the facts of its earlier drain SHALL be removed: the eviction mark of every instance and the drain's start, initiator and completion. On a node in any other state they SHALL stay. An instance that was held back only by its mark SHALL start again on its node under its ID, by the agent's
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
