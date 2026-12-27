# Spec

## ADDED Requirements

### Requirement: A node's network does not wait for its instances
After an agent starts, the node SHALL program its service addresses and its network to other nodes independently of the instances placed on it. An init step or a start that takes long SHALL NOT delay them or stop them from following changes. (M372.)

#### Scenario: Init step held in the first cycle
- **GIVEN** a service address with a backend on another node, and an instance on this node whose init step does not end
- **WHEN** the agent starts
- **THEN** the service address is programmed with that backend while the init step still runs
- Test: `TestServiceAddressesWhileInitStepIsHeld`

#### Scenario: Backend changes meanwhile
- **GIVEN** the init step is still held
- **WHEN** the service gets another backend, or a node with a backend falls silent
- **THEN** the programmed backends follow
- Test: `TestServiceAddressesFollowChangesWhileInitStepIsHeld/*`

#### Scenario: Connection to another node
- **GIVEN** three nodes and an init step held on one of them
- **WHEN** that node's agent is restarted
- **THEN** within 15 s, with the init step still running, the node reaches a container on another node by its address and through a service address
- Test: e2e check `deploy-run:network-before-init`

#### Scenario: Full reboot
- **WHEN** the machine reboots with such an instance placed on it
- **THEN** the same holds after its agent has started
- Test: on cca-iso by hand, task 3.2

### Requirement: Init steps find the network
The first pass over a node's instances SHALL begin only after the first network pass has ended, or after 10 seconds. Failed or unfinished network setup SHALL NOT keep instances down longer than that. (M372.)

#### Scenario: Order
- **WHEN** the agent starts with an instance that has an init step
- **THEN** the init step begins after the service addresses were programmed once
- Test: `TestFirstInitStepStartsAfterNetworkPass`

#### Scenario: Network setup does not end
- **WHEN** the first network pass is held or fails
- **THEN** the instances start after 10 seconds, or at once after the failure, and the network setup is tried again
- Test: `TestInstancesStartWithoutNetworkPass/*`

### Requirement: One network setup at a time
A node SHALL run one network setup at a time, also during its first cycle, and it SHALL write no fact. When the agent stops, network setup SHALL have ended before the network is removed. (M372.)

#### Scenario: Passes do not overlap
- **WHEN** the first cycle is held for several intervals
- **THEN** network passes run one after another and never two at once
- Test: `TestNetworkPassesNeverOverlap`

#### Scenario: Nothing is written
- **WHEN** network passes run
- **THEN** no fact in the store has changed through them
- Test: `TestNetworkPassWritesNoFacts`

#### Scenario: Stop during the first cycle
- **WHEN** the agent is stopped while an init step is held or a network pass runs
- **THEN** no network pass runs or begins after the agent's loop has ended
- Test: `TestNoNetworkPassAfterStop/*`

### Requirement: Volume and address safeguards hold during the start
Network setup before the first cycle SHALL NOT start, stop or remove a container, and SHALL NOT change a volume claim or an address reservation. (M372, with M358 and M360.)

#### Scenario: Volume claimed elsewhere
- **GIVEN** an instance whose exclusive volume is still claimed by another instance
- **WHEN** the agent starts
- **THEN** the network is set up, and the instance waits with M358's reason
- Test: `TestEarlyNetworkKeepsVolumeOwnership`

#### Scenario: Addresses after a crash
- **GIVEN** containers with recorded addresses and an agent that was killed
- **WHEN** the agent starts again
- **THEN** the instances keep their IP and MAC addresses, and only M360's rules release a network
- Test: the tests of M360 and M367, unchanged; on cca-iso by hand, task 3.2
