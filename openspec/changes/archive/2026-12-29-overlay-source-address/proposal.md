# Proposal

## Why

Milestone M375 (product bug, found 2026-12-27 on cca-iso during M373's checks; older than M373). A node with an additional global address on its loopback interface gets no answer from containers on other nodes.
The tunnel interface `cca-vxlan0` has no address of its own, so the kernel takes the source address from another interface: the first one it finds, `lo` before the network card. The other node does not know that
address and cannot answer.

**It is wider than filed.** Measured on 2026-12-29 with two simulated nodes on this workstation (kernel 6.12, real `ip`, `nft` and `iptables`; design, "Measured"):

- Not only the node itself is cut off. **Containers** on it are too, to containers on other nodes directly and through a service address, because their traffic is masqueraded with the same wrong address.
- An address on `lo` is not needed. A second network card that the kernel lists **before** the one with the node's address has the same effect.
- The fix that the milestone text names first, `src` in the route, repairs only the node's own direct connections. Masquerading does not look at the route's source.

**Who is affected:** in VXLAN mode, servers with a loopback address for routing protocols, anycast or a load balancer, and servers with several network cards, depending on their order. Traffic within one node and to
machines outside the cluster is not affected by this.

## What Changes

- **`cca-vxlan0` gets an address:** the first address of the node's container subnet, as a single address (`10.100.3.0/32` for `10.100.3.0/24`). The kernel then uses it for everything the node sends into the
  tunnel. No container ever has this address, and every other node already has a route to it. Flannel does the same.
- The agent checks the address on every pass, like the interface's MAC address and MTU, and restores it.
- With the nerdctl runtime, the agent creates nerdctl's network **before** it sets the address. nerdctl refuses a subnet in which any interface has an address, so a new node could otherwise not start a container.
- **Changed behaviour:** a container that is reached from another node, directly or through a service address, sees that node's tunnel address (`10.100.3.0`) as the client, no longer the node's own address
  (`192.168.1.13`). An application that allows clients by node address has to allow the cluster's container range instead. This goes into the changelog and `upgrading.md`.
- The answer to such a connection now goes back through the tunnel. Today it leaves the other node directly on the physical network, with a container's address as its source.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `node-network`: which source address a node uses towards containers on other nodes, and what holds when that address is missing or wrong.

## Impact

- Code: `agent/vxlan.go`; `runtime/container.go` and the agent's start for nerdctl's network. No new command, option, fact or store key.
- Tests: `agent/`, `runtime/`, one new testbed check in the node-failure group.
- Upgrade: none by hand, nodes in any order (design, "Migration Plan").
- Documents: `design/networking.md` still says that `cca-vxlan0` has the address `.1`, which has not been so for a long time.

**Compared with others:** Flannel gives `flannel.1` the first address of the node's subnet as `/32`, for this reason. Calico gives its VXLAN interface an address from the pod range. AWS's VPC plugin has no tunnel and
translates to the node's address explicitly. None leaves the choice to the kernel.

## Out of scope

- **M376**, the masquerade rules that are lost with a firewall flush. If M376 replaces the plugin's rules by our own, this address is still needed for the node's own connections.
- Showing a container the real address of a container on another node (no masquerading inside the cluster). It would be a feature with its own effects on network policy.
- The `local` network mode, IPv6, and the order in which the kernel chooses for other interfaces.

## Proven done by

- The tests named in the spec, those for new behaviour recorded failing on the present code first.
- On cca-iso, old and new build: an extra address on `lo`, and one on an earlier network card, with nftables, iptables and eBPF; an upgrade node by node under constant requests; a new node with the nerdctl runtime.
- The new testbed check `deploy-run:extra-node-address`, shown failing with the build before this change.
- `code-reviewer` (correctness, then patterns with data structures and algorithms) and `security-audit`, because the change concerns the node's network.
- The Test workflow and a full Deploy Testbed run on the same commit, started by the user.
