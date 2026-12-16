# Proposal

## Why

Milestone **M312 — The Push Run Deploys No Real Application** (testbed, filed 2026-12-12).

The E2E push run (`e2e.yml`, the bridged-LAN cluster on y510p) deploys only whoami. Push run 49288604506 took
3m28s. Real applications (MariaDB, WordPress and nginx, with file-mounted secrets, a shared volume, a VIP and a TLS
gate) run only in the manual Deploy Testbed on m4800, so a push never tests them. The hourly health check watches the
m4800 deploy cluster, which is idle between manual runs and gives little signal: in December, 6 of 26 runs
succeeded, and runs waited hours in the queue.

## What Changes

- **WordPress joins the push run, on NFS from y510p (D1 = C, user decision 2026-12-14 during apply; first A).**
  - The LAN registry (`192.168.100.77:5000`) gets `mariadb:11` and `wordpress:6-apache`. The user seeds them by
    hand on y510p, and every step is documented in design/TESTING.md.
  - The LAN cluster had no storage backend: its agents ignored declared volumes. y510p now exports
    `/srv/exports/cca-volumes` over NFS to the three LAN cluster addresses (by hand, documented), and
    `lan-e2e-inventory.ini` gets the NFS variables m4800's inventory has.
  - The push run then uses the same shared-volume path as the deploy cluster.
- **The WordPress checks send their requests from a node that runs an agent.** Today they send from the control
  node, which runs no agent on the LAN cluster and so has no VIP data plane.
- **`e2e.yml` gets the menu choice `whoami,wordpress`.**
- **User checkpoint:** one manual E2E run with `whoami,wordpress` is timed and compared with the 3m28s baseline. The
  user decides from that run whether the time is acceptable for every push. Nothing after this point is built
  before that yes.
- **After the yes, the push default becomes `whoami,wordpress`.**
- **After the yes, the hourly health check moves to y510p only (D2 = A, user decision 2026-12-14).**
  - It checks the LAN cluster on the `e2e` runner. The m4800 deploy cluster is no longer checked hourly; manual
    Deploy Testbed runs cover it.
  - `health_check.sh` learns the LAN layout: the `vm-lan` VM set, agents on the workers only, and VIP requests from
    an agent node.
  - All LAN VMs stopped means the check is skipped and succeeds, with a job-summary line that says so. Only some
    stopped means it fails.
  - The check has its own concurrency group, independent of the E2E groups: at most one check waits, and a check
    never replaces or cancels an E2E run.
- **Docs:** design/graphs/CI_GRAPH.md and design/TESTING.md.
- **Out of scope:**
  - Airflow on push, and the Deploy Testbed workloads.
  - Local storage on the LAN cluster (B, not chosen), and how an agent without a storage backend treats declared
    volumes.
  - A seeding or NFS setup script for y510p: both are manual and documented.
  - The `all` choice on the LAN cluster (its registry lacks the Airflow and Zabbix images).
  - A health check for the m4800 deploy cluster (D2 = B, not chosen).

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `deploy-test-runs`:
  - "A code push starts an E2E run that always runs the cluster test": the push workload becomes whoami and
    wordpress.
  - "WordPress is a deploy workload": the checks pass on a cluster whose control node runs no agent.
  - Added: "The push cluster is health-checked hourly".

## Impact

- `test/e2e/wordpress_checks.sh`, `test/e2e/health_check.sh`, `deploy/ansible/lan-e2e-inventory.ini`,
  `.github/workflows/e2e.yml`, `.github/workflows/health-check.yml`, new tests in
  `integration/e2e_workflow_test.go`, design/graphs/CI_GRAPH.md, design/TESTING.md.
- y510p: two images in its registry, and an NFS server exporting `/srv/exports/cca-volumes` to 192.168.100.50–.52
  (manual steps by the user). The m4800 `deploy` runner no longer gets the hourly job.
- No product code, no store keys.
- Every push run takes longer by the measured amount, which is the user's checkpoint.

## Proof

- **Tests that fail first:** three Go tests read the committed workflows, and each is recorded failing before its
  workflow changes:
  - before part 1: the menu offers `whoami,wordpress`;
  - at the start of part 2: the push default includes wordpress, and the health check runs on the `e2e` runner in a
    concurrency group of its own.
- **Seeding:** `_catalog` and the tag lists show `mariadb:11` and `wordpress:6-apache` in the LAN registry; the
  documented steps are in design/TESTING.md.
- **NFS export:** the export list of 192.168.100.77 shows `/srv/exports/cca-volumes` for the three addresses; the
  documented steps are in design/TESTING.md.
- **Measured run:** a manual E2E run with `whoami,wordpress` on NFS: its run ID, total time, time per stage,
  WordPress passing through the VIP and the gate, and the volume directories on the export.
- **Push run:** the first code push after the default changes. Its run ID and duration are recorded, with WordPress
  checked.
- **Health check:**
  - The skip-or-fail rule is shown without a cluster, on sample VM listings (all stopped, some stopped, none
    defined).
  - One scheduled LAN check passes; its run ID is recorded.
  - One hand run on y510p with one worker's agent stopped fails and names that worker.
- **Closing run:** a full Deploy Testbed run (M231 rule), recommended with `wordpress` among its workloads so the
  changed WordPress checks also run on the deploy layout.
- **Review:** `code-reviewer` (correctness) and a separate patterns review, at most two rounds. No `security-audit`:
  no auth, secrets, enrollment or network-facing product change.
