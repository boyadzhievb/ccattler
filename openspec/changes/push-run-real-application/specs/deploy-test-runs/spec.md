## MODIFIED Requirements

### Requirement: WordPress is a deploy workload
The deploy test SHALL be able to deploy WordPress (MariaDB, two WordPress instances sharing an uploads volume, two nginx with a configuration file, a gate) and SHALL check that the site answers through its service VIP and through the gate. The checks SHALL send their requests from a node that runs an agent, so they also pass on a cluster whose control node runs none. (M312.)

#### Scenario: WordPress deployed
- **WHEN** a run includes the workload `wordpress`
- **THEN** its five instances reach running and stay stable, and an HTTP request through the VIP and through the gate gets a WordPress page
- Check: `deploy-run:wordpress-manual` (first, by hand: failed on the `/run` bug, M232); passing is M232's closing check

#### Scenario: WordPress on the push cluster
- **GIVEN** the bridged-LAN cluster, whose control node runs no agent and whose volumes are node-local
- **WHEN** an E2E run is started by hand with the choice `whoami,wordpress`
- **THEN** the five WordPress instances reach running, both WordPress instances run on the home node of
  `wordpress-content`, and requests sent from a node with an agent get a WordPress page through the VIP and through
  the gate
- Check: `e2e-run:wordpress-lan-measured` (its run ID, total time and time per stage are recorded); the choice is
  offered: `TestE2EWorkflowOffersWordPressChoice` (red first: the menu has no WordPress choice)

### Requirement: A code push starts an E2E run that always runs the cluster test
A code push to `master` or a milestone branch (not docs-only, not a tag) SHALL start an E2E run (`e2e.yml`), with the
workloads whoami and wordpress, on the bridged-LAN cluster of testbed-100.77, and SHALL NOT start a Deploy Testbed
run. Only the newest pending push run SHALL run, and it SHALL never cancel a run started by hand. Every E2E run SHALL
run the cluster test; a run that cannot SHALL fail, never report success. (M292, M312.)

#### Scenario: Code push
- **WHEN** a commit changing Go code is pushed to `master`
- **THEN** an E2E run starts on testbed-100.77 with workloads whoami and wordpress, runs the cluster test, and no
  Deploy Testbed run starts
- Check: `e2e-run:push-wordpress` (the first code push after M312 changes the default; its run ID, duration and the
  checked WordPress step are recorded). Before M312: `e2e-run:push-fast`

#### Scenario: The push default includes WordPress
- **GIVEN** the E2E workflow as committed
- **WHEN** the workload a push run uses is read
- **THEN** it names both whoami and wordpress
- Test: `TestE2EWorkflowPushDefaultIncludesWordPress` (red first: the push default is whoami alone)

#### Scenario: Docs-only push
- **WHEN** a push changes only files under `openspec/` and `design/`
- **THEN** no E2E and no Deploy Testbed run starts
- Check: `e2e-run:push-docs-only`

#### Scenario: The cluster test cannot be skipped
- **GIVEN** the E2E workflow as committed
- **WHEN** its steps are read
- **THEN** the cluster-test step has no condition and no earlier step can end the job with success
- Test: `TestE2EWorkflowAlwaysRunsClusterTest` (red first: the step is conditional today)

## ADDED Requirements

### Requirement: The push cluster is health-checked hourly
An hourly health check SHALL check the bridged-LAN cluster of testbed-100.77 on that host's `e2e` runner, and SHALL
NOT check the m4800 deploy cluster. It SHALL fail when the cluster is unhealthy. It SHALL run in a concurrency group of
its own: at most one check waits, and a check never cancels or replaces an E2E run. (M312, user decision 2026-12-14.)

#### Scenario: Healthy push cluster
- **GIVEN** all LAN VMs are running after an E2E run
- **WHEN** the scheduled check runs
- **THEN** it runs on the `e2e` runner, checks the LAN VMs, and succeeds
- Check: `health-check:lan-scheduled` (the run ID of one scheduled check is recorded)

#### Scenario: A worker's agent is down
- **GIVEN** all LAN VMs are running and the agent on one worker is stopped
- **WHEN** the check runs
- **THEN** it fails and names that worker
- Check: `health-check:lan-agent-down` (one hand run on testbed-100.77; the agent is started again afterwards)

#### Scenario: The check runs on the push cluster's runner in its own group
- **GIVEN** the health-check and E2E workflows as committed
- **WHEN** they are read
- **THEN** every health-check job runs on the `e2e` runner and none on the `deploy` runner, and the health check's
  concurrency group is none of the E2E groups and does not cancel a run in progress
- Test: `TestHealthCheckRunsOnPushClusterRunner` (red first: the job runs on `deploy` and has no group)

### Requirement: A health check skips only when every LAN VM is stopped
When every LAN VM is stopped, the health check SHALL end successfully without checking the cluster, and its job
summary SHALL say that it was skipped because all LAN VMs are stopped. When only some LAN VMs are stopped, or no LAN VM
is defined, the check SHALL fail. (M312, user decision 2026-12-14.)

#### Scenario: All LAN VMs stopped
- **GIVEN** every LAN VM is stopped
- **WHEN** the check runs
- **THEN** it ends successfully and the job summary says it was skipped because all LAN VMs are stopped
- Check: `health-check:lan-state-harness` (sample VM listings, run without a cluster; results recorded in tasks.md)

#### Scenario: Some LAN VMs stopped
- **GIVEN** one LAN VM is stopped and the others run
- **WHEN** the check runs
- **THEN** it fails and names the stopped VM
- Check: `health-check:lan-state-harness`

#### Scenario: No LAN VM defined
- **GIVEN** the VM listing for the LAN set is empty
- **WHEN** the check runs
- **THEN** it fails; it does not report a skip
- Check: `health-check:lan-state-harness`
