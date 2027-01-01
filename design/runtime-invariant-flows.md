# Runtime Invariant Flows

Cross-component configuration chains that must stay consistent. Each flow describes a path where a mismatch between components causes a hard-to-diagnose runtime failure.

Updated: 2026-10-21

---

## 1. Init Container Environment Parity

**Chain:** `agent/agent.go:buildRuntimeSpecForInstance` → `agent/init.go:runInitCommand` → `runtime/container.go:ExecInit`

Init containers (temporary `nerdctl run --rm` containers for `init { exec "..." }` blocks) must receive the same network, DNS, and env vars as the main container.

**What must match:**
- Network: init container is on the same overlay network (e.g. `cca-net`)
- DNS: same `--dns` and `--dns-search` flags as the main container
- Env vars: same service config env vars (so init steps can access DB connection strings, etc.)

**What intentionally differs:**
- No allocated IP (init container is ephemeral)
- No config file bind-mounts (these are for the main workload)
- No secret file mounts (use connection probes for secret-dependent checks)
- No port mappings or resource limits

**Shell:** `ExecInit` uses `bash -c` (not `sh -c`) because the `cca-secret` helper uses a hyphen in its name, which POSIX sh (dash) rejects.

**Past bugs:** Init containers ran without network or env vars, causing `airflow db check` to fail because it couldn't reach `metadata-db` and didn't have `AIRFLOW__DATABASE__SQL_ALCHEMY_CONN_CMD`. Fixed 2026-10-14.

---

## 2. DNS Configuration Chain

**Chain:** Host resolv.conf → VM dnsmasq → `cca server --dns` → container `--dns` flag → `--dns-search` domain

**What must match:**
- `network.DefaultDNSDomain` in `network/dns.go` must equal `runtime.defaultDNSSearchDomain` in `runtime/container.go` (both `cca.local` — independently declared constants)
- DNS server listens on `--dns-listen` address (default `:15353`)
- Container `--dns` flag is set to the agent's `advertiseAddress` (not 127.0.0.1)
- VM dnsmasq must forward `*.cca.local` queries to the CCattler DNS port

**Invariants:**
- Upstream DNS must be derived from the VM's default gateway, not hardcoded (air-gap support)
- If dnsmasq scope isn't limited to `cca.local`, it breaks general DNS
- DNS resolution only works after VIPs exist in the store (service must be deployed first)

**Past bugs:** Hardcoded 8.8.8.8/1.1.1.1, dnsmasq reconfiguring all DNS, upstream DNS derived from wrong interface. Multiple fixes in commits `9074d96` through `9538c28`.

---

## 3. Secret Master Key Distribution

> Replaced by [Flow 27](#flow-27-secret-delivery-m174) in M174: nodes no longer receive the key and agents do not decrypt. The control plane still loads `/etc/ccattler/secret-master.key` until M177 replaces it with a fresh root key.

**Chain:** `cca server` (generates/loads key) → `cca join` (receives in enrollment response) → `cca agent` (loads from disk) → `SecretStore` envelope decryption

**What must match:** The exact same 32-byte key must exist at `/etc/ccattler/secret-master.key` on every node.

**Flow:**
1. Server generates or loads key at startup (`command_server.go:loadOrGenerateSecretMasterKey`)
2. `cca join` receives hex-encoded key in enrollment response, writes to same path
3. Agent reads key from same path (`command_agent.go:configureAgentSecretProvider`)
4. All secret decryption uses this key (AES-256-GCM envelope encryption)

**Failure mode:** If a node is provisioned without `cca join` (manual cert distribution), the master key file is missing or auto-generated (wrong key). All secret decryption silently fails with "decrypt secret" errors — no schema validation catches key mismatch.

---

## 4. mTLS Certificate Trust Chain

**Chain:** `cca server --tls` → `cca token create` → `cca join` → `cca agent --cert/--key/--ca`

**What must match:**
- CA used to sign server cert = CA that signs agent certs
- Certificate CN = node ID, and the mTLS principal is `"node:" + CN`. For enrolled nodes the CA sets the CN (Flow 11), never the CSR.
- CA fingerprint in join token must match actual CA

**Requirements:**
- Server needs `--ca-key` flag when using disk-provisioned certs (enables enrollment API)
- TLS mode switches to `VerifyClientCertIfGiven` when enrollment is enabled (so unauthenticated enrollment requests can reach the enrollment endpoint)
- Certificate `NotBefore` has 1-minute clock skew tolerance — nodes with >1min skew reject certs

**Past bugs:** Cert generation condition wrong (ctrl node is in both `controlplane` and `workers` groups), EC PARAMETERS PEM block not skipped by key loader.

---

## 5. Secret API Token Lifecycle

**Chain:** Agent registers token → injects `CCA_SECRET_URL` + `CCA_SECRET_TOKEN` into container env → `cca-secret` helper → `SecretAPIServer.authenticateRequest`

**What must match:**
- Token registered BEFORE init steps (so both init and main containers can use it)
- `CCA_SECRET_URL` uses `advertiseAddress` (not 127.0.0.1) — containers on Docker bridge can't reach localhost
- Token revoked on instance stop or start failure

**Dual mechanism:** The `cca-secret` helper script (`cat /run/cca-secrets/$1`) uses file-based mounts, NOT the HTTP API. `materializeSecretFiles` still runs even when Secret API is enabled. Both mechanisms coexist: file mounts for `cca-secret` helper, HTTP API for programmatic access.

---

## 6. Advertise Address Consistency

**Chain:** `--advertise-address` → five consumers

A single IP (`--advertise-address`) propagates to:
1. Store: `KeyObservedNodeAddress(nodeID)` for cross-host data plane resolution
2. Runtime: `containerRuntime.SetDNS(advertiseAddress)` for container DNS
3. Agent: `resolveSecretAPIBaseURL` for secret API URL in container env
4. DataPlane: local backend addresses for VIP DNAT rules
5. Debug: publishable address for debug API

**If absent:** DNS not configured on containers, data plane not enabled, secret API URL uses 0.0.0.0, cross-host networking broken. All fail silently.

---

## 7. Network IP Allocation and Endpoint Chain

**Chain:** `NetworkProvider.AllocateIP` → `runtime.Spec.IP` → `nerdctl --ip` → `EndpointController` → DNS/VIP/DataPlane

**What must match:**
- Cluster CIDR (`10.100.0.0/16`) matches nerdctl network subnet
- VIP CIDR (`10.200.0.0/24`) doesn't overlap with cluster CIDR
- `AllocateIP` is idempotent (same ID returns same IP)
- The container bridge `cca0` carries exactly one IPv4 address: the gateway (first host address) of the node's subnet `network/node/{id}/subnet`. The node subnet changes when the cluster CIDR changes (every Ansible redeploy picks a new `cluster_cidr`). Before the first container start, the agent removes every other IPv4 address from an existing `cca0`; the CNI bridge plugin then assigns the gateway. VIPs live on `cca-vip0`, never on `cca0`, so this never touches them (M222)

**What every container's network namespace has (M384, specs [container-network](../openspec/specs/container-network/spec.md) and [service-traffic](../openspec/specs/service-traffic/spec.md)).** With the containerd runtime, before a container, its init steps or its probes run:
- The loopback interface `lo` is up. The agent sets it up while it makes the namespace, before the namespace is mounted under its name; the kernel then adds `127.0.0.1` and `::1`. If that fails, nothing is mounted, the start fails and its reason names the loopback interface. Without it the container does not answer on `127.0.0.1` or its own IP, and with eBPF, which rewrites the service address while the container connects, not on the service address either.
- The container's port on the bridge has hairpin mode on (`hairpinMode` of the bridge plugin, every data plane). nftables and iptables rewrite the service address while the packet is inside the bridge; when the instance picked is the caller, the bridge must send the packet back through the port it came from.

Containers that already run get both at their next start.

**What must NOT happen:**
- A stale `cca0` address from an earlier subnet: the CNI bridge plugin refuses every container with "cca0 already has an IP address different from …" (e2e-ha runs 43719182631, 43719570654)

**The tunnel address (M375, VXLAN mode).** What a node sends into the tunnel, for itself or masqueraded for its containers and service addresses, needs a source address the other nodes can answer. `cca-vxlan0` therefore has the first address of the node's subnet as `/32` (`10.100.3.0/32` for `10.100.3.0/24`), and the kernel chooses it for all of it. Without it the kernel takes the first global address it finds, which can be an extra one on `lo` or on an earlier network card. The subnet is the one `AwaitSubnet` returned at the agent's start, the same value the container network is made from. No container is given this address (host-local starts after it), and every other node already routes the subnet here. Spec: [node-network](../openspec/specs/node-network/spec.md).

Order in one network pass:

1. The interface exists, with its MAC and MTU.
2. Runtimes that must create their container network before this address (nerdctl, which refuses a subnet in which any interface has an address) do so, with a time limit, until it has succeeded once. If the network is missing and a killed agent left the address, the address is removed first. While creation fails the address is not set and the pass fails.
3. A missing address is added first, then every other IPv4 address is removed, so the interface never has none. IPv6 link-local addresses stay. Nothing runs when it is right.
4. The routes to the peers are programmed, also when 2 or 3 failed; the pass then counts as failed. The kernel removes the routes with the last address, so this also restores them.

**The egress rule (M376, spec [node-network](../openspec/specs/node-network/spec.md)).** The plugin writes a masquerade rule per container once, at its start, so a firewall flush takes the running containers' way out. The agent keeps one rule of its own for the node's container subnet: source in the subnet, destination neither in a subnet of the node nor in `224.0.0.0/4`, masquerade. In iptables it is the chain `CCA_EGRESS` of `nat` with one plain jump from `POSTROUTING`; without iptables, the nftables table `ip cca_egress`. The name is the only mark: nothing else is searched or changed.

**Where it runs.** With a runtime whose containers use the bridge plugin, a loop of its own checks the rule, at once at the agent's start and then every second. It starts before the agent's first store write and waits for neither the store nor the data plane and tunnel loop, whose reads can hang while the store is away. `Run` returns only after it has ended, so the orderly stop never meets it.

One check, at most 5 s:

1. The interface is the plugin's: `iptables` when it can read `nat`; `nft` only when `iptables` is not installed; otherwise nothing is written and the reason is reported.
2. A right rule: nothing is written. A missing and a failed reading are different; after a failed one nothing is written.
3. Before a write, the containers' rules of `cca-net` must not be in another place (the plugin's nftables table, the other iptables variant; iptables-legacy only when `/proc/net/ip_tables_names` lists `nat`). If they are, nothing is written and both places are named.
4. The whole part is replaced in one transaction and read again.
5. After a change of the interface, our part is removed from the places not chosen, once per process and change.

A problem is logged when its reason changes and stored as `observed/node/{node}/container_egress` until it is over. It is not part of the readiness that setup steps wait for (M372). Reading and writing that fact is limited to 1 s, so a store that does not answer slows the checks by at most that.

**Cross-host traffic requires three facts:** remote node advertise address, instance host port mapping, and the endpoint fact. Missing any one causes fallback to container IP (unreachable cross-host).

---

## 8. Enrollment-to-Etcd Endpoint Discovery

**Chain:** `cca join https://server:9770 <token>` → enrollment response → `/etc/ccattler/endpoints` → `cca agent` connects to etcd

`cca join` derives the etcd endpoint from the server URL by extracting the host and assuming port 2379. Written to `/etc/ccattler/endpoints`.

**Limitation:** Assumes `etcd_host == api_server_host` and `etcd_port == 2379`. Breaks with separate etcd clusters.

---

## 9. Connection URL Assembly

**Chain:** DSL `connection` block → store facts → `assembleConnectionURL` → `materializeConnectionFiles` → bind-mounted file

**Detailed flow:**

```
1. DSL parse:
   connection airflow-db { driver "...", secret airflow.db-password, ... }
   service webserver { connection airflow-db "/run/connections/airflow-db" }

2. Compiler (lang/compiler.go):
   a. compileConnectionDeclaration → fact: desired/connection/airflow-db = {JSON}
   b. compileServiceConnectionRefFacts:
      - fact: desired/service/webserver/connection/airflow-db = "/run/connections/airflow-db"
      - auto-grant: desired/service/webserver/secret/airflow.db-password = "connection"
        (skipped if service already has an explicit secret declaration for the same name)

3. Agent reconciliation (agent/agent.go):
   a. materializeConnectionFiles reads desired/service/{name}/connection/* refs
   b. For each ref, loads desired/connection/{name} JSON definition
   c. assembleConnectionURL calls secretProvider.GetSecretForService(service, secret)
      → IsAuthorized checks desired/service/{name}/secret/{secret} exists (the auto-grant)
      → GetSecret decrypts the secret value from encrypted store
   d. Assembles URL: driver://user:password@host:port/database
   e. Writes URL to mount path (/run/connections/airflow-db)
   f. Bind-mounts file into container

4. Container reads URL via _CMD = "cat /run/connections/airflow-db"
```

**What must match:**
- Connection secret reference must name an existing secret with a grant for the service (auto-generated by compiler since M104)
- Assembled URL format must match what the application expects (e.g. `postgresql+psycopg2://...` for SQLAlchemy)
- `host` in connection definition must be resolvable from inside the container (requires DNS chain working)
- When both an explicit `secret` declaration and a connection reference the same secret, the explicit mount path takes precedence over the auto-generated "connection" marker
- Auto-grant value is `"connection"` (not an absolute path). `materializeSecretFiles` only bind-mounts secrets whose value starts with `/` — auto-grants are authorization-only, the connection URL goes to the connection mount path instead

---

## 10. Resource Limit Effective/Desired Fallback

**Chain:** DSL `resources` → `validateServiceResourceValues` (apply refuses an unreadable value) → `desired/service/{name}/resources/cpu` → vertical autoscaler → `intent/autoscaler/service/{name}/resources/cpu` → intent resolver → `effective/service/{name}/resources/cpu` → `lookupServiceResourcesFromStore` → `nerdctl --cpus`

- **One parser** (M243): every reader uses `types.ParseCPUMillicores` (millicores; bare = cores) and `types.ParseMemoryBytes` (bytes; bare = bytes). Behaviour: `openspec/specs/resource-requests`.
- **Effective first, then desired**: the agent, the scheduler (`extractServiceResourcesFromFacts`, which watches `effective/service/`), eviction and the vertical autoscaler's current value, through one rule: `types.CollectEffectiveFirstResourceValues` (the agent applies it per key). Per-kind behaviour comes from one table keyed by `types.ResourceKind` (`types.ResourceKindSpecs`). An unreadable effective value does not fall back to desired.
- **Scheduler**: requests in millicores and MiB rounded up against the node's remaining capacity; no fit → unplaced `insufficient_capacity` (cluster scaling, rollout reason, deadline rollback); while the first placement of a cluster is held, the reason is `initial_placement_grace_period`, which cluster scaling ignores (Flow 42, M330). The unplaced reason and requirements live only while the instance waits (pending, not controller-stopped, no placement): the scheduler deletes them for every other stored ID (placed, stopped, any other state, removed); its unplaced puts and deletes together are capped at 40 changes per cycle (puts first, lowest IDs first, the rest in later cycles) so placements keep room in the runner's 60-change budget, and cluster scaling counts only instances that still wait (M262). An unreadable stored value → `invalid_resource_request`, no placement, preemption or rebalance, running instances count 0, `derived/scheduler/invalid_resource_request/{svc}` shown by `cca status`.
- **Rebalance** (M267): a move goes only to a node whose remaining capacity, after the cycle's placements, preemption reservations and earlier moves, covers the instance's requests (the same check as placement) and that has no pressure marker; a moved instance stays for `rebalanceMoveCooldown` (10 min); see Flow 35.
- **Preemption** (D12): one lower-priority victim per requester, and only one whose stop makes room: its node's remaining CPU and memory plus its requests cover the requester's, on a node the requester's constraints allow. No such victim → nothing is stopped and the requester stays `insufficient_capacity`.
- **Other readers on a parse error** (logged once): agent → no limit for that resource; eviction → the instance stays a candidate in normal order, credited 0 MiB freed (never immune); autoscaler → no recommendation (logged only for a service with a vertical policy for that resource); tenant usage → left out.
- **Units written**: the autoscaler writes `750m` / `768Mi`, and deletes a resource's recommendation when the service has no `scale/vertical/{cpu|memory}/` fact (per resource). Memory is computed in whole MiB (min bound rounded up, max rounded down, current value rounded up), so an unchanged recommendation is not written again and a max that is not whole MiB is never exceeded (D7). The intent resolver deletes `effective/service/{name}/resources/{cpu|memory}` when that resource has no recommendation, so the desired request applies again. An unreadable vertical bound means no recommendation for that resource.
- **Migration** (D9): `cca server` runs `MigrateUnitlessResourceRecommendations` at start and again each time it becomes leader (the HA runner's leadership precondition, a required `NewHARunner` argument that `cca server` sets to `controllers.ResourceMigrationPrecondition`), and starts the controller runner only once it succeeds (retried with bounded back-off; the API server does not wait; leadership loss cancels the retry). It rewrites bare legacy recommendations, and bare effective values of a resource that has a recommendation (in unit form, clamped to the vertical bounds; the exact forms are in [design D9](../openspec/changes/archive/2026-11-23-resource-request-units/design.md#d9-startup-migration-of-legacy-recommendations-added-2026-11-20-user-decision-d-a)) in CAS transactions; an effective value without a recommendation was copied from desired and is left alone. `desired/` is never touched, and a second run changes nothing.
- Node capacity facts stay plain MiB / millicore integers.
- `ContainerRuntime.Resize` always returns `ErrResizeUnsupported` — resource changes cause stop-and-restart
- `appliedInstanceResources` is in-memory only — lost on agent restart

---

## 11. Node Enrollment (CSR-Based)

**Chain:** `cmd/cca/command_misc.go:executeJoinCommand` → HTTP POST `/api/enroll` → `security/enrollment.go:EnrollNode` → `security/ca.go:SignCSR`

Enrollment is the trust bootstrap between a new node and the cluster. The node generates its own ECDSA P-256 keypair locally, builds a CSR with its node ID as CN and local IPs as SANs, and sends the CSR (not the private key) to the server. The server validates the bootstrap token, signs the CSR with the cluster CA, and returns only the signed certificate + CA cert.

**What must hold:**
- Private key never leaves the node (generated locally, never serialized to network)
- CSR signature is verified before signing (prevents key substitution)
- The CA sets the certificate identity itself (M171): CN = the validated node ID, SANs = `<node-id>`, `<node-id>.cca.local` and the request IPs. The CSR contributes only its public key; its subject and SANs are ignored.
- Enrolled node certificates carry client-auth only. They authenticate the node to the API server and etcd and can never act as a server certificate. Control-plane and etcd server certificates come from `cca init`.
- The node ID passes `ValidateNodeID` (lowercase DNS name, no `/`), because it becomes both a store key segment and the mTLS principal `node:<id>`.
- A node ID is refused when it is reserved (`ccattler-server`) or already holds grants under `auth/grant/node/<id>/` (the server principal is `node:<server-cn>` and holds cluster-admin).
- Re-enrolling an already-enrolled node ID needs a token bound to that node ID (`cca token create --node-id`).
- The token is consumed and `enrollment/node/<id>` written in one transaction guarded by both revisions, so two concurrent requests with one token cannot both succeed. The certificate is signed before the transaction and returned only if the transaction succeeds.

**What must NOT happen:**
- Private key PEM in the enrollment HTTP response (the old flow — removed)
- Secret key material in the enrollment response (after M174: no `SecretMasterKey`, `cca join` writes no key file; [Flow 27](#flow-27-secret-delivery-m174))
- CSR accepted without signature verification
- A CSR-chosen CN or SAN in the issued certificate (a CN of `ccattler-server` or a control-plane node ID would map to a cluster-admin principal)
- Enrollment without `--ca-cert` or CA fingerprint (unless `--insecure` explicitly set)

## 12. etcd mTLS

**Chain:** `deploy/ansible/roles/etcd/templates/etcd.service.j2` → etcd `--client-cert-auth` → `store/etcd.go:NewEtcdStore` → `--etcd-cert/--etcd-key/--etcd-ca` CLI flags

etcd must require mTLS for all client connections. The cluster CA signs etcd server and client certificates. The cca server and agents present client certs when connecting. Plain HTTP (`http://`) endpoints must not exist in production.

**What must hold:**
- etcd `--client-cert-auth=true` and `--cert-file/--key-file/--trusted-ca-file` set
- All `etcd_endpoints` configs use `https://` scheme
- cca-server.service passes `--etcd-cert/--etcd-key/--etcd-ca`
- etcdctl in E2E tests passes `--cacert/--cert/--key`
- etcd cert SANs include `127.0.0.1` (for local health checks)

## 13. Node Failure Recovery — Two-Phase Traffic Continuity

**Chain:** `agent/dataplane.go:identifyStaleNodes` → `controllers/nodefailure.go` → `controllers/endpoint.go` → `controllers/network.go` → `network/nftables_dataplane.go`

When a node becomes unreachable, traffic to VIP-backed services must continue with minimal disruption. Recovery uses two independent, decoupled phases:

### Phase 1 — Fast path (data plane, ~30 seconds)

**Owner:** Each node agent's data plane reconciler.

Each agent reads heartbeat lease timestamps for all nodes (`lease/node/{id}`). If a node's last heartbeat exceeds `network.NodeStalenessThreshold` (30s), the agent excludes that node's backends from nftables DNAT rules and its gate proxy sends them no request (M356). Traffic shifts to healthy backends within seconds of detection.

**Key invariant:** The data plane acts on heartbeat staleness alone. It does not wait for the control plane to mark instances as failed, delete endpoints, or reschedule. This is what makes it fast.

**Goroutine isolation:** The data plane reconciler runs in its own goroutine (`dataPlaneLoop`) with an independent ticker (`dataPlaneReconcileInterval`), decoupled from the main agent reconciliation loop. This prevents slow etcd calls in the main loop (reconcile, telemetry) from stalling VIP rule updates and stale-node eviction.

**The network does not wait for the instances (M372).** The loop starts before the agent's first cycle and runs its first pass at once; a node's service addresses and tunnels do not depend on how long an init step takes. The first cycle waits for the first **successful** pass, at most `firstNetworkWaitTimeout` (10 s). The limit ends the wait, it permits no init step: until one pass has succeeded, an instance that still has an init step to run stays `pending` with the reason `waiting for the node's network: …`, uses no retry and is looked at again in every cycle; other instances start. A pass succeeds when everything was read and programmed on this machine; an unreachable or unusable peer does not count. A later failure closes nothing again. A pass cut off by the agent's stop counts neither way, and `Run` returns only after the loop has ended, so the network is removed with no pass running. Probes still start after the first cycle.

### Phase 2 — Slow path (control plane, 1–3 minutes)

**Owner:** Node failure controller → instance controller → endpoint controller → network controller.

1. Node failure controller detects stale lease → writes `derived/instance/{id}/node_failure = true`
2. Instance controller sees failed instances → schedules replacements on healthy nodes
3. New instances start → agents publish observed state and endpoint facts
4. Data plane picks up new endpoints on next reconciliation cycle

### Critical decoupling invariant

**`node_failure` is a scheduling signal, not a runtime signal.**

The endpoint controller must NOT treat `node_failure=true` as "instance stopped". The instance may still be physically running (node is unreachable, not necessarily crashed). Endpoint facts must persist as long as the observed runtime state is `running`.

- Endpoint eligibility: use `stateWithControllerStop()` — ignores `node_failure`, only checks observed `state` and `controller_stopped`
- Scheduling decisions: use `effectiveInstanceState()` — includes `node_failure` for rescheduling logic
- Node agent: a `node_failure` mark stops a stateless instance, not a stateful one placed on the node, which is never replaced while it waits (M356, Flow 46)

If the endpoint controller deletes endpoints based on `node_failure`, the following cascade occurs:
1. Endpoints deleted → network controller sees zero endpoints for some services
2. Network controller deletes VIP facts from etcd
3. Data plane scans VIP facts, finds them missing → removes VIP addresses from dummy interface
4. All traffic to the service fails for the entire recovery window (60–90+ seconds)

This cascade defeats the fast-path eviction because the control plane's scheduling actions destroy the state the data plane needs to route traffic.

### Which controllers use which state function

| Controller | Function | Why |
|---|---|---|
| Endpoint | `stateWithControllerStop` | Endpoints reflect runtime state, not scheduling intent |
| Cluster autoscale | `stateWithControllerStop` | Demand counts only instances still pending, not stopped by a controller (M262) |
| Rollout (waiting reason) | `stateWithControllerStop` (via `extractWaitingUnplacedDemand`) | "unplaced: …" is shown only for instances still waiting for a placement (M262) |
| Stateful DNS | `effectiveInstanceState` | Per-instance DNS should update when rescheduled |
| Instance | `effectiveInstanceState` | Needs `node_failure` to trigger replacement |
| Failure | `effectiveInstanceState` | Needs `node_failure` for failure detection |
| Autoscale | `effectiveInstanceState` | Failed instances shouldn't count toward replica target |
| Rollout | `effectiveInstanceState` | Failed instances can't serve as rollout targets |
| Drain | `effectiveInstanceState` | Failed instances are already effectively drained |

### Past bugs

- **VIP deletion cascade (2026-10-21):** Endpoint controller used `effectiveInstanceState` which treated `node_failure` as `InstanceFailed`, deleting endpoints for instances on failed nodes. Network controller then deleted VIP facts. Fixed by introducing `endpointEligibleState` (renamed `stateWithControllerStop` in M262).
- **Slow VIP recovery (2026-10-21):** Before fast-path eviction, traffic waited for the full controller pipeline (60–90s). Fixed by adding heartbeat-based stale-node detection in the data plane.
- **Leader election fragility (2026-10-21):** Single etcd timeout during reconciliation storm caused self-inflicted leadership loss, stalling the entire control plane. Fixed by tolerating transient renewal failures within the lease window.
- **Data plane stall via main loop coupling (2026-10-21):** Data plane reconciler ran inside the main agent select loop alongside reconcile, telemetry, and VXLAN. A slow/hung etcd call in any of those steps froze the data plane — nftables rules went stale for minutes. Ctrl node lost fast-path eviction because the main loop blocked on etcd. Fixed by extracting data plane + VXLAN into an independent `dataPlaneLoop` goroutine.
- **VIP address instability during zero-endpoint windows (2026-10-21):** Network controller deleted VIP facts when a service had zero endpoints (e.g. all backends on a failed node). When replacement instances started, the controller allocated a NEW VIP address — clients curling the old VIP got connection refused for the entire recovery window. Root cause: `buildStaleVIPAndDNSRemovalChanges` checked `servicesWithEndpoints` instead of `definedServiceNames`. Fixed by tying VIP lifecycle to the service definition, not endpoint count.

---

## 14. Image Pull Lifecycle

**Chain:** `agent/agent.go:reconcileInstance` → `runtime.ImagePuller.PullImage` → `runtime/container.go:Start` (with `--pull=never`)

Container orchestrators must handle image availability as a first-class lifecycle phase. Unlike Kubernetes (which hides pull status behind opaque pod conditions), CCattler surfaces pull state explicitly in the instance status.

### Instance states

```
placed → pulling → running
                ↘ image-pull-backoff → pulling (retry)
```

After M174 ([Flow 27](#flow-27-secret-delivery-m174)), an instance that needs secrets (mounted secrets, connection passwords or an image pull secret) passes `waiting-for-secrets` first, also when its image is cached:

```
placed → waiting-for-secrets → pulling → starting → running
```

- **`pulling`**: Agent is actively pulling the image. Visible via `cca get instances` with pull progress.
- **`image-pull-backoff`**: Pull failed, waiting for retry. Shows reason (timeout, auth failure, not found) and next retry time.
- **`crash-loop-backoff`** (M233): the container exited and the agent waits before restarting it in place ([Flow 33](#flow-33-in-place-restart-with-back-off-m233)). Not a failure either.

Neither state triggers replacement by the failure controller — the instance is not failed, it's waiting for its image.

### Agent reconcile flow

```
0. (M174) Instance needs secrets and has no material from this boot?
   → Write instance state: waiting-for-secrets; deliver (Flow 27 step 5–8)
   → Continue only after materialization succeeded

1. Instance placed on this node and image not cached locally?
   → Write instance state: pulling
   → Call runtime.PullImage(ctx, imageReference)
   
2. Pull succeeds?
   → Clear backoff counter
   → Call runtime.Start(ctx, spec) with --pull=never
   → Write instance state: running
   
3. Pull fails?
   → Increment backoff counter for this instance
   → Calculate delay: min(10s × 2^(attempts-1), 300s)
     [10s, 20s, 40s, 80s, 160s, 300s, 300s, ...]
   → Write instance state: image-pull-backoff
   → Write pull failure reason as instance metadata fact:
     pull-status/{instanceID} = {"error": "...", "attempts": N, "retryAfter": "..."}
   → Skip this instance on subsequent reconcile cycles until retryAfter
   
4. On next reconcile after retryAfter:
   → Go to step 1
```

### ContainerRuntime changes

- `Start()` adds `--pull=never` to nerdctl run args — it must not attempt an implicit pull.
- `PullImage()` already exists but needs a configurable timeout (default 5 minutes).
- New: `IsImageCached(ctx, imageReference) bool` — check if image exists locally before pulling.

### Status visibility

`cca get instances` output for a pulling instance:
```
ID          SERVICE    STATE              NODE         HEALTH
a1b2c3d4    web        pulling            node-1       -
e5f6g7h8    web        image-pull-backoff node-2       -
```

`cca status` includes pull detail:
```
instance a1b2c3d4: pulling nginx:1.25 (12% downloaded)
instance e5f6g7h8: image-pull-backoff nginx:1.25 — registry timeout, retry in 40s (attempt 3/∞)
```

The pull-status fact is queryable: `cca watch pull-status/` shows all active pulls.

### What must match

- Pull timeout must be longer than the agent reconcile interval (default 10s), otherwise pulls get cancelled every cycle.
- Backoff counter must be per-instance, not per-image — two instances of the same image can be at different backoff stages.
- Instance controller must treat `pulling` and `image-pull-backoff` like `pending` — do not create replacements, do not count toward failed quota.

### Controller interaction

| Controller | Behavior for pulling/image-pull-backoff |
|---|---|
| Instance | Do not replace — treat like pending |
| Endpoint | No endpoints — same as pending |
| Failure | Ignore — not a failure state |
| Autoscale | Count toward desired but not running |
| Rollout | Do not advance — wait for pull to complete |
| Drain | Can be evicted (cancel pull, reschedule elsewhere) |

---

## 15. Crash Loop Backoff

**Chain:** `controllers/failure.go:processInstanceForRecovery` → crash-loop counter → delayed replacement

When a container crashes immediately after starting, the failure controller replaces it. If the replacement also crashes, this loops at full speed — thousands of container starts per hour. Crash loop backoff breaks this cycle.

Since M233 ([Flow 33](#flow-33-in-place-restart-with-back-off-m233)) a container that exits after a successful start is restarted in place by the agent with its own back-off and shown as `crash-loop-backoff`, and since M238 so is one that exits at once or whose process cannot start; this flow covers instances that become `failed` (infrastructure start errors only — image, network, container creation —, failed probes, failed nodes).

### Mechanism

The failure controller maintains a per-service crash-loop counter in the fact store:
`derived/crash-loop/{serviceName}` = `{"count": N, "since": <unix_ms>}`

### Failure controller flow

```
1. Instance state is "failed" and service has crash-loop counter:
   → Calculate backoff: min(10s × 2^(count-1), 300s)
   → If now < since + backoff:
     - Skip replacement (leave instance in failed state)
     - Log: "crash-loop-backoff for {service}, retry in Xs"
   → If backoff expired:
     - Replace normally (stopAndReplace)
     - Emit counter increment: count+1, since=now

2. Instance state is "failed" and NO crash-loop counter:
   → Replace normally (stopAndReplace)
   → Emit counter creation: count=1, since=now

3. Service recovery (no failed instances, all running):
   → Emit counter deletion for that service
```

### Backoff schedule

| Count | Delay |
|-------|-------|
| 1 | 10s |
| 2 | 20s |
| 3 | 40s |
| 4 | 80s |
| 5 | 160s |
| 6+ | 300s (cap) |

### Status visibility

`cca get instances` for a crash-looping service:
```
ID          SERVICE    STATE    NODE      HEALTH
a1b2c3d4    web        failed   node-1    -        (crash-loop-backoff, retry in 40s)
```

The crash-loop counter is queryable: `cca watch derived/crash-loop/` shows all services in backoff.

### What must match

- Counter is per-service, not per-instance (each replacement has a new ID).
- Counter tracks the most recent replacement time, not creation time.
- Instance controller must NOT create extra instances for a service in crash-loop — the failed instance is "active" (not stopped), counting toward the desired replica count.
- Backoff resets when any instance of the service reaches running state and stays healthy.

### Controller interaction

| Controller | Behavior during crash-loop-backoff |
|---|---|
| Instance | Failed instance counts as active — no extra replacements |
| Endpoint | No endpoints for failed instance — same as normal failure |
| Failure | Delays replacement until backoff expires |
| Autoscale | Failed instances count toward desired, not running |

---

## 16. Config/Secret Reload

**Chain:** `agent/agent.go:reconcileDesiredInstance` → config hash → `observed/instance/{id}/config-hash` → steady-state comparison → restart

Configs and secrets are resolved at container start time. Without change detection, updating a config requires a full redeploy. This flow adds automatic restart when config or secrets change.

### Mechanism

The agent computes a SHA256 hash of all config inputs (env vars, config files, secrets) at start time and stores it as `observed/instance/{id}/config-hash`. On each steady-state cycle, the agent recomputes the hash from the current desired config and compares it to the stored value. If different, the agent stops the container — the next cycle restarts it with the new config.

### Agent flow

```
Start path (reconcileDesiredInstance):
  1. Compute SHA256 hash of all config inputs (configHashBeforeBuild) — FIRST,
     before secret material, pull, volumes and the spec are read (M235)
  2. Resolve config env vars, config files, secrets; pull; build the spec
  3. Start container with resolved config
  4. Store the hash from step 1: observed/instance/{id}/config-hash
     (never recomputed here: a fact written during steps 2–3 must not be in it)

Steady-state path (else branch):
  1. Read stored config-hash from observed/instance/{id}/config-hash
  2. Recompute hash from current desired config
  3. If hashes differ:
     → Log: "config changed, restarting instance"
     → Stop the container via runtime.Stop()
     → Next cycle detects !Running → reconcileDesiredInstance → fresh start
```

### What must match

- Hash includes, in this order: env vars, config files, secret grant facts (`desired/service/{svc}/secret/*`: names and mount paths), then (M236) `connection:<name>@<mount path>=<definition JSON>` for each connection the service uses (definition from `desired/connection/{name}`; a not-yet-defined connection hashes with an empty definition), `pull_secret=<name>` if set, and `generation:<secret>=<n>` for every secret the service uses (grants, connection passwords, pull secret) whose value generation is above 1. Any change to them triggers a restart.
- **Secret value changes restart consumers (M236).** `SecretStore.PutSecret` keeps `desired/secret_generation/{name}`: 1 on first create, unchanged when the same plaintext is set again, +1 when a different plaintext is stored, written with the envelope in one transaction guarded on the previous `secrets/{name}` revision (concurrent sets never share a generation; the loser gets HTTP 409). An unreadable current value is an error, never a change. Key rotation and migration rewrite envelopes directly and never touch it. `DeleteSecret` keeps it as a tombstone: deleting a secret does not change consumers' hashes, and delete + set raises it. The fact is hidden from `/api/state` and admin-only to write.
- **A changed hash re-fetches secrets.** When `reconcileDesiredInstance` starts an instance whose stored hash differs from the current one (crash loop, exited container, agent restart), it drops the instance's tmpfs material first, so the start gets the current values, not the old ones. The hash holds the generation, never the value or a digest of it. A missing generation fact (secret older than M236) counts as 1. Until M239 all instances of a consuming service restart at once, so a single-instance service has a short outage on a rotation.
- Upgrade: services without connections, pull secret or changed secret values keep their exact hash; services with connections or a pull secret restart once after the agent upgrade.
- The stored hash is never newer than what the container was built from. A fact that lands while an instance starts (an apply still writing, a slow pull) costs at most one extra restart, never a missed change (M235: WordPress ran without its secrets because the hash was taken after the start).
- A store read error is never a change: it skips the start for this cycle, and at compare time it leaves the running instance alone (M235 review: an etcd blip would otherwise have looked like "all config removed" and stopped every instance with config). The hash bytes are the same as before M235, so hashes stored by older agents still match.
- A service with no inputs stores the hash of the empty input, so its first env var, file or secret restarts its instances (M235). Instances with no stored hash (started by an older agent) are not compared until they restart.
- Hash computation must be deterministic: sort keys before hashing.
- The rollout controller is not involved — config reload is agent-local.
- Init containers re-run on config-triggered restart (same as any restart).

---

## 17. OOM Kill Detection

**Chain:** `nerdctl inspect` → `runtime/container.go:Status()` → `agent/agent.go:observeInstanceState()` → exit-reason fact

Resource limits (`--cpus`, `--memory`) are already passed to `nerdctl run` via `runtime/container.go:buildRunArguments`. However, when a container is OOM-killed, the agent cannot distinguish it from a normal crash because `Status()` only queries `.State.Running` — not `.State.ExitCode` or `.State.OOMKilled`.

### Detection flow

```
1. Container exits due to OOM
2. nerdctl inspect reports:
   - .State.Running = false
   - .State.ExitCode = 137
   - .State.OOMKilled = true
3. ContainerRuntime.Status() parses all three fields:
   - ExitCode → Status.ExitCode
   - OOMKilled → Status.Error = "OOMKilled"
4. Agent sees ExitCode != 0 on an exited container → publishes crash-loop-backoff and the exit reason (Flow 33); the agent never publishes failed from observing a container (M238)
5. Agent publishes exit-reason fact:
   observed/instance/{id}/exit-reason = "OOMKilled" | "exit(N)"
6. cca get instances shows the reason in the STATUS column
```

### What must match

- OOM detection is informational only — the failure controller replaces OOM-killed instances identically to crashed instances.
- The exit-reason fact is ephemeral — deleted when the instance is cleaned up.
- ProcessRuntime already populates ExitCode correctly; only ContainerRuntime was missing it.
- SimulatorRuntime's KillWorkload already supports exit code 137 for testing.

---

## 18. Rolling Update MaxSurge (max_extra)

**Chain:** DSL `update { max_extra N }` → `desired/service/{name}/update/max_extra` → RolloutController emits surge allowance → InstanceController creates extra instances → RolloutController stops old instances → surge cleared on completion

The existing rollout controller implements `max_unavailable` but ignores `max_extra`. Without surge, rolling updates stop old instances first, causing temporary capacity dips. With surge, the instance controller pre-creates extra new-image instances before old ones are stopped.

### Surge flow

```
1. User deploys new image for service "web" (desired=4, max_extra=2)
2. RolloutController detects image mismatch, enters "rolling" state
3. RolloutController emits: derived/service/web/rollout/surge_allowance = 2
4. InstanceController reads surge allowance, effective desired = 4 + 2 = 6
5. InstanceController creates 2 extra instances (new image), total active = 6
6. New instances become healthy (running state)
7. RolloutController sees healthy new instances, stops old instances
   (paced by max_unavailable as before)
8. As old instances stop, InstanceController replaces them (maintains ceiling of 6)
9. Last old instance stopped → RolloutController sets state = "complete"
10. RolloutController deletes surge_allowance fact
11. InstanceController sees effective desired = 4, scales down excess → final count = 4
```

### What must match

- Surge allowance is a derived fact, not desired — only the rollout controller writes it.
- The instance controller scale-down path handles the post-surge cleanup naturally.
- Surge allowance is only emitted while rollout state is "rolling". When complete or rollback, it is deleted.
- max_extra = 0 (default) means no surge — behavior identical to before.
- The rollout controller's max_unavailable pacing is unchanged — surge only affects creation rate, not stop rate.
- Pacing, failure counting, rollback, the progress deadline and the rollout states: Flow 34.

---

## 19. Node-Pressure Eviction

**Chain:** Agent reports `observed/node/{id}/available/memory` → EvictionController reads available vs capacity → compares against thresholds → evicts lowest-QoS instances first → FailureController replaces on healthy nodes

Node-pressure eviction protects the cluster from out-of-memory cascades. When a node's available memory drops below a threshold, the eviction controller marks the node as under pressure and selects instances to evict in QoS priority order.

### Eviction flow

```
1. Agent reports observed/node/{id}/available/memory = "200Mi" (capacity = "4Gi")
2. EvictionController reads all node capacity and available facts
3. Node memory usage = (4096 - 200) / 4096 = 95% → exceeds hard threshold (90%)
4. Controller emits: derived/node/{id}/pressure = "memory"
5. Controller scans instances on this node via observed/instance/{id}/node
6. For each instance, reads derived/service/{svc}/qos_class
7. Sorts eviction candidates: BestEffort first, then Burstable, then Guaranteed
8. Emits desired/instance/{id}/state = "stopped" for lowest-priority instances
9. Stops evicting once projected available memory rises above soft threshold (80%)
10. FailureController detects stopped instances, replaces on other nodes
11. When available memory recovers above soft threshold, deletes pressure fact
```

### Thresholds

- **Hard eviction threshold**: 90% memory utilization — eviction begins immediately.
- **Soft eviction threshold**: 80% memory utilization — eviction target, pressure cleared below this.
- Both are package-level constants, not configurable (simplicity over flexibility for now).

### What must match

- QoS class is read from `derived/service/{svc}/qos_class`, set by the compiler at apply time.
- Instance-to-node mapping is read from `observed/instance/{id}/node`, set by the agent.
- The eviction controller only stops instances — it never deletes or reschedules them directly. The failure controller handles replacement on healthy nodes.
- Eviction respects disruption budgets via the same `canEvictUnderDisruptionBudget` check used by the drain controller.
- A node under pressure is not the same as a node failure — evicted instances get a clean stop (with preStop hooks), not an immediate replacement.

---

## 20. Secret Key Rotation

> Historical. Removed in M177 (`/api/secret/rotate` answers 409); replaced in M178 by keyring rotation ([Flow 30](#flow-30-keyring-rotation--root-key-rotation-m178)).

**Chain:** `cca secret rotate` CLI → POST `/api/secret/rotate` → `SecretStore.RotateKeyProvider()` re-wraps DEKs → new master key distributed to agents via enrollment refresh

Secret rotation re-wraps all stored secrets' data encryption keys (DEKs) under a new master key without decrypting the secret payloads themselves. This is envelope encryption rotation.

### Rotation flow

```
1. Admin runs: cca secret rotate
2. CLI sends POST /api/secret/rotate (authenticated, requires secret.admin capability)
3. API handler generates a new 32-byte master key via GenerateMasterKey()
4. API handler creates a new LocalKeyProvider with the new key
5. API handler calls SecretStore.RotateKeyProvider(ctx, newKeyProvider)
6. RotateKeyProvider re-wraps each secret's DEK from old key to new key
7. API handler updates its secretMasterKey field for future node enrollments
8. API returns success with count of rotated secrets
9. Existing agents continue working — they have the old DEK-encrypted secrets in memory
10. New node joins get the new master key via the enrollment response
11. Existing nodes pick up the new key on next agent restart or re-enrollment
```

### What must match

- The master key in the API server must match what `RotateKeyProvider` set — both are updated atomically within the handler.
- DEKs are re-wrapped, not regenerated — secret payloads remain unchanged.
- Running agents are not disrupted — they already decrypted secrets at startup. The new key takes effect on next restart.

---

## 21. Job/Batch Workloads

**Chain:** DSL `job "name" { ... }` → `desired/job/{name}/image`, `desired/job/{name}/completions`, `desired/job/{name}/parallelism` → JobController creates instances → Agent runs to completion → JobController tracks completions → marks job complete/failed

Jobs are run-to-completion workloads, unlike services which are long-running. A job creates instances that run until they exit successfully, tracking completions toward a target.

### Job flow

```
1. User applies: job "migrate-db" { image "app:v2" command "migrate up" completions 1 }
2. Compiler emits desired/job/migrate-db/image, /command, /completions=1, /parallelism=1
3. JobController reads desired job facts, creates instance with unique ID
4. Agent picks up instance, runs container — container exits 0
5. Agent reports observed/instance/{id}/state = "exited" with exit_code = 0
6. JobController reads exit state, increments derived/job/migrate-db/succeeded = 1
7. succeeded (1) >= completions (1) → JobController emits derived/job/migrate-db/status = "complete"
8. No more instances created. Job facts remain for inspection.
```

### Failure handling

```
1. Container exits non-zero → Agent reports state = "exited", exit_reason = "failed"
2. JobController increments derived/job/migrate-db/failed count
3. If failed < backoff_limit (default 3), JobController creates a replacement instance
4. If failed >= backoff_limit → derived/job/migrate-db/status = "failed"
```

### Parallelism

- `parallelism N` controls how many instances run concurrently. JobController creates up to N instances at a time.
- `completions M` is the total successful exits needed. Default 1 for simple jobs.
- Default parallelism is 1 (sequential).

### What must match

- Job instances use the same runtime path as service instances — same image pull, networking, lifecycle hooks.
- Job instances are NOT replaced by the FailureController — the JobController owns their lifecycle. Distinguished by `desired/job/{name}` prefix vs `desired/service/{name}`.
- The instance controller ignores job instances (they have no desired count to reconcile toward).
- Job status is a derived fact — only the JobController writes it.

---

## 22. Image Pull Secrets

**Chain:** DSL `image_pull_secret "secret-name"` on service/job → `desired/service/{name}/image_pull_secret` → Agent reads secret name at pull time → resolves credentials via secret API → passes `--creds user:pass` to `nerdctl pull`

Image pull secrets let services and jobs authenticate against private container registries. The secret value is a JSON object `{"username":"...","password":"..."}` stored via `cca secret set`. Credentials are resolved at pull time on each agent, never stored in the fact store.

### Pull flow with credentials

```
1. User creates secret: cca secret set registry-creds '{"username":"bot","password":"token123"}'
2. User applies: service "api" { image "registry.example.com/api:v1" image_pull_secret "registry-creds" }
3. Compiler emits desired/service/api/image = "registry.example.com/api:v1"
4. Compiler emits desired/service/api/image_pull_secret = "registry-creds"
5. Scheduler assigns instance to node, agent picks it up
6. Agent reads desired/service/api/image_pull_secret = "registry-creds"
7. Agent calls secret API: GET /secrets/registry-creds → {"username":"bot","password":"token123"}
8. Agent calls runtime.PullImage("registry.example.com/api:v1", credentials="bot:token123")
9. Container runtime: nerdctl pull --creds bot:token123 registry.example.com/api:v1
10. Pull succeeds → agent starts container with --pull=never (standard Flow 14)
```

After M174, steps 6–7 change ([Flow 27](#flow-27-secret-delivery-m174)): the pull credential is part of the instance's delivered material from `POST /api/node/secrets`, fetched in `waiting-for-secrets` before `pulling`, and read from `/run/ccattler/secrets/{instance}/`. The agent no longer calls a local secret API or decrypts. A rotated credential takes effect on the next delivery (next instance start after the material is gone, or a new instance), not on every pull.

### Pull flow without credentials

```
1. User applies: service "web" { image "nginx:latest" }
2. No image_pull_secret field → no credential lookup
3. Agent calls runtime.PullImage("nginx:latest", credentials="")
4. Container runtime: nerdctl pull nginx:latest (no --creds flag)
```

### What must match

- Image pull secrets use the existing secret infrastructure (Flow 3) — same encryption, same API, same key distribution via `cca join`. After M174: Flow 27 delivery, no key on the node.
- Credentials are resolved per-pull, not cached — a rotated secret takes effect on the next pull without restarting the agent.
- Job instances follow the same pull path as service instances — `image_pull_secret` on `JobDecl` emits `desired/job/{name}/image_pull_secret`.
- The secret value is opaque JSON. The agent parses `username` and `password` fields and joins them as `user:pass` for `--creds`.
- Pull failure due to bad credentials is reported the same way as any pull failure — the instance stays in `pulling` state, agent retries on next reconcile cycle.

---

## 23. CronJobs (Scheduled Recurring Jobs)

**Chain:** DSL `cronjob "name" { schedule "*/5 * * * *" image "img" command "cmd" }` → `desired/cronjob/{name}/schedule`, `/image`, `/command` → CronController checks schedule each resync → creates `desired/job/{name}-{timestamp}/...` → JobController takes over run-to-completion

CronJobs are recurring jobs fired on a cron schedule. The CronController piggybacks on the 30-second runner resync cycle, checks whether the current minute matches the schedule, and creates a one-shot job for the JobController to execute.

### Scheduling flow

```
1. User applies: cronjob "cleanup" { schedule "0 2 * * *" image "app:v1" command "cleanup.sh" }
2. Compiler emits desired/cronjob/cleanup/schedule = "0 2 * * *"
3. Compiler emits desired/cronjob/cleanup/image = "app:v1"
4. Compiler emits desired/cronjob/cleanup/command = "cleanup.sh"
5. CronController resync fires at 02:00:xx — schedule matches current minute
6. CronController checks derived/cronjob/cleanup/last_scheduled — not within current minute
7. CronController checks for active job with prefix "cleanup-" — none found
8. CronController creates desired/job/cleanup-20260301-0200/{image,command,completions,backoff_limit}
9. CronController writes derived/cronjob/cleanup/last_scheduled = "2026-03-01T02:00:00Z"
10. JobController picks up the new job, creates instances, runs to completion
11. CronController mirrors job status to derived/cronjob/cleanup/last_status
```

### Double-fire prevention

```
1. CronController resync fires twice within the same minute (e.g. 02:00:05 and 02:00:35)
2. Second resync: last_scheduled = "2026-03-01T02:00:00Z" — same minute as now
3. CronController skips — no duplicate job created
```

### Active job suppression

```
1. Schedule matches but a job "cleanup-20260301-0200" is still running (status != "complete", != "failed")
2. CronController skips — waits for previous run to finish before creating next
```

### Cron expression format

5-field standard: `minute hour day-of-month month day-of-week`. Supports `*` (any), fixed values, comma-separated lists. No ranges, no step values — keeps the parser simple.

### What must match

- CronController only creates job facts — the JobController owns the job lifecycle from there. No direct instance management.
- Job names include a timestamp suffix (`{cronjob}-{YYYYMMDD-HHMM}`) to avoid collision.
- The `last_scheduled` derived fact is the sole mechanism for double-fire prevention. It must be written atomically with job creation.
- CronController watches `ScanDesiredCronJobs`, `ScanDerivedCronJobs`, and `ScanDesiredJobs` to detect active jobs.

---

## Flow 13: Gate TLS Termination (M169, listener revised in M170)

**Problem**: A gate with `tls auto` must have a valid cert issued by the cluster CA before the agent can serve HTTPS. Manual mode must have cert/key content available in the fact store at apply time.

**Invariant**: Every TLS gate has cert material available before the agent proxy starts listening on HTTPS. No gate serves TLS with expired or missing certs.

**Invariant (M170)**: TLS is terminated only on the agent gate proxy's node HTTPS listener. Service VIPs never carry TLS from the gate; in-cluster callers of a service port see the same protocol whether or not a gate has `tls`.

### Auto Mode Flow

```
cca apply (gate with tls auto)
  → compiler writes desired/route/{name}/tls/mode = "auto"
  → RouteTLSController sees mode=auto, checks derived/route/{name}/tls/not-after
  → if missing or within 30 days of expiry:
       CertificateAuthority.IssueCertificate(DNSNames: [host], TTL: 90d)
       → writes derived/route/{name}/tls/cert = <PEM>
       → seals the key at secrets/route/{name}/tls/key (M176, Flow 28)
       → writes derived/route/{name}/tls/not-after = <timestamp>
  → agent fetches cert + key pairs via POST /api/node/gate-keys (Flow 28),
       caches them in /run/ccattler/gate-keys/, builds host → certificate map
  → client connects to node:443 with SNI = host
       → GetCertificate(SNI) returns the gate cert (unknown SNI → handshake fails)
       → Host header → gate → service → healthy endpoint (plain HTTP)
```

### Manual Mode Flow

```
cca apply (gate with tls { cert "path" key "path" })
  → compiler reads PEM files at compile time
  → writes desired/route/{name}/tls/mode = "manual"
  → writes desired/route/{name}/tls/cert = <PEM content>
  → key: inline PEM → PUT /api/gate-key, sealed at secrets/route/{name}/tls/key;
         key secret "n" → desired/route/{name}/tls/key_secret = n (M176, Flow 28)
  → agent gets the pair through gate-key delivery (manual takes precedence over auto)
  → same request path as auto mode on node:443
```

### Critical Invariants

- `tls` requires `host` — validation error at parse time if missing.
- Auto mode cert issuance happens in the RouteTLSController, not in the compiler or agent.
- The agent never generates certs — it only consumes delivered cert/key pairs (Flow 28).
- Certificates stay plain facts (auto in `derived/route/`, manual in `desired/route/`); private keys exist only as envelopes under `secrets/` (M176).
- If TLS material is missing, the gate has no entry in the certificate map: handshakes for its host fail until the cert appears (picked up within one refresh).
- TLS terminates on the node HTTPS listener (`--proxy-tls-listen`, default :443), never via VIP dispatch. VIP data planes (nftables, iptables, eBPF) do not know about TLS.
- The plain-HTTP listener answers requests for a TLS gate's host with a 308 redirect to `https://`.
- A request whose Host belongs to a different gate than its SNI gets 421 Misdirected Request.
- Cert renewal happens server-side. The agent picks up new certs on its next reconcile cycle.
- `cca apply` replaces each declared gate (`collectRemovedGateFacts`): stale `desired/route/{name}/` keys such as a removed `tls` block are deleted after the new facts are written. Only the compiler writes `desired/route/`, so no controller-owned key is lost. Exception: a pre-M176 plaintext `tls/key` is left to the gate-key migration (Flow 28 step 7).

---

## Flow 14: Shared Volume Attach (ReadWriteMany)

**Problem**: A service with several instances mounting one NFS volume had its
instances on other nodes wait forever ("waiting for volumes"), because the
agent treated every volume as attachable to one node only. A single
`node`/`instance` record could not describe several attachments either.

**Invariant**: An instance of a service mounting a shared-capable volume
(`StorageProvider.SupportsSharedAttach()`) never waits for another node's
attachment. Every attachment of a shared volume has its own fact, owned by
the agent that made it; only `StorageController` writes the shared volume's
`state`. An exclusive volume is attached to at most one node.

```
observed/volume/{name}/
├── access = shared                          ← agent, on first shared attach
├── state  = attached | available            ← StorageController only (shared)
└── attachment/{node}/{instance} = mountPath ← owned by that node's agent

agent: instance placed, image ready   (the volume gate runs first: Flow 40)
  → for each volume the service mounts:
       provider shared:
           AttachVolume(this node) → mountPath
           put access=shared, attachment/{this node}/{instance}=mountPath → ready
       provider exclusive (unchanged):
           state attached to this node      → ready
           state available / migrating      → AttachVolume, write state/node/instance/mount_path
           state attached to another node   → wait (retry next cycle)
  → start instance; mount path from attachment/{node}/{instance} (shared)
    or observed/volume/{name}/mount_path (exclusive)

agent: instance stopped
  → shared:    found from the volume records (M326), delete attachment/{this node}/{instance} after the
               container stop; DetachVolume(this node) only when no attachment/{this node}/* remains
  → exclusive: released through `detaching` after the container stop, never by an unconditional write
               ([Flow 41](#flow-41-exclusive-volume-ownership-on-one-node-m326))

StorageController (access=shared):
  → ≥1 attachment key        → state=attached
  → 0 attachment keys        → state=available
  → attachment on a node that is unreachable or gone → delete that key
    (no snapshot, no migrating state: other nodes keep using the volume)
  → volume no longer desired → delete access + all attachment keys
```

### Critical Invariants

- Shared vs exclusive on the agent is decided by the agent's provider for that volume (`storageProviderForVolume`); the controller uses the `access` fact the agent wrote.
- One writer per key: each agent writes only its own `attachment/{node}/…` keys, the controller alone writes a shared volume's `state`. Two nodes detaching at once cannot leave the state wrong.
- Keys are per instance, so stopping one of two instances on the same node keeps the node attached.
- Shared volumes do not use the `node`, `instance`, `mount_path` or `migration_source` facts.

---

## Flow 24: Agent Debug API Access (M172, M311)

**Chain:** `cca exec` / `cca logs` / `cca node-inspect` / `cca images` → `GET|POST /api/node/debug/{node}/{endpoint}` on the API server (user token or client cert, capability check; exec and logs at the instance's team) → reads `observed/node/{node}/debug_address` → mTLS request to the agent `/debug/{endpoint}` with the API server's certificate → agent checks the client certificate principal holds a cluster-admin grant → runtime.

The debug API can run commands in any container, so users never reach it directly. User authorization stays in the API layer (CLAUDE.md two-layer rule); the agent authenticates only the control plane.

| Endpoint | Method | API capability | Scope |
|----------|--------|----------------|-------|
| `containers`, `images`, `stats` | GET | `node.read` | cluster |
| `logs` | GET (streams with `follow=true`) | `workload.read` | cluster, or the instance's team |
| `exec` | POST | `workload.exec` | cluster, or the instance's team |
| `images/pull` | POST | `node.manage` | cluster |

**What must hold:**
- With `--cert/--key/--ca` (or the auto-discovered `/etc/ccattler/pki` files) the agent serves the debug API over TLS 1.3 and requires a client certificate signed by the cluster CA. It publishes `https://<advertise>:<port>`.
- The agent allows a request only when `auth/grant/node/<client-cn>/role/cluster-admin` exists. The server principal gets that grant in `bootstrapAdminGrants`; enrolled nodes never do (Flow 11).
- Without TLS credentials the agent refuses a non-loopback `--debug-listen` and publishes `http://127.0.0.1:<port>` (single-host dev mode).
- The API server verifies the agent certificate against the cluster CA, requires the ClientAuth usage that node identity certificates carry (gate certificates issued since M280 have ServerAuth only), and requires its CN to equal the target node ID (M282). Hostname verification is not used because the address comes from the store.
- The API server never forwards the caller's `Authorization` header to the agent.
- Plain `http://` debug addresses are proxied only to loopback hosts.
- **Exec and logs follow the instance's owner (M311, [spec](../openspec/specs/service-ownership/spec.md)).** A caller with the capability at cluster scope is served with no lookup. Any other caller is served only when the instance is a service instance (the same-revision rule of Flow 25) of a service owned by a team where it holds the capability at exactly `team/<name>`; membership and ABAC policies add nothing. Another team's, a platform-owned, a job, an unmapped or an unknown instance gets one 403 body, "forbidden: <capability> is not granted for instance <id>"; a failed mapping or owner read gets 503. The decision runs before `debug_address` is read, so a refused request reaches no agent.
- **The checked instance is the forwarded instance (M311 D2).** The exec body is decoded once (`types.DebugExecRequest`) and re-encoded, so duplicate or case-variant keys cannot make the agent act on another instance; a logs request carries exactly one `instance`, and its query is re-encoded. Both IDs must match `runtime.InstanceIDPattern` (400 otherwise, for a caller holding the capability at some scope).
- **A log follow stays authorized while open (M311 D3).** `logs?follow=true` is re-checked like the other streams (Flow 25); a revoked grant, a moved owner, a changed scope, a credential deadline or the 1 h lifetime cuts the plain-text stream without a frame, audited as `stream.close`. `cca logs` then prints "log stream ended unexpectedly; reconnect" and exits 1.
- **Exec output is bounded at 4 MiB and the exec is stopped there (M311 D6, [spec](../openspec/specs/exec-output-capture/spec.md)).** The agent keeps the first 4 MiB, marks the answer `truncated` and stops the exec. Each exec carries a random `CCA_EXEC_ID` marker (containerd: the process spec; nerdctl: `exec -e`). The termination set is built inside the container's PID namespace only: the sessions of the first process (runtime PID, or on nerdctl the marked child of the shim) and of marked processes that are not their own session leader; every process holding an anonymous pipe the shim reads for writing (a descriptor is stat-ed only when its link text is `pipe:[…]`, so a file on a hung filesystem is never touched; the stat must say `S_IFIFO`, because epoll, eventfd and inotify share one device and inode; named FIFOs and regular files are never candidates; a descriptor whose link, type or access cannot be read is never used and makes cleanup incomplete), when an associated process holds it and no process older than the exec does; and their descendants through live parent links. Never by command name, stale ancestry or container membership, and never the container's init (an init that holds the pipe makes cleanup incomplete). Signals go through `pidfd_open`, after the start time and namespace are read again: SIGSTOP until the set is stable, then SIGKILL. The sweep runs beside the stop sequence, which never waits for it past `execCleanupDeadline` (5 s): a sweep still running then is abandoned, the processes it already stopped receive SIGKILL, the runtime kills the exec and the cleanup is `incomplete`. The agent drains both streams to EOF for at most `execCleanupDeadline` (5 s), then closes its stream ends (containerd: the FIFOs before the exec delete; nerdctl: the client's process group). `types.DebugExecResponse.Cleanup` says how it ended (`complete`, `incomplete`, `unsupported` for Lima on macOS) and `cca exec` prints one note per state and exits 1. A probe or a closed client that cancels the exec stops it by the same routine on containerd and, as before, only the client on nerdctl.
- **Two limitations.** A process that leaves the exec's session and closes or redirects the output pipes is outside the guarantee (per-exec cgroup containment would be needed). A process that can no longer be attributed through the runtime PID, marker, session or output-pipe identities (for example one that cleared its own marker after the first process exited) is outside it too: the agent never signals it and reports the cleanup it observes; it may end by SIGPIPE when the runtime closes the pipe.
- `exec` takes `args`, a JSON array, and the runtime runs it as given: no implicit shell, so it works in shell-less images and arguments are never re-parsed. `cca exec <id> -- <args...>` sends its arguments unchanged; use `-- sh -c '…'` for shell syntax. Probes, lifecycle hooks and init commands are DSL strings and keep `sh -c`.

**What must NOT happen:**
- A debug endpoint reachable on a host IP without mTLS
- The CLI or e2e scripts calling the agent debug port directly
- An unknown endpoint path forwarded to the agent
- A team member reaching another team's, a platform-owned or a job instance, or learning from the answer whether it exists
- A node-level endpoint (`containers`, `images`, `stats`, `images/pull`) answering a team-scope grant

---

## Flow 25: API Authentication and Authorization (M173, M219)

**Chain:** request → `authenticationMiddleware` → `AuthenticatorChain` (mTLS, local token, internal JWT, external OIDC, webhook) → `requireCapability` → `APIAuthorizer` (bootstrap grants + store grants + ABAC policies) ← `AuthController` runner in each API process ← `auth/` facts (`cca role grant`, DSL roles and policies, `bootstrapAdminGrants`).

**What must hold:**
- Each authenticator claims only its own credentials: mTLS by client certificate, the local token by its 64-hex shape, each JWT authenticator by matching `iss`. Unclaimed tokens fall through; a claimed token that fails validation is denied.
- The webhook is last, so the local admin token and internal JWTs are never sent to it.
- Clients get a generic 401 message; the reason is logged on the server.
- Every API process runs its own `AuthController` runner (not leader-elected), because each process has its own in-memory `APIAuthorizer`. Grant changes reach every replica within one reconcile cycle.
- `GrantRole` grants (local-admin, the server principal) are bootstrap grants and survive `ReplaceGrants`. Store-derived grants replace each other atomically.
- A grant to a builtin role without capability facts (`cca role grant --role api-reader`) uses the builtin role's capabilities.
- An ABAC policy without conditions is ignored, so it can never grant a capability to every principal.
- `/api/state` and `/api/watch` read only the allowlisted roots (`desired`, `effective`, `observed`, `placement`, `endpoint`, `intent`, `network`, `derived`, `event`). A prefix must equal a root or continue it with `/`. Keys ending in `/tls/key` are dropped from scans and watch streams and refused as single keys.
- The concurrent watch limit is reserved by incrementing first, then checking.
- Users are authorized only at the API layer, by capability (CLAUDE.md two-layer rule). The API server reads and writes the store as its own internal principal `service:api-server`, bound to the store-layer role `api-server`: read and watch on the orchestration roots plus `auth`, `leader`, `lease`, `policy`; write and delete only on the prefixes its handlers change. It has no rule for `secrets/`, `credentials/`, `enrollment/`, `bootstrap/` or `audit/`, so a handler bug cannot reach them through the generic store path. Store audit entries record `service:api-server` with the end user in `on_behalf_of`.
- Applying DSL (`/api/apply`, policy gate and direct path) checks a capability for every compiled fact, and for every stored fact it would delete (a declared gate's removed settings; checked before anything is written, refused as 403): `auth/`, `policy/network/` and cloud identity facts need `cluster.admin`; `desired/service/*/secret/` and image pull secrets need `secret.use`; other `desired/`, `effective/`, `intent/`, `derived/service/` facts need `workload.create`; anything else needs `cluster.admin`. A `workload.create` user therefore cannot write grants and escalate.
- Status, metrics and state reads return a store error as an error, never as an empty cluster.
- Workload visibility for `/api/state`, `/api/watch` and `/api/status` comes only from `workload.read` grants (direct or via `cluster.admin`). A `cluster`-scope grant sees every team. A `team/<name>` grant sees that team only. Membership (`team` attribute, `platform` group) adds nothing, and deeper scopes (`team/<name>/...`, node or service scopes) give no team visibility. No grant at any scope is a 403. The same per-key filter applies to scans, single-key reads and watch events. A read grant gives no `secret.*` or `cluster.admin` rights, and the readable-root allowlist and `/tls/key` filter still apply.
- **A team reader gets only facts attributable to a service its tenant owns (M296, [spec](../openspec/specs/service-ownership/spec.md), families in [multi-tenancy.md](multi-tenancy.md)).** One allowlist (`tenant/fact_attribution.go`) attributes each key: service-keyed families by the name in the key, instance-keyed families through the instance. Every other key is hidden from team readers.
  - **Same-revision instance rule.** An instance counts as a service instance only when, at one store revision, its mapping `observed/instance/{id}/service` names the service and its job marker `derived/instance/{id}/job_owner` is absent. A single key is checked with a `Get` of the mapping and a compare-only transaction (mapping at its revision, marker absent), at most 3 attempts. A scan, the status snapshot and a stream's snapshot read the markers first (revision R1), then the mappings; a mapping created by R1 is classified from them, and a later one gets the single-key check. All these lookups use the unaudited lookup store. A failed lookup fails the read (500), never shows the fact.
  - **Gap-free team watch.** A team stream takes its snapshot (followed owners, markers, mappings) and opens its own store watch from the first snapshot revision + 1, not through the shared multiplexer; cluster-scope streams keep the multiplexer. An instance's attribution is kept until the stream has processed the revision deleting `observed/instance/{id}`, so the instance's last deletes still reach its team.
  - **Close frame.** A team stream that misses events (overflow, compaction, an unexpected end of its store watch, or a replay from its snapshot revision that does not fit the store watch's channel, which arrives as one overflow and no replay event, M298 D4) or fails a lookup ends with `event: closed` and the reason "events may have been missed; reconnect"; `cca watch` prints it and exits non-zero.
  - **Status.** A team reader's `/api/status` holds the owned services, their service instances, their networking and endpoints, and node entries with aggregate health only (instance counts from its own instances); volumes and cloud identities are empty.
  - **Manual GC (`/api/gc`).** Each stopped instance's keys are deleted in one transaction that compares every scanned observed, derived and `placement/instance/` key at its scanned revision, so a change since the scan leaves the instance whole and unreported. `network/allocation/{id}` and the node index `placement/node/{node}/{id}` are deleted in the same transaction without a guard. The api-server store role has delete on `network/allocation/` for this.
- **The CLI reaches cluster state only through these routes (M219).** `cca apply` and `cca diff` call `/api/apply` and `/api/diff`, sending the files the configuration references (gate `tls cert`, config `from`) in the body; the server compiles from that map only and never opens a client path. A gate's key file is sent separately to `PUT /api/gate-key` after the gate facts, never in the apply body. `cca status` reads `/api/status`; `cca token` uses `/api/node/join-token` (`cluster.admin`, audited by the 8-character id, value returned only on create). On a control-plane node the CLI authenticates with the local admin token like any other client, against its own server (HA nodes read the address from `/etc/ccattler/server-address`).
- An unreachable API server is an error naming its address. `--simulate` is the only way to run without one, and it never leaves the process.
- The root key commands (`generate-root-key`, `root-key-status`, `rotate-root-key`) are the one exception: they work on local files and etcd while every API replica is stopped (Flow 30). Before connecting, they require etcd endpoints and a key at the path or its `.next`, and otherwise say they run only on a control-plane node.
- Every route registered in `api/server.go` refuses a principal without grants (401/403/405) unless it is on the reviewed allowlist, and has a row in the `AUTHZ_GRAPH.md` route table (`TestEveryRouteRefusesPrincipalWithoutGrants`, `TestDocCrossCheckAuthzRouteTable`).
- **Streams stay authorized while open (M216, [plan](plans/plan-stream-reauthorization.md)).** `/api/watch`, `/api/events/stream`, `/api/audit?follow=true` and the debug proxy's `logs?follow=true` (M311, Flow 24) re-run authentication, the route's capability check and the visibility / tenant filter every 30 s (±20 %). A deleted user, an invalid token, a revoked grant or any change of the filter closes the stream within one interval; a real token expiry (JWT `exp`, mTLS `NotAfter`) closes it on time; streams without one end after 1 h. Store or webhook outages close a stream only after 3 failed checks in a row. The client receives a final `event: closed` frame and the CLI exits non-zero; the close is audited. A log follow is plain text: it is cut without a frame, and `cca logs` exits 1. The three event routes share the 1000-stream cap; a log follow takes no slot.

**What must NOT happen:**
- A prefix such as `secret`, `s` or `enroll` returning keys from `secrets/`, `credentials/` or `enrollment/`
- One authenticator's error for a token it does not own blocking the next authenticator
- Store grants or policies written but never applied (the pre-M173 state)
- A user authorized at the API layer denied by the store layer because it has no store role binding (500 "has no role bindings", found in run 41637959333)
- Team membership hiding facts from a principal with an explicit cluster-scope grant, or showing a team's facts to a member without a grant
- A CLI command writing etcd behind the API: before M219, `cca apply`, `cca diff` and `cca token` on a control-plane host bypassed authorization, the policy gate and audit (adversarial cases `reader-cannot-apply`, `writer-cannot-create-join-token`)
- An unreachable API silently replaced by a local simulation that prints a fake cluster (M218 finding A1)
- A non-`/api/` route serving cluster data (the legacy `/status`, removed in M219)
- A stream outliving its user, token or grant, or keeping the wider filter of a narrowed grant
- An etcd leader election or a webhook blip cutting every open stream at once
- A forced stream end the client cannot tell from a normal one (silent EOF, exit 0)
- A team reader getting another team's instance facts, node, event or other unattributed facts, or a job instance's facts because the job is named like its service (M296)
- A team watch missing a fact written between its snapshot and its first event, or dropping an owned instance's final deletes
- `/api/gc` leaving a job instance's mapping without its marker, or deleting an instance that changed after its scan

---

## Flow 26: Node-Local Volume Home Node

**Problem**: A `type local` volume is a directory on one node
(`LocalPathStorageProvider`). Nothing kept its instances on that node. After a
replacement, node failure or rebalance, the agent on the new node attached its
own directory of the same name: empty (the database started fresh, silent data
loss) or a stale copy left by an earlier run there (run 41838979669: Postgres
`PANIC: could not locate a valid checkpoint record`). Volume "migration" and
"replication" only change facts; no data is copied.

**Invariant**: A node-local volume's data exists on exactly one node, its home
node. Once recorded, an instance that mounts the volume runs only on the home
node. If the home node is down, the instance stays unplaced; it never starts
on another node's directory. Network volumes (NFS, simulator) are unchanged.

```
observed/volume/{name}/home_node = nodeID   ← agent, first node-local attach;
                                              never rewritten by agents

agent: instance placed, exclusive volume
  → provider.NodeLocal() and home_node set and home_node != this node
        → do not attach, do not start; log "volume lives on {home_node}"
  → provider.NodeLocal() and home_node absent
        → AttachVolume, write home_node = this node (create-only)
  → otherwise unchanged (Flow 14)

scheduler (placement, every path; rebalance already skips volume services):
  → service mounts volume V with home_node H
        → candidates = alive nodes ∩ {H} (hard; no fallback to other nodes)
        → H down or not a candidate → unplaced, reason volume_home_node_unavailable
  → a service mounting two node-local volumes with different home nodes
        → no candidate (unplaced)
```

Since M320 the attachment is one record, saved whole or not at all, and a missing home node
(a record written before M320) is repaired and never migrated:

```
observed/volume/{name}/locality = node | network  ← agent, in the attach transaction (or the repair);
                                                    absent = written before M320, treated as node
data node (node-local) = home_node, else node, else migration_source, else none

agent, exclusive volume (one record read):
  → node-local and data node is another node → wait, reason names it
  → attach = provider attach, then ONE transaction:
      compares: every record key at its read revision (absent = 0) + placement/node/{self}/{id}
      ops: state, node, instance, mount_path, usage, locality, home_node (if absent), DEL migration_source
      refused → nothing saved, provider DetachVolume, retry next cycle; error → retry next cycle
  → attached here, home_node or locality missing → conditional repair (start path, and running instances
    once per agent process)

storage controller: exclusive, attached or detaching, node set, no home_node, locality ≠ network → never migrated
scheduler: no home_node, not shared, locality ≠ network → pin to the data node (unplaced if down)
```

Since M326, a record that names a data node is recovery, not first provisioning: the agent never creates the
volume's directory then, the directory must exist and the provider's path must equal the recorded host path
(otherwise the instance waits, naming the path). Only a record without any data node (the storage controller's
fresh record) is provisioned for the first time and may create it. A `detaching` record migrates like an
`attached` one, home-node safeguard included ([Flow 41](#flow-41-exclusive-volume-ownership-on-one-node-m326)).

Moving a node-local volume's data to another node is an operator action: while
the old node is down, copy the directory, then set `home_node` to the new node
(do not clear it: the recorded `node` or the `migration_source` still pins the
volume to the old node without a home node). There is no `cca` command for it yet.

## Flow 27: Secret Delivery (M174)

**Status:** steps 1 (mounts, connections, pull secret), 5–10 and the failure paths implemented in M174 (2026-11-06); gate keys M176, keyring and v2 envelopes M177, tenant names M179 (second review 2026-11-06: fresh root key, CLI ownership/shares, gate-key tmpfs cache, retry fallback, delivery before pull). Replaces Flow 3 (master key on every node) and the rotation part of Flow 20 when M174 lands. Key hierarchy, envelope format and tenant naming: [config-secrets.md](config-secrets.md#m174-design-secrets-architecture).

**Problem**: every node holds the cluster master key and decrypts locally, so one compromised node can read every secret of every tenant from etcd.

**Invariant**: only control-plane processes decrypt, using a root key that was never on a worker (the old `secret-master.key` is a legacy key that only opens v1 envelopes until migration). A node receives plaintext only for instances placed on it whose service is granted the secret (and, for another tenant's secret, shared). An instance is never pulled or started without its required secrets, and losing the API never stops a running container.

```
0. Secret administration (CLI, not DSL)
   cca secret set database.password --tenant payments     (secret.write at team/payments)
   cca secret set registry.credentials --cluster          (secret.write at cluster)
   cca secret set legacy-app.password                     (default tenant, team/default)
   cca secret share database.password --tenant payments --with-tenant frontend
     → desired/secret_share/payments/database.password/frontend

1. Declaration (DSL, apply)
   service checkout { owner payments  secret database.password }
   connection db { secret database.password ... }    auto-grant (Flow 9)
   gate web { tls { key secret "platform/web-gate-key" } }

2. Compilation (lang/compiler.go)
   tenant of a service: explicit owner → hierarchical name → built-in default
   resolve each reference to its canonical name:
     unqualified        → secrets/tenant/{service tenant}/{name}
     cluster/{name}     → secrets/cluster/{name}       (needs cluster grant)
     tenant/{t}/{name}  → needs desired/secret_share/{t}/{name}/{service tenant}
   unresolvable / unshared reference → apply error naming the secret
   facts: desired/service/{svc}/secret/{canonical} = mount path
   inline gate PEM key → sealed by the apply path, never a fact

3. Encryption and store (API server, secret write)
   DEK = random; ciphertext = AES-GCM(DEK, value, AAD = canonical key)
   envelope v2 = magic | 2 | kek_version(keyring/active) | wrap(KEK, DEK) | nonce | ciphertext
   put secrets/tenant/payments/database.password = envelope
   (before key migration, while old agents still decrypt locally: writes stay v1;
    the legacy key never wraps a KEK, a v2 DEK or root_check)

4. Placement (scheduler, unchanged)
   placement/instance/{id} = node-3

5. Agent start path (node-3)
   instance placed here, needs secrets?
     material in /run/ccattler/secrets/{id}/ from this boot → reuse (step 8)
     else → state waiting-for-secrets, POST /api/node/secrets {instance_id} (mTLS)
   API address (resolveAgentAPIServerAddress; none → delivery off): init host →
     --api-server {advertise}:9770 in setup.sh's unit (M248); joined worker →
     --api-server, else /etc/ccattler/server-address from cca join; Ansible → template
   this happens before pulling, also when the image is cached:
     placed → waiting-for-secrets → pulling → starting → running   (Flow 14)
   the image pull secret is part of the delivered material (Flow 22)

6. Authorization (API server, secret-delivery store principal)
   caller = node:node-3, enrolled, not disabled
   placement/instance/{id} == node-3
   instance is a service instance: no derived/instance/{id}/job_owner (a job
     records its own name as the instance's service, so a job named like a
     service would otherwise get that service's secrets) and
     desired/service/{svc} exists
   for each secret of the service: grant exists; foreign tenant → share exists
   any check fails → 403 with secret names, audit refusal

7. Decryption and response
   KEK = unwrap(root key, keyring/kek/{version}); DEK = unwrap(KEK)
   plaintext = AES-GCM open(DEK, ciphertext, AAD = canonical key)
   audit: node, instance, service, secret names (never values)
   response over TLS 1.3

8. Materialization (agent)
   /run/ccattler/secrets/{id}/ (tmpfs, dir 0700 root), files 0444, Spec.SecretMounts
   secret files, connection URLs (agent assembles from password + definition);
   bind-mount read-only (ro,nosuid,nodev,noexec) at declared paths. Since M232 the
   container has no tmpfs on /run: runc creates the empty mount points
   (/run/cca-secrets/...) in the container's writable layer; values stay on the
   node's tmpfs

9. Image pull (Flow 14, credentials from step 8), container starts; state running.
   only if the service sets legacy_secret_api true (deprecated, removed after M174):
     per-instance CCA_SECRET_TOKEN/CCA_SECRET_URL env; secret API (:9772)
     answers from /run/ccattler/secrets/{id}/; token revoked at stop; no decryption

10. Cleanup
    container stopped and not restarting here (stopped, removed, re-placed)
      → remove /run/ccattler/secrets/{id}/
```

**Failure and recovery paths:**

```
API unreachable at step 5
  → waiting-for-secrets, reason api_unreachable, retry 2s … 30s backoff
  → not a crash: no crash-loop count, no replacement, no reschedule

delivery refused at step 6
  → waiting-for-secrets, reason not_authorized (names listed)
  → retried immediately when the instance's placement, its service's grant facts
    or a relevant desired/secret_share fact change (agent watches metadata only,
    never secrets/), and at the latest every 5 minutes as a fallback
  → refusal audit records rate-limited per (node, instance, reason)

container crash / liveness restart
  → material present (same boot) → restart without fetching

API unreachable while running
  → nothing happens; container keeps running

agent process restart (same boot)
  → for each /run/ccattler/secrets/{id}/:
       instance running and placed here → keep
       otherwise → remove
  → running containers untouched

node reboot
  → tmpfs empty → every instance goes through step 5 before starting

instance re-placed node-3 → node-5
  → node-5: step 5 (own copy); node-3: step 10 after its container stopped

node disconnected
  → keeps already delivered plaintext until it can clean up (documented limit)

rotation in progress (keyring controller)
  → envelopes carry kek_version; step 7 unwraps with that version; no reader waits

key migration in progress (cca secret migrate-keys, after the migration gate)
  → v1 envelopes opened with the legacy key, re-encrypted as v2 (AAD = current key)
    in batches; observed/keyring/migration persists legacy_v1_envelope_count
  → step 7 reads v1 or v2; every new write is v2
  → after count = 0 and the retirement gate: legacy key retired, v1 refused

gate keys
  → every gate-serving agent: POST /api/node/gate-keys at start and on gate change;
    separately authorized and audited
  → cached in /run/ccattler/gate-keys/{gate}/ (tmpfs, private key 0400),
    never mounted into containers; removed/replaced on gate removal or key rotation
  → agent restart (same boot): reload from tmpfs, keep serving TLS
  → API unreachable: keep serving with cached keys
  → reboot with API unreachable: no TLS on this node, gate_keys = waiting
  → a node without a local backend still terminates TLS (proxies to the VIP)
```

**What must match:**
- The canonical name used as AAD at encryption (step 3) is the name the grant fact references (step 2) and the name delivery looks up (step 7).
- Every API replica opens `keyring/root_check` with its root key; a replica that cannot does not start. The root key is not the legacy key.
- The agent's state machine treats `waiting-for-secrets` like `pulling`: in progress, not failed. It always precedes `pulling`.
- No secret value is written outside `/run/ccattler/secrets/` and `/run/ccattler/gate-keys/` on a node, or into logs, events or `cca` output.

---

## Flow 28: Gate Key Sealing & Delivery (M176)

**Status:** designed 2026-11-07 (decisions: inline keys sealed through the API, plaintext deleted only after every agent fetches gate keys). Replaces the key half of Flow 13; certificates stay plain facts. Spec: [config-secrets.md](config-secrets.md#gate-tls-private-keys).

**Problem**: gate TLS private keys are plain facts (`derived/route/{gate}/tls/key` for auto, `desired/route/{gate}/tls/key` for inline manual keys). Anyone with etcd read access, including every agent, holds every gate's TLS identity.

**Invariant**: a gate private key exists in etcd only as an envelope under `secrets/`. Only the API server decrypts it, and only for an enrolled, non-disabled node whose gate proxy is enabled (decision B: every such node serves every gate). The agent's gate proxy uses a certificate/key pair delivered together, never a certificate from facts with a key from elsewhere.

```
Where the key of a TLS gate lives
  tls auto                         → secrets/route/{gate}/tls/key   (system key, route-tls)
  tls { cert "…" key "…" }  inline → secrets/route/{gate}/tls/key   (system key, sealed via API)
  tls { cert "…" key secret "n" }  → secrets/{n}                    (user secret, cca secret set)
                                     desired/route/{gate}/tls/key_secret = n
  certificate: derived/route/{gate}/tls/cert (auto) or desired/route/{gate}/tls/cert (manual)
  expiry:      derived/route/{gate}/tls/not-after (auto); all plain facts

1. Auto issuance (RouteTLSController, leader, holds the server's secret sealer)
   mode=auto, not-after missing or within 30 days
     → CA issues cert + key
     → one change group (one transaction):
         put derived/route/{gate}/tls/cert, derived/route/{gate}/tls/not-after
         put secrets/route/{gate}/tls/key = seal(key PEM)
     → no derived/route/{gate}/tls/key fact

2. Inline manual key (cca apply, writes facts directly to etcd)
   compiler: key PEM is kept out of the fact list
   apply writes the gate facts first (tls/mode = manual, tls/cert), then
     PUT /api/gate-key {gate, private_key_pem}   (capability secret.write, cluster scope)
       → server validates the gate name and that the PEM is a private key matching tls/cert
       → put secrets/route/{gate}/tls/key = seal(key PEM); audit (gate, principal)
   PUT fails → apply exits non-zero naming the gate; the gate has no key until a
     successful apply (handshakes for its host fail, as with a missing cert)
   order matters: facts first, so step 4 never sees a sealed key without its gate

3. key secret reference (compiler)
   desired/route/{gate}/tls/key_secret = n   (ValidateSecretName, never a route/
     name; writing it needs secret.use like any secret binding; the secret itself
     is created with cca secret set); no key material passes through apply
   the key secret counts only in manual mode (types.GateUsesKeySecret: delivery,
     route-tls and the migration share this rule)

4. Ownership and cleanup (RouteTLSController)
   system key needed ⇔ gate exists ∧ tls set ∧ ¬GateUsesKeySecret(mode, key_secret)
   auto gate with a valid certificate but no sealed key (and no plaintext key
     waiting for migration) → issue a new pair
   not needed → delete secrets/route/{gate}/tls/key (with the stale derived facts)
   auto → manual inline: apply's PUT overwrites the system key; not deleted
   manual → auto: not-after missing → step 1 issues and overwrites

5. Delivery (agent → API, mTLS node principal)
   POST /api/node/gate-keys  (no body)
     → caller node:{id}, enrolled, not disabled, observed/node/{id}/gate_proxy = enabled
     → for every gate with tls: read cert (fact) + key (secrets/…, opened here)
       pair checked with tls.X509KeyPair; mismatch or missing → gate listed as pending
     → response: [{gate, host, certificate_pem, private_key_pem}], pending: [gate]
     → audit: node, gate names (never key material); refusals rate-limited
   store principal: secret-delivery (reads secrets/, desired/route/, derived/route/)

6. Agent cache (tmpfs) and gate proxy
   /run/ccattler/gate-keys/{gate}/certificate.pem, private-key.pem
     (dirs 0700, key 0400, root; write temp file + rename; gone gates removed)
   gate proxy certificate map ← cache only (facts still give host/service/sticky)
   fetch: at start; when the set of TLS gates or a certificate fact changes
     (store watch on desired|derived/route/*/tls/*); every 5 min as fallback;
     API unreachable or a gate pending → back off 2s…30s, keep serving from the cache
   cache loaded before the gate proxy starts; capability facts below are
     retried with backoff until written
   observed/node/{id}/gate_keys = ready | waiting (reason: unreachable, refused, pending)
   written at agent start (new facts):
     observed/node/{id}/gate_key_delivery = v1        (capability, every agent of this version)
     observed/node/{id}/gate_proxy = enabled | disabled   (--proxy; disabled nodes never fetch)

7. Cutover (gate-key-migration controller, leader, one-time and idempotent)
   for each plaintext desired|derived/route/{gate}/tls/key:
     secrets/route/{gate}/tls/key absent → seal it there (desired wins, as in the proxy)
   when every registered (agent wrote observed/node/{id}/state), non-disabled node
   reports gate_key_delivery = v1 (M177 review: enrolled-only nodes such as an
   agentless control plane have no agent to report and would block forever):
     delete the plaintext facts (the one sanctioned writer of desired/route/ besides
     the compiler; cca apply never removes desired/route/{gate}/tls/key and Diff
     never shows it); until then old agents keep reading them
   only gates that use a system key are sealed (a key_secret gate's leftover
     plaintext is just deleted); deleting facts leaves old etcd revisions:
     compact and defragment etcd after the migration completes
   persists observed/gate-keys/migration = {plaintext_count, state}
```

**Failure and recovery paths:**

```
server upgraded, some agents not yet
  → existing keys: plaintext kept until every agent reports v1 (step 7)
  → keys issued, renewed or applied in this window reach upgraded agents only (documented)
agent restart, same boot, API down → serve from /run/ccattler/gate-keys/
node reboot, API down → no gate TLS on this node; gate_keys = waiting (unreachable)
key rotated (renewal or re-apply) → certificate fact changes → agent re-fetches the pair
gate removed → step 4 deletes the system key; agent removes /run/ccattler/gate-keys/{gate}/
node disabled or unenrolled → delivery refused (403, audited); cached keys kept until
  the next successful fetch replaces them (documented: no remote wipe)
```

**What must match:**
- The key the delivery opens (step 5) is chosen by the same rule as ownership (step 4): `key_secret` if set, else the system key.
- The agent never combines a certificate from facts with a key from the cache: both come from one delivery response.
- `api/state_access.go` keeps hiding `/tls/key` facts from state and watch (defense in depth for the cutover window).
- `gate_proxy` is self-reported by the agent; it narrows delivery to nodes that run a proxy, it is not an authorization boundary beyond decision B.
- Server-side compiles (`/api/apply`, `/api/diff`, the policy gate) never read local files: gate `tls` cert/key paths and config `from` files are refused (`ValidateNoLocalFileReferences`), so inline keys reach the server only through `PUT /api/gate-key`, which the CLI refuses to send over plain HTTP to a non-loopback server.
- Controllers seal with the secret store's current key provider (`KeyProviderSource`), so a key rotation applies to new envelopes at once.
- The delivery response is capped at 4 MiB on the agent (about 1000 gates); beyond that the agent reports `unreachable` (known limit).

## Flow 29: Root Key, Keyring & Legacy Key Migration (M177)

**Status:** designed 2026-11-10. Decisions: fresh clusters start directly on v2 with no legacy key; M177 is delivered in four ordered steps and one release. Spec: [config-secrets.md](config-secrets.md#key-hierarchy) (key hierarchy, R1, R7, R8) and "Migration (upgrade order) and cutover gates".

**Problem**: every envelope under `secrets/` and `credentials/` is wrapped directly by `/etc/ccattler/secret-master.key`. That key was copied to every worker before M174, so it is treated as compromised. The server also generates the key silently when the file is missing, and the HA role does not copy it, so HA replicas can each hold a different key (a secret written through one replica cannot be opened by another).

**Invariant**: only API replicas hold the root key; every replica holds the same one (proved by `keyring/root_check`) or refuses to start. New envelopes are v2 (active KEK, AAD = store key) once the cluster is past the migration gate, or from the first write on a fresh cluster. The legacy key never wraps anything new, and after retirement no replica opens a v1 envelope.

```
Inputs on every API replica
  root key    /etc/ccattler/secret-root.key (32 bytes, 0400, root) | --root-key-provider aws-kms|gcp-kms
  legacy key  /etc/ccattler/secret-master.key (optional; upgraded clusters only)
  in-memory store (local simulation, tests): ephemeral root key generated in memory,
    never written; every persistent store requires the file or --root-key-provider

1. Startup checks (before serving)
   root key missing, unreadable, size ≠ 32, group/world-readable → exit
   legacy key present and byte-identical to the root key           → exit
   no silent generation: loadOrGenerateSecretMasterKey is removed

2. Keyring bootstrap (first replica only; create-only transaction)
   keyring/active absent →
     refuse (exit, restore from backup) if any other keyring/ key or any v2
       envelope exists: a lost or partial keyring is never replaced (review F2)
     KEK₁ = random 32 bytes
     txn [compare every key below rev 0]:
       put keyring/kek/1         = wrap(root, KEK₁)
       put keyring/kek/1/state   = active
       put keyring/active        = 1
       put keyring/root_check    = seal(root, fixed value)
       put keyring/legacy        = none | present
       put observed/keyring/migration = {state: completed, legacy_v1_envelope_count: 0}
                                        (fresh)  | {state: not_started} (upgrade)
     fresh  ⇔ no legacy key file on this replica ∧ no envelope under secrets/ or credentials/
     upgrade ⇔ otherwise (legacy key required; v1 envelopes without it → exit with a hint)
   CAS lost (another replica bootstrapped) → re-read keyring/*, continue at step 3

3. Every replica, every start
   open keyring/root_check with the root key; failure → exit (different root key)
   load KEKs it can unwrap; watch keyring/ (new versions, keyring/legacy changes;
     a closed watch is logged and re-subscribed; refreshes run one at a time)
   report observed/keyring/replica/{node-id} = {version, active_kek,
     legacy_key_state, root_check: ok}, rewritten every 10 s under a 30 s lease,
     so stopped replicas disappear and the gates see what each replica acts on

   keyring/legacy is the only authority for write mode and v1 opening (review F3):
     none (fresh) | present → migrating → retired, forward only, each step one
     transaction guarded by the revisions of keyring/legacy and
     observed/keyring/migration after re-checking the value read.
     observed/keyring/migration is progress information, never authority.

4. Sealing and opening (one codec behind SecretStore, CredentialStore, controllers)
   write mode  = v1 if keyring/legacy = present, else v2
   seal v2     = magic | 2 | active_kek | wrap(KEK, DEK) | nonce | AES-GCM(DEK, value, AAD = store key)
   seal v1     = legacy layout, legacy key (upgraded clusters before the gate only)
   open        = magic → v2: KEK by version (unknown version → re-read keyring, else error)
                 no magic → v1: legacy key, unless keyring/legacy = retired → error
   AAD binds the envelope to its key: a value copied to another key does not open

5. Migration gate (POST /api/secret/migrate-keys {confirm_backup: true}; cca secret migrate-keys --confirm-backup)
   capability cluster.admin (irreversible); 409 with every unmet condition unless:
     confirm_backup set; keyring/legacy = present
     every live replica report has this version, the active KEK, root_check ok
     every registered (agent wrote observed/node/{id}/state), non-disabled node
       reports secret_delivery = v2 (an agentless control plane is not counted)
   → keyring/legacy present → migrating (writes are v2 from here), with
     intent/keyring/legacy_migration and migration {state: in_progress} in the
     same guarded transaction (a second start fails: the state is no longer present)

6. Migration (keyring controller, leader, bounded batches)
   scan secrets/ and credentials/ for v1 envelopes
   per batch (≤ keyringMigrationBatchSize, within the runner's transaction budget):
     open v1 with the legacy key → seal v2 (new DEK, AAD = its store key) → put with revision guard
     revision conflict → re-read in the next round (a concurrent user write is already v2)
     legacy key cannot open it → count as unreadable (e.g. written by an HA replica that
       generated its own key); never deleted, never skipped silently
   after each batch persist observed/keyring/migration =
     {state, legacy_v1_envelope_count, unreadable_count, migrated, started, completed}
   runs while keyring/legacy = migrating; v1 count = 0 → state = completed;
   a v1 envelope written later (a replica that had not refreshed yet) re-opens
     it: state back to in_progress, re-encrypted, completed again
   crash at any point → resumes from the remaining v1 envelopes (idempotent)
   THIS IS THE ROLLBACK BOUNDARY

7. Retirement gate (POST /api/secret/retire-legacy-key; cca secret retire-legacy-key)
   capability cluster.admin; 409 unless: keyring/legacy = migrating; every live
     replica report acts on migrating (seals v2); migration completed; full scan
     finds 0 v1 envelopes; no plaintext desired|derived/route/*/tls/key fact;
     every registered, non-disabled node reports legacy_key_file = absent, except
     API replicas (a live observed/keyring/replica/{id} with the same node ID —
     server --node-id = agent node ID): their server opens v1 until retirement
   → keyring/legacy migrating → retired (guarded by the revisions of keyring/legacy
     and observed/keyring/migration, so a v1 write that re-opened the migration
     fails it); replicas drop the legacy key from memory and refuse v1
   Ansible: the worker role removes secret-master.key from non-control-plane hosts
     (asserted); the control-plane roles remove it only with
     -e retire_legacy_secret_key=true, run after this step
   a replica that starts later with the file present: warns once, never uses it
```

**Failure and recovery paths:**

```
replica with another root key        → root_check fails → exits; others keep serving
two replicas bootstrap at once       → one CAS wins; the other reads its keyring
pre-M177 replica still running       → cannot report (step 3) and cannot open v2: upgrade
                                       every control-plane replica before migrate-keys
                                       (documented; the gate cannot see old replicas)
unreadable v1 envelopes              → migration stays in_progress with unreadable_count;
                                       operator re-sets those secrets (cca secret set) or
                                       copies the right legacy key; retirement stays refused
etcd restored to a pre-migration snapshot → restore the previous binaries too (runbook)
legacy key lost before migration     → v1 secrets unreadable; re-create them (documented)
```

**What must match:**
- One codec seals and opens for `SecretStore`, `CredentialStore`, `RouteTLSController`, `GateKeyMigrationController` and `PUT /api/gate-key`; nothing calls `SealEnvelope`/`OpenEnvelope` with a raw key any more.
- The AAD is the exact store key the envelope is written to (`secrets/{name}`, `secrets/route/{gate}/tls/key`, `credentials/{name}`); every writer passes it.
- The legacy key never wraps a KEK, `root_check` or a v2 DEK; tests prove it cannot open any of them.
- Boundaries: the keyring migration controller writes only inside its runner-enforced write domain (`secrets/`, `credentials/`, `observed/keyring/migration`); keyring bootstrap and the migration gate run in the server through its own store. No separate `keyring` store role: controllers run on the runner's store, where a role would never be bound (decided 2026-11-10; controller store isolation is M181). The `api-server` role still has no rule for `secrets/`, `credentials/` or `keyring/`.
- `cca init` writes `secret-root.key` (not `secret-master.key`) for new clusters; the HA role copies `secret-root.key` to every replica like the CA files.

## Flow 30: Keyring Rotation & Root Key Rotation (M178)

**Status:** designed 2026-11-11. Decisions: KEK rotation is allowed only when `keyring/legacy` is `none` or `retired` (it never overlaps the v1 migration); a new `keyring-rotation` controller does it (the migration controller is unchanged); root key rotation is offline (every API replica stopped) and automated by one playbook, because the file root key is the only mode in use (the cloud key providers for AWS KMS and GCP Cloud KMS are behind the `cloudprovider` build tag and untested). Spec: [config-secrets.md](config-secrets.md#rotation-crash-safe).

**Problem**: a KEK or the root key that may have been copied must be replaceable without losing a secret. `POST /api/secret/rotate` answers 409 since M177 (the former in-memory rotation lost every secret on restart). The root key is a file on every API replica; changing it while replicas run leaves some of them with a key that no longer opens the keyring.

**Invariant**: every envelope names the KEK version that wraps its DEK, and that version exists in `keyring/kek/` for as long as one envelope names it. At every point of a KEK rotation, and after a crash at any step, every secret opens on every replica. The root key changes only while no API replica is alive, in one transaction; a replica holding another root key never serves.

### Part A — KEK rotation (online)

```
1. Rotation gate (POST /api/secret/rotate; cca secret rotate)
   capability secret.write at cluster; 409 with every unmet condition unless:
     keyring/legacy = none | retired
     no intent/keyring/rotation exists (one rotation at a time)
     fewer than keyringMaxRetainedKEKVersions (8) KEK versions kept (each rotation
       adds one for the retire grace; the root key re-wrap must fit one etcd txn)
     every live replica report has this build version, active_kek = keyring/active,
       root_check ok
   → re-prove the root key (Refresh), then txn guarded by the revisions of
     keyring/active, keyring/legacy and keyring/root_check, intent create-only:
       put intent/keyring/rotation = {target_version: active + 1, requested_by, requested_at}
       put observed/keyring/rotation = {state: in_progress, target_version, started}
   returns at once; the work is the controller's

2. keyring-rotation controller (leader; reads keyring/, intent/keyring/rotation,
   observed/keyring/, secrets/, credentials/). Each cycle does the first step
   that is not done yet; every step is decided from stored state only. Without
   an intent and without any non-active version it does nothing (no scan).
   The intent is a fact anyone with store write could forge (until M181), so
   the controller acts on it only if target = active + 1 and keyring/legacy is
   none | retired, and switches only to a target KEK that unwraps (review).

   a. Create    keyring/kek/{target} absent →
                  put keyring/kek/{target}       = wrap(root, random 32 bytes)
                  put keyring/kek/{target}/state = pending
                (one group; the runner compares both keys absent: create-only)
                crash after it → an unused pending version, picked up in b

   b. Switch    keyring/active < target →
                  put keyring/active               = target
                  put keyring/kek/{target}/state   = active
                  put keyring/kek/{previous}/state = draining
                (one group, guarded by the scanned revisions)
                replicas see it through their keyring watch and seal with target;
                a replica that meets an unknown version re-reads the keyring (Flow 29 step 4)

   c. Re-wrap   v2 envelopes whose kek_version ≠ active, ≤ keyringRewrapBatchSize per cycle:
                  unwrap the DEK with its KEK version → wrap with the active KEK →
                  put the envelope back (header and wrapped DEK change; nonce,
                  ciphertext and AAD are byte-identical), guarded by its scanned revision
                revision conflict → re-read next cycle (a concurrent user write is
                  already under the active KEK)
                after each batch: observed/keyring/rotation = {state, target_version,
                  rewrapped, remaining, unreadable_count, unreadable_keys (≤ 10), started}
                an envelope that cannot be re-wrapped (malformed, unknown KEK) is
                  counted and listed, never rewritten or deleted

   d. Retire    a draining version with 0 envelopes naming it ∧ every live replica
                report has active_kek = keyring/active →
                  put keyring/kek/{v}/state          = retiring
                  put keyring/kek/{v}/retiring_since = now (RFC 3339)
                when nothing is left to re-wrap and no replaced version waits for
                replica reports:
                  delete intent/keyring/rotation
                  put observed/keyring/rotation = {state: completed, ..., completed}
                a version still named only by unreadable envelopes stays draining
                (never deleted) without blocking completion; the operator re-sets
                the listed secrets (cca secret keyring-status) and it retires later
                (a new rotation may start while older versions are retiring)

   e. Delete    a retiring version, now − retiring_since ≥ --keyring-retire-grace
                (default 7d, minimum 1h) ∧ every live replica report has the active
                KEK ∧ this cycle's full scan finds 0 envelopes naming it →
                  delete keyring/kek/{v}, /state, /retiring_since
                an envelope naming a retiring version appears (should not happen) →
                  state back to draining, retiring_since deleted, re-wrapped in c
```

Replica reports (`observed/keyring/replica/{node-id}`, Flow 29 step 3) are unchanged; steps d and e use `active_kek`. A replica that stopped reporting is not counted. A replica that was paused or partitioned past its lease could still seal with an old KEK when it resumes, before its watch fires; the retire grace (at least 1 h, default 7 d) makes that window practically closed, and an envelope naming a retiring version sends it back to draining. The delete transaction's guards cover only part of a large `secrets/` area, so the full scan is not atomic against a write in the same instant: the grace, not the scan, is the protection.

### Part B — Root key rotation (offline, one playbook)

Reworked after the security review of 2026-11-11 (findings F1–F11 in milestones.md Phase 178).

```
Operator runs: ansible-playbook rotate-root-key.yml   (API down ~1 minute;
agents and running containers are not touched; new instances that need secrets
wait in waiting-for-secrets and start when the API is back)

Stage of a host (cca secret root-key-status, read-only):
  idle       key file opens keyring/root_check, no .next
  staged     key file opens, .next present (not committed)
  committed  .next opens, key file does not (or is absent): swap pending
  invalid    nothing opens (wrong files, or a cloud root key)

Playbook deploy/ansible/rotate-root-key.yml (control-plane hosts, any_errors_fatal;
every step is decided by the observed stages, never by where a previous run stopped)
  1. refuse a cloud root key (--root-key-provider); require the same cca version on every host
  2. stop cca-server one host at a time
  3. (inside the rescue block from here)                       failure → rescue: read the
     require systemctl is-active = inactive everywhere          first host's stage; not
     read every host's stage; any invalid → stop                committed → start the
     committed = any host committed, or                         servers on the old key;
       -e resume_root_key_rotation=true (a run that failed      committed → leave them down;
       after the commit, hosts idle with .old present)          fail either way with the
     .old present and not committed → stop: ambiguous            stage, re-run goes forward
       (archive it or pass resume_root_key_rotation)
  4. (not committed)
     a. etcd snapshot + etcdutl snapshot status
     b. first host: cca secret generate-root-key --path .next
        (an existing .next is reused, never regenerated)
     c. copy .next to every replica through a 0700 staging
        dir on the controller (no_log, deleted in always:),
        verify each copy's sha256 against the first host, sync
     d. first host: cca secret rotate-root-key --commit
  5. every host: cca secret rotate-root-key --finish (no-op where already done)
  6. start cca-server one host at a time; each must listen on its API port and
     stay active before the next starts (the server opens the keyring before it
     listens, so listening proves the new key; a wrong key exits)
  7. fresh etcd snapshot + status check
  8. old key: shredded, or with keep_old_root_key=true archived as
     secret-root.key.retired-<time>; a finished run never leaves .old.
     The copy cca init left in /tmp/cca-init is shredded too
  9. cca secret rotate (KEK rotation, unless rotate_kek_after=false); a refusal
     fails the play (the root key rotation stands); then wait for completed
 10. print the new key's fingerprint: back the key up off-node

cca secret rotate-root-key --commit|--finish [--path /etc/ccattler/secret-root.key]
  (local, talks to etcd like cca server; never generates a key)
  both: wait up to 45 s until no observed/keyring/replica/* is left
  --commit (first host)
    committed → only the swap (crash after the transaction), no etcd write
    not staged → refuse ("nothing to commit"); a second commit after success
      therefore never rotates again (review F2)
    refuse: .old exists; .next = current key or = legacy key; a replica report
      re-appeared; intent/keyring/rotation exists (KEK rotation running)
    wrap every KEK and root_check with .next and unwrap them again in memory (dry run)
    ONE transaction, guarded by the revisions of every keyring/kek/{v},
      root_check and keyring/active, and by the ABSENCE of intent/keyring/rotation
      and keyring/kek/{max+1}(/state), so a stale replica cannot add a KEK under
      the old root key in between (review F1):
        put keyring/kek/{v}    = wrap(new, KEK_v)   for every version
        put keyring/root_check = seal(new, fixed value)
      THIS IS THE POINT OF NO RETURN (before it, the old key still works everywhere)
    swap: {path} → {path}.old, {path}.next → {path}, fsync the directory
  --finish (other hosts): committed → swap and verify the installed key opens;
    idle → no-op; staged → refuse (commit first); never writes etcd
  generate-root-key fsyncs the file and its directory (review F3)

A replica process re-proves its root key (Refresh → root_check) before it
creates a KEK or starts a KEK rotation, and its keyring watch exits the
server when root_check stops opening (review F1, F5).
```

**Failure and recovery paths:**

```
KEK rotation
  crash between any two steps      → the next cycle resumes from stored state; every
                                     envelope names an existing version
  leader change mid-rotation       → the new leader continues (nothing is in memory)
  replica with a stale active KEK  → seals under the previous version; step c re-wraps
                                     it; step d waits until every report shows the new one
  rotate while a rotation runs     → 409 (intent exists)
  envelope that cannot be re-wrapped → listed in the status; the rotation completes,
                                     its KEK version stays draining until the secret
                                     is re-set (it never blocks later rotations)
  forged intent (store write)      → ignored unless target = active + 1 and the
                                     legacy key is none | retired (M181 closes it)
  many rotations in a row          → refused at 8 retained versions until the retire
                                     grace deletes old ones
  etcd restored to an older snapshot → the snapshot holds its own keyring (KEKs are
                                     wrapped by the root key); consistent as a whole

Root key rotation
  a server is still alive          → refused (playbook: systemctl; command: replica
                                     reports, re-read right before the transaction)
  failure before the transaction   → rescue starts the servers on the old key; .next
                                     stays and is reused (never regenerated) next run
  transaction committed but the    → stage committed: rescue leaves the servers down;
    client saw an error              re-run goes forward (--finish everywhere)
  crash during the swap            → --commit / --finish finish it (stage committed)
  stale replica adds a KEK under   → the transaction fails (kek/{max+1} guard) or the
    the old key                      replica refuses (Refresh fails root_check)
  replica started with the old key → root_check fails → it exits (Flow 29 step 3)
  replica alive during the         → its keyring watch fails root_check: it exits
    transaction (playbook bypassed)
  second rotation with .old left   → refused before anything changes (review F6)
  failure after the commit, hosts  → re-run with -e resume_root_key_rotation=true:
    idle, .old present               finish, start, clean up
  rollback after the transaction   → restore the step-4a snapshot together with
                                     secret-root.key.old (kept until step 8)
  etcd snapshots taken before the  → open only with the old key: archive it with them
    rotation                         (keep_old_root_key=true) or delete both
  OLD ROOT KEY LEAKED              → re-wraps never change a DEK. Whoever holds the old
                                     root key and any etcd snapshot (or etcd copy) from
                                     before the rotation can decrypt every secret value
                                     that existed then, also after both rotations:
                                     re-set those values (cca secret set). Root + KEK
                                     rotation (step 9) protect what is written after,
                                     and stop the old key from opening the live keyring
```

**What must match:**
- Re-wrap changes only the envelope header and the wrapped DEK. The DEK, nonce, ciphertext and AAD (store key) stay; a test compares them byte for byte.
- A KEK version is deleted only in state `retiring`, after the grace period, after a full scan in the same cycle found no envelope naming it. No other code path deletes under `keyring/kek/`.
- Replicas seal only with `keyring/active`. Retirement waits for every live replica report to show it.
- The `keyring-rotation` write domain is `keyring/kek/`, `keyring/active`, `secrets/`, `credentials/`, `intent/keyring/rotation`, `observed/keyring/rotation`. It never writes `keyring/root_check` or `keyring/legacy`. The gate (step 1) runs in the server through its own store, like the migration gate.
- `cca secret rotate-root-key` is the only writer of `keyring/root_check` after bootstrap, and re-wraps every KEK version in the same transaction as the check value: there is no state where some KEKs are under one root key and some under another.
- The playbook holds no logic of its own: it stops, runs the commands, copies, starts and checks, and chooses rollback or forward only from `root-key-status`. The refusal conditions live in `cca`.
- Nothing ever deletes or regenerates a `.next` that may hold the committed key: `generate-root-key` refuses to overwrite, `--commit` never generates, and the swap is the only rename of `.next`.
- The old root key never wraps anything after the transaction; a test proves it opens neither `root_check` nor any `keyring/kek/*`.

## Flow 31: Instance Count Limits (M217)

**Problem**: `POST /api/scale` accepted any count for any name. `scale a-web
100000` created 436 real instances before the nodes were full (M214 run 1),
`scale nosuch 2` created instances of a service nobody declared, and a failed
store write still answered `ok: true`. `instances` in a configuration had no
upper check either.

**Invariant**: An instance count above the approval limit takes effect only
when a `cluster.admin` principal repeats that exact count as approval. A count
is accepted only for a declared service. A count that was not stored is never
reported as stored.

```
types.ServiceInstanceWarningThreshold = 500   warn from here
types.ServiceInstanceApprovalLimit    = 600   above this: approval needed
no absolute ceiling

requested count N for service S (scale API: instances; apply: the largest of
instances, scale min, scale max):

  N <  500           → accepted
  500 ≤ N ≤ 600      → accepted, response carries a warning
  N >  600           → refused (400), unless
                         approved_instances == N          (typo guard)
                         and caller holds cluster.admin   (else 403)
                       then accepted with the warning, and logged with the
                       principal, the service and the count

POST /api/scale {service, instances, approved_instances}
  → desired/service/{S} marker absent            → 404, nothing written
  → limit rule above
  → one transaction, guarded by the marker's revision:
        desired/service/{S}/instances      = N
        intent/user/service/{S}/instances  = N
      store error                           → 500
      marker changed or deleted meanwhile   → 409, nothing written

POST /api/apply {config, files, approved_instances}
  → parse, compile, every gate stage (unchanged)
  → limit rule for every service in the compiled facts (a declaration marker
    with an image; groups and templates included), right before commit:
    policy gate → AdmissionCheck passed to EvaluateAndCommit,
    no gate     → after authorization
  → a service above the limit whose count differs from approved_instances
        → 400 naming the service and its count, nothing written
  → answer carries one warning per service from 500 on
cca apply --simulate: same rule, no capability check (local, in memory)

intent resolver, every cycle (orphans, also those created before M217):
  name with a user/autoscaler intent or an effective count
  and no desired/service/{name} marker
        → effective/service/{name}/instances = 0
        → instance controller scale-down stops its instances
  (never delete the effective count: the instance controller iterates only
   names that have one, so deleting it would leave the instances running)
```

**CLI**: `cca scale S N` above the limit asks the user to type the count again
on a terminal; without a terminal it needs `--approve-above-limit N`. `cca
apply` takes the same flag. The approval is checked by the server; the prompt
is only the way to supply it.

**Not a capacity promise**: the limit stops mistakes, not large clusters. A
count far above what the nodes can hold stays pending, and every instance is
about 15 facts in etcd; counts in the tens of thousands are untested and can
overload etcd and the controllers.

**Known gaps**: the autoscaler's `scale max` is checked at apply, not at each
scaling step; a job's `parallelism` has no limit. `TenantLifecycle` in
`tenant/lifecycle.go` deletes a removed service's effective count, which by
the rule above would leave its instances running; it has no production
caller today (dead code, M217 Phase 217 note).

Spec: `openspec/specs/service-scaling` (change archived as `openspec/changes/archive/2026-11-16-scale-api-safety`).

## Flow 32: Service Names and Fact Keys (M230)

**Problem**: service facts are `desired/service/{name}/{field}` and a name could
contain `/`, so the declaration of `web/image` was the same key as service
`web`'s image. Applying both left `web`'s image empty (M217 security audit),
and the code that splits keys back used four different rules (field lists from
the end and from the start, the first `/`, and a map of known names whose
iteration order decided between `payments` and `payments/checkout`). A
service's tenant was also read from the first segment of its name, so the name
decided who saw and paid for it.

**Invariant**: a new service name is one DNS label, unique across the cluster;
its tenant comes only from its owner fact. Every service-keyed fact belongs to
exactly one service and every reader agrees which, including for names stored
before the rule, which are never deleted, renamed or reinterpreted.

```
name rule (types.ValidateServiceName, D3'):
  one DNS label          lowercase letters, digits, '-', ≤63 chars; no "/"
  refused with           the name and a hint: flat name + "owner <team>"
  references             network allow/deny source and target (wildcards "*"
                         and "any" excepted), same rule (D13)

owner (D11):
  desired/service/{name}/owner   written only when the configuration says
                                 owner <tenant>; never derived from the name
  no owner fact                  platform-owned: no tenant, visible only to
                                 cluster-scope grants, no quota or fair share,
                                 never removed by tenant deletion, GC or
                                 export cleanup
  one owner fact                 TenantRegistry.ResolveTenantForService (one
                                 service) or scanServiceOwners (one scan, for
                                 GC, tenant deletion, quota count, CPU sum):
                                 not found → platform-owned; other error →
                                 returned (visibility hides, quota and policy
                                 gate refuse, GC and tenant deletion delete
                                 nothing in that run, isolation denies)
  owner omitted on re-apply      the stored owner fact is deleted
                                 (lang.collectStaleOwnerFacts, both apply paths)

field roots: the first field segment of every service key constructor in
package types; one set in types/service_names.go, kept complete by
types/TestEveryServiceKeyConstructorUsesARegisteredRoot. Reserved segments
are the roots plus the per-service sub-keys "port" (network/vip/service/
{name}/port), "allow" (export/{name}/allow/{tenant}) and "uses"
(import/{consumer}/uses/{name}).

split left to right (types.SplitServiceFactKey), for desired/, effective/,
observed/, intent/user/, intent/autoscaler/ and derived/ service prefixes;
kept for names stored before the rule:
  strip prefix → keep first segment → first later segment that is a root
  starts the field path → no root: declaration marker

split from the end (types.SplitServiceKeyFromEnd, SplitServiceVIPKey), for
families whose name is followed by a fixed number of segments:
  endpoint/service/{name}/{instance}/{port}     two trailing segments
  observed/metric/service/{name}/{metric}       one trailing segment
  observed/cloud/loadbalancer/{name}/{field}    one trailing segment (address, state)
  network/vip/service/{name}[/port]             "port" last → port key

declared service = marker desired/service/{name} with an empty value
  (a non-empty value there is another service's field fact)

write paths that check the name:
  lang.Compile          apply via policy gate and direct, cca apply --simulate,
                        cca run, cca lint (also network rule references)
  POST /api/scale       (also refuses "/" through ValidateResourceName)

names stored before the rule (cca server startup, every apply; D5', D6):
  scan desired/service/*/image keys (every compiled service has one; markers
  can be overwritten) → every candidate name that breaks the rule
  colliding (a reserved segment after the first, e.g. web/image):
    startup → log: name, colliding key desired/service/{prefix}/{root},
              possibly damaged service {prefix}, the key's original owner
              cannot be determined; keep running
    apply   → a compiled key equal to the colliding key or under it → 400
              naming both; nothing written
  not colliding (payments/checkout):
    startup → log: name, no longer valid; it keeps its own facts, VIP and
              instances; platform-owned unless it has an owner fact
    apply   → never refused because of it
  never    → delete, rename, stop or reattribute a stored service's facts
  removal  → M206 (prune)

discovery (network controller, DNS server; D14):
  exposed ports through the splitter → every declared service gets a VIP
  DNS: strip the cluster domain; one label left → VIP of that service;
    more labels, or no VIP → hostname record as queried, else NXDOMAIN
  container hostname = {service}-{first 10 ID chars} (types.ContainerHostname)
  no network/dns/{service} fact: the DNS server resolves through the VIP key;
  old ones are deleted once, hostname/ and instance/ records are left alone
```

Spec: `service-naming`, `service-ownership`, `service-discovery` (change `hierarchical-service-names` until archived).

## Checklist for New Features

When adding a new feature that touches the runtime:

1. **Does the main container get it?** If yes, check if init containers need it too (Flow 1).
2. **Does it need DNS?** If yes, verify the chain from dnsmasq to container `--dns` (Flow 2).
3. **Does it use secrets?** If yes, verify master key distribution via `cca join` (Flow 3). After M174: secrets reach nodes only through delivery (Flow 27); never read `secrets/` on an agent.
4. **Does it use advertise address?** If yes, ensure it's propagated consistently (Flow 6).
5. **Does it need cross-host networking?** If yes, verify all three endpoint facts exist (Flow 7).
6. **Does it add a new env var or config to containers?** If yes, ensure it's resolved at materialization time, not stored pre-rendered.
7. **Does it use instance state to make decisions?** If yes, determine whether the decision is about runtime behavior (use `stateWithControllerStop`) or scheduling intent (use `effectiveInstanceState`). Never use `node_failure` markers for runtime decisions (Flow 8).
8. **Does it start containers?** If yes, verify it goes through the image pull lifecycle (Flow 14) — secrets delivered first when needed (Flow 27), then pull, start with `--pull=never`. Never assume the image is cached.
9. **Does it expose external HTTPS?** If yes, verify certificates flow as facts and private keys only through sealed storage and gate-key delivery (Flows 13, 28). The agent never issues certs.
10. **Does it mount volumes from several instances?** If yes, check whether the provider supports shared attach (Flow 14); exclusive volumes need all instances on one node.

---

## Flow 33: In-Place Restart With Back-off (M233)

**Problem**: When a container exited, the agent restarted it on the same reconcile cycle, about once a second, forever. The instance stayed `running`, so the failure controller's crash-loop back-off and circuit breaker (which count `failed` instances only) never applied, and `observed/instance/{id}/restarts` was written nowhere (a MariaDB crash loop in M232 showed 0 restarts).

**Invariant**: An exited container is restarted in place, on the same node under the same instance ID, only after a wait that doubles on each further exit. The wait is visible as the instance state `crash-loop-backoff`, every restart is counted, and the failure controller never replaces an instance in that state.

```
agent reconcile cycle, instance placed here, container missing or not running:

  container missing (never started, stopped by a config reload)
      → reconcileDesiredInstance; if it started: entry waiting=false, lastStartedAt=now

  container exited, no back-off entry (agent restarted since the start)
      → restart at once (count +1 when it started, entry created), back off from the next exit

  container exited, entry.waiting == false              (a new exit)
      if now - lastStartedAt >= 10 min → attempts = 0   (stable run: start over)
      attempts++ ; wait = backoff.Delay(10 s, 5 min, attempts)   10 s, 20 s, 40 s … 5 min
      retryAfter = now + wait ; waiting = true
      PUT observed/instance/{id}/exit-reason   (exit code ≠ 0)
      PUT observed/instance/{id}/state         = crash-loop-backoff
      PUT observed/instance/{id}/status-reason = "exited with code N; restarting in 40s"
      → skip this cycle

  container exited, waiting, now < retryAfter
      config hash differs from observed/instance/{id}/config-hash (Flow 16)
          → drop the entry (back-off reset), restart now          (a fix needs no wait)
      else → nothing, state and reason stay as published

  container exited, waiting, now >= retryAfter
      → reconcileDesiredInstance (a new container, a new IP while M237 is open)
        started  → restarts += 1 (observed/instance/{id}/restarts), waiting = false, lastStartedAt = now
        bailed out (image pull failure or back-off, secrets not ready, init step failed,
                    volumes not ready, config unreadable) → nothing is counted: no restart,
                    no new exit; the entry stays waiting with its past retryAfter, so every
                    cycle retries, and the bail-out's own state (image-pull-backoff,
                    waiting-for-secrets, …) stays visible instead of crash-loop-backoff

  instant exit (M238): the container has exited by the first Status after a successful Start
      → startInstanceAndPublishState publishes starting (never failed, no exit reason)
      → the next cycle finds it exited and handles it as "a new exit" above

  process could not start (M238): Start returns a StartError with ProcessFailed
      (containerd: runc reports "unable to start container process: [error during
       container init: ]exec: \"…" from create task or start task (runc 1.1 / 1.4) —
       missing or non-executable entrypoint; containerd has already removed the
       container and its network; StartError.ProcessError = runc's `exec: "…": …` part)
      → PUT config-hash = hash the start was built from (Flow 16: a config change during
        the wait ends it, an unchanged config does not)
      → recordInstanceStartFailure: PUT exit-reason = ProcessError, then the same wait as
        "a new exit" (reset decided from the previous lastStartedAt): state
        crash-loop-backoff, status-reason `exec: "/x": stat /x: no such file or directory;
        restarting in 10s`; then lastStartedAt = now, entry.startFailed = true
        (the full containerd error is in the agent log only)
      → container missing but entry.startFailed: treated as "exited, waiting" (no restart
        before retryAfter); the retry counts as a restart (restarts += 1) whether or not
        its process starts this time

  running path (List said running): Status no longer running (exited between the two calls)
      → observeInstanceState returns starting, never failed; the next cycle sees the exit

instance no longer placed here → entry dropped with the stale-instance cleanup
```

- The back-off lives in agent memory (`crashLoopBackoffs`); an agent restart loses it, the count in the store survives.
- `crash-loop-backoff` is not `failed`: `findInstancesPlacedOnThisNode` keeps the instance desired, the failure controller does not act on it, the endpoint controller removes its endpoint (not `running`). A node failure still marks it `failed` (node failure controller), a drain still evicts it, a rollout can stop it, `cca restart` restarts it. Rollouts (Flow 34, M241): an in-place restart reuses the instance's recorded image (`derived/instance/{id}/image`), never the service's newer desired image; the restarts of a new-image instance count as new-image failures and roll the rollout back (`TestRolloutRollsBackSmallServiceOnRestarts`); a crash-looping old-image instance is stopped first, without using `max_unavailable`. `cca status` RUNTIME HEALTH and the e2e health check show it on its own (M238 D6).
- A failed `Start` that is not the workload's own (image not found, CNI, netns, create container, other task failures such as cgroup, seccomp, mounts or the shim; `ProcessFailed` false) publishes `failed` as before (the failure controller replaces it, Flow 15), possibly on another node. Only containerd sets `ProcessFailed` (`extractRuncProcessExecFailure`); start errors of the process and nerdctl runtimes stay `failed`.
- The agent never publishes `failed` from observing a container (start path or running path, M238): an exited container always reaches the back-off in place.
- The base, maximum and reset durations are agent fields set from `crashLoopBaseDelay`, `crashLoopMaxDelay`, `crashLoopResetPeriod`; tests set short values.
- The same `backoff.Delay` formula serves the image pull back-off (Flow 14 states) and the failure controller's replacement delay.
- Not covered: keeping the IP across restarts (M237), rescheduling to another node.
- Previous run's log (M234): every start (`ContainerdRuntime.Start`) moves `<id>-json.log` to `<id>-json.log.previous` before the new task opens the log (the shim appends), so the run that exited stays readable with `cca logs --previous`; one previous run per instance. An instant exit keeps its log the same way (it is restarted in place under the same ID, M238); a start whose process could not start writes no log (no process ran), so `--previous` then shows the run before it, if any. Stopping a container keeps `/var/lib/ccattler/logs/<id>/`; the agent's stale-instance cleanup calls `RemoveInstanceData` (optional `runtime.InstanceDataRemover`) when the instance leaves the node.

## Flow 34: Rolling Update and Rollback (M241)

**Problem**: Since M233/M238 a crash-looping instance stays `crash-loop-backoff` instead of becoming `failed`, and the rollout controller rolled back only on 3 `failed` new-image instances, so a broken image stalled the rollout. The agent restarted old instances in place with the service's new image, restart counts outlived re-created ordinals, `previous_image` was never deleted (no tracking from the second rollout on), node loss counted as image failure, and stops were in map order.

**Invariant**: An instance runs only the image recorded when it was created; only a rollout moves a service to another image, by replacing instances within `max_unavailable` (unhealthy old instances first), counting a new instance only once it has stayed healthy for `min_healthy_time`. New-image failures (restarts + `failed`, lost nodes excluded) reaching half the desired count (3…200), or no progress for the progress deadline, roll back to the last known-good image with a recorded reason. A waiting rollout always says why; stalled and rolled-back services show in `cca status`.

```
apply image b (was a)  → desired/service/{svc}/image = b
                         apply answer warns when b == rollout/rolled_back_image (D9)

InstanceController creating an instance, FailureController replacing one   [D1, D2, D13, B1, B4]
  instance-create/{id} | replace/{failed id} group: observed marker/service/state=pending
        + derived/instance/{id}/image = desired image (buildInstanceIncarnationChanges)
        + DELETE observed/instance/{id}/{restarts,created-at,started_at,last_exit,exit-reason,probe/*}
          left by an earlier instance with the same ID (re-created stateful ordinal)
Agent start / in-place restart (Flow 33)
  image = derived/instance/{id}/image; missing → desired/service/{svc}/image (pre-M241
        instance, logged once); any other read error → no start this cycle         [B5]
  every start: PUT observed/instance/{id}/started_at = now, DELETE probe/readiness,
        then the state                                                       [D10, B4]
  every exit: PUT observed/instance/{id}/last_exit = "exited with code N" (kept after
        the restart, for the rollback reason)
  running container: observed/instance/{id}/image (the image it was started with)
        ≠ derived/instance/{id}/image → stop it, the next cycle starts the recorded
        image (the ID was re-created while the old container ran: a stateful ordinal
        whose stop the agent never saw because the re-creation overwrote it)      [2e.1]
  exited or start-failed container with the same mismatch: the exit is the old image's,
        so no exit, back-off or restart is recorded; the back-off entry is dropped and
        the recorded image starts at once (the config hash has no image input and
        never ended that wait)                                                     [2f.1]
Scheduler, per-node service: a node is taken only by a placed instance that is not
        stopped; a stopped one keeps its placement until GC, which waits for the
        replacement, so it must not block the replacement's node                  [2e.2]
        Requests: a stopped instance's CPU and memory requests are no longer
        counted (computeNodeLoadAndResourceUsage), and it no longer counts for
        spread (countServiceInstancesPerNode)                               [2g.1, 2h.1]
        "Stopped" for the scheduler is the observed state stopped or
        derived/instance/{id}/controller_stopped = true: a surplus the instance
        controller marked is never placed and holds no slot or resources    [2i.2]
Agent state publish: by CAS on the state's revision read just before, never over
        a stopped written by another component (a rollout's stop); the instance
        leaves the desired set next cycle and its container is stopped. Testbed:
        a plain Put turned a rollout's stop back into running, the instance
        controller marked the new instance surplus, the scheduler placed it, and it
        held the node's CPU for good                                            [2i.1]
        And only what changed: state and node are put only when the stored value
        differs, and a publish with nothing left sends no transaction; the compare
        on the state revision stays with whatever is written. Testbed: every
        running instance's unchanged state was rewritten each cycle   [M266 D1]
        Accepted accounting trade-off (M241; proper fix M246): marking an instance
        stopped releases its requests in the scheduler before its container is gone.
        Until the agent has stopped it, the node's real usage can exceed its
        accounted requests. Bound: pre_stop hook ≤ 30 s (lifecycleHookTimeout), then
        SIGTERM and the service's termination_grace_period (user-set, no upper
        limit), then SIGKILL and ≤ 10 s wait (StopWithGracePeriod); only a process
        that survives SIGKILL outlives it. Every stop path opens this window:
        rollouts, `cca stop`, and `cca restart`, which marks every replica at once
        (up to 2x a node's requests). Per-node start-new-first (below) opens it on
        every node, and overlapping rollouts of several services add up per node.
Agent, per-node replacement on the node of the instance it replaces: the desired
        loop starts the new instance (pull, start) before the stale loop stops the
        old one (pre_stop, grace period), so the node keeps the service throughout;
        the brief overlap is safe (per-instance IPs, no host networking or host-port
        clash). Deliberate: stop-first would leave the node, or a one-node cluster,
        without the service for the pull, start and grace period                  [2g.3]
        A service with an exclusive volume is the exception (M358, approved, not yet built): it gets no extra
        instance and replaces in place, one at a time, also without `stateful`; the access mode decides. Its image
        is fetched, the old container stopped and confirmed gone, then the new one starts (Flow 41). A rollback
        goes the same way. max_unavailable 0 cannot be met: the rollout stays put and says so.

RolloutController pass, per service (sorted), instances sorted by ID     [D3–D7]
  image(instance) = derived/instance/{id}/image, else observed image; "" → new
  old = active instances whose image ≠ desired; new = the rest
  unavailable = failed | crash-loop-backoff | image-pull-backoff | node_failure
  failures = Σ restarts(new) + count(new failed), node_failure skipped, only new instances
        created since rollout/started_at (− 30 s clock skew; no created-at → counted) [D13]
        and started on their recorded image (observed image = recorded image): until
        then the restarts and state are the previous image's                       [2f.2]
  threshold = clamp(ceil(desired instances / 2), 3, 200)
  healthy(instance) = running ∧ observed image = recorded image (when one is recorded:
        the agent started this incarnation, 2e.1) ∧ now − started_at ≥ update {
        min_healthy_time } (default 10s; no started_at → counts at once, an older agent) ∧
        probe/readiness = ready when the service has a readiness probe                [D10]

  pace: max_unavailable / max_extra from update {}; unset, stateless: 25 % of expected
        (down: floor, up: ceil) [D12]; stateful and per-node: 1 / 0, never a surge, an
        explicit max_extra ignored (apply warns) [D14]; both 0 → max_unavailable 1;
        capped by the disruption budget (min_available against the expected = effective
        count, also for per-node services, 2g.2); rollback / stalled: max_unavailable ≥ 1   [D14]
  exclusive volume (M358): max_extra 0 and max_unavailable 1 (0 stays 0), whatever update {} says
  surge: InstanceController adds min(rollout/surge_allowance, old-image instances left)
        to the count, only for a stateless service, so new instances never outnumber
        the expected count and none is scaled down at the end; the pass that stops the
        last old instance deletes surge_allowance                           [D14, 2e.3]
  state none/complete/rolled-back and old exists
      → rolling: previous_image = most common old image, target_image = b, revision+1,
        history/{rev} = previous, surge_allowance = max_extra, progress_at = started_at = now,
        DELETE rollback_reason, rolled_back_image, rolled_back_at, failures
  state rolling/rollback/stalled and desired ≠ target_image (image changed mid-rollout)
      → same, previous_image kept (the last known-good image; after a revert, the
        revert's target) [D14]; desired = previous_image (a revert) → no
        previous_image: it can never roll back                                       [D13]
  no old instance, ≥ expected count healthy, every new instance healthy
      → rolling: complete;  rollback/stalled: rolled-back (complete when no rollback_reason:
        a rollback stored by an older server, L1)
        DELETE previous_image, target_image, failures, surge_allowance, reason, progress_at,
        running_new, started_at
        (rollback_reason, rolled_back_image, rolled_back_at stay until the next rollout)
  rolling: PUT failures (when changed); failures ≥ threshold
      → rollback group: desired/service/{svc}/image = previous, target_image = previous,
        state = rollback, DELETE surge, rollback_reason = "N failures ≥ T on b: <exit reason>",
        rolled_back_image = b, rolled_back_at = now, progress_at = started_at = now;
        <exit reason> = last_exit of the failing instance with most restarts; one warning logged
  stops (not paused): every unavailable old instance (no budget; except node_failure ones,
        which the failure controller replaces, and ones already stopped: B2), then healthy
        (running) old ones in ID order while expected − healthy of any image stays within
        max_unavailable (D11), only while a new instance is healthy (or none exists and no
        unhealthy one is being replaced)
        → PUT observed/instance/{id}/state = stopped
  progress = a stop, or more healthy new instances than rollout/running_new
        → progress_at = now (absent while paused; resuming restarts the deadline)
  no progress for update { progress_deadline } (default 10m), not paused:
        rolling  → rollback as above, rollback_reason = "no progress for 10m: <reason>"
        rollback → stalled (keeps retrying; progress → rollback again)
  reason (written when changed): paused | previous image also fails (N failures on a)
        | waiting for <id> (<state>: <status reason>, or "unplaced: insufficient_capacity
          (cpu …m, memory …Mi)" from derived/scheduler/unplaced/{id}/*)
        | waiting for <id> to stay healthy (until HH:MM:SS UTC | readiness <state>
          | still runs "<old>", not yet started on <recorded>)
        | waiting for the first new-image instance | max_unavailable 0: waiting for an
          extra instance to become healthy | max_unavailable N used up: U of E expected
          instances not healthy (<ids>) | replacing N old-image instances
```

- Desired and observed stay separate: the rollback writes `desired/service/{svc}/image` (as Nomad's `auto_revert`); re-applying the configuration starts a new rollout and warns.
- `max_unavailable` bounds unavailable capacity, as in Kubernetes: stopped old instances and new ones not yet healthy count against it, so a service never has more than `max_unavailable` of its expected instances down at once (D11). The 25 % defaults make a small service surge first: a 1-instance service gets `max_unavailable 0`, `max_extra 1` (D12).
- The failure count is current facts only: a `failed` instance the failure controller replaces drops out of it; crash loops stay on the same instance and keep counting.
- A new instance counts only once it stays healthy (D10): an image that exits a second or two after start never replaces an old instance or finishes the rollout; its restarts roll it back. No fact changes when the window ends, so the runner's periodic resync (30 s) gives the pass that counts it.
- Kinds (D14): a stateful service replaces its ordinals in place (no extra ordinal, like a StatefulSet) and a per-node service one node at a time (no room for a surge, like a DaemonSet). A rollback has no surge, so it always gets `max_unavailable` ≥ 1.
- In-place replacement of an ordinal (2e.1): the rollout's stop and the instance controller's re-creation of the same ID can both land before the agent's next cycle, so the agent may never see `stopped`. It does not need to: it ensures every running container runs its recorded image, and the rollout counts the ordinal only once the agent has started it on that image (testbed T1: a 1-instance stateful rollout reported `complete` within a second while the old container kept running).
- A rollback never rolls back again; without progress it becomes `stalled` and clears itself once it progresses or completes.
- `cca describe service` shows state, failures, reason and rollback reason; the status API carries `rollout_state`, `rollout_reason`, `rollout_rollback_reason`; `cca status` RUNTIME HEALTH and `test/e2e/health_check.sh` Check 6 list stalled and rolled-back services (D8).
- Behaviour: `openspec/specs/service-rollout`, `openspec/specs/instance-restart`. Functions and keys: CONTROLLER_DATA_FLOW_GRAPH.md § rollout, INSTANCE_LIFECYCLE_GRAPH.md.

---

## Flow 35: Rebalance Move (M267)

**Chain:** scheduler `rebalancePlacedInstances` → `placement/instance/{id}` = target → source agent
`cleanupUndesiredInstance` / `cleanupStoppedStaleInstance` → `teardownStaleInstance` (pending, not `stopped`) →
target agent `reconcileDesiredInstance` → `observed/instance/{id}/state` = running, `node` = target → readiness

```
scheduler (instance-count spread > rebalanceLoadImbalanceThreshold, opted-in services only):
  remaining capacity = after this cycle's placements and preemptions (victims freed, requesters
                       taken: the preemption reservations), never the stored placements alone
  movable = running, not placed or preempted in this cycle, not moved within
            rebalanceMoveCooldown (10 min, derived/scheduler/rebalanced/{id})
  target = least-loaded node, not the source, fewer instances of the service than the source,
           room for the service's CPU and memory requests (candidateFitsRequests, the placement
           check), no derived/node/{id}/pressure marker, and a strict count improvement
  → one group: PUT placement/instance/{id} = target, move placement/node/{source}/{id} →
    {target}/{id}, PUT derived/scheduler/rebalanced/{id} = now (RFC3339); same instance ID;
    the target's remaining capacity −= requests, the source's += requests
  no target → the instance stays where it is
  derived/scheduler/rebalanced/{id} of an instance that is gone → DELETE (within what the unplaced facts left of their 40-change budget)
source agent (container no longer in its desired set), first, before removing anything:
  read placement/instance/{id} (and controller_stopped when it names another node)
  read error → leave container, local state and store as they are (logged); the container is
               still stale next cycle, so the whole cleanup is retried
  then remove container, local IP, secret token, volumes, instance data, and:
  moved (placement names another node, no controller_stopped = true):
    keep pull-status and network/allocation/{id} (keyed by ID only: maybe the target's already)
    if observed/instance/{id}/node still names this node: one transaction comparing the
      revisions of node and state → state = pending, DELETE probe/readiness; else nothing
  otherwise (no placement, this node, controller stop) → observed/instance/{id}/state = stopped,
    DELETE pull-status and network/allocation/{id}; stopped only on the placement/instance/{id}
    revision read before the removal: moved during the stop → pending as above (3g R6-3)
target agent: starts the instance and publishes state and node in one transaction (so the
  source's transaction fails once the target published); readiness only once its probe passes
every agent's state publish also compares the revision of placement/node/{self}/{id} it scanned
  at the start of its cycle: the move deletes that key, so a source still in a long cycle (pull,
  init) that scanned before the move cannot publish running + node = source over the target;
  the IP is resolved first and the marker, service, ip and network/allocation/{id} go into that
  same guarded transaction (only the changed ones), so a move can never land between the
  state and the IP (3c.6); the publish right after this agent started the container (the
  target's start path, its intermediate starting publish too, and the running path's retry while
  that start publish has not committed, i.e. uncommittedStartFacts[id] exists, M278 R2.2): no resolved IP → DELETE ip, no
  network-provider IP → DELETE network/allocation/{id} in that transaction (a delete of a missing
  key is dropped), so the target never publishes running beside the source's IP; every other
  publish only puts a resolved IP and never deletes one (an adopted container's IP may only be
  unknown, M278 option A); accepted gap: a target agent that crashes between its start and its
  first publish adopts the container on the running path, so the source's IP can stay there
  until the container restarts; created-at stays a separate create-only write; the status reason,
  last exit and secret-wait status follow only a committed publish, and the probe pass's
  probe, health and progress writes carry the same placement guard, so an in-flight source
  probe never writes ready after a move (R3-S1, R3-S2)
  pull failure → image_pull_backoff, start failure → failed (failure controller replaces it),
  target agent dead → stays pending, placement on the dead node → node-failure marks it
```

- **What must hold:** a move keeps its instance ID and ends running on the target; the source agent never declares a moved instance `stopped`, because `stopped` is final for agents (Flow 34, M241 2i.1) and the instance controller would replace it.
- **What must NOT happen:** a move onto a node without room for the instance's requests or under memory pressure (M262 run 45211387656: whoami moved ctrl → worker-2 at 99–101 % memory allocation, the source wrote `stopped`, a replacement went back to ctrl, about ten times a minute). Two moves in one cycle never share the same room, nor a move and a placement or preemption of the same cycle (review B1). The source never deletes facts keyed by instance ID only after a move (review B2).
- **The gap (user decision on N1, 2026-11-23, design D4):** a move is stop-old-then-start-new for one instance ID, ordered by nothing: the source removes its container when it sees the new placement, the target starts it when it does. Until the target publishes `running` and its readiness passes, the instance is no backend: a multi-instance service serves from its other instances (one backend fewer, briefly); a single-instance service has a short outage. The two containers may also overlap for a moment. Zero-gap moves (start new, then stop old) are a later milestone.
- **Removal is never evidence that the new placement runs.** During the gap the instance is `pending` without readiness, not `running`; only the target's own publish brings it back. The source never overwrites a target publish (the transaction on `node`'s revision), and `pending` is not final, so the target always can publish.
- **No flapping:** a moved instance is not moved again within `rebalanceMoveCooldown` (10 min).
- **Rule: every per-instance observed write is guarded by placement (M267 3e, 3f, 3g).** Every agent write or delete under `observed/instance/{id}/` goes through `instanceFactWriter.writeGuarded` (`agent/placement_guard.go`: transactions of at most 100 changes, each comparing the revision of `placement/node/{self}/{id}` the agent's scan read, unchanged values dropped; reports whether every chunk committed) or the guarded publish transaction (state, node, IP, allocation, host ports, plus that publish's status reason, start facts, last exit, exit reason, pull and secret-wait status; start facts a store error kept out are carried by the next running publish, and dropped once the instance is no longer placed on this node). Host ports commit with the state. When some do not fit under the 100-change limit, the agent first publishes `starting` with `node` = itself, its marker, service, `ip` and `network/allocation/{id}`, and readiness deleted, through the guarded publish (state revision, placement guard, never over `stopped`), then writes the overflow in guarded chunks, then does the final publish, which leaves out the facts `starting` already committed (no unchanged puts, 3j S1); if either step fails, nothing more is written this cycle (3g R6-1, 3h R7-1, 3i R8-1, user decisions 2026-11-24). State, node and IP never split: the publish right after this agent started the container (and its running-path retry while that publish has not committed) deletes `ip` when it resolved no IP, and `network/allocation/{id}` when it has no network-provider IP, in the same transaction, so a moved instance never keeps the source's IP next to the target's state; other publishes never delete an IP they do not know (M278, option A; `TestAdoptedInstanceWithUnknownIPKeepsPublishedIP`; gap: a target agent crash between start and first publish, see Flow 35). So `running` on node N always comes with N's host ports: no overflow port ever sits next to another node's `running`. Telemetry reads the placement first (`currentPlacement`). Exceptions, each with its own guard: the `stopped` write (`publishRemovedInstanceState`, on the `placement/instance/{id}` revision the move check read; when the placement changed during the stop and the instance moved, the source marks it `pending` instead, 3g R6-3), the source's `pending` after a move (`markMovedInstancePending`, on observed node and state revisions), and cleanup of an instance that left the desired set (`deleteUnlessPlacedElsewhere`: only while `placement/instance/{id}` does not name another node); instance GC deletes `network/allocation/{id}` with the instance tree. Two tests enforce the rule. `TestAgentInstanceWritesAreGuarded` checks a closed world in `agent/*.go`: every store Transaction is in an allow-listed function, keyed by receiver type and name, with its number of Transaction calls; every Put/Delete/PutWithLease key is a direct `types.Key*` call that is not a per-instance key (`KeyObservedInstance*`, `KeyNetworkAllocation`); `types` is resolved through the file's imports (a dot import or a declaration shadowing its name fails); no store method is used as a value and no other `types` writer is called. It cannot see writes through other packages or reflection, nor what the ops of an allow-listed Transaction write. The audit (`auditedInstanceStore`, `agent/instance_write_audit_test.go`, 3g.0) covers that: in the move-gap and write-guard tests every committed write of an `observed/instance/{id}`, its telemetry or `network/allocation/{id}` key must compare `placement/node/{self}/{id}` or match one of the exceptions above, and `TestPublishRuleHoldsWhenAnyWriteFails` runs the start path, the running path, a move target and a move target whose IP allocation fails (M278) (2 and 130 ports) once per store write with that write failed, once per write with its compare lost, and once per state read with that read failed, and checks that `running` on node N has N's host ports (this node: the runtime's mapping; another node: unchanged) and, on this node, only this node's resolved IP in `ip` and `network/allocation/{id}` (absent when none; checked again after the next cycle's running publish, M278 R2.1), and that a final publish that did not commit changed nothing beyond what the intermediate `starting` publish (identified as the transaction followed by the overflow write, every change checked against the values it must have) and the overflow after it committed, after which the instance is `starting` on this node with this node's IP and allocation (both absent when it resolved none) and no readiness, and the start facts are kept (3i). Known limits of the sweep (3h R7-3): one fault per run; no commit-then-error (a write that commits but reports an error); the stop, crash-loop and pull paths are not swept; every committed write is also checked for puts of values already stored, state and node included (M266 D1: no exception since the publish writes only what changed); only some agent tests use the audit (R7-2, follow-up).
- The source decides before it removes anything: a placement read error leaves the container in place, so the next cycle retries the whole cleanup instead of guessing. Removing first and then skipping the write would leave a really undesired instance `running` with no container and nothing to retry it.
- Behaviour: `openspec/specs/instance-rebalancing`. Functions and keys: SCHEDULING_GRAPH.md §4, INSTANCE_LIFECYCLE_GRAPH.md § agent cleanup.

## Flow 36: Cluster PKI (M280)

**Chain:** `cca init` → three CAs and six leaf certificates → setup.sh installs them and configures etcd and the
units → `cca server` (gate issuer, enrollment etcd CA, single-CA warning) → `cca join` (node identity and its own etcd
client certificate) → RouteTLSController (gate certificates, ServerAuth only)

```
cca init (new cluster; HA secondary: all six --ca/--etcd-access-ca/--gate-https-ca flags or none)
  → cluster-identity-ca, etcd-access-ca, gate-https-ca (each with key, 0600)
  → api-server-identity-certificate (ccattler-server, server+client), node-identity-for-api (node, client)
  → etcd-serving-certificate, etcd-peer-certificate (server+client: etcd dials itself and its HA peers)
  → cca-server-etcd-client-certificate, node-etcd-client-certificate (client)
setup.sh → /etc/ccattler/pki; etcd trusts etcd-access-ca only; each unit uses its own process's files
cca server: --gate-ca-cert/--gate-ca-key → gate issuer (else the cluster CA, old clusters)
            --etcd-access-ca-key → enrollment signs node etcd client CSRs
            etcd CA = cluster CA, or no gate CA → WARN at every start (keeps running)
cca join → two keys, two CSRs → POST /api/enroll
  → node identity (cluster identity CA) + etcd-client-node-<node> (etcd access CA), or only the identity (old server)
RouteTLSController → gate certificate ServerAuth only; re-issue when it carries ClientAuth or another CA signed it
```

- **What enforces the boundary:** ExtKeyUsage and which CA each listener trusts (PKI_GRAPH §2), plus the CommonName
  checks (reserved `ccattler-server` at enrollment). The OU and the description lines never authorize.
- **Old clusters, up to 90 days:** gate certificates issued before the upgrade keep ClientAuth until they expire
  (re-issue replaces the stored copy, revokes nothing); the remedy is re-initializing with `cca init`.
- **Old clusters** keep their files; the CLI, the agent and `cca join` try the M280 names first, then `ca.pem` and
  `node.pem`. Only the gate fix applies to them.
- **Residual trust until M181:** every accepted etcd client certificate has full etcd access; a compromised node keeps
  store access through its own etcd client certificate.
- Behaviour: `openspec/specs/cluster-pki`, `host-setup`. Files, usages, trust and one-liners:
  [graphs/PKI_GRAPH.md](graphs/PKI_GRAPH.md).

## Flow 37: Token Signing Key (M283)

**Chain:** keyring ready (Flow 29, root check) → `LoadOrCreateTokenSigningIdentity` → `TokenSigningIdentity` →
issuers (sign with the active key) and the internal authenticator (verify by `kid`) → `/oidc/jwks` and discovery.
Keyring operations (Flow 30) carry the sealed key.

```
cca server (API replicas; after startSecretEnvelopeCodec, before the controllers and the API)
  Scan keyring/token-signing/ ONCE (one consistent read, never Get-then-Scan: the M284 race)
  ├── initialized present → open active + every key/{kid} (OpenEnvelopeForKey, AAD = store key; P-256; kid matches)
  │     explicit --token-issuer-url ≠ stored issuer_url → exit naming both
  │     active, its key, or any envelope missing/corrupt/unopenable → exit naming the key (never a new identity)
  ├── no marker, but active or key/* present → exit: lost marker, restore keyring/ from an etcd backup
  └── empty → generate P-256, seal for key/{kid} (always v2 under the active KEK, never the legacy key, also
        while keyring/legacy is present), ONE txn (initialized, active, key/{kid}; each compared absent)
        won or lost → re-read once (lost: the winner's key is loaded, the local key is discarded)
        still no marker after the re-read → exit
TokenSigningIdentity → BuildWorkloadTokenIssuer (JWKS = every key, kid order; discovery = stored issuer)
                     → BuildUserTokenIssuer (POST /api/user/token; TTL ≤ --max-user-token-ttl, default 24h)
                     → BuildInternalTokenAuthenticator (iss = stored issuer, aud ccattler, key by kid, M216 user revision)
KEK rotation   → PlanKEKRewrapBatch re-wraps key/{kid} and counts it before KEK retirement (write domain: key/ only)
Legacy migration → a v1 key/{kid} (only from a pre-rework M283 build) → v2; retirement's full scan counts it
Root key rotation → nothing: it re-wraps the KEKs only
```

- **Upgrade:** the first start of the M283 release finds no marker and creates the identity; tokens from earlier
  releases (per-process keys) stop working once. In a rolling HA upgrade an old replica keeps its own key and per-host
  issuer until it is upgraded (start-new-then-stop-old).
- **No watch yet:** keys do not change after bootstrap until the rotation milestone; a KEK re-wrap changes only the
  envelope, never the key held in memory.
- **Confinement:** the private key exists in memory in `cca server` and as a keyring envelope under `keyring/`, which
  no API serves; the JWKS carries public keys only.
- Behaviour: `openspec/specs/api-token-signing`. Calls and keys: [graphs/AUTHN_GRAPH.md](graphs/AUTHN_GRAPH.md)
  "Token Signing Identity", [graphs/SECRETS_GRAPH.md](graphs/SECRETS_GRAPH.md) "Secret keyring and envelope codec".

## Flow 38: A reconcile reads one snapshot (M265)

**Chain:** trigger (watch event, 30 s resync, or the initial cycle) → `executeReconciliationCycle` →
`attemptSingleReconciliation` → `scanFactsForController` → one `StateStore.ScanPrefixesAtOneRevision` over the
controller's `Watch()` → `store.SortFacts` → `computeReconciliationChanges` (`Reconcile` / `ReconcileDelta`) →
`enforceWriteDomain`, `validateAndCapChanges` → `buildReconciliationTransaction` (guards) → `Transaction` (commit)

```
scanFactsForController(ctx, controller)
  → ScanPrefixesAtOneRevision(ctx, controller.Watch())
      more than MaxPrefixesPerSnapshotRead (128 = TransactionOperationLimit) → error, nothing read
      etcd:   one read-only Txn, one OpGet(prefix, WithPrefix, sorted by key) per prefix;
              revision = the Txn header's revision (never a range's)
      memory: every prefix and the revision under one dataMutex read lock; copies after it
      AuthorizedStore: every prefix checked for read first; one denied → whole read refused, denial audited
      any error (unavailable, cancelled, response over the receive limit) → no facts, no per-prefix fall-back
  read error → the attempt returns it before Reconcile; nothing commits; the controller's back-off applies
  facts → sorted → Reconcile → guards (each changed key's revision, input keys in the write domain) → commit
```

- **What must hold:** every fact a reconcile sees comes from one store revision, so a change committed in one
  transaction is seen whole or not at all (C1 of
  [plans/reconciliation-consistency-contract.md](plans/reconciliation-consistency-contract.md)). A failed read
  commits nothing. The read is never split into per-prefix reads, because a split read is the bug.
- **What must NOT happen:** the M262 case, where the scheduler read `observed/instance/` before instance GC's
  one-transaction deletion and `derived/instance/` after it, then wrote unplaced facts for a removed instance.
- **Not yet guaranteed (the rest of the contract):** C2, a commit that fails when a read-only input changed after
  the read (M269); C3, absence guards (M180); C4, no unchanged writes (M266, M298); C5, budgets (M269); C6, leader
  fencing (M180); C7, fair retries (M269); C8, convergence after compaction or watch loss (store contract suite on real etcd, M304; how a consumer learns of lost events: [Flow 39](#flow-39-a-watch-consumer-learns-of-lost-events-m305)).
- Behaviour: `openspec/specs/reconciliation-consistency`. Calls: [graphs/CONTROLLER_DATA_FLOW_GRAPH.md](graphs/CONTROLLER_DATA_FLOW_GRAPH.md) §1.

## Flow 39: A watch consumer learns of lost events (M305)

**Chain:** write → watch delivery (memory: the writer's goroutine under `eventMutex`; etcd: the watch's forwarder
goroutine) → `deliverWatchEvent` (store/watch_delivery.go) → the consumer's channel → the consumer's reaction by kind.

```
write → delivery (memory: writer goroutine under eventMutex; etcd: forwarder goroutine)
  channel has room, nothing owed → event
  channel full → drop, marker owed; later events dropped while owed
  marker owed + room → marker (memory: next event or retry loop ≤ 100 ms; etcd: next response or select send)
consumer: EventOverflow → trigger-only (runner, agent, keyring codec, gate key syncer): discard event-built
          buffers, full cycle from a fresh read, keep reading (D5); incremental (projector): rescan and rewatch;
          team watch: close frame "events may have been missed; reconnect"

API streams (M310):
multiplexer fan-out: subscriber full → subscriber ended (no later event) → its goroutine: held events, then one
                     EventOverflow (blocking send, request context) → handler
                     store EventOverflow / EventCompacted / closed channel → shared watcher retired, every
                     subscriber ended the same way; next Subscribe opens a fresh store watch
handler (cluster watch, team watch, events, audit): one SSE loop (streamWatchEventsAsSSE); marker or closed channel
         → close frame "events may have been missed; reconnect" → CLI prints the reason, exits 1
CLI: a stream that ends remotely without a close frame → "stream ended unexpectedly without a close frame;
     reconnect", exit 1 (M310 D4)
```

- **What must hold:** a consumer never reads a change committed after a dropped one without first reading
  `EventOverflow`, and it reads that marker without a further write: one marker per gap, after the events its channel
  held. Both stores' watch channels hold `WatchChannelCapacity` (256, twice `TransactionOperationLimit`), so one
  transaction at the limit reaches a caught-up watcher whole.
- **What must NOT happen:** a team stream that stays open and silently stale after a drop (the M298 "known limit"),
  or a trigger-only consumer whose marker cycle reuses a cache or a snapshot taken before the missed commit.
- **API streams (M310):** `/api/watch` (cluster and team scope), `/api/events/stream` and `/api/audit?follow` end
  with the close frame on a marker or when their watch closes while the request is open, after the events held and
  before any later one. A multiplexer subscriber that falls behind gets one `EventOverflow` and nothing more; other
  subscribers of the prefix are not affected. A shared store watch with a gap is retired, never reused.
- Behaviour: `openspec/specs/fact-store-contract`, `openspec/specs/fact-store-watches`, `api-watch-streams` (M310).
  Calls: [graphs/CALL_GRAPH.md](graphs/CALL_GRAPH.md) "Memory Store Transactions and Watch Replay", "etcd Store
  Watch Forwarder", "API Watch Multiplexer" and "Watch consumers"; [graphs/AUTHZ_GRAPH.md](graphs/AUTHZ_GRAPH.md)
  `streamWatchEventsAsSSE`.

## Flow 40: An instance with volumes starts only with them mounted (M316)

**Chain:** `executeReconciliationCycle` → `reconcileInstanceWithoutRunningContainer` → `reconcileDesiredInstance` →
`checkVolumeStartGate` → `ensureVolumesReadyForStart` → `resolveVolumeMountsForSpec` → `startInstanceAndPublishState`
(the only `runtime.Start`).

```
reconcileDesiredInstance (after the config hash, before secrets, pull and init steps)
  declarations = Scan desired/service/{svc}/volume/       (read once, handed to attach and mount resolution)
    read error                          → refuse "waiting for volumes: cannot read the service's volume declarations: ..."
    volumes declared, no storage backend → refuse "waiting for storage: this node's agent has no storage backend
                                                   (start cca agent with --storage-backend and --storage-dir)"
  attach (Flow 14; an exclusive volume recorded attached to this node WITHOUT a mount_path is attached again and
         its path saved, M316 2.5; a failed save of the attachment is returned, the start waits and retries next cycle)
  exclusive volume (M358, approved, not yet built): another container that has not exited mounts it, or the mounts
         cannot be read → wait with a reason, before the record is claimed (Flow 41)
  attach (Flow 14) → resolve each host path (attachment fact, else mount_path)
    no path recorded / read error       → refuse "waiting for volumes: no host path recorded for volume X on this node"
                                                  / "waiting for volumes: cannot read the host path of volume X: ..."
  refuse = state stays as it was (pending; crash-loop-backoff for a restart; pulling when this cycle pulled),
           except a recorded running or starting, which becomes pending in the same transaction (state-revision CAS,
           never over a concurrent stopped; the refusal runs only without a running container, and the endpoint
           controller routes only to running). status_reason written
           (an identical value is dropped, so no churn), one Warn when the reason differs from the last one logged,
           return false: no start, no restart counted (Flow 33)
running branch, no backend: one Warn per running instance whose service declares volumes, nothing stopped
```

- **What must hold:** the runtime is asked to start an instance with volumes only with a backend, with the declarations
  read, and with every declared volume mapped to a host path. A failed read is never "no volumes". A refusal is retried
  every cycle and never `failed` (the instance controller would replace it) or `stopped`.
- **What must NOT happen:** a container started with some or none of its declared volumes; a refused restart counted as
  a restart; a reason or warning repeated every cycle.
- **Interrupted attach (M316 2.5, M320):** the attach saves the record in one transaction
  ([Flow 26](#flow-26-node-local-volume-home-node)), so it is whole or absent. A record left by an older agent is
  repaired: "attached here, no host path" (M316) and "attached, no node" (M320) are attached again under the
  record-wide compare and the placement guard.
- **Recovery:** an agent restarted with `--storage-backend` and `--storage-dir` passes the gate; the reason is
  `waiting for volumes: <cause>` only while the start waits, and "starting" once the volumes are ready (straight
  away when they are ready on the first cycle). Instances without volumes start as before; a failed declaration read
  delays them too, because they cannot be told apart from instances with volumes.
- **Running instances** are not stopped. The agent logs one warning each (once per agent process); their next start is
  refused. The agent prints one startup line when it has no backend.
- **Teardown order (M326):** the stale instance's volumes are read from the volume records and released before
  the container is touched, and the release finishes only after the container is gone
  ([Flow 41](#flow-41-exclusive-volume-ownership-on-one-node-m326)); a failed read stops the teardown.
- Links: shared attach [Flow 14](#flow-14-shared-volume-attach-readwritemany), home node
  [Flow 26](#flow-26-node-local-volume-home-node), restart counting
  [Flow 33](#flow-33-in-place-restart-with-back-off-m233). Behaviour: `openspec/specs/persistent-volumes` (M316).
  Calls: [graphs/INSTANCE_LIFECYCLE_GRAPH.md](graphs/INSTANCE_LIFECYCLE_GRAPH.md) "reconcileDesiredInstance".

## Flow 41: Exclusive volume ownership (M326, M358)

**Invariant (M358):** at most one running container has an exclusive volume mounted, regardless of instance name,
incarnation, node failure or replacement path. **Implemented, review pending.** The administrator's confirmation of
a lost node is M356 and does not exist yet: until then an unreachable node keeps its exclusive volumes.

**Chain:** `executeReconciliationCycle` → start path (check, then `ensureVolumeAttached`), running branch
(`repairRunningInstanceVolumeFacts`), stale teardown (`teardownStaleInstance`), sweep at the end of the cycle.

```
Exclusive volume V, record observed/volume/{V}/*, agent of node N (one goroutine).
The record is the lock between nodes. The runtime's mounts are the lock between containers (D1).
States: available (no owner; node, mount_path, home_node kept after a release) · attached (node N,
instance I) · detaching (node N, instance I, being released) · migrating (storage controller).

Start of instance I on N, after the image is fetched and before any init step (D2; asked again before the claim):
  ask the runtime for every container's mounted host paths (never records or names)
    query fails                                   → wait ("cannot read the mounts")
    another container, not exited, mounts V       → wait (names V and that container)
      (paused, created, unknown: not exited; other service, no store facts: the same; no time limit)
    I's own container, not exited:
      running                                     → ready (the start does nothing)
      waits to be started or paused (M374)        → the runtime removes it only with proof that it never ran;
                                                    else wait, V stays I's, no exit counted. No start ends it;
                                                    nerdctl: paused only, its "created" is stopped as exited
      state unknown                               → wait
      else (exited)                               → stopped, confirmed, then the start
  conflict recorded for V on N                    → wait
  several instances placed here want V, record attached/detaching names none → none starts (D7)
  record names one of them                        → only that one may start
  read the record at one revision → M320 data-node wait
  attached N + path, instance I            → ready
  attached N + path, other or none         → claim (only now, the volume being free)
  detaching N                              → claim
  attached/detaching on node M             → wait (names M)
  attached no node / no path, available, migrating → attach
  any other state                          → wait (names the state)
  claim/attach: node-local with a data node → no CreateVolume, directory must exist,
                provider path = recorded path; AttachVolume → TXN(record + placement guard)

Replacement on the same node (new ID, rollout, rollback, failure): image for B → stop A → the
runtime confirms A gone → B claims → B starts. Same ID: stop, confirm, start in a later cycle.

Stop of a container with an exclusive volume (D3, D5; it runs beside the agent's loop, Flow 50):
  image's stop signal (SIGTERM if none or not a signal 1 to 64) → termination_grace_period (30 s if unset) → SIGKILL
  a graceful attempt that fails for any cause → SIGKILL in the same attempt. The first attempt that reached the container
  sets a deadline (its start + grace period); a retry gets the time left, none once it has passed. A lookup that fails or
  is not answered is no attempt: it neither sets nor moves the deadline, and without one the whole period is given
  a negative or unreadable stored period counts as unset, one above 24 h is cut to 24 h (warned once); the compiler
  refuses all three; runtimes bound a period to 0..24 h, nerdctl rounds up to whole seconds
  success only when the runtime confirms container and process gone; anything else is a failed
  stop: tracking kept, record stays with the old instance, retried after 5 to 30 s, reason on B
  a waiting instance recorded running or starting becomes pending in the same write: no endpoint, no name; this also
  holds for one waiting for the removal of its own old container (config change, another image, resize, retries)
  the agent looks at the runtime again after a stop that reported success
  while it is under way the record stays, no claim and no second stop (Flow 50)
  agent shutdown: the same, all containers in parallel, within the service manager's 90 s limit
    (a longer period is cut to 60 s and logged; containers without an exclusive volume are killed at once);
    heartbeats go on from the loop's end until the whole shutdown has ended; the volume records are read once and decide
    grace periods only. Order (M379, `StopAllWorkloads`, one limit of 80 s from the loop's end):
      1 container list, mount report and stop plan are read, at the same time as 2 and 3
      2 withdrawal, at most 5 s with its writes: every placed instance recorded running or starting becomes pending
        "node agent stopping or restarting" (compare-and-swap, never `stopped`), 50 at a time, those with an
        endpoint first; if one of them had an endpoint, beside those writes
        wait until the store has none, then 4 s for the other nodes' rules (an overloaded eBPF node needed 3.6 s;
        iptables with many services may need longer, M380); a limit that ends during those 4 s is logged
      3 the node's network rules and tunnel are removed, waited for at most 5 s, then beside the stops
      4 no container stop begins before 2 has ended
      5 after every stop has returned, the egress rule (M376, section 7) is removed when the runtime lists no
        container; with one left, or a list that fails, the rule stays

Beginning of an agent's cycle, after the container list and before any start (M379):
  placed, recorded running or starting, not in the list              → pending "no container found" (first
    cycle: "no container found after agent start", and there also an ended container that no crash-loop wait owns)
  running, state unknown, leftover or unended (M374); incarnation unreadable; runtime does not answer → unchanged
  state as the placement scan read it (no further read for any other); unread counts as running or starting
  evicted                                                           → unchanged here, Flow 47 ends it
  first pass: the records that failed, and only those, are tried again every 500 ms for at most 5 s (hanging store
    calls included) before any start; a placement gone meanwhile is no failure; then one warning with the count
  a failed pass (an unreadable incarnation too) is repeated as a first one; the reason goes back to "running" once the container runs
  a container without a task ("not found") has no process and blocks no start (e.g. after a reboot); it still has
    the volume mounted, so it blocks release and detach until it is gone

Containers of the nerdctl runtime (M358):
  version: nerdctl 2.4.0 or newer, asked (`nerdctl --version`) when the runtime is selected (`cca agent`,
    `cca run-container`), before anything else; older or unreadable: exit 1 naming the found and needed version
  owner ID: observed/node/N/container_owner, created once; label on every container; a lock file held for the process
    keeps a second process with the same ID out (cca agent exits). Unreadable or malformed: no cycle, retried
  lock directory: /run/ccattler for root, else .ccattler/locks in the password database's home of the user (never from
    the environment); a symlink, another user's or a directory writable by others is refused
  the runtime acts only on container IDs from its own `nerdctl run` (stdout or --cidfile) or from recovery, never a name
  recovery (List, Start, untracked look-up): owner label, instance ID, ID and the name built from service and instance
    must all agree; two claimants: neither. Anything else is never adopted, stopped or removed (logged as not this
    agent's, no removal command)
  an own-labelled container that cannot be inspected, or several claimants: List reports the instance (its label in the
    list, used for nothing else) as state unknown (also containerd with an unreadable task): the status reason says
    "its container cannot be read: <cause>", written once, state and endpoint kept (no state yet: pending), back to
    "running" once it is read and runs; nothing is started, set up, stopped, recorded or replaced for it,
    and it goes on by itself once the container is readable
  a start over an earlier container (both runtimes), StartError.PreviousContainer:
    not looked up → pending with the reason, no removal owed, no start recorded
    not removed → pending without endpoint, unconfirmed removal, retried, no start recorded
    A name taken by a container that is not ours: failed
  container list: ID, JSON name and JSON instance label per line (a line break stays escaped); an unreadable line
    fails it

The whole containerd (both container runtimes, M358): the mount report lists the namespaces, then the containers of
  each (nerdctl: `namespace ls -q`, `--namespace NS`; a name containerd would refuse fails it). Only reading names a
  namespace; every action stays in the runtime's own. A failed namespace list, a failed list of one namespace, or an
  empty namespace list while the own one holds containers: no report, every exclusive volume waits. One unreadable
  container: reported as unreadable. A container outside the own namespace is never an instance's own; an ID that two
  namespaces hold makes neither one. Containers outside this containerd and host processes are not seen.
  Same directory, other path: paths overlap by text, or by (device, inode) of one in the other's resolved chain,
  looked up only for exclusive volumes, within 2 s, one outstanding lookup per path; a hanging or failing path makes
  its container unreadable (the volume's own directory: the volume waits); "no such path" compares as text.

A failed query waits (M358): a Status or look-up that fails, or a state unknown, never leads to a stop, removal or
  replacement; reclaiming a volume record waits, and a serving instance keeps its recorded state. A process status
  the runtime reports as unknown is state unknown, not an exit (both runtimes; a start over it removes nothing).
  nerdctl: a container that does not run is so only with status exited, restarting, created, paused or pausing; an
  empty status (containerd 2.3+ answering DeadlineExceeded) is asked once more with `ps`: "Created" (no task) is
  created, anything else unknown. An unknown observation keeps the recorded state, IP and endpoint (never published:
  "starting" until the first known answer).
  nerdctl matches an ID as a prefix: inspect answers are picked by exact ID; stop, rm and exec follow a check that
  exactly that ID exists.
  A container without a process with a mounted path that does not answer keeps release, detach and hand-over waiting,
  not a start; unreadable metadata keeps both.

Exit reason (M358): an exited container in its back-off wait that is readable again shows "<exit>; restarting in <left>"
  again; being unreadable counts as no exit and neither starts nor ends a back-off.

Whose container is it (both runtimes, M358): the mount report names an instance only for a container the runtime
  established as its main container. nerdctl: the full ID of its own start or verified recovery. containerd: instance
  label, service label and the containerd ID that belongs to both (`{service}-{instance}`, `cca-{instance}` without a
  service; unique in the namespace); Status, List and Stop see only such a container. Every other container is a
  foreign user, `container/NAMESPACE/NAME` (`container/NAME` for a runtime without namespaces; a container without a
  name shows its ID), also with a copied label or an equal name; users are counted per container.
  Process and simulator runtimes: own by construction.
  mount report: all containers by ID, mounts from the specification (inspect --mode native); one that cannot be inspected
    may mount every path: blocks start, hand-over, release and detach of exclusive volumes, is no user in a conflict
    and ends none. List reports a tracked one as state unknown. A container with an undecodable specification fails every
    list of its namespace that includes it: the mount report then fails as a whole (exclusive volumes wait), while every question about one
    container (exists, still there, name taken) is filtered by ID or name. Warned once per
    container until it is read again

Existing overlap, two containers already on V (D7):
  stop neither · start none further · observed/node/N/volume_conflict/{V} names them
  shown by cca get volumes and on both instances; survives restarts and failed reads
  deleted only when the runtime confirms at most one container; an ended one waits

Running instance R on N (once per agent process):
  record on N, path = provider path, and available | detaching | attached naming none or an
  instance not placed on N → claim

Teardown of stale instance X on N:
  1 moved check
  2 read observed/volume/ at one revision (error → stop, retry next cycle)
    per exclusive V on N naming X, attached|detaching, in name order:
      who follows (M358; a consumer is placed on N, has a container and declares V; never chosen among several):
        one other container has V mounted and is a consumer T, or no container has it and one consumer T
          → TXN(record + placement/node/N/T + desired/service/{svc}/volume/V): attached, T
          (from detaching: provider AttachVolume first; a refused hand-over undoes only an attach it made itself,
          an IsAttached error counts as held)
        several containers, or several consumers with none mounted → no hand-over, no release, no detach:
          volume_conflict/V with unknown_owner (never dropped), pending
        one other container that cannot be named while another consumer exists → kept, pending
      no consumer, attached   → TXN(record): detaching
      no consumer, detaching  → nothing
      refused or error        → stop the teardown, container kept; next cycle decides again
  3 remove the container (confirmed, or reports its error)
  4 per released V: container gone? → reread (detaching, N, X)? → read the mounts anew: any container mounts V, or
      the report is unreadable → stays detaching, pending (M358; the same before every provider detach, the
      shared one and the undo of a refused attach included) → provider DetachVolume
      → TXN(record): available, DEL instance; any failure, a refused finalize included → stays detaching, pending
        (dated by the cycle, not repeated in it); the sweep rereads the whole record and builds a new TXN, or ends the
        release with no provider call and no write when the record names another owner or state
    shared: DEL attachment/N/X; provider detach when N has none left
  5 rest of the teardown

Sweep (first cycle of a process; every cycle while pending), per record on N naming Y that is detaching, or
attached with Y not placed on N and (kept by this process, or a network volume):
  Y has a container → skip · consumer T → hand-over · else → step 4
  attachment/N/Y, Y neither placed on N nor with a container → delete (+ provider detach if none left)

Interrupted start (M374 D4): a container without a task, a marked one, or a runc state that containerd does not
know counts as using its volumes while a process or state is left, or an exclusive volume is mounted in another
mount namespace, or one of these cannot be read. A stop succeeds only after all are gone (Flow 45).

Between nodes (D8): a node that is only unreachable keeps its exclusive volumes, whatever the
provider. The storage controller writes migrating only when StorageController.isLossConfirmed says so;
only the storage demo, which stops the node itself, sets a confirmation. M356 adds the stored one, in a
write that fails when the node has reported again.

Rollout (D4): a service mounting a volume not recorded as shared gets no extra instance and one stop at a
time (RolloutPacing.ReplacedInPlace); explicit max_unavailable 0 keeps it from moving, with that reason.
```

- **Invariants:**
  - At most one running container per exclusive volume. A conflict is found, never created (D7, D10).
  - Only N's agent moves a record on N between `attached`, `detaching` and `available`, and every such write
    compares the record it read.
  - A record goes from `detaching` to `available` only after its instance's container is gone and the provider
    detach succeeded.
  - No other node attaches a record that is `attached` or `detaching` on N. Agents of the previous release wait on
    `detaching` too.
  - No step creates the directory of a node-local volume whose record names a data node.
  - No recovery path (replacement, ordinal takeover, confirmed loss) starts a container without the check (D9).
- **Exclusive means one running container** (before M358: one node). Shared only where the storage backend states
  concurrent use; no statement means exclusive.
- **Crash recovery:** the next agent reads the mounts before it starts anything. A `detaching` record left by a
  crash blocks other nodes; the first cycle of the restarted agent repeats the provider detach (every provider
  returns nil for a volume it does not hold) and finalizes.
- Behaviour: `openspec/specs/volume-attachment`, `openspec/specs/persistent-volumes`,
  `openspec/specs/instance-stop`. Calls:
  [graphs/CALL_GRAPH.md](graphs/CALL_GRAPH.md) "teardownStaleInstance".

## Flow 42: Initial placement hold and its deadline (M330)

**Chain:** `Runner.runReconcileSelectLoop` → `Scheduler.Reconcile` → `decideInitialPlacementHold` →
`emitUnplacedDemandFacts` / `classifyUnplacedReason`; then `deadlineWakeTimer.rearmControllerDeadline` →
`Scheduler.NextReconcileDeadline`.

```
Cluster with no placements, grace period G (10 s), scheduler S, runner loop of S (its own timer).

apply → placeable pending instances, no placements, no started_at
  cycle 1 (watch):  S reads no started_at → PUT derived/scheduler/initial_placement_grace/started_at = now (ms)
                    no placement; unplaced reason = initial_placement_grace_period for every held instance
                    (invalid_resource_request keeps precedence; alive nodes or none)
                    NextReconcileDeadline = now + G
  after the cycle:  the runner re-arms S's timer for max(deadline − now, 50 ms); one timer, at most one wake
  other cycles before the deadline (S's own put, agents, any watched change): hold continues, no change,
                    the same deadline is reported again, the one timer is re-armed, no extra wake

deadline, nothing changed in the store:
  timer fires → full cycle of S only (the other controllers do not run)
  started_at + G <= now → not holding, started_at stays:
      nodes alive → place, the unplaced facts of placed instances go (cleanup)
      no node     → reason no_nodes (cluster scaling counts it now); the hold does not start again
                    because started_at exists; a node that arrives is used at once
  NextReconcileDeadline = none

first placement exists, or no placeable instance waits (also: the waiting instances were deleted)
  → DELETE started_at; a later first instance starts a new hold

server restart, leader change: the new S reads started_at and holds until start + G;
  its runner learns the deadline from the first cycle's report (timers are never persisted)
```

- **Invariants:**
  - A hold ends at its deadline on an unchanged store: the deadline is in the scheduler's report, not in a timer
    or in memory. A deadline that passes while a cycle runs is reported again by that cycle (it still held when it
    read the clock) and the runner arms the minimum delay, so it is never lost.
  - Each controller has its own deadline and timer; one controller's report never changes another's.
  - `started_at` is written only by the scheduler, first in its bookkeeping budget, in the runner's transaction.
  - Only placeable instances (valid, readable resource request) start or keep a hold.
  - Cluster scaling counts only `insufficient_capacity` and `no_nodes`; a held instance asks for no node.
- **Clock skew:** a start in the future is rewritten as now (one more hold of at most G); a leader clock ahead
  shortens the remaining hold. The hold is an optimisation, not a safety property.
- Behaviour: `initial-placement` and `controller-runner` (change `placement-grace-deadline`, M330; synced to `openspec/specs/` when archived). Calls:
  [graphs/SCHEDULING_GRAPH.md](graphs/SCHEDULING_GRAPH.md) and
  [graphs/CONTROLLER_DATA_FLOW_GRAPH.md](graphs/CONTROLLER_DATA_FLOW_GRAPH.md) §1.

## Flow 43: A re-created instance ID gets a new container (M339)

**Problem**: A stateful instance keeps its ID. `cca restart` writes `stopped`, the instance controller re-creates the same ID as `pending` at once, and the agent, which looks once a second, usually never sees `stopped`. It adopted the old container and reported it `running`.

**Invariant**: A re-created ID always gets a new container, and nothing observed on the old one is written for it. The store refuses such a write; a check in the agent alone is not enough.

```
instance controller: re-creates a stopped or failed ID that has facts
    creation group (one transaction, every key compared with the scanned revision):
      PUT derived/instance/{id}/incarnation = scanned number + 1     (absent counts as 0)
      new ID → no number is written
    two evaluations of the same facts write the same number, and only one commits

agent reconcile cycle, per placement on this node:
    read derived/instance/{id}/incarnation (number, revision) BEFORE the state and the runtime list
    read error → the instance is left alone this cycle (no stop, no start, no write)

    started = the number this process started it on, else observed/instance/{id}/incarnation
    container running:
      recorded n > 0 and started < n (or none), or another image than recorded
          → pre_stop hook, stop with the grace period, forget the crash back-off
          → next cycle starts it (not counted as a restart); a failed stop is retried every cycle
          → the stop may outlast many cycles: what follows it is decided from fresh reads (Flow 50)
    container missing or exited:
      earlier incarnation or another image → start at once, not counted as a restart
    every start (also a failed one)
          → PUT observed/instance/{id}/incarnation = n, in the start's transaction

every write of an instance fact compares, in the same transaction:
    placement/node/{self}/{id}            revision read by the cycle (M267)
    derived/instance/{id}/incarnation     revision read by the cycle (0: must still not exist)

probes and telemetry (their own loops): skip a container whose observed incarnation is not the
recorded one, so a result of the old container is not written while it waits to be replaced
```

- Start facts kept for a later write are dropped when the incarnation changed.
- Recorded lower than started (store restored, ID collected and created again): the agent adopts the recorded number, keeps the container and writes the observed copy to match; the next re-creation replaces it.
- Only the instance controller writes the number: an agent restart, a controller restart, a leader change, an upgrade and an in-place restart after a crash never change it.
- Instances without a number keep running across an upgrade; their first restart writes 1 and replaces the container once.
- Both keys are deleted with the instance's other facts.

## Flow 44: A new service starts only when completely stored (M313)

**Problem**: An apply stored its facts one at a time, the instance count before the `stateful` flag. A controller that ran in between saw "one instance wanted" and nothing about `stateful`, and created an instance with a random ID, which it kept.

**Invariant**: At every store revision, a service that is declared and wants instances has all its other facts. No writer of an instance count shows the count without the kind.

```
apply (API server, tenant policy gate, local mode): lang.WriteCompiledFacts
    1. every other fact, one Put each, in compile order
    2. removals (gate settings, stale owner)
    3. for each declared service, ONE transaction (at most 7 operations):
         desired/service/{svc}                                    (declaration)
         desired/service/{svc}/instances
         intent/user/service/{svc}/instances
         effective/service/{svc}/instances                        (not per-node)
         desired/ and effective/service/{svc}/stateful            (stateful)
         desired/service/{svc}/placement/mode                     (when set)

intent resolver, per-node service: effective instances and placement_mode in one change group
```

- A reconcile reads one store revision (Flow 38), so it sees none of a service's activation facts or all of them.
- A failed or interrupted first apply leaves the service undeclared or without a count, so nothing starts; the next apply completes it.
- Instances that already have a random ID keep it. `cca restart {id}` of such an instance of a stateful service gives `{service}-0`.
- Apply never removes `stateful` or `placement/mode` (M244), so no activation fact is ever deleted by an apply.

## Flow 45: A container's network is released (M360)

**Problem**: The namespace, the address reservation and the NAT rules of a container outlive the agent process that made them. A release that depends on the process's memory is lost in a crash or a power loss, and the next start under the same ID fails on what is left.

**Invariant**: An instance keeps its ID and can always get its network again, and nothing is removed without proof that CCattler made it and that nothing uses it. Unknown is never absent. A process is ended only as the never-started `runc init` of a marked container (M374); a workload never.

```
agent start (VXLAN): read the node's subnet; missing or empty → allocate (CAS); any other error or an
    unparsable value → wait and retry, nothing is started, stopped or readdressed

start (containerd runtime), with a network
    network release(id)                  nothing of the ID, or only record and reservation → nothing
      only record and reservation left, rules of the ID found in the variant not in use (M376) → proofs
                                         and locks (waited for at most 1 s together), only those removed; any
                                         failure logged, the start goes on
      failed or not proven → instance pending "the network is not released: ..."; never failed
    record or reservation unreadable or damaged, address taken, allocation paused or out of time
                                         → pending, before anything is made
    shared lock /run/ccattler/container-network.lock
      write /var/lib/ccattler/network/{id}.json   (durable; keeps the address)
      create namespace cca-{id}          off the main thread, time limit; unfinished → this ID waits
      create container
    unlock
    exclusive lock /run/ccattler/container-address.lock
      restore every missing reservation of a recorded address
      recorded address in the node's range  → remove own reservation, CNI ADD with IP=address and, when the
                                              record has a usable one, MAC=hardware address
                                              not possible → pending with address, holder, reason
                                              another MAC given → it is recorded, one warning
      recorded address outside it           → CNI ADD; record new, range, previous, reason; warn
      no recorded address                   → CNI ADD; record never_ran: true with the address (also the
                                              address a failed ADD left reserved)
      write the address and the MAC of the interface inside the namespace to the record, sync the reservation
      (a reclaimed or renewed address never gets never_ran)
    unlock
    after a reclaim only (M367, no lock held): delete the node's neighbour entry of that address on cca0,
      then TCP connects from the node to port 1 of it, at most 3 s together
        connected or refused → go on
        anything else, also a cancelled context → no process; container deleted, network extent released,
                                         record and reservation kept, pending "the container's network does
                                         not answer at {address} from this node"; never failed
    a reclaim or check that fails or does not end → pause 5 s, doubling to 5 min; time charged to the cycle
    turns (releases and allocations): unfailed first; a failed one only when no unfailed one was turned
    away in this or the previous cycle; then fewest attempts, longest waiting
    create task
    remove never_ran from the record, then the start mark, both synced; not possible → no start, created task
                                         killed and deleted, pending
    start task                           any failure → delete task and container → release(id): full
                                         extent while never_ran is there, else network extent

around the start (M374, containerd runtime)
    a start of this ID that did not settle in this process → pending; the agent is stopping → nothing made
    before the release above: a mark, or a process or runc state under this name that containerd has no task
      for → the leftover cleanup below; kept or not settled → pending with the reason; never failed
    take /run/ccattler/instance-start-{id}.lock alone, then /run/ccattler/container-start.lock shared, both
      until the start has settled, its own cleanup included (lock order: instance, start, network, address)
    write /var/lib/ccattler/starts/{id}.json (instance, container name, attempt number, volume paths), synced
    from here the steps use a context that ends 5 s after the agent's ends; the attempt number is a container
      annotation
    agent stopping: checked before the container and the task are made, before and after the withdrawal
      settled in time   → no workload; delete task and container, release the network only, remove the mark
      not settled       → delete NOTHING, keep the start lock until the process ends, the final stop skips the
                          ID with one warning
    workload's start under way: the mark is gone; settled → a running container; not → left alone
    any other failure → cleanup as above; the mark stays while something of the container is left
    the mark goes last: with nothing of the container left, its snapshot `{container}-snap` is removed and
      confirmed first, unless the creation found that key already taken (then it is not this start's)

stop(id), in any process: a start of it that did not settle → not attempted; else take the instance's lock
    shared, waiting at most 10 s for a start under way (then: not attempted). Other instances' starts do not
    delay it. With a valid mark, a container with a task is removed only under the exclusive start lock.

a start that finds a task that has not ended (created, paused) removes it only as a marked leftover below;
    without that proof it waits, with an exclusive volume too. A stopped task is removed and replaced; an
    unknown state as before. A task look-up that is not answered says nothing: the start waits, and a stop
    removes no record on it
a stop's wait for the instance's lock (10 s) covers the start and its cleanup, and ends at once when this
    process gives the start up (5 s after the agent was asked to stop)

leftover cleanup (before a start; a stop of an ID with a mark, a task-less container or runc state without one)
    start lock exclusive, one try; held elsewhere → nothing is read
    exclusive network lock, then read the mark, never an earlier reading
    remove only when all hold, each read:
      mark valid, names this service's and instance's container; network record names the namespace
      containerd, complete: no other container uses the namespace; this instance none, or its own without a task,
        or its own with a created task whose specification carries the mark's attempt number
      namespace processes ⊆ cgroup /ccattler/{name}; every cgroup process is runc's own init
      runc state: the mark's attempt number, `created` with that PID, or `stopped` with no cgroup process
      runc state older than 15 s (containerd's late cleanup by ID ran 5 s after the interruption)
    runc delete --force (a container containerd still has: kill and delete the task, then the container)
      → read again: no process, cgroup or state
    anything else → kept: "a process still lives in ..." or "an interrupted start left container ..."
    exclusive volume mounted in no mount namespace but the machine's (mount tables, device + directory)
    then the containerd record and snapshot go (a stop)
    a valid mark, and no container in the namespace uses snapshot key `{mark's container}-snap` (containerd
      makes the snapshot before the container, so a kill can leave it alone): remove it and confirm; not found
      counts; failed → pending, tried again after the pauses releases have; unreadable list → pending
    last the mark. Without a valid mark no snapshot is removed

mount report and listing: one question which directories are exclusive volumes' and one reading of the mount
    tables for all containers without a task and all forgotten ones; never kept. A failed reading keeps every
    one that depends on it. A cleanup under the start lock reads anew

release(id, extent)  — network extent: start, stop, failed start, StopAll; full extent: the sweep, and a
                       failed start whose record says never_ran
    nothing named after the ID → done   (the variant not in use is not asked: no record, no proof, M376)
    network extent, only record and reservation → the variant not in use is looked at (M376)
    before any lock and outside the release's time, with a record: read the ID's rules in the iptables
    variant not in use (1 s; skipped for 1 min for all IDs after that variant did not answer in time)
    found: after the release is confirmed, under its locks, read again and remove them (1 s each); a failure
    is logged and the release stays successful
    removal of this ID failed and its pause is not over → the stored reason, no attempt
    failing releases have used 10 s of this cycle → queued for the sweep, no attempt
    exclusive network lock, then the address lock
    absence:   complete containerd reading: no container of the ID (established instance, else names),
               none joins the path, no runc state of a marked container, and no process in the namespace
    ownership: record of the ID, or stored attachment of network cca-net with this ID and namespace path
    write the record; an earlier version's one address is taken over into it
    full extent without never_ran: judge the instance again (2 s limit, charged to the cycle); not
      finished, unreadable or another incarnation → nothing is released, two new readings are needed
    CNI DEL while the namespace exists → unmount and remove the namespace
    remove the instance's own rules: iptables rules and chain, nftables rules with its comment
    network extent: restore the reservation
    read again: namespace, other reservation or rule left → failed, record kept
    remove attachment; full extent: record too

judge(id), from the store, each time anew   agent/network_leftovers.go
    incarnation (derived/instance/{id}/incarnation) or placement unreadable → unknown
    not in placement/node/{node}/                                          → finished
    controller_stopped missing or not "true"                               → may run
    no ordinal                                                             → finished
    ordinal below effective/service/{svc}/instances                        → may run
    count missing while desired/service/{svc}/image exists, or unreadable  → unknown
    else                                                                   → finished

sweep (once per agent cycle, after the starts, given the judge)
    a reading a minute after the previous one ended judges every recorded ID without a container
    releasable in two readings in a row → queued; finished in both, same incarnation → full extent
    at most 5 releases per cycle, chosen by the rank admit uses (the worse of release and allocation
    history); a failed one is retried after 5 s, doubling, at most 5 min
    a queued release that waits is reported as waiting, unless the instance may run
    without proof → the report is what the last reading found
    PUT or DELETE observed/node/{node}/network_leftovers when it changes
```

- The check proves that the container's network answers its node at that address. It does not say that the application works, nor that other machines reach it; a firewall that answers in the container's place would count.
- A removal of a container that is confirmed is a successful stop, also when the network release fails: volumes are freed and the sweep retries.
- A kept address is freed 1 to 2 minutes after the instance will not run here again (replaced or not placed), at most 5 per cycle. Until then it is held, so addresses in use grow with the replacement rate, and a service replaced fast enough can still fill the range (the replacement delay is M365).

## Flow 46: A lost stateful instance keeps its name (M356)

**Problem**: A stateful instance that failed or lost its node was replaced under a random ID, possibly on another node, while the old container might still run and write.

**Invariant**: A stateful ordinal is created by one writer, the instance controller, and never while its node cannot say what it runs.

```
failed, startup probe, liveness probe
    failure controller: PUT derived/instance/{id}/controller_stopped, nothing else (back-off unchanged, M365)
    instance controller: ordinal stopped → {service}-{n}, next incarnation, pending; placement kept → same node
    a random-ID instance has no ordinal → {service}-{n} of the first free ordinal

node unreachable (observed/node/{node}/state, or derived/instance/{id}/node_failure still set)
    failure controller, instance GC, cca gc instances: leave the instance and its placement
    api: shows it failed, "waiting for node {node}" (computed on read; its agent cannot write),
         and names the node in waiting_for_node, which cca get instances shows before older reasons
    data plane: its backend is left out of the service address and of sticky routes while the node has
         no heartbeat; an address a live instance also has stays. Endpoint facts stay
    gate proxy (--proxy-listen, --proxy-tls-listen): same nodes, same threshold, sticky or not; all
         backends left out → 503, no warm-zero activation, nothing written
    instance controller: later ordinals wait for this one (ordered startup)
    node back: the agent keeps the container running whether or not the marker is gone yet (a stateful
         instance placed on it; controller_stopped, a removed placement and a drain mark still stop it)
```

There is no way yet to say that a node is lost; until then such an instance waits without limit.

## Flow 47: A node is drained and enabled again (M368)

**Problem**: The eviction marks of a drain were never removed. A stateful instance keeps its name and node, so it stayed `pending` there also after the node was enabled, and `drain/complete` made the next drain count as finished.

**Invariant**: The drain facts of a node live only as long as the node is not available (`alive` with no administrative state, Flow 48). The drain controller writes and deletes the marks; no one else does.

```
cca drain {node}
    api, one transaction: PUT desired/node/{node}/administrative_state = draining,
         derived/node/{node}/drain/started, drain/initiator; DELETE drain/complete
    drain controller: per cycle at most one PUT drain/evict/{id} per service and node (budget below),
         then PUT drain/complete when no instance on the node is active
    agent: runs no instance that has a mark, stops its container
         marked, no container in the cycle's listing, and stateless (D7) or still shown running (D8):
         PUT observed/instance/{id}/state = stopped (placement and incarnation compared), so that the
         instance controller goes on with it; never for a job's instance (D9)

cca enable-node {node}                      api: DELETE desired/node/{node}/administrative_state, nothing else
    drain controller, next cycle: DELETE all facts below derived/node/{node}/drain/, except the mark of
         an instance placed there whose effective state is still running (D8), with the room the evictions left of MaxTransactionChanges; the rest in later cycles
    agent: a placed instance without a mark gets the normal start: observed state, controller_stopped,
         volume ownership (Flow 41), network release and reachability (Flow 45)
```

**Budget (`min_available`, `max_unavailable`)**: available is an instance whose effective state is `running` and that no mark on any node names; all draining nodes share one count per service.

- An instance that does not run (`pending`, `starting`, `crash-loop-backoff`) is evicted first, needs no budget and takes nothing from it.
- A running one is evicted only within the budget, also when a mark of an available node names it.
- A drain therefore waits until replacements run. The log names the blocked service.
- The agent shows an instance `running` while it stops it. Its mark stays until it is `pending` or `stopped`, also after the node was enabled, so no other drain counts it (D8).
- An instance evicted before its container existed is published `stopped` and replaced; a stateful one stays `pending` on its node (D7).
- A stateful `pending` one that has `observed/instance/{id}/started_at` was started before (an agent restart leaves it so, M379): without a container it is published `stopped` like the others. Without that key it stays `pending`.
- A stateful instance still shown `running` without a container, because the write after its removal failed or the agent crashed in between, is published `stopped` like after any eviction (D8).
- Neither applies to a job's instance (`derived/instance/{id}/job_owner`, or unreadable): `stopped` would count as succeeded. It keeps its state and waits for its node (D9). A job evicted while its container runs still counts as succeeded; that is older.
- Only an available node ends a drain: `alive` with no administrative state. `disabled`, `unreachable`, a missing or unknown value keep the facts.
- `cca enable-node` ends it for a reporting node; for a silent one it ends once the node reports again. No agent start or heartbeat ends it (Flow 48).
- A mark the controller writes from an older view after the node was enabled is removed in its next cycle.
- A mark of an available node does not count as an eviction, so it cannot make another node's drain look complete.
- A new `cca drain` at the same moment wins: the delete of each key compares its revision. Marks removed from an older view are written again by the next cycle.
- Removing a mark starts nothing by itself. A stopped stateless instance that was replaced elsewhere stays stopped.
- A node drained again before the cleanup ran keeps its marks; their instances stay evicted.

## Flow 48: A node's two states (M370)

**Problem**: What the machine reports and what the administrator decided were one fact. An agent start wrote `alive` over `drained`, and a `disabled` node was never seen as dead.

**Invariant**: Liveness describes what the machine reports. Administrative state describes what the administrator permits. Neither overwrites the other.

| Fact | Values | Written by |
|---|---|---|
| `observed/node/{id}/state` | `alive`, `unreachable` | agent start (creates `alive` only when missing), node-failure and cloud node controllers, conversion |
| `desired/node/{id}/administrative_state` | `disabled`, `draining`; missing = available; any other value = not available | API commands only; the conversion when missing |

```
cca drain | disable-node | enable-node      api: read the state, one transaction comparing its revision;
    3 tries on a conflict, then an error. Every failed write is an error. enable-node without a state: ok, nothing written
    before each try a node still observed `disabled` or `draining` is converted (same function as below), so
    nothing old is left that the leadership conversion could write back over the command's result
    audit: one entry per command, node-drain | node-disable | node-enable, target the node; allow, or deny http_N
agent start          writes capacity and addresses, no state over a recorded one; never the administrative state
node-failure         every node, whatever was decided: stale heartbeat -> unreachable + node_failure marks;
                     fresh heartbeat -> alive, except when the node's own cloud machine is recorded terminated
choosing a node      scheduler, rebalancing, preemption, autoscaler: alive and no administrative state
                     (types.NodeAvailability); a placement also requires revision 0 of that fact at commit
per-node service     count = nodes that may get instances + disabled alive ones that have an instance;
                     stopped first: instances on nodes not counted
secrets, gate keys   refused unless the administrative state is missing or draining; unreadable = error
server becomes leader, before controllers: every observed state `disabled` or `draining` becomes, in one
                     transaction per node, the administrative state (if missing) and alive (fresh heartbeat)
                     or unreachable; compares both revisions; failure holds the controllers back and retries.
                     A server's start converts nothing
older server         another server's live report (observed/keyring/replica/{id}, 30 s lease) without
                     node_administrative_state, or undecodable. While one lives: a new server does not take the
                     leadership (a leader goes on), node commands are refused with 409 and its name, and secret
                     delivery refuses the old observed `disabled`. Unreadable reports: no leadership that round
dead node            every instance on it not stopped or failed is marked, whatever it waits for
```

- A disabled node keeps its containers, addresses, volume claims and cloud route; M358 and M360 alone release them.
- A dead disabled node: stateless instances are replaced, stateful ones wait for it (Flow 46).
- Upgrade standby servers first and the leader last (enforced by the reports, D12); a pause of up to 30 s when the last older server stops. Starting an older server again is not prevented; a rollback loses the decisions.

---

## Flow 49: A leader hands over when it stops (M377)

**Problem**: A stopped server released its lease with the context the signal had just cancelled, so etcd refused it. The lease stayed, the controllers were not stopped, and the process did not wait for either.

**Invariant**: A normal stop never lets the controllers of two servers run at the same time, and leaves the lease to expire only when it cannot do better.

```
SIGTERM / SIGINT
 ├── the server gives the signal handling back: a second signal ends the process at once
 ├── election: context ended; a renewal cut off by it decides nothing; if this server leads:
 │    1. stop the controllers and wait for all of them
 │         wait = min(10 s, lease expiry - 2 s), at least 0
 │         lease expiry = time written in the last successful acquire or renewal + 15 s
 │    2a. they ended:  release the lease, own context, at most 5 s (delete if this server is the holder)
 │    2b. they did not: no release; the process exits at once (status 0, ERROR log),
 │                      without closing the store. The lease cannot expire before that exit
 └── process: waits at most 20 s for the election to end, closes the store, exits
      a server without controllers waits for nothing
```

| Outcome | Log | Next leader |
|---|---|---|
| released | `released leadership` | within one renewal interval (5 s) |
| read or delete failed | `failed to release leader lease` with the error | after expiry |
| another server holds it, or it changed | `leader lease not released: ...` with the holder | that server |
| controllers did not end | `controllers did not end in time; leader lease kept` | after expiry, when this process is gone |

- Losing the leadership while the server goes on running is not this flow: the controllers are stopped (10 s) and the process stays.
- A crash, `kill -9` or a second signal releases nothing; the lease expires.
- A difference of more than 2 s between two servers' clocks is not covered (M180).

## Flow 50: A stop runs beside the agent's loop (M381)

**Problem**: A cycle waited inside the runtime's stop, up to the service's `termination_grace_period` (24 h at most). No other instance of the machine was started, stopped, updated or reported meanwhile, and a waiting one showed no reason.

**Invariant**: A stop holds up no other instance, and nothing follows it before the container is confirmed gone. Only the waiting leaves the loop: every decision, store write and field of the agent stays in it.

```
cycle decides to stop instance I (scale-down, replacement, move, drain, rollout: teardown;
new configuration, new resources, later incarnation, earlier container with the volume: restart in place)
 ├── the loop: period, hook, deadline; moved?, incarnation, volume step A as before
 │     restart in place (D5): I → pending "being stopped before its restart, killed at the latest at T"
 │     (guarded write; out of service from here)
 ├── note I in runningStops; one goroutine, given everything as values: pre_stop hook, then the runtime's stop.
 │     It touches no field of the agent and writes no fact; it leaves its result in its entry and wakes the loop
 └── after its starts and stops the cycle waits, at most 1 s in all, for the stops it began (D3):
       ended in time → taken up in the same cycle, as a stop was before

while the stop is under way (every later cycle)
 ├── teardown and restart return before doing anything; no second signal, no hook
 ├── I placed here (again): not started, not reported as running → pending with the reason (D5)
 ├── an instance that needs I's exclusive volume waits: "volume V is still used by I, which is being stopped,
 │     killed at the latest at T" (D6); T is the deadline, so it is written once
 └── sweeps (volumes, secrets, instance data, networks) and forgetUnlistedStops leave I alone (D2)

the stop has ended → the loop is woken (channel with room for one signal, D4)
 next cycle: goes through the finished entries as well as the runtime's list (a container that is gone is not
 listed) and enters the same path, which takes the result in place of a new stop, then as before:
 runtime asked whether the container is gone → volume step B → data → state (moved: pending, else stopped,
 both guarded) → address. Placement, incarnation and volume records are read again (D2)
 not confirmed → `failedStops`: growing pauses, first deadline, no second hook
```

| Case | What happens |
|---|---|
| the runtime does not answer | only the goroutine of that stop waits |
| the store does not answer when the stop has ended | the teardown returns early; the entry stays until a cycle has taken the result up |
| agent asked to stop (D7) | the goroutines' context ends; `Run` waits for them within its 5 s, then `StopAllWorkloads` stops every container |
| agent killed | the entry is lost; the new agent stops the container again with a whole period, beside its loop |

**A container that never started is killed at once (D8).** A stop of a container that still has its start mark (M374) acts on it under the machine's start lock, and every start waits for that lock. For a task that a killed start left "created" there is no program to shut down:

```
containerd runtime, stop with a period, containers with a task, valid mark for the instance
 ├── each one that M374's proof (proveNeverStarted) accepts is left out of the graceful stop
 │     └── removeProvenLeftovers proves it again under the network lock, sends SIGKILL, deletes task and
 │           container; then the mounts are verified and the mark withdrawn (M358 order)
 │           any step fails → the stop fails, the mark and the volume claim stay
 └── every other container: the image's stop signal and the whole period, as before
```

Not proven, and therefore stopped with its period under the start lock, is also a never-started container whose runc state is younger than 15 s (`leftoverMinimumAge`), or one without a network record (no `--cluster-cidr`), or whose readings are not answered.
