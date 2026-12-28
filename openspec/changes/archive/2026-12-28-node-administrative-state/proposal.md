# Proposal

## Why

Milestone M370 (product bug, found 2026-12-26 with M368, older than it). A node that was drained or disabled is available again as soon as its agent restarts. Seen on cca-iso:

| What happened, nobody ran `cca enable-node` | Result |
|---|---|
| disabled, machine rebooted | `alive` |
| disabled, agent restarted | `alive` 6 s later |
| drained, agent restarted | `alive`; both evicted instances ran again, and a new instance was placed there |
| disabled, agent silent for 45 s | still `disabled`, its instances still count as running: the failure is hidden (M366) |

The cause is one fact for two questions. `observed/node/{id}/state` says whether the node reports **and** whether an administrator took it out, so whoever writes "it reports" ends the other. The agent may write this fact, too.

## What Changes

- The administrator's decision is stored in a fact of its own, which only the API writes. `observed/node/{id}/state` says only `alive` or `unreachable`.
- **A drained or disabled node stays so across an agent restart, a reboot and any loss and return of its heartbeat. Only `cca enable-node` makes it available for new placements.**
- A drained or disabled node that dies is marked `unreachable` like any other, and its stateless instances are replaced (this is M366).
- `cca drain`, `disable-node` and `enable-node` write in one transaction and report an error when it fails. `enable-node` no longer makes an unreachable node `alive`.
- `cca get nodes` shows both, for example `alive, disabled`.
- Disabling a node no longer stops an instance of a per-node service on another, healthy node (found with this proposal).

## Capabilities

### New Capabilities

- `node-administration`: what taking a node out of use means, how long it lasts and what ends it.

### Modified Capabilities

None. The requirement of M368 ("Enabling a node ends its drain") stays; the drain controller reads the new fact.

## Impact

- Code: `types/` (key, one rule for "may get placements"), `api/server.go`, `cmd/cca/command_agent.go`, `agent/telemetry.go`, node-failure, drain, intent, instance, storage, cluster-autoscale and cloud controllers, scheduler, controller runner (preconditions), `security/secret_delivery.go`, `security/node_reports.go`, status output.
- **Upgrade:** the server converts nodes that are `disabled` or `draining` in the old fact before its controllers start. Servers first, then agents: with an old server, a restarted agent still ends a disable.
- **Behaviour change:** after a reboot of a disabled machine its instances with secrets wait until the node is enabled, because secrets are not delivered to a disabled node. This holds today; the reboot hid it.
- **Rollback:** the earlier version does not know the new fact, so every node is available again. Disable them again after it.

**Compared with others:** Kubernetes stores it in the desired part of the node (`spec.unschedulable`), apart from the `Ready` condition the kubelet reports. Nomad has the node's `SchedulingEligibility` beside its `Status`, and a client that registers again keeps it. Neither lets a restart end it.

## Out of scope

- Confirming the loss of a node (M356 D9). It uses the same place (`desired/node/{id}/`) and the same preconditions; this change comes first.
- Moving stateful instances off a drained node; a time limit for a drain; forgetting a node.
- An agent that ends before its first heartbeat (M363), an agent blocked by an init step (M359).

## Proven done by

- The tests named in the spec, recorded failing first.
- cca-iso: agent restart, silence of 45 s and full reboot, each for a disabled and a drained node.
- A check in the Deploy Testbed that restarts the agent of a disabled node.
- Correctness and patterns reviews, and `security-audit` (who may write the fact, secret delivery).
