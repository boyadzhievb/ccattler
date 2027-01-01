# service-traffic Specification

## Purpose
Spreads the connections to a service over all of its instances, and keeps existing connections and sticky clients where they are when the rules are written again.

## Requirements

### Requirement: New connections are spread over all instances of a service
Each new connection to a service address SHALL reach any of the service's available instances with equal probability,
whatever the time between connections and however often the node writes its rules, with every data plane. The choice
SHALL be made once per connection. A sample is judged statistically: a few connections need not reach every instance.

#### Scenario: Little traffic
- **WHEN** 300 connections are made to a service with three instances and the node writes its unchanged rules before
  each of them
- **THEN** each instance gets between 55 and 145 connections and none fails
- **Test:** `TestConnectionsSpreadWhilePassesRun/nftables`, `/iptables` (real tools in a private network)

#### Scenario: One request per pass after an agent restart
- **WHEN** a service has one instance on the node and one behind another node, the agent's network setup starts anew, and
  the service address is asked once after each pass, as the failed E2E check did
- **THEN** the remote instance answers through the service address within 15 passes (by chance it would not in 1 of
  32,768 runs; with a counter that starts again it never does)
- **Test:** `TestRemoteInstanceAnswersAfterRestart/nftables`, `/iptables` (real tools; the other node is its own network
  namespace)

#### Scenario: Rules hold no counter
- **WHEN** the rules of a service with two or more instances are written
- **THEN** they choose at random with equal shares, and a service with one instance gets a direct rule
- **Test:** `TestServiceRulesChooseAtRandom/*` (two, three and seven instances, both firewalls, never skipped)

#### Scenario: First choice of a sticky gate on iptables
- **WHEN** the rules of a source-ip sticky gate with three instances are written with iptables
- **THEN** a client without a remembered instance gets one at random with equal shares, and a remembered one is kept
- **Test:** `TestStickyFirstChoiceIsRandom`

#### Scenario: Service address answers from another node
- **WHEN** a node's agent was restarted and the service has an instance on another node
- **THEN** the service address answers from that instance within 15 seconds of the restart; a later answer is a failure,
  and a failure shows the node's rules and which instances answered
- **Test:** E2E `deploy-run:network-before-init`

#### Scenario: Slow requests on a cluster
- **WHEN** 12 connections are made to a service with instances on two nodes, each more than one second after the last
- **THEN** at least two instances answer
- **Test:** E2E `deploy-run:network-before-init` (its last part), self-test `network_start_checks` cases

#### Scenario: UDP
- **WHEN** 300 UDP sockets each send several datagrams to a service with three instances while the rules are rewritten
- **THEN** each instance gets between 55 and 145 of the sockets, no socket changes its instance, and every datagram is
  answered
- **Test:** `TestUDPSocketsSpreadAndStay/nftables`, `/iptables`

### Requirement: Writing the rules again keeps what works
The node SHALL go on writing its rules on every pass, so that removed rules come back, without moving open connections and
without touching firewall rules of others.

#### Scenario: Open connection
- **WHEN** 20 connections are open while the rules are written ten times
- **THEN** every one stays with its instance and still carries data in both directions
- **Test:** `TestOpenConnectionSurvivesPasses/nftables`, `/iptables`

#### Scenario: Rules removed by hand
- **WHEN** the service's rules are removed from the node while connections are open and a foreign table and chain exist
- **THEN** the next pass brings the rules back, new connections are spread again, the open connections still carry data,
  and the foreign rules are unchanged
- **Test:** `TestRemovedServiceRulesComeBack/nftables`, `/iptables`

#### Scenario: Everything flushed
- **WHEN** all rules of the `nat` and `filter` tables (iptables), or the whole ruleset (nftables), are flushed while the agent runs
- **THEN** after the next pass service addresses answer, with the masquerade rule, and containers cannot reach etcd's ports; each
  shared rule is there exactly once, and the agent was not restarted
- **Test:** `TestFlushedFirewallComesBack/nftables`, `/iptables` (real tools)

#### Scenario: One shared rule missing (iptables)
- **WHEN** any one of the shared rules, or the main chain, is removed
- **THEN** the next pass restores it and leaves the others as they are, and a pass with nothing missing adds nothing
- **Test:** `TestMissingSharedRuleIsRestored/*`

#### Scenario: A shared rule cannot be checked or restored (iptables)
- **WHEN** the check of a shared rule fails for another reason than its absence, or adding it is refused
- **THEN** the pass fails and names it, no second copy is added, and the first pass in which all rules are there succeeds
- **Test:** `TestSharedRuleFailureFailsThePass/*` (never skipped)

#### Scenario: Connections during rewrites
- **WHEN** 5000 new connections are made while the rules are rewritten without pause
- **THEN** none fails
- **Test:** `TestNoConnectionFailsDuringRewrites/nftables`, `/iptables`

#### Scenario: Services come and go under traffic (nftables)
- **WHEN** new connections to one service are made without pause, and 20 connections to it are open, while other services
  are added and removed again and again
- **THEN** no new connection to that service fails, the open ones still carry data, an added service answers after its
  pass, and a removed one has no chain and no map entry left
- **Test:** `TestServiceChangesUnderTraffic/nftables`

#### Scenario: Instances come and go under traffic
- **WHEN** an instance is added to and removed from a service again and again, while connections to it are open and
  new ones are made to it and to another service without pause, all instances answering
- **THEN** no new connection fails, the open connections to every instance still carry data, and after each pass only
  instances of that pass get new connections
- **Test:** `TestInstanceChangesUnderTraffic/nftables`, `/iptables`

#### Scenario: An address goes to another service or gate (nftables)
- **WHEN** a service's address is given to another service, or a sticky gate is added to it or removed from it
- **THEN** after that pass the address leads to its new target, the old chain is gone, and other services lost nothing
- **Test:** `TestAddressMovesToAnotherTarget/nftables`

#### Scenario: Table, chain, rule or map entry deleted by hand (nftables)
- **WHEN** the table, a service's rules, or one map entry is deleted, also when that service is removed before the next pass
- **THEN** the next pass gives exactly the wanted rules, and tables of others are unchanged
- **Test:** `TestDeletedPartsComeBack/*`

#### Scenario: Agent restart (nftables)
- **WHEN** a new agent process finds the table of an earlier one, also of a version before this change, with services
  that no longer exist
- **THEN** its first pass leaves exactly the wanted rules
- **Test:** `TestFirstPassReplacesAnOlderTable`

#### Scenario: Rewrites replace no map (nftables)
- **WHEN** the rules of a pass after the first are written
- **THEN** they delete neither the table nor the map, and no rule holds a map or set of its own
- **Test:** `TestRepeatedPassKeepsTableAndMap` (never skipped)

#### Scenario: A rewrite fails
- **WHEN** the new rules of one iptables chain are refused
- **THEN** the chain keeps its old rules, the pass fails and names the chain, and the other services' rules are written
- **Test:** `TestRefusedChainKeepsItsRules`

### Requirement: A sticky client stays through rewrites
A client that a source-ip sticky gate has placed SHALL stay with its instance while that instance is available and the
gate remembers it, however often the rules are written.

#### Scenario: Rewrites between connections
- **WHEN** 20 clients connect ten times each, in changing order, with the rules rewritten before each round
- **THEN** every client reaches the same instance each time, and the clients are not all on one instance
- **Test:** `TestStickyClientsStayThroughPasses/nftables`, `/iptables`

#### Scenario: Another instance is removed or added
- **WHEN** an instance is removed from the gate, or one is added, on iptables
- **THEN** clients of the instances that remain stay where they are, and those of the removed one get another
- **Test:** `TestStickyClientsStayWhenInstancesChange`

### Requirement: An instance leaves the service before its agent stops it
When an agent is asked to stop, no service address SHALL lead to an instance of its node by the time the agent removes the node's network rules or stops the instance's container. The agent SHALL wait for this at most
5 s, SHALL log when that time ends the wait early, and SHALL still end within the service manager's stop limit. Known limit: a node with the iptables data plane and many services may take longer than this to follow, and
its new connections can fail until it has (M380). (M379.)

#### Scenario: Agent restarted
- **GIVEN** a service with a readiness probe and one instance on each of two nodes, and new connections made to its address from other nodes all the time
- **WHEN** the agent of one of the two nodes is restarted
- **THEN** no new connection fails; without a readiness probe, only those fail that reach the new container before its application listens
- Test: e2e check `deploy-run:agent-restart-traffic`

#### Scenario: Order of the stop
- **GIVEN** a node with running instances of services that have other instances elsewhere
- **WHEN** its agent is asked to stop
- **THEN** the instances are `pending` with a reason and have no endpoint before the first network rule is removed and the first container is stopped
- Test: `TestStoppingAgentLeavesServicesFirst`

#### Scenario: Nobody removes the endpoints
- **GIVEN** a cluster whose server does not work, or a store that does not answer
- **WHEN** the agent is asked to stop
- **THEN** it goes on after at most 5 s, stops every container, and gives those with an exclusive volume the same time as before
- Test: `TestStoppingAgentDoesNotWaitForever/*`

#### Scenario: Everything takes as long as it may
- **GIVEN** a store that does not answer, a network cleanup that hangs, and a container with an exclusive volume that uses the longest stop period
- **WHEN** the agent is asked to stop
- **THEN** the container gets its whole stop period, and the agent has ended before the service manager's 90 s
- Test: `TestStoppingAgentFitsServiceManagerLimit`

#### Scenario: The only instance of a service
- **GIVEN** a service whose only instance is on the node
- **WHEN** the agent is asked to stop
- **THEN** the instance leaves the service before its container is stopped, like every other
- Test: `TestStoppingAgentLeavesServicesFirst/only_instance`

#### Scenario: The wait is cut short
- **GIVEN** endpoints that disappear so late that the 5 s end before the other nodes had their 4 s
- **WHEN** the agent goes on with its stop
- **THEN** its log says so
- Test: `TestEndpointSettleCutShortIsLogged`

#### Scenario: Nothing to wait for
- **GIVEN** a node none of whose instances has an endpoint
- **WHEN** its agent is asked to stop
- **THEN** it does not wait
- Test: `TestStoppingAgentWithoutEndpointsDoesNotWait`

#### Scenario: The agent is not restarted
- **GIVEN** an agent that was stopped and stays stopped
- **WHEN** its node counts as unreachable
- **THEN** its instances are replaced as before, a stateful one waits for its node as before
- Test: `TestInstancesOfAStoppedAgentAreReplaced`

### Requirement: An instance pending for an agent restart is kept and explained
An instance that is `pending` because its agent stops or found no container SHALL keep its ID and its node, and SHALL NOT be replaced or placed anew because of that state. Its status and an event SHALL name the reason,
and the reason of an intentional stop SHALL differ from that of a container found missing. (M379.)

#### Scenario: Restart within the node's lease
- **GIVEN** a stateless and a stateful instance whose agent is restarted
- **WHEN** they are `pending` and all controllers and the scheduler run
- **THEN** no other instance is created, and both run again with the same ID on the same node
- Test: `TestPendingForAgentRestartIsNotReplaced/*`

#### Scenario: What operators see
- **WHEN** an agent is stopped, or starts and finds an instance's container missing
- **THEN** the status and an `instance.pending` event name the reason `node agent stopping or restarting`, or `no container found after agent start`, also when the instance has started again before the event is written
- Test: `TestAgentRestartReasonIsInTheEvents/*`

### Requirement: An instance without a container is not recorded as running
At the beginning of each cycle, before any container is started, an agent SHALL record as `pending` every instance placed on its node that is recorded as `running` or `starting` and has no container; in the first cycle
after its own start also one whose container has ended. An instance whose container runs or cannot be read SHALL be left as it is, and an evicted one is
ended by the rules of its node's drain (node-drain). (M379.)

#### Scenario: Another instance's init step runs
- **GIVEN** a node whose agent was killed or lost its power, and whose containers are gone
- **WHEN** the agent starts and an init step of one instance takes long
- **THEN** the other instances are `pending` without an endpoint before that step begins, and `running` again after their own start
- Test: `TestInstancesWithoutContainerArePendingBeforeAnyStart`

#### Scenario: Killed agent
- **GIVEN** an agent that was killed while its containers go on running
- **WHEN** the next agent starts
- **THEN** no instance changes its state, and no connection fails
- Test: `TestAdoptedContainersStayInService`; on cca-iso by hand

#### Scenario: Containers cannot be read
- **GIVEN** a runtime that does not answer, or answers for one container that its state is unknown
- **WHEN** a cycle begins
- **THEN** nothing is recorded for the instances concerned
- Test: `TestUnreadableContainersChangeNoState/*`

#### Scenario: Moved or stopped meanwhile
- **GIVEN** an instance that is moved to another node or stopped between the reading and the write
- **WHEN** the agent, stopping or starting, records it
- **THEN** the newer state stays
- Test: `TestOutdatedCorrectionIsRefused/*`

### Requirement: An instance gets an answer from its own service address
When an instance connects to the address of its own service, the connection SHALL be answered whichever instance is picked, the calling instance included, with every data plane. The source address the instance then sees is not
promised. (M384.)

#### Scenario: Several instances
- **GIVEN** a service with three instances on three nodes
- **WHEN** one of them connects to the service address again and again, until every instance has answered, at most 60 times
- **THEN** every instance has answered, the calling one included, and no connection failed
- Check: `deploy-run:service-reaches-itself` (eBPF); on cca-iso by hand for eBPF, nftables and iptables (recorded in tasks.md)

#### Scenario: One instance
- **GIVEN** a service with one instance
- **WHEN** that instance connects to the service address ten times
- **THEN** it answers itself every time
- Test: `TestInstanceReachesItselfThroughItsService/nftables`, `/iptables` (real tools, with `bridge-nf-call-iptables` on; where that is not available the case is skipped by name)

#### Scenario: UDP
- **GIVEN** a UDP service with one instance
- **WHEN** that instance sends datagrams to the service address
- **THEN** it receives them
- Test: `TestInstanceReachesItselfThroughItsService/nftables_udp`, `/iptables_udp`

#### Scenario: The setting reaches the bridge port
- **WHEN** the real bridge plugin sets up a container with the agent's configuration
- **THEN** hairpin mode is on for that container's port, and the container's IPv6 link-local address is valid
- Test: `TestBridgePortsReturnTraffic` (root, real plugin); `TestContainerNetworkConfigurationHasHairpin` (never skipped)
