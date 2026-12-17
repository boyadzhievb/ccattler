# Proposal

Milestone: **M320 — A Volume Recorded as Attached to No Node Is Never Usable Again** (bug, milestones.md Phase 320).
Scope decided with the user on 2026-12-17 (D1–D4, recorded in design.md).

## Why

The agent saves an exclusive volume's attachment as up to eight separate store writes, the state before the node
(types/codec.go:490–525). A failed write or an agent stop between them leaves the volume `attached` to no node. The
agent then waits for it forever (agent/agent.go:1954), the storage controller skips it (controllers/storage.go:324),
and the instance stays `pending` until someone repairs the store by hand.

The same write has a second gap, which can lose data:
- The home node of a node-local volume is saved after the record, in a write whose error is only logged
  (agent/agent.go:2006–2008, :2047–2049), and nothing ever saves it again.
- Without a home node, nothing pins the volume to the node that holds its data. When that node becomes unreachable,
  the storage controller migrates the volume, the scheduler may place the instance on another node, and that node's
  agent mounts a new empty directory. The service then runs on empty data (Flow 26's problem, back through a gap).

Guiding principle (user, 2026-12-17): when attachment ownership or persistence metadata is uncertain, CCattler keeps
a workload unavailable rather than silently starting it against an empty local directory.

## What Changes

- **One write per attachment record.** The agent saves the whole record in one store transaction: the state, node,
  instance, host path, size, usage, home node and the new locality fact. The migration source is deleted in the same
  transaction. The transaction succeeds only if no key of the record has changed since the agent read it, absent keys
  included, and only while the instance is still placed on this node. A losing agent reads the record again in its
  next cycle.
- **Detach is one write too.** Its meaning is unchanged: unconditional, state `available`. The stale-detach problem
  stays with M326.
- **Unfinished attachments are recovered.** A record that says `attached` but names no node is attached again by the
  agent the instance is placed on, under the same checks. A failed read stays an error and never counts as "no node".
- **The home node is always known or conservatively assumed.**
  - The attachment transaction records the home node of a node-local volume.
  - When an agent finds its own attached volume without a home node, it records one with a conditional write.
  - Until then, the last recorded node (else the migration source) counts as the volume's home, everywhere it matters:
    - the agent on any other node refuses to attach the volume and says where the data is;
    - the storage controller does not migrate the volume away from an unreachable node;
    - the scheduler pins the instance to that node, or leaves it unplaced with `volume_home_node_unavailable`.
- **New fact `observed/volume/{name}/locality`** (`node` or `network`). The attach records it from the storage
  provider. It lets the controller and the scheduler keep migrating network exclusive volumes (the simulator behind
  `cca storage-demo`) while treating a record without it (written before this change) as node-local.
- **M316 scenarios rewritten (D3):** the separate host-path-write and record-write failure scenarios become one: a
  failed attachment transaction saves nothing, the instance does not start, and a later cycle retries.

## Capabilities

### New Capabilities
- `volume-attachment`: which node may claim an exclusive volume, how its attachment and home node are recorded, and
  when the volume may move to another node.

### Modified Capabilities
- `persistent-volumes`: the requirement "An interrupted exclusive attach is repaired" is replaced by "An exclusive
  attach saves the whole record or nothing and is retried". Its two per-write failure scenarios become one (D3); the
  scenario for a volume attached here without a host path stays.

## How other systems keep an attachment record

| System | Attachment record | Half-written record possible? |
|---|---|---|
| Kubernetes | one VolumeAttachment object (node and attached status together) | no |
| Nomad (CSI) | the volume claim is one Raft entry | no |
| AWS EBS | one attachment record, attaching → attached | no |
| CCattler before M320 | up to eight keys, separate writes | yes |

## Out of scope

- M326: a stopped instance's detach overwriting its replacement's record, and stale instance ownership.
- NFS (shared) volumes and their per-instance attachment facts (Flow 14).
- The storage controller's other logic. Only the migration safeguard for a missing home node is in scope.
- A command to move a node-local volume's data (Flow 26 leaves that to the operator).

## How it is proven done

- The four tests the user asked for (D4), plus the scenario tests in the delta specs:
  - legacy partial-record recovery;
  - atomic write failure;
  - concurrent recovery, run against every store backend including etcd;
  - missing home node: repair, no migration, placement pin.
- The existing migration tests still pass for network volumes, among them the integration test
  `TestVolumeForceDetachOnUnreachableNode`.
- Lint and the unit tests, including the etcd tier.
- Deploy cluster: the existing check `deploy-run:volume-survives-recreation` runs over the new atomic write on real
  etcd. A planted legacy record cannot be reproduced on the testbed without writing raw store keys, which we don't do,
  so that case is proven by the tests above.
- Closing evidence: a full Deploy Testbed run (job summary `full run`), plus the independent reviews from CLAUDE.md.

## Impact

- `types/codec.go` (the record write), a new shared helper in `types` (the volume's effective home node), and the
  locality key in `types/keys_volume.go` and `types/state.go`.
- `agent/agent.go`: attach, recovery, home-node repair, detach.
- `controllers/storage.go`: the migration safeguard.
- `scheduler/scheduler.go`: the home-node pin with its fallback.
- Docs: design/runtime-invariant-flows.md Flows 26 and 40, design/etcd-schema.md (locality key), and the CALL_GRAPH,
  SCHEDULING_GRAPH and BACKUP_GRAPH sections.
- No API, CLI or DSL change. `cca get volumes` is unchanged.
