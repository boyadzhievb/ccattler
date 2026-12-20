# Spec Delta

## ADDED Requirements

### Requirement: The testbed's per-service checks reach every service
The cluster test's VIP reachability and DNS check, its HTTP-through-VIP check, and the health check's endpoint check
(Check 9) SHALL each run their per-service check for every service in the cluster status, on VMs and on bare metal.
A remote command run for one service SHALL NOT consume the list of the services after it. (M317.)

#### Scenario: Every service reached on VMs
- **GIVEN** a cluster status with three services that have a VIP, two of them on HTTP ports, and two nodes with an
  active agent, reached through `vmherd ssh`, whose remote commands read their stdin
- **WHEN** the VIP and DNS check, the HTTP check and Check 9 run
- **THEN** the VIP and DNS check tests every one of the three services from each node with an active agent
- **AND** the HTTP check tests both HTTP-port services
- **AND** Check 9 tests all three services
- **AND** each check reports its result for every service
- Test: `TestE2EServiceLoopsReachEveryService` (self-test case `every-service-vmherd`; red first: on the base only the
  first service is reached)

#### Scenario: Every service reached on bare metal
- **GIVEN** the same three services and nodes, reached through plain `ssh`, whose remote commands read their stdin
- **WHEN** the VIP and DNS check and the HTTP check run
- **THEN** every service is tested exactly as on VMs
- Test: `TestE2EServiceLoopsReachEveryService` (self-test case `every-service-baremetal`; red first)

#### Scenario: Several services checked in a real E2E run
- **GIVEN** the push E2E run on this milestone's fix, with the workloads whoami and wordpress
- **WHEN** the cluster test runs its VIP, DNS and HTTP steps
- **THEN** its log has a VIP line and a DNS line for every service in the cluster status, from every node with an
  active agent, and an HTTP line for every HTTP-port service
- Check: `e2e-run:vip-every-service` (run ID and the services named in the log, recorded in tasks.md)

#### Scenario: Several services checked by the health check
- **GIVEN** a health-check run on the LAN cluster after this milestone's fix
- **WHEN** Check 9 runs
- **THEN** its log has one line for every service in the cluster status
- Check: `health-check:endpoints-every-service` (run ID and the services named in the log, recorded in tasks.md)

#### Scenario: Several services checked in the closing run
- **GIVEN** the closing full Deploy Testbed run
- **WHEN** the cluster test runs its VIP, DNS and HTTP steps
- **THEN** its log has a VIP line and a DNS line for every service in the cluster status, and an HTTP line for every
  HTTP-port service
- Check: `deploy-run:vip-every-service` (run ID and the services named in the log, recorded in tasks.md)

### Requirement: A service that fails its check fails the run, wherever it is in the list
When a service's per-service check fails, the check SHALL report that service by name and apply its existing failure
rule, also when the service is the last one in the cluster status. The VIP check and the fast-start HTTP check fail
the cluster test, and an unreachable endpoint fails the health check. A service whose check did not run SHALL NOT
count as passed. (M317.)

#### Scenario: The last service's VIP is unreachable
- **GIVEN** three services, the VIP of the third unreachable from one node
- **WHEN** the VIP and DNS check runs
- **THEN** it names the third service and that node as not reachable, and the cluster test fails
- Test: `TestE2EServiceLoopsReachEveryService` (self-test case `last-vip-unreachable`; red first: on the base the
  third service is never tested and the check passes)

#### Scenario: The last endpoint is unreachable in the health check
- **GIVEN** three services, the endpoint of the third neither answering HTTP nor accepting TCP
- **WHEN** Check 9 runs
- **THEN** it names the third service as unreachable, counts one unreachable endpoint, and the health check fails
- Test: `TestE2EServiceLoopsReachEveryService` (self-test case `last-endpoint-unreachable`; red first)

#### Scenario: The fast-start service is last and fails HTTP
- **GIVEN** three HTTP-port services with whoami last, and whoami's VIP answering with no HTTP status
- **WHEN** the HTTP check runs
- **THEN** it names whoami with the failed status, and the cluster test fails as a fast-start failure
- Test: `TestE2EServiceLoopsReachEveryService` (self-test case `last-fast-start-http-fails`; red first)
