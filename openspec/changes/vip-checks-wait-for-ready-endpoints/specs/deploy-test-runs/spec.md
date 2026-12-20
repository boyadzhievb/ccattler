# Spec Delta

## ADDED Requirements

### Requirement: The VIP checks start only once every tested service has a ready endpoint
The cluster test SHALL start no VIP probe until every service with an exposed port has a VIP and at least one
endpoint on its VIP port in the cluster status, unless its desired count is 0 (scaled to zero). It SHALL read
readiness only from the cluster status' endpoints, poll at a fixed interval up to a bounded deadline, log each
service once ready, and use no fixed sleep. (M335.)

#### Scenario: One service's endpoint appears late
- **GIVEN** three services with a VIP, where the third service has no endpoint in the first two status polls and has
  an endpoint on its VIP port from the third poll on
- **WHEN** the VIP check step runs
- **THEN** no VIP probe is made before the poll that shows the third service's endpoint
- **AND** after that poll every service's VIP is probed from every node with an active agent, and the step passes
- Test: `TestE2EServiceLoopsReachEveryService` (self-test case `endpoint-delayed`; red first: on the base the VIP
  probes start at the first poll)

#### Scenario: An endpoint on another port does not count
- **GIVEN** a service whose only endpoint is on a port other than its VIP port
- **WHEN** the readiness wait polls the status
- **THEN** the service is not reported ready
- Test: `TestE2EServiceLoopsReachEveryService` (self-test case `endpoint-wrong-port`; red first)

#### Scenario: A service without a VIP yet is waited for
- **GIVEN** three services with an exposed port, the third of which has no VIP entry in the first poll and has a VIP
  and an endpoint on its VIP port from the second poll on
- **WHEN** the VIP check step runs
- **THEN** no VIP probe is made before the second poll, and afterwards all three services' VIPs are probed
- Test: `TestE2EServiceLoopsReachEveryService` (self-test case `vip-allocated-late`; red first: on the base the third
  service is never probed)

#### Scenario: A service scaled to zero is not waited for
- **GIVEN** a service with a VIP, a desired count of exactly 0 and no endpoint, and two other services with ready
  endpoints
- **WHEN** the VIP check step runs
- **THEN** the output says endpoint waiting was skipped for that service because its desired count is 0, and does not
  report it as ready
- **AND** the VIP checks start without waiting, and that service's VIP is still probed from every node with an active
  agent, with the existing pass/fail rule
- Test: `TestE2EServiceLoopsReachEveryService` (self-test case `scaled-to-zero-not-awaited`; red first)

#### Scenario: Airflow's webserver is waited for in the closing run
- **GIVEN** M335's closing full Deploy Testbed run with the default workloads, Airflow among them
- **WHEN** the cluster test reaches the VIP step
- **THEN** its log shows every service, `webserver` included, reported ready before the first VIP line
- **AND** every service's VIP is reachable from every node with an active agent
- Check: `deploy-run:vip-after-ready-endpoints` (run ID, the readiness lines and the VIP lines, recorded in tasks.md)

### Requirement: A readiness timeout is a distinct, explicit failure
When the deadline passes with a tested service still lacking a ready endpoint, the cluster test SHALL fail with a
non-zero exit status, name every such service as never having a ready endpoint, print its desired and running
counts and its instances' state and probe results, and probe no VIP. (M335.)

#### Scenario: The last service's endpoint never becomes ready
- **GIVEN** three services, the third of which has a desired count of 1, no running instance and never an endpoint,
  and a short deadline
- **WHEN** the VIP check step runs
- **THEN** the step exits non-zero and names the third service as having no ready endpoint by the deadline
- **AND** its output carries the third service's counts and instance probe results
- **AND** no VIP probe is made, and no message says a VIP is unreachable
- Test: `TestE2EServiceLoopsReachEveryService` (self-test case `endpoint-never-ready`; red first: on the base the
  step probes the VIPs and blames missing DNAT rules)

### Requirement: A VIP unreachable after its endpoint is ready is a distinct, explicit failure
When every tested service has a ready endpoint and a service's VIP stays unreachable from a node with an active agent
after the existing retries, the cluster test SHALL fail with a non-zero exit status and name each such service and
node, saying that the service's endpoint was ready. (M335.)

#### Scenario: The last VIP is unreachable after readiness
- **GIVEN** three services, all with ready endpoints, the third service's VIP unreachable from one node
- **WHEN** the VIP check step runs
- **THEN** the step exits non-zero and names the third service and that node, saying its endpoint was ready
- **AND** the output has no readiness-timeout message
- Test: `TestE2EServiceLoopsReachEveryService` (self-test case `vip-unreachable-after-ready`; red first: on the
  base the failure message names no service and blames missing DNAT rules)

### Requirement: The readiness deadline covers every test workload's probe budget
The readiness deadline SHALL be at least the worst case, over every service in the test workloads, of the time its
probes allow before it can first pass readiness. That time is the larger of its startup budget (initial delay plus
period times failure threshold) and its readiness initial delay, plus one readiness period. (M335.)

#### Scenario: A workload's probe budget exceeds the deadline
- **GIVEN** the test workload configurations and the readiness deadline
- **WHEN** the budget test computes each service's worst-case time to readiness from its probes
- **THEN** the test fails, naming the service and its budget, if any budget exceeds the deadline
- **AND** it passes with Airflow's webserver (startup 60 s + 60 × 10 s, readiness period 10 s) within the deadline
- Test: `TestE2EEndpointReadyDeadlineCoversWorkloadProbes` (red first: the deadline does not exist on the base)
