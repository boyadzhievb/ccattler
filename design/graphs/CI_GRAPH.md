# CI Graph (CI)

What is tested where, on which host, and when. The source of truth is `.github/workflows/*.yml`. Regenerate the
trigger table with a small script that reads each workflow's `on:` keys and `runs-on` (one was used on 2026-11-30).
Test levels, testbeds and check groups are explained in [TESTING.md](../TESTING.md). This file maps them to the CI.

## 1. Hosts

| Runner | Host | Labels | Clusters it builds | Notes |
|---|---|---|---|---|
| GitHub-hosted | ubuntu-latest | — | none | unit tests, scans, docs |
| `m4800` | m4800, 192.168.100.71, 31 GB | `deploy` | Deploy cluster: 3 vmherd VMs, 192.168.124.10/.20/.30 | manual Deploy Testbed runs only, plus the hourly health check |
| `y510p` | testbed-100.77, 16 GB, HDD | `e2e`, `ha` | LAN cluster `vm-lan` (192.168.100.50–52) **or** HA set `vm-ha-lan` (.53–.56), never both | push E2E runs; manual E2E, HA and upgrade runs |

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
| **`e2e.yml`** (fast check: whoami on the LAN cluster; manual choice `whoami,wordpress`, M312) | **yes**, code changes only | — | yes | — | **y510p** |
| `e2e-extended.yml` | — | — | yes | — | y510p |
| `e2e-ha.yml` (HA checks on `vm-ha-lan`) | — | — | yes | — | y510p |
| `upgrade-test.yml` (`cluster_test.sh --upgrade`) | — | — | yes | — | y510p |
| **`deploy-testbed.yml`** (full or narrowed run: Airflow, whoami, multiport, gate-tls, replay) | **no** (since 2026-11-30) | — | **yes** | — | **m4800** |
| `health-check.yml` (deploy cluster health) | — | — | yes | hourly (`18 * * * *`) | m4800 |

"Code changes only" means the push changes something outside `openspec/`, `design/`, `website/` and Markdown files.
Pushes of only those files start no cluster run.

## 3. The flow of a change

```
git push ──► GitHub-hosted: test, auth, security, aws-emulator, codeql, trivy, install, pages
        └──► y510p: e2e.yml fast check (whoami, LAN cluster)

by hand ──► m4800: deploy-testbed.yml full run   ← the run that closes a milestone (job summary "full run")
        ──► y510p: e2e-ha.yml / upgrade-test.yml / e2e-extended.yml as needed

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
