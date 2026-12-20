# Proposal

Milestone **M317 — SSH Calls Inside Test Loops Skip Services** (testbed bug, milestones.md Phase 317). Scope set by
the user on 2026-12-16; position in the queue: directly after M316, M320, M326, M330 and M329 (all released).

## Why

Three test loops read their service list from stdin and call `ssh_vm` inside the loop. Neither `vmherd ssh` nor
bare-metal `ssh` is kept from reading stdin, so the first SSH call swallows the rest of the list and the loop ends
after one service. The checks still report success:

- Check 9 of the health check (endpoint reachability) tested only `mariadb` in scheduled run 49542785645.
- Push E2E run 49366563976 checked the VIP of `mariadb` only, and its HTTP check reported "verified (1 services)".
- M312's closing Deploy Testbed run 49369796679 checked the VIP of `metadata-db` only, yet logged "All service DNS
  names resolve correctly from all nodes".

Since then, every full run's VIP, DNS and HTTP parts have been incomplete evidence. A check that skips services while
reporting a pass is worse than no check, and every milestone closes on these runs.

## What Changes

- **The SSH helper never reads the caller's stdin.** `ssh_vm` closes stdin for the SSH call, for both `vmherd ssh`
  and bare-metal `ssh`. Today it has two copies (cluster_test.sh:363, health_check.sh:120). They become one sourced
  helper used by both scripts, so the rule lives in one place and every current and future loop is covered.
- **The three loops become callable on their own.** They move into sourced check files with unchanged messages and
  pass/fail rules: Check 9 (health_check.sh:418), VIP reachability and DNS (cluster_test.sh:1217), and HTTP through
  the VIPs (cluster_test.sh:1298). This follows the existing `wordpress_checks.sh` / `gate_tls_checks.sh` pattern.
  Without the move, no test can call them.
- **A self-test runs every loop against a three-service status.** Fake `vmherd` and `ssh` commands read their stdin,
  just as the real ones do, and record each call. The self-test then asserts that every service is reached in both
  modes, and that a failure on the last service is reported. A Go test in `integration/` runs it, so CI's Test
  workflow runs it on every push.
- **Unchanged:** the per-service checks (commands, retries, timeouts), what counts as a hard or soft failure, and the
  messages. A skipped check never counts as a pass.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `deploy-test-runs`: a new requirement that the testbed's per-service checks reach every service in the cluster
  status, and fail visibly when one is unreachable, in the cluster test and the health check, on VMs and on bare
  metal.

## Out of scope

- The other SSH helpers (`ssh_node` in baremetal_ha_test.sh, `ssh_ctrl` in placement_test.sh and warmzero_test.sh,
  `ssh_vm` in vm-ha/ha_test.sh and deploy/ansible/deploy-dags.sh). An audit of every `while … read` loop in
  `test/e2e/`, its workloads and `deploy/ansible/` found no other loop that calls an SSH helper on the loop's stdin.
- Running the other existing self-tests (`check_groups_selftest.sh`, `select_deploy_checks_selftest.sh`, the
  adversarial one) in CI.
- Re-judging the closing runs of earlier milestones. Their incomplete VIP, DNS and HTTP evidence is recorded in Phase
  317, and the corrected checks first run in this milestone's own runs.
- Any product change. If a service that the old loops never reached turns out to be unreachable, that is classified
  by the CLAUDE.md rule (design.md, failure cases), not fixed here.

Not architectural: no comparison with Kubernetes, Vault, Consul or AWS applies.

## How it is proven done

- **Self-test** (`test/e2e/service_loops_selftest.sh`, run by `TestE2EServiceLoopsReachEveryService`):
  - It fails on the commit that only moves the loops (stdin still open), and passes after the fix.
  - It covers both `vmherd` and bare-metal modes, all three loops, and failure reporting for the last service.
- **Real runs:**
  - The push E2E run on the fix shows the VIP and DNS lines and the HTTP lines for every service in the status.
  - A health-check run (scheduled or dispatched) shows Check 9 reaching every service.
  - The closing full Deploy Testbed run shows the VIP and DNS lines and the HTTP lines for every service of its
    workloads.
- Lint (`shellcheck` on the changed scripts, `gofmt`, `golangci-lint`), `go test ./...`, the CLAUDE.md reviews
  (`code-reviewer` correctness plus patterns; no `security-audit`: no auth, secrets, enrollment or network-facing
  change).
