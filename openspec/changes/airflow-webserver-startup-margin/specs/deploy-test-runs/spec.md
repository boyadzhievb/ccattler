## ADDED Requirements

### Requirement: Airflow's test webserver starts within its own startup timeout under CPU contention
Under CPU contention at least as heavy as in run 50639280033 (ctrl VM idle 25% or less), the Airflow webserver in the
test workload SHALL boot its Gunicorn workers within half of its declared master timeout, every time, without
exiting. Its readiness endpoint SHALL then appear. The margin SHALL come from its CPU allocation, not from a longer
timeout alone. (M336.)

#### Scenario: Contended starts stay within half the master timeout
- **GIVEN** the deploy cluster running the default workloads with the workload's webserver configuration
- **WHEN** the contention check restarts the webserver three times, each time with a CPU load on the node that
  receives the new instance, keeping that node's idle CPU at 25% or less during the start
- **THEN** for each start the time from the Gunicorn master's process start to its last worker booting is at most
  half of the master timeout declared in the workload
- **AND** the new instance never exits (its restart count stays 0) and its endpoint appears on the webserver's VIP
  port
- **AND** the check reports the measured times, the node's idle CPU during each start and the declared timeout
- Test: e2e check `airflow-startup-contention` (`test/e2e/airflow_startup_contention.sh`, run by hand). Red first:
  recorded failing against the 500m configuration of commit 4a86c74c.

#### Scenario: The contention load is not heavy enough
- **GIVEN** a contention check run
- **WHEN** the node's average idle CPU during a start is above 25%
- **THEN** that start is reported as not valid for the margin, and the check fails rather than passing on a lighter
  load
- Test: e2e check `airflow-startup-contention`, its load verification (exercised in the same runs as above)

#### Scenario: A timeout raised without CPU does not pass
- **GIVEN** a candidate configuration that raises the master timeout but keeps `cpu 500m`
- **WHEN** it is evaluated for M336
- **THEN** it is rejected unless its contended start, measured against the 120 s default, is also within the margin
- Test: the candidate measurements recorded in tasks.md for each configuration evaluated (contention check output)

#### Scenario: The closing run sees the webserver ready
- **GIVEN** a full Deploy Testbed run on the fixed workload
- **WHEN** M335's readiness wait polls the cluster status
- **THEN** the webserver's endpoint is ready before the 720 s deadline and the VIP checks pass from every node
- Test: e2e check Step 5.6 readiness wait of the full Deploy Testbed closing run

### Requirement: The workload startup budget accounts for the application's own startup timeout
For every test-workload service with an application-level startup timeout, the workload SHALL declare that timeout
explicitly. The service's startup-probe window SHALL hold two full application start attempts, so one timed-out start
gets one restart before the probe fails the instance. The probes that result SHALL still fit M335's readiness
deadline. (M336.)

#### Scenario: The application timeout is not declared
- **GIVEN** a test workload whose service runs the Airflow webserver
- **WHEN** it does not set `AIRFLOW__WEBSERVER__WEB_SERVER_MASTER_TIMEOUT`
- **THEN** the budget test fails, naming the service and the missing setting
- Test: `TestE2EWorkloadStartupWindowHoldsApplicationAttempts` (red first: the base workload does not declare it)

#### Scenario: Two attempts do not fit the startup window
- **GIVEN** a service whose declared application timeout, pre-start allowance and first crash-loop back-off, taken
  twice, exceed its startup-probe window after the initial delay
- **WHEN** the budget test runs
- **THEN** it fails, naming the service, the two-attempt time and the window
- Test: `TestStartupWindowViolationsFlagOversizedApplicationTimeout`

#### Scenario: Application timeouts up to 215 s fit the deadline, above 215 s are rejected
- **GIVEN** the webserver's probe configuration: startup initial delay 60 s and period 10 s, readiness initial delay
  30 s and period 10 s, with the startup failure threshold set to the smallest value whose window holds two attempts
- **WHEN** both budget tests run, using the conservative calculation: pre-start allowance 90 s, first back-off 10 s,
  and two full attempts
- **THEN** application startup timeouts up to and including 215 seconds fit the 720-second deadline. At 215 s the
  two attempts take 620 s, the threshold is 62, and the budget is 720 s. Values above 215 seconds exceed the deadline
  and are rejected. At 216 s the attempts take 622 s, the threshold is 63, and the budget is 730 s.
- The conservative calculation decides acceptance for every workload configuration, never a tighter estimate (user
  decisions 2026-12-20; the 90 s allowance replaces 60 s after a measured 71 s pre-start).
- Test: `TestStartupWindowViolationsFlagOversizedApplicationTimeout` (boundary cases 215 s and 216 s) together with
  `TestE2EEndpointReadyDeadlineCoversWorkloadProbes`

#### Scenario: The fixed workload fits
- **GIVEN** the fixed `test/e2e/workloads/airflow.cca`
- **WHEN** the budget tests run over every workload file
- **THEN** both pass, and the webserver's probe budget is still 700 s
- Test: `TestE2EWorkloadStartupWindowHoldsApplicationAttempts`, `TestE2EEndpointReadyDeadlineCoversWorkloadProbes`

### Requirement: The default deploy workloads fit each node's CPU after the platform reserve

For the complete expected placement of the default Deploy Testbed workloads, a test guard SHALL fail when any node's
workload CPU requests plus its platform CPU reserve exceed its CPU capacity. A cluster-wide total check SHALL
supplement it. The reserves (control plane 600m, workers 200m, of 2000m each) are measured testbed assumptions and
SHALL NOT be lowered to make a configuration pass.

#### Scenario: The reserves are recorded as assumptions
- **GIVEN** the guard's reserve constants
- **WHEN** they are read
- **THEN** their comments say they were measured on the deploy VMs on 2026-12-20 and are testbed budgeting
  assumptions, not guarantees about CCattler's platform CPU use (user decision 2026-12-20)
- Test: code review of the constants in `TestE2EDefaultWorkloadsFitNodeCPUAfterPlatformReserve`'s file

#### Scenario: A node's expected workloads exceed its budget
- **GIVEN** the default workloads with the webserver at 1000m and the expected placement puts 1800m on the control
  plane
- **WHEN** the capacity guard runs
- **THEN** it fails, naming the node, its workload requests, its reserve, its capacity and the services placed there
- Test: `TestE2EDefaultWorkloadsFitNodeCPUAfterPlatformReserve`, red first against the configuration this change
  first sets

#### Scenario: The cluster total fits but one node does not
- **GIVEN** a placement whose cluster-wide total is within capacity and one node over its budget
- **WHEN** the capacity guard runs
- **THEN** it fails on the per-node check
- Test: `TestNodeCPUBudgetViolationsReportOvercommittedNode`

#### Scenario: The cluster total does not fit
- **GIVEN** workload requests plus reserves above the cluster's total CPU
- **WHEN** the capacity guard runs
- **THEN** it fails on the cluster-wide check as well
- Test: `TestNodeCPUBudgetViolationsReportOvercommittedNode`

#### Scenario: The corrected configuration fits
- **GIVEN** the corrected default workloads
- **WHEN** the capacity guard runs
- **THEN** every node's workloads plus its reserve fit its capacity, and so does the cluster total
- Test: `TestE2EDefaultWorkloadsFitNodeCPUAfterPlatformReserve`
