# node-administration Specification Delta

## Purpose
States what taking a node out of use means, how long it lasts and what ends it.

## ADDED Requirements

### Requirement: Only enabling makes a drained or disabled node available
A node that was drained or disabled SHALL stay so across an agent restart, a reboot of its machine, the loss and return of its heartbeat, a server restart and an upgrade. Only `cca enable-node` SHALL make it available for new placements. An agent SHALL have no way to change it. (M370.)

#### Scenario: Agent restart
- **WHEN** the agent of a disabled or draining node restarts
- **THEN** the node reports, is still disabled or draining, and gets no new instance
- Test: `TestAgentStartKeepsAdministrativeState/*`; check `deploy-run:disabled-node-after-agent-restart`

#### Scenario: Reboot of the machine
- **WHEN** the machine of a disabled or draining node reboots
- **THEN** the same holds, and evicted instances do not start
- Test: on cca-iso by hand for both states (recorded in tasks.md); `TestRebootedNodeStaysOutOfUse/*` with the real agent and controllers

#### Scenario: Heartbeat lost and back
- **WHEN** a disabled or draining node is silent beyond the lease limit and then reports again
- **THEN** it is `unreachable` meanwhile, then `alive`, and still disabled or draining
- Test: `TestHeartbeatRecoveryKeepsAdministrativeState/*`

#### Scenario: Agent tries to write it
- **WHEN** a node's identity writes or deletes the administrative state of any node
- **THEN** the store refuses it
- Test: `TestAgentRoleCannotChangeAdministrativeState`

#### Scenario: Unknown value
- **WHEN** the administrative state has a value this version does not know
- **THEN** the node gets no instance and no secrets
- Test: `TestUnknownAdministrativeStateIsNotAvailable`

### Requirement: No placement on a node out of use
Once a drain or disable command has answered ok, no instance SHALL be placed on the node, also not from a decision made before. (M370.)

#### Scenario: Disabled while an instance is being placed
- **GIVEN** a scheduler that has chosen the node but not yet written
- **WHEN** the node is disabled first
- **THEN** the placement is refused and another node is chosen
- Test: `TestPlacementLosesAgainstDisable`

#### Scenario: Every reader uses the same rule
- **WHEN** production code outside the listed places compares a node's state itself
- **THEN** the test fails
- Test: `TestNodeStateIsComparedOnlyInListedPlaces`

### Requirement: The commands change one thing and tell the truth
`cca drain`, `disable-node` and `enable-node` SHALL each write in one transaction and SHALL report an error when nothing was written. `enable-node` SHALL NOT make an unreachable node `alive`, start a container, or change a volume claim or an address. (M370.)

#### Scenario: Enabling an unreachable node
- **WHEN** a disabled node that is unreachable is enabled
- **THEN** it stays `unreachable`, gets no instance, and gets some once it reports
- Test: `TestEnableDoesNotMakeNodeAlive`

#### Scenario: Two commands at the same moment
- **WHEN** a drain and an enable are committed in either order
- **THEN** the facts of exactly one of them are left
- Test: `TestConcurrentNodeCommands/*`

#### Scenario: Store error
- **WHEN** the write fails
- **THEN** the command fails with the reason and nothing has changed
- Test: `TestNodeCommandReportsFailedWrite/*`

#### Scenario: Volume in use elsewhere, network not confirmed
- **WHEN** a drained node is enabled while the instance's volume is claimed by another one, or its network is not confirmed
- **THEN** the instance waits with M358's or M360's reason
- Test: `TestEnabledNodeRespectsVolumeOwnership`, `TestEnabledNodeRespectsNetworkSafeguards` (M368, now with the new fact)

### Requirement: Existing instances on a disabled node
Disabling a node SHALL NOT stop, move or restart any instance, on it or elsewhere. Placed instances SHALL start again there after a restart, by the agent's normal start. Containers that are not placed there SHALL be removed as on any node. (M370.)

#### Scenario: Reboot of a disabled node
- **GIVEN** a stateful instance with a local volume on a disabled node
- **WHEN** the machine reboots
- **THEN** it runs there again with its ID, address and data, and the node is still disabled
- Test: `TestDisabledNodeKeepsItsInstances`; on cca-iso by hand

#### Scenario: Leftover container on a disabled node
- **WHEN** a container is no longer placed on the node
- **THEN** the agent removes it, and its volume and address are released by the rules of M358 and M360 only
- Test: `TestDisabledNodeCleansUpByTheUsualRules/*`

#### Scenario: Per-node service
- **GIVEN** a per-node service on three nodes
- **WHEN** one node is disabled
- **THEN** all three instances go on
- Test: `TestDisableKeepsPerNodeInstances`

#### Scenario: Instance with secrets after a reboot
- **WHEN** an instance with secrets on a disabled node has to start again
- **THEN** it waits with "node is disabled" and starts once the node is enabled
- Test: `TestDisabledNodeGetsNoSecrets`

### Requirement: A dead node is seen as dead whatever was decided
A disabled or draining node without a heartbeat SHALL become `unreachable`, and its instances SHALL be handled as on any unreachable node. Draining or disabling an unreachable node SHALL NOT remove the failure of its instances. (M370, M366.)

#### Scenario: Disabled node dies
- **WHEN** a disabled node stops reporting
- **THEN** its stateless instances are replaced elsewhere and its stateful ones wait for it
- Test: `TestDisabledNodeFailureIsSeen/*`

#### Scenario: Dead node is disabled
- **WHEN** an unreachable node is disabled or drained
- **THEN** its instances keep their failure marks
- Test: `TestDisablingDeadNodeKeepsFailure/*`

### Requirement: Upgrade keeps the decision
A node that is `disabled` or `draining` under the earlier version SHALL be so after the server's upgrade, before any controller runs. (M370.)

#### Scenario: Old states
- **WHEN** the new server starts with nodes in the old states, reporting and silent ones
- **THEN** each has the administrative state, and is `alive` or `unreachable` by its heartbeat; a second run changes nothing
- Test: `TestNodeStateConversion/*`

#### Scenario: Conversion fails
- **WHEN** the store refuses the conversion
- **THEN** no controller starts, and it is tried again
- Test: `TestControllersWaitForNodeStateConversion`
