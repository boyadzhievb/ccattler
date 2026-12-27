# CI Graph (CI)

What is tested where, on which host, and when. The source of truth is `.github/workflows/*.yml`. Regenerate the
trigger table with a small script that reads each workflow's `on:` keys and `runs-on` (one was used on 2026-11-30).
Test levels, testbeds and check groups are explained in [TESTING.md](../TESTING.md). This file maps them to the CI.

## 1. Hosts

| Runner | Host | Labels | Clusters it builds | Notes |
|---|---|---|---|---|
| GitHub-hosted | ubuntu-latest | — | none | unit tests, scans, docs |
| `m4800` | m4800, 192.168.100.71, 31 GB | `deploy` | Deploy cluster: 3 vmherd VMs, 192.168.124.10/.20/.30 | manual Deploy Testbed runs only (the hourly health check moved to y510p, M312) |
| `y510p` | testbed-100.77, 16 GB, HDD | `e2e`, `ha` | LAN cluster `vm-lan` (192.168.100.50–52) **or** HA set `vm-ha-lan` (.53–.56), never both | push E2E runs; manual E2E, HA and upgrade runs; the hourly health check of the LAN cluster |

## 2. When each workflow runs

| Workflow | Push to master / `m*-*` | Pull request | Manual | Schedule / other | Runner |
|---|---|---|---|---|---|
| `test.yml` (`test` job: install pinned etcd v3.5.16, SHA-256 checked, `ETCD_BIN` exported, then `go test -race -short -count=1 -timeout=10m -tags etcd_integration ./...`, then without `-race` `TestSchedulerSnapshotReadSizeAtScale` alone (built `etcd_integration && !race`); `lint` job: `golangci-lint run` untagged and with `--build-tags etcd_integration`; M304) | yes | yes | — | — | GitHub |
| `auth-test.yml` (authentication tests) | yes | yes | yes | — | GitHub |
| `security-test.yml` (security tests) | yes | yes | yes | — | GitHub |
| `aws-emulator.yml` (cloud provider against an emulator) | yes | yes | yes | — | GitHub |
| `codeql.yml`, `trivy.yml` (code and image scanning) | yes | yes | — | — | GitHub |
| `install-test.yml` (install script) | yes | yes | — | release | GitHub |
| `pages.yml` (website) | yes | — | yes | — | GitHub |
| `release.yml` (release build and assets) | tag push | — | — | — | GitHub |
| `dependency-review.yml`, `pr-quality.yml`, `pr-security.yml` | — | yes | — | — | GitHub |
| **`e2e.yml`** (check on every push: `whoami,wordpress` on the LAN cluster since M312; manual choice menu includes `whoami,wordpress`) | **yes**, code changes only | — | yes | — | **y510p** |
| `e2e-extended.yml` | — | — | yes | — | y510p |
| `e2e-ha.yml` (HA checks on `vm-ha-lan`) | — | — | yes | — | y510p |
| `upgrade-test.yml` (`cluster_test.sh --upgrade`) | — | — | yes | — | y510p |
| **`deploy-testbed.yml`** (full or narrowed run: Airflow, whoami, multiport, gate-tls, replay) | **no** (since 2026-11-30) | — | **yes** | — | **m4800** |
| `health-check.yml` (LAN cluster health, `health_check.sh --env lan`; group `health-check-lan`; skips when every LAN VM is stopped; M312) | — | — | yes | hourly (`18 * * * *`) | y510p |

"Code changes only" means the push changes something outside `openspec/`, `design/`, `website/` and Markdown files.
Pushes of only those files start no cluster run.

## 3. The flow of a change

```
git push ──► GitHub-hosted: test, auth, security, aws-emulator, codeql, trivy, install, pages
        └──► y510p: e2e.yml check (whoami + wordpress, LAN cluster)

by hand ──► m4800: deploy-testbed.yml full run   ← the run that closes a milestone (job summary "full run")
        ──► y510p: e2e-ha.yml / upgrade-test.yml / e2e-extended.yml as needed

hourly ──► y510p: health-check.yml (LAN cluster, own group; skipped when every LAN VM is stopped)

tag push ─► GitHub-hosted: release.yml (assets), install-test (release)
```

## 4. What closes a milestone

- **One full Deploy Testbed run** (manual, job summary `full run`) on the milestone's commit. Push runs are for
  iterating only.
- **HA behaviour** is verified on the next E2E HA run, as it occurs (the user's rule: one dispatch per milestone).

## 5. Changes

- **2026-11-30 (user decision):** the push run moved from `deploy-testbed.yml` (m4800, fast profile) to `e2e.yml`
  (y510p), so m4800 serves only manual runs. The push-profile code in `test/e2e/select_deploy_checks.sh` and its
  self-test was removed.
- **2026-12-14 (user decision, M312):** the push default became `whoami,wordpress` (NFS volumes on y510p), and the
  hourly health check moved from m4800 (`deploy` runner) to y510p (`e2e` runner), checking the LAN cluster with
  `health_check.sh --env lan` in the concurrency group `health-check-lan` (never cancels an E2E run). It skips with
  success when every LAN VM is stopped (`test/e2e/health_check_vm_state.sh`).

## 6. Testbed script structure (M317)

Shared files sourced through each script's `SCRIPT_DIR`, so they load from any working directory:

| File | Holds | Sourced by |
|---|---|---|
| `test/e2e/node_ssh.sh` | `ssh_vm` (stdin from `/dev/null` on both the vmherd and bare-metal branches), `vm_has_active_agent` | `cluster_test.sh`, `health_check.sh` |
| `test/e2e/service_checks.sh` | `wait_for_ready_service_endpoints` (Step 5.6; `report_endpoint_wait_progress`, `fail_endpoint_readiness_timeout`), `check_vip_reachability_and_dns` (Step 5.7; `fail_vip_unreachable`), `check_http_through_vips` (Step 5.8), `check_endpoint_reachability` (Check 9), `VIP_RETRY_PAUSE_SECONDS`, `ENDPOINT_READY_DEADLINE_SECONDS`, `ENDPOINT_READY_POLL_SECONDS` | `cluster_test.sh`, `health_check.sh` |
| `test/e2e/airflow_startup_contention.sh` | by-hand M336 contention check, not sourced: `main` → `run_one_attempt` (`control_plane_cca rollout restart`, `find_new_instance`, `start_load_on_node`, `wait_for_start_outcome`, `stop_load_on_node`, `save_attempt_logs`, `measure_worker_boot_seconds` (log-only: `log_line_epoch`; offline `airflow_startup_contention_selftest.sh`, run in CI by `TestE2EAirflowContentionBootMeasurementReadsTheLog` in `integration/airflow_contention_selftest_test.go`), `idle_percent_between`, `judge_attempt`); trap `stop_all_load` on EXIT, `on_interrupt` on INT/TERM; sources `node_ssh.sh`, `local_admin_access.sh`; reads `/api/status` | run by hand on the deploy cluster |
| `test/e2e/airflow_dag_load.sh` | by-hand M341 DAG-load check, not sourced: `main` → `discover_workers`, `record_workers`, `start_monitors` (`start_node_sampler`, `monitor_host_cpu`), `run_load` (`run_single` or `run_timed_load` → `record_load_failure`; `run_cleanup`), `stop_background_monitors`, `fetch_node_samples`, `read_task_times`, `judge_dag_load`; traps `emergency_cleanup` on EXIT, `on_interrupt` on INT/TERM; sources `node_ssh.sh`, `local_admin_access.sh`; reads `/api/status`. Offline self-test `airflow_dag_load_selftest.sh`, run in CI by `TestE2EAirflowDagLoadJudgementReadsTheEvidence` (`integration/airflow_contention_selftest_test.go`) | run by hand on a test cluster |
| `test/e2e/volume_recreation_checks.sh` | M316/M336 `run_volume_recreation_check` (Step 5.19; stateful redis keeps `redis-0`): `volume_check_runtime_identity` (containerd `CreatedAt`\|task PID), `volume_check_wait_for_recreation`, pure `volume_check_recreation_failure_reason`; self-test `volume_recreation_checks_selftest.sh`, run in CI by `TestE2EVolumeRecreationDecisionLogic` | `cluster_test.sh` |
| `test/e2e/network_start_checks.sh` | M372 `run_network_start_check` (Step 5.11c, `node-failure` group): `network_start_check_body` (in a subshell; `network_start_check_holder`, `network_start_check_remote_backend`, `network_start_check_address`, `network_start_check_answers` → `network_start_check_first_answers` (15 s from the restart; on a miss `network_start_check_fail_unanswered` → `network_start_check_instance_runs`), `network_start_check_answers_while_held` (`network_start_check_init_runs`, pure `network_start_check_second_failure_reason`); both use `network_start_check_ask` → `network_start_check_names_ip` and pure `network_start_check_missing_answer`), then `network_start_check_remove` on every way out; self-test `network_start_checks_selftest.sh`, run in CI by `TestE2ENetworkStartJudgementReadsTheEvidence` | `cluster_test.sh` |
| `test/e2e/service_loops_selftest.sh` | five cases with fake `vmherd` and `ssh` that read all stdin; run in CI by `TestE2EServiceLoopsReachEveryService` (`integration/service_loops_selftest_test.go`, which holds the shared `runShellSelfTest`) | the Go test |

Call order: `cluster_test.sh` fetches the status (`fetch_cluster_status`), then calls the two cluster-test functions with
the status JSON; `health_check.sh` calls `check_endpoint_reachability "$STATUS_JSON"` under its Check 9 heading. Every
remote call in them goes through `ssh_vm`. No store keys are involved. `integration/startup_window_application_test.go` (M336) guards the workloads' application startup timeout (`startupWindowViolations`) and shares `globTestWorkloadFiles` / `parseTestWorkloadFile` with `endpoint_ready_deadline_test.go`. `integration/node_cpu_budget_test.go` (M336 D5, test-only) guards each deploy node's CPU: `TestE2EDefaultWorkloadsFitNodeCPUAfterPlatformReserve` → `expectedPlacementViolations` (`compileDefaultWorkloads` over `DEFAULT_WORKLOADS` of `select_deploy_checks.sh`; `placeWithProductionScheduler` runs `scheduler.Reconcile` per service in apply order; `rolloutSurgeInstanceCount` calls `types.ResolveRolloutPacing`; `nodeCPUBudgetViolations` per node, then cluster-wide). `integration/airflow_stateful_databases_test.go` checks metadata-db/redis stateful (ordinal IDs via `InstanceController`, volumes via `StatefulVolumeController`, surge 0). Reserves ctrl 600m / worker 200m are measured testbed assumptions.
