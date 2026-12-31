# Spec Delta

## ADDED Requirements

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
