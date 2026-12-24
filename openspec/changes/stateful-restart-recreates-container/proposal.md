# Proposal

## Why

Milestone M339 (product bug, found 2026-12-20 in M336). `cca restart redis-0` reports a restart, but the old container
keeps running. The same happens to the first instance in `cca rollout restart` of a stateful service. A user who restarts a
database to clear a fault gets the same process back, shown as `running`.

The cause: a stateful instance keeps its ID. The API writes `stopped`, the instance controller re-creates the same ID as
`pending` at once, and the agent, which looks every second, usually never sees `stopped`. It finds the ID placed and its
container running, and adopts it. Only another image makes the agent replace the container (M241).

M339 blocks the closing runs of M336, M341, M335 and M317: their volume check requires a really re-created Redis container.

## What Changes

- A re-created instance ID gets a number that grows with every re-creation (its *incarnation*). The agent records which one
  it started, and replaces a running container that belongs to an earlier one.
- The agent cannot publish `running`, a probe result or another fact of the old container for the new incarnation.
- `cca restart` and the stateful part of `cca rollout restart` therefore always end with a new container: same instance ID,
  same node, same volumes and data, startup and readiness probes run again.
- No new command, flag or API field.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `instance-restart`: re-creating an instance ID replaces its container, also on an unchanged image.

## Impact

- Code: `controllers/instance.go`, `controllers/instance_incarnation.go`, `agent/agent.go`, `agent/placement_guard.go`,
  `agent/crash_loop_backoff.go`, `types/keys_instance.go`.
- Two new store keys: `derived/instance/{id}/incarnation` and `observed/instance/{id}/incarnation`.
- Stateless and per-node services: unchanged, because their replacements get new IDs.
- Docs: a new flow in design/runtime-invariant-flows.md, etcd-schema.md, INSTANCE_LIFECYCLE_GRAPH.md.

**Compared with others:** a Kubernetes StatefulSet pod keeps its name but gets a new UID, and the kubelet acts on the UID. A
Nomad job restart creates a new allocation or restarts the task explicitly. Both separate the name from the identity of one
run; the incarnation does the same here.

## Out of scope

- **`cca rollout restart` is not rolling:** it marks all instances of a service as stopped at once, stateless ones too
  (`handleRolloutRestart`, api/server.go). By code reading, a service with several instances is down during it. M339 does not
  change the order or number of instances restarted. Proposed as a separate milestone.
- A startup probe that does not run again after an agent restart or a crash (M347): no re-creation happens there.
- Per-ordinal volume records (M340).

## Proven done by

- The tests named in the spec, recorded failing first.
- cca-iso: `cca restart redis-0` and `cca rollout restart redis` with a marker file on the volume: other container, same ID,
  same volume, data kept, ready again.
- One full Deploy Testbed run, including `deploy-run:volume-survives-recreation`.
