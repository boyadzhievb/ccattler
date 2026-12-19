# Proposal

Milestone **M326 — A Restarted Instance Leaves Its Volume Marked Available While In Use** (bug fix, milestones.md
Phase 326). The decisions D1–D6 were approved by the user on 2026-12-17, with refinements: a `detaching` state, a
guarded hand-over, scan errors that stop the teardown, no empty-directory claims, and an explicit supersession of
M320's unconditional detach. They are recorded in design.md.

## Why

With start-new-then-stop-old, the replacement of an instance with an exclusive volume often starts on the same node
before the old instance is removed. Two defects then leave the record wrong:
- The replacement finds the volume attached here and skips the attach, so the record keeps the old instance.
- Removing the old instance then writes `available` unconditionally, whatever the record says.

`cca get volumes` shows an in-use volume as available and names a stopped instance. It was found by M316's
`deploy-run:volume-survives-recreation` and seen again in M320's closing run 50039989783 (`redisdata` `available`,
naming the stopped `980a6508c1`).

A third defect makes the outcome depend on timing. The detach finds its volumes through
`observed/instance/{id}/service`, which instance GC can delete first. The detach then writes nothing, and a shared
volume keeps this instance's attachment.

On a network-backed exclusive volume (the simulator provider in production), the wrong `available` would also let
another node claim a volume still in use.

The guarantee this change establishes is: **an instance that no longer has the right to own a volume's attachment
never releases, reassigns or overwrites its record.**

## What Changes

- **D1, a start claims.** An instance starting on the node that holds the attachment claims the record when it
  names another instance or no instance. The claim is M320's attach transaction: record-wide compare with absent keys
  at 0, the placement guard, and a retry from a fresh read.
- **D2, a conditional release.** A stopping instance releases a volume only when the record is attached to this node
  and names it. Otherwise it leaves the record alone.
- **D2, a `detaching` state.** The release goes in this order:
  1. A conditional write sets the new state `detaching`, keeping node and instance.
  2. The container stops.
  3. The provider detaches.
  4. A conditional write sets `available`.

  A crash or a failed detach leaves `detaching`. Other nodes wait on it, and this node's agent retries until the
  release is done. A consumer starting on this node may claim a `detaching` record.
- **D2, hand-over.** When another instance on this node, with a container, declares the volume, the record is handed
  to it without a provider detach. The hand-over transaction also compares that instance's placement and the
  service's volume declaration.
- **D3, found through the records.** The volumes to release or hand over are found by reading the volume records
  (`node` and `instance`, and shared `attachment/{node}/{instance}`). A failed read stops the teardown before
  anything is touched, and the next cycle retries.
- **D4, upgrade repair.** An instance placed on the node that holds the data reclaims a record left by an older
  agent: `available` with node and host path here, or attached here naming an instance no longer placed here. A
  running instance does this once per agent process. It never claims a record attached to another node.
- **No empty-directory claims (D4 restriction).** When the record shows the data on this node, the agent never
  creates the volume's directory: a missing directory keeps the instance waiting. This also applies to the ordinary
  re-attach after a release, which leaves the same record shape. A first provisioning, whose record names no data
  node yet, still creates the directory (review decision 2026-12-17).
- **Unknown states.** An agent waits on any state it does not use, with a reason naming it. Agents of the previous
  release do the same on `detaching`, and a test shows it on the base commit.
- **D5, release clears the instance.** A finished release sets `available`, deletes `instance`, and keeps `node`,
  `mount_path`, `home_node` and `locality`. A hand-over replaces `instance` with the new claimant.
- **D6, one node, not one instance.** persistent-volumes states that an exclusive volume belongs to one node and
  every instance on that node may mount it. Two nodes never hold it at once.
- **The storage controller** treats a `detaching` record like an `attached` one when its node is unreachable. The
  M320 home-node safeguard applies unchanged.
- **Supersedes M320.** The requirement "A detach is saved in one unconditional write" is REMOVED in this change's
  delta, with its reason. The archived M320 change and its history are not edited.
- **Deploy check.** `deploy-run:volume-survives-recreation` gets its strict part back: after the restart, the
  record's state is `attached` and it names the replacement instance. The bind-mount and marker checks stay.
- **Upgrade note (behaviour change, not BREAKING):**
  - `cca get volumes` can show the new state `detaching`.
  - An agent of an older version treats `detaching` as "no usable state" and waits. During a mixed-version upgrade,
    old agents keep the old unconditional detach until they are upgraded.
  - A node-local volume whose directory is missing on its data node now keeps its instance `pending`, with a
    reason. Before, the instance started on a new empty directory.

## Out of scope

- M329, the storage demo, which is next in the queue.
- One-instance exclusivity (Kubernetes' ReadWriteOncePod). D6 rejects it, because it would break
  start-new-then-stop-old.
- How the storage controller force-migrates volumes of an unreachable node (M77). This change only adds `detaching`
  to the states it migrates.
- A real unmount in the providers: local, NFS and simulator detaches are bookkeeping. The new order (container
  stopped, then provider detach, then `available`) is the order such a provider needs.
- Moving data between nodes, an operator action (Flow 26).
- A legacy record attached here that names a stopped instance, with no consumer placed on this node. It stays until a
  consumer is placed here and claims it (D1), or the volume is deleted. Other nodes keep waiting, as today.

## How others solve it

- **Kubernetes:**
  - ReadWriteOnce is node-level: several pods on one node may mount the volume. That is D6, while ReadWriteOncePod is
    the per-pod mode CCattler does not adopt.
  - The attach/detach controller detaches only after the kubelet stops reporting the volume in `volumesInUse`. A
    VolumeAttachment object with a finalizer keeps the attachment visible until the detach is done. The `detaching`
    state plays that role here, without a separate object, because M320 made the record one atomic unit.
- **AWS EBS:** volume states `attaching`, `attached`, `detaching`, `available`. A volume in `detaching` cannot be
  attached to another instance until it is `available`, which is the rule adopted here.
- **HashiCorp (Nomad CSI; Consul and Vault have no volume attachment):** a released claim becomes a "past claim".
  A volume watcher retries the node and controller unpublish until it succeeds. The agent's retry of `detaching`
  records is the same idea, on the one agent that owns the node.
- **CCattler differs:** there is no central attach/detach controller. The agent of the node owns the provider calls,
  and every ownership change is a conditional transaction on the record, as in M320.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `volume-attachment`:
  - ADDED: start claim, ownership-checked release, `detaching`, guarded hand-over, record-based discovery with failed
    reads stopping the teardown, upgrade reclaim, storage-controller handling of `detaching`, readers of a released
    record.
  - MODIFIED: the data-node requirement gains the no-empty-directory rule.
  - REMOVED: "A detach is saved in one unconditional write".
- `persistent-volumes`:
  - ADDED: exclusive means one node, with two instances on one node and two nodes on the simulator provider.
  - MODIFIED: the deploy-cluster scenario of "An instance with volumes starts only with every volume mounted" regains
    the record match.

## How it is proven done

- Every scenario in the two delta specs names its Go test or check. The new tests are written first and recorded
  failing on the base commit (tasks.md group 1).
- The user's table maps onto these tests:

  | Case | Test |
  |---|---|
  | Replacement starts before the old instance stops | `TestAgentReplacementClaimsAttachmentBeforeOldStops` |
  | Old instance stops after the claim | `TestAgentStoppedInstanceCannotReleaseOthersAttachment` |
  | Another instance on the node declares the volume | `TestAgentHandsOverAttachmentToInstanceOnSameNode` |
  | Record changes during the detach | `TestAgentReleaseRefusedWhenRecordChanged`, `TestAgentHandOverRefusedWhenTargetChanged` |
  | Service key deleted by GC | `TestAgentReleaseFindsVolumesWithoutInstanceServiceKey` |
  | Legacy `available` record with local data | `TestAgentReclaimsLegacyRecordOfRunningInstance` |
  | Two agents attempt recovery | `TestAgentConcurrentReclaimOneWins` (every store backend, etcd included) |
  | Two instances on the same node | `TestAgentTwoInstancesOnOneNodeMountExclusiveVolume` |
  | Two nodes, one exclusive volume | `TestAgentExclusiveVolumeAttachesOnOneNodeOnly` (simulator provider) |

- Lint (`gofmt`, `golangci-lint`) and `go test ./...` pass. The etcd-backed agent tests pass with
  `-tags etcd_integration`.
- `deploy-run:volume-survives-recreation` passes with its strict part.
- Closing run: a full Deploy Testbed run on the final commit, whose job summary says `full run`.
- Reviews:
  - the main-session verification after each `lead-developer` hand-back;
  - `code-reviewer` for correctness;
  - a separate patterns review against design/Anti-pattern.md.

  `security-audit` is not required: no auth, secret, enrolment or network-facing code changes.

## Impact

- `agent/volume_attach.go`: decision table, claim without directory creation, running-instance reclaim.
- `agent/agent.go`: the teardown order and the release.
- New `agent/volume_release.go`: release, hand-over, finalize and the `detaching` retry.
- `types/volume_record.go`: an `Instance` accessor, a one-revision read of every record, and the release, hand-over
  and finalize builders.
- `types/state.go`: `VolumeDetaching`.
- `controllers/storage.go`: migration accepts `detaching`.
- `types.WriteObservedVolume` loses its last production caller. It moves to a test-support package (design.md
  decision 12).
- `agent/instance_write_guard_test.go`: its allow-list.
- `test/e2e/volume_recreation_checks.sh`.
- Docs: `design/runtime-invariant-flows.md` (new Flow 41, notes in Flows 14, 26 and 40), `design/etcd-schema.md`
  and `design/storage.md` (the new state), `design/TESTING.md` (the check's text).
- Graphs, updated during apply (design.md "Planned graph changes"): `CALL_GRAPH.md`, `INSTANCE_LIFECYCLE_GRAPH.md`,
  `BACKUP_GRAPH.md` and `CONTROLLER_DATA_FLOW_GRAPH.md`. `SCHEDULING_GRAPH.md` and `AUTHZ_GRAPH.md` are unchanged.
