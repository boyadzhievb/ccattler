# Proposal

## Why

Milestone M384 (product bug, found 2027-01-01 from E2E Cluster Test run 53050042878). When a container calls the address of its own service and the address picks that same container, the call gets no answer. With
three instances about one call in three fails. It can also make any E2E run fail by chance.

There are two causes, and each data plane needs its own fix. Measured on cca-iso (2027-01-01, build 4df2444c8c21, three instances, 16 calls each):

| Node | Calls to the service address without an answer: as it is | with `lo` up | with `hairpin_mode` on (earlier run, build 07987345af67) |
|---|---|---|---|
| eBPF | 5 | 0 | 7 |
| nftables | 3 | 2 | 0 |
| iptables | 1 | 1 | 0 |

- **The loopback interface `lo` is down in every container**, with every data plane (22 of 22 containers looked at). A call to the container's own IP was answered 0 of 16 times with `lo` down and 16 of 16 with `lo` up, on all three
  nodes. eBPF meets this because it rewrites the address while the container connects: the call goes straight to the container's own IP, which Linux sends over `lo`.
- **The bridge does not send a packet back through the port it came from**, because CCattler sets up the bridge plugin without `hairpinMode`. nftables and iptables meet this.

The first cause is wider than the service address: with `lo` down, nothing in a container can reach `127.0.0.1`. That was tried in a private namespace, not yet in a container.

## What Changes

- **`lo` is up in every container's network from the start**, before the container, its init steps or its probes run.
- **The container bridge answers a container that reaches itself** (`hairpinMode` in the bridge plugin's configuration).
- **A start fails with its reason when `lo` cannot be set up**, and leaves no namespace behind.

### Out of scope

- Containers that already run. They get both settings at their next start; an orderly agent restart, and so an upgrade, starts them again (design D4).
- The second sighting in the milestone: connection resets from a service with a plain-HTTP sticky gate on the nftables node. Nothing shows that it has the same cause.
- One source address for all data planes (design D3).
- M383 and M382.

## How others solve it

| System | Loopback | A pod that reaches itself through its service |
|---|---|---|
| Kubernetes with containerd | The runtime runs the CNI `loopback` plugin for every pod | kubelet's former `hairpin-veth` mode; today the network plugin's job (`hairpinMode` of the bridge plugin) |
| Docker | Set up by the runtime in every container | Its userland proxy, or hairpin mode on the bridge ports |
| Cilium (eBPF) | As Kubernetes | Recognises the case and gives the packet a special loopback source address |

From memory of these projects, not checked again for this proposal. This change follows the first row.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `container-network`: a container reaches itself on `127.0.0.1` and on its own IP.
- `service-traffic`: an instance gets an answer from its own service address whichever instance is picked.

## Impact

- **Agent:** `runtime/containerd_netns_linux.go` (namespace creation) and `buildCNIConflist` in `runtime/containerd.go`. No new program is needed on the nodes.
- **Behaviour that changes for workloads:** software that listens on or connects to `127.0.0.1` inside its container starts to work. A probe or a startup script that failed on it before can now succeed.
- **Store, CLI, API, DSL:** nothing.
- **Upgrade and rollback:** no order between nodes. After a rollback, containers started by the older agent have the bug again.

## How it is proven done

- Go tests for the namespace, the plugin configuration and the call itself, recorded failing first.
- On cca-iso, for eBPF, nftables and iptables each: an instance calls its service address until every instance, itself included, has answered; `127.0.0.1` and its own IP answer.
- A new testbed check `deploy-run:service-reaches-itself`, recorded failing with the build before this change.
- Closing run: a full Deploy Testbed run on M384's own commit.
