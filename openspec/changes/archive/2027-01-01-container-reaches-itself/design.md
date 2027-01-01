# Design

## Context

See proposal.md for the problem and the measurements. What shapes the solution:

- The agent makes a new network namespace for every container start, restarts under the same ID included (`createNetworkNamespace`, called through `createNamespaceWithin`). The kernel makes `lo` in it, down.
- The namespace is complete before the container is created in it, so whatever is set there holds for init steps and probes too.
- go-cni runs only the configuration it is given: bridge and portmap. Its loopback network is an option that CCattler does not use. runc sets `lo` up only in a namespace it creates itself, not in one it joins (from memory of runc).
- The nodes have `bridge-nf-call-iptables` on. The service address is then rewritten while the packet is still inside the bridge, and the bridge refuses to send it back through its own port.

**Tried for this proposal** (2027-01-01, d5560, private namespace, kernel 6.12, nftables rules like ours):

- With `lo` down, neither the container's own IP nor `127.0.0.1` answers, with hairpin mode on or off. With `lo` up both answer.
- **Without the module `br_netfilter` the call to the service address is answered even with hairpin mode off.** A test on such a machine passes on today's code and proves nothing.
- The container then sees the bridge's address (`10.9.0.1` there) as the source of its own call.
- The container's IPv6 link-local address stayed valid with hairpin mode turned on before the port came up and after it.

Not tried: the bridge plugin itself with `hairpinMode`, the source address with `br_netfilter` on, UDP, the nerdctl runtime.

## Goals / Non-Goals

**Goals:** a container can always reach itself, by any of its addresses, with every data plane.

**Non-Goals:** repairing namespaces that exist; changes to the eBPF programs or the firewall rules.

Flow altered in `design/runtime-invariant-flows.md`: section 7, "Network IP Allocation and Endpoint Chain", which gets what every container namespace must have.

## Decisions

### D1. The agent sets `lo` up itself, while it makes the namespace

In `unshareAndMount`, on the locked thread, after `unshare` and before the bind mount: read the interface flags of `lo` and write them back with `IFF_UP` (`SIOCGIFFLAGS`, `SIOCSIFFLAGS` from `golang.org/x/sys`, which is a
dependency already). The kernel adds `127.0.0.1/8` and `::1` itself when `lo` comes up.

- Before the mount, so a failure leaves no mounted namespace, and no namespace is ever visible under its name with `lo` down.
- The same step for every caller, without a second place to forget.

*Rejected:* go-cni's `WithLoNetwork`. It needs the `loopback` plugin installed on every node, adds a second network to every setup and release, and so touches M360's reading of attachments and its proof of release. *Rejected:*
running `ip` in the namespace: one more process per start, and a program the start would depend on.

### D2. `hairpinMode: true` in the bridge plugin's configuration

Set in `buildCNIConflist`, for every data plane: the plugin then turns it on for each container's port as it makes it. The data plane can be changed on a node without its containers being made again, so the setting does not depend on it.

*Rejected:* turning `bridge-nf-call-iptables` off. Same-node traffic would no longer pass the NAT hook that the service and egress rules rely on (M376 D1). *Rejected:* `promiscMode` of the bridge: it changes what every container's
port receives, for the same result.

### D3. The source address stays what each data plane gives

With nftables and iptables the container sees the bridge's address, by the rule that exists (`ct status dnat masquerade`), as for a call from any other container of the node through a service address. With eBPF it sees its own IP.
CCattler promises no source address for calls through a service address, and this change does not begin to. The addresses seen are recorded in tasks.md.

### D4. Running containers are not changed

An orderly agent restart stops its containers and starts them again, so an upgrade brings both settings. Only containers that outlive a killed agent keep the old state until their next start.

*Rejected:* repairing them at the agent's start. It would write into namespaces of running workloads, for a state that the next start ends.

## Failure cases

| Case | What happens |
|---|---|
| `lo` cannot be read or set up | The namespace is not mounted, its file is removed, and the start fails with the reason; the usual retry follows |
| The creation takes longer than its limit | As today (`createNamespaceWithin`): the start waits, and a namespace made late is removed |
| The plugin refuses `hairpinMode` or cannot set it | As any failed plugin setup today: the start fails or waits with the plugin's reason, and nothing is left reserved |
| Agent killed between namespace and container | As today: the leftover is released before the next start (M360) |
| Data plane changed on a node | Nothing to do: both settings are the same for all |

## Store

No key is read or written by this change.

## Risks / Trade-offs

- **Workloads change their behaviour when `127.0.0.1` starts to work.** This is the intent, but it can show: a program that fell back to another address may now choose loopback. → The full Deploy Testbed run covers the test workloads; the
  changelog names it.
- **Hairpin mode returns a container's own broadcasts to it**, which can upset IPv6 duplicate address detection. → The link-local address stayed valid in the trial; the contract test with the real plugin checks it again.
- **A test that proves nothing.** → The Go test reads `bridge-nf-call-iptables` in its namespace. Where it is missing or off, the nftables and iptables cases are reported as skipped by name, never as passed. The testbed check covers them.

## Decided by the user (2027-01-01)

1. The `lo` fix is part of M384.
2. D3: the source address of a call to itself stays what each data plane gives.
3. D4: running containers are not repaired; they get both settings at their next start.
4. The proposal is approved for implementation.
