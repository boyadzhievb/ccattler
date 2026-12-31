# etcd Key Layout & Consistency Model

The store schema for CCattler. Every key lives under a top-level prefix that separates desired state from observed state — this boundary is the foundation of the security model and the reconciliation loop.

## Key Hierarchy

```
/ccattler/
├── desired/                        # what the world should look like (written by users + policy controllers)
│   ├── service/{name}              # service definition
│   ├── service/{name}/image
│   ├── service/{name}/instances
│   ├── service/{name}/expose/{port}
│   ├── service/{name}/resources/cpu
│   ├── service/{name}/resources/memory
│   ├── service/{name}/health/method
│   ├── service/{name}/health/path
│   ├── service/{name}/health/interval
│   ├── service/{name}/autoscale/metric
│   ├── service/{name}/autoscale/threshold
│   ├── service/{name}/autoscale/min
│   ├── service/{name}/autoscale/max
│   ├── service/{name}/placement/architecture
│   ├── service/{name}/placement/zone
│   ├── service/{name}/update/max_unavailable  # integer; only when set in update {} (unset: 25 % of expected, rounded down, M241 D12)
│   ├── service/{name}/update/max_extra        # integer; only when set in update {} (unset: 25 % of expected, rounded up; both 0 → max_unavailable 1, M241 D12)
│   ├── service/{name}/update/progress_deadline  # Go duration; no progress this long → rollback (default 10m, M241)
│   ├── service/{name}/update/min_healthy_time   # Go duration ≥ 0; a new instance counts for a rollout once it ran this long since its last start (and is ready, when probed; default 10s, M241 D10)
│   ├── service/{name}/rollout/paused         # "true" pauses the stops of a rollout
│   ├── node/{id}/administrative_state        # "disabled" | "draining"; missing = available; only the API writes it (M370)
│   ├── secret_generation/{name}    # secret value generation (decimal): 1 on create, +1 only when `cca secret set` stores a different value; read by agents into the config hash (M236, Flow 16)
│   ├── volume/{name}               # volume definition
│   ├── volume/{name}/size
│   ├── volume/{name}/persistent
│   └── volume/{name}/access_mode
│
├── effective/                      # derived desired state (computed from intent layers)
│   └── service/{name}/instances    # the actual target after user + autoscaler + policy
│
├── observed/                       # what the world actually looks like (written by node agents)
│   ├── node/{node-id}              # node registration
│   ├── keyring/replica/{node-id}   # a server's report under a 30 s lease (M178); node_administrative_state says it knows that state (M370 D12)
│   ├── node/{node-id}/state        # alive | unreachable: what the node reports; the administrator's decision is desired/node/{id}/administrative_state (M370, Flow 48)
│   ├── node/{node-id}/volume_conflict/{volume}  # JSON {host_path, instances (a foreign one as container/NAMESPACE/NAME, without namespaces container/NAME), unknown_owner}: no further container gets the volume; written and deleted only by that node's agent (M358, Flow 41)
│   ├── node/{node-id}/network_leftovers  # JSON {failed, preserved, waiting, entries[≤10]{name, path, reason}}: container networks not released, waiting for their turn, or kept without proof of ownership; written and deleted only by that node's agent (M360, Flow 45)
│   ├── node/{node-id}/container_egress   # JSON {reason, since}: why the node's containers may have no way out of the cluster; only while there is a problem; written and deleted only by that node's agent (M376)
│   ├── node/{node-id}/container_owner  # 32 hex digits, created once (create-only compare) by that node's agent with the nerdctl runtime; label ccattler.agent.owner of its containers (M358)
│   ├── node/{node-id}/capacity/cpu
│   ├── node/{node-id}/capacity/memory
│   ├── node/{node-id}/available/cpu
│   ├── node/{node-id}/available/memory
│   ├── node/{node-id}/architecture
│   ├── node/{node-id}/zone
│   ├── instance/{instance-id}                # instance existence (root marker)
│   ├── instance/{instance-id}/service        # which service this belongs to
│   ├── instance/{instance-id}/node           # which node it runs on
│   ├── instance/{instance-id}/state          # pending | starting | pulling | image-pull-backoff | waiting-for-secrets | running | crash-loop-backoff | failed | stopped
│   ├── instance/{instance-id}/image          # image the agent last started (shadowed by derived/instance/{id}/image in merged reads)
│   ├── instance/{instance-id}/incarnation    # incarnation the agent last started the container on; written with the start, guarded like every agent write (M339)
│   ├── instance/{instance-id}/ip             # assigned overlay IP
│   ├── instance/{instance-id}/health         # healthy | unhealthy | unknown
│   ├── instance/{instance-id}/created-at     # RFC3339 timestamp (write-once)
│   ├── instance/{instance-id}/started_at     # RFC 3339 (with fractions) of the last container start, rewritten at every start incl. in-place restarts, before the state; rollout min_healthy_time runs from it (M241 D10)
│   ├── instance/{instance-id}/hostport       # legacy single host port
│   ├── instance/{instance-id}/hostport/{port}  # per-container-port host port mapping
│   ├── instance/{instance-id}/exit-reason    # "OOMKilled" or "exit(N)"; deleted by the instance controller when it creates the ID again (M241 2f)
│   ├── instance/{instance-id}/last_exit      # how the container last exited ("exited with code 1"); kept after the restart, for the rollback reason (M241)
│   ├── instance/{instance-id}/restarts       # in-place restart count (integer), written by the agent from the first restart (M233); deleted by the instance controller when it creates the ID again (M241)
│   ├── instance/{instance-id}/config-hash    # SHA256 of config inputs
│   ├── instance/{instance-id}/pull-status    # JSON: {error, attempts, retryAfter, image}
│   ├── instance/{instance-id}/status-reason  # human-readable reason string
│   ├── instance/{instance-id}/init-progress  # JSON init step progress
│   ├── instance/{instance-id}/probe-progress # JSON probe failure counts
│   ├── instance/{instance-id}/ordinal        # stateful instance ordinal index
│   ├── instance/{instance-id}/init/step/{index}/state   # per-step init result
│   ├── instance/{instance-id}/init/step/{index}/reason  # per-step failure reason
│   ├── instance/{instance-id}/probe/{probeType}         # per-probe result (startup/liveness/readiness)
│   ├── volume/{name}/state                   # available | attached | detaching | migrating (shared: StorageController only). detaching: written only by the agent of the record's node, during a release (M326, Flow 41)
│   ├── volume/{name}/node                    # exclusive volume: attached node (kept after a release)
│   ├── volume/{name}/instance                # exclusive volume: claimant instance (bookkeeping of the claim); absent after a release (M326)
│   ├── volume/{name}/mount_path              # exclusive volume: host mount path
│   ├── volume/{name}/home_node               # node-local volume: node that holds the data (agent: attach transaction or repair, create-only; Flow 26)
│   ├── volume/{name}/locality                # node | network (agent: attach transaction or repair; absent = written before M320, counts as node)
│   ├── volume/{name}/access                  # "shared" when ReadWriteMany (absent = exclusive)
│   └── volume/{name}/attachment/{node}/{instance}  # shared volume: host mount path (Flow 14)
│
├── derived/                        # controller-derived state (not agent observations)
│   ├── service/{name}/rollout/state          # rolling | complete | rollback | rolled-back | stalled (Flow 34)
│   ├── service/{name}/rollout/previous_image # known-good image a rollback goes back to; deleted when the run ends
│   ├── service/{name}/rollout/target_image   # image the rollout (or rollback) moves to (M241)
│   ├── service/{name}/rollout/revision       # rollout counter
│   ├── service/{name}/rollout/history/{rev}  # previous image of rollout {rev}
│   ├── service/{name}/rollout/surge_allowance  # max_extra while rolling, deleted with the last old instance; never for stateful or per-node services (M241 D14)
│   ├── service/{name}/rollout/failures       # new-image restarts + failed instances while rolling (M241)
│   ├── service/{name}/rollout/reason         # what a rollout in progress waits for (M241)
│   ├── service/{name}/rollout/rollback_reason  # why the last rollback happened; kept until the next rollout (M241)
│   ├── service/{name}/rollout/progress_at    # RFC 3339 time of the last progress; absent while paused (M241)
│   ├── service/{name}/rollout/running_new    # healthy target-image instances last seen (M241 D10)
│   ├── service/{name}/rollout/started_at     # RFC 3339 time the rollout or its rollback started; failures count only new instances created since (M241 D13)
│   ├── service/{name}/rollout/rolled_back_image  # image the last rollback moved away from; apply warns on it (M241 D9)
│   ├── service/{name}/rollout/rolled_back_at # RFC 3339 time of the last rollback (M241 D9)
│   ├── instance/{instance-id}/image          # image recorded at creation (instance controller) or replacement (failure controller); the agent starts and restarts the instance only with it (M241)
│   ├── instance/{instance-id}/init/phase     # pending | running | complete | failed
│   ├── instance/{instance-id}/drain_since    # Unix millis when drain began
│   ├── instance/{instance-id}/drain_readiness  # readiness override during drain
│   ├── instance/{instance-id}/incarnation    # how often the ID was re-created; written only by the instance controller in the creation group; every agent write compares it (M339, Flow 43)
│   ├── instance/{instance-id}/node_failure   # "true" when node is unreachable
│   ├── instance/{instance-id}/controller_stopped  # "true" when replaced by failure controller
│   ├── crash-loop/{serviceName}              # JSON: {count, since} — crash-loop backoff + circuit breaker
│   ├── node/{nodeID}/drain/started           # Unix millis when node drain began
│   ├── node/{nodeID}/drain/initiator         # who initiated the drain
│   ├── node/{nodeID}/drain/complete          # drain completion marker
│   ├── node/{nodeID}/drain/evict/{id}        # the agent runs no instance with a mark; drain/* is deleted by the drain controller once the node is alive, the mark of an instance running there once it stopped (M368, Flow 47)
│   ├── node/{nodeID}/pressure                # node pressure state
│   ├── scheduler/initial_placement_grace/started_at  # Unix millis the scheduler began holding the first placement; the hold ends at start + grace period (scheduler only, M330, Flow 42)
│   └── credential/{instance-id}/{identity}/  # broker credential lifecycle
│
├── placement/                      # scheduling decisions (written by scheduler)
│   └── instance/{instance-id}      # value = node-id
│
├── network/vip/                    # service virtual addresses (written only by the network controller, M213)
│   ├── service/{name}              # the address, from --vip-cidr; DNS and the agents read it
│   ├── service/{name}/port         # the service's first exposed port
│   └── unassigned/service/{name}   # why a service has no address (pool full); goes once it has one, is deleted or exposes no port
│
├── endpoint/                       # derived network state (written by network controller)
│   └── service/{name}/{instance-id}  # value = {ip, port}
│
├── intent/                         # intent layers for multi-writer resolution
│   ├── user/service/{name}/instances
│   ├── autoscaler/service/{name}/instances
│   └── policy/service/{name}/instances
│
├── lease/                          # TTL leases for liveness
│   └── node/{node-id}             # etcd lease ID, expires if agent stops renewing
│
├── event/                          # append-only history (not authoritative)
│   └── {timestamp}-{sequence}     # value = {type, subject, detail}
│
├── auth/                           # authorization declarations (compiled from DSL)
│   ├── role/{name}/
│   │   ├── capability/{cap}       # value = "true" — capability granted by this role
│   │   └── scope/{path}           # value = "true" — scope restriction (empty = cluster)
│   ├── grant/{kind}/{principal}/
│   │   └── role/{role}            # value = "true" — role bound to principal
│   └── group/{name}/
│       └── member/{id}            # value = "true" — member in this group
│
├── audit/                          # persisted authorization audit log
│   └── {sequence}                 # value = JSON {timestamp, principal, action, target, decision}
│
└── schema/                         # plugin fact type registrations
    └── {fact-type}                # value = {fields, types, constraints}
```

## Key Design Decisions

### 1. Desired / Observed Separation

The most important structural choice. These two trees are written by different actors with different trust levels:

| Tree | Writers | Trust |
|------|---------|-------|
| `desired/` | Users, policy controllers, autoscaler | Trusted — authenticated, authorized |
| `observed/` | Node agents | Partially trusted — can only report reality |
| `derived/` | Controllers | Trusted — computed from desired + observed facts |
| `placement/` | Scheduler | Trusted — control plane component |
| `endpoint/` | Network controller | Trusted — derived from observed |
| `effective/` | Intent resolver | Trusted — computed from intent layers |

A compromised node agent can write to `observed/` but never to `desired/`.

### 2. Instance Identity

Instances get short random IDs (e.g., `a8f31`), not sequential numbers. They are internal bookkeeping, not user-facing objects.

```
/ccattler/observed/instance/a8f31/service     → "web"
/ccattler/observed/instance/a8f31/node        → "node-2"
/ccattler/observed/instance/a8f31/state       → "running"
/ccattler/observed/instance/a8f31/created-at  → "2026-10-28T13:00:00Z"  (write-once, RFC3339)
```

### 3. Flat Facts, Not Nested Objects

Each fact is its own key. This enables:
- Fine-grained watches (`Watch("/ccattler/observed/instance/")` for all instance changes)
- Atomic updates to individual fields without read-modify-write on a blob
- Prefix scans to answer specific queries

#### Service names and field roots (M230)

A service's facts are `{prefix}/service/{name}` (the declaration marker, empty value) and
`{prefix}/service/{name}/{field path}`, for the prefixes `desired`, `effective`, `observed`, `intent/user`,
`intent/autoscaler` and `derived`. A new service name is **one DNS label** (`checkout`), so the name is always the
first segment and the rest is the field path. The team is not in the name: it is the owner fact
`desired/service/{name}/owner`, written only when the configuration says `owner <tenant>`; without it the service is
platform-owned.

- The first segment of a field path is a **field root** (`image`, `instances`, `resources`, `scale`, `placement`,
  `owner`, …). The one set lives in `types/service_names.go`; a test checks every service key constructor in package
  `types` against it.
- Names stored before the rule may hold `/` (`payments/checkout`). Readers keep splitting service keys only through
  `types.SplitServiceFactKey` (left to right: first segment, then the first root starts the field; no root is the
  marker), so such a service keeps its own facts. A stored name with a reserved segment after its first (`web/image`,
  a root or `port`, `allow`, `uses`) shares a key with another service and is reported at startup. Keys whose name is
  followed by a fixed number of segments (`endpoint/service/{name}/{instance}/{port}`,
  `network/vip/service/{name}/port`) are split from the end.

```
desired/service/checkout                          → ""            marker of checkout
desired/service/checkout/image                    → "api:1"       checkout, field image
desired/service/checkout/owner                    → "payments"    checkout is owned by tenant payments
effective/service/checkout/resources/cpu          → "500"         checkout, field resources/cpu
desired/service/image/image                       → "nginx:1.28"  flat service "image", field image
desired/service/payments/checkout/image           → "api:0"       stored before M230: payments/checkout, field image
```

The write checks, the owner rules, the declaration marker and what happens to names stored before the rule are in
Flow 32 of [runtime-invariant-flows.md](runtime-invariant-flows.md#flow-32-service-names-and-fact-keys-m230); the
behaviour is specified in `service-naming` and `service-ownership`.

### 4. Revisions & Optimistic Concurrency

etcd provides a global revision number. Every key mutation increments it. Transactions use revision-based compare-and-swap:

```
Transaction:
    IF   /ccattler/desired/service/web  mod_revision == 8172
    THEN PUT /ccattler/desired/service/web/instances = 5
    ELSE FAIL (re-read and retry)
```

An apply stores what makes a service start in one transaction, after every other fact it stores
([Flow 44](runtime-invariant-flows.md#flow-44-a-new-service-starts-only-when-completely-stored-m313)):
`desired/service/{svc}`, the `desired/`, `intent/user/` and `effective/` instance counts, both `stateful` keys and
`placement/mode`. The intent resolver commits a per-node service's effective count and `placement_mode` together.

This prevents two schedulers from double-placing an instance:

```
Transaction:
    IF   /ccattler/placement/instance/a8f31  create_revision == 0  (does not exist)
    THEN PUT /ccattler/placement/instance/a8f31 = "node-2"
    ELSE FAIL (already placed by another scheduler)
```

### 5. Leases for Node Liveness

Each node agent creates an etcd lease with a TTL (e.g., 30s) and continuously refreshes it.

```
Lease: id=abc123, ttl=30s
Key:   /ccattler/lease/node/node-1  →  lease_id=abc123
```

If the agent crashes or the network partitions, the lease expires. A watcher on `/ccattler/lease/node/` detects the expiry and sets:

```
/ccattler/observed/node/node-1/state → "unreachable"
```

This triggers the failure controller.

### 6. Watches by Prefix

Each controller watches only the prefixes it cares about:

| Controller | Watches |
|------------|---------|
| Instance controller | `desired/service/`, `effective/service/`, `observed/instance/`, `derived/instance/`, `placement/` |
| Scheduler | `placement/`, `observed/node/`, `desired/node/` (administrative state, M370), `observed/instance/`, `desired/service/`, `effective/service/` (resources, M243), `derived/scheduler/invalid_resource_request/`, `derived/node/` (pressure, M267), `derived/scheduler/rebalanced/` (own move times, the 10 min move cooldown, M267 D4), `derived/scheduler/initial_placement_grace/` (own start of the initial placement hold, M330) |
| Network controller | `observed/instance/`, `placement/`, `desired/service/` |
| Storage controller | `desired/volume/`, `observed/volume/`, `placement/` |
| Autoscaler | `observed/telemetry/`, `desired/service/`, `effective/service/` |
| Failure controller | `observed/instance/`, `derived/instance/`, `derived/crash-loop/` |
| Node-failure controller | `lease/node/`, `observed/node/`, `observed/instance/`, `derived/instance/`, `placement/` |
| Intent resolver | `intent/`, `desired/service/` |
| Init controller | `observed/instance/`, `desired/service/`, `derived/instance/` |
| Rollout controller | `desired/service/`, `effective/service/`, `observed/instance/`, `derived/instance/`, `derived/service/`, `derived/scheduler/unplaced/`, `placement/` |

### 7. Intent Layer Resolution

When multiple writers can set `desired_instances`, each writes to its own intent prefix:

```
/ccattler/intent/user/service/web/instances        → 3
/ccattler/intent/autoscaler/service/web/instances   → 5
/ccattler/intent/policy/service/web/instances       → (not set)
```

The intent resolver watches all `/ccattler/intent/` changes and computes:

```
effective = clamp(autoscaler_value, user_min, user_max)
```

Writes the result to:

```
/ccattler/effective/service/web/instances → 5
```

The instance controller watches `effective/`, not `desired/` or `intent/`.

## Example: Full Lifecycle of `service web { instances 3 }`

### 1. User applies config

```
PUT /ccattler/desired/service/web              → {}
PUT /ccattler/desired/service/web/image        → "nginx:1.28"
PUT /ccattler/desired/service/web/instances    → 3
PUT /ccattler/desired/service/web/expose/8080  → {}
PUT /ccattler/intent/user/service/web/instances → 3
```

### 2. Intent resolver computes effective state

```
PUT /ccattler/effective/service/web/instances → 3
```

### 3. Instance controller sees desired=3, actual=0

Creates 3 instance placeholders:

```
TXN: IF effective/service/web mod_revision == current
PUT /ccattler/observed/instance/a8f31/service → "web"
PUT /ccattler/observed/instance/a8f31/state   → "pending"
PUT /ccattler/observed/instance/b72c9/service → "web"
PUT /ccattler/observed/instance/b72c9/state   → "pending"
PUT /ccattler/observed/instance/c913d/service → "web"
PUT /ccattler/observed/instance/c913d/state   → "pending"
```

### 4. Scheduler places instances

```
TXN: IF placement/instance/a8f31 create_revision == 0
PUT /ccattler/placement/instance/a8f31 → "node-1"

TXN: IF placement/instance/b72c9 create_revision == 0
PUT /ccattler/placement/instance/b72c9 → "node-2"

TXN: IF placement/instance/c913d create_revision == 0
PUT /ccattler/placement/instance/c913d → "node-3"
```

### 5. Node agents observe placements, start containers

Node-1 sees `/ccattler/placement/instance/a8f31 → "node-1"`, pulls nginx:1.28, starts container.

Reports back:

```
PUT /ccattler/observed/instance/a8f31/node        → "node-1"
PUT /ccattler/observed/instance/a8f31/state       → "running"
PUT /ccattler/observed/instance/a8f31/image       → "nginx:1.28"
PUT /ccattler/observed/instance/a8f31/ip          → "10.100.1.5"
PUT /ccattler/observed/instance/a8f31/health      → "healthy"
PUT /ccattler/observed/instance/a8f31/created-at  → "2026-09-06T18:42:00Z"
```

### 6. Network controller derives endpoints

```
PUT /ccattler/endpoint/service/web/a8f31 → {"ip": "10.1.0.5", "port": 8080}
PUT /ccattler/endpoint/service/web/b72c9 → {"ip": "10.1.0.9", "port": 8080}
PUT /ccattler/endpoint/service/web/c913d → {"ip": "10.1.0.12", "port": 8080}
```

### 7. Service is live

DNS resolves `web` → `{10.1.0.5, 10.1.0.9, 10.1.0.12}`.

## Example: Node Failure

### Node-2 crashes

```
Lease /ccattler/lease/node/node-2 expires (TTL=30s, no refresh)
```

### Failure controller detects

```
PUT /ccattler/observed/node/node-2/state → "unreachable"
```

### Instance controller sees instance on dead node

```
b72c9 was on node-2, now unreachable
desired=3, healthy=2
→ create replacement instance d41ab, state=pending
```

### Scheduler places replacement

```
TXN: PUT /ccattler/placement/instance/d41ab → "node-3"
```

### Network controller updates endpoints

```
DELETE /ccattler/endpoint/service/web/b72c9
PUT    /ccattler/endpoint/service/web/d41ab → {"ip": "10.1.0.17", "port": 8080}
```

System converged. No component called another. All communication through state.

## Network Partition Behavior

### Partition: nodes can't reach etcd

- Nodes keep running workloads (cached desired state)
- Leases expire in etcd → control plane marks nodes unreachable
- Control plane may create replacement instances on reachable nodes
- When partition heals: agents re-report observed state, duplicates detected and reconciled
- Reconciliation must handle "instance running on two nodes" by preferring the newer placement and stopping the stale one

### Partition: etcd loses quorum

- etcd rejects all writes (safety)
- Controllers stall (no watches fire, no transactions succeed)
- Node agents keep running containers (last known state)
- When quorum restores: watches resume, controllers reconcile, system converges

### Design invariant

Temporary control-plane failure must never automatically destroy data-plane availability.
