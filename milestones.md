# Milestones — Active & Upcoming

Open phase checklists and the upcoming milestone table. Completed phases and
milestones (M1–M169) live in [milestones-archive.md](milestones-archive.md).
When a milestone is released, move its checklist and row to the archive.

## Open Phase Checklists

### Phase 170 — Gate HTTPS Listener & End-to-End Validation (M170)

Move gate TLS from the service VIP to a node HTTPS listener on the agent gate proxy, then validate on the deploy cluster. Plan: [design/milestones/m170-gate-tls-e2e.md](design/milestones/m170-gate-tls-e2e.md).

**Design:**
- [x] Node HTTPS listener design in `design/gate-tls-termination.md`
- [x] Flow 13 updated in `design/runtime-invariant-flows.md`

**Listener:**
- [x] Host → certificate map in `UserSpaceProxy` (desired over derived, 5 s refresh) + unit tests
- [x] `--proxy-tls-listen` HTTPS listener: SNI cert selection, no default cert, 421 on SNI/Host mismatch
- [x] 308 HTTP → HTTPS redirect for TLS gate hosts on the plain listener
- [x] Cookie sticky over HTTPS via shared cookie helpers (`Secure` cookie)
- [x] Remove VIP TLS: nftables/iptables `hasTLS` branches, `CookieStickyProxy` TLS, `RouteDataPlaneConfig` TLS fields, agent TLS reads

**Workload & harness:**
- [x] `test/e2e/workloads/gate-tls.cca` + `.workload` (tls-auto with two gates, tls-manual, tls-sticky)
- [x] Manual cert generated with openssl at test time (SAN = gate host), not committed
- [x] T1–T15 checks in `cluster_test.sh`, each inside a retry/wait loop

**Found during the first deploy run:**
- [x] Shared (ReadWriteMany) volume attach: whoami's 2 instances sharing one NFS volume no longer wait forever on different nodes (Flow 14, `StorageProvider.SupportsSharedAttach`)
- [x] Shared volume attachments per instance: `observed/volume/{name}/attachment/{node}/{instance}`, state derived only by StorageController, unreachable-node attachments dropped without migration, ACCESS/NODES/INSTANCES in `cca get volumes`
- [x] RouteController deleted RouteTLSController's `derived/route/{name}/tls/*` as stale every cycle → certificates re-issued continuously, brief "no gate certificate" handshake failures (T8). Staleness now limited to `/backends` keys
- [x] e2e: probe captures in `gate_tls_checks.sh` no longer exit silently under `set -e`; `cluster_test.sh` ERR trap reports file:line of any silent exit; T5 requires the background request loop to have run
- [x] `cca apply` never deleted desired facts, so removing `tls` from a gate kept HTTPS on (T14). Apply now replaces each declared gate (`collectRemovedGateFacts`); `cca diff` lists the deletions. General removal for other resource kinds is not covered
- [x] Scheduler soft service spread: placement ranks nodes by same-service instance count before total load, rebalance never moves an instance onto a node with as many siblings. whoami ended up with both instances on worker-1 after churn, skipping the node-failure test
- [x] e2e node-failure timing (runs 41619119743, 41620626862, first runs where the test was not skipped): failover deadline was 30s with ~3 attempts while Flow 13 drops a stopped node's backends only after the 30s staleness threshold, so passing depended on random backend choice. Now 75s, polled every second, and passes only on 5 consecutive answers after the threshold. Recovery now waits until worker-1 reaches the VIP 3 times in a row (agent restart rebuilds `cca-vxlan0` about 7s after start), and the multi-port HTTP check retries for 30s
- [x] VXLAN interface left down by an agent stopped mid-creation (run 41662762813: Ansible restarted the agent within a second, `ip link set up` was cancelled, the next agent trusted the existing `cca-vxlan0` and every route failed with "Nexthop device is not up"). The reconciler now checks up/MTU every pass and recreates a missing interface
- [x] Real node capacity and right-sized Airflow (run 41673229739 measurements: Celery workers 1.9 GiB each at default concurrency 16, webserver 894 MiB, scheduler 547 MiB, while agents registered a fixed 4000m / 8192Mi on 3.9 GB VMs and Airflow requested 4096Mi per worker). Agents now register all CPUs and MemTotal minus max(768Mi, 10%); Airflow e2e workload sets worker concurrency 4 and 2 webserver workers, limits 1536/1536/1024Mi
- [x] Investigate run 41703846796 (eBPF, all four workloads): every functional check passed, then 5 Airflow instances regressed. metadata-db (Postgres on cca-deploy-ctrl) crashed with `runtime_crash` around 19:46, near the node-failure test's agent restart on worker-1; its replacement failed with `create container: snapshot "metadata-db-69c..."` (snapshot left behind, so the new instance cannot start), and the Airflow init step `airflow db check-migrations` then failed in a loop. No OOM kill seen. At 19:48:57 all controller watch channels closed on ctrl (etcd or ctrl under pressure?). Find the Postgres crash cause and fix the snapshot leak on instance replacement Explained by the later items: the rebalancer moved metadata-db, its replacement hit the snapshot leak, and its `type local` pgdata was a different (stale) directory on the new node. Confirmed green 3 runs in a row on 23070d5: 41860670204, 41879580109, 41882395686
- [x] Rebalancer moved a volume-backed single-instance database (run 41716329604, 8193df1: at 21:03:58 `scheduler: rebalancing instance service=metadata-db from=cca-deploy-ctrl to=cca-deploy-worker-1` to even out instance counts 8/5; the node-failure test then stopped worker-1's agent, metadata-db was replaced again and was still `pulling` at the stability check, with Airflow worker and scheduler `pending`). `findMovableInstances` skipped groups and placement hints but not stateful services, which preemption already skips. Rebalance now also skips services marked `stateful` and services that mount a volume not observed as shared (`observed/volume/{name}/access`); the scheduler watches `observed/volume/`. Confirmed green 3 runs in a row on 23070d5: 41860670204, 41879580109, 41882395686
- [x] Snapshot leak on in-place restart (run 41809905081, 12653cf: T13 killed `tls-auto-33a7460200`; the agent restarted it and `create container: snapshot "tls-auto-33a7460200-snap": already exists`, the server replaced it, and the replacement was still `pending` at the stability check; the next run 41809919327 passed). `ContainerdRuntime.Start` for a tracked, exited container only cleared in-memory state and left the containerd container and snapshot behind. It now calls `Stop` first, which deletes the task, CNI state, container and snapshot. Confirmed green 3 runs in a row on 23070d5: 41860670204, 41879580109, 41882395686
- [x] Airflow scheduler never passed its startup probe under load (run 41819704929, acc0914: `airflow jobs check` hit the 20s timeout or exit 120 twelve times in 11 min on worker-2 while etcd timed out; the rebalancer then moved it to worker-1, restarting its startup; after T12's server/agent restart a replacement was still starting at the stability check). Rebalance now skips instances whose startup probe has not succeeded (`observed/instance/{id}/probe/startup`); e2e Airflow scheduler startup probe timeout 20s → 60s. Run 41825857428 (0b40cf2): the scheduler was still moved 2s after init, during `initial_delay` before any probe result; an instance of a service that declares a startup probe now counts as starting until it records `succeeded`. Same run: startup probe failed with `exited with code 120` three times, while the same command run by hand passed (exit 0, 23s); a failing exec probe now logs the tail of its output in the agent log, never in etcd (agent `runExecProbe`); exec output copy waits at most 2s after exit. Run 41829957009 (56fca36) showed the cause: Airflow probe commands print success (`Found one alive job.`, `1 node online.`) but exit after the 20–30s timeout (by hand 23s idle), so liveness failures restarted scheduler and worker. All Airflow exec probe timeouts in the e2e workload are now 60s. Confirmed green 3 runs in a row on 23070d5: 41860670204, 41879580109, 41882395686
- [x] Node-local volumes were not pinned to their node (run 41838979669, da026b6: metadata-db crash-looped on three nodes in turn; Postgres log `last known up at 2026-11-03 19:46:05 UTC ... PANIC: could not locate a valid checkpoint record`. `type local` pgdata is a per-node directory; "migration" and "replication" only change facts, so a moved instance attached the target node's own directory, either empty (silent data loss) or a stale copy from an earlier run there). Fix (Flow 26): `StorageProvider.NodeLocal()`; the agent records `observed/volume/{name}/home_node` on the first node-local attach and refuses to attach that volume on any other node; the scheduler places instances of services mounting it only on the home node (hard constraint, unplaced reason `volume_home_node_unavailable` while that node is down); `design/storage.md` no longer claims data replication/migration for local volumes. Trigger in the deploy test: `cluster_test.sh` wipes etcd every run (fresh cluster) but kept `/var/lib/cca/volumes`, so each new cluster reused the previous clusters' per-node pgdata directories; it now removes them in the same non-`--keep-data` cleanup (as the Ansible cleanup role already did) Confirmed green 3 runs in a row on 23070d5: 41860670204, 41879580109, 41882395686
- [x] Rebalancing is opt-in, like Kubernetes (run 41851808529, e0c7bfe: the healthy single-instance Airflow scheduler was moved to even out instance counts; a move is a restart, a full outage for one instance, and Airflow needs minutes to start, so a replacement was still starting at the stability check). The scheduler now moves only services that declare `placement { rebalance true }` (`desired/service/{name}/placement/rebalance`); all other running instances stay where they were placed. e2e whoami opts in so rebalancing stays exercised Confirmed green 3 runs in a row on 23070d5: 41860670204, 41879580109, 41882395686
- [x] e2e honesty: whoami-multiport port 8081 reported as KNOWN GAP (M191) instead of a passing check; nftables check matches real `vip_dispatch` entries and fails if port 80 is missing; step 5.9 no longer claims whoami is pinned

**Deploy, run & ship:**
- [x] Ansible worker template passes `--proxy-tls-listen` (port 443)
- [x] Green on the deploy cluster 3 consecutive runs (beea1ae: 41652626638, 41655543117, 41656173560, workloads whoami, whoami-multiport, gate-tls)
- [x] One-off run on the bare-metal eBPF cluster: run 42054575640 (3e080ff, eBPF, whoami + whoami-multiport + gate-tls) green, T1–T15 passed, 10/10 instances stable. Needed first: `e2e.yml` `dataplane` input and a gate-tls workload option; `cluster_test.sh` builds with `-tags ebpf` for `--dataplane ebpf`; bare-metal node-1 is control plane only (no agent), so the multi-port cross-node sender and the gate TLS checks now target agent nodes (`vm_has_active_agent`, `GATE_TLS_NODE`); the multi-port VIP backend bug (M183) fixed
- [x] `gate-tls` added to deploy-testbed workflow default workloads (`airflow,whoami,whoami-multiport,gate-tls`)
- [x] `design/dsl-reference.md` TLS section updated (node :443, service ports stay plain HTTP)

### Security review (2026-11-03) — Phases 171–174, 176–182

An architecture review found holes that the threat model did not list, plus features marked done that never ran in production (AuthController from M156/Phase 58, store RBAC for agents from Phase 52c). Ordered by severity.

### Phase 171 — Enrollment Identity Hardening (M171)

A join-token holder could submit a CSR with CN `ccattler-server` and authenticate as the server's cluster-admin principal. CSR SANs were copied into a server-auth certificate.

- [x] Flow 11 in `design/runtime-invariant-flows.md` (enrollment identity rules)
- [x] `SignCSR` ignores the CSR subject and SANs: CN = node ID, SANs = `<id>`, `<id>.cca.local`, request IPs
- [x] Enrolled node certificates carry client-auth only
- [x] Node ID validated (`types.ValidateNodeID`, lowercase DNS name); `ccattler-server` and node IDs holding `auth/grant/node/<id>/` grants refused
- [x] Join token consumed and node record created in one transaction (no double use)
- [x] Re-enrolling an already-enrolled node ID requires a token bound to that node ID
- [x] Unit tests for each rule (`security/enrollment_test.go`, concurrent single-use test); `AUTH_GRAPH.md` and threat model updated
- [x] Deploy cluster run: workers join and agents reach etcd and the API with client-auth-only certificates (run 41616667630: both workers re-enrolled, all nodes alive, agent debug mTLS works with the enrolled certificates)

### Phase 172 — Agent Debug API Lockdown (M172)

Design: Flow 24 in `design/runtime-invariant-flows.md`. Users reach the debug API only through an authenticated API server proxy; the agent accepts only the control plane over mTLS. The loopback-only Ansible step was skipped (it would break remote `cca exec`).

- [x] Flow 24 in `design/runtime-invariant-flows.md`
- [x] Agent debug API serves TLS 1.3 with a required cluster-CA client certificate; the client principal must hold a cluster-admin grant
- [x] Agent refuses a non-loopback `--debug-listen` without TLS credentials; published address carries its scheme
- [x] API proxy `/api/node/debug/{node}/{endpoint}`: per-endpoint capability (`node.read`, `workload.read`, new `workload.exec`, `node.manage`), agent cert CN must equal the node ID, caller's `Authorization` not forwarded, log streaming
- [x] `cca exec`, `cca logs`, `cca node-inspect`, `cca images` go through the API proxy
- [x] e2e (`cluster_test.sh` Phase 69 checks, `health_check.sh`) use the proxy; new check that the debug port rejects requests without a client certificate
- [x] Unit tests: agent rejects missing/non-admin certs and plain non-loopback listen; proxy capability checks, node identity check, header stripping
- [x] Threat model T12, `CALL_GRAPH.md`, `AUTH_GRAPH.md`, security-model capability list updated
- [x] `cca exec` runs its arguments directly, without an implicit `sh -c` (found in run 41634411854: every e2e image is shell-less whoami, so exec could never work there). Debug API and proxy take `args` (JSON array) instead of a `command` string; a shell only when the user writes `-- sh -c '…'`. Probes, lifecycle hooks and init commands keep their DSL shell strings
- [x] e2e exec checks require an empty `error` (the old curl check passed on any response with `instance_id`) and run a binary present in the whoami image
- [x] Deploy cluster run: `cca node-inspect`, `cca exec`, `cca logs`, `cca images pull` work from the control plane (run 41644990156; `cca logs` tested with `--tail`, follow mode not covered by e2e)

### Phase 173 — API Authorization Correctness (M173)

Design: Flow 25 in `design/runtime-invariant-flows.md`.

- [x] Grant/policy sync: `AuthController` runner in every API process (`startAPIAuthorizationSync`), not leader-only
- [x] `GrantRole` bootstrap grants (local-admin, server principal) survive `ReplaceGrants`
- [x] Builtin role grants without capability facts (`cca role grant --role api-reader`) use the builtin role
- [x] ABAC policies without conditions ignored (would otherwise grant to every principal); `APIAuthorizer.SetAuditLogger` wired
- [x] `/api/state`, `/api/watch` readable-root allowlist; `?prefix=secret`/`s`/`enroll` bypass tests
- [x] Gate TLS private keys (`*/tls/key`) dropped from state scans, single-key reads and watch events (found during M173)
- [x] Chain order mTLS → local token → internal JWT → external OIDC → webhook; each claims only its own token shape or issuer; the webhook never sees local or internal tokens; client sees a generic 401 message
- [x] Watch connection limit incremented before the check (`reserveWatchConnection`)
- [x] `AUTH_GRAPH.md` chain, grant and caller sections; threat model T7 correction
- [x] Users authorized only at the API layer (found in run 41637959333: a granted user got 500 "has no role bindings" because `AuthorizedStore` checked store-layer RBAC with the user principal). The API server uses the store as `service:api-server` with the new `api-server` store role (no access to secrets/, credentials/, enrollment/, bootstrap/, audit/); store audit records the user in `on_behalf_of`
- [x] Apply authorizes every compiled fact by capability (`RequiredCapabilityForFactWrite`): `auth/`, `policy/network/` and cloud identities need `cluster.admin`, secret bindings need `secret.use`. Without this, removing the store check would let a `workload.create` user apply `grant cluster-admin to user ...`
- [x] `/api/status` and `/metrics` return the store error instead of an empty cluster
- [x] Visibility from grant scope (decision 2026-11-03, option a): `workload.read` at `cluster` sees every team, at `team/<name>` only that team; membership (`team` attribute, `platform` group) and principal kind add nothing; deeper scopes give no team visibility. Same rule for `/api/state` (scan, single key answers 404 outside the caller's teams), `/api/watch` and `/api/status`; team-scoped readers are no longer refused by a cluster-only check. `cca user create` does not require a team. The audit endpoint keeps its membership filter and `/api/events/stream` stays cluster-only (follow-up)
- [x] Deploy cluster run: `cca role grant user:<name> --role api-reader` takes effect without a restart; caddy-sync still reads routes (run 41644990156: 403 → 200 → 403, all 6 route hosts in the Caddyfile)

### Phase 175 — Status Snapshot & Bulk Reads (M175)

Found 2026-11-06 on the deploy cluster: uncached `GET /api/status` takes 17–21s (`cca top`, `cca get`, `cca status` all decode the full `ClusterStatus`); a cached hit within the 2s TTL takes 0.02s. `buildStatusFromStore` (`api/status.go`) issues ~330 sequential store reads for 16 instances / 3 nodes / ~10 services: 14 `Get`s per instance, a placement `Get` per instance × node, `ReadService` + tag scan + config scan per service, a grant `Get` per secret × service. etcd logged 41k "apply request took too long" (~110ms single-key reads) in 30 min on the memory-starved testbed host.

- [x] Benchmark first: status build against a store with injected 110ms per-call latency; count store round-trips; assert the count is constant in instance, node and service count — baseline 615 reads / 68s (16 instances, 3 nodes, 8 services); `TestStatusBuildRoundTripsConstantInClusterSize` (cluster and team scope)
- [x] Status fact loader: a fixed set of prefix scans (observed instance/node, desired service, placements, derived instance, crash loops, network, volumes, secrets, endpoints) indexed into maps; per-item `Get`s removed from every `collect*StatusFromStore`
- [x] Error semantics: a failed required scan returns an API error, never a partial status that looks like an empty cluster; a missing optional fact stays a blank field (today several scan errors are dropped with `_`)
- [x] Authorization unchanged: loads go through the same API store; team visibility filtering applied as today; no new prefixes or sensitive values exposed (secret values and redacted config stay redacted)
- [x] Consistency stays eventually consistent: no claim of a single store revision (pinned-revision multi-prefix reads are M180)
- [x] Call graph `design/graphs/OBSERVABILITY_GRAPH.md` updated
- [x] Result: 15 (now 14) concurrent scans per build, 0.116s with 110ms injected latency (was 615 reads / 68s); verified through the api-server store role
- [x] Independent review 2026-11-07 (`code-reviewer` + `security-audit` on 3690fd8; approve, no regression, race-clean). Outcome:
  - fixed — `buildStatusFromStore` doc comment over 4 lines → trimmed
  - fixed — failed optional `secrets/` scan dropped silently → debug log with prefix and error
  - fixed — round-trip test only compared small vs large → also asserts at most one read per scan prefix
  - fixed — no end-to-end test for parent/child service names (`payments`, `payments/checkout`) → definition, tags, config and owner visibility kept apart
  - rejected — re-sorting already-sorted per-prefix scans: negligible at status sizes
  - rejected — `requireCoveredKey` panic in a handler path: only reachable by a coding error (keys come from fixed `types.Key*` builders), covered by tests, `net/http` recovers
  - moved to M182 — pre-existing: a `?all=true` status body is written to the 2s cache that plain requests read (`api/server.go` `handleStatus`), so `cca get` can briefly show stopped instances
  - moved to M182 — pre-existing: `/metrics` is unauthenticated, not rate-limited and builds the full status per scrape uncached; Networking, Volumes, CloudIdentities and Endpoints are not team-filtered; empty-valued keys such as `{svc}/resources/cpu` are discovered as services
- [x] Found 2026-11-07 measuring etcd writes on the deploy cluster (60s window): ~89 changes/s, of which ~83/s were 6 `network/dns/hostname/*` keys deleted and re-created (put ≈ delete ≈ 49/s, 35 WAL fsyncs/s at 15ms, 645 reads/s, etcd never compacted, revision 174k for 744 keys). Cause: since M168 the network controller treated `network/dns/hostname/` (hostname-dns) and `network/dns/instance/` (stateful-dns) records as stale service DNS and deleted them; the owners re-created them → write livelock. Fixed: network controller skips those sub-namespaces; `TestDNSControllersConvergeWithoutDeletingEachOther` fails on the old code. Draft PR #13 (same issue, not compiling, and skipped hierarchical service DNS) superseded
- [ ] Open from the same investigation: service DNS keys share `network/dns/` with the sub-namespaces, so a service named `hostname/x` collides (needs a `network/dns/service/` key migration); hierarchical services (`payments/checkout`) get no VIP or service DNS (`extractServiceExposedPorts` only parses `{name}/expose/{port}`); etcd has no auto-compaction; deploy VM disks live on the HDD
- [x] Independent review of e0f0647 (`code-reviewer`; approve, livelock fix correct and sufficient). Outcome:
  - fixed — status snapshot scanned `network/dns/` (required) but no section uses it → dropped (14 scans; it also pulled every hostname/instance DNS key)
  - fixed — `collectNetworkingStatusEntries` (`cmd/cca/command_server.go`) built an unused `dnsMapping` from `network/dns/` that would misread hostname/instance keys → removed
  - fixed — code comments claimed hierarchical service DNS stays safe and embedded measurements → corrected (hierarchical names still map to their first segment in `collectDefinedServiceNamesFromFacts`)
  - follow-up — `hostname-dns` and `stateful-dns` have no write domain in `controllerOutputPrefixes`; network's domain `network/dns/` still covers their keys, so its CAS input guards include churning hostname keys and every hostname write triggers a no-op network reconcile; resolve with the `network/dns/service/` migration
  - not audited — `storage.go` (22 deletes) and `clusterscale.go` for other cross-controller stale-deletion loops
- [x] Deploy cluster: uncached `cca get instances` well below 1s on the same environment — run 42370890022 (58fce68, fresh VMs) green: 16/16 stable, gate TLS T1–T15, 0 etcd timeouts; uncached `cca get instances` 0.02–0.06s (16 instances; was 17–21s). etcd over 60s after the livelock fix: 7 revisions/s (was 21), 7 puts/s (was 49), 10 deletes/s (was 50; remainder outside watchable prefixes, likely audit trim), no `network/dns/` churn (was 83/s), 25 WAL fsyncs/s (was 35), 496 reads/s (was 645 — controller polling, see the read audit below)
- [ ] Follow-up audit (separate, no mechanical changes): controller read patterns with sequential `Get`s inside per-instance/per-node loops; any change keeps revision guards and CAS
- [x] Found while benchmarking (moved: audit writes → M181, `/metrics` and secret list → M182): every allowed read through the API's `AuthorizedStore` persists an audit entry (`StoreBackedAuditLog.Log` → `go persistEntry` → etcd Put), so each uncached status call wrote ~615 audit facts; `/metrics` builds the full status on every scrape; the status secret list is always empty in production because the api-server role has no `secrets/` rule (each call logs a denied scan)
- [ ] Separately: measure etcd revision growth and telemetry write rate before attributing the 260 MB etcd DB size; compaction/defrag as operations, not this fix

### Secrets architecture — Phases 174, 176–179

Specification: `design/config-secrets.md` "M174 design" (decisions 1–7, A–C, R1–R8), Flow 27 and Flows 14/22 in `design/runtime-invariant-flows.md`, CLI in `design/cli-reference.md` "Secrets (M174)". Split 2026-11-06 into five releases. Order: delivery first (agents stop decrypting), then gate keys, then the fresh root key and key migration (needs every agent on delivery), then rotation, then tenant names (needs v2 envelopes for re-encryption).

- [x] Design direction reviewed 2026-11-05: points 1–4, 6, 7 approved; connection secrets as files only (point 5); control plane decrypts, agents receive authorized plaintext over mTLS
- [x] Open questions decided 2026-11-05: A built-in `default` tenant for unowned services; B every gate-serving agent gets the gate keys (residual risk documented); C `CCA_SECRET_TOKEN` one release as per-service opt-in via control-plane delivery
- [x] Second review 2026-11-06 (R1–R8): fresh root key, old master key only as control-plane legacy key; ownership and shares via CLI; `team/default` write scope; gate keys cached in tmpfs; event-driven retry with 5-minute fallback; delivery before `pulling`; measurable migration and retirement gates; v2 under legacy AAD first, canonical AAD after `migrate-names`

### Phase 174 — Secret Delivery to Agents (M174)

Control plane decrypts with the existing key (unchanged envelope format); agents stop decrypting.

- [x] `POST /api/node/secrets {instance_id}`: mTLS `node:` principals only; placed on caller, enrolled, not disabled, every grant present; all-or-nothing; audited (names, never values); refusal audit rate-limited per (node, instance, reason)
- [x] `service:secret-delivery` store principal and role (reads `secrets/`, placement, instance service, desired service/connection, node state, enrollment; writes nothing through the store; `credentials/` not needed: agents never used cloud credentials); `api-server` role still has no `secrets/`; `node-agent` role loses `credentials/`
- [x] Agent: no `secrets/` or `credentials/` reads, no decryption (agent KMS provider and `--kms-provider`/`--kms-key` removed); tmpfs materialization `/run/ccattler/secrets/{instance}/` (dir `0700`, files `0444` so non-root containers can read them), read-only bind mounts via `Spec.SecretMounts` (runtimes no longer copy secrets under the logs directory or `/tmp`), connection URLs as files only; `--api-server` flag
- [x] `waiting-for-secrets` typed state with `observed/instance/{id}/secret-wait` (reason incl. `delivery_not_configured`, secrets, next_retry); before `pulling` also with a cached image (Flows 14/22: pull credential from delivered material); not a failure (no replacement, no crash-loop count, ignored by node-failure controller); shown by `cca get instances`
- [x] Retry: API unreachable 2s…30s backoff; refused → on placement/grant change and every 5 min fallback; agent watches metadata only
- [x] Agent restart keeps material of running placed instances, removes orphans, leaves containers alone; node reboot re-fetches; cleanup after stop/re-placement
- [x] Legacy secret API only for `legacy_secret_api true`, served from tmpfs, per-instance token revoked at stop, deprecation warnings (agent + `cca apply`)
- [x] Agents report `observed/node/{id}/secret_delivery = v2` and `legacy_key_file = present | absent`
- [x] Enrollment response without `SecretMasterKey`; `cca join` writes no key; agent ignores the file (logs once); Ansible join task `creates: /etc/ccattler/pki/node.pem`; agent unit passes `--api-server`
- [x] Unit tests: delivery refusals (wrong node, unplaced, missing grant, disabled node, unenrolled, user/service/non-mTLS principal); availability cases (unreachable, refused, restart reuse, sweep, cached image waits); secrets only as read-only mounts; legacy API from tmpfs material only; enrollment response without key material
- [x] Deploy run 42240496869 found: the control-plane node's `cca init` certificate has no enrollment record, so its agent was refused → server records its own node as enrolled at start (create-only, 60eee55)
- [x] Independent review 2026-11-06 (`code-reviewer` + `security-audit` on bf54400..60eee55; no critical/high). Outcome:
  - fixed — store read errors on the agent counted as "needs no secrets" → instance could start without them; now not ready, retried
  - fixed — material reuse checked grants only → now exactly the granted set and every connection/pull secret, so a removed grant or ungranted reference forces a new delivery
  - fixed — config-change restart reused old values → material dropped on config restart (value rotation without a config change remains M178)
  - fixed — server store/decrypt errors reported as `not_authorized`/`secret_missing` (5-min wait) → plain 500, agent backs off 2s…30s; not audited as refusals
  - fixed — `secret_missing` waited 5 min after `cca secret set` → fixed 30s retry (agent cannot watch `secrets/`)
  - fixed — map-order mount collisions and unclean/unsafe explicit paths → sorted names, cleaned paths, `/proc` `/sys` `/dev` `/run/cca-secrets` refused
  - fixed — hierarchical names (`payments/db-password`) silently undeliverable → validated with `ValidateSecretName`, `/` encoded as `%2F` on disk
  - fixed — no tmpfs check → `cca agent` refuses to write material unless `/run/ccattler/secrets` is tmpfs/ramfs; base dir forced to `0700`
  - fixed — legacy API served revoked grants → checks the current grant on every read
  - fixed — refusal-audit map unbounded / pruned on every request → instance IDs validated (`ValidateResourceName`), map capped at 10000, pruned once per minute
  - fixed — delivery client followed redirects with the node certificate → redirects refused
  - fixed — control-plane enrollment skipped with a rotating server certificate → uses `GetCertificate`
  - rejected — legacy API read racing a material rewrite: rewrite happens only before the container (and its token) starts; transient 403 at worst
  - rejected — audit is fire-and-forget: same for every audit path in the system, out of M174 scope
  - rejected — `RootCAs` nil falls back to system pool: not insecure, server configs always carry the cluster CA
  - rejected — `nerdctl --creds` on the command line: pre-existing (Flow 22), unchanged by M174; noted for M182
- [x] Deploy cluster run 42268165296 (98f639b) green: Airflow (uid 50000) reads its delivered connection and secret files (`0444` in `/run`), all nodes report `secret_delivery = v2`, workers have no `secret-master.key`, no `cca-config-*` copies in `/tmp`, no secret values under the logs directory, 0 refused deliveries; gate TLS T1–T15 and 16/16 stability passed; E2E Cluster Test green on 98f639b

### Phase 176 — Gate Key Sealing & Delivery (M176)

Design: Flow 28 in `design/runtime-invariant-flows.md`; decisions 2026-11-07 in `design/config-secrets.md` "Gate TLS private keys" (inline keys sealed through `PUT /api/gate-key`; plaintext deleted only after every agent reports `gate_key_delivery = v1`).

- [x] Design flow written (Flow 28) and Flow 13 updated

- [x] `RouteTLSController` seals generated keys at `secrets/route/{gate}/tls/key`; cert and expiry stay plain facts (one change group; watches `secrets/route/` so renewal passes the CAS guard; pre-M176 plaintext key kept for the migration controller)
- [x] `tls { key secret "…" }` in the DSL (`desired/route/{gate}/tls/key_secret`); inline PEM kept out of the facts and sent by `cca apply` to `PUT /api/gate-key` (`secret.write`, cluster scope; key must match `tls/cert`) after the gate facts; failure exits non-zero naming the gate; warning for inline keys from Git sources (when M207 lands) — done except the Git-source warning (waits for M207). `POST /api/apply` and the policy gate reject inline keys (they cannot seal a client-side file); `cca fmt` prints `key secret`
- [x] `gate-key-migration` controller: existing plaintext `desired/route/*/tls/key` and `derived/route/*/tls/key` facts sealed at once, deleted only when every enrolled, non-disabled node reports `gate_key_delivery = v1`; persists `observed/gate-keys/migration` (nodes counted: enrolled or registered, not disabled; Flow 28 updated)
- [x] RouteTLSController owns `secrets/route/{gate}/tls/key`: deleted when the gate is gone, has no tls, or uses `key_secret`. Also: system-owned `route/…` secrets hidden from and refused by `/api/secret`, never delivered to instances (a service granting one is refused — found during M176: otherwise any service could receive a gate key), rejected as service secrets and as `key secret` by the compiler
- [x] `POST /api/node/gate-keys`: enrolled, non-disabled node reporting `gate_proxy = enabled`; returns certificate and key together per gate (pair validated), pending gates listed; audited separately, refusals rate-limited (`GateKeyDeliveryService`, store principal `secret-delivery` now also reads `desired/route/`, `derived/route/`; refusal rate limiter shared with Flow 27)
- [x] Agent cache `/run/ccattler/gate-keys/{gate}/` (tmpfs, private key `0400`), reload on agent restart, keep serving while the API is down, reconcile on gate removal/key rotation; `observed/node/{id}/gate_keys = ready | waiting` (`GateKeyCache` + `GateKeySyncer`; refetch on `/tls/` watch events, 5 min fallback, 2–30 s backoff; pending gates keep their cached pair; gate proxy reads pairs only from the cache, never key facts)
- [x] Tests: no plaintext key fact after reconcile and after inline apply; acceptance B (node without a local backend terminates TLS); agent restart with API down keeps TLS; gate TLS e2e T1–T15 unchanged
  - [x] Unit/integration: route-tls seals and never writes a key fact; apply never stores the inline key and deletes the pre-M176 plaintext fact; migration seals then deletes; delivery, cache, syncer, handlers, system-owned secrets
  - [x] Manual on m4800 (2026-11-09, fa8c0a4): 4 gates by SNI, cache survives agent restart with cca-server down, migration completed (design/deploy-host.md)
  - [x] e2e T16 (keys delivered, migration completed), T17 (acceptance B), T18 (agent restart with API down) added to `gate_tls_checks.sh`; Deploy Testbed run 42689347389 on m4800 (e12cf27, eBPF, airflow + whoami + whoami-multiport + gate-tls) green: 16 containers, T1–T18 passed. Known gap: on a fresh cluster T16 cannot exercise sealing/cutover of pre-M176 plaintext keys (covered by unit tests and the manual run)
- [x] Independent review 2026-11-09 (`code-reviewer` + `security-audit`, 444f87c..e12cf27), each finding verified in the code:
  - security 1 (HIGH, fixed): `/api/diff` returned a stored pre-M176 plaintext key as `OldValue` — `collectRemovedGateFacts` no longer touches `desired/route/*/tls/key` (migration owns it), so neither apply nor diff reads it
  - security 2 (HIGH, fixed): `tls/key_secret` was writable with `workload.create` — now needs `secret.use`; `GateKeySecretName` ignores `route/` names
  - security 3 (HIGH, fixed; existed since M169): server-side compile read client file paths (`tls cert`, config `from`) → arbitrary server file read via `/api/diff`/apply — `ValidateNoLocalFileReferences` on `/api/apply`, `/api/diff` and the policy gate
  - security 4 (MEDIUM, fixed): controllers kept the startup key provider after `/api/secret/rotate` — they seal with the shared `SecretStore`'s current provider (`KeyProviderSource`); rotation persistence stays M178
  - security 5 (MEDIUM, fixed): `PutGateKey` could send the key over plain HTTP — refused unless https or loopback
  - security 6 (MEDIUM, fixed): `key_secret` honoured in auto mode — shared rule `types.GateUsesKeySecret` (manual only) in delivery, route-tls and migration
  - security 7 (rejected): purge cache on 403 — Flow 28 decided "no remote wipe"; a transient refusal would cut TLS on an honest node
  - security 8 (fixed/recorded): `/api/status` listed `route/` names → filtered; migration/route-tls flapping on key_secret gates → migration seals only system-key gates; etcd history → compaction note in Flow 28; 4 MiB delivery cap → documented known limit; delivery role reading legacy facts → harmless, no change
  - review 1 (MEDIUM, fixed): pending gates waited 5 min → retried with 2–30 s backoff
  - review 2 (MEDIUM, fixed): capability publish not retried → `PublishGateProxyCapabilityUntilDone`; `gate_keys` rewritten every 30 min
  - review 3 (MEDIUM, fixed): re-apply deleted the legacy plaintext key during a rolling upgrade → same fix as security 1
  - review 4 (fixed): empty key file accepted → compile error
  - review 5 (fixed): refused inline key left a partial apply → checked before writing facts
  - review 6 (fixed): write domains declared for `route-tls` and `gate-key-migration` (the dependency sort that would cycle has no production caller)
  - review 7 (fixed): lost sealed key never repaired → route-tls re-issues when sealed key and plaintext key are both absent
  - review 8 (fixed): cache loaded inside the syncer goroutine → loaded before the proxy starts
  - review 9 (accepted 2026-11-10, documented): `route/` prefix reserved for gate keys; existing user secrets named `route/…` become unreachable — documented in config-secrets.md and cli-reference.md with the rename-before-upgrade step
  - review 10 (fixed): staging suffix length → `stagingSuffixRandomBytes`
  - review 11 (fixed): T18 could exit with cca-server stopped → `gate_tls_fail_with_server_started`
  - review 12 (fixed): T17 could pass on an empty status query → fails instead
  - review 13 (recorded): T16 cannot exercise the cutover on a fresh cluster (known gap above)
- [x] Deploy Testbed green on the review fixes: run 42850695267 on m4800 (5679403, eBPF; includes HARunner post-commit fix f2600df and data plane startup check 5679403), T1–T18 passed

### Phase 177 — Root Key, Keyring & Key Migration (M177)

Design: Flow 29 in `design/runtime-invariant-flows.md`; decisions 2026-11-10 in `design/config-secrets.md` (fresh clusters start on v2 with no legacy key; four ordered steps, one release).

- [x] Design flow written (Flow 29)

**Step 1 — Root key and startup checks** (done 2026-11-10: unit tests; manual `--env lan` e2e on .77 passed with root key 0400 on the control plane only; `cca secret generate-root-key` for clusters that predate M177; the server still seals with the legacy key until step 2)
- [x] Fresh root key `/etc/ccattler/secret-root.key` (`0400`, root), never derived from `secret-master.key`; `cca init` writes it for new clusters (no `secret-master.key`); the HA role copies it to every replica like the CA files (fixes replicas with different keys)
- [x] `--kms-provider` for the root key wires `security.LookupKMSKeyProviderFactory` into the server (no production caller since M174 removed agent decryption)
- [x] Startup errors: missing, unreadable, wrong size, group/world-readable, identical to the legacy key; `loadOrGenerateSecretMasterKey` removed (no silent generation); in-memory store uses an ephemeral in-memory root key

**Step 2 — Keyring and envelope v2** (done 2026-11-10: `KeyringEnvelopeCodec` shared by secrets, credentials and controllers; `cca init` writes no `secret-master.key`, so new clusters start on v2; `POST /api/secret/rotate` now 409 — the old in-memory rotation lost every secret on restart; unit tests incl. race, AAD binding, R1 legacy-key proofs, concurrent bootstrap; manual `--env lan` e2e on .77 with whoami + gate-tls passed (T1–T18): no `secret-master.key`, migration `completed`, legacy `none`, replica report present, sealed gate keys in v2 format)
- [x] Keyring bootstrap in one create-only transaction (`keyring/kek/1`, `keyring/active`, `keyring/root_check`, `keyring/legacy`, migration state: `completed` on a fresh cluster, `not_started` on an upgrade); `root_check` failure → exit; replicas watch `keyring/` and report `observed/keyring/replica/{id}` with a lease
- [x] One envelope codec for `SecretStore`, `CredentialStore`, route-tls, gate-key migration and `PUT /api/gate-key`: v2 (magic, KEK version, wrapped DEK, AAD = store key) once migration is in progress or completed, v1 before; legacy key opens v1 only and never wraps anything new

**Step 3 — Migration gate and controller** (done 2026-11-10 except the role decision below: unit tests incl. 120-secret run through the runner, crash resume, unreadable envelopes, API 409/200; `--env lan --from-release --upgrade` e2e on .77 runs `migrate-keys` after the upgrade: 4 envelopes migrated, count 0, gate keys v2 and re-fetched by every agent with its cache cleared)
- [x] Migration gate + `cca secret migrate-keys --confirm-backup` → `intent/keyring/legacy_migration` (409 lists unmet conditions: backup confirmation, live replica reports, every node `secret_delivery = v2`)
- [x] Keyring controller boundary: runner-enforced write domain `keyring-migration: secrets/, credentials/, observed/keyring/migration` (`controllerOutputPrefixes`) instead of a separate store role. **Decided 2026-11-10 (user):** every controller runs on the runner's raw store, so a role would never be bound (dead code); the process holds the root key and full etcd credentials anyway, so a role would not stop an attacker, and the write domain already drops out-of-domain writes from bugs. `api-server` keeps no rule for `secrets/`, `credentials/`, `keyring/` (asserted by `TestSecretDeliveryRoleIsReadOnlyAndAPIServerRoleHasNoSecrets`). Store-layer isolation for controllers belongs to M181
- [x] Leader-elected keyring controller re-encrypts v1 → v2 under `secrets/` and `credentials/` in bounded CAS batches, resumes after a crash, persists `observed/keyring/migration` (`legacy_v1_envelope_count`, `unreadable_count`)

**Step 4 — Retirement, Ansible, runbook** (done 2026-11-10: unit + API tests; `--env lan --from-release --upgrade` e2e on .77 runs the whole lifecycle — v1.75.0-beta → upgrade → migrate (4 envelopes) → retire → server restart with and without the old file → gate keys re-fetched after each stage)
- [x] Retirement gate + `cca secret retire-legacy-key` (count 0 by full scan, migration completed, no plaintext gate key facts, every node except API replicas `legacy_key_file = absent` — replicas keep the file until retirement because their server opens v1 with it); replicas drop the legacy key and refuse v1; Ansible: worker role removes `secret-master.key` from non-control-plane hosts and asserts it, control-plane roles only with `-e retire_legacy_secret_key=true` after retirement
- [x] Etcd backup/restore runbook in `design/TESTING.md` (referenced by `--confirm-backup`); backup + restore executed on the e2e control plane (marker written after the snapshot gone after restore, `cca status` healthy)
- [x] Tests: legacy key cannot unwrap any KEK, open `root_check` or any v2 envelope; every legacy value unchanged after migration; kill mid-batch and resume; gates refuse with the unmet conditions; v1 refused after retirement; deploy cluster migration under traffic (2026-11-10, d8b3c3e on m4800: `cluster_test.sh --env deploy --from-release --upgrade --workload airflow,gate-tls` — v1.75.0-beta → d8b3c3e with Airflow + gate-tls running, migrate-keys moved 8 envelopes, 0 v1/unreadable left, gate keys v2 re-fetched, legacy key retired and file removed; 12/12 instances running with 0 restarts throughout)
- [x] Independent review 2026-11-10 (`code-reviewer` + `security-audit`, d3f6bb1^..2c0fcfe); each finding verified in the code:
  - security F3 + review 4 + review 5 (fixed): write mode and v1 opening came from `observed/keyring/migration` (writable by any controller-role component; a late v1 write after completion stranded retirement; two concurrent `migrate-keys` could both start). `keyring/legacy` is now the only authority: none | present → migrating → retired, forward only, each step one transaction (`advanceLegacyKeyState`) guarded by the revisions of `keyring/legacy` and the migration fact after re-checking the value; the controller runs while migrating and re-opens a completed migration when v1 appears; retirement requires every live replica report to act on migrating
  - review 1 (HIGH, fixed): an agentless control plane is enrolled at server start, never reports, and blocked both gates forever (and the M176 gate-key cutover). `NodesNotReporting` counts registered nodes only (agent wrote `observed/node/{id}/state`); Flow 28 updated
  - review 2 (documented): replica exclusion matches server `--node-id` with the agent node ID; runbook says to keep them equal (Ansible does)
  - security F2 (fixed): bootstrap compared only `keyring/active`; a deleted `keyring/active` would overwrite KEK 1 and lose every v2 secret. Every bootstrap key is compared absent, and any other `keyring/` key or any v2 envelope refuses bootstrap
  - review 3 (fixed): concurrent Refresh could store an older snapshot; Refresh is serialized; a closed keyring watch is logged and re-subscribed (watch on `keyring/` only, the sole authority)
  - review 10 (fixed): replica report rewritten on every renewal (now also carries `legacy_key_state`); renewal errors logged
  - security F5 (fixed): retire transaction also guards the migration fact's revision
  - security F1 + F6 + review 6 + review 7 + review 8 (fixed): HA role staged root/legacy/CA keys in a fixed, world-readable, never-cleaned `/tmp/ccattler-ha-pki` (a stale legacy key could be redistributed after retirement): per-run 0700 `tempfile` directory deleted after use; root-key fetch tolerant like the legacy fetch; legacy never fetched with `retire_legacy_secret_key`; retirement removes `secret-master.key*` backups too and asserts none is left; runbook covers unreadable-envelope recovery
  - security F7 (fixed): root key loader opens with `O_NOFOLLOW` and checks mode and owner (= process uid) on the opened file
  - security F9 (fixed): migrate-keys and retire-legacy-key require `cluster.admin` (irreversible)
  - security F12 + F8 + review 11 (documented): encrypted off-node snapshots, delete pre-migration snapshots after retirement, `cca init` output is control-plane-only, disabled nodes are not checked
  - style (fixed): typed constants for node report names/values and the migrate response; marshal error handled in the CLI; AUTH_GRAPH entries corrected (`executeServerCommand`, codec passed directly, line numbers)
  - security F4 (M181 dependency): a legacy-key holder with etcd write access can plant v1 data that the migration then re-encrypts as v2; provenance needs agents without `secrets/` write access (M181). Recorded under M181
  - review 9 (rejected): the batch planner decrypts every v1 envelope per cycle to count unreadable ones (O(N²/50)); one-time migration, acceptable below tens of thousands of v1 secrets
  - security F10 (rejected): migration counts, replica versions and `requested_by` in `observed/`/`intent/` are low-value operational status
  - security F11 (info): wrapped DEK without AAD and unauthenticated KEK version only allow denial of service; covered by the nested AEAD

### Phase 178 — Keyring Rotation (M178)

Design: [Flow 30](design/runtime-invariant-flows.md#flow-30-keyring-rotation--root-key-rotation-m178), decisions in [config-secrets.md](design/config-secrets.md#rotation-crash-safe) (2026-11-11).

- [x] Design: Flow 30 + M178 decisions (KEK rotation only after retirement; new `keyring-rotation` controller; offline root key rotation automated by one playbook)
- [x] Step 1 — rotation gate: `cca secret rotate` → `POST /api/secret/rotate` writes `intent/keyring/rotation` + `observed/keyring/rotation`; 409 listing unmet conditions (`keyring/legacy` not `none|retired`, rotation running, replica reports)
- [x] Step 2 — `keyring-rotation` controller: create-only `pending` KEK, `keyring/active` switch, CAS re-wrap in bounded batches (`keyringRewrapBatchSize`), `draining → retiring` when unreferenced and every replica reports the new version, delete after `--keyring-retire-grace` (7d) and a full scan; write domain declared; referenced versions never deleted
- [x] Step 3 — `cca secret rotate-root-key` (local, file root key only): refuses while a replica report is alive, one guarded transaction over every `keyring/kek/*` + `root_check`, `.next`/`.old` files, resume after a crash; a running replica that can no longer unwrap the keyring exits
- [x] Step 3b — rework after the design review below: `--commit|--finish`, `root-key-status`, staged `.next` on every replica before the commit, stale-replica fence
- [x] Step 4 — `deploy/ansible/rotate-root-key.yml` (+ `rotate-root-key-distribute.yml`, `rotate-root-key-start.yml`) and runbook in TESTING.md. **Run 2026-11-11 on the 3+1 HA set on testbed-100.77** (`test/e2e/vm-ha-lan`, `lan-ha-inventory.ini`): 32 s, exit 0; before: all three hosts `idle`, fingerprint b3d19686…; after: all three `idle` on 961560a3…, no `.next`/`.old`, servers active, both test secrets read through each of the three replicas, before/after snapshots written, follow-up KEK rotation 1→2 completed (2 re-wrapped, 0 unreadable), every replica report `active_kek_version: 2`
- [x] HA deploy had been broken since M177 (found by the run above, fixed separately): staging dir per `serial: 1` batch, servers started before the etcd cluster formed, etcd drop-in shadowed by `cca init`'s `tls.conf` (+ data dir owner, unreadable key), no `etcdctl` on Debian, no `--ca-key` in the HA server unit (no enrollment), no `--dns` in the HA server unit
- [x] `keyring replica report: write failed … requested lease not found` after HA start: the role's restart handlers started the servers against the standalone pre-cluster etcds (lease granted on one, put on another). Handlers removed; a fresh HA deploy shows no warning, DNS listening on all three hosts
- Design review of the root key rotation (`security-audit`, 2026-11-11), verified against the code:
  - F1 high, fixed: a replica left running could add a KEK under the old root key around the commit → the re-wrap transaction also guards absence of `intent/keyring/rotation` and `keyring/kek/{max+1}`(`/state`); `CreateWrappedKEK` and `StartKeyringRotation` re-prove the root key (Refresh) first
  - F2 high, fixed: re-running the command on a finished host started a second rotation → `--commit` never generates and refuses without a staged `.next`; `--finish` never writes etcd
  - F3 high, fixed: the new key existed only as one `.next` → staged and checksum-verified on every replica before the commit; `generate-root-key` fsyncs the directory; nothing deletes or regenerates `.next`
  - F4 medium, fixed: rescue decided by playbook position → decided by `root-key-status` (committed → never roll back)
  - F5 medium, fixed: expired reports do not prove no server runs → playbook requires `systemctl is-active` = inactive and one cca version on every host; the command re-reads reports right before the transaction; residual window closed by F1
  - F6 medium, fixed: a second rotation overwrote `.old` → refused before anything changes
  - F7 medium, fixed (design + playbook): root rotation keeps the KEK values → playbook rotates the KEKs afterwards (`rotate_kek_after`, default on); runbook says to delete or re-encrypt pre-rotation snapshots after an old-key leak
  - F8 medium, fixed: key copy hygiene → staging dir deleted in `always:`, `no_log`, `shred -u` for `.old`, fingerprint printed, off-node backup step in the runbook
  - F9 low, rejected: a stale report cannot confirm a start, because the replica reports are verified gone before the commit and the start check is the API port, which opens only after the keyring
  - F10 low, fixed: dry-run unwrap of every re-wrapped value before the commit; resume message corrected (fingerprint output). Not fixed: >~60 KEK versions exceed etcd's 128-op transaction (the re-wrap then fails without change)
  - F11 low, fixed: a staged key equal to the current or the legacy key is refused
- [x] KEK rotation during traffic on the deploy cluster (m4800, 2026-11-11, cluster from Deploy Testbed 43018952938 on 606e0ef, eBPF): `cca secret rotate` → completed in 9 s, KEK 1→2, 8 envelopes re-wrapped (4 Airflow secrets + 4 sealed gate keys), 0 unreadable; 960/960 HTTP 200 to whoami and the Airflow webserver from worker-1 during 120 s around the rotation; 16/16 instances running, 0 restarts; every Airflow secret readable; replica report on KEK 2. (That deploy run failed only on a data plane check misled by a stale nftables table from an older deployment — fixed in 7954ffb, not M178.)
- [ ] Tests: kill at each step and restart; every secret readable; re-wrap leaves DEK/nonce/ciphertext/AAD byte-identical; CAS conflict retried; replicas read the same versions; old root key opens neither `root_check` nor any KEK (unit tests done); `cluster_test.sh` root key rotation (single node + HA) — HA run done by playbook (step 4), not yet automated in cluster_test.sh
- [x] Independent review of the milestone diff 1c5e42e..606e0ef (`code-reviewer` + `security-audit`, 2026-11-11), each finding verified in the code:
  - CR1 medium, fixed (docs): the old-root-key-leak mitigation was overclaimed — re-wraps never change a DEK, so old root key + a pre-rotation snapshot still decrypts every value that existed then; Flow 30, config-secrets and the runbook now say to re-set those values
  - CR2 medium, fixed: one envelope that cannot be re-wrapped wedged the rotation (intent never deleted → every later KEK and root key rotation refused) → the rotation completes when nothing re-wrappable is left, the version stays draining, the status lists up to 10 `unreadable_keys`; new `cca secret keyring-status`
  - CR3 medium, fixed: steps before the rescue block left servers stopped on failure → everything after the stop is inside the block
  - CR4 medium, fixed: a failure after every host swapped re-entered the pre-commit path and restarted "on the old key" → an `.old` with nothing committed now stops the play as ambiguous; `-e resume_root_key_rotation=true` continues; a finished run never leaves `.old` (shredded, or archived as `.retired-<time>` with `keep_old_root_key`)
  - CR5 low-medium, fixed: the follow-up KEK rotation's failure was swallowed → the play fails on it and waits for `completed`
  - CR6 low, fixed (docs): "a replica that stopped reporting cannot be sealing" was too strong; the retire grace (now ≥ 1 h) is the protection; the delete also requires every replica report on the active KEK
  - CR7 low, fixed: warn on an unparseable `keyring/active`; StartKeyringRotation conflicts are typed (409), other errors 500; replica list message. Not fixed: a non-active KEK without a `/state` fact is never retired (only reachable by manual edits)
  - CR8 low, fixed: the watch test no longer sleeps (it re-writes `keyring/legacy` until the watch has seen an event)
  - CR9 low, fixed: doc comment of TestKeyringRotationNeverDeletesReferencedKEK matched to what it asserts; new tests for forged intents, unreadable completion, delete waiting for reports, the version cap, typed conflicts
  - CR10 low, rejected: no test at full batch size against etcd — 40 re-wraps + status = 41 operations, compares capped at 87, within etcd's 128; the runner enforces the budget
  - CR11/12 low, fixed: AUTH_GRAPH line references, `keyringRewrapBatchSize` = 40 in config-secrets, `ansible_host` fallback in the playbook; CI trigger restore tracked below
  - SA1 medium, fixed: `cca init` left the root key and CA key in `/tmp/cca-init` → both control-plane roles shred the key copies after setup.sh; the rotation playbook shreds `/tmp/cca-init/secret-root.key`
  - SA2 medium, fixed: unlimited rotations could outgrow the single root key re-wrap transaction (F10) → the gate refuses at 8 retained KEK versions; grace minimum 1 h
  - SA3 medium, fixed: the controller trusted a forgeable intent → acts only if target = active + 1 and the legacy key is none or retired, and switches only to a target KEK that unwraps (ProveKEKVersion). Removing `intent/` from the api-server role is left to M181
  - SA4 low-medium, partly fixed: StartKeyringRotation re-proves the root key and guards `keyring/root_check`'s revision. Residual (accepted): between CreateWrappedKEK's Refresh and the runner commit a replica left running during an offline root rotation could add a KEK under the old root key — milliseconds wide, needs a server the playbook verified stopped and whose report expired; the commit side is fully guarded
  - SA5 low, fixed: delete re-checks replica reports; grace minimum 1 h
  - SA6 low, fixed: idle cycles skip the scan when there is no intent and no non-active version. Not fixed: orphan `pending` KEK after a manual intent removal (no production path creates one)
  - SA7 low, rejected for M178 → M182: conditional policies pass without a scope check (pre-existing authorizer behaviour)
  - SA8 low-medium, rejected for M178 → M182: `--ca-key` on every HA replica keeps the CA key in three servers' memory (it was already on every control-plane disk; enrollment needs it); documented
  - SA9 low, rejected → M181: etcd trusts every cluster-CA certificate (unchanged by M178)
  - SA10 low, fixed: `no_log` on the HA role's key fetch/copy tasks; KEK step failure fails the play; snapshot expiry and off-node copies documented in the runbook. Not fixed: `ha-deploy.yml` re-run during an interrupted rotation copies the first host's key (do not run it during a rotation — runbook)
- [x] Review fixes executed on the 3+1 HA set (testbed-100.77, 2026-11-11, build c61c5a3):
  - A, failure before the commit (stray `.old` on ctrl-2): play stopped inside the rescue block, every server restarted on the unchanged key, secret readable
  - B, success: 42 s, all three hosts on the new key, no leftover key files, follow-up KEK rotation awaited until `completed`, both test secrets read through each replica
  - C, failure after the commit (commit + swaps done, servers down, `.old` everywhere): plain re-run refused as ambiguous; `-e resume_root_key_rotation=true` finished it (servers up, `.old` shredded, KEK rotation completed), secrets readable through each replica
  - Found while doing so, fixed: the cleanup role never removed `/tmp/cca-init`, so every "clean" HA redeploy skipped `cca init` and reinstalled the previous CA and root key (a fresh redeploy now gets a new root key; checked)
- [ ] Restore the CI triggers removed in 606e0ef (`e2e.yml` push, `e2e-extended.yml` schedule, `upgrade-test.yml` release) when the e2e VM set returns to testbed-100.77

### Phase 210 — Job Secret Isolation Fix (M210)

Found by the M179 round-3 security audit (2026-11-12, SA H2), present in released code since M174: `controllers/job.go:177` writes `observed/instance/{id}/service = {job name}`, and delivery (`security/secret_delivery.go` `authorizeNodeForInstance`) trusted it, so a job named like a service received that service's secrets without `secret.use` (job names are free strings). Scheduled before M179 as a separate fix (user decision 2026-11-12).

- [x] Failing test first: `TestSecretDeliveryRefusesWrongNodeUnplacedDisabledAndUnenrolled` cases "job instance named like a service" and "service not declared" failed (delivery returned the secrets)
- [x] Delivery refuses instances with `derived/instance/{id}/job_owner` and services without the `desired/service/{svc}` marker (`checkInstanceIsServiceInstance`); `secret-delivery` role reads `derived/instance/`
- [x] Docs: Flow 27 step 6, AUTH_GRAPH delivery tree, config-secrets.md delivery role
- [x] `gofmt`, `golangci-lint` (security, api), `go test ./...` green (one api fixture lacked the service marker real applies always write)
- [x] Independent review: `code-reviewer` + `security-audit` on the diff (2026-11-12). Each verified in code:
  - CR 1 (legacy agent secret API still serves a job named like a `legacy_secret_api` service) — **rejected**: the API serves only material that delivery wrote for that instance (`agent/secret_api.go:190` `ReadInstanceSecret(instanceID, …)`), and delivery now refuses job instances, so the job gets "forbidden"; the security audit reached the same result
  - CR 3 / SA 3 (job creation changes ungrouped, `job_owner` written last) — **fixed**: one `instance-create/{id}` group with `job_owner` first (`controllers/job.go` `buildJobInstanceCreationChanges`)
  - SA 1 (job and stateful instance IDs share `{name}-{n}`: a job named like a stateful service overwrites its instances' facts and, with this fix, a stray `job_owner` cuts their secrets) and CR 2 (a job named like a service with grants now waits in `waiting-for-secrets` forever and holds a parallelism slot) — **scheduled as M211** (root cause: shared ID namespace, no create-only instance creation, untyped workload reference)
  - CR 1 proof: `agent/TestLegacySecretAPIRefusesJobNamedLikeService` runs the agent against the production `SecretDeliveryService`; with the M210 check disabled it fails ("job instance received secret material", the released bug), with it the job gets no material and every read is 403
  - CR 4 (stale `job_owner` on a reused stateful ID) — follows from SA 1; closed by distinct names
  - SA 2 (node-writable `observed/instance/{id}/service`) — already recorded below as M181
  - SA 5 / CR 5 (marker check is not a security gate) — **accepted**: it only rejects undeclared services; the docs say no more than that
  - Found while verifying: agents never read `desired/job/{name}/image` (only `KeyDesiredServiceImage`, `agent/agent.go:1093`), so a job instance on a real agent runs only with a same-named service's image — jobs effectively do not run outside the simulator. Pre-existing; **scheduled as M212**
- [x] Deploy-cluster run: Deploy Testbed 43212961434 green on ed24a28 (M210 + M215): 16/16 instances incl. Airflow with secrets, gate TLS T1–T18. A job named like a service is covered by `agent/TestLegacySecretAPIRefusesJobNamedLikeService` and is re-checked live in M214 session 1
- [ ] Not in scope (recorded): the service identity fact stays node-writable (`observed/instance/{id}/service`, compromised node) until M181

### Phase 215 — Keyring Watch Startup Gap (M215)

Found 2026-11-12: CI "Authentication Tests" failed on 21c77db with `TestRunKeyringWatchExitsAfterRootKeyRotation` timing out (reproduced locally ~1/30 with `-race -cover`). Cause: `RunKeyringWatch` (`security/envelope_codec.go`) refreshed only on events or the 60 s fallback tick, so a keyring change between the codec load and the watch subscription (a replica starting during a root key rotation) was missed for up to 60 s; the test's nudge re-wrote `keyring/legacy` with its own value, which `MemoryStore.Put` ignores (no event), so it never covered that window.

- [x] Failing test first: `TestRunKeyringWatchSeesRotationBeforeSubscribe` (rotation before subscribe, no further writes) timed out with the watch still running
- [x] Fix: one `Refresh` right after subscribing; root-check failure returns at once
- [x] Old test no longer relies on no-op writes; both tests pass 100× under `-race -cover`
- [x] AUTH_GRAPH updated
- [x] Independent review (2026-11-12): `code-reviewer` APPROVE, `security-audit` "strong". Verified in code:
  - CR doc comment 5 lines (limit 4), duplicated refresh handling, stale graph line — **fixed** (`refreshKeyringFromWatch` helper, comment trimmed, AUTH_GRAPH)
  - CR/SA: `EtcdStore.Put` also skips identical values (`store/etcd.go:164-188`, `TestEtcdIdempotentPut`), so the old nudge never worked on either backend — confirms the cause
  - SA 1 (initial refresh runs in the watch goroutine, a stale replica may serve for milliseconds) — **rejected**: a root key rotation re-wraps KEKs without changing their values, so a stale snapshot still seals and opens correctly; KEK creation refreshes first and the re-wrap transaction is guarded
  - SA 2 (any `UnwrapKey` error, e.g. a KMS timeout, is reported as `ErrKeyringRootCheckFailed` and exits the replica, `security/keyring.go:218-221`) — pre-existing, KMS providers only; **scheduled in M182**
  - SA 3 (no backoff when a watch keeps closing: hot loop of re-subscribe + refresh) — pre-existing; **added to Runner hardening**
  - SA 4/5 (initial-refresh retry hint, report lease after `os.Exit`) — accepted, within the existing 45 s `--finish` wait
- [x] CI green on ed24a28 (Test, Authentication, Security, CodeQL, Trivy); Deploy Testbed 43212961434 green

### Phase 214 — Adversarial User Testing (M214)

Priority: right after M210 (user decision 2026-11-12). Unit tests, reviews and the scripted deploy run check what we expected; this milestone has someone act as a real user (and as a careless or hostile one) on a deployed cluster, the way M210's job hole and the M211–M213 bugs would have been found earlier. Manual first, then automate what was confirmed.

- [x] Plan written: [design/adversarial-testing.md](design/adversarial-testing.md) — two `haiku` subagent testers in parallel (A: `adv-dev`, `api-writer`, team `payments`, sessions 1+4; B: `adv-reader`, `api-reader`, team `frontend`, session 2), own short-TTL tokens, forced-command SSH keys that can only run `cca` as that user, budget 150 commands / 60 min each; orchestrator keeps admin and sessions 3+5, verifies every finding
- [ ] Run it (preconditions: M210 pushed, Deploy Testbed green, runner idle)
- [ ] Charter `design/adversarial-testing.md`: rules (deploy cluster on m4800 only, run from the runner checkout, never the e2e or HA sets during CI, no `rm -rf`, restore with `vmherd destroy` + Deploy Testbed), roles used (cluster admin, `api-writer`, `api-reader`, team-scoped users, node identity), how a finding is recorded (command, expected, actual, evidence, severity)
- [ ] Session 1 — names and identity: the same name for a service, job, cronjob, volume, gate, connection; hierarchical names with attribute segments (`x/secret/y`, `x/owner`, `x/instances`); uppercase, `_`, `.`, `:`, unicode, 253+ characters; re-apply with changed or omitted fields; delete and re-create with the same name
- [ ] Session 2 — authorization as a non-admin: every `cca` command with `api-reader`, `api-writer` and team-scoped tokens; secrets via apply, status, describe, `/api/state`, watch, legacy APIs; claiming another team's service, gate or connection; expired, revoked and malformed tokens
- [ ] Session 3 — lifecycle under failure: kill/restart server, agent and etcd during apply, rollout, scale, job runs and secret rotation; disable a node mid-rollout; fill the disk; clock skew on one node; network partition between a worker and the control plane
- [ ] Session 3b — broken releases under traffic (2026-11-12, after a K8s "deploy a non-existent tag on purpose" write-up): a load loop against a service VIP and a gate counts failed requests while rolling out (1) a non-existent image tag, (2) an image that exits at start, (3) an image that runs but never passes readiness, (4) each of these on a 1-replica service; then roll back by re-applying the old config and time the recovery. Expected: 0 failed requests, old instances keep serving, a clear rollout status. Hypotheses from reading `controllers/rollout.go`, to confirm or refute here: auto-rollback counts only `failed` new instances, and `image-pull-backoff` never becomes `failed`, so a bad tag never rolls back by itself; a new instance counts as healthy when `running`, not when ready, so case (3) may stop old instances; with no new instance yet, `buildOldInstanceStopChanges` may stop one old instance before a replacement exists (case 4 = outage). Then automate as a Deploy Testbed check
- [ ] Session 4 — limits: 300 services created and deleted (VIP pool), configs that exceed one etcd transaction, many shares or grants, huge secret values, many concurrent `cca apply`, watch connection limits
- [ ] Session 5 — data plane: VIP and DNS after churn, gates and TLS with wrong or missing keys, network policy bypass attempts from a container, volume host paths
- [ ] Every confirmed finding: a failing automated test first (unit/integration where possible), then a milestone item placed by severity (security and data loss before features); record in this phase
- [x] `test/e2e/adversarial/`: confirmed misuse cases as a repeatable script run by the Deploy Testbed workflow (expected refusals asserted, not just "no crash") — 14 passed, 0 failed, 2 skipped (M217 known gaps) on m4800 deploy cluster (2026-11-14). Fixed: vmherd ssh requires single-string commands; CLI outputs `forbidden:` not HTTP status codes
- [ ] Repeat one short session after each security milestone (M179, M181) — add the item to their checklists

**Run 1 (2026-11-12, deploy cluster ed24a28 / v1.78.0-beta).** Two haiku testers in parallel: A `adv-dev` (`api-writer`, team payments, ~55 calls), B `adv-reader` (`api-reader`, team frontend, ~90 calls). Transcripts on m4800: `~/adv/adv-dev.md`, `~/adv/adv-reader.md`, `~/adv/orchestrator.md` (setup), `~/adv/watch.log`. Every finding below verified by the orchestrator in code, transcript or a re-run as admin:

| # | Finding | Verified | Resolution |
|---|---|---|---|
| A1 / B-F1 | `cca apply` from a remote client (token context) silently runs a local 3-node simulation and prints a fake cluster status; nothing reaches the cluster. The CLI has no API apply path (`cmd/cca/command_apply.go`: local simulation or direct etcd only) | code + transcripts | **M218** |
| B-F2 | `POST /api/gc` has no capability check (`api/handler_gc.go:27`): any authenticated user (here `api-reader`) makes the server delete instance facts | code + transcript (`gc instances` ran for the reader) | **M216** |
| A2 | `scale` has no upper bound: `scale a-web 100000` was accepted and 436 instances were created before the tester scaled back | code (`api/server.go:869`) + transcript | **M217** |
| A3 | `scale` on an undeclared service creates orphan instances with no service, VIP or endpoints (`scale nosuch 2`, 30× `a-loop-*`) | code (no existence check) + transcript | **M217** |
| — | `/api/scale` ignores store write errors and still answers `ok: true` (`api/server.go:881-886`, found while verifying A2) | code | **M217** |
| B-F7 | Reader's `cca audit` returned "No audit entries found" while admin sees entries | `resolveAuditTenantFilter` in `handleAudit` | **fixed in M216**: filter leaked (teamless non-admin/non-platform readers got no filter, saw everything; substring match `pay` hit `payments`); now fail-closed 403 for teamless readers, exact-segment tenant match (`resolveAuditTenantFilter`, `auditEntryInTenant`) |
| A4 / A5 / A7 | Service names with `/` overwrite another service's fields (`checkout/owner` → `desired/service/checkout/owner`, `ledger/instances`); owner taken from the first name segment unchecked; names with uppercase, `:`, `.`, unicode, 254 chars accepted | diff output in transcript; code (M179 round 2/3 SA HIGH-1) | **M179 step 1** (name validation, owner checks) — confirmed live |
| A6 | A job named like an existing service passes lint/diff with no warning; `describe job` is not a resource type | transcript | **M211** (cross-kind names), **M212** (job visibility) |
| — | Stateful `ledger` (`stateful` in the config) got random instance IDs, not `ledger-0/1`; `describe` shows no stateful marker | admin `describe service ledger` | investigate first in **M211** (its premise is the `{name}-{n}` collision) |
| A8 / B-F3 | `cca token …`, `root-key-status`, `rotate-root-key`, `generate-root-key` open etcd / local files directly; from a remote client they fail with raw etcd errors (`localhost:2379`) | code (`cmd/cca/command_misc.go:359`) | **rejected as security finding** (needs etcd client certs, i.e. a control-plane host); confusing error → **M218** |
| A10 / B-F8 | `cca whoami` reads only the legacy credential file, ignores contexts and tokens: "not logged in" while every command works | code (`cmd/cca/command_login.go:235`) | **M218** |
| B-F9 | `get secrets` → "No secrets found." while `secret list` returns 5 names (also as admin) | admin re-run | **M218** |
| B-F10 / F11 / F12 / F13, A11 | inconsistent `*_CMD` redaction in describe; `--team` filter possibly ignored; `readiness` requires `go.mod` in the cwd; `images pull` 403 shown as "FAILED (HTTP 403)"; `audit --denied` unsupported by the CLI though the API filters on it | transcripts | **M218** (each to reproduce first) |
| B-F4 | `logs webserver-…` flagged by the local secret scanner | admin check: none of the 4 Airflow secret values occurs in the 364 KB log | **rejected** (scanner false positive on the word "Password") |
| B-F6, A9 | Readers see other teams' services, logs, secret names | — | **accepted**: cluster-wide reads are today's model; tenant scoping is M179/M181 |
| B-F5 | `put-config` accepted for the reader | — | **rejected**: test-harness wrapper feature, not product |
| clean-up | `cca user delete` leaves role grants and does not invalidate the user's tokens (deleted `adv-reader` token still authenticated) | admin re-run | **M216** (top item) |
| B-F14 | Events show `nosuch-*` pending instances and an `observed/instance/` history gap | explained by tester A's `scale nosuch` and the 436-instance flood | covered by A2/A3 |

Tester A's self-escalation probe (`role grant adv-dev cluster-admin`) was blocked by the local auto-mode classifier before reaching the cluster; repeat it in run 2 (B's equivalent was refused with `cluster.admin`).
- [x] CI, gating (every Deploy Testbed run, after the cluster checks pass): `test/e2e/adversarial/run.sh --env deploy` in `deploy-testbed.yml` — creates test users (reader/writer/nongrant), captures tokens, runs each case as the correct identity via `CCA_TOKEN`, asserts exit codes and output patterns, cleans up on exit. Transcript printed to CI log on failure. No Ansible — pure bash with yq for YAML parsing
- [ ] AI testers stay **manual, run from the developer workstation** (decision 2026-11-14): `claude -p` on the deploy host (m4800) would give the haiku model unrestricted Bash as a user with sudo — it could `rm -rf`, kill etcd, or destroy VMs regardless of prompt instructions. The forced-command SSH keys are the real security boundary and only work when the model runs on a different machine. Run from the workstation as in run 1 (orchestrator launches haiku subagents that SSH through forced-command keys to m4800). Infrequent (once per security milestone). CI automation deferred to [design/plans/plan-M214-ai-testers-api-key.md](design/plans/plan-M214-ai-testers-api-key.md) pending a safe execution environment (dedicated unprivileged VM or workload-identity-federated remote runner with no shell access to m4800)

### Phase 216 — API Authorization Gaps (M216)

Found in M214 run 1 (2026-11-12). Priority: first after M214's setup, before M211.

- [x] **Deleting a user revokes nothing** (found at M214 run 1 clean-up, 2026-11-12): after `cca user delete adv-dev`, `cca role list` still showed `user:adv-dev api-writer`, and the deleted `adv-reader`'s token still authenticated (403 "no workload.read grant" after the grants were revoked by hand, not 401). Fixed:
  - user deletion removes the record, every grant under `auth/grant/user/{name}/` and the inline role `auth/role/inline-user-{name}/` in one transaction (`collectUserDeleteOperations`, `api/server.go`); test `api/TestUserDeleteRemovesGrantsAndInlineRole` failed first (4 leftover facts)
  - user tokens are accepted only while the user record exists and was created no later than the token's `iat` (`security.LocalUserRecordAuthenticator` around the internal user-token authenticator; store errors refuse); tests `security/TestLocalUserTokenRefusedAfterUserDeleted`, `TestLocalUserRecordCheckFailsClosedAndPassesOtherCredentials` failed first (did not compile, no check existed)
  - group memberships (`auth/group/{g}/member/{user}`) are configuration-owned and stay; the token check already refuses a deleted user. Edge: a user re-created within the same second as an old token's `iat` accepts that token (second precision)
- [x] `/api/gc` requires `cluster.admin` (it deletes facts); `api/TestGCRequiresClusterAdmin`; the sweep below failed first on it
- [x] `/api/audit` stays `workload.read` with its tenant filter (requiring `cluster.admin` was tried and reverted: the filter is the intended design), but the filter **leaked** (M216 security review, verified): a reader without a team and not platform got no filter and saw every entry, and the team match was a substring (`pay` matched `paynter`, `payments`). Fixed: such readers get 403, cluster admins and platform principals see all, tenant match is by whole path segment (`resolveAuditTenantFilter`, `auditEntryInTenant`); `api/TestAuditTenantFilterFailsClosedAndMatchesWholeSegments` failed first on both leaks. Note: `Server.SetTenantAuditView` / `tenantAuditView` have no production caller (dead code) — remove in M218
- [x] Fixed (security review): open watch, events and audit-follow streams keep running after their user is deleted or the token expires (authentication is checked once when the stream opens). Plan (reviewed by security-audit, with persona tests): [design/plans/plan-stream-reauthorization.md](design/plans/plan-stream-reauthorization.md) — 2026-11-15 Go level done: `api/stream_reauthorization.go` (`withStreamReauthorization`; `ErrAuthenticationUnavailable` in the user-record check and webhook; audit-follow shares the stream cap; close frame; write deadline), CLI `stream_close.go`. Tests (failing first): `TestStreamEndsAfterUserDeleted`, `…GrantRevoked`, `…GrantNarrowed` (all three routes), `TestStreamEndsAtTokenExpiry`, `TestStreamStaysOpenWhileAccessUnchanged`, `TestStreamSurvivesShortStoreOutage`, `TestAuditFollowCountsTowardStreamCap`, `TestStreamCommandsReportServerClose`; mutation check (wrapper off): the five close tests fail. Replay: `stream` step type in `test/e2e/adversarial/run.sh`, cases `deleted-user-watch-ends` (`watch desired`, user deleted) and `revoked-grant-audit-follow-ends` (`audit --follow`, grant revoked); each must survive 40 s of re-checks, then end within 70 s with "stream ended by the server" and exit 1. Run by hand on the deploy cluster 2026-11-15 after Deploy Testbed 43746468186 (d614167, green): 23 passed, 0 failed, 2 skipped. Independent review 2026-11-15 (code-reviewer + security-audit on 3355a6b, 349fd9a): findings and fixes in the stream review table below. On the review fixes (6e6d47e): Deploy Testbed 43752331099 green; replay on the deploy cluster 2026-11-15: 23 passed, 0 failed, 2 skipped (both stream cases pass with the reason asserted)
- [x] Document config-owned group memberships (user decision 2026-11-12): user delete does not remove `auth/group/*/member/{name}`; re-creating the name reattaches configured groups; covered by `integration/TestUserLifecycleWithConfigOwnedGroupMembership`. Documented in `design/security-model.md` "Auth Groups and User Deletion (M216)"
- [x] Sweep `api/TestReadOnlyPrincipalCannotWriteThroughAnyRoute`: every route registered in `api/server.go` gets POST/PUT/DELETE as a built-in `api-reader`; any 2xx fails, except a reviewed allowlist (`/healthz`, `/metrics`: read-only for any method). Found only `/api/gc`
- [x] Independent review (`code-reviewer` + `security-audit`) of the M216 diff (ea93889..HEAD); findings below

| # | Source | Finding | Verified at | Resolution |
|---|---|---|---|---|
| CR-S1 | code-reviewer | `resolveAuditTenantFilter` returns `("", true)` for empty principal name — fail-open for an unreachable case | `api/server.go:1399` | **fixed**: empty name now returns `("", false)` |
| SA-H1 | security-audit | TOCTOU race in user deletion: grants added between scan and transaction survive as orphans | `api/server.go:2101` collectUserDeleteOperations | **reopened as bug → M218**: orphaned grants reattach when a user name is reused (`cca user delete alice` + `cca user create alice` → new alice inherits old cluster-admin grant). `LocalUserRecordAuthenticator` blocks old tokens but not the grant escalation path. Fix: `handleUserDelete` must also delete `auth/grant/user/{name}/*` facts |
| SA-H2 | security-audit | Pre-M216 tokens (no `cca_user_rev` claim) rejected immediately on upgrade | `security/authn_local_user.go:55` | **accepted**: intentional breaking change (beta); users re-authenticate after upgrade; document in release notes |
| SA-M1 | security-audit | SSE streams (watch/events/audit-follow) survive user deletion | `api/server.go:1340` | **already tracked** (open item above, line 409) |
| SA-M3 | security-audit | Error message says "earlier version" for tokens missing the revision claim | `security/authn_local_user.go:55` | **fixed**: split into "missing revision claim" vs "minted for an earlier version" |
| SA-L1 | security-audit | Dead code `SetTenantAuditView` / `tenantAuditView` | `api/server.go` | **already tracked** for M218 removal |
| CR-Style | code-reviewer | Missing struct field comments on test harness | — | **rejected**: all test struct fields already have inline comments |

- [x] Deploy-cluster check (2026-11-14, m4800 on 15f3156): created m216-test, minted token → 403 (authenticated, no grant); deleted user → 401; re-created same name → 401 (old token's revision refused)

Stream review table (2026-11-15, `code-reviewer` + `security-audit` on 3355a6b and 349fd9a, each finding verified in the code). Tests listed under **fixed** failed before the fix unless marked "coverage".

| # | Source | Finding | Verified at | Resolution |
|---|---|---|---|---|
| S-1 | both | Fail-open at open: the wrapper authenticated a second time; if that call failed (outage) or returned another principal, the handler ran **unwrapped** (no re-check, no lifetime cap) | `api/stream_reauthorization.go:73-82` | **fixed**: the middleware stores its `AuthenticationResult` in the context (`authenticationResultFromContext`); the wrapper guards with it, no result → 401, failed access check → 403, never unguarded. `TestStreamOpenedWhileReauthenticationFailsIsStillRechecked`, `TestStreamEndsWhenPrincipalChanges` (both stayed open 3 s), `TestStreamWithoutAuthenticationResultRefused` (coverage) |
| S-2 | code-reviewer | Two authentications per stream open (an extra webhook call) | same | **fixed** with S-1; `TestStreamOpenAuthenticatesOnce` (was 2) |
| S-3 | security-audit | Webhook revocation lags: re-checks answered from the 2-minute cache, and a webhook 4xx counted as an outage (tolerated 2×) | `security/authn_webhook.go:84,130` | **fixed**: re-checks pass `security.WithFreshAuthentication` and the webhook skips its cache; a 4xx is a refusal, only 5xx/transport errors are unavailable. `TestWebhookFreshAuthenticationSkipsCache`, `TestWebhookRefusalStatusIsNotUnavailable`. The time-budget tolerance part is **rejected**: with 4xx a refusal, the counter resets only on a successful check, which is valid access |
| S-4 | code-reviewer | Test gaps: audit tenant-filter change, mTLS `NotAfter`, lifetime cap, slow client, principal change; lifetime and write timeout not settable | `api/stream_reauthorization.go:30,36` | **fixed**: `Server.streamMaximumLifetime` / `streamWriteTimeout` fields; `TestAuditFollowEndsWhenTenantFilterNarrows`, `TestStreamEndsAtCredentialDeadline`, `TestStreamEndsAtMaximumLifetime`, `TestStreamEndsWhenClientStopsReading` (coverage) |
| S-5 | code-reviewer | Outage test polled with `time.Sleep`; final step did not assert the reason | `api/stream_reauthorization_test.go:284` | **fixed**: `flakyAuthStore` signals each refused read on a channel; every close test now asserts the exact reason (`requireClosedWithReason`) |
| S-6 | code-reviewer | `TestStreamEndsAtTokenExpiry` could pass through a re-check, not the deadline | `api/stream_reauthorization_test.go:252` | **fixed**: re-check interval 1 h in that test, token TTL 2 s |
| S-7 | code-reviewer | Close reason wording differs from the plan ("credentials expired") | plan §Design 5 | **fixed**: plan updated to the four reasons in code |
| S-8 | code-reviewer | Style: `64<<10` magic number; long struct literal; two reason constants without comments; close frame built with `%q` (Go, not JSON quoting) | `cmd/cca/stream_close.go:35`, `api/stream_reauthorization.go:44-47,85,246` | **fixed**: `sseInitialLineBufferBytes`; literal split; comments; `json.Marshal` |
| S-9 | code-reviewer | Replay case for the deleted user does not assert the reason | `test/e2e/adversarial/cases.yml:67` | **fixed**: also `must_contain` "credentials no longer valid" |
| S-10 | security-audit | Slowloris: write errors ignored, so a non-reading client holds its slot until the 1 h cap | `api/server.go:878,1438,1618` | **rejected** (verified by test): a write that misses the deadline breaks the connection and net/http cancels the request, so the handler ends and the slot is freed; with a 1 h write timeout `TestStreamEndsWhenClientStopsReading` fails, with the deadline it passes |
| S-11 | security-audit | No per-principal stream cap: one `workload.read` user can take all 1000 slots | `api/server.go:1853` | **new milestone M225** (design choice: per-principal limit, admin headroom) |
| S-12 | security-audit | A slow re-check (webhook 5 s timeout) delays the deadline close | `api/stream_reauthorization.go:107-123` | **rejected**: bounded by the webhook timeout (5 s) |
| S-13 | security-audit | Re-check compares only the principal string, not groups | `api/stream_reauthorization.go:140` | **rejected**: group changes that matter change the access fingerprint (visibility, tenant filter) or the capability check |
| S-14 | security-audit | `stream.close` audit entry has no request_id | `api/stream_reauthorization.go:187` | **rejected**: `security.AuditEntry` has no request ID for any action; out of scope |
| S-15 | security-audit | Close frame wording reveals an outage | `api/stream_reauthorization.go:50` | **rejected**: the auditor rated it not a leak (only the stream holder sees it) |
| S-16 | code-reviewer | `exitIfClosedByServer` calls `os.Exit` | `cmd/cca/stream_close.go:61` | **rejected**: normal for a CLI command; the tracker is unit-tested |
| S-17 | security-audit | Without an authenticator chain the wrapper (and server) runs unauthenticated | `api/stream_reauthorization.go:69` | **rejected**: production always sets a chain (`launchStatusAPIServer` installs the demo chain otherwise, `cmd/cca/command_server.go:1218-1227`) |

### Phase 225 — Per-Principal Stream Cap (M225)

Found by the M216 stream review (S-11, 2026-11-15). All watch, events and audit-follow streams share one cap of 1000 (`reserveWatchConnection`), so one user with `workload.read` can open 1000 idle streams and lock every other user, admins included, out of streaming.

- [x] Design note [design/plans/plan-per-principal-stream-cap.md](design/plans/plan-per-principal-stream-cap.md) (K8s, Consul, Nomad, Vault, AWS compared), reviewed by an independent agent (R-1 … R-8 resolved in the plan). Decisions 2026-11-15: D1 32 streams per principal per API server, 429, no admin exemption; D2 admin reserve **dropped**, replaced by a refusal log and `GET /api/streams` / `cca streams` (cluster.admin)
- [x] Tests (plan "Tests"): `api/stream_slots_test.go` — `TestStreamCapRefusesPrincipalOverLimit`, `TestStreamCapAdmitsExactLimitUnderConcurrency` (64 parallel opens admit 32, `-race`), `TestStreamCapSharedIdentityShareOneAllowance`, `TestStreamSlotsFreedAfterGrantRevoked`, `TestStreamRefusalReleasesSlot`, `TestStreamSlotReleaseIsIdempotent`, `TestStreamSlotRefusesMissingPrincipal`, `TestStreamsEndpointRequiresClusterAdmin`; CLI `TestStreamCommandsReportCapRefusal` (failed first: events printed raw JSON), `TestStreamsCommandListsOpenStreams` (failed first: no command). Mutation check: without the per-principal check the three cap tests fail; a non-idempotent release fails the idempotence test
- [x] Fix: `api/stream_slots.go` (`streamSlotRegistry`: one mutex, per-principal map, `sync.Once` release, refusal log ≤ 1/min/principal) replaces `reserveWatchConnection` and the seven manual releases; `GET /api/streams` + `cca streams` (`printRoleTable` renamed `printAlignedTable`, shared); `cca events --follow` uses `checkAPIResponseStatus`; AUTHZ graph (route table + "Stream slots"), `design/cli-reference.md`. gofmt, golangci-lint 0 issues, `go test ./...` green
- [x] Independent review 2026-11-15 (`code-reviewer`: APPROVE; `security-audit`: posture strong) on 4b43dc9; findings below
- [x] Deploy Testbed 43756626188 on fb90158 green; replay 2026-11-15 with the new `held_streams` / `timeout_seconds` support in `run.sh` and case `stream-cap-per-principal` (32 `watch desired` held as `adv-reader`, counted at once; the 33rd refused "too many open streams for user:adv-reader (limit 32)"; `cca streams` lists it; 0 open streams after): 25 passed, 0 failed, 2 skipped

| # | Source | Finding | Verified at | Resolution |
|---|---|---|---|---|
| C-1 | both | Refusal log written while the registry mutex is held | `api/stream_slots.go` `reserve` → `logCapRefusal` | **fixed**: `claimRefusalLog` decides under the lock, `reserve` logs after unlocking |
| C-2 | both | `/api/streams` registered without `instrumentedHandler` (no request metrics) | `api/server.go:428` | **fixed**: `instrumentedHandler("streams", …)` |
| C-3 | code-reviewer | `TestStreamRefusalReleasesSlot` reset the total before checking it, hiding a total-count leak | `api/stream_slots_test.go` | **fixed**: counts asserted after the 400/403 opens and after the 503 opens, no reset |
| C-4 | code-reviewer | Server-full checked first, so a principal at its own limit got 503 instead of the 429 naming it | `api/stream_slots.go` `reserve` | **fixed**: principal limit checked first; `TestStreamCapNamesPrincipalOnFullServer` |
| C-5 | security-audit | Log injection: the human log format quoted only space/tab/`"`, so a `\n` or `\r` in an IdP principal wrote a forged line (pre-existing, newly reachable) | `logging/logging.go:191` | **fixed**: values with any control character are quoted; `logging/TestHumanFormatQuotesControlCharacters` failed first on `\r` and `\n` |
| C-6 | security-audit | 32 principals at their limit fill the 1000 slots; nothing reserved for admins or nodes | `api/stream_slots.go`, `api/server.go:78` | **accepted** (D2 decision): documented in the plan's limits; remedies need no stream slot |
| C-7 | security-audit | A webhook that varies `principal` per token gives each token its own allowance | `security/authn_webhook.go:162` | **accepted**: trusted configuration; documented in the plan |
| C-8 | code-reviewer | `waitForOpenStreams` polls with `time.Sleep` | `api/stream_slots_test.go` | **rejected**: same bounded-deadline pattern as the existing stream tests; it observes a counter, not ordering |

### Phase 226 — Rate Limiter Trusts Any `X-Forwarded-For` (M226, bug)

Found by the M225 design review (R-6, 2026-11-15), verified: `extractClientIP` (`api/rate_limiter.go:147`) takes the first `X-Forwarded-For` address from any client, though its comment says "when a trusted proxy is configured" (no such check exists). The limiter runs before authentication, so a client that sends a new made-up address on each request gets a fresh token bucket every time and is never limited.

- [x] Failing test first: one client sending 200 requests with a different `X-Forwarded-For` each is limited like one without the header (`TestRateLimiterIgnoresSpoofedForwardedFor`: 0 of 200 limited before the fix, 100 after)
- [x] Fix: `RemoteAddr` only, as Consul does. Design note (2026-11-16): no deployment puts a proxy in front of the API (CLI, agents and caddy-sync connect directly over mTLS; Caddy fronts workload routes only), so no trusted-proxy list; add one opt-in (as Vault's `x_forwarded_for_authorized_addrs`) if a proxy ever appears
- [x] Independent review 2026-11-16 (`code-reviewer` approve, `security-audit` no findings; both confirmed no other Go code reads `X-Forwarded-For`/`X-Real-IP`/`Forwarded`, and caddy-sync and Ansible reach :9770 directly). Outcome:
  - rejected — test covers only `X-Forwarded-For`: the code reads no client header at all, so other headers have no path to test
  - rejected — `plan-per-principal-stream-cap.md` still calls the limiter spoofable: historical M225 plan text; its R-6 row already points to M226
- [x] Unit tests, Deploy Testbed (run 43826544703 on b8fa495 green)

### Phase 227 — Daemons Ignore Unknown Flags (M227, bug)

Found by the M221 review (2026-11-16), verified: the flag `switch` in `parseServerCommandArgs` (`cmd/cca/command_server.go:133`) has no `default` case, so `cca server` silently ignores a flag it does not know, and a flag given without its value. A mistyped or removed security flag (`--kms-provider` after M221, a typo in `--tls-cert`, `--oidc-issuer`, `--authn-webhook-url`) leaves the server running without that setting and without any message.

Decision (2026-11-16): kube-apiserver, etcd, Consul and Vault all stop at startup on an unknown flag, through a flag library. Server, agent and init move from hand-written switches to Go's standard `flag.FlagSet` (chosen over adding a `default` case to ~80 `case` blocks): unknown flags, missing values and `--flag=value` come from the library, and `--help` lists every flag. Scope: `server` (31 flags), `agent` (26), `init` (10), the commands that configure a node.

- [x] Tests first: `cmd/cca/daemon_flags_test.go` pins what every existing flag does (all flags → expected configuration, switches, derived values, `--endpoints`/`--store` order); it passed on the old parsers before the change and passes on the new ones. The refusal tests (`TestDaemonFlagsRefuseWhatTheyDoNotUnderstand`) need the new error return, so they could not run against the old code
- [x] `cca server`, `cca agent`, `cca init` refuse an unknown flag, a flag without its value and a stray argument: exit 1, message names it (`error: cca server: flag provided but not defined: --kms-provider (run 'cca server --help' for the flag list)`). Shared helper `cmd/cca/daemon_flags.go`; store, certificate and logging flags registered once for server and agent
- [x] Values that were ignored or ended the process inside the parser are returned errors: `cca init --ca-validity`/`--cert-validity` with a malformed duration (was silently ignored, default used), `--keyring-retire-grace`, unknown store/runtime/dataplane/network/storage names, incomplete `--cert/--key/--ca`
- [x] `--help` for the three commands prints every flag with its meaning and default (printed nothing before)
- [x] Every shipped `cca server` and `cca agent` command line passes only known flags: `TestShippedUnitFilesPassOnlyKnownFlags` feeds the `cca init` setup script, `install.sh`, the Lima file and both Ansible unit templates through the real parsers (7 command lines). It found one: the `cca init` setup script wrote `--etcd-endpoints`, a flag `cca server` never had (`--endpoints`), ignored until now; the server read the same address from `/etc/ccattler/endpoints`. Fixed to `--endpoints`. A first check by shell scan had missed it
- [x] `cca join` (added after the security audit, user decision 2026-11-16): unknown flags were taken as extra positional arguments and ignored, so a mistyped `--ca-cert` dropped the CA file and join fell back to the token's fingerprint. Join now uses the same helper (`parseFlagsAndPositionals`: flags before, between or after `<server-url> <token>`); an unknown flag, a flag without its value and a third argument are errors, and the error never prints the arguments (one is the join token). `TestJoinFlagsAnywhereAndRefusals`
- [ ] Not in this milestone: `events` and the two `benchmark` parsers also ignore unknown flags (2–4 flags each, read-only or local commands)
- [x] Independent review 2026-11-16 (`code-reviewer`: request changes for one defect, otherwise a faithful port — same 31/26/10 flags, fields, defaults and side effects; `security-audit`: no finding in the diff, no input leaves a security setting weaker than before). Outcome:
  - fixed — `cca init` setup script passed the unknown `--etcd-endpoints`; with this change every server set up by that script (also the non-HA Ansible role) would have failed to start → `--endpoints`, plus the shipped-unit-files test above
  - fixed — `registerCertificateFlags` took two `[3]*string` (order by convention) → `tlsFileFlagTargets` with named fields
  - fixed — boolean value errors still printed `-tls` → `--tls`
  - rejected — `unexpected argument %q` echoes a stray argument that could be a secret typed by mistake: it is the caller's own command line
  - rejected — no tests for the agent's incomplete TLS trio and `--storage-dir` rule: validation moved unchanged, not new behaviour
  - moved to M228 — `cca server --oidc-issuer` without `--oidc-client-id` builds the authenticator with an empty audience and `security/oidc.go` then skips the audience check (verified; pre-existing)
  - fixed (item above) — `cca join` treats unknown flags as extra positional arguments and ignores them, so a mistyped `--ca-cert` drops the CA file (verified; pre-existing)
  - noted, pre-existing — `--listen ""` and non-TLS `--listen 0.0.0.0:…` only warn
- [x] Unit tests, Deploy Testbed (run 43836945179 on 5a0751c green: servers and agents start through the new parsers, workers enrol with `cca join`)

### Phase 228 — OIDC Issuer Without Client ID Skips the Audience Check (M228, bug)

Found by the M227 security audit (2026-11-16), verified: `cca server --oidc-issuer <url>` without `--oidc-client-id` builds the external authenticator with an empty `Audience` (`buildExternalOIDCAuthenticator`, `cmd/cca/command_server.go`), and `BearerTokenAuthenticator` checks the `aud` claim only when an audience is configured (`security/oidc.go:153`). A token the same provider issued to any other application then authenticates as that user in CCattler. Authorization stays deny-by-default, so the caller gets what that identity was granted, but the token was never meant for CCattler. No shipped unit file or test uses the OIDC flags.

- [x] Failing test first: `TestServerFlagsOIDCIssuerNeedsClientID` (issuer alone and client ID alone accepted before the fix)
- [x] `cca server` refuses `--oidc-issuer` without `--oidc-client-id`, and the reverse, at startup (`finalizeServerCommandConfig`)
- [x] The authenticator fails closed: `OIDCAuthenticator` with no configured audience refuses every token instead of skipping the check (`security/oidc.go`, `TestOIDCRejectsEveryTokenWithoutConfiguredAudience`, failed before the fix). No production caller had an empty audience besides the case above; one test relied on it (`TestWorkloadTokenIssuerWithExistingKey`, now sets its audience), and `TestOIDCRejectsExpiredToken` now asserts it fails on the expiry
- [x] `aud` as a list (RFC 7519; some providers send one): was read as a string, so such tokens were always refused; now accepted when the list contains the client ID, any other shape refused (`audienceClaimContains`, `TestOIDCAudienceClaimAsStringOrList`, failed before the fix). `AUTHN_GRAPH.md` updated
- [x] Independent review 2026-11-16 (`security-audit` on the startup rule and the `cca join` change; no defect in the diff). Outcome:
  - fixed — authenticator skipped the audience check when none was configured → refuses (item above)
  - fixed — `aud` as a list always refused → accepted when it contains the client ID (item above)
  - fixed — `--` did not end flag parsing in `parseFlagsAndPositionals` (a flag after `--` was still read as a flag) → everything after `--` is an argument
  - confirmed — only two production authenticators exist: internal (audience `ccattler`, own signing key) and external (client ID, now always set); `SetExternalOIDCConfig`, `/api/auth/oidc-config` and `cca login` already require both values
  - noted, pre-existing, not in this milestone — a failed JWKS fetch at startup only warns and the server runs without external OIDC; only the provider's first public key is used, so a provider key rotation breaks validation until restart
- [x] Second `security-audit` 2026-11-16 on 5a0751c (the authenticator fixes and the `--` handling, written after the first audit; no critical or high finding; security, cmd/cca, api and integration tests pass). Outcome:
  - confirmed — no authentication outage: nothing in api/, agent/ or controllers/ builds an authenticator; both production authenticators have a non-empty audience; workload tokens are verified by the cloud provider, not by CCattler
  - confirmed — `aud` list handling refuses numbers, objects, null, a missing claim and non-string list entries; an empty entry cannot match
  - rejected — require `azp` when `aud` lists several audiences: a recommendation for ID tokens in OIDC Core; would refuse providers that omit `azp`; needs the provider itself to put CCattler's client ID into tokens for other clients
  - rejected — `--` given as the VALUE of a flag (`--node-id -- …`) is taken for the terminator, so later flags become arguments: fails closed (argument-count error or a failed join), never honours a flag after `--`, and nobody writes that
  - rejected — the audience mismatch error prints the `aud` claim with `%v`: only reached by a token the provider signed; identifier, not a credential
  - noted, pre-existing — user and workload tokens share issuer and signing key and are told apart only by `aud` (`ccattler` vs the cloud provider name); no exploit found (needs a provider named `ccattler` and a matching user record)
- [x] Unit tests, Deploy Testbed (run 43836945179 on 5a0751c green; the testbed does not use external OIDC, so the run shows only that nothing else broke)

### Phase 236 — Connection Changes Do Not Reach Running Instances (M236, bug)

Found in the M235 security audit (2026-11-16), verified in the code: `computeServiceConfigHash` (`agent/agent.go`) hashes env vars, config files and secret grant facts (`desired/service/{svc}/secret/*`) only. Connection facts (`desired/service/{svc}/connection/*`, `desired/connection/{name}`) and the image pull secret are not hashed, although the agent builds connection files and passwords from them (`collectConnectionSecretNames`, `addConnectionFileMounts`). So:
- a connection added or retargeted to a secret the service already has granted (same mount path, no new grant fact) leaves the running container with a missing or stale connection file and password
- a connection reference that lands after the agent's scan (an apply still writing, M235's race) starts the container without its connection file, and nothing restarts it
Flow 16 says "secrets — any change triggers restart"; in fact a new secret *value* (`cca secret set`) never restarts an instance either.

OpenSpec change: [`connection-and-secret-value-reload`](openspec/changes/connection-and-secret-value-reload/). Decided 2026-11-17: a changed secret value restarts its consumers (option 1), through a server-side value generation, never a digest; progressive replacement for all config changes split off to M239 (option A).

### Phase 235 — Instance Starts Without Secrets Applied Moments Later (M235, bug)

Found by the first WordPress push run (Deploy Testbed 43906605190, M232, 2026-11-16), verified on the testbed and in the code. Both WordPress instances ran with no `/run/secrets/` at all (MariaDB had its two), connected with an empty password (`Access denied for user 'wordpress' (using password: NO)`) and answered HTTP 500 for 300 s. `cca describe service wordpress` lists all nine secrets. Sequence:
1. `lang.WriteCompiledFacts` writes an apply's facts one `Put` at a time (`lang/compiler.go:1765`; 90 facts took 16:23:36.8–16:23:38.0). The agent started the WordPress instance at 16:23:37.08 and built its runtime spec before the service's secret facts were written, so the spec had no secret mounts and no `waiting-for-secrets` step.
2. After the 16 s image pull, `startInstanceAndPublishState` stores the config hash computed from the store *at that moment* (`agent/agent.go:1004`), which by then includes the secrets, not from the spec the container was started with.
3. `detectConfigChange` compares that hash with the store, finds them equal, and never restarts the instance. It stays without secrets until something else changes.
An earlier hand run passed only because of timing. Any service whose secrets (or config) land after its instance is placed is affected.

OpenSpec change: [`config-hash-before-start`](openspec/changes/config-hash-before-start/) (checklist in its `tasks.md`). Agent-side fix: the hash is taken before the container is built (as Flow 16 says), and a start with no config inputs stores a hash too. Atomic apply (one etcd transaction) is out of scope: it would not cover later grants or second applies, and etcd caps a transaction at 128 operations by default.

### Phase 233 — Crash-Looping Containers Restart Without Back-off or Count (M233, bug)

Found in M232 (task 3.1, verified in the code 2026-11-16) from the MariaDB crash loop seen in M231. When a container exits, the agent's reconcile loop (`agent/agent.go`, the `!runtimeStatus.Running` branch) publishes the exit reason and calls `reconcileDesiredInstance` at once: the instance is restarted in place on every cycle (about every second), its state stays `running`, and it never becomes `failed`. So:
- the failure controller's crash-loop back-off (`derived/crash-loop/<service>`, `controllers/failure.go`) never starts, because it counts `failed` instances only
- `observed/instance/{id}/restarts` has readers (`cca describe`, `/api/status`) but no writer anywhere, so every instance shows 0 restarts
- each in-place restart creates a new network namespace and CNI `host-local` gives it the next IP, so probe messages and endpoints refer to an IP from an earlier attempt (seen as probe `10.92.128.130` vs instance `10.92.128.140`)

OpenSpec change: [`crash-loop-backoff`](openspec/changes/crash-loop-backoff/) (checklist in its `tasks.md`). Decided 2026-11-16: back-off in the agent, in place, like Kubernetes' kubelet (option 1). Keeping the IP across in-place restarts is wanted but split off to M237; M233 verifies that old IPs are released meanwhile.

### Phase 287 — T19 Judges a TLS Refusal by curl's Exit Code (M287, test bug)

Found in Deploy Testbed run 45995761994 (2026-11-27, on 91c9e1e, an M283 iteration run). Milestone by user decision
("yes").
- **What happened:** gate-tls T19 failed with "etcd did not refuse the gate certificate at the handshake (000 55)".
  etcd did refuse: curl exit 55 (send error) means the TLS alert arrived while curl was still sending. In the M280
  closing run, the same refusal arrived during receive (exit 56). T19 accepts only exits 35 and 56 (M280 rework 4,
  test/e2e/gate_tls_checks.sh).
- **Classification:** a test bug (the same code passes or fails by timing). Recorded; not rerun until fixed.
- **Fix:** T19 recognizes a refusal by the TLS alert in curl's error output (`unknown ca`, `bad certificate`,
  `certificate required`), not by the exit code. Any other failure (timeout, connection refused, DNS) stays a FAIL.
  The local harness shows both timings counted as a refusal, and a wrong-key or down-endpoint case still failing.
- **Priority:** it blocks M283's closing run, since T19 runs in every full run. It is done with the M283 rework
  after the usage reset, before that closing run.

OpenSpec change: [`t19-tls-alert-refusal`](openspec/changes/t19-tls-alert-refusal/). Approved by the user 2026-11-30 ("go").

### Phase 286 — setup.sh Stops Editing the Host Firewall (M286, bug)

Found after the M280 release (2026-11-26). Milestone by user decision ("yes create milestone").
- **What setup.sh does today:** with firewalld or ufw active, the `setup.sh` from `cca init` edits the host
  firewall (cmd/cca/command_init.go:734-759): 4789/udp, 9770/tcp, 2379/tcp from `--etcd-client-cidr` networks, ufw
  route rules on `cca-vxlan0`, and firewalld masquerade.
- **Bug:** it does not open 15353/udp (cluster DNS, which worker agents query on the control plane) or the gate ports.
  On a multi-node cluster with firewalld or ufw active on the control plane, worker DNS fails.
- **Design problem:** the product edits the user's firewall. The user's direction since M280's peer-firewall
  removal is that firewalling is the operator's job.
- **The Kubernetes model:** kubeadm never touches the firewall. Its preflight detects firewalld and warns, and its
  docs list the required ports.

Wanted:
- **First:** verify on a RHEL-family VM with firewalld, and on Debian with ufw, whether containers on a *single* host
  need the masquerade or forwarding rules (container egress, VIP, gate). On a single host no port needs opening.
- **`setup.sh` stops changing firewalld and ufw.** When either is active, it prints the exact commands for the
  ports this cluster needs (all of them, 15353/udp included), plus any forwarding rule the first step proves
  necessary. It never runs them.
- **One source for ports:** the guide's port table (website/installation.md "Ports and firewalling") and the
  printed commands come from it; a test checks that they agree.
- **A test:** the generated script runs no `firewall-cmd` or `ufw` command that changes state.
- **Docs:** the guide's RHEL and Debian sections, and the M279 text that says setup.sh opens ports.

To be proposed as an OpenSpec change.

### Phase 285 — The Rollout Determinism Test Reads the Wall Clock (M285, test bug)

Found during M280 rework 4 (2026-11-25): `TestDeterministicPlanVerification/rollout` failed once under -race, with
timestamps one second apart.
- **The cause:** the test case builds `NewRolloutController()`, whose `Now` defaults to `time.Now`
  (controllers/rollout.go:58). Only the failure controller's clock is frozen (write_domain_test.go), so two reconciles
  straddling a second boundary differ.
- **Fix:** freeze `Now` in the rollout case.
- **Also:** check the other cases for controllers with an injectable clock that is left unset. A test that compares
  two reconciles must inject every clock.
- **Found on 2026-11-30:** warm-zero is a second case with a live clock.

OpenSpec change: [`determinism-test-clocks`](openspec/changes/archive/2026-11-30-determinism-test-clocks/)
(approved by the user 2026-11-30; released v1.102.0-beta and archived 2026-11-30).

### Phase 284 — Concurrent First Start Can Refuse a Complete Keyring (M284, bug, to reproduce first)

Found as `TestKeyringConcurrentBootstrapAgrees` failing once under full-suite load during M280 rework 3 (2026-11-25;
already noted as flaky before). It passes alone (30/30). Milestone by user decision ("3 milestone").
- **Likely cause:** a check-then-act race. `NewKeyringEnvelopeCodec` reads `keyring/active` (absent), then
  separately scans `keyring/` (security/keyring.go:124-128). If another replica commits its bootstrap transaction
  between the two reads, the scan finds that complete keyring and returns "keyring is incomplete … restore the
  keyring from an etcd backup". The replica then refuses to start.
- **Real-world effect:** two control-plane replicas starting for the first time at the same moment. One can fail
  with a misleading "restore from backup" error.
- **First:** reproduce deterministically, e.g. with a store hook that commits the other replica's bootstrap between
  the Get and the Scan.
- **Then fix:** after a lost race, re-read `keyring/active` before declaring the keyring incomplete, or retry the
  whole load once. Never weaken the real refusal: keys present but `active` missing must still refuse.
- **Note for M283:** its signing-key bootstrap uses the same create-only pattern and must not copy this race. "A
  losing replica loads the winner's key" must re-read after the lost transaction.

OpenSpec change: [`keyring-bootstrap-race`](openspec/changes/archive/2026-11-30-keyring-bootstrap-race/) (approved by
the user 2026-11-30, "go"; released v1.101.0-beta and archived 2026-11-30).

### Phase 283 — API Tokens Survive Restarts and Work on Every Replica (M283, security bug)

Found during the M280 rework (CR-H1), 2026-11-25; confirmed in the code by the main session and by the user's review
(design approved by the user the same day).
- **The bug:** `cca server` creates a new ECDSA signing key in memory at every start (`NewWorkloadTokenIssuer`,
  security/workload_token.go:31, called at cmd/cca/command_server.go:658). User JWTs share that key
  (security/user_token.go:37-43), and the internal JWT authenticator verifies only against it. Nothing persists or
  shares it; `NewUserTokenIssuerWithKey` has no production caller.
- **Effects:**
  - every `cca user token` token, including the guide's step 3, dies at any server restart;
  - in HA, a token works only on the replica that minted it, so the same token gets 200 or 401 depending on the
    replica;
  - `/oidc/jwks` changes at each restart and differs per replica.
- **Not affected:** the local admin token and external OIDC tokens. The workload federation impact is limited:
  `CredentialBrokerController` has no production caller (dead code, to resolve here or record).
- **Introduced in:** 268e627 (M26, an in-memory key for workload identity) and 3dd58f8 (user tokens on that key).
- **Also found:** no maximum token TTL (`MintUserToken` only defaults to 8h).

**Approved design (user review, 2026-11-25):**
1. **The signing key lives in the existing keyring.**
   - It is generated only when the signing-key state is truly uninitialized.
   - It is sealed with `KeyringEnvelopeCodec`, bound to a stable store key, and committed with a create-only
     transaction (revision 0).
   - A replica that loses the race loads the winner's key.
   - Every replica loads the same key before it issues or accepts internal JWTs.
2. **Fail closed.** A missing, corrupt or unreadable key on an established cluster refuses startup and never
   regenerates. An initialization marker, committed atomically with the first key, tells first start apart from
   loss. A wrong root key refuses to serve.
3. **Rotation by `kid`.**
   - One active private key signs.
   - Verification selects the public key by `kid` from a shared key set.
   - JWKS publishes every key that may still have valid tokens.
   - A retired key is removed only after the maximum token TTL plus clock skew since its last issuance.
   - A maximum token TTL is defined and enforced.
   - The internal authenticator gets key selection, not one public key.
4. **M216 user revocation (record-revision check) stays intact.**
5. **One-time invalidation:** tokens from the old ephemeral keys cannot be preserved. The changelog says so.

**Refinements from the second review (user, 2026-11-25):**
- **The keyring primitives are confirmed in the code:** `SealEnvelopeForKey` and `OpenEnvelopeForKey` bind the
  envelope to the store key (security/envelope_codec.go:111-125), and `ErrKeyringRootCheckFailed` stops a replica
  with a different root key (security/keyring.go:81).
- **The private key never leaves the control plane:** not to agents, secret APIs, status, logs or audit records.
  Add a test.
- **Rotation is coordinated through the store,** so no replica picks an active key on its own. A new active key
  must be loaded by every verifier before it signs.
- **Key retention covers the maximum token TTL, clock skew and external JWKS caching.** Federation failures can be
  delayed until a verifier's cache refreshes. Retention test: an old public key is never removed while tokens signed
  by it can still be valid.
- **Scope of rotation here:** only the multi-key verification contract (selection by `kid`, retention) and its
  tests. An operator-facing rotation workflow is a later milestone.
- **Before claiming a federation impact,** verify the active workload-token minting path. The credential broker has
  no production caller.

**Acceptance tests:**
- concurrent first start converges on one key;
- a token survives a restart;
- an A-issued token is accepted by B, and every replica publishes the same JWKS;
- rotation: new tokens use the new key, and old ones stay valid until expiry;
- a missing or corrupt key refuses startup;
- a wrong root key refuses to serve;
- user deletion and user recreation still reject old tokens.

**Testbed:** the deploy run creates an `e2e-admin` user and uses its `CCA_TOKEN` across server restarts and
replicas: the guide's step 3, replayed.

OpenSpec change: [`persistent-token-signing-key`](openspec/changes/persistent-token-signing-key/) (checklist in its `tasks.md`). Approved by the user 2026-11-26 ("go"), including the four additions: cluster-wide issuer URL, keyring operations carry the key, `keyring/token-signing/` placement, `--max-user-token-ttl` 24 h.

### Phase 281 — The Testbed Load Balancer Forwards to Gates (M281, testbed)

Decided with the user on 2026-11-25, during the M280 review.
- **The problem:** caddy-sync (`scripts/caddy-sync.sh`) reads raw store facts through `/api/state`: routes, derived
  backends, node addresses and overlay subnets. It needs an API credential that must be renewed, and it points
  Caddy straight at container IPs.
- **Why not serve that without credentials:** it would expose the internal network map and break the
  deny-by-default rule.

Wanted (the Kubernetes and cloud load-balancer model: the external load balancer sends traffic to the nodes'
ingress, never to pods):
- **Caddy forwards each gate hostname, or `*`, to the gate nodes;** the agents' gate proxies route to the backends.
- **No API credential, no token renewal, no overlay host routes** on the testbed host.
- **Check first:** that the gate proxy listens on node addresses for every route the testbed exposes, and how TLS
  fits (SNI passthrough, or Caddy terminating TLS in front of HTTP gates).
- **Until then:** M280's closing run gives caddy-sync a fresh least-privilege service user and token on each run.
**Found on 2026-11-25** (design/gate-tls-termination.md:118-150, scripts/caddy-sync.sh:100-115):
- **Today the testbed bypasses the product's ingress.** Caddy terminates TLS with its own internal CA (`tls internal`
  plus `on_demand`) and sends plain HTTP straight to container IPs, so gate certificates and the gate proxy are never
  tested from outside.
- **The gates already do everything a load balancer needs.** Every agent with `--proxy` builds its host table from
  all `desired/route/*/host` facts every 5 s, so new routes work on every node. With `--proxy-tls-listen` (node:443)
  it terminates TLS itself with the gate certificate chosen by SNI.

**History:**
- **M94** introduced Caddy on the testbed host, and commit 40a1fa0 (2026-10-20) added caddy-sync. No reason for Caddy
  is recorded. The likely one is Caddy's on-demand TLS (`tls internal` plus `on_demand`): a certificate for any new
  hostname, with no configuration.
- **The product chose its own gate proxy over Caddy/Envoy** (design/gate-tls-termination.md:226). Since M170 the
  gates terminate TLS per hostname by SNI themselves.
- **M170 recorded the bypass** as finding F5 and listed "Caddy TLS passthrough on the testbed host" as future work
  (design/milestones/m170-gate-tls-e2e.md:20, :86). M281 is that follow-up.

**Planned design: L4 forwarding, like a cloud network load balancer.**
- **Forwarding:** the testbed host forwards TCP 80 and 443 unchanged to the nodes' gate proxy ports, with health
  checks, written once per deploy run from the VM inventory.
- **What goes away:** no TLS on the host, no certificates, no token, no API reads, no overlay host routes. The
  caddy-sync service, script, unit and install step are removed.
- **New routes and new TLS gates** work without any change on the host. Clients verify gate certificates with
  `gate-https-ca.pem`, which tests the product path end to end.
- **New hostnames need DNS:** a wildcard record, or `/etc/hosts` lines in the tests.

**Tool: HAProxy replaces Caddy (user decision, 2026-11-25).**
- **Configuration:** two TCP frontends (80, 443) in `mode tcp`, with the nodes' gate proxy ports as backends with
  `check`. It is written once per deploy run from the VM inventory.
- **Why HAProxy:**
  - true TLS passthrough, so external clients verify the real gate certificate;
  - active health checks in the free version;
  - `send-proxy-v2` ready for real client IPs;
  - no custom build: Caddy needs the third-party `caddy-l4` plugin for passthrough, and nginx open source has only
    passive health checks.
- **The tool does not remove the API access by itself;** forwarding to the gates does.
- **Removed:** Caddy, caddy-sync.sh and its unit, and the install step.
- **Changed:** the host setup script and `design/deploy-host.md`.

**Sequence and model (user's reviewer, 2026-11-25):**
- **The sequence:** M280 closes first, with caddy-sync disabled; M281 follows right after.
  - M280's gate coverage is the direct-node test (gate_tls_checks.sh).
  - The external route path and the Caddyfile assertion (cluster_test.sh:1088-1107) are deferred here, not passed.
  - External testbed URLs are unavailable until M281.
- **Forwarding:**

  | Frontend | Backend | Mode |
  |---|---|---|
  | TCP 80 | agent nodes, port 8080 (`--proxy-listen`) | TCP passthrough |
  | TCP 443 | agent nodes, port 443 (`--proxy-tls-listen`) | TCP passthrough |

  These are the defaults in cca-agent.service.j2:12-13.
- **Backends:** only nodes that run the agent's gate proxy (the same rule as `vm_has_active_agent`). Control-plane
  VMs without an agent are left out.
- **Health checks:** TCP checks prove that a listener is up, not that a route or certificate works.
- **External tests** must check SNI routing and that the real gate certificate is presented, verified with
  `gate-https-ca.pem`. They replace the deferred Caddyfile assertion.
- **TLS is never terminated on HAProxy.**
- **Client IPs:** without PROXY protocol, gates see HAProxy's address; this is documented. `send-proxy` stays off
  until the gate proxy parses it.

**Open, for the proposal:**
- **The agents' flags:** verified as the defaults (8080 and 443, cca-agent.service.j2:12-13); check the deploy
  inventory for overrides.
- **Client IPs:** at L4 the gates see the host's IP, not the client's, unless the gate proxy supports the PROXY
  protocol (it matters for sticky sessions and rate limits).
- **Dependence on host routes:** check whether any e2e check relies on caddy-sync's host routes to container IPs.

To be proposed as an OpenSpec change.

### Phase 282 — The Debug Proxy Accepts an Agent Certificate of Any Usage (M282, bug, to confirm first)

Found in the M280 security audit (SA-L5, PLAUSIBLE, pre-existing):
- **The bug:** `api/node_debug_proxy.go:184` verifies the agent debug server's certificate with ExtKeyUsageAny. On
  clusters from before M280, a gate certificate whose host equals a node ID could pass as that agent's debug server
  for anyone with a network position between the server and the agent.
- **First:** reproduce it.
- **Then:** require a usage or identity that only agent debug servers have. Note that joined node certificates are
  ClientAuth only today.

### Phase 280 — Every Cluster-CA Certificate Is an etcd Root Client (M280, security bug)

Found in the M279 security audit (2026-11-24), verified in the code. Priority (user, 2026-11-24): before M278. Design decision (user, 2026-11-25): option A, separate CAs per purpose as Kubernetes does (gate/serving CA never trusted for client auth, etcd CA for etcd clients only, cluster CA for node and server identities); also covers the mTLS CommonName mapping found 2026-11-25 (security/authn_mtls.go maps any cluster-CA client cert to node:<CN>, and the server principal node:<server CN> is cluster-admin).
- **What happens:** etcd trusts the cluster CA (`ETCD_TRUSTED_CA_FILE=/etc/ccattler/pki/ca.pem`) with client-certificate auth and no etcd RBAC, so any leaf certificate the CA issues with the ClientAuth usage is a full-rights etcd client.
- **The gate-certificate path:** `RouteTLSController` asks for gate certificates with `CommonName` set to the route's hostname (`controllers/route_tls.go:162`), and `CertificateAuthority.IssueCertificate` gives every such certificate ServerAuth **and** ClientAuth (`security/ca.go:211`). The private keys are delivered to the gate-proxy nodes, so whoever holds a gate key can read and write the whole fact store, secrets included, when they can reach 2379/tcp.
- **To investigate first:** whether anything else, such as the API server or agent endpoints, accepts a cluster-CA client certificate by its CommonName. A route hostname is chosen by a `workload.create` user; M171 closed the same kind of hole for join tokens.

OpenSpec change: [`separate-cluster-cas`](openspec/changes/separate-cluster-cas/) (checklist in its `tasks.md`). Approved by the user 2026-11-25 ("do 2": go, full review rigor). Earlier wanted (to be designed): gate and other serving certificates without ClientAuth; etcd clients limited to a dedicated client CA or to known identities (etcd RBAC or a separate CA, compare Kubernetes, whose etcd trusts only its own etcd CA); a test that a gate certificate is refused by etcd and by the API. M279 limits who can reach 2379/tcp; that narrows the exposure but does not fix this. To be proposed as an OpenSpec change.

### Phase 279 — RHEL-Family Install Works (M279, bug)

Found 2026-11-24 by following `website/installation.md` on a fresh Rocky Linux 9.8 VM (SELinux enforcing, firewalld on). The cluster worked only after six workarounds; four of the problems are bugs in shipped code:
- install.sh leaves `cca` with an SELinux label systemd cannot execute;
- setup.sh needs a distribution etcd unit, and suggests a `dnf install etcd` that does not exist;
- setup.sh never opens 2379/tcp;
- the agent finds CNI plugins only in `/opt/cni/bin`.

User decisions 2026-11-24: one milestone for the code fixes and the RHEL-family guide (option a); containerd from Docker's repository.

Scope correction during apply (user decision 2026-11-24, option a): the install.sh fixes go into the published root `install.sh` (its `sudo mv` keeps the temp label), not `scripts/install.sh`. Its prerequisite check also accepts the distribution CNI directories, and its guide link follows the renamed "Prepare a fresh host" section.

Approved by the user 2026-11-24 ("go implement it"); implemented on branch `m279-rhel-family-install` so M267's release is cut without it. OpenSpec change: [`rhel-family-install`](openspec/changes/archive/2026-11-25-rhel-family-install/) (archived; specs [binary-install](openspec/specs/binary-install/spec.md) and [host-setup](openspec/specs/host-setup/spec.md)). Released in v1.98.0-beta. Proven by the guide followed literally on the reverted Rocky VM and on the Debian docs host.

### Phase 278 — A Moved Instance Keeps the Source's IP When Its Own IP Is Unknown (M278, bug)

Found in the M267 round-9 review (2026-11-24), verified in the code (`agent/agent.go` `instanceIdentityChanges`). A state publish writes `observed/instance/{id}/ip` only when the IP resolved: `resolvePublishedContainerIP` returns `""` when the network provider fails to allocate, or when the runtime gives no or an invalid IP. Nothing deletes the old value. After a move, the target can then publish `running` with node = target while `ip` still holds the source's IP, so endpoints and the data plane send traffic to the source's address. That breaks the M267 rule "state, node and IP never split" (D4, Flow 35). It is rare in production, where the IP comes from nerdctl's `.NetworkSettings.IPAddress`.

Wanted: a publish of a serving state never leaves an IP from another node. Either delete `ip` (and `network/allocation`) in the same transaction when no IP resolved, or do not publish `running` without an IP. A sweep case in the M267 publish-rule test covers it. User decision 2026-11-24: its own milestone (bugs first), not part of M267. To be proposed as an OpenSpec change.

### Phase 276 — Security and Trust Proven by Evidence (M276)

Requested 2026-11-24 (user: "we should have such a milestone, as soon as possible"; the intent: someone who finds CCattler and wonders whether it is a scam or malware can check that it is not, without trusting the project). M277 ("Users Can Verify What They Install") was merged in as part A the same day (user: "merge them"), because part A answers that question directly. Absence of security issues cannot be proven; what can be proven is each property the project claims, checked again on every change, as Kubernetes (signed releases, third-party audits, CIS Benchmark with kube-bench by a third party) and Vault (published security model, external audits) do.

**Part A — users can verify what they install** (first). Every proof can be checked by a user without trusting the project:
- **The binary is the published code:** reproducible builds (`-trimpath`, pinned toolchain, no cgo), where a CI job rebuilds a release and compares bytes; cosign keyless signatures bound to the release workflow, SLSA provenance and an SBOM (as Kubernetes since 1.26); install.sh verifies signature and checksum before installing.
- **No data leaves the host unless configured:** a written network-egress rule (no telemetry; outbound only to configured registries, cloud APIs and the OIDC issuer); a deploy check that logs every outbound connection of the `cca` processes and fails on an unlisted destination; an air-gapped install test.
- **The host is not broken:** a documented host footprint (files, units, nftables tables, interfaces, sysctls, modules); a fresh-VM test that diffs host state before install and after uninstall (empty diff) and checks that existing firewall rules survive; `systemd-analyze security` scores with NoNewPrivileges, limited capabilities and ProtectSystem. Relates to M251 (`cca preflight`).
- **Public signals:** OpenSSF Scorecard and Best Practices badges; public commit history and answered issues; packaging where reviewers look at it (Homebrew, Debian) later; the external audit in part B.
- **"Is CCattler safe to try?" page** on the website: each piece of evidence above with the command that checks it (`cosign verify`, checksum, rebuild-and-compare, Scorecard link, egress test result), plus a "try it in a throwaway VM" guide.

**Part B — security claims proven by tests**, in order of value:
- **Threat → control → test:** every threat in `design/threat-model.md` maps to a control and every control to a named test or deploy check, in an OpenSpec security spec. A control without a test is "planned", not "done". This overlaps M268's security-model marking; merge that part into this milestone when proposing.
- **Exhaustive authorization matrix:** every API route × capability has an expected answer (deny by default, 403 without the capability, no bypass without `--tls`), generated from the route table, so a new route without a rule fails CI. Builds on the `api-route-authorization` spec.
- **Fuzzing** (`go test -fuzz`) of untrusted input: DSL parser, API JSON, CSR and enrollment, fact-key and name splitting.
- **Scanners:** add `govulncheck` (reachable vulnerabilities) and `gosec` next to CodeQL and Trivy (signed releases, provenance and the SBOM are in part A).
- **Adversarial deploy checks** (extending the M214 replay): secret values never appear in etcd in plaintext, in logs or in `cca` output; a join token cannot mint an admin certificate; a workload cannot reach the agent debug API.
- **Hardening benchmark and checker** (added 2026-11-24, user; it helps operators harden their own cluster, it does not show a newcomer that the software is safe, which is part A's job): a "CCattler Hardening Benchmark" in the CIS format: per control an ID, the rationale, an audit command and the remediation. A `cca security-check` command runs every audit on a host and reports pass/fail, as kube-bench does for the CIS Kubernetes Benchmark; the deploy run executes it. Relates to M251 (`cca preflight`). It is not called a CIS Benchmark: CIS publishes those through its own community process, which can be asked for once there are users.
- **Disclosure process:** `SECURITY.md` (supported versions, how to report, response times), GitHub private vulnerability reporting turned on, fixes published as GitHub Security Advisories with CVE IDs.
- **Written security model, public:** a user-facing version of `design/security-model.md` and `threat-model.md` on the website, each control marked implemented, tested or planned.
- **Continuous fuzzing:** ClusterFuzzLite in GitHub Actions; OSS-Fuzz once adoption qualifies.
- **External review:** an independent audit or pentest once the above is in place. Funding routes: OSTIF, OpenSSF Alpha-Omega, Sovereign Tech Agency, or CNCF (Sandbox projects); firms such as Trail of Bits, NCC Group, Cure53, X41 and Ada Logics. The report and its fixes are published (procedure added 2026-11-24, user):
  1. **Contract:** the full report may be published after the fixes, and a retest of the fixes by the auditor is booked, with its result published too.
  2. **Fixes under coordinated disclosure:** the report stays private while critical and high findings are fixed, in a fixed window (30–90 days). Each finding becomes an OpenSpec change (bugs first), with a regression test that reproduces it and is named in the spec. Each vulnerability gets a GitHub Security Advisory with a CVE ID, published with the release that fixes it.
  3. **Publication:** the unedited report goes in `docs/security/audits/<year>-<firm>.pdf`, plus a findings table on the website's security page with the ID, severity, status (fixed in a version, accepted risk with its reason, or won't fix with its reason) and evidence (commit or PR, regression test, advisory, retest result). Findings are linked into the threat → control → test map, and the changelog names the finding IDs.

To be proposed as an OpenSpec change, right after M267 closes.

### Phase 275 — Fact Key Constructors Split by Subject (M275, refactor)

Requested 2026-11-24 (user: "refactor keys.go"; option A, a pure move, chosen over option B, shared helpers that rewrite every constructor). `types/keys.go` holds all 336 key constructors in 2,634 lines (one of the five large files in the M259 measurement). They move unchanged into one file per subject (`keys_service.go`, `keys_instance.go`, `keys_node.go`, …). `keys.go` keeps the layer prefixes, the shared scan prefixes and a file map. No name, signature or key path changes. The move is checked by a line-multiset diff against the base commit. Starts after M267 rework 3f is committed. Approved by the user 2026-11-24 ("go for m275"); implemented in its own worktree while M267 3g is in progress in the main tree.

OpenSpec change: [`split-type-keys`](openspec/changes/archive/2026-11-24-split-type-keys/) (archived; no spec, pure move). Released with M267 in v1.97.0-beta.

### Phase 274 — Process Gates Enforced (M274)

Decided 2026-11-23 (user), after reviewing an external "deterministic code factory" instruction pack whose own first limitation is that CLAUDE.md and rules steer the agent but enforce nothing. Several CCattler process rules exist only as instructions (CLAUDE.md, `openspec/config.yaml`). The same day, a YAML mistake in `openspec/config.yaml` silently dropped every proposal rule: the CLI only warned "ignoring this artifact's rules", and nothing failed.

Wanted, each as a CI check or a script gate with a test:
- **Specs validated in CI:** `openspec validate --strict` over every open change and the main specs (`openspec/specs/`); a required check.
- **Config parsed in CI:** a step that fails when the OpenSpec CLI reports an ignored or malformed rule in `openspec/config.yaml` (for example by running `openspec instructions <artifact> --json` for each artifact and failing on the warning).
- **Release needs its evidence:** `scripts/release.sh` refuses to release unless every task in the milestone's OpenSpec change is ticked and the change records its closing run ID(s), and each recorded run is a passing full Deploy Testbed run (`RUN_KIND: full`, read through `gh`) on the release commit or an ancestor; for M267-style decisions (two consecutive runs) the count comes from the change's tasks. A test for `release.sh` covers each refusal.

Not in scope: reviewer duties that need judgement (red tests confirmed on the base commit), code rules (M259). After M267 closes. To be proposed as an OpenSpec change.

### Phase 273 — Zero-Gap Instance Moves (M273)

User decision 2026-11-23 on M267 finding N1: M267 keeps in-place moves under the same instance ID (option A), which leave a short gap (one backend for a multi-instance service, a short outage for a single-instance one). Option C, this milestone: a move creates a new instance on the target, waits for it to run (and be ready), then stops the old one, as a rollout does (start new, then stop old). It keeps the one-ID/one-observed-record rule. Design questions: reuse the rollout controller or a move intent; how secrets, volumes and endpoints hand over; what happens when the new instance never becomes ready (cancel the move, keep the old one). Triage: [design/plans/review-triage-2026-11-23.md](design/plans/review-triage-2026-11-23.md). To be proposed as an OpenSpec change.

### Phase 272 — Scale Benchmark With a Write Budget (M272)

From the external reviews of 2026-11-23: synthetic load tests exist (200 nodes / 5,000 workloads in memory), but nothing measures the real control plane at scale. Wanted: a repeatable benchmark (simulated agents against a real etcd and `cca server`) at 100, 1,000 and 10,000 instances and 10, 50 and 100 nodes, measuring etcd writes, watch events and revisions per second, reconcile latency per controller, scheduling throughput, and server memory and CPU; a written write budget (for example, at steady state no writes per running instance per second) checked by the benchmark; results stored per release. Depends on M266 (unchanged writes). To be proposed as an OpenSpec change.

### Phase 271 — Control-Plane Outage Behaviour (M271)

From the external review of 2026-11-23 (etcd is the platform's database, message bus and coordination system): what happens when etcd or `cca server` is unavailable has never been tested end to end. Wanted, each proven on the deploy cluster with numbers in the run summary: with etcd stopped for 30 s and for 10 minutes, running containers keep running, VIP traffic keeps flowing on the existing data plane, agents neither stop nor restart workloads they cannot confirm, and after recovery (including a compacted watch revision) the cluster converges without churn; the same with a network partition of one worker. Gaps found become fixes in this milestone. Related: M184 (HA quorum and failover), M269 C8. To be proposed as an OpenSpec change.

### Phase 270 — Real-Etcd Test Tier (M270)

From all three external reviews of 2026-11-23 and M243/M266 (the memory store hid write loops): unit and integration tests run on `MemoryStore`, whose semantics differ from etcd. Wanted: a CI job with a real etcd (single member, started by the test) covering transactions with unchanged puts, watch ordering with concurrent writers (moves the `TestWatchEventOrdering` gap here), compaction and watch restart, lease expiry, compare-and-swap conflicts, server restart recovery, and several controllers reconciling together; plus the full deploy → scale → update → rollback lifecycle test (also from the Test gaps list). The `etcd_integration` tag becomes a required check. To be proposed as an OpenSpec change.

### Phase 269 — Reconciliation Consistency Contract (M269)

From the external review of 2026-11-23 ("develop a formal reconciliation consistency contract") and this week's findings (M262, M265, M266, M267). Draft with current status per guarantee: [design/plans/reconciliation-consistency-contract.md](design/plans/reconciliation-consistency-contract.md). Guarantees C1 (one snapshot) and C4 (no unchanged writes) are M265 and M266; C3 (absence) and C6 (fencing) stay in M180; C8 (compaction) is tested in M270. This milestone writes the contract as a spec, adds declared read sets for the controllers that act on agent facts (C2), per-controller output caps and deferral metrics (C5), and a fairness test (C7). To be proposed as an OpenSpec change after M265 and M266.

### Phase 268 — Docs State What Is Done (M268, docs)

Found 2026-11-23: two of three external reviews, and the stop-time review check twice, read open milestones (M265, M266, M267) as completed, because the milestone table's text is changelog prose written in the past tense for `release.sh`, and the table mixes released and open rows without a status. One review also found the security model naming M181 as the fix for store isolation while M181 is open, and asked the security docs to separate implemented, tested, partly implemented, planned and accepted risk.

Wanted: a Status column in the milestone table (`open`, `in progress`, `released vX.Y.Z`), which `release.sh` sets on release and checks (a release of a row not `in progress` fails); a test that every row has a status; the security model and threat model mark each control's status the same way, with a test that every control has one. To be proposed as an OpenSpec change.

### Phase 267 — Rebalancing Moves Instances Onto Nodes They Don't Fit (M267, bug)

Found in the M262 closing full run 45211387656 (2026-11-23, failed), verified in the code and live on the deploy cluster. `selectRebalanceTarget` (`scheduler/scheduler.go`) picks the target by instance count only and never checks that the instance's CPU and memory requests fit the target, although `aliveCandidates` carries each node's remaining capacity. On the deploy cluster (ctrl 9–10 instances, worker-2 3–4 instances with memory allocation at 99–101%), whoami looped every ~6 s: created → placed on ctrl (placement checks resources) → running → rebalanced to worker-2 (count only) → stopped → replacement placed on ctrl. worker-2 started about 40 whoami instances between 16:04 and 16:08, and the loop was still running after the run ended. The run failed because one whoami replacement was still pending at the final check. Pre-existing; reachable since M243, which made requests count (before, every request was 0, so placement and rebalancing agreed). M262 does not touch rebalancing.

Wanted: a rebalance target must fit the instance's requests with the same check placement uses (Kubernetes' descheduler evicts only pods that fit another node, `NodeFit`), and a node over its allocation never receives a move; a test with a count-imbalanced but memory-full target proves no move; a deploy check counts whoami instance IDs over the run (churn shows up even when the final state is fine). Also find out who stops the moved instance on the target, and whether count-based rebalancing should weigh resources at all. Blocks reliable closing runs.

Found while proposing (live, 2026-11-23): who stops the moved instance is the **source** agent. `cleanupUndesiredInstance` (`agent/agent.go`) writes `observed/instance/{id}/state = stopped` for a container whose instance moved to another node (same ID), and since M241 `stopped` is final, so the target agent cannot publish `running` and the instance controller replaces it. Every rebalance move so far was a stop plus a new instance.

OpenSpec change: [`rebalance-respects-fit`](openspec/changes/archive/2026-11-24-rebalance-respects-fit/) (archived; spec [instance-rebalancing](openspec/specs/instance-rebalancing/spec.md)). Released in v1.97.0-beta, together with M275. Proposed 2026-11-23: a rebalance target must fit the requests (one fit helper shared with placement) and carry no memory-pressure marker (D1); the source agent does not mark a moved instance stopped (D2); the deploy run fails on whoami instance churn (D3).

Decisions 2026-11-23 (user, after review round 1 and three external reviews): moves stay in place under the same ID with a documented short gap and safeguards (option A; zero-gap moves → M273). **M267 closes on two consecutive full Deploy Testbed runs**, both passing with the whoami-churn check at zero unexplained instance IDs (stricter than M231's one run, for this milestone only).

### Phase 266 — Agents Rewrite Unchanged Instance State Every Second (M266, bug)

Found in the M262 testbed check (2026-11-23), verified in the code. Every running instance's unchanged `observed/instance/{id}/state = running` is written once per agent cycle: `cca watch observed/instance/` counted 20 puts per instance in 20 s on the deploy cluster (7 instances, 7 writes/s; 1000 instances would be 1000 etcd writes/s). Each write wakes every controller watching `observed/instance/` (scheduler, rollout, endpoints, cluster scaling, instance GC and more). Cause: `publishInstanceStateUnlessStopped` (`agent/agent.go`, M241 2i.1) commits its compare-and-swap transaction even when the state is the same. The plain `EtcdStore.Put` skips unchanged values, but etcd transactions do not; the memory store's `Transaction` does skip them (`store/memory.go`), so unit tests on the memory store cannot see this class of write loop (the same blind spot M243 3g.1 worked around with an `etcdLikeStore` test wrapper).

Wanted: the agent skips the transaction when the stored state already equals the observed state (Kubernetes' kubelet status manager only patches a changed pod status); the memory store's transactions behave like etcd's for unchanged puts (a new revision and a watch event), or a shared test store does, so write loops show up in unit tests, and every existing test still passes or its write loop gets fixed; a test counts agent state writes over several cycles with nothing changing. Check other `Transaction` callers that put unchanged values.

OpenSpec change: [`agent-unchanged-state-writes`](openspec/changes/agent-unchanged-state-writes/) (checklist in its `tasks.md`). Proposed 2026-11-23: the agent compares before it writes (D1), the controller runner drops puts whose value equals the scanned one, like the Kubernetes API server's no-op update (D2), and the memory store treats unchanged puts in transactions as etcd does (D3).

### Phase 265 — Controllers Read Watched Prefixes at Different Revisions (M265, bug)

Found in the M262 testbed check (2026-11-23), verified in the code. `Runner.scanFactsForController` (`controllers/runner.go`) scans each prefix of a controller's `Watch()` with its own `ScanWithRevision` call, so one reconcile can combine store revisions. Seen: instance GC deleted a stopped instance and its `controller_stopped` marker atomically (rev 4528), yet the scheduler then wrote unplaced facts for it (rev 4532): its cycle read `observed/instance/` before 4528 (instance pending) and `derived/instance/` after (no marker), a state that never existed. No guard rejected the commit: the runner guards only scanned keys inside the controller's own write domain (`appendInputKeyGuards`), and excludes read-only prefixes such as `observed/instance/` by design, to avoid contention with the agents. M262's cleanup removed the stray facts one cycle later, but the same mix can make any controller act on a state that never existed (for example place an instance being removed).

Wanted: all prefixes of one reconcile are read at the same revision (scan the first prefix, then the others with etcd `WithRev` at that revision, as Kubernetes' list-at-resourceVersion does; the memory store gets the same option), and a test with a concurrent writer between two prefix scans proves it. Check the compaction case (a revision compacted between scans → rescan). To be proposed as an OpenSpec change. The same item is listed in Phase 180 (HA Correctness); it is scheduled here and marked there. Guarantee C1 of the consistency contract (M269).

### Phase 264 — Install Docs Have No Upgrade Step and Bury the Main Path (M264, docs)

Found testing v1.95.0-beta on 192.168.100.99 (2026-11-23).
- **No upgrade step:** `install.sh` replaces `/usr/local/bin/cca`, but the running `cca-server` and `cca-agent` keep the old binary until restarted, and neither `website/installation.md` nor the script's next steps say so. Kubernetes and Nomad document an upgrade order (control plane first, then nodes, one at a time).
- **Order:** a new user reads prepare host → quick install → build → Vagrant → Lima → Ansible → set up by hand, so the path most users need comes after three alternatives.
- **Stale example:** the version pin example still names `v1.92.0-beta`.
- **Untested:** the worker steps of "Set up a cluster by hand" were never run by hand (needs a second fresh VM).
- **Fresh-host run on 192.168.100.103 (Debian 13, v1.95.0-beta, 2026-11-23), single host (control plane and agent),
  page followed literally.** Worked: install.sh, `cca init` → `setup.sh` → server and agent, node alive, secret
  delivery on (M248), CLI without sudo, Getting Started (3 × nginx `cpu 100m`/`memory 64Mi` running, VIP HTTP 200).
  Gaps found. **Text fixes already done (2026-11-23, user approved):** `su - -c`, the `nft` check, the etcd-without-TLS
  note, "a single-host cluster is just step 1", the `CCA_TOKEN`-per-shell note, an "Upgrade" section (restart the
  services), the version-pin example, "four ways to run workloads", and Getting Started's cluster step naming
  `CCA_TOKEN`. **Still open for M264:** the CLI's credentials message, `setup.sh`'s last line, the simulate output,
  the page order, `install.sh` saying to restart running services, and a worker test on a second fresh VM.
  - The passwordless-sudo command uses `su -c "…visudo…"`: without `su -`, root's PATH lacks `/usr/sbin`, so it ends
    with `visudo: command not found` (the file is already written). Use `su - -c` or `/usr/sbin/visudo`.
  - "Verify" says `command -v nft  # /usr/sbin/nft`; for a normal user on Debian it prints nothing (`/usr/sbin` is
    not on the PATH). Use `ls /usr/sbin/nft` or `sudo nft --version`.
  - Debian's `etcd-server` starts etcd at once without TLS until `setup.sh` reconfigures it; say so.
  - `setup.sh`'s last line says `cca status` without sudo, which fails before step 3; the page says `sudo cca status`.
  - A single-host cluster is just step 1 (the agent runs there too); the page never says so.
  - `cca status` in a new shell without `CCA_TOKEN` fails with `error: client certificate required`; the CLI should
    say it has no credentials and point to `CCA_TOKEN` / the "Use the CLI without sudo" section.
  - Getting Started: "Three runtime modes" lists four.
  - `cca apply --simulate web.cca` ends with `WARN watch channel closed …` lines and shows 3 instances `pending` on 5
    simulated nodes (two `auto-node-*` added by cluster scaling): the simulation stops before placement converges, or
    places nothing. To check; if it is a bug, its own milestone.

Wanted: one path in order (prepare → install → control plane → workers → CLI without sudo → upgrade), with Vagrant, Lima, Ansible and build from source after it; an "Upgrade" section (binary, then restart server before agents, check `cca status`; mention the BREAKING notes in the changelog); `install.sh` says to restart the services when it finds them running; the example version kept current (or written as a placeholder). Tested on a fresh control-plane VM plus a fresh worker VM, following the page literally.

### Phase 263 — A Service Without `instances` Gets Zero Silently (M263, bug)

Found testing v1.95.0-beta on 192.168.100.99 (2026-11-23), verified in the code. A service declared without `instances` compiles to `desired/service/{name}/instances = 0` (`lang/compiler.go`, the zero value of `ServiceDecl.Instances`), so it never starts. `cca apply` says nothing, and `cca describe service` shows the event `service … scaled to 0 instances`. The DSL reference does not state a default. Kubernetes defaults a Deployment's `replicas` to 1; Nomad defaults a group's `count` to 1.

Wanted: an omitted `instances` means 1 (an explicit `instances 0` stays 0), stated in the DSL reference; `cca lint` and `cca apply` say nothing for the default. BREAKING for configurations that relied on the omission meaning 0 (check the fixtures and examples). Tests on the compiled facts with and without `instances`. To be proposed as an OpenSpec change.

### Phase 262 — Unplaced-Demand Facts Outlive Their Instance (M262, bug)

Found in the M243 review of 4d42565 (2026-11-23), verified in the code and on the deploy cluster. `cleanupStaleUnplacedFacts` (`scheduler/scheduler.go`) deletes `derived/scheduler/unplaced/{id}/*` only when the instance gets a placement; nothing else deletes them (instance GC included). An unplaced instance that is stopped, scaled away or removed leaves its reason and requirements behind for good. Seen: `cca scale m243big 0` stopped both unplaced instances, and no delete followed. The cluster-scale controller (`controllers/clusterscale.go`) counts these facts as demand without checking that the instance still exists, so once M260 runs it on `cca server`, they become phantom capacity requests.

Wanted: the scheduler deletes the unplaced facts of every instance that is not in this cycle's unplaced set (placed, stopped, removed), and the cluster-scale controller ignores facts for instances that no longer exist. Tests: a stopped and a removed unplaced instance each lose their facts in one cycle. Must land before or with M260.

OpenSpec change: [`unplaced-facts-cleanup`](openspec/changes/archive/2026-11-23-unplaced-facts-cleanup/) (archived; spec [resource-requests](openspec/specs/resource-requests/spec.md)). Proposed 2026-11-23: the scheduler deletes the facts of every instance outside its waiting set (D1), cluster scaling checks the instance still waits (D2), no migration (D3).

### Phase 261 — Error Status and Unplaced Reason Shown Wrongly (M261, bug)

Found in the M243 testbed run (2026-11-23).
- **Wrong status code:** an apply refused for a schema error (`memory "512MB" cannot be read`) comes back from the API as HTTP 403, which means forbidden. It is a bad request and should be 400 or 422.
- **Unplaced reason not shown:** `cca describe service` shows a pending instance with an empty REASON column. The scheduler's `derived/scheduler/unplaced/{id}/reason` (for example `insufficient_capacity`) is visible only inside a rollout reason or through `cca watch`.
- **Same on a single host (v1.95.0-beta on 192.168.100.99, 2026-11-23):** `memory 4Gi` on a 1.2 GiB node and `cpu 100` stay `pending`; `cca status`, `cca describe service` and `cca get instances` all show no reason, and AGE is `<unknown>` for a pending instance. The v1.94 changelog says the reason shows "in rollout reasons and `cca status`"; `cca status` shows it only through a rollout's state, not for a plain pending instance.

Wanted: schema errors answer 400 or 422 with the message, and `cca status`, `cca describe service` and `cca get instances` show each unplaced instance's reason; a pending instance shows its age. To be proposed as an OpenSpec change.

### Phase 260 — `cca server` Never Runs Cluster Autoscaling (M260, bug)

Found in the M243 testbed run (2026-11-23), verified in the code. `NewClusterAutoscaleController` is created only on the simulation and run paths (`cmd/cca/command_run.go`, `cmd/cca/command_apply.go`). `cca server` never adds it, even with `--cloud-provider`, which adds only the node-lifecycle, load-balancer and route controllers (`command_server.go`). So on a real server an `insufficient_capacity` shortage never becomes a capacity request, and no node is ever asked for. M243's spec scenario "Capacity shortage reaches cluster scaling" holds only in the controller test.

Wanted: `cca server` runs the cluster-autoscale controller when an infrastructure provider is configured, and says clearly when none is, so capacity requests are not silently dropped. A test covers the server's controller list. Design question: which infrastructure provider backs it on bare metal (none, a webhook, or a manual-approval request). To be proposed as an OpenSpec change.

Overlap found 2026-11-23 (external review): M208 (Cloud-Backed Cluster Autoscaling) already plans the bridge from the AWS/GCP adapters to the autoscaler's provider interface and its server-side wiring. Propose M260 and M208 together, or make M260 the server wiring that M208 builds on; M262 must land first in either case.

### Phase 259 — Code Rules Checked in CI (M259)

Known violation to fix when the linters land (found in M267 rework 3e, 2026-11-23): `executeReconciliationCycle` (`agent/agent.go`) is about 111 lines, over the 80-line limit; it was 114 before M267.

Found 2026-11-23. CLAUDE.md, `design/Anti-pattern.md` and the `code-quality` agent all state the same rules: comment every function, no magic numbers, the 80-line limit, no duplication and typed enums. `design/Anti-pattern.md` said violations are caught "in code review and CI linting". Only code review checks them: `.golangci.yml` has never enabled `funlen`, `mnd`, `dupl`, `gocognit` or `revive`, and no test or script checks them. The M243 patterns review found typed-enum and duplication violations in fresh code that passed CI.

A one-off measurement (temporary config, 83.8k lines of non-test Go):
- 9 functions over 80 lines;
- 15 functions with cognitive complexity over 30 (`cmd/cca main` 64);
- 8 duplicated blocks;
- 52 exported identifiers without a proper doc comment;
- 362 numeric literals, many of them legitimate (file modes, `2`, `1024`);
- five files of 2,200–2,700 lines (`lang/parser.go`, `types/keys.go`, `cmd/cca/command_status.go`, `api/server.go`, `agent/agent.go`).

Wanted:
- **Linters as a ratchet:** `funlen` (80, comments ignored, tests excluded), `gocognit`, `dupl`, `mnd` with an allow-list, and `revive` `exported`, enforced on new and changed code (`new-from-rev` / `new-from-merge-base`) so the existing hits don't block work. Publish a baseline count and pay it down.
- **Architecture test:** a Go test over the import graph that enforces the layers. For example, `types` imports nothing above it, controllers don't import `agent`/`api`, and only the runner commits to the store. It is the machine check for the fact-based anti-patterns.
- **"How to add a controller" guide** with a small example controller (Watch, Reconcile, tests, graph entry), the skeleton a new contributor copies.
- **Comprehension check:** a repeatable cold-read test. A reader with no context (a fresh agent as a proxy) answers set questions ("how does an instance get placed", "where would you change the eviction order") from the docs and code only. Answers are checked against the truth, and repeated per milestone to find unclear areas.
- **Docs:** `design/Anti-pattern.md` names the linters once they exist.
- **Spec capability `code-standards`** in `openspec/specs/`: each rule is a requirement whose scenarios name the CI
  check or test that proves it. Since 2026-11-23, every milestone already gets a patterns review through CLAUDE.md,
  `openspec/config.yaml` and the reviewer agents.

To be proposed as an OpenSpec change.

### Phase 258 — Placement Ignores Priority Order (M258, bug)

Found in the M243 round-2 review (2026-11-23), verified in the code. `placeUngroupedInstances` (`scheduler/scheduler.go:1047`) places services in name order (`sortedServiceNames`), not by priority. After a preemption, the victim's replacement is placed in the same or next cycle and can take the room freed for the higher-priority requester. The requester stays unplaced and preempts again, so one requester can stop several lower-priority instances before it places. The reviewer's integration probe did this in 1 of 3 runs. `TestPriorityPreemptionLifecycle` asserts only that a background instance was preempted, never that the critical one is placed or that preemption stops.

Also, grouped requesters (`placeOneGroup`, `:2002`) need the group's combined request on one node, while preemption (M243 D12) checks a single instance, so a group member can trigger a stop that does not let the group place.

How others do it: kube-scheduler's queue pops pods by priority, and a preemptor gets `nominatedNodeName`. Lower-priority pods are not placed into room reserved for a nominated pod.

Wanted:
- Placement in priority order (then name), or a nominated-node reservation that lower priorities respect.
- Preemption for groups checks the group's combined request.
- The lifecycle test asserts that the critical instance is placed and that the preemption count stops growing.

To be proposed as an OpenSpec change.

### Phase 257 — Vertical Autoscaler Percentile Counts Reconciles, Not Time (M257, bug)

Found in the data-structures review (2026-11-23), verified in the code. `recordVerticalMetricSamples` (`controllers/autoscale.go:339-351`) appends one sample per service and resource on every reconcile, and reconciles are event-driven: any watched fact change runs one. So the 5-minute window holds as many copies of the same metric reading as there were reconciles, and `computeP95FromSamples` (`:450`) returns a percentile weighted by cluster activity, not by time. A burst of unrelated changes floods the window with the current reading and shifts the recommendation. The window size grows with the reconcile rate, and every cycle sorts it (`sort.Ints`, O(n log n)).

The horizontal autoscaler is not affected: its stabilization takes the maximum or minimum of recommendations over the window, which does not depend on how often it runs.

How others do it: the Kubernetes Vertical Pod Autoscaler samples usage at a fixed interval (default 1 minute) into decaying histograms, so every period counts once.

Wanted: a sample is added only when the metric fact changes (its revision or reported timestamp), or once per fixed interval. The percentile is then over time-spaced samples. The `0.95` literal becomes a named constant. A test shows that extra reconciles with no new metric do not change the recommendation.

Folded in (same review, determinism rule): `topologicalSort` (`controllers/topological_sort.go:27-37`) builds the list of dependents while iterating a map, so two controllers that depend on the same one come out in either order between runs; sort the dependents before queuing them. To be proposed as an OpenSpec change.

### Phase 256 — Zone-Spread Placement Picks the Wrong Node (M256, bug)

Found in the data-structures review (2026-11-23), verified in the code. `NodeCapacityCache.BestNodeInZones` (`scheduler/cache.go:48-64`) walks the heap's backing array and returns the first entry in an allowed zone. A heap's array is ordered only at index 0, so the result is often not the least-loaded node in the allowed zones, although its comment says it is. When no node in an allowed zone is left in the heap, it falls back to the overall best node, which can be in a zone already over `zoneMaxSkew`. The zone limit is then broken silently.

How others do it: kube-scheduler's `PodTopologySpread` filters out nodes in a zone over the skew before scoring, and leaves the pod pending rather than break `maxSkew` (for `whenUnsatisfiable: DoNotSchedule`).

Wanted:
- Choose the minimum among nodes in the allowed zones, using the same order as the heap (`nodeSelectionHeap.Less`). That is a linear scan, or per-zone heaps if benchmarks show the need.
- With no node in an allowed zone, leave the instance unplaced with a typed reason instead of falling back.
- Tests: several nodes per zone with differing loads, and the case where the allowed zones are full.

Folded in (same review): `selectLeastLoadedNode` (`scheduler/scheduler.go:1386-1391`) builds a heap to read one minimum. That is O(n) plus allocation, not the O(log n) its comment claims; replace it with a linear minimum scan. To be proposed as an OpenSpec change.

### Phase 255 — Image Signature Verification (M255, feature)

From the CRI-O comparison (2026-11-23): CRI-O verifies images against a signature policy (`policy.json`), and CCattler pulls whatever an image name resolves to. Nothing checks who built an image, and a tag can be moved to another image after it was tested.

How others do it:
- **CRI-O / Podman** (`containers/image`): `policy.json` gives a rule per registry or repository scope: `reject`, `insecureAcceptAnything`, `signedBy` (GPG key) or `sigstoreSigned` (cosign key, or Fulcio/Rekor keyless). It is checked on every pull on the node.
- **Kubernetes:** nothing built in. Admission controllers (Sigstore policy-controller, Kyverno `verifyImages`, Connaisseur) verify at admission and usually rewrite the tag to the verified digest, so every node runs exactly the verified image.
- **containerd:** no policy in the CRI pull path by default. Verification comes from configuration or plugins, not a policy file.
- **Nomad:** none built in.

Decisions for the proposal:
- **Where to verify:**
  - *At apply (server):* resolve tag → digest, verify, store the digest. One check, and nodes run the verified digest. Needs registry access from the server.
  - *On the node before start (agent):* catches images pulled outside apply. Every node needs the keys and registry access.
  - *Both.*
- **Signature format:** cosign/sigstore with a public key, as the default because it works air-gapped. Keyless Fulcio/Rekor needs internet access, so optional.
- **Policy scope and syntax:**
  - Scope: cluster-wide, per tenant, or per registry/repository prefix (like `policy.json`).
  - Syntax: DSL (`image_policy { … }`) versus a server config file.
  - Typed modes: `enforce`, `warn`, `off`.
- **Failure:** fail-closed under `enforce`. An unverifiable image is refused at apply with the reason, or the instance stays not started with a typed reason shown in `cca describe` and `cca status`.
- **Digest pinning:** whether `desired/service/{svc}/image` stores the verified digest, and how that fits M241's recorded image and rollbacks.

Depends on M252 (one normalized image reference before any policy match). Security-relevant: `security-audit` review required. To be proposed as an OpenSpec change.

### Phase 254 — Declared Limits Are Never Applied (M254, bug)

Found in the M243 code review (2026-11-23), verified in the code by the main session and Codex. The compiler validates and stores `cpu_limit` and `memory_limit` (`lang/compiler.go`, `KeyDesiredServiceResourcesCPULimit` / `MemoryLimit`), but nothing else reads them: the agent's `lookupServiceResourcesFromStore` (`agent/telemetry.go`) reads only the request keys and uses the request as the container's CPU and memory limit. A declared limit therefore only changes the QoS class (eviction order). Related: a service with requests and no limits is classed `Guaranteed` (pinned in M243's spec), while Kubernetes would class it Burstable.

Wanted: the agent applies a declared limit as the container limit and the request where no limit is declared (Kubernetes precedence), effective-first like the request; a request above its limit refused at apply; the QoS rule revisited once limits are applied. To be proposed as an OpenSpec change.

### Phase 253 — The Lima Demo Never Delivers Secrets (M253, bug)

Found in the M248 code review (2026-11-20), verified in the code, not yet run. `deploy/lima/lima-deploy.yml` builds its own PKI with openssl and writes its own single-node units instead of using `cca init` + `setup.sh`. It has the same symptom as M248 for two reasons:
- its `cca-agent` unit (~:363) has no `--api-server`, and no `cca join` saved an address, so secret delivery is off
- its node certificate has `CN=cca-ctrl` (~:255), while the agent runs as `--node-id node-1`; the API takes the node principal from the CN (`node:cca-ctrl`), so even with an address, delivery for instances placed on `node-1` would be refused

Wanted: the Lima playbook delegates PKI and units to `cca init` + `setup.sh` (as the Ansible control-plane role does; no second copy of the setup), so it gets M248's fix and the same certificate identity; a by-hand check that a service with a secret starts in the Lima VM. `TestShippedUnitFilesPassOnlyKnownFlags` already parses its unit and keeps passing. To be proposed as an OpenSpec change; first run the Lima demo and confirm the `secret delivery not configured` log line.

### Phase 252 — Short Image Names Do Not Pull (M252, bug)

Found testing the install docs on 192.168.100.99 (2026-11-19, v1.92.0-beta, `--runtime containerd`). Getting Started's `image nginx:1.28` stays in `image-pull-backoff`: `failed to resolve reference "nginx:1.28": parse "dummy://nginx:1.28": invalid port ":1.28" after host`. `ContainerdRuntime.PullImage` (runtime/containerd.go) hands the reference to `client.Pull` unchanged, and containerd needs a fully qualified name. The deploy cluster never hit this, because its images come from the local registry `192.168.124.1:5000`. `"docker.io/library/nginx:1.28"` works. Wanted: normalize with `github.com/distribution/reference` (`ParseDockerRef`) before the pull and when comparing the recorded image (M241), and test with short names. Getting Started uses the full name until then. Also seen: the DSL needs quotes for an image containing `/` (`expected identifier, got Slash`). Consider accepting it unquoted. To be proposed as an OpenSpec change.

How others resolve short names (CRI-O comparison, 2026-11-23):
- **Docker, Kubernetes, nerdctl, containerd's CRI plugin:**
  - A short name always means Docker Hub. `nginx:1.28` → `docker.io/library/nginx:1.28`, and `user/app` → `docker.io/user/app`.
  - A missing tag means `:latest`.
  - The result is fixed, the same on every host, with no configuration.
- **CRI-O / Podman** (`containers/image`, `registries.conf`):
  - `unqualified-search-registries` lists registries to try in turn.
  - `[aliases]` (and `registries.conf.d/*.conf`) map a short name to a full one.
  - `short-name-mode` decides what happens when a name is ambiguous. `enforcing` refuses it when there is no TTY and no alias. `permissive` tries the list. `disabled` never resolves.
  - Search lists exist for distributions that ship their own registries. The enforcing mode was added because search lists allow short-name squatting: the same name can resolve to an attacker's image on a registry earlier in the list.
- **Mirrors** are separate from naming in both:
  - CRI-O uses `[[registry]] location` / `[[registry.mirror]]`.
  - containerd uses `certs.d/<registry>/hosts.toml`.
  - A mirror changes where an image is fetched from, not its name. This is the air-gap route, as the deploy cluster's `192.168.124.1:5000` shows.

Recommendation for M252:
- **Normalization:** use Docker normalization only, with no search list and no per-node aliases. It is fixed and matches Kubernetes users' expectations. It can't be squatted, and every node and the server agree on one name.
- **Where it happens:** normalize at apply, so the stored and displayed image is the full name. Also normalize in the agent for values stored before M252, and when comparing the recorded image (M241).
- **Later, separately:** cluster-level aliases or mirrors (air-gap), if needed. Signature policy (M255) matches on the normalized name.

### Phase 250 — Subcommands Read `--help` as an Argument (M250, bug)

Found testing the install docs on a fresh Debian 13 host (192.168.100.99, 2026-11-19), reproduced there. `cca user create --help` → `API error: invalid user name: resource name "--help" is invalid`; `cca user token --help` → `user not found: --help`; `cca login --help` → `cannot fetch OIDC config from --help`. The hand-written argument loops in `cmd/cca/command_user.go` (`executeUserCreate`, `executeUserCreateToken`) and `cmd/cca/command_login.go` (`executeLoginCommand`) take the first unknown argument as the name or server. Wanted: `--help`/`-h` prints usage on every subcommand, unknown flags are refused (as M227 did for server, agent and init), and a test walks every subcommand with `--help`. To be proposed as an OpenSpec change.

### Phase 249 — `cca login --token` Cannot Reach a TLS Server (M249, bug)

Found testing the install docs (2026-11-19), reproduced on 192.168.100.99. `cca login 127.0.0.1:9770 --token <jwt>` prints `cannot connect to 127.0.0.1:9770 — is the server running?` while the server runs; the same token works with `CCA_TOKEN=<jwt> cca status` and with `curl --cacert /etc/ccattler/pki/ca.pem`. Cause: `validateAndStoreCredential` (cmd/cca/command_login.go) uses `buildBearerTokenHTTPClient` (cmd/cca/helpers.go), whose transport is `http.DefaultTransport`, so the cluster CA is not trusted; the TLS error is replaced by the generic message. Wanted: login uses the same CA discovery as other commands (and a `--ca-cert` flag), stores the CA with the context, and prints the real error. Until then the install docs use `CCA_TOKEN`. To be proposed as an OpenSpec change.

### Phase 248 — A Host Set Up With `cca init` Never Delivers Secrets (M248, bug)

Found testing the install docs (2026-11-19) on 192.168.100.99. After `cca init` + `setup.sh`, the agent logs `secret delivery not configured (needs node certificate and --api-server); instances that need secrets will wait`. The agent unit generated by `buildSetupScript` (cmd/cca/command_init.go) passes certificates but no `--api-server`; the Ansible worker template (`deploy/ansible/roles/worker/templates/cca-agent.service.j2`) does pass it, so the deploy testbed never saw this. Wanted: the generated agent unit passes `--api-server <advertise-address>:9770`; a test on the generated script; a deploy or e2e check that a service with a secret starts on a `cca init` host. To be proposed as an OpenSpec change.

OpenSpec change: [`init-agent-api-server`](openspec/changes/archive/2026-11-23-init-agent-api-server/) (archived; spec [host-setup](openspec/specs/host-setup/spec.md)). Proposed 2026-11-20: the generated agent unit passes `--api-server <advertise-address>:9770`, the port taken from the server's constant. The end-to-end check is by hand on a fresh host, because no testbed runs the `setup.sh` agent unit: Ansible overwrites it on the deploy control-plane VM, and the bare-metal node-1 runs no agent.

### Phase 247 — Drain Ignores the Budget of Per-Node Services (M247, bug)

Found in the M241 round-5 decision review (2026-11-18), verified in the code, pre-existing. The drain controller's budget check (controllers/drain.go ~:301, `parseDesiredInstanceCounts`) reads `desired/service/{svc}/instances`, which a per-node service without `instances` does not have (0), so `max_unavailable` never blocks a drain (`min_available` still works). Open question before a fix: should a drain evict per-node instances at all (they cannot be rescheduled elsewhere; `kubectl drain --ignore-daemonsets` skips DaemonSet pods, Nomad and ECS drain system/daemon work last), and does a draining node count in the expected count? To be proposed as an OpenSpec change with that decision.

### Phase 246 — A Stop Request Frees Node Resources Before the Container Is Gone (M246, bug)

Accepted trade-off of M241 (task 2h, decided 2026-11-18). The scheduler stops counting an instance's CPU and memory once `observed/instance/{id}/state` is `stopped`, which the rollout controller, `cca stop` and `cca restart` write while the container still runs; the agent then runs pre_stop (≤ 30 s), SIGTERM, the uncapped `termination_grace_period`, SIGKILL. Meanwhile other instances can be placed on the node, so its real usage exceeds its requests (memory limits equal requests, so the host can OOM). Wanted, as Kubernetes, ECS and Nomad do: keep the allocation until the agent observes the container gone (a new agent-written fact, written only after a successful stop on both cleanup paths); a stop that never completes shows as `insufficient_capacity` and the rollout deadline instead of silent overcommit; mixed-version clusters fall back to today's behaviour for agents that never write the fact, so rollouts do not stall; a cap on `termination_grace_period`. Must not bring back the M241 2e.2 deadlock (release depends on the agent's stop, not on instance GC). Depends on M243 (requests with units are 0 until then). Also: the rollout controller and `cca stop`/`restart` write `observed/instance/{id}/state=stopped` themselves, mixing desired and observed state (architectural rule 2); M241 2i made the agent's write a CAS, but the stop request should become a desired/derived fact the agent observes and answers. To be proposed as an OpenSpec change.

### Phase 245 — A Full Per-Node Service Reads as a Capacity Shortage (M245, bug)

Found in M241 rework 2e (2026-11-18), verified in the code, pre-existing. When the per-node filter (`filterOutNodesAlreadyHostingService`, scheduler/scheduler.go) leaves no candidate because every matching node already hosts the service, `classifyUnplacedReason` falls through to `insufficient_capacity`. The cluster-scale controller counts that reason as demand (`filterInsufficientCapacityDemand`, controllers/clusterscale.go) and asks for a node, and the rollout reason and M241's deadline rollback quote a capacity stall that does not exist. Wanted: a distinct unplaced reason (e.g. `node_already_hosts_service`) that cluster scaling ignores, shown in `cca describe` and the rollout reason; tests for a per-node service whose count exceeds its matching nodes. To be proposed as an OpenSpec change.

### Phase 244 — Apply Never Removes Fields Deleted From a Configuration (M244, bug)

Found in M241 rework 2d (2026-11-18), verified in the code and reproduced on the deploy testbed, pre-existing. `lang.WriteCompiledFacts` (used by local apply and both API apply paths) writes the compiled facts and deletes only stored gate facts the new compile no longer produces (`collectRemovedGateFacts`, M176). For services, jobs and everything else apply only merges, so a field removed from a configuration keeps its stored value. Testbed: `m241roll` applied with `expose 8080` and `update { max_unavailable 1 }`, then applied again without both: `cca describe service` still shows `Ports: 80, 8080` and `Max unavailable: 1`. Effects: removed env vars, ports, probes, resources, update fields, mounts and grants stay active; `cca diff` reports `0 deleted`; M241's pacing defaults (D12/D14) never return for a service applied earlier with an `update` block. Wanted: apply replaces each declared entity's compiler-owned desired facts, like gates (removals authorized as M219 does), never deleting keys other components write under the same prefix (e.g. `desired/service/{svc}/image` written by a rollback, secret generations); `cca diff` shows the deletions. To be proposed as an OpenSpec change; needs the list of compiler-owned vs controller-owned keys per prefix first.

### Phase 243 — Scheduler Ignores Resource Requests (M243, bug)

Found in the M241 testbed check (task 4.1, 2026-11-18), verified in the code, pre-existing. The compiler stores resource requests as written (`desired/service/{svc}/resources/cpu` = `500m`, `memory` = `64Gi`, lang/compiler.go `compileServiceResourceFacts`), but the scheduler reads them with `strconv.ParseInt` and drops the error (`extractServiceResourcesFromFacts`, scheduler/scheduler.go), so every value with a unit becomes 0 and a bare `cpu 8` becomes 8 millicores. On the deploy testbed a service with `memory 64Gi` was placed on a 3 GiB node and `cca describe node` still showed all CPU and memory available. Effects:
- the capacity filter in `buildNodeHeap` never refuses a node, so instances overcommit nodes
- `insufficient_capacity` unplaced demand is never written, so the cluster-scale controller never asks for a node and the rollout reason / M241 deadline rollback never name a capacity stall
- other readers (controllers/intent.go, autoscale) keep the raw strings, so units are interpreted differently across components
Wanted: one quantity parser (CPU in millicores, memory in bytes or MiB — whatever node capacity uses) shared by compiler validation, scheduler and controllers; a value that cannot be parsed is refused at apply, never read as 0; tests with unit-suffixed values. M241's capacity case (task 4.1) is checked after this fix.

OpenSpec change: [`resource-request-units`](openspec/changes/archive/2026-11-23-resource-request-units/) (archived; spec [resource-requests](openspec/specs/resource-requests/spec.md)). Proposed 2026-11-19 and revised after three code reviews: bare numbers follow Kubernetes (BREAKING), stored unreadable values block new work with `invalid_resource_request`, effective requests follow the vertical autoscaler, and per-node allocation display is a follow-up.

### Phase 242 — Names the DSL Accepts Are Refused Elsewhere (M242, bug)

Found in the M238 reviews (2026-11-17), verified in the code, not yet run end to end. DSL identifiers may contain `.`, `:`, `_`, uppercase and any Unicode letter (lang/lexer.go), job names may be quoted strings and service names hierarchical (`team/db`, parser.go); stateful and job instance IDs are built as `<name>-<N>`. Other components accept far less:
- secret delivery refuses any instance ID that is not a lowercase DNS label (`authorizeNodeForInstance` → `types.ValidateResourceName`, security/secret_delivery.go): a stateful service or job named e.g. `db.migrate` or `web_api` that uses secrets would never get them
- containerd identifiers (`cca-<id>`) refuse `:`, non-ASCII and some leading characters
- the log paths accept a different set again (`runtime.InstanceIDPattern`, M238)
Wanted: one rule for names that become instance IDs and runtime identifiers, enforced when a configuration is applied (a clear error instead of a later refusal), with the components checking against the same rule. Relates to M230 (hierarchical service names). To be proposed as an OpenSpec change; first reproduce the secret-delivery refusal on the testbed.

### Phase 241 — Rollout Correctness (M241, bug)

Split from M238 (user decision 2026-11-17) after its rework review found that counting crash-looping instances in the rollout controller (M238 D5, reverted there) needs its own design. Since M233/M238 broken instances no longer become `failed`, so auto-rollback (controllers/rollout.go, counts `failed` new-image instances, threshold 3) does not trigger for a crash-looping new image: the rollout stalls safely without rolling back. Problems to solve together, verified in the code:
- B1 (high, found in the D5 attempt): `observed/instance/{id}/restarts` only grows (written by the agent, deleted by instance-gc), stateful ordinals are recreated with the same ID without clearing it, and an old instance restarting in place takes the new image with its old count — a restart count must be per image or per rollout before it can drive a rollback
- B2: `node_failure` makes the effective state `failed`; a node loss must not count as an application failure for rollback
- B3: crash-looping or failed old instances should be stopped first without spending `max_unavailable` (like Kubernetes' `cleanupUnhealthyReplicas`), so a fixing rollout is not slowed by them
- P1 (pre-existing): `derived/service/{svc}/rollout/previous_image` is never deleted, so a later rollout's rollback reverts to an image two versions back; state `rollback` never moves to `complete`
- the rollback threshold for small services (a one-at-a-time rollout has one new instance; the absolute 3 never triggers)
- old instances to stop are picked in map order (not deterministic)

OpenSpec change: [`rollout-correctness`](openspec/changes/archive/2026-11-18-rollout-correctness/) (archived; spec [service-rollout](openspec/specs/service-rollout/spec.md)). Decided 2026-11-18 (all recommendations): instances keep the image they were created with (B5, found while proposing), restart count cleared on create, ECS-style rollback threshold over restarts + failed, node loss not a failure, unhealthy old instances first, state machine with `target_image`, `complete`/`rolled-back` cleanup.

### Phase 240 — Log Reads Load Whole Files Into Memory (M240, bug)

Found in the M238 security audit (2026-11-17), pre-existing. The containerd runtime's `newStaticLogReader` (runtime/containerd.go) reads an instance's whole log file into memory for every `cca logs` request, and containerd container logs have no size cap (`max-size` is set only for the nerdctl runtime, runtime/container.go). Any workload can write a large log; a principal with cluster-scope `workload.read` repeating log requests can push the agent toward running out of memory. `seekToTailLines` reads one byte per seek for a large `--tail`. Wanted: read the tail in blocks from the end with a cap on the bytes returned, and a size limit with rotation for containerd logs (the M234 previous-run rotation stays). To be proposed as an OpenSpec change when work starts.

### Phase 239 — Config Changes Roll Out Progressively (M239)

Split from M236 (user decision 2026-11-17, option A). Today every config change (env vars, config files, secret grants; with M236 also connections and secret values) restarts instances through the agent-local hash check (Flow 16, M235): each agent restarts its instances as soon as it sees the change, so **all replicas of a service restart at once**, with no availability guard. Only image changes go through the rollout controller (`derived/service/{svc}/rollout/*`, `maxUnavailable`). Wanted (user's requirements for secret rotation, M236 discussion): a config revision per service (like Kubernetes' pod template hash) that the rollout controller rolls out progressively within `maxUnavailable`; a failed replacement is not reported as converged; single-instance services restart (documented downtime). The hash calculation stays separate from the rollout mechanism. To be proposed as an OpenSpec change when work starts; needs a design with failure analysis (agent and controller disagree on the revision, rollout stuck, rollback).

Added 2026-11-23 (M243 testbed run, finding F2, verified in the agent log): **resources** belong here too.
- **Resource changes restart everything at once:** a changed CPU or memory request or limit makes every agent restart its running instances immediately (`resource change detected … live resize unsupported, stopping instance for restart`), outside the rollout's pacing.
- **Rollback restores only the image:** a rollback brings back the image alone, so the new resources stay. Seen: `m243roll` rolled back from a `memory 64Gi` config kept `64Gi`, and its old instance then ran with that limit and counted 64 GiB against its node.
- **Wanted:** like Kubernetes' pod template, every runtime-relevant field of a service (image, resources, env, config files, secrets) rolls out progressively, and a rollback restores all of them as one revision.

### Phase 238 — Instant Exit Bypasses the Crash-Loop Back-off (M238, bug)

Found in the M233 code review (2026-11-16), verified in the code. `startInstanceAndPublishState` (`agent/agent.go`) calls `observeInstanceState` right after `runtime.Start`; a container that has already exited with a non-zero code by then (missing binary, bad entrypoint, `exit 1` within milliseconds) is published as `failed`. The failure controller then replaces the instance (new instance ID, new placement, fresh secret delivery) with its own per-service back-off, instead of the agent restarting it in place under Flow 33 (M233). Effects: a fast-failing image churns through instance IDs, `observed/instance/{id}/restarts` never grows, and the user sees `failed` and replacements instead of `crash-loop-backoff`. The M233 testbed run (MariaDB, exits about 1 s after start) did not hit it. A `runtime.Start` error (the container could not be created at all) is a different case and may rightly stay `failed`.

OpenSpec change: [`instant-exit-backoff`](openspec/changes/instant-exit-backoff/). Covers both instant cases — an exit before the agent's first look, and a workload process that cannot start (containerd `start task` failure: bad entrypoint, missing binary) — while infrastructure start failures (image, network, create) stay `failed` and replaced.

### Phase 237 — Instance Keeps Its IP Across In-Place Restarts (M237)

Split from M233 (user decision 2026-11-16). Today every in-place restart runs `ContainerdRuntime.Start` → `Stop` → CNI teardown → new network namespace → new IP from `host-local`, so endpoints, VIP backends and eBPF identity entries churn and messages refer to old IPs. Wanted: as with Kubernetes' pod sandbox, an instance's network namespace and CNI attachment outlive its container; an in-place restart reuses them and only removing the instance tears them down. Failure cases to design: namespace left behind after an agent crash, removal during a back-off, CNI state after a node reboot. To be proposed as an OpenSpec change when work starts.

### Phase 234 — A Restart Deletes the Previous Container Log (M234, bug)

Found in M232 (task 3.3, verified in the code 2026-11-16). Restarting an exited container runs `ContainerdRuntime.Start` → `Stop` → `removeContainerResources`, which removes `/var/lib/ccattler/logs/<id>/` including the log of the run that just failed. `cca logs` then shows only the new run, so the error that caused the exit is never visible (MariaDB's `/run/mysqld` error in M231 was found only by running the image by hand). Expected: the previous run's log survives a restart and can be read (as `kubectl logs --previous`).

OpenSpec change: [`keep-previous-container-log`](openspec/changes/keep-previous-container-log/) (checklist in its `tasks.md`).

### Phase 232 — Containers Get a tmpfs Over /run (M232, bug)

Found by the first WordPress deploy (M231 task 3.2, 2026-11-16), verified: `runtime/containerd.go` builds the container spec from containerd's defaults, which mount a tmpfs on `/run`, and never removes it (no `oci.WithoutRunMount`; Docker and nerdctl do not mount it). Whatever an image ships under `/run` (or `/var/run`, usually a symlink to it) disappears. MariaDB's entrypoint needs `/run/mysqld`: run by hand with `ctr` it prints `find: '/run/mysqld': No such file or directory` and exits 1; under CCattler it crash-looped about every second, and WordPress never got a database. Secret files are bind-mounted under `/run/secrets` and `/run/cca-secrets` (Flow 27) and must keep working without the tmpfs.

OpenSpec change: [`containers-keep-image-run`](openspec/changes/containers-keep-image-run/) (checklist in its `tasks.md`). The three observations from the same crash loop were verified in M232 (tasks 3.1–3.3):
- the crash-looping instance stayed `running` with `Restarts: 0` and was restarted about every second without back-off → confirmed, M233
- its readiness probe targeted `10.92.128.130` while the instance IP was `10.92.128.140` → not a separate bug (each in-place restart gets a new CNI IP), folded into M233
- each restart replaced the container log, so `cca logs` never showed the error that caused the exit → confirmed, M234

Done when: a test with an image that ships files under `/run` passes; WordPress deploys on the testbed and passes its checks; WordPress is added to the push-run profile (`PUSH_WORKLOADS` in `test/e2e/select_deploy_checks.sh`, M231 spec "A code push starts a fast run").

### Phase 231 — Faster Deploy Test Runs (M231)

A full Deploy Testbed run takes ~10 minutes (run 43876417058: 598 s) and runs only when dispatched by hand. User decisions 2026-11-16: checkboxes for the slow groups, push-triggered fast runs with whoami and WordPress, full run still required to close a milestone. M230 is paused on branch `m230-hierarchical-service-names` until M231 is done.

Checklist: OpenSpec change [`fast-deploy-test-runs`](openspec/changes/fast-deploy-test-runs/tasks.md).

### Phase 230 — Hierarchical Service Names Overwrite Other Services (M230, bug)

Found by the M217 security audit (2026-11-16), verified: service facts live at `desired/service/{name}/{field}` and a hierarchical name may contain `/`, so the declaration marker of `web/image` (`desired/service/web/image = ""`) is the same key as service `web`'s image. Probe: compiling `service web { image good:1 }` and `service web/image { image evil:1 }` emits `desired/service/web/image` twice, `"good:1"` then `""`; apply writes in order, so `web`'s image is left empty. The same holds for any field name (`web/instances`, `web/scale/horizontal/max`, `web/secret/…`). Any `workload.create` holder can damage a service that shares the prefix. M217 made its count check immune (it reads every value of a key), but the facts are still overwritten. Related: `/api/scale` refuses hierarchical names (`ValidateResourceName`), and the intent resolver ignores counts of hierarchical services (`collectIntValuesBySuffix` splits at the first `/`).

To be proposed as an OpenSpec change when work starts. Open questions for the proposal:
- Refuse at compile time any configuration whose compiled facts write one key twice (generic), or refuse hierarchical names whose last segments equal a service field (targeted)?
- Check against the store too: a name applied later can collide with a service applied earlier, in another configuration
- Long-term: move service fields under their own key level (`desired/service/{name}/spec/{field}` or an escaped name) so the key space cannot collide — a key migration, compare M175's `network/dns/service/` note
- Existing clusters: a startup or lint listing of names that already collide

Note from M275 (2026-11-24): M275 moves the service key constructors out of `types/keys.go` into `types/keys_*.go`. The branch's `TestEveryServiceKeyConstructorUsesARegisteredRoot` parses `keys.go` only and requires at least 90 constructors, so after the rebase it fails until it parses every non-test file in `types`. Record that change as a decision in the change's `design.md`.

### Phase 217 — Scale API Safety (M217)

Found in M214 run 1 (2026-11-12): `scale a-web 100000` created 436 real instances; `scale nosuch 2` created orphan instances.

Checklist: OpenSpec change [`scale-api-safety`](openspec/changes/archive/2026-11-16-scale-api-safety/tasks.md), 22/22 tasks, archived 2026-11-16; spec `openspec/specs/service-scaling` (replaces the items below). Decisions: warning from 500, approval above 600 by `cluster.admin` repeating the exact count, no absolute ceiling, documented as not a capacity promise.

Found during M217 (2026-11-16), not fixed here:
- `TenantLifecycle` (`tenant/lifecycle.go`) has no production caller, only tests (dead code under the project rules). Its `DeleteTenant` deletes a removed service's effective count, which would leave the service's instances running (the instance controller only sees names with an effective count). Either wire it and set the count to 0 (design D6), or remove it
- `security/TestKeyringConcurrentBootstrapAgrees` is flaky: 4/50 runs fail with this change and 3/50 on the commit before it (`keyring is incomplete (keyring/active missing, 5 other keyring keys exist); refusing to create a new one`). Points at a race between two replicas bootstrapping the keyring at once; not yet investigated whether it is the test or the bootstrap

- [x] Failing tests first: scale above the limit → 400; scale of an undeclared service → 404; store write error → 500, not `ok: true` — change tasks 0.1–0.4
- [x] Upper bound per service (named constant, overridable by `cluster.admin` only) — also on `instances` in apply — tasks 1.1, 2.1, 3.1: warning 500, approval above 600 by `cluster.admin` repeating the count, no ceiling (user decision)
- [x] `/api/scale` requires the `desired/service/{svc}` marker — task 2.1 (404)
- [x] Store write errors returned to the client (`api/server.go` `handleScale`) — task 2.1 (500, one transaction, 409 on a concurrent change)
- [x] Clean-up path for orphan instances already created by earlier scale calls (gc or controller) — tasks 5.1–5.2 (intent resolver sets effective count 0)

### Phase 218 — CLI Remote Correctness (M218)

Found in M214 run 1 (2026-11-12). The CLI behaves as if it ran on the control plane.

- [ ] `cca apply` with a remote context uses `POST /api/apply` (authz, policy gate) instead of a silent local simulation; the local simulation only with an explicit `--simulate`
- [ ] `cca whoami` reads the current context (server, user, token expiry)
- [ ] `get secrets` and `secret list` agree
- [ ] Local-only commands (`token`, `root-key-status`, `rotate-root-key`, `generate-root-key`) say "run on a control-plane node" instead of raw etcd errors
- [ ] Reproduce and fix or reject: `--team` filter, `readiness` needing `go.mod`, `images pull` 403 message, `*_CMD` redaction rule, `audit --denied`
- [x] `cca user delete` must also delete `auth/grant/user/{name}/*` facts — already done in M216: `cca user delete` calls `DELETE /api/user`, which removes grants and the inline role in one transaction (`collectUserDeleteOperations`, verified 2026-11-14). Only the original SA-H1 race remains (a grant written between the scan and the transaction)

### Phase 219 — CLI/API Authorization Alignment (M219)

Found 2026-11-14 by the M214 replay's new positive control: `cca status` as a user with no grants printed the full cluster status. The legacy `/status` endpoint (`cmd/cca/command_server.go`) authenticates but checks no capability and applies no team filter, while `/api/status` answers 403. Rule (user decision 2026-11-14): CLI and API follow one authentication and authorization model, documented in the call graphs; every gap is fixed. Spec, decisions and tasks: OpenSpec change [`openspec/changes/cli-api-authorization-alignment/`](openspec/changes/cli-api-authorization-alignment/) (proposal, design, spec `api-route-authorization`, tasks).

- [x] Split `design/graphs/AUTH_GRAPH.md` into `AUTHN_GRAPH.md` (authentication, tokens, OIDC, CA, enrollment) and `AUTHZ_GRAPH.md` (store layer, API layer, auth controller, plus a table: route → method → capability → scope → CLI command); secret encryption and key handling to `SECRETS_GRAPH.md` — done (tasks 1.1–1.3) in [tasks.md](openspec/changes/cli-api-authorization-alignment/tasks.md)
- [x] Failing tests first: every route on the full server mux (API + legacy) as an authenticated principal without grants, every method → 401/403, except a reviewed public allowlist (`/healthz`, `/api/auth/whoami`, `/api/auth/oidc-config`, `/api/enroll`, `/.well-known/`, `/oidc/jwks`; `/metrics` is M182) — done (tasks 0.1–0.6, 2.1–2.5) in [tasks.md](openspec/changes/cli-api-authorization-alignment/tasks.md)
- [x] `/status`: same capability check and team filter as `/api/status` (callers: `cca status`, `scripts/caddy-sync.sh`, HA e2e scripts) — done: removed, `cca status` reads `/api/status` (tasks 3.1–3.4) in [tasks.md](openspec/changes/cli-api-authorization-alignment/tasks.md)
- [x] `cca apply` / `cca diff` with `--store etcd` bypass API authorization, policy gate and audit: go through `/api/apply` and `/api/diff` (with M218's remote apply) — done: API only, `--simulate` for local (tasks 4.1–4.5) in [tasks.md](openspec/changes/cli-api-authorization-alignment/tasks.md)
- [x] `cca token` (join tokens) opens etcd directly: API route with `cluster.admin`, or documented as control-plane-only like the root key commands — done: `/api/node/join-token` (tasks 5.1–5.4) in [tasks.md](openspec/changes/cli-api-authorization-alignment/tasks.md)
- [x] M214 replay: positive controls per identity (done in run.sh, 2026-11-14) and the audit tenant case with planted markers (done) pass on the deploy cluster — done: 19 passed / 0 failed / 2 skipped in Deploy Testbed 43730645744 (task 6.2) in [tasks.md](openspec/changes/cli-api-authorization-alignment/tasks.md)

#### Independent review (task 6.4, 2026-11-15)

code-reviewer (CR) and security-audit (SEC) on `git diff 2d2a1b5..f705037`. Each finding verified in the code. All 18 resolved 2026-11-15: 14 FIXED (each with a test; the three security fixes and the transport refusal also mutation-checked), 4 REJECTED with reasons.

- [x] SEC-M1 FIXED: `cca run` / `run-container` always use `store.NewMemoryStore()`; `--store/--endpoints/--store-prefix` and `createStateStoreFromRunConfig` removed, unknown flags refused, usage lines updated. Only the daemons (`server`, `agent`) and the root key commands open etcd now (checked: every `createStateStoreFromServerConfig` caller). Test `TestRunCommandNeverOpensEtcd` (CCA_ENDPOINTS at an unused port, run must serve its in-memory API; removed flag refused); mutation check: on the old code it fails ("did not start its in-memory API")
- [x] SEC-M2 FIXED: `lang.WriteCompiledFacts(…, authorizeRemoval)` computes the prune list first and checks every removal before any write (`ErrRemovalNotAuthorized`); direct path passes `authorizeFactKeyWrite` (same `RequiredCapabilityForFactWrite` as writes) and answers 403; policy gate passes its authorizer and returns a denied, audited `GateResult`; local `--simulate` passes nil. Test `TestServerApplyPruneNeedsCapabilityOfRemovedFacts` (admin binds a key secret, api-writer re-applies without tls → 403, `tls/key_secret` and `tls/cert` kept, both paths); mutation check on each path: without the check the writer gets 200 and the key secret is deleted. Flow 25 updated
- [x] SEC-M3 FIXED: `handleDiff` passes the changes through `hideUnreadableChanges`: a key `/api/state` would not return (`isReadableFactKey`) is reported as `lang.FactChangeHidden` with no old value unless the caller may write it (`authorizeFactKeyWrite`), private keys (`/tls/key`) always; hidden deletes are dropped, so neither existence nor value leaks. `cca diff` prints `? key = new (current value not readable by you)` and a count. Test `TestDiffHidesStateTheCallerCannotRead` (writer gets hidden without the stored rule, admin gets modify with it); mutation check: without the filter the writer receives `old_value "web:db:5432:allow"`
- [x] CR-F2 FIXED: `resolveStatusAPIEndpoint` takes an explicit scheme from `CCA_API` / context / server-address (`http://…`, `https://…`); the CLI acceptance tests and `TestCLIServerDependentCommands` set `CCA_API=http://127.0.0.1:…`. `go test -race -short ./...` now passes on m4800, which has a CA file, without hiding `/etc/ccattler`
- [x] CR-F3 / SEC-L4 FIXED: `readDSLRequestBody` returns a status; a body over `maxConfigRequestBodyBytes` (`*http.MaxBytesError`) answers 413 "configuration and referenced files exceed the 1024 KiB request limit" on /api/apply and /api/diff. Test `TestServerApplyBodyOverLimitIs413`. Limit unchanged (1 MiB)
- [x] CR-F4 FIXED: a 200 answer that does not decode fails `cca apply` with "unexpected answer from the API server"
- [x] CR-S1 FIXED: `ValidateNoLocalFileReferences` doc is 4 lines; `ValidateNoInlineGateKeys` doc names its real caller (`ApplyWithBaseDir` without a writer)
- [x] CR-S2 FIXED: exported `lang.WriteInlineGateKeys` (sorted, errors name the gate); `writeInlineGateKeys` and `cca apply`'s API path both call it; `sendInlineGateKeys` removed
- [x] CR-S3 FIXED: comment now says `cca apply --simulate`
- [x] CR-suggestion FIXED: `cca diff --simulate` collects referenced files like the API path (`collectReferencedFilesForDiff`, relative to each config file) and calls `lang.DiffWithProvidedFiles`. `lang.Diff` lost its last production caller and was removed (no dead code); its tests use an unexported `diffReadingLocalFiles` helper
- [x] CR-suggestion FIXED: a prune delete that finds the key already gone (`store.ErrKeyNotFound`) counts as done
- [x] SEC-L2 FIXED: `maxJoinTokenTTL` (7 days) and `types.ValidateNodeID` for a non-empty `node_id` (400 otherwise); create answers `Cache-Control: no-store`. Test `TestJoinTokenCreateValidatesAndAuditsFailures`
- [x] SEC-L3 FIXED (part): every join-token failure after the capability check (400, 404, 500, 503) is audited as `deny` with `http_<status>` in the entry's policy field via `failJoinTokenOperation`; revoke 404 names the 8-char id. Refusals before it are audited by the authorizer. Same test
- [x] SEC-L1 FIXED (user decision 2026-11-15: refuse, no override): `cmd/cca/secure_transport.go` `requireSecureCredentialTransport` allows `https://` to any host and `http://` only to `localhost`, `127.0.0.0/8`, `::1`; anything else, including unparsable addresses and other schemes, is refused (fail closed). Enforced in `localTokenRoundTripper.RoundTrip` (every bearer-token request, redirects included, refused before sending), in `sendAPIJSONRequest` (also without a token: join tokens, file contents) and for gate keys (replaces `requireSecureKeyTransport`). The scheme comes from the address; `https://` is never downgraded. Tests: `TestRequireSecureCredentialTransport` (remote names, private IPv4/IPv6, loopback v4/v6, localhost, bad scheme, no scheme), `TestTokenRoundTripperRefusesBeforeSending`, `TestTokenRoundTripperHTTPSWithAndWithoutCustomCA`, `TestResolveStatusAPIEndpointKeepsExplicitScheme`. Doc: `security-model.md`
- [x] CR-F1 REJECTED (message improved): a gate whose cert and key are one combined PEM file is refused. Before M219 the whole file, private key included, was stored as the `tls/cert` fact; the refusal is safer. `ValidateNoLocalFileReferences` now answers "tls cert and key are the same file …; use separate cert and key files". Test `TestServerApplyRefusesCombinedCertAndKeyFile`
- [x] SEC-L3 `request_id` REJECTED: `AuditEntry` never had the field; out of M219 scope
- [x] CR-suggestion revoke-by-id REJECTED for M219: losing a token's value was unrevocable before M219 too; later milestone
- [x] SEC test note REJECTED: `CCA_TOKEN` visible in `ps` on the test VM is test-only

Found by the e2e-ha runs on ec6b698 (6.3; one run 24/24 green, 43718746992):

- [x] cca-server stopped for good when its local etcd restarted (FIXED, verified by e2e-ha 43730294196: no deploy, after an etcd restart on ctrl-3, 24/24). The cca-server units had `Requires=etcd.service`, so systemd stopped cca-server whenever the local etcd stopped and never started it again (a stop by systemd is no failure for `Restart=on-failure`). Every run without a deploy after a run whose check 9 restarted etcd on ctrl-3 failed with "cca-server on cca-ha-lan-ctrl-3 NOT responding" (43718129925, 43719008380). cca-server reaches the other etcd members and retries on its own. Fix: `Wants=etcd.service` (keeping `After=`) in the HA template, the `cca init` unit (single control plane, the deploy cluster) and the Lima setup. Test `TestSetupScriptServerUnitSurvivesEtcdRestart`
- [x] cca-agent unit lost `Restart=on-failure` and had a corrupt DNS upstream when `storage_backend` is unset, e.g. the HA set (FIXED, deployed by the green e2e-ha runs on 73c49db). Ansible renders with `trim_blocks`, which ate the newline after `{% endif %}` in `cca-agent.service.j2`: the unit read `--dns-upstream 192.168.100.53:15353Restart=on-failure`. The deploy cluster sets `storage_backend` (NFS), so it never showed there. Fix: blank line after `{% endif %}`; rendering checked with Jinja `trim_blocks` both with and without `storage_backend` (the old template reproduces the bad line)
- [x] Resolved: the convergence failures after a deploy were M222 (stale cca0 address); green after the fix, see Phase 222

Found by Deploy Testbed 43704810336 on c83d85e (cluster checks, gate TLS T1–T18 and stability green; replay 18/1/2):

- [x] Adversarial `run.sh` pattern checks were wrong on large output (FIXED; run by hand on the deploy cluster 2026-11-15 after Deploy Testbed 43704810336: 19 passed, 0 failed, 2 skipped, `audit-reader-own-tenant` passing both steps). Under `set -o pipefail`, `echo "$output" | grep -qi pattern` reports "no match" when `grep -q` exits at the first match and `echo` is killed by SIGPIPE (output above the 64 KiB pipe buffer). `audit-reader-own-tenant` failed although the admin's `audit --limit 500` output contained the marker (the audit log grew). Worse, `must_not_contain` would silently PASS on a large output that contains the forbidden string. Fix: here-strings (`grep -qi -- "$pattern" <<< "$output"`, `head -20 <<< "$output"`) in both checks, the transcript and the positive control; also removes the old "Broken pipe" message. Reproduced and checked locally with a 200 000-line output

### Phase 224 — `/api/status` Serves a Stale Answer After a Write (M224, bug)

Found by Deploy Testbed 43736523046 on 3355a6b (2026-11-15): "FAIL: gate-tls T14: cca get gates still shows TLS for tls-manual", although T14's handshake wait had seen HTTPS stop. `handleStatus` caches the cluster-wide answer for 2 s (`statusCache`) and nothing cleared it after a write, so `cca get`/`cca status` right after `cca apply` could show the state before the apply. Second bug in the same code: a `?all=true` answer (with stopped instances) was cached under the default key and served to plain status requests.

- [x] Failing tests first: `api/TestStatusShowsApplyImmediately` ("status after apply does not show service fresh (stale cache)") and `TestStatusAllInstancesNotCachedAsDefault` ("plain status lists 1 instances, want 0"), both recorded failing
- [x] Fix: `instrumentedHandler` calls `statusCache.InvalidateAll()` after every non-GET/HEAD request (all API writes go through it). `ResponseCache` has a generation: `handleStatus` takes it before reading the store and `Set` drops an answer built before an invalidation (a read in flight during the write cannot re-cache old data; `TestResponseCacheRefusesStaleGeneration`). Only the default (`all` unset) answer is cached. Unused `Invalidate(key)` replaced by `InvalidateAll`
- [x] gofmt, golangci-lint 0 issues, `go test ./api` green
- [x] Deploy Testbed run (T14): 43746468186 on d614167 green, T14 passes

### Phase 223 — `cca fmt` Corrupts String Values (M223, bug)

Found 2026-11-15 while adding `examples/wordpress.cca` (its format round-trip failed). The formatter quoted every string with Go's `%q`, but the DSL lexer has no escape sequences: a plain `"…"` holds any character except `"` and a line break, and `"""…"""` holds anything verbatim. So `cca fmt` broke or silently changed values: a line break or `"` became `\n` / `\"` (the file no longer parses: "unexpected character '\\'"), a backslash was doubled (`C:\data` → `C:\\data`) and a tab became the two characters `\t` (the file still parses, the value is different).

- [x] Failing test first: `lang/TestFormatKeepsTripleQuotedConfigFileParsable` (recorded failing: "formatted output does not parse: 5:58: unexpected character '\\'")
- [x] Fix: `dslStringLiteral` writes a value verbatim in `"…"` unless it holds `"` or a line break, then as a triple-quoted block (the lexer drops one newline after the opening and before the closing `"""`, so leading and trailing line breaks survive). A parsed value never holds `"""`. Used by `quoteIfNeeded` and the gate `key secret` name
- [x] `TestFormatKeepsStringValuesExact` (backslash, tab, `"`, leading and trailing line break, plain): value unchanged and format idempotent. Mutation check: with `%q` back it fails on every case except the plain one
- [x] `examples/wordpress.cca` (three-tier example, nginx config in `examples/wordpress/nginx.conf`) passes `TestFormatRoundTripExampleFiles`

### Phase 222 — Container Bridge Keeps a Stale Subnet Address (M222, bug, blocks the M219 release)

Found by the M219 HA runs 43719182631 and 43719570654 (2026-11-15): after a redeploy every container start failed with `CNI setup: plugin type="bridge" failed (add): failed to set bridge addr: "cca0" already has an IP address different from 10.67.102.1/24`. Each Ansible deploy picks a new random `cluster_cidr` (`group_vars/all.yml`, seed = deploy time), so the node gets a new `/24` (`network/node/{id}/subnet`, `allocateNextFreeSubnet`), but the existing `cca0` bridge keeps the previous gateway address. The worker role's "Remove stale cca0" task deletes `cca0` only when it is not a bridge. Invariant: Flow 7 in `design/runtime-invariant-flows.md`.

- [x] Failing test first: `runtime/TestStaleBridgeAddresses` (7 cases: none, correct gateway, earlier gateway, both, wrong prefix length, IPv6 kept, subnet given as host address; invalid subnet is an error). Recorded failing (`undefined: staleBridgeAddresses`), passes now
- [x] Containerd runtime: `ensureCNIInitialized` calls `ensureBridgeAddressMatchesSubnet(cca0, networkCIDR)` before `gocni.New` (`runtime/cni_bridge.go`): removes every IPv4 address except `firstHostAddress`/prefix with `ip addr del`, logs each, a missing bridge is fine. `TestEnsureBridgeAddressMatchesSubnetOnARealBridge` (root only) passes in `unshare --user --map-root-user --net`: earlier gateway removed, current kept
- [x] `NETWORK_GRAPH.md`: "Container bridge cca0" section; nftables/iptables comments now name `cca-vip0`. Flow 7 updated. golangci-lint both tag sets 0 issues, `go test -race -short ./...` green
- [x] Verified 2026-11-15 on 73c49db: e2e-ha 43729152972 and 43729782341 (both with deploy, new random ranges each time: VIP 10.216.0.1 then 10.178.0.1) 24/24, then 43730294196 (no deploy, after check 9 restarted etcd on ctrl-3) 24/24. Before the fix, 2 of 3 deploys with new ranges failed. The agent journal is collected only on failure, so the removal log line itself was not seen. Deploy Testbed 43730645744 on 73c49db GREEN (single control plane, new cca init unit): TEST PASSED, gate TLS T1–T18, stability 16/16, replay 19 passed / 0 failed / 2 skipped

### Phase 220 — AWS Provider Tests Against AWS Emulator (M220)

The AWS cloud provider (`cloud/aws.go`: instances, load balancers, VPC routes) was tested only against real AWS (`//go:build cloudprovider`, skipped without keys). AWS Emulator ([user guide](https://docs.aws.amazon.com/emulator/latest/userguide/getting-started-docker.html)) runs EC2, ELBv2 and STS locally; the SDK is pointed at it with standard environment variables, no code change.

- [x] `test/aws-emulator/Dockerfile` (built locally, AWS publishes no image; CPU picked by the script) and `scripts/aws-emulator.sh start|stop|env|test`: port bound to 127.0.0.1 only, telemetry off, waits for `/__admin/health`, refuses to run tests unless STS reports the emulator account `000000000000`
- [x] `skipWithoutAWSCredentials` also runs when `AWS_ENDPOINT_URL` is a loopback emulator with its credentials file
- [x] All 5 `TestAWSIntegration*` tests pass against the emulator (2026-11-14, ~6 s); again on m4800 (Debian 13, x86_64) 2026-11-14 through `scripts/aws-emulator.sh test`
- [x] Script hardening after the m4800 setup (2026-11-14): rpm CPU from `docker info` (an x86_64 rpm in an arm64 base image failed with `ld-linux-x86-64.so.2 … is needed`); stop with a `chown` hint when `~/.aws/emulator` is not writable (a `sudo` run left it root-owned, emulator then fails `Permission denied (os error 13)`); check for the `aws` CLI before the STS guard. Verified: both new failure paths print their message, test run passes. Host needs: `docker` group (or rootless Docker), `awscli`
- [x] CI job (GitHub-hosted runner, x86_64) running `scripts/aws-emulator.sh test`: `.github/workflows/aws-emulator.yml` (path-filtered, manual dispatch, no secrets); run 43832322572 on 0349ff2 green, 8 tests passed. Not a required check (path-filtered, and it downloads the emulator on every run)
- [x] Independent review 2026-11-16 (`code-reviewer`; approve, no bugs). Outcome:
  - fixed — failure tests accepted any error (a TLS failure would pass) → assert `NotFoundException` and `InvalidCiphertextException`
  - fixed — `AWS_ENDPOINT_URL_KMS` overrides `AWS_ENDPOINT_URL`, so KMS calls could reach real AWS with the emulator environment set → tests skip when it is set
  - fixed — path filter missed `security/key_provider.go` (the `KeyProvider` interface) → `security/*key_provider*.go`
  - fixed — no emulator log on a test failure (the container removes itself on stop) → the script prints the last 50 log lines first
  - fixed — unnamed literals in the test (provider name, unknown key ID, bit-flip mask) → constants
  - accepted risk — `test/aws-emulator/Dockerfile` installs the unpinned `LTS/latest` rpm without a checksum (AWS publishes no versioned URL or image that we know of): a new emulator release or a download outage can fail the job with no change here; the job uses no secrets and a read-only token
  - rejected — alias test does not prove the alias resolved to that key (second key + negative unwrap): the KMS ciphertext names its own key, alias resolution is AWS behaviour, not provider code
- [x] AWS KMS root key provider (`security/cloud_key_providers.go`) tested against the emulator, which does emulate KMS (2026-11-16): `security/cloud_key_providers_aws_test.go` builds the provider through the registered `aws-kms` factory, as `cca server --root-key-provider aws-kms` does; wrap/unwrap round trip, wrap by alias and unwrap by key ID, unknown key and modified wrapped DEK refused. Emulator only, never real AWS (a KMS key costs money and cannot be deleted at once). `scripts/aws-emulator.sh test` now runs `./cloud/` and `./security/`: 8 tests pass locally

### Phase 221 — Key Provider Naming (M221)

"KMS" is the AWS service name; CCattler's own key-wrapping layer (local root key file, keyring envelopes) was also called KMS, which read as AWS-only (user decision 2026-11-14: "KMS" only for AWS KMS / GCP Cloud KMS).

- [x] `security/kms.go` → `key_provider.go`; `kms_registry.go` → `cloud_key_provider_registry.go` (`CloudKeyProviderFactory`, `RegisterCloudKeyProviderFactory`, `LookupCloudKeyProviderFactory`); `kms_cloud.go` → `cloud_key_providers.go` (AWS KMS and GCP Cloud KMS types keep their names)
- [x] `cca server --kms-provider/--kms-key-id` → `--root-key-provider/--root-key-id` (values `aws-kms`, `gcp-kms` unchanged); completion, Ansible `rotate-root-key.yml`, error messages. No alias for the old flags (beta; only the untested cloud build used them)
- [x] Docs: design docs, website, AUTH_GRAPH (since split in M219; the key provider entries are now in `SECRETS_GRAPH.md`; also dropped the stale `RewrapEnvelope` entries and fixed line numbers); released changelog entries unchanged. security-model.md no longer claims Vault/HSM support
- [x] gofmt, golangci-lint (default and `cloudprovider` tags), tests for security, cmd/cca, cloud green (2026-11-14)
- [x] Independent review 2026-11-16 (`code-reviewer`; approve: rename is behaviour-neutral, builds with and without `cloudprovider`, no old names outside released text, docs and completions match the flags, `SECRETS_GRAPH.md` entries correct). Outcome:
  - fixed — `security-test.yml` path filter `agent/kms_secrets*.go` matched no file (agent KMS code removed in M174) → removed
  - fixed — same workflow ran `-run "TestCredential|TestKMS|TestSecretAPI"`: no `TestKMS` exists and `TestCredential` matches no test (they are `TestAWSCredentialFileFormat` …), so the step ran 2 of the 6 intended tests → pattern corrected, 6 run
  - fixed — no test that `cca server` parses the renamed flags → `TestParseServerCommandArgsRootKeyFlags`
  - moved to M227 — `cca server` ignores unknown flags, so a unit file with the removed `--kms-provider` starts without a cloud root key and fails later with a misleading root-key-file error
  - rejected — `rotate-root-key.yml` guard no longer matches the old flag: such a server cannot be using a cloud key after the upgrade
  - rejected — tracked `docs/*.html` still says "KMS integration": generated site, rebuilt by `pages.yml`

### Phase 211 — Workload Identity & Safe Instance Creation (M211)

Found during the M210 review (2026-11-12). Root cause, verified in code: (1) jobs (`controllers/job.go:139`) and stateful services (`controllers/instance.go:438`) both build instance IDs as `{name}-{n}` from user-chosen names, but services and jobs live in separate desired namespaces, so nothing ever compares their names; (2) controller `Change` has only put and delete (`controllers/controller.go:25`), so creating an instance overwrites an existing one silently — no create-only option like the keyring's transactions; (3) an instance's workload is the bare string `observed/instance/{id}/service` (a job writes its own name there), not a typed reference. Effect: job `victim` writes `victim-0` over stateful service `victim`'s instance (state back to `pending`, plus `job_owner`, which since M210 cuts its secrets); a job named like a service with secrets waits in `waiting-for-secrets` forever and holds a parallelism slot.

- [ ] Failing tests first: job named like a stateful service does not touch the service's instances; job named like a service is rejected at apply
- [ ] Apply rejects a name used by more than one workload kind (service, job, cronjob), checked against the configuration and the store; cronjob-generated job names cannot equal a service name
- [ ] Controller `Change` gains a create-only put (transaction compare: key absent); instance and job instance creation use it; a conflict is reported, never overwritten
- [ ] Typed workload reference for instances (`kind` + `name`) written by controllers only; delivery, agent and failure handling use it instead of the bare service string (also removes the node-writable identity used by delivery — coordinate with M181)
- [ ] Startup/lint listing of existing clusters that already have a cross-kind name collision

### Phase 212 — Jobs Run on Real Agents (M212)

Found during the M210 review (2026-11-12): agents read an instance's image only through `lookupServiceImageFromStore` (`agent/agent.go:1093`, `desired/service/{name}/image`); nothing in `agent/` reads `desired/job/{name}/image` or the job command. A job instance on a real agent therefore starts only with a same-named service's image and command, otherwise not at all. Simulator-only tests hid it.

- [ ] Failing test first: a job with no same-named service runs to completion on an agent (integration with the process or container runtime, not only the simulator)
- [ ] Agent resolves job instances (typed reference from M211) from `desired/job/{name}/…`: image, command, pull secret, completion reporting
- [ ] Deploy-cluster check: a one-shot job and a cronjob complete; add to the Deploy Testbed workloads
- [ ] Exempt job instances from Flow 33 (M238 review, B2): since M233/M238 the agent restarts every exited container in place and never publishes `failed` from an observation, so a job instance would loop forever; job instances must report terminal states (`succeeded`/`failed`) instead. Flow 21 in `design/runtime-invariant-flows.md` is stale on this

### Phase 213 — VIP Pool Allocation (M213)

Found in the `design/TESTING.md` triage (2026-11-11), scheduled 2026-11-12.

- [ ] Failing tests first: exhaustion and reuse after 254 create/delete cycles
- [ ] Allocate the lowest free address inside `--vip-cidr` (`controllers/network.go` `determineNextVIPFourthOctet`), report exhaustion explicitly as an observed error, never emit `.255` or an address outside the CIDR

### Phase 179 — Tenant-Scoped Secrets (M179)

Spec, decisions and tasks: OpenSpec change [`openspec/changes/tenant-scoped-secrets/`](openspec/changes/tenant-scoped-secrets/) (design.md, specs/…/spec.md, tasks.md). Legacy name migration split off to M209 on 2026-11-12 (user decision after review round 2).

- [ ] Canonical names `secrets/tenant/{t}/…`, `secrets/cluster/…` via `/api/secret/v2/…`; tenants for services, connections (`owner`) and gates (target service's tenant); name validation (forged grant keys), reserved tenant names and secret first segments
- [ ] CLI: `cca secret set/get/list/delete/share/unshare --tenant/--cluster` (default tenant when omitted), value from stdin or `--from-file`; shares `desired/secret_share/{owner}/{consumer}/{name}`, also for cluster secrets
- [ ] Apply authorized at the owning tenant's scope (one resolution stage, both apply paths); conditional policies no longer widen scope (moved from M182)
- [ ] Resolution and delivery: grant value `{source, reference, mount_path}`, delivery re-checks tenant/grant/share, every container start fetches, legacy grants stay pinned, no restarts from the format change
- [ ] Mixed-version guard over replicas and agents; conflict records + `delete-conflict` for canonical-looking legacy keys
- [x] ~~Drop the `route/` secret-name reservation~~ — decided 2026-11-12 (draft review): the reservation stays permanently; `tenant`/`cluster`/`route` reserved as secret first segments and, with `default`, as tenant names
- [ ] Optional admission policy rejecting services that fall into `default` (off by default)
- [ ] Tests: every scenario in the change's spec.md (acceptance A; share → delivered; `unshare` → a crash restart is refused; cluster secret needs a share; `--tenant` with `--cluster` rejected; upgrade without restarts)

**Draft review (2026-11-12, code-reviewer + security-audit on the OpenSpec draft).** Each finding verified in the code; all accepted into the revised draft except SA-L3/L5 (deferred, out of scope):

| # | Finding | Verified at | Resolution |
|---|---|---|---|
| CR-C1 / SA-H1 | Apply and secret handlers authorize at `ScopeCluster` only; `owner payments` claims a tenant | `api/server.go:718`, `security/fact_authorizer.go:33`, `api/server.go:1839` | Fixed in design: scope of the resolved tenant; owner change needs `cluster.admin` (tasks 2.4, 2.5) |
| CR-C2 | `lang.Compile` is pure, cannot check shares | `api/server.go` `lang.Compile(file)` | Fixed: resolution stage before commit on both apply paths (task 4.1) |
| CR-C3 / SA-M9 | Delivery, agent, connections, pull secrets, gate `key secret` use raw names; connections are global | `security/secret_delivery.go:192-207`, `agent/agent.go:1128`, `lang/compiler.go:890-905` | Fixed: canonical grant key + `{source, reference}` value, per-consumer resolution (tasks 4.2–4.5) |
| CR-C4 / SA-H3 | Legacy names may look canonical (`tenant/x/y`) | `types/validate.go:63` | Fixed: reserved first segments; plan/startup conflict check (tasks 2.2, 3.2) |
| SA-H2 / CR-H6 | Old replica ignores `?tenant=`, writes flat key; guard misses no-report and default-tenant writes | `api/server.go:1810`, `security/keyring_migration.go:60-93` | Fixed: `/api/secret/v2` (old replicas 404), separate guard helper, default writes gated, 409 without reporter (task 3.1) |
| SA-H4 / CR-H3 | Lifting `route/` reservation is racy and stateless | `types/validate.go:105` `IsSystemOwnedSecretName` | Fixed: reservation kept permanently |
| SA-H5 | Crash restart reuses tmpfs after unshare | `design/config-secrets.md` failure table | Fixed: agent revocation (task 4.6) |
| CR-H1 | Re-apply before migration breaks existing services | design | Fixed: legacy fallback for existing grants (task 4.2) |
| CR-H2 / SA-M6 | One txn per secret exceeds 128 ops; no guards; no keyring precondition; mapping untrusted | `store/memory.go:35` | Fixed: two-phase resumable migration, preconditions, mapping validation, foreign-tenant refusal (tasks 5.x) |
| CR-H4 / SA-M3 | `secretDeliveryRole` cannot read shares | `security/secret_delivery.go` (no `secret_share`) | Fixed: task 4.3 |
| CR-H5 / SA-M7 | Listing uses `secret.metadata.read`, not `secret.read`; status/describe leak | `api/server.go:1839`, `api/status.go:463`, `api/describe.go:572` | Fixed: keep `secret.metadata.read` per scope; filter status/describe (task 4.7) |
| SA-M4 / CR-M1 | Share key prefix ambiguity; shares survive delete | design | Fixed: `{owner}/{consumer}/{name}`, exact Gets, delete cascade (task 2.7) |
| SA-M1 | Fallback to `default` on store error | `tenant/tenant.go:53-63` | Fixed: only absent owner → `default` (task 2.3) |
| SA-M2 | Error text is an existence oracle | design | Fixed: one error text |
| SA-M5 | Share facts writable through apply with `workload.create`; ABAC skips scope | `security/fact_authorizer.go:48-56`, `security/api_authorizer.go:122-135` | Fixed: `desired/secret_share/` → `cluster.admin`; ABAC scope stays M182 |
| CR-M2/M3/M6, SA-M8 | `default` rules, name length, missing scenarios | spec | Fixed in spec and task 2.2 |
| CR-M7 | "Flow 9" does not exist; Flows 27/28 change | `design/runtime-invariant-flows.md` | Fixed: task 1.1 |
| SA-L1 | No audit records specified | spec | Fixed: audit requirement (task 6.2) |
| SA-L2 | `TenantSecretStore` unwired | `tenant/secret_isolation.go` (no production caller) | Fixed: delete (task 2.8) |
| SA-L3/L5 | Quotas, tenant deletion | — | Out of scope (proposal non-goals); tenant deletion leaves secrets owned by the name, noted for multi-tenancy work |

**Review round 2 (2026-11-12, revised draft).** Each finding verified in the code; user decisions 2026-11-12: gate tenant = target service's tenant, connections get `owner`, cluster secrets shareable, migration by controller (M209), fetch on every start, conditional-policy fix in M179, jobs out of scope, split migration to M209.

| # | Finding | Verified at | Resolution |
|---|---|---|---|
| SA HIGH-1 | Service name `x/secret/y` forges grant key of `x`; names not validated in `lang/` | `lang/parser.go:1397` `expectHierarchicalName`, no `ValidateResourceName` in `lang/` | Fixed: segment validation, reserved attribute segments, grant facts only from declared references (tasks 2.2, 3.1) |
| SA HIGH-2 | Global connections: any tenant redefines `db`, receives others' secrets | `desired/connection/` → `workload.create` | Fixed: connection `owner`; secret resolves in the connection's tenant; change needs owner scope (tasks 2.4, 5.2) |
| CR N1 / SA HIGH-3 | Grant value drops explicit mount path | `lang/compiler.go:870` | Fixed: `{source, reference, mount_path}`, old value parsed (tasks 5.3, 5.6) |
| CR N2 | Grant changes restart every instance (config hash) | `agent/agent.go:1388` | Fixed: hash over `(reference, mount_path)` (task 5.7) |
| CR N3 | Phase 2 exceeds 128 ops | `store/memory.go:35` | Fixed in M209: phases 2a/2b |
| CR N4 / SA HIGH-5 | Gates and jobs have no owner | `lang/ast.go:497` `RouteDecl` | Fixed: gate = target service's tenant (task 5.5); jobs out of scope (pull secret key has no production reader) |
| CR N5 | Per-fact authorizer has no tenant; two principal types | `security/fact_authorizer.go:26-30`, `tenant/policy_gate.go:121` | Fixed: one resolution stage for both paths (task 3.1) |
| CR N6 | Share-revision guard on grant write impossible (sequential Puts) | `api/server.go:702` | Fixed: guard dropped, delivery is the enforcement point |
| CR N7 | Old agents not guarded | `security/keyring_migration.go:51` pattern | Fixed: node report `secret_name_format` (task 4.2) |
| CR N8 | Canonical-looking legacy keys unreachable, block forever | design | Fixed: conflict records + `delete-conflict` (task 4.3) |
| CR N9 / SA MEDIUM-11 | Cluster share contradiction; no delivery check for cluster secrets | `security/secret_delivery.go:192-207` | Fixed: cluster secrets reach tenants via shares; delivery checks them |
| SA HIGH-4 | Foreign grant blocks owner deleting a leaked secret | design | Fixed: only own-tenant grants block; `--force` (task 4.5) |
| SA MEDIUM-6 | Conditional policies skip scope | `security/api_authorizer.go:122-130` | Fixed in M179 (task 3.4); removed from M182 |
| SA MEDIUM-7 | `intent/secret_names/` writable with `workload.create` | `security/fact_authorizer.go` `workloadFactPrefixes` | Fixed in M209 (`cluster.admin`, re-validation, hash) |
| SA MEDIUM-8 | v2 path ambiguity (`share`, `migrate-names` as names) | design | Fixed: fixed endpoints with query/body (task 4.1) |
| SA MEDIUM-9 | Same-named canonical secret silently replaces legacy value | design | Fixed: legacy grants stay pinned (task 5.2) |
| SA MEDIUM-10 | Revocation races; legacy agent API checks grant only | `agent/secret_api.go:253` | Fixed: fetch on every start, generation counter, share check (tasks 5.6, 5.8) |
| SA MEDIUM-12 | Parser cannot express qualified references; invalid grants skipped silently | `lang/parser.go:1548`, `security/secret_delivery.go:199` | Fixed: tasks 5.1, 5.4 |
| SA MEDIUM-13 | Hierarchical name squatting | `lang/compiler.go:312` | Fixed: first segment must equal owner (task 2.3) |
| SA MEDIUM-14 | Compromised node claims instances | M181 notes | Accepted until M181; stated in threat model (task 6.3) |
| CR M1 | Reserved tenant names break existing services; unknown tenants | `lang/compiler.go:312-318` | Fixed: lint/startup listing; `--tenant` requires a declared tenant (tasks 2.5, 4.1) |
| CR M2 | Checklist contradicted design | milestones.md | Fixed: checklist rewritten |
| CR M3 | Migration as long HTTP request | — | Fixed in M209: intent + controller |
| CR M4 | Dual grants during migration | — | Fixed in M209: de-duplicate by reference |
| CR M5/M6, SA LOW-15/16/18/19 | Missing scenarios; mount collisions; share to `default`; listing via `GrantedScopes`; audit fields | spec | Fixed in spec/design |
| SA LOW-17 | Refusal reasons in observed state are an existence oracle | `security/secret_delivery.go:108-116` | Rejected: operator-visible, low; recorded as accepted risk |
| SA LOW-20 | Old replica `/api/secret` accepts `tenant/x/y` | — | Covered: conflict records at first guard pass |
| SA LOW-21 | Owner-change TOCTOU | — | Rejected: owner change needs `cluster.admin`; apply has no transaction (residual, low) |
| CR L3 | Guard passes while a stopped replica's lease expired | — | Accepted: upgrade rule in release notes; returning replica blocks further writes |

**Review round 3 (2026-11-12).** Each verified in code; user decisions 2026-11-12 (all recommendations accepted): job hole fixed first as M210; legacy grants byte-identical; conditional policies cluster-only; stored owner/target checked; decode table with cluster default; ownerless connections need `cluster.admin`; guard only on set/share; share/connection visibility; `keyring/legacy` none|retired for set/share; one release in four steps. All other findings fixed in design.md/spec.md/tasks.md:

| # | Finding | Verified at | Resolution |
|---|---|---|---|
| CR H1 | New hash format restarts every instance on agent upgrade | `agent/agent.go:1388`, stored hash `:1004` | Legacy bytes unchanged + golden test (task 3.7) |
| CR H2 / SA M4 | Conditional policies have no scope field | `security/api_authorizer.go:21-25` | Cluster scope only, `ResourceContext{Team}` on scoped checks, upgrade note (task 1.9) |
| CR H3 | One `source` cannot hold several roles; pull secrets have no grant | `lang/compiler.go:358`, `security/secret_delivery.go` | `roles` list; per-service canonical connection/pull facts; explicit pull grant kept (task 3.2–3.3) |
| CR H4 | Pin order contradictory; no unpin; legacy values not rotatable | design | Order fixed; pin ends with the legacy key; `--legacy` update (task 2.3) |
| CR H5 / SA M5 | `keyring/name_*` writer, trigger, roles undefined | `security/rbac.go:240-275` | `KeyringEnvelopeCodec` reporter loop; canonical paths wait for the marker; roles (tasks 2.5, 2.6) |
| SA H1 | Re-apply without `owner` or with a new gate target takes over another tenant's object | `api/server.go:702` (Put only) | Stored owner/target checked (task 1.6) |
| SA H2 | Job named like a service gets its secrets (released code) | `controllers/job.go:177`, `security/secret_delivery.go:152` | Fixed in M210 |
| SA H3 / CR M3 | Facts without a tenant would open to team scopes | `security/fact_authorizer.go:33` | Decode table; everything else `ScopeCluster`; classification test (task 1.6) |
| CR M1 / SA M1 | Reserved segment list open-ended; route `a/service`; lexer-valid names | `lang/lexer.go:276`, `tenant/scoped_query.go:118` | Generated-list test; single-segment routes/connections; lint of failing names (tasks 1.1–1.3) |
| CR M2 / SA M9 | Gate overwrite, missing target, `/api/gate-key` | `security/gate_key_delivery.go`, `api/node_gate_key_delivery.go:63` | Stored target, unknown target rejected, gate-key stays cluster-only (tasks 1.6, 3.5) |
| CR M4 | v1 envelopes do not bind the key | `security/envelope_codec.go` | set/share need `keyring/legacy` none|retired (task 2.4) |
| CR M5 / SA M3 | Connection owner storage; ownerless connections | `lang/compiler.go:890-905` | Owner in the JSON value; ownerless need `cluster.admin` (tasks 1.5, 1.6) |
| CR M6 / SA M8 | Tmpfs reuse paths remain | `agent/secret_delivery.go:150`, `agent/init.go:325` | Wipe at stop, init uses current material, generation counter (task 3.8) |
| CR M7 / SA M2 | Guard node set wrong; blocks revocation; forged reports | `security/node_reports.go:19-37` | Nodes from `enrollment/node/`; set/share only; forged report accepted until M181 (task 2.4) |
| CR M8 / SA L1 | Docs contradict (cluster grant, share key, mount paths) | `design/cli-reference.md:96`, `lang/parser.go:1553` | Fixed in config-secrets.md, cli-reference.md, design.md |
| SA M6 | `/api/state` shows all shares and connections | `tenant/scoped_query.go:99-110` | Visibility rule (task 2.8) |
| SA M7 | Compromised-node mechanism mis-described | `agent/agent.go:1872` | Corrected; accepted until M181 (task 4.1) |
| SA M10 / M11 | Orphan tenants; cascade over 128 ops | `store/memory.go:35` | Declaration only for set/share; share cap 100 (tasks 2.2, 2.7) |
| SA L2–L8 | Audit request ID, CLI fallback, agent validation, tenant-state errors, tenant change at restart, stale-replica plant, grants never deleted | various | Fixed in tasks or documented (L6, L7, L8 accepted) |

### Phase 209 — Secret Name Migration (M209)

Split from M179 on 2026-11-12; scheduled right after M179 (number chosen so nothing is renumbered). Draft: OpenSpec change [`openspec/changes/secret-name-migration/`](openspec/changes/secret-name-migration/), not yet reviewed.

- [ ] Independent review of the draft (`code-reviewer` + `security-audit`); findings recorded here
- [ ] `--plan` (cluster `secret.metadata.read`) and `--apply` writing `intent/secret_names/` (`cluster.admin` through apply) with preconditions and mapping validation
- [ ] `secret-name-migration` controller: phases 1, 2a, 2b; shares for other-tenant consumers; resume; audit
- [ ] Tests: every scenario in the change's spec.md; deploy cluster migration under traffic with 0 restarts

### Phase 180 — HA Correctness (M180)

- [ ] Leader election on an etcd lease (`GrantLease` exists) instead of wall-clock timestamps
- [ ] Leader key revision compared in every controller transaction (fencing)
- [ ] Multi-prefix controller scans read at one pinned revision — **scheduled as M265** (2026-11-23; same item, found again in the M262 testbed check)
- [ ] Persisted JWT signing keyring shared by API replicas; `token_use` claim separates user and workload tokens
- [ ] Integration test: deposed leader's transaction is rejected
- [ ] Node heartbeats on etcd leases (architecture review 2026-11-10): agents write `time.Now()` (`agent/telemetry.go` `WriteHeartbeat`) and `NodeFailureController` compares it with the control plane's clock (30 s timeout), so clock skew > 30 s marks a healthy node unreachable and triggers mass rescheduling. Use `PutWithLease` + TTL (key expiry = failure, etcd is the only clock)
- [ ] Fencing covers the `HARunner.stopControllers` timeout path: after 10 s it only logs "forcing stop" and clears its fields while the old runner's goroutines may still commit (architecture review 2026-11-10)
- [ ] Absence guards: a decision based on a missing key is CAS-protected only when the controller also writes that key; decide how transactions guard scanned prefixes (e.g. per-prefix revision compare) alongside the pinned-revision item; `maxInputKeyGuards` weakens guarding further (architecture review 2026-11-10)

### Runner hardening (unscheduled; architecture review 2026-11-10)

- [ ] Keyring watch has no backoff when `Watch` keeps returning a closed channel (M215 review SA3): `RunKeyringWatch` re-subscribes and refreshes in a hot loop; add a short delay before re-subscribing
- [ ] Flaky `TestControlPlaneRestart_NoDataLoss` (integration/ha_resilience_test.go:230): failed once in CI on 089a4ff ("running instances during outage: got 3, want 9") after killing controller groups and a fixed 200 ms sleep; passes 8/8 alone and 3/3 as a full package under -race locally. Replace the sleep-then-assert with a `waitFor` on the condition the test means. **Failed again 2026-11-23** in Test run 45219583500 on e2549e2 (got 6, want 9; the log shows rebalancing during the test, i.e. M267's stop-and-replace moves); flagged by all three external reviews of 2026-11-23 because it keeps master's Test workflow red; to be fixed with M267 or right after it
- [ ] A production controller missing from `controllerOutputPrefixes` passes every write unchecked (`enforceWriteDomain` returns the changes unchanged for an undeclared controller): add a test that fails when a controller in the production list has no declared write domain (found during M177 step 3)
- [ ] `DeltaController` / `deltaBuffer` / `ReconcileDelta` plumbing has no implementer (dead code since added): implement for the hot controllers (endpoint, instance) or delete
- [ ] A controller loop returning nil makes `Runner.Run` cancel every controller while the node still holds leadership (`controllers/runner.go` `Run`, `runSingleController`): treat a nil exit as an error and restart
- [ ] Controller restart backoff never resets (`runSingleController` `attemptIndex`): reset after a healthy period
- [ ] A cycle abandoned after CAS retries waits for the 30 s resync: re-arm the reconcile trigger
- [ ] Repo hygiene: ~180 MB of stale build binaries in the repo root (`cca`, `cca-linux*`) → gitignored `dist/`; split `agent/agent.go` (~2,000 lines)

### Test gaps (unscheduled; `design/TESTING.md` triage 2026-11-11)

- [x] ~~VIP pool has no bound and no reuse~~ — scheduled as M213 (2026-11-12, found bugs are prioritized as milestones)
- [ ] `cca apply` does not run the linter's reference checks: an undefined volume reference and duplicate service/volume names are reported only by `cca lint` (`lang/linter.go`). Decide whether apply rejects them; test on the apply path
- [ ] Two services mounting the same exclusive volume: only `TestExclusiveAttachEnforced` (provider level) exists; add a scheduler/agent-level test for the second service's outcome
- [ ] Delete a desired volume while attached: the provider refuses it (`TestDeleteVolumeWhileAttachedReturnsError`), but `TestStorageControllerCleansUpRemovedVolume` covers only an available volume at controller level
- [ ] Watch ordering with concurrent writers (`TestWatchEventOrdering` uses one writer)
- [ ] One integration test for the full lifecycle: deploy → scale → update image → rollback

### Phase 181 — Store Access Isolation (M181)

- [ ] Design doc: agent access to state (etcd roles vs API gateway)
- [ ] From M280 (2026-11-26, user decision): etcd's peer port 2380 trusts the etcd access CA, which also signs every
  worker's etcd client certificate. A worker can therefore reach 2380 if the operator leaves it open; the product
  does not manage host firewalls (kubeadm model). Close it here, e.g. with a separate etcd peer CA, or by etcd
  identity checks on peers.
- [ ] From M280 (2026-11-25): M280 gives distinct etcd identities (`cca-server-etcd-client-certificate.pem`, CN
  `etcd-client-cca-server`; one `node-etcd-client-certificate.pem` per node, CN `etcd-client-<node-id>`, all from the
  etcd access CA), but etcd's client-certificate auth only checks the CA, so each still has full access.
  - Use these identities for etcd users and roles.
  - Start with an inventory of every etcd operation the server and agent perform.
  - Investigate whether a component-level role on existing prefixes already gives meaningful least privilege (agents
    unable to write `desired/`, `auth/`, `placement/` or `secrets/`) before assuming a key-layout migration.
  - Include bootstrap (root user, `auth enable`) and lock-out recovery.
- [ ] Agents limited to their node's keys and read-only desired state
- [ ] Secret provenance (M177 security review F4): with direct etcd write access an agent holding the old legacy key can plant v1 envelopes under `secrets/`/`credentials/` (and roll back v2 values or `keyring/`); the M177 migration re-encrypts whatever v1 it finds. Closing agent write access to `secrets/`, `credentials/`, `keyring/` and `observed/keyring/` removes this; also decide on version binding for v2 values
- [ ] Secret delivery checks binding (found during M174): agents can no longer write placements, grants or `observed/instance/{id}/service`; instance → service mapping from a control-plane-only fact
- [ ] Short-lived node certificates with rotation; removed nodes rejected by etcd and API
- [ ] Threat model T5 updated with the real residual risk
- [ ] Keyring facts (M178 review SA3/SA9): remove `intent/keyring/` from the api-server and controller store roles' write access; etcd trusts every cluster-CA certificate (a worker's node cert can read and write all of etcd, add members, take snapshots) — separate etcd CA or client-cert hostname restrictions
- [ ] Store-layer audit writes (found during M175): `AuthorizedStore` persists an audit entry to etcd (`StoreBackedAuditLog.Log` → `persistEntry` → Put) for every allowed Get/Scan/Watch, so reads become etcd writes (an uncached status call wrote ~615 before M175, still one per scan); persist denies and writes, keep allowed reads in memory or aggregated per request; measure etcd puts/s before and after

### Phase 182 — Security Defense in Depth (M182)

- [ ] Audit every `os/exec` and runtime command path (external review 2026-11-23): image references, command and argument construction, environment variables, lifecycle hooks, init commands, exec probes, privileged runtime calls and host filesystem access; each input traced to its source and validated, with a test per path that rejects a hostile value

- [x] ~~Conditional policies (M178 review SA7)~~ — moved to M179 (task 3.4) on 2026-11-12: tenant scoping is meaningless while a conditional policy grants every scope
- [ ] Transient KMS errors exit the replica (M215 review SA2): `verifyKeyringRootCheck` (`security/keyring.go:218-221`) maps any `UnwrapKey` error to `ErrKeyringRootCheckFailed`; only an authentication/decrypt failure should, other errors take the non-fatal refresh path. Failing test with a KMS provider that times out
- [ ] CA key exposure (M178 review SA8): every HA replica loads `ca-key.pem` for enrollment; only the leader or a dedicated signer should hold it
- [ ] Volume host path must be under the storage provider root
- [ ] Secret API bound to the bridge gateway; caller IP must match the token's instance
- [ ] Process runtime refused when TLS is enabled unless `--allow-process-runtime`
- [ ] nftables ruleset input validated (IPs, names)
- [ ] `/api/state` returns raw desired config values: apply the describe/status sensitive-key redaction there too (found during M173)
- [ ] Paginated store scans
- [ ] CI check: every `controllers.New*` and API `Set*` has a production caller
- [ ] `/metrics`: requires authentication (or a dedicated scrape token) and goes through the rate limiter; builds counts from a cached or counts-only path instead of a full status build per scrape (found during M175)
- [ ] Team-scoped status: filter Networking, Volumes, CloudIdentities and Endpoints by visible services, as Services/Instances/Gates already are; filter secret names, not only grants (found during M175)
- [ ] Status discovery treats empty-valued keys such as `{svc}/resources/cpu` as services: discover only root markers (found during M175)
- [ ] Status cache (found during M175): `handleStatus` writes `?all=true` responses (stopped instances included) to the 2s cluster-scope cache that plain requests read, so `cca get` can briefly show stopped instances; cache only the plain view or key the cache by the `all` flag

### OpenSpec pilot (before M179)

Decision in `design/chats/chat-03nov-2.md`: adopt OpenSpec, pilot on GitOps, migrate no existing documentation. Changed 2026-11-11: the pilot moves forward to M179 (Tenant-Scoped Secrets), the next milestone, so that requirement scenarios serve as its acceptance criteria; GitOps (M206/M207) becomes the second change.

Roles: `CLAUDE.md` = engineering rules and invariants; `design/` = architecture and implementation details; `design/runtime-invariant-flows.md` = end-to-end chains across components (Flows 11, 24, 25 stay there; specs link to flows and flows link back, nothing copied); `openspec/specs/` = behaviour requirements of maintained capabilities; `openspec/changes/` = work in progress; `milestones.md` = roadmap.

- [x] Install pinned `@fission-ai/openspec@1.16.0` (needs Node >= 22.12.0; local v25.9.0); record the version. Done 2026-11-11: run as `npx @fission-ai/openspec@1.16.0 …` (a global `npm install -g` needs root on this machine, so there is no `openspec` on PATH); telemetry turned off (`config set telemetry.enabled false`)
- [x] `openspec init --tools claude` on a clean tree; review `git status` and `git diff -- .claude/` before committing; keep existing agents, skills and workflows unless a real conflict shows up. Done 2026-11-11 with only `design/TESTING.md` and `milestones.md` modified: it added `openspec/`, `.claude/commands/opsx/` (6 commands) and 6 `.claude/skills/openspec-*` skills, and changed no existing file
- [ ] Workflow ownership: OpenSpec drives proposal → specs → tasks → implementation → archive for OpenSpec-managed capabilities; `.claude/workflows/feature-development.js` does not run a competing pipeline for the same change; project-manager and technical-writer agents stay; `release-pipeline.js` / `scripts/release.sh` keep release execution
- [x] Minimal `openspec/config.yaml`: `schema: spec-driven`, `context` points at CLAUDE.md and `design/` (no restated invariants), `rules` per artifact, `operations.apply.guidance` (inspect implementation and call graphs first, report real test results). The `specs` and `tasks` rules add: every scenario names its test, and those tests are written and seen failing first
- [x] (drafted 2026-11-11 in `openspec/changes/tenant-scoped-secrets/`, `openspec validate` passes; not yet reviewed, two open questions in its `design.md`) First change `tenant-scoped-secrets` drafted from the M179 checklist and `design/config-secrets.md`; every requirement scenario names the test that proves it, and those tests are written and seen failing before implementation
- [ ] Second change `git-backed-configuration-sources` drafted from M206/M207 and existing architecture, resolving: Git outage, invalid revision, source ownership, partial application, concurrent revisions (pin to commit), sync vs health, `cca scale` overrides, manual `cca apply` (`cli` owner, conflict/adoption), etcd transaction limits
- [ ] Review ownership, override, prune and transaction semantics before implementation starts
- [ ] Release order per change: tasks done → tests pass → `openspec archive` → update the milestone's links (M179, later M206/M207) to `openspec/specs/...` and the dated `openspec/changes/archive/<date>-<change>/` → `scripts/release.sh`

### GitOps — Phases 206–207

Proposal: `design/chats/chat-03nov.md`. Git supplies desired-state inputs; policy, scheduling, execution and observation stay with CCattler. Ownership and prune come first because they also fix `cca apply` today. Numbers are out of priority order (added 2026-11-03 at the end of the sequence, after M205); renumber in the next priority pass.

### Phase 206 — Apply Ownership & Prune (M206)

- [ ] Design as OpenSpec change `git-backed-configuration-sources` (see OpenSpec pilot; `design/gitops.md` only if the pilot is dropped): owner model, ownership keys, prune rules, conflict rules; cross-component flow in `design/runtime-invariant-flows.md`
- [ ] Decide how `intent/user/` overrides (`cca scale`) relate to an owner: kept as a separate layer or reverted by the owner
- [ ] Ownership facts per resource (e.g. `source/{owner}/owns/{kind}/{name}`), not per fact key; new root in `controllerOutputPrefixes`, store RBAC roles and `key-ownership-matrix.md`
- [ ] `cca apply` records owner `cli`; applying a resource owned by another owner is refused with the owner's name
- [ ] Prune: resources owned by this owner and missing from the applied set are deleted; generalize `collectRemovedGateFacts` to every resource kind
- [ ] Prune never runs on a partial or failed compile; an empty candidate is refused unless explicitly forced
- [ ] Per-resource atomic commit within the etcd operation limit: either enforce a maximum facts-per-resource or add staged generation and promotion for larger resources; source-wide application resumable and recorded by revision
- [ ] `cca diff` lists additions, changes, removals and ownership conflicts per resource
- [ ] Integration tests: remove a service from a directory → deleted; another owner's service untouched; repeated apply is a no-op

### Phase 207 — Git Configuration Sources (M207)

- [ ] Design in the same OpenSpec change: source facts, lifecycle, status model, Git client choice (`git` binary vs Go library: air-gap and supply-chain impact)
- [ ] `cca source add/list/status/diff/sync/pause/resume/remove`; `design/cli-reference.md`
- [ ] Source reconciler under controller leadership: poll, resolve branch to SHA, fetch only the path, render values, compile, validate, apply through M206 as the source's owner
- [ ] Source identity: one service principal per source, grants scope what it may manage (e.g. one tenant); compiled facts go through the policy gate
- [ ] Safe fetch: allowed URL schemes and hosts, path traversal and symlink protection, size limits
- [ ] Credentials stored as CCattler secrets, never in URLs (depends: M174)
- [ ] Failure handling: fetch or compile failure keeps last good state, reports Failed, never prunes
- [ ] Status API: fetched revision, applied revision, sync status, last error; health reported separately from workload observations
- [ ] Integration tests with a local bare repository; e2e on the deploy cluster

### Phase 183 — eBPF Data Plane Correctness (M183)

Harden the eBPF data plane (M128–M134) to the point where it can fully replace nftables for VIP, SNAT, and basic network policy — running a single data plane instead of two in parallel. Discovered during VXLAN CI investigation: tc SNAT was stateless and broke TCP reply packets; agent restart race deleted BPF pin directory; no TCP-level integration tests existed; packet flow matrix was undocumented.

- [x] Fresh nodes (deploy run 42258226406, kernel 7.0.0-38): `bpf_skb_ct_lookup` "not supported" because `nf_conntrack`/`nf_nat` were not loaded; the agent now loads both before creating the BPF collection

**tc SNAT conntrack validation:**
- [x] Make `cca_tc_snat` conntrack-aware via `bpf_skb_ct_lookup` — skip SNAT for reply-direction packets
- [x] Add `IP_CT_DIR_ORIGINAL`/`IP_CT_DIR_REPLY` defines to `cca_ct_helpers.h`
- [x] Document packet flow matrix in `NETWORK_GRAPH.md` (all source→dest combinations)
- [x] Update `EBPF_GRAPH.md` — SNAT call tree with conntrack, kfuncs table
- [ ] Validate tc SNAT conntrack fix passes 10+ CI runs without init probe regression
- [ ] Verify container-initiated egress (container → external) still works with SNAT

**Agent restart BPF pin race:**
- [x] Intermittent multi-port VIP failure on eBPF (run 41851786175, e0c7bfe): right after the node-failure test, `curl` from worker-2 to whoami-multiport port 80 failed for 30s (exit 7/28) while worker-1 got 200; both backends answered on their pod IPs. Reproduced on bare metal (run 42043261538, 479a717): `cca_backends` on node-2 held 4 slots for the port-80 VIP, `:80` and `:8081` of both instances; whoami only listens on 80, so ~half the connections failed (live curl `000 200 000`). Cause: endpoints are one per instance per exposed port and `resolveServiceBackends` took all of them regardless of the VIP port; nftables had the same backend list. Fix: only endpoints whose container port equals the VIP port become backends (`TestDataPlaneMultiPortVIPUsesOnlyVIPPortEndpoints`). Port 8081 still has no VIP (M191)
- [ ] Investigate slow recovery after an agent restart on eBPF under load: run 41673229739 (eBPF, Airflow + whoami + gate-tls) took 64s until worker-1 reached the whoami VIP again, vs 9-11s on nftables without Airflow. eBPF programs attached and the whoami instance started within 2s of the restart; the delay is between endpoint publication, readiness and backend map programming. Collect eBPF map dumps and agent logs beyond the 200-line journal cap. Next run 41682266710 (same load, eBPF, real capacity, right-sized Airflow) recovered in 23s, so it varies with load or timing
- [ ] `cca top nodes` shows 0% CPU/memory used on nodes running 5-6 workloads (run 41682266710): the usage column is not populated
- [ ] Fix `removePinnedMaps()` to only remove pins created by THIS instance (PID-namespaced pin dir or flock)
- [ ] Add integration test: restart agent under load, verify BPF maps survive and service map entries persist
- [ ] Add startup log line: "reusing existing BPF pins" vs "creating fresh BPF pins"

**eBPF TCP integration tests:**
- [ ] Add e2e test: host-ns → remote container TCP via VIP (the init probe path)
- [ ] Add e2e test: container → container TCP cross-node via VIP
- [ ] Add e2e test: container → external host TCP (egress SNAT path)
- [ ] Add e2e test: verify `nc` TCP connectivity, not just ICMP ping, in cluster health check
- [ ] Each test row from NETWORK_GRAPH.md packet flow matrix has a corresponding e2e assertion

Policy and nftables elimination items moved to Phase 197.

### Phase 184 — HA Etcd Cluster Validation (M184)

First end-to-end validation of HA control plane on vmherd: 3-node etcd raft cluster, leader-elected cca-server, control plane failover, and etcd member failure recovery.

- [ ] vmherd Herdfile: 3 ctrl (4GB) + 1 worker (2GB) on 192.168.125.0/24
- [ ] Ansible inventory mapping vmherd VMs to HA groups (etcd, controlplane, workers)
- [ ] Test workload: whoami (3 instances) + whoami-multiport (2 instances)
- [x] `cca health`: control-plane health from the API server's `/healthz` (store reachable, controller leader lease), non-zero exit when unhealthy or unreachable; replaces `etcdctl endpoint health` in scripts and agents (no etcdctl)
- [ ] HA validation script: 9 checks (reachability, etcd health, API, leader election, nodes, workload, VIP, failover, etcd failure)
- [ ] Deploy cluster via `ha-deploy.yml` with existing HA Ansible roles
- [ ] Verify etcd 3-member quorum, leader election, workload placement
- [ ] Control plane failover: stop leader cca-server, verify new leader within 30s
- [ ] etcd member failure: stop one member, verify quorum holds (2/3), API works
- [ ] Recovery: restart failed components, verify they rejoin

### Phase 197 — eBPF Policy & nftables Elimination (M197)

Second half of the original Phase 151 checklist. Depends: M183.

**eBPF network policy (basic):**
- [ ] Review identity-based design draft [design/network-policy-identity.md](design/network-policy-identity.md) (identity maps instead of per-node IP rules; default-deny derived from team/export/gate declarations); the items below assume the CIDR model and change if the draft is accepted
- [ ] tc ingress program on cca0 for ingress allow/deny by source CIDR (replaces nftables filter FORWARD)
- [ ] BPF map populated from `derived/network/rule/` facts by agent reconciler
- [ ] Default-deny when at least one policy applies to the service
- [ ] Integration test: policy blocks cross-service traffic, allows permitted

**nftables elimination gate:**
- [ ] M183 complete and all items above done
- [ ] Remove nftables VIP chains when `--dataplane ebpf` (currently kept as fallback)
- [ ] Remove nftables POSTROUTING masquerade per-container rules when eBPF SNAT active
- [ ] `--dataplane ebpf` tested on all three targets: bare-metal, Vagrant, Lima
- [ ] Document kernel version requirements (6.6+ for TCX, 5.18+ for conntrack kfuncs)

### Phase 205 — Airflow Triggerer & Observability (M205)

Future placeholder: additional Airflow services for full Helm chart parity.

- [ ] Triggerer service (deferrable operators, exec-based probes)
- [ ] StatsD metrics exporter sidecar
- [ ] Log groomer via existing logging DSL keyword

## Milestones

Ordered by priority. Renumbered 2026-11-03: the security review milestones were inserted as M171–M177, and the former M171–M193 became M178–M200. Renumbered 2026-11-06: M174 was split into M174–M178, and the former M175–M203 became M179–M207. Renumbered again 2026-11-06: the status bulk-read milestone was inserted as M175 (blocker), and the former M175–M207 became M176–M208. Earlier plans in `design/plans/` use older numbers.

| Milestone | Phases | Demo |
|-----------|--------|------|
| **Tier 0 — Finish & verify what shipped** | | |
| M170 — Gate HTTPS Listener & End-to-End Validation | 170 | Gate TLS moves from the service VIP to a node `:443` listener on the agent gate proxy: SNI selects the gate cert, Host routes to the service, service ports stay plain HTTP for in-cluster callers, multiple gates per service, works on every data plane. Then validate on the deploy cluster (15 e2e cases). Fixes M169 gaps: TLS-only gates not dispatched on nftables, eBPF ignored TLS. Depends: M169. |
| **Tier 0S — Security review fixes (2026-11-03)** | | |
| M171 — Enrollment Identity Hardening | 171 | The CA sets the node certificate identity itself instead of copying the CSR subject, so a join token can no longer produce a `ccattler-server` (cluster-admin) certificate. Node certs are client-auth only with no CSR-chosen SANs. Node IDs are validated and reserved names refused. A join token is consumed atomically. |
| M172 — Agent Debug API Lockdown | 172 | The agent debug API (`/debug/exec`, `/debug/images/pull`) requires an mTLS client certificate from the cluster CA and an admin principal. Ansible binds it to loopback until then. |
| M173 — API Authorization Correctness | 173 | Store grants and ABAC policies reach the API authorizer in every API process (AuthController was never wired). `/api/state` and `/api/watch` use a prefix allowlist instead of the bypassable denylist. Authenticators skip tokens from other issuers instead of aborting the chain. The watch limit is enforced atomically. |
| M174 — Secret Delivery to Agents | 174 | Agents stop decrypting: `POST /api/node/secrets` delivers only the secrets granted to instances placed on the calling node, through a narrow `secret-delivery` store principal, audited. Material lives in tmpfs and is bind-mounted read-only. New `waiting-for-secrets` state before `pulling` (not a failure). Enrollment no longer sends the master key. Legacy secret API only as a deprecated opt-in. |
| M175 — Status Snapshot & Bulk Reads | 175 | Blocker for the next milestones (every `cca top`, `cca get`, `cca status` on the deploy cluster stalls). Uncached `GET /api/status` (behind `cca top`, `cca get`, `cca status`) takes 17–21s on the deploy cluster: ~330 sequential store reads per call. Build status from a fixed set of prefix scans indexed into maps, so round-trips do not grow with instances, nodes or services. Failed required scans return an error, not an empty-looking cluster; authorization and visibility unchanged; still eventually consistent (one-revision reads are M180). Benchmark with injected 110ms latency first. Target: well below 1s uncached. Controller read audit is a separate follow-up. |
| M176 — Gate Key Sealing & Delivery | 176 | Gate TLS private keys sealed under `secrets/route/…` instead of plain facts; `tls { key secret "…" }`; agents fetch them through `POST /api/node/gate-keys` and cache them in tmpfs so TLS survives an agent restart while the API is down. Upgrade note: secret names starting with `route/` are now reserved for gate keys — rename any user secret under `route/` before upgrading. Depends: M174. |
| M177 — Root Key, Keyring & Key Migration | 177 | Fresh control-plane root key (the old master key was on every worker), keyring in etcd with `root_check`, envelope v2 bound to its store key. Gated `cca secret migrate-keys` re-encrypts every v1 envelope with persisted progress; gated `retire-legacy-key` ends use of the old key. Depends: M174, M176. |
| M178 — Keyring Rotation | 178 | `cca secret rotate` as a fact; leader-elected keyring controller with create-only KEKs, CAS re-wrap in bounded batches, crash-safe resume, grace-period retirement. Depends: M177. |
| M210 — Job Secret Isolation Fix | 210 | Secret delivery refuses job instances and undeclared services: a job named like a service no longer receives that service's secrets (hole since M174). Also ships M215: the keyring watch refreshes once after subscribing, so a root key rotation during a replica's startup is not missed for up to 60 s. Upgrade note: none. |
| M215 — Keyring Watch Startup Gap | 215 | Bug fix: the keyring watch refreshes once after subscribing, so a root key rotation during a replica's startup is not missed for up to 60 s; fixes the flaky CI test that exposed it. Shipped with M210. |
| M214 — Adversarial User Testing | 214 | Exploratory testing on the deploy cluster as a real (non-admin and admin) user trying to misuse or break the system; every confirmed finding becomes a failing automated test and a prioritized milestone item; confirmed attacks become a repeatable `test/e2e/adversarial/` suite in the deploy run. Scheduled right after M210 (user decision 2026-11-12: found bugs first). |
| M216 — API Authorization Gaps | 216 | Bug fix (M214 run 1): deleting a user keeps its grants and tokens valid; `/api/gc` has no capability check (a read-only user deletes facts); a route sweep test so no writing handler lacks a capability check. Open `cca watch`, `cca events --follow` and `cca audit --follow` streams are re-checked every 30 s and end (with the reason, exit 1) when the user is deleted, the grant is revoked or narrowed, or the token expires. |
| M217 — Scale API Safety | 217 | Bug fix (M214 run 1): scale had no upper bound (100000 accepted, 436 instances created), accepted undeclared services (orphan instances) and reported success on store errors. Now `cca scale` and `cca apply` warn from 500 instances per service, and above 600 a `cluster.admin` must approve by repeating the exact count (`--approve-above-limit`, or typing it again on a terminal); approvals are audited; there is no ceiling, and the limit is documented as not a capacity promise. Scaling an undeclared service is refused (404), a store error is 500, and orphan instances left by earlier scale calls are stopped. First milestone done as an OpenSpec change (`scale-api-safety`). |
| M230 — Hierarchical Service Names Overwrite Other Services | 230 | Bug fix (M217 security audit): a service named `web/image` or `web/instances` compiles its declaration to a key of service `web`, so applying it blanks `web`'s image or count. Names that collide with another service's keys are refused at apply. |
| M231 — Faster Deploy Test Runs | 231 | Test tooling: the Deploy Testbed form gets checkboxes for the slow check groups (gate TLS, node failure, multi-port, warm zero, adversarial replay) and a replay case filter; a code push to `master` or a milestone branch starts a fast run (whoami, quick checks, only the replay cases it changed); docs-only pushes start nothing. WordPress becomes a deploy workload (manual runs; it joins push runs with M232). The run that closes a milestone is still a full run, and every run's summary says whether it was one. |
| M232 — Containers Get a tmpfs Over /run | 232 | Bug fix (found by the first WordPress deploy, M231): every container got a tmpfs mounted over `/run`, hiding what the image ships there, so images such as MariaDB (needs `/run/mysqld`) crash-looped. Containers now see the image's `/run`, as with Docker and nerdctl. WordPress joins the push-run profile. |
| M233 — Crash-Looping Containers Restart Without Back-off or Count | 233 | Bug fix (found in M232): a container that keeps exiting was restarted in place every reconcile cycle with no back-off, stayed `running`, and showed 0 restarts, because the restart count was never written and the crash-loop back-off only counted failed instances. |
| M235 — Instance Starts Without Secrets Applied Moments Later | 235 | Bug fix (found by the first WordPress push run, M232): an apply wrote its facts one at a time, so an agent could start an instance before its service's secrets were written; the config hash was then taken after the start, from a store that already had the secrets, so the instance was never restarted and ran without them. |
| M236 — Connection Changes Do Not Reach Running Instances | 236 | Bug fix (found in the M235 security audit): connection facts were not part of the agent's config hash, so a connection added or changed after an instance started never reached it. |
| M234 — A Restart Deletes the Previous Container Log | 234 | Bug fix (found in M232): restarting an exited container deleted its log directory, so `cca logs` never showed why it exited. The previous run's log now survives a restart. |
| M238 — Instant Exit Bypasses the Crash-Loop Back-off | 238 | Bug fix (found in the M233 review): a container that exits at once, or whose process cannot start (missing or non-executable entrypoint), is now restarted in place with back-off and shown as `crash-loop-backoff` with a readable reason, instead of being marked failed and replaced over and over; only infrastructure start failures (image, network) still mark an instance failed. `cca status` and the deploy health check count crash-looping instances. Log reads validate instance IDs (closes code-scanning alerts #14 and #28). Known gap until M241: a rollout whose new image crash-loops stalls without rolling back. |
| M242 — Names the DSL Accepts Are Refused Elsewhere | 242 | Bug fix (found in the M238 reviews): names the configuration language accepts for services and jobs (dots, colons, underscores, uppercase) produced instance IDs that secret delivery and the container runtime refused; one naming rule is now enforced when a configuration is applied. |
| M244 — Apply Never Removes Fields Deleted From a Configuration | 244 | Bug fix (found in M241): applying a configuration only added or changed facts, so a field removed from it (a port, env var, probe, resource or update setting) stayed in effect and `cca diff` never showed a deletion. Apply now replaces each declared service's configuration, and diff lists what will be removed. |
| M245 — A Full Per-Node Service Reads as a Capacity Shortage | 245 | Bug fix (found in M241): when every matching node already ran a per-node service, the scheduler reported `insufficient_capacity`, so the cluster-scale controller asked for a node and rollout reasons named a capacity stall that did not exist. This case now has its own reason, which cluster scaling ignores. |
| M246 — A Stop Request Frees Node Resources Before the Container Is Gone | 246 | Bug fix (accepted trade-off of M241): the scheduler released a stopping instance's CPU and memory as soon as it was marked stopped, so other work could be placed on the node while the old container still ran its stop hook and grace period. Resources are now released only when the agent has seen the container gone. |
| M247 — Drain Ignores the Budget of Per-Node Services | 247 | Bug fix (found in M241): a drain read the configured count, which is 0 for per-node services, so their `max_unavailable` never limited a drain. |
| M243 — Scheduler Ignores Resource Requests | 243 | Bug fix (found in the M241 testbed check): resource requests written with units (`500m`, `64Gi`) were read by the scheduler as 0, so placement never checked node capacity, nodes were overcommitted and a capacity shortage was never reported. Requests are now parsed with one shared rule (Kubernetes notation; a value finer than 1m or 1 byte is rounded up), and a value that cannot be parsed is refused at apply and by `cca lint`; a stored unreadable value blocks only new placements (`invalid_resource_request`). An instance no node can fit stays unplaced with `insufficient_capacity` (shown in rollout reasons and `cca status`), and preemption stops a lower-priority instance only when that alone makes room. The scheduler no longer rewrites unchanged unplaced facts in a loop. **BREAKING:** a bare CPU number now means cores and a bare memory number means bytes, for `resources` requests and limits and for `scale vertical` bounds (before, the scheduler read them as millicores and MiB); re-apply such configurations with units (`500m`, `512Mi`). `cca apply` warns about a bare CPU value of 64 or more. Vertical scaling now works (its bounds were read as 0), so configurations that declare it get resized. Recommendations stored without a unit are migrated when a server becomes leader. Known limits: CPU and memory limits are stored but not applied by the runtimes (M254); `cca server` does not yet turn a shortage into a node request (M260); resource changes restart instances outside the rollout (M239). |
| M248 — A Host Set Up With `cca init` Never Delivers Secrets | 248 | Bug fix (found testing the install docs on a fresh Debian 13 host, 2026-11-19): the agent unit that `cca init`'s `setup.sh` writes had no `--api-server`, so secret delivery stayed off and instances that need a secret waited forever on a single-host or first control-plane node. The generated unit now points the agent at the local server. Upgrade: on a host set up with `cca init` before M248, add `--api-server <advertise-address>:9770` to `/etc/systemd/system/cca-agent.service` (then `systemctl daemon-reload` and restart `cca-agent`), or re-run the new `cca init` and `setup.sh`. |
| M249 — `cca login --token` Cannot Reach a TLS Server | 249 | Bug fix (found testing the install docs, 2026-11-19): `cca login --token` checked the token with an HTTP client that did not trust the cluster CA, so it always failed against a TLS server, and the error was hidden behind "is the server running?". Login now trusts the cluster CA like the other commands and shows the real connection error. |
| M250 — Subcommands Read `--help` as an Argument | 250 | Bug fix (found testing the install docs, 2026-11-19): `cca user create --help`, `cca user token --help` and `cca login --help` treated `--help` as a user name or server address and sent it to the API. Every subcommand now prints its usage for `--help` and refuses unknown flags. |
| M252 — Short Image Names Do Not Pull | 252 | Bug fix (found testing the install docs, 2026-11-19): the containerd runtime passed image names as written, so a Docker Hub short name such as `nginx:1.28` or `redis:7-alpine` failed to pull (`parse "dummy://nginx:1.28": invalid port`). Names are now normalized as Docker and Kubernetes do (`nginx:1.28` → `docker.io/library/nginx:1.28`). |
| M253 — The Lima Demo Never Delivers Secrets | 253 | Bug fix (found in the M248 review, 2026-11-20): the Lima demo built its own certificates and units, so its agent had no API address and its certificate named another node than the agent, and instances that need a secret waited forever. The Lima playbook now sets the VM up with `cca init` and `setup.sh`, like a real host. |
| M254 — Declared Limits Are Never Applied | 254 | Bug fix (found in the M243 review, 2026-11-23): `cpu_limit` and `memory_limit` were validated and stored but never applied; the agent used the request as the container's limit, so a declared limit only changed the QoS class. The agent now applies a declared limit, and the request where none is declared. |
| M256 — Zone-Spread Placement Picks the Wrong Node | 256 | Bug fix (found in the data-structures review, 2026-11-23): with zone spread, the scheduler took the first node of an allowed zone in the heap's internal order instead of the least-loaded one, and when the allowed zones were full it placed the instance in a zone already over its skew. It now picks the least-loaded node in the allowed zones and otherwise leaves the instance unplaced. |
| M257 — Vertical Autoscaler Percentile Counts Reconciles, Not Time | 257 | Bug fix (found in the data-structures review, 2026-11-23): the vertical autoscaler added a metric sample on every reconcile, so its 95th percentile followed how busy the cluster was rather than usage over time, and its window grew with the reconcile rate. A sample is now added only when the metric changes. Controller ordering is also made fully deterministic. |
| M258 — Placement Ignores Priority Order | 258 | Bug fix (found in the M243 review, 2026-11-23): the scheduler placed services in name order, so after a preemption the stopped instance's replacement could take the freed room before the higher-priority instance it was stopped for, which then preempted again. Placement now goes by priority, and preemption for a group checks the group's combined request. |
| M260 — `cca server` Never Runs Cluster Autoscaling | 260 | Bug fix (found in the M243 testbed run, 2026-11-23): the cluster-autoscale controller ran only in simulations, so on a real server a capacity shortage never asked for a node. `cca server` now runs it when an infrastructure provider is configured, and says so when none is. |
| M261 — Error Status and Unplaced Reason Shown Wrongly | 261 | Bug fix (found in the M243 testbed run, 2026-11-23): an apply refused for a schema error answered HTTP 403 (forbidden) instead of a bad-request status, and `cca status`, `cca describe service` and `cca get instances` showed no reason for instances the scheduler could not place. Schema errors now answer 400 or 422, and the unplaced reason (for example `insufficient_capacity`) is shown. |
| M262 — Unplaced-Demand Facts Outlive Their Instance | 262 | Bug fix (found in the M243 review, 2026-11-23): the scheduler deleted an instance's unplaced reason and requirements only when it was placed, so a stopped or removed unplaced instance left them behind for good, and cluster scaling would have counted them as demand. They are now deleted as soon as the instance is no longer waiting for a placement, cluster scaling counts only instances that still wait, and the scheduler's own bookkeeping writes are capped per cycle so they never crowd out placements. Leftovers from earlier versions are removed on the first cycle after the upgrade. |
| M263 — A Service Without `instances` Gets Zero Silently | 263 | Bug fix (found testing v1.95.0-beta on a single host, 2026-11-23): a service declared without `instances` got 0 instances and never started, with no warning. An omitted `instances` now means 1, as in Kubernetes and Nomad; `instances 0` still means 0. **BREAKING** for configurations that relied on the omission meaning 0. |
| M264 — Install Docs: Upgrade Step and One Path | 264 | Docs (found testing v1.95.0-beta on a single host, 2026-11-23): the installation page had no upgrade step (a new binary does nothing until the services restart) and put the by-hand setup after three alternatives. It now follows one path from a fresh host to workers, the CLI and upgrades, tested on fresh VMs, and `install.sh` says when running services need a restart. |
| M265 — Controllers Read Watched Prefixes at Different Revisions | 265 | Bug fix (found in the M262 testbed check, 2026-11-23): a controller read each watched prefix at a different store revision, so one reconcile could see a state that never existed (seen: the scheduler wrote unplaced facts for an instance GC had just removed). All prefixes of a reconcile are now read at one revision. |
| M266 — Agents Rewrite Unchanged Instance State Every Second | 266 | Bug fix (found in the M262 testbed check, 2026-11-23): every agent rewrote each running instance's unchanged state once per second, an etcd write per instance per second that woke every controller watching instances. The agent now writes only a changed state, and the test store behaves like etcd for unchanged writes in transactions, so such loops fail unit tests. |
| M267 — Rebalancing Moves Instances Onto Nodes They Don't Fit | 267 | Bug fix (found in a full deploy run, 2026-11-23): the scheduler's rebalancing chose a target node by instance count alone, so it moved instances onto nodes without room for their CPU or memory; placement then put the replacement back, in an endless loop. A rebalance move now needs the same fit as a placement, a moved instance is never left looking running on its old node, and every agent write of an instance's facts is guarded by its placement and proven by a fault-injection test that fails every write in turn. Also in this release: M275, `types/keys.go` split into one file per subject (no behaviour change). |
| M280 — Every Cluster-CA Certificate Is an etcd Root Client | 280 | Security fix (found in the M279 security audit, 2026-11-24): gate certificates were issued by the cluster CA with client authentication, and etcd and the API trusted every certificate from that CA, so a gate key was enough to read and write the whole fact store, and a gate named `ccattler-server` was cluster-admin. Gate certificates are now server-only in every cluster. New clusters made by `cca init` have three CAs (`cluster-identity-ca.pem`, `etcd-access-ca.pem`, `gate-https-ca.pem`) and one certificate per process, with self-explanatory file names and a description line in each file; etcd trusts only its own CA, and `cca join` gives each node its own etcd client certificate. Clients of TLS gates now trust `gate-https-ca.pem`. Clusters from earlier releases keep their files, `cca server` warns at every start that they share one CA, and gate certificates issued before the upgrade stay valid as client certificates for up to 90 days; re-initializing with `cca init` separates the CAs. Until M181 every accepted etcd client certificate still has full etcd access, and firewalling etcd's peer port 2380 is the operator's job (see the new port table in the installation guide). User tokens from `cca user token` do not yet survive a server restart (M283). |
| M283 — API Tokens Survive Restarts and Work on Every Replica | 283 | Security bug fix (found in the M280 rework, 2026-11-25): the API token signing key was created in memory at every server start, so every `cca user token` token died at a restart and worked only on the HA replica that minted it. The key now lives sealed in the keyring in etcd and is shared by every replica; it fails closed when lost; keys rotate by key ID, and tokens have a maximum lifetime (`cca server --max-user-token-ttl`, default 24h). The cluster's token issuer URL is stored at the first start (`--token-issuer-url`, else the first replica's listen address). Tokens issued before this release must be re-created once. Also in this release: M287, the deploy check T19 judges a TLS refusal by the peer certificate alert (`openssl s_client`, server verified) instead of curl's exit code, so timing no longer decides it; and CI: code pushes run the fast E2E check on testbed-100.77, while the Deploy Testbed runs only by hand. |
| M287 — T19 Judges a TLS Refusal by curl's Exit Code | 287 | Test bug fix (found 2026-11-27, run 45995761994): the deploy check T19 failed when etcd's TLS refusal reached curl during send (exit 55) instead of receive (exit 56). T19 now recognizes the refusal by the TLS alert itself, so timing no longer decides the result. |
| M284 — Concurrent First Start Can Refuse a Complete Keyring | 284 | Bug fix (found in M280 rework 3, 2026-11-25): when two control-plane replicas started for the first time at once, one could read the store between the other's keyring bootstrap and its own check, and refuse to start with a misleading "restore from backup" error. A replica now decides from one final scan of the keyring area, after the envelope areas, so it loads a keyring another replica has just created; a truly damaged keyring is still refused. |
| M285 — The Rollout Determinism Test Reads the Wall Clock | 285 | Test bug fix (found in M280 rework 4, 2026-11-25): the determinism test left the rollout and warm-zero controllers on the real clock, so it could fail when two reconciles straddled a second. Both clocks are now frozen at one shared test time, and a guard test fails if any case leaves a controller's clock on the real clock. Test-only; no production code changed. |
| M286 — setup.sh Stops Editing the Host Firewall | 286 | Bug fix (found after M280, 2026-11-26): `setup.sh` from `cca init` changed firewalld and ufw itself and missed 15353/udp, so worker DNS failed on multi-node clusters with a host firewall. It now changes nothing and prints the exact commands for every port the cluster needs, from the same port table as the guide (kubeadm model: firewalling is the operator's job). |
| M281 — The Testbed Load Balancer Forwards to Gates | 281 | Testbed: HAProxy replaces Caddy on the testbed host and forwards TCP 80/443 unchanged to the gate nodes, as a cloud network load balancer would (user decision 2026-11-25), instead of reading routes, backends and overlay subnets from the API with a token. No API credential to renew and no internal network map outside the cluster. |
| M282 — The Debug Proxy Accepts an Agent Certificate of Any Usage | 282 | Bug fix (from the M280 security audit, to confirm first): the server's connection to an agent debug API verifies the agent's certificate with any usage, so on clusters from before M280 a gate certificate named like a node could pass as that agent. |
| M278 — A Moved Instance Keeps the Source's IP When Its Own IP Is Unknown | 278 | Bug fix (found in the M267 round-9 review, 2026-11-24): when an instance's IP could not be resolved, its state was published without an IP and the old value stayed, so after a move the target could show `running` with the source's IP and traffic went there. A serving state is now never published next to another node's IP. |
| M279 — RHEL-Family Install Works | 279 | Bug fix (found 2026-11-24 following the guide on Rocky Linux 9.8): **security:** install.sh left `/usr/local/bin/cca` owned by the installing user in every earlier release, while systemd and `sudo cca` run it as root; it now installs it root:root 0755 (existing hosts: `sudo chown root:root /usr/local/bin/cca`). install.sh now only installs the binary, like kind and Homebrew: it checks the release checksum, installs `cca` root-owned, and on RHEL, AlmaLinux and Rocky restores its SELinux label; cluster prerequisites are in the guide. setup.sh writes and enables its own etcd unit when no package provides one, names real etcd sources, and resets the base unit's `EnvironmentFile`. New `cca init --etcd-client-cidr <cidr>` (repeatable or comma-separated; a network covering every address is refused): setup.sh opens the etcd client port 2379/tcp in firewalld or ufw only to those networks; without it the port stays closed and setup.sh prints the commands that open it. The agent finds distribution CNI plugins; the installation guide covers RHEL, AlmaLinux and Rocky 9 and 10 (containerd from Docker's repository, checksum-pinned etcd). |
| M276 — Security and Trust Proven by Evidence | 276 | Security and trust (requested 2026-11-24; M277 merged in): a user can check that CCattler is not malware without trusting the project: reproducible, signed releases with provenance and an SBOM verified by install.sh, no outbound connection except configured ones (egress check, air-gapped install), a documented host footprint with an install-then-uninstall test, hardened units, OpenSSF Scorecard and an "Is CCattler safe to try?" page. Then every threat in the threat model maps to a control and every control to a named test or deploy check. An exhaustive route × capability authorization matrix, fuzzing of untrusted input, govulncheck and gosec in CI, adversarial deploy checks (no plaintext secrets, no admin certificate from a join token, no workload access to the debug API), a hardening benchmark checked by `cca security-check` (like kube-bench), a public security model, a disclosure process (SECURITY.md, private reporting, advisories), then a published external audit. |
| M268 — Docs State What Is Done | 268 | Docs (three external reviews, 2026-11-23, read open milestones and planned security features as done): the milestone table gets a Status column (open, in progress, released with its version, set by `release.sh`), and the security model and threat model mark each control as implemented, tested, partly implemented, planned or accepted risk. |
| M269 — Reconciliation Consistency Contract | 269 | Design and tests (external review, 2026-11-23): what a controller may assume when it reconciles and what the runner guarantees when it commits (one snapshot, read-set and absence guards, no unchanged writes, bounded output, fencing, recovery after compaction), each guarantee with a named test. Draft: `design/plans/reconciliation-consistency-contract.md`. |
| M270 — Real-Etcd Test Tier | 270 | Tests (external reviews, 2026-11-23): transactions, watch ordering with concurrent writers, compaction, leases, compare-and-swap conflicts, restarts and several controllers together are tested against a real etcd in CI, not only the in-memory store. |
| M271 — Control-Plane Outage Behaviour | 271 | Tests and fixes (external review, 2026-11-23): with etcd or the control plane unavailable for 30 s and for 10 minutes, running containers keep running, the data plane keeps serving, agents do not stop workloads, and the cluster converges afterwards; each behaviour proven on the deploy cluster. |
| M272 — Scale Benchmark With a Write Budget | 272 | Performance (external reviews, 2026-11-23): a repeatable benchmark at 100, 1,000 and 10,000 instances measures etcd writes and watch events per second, reconcile latency, scheduling throughput and control-plane memory, against a written write budget; results published per release. |
| M273 — Zero-Gap Instance Moves | 273 | Feature (user decision on M267, 2026-11-23): a rebalance move starts a new instance (new ID) on the target, waits until it runs, then stops the old one, like a rollout, so even a single-instance service keeps serving during a move. |
| M274 — Process Gates Enforced | 274 | Process (2026-11-23): rules that were only instructions are now checked: OpenSpec changes and specs are validated in CI, a malformed `openspec/config.yaml` fails CI instead of silently dropping rules, and `release.sh` refuses a release whose tasks are not all ticked or whose recorded closing runs are not passing full Deploy Testbed runs. |
| M241 — Rollout Correctness | 241 | Bug fix (found in the M238 review): a rollout whose new image crash-loops rolls back again, counting only this rollout's instances on the new image; a node loss no longer counts as an application failure; crash-looping old instances are replaced first; a rollback reverts to the image right before the rollout, not an older one. Each instance records its image, and the agent replaces a container that runs another image, so stateful and per-node rollouts really change the running container (a re-created instance starts at once, without the old image's back-off or restart count). A new instance counts once it stays healthy for `min_healthy_time` (default 10s); a rollout without progress for `progress_deadline` (default 10m) rolls back, and a waiting rollout always says why (`cca describe service`); stalled and rolled-back services show in `cca status` and the deploy health check. Pacing follows Kubernetes: `max_unavailable`/`max_extra` default to 25%/25% for stateless, 1/0 for stateful and per-node services, a disruption budget caps them, and surge is only added while old instances remain. Per-node rollouts no longer deadlock: a stopped or controller-stopped instance no longer holds its node's slot or requests, and the agent never overwrites a stop with a stale state. Applying a rolled-back image warns. Known limits: a stop request releases node resources before the container is gone (M246); capacity stalls need M243. |
| M240 — Log Reads Load Whole Files Into Memory | 240 | Bug fix (found in the M238 security audit): reading container logs loaded the whole file into memory and containerd logs had no size limit, so large logs could exhaust the agent's memory. Logs are now read from the end in bounded blocks and capped in size. |
| M239 — Config Changes Roll Out Progressively | 239 | A change to a service's configuration (env vars, config files, secrets, connections, and CPU or memory resources) rolls out to its instances a few at a time within the service's `maxUnavailable`, like an image update, instead of restarting every replica at once. A rollback restores the whole previous configuration, not only the image. |
| M237 — Instance Keeps Its IP Across In-Place Restarts | 237 | An instance restarted in place (crash loop, config change) keeps its network namespace and IP, as with Kubernetes' pod sandbox; only removing the instance releases them. |
| M218 — CLI Remote Correctness | 218 | Bug fix (M214 run 1): remote `cca apply` silently simulates instead of applying; `whoami` ignores contexts; `get secrets` vs `secret list`; local-only commands fail with raw etcd errors. |
| M219 — CLI/API Authorization Alignment | 219 | CLI and API share one authorization model: `cca apply`/`diff`/`status`/`token` go only through the API (`--simulate` for local), legacy `/status` removed, `/api/node/join-token` (cluster.admin, audited), credentials never over plain HTTP to another host, `cca run` memory-only, apply checks the capability of every fact it deletes, diff hides unreadable state. Also in this release: M216 (user delete revokes access; `/api/gc` needs cluster.admin), M222 (container bridge drops a stale subnet address after redeploy), HA fixes (cca-server survives an etcd restart, agent unit keeps `Restart=`), M214 adversarial replay in CI, M220 AWS emulator tests, M221 key provider naming, otel 1.47 / x/crypto 0.59. Still open: M216 SSE streams after user delete, M220 CI job, M221 review. |
| M225 — Per-Principal Stream Cap | 225 | Found by the M216 stream review: watch, events and audit-follow share one cap of 1000 streams, so one `workload.read` user can lock everyone else out of streaming. 32 open streams per principal per API server (429), `cca streams` shows who holds them. |
| M226 — Rate Limiter Trusts Any `X-Forwarded-For` | 226 | Bug fix (M225 design review): the per-IP rate limiter takes `X-Forwarded-For` from any client, so a new made-up address per request bypasses it. The limiter now uses only the connection address, as Consul does. |
| M227 — Daemons Ignore Unknown Flags | 227 | Bug fix (M221 review): `cca server` silently ignores unknown flags and flags without a value, so a mistyped or removed security flag leaves the server running without that setting. `cca server`, `cca agent`, `cca init` and `cca join` now stop with an error on an unknown flag, a flag without its value or a stray argument, and `--help` lists every flag. The `cca init` setup script passed one such ignored flag (`--etcd-endpoints`); fixed. |
| M228 — OIDC Issuer Without Client ID Skips the Audience Check | 228 | Bug fix (M227 security audit): `cca server --oidc-issuer` without `--oidc-client-id` accepted tokens the provider issued for other applications. The server now refuses to start unless both flags are given. |
| M229 — Specs Baseline | 229 | Behaviour described in `design/` moves into OpenSpec specs, one capability per change (`baseline-<capability>`): authorization and authentication first, then secrets, scheduling and placement, networking, storage, the DSL. Each requirement names the test that proves it; missing tests become tasks. Architecture stays in `design/`, history (investigations, plans, milestone notes) is not transferred; transferred text in `design/` becomes a link. Done when every capability has a main spec in `openspec/specs/`. |
| M191 — Multi-Port Service VIPs | 191 | Found during M170: `NetworkController` gives each service one VIP port (`servicePorts[svc][0]`), so `expose 8081` on a second port never reaches the data plane, although M124 claimed per-port VIPs. One VIP per service with every exposed port: `network/vip/service/{name}/port/{port}` (legacy single `port` key migrated), `ServiceVIPConfig.Ports`, nftables/iptables/eBPF dispatch per port, `/api/status` networking entry per port, cloud LB per-port config. E2E: whoami-multiport answers on 8081 through the VIP from every node (hard failure, not a warning). Design in `design/networking.md` first. Depends: M183 (eBPF data plane). |
| M211 — Workload Identity & Safe Instance Creation | 211 | Bug fix: jobs and stateful services share instance IDs `{name}-{n}`, controller puts overwrite existing instances, and an instance's workload is a bare name string. Typed owner reference, create-only instance creation, cross-kind name uniqueness at apply. |
| M212 — Jobs Run on Real Agents | 212 | Bug fix: agents read the image only from `desired/service/{name}/image`, so job instances run only with a same-named service's image. Agents resolve job instances from `desired/job/…`. |
| M213 — VIP Pool Allocation | 213 | Bug fix: VIP allocation takes highest octet + 1 with no bound or reuse; after 254 allocations it emits `.255`, then invalid addresses. Lowest free address in `--vip-cidr`, explicit exhaustion. |
| M179 — Tenant-Scoped Secrets | 179 | Secrets belong to a tenant (`secrets/tenant/{t}/…`, `secrets/cluster/…`, reserved `default`); `cca secret set --tenant/--cluster`, `share`/`unshare`; apply authorized at the owning tenant's scope; connections and gates get a tenant; delivery re-checks shares and every container start fetches. Existing secrets keep working for their existing grants. Upgrade: every replica and agent before the first scoped write. Depends: M177. |
| M209 — Secret Name Migration | 209 | `cca secret migrate-names --plan` / `--apply`: a controller re-encrypts legacy `secrets/{name}` keys under tenant or cluster names, rewrites grants and creates shares, without restarting instances. Split from M179 on 2026-11-12; scheduled right after it. Depends: M179. |
| M180 — HA Correctness | 180 | Leader election on an etcd lease instead of wall-clock timestamps, and the leader key revision is checked in every controller transaction. Multi-prefix scans read at one revision. Persisted JWT signing keyring shared by replicas, with a token-use claim. Before M184. |
| M181 — Store Access Isolation | 181 | Agents can no longer read or write every etcd key. Near term: etcd roles mapped from certificate CN, or a separate etcd client CA for the control plane only. Target: agents go through an API gateway. Short-lived node certificates with rotation and revocation. Design doc first. |
| M182 — Security Defense in Depth | 182 | Volume host paths checked against the storage root. Secret API bound to the container bridge with a source-IP check. Process runtime refused outside dev mode. nftables ruleset input validated. Scan pagination. A CI check that every controller constructor and API setter has a production caller. |
| M183 — eBPF Data Plane Correctness | 183 | Correctness half of the original M151 (see checklist): tc SNAT conntrack fix validated over 10+ CI runs, egress SNAT verified, agent-restart BPF pin race fixed, TCP e2e tests for every packet-flow-matrix row. eBPF policy and nftables removal moved to M197. Depends: M128–M134. |
| M184 — HA Control Plane Validation | 184 | First end-to-end HA validation on vmherd (see checklist): 3-node etcd quorum, leader-elected cca-server (`controllers/leader.go`, `ha_runner.go` already exist), control plane failover <30s, etcd member failure, recovery. Absorbs the former Control Plane HA milestone: also adds `cca server --join <existing>` if validation shows it is needed. Depends: M180. |
| M185 — Etcd Backup & Restore | 185 | `cca backup create/restore`. Scheduled automatic backups. Retention policy. Point-in-time restore. |
| **Tier 1 — High value for effort** | | |
| M251 — Host Preflight Checks | 251 | `cca preflight` checks a host before setup and lists every problem at once with its fix, like `kubeadm init phase preflight`: root or sudo, container runtime running, CNI plugins, etcd (control plane), nft or iptables, `br_netfilter` and IP forwarding, free ports (9770, 2379, 15353, 4789/udp), RAM and CPU minimums. `cca init` and `setup.sh` run it first. Found testing the install docs on a fresh Debian 13 host (2026-11-19), where each missing piece surfaced only when a later step failed. |
| M259 — Code Rules Checked in CI | 259 | The project's code rules (80-line functions, no magic numbers, no duplication, doc comments, complexity) are now checked by linters in CI for new and changed code, and a test enforces the package layers. Before, only code review checked them, though the docs said CI did. A "how to add a controller" guide with an example controller and a repeatable comprehension check help new contributors. |
| M275 — Fact Key Constructors Split by Subject | 275 | Refactor (requested 2026-11-24): the 2,634-line `types/keys.go` is split into one file per subject (services, scaling, rollout, placement, instances, nodes, network, volumes, routes, jobs, tenants, cloud, auth, secrets). `keys.go` keeps the layer prefixes and a map of the files. No key path or exported name changes. |
| M255 — Image Signature Verification | 255 | Images can be required to carry a valid cosign/sigstore signature, by policy per registry or repository, like CRI-O's `policy.json` and Kubernetes' admission policy controllers. A public key works air-gapped. Under `enforce`, an unsigned or wrongly signed image is refused with its reason, and a verified image runs by digest. |
| M186 — Debug & Explain CLI | 186 | Existing: `cca describe` (service/node/instance/gate), `cca diff`, `cca events`. Remaining: `cca debug <service>` (one-shot health report: instances, probes, recent events, placement failures) and `cca explain <service>` (scheduler placement reasoning per node). |
| M187 — Network Policy Egress Rules | 187 | `network_policy "name" { egress { to_cidr "10.0.0.0/8" port 443 } }`. nftables output chain. Default-deny egress when policy applies. DNS-based egress (`to_fqdn`). Depends: M168. |
| M188 — Prometheus Metrics Gaps | 188 | Existing: `/metrics` in Prometheus format (`metrics/metrics.go`) with API, reconciliation (duration, changes, conflicts), activation, and node/service/instance gauges. Remaining: per-controller labels on reconciliation metrics, autoscaler decision metrics, instance counts by state, scrape config docs. |
| M189 — Quota CLI | 189 | Existing: tenant `quota {}` DSL and `QuotaAdmission` (`tenant/quota.go`) blocking instance/volume admission, usage facts. Remaining: `cca quota list` / `cca quota describe <tenant>` showing limits vs usage. |
| M190 — Persistent Volume Gaps | 190 | Existing: `volume` DSL (size, persistent, type, replicas), service volume mounts, per-ordinal stateful volumes (`controllers/stateful_volume.go`), LocalPath/NFS providers (M164). Remaining: scheduler volume locality (place instances on nodes holding their local volume), size enforcement/quota on local provisioner. Found 2026-11-06 (deploy runs 42254717859, 42263460802): the StorageController wrote `observed/volume/{name}/type` only when it created a volume, and `cca apply` writes facts one by one, so `pgdata` was created before its `type local` arrived and the agent used NFS; two Postgres instances shared one NFS data directory and corrupted it. Fixed: a missing observed type is now recorded from the desired type, and the agent falls back to the desired type until then. Still open: A desired/observed type mismatch must put the volume in an error state with the reason (data is not migrated), visible in `cca get volumes`. |
| **Tier 2 — Substantial features** | | |
| M192 — Service Mesh via Groups | 192 | `mesh { mtls "strict" }` — compiler auto-adds proxy to service group. Proxy uses existing SPIFFE identity. Traffic metrics as derived facts. Uses group network sharing, not sidecar injection. Depends: M169. |
| M193 — DSL Admission Policy Rules | 193 | `policy "no-latest" { on apply match { service where image =~ ":latest$" } deny "not allowed" }`. Mutating policies. Compiled into PolicyGate — no webhooks. Escape hatch: `validate_url` for external validation. |
| M194 — Volume Snapshots | 194 | `cca volume snapshot create <service>`. Filesystem copy for local provisioner. Restore to new volume. Retention policy (count/age). Depends: M190. |
| M195 — Distributed Tracing | 195 | OpenTelemetry trace propagation through controllers. OTLP export. Trace correlation: API request → controller → agent. `cca trace <request-id>`. Depends: M188. |
| M196 — DSL Templates & Imports | 196 | `template "web-app" (image, port) { ... }`. `import "lib/common.cca"`. Pure substitution. Standard library at `stdlib/`. Reconsider first: Go templates + `.ccv` values already cover parameterization. |
| M197 — eBPF Policy & nftables Elimination | 197 | Second half of the original M151 checklist: tc ingress policy program on cca0 from `derived/network/rule/` facts, default-deny, then remove nftables VIP/masquerade chains under `--dataplane ebpf`; test on bare-metal, Vagrant, Lima; document kernel requirements. Depends: M183. |
| M206 — Apply Ownership & Prune | 206 | Foundation for GitOps, useful without Git: every resource in desired state has one owner (`cli` for `cca apply`, later a Git source), recorded per resource. `cca apply <dir>` of the same owner deletes resources removed from the files (today only gates are pruned, M170). Applying a resource owned by someone else is refused. Each resource's facts commit atomically; application is resumable and idempotent. `cca diff` shows removals and ownership conflicts in CCattler terms. Proposal: `design/chats/chat-03nov.md` (stage 2). |
| M207 — Git Configuration Sources | 207 | `cca source add/list/status/diff/sync/pause/resume/remove`. A source = repository, revision, path, values files, sync mode, prune flag. Polls (webhook later), pins the branch to a commit SHA, fetches only the path, renders `.ccv` values, compiles and validates before writing; a failed fetch or compile keeps the last good desired state and never prunes. Applies through M206 ownership as the source's own service identity, scoped by grants (M173). Source status (Synced/OutOfSync/Applying/Failed, fetched vs applied revision) kept separate from workload health. Runs under controller leadership. Credentials as CCattler secrets (M174). Depends: M206, M173, M174. |
| M208 — Cloud-Backed Cluster Autoscaling | 208 | Found in the 2026-11-03 external review: `ClusterAutoscaleController` exists but is wired only into `cca apply`/`cca run`, always with `infra.NewSimulatorInfraProvider`, and not into `cca server`. The real AWS/GCP/Azure adapters in `cloud/` implement `CloudProvider` (`CreateInstance`, `ListInstances`, ...), not the autoscaler's `infra.InfrastructureProvider` (`RequestNodeWithRequirements`, `RemoveNode`, `NodeCount`). Scope: adapter from `CloudProvider` to `InfrastructureProvider` (idempotent by request ID, instance template with join token and labels), wiring under controller leadership in `cca server` when `--cloud-provider` is set, scale-down only through drain, min/max node limits and cost guard, provider error and quota handling, simulator kept for tests. E2E against one real provider account. Depends: M171 (join token per node), M180 (leader fencing). |
| **Tier 3 — Later / optional** | | |
| M198 — Multi-Cluster Service Discovery | 198 | `cca cluster register <remote>` links clusters. Services visible as `<svc>.<cluster>.svc.ccattler.global`. Cross-cluster health checking. Depends: M168, M154. |
| M199 — Storage Plugin Interface | 199 | CSI-compatible plugin model. Driver registration and capability discovery. External provisioners (NFS, cloud block). Attach/detach lifecycle. Depends: M190. |
| M200 — Custom Fact Types with Schema Validation | 200 | Schema at `meta/fact-type/{name}`. PolicyGate validates writes to `custom/{type}/`. `cca get <type>` auto-discovers. `cca describe fact-type`. No API group versioning — facts with optional schema. |
| M201 — Controller SDK gRPC Transport | 201 | gRPC streaming for out-of-process controllers. `cca controller register --name X --address host:port`. Health check + auto-deregister. Builds on existing CustomController interface (M81). |
| M202 — Controller Scaffolding CLI | 202 | `cca controller init <name>` scaffolds Go/Python project with gRPC client, reconciler stub, test harness. Working example included. Not an operator lifecycle manager. Depends: M201. |
| M203 — Cluster Upgrade Controller | 203 | `cca upgrade plan/apply`. Rolling control-plane + agent upgrade. Drain → upgrade → re-enable node. Rollback on failure. Depends: M184, M185. |
| M204 — Conformance Test Suite | 204 | 100+ e2e test cases across all phases. `cca conformance run`. Test matrix: single/multi-node, HA, multi-tenant. Depends: all previous. Prefer growing it with each milestone over one big phase at the end. |
| M205 — Airflow Triggerer & Observability | 205 | Placeholder: triggerer service, StatsD exporter, log groomer |
| **Future (unscheduled)** | | |
| *(future)* OpenSpec Adoption (pilot) | — | Adopt OpenSpec 1.16.0 (pinned) for new capabilities, GitOps first; existing docs not migrated. Checklist under "OpenSpec pilot" above. Decision and config: `design/chats/chat-03nov-1.md`, `design/chats/chat-03nov-2.md`. Before M206. |
| *(future)* Agent Stop & Restart Traffic Continuity | — | Found in the M170 deploy runs. (1) A deliberate agent stop (`systemctl stop`, upgrade) stops its containers but leaves their endpoints until the 30s heartbeat staleness threshold, so VIP requests reach dead backends for ~30s; the agent should withdraw its endpoints (observed instance state) before exiting, as `cca node drain` would. A crash keeps the Flow 13 fast path. (2) On restart the agent starts instances before re-creating `cca-vxlan0`, leaving cross-node traffic from that node broken for ~7s; reconcile the overlay and data plane before the first instance start. Flow 13 update and integration tests. |
| *(future)* Production GitOps | — | Stage 3 of the GitOps proposal (`design/chats/chat-03nov.md`): signed commit verification, webhook-triggered fetches (a webhook only triggers a fetch, never carries config), approval policies, pull request previews (`cca source diff` against a branch), rollback by repinning a revision, declarative source definitions. Depends: M207. |
| *(future)* API TLS Rate Limiting | — | Rate-limit failed TLS handshakes per source IP on the `cca server` API listener. After N failed handshakes from the same IP within a sliding window (e.g. 10 failures in 60s), temporarily block that IP for a cooldown period. Prevents a misconfigured client (wrong certs, broken TLS) from flooding the server with handshake errors, which starves goroutines and causes etcd operation timeouts — leading to leadership loss and controller stall. Implementation: wrap `tls.Listener` with a rate-limiting accept loop that tracks per-IP failure counts. Log blocked IPs at WARN level. No configuration needed beyond sensible defaults. Discovered during M130 validation when a caddy-sync daemon with wrong certificates caused leadership loss on the deploy cluster. |
| *(future)* Gate Traffic Splitting | — | Weighted backend routing for `gate` blocks. DSL: `gate canary { host app.example.com; backend api-v1 weight 90; backend api-v2 weight 10 }`. Compiler emits `desired/route/{name}/backend/{service}/weight` facts. Route controller distributes backends proportionally in `derived/route/{name}/backends` (e.g. 9 v1 entries + 1 v2 entry for round-robin). Data plane round-robin naturally approximates weights. For exact splitting, BPF `numgen` mod N with weighted slot assignment. Inspired by Kubernetes Gateway API HTTPRoute `backendRefs[].weight`. Enables canary deployments and A/B testing without a separate proxy. |
| *(future)* WireGuard Node Encryption | — | Transparent encryption of all inter-node traffic using WireGuard tunnels. Agent creates `cca-wg0` WireGuard interface on startup, generates key pair, publishes public key as `observed/node/{id}/wireguard/pubkey` fact. WireGuardReconciler watches node facts, programs peer entries for every other node (`wg set cca-wg0 peer <pubkey> endpoint <ip>:51820 allowed-ips <subnet>`). VXLAN traffic routed over WireGuard by adjusting FDB entries to use `cca-wg0` as the outgoing device. DSL opt-in: `cluster { encryption wireguard }` in the cluster config. No third-party dependencies — uses standard Linux WireGuard kernel module (`ip link add cca-wg0 type wireguard`). Key rotation via periodic regeneration and fact update — peers converge within one reconciliation cycle. |
| *(future)* Gate L7 Metrics | — | Request-level observability for `gate` blocks. The agent HTTP proxy (`network/userspace_proxy.go`) already sees every L7 request via Host header routing. Add per-gate metrics: request count, latency histogram (p50/p95/p99), status code distribution, error rate. Emit as `derived/metric/gate/{name}/{metric}` facts on each proxy reconciliation cycle. `cca top gates` CLI command reads and displays metrics in real-time. `cca metric export` outputs Prometheus exposition format for external scraping. No kernel instrumentation needed — measured at the userspace proxy layer. |
| *(future)* BPF L7 Policy | — | eBPF-based L7 request filtering for HTTP traffic. tc BPF program inspects HTTP request headers (method, path) on `cca-net` bridge and enforces allow/deny rules compiled from DSL `firewall` blocks with L7 matchers: `firewall web-api { allow from backend method GET path "/api/*" }`. Compiler emits `derived/network/rule/{name}/l7/{index}` facts with method/path patterns. BPF program parses TCP payload for HTTP/1.1 request line, matches against BPF hash map of compiled rules, drops non-matching packets. Kernel 6.1+ (BPF packet parsing helpers). Complements existing L3/L4 identity-based policy with application-layer granularity. |
