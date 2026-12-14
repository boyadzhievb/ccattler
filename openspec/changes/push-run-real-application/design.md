# Design

## Context

See proposal.md (Why). Facts found during discovery (2026-12-14) that shape the approach:

- **Registry:** `192.168.100.77:5000` (`test/e2e/e2e-lan.ccv`) holds `nginx:1.27` and whoami, not `mariadb:11` or
  `wordpress:6-apache`. Nothing in the repo seeds it: `scripts/setup-deploy-host.sh` seeds only m4800's registry.
- **The WordPress checks send from the control node.** `wordpress_answer` (`test/e2e/wordpress_checks.sh`) runs its
  curl with `ssh_vm "$CTRL_NODE"`. On the LAN cluster the control node runs no agent
  (`deploy/ansible/lan-e2e-inventory.ini`: `[workers]` holds only the two workers), so it has no VIP data plane and
  the VIP request cannot answer. The gate request reaches a worker's IP directly, so only the VIP request is
  affected. `run_wordpress_checks` already finds an agent node for the gate. The whoami check does the same
  (`test/e2e/cluster_test.sh`, the `WHOAMI_CHECK_NODE` loop).
- **Storage is node-local on the LAN cluster.** Both WordPress instances mount the exclusive volume
  `wordpress-content`, so [Flow 26](../../../design/runtime-invariant-flows.md#flow-26-node-local-volume-home-node)
  pins both to the volume's home node. The push run already depends on this: whoami's two instances share one volume,
  and run 49288604506 ended with both on worker-2. This change uses Flow 26 and does not alter it.
- **Every LAN run starts cold.** `cluster_test.sh` wipes etcd, containers, images and volume directories before each
  run, so every push pulls both WordPress images again and initialises MariaDB again.
- **`health_check.sh` assumes the deploy layout:**
  - its VM set is fixed to `test/e2e/vm-deploy`;
  - Check 4 expects as many alive nodes as VMs, and Check 8 warns for every VM without an active agent;
  - Check 9 sends its VIP requests from the control node.
- **`vmherd status` lists every VM of a set with NAME, IMAGE, IP and STATE.** The IP column is always filled (the IPs
  are static), and STATE may be two words (`not created`, seen on m4800 2026-12-14).
- **Runners:**
  - `e2e.yml` runs on `[self-hosted, e2e]` (y510p), in the groups `baremetal-e2e-push` (push, cancels the pending run)
    and `baremetal-e2e` (by hand).
  - `health-check.yml` runs on `[self-hosted, deploy]` (m4800) and has no concurrency group.

No product code, no store key and no controller is involved. The store-key and change-budget rules of
openspec/config.yaml therefore have nothing to apply to.

## Goals / Non-Goals

**Goals:**
- Every push deploys and checks one real multi-tier application on the push cluster.
- The user can judge the cost from one measured run before every push pays it.
- The hourly check watches the cluster that the push runs leave up, and its skip-or-fail rule is shown without a
  cluster.

**Non-Goals:**
- Making LAN runs warm (keeping images or the database between runs). The wipe is what makes a push run trustworthy.
- Changing the WordPress workload. Its two WordPress instances stay; the `instances 1` advice in its comment
  remains for clusters that cannot place both on the home node.
- Changing `health_check.sh` checks other than those that assume the deploy layout.

## Decisions

### D1: Keep local storage on the LAN cluster (user decision 2026-12-14, option A)

Both WordPress instances run on the home node of `wordpress-content`. y510p gets no new service.

Alternative: **NFS on y510p** (option B). It needs `nfs-kernel-server`, an export to .50–.52 and the NFS variables in
the LAN inventory. Rejected: it adds a host service and leaves no cluster running node-local volumes.

If the measured run shows that the two WordPress instances do not converge on the home node, the work stops and the
storage question goes back to the user (see Failure cases). It does not switch to NFS on its own.

### D2: Health-check y510p only (user decision 2026-12-14, option A)

The hourly job moves to the `e2e` runner and checks the LAN cluster. The `deploy` runner gets no hourly job.

Alternative: **both clusters, one job each** (option B). Rejected: the m4800 check gives little signal today (6 of 26
December runs succeeded, runs waited hours in the queue, one failed 25 s after the host booted). Every manual Deploy
Testbed run checks that cluster anyway. `health_check.sh` keeps the deploy layout as its default, so a hand run on
m4800 still works.

### D3: The registry is seeded by hand and documented

The user runs on y510p, for each of `mariadb:11` and `wordpress:6-apache`: pull from Docker Hub, tag as
`127.0.0.1:5000/<name>:<tag>`, push. The main session checks the result from here with `/v2/_catalog` and
`/v2/<name>/tags/list`, and design/TESTING.md (E2E cluster section) records each command with its output. This
follows the manual-first rule for host setup.

Alternative: **a seeding script like `scripts/setup-deploy-host.sh`**. Deferred: the milestone asks for manual
steps first. A script can follow once the steps are known.

### D4: The WordPress checks send every request from one agent node

`run_wordpress_checks` finds the first node with an active agent (its existing loop), before the VIP check instead
of after it. `wordpress_answer` takes that node as the sender for both the VIP request and the gate request. No agent
node means the check fails with its existing message. The sender changes from the control node to an agent node
everywhere. On the deploy cluster the control node runs an agent, so the closing Deploy Testbed run (with
`wordpress`) shows that layout still passes.

Alternative: **send the VIP request from the control node where it runs an agent and from a worker otherwise.**
Rejected: two paths for one check, with nothing gained.

No new helper is added. The two loops that pick the first agent node (whoami's and WordPress's) stay two. A third
would get a shared helper.

### D5: `e2e.yml`, menu choice first, push default after the checkpoint

- **Part 1:** the `workload` input gets the choice `whoami,wordpress`.
- **Part 2 (after the user's yes):** the push default in the cluster-test step changes from `'whoami'` to
  `'whoami,wordpress'`. The header comment and the input description say so.

The `all` choice is not offered on the LAN cluster: its registry lacks the Airflow and Zabbix images. The job's
45-minute timeout stays unless the measured run comes near it.

### D6: `health_check.sh --env lan`

A new option `--env deploy|lan` selects the layout. `deploy` is the default and keeps today's behaviour.

| | `deploy` (default) | `lan` |
|---|---|---|
| VM set | `test/e2e/vm-deploy` | `test/e2e/vm-lan` |
| Inventory | `deploy/ansible/deploy-inventory.ini` | `deploy/ansible/lan-e2e-inventory.ini` |

- **Expected agent nodes** are the inventory's `[workers]` hosts, for both layouts. The deploy inventory lists the
  control node there too, so `deploy` behaves as today.
  - Check 4 expects that many alive nodes.
  - Check 8 warns for each expected agent node whose agent is not active. Other VMs are only logged.
- **Check 9 sends from the first expected agent node with an active agent**, not from the control node.
- **VM state comes first.** The decision reads the `vmherd status` listing and returns one of four results.
  - Any STATE other than `running` (`stopped`, `shut off`, `not created`) counts as stopped.
  - The decision is a small function in its own sourced file, so the harness can feed it sample listings without a
    cluster.

  | Listing | Result | Exit |
  |---|---|---|
  | all VMs running | run Checks 1–10 | 0 healthy, 1 unhealthy |
  | all VMs stopped | skip: log it and append to `$GITHUB_STEP_SUMMARY` (when set) "Health check skipped: all LAN VMs are stopped (\<names\>)" | 0 |
  | some VMs stopped | fail, naming each stopped VM | 1 |
  | no VM listed | fail, as today ("no VMs found") | 1 |

  The skip applies to both layouts. The deploy default gains it too, which is harmless and keeps one code path.

### D7: `health-check.yml` on the `e2e` runner in a group of its own

```yaml
concurrency:
  group: health-check-lan
  cancel-in-progress: false
jobs:
  health:
    runs-on: [self-hosted, e2e]
    steps: … ./test/e2e/health_check.sh --env lan
```

- `cancel-in-progress: false`: a running check finishes. GitHub keeps at most one pending run per group, so at most
  one check waits.
- **The group is not an E2E group.** A check therefore never cancels, replaces or is replaced by an E2E run. With one
  runner on y510p, a check that is due while an E2E run is busy waits for the runner. An E2E run that starts after a
  check waits at most the check's 5-minute timeout.
- The cron (`18 * * * *`) and `workflow_dispatch` stay.

### D8: Tests, and when each is written

All tests go in `integration/e2e_workflow_test.go`, next to `TestE2EWorkflowAlwaysRunsClusterTest`, using the
existing YAML helpers.

- `TestE2EWorkflowOffersWordPressChoice`: the `workload` input's options include `whoami,wordpress`. Red first, at
  the start of part 1.
- `TestE2EWorkflowPushDefaultIncludesWordPress`: the cluster-test step's push default names both whoami and
  wordpress. Red first, **at the start of part 2**. Written earlier, it would keep `go test ./...` red on `master`
  while the user decides at the checkpoint.
- `TestHealthCheckRunsOnPushClusterRunner`: every `health-check.yml` job runs on `e2e` and none on `deploy`. The
  workflow group is set, is none of the groups `e2e.yml` can produce (both branches of its expression), and has
  `cancel-in-progress` false. Red first, at the start of part 2.

The skip-or-fail rule is shown by a scratch harness (`health-check:lan-state-harness`), as approved in the plan. It
sources the state-decision file and feeds it sample listings: all running, all stopped (including `not created`),
some stopped, and empty. Its results are recorded in tasks.md.

## Risks / Trade-offs

- **[Every push run gets longer, estimated 2–4 minutes]** → the measured run and the user's checkpoint come before
  the default changes. There is no preset threshold.
- **[Docker Hub tags move: `mariadb:11` and `wordpress:6-apache` are floating tags]** → the LAN registry keeps the
  copy seeded by hand until someone seeds it again. Push runs do not pull from Docker Hub, so an upstream change
  reaches them only through a recorded seeding step.
- **[First placement on local storage: both WordPress instances wait for the volume's home node]** → the measured
  run records whether both reach running within `WORDPRESS_READY_TIMEOUT` (300 s). If not, stop and ask (D1).
- **[A broken E2E run leaves the LAN cluster unhealthy, so hourly checks fail until the next run]** → that is the
  signal the check exists for. It is not suppressed.
- **[A check queued behind a long E2E run runs late]** → accepted. A check runs at most hourly, and the E2E run is the
  stronger signal while it runs.

## Failure cases

| Case | What happens |
|---|---|
| The registry lacks a WordPress image | The instances never reach running; the WordPress step fails after its timeout; the run is red |
| No node runs an active agent | `run_wordpress_checks` fails: "no node runs cca-agent to serve the gate" |
| The two WordPress instances do not converge on the home node | The run is red. Work stops; the storage question goes back to the user (D1) |
| The measured time is not acceptable to the user | Part 2 is not built. The menu choice stays, and the push default stays whoami. The rest is decided with the user |
| All LAN VMs stopped when the check is due | Success, with the skip line in the job summary |
| Some LAN VMs stopped | The check fails and names them |
| `vmherd status` lists nothing (Herdfile missing or broken) | The check fails ("no VMs found"), never a skip |
| A worker's agent is down | Check 8 (and Check 4) warn; the check fails |
| y510p's runner is offline | Scheduled checks stay queued; GitHub keeps one pending check (D7) |
| An E2E run is running when the check is due | The check waits for the runner and then checks the cluster that run left |

## Migration Plan

1. The user seeds the two images (D3).
2. Part 1 lands: menu choice and WordPress checks.
3. Measured manual run, then the user's checkpoint.
4. Part 2 lands after the yes: push default, `health_check.sh --env lan`, `health-check.yml`, docs.

The first scheduled check after part 2 runs on y510p. Rollback is reverting the part-2 commit: the push default goes
back to whoami and the hourly job back to m4800. The seeded images can stay in the registry.

## Open Questions

None. The storage and health-check questions were settled by D1 and D2. The checkpoint is a user decision built into
the tasks, not an open question.
