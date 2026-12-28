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
