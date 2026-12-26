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
- **WHEN** a disabled node was rebooted and an instance with secrets on it has to start
- **THEN** it waits with "node is disabled" and starts once the node is enabled
- Test: `TestDisabledNodeGetsNoSecrets`

#### Scenario: Agent restarted without a reboot
- **WHEN** only the agent of a disabled node restarts
- **THEN** its instances may start again with secrets still in the machine's memory; nothing new is delivered
- Test: `TestDisabledNodeReusesOnlyHeldSecrets`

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

### Requirement: An upgrade server by server keeps every decision
While a server of a version without the administrative state is running, no newer server SHALL lead, convert a node's state or carry out a node command. A node that was disabled before the upgrade SHALL get no instance and no secret at any point of it. (M370.)

#### Scenario: New standby beside an old leader
- **GIVEN** a disabled and a drained node and an old server that leads
- **WHEN** a new server starts
- **THEN** both nodes' facts stay as they are, and the new server does not lead
- Test: `TestNewServerWaitsForOlderServers/*`

#### Scenario: Leader upgraded last
- **WHEN** the last old server has stopped and its report has ended
- **THEN** a new server leads, converts both nodes before any controller runs, and neither gets an instance
- Test: `TestConversionOnlyAfterLeadership`

#### Scenario: Node command during the upgrade
- **WHEN** a node command reaches a new server while an old one runs
- **THEN** it is refused, names the old server, and nothing is written
- Test: `TestNodeCommandRefusedBesideOlderServer/*`

#### Scenario: Secrets during the upgrade
- **WHEN** a node that is `disabled` in the old form asks a new server for secrets or gate keys
- **THEN** it is refused
- Test: `TestOldDisabledValueGetsNoSecrets`

### Requirement: Every unfinished instance on a dead node is failed
When a node is `unreachable`, every instance placed on it that is neither stopped nor failed SHALL be marked failed by the node's failure, whatever it waits for, and SHALL NOT hold its group there. (M370.)

#### Scenario: Instance waiting for its secret on a disabled node that dies
- **WHEN** the node dies
- **THEN** a stateless instance is replaced on another node, its group follows, and a stateful one waits with its name, volume and address
- Test: `TestWaitingInstanceOnDeadNodeIsReplaced/*`
