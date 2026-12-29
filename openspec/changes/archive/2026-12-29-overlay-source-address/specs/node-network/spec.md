# node-network Specification Delta

## ADDED Requirements

### Requirement: Other addresses of a node do not cut it off
A node in VXLAN mode SHALL reach containers on other nodes whatever other addresses its interfaces have and in whatever order the interfaces exist. This SHALL hold for connections of the node and of its containers, directly and through a service address. (M375.)

#### Scenario: Extra address on the loopback interface
- **GIVEN** a node with an additional global address on `lo`, and a container on another node
- **WHEN** the node and a container on it connect to that container, directly and through a service address
- **THEN** all four connections are answered
- Test: `TestOverlayAnswersWithExtraAddress/loopback/*`, with nftables and iptables; e2e check `deploy-run:extra-node-address`

#### Scenario: Another network card comes first
- **GIVEN** a node with a second network card that exists before the one with the node's address
- **WHEN** the same four connections are made
- **THEN** all are answered
- Test: `TestOverlayAnswersWithExtraAddress/earlier_card/*`

#### Scenario: The address appears while the agent runs
- **GIVEN** a running node
- **WHEN** an address is added to `lo`
- **THEN** new connections are answered, and existing ones go on
- Test: e2e check `deploy-run:extra-node-address`

### Requirement: A node has one source address towards other nodes
What a node sends to containers on other nodes, for itself or masqueraded for its containers, SHALL have as its source the first address of the node's container subnet. No container SHALL be given that address. (M375.)

#### Scenario: What the container sees
- **GIVEN** a node with the container subnet `10.100.1.0/24`
- **WHEN** the node, and a container on it, connect to a container on another node
- **THEN** that container sees `10.100.1.0` as the client
- Test: `TestOverlaySourceIsTunnelAddress`

#### Scenario: A node with the version before
- **GIVEN** two nodes, of which only one has this change
- **WHEN** each connects to a container on the other
- **THEN** both are answered
- Test: `TestOverlayAnswersWithExtraAddress/peer_without_address`; on cca-iso by hand, task 3.2

### Requirement: The tunnel address is kept right
On every pass of the network setup the node SHALL restore a missing tunnel address and remove any other IPv4 address from the tunnel interface, without an interruption of the routes to other nodes. While the address cannot be set, the pass SHALL count as failed, and the routes SHALL still be programmed. (M375.)

#### Scenario: Somebody removed it
- **GIVEN** a running node whose tunnel address was removed, and with it, by the kernel, the routes to other nodes
- **WHEN** the next pass has run
- **THEN** the address and the routes are back
- Test: `TestTunnelAddressIsRestored`

#### Scenario: The node has another container subnet
- **GIVEN** a tunnel interface with the address of an earlier subnet
- **WHEN** the agent starts with the new one
- **THEN** the interface has only the new address, and no pass ended without routes to other nodes
- Test: `TestTunnelAddressFollowsSubnet`

#### Scenario: It cannot be set
- **GIVEN** a command that fails when it sets the address
- **WHEN** the network is set up
- **THEN** the pass counts as failed with the reason, and the routes to other nodes are programmed
- Test: `TestTunnelAddressFailureIsFailedSetup`

#### Scenario: Nothing to do
- **GIVEN** a tunnel interface with exactly the right address
- **WHEN** a pass runs
- **THEN** it changes no address
- Test: `TestTunnelAddressIsLeftAlone`

### Requirement: The tunnel address does not stop a container network from being created
With the nerdctl runtime, the container network SHALL exist before the tunnel address is set. While it cannot be created, the address SHALL NOT be set, the pass SHALL count as failed with the reason, and creation SHALL be tried again. (M375.)

#### Scenario: New node with nerdctl
- **GIVEN** a node without nerdctl's network
- **WHEN** the agent starts and an instance is placed on it
- **THEN** the network is created, the tunnel address is set, and the instance runs
- Test: `TestContainerNetworkExistsBeforeTunnelAddress`; on cca-iso with real nerdctl by hand, task 3.3

#### Scenario: The network cannot be created yet
- **GIVEN** a nerdctl that fails at first
- **WHEN** it works later
- **THEN** the network is created before the address, without a restart of the agent
- Test: `TestContainerNetworkIsRetriedBeforeTunnelAddress`

#### Scenario: An address left by a killed agent
- **GIVEN** a tunnel address from an agent that was killed, and no container network
- **WHEN** the agent starts again
- **THEN** the address is removed, the network created, and the address set again
- Test: `TestLeftTunnelAddressDoesNotBlockContainerNetwork`
