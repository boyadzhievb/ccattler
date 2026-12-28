# service-addresses Specification

## Purpose
Gives every service one stable address from the configured pool, uses freed addresses again and reports a full pool instead of handing out an invalid address.

## Requirements

### Requirement: Addresses come only from the configured pool
A service with an exposed port SHALL get an address only from the usable IPv4 addresses of `--vip-cidr`: inside the
range, and neither its first (network) nor its last (broadcast) address. `cca server` and `cca init` SHALL refuse a
`--vip-cidr` that is not an IPv4 range with at least one usable address.

#### Scenario: More create and delete cycles than the pool has addresses
- **GIVEN** the pool `10.200.0.0/24`
- **WHEN** two services are created and deleted in turn 600 times
- **THEN** every stored address is a usable address of the pool, and every service got one
- Test: `controllers/TestServiceAddressReuseAfterManyCycles`

#### Scenario: The size of the pool counts
- **GIVEN** the pools `10.0.0.32/28`, `10.0.0.0/30`, `10.0.0.5/24` and `10.0.0.0/22`
- **WHEN** services are created until no address is free
- **THEN** exactly the usable addresses of each range are assigned, each once
- Test: `controllers/TestServiceAddressPoolBounds/*`

#### Scenario: An unusable pool is refused
- **GIVEN** a `--vip-cidr` of `10.200.0.0`, `10.200.0.0/33`, `fd00::/64`, `10.0.0.0/31` or `10.0.0.1/32`
- **WHEN** `cca server` or `cca init` is started
- **THEN** it ends with an error that names the flag and the value, and nothing is written
- Test: `cmd/cca/TestUnusableServiceAddressPoolIsRefused/*`

### Requirement: An existing address is kept
The address a service has SHALL NOT change while the service is declared, whatever happens to its instances, to other
services or to the configured pool. A stored value that is not an IPv4 address SHALL be replaced by a free address, or
removed when none is free, with a warning that names the service and the old value.

#### Scenario: A full pool changes no existing address
- **GIVEN** a full pool
- **WHEN** another service is declared, and the controller runs repeatedly
- **THEN** no existing address fact changes
- Test: `controllers/TestFullServiceAddressPoolKeepsExistingAddresses`

#### Scenario: The configured pool changed
- **GIVEN** services with addresses of the former pool
- **WHEN** the server runs with another `--vip-cidr`
- **THEN** they keep their addresses and a new service gets one from the new pool
- Test: `controllers/TestServiceAddressKeptWhenPoolChanges`

#### Scenario: An impossible address stored by an earlier release
- **GIVEN** a service stored with `10.200.0.256`
- **WHEN** the controller runs, once with a free address and once with a full pool
- **THEN** the service has a usable address in the first case, and no address and the reason in the second
- Test: `controllers/TestImpossibleStoredServiceAddressIsReplaced/*`

#### Scenario: Instance addresses are not touched
- **GIVEN** instances with addresses and address reservations, and a full service address pool
- **WHEN** the controller runs
- **THEN** it proposes no change to any fact outside its own keys
- Test: `controllers/TestServiceAddressAllocationWritesOnlyItsOwnFacts`

### Requirement: Free addresses are used again
An address SHALL count as free only when no service holds it in the store. The address of a deleted service SHALL be
assigned again only after its removal is stored. Addresses that were not used recently SHALL be preferred: first the one
after the highest in use, and the lowest free one when the end of the pool is reached.

#### Scenario: Delete and create at the same time in a full pool
- **GIVEN** a full pool, one service deleted and another declared
- **WHEN** the controller runs until it proposes nothing
- **THEN** no state in between has two services with one address, and the new service has the released address
- Test: `controllers/TestReleasedServiceAddressIsReusedAfterItsRemoval`

### Requirement: A full pool is reported
When no address is free, the service SHALL get none, and the store SHALL state the reason with the pool until the
service has an address, is deleted or exposes no port. `cca get networking` SHALL show the service with that reason.
The controller SHALL NOT rewrite an unchanged reason, and other services SHALL be handled as usual.

#### Scenario: Pool full, then an address becomes free
- **GIVEN** a full pool and one service more than it holds
- **WHEN** the controller runs, a service is deleted, and it runs again
- **THEN** first the reason is stored once, then the service has an address and the reason is gone
- Test: `controllers/TestFullServiceAddressPoolIsReported`

#### Scenario: Shown to the user
- **GIVEN** a service without an address because the pool is full
- **WHEN** the user runs `cca get networking`, as a table and as JSON, as cluster admin and as a member of the owning team
- **THEN** the service is listed with the reason, and a member of another team does not see it
- Test: `api/TestStatusShowsServiceWithoutAddress`, `cmd/cca/TestNetworkingTableShowsServiceWithoutAddress`

#### Scenario: On a cluster
- **GIVEN** a cluster with a small pool
- **WHEN** more services are declared than it holds, then one is deleted
- **THEN** existing services answer all the time, and the waiting one gets its address and answers
- Test: manual run on cca-iso, recorded in tasks.md
