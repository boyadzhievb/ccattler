## ADDED Requirements

### Requirement: Nested services get a VIP and a DNS name
Every declared service with exposed ports, flat or nested, SHALL get a VIP (`network/vip/service/{name}` and its
port key). Its DNS name SHALL be its name's segments in reverse order joined by dots, under the cluster domain:
`payments/checkout` is `checkout.payments.cca.local`, and a flat `web` stays `web.cca.local`. A query for that name
SHALL answer the service's VIP. (M230, moved from M175.)

#### Scenario: A nested service gets a VIP
- **GIVEN** a declared service `payments/checkout` exposing port 8080, next to a flat service `payments`
- **WHEN** the network controller reconciles
- **THEN** `network/vip/service/payments/checkout` holds a VIP from the VIP range, different from `payments`' VIP,
  and `payments`' VIP keys are unchanged
- Test: `controllers/TestNetworkControllerAssignsVIPToNestedService`

#### Scenario: A nested service resolves by DNS
- **GIVEN** `payments/checkout` with a VIP
- **WHEN** a client queries `checkout.payments.cca.local`
- **THEN** the answer is that VIP; `payments.cca.local` answers `payments`' VIP
- Test: `network/TestDNSServerResolvesNestedServiceName`; deploy cluster by-hand check (tasks.md)

#### Scenario: A name that is not a service
- **WHEN** a client queries `x.checkout.payments.cca.local` and no service `payments/checkout/x` exists
- **THEN** the answer is NXDOMAIN, as for any unknown name
- Test: `network/TestDNSServerResolvesNestedServiceName`

### Requirement: Service DNS has no separate fact
The network controller SHALL NOT write `network/dns/{service}` facts: the DNS server resolves a service through its
VIP fact. On upgrade the network controller SHALL delete the `network/dns/{name}` facts left by earlier releases,
and SHALL NOT touch the `network/dns/hostname/` and `network/dns/instance/` records of other controllers.

#### Scenario: Old service DNS facts are removed
- **GIVEN** a store with `network/dns/web`, `network/dns/hostname/web-1` and `network/dns/instance/db-0`
- **WHEN** the network controller reconciles
- **THEN** `network/dns/web` is deleted and the other two keep their values; `web.cca.local` still resolves
- Test: `controllers/TestNetworkControllerRemovesServiceDNSFacts`

#### Scenario: A service named like a DNS sub-namespace
- **WHEN** a configuration declares a service `hostname/x` or `instance/x`
- **THEN** no other controller's DNS record is written or deleted because of it
- Test: `controllers/TestNetworkControllerRemovesServiceDNSFacts`
