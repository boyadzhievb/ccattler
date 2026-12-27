# Networking

Service networking in CCattler is built on derived facts — endpoints are computed from running instances, not manually managed. When instances move, endpoints update automatically.

## Endpoints as derived facts

The endpoint controller watches for running, healthy instances and creates endpoint facts:

```
service web, instances 3, expose 8080
  →
endpoint(web) = {10.0.1.4:8080, 10.0.2.8:8080, 10.0.3.2:8080}
```

Instance disappears → endpoint set updates automatically. No manual service registration.

## Service VIPs

Each service with an exposed port gets a virtual IP. VIPs are stable across instance changes — clients connect to the VIP and traffic is distributed to healthy backends.

The addresses come from the range given with `--vip-cidr` (default `10.200.0.0/24`). Every address in it can be used except the first and the last, and addresses of deleted services are used again. A service keeps its address as long as it exists, also if you change `--vip-cidr`. When no address is free, the new service gets none and `cca get networking` says why; see [Troubleshooting](../operations/troubleshooting.md#a-service-has-no-address).

## DNS resolution

CCattler runs a DNS server (enabled with `cca server --dns`) that resolves service names:

```bash
dig web.cca.local @localhost -p 15353
# Returns: 10.200.0.1 (the service VIP)
```

Any service name resolves to its VIP. No service mesh sidecar needed.

## HTTP reverse proxy

Each agent runs an HTTP reverse proxy (enabled with `cca agent --proxy`) that routes by Host header:

```bash
curl -H "Host: web" http://node-address:80
```

The proxy performs round-robin load balancing across healthy backends. When instances are added or removed, the backend pool updates automatically.

## Cross-host networking

For multi-node clusters, the endpoint controller resolves backend addresses differently depending on where the instance runs:

| Instance location | Backend address |
|---|---|
| Local (same node) | Container IP:port |
| Remote (different node) | Node advertise address + host port mapping |

The `--advertise-address` flag on the agent publishes the node's LAN IP for cross-host resolution.

## VIP data plane

The data plane translates service VIPs into real backend addresses on each node. CCattler uses a **pluggable `DataPlaneProvider` interface** — the agent calls `ReconcileVIPDataPlane()` on every reconciliation cycle, and the provider programs the forwarding rules.

### Current implementation: iptables

The iptables provider uses DNAT rules that choose a backend at random (via the `statistic` module); nftables
(`numgen random`) and eBPF choose the same way:

```
VIP 10.200.0.1:80 → DNAT to:
  10.100.1.5:8080 (33%)
  10.100.2.8:8080 (33%)
  10.100.3.2:8080 (34%)
```

Each new connection gets one backend, every backend equally likely, however much or little traffic there is. The
connection stays with it, also while the agent writes the rules again. Connections are not taken strictly in turn, so
a few in a row can reach the same backend.

Per-service iptables chains (`CCA-S-*`, and `CCA-R-*` for sticky gate routes) are managed by the agent. iptables allows 28 characters for a chain name, so the name is a hash of the service or gate name (nftables chains are named the same way); see [Troubleshooting](../operations/troubleshooting.md#finding-a-service-s-iptables-chain). A `cca-vip0` dummy interface holds VIP addresses.

The agent replaces each chain in one step (`iptables-restore --noflush`), so a new connection never meets an empty or
half-written chain.

Every pass also checks the rules that all services share (the `CCA_SERVICES` chain, the jumps to it, the masquerade and
the rules that keep containers from etcd) and adds any that are missing, for example after `iptables -F`. A pass that
cannot check or add one of them fails.

With nftables the agent keeps its table and rewrites the content in one transaction, so connections made at that
moment are not refused. Only the first pass of an agent, and a repair after something else changed the rules so that the
rewrite is refused, replace the whole table; a connection made at that very moment can be refused.

**Source-ip sticky gates with nftables.** The instance follows from a hash of the client's address, the same on every
node. A client stays while the gate has the same number of instances; adding or removing one can move clients.

**What a source-ip sticky gate remembers (iptables).** The kernel module `xt_recent` keeps one list of clients for
each instance of the gate. A client is remembered for 30 minutes from its first connection, not from its latest one.
A list holds 100 clients with the module's default (`ip_list_tot`); when another client is placed on that instance,
the one added longest ago is forgotten and its next connection is placed at random again.

**Scale characteristics:** iptables rules grow linearly with service count — each service adds one chain with N rules (one per backend). This is the same approach Kubernetes' kube-proxy uses in iptables mode. At tens of services it's fine; at hundreds, the linear chain walk on every packet becomes a bottleneck.

### How other systems solve this

| System | Data plane | Lookup | Scaling |
|---|---|---|---|
| kube-proxy (iptables) | iptables DNAT chains | Linear chain walk | ~11 rules per service |
| kube-proxy (IPVS) | IPVS kernel module | Hash table | O(1) per lookup |
| Cilium | eBPF programs + maps | Hash map in kernel | O(1) per lookup, flat iptables |
| **CCattler (current)** | iptables DNAT chains | Linear chain walk | ~N rules per service |
| **CCattler (planned)** | eBPF programs + maps | Hash map in kernel | O(1) per lookup |

### Future: eBPF data plane

The `DataPlaneProvider` interface was designed to support alternative backends. An eBPF implementation would replace iptables DNAT with kernel-space hash map lookups, achieving O(1) per-connection overhead regardless of service count.

#### Architecture

```
Agent reconciliation loop
        │
        ▼
  EbpfDataPlaneProvider (Go)
        │
        ├── cilium/ebpf library (bpf2go)
        │       │
        │       ├── Compile BPF C → bytecode (build time)
        │       └── Load program + populate maps (runtime)
        │
        └── BPF hash maps
                │
                ├── vip_backends: VIP:port → backend list
                └── conntrack: 5-tuple → NAT state
```

#### Components

| Component | Language | Estimated size | Description |
|---|---|---|---|
| BPF DNAT program | C | ~200-400 lines | XDP or TC hook, hash map lookup, packet rewrite |
| Go loader | Go | ~300-500 lines | `cilium/ebpf` bpf2go, map CRUD, attach/detach |
| `EbpfDataPlaneProvider` | Go | ~200 lines | Implements `ReconcileVIPDataPlane` / `Cleanup` |
| Conntrack | C | ~200 lines | Return-path reverse NAT via BPF map or kernel conntrack |

#### Key design decisions

- **TC ingress vs XDP**: TC hook runs after kernel conntrack, so return traffic is handled automatically. XDP is faster but requires BPF-side conntrack. TC is the safer first choice.
- **Conntrack strategy**: piggyback on kernel conntrack (TC attachment) rather than building BPF-side state tracking. Simpler, battle-tested, gives up ~10% of XDP's throughput advantage.
- **Map population**: the Go provider writes backend lists into BPF maps on each `ReconcileVIPDataPlane` call. The BPF program only reads maps — no kernel-side service discovery.

#### Requirements

- Linux kernel 5.10+ (BTF, CO-RE, ring buffer support)
- `cilium/ebpf` Go library for compilation and loading
- No changes to endpoint controller, DNS, proxy, or network policies
- Fallback: iptables provider remains the default for older kernels

#### Known challenges

- **Verifier constraints**: bounded loops, NULL-checked map lookups, bitwise AND for buffer bounds
- **Edge cases**: fragmented packets, ICMP, UDP, hairpin traffic (same-node backend), health check probes hitting the VIP
- **Testing**: network namespaces + veth pairs for unit tests, `BPF_PROG_TEST_RUN` for BPF program validation

## Identity-based network policies

Network policies reference service identities, not IP addresses or label selectors:

```hcl
network {
    allow web -> checkout port 443
    allow checkout -> database port 5432
    deny web -> database
}
```

When instances move between nodes, the policies don't change — only the derived firewall rules change. Every workload gets a SPIFFE identity (`spiffe://ccattler/payments/database`), and mTLS between services is automatic.
