# deploy-test-runs Specification

## Purpose
Defines what a Deploy Testbed run executes, how a user narrows a manual run, what a push starts automatically, and which run counts as the one that closes a milestone, so new checks can be tried quickly without weakening the full verification before a release.

## Requirements

### Requirement: A manual run is full unless narrowed
A Deploy Testbed run started from the form with no option changed SHALL run every check group and every replay case. Each slow group (gate TLS, node failure, multi-port, warm zero, adversarial replay) SHALL have its own checkbox, on by default.

#### Scenario: Unchanged form
- **WHEN** a user starts Deploy Testbed without changing any input
- **THEN** the run log lists every check group as run and none as skipped, and the replay runs all cases
- Check: `deploy-run:full-default` (Deploy Testbed run recorded in the change's tasks)

#### Scenario: Gate TLS unticked
- **WHEN** a user unticks gate TLS
- **THEN** the gate TLS checks do not run, the log prints `skipped check groups: gate-tls`, and every other group runs
- Check: `deploy-run:skip-gate-tls`, `test/e2e/cluster_test_selftest.sh` (skip report)

### Requirement: The quick checks always run
Phase 69 inspection, API authorization, VIP and DNS, HTTP through the VIP, the cross-node path, backend churn and the final status and stability check SHALL run in every Deploy Testbed run, manual or push.

#### Scenario: Everything unticked
- **WHEN** a user unticks every checkbox
- **THEN** the quick checks and the stability check still run, and the log names the skipped groups
- Check: `deploy-run:all-unticked`

### Requirement: Replay cases can be selected by name
The replay SHALL run only the cases whose name matches the given pattern when one is given, and all cases otherwise. Identity setup and cleanup SHALL run either way, and a pattern that matches no case SHALL fail the run instead of passing with nothing tested.

#### Scenario: One family of cases
- **WHEN** a run is started with `adversarial_cases = scale-*`
- **THEN** only `scale-undeclared-service` and `scale-upper-bound` run, and the result line counts only them
- Check: `deploy-run:replay-pattern`, `test/e2e/adversarial/run_selftest.sh`

#### Scenario: Pattern matches nothing
- **WHEN** the pattern matches no case name
- **THEN** the replay exits non-zero naming the pattern
- Check: `test/e2e/adversarial/run_selftest.sh`

### Requirement: A code push starts a fast run on the E2E testbed
A code push to `master` or a milestone branch (not docs-only, not a tag) SHALL start an E2E run (`e2e.yml`), with the
workload whoami, on the bridged-LAN cluster of testbed-100.77, and SHALL NOT start a Deploy Testbed run. Only the
newest pending push run SHALL run, and it SHALL never cancel a run started by hand.

#### Scenario: Next to the HA set
- **WHEN** a push run starts while the HA VM set runs on that host
- **THEN** it is skipped with a notice, and the HA set keeps running
- Check: `e2e-run:push-skips-next-to-ha`

#### Scenario: Code push
- **WHEN** a commit changing Go code is pushed to `master`
- **THEN** an E2E run starts on testbed-100.77 with workload whoami, and no Deploy Testbed run starts
- Check: `e2e-run:push-fast` (the first code push after the change; its run ID is recorded)
- Note: changed by direct user decision on 2026-11-30, without an OpenSpec change, because the CI layout is
  infrastructure. Until then the push run was a Deploy Testbed fast run on m4800.

#### Scenario: Docs-only push
- **WHEN** a push changes only files under `openspec/` and `design/`
- **THEN** no E2E and no Deploy Testbed run starts
- Check: `e2e-run:push-docs-only`

#### Scenario: Push while the HA set is up
- **GIVEN** the HA VM set (`cca-ha-lan-*`) is running on testbed-100.77
- **WHEN** a code push arrives
- **THEN** the push run logs "the HA VM set is running on this host (16 GB); push run skipped", ends successfully, and the HA VMs keep running
- Check: `e2e-run:push-skips-next-to-ha`

### Requirement: WordPress is a deploy workload
The deploy test SHALL be able to deploy WordPress (MariaDB, two WordPress instances sharing an uploads volume, two nginx with a configuration file, a gate) and SHALL check that the site answers through its service VIP and through the gate.

#### Scenario: WordPress deployed
- **WHEN** a run includes the workload `wordpress`
- **THEN** its five instances reach running and stay stable, and an HTTP request through the VIP and through the gate gets a WordPress page
- Check: `deploy-run:wordpress-manual` (first, by hand: failed on the `/run` bug, M232); passing is M232's closing check

### Requirement: A milestone closes on a full run
The Deploy Testbed run that closes a milestone SHALL be a full run: at least the default workloads (airflow, whoami, whoami-multiport, gate-tls), no check group skipped, and every replay case. A narrowed or push run SHALL NOT be recorded as that run.

#### Scenario: Fewer workloads than the default
- **WHEN** a manual run is started with workload `whoami` and every box ticked
- **THEN** its summary says `partial run`, because the gate TLS and multi-port checks had no workload to run against
- Check: `test/e2e/select_deploy_checks_selftest.sh`

#### Scenario: Run summary says whether it was full
- **WHEN** any Deploy Testbed run finishes
- **THEN** its job summary states `full run` or `partial run` and lists the skipped groups and the replay filter
- Check: `deploy-run:full-default`, `deploy-run:push-fast`

### Requirement: A TLS-refusal check judges the alert, not the exit code
A deploy check that expects a server to refuse a client certificate SHALL pass only when the TLS error names a
certificate alert (unknown CA, bad certificate, certificate required). The pass SHALL NOT depend on whether the
alert arrived while the client was sending or receiving. Every other outcome SHALL fail the check: a timeout,
connection refused, an unloadable key, a successful handshake, or a non-certificate alert.

#### Scenario: The refusal arrives during send or during receive
- **GIVEN** etcd refusing a gate certificate, once while the client is still sending data and once while it receives
  (the two timings that gave curl exit 55 and 56)
- **WHEN** T19 evaluates each probe
- **THEN** both count as refused, and T19 passes
- Check: the local harness `t19-alert-harness` (scratch, recorded in tasks.md); `deploy-run:gate-cert-not-client`
  in the full run

#### Scenario: Not a certificate refusal
- **GIVEN** a probe that times out, hits a closed port, uses a key that does not match its certificate, or completes
  the handshake
- **WHEN** T19 evaluates it
- **THEN** T19 fails, naming the probe's outcome
- Check: the local harness `t19-alert-harness`
