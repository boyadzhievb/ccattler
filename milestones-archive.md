# Milestones Archive

Completed phases and milestones (M1–M169), kept for history. Active and upcoming
work, including the unfinished M136/M141/M151 checklists (renumbered M172/M192/M171),
is in [milestones.md](milestones.md). Upcoming milestones were renumbered by
priority on 2026-11-02, so M170+ in older docs refers to the old numbering.

## Implementation Phases

### Phase 0 — Foundation
- [x] Language: **Go**
- [x] Backing store: **etcd**
- [x] etcd key layout & consistency model → see [etcd-schema.md](design/etcd-schema.md)
- [x] Set up repo: `lang/`, `store/`, `scheduler/`, `controllers/`, `agent/`, `api/`, `cli/`, `types/`
- [x] Add: `runtime/` (simulator, process, container adapters), `security/` (authZ, quota, network), `identity/` (local, mTLS, OIDC)

### Phase 1 — Fact Store
- [x] Define the store interface (Get/Put/Delete/Scan/Watch/Transaction)
- [x] Implement in-memory store (for tests and local dev)
- [x] Implement etcd adapter (distributed production) — see Phase 15
- [x] Store integration tests — concurrency, watch ordering, transaction conflicts

### Phase 2 — Domain Language & Parser
- [x] Design formal grammar for the DSL
- [x] Write lexer/parser → AST
- [x] AST → facts compiler (the human-to-machine boundary)
- [x] Validation layer — image refs, port ranges, resource units, duplicates
- [x] `apply` command — parse file → compile → transactionally write facts

### Phase 3 — Reconciliation Engine
- [x] Controller framework — generic watch → reconcile → write loop
- [x] Instance controller (desired vs actual instance count)
- [x] Endpoint controller (running instances → endpoint facts)
- [x] Failure controller (dead instances/nodes → replacement facts)
- [x] Simulator runtime (fake world — no real processes, for semantic testing)
- [x] Deterministic reconciliation tests (state A + observation B + policy C → state D)

### Phase 4 — Scheduler
- [x] Scoring function: `schedule(requirements, nodes) → placement`
- [x] Integration with instance controller
- [x] Anti-affinity / spread rules
- [x] Resource accounting (allocated vs available per node)

### Phase 5 — Single Machine (M2 target)
- [x] Process runtime adapter (Linux processes, not containers yet)
- [x] End-to-end on laptop: `cca apply web.ccl` → facts → reconciler → real processes
- [x] `cca status` showing SERVICE / DESIRED / RUNNING / CPU
- [x] `cca metric set web cpu 90` for simulated autoscaling feedback
- [x] Container runtime adapter (containerd) — pull, start, stop
- [x] Health checking (HTTP, TCP, exec probes)
- [x] Graceful shutdown (SIGTERM → grace period → SIGKILL)
- [x] Node agent with observer/reconciler/reporter

### Phase 6 — Three Machines (M3 target)
- [x] Logical node simulation (3 fake nodes on one laptop)
- [x] Multi-node agent registration, leases, heartbeats
- [x] Distributed scheduling across nodes
- [x] Node failure detection (lease expiry → unreachable → reschedule)
- [x] `service web { instances 10 }` distributes across nodes
- [x] Simulated node kill → verify convergence

### Phase 7 — Networking
- [x] Instance IP allocation from pool
- [x] Endpoint aggregation
- [x] DNS / service discovery (CoreDNS integration or custom)
- [x] Load balancing (per-node proxy or centralized)

### Phase 8 — Storage
- [x] Volume facts and attach/mount lifecycle
- [x] Constraint enforcement (exclusive attach, node compatibility)
- [x] Storage driver interface (local, NFS, cloud block)
- [x] LocalPathStorageProvider — host directories, bind-mounted into containers (M164)
- [x] NFSStorageProvider — shared NFS mount, ReadWriteMany cross-node (M164)
- [x] Runtime volume pass-through — Spec.VolumeMounts → containerd OCI bind mounts / nerdctl -v (M164)
- [x] Agent --storage-backend/--storage-dir flags, Ansible nfs-client role (M164)

### Phase 9 — Failure & Chaos Testing
- [x] Kill node — does the system reschedule?
- [x] Kill agent — does the lease expire and trigger recovery?
- [x] Kill scheduler/controller — does another instance take over?
- [x] Network partition — do both sides stay safe?
- [x] Restart etcd — does the cluster converge?
- [x] The only question: **does the system eventually converge to desired state?**

### Phase 10 — Policies & Autoscaling
- [x] Unified scaling engine (signal → policy → recommendation → constraints → desired state)
- [x] Horizontal autoscaling (CPU, memory, RPS targets)
- [x] Vertical autoscaling (resource requirement changes, in-place resize vs replace)
- [x] Event-driven scaling (queue depth, custom metrics)
- [x] Scheduled scaling (time-based minimums)
- [x] Stabilization windows (scale-up 60s, scale-down 5m, no oscillation)
- [x] Multi-policy resolution (single decision function, no competing writers)
- [x] Quota-aware scaling (tenant limits visible, not silently capped)
- [x] Cluster autoscaling (unsatisfied demand → desired nodes → infra provider)
- [x] Intent layers (user, autoscaler, policy — derived effective state)
- [x] Placement constraints (architecture, zone, spread, affinity)
- [x] Rolling update controller with max_unavailable/max_extra
- [x] Rollback on health check failure

### Phase 11 — API, CLI & Security
- [x] Query API (GET/QUERY/APPLY/WATCH)
- [x] CLI tool (apply, get, scale, watch, status)
- [x] Internal CA with ECDSA P-256, short-lived leaf certificates
- [x] mTLS server and client TLS config generation
- [x] Certificate auto-rotation (CertificateRotator with configurable threshold)
- [x] Node enrollment (`cca join` with bootstrap token → CSR → certificate)
- [x] Human auth via OIDC/OAuth2
- [x] RBAC: roles with fact-prefix permissions (6 builtin roles)
- [x] ABAC: attribute-based policies (team isolation, production gates), combined RBAC+ABAC
- [x] Per-controller least privilege (builtin roles: node-agent, scheduler, controller)
- [x] Authorized Store wrapper (authN + authZ on every operation)
- [x] Config subsystem — DSL `config` block (env vars + config files), config facts in store
- [x] Secrets subsystem — AES-256-GCM encrypted store, grant-based access
- [x] Secret grants — `secret(name, path)` in DSL, grant checked before delivery
- [x] Secret delivery — file-mounted, lifecycle-aware (materialize on start, remove on stop)
- [x] Secret rotation — overwrite file on each reconciliation cycle, no restart required
- [x] Node agent config/secret materialization — env vars + secrets resolved and delivered at start time
- [x] Workload-to-workload network policies (identity-based, deny-by-default)
- [x] Immutable audit log (principal, action, target, decision, policy)
- [x] Cluster bootstrap (one-time token, validated once, then destroyed)

### Phase 12 — Multi-Tenancy
- [x] Tenant model (tenant facts, ownership relations)
- [x] Hierarchical naming (`/tenant/service`)
- [x] Resource quotas per tenant (admission checks)
- [x] Fair scheduling (weighted tenant priorities, borrowable guarantees)
- [x] Identity-based network isolation (SPIFFE identities, derived firewall rules)
- [x] Secret isolation (tenant-scoped, encrypted delivery)
- [x] Shared service exports/imports
- [x] Tenant lifecycle (create → provision boundaries, delete → garbage collect)
- [x] Policy gates pipeline (syntax → schema → authZ → quota → security → mutation → commit)
- [x] Per-tenant audit views

### Phase 13 — Extensibility & Hardening
- [x] Typed fact schemas for plugins
- [x] Custom controller SDK
- [x] Append-only event log for audit trail
- [x] Metrics (reconciliation latency, scheduling decisions, instance transitions)
- [x] Multi-node control plane with leader election (3 or 5 control-plane nodes)
- [x] Stateless controllers — multiple copies, shared state, automatic failover

### Phase 14 — Store & Controller Correctness
- [x] Deep-copy fact values on read paths (Get returns shared []byte with internal map)
- [x] ErrStoreClosed guards on all store methods (Get/Put/Delete/Scan/Watch/Transaction reject after Close)
- [x] Idempotent Put (skip revision bump and event when value is unchanged)
- [x] Atomic transactions (one transaction = one revision, not one per operation)
- [x] Watch context cancellation (unregister watcher when ctx.Done fires)
- [x] Runner errgroup lifecycle (cancel all controllers on failure, wait for all to finish)
- [x] Periodic resync timer (30s full reconciliation as correctness backstop)
- [x] Controller restart with exponential backoff (100ms → 500ms → 1s → 2s → 5s → 30s max)
- [x] Health check interval scheduling (respect DSL `every 10s` instead of checking every tick)

### Phase 15 — Distributed State (etcd)
- [x] Add go.etcd.io/etcd/client/v3 dependency
- [x] Implement EtcdStore (store/etcd.go) — full StateStore interface over etcd v3 API
- [x] Key prefix namespacing — multiple CCattler clusters can share one etcd instance
- [x] Idempotent Put — Get-compare-skip to avoid unnecessary revision bumps
- [x] Watch bridging — etcd watch channel → CCattler Event channel with goroutine forwarding
- [x] Transaction mapping — Compare/Op → etcd Txn (Revision==0 → CreateRevision==0 check)
- [x] Integration tests (store/etcd_test.go) — build tag `etcd_integration`, 15 test functions
- [x] Wire EtcdStore into CLI (`cca run --store etcd --endpoints localhost:2379`)

### Phase 16 — Multi-Process Architecture
- [x] `cca server` command — runs controllers + API against shared etcd store
- [x] `cca agent --node-id <id>` command — runs node agent against shared etcd store
- [x] Update `cca apply` to accept `--store etcd` for writing facts to shared store
- [x] End-to-end test: etcd + server + agent + apply workflow

### Phase 17 — Init Lifecycle & Observability
- [x] Init step types — `InitStepState` (pending/running/succeeded/failed), `InitPhase` (pending/running/complete/failed)
- [x] Init step fact keys — desired step definitions (exec, timeout, retry) and observed step state/reason
- [x] DSL `init` block — parsed into `InitStepDecl`, compiled to init step facts per service
- [x] Init controller — watches desired init steps + observed results, derives per-instance init phase
- [x] Agent init execution — sequential steps with timeout, exponential backoff retry, state reporting
- [x] Runtime `Exec` interface — ExecSpec on all three runtime adapters (simulator, process, container)
- [x] Observability telemetry — agent collects per-node workload count and per-instance CPU/memory
- [x] `cca top` command — node and workload resource utilization tables
- [x] API enrichment — InstanceStatus includes CPU, memory, init phase, restarts; NodeStatus includes utilization
- [x] Init controller wired into all runner creation sites

### Phase 18 — Probes & Readiness Gates
- [x] Probe state types — `StartupProbeState` (pending/succeeded/failed), `LivenessProbeState` (healthy/unhealthy/unknown), `ReadinessProbeState` (ready/not-ready/unknown)
- [x] Probe fact keys — desired probe config (method, path, port, interval, timeout, thresholds, initial_delay) and observed probe state per instance
- [x] DSL `startup`, `liveness`, `readiness` blocks — parsed into `ProbeDecl`, compiled to probe facts per service
- [x] Agent probe execution engine — per-instance per-probe-type tracking with consecutive success/failure counters
- [x] Startup gating — liveness and readiness probes blocked until startup probe succeeds
- [x] Readiness-gated endpoints — endpoint controller only includes instances with readiness=ready (or no readiness probe configured)
- [x] API enrichment — InstanceStatus includes startup, liveness, readiness probe state fields
- [x] Reuses existing CheckHealth infrastructure for HTTP and TCP probes

### Phase 19 — Container Default & Remote Management
- [x] Container runtime as default — `cca agent` defaults to `--runtime container`, process runtime is opt-in via `--runtime process`
- [x] MCP server (`cmd/mcp/`) — JSON-RPC 2.0 over stdio, 14 guardrailed tools for remote management
- [x] MCP guardrails — no arbitrary command execution, validated parameters, component allowlist, output truncation
- [x] MCP tools: git (status/log/pull), build, test, cluster status, process list, container list, component logs, stop/start/deploy, apply config, disk usage
- [x] Injection prevention — command injection blocked (exec.Command, no shell), path traversal blocked, package path regex validation
- [x] Auto-logging hook — PostToolUse hook on Bash tool auto-logs commands to COMMAND_HISTORY.md with sensitive data filtering
- [x] Sensitive data redaction — SSH key paths, passwords, tokens, Bearer headers, long base64 strings filtered from command log
- [x] Auth token — `--token` or `--token-file` flag, constant-time comparison, blocks all requests if invalid
- [x] Read-only mode — `--read-only` flag hides mutation tools from list and blocks execution
- [x] Structured audit log — `--audit-log` flag writes JSON entries (timestamp, tool, args, duration, success/error) with sensitive arg redaction

### Phase 20 — Multi-Host Server
- [x] `--listen` flag — `cca server` binds to configurable address (default `0.0.0.0:9770`) instead of hardcoded localhost
- [x] `--tls` flag — auto-generates ephemeral CA and server certificate with auto-rotation
- [x] mTLS enforcement — API server requires and verifies client certificates via TLS 1.3
- [x] CA certificate output — writes `ca.pem` to `.ccattler/` data directory for agent/client trust
- [x] Certificate auto-rotation — `CertificateRotator` renews server cert at 70% of TTL
- [x] Rotator-based mTLS test — validates rotator + mTLS handshake + unauthenticated rejection
- [x] `--cert`/`--key`/`--ca` flags — load external PEM certificates for server and agent (replaces auto-CA)
- [x] `loadServerTLSConfig()` — reads cert/key/CA from disk, returns mTLS tls.Config
- [x] Agent TLS flags — `cca agent --cert/--key/--ca` for agent-side mTLS credential loading
- [x] Vagrant + Ansible deployment — `deploy/` directory with dual-provider Vagrantfile (libvirt + VirtualBox) and 5 Ansible roles
- [x] Deployment plan updated — dual-provider testing on Linux, libvirt primary, VirtualBox secondary
- [x] Multi-host demo — real cluster across testbed-100.43 (ctrl+worker-2) and testbed-100.215 (worker-1), 4 nginx + 2 redis containers, accessible from LAN

### Phase 21 — VIP Data Plane
- [x] `DataPlaneProvider` interface — pluggable VIP forwarding abstraction (`ReconcileVIPDataPlane`, `Cleanup`)
- [x] `ServiceVIPConfig` / `DataPlaneBackend` types — describe desired forwarding state per service
- [x] `IptablesDataPlane` implementation — iptables nat-table DNAT rules with round-robin via statistic module (--mode nth), per-service chains (`CCA_SVC_*`), `CCA_SERVICES` main chain, `cca0` dummy interface for VIP addresses
- [x] `SimulatorDataPlane` implementation — records reconciliation calls for test verification
- [x] Agent data plane reconciliation — reads VIP + endpoint facts, resolves local (container IP) vs remote (host IP + host port) backends, calls data plane provider each tick
- [x] Cross-host backend resolution — local instances use container IP:port, remote instances use node advertise address + Docker host port mapping
- [x] Node advertise address — `--advertise-address` flag on agent, published to store for cross-host resolution
- [x] Host port tracking — `ContainerRuntime.HostPortForInstance()`, agent publishes host port facts after container start
- [x] Fact keys — `observed/node/{id}/address` for node LAN address, `observed/instance/{id}/hostport` for Docker host port mapping
- [x] Local backend host port resolution — agents use `127.0.0.1:<hostPort>` for local backends instead of container IP:port when no Docker network IP is assigned
- [x] POSTROUTING MASQUERADE for cross-host DNAT — fixes source address for packets DNAT'd to remote hosts (mirrors kube-proxy masquerade)
- [x] End-to-end test — `curl http://10.200.0.1:80` round-robins across 4 nginx containers on testbed-100.43 and testbed-100.215, redis VIP returns `+PONG`

### Phase 22 — Node Enrollment
- [x] `POST /api/enroll` endpoint — validates join token, issues certificate, binds RBAC role, returns cert/key/CA
- [x] Server enrollment wiring — auto-CA mode creates `EnrollmentService`, TLS uses `VerifyClientCertIfGiven` with middleware enforcing client certs on all non-enrollment endpoints
- [x] `cca token create` — generates join token stored in etcd, prints join command
- [x] `cca token list` — shows active (non-expired) tokens with masked values
- [x] `cca token revoke <token>` — removes a join token from the store
- [x] `cca join <server> <token> --node-id <id>` — contacts server, presents token, receives and writes cert/key/CA to `.ccattler/`
- [x] `--ca-cert` flag for join — verifies server certificate against provided CA (recommended for production)
- [x] Agent cert auto-discovery — detects `.ccattler/node.pem`, `node-key.pem`, `ca.pem` when no `--cert/--key/--ca` flags provided
- [x] Local IP detection — `cca join` automatically includes node's non-loopback IPv4 addresses in the certificate
- [x] Enrollment tests — token validation, certificate issuance, token consumption (one-time use), field validation

### Phase 23 — Service Networking & Placement
- [x] Cross-host endpoints — EndpointController uses nodeAddress:hostPort instead of 127.0.0.1 for remote instances
- [x] DNS server wired to CLI — `cca server --dns` starts UDP DNS resolving `*.cca.local` → VIP (default `:15353`)
- [x] UserSpaceProxy HTTP reverse proxy — routes by Host header with round-robin load balancing, replaces unreliable iptables DNAT
- [x] Proxy wired to CLI — `cca agent --proxy` starts HTTP proxy on configurable address (default `0.0.0.0:80`)
- [x] Placement fact keys — `placement/require/{label}`, `placement/prefer/{label}`, `placement/accept/{label}`, `observed/node/{id}/label/{label}`, `observed/node/{id}/restrict/{label}`
- [x] Placement DSL — `require label = value` (hard constraint), `prefer label = value` (soft preference), `accept label` (tolerate restricted nodes)
- [x] Scheduler placement logic — filters by require labels and node restrictions, scores by prefer labels, combined with existing architecture/zone/resource constraints
- [x] Human-readable naming — replaces K8s "affinity/anti-affinity/taints/tolerations" with require/prefer/restrict/accept
- [x] Ansible DNS + proxy — server template enables `--dns`, agent template enables `--proxy` by default
- [x] Ansible examples download — controlplane role fetches `.ccattler` examples from GitHub repo at deploy time
- [x] Ansible testapp role — deploys test service after cluster is up
- [x] Install script Ansible fix — `install.sh` and `install-demo.sh` wrap ansible-playbook in python3 Popen to avoid non-blocking IO errors
- [x] Website install docs — clarified passwordless SSH prerequisite and inventory editing flow

### Phase 24 — CLI & UX
- [x] `cca describe <service|node|instance>` — detailed single-resource view showing all related facts, health state, placement, recent events
- [x] `cca events [--follow] [--service <name>]` — real-time event stream with optional filtering by service
- [x] `cca diff <file>` — dry-run apply that shows what facts would change (added/modified/removed) without committing
- [x] ~Colored terminal output~ — dropped: data is already readable without colors, not worth the complexity
- [x] Better error messages — DSL parse errors show line/column with source context, runtime errors suggest corrective actions
- [x] Shell completions — bash and zsh completion scripts for commands, subcommands, and resource names (generated from `cca get` output)
- [x] `cca get` column formatting — aligned columns, human-readable durations (e.g. "3m ago" instead of timestamps), truncation for long values
- [x] API `describe` endpoint — `GET /api/describe?type=service&name=web` returns aggregated detail view

### Phase 25 — Observability
- [x] Prometheus `/metrics` endpoint on API server — reconciliation duration, scheduling decisions, instance state transitions, store operation latency, active watches
- [x] Structured JSON logging — configurable log level (debug/info/warn/error), JSON format for machine consumption, human-readable format for terminal
- [x] `cca logs <service> [--follow] [--instance <id>]` — aggregate container stdout/stderr logs across instances
- [x] Health endpoint — `GET /healthz` returns controller health, etcd connectivity, certificate expiry status
- [x] Grafana dashboard templates — cluster overview (nodes, instances, services), per-service detail (instances, health, restarts), per-node detail (CPU, memory, workloads)
- [x] Alert rule templates — node unreachable, instance crash-looping, scheduling failures, certificate approaching expiry, etcd latency

### Phase 26 — P0 Correctness
- [x] Runtime observation authoritative — add `InstanceStarting` state, agent observes via `Status()` after `Start()` instead of treating action as truth
- [x] Remove 127.0.0.1 fallback — no IP assigned without NetworkProvider, health/probes skip when IP unavailable
- [x] Watch overflow → full resync — agent handles `EventOverflow` on placement watch, `Watch()` contract documented
- [x] Init restart-safety — stale "running" init steps treated as failed on agent restart, re-executed with retries
- [x] Decouple probes from reconciliation — independent `runProbeScheduler` goroutine with own ticker
- [x] Race/concurrency tests — agent runs with `-race`, concurrent reconciliation + probes verified safe
- [x] Agent restart lifecycle tests — restart during starting, running, and init phases all converge correctly

### Phase 27 — Storage Resilience
- [x] Volume migration on node failure — VolumeMigrating state, migration metadata (source node), force-detach → migrating → reattach lifecycle, migration metadata cleared after reattach
- [x] Volume snapshot before migration — SnapshotVolume in StorageProvider, controller snapshots before force-detach, last_snapshot fact recorded
- [x] Storage health monitoring — VolumeUsage in StorageProvider, agent reports used_bytes/capacity_bytes, `cca top volumes` command
- [x] Volume resize — ResizeVolume in StorageProvider, controller detects desired size != observed size, expand-only
- [x] Volume replication — desired replicas config, replica_count/replica_state observed facts, syncing state on scale-up

### Phase 28 — Identity DSL & Facts
- [x] `CloudIdentityDecl` AST node — provider, role, service_account, pool, client_id, tenant_id
- [x] `CloudIdentityBindingDecl` AST node — identity name, mount path, deliver mode (credentials or token)
- [x] `CredentialBrokerDecl` AST node — oidc_issuer, credential_ttl, refresh_before
- [x] DSL `cloud_identity` top-level block — provider-specific fields (aws: role ARN, gcp: service_account+pool, azure: client_id+tenant_id)
- [x] DSL `cloud_identity` in service block — binding with mount path and deliver mode
- [x] DSL `credential_broker` top-level configuration block
- [x] DSL validation — provider-specific required fields (aws: role, gcp: service_account+pool, azure: client_id+tenant_id), unknown provider rejection
- [x] Compiler — cloud identity facts (`desired/cloud_identity/{name}/...`), service binding facts, broker config facts
- [x] Fact key functions — `KeyDesiredCloudIdentity*`, `KeyDesiredServiceCloudIdentity*`, `KeyObservedCredential*`, `KeyDesiredCredentialBroker*`
- [x] Scan prefix constants — `ScanDesiredCloudIdentities`, `ScanDesiredServiceCloudIdentities`, `ScanObservedCredentials`

### Phase 29 — OIDC Infrastructure
- [x] OIDC signing key — ECDSA P-256 key pair for JWT signing, deterministic key ID from public key hash, `NewWorkloadTokenIssuer` and `NewWorkloadTokenIssuerWithKey`
- [x] OIDC token issuer — `MintWorkloadToken(spiffeID, audience, ttl)` creates signed ES256 JWTs with SPIFFE subject, issuer, audience, iat/exp claims, kid header
- [x] OIDC discovery endpoint — `GET /.well-known/openid-configuration` on API server via `SetWorkloadTokenIssuer`, returns issuer, jwks_uri, supported algs
- [x] OIDC JWKS endpoint — `GET /oidc/jwks` serves public signing key as JWK with EC P-256 coordinates, padded to 32 bytes

### Phase 30 — Cloud Provider Adapters
- [x] Cloud provider adapter interface — `CloudProviderAdapter` with `ExchangeToken(ctx, jwt, identityConfig) → CloudCredential` and `ProviderName()`
- [x] AWS STS adapter — `AWSSTSAdapter` validates role ARN, stub for `AssumeRoleWithWebIdentity` (requires real AWS endpoint)
- [x] GCP STS adapter — `GCPSTSAdapter` validates service_account+pool, stub for Google Security Token Service
- [x] Azure adapter — `AzureADAdapter` validates client_id+tenant_id, stub for Azure AD federated credential exchange
- [x] Credential store — `CredentialStore` with AES-256-GCM encrypted storage at `credentials/` prefix, put/get/delete/list + `SimulatorCloudAdapter` for tests

### Phase 31 — Credential Broker
- [x] Credential broker controller — `CredentialBrokerController` watches cloud identities, service bindings, running instances; mints JWT via `WorkloadTokenIssuer`, exchanges via `CloudProviderAdapter`, writes state facts
- [x] Credential broker proactive refresh — `needsRefresh()` checks expires_at against configurable `refreshBefore` window, re-issues when within window
- [x] Credential broker garbage collection — deletes state/expires_at/issued_at/error facts for instances no longer running or no longer existing
- [x] Credential state facts — `observed/credential/{instance}/{identity}/state` (active/error), `/expires_at`, `/issued_at`, `/error` written by broker reconciliation

### Phase 32 — Agent Credential Materialization
- [x] `CredentialProvider` interface in agent — `GetCredentialForInstance(ctx, instanceID, identityName) → MaterializedCredential`
- [x] `MaterializedCredential` struct — provider, keys, token, expiry, deliver mode, mount path
- [x] `CredentialFileContent()` — renders provider-specific file content and filename
- [x] `TrackedCredential` — tracks materialized credentials for cleanup on instance stop
- [x] AWS credential file format — INI-style `[default]` with access key, secret key, session token
- [x] GCP credential file format — Application Default Credentials JSON with external_account type and token file reference
- [x] Azure credential file format — raw access token file for Azure SDK
- [x] Token projection mode — `deliver token` returns raw JWT directly, filename "token"

### Phase 33 — Identity RBAC, CLI & Tests
- [x] RBAC role `credential-broker` — reads cloud_identity + service + credential_broker + instance facts, writes observed/credential and credentials/ store
- [x] RBAC update `node-agent` — added read access to `credentials/` and `observed/credential/` prefixes
- [x] `CloudIdentityStatus` in API — status endpoint includes cloud identities with provider and bound services
- [x] `cca get cloud-identities` — lists declared identities with NAME, PROVIDER, SERVICES columns
- [x] RBAC tests — credential-broker can read identities/write credentials, node-agent can read but not write credentials
- [x] API test — status endpoint includes cloud identity data with service bindings
- [x] Prior phases include deterministic tests: SimulatorCloudAdapter verifies credential lifecycle (8 broker tests), agent format tests (6 tests)

### Phase 34 — API Horizontal Scalability
- [x] Separate API server from controller runner — API can be deployed as independent replicas
- [x] Stateless API replicas — all reads/writes go directly to etcd, no local state
- [x] Leader election only for controllers — API replicas serve requests regardless of leadership
- [x] `cca server --api-only` flag — runs API without controllers (for scaling API independently)
- [x] `cca server --controllers-only` flag — runs controllers without API (leader-elected)
- [x] Load balancer readiness — `/healthz` returns ready only when etcd is reachable
- [x] Watch multiplexing — shared etcd watches across API replicas to reduce etcd load

### Phase 35a — P0 Correctness Pass (Architecture Review)
- [x] etcd Put simplification — removed CAS transaction fallback that defeated optimistic concurrency
- [x] Transaction snapshot CAS — runner guards input-set facts (not just output keys) in transactions, capped at etcd 128-op limit
- [x] VIP allocation race — resolved by input-set CAS (network VIP facts protected during allocation)
- [x] `derived/` prefix — controller-derived state separated from agent-observed state (`derived/service/`, `derived/instance/`, `derived/credential/`)
- [x] Migrated clean keys — rollout state, init phase, drain_since, credential lifecycle moved from `observed/` to `derived/`
- [x] Init dual authority resolved — agent no longer writes init phase; InitController is sole authority via `derived/instance/{id}/init/phase`
- [x] RBAC updated — `controller`, `credential-broker`, `node-agent` roles include `derived/` prefix permissions

### Phase 35 — Cloud Controller Manager
- [x] `CloudProvider` interface — node lifecycle (add/remove cloud instances), cloud load balancers, cloud routes
- [x] AWS cloud provider — EC2 instance management, ELB/NLB service load balancers, VPC route table entries (stub, requires AWS SDK)
- [x] GCP cloud provider — GCE instance management, Cloud Load Balancing, VPC routes (stub, requires Google Cloud SDK)
- [x] Azure cloud provider — VM management, Azure Load Balancer, route tables (stub, requires Azure SDK)
- [x] Node lifecycle controller — detect terminated cloud instances, cordon + drain, remove stale node facts
- [x] Cloud load balancer controller — watch services with `expose external`, create/update/delete cloud LBs
- [x] Cloud route controller — program cloud VPC routes for pod-to-pod cross-node networking
- [x] DSL `cloud` top-level block — provider, region, credentials reference, instance types
- [x] DSL `expose external <port> [protocol]` in service block — marks ports for cloud load balancer exposure
- [x] RBAC `cloud-controller` role — least-privilege permissions for cloud controllers
- [x] SimulatorCloudProvider — in-memory cloud provider for testing with call tracking
- [x] CLI `cca server --cloud-provider <name> --cloud-region <region>` — enables cloud controllers

### Phase 36 — P1 Correctness Pass (Architecture Review)
- [x] etcd `WithPrevKV()` — watch options include `clientv3.WithPrevKV()` so watch events carry previous values for state-transition detection
- [x] EventProjector from committed state — watches 4 store prefixes (observed/instance, observed/node, placement/instance, effective/service), classifies state transitions into semantic events using Prev field, replaces old `emitEventsForChanges` approach
- [x] `mergeWatchChannels` — goroutine-per-channel fan-in pattern (no busy-poll), output channel closed when all inputs close
- [x] Init runtime isolation — `Runtime.ExecInit(ctx, image, ExecSpec)` routes init commands through the runtime abstraction; container runtime uses `nerdctl run --rm`, process runtime uses host exec, simulator records calls
- [x] Multi-port endpoint model — `extractServiceExposedPorts` returns `map[string][]int`, `KeyEndpoint` takes port parameter, endpoint key is `endpoint/service/{svc}/{instance}/{port}`, one endpoint per port per instance
- [x] Agent sub-reconciler extraction — `executeReconciliationCycle` reduced from 70+ lines to orchestration-only loop; per-instance startup logic extracted to `reconcileDesiredInstance`, teardown to `cleanupUndesiredInstance`

### Phase 37 — Runtime Stats API
- [x] `ResourceStats` type — `CPUMillicores` and `MemoryBytes` fields for observed resource usage
- [x] `Runtime.Stats(ctx, id)` interface method — returns actual resource usage per workload
- [x] SimulatorRuntime Stats — returns spec's requested CPU/memory as synthetic usage for running workloads
- [x] ProcessRuntime Stats — reads /proc/{pid}/stat (CPU ticks) and /proc/{pid}/statm (RSS pages) on Linux
- [x] ContainerRuntime Stats — queries `nerdctl stats --no-stream` and parses CPU percentage + memory usage
- [x] `parseNerdctlStats` / `parseMemoryValue` — parse nerdctl stats output (CPU%, memory with MiB/GiB/KiB units)
- [x] Agent telemetry uses Stats() — `reportWorkloadTelemetry` calls `runtime.Stats()` instead of estimating from desired-state resource requests
- [x] Dead code removed — `estimateInstanceCPU`, `estimateInstanceMemory`, `parseMillicores`, `parseMemoryBytes` removed from telemetry

### Phase 38 — Project Hardening (Audit Findings)
- [x] Makefile — `build`, `test`, `test-race`, `lint`, `bench`, `fuzz` targets
- [x] `.golangci.yml` — linter configuration (govet, staticcheck, errcheck, gosec, ineffassign, unused, gocritic, misspell, gofmt)
- [x] CI test workflow — `.github/workflows/test.yml` runs `go test -race` and `golangci-lint` on push/PR
- [x] Benchmark tests — store (Put/Get/Scan/Transaction/PutParallel), scheduler (10/100/1000 instances), parser (lex/parse/full config)
- [x] Security package tests — authorized store Delete/Scan/Transaction denial, audit JSON serialization, ABAC removal/no-principal, no-principal store access
- [x] Tenant package tests — lifecycle full quota, lifecycle delete cleanup, fair scheduler no-tenants, quota usage updates
- [x] Cloud package tests — simulator terminate-nonexistent, LB backend updates, route idempotency, GCP/Azure full stub verification
- [x] Fuzz testing — `FuzzParse` and `FuzzLexer` with seed corpus covering all DSL constructs
- [x] Structured error types — `CCattlerError` with `ErrorCode` (not_found, already_exists, conflict, invalid_input, unauthorized, forbidden, quota_exceeded, internal, unavailable), `IsErrorCode()` helper

### Phase 39 — Scale-to-Zero (Warm-Zero)
- [x] DSL `idle_timeout` and `activation_timeout` keywords in horizontal scale block — parser, AST fields, compiler emits facts
- [x] Fact keys — `KeyDesiredServiceScaleIdleTimeout`, `KeyDesiredServiceScaleActivationTimeout`, `KeyObservedServiceLastRequestTime`, `KeyDerivedServiceActivationState`
- [x] `WarmZeroController` — watches desired/observed/derived services + instances + endpoints, manages activation state machine (inactive → activating → active → inactive)
- [x] Idle timeout detection — controller transitions active → inactive when `now - last_request_time > idle_timeout`
- [x] Autoscale activation override — `AutoscaleController` watches `ScanDerivedServices`, overrides recommendation to 1 when service is `activating` with recommendation=0
- [x] Proxy cold activation — `UserSpaceProxy` detects warm-zero services (idle_timeout fact present), writes `activating` state, polls for endpoints with 500ms interval, forwards on ready
- [x] Concurrent activation — per-service `activationChannel` (chan struct{}) shared across goroutines, closed once endpoints appear, all waiting requests unblock simultaneously
- [x] Last request time tracking — proxy writes `observed/service/{name}/last_request_time` as Unix millis, throttled to 1 write/sec per service
- [x] Activation timeout — configurable per service (default 30s), proxy returns 503 when exceeded
- [x] Activation webhook — `POST /api/activate?service={name}` writes activation state for non-HTTP triggers (CI, cron, queue consumers)
- [x] Controller wired into all runner creation sites (server, run, run-container)

### Phase 39a — Scale-to-Zero Audit & Hardening
- [x] Security: `types.ValidateResourceName()` at API boundaries — handleMetric, handleActivate, handleScale, handleDescribe, proxy ServeHTTP
- [x] Security: proxy Host header sanitization — rejects path traversal, uppercase, spaces, null bytes via `ValidateResourceName`
- [x] Security: DoS protection — `maxActivationWaiters = 100` per-service cap on concurrent activation goroutines, 503 on overload
- [x] Code quality: unchecked error returns fixed in `tenant/lifecycle.go` (~15 Put calls), `tenant/quota.go` (3 Put calls), `tenant/shared_service.go` (Scan + Delete)
- [x] Code quality: `types.ParseDurationSeconds()` — shared duration parser eliminates duplicate `parseDurationSeconds` in controllers and proxy
- [x] Observability: Prometheus metrics for warm-zero — `ccattler_activation_total` (counter), `ccattler_activation_duration_seconds` (histogram), `ccattler_activation_waiting_requests` (gauge)
- [x] Performance: warm-zero config cache with 5s TTL in `UserSpaceProxy.warmZeroCache` — avoids store reads on every request
- [x] Tests: WarmZeroController edge cases — inactive→active on endpoints, multiple services independent, unknown state no-op, unparseable idle timeout
- [x] Tests: warm-zero integration test — full lifecycle (inactive → activating → autoscaler override → running → active → idle timeout → inactive → scale to zero)
- [x] Graceful proxy shutdown — `httpServer.Shutdown()` with 15s timeout replaces `httpServer.Close()` for in-flight request draining
- [x] Autoscaler fix: min=0 services always participate in autoscaler loop (not skipped when no targets), enabling correct activation override and scale-back-to-zero

### Phase 40 — System Design Patterns
- [x] Circuit breaker for proxy backends — per-backend failure tracking, trip open after 5 consecutive failures, half-open probing, 503 when circuit-broken
- [x] Rate limiter for API server — token-bucket per client IP, 429 with Retry-After header, /healthz and /metrics exempt
- [x] Least-connections load balancing — min-heap selection replaces round-robin, tracks active connections per backend
- [x] Bulkhead isolation for controllers — semaphore-based concurrency limiter per controller, prevents starvation
- [x] Distributed tracing with W3C Trace Context — traceparent header propagation through proxy and API, context injection
- [x] Read-path caching for API status — 2s TTL response cache for expensive status aggregation endpoint
- [x] Dead letter queue for failed events — DLQ under dlq/ prefix with deduplication, retry counting, age-based cleanup
- [x] Change data capture stream from fact store — CDC built on Watch infrastructure, multi-subscriber, prefix-filtered

### Architecture Review Gates (from design/chat-plan20sep.md)

#### Gate A — Store Correctness (resolved: Phases 26, 35a, 42)
- [x] StateStore semantics documented
- [x] etcd Put race fixed (Phase 35a)
- [x] Transaction snapshot CAS (Phase 35a)
- [x] MemoryStore/EtcdStore conformance tests
- [x] Watch loss-tolerance formal verification (Phase 42) — StartRevision on WatchOption, event history ring buffer, gap-free Scan+Watch pattern, 12 conformance tests
- [x] Compaction/restart watch resync validation (Phase 42) — EventCompacted type, etcd CompactRevision handling, MemoryStore eviction detection, overflow→resync→resume convergence test

#### Gate B — Reconciliation Protocol (resolved: Phases 26, 35a, 43)
- [x] ReconcilePlan with preconditions (Phase 35a)
- [x] Snapshot coherence per reconcile
- [x] Conflict retry with backoff
- [x] Deterministic plan verification (Phase 43) — runner sorts changes by key, instance/endpoint controllers sort map iterations, 10 controller determinism tests
- [x] Controller write domain enforcement at runtime (Phase 43) — `enforceWriteDomain()` validates every Change against `controllerOutputPrefixes()`, violations dropped + logged + metered

#### Gate C — Truth Model (resolved: Phases 35a, 36, 43)
- [x] Observed state from runtime observation only (Phase 26)
- [x] derived/ prefix for controller state (Phase 35a)
- [x] Event projection from committed state (Phase 36)
- [x] Key ownership matrix audit (Phase 43) — formal document `key-ownership-matrix.md` mapping every prefix to its sole writer, shared overlaps documented

#### Gate D — Agent & Health Model (resolved: Phases 26, 36, 44)
- [x] Probe scheduling independent from reconciliation (Phase 26)
- [x] Init phase single authority (Phase 36)
- [x] Agent sub-reconciler extraction (Phase 36)
- [x] Agent full decomposition (Phase 44) — ProbeScheduler, NodeReporter, DataPlaneReconciler structs extracted from monolithic Agent; Agent composes and delegates to sub-components
- [x] Runtime conformance suite (Phase 44) — 15 behavioral contract tests + 7 failure matrix tests running against SimulatorRuntime and ProcessRuntime; factory-based test pattern
- [x] Failure matrix testing (Phase 44) — empty ID start, exec on unknown workload, stats after stop, concurrent start/stop, env vars, follow-mode logs, exec failure injection, start rejected, container image rejected

#### Gate E — Security Audit (resolved: Phases 11, 39a, 45)
- [x] mTLS, RBAC+ABAC, secrets (Phase 11)
- [x] ValidateResourceName at API boundaries (Phase 39a)
- [x] Host header sanitization (Phase 39a)
- [x] Formal threat model document (Phase 45) — `threat-model.md` with 10 threat categories, trust boundaries, asset inventory, priority fixes
- [x] Command execution audit (Phase 45) — 16 exec call sites audited, image validation, shell metacharacter rejection, env key validation added
- [x] Secret leakage audit (Phase 45) — API prefix denylist for secrets/credentials/enrollment/bootstrap, node cert permissions fixed
- [x] etcd TLS and credential audit (Phase 45) — TLS config added to EtcdStoreConfig, `--etcd-cert/key/ca` CLI flags, endpoint scheme validation

#### Gate F — Performance & Scalability
- [x] Runtime.Stats() live metrics (Phase 37)
- [x] Benchmarks in CI (Phase 38)
- [x] Synthetic cluster load test (50 nodes / 1K workloads) — Phase 47
- [x] Scheduler algorithm optimization (min-heap, binary search — Phase 41)
- [x] Store prefix indexing / trie (Phase 41)
- [x] Controller topological sort, BFS GC, cycle detection (Phase 41)
- [x] Controller algorithm complexity audit (Phase 46)

#### Gate G — Operations & Observability
- [x] Prometheus /metrics (Phase 25)
- [x] Structured JSON logging (Phase 25)
- [x] Event streaming (Phase 25)
- [x] Distributed tracing end-to-end — HTTP middleware + controller + agent reconciliation (Phase 48)
- [x] Controller health/reconcile metrics — 5 runner metrics, 6 API metrics, HA MetricsCollector (Phase 25+)
- [x] Recovery documentation — disaster recovery runbook (Phase 48)

#### Gate H — Release & QA
- [x] Fuzz tests for parsers/codecs (Phase 38)
- [x] Race detector passes (Phase 38)
- [x] CI test workflow (Phase 38)
- [x] Fuzz tests for store transactions, scheduler placement, DSL compiler (Phase 49)
- [x] Dependency vulnerability scanning — govulncheck + go mod verify in CI (Phase 49)
- [x] Reproducible builds — -trimpath in release workflow (Phase 49)
- [x] Release smoke test — ./cca version after linux-amd64 build (Phase 49)
- [x] Chaos test matrix automation — all 6 two-scenario combinations as subtests (Phase 49)
- [x] Formal invariant tests — 5 system invariants verified after reconciliation (Phase 49)
- [x] Documentation correctness cross-check — CLI commands, interfaces, prefixes, runtimes (Phase 49)

### Phase 42 — Store Correctness (M39, Gate A)
- [x] WatchOption.StartRevision — resume watches from a known revision, closing the Scan-to-Watch gap
- [x] EventCompacted event type — signals revision was compacted/evicted, consumer must resync
- [x] MemoryStore event history ring buffer — bounded 4096-entry ring for revision-based replay
- [x] MemoryStore Watch with StartRevision — replays matching events from history, emits EventCompacted on eviction
- [x] EtcdStore Watch with StartRevision — passes WithRev() to etcd client
- [x] EtcdStore compaction detection — CompactRevision > 0 emits EventCompacted and closes channel
- [x] Agent EventCompacted handling — triggers full resync on compaction
- [x] Controller runner EventCompacted handling — triggers reconciliation on compaction
- [x] ChangeStream skips EventCompacted — no dispatch for meta-events
- [x] 12 conformance tests: gap-free Scan+Watch, overflow→resync convergence, compaction detection, history wraparound, revision ordering, delete replay, prefix filtering, transaction replay, future revision handling

### Phase 43 — Truth & Reconciliation (M40, Gate B+C)
- [x] Deterministic plan verification — `sortChangesByKey()` in runner guarantees deterministic commit order; instance controller sorts map iterations for deterministic scale-down selection; endpoint controller sorts map iterations for deterministic endpoint ordering
- [x] Controller write domain enforcement — `enforceWriteDomain()` validates every Change key against `controllerOutputPrefixes()`, drops violations with error log and `ccattler_write_domain_violations_total` Prometheus counter
- [x] `controllerOutputPrefixes()` audit — fixed 6 mismatches: failure (added `derived/instance/`), rollout (added `derived/service/`, `desired/service/`), cloud-node-lifecycle/cloud-loadbalancer/cloud-routes (added missing entries), cluster-autoscale (removed phantom declaration)
- [x] Key ownership matrix — `key-ownership-matrix.md` formal document: 16 controller write domains, 12 non-controller writers, 5 shared prefix overlaps with justification, full key prefix taxonomy
- [x] Non-determinism fixes — instance controller and endpoint controller map iterations sorted for reproducible output; runner-level `sortChangesByKey()` as safety net for all controllers
- [x] 10 deterministic plan tests — each controller verified: same snapshot → same plan across 5 iterations with fresh controller instances
- [x] 6 write domain tests — enforcement, all-prefixes acceptance, wrong-prefix rejection, unknown controller passthrough, multi-prefix validation, completeness cross-check

### Phase 44 — Agent Decomposition (M41, Gate D)
- [x] ProbeScheduler struct — extracted from Agent, owns probe state tracking, health check execution, probe scheduling loop; Run() method with pluggable instance discovery; exported CleanupInstance and HasConfiguredProbes
- [x] NodeReporter struct — extracted from Agent, owns telemetry collection, heartbeat writing, node registration, advertise address publishing; CollectAndReportTelemetry, WriteHeartbeat, PublishAliveState, PublishAdvertiseAddress, RegisterNode methods
- [x] DataPlaneReconciler struct — extracted from Agent, owns VIP DNAT reconciliation, backend resolution, advertise address publishing; Reconcile method, package-level publishInstanceHostPort
- [x] Agent composition — Agent struct delegates to ProbeScheduler, NodeReporter, DataPlaneReconciler; Run() wires sub-components; no probe/telemetry/dataplane methods remain on Agent
- [x] Runtime conformance suite — 15 behavioral contract tests exercising Start/Stop/Status/List/Stats/Logs/Exec across SimulatorRuntime and ProcessRuntime via factory pattern
- [x] Failure matrix tests — 7 edge-case tests (empty ID, exec on unknown, stats after stop, concurrent start/stop, env vars, follow logs, exec init) plus 4 implementation-specific tests (exec failure injection, start rejected, container image rejected, logs close)

### Phase 45 — Security Audit (M42, Gate E)
- [x] Formal threat model — `threat-model.md` covering 10 threat categories (etcd compromise, command injection, secret leakage, enrollment MITM, privilege escalation, DoS, API state exposure, enrollment key transport, config path traversal, container escape), trust boundaries, asset inventory, priority matrix
- [x] Command execution audit — 16 `exec.Command`/`exec.CommandContext` call sites across 6 files; ProcessRuntime Start() rejects path traversal and shell metacharacters; ContainerRuntime validates OCI image reference regex; env var key validation (`isValidEnvVarName`) in both runtimes
- [x] Secret leakage audit — API prefix denylist (`isSensitivePrefix`) blocks state/watch queries to `secrets/`, `credentials/`, `enrollment/token/`, `bootstrap/`; node cert permissions fixed (0644 → 0600); config file path traversal protection in `materializeConfigFilesToTempDirectory`
- [x] etcd TLS audit — `EtcdStoreConfig.TLSConfig` field added, `--etcd-cert/--etcd-key/--etcd-ca` CLI flags for server and agent commands, endpoint scheme validation rejects `http://` when TLS configured, TLS 1.3 minimum enforced

### Phase 46 — Controller Algorithm Complexity Audit (M43, Gate F partial)
- [x] Audited all 17 controllers + runner for O(n²) or worse patterns
- [x] InstanceController — removed dead O(n²) code: `observedEntries` first pass, `findOrAddInstanceEntry` linear search, `instanceEntry` type (unused since second pass was added)
- [x] CredentialBrokerController — replaced 3 full fact-store scans with `FactsWithPrefix` binary search; merged `parseInstanceServices` + `parseRunningInstances` into single-pass `parseInstanceServiceAndRunState`
- [x] InitController — replaced 4 full fact-store scans (`countDesiredInitSteps`, `mapInstancesToServices`, `collectObservedInitStepStates`, `collectCurrentInitPhases`) with `FactsWithPrefix` binary search
- [x] IntentResolverController — replaced 2 full fact-store scans in `extractIntentCounts` with `FactsWithPrefix` binary search
- [x] RolloutController — replaced full fact-store scan in `extractRolloutState` with `FactsWithPrefix` using `ScanDerivedServices`
- [x] ClusterAutoscaleController — replaced full fact-store scan in `extractClusterAutoscaleConfig` with `FactsWithPrefix` using targeted prefix
- [x] SDK `NewFactMap` — replaced linear scan with `FactsWithPrefix` binary search for custom controller fact extraction
- [x] Cloud controllers — merged `extractNodeToProviderInstance` + `extractNodeStatesFromFacts` into single-pass `extractNodeProviderAndStates`, used by both `CloudNodeLifecycleController` and `CloudRouteController`
- [x] Runner — early exit on input-key guard loop when etcd 128-operation transaction cap reached, avoiding oversized allocation + truncation

### Phase 47 — Synthetic Cluster Load Test (M44, Gate F complete)
- [x] 5-phase load test: deploy 1000 instances on 50 nodes → verify placement → kill 5 nodes → scale to 1500 → verify store facts
- [x] SimulatedChaosCluster enhancements: configurable lease timeout, configurable max input-key guards, configurable max reconciliation attempts
- [x] Controller runner: exponential backoff with jitter between retry attempts, configurable input-key guard limit (disable/cap/unlimited)
- [x] Phase 1 — deploy 10 services × 100 instances, converges in ~24-54s depending on CPU load
- [x] Phase 2 — placement distribution verification (min/max/stddev across 50 nodes)
- [x] Phase 3 — kill 5 nodes, mark instances failed, recover with 95% convergence tolerance
- [x] Phase 4 — restart killed nodes, scale to 1500 instances, 95% convergence tolerance
- [x] Phase 5 — store fact count verification (~13K facts at scale)
- [x] Near-convergence helper with configurable tolerance for long-tail convergence under contention
- [x] Watch channel buffer size increased to 4096 for high-throughput load test

### Phase 48 — Gate G Operations (M45)
- [x] Trace context propagation through controller reconciliation cycles (runner.go)
- [x] Trace context propagation through agent reconciliation cycles (agent.go)
- [x] Trace context logging on store transaction failures (etcd.go)
- [x] Tests: traceCapturingController verifies trace ID in Reconcile context
- [x] Tests: each reconciliation cycle gets unique trace ID
- [x] Disaster recovery runbook — 7 scenarios: control plane failure, etcd data loss (with/without snapshot), split-brain, leader failover, mass node failure, certificate expiry/CA loss, post-incident verification checklist
- [x] Operations index updated with disaster recovery link

### Phase 49 — Gate H Release Hardening (M46)
- [x] Fuzz tests: FuzzStoreTransaction, FuzzStorePutGet (store/fuzz_test.go)
- [x] Fuzz tests: FuzzSchedulerReconcile (scheduler/fuzz_test.go)
- [x] Fuzz tests: FuzzCompiler (lang/fuzz_compiler_test.go)
- [x] CI dependency audit: govulncheck + go mod verify in test.yml
- [x] Reproducible builds: -trimpath added to release.yml go build
- [x] Release smoke test: ./cca version after linux-amd64 build in release.yml
- [x] golangci-lint cleanup: 340 issues fixed across 61 files (Phase 49a)
- [x] Chaos matrix: TestChaosMatrixAllScenarioCombinations — 6 subtests (chaos/chaos_runner_test.go)
- [x] Invariant tests: 5 formal invariants (integration/invariant_test.go)
- [x] Doc cross-check: 5 verification tests (integration/doc_crosscheck_test.go)

### Phase 49b — CI Fix: Test Skip + Dependency Security (M49)

- [x] Skip container integration test in `-short` mode (TestContainerGetsIPAndServesConfigFile)
- [x] Bump Go 1.26.5 → 1.26.6 (resolves 6 stdlib CVEs: GO-2026-6218, GO-2026-6091, GO-2026-6090, GO-2026-6089, GO-2026-5972, GO-2026-5026)
- [x] Bump grpc v1.82.1 → v1.83.1 (resolves GO-2026-6348: heap OOM via HTTP/2 DATA frame fragmentation)
- [x] Fix data race in ProcessRuntime.Stats() — use completion signal instead of racy ProcessState read
- [x] `go mod tidy` + verify all tests pass

### Phase 50 — Anti-Pattern Remediation (M48)

#### 50a — God Object split (HIGH priority)
cmd/cca/main.go was 4,347 lines with 70+ functions covering apply, run, server, agent, status, chaos, benchmark, diff, render, and more. Split into per-command files under cmd/cca/:
- [x] Extract apply command → cmd/cca/command_apply.go
- [x] Extract run/run-container commands → cmd/cca/command_run.go
- [x] Extract server command → cmd/cca/command_server.go
- [x] Extract agent command → cmd/cca/command_agent.go
- [x] Extract status/watch/top/logs commands → cmd/cca/command_status.go
- [x] Extract chaos/benchmark commands → cmd/cca/command_chaos.go
- [x] Extract diff/render/scale/token commands → cmd/cca/command_misc.go
- [x] Shared utilities → cmd/cca/helpers.go (statusAPIListenAddress, configureLogger, createStateStoreFromServerConfig, fileExists, detectLocalIPAddresses, annotateErrorWithFileName)
- [x] main.go retains only main(), printUsage(), arg dispatch switch (239 lines)
- [x] All tests still pass after split
- [x] golangci-lint clean

#### 50b — Dead Code / Boat Anchor cleanup (MEDIUM priority)
Six subsystems are compiled but never wired into any controller or CLI path. Remove or wire them:
- [x] Audit: DLQ (Dead Letter Queue) — **removed** (no future use planned, no design principle requires it)
- [x] Audit: SchemaRegistry — **keep** (core extensibility infrastructure per CLAUDE.md "typed facts + schemas", wire when plugin system arrives)
- [x] Audit: ABAC engine — **keep** (authorization infrastructure, wire in Phase 52+ authorization wiring)
- [x] Audit: NetworkPolicy controller — **keep** (network authorization infrastructure, wire with identity-based network policies)
- [x] Audit: TopologicalSort — **keep** (Kahn's algorithm for controller dependency ordering, wire when controller startup ordering matters)
- [x] Audit: WorkloadToken issuer — **keep** (already structurally integrated in api/server.go + credential_broker.go, wire in Phase 52+ when server startup creates the issuer)
- [x] For each: git log confirmed no production callers. DLQ removed. Five kept as planned infrastructure with documented wiring points

#### 50c — Magic Numbers → named constants (MEDIUM priority)
11+ hardcoded timeouts and capacity literals scattered across controllers and runner:
- [x] Extract timeout literals into package-level constants (e.g., defaultReconcileInterval, defaultLeaseTimeout)
- [x] Extract capacity/threshold literals into constants (e.g., maxConcurrentReconciles, defaultHealthCheckInterval)
- [x] Extract retry/backoff values into constants
- [x] Verify all bare numeric literals in controller/runner code have named constants
- [x] Shared constants in types/defaults.go (DefaultSimulatedNodeCPU, DefaultSimulatedNodeMemory, DefaultEventLogMaxEvents, DefaultEtcdDialTimeout, DefaultReadHeaderTimeout, DefaultStatusPrintInterval, DefaultPostStartupSettleTime)
- [x] Per-package constants in agent/, controllers/, api/, network/, store/, security/, runtime/, tenant/, cmd/cca/ — 50+ magic numbers replaced

#### 50d — Spaghetti Code extraction (MEDIUM priority)
37 functions exceeded 80 lines. Worst offenders in compiler.go, storage controller, and status builder:
- [x] compiler.go: compileServiceDeclaration (300→61 lines) split into 12 per-DSL-block sub-functions
- [x] storage controller: Reconcile (242→24 lines) split into 8 volume sub-reconcilers
- [x] status builder: buildStatusFromStore (244→21 lines) split into 10 per-section collectors
- [x] runner.go: attemptSingleReconciliation (107→46 lines) split into 3 transaction helpers
- [x] 5 controller Reconcile methods split: Scheduler (129→63), CredentialBroker (125→43), Autoscale (122→25), Endpoint (118→13), Rollout (117→45)
- [x] 6 cmd/cca functions split: printServiceDescribe (179→10), buildClusterStatusJSON (133→14), executeLiveContainerCommand (112→65), executeJoinCommand (104→54), executeAgentCommand (101→57), executeLiveProcessCommand (100→76)
- [x] 4 misc functions split: NetworkController.Reconcile (108→54), MemoryStore.Transaction (108→33), parseServiceDeclaration (108→38), buildNodeDescribe (101→26)
- [x] 3 flat switch/list functions documented as acceptable: parseServerCommandArgs (136), main (135), parseAgentCommandArgs (123)
- [x] 2 template/list functions documented: buildToolRegistry (156), buildZshCompletionScript (143)

#### 50e — Copy-Paste deduplication (LOW priority)
Duplicated patterns across the codebase:
- [x] Extract shared status-watch loop into `runDemoStatusLoop` helper (3 inline loops replaced)
- [x] Extract shared etcd store creation — `createStateStoreFromConfig` replaced by `createStateStoreFromRunConfig` delegating to `createStateStoreFromServerConfig`
- [x] Extract `registerLocalNode` / `registerSimulatedNodes` (7 node registration blocks deduplicated)
- [x] Extract `coreControllers()` + `startControllerRunner()` (7 controller instantiation blocks deduplicated)
- [x] Deleted `createContainerModeControllerRunner` (redundant after shared helpers)
- [x] Verify no remaining near-duplicate blocks over 10 lines — remaining duplications are in chaos package (different controller config, different package) and arg parsing (different config types per command)

#### 50f — Golden Hammer: typed enums (LOW priority)
Raw string comparisons used where typed enums would catch bugs at compile time:
- [x] Define typed string constants for instance states (running, stopped, failed, pending) — already existed in types/state.go as InstanceState
- [x] Define typed string constants for node states (alive, unreachable, dead) — already existed in types/state.go as NodeState
- [x] Define typed string constants for probe types (startup, liveness, readiness) — added ProbeType + AllProbeTypes to types/state.go; updated KeyObservedInstanceProbeState and all KeyDesiredServiceProbe* signatures in types/keys.go
- [x] Replace raw string comparisons with typed constants — fixed 7 raw-string instance state comparisons (command_status, quota, fair_scheduler, api/server metrics), replaced ~30 raw probe type strings across agent/probes, lang/compiler, api/describe, api/status, controllers/endpoint, controllers/failure

### Phase 52 — Wire Existing Authorization (M50)

#### 52a — Authorizer Interface
- [x] Create `security/authorizer.go` with `Authorizer` interface
- [x] Modify `security/authorized_store.go` to accept `Authorizer` instead of `*RBACAuthorizer`
- [x] Modify `tenant/policy_gate.go` to accept `Authorizer` instead of `*RBACAuthorizer`

#### 52b — Extract Identity from mTLS Certificates
- [x] `requireClientCertMiddleware` extracts `CommonName` from peer certificate
- [x] Maps CN to `"node:" + CN` principal
- [x] Injects principal into request context via `security.WithPrincipal`

#### 52c — Instantiate RBAC + AuthorizedStore in Server Startup
- [x] `executeServerCommand` creates `RBACAuthorizer` with `BuiltinRoles()`
- [x] Creates `InMemoryAuditLog` for security audit trail
- [x] Creates `AuthorizedStore` wrapping factStore for user-facing API
- [x] API server receives `authorizedStore`; controllers keep raw `factStore`
- [x] Enrollment service receives `rbacAuthorizer` (was `nil`)

#### 52d — Auth Middleware in API Server
- [x] `requirePrincipalMiddleware` rejects requests without principal (401)
- [x] Exempt paths: `/healthz`, `/metrics`, `/api/enroll`
- [x] `SetRequirePrincipal(true)` enabled only in server command
- [x] Local run/demo modes leave enforcement off (no auth needed for single-machine)

#### 52e — Wire PolicyGate into handleApply
- [x] `Server.policyGate` field with `SetPolicyGate()` setter
- [x] `handleApply` routes through PolicyGate when configured: syntax → schema → authorization → quota → commit
- [x] Falls back to direct parse-compile-put for local/demo modes
- [x] Server command wires TenantRegistry + QuotaAdmission + PolicyGate

#### 52f — Tests
- [x] mTLS request extracts CN → principal in context
- [x] API request without principal → 401 (when requirePrincipal enabled)
- [x] Enrolled node can write `observed/`, cannot write `desired/`
- [x] PolicyGate pipeline integration via /api/apply

### Phase 53 — Authentication Middleware (M51)

#### 53a — Authenticator Interface
- [x] `Authenticator` interface: `Authenticate(*http.Request) (*AuthenticationResult, error)`
- [x] `AuthenticatorChain`: ordered list, first successful match wins
- [x] `AuthenticationResult` reused from existing `security/oidc.go`

#### 53b — mTLS Authenticator
- [x] `MTLSAuthenticator` in `security/authn_mtls.go`
- [x] Extracts CN from `request.TLS.PeerCertificates[0]`
- [x] Maps CN to `"node:<CN>"` principal
- [x] Replaces inline extraction in `requireClientCertMiddleware`

#### 53c — Bearer Token Authenticator (OIDC)
- [x] `BearerTokenAuthenticator` in `security/authn_bearer.go`
- [x] Reads `Authorization: Bearer <token>` header
- [x] Delegates to existing `OIDCAuthenticator.Authenticate(token)`

#### 53d — Local User Authenticator (non-TLS mode)
- [x] `LocalUserAuthenticator` in `security/authn_local.go`
- [x] Reads `X-CCattler-User` header (set by CLI from OS user)
- [x] Returns `"user:<username>"` principal with cluster-admin grant
- [x] Only active when server is in non-TLS mode

#### 53e — Wire Chain into Server
- [x] `api.Server` gets `SetAuthenticatorChain()` method
- [x] Auth middleware calls `chain.Authenticate(request)`, injects principal into context
- [x] TLS mode chain: `[mTLSAuthenticator]` (bearer added when OIDC configured)
- [x] Non-TLS mode chain: `[localUserAuthenticator]` with `user:*` → cluster-admin binding
- [x] `requireClientCertMiddleware` refactored — identity extraction moved to chain
- [x] `buildLocalUserHTTPClient()` helper for CLI-side header injection
- [x] RBAC wildcard binding support (`user:*` matches any `user:` principal)

#### 53f — Tests
- [x] Per-authenticator unit tests (mTLS, bearer, local)
- [x] Chain ordering: mTLS beats bearer when both present
- [x] 401 when no authenticator matches
- [x] OIDC token attributes flow through to context
- [x] RBAC wildcard binding (`user:*` matches `user:alice`, not `node:n1`)

### Phase 54 — Principal Model & Capability-Based Authorization (M52)

#### 54a — Typed Principal
- [x] `PrincipalKind` type: `"user"`, `"node"`, `"service"`, `"system"`
- [x] `Principal` struct: `Kind`, `Name`, `Groups`, `Attributes`
- [x] `String()` method for backward compat (`"node:node-1"`)
- [x] Parallel context key: `WithPrincipalStruct(ctx, Principal)` + `PrincipalStructFromContext(ctx)`
- [x] Authenticators updated to set both string and struct principals
- [x] `PrincipalFromKindAndName` parser for "kind:name" strings
- [x] `HasGroup` method for group membership checks

#### 54b — Capability & Scope Model
- [x] `Capability` typed constants: `workload.read`, `workload.create`, `workload.update`, `workload.delete`, `secret.metadata.read`, `secret.use`, `node.read`, `node.manage`, `placement.read`, `placement.write`, `scaling.read`, `scaling.write`, `cluster.admin`
- [x] `Scope` with hierarchical paths: `cluster`, `team/{name}`, `node/{id}`, `service/{name}`
- [x] `Scope.Contains(child)` for hierarchy checks
- [x] `TeamScope`, `NodeScope`, `ServiceScope` constructors

#### 54c — API Authorizer
- [x] `CapabilityGrant` struct: `Capability`, `Scope`
- [x] `APIAuthorizer`: principal → grants mapping with wildcard support
- [x] `AuthorizeAPI(principal, capability, scope) → error`
- [x] `GrantRole` maps builtin role names to capability grants
- [x] Builtin role → capability mapping (cluster-admin, api-reader, api-writer, node-agent)
- [x] `cluster.admin` implicitly grants all capabilities at scope

#### 54d — Per-Handler Capability Checks
- [x] `handleState` → `workload.read` at cluster scope
- [x] `handleApply` → `workload.create` at cluster scope
- [x] `handleScale` → `scaling.write` at cluster scope
- [x] `handleDescribe` → `workload.read` at cluster scope
- [x] `handleStatus` → `workload.read` at cluster scope
- [x] `handleWatch` → `workload.read` at cluster scope
- [x] `handleLogs` → `workload.read` at cluster scope
- [x] `handleEventStream` → `workload.read` at cluster scope
- [x] `handleDiff` → `workload.read` at cluster scope
- [x] `handleMetric` → `workload.update` at cluster scope
- [x] `handleActivate` → `workload.update` at cluster scope
- [x] `requireCapability` helper writes 403 on denial

#### 54e — Tests
- [x] Capability grants at various scopes
- [x] Scope hierarchy (cluster contains team, team contains service)
- [x] api-reader can GET but not POST (security + api tests)
- [x] Wildcard principal grants (`user:*` → cluster-admin)
- [x] cluster.admin grants all capabilities
- [x] Principal struct round-trip through context
- [x] Principal string round-trip (String + PrincipalFromKindAndName)

### Phase 55 — Authorization DSL (M53)

#### 55a — AST Nodes
- [x] `RoleDecl` struct: `Name`, `Capabilities []string`, `Scopes []string`
- [x] `GrantDecl` struct: `RoleName`, `PrincipalKind`, `PrincipalName`
- [x] `GroupDecl` struct: `Name`, `Members []string`
- [x] Added to `File` struct: `Roles`, `Grants`, `Groups` fields

#### 55b — Parser Extensions
- [x] `role` block: `role developer { allow workload.read  allow workload.update  scope team/payments }`
- [x] `grant` statement: `grant developer to group developers`
- [x] `group` block: `group developers { member alice@example.com  member bob@example.com }`

#### 55c — Compiler Extensions
- [x] Auth declarations compile to `auth/` prefix facts
- [x] `auth/role/{name}/capability/{cap}` = `"true"`
- [x] `auth/role/{name}/scope/{scope}` = `"true"`
- [x] `auth/grant/{kind}/{principal}/role/{role}` = `"true"`
- [x] `auth/group/{name}/member/{principal}` = `"true"`
- [x] Corresponding `Key*` functions in `types/keys.go`

#### 55d — Auth Reconciliation Controller
- [x] Watches `auth/` prefix, rebuilds APIAuthorizer in-memory state
- [x] Follows standard controller pattern (Watch + Reconcile)
- [x] Role/grant changes take effect without server restart

#### 55e — Tests
- [x] Parser: role/grant/group syntax round-trip
- [x] Compiler: auth fact generation
- [x] Auth controller: add role via store → grants take effect
- [x] Round-trip: DSL → compile → apply → authorization enforced

### Phase 56 — Authorization Hardening (M54)

#### 56a — Integration Test Suite
- [x] Table-driven authorization scenarios (alice+developers, node/node01, scheduler, unauthenticated)
- [x] End-to-end: bootstrap → enroll → apply DSL → verify grants → deny escalation

#### 56b — Fail-Closed Verification
- [x] Authorization failures (authorizer error, missing principal, incomplete identity) → DENY
- [x] Never silent ALLOW on error paths

#### 56c — Audit Log Persistence
- [x] `StoreBackedAuditLog` writes audit entries under `audit/` prefix
- [x] InMemoryAuditLog stays for tests

#### 56d — Documentation Updates
- [x] `etcd-schema.md` — new `auth/` key prefix taxonomy
- [x] `key-ownership-matrix.md` — auth controller write domain
- [x] `examples/auth.cca` — role/grant/group examples
- [x] CLAUDE.md — update current status

### Phase 51 — DSL Templating Engine (M47) — Gate I

#### 51a — Template rendering core
- [x] Template engine: text/template + Sprig function library
- [x] Values file loader: YAML → map[string]any
- [x] Values file layering: multiple --values flags, later overrides earlier (deep merge)
- [x] --set key=value CLI override (dot-path notation: web.instances=10)
- [x] --set-from-env KEY reads value from environment variable (CI secret injection)
- [x] Render pipeline: load values → merge layers → apply --set overrides → render template → parse DSL → compile facts

#### 51b — CLI integration
- [x] cca apply --values base.yaml --values prod.yaml template.ccattler — render + apply
- [x] cca apply --dry-run --values ... — render + validate without writing to store
- [x] cca diff --values ... — show fact changes that would result from applying
- [x] cca render --values ... — output rendered DSL to stdout (debug/inspect)
- [x] Directory support: cca apply --values prod.yaml templates/ processes all .ccattler files

#### 51c — Validation & safety
- [x] Template syntax validation before rendering (catch {{ .missing }} early)
- [x] Required values enforcement: {{ required "image is required" .image }}
- [x] Rendered DSL validation: parse + compile after render, report errors with template line numbers
- [x] Unused values warning (values provided but never referenced in templates)

#### 51d — Testing & docs
- [x] Unit tests: template rendering, values merge, --set parsing, --set-from-env
- [x] Integration test: multi-environment render + apply round-trip
- [x] Fuzz test: FuzzTemplateRender with arbitrary values/templates
- [x] Example templates in examples/templates/ (service + values per environment)

### Phase 57 — CLI Acceptance Tests (M55)

#### 57a — Test harness
- [x] `TestMain` in `cmd/cca/cli_test.go` builds `cca` binary to `t.TempDir()` once before all tests
- [x] `runCCA(t, args...)` helper: exec binary as subprocess, capture stdout/stderr/exit code
- [x] Timeout per invocation (30s default), cleanup on test failure
- [x] Helper: `writeTempFile(t, name, content)` for creating .cca/.ccattler files and values files

#### 57b — Core command tests
- [x] `TestCLIApplySimple` — `cca apply web.cca` prints status, exits 0
- [x] `TestCLIApplyWithValues` — `cca apply --values base.yaml --values prod.yaml template.ccattler` renders + applies, exits 0
- [x] `TestCLIApplyDryRun` — `cca apply --dry-run --values base.yaml template.ccattler` prints rendered DSL to stdout, exits 0
- [x] `TestCLIApplyDirectory` — `cca apply --values prod.yaml templates/` processes all files, exits 0
- [x] `TestCLIApplyInvalidFile` — `cca apply nonexistent.cca` prints error to stderr, exits 1
- [x] `TestCLIApplyInvalidDSL` — `cca apply bad-syntax.cca` prints parse error to stderr, exits 1
- [x] `TestCLIDiff` — `cca diff web.cca` prints fact additions, exits 0
- [x] `TestCLIDiffWithValues` — `cca diff --values prod.yaml template.ccattler` renders + diffs, exits 0
- [x] `TestCLIRender` — `cca render --values base.yaml template.ccattler` prints rendered DSL to stdout, exits 0
- [x] `TestCLIScale` — apply service, then `cca scale web 10` prints confirmation, exits 0

#### 57c — Informational commands
- [x] `TestCLIStatus` — `cca status` prints cluster overview, exits 0
- [x] `TestCLIGetServices` — apply service, then `cca get services` lists it in output
- [x] `TestCLIGetInstances` — apply service, then `cca get instances` lists running instances
- [x] `TestCLIGetNodes` — `cca get nodes` shows simulated nodes
- [x] `TestCLIVersion` — `cca version` prints version string, exits 0
- [x] `TestCLICompletion` — `cca completion bash` prints script, exits 0

#### 57d — Error paths & edge cases
- [x] `TestCLIApplyTemplateError` — `cca apply --values bad.yaml template.ccattler` with missing required value, prints template error, exits 1
- [x] `TestCLIApplyEmptyDirectory` — `cca apply templates/` on empty dir prints error, exits 1
- [x] `TestCLIUnknownCommand` — `cca foobar` prints usage, exits non-zero
- [x] `TestCLISetOverride` — `cca apply --set instances=20 --values base.yaml template.ccattler` overrides value correctly
- [x] `TestCLISetFromEnv` — `cca apply --set-from-env tag=MY_TAG --values base.yaml template.ccattler` reads from env

### Phase 58 — ABAC Condition Engine (M56)

#### 58a — Condition evaluator
- [x] `Condition` type: `{Field string, Operator string, Value string}` with typed operators (==, !=, in, not_in)
- [x] `EvaluateConditions(conditions, principal, resourceContext) → bool` — resolve `subject.team`, `resource.team` etc. from Principal and ResourceContext
- [x] Subject attributes: `.team`, `.role`, `.groups`, `.name` (from Principal struct)
- [x] Resource attributes: `.team` (from tenant ownership), `.name`, `.type` (from fact key prefix)
- [x] Short-circuit evaluation: all conditions must match (AND semantics), fail-closed on missing attribute

#### 58b — DSL integration
- [x] Parse `when subject.X == resource.Y` clauses inside `policy` blocks
- [x] `PolicyDecl` AST node: name, capability, conditions list
- [x] Compiler emits `auth/policy/{name}/condition/{index}` facts
- [x] AuthController reads policy facts and builds in-memory condition set *(correction 2026-11-03: AuthController was never wired in `cca server`, so policies are not enforced in production — fixed in M173)*

#### 58c — Enforcement
- [x] Wire condition evaluation into APIAuthorizer: after capability match, evaluate conditions
- [x] Condition failure produces audit entry with `decision=deny, reason=condition_failed`
- [x] 8+ table-driven tests: team isolation, production gate, missing attribute → deny, multi-condition AND

### Phase 59 — Multi-Tenant Visibility Filtering (M57)

#### 59a — Query scoping
- [x] `ScopedScan(ctx, prefix, principal) → []Fact` — wraps `Scan` to filter facts by tenant ownership
- [x] Tenant ownership derivation via explicit owner fact or hierarchical name (`ExtractTenantFromName`)
- [x] Platform principals (group `platform` or system kind) see all facts; tenant principals see only their subtree
- [x] `buildStatusFromStore` accepts `*Principal`, filters services/instances by tenant
- [x] API `handleStatus` extracts principal, bypasses status cache for non-platform principals
- [x] API `handleState` prefix scan uses `ScopedScan` for tenant-filtered results

#### 59b — Audit visibility
- [x] `TenantAuditView` scoped by principal tenant — tenant sees only own audit entries
- [x] `GET /api/audit` endpoint with tenant filtering and `?denied=true` filter
- [x] Integration test: two tenants — each sees only own services/instances, platform sees all, no-team sees nothing (10 subtests)

### Phase 60 — Network Policy Enforcement (M58)

#### 60a — DSL network block & policy compiler
- [x] `TokenArrow` (`->`) lexer token for network rule syntax
- [x] `NetworkDecl` / `NetworkRuleDecl` AST nodes for `network { allow/deny src -> dst [port N] }` blocks
- [x] Parser: `parseNetworkDeclaration`, `parseNetworkRule`, `parseServicePath` (hierarchical names)
- [x] Compiler: `compileNetworkDeclaration` emits `policy/network/{name}` facts with `source:target:port:action` values
- [x] Key helpers: `ScanNetworkPolicies`, `KeyNetworkPolicyRule`, `ScanDerivedNetworkRules`, `KeyDerivedNetworkRule`

#### 60b — NetworkPolicyController
- [x] `NetworkPolicyController` watches `policy/network/`, `endpoint/service/`, `placement/instance/`, `derived/network/rule/`
- [x] Rule compilation: identity policies → IP-based rules using endpoint + placement facts
- [x] Per-node derived rules: destination-side enforcement (`derived/network/rule/{nodeID}/{index}`)
- [x] When instances move (new IP/node), rules recompile — policy stable, derived rules change
- [x] Deterministic output: rules sorted per node for stable reconciliation
- [x] Diff-based: only emits Put/Delete changes needed to converge

#### 60c — NftablesRuleSet renderer
- [x] `NftablesRuleSet`: converts compiled `sourceIP:targetIP:port:action` rules to nft commands
- [x] Default-deny chain policy with conntrack for established connections
- [x] Wildcard source (`*`) omits `ip saddr`, port 0 omits `tcp dport`
- [x] Wired into server (`cca server`), `cca run-container`, and `cca apply --simulate` controller sets

#### 60d — Testing
- [x] Unit tests: single rule, deny rule, fan-out (2×2=4 rules), idempotency, stale removal, instance migration, no-policy no-rules (7 tests)
- [x] Unit tests: nftables allow, deny, setup commands, wildcard source, zero port (5 tests)
- [x] Integration test: DSL → policy facts → endpoints → derived allow rule (full pipeline)
- [x] Integration test: DSL deny rule → derived deny rule
- [x] Integration test: multiple allow/deny rules in one network block

### Phase 61 — Service Groups (M59)

#### 61a — DSL & facts
- [x] Parse `group` block with `process` and `share` keywords (distinct from auth `group`)
- [x] `ServiceGroupDecl` AST node: name, process list, shared resources (network, volume names)
- [x] Compiler emits `desired/group/{name}/process/{svc}` and `desired/group/{name}/share/{type}` facts

#### 61b — Co-scheduling
- [x] Scheduler treats group members as a unit: all processes in a group placed on same node
- [x] Shared network: group members share a network namespace (same IP, different ports)
- [x] Shared volume: group members mount the same volume at configurable paths

### Phase 62 — Vertical Autoscaling Controller (M60) ✅

#### 62a — Recommendation engine
- [x] AutoscaleController computes vertical scaling using P95 sliding window (5m) over metric history
- [x] Recommendation algorithm: `ceil(currentResource * P95_usage / targetUtilization%)`, clamped to policy bounds
- [x] Writes `intent/autoscaler/service/{svc}/resources/cpu` and `/memory` recommendation facts

#### 62b — Reconciliation
- [x] IntentResolverController merges vertical recommendations into effective resource requirements
- [x] Agent reads effective/ resources (with desired/ fallback), tracks applied resources per instance
- [x] Runtime.Resize interface: SimulatorRuntime supports live resize, Process/Container return ErrResizeUnsupported
- [x] Agent detects resource change → tries Resize, falls back to stop+restart if unsupported
- [x] Asymmetric stabilization: 60s scale-up window, 5m scale-down window

### Phase 63 — Cloud Provider Real APIs (M61)

#### 63a — AWS adapter
- [x] Real AWS STS `AssumeRoleWithWebIdentity` implementation (replace stub)
- [x] EC2 instance lifecycle: detect terminated instances, cordon nodes
- [x] ELB/ALB creation for `expose external` services (NLB + Target Group + Listener)
- [x] VPC route programming for node subnets

#### 63b — GCP adapter
- [x] Real GCP STS token exchange (replace stub, raw HTTP for Workload Identity Federation)
- [x] GCE instance lifecycle
- [x] Cloud Load Balancer for external services (Target Pool + Forwarding Rule)
- [x] VPC route programming

#### 63c — Secrets KMS integration
- [x] KMS envelope encryption: KeyProvider interface + LocalKeyProvider + AWSKMSKeyProvider + GCPKMSKeyProvider + VaultTransitKeyProvider
- [x] Master key rotation without re-encrypting all secrets (RewrapEnvelope + RotateKeyProvider)
- [x] `cca secret set/get/list/delete` CLI commands + /api/secret endpoint with envelope encryption
- [x] SecretStore and CredentialStore refactored from raw master key to KeyProvider + SealEnvelope/OpenEnvelope
- [x] Agent decrypts at materialization time using scoped KMS credentials (agent/kms_secrets.go + --kms-provider/--kms-key flags)

### Phase 64 — Production Hardening (M62)

#### 64a — VM integration test infrastructure
- [x] Vagrantfile: 3 Ubuntu 24.04 VMs via libvirt (node-1, node-2, node-3)
- [x] `test/e2e/cluster_test.sh`: provision → install → server → join → apply → verify → teardown
- [x] GitHub Actions self-hosted runner on testbed-100.43, triggered on release or nightly cron
- [x] Exit 0/1 for CI green/red

#### 64b — Install scripts
- [x] `install.sh`: download release binary, detect arch, install to /usr/local/bin
- [x] `install-demo.sh`: download + Vagrant provision + deploy demo cluster
- [x] Ansible playbook for multi-host deployment (alternative to shell script)

#### 64c — Test workloads
- [x] `test/e2e/workloads/zabbix.cca`: multi-component (server + database + web frontend)
- [x] `test/e2e/workloads/java-app.cca`: single service with health endpoint
- [x] Health-check script: wait for instances running, endpoints reachable, DNS resolution

### Phase 65 — Placement Policy & Tenant Isolation Tests (M63)

#### 65a — Documentation
- [x] `docs/placement-policies.md`: CCattler vs K8s placement mapping with ASCII diagrams
- [x] Diagrams for require, prefer, restrict/accept, zone spread, combined (node reservation)
- [x] Scheduling matrix: attract vs repel vs reserve

#### 65b — Missing scheduler unit tests
- [x] `TestZoneSpreadPlacement` — 3 nodes, 3 zones, 3 instances → 1 per zone
- [x] `TestZoneSpreadUnbalanced` — 2 existing in zone-a → new goes to zone-b
- [x] `TestArchitectureFilterAmd64` — amd64 constraint, mixed nodes
- [x] `TestArchitectureFilterArm64` — arm64 constraint
- [x] `TestArchitectureEmptyPassesAny` — node with no arch passes any constraint

#### 65c — E2E placement + tenant test script
- [x] `test/e2e/placement_test.sh`: 12 scenarios, exit 0/1
- [x] 7 placement DSL fixtures in `test/e2e/workloads/placement-*.cca`
- [x] Scenario 1: require label match → instance on correct node
- [x] Scenario 2: require no match → fallback to any node
- [x] Scenario 3: prefer scoring → preferred node gets first instance
- [x] Scenario 4: restrict blocks service without accept
- [x] Scenario 5: accept allows scheduling on restricted node
- [x] Scenario 6: zone spread → 1 instance per zone
- [x] Scenario 7: architecture filter → excludes arm64 node
- [x] Scenario 8: combined (require+prefer+accept+spread+arch) → correct intersection
- [x] Scenario 9: tenant quota ALLOW (within limit) via /api/apply
- [x] Scenario 10: tenant quota DENY (exceeded) → HTTP 403
- [x] Scenario 11: deleting tenant → rejects new services
- [x] Scenario 12: restrict + quota combined

### Phase 64 — Node Drain & Disable/Enable (M64)

- [x] `NodeDisabled` state in `types/state.go` — scheduler excludes, existing workloads untouched
- [x] `DrainController` in `controllers/drain.go` — watches placements + node states, evicts instances from draining nodes one per service per cycle
- [x] Drain metadata fact keys: `derived/node/{id}/drain/started`, `derived/node/{id}/drain/initiator`
- [x] CLI commands: `cca drain <nodeID> [--grace-period 30s]`, `cca disable-node <nodeID>`, `cca enable-node <nodeID>`
- [x] API routes: `POST /api/node/drain|disable|enable`
- [x] Cloud node lifecycle integration: `NodeDisabled` → draining transition on cloud instance termination
- [x] Node failure controller skip: don't lease-timeout → unreachable for nodes in `NodeDraining`
- [x] Unit tests: `controllers/drain_test.go` — gradual eviction, grace period, drain completion
- [x] Integration test: deploy 3 nodes, drain 1, verify instance migration

### Phase 65 — Disruption Budgets (M65)

- [x] `DisruptionDecl` AST struct: `MinAvailable`, `MaxUnavailable` in `lang/ast.go`
- [x] DSL syntax: `disruption { min_available 3 }` inside service block
- [x] Parser + compiler: emit `desired/service/{name}/disruption/min_available` facts
- [x] DrainController integration: check `running - draining > min_available` before evicting
- [x] Rollout controller integration: disruption budget as safety ceiling for `maxUnavailable`
- [x] Parser/compiler tests for `disruption` block
- [x] Integration test: 5 instances with `min_available 3`, drain node, verify never below 3

### Phase 66 — Stateful Workloads (M66) ✅

- [x] `Stateful bool` field on `ServiceDecl` in `lang/ast.go`
- [x] DSL syntax: `stateful` keyword inside service block
- [x] Ordinal instance IDs: `postgres-0`, `postgres-1`, `postgres-2` (instance controller)
- [x] Ordered startup: instance N+1 only created when N is running
- [x] Reverse scale-down: highest ordinal removed first
- [x] Per-ordinal volumes: `postgres-0-pgdata` automatic naming (`controllers/stateful_volume.go`)
- [x] Stable DNS: `postgres-0.cca.local` resolves to instance IP (`controllers/stateful_dns.go`)
- [x] Stateful volume controller: `controllers/stateful_volume.go`
- [x] Stateful DNS controller: `controllers/stateful_dns.go`
- [x] Unit tests: ordinal creation, ordering, reverse scale-down, per-ordinal volumes, DNS (19 tests)
- [x] Integration test: 3-instance stateful service with DNS and volume verification

### Phase 67 — Production Readiness Validation (M67)

Motivated by external review from a principal K8s engineer (design/chat-03oct-1.md). Goal: build measurable evidence for the reviewer's test matrix — controller failure isolation, HA resilience, chaos recovery metrics, and security test evidence.

#### 67a — Controller Failure Isolation Tests

- [x] `TestControllerIsolation_SchedulerCrash` — kill scheduler, verify instance/endpoint/network controllers continue operating; workloads already placed keep running
- [x] `TestControllerIsolation_NetworkControllerCrash` — kill network controller, verify scheduler still places and instances still start
- [x] `TestControllerIsolation_InstanceControllerRestart` — restart instance controller mid-reconciliation, verify no duplicate instances, no orphans
- [x] `TestControllerIsolation_AllControllersRestart` — stop all controllers, verify running workloads survive, controllers re-derive state from store on restart
- [x] `TestConcurrentControllerRecovery` — kill 3 controllers simultaneously, restart them, verify convergence with no conflicts (optimistic concurrency prevents double-writes)

#### 67b — HA & Control Plane Resilience Tests

- [x] `TestEtcdUnavailable_WorkloadsKeepRunning` — partition agents from etcd, verify containers stay running (agent cached state); reconnect, verify convergence
- [x] `TestControlPlaneRestart_NoDataLoss` — stop server + all controllers, restart, verify desired/observed state intact, reconciliation resumes
- [x] `TestLeaderElectionFencing` — simulate two controller runners, verify only leader writes (store transaction CAS rejects stale runner)
- [x] `TestDisasterRecovery_EtcdSnapshot` — populate cluster, snapshot etcd, destroy and restore, verify cluster recovers to pre-snapshot state
- [x] `TestSplitBrainHeal` — partition network between controllers and subset of agents, heal partition, verify convergence without duplicates
- [x] `TestNetworkPartition_EndpointStaleness` — partition a node, verify its endpoints are removed within lease timeout; heal, verify endpoints re-added
- [x] `TestStorageFailure_VolumeDisappears` — delete a volume's observed facts mid-operation, verify storage controller detects and re-attaches or reports degraded
- [x] `TestStorageFailure_SlowStore` — inject artificial latency into store operations, verify controllers degrade gracefully (backoff, no crash loops)
- [x] `TestRollingControlPlaneUpgrade` — stop one API replica at a time while traffic continues, verify zero dropped requests; restart controllers sequentially, verify no reconciliation gap

#### 67c — Chaos Benchmark with Recovery Metrics

Extend `chaos/` and `loadtest/` to produce a structured report comparing recovery behavior at different scales.

- [x] `RecoveryReport` struct: fields for scale (nodes, workloads), scenario, convergence time, instances lost, instances recovered, control plane load (txn/sec), scheduling latency
- [x] `TestChaosBenchmark_100Workloads` — 10 nodes, 100 workloads, 5 failure scenarios, measure recovery metrics per scenario
- [x] `TestChaosBenchmark_1000Workloads` — 50 nodes, 1000 workloads, same 5 scenarios
- [x] `TestChaosBenchmark_5000Workloads` — 200 nodes, 5000 workloads, same 5 scenarios (extends Phase 68 load test)
- [x] JSON report output: `cca benchmark --json` prints the structured `RecoveryReport` (can be compared across releases)
- [x] Add node-recovery scenario to chaos runner: kill node, wait for lease expiry, verify replacement scheduling time
- [x] `TestAutoscalerOscillation` — inject rapidly alternating high/low CPU metrics, verify stabilization windows prevent thrashing (instance count stays stable within bounds)

#### 67d — Security Test Evidence

- [x] `TestCompromisedControllerCannotEscalate` — scheduler identity cannot write to `desired/` or `secret/` prefixes (store write-domain enforcement)
- [x] `TestCompromisedNodeCannotWriteDesired` — node agent identity is restricted to `observed/node-X/*`, verify 403 for `desired/` writes
- [x] `TestTenantIsolation_CrossTenantRead` — tenant A principal cannot read tenant B services/secrets via API
- [x] `TestTenantIsolation_CrossTenantWrite` — tenant A principal cannot modify tenant B resources
- [x] `TestSecretNeverInPlaintext` — scan all fact store keys after cluster deployment, verify no key under `secret/` contains plaintext values
- [x] `TestCertificateRotation` — rotate node certificate mid-operation, verify agent re-authenticates without downtime

#### 67e — Runtime, Observability, API & Ecosystem Evidence

- [x] `TestContainerRuntime_ImagePullFailure` — configure a non-existent image, verify instance stays pending with clear error in observed state (not crash loop)
- [x] `TestContainerRuntime_OOMKill` — simulate OOM via cgroup limit, verify agent detects killed container and reports failed state
- [x] `TestContainerRuntime_GracefulShutdown` — send stop to running container, verify SIGTERM → grace period → SIGKILL sequence and correct state transitions
- [x] `TestObservability_DecisionAuditTrail` — deploy a service, verify event stream contains entries explaining *why* each placement/scaling/endpoint decision was made (scheduler reason, controller action)
- [x] `TestObservability_ReconciliationExplainability` — after a node failure, verify `cca events` output shows the causal chain: node unreachable → instances failed → replacements created → placed on surviving nodes
- [x] `TestAPIVersioning_BackwardsCompatibility` — verify existing `.cca` files from earlier phases still parse and compile without errors (regression suite for DSL grammar)
- [x] `TestAPIStability_StatusEndpointContract` — verify `/status` JSON schema has not changed field names or types (snapshot comparison against a committed schema fixture)
- [x] `TestEcosystem_ControllerSDKPlugin` — write a minimal external controller (custom fact type + reconciler), register it via the controller SDK, verify it receives facts and writes back through the standard `Controller` interface
- [x] `TestEcosystem_WatchIntegration` — external process connects to `/api/watch`, receives real-time fact changes, verifies event format is documented and stable

#### 67.5 — Correctness Audit Fixes

- [x] **67.5a — Silent parse failures**: Replace `_ = strconv.Atoi/ParseInt` and `_ = fmt.Sscanf` with proper error handling across `types/codec.go` (18), `scheduler/scheduler.go` (2), `controllers/rollout.go` (4), `controllers/intent.go` (2), `controllers/clusterscale.go` (2), `lang/parser.go` (1), `agent/dataplane.go` (1), `security/network_policy.go` (1), `tenant/tenant.go` (4), `cmd/cca/command_server.go` (1), `cmd/cca/command_benchmark.go` (3)
- [x] **67.5b — Error visibility**: Add logging to silent `return` paths in `tenant/lifecycle.go`, `agent/agent.go`, `agent/probes.go`, `types/eventlog.go`, `controllers/leader.go`; fix TLS error discard in `cmd/cca/command_agent.go`; fix audit log error swallowing in `security/audit.go`; fix infra simulator success-on-failure in `infra/simulator.go`
- [x] **67.5c — Data plane correctness**: Fix iptables error handling in `network/iptables_dataplane.go` (`ensureVIPAddress`/`ensureDummyInterface`); replace hardcoded `127.0.0.1` in `agent/dataplane.go`; fix VIP port=0 default
- [x] **67.5d — Magic numbers**: Extract 68 raw literals to named constants across `cmd/mcp/tools.go` (21), `cmd/cca/command_benchmark.go` (16), `chaos/chaos_cluster.go` (4), `chaos/chaos_runner.go` (3), `cmd/cca/command_run.go` (1), `cmd/cca/command_status.go` (4), `network/iptables_dataplane.go` (1)
- [x] **67.5e — Long function refactoring**: Break down 19 functions exceeding 80-line limit; added exclusion comments for 8 flat dispatch/data functions
- [x] **67.5f — Duplication & dead code**: Extract 3 shared parsing helpers to `controllers/helpers.go`; delete 15 dead `Key*` functions from `types/keys.go`

#### 67f — Production Readiness Report

- [x] `cca readiness` CLI command: runs the test matrix, prints pass/fail table covering the reviewer's 16 areas (scheduling, control plane, network, nodes, storage, upgrades, reconciliation, security, multi-tenancy, autoscaling, topology, runtime, observability, recovery, API, ecosystem)
- [x] Each area maps to 1-3 existing tests; report aggregates results and shows evidence links
- [x] Missing areas marked as "not yet validated" with clear gap description

### Phase 68 — Scheduler Scale (M68)

- [x] `NodeCapacityCache` in `scheduler/cache.go` — persistent min-heap, incremental updates via `heap.Fix` (O(log n))
- [x] Batch placement: group unplaced instances by service, cache filtered candidates per service
- [x] Optional `DeltaController` interface: `ReconcileDelta(allFacts, changedEvents)` with delta buffer, coalescing, overflow fallback (Phase 87)
- [x] Extended load test: `TestSyntheticCluster100Nodes2000Workloads` in `loadtest/loadtest_test.go` (100 nodes, 10 services, 2000 instances)
- [x] Benchmark: 200n/5000i — 3.2ms/2.8MB (was 90ms/340MB) = 28× faster, 121× less memory
- [x] Hot-path fixes: pointer-based node info map, O(1) node index map, O(1) zone map

### Phase 69 — Node Runtime Inspection (M69)

- [x] Agent HTTP debug API: `/debug/containers`, `/debug/images`, `/debug/stats` on agent's local port
- [x] `cca node-inspect <node-id>` CLI: queries agent API, shows live runtime containers, images, resource usage
- [x] `cca agent debug` local command: talks directly to containerd, bypasses control plane
- [x] `cca exec <instance-id> -- <command>` CLI: exec into a running container via agent relay
- [x] Image management: `cca images list`, `cca images pull <image>`

### Phase 70 — Transaction Budgeting & Controller Batching (M70)

- [x] Runner safety net: add `maxTransactionChanges = 60` constant, truncate oversized change sets before building transactions, log warning when truncation fires
- [x] FailureController rate-limiting: add `maxReplacementsPerCycle = 10` (10 × 4 ops = 40, follows DrainController pattern), remaining failures converge in subsequent cycles via watch re-trigger
- [x] NodeFailureController rate-limiting: add `maxInstanceStateChangesPerCycle = 50`, truncate instance state changes per cycle
- [x] MemoryStore enforces 128-op transaction limit: add `ErrTransactionTooLarge`, reject oversized transactions so tests surface overflow bugs before production
- [x] Convergence regression test: 50 nodes, 1000 instances, 5 failed nodes, 128-op limit enforced, assert all replacements land with 0 abandoned reconciliations
- [x] Chaos benchmark 1000/5000 workloads passes with transaction batching

Plan: `.claude/plans/graceful-brewing-whale.md`
Analysis: `design/chat-06oct.md`

### Phase 71 — Post-Review Correctness Fixes (M71)

- [x] Runner rejects oversized change sets instead of truncating (prevents splitting atomic operation groups)
- [x] FailureController drain cap: `MaxDrainsPerCycle = 10` (20 drain ops + 40 replacement ops = 60, at budget)
- [x] Remove heartbeat from agent watch handler (eliminates N² write amplification)
- [x] Leader election fencing: CAS-guarded renewal detects stale holder, release verifies ownership before delete
- [x] Stateful service respects creation budget, missed parse error at instance.go:125 fixed
- [x] Agent skips failed instances (prevents race with FailureController replacements)
- [x] Drain readiness moved to `derived/` prefix (eliminates two-writer conflict with agent probe state)
- [x] Stale drain_since cleared on liveness recovery (prevents premature replacement on next failure)
- [x] Endpoint controller checks derived drain_readiness to gate endpoints during drain
- [x] Watch compaction resilience: agent returns error on channel close, runner signals controller restart

Plan: `.claude/plans/jolly-booping-blanket.md`
Review: `design/chat-07oct.md`

### Phase 72 — Correctness II: Budget Alignment, HA Fencing, Agent Resilience (M72)

- [x] FailureController recovery cap: `defaultMaxRecoveriesPerCycle = 10` prevents unbounded drain-clear changes
- [x] NodeFailureController single budget: compute instance budget after node state changes, total ≤ 60
- [x] InstanceController output guard: cap total changes per cycle to prevent creation + scale-down overflow
- [x] Audit all controllers for worst-case output exceeding 60 changes; add budget contract comment in runner.go
- [x] EndpointController watches `derived/instance/` prefix for drain readiness events
- [x] NodeFailureController warns on corrupt heartbeat timestamps instead of silently dropping
- [x] Runner validates no duplicate keys in transaction (etcd requires unique mutation keys)
- [x] Runner clamps MaxReconciliationAttempts to minimum 1
- [x] Agent watch resilience: internal retry loop with backoff on watch closure instead of permanent death
- [x] HA runner awaits controller shutdown before allowing new leader's controllers to start

Plan: `.claude/plans/jolly-booping-blanket.md`
Review: `design/chat-07oct-1.md`

### Phase 73 — Derived Failure Markers & CAS Decoupling (M73)

Move failure-path writes from `observed/instance/*` to `derived/instance/*` markers and decouple input key guards from read-only prefixes. Eliminates shared-key CAS contention between controllers and agents — root cause of loadtest livelock at 50+ nodes.

- [x] New key helpers: `KeyDerivedInstanceNodeFailure(id)` → `derived/instance/{id}/node_failure`, `KeyDerivedInstanceControllerStopped(id)` → `derived/instance/{id}/controller_stopped`
- [x] NodeFailureController: write `derived/instance/{id}/node_failure = true` instead of `observed/instance/{id}/state = failed`
- [x] FailureController `stopAndReplace`: write `derived/instance/{oldID}/controller_stopped = true` instead of `observed/instance/{oldID}/state = stopped`
- [x] `effectiveInstanceState(fields)` helper: merges observed state with derived markers (`controller_stopped` → stopped, `node_failure` → failed)
- [x] Update all instance-state consumers to use effective state: InstanceController, EndpointController, RolloutController, AutoscaleController, ClusterScaleController, DrainController, EventProjector, StatefulDNSController
- [x] Runner `appendInputKeyGuards`: only guard on facts within the controller's declared write domain
- [x] Agent reconciliation: check derived markers in skip logic
- [x] Update write domains in `topological_sort.go`: node-failure → `{"observed/node/", "derived/instance/"}`
- [x] Marker priority: `controller_stopped` takes priority over `node_failure` — prevents replacement cascade livelock
- [x] Node recovery: `identifyUnreachableNodes` checks heartbeat even for "unreachable" nodes — enables recovery after partition healing
- [x] Stale marker cleanup: `cleanupStaleNodeFailureMarkers` deletes `node_failure` markers when nodes recover
- [x] Update unit tests: failure_test.go, nodefailure_test.go verify derived/ writes; node recovery test added
- [x] Chaos test diagnostics: DiagnosticDump, per-event logging, convergence timeout details
- [x] All chaos tests pass (including 3x repeat): full chaos, partition+heal, matrix combinations

### Phase 74 — Atomic Change Groups & Stateful Marker Lifecycle (M74)

Prevent budget truncation from splitting multi-key atomic operations and fix stale derived marker poisoning of reusable stateful ordinals. Design: [design/milestones/m74-atomic-change-groups.md](design/milestones/m74-atomic-change-groups.md).

- [x] Add `Group string` field to `Change` struct and `groupedChanges` helper
- [x] Replace runner `[:maxTransactionChanges]` with group-aware `takeWholeGroups`
- [x] Sort changes by `(Group, Key)` to keep groups contiguous
- [x] InstanceController: group 3-key stateless creations and 4-key stateful creations
- [x] FailureController: group 4-key replacements, 2-key drains, 2-key recoveries
- [x] Other multi-key controllers: group endpoint, network, storage, rollout operations
- [x] Stateful marker cleanup: `createNextStatefulInstance` deletes stale `controller_stopped` and `node_failure` markers on ordinal recreation
- [x] `ReadInstance` uses `effectiveInstanceStateFromFields` (matches `ListInstances`)
- [x] Watch context leak: per-loop child context in `runControllerLoop`
- [x] Tests: stateful ordinal reuse regression, group-aware truncation, ReadInstance consistency
- [x] Loadtest: `TestTransactionBudgetingConvergence` passes (recovery in ~5m)

### Phase 75 — Post-Review Correctness III (M75)

Fixes from ChatGPT review `chat-08oct-2.md`: VIP deletion atomicity, agent node resurrection race, oversized group hard error, telemetry prefix separation, independent heartbeat goroutine.

- [x] VIP deletion: include DNS delete in `vip-remove/` group (network.go)
- [x] Agent `PublishAliveState`: skip `NodeUnreachable` in addition to draining/disabled
- [x] Runner `takeWholeGroups`: return error for groups exceeding transaction budget
- [x] Telemetry prefix: move agent telemetry writes to `observed/telemetry/` prefix
- [x] Heartbeat goroutine: decouple heartbeat from main reconciliation ticker
- [x] Tests: VIP deletion grouping, agent skip-unreachable, oversized group error, telemetry prefix isolation
- [x] Loadtest: `TestTransactionBudgetingConvergence` still passes

### Phase 76 — Correctness IV: Atomic Liveness, Storage Idempotency, Projector Resilience (M76)

Fixes from ChatGPT review `chat-08oct-3.md`: CAS liveness race, storage pre-commit side effects, heartbeat guard, projector reconnect, production heartbeat stress test. Design: [design/milestones/m76-correctness-iv.md](design/milestones/m76-correctness-iv.md).

- [x] `SetHeartbeatInterval` / `SetInterval`: guard against zero/negative durations
- [x] `PublishAliveState`: remove from heartbeat loop, make startup-only with CAS transaction
- [x] `NodeFailureController` owns all `unreachable→alive` recovery (confirmed — no regression)
- [x] Event projector: per-prefix reconnect loop replacing `mergeWatchChannels`
- [x] Storage intent/executor: `reconcileVolumeResize` and `reconcileVolumeMigration` emit pending-operation facts instead of calling provider directly
- [x] Storage executor: post-commit method reads pending ops, calls provider idempotently, writes completion
- [x] Volume operation keys: `KeyDerivedVolumePendingOperation`, `KeyDerivedVolumeLastOperation`
- [x] Snapshot names: deterministic IDs instead of `time.Now().UnixMilli()`
- [x] Production heartbeat stress test: 50 agents, default guards, slow reconciliation, zero false failures
- [x] Loadtest: `TestTransactionBudgetingConvergence` still passes

### Phase 77 — Correctness V: Storage Retry, Operation Isolation, Watch Continuity, Cloud Post-Commit (M77)

Fixes from ChatGPT review `chat-09oct.md`: storage operations stuck after provider failure, duplicate pending-operation key collision, event projector watch gap on reconnect, cloud controllers pre-commit side effects. Design: [design/milestones/m77-correctness-v.md](design/milestones/m77-correctness-v.md).

- [x] Runner calls `ExecutePostCommitOperations` on every cycle (not just non-empty txn)
- [x] Resize: defer observed size update to post-commit after provider success
- [x] Distinct pending keys: `pending_resize` and `pending_snapshot` (no duplicate-key collision)
- [x] Test: resize retry after provider failure
- [x] Test: simultaneous resize + migration produces no duplicate key
- [x] Event projector: revision-aware reconnect with `StartRevision`
- [x] Event projector: handle `EventCompacted` with full resync
- [x] Test: event projector reconnection with actual channel closure
- [x] Cloud LB controller: durable-intent/post-commit pattern
- [x] Cloud route controller: durable-intent/post-commit pattern
- [x] Test: cloud LB post-commit execution
- [x] Test: cloud route post-commit execution
- [x] All tests pass, lint clean

### Phase 78 — Durable Capacity Request State Machine (M78)

Converts ClusterAutoscaleController from direct provider calls to durable-intent/post-commit pattern. Scheduler emits structured unplaced-demand facts so the autoscaler can distinguish capacity shortages from unsatisfiable constraints. Borrows lifecycle model from Karpenter. Design: [design/milestones/m78-capacity-state-machine.md](design/milestones/m78-capacity-state-machine.md).

- [x] `CapacityRequestState` and `UnplacedReason` typed enums
- [x] Capacity request and unplaced-demand key functions in `types/keys.go`
- [x] `RequestNodeWithRequirements(ctx, requestID, requirements)` on InfrastructureProvider
- [x] SimulatorInfraProvider implements new interface with idempotency
- [x] Scheduler emits `derived/scheduler/unplaced/` facts with reason and requirements
- [x] Scheduler cleans up stale unplaced facts when instances get placed
- [x] Write domains registered for scheduler and cluster-autoscale
- [x] ClusterAutoscaleController rewritten: Reconcile returns `[]Change`
- [x] Scale-up via durable capacity request facts (pending → launching → ready)
- [x] Scale-down via durable removal request facts (post-commit pattern)
- [x] `ExecutePostCommitOperations` calls provider, transitions state machine
- [x] Unit tests: autoscaler Reconcile, post-commit, provider failure retry
- [x] Unit tests: scheduler unplaced-demand emission and cleanup
- [x] Integration test updated for new constructor and full pipeline
- [x] All tests pass, lint clean

### Phase 92 — Secret Materialization (M92)

Implemented as bind-mount secret delivery via ConfigFiles (`/run/cca-secrets/{name}`), not the HTTP
Secret API originally planned here. The HTTP API approach was superseded — see M92 in the milestone
table for what shipped. Original checklist removed.

### Phase 118 — Route Block & Sticky Sessions (M118)

Top-level `route` DSL block for traffic routing with session affinity. Inspired by Traefik IngressRoute / nginx upstream sticky — CCattler equivalent is the `route` block.

**Phase 1 — DSL + Facts** (done)
- [x] `RouteDecl`, `RouteStickyDecl`, `RouteCookieSettings` AST nodes in `lang/ast.go`
- [x] `parseRouteDeclaration` with host, path, service+port, sticky cookie/source-ip in `lang/parser.go`
- [x] `compileRouteDeclaration` and `compileStickyFacts` in `lang/compiler.go`
- [x] 10 `KeyDesiredRoute*` functions in `types/keys.go`
- [x] 8 parser tests (full, minimal, bare cookie, source-ip, missing service, unknown field, unknown sticky, no port)
- [x] 4 compiler tests (full, minimal, source-ip, bare cookie defaults)
- [x] Design doc: `design/routes-sticky-sessions.md`
- [x] `examples/reference.cca` — Debian-style annotated config with all DSL constructs

**Phase 2 — Route Controller** (done — checklist was stale, code exists)
- [x] `ScanDesiredRoutes`, `KeyDerivedRouteBackends`, `KeyDerivedRouteProxyPort` key functions in `types/keys.go`
- [x] `RouteController` in `controllers/route.go` — watch `desired/route/` + `observed/endpoint/`
- [x] Reconcile: read route facts → resolve target service → collect healthy backend addresses
- [x] Write `derived/route/{name}/backends` (comma-separated host:port)
- [x] Write `derived/route/{name}/proxy-port` for cookie-sticky routes (allocated from port range)
- [x] Register in runner controller list (`helpers.go:281`)
- [x] Integration tests: route with/without sticky → correct derived facts (`controllers/route_test.go`)

**Phase 3 — Agent Data Plane** (done — checklist was stale, code exists)
- [x] Source-IP affinity: nftables `jhash` for source-IP sticky (M121)
- [x] Cookie affinity: `CookieStickyProxy` (`network/cookie_proxy.go`, 272 lines)
- [x] Proxy sets `Set-Cookie` on first request, reads cookie → routes to same backend
- [x] Backend failure: proxy detects down backend, picks new one, rewrites cookie
- [x] Agent lifecycle: start proxy when cookie-sticky route appears, stop when removed
- [x] nftables redirect matching traffic to local proxy port
- [x] E2E test: M123 adds whoami + cookie jar sticky validation

### Phase 119 — Service Tags & Cross-Service Queries (M119)

User-defined key=value tags on services for grouping and filtering. Not used for scheduling (that's `placement`) or identity (that's `owner`/tenant).

- [x] `tags` sub-block in service declarations: `tags { team "payments"  tier "frontend" }`
- [x] Parser: `parseTagsBlock` in `lang/parser.go`, `TagDecl` in `lang/ast.go`
- [x] Compiler: `desired/service/{name}/tag/{key}` = `{value}` facts
- [x] `cca get services --tag team=payments` — filter by tag match
- [x] `cca logs --tag team=payments` — aggregate logs across all matching services
- [x] `cca top workloads --tag tier=frontend` — scoped resource view
- [x] Parser + compiler tests
- [x] CLI integration tests

### Phase 120 — DSL Formatter & Linter (M120)

`cca fmt` for canonical formatting, `cca lint` for validation without writing to store.

- [x] AST→text emitter (`lang/formatter.go`): serialize AST back to canonical `.cca` syntax
- [x] Consistent indentation (4 spaces), deterministic block ordering, trailing newline
- [x] Idempotent: `fmt(fmt(input)) == fmt(input)`
- [x] `cca fmt <file>` command: parse → re-emit → overwrite (or `--check` for CI dry-run)
- [x] `cca lint <file>` command: parse + validate without writing to store
- [x] Lint checks: undefined service references in routes/groups/network rules
- [x] Lint checks: duplicate names, missing required fields, port range validation
- [x] Formatter tests (round-trip for every DSL construct)
- [x] Lint tests (error cases for each check)

### Phase 132 — Image Pull Secrets (M132)

Registry authentication for pulling container images from private registries. Services and jobs reference a named secret containing registry credentials. The agent resolves the secret at pull time and passes credentials directly to nerdctl.

- [x] `ImagePullSecret string` field on `ServiceDecl` and `JobDecl` in `lang/ast.go`
- [x] `image_pull_secret` keyword in `lang/parser.go` (service and job blocks)
- [x] `compileServiceImagePullSecretFact` in `lang/compiler.go` — emits `desired/service/{name}/image_pull_secret`
- [x] `compileJobImagePullSecretFact` — emits `desired/job/{name}/image_pull_secret`
- [x] `formatServiceImagePullSecretField` in `lang/formatter.go`
- [x] `KeyDesiredServiceImagePullSecret(name)` and `KeyDesiredJobImagePullSecret(name)` in `types/keys.go`
- [x] `Credentials string` parameter on `ImagePuller.PullImage` in `runtime/runtime.go`
- [x] `--creds user:pass` flag in `runtime/container.go` `PullImage` when credentials provided
- [x] Agent: `lookupImagePullSecretFromStore` + `resolveImagePullCredentials` reads secret name, resolves JSON `{"username":"...","password":"..."}` via secret provider
- [x] Agent: pass resolved credentials to `runtime.PullImage` in `ensureImageAvailable`
- [x] Simulator: track pull credentials in `PullImage` for test assertions
- [x] Parser test: `image_pull_secret` round-trip parse and format
- [x] Compiler test: secret name emitted as fact
- [x] Agent test: pull with credentials passes `--creds` to runtime
- [x] Agent test: pull without secret works as before (no `--creds`)
- [x] Design flow #19 in `design/runtime-invariant-flows.md`

### Phase 133 — CronJobs (M133)

Scheduled recurring jobs using standard cron expressions. A CronController creates job instances on schedule, leveraging the existing JobController for run-to-completion tracking. Hand-rolled 5-field cron parser — no external dependency.

- [x] `CronJobDecl` struct in `lang/ast.go`: Name, Schedule, Image, Command, Completions, Parallelism, BackoffLimit
- [x] `cronjob` top-level keyword in `lang/parser.go` with `parseCronJobDeclaration`
- [x] Fields: `schedule` (string, required), `image`, `command`, `completions`, `parallelism`, `backoff_limit`
- [x] `compileCronJobFacts` in `lang/compiler.go` — emits `desired/cronjob/{name}/schedule`, `/image`, `/command`, `/completions`, `/backoff_limit`
- [x] `formatCronJobDecl` in `lang/formatter.go`
- [x] Store keys in `types/keys.go`: `ScanDesiredCronJobs`, `KeyDesiredCronJobSchedule`, `KeyDesiredCronJobImage`, `KeyDesiredCronJobCommand`, `KeyDesiredCronJobCompletions`, `KeyDesiredCronJobBackoffLimit`
- [x] Derived keys: `KeyDerivedCronJobLastScheduled(name)`, `KeyDerivedCronJobLastStatus(name)`, `ScanDerivedCronJobs`
- [x] `matchesCronSchedule(expression string, currentTime time.Time) bool` — 5-field parser (min hour dom month dow), supports `*`, fixed values, comma-separated lists
- [x] `parseCronField(field string, min int, max int) ([]int, error)` — validates ranges
- [x] `CronController` in `controllers/cronjob.go` implementing `Controller` interface
- [x] Watch: `ScanDesiredCronJobs`, `ScanDerivedCronJobs`, `ScanDesiredJobs` (to check active jobs)
- [x] Reconcile: for each desired cronjob, check if schedule matches current minute
- [x] Skip if `last_scheduled` timestamp is within current minute (double-fire prevention)
- [x] Skip if an active job instance for this cronjob already exists
- [x] On match: create job facts (`desired/job/{name}-{timestamp}/...`), update `last_scheduled`
- [x] Mirror latest job status to `derived/cronjob/{name}/last_status`
- [x] Register `NewCronController()` in `cmd/cca/helpers.go`
- [x] Test: `TestCronScheduleMatching` — various expressions against known times
- [x] Test: `TestCronControllerCreatesJobOnSchedule` — matching schedule creates job
- [x] Test: `TestCronControllerSkipsDuplicateWithinMinute` — no double-fire
- [x] Test: `TestCronControllerSkipsWhenJobActive` — won't create while previous runs
- [x] Test: `TestCronFieldParsing` — edge cases (ranges, commas, wildcards, invalid)
- [x] Design flow #20 in `design/runtime-invariant-flows.md`

### Phase 134 — BPF Binary Consolidation (M134)

Consolidate three separate BPF ELF objects (`cca_ebpf.o`, `cca_tc_dnat.o`, `cca_tc_snat.o`) into a single multi-program ELF embedded in the Go binary via `go:embed`. Eliminates `/usr/lib/cca/*.o` install step, removes `MapReplacements` hack, and simplifies deploy pipeline.

- [x] Create unified `network/ebpf/cca_dataplane.c` containing all 5 BPF programs (connect4, sendmsg4, getpeername4, tc_dnat, tc_snat)
- [x] Move `cca_config` map definition from `cca_tc_snat.c` into shared `cca_maps.h`
- [x] Delete individual C source files (`cca_socket_lb.c`, `cca_tc_dnat.c`, `cca_tc_snat.c`)
- [x] Create `network/ebpf_embed.go` with `//go:embed ebpf/cca_dataplane.o` directive
- [x] Rewrite `network/ebpf_dataplane.go` — single `ebpf.Collection` loaded from embedded bytes, no `MapReplacements`
- [x] Remove `EbpfDataPlane` fields: `elfPath`, `tcELFPath`, `snatELFPath`, `tcCollection`, `snatCollection`
- [x] Remove `loadTCProgram()` and `loadSNATProgram()` methods — programs extracted from unified collection
- [x] New `extractTCPrograms()` method extracts DNAT, SNAT programs and config map from single collection
- [x] Remove filesystem path constants: `ebpfELFPath`, `ebpfTCDNATELFPath`, `ebpfTCSNATELFPath`
- [x] Simplify `closeAllResources()` — one `bpfCollection.Close()` instead of three
- [x] Update `scripts/build-ebpf.sh` — compiles single `cca_dataplane.o` to `network/ebpf/`
- [x] Simplify `Makefile` — `bpf` target produces one file, `deploy-ebpf` no longer copies BPF source
- [x] Remove Ansible on-node BPF compilation tasks (clang install, source copy, compile loop, /usr/lib/cca)
- [x] Update `ebpf_gen.go` bpf2go directive to target `cca_dataplane.c`

### Phase 135 — Scheduler Rebalancing & Pressure Detection (M135)

Prevent thundering-herd placement on cluster startup and detect/correct load imbalance at runtime. Three complementary features: grace period, reactive rebalancing, node pressure warnings.

- [x] Add `initialPlacementGracePeriod` (10s) — defer placement when zero existing placements to let all agents register
- [x] Add `shouldDeferInitialPlacement()` with `firstPendingSeenAt` tracking and configurable grace period
- [x] Implement reactive rebalancing: `rebalancePlacedInstances()` detects max-min load imbalance > threshold
- [x] Rebalance respects constraints: architecture, zone, require labels, restrict/accept (taints/tolerations)
- [x] Rebalance skips grouped instances (co-scheduled services stay together)
- [x] Rebalance capped at `maxRebalanceMovesPerCycle` (2) to prevent oscillation
- [x] Move mechanics: PUT instance placement, DEL source node index, PUT target node index — atomic change group
- [x] Add `detectAndLogNodePressure()` — WARN log when CPU or memory allocation exceeds 80%
- [x] Log WARNING when all valid target nodes are restricted/tainted and rebalance cannot proceed
- [x] `newTestScheduler()` helper with zero grace period for all existing tests
- [x] 9 new tests: grace period (3), rebalancing (6) covering spread, balanced skip, groups, constraints, max moves, target selection
- [x] Update benchmark and fuzz tests to use `newTestScheduler()`
- [x] Design document: `design/scheduler-rebalancing.md`

### Phase 137 — Airflow Probes & Init Hardening (M137)

Harden Airflow workload definitions to match Helm chart probe and init patterns.

- [x] Worker exec-based startup/liveness probes (celery inspect ping) — replaces legacy TCP health
- [x] Init steps for scheduler and worker in e2e workload (connection airflow-db + exec "airflow db check")
- [x] Lint rule: TCP health check without exposed ports warns about silent probe failure
- [x] Update examples/airflow.cca scheduler and worker probes to match

### Phase 138 — cca get endpoints CLI (M138)

Expose existing endpoint facts through the CLI for debugging service discovery.

- [x] EndpointStatus struct in api/status.go (Service, InstanceID, Port, Address)
- [x] Add Endpoints field to ClusterStatus, collectEndpointStatusFromStore scanning endpoint/service/ prefix
- [x] case "endpoints", "ep": in executeGetCommand switch with printEndpointsTableWithOptions
- [x] JSON output in printGetResourceJSON
- [x] Help text updates in main.go

### Phase 139 — Airflow Persistence & Security (M139)

Add persistent volumes and FERNET_KEY secret to Airflow workload definitions.

- [x] Persistent volumes pgdata (10Gi) and redisdata (1Gi) in e2e workload
- [x] Volume mounts for metadata-db (/var/lib/postgresql/data) and redis (/data)
- [x] FERNET_KEY secret (airflow.fernet-key) on webserver, scheduler, worker
- [x] AIRFLOW__CORE__FERNET_KEY_CMD env var across all Airflow services

### Phase 140 — Per-Service Termination Grace Period (M140)

Platform feature: configurable per-service termination grace period for graceful shutdown.

- [x] TerminationGracePeriod field in ServiceDecl AST
- [x] Parser case for termination_grace_period keyword
- [x] Compiler emits desired/service/{name}/termination_grace_period fact
- [x] GracefulStopper optional interface on Runtime
- [x] StopWithGracePeriod on ProcessRuntime, ContainerRuntime, ContainerdRuntime, SimulatorRuntime
- [x] Agent reads fact and uses GracefulStopper at all stop-instance call sites
- [x] Apply 600s to Airflow worker in examples and e2e

### Phase 142 — go-cni Dependency + CNI Conflist Generation (M142)

Add `github.com/containerd/go-cni` dependency and programmatic CNI conflist builder.

- [x] `go get github.com/containerd/go-cni` — wraps libcni, containerd-maintained
- [x] Constants: `cniPluginDirectory`, `cniBridgeName` ("cca0"), `cniConfVersion`
- [x] `buildCNIConflist(networkName, subnetCIDR)` — bridge + host-local IPAM + portmap
- [x] `ensureCNIInitialized()` — lazy init with retry on transient failures
- [x] `containerNetworkState` type tracks per-container netns path and IP

### Phase 143 — CNI Lifecycle in Start/Stop/Status (M143)

Wire network namespace creation, CNI Setup/Remove, and IP tracking into ContainerdRuntime.

- [x] `createNetworkNamespace()` — Linux-only, unshare + bind-mount at /var/run/netns/cca-{id}
- [x] `deleteNetworkNamespace()` — unmount + remove
- [x] `Start()` creates netns, adds `oci.WithLinuxNamespace`, calls CNI Setup, stores IP
- [x] `Status()` and `List()` populate Status.IP from containerCNIStates
- [x] `Stop()` and `StopWithGracePeriod()` call CNI Remove before container deletion
- [x] `cleanupCNIState()` — atomic read-and-delete prevents double teardown
- [x] Platform split: `containerd_netns_linux.go` / `containerd_netns_stub.go`

### Phase 144 — DNS Configuration (M144)

Inject resolv.conf with configured nameserver and search domain into containers.

- [x] `generateResolvConf(dnsAddress, searchDomain)` — builds resolv.conf content
- [x] `buildOCISpecOptions()` writes resolv.conf and bind-mounts at /etc/resolv.conf
- [x] `ExecInit()` also injects resolv.conf for init containers (host networking)
- [x] Webserver startup/readiness probes increased for slow DB migrations

### Phase 145 — Agent IP Publishing Fix (M145)

Fix type assertions so ContainerdRuntime IPs reach the fact store.

- [x] `HostPortProvider` interface in `runtime/runtime.go`
- [x] `startInstanceAndPublishState()` uses interface check instead of `*ContainerRuntime`
- [x] `republishHostPortIfNeeded()` uses interface check instead of `*ContainerRuntime`
- [x] `Status()` is already on Runtime interface — just check IP non-empty

### Phase 146 — Per-Node DNS Forwarder (M146)

Agent-embedded caching DNS forwarder on advertise-addr:53. Routes `*.cca.local` to control plane DNS (server:15353), everything else to system DNS. Init step backoff capped at 30s.

- [x] `network/dns_forwarder.go` — UDP forwarder with TTL-based cache, upstream routing by domain suffix
- [x] `DNSForwarder.Start(ctx)` — bind UDP, read loop, per-query goroutines
- [x] `ParseSystemResolvers()` — reads /etc/resolv.conf, skips self to avoid forwarding loops
- [x] `agent/agent.go` — `dnsForwarder` field, `SetDNSForwarder()` setter, goroutine launch in `Run()`
- [x] `agent/init.go` — `initStepMaxBackoffDelay = 30s` cap, `buildCCattlerResolver()` fallback when forwarder nil
- [x] `cmd/cca/command_agent.go` — `--dns-upstream` flag, forwarder construction with system resolver detection
- [x] `cmd/cca/command_init.go` — setup script emits `--dns-upstream <advertise>:15353`
- [x] `deploy/ansible/roles/worker/templates/cca-agent.service.j2` — `--dns-upstream` from control plane host
- [x] `network/dns_forwarder_test.go` — routing, cache hit/expiry, TTL extraction, resolv.conf parsing

### Phase 147 — Init Container Secret and Connection Mounts (M147)

Init containers receive the same secret/connection file mounts as the main workload container, enforcing the architectural rule "init containers must match main containers."

- [x] `runtime/runtime.go` — `ConfigFiles` field added to `ExecSpec`
- [x] `agent/init.go` — `materializeInitConfigFiles()` resolves secrets + connections for init steps
- [x] `runtime/containerd.go` — `ExecInit` bind-mounts `ConfigFiles` alongside resolv.conf
- [x] `runtime/container.go` — `ExecInit` mounts `ConfigFiles` via `-v` flags
- [x] `runtime/simulator.go` — `ExecInitCall` records `ConfigFiles` for test verification

### Phase 148 — Endpoint Hostname & Address Columns (M148)

Enrich `cca get endpoints` with human-readable HOSTNAME, INTERNAL, and EXTERNAL columns so operators can see how traffic reaches each backend without inspecting raw facts.

- [x] `api/status.go` — `EndpointStatus` gains `Hostname`, `InternalAddress`, `ExternalAddress` fields resolved from observed instance IPs, node addresses, and placement facts
- [x] `cmd/cca/command_status.go` — `cca get endpoints` renders HOSTNAME (`service.cca.local`), INTERNAL (overlay IP:port), EXTERNAL (node IP:host-port) columns
- [x] Integration tests for endpoint address resolution

### Phase 149 — Default Runtime Switch to Containerd (M149)

Switch agent default runtime from nerdctl (`container`) to the containerd direct API (`containerd`). All fixes already landed in containerd runtime: host-networking init containers, exec env var inheritance, CNI lifecycle, resolv.conf injection.

- [x] `cmd/cca/command_agent.go` — default runtime flag value changed from `container` to `containerd`
- [x] Ansible deploy roles updated to drop nerdctl install requirement
- [x] `runtime/container.go` — kept for backward compatibility and test usage, no longer default path

### Phase 150 — Deployment Convergence Observability (M150)

End-to-end visibility into why a deployment isn't converging, without SSH or log parsing. Discovered during Airflow CeleryExecutor deployment where 6 services across 3 nodes cycled for 30+ minutes with no CLI-visible explanation.

**Agent convergence facts:**
- [x] `agent/agent.go` — `publishStatusReason` helper writes human-readable `status-reason/{instanceID}` fact at every lifecycle stage
- [x] `agent/init.go` — `publishInitProgress` writes `init-progress/{instanceID}` JSON fact (step, attempt, maxRetries, lastError, stepLabel)
- [x] `agent/init.go` — init progress published before first attempt so pending instances always show what they're doing
- [x] `agent/probes.go` — `publishProbeProgress` writes `probe-progress/{instanceID}` JSON fact (per-probe-type failure count, threshold, error)
- [x] `agent/probes.go` — `runProbeCheck` returns `(bool, string)` with human-readable error reason (HTTP status, TCP refused, exec error)
- [x] `agent/probes.go` — `probeTracker.lastError` field captures most recent failure reason for each probe type

**Types:**
- [x] `types/state.go` — `InitProgress` struct with `Step`, `TotalSteps`, `Attempt`, `MaxRetries`, `StepLabel`, `LastError`
- [x] `types/state.go` — `ProbeProgress` struct with per-probe-type `Failures`, `Threshold`, `Error` fields

**API:**
- [x] `api/status.go` — reads `status-reason`, `init-progress`, `probe-progress` facts from store
- [x] `api/describe.go` — `cca describe service/instance` shows inline init progress, probe progress, and status reason

**CLI:**
- [x] `cmd/cca/command_status.go` — `cca get instances` REASON column shows compact convergence status
- [x] `cmd/cca/command_status.go` — `formatProbeProgressCompact` includes probe error reason (e.g., `startup:7/60 HTTP GET 10.93.219.4:8080/health failed`)

**Workload tuning:**
- [x] `test/e2e/workloads/airflow.cca` — startup probe `failure_threshold` bumped 30→60 for webserver, scheduler, worker

**Inspecting agent logs on nodes:**

Agent logs use human-readable `key=value` format by default (same under systemd). Use `--log-format json` for structured JSON when feeding into log aggregation pipelines.
```bash
# View recent agent logs (human-readable by default):
vmherd ssh <vm-name> -- 'sudo journalctl -u cca-agent --no-pager -n 50'

# Filter for probe failures:
vmherd ssh <vm-name> -- 'sudo journalctl -u cca-agent --no-pager -n 100' | grep "probe.*failed"

# Filter for init step failures:
vmherd ssh <vm-name> -- 'sudo journalctl -u cca-agent --no-pager -n 100' | grep "init step failed"

# Follow live:
vmherd ssh <vm-name> -- 'sudo journalctl -u cca-agent -f'

# If running with --log-format json, parse with jq:
vmherd ssh <vm-name> -- 'sudo journalctl -u cca-agent --no-pager -n 100 -o cat' | jq -r 'select(.msg == "probe check failed") | "\(.fields.instance) \(.fields.reason)"'
```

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

### Phase 175 — Status Snapshot & Bulk Reads (M175)

Released v1.74.0-beta; one item left (etcd auto-compaction; the read-loop audit and the revision-growth measurement
were placed in M272 on 2026-12-20). Placement (user decision 2026-11-30): the `hostname/x` DNS-key collision
stays separate from M230 until its key-space cause is confirmed (M230's service-field fix does not solve a DNS
namespace collision); the controller read-loop audit comes after M266; the etcd revision-growth measurement comes
after M266 too, so the known write loop does not dominate it.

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
- [x] Placed in M331 (2026-12-20). Open from the same investigation: etcd has no auto-compaction (verified 2026-12-01: nothing in cmd/cca or the Ansible roles sets it); deploy VM disks live on the HDD. (The service DNS key collision and the missing VIP/DNS for hierarchical services moved to M230 on 2026-12-01.)
- [x] Independent review of e0f0647 (`code-reviewer`; approve, livelock fix correct and sufficient). Outcome:
  - fixed — status snapshot scanned `network/dns/` (required) but no section uses it → dropped (14 scans; it also pulled every hostname/instance DNS key)
  - fixed — `collectNetworkingStatusEntries` (`cmd/cca/command_server.go`) built an unused `dnsMapping` from `network/dns/` that would misread hostname/instance keys → removed
  - fixed — code comments claimed hierarchical service DNS stays safe and embedded measurements → corrected (hierarchical names still map to their first segment in `collectDefinedServiceNamesFromFacts`)
  - follow-up — `hostname-dns` and `stateful-dns` have no write domain in `controllerOutputPrefixes`; network's domain `network/dns/` still covers their keys, so its CAS input guards include churning hostname keys and every hostname write triggers a no-op network reconcile; resolve with the `network/dns/service/` migration
  - not audited — `storage.go` (22 deletes) and `clusterscale.go` for other cross-controller stale-deletion loops
- [x] Deploy cluster: uncached `cca get instances` well below 1s on the same environment — run 42370890022 (58fce68, fresh VMs) green: 16/16 stable, gate TLS T1–T15, 0 etcd timeouts; uncached `cca get instances` 0.02–0.06s (16 instances; was 17–21s). etcd over 60s after the livelock fix: 7 revisions/s (was 21), 7 puts/s (was 49), 10 deletes/s (was 50; remainder outside watchable prefixes, likely audit trim), no `network/dns/` churn (was 83/s), 25 WAL fsyncs/s (was 35), 496 reads/s (was 645 — controller polling, see the read audit below)
- [x] Follow-up audit (separate, no mechanical changes): controller read patterns with sequential `Get`s inside per-instance/per-node loops; any change keeps revision guards and CAS — placed in M272 on 2026-12-20 (M266, its precondition, released in v1.111.0-beta)
- [x] Found while benchmarking (moved: audit writes → M181, `/metrics` and secret list → M182): every allowed read through the API's `AuthorizedStore` persists an audit entry (`StoreBackedAuditLog.Log` → `go persistEntry` → etcd Put), so each uncached status call wrote ~615 audit facts; `/metrics` builds the full status on every scrape; the status secret list is always empty in production because the api-server role has no `secrets/` rule (each call logs a denied scan)
- [x] Separately: measure etcd revision growth and telemetry write rate before attributing the 260 MB etcd DB size; compaction/defrag as operations, not this fix — placed in M272 on 2026-12-20 (it already measures etcd writes and revisions per second; M266 released)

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

### Phase 219 — CLI/API Authorization Alignment (M219)

Found 2026-11-14 by the M214 replay's new positive control: `cca status` as a user with no grants printed the full cluster status. The legacy `/status` endpoint (`cmd/cca/command_server.go`) authenticates but checks no capability and applies no team filter, while `/api/status` answers 403. Rule (user decision 2026-11-14): CLI and API follow one authentication and authorization model, documented in the call graphs; every gap is fixed. Spec, decisions and tasks: OpenSpec change [`openspec/changes/archive/2026-11-16-cli-api-authorization-alignment/`](openspec/changes/archive/2026-11-16-cli-api-authorization-alignment/) (proposal, design, spec `api-route-authorization`, tasks).

- [x] Split `design/graphs/AUTH_GRAPH.md` into `AUTHN_GRAPH.md` (authentication, tokens, OIDC, CA, enrollment) and `AUTHZ_GRAPH.md` (store layer, API layer, auth controller, plus a table: route → method → capability → scope → CLI command); secret encryption and key handling to `SECRETS_GRAPH.md` — done (tasks 1.1–1.3) in [tasks.md](openspec/changes/archive/2026-11-16-cli-api-authorization-alignment/tasks.md)
- [x] Failing tests first: every route on the full server mux (API + legacy) as an authenticated principal without grants, every method → 401/403, except a reviewed public allowlist (`/healthz`, `/api/auth/whoami`, `/api/auth/oidc-config`, `/api/enroll`, `/.well-known/`, `/oidc/jwks`; `/metrics` is M182) — done (tasks 0.1–0.6, 2.1–2.5) in [tasks.md](openspec/changes/archive/2026-11-16-cli-api-authorization-alignment/tasks.md)
- [x] `/status`: same capability check and team filter as `/api/status` (callers: `cca status`, `scripts/caddy-sync.sh`, HA e2e scripts) — done: removed, `cca status` reads `/api/status` (tasks 3.1–3.4) in [tasks.md](openspec/changes/archive/2026-11-16-cli-api-authorization-alignment/tasks.md)
- [x] `cca apply` / `cca diff` with `--store etcd` bypass API authorization, policy gate and audit: go through `/api/apply` and `/api/diff` (with M218's remote apply) — done: API only, `--simulate` for local (tasks 4.1–4.5) in [tasks.md](openspec/changes/archive/2026-11-16-cli-api-authorization-alignment/tasks.md)
- [x] `cca token` (join tokens) opens etcd directly: API route with `cluster.admin`, or documented as control-plane-only like the root key commands — done: `/api/node/join-token` (tasks 5.1–5.4) in [tasks.md](openspec/changes/archive/2026-11-16-cli-api-authorization-alignment/tasks.md)
- [x] M214 replay: positive controls per identity (done in run.sh, 2026-11-14) and the audit tenant case with planted markers (done) pass on the deploy cluster — done: 19 passed / 0 failed / 2 skipped in Deploy Testbed 43730645744 (task 6.2) in [tasks.md](openspec/changes/archive/2026-11-16-cli-api-authorization-alignment/tasks.md)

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

### Phase 222 — Container Bridge Keeps a Stale Subnet Address (M222, bug, blocks the M219 release)

Found by the M219 HA runs 43719182631 and 43719570654 (2026-11-15): after a redeploy every container start failed with `CNI setup: plugin type="bridge" failed (add): failed to set bridge addr: "cca0" already has an IP address different from 10.67.102.1/24`. Each Ansible deploy picks a new random `cluster_cidr` (`group_vars/all.yml`, seed = deploy time), so the node gets a new `/24` (`network/node/{id}/subnet`, `allocateNextFreeSubnet`), but the existing `cca0` bridge keeps the previous gateway address. The worker role's "Remove stale cca0" task deletes `cca0` only when it is not a bridge. Invariant: Flow 7 in `design/runtime-invariant-flows.md`.

- [x] Failing test first: `runtime/TestStaleBridgeAddresses` (7 cases: none, correct gateway, earlier gateway, both, wrong prefix length, IPv6 kept, subnet given as host address; invalid subnet is an error). Recorded failing (`undefined: staleBridgeAddresses`), passes now
- [x] Containerd runtime: `ensureCNIInitialized` calls `ensureBridgeAddressMatchesSubnet(cca0, networkCIDR)` before `gocni.New` (`runtime/cni_bridge.go`): removes every IPv4 address except `firstHostAddress`/prefix with `ip addr del`, logs each, a missing bridge is fine. `TestEnsureBridgeAddressMatchesSubnetOnARealBridge` (root only) passes in `unshare --user --map-root-user --net`: earlier gateway removed, current kept
- [x] `NETWORK_GRAPH.md`: "Container bridge cca0" section; nftables/iptables comments now name `cca-vip0`. Flow 7 updated. golangci-lint both tag sets 0 issues, `go test -race -short ./...` green
- [x] Verified 2026-11-15 on 73c49db: e2e-ha 43729152972 and 43729782341 (both with deploy, new random ranges each time: VIP 10.216.0.1 then 10.178.0.1) 24/24, then 43730294196 (no deploy, after check 9 restarted etcd on ctrl-3) 24/24. Before the fix, 2 of 3 deploys with new ranges failed. The agent journal is collected only on failure, so the removal log line itself was not seen. Deploy Testbed 43730645744 on 73c49db GREEN (single control plane, new cca init unit): TEST PASSED, gate TLS T1–T18, stability 16/16, replay 19 passed / 0 failed / 2 skipped

### Phase 223 — `cca fmt` Corrupts String Values (M223, bug)

Found 2026-11-15 while adding `examples/wordpress.cca` (its format round-trip failed). The formatter quoted every string with Go's `%q`, but the DSL lexer has no escape sequences: a plain `"…"` holds any character except `"` and a line break, and `"""…"""` holds anything verbatim. So `cca fmt` broke or silently changed values: a line break or `"` became `\n` / `\"` (the file no longer parses: "unexpected character '\\'"), a backslash was doubled (`C:\data` → `C:\\data`) and a tab became the two characters `\t` (the file still parses, the value is different).

- [x] Failing test first: `lang/TestFormatKeepsTripleQuotedConfigFileParsable` (recorded failing: "formatted output does not parse: 5:58: unexpected character '\\'")
- [x] Fix: `dslStringLiteral` writes a value verbatim in `"…"` unless it holds `"` or a line break, then as a triple-quoted block (the lexer drops one newline after the opening and before the closing `"""`, so leading and trailing line breaks survive). A parsed value never holds `"""`. Used by `quoteIfNeeded` and the gate `key secret` name
- [x] `TestFormatKeepsStringValuesExact` (backslash, tab, `"`, leading and trailing line break, plain): value unchanged and format idempotent. Mutation check: with `%q` back it fails on every case except the plain one
- [x] `examples/wordpress.cca` (three-tier example, nginx config in `examples/wordpress/nginx.conf`) passes `TestFormatRoundTripExampleFiles`

### Phase 224 — `/api/status` Serves a Stale Answer After a Write (M224, bug)

Found by Deploy Testbed 43736523046 on 3355a6b (2026-11-15): "FAIL: gate-tls T14: cca get gates still shows TLS for tls-manual", although T14's handshake wait had seen HTTPS stop. `handleStatus` caches the cluster-wide answer for 2 s (`statusCache`) and nothing cleared it after a write, so `cca get`/`cca status` right after `cca apply` could show the state before the apply. Second bug in the same code: a `?all=true` answer (with stopped instances) was cached under the default key and served to plain status requests.

- [x] Failing tests first: `api/TestStatusShowsApplyImmediately` ("status after apply does not show service fresh (stale cache)") and `TestStatusAllInstancesNotCachedAsDefault` ("plain status lists 1 instances, want 0"), both recorded failing
- [x] Fix: `instrumentedHandler` calls `statusCache.InvalidateAll()` after every non-GET/HEAD request (all API writes go through it). `ResponseCache` has a generation: `handleStatus` takes it before reading the store and `Set` drops an answer built before an invalidation (a read in flight during the write cannot re-cache old data; `TestResponseCacheRefusesStaleGeneration`). Only the default (`all` unset) answer is cached. Unused `Invalidate(key)` replaced by `InvalidateAll`
- [x] gofmt, golangci-lint 0 issues, `go test ./api` green
- [x] Deploy Testbed run (T14): 43746468186 on d614167 green, T14 passes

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

Released v1.83.0-beta; one item left (`cca events` and the two `benchmark` commands ignore unknown flags). User
decision 2026-11-30: fold it into M250 only if M250 fixes the same parser path; otherwise it becomes a small follow-up
bug.

Found by the M221 review (2026-11-16), verified: the flag `switch` in `parseServerCommandArgs` (`cmd/cca/command_server.go:133`) has no `default` case, so `cca server` silently ignores a flag it does not know, and a flag given without its value. A mistyped or removed security flag (`--kms-provider` after M221, a typo in `--tls-cert`, `--oidc-issuer`, `--authn-webhook-url`) leaves the server running without that setting and without any message.

Decision (2026-11-16): kube-apiserver, etcd, Consul and Vault all stop at startup on an unknown flag, through a flag library. Server, agent and init move from hand-written switches to Go's standard `flag.FlagSet` (chosen over adding a `default` case to ~80 `case` blocks): unknown flags, missing values and `--flag=value` come from the library, and `--help` lists every flag. Scope: `server` (31 flags), `agent` (26), `init` (10), the commands that configure a node.

- [x] Tests first: `cmd/cca/daemon_flags_test.go` pins what every existing flag does (all flags → expected configuration, switches, derived values, `--endpoints`/`--store` order); it passed on the old parsers before the change and passes on the new ones. The refusal tests (`TestDaemonFlagsRefuseWhatTheyDoNotUnderstand`) need the new error return, so they could not run against the old code
- [x] `cca server`, `cca agent`, `cca init` refuse an unknown flag, a flag without its value and a stray argument: exit 1, message names it (`error: cca server: flag provided but not defined: --kms-provider (run 'cca server --help' for the flag list)`). Shared helper `cmd/cca/daemon_flags.go`; store, certificate and logging flags registered once for server and agent
- [x] Values that were ignored or ended the process inside the parser are returned errors: `cca init --ca-validity`/`--cert-validity` with a malformed duration (was silently ignored, default used), `--keyring-retire-grace`, unknown store/runtime/dataplane/network/storage names, incomplete `--cert/--key/--ca`
- [x] `--help` for the three commands prints every flag with its meaning and default (printed nothing before)
- [x] Every shipped `cca server` and `cca agent` command line passes only known flags: `TestShippedUnitFilesPassOnlyKnownFlags` feeds the `cca init` setup script, `install.sh`, the Lima file and both Ansible unit templates through the real parsers (7 command lines). It found one: the `cca init` setup script wrote `--etcd-endpoints`, a flag `cca server` never had (`--endpoints`), ignored until now; the server read the same address from `/etc/ccattler/endpoints`. Fixed to `--endpoints`. A first check by shell scan had missed it
- [x] `cca join` (added after the security audit, user decision 2026-11-16): unknown flags were taken as extra positional arguments and ignored, so a mistyped `--ca-cert` dropped the CA file and join fell back to the token's fingerprint. Join now uses the same helper (`parseFlagsAndPositionals`: flags before, between or after `<server-url> <token>`); an unknown flag, a flag without its value and a third argument are errors, and the error never prints the arguments (one is the join token). `TestJoinFlagsAnywhereAndRefusals`
- [x] Placed in M332 (2026-12-20). Not in this milestone: `events` and the two `benchmark` parsers also ignore unknown flags (2–4 flags each, read-only or local commands)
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

### Phase 231 — Faster Deploy Test Runs (M231)

A full Deploy Testbed run takes ~10 minutes (run 43876417058: 598 s) and runs only when dispatched by hand. User decisions 2026-11-16: checkboxes for the slow groups, push-triggered fast runs with whoami and WordPress, full run still required to close a milestone. M230 is paused on branch `m230-hierarchical-service-names` until M231 is done.

Checklist: OpenSpec change [`fast-deploy-test-runs`](openspec/changes/archive/2026-11-16-fast-deploy-test-runs/tasks.md).

### Phase 232 — Containers Get a tmpfs Over /run (M232, bug)

Found by the first WordPress deploy (M231 task 3.2, 2026-11-16), verified: `runtime/containerd.go` builds the container spec from containerd's defaults, which mount a tmpfs on `/run`, and never removes it (no `oci.WithoutRunMount`; Docker and nerdctl do not mount it). Whatever an image ships under `/run` (or `/var/run`, usually a symlink to it) disappears. MariaDB's entrypoint needs `/run/mysqld`: run by hand with `ctr` it prints `find: '/run/mysqld': No such file or directory` and exits 1; under CCattler it crash-looped about every second, and WordPress never got a database. Secret files are bind-mounted under `/run/secrets` and `/run/cca-secrets` (Flow 27) and must keep working without the tmpfs.

OpenSpec change: [`containers-keep-image-run`](openspec/changes/archive/2026-11-16-containers-keep-image-run/) (checklist in its `tasks.md`). The three observations from the same crash loop were verified in M232 (tasks 3.1–3.3):
- the crash-looping instance stayed `running` with `Restarts: 0` and was restarted about every second without back-off → confirmed, M233
- its readiness probe targeted `10.92.128.130` while the instance IP was `10.92.128.140` → not a separate bug (each in-place restart gets a new CNI IP), folded into M233
- each restart replaced the container log, so `cca logs` never showed the error that caused the exit → confirmed, M234

Done when: a test with an image that ships files under `/run` passes; WordPress deploys on the testbed and passes its checks; WordPress is added to the push-run profile (`PUSH_WORKLOADS` in `test/e2e/select_deploy_checks.sh`, M231 spec "A code push starts a fast run").

### Phase 233 — Crash-Looping Containers Restart Without Back-off or Count (M233, bug)

Found in M232 (task 3.1, verified in the code 2026-11-16) from the MariaDB crash loop seen in M231. When a container exits, the agent's reconcile loop (`agent/agent.go`, the `!runtimeStatus.Running` branch) publishes the exit reason and calls `reconcileDesiredInstance` at once: the instance is restarted in place on every cycle (about every second), its state stays `running`, and it never becomes `failed`. So:
- the failure controller's crash-loop back-off (`derived/crash-loop/<service>`, `controllers/failure.go`) never starts, because it counts `failed` instances only
- `observed/instance/{id}/restarts` has readers (`cca describe`, `/api/status`) but no writer anywhere, so every instance shows 0 restarts
- each in-place restart creates a new network namespace and CNI `host-local` gives it the next IP, so probe messages and endpoints refer to an IP from an earlier attempt (seen as probe `10.92.128.130` vs instance `10.92.128.140`)

OpenSpec change: [`crash-loop-backoff`](openspec/changes/archive/2026-11-16-crash-loop-backoff/) (checklist in its `tasks.md`). Decided 2026-11-16: back-off in the agent, in place, like Kubernetes' kubelet (option 1). Keeping the IP across in-place restarts is wanted but split off to M237; M233 verifies that old IPs are released meanwhile.

### Phase 234 — A Restart Deletes the Previous Container Log (M234, bug)

Found in M232 (task 3.3, verified in the code 2026-11-16). Restarting an exited container runs `ContainerdRuntime.Start` → `Stop` → `removeContainerResources`, which removes `/var/lib/ccattler/logs/<id>/` including the log of the run that just failed. `cca logs` then shows only the new run, so the error that caused the exit is never visible (MariaDB's `/run/mysqld` error in M231 was found only by running the image by hand). Expected: the previous run's log survives a restart and can be read (as `kubectl logs --previous`).

OpenSpec change: [`keep-previous-container-log`](openspec/changes/archive/2026-11-17-keep-previous-container-log/) (checklist in its `tasks.md`).

### Phase 235 — Instance Starts Without Secrets Applied Moments Later (M235, bug)

Found by the first WordPress push run (Deploy Testbed 43906605190, M232, 2026-11-16), verified on the testbed and in the code. Both WordPress instances ran with no `/run/secrets/` at all (MariaDB had its two), connected with an empty password (`Access denied for user 'wordpress' (using password: NO)`) and answered HTTP 500 for 300 s. `cca describe service wordpress` lists all nine secrets. Sequence:
1. `lang.WriteCompiledFacts` writes an apply's facts one `Put` at a time (`lang/compiler.go:1765`; 90 facts took 16:23:36.8–16:23:38.0). The agent started the WordPress instance at 16:23:37.08 and built its runtime spec before the service's secret facts were written, so the spec had no secret mounts and no `waiting-for-secrets` step.
2. After the 16 s image pull, `startInstanceAndPublishState` stores the config hash computed from the store *at that moment* (`agent/agent.go:1004`), which by then includes the secrets, not from the spec the container was started with.
3. `detectConfigChange` compares that hash with the store, finds them equal, and never restarts the instance. It stays without secrets until something else changes.
An earlier hand run passed only because of timing. Any service whose secrets (or config) land after its instance is placed is affected.

OpenSpec change: [`config-hash-before-start`](openspec/changes/archive/2026-11-16-config-hash-before-start/) (checklist in its `tasks.md`). Agent-side fix: the hash is taken before the container is built (as Flow 16 says), and a start with no config inputs stores a hash too. Atomic apply (one etcd transaction) is out of scope: it would not cover later grants or second applies, and etcd caps a transaction at 128 operations by default.

### Phase 236 — Connection Changes Do Not Reach Running Instances (M236, bug)

Found in the M235 security audit (2026-11-16), verified in the code: `computeServiceConfigHash` (`agent/agent.go`) hashes env vars, config files and secret grant facts (`desired/service/{svc}/secret/*`) only. Connection facts (`desired/service/{svc}/connection/*`, `desired/connection/{name}`) and the image pull secret are not hashed, although the agent builds connection files and passwords from them (`collectConnectionSecretNames`, `addConnectionFileMounts`). So:
- a connection added or retargeted to a secret the service already has granted (same mount path, no new grant fact) leaves the running container with a missing or stale connection file and password
- a connection reference that lands after the agent's scan (an apply still writing, M235's race) starts the container without its connection file, and nothing restarts it
Flow 16 says "secrets — any change triggers restart"; in fact a new secret *value* (`cca secret set`) never restarts an instance either.

OpenSpec change: [`connection-and-secret-value-reload`](openspec/changes/archive/2026-11-17-connection-and-secret-value-reload/). Decided 2026-11-17: a changed secret value restarts its consumers (option 1), through a server-side value generation, never a digest; progressive replacement for all config changes split off to M239 (option A).

### Phase 238 — Instant Exit Bypasses the Crash-Loop Back-off (M238, bug)

Found in the M233 code review (2026-11-16), verified in the code. `startInstanceAndPublishState` (`agent/agent.go`) calls `observeInstanceState` right after `runtime.Start`; a container that has already exited with a non-zero code by then (missing binary, bad entrypoint, `exit 1` within milliseconds) is published as `failed`. The failure controller then replaces the instance (new instance ID, new placement, fresh secret delivery) with its own per-service back-off, instead of the agent restarting it in place under Flow 33 (M233). Effects: a fast-failing image churns through instance IDs, `observed/instance/{id}/restarts` never grows, and the user sees `failed` and replacements instead of `crash-loop-backoff`. The M233 testbed run (MariaDB, exits about 1 s after start) did not hit it. A `runtime.Start` error (the container could not be created at all) is a different case and may rightly stay `failed`.

OpenSpec change: [`instant-exit-backoff`](openspec/changes/archive/2026-11-17-instant-exit-backoff/). Covers both instant cases — an exit before the agent's first look, and a workload process that cannot start (containerd `start task` failure: bad entrypoint, missing binary) — while infrastructure start failures (image, network, create) stay `failed` and replaced.

### Phase 239 — Config Changes Roll Out Progressively (M239)

Split from M236 (user decision 2026-11-17, option A). Today every config change (env vars, config files, secret grants; with M236 also connections and secret values) restarts instances through the agent-local hash check (Flow 16, M235): each agent restarts its instances as soon as it sees the change, so **all replicas of a service restart at once**, with no availability guard. Only image changes go through the rollout controller (`derived/service/{svc}/rollout/*`, `maxUnavailable`). Wanted (user's requirements for secret rotation, M236 discussion): a config revision per service (like Kubernetes' pod template hash) that the rollout controller rolls out progressively within `maxUnavailable`; a failed replacement is not reported as converged; single-instance services restart (documented downtime). The hash calculation stays separate from the rollout mechanism. To be proposed as an OpenSpec change when work starts; needs a design with failure analysis (agent and controller disagree on the revision, rollout stuck, rollback).

Added 2026-11-23 (M243 testbed run, finding F2, verified in the agent log): **resources** belong here too.
- **Resource changes restart everything at once:** a changed CPU or memory request or limit makes every agent restart its running instances immediately (`resource change detected … live resize unsupported, stopping instance for restart`), outside the rollout's pacing.
- **Rollback restores only the image:** a rollback brings back the image alone, so the new resources stay. Seen: `m243roll` rolled back from a `memory 64Gi` config kept `64Gi`, and its old instance then ran with that limit and counted 64 GiB against its node.
- **Wanted:** like Kubernetes' pod template, every runtime-relevant field of a service (image, resources, env, config files, secrets) rolls out progressively, and a rollback restores all of them as one revision.

### Phase 241 — Rollout Correctness (M241, bug)

Split from M238 (user decision 2026-11-17) after its rework review found that counting crash-looping instances in the rollout controller (M238 D5, reverted there) needs its own design. Since M233/M238 broken instances no longer become `failed`, so auto-rollback (controllers/rollout.go, counts `failed` new-image instances, threshold 3) does not trigger for a crash-looping new image: the rollout stalls safely without rolling back. Problems to solve together, verified in the code:
- B1 (high, found in the D5 attempt): `observed/instance/{id}/restarts` only grows (written by the agent, deleted by instance-gc), stateful ordinals are recreated with the same ID without clearing it, and an old instance restarting in place takes the new image with its old count — a restart count must be per image or per rollout before it can drive a rollback
- B2: `node_failure` makes the effective state `failed`; a node loss must not count as an application failure for rollback
- B3: crash-looping or failed old instances should be stopped first without spending `max_unavailable` (like Kubernetes' `cleanupUnhealthyReplicas`), so a fixing rollout is not slowed by them
- P1 (pre-existing): `derived/service/{svc}/rollout/previous_image` is never deleted, so a later rollout's rollback reverts to an image two versions back; state `rollback` never moves to `complete`
- the rollback threshold for small services (a one-at-a-time rollout has one new instance; the absolute 3 never triggers)
- old instances to stop are picked in map order (not deterministic)

OpenSpec change: [`rollout-correctness`](openspec/changes/archive/2026-11-18-rollout-correctness/) (archived; spec [service-rollout](openspec/specs/service-rollout/spec.md)). Decided 2026-11-18 (all recommendations): instances keep the image they were created with (B5, found while proposing), restart count cleared on create, ECS-style rollback threshold over restarts + failed, node loss not a failure, unhealthy old instances first, state machine with `target_image`, `complete`/`rolled-back` cleanup.

### Phase 243 — Scheduler Ignores Resource Requests (M243, bug)

Found in the M241 testbed check (task 4.1, 2026-11-18), verified in the code, pre-existing. The compiler stores resource requests as written (`desired/service/{svc}/resources/cpu` = `500m`, `memory` = `64Gi`, lang/compiler.go `compileServiceResourceFacts`), but the scheduler reads them with `strconv.ParseInt` and drops the error (`extractServiceResourcesFromFacts`, scheduler/scheduler.go), so every value with a unit becomes 0 and a bare `cpu 8` becomes 8 millicores. On the deploy testbed a service with `memory 64Gi` was placed on a 3 GiB node and `cca describe node` still showed all CPU and memory available. Effects:
- the capacity filter in `buildNodeHeap` never refuses a node, so instances overcommit nodes
- `insufficient_capacity` unplaced demand is never written, so the cluster-scale controller never asks for a node and the rollout reason / M241 deadline rollback never name a capacity stall
- other readers (controllers/intent.go, autoscale) keep the raw strings, so units are interpreted differently across components
Wanted: one quantity parser (CPU in millicores, memory in bytes or MiB — whatever node capacity uses) shared by compiler validation, scheduler and controllers; a value that cannot be parsed is refused at apply, never read as 0; tests with unit-suffixed values. M241's capacity case (task 4.1) is checked after this fix.

OpenSpec change: [`resource-request-units`](openspec/changes/archive/2026-11-23-resource-request-units/) (archived; spec [resource-requests](openspec/specs/resource-requests/spec.md)). Proposed 2026-11-19 and revised after three code reviews: bare numbers follow Kubernetes (BREAKING), stored unreadable values block new work with `invalid_resource_request`, effective requests follow the vertical autoscaler, and per-node allocation display is a follow-up.

### Phase 246 — A Stop Request Frees Node Resources Before the Container Is Gone (M246, bug)

Accepted trade-off of M241 (task 2h, decided 2026-11-18). The scheduler stops counting an instance's CPU and memory once `observed/instance/{id}/state` is `stopped`, which the rollout controller, `cca stop` and `cca restart` write while the container still runs; the agent then runs pre_stop (≤ 30 s), SIGTERM, the uncapped `termination_grace_period`, SIGKILL. Meanwhile other instances can be placed on the node, so its real usage exceeds its requests (memory limits equal requests, so the host can OOM). Wanted, as Kubernetes, ECS and Nomad do: keep the allocation until the agent observes the container gone (a new agent-written fact, written only after a successful stop on both cleanup paths); a stop that never completes shows as `insufficient_capacity` and the rollout deadline instead of silent overcommit; mixed-version clusters fall back to today's behaviour for agents that never write the fact, so rollouts do not stall; a cap on `termination_grace_period`. Must not bring back the M241 2e.2 deadlock (release depends on the agent's stop, not on instance GC). Depends on M243 (requests with units are 0 until then). Also: the rollout controller and `cca stop`/`restart` write `observed/instance/{id}/state=stopped` themselves, mixing desired and observed state (architectural rule 2); M241 2i made the agent's write a CAS, but the stop request should become a desired/derived fact the agent observes and answers. To be proposed as an OpenSpec change.

### Phase 248 — A Host Set Up With `cca init` Never Delivers Secrets (M248, bug)

Found testing the install docs (2026-11-19) on 192.168.100.99. After `cca init` + `setup.sh`, the agent logs `secret delivery not configured (needs node certificate and --api-server); instances that need secrets will wait`. The agent unit generated by `buildSetupScript` (cmd/cca/command_init.go) passes certificates but no `--api-server`; the Ansible worker template (`deploy/ansible/roles/worker/templates/cca-agent.service.j2`) does pass it, so the deploy testbed never saw this. Wanted: the generated agent unit passes `--api-server <advertise-address>:9770`; a test on the generated script; a deploy or e2e check that a service with a secret starts on a `cca init` host. To be proposed as an OpenSpec change.

OpenSpec change: [`init-agent-api-server`](openspec/changes/archive/2026-11-23-init-agent-api-server/) (archived; spec [host-setup](openspec/specs/host-setup/spec.md)). Proposed 2026-11-20: the generated agent unit passes `--api-server <advertise-address>:9770`, the port taken from the server's constant. The end-to-end check is by hand on a fresh host, because no testbed runs the `setup.sh` agent unit: Ansible overwrites it on the deploy control-plane VM, and the bare-metal node-1 runs no agent.

### Phase 254 — Declared Limits Are Never Applied (M254, bug)

Found in the M243 code review (2026-11-23), verified in the code by the main session and Codex. The compiler validates and stores `cpu_limit` and `memory_limit` (`lang/compiler.go`, `KeyDesiredServiceResourcesCPULimit` / `MemoryLimit`), but nothing else reads them: the agent's `lookupServiceResourcesFromStore` (`agent/telemetry.go`) reads only the request keys and uses the request as the container's CPU and memory limit. A declared limit therefore only changes the QoS class (eviction order). Related: a service with requests and no limits is classed `Guaranteed` (pinned in M243's spec), while Kubernetes would class it Burstable.

Wanted: the agent applies a declared limit as the container limit and the request where no limit is declared (Kubernetes precedence), effective-first like the request; a request above its limit refused at apply; the QoS rule revisited once limits are applied. To be proposed as an OpenSpec change.

### Phase 260 — `cca server` Never Runs Cluster Autoscaling (M260, bug)

Found in the M243 testbed run (2026-11-23), verified in the code. `NewClusterAutoscaleController` is created only on the simulation and run paths (`cmd/cca/command_run.go`, `cmd/cca/command_apply.go`). `cca server` never adds it, even with `--cloud-provider`, which adds only the node-lifecycle, load-balancer and route controllers (`command_server.go`). So on a real server an `insufficient_capacity` shortage never becomes a capacity request, and no node is ever asked for. M243's spec scenario "Capacity shortage reaches cluster scaling" holds only in the controller test.

Wanted: `cca server` runs the cluster-autoscale controller when an infrastructure provider is configured, and says clearly when none is, so capacity requests are not silently dropped. A test covers the server's controller list. Design question: which infrastructure provider backs it on bare metal (none, a webhook, or a manual-approval request). To be proposed as an OpenSpec change.

Overlap found 2026-11-23 (external review): M208 (Cloud-Backed Cluster Autoscaling) already plans the bridge from the AWS/GCP adapters to the autoscaler's provider interface and its server-side wiring. Propose M260 and M208 together, or make M260 the server wiring that M208 builds on; M262 must land first in either case.

### Phase 262 — Unplaced-Demand Facts Outlive Their Instance (M262, bug)

Found in the M243 review of 4d42565 (2026-11-23), verified in the code and on the deploy cluster. `cleanupStaleUnplacedFacts` (`scheduler/scheduler.go`) deletes `derived/scheduler/unplaced/{id}/*` only when the instance gets a placement; nothing else deletes them (instance GC included). An unplaced instance that is stopped, scaled away or removed leaves its reason and requirements behind for good. Seen: `cca scale m243big 0` stopped both unplaced instances, and no delete followed. The cluster-scale controller (`controllers/clusterscale.go`) counts these facts as demand without checking that the instance still exists, so once M260 runs it on `cca server`, they become phantom capacity requests.

Wanted: the scheduler deletes the unplaced facts of every instance that is not in this cycle's unplaced set (placed, stopped, removed), and the cluster-scale controller ignores facts for instances that no longer exist. Tests: a stopped and a removed unplaced instance each lose their facts in one cycle. Must land before or with M260.

OpenSpec change: [`unplaced-facts-cleanup`](openspec/changes/archive/2026-11-23-unplaced-facts-cleanup/) (archived; spec [resource-requests](openspec/specs/resource-requests/spec.md)). Proposed 2026-11-23: the scheduler deletes the facts of every instance outside its waiting set (D1), cluster scaling checks the instance still waits (D2), no migration (D3).

### Phase 267 — Rebalancing Moves Instances Onto Nodes They Don't Fit (M267, bug)

Found in the M262 closing full run 45211387656 (2026-11-23, failed), verified in the code and live on the deploy cluster. `selectRebalanceTarget` (`scheduler/scheduler.go`) picks the target by instance count only and never checks that the instance's CPU and memory requests fit the target, although `aliveCandidates` carries each node's remaining capacity. On the deploy cluster (ctrl 9–10 instances, worker-2 3–4 instances with memory allocation at 99–101%), whoami looped every ~6 s: created → placed on ctrl (placement checks resources) → running → rebalanced to worker-2 (count only) → stopped → replacement placed on ctrl. worker-2 started about 40 whoami instances between 16:04 and 16:08, and the loop was still running after the run ended. The run failed because one whoami replacement was still pending at the final check. Pre-existing; reachable since M243, which made requests count (before, every request was 0, so placement and rebalancing agreed). M262 does not touch rebalancing.

Wanted: a rebalance target must fit the instance's requests with the same check placement uses (Kubernetes' descheduler evicts only pods that fit another node, `NodeFit`), and a node over its allocation never receives a move; a test with a count-imbalanced but memory-full target proves no move; a deploy check counts whoami instance IDs over the run (churn shows up even when the final state is fine). Also find out who stops the moved instance on the target, and whether count-based rebalancing should weigh resources at all. Blocks reliable closing runs.

Found while proposing (live, 2026-11-23): who stops the moved instance is the **source** agent. `cleanupUndesiredInstance` (`agent/agent.go`) writes `observed/instance/{id}/state = stopped` for a container whose instance moved to another node (same ID), and since M241 `stopped` is final, so the target agent cannot publish `running` and the instance controller replaces it. Every rebalance move so far was a stop plus a new instance.

OpenSpec change: [`rebalance-respects-fit`](openspec/changes/archive/2026-11-24-rebalance-respects-fit/) (archived; spec [instance-rebalancing](openspec/specs/instance-rebalancing/spec.md)). Released in v1.97.0-beta, together with M275. Proposed 2026-11-23: a rebalance target must fit the requests (one fit helper shared with placement) and carry no memory-pressure marker (D1); the source agent does not mark a moved instance stopped (D2); the deploy run fails on whoami instance churn (D3).

Decisions 2026-11-23 (user, after review round 1 and three external reviews): moves stay in place under the same ID with a documented short gap and safeguards (option A; zero-gap moves → M273). **M267 closes on two consecutive full Deploy Testbed runs**, both passing with the whoami-churn check at zero unexplained instance IDs (stricter than M231's one run, for this milestone only).

### Phase 275 — Fact Key Constructors Split by Subject (M275, refactor)

Requested 2026-11-24 (user: "refactor keys.go"; option A, a pure move, chosen over option B, shared helpers that rewrite every constructor). `types/keys.go` holds all 336 key constructors in 2,634 lines (one of the five large files in the M259 measurement). They move unchanged into one file per subject (`keys_service.go`, `keys_instance.go`, `keys_node.go`, …). `keys.go` keeps the layer prefixes, the shared scan prefixes and a file map. No name, signature or key path changes. The move is checked by a line-multiset diff against the base commit. Starts after M267 rework 3f is committed. Approved by the user 2026-11-24 ("go for m275"); implemented in its own worktree while M267 3g is in progress in the main tree.

OpenSpec change: [`split-type-keys`](openspec/changes/archive/2026-11-24-split-type-keys/) (archived; no spec, pure move). Released with M267 in v1.97.0-beta.

### Phase 279 — RHEL-Family Install Works (M279, bug)

Found 2026-11-24 by following `website/installation.md` on a fresh Rocky Linux 9.8 VM (SELinux enforcing, firewalld on). The cluster worked only after six workarounds; four of the problems are bugs in shipped code:
- install.sh leaves `cca` with an SELinux label systemd cannot execute;
- setup.sh needs a distribution etcd unit, and suggests a `dnf install etcd` that does not exist;
- setup.sh never opens 2379/tcp;
- the agent finds CNI plugins only in `/opt/cni/bin`.

User decisions 2026-11-24: one milestone for the code fixes and the RHEL-family guide (option a); containerd from Docker's repository.

Scope correction during apply (user decision 2026-11-24, option a): the install.sh fixes go into the published root `install.sh` (its `sudo mv` keeps the temp label), not `scripts/install.sh`. Its prerequisite check also accepts the distribution CNI directories, and its guide link follows the renamed "Prepare a fresh host" section.

Approved by the user 2026-11-24 ("go implement it"); implemented on branch `m279-rhel-family-install` so M267's release is cut without it. OpenSpec change: [`rhel-family-install`](openspec/changes/archive/2026-11-25-rhel-family-install/) (archived; specs [binary-install](openspec/specs/binary-install/spec.md) and [host-setup](openspec/specs/host-setup/spec.md)). Released in v1.98.0-beta. Proven by the guide followed literally on the reverted Rocky VM and on the Debian docs host.

### Phase 280 — Every Cluster-CA Certificate Is an etcd Root Client (M280, security bug)

Found in the M279 security audit (2026-11-24), verified in the code. Priority (user, 2026-11-24): before M278. Design decision (user, 2026-11-25): option A, separate CAs per purpose as Kubernetes does (gate/serving CA never trusted for client auth, etcd CA for etcd clients only, cluster CA for node and server identities); also covers the mTLS CommonName mapping found 2026-11-25 (security/authn_mtls.go maps any cluster-CA client cert to node:<CN>, and the server principal node:<server CN> is cluster-admin).
- **What happens:** etcd trusts the cluster CA (`ETCD_TRUSTED_CA_FILE=/etc/ccattler/pki/ca.pem`) with client-certificate auth and no etcd RBAC, so any leaf certificate the CA issues with the ClientAuth usage is a full-rights etcd client.
- **The gate-certificate path:** `RouteTLSController` asks for gate certificates with `CommonName` set to the route's hostname (`controllers/route_tls.go:162`), and `CertificateAuthority.IssueCertificate` gives every such certificate ServerAuth **and** ClientAuth (`security/ca.go:211`). The private keys are delivered to the gate-proxy nodes, so whoever holds a gate key can read and write the whole fact store, secrets included, when they can reach 2379/tcp.
- **To investigate first:** whether anything else, such as the API server or agent endpoints, accepts a cluster-CA client certificate by its CommonName. A route hostname is chosen by a `workload.create` user; M171 closed the same kind of hole for join tokens.

OpenSpec change: [`separate-cluster-cas`](openspec/changes/archive/2026-11-26-separate-cluster-cas/) (checklist in its `tasks.md`). Approved by the user 2026-11-25 ("do 2": go, full review rigor). Earlier wanted (to be designed): gate and other serving certificates without ClientAuth; etcd clients limited to a dedicated client CA or to known identities (etcd RBAC or a separate CA, compare Kubernetes, whose etcd trusts only its own etcd CA); a test that a gate certificate is refused by etcd and by the API. M279 limits who can reach 2379/tcp; that narrows the exposure but does not fix this. To be proposed as an OpenSpec change.

### Phase 282 — The Debug Proxy Accepts an Agent Certificate of Any Usage (M282, bug, confirmed 2026-12-01)

Found in the M280 security audit (SA-L5, PLAUSIBLE, pre-existing):
- **The bug:** `api/node_debug_proxy.go:184` verifies the agent debug server's certificate with ExtKeyUsageAny. On
  clusters from before M280, a gate certificate whose host equals a node ID could pass as that agent's debug server
  for anyone with a network position between the server and the agent.
- **First:** reproduce it.
- **Then:** require a usage or identity that only agent debug servers have. Note that joined node certificates are
  ClientAuth only today.

**Confirmed on 2026-12-01** (user: "yes, confirm it"):
- **The code:** `verifyNodeCertificate` (api/node_debug_proxy.go:172-192) checks only the chain to the trusted roots
  and `CN == node ID`, with `ExtKeyUsageAny`. The roots are the server's mTLS roots
  (`buildMTLSClientTLSConfig`, cmd/cca/command_server.go:655): the cluster identity CA, or the single CA on the old
  layout.
- **Reproduced at unit level,** with a scratchpad test run through `go test -overlay`, never committed. Node
  `app.example.com`; certificates for that name signed by one CA:
  - node identity (ClientAuth): accepted, which is correct;
  - gate certificate, ServerAuth only (old-layout gates today): **accepted**;
  - gate certificate, ServerAuth + ClientAuth (before M280): **accepted**;
  - gate certificate from the separate gate CA (the layout since M280): refused.
- **Who is exposed:** clusters still on the single-CA layout (set up before M280 and never re-initialized), where
  `resolveGateCertificateIssuer` still signs gate certificates with the cluster CA (PKI_GRAPH.md §1). Node IDs and
  gate hosts are both lowercase DNS names (types/validate.go:41), so a node named `app.example.com` and a gate
  for `app.example.com` collide.
- **The attack needs no network position, which corrects the text above.** The proxy dials the address from
  `observed/node/{id}/debug_address`. Until M181, any node's etcd client certificate can rewrite that fact
  (PKI_GRAPH.md §3). So a compromised gate node, which holds the gate key, can point another node's debug address
  at itself and present the gate certificate. The API server would then proxy that node's `cca exec` and
  `cca logs` sessions to the attacker (Authorization headers are stripped).
- **On the new layout:** only node identities and the API server identity (CN `ccattler-server`) chain to the
  cluster identity CA. A node named `ccattler-server` would match the server's own certificate, but only the
  server holds its key.
- **Fix options for the proposal:**
  - **(A)** Require ClientAuth and refuse a leaf that carries ServerAuth without ClientAuth. Cheap, and it closes
    today's gate certificates. Pre-M280 gate certificates (both usages) pass until they expire (at most 90 days,
    M280's accepted residual), and so does the old layout's control-plane `node.pem` (both usages).
  - **(B)** A dedicated agent debug serving certificate with its own usage or identity, as Kubernetes does with
    separate kubelet serving and client certificates (`--kubelet-certificate-authority`).
  - Reserving node IDs that equal gate hosts or `ccattler-server` is a further option.

**Proposal (2026-12-01):** [openspec/changes/archive/2026-12-01-debug-proxy-requires-node-identity/](openspec/changes/archive/2026-12-01-debug-proxy-requires-node-identity/),
fix option (A). `ccattler-server` is already a reserved node ID (security/enrollment.go:45). A trial EGM review of
the proposal ran (user decision 2026-12-01). Its findings were checked in the code, and the real ones were applied
(recorded in the change's tasks.md). **User go 2026-12-01**; the lead-developer applies it.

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

OpenSpec change: [`persistent-token-signing-key`](openspec/changes/archive/2026-11-30-persistent-token-signing-key/) (checklist in its `tasks.md`). Approved by the user 2026-11-26 ("go"), including the four additions: cluster-wide issuer URL, keyring operations carry the key, `keyring/token-signing/` placement, `--max-user-token-ttl` 24 h.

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

OpenSpec change: [`setup-prints-firewall-commands`](openspec/changes/archive/2026-12-01-setup-prints-firewall-commands/) (approved by
the user 2026-11-30; implementing).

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

OpenSpec change: [`t19-tls-alert-refusal`](openspec/changes/archive/2026-11-30-t19-tls-alert-refusal/). Approved by the user 2026-11-30 ("go").

### Phase 292 — Push E2E Runs Show Green Without Testing (M292, testbed)

Found on 2026-12-01. Milestone by user decision ("create milestone", focus on E2E and deployment).
- **Seen:**
  - e2e.yml's first step on y510p, "Skip next to the HA VM set", ends a push run while the HA VM set is up. The
    cluster test step is skipped, and the run still reports success, in 12–46 seconds.
  - Every push run from 2026-11-30 to f4f3093 (9 runs) did that. The last E2E that ran the cluster test was
    42893527947 (1c5e42e, 2026-11-10).
  - The HA set stays up by the user's choice; it is run by hand when needed.
- **Why it matters:** a green E2E check reads as evidence, and these weren't.
- **Wanted (decided in the proposal):** E2E really runs on push, or a run that skipped the cluster test never
  shows as success, and the job summary says whether the cluster test ran.

**Proposal (2026-12-02):** [openspec/changes/archive/2026-12-02-e2e-push-runs-always-test/](openspec/changes/archive/2026-12-02-e2e-push-runs-always-test/).
User decision 2026-12-02 ("remove HA!"): the skip goes, and every E2E run runs the cluster test. **User go
2026-12-02**; the lead-developer applied it.
- **Released as v1.105.0-beta (2026-12-02).**
  - Closing run: 46871984163 (full).
  - Push E2E 46857414173 ran the cluster test. It failed red on a testbed fault, the host's DHCP address, which
    the user fixed.
  - Review: 2 rounds; the record is in the archived tasks.md.

### Phase 291 — The Ansible Roles Open etcd and Other Ports in the Host Firewall (M291, bug)

Found on 2026-12-01 by a trial EGM review (Google's elephant-goldfish-model plugin, run blind on the M286 proposal
ee43708); verified in the code and still on master. Milestone by user decision ("can't you fix ansible firewall").
- **Seen, verified in the code:**
  - `deploy/ansible/roles/common/tasks/main.yml:106-119` runs on every host (site.yml:10-13, `hosts: all`). When
    `ufw.service` is running, it opens 4789/udp, 9770/tcp, **2379/tcp** and the gate HTTP and HTTPS ports to any
    source.
  - Nothing opens 15353/udp or 53 from the cluster CIDR, so the Ansible path on a ufw host has the DNS gap that M286
    fixed in setup.sh's printed commands.
  - `:121-124` sets the iptables FORWARD policy to ACCEPT on every host, whatever firewall runs, so the host forwards
    traffic from any source.
- **Why it is a bug:**
  - It contradicts the user decision that CCattler manages no host firewall (2026-11-26,
    design/graphs/PKI_GRAPH.md:45).
  - It opens the etcd client port wider than M279 ever allowed setup.sh.
  - The M286 proposal and the archived change say the roles don't touch the firewall. That check looked for
    `firewall-cmd` and `ufw` commands and missed the Ansible `ufw` module.
- **History:** both tasks were added on 2026-10-20 for the bare-metal cluster (a38f416 "Fix bare-metal cross-node
  networking", 081f992).

**Proposal (2026-12-02):** [openspec/changes/archive/2026-12-02-ansible-leaves-host-firewall-alone/](openspec/changes/archive/2026-12-02-ansible-leaves-host-firewall-alone/).
User decision 2026-12-02 ("do a"): the roles stop changing the firewall, like setup.sh. **User go 2026-12-02**;
the lead-developer applied it.
- **Released as v1.106.0-beta (2026-12-02).**
  - Closing run: 46932733808 (full).
  - Push E2E 46914753908 (attempt 2) deployed through the changed roles and passed. Attempt 1 failed on a testbed
    fault: br1's reactivation on y510p detached the running VMs' ports.
  - Review: 2 rounds; the record is in the archived tasks.md. The ha-controlplane role's setup.sh output gap is
    filed under M180.

### Phase 278 — A Moved Instance Keeps the Source's IP When Its Own IP Is Unknown (M278, bug)

Found in the M267 round-9 review (2026-11-24), verified in the code (`agent/agent.go` `instanceIdentityChanges`). A state publish writes `observed/instance/{id}/ip` only when the IP resolved: `resolvePublishedContainerIP` returns `""` when the network provider fails to allocate, or when the runtime gives no or an invalid IP. Nothing deletes the old value. After a move, the target can then publish `running` with node = target while `ip` still holds the source's IP, so endpoints and the data plane send traffic to the source's address. That breaks the M267 rule "state, node and IP never split" (D4, Flow 35).

**Proposal (2026-12-02):** [openspec/changes/archive/2026-12-02-publish-clears-stale-instance-ip/](openspec/changes/archive/2026-12-02-publish-clears-stale-instance-ip/).
**User go 2026-12-02**; the lead-developer applied it. Narrowed by user decisions during review: only the publish
after a start (and its retries) clears an unresolved IP; adopted containers keep theirs (containerd adopts them
after an agent restart with no IP).
- **Released as v1.107.0-beta (2026-12-02).**
  - Closing run: 46952723215 (full). Push E2E: 46951182215.
  - Review: 2 rounds, each with one HIGH, both fixed; the record is in the archived tasks.md. Accepted gap: a target
    agent that crashes between the start and its first publish. Recovering the IP on adoption would be its own
    milestone.

### Phase 230 — Hierarchical Service Names Overwrite Other Services (M230, bug)

Found by the M217 security audit (2026-11-16), verified: service facts live at `desired/service/{name}/{field}` and a hierarchical name may contain `/`, so the declaration marker of `web/image` (`desired/service/web/image = ""`) is the same key as service `web`'s image. Probe: compiling `service web { image good:1 }` and `service web/image { image evil:1 }` emits `desired/service/web/image` twice, `"good:1"` then `""`; apply writes in order, so `web`'s image is left empty. The same holds for any field name (`web/instances`, `web/scale/horizontal/max`, `web/secret/…`). Any `workload.create` holder can damage a service that shares the prefix. M217 made its count check immune (it reads every value of a key), but the facts are still overwritten. Related: `/api/scale` refuses hierarchical names (`ValidateResourceName`), and the intent resolver ignores counts of hierarchical services (`collectIntValuesBySuffix` splits at the first `/`).

Moved here from M175 (2026-12-01), the same root: nested services got no VIP and no service DNS
(`extractServiceExposedPorts` read the name as the first path segment only), and service DNS keys shared
`network/dns/` with the `hostname/` and `instance/` records of other controllers.

**Proposal (2026-11-16, restarted on master 2026-12-02):** [openspec/changes/archive/2026-12-07-hierarchical-service-names/](openspec/changes/archive/2026-12-07-hierarchical-service-names/).
**User go 2026-12-02**; the lead-developer applied it. **Revised 2026-12-07 (user decision): flat names and explicit
ownership.** Nested names' container names hold `/`, so service names became one DNS label (`/` refused on every
write path and in network allow/deny), and a service's tenant comes only from `owner` (omitted = platform scope).
Nested VIP/DNS, nested hostnames and reserved segments were dropped; the key splitter, the reader migration, the
three old defect fixes and the startup report stayed. `network/dns/{service}` was removed (nothing read it).
- **Released as v1.108.0-beta (2026-12-07).**
  - Closing run: 47903886212 (full, on 3d6e022, replay 37/0/0). Push E2E: 47904590231. By-hand check on the deploy
    cluster: 20/20.
  - Review: 2 rounds (round 1: 2 HIGH and its MEDIUMs, all fixed; round 2: 1 MEDIUM, fixed), plus one pass on the audit
    follow loop fix (user decision A: owner lookups for visibility read the raw store; the loop wrote 785 audit
    entries in 7 s on the deploy cluster). The record is in the archived tasks.md, including the 15 LOWs.
  - Follow-ups: M296 (next in the queue), the M206 prune item, M295, M297.

### Phase 296 — Team Readers See Every Service's Non-Desired Facts (M296, bug)

Found on 2026-12-07 while revising M230; verified in the code.
- **Seen:** for a reader with `workload.read` at `team/{tenant}`, `/api/state` and `/api/watch` filter facts with
  `tenant.IsFactVisibleToTeams`, which checks only `desired/service/` keys and returns true for every other key
  (tenant/scoped_query.go:99). The readable roots include effective, observed, endpoint, intent, network and derived
  (api/state_access.go:19). So a payments reader gets other tenants' and platform services' effective counts,
  observed instance facts, endpoints, VIPs and derived facts.
- **Wanted (decided in the proposal):** every fact family a team reader can get follows the service's owner, through
  M230's ownership resolver (D11); instance-keyed facts (`observed/instance/{id}/…`) need an instance → service →
  owner mapping; failing tests first; design/multi-tenancy.md's "Tenant sees Own" holds for every family.

User decision 2026-12-07 ("M296 separate"): its own milestone, not part of M230.

**Scope (user decision 2026-12-08, option A):** deny by default on `/api/state`, `/api/watch` and `/api/status`.
A team reader gets a fact only when it belongs to a service its tenant owns, either service-keyed or through
the instance's service, and never through a job instance. Everything else is hidden from team readers: nodes and
their images, events, routes, volumes, jobs, tenants, cloud, scheduler, subnets and DNS. Status keeps aggregate
node health. `cca images` shows a team reader nothing, by intent.

Change: [`team-visibility-follows-owner`](openspec/changes/archive/2026-12-09-team-visibility-follows-owner/), with
the checklist in its `tasks.md`. Proposed 2026-12-08. On the user's review the same day:
- approved: the scope, D1, D4 (on condition of a gap-free start from the snapshot revision), D5 (a forced end the
  client can see), D6 (aggregate node health only) and hidden cloud load-balancer facts;
- amended: D2, now a same-revision read of the instance mapping and job marker instead of read order;
- confirmed by the user the same day: D3, and the new D7 (`/api/gc` deletes each instance in one transaction, fenced
  on the scanned revisions), preferred over a classification fact with a backfill. Approved for implementation.
- **Released as v1.109.0-beta (2026-12-09).**
  - Closing run: 48317212593 (full, on 92ef56e, replay 44/0/0, with the new case `team-reader-sees-only-owned-facts`).
    Push E2E: 48293242714. By-hand check on the deploy cluster: no leak in state, watch or status, the forced-end
    close frame, and one etcd watcher per team stream, released at its end (task 8.3).
  - Review: 2 rounds plus two user-approved narrow passes.
    - Round 1: four MEDIUMs (instance ID reuse, the write budget, the marker guard's blind spots, three definitions of
      an instance's keys), all fixed.
    - Round 2: correctness and security clean; two pattern MEDIUMs (the stream cache grew for the stream's life,
      job-marker parsing in four places), fixed by D13-D15.
    - The narrow pass on that fix found the drop order (M1), fixed; the re-review approved.
    - The record is in the archived tasks.md.
  - Follow-ups: M211 (two lagging-stream cases of the bare-name workload identity), M297, M298, M299.

### Phase 265 — Controllers Read Watched Prefixes at Different Revisions (M265, bug)

Found in the M262 testbed check (2026-11-23), verified in the code. `Runner.scanFactsForController` (`controllers/runner.go`) scans each prefix of a controller's `Watch()` with its own `ScanWithRevision` call, so one reconcile can combine store revisions. Seen: instance GC deleted a stopped instance and its `controller_stopped` marker atomically (rev 4528), yet the scheduler then wrote unplaced facts for it (rev 4532): its cycle read `observed/instance/` before 4528 (instance pending) and `derived/instance/` after (no marker), a state that never existed. No guard rejected the commit: the runner guards only scanned keys inside the controller's own write domain (`appendInputKeyGuards`), and excludes read-only prefixes such as `observed/instance/` by design, to avoid contention with the agents. M262's cleanup removed the stray facts one cycle later, but the same mix can make any controller act on a state that never existed (for example place an instance being removed).

Wanted: all prefixes of one reconcile are read at the same revision (scan the first prefix, then the others with etcd `WithRev` at that revision, as Kubernetes' list-at-resourceVersion does; the memory store gets the same option), and a test with a concurrent writer between two prefix scans proves it. Check the compaction case (a revision compacted between scans → rescan).

Change: [`controllers-read-one-revision`](openspec/changes/archive/2026-12-09-controllers-read-one-revision/), with
the checklist in its `tasks.md`. Proposed 2026-12-09 (bug bundle 1). Its D1 replaces the `WithRev` mechanism above with
one read-only transaction over all watched prefixes (one revision, one round trip, no compaction case). Approved by
the user 2026-12-09, with conditions: the transaction header's revision, all-or-nothing reads with no per-prefix
fall-back, an atomic two-prefix writer test, and the response size measured at scale (design D1, D6). The same item
is listed in Phase 180 (HA Correctness), where it is ticked. Guarantee C1 of the consistency contract (M269).
- **Released as v1.110.0-beta (2026-12-09).**
  - `StateStore.ScanPrefixesAtOneRevision`: one read-only etcd transaction, or one memory-store read lock, per
    reconcile. New spec `reconciliation-consistency` (2 requirements, 8 scenarios).
  - Closing run: Deploy Testbed 48387688181 (full, on 8271062, replay 44/0/0). Push E2E: 48386386816 on 412fff0.
  - etcd 3.5.16 tests run locally (they need the `etcd_integration` tag, which CI doesn't use). Response size at
    1,000 nodes, 1,000 services and 10,000 instances: 14.6 MB in 389 ms, against a bound of a tenth of 2 GiB
    (design D6).
  - Review: 2 rounds.
    - Round 1: code-reviewer and Codex approved; security-audit clean; four pattern findings (P1-P4: the
      controller-limit test's hand-copied list, the size test's hand-built transaction, a duplicated test block, a
      5-line doc comment), all fixed. P1 added `serverControllers`, the one list of the server's controllers.
    - Round 2 (on the fixes): code-reviewer and Codex approved.
    - The record is in the archived tasks.md.
  - Follow-up: M180 item, snapshot reads across an etcd leader change (clientv3 retries `Get` on `Unavailable`
    but not `Txn`).

### Phase 266 — Agents Rewrite Unchanged Instance State Every Second (M266, bug)

Found in the M262 testbed check (2026-11-23), verified in the code. Every running instance's unchanged `observed/instance/{id}/state = running` is written once per agent cycle: `cca watch observed/instance/` counted 20 puts per instance in 20 s on the deploy cluster (7 instances, 7 writes/s; 1000 instances would be 1000 etcd writes/s). Each write wakes every controller watching `observed/instance/` (scheduler, rollout, endpoints, cluster scaling, instance GC and more). Cause: `publishInstanceStateUnlessStopped` (`agent/agent.go`, M241 2i.1) commits its compare-and-swap transaction even when the state is the same. The plain `EtcdStore.Put` skips unchanged values, but etcd transactions do not; the memory store's `Transaction` does skip them (`store/memory.go`), so unit tests on the memory store cannot see this class of write loop (the same blind spot M243 3g.1 worked around with an `etcdLikeStore` test wrapper).

Wanted: the agent skips the transaction when the stored state already equals the observed state (Kubernetes' kubelet status manager only patches a changed pod status); the memory store's transactions behave like etcd's for unchanged puts (a new revision and a watch event), or a shared test store does, so write loops show up in unit tests, and every existing test still passes or its write loop gets fixed; a test counts agent state writes over several cycles with nothing changing. Check other `Transaction` callers that put unchanged values.

Change: [`agent-unchanged-state-writes`](openspec/changes/archive/2026-12-10-agent-unchanged-state-writes/), with the
checklist in its `tasks.md`. Proposed 2026-11-23: the agent compares before it writes (D1), the controller runner
drops puts whose value equals the scanned one, like the Kubernetes API server's no-op update (D2), and the memory
store treats unchanged puts in transactions as etcd does (D3). M298 joined it as bug bundle 2 (user decision
2026-12-09). Revised 2026-12-10 against today's code (the agent puts state and node, M267) and approved by the user on
2026-12-10, with D4 and D5 for M298 (Phase 298). D6, the dependency security upgrade, was folded in by the user's
decision of 2026-12-10.
- **Released as v1.111.0-beta (2026-12-10), with M298 and M303.**
  - The agent leaves out an unchanged state and node (no transaction when nothing changed); the runner drops
    unchanged puts after the write-domain check, and its post-commit operations still run; the memory store gives an
    unchanged put in a transaction a new revision and a watch event, as etcd does (`etcdLikeStore` removed). New spec
    `fact-store-writes` (3 requirements, 10 scenarios).
  - D6: `golang.org/x/net` v0.64.0 (`golang.org/x/crypto` v0.60.0) and Go 1.26.12; Trivy alerts #29
    (CVE-2026-97044) and #30 (CVE-2026-97047) fixed.
  - Deploy-cluster check (task 3.2): no put under `observed/instance/` or `derived/` in 20 s with 16 running
    instances; the positive control (whoami scaled 2→3→2) saw the new instance's state put twice and its node once.
  - Closing run: Deploy Testbed 48537796957 (full, on ac34d66, replay 44/0/0). Push E2E: 48526221925 on dbcb04b,
    48529287143 on 4be880c.
  - Review: 2 rounds.
    - Round 1: code-reviewer and Codex approved (one Codex finding rejected: no `EndpointIdentityRegistrar`
      implementation exists). Patterns: P1 stale graph line numbers, P2 one shared compare helper, P3a one recording
      store, all fixed; P3b rejected by the user (the agent audit store's fault injection is its own responsibility).
    - Round 2 (patterns only, on the rework): R2-1 to R2-3, graph line numbers, fixed by the main session.
    - The record is in the archived tasks.md.
  - Known limit, to be filed as its own milestone: live delivery on both stores, and etcd's replay, owe the overflow
    marker until the next event, so an idle store can hide a drop.

### Phase 298 — Memory Store Watch Replay Drops Events Silently (M298, bug)

Found on 2026-12-08 by the M296 implementer; verified in the code.
- **Seen:** `MemoryStore.Watch` with `StartRevision` copies the history into the new channel with a non-blocking
  send and drops the rest when the buffer is full (store/memory.go:365-370), with no `EventOverflow`. The store
  contract says a consumer gets an overflow marker before any later event (store/store.go, `Watch`). M296's team
  watches replay from a snapshot revision, so a long gap on the memory store would lose events unnoticed. Production
  uses etcd; tests and the single-process modes use the memory store.
- **Wanted:** a failing store contract test first (a replay longer than the buffer); the replay then either fits or
  ends with the overflow marker, like live delivery (M230 12.2).

Bundled with M266 (user decision 2026-12-09) in its change
[`agent-unchanged-state-writes`](openspec/changes/archive/2026-12-10-agent-unchanged-state-writes/), design D4 and D5,
approved by the user on 2026-12-10: a replay that does not fit delivers only the overflow marker, at once, never part
of the replay (not the "ends with the marker" wanted above).
- **Released as v1.111.0-beta (2026-12-10), with M266 and M303.**
  - The memory store delivers a replay whole or only one `EventOverflow`, in the channel when `Watch` returns; live
    events follow the marker. The controllers' event projector resyncs and cancels the old watch; a team watch ends
    with "events may have been missed; reconnect". New spec `fact-store-watches` (2 requirements, 6 scenarios).
  - Evidence, closing run and review: Phase 266.

### Phase 303 — Release Several Milestones at Once (M303, tooling)

Found 2026-12-10 when bug bundle 2 (M266 + M298) was ready for release.
- **Seen:** `scripts/release.sh` takes exactly one milestone (`^M[0-9]+$`) and writes the changelog entry, the
  CLAUDE.md status line, the commit and the tag from that milestone's row alone. The bug bundles close two or three
  milestones per release, and the bundle rule says the changelog lists each one. The only earlier two-milestone
  release (M283 + M287) wrote M287 into M283's row text.
- **Wanted:** `scripts/release.sh M266,M298 <tag>`: one changelog entry with a bullet per milestone from its own row,
  and a status line, commit subject and tag annotation that name every milestone; every check before the first write;
  a one-milestone release unchanged; a test that runs the script on a fixture repository.

User decision 2026-12-10 ("do b"): its own change, done before bundle 2 is released. Change:
[`release-several-milestones`](openspec/changes/archive/2026-12-10-release-several-milestones/), approved by the user
on 2026-12-10.
- **Released as v1.111.0-beta (2026-12-10), with M266 and M298**: the first release of several milestones
  (`scripts/release.sh M266,M298,M303 v1.111.0-beta`).
  - `scripts/release.sh <M1>,<M2>... <tag>`; test `integration/release_script_test.go` on a fixture repository. New
    spec `release-bookkeeping` (2 requirements, 7 scenarios).
  - Checks: on a scratch clone, `M266,M298,M303` wrote one commit, one entry with three bullets, and a status line
    and tag naming all three; the reviewer found the old and new script byte-identical for all 83 one-milestone rows.
  - Closing run: Deploy Testbed 48589007245 (full, on f94f6de, replay 44/0/0). Push runs on f94f6de green (E2E
    48588965655).
  - Review: 2 rounds. Round 1: code-reviewer and Codex approved; patterns P1-P4 (test reuse and duplication) fixed,
    P5-P6 (script) rejected by the user. Round 2 (patterns only): approved. Codex then reached its usage limit.
  - Release runs (v1.111.0-beta, for M266, M298 and M303): Release 48602703994 passed (23 assets, as v1.110.0-beta);
    push runs on cc5e3ce passed (Test, CodeQL, Trivy, Pages). Install Script Test 48602703992: ShellCheck, Ubuntu
    24.04, Debian 12 and RHEL 9 passed; **macOS not executed**: twice no hosted macOS runner took the job ("not
    acquired by Runner of type hosted", 17:20Z and 17:49Z), no step ran. Not a product failure; install scripts
    unchanged.

### Phase 304 — Store Contract Suite (M304, tests)

User decisions 2026-12-10 (after v1.111.0-beta, "we need something general"):
- **The rule:** a component with replaceable implementations has one contract suite. It runs against every
  implementation production can select, not only the test stand-in.
  - The list of implementations comes from the production wiring, never from a hand-kept list or a source grep.
  - The suite checks externally observable guarantees, not only that implementations agree.
- **For the state store:** one suite on `MemoryStore` and a real etcd, run in the required `test` job.
- **Taken from M270:** the store-level real-etcd tests and the single etcd harness, plus M269's C8. M270 keeps the
  system-level tests and reuses the harness.

It went before bundle 3, as a deliberate exception to bugs first. M306–M309 do the same for the other components.
Change: [`store-contract-suite`](openspec/changes/archive/2026-12-11-store-contract-suite/), approved by the user on
2026-12-10.
- D3 (a tagged `store/etcdtest` harness package) was approved with conditions.
- D7 was revised by the user: the memory store reports that it has no leases, and the keyring reporter handles
  that. There is no memory lease implementation and no bug milestone for it.
- **Released as v1.112.0-beta (2026-12-11).**
  - **Stop point 1.7, user decision "In m304":** the suite found two bugs, both fixed in M304:
    - the memory store delivered concurrent writers' watch events out of revision order;
    - etcd returned its own error for an oversized transaction.

    The memory store also now refuses lease IDs it never granted.
  - **Pre-push decision, "Yes":** the M265 scale test runs outside `-race` in its own CI step. The compaction-resync
    case limits its writer, and M305 got the unlimited-writer case.
  - New spec `fact-store-contract` (13 requirements). `fact-store-writes` lost its memory-only requirement, and
    `secret-keyring` gained the replica-report requirement. Specs: 23 of 23 pass strict validation.
  - Closing run: Deploy Testbed 48785625897 (full, on 2ae1953, replay 44/0/0). Every daemon runs on etcd. Push runs
    on 0957730 and 2ae1953 were green (E2E 48649405480, 48785498384), and the `test` job runs the etcd tier.
  - **Review:** 2 rounds.
    - Round 1: security passed. Correctness C1 (two cases took a timeout for "closed") and patterns P-M1, P-O6 and
      P-O7 (moved cases checking less) were fixed with mutation proofs, along with P-S1–S7 and P-O2. P-O1, O3, O4, O5
      and O8 were rejected.
    - Round 2 (rework diff) approved.
    - Codex was unavailable (usage limit until 2026-12-18).
  - Flaky `TestControlPlaneRestart_NoDataLoss` (milestones.md, Runner hardening) failed in 3 local tagged runs during
    M304, and was recorded each time and not rerun.
  - **Release runs (v1.112.0-beta, tag on defe26d):** Release 48790471528 passed; it was published 2026-12-11 13:20Z
    with 23 assets, neither draft nor prerelease. Install Script Test 48790471360 passed every job: ShellCheck,
    Debian 12, Ubuntu 24.04, RHEL 9 and **macOS**. That covers the macOS install that v1.111.0-beta could not run.
    Push runs on 3f2e941 passed: Test, CodeQL, Trivy and Pages.

### Phase 305 — An Idle Store Never Reports Lost Watch Events (M305, bug)

Found 2026-12-10 in M298 ("Known limit" in the archived design of `agent-unchanged-state-writes`): live delivery on
both stores, and etcd's replay through the same forwarder, send the overflow marker only before the next event
(`deliverWatchEvent`). If the dropped event was the last one and the store then stays idle, the watcher never learns
of the drop. Controllers are covered by the runner's forced full reconcile every 30 s
(`defaultControllerResyncInterval`); a team watch (`tenant.OpenTeamFactStream`) is not.
- **Wanted:** the marker reaches the watcher within a bounded time without a further write, on both stores. Prior
  art: etcd progress notifications (`WithProgressNotify`), Kubernetes watch bookmarks.
- **Order (user decision 2026-12-10):** right after M304; its failing test is written first in M304's store
  contract suite, so it runs against both stores.
- **Also seen in M304 (user decision 2026-12-10):** etcd's watch forwarder (`store/etcd.go`, `forwardEtcdWatchEvents`)
  drops events from a catch-up burst when the 64-slot channel is full, even while the consumer reads. When the writer
  then stops, the owed marker never comes, so M304's compaction-resync case limits its writer. **Wanted here:** the
  same case (`ResyncAfterCompactionConverges`) with a writer that has no limit converges on both stores, and the two
  M305 gap entries are removed.

Change: [`idle-watch-overflow-marker`](openspec/changes/archive/2026-12-11-idle-watch-overflow-marker/), proposed
2026-12-11. **Approved by the user on 2026-12-11** with conditions, recorded in the change's design.md, including:
- the gate key syncer fix (D5);
- every production watch consumer classified by a Go AST test, with a "Watch consumers" index in CALL_GRAPH.md
  checked against it (D6).

Implemented on 2026-12-11 by the `lead-developer` subagent.
- Both stores retry an owed marker by themselves: the memory store in one loop under `eventMutex`, etcd in its
  forwarder's `select`.
- Both stores get one watch channel capacity of 256, so a 128-operation transaction fits a caught-up watch.
- The gap entries are removed.
- The consumer contract names incremental consumers (drop the stream and resync, M298) and trigger-only consumers
  (a full cycle on every marker, may keep the stream), each with tests.
- Out of scope: the API watch streams, filed as M310.

**Released as v1.113.0-beta (2026-12-11).**
- **User decisions during the work:**
  - At the section 1 stop point: `store.ChangeStream` (unused since M37) is deleted, and the D6 rule also matches a
    name that holds a `WatchOption`.
  - The unlimited-writer resync case runs 10 times without `-race` in its own CI step.
  - M230's test race in `TestTeamWatchEndsWhenEventsAreMissed/dropped_by_the_multiplexer` was fixed here, as a
    test-only change (task 2.15).
- **Specs:**
  - `fact-store-contract`: 3 requirements modified, 1 added.
  - `fact-store-watches`: 2 added.
  - `service-ownership`: 1 modified.
  - At the archive, the overflow requirement's text was shortened to fit strict validation (user decision "a"),
    with the same meaning.
  - 23 of 23 specs pass strict validation.
- **Closing run:** Deploy Testbed 48833536309 (full run on e3a0a5e; replay 44 passed, 0 failed, 0 skipped).
- **Push runs on e3a0a5e:** all 8 workflows passed (Test 48833458610, E2E 48833458655).
- **Review:** 1 round, and both reviews approved.
  - Correctness had no findings.
  - Patterns had two Lows: P-1 (stale graph line references) and P-2 (test doc comments over 4 lines), both fixed in
    1164f32.
  - Codex was unavailable (usage limit until 2026-12-18).
- **Release runs (v1.113.0-beta, tag on a32a796):**
  - Release 48840258701 passed. The release was published 2026-12-11 17:50Z with 23 assets, neither draft nor
    prerelease.
  - Install Script Test 48840258860 passed every job: ShellCheck, Debian 12, Ubuntu 24.04, RHEL 9 and macOS.
  - Push runs on fd7d8f8 passed: Test 48840258797, CodeQL, Trivy and Pages.

### Phase 310 — API Watch Streams Hide Missed Events (M310, bug)

Found 2026-12-11 while proposing M305. **Order (user decision 2026-12-11):** right after M305 in the bug queue,
before bundle 3. This is the API layer's own responsibility to keep the store contract, not another store fix.
- **The multiplexer** (`api/watch_multiplexer.go`, `watchSubscriber.deliverEvent`) has its own copy of the "marker
  only with the next event" rule. A subscriber whose 64-slot buffer filled learns of the drop only when another event
  arrives under the multiplexer's prefix.
- **Its consumers ignore the signal:**
  - cluster-scope `/api/watch` skips missed-event signals by design (`admitWatchEvent`, api/server.go:951), so
    `cca watch` never learns it missed events, idle store or not;
  - `/api/events?follow` (api/server.go:1638) does not check for them and silently continues.
- **Wanted (user decision 2026-12-11):**
  - cluster-scope `/api/watch`: the signal reaches the client, and `cca watch` reports the discontinuity and exits
    non-zero, or performs a resync defined in the proposal;
  - `/api/events?follow` must not continue silently after losing events;
  - idle-store tests: cause a multiplexer overflow, stop all writes, and the consumer still learns it missed events.
    Also test recovery or the end of the stream under later writes.
- **Also found (candidate, scope decided at the proposal):** `/api/audit?follow` (api/server.go:1458) reads the store
  directly; a marker fails to decode as an audit entry and is skipped.

Change: [`api-watch-streams-missed-events`](openspec/changes/archive/2026-12-12-api-watch-streams-missed-events/),
proposed 2026-12-11. **Approved by the user on 2026-12-11 (option A):** D1–D6 with D4, so a stream that ends without
a close frame exits 1. The conditions are recorded in the change's design.md. Tests came first; implementation
started after the section 1 stop point.

Implemented on 2026-12-12 by the `lead-developer` subagent.
- The multiplexer ends a lagging subscriber after one `EventOverflow` marker instead of resuming it. A shared
  watcher whose store watch closed, overflowed or was compacted is retired, and its readers are told the stream
  ended.
- A subscriber holds `store.WatchChannelCapacity` (256) events, like a store watch.
- One SSE loop (`api/fact_stream_sse.go`) serves cluster `/api/watch`, the team watch, `/api/events/stream` and
  `/api/audit?follow`. Each stream ends with the close frame on a marker or a closed channel.
- `cca watch`, `cca events --follow` and `cca audit --follow` exit 1 with "stream ended unexpectedly without a close
  frame; reconnect" when the server ends a stream without a close frame.
- The watch consumer inventory no longer allows a deferred API stream: every API stream is listed with its test.
- Removed as dead code: `TeamStreamFilter.AdmitEvent`'s marker branch and `ErrTeamStreamMissedEvents`.

**Released as v1.114.0-beta (2026-12-12).**
- **User decisions during the work:**
  - The go for section 2 came after section 1 was shown failing on the base.
  - A test-harness race in `TestEventStreamsEndOnStoreMarker` was fixed in the harness only, under three conditions:
    a forwarder completion signal, `inject` never reports completion as a delivery, and "only fact 0 delivered"
    stays.
  - The team filter's unreached marker branch was established as dead code and removed.
- **Specs:**
  - `api-watch-streams`: new, 5 requirements.
  - `fact-store-watches`: 1 modified (no deferred API stream; new scenario "An API stream listed without a test").
  - 24 of 24 specs pass strict validation.
- **Closing run:** Deploy Testbed 48975071754 (full run on 8e96d3b; replay 44 passed, 0 failed, 0 skipped).
- **Push runs on 8e96d3b:** all 5 workflows passed (Test 48971527130, E2E 48971526993, CodeQL, Trivy and Pages).
- **Review:** 1 round. Correctness approved and security passed, neither with findings.
  - Patterns had four Lows, all fixed in 3aaf4b9: P-1 (doc comments over 4 lines), P-2 (embedded fields without a
    comment), P-3 (two near-duplicate test helpers) and P-4 (a raw int retirement selector in a test).
  - Codex was unavailable (usage limit until 2026-12-18).
- **Release runs (v1.114.0-beta, tag on 4e1a6be):**
  - Release 48978370188 passed. The release was published 2026-12-12 13:15Z with 23 assets, neither draft nor
    prerelease.
  - Install Script Test 48978370140 passed every job: ShellCheck, Debian 12, Ubuntu 24.04, RHEL 9 and macOS.
  - Push runs on 4e1a6be passed: Test 48978370011, CodeQL, Trivy and Pages.

### Phase 311 — Team Members Cannot Exec Into or Read Logs of Their Own Instances (M311, bug)

Filed 2026-12-11 (user decision: a bug milestone right after M310). The node debug proxy
(`api/node_debug_proxy.go:67`, `handleNodeDebugProxy`) checks every endpoint's capability at cluster scope.
- **The bug:** `workload.exec` or `workload.read` granted at a team scope (`team/payments`) does nothing for
  `cca exec` and `cca logs`. A team member cannot exec into or read the logs of their own team's instances. The grant
  is accepted but never honoured. The request is refused, so it fails closed and leaks nothing.
- **Prior art:** Kubernetes `pods/exec` and `pods/log` are namespaced subresources, and Nomad's `alloc-exec` is a
  namespace capability.
- **Wanted (user decision 2026-12-11):**
  - `exec` and `logs` resolve the instance's service and then its team, and check the capability at that team
    scope, the way `/api/state` decides visibility.
  - The node-level endpoints (`containers`, `images`, `stats`, `images/pull`) stay cluster-scope only.
- **To settle at the proposal:**
  - Deny-by-default (CLAUDE.md): an instance whose service or team cannot be resolved is refused.
  - Tests cover:
    - a team member's exec and logs on their own instance (allowed);
    - another team's instance (refused);
    - node-level endpoints at team scope (refused).

Change: [`team-instance-exec-and-logs`](openspec/changes/archive/2026-12-14-team-instance-exec-and-logs/), proposed
2026-12-12 after a discovery plan the user approved that day. The plan's decisions are in the change's design.md:
- D1: the check;
- D2: the instance checked is the one forwarded;
- D3: `cca logs -f` re-authorized while open;
- D4: no exec audit entry.

**Approved by the user on 2026-12-12:** the go for section 1, then for section 2 after section 1 was shown failing on
the base. Review round 1's M-1 (exec output unbounded in the agent) added a capability, `exec-output-capture`, and
D6, exec termination at the output limit (user decision 2026-12-13, option A, with the attribution limitation).

Implemented 2026-12-12 to 2026-12-14 by the `lead-developer` subagent: section 2 on Opus, and from the 3.4 rework on
Sonnet (the subagent rule changed 2026-12-13). Opus's version of the 3.4 rework is kept on the branch
`worktree-agent-aca07a0dd867ae228` (7f72a0e); `design/plans/article-comparing-models-for-one-task.md` compares the
two.
- The node debug proxy checks `workload.exec` and `workload.read` for `exec` and `logs` at the instance's team
  scope. Node-level endpoints stay cluster-only. The instance checked is the instance forwarded, and a team
  `cca logs -f` ends when access to the instance ends.
- Debug exec output is capped at 4 MiB of combined stdout and stderr. At the limit the agent stops the exec command
  and the processes it can attribute to the exec (its session, its marker, its output pipes) within a bounded
  cleanup, and reports the cleanup state: complete, incomplete or unsupported. The CLI prints a note and exits 1.
- Exec probes keep the tail of their output, and their result follows the exit status.

**Released as v1.115.0-beta (2026-12-14).**
- **User decisions during the work:**
  - Authorization comes before input validation for an invalid instance ID.
  - Exec probes: option C. Exec termination: option A (D6); processes the agent cannot attribute are outside the
    termination guarantee.
  - Candidate pipes are FIFOs only (V3). Rework 3: the stop sweep never blocks the exec.
  - Review round 3 as an exception to the two-round limit. A nerdctl blocked-sweep test and a comment fix, tests
    and comments only (2026-12-14).
- **Reviews:** 3 rounds, Opus, effort high. Codex was unavailable (usage limit until 2026-12-18).
  - Round 1: correctness M-1, fixed in the 3.4 rework and D6. Security passed. Patterns had 13 Lows; all but L4
    were fixed.
  - Round 2: security passed, with one precondition recorded (below). Correctness had one Medium: the stop sweep
    could block on a hung NFS stat. Fixed in rework 3. Patterns had eight Lows, recorded.
  - Round 3: security passed and correctness approved. The reviewer's note (no nerdctl blocked-sweep test, a stale
    comment) was fixed in 9c57db1.
- **Specs:**
  - `service-ownership`: 3 added, 1 modified (the canary matrix also covers every debug endpoint).
  - `exec-output-capture`: new, 8 requirements.
  - 25 of 25 specs pass strict validation.
- **Closing run:** Deploy Testbed 49261112568 (full run on 0c9d44c; replay 51 passed, 0 failed, 0 skipped).
- **Push runs on 0c9d44c:** all 5 workflows passed (Test 49261040382, E2E 49261040418, CodeQL, Trivy and Pages).
- **Live check on the deploy cluster** (containerd; nerdctl is not installed there): `cca exec … -- yes` ended
  truncated at 4 MiB in 0.70 s, no `yes` was left, and the agent's RSS peaked at 80 MiB and returned to 39 MiB. The
  nerdctl path is covered by the real-runtime tests only.
- **Open, not in scope:** the security precondition. `selectExecTerminationSet` ignores `snapshot.uncertain`, which
  becomes reachable if M276 removes CAP_SYS_PTRACE from the agent. Decided 2026-12-14 (user, option B): a
  prerequisite in Phase 276. The agent keeps CAP_SYS_PTRACE until the fix, with a failing test and a check without
  the capability. The finding is not resolved, only excluded by the agent's privileges.
- **Release runs (v1.115.0-beta, tag on 7a0dcd8):**
  - Release 49281814877 passed. The release was published 2026-12-14 12:06Z with 23 assets, neither draft nor
    prerelease.
  - Install Script Test 49281814961 passed every job: ShellCheck, Debian 12, Ubuntu 24.04, RHEL 9 and macOS.
  - Push runs on adecb5a passed: Test 49281816573, CodeQL, Trivy and Pages. E2E did not run: every file changed
    since 0c9d44c is in its ignored paths.

### Phase 312 — The Push Run Deploys No Real Application (M312, testbed)

Filed 2026-12-12 (user decision: a testbed milestone after M311). The E2E push run (`e2e.yml`, LAN cluster) deploys
only whoami, 3–4 minutes in recent runs. The real applications run only in the manual Deploy Testbed: Airflow by
default, WordPress as an option.
- **Already there:** `cluster_test.sh` deploys and checks WordPress (step 5.18, `test/e2e/wordpress_checks.sh`,
  M231): MariaDB, WordPress and nginx, with file-mounted secrets, through the VIP and the TLS gate.
- **Missing:**
  - The LAN registry `192.168.100.77:5000` (`test/e2e/e2e-lan.ccv`) holds `nginx:1.27` but not `mariadb:11` or
    `wordpress:6-apache` (checked 2026-12-12).
  - `e2e.yml` offers no WordPress choice.
- **Wanted:**
  - Seed the two images by hand, step by step, and document each step (manual first).
  - Run one manual E2E with `whoami,wordpress` and record its time.
  - If the time is acceptable, make `whoami,wordpress` the push default and a menu choice in `e2e.yml`. Update
    `design/graphs/CI_GRAPH.md` and `design/TESTING.md`.
- **Estimate, not measured:** 2–4 more minutes per push run. The checks give the three services 5 minutes to
  answer, and the job timeout is 45 minutes.
- **The hourly health check follows** (user idea, 2026-12-12: "point test cluster check CI to y510p testbed"). My
  reading: `health-check.yml` (hourly, runner `deploy`, the m4800 deploy cluster) moves to `y510p`, the push
  cluster that will run WordPress. To settle at the proposal:
  - y510p runs the LAN cluster or the HA set, never both. During HA runs the check must skip, not fail.
  - The check shares the single y510p runner with push runs, so it queues behind them.
  - Whether the m4800 deploy cluster still needs its own check between manual runs.
- **Out of scope:** Airflow on push, and the Deploy Testbed workloads.

Change: [`push-run-real-application`](openspec/changes/archive/2026-12-16-push-run-real-application/), proposed
2026-12-14 after a discovery plan the user approved that day. User decisions (2026-12-14), in the change's design.md:
- D1 = C (changed during apply, 2026-12-14; first A): NFS from y510p. Measured run 49319514648 showed that the LAN
  cluster had no storage backend at all, so A rested on a wrong finding.
- D2 = A: the hourly health check moves to y510p only. All LAN VMs stopped means a successful skip with a
  job-summary line; only some stopped means failure. Its concurrency group is independent of the E2E runs.
- **Checkpoint:** a measured manual run with `whoami,wordpress` comes first. The user then decides whether the push
  default changes and the health check is built.

Approved scope: part 1 (user's go 2026-12-14), the NFS export with the LAN inventory change (D1 = C), and part 2
(user's "yes" at checkpoint 4.2, 2026-12-14: about 7½–8 minutes per push run is acceptable).

Implemented 2026-12-14 by the `lead-developer` subagent (groups 3 and 6). The user seeded the registry and set up
the NFS export.
- The LAN registry holds `mariadb:11` and `wordpress:6-apache`, seeded by hand as documented in
  `design/TESTING.md`.
- y510p exports `/srv/exports/cca-volumes` over NFS, and the LAN inventory gives the agents that storage backend.
- `wordpress_checks.sh` sends the VIP and gate requests from the first node with an agent (D4).
- `e2e.yml` offers `whoami,wordpress`, which is also the push default.
- `health_check.sh --env lan` checks the LAN cluster. `health-check.yml` runs it hourly on the `e2e` runner in its
  own concurrency group `health-check-lan`. When every LAN VM is stopped it skips successfully; when only some are
  stopped it fails.

**Released as v1.116.0-beta (2026-12-16).**
- **User decisions during the work:**
  - D1 changed from A to C (NFS).
  - Checkpoint 4.2 "yes". Measured on NFS: 7m21s (49324745573) and 7m57s (49330715410), against 3m35s–3m43s for
    whoami alone.
  - 8.4 "B" (2026-12-16): the closing run is the full default run, without `wordpress`. The deploy VMs (2 CPUs,
    4096 MB each) have no room for WordPress next to the default workloads (run 49372633983). The WordPress checks
    on a cluster whose control node runs an agent are not covered.
- **Reviews:** 1 round, Opus, effort high. Codex was unavailable (usage limit until 2026-12-18). No
  `security-audit`: no auth, secrets, enrollment or network-facing product change.
  - Correctness: approved with no findings; the new tests fail on the base 421dc29.
  - Patterns: three test-only findings in `integration/e2e_workflow_test.go`. Finding 1 (a parse block repeated
    four times) was fixed in 8383861a; findings 2 and 3 are recorded.
- **Specs:** `deploy-test-runs`: 2 modified, 2 added. 25 of 25 specs pass strict validation.
- **Push runs with WordPress:**
  - E2E 49342202264 (d71575e3): 10m25s, WordPress answers 200 through the VIP and the gate.
  - E2E 49366563976 (eb7cddd9): 8m11s.
- **Health check:**
  - Scheduled run 49542785645 passed on y510p (2026-12-16).
  - The user's hand run with a worker's agent stopped failed and named that worker (7.3).
- **Closing run:** Deploy Testbed 49369796679 (full run on e885d552; replay 51 passed, 0 failed, 0 skipped).
- **Push runs on e885d552:** Test 49369745976, CodeQL, Trivy and Pages passed. Test 49366563811 on eb7cddd9 failed
  on the known intermittent M293 test. It is recorded in Phase 293 and was not rerun.
- **Open, not in scope** (recorded, waiting for the user's decision):
  - An agent without a storage backend silently ignores a service's persistent volumes.
  - `cca get nodes` and `cca status` show available CPU and memory equal to capacity. On the deploy cluster the
    scheduler counts 72–100 % allocated.
  - Check 9 of the health check probes only the services listed in `.networking`.
  - The y510p runner stays down after a non-retryable GitHub error (2026-12-15, 21 hours).
  - The old export `/mnt/disk2/exports/cca-volumes` on y510p.
- **Release runs (v1.116.0-beta, tag on 7f07623d):**
  - Release 49773184887 passed. The release was published 2026-12-16 10:19Z with 23 assets, neither draft nor
    prerelease.
  - Install Script Test 49773184960 passed every job: ShellCheck, Debian 12, Ubuntu 24.04, RHEL 9 and macOS.
  - Push runs on 4171bc83: CodeQL, Trivy and Pages passed. E2E did not run: every file changed since e885d552 is
    in its ignored paths.
  - Test 49773185547: **failure** in `TestMultipleServicesIndependentVolumes`
    (`storage_test.go:295: volumes should be attached to different instances`).
    - Classified as a test bug, not rerun: no Go file changed between e885d552, where Test 49369745976 passed,
      and 4171bc83.
    - Not new: the same test failed with the same message in Test 41054779803 and 41086262726 (2026-10-30) and
      43901620174 (2026-11-16). It was never recorded before.
    - Likely cause, not verified: the test waits until both volumes are attached, then compares their instances
      outside the `waitFor`, against the CLAUDE.md rule. Filing it as a milestone is the user's decision.

### Phase 316 — An Agent Without a Storage Backend Silently Ignores Persistent Volumes (M316, bug)

Found on 2026-12-14 during M312: the push cluster's agents had no `storage_backend`. Verified in the code on
2026-12-16.
- **Seen:** an agent started without `--storage-backend` skips every volume step.
  - `ensureVolumesAttachedForInstance` and `resolveVolumeMountsForSpec` run only when a storage provider is set
    (agent/agent.go:782, :808).
  - An instance whose service declares a volume starts with nothing mounted. Its data lives in the container's
    writable layer and is lost when the container is recreated.
- **Nobody is told:** no log line, status reason or apply error says so. The only mention is a code comment
  (cmd/cca/command_agent.go:601: "volumes declared in .cca files are ignored").
- **Who is affected:** every install path except the Ansible inventories that set `storage_backend`
  (deploy-inventory.ini:34, lan-e2e-inventory.ini:36; the worker unit template adds the flag only when it is
  defined). `cca init` sets no backend.
- **Wanted (the user's direction for the proposal, 2026-12-16): fail closed at the agent.**
  - An instance that declares a volume does not start on an agent without a storage backend.
  - Its observed status gives a clear reason, and the agent logs it.
  - The agent itself is not refused: instances without volumes run as before.
  - Regression tests prove that no container starts in the unsupported case and that volume mounting still works
    with a backend.
  - A status warning alone is not enough. Keeping such instances off nodes without storage (scheduling) may come
    later, but never instead of the agent-side check.
- **Open for the proposal:** default installs (`cca init`) have no backend. A service with a volume that runs
  today, without persistence, will stop starting after the upgrade. Decided with the user in the proposal:
  - whether the changelog marks this BREAKING;
  - whether `cca init` offers a backend.

User decision 2026-12-16 ("Yes. File M316 …"): a bug milestone of its own, not part of bundle 10, next in the
queue.

Change: [`agent-volumes-fail-closed`](openspec/changes/archive/2026-12-16-agent-volumes-fail-closed/), with the
checklist in its `tasks.md`. User decisions 2026-12-16 (D1–D4 with an addition to D4; the proposal summary
approved with "Yes"):
- D1: the changelog marks it BREAKING, with a migration note.
- D2: `cca init --storage-backend local|nfs --storage-dir <path>`, as a pair, with no default backend.
- D3: an instance with volumes starts only when every volume is resolved and mounted. Store and mount errors are
  never turned into "no volumes". A refusal is retryable and visible in the status reason.
- D4: running instances are not stopped. The agent logs one warning for each one, and their next start is refused.
- **Reviews:** 2 rounds, Opus, effort high. Codex was unavailable (usage limit until 2026-12-18).
  - Round 1: `security-audit` passed with no finding. `code-reviewer` found one Medium: a half-written exclusive
    attach refused the instance for good. Fixed in task 2.5 (user decision: option A).
  - Round 2: `code-reviewer` passed with no finding. `security-audit` found one Medium, pre-existing and outside
    the diff: the Ansible control-plane roles run a root script from `/tmp/cca-init`. Filed as M321.
  - Patterns: R1–R3 fixed in 45d840c9; A1 and A3 rejected as pre-existing; A2 left advisory by the user's
    decision. The re-check of the fix diff approved.
- **Real-user checks:** `install-host:volume-refusal` on the fresh Debian 13 VM 192.168.100.103 (7.1), and
  `install-host:volume-restart-refusal` on `cca-docs` (7.2).
- **Deploy check:** `deploy-run:volume-survives-recreation` (Step 5.19, 3bef17ec). It finds the volume record by
  name. The strict form, where the record names the new instance, comes back with M326 (user decision: option A).
- **Specs:** `persistent-volumes` (new, 8 requirements) and `host-setup` (1 added). 26 of 26 specs pass strict
  validation.
- **Closing run:** Deploy Testbed 49897325108 (full run on 8242fe17; replay 51 passed, 0 failed, 0 skipped; the
  volume instances `running`; `deploy-run:volume-survives-recreation` passed).
- **Filed during M316:** M326 (a restarted instance leaves its volume marked available while in use) and M321.
- **Release runs (v1.117.0-beta, tag on 30755e31):**
  - Release 49901272202 passed. The release was published 2026-12-16 20:51Z with 23 assets, neither draft nor
    prerelease.
  - Install Script Test 49901272210: the first attempt **failed** on Debian 12 and RHEL 9 before the install
    script started. Docker Hub refused to give the GitHub-hosted runner the `debian:12` and `almalinux:9` images
    (`429 Too Many Requests` on the token request).
    - Classified as a CI fault: the product was not involved, and this was the first 429 in the last 10 tag runs
      of this workflow.
    - The failed jobs were rerun 2026-12-17 (user decision) and passed: Debian 12 154188197398, RHEL 9
      154188197944. ShellCheck, Ubuntu 24.04 and macOS passed on the first attempt. If Docker Hub refuses again,
      the workflow pulls the images from a mirror (decision open).
  - Push runs on 9bcdb028: Test 49901272382, CodeQL 49901272600, Pages 49901272338 and Trivy 49901273775 passed.
    E2E did not run: every file changed since 8242fe17 is in its ignored paths. Its last run, 49897231796 on
    8242fe17, passed.

### Phase 320 — A Volume Recorded as Attached to No Node Is Never Usable Again (M320, bug)

Found on 2026-12-16 in the main session's check of M316 task 2.5. Verified in the code, not reproduced.
- **Seen:** `types.WriteObservedVolume` saves an exclusive attach as separate writes, with the state before the node
  (types/codec.go:492–497). If `attached` is saved and the node write then fails, or the agent stops between the
  two, the volume reads `attached` with no node.
  - The agent waits: a volume attached to no node counts as attached elsewhere (`isExclusiveVolumeOnThisNode`,
    agent/agent.go:2132), so `ensureVolumesAttachedForInstance` returns "not ready" (:1956–1958).
  - The storage controller skips it: its migration handles only attached volumes that have a node
    (controllers/storage.go:324).
  - The instance stays `pending` with `waiting for volumes` indefinitely. Only a manual store repair frees the
    volume.
- **Who is affected:** exclusive volumes on the local-path backend, when the volume is new or a migration has cleared
  its node. NFS volumes are shared and go through another path.
- **Not covered by M316:** M316 repairs a volume attached to this node without a host path (spec "An interrupted
  exclusive attach is repaired"). Its recovery condition requires the node to be this one.
- **Wanted (user decision 2026-12-16, option A):** automatic recovery, without a manual store repair. A regression
  test reproduces the interrupted write (state saved, then the node write fails or the agent stops) and shows the
  volume attaching and the instance starting with its mount. The test does not assume M316's repair covers this
  sequence.

User decision 2026-12-16 ("Approved on all four decisions … do not reopen it for the additional recovery case"):
its own milestone, kept separate from M316.

Change: [`atomic-volume-attachment`](openspec/changes/archive/2026-12-17-atomic-volume-attachment/), with the
checklist in its `tasks.md`. User decisions 2026-12-17 (implementation approved with "approve all five, start the
implementation"):
- **D1:** one store transaction saves the whole attachment, the home node included. It compares the complete record,
  absent keys included, and only the node the instance is placed on may win. Detach becomes atomic and stays
  unconditional.
- **D2:** the missing home node is fixed in M320. The agent restores it with a conditional write. Meanwhile the
  storage controller never migrates such a volume, and the recorded node is the conservative placement constraint.
- **D3:** M316's two per-write failure scenarios become one: a failed transaction saves nothing, and the attach is
  retried.
- **D4:** four tests: legacy partial-record recovery, atomic write failure, concurrent recovery (the placed node
  wins), and missing home node. A planted record reproduces the persisted state, not the interruption.
- **Recorded during apply:** four design corrections, confirmed by the user 2026-12-17 (design.md "Recorded during
  apply").
- **Reviews:** 1 round, Opus, effort high. `security-audit` was not required: no auth, secrets, enrollment or
  network-facing change. Codex was unavailable (usage limit until 2026-12-18), and the user accepted the round
  without it.
  - Correctness: `code-reviewer` approved with no finding (bad80bc0..598ff611). The group 1 tests fail on the base
    cc23eb09 (44 FAIL lines) and pass on HEAD (53 PASS, 0 FAIL).
  - Patterns: `code-reviewer` approved with no finding (bad80bc0..251b984c).
- **Specs:** `volume-attachment` (new, 8 requirements). In `persistent-volumes`, "An interrupted exclusive attach is
  repaired" is replaced by "An exclusive attach saves the whole record or nothing and is retried". 27 of 27 specs
  pass strict validation.
- **Closing run:** Deploy Testbed 50039989783 (full run on 9a3367ac; 80 PASS, 0 FAIL, the 2 caddy-sync SKIPs deferred
  to M281; all 16 instances `running`; `deploy-run:volume-survives-recreation` passed; no refused claim in the
  agents' journals). After the restart `redisdata` stays `available`, naming the stopped instance: M326's symptom,
  not M320's.
- **Filed during M320:** M327 and M328 (test bugs, bug bundle 10), and M329 (the storage demo exits before postgres
  is placed, right after M326).
- **Release runs (v1.118.0-beta, tag on f86fec0b):**
  - Release 50047197473 passed. The release was published 2026-12-17 11:59Z with 23 assets, neither draft nor
    prerelease.
  - Install Script Test 50047197499 passed: ShellCheck, Debian 12, Ubuntu 24.04, RHEL 9 and macOS.
  - Push runs on 884fb4b8: CodeQL 50047197261, Pages 50047197255 and Trivy 50047197133 passed. Test 50047197159
    **failed**: `TestStatefulServiceThreeInstancesOrderedStartup` timed out waiting for "postgres-0 created". No code
    changed since Test 50039223193 on 9a3367ac passed, so it is M293's test bug: recorded in Phase 293, not rerun.
  - E2E did not run: every file changed since 9a3367ac is in its ignored paths. Its last run, 50039223232 on
    9a3367ac, passed.

### Phase 326 — A Restarted Instance Leaves Its Volume Marked Available While In Use (M326, bug)

Found on 2026-12-16 by M316's new check `deploy-run:volume-survives-recreation`, on the deploy cluster (an older
`dev` build; the code paths are unchanged on master). Evidence: M316 tasks.md 8.3.2, log
`/home/bozhan/ccattler-handoff/m316/volume-check-run2.log`.
- **Seen:** `cca restart` on airflow's `redis` instance (exclusive local volume `redisdata`). The replacement
  `b4bdb5a1c1` started on the same node, with `/data` bound to the volume's host path and the data intact. But
  `cca get volumes` then showed `redisdata` with state `available`, still naming the stopped instance `20868ddb18`.
- **Cause, from the worker's agent log and the code:**
  - The replacement started first (19:58:46.433). The volume was still recorded as attached to this node with a host
    path, so the agent skipped the attach (agent/agent.go:1955–1959), and the record kept the old instance.
  - About 0.4 s later the old container's removal ran `detachVolumesForInstance` (agent/agent.go:2136, called at
    :1113). For an exclusive volume it detaches and writes state `available`, without checking whether another
    instance on the node still uses the volume.
- **Who is affected:** any restart or rollout of an instance with an exclusive volume whose replacement lands on the
  same node before the old one is removed. Start-new-then-stop-old does this by design.
- **Impact:**
  - `cca get volumes` misreports an in-use volume as available and names a stopped instance.
  - Unverified, inferred from the code and not tested (record it as verified only after a test shows it): a volume
    recorded as available can be attached by a second instance on the same node, so two containers would write to
    one exclusive volume.
- **Timing-dependent (M316 run 3, same day):** the record came out correct, `attached` with the new instance
  `310e7a282f`. It was still `available` from run 2, so the new instance really attached it. Then the old instance's
  detach stopped early ("failed to look up service for volume detach … key not found") and wrote nothing. Starting
  from a correct `attached` record, the attach is skipped again and the record keeps the old instance.
- **Not M316's:** the attach skip and the detach are both at base 4bdd4350, and M316 changed neither for this case.
- **Wanted:**
  - After a replacement, the record names the running instance and keeps the state `attached`.
  - The detach of a stopped instance leaves a volume alone while another instance on the node still uses it.
  - A regression test reproduces the order (replacement starts, then the old instance is removed) and asserts the
    record.
  - An interrupted or skipped attach cannot leave stale instance ownership.
  - The deploy check gets back its strict part: the record names the new instance.
  - The second-instance attach is tested, not only inferred from the code (user decision 2026-12-16).

User decision 2026-12-16 ("File M326 and change the check to look up by volume name"): its own milestone. M316's
check looks the volume up by name until M326 restores the instance match. To be proposed as an OpenSpec change.
Queue position right after M320 confirmed by the user the same day ("M326 immediately after M320 is approved; the
rest of the queue remains unchanged").

Change: [`volume-attachment-ownership`](openspec/changes/archive/2026-12-19-volume-attachment-ownership/), with the
checklist in its `tasks.md`. Implementation approved by the user on 2026-12-17 ("Approved. You can proceed with M326
implementation as proposed"), with six review conditions, recorded in design.md.

User decisions 2026-12-17, approving the proposal ("Approved for OpenSpec proposal. All six decisions are approved"):
- **D1:** a starting instance claims an attachment on its node through M320's transaction. It compares the full
  record and checks the instance's placement. After a conflict it retries from a fresh read.
- **D2:** a stopping instance releases only its own attachment on its node, and hands it to another instance on the
  node that declares it. The volume is never available to another node while the provider attachment is active:
  release (`detaching`), provider detach, then a conditional final write. A crash or a failed detach leaves a
  recoverable record. The hand-over is guarded by the target's placement and volume declaration too.
- **D3:** the volumes to release are found from the volume records, not `observed/instance/{id}/service`. A read
  failure stops the teardown.
- **D4:** old records are repaired on upgrade by the instance placed with the data, with the same transaction. It
  never claims a record of another node, never creates an empty directory as proof of data, and keeps M320's home
  node.
- **D5:** a release clears the instance and keeps the node, host path and home node.
- **D6:** exclusive means one node; every instance on that node may mount the volume. Both sides are tested.
- **Supersession:** M320's unconditional detach is superseded through this change's REMOVED requirement. The
  archived M320 change is not edited.

Review of the partial proposal, 2026-12-17 ("All four decisions made while writing the specifications are
acceptable"):
- a volume's first provisioning may create its directory; recovery never does;
- `detaching` is shown by `cca get volumes`, and agents of the previous release wait on it, as tests show;
- graph and flow updates are made during apply;
- `types.WriteObservedVolume` moves to test support, keeping the record format, with no duplicated serialization, no
  import cycle and no production API added for tests.

Closing record:
- **Recorded during apply:** the main session's check of the hand-back found F1 (a refused finalize stays pending)
  and G1 (a stale record with no consumer is left alone), and seven unrecorded choices. The user approved all of
  them on 2026-12-17 as one rework round (design.md "Recorded during apply").
- **Reviews:** Opus, effort high. `security-audit` was not required: no auth, secrets, enrollment or network-facing
  change. Codex hit its usage limit each time; the user decided on 2026-12-17 that it is not rerun.
  - Correctness (9.2): `code-reviewer` approved with no finding, in round 1 and its follow-up.
  - Patterns (9.3): round 1 requested changes: a pending shared-volume entry was never pruned (Medium), the untagged
    `types/volumetest` against the test-harness exception, and a CALL_GRAPH order slip (Low). The user approved one
    rework, with option (a) for the package (allowed untagged, with a guard test that release builds exclude it).
    Round 2 approved: all three resolved.
- **Specs:** `volume-attachment` gains 10 requirements and drops "A detach is saved in one unconditional write"
  (superseded, D2); its node-local attach requirement waits for a missing directory. `persistent-volumes` gains
  "An exclusive volume belongs to one node, and every instance on that node may mount it", and its recreation
  scenario asserts the record names the replacement. 27 of 27 specs pass strict validation.
- **Closing run:** Deploy Testbed 50463160531 (full run on baa76f4c): volume instances `running`,
  `deploy-run:volume-survives-recreation` passed with the strict assertion, no refused release, hand-over or
  finalize in the agents' journals.
- **D4 on preserved storage:** a manual in-place upgrade v1.118.0-beta → baa76f4c on the deploy VMs, 2026-12-19. The
  legacy record (`available`, naming the stopped instance) became `attached`, naming the running redis; same
  directory (inode unchanged), marker readable, no other node claims it. The start path claimed it, because the
  agent stops its containers on a graceful stop; the running-instance reclaim is covered by unit tests.
- **Release runs (v1.119.0-beta, tag on d9a5ce49):**
  - Release 50479629172 passed. The release was published 2026-12-19 11:07Z with 23 assets, neither draft nor
    prerelease.
  - Install Script Test 50479629214 passed: ShellCheck, Debian 12, Ubuntu 24.04, RHEL 9 and macOS.
  - Push runs on 0c04c225: Test 50479629095, CodeQL 50479629166, Pages 50479629077 and Trivy 50479629442 passed.
  - E2E did not run: every file changed since 860c1da1 is in its ignored paths. Its last run, 50120742449 on
    860c1da1, passed.

### Phase 330 — Instances Held by the Initial Placement Grace Period Read as a Capacity Shortage (M330, bug)

Found on 2026-12-19 while reproducing M329 (main session, on 0ee1e996). Logs and the experiment diff are in that
session's scratchpad (`m329-repro-1.txt`, `m329-exp-1.txt`, `m329-exp-2.txt`, `m329-experiment.diff`).
- **Seen:** on a fresh cluster the scheduler holds the first placement for `initialPlacementGracePeriod` (10 s,
  scheduler/scheduler.go:30, since M135). While it holds, it still writes `derived/scheduler/unplaced/{id}/reason`
  for every held instance (:142), and `classifyUnplacedReason` (:1085) gives `insufficient_capacity` although the
  nodes have room.
- **Consequence:** the cluster autoscaler counts `insufficient_capacity` as demand and asks for one node per held
  instance (controllers/clusterscale.go:304). In the local simulation modes, the only ones that run it today (the
  demos and the in-memory `cca apply`; `cca server` does not, M260), it adds agentless `auto-node-N` nodes. After
  the grace period the instances are placed on those nodes and stay `pending` forever. `cca demo-storage` (M329)
  and `cca demo-distributed` both show it. On every cluster, the held instances' unplaced reason names a capacity
  shortage that does not exist.
- **Also seen, not yet verified on `cca server`:** the 10 s grace period ended only after 30 s in the demo. The
  scheduler checks the deadline only when it reconciles. Node heartbeats are under `lease/`, which it does not
  watch, so on a quiet cluster the next cycle is the runner's 30 s resync (controllers/runner.go:31).
  - **Checked on `cca server` on 2026-12-19** (deploy cluster, `cca-deploy-ctrl` journal of today's run): the grace
    period started at 09:12:14.572 with 1 pending instance and ended at 09:12:24.588 with 6, so 10.016 s. Something
    in the scheduler's watched prefixes woke it 16 ms after the deadline. I have not found what that was:
    `workload_count` puts are skipped when unchanged, and lease writes are not watched. So the 30 s delay is not
    what happens on every cluster. It happens when nothing the scheduler watches changes after the grace period
    starts, as in the demo. One sample only.
- **Wanted:** to be scoped with the user in the OpenSpec proposal. An instance held by the grace period is not
  reported or counted as a capacity shortage, and placement starts when the grace period ends, not at the next
  resync, or the delay is shown to be bounded and documented.

User decision 2026-12-19 ("file M330 before M329"): its own product bug milestone, split out of M329 as M329's
"Wanted" requires. To be proposed as an OpenSpec change.

User decisions 2026-12-19 on the scope:
- **D1, option A:** a new unplaced reason, `initial_placement_grace_period`, also when no node is alive. The
  autoscaler doesn't count it.
- **D2, option A:** a controller can tell the runner when it needs its next cycle, and the scheduler uses that for
  the grace deadline. The deadline is recomputed from persisted facts after a restart.

**Change:** [openspec/changes/archive/2026-12-19-placement-grace-deadline/](openspec/changes/archive/2026-12-19-placement-grace-deadline/).
Released in v1.120.0-beta (2026-12-19), before M329.

Closing record:
- **Recorded during apply:** the main session checked the lead-developer hand-back before the reviews (tasks.md 5.1,
  4ce96cc9), including the user's acceptance condition that a timer firing during a cycle must not lose the deadline
  wake (`TestRunnerDeadlinePassedDuringRunningCycleIsNotLost`).
- **Reviews:** Opus, effort high. `security-audit` was not required: no auth, secrets, enrollment or network-facing
  change.
  - Correctness (6.3): `code-reviewer` approved with no finding in round 1; Codex approved with 0 findings. On the
    base, the recorded tests failed as recorded (8 runner, 13 scheduler, 1 simulated cluster).
  - Patterns (6.3): round 1 requested changes P1–P5 (copied test closures and helpers, a receiver shadowing its
    field, a stale graph row), all maintainability. The user approved one rework (7f19eedc). Round 2 approved: all
    five resolved, Codex 0 findings.
- **Specs:** two new capabilities, `controller-runner` (5 requirements, 10 scenarios) and `initial-placement`
  (5 requirements, 17 scenarios). 29 of 29 specs pass strict validation.
- **Manual run (6.2):** `cca demo-distributed` from the closing commit: 0 `auto-node` nodes (252 on the base); the
  grace period held 10.005 s.
- **Closing run:** Deploy Testbed 50521513059 (full run on 301dd7da): adversarial replay 51 passed, 0 failed. The
  `cca-server` journal shows the grace period started 18:10:03.095654 and expired 18:10:13.097191 (start +
  10.0015 s), with no `auto-node` line. Push CI on 301dd7da passed: Test 50521484792, E2E 50521484751, CodeQL
  50521484747, Trivy 50521484772, Pages 50521484759.
- **Release runs (v1.120.0-beta, tag on bcc5f36c):** the tag is on the release bookkeeping commit; between 301dd7da
  and the tag only CLAUDE.md, tasks.md and website/changelog.md changed, no code.
  - Release 50525308307 passed. The release was published 2026-12-19 18:46Z with 23 assets, neither draft nor
    prerelease.
  - Install Script Test 50525308235 passed: ShellCheck, Debian 12, Ubuntu 24.04, RHEL 9 and macOS.
  - Push runs on a096a9c7: Test 50525308118, CodeQL 50525308127, Pages 50525308225 and Trivy 50525308227 passed.
  - E2E did not run: every file changed since 301dd7da is in its ignored paths. Its last run, 50521484751 on
    301dd7da, passed.

### Phase 329 — The Storage Demo Exits Before Postgres Is Placed (M329, demo bug)

Found on 2026-12-17 during M320's correctness review (M320 tasks.md 8.2, "Noticed, not caused by M320").
- **Seen:** `cca demo-storage` printed "Could not determine which node runs postgres. Exiting." and stopped, so the
  node failure and volume migration it is meant to show never ran. The status printed just before it shows four
  pending containers, 0 instances on every node and `pgdata` `available` on no node.
  - The same output came from bad80bc0 (before M320) and from the M320 code. Logs from M320's review are in the
    session scratchpad (`m320-storage-demo.txt`, `m320-storage-demo-base.txt`); the reproduction is repeated here.
- **Code:** after `lang.Apply` the demo waits `types.DefaultPostStartupSettleTime` (2 s, cmd/cca/command_run.go:619).
  It then calls `findNodeRunningService` (cmd/cca/command_chaos.go:148) once, which needs a running postgres
  instance with a placement (command_run.go:530–533).
- **Likely cause, not verified:** the scheduler's initial placement grace period (`initialPlacementGracePeriod`,
  10 s, scheduler/scheduler.go:30, since M135) holds placement past the demo's 2 s wait. The demo log shows
  "initial placement grace period started duration=10s pending_instances=4".
- **Wanted (user decision 2026-12-17):**
  - Find whether the cause is the demo's own discovery (a script defect) or a real storage-controller or placement
    defect. A product defect is split out and fixed as a product bug.
  - The demo shows the node failure, the volume migration and the rescheduled postgres end to end.
  - The demo does not count as passing while it fails.

User decision 2026-12-17 (after M320's review round 1): its own demo/testbed bug milestone, right after M326. It is
not attributed to M320, because it fails the same way on the code before M320. To be proposed as an OpenSpec change.

**Reproduced and diagnosed on 2026-12-19** (main session, on 0ee1e996; logs in that session's scratchpad):
- Same output on 0ee1e996. A regression from M135 (3326154d): its parent gets past discovery and kills the
  postgres node, while 3326154d fails as master does.
- **Cause:** the simulated cluster autoscaler in the demo adds an agentless `auto-node-N` for each instance held by
  the initial placement grace period (the product defect is M330). Once the grace period ends, all four instances
  are placed on those nodes and never run, so a longer wait alone does not fix the demo. The single look after 2 s
  is a second defect of the demo's own.
- **Without the autoscaler, and with discovery that keeps polling,** master completes the failover: postgres on
  `node-1`, the kill, `node-1` `unreachable` after the 30 s lease, `pgdata` attached on `node-2`, and the new
  postgres instance `running` there.
- The demo exits 0 when it fails, and no automated test runs it.

User decision 2026-12-19: M330 is filed and goes before M329; the storage demo drops the simulated cluster
autoscaler, which it does not need, so M329 does not depend on M330.

**Change:** [openspec/changes/archive/2026-12-20-storage-demo-failover/](openspec/changes/archive/2026-12-20-storage-demo-failover/).
Released in v1.121.0-beta (2026-12-20), after M330.

Closing record:
- **Approval (0.2):** the user approved implementation on 2026-12-20 and D1 stays (the demo drops the simulated
  cluster autoscaler). Run 50521513059 is recorded under 0.1 as real-server verification of M330's placement grace
  deadline.
- **History rewrite (user-approved, before the reviews):** the M329 commits after 732d1a91 were rewritten to remove
  a 36 MB `cmd/cca/cca` binary the lead-developer had committed. `/cmd/cca/cca` was added to .gitignore, and the
  final tree was unchanged. The binary is reachable from no branch: the local backup branch and `refs/original/`
  were deleted on the user's go.
- **Main-session check (4.1):** V1 (the failover test relied on the demo's own check) was fixed in 93a9ed3d with
  independent store checks; V2 was the binary. R1 and R2 were rejected, and N1 was noted. On the base 789b13de, the
  recorded tests failed as recorded.
- **Reviews (5.3):** Opus, effort high. `security-audit` was not required: no auth, secrets, enrollment or
  network-facing change.
  - Correctness: `code-reviewer` approved with no finding in round 1, and Codex approved.
  - Patterns: round 1 found P1 (Medium), an outcome field that was never read. It was fixed in e99abcc8 with a test
    assertion, and the step names became a typed enum in the same rework.
- **Specs:** a new capability, `demo-commands` (4 requirements, 7 scenarios). 30 of 30 specs pass strict
  validation.
- **Manual run (5.2):** `cca demo-storage` on e99abcc8 printed "Failover complete: volume pgdata moved from node-1
  to node-2" after 46 s and exited 0 on SIGINT, with no `auto-node` node.
- **Closing run (5.4):** Deploy Testbed 50619758882 (full run on a9f4711a), adversarial replay 51 passed, 0 failed.
  Push CI on a9f4711a passed: Test 50619750492 (the etcd tier, closes 5.1), E2E 50619750441, CodeQL 50619750490,
  Trivy 50619750425, Pages 50619750488.
- **Release:** tag v1.121.0-beta on 9196b6a6, the release bookkeeping commit. Between a9f4711a and the tag only
  tasks.md, CLAUDE.md and website/changelog.md changed, no code.
- **Release runs (after the user's push of 94f2c6b6 and the tag):**
  - Release 50622098045 passed. The release was published 2026-12-20 12:01Z with 23 assets, neither draft nor
    prerelease.
  - Push CI on 94f2c6b6 passed: Test 50622097916, CodeQL 50622097786, Pages 50622097787, Trivy 50622097830.
  - E2E did not run, because every file changed since a9f4711a is in its ignored paths. Its last run, 50619750441
    on a9f4711a, passed.

### Phase 213 — VIP Pool Allocation (M213)

OpenSpec change: [vip-pool-allocation](openspec/changes/archive/2026-12-28-vip-pool-allocation/proposal.md) (approved 2026-12-27, before M372's fixes and the full testbed run).

Found in the `design/TESTING.md` triage (2026-11-11), scheduled 2026-11-12.

- [x] Failing tests first: exhaustion and reuse after 254 create/delete cycles
- [x] Allocate only usable addresses of `--vip-cidr`: the one after the highest in use, then the lowest free (design D3); report exhaustion as a fact; never an address outside the range

Released in v1.121.2-beta (2026-12-28). Closing runs on abc7c256: Test 52286006940, full Deploy Testbed 52286042235 (eBPF, 51/0/0). Change: [vip-pool-allocation](openspec/changes/archive/2026-12-28-vip-pool-allocation/).

### Phase 372 — A Slow Init Step Keeps a Restarted Node Off the Network (M372, product bug)

Found on 2026-12-27 in Deploy Testbed run 52096075868 (657d75a2); the order in the code is from 15d41b54 (2026-10-21). Checklist: [tasks.md](openspec/changes/archive/2026-12-28-network-before-first-cycle/tasks.md). User, 2026-12-27: strictly separate from M370; approved the same day with the rule that the end of the wait never permits an init step. That run is incomplete and closes nothing.

Released in v1.121.2-beta (2026-12-28). Closing runs on abc7c256: Test 52286006940, full Deploy Testbed 52286042235 (eBPF, 51/0/0). Change: [network-before-first-cycle](openspec/changes/archive/2026-12-28-network-before-first-cycle/).

### Phase 373 — A Service With Little Traffic Uses Only One Instance (M373, product bug)

Checklist: [tasks.md](openspec/changes/archive/2026-12-28-service-traffic-spreads/tasks.md). Older than M372 (v1.121.1-beta has it with nftables). That it caused E2E run 52145267728 to fail is strongly supported, not directly proven.

Released in v1.121.2-beta (2026-12-28). Closing runs on abc7c256: Test 52286006940, full Deploy Testbed 52286042235 (eBPF, 51/0/0). Change: [service-traffic-spreads](openspec/changes/archive/2026-12-28-service-traffic-spreads/).

### Phase 377 — A Stopped Server Keeps the Leadership (M377, product bug)

Filed on 2026-12-28 by the user's decision, found in Test run 52190444343 (1904e0c5). In every release since v1.35.0-beta (M71); not caused by M213, M372 or M373. Checklist: [tasks.md](openspec/changes/archive/2026-12-28-leader-releases-on-shutdown/tasks.md). The other failure of that run, `TestSweepDuringConcurrentStart`, was a test bug, fixed separately in 1c00b781.

Related: M180 (fencing of controller writes, etcd lease).

Released in v1.121.2-beta (2026-12-28). Closing runs on abc7c256: Test 52286006940, full Deploy Testbed 52286042235 (eBPF, 51/0/0). Change: [leader-releases-on-shutdown](openspec/changes/archive/2026-12-28-leader-releases-on-shutdown/).

**Runs of v1.121.2-beta (M213, M372, M373, M377), all passed:**
- On abc7c256, before the release: Test 52286006940, full Deploy Testbed 52286042235, E2E 52286006801, CodeQL 52286007198, Trivy 52286006823, Pages 52286006796.
- On the tag (f87de317): Release 52292354714, Install Script Test 52292354817. Published on 2026-12-28 with 23 files.
- On 476d150c (archiving, documentation only): Test 52292354472, CodeQL 52292354494, Trivy 52292354504, Pages 52292354445. E2E did not run for this push.

### Phase 360 — After an Agent Crash, a Container Cannot Start Again under Its Own ID (M360, product bug)

Filed on 2026-12-25, found during M358's checks on cca-iso. Not caused by M358: the code is the same at `7c5c027e`.

**Reproduced on cca-iso (2026-12-25, code of 585e3596, containerd 2.2.2, CNI plugins 1.9.1):**

| Case | Result |
|---|---|
| Agent killed and back, then a container's process ends (stateless) | start fails, `create netns file: operation not permitted`; replaced under a new ID instead of restarted |
| The same, `cca restart` of a stateful instance | the same error; `m360-s-0` **came back as `m360-s-78b446d686`: the name is lost** |
| The same, but the namespace file removed by hand first | start fails at the next step: `10.71.39.8 has been allocated to 34358a9fd5, duplicate allocation is not allowed` |
| Machine powered off hard and back | **all 6 instances of the machine failed with `duplicate allocation` and were replaced**, new ones started 0.5 to 20 s after the last failure |
| Control: process ends, container started by the running agent | restarted in place, same ID |

**Root cause:** what a container holds in the network is known only in the memory of the agent process that started it.
- `cleanupCNIState` (runtime/containerd.go) reads `containerCNIStates`, filled only by `Start`. For a container of an earlier agent it does nothing and reports nothing, although both names follow from the instance ID.
- Two things stay behind, and each alone prevents the next start: the mounted namespace file `/var/run/netns/cca-<id>` (`os.Create` on it fails) and the address reservation in `/var/lib/cni/networks/`.
- `/var/run` is empty after a reboot, `/var/lib/cni` is not: hence the power-off case.
- A failed CNI setup cleans up, so the address case ends after one failure; but that failure already replaces the instance (`handleInstanceStartError`: `failed`). The namespace case never ends by itself, because
  the start fails before any cleanup.
- Also in the way of a simple fix: `teardownCNINetwork` returns early until this agent process has started a container (`cniNetwork` is nil) and ignores errors.

**Affected:** every start under an ID used before on a containerd node with a cluster network: crash restart, probe restart, restart and config change of a stateful instance, all instances after a power loss.
- **M356:** its aim is that a replacement keeps its ID. With the namespace left behind, that ID would fail at every attempt until the machine restarts (from the code). M360 has to be fixed before or with it.
- **Leak:** on cca-iso-ctrl 36 namespaces, 36 interfaces on `cca0` and 36 addresses for 7 containers. A machine has 253 addresses; once they are used up no container can start there (from the plugin's code, not run).
- Not affected, from the code: nerdctl and process runtimes, an orderly agent stop, setup containers (they use the machine's network).
- Why no testbed run showed it: they stop the agent in an orderly way, and `test/e2e/cluster_test.sh` deletes the namespaces between runs.
- From the code only: an agent killed between creating the namespace and the container leaves the same namespace behind.

**Consequence recorded separately (user, 2026-12-25): the six replacements after the power loss are a loss of identity, not a successful recovery.** The six
instances of cca-iso-worker-2 run under new IDs; their previous identities are gone, and that all six run does not restore them. A stateful
instance on that machine would have lost its name the same way.

**Also found on 2026-12-25:** NAT rules are a third leftover when the namespace goes first; the plugin's exit code proves neither success nor failure
(proposal). `m360-s-78b446d686`, which lost its name, keeps running although its service is scaled to 0: M356's bug 2 on a real cluster.

Acceptance criteria and decisions: the change's spec, tasks.md and design.md "To decide".

Related: M356 (an instance keeps its ID), M358 (its cluster checks kill the agent), M361 (what follows the failed start), M362. Evidence: `~/ccattler-handoff/m360/`.

Closed on 2026-12-28 by the user's decision. Released in v1.121.2-beta. Closing runs on abc7c256: Test 52286006940, full Deploy Testbed 52286042235 (eBPF, 51/0/0; `deploy-run:same-id-after-agent-crash` passed). Change: [container-network-release](openspec/changes/archive/2026-12-28-container-network-release/).
**Limits:** CI skips the network tests that need root; they last passed by hand on 2026-12-26. Power loss, a node without `iptables` and hanging plugins were checked on cca-iso only.
- **Extended by M376 (user, 2026-12-31):** the network release also removes the instance's own rules from the iptables variant that the node does not use now, with M360's proof of ownership and absence. A failure there is logged
  and does not hold up the release. Reason: M376, review finding F2. Details: design decision 10 of `container-egress-after-flush`.

### Phase 367 — A Restarted Container Cannot Be Reached for Half a Minute (M367, product bug)

Finding N1 of M356. Checklist: [tasks.md](openspec/changes/archive/2026-12-28-restarted-container-reachable/tasks.md). User, 2026-12-26: own milestone, fixed before M356's node-loss part (D9).

Closed on 2026-12-28 by the user's decision. Released in v1.121.2-beta. Closing runs on abc7c256: Test 52286006940, full Deploy Testbed 52286042235 (eBPF, 51/0/0; `deploy-run:same-id-after-agent-crash` also checks the MAC address and that both containers answer). Change: [restarted-container-reachable](openspec/changes/archive/2026-12-28-restarted-container-reachable/).
**Limits:** the full run exercised neither a check without an answer nor a record without a MAC address; for these the evidence is cca-iso (2026-12-26) and the unit tests.

### Phase 370 — A Restarted Agent Ends a Drain or a Disable (M370, product bug)

Found on 2026-12-26 while M368 was checked; older than M368. **Seen on cca-iso:** a disabled node was `alive` 6 s after its agent restarted. For a drained node known from the same code.
- **Cause:** `registerAgentNode` (`cmd/cca/command_agent.go`) writes the state `alive` without looking. The heartbeat (`PublishAliveState`) keeps `draining` and `disabled`.
- **Since M368** the evicted stateful instances of a drained node start again then too; before, their marks kept them stopped for ever.
- Proposal (2026-12-26): [node-administrative-state](openspec/changes/archive/2026-12-28-node-administrative-state/proposal.md), checklist in its [tasks.md](openspec/changes/archive/2026-12-28-node-administrative-state/tasks.md). It also covers M366 if the user agrees.
- The user: "A node that has been drained or disabled remains in that state across agent restart, machine reboot and heartbeat recovery. Only explicit `cca enable-node` readmission restores eligibility for new placements." Proposal only; no implementation before the go.

Closed on 2026-12-28 by the user's decision. Released in v1.121.2-beta. Closing runs: full Deploy Testbed 52145298232 on a628071a, and on abc7c256 Test 52286006940 and full Deploy Testbed 52286042235 (eBPF, 51/0/0); `deploy-run:disabled-node-after-agent-restart` passed in both full runs. Change: [node-administrative-state](openspec/changes/archive/2026-12-28-node-administrative-state/).
**Limit:** old and new servers together were not tested on a real cluster with several servers. Listed under M180.

### Phase 358 — Two Containers Can Use One Exclusive Volume (M358, product bug)

Filed on 2026-12-25 (user decision, proposal only), found while the deploy cluster's databases were given their ordinal names.

**Safety property (user):** exclusive volume ownership, not stable naming. At most one running container uses an exclusive volume. A successful
Deploy Testbed run is no evidence against this bug, also when the Redis name stays the same.

- **Seen (deploy cluster, v1.121.1-beta, 2026-12-24 UTC):** `cca restart` of a random-ID Redis, replaced by `redis-0` on the same machine. The
  new Redis had loaded the data at 21:56:55.553; the clients of the old one lost their connections at 21:56:55.578. For PostgreSQL the new
  server read the files at 22:02:50.665, and containerd reported the old container gone at 22:02:50.711. No damage was found.
- **From the code (also at 7c5c027e):** `executeReconciliationCycle` (agent/agent.go) starts missing instances first and removes the
  containers no longer wanted afterwards. With a new ID these are two different containers.
- **Risk:** two databases writing the same files can corrupt them; what the old one writes after the new one has read is lost.
- **Same ID, checked on 2026-12-25 by reading the code (user's question):** `cca restart redis-0` does not start a second container.
  `replaceOutdatedContainer` stops the old one in one cycle, a later cycle starts the new one, and one loop does both. If the old one
  is still running it is still listed, so the stop is repeated. A second container with the same ID is refused by containerd.
- **Weakness on that path:** `ContainerdRuntime.Stop` ignores every error, waits at most 10 s after the kill and reports success also when
  the container is still there. The protection comes from the list and the ID, not from a confirmed removal. The volume release
  relies on that result ("finished after the container is gone").
- **Contradicts:** the troubleshooting page (`website/operations/troubleshooting.md`, "Stateful instance has a random ID") recommends this
  restart and says the old instance stops first.
- **To decide with the user:** the volume-attachment spec's scenario "Hand-over to an instance on the same node" describes two running
  containers with one exclusive volume, and rollouts start the new instance first to avoid an outage (user decision). For a service with an
  exclusive volume the two cannot both hold.
- **Related, to decide whether here or separate:** without `termination_grace_period` a stop sends SIGKILL at once (`ContainerdRuntime.Stop`), so a
  database gets no clean shutdown. PostgreSQL's "not properly shut down" message has this cause too and does not prove the overlap.

- [x] Failing tests first, on ownership and not on names: at no time do two running containers use one exclusive volume. One case per way
  to a new ID on the same machine: restart, rollout, replacement after a failure or a lost machine, and the machine's return.
- [x] The same assertion for a restart under the same ID, also when the stop fails or takes too long.
- [x] The new container starts only after the old one is confirmed gone. If that cannot be confirmed, it waits and the reason is shown.
- [x] The runtime reports a stop that did not remove the container as failed; the volume is then not released.
- [x] Unchanged: shared volumes, and services without an exclusive volume, are still replaced without an outage.
- [x] Checked on a real cluster with timestamps of the old container's exit and the new one's start.

Related: M356 (random IDs after a loss), M357 (the wait before the start makes the interval without an instance longer). Evidence:
`~/ccattler-handoff/deploy-migration/`.

**Precision (user, 2026-12-25):** the replaced names are observed; the unsafe order is supported by reading the code; the exact time in which both
had the volume mounted is not measured and needs a direct regression test; PostgreSQL's message proves no overlap. The change's proposal
and tasks replace the checklist above.

Closed on 2026-12-28 by the user's decision. Released in v1.121.2-beta. Closing runs on abc7c256: Test 52286006940, full Deploy Testbed 52286042235 (eBPF, 51/0/0); both M358 checks passed. Change: [exclusive-volume-ownership](openspec/changes/archive/2026-12-28-exclusive-volume-ownership/).
**Closing measurement (cca-iso, v1.121.2-beta, nftables and eBPF, restart and rollout):** 8 replacements, 0 overlaps, every shutdown clean; 2.6 to 5.6 s without a container; table in tasks.md 5.4.
**Kept apart:** the hangs of 132 to 136 s with eBPF are M357, which stays open. The longer time without a container with eBPF than on 2026-12-25 is observed, its cause is not established.
**Limits:** the five accepted on 2026-12-25 ([report](openspec/changes/archive/2026-12-28-exclusive-volume-ownership/implementation-report.md)).

### Phase 368 — A Drained Stateful Instance Never Comes Back (M368, product bug)

Finding C2 of M356. Checklist: [tasks.md](openspec/changes/archive/2026-12-28-enable-node-ends-the-drain/tasks.md). User, 2026-12-26: own milestone, fixed before M356's node-loss part (D9).

Closed on 2026-12-28 by the user's decision. Released in v1.121.2-beta. Closing runs on abc7c256: Test 52286006940, full Deploy Testbed 52286042235 (eBPF, 51/0/0); it drains no node. Change: [enable-node-ends-the-drain](openspec/changes/archive/2026-12-28-enable-node-ends-the-drain/).
**Budget checked again on the released code (cca-iso):** three cases with `min_available 2` of 3, never fewer than 2 running, no extra stop; tasks.md 3.5.

### Phase 366 — Disabling a Dead Node Hides Its Failure (M366, product bug)

Found while checking the node-loss design of M356 (D9). The node-failure controller treats only `alive` and `unreachable` nodes: for a dead node that is `disabled` or `draining` it deletes `node_failure` of its instances, and a node that dies in one of these states is never marked. Checked with a probe on the controller alone (2026-12-26), not on a cluster.

- [x] 366.1 Proposal through OpenSpec: fixed within M370 (616beac7, released in v1.121.2-beta), design D3 of
  [node-administrative-state](openspec/changes/archive/2026-12-28-node-administrative-state/design.md); requirement "A dead node is seen as dead whatever
  was decided" in `openspec/specs/node-administration`.
- [x] 366.2 A drained or disabled node that dies: `TestDisabledNodeFailureIsSeen/*` (both commands, stateless and stateful). On cca-iso (2026-12-26) both states became
  `unreachable`, stateless instances were replaced, stateful ones waited.
- [x] 366.3 A node that is **already dead** and is then disabled or drained, the case this milestone is named after. Both gaps found on 2026-12-28 are covered:
  - **Which instance matters:** a stateless instance is normally replaced in the first pass after its node is marked failed, so a later command has nothing left to spoil. The ones at
    risk are those whose replacement is still held back: at most 11 are replaced in one pass, then the service's back-off holds the rest.
  - **Test:** `TestDisablingDeadNodeReplacesStateless/{disable,drain}`. It passes, and fails on the code before M370 (616beac7^) in both cases for the reported reason: the
    failure mark of the held-back instance is gone, and it is never replaced (3 of 4 run). The stateful case stays `TestDisablingDeadNodeKeepsFailure/*`.
  - **cca-iso, 2026-12-28 (UTC), v1.121.2-beta (`cca version` asked by the main session before the run; not in the logs):** 8 stateless instances and one stateful on each worker; both machines powered off without a shutdown at 13:19:49, both
    `unreachable` by 13:20:30, then `cca disable-node` for worker-1 and `cca drain` for worker-2.

    | | worker-1, disabled | worker-2, drained |
    |---|---|---|
    | state afterwards | `unreachable, disabled` | `unreachable, draining` |
    | stateless, not replaced yet at the command | 4 | 2 |
    | these were replaced at (first pass after the back-off) | 13:21:57 | 13:25:57 |
    | stateless running on ctrl at the end, also in containerd | 8 of 8 | 8 of 8 |
    | stateful (`m356-new-2`, `m356-new-0`) | waited, not replaced | waited, not replaced |
    | machine back, before `cca enable-node` | `alive, disabled`, runs again | `alive, draining`, `pending` |
    | after `cca enable-node` | running, same ID | running, same ID |

  - Evidence: `~/ccattler-handoff/m366-m374-2026-12-28/` (`dead.sh`, `run.log`, `wait.log`, `back.log`).
- [x] 366.4 `code-reviewer` on the new test, which the main session wrote; then the user's review of the evidence and the decision to close.
  - **Round 1, 2026-12-28, on 617831ad: approved, no Critical, High or Medium finding** (correctness and patterns, with data structures and algorithms). The risky state is real and asserted; the same with the
    production limit of 11 and 26 instances gives 26 of 26 now and 24 of 26 on 616beac7^. Ported there, the test fails 3 of 3 for the lost instance. Four broken versions of today's code are caught, one of them
    only by this test. 10 of 10 plain and 10 of 10 with `-race`; the stateful and drain tests are unchanged and pass.
  - Three phrases of 366.3 went beyond the logs; corrected here. Known: on a machine too slow to finish the check within the real 10 s back-off the test could fail falsely, never pass falsely.
  - **Codex, 2026-12-28, on 617831ad only (diff against its parent, separate checkout): approve, no material finding.** It read the code and the evidence text and ran no tests. An earlier run had by mistake reviewed
    the uncommitted text of the working tree and does not count; the user allowed this second one.
  - The user decided to close it on 2026-12-28.
  - Output: `m366-review-output.txt` and `m366-codex.txt` in `~/ccattler-handoff/m366-m374-2026-12-28/`.

Closed on 2026-12-28 by the user's decision. **The fix shipped in v1.121.2-beta** as part of M370 (616beac7); the test (617831ad) and the cluster evidence came after the release and change no product code.
**The stateless cases that were missing are covered:** node dead first, then `cca disable-node`, and node dead first, then `cca drain`, each by the regression test and on cca-iso with the released version. 16 of 16 stateless
instances were replaced, 6 of them still held back when the command came; both stateful instances waited and returned under their IDs.
**Reviews of 617831ad:** `code-reviewer` approved with tests run on old, current and four broken versions of the code; Codex approved the commit against its parent, no material finding, no tests run by it.
**Limits:** no Deploy Testbed or E2E run contains these two orders; the new test passed in CI after the closing (Test 52311421116 on 1fa86ba7).

### Phase 374 — An Instance Stays Stuck When the Agent Stops While Starting Its Container (M374, product bug)

Filed on 2026-12-27 by the user's decision, found during M373's cluster tests. Older than M373 and independent of it.
- **Seen (cca-iso-worker-1, about 20 agent restarts within half an hour, some with the build before M373's nftables change):** three instances stayed
  `pending` until the machine was shut down: `m356-new-2`, `redis-0` (stateful), `m373steady-e36ae46adc`. The agent tried again
  every few seconds: "failed to start …: a process still lives in /var/run/netns/cca-…". In each network namespace was one `runc init` process,
  started at a moment when the agent stopped; for `m356-new-2` the stopping agent logged "create task: context canceled".
- **From the code:** `runtime/network_release.go` refuses to release a namespace in which a process lives (M360, on purpose). Nothing ends a
  process that a cancelled container start left behind.
- **Reproduced (cca-iso, v1.121.2-beta, 2026-12-28):** in the third of 3 rounds with an orderly stop, and in the third of 3 with SIGKILL. containerd knows neither container nor task; runc still has
  its state (`created`). Ending the process alone is not enough: the next start fails and the instance loses its ID. Details: the change.
- **Evidence:** the log excerpt is in the main session's scratchpad only (`iso2/orphan-runc-init.txt`); what matters from it is above. The three
  processes ended with the machine's shutdown.
- [x] Reproduced with one stop, and with one kill, at the moment a container is created. The regression tests are tasks 1.2 to 1.4 of the change.
- [x] Decided (user, 2026-12-28): both, only on affirmative proof that the container never started; unknown means keep and report. The question was: finish or undo a container start before the agent ends, remove the leftover at the next start, or both, without weakening M360's rule for
  processes that are not provably ours.

Related: M360 (network release), M367 (restarted containers), M364 (one owner for an instance's lifecycle).

Closed on 2026-12-29 by the user's decision. Released in v1.121.3-beta. Closing runs on 3006d822: Test 52395039551, full Deploy Testbed 52395119060 (51/0/0). Change: [interrupted-start-leaves-nothing](openspec/changes/archive/2026-12-29-interrupted-start-leaves-nothing/).
**Runs of v1.121.3-beta, all passed:** on the tag (ae599ed4) Release 52490943600 and Install Script Test 52490943610, published on 2026-12-29 with 23 files; on 98946dc5 (closing, documentation only) Test 52490943655,
CodeQL 52490943666, Trivy 52490943555, Pages 52490943656.
**On cca-iso, 30 stops and 30 kills during starts each:** v1.121.2-beta left 6 and 7 instances stuck, and one more lost its ID; the new build 0 and 2.
**Limits:**
- An agent killed after the mark's withdrawal and before the workload's start (17 to 97 ms) leaves a container that is kept and reported until a person acts: the 2 above.
- A paused container waits for a person. nerdctl still removes a created container without proof, as before. Setup steps are M378.
- No test holds that `writeFileDurably` syncs the file itself. That the waiting reason shows in the instance list was seen only in simulated tests.

### Phase 375 — An Extra Address on `lo` Cuts a Node Off from Containers on Other Nodes (M375, product bug)

Filed on 2026-12-27 by the user's decision, found during M373's cluster tests. Older than M373 and independent of it.
- **Seen (cca-iso-worker-1):** with `10.9.9.1/32` on `lo`, `ip route get` to a container on another node gives `src 10.9.9.1`, and the connection
  gets no answer. Without it, or with the address on the network card, the source is the node's address and the container answers. The E2E check
  `deploy-run:network-before-init` failed because of it.
- **From the code:** `executeIPRouteReplaceOnlink` (`agent/vxlan.go`) adds the routes to other nodes without `src`, and `cca-vxlan0` has no
  address of its own, so the kernel takes the first global address it finds, `lo` first. Masquerading chooses the same way (measured 2026-12-29).
- **Wider than filed (measured 2026-12-29, two simulated nodes):** containers on the node are cut off too, directly and through service addresses, and an
  address on a network card that comes before the node's own does the same. `src` in the route repairs only the node's own direct connections. Table: the change's design.
- **Who has this:** servers with a loopback address for routing protocols, anycast or a load balancer.
- [x] A regression test first: a second address on `lo`, containers and service addresses on another node answer. `TestOverlayAnswersWithExtraAddress` and the testbed check `deploy-run:extra-node-address`, both recorded failing without the fix.
- [x] Decide the source address (user, 2026-12-29): the first address of the node's subnet on `cca-vxlan0`; containers then see it as the client instead of the node's address. The nerdctl handling is part of this milestone.
- [x] The Test workflow and a full Deploy Testbed run, with the new check, pass on the committed SHA. On ecdded5c Test passed and Deploy Testbed failed: the check asked from an instance without a container (task 3.7). Checklist: the change's `tasks.md`.
- **Accepted exception to the duplication rule (user, 2026-12-29):** about 22 lines of test-only setup exist twice, `startOverlayNamespace` in `agent/vxlan_overlay_linux_test.go` and `startInNamespace` in
  `network/service_traffic_net_linux_test.go`. Reason: a shared test package only for them would widen the fix and add an abstraction that may not be worth it. It covers these two places only. Revisit when the setup gets another user or the two copies drift apart.
  **Ended by M376 (user, 2026-12-31):** the setup got a third user, so all of them now use one helper in `runtime/egresstest`.

Closed on 2026-12-29 by the user's decision. Released in v1.121.4-beta. Closing runs on 9c6fc400: Test 52557262337, full Deploy Testbed 52557333862 (eBPF, 51/0/0), E2E 52557262334 (nftables). Change: [overlay-source-address](openspec/changes/archive/2026-12-29-overlay-source-address/).
**Limits:**
- Containers see the other node's tunnel address as the client, no longer its own address (accepted by the user).
- The service address on an eBPF node fails for about 6 s after its agent is killed, the same with v1.121.3-beta; not filed.
- The testbed check does not cover nerdctl nodes; tested by hand on cca-iso. The other limits are at the end of the change's `tasks.md`.

### Phase 379 — An Instance Is Shown as Running While It Has No Container (M379, product bug)

Filed on 2026-12-29 by the user's decision, found while diagnosing Deploy Testbed run 52538289649 (M375). Not caused by M375, which does not touch this code; not tried with an earlier release.
- **Seen (cca-deploy-worker-1):** the agent was restarted at 14:20:04 while a 75 s init step of another instance was running. `c4fa9a9377` was shown as `running` with its old address
  until it was started again at 14:21:21; its network namespace did not exist (looked at 14:21:12).
- **Reproduced (cca-iso-worker-1, eBPF, 2026-12-29):** an agent restart while an instance's 60 s init step runs; a second instance, whose own init step had ended before, was shown as `running` without a
  network namespace in both looks, 25 s apart. Instances without init steps were shown the same way right after the restart, but were started within seconds, because they come first.
- **From the code:** a stopping agent stops all containers (`StopAllWorkloads`, `agent/instance_stop.go`) and writes no instance state. The next agent handles its instances one after another in one cycle, so
  the old state stays until an instance's turn comes.
- **More than a wrong display, from the code only:** `buildDesiredEndpoints` (`controllers/endpoint.go`) makes a service target of every instance whose state is `running` and that has an address. Without a readiness
  probe, the service address therefore goes on choosing an instance that has no container.
- **Effect on service traffic, reproduced (cca-iso, v1.121.4-beta's product code, nftables, 2026-12-29):** two services, one instance each on worker-1 and worker-2, 10 new connections a second to each service address for
  62 s from two other nodes, while worker-1's agent was stopped or restarted. A failed connection waited for its time limit of 2 s, it was not refused.

  | worker-1's agent | without a readiness probe, failed | with one (`tcp`, every 3 s), failed | how long |
  |---|---|---|---|
  | restarted while another instance's 45 s init step ran | 522 of 1215 | 559 of 1215 | about half of all connections, from the restart to the end of the measurement |
  | restarted, no init step in progress | 156 of 1212 | 144 of 1212 | about half of them, for about 15 s |
  | killed, with such an init step | 0 of 1216 | 0 of 1216 | the containers go on running |
- **A readiness probe does not help, from the code:** the old `ready` result stays, because probes start only after the agent's first cycle (`Run`, `agent/agent.go`; see M359) and only a new start deletes the result.
- **So every orderly agent restart, an upgrade of a node too, breaks connections** to services that have running instances elsewhere. The code involved did not change in v1.121.4-beta.
- **Not checked:** iptables and eBPF, a machine restart, the release before, rollouts that count such an instance as running.
- [x] A regression test first: agent restarted while an init step runs, a second instance without a container is not shown as `running`. `TestStoppingAgentLeavesServicesFirst` and the tests in `agent/outdated_state_test.go`, recorded failing without the fix.
- [x] Reproduce the effect on service traffic (2026-12-29, above).
- [x] A second regression test: while the agent stops and until an instance runs again, its address is no service target, with and without a readiness probe. The same tests and the testbed check `deploy-run:agent-restart-traffic`, recorded failing with v1.121.4-beta.
- Checklist from here on: the change's `tasks.md`.
- [x] Decided with the user (2026-12-29): both. The new agent corrects the state of all its instances before it starts any, and the stopping agent takes them out of service first. M359 alone would shorten the time, not remove the wrong state.

Related: M359 (a setup step holds up the machine), M364 (one owner for an instance's lifecycle), M375 (its testbed check). Evidence: `~/ccattler-handoff/m375-2026-12-29/check-fix/`, `~/ccattler-handoff/m379-2026-12-29/`.

Closed on 2026-12-30 by the user's decision. Released in v1.121.5-beta. Closing runs on d6401ad1: Test 52791175560, full Deploy Testbed 52828894099 (51/0/0), E2E 52791175638.
Change: [orderly-stop-leaves-service-traffic](openspec/changes/archive/2026-12-30-orderly-stop-leaves-service-traffic/). Its known limits are in its `design.md` and `tasks.md`; found on the way and filed: M380, M381, M382, M383.

### Phase 376 — After a Firewall Flush, Containers Cannot Reach Machines Outside the Cluster (M376, product bug)

Filed on 2026-12-28 by the user's decision, found during M373's flush test. Older than M373 and independent of it.
- **Seen (cca-iso-worker-1, 2026-12-27):** after `iptables -t nat -F` and `iptables -F`, and also after `nft flush ruleset` with the nftables data plane, a
  running container reached services and containers on other nodes again within about 2 s, but not `192.168.126.1:5000`, which it had reached before.
- **Cause:** the container network plugin (CNI) writes a masquerade chain per container (`CNI-...`) when the container's network is set up. A flush
  removes these rules, and no pass of the agent looks for them.
- **Measured (cca-iso, 2026-12-30, build with M379):** the same on all three data planes, eBPF too: 5 and 25 s after `nft flush ruleset` a running container does
  not reach the outside. It still reaches containers on other nodes, but these see its own address instead of the node's tunnel address (M375).
  An orderly agent restart brings the rules back, because it starts every container again; an agent that was killed and comes back does not.
- **Tried by hand on all three nodes:** one rule, `POSTROUTING -s <node subnet> ! -d <node subnet> -j MASQUERADE`, restores both. Evidence:
  `~/ccattler-handoff/m376-2026-12-30/results.md`.
- **Decided by the user (2026-12-30):** one masquerade rule of CCattler's own for each container subnet of the node, checked every second with every data plane
  (a loop of its own, design decision 7). The plugin's rules stay. Checklist: [tasks.md](openspec/changes/archive/2027-01-01-container-egress-after-flush/tasks.md) of the change.
- **Depends on M360's network release (user, 2026-12-31, design decision 10):** review round 1 found that after a switch of the iptables variant the containers' old rules in the other variant keep the
  node's rule from being written. Rules of removed containers no longer count; for instances that restart under the same ID, M360's release now also removes their own rules from the variant not in use.

Related: M373 (shared rules come back), M360 (which network rules of a container are ours).

Closed on 2027-01-01 by the user's decision. Released in v1.121.6-beta. Closing runs: Test 52979438539 (3c4d15ce), Test 53050043002 and full Deploy Testbed 53050112752 (fda52462; 51/0/0). E2E Cluster Test 53050042878 failed on `deploy-run:extra-node-address`, an older product defect, filed as M384.
Change: [container-egress-after-flush](openspec/changes/archive/2027-01-01-container-egress-after-flush/).

### Phase 381 — Stopping an Instance Holds Up All Work on Its Machine (M381, product bug)

Filed on 2026-12-30 by the user's decision, found during M379's checks on cca-iso. Not caused by M379. The same effect as M359, with another cause.
- **Seen (cca-iso-worker-2, 2026-12-30):** Airflow's `worker` (`termination_grace_period 600s`) failed its liveness probe for the fifth time at 09:08:38 UTC and was stopped. Its process did not end: Celery still showed it as active at
  09:13:25. `agent-restart-traffic-da15f0daf7`, placed on the machine at 09:09:18, had not been started when it was scaled away at 09:12:21. The wait was ended by hand (`kill -9` on the Celery process).
- **Seen again (2026-12-30, 15:02 UTC, same machine and service):** the probe failed after a reboot of the machine with Airflow's Redis. `agent-restart-traffic`, placed there at 15:05:32, was not started in 3 minutes.
- **Seen again (2026-12-31, Deploy Testbed run 52979477254, which failed on it):** Celery lost Redis in the node-failure check, failed its probe five times and was stopped at 14:24:35 UTC. It did not exit, and its replacement, placed on
  the same machine at 14:24:35, stayed `pending` without a reason until the 600 s were over (started 14:34:37). M376 needs a passing full run, which this bug can fail again.
- **From the code:** `executeReconciliationCycle` (`agent/agent.go`) calls `cleanupUndesiredInstance` for one instance after another, and `stopInstanceWithGracePeriod` (`agent/instance_stop.go`) returns only when the process has ended
  or its stop period is over. Until then the machine starts and stops nothing else. Restarts in place (`stopAndConfirm`) wait in the same way.
- **How long:** the service's `termination_grace_period`, up to 24 h; 30 s for an instance with an exclusive volume and no period of its own; without either the instance is killed at once. Several such stops add up.
- **Who is affected:** every machine with a service that needs long to stop, at an update, a scale-down, an eviction or a failed liveness probe. `examples/airflow.cca` uses 600 s.
- Reproduced on 2026-12-31 (d9a52b38, agent test harness, stop period 6 s): others wait 6.0 s, at a replacement and at a restart in place. The checklist is the change's `tasks.md`.
- Decided by the user (2026-12-30): a milestone of its own, distinct from M359, unless the investigation shows the same root cause and that it belongs in M359's scope.
- Investigated on 2026-12-31: the same kind of fault as M359 (the agent's loop waits), at another place and with other rules; proposed as a separate change. Where long stops run is decision 1 of its design. M358's rule stays: nothing that uses an exclusive volume starts before the container that holds it is confirmed gone.

Related: M359 (a setup step holds up the machine), M364 (one owner for an instance's lifecycle), M358 (stop periods and volumes). Evidence: M379's `tasks.md`, 3.2; `~/ccattler-handoff/m379-2026-12-30/d-overload2.txt`.

Closed on 2027-01-01 by the user's decision. Released in v1.121.6-beta. Closing runs on fda52462: Test 53050043002, full Deploy Testbed 53050112752 (51/0/0). E2E Cluster Test 53050042878 failed on `deploy-run:extra-node-address`, an older product defect, filed as M384.
Change: [stops-run-beside-the-loop](openspec/changes/archive/2027-01-01-stops-run-beside-the-loop/). Its known limits are in its `design.md` and `tasks.md`.

### Phase 384 — A Container Gets No Answer When a Service Address Picks the Container Itself (M384, product bug)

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

Closed on 2027-01-01 by the user's decision. Released in v1.121.7-beta. Closing runs: Test 53147379412 and E2E Cluster Test 53150619856 (98c3bd7f), full Deploy Testbed 53151803333 (0c6959b0, the same product code; 51/0/0). Test 53151803824 on 0c6959b0 failed in a timing test of M376, recorded as a test bug.
Change: [container-reaches-itself](openspec/changes/archive/2027-01-01-container-reaches-itself/).

### Phase 210 — Job Secret Isolation Fix (M210)

Released v1.78.0-beta. The one unticked item is a scope note; user decision 2026-11-30: no milestone of its own, it
is carried into M181's design (item there). Ticked as placed and moved to the archive on 2026-12-20.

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
- [x] Not in scope (recorded): the service identity fact stays node-writable (`observed/instance/{id}/service`, compromised node) until M181 — placed: Phase 181 carries it as its second item (checked 2026-12-20)

### Backlog

- [x] Load test: 200 nodes, 5000 workloads synthetic benchmark — covered by M125 (Scale Benchmark Refresh)
- [x] Separate controller intent from `observed/instance/*` via `derived/` markers (extends M64 drain pattern)
- [x] VS Code extension: DSL syntax highlighting for `.cca` files

### Milestones

| Milestone | Phases | Demo |
|-----------|--------|------|
| M1 — State machine | 0–4 | Apply config, see facts reconcile in the store |
| M2 — Single machine | 5 | CLI → parser → store → reconciler → running container |
| M3 — Distributed | 6 | 10 instances spread across 3 nodes |
| M4 — Networking | 7 | Services reachable by name, traffic balances |
| M5 — Storage | 8 | Persistent volumes survive node moves |
| M6 — Resilient | 9 | Kill anything, cluster converges |
| M7 — Smart | 10 | Autoscaling, rolling deploys, placement policies |
| M8 — Secure | 11 | mTLS, RBAC+ABAC, secrets, audit |
| M9 — Multi-tenant | 12 | Tenant isolation, quotas, fair scheduling, policy gates |
| M10 — Production | 13 | Observability, HA control plane, extensibility |
| M11 — Correctness | 14 | Store idempotency, atomic txns, watch safety, controller resilience |
| M12 — Distributed State | 15 | EtcdStore implementation, CLI `--store etcd`, key prefix isolation, integration tests |
| M13 — Multi-Process | 16 | Separate server + agent processes, shared etcd, multi-host ready |
| M14 — Init & Observability | 17 | Init step lifecycle, telemetry collection, `cca top`, runtime Exec |
| M15 — Probes & Readiness | 18 | Startup/liveness/readiness probes, readiness-gated endpoints |
| M16 — Remote Management | 19 | Container default, MCP server with guardrails, auto-logging hook |
| M17 — Multi-Host Server | 20 | `cca server --listen 0.0.0.0:9770 --tls` serves mTLS API to remote agents |
| M18 — VIP Data Plane | 21 | `curl http://10.200.0.1:80` round-robins across containers on multiple hosts |
| M19 — Node Enrollment | 22 | `cca token create` → `cca join` → agent auto-discovers certs and runs |
| M20 — Service Networking | 23 | `curl -H "Host: web" http://node:80` round-robins via proxy, DNS resolves VIPs, require/prefer/restrict/accept placement |
| M21 — CLI & UX | 24 | `cca describe web` shows full resource detail, `cca events --follow` streams live, `cca diff` previews changes, colored tables |
| M22 — Observability | 25 | `/metrics` serves Prometheus, structured JSON logs, `cca logs web --follow`, `/healthz`, Grafana dashboards |
| M23 — P0 Correctness | 26 | Runtime observation authoritative, no 127.0.0.1 fallback, watch overflow resync, init restart-safe, probes decoupled, race-safe |
| M24 — Storage Resilience | 27 | Volume migrates to new node on failure, snapshots before migration, `cca top volumes`, online resize |
| M25 — Identity DSL | 28 | `cloud_identity` and `credential_broker` DSL blocks, compiler emits identity facts, key functions and scan prefixes |
| M26 — OIDC Infrastructure | 29 | ECDSA signing key, `MintWorkloadToken` JWT issuer, `/.well-known/openid-configuration` and `/oidc/jwks` endpoints |
| M27 — Cloud Adapters | 30 | `ExchangeToken` interface, AWS STS / GCP STS / Azure adapters, AES-256-GCM credential store |
| M28 — Credential Broker | 31 | Broker controller issues/refreshes/revokes credentials, proactive TTL refresh, garbage collection |
| M29 — Agent Credentials | 32 | `CredentialProvider` interface, materialize/refresh/cleanup files, AWS/GCP/Azure formats, token projection |
| M30 — Identity RBAC & CLI | 33 | `credential-broker` RBAC role, audit trail, `cca get/describe cloud-identities`, lifecycle + e2e tests |
| M31 — API HA | 34 | Multiple stateless API replicas behind load balancer, controllers leader-elected separately |
| M31a — Correctness II | 35a | Transaction snapshot CAS, derived/ prefix, init dual authority resolved, etcd Put simplified |
| M32 — Cloud Controller | 35 | `cca server --cloud-provider aws` manages node lifecycle, `expose external 443 http` creates cloud LBs, VPC routes auto-programmed |
| M33 — Correctness III | 36 | etcd WithPrevKV, EventProjector from committed state, ExecInit runtime isolation, multi-port endpoints, agent sub-reconciler extraction |
| M34 — Runtime Stats | 37 | `Runtime.Stats()` returns actual CPU/memory per workload, agent telemetry uses live stats instead of desired-state estimates |
| M35 — Project Hardening | 38 | Makefile, golangci-lint, CI test workflow, benchmarks, security/tenant/cloud tests, fuzz tests, structured errors |
| M36 — Scale-to-Zero | 39 | KEDA-like HTTP activation proxy, `min 0` autoscaling, request buffering during cold start, event-driven activation signals |
| M36a — Audit & Hardening | 39a | Security validation, DoS protection, error handling, metrics, caching, graceful shutdown, integration test |
| M37 — System Design Patterns | 40 | Circuit breaker, rate limiter, least-connections LB, bulkhead, tracing, response cache, DLQ, CDC stream |
| M38 — Algorithms | 41 | Min-heap scheduler, binary search extraction, trie prefix scan, topological sort, cycle detection |
| M39 — Store Correctness | 42 | StartRevision watch replay, EventCompacted, event history buffer, 12 conformance tests proving gap-free observation |
| M40 — Truth & Reconciliation | 43 | Deterministic plans (sorted commits + sorted map iterations), write domain enforcement (enforceWriteDomain + Prometheus metric), key ownership matrix (16 controllers + 12 non-controller writers) |
| M41 — Agent Decomposition | 44 | ProbeScheduler + NodeReporter + DataPlaneReconciler extracted from Agent, 15 runtime conformance tests + 7 failure matrix tests across Simulator and Process runtimes |
| M42 — Security Audit | 45 | Formal threat model (10 categories), command exec audit (image validation, metachar rejection, env key validation), secret leakage audit (API prefix denylist, cert permissions), etcd TLS audit (TLSConfig, CLI flags, scheme validation) |
| M43 — Complexity Audit | 46 | Audited 17 controllers + runner; removed O(n²) dead code in InstanceController; replaced 11 full fact-store scans with FactsWithPrefix binary search across 6 controllers + SDK; merged redundant prefix scans in credential broker + cloud controllers; runner early-exit on txn cap |
| M44 — Load Test | 47 | 5-phase synthetic cluster load test (50 nodes, 1K→1.5K workloads): deploy convergence, placement verification, node failure recovery, scale-up, store verification; runner exponential backoff with jitter, configurable input-key guards |
| M45 — Operations | 48 | Gate G complete: trace propagation in controller/agent/store, disaster recovery runbook, all ops items resolved |
| M46 — Release Hardening | 49 | Gate H complete: fuzz tests (store/scheduler/compiler), govulncheck CI, reproducible builds, release smoke test, chaos matrix, formal invariants, doc cross-check |
| M47 — DSL Templating | 51 | Gate I complete: text/template + Sprig rendering, values file layering, --set/--set-from-env, --dry-run, cca render/diff, validation, examples |
| M48 — Anti-Pattern Remediation | 50 | God Object split (main.go → per-command files), dead code audit, magic numbers → constants, spaghetti extraction, deduplication, typed enums |
| M49 — CI Fix | 49b | Skip container integration test in -short mode, bump Go 1.26.6 + grpc v1.83.1 to resolve 7 govulncheck findings |
| M55 — CLI Acceptance Tests | 57 | Build `cca` binary once via TestMain, 22 subprocess tests (17 standalone + 5 server-dependent) covering apply/diff/render/scale/get/status/version/completion, assert stdout/stderr/exit code |
| M56 — ABAC Condition Engine | 58 | `policy team-isolation { allow service.update when subject.team == resource.team }` — dynamic condition evaluation on every API request |
| M57 — Tenant Visibility | 59 | `cca get services` returns only services the authenticated tenant owns; platform sees all |
| M58 — Network Policy Enforcement | 60 | `allow frontend/web -> payments/checkout port 443` generates real nftables rules on each node |
| M59 — Service Groups | 61 | `group frontend { process proxy; process web; share network }` co-schedules on same node with shared network namespace |
| M60 — Vertical Autoscaling | 62 | P95 sliding-window recommendation, asymmetric stabilization (60s up/5m down), Runtime.Resize, agent effective/ resource detection with live resize or stop+restart fallback |
| M61 — Cloud Provider APIs | 63 | KMS envelope encryption (KeyProvider + 4 providers), SecretStore/CredentialStore refactored to per-secret DEKs, key rotation, `cca secret` CLI + API. Real AWS SDK v2 (EC2, ELBv2 NLB, VPC routes, STS, KMS) + GCP Cloud SDK (Compute, Cloud KMS, Workload Identity Federation STS). Agent KMS decryption at materialization time (`--kms-provider`/`--kms-key`). |
| M62 — Production Hardening | 64 | 3-VM cluster on testbed-100.43, install scripts, Ansible deployment, Zabbix + Java app e2e test, CI nightly |
| M63 — Placement & Tenant Tests | 65 | 12-scenario e2e test: require/prefer/restrict/accept/zone-spread/architecture + tenant quota ALLOW/DENY |
| M64 — Node Drain & Disable/Enable | 64 | `cca drain node-2` gracefully evicts workloads, `cca disable-node/enable-node` toggles scheduling eligibility, DrainController rate-limits eviction |
| M65 — Disruption Budgets | 65 | `disruption { min_available 3 }` as safety ceiling for drain + rolling update, never drops below minimum |
| M66 — Stateful Workloads | 66 | Ordinal instance IDs (`postgres-0/1/2`), ordered startup, reverse scale-down, per-ordinal volumes, stable DNS |
| M67 — Production Readiness Validation | 67 | Controller isolation, HA resilience (etcd down, split-brain, disaster recovery, storage failure, rolling upgrade), chaos benchmark at 100/1K/5K scale, autoscaler oscillation, security evidence, runtime edge cases (OOM, image pull, graceful shutdown), observability audit trail, API stability fixtures, ecosystem SDK plugin test, `cca readiness` report |
| M68 — Scheduler Scale | 68 | NodeCapacityCache, batch placement, hot-path fixes, 200n/5000i benchmark (28× faster), 200-node load test |
| M69 — Node Runtime Inspection | 69 | Agent debug API, `cca node-inspect`, `cca agent debug`, `cca exec`, `cca images list/pull` |
| M70 — Transaction Budgeting | 70 | Runner caps transactions at 128 ops, FailureController batches replacements (10/cycle), NodeFailureController batches instance changes (50/cycle), MemoryStore enforces etcd limit, chaos benchmarks converge at 50+ node scale |
| M71 — Post-Review Correctness | 71 | Runner rejects (not truncates) oversized change sets, drain cap (10/cycle), heartbeat N² fix, leader CAS fencing, agent skips failed instances, drain readiness moved to derived/, watch compaction resilience |
| M72 — Correctness II | 72 | Controller budget alignment (all ≤60 changes/cycle), HA runner awaits shutdown, agent watch retry loop, endpoint watches derived/, duplicate-key validation, heartbeat parse warning |
| M73 — Derived Failure Markers | 73 | Failure/node-failure writes moved to `derived/instance/`, runner input key guards scoped to write domain, loadtest converges at 50+ nodes |
| M74 — Atomic Change Groups | 74 | Group-aware `takeWholeGroups` prevents budget truncation from splitting multi-key ops, stateful marker cleanup on ordinal reuse, ReadInstance API consistency, watch context leak fix, loadtest convergence verified |
| M75 — Post-Review Correctness III | 75 | VIP DNS deletion atomic, agent skips NodeUnreachable in PublishAliveState, oversized group hard error, telemetry prefix separation, independent heartbeat goroutine |
| M76 — Correctness IV | 76 | Atomic liveness CAS, storage intent/executor, event projector per-prefix reconnect, heartbeat stress test |
| M77 — Correctness V | 77 | Storage retry on provider failure, per-type pending keys, revision-aware projector reconnect, cloud post-commit |
| M78 — Capacity State Machine | 78 | Durable capacity requests, scheduler unplaced-demand signaling, autoscaler post-commit pattern, constraint-aware provisioning |

| M87 — Fair Allocation, Gap Markers & DeltaController | 87 | Fair allocation in InstanceController (arithmetic base+remainder, no alphabetical starvation), event projector gap markers on compaction/overflow, DeltaController interface with delta buffer coalescing and overflow fallback |
| M88 — Command Directive & Airflow Deployment | 88 | `command` DSL directive for container CMD override (parser→compiler→fact→agent→container runtime), shell metacharacter detection wraps in `sh -c`, Airflow CeleryExecutor multi-component example (postgres, redis, webserver, scheduler, worker) |
| M89 — Template Conventions & Auto-Loading Values | 89 | `.ccv` extension for values files, `<name>/values.ccv` auto-loaded as defaults for `<name>.cca` templates, directory convention (template + same-name subdirectory for values), Airflow + API template examples, `airflow.home.arpa` TLS domain, precedence: auto-loaded < `--values` < `--set` < `--set-from-env` |
| M90 — Deploy Testbed & Doc Cleanup | 90 | Replace Java with Airflow across all deploy targets (E2E, Ansible, Lima), rename `.ccattler` → `.cca` in deploy/test files, website docs updated to `.cca` extension, release bookkeeping script (`scripts/release.sh`), e2e Airflow workload |
| M91 — Networking Docs & Data Plane Plan | 91 | Document networking architecture with honest trade-offs (iptables linear scaling, comparison table vs kube-proxy/IPVS), plan nftables `DataPlaneProvider` with O(1) hash set lookups |
| M92 — Secret Materialization | 92 | Secrets bind-mounted as files at `/run/cca-secrets/{name}` via ConfigFiles (no curl/wget dependency), `cca-secret` helper reads local files, bash in ExecInit for POSIX compatibility, Airflow entrypoint fix |
| M93 — Rolling Updates & Rollback Docs | 93 | Rolling updates guide (`website/guides/rolling-updates.md`), rollback documentation (automatic threshold-3 + manual re-apply), disruption budget interaction, `rolling-update.cca` example, website examples/guides index updated |
| M94 — E2E Workload Selection & Caddy Proxy | 94 | Manifest-driven workload deployment (`.workload` files), `--workload` flag for `cluster_test.sh` (comma-separated or `all`), `--list-workloads`, `--clear-workloads` for agent-reconciled cleanup, Caddy reverse proxy auto-config on testbed host (192.168.100.43), GitHub workflow dispatch with workload/binary selector |
| M95 — K8s Comparison & Deploy Fixes | 95 | Kubernetes production tooling comparison page (K9s, Argo CD, KEDA, Karpenter, Istio, Secrets Store CSI, Kyverno, Prometheus, Jaeger mapped to CCattler equivalents), Caddy deploy-only (skip test env), IPv4 preference for image pulls, secret master key path fix, deploy workflow workload selector |
| M96 — Container DNS & Agent Livelock Fix | 96 | DNS domain shortened from `ccattler.local` to `cca.local`, `--dns-search cca.local` auto-injected so containers resolve bare service names, `nerdctl stats`/`inspect` commands use 10s context timeout to prevent agent livelock when containers exit mid-collection, `Start()` detects exited containers and restarts them, health check script updated for dynamic service verification via API |
| M97 — dnsmasq Domain-Scoped Forwarding | 97 | Fix dnsmasq config to use domain-scoped forwarding (`server=/cca.local/...`) instead of unscoped `server=...#15353` — prevents CCattler DNS from racing the gateway on external queries like Docker Hub, fixing image pull DNS failures on deploy. Kill nerdctl process group on timeout via `Setpgid` + `Kill(-pid, SIGKILL)` + `WaitDelay` to fix agent livelock from stuck containerd I/O. Disable IPv6 via sysctl instead of gai.conf (Go DNS resolver ignores gai.conf). |
| M98 — Connection Block & Credential Probe | 98 | Top-level `connection` DSL block (driver, user, secret, host, port, database) compiles to JSON facts, service-level `connection` reference mounts assembled URL as secret file, credential probe init step TCP-dials named connection before container start (catches password mismatches vs stale persistent volumes), agent `materializeConnectionFiles` + `assembleConnectionURL` + `buildConnectionURL`, `parseConnectionJSON` for fact-to-struct, Airflow `_CMD` fix (wrap in `bash -c` for `shlex.split` compatibility), design doc, demo recording guide, 13 new parser/compiler tests |
| M99 — JSON API Error Responses | 99 | Replace all `http.Error()` (plain text) with `writeJSONError()` across API server (49), agent debug API (15), agent secret API (8), rate limiter (1), server auth (2) — every error response returns `Content-Type: application/json` with `{"error":"message"}`. CLI `checkAPIResponseStatus()` helper validates HTTP status before `json.Decode` at all 10 call sites, preventing `invalid character` decode crashes on auth/rate-limit errors. |
| M100 — User Authentication & `cca login` | 100 | `UserTokenIssuer` mints ES256 JWTs for human users (wraps WorkloadTokenIssuer signing key), `OIDCDiscoveryClient` fetches and caches external IdP JWKS for external OIDC auth, server authenticator chain: mTLS → ExternalOIDC (--oidc-issuer) → InternalJWT → LocalToken, new server flags (--oidc-issuer, --oidc-client-id, --oidc-claim-team), user management API (POST/GET/DELETE /api/user, POST /api/user/token, GET /api/auth/whoami, GET /api/auth/oidc-config), admin CLI (cca user create/token/list/delete), login CLI (cca login/logout/whoami), credential loading priority ($CCA_TOKEN → ~/.ccattler/credentials.json → local-token), 8-hour default TTL |
| M101 — Bearer Auth Chain Fix | 101 | `BearerTokenAuthenticator` now skips non-JWT tokens (hex local-tokens) instead of rejecting them, preventing authenticator chain short-circuit that blocked local-token auth when InternalJWT authenticator was active. Remove redundant secret master key SCP from E2E deploy script — `cca join` enrollment already distributes it. |
| M102 — Cross-Node VIP Routing Fix | 102 | Agent re-publishes host port facts on every steady-state cycle (not just initial start), fixing endpoint controller missing `hostport` for cross-node address resolution. Remote backend resolution no longer falls back to non-routable container-bridge IPs — skips unreachable backends instead of creating broken DNAT rules. E2E validates iptables `CCA_SERVICES` chain has DNAT rules after deployment. Init container `--entrypoint bash` bypass, rsync+build-on-testbed workflow, host-side image caching, `GOTOOLCHAIN=auto`, per-environment `VAGRANT_DOTFILE_PATH`. |
| M103 — Airflow Connection Block Fix | 103 | Replace `bash -c 'echo ...'` `_CMD` env vars with CCattler connection blocks + `cat /run/connections/...`. Fixes trailing newline in DB URL (`database "airflow\n"`) that prevented Airflow webserver from connecting to PostgreSQL. Both E2E and examples updated. |
| M104 — Connection Block Auto-Grant | 104 | Compiler auto-generates `desired/service/{name}/secret/{secret}` grant facts when a service references a connection that uses a secret, eliminating the need for redundant explicit `secret` declarations. Explicit secret mounts take precedence over auto-grants. Low-level connection URL assembly flow documented in `design/runtime-invariant-flows.md`. 3 new compiler tests. |
| M105 — Hierarchical Service Name Fix | 105 | Fix `discoverSortedServiceNamesFromStore` (api/status.go) truncating hierarchical service names like `payments/checkout` to `payments` — now collects only root marker facts (empty value). Add `splitServiceFactKey` and `discoverServiceNamesFromFacts` helpers for controllers to correctly parse hierarchical names from fact keys. Extract CLAUDE.md subsystem docs into 7 dedicated design/ files (1197→167 lines). 5 new tests. |
| M106 — Deploy Script Audit | 106 | Replace etcdctl/nerdctl workarounds in E2E test, Ansible playbooks, and health check with cca API calls. Remove dead deploy/systemd/ static service files and demo-multihost.sh. |
| M107 — Loadtest Recovery Optimization | 107 | Increase FailureController `defaultMaxReplacementsPerCycle` 10→14 (56 of 58 budget), InstanceController `defaultMaxInstanceCreationsPerCycle` 18→19 (57 of 58), add `SetMaxReplacementsPerCycle` to chaos cluster. Reduces 50-node/100-failure recovery from ~5m to ~2m by processing 40% more replacements and instances per reconciliation cycle. |
| M108 — External Review Fixes | 108 | Fix 3 findings from external code review: (1) P1: multi-port service consistency — container runtime, agent, endpoint controller, and cloud LB all assume single port per service; (2) P2: connection URL credential escaping — `buildConnectionURL` uses `net/url` + `url.UserPassword` instead of raw string concat; (3) P2: init container network error swallowing — `ExecInit` returns network setup errors instead of silently skipping |
| M109 — Node Principal Tenant Visibility Fix | 109 | Fix `IsPlatformPrincipal` to recognize `PrincipalKindNode` as infrastructure — node principals (mTLS-authenticated agents/server) were treated as tenantless users by `ScopedScan`, returning empty results from `/api/state`. Latent since M55, exposed when M106 switched E2E tests from etcdctl to API. 4 unit tests, 1 integration test. |
| M110 — Security Hardening (All Open Threats) | 110 | Close all open threat-model items: (1) T1: etcd mTLS deployment — Ansible/Lima templates with `--client-cert-auth`, `https://` endpoints, etcd TLS flags on cca-server/agent; (2) T4: `--ca-cert` required for `cca join`, `--insecure` escape hatch with warnings, audit log enrollment source IP; (3) T8: CSR-based enrollment — node generates keypair locally, sends CSR, server signs and returns cert only, private key never transits network; (4) T7: store enrollment token hashes not plaintext; (5) T3: node cert permissions 0644→0600, redact sensitive config patterns in describe output; (6) E2E test etcdctl calls updated for TLS. Backward-compatible: legacy enrollment still works during rolling upgrade. |
| M111 — VIP Hairpin Fix & Install Hardening | 111 | Fix cross-node VIP DNAT (per-port hostport key resolution), fix local VIP hairpin NAT (agent publishes container bridge IP from nerdctl inspect, dataplane uses container IP for local backends), POSIX sh install scripts (dash/bash/zsh), install script CI on Debian/RHEL/macOS, E2E iptables debug dumps + cross-node VIP/DNS checks, test speedup (build tags for loadtest/chaos, t.Parallel for integration, ~8min→~30s) |
| M112 — Node Bootstrap & Install Flow | 112 | `cca init` command generates PKI + setup.sh for one-command node bootstrapping (CA, node cert, secret master key, etcd TLS drop-in, systemd units), `cca server` pre-flight checks (cert existence, key permissions 0600, etcd TCP connectivity) with actionable error messages, CLI auto-detects TLS via `/etc/ccattler/ca.pem`, remove plaintext localhost admin listener (port 9771) and `.ccattler/` fallback paths, etcd fail-fast connectivity check, Ansible migration to `cca init` (remove certificates/etcd roles, etcd from distro packages), demo doc updated to `cca init` flow |
| M113 — Cloud Provider Build-Tag Split | 113 | Gate AWS/GCP SDK imports behind `//go:build cloudprovider` tag — default binary drops from 62MB to ~25MB. Factory-registration pattern (`cloud/registry.go`, `security/kms_registry.go`) with `init()` in tagged files. Extract `AWSKMSKeyProvider`/`GCPKMSKeyProvider` into `security/kms_cloud.go`, `AWSSTSAdapter` into `security/cloud_credentials_aws.go`. Refactor `createCloudProvider` and `CreateAgentKeyProvider` to registry lookup. CI builds and tests both slim and cloud-enabled binaries. Release includes `cca` (slim) and `cca-cloud` (full) artifacts. |
| M114 — Deploy Enrollment & E2E Cleanup | 114 | Fix `cca token create` to embed CA fingerprint so `cca join` can verify server identity without pre-distributed `--ca-cert` (loads CA from `/etc/ccattler/pki/`). Fix etcd data dir not recreated after cleanup (setup.sh creates `/var/lib/etcd` with `etcd:etcd` 0700). Remove 200+ lines of manual e2e provisioning shims (cert scp, inline service files, endpoint writes) — both paths now delegate to Ansible for `cca init` + `cca join`. Merge deploy-env and e2e cleanup into unified ALREADY_PROVISIONED block. |
| M115 — Code Quality & RHEL Compat | 115 | Enforce 80-line function limit: refactor 8 functions (`executeTokenCommand`, `executeInitCommand`, `runControllerLoop`, `attemptSingleReconciliation`, `failure.Reconcile`, `cloud_routes.Reconcile`, `handleApply`, `handleWatch`) into smaller helpers. Add exemption comments for 2 flat declarative functions (`buildSetupScript`, `readinessCoreAreaDefinitions`). Fix silent CA loading failure in `cca token create` — warn when CA unavailable for join token fingerprinting. Fix RHEL etcd startup: override ExecStart in systemd drop-in to prevent etcd 3.5+ flag/env variable conflict. Remove redundant etcd dir creation from e2e cleanup. |
| M116 — Join Token TLS Chain Fix | 116 | Fix `cca join` CA fingerprint verification failure: server TLS handshake now includes CA certificate in the presented chain (append to `tls.Certificate.Certificate` slice) so fingerprint-based join tokens work. `setup.sh` writes `/etc/ccattler/endpoints` with `https://127.0.0.1:2379` so CLI commands auto-detect etcd TLS instead of falling back to plaintext. Change `cca-agent` systemd unit from `Requires=containerd.service` to `Wants=containerd.service` so the agent starts without containerd installed. |
| M117 — E2E Streamline & CI Fixes | 117 | Default e2e workload from `airflow,zabbix` to `airflow`-only across `cluster_test.sh`, `e2e.yml`, `deploy-testbed.yml`, and `upgrade-test.yml` — reduces e2e time by skipping 3 extra image pulls and container starts. Fix flaky `TestAgentReconcileDesiredInstanceStartsMissing` (bare assertion after `waitFor` → move into predicate). Fix release workflow: non-overlapping asset globs (`cca-v*-*` vs `cca-cloud-v*-*`) prevent duplicate delete/upload cycles causing GitHub API "Not Found" errors. |
| M118 — Route Block & Sticky Sessions | 118 | Top-level `route` DSL block (host matching, service+port target, sticky cookie with name/secure/http-only/same-site), parser→compiler→`route()` facts, endpoint controller resolves route→backend mapping, agent data plane programs iptables/nftables DNAT with cookie-based session affinity (Set-Cookie on first request, hash cookie→backend on subsequent), cookie name defaults to `__CCA_STICKY_{service}`, stale mapping cleanup on backend failure, source-IP affinity as alternative strategy. Inspired by Traefik IngressRoute / nginx upstream sticky — CCattler equivalent is the `route` block. |
| M119 — Service Tags & Cross-Service Queries | 119 | `tags` block inside service declarations (key=value pairs stored as `desired/service/{name}/tag/{key}` facts), `cca get services --tag team=payments` filters by tag, `cca logs --tag team=payments` aggregates logs across all matching services, `cca top workloads --tag tier=frontend` scoped resource view. Tags are user metadata for grouping and filtering — not used for scheduling (that's `placement`) or identity (that's `owner`/tenant). |
| M120 — DSL Formatter & Linter | 120 | `cca fmt <file>` parses `.cca` files and re-emits them in canonical format (consistent indentation, block ordering, spacing). `cca lint <file>` validates syntax and semantics without writing to the store (catches errors early, usable in CI). AST→text emitter with configurable indent width, idempotent formatting (fmt∘fmt = fmt), lint checks: undefined service references in routes/groups/network rules, duplicate names, missing required fields, port range validation. |
| M121 — nftables Data Plane | 121 | Replace iptables linear chain walk with nftables hash set lookups (O(1) per connection). `NftablesDataPlane` implements `DataPlaneProvider` using `google/nftables` pure-Go library. Verdict map dispatches VIP:proto:port to per-service chains, `numgen` round-robin for backend selection, `jhash` for source-IP sticky with kernel-enforced timeouts. PREROUTING + OUTPUT hooks (ingress + host-originated), POSTROUTING masquerade. Atomic nftables transactions (all-or-nothing updates). Add `Protocol` field to `ServiceVIPConfig`. `--dataplane auto\|nftables\|iptables` flag. Shadow mode migration. `cca benchmark dataplane` command. |
| M122 — VXLAN Overlay Networking | 122 | Native VXLAN tunnel mesh for cross-node container connectivity. `--network-mode vxlan` flag on `cca agent`. Agent-managed VXLAN reconciler creates `cca-vxlan0` interface (VNI 42, UDP 4789), programs per-peer routes and FDB entries from node facts in the store. Subnet allocation as `desired/network/subnet/{node-id}` facts written by the server on node registration. Bridge MTU 1450 (VXLAN 50-byte overhead). No external daemon — fully fact-based, idempotent reconciliation. See `design/networking.md`. |
| M123 — Traffic-Level Networking Validation | 123 | Promote E2E networking from rule-existence checks to live traffic proof — CI fails on traffic regression. Harden HTTP-through-VIP (step 5.8) from soft warning to hard CI failure: every exposed HTTP port must return 2xx/3xx from every node. Backend-churn traffic test: `curl` VIP in a loop while scaling service down, verify zero failed requests once remaining backend is healthy. Node-failure traffic test: stop `cca-agent` on one worker, verify VIP traffic continues via backends on surviving nodes within the failure controller's replacement window. Cross-node path assertion: deploy `whoami` on worker-1 only (placement restrict), curl its VIP from worker-2, verify response proves worker-1 container served it. Sticky session validation: deploy a route with `sticky cookie`, send 10 consecutive requests with cookie jar, verify all hit the same backend via `whoami` hostname. DNS-under-churn: scale a service, verify `dig` resolves VIP correctly before and after the scale event. |
| M124 — Multi-Port Cross-Node Regression | 124 | End-to-end proof that multi-port services work across nodes, closing external review finding. New `whoami-multiport.cca` test workload exposing ports 80 (HTTP) and 8081 (HTTP alt), each returning the port it was served on. Per-port E2E assertions: curl both ports from every node through VIPs, verify distinct nftables verdict map entries per port. Per-port hostport fact check: verify `observed/instance/{id}/hostport/80` and `observed/instance/{id}/hostport/8081` exist (not just legacy single-port key). Cloud LB hash granularity audit: verify `cloud_loadbalancer.go` stores/retrieves config hashes at per-port granularity (review flagged per-service hash vs per-port config mismatch). Legacy fallback removal: if all multi-port paths work, deprecate the legacy single-port `hostport` key with a TODO for removal. |
| M125 — Scale Benchmark Refresh | 125 | Update public scale numbers to current codebase, establish CI-enforced regression floor. New `cca benchmark scale` subcommand: runs 50n/1000i, 100n/2000i, 200n/5000i convergence tests in-process with SimulatedCluster, outputs JSON report (convergence time, recovery rate, transactions/sec per tier). Refresh STATUS.md with current numbers on reference hardware. CI benchmark gate: GitHub workflow runs `cca benchmark scale --json` on every PR, compares against stored baseline, fails if P95 convergence regresses by >20%. Investigate 200n/5000i 5m41s convergence — profile store contention vs controller budget vs scheduler throughput, target <2m. Publish results as `design/benchmark-results-M125.json` for external reviewers. |
| M128 — Independent eBPF Socket LB | 128 | Phase 1 of independent eBPF data plane. BPF C programs: `cca_connect4` (cgroup/connect4 for TCP VIP translation), `cca_sendmsg4` (cgroup/sendmsg4 for UDP), `cca_getpeername4` (cgroup/getpeername4 for reverse VIP). Shared BPF maps: `cca_services` hash map ({VIP,port,proto} → service metadata), `cca_backends` hash map ({service_id,slot} → endpoint), `cca_affinity` LRU hash (client IP sticky), `cca_reverse_nat` LRU hash (getpeername reverse). Go `EbpfDataPlane` implements `DataPlaneProvider` via cilium/ebpf library (bpf2go generated bindings). Map reconciliation from `ServiceVIPConfig` facts — same pattern as nftables. `--dataplane ebpf` flag (build tag `ebpf`, kernel 6.1+). nftables PREROUTING+POSTROUTING kept for bridge traffic and SNAT (Phase 2 replaces). `scripts/build-ebpf.sh` compiles C→ELF on Linux. See `design/research/ebpf-data-plane-v2.md`. |
| M129 — tc DNAT for Bridge Traffic | 129 | Phase 2 of independent eBPF data plane. tc BPF program `cca_tc_dnat` attached to `cca-net` bridge ingress replaces nftables PREROUTING DNAT for container-to-VIP traffic. Uses conntrack kfuncs (`bpf_skb_ct_alloc`, `bpf_ct_set_nat_info`, `bpf_ct_insert_entry`) to create kernel conntrack DNAT entries — the kernel's nf_nat applies actual packet rewriting and handles return-path reverse NAT automatically. Fast path: `bpf_skb_ct_lookup` for established connections (one hash lookup, no backend selection). Shares `cca_services`/`cca_backends`/`cca_affinity` maps with socket LB via `MapReplacements`. Bridge interface auto-discovered from overlay CIDR. Compiled to separate ELF (`cca_tc_dnat.o`), loaded with cilium/ebpf `link.AttachTCX` (kernel 6.6+). After this phase, nftables is only used for POSTROUTING masquerade (SNAT). See `design/research/tc-dnat-design.md`. |
| M130 — BPF SNAT (nftables elimination) | 130 | Phase 3 of independent eBPF data plane: replace nftables POSTROUTING masquerade with BPF tc egress SNAT, eliminating the last nftables dependency. New tc BPF program `cca_tc_snat` attached to the physical NIC tc egress via TCX link. For every outbound packet, checks whether the source IP falls in the overlay CIDR range (`cca_config` map stores `overlay_prefix` and `overlay_mask`); if so, rewrites source IP to the node's advertise address (from `cca_config` index 0) and recomputes IP + L4 checksums via `bpf_l3_csum_replace`/`bpf_l4_csum_replace`. Non-overlay-sourced packets pass through unchanged. This covers both DNAT paths: container-to-VIP via tc bridge DNAT (M129 conntrack kfuncs) and host-to-VIP via cgroup socket LB (M128 kernel conntrack). Container-to-container cross-node traffic over VXLAN does NOT need SNAT — VXLAN encapsulation preserves overlay addresses and the tunnel mesh provides symmetric routing, so packets leaving via `cca-vxlan0` are skipped. New `cca_config` BPF array map (8 entries, u32 values: index 0 = node_ip, 2 = overlay_prefix, 3 = overlay_mask) populated by Go control plane from `--advertise-address` and `--cluster-cidr`. Physical interface auto-discovered from advertise address via `detectPhysicalInterfaceForAddress` (same as VXLAN reconciler). Go changes: `EbpfDataPlane` gains `snatCollection`, `snatLink`, `configMap` fields; `loadSNATProgram()` loads `cca_tc_snat.o` with `MapReplacements`, creates `cca_config` map; `attachSNATProgram(physInterface)` attaches to physical NIC egress; `RegisterNode()` extended to discover physical interface and attach SNAT after bridge attachment. On `Cleanup()`, nftables `ip cca` table deleted entirely when `--dataplane ebpf` — `writePostRoutingChain` becomes a no-op. Compiled to separate ELF (`cca_tc_snat.o`). Kernel 6.6+ (TCX). `build-ebpf.sh` and Makefile updated. See `design/research/ebpf-data-plane-v2.md`. |
| M131 — DSL Gate Keyword | 131 | Rename user-facing DSL keyword from `route` to `gate` for external traffic blocks. `gate` is shorter, unambiguous, and avoids collision with cloud/VPC route terminology already used by `CloudRouteController`. Parser accepts only `gate`; formatter emits `gate`; compiler error messages say "gate". Internal fact store keys (`desired/route/`, `derived/route/`) unchanged — the rename is DSL-surface only. Updated: parser, compiler, formatter, linter, all tests, examples, workloads, design docs, kubernetes migration guide, STATUS.md. |
| M132 — Image Pull Secrets | 132 | Registry authentication for pulling from private registries. DSL `image_pull_secret "secret-name"` field on services and jobs. Secret value is JSON `{"username":"...","password":"..."}` stored via `cca secret set`. Agent reads pull secret name from store, resolves credential via API, passes `--creds user:pass` to `nerdctl pull`. No docker config.json manipulation — direct nerdctl `--creds` flag. `runtime.PullImage` gains credentials parameter. Compiler emits `desired/service/{name}/image_pull_secret` fact. Simulator tracks credentials for test assertions. Design flow #19 in runtime-invariant-flows.md. |
| M133 — CronJobs | 133 | Scheduled recurring jobs using cron expressions. DSL `cronjob "name" { schedule "0 2 * * *" image "img" command "cmd" completions N backoff_limit N }`. Hand-rolled 5-field cron parser (`min hour dom month dow`) — supports wildcards, fixed values, comma-separated lists. CronController piggybacks on the 30s runner resync cycle: checks if schedule matches current minute, creates job instance if match and no active job. `derived/cronjob/{name}/last_scheduled` prevents double-firing within same minute. JobController owns created instances from there. Design flow #20 in runtime-invariant-flows.md. |
| M134 — BPF Binary Consolidation | 134 | Consolidated three separate BPF ELF objects into a single multi-program ELF (`cca_dataplane.o`) embedded in the Go binary via `go:embed`. All 5 BPF programs (socket LB, tc DNAT, tc SNAT) share maps from one `ebpf.Collection` — no more `MapReplacements`. Eliminated `/usr/lib/cca/*.o` install step, Ansible on-node BPF compilation, and separate `loadTCProgram`/`loadSNATProgram` methods. `build-ebpf.sh` produces one file; `deploy-ebpf` copies only the binary. |
| M135 — Scheduler Rebalancing & Pressure Detection | 135 | Prevent thundering-herd placement on cluster startup via 10s grace period (waits for all agents to register before initial placement). Reactive rebalancing detects load imbalance (max-min > 2) and migrates up to 2 instances per cycle from overloaded to underloaded nodes, respecting architecture/zone/label/restrict constraints. Node allocation pressure detection logs WARN when CPU or memory exceeds 80%. WARNING when all valid targets are restricted. 9 new tests, design doc at `design/scheduler-rebalancing.md`. |
| M137 — Airflow Probes & Init Hardening | 137 | Worker celery-inspect-ping probes, DB-ready init steps for scheduler/worker, TCP-without-expose lint warning |
| M138 — cca get endpoints CLI | 138 | cca get endpoints shows service discovery endpoints (SERVICE, INSTANCE, PORT, ADDRESS), JSON output, ep alias |
| M139 — Airflow Persistence & Security | 139 | Persistent volumes for metadata-db and redis, FERNET_KEY secret across all Airflow services |
| M140 — Per-Service Termination Grace Period | 140 | termination_grace_period DSL keyword, parsed/compiled/applied to ProcessRuntime, ContainerRuntime, ContainerdRuntime. 600s for Airflow worker |
| M142 — go-cni Dependency + Conflist Generation | 142 | Add go-cni dep, CNI bridge conflist builder, lazy init from SetNetwork fields |
| M143 — CNI Lifecycle in Start/Stop/Status | 143 | Named netns per container, CNI Setup in Start, Remove in Stop, IP in Status |
| M144 — DNS Configuration | 144 | resolv.conf injection with configured nameserver/search domain, webserver probe tuning |
| M145 — Agent IP Publishing Fix | 145 | HostPortProvider interface, fix type assertions so containerd IPs reach fact store |
| M146 — Per-Node DNS Forwarder | 146 | Agent-embedded caching DNS forwarder on advertise-addr:53, routes cca.local to server:15353. Init backoff capped at 30s. |
| M147 — Init Container Mounts | 147 | Init containers receive secret/connection file mounts matching the main workload container. |
| M148 — Endpoint Hostname & Address Columns | 148 | `cca get endpoints` shows HOSTNAME (service.cca.local), INTERNAL (overlay IP:port), and EXTERNAL (node IP:host-port) columns. API EndpointStatus enriched from observed instance IPs, node addresses, and placement facts. |
| M149 — Default Runtime Switch to Containerd | 149 | Switch agent default runtime from nerdctl (`container`) to containerd direct API (`containerd`). Remove nerdctl as a runtime dependency. Containerd runtime already has all fixes: host-networking init containers, exec env var inheritance, CNI lifecycle, resolv.conf injection. One-line default change in command_agent.go, update Ansible roles to drop nerdctl install, remove ContainerRuntime from production code paths (keep for tests/compat). |
| M150 — Deployment Convergence Observability | 150 | End-to-end visibility into why a deployment isn't converging, without needing to SSH or read logs. Discovered during Airflow CeleryExecutor deployment where 6 services across 3 nodes cycled for 30+ minutes due to startup probe thresholds, DNS race conditions, and silent init failures — none visible from CLI. **Changes:** (1) Agent publishes structured convergence facts: `status-reason` (human text), `init-progress` (JSON step/attempt/error), `probe-progress` (JSON per-probe-type failure counts). Published at every lifecycle stage — not just on failure. (2) CLI `cca get instances` gains REASON column showing compact convergence status (`init:0/2 connection:airflow-db 3/31`, `startup:12/60`, `start failed: image pull`). (3) `cca describe service/instance` shows inline init progress, probe progress, and status reason. (4) Init progress published before first attempt (not just on failure) so pending instances always show what they're doing. (5) Airflow startup probe thresholds bumped 30→60 for webserver/scheduler/worker — 300s was insufficient for first-boot with db migrate + DAG loading on constrained VMs. **Not in scope (future M151+):** `cca apply --watch` live convergence stream, service dependency graph, deployment health gate (auto-pause after N restarts), pre-flight validation (kernel features, runtime, DNS), first-boot vs restart probe distinction. |
| M152 — Container Lifecycle Hardening & Runtime Observability | 152 | Harden container GC, add runtime observability, and fix proxy routing for external hostnames. **Changes:** (1) Agent cleans stopped orphan containers, not just running ones; `StopAll()` fixed to remove stopped containers and their snapshots. (2) Debug API `/debug/stats` exposes stopped container count and log directory count. (3) `cca get instances --all` shows stopped/failed instances. (4) `cca status` shows per-node container summary (running/stopped/log dirs). (5) Health check container drift detection (Check 10). (6) Proxy route hostname resolution — external hostnames (e.g. airflow.home.arpa) resolved to internal service names via store route facts with 5s cache TTL. (7) Endpoint controller prefers overlay IP over host-mapped address, preventing proxy self-loop on co-located instances. (8) AGE column in `cca get instances` with store-level write rate limiter. (9) Container isolation docs, kubectl-style display, troubleshooting guide. (10) E2E image pull test uses local registry dynamically instead of hardcoded Docker Hub images. |
| **Phase A — Multi-User Auth & Identity** | | |
| M153 — OIDC Browser Login Flow | 153 | `cca login <server>` starts OAuth2 PKCE flow with localhost callback. Exchanges auth code for tokens, stores access+refresh in credentials.json, auto-refreshes when <5min from expiry. Works with Google, GitHub, generic OIDC. Builds on existing OIDCDiscoveryClient. |
| M154 — Credential Storage & Server Contexts | 154 | `~/.ccattler/config.json` with named contexts (server, auth method, token/cert paths, default team). `cca context list/use/current/delete`. `cca login` creates/updates context. `--context` flag on all commands. Auto-migrate old credentials.json. |
| M155 — Webhook Token Authentication | 155 | `WebhookAuthenticator` sends token to configured HTTPS endpoint, gets back principal/groups/attributes. Configurable via `cca server --authn-webhook-url`. Response caching (default 2min TTL). Fail-closed on timeout. |
| M156 — Runtime Role Management CLI | 156 | `cca role grant/revoke/list/check` manages capability grants at runtime. Grants stored as `auth/grant/{kind}/{name}/role/{role}` and `auth/role/{name}/capability/{cap}` facts. Direct capability grants create inline roles. Built-in cluster-admin role auto-bootstrapped to local-admin and server principal, persisted to store. Auth controller auto-reconciles grants on change. *(Correction 2026-11-03: the auth controller was never wired in `cca server`, so grants do not reach the API authorizer — fixed in M173.)* 10 unit tests. |
| M157 — Instance Fact Garbage Collection | 157 | `InstanceGCController` auto-deletes stopped instance fact trees (observed/, derived/, placement/) when the owning service is converged and the retention period (10m default) has elapsed. Budget: 4 trees/cycle (~60 deletes). Manual `cca gc instances` CLI + POST /api/gc endpoint for immediate cleanup. 7 unit tests. |
| M158 — Persistent Audit Log & CLI | 158 | `cca audit [--principal] [--action] [--since] [--follow]` queries StoreBackedAuditLog. `/api/audit` REST endpoint. Log rotation (default 7 days). Entries include auth method (mTLS, OIDC, webhook, local-token). |
| M159 — Multi-User Concurrent Auth Test Suite ✅ | 159 | Integration test: 3 concurrent users (admin, team-a-dev, team-b-readonly). Concurrent API calls, tenant isolation, audit correctness, token expiry mid-session, escalation denial. Depends: M153–M158. |
| **Phase B — Scheduling & Placement** | | |
| M160 — Per-Node Placement Mode ✅ | 160 | `placement { mode per-node }` on regular services. IntentResolver sets effective count = alive node count (capped by policy_max). Scheduler enforces one-per-node via placement filter. InstanceController prefers node_failure instances on scale-down. Auto-adjusts on node join/leave. No DaemonSet controller — placement policy on existing services. |
| M161 — Service Priority & Preemption ✅ | 161 | `priority N` (0-1000) field on services. Eviction controller uses priority as secondary sort after QoS. Scheduler preempts lowest-priority on full cluster. No PriorityClass objects — just a field. |
| M162 — Colocate & Separate Placement Hints ✅ | 162 | `placement { colocate "redis" }` / `placement { separate "redis" }`. Soft hints via rankByPreferences scoring. Name services directly — no label selectors or match expressions. |
| M163 — Zone Spread with MaxSkew ✅ | 163 | `placement { zone spread maxSkew N }`. Scheduler accepts zones where zone_count < minCount + maxSkew. Default maxSkew=1 preserves current strict-spread behavior. |
| M164 — LocalPath & NFS Storage Providers ✅ | 164 | Real StorageProvider backends: LocalPathStorageProvider (host dirs, RWO), NFSStorageProvider (NFS mount, RWX). Runtime volume pass-through via Spec.VolumeMounts (containerd OCI bind mounts, nerdctl -v). Agent --storage-backend/--storage-dir flags. Ansible nfs-client role. Completes Phase 8 storage interface with production backends. |
| M165 — Job TTL & CronJob Enhancements | 165 | `ttl_after_finished` duration on jobs. `concurrency_policy` (allow/forbid/replace) on cronjobs. Fields on existing blocks — no new controllers. |
| M166 — External Metrics Scaling | 166 | `scale { horizontal { target external "queue.depth" = 100 endpoint "http://..." } }`. Autoscale controller polls Prometheus-format endpoint. Pluggable adapter interface. Not a new HPA type — another target line. |
| M167 — Placement Integration Tests | 167 | End-to-end suite combining per-node, priority, colocate, zone spread, stateful shutdown, job TTL, external metrics in 4-node simulated cluster. Update dsl-reference.md. Depends: M160–M166. |
| **Phase C — Networking & Service Discovery** | | |
| M168 — Cluster DNS | 168 | CoreDNS as CCattler service with `placement { mode per-node }`. Auto-generate `<service>.svc.ccattler.local` records from service/endpoint facts. Headless services: A records per instance. Depends: M160. |
| M169 — Gate TLS Termination | 169 | `tls { mode auto }` or `tls { cert "…" key "…" }` inside `gate` block. Cluster CA issues certs for `mode auto`, auto-renews. Agent embedded proxy serves HTTPS when TLS facts present. `cca get gates` shows TLS status. Depends: M168. |
| **Released after M169 (moved from milestones.md 2026-11-30)** | | |
| M170 — Gate HTTPS Listener & End-to-End Validation | 170 | Gate TLS moves from the service VIP to a node `:443` listener on the agent gate proxy: SNI selects the gate cert, Host routes to the service, service ports stay plain HTTP for in-cluster callers, multiple gates per service, works on every data plane. Then validate on the deploy cluster (15 e2e cases). Fixes M169 gaps: TLS-only gates not dispatched on nftables, eBPF ignored TLS. Depends: M169. |
| M171 — Enrollment Identity Hardening | 171 | The CA sets the node certificate identity itself instead of copying the CSR subject, so a join token can no longer produce a `ccattler-server` (cluster-admin) certificate. Node certs are client-auth only with no CSR-chosen SANs. Node IDs are validated and reserved names refused. A join token is consumed atomically. |
| M172 — Agent Debug API Lockdown | 172 | The agent debug API (`/debug/exec`, `/debug/images/pull`) requires an mTLS client certificate from the cluster CA and an admin principal. Ansible binds it to loopback until then. |
| M173 — API Authorization Correctness | 173 | Store grants and ABAC policies reach the API authorizer in every API process (AuthController was never wired). `/api/state` and `/api/watch` use a prefix allowlist instead of the bypassable denylist. Authenticators skip tokens from other issuers instead of aborting the chain. The watch limit is enforced atomically. |
| M174 — Secret Delivery to Agents | 174 | Agents stop decrypting: `POST /api/node/secrets` delivers only the secrets granted to instances placed on the calling node, through a narrow `secret-delivery` store principal, audited. Material lives in tmpfs and is bind-mounted read-only. New `waiting-for-secrets` state before `pulling` (not a failure). Enrollment no longer sends the master key. Legacy secret API only as a deprecated opt-in. |
| M175 — Status Snapshot & Bulk Reads | 175 | Blocker for the next milestones (every `cca top`, `cca get`, `cca status` on the deploy cluster stalls). Uncached `GET /api/status` (behind `cca top`, `cca get`, `cca status`) takes 17–21s on the deploy cluster: ~330 sequential store reads per call. Build status from a fixed set of prefix scans indexed into maps, so round-trips do not grow with instances, nodes or services. Failed required scans return an error, not an empty-looking cluster; authorization and visibility unchanged; still eventually consistent (one-revision reads are M180). Benchmark with injected 110ms latency first. Target: well below 1s uncached. Controller read audit is a separate follow-up. |
| M176 — Gate Key Sealing & Delivery | 176 | Gate TLS private keys sealed under `secrets/route/…` instead of plain facts; `tls { key secret "…" }`; agents fetch them through `POST /api/node/gate-keys` and cache them in tmpfs so TLS survives an agent restart while the API is down. Upgrade note: secret names starting with `route/` are now reserved for gate keys — rename any user secret under `route/` before upgrading. Depends: M174. |
| M177 — Root Key, Keyring & Key Migration | 177 | Fresh control-plane root key (the old master key was on every worker), keyring in etcd with `root_check`, envelope v2 bound to its store key. Gated `cca secret migrate-keys` re-encrypts every v1 envelope with persisted progress; gated `retire-legacy-key` ends use of the old key. Depends: M174, M176. |
| M210 — Job Secret Isolation Fix | 210 | Secret delivery refuses job instances and undeclared services: a job named like a service no longer receives that service's secrets (hole since M174). Also ships M215: the keyring watch refreshes once after subscribing, so a root key rotation during a replica's startup is not missed for up to 60 s. Upgrade note: none. |
| M215 — Keyring Watch Startup Gap | 215 | Bug fix: the keyring watch refreshes once after subscribing, so a root key rotation during a replica's startup is not missed for up to 60 s; fixes the flaky CI test that exposed it. Shipped with M210. |
| M216 — API Authorization Gaps | 216 | Bug fix (M214 run 1): deleting a user keeps its grants and tokens valid; `/api/gc` has no capability check (a read-only user deletes facts); a route sweep test so no writing handler lacks a capability check. Open `cca watch`, `cca events --follow` and `cca audit --follow` streams are re-checked every 30 s and end (with the reason, exit 1) when the user is deleted, the grant is revoked or narrowed, or the token expires. |
| M217 — Scale API Safety | 217 | Bug fix (M214 run 1): scale had no upper bound (100000 accepted, 436 instances created), accepted undeclared services (orphan instances) and reported success on store errors. Now `cca scale` and `cca apply` warn from 500 instances per service, and above 600 a `cluster.admin` must approve by repeating the exact count (`--approve-above-limit`, or typing it again on a terminal); approvals are audited; there is no ceiling, and the limit is documented as not a capacity promise. Scaling an undeclared service is refused (404), a store error is 500, and orphan instances left by earlier scale calls are stopped. First milestone done as an OpenSpec change (`scale-api-safety`). |
| M219 — CLI/API Authorization Alignment | 219 | CLI and API share one authorization model: `cca apply`/`diff`/`status`/`token` go only through the API (`--simulate` for local), legacy `/status` removed, `/api/node/join-token` (cluster.admin, audited), credentials never over plain HTTP to another host, `cca run` memory-only, apply checks the capability of every fact it deletes, diff hides unreadable state. Also in this release: M216 (user delete revokes access; `/api/gc` needs cluster.admin), M222 (container bridge drops a stale subnet address after redeploy), HA fixes (cca-server survives an etcd restart, agent unit keeps `Restart=`), M214 adversarial replay in CI, M220 AWS emulator tests, M221 key provider naming, otel 1.47 / x/crypto 0.59. Still open: M216 SSE streams after user delete, M220 CI job, M221 review. |
| M225 — Per-Principal Stream Cap | 225 | Found by the M216 stream review: watch, events and audit-follow share one cap of 1000 streams, so one `workload.read` user can lock everyone else out of streaming. 32 open streams per principal per API server (429), `cca streams` shows who holds them. |
| M226 — Rate Limiter Trusts Any `X-Forwarded-For` | 226 | Bug fix (M225 design review): the per-IP rate limiter takes `X-Forwarded-For` from any client, so a new made-up address per request bypasses it. The limiter now uses only the connection address, as Consul does. |
| M227 — Daemons Ignore Unknown Flags | 227 | Bug fix (M221 review): `cca server` silently ignores unknown flags and flags without a value, so a mistyped or removed security flag leaves the server running without that setting. `cca server`, `cca agent`, `cca init` and `cca join` now stop with an error on an unknown flag, a flag without its value or a stray argument, and `--help` lists every flag. The `cca init` setup script passed one such ignored flag (`--etcd-endpoints`); fixed. |
| M228 — OIDC Issuer Without Client ID Skips the Audience Check | 228 | Bug fix (M227 security audit): `cca server --oidc-issuer` without `--oidc-client-id` accepted tokens the provider issued for other applications. The server now refuses to start unless both flags are given. |
| M231 — Faster Deploy Test Runs | 231 | Test tooling: the Deploy Testbed form gets checkboxes for the slow check groups (gate TLS, node failure, multi-port, warm zero, adversarial replay) and a replay case filter; a code push to `master` or a milestone branch starts a fast run (whoami, quick checks, only the replay cases it changed); docs-only pushes start nothing. WordPress becomes a deploy workload (manual runs; it joins push runs with M232). The run that closes a milestone is still a full run, and every run's summary says whether it was one. |
| M232 — Containers Get a tmpfs Over /run | 232 | Bug fix (found by the first WordPress deploy, M231): every container got a tmpfs mounted over `/run`, hiding what the image ships there, so images such as MariaDB (needs `/run/mysqld`) crash-looped. Containers now see the image's `/run`, as with Docker and nerdctl. WordPress joins the push-run profile. |
| M233 — Crash-Looping Containers Restart Without Back-off or Count | 233 | Bug fix (found in M232): a container that keeps exiting was restarted in place every reconcile cycle with no back-off, stayed `running`, and showed 0 restarts, because the restart count was never written and the crash-loop back-off only counted failed instances. |
| M234 — A Restart Deletes the Previous Container Log | 234 | Bug fix (found in M232): restarting an exited container deleted its log directory, so `cca logs` never showed why it exited. The previous run's log now survives a restart. |
| M235 — Instance Starts Without Secrets Applied Moments Later | 235 | Bug fix (found by the first WordPress push run, M232): an apply wrote its facts one at a time, so an agent could start an instance before its service's secrets were written; the config hash was then taken after the start, from a store that already had the secrets, so the instance was never restarted and ran without them. |
| M236 — Connection Changes Do Not Reach Running Instances | 236 | Bug fix (found in the M235 security audit): connection facts were not part of the agent's config hash, so a connection added or changed after an instance started never reached it. |
| M238 — Instant Exit Bypasses the Crash-Loop Back-off | 238 | Bug fix (found in the M233 review): a container that exits at once, or whose process cannot start (missing or non-executable entrypoint), is now restarted in place with back-off and shown as `crash-loop-backoff` with a readable reason, instead of being marked failed and replaced over and over; only infrastructure start failures (image, network) still mark an instance failed. `cca status` and the deploy health check count crash-looping instances. Log reads validate instance IDs (closes code-scanning alerts #14 and #28). Known gap until M241: a rollout whose new image crash-loops stalls without rolling back. |
| M239 — Config Changes Roll Out Progressively | 239 | A change to a service's configuration (env vars, config files, secrets, connections, and CPU or memory resources) rolls out to its instances a few at a time within the service's `maxUnavailable`, like an image update, instead of restarting every replica at once. A rollback restores the whole previous configuration, not only the image. |
| M241 — Rollout Correctness | 241 | Bug fix (found in the M238 review): a rollout whose new image crash-loops rolls back again, counting only this rollout's instances on the new image; a node loss no longer counts as an application failure; crash-looping old instances are replaced first; a rollback reverts to the image right before the rollout, not an older one. Each instance records its image, and the agent replaces a container that runs another image, so stateful and per-node rollouts really change the running container (a re-created instance starts at once, without the old image's back-off or restart count). A new instance counts once it stays healthy for `min_healthy_time` (default 10s); a rollout without progress for `progress_deadline` (default 10m) rolls back, and a waiting rollout always says why (`cca describe service`); stalled and rolled-back services show in `cca status` and the deploy health check. Pacing follows Kubernetes: `max_unavailable`/`max_extra` default to 25%/25% for stateless, 1/0 for stateful and per-node services, a disruption budget caps them, and surge is only added while old instances remain. Per-node rollouts no longer deadlock: a stopped or controller-stopped instance no longer holds its node's slot or requests, and the agent never overwrites a stop with a stale state. Applying a rolled-back image warns. Known limits: a stop request releases node resources before the container is gone (M246); capacity stalls need M243. |
| M243 — Scheduler Ignores Resource Requests | 243 | Bug fix (found in the M241 testbed check): resource requests written with units (`500m`, `64Gi`) were read by the scheduler as 0, so placement never checked node capacity, nodes were overcommitted and a capacity shortage was never reported. Requests are now parsed with one shared rule (Kubernetes notation; a value finer than 1m or 1 byte is rounded up), and a value that cannot be parsed is refused at apply and by `cca lint`; a stored unreadable value blocks only new placements (`invalid_resource_request`). An instance no node can fit stays unplaced with `insufficient_capacity` (shown in rollout reasons and `cca status`), and preemption stops a lower-priority instance only when that alone makes room. The scheduler no longer rewrites unchanged unplaced facts in a loop. **BREAKING:** a bare CPU number now means cores and a bare memory number means bytes, for `resources` requests and limits and for `scale vertical` bounds (before, the scheduler read them as millicores and MiB); re-apply such configurations with units (`500m`, `512Mi`). `cca apply` warns about a bare CPU value of 64 or more. Vertical scaling now works (its bounds were read as 0), so configurations that declare it get resized. Recommendations stored without a unit are migrated when a server becomes leader. Known limits: CPU and memory limits are stored but not applied by the runtimes (M254); `cca server` does not yet turn a shortage into a node request (M260); resource changes restart instances outside the rollout (M239). |
| M246 — A Stop Request Frees Node Resources Before the Container Is Gone | 246 | Bug fix (accepted trade-off of M241): the scheduler released a stopping instance's CPU and memory as soon as it was marked stopped, so other work could be placed on the node while the old container still ran its stop hook and grace period. Resources are now released only when the agent has seen the container gone. |
| M248 — A Host Set Up With `cca init` Never Delivers Secrets | 248 | Bug fix (found testing the install docs on a fresh Debian 13 host, 2026-11-19): the agent unit that `cca init`'s `setup.sh` writes had no `--api-server`, so secret delivery stayed off and instances that need a secret waited forever on a single-host or first control-plane node. The generated unit now points the agent at the local server. Upgrade: on a host set up with `cca init` before M248, add `--api-server <advertise-address>:9770` to `/etc/systemd/system/cca-agent.service` (then `systemctl daemon-reload` and restart `cca-agent`), or re-run the new `cca init` and `setup.sh`. |
| M254 — Declared Limits Are Never Applied | 254 | Bug fix (found in the M243 review, 2026-11-23): `cpu_limit` and `memory_limit` were validated and stored but never applied; the agent used the request as the container's limit, so a declared limit only changed the QoS class. The agent now applies a declared limit, and the request where none is declared. |
| M260 — `cca server` Never Runs Cluster Autoscaling | 260 | Bug fix (found in the M243 testbed run, 2026-11-23): the cluster-autoscale controller ran only in simulations, so on a real server a capacity shortage never asked for a node. `cca server` now runs it when an infrastructure provider is configured, and says so when none is. |
| M262 — Unplaced-Demand Facts Outlive Their Instance | 262 | Bug fix (found in the M243 review, 2026-11-23): the scheduler deleted an instance's unplaced reason and requirements only when it was placed, so a stopped or removed unplaced instance left them behind for good, and cluster scaling would have counted them as demand. They are now deleted as soon as the instance is no longer waiting for a placement, cluster scaling counts only instances that still wait, and the scheduler's own bookkeeping writes are capped per cycle so they never crowd out placements. Leftovers from earlier versions are removed on the first cycle after the upgrade. |
| M267 — Rebalancing Moves Instances Onto Nodes They Don't Fit | 267 | Bug fix (found in a full deploy run, 2026-11-23): the scheduler's rebalancing chose a target node by instance count alone, so it moved instances onto nodes without room for their CPU or memory; placement then put the replacement back, in an endless loop. A rebalance move now needs the same fit as a placement, a moved instance is never left looking running on its old node, and every agent write of an instance's facts is guarded by its placement and proven by a fault-injection test that fails every write in turn. Also in this release: M275, `types/keys.go` split into one file per subject (no behaviour change). |
| M275 — Fact Key Constructors Split by Subject | 275 | Refactor (requested 2026-11-24): the 2,634-line `types/keys.go` is split into one file per subject (services, scaling, rollout, placement, instances, nodes, network, volumes, routes, jobs, tenants, cloud, auth, secrets). `keys.go` keeps the layer prefixes and a map of the files. No key path or exported name changes. |
| M279 — RHEL-Family Install Works | 279 | Bug fix (found 2026-11-24 following the guide on Rocky Linux 9.8): **security:** install.sh left `/usr/local/bin/cca` owned by the installing user in every earlier release, while systemd and `sudo cca` run it as root; it now installs it root:root 0755 (existing hosts: `sudo chown root:root /usr/local/bin/cca`). install.sh now only installs the binary, like kind and Homebrew: it checks the release checksum, installs `cca` root-owned, and on RHEL, AlmaLinux and Rocky restores its SELinux label; cluster prerequisites are in the guide. setup.sh writes and enables its own etcd unit when no package provides one, names real etcd sources, and resets the base unit's `EnvironmentFile`. New `cca init --etcd-client-cidr <cidr>` (repeatable or comma-separated; a network covering every address is refused): setup.sh opens the etcd client port 2379/tcp in firewalld or ufw only to those networks; without it the port stays closed and setup.sh prints the commands that open it. The agent finds distribution CNI plugins; the installation guide covers RHEL, AlmaLinux and Rocky 9 and 10 (containerd from Docker's repository, checksum-pinned etcd). |
| M280 — Every Cluster-CA Certificate Is an etcd Root Client | 280 | Security fix (found in the M279 security audit, 2026-11-24): gate certificates were issued by the cluster CA with client authentication, and etcd and the API trusted every certificate from that CA, so a gate key was enough to read and write the whole fact store, and a gate named `ccattler-server` was cluster-admin. Gate certificates are now server-only in every cluster. New clusters made by `cca init` have three CAs (`cluster-identity-ca.pem`, `etcd-access-ca.pem`, `gate-https-ca.pem`) and one certificate per process, with self-explanatory file names and a description line in each file; etcd trusts only its own CA, and `cca join` gives each node its own etcd client certificate. Clients of TLS gates now trust `gate-https-ca.pem`. Clusters from earlier releases keep their files, `cca server` warns at every start that they share one CA, and gate certificates issued before the upgrade stay valid as client certificates for up to 90 days; re-initializing with `cca init` separates the CAs. Until M181 every accepted etcd client certificate still has full etcd access, and firewalling etcd's peer port 2380 is the operator's job (see the new port table in the installation guide). User tokens from `cca user token` do not yet survive a server restart (M283). |
| M282 — The Debug Proxy Accepts an Agent Certificate of Any Usage | 282 | Bug fix (from the M280 security audit, confirmed 2026-12-01): when the API server proxied `cca exec`, `cca logs`, `cca node-inspect` and `cca images` to an agent, it accepted the agent's certificate with any usage. On servers that issue gate certificates from the cluster CA (clusters from before M280, servers without `--gate-ca-cert`, and `cca server --tls`), a gate certificate named like a node could therefore pass as that node's agent. The proxy now also requires the ClientAuth usage that node identity certificates carry and gate certificates don't, and its 502 answer says why. The e2e scripts no longer report a found match as a failure (a piped `grep -q` under pipefail), and a test keeps that pattern out. |
| M283 — API Tokens Survive Restarts and Work on Every Replica | 283 | Security bug fix (found in the M280 rework, 2026-11-25): the API token signing key was created in memory at every server start, so every `cca user token` token died at a restart and worked only on the HA replica that minted it. The key now lives sealed in the keyring in etcd and is shared by every replica; it fails closed when lost; keys rotate by key ID, and tokens have a maximum lifetime (`cca server --max-user-token-ttl`, default 24h). The cluster's token issuer URL is stored at the first start (`--token-issuer-url`, else the first replica's listen address). Tokens issued before this release must be re-created once. Also in this release: M287, the deploy check T19 judges a TLS refusal by the peer certificate alert (`openssl s_client`, server verified) instead of curl's exit code, so timing no longer decides it; and CI: code pushes run the fast E2E check on testbed-100.77, while the Deploy Testbed runs only by hand. |
| M284 — Concurrent First Start Can Refuse a Complete Keyring | 284 | Bug fix (found in M280 rework 3, 2026-11-25): when two control-plane replicas started for the first time at once, one could read the store between the other's keyring bootstrap and its own check, and refuse to start with a misleading "restore from backup" error. A replica now decides from one final scan of the keyring area, after the envelope areas, so it loads a keyring another replica has just created; a truly damaged keyring is still refused. |
| M285 — The Rollout Determinism Test Reads the Wall Clock | 285 | Test bug fix (found in M280 rework 4, 2026-11-25): the determinism test left the rollout and warm-zero controllers on the real clock, so it could fail when two reconciles straddled a second. Both clocks are now frozen at one shared test time, and a guard test fails if any case leaves a controller's clock on the real clock. Test-only; no production code changed. |
| M286 — setup.sh Stops Editing the Host Firewall | 286 | Bug fix (found after M280, 2026-11-26): `setup.sh` from `cca init` changed firewalld and ufw itself and missed 15353/udp, so worker DNS failed on multi-node clusters with a host firewall. It now changes no firewall rule and prints the exact commands for every port the cluster needs, from one port list checked against the guide's table (kubeadm model: firewalling is the operator's job). The list gains 53/udp and 53/tcp from the cluster CIDR, because containers resolve names through the agent on their own node and both firewalls blocked that even on a single host; ufw hosts also need `ufw route allow in on cca0`. Each forwarding rule says when it is needed. Detection no longer mistakes an inactive ufw or a stopped firewalld for an active one. Upgrade note: rules an older `setup.sh` added stay until you remove them. |
| M287 — T19 Judges a TLS Refusal by curl's Exit Code | 287 | Test bug fix (found 2026-11-27, run 45995761994): the deploy check T19 failed when etcd's TLS refusal reached curl during send (exit 55) instead of receive (exit 56). T19 now recognizes the refusal by the TLS alert itself, so timing no longer decides the result. |
| M292 — Push E2E Runs Show Green Without Testing | 292 | Testbed (found 2026-12-01): push E2E runs could skip the cluster test and still report success, and none ran it from 2026-11-10 to 2026-12-01. Every E2E run now runs the cluster test, a run that can't fails red, and a test refuses any way of skipping it again. |
| M291 — The Ansible Roles Open etcd and Other Ports in the Host Firewall | 291 | Bug fix (found by a trial EGM review of the M286 proposal, 2026-12-01): on hosts running ufw, the Ansible common role opened 2379/tcp (etcd clients), 9770/tcp, 4789/udp and the gate ports to any source, and it set the iptables FORWARD policy to ACCEPT on every host, though CCattler manages no host firewall. The roles now change no host firewall: the ufw and FORWARD-policy tasks are gone, the controlplane run shows the firewall commands setup.sh prints, and a test fails if a role touches the host firewall again. The deploy guide names the rules earlier releases left on upgraded hosts and how to remove them. |
| M278 — A Moved Instance Keeps the Source's IP When Its Own IP Is Unknown | 278 | Bug fix (found in the M267 round-9 review, 2026-11-24): when an instance's IP could not be resolved, its state was published without an IP and the old value stayed, so after a move the target could show `running` with the source's IP and traffic went there. Now the publish after an agent starts a container, and its retries, clear an IP the agent did not resolve, while containers adopted after an agent restart keep their known IP. One gap is accepted: a target agent that crashes between the start and its first publish. |
| M230 — Hierarchical Service Names Overwrite Other Services | 230 | Bug fix (M217 security audit): a service named `web/image` or `web/instances` compiled its declaration to a key of service `web`, so applying it blanked `web`'s image or count. Service names are now one DNS label: a name with `/` is refused by apply, simulate, lint and scale, and so is a nested reference in network allow/deny. A service's tenant comes only from its `owner` field; without `owner` it is platform-scoped (only cluster-scope grants see or manage it, no tenant quota, never removed with a tenant), and an apply without `owner` removes a stored one. Team readers see a service's desired facts, status and audit entries by its owner, and a team watch ends when it misses an event. Stored names with `/` are reported at server start, and an apply that writes a key one of them collides on is refused. The unused `network/dns/{service}` facts are removed. Also fixed: cloud load balancer backends never found their node, nested services' endpoints were listed as the parent's, and tenant cleanup took services whose names merely started with the tenant's name. |
| M296 — Team Readers See Every Service's Non-Desired Facts | 296 | Bug fix (found 2026-12-07 during the M230 revision): a reader with a team-scoped `workload.read` grant got every service's effective, observed, endpoint, intent, network and derived facts through `/api/state` and `/api/watch`; only desired service facts were filtered by tenant. A team reader now gets only facts attributable to a service its tenant owns: service facts by the name in the key, instance facts through the instance's service, and only for service instances (a job named like a service is not one), decided at one store revision. Node, event, volume, route, cloud load-balancer and other unattributed facts are hidden from team readers, so `cca images` shows them nothing. A team watch starts gap-free from its snapshot and ends with "events may have been missed; reconnect" (and `cca watch` exits non-zero) when it misses events or a lookup fails, and with "visibility changed; reconnect" when an instance it shows starts belonging to another service or a job. A team reader's `cca status` lists only its services, their instances, networking and endpoints, secrets granted to its services, and node entries with aggregate health. `cca gc instances` deletes each instance in one transaction and skips an instance that changed since its scan. |
| M265 — Controllers Read Watched Prefixes at Different Revisions | 265 | Bug fix (found in the M262 testbed check, 2026-11-23): a controller read each watched prefix at a different store revision, so one reconcile could see a state that never existed (seen: the scheduler wrote unplaced facts for an instance GC had just removed). All prefixes of a reconcile are now read at one revision, in one read-only etcd transaction (one round trip instead of one per prefix). A read that fails, or that asks for more than 128 prefixes, commits nothing and is never split into separate reads. |
| M266 — Agents Rewrite Unchanged Instance State Every Second | 266 | Bug fix (found in the M262 testbed check, 2026-11-23): every agent rewrote each running instance's unchanged state and node once per second, etcd writes per instance per second that woke every controller watching instances. The agent now writes them only when they change, the controller runner no longer commits a put of a value that is already stored, and the test store treats unchanged writes in transactions like etcd, so such loops fail unit tests. Also in this release: `golang.org/x/net` v0.64.0 and Go 1.26.12, for CVE-2026-97044 and CVE-2026-97047 (excessive CPU on a long invalid hostname, and on a backend returning very many trailers). |
| M298 — Memory Store Watch Replay Drops Events Silently | 298 | Bug fix (found 2026-12-08 during M296): a memory-store watch that starts from a past revision dropped replayed events without an overflow marker once its buffer was full (the memory store serves tests and the single-process modes). A replay that does not fit now delivers only the overflow marker, at once and without any replayed event; the controllers' event projector then resyncs and opens a new watch, and a team watch ends with "events may have been missed; reconnect". |
| M303 — Release Several Milestones at Once | 303 | Tooling (2026-12-10): `scripts/release.sh` releases a bundle of milestones under one tag (`scripts/release.sh M266,M298 v1.111.0-beta`), with a changelog line for each milestone from its own row and a status line, commit and tag that name every one; it checks everything before writing anything, and a test runs it on a fixture repository. |
| M304 — Store Contract Suite | 304 | Tests (user decision 2026-12-10): one contract suite proves that the in-memory store and etcd give the same guarantees: reads and writes, revisions, transactions and compare-and-swap under concurrent writers, watch order, replay, overflow, compaction and recovery, leases, and closing. The in-memory store now reports that it has no leases instead of granting leases it never enforced, and refuses lease IDs it never granted. Fixed along the way: the in-memory store could deliver concurrent writers' watch events out of revision order, and etcd reported an oversized transaction with its own error instead of `ErrTransactionTooLarge`. The suite runs on a real etcd in the required CI test job, and a store backend the server accepts without contract coverage fails CI. Known gaps are listed by milestone and fail the suite once fixed. One etcd test harness replaces three. |
| M305 — An Idle Store Never Reports Lost Watch Events | 305 | Bug fix (found in M298, 2026-12-10): a watcher whose last event was dropped learned of the drop only when another write arrived under its prefix, so on an idle store it never did; the overflow marker now reaches the watcher within a bounded time on both stores, one marker per gap. etcd watches hold 256 events like the memory store, so one transaction at the 128-operation limit reaches a caught-up watcher whole. The gate key syncer now runs a full key sync on a missed-events marker instead of waiting up to 5 minutes. Every production watch consumer is classified (incremental, trigger-only or API stream) by a test that fails on an unlisted one, and the unused `store.ChangeStream` is removed. |
| M310 — API Watch Streams Hide Missed Events | 310 | Bug fix (found proposing M305, 2026-12-11): the API watch multiplexer sent its missed-events signal only with the next event, and cluster-scope `/api/watch` and `/api/events?follow` dropped the signal, so `cca watch` and event followers continued silently after losing events; the API streams now report the gap to the client. |
| M311 — Team Members Cannot Exec Into or Read Logs of Their Own Instances | 311 | Bug fix (filed 2026-12-11): the node debug proxy checked every capability at cluster scope, so `workload.exec` and `workload.read` granted to a team did nothing for `cca exec` and `cca logs`; exec and logs are now checked at the instance's team scope, and node-level debug endpoints stay cluster-only.<br><br>`cca exec` now caps combined stdout and stderr output at 4 MiB. When output exceeds the limit, the agent attempts bounded cleanup of the exec command and processes it can safely attribute to that exec. The CLI reports truncation and the cleanup outcome, then exits 1. Exec probe output is bounded too, without changing probe success semantics: the result still follows the command's exit status. |
| M312 — The Push Run Deploys No Real Application | 312 | Testbed (filed 2026-12-12): the E2E push run deployed only whoami, so no real application ran on push; WordPress (MariaDB, WordPress, nginx through the VIP and the TLS gate) now runs with whoami on the push cluster, and the hourly cluster health check watches that cluster. |
| M316 — An Agent Without a Storage Backend Silently Ignores Persistent Volumes | 316 | Bug fix (found 2026-12-14 during M312): an agent started without `--storage-backend` started instances that declare a volume with nothing mounted and no warning, so their data was lost when the container was recreated. **BREAKING:** such an instance now does not start on that agent. Its status reason names the missing flags, the agent logs it, and it starts once the agent has a backend. The start also waits, instead of running without the mount, when the volume declarations cannot be read or a volume's host path cannot be resolved. Instances without volumes run as before. Migration: give the agent `--storage-backend` (`local` or `nfs`) and `--storage-dir <path>`, either through the new `cca init` flags of the same names (a pair, no default) or in the agent unit you manage. Configure storage before restarting the agent: an orderly agent stop ends its containers, and without a backend the instances with volumes do not start again and show `pending` with that reason. A container that survived an unclean agent failure keeps running, and the agent logs a warning naming it. Data written so far is in the container, not in the volume. `cca agent --storage-dir` without `--storage-backend` is now refused. |
| M320 — A Volume Recorded as Attached to No Node Is Never Usable Again | 320 | Bug fix (found 2026-12-16 during M316): the agent saved an exclusive volume's attachment as separate store writes. A failed write or an agent crash between them could leave the volume attached to no node, and its instance stayed `pending` until the store was repaired by hand. A local volume's home node was saved in a further write whose failure was only logged, and without it a node failure could start the instance on another node against an empty directory. The whole attachment, home node included, is now saved in one write that only the node the instance is placed on can make. Such volumes recover by themselves, and a volume without a home node stays on its node until the agent records one. |
| M326 — A Restarted Instance Leaves Its Volume Marked Available While In Use | 326 | Bug fix (found 2026-12-16 by M316's volume recreation check): after `cca restart` or a rollout of an instance with an exclusive volume, when the replacement started on the same node before the old instance was removed, removing the old instance marked the volume `available`. `cca get volumes` then showed an in-use volume as available and named the stopped instance. The volume now stays attached to the running instance. |
| M330 — Instances Held by the Initial Placement Grace Period Read as a Capacity Shortage | 330 | Bug fix (found 2026-12-19 while reproducing M329): during the scheduler's 10 s initial placement grace period, every held instance was recorded as unplaced for `insufficient_capacity` although the nodes had room. The simulated cluster autoscaler in the demos and the in-memory `cca apply` added an agentless node per held instance, and the instances were then placed on those nodes and never started. The held instances no longer read as a capacity shortage. |
| M329 — The Storage Demo Exits Before Postgres Is Placed | 329 | Demo bug (found 2026-12-17 during M320's review): the storage demo printed "Could not determine which node runs postgres" and exited, on M320 and on the build before it, so the volume failover it should show never ran. The demo now shows the failover, or the cause is a product defect and is fixed as one. |
| M213 — VIP Pool Allocation | 213 | Bug fix: VIP allocation takes highest octet + 1 with no bound or reuse; after 254 allocations it emits `.255`, then invalid addresses. Lowest free address in `--vip-cidr`, explicit exhaustion. |
| M372 — A Slow Init Step Keeps a Restarted Node Off the Network | 372 | Bug fix (found 2026-12-27 in Deploy Testbed run 52096075868): after an agent restart or a reboot, a node reached no service address and no container on another node until its first pass over the instances had ended, which a waiting init step could delay for minutes. |
| M373 — A Service With Little Traffic Uses Only One Instance | 373 | Bug fix (found 2026-12-27 after E2E run 52145267728): with nftables and iptables, connections about a second or more apart all went to a service's first instance, because every rewrite of the rules started the turn-taking again. New connections are now spread at random, as with eBPF. |
| M377 — A Stopped Server Keeps the Leadership | 377 | Bug fix (found 2026-12-28 in Test run 52190444343): a leading server that was stopped normally kept its leadership lease and did not stop its controllers, so no server ran controllers for up to 20 s. It now ends its controllers, releases the lease and only then exits. |
| M360 — After an Agent Crash, a Container Cannot Start Again under Its Own ID | 360 | Product bug (found 2026-12-25): an agent that took over containers of a killed agent did not remove their network namespaces when it stopped them; the next start under the same ID failed with `create netns file: operation not permitted`, and the instance was replaced. The namespace and its address are now released for containers of an earlier agent too. |
| M367 — A Restarted Container Cannot Be Reached for Half a Minute | 367 | Product bug (found 2026-12-26): a container that was restarted kept its IP address but got a new hardware address, so its machine could not reach it for up to about 40 seconds and its probes failed. It now keeps both, and it starts only after its network answered. |
| M370 — A Restarted Agent Ends a Drain or a Disable | 370 | Bug (found 2026-12-26 with M368, seen on cca-iso): when the agent of a drained or disabled node restarts, for example by a reboot, the node becomes `alive` and gets instances again, without `cca enable-node`. |
| M358 — Two Containers Can Use One Exclusive Volume | 358 | Product bug (found 2026-12-24): when an instance was replaced under a new ID on the same machine, its new container started before the old one had stopped, so both used the same exclusive volume for a moment. An exclusive volume now has one running container at a time. **BREAKING:** several instances of one service, or several services, on one exclusive volume no longer run together on one machine: the second one waits (WordPress with 2 instances on a local volume). A rollout of a service with an exclusive volume stops the old instance before it starts the new one, so it has an interruption; with `max_unavailable 0` it does not proceed. An unreachable machine now keeps its exclusive volumes with every storage backend; a command to confirm that a machine is lost does not exist yet. See Upgrading. |
| M368 — A Drained Stateful Instance Never Comes Back | 368 | Product bug (found 2026-12-26): `cca enable-node` left the marks of an earlier drain, so a drained stateful instance stayed pending for ever. Enabling a node now ends its drain. |
| M366 — Disabling a Dead Node Hides Its Failure | 366 | Product bug (found 2026-12-26): disabling or draining a node that was already unreachable removed the failure marks of its instances, so they counted as present and were not replaced. | 0S | done, released in v1.121.2-beta (fixed within M370), closed 2026-12-28 |
| M374 — An Instance Stays Stuck When the Agent Stops While Starting Its Container | 374 | Bug fix (found 2026-12-27 during M373's cluster tests): when an agent stopped, restarted or was killed while it started a container, a `runc init` process could stay behind, and the instance stayed `pending` until somebody ended the process. A stopping agent now finishes or undoes the start, and the next agent removes a leftover once it is proven that the container never ran; the instance starts again under the same ID and with the same address. Without that proof the container is kept and the reason is reported; this can still happen when an agent is killed in the last moments of a start. | 0S | done, released in v1.121.3-beta, closed 2026-12-29 |
| M375 — An Extra Address on `lo` Cuts a Node Off from Containers on Other Nodes | 375 | Bug fix: on a node with an extra address on its loopback interface, or with another network card listed before its own, neither the node nor its containers got an answer from containers on other nodes. They do now. Changed behaviour: a container reached from another node sees that node's tunnel address (the first address of its container subnet) as the client, no longer the node's own address; applications that allow clients by node address have to allow the cluster's container range. | 0S | done, released in v1.121.4-beta, closed 2026-12-29 |
| M379 — An Instance Is Shown as Running While It Has No Container | 379 | Bug (found 2026-12-29 during M375's testbed run): when the agent of a machine is restarted, for an upgrade too, the machine's instances stay `running` with their old address until they are started again, although their containers are gone. Service addresses go on sending connections to them, which then hang; a readiness probe does not prevent it. Fix: a stopping agent first records its instances as `pending` with a reason and waits until they have left their services, a starting agent does the same for instances whose container is gone, before it starts any; a service with only one instance on the node is interrupted 4 to 5 s longer at each agent restart. | 0S | done, released in v1.121.5-beta, closed 2026-12-30 |
| M376 — After a Firewall Flush, Containers Cannot Reach Machines Outside the Cluster | 376 | Bug (found 2026-12-27 during M373's cluster tests): when all firewall rules of a node are flushed, running containers lose their connections to machines outside the cluster and do not get them back while they run. Services and containers on other nodes recover by themselves. Fix: the agent keeps one masquerade rule of its own for the node's container subnet, checked every second with every data plane; `cca describe node` shows when it cannot. | 0S | done, released in v1.121.6-beta, closed 2027-01-01 |
| M381 — Stopping an Instance Holds Up All Work on Its Machine | 381 | Bug (found 2026-12-30 while testing M379): while an instance with a long `termination_grace_period` is being stopped, the agent of its machine starts and stops no other instance. With Airflow's worker (600 s) a new instance waited for more than 3 minutes. Fix: stops run beside the agent's loop, and what follows a stop still waits until the container is confirmed gone; an instance restarted in place leaves its service when its stop begins, and it and a replacement waiting for its volume say what they wait for and until when; a container that was created and never started is killed at once instead of holding up every start on the machine. | 0S | done, released in v1.121.6-beta, closed 2027-01-01 |
| M384 — A Container Gets No Answer When a Service Address Picks the Container Itself | 384 | Bug fix: a container did not reach itself. Nothing in it could connect to `127.0.0.1` or its own IP, and a call to the address of its own service got no answer when the address picked that same container (with three instances about one call in three). Both now answer, with every data plane. Changed behaviour: software that listens on or connects to `127.0.0.1` inside its container now works. Running containers get this at their next start; an upgrade that restarts the agent starts them again. | 0S | done, released in v1.121.7-beta, closed 2027-01-01 |

**Start with M1.** If the reconciliation loop and fact store work correctly, everything else layers on top. If they don't, nothing else matters.
