# Proposal

## Why

Milestone M376 (product bug, found 2026-12-27, measured 2026-12-30). When all firewall rules of a node are flushed, its running containers can no longer reach machines outside the cluster until they are started again.
Services recover within seconds, so nobody expects this part to stay broken.

Measured on cca-iso, the same on all three nodes (eBPF, nftables, iptables):

| | Reaches a machine outside | A container on another node sees |
|---|---|---|
| before the flush | yes | the node's tunnel address, `10.100.1.0` |
| 5 s and 25 s after it | **no** | the container's own address |
| after the agent was killed and came back | **no** | the container's own address |
| with one rule for the node's subnet, added by hand | yes | the node's tunnel address |

The container network plugin writes one masquerade rule per container, once, when the container starts. Nothing checks it afterwards.

## What Changes

- **The agent keeps one masquerade rule of its own for the node's container subnet.** A check of its own, once a second, restores it, with every data plane. Containers are not restarted for it.
- **The plugin's rules stay.** The new rule supplements them and gives the same result; CCattler does not restore, change or remove them for this.
- **The traffic looks as before the flush.** Outside machines see the node's address, containers on other nodes see the tunnel address. Traffic within the node's subnet and multicast keep the container's address.
- **The rule goes where the plugin writes its rules**, decided by what is usable and in use, not by which program is installed. If that cannot be told, nothing is written and the problem is reported.
- **A problem is visible:** in the agent's log and in `cca describe node`. It is retried on every pass and does not hold up starting containers, because the plugin writes a rule of its own for each container it
  starts.

### Out of scope

- Restoring the plugin's own rules, among them those for host ports.
- Connections that began while the rule was missing (see Risks in design.md).
- Speeding up the iptables pass (M380), the need-to-frag problem (M355) and egress policy (M187).
- M379's full Deploy Testbed run on `d6401ad1`. It is a separate gate of M379.

## How others solve it

| System | Approach |
|---|---|
| Flannel (`--ip-masq`) | One set of rules per node for the pod network, checked and restored periodically |
| kube-proxy | Own chains, synced periodically; covers service traffic, not a pod's own way out |
| Calico (`natOutgoing`) | One rule per node for the address pool, kept by its agent, which resyncs its tables |
| ip-masq-agent | One own chain per node with a list of excluded ranges, rewritten every minute |
| CNI bridge plugin (`ipMasq`), used by CCattler today | One rule per container, written once, never checked |

From memory of these projects, not checked again for this proposal. This change follows the first four: one rule per node, owned and repeatedly checked by the node's agent.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `node-network`: a node keeps its containers' way out, and its source addresses, after its firewall was flushed.
- `container-network` (user, 2026-12-31): a release also removes the instance's rules from the iptables variant not in use.

## Impact

- **Agent:** a new loop beside that of the data plane and the tunnel; one step at the end of an orderly stop.
- **Machine:** one chain `CCA_EGRESS` and its jump in the iptables `nat` table, or one nftables table `ip cca_egress`. The Ansible cleanup and reset roles learn the nftables table.
- **Store:** one new fact per node, only while there is a problem: `observed/node/{id}/container_egress`.
- **CLI and API:** one new field in `cca describe node`. No new flag.
- **Upgrade and rollback:** no order between nodes. An older agent ignores the rule, which stays harmless.

## How it is proven done

- Go tests with the real tools in private network namespaces: nftables, iptables on nf_tables and iptables-legacy. Those for the missing behaviour are recorded failing first.
- On cca-iso, for eBPF, nftables and iptables each: a full flush, and a full flush followed by `kill -9` and restart of the agent. Checked each time: the outside connection, the address another node sees, the
  address on the same node, multicast.
- A new testbed check `deploy-run:egress-after-flush`, recorded failing with the build before this change.
- Closing run: a full Deploy Testbed run on M376's own commit.
