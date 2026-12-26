# container-network Specification Delta

## ADDED Requirements

### Requirement: An instance keeps its hardware address with its IP address
As long as an instance keeps its IP address on a node (M360), every container that runs under its ID there SHALL have the same MAC address. When the network plugin gives another one, the agent SHALL record the one that is really used and SHALL log it; this alone SHALL NOT end the reservation of the IP. (M367.)

#### Scenario: Container restart
- **GIVEN** a running instance with IP A and MAC M
- **WHEN** its container ends and it is started again, also by another agent process or after a reboot
- **THEN** the new container has A and M
- Test: `TestInstanceKeepsHardwareAddress/restart`, `/other_agent_process`

#### Scenario: Record of an earlier version
- **GIVEN** a record with an address and without a MAC
- **WHEN** the instance is started again
- **THEN** it keeps A, and the MAC it gets is recorded and used from then on
- Test: `TestInstanceKeepsHardwareAddress/earlier_record`

#### Scenario: The plugin ignores the request
- **WHEN** the plugin gives another MAC than asked for
- **THEN** the instance keeps A, the MAC in use is recorded, and one warning names both
- Test: `TestInstanceKeepsHardwareAddress/plugin_ignores_it`

#### Scenario: New address
- **WHEN** an instance gets a new IP because the node's range changed, or its first IP
- **THEN** the MAC of that network setup is recorded with it, and no earlier one is asked for
- Test: `TestInstanceKeepsHardwareAddress/new_address`

### Requirement: Recovery needs proof that the container can be reached
When an instance gets its recorded address back, the agent SHALL start the container's process only after the container's own network answered a connection from the node at that address. Without an answer in the time limit, or when the check itself fails, the instance SHALL stay `pending` with the reason. It
SHALL NOT be `running` or `failed`, SHALL keep its ID, node, IP address and MAC, and SHALL be tried again after a growing pause of at most five minutes. (M367.)

#### Scenario: It answers
- **WHEN** the network at the recorded address answers
- **THEN** the process is started and the instance becomes `running` as before
- Test: `TestStartNeedsReachableAddress/answers`

#### Scenario: No answer
- **WHEN** nothing answers in the time limit
- **THEN** no process was started, the instance is `pending` with the address and the reason, its reservation and record are unchanged, and no other instance is created
- Test: `TestStartNeedsReachableAddress/no_answer`, `TestUnreachableRestartIsNotReplaced`

#### Scenario: The check cannot be made
- **WHEN** the check ends with an error that says nothing about the container
- **THEN** the same as without an answer
- Test: `TestStartNeedsReachableAddress/inconclusive`

#### Scenario: It answers later
- **GIVEN** an instance that waits for this reason
- **WHEN** a later attempt gets an answer
- **THEN** it runs with the same IP and MAC
- Test: `TestStartNeedsReachableAddress/answers_later`

#### Scenario: Old entry of the node
- **GIVEN** the node still has a neighbour entry with another MAC for the address
- **WHEN** the instance is started again
- **THEN** the agent removes the entry of exactly this address and the check reaches the new container
- Test: `TestStaleNeighbourEntryIsRemoved`; on cca-iso with a record without a MAC (recorded in tasks.md)
