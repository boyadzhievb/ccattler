# Connections are spread over a service's instances at any rate (M373)

## Why

With nftables and iptables a service with little traffic sends nearly every connection to one instance. The rules take
the instances in turn with a counter, and the agent writes the rules anew every second, which sets the counter back.
Measured with real tools, three instances and an agent pass before each of 300 connections: 300, 0 and 0 on both.
nftables does the same in v1.121.1-beta.

E2E run 52145267728 failed at `deploy-run:network-before-init`: the service address never answered from the instance on
the other node. That this fault caused it is **strongly supported, not directly proven**: the run kept no copy of the
firewall rules. M372 stays open until this fix is in, independently verified, and the strict check passes.

## What Changes

- nftables and iptables choose the instance of a new connection at random, each equally likely, as eBPF already does.
  Same measurement with a prototype: 103, 96, 101 (nftables) and 82, 116, 102 (iptables).
- The same for the first choice of a source-ip sticky gate on iptables.
- The instance is chosen once per connection, by its first packet; the kernel's connection tracking keeps it from then on,
  also while the rules are rewritten. Rewriting them every second stays: it repairs rules removed from outside.
- iptables replaces each chain in one step (design D6): sticky clients are remembered through rewrites, and no new
  connection meets an empty or half-written chain. Added after review round 1, approved by the user on 2026-12-27.
- Connections are no longer taken strictly in turn: a few connections in a row can reach the same instance.
- The E2E check `deploy-run:network-before-init` makes up to five connections per round, because one random answer can
  come from the local instance; all rounds share one 15-second deadline. A slow sample added after it fails on the old
  rules every time (design D4). Its 15-second limit and what it requires do not change. When it fails, it now saves the
  firewall rules of the node and which instance answered each request.

Kubernetes does the same: kube-proxy chooses at random with both iptables (`--mode random --probability`) and nftables
(`numgen random`).

**Separate from M372** (user decision 2026-12-27), and ahead of closing it. Proposal approved to be written on
2026-12-27, implementation approved by the user the same day.

**Out of scope:** writing the rules only when something changed (design D2); weights or least-connections; what sticky gates promise; cookie gates,
whose proxy keeps its own turn; the jump order that keeps iptables sticky gates from being reached at the service
address and the limit on cookie gates (both filed in milestones.md).

## Capabilities

### New Capabilities
- `service-traffic`: how new connections to a service address are divided over the service's instances.

### Modified Capabilities

None.

## Impact

`network/nftables_dataplane.go`, `iptables_dataplane.go`, `shadow_dataplane.go` (compares the rule text),
`test/e2e/network_start_checks.sh`, the pages that say "round-robin". No stored facts, no configuration, no API. After
an upgrade the first pass writes the new rules; open connections stay where they are. Proven by the tests named in the
spec, an E2E run (nftables) in which `deploy-run:network-before-init` passes, and the full Deploy Testbed run (eBPF, so
only a guard for this change). iptables is proven with real tools in a namespace and on the cca-iso cluster; no CI run
uses it.
