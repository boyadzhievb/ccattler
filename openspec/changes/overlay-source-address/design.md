# Design

## Context

See proposal.md for the motivation. The interface, its routes and its place in the agent's network pass: [NETWORK_GRAPH.md](../../../design/graphs/NETWORK_GRAPH.md) section 7 and
[networking.md](../../../design/networking.md). This change alters Flow 7 (container network and addresses) in [runtime-invariant-flows.md](../../../design/runtime-invariant-flows.md).

Three places choose a source address when a packet goes into the tunnel, and none names one:

1. **The node's own connections:** the kernel takes it from the route; without `src` there and without an address on `cca-vxlan0`, from the first interface with a global address.
2. **Service addresses:** our masquerade rule (`ct status dnat masquerade`, or its iptables form) asks for an address of the outgoing interface. It does not look at the route's `src`.
3. **Containers:** the bridge plugin's masquerade rule for each container (`ipMasq`) covers everything outside the node's own subnet, so also containers on other nodes. It chooses like 2.

### Measured, 2026-12-29

Two simulated nodes in network namespaces, kernel 6.12, real tools, masquerade rules like ours and the plugin's. The value is the client address the remote container sees; `-` is no answer.
nftables and iptables gave the same in every row. Scripts and output: `~/ccattler-handoff/m375-2026-12-29/`. No agent and no eBPF was part of it.

| Node | Variant | node, direct | node, service address | container, direct | container, service address |
|---|---|---|---|---|---|
| no extra address | today | 192.168.50.1 | 192.168.50.1 | 192.168.50.1 | 192.168.50.1 |
| `10.9.9.1` on `lo` | today | - | - | - | - |
| | `src` in the route | 192.168.50.1 | - | - | - |
| | **address on `cca-vxlan0`** | 10.100.1.0 | 10.100.1.0 | 10.100.1.0 | 10.100.1.0 |
| other address on an earlier card | today | - | - | - | - |
| | `src` in the route | 192.168.50.1 | - | - | - |
| | **address on `cca-vxlan0`** | 10.100.1.0 | 10.100.1.0 | 10.100.1.0 | 10.100.1.0 |

Also measured:

- The other node needs no change: it had no tunnel address in any run.
- With `rp_filter` 1 on the other node, today and `src` get no answer; the tunnel address does. The agent switches `rp_filter` off today; that stays.
- When the **last** IPv4 address is removed from the interface, the kernel removes its routes too. Removing one of two does not.
- Kernels before 5.14 treat the first address of a subnet as a broadcast address. With such a route added by hand, before or after the address, all four connections were answered. No such kernel was run.

## Goals / Non-Goals

**Goals:** one source address that all three places choose by themselves; no firewall rule of ours or of the plugin changes.

**Non-Goals:** the source address towards machines outside the cluster; whether traffic between containers should be masqueraded at all.

## Decisions

### D1: An address on `cca-vxlan0`, the first of the node's subnet, as /32
All three places prefer an address of the outgoing interface, also the plugin's rules, which are not ours. The other nodes already route the whole subnet here, and use this very address as the gateway to this node.
host-local never gives it to a container. As /32 it adds no route that competes with the bridge's.

- *Rejected, `src` in the route:* repairs one of three, see the table.
- *Rejected, the node's address again on `cca-vxlan0`:* two interfaces then have it, and `detectPhysicalInterfaceForAddress` and the eBPF plane look for the physical card by exactly this address.
- *Rejected, `snat to` in our rule:* the plugin's rules and the node's own connections stay wrong.
- *Rejected, the bridge's address `.1`:* on two interfaces, and `cca0` exists only after the first container.
- *Rejected, documentation only:* anycast and several cards are normal on servers, and nothing in the symptom points to the cause.

### D2: Checked on every pass, new before old
`Reconcile` compares the interface's IPv4 addresses with the wanted one, after the MAC and MTU repair and before the routes. A missing address is added **first**, others are removed **afterwards**, so the interface is
never without one and keeps its routes. The routes are programmed after that in the same pass, which also restores those lost with an address that somebody removed. Reading needs no command when nothing is wrong.
IPv6 link-local addresses are left alone. The interface is ours, so any other IPv4 address on it is a leftover, as on `cca0` (M222).

### D3: The subnet is the one the agent's containers use
The reconciler remembers the subnet that `AwaitSubnet` returned at the agent's start; the container network is made from the same value. It does not follow the fact while running, as the container network does not
either. In production it is always known before the first pass; if not, the pass fails.

### D4: nerdctl's network comes first
nerdctl's `network create` compares the wanted subnet with the addresses of all interfaces and refuses an overlap, and a /32 inside the subnet is one (`pkg/netutil/netutil.go`, `subnet.IntersectsWithNetworks`; read,
not run). Since M372 the tunnel is set up before the first instance, and the network is created with the first instance: a new node could then never start a container.

- The nerdctl runtime offers "make sure that the network exists", which it has already, to the network setup. The setup calls it before D2 until it has succeeded once. Runtimes without such a need do not offer it.
- If the network is missing and an agent that was killed has left the address, the address is removed first. Only then is the interface without one; there are no containers of this network at that moment.
- The call has a time limit, so a hanging nerdctl fails the pass and does not hold it.
- With containerd, the default of `cca agent`, none of this happens: the bridge plugin looks only at its own bridge.

### D5: The testbed check
`deploy-run:extra-node-address`, in the node-failure group: adds a documentation address (`192.0.2.77/32`) to `lo` of worker-1, then asks a whoami container on another node by its own address and through the service
address, from the node and from a container on it, compares the client address whoami reports, and removes the address again in every case, also when the check fails. No agent restart, so the group gets little longer.

## Failure cases

| Case | What happens |
|---|---|
| The address cannot be set | The pass fails with the reason, routes are programmed as today; until a first success init steps wait (M372) |
| Somebody removes the address | Routes go with it; the next pass (1 s) restores both |
| Agent killed | The interface with its address stays, traffic goes on; the next agent finds it right |
| Agent stopped | The interface is removed as a whole, as today |
| Node's subnet changed | New address first, then the old one is removed |
| nerdctl's network cannot be created | Address not set, pass fails with the reason, tried again |
| Another interface has the same address | Not checked; the subnet belongs to the cluster by configuration |

**Store:** no key is written. Read: `network/node/{id}/subnet`, whose only writer is the node's own agent (compare-and-swap at allocation). Facts written per cycle: 0.

## Risks / Trade-offs

- **Applications that allow clients by node address** refuse them after the upgrade → changelog, `upgrading.md` and troubleshooting name the change and the range to allow. All connections from one node still look like
  one client, as today.
- **Host firewall:** answers arrive on `cca-vxlan0` instead of the physical card. They belong to known connections, which ufw and firewalld let in; the printed ufw rules already name the interface → checked on cca-iso
  with ufw.
- **eBPF** was not part of the measurement. From the code: its source rewriting works on the physical card only, where tunnel packets already have the node's outer address → checked on cca-iso.
- **`cca init` on a machine with a running agent** finds one more local address when it lists them; it finds the bridge's `.1` there today.

## Migration Plan

An upgrade restarts the agent, which removes and creates the interface as at every restart. Nodes in any order: an old node answers a new one, since it routes the subnet already. After `kill -9` the new agent adds the
address to the existing interface; connections that exist should keep their source (not measured, task 3.2). Rollback: the newer agent removes the interface when it stops, and the older one creates it without an address.
After a `kill -9` the older agent takes the interface over with its address, which does no harm with containerd; with nerdctl the network exists by then.

## Decisions of the user

Decided on 2026-12-29. The implementation itself is not approved yet.

1. **The changed client address** (D1): accepted as described, named in the changelog and `upgrading.md`.
2. **nerdctl** (D4): in this milestone, as proposed. Without D4 the change would break new nodes with the nerdctl runtime in VXLAN mode.
