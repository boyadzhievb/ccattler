# Milestones — Active & Upcoming

Open phase checklists and the upcoming milestone table. Completed phases and
milestones live in [milestones-archive.md](milestones-archive.md) (M1–M169, and the
released milestones after them, moved 2026-11-30).
When a milestone is released, move its checklist and row to the archive; a released
milestone with unticked items stays here until they are placed (M178).

## How this file is organized

- **Work order** is the only place that sets priority: the bugs-first decisions, the bug bundles and what
  comes after them. Change it only with a recorded user decision.
- **Index**: one row per open milestone, sorted by number:
  `| M<n> — <title> | <phase> | <summary> | <tier> | <status> |`. `scripts/release.sh` reads the title
  and the summary (the changelog text) from this row, so each milestone has exactly one. Tier and Status
  describe a milestone; they do not set its order.
- **Milestones**: one section per milestone, sorted by number:
  - `### M<n> — <title>`, then a line `**Tier:** … · **Status:** … · **Change:** …` (Change only while an
    OpenSpec change is open);
  - `#### Phase <n> — <title> (M<n>, <kind>)` with what was seen and wanted, and the working items as
    checkboxes (an OpenSpec change's `tasks.md` is its checklist; the phase links to it);
  - a milestone with no phase yet shows its summary and "No checklist yet."
  - A `### Group — …` note before a milestone holds what several milestones share.
- **Unscheduled work**: checklists that belong to no milestone yet.
- **Released**: move the section and the index row to milestones-archive.md (the row at the end of its table,
  in release order). A released milestone with unticked items stays until every item is placed.

## Work order

Renumbered 2026-11-03: the security review milestones were inserted as M171–M177, and the former M171–M193 became M178–M200. Renumbered 2026-11-06: M174 was split into M174–M178, and the former M175–M203 became M179–M207. Renumbered again 2026-11-06: the status bulk-read milestone was inserted as M175 (blocker), and the former M175–M207 became M176–M208. Earlier plans in `design/plans/` use older numbers.

**Order (user decision 2026-11-30): bugs first.** M286, M282, M278, M230, M265, M266, M249, M250, then M252, M253 and
the other open bugs; M264 (docs) after them; M281 (testbed) follows the bug queue. M179 stays ahead of M209. The
earlier plan to run M281 right after M280 is withdrawn. M291 goes right after M282 (user decision 2026-12-01). M292 (E2E) goes first, before M291 (user decision
2026-12-01: "fix e2e first"). **M296 goes right after M230, before M265 and M266** (user decision 2026-12-07, a
deliberate exception to the order above: a confirmed confidentiality leak, built on M230's owner resolver). M181
stays after the open bugs. **M304 and M305 go next, before bundle 3** (user decision 2026-12-10, a deliberate
exception to bugs first: shared contract suites catch mismatches between implementations before they become more
bugs). M306–M309 (one contract suite per further component) follow as separate work, scheduled by their dependencies
and test infrastructure. **M310 goes right after M305, before bundle 3** (user decision 2026-12-11). **M311 goes
right after M310** (user decision 2026-12-11). **M312 (testbed) goes after M311** (user decision 2026-12-12: "keep
M311 before M312"). **M313 goes after M249 and M250, before M306–M309** (user decision 2026-12-12), keeping the
bug-bundle order. **M314 goes after bug bundle 3 (M249, M250), before M306–M309** (user decision 2026-12-14).
**M316 goes next, before bug bundle 3** (user decision 2026-12-16: a confirmed data-loss path, its own change, not
in bundle 10). **M317 goes directly after M316** (user decision 2026-12-16: the testbed evidence that closes
milestones). **M319 goes after M317** (user decision 2026-12-16). **M320 goes right after M316** (user decision
2026-12-16, approving option A as offered: "a separate bug milestone, queued right after M316"), so M317 follows
M320. **M321 and M322 go together after M319, before bug bundle 3** (user decision 2026-12-16: a deployment security
priority, the two kept separately identifiable; the position proposed by the main session was confirmed by the user
the same day). M323, M324 and M325 were filed on 2026-12-16 (user decisions after M316's review round 1). They go
after bundle 11 until the user sets their priority (order confirmed by the user 2026-12-16); M325 is low priority,
after M323 and M324. **M326 goes right after M320** (filed 2026-12-16 by user decision: a volume bookkeeping bug next
to M320's; the position proposed by the main session was confirmed by the user the same day). **M329 goes right
after M326** (user decision 2026-12-17, after M320's review round 1: "File a separate demo/testbed bug milestone,
after M326"). **M330 goes right before M329** (user decision 2026-12-19: "file M330 before M329", a product defect
found while reproducing M329). **M335 goes immediately before M317's closing run** (user decision 2026-12-20: "M335
goes immediately before M317's closing run"; a testbed bug that M317's fix exposed). M317 stays open with only task
5.4; after M335 passes its own verification, M317's full closing Deploy Testbed run is repeated. The two stay
separate milestones. **M336 goes before M335's closing run** (user decision 2026-12-20: "File the workload bug
milestone now"). M335's closing Deploy Testbed run 50639280033 failed on the Airflow webserver's startup, and M336
fixes that workload. The sequence: fix and verify M336, then M335's full closing run, then M317's. M337 was filed the
same day as a separate testbed observability bug ("Keep the failure-log retention problem separate"); its priority is
not set yet. M338 (the scheduler offers CPU the platform needs) was filed the same day as a separate product bug
("file B as a separate product bug milestone"); its priority is not set yet. **M339 goes before M336's full
closing Deploy Testbed run** (user decision 2026-12-20: "This milestone must close before M336's full Deploy Testbed
run"): a restart of a stateful instance keeps its old container, so M336's adapted Redis recreation check would
correctly fail. The sequence becomes: M336's implementation and experiments, M339, M336's closing run (which also
closes M335), then M317's. M340 (per-ordinal volume records never deleted) was filed the same day as a separate
cleanup bug ("do not make it a prerequisite for M336 closure"); its priority is not set yet. M341 (Airflow workers
run out of memory under DAG load) was filed the same day from M336's task 2.5 measurement (user decision 2026-12-20:
"yes, file the worker memory milestone"). **M341 goes before M336's remaining worker measurements** (user decision
2026-12-20: "task 2.5 must wait until M341 is fixed and verified"); M336's independent work (budget guard, startup
configuration checks, documentation) continues meanwhile. M337 stays separate from M341. **M342 goes before the rest of
M341** (user decision 2026-12-23: "Fix it"): DNS lookups in containers stall for seconds, which distorts M341's
measurements. **M343 ships in the same change as M342** (filed 2026-12-23, user: "Plan everything in milestone or
milestones"; the bundling was proposed by the main session). M344 and M345 were filed the same day from an external
user's feedback, and M264 was extended. **Order (user decision 2026-12-23): M342 + M343, then M341 resumes immediately
after their isolated verification on cca-iso, then M344, then M264, then M345** ("immediately after M264 so the examples
can demonstrate cleanup"; its design decision stays separate from its implementation approval). **Nothing is pushed
or published** until both fixes pass their required tests, the isolated-cluster verification passes, the
security-sensitive changes are reviewed, and the release and disclosure sequence is agreed with the user; passing on
cca-iso resumes M341 but does not approve publishing (same decision). The user pushed the commits up to a2985074 later
that day. **M346 joins M342 + M343 and goes before the rest of M341** (filed 2026-12-23, user decision: "Go"). M347
(a restarted container gets no startup time) was filed the same day; its priority is not set yet.
M349 (checked source addresses for container DNS traffic) and M350 (DNS overload fills the log and the connection table)
were filed on 2026-12-24; their priorities are not set yet either.
**Order (user decision 2026-12-23): M341's 45-minute worker load, then M348's implementation and isolated deployment, then
M341 resumes.** No push or publishing until M348 passed its tests, the isolated verification and the security review, and
the disclosure sequence is agreed.

**M313 goes ahead of the closing Deploy Testbed run** of M339, M336, M335, M341 and M317 (user decision 2026-12-24: "Fix and verify
M313 first, then run the closing Deploy Testbed for the relevant milestones"): a stateful service with random instance IDs can fail
the Redis restart check by chance. This replaces its earlier place after M249 and M250. **Order: M336's option G trial on cca-iso, M313,
then the closing run.** M351 (confirmed), M352, M353, M354, M355 and M356 were filed on 2026-12-24, M357 and M358 on 2026-12-25; except for M358 and M356's naming part,
their priorities are not set yet. **M360 goes before M356 (user decision 2026-12-25):** a kept ID is useless while the agent cannot create its network again. **The closing run is blocked until M358 and M356's naming part are implemented and verified** (user decision
2026-12-25). M356's scale-down part does not block it.

**Bug bundles (user decision 2026-12-09, "do bundles"):** the 24 open bugs ship as 11 OpenSpec changes, grouped by
the code they touch, to save a full cycle (proposal, reviews, closing run, release) per small bug. This list sets
the order; the index is sorted by number. Each bundle is one change with failing tests first, at most 2 review rounds, one full Deploy
Testbed run and one release; its proposal names every milestone it closes, and the changelog lists each one. A bundle
is released with `scripts/release.sh <M1>,<M2> <tag>` (e.g. `scripts/release.sh M266,M298 v1.111.0-beta`, M303): one
changelog bullet per milestone from its own row. Open design questions stay with the user in the bundle's proposal.
1. M265 alone: one reconcile reads one revision (guarantee C1 of M269). **Released v1.110.0-beta (2026-12-09).**
2. M266 + M298: the memory store behaves like etcd (unchanged puts in transactions, replay overflow). M266's
   proposal `agent-unchanged-state-writes` is extended with M298. **Released v1.111.0-beta (2026-12-10), with M303.**
3. M249 + M250: `cca login` and `--help` (`command_login.go`, `command_user.go`).
4. M242 + M252 + M263: apply checks names, images and defaults (M263 is BREAKING).
5. M294 + M253: deployment tooling (the Ansible join token, Lima through `cca init` and `setup.sh`).
6. M244 + M288: a changed configuration takes full effect; both need the per-field list of a service's
   apply-owned and start-only fields.
7. M245 + M247 + M261 + M318: per-node services, unplaced reasons and node use shown in the CLI (open: does a
   drain evict per-node instances). M318 joined on 2026-12-16 (user decision).
8. M256 + M257 + M258: placement and autoscaling algorithms (the data-structures and M243 reviews).
9. M289 + M290 + M295: multi-node networking (open: `vxlan` as the default; whether `cca init` offers a free
   range); one two-node check by hand covers all three.
10. M293 + M297 + M315 + M327 + M328: tests that fail without a code change (reproduce first, then decide test or product).
    M315 joined on 2026-12-16 (user decision). Before the bundle's scope is final, M293 and M297 are classified;
    a stateful-controller defect (M293) or a real key leak (M297) is split out as its own prioritized bug. M315
    stays test-only and needs no reproduction runs; if its corrected wait never converges, work stops for a
    possible storage-controller defect. M327 and M328 joined on 2026-12-17 (user decision after M320's review
    round 1). M327 is test-only, like M315. M328 is reproduced and classified like M293: a production scheduling
    or state-management defect is split out as its own prioritized bug, and the timeout is not raised.
11. M299 alone: wire the tenant garbage collector into tenant deletion, or remove it (the user's decision).

After the bundles: M323, M324 and M325 (priority open), then M331 and M332 (bugs filed 2026-12-20), then M264, M302,
M333, M300, M334, then M281. M371 (feature, low priority, filed 2026-12-26) has no place
in the order yet. M386 (feature, design only, filed 2027-01-01) comes after the open bugs too.

**M372 goes before the next full Deploy Testbed run** (user decision 2026-12-27): that one run then covers M372 and
the milestones that wait for a closing run, M370 among them. M356's D9 is not started before that. Done: full run
52286042235 on abc7c256 (2026-12-28).

**M374, then M375, then M376** (user decision 2026-12-28), as three separate milestones. M374 is released in v1.121.3-beta, M375 in
v1.121.4-beta (both 2026-12-29).
**M379 goes before M376** (user decision 2026-12-29: it breaks connections at every orderly agent restart). Done: released in
v1.121.5-beta (2026-12-30).
This sets their priority only; no implementation is approved.

**M376, then M381, then M383, then M382** (user decision 2026-12-30), after M379 and outside it. M383 needs a security
review. No implementation is approved. M376 and M381 are closed (user decision 2027-01-01, full Deploy Testbed run
53050112752). Done: released in v1.121.6-beta (2027-01-01).
**M384 goes before M383** (user decision 2027-01-01: it can make any E2E run fail). The order is now M384, M383, M382.
**M385 goes right after M384 and before M383** (user decision 2027-01-01: the runtime baseline is established before container setup
changes again). The order is now M384, M385, M383, M382. Only M384's implementation is approved.

**M180 gets a dedicated HA session of its own** (user decision 2026-12-28) before any claim that several servers work
correctly, and before M184. Its first task is fencing on lease loss: a server that cannot prove its leadership stops its
controllers and waits for them, and none of them commits after the lease is lost.

## Index

Tiers: 0S — Security review fixes (2026-11-03); 1 — High value for effort; 2 — Substantial features; 3 — Later / optional.

| Milestone | Phase | Summary | Tier | Status |
|---|---|---|---|---|
| M178 — Keyring Rotation | 178 | `cca secret rotate` as a fact; leader-elected keyring controller with create-only KEKs, CAS re-wrap in bounded batches, crash-safe resume, grace-period retirement. Depends: M177. | 0S | released, 1 item(s) open |
| M179 — Tenant-Scoped Secrets | 179 | Secrets belong to a tenant (`secrets/tenant/{t}/…`, `secrets/cluster/…`, reserved `default`); `cca secret set --tenant/--cluster`, `share`/`unshare`; apply authorized at the owning tenant's scope; connections and gates get a tenant; delivery re-checks shares and every container start fetches. Existing secrets keep working for their existing grants. Upgrade: every replica and agent before the first scoped write. Depends: M177. | 0S | OpenSpec change open, 1/36 tasks done |
| M180 — HA Correctness | 180 | Leader election on an etcd lease instead of wall-clock timestamps, and the leader key revision is checked in every controller transaction. Multi-prefix scans read at one revision. Persisted JWT signing keyring shared by replicas, with a token-use claim. Before M184. | 0S | open, 1 of 17 items done; fencing on lease loss first (user, 2026-12-28) |
| M181 — Store Access Isolation | 181 | Agents can no longer read or write every etcd key. Near term: etcd roles mapped from certificate CN, or a separate etcd client CA for the control plane only. Target: agents go through an API gateway. Short-lived node certificates with rotation and revocation. Design doc first. | 0S | open, 0 of 11 items done |
| M182 — Security Defense in Depth | 182 | Volume host paths checked against the storage root. Secret API bound to the container bridge with a source-IP check. Process runtime refused outside dev mode. nftables ruleset input validated. Scan pagination. A CI check that every controller constructor and API setter has a production caller. | 0S | open, 1 of 15 items done |
| M183 — eBPF Data Plane Correctness | 183 | Correctness half of the original M151 (see checklist): tc SNAT conntrack fix validated over 10+ CI runs, egress SNAT verified, agent-restart BPF pin race fixed, TCP e2e tests for every packet-flow-matrix row. eBPF policy and nftables removal moved to M197. Depends: M128–M134. | 0S | open, 6 of 18 items done |
| M184 — HA Control Plane Validation | 184 | First end-to-end HA validation on vmherd (see checklist): 3-node etcd quorum, leader-elected cca-server (`controllers/leader.go`, `ha_runner.go` already exist), control plane failover <30s, etcd member failure, recovery. Absorbs the former Control Plane HA milestone: also adds `cca server --join <existing>` if validation shows it is needed. Depends: M180. | 0S | open, 1 of 10 items done |
| M185 — Etcd Backup & Restore | 185 | `cca backup create/restore`. Scheduled automatic backups. Retention policy. Point-in-time restore. | 0S | no checklist yet |
| M186 — Debug & Explain CLI | 186 | Existing: `cca describe` (service/node/instance/gate), `cca diff`, `cca events`. Remaining: `cca debug <service>` (one-shot health report: instances, probes, recent events, placement failures) and `cca explain <service>` (scheduler placement reasoning per node). | 1 | no checklist yet |
| M187 — Network Policy Egress Rules | 187 | `network_policy "name" { egress { to_cidr "10.0.0.0/8" port 443 } }`. nftables output chain. Default-deny egress when policy applies. DNS-based egress (`to_fqdn`). Depends: M168. | 1 | no checklist yet |
| M188 — Prometheus Metrics Gaps | 188 | Existing: `/metrics` in Prometheus format (`metrics/metrics.go`) with API, reconciliation (duration, changes, conflicts), activation, and node/service/instance gauges. Remaining: per-controller labels on reconciliation metrics, autoscaler decision metrics, instance counts by state, scrape config docs. | 1 | no checklist yet |
| M189 — Quota CLI | 189 | Existing: tenant `quota {}` DSL and `QuotaAdmission` (`tenant/quota.go`) blocking instance/volume admission, usage facts. Remaining: `cca quota list` / `cca quota describe <tenant>` showing limits vs usage. | 1 | no checklist yet |
| M190 — Persistent Volume Gaps | 190 | Existing: `volume` DSL (size, persistent, type, replicas), service volume mounts, per-ordinal stateful volumes (`controllers/stateful_volume.go`), LocalPath/NFS providers (M164). Remaining: scheduler volume locality (place instances on nodes holding their local volume), size enforcement/quota on local provisioner. Found 2026-11-06 (deploy runs 42254717859, 42263460802): the StorageController wrote `observed/volume/{name}/type` only when it created a volume, and `cca apply` writes facts one by one, so `pgdata` was created before its `type local` arrived and the agent used NFS; two Postgres instances shared one NFS data directory and corrupted it. Fixed: a missing observed type is now recorded from the desired type, and the agent falls back to the desired type until then. Still open: A desired/observed type mismatch must put the volume in an error state with the reason (data is not migrated), visible in `cca get volumes`. | 1 | no checklist yet |
| M191 — Multi-Port Service VIPs | 191 | Found during M170: `NetworkController` gives each service one VIP port (`servicePorts[svc][0]`), so `expose 8081` on a second port never reaches the data plane, although M124 claimed per-port VIPs. One VIP per service with every exposed port: `network/vip/service/{name}/port/{port}` (legacy single `port` key migrated), `ServiceVIPConfig.Ports`, nftables/iptables/eBPF dispatch per port, `/api/status` networking entry per port, cloud LB per-port config. E2E: whoami-multiport answers on 8081 through the VIP from every node (hard failure, not a warning). Design in `design/networking.md` first. Depends: M183 (eBPF data plane). | 0S | no checklist yet |
| M192 — Service Mesh via Groups | 192 | `mesh { mtls "strict" }` — compiler auto-adds proxy to service group. Proxy uses existing SPIFFE identity. Traffic metrics as derived facts. Uses group network sharing, not sidecar injection. Depends: M169. | 2 | no checklist yet |
| M193 — DSL Admission Policy Rules | 193 | `policy "no-latest" { on apply match { service where image =~ ":latest$" } deny "not allowed" }`. Mutating policies. Compiled into PolicyGate — no webhooks. Escape hatch: `validate_url` for external validation. | 2 | no checklist yet |
| M194 — Volume Snapshots | 194 | `cca volume snapshot create <service>`. Filesystem copy for local provisioner. Restore to new volume. Retention policy (count/age). Depends: M190. | 2 | no checklist yet |
| M195 — Distributed Tracing | 195 | OpenTelemetry trace propagation through controllers. OTLP export. Trace correlation: API request → controller → agent. `cca trace <request-id>`. Depends: M188. | 2 | no checklist yet |
| M196 — DSL Templates & Imports | 196 | `template "web-app" (image, port) { ... }`. `import "lib/common.cca"`. Pure substitution. Standard library at `stdlib/`. Reconsider first: Go templates + `.ccv` values already cover parameterization. | 2 | no checklist yet |
| M197 — eBPF Policy & nftables Elimination | 197 | Second half of the original M151 checklist: tc ingress policy program on cca0 from `derived/network/rule/` facts, default-deny, then remove nftables VIP/masquerade chains under `--dataplane ebpf`; test on bare-metal, Vagrant, Lima; document kernel requirements. Depends: M183. | 2 | open, 0 of 10 items done |
| M198 — Multi-Cluster Service Discovery | 198 | `cca cluster register <remote>` links clusters. Services visible as `<svc>.<cluster>.svc.ccattler.global`. Cross-cluster health checking. Depends: M168, M154. | 3 | no checklist yet |
| M199 — Storage Plugin Interface | 199 | CSI-compatible plugin model. Driver registration and capability discovery. External provisioners (NFS, cloud block). Attach/detach lifecycle. Depends: M190. | 3 | no checklist yet |
| M200 — Custom Fact Types with Schema Validation | 200 | Schema at `meta/fact-type/{name}`. PolicyGate validates writes to `custom/{type}/`. `cca get <type>` auto-discovers. `cca describe fact-type`. No API group versioning — facts with optional schema. | 3 | no checklist yet |
| M201 — Controller SDK gRPC Transport | 201 | gRPC streaming for out-of-process controllers. `cca controller register --name X --address host:port`. Health check + auto-deregister. Builds on existing CustomController interface (M81). | 3 | no checklist yet |
| M202 — Controller Scaffolding CLI | 202 | `cca controller init <name>` scaffolds Go/Python project with gRPC client, reconciler stub, test harness. Working example included. Not an operator lifecycle manager. Depends: M201. | 3 | no checklist yet |
| M203 — Cluster Upgrade Controller | 203 | `cca upgrade plan/apply`. Rolling control-plane + agent upgrade. Drain → upgrade → re-enable node. Rollback on failure. Depends: M184, M185. | 3 | no checklist yet |
| M204 — Conformance Test Suite | 204 | 100+ e2e test cases across all phases. `cca conformance run`. Test matrix: single/multi-node, HA, multi-tenant. Depends: all previous. Prefer growing it with each milestone over one big phase at the end. | 3 | no checklist yet |
| M205 — Airflow Triggerer & Observability | 205 | Placeholder: triggerer service, StatsD exporter, log groomer | 3 | open, 0 of 3 items done |
| M206 — Apply Ownership & Prune | 206 | Foundation for GitOps, useful without Git: every resource in desired state has one owner (`cli` for `cca apply`, later a Git source), recorded per resource. `cca apply <dir>` of the same owner deletes resources removed from the files (today only gates are pruned, M170). Applying a resource owned by someone else is refused. Each resource's facts commit atomically; application is resumable and idempotent. `cca diff` shows removals and ownership conflicts in CCattler terms. Proposal: `design/chats/chat-03nov.md` (stage 2). | 2 | open, 0 of 10 items done |
| M207 — Git Configuration Sources | 207 | `cca source add/list/status/diff/sync/pause/resume/remove`. A source = repository, revision, path, values files, sync mode, prune flag. Polls (webhook later), pins the branch to a commit SHA, fetches only the path, renders `.ccv` values, compiles and validates before writing; a failed fetch or compile keeps the last good desired state and never prunes. Applies through M206 ownership as the source's own service identity, scoped by grants (M173). Source status (Synced/OutOfSync/Applying/Failed, fetched vs applied revision) kept separate from workload health. Runs under controller leadership. Credentials as CCattler secrets (M174). Depends: M206, M173, M174. | 2 | open, 0 of 9 items done |
| M208 — Cloud-Backed Cluster Autoscaling | 208 | Found in the 2026-11-03 external review: `ClusterAutoscaleController` exists but is wired only into `cca apply`/`cca run`, always with `infra.NewSimulatorInfraProvider`, and not into `cca server`. The real AWS/GCP/Azure adapters in `cloud/` implement `CloudProvider` (`CreateInstance`, `ListInstances`, ...), not the autoscaler's `infra.InfrastructureProvider` (`RequestNodeWithRequirements`, `RemoveNode`, `NodeCount`). Scope: adapter from `CloudProvider` to `InfrastructureProvider` (idempotent by request ID, instance template with join token and labels), wiring under controller leadership in `cca server` when `--cloud-provider` is set, scale-down only through drain, min/max node limits and cost guard, provider error and quota handling, simulator kept for tests. E2E against one real provider account. Depends: M171 (join token per node), M180 (leader fencing). | 2 | no checklist yet |
| M209 — Secret Name Migration | 209 | `cca secret migrate-names --plan` / `--apply`: a controller re-encrypts legacy `secrets/{name}` keys under tenant or cluster names, rewrites grants and creates shares, without restarting instances. Split from M179 on 2026-11-12; scheduled right after it. Depends: M179. | 0S | OpenSpec change open, 0/12 tasks done |
| M211 — Workload Identity & Safe Instance Creation | 211 | Bug fix: jobs and stateful services share instance IDs `{name}-{n}`, controller puts overwrite existing instances, and an instance's workload is a bare name string. Typed owner reference, create-only instance creation, cross-kind name uniqueness at apply. | 0S | open, 0 of 9 items done |
| M212 — Jobs Run on Real Agents | 212 | Bug fix: agents read the image only from `desired/service/{name}/image`, so job instances run only with a same-named service's image. Agents resolve job instances from `desired/job/…`. | 0S | open, 0 of 4 items done |
| M214 — Adversarial User Testing | 214 | Exploratory testing on the deploy cluster as a real (non-admin and admin) user trying to misuse or break the system; every confirmed finding becomes a failing automated test and a prioritized milestone item; confirmed attacks become a repeatable `test/e2e/adversarial/` suite in the deploy run. Scheduled right after M210 (user decision 2026-11-12: found bugs first). | 0S | open, 3 of 14 items done |
| M218 — CLI Remote Correctness | 218 | Bug fix (M214 run 1): remote `cca apply` silently simulates instead of applying; `whoami` ignores contexts; `get secrets` vs `secret list`; local-only commands fail with raw etcd errors. | 0S | open, 1 of 6 items done |
| M229 — Specs Baseline | 229 | Behaviour described in `design/` moves into OpenSpec specs, one capability per change (`baseline-<capability>`): authorization and authentication first, then secrets, scheduling and placement, networking, storage, the DSL. Each requirement names the test that proves it; missing tests become tasks. Architecture stays in `design/`, history (investigations, plans, milestone notes) is not transferred; transferred text in `design/` becomes a link. Done when every capability has a main spec in `openspec/specs/`. | 0S | no checklist yet |
| M237 — Instance Keeps Its IP Across In-Place Restarts | 237 | An instance restarted in place (crash loop, config change) keeps its network namespace and IP, as with Kubernetes' pod sandbox; only removing the instance releases them. | 0S | open, no checklist items |
| M240 — Log Reads Load Whole Files Into Memory | 240 | Bug fix (found in the M238 security audit): reading container logs loaded the whole file into memory and containerd logs had no size limit, so large logs could exhaust the agent's memory. Logs are now read from the end in bounded blocks and capped in size. | 0S | open, no checklist items |
| M242 — Names the DSL Accepts Are Refused Elsewhere | 242 | Bug fix (found in the M238 reviews): names the configuration language accepts for services and jobs (dots, colons, underscores, uppercase) produced instance IDs that secret delivery and the container runtime refused; one naming rule is now enforced when a configuration is applied. | 0S | open, no checklist items |
| M244 — Apply Never Removes Fields Deleted From a Configuration | 244 | Bug fix (found in M241): applying a configuration only added or changed facts, so a field removed from it (a port, env var, probe, resource or update setting) stayed in effect and `cca diff` never showed a deletion. Apply now replaces each declared service's configuration, and diff lists what will be removed. | 0S | open, no checklist items |
| M245 — A Full Per-Node Service Reads as a Capacity Shortage | 245 | Bug fix (found in M241): when every matching node already ran a per-node service, the scheduler reported `insufficient_capacity`, so the cluster-scale controller asked for a node and rollout reasons named a capacity stall that did not exist. This case now has its own reason, which cluster scaling ignores. | 0S | open, no checklist items |
| M247 — Drain Ignores the Budget of Per-Node Services | 247 | Bug fix (found in M241): a drain read the configured count, which is 0 for per-node services, so their `max_unavailable` never limited a drain. | 0S | open, no checklist items |
| M249 — `cca login --token` Cannot Reach a TLS Server | 249 | Bug fix (found testing the install docs, 2026-11-19): `cca login --token` checked the token with an HTTP client that did not trust the cluster CA, so it always failed against a TLS server, and the error was hidden behind "is the server running?". Login now trusts the cluster CA like the other commands and shows the real connection error. | 0S | open, no checklist items |
| M250 — Subcommands Read `--help` as an Argument | 250 | Bug fix (found testing the install docs, 2026-11-19): `cca user create --help`, `cca user token --help` and `cca login --help` treated `--help` as a user name or server address and sent it to the API. Every subcommand now prints its usage for `--help` and refuses unknown flags. | 0S | open, no checklist items |
| M251 — Host Preflight Checks | 251 | `cca preflight` checks a host before setup and lists every problem at once with its fix, like `kubeadm init phase preflight`: root or sudo, container runtime running, CNI plugins, etcd (control plane), nft or iptables, `br_netfilter` and IP forwarding, free ports (9770, 2379, 15353, 4789/udp), RAM and CPU minimums. `cca init` and `setup.sh` run it first. Found testing the install docs on a fresh Debian 13 host (2026-11-19), where each missing piece surfaced only when a later step failed. | 1 | no checklist yet |
| M252 — Short Image Names Do Not Pull | 252 | Bug fix (found testing the install docs, 2026-11-19): the containerd runtime passed image names as written, so a Docker Hub short name such as `nginx:1.28` or `redis:7-alpine` failed to pull (`parse "dummy://nginx:1.28": invalid port`). Names are now normalized as Docker and Kubernetes do (`nginx:1.28` → `docker.io/library/nginx:1.28`). | 0S | open, no checklist items |
| M253 — The Lima Demo Never Delivers Secrets | 253 | Bug fix (found in the M248 review, 2026-11-20): the Lima demo built its own certificates and units, so its agent had no API address and its certificate named another node than the agent, and instances that need a secret waited forever. The Lima playbook now sets the VM up with `cca init` and `setup.sh`, like a real host. | 0S | open, no checklist items |
| M255 — Image Signature Verification | 255 | Images can be required to carry a valid cosign/sigstore signature, by policy per registry or repository, like CRI-O's `policy.json` and Kubernetes' admission policy controllers. A public key works air-gapped. Under `enforce`, an unsigned or wrongly signed image is refused with its reason, and a verified image runs by digest. | 1 | open, no checklist items |
| M256 — Zone-Spread Placement Picks the Wrong Node | 256 | Bug fix (found in the data-structures review, 2026-11-23): with zone spread, the scheduler took the first node of an allowed zone in the heap's internal order instead of the least-loaded one, and when the allowed zones were full it placed the instance in a zone already over its skew. It now picks the least-loaded node in the allowed zones and otherwise leaves the instance unplaced. | 0S | open, no checklist items |
| M257 — Vertical Autoscaler Percentile Counts Reconciles, Not Time | 257 | Bug fix (found in the data-structures review, 2026-11-23): the vertical autoscaler added a metric sample on every reconcile, so its 95th percentile followed how busy the cluster was rather than usage over time, and its window grew with the reconcile rate. A sample is now added only when the metric changes. Controller ordering is also made fully deterministic. | 0S | open, no checklist items |
| M258 — Placement Ignores Priority Order | 258 | Bug fix (found in the M243 review, 2026-11-23): the scheduler placed services in name order, so after a preemption the stopped instance's replacement could take the freed room before the higher-priority instance it was stopped for, which then preempted again. Placement now goes by priority, and preemption for a group checks the group's combined request. | 0S | open, no checklist items |
| M259 — Code Rules Checked in CI | 259 | The project's code rules (80-line functions, no magic numbers, no duplication, doc comments, complexity) are now checked by linters in CI for new and changed code, and a test enforces the package layers. Before, only code review checked them, though the docs said CI did. A "how to add a controller" guide with an example controller and a repeatable comprehension check help new contributors. | 1 | open, no checklist items |
| M261 — Error Status and Unplaced Reason Shown Wrongly | 261 | Bug fix (found in the M243 testbed run, 2026-11-23): an apply refused for a schema error answered HTTP 403 (forbidden) instead of a bad-request status, and `cca status`, `cca describe service` and `cca get instances` showed no reason for instances the scheduler could not place. Schema errors now answer 400 or 422, and the unplaced reason (for example `insufficient_capacity`) is shown. | 0S | open, no checklist items |
| M263 — A Service Without `instances` Gets Zero Silently | 263 | Bug fix (found testing v1.95.0-beta on a single host, 2026-11-23): a service declared without `instances` got 0 instances and never started, with no warning. An omitted `instances` now means 1, as in Kubernetes and Nomad; `instances 0` still means 0. **BREAKING** for configurations that relied on the omission meaning 0. | 0S | open, no checklist items |
| M264 — Install Docs: Upgrade Step and One Path | 264 | Docs (found testing v1.95.0-beta on a single host, 2026-11-23): the installation page had no upgrade step (a new binary does nothing until the services restart) and put the by-hand setup after three alternatives. It now follows one path from a fresh host to workers, the CLI and upgrades, tested on fresh VMs, and `install.sh` says when running services need a restart. | 0S | open, no checklist items |
| M268 — Docs State What Is Done | 268 | Docs (three external reviews, 2026-11-23, read open milestones and planned security features as done): the milestone table gets a Status column (open, in progress, released with its version, set by `release.sh`), and the security model and threat model mark each control as implemented, tested, partly implemented, planned or accepted risk. | 0S | open, no checklist items |
| M269 — Reconciliation Consistency Contract | 269 | Design and tests (external review, 2026-11-23): what a controller may assume when it reconciles and what the runner guarantees when it commits (one snapshot, read-set and absence guards, no unchanged writes, bounded output, fencing, recovery after compaction), each guarantee with a named test. Draft: `design/plans/reconciliation-consistency-contract.md`. | 0S | open, no checklist items |
| M270 — Real-Etcd System Tests | 270 | Tests (external reviews, 2026-11-23): server restart recovery, several controllers reconciling together, and the full deploy → scale → update → rollback lifecycle are tested against a real etcd in CI, reusing M304's etcd test setup; the store-level tests moved to M304. | 0S | open, no checklist items |
| M271 — Control-Plane Outage Behaviour | 271 | Tests and fixes (external review, 2026-11-23): with etcd or the control plane unavailable for 30 s and for 10 minutes, running containers keep running, the data plane keeps serving, agents do not stop workloads, and the cluster converges afterwards; each behaviour proven on the deploy cluster. | 0S | open, no checklist items |
| M272 — Scale Benchmark With a Write Budget | 272 | Performance (external reviews, 2026-11-23): a repeatable benchmark at 100, 1,000 and 10,000 instances measures etcd writes and watch events per second, reconcile latency, scheduling throughput and control-plane memory, against a written write budget; results published per release. | 0S | open, no checklist items |
| M273 — Zero-Gap Instance Moves | 273 | Feature (user decision on M267, 2026-11-23): a rebalance move starts a new instance (new ID) on the target, waits until it runs, then stops the old one, like a rollout, so even a single-instance service keeps serving during a move. | 0S | open, no checklist items |
| M274 — Process Gates Enforced | 274 | Process (2026-11-23): rules that were only instructions are now checked: OpenSpec changes and specs are validated in CI, a malformed `openspec/config.yaml` fails CI instead of silently dropping rules, and `release.sh` refuses a release whose tasks are not all ticked or whose recorded closing runs are not passing full Deploy Testbed runs. | 0S | open, no checklist items |
| M276 — Security and Trust Proven by Evidence | 276 | Security and trust (requested 2026-11-24; M277 merged in): a user can check that CCattler is not malware without trusting the project: reproducible, signed releases with provenance and an SBOM verified by install.sh, no outbound connection except configured ones (egress check, air-gapped install), a documented host footprint with an install-then-uninstall test, hardened units, OpenSSF Scorecard and an "Is CCattler safe to try?" page. Then every threat in the threat model maps to a control and every control to a named test or deploy check. An exhaustive route × capability authorization matrix, fuzzing of untrusted input, govulncheck and gosec in CI, adversarial deploy checks (no plaintext secrets, no admin certificate from a join token, no workload access to the debug API), a hardening benchmark checked by `cca security-check` (like kube-bench), a public security model, a disclosure process (SECURITY.md, private reporting, advisories), then a published external audit. | 0S | open, no checklist items |
| M281 — The Testbed Load Balancer Forwards to Gates | 281 | Testbed: HAProxy replaces Caddy on the testbed host and forwards TCP 80/443 unchanged to the gate nodes, as a cloud network load balancer would (user decision 2026-11-25), instead of reading routes, backends and overlay subnets from the API with a token. No API credential to renew and no internal network map outside the cluster. | 0S | open, no checklist items |
| M288 — A Changed Service Command Never Reaches Running Instances | 288 | Bug fix (found in M286 task 1.1, 2026-11-30): re-applying a service with a changed `command` updated the store, but running instances kept the old command until something else restarted them. A changed command now rolls out like the other configuration changes. | 0S | open, no checklist items |
| M289 — Clusters Set Up by Hand Have No Overlay Between Nodes | 289 | Bug fix (found in M286 task 3.2, 2026-11-30): the agent units from `setup.sh` and the install guide never set `--network-mode vxlan`, so every agent ran in local mode on the whole cluster CIDR: two nodes gave out the same container IP and containers on different nodes could not reach each other. Agents now get their own node subnet and the VXLAN overlay. | 0S | open, no checklist items |
| M290 — Cluster and VIP Ranges Are Never Checked for Overlap | 290 | Bug fix (found during M286, 2026-11-30): `--cluster-cidr` and `--vip-cidr` were never checked against each other or the host's networks, though both must not overlap. `cca init` now refuses an overlapping or unparsable range with a clear message. | 0S | open, no checklist items |
| M293 — Stateful Ordered-Startup Test Times Out Without a Code Change | 293 | Test bug (found 2026-12-02): `TestStatefulServiceThreeInstancesOrderedStartup` timed out waiting for the first stateful instance in a race run, on code that had just passed. The cause (the test or the stateful controller) is found and fixed. | 0S | open, no checklist items |
| M294 — The Worker Role Exposes the Join Token in Ansible Output and the Process List | 294 | Bug fix (found by the M291 security audit, 2026-12-02): the Ansible worker role printed the worker's join token in verbose runs and passed it to `cca join` as a command argument, visible in the process list. The fix is decided with the user in the proposal. | 0S | open, no checklist items |
| M295 — Stateful Per-Ordinal DNS Names Never Resolve | 295 | Bug fix (found 2026-12-02 during M230): stateful services' per-ordinal names like `db-0.cca.local` were written to the store but never served, so they answered NXDOMAIN. The fix is decided with the user in the proposal. | 0S | open, no checklist items |
| M297 — Token Signing Key Test Fails Without a Code Change | 297 | Test bug (found 2026-12-07 during M230): `TestTokenSigningKeyNeverExposed` failed once in a race run of the api package, on code that then passed. The cause (the test or a real key leak) is found and fixed. | 0S | open, no checklist items |
| M299 — The Tenant Garbage Collector Is Documented but Never Runs | 299 | Bug fix (found 2026-12-08 during M296): `tenant.GarbageCollector` has no production caller, while design/multi-tenancy.md describes tenant garbage collection as running. It is either wired into tenant deletion or removed, with the docs matching. | 0S | open, no checklist items |
| M300 — Guide: Teams on One Cluster | 300 | Docs (requested 2026-12-08): a worked guide for two teams sharing a cluster, covering tenants, `owner`, users, direct capability grants at `team/<name>` scope, what each team member sees, and a quota refusal. It states that only cluster-scope principals can apply today. Every command in it is run on the docs test host. | 0S | open, no checklist items |
| M301 — Teams Apply Their Own Services | 301 | Feature (requested 2026-12-08): a principal with a write grant at `team/<name>` can apply, change and remove services its tenant owns, and nothing else. Today `/api/apply` checks every fact at cluster scope (api/server.go:825), so only cluster-scope principals can apply. Blocked until the authorization redesign decisions D1-D6 are made. | 0S | open, no checklist items |
| M302 — Tenant Isolation Test Suite | 302 | Tests (requested 2026-12-08): isolation between teams is proven on a real cluster. A two-team replay suite with canary names runs in every full Deploy Testbed run; data-plane tests show one team's service can't reach another's without a network policy and can't receive its secrets; quotas are checked through the API, not by writing etcd. A write matrix follows M301. | 0S | open, no checklist items |
| M306 — Network Data Plane Contract Suite | 306 | Tests (2026-12-10, follows M304): one contract suite for the network data plane runs against the simulator, nftables, iptables and eBPF, taking the list from the data plane registry; a new data plane without contract coverage fails CI. | 0S | open, no checklist items |
| M307 — Storage Contract Suite | 307 | Tests (2026-12-10, follows M304): one contract suite for volume storage runs against the simulator, local path and NFS providers, taking the list from the production wiring. | 0S | open, no checklist items |
| M308 — Cloud Provider Contract Suite | 308 | Tests (2026-12-10, follows M304): one contract suite for cloud providers runs against the simulator, AWS and GCP, taking the list from the cloud provider registry. | 0S | open, no checklist items |
| M309 — Key Provider Contract Suite | 309 | Tests (2026-12-10, follows M304): one contract suite for root key providers runs against the local root key and the cloud-backed providers (AWS KMS, GCP Cloud KMS), taking the list from the key provider registry. | 0S | open, no checklist items |
| M313 — A Stateful Service Can Get Random Instance IDs | 313 | Bug fix (found 2026-12-12 in M311's replay run, first seen in M214): a service declared `stateful` could get random instance IDs instead of `{service}-0`, `{service}-1`, … on its first apply; stateful instances now always get ordinal IDs. | 0S | code and review done, closing run open ([change](openspec/changes/stateful-ids-from-first-apply/)) |
| M314 — Cancelling an Exec on nerdctl Leaves Its Command Running | 314 | Bug fix (filed 2026-12-14, deferred from M311): on the nerdctl runtime, a timed-out exec probe or a cancelled `cca exec` killed only the host-side nerdctl client, and the command kept running inside the container, so repeated probe timeouts accumulated processes; cancellation now stops the command and its attributable processes inside the container. | 0S | open, no checklist items |
| M315 — Two-Volume Storage Test Compares Instances Outside Its Wait | 315 | Test bug (found 2026-12-16 in the v1.116.0-beta release run, seen 4 times since 2026-10-30): `TestMultipleServicesIndependentVolumes` compared the two volumes' instances after a wait that checked only their state, so it could fail on correct code. The wait now requires both volumes attached to different, non-empty instances; no product code changes. | 0S | open, no checklist items |
| M317 — SSH Calls Inside Test Loops Skip Services | 317 | Testbed bug (found 2026-12-16): the health check's endpoint check and the cluster test's VIP, DNS and HTTP checks called SSH inside a loop that read its service list from stdin, so the first SSH call swallowed the list and only the first service was checked, while the run reported every service verified. Every service in each loop is now checked, with a test that proves it. | 0S | OpenSpec change open, 12/15 tasks done |
| M318 — Node Status Shows Every Node Empty | 318 | Bug fix (found 2026-12-14 during M312): `cca status`, `cca describe node` and `cca get nodes` showed every node with all its CPU and memory free, because the stored available values were written once at registration and never updated; placement was not affected. Each node now shows its real use. | 0S | open, no checklist items |
| M319 — An Instance Shows `pulling` Long After Its Image Pull | 319 | Bug fix (found 2026-12-16 during M316): after a successful image pull, an instance held by a later step (init steps, the volume attach, a secret-mount error, a refused volume mount) kept the state `pulling` until it started, while its status reason named the real cause. The state now reflects the step that holds the start. | 0S | open, no checklist items |
| M321 — The Ansible Control-Plane Roles Run a Root Script From a Shared Temporary Path | 321 | Security fix (found by the M316 security audit, 2026-12-16): the Ansible control-plane roles ran `cca init -o /tmp/cca-init` and then ran `/tmp/cca-init/setup.sh` as root, skipping the init when that file already existed. A local user who created that directory first could get a script of their choice run as root, or read or replace the cluster CA keys. The output directory is now created safely, its owner and permissions are checked, and a file someone else left there is never run. | 0S | open, no checklist items |
| M322 — A Refused `cca init` Has Already Rewritten the CAs | 322 | Bug fix (found 2026-12-16 during M316): `cca init` into a directory from an earlier init refused because the secret root key already existed, but only after it had rewritten every CA and certificate there. Running that directory's `setup.sh` then installed CAs the running cluster did not trust. The fix is decided with the user after the investigation and its security review. | 0S | open, no checklist items |
| M323 — Init Steps Run Without the Service's Volumes | 323 | Bug fix (found 2026-12-16 during M316): init steps ran without the service's volumes mounted, and before the volumes were attached, so an init step that prepared data on a volume, such as a schema migration, wrote it outside the volume. Init steps now get the same volume mounts as the main container. | 0S | open, no checklist items |
| M324 — `cca apply` Accepts a Mount of an Undeclared Volume | 324 | Bug fix (found 2026-12-16 during M316): `cca apply` accepted a service that mounts a volume with no `volume` declaration, and its instances then waited indefinitely. Apply now refuses such a mount and names the volume. | 0S | open, no checklist items |
| M325 — An Instance That Cannot Start Logs `starting instance` Every Second | 325 | Bug fix (found 2026-12-16 during M316): an agent logged `starting instance` every second for an instance it could not start. It now logs the line when the instance's state changes. | 0S | open, no checklist items |
| M327 — Post-Start Hook Test Checks the Hook Outside Its Wait | 327 | Test bug (found 2026-12-17 during M320): `TestAgentPostStartHookExecutedAfterStart` checked the hook's exec call after a wait that only checked that the instance was running, so it could fail on correct code. The check is now inside the wait. | 0S | open, no checklist items |
| M328 — Unit-Request Shortage Test Times Out Without a Code Change | 328 | Test bug (found 2026-12-17 during M320): `TestClusterScaleCountsUnitRequestShortage` timed out once under the full race and etcd load, on code that passes it alone. The cause (the test, or a scheduling or state defect) is found and fixed, without raising the timeout. | 0S | open, no checklist items |
| M331 — etcd Never Compacts Its History | 331 | Bug fix (filed 2026-12-20 from M175): neither `cca init`'s setup script nor the Ansible roles configured etcd compaction, and nothing in `cca server` compacted the store, so etcd's history grew with every write until it would reach the backend quota and refuse writes. The shipped configuration now compacts, and defragmentation is documented. | 0S | open, no checklist items |
| M332 — `cca events` and the Benchmark Commands Ignore Unknown Flags | 332 | Bug fix (filed 2026-12-20 from M227): `cca events`, `cca benchmark` and the data-plane benchmark ignored a flag they did not know, or one given without its value, so a mistyped filter ran the command unfiltered. They now exit 1 and name the flag, as `cca server`, `cca agent` and `cca init` have since M227. | 0S | open, no checklist items |
| M333 — Root Key Rotation Is Not in the Cluster Test | 333 | Tests (filed 2026-12-20 from M178): the cluster test rotates the root key on its control plane, as `rotate-root-key.yml` does, and checks that every secret is still readable and running services keep their secrets. The HA variant stays in the dedicated HA sessions. | 0S | open, no checklist items |
| M334 — Guide: Dev, QA, Staging and Prod Environments | 334 | Docs (requested 2026-12-20): a guide to running several environments with CCattler: a recommended layout after a short comparison with Kubernetes, Nomad and Consul, one configuration with a `.ccv` values file per environment, a `cca context` per cluster, `--dry-run` before apply, secrets per environment and promotion from staging to prod. Every command in it is run on the docs test host. | 0S | open, no checklist items |
| M335 — VIP Checks Start Before All Service Endpoints Are Ready | 335 | Testbed bug (found 2026-12-20 in M317's closing run): the cluster test began its VIP reachability checks as soon as one instance was running, so a slow-starting service (the Airflow webserver) failed before its endpoint was ready. The checks now wait, within a bounded deadline, until every tested service has a ready endpoint, then probe every VIP from every required node, and fail explicitly when an endpoint never becomes ready or a VIP stays unreachable; regression tests cover both. | 0S | OpenSpec change open, 17/18 tasks done |
| M336 — Airflow Webserver Startup Has Insufficient CPU-Contention Margin | 336 | Testbed workload bug (found 2026-12-20 in M335's closing Deploy Testbed run 50639280033): the Airflow webserver in the test workload had about 10 s of startup margin, limited to half a CPU with Airflow's 120 s Gunicorn master timeout, and crash-looped when the deploy host was under CPU contention. Its CPU allocation and startup timeout now leave enough margin, it starts reliably under realistic contention, and its startup budget still fits the 720 s endpoint-readiness deadline. Known limitation: under DAG load the workload's Airflow scheduler is still throttled in 52% of its CPU periods, above the 25% target; accepted because of the test cluster's capacity. | 0S | approved 2026-12-20, in implementation |
| M337 — Failure Logs Lose Containers Replaced During a Run | 337 | Testbed observability bug (found 2026-12-20 in M335's closing Deploy Testbed run 50639280033): the failure log collection keeps no container logs from instances replaced during the run, so the crashed Airflow webserver's own error was lost. | 0S | open, no checklist items |
| M338 — Scheduler Offers CPU the Platform Itself Needs | 338 | Product bug (found 2026-12-20 while proposing M336): the agent advertises all node CPU as schedulable while platform processes (etcd, agent, containerd, server) use CPU outside workload accounting, so placement can hand out CPU the platform needs; the scheduler should respect a platform CPU reserve like the existing memory reserve. | 0S | open, no checklist items |
| M339 — Restarting a Stateful Instance Keeps Its Old Container | 339 | Product bug (found 2026-12-20 while verifying M336): `cca restart` and `cca rollout restart` of a stateful instance on an unchanged image left its old container running, because the instance controller re-created the ordinal before the agent saw it stopped and the agent adopted the running container. A restarted stateful instance now gets a new container while keeping its instance ID, its volume and its data, and becomes ready again. | 0S | code and reviews done, closing run open ([change](openspec/changes/stateful-restart-recreates-container/)) |
| M340 — Per-Ordinal Volume Records Are Never Deleted | 340 | Product bug (found 2026-12-20 while verifying M336): the per-ordinal volume records generated for a stateful service stayed in the store after the service or its `stateful` keyword was removed. They are now deleted with it. | 0S | open, no checklist items |
| M341 — Airflow Workers Run Out of Memory Under DAG Load | 341 | Testbed workload bug (found 2026-12-20 in M336's worker measurement, task 2.5): with four concurrent tasks, each Airflow worker in the test workload hit its 1536Mi memory limit and the kernel killed task processes, so most DAG work failed. The workers' memory and concurrency now fit real DAG activity without out-of-memory kills, and the workload still fits the deploy cluster. Goes before M336's remaining worker measurements (task 2.5). | 0S | approved 2026-12-20, in implementation |
| M342 — Name Lookups in Containers Stall for Seconds | 342 | Product bug (found 2026-12-22 in M341's sizing runs): each node's DNS forwarder cached replies by name and ignored the record type, so a container asking for a name's IPv4 and IPv6 address together got a wrong reply for one of them and waited 5 to 15 seconds. A cached reply now answers only the same name and record type. | 0S | approved 2026-12-23, in implementation |
| M343 — A Cut-Off DNS Query Crashes the Server | 343 | Bug fix (found 2026-12-23 while proposing M342): a DNS query that ended right after the name crashed `cca server`, and anyone who could reach its DNS port could send one without logging in. Such a query is now ignored. | 0S | approved 2026-12-23, in M342's OpenSpec change |
| M344 — The First Commands We Recommend Fail | 344 | Bug fix (external user feedback, 2026-12-23): `cca demo` and `cca apply --simulate` ended with no instance running, the README quick start used files the installer does not ship, and the documented production install ran the Vagrant demo instead. The demo and the simulation now wait until the instances run, the documented commands are corrected, and a test runs them. | 0S | open, no OpenSpec change yet |
| M345 — Delete Services and Gates | 345 | Feature (external user request, 2026-12-23): a service or a gate can be deleted with one command, which shows what it removes; until now it could only be scaled to 0. Thanks to GitHub user [oxdeca](https://github.com/oxdeca) for reporting it. | 1 | open, no OpenSpec change yet |
| M346 — Node DNS Trusts Any Upstream Reply | 346 | Security fix (found 2026-12-23 in the review of M342 and M343): each node's DNS forwarder relayed and cached a reply without checking that it belonged to the query, crashed on a reply shorter than two bytes, and cut replies at 512 bytes. It now accepts only the reply to its own query and passes large replies on whole. | 0S | approved 2026-12-23, in M342's OpenSpec change |
| M347 — A Restarted Container Gets No Startup Time | 347 | Product bug (found 2026-12-23 while deploying M342): after an agent restart restarted a container, its startup probe still counted as passed, so a slow application was stopped by its liveness probe and replaced. A restarted container now gets its full startup time again. | 0S | open, no OpenSpec change yet, priority not set |
| M348 — DNS Hardening, Second Part | 348 | Security fix (found 2026-12-23 in M346's review): the DNS services on the nodes and in `cca server` handled any number of queries at once, so one client could stop the service and the process it runs in. The work is now limited per client and in total, equal questions share one upstream query, a lost packet is sent again, and messages marked as answers are ignored. A container that sends very many queries can still slow down other containers' lookups of external names on its node (M349). | 0S | released in v1.121.1-beta, 2026-12-24 |
| M349 — Checked Source Addresses for Container DNS Traffic | 349 | Security hardening (filed 2026-12-24): a node checks that a DNS query from a container carries that container's own address, so that lookups are counted for the client that really sent them. | 0S | open, no OpenSpec change yet, priority not set |
| M350 — DNS Overload Fills the Log and the Connection Table | 350 | Follow-up to M348 (filed 2026-12-24): under a DNS overload, a node writes one log line for every failed lookup and uses much of its connection-tracking table. Repeated failures are summarised, and the table's headroom is checked. | 1 | open, no OpenSpec change yet, priority not set |
| M351 — A Rolling Restart Stops Every Instance at Once | 351 | Product bug (found 2026-12-24): `cca rollout restart` marked all instances of a service as stopped together, so a service with several instances was down until the new ones ran. It restarts them step by step. | 0S | open, confirmed on cca-iso 2026-12-24, no OpenSpec change yet, priority not set |
| M352 — The Airflow Test Workload Re-reads Its Example Workflows Every 30 Seconds | 352 | Test workload (found 2026-12-24 while preparing M336's CPU options): the Airflow scheduler spends most of its CPU re-reading the example workflow files, also when no workflow runs. The interval is lengthened, or the examples are reduced, with the slower discovery of new workflows stated. | 1 | open, no OpenSpec change yet, priority not set |
| M353 — localhost Does Not Work Inside Containers | 353 | Product bug (found 2026-12-24): a container's own network interface for `localhost` stayed switched off, so a program that connected to itself through `localhost` or 127.0.0.1 hung. It is now up in every container before the program starts. | 0S | open, no OpenSpec change yet, priority not set |
| M354 — cca exec Rejects the Instance Name That cca get Shows | 354 | Product bug (found 2026-12-24): `cca get instances` shows the stateful instance `redis-0` as `redis-redis-0`, and `cca exec redis-redis-0` failed with "has no placement". The displayed name is now accepted. | 0S | open, no OpenSpec change yet, priority not set |
| M355 — Setup Steps Hang on Larger Messages to a Service on Another Machine | 355 | Product bug (found 2026-12-24): a setup (`init`) step that sent a message of about 1,500 bytes to a service whose instance ran on another machine got no answer until its time limit ended it. Such messages now arrive on the first attempt. | 0S | open, no OpenSpec change yet, priority not set |
| M356 — Stateful Instances Lose Their Names, and Scale-Down Stops the Wrong One | 356 | Product bugs (found 2026-12-24): a stateful instance that failed for good or lost its machine was replaced by one with a random ID, and scaling down a service with such an instance stopped a correctly named one, or none. A replacement now keeps the ordinal ID, and scale-down removes the intended instance. | 0S | naming part in progress since 2026-12-26; it blocks the closing Deploy Testbed run |
| M357 — Connecting to a Service With No Running Instance Hangs | 357 | Product bug (found 2026-12-24): a program that connected to a service in the moment it had no running instance, for example during a restart of its only one, waited for the operating system's connection timeout (over two minutes), although the new instance was up within seconds. Such an attempt now fails promptly, and a retry reaches the new instance. | 0S | open, no OpenSpec change yet, priority not set |
| M359 — A Setup Step Holds Up All Work on Its Machine | 359 | Product bug (found 2026-12-25): while a setup (`init`) step of one instance ran, the agent of that machine started, stopped and observed no other instance, in one case for 5 minutes. Other instances are now handled while a setup step runs. | 0S | open, no OpenSpec change yet, priority not set |
| M361 — A Service That Cannot Start Is Replaced About Once a Second | 361 | Product bug (found 2026-12-25): when a service's instance could not be started, it was replaced again and again without the growing wait and the circuit breaker that should slow this down, up to twice a second. The wait and the breaker now hold until an instance of the service runs. | 0S | open, no OpenSpec change yet, priority not set |
| M362 — With containerd, Two CCattler Processes on One Machine Remove Each Other's Containers | 362 | Product bug (found 2026-12-25): with the containerd runtime, an agent treated every container with CCattler's instance label as its own and removed those it did not know, for example the ones of `cca run-container --runtime containerd` on the same machine. An agent now acts only on containers proven to be its own. | 0S | open, no OpenSpec change yet, priority not set |
| M363 — A Node Whose Agent Ends before Its First Heartbeat Stays Alive | 363 | Product bug (found 2026-12-25): when an agent registered its machine and ended before its first heartbeat, the machine was shown as `alive` for good and received instances, which then stayed `pending`, also after `cca drain`. Such a machine is now marked unreachable like any other that stops reporting. | 0S | open, no OpenSpec change yet, priority not set |
| M364 — One Coherent Owner for Each Instance's Lifecycle in the Agent | 364 | Architecture (proposal only): what the agent knows and decides about one instance has one owner, with explicit coordination for what the instances of a machine share. | - | proposal only; not before M358 is closed, implementation not approved |
| M365 — The Delay between Replacements of a Failing Instance Never Grows | 365 | Product bug (found 2026-12-26): when the instances of a service kept failing to start, they were replaced at nearly full speed, because the growing delay between replacements was reset after each one. The delay now grows until an instance has run. | 0S | open, no OpenSpec change yet, priority not set |
| M369 — With eBPF, a Pinned Client Can Keep a Backend That Is Gone | 369 | Suspected product bug (found 2026-12-26 by reading the code, not reproduced): with the eBPF data plane, a client pinned by `sticky source-ip` may be sent to its earlier backend for up to 5 minutes after that backend is gone. | 0S | open, **not reproduced**, no OpenSpec change yet, priority not set |
| M371 — Plain TCP from Outside through a Gate | 371 | A `gate` option that opens a TCP port on every node and forwards it to a service, for clients outside the cluster that do not speak HTTP (databases, Redis, MQTT). The nearest thing to a Kubernetes NodePort. | 3 | open, low priority, no design yet |
| M378 — An Interrupted Setup Step Leaves Its Container Behind | 378 | Bug (found 2026-12-28 while reproducing M374): containers of setup (`init`) steps stay on a machine with their snapshots after the step was interrupted and are never removed. Whether a setup step can also go on running after its agent has stopped is not known yet. | 0S | open, to be reproduced first, no OpenSpec change yet, priority not set by the user |
| M380 — With iptables, a Node Follows Service Changes Only after Several Seconds | 380 | Bug (found 2026-12-29 while testing M379): a machine that uses iptables runs separate commands for every service address each time it updates its rules. With 47 addresses one update takes 4 to 5 seconds, and more services make it slower. Until then its new connections still go to instances that have left a service. | 0S | open, no OpenSpec change yet, priority not set by the user, implementation not approved |
| M382 — A CPU Value below 10m Is Accepted but the Container Never Starts | 382 | Bug (found 2026-12-26): `cca apply` accepts a `cpu` value from 1m to 9m, but the kernel refuses such a small limit, so the container fails at every start. Such a value is now refused with a clear error. | 0S | open, lower priority (user, 2026-12-30), no OpenSpec change yet, implementation not approved |
| M383 — Cloud Credentials Are Never Issued or Delivered | 383 | Bug (found 2026-12-30): a service with a `cloud_identity` is accepted, but no part of the running product exchanges, stores or delivers its cloud credentials, although the feature was marked done. | 0S | open, high priority, security review required (user, 2026-12-30), no OpenSpec change yet, implementation not approved |
| M384 — A Container Gets No Answer When a Service Address Picks the Container Itself | 384 | Bug fix: a container did not reach itself. Nothing in it could connect to `127.0.0.1` or its own IP, and a call to the address of its own service got no answer when the address picked that same container (with three instances about one call in three). Both now answer, with every data plane. Changed behaviour: software that listens on or connects to `127.0.0.1` inside its container now works. Running containers get this at their next start; an upgrade that restarts the agent starts them again. | 0S | open, before M383 (user, 2027-01-01), OpenSpec change `container-reaches-itself`, approved for implementation (user, 2027-01-01), closed on full Deploy Testbed run 53151803333, not released yet |
| M385 — Container Runtime Contract Suite | 385 | Tests (2027-01-01, from M384): one contract suite asks real containers, made by the production code of every supported runtime, whether they work as promised, first whether a container reaches itself. Test setup that repairs the product, hidden defaults and silently skipped tests are caught. | 0S | open, after M384 and before M383 (user, 2027-01-01), no OpenSpec change yet, implementation not approved |
| M386 — Gate Traffic Selection: Design | 386 | Design only (2027-01-01): how a gate chooses between several services by weight, the base for canary, blue/green, A/B testing and shadow traffic. Settles backend selection, weights, sticky sessions, atomic updates, unavailable backends and observability. Replaces the future item Gate Traffic Splitting. | 2 | open, feature, after the open bugs, no OpenSpec change yet |

### Future (unscheduled)

| Milestone | Phase | Summary |
|---|---|---|
| *(future)* OpenSpec Adoption (pilot) | — | Adopt OpenSpec 1.16.0 (pinned) for new capabilities, GitOps first; existing docs not migrated. Checklist under "OpenSpec pilot" above. Decision and config: `design/chats/chat-03nov-1.md`, `design/chats/chat-03nov-2.md`. Before M206. |
| *(future)* Agent Stop & Restart Traffic Continuity | — | Found in the M170 deploy runs. (1) A deliberate agent stop (`systemctl stop`, upgrade) stops its containers but leaves their endpoints until the 30s heartbeat staleness threshold, so VIP requests reach dead backends for ~30s; the agent should withdraw its endpoints (observed instance state) before exiting, as `cca node drain` would. A crash keeps the Flow 13 fast path. (2) On restart the agent starts instances before re-creating `cca-vxlan0`, leaving cross-node traffic from that node broken for ~7s; reconcile the overlay and data plane before the first instance start. Flow 13 update and integration tests. |
| *(future)* Production GitOps | — | Stage 3 of the GitOps proposal (`design/chats/chat-03nov.md`): signed commit verification, webhook-triggered fetches (a webhook only triggers a fetch, never carries config), approval policies, pull request previews (`cca source diff` against a branch), rollback by repinning a revision, declarative source definitions. Depends: M207. |
| *(future)* API TLS Rate Limiting | — | Rate-limit failed TLS handshakes per source IP on the `cca server` API listener. After N failed handshakes from the same IP within a sliding window (e.g. 10 failures in 60s), temporarily block that IP for a cooldown period. Prevents a misconfigured client (wrong certs, broken TLS) from flooding the server with handshake errors, which starves goroutines and causes etcd operation timeouts — leading to leadership loss and controller stall. Implementation: wrap `tls.Listener` with a rate-limiting accept loop that tracks per-IP failure counts. Log blocked IPs at WARN level. No configuration needed beyond sensible defaults. Discovered during M130 validation when a caddy-sync daemon with wrong certificates caused leadership loss on the deploy cluster. |
| *(future)* WireGuard Node Encryption | — | Transparent encryption of all inter-node traffic using WireGuard tunnels. Agent creates `cca-wg0` WireGuard interface on startup, generates key pair, publishes public key as `observed/node/{id}/wireguard/pubkey` fact. WireGuardReconciler watches node facts, programs peer entries for every other node (`wg set cca-wg0 peer <pubkey> endpoint <ip>:51820 allowed-ips <subnet>`). VXLAN traffic routed over WireGuard by adjusting FDB entries to use `cca-wg0` as the outgoing device. DSL opt-in: `cluster { encryption wireguard }` in the cluster config. No third-party dependencies — uses standard Linux WireGuard kernel module (`ip link add cca-wg0 type wireguard`). Key rotation via periodic regeneration and fact update — peers converge within one reconciliation cycle. |
| *(future)* Gate L7 Metrics | — | Request-level observability for `gate` blocks. The agent HTTP proxy (`network/userspace_proxy.go`) already sees every L7 request via Host header routing. Add per-gate metrics: request count, latency histogram (p50/p95/p99), status code distribution, error rate. Emit as `derived/metric/gate/{name}/{metric}` facts on each proxy reconciliation cycle. `cca top gates` CLI command reads and displays metrics in real-time. `cca metric export` outputs Prometheus exposition format for external scraping. No kernel instrumentation needed — measured at the userspace proxy layer. |
| *(future)* BPF L7 Policy | — | eBPF-based L7 request filtering for HTTP traffic. tc BPF program inspects HTTP request headers (method, path) on `cca-net` bridge and enforces allow/deny rules compiled from DSL `firewall` blocks with L7 matchers: `firewall web-api { allow from backend method GET path "/api/*" }`. Compiler emits `derived/network/rule/{name}/l7/{index}` facts with method/path patterns. BPF program parses TCP payload for HTTP/1.1 request line, matches against BPF hash map of compiled rules, drops non-matching packets. Kernel 6.1+ (BPF packet parsing helpers). Complements existing L3/L4 identity-based policy with application-layer granularity. |

## Milestones

### Group — Security review (2026-11-03) — Phases 171–174, 176–182

An architecture review found holes that the threat model did not list, plus features marked done that never ran in production (AuthController from M156/Phase 58, store RBAC for agents from Phase 52c). Ordered by severity.

### Group — Secrets architecture — Phases 174, 176–179

Specification: `design/config-secrets.md` "M174 design" (decisions 1–7, A–C, R1–R8), Flow 27 and Flows 14/22 in `design/runtime-invariant-flows.md`, CLI in `design/cli-reference.md` "Secrets (M174)". Split 2026-11-06 into five releases. Order: delivery first (agents stop decrypting), then gate keys, then the fresh root key and key migration (needs every agent on delivery), then rotation, then tenant names (needs v2 envelopes for re-encryption).

- [x] Design direction reviewed 2026-11-05: points 1–4, 6, 7 approved; connection secrets as files only (point 5); control plane decrypts, agents receive authorized plaintext over mTLS
- [x] Open questions decided 2026-11-05: A built-in `default` tenant for unowned services; B every gate-serving agent gets the gate keys (residual risk documented); C `CCA_SECRET_TOKEN` one release as per-service opt-in via control-plane delivery
- [x] Second review 2026-11-06 (R1–R8): fresh root key, old master key only as control-plane legacy key; ownership and shares via CLI; `team/default` write scope; gate keys cached in tmpfs; event-driven retry with 5-minute fallback; delivery before `pulling`; measurable migration and retirement gates; v2 under legacy AAD first, canonical AAD after `migrate-names`

### M178 — Keyring Rotation

**Tier:** 0S · **Status:** released, 1 item(s) open

#### Phase 178 — Keyring Rotation (M178)

Released v1.77.0-beta; two items left. Placement (user decision 2026-11-30): the kill-at-each-step rotation tests run
before the secret work in M179 and M209. Restoring the `e2e-extended` schedule and the release-triggered
`upgrade-test` is a separate CI housekeeping item (`e2e.yml` on push came back with the 2026-11-30 CI change).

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
- [x] Placed: the single-node `cluster_test.sh` rotation is M333 (2026-12-20); the HA variant stays in the dedicated HA sessions (M180). Tests: kill at each step and restart; every secret readable; re-wrap leaves DEK/nonce/ciphertext/AAD byte-identical; CAS conflict retried; replicas read the same versions; old root key opens neither `root_check` nor any KEK (unit tests done); `cluster_test.sh` root key rotation (single node + HA) — HA run done by playbook (step 4), not yet automated in cluster_test.sh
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
- [ ] Restore the CI triggers removed in 606e0ef (`e2e.yml` push, `e2e-extended.yml` schedule, `upgrade-test.yml` release) when the e2e VM set returns to testbed-100.77 — status 2026-12-20: the `e2e.yml` push trigger is back (user decision 2026-11-30); the `e2e-extended.yml` nightly schedule stays off while testbed-100.77 also hosts the HA VM set, and `upgrade-test.yml` stays manual because it still targets the retired bare-metal environment (comments in both workflows)

### Group — OpenSpec pilot (before M179)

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

### M179 — Tenant-Scoped Secrets

**Tier:** 0S · **Status:** OpenSpec change open, 1/36 tasks done · **Change:** [tenant-scoped-secrets](openspec/changes/tenant-scoped-secrets/)

#### Phase 179 — Tenant-Scoped Secrets (M179)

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

### M180 — HA Correctness

**Tier:** 0S · **Status:** open, 1 of 17 items done; fencing on lease loss comes first (user, 2026-12-28)

#### Phase 180 — HA Correctness (M180)

**HA is tested in dedicated sessions** (user decision 2026-12-02): the hardware can't run the HA set at the same
time as E2E and the deploy testbed. HA items wait here for such a session and are never mixed into E2E or deploy
work.

- [ ] (from the M291 review, 2026-12-02) The ha-controlplane role runs setup.sh twice without showing its output
  (deploy/ansible/roles/ha-controlplane/tasks/main.yml:31, :189). Since M291 the roles open no firewall ports, so
  an HA host with ufw active gets neither rules nor the printed commands. The controlplane role shows them (M291
  D2).
- [ ] Leader election on an etcd lease (`GrantLease` exists) instead of wall-clock timestamps
- [ ] (found with M213, 2026-12-27, in the code and with a test, not on a cluster) During a change of leader two servers
  can give two services the same address: no controller write compares the leader lease (`controllers/leader.go`,
  `runner.go` `buildReconciliationTransaction`), and a key that did not exist at the read is not compared. The duplicate
  then stays. With nftables, two such services with the same port and backends make nft refuse the whole ruleset (`File
  exists`, seen with real nft): no node applies service changes any more, and after an agent start there are no service
  rules and init steps wait (M372). Older than M213. **Outstanding production
  limitation: to be fixed and verified before several servers run in production** (user 2026-12-27), in the next dedicated
  HA session, not in M372. Options: compare the lease in every controller write, or one shared fact per assignment
- [ ] (M377, user decision 2026-12-28) Handover between several servers on a real cluster after a normal stop of the leader, and with
  a hanging controller. M377's Go tests with two runners on one etcd and the testbed run with one server do not replace it.
- [ ] (M370, user decision 2026-12-28) Old and new servers together on a real cluster during an upgrade: drained and disabled nodes
  keep their state, get no instances and no secrets, and node commands are refused until every server is upgraded. So far
  tested in-process and with two servers on one etcd only.
- [ ] (found with M377, 2026-12-28, in the code) A leader that loses the leadership while it goes on running waits 10 s for its
  controllers; if one hangs, the process stays alive with it beside the new leader. M377 closes this for a stop only. A
  stop that arrives during those 10 s waits for their end. A hanging controller is also forgotten after them: if this
  server leads again and is stopped later, the lease is released although that controller may still run until the exit.
- [ ] (found with M377, 2026-12-28, read in the code and seen with a store that does not answer) A renewal has no time
  limit, and the etcd client no keep-alive. When etcd does not answer, a running leader hangs in the renewal and does not
  stop its controllers when its lease runs out. Same class as the entry above.
- [ ] Leader key revision compared in every controller transaction (fencing)
  The key to compare is `leader/controlplane/holder`: it is written only when leadership is taken, not on renewal, so its
  revision already is the term and no new counter is needed (code check 2026-12-27).
- [ ] Fencing also covers writes outside the runner's transaction (code check 2026-12-27): after a commit the storage,
  cloud load balancer, cloud route and cluster autoscale controllers call `Put` and `Delete` on the store directly
  (`controllers/storage.go`, `cloud_loadbalancer.go`, `cloud_routes.go`, `clusterscale.go`). A fence cannot undo a cloud
  or storage operation a former leader already started: decide how those stay safe (e.g. checked before the start,
  idempotent by name).
- [x] Multi-prefix controller scans read at one pinned revision — **M265**: one read-only transaction per reconcile (`ScanPrefixesAtOneRevision`), runner commit 36725fe (2026-12-09; same item, found again in the M262 testbed check)
- [ ] Controller snapshot reads across an etcd leader change (from M265 review round 1). clientv3 retries `Get` on `Unavailable` but not `Txn` (v3.7.2 retry.go). With multi-member etcd, a leader change during a read fails that reconcile attempt until the runner's back-off retries it. Measure how often this happens on HA etcd. If it matters, retry the read-only transaction whole in `EtcdStore` (safe: it writes nothing and keeps one revision).
- [ ] Persisted JWT signing keyring shared by API replicas; `token_use` claim separates user and workload tokens
- [ ] Integration test: deposed leader's transaction is rejected
- [ ] Node heartbeats on etcd leases (architecture review 2026-11-10): agents write `time.Now()` (`agent/telemetry.go` `WriteHeartbeat`) and `NodeFailureController` compares it with the control plane's clock (30 s timeout), so clock skew > 30 s marks a healthy node unreachable and triggers mass rescheduling. Use `PutWithLease` + TTL (key expiry = failure, etcd is the only clock)
  The same clock comparison runs on every node: `network.StaleNodes` (`network/node_staleness.go`, 30 s) compares other
  nodes' heartbeats with the agent's own clock, and the data plane and gate proxy then send them nothing. Both must
  change together (code check 2026-12-27).
- [ ] Fencing covers the `HARunner.stopControllers` timeout path: after 10 s it only logs "forcing stop" and clears its fields while the old runner's goroutines may still commit (architecture review 2026-11-10)
- [ ] Absence guards: a decision based on a missing key is CAS-protected only when the controller also writes that key; decide how transactions guard scanned prefixes (e.g. per-prefix revision compare) alongside the pinned-revision item; `maxInputKeyGuards` weakens guarding further (architecture review 2026-11-10)
- [ ] Read facts that decide something are not compared at commit (code check 2026-12-27): the runner guards only facts in
  the controller's own write domain (`appendInputKeyGuards`), so the scheduler can commit a placement on node state or
  capacity that changed after its read. Name the critical inputs per controller and guard those with `Preconditions`;
  metrics that change all the time stay unguarded.

### M181 — Store Access Isolation

**Tier:** 0S · **Status:** open, 0 of 11 items done

#### Phase 181 — Store Access Isolation (M181)

- [ ] Design doc: agent access to state (etcd roles vs API gateway)
- [ ] From M210 (user decision 2026-11-30): the service identity fact `observed/instance/{id}/service` stays
  node-writable until this milestone; the design closes it for a compromised node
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

### M182 — Security Defense in Depth

**Tier:** 0S · **Status:** open, 1 of 15 items done

#### Phase 182 — Security Defense in Depth (M182)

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

### M183 — eBPF Data Plane Correctness

**Tier:** 0S · **Status:** open, 6 of 18 items done

#### Phase 183 — eBPF Data Plane Correctness (M183)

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

### M184 — HA Control Plane Validation

**Tier:** 0S · **Status:** open, 1 of 10 items done

#### Phase 184 — HA Etcd Cluster Validation (M184)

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

### M185 — Etcd Backup & Restore

**Tier:** 0S · **Status:** no checklist yet

`cca backup create/restore`. Scheduled automatic backups. Retention policy. Point-in-time restore.

No checklist yet.

### M186 — Debug & Explain CLI

**Tier:** 1 · **Status:** no checklist yet

Existing: `cca describe` (service/node/instance/gate), `cca diff`, `cca events`. Remaining: `cca debug <service>` (one-shot health report: instances, probes, recent events, placement failures) and `cca explain <service>` (scheduler placement reasoning per node).

No checklist yet.

### M187 — Network Policy Egress Rules

**Tier:** 1 · **Status:** no checklist yet

`network_policy "name" { egress { to_cidr "10.0.0.0/8" port 443 } }`. nftables output chain. Default-deny egress when policy applies. DNS-based egress (`to_fqdn`). Depends: M168.

No checklist yet.

### M188 — Prometheus Metrics Gaps

**Tier:** 1 · **Status:** no checklist yet

Existing: `/metrics` in Prometheus format (`metrics/metrics.go`) with API, reconciliation (duration, changes, conflicts), activation, and node/service/instance gauges. Remaining: per-controller labels on reconciliation metrics, autoscaler decision metrics, instance counts by state, scrape config docs.

No checklist yet.

### M189 — Quota CLI

**Tier:** 1 · **Status:** no checklist yet

Existing: tenant `quota {}` DSL and `QuotaAdmission` (`tenant/quota.go`) blocking instance/volume admission, usage facts. Remaining: `cca quota list` / `cca quota describe <tenant>` showing limits vs usage.

No checklist yet.

### M190 — Persistent Volume Gaps

**Tier:** 1 · **Status:** no checklist yet

Existing: `volume` DSL (size, persistent, type, replicas), service volume mounts, per-ordinal stateful volumes (`controllers/stateful_volume.go`), LocalPath/NFS providers (M164). Remaining: scheduler volume locality (place instances on nodes holding their local volume), size enforcement/quota on local provisioner. Found 2026-11-06 (deploy runs 42254717859, 42263460802): the StorageController wrote `observed/volume/{name}/type` only when it created a volume, and `cca apply` writes facts one by one, so `pgdata` was created before its `type local` arrived and the agent used NFS; two Postgres instances shared one NFS data directory and corrupted it. Fixed: a missing observed type is now recorded from the desired type, and the agent falls back to the desired type until then. Still open: A desired/observed type mismatch must put the volume in an error state with the reason (data is not migrated), visible in `cca get volumes`.

No checklist yet.

### M191 — Multi-Port Service VIPs

**Tier:** 0S · **Status:** no checklist yet

Found during M170: `NetworkController` gives each service one VIP port (`servicePorts[svc][0]`), so `expose 8081` on a second port never reaches the data plane, although M124 claimed per-port VIPs. One VIP per service with every exposed port: `network/vip/service/{name}/port/{port}` (legacy single `port` key migrated), `ServiceVIPConfig.Ports`, nftables/iptables/eBPF dispatch per port, `/api/status` networking entry per port, cloud LB per-port config. E2E: whoami-multiport answers on 8081 through the VIP from every node (hard failure, not a warning). Design in `design/networking.md` first. Depends: M183 (eBPF data plane).

No checklist yet.

### M192 — Service Mesh via Groups

**Tier:** 2 · **Status:** no checklist yet

`mesh { mtls "strict" }` — compiler auto-adds proxy to service group. Proxy uses existing SPIFFE identity. Traffic metrics as derived facts. Uses group network sharing, not sidecar injection. Depends: M169.

No checklist yet.

### M193 — DSL Admission Policy Rules

**Tier:** 2 · **Status:** no checklist yet

`policy "no-latest" { on apply match { service where image =~ ":latest$" } deny "not allowed" }`. Mutating policies. Compiled into PolicyGate — no webhooks. Escape hatch: `validate_url` for external validation.

No checklist yet.

### M194 — Volume Snapshots

**Tier:** 2 · **Status:** no checklist yet

`cca volume snapshot create <service>`. Filesystem copy for local provisioner. Restore to new volume. Retention policy (count/age). Depends: M190.

No checklist yet.

### M195 — Distributed Tracing

**Tier:** 2 · **Status:** no checklist yet

OpenTelemetry trace propagation through controllers. OTLP export. Trace correlation: API request → controller → agent. `cca trace <request-id>`. Depends: M188.

No checklist yet.

### M196 — DSL Templates & Imports

**Tier:** 2 · **Status:** no checklist yet

`template "web-app" (image, port) { ... }`. `import "lib/common.cca"`. Pure substitution. Standard library at `stdlib/`. Reconsider first: Go templates + `.ccv` values already cover parameterization.

No checklist yet.

### M197 — eBPF Policy & nftables Elimination

**Tier:** 2 · **Status:** open, 0 of 10 items done

#### Phase 197 — eBPF Policy & nftables Elimination (M197)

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

### M198 — Multi-Cluster Service Discovery

**Tier:** 3 · **Status:** no checklist yet

`cca cluster register <remote>` links clusters. Services visible as `<svc>.<cluster>.svc.ccattler.global`. Cross-cluster health checking. Depends: M168, M154.

No checklist yet.

### M199 — Storage Plugin Interface

**Tier:** 3 · **Status:** no checklist yet

CSI-compatible plugin model. Driver registration and capability discovery. External provisioners (NFS, cloud block). Attach/detach lifecycle. Depends: M190.

No checklist yet.

### M200 — Custom Fact Types with Schema Validation

**Tier:** 3 · **Status:** no checklist yet

Schema at `meta/fact-type/{name}`. PolicyGate validates writes to `custom/{type}/`. `cca get <type>` auto-discovers. `cca describe fact-type`. No API group versioning — facts with optional schema.

No checklist yet.

### M201 — Controller SDK gRPC Transport

**Tier:** 3 · **Status:** no checklist yet

gRPC streaming for out-of-process controllers. `cca controller register --name X --address host:port`. Health check + auto-deregister. Builds on existing CustomController interface (M81).

No checklist yet.

### M202 — Controller Scaffolding CLI

**Tier:** 3 · **Status:** no checklist yet

`cca controller init <name>` scaffolds Go/Python project with gRPC client, reconciler stub, test harness. Working example included. Not an operator lifecycle manager. Depends: M201.

No checklist yet.

### M203 — Cluster Upgrade Controller

**Tier:** 3 · **Status:** no checklist yet

`cca upgrade plan/apply`. Rolling control-plane + agent upgrade. Drain → upgrade → re-enable node. Rollback on failure. Depends: M184, M185.

No checklist yet.

### M204 — Conformance Test Suite

**Tier:** 3 · **Status:** no checklist yet

100+ e2e test cases across all phases. `cca conformance run`. Test matrix: single/multi-node, HA, multi-tenant. Depends: all previous. Prefer growing it with each milestone over one big phase at the end.

No checklist yet.

### M205 — Airflow Triggerer & Observability

**Tier:** 3 · **Status:** open, 0 of 3 items done

#### Phase 205 — Airflow Triggerer & Observability (M205)

Future placeholder: additional Airflow services for full Helm chart parity.

- [ ] Triggerer service (deferrable operators, exec-based probes)
- [ ] StatsD metrics exporter sidecar
- [ ] Log groomer via existing logging DSL keyword

### Group — GitOps — Phases 206–207

Proposal: `design/chats/chat-03nov.md`. Git supplies desired-state inputs; policy, scheduling, execution and observation stay with CCattler. Ownership and prune come first because they also fix `cca apply` today. Numbers are out of priority order (added 2026-11-03 at the end of the sequence, after M205); renumber in the next priority pass.

### M206 — Apply Ownership & Prune

**Tier:** 2 · **Status:** open, 0 of 10 items done

#### Phase 206 — Apply Ownership & Prune (M206)

- [ ] Design as OpenSpec change `git-backed-configuration-sources` (see OpenSpec pilot; `design/gitops.md` only if the pilot is dropped): owner model, ownership keys, prune rules, conflict rules; cross-component flow in `design/runtime-invariant-flows.md`
- [ ] Decide how `intent/user/` overrides (`cca scale`) relate to an owner: kept as a separate layer or reverted by the owner
- [ ] Ownership facts per resource (e.g. `source/{owner}/owns/{kind}/{name}`), not per fact key; new root in `controllerOutputPrefixes`, store RBAC roles and `key-ownership-matrix.md`
- [ ] `cca apply` records owner `cli`; applying a resource owned by another owner is refused with the owner's name
- [ ] Prune: resources owned by this owner and missing from the applied set are deleted; generalize `collectRemovedGateFacts` to every resource kind
- [ ] Prune never runs on a partial or failed compile; an empty candidate is refused unless explicitly forced
- [ ] Per-resource atomic commit within the etcd operation limit: either enforce a maximum facts-per-resource or add staged generation and promotion for larger resources; source-wide application resumable and recorded by revision
- [ ] `cca diff` lists additions, changes, removals and ownership conflicts per resource
- [ ] Integration tests: remove a service from a directory → deleted; another owner's service untouched; repeated apply is a no-op
- [ ] From M230 (2026-12-07): pruning removes an invalid legacy service (a stored name with `/`, nested or colliding with another service's keys) while restoring or keeping the surviving service's facts, in either declaration order; tests for atomicity, idempotency and ownership; `cca diff` lists the removal explicitly. Until then M230 only reports such names at server start and refuses applies that write a colliding key

### M207 — Git Configuration Sources

**Tier:** 2 · **Status:** open, 0 of 9 items done

#### Phase 207 — Git Configuration Sources (M207)

- [ ] Design in the same OpenSpec change: source facts, lifecycle, status model, Git client choice (`git` binary vs Go library: air-gap and supply-chain impact)
- [ ] `cca source add/list/status/diff/sync/pause/resume/remove`; `design/cli-reference.md`
- [ ] Source reconciler under controller leadership: poll, resolve branch to SHA, fetch only the path, render values, compile, validate, apply through M206 as the source's owner
- [ ] Source identity: one service principal per source, grants scope what it may manage (e.g. one tenant); compiled facts go through the policy gate
- [ ] Safe fetch: allowed URL schemes and hosts, path traversal and symlink protection, size limits
- [ ] Credentials stored as CCattler secrets, never in URLs (depends: M174)
- [ ] Failure handling: fetch or compile failure keeps last good state, reports Failed, never prunes
- [ ] Status API: fetched revision, applied revision, sync status, last error; health reported separately from workload observations
- [ ] Integration tests with a local bare repository; e2e on the deploy cluster

### M208 — Cloud-Backed Cluster Autoscaling

**Tier:** 2 · **Status:** no checklist yet

Found in the 2026-11-03 external review: `ClusterAutoscaleController` exists but is wired only into `cca apply`/`cca run`, always with `infra.NewSimulatorInfraProvider`, and not into `cca server`. The real AWS/GCP/Azure adapters in `cloud/` implement `CloudProvider` (`CreateInstance`, `ListInstances`, ...), not the autoscaler's `infra.InfrastructureProvider` (`RequestNodeWithRequirements`, `RemoveNode`, `NodeCount`). Scope: adapter from `CloudProvider` to `InfrastructureProvider` (idempotent by request ID, instance template with join token and labels), wiring under controller leadership in `cca server` when `--cloud-provider` is set, scale-down only through drain, min/max node limits and cost guard, provider error and quota handling, simulator kept for tests. E2E against one real provider account. Depends: M171 (join token per node), M180 (leader fencing).

No checklist yet.

### M209 — Secret Name Migration

**Tier:** 0S · **Status:** OpenSpec change open, 0/12 tasks done · **Change:** [secret-name-migration](openspec/changes/secret-name-migration/)

#### Phase 209 — Secret Name Migration (M209)

Split from M179 on 2026-11-12; scheduled right after M179 (number chosen so nothing is renumbered). Draft: OpenSpec change [`openspec/changes/secret-name-migration/`](openspec/changes/secret-name-migration/), not yet reviewed.

- [ ] Independent review of the draft (`code-reviewer` + `security-audit`); findings recorded here
- [ ] `--plan` (cluster `secret.metadata.read`) and `--apply` writing `intent/secret_names/` (`cluster.admin` through apply) with preconditions and mapping validation
- [ ] `secret-name-migration` controller: phases 1, 2a, 2b; shares for other-tenant consumers; resume; audit
- [ ] Tests: every scenario in the change's spec.md; deploy cluster migration under traffic with 0 restarts

### M211 — Workload Identity & Safe Instance Creation

**Tier:** 0S · **Status:** open, 0 of 9 items done

#### Phase 211 — Workload Identity & Safe Instance Creation (M211)

Found during the M210 review (2026-11-12). Root cause, verified in code: (1) jobs (`controllers/job.go:139`) and stateful services (`controllers/instance.go:438`) both build instance IDs as `{name}-{n}` from user-chosen names, but services and jobs live in separate desired namespaces, so nothing ever compares their names; (2) controller `Change` has only put and delete (`controllers/controller.go:25`), so creating an instance overwrites an existing one silently — no create-only option like the keyring's transactions; (3) an instance's workload is the bare string `observed/instance/{id}/service` (a job writes its own name there), not a typed reference. Effect: job `victim` writes `victim-0` over stateful service `victim`'s instance (state back to `pending`, plus `job_owner`, which since M210 cuts its secrets); a job named like a service with secrets waits in `waiting-for-secrets` forever and holds a parallelism slot.

- [ ] Failing tests first: job named like a stateful service does not touch the service's instances; job named like a service is rejected at apply
- [ ] Apply rejects a name used by more than one workload kind (service, job, cronjob), checked against the configuration and the store; cronjob-generated job names cannot equal a service name
- [ ] Controller `Change` gains a create-only put (transaction compare: key absent); instance and job instance creation use it; a conflict is reported, never overwritten
- [ ] Typed workload reference for instances (`kind` + `name`) written by controllers only; delivery, agent and failure handling use it instead of the bare service string (also removes the node-writable identity used by delivery — coordinate with M181)
- [ ] Startup/lint listing of existing clusters that already have a cross-kind name collision
- [ ] (Added 2026-12-08 from the M296 security audit; user decision) The endpoint controller never routes a job instance through a same-named service's VIP. Today `buildDesiredEndpoints` (controllers/endpoint.go:107-150) checks only `fields["service"]` and the running state, not the job marker. Failing test first: a running job instance named like a service that exposes ports is not an endpoint of that service.
- [ ] (Added 2026-12-08 from the M296 patterns review; user decision) Secret delivery doesn't authorize a job instance from its service mapping before checking job identity. Today `checkInstanceIsServiceInstance` (security/secret_delivery.go:156-168) reads the mapping, then the marker, the order M296 D2 rejected: a job instance deleted between the two reads passes. The decision must use one store revision (M296 D2's compare-only transaction) or the typed workload reference above. Failing test first, with the deletion committed between the reads.
- [ ] Prove that a job can't inherit a same-named service's network or secret access, on top of M296 hiding such a job from team readers (M296 D9 handles reuse of an ID on the visibility side only).
- [ ] (Added 2026-12-09 from the M296 narrow review; user decision) Known workload-identity limits of M296's team watch, which exist since D9 and are not M296 fixes. A team stream that lags while a job reuses a deleted service instance's ID, and the job instance is deleted before the stream catches up, can forward the job's facts in two cases. Both come from D9 keeping the cached answer when a re-check finds no mapping.
  - **Narrow prefix:** a prefix such as `placement/` that never sees the instance's mapping deleted.
  - **Live ID:** a live service instance whose ID is taken over by a job.

  Removing the shared `{name}-{n}` ID namespace (above) removes both. The reviewer's tests are in `handoff/m296/review_r2fix_repro/zz_review_preexisting_test.go` and can serve as failing tests.

### M212 — Jobs Run on Real Agents

**Tier:** 0S · **Status:** open, 0 of 4 items done

#### Phase 212 — Jobs Run on Real Agents (M212)

Found during the M210 review (2026-11-12): agents read an instance's image only through `lookupServiceImageFromStore` (`agent/agent.go:1093`, `desired/service/{name}/image`); nothing in `agent/` reads `desired/job/{name}/image` or the job command. A job instance on a real agent therefore starts only with a same-named service's image and command, otherwise not at all. Simulator-only tests hid it.

- [ ] Failing test first: a job with no same-named service runs to completion on an agent (integration with the process or container runtime, not only the simulator)
- [ ] Agent resolves job instances (typed reference from M211) from `desired/job/{name}/…`: image, command, pull secret, completion reporting
- [ ] Deploy-cluster check: a one-shot job and a cronjob complete; add to the Deploy Testbed workloads
- [ ] Exempt job instances from Flow 33 (M238 review, B2): since M233/M238 the agent restarts every exited container in place and never publishes `failed` from an observation, so a job instance would loop forever; job instances must report terminal states (`succeeded`/`failed`) instead. Flow 21 in `design/runtime-invariant-flows.md` is stale on this

### M214 — Adversarial User Testing

**Tier:** 0S · **Status:** open, 3 of 14 items done

#### Phase 214 — Adversarial User Testing (M214)

User decision 2026-11-30: resume sessions 2–5; the replay script is not completion. Every confirmed finding becomes a
bug with a regression test.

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
- [x] `test/e2e/adversarial/`: confirmed misuse cases as a repeatable script run by the Deploy Testbed workflow (expected refusals asserted, not just "no crash") — 14 passed, 0 failed, 2 skipped (M217 known gaps) on m4800 deploy cluster (2026-11-14); the two gaps closed with M217 (released 2026-11-16), and no case in `test/e2e/adversarial/` is marked `known_failure` any more (checked 2026-12-20). Fixed: vmherd ssh requires single-string commands; CLI outputs `forbidden:` not HTTP status codes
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
| — | Stateful `ledger` (`stateful` in the config) got random instance IDs, not `ledger-0/1`; `describe` shows no stateful marker | admin `describe service ledger` | reproduced 2026-12-12 in M311's replay base run → **M313** (was: investigate first in M211) |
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

### M218 — CLI Remote Correctness

**Tier:** 0S · **Status:** open, 1 of 6 items done

#### Phase 218 — CLI Remote Correctness (M218)

Found in M214 run 1 (2026-11-12). The CLI behaves as if it ran on the control plane.

- [ ] `cca apply` with a remote context uses `POST /api/apply` (authz, policy gate) instead of a silent local simulation; the local simulation only with an explicit `--simulate`
- [ ] `cca whoami` reads the current context (server, user, token expiry)
- [ ] `get secrets` and `secret list` agree
- [ ] Local-only commands (`token`, `root-key-status`, `rotate-root-key`, `generate-root-key`) say "run on a control-plane node" instead of raw etcd errors
- [ ] Reproduce and fix or reject: `--team` filter, `readiness` needing `go.mod`, `images pull` 403 message, `*_CMD` redaction rule, `audit --denied`
- [x] `cca user delete` must also delete `auth/grant/user/{name}/*` facts — already done in M216: `cca user delete` calls `DELETE /api/user`, which removes grants and the inline role in one transaction (`collectUserDeleteOperations`, verified 2026-11-14). Only the original SA-H1 race remains (a grant written between the scan and the transaction)

### M229 — Specs Baseline

**Tier:** 0S · **Status:** no checklist yet

Behaviour described in `design/` moves into OpenSpec specs, one capability per change (`baseline-<capability>`): authorization and authentication first, then secrets, scheduling and placement, networking, storage, the DSL. Each requirement names the test that proves it; missing tests become tasks. Architecture stays in `design/`, history (investigations, plans, milestone notes) is not transferred; transferred text in `design/` becomes a link. Done when every capability has a main spec in `openspec/specs/`.

No checklist yet.

### M237 — Instance Keeps Its IP Across In-Place Restarts

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 237 — Instance Keeps Its IP Across In-Place Restarts (M237)

Split from M233 (user decision 2026-11-16). Today every in-place restart runs `ContainerdRuntime.Start` → `Stop` → CNI teardown → new network namespace → new IP from `host-local`, so endpoints, VIP backends and eBPF identity entries churn and messages refer to old IPs. Wanted: as with Kubernetes' pod sandbox, an instance's network namespace and CNI attachment outlive its container; an in-place restart reuses them and only removing the instance tears them down. Failure cases to design: namespace left behind after an agent crash, removal during a back-off, CNI state after a node reboot. To be proposed as an OpenSpec change when work starts.

### M240 — Log Reads Load Whole Files Into Memory

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 240 — Log Reads Load Whole Files Into Memory (M240, bug)

Found in the M238 security audit (2026-11-17), pre-existing. The containerd runtime's `newStaticLogReader` (runtime/containerd.go) reads an instance's whole log file into memory for every `cca logs` request, and containerd container logs have no size cap (`max-size` is set only for the nerdctl runtime, runtime/container.go). Any workload can write a large log; a principal with cluster-scope `workload.read` repeating log requests can push the agent toward running out of memory. `seekToTailLines` reads one byte per seek for a large `--tail`. Wanted: read the tail in blocks from the end with a cap on the bytes returned, and a size limit with rotation for containerd logs (the M234 previous-run rotation stays). To be proposed as an OpenSpec change when work starts.

### M242 — Names the DSL Accepts Are Refused Elsewhere

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 242 — Names the DSL Accepts Are Refused Elsewhere (M242, bug)

Found in the M238 reviews (2026-11-17), verified in the code, not yet run end to end. DSL identifiers may contain `.`, `:`, `_`, uppercase and any Unicode letter (lang/lexer.go), job names may be quoted strings and service names hierarchical (`team/db`, parser.go); stateful and job instance IDs are built as `<name>-<N>`. Other components accept far less:
- secret delivery refuses any instance ID that is not a lowercase DNS label (`authorizeNodeForInstance` → `types.ValidateResourceName`, security/secret_delivery.go): a stateful service or job named e.g. `db.migrate` or `web_api` that uses secrets would never get them
- containerd identifiers (`cca-<id>`) refuse `:`, non-ASCII and some leading characters
- the log paths accept a different set again (`runtime.InstanceIDPattern`, M238)
Wanted: one rule for names that become instance IDs and runtime identifiers, enforced when a configuration is applied (a clear error instead of a later refusal), with the components checking against the same rule. Relates to M230 (hierarchical service names). To be proposed as an OpenSpec change; first reproduce the secret-delivery refusal on the testbed.

### M244 — Apply Never Removes Fields Deleted From a Configuration

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 244 — Apply Never Removes Fields Deleted From a Configuration (M244, bug)

Found in M241 rework 2d (2026-11-18), verified in the code and reproduced on the deploy testbed, pre-existing. `lang.WriteCompiledFacts` (used by local apply and both API apply paths) writes the compiled facts and deletes only stored gate facts the new compile no longer produces (`collectRemovedGateFacts`, M176). For services, jobs and everything else apply only merges, so a field removed from a configuration keeps its stored value. Testbed: `m241roll` applied with `expose 8080` and `update { max_unavailable 1 }`, then applied again without both: `cca describe service` still shows `Ports: 80, 8080` and `Max unavailable: 1`. Effects: removed env vars, ports, probes, resources, update fields, mounts and grants stay active; `cca diff` reports `0 deleted`; M241's pacing defaults (D12/D14) never return for a service applied earlier with an `update` block. Wanted: apply replaces each declared entity's compiler-owned desired facts, like gates (removals authorized as M219 does), never deleting keys other components write under the same prefix (e.g. `desired/service/{svc}/image` written by a rollback, secret generations); `cca diff` shows the deletions. To be proposed as an OpenSpec change; needs the list of compiler-owned vs controller-owned keys per prefix first.

### M245 — A Full Per-Node Service Reads as a Capacity Shortage

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 245 — A Full Per-Node Service Reads as a Capacity Shortage (M245, bug)

Found in M241 rework 2e (2026-11-18), verified in the code, pre-existing. When the per-node filter (`filterOutNodesAlreadyHostingService`, scheduler/scheduler.go) leaves no candidate because every matching node already hosts the service, `classifyUnplacedReason` falls through to `insufficient_capacity`. The cluster-scale controller counts that reason as demand (`filterInsufficientCapacityDemand`, controllers/clusterscale.go) and asks for a node, and the rollout reason and M241's deadline rollback quote a capacity stall that does not exist. Wanted: a distinct unplaced reason (e.g. `node_already_hosts_service`) that cluster scaling ignores, shown in `cca describe` and the rollout reason; tests for a per-node service whose count exceeds its matching nodes. To be proposed as an OpenSpec change.

### M247 — Drain Ignores the Budget of Per-Node Services

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 247 — Drain Ignores the Budget of Per-Node Services (M247, bug)

Found in the M241 round-5 decision review (2026-11-18), verified in the code, pre-existing. The drain controller's budget check (controllers/drain.go ~:301, `parseDesiredInstanceCounts`) reads `desired/service/{svc}/instances`, which a per-node service without `instances` does not have (0), so `max_unavailable` never blocks a drain (`min_available` still works). Open question before a fix: should a drain evict per-node instances at all (they cannot be rescheduled elsewhere; `kubectl drain --ignore-daemonsets` skips DaemonSet pods, Nomad and ECS drain system/daemon work last), and does a draining node count in the expected count? To be proposed as an OpenSpec change with that decision.

### M249 — `cca login --token` Cannot Reach a TLS Server

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 249 — `cca login --token` Cannot Reach a TLS Server (M249, bug)

Found testing the install docs (2026-11-19), reproduced on 192.168.100.99. `cca login 127.0.0.1:9770 --token <jwt>` prints `cannot connect to 127.0.0.1:9770 — is the server running?` while the server runs; the same token works with `CCA_TOKEN=<jwt> cca status` and with `curl --cacert /etc/ccattler/pki/ca.pem`. Cause: `validateAndStoreCredential` (cmd/cca/command_login.go) uses `buildBearerTokenHTTPClient` (cmd/cca/helpers.go), whose transport is `http.DefaultTransport`, so the cluster CA is not trusted; the TLS error is replaced by the generic message. Wanted: login uses the same CA discovery as other commands (and a `--ca-cert` flag), stores the CA with the context, and prints the real error. Until then the install docs use `CCA_TOKEN`. To be proposed as an OpenSpec change.

### M250 — Subcommands Read `--help` as an Argument

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 250 — Subcommands Read `--help` as an Argument (M250, bug)

Found testing the install docs on a fresh Debian 13 host (192.168.100.99, 2026-11-19), reproduced there. `cca user create --help` → `API error: invalid user name: resource name "--help" is invalid`; `cca user token --help` → `user not found: --help`; `cca login --help` → `cannot fetch OIDC config from --help`. The hand-written argument loops in `cmd/cca/command_user.go` (`executeUserCreate`, `executeUserCreateToken`) and `cmd/cca/command_login.go` (`executeLoginCommand`) take the first unknown argument as the name or server. Wanted: `--help`/`-h` prints usage on every subcommand, unknown flags are refused (as M227 did for server, agent and init), and a test walks every subcommand with `--help`. To be proposed as an OpenSpec change.

### M251 — Host Preflight Checks

**Tier:** 1 · **Status:** no checklist yet

`cca preflight` checks a host before setup and lists every problem at once with its fix, like `kubeadm init phase preflight`: root or sudo, container runtime running, CNI plugins, etcd (control plane), nft or iptables, `br_netfilter` and IP forwarding, free ports (9770, 2379, 15353, 4789/udp), RAM and CPU minimums. `cca init` and `setup.sh` run it first. Found testing the install docs on a fresh Debian 13 host (2026-11-19), where each missing piece surfaced only when a later step failed.

No checklist yet.

### M252 — Short Image Names Do Not Pull

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 252 — Short Image Names Do Not Pull (M252, bug)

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

### M253 — The Lima Demo Never Delivers Secrets

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 253 — The Lima Demo Never Delivers Secrets (M253, bug)

Found in the M248 code review (2026-11-20), verified in the code, not yet run. `deploy/lima/lima-deploy.yml` builds its own PKI with openssl and writes its own single-node units instead of using `cca init` + `setup.sh`. It has the same symptom as M248 for two reasons:
- its `cca-agent` unit (~:363) has no `--api-server`, and no `cca join` saved an address, so secret delivery is off
- its node certificate has `CN=cca-ctrl` (~:255), while the agent runs as `--node-id node-1`; the API takes the node principal from the CN (`node:cca-ctrl`), so even with an address, delivery for instances placed on `node-1` would be refused

Wanted: the Lima playbook delegates PKI and units to `cca init` + `setup.sh` (as the Ansible control-plane role does; no second copy of the setup), so it gets M248's fix and the same certificate identity; a by-hand check that a service with a secret starts in the Lima VM. `TestShippedUnitFilesPassOnlyKnownFlags` already parses its unit and keeps passing. To be proposed as an OpenSpec change; first run the Lima demo and confirm the `secret delivery not configured` log line.

### M255 — Image Signature Verification

**Tier:** 1 · **Status:** open, no checklist items

#### Phase 255 — Image Signature Verification (M255, feature)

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

### M256 — Zone-Spread Placement Picks the Wrong Node

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 256 — Zone-Spread Placement Picks the Wrong Node (M256, bug)

Found in the data-structures review (2026-11-23), verified in the code. `NodeCapacityCache.BestNodeInZones` (`scheduler/cache.go:48-64`) walks the heap's backing array and returns the first entry in an allowed zone. A heap's array is ordered only at index 0, so the result is often not the least-loaded node in the allowed zones, although its comment says it is. When no node in an allowed zone is left in the heap, it falls back to the overall best node, which can be in a zone already over `zoneMaxSkew`. The zone limit is then broken silently.

How others do it: kube-scheduler's `PodTopologySpread` filters out nodes in a zone over the skew before scoring, and leaves the pod pending rather than break `maxSkew` (for `whenUnsatisfiable: DoNotSchedule`).

Wanted:
- Choose the minimum among nodes in the allowed zones, using the same order as the heap (`nodeSelectionHeap.Less`). That is a linear scan, or per-zone heaps if benchmarks show the need.
- With no node in an allowed zone, leave the instance unplaced with a typed reason instead of falling back.
- Tests: several nodes per zone with differing loads, and the case where the allowed zones are full.

Folded in (same review): `selectLeastLoadedNode` (`scheduler/scheduler.go:1386-1391`) builds a heap to read one minimum. That is O(n) plus allocation, not the O(log n) its comment claims; replace it with a linear minimum scan. To be proposed as an OpenSpec change.

### M257 — Vertical Autoscaler Percentile Counts Reconciles, Not Time

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 257 — Vertical Autoscaler Percentile Counts Reconciles, Not Time (M257, bug)

Found in the data-structures review (2026-11-23), verified in the code. `recordVerticalMetricSamples` (`controllers/autoscale.go:339-351`) appends one sample per service and resource on every reconcile, and reconciles are event-driven: any watched fact change runs one. So the 5-minute window holds as many copies of the same metric reading as there were reconciles, and `computeP95FromSamples` (`:450`) returns a percentile weighted by cluster activity, not by time. A burst of unrelated changes floods the window with the current reading and shifts the recommendation. The window size grows with the reconcile rate, and every cycle sorts it (`sort.Ints`, O(n log n)).

The horizontal autoscaler is not affected: its stabilization takes the maximum or minimum of recommendations over the window, which does not depend on how often it runs.

How others do it: the Kubernetes Vertical Pod Autoscaler samples usage at a fixed interval (default 1 minute) into decaying histograms, so every period counts once.

Wanted: a sample is added only when the metric fact changes (its revision or reported timestamp), or once per fixed interval. The percentile is then over time-spaced samples. The `0.95` literal becomes a named constant. A test shows that extra reconciles with no new metric do not change the recommendation.

Folded in (same review, determinism rule): `topologicalSort` (`controllers/topological_sort.go:27-37`) builds the list of dependents while iterating a map, so two controllers that depend on the same one come out in either order between runs; sort the dependents before queuing them. To be proposed as an OpenSpec change.

### M258 — Placement Ignores Priority Order

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 258 — Placement Ignores Priority Order (M258, bug)

Found in the M243 round-2 review (2026-11-23), verified in the code. `placeUngroupedInstances` (`scheduler/scheduler.go:1047`) places services in name order (`sortedServiceNames`), not by priority. After a preemption, the victim's replacement is placed in the same or next cycle and can take the room freed for the higher-priority requester. The requester stays unplaced and preempts again, so one requester can stop several lower-priority instances before it places. The reviewer's integration probe did this in 1 of 3 runs. `TestPriorityPreemptionLifecycle` asserts only that a background instance was preempted, never that the critical one is placed or that preemption stops.

Also, grouped requesters (`placeOneGroup`, `:2002`) need the group's combined request on one node, while preemption (M243 D12) checks a single instance, so a group member can trigger a stop that does not let the group place.

How others do it: kube-scheduler's queue pops pods by priority, and a preemptor gets `nominatedNodeName`. Lower-priority pods are not placed into room reserved for a nominated pod.

Wanted:
- Placement in priority order (then name), or a nominated-node reservation that lower priorities respect.
- Preemption for groups checks the group's combined request.
- The lifecycle test asserts that the critical instance is placed and that the preemption count stops growing.

To be proposed as an OpenSpec change.

### M259 — Code Rules Checked in CI

**Tier:** 1 · **Status:** open, no checklist items

#### Phase 259 — Code Rules Checked in CI (M259)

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

### M261 — Error Status and Unplaced Reason Shown Wrongly

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 261 — Error Status and Unplaced Reason Shown Wrongly (M261, bug)

Found in the M243 testbed run (2026-11-23).
- **Wrong status code:** an apply refused for a schema error (`memory "512MB" cannot be read`) comes back from the API as HTTP 403, which means forbidden. It is a bad request and should be 400 or 422.
- **Unplaced reason not shown:** `cca describe service` shows a pending instance with an empty REASON column. The scheduler's `derived/scheduler/unplaced/{id}/reason` (for example `insufficient_capacity`) is visible only inside a rollout reason or through `cca watch`.
- **Seen again 2026-12-14 (Deploy Testbed 49372633983, M312):** nginx ×2 and wordpress ×1 stay `pending` with
  no node on a full deploy cluster; `cca get instances` and `cca describe service` show REASON `-` and AGE
  `<unknown>`.
- **Same on a single host (v1.95.0-beta on 192.168.100.99, 2026-11-23):** `memory 4Gi` on a 1.2 GiB node and `cpu 100` stay `pending`; `cca status`, `cca describe service` and `cca get instances` all show no reason, and AGE is `<unknown>` for a pending instance. The v1.94 changelog says the reason shows "in rollout reasons and `cca status`"; `cca status` shows it only through a rollout's state, not for a plain pending instance.

Wanted: schema errors answer 400 or 422 with the message, and `cca status`, `cca describe service` and `cca get instances` show each unplaced instance's reason; a pending instance shows its age. To be proposed as an OpenSpec change.

### M263 — A Service Without `instances` Gets Zero Silently

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 263 — A Service Without `instances` Gets Zero Silently (M263, bug)

Found testing v1.95.0-beta on 192.168.100.99 (2026-11-23), verified in the code. A service declared without `instances` compiles to `desired/service/{name}/instances = 0` (`lang/compiler.go`, the zero value of `ServiceDecl.Instances`), so it never starts. `cca apply` says nothing, and `cca describe service` shows the event `service … scaled to 0 instances`. The DSL reference does not state a default. Kubernetes defaults a Deployment's `replicas` to 1; Nomad defaults a group's `count` to 1.

Wanted: an omitted `instances` means 1 (an explicit `instances 0` stays 0), stated in the DSL reference; `cca lint` and `cca apply` say nothing for the default. BREAKING for configurations that relied on the omission meaning 0 (check the fixtures and examples). Tests on the compiled facts with and without `instances`. To be proposed as an OpenSpec change.

### M264 — Install Docs: Upgrade Step and One Path

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 264 — Install Docs Have No Upgrade Step and Bury the Main Path (M264, docs)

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

**Extended 2026-12-23** after an external user's feedback ("very confusing", "I would add more examples/use-cases that
are easy to deploy and play with", "feels just like a k8s with a different syntax"). Their working setup used
`cca init` → `setup.sh` → start the services, the path this milestone puts first.
- [ ] Gates work on a cluster set up by hand: `setup.sh` writes an agent unit without `--proxy`, and the guide has no
  step for it (the user's Ansible role edits the unit). Decide with the user: a `cca init` flag or a documented step.
- [ ] Four or five small examples, each with its command, expected output and clean-up, run on a real cluster before
  release. The first: three nginx instances behind a gate, opened from another machine. Clean-up needs M345; until then
  `cca scale <service> 0`.
- [ ] Getting Started shows early what CCattler does differently from Kubernetes, with something the reader can run.
- [ ] A simulated run, a run without a cluster and a real cluster are separate paths, so a reader follows only one.

### M268 — Docs State What Is Done

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 268 — Docs State What Is Done (M268, docs)

Found 2026-11-23: two of three external reviews, and the stop-time review check twice, read open milestones (M265, M266, M267) as completed, because the milestone table's text is changelog prose written in the past tense for `release.sh`, and the table mixes released and open rows without a status. One review also found the security model naming M181 as the fix for store isolation while M181 is open, and asked the security docs to separate implemented, tested, partly implemented, planned and accepted risk.

Wanted: a Status column in the milestone table (`open`, `in progress`, `released vX.Y.Z`), which `release.sh` sets on release and checks (a release of a row not `in progress` fails); a test that every row has a status; the security model and threat model mark each control's status the same way, with a test that every control has one. To be proposed as an OpenSpec change.

### M269 — Reconciliation Consistency Contract

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 269 — Reconciliation Consistency Contract (M269)

From the external review of 2026-11-23 ("develop a formal reconciliation consistency contract") and this week's findings (M262, M265, M266, M267). Draft with current status per guarantee: [design/plans/reconciliation-consistency-contract.md](design/plans/reconciliation-consistency-contract.md). Guarantees C1 (one snapshot) and C4 (no unchanged writes) are M265 and M266; C3 (absence) and C6 (fencing) stay in M180; C8 (compaction) is tested in M304 (moved from M270, user decision 2026-12-10). This milestone writes the contract as a spec, adds declared read sets for the controllers that act on agent facts (C2), per-controller output caps and deferral metrics (C5), and a fairness test (C7). To be proposed as an OpenSpec change after M265 and M266.

### M270 — Real-Etcd System Tests

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 270 — Real-Etcd System Tests (M270)

From all three external reviews of 2026-11-23 and M243/M266 (the memory store hid write loops): unit and integration
tests run on `MemoryStore`, whose semantics differ from etcd.

User decision 2026-12-10: the store-level half moved to M304 (the real single-member etcd started by the tests, the
required `etcd_integration` check, transactions with unchanged puts, compare-and-swap conflicts, watch ordering with
concurrent writers, compaction and watch recovery with M269's C8, lease expiry). M304 proves each store meets its
contract; M270 proves the system behaves correctly when its components use the production store together. Wanted,
against a real etcd, reusing M304's etcd test setup (one harness, not a second one):
- Server restart recovery.
- Several controllers reconciling together.
- The full deploy → scale → update → rollback lifecycle test (from the Test gaps list).

To be proposed as an OpenSpec change, after M304.

### M271 — Control-Plane Outage Behaviour

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 271 — Control-Plane Outage Behaviour (M271)

From the external review of 2026-11-23 (etcd is the platform's database, message bus and coordination system): what happens when etcd or `cca server` is unavailable has never been tested end to end. Wanted, each proven on the deploy cluster with numbers in the run summary: with etcd stopped for 30 s and for 10 minutes, running containers keep running, VIP traffic keeps flowing on the existing data plane, agents neither stop nor restart workloads they cannot confirm, and after recovery (including a compacted watch revision) the cluster converges without churn; the same with a network partition of one worker. Gaps found become fixes in this milestone. Related: M184 (HA quorum and failover), M269 C8. To be proposed as an OpenSpec change.

### M272 — Scale Benchmark With a Write Budget

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 272 — Scale Benchmark With a Write Budget (M272)

From the external reviews of 2026-11-23: synthetic load tests exist (200 nodes / 5,000 workloads in memory), but nothing measures the real control plane at scale. Wanted: a repeatable benchmark (simulated agents against a real etcd and `cca server`) at 100, 1,000 and 10,000 instances and 10, 50 and 100 nodes, measuring etcd writes, watch events and revisions per second, reconcile latency per controller, scheduling throughput, and server memory and CPU; a written write budget (for example, at steady state no writes per running instance per second) checked by the benchmark; results stored per release. Depends on M266 (unchanged writes). To be proposed as an OpenSpec change.

Carried in from M175 (2026-12-20), both unblocked since M266 shipped:
- Audit controller read patterns: sequential `Get`s inside per-instance or per-node loops. Any change keeps revision
  guards and CAS.
- Measure etcd revision growth and the telemetry write rate before attributing the deploy cluster's 260 MB etcd
  database to anything; compaction and defragmentation are operations, not part of this fix.

### M273 — Zero-Gap Instance Moves

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 273 — Zero-Gap Instance Moves (M273)

User decision 2026-11-23 on M267 finding N1: M267 keeps in-place moves under the same instance ID (option A), which leave a short gap (one backend for a multi-instance service, a short outage for a single-instance one). Option C, this milestone: a move creates a new instance on the target, waits for it to run (and be ready), then stops the old one, as a rollout does (start new, then stop old). It keeps the one-ID/one-observed-record rule. Design questions: reuse the rollout controller or a move intent; how secrets, volumes and endpoints hand over; what happens when the new instance never becomes ready (cancel the move, keep the old one). Triage: [design/plans/review-triage-2026-11-23.md](design/plans/review-triage-2026-11-23.md). To be proposed as an OpenSpec change.

### M274 — Process Gates Enforced

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 274 — Process Gates Enforced (M274)

Decided 2026-11-23 (user), after reviewing an external "deterministic code factory" instruction pack whose own first limitation is that CLAUDE.md and rules steer the agent but enforce nothing. Several CCattler process rules exist only as instructions (CLAUDE.md, `openspec/config.yaml`). The same day, a YAML mistake in `openspec/config.yaml` silently dropped every proposal rule: the CLI only warned "ignoring this artifact's rules", and nothing failed.

Wanted, each as a CI check or a script gate with a test:
- **Specs validated in CI:** `openspec validate --strict` over every open change and the main specs (`openspec/specs/`); a required check.
- **Config parsed in CI:** a step that fails when the OpenSpec CLI reports an ignored or malformed rule in `openspec/config.yaml` (for example by running `openspec instructions <artifact> --json` for each artifact and failing on the warning).
- **Release needs its evidence:** `scripts/release.sh` refuses to release unless every task in the milestone's OpenSpec change is ticked and the change records its closing run ID(s), and each recorded run is a passing full Deploy Testbed run (`RUN_KIND: full`, read through `gh`) on the release commit or an ancestor; for M267-style decisions (two consecutive runs) the count comes from the change's tasks. A test for `release.sh` covers each refusal.

Not in scope: reviewer duties that need judgement (red tests confirmed on the base commit), code rules (M259). After M267 closes. To be proposed as an OpenSpec change.

### M276 — Security and Trust Proven by Evidence

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 276 — Security and Trust Proven by Evidence (M276)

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
- **Prerequisite: the agent keeps `CAP_SYS_PTRACE` until exec attribution is fixed** (user decision 2026-12-14, option B; found by the M311 round 2 security audit). When the exec output cap stops an exec, `selectExecTerminationSet` (`runtime/exec_termination.go:395`) never reads `snapshot.uncertain`. If the agent cannot inspect an older writer or the init, a pipe they share with the exec looks exclusive, and a newer writer outside the exec is killed too. The audit's scratch test killed processes 300 and 310 instead of only 300. With root and `CAP_SYS_PTRACE` the agent can always inspect them, so the defect cannot occur in today's deployment. It is not resolved, only excluded by the agent's privileges.
  1. `CAP_SYS_PTRACE` stays required by the current exec-termination implementation.
  2. No hardening recommendation, generated systemd configuration or benchmark result may propose dropping it until the attribution defect is fixed.
  3. The auditor's scenario becomes a failing test: when descriptor inspection is uncertain, the kill set must not expand. Process 300 may be killed; the unrelated process 310 must survive.
  4. Cleanup reports `incomplete` when pipe attribution cannot be established.
  5. The behaviour is verified under an agent configuration without `CAP_SYS_PTRACE`.
  - If another milestone proposes removing that capability before Phase 276, this fix moves forward as its prerequisite.
- **Disclosure process:** `SECURITY.md` (supported versions, how to report, response times), GitHub private vulnerability reporting turned on, fixes published as GitHub Security Advisories with CVE IDs.
- **Written security model, public:** a user-facing version of `design/security-model.md` and `threat-model.md` on the website, each control marked implemented, tested or planned.
- **Continuous fuzzing:** ClusterFuzzLite in GitHub Actions; OSS-Fuzz once adoption qualifies.
- **External review:** an independent audit or pentest once the above is in place. Funding routes: OSTIF, OpenSSF Alpha-Omega, Sovereign Tech Agency, or CNCF (Sandbox projects); firms such as Trail of Bits, NCC Group, Cure53, X41 and Ada Logics. The report and its fixes are published (procedure added 2026-11-24, user):
  1. **Contract:** the full report may be published after the fixes, and a retest of the fixes by the auditor is booked, with its result published too.
  2. **Fixes under coordinated disclosure:** the report stays private while critical and high findings are fixed, in a fixed window (30–90 days). Each finding becomes an OpenSpec change (bugs first), with a regression test that reproduces it and is named in the spec. Each vulnerability gets a GitHub Security Advisory with a CVE ID, published with the release that fixes it.
  3. **Publication:** the unedited report goes in `docs/security/audits/<year>-<firm>.pdf`, plus a findings table on the website's security page with the ID, severity, status (fixed in a version, accepted risk with its reason, or won't fix with its reason) and evidence (commit or PR, regression test, advisory, retest result). Findings are linked into the threat → control → test map, and the changelog names the finding IDs.

To be proposed as an OpenSpec change, right after M267 closes.

### M281 — The Testbed Load Balancer Forwards to Gates

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 281 — The Testbed Load Balancer Forwards to Gates (M281, testbed)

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

### M288 — A Changed Service Command Never Reaches Running Instances

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 288 — A Changed Service Command Never Reaches Running Instances (M288, bug)

Found on 2026-11-30 during M286 task 1.1 (Rocky 9.8 test host .108, single-host cluster on binary m286-7be4d51).
Milestone by user decision ("add bug milestone"). In the bugs-first queue after M263 (the other open bugs), before
M264 and M281.
- **Seen:** `cca apply` of the `netcheck` service with a changed `command` was accepted. `cca describe service
  netcheck` showed the new command, but the running instance kept the old one (same ID, 0 restarts, old output in
  its log). Only `cca restart <instance>` started it with the new command.
- **Cause, verified in the code:** the agent decides an in-place restart from the service config hash
  (`computeServiceConfigHash`, agent/agent.go:1655). That hash covers env vars, files, grants, connections, the
  pull secret and secret generations, but not the command. An image change rolls out through the rollout
  controller instead. The command is read only when an instance starts (`lookupServiceCommandFromStore`,
  agent/agent.go:1433).
- **Wanted:** a changed command reaches running instances progressively, like other configuration changes (M239:
  start new, then stop old, within the service's rollout limits). A failing test comes first.
- **Also wanted:** the proposal lists every other service field that is read only at start and is missing from both
  the hash and the rollout trigger (for example resources, exposed ports, init steps, probes), each verified in the
  code, and decides with the user which ones this milestone covers.

To be proposed as an OpenSpec change.

### M289 — Clusters Set Up by Hand Have No Overlay Between Nodes

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 289 — Clusters Set Up by Hand Have No Overlay Between Nodes (M289, bug)

Found on 2026-11-30 in M286 task 3.2: the two-node check with Rocky .108 as the control plane and Debian .103 as a
worker, built by hand per the install guide on binary m286-c9e48d1. Milestone by user decision (2026-12-01).
- **Seen:** both nodes' agents gave out container IP 10.100.0.2, and each node's `cca0` held 10.100.0.1/16, the whole
  cluster CIDR. Neither node had `cca-vxlan0`.
- **Cause, verified in the code:**
  - The agent creates the VXLAN overlay and takes a node /24 only with `--network-mode vxlan`
    (cmd/cca/command_agent.go:197). The default `""` means local mode, a bridge only.
  - setup.sh's agent unit (cmd/cca/command_init.go) and the guide's worker unit (website/installation.md, "2. Worker
    hosts") don't pass the flag.
  - Ansible passes it only in the worker role's template (deploy/ansible/roles/worker/templates/cca-agent.service.j2:23,
    applied to `workers` only, site.yml:27-32).
- **To verify first:** whether the agent that setup.sh writes on an Ansible control-plane host also runs in local
  mode, and what that means for the deploy testbed's control-plane containers.
- **Wanted:**
  - a multi-node cluster built by hand gets per-node subnets and the overlay, with the same default on every path
    (setup.sh, the guide's worker unit, Ansible);
  - a failing test first;
  - a two-node check by hand that shows containers on different nodes reaching each other.
  - Then M286's open question (whether several nodes need firewalld masquerade or the ufw route rules on
    `cca-vxlan0`) can be answered.
- **Design question for the proposal:** should `vxlan` be the default whenever the agent joins a cluster, or should
  the generated units set it explicitly? Compare with flannel and k3s, where the overlay is the default.

To be proposed as an OpenSpec change.

### M290 — Cluster and VIP Ranges Are Never Checked for Overlap

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 290 — Cluster and VIP Ranges Are Never Checked for Overlap (M290, bug)

Found on 2026-11-30 during M286. Milestone by user decision (2026-12-01).
- **Seen, verified in the code:**
  - CLAUDE.md ("Network CIDRs") says `--cluster-cidr` and `--vip-cidr` must not overlap each other or the physical
    network, but nothing checks it: no overlap check exists in cmd/cca, network/ or agent/.
  - `cca init` doesn't even parse `--cluster-cidr`, so an unparsable value goes into setup.sh as given (M286 apply
    decision 2).
- **User question (2026-11-30): randomize the default range?** Recommended against it: Kubernetes and Docker use fixed
  defaults (kubeadm's service range 10.96.0.0/12; pod ranges chosen by the operator or the network plugin: flannel
  10.244.0.0/16, k3s 10.42.0.0/16), and Docker skips a subnet already routed on the host. Firewall rules, docs and
  support need a predictable range. The Ansible testbed already randomizes per deploy (group_vars/all.yml:59-65) to
  prove nothing is hard-coded.
- **Wanted:**
  - `cca init` (and `cca server` and `cca agent` at start) refuse a cluster or VIP range that doesn't parse, that
    overlaps the other range, or that overlaps a network on the host's interfaces or routes, naming both ranges;
  - failing tests first;
  - the proposal decides with the user whether `cca init` also offers the next free range (Docker-style).
- **Also closes a script injection found in the M286 review** (SA-L1 = CR-L1, LOW, operator input):
  - An unparsable `--cluster-cidr` ends up in setup.sh as given. A value with a newline and `FIREWALL_COMMANDS`
    ends the quoted heredoc, and the following text runs as root.
  - The same flag also reaches the unit heredoc (cmd/cca/command_init.go:687), and so does `--vip-cidr` (:657).
  - Refusing unparsable ranges covers both CIDR flags; the proposal also checks `--node-id`.

To be proposed as an OpenSpec change.

### M293 — Stateful Ordered-Startup Test Times Out Without a Code Change

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 293 — Stateful Ordered-Startup Test Times Out Without a Code Change (M293, test bug)

Found on 2026-12-02 in the "Test" workflow, run 46867919549 on d28e802.
- **Seen:** `TestStatefulServiceThreeInstancesOrderedStartup` (integration/stateful_test.go:59) timed out after 50 s
  waiting for "postgres-0 created". It is a race-detector run: `waitFor` scales 5 s by 5 for race and by 2 for CI.
- **Same code passed:** the only change since 3ce3331, whose Test run 46857414252 passed, is a tasks.md edit. So
  it failed without a code change, and by the CLAUDE.md rule that makes it a test bug, not to be rerun until green.
  It's the only Test failure among the last 30 runs.
- **Not yet known:**
  - whether the test is wrong (it uses `t.Parallel()`; the job log interleaves other tests' "postgres" output, with
    random IDs);
  - or whether the stateful controller sometimes never creates instance 0, which would be an intermittent product
    defect.
- **Wanted:** find which; a reliable reproduction (`go test -race -count=N -run …`) before any fix; never weaken the
  wait.
- **Seen again 2026-12-10 (M304 task 3.2, local):** in the tagged `go test -race -short -tags etcd_integration
  ./...` run, it timed out after 25 s waiting for "postgres-0 created". At the same time
  `TestSchedulerSnapshotReadSizeAtScale` was loading the CPU in the same package. The same code passed in the
  untagged run and in an earlier tagged run. It was recorded, not rerun. Log: the M304 scratchpad
  `m304-3.2-tagged.txt`.
- **Seen again 2026-12-12 (M311 task 3.2, local):** the tagged `go test -race -short -count=1 -tags
  etcd_integration ./...` run timed out after 25.06 s waiting for "postgres-0 created". M311 changes no controller,
  store, runtime or integration code. It was recorded, not rerun. Log: the M311 scratchpad `full-suite.log`.
- **Seen again 2026-12-14 (M312 push, CI):**
  - Test run 49366563811 on eb7cddd9 failed in "Test with race detector (with the etcd tier)": it timed out
    after 50.03 s waiting for "postgres-0 created".
  - Test run 49342201997 on d71575e3 passed. The only code change between the two is a test-only refactor in
    `integration/e2e_workflow_test.go`: one parse helper for the workflow files.
  - Recorded, not rerun.
- **Seen twice more on 2026-12-17 (push runs, CI),** both in "go test -race -short -count=1 -timeout=10m -tags
  etcd_integration ./...", both timing out waiting for "postgres-0 created":
  - Test run 50019526583 on d1bf705f, after 50.02 s. Test run 49901272382 on 9bcdb028 passed, and d1bf705f
    changes only milestones-archive.md.
  - Test run 50047197159 on 884fb4b8 (the M320 release push), after 50.01 s. Test run 50039223193 on 9a3367ac
    passed, and every file changed since then is Markdown or under `openspec/`.
  - No code change in either case. Recorded, not rerun.
- **Possibly the same defect as M313** (a stateful service can get random instance IDs). Both show a stateful
  service whose `{service}-0` instance never appears. If M313 is confirmed as a product race, this test may be
  catching it, not timing out because it is wrong. Settle this together when either is proposed.

To be proposed as an OpenSpec change.
- **Cause found (2026-12-24, main session): the same defect as M313.** The test stores the instance count before the `stateful` flag. A
  controller cycle in between creates three instances with random IDs, and `postgres-0` is never created. Forced, it gives this failure
  2 of 2; with the flag first, 20 of 20 pass. It is fixed and closed with M313
  ([tasks 0.3, 1.3, 2.2](openspec/changes/stateful-ids-from-first-apply/tasks.md)). The CI logs of the earlier failures could not be retrieved.

### M294 — The Worker Role Exposes the Join Token in Ansible Output and the Process List

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 294 — The Worker Role Exposes the Join Token in Ansible Output and the Process List (M294, bug)

Found on 2026-12-02 by the M291 security audit (out of M291's scope); verified in the code.
- **Seen, verified in the code:** `deploy/ansible/roles/worker/tasks/main.yml:20-37`:
  - "Create join token for this worker" registers `cca token create`'s output, and "Extract token value from
    output" keeps it in a fact. Neither task has `no_log`, so an `ansible-playbook -v` run prints the token
    (e2e-ha.yml runs with `-v`, and the repository's Actions logs are public).
  - "Join cluster via cca join" passes the token as a command argument, so other local users on the worker see it
    in the process list while `cca join` runs.
  - `cca join` accepts the token only as its second argument (`parseJoinCommandArgs`, cmd/cca/command_misc.go:186):
    no file, stdin or environment option.
- **What limits it:** the token is bound to the worker's node ID, lasts 15 minutes and is deleted at enrollment
  (`commitEnrollment`, design/graphs/AUTHN_GRAPH.md "EnrollNode"). A leaked token matters while it is unused:
  between creation and join, or for 15 minutes after a failed join. Then it can enroll that node ID with someone
  else's key.
- **Not checked:** whether any kept public log already shows a token (run 45442758269's log has no worker join
  lines).
- **Wanted (decided in the proposal):** the role never shows the token (`no_log` on the three tasks) and never puts
  it in an argument, which needs a way for `cca join` to read it other than argv; a failing check first.

In the bugs-first queue with the other open bugs (M288–M290, M293); its place there is the user's decision.
To be proposed as an OpenSpec change.

### M295 — Stateful Per-Ordinal DNS Names Never Resolve

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 295 — Stateful Per-Ordinal DNS Names Never Resolve (M295, bug)

Found on 2026-12-02 while planning M230 group 4b; verified in the code.
- **Seen:** the stateful DNS controller writes `network/dns/instance/{id}` = `{service}-{ordinal}.cca.local={ip}`
  (controllers/stateful_dns.go:108, :131). No code reads those facts: the DNS server tries the service VIP, then
  container hostnames (network/resolver.go:84, :94; NETWORK_GRAPH §4). NETWORK_GRAPH.md:828 says the DNS forwarder
  reads them; it does not. So `db-0.cca.local` answers NXDOMAIN for every stateful service.
- **Wanted (decided in the proposal):** per-ordinal names resolve, with a failing test first; the graph corrected.
  No nested form is needed: service names are one DNS label since the M230 revision of 2026-12-07.

User decision 2026-12-02 ("yes"): its own milestone, not part of M230. To be proposed as an OpenSpec change.

### M297 — Token Signing Key Test Fails Without a Code Change

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 297 — Token Signing Key Test Fails Without a Code Change (M297, test bug)

Found on 2026-12-07 during M230 task 11.4 (tasks.md 11.4 note).
- **Seen:** `TestTokenSigningKeyNeverExposed` (api/token_signing_confinement_test.go:161) failed once in
  `go test -race -count=1 ./api`. It passed in an isolated run with no code change and did not recur in the full
  `go test ./... -count=1` of task 11.8. By the CLAUDE.md rule it is a test bug, not to be rerun until green.
- **Not yet known:** whether the test is wrong (it searches responses and logs for encodings of a random key, so a
  random value can match unrelated output) or the key does leak sometimes, which would be a product defect.
- **Wanted:** find which; a reliable reproduction (`go test -race -count=N -run …`) before any fix; never weaken the
  check.

User decision 2026-12-07 (go on M230 round 2): filed like M293. To be proposed as an OpenSpec change.

### M299 — The Tenant Garbage Collector Is Documented but Never Runs

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 299 — The Tenant Garbage Collector Is Documented but Never Runs (M299, bug)

Found on 2026-12-08 during M296 task 5.1; verified in the code.
- **Seen:**
  - `tenant.NewGarbageCollector` (tenant/garbage_collector.go:37) has no caller outside tests.
  - Tenant deletion in production is `TenantLifecycle.DeleteTenant` (tenant/lifecycle.go:129).
  - design/multi-tenancy.md:29-33 describes garbage collection as a component that reads owners and stops before
    deleting on an error.
  - M296 kept the collector correct (`DeleteTenantResources` deletes each instance in one transaction) but did not
    decide its fate.
  - Fixed by M296 (D12, review round 1 finding 4): the collector's missing keys. It now selects an instance's keys
    with the selector instance GC and `/api/gc` share (`types.SelectInstanceKeys`), so it also deletes the
    `observed/instance/{id}` root, `network/allocation/{id}` and `placement/node/{node}/{id}`, in one fenced
    transaction per instance (`integration/TestInstanceDeletersRemoveTheSameKeys`).
- **Wanted (what remains):** only the wire-or-remove decision. Decide with the user to either wire the collector
  into `TenantLifecycle.DeleteTenant` (with failing tests for what tenant deletion must remove) or remove it with
  its tests, then make the docs match. CLAUDE.md's no-dead-code rule applies.

User decision 2026-12-08: separate from M296; `CollectTenantResources` is kept until then. To be proposed as an
OpenSpec change.

### M300 — Guide: Teams on One Cluster

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 300 — Guide: Teams on One Cluster (M300, docs)

Requested 2026-12-08, after checking what the docs say about tenants.
- **Seen:**
  - website/guides/multi-tenancy.md and design/multi-tenancy.md cover the `tenant` block, `owner`, quotas, fair
    scheduling, network policies, secrets, the lifecycle and visibility, in short snippets.
  - No user doc shows how a team member gets access: a user, then a direct capability grant such as
    `cca role grant <user> --capability workload.read --scope team/payments`.
  - No doc says that `/api/apply` checks every fact at cluster scope (api/server.go:825), so only cluster-scope
    principals can apply.
  - website/concepts/security.md shows role examples whose capability names (`service.read`) don't exist.
  - No worked example has two teams sharing a cluster.
- **Wanted:**
  - A guide, "Teams on one cluster", with a worked example. A platform admin creates `payments` and `frontend`
    tenants with quotas, applies services with `owner`, creates a user per team, and grants `workload.read` at
    `team/<name>` with direct capability grants. Then each member's `cca status`, `cca get` and `cca watch` show
    only their team's services.
  - The example also shows a quota refusal, and states plainly what a team can't do yet (apply: M301).
  - No roles until the authorization redesign decisions (D1-D6) are made.
  - Every command and output in the guide is run on the docs test host.
  - The security concept page's capability names are corrected.
  - M299's lifecycle wording and M296's visibility table are already handled in their own milestones.

To be proposed as an OpenSpec change.

### M301 — Teams Apply Their Own Services

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 301 — Teams Apply Their Own Services (M301, feature)

Requested 2026-12-08.
- **Seen:** `/api/apply` (both paths) authorizes every compiled fact at `security.ScopeCluster` (api/server.go:825).
  A `team/<name>` grant gives a read view only, so a cluster-scope principal applies configurations for every
  team.
- **Wanted:** a principal with a write grant at `team/<name>` can apply, change and remove services its tenant
  owns. It can't touch another tenant's or a platform service, or claim one by setting `owner`; cluster-level facts
  (tenants, quotas, nodes, gates, cloud) stay cluster-only. Failing tests first, and a security audit.
- **Depends on:** the authorization redesign decisions D1-D6 (project memory and
  design/plans/plan-authz-groups-direct-grants.md); probably M179 (tenant-scoped secrets) for services that use
  secrets. A feature, so it comes after the open bugs.

To be proposed as an OpenSpec change once D1-D6 are decided.

### M302 — Tenant Isolation Test Suite

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 302 — Tenant Isolation Test Suite (M302, tests)

Requested 2026-12-08 ("how are we going to test multitenancy and security between teams?").
- **Seen:**
  - Isolation is tested surface by surface: M230 and M296 API tests, the replay cases `audit-reader-own-tenant` and
    `team-reader-sees-only-owned-facts`, and the `reader-cannot-*` cases.
  - M296 adds an in-process canary matrix over every API route (design D8).
  - Missing on a real cluster: a two-team suite, data-plane isolation, and quotas through the API
    (`test/e2e/placement_test.sh` writes facts straight to etcd).
- **Wanted:**
  - A two-team replay suite with canary names (services, instances, jobs, secrets, volumes, gates, events), run in
    every full Deploy Testbed run. Each team's reader and the admin read every CLI surface; no other-team canary may
    appear, and the admin is the positive control.
  - Data plane: a team's instance can't reach another team's service unless a network policy allows it, and can't
    receive a secret granted only to another team's service.
  - Quotas and fair share checked through `cca apply`.
  - A write matrix once M301 lets teams apply.
- **Depends on:** M296 (the canary fixtures and route classification); M179 for tenant-scoped secret names.

To be proposed as an OpenSpec change.

### Group — Contract suites — Phases 306–309 (follow-ups to M304)

User decision 2026-12-10: M304 sets the rule (every replaceable component has one contract suite, run against every
production implementation, not only the test stand-in) and builds it for the state store. Each component below gets
its own milestone, with its own test environment and acceptance criteria; no universal harness across these
different interfaces. Common to all four:
- The list of implementations the suite runs comes from the component's registry or production wiring, never from a
  hand-kept list or a source grep; a new implementation without contract coverage fails CI (the M304 mechanism).
- The suite checks externally observable guarantees, not only that implementations agree: two can agree and both be
  wrong.
- Each is to be proposed as an OpenSpec change, scheduled by its dependencies and test infrastructure.

### M306 — Network Data Plane Contract Suite

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 306 — Network Data Plane Contract Suite (M306, tests)

`DataPlaneProvider` (`network/dataplane.go`, registry `network/dataplane_registry.go`): simulator, nftables, iptables
and eBPF (`ebpf` build tag); the shadow data plane compares two of them at run time. The kernel back ends need root,
a network namespace and the nft, iptables and BPF tooling, so the test environment is part of the proposal. Related:
M183 (eBPF data plane correctness).

### M307 — Storage Contract Suite

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 307 — Storage Contract Suite (M307, tests)

`StorageProvider` (`storage/storage.go`): simulator (`cca run`), local path and NFS. There is no registry: the agent
picks the provider in `cmd/cca/command_agent.go` (around line 609), so the proposal decides how the production wiring
supplies the authoritative list. NFS needs an NFS export in the test environment.

### M308 — Cloud Provider Contract Suite

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 308 — Cloud Provider Contract Suite (M308, tests)

`CloudProvider` (`cloud/cloud.go`, registry `cloud/registry.go`): simulator, AWS and GCP (`cloudprovider` build tag);
Azure is a stub. AWS already runs against the AWS emulator (M220, `aws-emulator.yml`); the GCP test environment is
an open question for the proposal.

### M309 — Key Provider Contract Suite

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 309 — Key Provider Contract Suite (M309, tests)

`KeyProvider` (`security/key_provider.go`): the local root key (`LocalKeyProvider`) and the cloud-backed providers
registered in `security/cloud_key_provider_registry.go` (`aws-kms`, `gcp-kms`). AWS KMS already runs against the
emulator (M220); GCP Cloud KMS needs its own environment.

### M313 — A Stateful Service Can Get Random Instance IDs

**Tier:** 0S · **Status:** code, review and cca-iso check done (2026-12-24), closing run open

#### Phase 313 — A Stateful Service Can Get Random Instance IDs (M313, bug)

Filed 2026-12-12 (user decision), from M311's replay base run on the deploy cluster (`dev` build of 8e96d3b).
- **Seen:** one apply created two services, each declared `stateful` with 1 instance. `adv-td-pay` got
  `adv-td-pay-0`, but `adv-td-front` got the random ID `9b02e45499`. Both had
  `desired/service/{name}/stateful = true` stored, and `describe service` showed the stateful defaults for both.
  The random-ID instance was not replaced in the next 6 minutes.
- **Seen before:** the M214 adversarial run found the same thing ("Stateful `ledger` … got random instance IDs",
  findings table above). It was marked "investigate first in M211" and never resolved.
- **Where to look:** the instance controller decides between ordinal and random IDs from
  `effective/service/{svc}/stateful` (`parseEffectiveServiceFacts`, INSTANCE_LIFECYCLE_GRAPH "Instance Creation"),
  not from the desired fact. The suspected cause is a cycle that saw the effective instance count before the
  effective stateful flag. That is to be established, not assumed.
- **Seen again and cause found (2026-12-24, main session, during M339's check):** on cca-iso the first apply of
  `airflow.cca` (2026-12-20) gave both stateful databases random IDs. The compiler lists `effective/service/{svc}/instances`
  (lang/compiler.go:345) before `effective/service/{svc}/stateful` (:388), the apply writes the facts one at a time (lang/compiler.go:1871), not in one
  transaction, and the instance controller created the instances in between (server log 17:50:41, same second). So a deploy
  check that expects `redis-0` (M316's, adapted in M336) can fail by chance. `cca restart` of the random ID
  gave `redis-0` on the same volume. Still to be proved by a failing test.
- **Wanted:** a stateful service's instances always get ordinal IDs, from its first apply, whatever order its
  effective facts arrive in. The failing test comes first.
- **Not this milestone:** M311 dropped `stateful` from its replay case to avoid this defect. That does not fix it
  (user decision 2026-12-12).
- **Order (user decision 2026-12-24):** ahead of the closing Deploy Testbed run of M339, M336, M335, M341 and M317. It was after
  M249 and M250 (user decision 2026-12-12).
- **Possibly the same defect as M293:** `TestStatefulServiceThreeInstancesOrderedStartup` intermittently never
  sees `postgres-0` created (seen 2026-12-02, 2026-12-10 and 2026-12-12). Check whether it catches this race before
  treating M293 as a test bug.

Change: [stateful-ids-from-first-apply](openspec/changes/stateful-ids-from-first-apply/); its tasks.md is the checklist.

### M314 — Cancelling an Exec on nerdctl Leaves Its Command Running

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 314 — Cancelling an Exec on nerdctl Leaves Its Command Running (M314, bug)

Filed 2026-12-14 (user decision, option A: a bug milestone, not backlog-only and not only an archived note). It
predates M311. M311's design deferred it explicitly to its own bug milestone (archived `design.md`, "Per runtime" and
Risks: "nerdctl cancellation stops only the client").
- **The bug:** on containerd, a cancelled exec is stopped: `ExecCapture` registers
  `context.AfterFunc(ctx, terminator.requestStop)` (`runtime/containerd.go:1031`). The nerdctl runtime's
  `ExecCapture` (`runtime/container.go:548`) calls `requestStop` only at the output limit (:571). On cancellation,
  `buildExecCommand`'s `Cancel` (:86) kills only the nerdctl client's process group on the host, and the command
  inside the container keeps running.
- **Reached by:**
  - an exec probe timeout: the probe runs `ExecCapture` under `context.WithTimeout` (`agent/probes.go:393`, :403);
  - a user cancelling `cca exec`, Ctrl-C included: the agent runs it with the request's context
    (`agent/debug_api.go:377`), which ends when the client goes away.
- **Impact:** every probe timeout can leave another process running in the container, so repeated probe intervals
  accumulate orphaned processes. A cancelled `cca exec` leaves its command running.
- **Who:** hosts on the nerdctl runtime, an officially supported runtime path: the fallback when the containerd
  socket is unavailable, and macOS hosts through Lima. The deploy cluster and e2e use containerd, so neither shows
  it. Being a fallback does not make it acceptable (user, 2026-12-14).
- **Wanted (user decision 2026-12-14):**
  - Cancellation propagates from the agent into the exec process inside the container, for exec probe timeouts and
    for user cancellation of `cca exec`, Ctrl-C included. Killing only the host-side nerdctl client is not enough.
  - Tests show that the container-side command and its attributable processes actually stop, and that repeated
    probe timeouts do not accumulate processes.
  - Tests also cover normal completion and the output limit, so the cancellation handling does not interfere with
    M311's termination behaviour.
- **Also in scope: four M311 Lows (user decision 2026-12-14, option B).** M314 reworks the same nerdctl
  terminator, sweep setup and abandon path. They are fixed, not only recorded, and the proposal, design and tasks
  name each one, so M314's review and verification cover them. Source: the M311 round 2 patterns review in the
  archived change's tasks.md.
  - **L3:** the magic number `2` for the /proc/uptime decimals (`runtime/exec_termination.go:137-138`) becomes a
    named constant, as CLAUDE.md requires.
  - **L5:** `TestContainerdCleanupNeverCompleteWithoutEOF` orders its steps with `time.Sleep`
    (`runtime/containerd_exec_cleanup_test.go:47`). If the goroutine is late, it passes without reaching the path
    it guards. The test is strengthened so it demonstrably exercises that path and cannot pass vacuously.
  - **L7:** the affected graphs match the implementation. `recordRuntimeProcess` and `runningRuntimeProcess` are
    missing today, and M311's review also named containerd's `Kill` step and `awaitOutputEnd`'s no-sequence branch.
  - **L8:** the affected code follows the documented style rules: test struct fields have comments, receivers
    are named after their type, and `execTerminationIdentity`'s capitalized fields are reviewed against the rules.
  - **Not reopened:** both L4 findings stay dropped, the `execProcessSweep` middleman (round 2) and the
    `workloadVisibility` naming (round 1, decided 2026-12-12).
- **Order (user decision 2026-12-14):** after bug bundle 3 (M249, M250), before M306–M309.

To be proposed as an OpenSpec change.

### M315 — Two-Volume Storage Test Compares Instances Outside Its Wait

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 315 — Two-Volume Storage Test Compares Instances Outside Its Wait (M315, test bug)

Found on 2026-12-16 in the "Test" workflow of the v1.116.0-beta release, run 49773185547 on 4171bc83.
- **Seen:** `TestMultipleServicesIndependentVolumes` (integration/storage_test.go:295) failed with "volumes should
  be attached to different instances". No Go file changed since e885d552, whose Test run 49369745976 passed, so by
  the CLAUDE.md rule it is a test bug: recorded, not rerun.
- **Seen before, never filed:** Test runs 41054779803 and 41086262726 (2026-10-30) and 43901620174 (2026-11-16),
  with the same message.
- **Defect in the test:** the `waitFor` at :283 waits only until both volumes read `attached`. The test then reads
  both volumes again and compares `Instance` outside the wait (:291–:295). This breaks the CLAUDE.md rule
  "Integration test assertions must be inside `waitFor`" and design/Anti-pattern.md.
- **Why there is a window (likely, not verified):** `types.WriteObservedVolume` (types/codec.go:490) writes a
  volume's keys one `Put` at a time, `state` before `node` and `instance`. A reader can see `attached` before the
  instance is written, so the two equal values were probably both empty.
- **Wanted (scope approved by the user 2026-12-16):**
  - Test-only: no production storage-controller change.
  - One `waitFor` condition holds all three: both volumes `attached`, both `Instance` values non-empty, and the
    two values different.
  - Both volumes read from one store revision where possible (`ScanPrefixesAtOneRevision`, store/store.go:149).
  - The corrected test passes against today's production code. If the full condition never converges, stop and
    investigate a possible product defect; never weaken the assertion.
  - The old test is not rerun hoping for green.
- **Recorded only, not in scope:** whether any production reader of `observed/volume/{name}/` acts wrongly
  during the window between `state` and `instance` (the write above). No such reader has been found.

User decision 2026-12-16 ("Decision: approved"): filed as a test-only bug milestone. User decision 2026-12-16
("Decision: M293 + M297 + M315 in bundle 10"): it ships in bug bundle 10, with its own scope unchanged. To be
proposed as an OpenSpec change.

### M317 — SSH Calls Inside Test Loops Skip Services

**Tier:** 0S · **Status:** OpenSpec change open, 12/15 tasks done · **Change:** [ssh-loops-reach-every-service](openspec/changes/ssh-loops-reach-every-service/)

#### Phase 317 — SSH Calls Inside Test Loops Skip Services (M317, testbed bug)

Found on 2026-12-16 while looking into the health check's Check 9; verified on the deploy VMs and in run logs.
- **Seen:** three test loops read their service list from stdin and call `ssh_vm` inside the loop. On VMs,
  `ssh_vm` is `vmherd ssh`; on bare metal it is plain `ssh`. Neither keeps the SSH call from reading stdin, so
  the first SSH call swallows the rest of the list and the loop ends.
  - `test/e2e/health_check.sh:418`: Check 9, endpoint reachability (input from `jq` at :442).
  - `test/e2e/cluster_test.sh:1217`: VIP reachability and DNS (`<<< "$VIP_SERVICES"` at :1260).
  - `test/e2e/cluster_test.sh:1298`: HTTP through the VIPs (`<<< "$VIP_SERVICES"` at :1351).
- **Probe:** a `while read` loop over three items that calls `vmherd ssh <deploy VM> -- true` printed only
  "reached: first" (2026-12-16, on cca-deploy-ctrl).
- **In real runs:**
  - Scheduled health check 49542785645 tested only `mariadb` in Check 9.
  - Push E2E run 49366563976 checked the VIP of `mariadb` only. Its HTTP check ran only against `nginx` and said
    "verified (1 services)"; whoami and wordpress were never reached.
  - M312's closing Deploy Testbed run 49369796679 checked the VIP of `metadata-db` only and its HTTP check only
    `tls-auto`, yet it logged "All service DNS names resolve correctly from all nodes".
- **Consequence:** the VIP, DNS and HTTP parts of earlier full Deploy Testbed runs are incomplete evidence. The
  cross-node whoami test and the WordPress checks are separate steps and still ran.
- **Wanted (scope set by the user 2026-12-16):**
  - The three loops are fixed so SSH cannot consume the loop's input, for both `vmherd ssh` and bare-metal `ssh`.
  - Regression tests prove that every service in each loop is reached, not only that the script exits 0. The SSH
    test double reads its stdin, reproducing the confirmed mechanism; a stub that never reads stdin is not enough.
  - The per-service checks and failure reporting stay as they are. A skipped check never counts as a pass.
  - A real testbed run shows Check 9, VIP reachability and DNS, and HTTP through the VIPs reaching several
    services.

User decision 2026-12-16 ("Decision: M317 goes directly after M316"): its own milestone, separate from M316. To
be proposed as an OpenSpec change.

**Change:** [openspec/changes/ssh-loops-reach-every-service/](openspec/changes/ssh-loops-reach-every-service/).
**Status:** approved for implementation (user decision 2026-12-20); in apply. No push or release authorized.

### M318 — Node Status Shows Every Node Empty

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 318 — Node Status Shows Every Node Empty (M318, bug)

Found on 2026-12-14 during M312; verified in the code on 2026-12-16.
- **Seen:** `observed/node/{id}/available/cpu` and `available/memory` are written once, when a node registers,
  with the node's full capacity (cmd/cca/command_agent.go:292, cmd/cca/helpers.go:290; also infra/simulator.go:67
  and chaos/chaos_cluster.go:172). Nothing updates them afterwards.
- **Placement is not affected:** the scheduler treats the stored value as total capacity and subtracts the
  placed instances itself (`buildAliveCandidateNodes`, scheduler/scheduler.go:1505).
- **What users see is wrong:**
  - `cca status` shows 0 used CPU and memory on every node (cmd/cca/command_status.go:600).
  - `cca describe node` and `cca get nodes` show all capacity available (command_status.go:1057, :1677).
  - The server's status line does the same (cmd/cca/command_server.go:1515).
- **Where it bit:** in Deploy Testbed run 49372633983 (M312), nginx and WordPress stayed pending on a full
  cluster, while the CLI showed every node with all its CPU and memory free.
- **Wanted (decided in the proposal):** the CLI and API show each node's real use. Options: compute use from
  placements the way the scheduler does, or rename the stored field so it says capacity. Either way the scheduler
  must not subtract use twice. A failing test first.

User decision 2026-12-16 ("yes, file M318 in bundle 7"): ships in bug bundle 7 with M245, M247 and M261. To be
proposed as an OpenSpec change.

### M319 — An Instance Shows `pulling` Long After Its Image Pull

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 319 — An Instance Shows `pulling` Long After Its Image Pull (M319, bug)

Found on 2026-12-16 during M316's apply (task 2.2). The test `TestAgentRefusesStartWhenVolumeMountPathUnresolved`
showed it; the rest comes from reading the code.
- **Seen:** `ensureImageAvailable` writes the state `pulling` before an image pull (agent/agent.go:858). After a
  successful pull, `clearPullStatusFromStore` (:914) deletes only `observed/instance/{id}/pull_status`. The next
  state write is `starting`, in `startInstanceAndPublishState`.
- **Consequence:** an instance held by a step after its pull stays `pulling` for as long as the hold lasts. The
  steps that hold it are init steps, the volume attach, a secret-mount error, and M316's mount-path refusal. Its
  status reason names the real cause. Init steps write no state of their own.
- **Not affected:** no controller replaces an instance for staying `pulling` (`types/state.go`,
  `controllers/job.go:266`).
- **Wanted:** to be scoped with the user. Start with a diagnosis of the instance lifecycle from the end of the pull
  to the start, and tests for each step that can hold the start.

User decision 2026-12-16 ("File the stale `pulling` state as a separate milestone … after M317"): its own
milestone. M316 does not change the start order (design.md of `agent-volumes-fail-closed`). The user named M318,
which bundle 7 already holds. To be proposed as an OpenSpec change.

### M321 — The Ansible Control-Plane Roles Run a Root Script From a Shared Temporary Path

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 321 — The Ansible Control-Plane Roles Run a Root Script From a Shared Temporary Path (M321, security bug)

Found on 2026-12-16 by M316's round-2 security audit (Opus high), and confirmed in the code by the main session.
It is not in M316's diff. Report: `/home/bozhan/ccattler-handoff/m316/m316-review-r2-security.md`.
- **Seen:** the `controlplane` and `ha-controlplane` roles run `cca init ... -o /tmp/cca-init` with
  `creates: /tmp/cca-init/setup.sh`, then run `/tmp/cca-init/setup.sh` as root
  (deploy/ansible/roles/controlplane/tasks/main.yml:5–17; ha-controlplane/tasks/main.yml:20–31 and 180–189).
- **What an unprivileged local user can do by creating `/tmp/cca-init` before the deploy:**
  - Plant `setup.sh`: Ansible skips `cca init` (`creates:`) and runs the planted script as root. This path is a
    code-path argument from the roles.
  - Own the directory, or plant files and symlinks in it:
    - `resolveInitOutputDirectory` keeps an existing directory's owner and mode (`os.MkdirAll`,
      cmd/cca/command_init.go:328).
    - `writeInitFile` (:586) uses `os.WriteFile`, which follows symlinks and keeps an existing file's mode.
    - The CA private keys and `secret-root.key` land in files the user can read, and the user can swap `setup.sh`
      or a key before it is installed.
    - The auditor reproduced this without root: a `setup.sh` symlink rewrote the victim file, and a planted 0644 key
      file ended up holding the CA private key.
- **Impact:** root code execution on the control-plane host, and disclosure or substitution of the cluster CA keys
  and the secret root key.
- **Until it is fixed (user, 2026-12-16):** do not run the Ansible control-plane deploy on a host where untrusted
  local users can create or change `/tmp/cca-init`.
- **Wanted (user decision 2026-12-16):**
  - the output directory is created safely;
  - its owner and permissions are checked;
  - a file left there beforehand is never executed when someone else controls it.
  - It stays separately identifiable from M322, even if they share a fix.

User decision 2026-12-16: a deployment security priority, queued together with M322. To be proposed as an OpenSpec
change, with a security audit.

### M322 — A Refused `cca init` Has Already Rewritten the CAs

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 322 — A Refused `cca init` Has Already Rewritten the CAs (M322, bug, investigation)

Found on 2026-12-16 during M316 task 7.2 on the docs test host (`tasks.md` of `agent-volumes-fail-closed`).
- **Seen:**
  - `cca init ... -o ~/cca-init`, into a directory from an earlier init, exited 1 with `secret root key
    .../secret-root.key already exists; it is never overwritten` (security/root_key.go:55).
  - Before that check it had rewritten every CA, key and certificate in the directory. `setup.sh` and the root key
    kept their old times.
  - `executeInitCommand` writes the CA and leaf files first and the secret keys after them
    (cmd/cca/command_init.go:297–308).
- **Consequence seen:** the old `setup.sh`, run afterwards by mistake, installed the new PKI under the running
  server. The CLI got `bad certificate`, the node became unreachable and its instances were replaced.
- **Wanted (user decision 2026-12-16):** a priority investigation with a security review that settles:
  - which files and keys a failed init changes;
  - the impact on running agents and clients;
  - recovery.
- It is queued with M321 and stays separately identifiable from it.

To be proposed as an OpenSpec change.

### M323 — Init Steps Run Without the Service's Volumes

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 323 — Init Steps Run Without the Service's Volumes (M323, bug)

Found on 2026-12-16 during M316's discovery, and verified in the code.
- **Seen:**
  - `ExecSpec` has no volume mounts (runtime/runtime.go:189).
  - The init spec is built without them (agent/init.go:221).
  - Init steps run before the volume attach (agent/agent.go:784; the attach is at :795).
- **Consequence:** an init step that prepares data on a volume path, such as a schema migration, writes it to a
  throwaway location instead of the volume. This breaks architectural rule 6 (init containers match main
  containers).
- **Wanted (user decision 2026-12-16):** a bug milestone of its own. Its tests show that init steps get the same
  volume mounts as the main container.

To be proposed as an OpenSpec change; priority still open.

### M324 — `cca apply` Accepts a Mount of an Undeclared Volume

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 324 — `cca apply` Accepts a Mount of an Undeclared Volume (M324, bug)

Found on 2026-12-16 during M316 task 7.2 on the docs test host.
- **Seen:**
  - Apply accepts a service that mounts a volume with no top-level `volume` declaration.
  - `compileServiceVolumeMountFacts` (lang/compiler.go:570) writes the mount without checking that the volume is
    declared.
  - On M316's code, the instance then waits indefinitely with a bare `waiting for volumes`, while
    `cca get volumes` shows nothing.
- **Wanted (user decision 2026-12-16):** apply rejects such a mount, with an error that names the volume.
- **Separate from M323.**

To be proposed as an OpenSpec change; priority still open.

### M325 — An Instance That Cannot Start Logs `starting instance` Every Second

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 325 — An Instance That Cannot Start Logs `starting instance` Every Second (M325, bug, observability)

Found on 2026-12-16 during M316 task 7.2.
- **Seen:** `agent/crash_loop_backoff.go:57` logs `starting instance` at INFO on every attempt. An instance held by
  M316's storage refusal logged it 72 times in 72 s, next to its single refusal warning.
- **Wanted (user decision 2026-12-16):** low priority, after M323 and M324. The line is logged when the state
  changes, not on every attempt.

To be proposed as an OpenSpec change.

### M327 — Post-Start Hook Test Checks the Hook Outside Its Wait

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 327 — Post-Start Hook Test Checks the Hook Outside Its Wait (M327, test bug)

Found on 2026-12-17 during M320's main-session verification (M320 tasks.md 7.1).
- **Seen:** `TestAgentPostStartHookExecutedAfterStart` (agent/agent_test.go:2439) failed in a `go test -race ./...`
  run on 8ffe74a7 with "expected post_start hook to be executed" (agent/agent_test.go:2472).
  - Alone with `-race` it passes 40 of 40 times, both on bad80bc0 (before M320) and on 8ffe74a7.
  - M320 changes nothing between `runtime.Start` and the hook (agent/agent.go:960–971).
- **Defect in the test:** the `waitFor` waits only until the simulator runtime reports the container running. The
  test then reads the exec calls outside the wait, while the agent runs the hook after `Start` returns. This
  breaks the CLAUDE.md rule "Integration test assertions must be inside `waitFor`".
- **Wanted (user decision 2026-12-17):** test-only. The check for the hook's exec call moves inside the wait
  condition. The old test is not rerun hoping for green.
- **Seen again 2026-12-20 in CI:**
  - Test run 50623423588 (step "Test with race detector (with the etcd tier)") failed on 02ddf6f6, M329's
    docs-only release record commit, with "expected post_start hook to be executed, got exec calls: []"
    (agent/agent_test.go:2473; the test now starts at :2440).
  - The same code passed Test 50619750492 on a9f4711a and Test 50622097916 on 94f2c6b6.
  - The failed run is kept as evidence and not rerun. Log: ~/ccattler-handoff/m329/test-50623423588-failed.log.
  - The agent calls the hook at agent/agent.go:978, after `runtime.Start` and `retryBridgeAttachmentIfNeeded`.
  - The `pre_stop` sibling test (:2427) needs no change: it waits for `stopped`, which the agent writes after the
    hook has run.
- **Acceptance (user decision 2026-12-20):** the corrected test fails when the post_start hook never executes,
  and passes only after the hook's exec call has been observed. No production-code change.

User decision 2026-12-17 (after M320's review round 1): ships in bug bundle 10. To be proposed with the bundle's
OpenSpec change. User decision 2026-12-20: it stays in bundle 10, documented in the bundle's OpenSpec change with
the corrected test. If bundle 10 is closed before it ships, it becomes a small standalone test-bug milestone ahead
of the next feature work. No duplicate milestone is filed.

### M328 — Unit-Request Shortage Test Times Out Without a Code Change

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 328 — Unit-Request Shortage Test Times Out Without a Code Change (M328, test bug)

Found on 2026-12-17 during M320's main-session verification (M320 tasks.md 7.1).
- **Seen:** `TestClusterScaleCountsUnitRequestShortage` (integration/resource_request_units_test.go:77) timed out
  in the etcd tier (`go test -race -short -tags etcd_integration ./...`) on 8ffe74a7. The message was "timed out
  waiting for: the 64Gi instance is unplaced with insufficient_capacity, has no placement and is demand for a
  node" (`resourceUnitsTestTimeout`, 10 s per wait).
  - The test uses the memory store and declares no volume.
  - The plain race run of the same commit passed it.
  - Alone with `-race` and the etcd tag it passes 8 of 8 times, both on bad80bc0 and on 8ffe74a7.
- **Not known yet:** whether the test's wait is too tight for a loaded machine or the scheduler or runner
  sometimes fails to converge.
- **Wanted (user decision 2026-12-17):**
  - Reproduce first, for example with the full integration package under `-race` or with CPU pressure, then
    classify.
  - Never raise the timeout to make it pass.
  - A production scheduling or state-management defect is split out as its own prioritized product bug.

User decision 2026-12-17 (after M320's review round 1): ships in bug bundle 10, for reproduction and
classification. To be proposed with the bundle's OpenSpec change.

### M331 — etcd Never Compacts Its History

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 331 — etcd Never Compacts Its History (M331, bug)

Filed 2026-12-20 (user decision) from M175's last item, first verified 2026-12-01.
- **Seen:**
  - Neither the etcd systemd override that `cca init`'s setup script writes (`cmd/cca/command_init.go`, about line
    762) nor the Ansible roles set any `ETCD_AUTO_COMPACTION_*` setting, and no production Go code compacts the store.
    etcd keeps every revision until something compacts it, and by default nothing does.
  - The deploy cluster's etcd database reached 260 MB (M175); what writes it is measured in M272.
- **Risk:** the history grows with every write until etcd reaches its backend quota (2 GB by default), raises the
  NOSPACE alarm and refuses writes, so the control plane stops accepting any change.
- **Wanted:**
  - Decide where compaction lives, after a design comparison: etcd's own auto-compaction set by `setup.sh` and the
    Ansible roles, or a leader-elected compaction in `cca server`.
  - Defragmentation documented as an operation.
  - A test that the shipped etcd configuration compacts. Watch resync after a compaction already has a contract
    test (`ResyncAfterCompactionConverges`).

To be proposed as an OpenSpec change.

### M332 — `cca events` and the Benchmark Commands Ignore Unknown Flags

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 332 — `cca events` and the Benchmark Commands Ignore Unknown Flags (M332, bug)

Filed 2026-12-20 (user decision) from M227's last item. User decision 2026-11-30: a small follow-up bug unless M250
fixes the same parser path; M250 covers `cca user create`, `cca user token` and `cca login`, not these parsers
(checked 2026-12-20).
- **Seen:** `parseEventsCommandArgs` (`cmd/cca/command_status.go:48`), `parseBenchmarkCommandArgs`
  (`cmd/cca/command_benchmark.go:91`) and `parseDataplaneBenchmarkArgs` (`cmd/cca/command_benchmark_dataplane.go:73`)
  switch on their known flags with no `default` case. A mistyped flag (`cca events --servcie web`) is ignored and the
  command runs unfiltered; a flag given without its value is ignored too.
- **Wanted:** what M227 did for the daemons: an unknown flag, a missing value or a stray argument exits 1 and names
  it; tests first pin what every existing flag does. Low priority: read-only or local commands.

To be proposed as an OpenSpec change.

### M333 — Root Key Rotation Is Not in the Cluster Test

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 333 — Root Key Rotation Is Not in the Cluster Test (M333, tests)

Filed 2026-12-20 (user decision) from M178's tests item.
- **Seen:**
  - Unit tests cover the rotation steps, resume after a crash and stale replicas (`security/root_key_rotation_test.go`,
    `security/keyring_rotation_test.go`). The HA rotation ran once, through the Ansible playbook (M178 step 4).
  - `test/e2e/cluster_test.sh` never rotates the root key, so no recurring run proves it on real nodes.
- **Wanted:**
  - The cluster test rotates the root key on its single control plane the way `rotate-root-key.yml` does (server
    stopped, `cca secret rotate-root-key --commit`, then `--finish`), then checks that every secret is still readable
    and that running services keep their secrets.
  - The HA variant stays in the dedicated HA sessions (M180, M184), never in E2E or Deploy Testbed runs.

To be proposed as an OpenSpec change.

### M334 — Guide: Dev, QA, Staging and Prod Environments

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 334 — Guide: Dev, QA, Staging and Prod Environments (M334, docs)

Requested 2026-12-20, after checking what the docs say about environments.
- **Seen:**
  - No user doc explains how to run several environments with CCattler.
  - The pieces exist but are scattered: `.cca` templates with `.ccv` values files, `--values`, `--set`,
    `--set-from-env` and `--dry-run` are documented only in design/dsl-reference.md ("Templates and Values"), not on
    the website; `cca context list/use/current/delete` switches between clusters but is only listed in
    design/cli-reference.md; website/guides/multi-tenancy.md covers tenants, written for teams, not environments.
  - Promotion from Git waits for M207 (Git configuration sources).
- **Wanted:**
  - A short design comparison first (Kubernetes clusters or namespaces with Helm or Kustomize values, Nomad
    namespaces, Consul), then a recommended layout, for example a separate cluster for prod and tenants or a shared
    cluster for the lower environments.
  - A guide with a worked example: one configuration, one `.ccv` per environment, a context per cluster,
    `--dry-run` before apply, secrets per environment, and promoting a change from staging to prod.
  - It states plainly what is not possible yet (Git sources: M207).
  - Every command and output in the guide is run on the docs test host.

To be proposed as an OpenSpec change.

### M335 — VIP Checks Start Before All Service Endpoints Are Ready

**Tier:** 0S · **Status:** OpenSpec change open, approved for implementation 2026-12-20, 17/18 tasks done · **Change:** [vip-checks-wait-for-ready-endpoints](openspec/changes/vip-checks-wait-for-ready-endpoints/)

#### Phase 335 — VIP Checks Start Before All Service Endpoints Are Ready (M335, testbed bug)

Found on 2026-12-20 in M317's closing Deploy Testbed run 50630246295 (failed, preserved, not rerun), the first run
whose VIP check reached every service. Evidence and classification: M317's tasks.md, task 5.4.
- **Seen:**
  - VIP 10.176.0.3:8080 of the Airflow `webserver` was unreachable from cca-deploy-ctrl and cca-deploy-worker-1, and
    reachable from cca-deploy-worker-2 a second later. DNS was correct for all nine services; the other eight VIPs
    passed from all three nodes.
  - The webserver's startup probe passed at 13:23:47 UTC, its readiness probe (`initial_delay 30s`,
    test/e2e/workloads/airflow.cca) after that, and the server created its endpoint at 13:24:12. The failed
    attempts all came before that. The product behaved as designed: no backend before readiness.
  - `test/e2e/cluster_test.sh` Step 5.6 waits only until one instance is running (`ENDPOINT_COUNT -gt 0`); Step 5.7
    (`check_vip_reachability_and_dns`, test/e2e/service_checks.sh) then tries each VIP 3 times, 5 s apart. Before
    M317 only the first service was probed, so the race stayed hidden.
- **Wanted (acceptance requirements set by the user 2026-12-20):**
  1. Wait until every service being tested has a ready endpoint before beginning VIP reachability checks.
  2. Use a bounded deadline compatible with Airflow's startup budget.
  3. Probe every service's VIP from every required node.
  4. Fail explicitly when an endpoint never becomes ready or a VIP remains unreachable after readiness.
  5. Add regression coverage for delayed endpoint creation and permanent endpoint/VIP failure.

  Check actual endpoint readiness rather than adding a fixed sleep.

User decision 2026-12-20 ("Approve filing M335 and placing it immediately ahead of M317's closing run in the Work
order"): its own milestone, separate from M317. Proposed on 2026-12-20 as OpenSpec change
[vip-checks-wait-for-ready-endpoints](openspec/changes/vip-checks-wait-for-ready-endpoints/) (user: "Approval is for
the OpenSpec proposal only, not implementation, pushing or release").

### M336 — Airflow Webserver Startup Has Insufficient CPU-Contention Margin

**Tier:** 0S · **Status:** option G in the workload file (user decision 2026-12-24), closing run open; scheduler CPU target missed (52 % throttled, target 25 %), accepted; no spare CPU on a worker machine during some updates · **Change:** [airflow-webserver-startup-margin](openspec/changes/airflow-webserver-startup-margin/)

#### Phase 336 — Airflow Webserver Startup Has Insufficient CPU-Contention Margin (M336, testbed workload bug)

Found on 2026-12-20 in M335's closing Deploy Testbed run 50639280033 on 6e067fc6. That run failed and is kept as
evidence: it is never rerun or overwritten. Full evidence: M335's tasks.md, task 5.4, from a read-only
investigation on the kept VMs.
- **Seen:**
  - The `webserver` of test/e2e/workloads/airflow.cca never became ready.
    - Its first instance, c2c33e82fd on cca-deploy-ctrl, exited with code 1 three times. Each run lasted 168-170 s.
    - After 60 startup-probe failures it was replaced, and M335's check failed at 720 s. That was M335's check
      working as specified.
    - The replacement was healthy about 5 minutes later. No out-of-memory kill.
  - The webserver's startup configuration:
    - Airflow 2.10.5 runs Gunicorn with `--preload` (`reload_on_plugin_change = False`), so the master loads the
      whole app before it forks any workers.
    - `GunicornMonitor.start()` waits `web_server_master_timeout` (120 s, the default) for the workers. On timeout
      it calls `sys.exit(1)` (airflow/cli/commands/webserver_command.py :159, :208-229, :427).
    - The webserver is limited to `cpu 500m`, which shows as `cpu.max 50000 100000` on a 2-vCPU VM.
  - Timing:
    - The healthy replacement was throttled in 54% of its CPU periods. Its workers appeared 110 s after the master
      started: 10 s of margin.
    - The failed runs match about 45 s to start the master plus the 120 s timeout.
  - CPU contention on the ctrl VM (sar):
    - During the failures: 24% idle, 13.7% steal.
    - During M317's run 50630246295, where the webserver started normally: 60% idle, 0.1% steal.
    - The source of the host steal on m4800 is not established, because the host keeps no CPU history.
  - Precision: the timeout mechanism is strongly supported by the timing and the source code. The actual "No
    response from gunicorn master within 120 seconds" message was not captured: the logs went with the replaced
    instance (M337).
- **Wanted (acceptance set by the user 2026-12-20):**
  1. Investigate and correct the workload configuration. Consider both raising the CPU allocation above 0.5 CPU and
     raising `web_server_master_timeout`. Do not choose the timeout alone by default: a longer timeout can hide too
     little CPU instead of fixing it.
  2. The webserver starts reliably under realistic CPU contention.
  3. Its readiness endpoint becomes available.
  4. The startup configuration has enough margin.
  5. The whole workload's startup budget stays within M335's 720 s deadline.
  6. The budget guard (integration/endpoint_ready_deadline_test.go) is checked for whether it accounts for Airflow's
     application-level startup timeout, not only the probe timings.

User decision 2026-12-20 ("File the workload bug milestone now. I do not require the controlled restart experiment
first"): its own milestone, ahead of M335's closing run. Proposed on 2026-12-20 as OpenSpec change
[airflow-webserver-startup-margin](openspec/changes/airflow-webserver-startup-margin/) (user: "You have approval to
write the proposal, not implement it").

### M337 — Failure Logs Lose Containers Replaced During a Run

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 337 — Failure Logs Lose Containers Replaced During a Run (M337, testbed observability bug)

Found on 2026-12-20 while investigating M335's failed closing Deploy Testbed run 50639280033.
- **Seen:**
  - The Airflow webserver instance c2c33e82fd crash-looped and was replaced at 15:03:59. The replacement removed its
    container and logs (15:05:33, "removed secret material").
  - When the run failed at 15:06, the failure log collection gathered only journals and the replacement's logs.
  - `cca logs webserver --previous` answered "has no previous run on this node".
  - So the crashed process's own error, Airflow's timeout message, was lost, and M336's mechanism had to be inferred
    from timing.
- **Wanted:** a failed Deploy Testbed or E2E run keeps the container output of instances that crashed or were
  replaced during the run, enough to read the last error of each. The design is still open: the agent keeps the
  output of removed instances, or the test collects it as they fail.

User decision 2026-12-20 ("Keep the failure-log retention problem separate… It can be filed separately without
expanding the workload milestone"). Priority not set yet. To be proposed as an OpenSpec change.

### M338 — Scheduler Offers CPU the Platform Itself Needs

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 338 — Scheduler Offers CPU the Platform Itself Needs (M338, product bug)

Found on 2026-12-20 while proposing M336.
- **Seen:**
  - The agent advertises all of a node's CPU as schedulable: `DetectNodeCapacity` returns NumCPU × 1000m
    (agent/capacity.go:41). Memory has a system reserve; CPU has none.
  - Platform processes use CPU outside workload accounting. Measured read-only on the deploy VMs on 2026-12-20,
    averaged since the deploy (about 80 min):
    - ctrl: etcd 414m, agent 130m, containerd 35m, cca server 8m;
    - workers: agent about 144m, containerd about 34m.
  - So placement can hand workloads CPU that the platform itself needs. Run 50639280033's ctrl node held 1300m of
    workload requests on 2000m, beside about 590m of platform use.
- **Wanted:** the scheduler respects a defensible platform CPU reserve, following the existing memory-reservation
  model. The reserve's size, its default, and whether it differs for control-plane nodes need their own design and
  investigation. M336's testbed budgets (600m ctrl, 200m worker) are measured testbed assumptions. They do not
  automatically become CCattler defaults.

User decision 2026-12-20 ("Approve A in M336 and file B as a separate product bug milestone"). Priority not set yet.
To be proposed as an OpenSpec change.

### M339 — Restarting a Stateful Instance Keeps Its Old Container

**Tier:** 0S · **Status:** approved 2026-12-24, in implementation · **Change:** [stateful-restart-recreates-container](openspec/changes/stateful-restart-recreates-container/)

#### Phase 339 — Restarting a Stateful Instance Keeps Its Old Container (M339, product bug)

Found on 2026-12-20 during M336's main-session verification (finding F1 in M336's tasks.md 4.2).
- **Seen:**
  - `POST /api/restart` (api/server.go:913) only writes `observed/instance/{id}/state = stopped`.
  - For a stateful service the instance controller drops the stopped ID and at once re-creates the same ordinal
    (`createNextStatefulInstance`, controllers/instance.go:442): state `pending`, the incarnation's facts deleted,
    the placement kept.
  - The agent skips an instance only while it reads `stopped` (agent/agent.go:717). It reconciles every 1 s and
    watches placements, not states, so it usually never sees `stopped`. It then finds the ordinal placed and pending
    with its container running, and adopts it. Only an image change replaces the container (M241).
  - Probe with the real instance controller, scheduler, rollout controller and simulator agents (not committed;
    copy in the session scratchpad): after `stopped`, `redis-0` went back to `running` with no `started_at` for 30 s.
    No new start happened.
  - `cca rollout restart` of a stateful service uses the same path. A running instance without `started_at` is a
    second symptom.
- **Wanted** (the user's words: "`cca restart redis-0` must actually recreate the container"), for both
  `cca restart` and `cca rollout restart`, even when the instance ID, its node and its image are unchanged and the
  agent never observes the transient `stopped` state. Acceptance proves:
  1. the container runtime identity changes;
  2. the stateful instance identity stays the same;
  3. its persistent volume stays correctly attached;
  4. existing data survives the recreation;
  5. the replacement becomes healthy and ready.

User decision 2026-12-20 ("Approve filing F1 as a new product bug milestone"): it closes before M336's full Deploy
Testbed run, whose adapted Redis recreation check (M316) would otherwise correctly fail. To be proposed as an
OpenSpec change.

### M340 — Per-Ordinal Volume Records Are Never Deleted

**Tier:** 0S · **Status:** open, no checklist items

#### Phase 340 — Per-Ordinal Volume Records Are Never Deleted (M340, product bug)

Found on 2026-12-20 during M336's main-session verification (M336 task 3.6 evidence).
- **Seen:**
  - `StatefulVolumeController` writes `desired/volume/{svc}-{ord}-{vol}` for each ordinal and each mounted volume, and
    `StorageController` adds an `observed/volume/...` record in state `available` (controllers/storage.go:227).
  - `StatefulVolumeController` has no delete path. Removing the service, or its `stateful` keyword, leaves both
    records behind.
  - Today the records are inert. Nothing provisions them, mounts them or pins placement to them. Unscoped names count
    toward no tenant quota. They do show in `cca get volumes`.
  - A tenant-scoped stateful service's ordinal volumes would count toward the tenant's volume quota
    (`countTenantVolumes`, tenant/quota.go:189). Whether they should count is part of this milestone's design.
- **Wanted:** generated per-ordinal volume records are removed when the stateful service or its declaration goes
  away, without touching volumes that hold data in use.

User decision 2026-12-20 ("File a separate cleanup bug milestone, but do not make it a prerequisite for M336
closure"). Priority not set yet. To be proposed as an OpenSpec change.

### M341 — Airflow Workers Run Out of Memory Under DAG Load

**Tier:** 0S · **Status:** approved 2026-12-20, in implementation
([openspec/changes/airflow-worker-memory/](openspec/changes/airflow-worker-memory/))

#### Phase 341 — Airflow Workers Run Out of Memory Under DAG Load (M341, testbed workload bug)

Found on 2026-12-20 in M336's task 2.5 (worker CPU under representative DAG activity) on the isolated test cluster
cca-iso; evidence in M336's tasks.md 2.5 and `~/ccattler-handoff/m336/iso-cluster/exp-2.5/`.
- **Seen:**
  - `test/e2e/workloads/airflow.cca` gives each worker `memory 1536Mi` with `AIRFLOW__CELERY__WORKER_CONCURRENCY "4"`
    (the comment there records that concurrency 16 used about 1.9 GiB idle).
  - Nine stock example DAGs, 3 waves × 3 runs each: both worker cgroups reached `memory.max` (`memory.peak` =
    1610612736). The kernel's memory-cgroup OOM killer killed `airflow task supervisor` processes (about 245 MB anon
    plus 55 MB file RSS each) 107 and 121 times between 18:37 and 18:58 UTC (worker VMs' kernel journals; an earlier
    count of 63 and 75 was incomplete, corrected 2026-12-20); Celery reported return code 9.
  - Result: 137 tasks failed, 665 upstream_failed, 109 succeeded. The worker containers stayed up (0 restarts), so
    the testbed's health checks would not notice.
  - The deploy testbed never runs DAGs (all example DAGs stay paused), so this was never exercised in CI.
- **Wanted:** the Airflow workers in the test workload run representative DAG activity without out-of-memory kills.
  Memory and concurrency are chosen from measurement, and the default workload set still fits the deploy cluster's
  per-node memory, applied the way `cluster_test.sh` applies it.

- **Acceptance** (user decision 2026-12-20, verbatim criteria):
  1. Worker memory allocation and task concurrency are selected from actual measurements.
  2. Representative DAG workloads execute at the intended concurrency.
  3. No worker task processes are killed by OOM during the verification workload.
  4. Both workers are measured independently, including peak memory and CPU.
  5. The revised workload still fits the deploy cluster's per-node memory and CPU budgets under the actual placement
     and rollout rules.
  6. The test demonstrates successful DAG execution, not just healthy worker containers.
  "Do not simply increase memory without checking cluster capacity, or reduce concurrency without measuring the
  resulting behavior."

User decisions 2026-12-20: filed ("yes, file the worker memory milestone"); priority: before M336's remaining worker
measurements, which wait until M341 is fixed and verified. A high-priority workload reliability bug, not, on current
evidence, an agent or scheduler defect. OpenSpec change: [airflow-worker-memory](openspec/changes/airflow-worker-memory/),
approved 2026-12-20 ("approved, record the webserver memory as an observation"), in implementation.

Observation, not a milestone (user decision 2026-12-20): in the same 2.5 run the webserver reached its 1024Mi limit
(`memory.peak` = `memory.max`) with no OOM kill and no restart. Recorded only; not filed, not in M341's scope.

### M342 — Name Lookups in Containers Stall for Seconds

**Tier:** 0S · **Status:** approved 2026-12-23, in implementation · **Change:** [dns-forwarder-cache-record-type](openspec/changes/dns-forwarder-cache-record-type/)

#### Phase 342 — Name Lookups in Containers Stall for Seconds (M342, product bug)

Found on 2026-12-22 on cca-iso during M341's sizing runs (task 2.4).
- **Seen:** the node's DNS forwarder caches replies by name and ignores the record type
  (`handleForwardedQuery`, network/dns_forwarder.go; since M146). An IPv6 query gets the cached IPv4 reply, and the
  resolver waits 5–15 s for its timeout. Evidence: M341's tasks.md 2.4.
- **Wanted:** a cached reply answers only the same name, record type and class.

User decision 2026-12-23: "Fix it", in answer to filing it ahead of the rest of M341. The checklist is the change's
`tasks.md`.

### M343 — A Cut-Off DNS Query Crashes the Server

**Tier:** 0S · **Status:** approved 2026-12-23 with M342, in implementation · **Change:** [dns-forwarder-cache-record-type](openspec/changes/dns-forwarder-cache-record-type/)

#### Phase 343 — A Cut-Off DNS Query Crashes the Server (M343, product bug, security)

Found on 2026-12-23 by reading `handleDNSQuery` for M342, reproduced in a local test against the real `DNSServer`.
- **Seen:** a query that ends right after the name makes the server slice past the packet (network/dns.go:150). The
  panic is not recovered, so the whole `cca server` process ends. It needs no login, only access to UDP 15353; by code
  reading, containers reach it through their node's DNS forwarder.
- **Wanted:** the server and the forwarder ignore an incomplete query and keep running.

The checklist is the change's `tasks.md`.

### M344 — The First Commands We Recommend Fail

**Tier:** 0S · **Status:** open, no OpenSpec change yet

#### Phase 344 — The First Commands We Recommend Fail (M344, bug)

An external user reported on 2026-12-23 that the getting started steps "kept failing" and the documentation is "very
confusing". They did not say which steps. Checked the same day on d22cee5b (no Go code change since v1.121.0-beta):
- [ ] **`cca demo` ends with 0 of 3 instances running**, 4 of 4 runs. It prints its only status after 1 s
  (`runInitialSettleTime`, cmd/cca/command_run.go), but the scheduler waits 10 s before the first placement (since
  M135). It also ends with `ERROR ... context canceled` lines. Wanted: wait, with a limit, until the instances run; fail
  clearly if they do not; no error lines on a normal end.
- [ ] **`cca apply --simulate` ends the same way.** This answers M264's open question about the simulate output.
- [ ] **README quick start:** `cca run examples/basic.cca` names a file `install.sh` does not install; the file holds a
  container image, which `cca run` refuses; the table calls `cca apply` a simulator, but it needs a cluster; the
  multi-node commands leave out etcd and `setup.sh`.
- [ ] **`DEMO_MODE=inventory curl ... | bash`** (website/installation.md twice, website/operations/upgrading.md once)
  sets the variable for `curl`, not `bash`, so the script runs in its default Vagrant mode.
- [ ] **A test runs the documented first commands** (README and getting-started) from an empty directory with only the
  `cca` binary, and checks their result, so they cannot break again unnoticed.

Out of scope: short image names (M252), the page order and examples (M264). To be proposed as an OpenSpec change.

### M345 — Delete Services and Gates

**Tier:** 1 · **Status:** open, no OpenSpec change yet

#### Phase 345 — Delete Services and Gates (M345, feature)

Reported by GitHub user [oxdeca](https://github.com/oxdeca) on 2026-12-23; the changelog names them (user decision 2026-12-24).
There is no command or API for it, and `cca apply` of a file without the
service or gate leaves it running. The closest today is `cca scale <service> 0`. M206 plans removal on apply; this is
the direct command, and M206 should reuse its delete path.
- [ ] Design with the user first, compared with `kubectl delete`, `nomad job stop` and `docker service rm`:
  - what happens to the volumes and their data (proposal: kept unless asked for);
  - a gate, network rule or service reference that points to a deleted service: refuse, or delete and report;
  - confirmation and a preview of what will be removed;
  - which capability it needs, and tenant scope.
- [ ] `cca delete service <name>` and `cca delete gate <name>` with their API. Instances stop within their grace period,
  and every fact of the deleted service or gate is removed by the component that owns it.
- [ ] Unknown names, a repeated delete, and a delete during a rollout or drain have defined, tested results.
- [ ] Checked on a real cluster: VIP, DNS name, gate and containers are gone, and the same name can be applied again.

To be proposed as an OpenSpec change.

### M346 — Node DNS Trusts Any Upstream Reply

**Tier:** 0S · **Status:** approved 2026-12-23, in implementation · **Change:** [dns-forwarder-cache-record-type](openspec/changes/dns-forwarder-cache-record-type/)

#### Phase 346 — Node DNS Trusts Any Upstream Reply (M346, product bug, security)

Found on 2026-12-23 by the security review of M342 and M343, older than both. User decision the same day ("Go"): fixed
in their change and released with them. What was seen and what must hold: the change's proposal.md and spec. The
checklist is group 5 of its `tasks.md`.

### M347 — A Restarted Container Gets No Startup Time

**Tier:** 0S · **Status:** open, no OpenSpec change yet, priority not set by the user

#### Phase 347 — A Restarted Container Gets No Startup Time (M347, product bug)

Found on 2026-12-23 on cca-iso, when the agent restarts for M342 restarted every container on their node.
- **Seen:** the Airflow webserver was replaced after five failed liveness probes. By code reading, the stored
  startup-probe result stays `succeeded` for the instance (`executeStartupProbe`, agent/probes.go), so the liveness
  probe starts at once on the restarted container. It recovered in about 3 minutes.
- **Seen again (2026-12-24, 23:03):** after the deploy machines were started again, their webserver kept its ID, failed five liveness
  probes while starting and was replaced after about 75 s. The replacement went through its startup probe and became ready.
- [ ] A failing test first: a container restarted under the same instance ID goes through its startup probe again.
- [ ] Every way a container restarts under the same instance ID is covered: agent restart, crash, `cca restart`.
- [ ] Checked on a real cluster with a slow-starting service: an agent restart causes no replacement.

To be proposed as an OpenSpec change.

### M348 — DNS Hardening, Second Part

**Tier:** 0S · **Status:** released in v1.121.1-beta, 2026-12-24 · **Change:** [dns-bounded-queries](openspec/changes/dns-bounded-queries/)

#### Phase 348 — DNS Hardening, Second Part (M348, product bugs, security)

Two problems older than M342, M343 and M346, found on 2026-12-23 by the security review of M346 and reproduced. User
decision the same day: one milestone, with a separate task and regression tests for each, and no details in public
content until the fixes are ready. Evidence: the change's `tasks.md`.
- [x] Problem A (unlimited work): fixed, with its own regression tests.
- [x] Problem B (one upstream query for every equal question): fixed, with its own regression tests.
- [x] All DNS regression tests, including record types and incomplete or cut messages.
- [x] cca-iso: rollback copies, `cca server` first, then the agents one at a time; workloads and service discovery.
- [x] Reviews: two rounds. The last one's Medium is contained by the limit of 4,096 external lookups per node and stays
  open as M349; the change to 4,096 was checked by the main session only.
- [ ] The release and disclosure sequence agreed with the user before any push.
- [ ] Full Deploy Testbed run, after the push.

### M349 — Checked Source Addresses for Container DNS Traffic

**Tier:** 0S · **Status:** open, no OpenSpec change yet, priority not set by the user

#### Phase 349 — Checked Source Addresses for Container DNS Traffic (M349, security)

Filed on 2026-12-24 (user decision) after M348's last review round. The node's DNS service knows a client only by the
source address of its packets, and nothing on the node checks that a container uses its own. Lookups are therefore not
reliably attributed, and the isolation between clients is only as good as that address.

Two different protections, both needed:
- **The per-client lookup limit (M348)** bounds how many lookups one *address* may have waiting. It trusts the address.
- **Source-address validation (this milestone)** makes sure that an address stands for one container.

M348's total for external lookups contains the work of a node; it does not share it fairly between clients.
- [ ] Decide with the user: where the check sits (per container interface, for each data plane), whether it covers DNS only
  or all traffic of a container, and what a container may send at all.
- [ ] Regression test: one client cannot claim another client's address; its packet does not reach the DNS service.
- [ ] Regression test: one client that asks as much as it can cannot use up another client's lookup capacity.
- [ ] Containers on the host network and traffic from the node itself keep working; the rules survive an agent restart and
  are removed with the container.
- [ ] Checked on cca-iso with nftables; the iptables and eBPF data planes are covered or named as open.

### M350 — DNS Overload Fills the Log and the Connection Table

**Tier:** 1 · **Status:** open, no OpenSpec change yet, priority not set by the user

#### Phase 350 — DNS Overload Fills the Log and the Connection Table (M350, follow-up to M348)

Filed on 2026-12-24 (user decision); it does not hold M348's release. Measured on cca-iso at M348's limit of 4,096 waiting
external lookups per node:
- **Connection tracking is the tightest resource:** up to 28,155 of 65,536 entries (43 %), each kept for 30 s after its
  lookup. The table is shared with all other traffic of the node. Memory (55 MB more) and open files (4,118 of 524,287)
  have far more room.
- **Log:** one line for every failed lookup, about 1,000 per second; journald then dropped some of the agent's lines once.
  The code before M348 also wrote one line per failure.
- [ ] Failed lookups are logged at most once per interval and upstream, with the number since the last line, like the
  limiter's dropped queries.
- [ ] Decide with the user from a measurement: keep the DNS service's own upstream traffic out of connection tracking,
  or check the table's size against the limit when the agent starts. The limit is not raised before this is settled.
- [ ] The headroom is measured again on cca-iso, on a node that carries normal service traffic at the same time.

To be proposed as an OpenSpec change. Details that do not belong in public content are kept outside the repository.

### M351 — A Rolling Restart Stops Every Instance at Once

**Tier:** 0S · **Status:** open, confirmed on a cluster (2026-12-24), no OpenSpec change yet, priority not set by the user

#### Phase 351 — A Rolling Restart Stops Every Instance at Once (M351, product bug)

Filed on 2026-12-24 (user decision), found in the code while proposing M339. **Confirmed the same day on cca-iso** (user
decision: "mark confirmed"): `cca rollout restart worker` during an Airflow load stopped both workers together. Neither ran for about
19 s, and no task started for up to 55 s (all 27 workflow runs still succeeded). An update to another image, with the same settings,
replaced them one at a time. Data: `~/ccattler-handoff/m336/cpu-options/trial/results/B2/{update,roll}`.
- **Seen:** `handleRolloutRestart` (api/server.go) writes `stopped` for every running instance of the service in one request,
  stateless and stateful. The CLI and design/cli-reference.md call it a rolling restart.
- [ ] A failing test first: a service with several instances is restarted, and its instances are never all stopped together.
  If it does not fail on today's code, the finding is wrong and is closed with that result.
- [ ] The restart follows the service's `update` settings, for stateless, stateful and per-node services.
- [ ] Checked on a real cluster: the service answers during the whole restart.

Not part of M339. To be proposed as an OpenSpec change.

### M352 — The Airflow Test Workload Re-reads Its Example Workflows Every 30 Seconds

**Tier:** 1 · **Status:** open, no OpenSpec change yet, priority not set by the user

#### Phase 352 — The Airflow Test Workload Re-reads Its Example Workflows Every 30 Seconds (M352)

Filed on 2026-12-24 (user decision: "File or propose that optimization separately, with the discovery-delay trade-off explicit").
It is not part of M336's CPU trial, which keeps the interval unchanged.
- **Seen on cca-iso, no workflow running:** the scheduler was throttled in 94 % of its CPU periods at 500m, and in 72 % at 750m
  (average 512m, quiet host). In a 30 s sample the file processor used most of the scheduler's CPU. `min_file_process_interval`
  is 30 s, `parsing_processes` 2, and all stock example workflows are loaded.
- **Trade-off:** with a longer interval a changed workflow file is noticed later, by up to that interval. In this test workload the
  files are part of the image and never change while it runs. New files are found by a separate setting (`dag_dir_list_interval`).
- **2026-12-24:** the interval is 300 s in the workload file, as part of M336's option G (user decision), with the delay stated next
  to it. The scheduler is still throttled in 52 % of its periods under load (target 25 %, missed).
- [ ] Measure the scheduler's CPU and throttling, idle and under the DAG load, with the interval as the only change.
- [ ] Choose the interval, or fewer examples (`load_examples`), with the user; the DAG-load check needs its example workflows.
- [x] State the discovery delay next to the setting in the workload file.

To be proposed as an OpenSpec change.

### M353 — localhost Does Not Work Inside Containers

**Tier:** 0S · **Status:** open, no OpenSpec change yet, priority not set by the user, implementation not approved

#### Phase 353 — localhost Does Not Work Inside Containers (M353, product bug)

Filed on 2026-12-24 (user decision), found during M336's CPU trial.
- **Seen on cca-iso:** in the containers of `redis-0` and `metadata-db-0`, `/sys/class/net/lo/flags` is `0x8` and the state `down`.
  `cca exec redis-0 -- redis-cli llen default` hangs, while Redis answers over its service address.
- **Cause, from the code:** a container gets its own network namespace, in which Linux creates the loopback interface switched off. No
  code in `runtime/`, `network/` or `agent/` switches it on.
- **Effect:** an application that connects to itself hangs, for example a client in the same container, a health command that uses
  `localhost`, or a program with several processes that talk over 127.0.0.1.
- [ ] A failing test first, on a real network namespace: a process in a container connects to its own listener on 127.0.0.1.
- [ ] The interface is up before the first process of the container starts, for init steps too and with every container runtime.
- [ ] Checked on a real cluster, IPv4 and, if the container has it, IPv6 (`::1`).

Separate from M339 and M351 (user decision). To be proposed as an OpenSpec change.

### M354 — cca exec Rejects the Instance Name That cca get Shows

**Tier:** 0S · **Status:** open, no OpenSpec change yet, priority not set by the user, implementation not approved

#### Phase 354 — cca exec Rejects the Instance Name That cca get Shows (M354, product bug)

Filed on 2026-12-24 (user decision), found while checking M339 on cca-iso.
- **Seen:** `cca get instances` lists the stateful instance `redis-0` as `redis-redis-0` (service name, then ID).
  `cca exec redis-redis-0 -- …` fails with `instance "redis-redis-0" has no placement — is it scheduled?`; `cca exec redis-0` works.
- **Also seen (2026-12-25, cca-iso):** `cca restart pgs-pgs-0` fails with `instance "pgs-pgs-0" not found`; `cca restart pgs-0` works.
- [ ] A regression test first that uses the displayed name: every name `cca get instances` prints, for a stateless and a stateful
  instance, is accepted by `cca exec`.
- [ ] Check the other commands that take an instance name (`cca restart`, `cca logs --instance`, `cca describe instance`) the same way.
- [ ] Decide with the user whether a stateful instance should be listed as `redis-0` instead of `redis-redis-0`.

Separate from M339 and M351 (user decision). To be proposed as an OpenSpec change.

### M355 — Setup Steps Hang on Larger Messages to a Service on Another Machine

**Tier:** 0S · **Status:** open, no OpenSpec change yet, priority not set by the user, implementation not approved

#### Phase 355 — Setup Steps Hang on Larger Messages to a Service on Another Machine (M355, product bug)

Filed on 2026-12-24 (user decision), found during M336's option G trial on cca-iso. Separate from M313.
- **Observed:** the webserver's init step `airflow db migrate` ran on worker-1, the database on ctrl. The step connected and exchanged
  small messages, then one of 1,571 bytes was re-sent (8 back-offs) without being acknowledged. The step used 9 s of CPU and was
  ended by its own 300 s limit. The second attempt finished within seconds.
- **Observed:** from worker-1 to the database container on ctrl, a ping that may not be split passes as a 1,450-byte packet and fails
  at 1,451. `cca-vxlan0` has an MTU of 1450, the other interfaces 1500. After the failure the kernel's route to the service address
  held "mtu 1450" for 600 s; the attempt that succeeded fell into that time.
- **Seen again (2026-12-24, 20:28, M336's local closing check):** the same step between the same machines hung until its 300 s limit, once in
  three webserver starts; the second attempt took 24 s. The container records of both timed-out steps are still on the machine.
- **Seen a third time (2026-12-24, 22:29, the repeated check):** the same step between the same machines, again in the first of three starts;
  it hung until its 300 s limit, the second attempt took 13 s. The steps and their limit were not changed.
- **Seen a fourth time (2026-12-25, 01:58 to 02:03 UTC, during M358's checks):** the same step between the same machines, again until its 300 s limit. No packet
  capture was taken, so it is the same picture, not a proven same cause. It held up the whole machine meanwhile (M359).
- **Seen a fifth time (2026-12-30, 14:59:29 to 15:04:29 UTC, during M379's checks, build with M379):** the same step between the same machines, until its 300 s limit; the
  second attempt took 12 s. Shown on the hanging connection itself: 1,571 bytes unsent, `mss:1448 pmtu:65535 backoff:7`, and on `lo` "need to frag (mtu 1450)" from the service address to itself. No lock was waited for in the database.
- **Suspected, not proven:** init steps run in the host's network. There the service address is local, so the connection starts with
  the local interface's large packet size, and full-size packets are dropped at the tunnel. To be verified independently, with a
  packet capture.
- **Mechanism proven (2026-12-27, cca-iso, nftables, during M372's checks, with a capture):** a process on the node connects to a
  service address, which is local there, so the kernel gives the connection the local packet size (`ss`: pmtu 65535). The container
  on the other machine has an MTU of 1500 and offers 1460-byte segments; the tunnel takes 1450-byte packets. The step's message of
  1,571 bytes was never acknowledged (`backoff:8`). Reproduced on two machines with one HTTP request each: by the service address a
  body of 100 and of 5,000 bytes answers in milliseconds, one of 1,300 bytes never; by the container's own address all three answer.
  M372 changes nothing here: it neither causes nor repairs it.
- **Not known:** whether containers and probes from the host are affected. The eBPF data plane replaces the address at `connect()`, so
  it should not be affected; not measured.
- [ ] A reproduction first: messages on both sides of the observed size boundary, from an init step and from a container, to a service on
  the same and on another machine, with an empty route cache.
- [ ] The mechanism verified, and the affected setup and networking path named.
- [ ] Larger messages arrive on the first attempt. Not accepted as the fix: smaller messages, or relying on the remembered path size.
- [ ] The behaviour after the smaller path size was learned, and after it expires, is tested.
- [ ] A setup step that gets no answer fails within a stated time and is retried a stated number of times, also when the
  configuration sets no `timeout`; it never hangs indefinitely.

To be proposed as an OpenSpec change.

### M356 — Stateful Instances Lose Their Names, and Scale-Down Stops the Wrong One

**Tier:** 0S · **Status:** proposed and design decisions approved 2026-12-25; the naming part is approved for implementation after M358 and goes before the closing Deploy Testbed run · **Change:** [stateful-identity-after-loss](openspec/changes/stateful-identity-after-loss/)

#### Phase 356 — Stateful Instances Lose Their Names, and Scale-Down Stops the Wrong One (M356, product bugs)

Filed on 2026-12-24 (user decision: one milestone for both, proposal only), found while checking M313. Both are older than M313, which
fixes only the first apply. Two bugs, reproducible independently, each with its own tests and acceptance.

**Suspected common area, not an assumed root cause:** how an instance's ID relates to its place (ordinal) in the service. Whether one
change fixes both is to be established in the proposal.

**Bug 1: a permanent loss changes the name.**
- **Seen:** the failure controller replaced a stateful instance with one that has a random ID, after a crash that ended in `failed` and
  after a machine loss (3 of 3), in throwaway tests with the real controllers.
- **From the code:** `stopAndReplace` (controllers/failure.go) always takes a new random ID and does not look at `stateful`.
- **Effect:** `{svc}-0` no longer exists; its DNS name and everything that expects the ordinal fail. The random instance fills the
  count, so the ordinal is not created again.
- [ ] Failing tests first, one per cause: `failed`, a failed startup probe, an unhealthy liveness probe, a lost machine.
- [ ] After each, the replacement has the same ordinal ID and a new container, and the other instances keep ID, container and address.
- [ ] An ordinary restart is not a loss: a container that exits is restarted in place, with the same ID, no replacement and the restart
  counted, as the instance-restart spec says. A guard test shows this did not change.
- [ ] `cca restart` still gives a new container under the same ID (M339).
- [ ] A machine that is only unreachable may still run the old container. The proposal states when a loss counts as permanent, and what
  prevents two running containers with one ordinal ID or one volume, also when the machine comes back. Tested in both directions:
  the machine returns, and it never returns.
- [ ] An instance whose local volume is on the lost machine is never started elsewhere with an empty volume (volume-attachment spec); it
  waits and the reason is shown.
- [ ] The crash-loop back-off and circuit breaker still limit replacements that reuse an ID.

- **Blocks the closing Deploy Testbed run (code read, 2026-12-25; not run):** its node-failure test stops the agent on cca-deploy-worker-1, where
  Redis has its volume, for longer than the 30 s limit. In run 51556275246 Redis was replaced there (`4b144f1e7f` -> `7ef8de9c9e`). `redis-0`
  would get a random ID the same way. The later volume check restarts that ID, `redis-0` comes back, and the check fails because the ID changed.
  That restart also changes the ID with the volume in use (M358).

**Bug 2: scale-down selects the wrong instance.** An identity-selection correctness defect (user, 2026-12-24), not only a name that cannot
be selected: it can stop the correct `db-0` and leave the random-ID instance running.
- **Seen on cca-iso:** at 0 wanted instances, random-ID instances kept running (10 of 10); `cca restart` removes them.
- **Seen with the real instance controller (probe, 2026-12-24):** in a mixed service it stops a correctly named instance instead.

  | Running | Wanted | Stopped today |
  |---|---|---|
  | db-0, db-1, db-2 (control) | 2 | db-2, correct |
  | db-0, db-1, random | 2 | db-1 |
  | db-0, random | 1 | **db-0** |
  | random | 0 | none |

- **From the code:** the count includes random IDs, but `stopHighestOrdinalInstances` (controllers/instance.go) chooses only among ordinals.
- [ ] Separate acceptance tests (user, 2026-12-24), apart from bug 1's permanent-loss tests; the last two are recorded failing first:
  - only ordinal IDs: the highest ordinals stop, in order (guard, passes today);
  - only random IDs: the wanted count is reached, also 0;
  - mixed: the intended instance is removed, and the ordinal instance survives where appropriate (each mixed row above).
- [ ] Scale-down reaches the wanted count, also 0, and stops only the intended instances. Survivors keep ID, container, address, volume.
- [ ] The order is decided with the user and stated: proposed, random IDs first, then the highest ordinal. A random-ID instance may be
  the one that holds the data (the only instance of a single database), so scaling to a count it still fits must not remove it unseen.
- [ ] Independent of bug 1: the tests create the random ID directly, so they stay valid when bug 1 is fixed. Clusters upgraded from an
  older version still have such instances.
- [ ] Existing instances keep their IDs during an ordinary upgrade (M313's rule).

**Closing:** both bugs checked on a real cluster, including one lost and returned machine. Evidence so far:
`~/ccattler-handoff/m313/` and M313's tasks.md 3.1 and 3.2. The change's spec and tasks replace the checklists above.

### M357 — Connecting to a Service With No Running Instance Hangs

**Tier:** 0S · **Status:** open, no OpenSpec change yet, priority not set by the user, implementation not approved

#### Phase 357 — Connecting to a Service With No Running Instance Hangs (M357, product bug)

Filed on 2026-12-25 (user decision, proposal only), found while the deploy cluster's databases were given their ordinal names.

**Requirement (user):** "A connection attempt to a service with no running instance must fail promptly rather than fall through to an
unanswered service address and wait for the operating system's connection timeout."

- **Seen (deploy cluster, eBPF data plane, v1.121.1-beta, 2026-12-24 UTC):** `cca restart` of the only Redis instance. The endpoint was
  removed at 21:56:54.865 and the new one created at 21:56:55.615. An Airflow worker lost its connection at 21:56:55.578 and reconnected
  only at 21:59:10.690, 2 min 15 s later. Its main process was blocked in `connect()`, with a socket in SYN-SENT to the service address
  `10.246.0.2:6379`. Meanwhile other processes in the same container did
  connect to the new instance. The worker on the other machine
  reconnected after 23 s. The stuck worker failed 2 of the 5 liveness probes that would have replaced it.
- **Seen again (same cluster, database restart, 22:02:48 UTC):** no endpoint for 2.1 s. The scheduler had 2 connections stuck in SYN-SENT to the
  database's service address `10.246.0.1:5432`, sent no heartbeat for 2 min 18 s and failed 2 of 5 liveness probes. It recovered by itself.
  All 16 containers read as ready from second 5 on: readiness did not show it. Nothing was replaced or restarted automatically.
- **Strong evidence, not yet reproduced in a test:** with no backend, `cca_sock4_connect` (network/ebpf/cca_dataplane.c) lets the connection
  go on to the service address unchanged, where nothing answers. The time matches the kernel's limit (`tcp_syn_retries` 6, about 130 s).
- **Suspected, from reading the code only:** the repeated packets are not redirected when the instance is back, because `cca_tc_dnat` skips
  a connection that connection tracking already knows.
- **Measured (cca-iso, v1.121.2-beta, 2026-12-28, during M358's closing check):** with eBPF, after `cca restart` of a database's only instance, all 129
  attempts begun without a container hung for 132 to 136 s and failed, from a container, another node and the instance's own node. So did
  attempts begun shortly before and after that interval. A client that gave each attempt 1 s was back 1.2 to 2.5 s after the new start.
  With nftables the same attempts were refused at once. During a rollout they ended within about 4 s on both data planes. Times: M358's
  [tasks.md](openspec/changes/archive/2026-12-28-exclusive-volume-ownership/tasks.md) 5.4.
- **Not known:** what the UDP path (`cca_sock4_sendmsg`), traffic that only passes the tc program, and the iptables data plane
  do in the same case; whether a service that has just been scaled to 0, or whose instances are all unready, behaves the same.

- [ ] A failing test first, on the real data plane: during a restart of a single-instance service (the Redis case), a connection attempt in
  the interval without an instance fails promptly. The proposal states the time limit and which error the program gets.
- [ ] Retry: the same client, retrying after that failure, connects once an instance is back, also when it reuses its source port.
- [ ] Coverage of every affected path: connections from a container and from the host, on the instance's machine and on another one, and each
  data plane that production can select. A path that stays as it is, is named with its reason.
- [ ] Unchanged: with instances available, routing, load balancing, session affinity and source addresses behave as before (guard tests), and
  existing connections to other instances are not cut. An address that is no service is not affected.
- [ ] Warm-zero services (0 instances, started by the first connection) still start on demand; decided in the proposal how they differ.
- [ ] Not accepted as the fix: a shorter kernel timeout, or longer timeouts and retries in the workloads.
- [ ] Checked on a real cluster by restarting Redis and the database while Airflow runs, with the reconnect times recorded.

Related: M306 (one contract suite for the data planes), M351 (a rolling restart stops every instance at once, which makes the interval
longer). Evidence: `~/ccattler-handoff/deploy-migration/`. To be proposed as an OpenSpec change.

### M359 — A Setup Step Holds Up All Work on Its Machine

**Tier:** 0S · **Status:** open, no OpenSpec change yet, priority not set by the user, implementation not approved

#### Phase 359 — A Setup Step Holds Up All Work on Its Machine (M359, product bug)

Filed on 2026-12-25, found during M358's checks on cca-iso. Not caused by M358: setup steps ran inside the agent's loop before it.
- **Seen:** on worker-1 the step `airflow db migrate` of a webserver ran from 01:58:24 to its 300 s limit at 02:03:24 UTC (the hang is M355). `pgs-0`, placed on the
  same machine meanwhile, started 0.1 s after the step ended and showed no reason while it waited.
- **From the code:** the agent waits for `ExecInit` inside its reconcile loop; the limit is the step's own `timeout`, so a longer one holds the machine up longer. Heartbeats, probes
  and the network rules run separately. An image download in the same loop is limited too, but blocks in the same way.
- **Seen again (2026-12-25, 08:12 to 08:13 UTC, cca-iso-ctrl):** two setup steps of a webserver, 64 s together without any hang, held up the start of a waiting PostgreSQL.
- **Worse at the agent's start (2026-12-26, cca-iso-worker-1):** `Run` (agent/agent.go) starts the network and probe loops only after the first cycle has ended. A worker's `airflow db check-migrations` took 2 minutes in that cycle; until then the machine had no
  overlay interface, no other machine reached its containers, and nothing was probed. So "run separately" above is true only after the first cycle.
- [ ] A regression test first: while a setup step of one instance runs, another instance on the machine is started, a third is stopped, and the waiting ones show a reason.
- [ ] Decide where long steps run. M358's rule stays: a waiting instance runs no setup step, and ownership is asked again right before the start.

Related: M355 (why this step hung), M358 (a graceful stop holds up the loop for its grace period, up to 30 s by default), M381 (that stop, filed as its own bug).

### M361 — A Service That Cannot Start Is Replaced About Once a Second

**Tier:** 0S · **Status:** open, no OpenSpec change yet, priority not set by the user, implementation not approved

#### Phase 361 — A Service That Cannot Start Is Replaced About Once a Second (M361, product bug)

Filed on 2026-12-25 by the user's decision, found by a reviewer of M358. Not caused by M358 and not a violation of its ownership rule: a replacement with an exclusive volume still waits for it.
- **Reproduced (2026-12-25, code of 33dccb68, core controllers and one agent, one service with one instance whose start always fails, 35 s each):** a start that fails at once: 3 replacements, the wait holds;
  one that fails after 0.3 s: 70; after 1 s: 31. Each left an instance record in the store. Only a start error that is not a process error is replaced; a process that cannot start backs off in place (M238).
- **Cause:** `FailureController.Reconcile` (controllers/failure.go, "Reset crash-loop counters") deletes the service's counter in every cycle without a failed instance. While the replacement is
  still starting there is none, so the counter never passes 1: neither the growing wait (10 s to 5 min) nor the circuit breaker applies. `TestFailureCrashLoopCounterResetsOnRecovery` checks only a running instance.
- [ ] A regression test first: the reproduction above, with a start that takes a moment.
- [ ] Decide what counts as recovered (an instance that runs, or runs for some time), also for a service with several instances of which one runs.

Related: M360 (its failed starts lead here), M358 (found there).

### M362 — With containerd, Two CCattler Processes on One Machine Remove Each Other's Containers

**Tier:** 0S · **Status:** open, no OpenSpec change yet, priority not set by the user, implementation not approved

#### Phase 362 — With containerd, Two CCattler Processes on One Machine Remove Each Other's Containers (M362, product bug)

Filed on 2026-12-25 by the user's decision, found by the security review of M358. Older than M358, which gives only the nerdctl runtime an owner check.
- **Seen (2026-12-25, cca-iso-ctrl, agent of 05ac7e7a's code):** a container made by hand in containerd's namespace `ccattler` with the label `ccattler.instance.id=other-agents-1` was running, and gone within 1.1 s.
  A second one without the label ran on until it was removed by hand. The agent's log had no line about the removal.
- **From the code:** `ContainerdRuntime.List` returns every container of the namespace that has the instance label, and the agent stops each one its store does not want. `cca run-container --runtime containerd`
  uses the same namespace, so it and an agent would each remove the other's containers. This pair itself was not run.
- **Also seen (12eb28b8):** a hand-made container `foo-pgs-0` with the labels of service `foo` and instance `pgs-0` counted as the instance's own and was stopped. Labels and ID can be copied; only an owner check tells it apart.
- [ ] A regression test first: two agents with different stores on one containerd; neither touches the other's containers.
- [ ] Decide the owner evidence (M358's owner ID and lock are there for nerdctl) and how an upgraded agent keeps its containers, which have no owner label and hold running workloads.
- [ ] The removal of a container that is not wanted is logged.

Related: M358 (owner check for nerdctl; a foreign container on an exclusive volume makes an instance wait on both runtimes), M360 (containers of an earlier agent).

### M363 — A Node Whose Agent Ends before Its First Heartbeat Stays Alive

**Tier:** 0S · **Status:** open, no OpenSpec change yet, priority not set by the user, implementation not approved

#### Phase 363 — A Node Whose Agent Ends before Its First Heartbeat Stays Alive (M363, product bug)

Filed on 2026-12-25 by the user's decision, found by accident during M358's checks on cca-iso. Not caused by M358.
- **Seen (2026-12-25, cca-iso):** a check of the main session started `cca agent --node-id x` on cca-iso-worker-2 at about 11:32 UTC and ended it after 3 s. Node `x` stayed `alive` for minutes with full capacity,
  and the running `whoami-4862649b5d` was moved from cca-iso-worker-2 to it: worker-2 removed its container at 11:32:16, and the instance has been `pending` on `x` since. `cca drain x` (11:36:56) logged
  "evicting instance" and "node drain complete, all instances evicted", but the instance is still placed on `x`, which stays `draining`. `cca rollout restart whoami` replaced only the other instance.
- **From the code:** `NodeFailureController.Reconcile` (controllers/nodefailure.go) looks only at nodes with a heartbeat fact (`parseNodeLeaseTimestamps`, `identifyUnreachableNodes`); one without is never judged.
- **Evidence kept:** node `x` and `whoami-4862649b5d` stay on cca-iso until this is investigated; do not remove them.
- [ ] A regression test first: a node registered without a heartbeat becomes unreachable after the usual time, and its instances are replaced.
- [ ] Find out why the running instance was moved to the new node, and why the drain reports instances as evicted that are not.
- [ ] Decide when a node may receive work: after its first heartbeat, or from its registration with a time limit.

Related: M356 (what a lost machine means for an exclusive volume), M358 (its rule keeps the volumes of such a node claimed).

### M364 — One Coherent Owner for Each Instance's Lifecycle in the Agent

**Tier:** not set · **Status:** proposal only (user decision 2026-12-25); nothing is implemented before M358 is closed and the proposal is approved

#### Phase 364 — One Coherent Owner for Each Instance's Lifecycle in the Agent (M364, architecture)

Facts, rules and reconciliation stay. Why: M358's reviews kept finding the same kind of mistake, a failed or unknown answer taken for "not running", and texts left behind by another code path.
- **Counted at d6642dd0:** the state of one instance is spread over about a dozen maps of `Agent` (waits, failed stops, owed removals, back-offs, incarnations, refusals), and state or reason are written through seven functions.
- **Acceptance criterion:** one coherent owner for each instance's lifecycle decisions, with explicit coordination for shared resources. The size of `Agent` (53 fields, 214 methods) is not a criterion.

The proposal covers:
- [ ] A map of today's per-instance state: all fields, maps and lifecycle functions of the agent.
- [ ] Where status and operation state have two owners or contradict each other.
- [ ] An instance-scoped lifecycle coordinator: desired identity and allocation, observed state and its uncertainty, pending operations, retries, stop and removal progress, last exit reason. It is derived from facts and
  runtime observations, never a source of truth of its own.
- [ ] The state and observation model, with unknown and stale observations. Phase, confidence of the observation and progress of an operation are looked at as separate things, not as one list of states; the model comes from the existing code.
  A single place that writes the status must not hide uncertainty.
- [ ] How workers per instance coordinate around what the machine shares: exclusive volume claims, runtime operations, resource limits, shutdown and recovery, network configuration.
- [ ] Whether this solves M359 without new races and without weakening M358's volume invariant.
- [ ] A migration in small steps that keeps today's reconciliation and store semantics.

Related: M359 (a setup step holds up the machine), M358 (its invariant and tests are the safety net), M238 and M339 (back-off and incarnation state).

### M365 — The Delay between Replacements of a Failing Instance Never Grows

**Tier:** 0S · **Status:** open, no OpenSpec change yet, priority not set by the user, implementation not approved

#### Phase 365 — The Delay between Replacements of a Failing Instance Never Grows (M365, product bug)

Filed on 2026-12-26 by the user's decision, found by M360's second review. Not caused by M360, whose release of addresses limits the damage and does not slow the replacements.
- **Seen:** a service whose container cannot be created (a config `file` path that is a directory in the image) got about 200 instances in under 5 minutes (correctness review, real containerd and plugins).
- **From the code:** `FailureController.Reconcile` (controllers/failure.go) deletes `derived/crash-loop/{service}` when the service has no `failed` instance. Right after a replacement that is so: the old one counts as stopped, the new one is `pending`. The next failure therefore starts
  without a counter. Flow 15 asks for more: "no failed instances, **all running**". An instance replaced after a failed startup probe does not look at the counter at all.
- **On cca-iso (2026-12-26):** one failing instance was replaced every 3 to 4 s for over 10 minutes. With three failing instances one was always `failed`, the counter stayed, and the circuit breaker stopped the replacements after a few minutes.
- [ ] A regression test first: a service whose instances always fail is replaced after 10 s, 20 s, 40 s and so on up to the limit, and the circuit breaker opens.
- [ ] Decide what counts as recovery (for example: running for a minimum time), and whether a failed startup or liveness probe takes the same delay.
- [ ] Flow 15 and design/controllers.md say what the code does.

Related: M360 (addresses of replaced instances), M233 and M238 (the agent's own back-off for containers that exit).

### M369 — With eBPF, a Pinned Client Can Keep a Backend That Is Gone

#### Phase 369 — With eBPF, a Pinned Client Can Keep a Backend That Is Gone (M369, suspected product bug)

Filed on 2026-12-26 by the user's decision, separate from M356, M367 and M368. **Not reproduced: known only from reading the code.** Older than M356. The nftables and iptables data planes are not concerned.
- **From the code:** `network/ebpf/cca_helpers.h` returns the backend cached in `cca_affinity` until it expires (`ebpfDefaultAffinityTimeoutSeconds`, 300 s), without a look whether the service still has that backend.
- [ ] Reproduce it on a machine with the eBPF data plane: a pinned client, its backend replaced or its node silent. If it does not happen, close this with the evidence.
- [ ] Only then a proposal through OpenSpec, when the user sets its priority.

### M371 — Plain TCP from Outside through a Gate

**Tier:** 3 · **Status:** open, low priority

#### Phase 371 — Plain TCP from Outside through a Gate (M371, feature)

Filed on 2026-12-26 by the user's decision: recorded only, no design or implementation now.
- **Missing today:** from outside, only HTTP and HTTPS reach a service, through a `gate`; `expose external` needs a cloud. A gate without `sticky` or `tls` opens no port to the outside: its layer 4 forwarding concerns the service's virtual IP only (`network/nftables_dataplane.go`).
- **Idea, not decided:** an option on `gate`, for example `listen 5432`, that opens the port on every node and forwards it to the service's healthy instances. No separate NodePort concept.
- **For the proposal:** off by default; which client addresses may connect; two gates that want one port, or a port the node uses; the client's address as the service sees it; all data planes; silent nodes as in M356.
- **Not included:** UDP, until there is a use for it; a load balancer for own hardware.
- [ ] Correct `design/dsl-reference.md` "Gates": "pure L4 DNAT" reads as if such a gate opened a TCP port to the outside. Can be done earlier.
- [ ] Proposal through OpenSpec, when the user sets its priority.

### M378 — An Interrupted Setup Step Leaves Its Container Behind

**Tier:** 0S · **Status:** open, no OpenSpec change yet, priority not set by the user, implementation not approved

#### Phase 378 — An Interrupted Setup Step Leaves Its Container Behind (M378, product bug)

Filed on 2026-12-28 by the user's decision as a milestone of its own, outside M374.
- **Seen (cca-iso-worker-1, v1.121.2-beta, 2026-12-28):** 102 containers named `cca-init-…` in containerd, each with its snapshot, none with a task. The oldest is from
  2026-12-24, the newest from 2026-12-28 13:07 UTC. The machine had been restarted since most of them were made, so the missing tasks say nothing about how they ended.
- **From reading the code only:** `ExecInit` (runtime/containerd.go) deletes the task and the container with the context of the call. When that has ended, both deletions fail. Nothing
  looks for such containers later, and they carry no instance label.
- **Not known, and not shown by the 102 containers:** whether a setup step's process goes on running after its agent has stopped or was killed. If it does, the next attempt could run beside it.
- [ ] First reproduce, and tell the two apart: a stopped leftover (container and snapshot, no process) and a live orphaned process. In turn: agent stopped, agent killed, the step's time limit reached; each
  while the step is created and while it runs. Record containers, tasks and processes before any machine restart.
- [ ] Then decide with the user: scope and severity follow from the result. A live process beside its next attempt is the more serious case, also for a volume that both use (M358).
- [ ] Decide what happens to the leftovers of earlier versions, and how they are recognised as ours.

Related: M374 (the same cause for an instance's own container), M359 (setup steps hold up the agent), M358 (volumes). Evidence: `~/ccattler-handoff/m366-m374-2026-12-28/m374-*.log`.

### M380 — With iptables, a Node Follows Service Changes Only after Several Seconds

**Tier:** 0S · **Status:** open, no OpenSpec change yet, priority not set by the user, implementation not approved

#### Phase 380 — With iptables, a Node Follows Service Changes Only after Several Seconds (M380, product bug)

Filed on 2026-12-29 by the user's decision, outside M379.
- **Measured (cca-iso, 2 processors per machine, 47 service addresses, 40 s each):** time between two network passes with iptables 4.4 s on average, 5.1 s at most; nftables 1.7 and 3.2 s; eBPF 1.3 and 2.0 s. A pass is due
  every second.
- **Seen in the trace of its commands:** also when nothing has changed, a pass runs `ip addr add` for every address and `iptables -C` for many of them, one process each. nftables writes everything with one command.
- **Effect:** every change of a service's instances reaches the node that much later, not only at an agent restart. In M379, 7 and 14 of about 785 new connections failed because of it.
- **Who is affected:** machines started with `--dataplane iptables`, and those without nftables, where it is chosen by itself.
- [ ] Reproduce with a benchmark: the length of a pass against the number of services, unchanged and changed rules, before anything is optimised.
- [ ] Then decide with the user: read what exists once per pass and run commands only for what differs, or also write all changes with one `iptables-restore`.

Related: M379 (the wait of a stopping agent), whose known limit ends with this. Evidence: `~/ccattler-handoff/m379-2026-12-29/impl/` (`passes.sh`, `new-w1*`).

### M382 — A CPU Value below 10m Is Accepted but the Container Never Starts

**Tier:** 0S · **Status:** open, lower priority (user, 2026-12-30), no OpenSpec change yet, implementation not approved

#### Phase 382 — A CPU Value below 10m Is Accepted but the Container Never Starts (M382, product bug)

Filed on 2026-12-30 by the user's decision; until then it was noted under "Unscheduled work".
- **Seen twice with `cpu 5m` (cca-iso, 2026-12-26 and 2026-12-30):** `cca apply` accepts it, and every start fails with `failed to write "500 100000": … cpu.max: invalid argument`.
- **From the code:** `runtime/containerd.go` turns the value into a quota of 100 µs per millicore in a period of 100 ms. The kernel refuses a quota under 1 ms, which is `10m`. `cpu 0` sets no limit and is not affected.
- **From the code only, not tried:** a vertical autoscaler whose `min` is below `10m` can lower a running service to such a value. containerd cannot resize, so the instance is stopped and then cannot start again.
- **The spec accepts such values today:** `openspec/specs/resource-requests/spec.md` rounds `cpu 0.0005` up to 1 millicore, and its tests check that. Refusing them changes that requirement.
- Decided by the user (2026-12-30): the configuration is refused with a clear error; a workload that cannot start is not accepted. The spec requirement above changes with it.
- [ ] A regression test first: `cca apply` refuses `cpu 5m` with an error that names the service, the field, the value and the minimum of `10m`, and writes nothing; `cpu 0` and `cpu 10m` are still accepted.
- [ ] The same for the bounds of vertical scaling and for every other way a service's `cpu` can be set.
- [ ] Decide what happens to services stored with such a value by an earlier version.

Related: the archived change `2026-11-23-resource-request-units`. Evidence: M379's `tasks.md`, 3.2.

### M383 — Cloud Credentials Are Never Issued or Delivered

**Tier:** 0S · **Status:** open, high priority (user, 2026-12-30), no OpenSpec change yet, implementation not approved

#### Phase 383 — Cloud Credentials Are Never Issued or Delivered (M383, product bug, security review required)

Filed on 2026-12-30 by the user's decision, found during M379's design. Not caused by M379. M25 to M30 (phases 28 to 33) are marked done; that the controller has no production caller was noted before (M283) and not filed.
- **Effect:** `cca lint` accepts a service with `cloud_identity` and a `credential_broker` block without a warning (tried 2026-12-30), and `cca get cloud-identities` lists the identity, but the container gets no credentials and nothing says so.
- **From the code, every link after the declaration is missing** (production callers, a9175b04):

  | Link | State |
  |---|---|
  | `CredentialBrokerController` (`controllers/credential_broker.go`) | not in `serverControllers` (`cmd/cca/server_controllers.go`), created only by tests; so no workload token is minted either |
  | cloud adapters (`NewAWSSTSAdapter`, `NewGCPSTSAdapter`, `NewAzureADAdapter`) | created only by tests |
  | storing the credential (`CredentialStore`, prefix `credentials/`) | never called; the controller keeps only state and times of what the cloud answered and drops the credential itself |
  | agent (`agent/credentials.go`) | `CredentialProvider` has no implementation and no caller; nothing in the agent reads `cloud_identity` |

- **So starting the controller alone would make it worse:** it would record credentials as `active` that no container ever receives.
- **Working today:** the token signing key and its public endpoints (`/.well-known/openid-configuration`, `/oidc/jwks`), which user tokens use too.
- [ ] Confirm the production startup path on a running server first: apply such a service, show which facts and controllers exist and what the container gets.
- [ ] Decide with the user: complete the whole path, or refuse `cloud_identity` and `credential_broker` with a clear error until it is complete. The second could come first, as a small step.
- [ ] If completed: `security-audit` of the design before the code and of the code after it: token subject and audience, who may bind a service to an identity, access to `credentials/` for each node, lifetime and removal, nothing secret in
  facts, logs or events, and calls to the cloud inside a controller's `Reconcile`.
- [ ] An end-to-end test through the production wiring, from the configuration to the file or variable in the container, with a stand-in for the cloud's token service. A test that every controller of the product is started, or listed as not started with a reason.
- [ ] Correct what the documents and the changelog say about the feature until then.

Related: M379 (its design's row for cloud credentials has no effect until this works), M283 (the signing key).

### M384 — A Container Gets No Answer When a Service Address Picks the Container Itself

**Tier:** 0S · **Status:** open, before M383 (user, 2027-01-01), OpenSpec change [`container-reaches-itself`](openspec/changes/archive/2027-01-01-container-reaches-itself/proposal.md) proposal and implementation approved (user, 2027-01-01), closed on full Deploy Testbed run 53151803333 (2027-01-01), not released yet

#### Phase 384 — A Container Gets No Answer When a Service Address Picks the Container Itself (M384, product bug)

Filed on 2027-01-01 by the user's decision, found from E2E Cluster Test run 53050042878 (fda52462), which failed on `deploy-run:extra-node-address`. Older than M376 and M381.
- **Seen (cca-iso, 2027-01-01):** 16 calls from an instance of a service with 3 instances to the service's address: 4 to 8 got no answer, and only the caller's own answers were missing. The same with v1.121.5-beta (07987345af67) and with
  fda52462 (4df2444c8c21), on the eBPF, nftables and iptables nodes. Earlier releases were not tried.
- **Tried:** with `hairpin_mode` turned on for the container's bridge port all 16 calls were answered on nftables and iptables. On eBPF it changed nothing, so eBPF needs a fix of its own; why is not known yet.
- **From the code:** `buildCNIConflist` (`runtime/containerd.go`) sets up the bridge without `hairpinMode`, so the bridge does not send a packet back through the port it came from. The nodes have `bridge-nf-call-iptables` on.
- **Who is affected:** every service with an instance that calls its own service's address; with one instance every such call would fail (follows from the cause, not tried).
- **Effect on the tests:** the check takes the instance with the lowest ID on worker-1 as its client, so it fails only when that is a `whoami` instance. E2E fails now and then until this is fixed; do not rerun it until green.
- [x] A regression test first, for every data plane: an instance calls its service's address until every instance, itself included, has answered. It fails on today's code. `deploy-run:service-reaches-itself` and the Go tests in the change's specs, recorded failing first.
- [x] Find out why eBPF does not answer with `hairpin_mode` on. **Found (2027-01-01): the loopback interface `lo` is down in every container, with every data plane.** eBPF rewrites the address when the container connects, so a call to itself
  goes straight to the container's own IP, which Linux sends over `lo` and never over the bridge. `createNetworkNamespace` (`runtime/containerd_netns_linux.go`) leaves `lo` as the kernel makes it, down, and go-cni is set up without its loopback network.
  - cca-iso, build 4df2444c8c21, `m370pn` with 3 instances, 16 calls per state, `lo` set back afterwards: `lo` was down in all 22 containers of the three nodes. eBPF: 5 calls without an answer with `lo` down, 0 with `lo` up. A call to the
    container's own IP: 0 of 16 answered with `lo` down, 16 of 16 with `lo` up, on all three nodes.
  - nftables and iptables still need `hairpin_mode`: with `lo` up, 2 and 1 of the 16 calls to the service's address got no answer.
  - Wider effect: nothing in a container can reach `127.0.0.1` or its own IP. `127.0.0.1` was tried only in a private namespace on d5560 (no answer with `lo` down, answer with `lo` up), not in a container.
  - The network tests set `lo` up themselves (`linkNamespace`, `egresstest`), so they cannot see this.
- [x] Decide (user): `lo` is fixed within M384, or as a milestone of its own before it. **Decided (user, 2027-01-01): within M384.** The proposal covers both parts, `lo` up and `hairpin_mode`.
- [x] Decide how containers that already run get the setting after an upgrade, and which source address the container sees on a call from itself. **Decided (user, 2027-01-01):** at their next start, an orderly agent restart included; the source address stays what each data plane gives.
- Checklist from here on: the change's `tasks.md`.
- A second sighting, a connection reset with a cookie-sticky gate on nftables, is a fault of its own: moved to "Unscheduled work".

Related: M375 (the check that met it). Evidence: `~/ccattler-handoff/m381-2026-12-31/results/` (`selfvip-release.txt`, `e2e-53050042878.log`); scripts on cca-iso's host in `~/m336-iso/m358/selfvip/` (the `lo` check: `lorun.sh`, `lonode.sh`, `lorun.out`).

### M385 — Container Runtime Contract Suite

**Tier:** 0S · **Status:** open, after M384 and before M383 (user, 2027-01-01), no OpenSpec change yet, implementation not approved

#### Phase 385 — Container Runtime Contract Suite (M385, tests)

Filed on 2027-01-01 by the user's decision, from the analysis of M384. It follows M304's rule (one contract suite per replaceable component) for the one component that M306 to M309 leave out.
- **Why (M384):** the containerd runtime has made its containers' network itself since 36fd78a7 (2026-10-26) and left `lo` down; with nerdctl `lo` is up. Six Go files of the tests build containers of their own and set `lo` up by hand, so they
  tested a state that CCattler was supposed to create, not the one it created. Nothing asked a real container.
- **Why (M384's testbed check):** the service name was a setting in one place and fixed as `whoami` in another, and its self-test used only that default.
- **The common fault:** the test and the product shared an assumption, instead of the test checking what the product does from outside.

**First deliverable:** the contract for loopback and self-reachability, with real containers.

| Contract | What must be observed |
|---|---|
| Loopback | `lo` exists, is up, and `127.0.0.1` answers inside the container |
| Self-reachability | the container reaches itself by its own IP and through its own service address |
| Production creation | both hold for a container made by the same code path as a real workload, with no repair by the test |
| Restart | both still hold after a container restart and an agent restart |
| Runtime coverage | the same assertions run for every supported runtime, taken from the production wiring (`runtime/backends.go`) |
| Configuration | the checks work with service names and addresses that are not the defaults |

**Acceptance criteria (user, 2027-01-01):**
- [ ] The subject is created by the production path. Each contract states what is true from outside, not how it is done.
- [ ] Fixture contamination: a guard finds test setup that does the product's work, such as `ip link set lo up`. It tells deliberate tests of hand-made networks, each documented with its reason, from ordinary container creation; a text search alone is not enough.
- [ ] Configuration consistency: one source for a check's service name, address and other parameters, used by setup and assertions alike; one test with names that are not the defaults.
- [ ] Mutation checks: each contract is broken on purpose and must then fail for the expected reason.
- [ ] Skip accounting: every required pair of runtime and contract has a result: passed, failed or blocked. A required test that is skipped is a failed verification; a runtime that was not exercised means the milestone has not passed.
- [ ] Each result records the runtime and its version, the network implementation, the relevant configuration and the build's SHA.
- [ ] A regression of this kind adds a named contract assertion, not only a test of its own. The rule goes into `design/TESTING.md`, "Contract suites".

**Three levels:** normal CI (unit tests, fixture guard, contract definitions, configuration and mutation tests that need no cluster); a privileged runner (real containers and runtimes, nothing repaired by the fixture); the Deploy Testbed (the
required matrix on a real cluster).

**Out of scope:** what belongs to the data plane (M306) and storage (M307) suites. Service routing between nodes, DNS and storage come in only where they are the runtime adapter's own responsibility.

**To decide in the proposal:**
- [ ] Which runtimes are "supported" and so required. Production can select `containerd`, `container` (nerdctl) and `process`; a process has no network of its own, so its result for these contracts has to be stated, not left out.
- [ ] Where the privileged level runs, and how nerdctl gets there: no cca-iso node has it installed.
- [ ] Which of today's tests are skipped in CI. Whether GitHub's runners allow the unprivileged namespaces that M384's tests need is not checked yet.

Related: M384 (the bug), M304 (the pattern, the store suite), M306 to M309 (the other suites), M259 (the CI style checks, for the guard).

### M386 — Gate Traffic Selection: Design

**Tier:** 2 · **Status:** open, feature, after the open bugs, no OpenSpec change yet

#### Phase 386 — Gate Traffic Selection: Design (M386, design only)

Filed on 2027-01-01 by the user's decision, from the question of how CCattler can offer the usual deployment strategies. **One design milestone first; implementation milestones are filed only after this design is approved.**

**Two separate systems, not seven mechanisms:**
- **Instance rollout** (how new instances replace old ones): rolling update exists, and ramped is the same with `max_unavailable 1`. Recreate is missing. The existing rolling update is not redesigned.
- **Traffic selection** (which version gets a request): blue/green, canary, A/B testing and shadow share one mechanism in the HTTP gate. Today a gate names exactly one service (`RouteDecl.ServiceName`, `lang/ast.go`).

**Decided (user, 2027-01-01):**
- The gate selects the service first; service discovery then selects an instance. Weights are shares of traffic and do not depend on instance counts. This replaces the earlier idea of repeating backends in a list.
- Selection is stable for a user or session when the gate is configured to be sticky. A/B testing needs stable cohorts, from a configured cookie or a trusted user identifier, not a random choice per request.
- A configuration change is applied atomically. A backend with weight 0 gets no ordinary traffic. An unavailable backend cannot silently receive traffic. The distribution can be observed per backend.
- Weighted splitting gives a canary by hand. Automatic promotion is not built before per-version metrics are trustworthy (Gate L7 Metrics).
- Mirroring is opt-in, asynchronous and bounded, restricted to named methods and routes, and never affects the original response. GET alone is not proof that a request is safe to repeat.

**The design settles:**
- [ ] Backend selection and the meaning of weights, with the syntax (`backend shop-v1 weight 90` is a proposal only).
- [ ] Sticky sessions: how they work with weights, and what happens to existing sessions when a weight changes or becomes 0.
- [ ] Atomic updates: what "atomic" covers, since every node's agent runs its own gate proxy.
- [ ] Unavailable backends: does the traffic go to the other backend or get an error, and how is that shown?
- [ ] Observability: which figures per backend, and what Gate L7 Metrics has to deliver for them.
- [ ] Which gates can split: a gate without `sticky` or `tls` only forwards connections today. Calls between services inside the cluster do not pass a gate; state that limit or plan for it.
- [ ] Ownership: may a gate send traffic to services of different tenants?

**Planned split after approval (not filed yet):** 1. weighted backends (canary, blue/green by hand); 2. header and cookie matching (A/B testing); 3. request mirroring (shadow); 4. progressive rollout controller (automatic canary, needs Gate L7 Metrics); 5. Recreate, an instance rollout policy
that does not depend on the others. It causes an outage on purpose and is only an explicit choice; start-new-then-stop-old stays the default.

## Unscheduled work

- [ ] Test bug, not identified: one `go test -race ./controllers/...` run failed on 2026-12-27 during M370's final review (45e6f634) and passed three times after it without a code change. The name of the test was not kept. Next time it fails: keep the whole output.
- [ ] Kernel crashes on cca-iso-worker-1 (Ubuntu 7.0.0-48), twice on 2026-12-27, separate from M372, cause not known: [record with both logs](design/plans/kernel-crashes-cca-iso.md). On `process did not end within 10s after SIGKILL` read the kernel log first.
- [ ] Test bug: `TestServiceWithoutVolumeUnaffected` (`integration/storage_test.go`) gives four instances 5 s to run; in one full `-race` run on 2026-12-27 (M372) that was too short on a loaded machine. It passed alone five times and in a whole integration run. No integration test sets a data plane or VXLAN, so M372's wait does not apply to it.
- [ ] Test bug: `TestE2EAirflowDagLoadJudgementReadsTheEvidence` expects a pass at exactly second 120 and got 119 in the same run (`airflow_dag_load_selftest.sh`, untouched by M372).
- [ ] Test bug: `TestServiceChangesUnderTraffic/nftables` (`network/nftables_lifecycle_linux_test.go`) uses up the client's local ports on a fast machine. Full suite on d5560, 2027-01-01 (product code of fda52462): 1098 of 29311 new connections failed with
  `cannot assign requested address`. The client has 28,232 local ports (32768 to 60999); 28,213 succeeded and 20 were held open. Not rerun. Options: limit the number of connections, or widen the port range in the test's own namespace. Look at `TestInstanceChangesUnderTraffic` too, which connects the same way.
- [ ] Test bug: `TestNetworkPartition_EndpointStaleness` (`integration`) timed out on "endpoints created" when `go test -race` ran `./runtime ./runtime/egresstest ./integration` together on d5560 (2027-01-01, M384). The same command on ecc8c7dd, without M384, failed it the same way, and `TestNodeFailureUpdatesNetworking` and
  `TestControlPlaneRestart_NoDataLoss` too. `./integration` alone with `-race` passed on both. So: too little time under load. Logs: `~/ccattler-handoff/m384-2027-01-01/` (`race.log`, `base_race_loaded.log`).
- [ ] Possible product bug, found during M384 (2027-01-01), not investigated: on the nftables node (cca-iso-worker-1) containers got a connection reset from the address of `m356-new`, a service with a plain-HTTP gate with cookie stickiness. The node
  itself, and containers on the iptables and eBPF nodes, got answers. Seen with one service, not tried with an older build. Possible cause, not proven: the rule redirects to a proxy that listens only on localhost. Scripts: `~/m336-iso/m358/selfvip/` on m4800.
- [ ] Test bug: `TestHangingOtherVariantHoldsUpNoParallelStop/hanging_removal` (`runtime/network_variant_test.go`, M376) failed once in CI with `-race` (Test 53151803824, 2027-01-01): 12 starts took 1.977 s, the limit is 1.583 s (the healthy time of 0.083 s and one and a half times the 1 s limit of a
  call). Two readings that hang would take at least 2 s, so it was one reading and about 0.9 s of a busy runner. The same product code passed in 53144661998 and 53147379412. Not rerun. Option: count the readings that hang instead of measuring the time.
- [ ] Check gap (M375): `deploy-run:extra-node-address` ends with "not proven" when only `whoami` is deployed, which is the default of a hand-started E2E run. The disabled-node check before it leaves worker-1 without a container. Seen in E2E 53149539469
  (2027-01-01). A push run deploys `whoami,wordpress`. Options: the same default for hand-started runs, or a container of the check's own.
- [ ] Test bug: `TestScheduledScalingSetsMinimumDuringWindow` (`integration/phase10_test.go`) fails when it runs between 23:59 and midnight: its window ends at `23:59`, which `isWithinScheduleWindow` excludes. Seen 2026-12-26, 23:59:19.
- [ ] `website/operations/disaster-recovery.md`, "Verifying the active leader", reads the key `/ccattler/leader`; the leader is in `/ccattler/leader/controlplane/holder`.
- [ ] Found while fixing M372 (2026-12-27), read in the code, **not reproduced**, older than M372: (a) `bridgeFDBEntryExists` (`agent/vxlan.go`) matches part of an address, so with nodes `x.x.x.20` and `x.x.x.2` the second gets no flood entry; its unicast entry is still written. (b) iptables: after a killed agent, the jumps of services deleted meanwhile stay in `CCA_SERVICES`; with addresses used again (M213) they would win over the new service. Needs a way to delete services, so fix it before or with M206. (c) iptables: a service's jump comes before a sticky gate's jump on the same address and port, so the gate's chain is never reached and **sticky gates do not stick at the service address** (the order was seen with real iptables in a namespace on 2026-12-27; needs its own milestone).
- [ ] Cookie gates are not limited in number (M372's targeted review, M1, 2026-12-27, Medium): each opens a listener on every node; about 28,000 of them use up a node's local ports, so its network setup fails, init steps wait (M372) and the node's own new connections fail. Needs `workload.create` for the whole cluster. Options: a limit checked at apply, or one listener for all cookie gates. Priority: user.
- [ ] Minor cleanup, cosmetic (seen 2026-12-30 on cca-iso during M379): a stateful instance that is created again and waits, `pending`, for its drained node still shows its old status reason, for example `running`. No milestone of its own (user, 2026-12-30): fix it when that status transition is next touched; M368 stays closed.

### Runner hardening (unscheduled; architecture review 2026-11-10)

- [ ] Keyring watch has no backoff when `Watch` keeps returning a closed channel (M215 review SA3): `RunKeyringWatch` re-subscribes and refreshes in a hot loop; add a short delay before re-subscribing
- [ ] Flaky `TestControlPlaneRestart_NoDataLoss` (integration/ha_resilience_test.go:230): failed once in CI on 089a4ff ("running instances during outage: got 3, want 9") after killing controller groups and a fixed 200 ms sleep; passes 8/8 alone and 3/3 as a full package under -race locally. Replace the sleep-then-assert with a `waitFor` on the condition the test means. **Failed again 2026-11-23** in Test run 45219583500 on e2549e2 (got 6, want 9; the log shows rebalancing during the test, i.e. M267's stop-and-replace moves); flagged by all three external reviews of 2026-11-23 because it keeps master's Test workflow red; to be fixed with M267 or right after it. **Seen again** in M265's local `-race` run (got 6, want 9; its archived tasks.md 3.1) and **2026-12-10** in M304's main-session check of 33415c3: `go test -race -short -count=1 -tags etcd_integration ./...` failed only here (got 6, want 9; 20 packages ok), while the lead developer's run of the same command on the same code passed. It was recorded and not rerun. Log: M304 scratchpad `m304-main-verify-tagged.txt`. **2026-12-11:** in M304's round 1 rework run of the same command on 56b21d1 (got 6, want 9). That is 2 of the last 3 local tagged runs. Recorded in M304 tasks.md 3.4, not rerun.
  - **Diagnosis, 2026-12-11 (user decision: diagnose before any fix):**
    - The 2026-11-23 attribution to M267's moves is wrong for this test. Its services never opt in to rebalance,
      and rebalance has been opt-in since 23070d5 (2026-11-04; `findMovableInstances`, scheduler/scheduler.go:864).
    - The "rebalancing" log line in run 45219583500 is printed before the opt-in filter, in a log shared with
      parallel tests.
    - Confirmed test defect: `killControllerGroup` (integration/controller_isolation_test.go:125) only cancels, and
      never waits for the runner's done channel. It does not by itself explain 3 instances not running.
    - One instrumented run was made in a throwaway worktree on 97695a6, never committed. It recorded a whole-store
      snapshot when the test was healthy, every change after it with wall-clock time, and one-revision snapshots
      around the assertion's read.
    - The command was `go test -race -short -count=1 -tags etcd_integration ./...` with etcd 3.5.16.
    - The first attempt is not counted: it had no etcd binary, so the etcd tier failed at startup (testbed fault).
    - The valid run passed: all 21 packages ok, with the etcd tier running (`store` 72.9 s). **Result:
      inconclusive**, and not rerun.
    - **Next step:** fix nothing until a failure is captured with this state: the snapshots and the change log
      above. The instrumentation was not kept.
      - A late heartbeat causing a false node failure gets its own bug milestone.
      - A test synchronization problem gets the shutdown barrier (wait for each runner's done channel), and the
        assertion waits on the condition that actually failed.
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
- [x] ~~Watch ordering with concurrent writers (`TestWatchEventOrdering` uses one writer)~~ — scheduled in M304 (2026-12-10, moved from M270)
- [x] ~~One integration test for the full lifecycle: deploy → scale → update image → rollback~~ — scheduled in M270
