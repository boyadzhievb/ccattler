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
- **THEN** within 15 s the node reaches a container on another node by its address and through a service address
- **AND** it still does while the init step runs
- Test: e2e check `deploy-run:network-before-init`

#### Scenario: Full reboot
- **WHEN** the machine reboots with such an instance placed on it
- **THEN** the same holds after its agent has started
- Test: on cca-iso by hand, task 3.2

### Requirement: No init step before the network is set up
After an agent starts, no init step SHALL run before the node's network was set up successfully once. The first pass over the instances SHALL wait for that at most 10 seconds. The end of this wait SHALL NOT permit an init step. (M372.)

#### Scenario: Order
- **WHEN** the agent starts with an instance that has an init step
- **THEN** the init step begins after the network was set up successfully
- Test: `TestInitStepWaitsForNetworkSetup`

#### Scenario: Setup takes longer than 10 seconds
- **GIVEN** an instance with an init step and one without, both placed on the node
- **WHEN** the network setup is held or fails for longer than 10 seconds
- **THEN** the first is `pending` with a reason that names the network, no init step has run, and none of its retries is used
- **AND** the second runs, and network setup is still tried
- Test: `TestSlowNetworkHoldsOnlyInitSteps/*`

#### Scenario: Setup succeeds later
- **WHEN** the network setup then succeeds
- **THEN** the init step runs and the instance starts, with the same ID, without another command
- Test: `TestInitStepRunsOnceNetworkIsReady`

#### Scenario: Init steps already done
- **WHEN** the agent restarts and all init steps of an instance have succeeded before
- **THEN** the instance does not wait for the network longer than the 10 seconds
- Test: `TestFinishedInitStepsNeedNoNetwork`

#### Scenario: One known node cannot be used
- **WHEN** another node does not answer, or its recorded address cannot be used
- **THEN** the setup still counts as successful
- Test: `TestUnusablePeerDoesNotHoldInitSteps/*`

#### Scenario: A firewall operation fails
- **GIVEN** the selected backend is nftables or iptables
- **WHEN** a service address, chain or rule cannot be programmed
- **THEN** the setup counts as failed, everything else is still programmed, and the instance stays `pending` until a later try succeeds
- Test: `TestFirewallFailureIsFailedSetup/*`

#### Scenario: The other backend is missing
- **WHEN** the tool of a backend that is not selected is not installed
- **THEN** the setup still counts as successful
- Test: `TestUnselectedFirewallBackendIsNoFailure/*`

#### Scenario: Later failure
- **GIVEN** a network setup that has succeeded once
- **WHEN** a later one fails
- **THEN** init steps still run, as before this change
- Test: `TestLaterNetworkFailureHoldsNothing`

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
