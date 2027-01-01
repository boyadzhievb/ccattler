# node-network Specification

## Purpose
Sets up a node's service addresses and its connection to other nodes after an agent start or a reboot, independently of how long its instances take to start.

## Requirements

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

### Requirement: A name or another node's address family does not fail the setup
The network setup SHALL NOT fail because a service or gate route has a long name, because one name begins with another, or because another node's address or subnet is not IPv4. Chains of an earlier release SHALL be removed without leaving a service address unserved and without touching anybody else's rules. (M372.)

#### Scenario: Long and similar names
- **GIVEN** the iptables backend, a 63-character service name, a long gate route name and names that differ only late or only in punctuation
- **WHEN** the network is set up, also after an agent restart
- **THEN** each has its own chain that iptables accepts, under the same name as before
- Test: `TestIptablesLongAndSimilarNames`, `TestLongNameAndIPv6PeerDoNotHoldInitSteps`, `TestNftablesLongNames`

#### Scenario: One service removed
- **GIVEN** services `shop`, `shop-01`, `shop-02` and twenty more of that kind
- **WHEN** `shop` is removed
- **THEN** every other service keeps its jump rule in every pass
- Test: `TestIptablesRemovedServiceKeepsTheOthers/*`, `TestIptablesJumpRemovalMatchesTheExactChain`

#### Scenario: Chains of an earlier release
- **GIVEN** the chains an earlier agent left, and rules of somebody else
- **WHEN** the network is set up
- **THEN** they are removed once the new chains are in place, a chain without a replacement stays, and nothing else changes
- **AND** a chain that a foreign rule still jumps to counts as a failed setup until the rule is gone
- Test: `TestIptablesUpgradeReplacesEarlierChains`, `TestIptablesUpgradeKeepsAnEarlierChainWithoutReplacement`, `TestIptablesReferencedEarlierChain`, `TestIptablesCleanupRemovesEarlierChains`

#### Scenario: Another node without IPv4
- **GIVEN** nodes with IPv4 addresses and one with an IPv6 address
- **WHEN** the tunnels are set up
- **THEN** the IPv4 nodes are programmed, the other is skipped, and the setup succeeds
- **AND** a node whose own address is not IPv4 and has other nodes reports a failed setup
- Test: `TestUnusablePeerWithoutIPv4IsSkipped`, `TestUnusableOwnAddressStaysAFailure`, `TestLongNameAndIPv6PeerDoNotHoldInitSteps`

### Requirement: A gate cannot stop or take over other services' rules
Firewall objects SHALL be named independently of service and gate names, without shortening or replacing characters as the means to tell them apart. No gate, whatever its name or state, SHALL keep the rules of other services from being programmed. A gate name longer than 252 bytes SHALL be refused when a configuration is applied, before anything is stored, with an error that names the gate, its length and the limit. (M372.)

#### Scenario: Long gate names
- **GIVEN** sticky gates (source-ip and cookie) with names of 193, 252 and 253 bytes, stored
- **WHEN** the network is set up with nftables and with iptables
- **THEN** the setup succeeds, and every service and gate has its rules
- Test: `TestLongGateNamesOnEveryBackend/*`, `TestLongGateNameDoesNotHoldInitSteps`

#### Scenario: A too long gate name is refused
- **GIVEN** a configuration with a gate name of 253 bytes, new or already stored, and other changes
- **WHEN** it is linted or applied, through the CLI and directly at the API
- **THEN** it is refused with the gate, the length, the limit and that it must be renamed, and nothing is stored; 193 and 252 bytes are accepted
- Test: `TestGateNameLengthLimit/*`, `TestApplyRefusesTooLongGateNameAndStoresNothing`

#### Scenario: Names that look alike, two tenants
- **GIVEN** gates `shop-pub`, `shop_pub`, `shop.pub` and `shop:pub` of different teams in front of different services, and services whose stored names differ only in punctuation
- **WHEN** the network is set up with nftables and with iptables, for source-ip and cookie gates
- **THEN** each service address leads only to that service's own backends, and no client list is shared
- Test: `TestLookAlikeGatesStayApart/*`

#### Scenario: One gate that cannot be programmed
- **GIVEN** a cookie gate whose proxy does not listen on this node, and other services and gates
- **WHEN** the network is set up
- **THEN** all others have their rules, its service answers without stickiness, and the setup counts as failed
- Test: `TestGateWithoutProxyStopsNoOtherRules/*`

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

### Requirement: Containers keep their way out after a firewall flush
After the firewall rules of a node were removed, in part or all of them, new connections of its running containers to machines outside the cluster SHALL work again when the next complete egress check has ended. This SHALL hold with every data plane and SHALL NOT need a container to be started again. (M376.)

#### Scenario: Everything flushed
- **GIVEN** a running container that reaches a machine outside the cluster
- **WHEN** all firewall rules of its node are flushed and the next pass has run
- **THEN** the same container reaches that machine with a new connection
- Test: `TestEgressComesBackAfterFlush`; e2e check `deploy-run:egress-after-flush`

#### Scenario: Flushed while the agent is dead
- **GIVEN** a node whose agent was killed and whose firewall rules were all flushed
- **WHEN** the agent starts and its first pass has run
- **THEN** the containers that went on running reach machines outside the cluster
- Test: `TestEgressComesBackWithNewAgent`; e2e check `deploy-run:egress-after-flush`

#### Scenario: Every data plane
- **GIVEN** a node with eBPF, one with nftables and one with iptables as its data plane
- **WHEN** the firewall of each is flushed
- **THEN** the containers of all three get their way out back
- Test: `TestEgressIsKeptWithEveryDataPlane`; on cca-iso by hand, task 3.2

### Requirement: The source address is the same as before the flush
With only the node's own rule in place, a container's connection SHALL show the node's address to a machine outside the cluster and the node's tunnel address to a container on another node. Within the node's container subnet, and for multicast, the container's own address SHALL stay. With the container plugin's rules also in place the result SHALL be the same. (M376.)

#### Scenario: What each side sees
- **GIVEN** a node with the container subnet `10.100.1.0/24` and only its own rule
- **WHEN** its container `10.100.1.5` connects to an outside machine, to a container on another node and to one on the same node
- **THEN** they see the node's address, `10.100.1.0` and `10.100.1.5`
- Test: `TestEgressSourceAddresses`

#### Scenario: Multicast
- **WHEN** a container sends to a group in `224.0.0.0/4` and the node forwards it
- **THEN** the receiver sees the container's own address
- Test: `TestEgressLeavesMulticastAlone`

#### Scenario: Together with the plugin's rules
- **GIVEN** a node that has the plugin's rules and its own
- **WHEN** the same connections are made
- **THEN** every side sees the same address as with either of them alone
- Test: `TestEgressSourceAddresses/with_plugin_rules`

#### Scenario: Several container subnets
- **GIVEN** two container subnets that belong to one node
- **WHEN** a container of one connects to a container of the other, and to an outside machine
- **THEN** the container sees the sender's own address, and the outside machine sees the node's
- Test: `TestEgressWithSeveralSubnets`

### Requirement: The node's own egress rule is kept right
Every egress check, one each second, SHALL find or restore exactly one complete rule for each container subnet of the node. A missing, duplicate, incomplete, disabled or outdated rule SHALL be replaced in one step, so that at no moment a correct rule is absent because of the replacement. When everything is right the pass SHALL change nothing. (M376.)

#### Scenario: Damaged rules
- **GIVEN** the node's rule is there twice, or without one of its parts, or switched off
- **WHEN** the next pass has run
- **THEN** exactly one complete rule is there
- Test: `TestEgressRuleIsRepaired`

#### Scenario: The node has another container subnet
- **GIVEN** a rule for an earlier subnet
- **WHEN** the agent starts with the new one
- **THEN** there is a rule for the new subnet and none for the earlier one
- Test: `TestEgressRuleFollowsSubnet`

#### Scenario: Replaced under traffic
- **GIVEN** a container that opens connections to an outside machine all the time
- **WHEN** its node's rule is replaced
- **THEN** none of them fails
- Test: `TestEgressReplacementLosesNoConnection`

#### Scenario: Nothing to do
- **GIVEN** a complete rule
- **WHEN** a pass runs
- **THEN** it only reads
- Test: `TestEgressRuleIsLeftAlone`

### Requirement: Only the node's own egress rule is touched
Restoring, replacing and removing the rule SHALL change no other firewall rule, chain, table or counter, neither the container plugin's nor anyone else's, and SHALL flush nothing that is not CCattler's own. The rule SHALL NOT be taken for a container's when addresses are released. (M376.)

#### Scenario: Rules of others
- **GIVEN** a firewall with rules of the plugin and of another program, some of them for the same subnet
- **WHEN** the node's rule is added, replaced and removed
- **THEN** all the others are the same as before, in the same order
- Test: `TestEgressLeavesOtherRulesAlone`

#### Scenario: A container's address is released
- **GIVEN** a node with its own rule
- **WHEN** the network of a container is released
- **THEN** the release completes and the node's rule stays
- Test: `TestReleaseIgnoresEgressRule`

### Requirement: The rule is written where the containers' rules belong
The node SHALL write its rule through the firewall interface that the container plugin uses for the node's containers. An installed program alone SHALL NOT decide it. When that interface cannot be established, or the rules of running containers are found in another one, the node SHALL change no firewall rule and SHALL report why. (M376.)

#### Scenario: Both programs are installed
- **GIVEN** a node with `nft` and a working `iptables`
- **WHEN** the rule is written, also right after a full flush
- **THEN** it is written with `iptables`, whichever of its two variants that is, as the plugin does
- Test: `TestEgressUsesThePluginsFirewall/both_installed`, `/iptables_legacy`

#### Scenario: No iptables
- **GIVEN** a node with `nft` only
- **WHEN** the rule is written
- **THEN** it is written with `nft`
- Test: `TestEgressUsesThePluginsFirewall/nftables_only`

#### Scenario: It cannot be told
- **GIVEN** an installed `iptables` that cannot read its rules, or neither program
- **WHEN** a pass runs
- **THEN** no rule is written with either program, and the node reports the reason
- Test: `TestUnknownFirewallIsReported`

#### Scenario: The containers' rules are elsewhere
- **GIVEN** running containers whose rules are in iptables-legacy, while `iptables` now writes to nf_tables
- **WHEN** the node's rule is missing and a pass runs
- **THEN** nothing is written, and the report names both places
- Test: `TestContradictingFirewallIsReported`

### Requirement: A failure is reported and tried again
When the rule cannot be read, written or confirmed after writing, the node SHALL say so with the reason in its log and in its description, and SHALL try again on every pass. A failed reading SHALL NOT lead to a write. The report SHALL disappear when the rule is right. The failure SHALL NOT hold up the data plane, the tunnel or starting containers. (M376.)

#### Scenario: The reading fails
- **GIVEN** a firewall that is locked by another program
- **WHEN** a pass runs
- **THEN** no rule is added, and the node's description names the reason
- Test: `TestEgressFailureIsReported/reading`

#### Scenario: The writing fails
- **GIVEN** a firewall that refuses the rule, or that does not show it after it was written
- **WHEN** passes run, and then the cause disappears
- **THEN** the reason is reported once, not on every pass, and is gone after the next pass
- Test: `TestEgressFailureIsReported/writing`, `/not_there_after_writing`

#### Scenario: The store cannot be reached
- **WHEN** the firewall was flushed and the store does not answer
- **THEN** the rule is restored, and a report that could not be stored is stored later
- Test: `TestEgressDoesNotNeedTheStore`

#### Scenario: The data plane hangs
- **GIVEN** a data plane pass that takes long or does not end
- **WHEN** the firewall is flushed
- **THEN** the rule is restored within seconds, and the data plane pass is not cut off
- Test: `TestEgressDoesNotWaitForTheDataPlane`

#### Scenario: Containers start all the same
- **GIVEN** a node that cannot write its rule
- **WHEN** an instance with a setup step is placed there
- **THEN** it starts
- Test: `TestEgressFailureDoesNotHoldStarts`

### Requirement: An orderly stop removes the egress rule last
An agent that stops in an orderly way SHALL remove the node's rule only after the containers have stopped. While one is still running, or that is not known, the rule SHALL stay. (M376.)

#### Scenario: Orderly stop
- **GIVEN** a container that reports to an outside machine while it shuts down
- **WHEN** its agent stops
- **THEN** the report arrives, and after the stop the rule is gone
- Test: `TestStoppingAgentRemovesEgressLast`

#### Scenario: A container is still running
- **WHEN** the agent ends although a container could not be stopped
- **THEN** the rule stays
- Test: `TestStoppingAgentRemovesEgressLast/container_left`
