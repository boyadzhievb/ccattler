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
- **The LAN cluster has no storage backend** (corrected 2026-12-14 after run 49319514648; the proposal first said
  "node-local").
  - `deploy/ansible/lan-e2e-inventory.ini` sets no `storage_backend`, so the agents start without a storage
    provider and ignore declared volumes (`cmd/cca/command_agent.go`, `configureAgentStorageProvider`).
  - whoami's two instances ending on one worker in run 49288604506 was not Flow 26 at work.
  - The m4800 deploy cluster mounts an NFS export of its host (`deploy-inventory.ini`: `nfs_server`,
    `storage_backend=nfs`). The WordPress workload was built for that (M235): MariaDB keeps its data on the NFS
    volume between runs, and each host reuses its WordPress secrets (`~/.cca-test/wordpress-secrets.env`).
  - See "Decisions recorded during apply".
- **Every LAN run starts with a fresh cluster.** `cluster_test.sh` wipes etcd, containers, images and node-local
  volume directories before each run. Every push pulls both WordPress images again. Data on an NFS export is not
  wiped (M235), so MariaDB initialises only on the first run against the export.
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
- Keeping images between LAN runs. The wipe is what makes a push run trustworthy. MariaDB's data on the NFS export
  is kept, as on m4800 (M235).
- Changing the WordPress workload. Its two WordPress instances stay; the `instances 1` advice in its comment
  remains for clusters that cannot place both on the home node.
- Changing how an agent without a storage backend treats declared volumes. Whether that is a defect is a separate
  question for the user.
- Changing `health_check.sh` checks other than those that assume the deploy layout.

## Decisions

### D1: NFS from y510p for the LAN cluster (user decision 2026-12-14, option C; replaces option A)

First decided as A, "keep local storage". That rested on a wrong finding: the LAN cluster had no storage at all.
The change is recorded under "Decisions recorded during apply".

- **On y510p (by hand, by the user, documented in design/TESTING.md):** `nfs-kernel-server`, and the directory
  `/srv/exports/cca-volumes` (mode 0777) exported with `rw,sync,no_subtree_check,no_root_squash`. These are the
  same path and options as on m4800 (design/deploy-host.md).
  - The export goes to the three LAN cluster addresses only (192.168.100.50, .51, .52), never to the /24. The VMs
    sit on the home LAN, unlike m4800's private 192.168.124.0/24.
  - The control node is included because the `nfs-client` play mounts the share on every host.
  - The HA set (.53–.56) is not included.
- **`deploy/ansible/lan-e2e-inventory.ini`:** the five variables `deploy-inventory.ini` sets, with the address seen
  by the VMs (`nfs_server=192.168.100.77`). The existing `nfs-client` play (`when: nfs_server is defined`) then
  mounts the share, and the agent unit gets `--storage-backend nfs --storage-dir /mnt/nfs/cca-volumes`.
- **Result:** WordPress, MariaDB and whoami run on the same shared-attach path (Flow 14) as on the deploy cluster.
  The node-failure test keeps working, because an NFS volume is not pinned to one node.

Alternatives, offered 2026-12-14 after run 49319514648:
- **A′, no storage on the LAN cluster (as before).** Rejected by the user: the push run would deploy WordPress with
  its volumes silently ignored.
- **B, local storage (`storage_backend=local`).** Not chosen: Flow 26 pins all of whoami's instances to its volume's
  home node. If that node is worker-1, the node-failure test (which stops worker-1's agent) leaves nothing to serve,
  so that test would have to change.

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

The NFS export (D1) is set up the same way: the user runs the steps on y510p. The main session checks the export
list from here (`showmount -e 192.168.100.77` or `rpcinfo`), and design/TESTING.md records each step.

Alternative: **a seeding script like `scripts/setup-deploy-host.sh`**. Deferred: the milestone asks for manual
steps first. A script can follow once the steps are known.

### D4: The WordPress checks send every request from one agent node

`run_wordpress_checks` finds the first node with an active agent (its existing loop), before the VIP check instead
of after it. `wordpress_answer` takes that node as the sender for both the VIP request and the gate request. No agent
node means the check fails with its existing message. The sender changes from the control node to an agent node
everywhere. On the deploy cluster the control node runs an agent, so the closing Deploy Testbed run (with
`wordpress`) shows that layout still passes. **Changed during apply (2026-12-16, the user, "B"):** the closing run
ran without `wordpress`, so the WordPress checks are not covered on the deploy layout (see "Decisions recorded
during apply").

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
- **[The NFS export is on the home LAN, with `no_root_squash`]** → it is exported to the three cluster addresses
  only.
  - NFS AUTH_SYS trusts the client's address and user ids, so a LAN host that takes one of those addresses can
    read and write the volumes as root.
  - Accepted for a testbed that holds only test data. `no_root_squash` is needed because MariaDB's entrypoint
    changes the owner of its data directory, as on m4800.
- **[MariaDB's data persists on the export between runs (M235)]** → a run that corrupts it breaks the runs after it.
  - The reset step (remove the export's `wordpress-db` directory on y510p) is documented with the setup.
  - The WordPress secrets stay in the runner's `~/.cca-test/wordpress-secrets.env` and must not be deleted while
    the data is kept, or WordPress cannot log in to MariaDB.
- **[A broken E2E run leaves the LAN cluster unhealthy, so hourly checks fail until the next run]** → that is the
  signal the check exists for. It is not suppressed.
- **[A check queued behind a long E2E run runs late]** → accepted. A check runs at most hourly, and the E2E run is the
  stronger signal while it runs.

## Failure cases

| Case | What happens |
|---|---|
| The registry lacks a WordPress image | The instances never reach running; the WordPress step fails after its timeout; the run is red |
| No node runs an active agent | `run_wordpress_checks` fails: "no node runs cca-agent to serve the gate" |
| A LAN VM cannot mount the NFS export (server down, address not exported) | The `nfs-client` play's mount or verify task fails; the run is red before any workload |
| The secrets file was deleted while MariaDB's data is kept | WordPress cannot log in to MariaDB; the WordPress check fails. Reset the `wordpress-db` directory (D1, Risks) |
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
3. Measured manual run (the first, 49319514648, ran without storage; see below).
4. The user sets up the NFS export on y510p (D1), and the NFS variables land in the LAN inventory.
5. A second measured run on NFS, then the user's checkpoint.
6. Part 2 lands after the yes: push default, `health_check.sh --env lan`, `health-check.yml`, docs.

The first scheduled check after part 2 runs on y510p.

Rollback:
- Reverting the part-2 commit sends the push default back to whoami and the hourly job back to m4800.
- Removing the NFS variables from the LAN inventory brings back the agents without storage. The export can stay.
- The seeded images can stay in the registry.

## Open Questions

None. The storage and health-check questions were settled by D1 (revised during apply) and D2. The checkpoint is a
user decision built into the tasks, not an open question.

## Decisions recorded during apply

- **2026-12-14, the user ("do c"): D1 changes from A (local storage) to C (NFS from y510p).**
  - Reason: measured run 49319514648 passed, but the two WordPress instances ran on different workers.
    `lan-e2e-inventory.ini` sets no `storage_backend`, so the LAN agents had no storage provider and ignored every
    declared volume. The discovery finding "storage is node-local" was wrong (the main session's error).
  - Options offered: A′ no storage (as before), B local storage (breaks the node-failure test's whoami failover), C
    NFS like m4800. The main session recommended A′; the user chose C.
  - Consequences:
    - the spec scenario "WordPress on the push cluster" says the volumes are on the NFS export, not on a home node;
    - the proposal scope now includes the export and the inventory variables;
    - tasks 2.3, 2.4, 3.5 and 3.6 are added;
    - task 4.1 is repeated on NFS before the checkpoint.
  - Not yet answered by the user: whether an agent without a storage backend silently running a service that
    declares a persistent volume is a defect to file as its own milestone.
- **2026-12-14, the user ("yes"), checkpoint 4.2: the measured time is acceptable for every push.**
  - Question asked: "Is about 7½–8 minutes acceptable for every push run? Whoami alone takes about 3m40s."
  - Measured on NFS:
    - 49324745573: 7m21s;
    - 49330715410: 7m57s;
    - whoami only: 3m35s (49288604506) and 3m43s (49317730597).

    WordPress adds about 3m40s to 4m20s, slightly above the 2–4 minutes estimated under Risks.
  - Consequence: part 2 (groups 5–7) goes ahead as planned in D5–D8. The job's 45-minute timeout stays (D5).
- **2026-12-16, the user ("B"): D4's closing run runs without `wordpress`; task 8.4 closes on full run
  49369796679.**
  - Reason: full run 49372633983 with `airflow,whoami,whoami-multiport,gate-tls,wordpress` could not converge.
    The three deploy VMs (2 CPUs, 4096 MB each) have no room for nginx ×2 and one WordPress instance next to the
    default workloads, so those instances stay `pending` (task 8.4 has the scheduler figures).
  - Options offered:
    - A (recommended by the main session): raise the deploy VMs to 3 CPUs / 6 GB. vmherd cannot resize, so the
      VMs would be rebuilt once (`vmherd reload`), then a new full run with `wordpress`.
    - B: close on the full default run and record the gap.

    The user chose B.
  - Consequences:
    - Not covered: the WordPress checks on a cluster whose control node runs an agent. The push cluster (control
      node without an agent) is covered by every push run, starting with 7.1.
    - The spec is unchanged. "WordPress deployed" is not limited to one cluster, and "WordPress on the push
      cluster" is covered.
    - On the current deploy VMs, the Deploy Testbed menu choice that adds `wordpress` to the default workloads
      cannot converge. Recorded only; no change made.
