# Networking

CCattler's network model has three layers: container overlay IPs, service VIPs, and the physical node network. The overlay provides each container with a routable IP. VIPs give services stable addresses. The physical network carries encapsulated overlay traffic between nodes.

Updated: 2026-12-29

---

## Network Architecture

```
                     ┌─────────────────────────────────────────────────┐
                     │              Physical Network                    │
                     │  (not managed by CCattler, any L2/L3 fabric)    │
                     │                                                  │
                     │  node-1: 192.168.1.10    node-2: 192.168.1.11  │
                     └──────┬──────────────────────────┬───────────────┘
                            │                          │
                     ┌──────┴──────┐            ┌──────┴──────┐
                     │  VXLAN      │            │  VXLAN      │
                     │  cca-vxlan0 │◀──UDP 4789─▶│  cca-vxlan0 │
                     └──────┬──────┘            └──────┬──────┘
                            │                          │
                     ┌──────┴──────┐            ┌──────┴──────┐
                     │  Bridge     │            │  Bridge     │
                     │  cca-net    │            │  cca-net    │
                     │ 10.100.1.0/24│           │ 10.100.2.0/24│
                     └──┬─────┬───┘            └──┬─────┬───┘
                        │     │                   │     │
                     ┌──┴┐  ┌┴──┐              ┌──┴┐  ┌┴──┐
                     │C1 │  │C2 │              │C3 │  │C4 │
                     │.2 │  │.3 │              │.2 │  │.3 │
                     └───┘  └───┘              └───┘  └───┘
```

### Layer 1: Container Overlay IPs (cluster CIDR)

Every container instance gets a unique IP from the cluster CIDR (default `10.100.0.0/16`). Each node owns a `/24` subnet carved from this range. The `NetworkProvider` interface (`network/network.go`) manages allocation:

- `AllocateIP(nodeID, instanceID)` -- assigns an IP from the node's `/24`, idempotent
- `ReleaseIP(nodeID, instanceID)` -- returns the IP to the pool
- `NodeSubnet(nodeID)` -- returns the node's assigned subnet (e.g. `10.100.1.0/24`)

Implementations: `SimulatorNetworkProvider` (in-memory, for tests), containerd CNI bridge (production). The bridge `cca-net` is created by nerdctl with the node's subnet as the bridge CIDR.

Container IPs are written to the store as `observed/instance/{id}/ip` by the node agent after container start.

With the containerd runtime every container's network namespace has its loopback interface up from the start, and its bridge port has hairpin mode on, so an instance is answered on `127.0.0.1`, on its own IP and on its service's address when that picks itself (M384; [runtime-invariant-flows.md](runtime-invariant-flows.md), section 7).

### Layer 2: Service VIPs (VIP CIDR)

Each service with exposed ports gets a stable virtual IP from the VIP CIDR (default `10.200.0.0/24`). The `NetworkController` (`controllers/network.go`) allocates VIPs from **desired state** — as soon as a service declares an `expose` port, not when endpoints appear:

1. Watches `desired/service/{name}/expose/{port}` for services with exposed ports
2. Gives it a free address of the pool (see below)
3. Writes `network/vip/service/{service}` and `network/vip/service/{service}/port` facts (DNS resolves the VIP key; no service DNS fact since M230)

**The pool** (M213, spec `service-addresses`) is `--vip-cidr` itself, of any size: every IPv4 address in it except the first (network) and the last (broadcast). `cca server` and `cca init` refuse a value that has no such address. The used addresses are read from the facts on every run; there is no counter. A service gets the address after the highest one in use in the pool, else the lowest free one, so a released address is not handed out again at once where possible (clients may have it cached). The work is bounded by the number of used addresses, not by the pool's size. An address is never changed while its service is declared, also when the pool changes; only a stored value that is not an IPv4 address is replaced, with a warning. When no address is free the service gets none, `network/vip/unassigned/service/{service}` states why, `cca get networking` shows it, and every later run tries again.

This ensures DNS resolves immediately after `cca apply`, so init containers can discover dependencies (e.g. `metadata-db`) before backend containers are running. Endpoints attach to the VIP later via the eBPF/nftables data plane when containers start.

The `NftablesDataPlane` (`network/nftables_dataplane.go`) programs DNAT rules on each node so that traffic to a VIP is forwarded to backend container endpoints. The `cca-vip0` dummy interface holds VIP addresses so the kernel accepts traffic destined for them.

The rules are written on every pass, so removed ones come back. The first pass of an agent replaces the table. Later
passes keep the table and its verdict map and rewrite their content in one `nft -f` transaction: declare what is
missing, empty and fill every chain, delete the entries that are gone or lead elsewhere, add the wanted ones, delete
unwanted chains. A connection that looks into a map while that map is replaced can be refused, so no rule holds a map or
set of its own: each instance has its own rule, `numgen random mod <left> 0` for a service and `jhash ip saddr mod N
seed 0xcca <index>` for a source-ip gate. What the table holds is remembered from the last accepted pass, not read back.
If nft refuses the rewrite, the whole table is replaced; if that fails too, the old rules stay and the pass fails.

DNS: the built-in DNS server (`network/dns.go`) resolves `<service>.cca.local` to the service's VIP by reading the `network/vip/service/{service}` fact; there is no separate service DNS fact (M230 D10; the network controller deletes the `network/dns/{service}` facts older releases wrote, at most 30 per cycle, and never touches the `hostname/` and `instance/` sub-namespaces).

Service names are one DNS label (M230 D14): the DNS server strips the cluster domain and looks up a VIP only when one label remains, so `checkout.cca.local` answers `checkout`'s VIP and `checkout.payments.cca.local` is never mapped to a service. A container's hostname is `{service}-{first 10 ID characters}` (`types.ContainerHostname`, e.g. `web-abc1234567`); the hostname-dns controller records it under `network/dns/hostname/{hostname}`, and the DNS server tries the name as queried there when no VIP matches. A service stored with a nested name before M230 keeps its VIP (`network/vip/service/payments/checkout`) but has no DNS name. Per-ordinal names of stateful services (`network/dns/instance/`) are not resolved yet (M295).

### Layer 3: Physical Node Network

Physical node IPs are not managed by CCattler. Each node's routable address is provided via `--advertise-address` and published to the store as `observed/node/{id}/advertise_address`. This address is used for VXLAN tunnel endpoints and, in local mode, for host-port-based cross-node DNAT.

---

## The Two CIDRs

| CIDR | Default | Purpose | Equivalent |
|------|---------|---------|------------|
| `--cluster-cidr` | `10.100.0.0/16` | Container overlay IPs | Kubernetes `--cluster-cidr` |
| `--vip-cidr` | `10.200.0.0/24` | Service virtual IPs | Kubernetes `--service-cluster-ip-range` |

There is no node CIDR. Physical node addresses come from the existing network infrastructure and are discovered via `--advertise-address`.

Both CIDRs are configured at cluster init (`cca init --cluster-cidr X --vip-cidr Y`) and must not overlap with each other or with the physical node network. The agent receives `--cluster-cidr` to configure the bridge; the server receives `--vip-cidr` for VIP allocation.

---

## Network Modes

The agent supports two network modes, selected via `--network-mode`:

| Mode | Flag | Use case | Cross-node traffic |
|------|------|----------|-------------------|
| **local** (default) | `--network-mode local` | Single-node, dev, CI | Host-port DNAT via advertise address |
| **vxlan** | `--network-mode vxlan` | Multi-node production | VXLAN encapsulation over UDP 4789 |

### Local Mode (M121, current)

Each agent programs nftables DNAT rules using the `NftablesDataPlane`. For instances on the local node, DNAT targets the container's bridge IP directly. For instances on remote nodes, DNAT targets `<remote-advertise-address>:<host-port>`. This requires every exposed port to have a host-port mapping, and traffic goes through double NAT (VIP DNAT on the source node, port mapping on the destination node).

Limitations: requires host-port allocation (port exhaustion risk), double NAT breaks connection tracking, container IPs are not directly routable between nodes.

### VXLAN Mode (M122)

The agent creates a VXLAN tunnel mesh so that container IPs are directly routable between all nodes. No host-port mappings needed for inter-service traffic. The nftables data plane can DNAT directly to container IPs on any node.

---

## Cross-Node Data Path (VXLAN)

Packet flow: container on node-1 (`10.100.1.2`) sends to container on node-2 (`10.100.2.3`).

```
Container C1 (10.100.1.2)
    │
    │ dst: 10.100.2.3:8080
    ▼
Bridge cca-net (10.100.1.1)
    │
    │ route: 10.100.2.0/24 via cca-vxlan0
    ▼
VXLAN interface cca-vxlan0
    │
    │ encapsulate: VXLAN header (VNI 42)
    │ outer src: 192.168.1.10 (node-1 advertise addr)
    │ outer dst: 192.168.1.11 (node-2 advertise addr)
    │ outer proto: UDP, dst port 4789
    ▼
Physical NIC (eth0)
    │
    │ ═══════ physical network ═══════
    ▼
Physical NIC (eth0) on node-2
    │
    │ outer dst: 192.168.1.11, UDP 4789
    ▼
VXLAN interface cca-vxlan0
    │
    │ decapsulate: strip VXLAN header
    │ inner dst: 10.100.2.3:8080
    ▼
Bridge cca-net (10.100.2.1)
    │
    ▼
Container C3 (10.100.2.3)
```

### VIP traffic with VXLAN

When a container accesses a VIP, nftables DNAT resolves it to the backend container IP. If the backend is on a remote node, the packet (now addressed to the remote container IP) hits the VXLAN route and is tunneled:

```
Container C1 → dst: 10.200.0.1:80 (VIP)
    │
    ▼ nftables prerouting: DNAT to 10.100.2.3:8080
    │
    │ dst: 10.100.2.3:8080
    ▼ route: 10.100.2.0/24 via cca-vxlan0
    │
    ▼ VXLAN encap → UDP to node-2 → VXLAN decap → bridge → container C3
```

This eliminates the double-NAT problem of local mode. The nftables data plane does not need to know whether the backend is local or remote -- it always DNATs to the container IP, and the routing table handles delivery.

---

## Subnet Allocation Lifecycle

Subnets are facts in the store, allocated by each node's own agent.

### Allocation (agent-side)

At its start an agent in VXLAN mode reads its subnet fact and, only when there is none, claims a free `/24` of the cluster CIDR with a compare-and-swap (`AwaitSubnet`, `agent/vxlan.go`):

```
PUT network/node/{node-id}/subnet → "10.100.X.0/24"
```

The agent waits until it knows the subnet, and keeps a node's published one across restarts.

### Consumption

The subnet the agent learnt at its start determines:
1. The container network's CIDR (bridge `cca0` with containerd, nerdctl's `cca-net`); its gateway is the first host address, e.g. `10.100.3.1`
2. The address of the tunnel interface `cca-vxlan0`: the first address of the subnet as `/32`, e.g. `10.100.3.0/32` (M375). No container is given it
3. The route other nodes program to this node, whose gateway is that same address

### Peer discovery

The agent discovers the other nodes and their subnets by scanning:

```
Scan network/node/*/subnet    → {node-id: subnet}
Scan observed/node/*/address  → {node-id: physical-ip}
```

---

## Agent VXLAN Reconciliation

The VXLAN reconciler (`agent/vxlan.go`, `agent/vxlan_address.go`) is a sub-reconciler of the node agent. It runs in the agent's network pass, at once and then every second, beside the data plane reconciler. It is idempotent.

### Constants

```go
const vxlanInterfaceName   = "cca-vxlan0" // VXLAN tunnel interface name
const vxlanVNI             = 42           // VXLAN network identifier
const vxlanDestinationPort = 4789         // standard VXLAN UDP port (RFC 7348)
const vxlanBridgeMTU       = 1450         // 1500 - 50 of encapsulation overhead
```

### Reconciliation loop

Each pass:

1. **Ensure the interface.** `ip link add cca-vxlan0 type vxlan id 42 dstport 4789 dev <card> local <advertise-address>`, with a MAC derived from the node ID, up, MTU 1450, `rp_filter` off.

2. **Ensure the tunnel address.** `<first address of the subnet>/32` is added when missing and every other IPv4 address is then removed; IPv6 link-local addresses stay. The kernel uses it as the source of everything the node sends into the tunnel, for itself, masqueraded for its containers and for service addresses, so that other nodes can answer it, whatever other addresses the node has (M375). With nerdctl, which refuses a subnet in which an interface has an address, its network is created first ([Flow 7](runtime-invariant-flows.md)).

3. **Program each peer.** A permanent neighbor entry for the peer subnet's first address with the peer's derived MAC, `ip route replace <peer-subnet> via <that address> dev cca-vxlan0 onlink`, and the FDB entries to the peer's physical address.

4. **Remove stale routes** and neighbor entries of nodes that no longer exist.

A container reached from another node, directly or through a service address, sees that node's tunnel address as the client, not the node's own address.

### Shutdown

On agent shutdown: `ip link delete cca-vxlan0`. The kernel automatically removes all associated routes and FDB entries.

### Failure handling

- An existing interface is repaired (up, MTU, MAC, address), not created again.
- While the tunnel address cannot be set, the pass counts as failed and the routes are still programmed.
- If a peer's advertise address is missing, that peer is skipped (no route programmed). Traffic to that node's containers will be unroutable until the peer publishes its address.
- If the store is unreachable, the reconciler keeps the last-known routes. Existing tunnels continue to work.

---

## Release of a container's network (M360)

A container's network outlives the agent process that made it, so its release does not depend on process memory. Before the namespace is created, the containerd runtime writes `/var/lib/ccattler/network/{id}.json` (root only, synced). A release needs both proofs: that record, or the CNI library's stored attachment for the network `cca-net` and the same ID, shows the resources to be CCattler's; and a complete reading of containerd plus the process list shows that no container and no process uses them. A container whose instance is established counts only for that instance, whatever its name. A release runs the plugins' delete, removes the namespace and the instance's own NAT rules, and is judged by what remains, not by the plugins' answer. Resources without a record are kept and reported; the report shows what the last reading found.

**Address.** The record holds the instance's address. A release has two extents: the *network release* (container removed or replaced) keeps record and address reservation; the *full release* (only for an instance that will not run here again, see below) removes both. The plugins' delete also drops the reservation, so it is restored right after, and every missing recorded reservation is restored before any allocation. A new container asks host-local for exactly its address (`CNI_ARGS IP=`); when that is not possible the instance waits. Only a successfully read node range that no longer contains the address readdresses: the record keeps the previous address and the reason, and a warning names instance, node, both addresses and the reason. In VXLAN mode the agent waits until it has read or allocated its node's subnet; only a missing or empty key allocates.

**Hardware address (M367).** The record also holds the MAC of the interface inside the container's namespace, from the plugin's result, and a reclaim asks for it (`CNI_ARGS MAC=`). Without this the node and the other containers go on sending to the old MAC until their neighbour entry expires (measured: 38 s for the node, 8.6 s for another container). A record without a usable MAC, or a plugin that ignores the request, gets a new one, which is recorded.

**Reachability (M367).** After a reclaim, and only then, the agent deletes the node's neighbour entry of exactly that address and connects from the node to a port nobody listens on (TCP port 1), for at most 3 s. Connected or refused is an answer; anything else is not. Without an answer no process is started and the instance waits as `pending`, keeping address, MAC, ID and node, with growing pauses of at most 5 minutes. The check proves that the container's network answers its node, not that the application works.

**Who loses the address.** Only one that will not run here again, on positive proof; every uncertainty keeps it. Either two readings at least 60 s apart, and a check immediately before the release under the address lock, find for the same incarnation that the ID is not placed here, or that its controller marked it `controller_stopped` = `true` and it does not come back under its ID (a stateful ID comes back while its ordinal is below the service's effective instance count; only a missing service or a count not above the ordinal says otherwise). `observed` state `stopped` or `failed` alone is no such proof. Or the record says `never_ran`: written with the first allocation, removed durably immediately before the task's start is called (the task is not started when that fails), never set again for a kept or renewed address. A start that fails while it is there releases everything at once. A stateful instance scaled down and back after about a minute may get another address. A stateless ID replaced after `cca restart` without the mark keeps its address until instance-gc. Init containers run on the host network and never have the instance's address.

A replaced instance holds its address for one to two minutes, so the addresses in use grow with the rate of replacements; how fast failing instances are replaced is not limited here (M365).

**Firewall.** The bridge plugin writes masquerade rules with `iptables` (a chain per instance) or, without it, in the nftables table `inet cni_plugins_masquerade`, chain `masq_checks`. Every inspection reads both and every release cleans both: in nftables exactly the rules with the instance's whole comment, by handle. A tool that is not installed has no rules; one that fails, or neither being installed, means nothing counts as released. A release also removes the instance's own rules and chain from the iptables variant the node does not use (M376; `iptables --version` says which that is). That variant is read before any lock, only for an ID that a record names, and at most 1 s; only when something is there is it read again and removed under the release's locks and proofs, after the release itself is confirmed (again at most 1 s each). A start under the ID does the same when only the record and the reserved address are left; it then waits at most 1 s for the network and address locks together, so that another start in progress does not hold it up. Without a record of CCattler naming the ID nothing is asked or removed: the rules' own name is not proof of ownership. iptables-legacy is asked only when `/proc/net/ip_tables_names` lists `nat`. A failure never fails, defers or charges a release or start, and is logged with variant, instance, chain and cause. When one of that variant's commands does not end within its limit (another program holds the xtables lock), no instance asks it for one minute; each skipped instance is logged, and it is asked again afterwards. This is kept in the agent's memory, so a new agent asks once more. Rules of an ID that never comes back, or that no record names, stay.

**The node's egress rule (M376).** A flush removes the plugin's rules. Beside them the agent keeps one masquerade rule for the node's container subnet, checked every second, in a loop of the agent's own, with every data plane: the chain `CCA_EGRESS` (iptables, `nat`) or, without iptables, the table `ip cca_egress` (nftables). Before a write it looks for the plugin's rules in the places it does not write to and refuses when one belongs to a container that exists (or that cannot be told); rules of removed containers, left by a switch of the iptables variant, do not count. With iptables-legacy this check holds the xtables lock for a moment, so every iptables command of the data plane waits up to 5 s for it. It matches what the plugin's rules match, is never counted as a container's when addresses are released, and touches no other rule. An orderly stop removes it after the containers. The plugin's own rules, for host ports too, are not restored. A UDP exchange that began while the rule was missing recovered in our measurements; it can stay broken where the kernel has already fixed the source of its first packet. Another program's rule that ends the table before ours is not covered. To remove by hand: `nft delete table ip cca_egress`, or `iptables -t nat -D POSTROUTING -j CCA_EGRESS`, `-F CCA_EGRESS` and `-X CCA_EGRESS`.

**Locks.** A start holds `/run/ccattler/container-network.lock` shared until its container exists; a release holds it exclusively. `/run/ccattler/container-address.lock` is held exclusively around every address allocation and every release. A namespace is created on a thread other than the agent's main one, with a time limit; one that hangs holds only its own instance.

**What cannot be read** (record, stored attachment, reservation) makes the reading incomplete: nothing is released, restored or started on it. A record that exists and cannot be understood is kept, reported, and makes the start under its ID wait.

**Bounds.** A taken address is seen before a namespace or container is made and needs no pause. An allocation that fails to reclaim or does not end pauses its instance for longer each time and is charged to the same per-cycle time as failing releases. Instances that have not failed come first: a failed one is tried again only when none of them was turned away for lack of time in this or the previous cycle; among failed ones the fewest attempts, then the longest waiting. The sweep chooses its releases by the same rank (the worse of release and allocation history), and names those that wait for their turn in the node's report. A pause counts from the end of the attempt.

`cca run-container` beside an agent on one machine is not supported: the two already remove each other's containers (M362), and each one's sweep sees the other's instances as not placed.

Flow 45 in [runtime-invariant-flows.md](runtime-invariant-flows.md) has the sequence.

## MTU Considerations

VXLAN adds 50 bytes of overhead to every packet:

| Component | Bytes |
|-----------|-------|
| Outer Ethernet header | 14 |
| Outer IP header | 20 |
| Outer UDP header | 8 |
| VXLAN header | 8 |
| **Total overhead** | **50** |

With a standard 1500-byte physical MTU, the effective container MTU is 1450. The agent sets this on the `cca-net` bridge when VXLAN mode is active so that containers generate correctly-sized frames without fragmentation.

If the physical network supports jumbo frames (MTU 9000), the bridge MTU can be set higher. This is configurable via `--bridge-mtu` on the agent, but the default of 1450 is safe for any network.

---

## Fact Store Keys (Network)

Additions for M122 are marked with `[M122]`.

```
network/node/{node-id}/subnet           [M122] → "10.100.X.0/24"  (subnet allocation)
observed/node/{node-id}/advertise_address          → "192.168.1.10"   (physical IP)
observed/node/{node-id}/container_egress   [M376] → {"reason", "since"}, only while the egress rule is not right
observed/instance/{id}/ip                          → "10.100.1.2"     (container IP)
network/vip/service/{service}                      → "10.200.0.1"     (service VIP; DNS answers from it)
network/vip/service/{service}/port                 → "80"             (VIP port)
network/vip/unassigned/service/{service}           → reason           (no free address in the pool, M213)
network/dns/hostname/{hostname}                    → "10.100.1.2"     (container hostname, e.g. db-abc1234567.payments)
endpoint/service/{name}/{instance-id}              → "10.100.1.2:8080" (endpoint)
endpoint/service/{name}/{instance-id}/{port}       → "10.100.1.2:8080" (multi-port endpoint)
```

Network policy rules live under `policy/network/` -- see `security/network_policy.go`.

---

## Network Policy

CCattler implements identity-based network policy via `NetworkPolicyEngine` (`security/network_policy.go`). Policies are stored as facts under `policy/network/{rule-name}` and evaluated against `{source-service, target-service, port}` tuples.

Default policy is **deny-all** unless an explicit allow rule matches. Deny rules take priority over allow rules. The policy engine is currently evaluated at the application layer; M122 does not change this. Future work: compile policies to nftables rules for kernel-level enforcement.

---

## Source Files

| File | Purpose |
|------|---------|
| `network/network.go` | `NetworkProvider` interface, CIDR constants |
| `network/simulator.go` | In-memory IP allocator for tests |
| `network/dataplane.go` | `DataPlaneProvider` interface, VIP/route config types |
| `network/nftables_dataplane.go` | nftables DNAT rule programming |
| `network/dns.go` | Built-in DNS server (`*.cca.local` → VIP) |
| `controllers/network.go` | VIP allocation controller |
| `controllers/network_policy.go` | Network policy nftables rule generation |
| `security/network_policy.go` | Network policy engine (identity-based) |
| `agent/dataplane.go` | Agent data plane sub-reconciler |
| `agent/vxlan.go` | **[M122]** Agent VXLAN sub-reconciler |
| `agent/vxlan_address.go` | **[M375]** Tunnel address |
| `agent/container_egress.go` | **[M376]** Egress rule loop, its report and removal |
| `runtime/egress*.go` | **[M376]** The rule in iptables and nftables |
| `runtime/network_reachability.go` | Proof that a restarted container answers (M367) |

---

## Why Native VXLAN (Not Flannel/Calico)

### No external daemon

Flannel and Calico each run their own daemon on every node, watching their own state store (etcd or a custom datastore). This creates a dual-authority problem: two systems managing overlapping network state. When Flannel's flanneld and CCattler's agent both believe they own the VXLAN interface, conflicts are inevitable.

CCattler's VXLAN reconciler is a sub-reconciler inside the existing agent. One daemon, one state store, one reconciliation loop.

### No dual state authority

Flannel stores subnet allocations in its own etcd prefix (`/coreos.com/network/subnets/`). Calico stores IP pools in its own CRDs or etcd prefix. Both require synchronization with CCattler's fact store. Any desync (network partition, restart ordering) causes split-brain networking.

CCattler stores subnet allocations as facts (`network/node/{node-id}/subnet`). The VXLAN reconciler reads these facts directly. Single source of truth.

### Fits the fact-based model

The VXLAN reconciler follows the same pattern as every other CCattler reconciler:

1. Read facts (subnets, peer addresses)
2. Compute desired state (routes, FDB entries, VXLAN interface)
3. Ensure desired state matches reality (idempotent `ip route replace`, `bridge fdb replace`)
4. Report observed state back to the store

No imperative API calls, no event-driven callbacks, no external watch loops. Just `reconcile(facts) -> []changes`.

### Minimal code surface

The VXLAN reconciler is approximately 200 lines of Go -- interface creation, route programming, FDB management, and cleanup. Flannel is 15,000+ lines. Calico is 100,000+ lines. For a single-overlay use case (VXLAN with static routes), the native implementation is simpler to audit, debug, and maintain.
