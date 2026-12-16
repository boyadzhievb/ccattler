# Tasks

Milestone M312. See proposal.md; requirements in specs/deploy-test-runs/spec.md; decisions in design.md.
Each ticked task records its evidence (command and result, commit, or run ID) under its checkbox.

Who does what (CLAUDE.md):
- The `lead-developer` subagent implements groups 3 and 6 with `openspec-apply-change`.
- The main session runs the tests, handles the user steps, the testbed runs, the reviews and the release.
- The user seeds the registry (group 2), pushes and dispatches runs, and decides at the checkpoint (4.2).

**Part 2 (groups 5–7) starts only after the user's yes at 4.2.** Its tests are written at the start of part 2, not
here (design.md D8): committed earlier, a red test would keep `go test ./...` red on `master` during the wait.

## 1. Part 1: test that fails first

- [x] 1.1 Add `TestE2EWorkflowOffersWordPressChoice` in `integration/e2e_workflow_test.go` (design.md D8). It checks
  that the `workload` input offers `whoami,wordpress`. Commit it alone and record it **failing** on today's `e2e.yml`:
  `go test ./integration/ -run TestE2EWorkflowOffersWordPressChoice -count=1`.
  Evidence: commit c6882e7, FAIL: `e2e_workflow_test.go:169: .github/workflows/e2e.yml: the workload input does not offer "whoami,wordpress" (offers [whoami whoami,whoami-multiport whoami,whoami-multiport,gate-tls all])`.

## 2. LAN registry seeding (the user, on y510p; design.md D3)

- [x] 2.1 The user pulls, tags and pushes `mariadb:11` and `wordpress:6-apache` to `127.0.0.1:5000` on y510p. The
  main session verifies from here:
  - `curl -s http://192.168.100.77:5000/v2/_catalog` lists `mariadb` and `wordpress`;
  - `/v2/mariadb/tags/list` holds `11`, and `/v2/wordpress/tags/list` holds `6-apache`.
  - Evidence (2026-12-14, checked from m4800 after the user's "pushed"):
    - `_catalog`: `["airflow","mariadb","netshoot","nginx","postgres","redis","whoami","wordpress",
      "zabbix-server-pgsql","zabbix-web-nginx-pgsql"]`;
    - `{"name":"mariadb","tags":["11"]}` and `{"name":"wordpress","tags":["6-apache"]}`;
    - digests: mariadb:11 `sha256:500be3ad…50fe`, wordpress:6-apache `sha256:538c48f8…1ea3`.
- [x] 2.2 design/TESTING.md, E2E cluster section: record each seeding command as it was run and its result, and add
  the two images to the list of what the registry must hold. Verify: each documented command matches what the user
  ran in 2.1, and the image list matches the 2.1 tag lists.
  - Evidence:
    - TESTING.md, E2E cluster section, now has:
      - the registry's image list (the 2.1 `_catalog`);
      - the seeding commands as given to the user (the same as `scripts/setup-deploy-host.sh`);
      - the check commands;
      - the two full digests;
      - the floating-tag note.
    - The user did not paste their terminal output. The documented commands are the ones handed over for 2.1, and
      the result was checked through the registry API.
- [x] 2.3 (Added 2026-12-14, D1 = C.) The user sets up the NFS export on y510p (design.md D1):
  - install `nfs-kernel-server`;
  - create `/srv/exports/cca-volumes` with mode 0777;
  - export it to 192.168.100.50, .51 and .52 only, with `rw,sync,no_subtree_check,no_root_squash`;
  - `exportfs -ra`, and enable `nfs-server`.

  The main session verifies from m4800 that 192.168.100.77 runs the NFS service (`rpcinfo -p`) and exports the
  path. The user's `exportfs -v` output shows the three addresses and their options.
  - Evidence (2026-12-14):
    - **The user's output, pasted:**
      - `nfs-kernel-server` was already installed (`1:2.6.2-4+deb12u1`);
      - `df` shows the root filesystem: 130G, 58G free;
      - `exportfs -v` lists `/srv/exports/cca-volumes` for 192.168.100.50, .51 and .52, each with
        `sync,wdelay,hide,no_subtree_check,sec=sys,rw,secure,no_root_squash,no_all_squash`.
    - **From m4800:**
      - `rpcinfo -p 192.168.100.77` lists portmapper (2–4), `nfs` 3 and 4 over TCP, `mountd` 1–3 and `nfs_acl` 3;
      - TCP port 2049 accepts a connection.
      - m4800 is not in the export list, so no test mount was made here. The run's "Mount NFS share" task is the
        mount check (4.1).
    - **Found on the host, not changed:** the older export `/mnt/disk2/exports/cca-volumes`, to 192.168.124.0/24 and
      192.168.100.0/24 with `no_root_squash`, from the testbed-100.49 era. No inventory in the repo uses it.
      Reported to the user.
- [x] 2.4 (Added 2026-12-14.) design/TESTING.md, E2E cluster section: record each NFS step as it was run, the
  check commands, and the reset step for MariaDB's data (design.md Risks). Verify: the documented export line
  matches the user's `exportfs -v` output.
  - Evidence (2026-12-14): the bullet "NFS export for the volumes" in the E2E cluster section of design/TESTING.md
    holds:
    - the commands the user ran;
    - who can mount the export, and why it uses `no_root_squash`;
    - the `exportfs -v` / `rpcinfo` checks and the Ansible mount check;
    - that data is kept between runs;
    - the `wordpress-db` reset step;
    - the older export.

    The documented export line has the same path, the same three addresses and the same four options as the
    user's `exportfs -v` output; the other options it shows (`wdelay`, `hide` and the rest) are the defaults.
    The volume directory is named after the volume: `filepath.Join(basePath, volumeName)` in `storage/nfs.go`.

## 3. Part 1: WordPress on the LAN cluster (lead-developer)

- [x] 3.1 `test/e2e/wordpress_checks.sh` (design.md D4):
  - `run_wordpress_checks` finds the agent node before the VIP check;
  - `wordpress_answer` sends both the VIP and the gate requests from that node;
  - with no agent node, the existing failure message fires before any request is sent.

  Verify: `shellcheck test/e2e/wordpress_checks.sh` is clean and `bash -n` passes. The executed proof is 4.1 (LAN)
  and 8.4 (deploy layout).
  Evidence (8265ac4): `shellcheck test/e2e/wordpress_checks.sh` clean, `bash -n` ok; agent-node loop now runs before the
  VIP check, `wordpress_answer`/`wordpress_wait_for` take the sender node; no CTRL_NODE left in the file.
- [x] 3.2 `.github/workflows/e2e.yml`: add the `workload` choice `whoami,wordpress`; the push default stays
  `whoami`. Verify: 1.1 passes; `go test ./integration/ -run TestE2EWorkflow -count=1` passes (the M292 guards
  included).
  Evidence (8265ac4): `go test ./integration/ -count=1` ok (1.1 passes, M292 guards included); push default unchanged.
- [x] 3.3 Docs for part 1:
  - design/graphs/CI_GRAPH.md, `e2e.yml` row: the new choice;
  - design/TESTING.md, E2E section: the choice, and the agent-node sender for the WordPress checks.

  Verify: `grep -n "whoami,wordpress" design/graphs/CI_GRAPH.md design/TESTING.md .github/workflows/e2e.yml` shows
  each place.
  Evidence (8265ac4): CI_GRAPH.md `e2e.yml` row and TESTING.md E2E section updated; no graph indexes
  `wordpress_checks.sh` (`grep -rn wordpress_checks design/graphs` empty).
- [x] 3.4 Main-session verification after the lead-developer hand-back (CLAUDE.md, user decision 2026-12-13):
  1. Run 1.1, `go test ./integration/ -count=1`, shellcheck and golangci-lint here, without relying on the report.
  2. Read the diff against the "WordPress is a deploy workload" requirement and D4/D5.
  3. Look for reachable cases the spec or tests missed, for example:
     - a node whose agent is active but whose VIP data plane is not ready yet;
     - the gate `--resolve` IP for the sending node.
  4. Record the findings here.
  - Evidence (2026-12-14, main session, on d802145):
    1. Re-run here:
       - `gofmt -l integration/` printed nothing.
       - golangci-lint `0 issues.`
       - `shellcheck` and `bash -n` on wordpress_checks.sh clean.
       - `go test ./integration/ -count=1` ok.
       - `-run TestE2EWorkflow -v`: AlwaysRunsClusterTest, OffersWordPressChoice and GuardCatchesSkips (4 cases) PASS.
       - Red re-checked myself: in a throwaway worktree with 9974b40's e2e.yml, 1.1 FAILS with "the workload input
         does not offer "whoami,wordpress"". The worktree was removed.
    2. The diff matches D4/D5:
       - One agent node is found before any request, and both requests are sent from it.
       - With no agent node, the existing `fail` fires before `/api/status` is read.
       - `CTRL_NODE` is gone from the file.
       - The menu gains `whoami,wordpress`; the push default is still `'whoami'`.
    3. Cases checked:
       - **Deploy layout unchanged:** `VM_NAMES[0]` there is cca-deploy-ctrl, which runs an agent. It stays the sender
         and the gate target, as before.
       - **Gate request to the sender's own IP (LAN: worker-1 to worker-1):** the gate is a userspace TLS listener
         on each agent node (NETWORK_GRAPH.md, `StartTLS`, `--proxy-tls-listen`), not a DNAT rule, so local
         delivery should reach it. Not proven yet: watch for it in 4.1.
       - **VIP data plane not ready on the sender:** `wordpress_wait_for` retries for its 300 s. Acceptable; 4.1
         shows the time.
       - **Pre-apply step:** `workload_pre_apply` still copies nginx.conf to `CTRL_NODE`, where `cca apply` runs.
         That is correct, because it is the apply host, not a request sender.
       - **WORKLOAD_EXPOSE:** unused while Caddy is disabled (cluster_test.sh header).
    4. No findings to fix. Open risks for 4.1: the gate self-request, and memory on the home worker (whoami, MariaDB,
       two WordPress and nginx on 3 GB workers).
- [x] 3.5 (Added 2026-12-14, D1 = C.) `deploy/ansible/lan-e2e-inventory.ini`, `[all:vars]`:
  - add `nfs_server=192.168.100.77`, `nfs_export_path=/srv/exports/cca-volumes`,
    `nfs_mount_path=/mnt/nfs/cca-volumes`, `storage_backend=nfs` and `storage_directory=/mnt/nfs/cca-volumes`, as
    in `deploy-inventory.ini`;
  - the header comment says the volumes are on y510p's NFS export.

  design/TESTING.md, E2E cluster section: the LAN cluster's volumes are on that export. The HA inventory
  (`lan-ha-inventory.ini`) is not changed.

  Verify:
  - `ansible-inventory -i deploy/ansible/lan-e2e-inventory.ini --host cca-lan-worker-1` shows the five variables;
  - `ansible-playbook --syntax-check` passes on the playbook `cluster_test.sh` runs for `--env lan`.
  - Evidence (2026-12-14): `ansible-inventory ... --host cca-lan-worker-1 -e vmherd_ssh_key=/dev/null` shows
    `nfs_server=192.168.100.77`, `nfs_export_path=/srv/exports/cca-volumes`, `nfs_mount_path=/mnt/nfs/cca-volumes`,
    `storage_backend=nfs`, `storage_directory=/mnt/nfs/cca-volumes`; `ansible-playbook -i lan-e2e-inventory.ini
    baremetal-deploy.yml --syntax-check` passes; `openspec validate push-run-real-application --strict` is valid.
- [x] 3.6 Main-session verification of 3.5 (as 3.4): re-run the checks here, read the diff against D1, look for
  missed cases, and record the findings here.
  - Evidence (2026-12-14, main session, on b8ef90d):
    1. Re-run here:
       - `ansible-inventory --host cca-lan-ctrl` shows the five variables, which apply to the control node too, as
         the `nfs-client` play needs;
       - `--syntax-check` on `baremetal-deploy.yml` passes;
       - `openspec validate --strict` reports the change valid.
    2. The diff matches D1: the five variables are the same as in `deploy-inventory.ini` except `nfs_server`.
       `lan-ha-inventory.ini` is unchanged. The only user of the inventory is `cluster_test.sh`.
    3. Cases checked:
       - **Node-failure test on NFS:** `NFSStorageProvider.SupportsSharedAttach()` is true (`storage/nfs.go`), so
         the agent takes the shared-attach path (`agent/agent.go`, `SupportsSharedAttach` branch). whoami's
         replacement during worker-1's outage can attach on worker-2, as on m4800.
       - **Agent flags:** `cca-agent.service.j2` adds `--storage-backend nfs --storage-dir /mnt/nfs/cca-volumes`
         once `storage_backend` is defined. The `nfs` backend also enables the local fallback at
         `/var/lib/cca/volumes`, which `cluster_test.sh` already wipes.
       - **Order:** the `nfs-client` play ("Mount NFS storage on all nodes") runs before "Provision worker nodes",
         so the share is mounted before the agents start.
       - **Order of the user's steps:** pushing b8ef90d before the export exists makes every LAN run fail at
         "Mount NFS share". Push only after 2.3.
       - **Not checkable from here:** a firewall on y510p's INPUT chain. 2.3's `rpcinfo` check and the measured
         run show it.
    4. No findings to fix.

## 4. Measured run and the user's checkpoint

- [x] 4.1 The user pushes part 1 and dispatches a manual E2E run with the workload `whoami,wordpress`
  (`e2e-run:wordpress-lan-measured`). Record:
  - the run ID and the total time against the baseline 49288604506 (whoami only, 3m28s);
  - the time per stage: cluster setup, whoami, WordPress deploy, WordPress checks;
  - WordPress answering through the VIP and through the gate;
  - (revised 2026-12-14, D1 = C) the NFS share mounted on all three nodes (the `nfs-client` play), the volume
    directories `wordpress-content` and `wordpress-db` present on y510p's export, and the instances running.

  The first run (below) ran without storage, so 4.1 is repeated on NFS after 2.3–3.6. The user's checkpoint uses the
  NFS run.

  - Evidence: run 49319514648 (workflow_dispatch, ffe89ee), success.
    - Total time: 8m22s (15:16:34 to 15:24:56 UTC).
      - The whoami-only push run 49317730597 on 2ddcfdb, the same part 1 code, took 3m46s.
      - Baseline 49288604506 took 3m28s.
    - Time per stage, this run against 49317730597:
      - cluster setup: 1m13s against 1m26s;
      - whoami deploy: 35s against 35s;
      - WordPress deploy (5 new instances, cold image pulls): 2m35s, new;
      - common checks (VIP, DNS, HTTP, churn, node failure): 2m00s against 1m29s;
      - WordPress checks: 1m40s, new.
    - WordPress answered 302 through the nginx VIP 10.245.0.4:80 and through gate wordpress.home.arpa, both sent from
      cca-lan-worker-1. The gate self-request risk did not occur.
    - Memory: no OOM. The final status shows WordPress at 135 MB and 127 MB and MariaDB at 162 MB.
    - **Not met: "both WordPress instances on the home node".**
      - Final placement: 016d2c2d08 on worker-1 (created 15:23:00, after worker-1's agent restart) and 4bd82c7014
        on worker-2.
      - MariaDB a84924f7fe was re-created on worker-2 at 15:22:43, during the node-failure test.
      - Cause: `lan-e2e-inventory.ini` sets no `storage_backend`. The LAN agents run without a storage provider and
        ignore declared volumes (`cmd/cca/command_agent.go:603`). There is no home node, and Flow 26 does not apply.
      - The proposal's premise "the LAN cluster has local storage" (design.md D1) was wrong.
      - Not ticked: back to the user (D1), 2026-12-14. The user chose C (NFS from y510p), recorded in design.md.
  - Evidence, on NFS: run 49324745573 (workflow_dispatch, 5d166e9), success. Job times come from the run API; the
    job waited 5 minutes for push run 49324733305 on the same runner.
    - **Job duration:**

      | Run | Workload | Job duration |
      |---|---|---|
      | 49324745573 | whoami,wordpress, NFS | 7m21s |
      | 49319514648 | whoami,wordpress, no storage | 8m18s |
      | 49317730597 | whoami | 3m43s |
      | 49288604506 (baseline) | whoami | 3m35s |

    - **Time per stage,** from the log stamps (scratchpad `stage_times.sh`), against 49319514648:
      - cluster setup: 1m44s against 1m18s;
      - whoami deploy: 29s against 35s;
      - WordPress deploy (cold image pulls): 1m52s against 2m35s;
      - common checks: 1m58s against 2m00s;
      - WordPress checks: 1m05s against 1m41s.
    - **NFS mount:** the share was mounted by the push run just before, on the same commit (49324733305).
      - In that run, "Install NFS client", "Create NFS mount point" and "Mount NFS share" reported `changed` on all
        three nodes. Installing the NFS client once added about 40s.
      - In 49324745573, "Mount NFS share" reported `ok` on all three nodes, and "Verify NFS mount is accessible"
        reported `ok` on all three.
    - **Volumes,** from the final status: all three are `attached` under `/mnt/nfs/cca-volumes/`.
      - `wordpress-content` on cca-lan-worker-1 and cca-lan-worker-2, which is the shared-attach path;
      - `wordpress-db` on cca-lan-worker-2;
      - whoami's `persistent-nfs-volume` on both workers.
    - **Instances:** 7/7 running (cca-lan-worker-1: 4, cca-lan-worker-2: 3). The node-failure test passed, with the
      VIP serving traffic while worker-1 was down.
    - **WordPress** answered 302 (to `/wp-admin/install.php`) through the nginx VIP 10.185.0.4:80 and through gate
      wordpress.home.arpa, both sent from cca-lan-worker-1.
    - **No OOM in the log.** "Error: exit status 3" appears 3 times, as in the earlier push and manual runs.
  - Evidence, on NFS, second run: 49330715410 (workflow_dispatch, 5d166e9, `whoami,wordpress`), success, job
    7m57s.
    - **Stages:** setup 2m19s (the binary build took 50s, against 30s), whoami 29s, WordPress deploy 1m45s, common
      checks 1m56s, WordPress checks 1m15s.
    - **NFS mount:** "Mount NFS share" reported `ok` on all three nodes.
    - **WordPress** answered 302 (to `/wp-admin/install.php`) through the nginx VIP 10.195.0.4:80 and through the
      gate, both from cca-lan-worker-1.
    - **No OOM in the log.**
    - **Data kept between runs:** this was the first run to start MariaDB on the data that 49324745573 left on the
      export. WordPress redirecting to its setup page, not failing with a database connection error, shows that the
      passwords in the kept secrets file still open that database.
  - **Volume directories on y510p's export:** the user's `sudo ls -la /srv/exports/cca-volumes`, pasted after
    49330715410, lists:
    - `persistent-nfs-volume`, mode 0777;
    - `wordpress-content`, owned by `www-data` (uid 33);
    - `wordpress-db`, mode 0777, owned by uid 999. That is the `mysql` user of the MariaDB image; y510p calls uid
      999 `systemd-coredump`.
  - **Found, not changed:** the export root is now 0750, not the 0777 that 2.3 set.
    - Cause: the `nfs-client` role's "Create NFS mount point" task (`mode: "0750"`) runs on every deploy. Once the
      share is mounted, it changes the mode of the export root through the mount, as root, which `no_root_squash`
      allows. That is why worker-1 reported `changed` in 49324745573.
    - m4800's export is the same (`stat`: 750 root).
    - No effect on the runs: the agents run as root, the volume directories are 0777, and containers see only their
      own directory.
    - Not in M312's scope.

  4.1 is met on NFS: runs 49324745573 and 49330715410 cover every item above.
- [x] 4.2 **Checkpoint:** the user decides whether the measured time is acceptable for every push. Record the
  decision (date, the user's words) in design.md under "Decisions recorded during apply".
  - If the answer is no, part 2 is not built and the rest is decided with the user.
  - If yes, continue with group 5.
  - Decision: the user said "yes" on 2026-12-14, to about 7½–8 minutes (NFS runs 49324745573 and 49330715410).
    It is recorded in design.md. Part 2 goes ahead.

## 5. Part 2: tests that fail first (after the yes at 4.2)

- [x] 5.1 Add `TestE2EWorkflowPushDefaultIncludesWordPress` and `TestHealthCheckRunsOnPushClusterRunner` in
  `integration/e2e_workflow_test.go` (design.md D8). Commit them alone and record both **failing** on the workflows
  of that commit: `go test ./integration/ -run 'TestE2EWorkflowPushDefault|TestHealthCheckRuns' -count=1`.
  - Result (2026-12-14, `go test ./integration/ -run 'TestE2EWorkflowPushDefault|TestHealthCheckRuns' -count=1`),
    both **failing** on the committed workflows:
    - `e2e_workflow_test.go:289: .github/workflows/e2e.yml: the push default "whoami" does not name "wordpress"`
    - `e2e_workflow_test.go:315: .github/workflows/health-check.yml: job "health" runs on [self-hosted deploy]; it must include "e2e"`
    - `e2e_workflow_test.go:318: ... job "health" runs on [self-hosted deploy]; it must not use "deploy"`
    - `e2e_workflow_test.go:323: ... no workflow-level concurrency group`
    - `e2e_workflow_test.go:335: ... cancel-in-progress is <nil>; it must be false`
- [x] 5.2 Write the scratch harness `health-check:lan-state-harness` in the session scratchpad (design.md D8).
  - It sources the state-decision file and feeds it four sample listings, in the real `vmherd status` columns:
    - all running;
    - all stopped, with `stopped` and `not created`;
    - one stopped;
    - empty.
  - Record it **failing**: the file does not exist yet.
  - Result (2026-12-14): harness `/tmp/claude-1000/s/938437250137/scratchpad/health_state_harness.sh`, run before
    the file existed, **failing**: `FAIL: state-decision file missing: .../test/e2e/health_check_vm_state.sh`, exit 1.

## 6. Part 2: push default and hourly check (lead-developer)

- [x] 6.1 `.github/workflows/e2e.yml`: the push default becomes `'whoami,wordpress'`; the header comment and the input
  description say so (design.md D5). Verify: `TestE2EWorkflowPushDefaultIncludesWordPress` passes, and
  `go test ./integration/ -run TestE2EWorkflow -count=1` passes.
  - Result: `go test ./integration/ -run 'TestE2EWorkflow|TestHealthCheckRuns' -count=1` passes; e2e.yml:81 now
    `inputs.workload || 'whoami,wordpress'`; header comment and input description updated.
- [x] 6.2 `test/e2e/health_check.sh --env deploy|lan` and its sourced state-decision file (design.md D6). Verify:
  - shellcheck is clean on both files;
  - harness 5.2 gives the D6 result for each of the four listings;
  - the default layout is unchanged: one hand run of `./test/e2e/health_check.sh` on the m4800 deploy cluster
    (as bojan via `ssh bojan@localhost`) gives the same checks and result as before the change.
  - Result: new `test/e2e/health_check_vm_state.sh` (`decide_health_check_vm_state`); `health_check.sh` gets
    `--env deploy|lan`, expected agent nodes from the inventory `[workers]`, Check 4/8/9 per D6.
  - `shellcheck -x` on both files: the new file is clean; `health_check.sh` shows only SC2001 (style, pre-existing
    `sed 's/^/    /'`).
  - Harness 5.2 after the file exists: `PASS: all running -> 'run' (status 0)`;
    `PASS: all stopped -> 'skip cca-lan-ctrl cca-lan-worker-1 cca-lan-worker-2' (status 0)`;
    `PASS: one stopped -> 'stopped cca-lan-worker-1' (status 1)`; `PASS: empty (header only) -> 'empty' (status 1)`;
    `failures: 0`.
  - Also run through `health_check.sh --env lan` with a fake `vmherd` on PATH: all stopped (`not created`,
    `stopped`) exits 0 and appends the skip line to `$GITHUB_STEP_SUMMARY`; unset summary: exits 0, no error;
    one stopped exits 1 naming it; empty exits 1; `--env bad` exits 1.
  - Hand run on the m4800 deploy cluster (main session, 2026-12-14, as bojan via `ssh bojan@localhost`):
    - the scripts of 421dc29 (before) and 04beee1 (after) were each extracted with `git archive` into
      `/tmp/m312-hc.fc2j0G/{old,new}` on bojan's side; each `test/e2e/vm-deploy` points by symlink at the runner's
      `/home/bojan/actions-runner/_work/ccattler/ccattler/test/e2e/vm-deploy`;
    - vmherd finds a project's VMs by the logical working directory: a copy elsewhere lists all three as
      `not created`, and so does the symlink under a plain `cd`, so both copies ran with
      `bash -o physical ./test/e2e/health_check.sh` (no `--env`, the default layout);
    - both end `HEALTH CHECK: PASS (0 warnings)`, exit 0, with Checks 1–10;
    - with timestamps removed, the only difference is one new line in Check 9:
      `Sending requests from cca-deploy-ctrl`. This is the same node as the old sender (`CTRL_NAME`), because
      the deploy inventory's `[workers]` lists `cca-deploy-ctrl` first.
- [x] 6.3 `.github/workflows/health-check.yml`: the job runs on `[self-hosted, e2e]` with `--env lan`, in the
  concurrency group `health-check-lan` with `cancel-in-progress: false`; the cron and `workflow_dispatch` stay
  (design.md D7). Verify: `TestHealthCheckRunsOnPushClusterRunner` passes.
  - Result: `.github/workflows/health-check.yml` runs on `[self-hosted, e2e]` with `--env lan`, group
    `health-check-lan`, `cancel-in-progress: false`; cron, dispatch, timeout and vmherd step kept.
    `TestHealthCheckRunsOnPushClusterRunner` passes.
- [x] 6.4 Docs for part 2:
  - design/graphs/CI_GRAPH.md: host table, trigger table (`health-check.yml` on `e2e`, the `e2e.yml` push default),
    the flow, and the changes section;
  - design/TESTING.md: the push-run paragraph, the health-check row and its later mention (y510p, `--env lan`, the
    skip rule).

  Verify: `grep -rn "health" design/graphs/CI_GRAPH.md design/TESTING.md` shows no remaining claim that the hourly
  check runs on m4800 or on the `deploy` runner.
  - Result: CI_GRAPH.md (host table, trigger table, flow, changes section) and TESTING.md (health-check row, E2E
    push paragraph, deploy-cluster health paragraph, OAT row, line 294 paragraph) updated;
    `grep -rn "health" design/graphs/CI_GRAPH.md design/TESTING.md` shows no remaining claim that the hourly check
    runs on m4800 or `deploy`.
- [x] 6.5 Main-session verification after the lead-developer hand-back, as in 3.4:
  1. Run 5.1, harness 5.2, shellcheck and lint.
  2. Read the diff against both added requirements and D6/D7.
  3. Look for missed cases, for example:
     - a STATE value with two words;
     - a VM listed in the inventory but missing from `vmherd status`;
     - `$GITHUB_STEP_SUMMARY` unset in a hand run.
  4. Record the findings here.

  Results (main session, 2026-12-14, on 04beee1 and then bad46656):
  1. Commands, each run here:
     - `go test ./integration/ -run 'TestE2EWorkflow|TestHealthCheckRuns' -count=1` → `ok`;
     - `gofmt -l integration` prints nothing; `golangci-lint run ./integration/...` → `0 issues.`;
     - `shellcheck -x test/e2e/health_check.sh test/e2e/health_check_vm_state.sh`: only SC2001 (style) at
       `health_check.sh:275`, the existing `sed 's/^/    /'`, which is unchanged since 421dc29;
     - harness 5.2: four PASS, `failures: 0`;
     - `openspec validate push-run-real-application --strict` is valid;
     - the hand run on m4800 is recorded under 6.2.
  2. The diff matches the requirements:
     - D5: `e2e.yml:81` falls back to `'whoami,wordpress'`; the header and the input description say so; the menu
       is unchanged.
     - D6:
       - `--env` picks `vm-deploy` with `deploy-inventory.ini`, or `vm-lan` with `lan-e2e-inventory.ini`; deploy is
         the default, and an unknown value or argument exits 1;
       - the state decision comes first, from one `vmherd status` capture, and the sourced
         `health_check_vm_state.sh` decides it;
       - the skip text matches design.md D6 word for word and goes to the job summary only when the variable is
         set;
       - Check 4 expects the number of `[workers]` hosts, and Check 8 warns only for those hosts;
       - Check 9 sends from the first expected agent node whose agent is active, and warns when there is none.
     - D7: `[self-hosted, e2e]`, `--env lan`, group `health-check-lan` with `cancel-in-progress: false`; cron,
       dispatch, the 5-minute timeout and the vmherd step are kept.
     - D8: the concurrency test takes e2e.yml's groups from the expression's quoted literals, as asked.
     - The VM names in `vm-lan/Herdfile` (cca-lan-ctrl, -worker-1, -worker-2) match the LAN inventory.
  3. Missed cases:
     - Two-word STATE: `read -r vm_name _ _ vm_state` gives the last variable the rest of the line, so `not created`
       and `shut off` count as stopped (harness listings). The VM parse that follows reads only NAME and IP and
       runs only once every VM is `running`.
     - A worker in the inventory that is missing from the listing: it is warned about, so the check fails. That
       goes beyond D6, but it is consistent with "expected agent nodes".
     - `$GITHUB_STEP_SUMMARY` unset: guarded with `${GITHUB_STEP_SUMMARY:-}` under `set -u`; the fake-vmherd run
       exits 0.
     - Workspace on y510p: vmherd finds a project's VMs by its working directory (6.2). `health-check.yml`
       checks out into the runner's per-repository workspace, the same directory e2e.yml uses, so it lists the
       VMs e2e.yml created. This is the same layout as on m4800 before.
     - When the HA set is up, `vm-lan` VMs are `not created`, so the check skips, which is the intended case. A
       single y510p runner runs one job at a time, so a check never runs during an E2E run.
  4. Findings:
     - **Fixed:** `design/TESTING.md:180` had a garbled sentence ("Its checks whose checks in …"). It went back to
       lead-developer and was fixed in bad46656.
     - **Recorded, not changed (Low):** Check 1 compares all reachable VMs (3 on LAN) with the expected agent
       nodes (2), so its log line "Only N/M VMs reachable" does not appear when one LAN worker is down. It is only
       a log line: Checks 4 and 8 still fail that case.

## 7. Part 2 on the testbed

- [x] 7.1 `e2e-run:push-wordpress`: the first code push after 6.1. Record its run ID, duration and the checked
  WordPress step.
  - Result (2026-12-14): push run **49342202264** (commit d71575e3, event `push`), success. It logs
    `Selected workloads: whoami wordpress`; the job ran 17:00:57–17:11:22 UTC, **10m25s**.
  - Checked WordPress step `Validating WordPress (VIP and gate)`:
    - `WordPress answers 200 through the nginx VIP 10.158.0.4:80 from cca-lan-worker-1`;
    - `WordPress answers 200 through gate wordpress.home.arpa on cca-lan-worker-1`;
    - then `All checks passed`.
    - It answered 200 instead of the 302 of 49330715410: the site's installation was finished between the runs,
      and its data stays on the NFS export. So the check's 200 branch ran.
  - Duration against the measured runs (`stage_times.sh`, from the job log):

    | Run | Setup | whoami | WordPress deploy | Common | WordPress checks | Total |
    |---|---|---|---|---|---|---|
    | 49330715410 (manual) | 2m19s | 29s | 1m45s | 1m56s | 1m15s | 7m51s |
    | 49342202264 (push) | 3m18s | 22s | 2m28s | 2m12s | 1m52s | 10m17s |

    - The binary build took 1m35s against 50s.
    - Ansible took 1m01s against 48s.
    - Every later stage was slower except whoami.
  - Curl errors: `exit status 28` ×7, all during the node-failure test right after `Stopped cca-agent on worker-1`,
    and `exit status 3` ×3. The two measured runs show the same: 28 ×8 and 3 ×3 each.
- [x] 7.2 `health-check:lan-scheduled`: one scheduled check on y510p passes. Record its run ID and runner.
  - Result (2026-12-16): scheduled run **49542785645** (`schedule`, commit e885d552), success. GitHub created it
    on 2026-12-15 at 12:43 UTC, and the job ran 2026-12-16 10:07:00–10:07:32 UTC on runner `y510p` (machine
    `debian`), step `./test/e2e/health_check.sh --env lan`:
    - Check 1: all three LAN VMs reachable; Check 4: `Alive nodes: 2/2`;
    - Check 5: mariadb 1/1, nginx 2/2, whoami 2/2, wordpress 2/2; Check 6: 7 running, 0 failed;
    - Check 8: `cca-lan-ctrl: server=active agent=inactive`, both workers `agent=active`;
    - Check 10: worker-1 2/2 and worker-2 5/5 containers;
    - `HEALTH CHECK: PASS (0 warnings)`.
  - Why the run waited 21 hours: testbed fault, not a product defect. The `y510p` runner service stopped on
    2026-12-15 at 09:22 UTC: GitHub's broker returned an Internal Server Error, then `Get next message failed with
    non-retryable error`. The listener exited with status 0, so systemd did not restart it. The user started it
    on 2026-12-16 (`sudo ./svc.sh start`), and the queued run started at 10:07 UTC. While the runner is down,
    the hourly check produces no result at all, so nothing reports the outage. Recorded only; no change made.
  - Earlier: no scheduled run yet (2026-12-14). GitHub created no scheduled run for the 16:18 or 17:18 UTC
    slots. The last scheduled run, 49325541562, was created 15:44 UTC for the 15:18 slot, while the job still
    ran on `deploy`.
  - Partial evidence: dispatched run **49358589033** (`workflow_dispatch`, commit d71575e3), success, job
    18:18:50–18:19:24 UTC on runner `y510p`, step `./test/e2e/health_check.sh --env lan`:
    - Check 1: all three LAN VMs reachable; control plane `cca-lan-ctrl`;
    - Check 4: `Alive nodes: 2/2`;
    - Check 5: mariadb 1/1, nginx 2/2, whoami 2/2, wordpress 2/2; Check 6: 7 running, 0 failed;
    - Check 8: `cca-lan-ctrl: server=active agent=inactive` is logged with no warning; both workers `agent=active`;
    - Check 9: `Sending requests from cca-lan-worker-1`;
    - Check 10: worker-1 3/3 and worker-2 4/4 containers; `cca-lan-ctrl: no debug address — skipping`;
    - `HEALTH CHECK: PASS (0 warnings)`.
  - Observation, not changed (it predates M312): Check 9 probes only the services listed in the status JSON's
    `.networking`. Here that is one entry, `mariadb (10.158.0.2:3306): TCP open`, and on m4800 one entry,
    `metadata-db`. The whoami, nginx and WordPress VIPs are not probed by Check 9.
- [x] 7.3 `health-check:lan-agent-down`, by the user on y510p:
  1. Stop `cca-agent` on one LAN worker.
  2. Run the check (by hand or dispatched). It fails and names that worker.
  3. Start the agent again.

  Record the run ID or the output.
  - Result (2026-12-14, the user's hand run on y510p as bojan, pasted into the session). Run from the runner's
    checkout `~/actions-runner/_work/ccattler/ccattler/test/e2e/vm-lan`:
    1. `vmherd ssh cca-lan-worker-2 -- sudo systemctl stop cca-agent`.
    2. `../health_check.sh --env lan` at 20:36 local time:
       - Check 8: `cca-lan-worker-2: server=inactive agent=inactive`, then
         `WARNING: cca-lan-worker-2 cca-agent not running`. The control node (`agent=inactive`) gets no warning.
       - Check 9: `Sending requests from cca-lan-worker-1`, then `mariadb (10.158.0.2:3306): unreachable`, then
         `WARNING: 1 endpoint(s) unreachable`. MariaDB runs on worker-2.
       - Check 10: `cca-lan-worker-2: debug API unreachable at https://192.168.100.52:9771 — skipping`.
       - Result: `HEALTH CHECK: FAIL (2 warning(s))`, `exit 1`. Check 4 still read `Alive nodes: 2/2`: the run
         came seconds after the stop, before the node's heartbeat expired.
    3. `vmherd ssh cca-lan-worker-2 -- sudo systemctl start cca-agent`.

## 8. Closing checks

- [x] 8.1 Lint and unit tests:
  - `gofmt -l integration/` prints nothing;
  - `golangci-lint run ./integration/...` reports 0 issues;
  - `shellcheck` passes on every changed script;
  - `go test ./... -count=1` passes;
  - `openspec validate push-run-real-application --strict` passes.
  - Result (main session, 2026-12-14, on f9d1f6ae):
    - `gofmt -l integration/` prints nothing;
    - `golangci-lint run ./integration/...` → `0 issues.`;
    - `go test ./... -count=1` exits 0, with 20 packages `ok`, 0 `FAIL` and 2 without test files;
    - `openspec validate push-run-real-application --strict` is valid.
    - shellcheck on the changed scripts (`health_check.sh`, `health_check_vm_state.sh`, `wordpress_checks.sh`):
      - `shellcheck -x -S warning` exits 0.
      - At default severity only SC2001 (style) remains, at `health_check.sh:275` (`sed 's/^/    /'`, a line M312
        did not change). The base version (bacd18f6) shows the same note plus two SC2034 warnings (`REPO_DIR` and
        `VM_IP_MAP` unused); M312's code now uses both.
      - No workflow shellchecks these scripts.
- [x] 8.2 Independent review: `code-reviewer` (Opus, effort high) on the milestone diff, against this change's
  design and checklist. It runs the new tests on the base commit and confirms they fail there. At most two rounds; the
  main session stops after each round and waits for the user's go. Each finding is recorded as fixed or rejected,
  with one line of reasoning. No `security-audit`: no auth, secrets, enrollment or network-facing product change.
  - Round 1 (2026-12-14, on `bacd18f6..a4b4c8ea`): **APPROVE, no finding met the admission criteria.**
    - Base check:
      - In a worktree at 421dc295 with the HEAD test file, both new tests fail;
      - `TestE2EWorkflowPushDefaultIncludesWordPress` fails at :288 (push default `"whoami"` does not name
        `"wordpress"`);
      - `TestHealthCheckRunsOnPushClusterRunner` fails at :314 (`[self-hosted deploy]` lacks `e2e`), :317 (uses
        `deploy`), :322 (no workflow-level group) and :334 (`cancel-in-progress` nil);
      - at HEAD both pass. Output: the reviewer's scratchpad file `base-test-output.txt`, which I read.
    - Checked without findings:
      - the VM-state decision, with its own harness (all running, two-word states, mixed, empty, and a vmherd
        error on stderr giving an empty listing that fails);
      - the `[workers]` awk (3 expected nodes on deploy, 2 on LAN);
      - Checks 4/8/9 on both layouts;
      - the workflow group, disjoint from every `baremetal-e2e*` group;
      - the shared runner workspace and the vmherd project path;
      - the WordPress sender's argument shifts;
      - the NFS variable names against the `nfs-client` role and `cca-agent.service.j2`.
    - Codex adversarial review did not run: its account is over its usage limit until 2026-12-18. Not a finding;
      a Codex pass on this diff after that date is the user's call.
- [x] 8.3 Patterns review: a separate `code-reviewer` run checks the diff against design/Anti-pattern.md and its
  references. Each finding is recorded as fixed or rejected.
  - Round 1 (2026-12-14, same diff without `openspec/` and `milestones.md`): **APPROVE with minor changes.** Shell
    scripts, workflows and inventory clean. Three findings in `integration/e2e_workflow_test.go`, each checked in
    the code and attributable to M312 (c6882e79, part 1; ea5a6973, part 2):
    1. The block "read the workflow, `yaml.Unmarshal`, `Fatalf("%s does not parse")`" appears 4 times (:161,
       :271, :299, :302). This breaks the rule that a pattern used in 3 or more places becomes a shared helper.
       **Open: to be fixed** with one parse helper, if the user gives the go.
    2. Two more partial structs for one workflow document: `githubDispatchWorkflowFile` (part 1) and
       `githubConcurrencyWorkflowFile`, with its own job type carrying `RunsOn` (:246–253), sit beside
       `githubWorkflowFile` and `githubWorkflowJob`. **Open: recorded only**, or folded into item 1's fix if the
       user prefers.
    3. The input name `"workload"` is a raw literal twice (:164, :170). The list `{"whoami", "wordpress"}` (:286)
       repeats what `e2eWordPressWorkloadChoice` already says. **Open: recorded only**, small.
  - User go, 2026-12-14 ("Yes"): finding 1 goes to `lead-developer` to fix, as one test-only commit. Findings 2 and
    3 stay recorded only, as recommended; the go did not ask to fold them in. Not a second review round: the fix is
    a test-only refactor that changes no assertion. The main session verifies it itself.
  - Finding 1 **fixed** in 8383861a (`lead-developer`): `parseProjectWorkflow` (`e2e_workflow_test.go:157`)
    replaces the 4 blocks (:170, :277, :303, :304). Main-session check (script `verify_parse_helper.sh`):
    - the commit touches only `integration/e2e_workflow_test.go` (14 lines in, 14 out);
    - the diff removes only the 4 parse blocks; every assertion, message, test name and type is unchanged;
    - `gofmt -l integration/` prints nothing; `golangci-lint run ./integration/...` → `0 issues.`;
    - `go test ./integration/ -run 'TestE2EWorkflow|TestHealthCheckRuns' -count=1` → ok;
    - the fixed test file still fails against the old workflows, in throwaway worktrees (removed afterwards):
      - at bacd18f6: all three M312 tests fail (:176 menu, :292 push default, :314/:317/:322/:334 health check);
      - at 421dc295: the two part 2 tests fail at the same lines.
  - Findings 2 and 3: recorded only (user go above).
- [x] 8.4 Closing run: a full Deploy Testbed run (M231 rule), with `wordpress` among its workloads (design.md D4).
  Its job summary says `full run`. Record its run ID and the WordPress result on the deploy layout.
  - **Closed 2026-12-16 on run 49369796679, without `wordpress` (the user, "B"; design.md "Decisions recorded
    during apply").**
    - That run is the full run on e885d552: success, `run_kind=full`, no check skipped, replay 51 / 0 / 0
      (details below).
    - The commits after e885d552 only change records: bbe517f2, ced2cf77 and 558f908f touch only tasks.md and
      milestones.md.
    - The WordPress result on the deploy layout is not recorded: the deploy cluster has no room for it (run
      49372633983 below). That case is not covered.
  - Run 49366664827 (workflow_dispatch, eb7cddd9, 2026-12-14 18:58–19:11 UTC): success. `run_kind=full`, no check
    skipped, replay 51 passed / 0 failed / 0 skipped. **Does not close 8.4:** its workload input was the default
    `airflow,whoami,whoami-multiport,gate-tls`, without `wordpress`, and the log has no WordPress line. A full run
    with `airflow,whoami,whoami-multiport,gate-tls,wordpress` is still needed.
  - Push runs on eb7cddd9:
    - E2E 49366563976: success, job 18:57:46–19:05:57 UTC (8m11s, second push sample after 7.1's 10m25s).
      WordPress answers 200 through the VIP 10.223.0.4:80 from cca-lan-worker-1 and through the gate.
    - Trivy, Pages, CodeQL: success.
    - Test 49366563811: **failure.** `TestStatefulServiceThreeInstancesOrderedStartup` timed out after 50.03 s
      waiting for "postgres-0 created".
      - Classified as the known intermittent defect M293: the same Go code, except the test-only parse helper, passed
        in Test 49342201997 on d71575e3, and M312 changes no product Go code.
      - Recorded in milestones.md Phase 293, not rerun.
  - Run 49369796679 (workflow_dispatch, e885d552, 19:13–19:25 UTC): success, `run_kind=full`, no check skipped,
    replay 51 / 0 / 0. **Does not close 8.4 either:** the log shows `WORKLOAD_INPUT:
    airflow,whoami,whoami-multiport,gate-tls`, which is the default again. The workflow passes `inputs.workload`
    straight through (deploy-testbed.yml:103), so the dispatch itself carried the default.
  - Push runs on e885d552 (docs only since eb7cddd9): Test 49369745976 success, so the M293 test passed on the
    same code; Trivy, Pages and CodeQL also passed.
  - Run 49372633983 (workflow_dispatch, e885d552, 19:26:55–19:33:55 UTC): **failure.** Workload input
    `airflow,whoami,whoami-multiport,gate-tls,wordpress`, `run_kind=full`. Step "Deploy cluster" stopped with
    "No convergence progress for 120s — stuck at 18/21 (failed at wordpress)"; the replay did not run.
    - Cause: the deploy cluster is out of capacity. Each VM has 2 CPUs and 4096 MB (agent capacity 2000m /
      3142Mi, test/e2e/vm-deploy/Herdfile). After the first four workloads and mariadb plus one WordPress, the
      scheduler logs cca-deploy-ctrl at 92 % CPU, cca-deploy-worker-1 at 100 % CPU and cca-deploy-worker-2 at
      99 % memory. The three missing instances, nginx ×2 (250m, 128Mi) and wordpress ×1 (500m, 512Mi), fit on no
      node and stay `pending` with no node (kept cluster, `cca get instances`, 2026-12-14 ~19:45 UTC).
    - Classified as a testbed fault: the scheduler correctly leaves the instances unplaced, and the convergence
      check fails correctly. The menu option with `wordpress` has existed since M231 (3b581e92); no M312 change
      touches placement or the deploy VMs. What to change goes to the user.
    - Seen on the way, not caused by M312: the pending instances show no reason (open bug M261), and
      `cca get nodes` shows 2000m/2000m CPU and 3142Mi/3142Mi memory available on every node while the
      scheduler counts them 72–100 % allocated.

## Workflow follow-up

- Release with `scripts/release.sh M312 <version>`, then archive the change and sync its specs into
  `openspec/specs/deploy-test-runs/`.
