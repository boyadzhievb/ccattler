# service-discovery Specification

## Purpose
Defines how a service is found by name inside the cluster: which DNS name answers a service's VIP, how a query
with more than one label is treated, and that service DNS is derived from the service's VIP rather than stored as a
separate fact.

## Requirements

### Requirement: A service resolves by its flat DNS name
A declared service with exposed ports SHALL get a VIP (`network/vip/service/{name}` and its port key), and the query
`{name}.cca.local` SHALL answer that VIP. A query with more than one label before the cluster domain SHALL NOT be
mapped to a service name; it is looked up only as a hostname record, as queried.

#### Scenario: A flat service resolves
- **GIVEN** a declared service `checkout` exposing port 8080, with a VIP
- **WHEN** a client queries `checkout.cca.local`
- **THEN** the answer is that VIP
- Test: `network/TestDNSServerResolvesFlatServiceNamesOnly`; deploy cluster by-hand check (tasks.md)

#### Scenario: A multi-label name is not a service name
- **GIVEN** a stored `payments/checkout` with a VIP, and no hostname record `checkout.payments`
- **WHEN** a client queries `checkout.payments.cca.local`
- **THEN** the answer is NXDOMAIN; a hostname record under the queried name still resolves as before
- Test: `network/TestDNSServerResolvesFlatServiceNamesOnly`, `network/TestDNSServerAnswersHostnameRecordAsQueried`

### Requirement: Service DNS has no separate fact
The network controller SHALL NOT write `network/dns/{service}` facts: the DNS server resolves a service through its
VIP fact. On upgrade the network controller SHALL delete the `network/dns/{name}` facts left by earlier releases,
at most 30 per cycle, and SHALL NOT touch the `network/dns/hostname/` and `network/dns/instance/` records of other
controllers.

#### Scenario: Old service DNS facts are removed
- **GIVEN** a store with `network/dns/web`, `network/dns/hostname/web-1` and `network/dns/instance/db-0`
- **WHEN** the network controller reconciles
- **THEN** `network/dns/web` is deleted and the other two keep their values; `web.cca.local` still resolves
- Test: `controllers/TestNetworkControllerRemovesServiceDNSFacts`

#### Scenario: A service named like a DNS sub-namespace
- **GIVEN** flat services `hostname` and `instance`, with the old facts `network/dns/hostname` and `network/dns/instance`
- **WHEN** the network controller reconciles
- **THEN** those two old facts are deleted, and no record under `network/dns/hostname/` or `network/dns/instance/` is written or deleted because of them
- Test: `controllers/TestNetworkControllerRemovesServiceDNSFacts`

#### Scenario: Many old facts stay within the change budget
- **GIVEN** 500 services with a VIP and an old service DNS fact each
- **WHEN** the network controller reconciles repeatedly
- **THEN** no cycle proposes more than the runner's change budget, every old fact is gone within ceil(500/30)+1 cycles, and no VIP fact changes
- Test: `controllers/TestNetworkControllerLegacyDNSCleanupKeepsChangeBudget`
