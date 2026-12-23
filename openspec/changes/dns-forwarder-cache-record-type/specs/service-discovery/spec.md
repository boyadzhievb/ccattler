# Spec Delta

## ADDED Requirements

### Requirement: A node's DNS answer matches the record type asked for
The DNS service on each node SHALL answer a query from its cache only when the cached reply was given for the same
name, record type and class; names compare without regard to letter case. A reply for one record type SHALL NOT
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
