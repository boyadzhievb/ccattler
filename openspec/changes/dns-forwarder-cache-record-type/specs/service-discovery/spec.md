# Spec Delta

## ADDED Requirements

### Requirement: A node's DNS answer matches the record type asked for
The DNS service on each node SHALL answer a query from its cache only when the cached reply was given for the same
name, record type and class and the same query options; names compare without regard to letter case. A reply for one record type SHALL NOT
answer a query for another, whichever was asked first.

#### Scenario: IPv6 query after an IPv4 query for a service
- **GIVEN** a service `metadata-db` with a VIP, and a node that has just answered the A query for `metadata-db.cca.local`
- **WHEN** a client on that node asks for the AAAA record of the same name
- **THEN** the reply repeats the AAAA question, reports no error and has no answer records
- Test: `network/TestDNSForwarder_ServiceAAAAAfterAHasNoAnswer`

#### Scenario: Both record types exist, in either order
- **GIVEN** an external name with an A and an AAAA record
- **WHEN** a client asks for both types, A first in one case and AAAA first in the other
- **THEN** each reply carries only records of the type asked for
- **AND** a repeat of each query within the cache time gets the same reply without another upstream query
- Test: `network/TestDNSForwarder_CachesEachRecordTypeSeparately`

#### Scenario: Both types asked at the same time
- **GIVEN** a node with an empty DNS cache
- **WHEN** many clients ask for the A and AAAA records of one name at the same time
- **THEN** every client gets a reply of the type it asked for
- Test: `network/TestDNSForwarder_ConcurrentRecordTypes` (also run with the race detector)

#### Scenario: Same question in different letter case
- **GIVEN** a cached A reply for `redis.cca.local`
- **WHEN** a client asks for the A record of `Redis.CCA.local`
- **THEN** it is answered from the cache
- Test: `network/TestDNSForwarder_CacheIgnoresLetterCase`

#### Scenario: A client that accepts large replies does not affect one that does not
- **GIVEN** a cached 1000-byte reply to a client whose query allows large replies (EDNS)
- **WHEN** another client asks the same question without that option
- **THEN** its query goes to the upstream server and it gets the reply made for it
- Test: `network/TestDNSForwarder_QueryOptionsDoNotShareReplies`

#### Scenario: Lookups in a container do not stall
- **GIVEN** a running cluster and a container that resolves names through its node
- **WHEN** it looks up a service name for IPv4 and IPv6 together, ten times in a row
- **THEN** every lookup returns the service's VIP in under 1 second
- Test: live check on cca-iso (tasks.md 3.2)

### Requirement: A node ignores an incomplete DNS query
The DNS service on each node SHALL NOT answer, forward or cache a query that ends before its record type and class,
and SHALL keep serving other queries.

#### Scenario: Query cut off after the name
- **GIVEN** a node's DNS service
- **WHEN** a client sends a query for `web.cca.local` that ends right after the name, and then a complete A query
- **THEN** the first gets no reply and does not reach the upstream server, and the second is answered normally
- Test: `network/TestDNSForwarder_IgnoresIncompleteQuestion`

### Requirement: The control plane DNS server survives an incomplete query
The control plane's DNS server SHALL ignore a query that ends before its record type and class, and SHALL keep
running and answering other queries.

#### Scenario: Cut-off query does not stop the server
- **GIVEN** a running control plane DNS server and a service `web` with a VIP
- **WHEN** a client sends queries for `web.cca.local` cut off at every length from the header to one byte short of
  complete, and then a complete A query
- **THEN** none of the cut-off queries gets a reply, the server is still running, and the complete query is answered
  with the VIP
- Test: `network/TestDNSServerIgnoresIncompleteQuestion`

### Requirement: A node accepts only the reply to its own DNS query
The DNS service on each node SHALL send each upstream query with an unpredictable transaction ID and SHALL relay or
cache only a reply that carries that ID, is marked as a response and repeats the question. It SHALL ignore any other
packet, keep waiting for the matching reply until its time limit, and keep running.

#### Scenario: Wrong replies arrive before the right one
- **GIVEN** an upstream that first sends a reply with another ID, one for another name, one for another type, one that
  is not marked as a response, and packets of 0, 1 and 11 bytes
- **WHEN** it then sends the matching reply
- **THEN** the client gets only the matching reply, with the client's own ID, and only that reply is cached
- Test: `network/TestDNSForwarder_IgnoresRepliesThatDoNotMatch`

#### Scenario: Only wrong replies arrive
- **GIVEN** an upstream that sends only packets that do not match
- **WHEN** a client asks for a name
- **THEN** it gets no reply, nothing is cached, and the next query with a correct upstream reply is answered
- Test: `network/TestDNSForwarder_SurvivesOnlyWrongReplies`

#### Scenario: The upstream ID is not the client's
- **GIVEN** a client that sends many queries with one fixed ID
- **WHEN** the node forwards them
- **THEN** the IDs seen by the upstream differ from each other
- Test: `network/TestDNSForwarder_UsesItsOwnTransactionID`

### Requirement: A node passes large DNS replies on whole
The DNS service on each node SHALL relay a reply of any UDP size unchanged except for the transaction ID. It SHALL NOT
cache a reply that is marked as cut or is larger than 4096 bytes.

#### Scenario: Reply larger than 512 bytes
- **GIVEN** an upstream that answers with 1000 bytes and one that answers with 5000 bytes
- **WHEN** a client that accepts such replies asks
- **THEN** it gets every byte, and a repeat of the query is answered from the cache only for the 1000-byte reply
- Test: `network/TestDNSForwarder_RelaysLargeRepliesWhole`

#### Scenario: Reply marked as cut
- **GIVEN** an upstream whose reply is marked as cut (TC)
- **WHEN** a client asks twice
- **THEN** both replies carry the mark and both queries reach the upstream
- Test: `network/TestDNSForwarder_DoesNotCacheCutReplies`
