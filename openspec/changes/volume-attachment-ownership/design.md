# Design

## Context

See proposal.md, "Why". These facts about the code base (master 14c693be, v1.118.0-beta) shape the design:

- **M320's attach transaction.** M320 made the exclusive attach one transaction:
  - a record-wide compare over the 16 record keys (`types/keys_volume.go:205-220`) at the revisions read, with
    absent keys at 0;
  - plus the placement guard `placement/node/{self}/{id}`.

  The detach stayed unconditional (`types.WriteObservedVolume`, M320 decision 9) and was left to M326.
- **One goroutine per agent.** All agent reconciliation runs in one goroutine: `executeReconciliationCycle` is called
  from agent.go:339, 394 and 411. Within a cycle, the desired loop (starts, then the running branch) runs before the
  stale-teardown loop over `runningByID`. Probes, heartbeat, the data plane and DNS never attach or detach.

  Other writers of a volume record run concurrently: the agents of other nodes, the storage controller (fenced by
  the runner) and, during an upgrade, agents of the previous release.
- **Today's teardown order.** `teardownStaleInstance` (agent.go:1100) runs, in order:
  1. the moved check;
  2. in-memory state and pull status;
  3. the secret token;
  4. `detachVolumesForInstance`, which writes `available`;
  5. `removeContainer`, which only logs its errors;
  6. instance data, the removed state, probes and network.

  The volume is marked `available` before the container stops.
- **Detach depends on GC timing.** `detachVolumesForInstance` (agent.go:1997) finds its volumes through
  `observed/instance/{id}/service`, which the instance GC deletes (CONTROLLER_DATA_FLOW_GRAPH, instance-gc).
- **Providers keep their state in memory, per agent process** (local, NFS, simulator):
  - `DetachVolume` returns nil for a volume the provider does not hold for that node (storage/local.go,
    storage/nfs.go, storage/simulator.go), so retrying it is safe.
  - Local `AttachVolume` needs the directory and works without `CreateVolume`.
  - Simulator `AttachVolume` needs `CreateVolume` first in the same process.
  - The simulator therefore keeps a volume on one node only through the store record, since there is one provider
    per agent.
- **Readers of `state` and `instance`:**
  - `agent/volume_attach.go`.
  - The storage controller: migration requires `attached` (controllers/storage.go:329); cleanup deletes the record.
  - The CLI: `collectVolumeStatusEntries` (cmd/cca/command_server.go:1426) through `types.Volume.AttachmentSummary`,
    shown as `-` when empty.
  - The scheduler reads `node`, `migration_source`, `home_node`, `locality` and `access`, never `state`
    (SCHEDULING_GRAPH key table).

## Goals / Non-Goals

**Goals:**
- Every change of an exclusive volume's ownership (claim, hand-over, release, finalize) is a conditional transaction
  on the record read, plus the facts that justify it.
- A volume never becomes `available` while a container of its instance may still run, or before the provider detach
  succeeded.
- Every interruption leaves a record that this node's agent finishes, and that other nodes wait on meanwhile.

**Non-Goals:**
- No new store prefix or object, such as a VolumeAttachment: `detaching` is a value of the existing `state` key.
- Shared (NFS) volumes keep their model. Only their discovery (from the records) and their order (after the container
  stop) change.
- Provider attachments are not persisted across agent restarts.

## User decisions (2026-12-17)

**Proposal approval.** D1–D6 were approved as discussed, with these refinements:
- **D1, a start claims:**
  - with the M320 transaction;
  - with the instance's placement verified;
  - retried from a fresh read after a conflict.
- **D2, ownership-checked release and hand-over:**
  - Never make a volume available to another node while its provider attachment is active. The order is: claim
    the detach conditionally, detach at the provider, finalize conditionally.
  - A crash or a failed detach leaves a recoverable record that blocks other nodes.
  - A hand-over updates the owner without a provider detach.
  - The hand-over transaction protects the decision against changes to the target's placement and volume
    declaration.
- **D3, discovery from the records:** volumes are found from the volume records, and a scan failure is propagated,
  never read as "no volumes".
- **D4, upgrade reclaim:**
  - same transaction and placement check as D1;
  - never claim a record attached to another node;
  - never create an empty directory as proof of local data;
  - keep M320's home-node constraint.
- **D5, release clears the instance:** `available`, instance cleared; node, host path and home node kept; a
  hand-over sets the new claimant; every reader handles an absent instance.
- **D6, exclusive means one node:**
  - Exclusive means one node, with every instance on it allowed to mount.
  - Tested with two instances on one node, and two nodes with the simulator's network-backed provider.
  - Never one-instance exclusivity.
- **Central guarantee:** a volume's attachment record is never released, reassigned or overwritten by an instance
  that no longer has the right to own that operation.

**Review of the partial proposal.** Four decisions were approved:
1. **First provisioning vs recovery.** The M320 `data_here` scenario change is approved. A first provisioning may
   create a directory; recovery of an existing volume must not create an empty replacement for missing data. The
   distinction stays explicit.
2. **`detaching` is visible.** Shown in `cca get volumes`. Agents of the previous release must treat it as
   unavailable and wait, and tests show this.
3. **Graph and flow updates happen during apply.** The design documents the planned changes; the committed graphs
   describe implemented behaviour.
4. **Moving `types.WriteObservedVolume` is approved on conditions:**
   - keep the production codec and record format;
   - no duplicated serialization;
   - no import cycle;
   - no production API added only for tests.

The review named one point for particular attention: a crash after the provider detach and before the final record
write must be recoverable without making the volume available to another node too early. Decision 8 and the failure
table cover it.

**Implementation approval (2026-12-17):** "Approved. You can proceed with M326 implementation as proposed." The
artifacts are unchanged, and all six design choices presented with the proposal are accepted. Groups 0–9 run test
first against 14c693be, including the graph updates and the `WriteObservedVolume` move. These conditions are review
criteria for task 8.1 and the independent review:
1. **The release compares only the record.** This rests on these invariants, each held by a test:
   - every new consumer passes the conditional claim;
   - the claim compares the complete record;
   - the hand-over checks the target's placement and declaration in the same transaction as the ownership update;
   - a conflict leads to fresh reads and a new decision, never to a retry of stale data.
2. **`detaching` and crash recovery.** The crash-after-provider-detach test shows four things:
   - the record stays `detaching`;
   - other nodes, including agents of the previous release, wait;
   - the restarted agent repeats the provider detach safely;
   - the final write is conditional on the record still matching.

   On rollback, waiting for the upgraded agent is accepted. The status reason must tell an operator why the instance
   waits.
3. **The base-only fixture counts only when run:** it counts as evidence only when the documented procedure runs it
   on the base worktree, and the output is recorded.
4. **A stale record with no consumer is left alone.** No ownership is guessed, and no data is moved to repair
   metadata.
5. **Exclusive means one node.** No instance-level exclusivity.
6. **The deploy check is never weakened.** It is expected to fail on the released build; that is a test-first
   failure. The closing evidence shows the replacement instance in the record, the mount and data persistence.

Boundary: no M329 change, no NFS redesign, no unrelated storage-controller refactoring. The approval does not cover
pushing or a release. The main session brings the hand-back and its own verification to the user before the reviews
(task 9.2) start.

## Decisions

### 1. `detaching` is a value of the record's `state`

- The constant is `types.VolumeDetaching = "detaching"`.
- Only the agent of the record's node writes it, through the release transaction (decision 6).
- The record keeps `node`, `instance`, `mount_path`, `home_node` and `locality`.

Alternatives considered:
- **A separate object or marker key** (Kubernetes' VolumeAttachment with a finalizer): rejected.
  - Since M320 the record is one atomic unit under one compare. A second object needs cross-object compares.
  - Readers that look only at `state` would still see `attached`, among them agents of the previous release, the
    storage controller and the CLI.
- **A new state value** (chosen): every reader that does not know it treats it as unusable and waits (decision 13).
  That is the safe default for a release in progress, the same rule as AWS EBS `detaching`.

### 2. The start decision table (D1)

The table applies to an exclusive record, read once at one revision, for instance I placed on node N. M320's
data-node wait comes first: if a node-local volume's data is on another node, wait.

| Record | Decision |
|---|---|
| `attached`, node N, host path set, instance I | ready, and missing home node or locality restored (M320) |
| `attached`, node N, host path set, other instance or none | claim (D1) |
| `detaching`, node N | claim: a consumer starting on the node takes the volume back from its release |
| `attached` or `detaching`, another node M | wait: "volume V is attached to node M" or "is being detached from node M" |
| `detaching`, no node | wait (no writer produces it; fail closed) |
| `attached`, no node; `attached`, node N without host path; `available`; `migrating` | attach (M320) |
| any other state | wait, with a reason naming the state (decision 13) |

"Claim" and "attach" are one function, `attachExclusiveVolumeForInstance`, with decision 3's checks before the
provider calls. Its transaction is M320's `types.BuildVolumeAttachTransaction`, unchanged: it compares the 16 record
keys and the placement guard. A refusal undoes the provider attach and waits. The next cycle reads the record again.

Alternative considered: claim without a transaction when the record is on this node, since a claim on the same node
only changes bookkeeping. Rejected by D1: an unconditional write is what overwrote records in the first place.

### 3. First provisioning creates a directory; recovery does not

Before the provider calls, the claim or attach checks the following:

- **Node-local provider, and the record names a data node** (`types.VolumeDataNode`: home node, else node, else
  migration source). After the data-node wait, that node is this node:
  - `CreateVolume` is not called. For the local provider it runs `MkdirAll` and `chmod`, which would create an empty
    directory.
  - `AttachVolume` reports a missing directory. The instance then waits with the reason "volume V has no directory
    at P on this node, where its data is recorded".
- **Data node recorded and a host path recorded:** the provider's path must equal the recorded one. Otherwise the
  provider attach is undone and the instance waits, with a reason naming both paths.
- **No data node recorded** (the storage controller creates records with only root, `state`, `size` and `type`):
  first provisioning, so `CreateVolume` runs as today.
- **Network-backed providers** (simulator): `CreateVolume` runs as today. It is idempotent and creates no data for an
  existing volume.

Alternative considered: a marker file proving the data is there. Rejected as out of scope: the provider can check
only that the directory exists. An existing but empty directory is the operator's to explain.

### 4. The teardown's volume step comes first (D2, D3)

New order of `teardownStaleInstance` for a stale instance X:

1. The moved check (unchanged).
2. **Volume step A (new).**
   - One read, `ScanPrefixesAtOneRevision([observed/volume/])`. It selects:
     - every exclusive record with `node` = this node, `instance` = X and state `attached` or `detaching`;
     - every shared key `attachment/{self}/{X}`.
   - Each exclusive volume, in name order, goes through decision 5 or 6.
   - A read error, a refused transaction or a transaction error returns from the teardown at once. Nothing else is
     touched, a WARN is logged, and the next cycle retries.
3. Pull status, token and container removal (unchanged). The removal closure now returns its error instead of only
   logging it.
4. **Volume step B (new).** The rest of each release (decision 6, steps 3–6), and the shared attachments (decision 7).
   A failure here puts the volume in the pending set (decision 8). The teardown goes on.
5. Instance data, removed state, probes and network (unchanged).

Step A comes first for two reasons:
- A failed read must stop the teardown before the container is touched (D3).
- The record must say `detaching` before the container stops (D2).

**The cycle's view.** The teardown receives this cycle's placement result (`findInstancesPlacedOnThisNode`: ID,
service and placement revision) and runtime list (`runningByID`). It reads neither again.

**A consumer of V on this node** is an instance that meets all of these:
- it is in this cycle's placement result;
- it has a container (running or exited) in this cycle's runtime list;
- its service declares V (`lookupServiceVolumeMountsFromStore`; a read error stops the teardown).

The lowest instance ID is the target. An instance without a container is never a target: it could be stopped without
ever being torn down, which would leave a claim that nobody releases. It claims through its own start instead
(decision 2).

**Dropped:** the lookup of `observed/instance/{id}/service`. The records name the instance, and an instance's service
never changes.

### 5. The hand-over transaction

`types.BuildVolumeHandOverTransaction(record, nodeID, targetID, placementRevision, declarationKey,
declarationRevision)`:
- **Compares:**
  - the 16 record keys at the revisions read (absent = 0);
  - `placement/node/{self}/{target}` at the revision this cycle read (must be > 0);
  - `desired/service/{targetService}/volume/{V}` at the revision read (must be > 0).
- **Ops:** put `state` = `attached` and `instance` = target. Node, host path, home node and locality keep their
  values.
- **From `attached`:** no provider call. The provider stays attached to this node, and the target's container already
  has the bind mount.
- **From `detaching`** (a teardown entered again, or the sweep of decision 8): the release may already have detached
  the provider.
  - Provider `AttachVolume` is called first. Its returned path is not compared with the record, and the directory is
    not checked again. The hand-over writes no path, and its 16-key compare keeps the recorded host path, which is
    the path the target's container mounts ("Recorded during apply", 8.1 decision 3).
  - A refused transaction undoes the provider attach only if this hand-over acquired it, that is, if the provider did
    not hold the volume on this node before. When the provider cannot say, the volume counts as held and nothing is
    undone ("Recorded during apply", 8.1 decision 3).
  - A provider error leaves the record `detaching` and the volume pending.
- **Refused** (record, placement or declaration changed): the teardown stops with the container kept. The next cycle
  decides from fresh reads, for example a release when the target is gone.

Alternatives considered:
- Comparing only the record: rejected by the user. A target that lost its placement or declaration would hold a claim
  nobody releases.
- Reading the placement and declaration again just before the commit: rejected. The scheduler and `cca apply` could
  still change them in between.

### 6. The release goes through `detaching`

For each exclusive volume that step A releases (no consumer on this node):

1. **Release transaction** `types.BuildVolumeReleaseTransaction(record)`: compares the 16 record keys; puts
   `state` = `detaching`. It is skipped when the record already says `detaching` naming X, for a teardown entered
   again.
2. **Container removal** (teardown step 3).
3. **Container check.** The removal returned no error, and the runtime's `Status(X)` is `ErrNotFound` or not running.
   Otherwise the record stays `detaching` and the volume is pending. X stays in the runtime list, so the teardown
   repeats in the next cycle.
4. **Fresh read** (`types.ReadExclusiveVolumeRecord`): the record must still be `detaching`, this node, X.
   Otherwise another writer owns it now (a consumer's claim, or a storage-controller migration): no provider call and
   no finalize, and the volume leaves the pending set.
5. **Provider** `DetachVolume(V, self)`. On error: pending.
6. **Finalize transaction** `types.BuildVolumeReleaseFinalizeTransaction(record)`:
   - compares the 16 record keys at the step-4 revisions;
   - puts `state` = `available` and deletes `instance` (D5); node, host path, home node and locality stay;
   - on refusal: pending, and never resent. The sweep of a later cycle, never the same one, reads the whole record
     again and decides again from steps 4–6 (or hands the volume over), with a new transaction built from that read.
     A new owner or state found then ends the release with no provider call and no write ("Recorded during apply",
     8.1 decision 1);
   - on error: pending.

**Why the release needs no placement or declaration compare.** The user's concern was that another instance could
become a consumer during the detach.
- On this node, only this agent makes an instance a consumer: it starts the instance. Starts and teardowns run one
  after another in one goroutine.
- A consumer that starts after step 1 claims the record first (decision 2, `detaching` on node N), which changes
  `state` and `instance`. Step 4 or step 6 then sees the change.
- A consumer on another node cannot attach while the record is `detaching` (decisions 2 and 13).
- A consumer that already had a container at step A is a hand-over target and is never released.

So for the release, the record-wide compare plus the agent's single goroutine is a complete fence.

Alternatives considered:
- The old order, provider detach first and then `available`: rejected by D2.
- A conditional `available` before the provider detach: rejected. Another node could claim while the provider is
  still attached here.

### 7. Shared volumes

Shared (NFS) volumes keep their model: one `attachment/{node}/{instance}` key per instance, and the storage controller
alone writes their state (Flow 14). What changes:
- They are found by the step-A read (`attachment/{self}/{X}`).
- The attachment is deleted in step B, after the container check. The provider detaches when the node has no
  attachment left, as today.
- A failed delete puts the volume in the pending set, and the sweep deletes it.

### 8. The pending set and the sweep (crash recovery)

- **`pendingVolumeReleases`** is an in-memory set of volume names, filled by step-B failures and refused finalizes,
  each dated by the cycle it went pending in. A volume leaves it when its record no longer says (`detaching`, this
  node, the same instance), or when the finalize commits.
- **The sweep, `finishPendingVolumeReleases`,** runs at the end of a cycle, after the stale teardowns:
  - on the first cycle of an agent process, and on every cycle while the set is not empty;
  - with one `observed/volume/` read, where a read error means retry next cycle with nothing written.
- **For each exclusive record `detaching` on this node naming N,** in name order:
  - N has a container in this cycle's runtime list: skip, because N's teardown owns the release;
  - otherwise, a consumer of V on this node (decision 4): hand-over from `detaching` (decision 5);
  - otherwise: release steps 4–6.
- **For each shared `attachment/{self}/{N}`** whose N is neither in this cycle's placement result nor has a
  container: delete it; the provider detaches when none remain for this node.

**A crash after the provider detach and before the finalize** leaves `detaching` on this node, naming N:
- **Other nodes:** their agents wait (decision 2). Agents of the previous release wait too (decision 13, tested on the
  base commit).
- **The storage controller** acts only if this node becomes unreachable, the same as for `attached` (decision 11).
- **The restarted agent:**
  - Its first-cycle sweep repeats the provider detach. Every provider returns nil for a volume it does not hold, and
    the providers start empty after a restart. It then commits the finalize.
  - A consumer on the node gets the volume handed back instead.

Every path to `available` passes step 3 (container gone) and step 5 (provider detach succeeded) in the process that
writes it.

### 9. The running-instance reclaim (D4)

`repairRunningVolumeFacts` keeps its schedule: once per running instance R per agent process, and not marked done
after a refusal or an error. It also claims a record, through decision 2's claim with R's placement guard, when all of
these hold:
- the record is exclusive and its `node` is this node;
- the provider's path equals the recorded host path (decision 3);
- the state is `available` (a release by the previous release's unconditional detach), or `detaching`, or `attached`
  naming no instance or an instance that has no `placement/node/{self}/{named}` in this cycle's placement read.

It never claims a record whose node is another node, or is empty (D4 restriction 1).

The once-per-process schedule:
- keeps the cost at one read per running instance per agent start;
- keeps two running consumers on one node from taking the record from each other.

### 10. Readers of a released record (D5)

The finalize deletes `instance`; a hand-over replaces it. Readers:
- **The decision table:** an empty instance on this node means claim; `available` means attach.
- **The storage controller:** migration and cleanup delete `instance`, and do not read it.
- **The scheduler:** does not read `instance`.
- **`types.ReadObservedVolume` (codec.go:534):** leaves `Instance` empty when the key is absent.
- **The CLI:** `AttachmentSummary` returns no instance, shown as `-` in text. Test:
  `TestVolumeStatusShowsReleasedAndDetachingVolumes`.

### 11. The storage controller migrates `detaching` like `attached`

In `reconcileVolumeMigration`, the condition `state != attached` becomes `state ∉ {attached, detaching}`. Everything
else is unchanged, M320's home-node safeguard included.
- A `detaching` record still names its node, and on an unreachable node the release cannot finish there.
- A network volume must therefore move as an attached one does. Its provider detach on the lost node is the forced
  detach the controller already does for `attached` (storage.go:316).
- A node-local volume stays where its data is.

The number of changes per volume is unchanged.

### 12. `types.WriteObservedVolume` moves to `types/volumetest`

- **No production caller is left.** After M326 no production code writes a whole record. Each production write is one
  of the record transactions in `types/volume_record.go` (attach, repair, release, hand-over, finalize), or a storage
  controller change.
- **Moved unchanged.** The function moves into a new package, `types/volumetest`. Its package comment says it is test
  support imported only by tests, the precedent being `store/etcdtest`. The full-record serialization exists once; no
  copy stays in `types`.
- **Record format preserved:**
  - it uses the production key builders of `types/keys_volume.go` and writes the same values;
  - `TestObservedVolumeRoundTrip` moves to an external test file of `types` (`package types_test`). It reads what the
    helper wrote through the production reader `types.ReadObservedVolume`, so any drift between helper and codec
    fails a test.
- **No import cycle:**
  - `volumetest` imports `types` and `store`, and `types` does not import it.
  - The internal tests of `types` that call the helper move to `package types_test` files: codec_test.go
    (`TestObservedVolumeRoundTrip`, `TestListObservedVolumes`, `TestDeleteObservedVolumeRemovesAllFacts`) and
    volume_attachment_test.go.
  - Go builds an external test package separately, so it may import a package that imports `types`, the `net/http`
    and `net/http/httptest` pattern.
  - If one of them needs an unexported identifier, it stays internal and plants its keys with direct store puts
    through the exported key builders. That is recorded during apply.
  - The test callers in other packages import `volumetest` instead of `types` for this call, with no cycle, since
    `volumetest` imports neither of them: `agent/agent_test.go`, `agent/volume_attach_repair_test.go`,
    `agent/volume_gate_test.go`, `controllers/storage_test.go` and `controllers/storage_shared_test.go`.
- **Its own test moves with it.** `TestWriteObservedVolumeFailedTransactionLeavesNoKey` moves into `types/volumetest`:
  the helper keeps its one-transaction property, so tests plant records atomically.
- **No production API added for tests.** No new exported function in `types`: the key builders and
  `ReadObservedVolume` already have production callers.
- **Check:** `go list -deps ./cmd/... | grep types/volumetest` prints nothing (task 5.1).

Alternatives considered:
- Keep it in `types` without a production caller: breaks "No dead code".
- An unexported copy per test package: duplicates the serialization.
- Export a serializer from `types` for both: adds a production API that only tests use.

### 13. Unknown states and agents of the previous release

- **This change's agent:** every state the decision table does not list leads to a wait with a reason naming the
  state, and nothing is written (M320's default branch, kept).
- **The previous release (v1.118.0-beta), on `detaching`:**
  - `decideExclusiveAttach` falls to its default: wait, "has no usable state".
  - The running repair returns when the state is not `attached`.
  - Its unconditional detach is the mixed-version gap (Migration Plan).
- **Its storage controller** migrates only `attached`. A `detaching` record on an unreachable node therefore stays
  until the server is upgraded, which is safe.
- **Tested:** `TestAgentWaitsOnUnknownVolumeState` uses only helpers and literal values that exist on the base
  commit. Its `detaching` subcases run there and pass (task 1.3).

### 14. The write guard

In `agent/instance_write_guard_test.go`:
- **`transactionWriters`** gains the agent functions that commit the release, hand-over and finalize transactions,
  each with its reason, such as "not an instance key: the volume record, record-wide compare". The hand-over's
  reason adds "and the target's placement and declaration".
- **`nonInstanceTypesWriters`** loses `WriteObservedVolume`.

## Transaction flows

| Transaction | Builder | Compares | Ops | Refused | Error |
|---|---|---|---|---|---|
| Claim or attach (D1; D4 reclaim) | `BuildVolumeAttachTransaction` (M320, unchanged) | 16 record keys at read revisions (absent = 0), `placement/node/{self}/{I}` | state `attached`, node, instance I, host path, size, locality, used and capacity bytes, home node if absent (node-local), delete migration source | provider detach (undo), wait, next cycle reads again | wait; next cycle reads again |
| Hand-over (D2) | `BuildVolumeHandOverTransaction` (new) | 16 record keys, `placement/node/{self}/{T}`, `desired/service/{svc}/volume/{V}` | state `attached`, instance T | teardown stops, container kept; from `detaching`: provider detach (undo) only if this hand-over acquired the attach | as refused |
| Release (D2, step 1) | `BuildVolumeReleaseTransaction` (new) | 16 record keys | state `detaching` | teardown stops | teardown stops |
| Finalize (D2 step 6, D5) | `BuildVolumeReleaseFinalizeTransaction` (new) | 16 record keys at the step-4 read | state `available`, delete instance | pending, never resent: a later cycle's sweep reads the record again and decides (decision 6, step 6) | pending, the sweep retries |

The record reads use `types.ReadExclusiveVolumeRecord` (one volume) and a new `types.ReadVolumeRecords` (every
volume). Both read with `ScanPrefixesAtOneRevision`. The record gains an `Instance()` accessor.

## Flow text (goes into runtime-invariant-flows.md first, task 2.1)

New **Flow 41: Exclusive volume ownership on one node (M326)**:

```
Exclusive volume V, record observed/volume/{V}/*, agent of node N (one goroutine).
States: available (no owner; node, mount_path, home_node kept after a release) · attached (node N,
instance I) · detaching (node N, instance I, being released) · migrating (storage controller).

Start of instance I on N:
  read the record at one revision → M320 data-node wait
  attached N + path, instance I            → ready
  attached N + path, other or none         → claim
  detaching N                              → claim
  attached/detaching on node M             → wait (names M)
  attached no node / no path, available, migrating → attach
  any other state                          → wait (names the state)
  claim/attach: node-local with a data node → no CreateVolume, directory must exist,
                provider path = recorded path; AttachVolume → TXN(record + placement guard)

Running instance R on N (once per agent process):
  record on N, path = provider path, and available | detaching | attached naming none or an
  instance not placed on N → claim

Teardown of stale instance X on N:
  1 moved check
  2 read observed/volume/ at one revision (error → stop, retry next cycle)
    per exclusive V on N naming X, attached|detaching, in name order:
      consumer T on N (placed, has a container, declares V; lowest ID)
        → TXN(record + placement/node/N/T + desired/service/{svc}/volume/V): attached, T
          (from detaching: provider AttachVolume first)
      no consumer, attached   → TXN(record): detaching
      no consumer, detaching  → nothing
      refused or error        → stop the teardown, container kept; next cycle decides again
  3 remove the container (reports its error)
  4 per released V: container gone? → reread (detaching, N, X)? → provider DetachVolume
      → TXN(record): available, DEL instance; any failure → stays detaching, pending
    shared: DEL attachment/N/X; provider detach when N has none left
  5 rest of the teardown

Sweep (first cycle of a process; every cycle while pending), per record detaching on N naming Y:
  Y has a container → skip · consumer T → hand-over · else → step 4
  attachment/N/Y, Y neither placed on N nor with a container → delete (+ provider detach if none left)

Invariants:
- Only N's agent moves a record on N between attached, detaching and available, and every such write
  compares the record it read.
- A record goes from detaching to available only after its instance's container is gone and the
  provider detach succeeded.
- No other node attaches a record that is attached or detaching on N.
- No step creates the directory of a node-local volume whose record names a data node.
```

Notes added to existing flows:
- **Flow 14 (shared):** the attachment is found from the records and deleted after the container stop.
- **Flow 26 (node-local data):** the no-create rule, and `detaching` in the storage-controller migration.
- **Flow 40 (volume gate):** the new teardown order.

## Store keys read or written

| Key | This change | Other writers | Fencing |
|---|---|---|---|
| `observed/volume/{v}/state` | claim, hand-over (`attached`); release (`detaching`); finalize (`available`) | other nodes' agents (attach); storage controller: create (`available`, only when no record), migration (`migrating`), cleanup (delete); agents of the previous release during an upgrade (unconditional `available`) | every agent write: record-wide compare (16 keys at read revisions, absent = 0); controller: the runner compares each changed key's scanned revision (runner.go:622); previous release: unfenced (Migration Plan) |
| `…/instance` | claim, hand-over (put); finalize (delete) | other agents' attach; controller migration and cleanup (delete) | as above |
| `…/node`, `…/mount_path` | claim (put); kept by hand-over, release and finalize | other agents' attach; controller migration and cleanup (delete) | as above |
| root, `size`, `used_bytes`, `capacity_bytes`, `locality`, `home_node`, `migration_source` | written only by the claim (as M320); compared by all four transactions | controller create (root, size), resize completion (direct Put of size, storage.go:590), cleanup; an operator moving data (home node) | compared by every agent transaction; the direct size Put is unfenced (unchanged since M320) and makes a concurrent agent transaction fail |
| `type`, `access`, `last_snapshot`, `replica_count`, `replica_state` | compared only | controller (type, replica keys; direct Put of last_snapshot, storage.go:596) | as above |
| `…/attachment/{node}/{inst}` (shared) | deleted after the container stop; by the sweep | the agent of that node (put at start); controller (delete on unreachable nodes, cleanup) | one writer per node and instance key; controller deletes fenced by the runner; deleting a missing key is a no-op |
| `placement/node/{N}/{id}` | compared: the claim (the instance), the hand-over (the target) | scheduler (put); instance GC (delete, unguarded); rebalance moves | placement guard: the revision read this cycle, > 0 required |
| `desired/service/{svc}/volume/{v}` | read (consumer selection); compared by the hand-over | `cca apply` (compiled by lang/compiler.go; a removed declaration is deleted); service deletion | the hand-over compares its revision, > 0 required |
| `observed/instance/{id}/service` | no longer read by the release (D3) | the agent (put); instance GC (delete) | not applicable |

The instance GC writes nothing under `observed/volume/`. It deletes only instance, derived, placement and
network-allocation keys (INSTANCE_LIFECYCLE_GRAPH §8, `types.SelectInstanceKeys`). Its only effect on this change is
the placement delete, which the claim and the hand-over compare.

## Worst-case output per cycle

| Writer | Transactions per cycle | Size of one transaction |
|---|---|---|
| Claim at start | ≤ 1 per (starting instance, exclusive volume), as M320 | 17 compares + ≤ 11 ops = 28 |
| Running reclaim | ≤ 1 per (running instance, exclusive volume), only in the first cycle that checks it | 28 |
| Hand-over | ≤ 1 per (stale instance, exclusive volume) | 18 compares + 2 ops = 20 |
| Release | ≤ 1 per (stale instance, exclusive volume) | 16 compares + 1 op = 17 |
| Finalize | ≤ 1 per released volume (teardown or sweep) | 16 compares + 2 ops = 18 |
| Storage controller | unchanged: a `detaching` volume joins the existing migration group (≤ 6 changes) | runner budget unchanged |

Every transaction is far below etcd's 128-operation limit. The agent is not under the runner's change budget. A
volume gets at most two ownership transactions in one cycle: a release and a finalize, or one hand-over.

## Failure cases

| Case | What happens |
|---|---|
| The `observed/volume/` read fails in the teardown | The teardown stops before anything else, with a WARN. X's container keeps running; the next cycle retries (D3) |
| The declaration read for consumer selection fails | Same |
| Hand-over refused (record, target placement or declaration changed) | Teardown stops, container kept. The next cycle decides from fresh reads, for example a release when the target is gone |
| Hand-over error (outcome unknown) | Teardown stops. Next cycle: if it committed, the record names T and X's teardown leaves V alone; if not, the decision is made again |
| Hand-over from `detaching`: provider attach fails | The record stays `detaching`; pending; the sweep retries |
| Release refused | Teardown stops. Next cycle: if the record no longer names X, V is left alone and the teardown goes on |
| Release error | Teardown stops. Next cycle: `detaching` naming X (it committed) → continue; `attached` naming X → retry |
| Container removal fails, or the container still runs | The record stays `detaching`; pending. X stays in the runtime list and the teardown repeats. The finalize never happens while it runs |
| The step-4 read fails | Pending, no provider call; the sweep retries |
| The step-4 read shows another owner (a consumer's claim, a controller migration) | No provider detach and no finalize; the volume leaves the pending set |
| Provider detach fails | Stays `detaching`; pending. Other nodes wait; the sweep retries every cycle |
| Finalize refused | Pending; the refused transaction is never resent. A key outside ownership can change the record here: the storage controller's size or `last_snapshot` write, or a type or size change from `cca apply`. So can the storage controller's migration or an operator. The sweep of the next cycle, not the same one, reads the whole record again. If it still says `detaching` on this node naming X, the volume goes to a consumer on this node, or the provider detach (a no-op if done) and a new finalize built from that read finish the release. Any other owner or state: no provider call, no write, and the volume leaves the pending set |
| Finalize error | Pending. The sweep reads `available` (it committed) and is done, or reads `detaching` and repeats the provider detach (a no-op) and the finalize |
| Crash before the release transaction | After the restart, the teardown repeats (the container is still listed) |
| Crash after the release, container still there | The teardown is entered again: `detaching` naming X. A consumer gets a hand-over from `detaching`; otherwise the release continues |
| Crash after the container removal, before or after the provider detach | The first-cycle sweep detaches at the provider (nil if already done) and finalizes. Until then, other nodes wait. Both cases are tested |
| Crash after the finalize | Nothing left to do |
| The node of a `detaching` record is lost | Storage controller: a network volume is migrated as an `attached` one would be; a node-local volume stays (its data is only there) |
| A consumer starts on this node while the record is `detaching` | It claims (decision 2); later release steps see the new owner and stop |
| A node-local directory is missing on its data node | The instance waits with a reason naming the path. Nothing is saved, and no directory is created |
| The provider's path differs from the recorded one | Provider detach (undo); the instance waits with a reason naming both paths |
| Two consumers start on one node in the same cycle | Both start (D6). The record names the one that claimed last; later releases follow the record |
| An agent of the previous release meets `detaching` | It waits (tested on the base commit) |
| An agent of the previous release removes an instance during the upgrade | Its unconditional detach can still overwrite a record (Migration Plan) |
| Rollback to the previous release with a `detaching` record | That volume's consumers wait until the agent is upgraded again (Migration Plan) |

## Planned graph changes (applied during apply, tasks 4.7 and 6.1)

- **CALL_GRAPH.md:**
  - The start path at `decideExclusiveAttach` gets decision 2's table, and `attachExclusiveVolumeForInstance` gets
    decision 3's checks.
  - The running branch: the reclaim conditions of `repairRunningVolumeFacts`.
  - The teardown block: volume step A after the moved check, step B after the removal; the removal closure returns
    its error.
  - The sweep after the stale loop in `executeReconciliationCycle`.
  - Reverse index:
    - `detachVolumesForInstance` and `detachSharedVolumeForInstance` are replaced by the new step-A, step-B, sweep
      and hand-over functions;
    - `lookupServiceVolumeMountsFromStore` gains consumer selection as a caller and loses the detach;
    - new rows for the `types` builders and `types.ReadVolumeRecords`;
    - `types.WriteObservedVolume` becomes "types/volumetest, tests only".
- **INSTANCE_LIFECYCLE_GRAPH.md:** the same teardown and running-branch changes at that graph's level. The GC's
  delete of `observed/instance/{id}/service` no longer affects the release.
- **BACKUP_GRAPH.md:**
  - `reconcileVolumeMigration` reads "state attached or detaching".
  - The StorageProvider interface notes that `DetachVolume` returns nil for a volume not attached to the node, in all
    three providers; the sweep relies on it.
  - The shared-attach paragraph says the attachment is deleted after the container stop.
- **CONTROLLER_DATA_FLOW_GRAPH.md:**
  - The storage read row states that `detaching` is migrated like `attached`.
  - The instance-gc entry states that it never writes `observed/volume/`.
- **No change:**
  - SCHEDULING_GRAPH.md: it reads `node`, `home_node`, `migration_source`, `locality` and `access`, and `detaching`
    keeps `node`.
  - AUTHZ_GRAPH.md: the node-agent prefixes already include `observed/volume/`.

## Test plan

The user's acceptance cases:

| Case | Required outcome | Test |
|---|---|---|
| Replacement starts before the old instance stops | Record ends with the replacement | `TestAgentReplacementClaimsAttachmentBeforeOldStops` |
| Old instance stops after the hand-over | Cannot release the replacement's attachment | `TestAgentStoppedInstanceCannotReleaseOthersAttachment` (`other_instance`, `other_node`, `no_instance`) |
| Another instance on the node declares the volume | Handed over, not detached | `TestAgentHandsOverAttachmentToInstanceOnSameNode`; `TestAgentHandOverRefusedWhenTargetChanged` (`placement_moved`, `declaration_removed`) |
| Record changes during the detach | The stale operation cannot overwrite it | `TestAgentReleaseRefusedWhenRecordChanged` (`before_detaching`, `before_available`); `TestAgentClaimRetriesAfterConflict` |
| Instance service key removed by GC | The record still identifies the attachment | `TestAgentReleaseFindsVolumesWithoutInstanceServiceKey`; `TestAgentVolumeReadFailureStopsTeardown` |
| Legacy `available` record with local data | The right instance reclaims it | `TestAgentReclaimsLegacyRecordOfRunningInstance` (`available_naming_stopped`, `attached_naming_unplaced`); `TestAgentNeverReclaimsRecordOfAnotherNode` |
| Two agents attempt recovery | Exactly one transaction wins | `TestAgentConcurrentReclaimOneWins`, on every store backend in M320's recovery-test pattern (`!etcd_integration` memory file, `etcd_integration` etcd file) |
| Two instances, one node | Both mount | `TestAgentTwoInstancesOnOneNodeMountExclusiveVolume` |
| Two nodes, one exclusive volume | Only one node attaches | `TestAgentExclusiveVolumeAttachesOnOneNodeOnly`: simulator provider, one provider per agent as in production, so only the store keeps the volume on one node |

The other scenarios' tests:
- **The release:**
  - `TestAgentReleaseDetachesAfterContainerStops`
  - `TestAgentReleaseRetriedAfterProviderDetachFails`
  - `TestAgentFinishesInterruptedReleaseAfterRestart` (`before_provider_detach`, `after_provider_detach`,
    `consumer_running`)
  - `TestAgentKeepsDetachingWhileContainerRuns`
  - `TestAgentReleaseTransactionFailureStopsTeardown`
- **Starts:**
  - `TestAgentStartClaimsDetachingRecordOnSameNode`
  - `TestAgentCreatesVolumeDirectoryOnlyOnFirstProvisioning` (`first_provisioning`, `missing`, `different_path`)
  - `TestAgentWaitsOnUnknownVolumeState` (`unknown`, `detaching_other_node`, `detaching_released_agent_own_node`)
- **Controller and CLI:**
  - `TestStorageControllerMigratesDetachingLikeAttached` (`network`, `no_home_node`)
  - `TestVolumeStatusShowsReleasedAndDetachingVolumes`
- **Builders (`types`):**
  - `TestBuildVolumeHandOverTransaction`
  - `TestBuildVolumeReleaseTransaction`
  - `TestBuildVolumeReleaseFinalizeTransaction`
  - `TestReadVolumeRecords`

Changed existing tests:
- `TestAgentNodeLocalAttachFollowsDataNode/data_here`: its setup creates the directory (MODIFIED requirement).
- `TestAgentDetachSavesRecordInOneTransaction` is deleted with its REMOVED requirement.
- The `types` tests that use `WriteObservedVolume` move as described in decision 12.

How each test is recorded on the base commit 14c693be (group 1 of tasks.md):
- **The spec-named tests compile there.** They drive the agent, the storage controller and the CLI through their
  existing entry points (the reconcile cycle, `Reconcile`, `collectVolumeStatusEntries`). Group 1 adds only
  scaffolding without behaviour: the `detaching` constant, the record's `Instance()` accessor and test helpers.
- **Most of them fail there on an assertion**, not on compilation.
- **Guard tests pass there:** `TestAgentNeverReclaimsRecordOfAnotherNode`, `TestAgentWaitsOnUnknownVolumeState`.
  They are recorded as passing, with the existing property each one guards.
- **Base only:** `TestAgentWaitsOnUnknownVolumeState/detaching_released_agent_own_node` is not committed to the
  agent package, because this change claims that record (decision 2, `TestAgentStartClaimsDetachingRecordOnSameNode`).
  Its source is kept in the change directory as `base-compat/volume_unknown_state_base_test.go.txt`, and it is run
  on a worktree of the base commit.
- **The builder tests** (`TestBuildVolume…Transaction`, `TestReadVolumeRecords`) are not spec-named. They are
  written with the builders (tasks.md group 3).
- **Deploy check:** `deploy-run:volume-survives-recreation`, strict again. Before and after the restart, the JSON
  entry says `attached`, on the instance's node, naming the instance. The bind-mount and marker checks are kept.

## Risks / Trade-offs

- **A misread runtime status.** containerd's `Status` maps every load error to `ErrNotFound` (containerd.go:145), so
  a transient load error could look like "container gone". → The check also requires that the removal returned no
  error (decision 6, step 3). The imprecision itself is noted, not fixed.
- **A cluster-wide read per teardown.** The step-A read covers all of `observed/volume/`. → Teardowns are rare, and
  the read is one scan at one revision. The sweep reads only on the first cycle and while volumes are pending.
- **A stale container runs on.** A failing store read keeps a stale container running (D3 fails closed). → It is no
  longer placed here, and a WARN is logged every cycle.
- **A legacy record nobody claims.** A record left `attached` on this node that names a stopped instance, with no
  consumer on the node, stays until a consumer claims it or the volume is deleted. Other nodes keep waiting, as
  today (out of scope).
- **Bookkeeping, not a lock.** Two consumers on one node can each claim at their start, and the record names the
  later one. → This is D6: the instance is bookkeeping and releases follow the record.
- **Mixed versions and rollback:** see the Migration Plan.

## Migration Plan

- **No data migration.** New agents repair legacy records on start through the running reclaim (decision 9), and
  starting instances claim (decision 2). On the deploy cluster this repairs `redisdata` without manual store edits.
- **Upgrade order:**
  - The usual order is the server, then the agents.
  - With agents first, a `detaching` record on an unreachable node is not migrated by the previous release's
    controller until the server is upgraded. It stays where it is, which is safe.
- **Mixed versions:**
  - Agents of the previous release wait on `detaching`.
  - Their unconditional detach can still write `available` until they are upgraded. That is the bug this change
    fixes, so the window ends when every agent is upgraded.
- **Rollback:** an agent of the previous release never finalizes a `detaching` record, so that volume's consumers wait
  until the agent is upgraded again. Release notes: a `detaching` record normally exists for less than one cycle, and
  `cca get volumes` shows it.
- **Upgrade note for operators:**
  - `cca get volumes` can show `detaching`, and a released volume shows no instance.
  - A node-local volume whose directory is missing on its data node keeps its instance pending, with a reason.
    Before, the instance started on a new empty directory.

## Open Questions

None.

## Recorded during apply

**Group 1 check, user decisions (2026-12-17).** Task 1.9 found two places where artifacts disagree. The user decided
both, approved two test fixes, and sent all four to the lead developer as one rework round. M326's scope and
acceptance guarantees do not change.
1. **Concurrent recovery: the race M326 introduces (option B).** As written, "Two agents attempt the recovery" was
   M320's start race, which M320's own tests cover. Its test passed on the base. The scenario now tests the reclaim
   against an attach:
   - Node A's running instance reclaims an old `available` record of node A (decision 9).
   - Node B's starting instance attaches the same network-backed volume.
   - The commits run A first, B first, and concurrently. Exactly one conditional transaction commits.
   - When A wins, the record names A's instance. On the base, A never reclaims, so that case fails there.

   The B-wins case shows only that the store decides between the two record writes. It does not show that A's
   running instance gave up its mount, and it is not proof that two nodes can mount the volume safely.
   - The volume is network-backed, and network-backed exclusive volumes exist only in the simulator.
   - With a node-local volume, B waits for node A.
   - The running instance's mount comes from the state an older agent left, and this change does not repair it.

   User's words: "The simpler M320 race is already covered by M320 and doesn't justify using M326's acceptance test
   for the wrong scenario."
2. **Read failures: every read (option A).** `TestAgentVolumeReadFailureStopsTeardown` fails every read under
   `observed/volume/` (`Get`, `Scan` and the one-revision scan), as its scenario says. The scenario is not
   narrowed.
   - The base dereferences a nil fact when such a `Get` fails (agent/agent.go:2023 at 14c693be, `sizeFact.Value`
     after the failed `Get` at :2021), so on the base this test panics. Citation corrected 2026-12-17 by the main
     session: it first said :2016; the rerun of task 1.9 shows the panic at :2023.
   - Exception to task 1.2's "not a panic" rule, for this test only: it runs alone on the base, and the panic is
     recorded as the base behaviour.
   - On this change, the test shows the read error stops the teardown without a panic, without starting a
     container, and with the scenario's THEN.

   User's words: "Do not weaken the scenario to accommodate the old implementation."
3. **"available" is never saved by any write.** The check catches a committed transaction and a plain `Put`
   alike.
4. **The finalize compares all 16 record keys** (`types.ExclusiveVolumeRecordKeys`), not only the state key.
   - Points 3 and 4 make the tests fail when an implementation bypasses the conditional transaction.

**Hand-back check (task 8.1), user decisions (2026-12-17).** The main session's check found one contradiction in
this design (F1), one untested condition (G1), and seven choices the lead developer made without recording them. The
user approved all three below as one rework round, with the CALL_GRAPH wording fix, followed by review 9.2. M326's
scope and acceptance guarantees do not change. Rejected: F2, the data-node wait on the reclaim path, which cannot
happen, because only the attach transaction writes `home_node`, and only after that wait.
1. **F1: a refused finalize stays pending (decision 6, step 6; the failure table).**
   - The design said both "on refusal: no retry, since step 4 of the next attempt reads the new owner" and, in the
     failure table, "the release ends", on the premise that only a migration or an operator changes the record
     there. That premise was incomplete: a size or `last_snapshot` write of the storage controller
     (controllers/storage.go:591, :597), or a type or size change from `cca apply` (:234, :281), also refuses the
     finalize.
   - The released code then left the record `detaching`, naming a gone instance, until the agent restarted.
   - Now:
     - A refused finalize keeps the volume pending, dated by its cycle, and it is not retried in that cycle.
     - A later cycle reads the complete record again and decides from it, with a new transaction built from that
       read.
     - The release finishes if the record still says `detaching` on this node naming the stopping instance and the
       provider detach succeeds.
     - Any other owner or state ends it with no provider call and no write.
   - User's words: "never retry the old release blindly. If the fresh record shows that ownership has been handed to
     another instance or otherwise changed, the old release must not detach or overwrite the new owner's attachment."
   - The test: another writer changes only `size` before the `available` write. The first finalize is refused, the
     next cycle uses fresh revisions, and the release completes with the new size kept.
2. **G1: a stale record with no consumer is left alone (condition 4).** A guard test and a spec scenario. The record
   names an instance that is gone, on this node, and no instance on the node declares the volume. Such a record:
   - is not reclaimed by another node;
   - is not released or overwritten;
   - keeps its node, host path, home node and locality;
   - causes no provider detach.

   User's words: "This is intentional conservative behavior. Uncertain ownership must not cause CCattler to move or
   discard data."
3. **The lead developer's seven choices, approved:**
   1. A refused hand-over undoes the provider attach only if this hand-over acquired it. The same rule holds for a
      refused start claim and a refused running reclaim, because they share the helper, where M320 always undid.
      User's precision: "only undo a provider attachment that this operation newly acquired. Never detach a provider
      attachment that was already present and may be supporting a running consumer." So a provider that cannot
      answer (`IsAttached` error) counts as holding the volume, and nothing is undone. The local and simulator
      providers never return that error.
   2. The target's declaration is read with a `Get` of `desired/service/{svc}/volume/{V}`, for the revision the
      hand-over compares.
   3. `BuildVolumeHandOverTransaction` also reports whether it could build the transaction (false for a revision
      ≤ 0).
   4. The pending set is dated by the reconciliation cycle, so a release that went pending is not retried in the
      same cycle.
   5. A per-cycle view (`cycleView`: placements and containers) is passed to the release functions.
   6. The path and no-create rules of decision 3 apply only where the record names this node as the volume's data
      node.
   7. A hand-over from `detaching` does not compare the provider's returned path and does not check the directory
      again. User's precision: "retain the full-record concurrency protection, including the recorded host path.
      The new instance must use the same recorded path, not a stale or independently reconstructed one." The
      hand-over compares all 16 record keys, `mount_path` included, and writes no path. The target's container
      mounts the recorded `mount_path` (`lookupVolumeHostMountPath`).

**Patterns review 9.3, user decisions (2026-12-17).** The review found one Medium defect, one conflict with a project
rule, and one Low graph slip. The user approved all three as one consolidated rework round, followed by the main
session's independent check and a targeted patterns re-review of these findings and their fixes. M326's functional
requirements do not change, and the specs stay as they are. Codex is recorded as unavailable (usage limit), not as a
failed review. No push or release is approved.
1. **A pending shared-volume entry clears when the removed instance's teardown is done (decision 8).**
   - Before: the sweep kept a shared volume's entry while any attachment of this node existed, the attachments of
     placed or running instances included. A transient failure of the scan after a successful attachment delete
     therefore left the entry pending for as long as another instance on the node used the volume. Every cycle then
     read all of `observed/volume/`.
   - Now: an attachment of an instance that is placed here or has a container is not pending teardown work. User's
     words: "another instance using the volume does not mean the removed instance still has pending teardown work."
     Only an attachment that the sweep deletes, or defers within this cycle, keeps the entry.
   - A regression test, kept from the reviewer's 20-cycle probe, follows this sequence:
     1. two instances on one node share a volume;
     2. the first is removed and its attachment deleted;
     3. the follow-up scan fails once, and the volume goes pending;
     4. the store heals while the second instance keeps using the volume.

     It checks four things:
     - the entry clears;
     - the second instance's attachment stays;
     - the provider never detaches the volume while the second instance uses it;
     - after the store heals, the sweep reads all records at most once for the finished teardown.

     It fails before the fix and passes after it.
2. **An untagged test-support package is allowed when only tests import it (option (a)).**
   - `types/volumetest` stays untagged. Tagging it would also tag its importers, and the tests in
     agent/agent_test.go would leave the ordinary `go test ./...` run.
   - User's words: "I don't want every test in `agent/agent_test.go` to disappear from ordinary test runs just to
     satisfy the build-tag convention."
   - The invariant: no production executable depends on the package. `go build ./...` compiling the package on its
     own does not break it.
   - The exception becomes enforceable. An automated test fails when a production Go file (any non-`_test.go` file
     outside the package) imports it, or when a release executable's dependency graph contains it. The release
     executables are every `go build` target and tag set in `.github/workflows/release.yml`.
   - The exception and its test are documented next to M304 D3 in design/Anti-pattern.md "No Dead Code", and in
     design/TESTING.md, the project's test-package convention.
3. **CALL_GRAPH teardown order.** The removal line no longer lists instance data before volume step B. The graph
   shows `removeInstanceDataIfSupported` after `finishVolumeReleases`, as agent/agent.go runs them. Only the graph
   changes.

### Closing run 9.7 (user decision, 2026-12-19)

Run 50463160531 is a full passing run, but it starts from an empty etcd store and empty node-local volumes, so it
cannot show D4. The user chose a manual in-place upgrade on the deploy VMs. 9.7 does not close with D4 marked "not
shown". User's reason: "M326 specifically repairs legacy attachment ownership. We should demonstrate that repair
against preserved real storage, not infer it from a clean deployment or unit tests alone."
- The run's other four 9.7 results stay recorded as passed. D4 is pending real-node verification.
- Required evidence:
  1. Deploy `v1.118.0` with redis and write a marker into its persistent volume.
  2. Record the volume record, instance ID, host path, node and marker.
  3. Replace the binaries with baa76f4c without wiping etcd, containers or volume data.
  4. Restart the agent and let normal reconciliation run.
  5. Verify: the legacy attachment is reclaimed; the record becomes `attached` and names the new instance; the
     original host path is kept; redis mounts the existing directory, not a new empty one; the original marker is
     still readable; no other node claims the volume.
- Capture the records before and after and the relevant agent logs. 9.7 closes when the upgrade succeeds.

## Noticed, not in scope

- containerd `Status` maps any load error to `ErrNotFound` (containerd.go:145).
- How the storage controller force-migrates a volume of an unreachable node (storage.go:316) is unchanged.
