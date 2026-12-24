# Spec Delta

## ADDED Requirements

### Requirement: DNS work is bounded
The DNS service on each node and in `cca server` SHALL limit how many queries it handles at once, in total and for each
client address, and SHALL drop queries over a limit without a reply. Its memory SHALL NOT grow with the number of
packets a client sends.

#### Scenario: One client repeats a cached question at full speed
- **GIVEN** a node's DNS service with a cached reply
- **WHEN** one client repeats that question at full speed for several seconds
- **THEN** the number of goroutines stays bounded, and another client's lookup of the same name is answered
- Test: `network/TestDNSForwarder_CachedFloodStaysBounded`

#### Scenario: One client floods the control plane's DNS server
- **GIVEN** a running control plane DNS server whose store answers slowly
- **WHEN** one client sends queries faster than they are answered
- **THEN** the number of queries in work stays at that client's limit, and after the flood a query is answered normally
- Test: `network/TestDNSServerFloodStaysBounded`

#### Scenario: Slots come back
- **GIVEN** a client that has used its whole limit
- **WHEN** its queries end with a reply, a timeout or an upstream error
- **THEN** its next query is accepted, and no count is left for a client without waiting queries
- Test: `network/TestDNSForwarder_ReleasesSlots`, `network/TestDNSLimiter`

#### Scenario: The store does not answer
- **GIVEN** a control plane DNS server whose store hangs
- **WHEN** queries use every slot and the store then answers again
- **THEN** each hanging query ends within 3 seconds, and new queries are answered
- Test: `network/TestDNSServerHangingStoreReturnsSlots`

#### Scenario: Replies that cannot be delivered
- **GIVEN** a DNS socket whose send buffer is full, because the clients' addresses do not exist on the link
- **WHEN** further replies are due
- **THEN** they are dropped at once and the service keeps reading queries
- Test: `network/TestDNSReplyNeverWaits` (Linux, in its own network namespace; skipped with a reason where that is not
  allowed, then run by the main session)

### Requirement: One client cannot take a node's DNS from the others
On each node, a client at its limit SHALL NOT stop other clients from being answered. Queries waiting for the external
resolver SHALL NOT stop service names from being answered, and cached names SHALL be answered whatever limits are reached.

#### Scenario: A client asks a silent external resolver for many names
- **GIVEN** an external resolver that does not answer, and a client at its limit with different external names
- **WHEN** another client asks for an external name, for a service name and for a cached name
- **THEN** its external query reaches the resolver, and the other two are answered at once
- Test: `network/TestDNSForwarder_ClientLimitProtectsOthers`

#### Scenario: Every slot of the external resolver is in use
- **GIVEN** several clients that together use all slots of a silent external resolver
- **WHEN** a client asks for an uncached service name and for a cached external name
- **THEN** both are answered at once
- Test: `network/TestDNSForwarder_UpstreamsHaveSeparateLimits`

### Requirement: Identical waiting DNS queries share one upstream query
The DNS service on each node SHALL have at most one upstream query waiting for the same question with the same options.
Each client that asked meanwhile SHALL get that reply with its own transaction ID.

#### Scenario: Many clients ask the same question at once
- **GIVEN** an upstream that holds its reply back
- **WHEN** 100 queries from 4 clients ask the same question, then the upstream replies
- **THEN** the upstream has received one query, and every query gets the reply with its own transaction ID
- Test: `network/TestDNSForwarder_IdenticalQueriesShareOneUpstreamQuery`

#### Scenario: Different questions do not share
- **GIVEN** an upstream that holds its replies back
- **WHEN** queries for one name differ in record type or options, and others only in letter case
- **THEN** the upstream receives one query for each type and option set, and each client gets the reply to its own
- Test: `network/TestDNSForwarder_DifferentQueriesDoNotShare`

#### Scenario: A client asks again while the shared query runs
- **GIVEN** an upstream query whose first packet was lost, and clients waiting for it
- **WHEN** one of them asks again within 3 seconds
- **THEN** no second upstream query starts, and every client is answered after the packet is sent again
- Test: `network/TestDNSForwarder_LostPacketIsSentAgain`

#### Scenario: The shared query fails
- **GIVEN** several clients waiting for the same question at an upstream that stays silent
- **WHEN** the time limit passes, and then one of them asks again and the upstream answers
- **THEN** none gets a reply to the first queries, and the new query reaches the upstream and is answered
- Test: `network/TestDNSForwarder_SharedQueryFailureIsNotKept`

### Requirement: A lost packet does not fail a DNS lookup
When an upstream has not answered after 1 second, the DNS service on each node SHALL send the same packet once more, with the
same port and transaction ID. A client that joined after the last packet was sent SHALL NOT fail with that query: one new
upstream query SHALL start for it. No client SHALL wait longer than 3 seconds from its own query.

#### Scenario: One packet is lost
- **GIVEN** an upstream that does not get the first packet, or whose first reply is lost
- **WHEN** several clients ask the same question
- **THEN** the upstream gets the same bytes again after 1 second from the same port, and every client is answered
- Test: `network/TestDNSForwarder_LostPacketIsSentAgain`

#### Scenario: A client joins a query that then fails
- **GIVEN** an upstream query whose two packets were both lost, and a client that joined after the second one
- **WHEN** the query's 3 seconds pass and the upstream answers again
- **THEN** a new upstream query with another transaction ID is sent, and that client is answered within 3 seconds of asking
- Test: `network/TestDNSForwarder_LateClientsGetTheirOwnQuery`

### Requirement: DNS services answer questions only
The DNS service on each node and in `cca server` SHALL ignore a message that is marked as an answer: no reply, no upstream
query, no store lookup and no slot.

#### Scenario: A message marked as an answer
- **GIVEN** each of the two DNS services, with the name in the node's cache and without
- **WHEN** it receives a message that is marked as an answer, including one that a DNS service itself has sent
- **THEN** it sends nothing and looks nothing up, and the next question is answered
- Test: `network/TestDNSServicesIgnoreAnswers`
