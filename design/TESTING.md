# CCattler Test Plan

2028 test functions across 19 packages (counted 2026-11-11 with `go test ./... -list '.*'`). Every milestone lists its test scenarios in its checklist in [milestones.md](../milestones.md), and is verified by unit tests plus a deploy-cluster or e2e run.

## How to Run

```bash
go test ./...                          # all tests
go test ./integration/ -v              # integration tests only
go test ./... -run TestVolumeSurvives  # single test by name
go run ./cmd/cca/ demo-storage         # live demo with volume migration
go run ./cmd/cca/ readiness            # test suite across 16 areas, readiness report
./test/e2e/cluster_test.sh --env lan   # e2e on the bridged LAN VMs (from testbed-100.77)
```

## Test Layers

| Layer | Where | Runs in |
|-------|-------|---------|
| Unit | `*_test.go` next to the code | `test.yml` on every push and pull request (`go test -race -short ./...`) |
| Unit with the etcd tier (contract suites against a real etcd, etcd-only tests) | `*_test.go` with `//go:build etcd_integration`; harness `store/etcdtest` | `test.yml` `test` job: installs pinned etcd v3.5.16, runs `go test -race -short -count=1 -timeout=10m -tags etcd_integration ./...` (a superset of the row above); `lint` job also runs `golangci-lint run --build-tags etcd_integration` |
| Unit with an untagged test-support package (M326: `types/volumetest`, which writes a whole volume record for tests) | `*_test.go`; the package carries no build tag so its importers stay in `go test ./...` | `test.yml`; the guard `types/volumetest/volumetest_guard_test.go` fails when a production file imports the package or a release executable (the `go build` lines of `release.yml`, tags included) depends on it; exception text: design/Anti-pattern.md "No Dead Code" |
| Integration (simulated runtime, in-memory store) | `integration/` | `test.yml`; auth and security subsets also in `auth-test.yml`, `security-test.yml` |
| Chaos (failure injection, convergence) | `chaos/`, `cca chaos`, `cca benchmark` | `test.yml` (unit tests); commands run by hand |
| E2E on the LAN VM cluster | `test/e2e/cluster_test.sh --env lan` (includes `gate_tls_checks.sh`) | `e2e.yml` (runner label `e2e`), manual dispatch |
| Extended and upgrade E2E (still the default `--env test`, the retired bare-metal nodes) | `test/e2e/cluster_test.sh --extended`, `--from-release --upgrade` | `e2e-extended.yml`, `upgrade-test.yml` (runner label `e2e`), manual dispatch |
| E2E on the deploy cluster (Airflow and heavy workloads) | `test/e2e/cluster_test.sh --env deploy` | `deploy-testbed.yml` (runner label `deploy`), manual dispatch |
| Placement and tenant quota (12 scenarios, deploy cluster) | `test/e2e/placement_test.sh` | by hand; no workflow runs it |
| HA failover on the `vm-ha-lan` set (testbed-100.77) | `HA_VM_SET=lan HA_VMHERD_DIR=… test/e2e/vm-ha/ha_test.sh` | `e2e-ha.yml` (runner labels `e2e` + `ha`), manual dispatch; refuses to run while the e2e set is up |
| HA failover on the retired bare-metal nodes | `test/e2e/baremetal_ha_test.sh` | by hand; no workflow runs it |
| Push cluster health (LAN VMs) | `test/e2e/health_check.sh --env lan` | `health-check.yml`, hourly, on the `e2e` runner (M312) |

## Contract suites

**The rule** (M304, CLAUDE.md): a component with replaceable implementations has one contract suite. It runs against
every implementation production can select, taken from the production wiring, never from a hand-kept list; it checks
externally observable guarantees, because two implementations can agree and both be wrong.

**The store suite** is `TestStoreContract` (`store/contract_test.go`, cases also in `contract_watch_test.go` and
`contract_lease_test.go`; spec `fact-store-contract`). Every case runs as `TestStoreContract/<backend>/<case>` on a
fresh store of each harness: `memory` always, `etcd` with the `etcd_integration` tag (`contract_etcd_test.go`, one
etcd per case from `store/etcdtest`). `TestStoreContractCoversEveryBackend` (tagged) fails when `store.Backends()` and
the harnesses differ. A harness declares whether its backend has leases; the lease cases run on the matching side.

**Known gaps** are entries in `store/contract_gaps_test.go`: backend, case, milestone and reason. The case still runs
and must fail; its log names the milestone. When the gap closes, the suite fails until the entry is removed
(`TestStoreContractKnownGapsAreStrict`). Entries are validated against `store.Backends()` and the case table. No gap
is open: M305 closed the last ones (the overflow marker on an idle store).

**Watch consumers** (M305 D6): `store/TestEveryProductionWatchConsumerIsClassified` finds, by Go AST, every production
point that acquires a store watch, directly or through a helper returning `<-chan store.Event`, and fails on one its
inventory does not list as `incremental`, `trigger-only` or `API stream` with an owner and a behavioural test. It also
checks the "Watch consumers" table in `design/graphs/CALL_GRAPH.md` against the inventory.

**Running the etcd tier locally:** download the pinned etcd release (v3.5.16, the version the deploy cluster runs;
URL and SHA-256 in `.github/workflows/test.yml`), then

```bash
ETCD_BIN=/path/to/etcd go test -race -short -count=1 -tags etcd_integration ./...
ETCD_BIN=/path/to/etcd go test -tags etcd_integration ./store/ -run 'TestStoreContract/etcd/'
```

`TestSchedulerSnapshotReadSizeAtScale` (`integration/snapshot_read_size_test.go`, M265 D6 measurement) is built
only without the race detector (`etcd_integration && !race`): its simulated cluster never converges under `-race`.
CI runs it in its own `test` job step,
`go test -count=1 -timeout=5m -tags etcd_integration -run '^TestSchedulerSnapshotReadSizeAtScale$' ./integration/`.

`ResyncAfterCompactionConverges` on etcd also runs 10 times without `-race` in its own step (M305),
`go test -count=10 -timeout=5m -tags etcd_integration -run '^TestStoreContract$/^etcd$/^ResyncAfterCompactionConverges$' ./store/`.
Its writer is unlimited, and the race detector slows the writer enough that a regression of etcd's watch-burst
handling never shows under `-race` (on the M305 base it failed 7 of 20 runs without `-race`, none with it).

Without `ETCD_BIN` the harness uses `etcd` on `PATH`; with neither, tagged tests fail with a message naming
`ETCD_BIN` (they never skip). Each test gets its own etcd on loopback ports and a temporary data directory.

## Examples

The `examples/` directory contains working `.cca` configs — one per feature area. Each can be applied with `cca apply`, and all are validated by `TestAllExamplesParseAndApply`.

| File | Features Demonstrated |
|------|----------------------|
| `basic.cca` | Single service, 3 instances, exposed port, resources |
| `multi-service.cca` | Two services, different instance counts and resources |
| `health-checks.cca` | HTTP health probe with path, TCP health probe, intervals |
| `distributed.cca` | 6 instances spread across 3 nodes, failure recovery |
| `networking.cca` | VIPs, DNS, load balancing across 2 services |
| `storage.cca` | Persistent volume, service-to-volume binding, migration |
| `web.cca` | Process runtime (sleep command as image) |
| `web-container.cca` | Container runtime with SSI hostname display |
| `autoscaling.cca` | Horizontal/vertical/event-driven scaling policies |
| `zabbix.cca` | Monitoring integration with Zabbix |
| `rolling-update.cca` | Update strategy, disruption budget, health-gated rollout with automatic rollback |
| `auth.cca` | Roles, groups and grants (capabilities with scopes) |
| `airflow.cca` | Apache Airflow CeleryExecutor stack with PostgreSQL and Redis |
| `reference.cca` | **All DSL constructs** — annotated config reference (every block, every field, with comments) |

## Known Gaps

Scenarios not yet tested. Triaged 2026-11-11; the open items are tracked in [milestones.md](../milestones.md) under "Test gaps".

| Area | Scenario | Priority |
|------|----------|----------|
| DSL | `cca apply` accepts an undefined volume reference and duplicate service/volume names; only `cca lint` reports them | Should |
| Storage | Two services mounting the same exclusive volume (only the provider-level attach conflict is tested) | Should |
| Storage | Delete desired volume while attached (the provider refuses it in `TestDeleteVolumeWhileAttachedReturnsError`; the controller's cleanup is tested only for an available volume) | Could |
| Networking | VIP pool exhaustion: allocation is highest octet + 1 with no upper bound and no reuse of freed addresses | Should |
| End-to-end | Full lifecycle in one test: deploy → scale → update image → rollback (each step is tested separately) | Could |

## E2E Test Infrastructure

Two separate clusters, on separate hosts to avoid resource contention:

### E2E cluster (bridged LAN VMs on testbed-100.77)

Three vmherd VMs (Debian cloud image) on testbed-100.77, attached to the host bridge `br1` with vmherd bridge mode (vmherd >= 0.4.0), so they sit directly on the LAN like bare-metal nodes. Herdfile: `test/e2e/vm-lan/Herdfile`; inventory: `deploy/ansible/lan-e2e-inventory.ini`; values: `test/e2e/e2e-lan.ccv`. Layout matches the old bare-metal e2e cluster: the control-plane node runs no agent.

The cluster's volumes are on testbed-100.77's NFS export (`/srv/exports/cca-volumes`), mounted on every node.

| VM | IP | Role | Resources |
|----|-----|------|-----------|
| cca-lan-ctrl | 192.168.100.50 | etcd + controlplane | 4096 MB / 2 vCPU |
| cca-lan-worker-1 | 192.168.100.51 | worker | 3072 MB / 2 vCPU |
| cca-lan-worker-2 | 192.168.100.52 | worker | 3072 MB / 2 vCPU |

- Addresses are static (cloud-init), from the range 192.168.100.50–.60 reserved for e2e VMs; keep that range outside the router's DHCP pool. Gateway and DNS are the LAN router (192.168.100.1), the host's upstream resolver — the host's own resolv.conf points at a 127.0.0.1 local resolver the VMs cannot use.
- Images come from the `registry:2` container on testbed-100.77 (`192.168.100.77:5000`). It is not a pull-through
  cache, and nothing in the repo seeds it: an image missing there leaves instances in `image-pull-backoff`. It holds
  airflow, mariadb, netshoot, nginx, postgres, redis, whoami, wordpress and the two zabbix images.
- **Seeding the WordPress images (M312, by hand, 2026-12-14).** On testbed-100.77, as the user with sudo; the
  same commands `scripts/setup-deploy-host.sh` uses on m4800:

  ```bash
  sudo docker ps --filter name=registry --format '{{.Names}} {{.Image}} {{.Ports}}'   # the registry runs
  sudo docker pull mariadb:11 && sudo docker tag mariadb:11 127.0.0.1:5000/mariadb:11 \
    && sudo docker push 127.0.0.1:5000/mariadb:11
  sudo docker pull wordpress:6-apache && sudo docker tag wordpress:6-apache 127.0.0.1:5000/wordpress:6-apache \
    && sudo docker push 127.0.0.1:5000/wordpress:6-apache
  ```

  Check from any LAN host: `curl -s http://192.168.100.77:5000/v2/_catalog` lists `mariadb` and `wordpress`, and
  `/v2/mariadb/tags/list` and `/v2/wordpress/tags/list` hold `11` and `6-apache`. Seeded on 2026-12-14:
  - `mariadb:11` `sha256:500be3adf5b9abd1be0eadc05810659d5fc7f0d6c6b630b7d0e2fcb38dbf50fe`;
  - `wordpress:6-apache` `sha256:538c48f8b3f5315351cd79b71ac22292f9887e7ad06dbab8b415b0ca45761ea3`.

  The tags float on Docker Hub. The registry keeps this copy until the steps are run again.
- **NFS export for the volumes (M312, by hand, 2026-12-14).** On testbed-100.77, as the user with sudo.
  `nfs-kernel-server` was already installed for an older export, which was removed on 2026-12-16.

  ```bash
  sudo apt-get install -y nfs-kernel-server
  sudo mkdir -p /srv/exports/cca-volumes
  sudo chmod 0777 /srv/exports/cca-volumes
  opts='rw,sync,no_subtree_check,no_root_squash'
  # Append once; check /etc/exports before running this line again.
  echo "/srv/exports/cca-volumes 192.168.100.50($opts) 192.168.100.51($opts) 192.168.100.52($opts)" \
    | sudo tee -a /etc/exports
  sudo systemctl enable --now nfs-server
  sudo exportfs -ra
  ```

  - **Who can mount it:** only the three cluster VMs can mount it. The HA set (.53–.56) uses no NFS.
  - **Why `no_root_squash`:** the agents run as root and must be able to change the owner of volume directories
    (MariaDB needs this). The server trusts client addresses (AUTH_SYS), which is accepted for test data.
  - **Check:**
    - on testbed-100.77, `sudo exportfs -v` lists `/srv/exports/cca-volumes` once for each of .50, .51 and .52,
      with `rw`, `sync`, `no_subtree_check` and `no_root_squash`;
    - from another LAN host, `rpcinfo -p 192.168.100.77` lists `nfs` (versions 3 and 4) and `mountd`;
    - in every LAN run, the Ansible play "Mount NFS storage on all nodes" mounts the export at
      `/mnt/nfs/cca-volumes`. It fails the run if any VM cannot mount it.
  - **The data is kept between runs.** `cluster_test.sh` wipes only `/var/lib/cca/volumes` (M235). Each volume is a
    directory on the export, named after the volume.
  - **MariaDB's database** lives in `wordpress-db`. It was set up with the passwords in
    `~/.cca-test/wordpress-secrets.env`, which is in the runner user's home on testbed-100.77. Keep that file. If it
    is lost, reset the database while no run is in progress: on testbed-100.77, run
    `sudo rm -r /srv/exports/cca-volumes/wordpress-db`. The next run creates new passwords and a new database.
- **The runner service restarts on its own.** The service that `svc.sh` creates has no `Restart=` line. On
  2026-12-15 the runner's listener stopped after "Get next message failed with non-retryable error" and exited
  with code 0, so systemd left it dead until it was started by hand (M312 task 7.2). Applied on 2026-12-16. On
  testbed-100.77, as the user with sudo:

  ```bash
  unit=actions.runner.boyadzhievb-ccattler.y510p.service
  sudo mkdir -p "/etc/systemd/system/$unit.d"
  printf '[Service]\nRestart=always\nRestartSec=60\n' | sudo tee "/etc/systemd/system/$unit.d/restart.conf"
  sudo systemctl daemon-reload
  ```

  - **Check:** `systemctl show -p Restart -p RestartUSec "$unit"` prints `Restart=always` and `RestartUSec=1min`.
    These steps do not restart the running runner.
  - `svc.sh uninstall` leaves the drop-in directory, so a runner installed again under the same name keeps it.
  - The deploy host's runner has the same override: design/deploy-host.md, "Runner".
- VMs stay running after a run (failed runs keep them for inspection); destroy with `cd test/e2e/vm-lan && vmherd destroy`.

Run: `./test/e2e/cluster_test.sh --env lan` (workflow `e2e.yml`, runner label `e2e` on the testbed-100.77 runner; runs on every code push and by hand; every run runs the cluster test; a push deploys `whoami,wordpress` (M312, user decision 2026-12-14; the manual `workload` menu offers the same choice), and WordPress's volumes are on the NFS export of testbed-100.77. WordPress's checks in `wordpress_checks.sh` send every request, the VIP one and the gate one, from the first node with an active agent, because the LAN control node runs no agent)

### Deploy cluster (libvirt VMs on m4800)

Long-lived 3-node cluster on m4800 (192.168.100.71, 31 GB), managed by vmherd. Runs Airflow and other heavy workloads. Host setup, requirements and a manual step-by-step deployment: [deploy-host.md](deploy-host.md).

| VM | IP | Role | RAM |
|----|-----|------|-----|
| cca-deploy-ctrl | 192.168.124.10 | etcd + controlplane + worker | 4 GB |
| cca-deploy-worker-1 | 192.168.124.20 | worker | 4 GB |
| cca-deploy-worker-2 | 192.168.124.30 | worker | 4 GB |

VM state: `test/e2e/vm-deploy/.vmherd/`. Health check of this cluster, by hand only: `./test/e2e/health_check.sh` (default `--env deploy`). The hourly cron (`health-check.yml`) checks the LAN cluster instead: `./test/e2e/health_check.sh --env lan` on the `e2e` runner of testbed-100.77, in its own concurrency group `health-check-lan` (never cancels an E2E run). Expected agent nodes are the inventory's `[workers]` hosts; the Check 9 requests come from the first of them with an active agent. When every VM is stopped, the check ends successfully and its job summary says it was skipped because all LAN VMs are stopped; when only some are stopped, or none is listed, it fails (`test/e2e/health_check_vm_state.sh`).

#### Check groups and narrowed runs (M231)

`cluster_test.sh` always runs the quick checks: Phase 69 runtime inspection, API authorization, VIP rules and cross-node DNS, HTTP through the VIP, the cross-node path, backend churn, and the final status and stability check. The slow groups can be skipped with `--skip-checks <group>[,<group>…]`; the names are defined once in `test/e2e/check_groups.sh`:

| Group | What it does | Time (run 43876417058) |
|---|---|---|
| `node-failure` | stops the agent on worker-1, VIP must keep serving; then `deploy-run:disabled-node-after-agent-restart` (M370) `deploy-run:network-before-init` (M372), `deploy-run:extra-node-address` (M375) and, in the deploy cluster only, `deploy-run:agent-restart-traffic` (M379) `deploy-run:egress-after-flush` (M376) `deploy-run:long-stop-holds-up-nothing` and `deploy-run:unstarted-container-holds-up-nothing` (M381) | 44 s plus about 2 min, plus about 3 min, plus some seconds, plus about 2 min, plus about 2 min (the second M381 check, measured on cca-iso) |
| `multiport` | whoami-multiport per-port VIP rules and cross-node traffic | 3 s |
| `warmzero` | scale to zero and cold start (warmzero workload) | — (not in the default workloads) |
| `gate-tls` | gate TLS T1–T19 (T19 = `deploy-run:gate-cert-not-client`, M280: a gate certificate, and a ClientAuth certificate minted from the gate CA on the control node, are refused as clients at the handshake by etcd and the API, judged by the peer certificate alert that `openssl s_client` reports after verifying the server (M287); T12's cca-server restart also runs `deploy-run:user-token-survives-restart`, M283: an `e2e-admin` user token works before and after it) | 1 min 20 s |

`deploy-run:volume-survives-recreation` (M316, Step 5.19, `volume_recreation_checks.sh`) is not a group: it runs
whenever `airflow` is in the workload set, so in every full run, and no form option skips it. On airflow's
`redisdata` volume (`type local`, mounted at `/data`) it proves that: the volume, looked up by name in `cca get volumes`,
is recorded `attached`, on the instance's node, naming that instance (M326: after `cca restart` the record names the
replacement), and its host path is the source of the container's bind mount at `/data` (read
from the containerd spec of `redis-<id>` on that node); a marker written
with `cca exec` is in that host path; after `cca restart` the stateful `redis` keeps its ID (`redis-0`, M336; a different ID fails the
check) while its container runtime identity (the containerd `CreatedAt` plus the task PID) changes, proving
recreation (otherwise the check fails after 180 s); the recreated container binds the same path and reads the marker
back; then the marker is removed. The decision logic has an offline self-test, `volume_recreation_checks_selftest.sh`. Instance status or an application answer alone does not pass it.
The record assertion runs before and after the restart; on a build without M326 it fails on `redisdata` (the record
says `available` or names a replaced instance), which is the bug the check now sees.

**Exclusive volumes and clean database shutdown (M358, Steps 3.7 and 5.20, `exclusive_volume_checks.sh`)** run under the same
condition; no form option skips them. **Not yet validated there:** the steps are in the script, but no Deploy Testbed run has executed
them; so far their functions ran on cca-iso only. Before anything is watched, every running agent and the server must
be the program this run built (sha256 of the process's own file).
- `deploy-run:exclusive-volume-no-overlap`: `exclusive_volume_watch.py` records from containerd's events and task lists, in every
  namespace of every node, which containers ran with which host paths mounted, from before the first workload to the end. No two
  may have run at the same time on one exclusive volume, on one node or on two. CCattler's own records are only used for the list
  of exclusive volumes and their paths. Missing evidence fails too: a broken event stream, a pause, an unreadable container.
- `deploy-run:database-clean-shutdown`: what PostgreSQL itself says at its next start, "database system was shut down at" or "was
  interrupted" / "not properly shut down". A container restart alone says nothing about it.
- The steps: a throwaway PostgreSQL (`workloads/exclusive-volume-check.cca`, not stateful, so replacements get new IDs) is restarted,
  rolled out, given an image that is never ready until it is rolled back, and killed; then Airflow's `metadata-db` is restarted with
  its clients connected. The node-failure group and the Redis restart happen under the watch as well.
- Both prove in the same run that they can fail: two containers are started on one directory on purpose, and the kill must be seen
  as unclean. On cca-iso the program from before M358 fails both. Self-test: `exclusive_volume_checks_selftest.sh`, in CI through
  `TestE2EExclusiveVolumeJudgementReadsTheEvidence`.

**Same ID after an agent crash (M360, Step 5.21, `container_network_checks.sh`)** runs after them under the same condition.
**Not yet validated there:** no Deploy Testbed run and no cluster run has executed it.
- `deploy-run:same-id-after-agent-crash`: on a node that runs a stateful and a stateless instance, the agent is killed, then both
  containers' processes, and the agent is started again. Both must run in new containers under their IDs and with their IP
  addresses, the node's network namespaces must equal its containers, and every address must be a container's or a placed
  instance's. Self-test: `container_network_checks_selftest.sh`, in CI through
  `TestE2EContainerNetworkJudgementReadsTheEvidence`.

**A disabled node stays disabled (M370, Step 5.11b, `node_state_checks.sh`)** is part of the `node-failure` group and runs
whenever `whoami` is deployed. **Not yet validated there:** no Deploy Testbed run and no cluster run has executed it.
- `deploy-run:disabled-node-after-agent-restart`: worker-1 is disabled, its agent restarted and two more `whoami`
  instances asked for. The node must still be `disabled` and `alive`, run the instances it ran and no other. It is
  enabled again on every way out, also after a failure. Self-test: `node_state_checks_selftest.sh`, in CI through
  `TestE2ENodeStateJudgementReadsTheEvidence`.

**A node's network does not wait for its instances (M372, Step 5.11c, `network_start_checks.sh`)** is part of the
`node-failure` group and runs whenever `whoami` is deployed. Run on cca-iso on 2026-12-27: it fails with the build from
before M372 and passes with M372. **Not yet validated in a Deploy Testbed run.** When a run on any cluster reports
`process did not end within 10s after SIGKILL`, read the node's kernel log first
([kernel-crashes-cca-iso.md](plans/kernel-crashes-cca-iso.md)).
- `deploy-run:network-before-init`: a throwaway service (`workloads/network-start-check.cca`) with the init step
  `sleep 75` is applied, and the agent of its node is restarted while the step runs. That node must then reach a
  `whoami` container on another node by its own address and through the `whoami` service address, with an answer that
  names that container. New connections go to an instance at random (M373), so one round makes up to five new
  connections to the service address and stops at the first answer from the other node, or at the first connection
  without any answer.
  1. Within 15 s of the restart, whether or not the init step runs yet; all rounds share that limit, and an answer
     after it fails also when its round began before it. On failure the check first waits for the instance to run (its
     init step over, at most 180 s) and asks again for up to 15 s, and the message says whether the network answered
     then (waited for the init step) or not (network down);
  2. again while the restarted agent's init step runs (its process younger than the restart), which it waits for at
     most 120 s; the rounds there share 15 s from when the step is seen to run. The message tells a step that did not
     begin, a step that ended before the answer (both not proven) and a network lost while the step ran;
  3. then 12 single connections, each more than one second after the last: at least two instances must answer. Rules
     that count their turns start again at every agent pass and fail this. With fewer than two running `whoami`
     instances it fails as not proven.

  Every failure after the restart prints which address answered each request and the node's firewall rules (with eBPF
  it says that they are in BPF maps). The service is scaled to 0 on every way out. Self-test:
  `network_start_checks_selftest.sh`, in CI through `TestE2ENetworkStartJudgementReadsTheEvidence`.

**An extra address does not cut a node off (M375, Step 5.11d, `extra_address_checks.sh`)** is part of the
`node-failure` group and runs whenever `whoami` is deployed. It passed in E2E run
52557262334 (nftables) and full Deploy Testbed run 52557333862 (eBPF).
- `deploy-run:extra-node-address`: with connections open from worker-1 to a `whoami` container on another node (by its
  own address and through the service address), `192.0.2.77/32` is added to `lo` of worker-1. Those connections must go
  on. Then new ones are made to the same two, from the node and from the network namespace of a container on it, and
  `whoami` must report the first address of worker-1's container subnet as the client. The address is removed on every
  way out, also when the run is interrupted. No agent restart. The container is one whose network namespace exists on
  worker-1 and has the address the status gives: the status can call an instance `running` that has no container (M379).
  Without one the check fails as not proven. Self-test: `extra_address_checks_selftest.sh`, in CI
  through `TestE2EExtraAddressJudgementReadsTheEvidence`.

**An instance reaches itself (M384, Step 5.11d2, `service_reaches_itself_checks.sh`)** is part of the `node-failure` group
and runs whenever `whoami` is deployed. Run by hand on cca-iso (2027-01-01, eBPF, nftables and iptables): fails before M384,
passes with it. Passed in E2E run 53150619856 (nftables) and in the full Deploy Testbed run 53151803333 (eBPF).
- `deploy-run:service-reaches-itself`: from the network namespace of a `whoami` instance on a node, the service address is
  called until every running instance has answered, at most 60 times and for at most 40 s, then `127.0.0.1` and the
  instance's own IP. It fails when a call has no answer, and names each instance that never answered, the calling one as
  such. It fails as not proven with fewer than two running instances, or without an instance on the node whose network
  namespace exists. It changes nothing and restarts nothing. The calls use `ip netns exec`, so they stay in the host's
  cgroup, where the eBPF connect hook is reached. `run_service_reaches_itself_check <node>` takes the node, so it can be
  run on a node of any data plane; `cluster_test.sh` passes the node of a running `whoami` instance. Self-test:
  `service_reaches_itself_checks_selftest.sh`, in CI through `TestE2EServiceReachesItselfJudgementReadsTheEvidence`.

**An agent restart breaks no new connection (M379, Step 5.11e, `agent_restart_traffic_checks.sh`)** is part of the
`node-failure` group and runs whenever `whoami` is deployed, in the deploy cluster only: its connections come from the
control node, which has to run an agent that is neither of the two workers. It passed in full Deploy Testbed run
52828894099 (0 of 450 connections failed).
- `deploy-run:agent-restart-traffic`: a throwaway service with a `tcp` readiness probe
  (`workloads/agent-restart-traffic.cca`) runs one instance on each worker, and a second one
  (`workloads/agent-restart-hold.cca`) runs its init step `sleep 91` on worker-1. Each instance is put on its node by
  disabling the others meanwhile (the test service is applied with one instance and then scaled to 2); all nodes are
  enabled again before the measurement, and both instances must then still run on the two workers. The control node makes 10 new connections a second to the first service's address for 45 s, and worker-1's
  agent is restarted 5 s in. Any failed connection fails the check. It fails as not proven when the two instances do not
  run on the two workers, when the address does not answer before the restart, when the init step did not run at the
  restart or did not run again during the measurement, or when the connections were not all made. The services are scaled
  to 0 and the nodes enabled on every way out, also when the run is interrupted. Self-test:
  `agent_restart_traffic_checks_selftest.sh`, in CI through `TestE2EAgentRestartTrafficJudgementReadsTheEvidence`.

**Containers keep their way out after a flush (M376, Step 5.11f, `egress_after_flush_checks.sh`)** is part of the
`node-failure` group, in the deploy cluster only. Run by hand on cca-iso (2026-12-31): fails before M376, passes with it. It passed in full Deploy Testbed run
53050112752.
- `deploy-run:egress-after-flush`: all firewall rules of worker-1 are flushed (nft, and iptables-legacy when it has
  tables), once with the agent running and once with it killed. From a container there, within 60 s, the deploy host
  (the machine outside the cluster, its registry) must answer, a `whoami` on another node must see the tunnel address and
  one on the same node the container's own. It fails as not proven when no rule gave the containers a way out before a
  flush or the flush left one: at the first flush the plugin's rules must have been there and be gone (the running agent
  may have restored its own already), at the second neither the plugin's nor the node's own may remain. It also fails as
  not proven when the instances needed are not there. On every way out it restores worker-1: it starts the agent if it is
  stopped, waits until the agent says that it runs, then restarts it, which starts the containers again with their rules.
  Self-test: `egress_after_flush_checks_selftest.sh`, in CI through
  `TestE2EEgressAfterFlushJudgementReadsTheEvidence`.

**A long stop holds up nothing else (M381, Step 5.11g, `long_stop_checks.sh`)** is part of the `node-failure` group,
in the deploy cluster only. Both checks passed on cca-iso on 2026-12-31 (build 4df2444c8c21) and in full Deploy
Testbed run 53050112752.
- `deploy-run:long-stop-holds-up-nothing`: a throwaway service (`workloads/long-stop-check.cca`) that ignores its stop
  signal for a stop period of 120 s runs on worker-1, the other nodes disabled, and is scaled to 0. Once it has logged
  the signal, a second service is scaled to 1 there; it must run within 45 s while the first one's process is still
  alive. It fails as not proven when the signal is not logged, when the old process was gone first, or when no instance
  was placed on worker-1. On every way out the nodes are enabled, both services scaled to 0 and the process killed, so
  that the stop period is not waited out. Self-test: `long_stop_checks_selftest.sh`, in CI through
  `TestE2ELongStopJudgementReadsTheEvidence`.
- `deploy-run:unstarted-container-holds-up-nothing` (D8, `workloads/unstarted-check.cca`): a witness runs once on
  worker-1 (its image is then there) and is removed. An instance of an image that stops on SIGWINCH (period 120 s) runs
  there; the agent is restarted, frozen with SIGSTOP while the start has its mark and a process, and killed;
  containerd's task must be `CREATED` with the mark there, else up to 5 attempts, then not proven. The service is scaled
  to 0 and after 20 s (a leftover is judged from 15 s on) the agent is started. Once the container is gone, or the start
  lock is held alone while it is there (not within 45 s: not proven), the witness is scaled to 1. Pass: it runs on
  worker-1 within 40 s of that, the container is gone, and the agent's journal since its start has no start that gave up
  on a start lock. On every way out the agent is resumed and started, the nodes enabled, both services scaled to 0 and a
  left task killed.

**The egress rule in namespaces (M376, `runtime/egress_linux_test.go`, `agent/container_egress_linux_test.go`,
support in `runtime/egresstest`)** runs the real `nft`, `iptables` on nf_tables and `iptables-legacy` in unprivileged
namespaces; a variant that a machine lacks is skipped by name. `TestEgressUsesThePluginsFirewall` compares with the
real `bridge` plugin when it is in `/opt/cni/bin` or `CNI_PATH`. A data plane pass that never ends and a store that
does not answer must not delay the check. eBPF is not run there. `runtime/egress_stale_linux_test.go` switches the
iptables variant and checks that rules of removed containers do not stop the rule, and
`network/iptables_lock_linux_test.go` holds the xtables lock while each step of the iptables data plane starts.
The private network of a test and the start of a process in a namespace are `egresstest.RunInPrivateNetwork` and
`egresstest.StartListening`, also for the agent and network tests below.

**Two nodes in network namespaces (M375, `agent/vxlan_overlay_linux_test.go` and
`agent/vxlan_tunnel_address_linux_test.go`)** run the agent's tunnel setup with the real `ip`, `bridge`, `nft` and
`iptables` in unprivileged namespaces. Where those are not allowed or a tool is missing they are skipped with a message,
as below.

**Service traffic (M373, `network/service_traffic_linux_test.go`, Linux only)** runs the real `ip`, `nft` and `iptables` in an
unprivileged network namespace, with every instance in a namespace of its own. Where such namespaces are not allowed
(Ubuntu 24.04 restricts them by default) these tests are skipped with a message;
`TestServiceRulesChooseAtRandom`, `TestStickyFirstChoiceIsRandom` and the stand-in part of
`TestRefusedChainKeepsItsRules` always run. To run them with `iptables-legacy`, put links named `iptables`,
`iptables-restore` and `iptables-save` to the legacy tools in a directory first on `PATH`.
`network/nftables_lifecycle_linux_test.go` changes services, instances and addresses while connections are made, and
damages the nftables table by hand; `TestRepeatedPassKeepsTableAndMap` checks the rewrite's text and always runs.

**Airflow startup contention check (M336, `test/e2e/airflow_startup_contention.sh`, by hand, never in CI).** Run it
after any change to the Airflow workload's CPU, workers or timeouts. It restarts the webserver three times under a
bounded CPU load on the new instance's node (idle at most 25%); a start passes when the Gunicorn workers boot within
half of the master timeout (the "Starting gunicorn" line to the last initial "Booting worker" line), the instance never
exits and its endpoint appears. Its measurement self-test, `airflow_startup_contention_selftest.sh`, runs in CI.
**Limitation:** guest-level load is not physical-host CPU steal, which was present in the original failure (run
50639280033). The 500m baseline passed all three starts at 0.2% idle, so a pass does not prove that 500m is sufficient
under host contention. It is a regression check; the case for 1000m rests on the original failure and the need for
startup margin.

**Airflow DAG-load check (M341, `test/e2e/airflow_dag_load.sh`, by hand, never in CI).** It runs stock example DAGs on
the Airflow workers and judges the cleanup, worker OOM kills, run states and whether the declared concurrency was
reached ([requirements](../openspec/changes/airflow-worker-memory/specs/deploy-test-runs/spec.md); the script header
defines the report). Run it on a test cluster after any change to the worker's memory, concurrency or CPU:
`./test/e2e/airflow_dag_load.sh --output-directory <dir>` (15-minute load by default; `--load-minutes N`, or `--single`
for one run per DAG; other clusters through the environment overrides in the header). It changes cluster state: it
unpauses and triggers the DAG set, then pauses it again, and leaves the DAG runs in Airflow's database and temporary
files under `/tmp`. The workload definition is not touched. Its judgement self-test, `airflow_dag_load_selftest.sh`,
runs in CI. The memory limit itself is guarded by `integration/airflow_worker_memory_test.go`.

Each run logs `skipped check groups: …` before Step 5 and again in the final status (`none` for a full run). An unknown group name stops the run before anything is deployed. `--extended` (sticky sessions, DNS churn) is separate and unchanged.

The adversarial replay runs all cases in `cases.yml`, or only those whose name matches `--case <glob>[,<glob>…]` (e.g. `--case 'scale-*'`). Identity setup and cleanup always run; a pattern that matches no case fails the run. `--list-cases` prints the selection without a cluster.

**VIP step wait (M335).** Step 5.6 calls `wait_for_ready_service_endpoints` (`test/e2e/service_checks.sh`) before any VIP probe. It polls `/api/status` every 5 s for up to 720 s until every service with an exposed port has a VIP and an endpoint on its VIP port (`endpoints[]` only; instance fields are diagnostics). A service with desired 0 is not waited for and not reported ready; its VIP is still probed. Two distinct failures, both non-zero: "Endpoint readiness timeout" (services named with counts and instance probe results, no VIP probed) and "VIP unreachable although its endpoint was ready" (service and node named). `TestE2EEndpointReadyDeadlineCoversWorkloadProbes` fails when a test workload's worst-case time to readiness exceeds the 720 s deadline.

Self-tests that need no cluster: `test/e2e/check_groups_selftest.sh`, `test/e2e/adversarial/run_selftest.sh`, `test/e2e/select_deploy_checks_selftest.sh`, and `test/e2e/service_loops_selftest.sh` (the per-service VIP, DNS, HTTP and endpoint checks reach every service, and the VIP checks start only after every service's endpoint is ready, with the two failures kept apart; CI runs it through `TestE2EServiceLoopsReachEveryService`, M317 and M335).

The testbed's remote calls go through `test/e2e/node_ssh.sh` (`ssh_vm`, used by `cluster_test.sh`, `health_check.sh` and the sourced check files), which never passes the caller's stdin to the remote command: a `while read` loop over services keeps its list. The per-service loops live in `test/e2e/service_checks.sh`.

#### Deploy Testbed runs: manual only, full or narrowed (M231)

`test/e2e/select_deploy_checks.sh` decides what a run executes; the workflow only passes it the form.

- **Manual (Run workflow)**: the form's workload list, one checkbox per slow group plus the replay (all ticked by default) and a replay case filter. Running the form unchanged is a full run.
- **No push runs here** (user decision 2026-11-30): a code push runs the E2E workflow on testbed-100.77 instead (`e2e.yml`, whoami and wordpress on the LAN cluster; see "E2E cluster" and design/graphs/CI_GRAPH.md), so m4800 serves only runs started by hand.
- **Full run**: at least the default workloads (airflow, whoami, whoami-multiport, gate-tls), no group skipped, every replay case. The job summary says `full run` only when the run was planned as full and both the deploy and the replay step passed; otherwise it names what it was (partial, or incomplete with each step's outcome). **The Deploy Testbed run that closes a milestone must be a full run**; partial runs are for iterating.

### Docs test machine (m4800)

`cca-docs` (Debian 13, 192.168.125.10) is for following the installation and getting-started pages by hand, as a
new user would, and noting every gap. No CI job uses it. Herdfile: `test/e2e/vm-docs/Herdfile`. It installs
nothing: a script or an Ansible role that installs CCattler would hide the gaps the test looks for.

vmherd ties a machine to the folder it was created from, so always work in `~bojan/vmherd/cca-docs` on m4800, not
in the repo. On a new host, create that folder and copy the Herdfile there first.

```bash
# as bojan on m4800
cd ~/vmherd/cca-docs
vmherd up             # start it, or create it when it does not exist
vmherd ssh cca-docs   # log in; needs no key of your own
vmherd down           # stop it, the disk stays
vmherd reload         # delete the disk and create a fresh machine
```

- **An installation test needs a fresh machine.** `reload` erases everything on the old one: look at what it holds
  and copy what is still needed first.
- Keep it off otherwise: it shares the host with the Deploy Testbed VMs. It may be set to start
  with the host (it was, until 2026-12-27): check with `sudo virsh dominfo <name from "sudo virsh list --all">` and
  turn it off with `sudo virsh autostart --disable <name>`.
- The local HA set (`test/e2e/vm-ha/`) uses the same subnet, 192.168.125.0/24, so the two cannot run together.

### Resource requirements for workloads

The Airflow stack (postgres + redis + webserver + scheduler + 2 workers) needs at minimum 4 GB per node. On 2 GB nodes the Celery workers alone consume 500 MB–1 GB each, pushing the system deep into swap and causing multi-minute startup times. Lightweight workloads (whoami) run fine on 2 GB.

| Workload | Minimum per node | Recommended per node |
|----------|-----------------|---------------------|
| whoami, whoami-multiport | 1 GB | 2 GB |
| Airflow full stack | 4 GB | 8 GB |

### Two clusters, two hosts

The E2E VM cluster runs on testbed-100.77 (16 GB) and the deploy cluster on m4800. They use separate Herdfiles (`test/e2e/vm-lan/` and `test/e2e/vm-deploy/`): E2E VMs are bridged onto the LAN (192.168.100.50–.60), deploy VMs sit on a private libvirt NAT network (124.x). VM lifecycle managed by vmherd.

## etcd backup and restore (runbook)

Required before `cca secret migrate-keys --confirm-backup` (M177, Flow 29 step 5): the migration is the rollback boundary, and the only way back is this restore **together with the previous `cca` binaries**. Tested on the e2e control plane (cca-lan-ctrl, etcd 3.5.16, single member) on 2026-11-10: a marker written after the snapshot was gone after the restore, and `cca status` was healthy.

Run on the control-plane node as root. The client certificate is the node certificate from `cca init`; the etcd data directory and member name come from the `etcd` unit (`ETCD_DATA_DIR=/var/lib/etcd/default`, `ETCD_NAME=%H`).

```sh
ETCD="--endpoints=https://127.0.0.1:2379 --cacert /etc/ccattler/pki/etcd-access-ca.pem \
  --cert /etc/ccattler/pki/node-etcd-client-certificate.pem --key /etc/ccattler/pki/node-etcd-client-certificate-key.pem"

# 1. Back up and verify (keep the file off the node as well).
mkdir -p /var/backups/ccattler && chmod 700 /var/backups/ccattler
SNAPSHOT=/var/backups/ccattler/etcd-$(date +%Y%m%d-%H%M%S).db
etcdctl $ETCD snapshot save "$SNAPSHOT"
etcdutl snapshot status "$SNAPSHOT" -w table      # revision and key count must be non-zero

# 2. Restore (single member): stop writers, restore into a new directory,
#    keep the old one, swap, start.
systemctl stop cca-server etcd
etcdutl snapshot restore "$SNAPSHOT" --name "$(hostname)" \
  --data-dir /var/lib/etcd/default.restored \
  --initial-cluster "$(hostname)=http://localhost:2380" \
  --initial-advertise-peer-urls http://localhost:2380
chown -R etcd:etcd /var/lib/etcd/default.restored
mv /var/lib/etcd/default /var/lib/etcd/default.pre-restore
mv /var/lib/etcd/default.restored /var/lib/etcd/default
systemctl start etcd && systemctl start cca-server
cca status
```

- The snapshot holds every secret envelope and the keyring (`keyring/kek/*` wrapped by the root key). Protect it like the root key; it is useless without `secret-root.key`. **Before retirement it also holds every v1 envelope, which anyone with a worker's old `secret-master.key` can open:** store off-node copies encrypted (e.g. `age`/`gpg` to an operator key), and delete pre-migration snapshots once the legacy key is retired and a fresh snapshot exists.
- Restoring a pre-migration snapshot after `migrate-keys` brings back v1 envelopes and `migration = not_started`: install the previous binaries before starting `cca-server`, and keep `secret-master.key` until the migration runs again.
- After `retire-legacy-key` and the deletion of `secret-master.key`, a pre-migration snapshot can no longer be decrypted. Take a fresh snapshot after retirement.
- HA (3 members): restore the same snapshot on every member with `--initial-cluster` listing all three peer URLs, then start etcd on all of them; see the etcd disaster-recovery guide.

### Legacy key migration and retirement notes (M177)

- **Order:** upgrade every control-plane replica (`cca secret generate-root-key` or the Ansible roles) → back up etcd (above) → `cca secret migrate-keys --confirm-backup` → wait until `observed/keyring/migration` reports `completed` → workers lose `secret-master.key` (worker Ansible role) → `cca secret retire-legacy-key` → `ansible-playbook … -e retire_legacy_secret_key=true` → take a fresh snapshot.
- **`unreadable_count > 0`:** a v1 secret the legacy key cannot open, typically written through an HA replica that had generated its own `secret-master.key` before M177 (Ansible keeps that key as `/etc/ccattler/secret-master.key.<timestamp>~` on the replica). Recover the value from its source and re-create it with `cca secret set <name>`: the new value is written v2, the migration completes, and retirement can pass. Retirement stays refused while any unreadable envelope exists.
- **Node IDs:** the retirement gate excuses API replicas from `legacy_key_file = absent` by matching the server's `--node-id` with the agent's node ID on the same host (Ansible sets both to `inventory_hostname`). Keep them equal on hosts that run both.
- **Disabled nodes** are not checked by either gate and may still hold the old key file; remove it before re-enabling such a node.
- **`cca init` output** (e.g. `/tmp/cca-init`) holds `secret-root.key` and the three CA keys (`*-ca-key.pem`): it is control-plane-only material; delete it after `setup.sh` ran, never copy it to workers.

## HA cluster on testbed-100.77

Bridged 3 control-plane + 1 worker set for HA checks (`test/e2e/vm-ha-lan/Herdfile`, 192.168.100.53–.56, 11 GB). The host has 16 GB, so it never runs next to the e2e set (`vm-lan`, 10 GB): stop the ccattler runner and the e2e VMs first, and bring both back afterwards.

```sh
# on testbed-100.77
sudo systemctl stop actions.runner.boyadzhievb-ccattler.y510p.service
(cd ~/actions-runner/_work/ccattler/ccattler/test/e2e/vm-lan && vmherd down)
cd <repo copy>/test/e2e/vm-ha-lan && vmherd up
cd ../../../deploy/ansible
ansible-playbook -i lan-ha-inventory.ini ha-deploy.yml -e vmherd_ssh_key=$(cd ../../test/e2e/vm-ha-lan && vmherd info ssh-key) -e insecure_registry=192.168.100.77:5000
# afterwards
(cd <repo copy>/test/e2e/vm-ha-lan && vmherd down)
(cd ~/actions-runner/_work/ccattler/ccattler/test/e2e/vm-lan && vmherd up)
sudo systemctl start actions.runner.boyadzhievb-ccattler.y510p.service
```

The HA servers listen on the host IP only: on a control-plane host use `CCA_API=<host ip>:9770 sudo -E cca …`.

Since 2026-11-30, `e2e.yml` runs again on every code push (whoami and wordpress since M312; whoami alone before). `e2e-extended.yml` and `upgrade-test.yml` stay manual only.

## Root key rotation (runbook, M178)

Flow 30 part B. Offline: the API is down for about a minute; agents and running containers are not touched. File root key only (a cloud root key — AWS KMS or GCP Cloud KMS — is refused).

```sh
cd deploy/ansible
ansible-playbook -i <inventory> rotate-root-key.yml                    # default: deletes .old, then rotates the KEKs
ansible-playbook -i <inventory> rotate-root-key.yml -e keep_old_root_key=true   # archive the old key as secret-root.key.retired-<time>
ansible-playbook -i <inventory> rotate-root-key.yml -e resume_root_key_rotation=true   # a run failed after the commit
```

- **Before:** every control-plane host on the same `cca` version; no `secret-root.key.old` left from an earlier rotation (archive it with the snapshots it opens, or delete it); for the KEK rotation step, the legacy key must be retired (otherwise that step reports 409 and the root key rotation still stands).
- **Re-run after any failure.** The playbook reads each host's stage (`cca secret root-key-status`: `idle | staged | committed | invalid`) and only goes forward once the keyring is committed to the new key. Before the commit a failure restarts the servers on the old key; after it, the servers stay down until the re-run. If the run failed after every host was already swapped (all `idle`, `secret-root.key.old` present), the playbook cannot tell that from a deliberately kept key: re-run with `-e resume_root_key_rotation=true`.
- **Status:** `cca secret keyring-status` prints the migration and KEK rotation status (including `unreadable_keys`) and every replica's report.
- **Manual inspection:** `sudo cca secret root-key-status` on each control-plane host. `committed` on any host means the keyring is already under `secret-root.key.next`: never delete or regenerate that file; run `sudo cca secret rotate-root-key --finish` on each host and start `cca-server`.
- **Back up the new key** off-node (encrypted) after the run; the playbook prints its fingerprint (first 16 hex characters of its SHA-256) so copies can be compared. Old off-node key backups hold the old key and open only pre-rotation snapshots.
- **Old key leaked:** re-wraps never change a secret's DEK, so the old root key plus any etcd snapshot or copy from before the rotation still decrypts every secret value that existed then. Rotate (root key, then the default KEK step, which the play waits for), **re-set every secret value** (`cca secret set …`, and rotate the credentials they stand for), then delete or re-encrypt the pre-rotation snapshots.
- **Unreadable envelopes** (`unreadable_keys` in `cca secret keyring-status`): the KEK rotation completes anyway and keeps their KEK version; re-set those secrets, and the version retires on its own.
- **Snapshots** under `/var/backups/ccattler` are never expired by the playbook; they hold the keyring under the root key of their time — move them off-node (encrypted) and expire them yourself.
- **Rollback** (only before step 8 shredded `.old`): stop every `cca-server`, restore the `etcd-before-root-key-rotation-*.db` snapshot (restore steps above), put `secret-root.key.old` back as `secret-root.key` on every replica, start the servers.

## Demo Commands

Each milestone has a corresponding demo command that exercises its headline feature interactively:

| Command | Milestone | What It Shows |
|---------|-----------|---------------|
| `cca demo` | M2 | Single node, 3 instances, simulated runtime |
| `cca demo-distributed` | M3 | 3 nodes, kills one, shows rescheduling |
| `cca demo-network` | M4 | VIPs, DNS, round-robin load balancing |
| `cca demo-storage` | M5, M329 | Persistent volume migrates when node dies; prints "Failover complete" or the failed step and exits non-zero. Tests: `TestStorageDemoCompletesVolumeFailover`, `TestStorageDemoRegistersOnlyItsOwnNodes`, `TestStorageDemoFailsWhenPostgresNeverRuns`, `TestStorageDemoFailsWhenFailoverDoesNotComplete`, `TestStorageDemoInterruptedBeforeFailoverReportsNeither`, and `TestStorageDemoCommandShowsVolumeFailover` (the built binary, shipped timings, about 45-90 s, skipped with `-short`) |

## Acceptance Testing Methodology

Based on [IEEE/ISTQB acceptance testing](https://en.wikipedia.org/wiki/Acceptance_testing) definitions. Acceptance criteria are the conditions a system must satisfy to be accepted by a user or customer.

### Types and How CCattler Implements Them

| Type | Definition | CCattler Implementation |
|------|-----------|------------------------|
| **UAT** (User Acceptance Testing) | Verify the solution works for the user — test scenarios, not click-by-click steps | M214 adversarial testing: real user scenarios against a live cluster; each milestone's deploy-cluster check verifies the user story works end-to-end |
| **OAT** (Operational Acceptance Testing) | Operational readiness: backup, disaster recovery, maintenance, security procedures | Deploy Testbed workflow: deploy → converge → health check → data plane verification → adversarial replay; `cca health` and `health-check.yml` (hourly, LAN cluster) |
| **ATDD** (Acceptance Test-Driven Development) | Acceptance criteria drive development — tests written before code | Every milestone: design spec with acceptance criteria in `milestones.md` → failing tests → implementation → deploy check. A milestone is not complete until its acceptance tests pass |
| **Field Testing** | Real-world customer environment with real workloads | Airflow (DAGs, scheduler, workers, metadata-db, redis) running continuously on the deploy cluster under load |
| **Alpha Testing** | Internal pre-release at developer's site | Integration tests (`integration/`), chaos benchmarks (`cca benchmark`), demos |
| **Contract/Regulation** | Verify contractual or regulatory requirements | Not applicable (no external customers yet) — but the milestone checklist and independent review (code-reviewer + security-audit) serve the same role for internal gates |

### Acceptance Criteria in Practice

Every milestone in `milestones.md` is a set of acceptance criteria:

1. **Before implementation**: design spec lists Must/Should/Could test scenarios (ATDD)
2. **During implementation**: integration tests fail first, then pass (test-driven)
3. **Before release**: deploy-cluster check with real workloads (OAT + field testing)
4. **Independent review**: code-reviewer + security-audit verify the diff against the spec (from Phase 174)
5. **Adversarial replay**: deterministic cases from manual testing confirm security properties hold (UAT, `test/e2e/adversarial/`)

### Test Execution Flow

```
Unit tests (go test)
  → Integration tests (simulated runtime, auth, security)
    → E2E on LAN VMs (cluster_test.sh --env lan)
      → Deploy Testbed (real workloads, eBPF dataplane)
        → Adversarial replay (auth enforcement, role escalation)
          → Manual adversarial testing (M214 — human + AI testers)
```

Each layer adds realism. A milestone must pass all layers before release.

## Adding Tests for a New Milestone

1. List the milestone's **Must/Should/Could** test scenarios in its checklist in `milestones.md` before starting implementation.
2. Write the **Must** tests as integration tests in `integration/`.
3. Write **Should** tests as unit tests in the relevant package.
4. Add an example `.cca` file to `examples/` — it is automatically validated by `TestAllExamplesParseAndApply`.
5. After completing the milestone, review the **Known Gaps** section and promote any that became relevant.
