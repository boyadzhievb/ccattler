# Proposal

## Why

Milestone **M278 — A Moved Instance Keeps the Source's IP When Its Own IP Is Unknown** (bug, found in the M267
round-9 review on 2026-11-24; rechecked in today's code on 2026-12-02; next in the bugs-first queue).

An agent's state publish puts `observed/instance/{id}/ip` only when it resolved an IP
(`instanceIdentityChanges`, agent/agent.go:2244). `resolvePublishedContainerIP` (agent/agent.go:2293) returns no IP
when the network provider fails to allocate, or when the runtime gives an invalid IP. Nothing deletes the old value.

After a move, the source only sets `state = pending` (`markMovedInstancePending`, agent/agent.go:1156) and leaves
`ip` in place. If the target then resolves no IP, it publishes `running` with node = target while `ip` still holds
the **source's** IP. The data plane (agent/dataplane.go:452, :475), probes (agent/probes.go:145, :549) and
`cca status` (api/status.go:610) read that IP, so traffic and probes go to the source's address. This breaks the
M267 rule that state, node and IP are never split (instance-rebalancing spec; Flow 35).

It is rare in production (nerdctl normally gives an IP), but a failed IP allocation is enough.

## What Changes

- **Every state publish states the IP it has:**
  - a resolved IP is put, as today;
  - no resolved IP **deletes** `observed/instance/{id}/ip`, in the same guarded transaction as the state;
  - `network/allocation/{id}` is put only with a network-provider IP, as today, and is otherwise deleted in the same
    transaction. Its only other writers delete it (the source's cleanup keeps it while placed elsewhere; the GC and
    `/api/gc` delete it), and no production code reads it.
- A delete of a key that does not exist is already dropped (`dropNoOpChanges`, M266), so a publish that had no IP
  before writes nothing more.
- **Option rejected: "never publish `running` without an IP".** The process runtime reports no IP at all
  (runtime/process.go:185), so its instances would never be `running`.
- **Spec `instance-rebalancing`:** a new requirement, "A state publish never keeps another node's IP".
- **Docs:** Flow 35 and INSTANCE_LIFECYCLE_GRAPH.md (the publish's identity facts).
- **Out of scope:** how a running instance without an IP is shown or served (the endpoint controller already falls
  back to the node's address and host ports, controllers/endpoint.go:131-163); the
  network provider's allocation failures themselves; the source keeping `ip` while `pending` (the target's publish
  now replaces or removes it, and `pending` has no endpoint).

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `instance-rebalancing`: adds "A state publish never keeps another node's IP".

## Impact

- `agent/agent.go` (`instanceIdentityChanges`), tests in `agent/`, design/runtime-invariant-flows.md (Flow 35),
  design/graphs/INSTANCE_LIFECYCLE_GRAPH.md.
- No store key, API or CLI change. The publish transaction carries at most the same number of identity operations
  (each of `ip` and `network/allocation` is either put or deleted), so the 100-operation budget is unchanged.

## Proof

- **Tests that fail first:**
  - a new "move target, no IP" scenario in `TestPublishRuleHoldsWhenAnyWriteFails` (agent/instance_write_audit_test.go:653):
    the source left `ip` and `network/allocation`, the target's allocation fails; the rule "running on the target
    never beside another node's IP" fails today;
  - a unit test of the publish without an IP on an instance that never had one: no extra write (M266).
- **Runs:** the next push E2E run and a full Deploy Testbed run (the M267 rebalance and churn checks run in it).
- **Review:** `code-reviewer` (correctness and patterns). No `security-audit`: no auth, secret or network-facing
  change. At most two rounds.
