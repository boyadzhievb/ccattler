## ADDED Requirements

### Requirement: Airflow's test workers run representative DAG activity without out-of-memory kills
Under representative DAG activity at their declared concurrency, the Airflow workers in the test workload SHALL
complete every DAG run, and no worker task process SHALL be killed for exceeding the worker's memory limit. Both
workers SHALL be measured independently. Healthy worker containers alone SHALL NOT count as success. (M341.)

#### Scenario: The DAG-load check passes on the corrected workload
- **GIVEN** a cluster running the default workloads with the corrected `test/e2e/workloads/airflow.cca`, both
  workers healthy and every DAG paused
- **WHEN** the DAG-load check unpauses the representative DAGs and keeps the workers loaded for its load time
- **THEN** every triggered DAG run ends in state success, and the Airflow database holds no failed or
  upstream_failed task instance of those runs
- **AND** each worker container's cgroup `oom_kill` count does not increase during the check
- **AND** the check reports, for each worker separately: peak memory, peak working set (usage minus inactive file
  cache), the memory limit, average and peak CPU, and the share of CPU periods throttled
- Test: e2e check `airflow-dag-load` (`test/e2e/airflow_dag_load.sh`, run by hand) on cca-iso, and once on the deploy
  cluster after the closing run. Red first: recorded failing on the committed 1536Mi / concurrency 4 configuration
  on cca-iso.

#### Scenario: A task process is killed but its retry succeeds
- **GIVEN** a DAG-load check during which a worker's cgroup `oom_kill` count increases
- **WHEN** every DAG run still ends in success (Airflow retried the killed task)
- **THEN** the check fails and names the worker and its number of OOM kills. A retry does not hide a kill.
- Test: `test/e2e/airflow_dag_load_selftest.sh` (recorded `oom_kill` counters that increase while every run
  succeeds)

#### Scenario: A DAG run fails without any OOM kill
- **GIVEN** a DAG-load check during which no OOM kill happens
- **WHEN** one triggered DAG run ends in state failed
- **THEN** the check fails and names the DAG, the run and its failed task instances
- Test: `test/e2e/airflow_dag_load_selftest.sh` (a recorded failed run)

#### Scenario: The load does not reach the declared concurrency
- **GIVEN** a DAG-load check on workers declaring concurrency N
- **WHEN** Airflow's recorded task start and end times never show N task instances overlapping on a worker
- **THEN** the check reports the load as not valid for the declared concurrency and fails, rather than passing on a
  lighter load
- Test: `test/e2e/airflow_dag_load_selftest.sh` (recorded task times whose largest overlap per worker stays below
  N)

#### Scenario: The check leaves no workload behind
- **GIVEN** a DAG-load check that has finished, whether it passed or failed
- **WHEN** it cleans up
- **THEN** every DAG is paused again. No DAG run is running or queued, no task instance is queued, scheduled or
  running, Celery reports no active, reserved or scheduled task, and Redis holds no queued Celery message.
- **AND** the check fails if any of these remain after its cleanup wait
- Test: e2e check `airflow-dag-load`, its cleanup verification (exercised in every run above)

#### Scenario: A DAG in the representative set fails on its own
- **GIVEN** the candidate representative DAGs
- **WHEN** one of them, triggered alone on an idle worker, does not end in success
- **THEN** it is left out of the representative set, and the reason is recorded in tasks.md. The load is never
  judged on a DAG that fails without load.
- Test: e2e check `airflow-dag-load` in its single-run mode (one run per DAG), recorded before the sizing runs

### Requirement: The Airflow worker's memory limit covers its declared concurrency with measured headroom
The worker service in the test workload SHALL declare its Celery concurrency explicitly. Its memory limit SHALL be
at least 1.19 times the working set measured for that concurrency: the worker's measured baseline plus one measured
per-task amount for each concurrent task. The measured amounts are recorded testbed assumptions, never lowered to
make a configuration pass. (M341.)

#### Scenario: The concurrency is not declared
- **GIVEN** a test workload whose worker service runs the Airflow Celery worker
- **WHEN** it does not set `AIRFLOW__CELERY__WORKER_CONCURRENCY`
- **THEN** the memory test fails, naming the service and the missing setting
- Test: `TestE2EAirflowWorkerMemoryCoversDeclaredConcurrency`

#### Scenario: Concurrency is raised without memory
- **GIVEN** the worker's declared concurrency and memory limit, and the measured baseline and per-task amounts
- **WHEN** 1.19 × (baseline + concurrency × per-task) exceeds the memory limit
- **THEN** the memory test fails, naming the service, its concurrency, its limit and the required memory
- Test: `TestAirflowWorkerMemoryShortfallReportsRequiredMemory` (boundary: the exact required value passes, one MiB
  less fails)

#### Scenario: The committed configuration is reported short
- **GIVEN** the committed worker (`memory 1536Mi`, concurrency 4) and the measured amounts from the sizing runs
- **WHEN** the memory test runs
- **THEN** it fails (red-first evidence, recorded in tasks.md)
- Test: `TestE2EAirflowWorkerMemoryCoversDeclaredConcurrency` on the base workload

#### Scenario: The measured amounts are recorded as assumptions
- **GIVEN** the test's baseline and per-task constants
- **WHEN** they are read
- **THEN** their comments name the sizing runs on cca-iso that measured them (date, Airflow version, DAG set) and
  say that they are testbed budgeting assumptions, not guarantees
- Test: code review of the constants in `TestE2EAirflowWorkerMemoryCoversDeclaredConcurrency`'s file, checked
  against the sizing-run records in tasks.md

### Requirement: The default deploy workloads fit each node's memory, including during a rollout
For the expected placement of the default Deploy Testbed workloads by the production scheduler, the capacity guard
SHALL fail when an instance cannot be placed, in the steady state or at the peak of any one service's rollout, and
SHALL name the node memory that does not fit. Node memory is what the agent advertises after its system reserve.
(M341.)

#### Scenario: A rollout's extra instance does not fit any node's memory
- **GIVEN** the default workloads on the three deploy nodes (3142 MiB each), with a worker memory limit for which no
  node has room for the worker rollout's extra instance
- **WHEN** the capacity guard runs the worker rollout case
- **THEN** it fails, naming the unplaced instance, its memory request and each node's free memory after its placed
  instances
- Test: `TestNodeMemoryShortfallReportsFreeMemoryPerNode`, and `TestE2EDefaultWorkloadsFitNodeCPUAfterPlatformReserve`
  on the committed workloads (red first: the worker rollout's extra instance is not placed today)

#### Scenario: The corrected workers fit in the steady state and during their rollout
- **GIVEN** the corrected `test/e2e/workloads/airflow.cca`
- **WHEN** the capacity guard runs the steady-state case and the worker rollout case
- **THEN** every instance is placed, including the worker rollout's extra instance, and no node's memory requests
  exceed its advertised memory
- Test: `TestE2EDefaultWorkloadsFitNodeCPUAfterPlatformReserve` (steady state and `[rollout of "worker"]`)

#### Scenario: The change does not worsen another service's rollout
- **GIVEN** the corrected workers
- **WHEN** the capacity guard runs every service's rollout case
- **THEN** no rollout case reports a violation that it did not report on the committed workloads
- Test: `TestE2EDefaultWorkloadsFitNodeCPUAfterPlatformReserve`, its violation list compared with the base list
  recorded in tasks.md
