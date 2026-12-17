# Design

## Context

See proposal.md, "Why". The current code paths, from the graphs (CALL_GRAPH "ensureVolumesAttachedForInstance",
SCHEDULING_GRAPH home-node pin, BACKUP_GRAPH StorageController):

- `ensureVolumesAttachedForInstance` (agent/agent.go:1933) runs only on the start path. It reads the volume's state,
  then calls `attachExclusiveVolumeForInstance` (:1974). That function calls `types.WriteObservedVolume`, which makes
  one Put per key (types/codec.go:490). It then records the home node in a separate create-only transaction whose
  error is only logged (`recordVolumeHomeNode` :2040), and deletes the migration source in a separate Delete.
- A running instance's volume is never read again by its agent. A volume attached before Flow 26, or whose home-node
  write failed, keeps no home node for as long as its instance runs.
- The storage controller (`reconcileVolumeMigration`, controllers/storage.go:318) migrates an exclusive `attached`
  volume whose node is unreachable. It does not read the home node.
- The scheduler (`applyVolumeHomeNodeConstraints`, scheduler/scheduler.go:1936) pins a service only to a recorded home
  node.
- `TestAgentInstanceWritesAreGuarded` (agent/instance_write_guard_test.go) allows a store Transaction only in listed
  agent functions, and lists `WriteObservedVolume` as the only `types` writer the agent may call.

Flows altered: [Flow 26](../../../design/runtime-invariant-flows.md#flow-26-node-local-volume-home-node) (the home
node may be missing; locality; the controller safeguard; the repair) and
[Flow 40](../../../design/runtime-invariant-flows.md) bullet "Interrupted attach (M316 2.5)", which is replaced. The
text for both is under "Flow text" below and goes into runtime-invariant-flows.md before the implementation.

## Goals / Non-Goals

**Goals:**
- An attachment record is either whole or absent, and only the node the instance is placed on can create it.
- Ownership never depends on which agent commits first while a node may already hold the volume's data.
- A record left by an older agent recovers without anyone editing the store.

**Non-Goals:**
- Conditions on the detach (M326), shared volumes (Flow 14), moving data between nodes.
- Any storage-controller change other than the migration safeguard. Its other writers keep their current fencing.
- Unifying the cleanup's key list with the record key list (see "Noticed, not in scope").

## User decisions (2026-12-17, recorded verbatim in substance)

- **D1 — atomic attachment record (A).** One transaction saves the whole attachment, the home node included. It
  compares the complete record, absent keys included: a state-only compare is not enough, because during a recovery
  the state is already `attached`. The loser rereads. The winner must be entitled by the instance's placement:
  transaction order alone must not decide which node owns local data. A legacy `attached` record without a node is
  retried under these checks. A failed read stays an error. The detach becomes atomic with its unconditional
  semantics unchanged. M326 keeps the stale-detach problem.
- **D2 — the missing home node is in M320.** For a legacy record attached to the current node without a home node,
  the agent restores the home node with a conditional write. The storage controller must not migrate an attached
  legacy volume whose node is known but whose home node is missing. Until the home node is repaired, the recorded
  attachment node is the conservative placement constraint. If it becomes unavailable, the volume stays unavailable.
- **D3 — the M316 scenarios are rewritten.** The two per-write failure scenarios become "a failed attachment
  transaction saves nothing, the instance does not start, a later reconciliation retries". The scenario for "attached
  here without a host path" stays.
- **D4 — tests.** The four tests are:
  - legacy partial-record recovery;
  - atomic write failure;
  - concurrent recovery, in which the winner must be the legitimately placed node;
  - missing home node: repair, and no migration meanwhile.

  A planted record reproduces the persisted state of an interruption, not the interruption itself. Test names and
  docs keep the two claims apart.
- **Principle:** when attachment ownership or persistence metadata is uncertain, keep the workload unavailable rather
  than start it against an empty local directory.
- **Boundary:** NFS, M326 and the storage controller's other logic are out of scope.

## Proposed in this design, beyond D1–D4 (confirmed by the user 2026-12-17)

These follow from D1 and D2 but were not decided in those words. The user confirmed all five on 2026-12-17 with the
go for implementation ("approve all five, start the implementation").

1. **The new fact `observed/volume/{name}/locality`** (`node` | `network`). The controller and the scheduler need it
   to apply D2 without stopping the migration of network exclusive volumes (`cca storage-demo`). See decision 4.
2. **The scheduler's fallback pin** (decision 6). It reads D2's "conservative placement constraint" as a placement
   rule. Without it, a replacement placed on another node would wait for ever, even after the data node returned.
3. **The repair also runs for running instances** (decision 7). A volume attached before the upgrade is otherwise
   never revisited, and the controller safeguard would hold it for ever.
4. **No claim without a scanned placement** (decision 2). A placement revision of 0 refuses the attach.
5. **A refused claim undoes its provider-level attach** (decision 8).

## Decisions

### 1. The record read and the record-wide compare

`types` defines the exclusive record's fixed key list once: the root plus `state`, `size`, `node`, `instance`,
`mount_path`, `type`, `access`, `home_node`, `locality`, `migration_source`, `last_snapshot`, `used_bytes`,
`capacity_bytes`, `replica_count` and `replica_state`. That makes 16 keys. The `attachment/` subtree belongs to
shared volumes and is not part of the exclusive record.

The agent reads the record once: `ScanPrefixesAtOneRevision` over `observed/volume/{name}`, keeping only the root
and the keys under `observed/volume/{name}/`. It keeps each key's value and its revision.

The attach transaction carries one compare per listed key: the revision that was read, or 0 for a key that was
absent. A change to any key between the read and the commit fails the transaction. That includes a node written while
the state stays `attached`, and a key that was created.

The read's consistency does not matter for safety. Every condition is checked again at commit; a torn read can only
cause a refusal and a retry.

- Alternatives considered:
  - A state-only compare. Rejected by D1.
  - A prefix ModRevision compare, as etcd's `Compare(ModRevision(prefix).WithPrefix())`. It would cover any key
    under the prefix, but `store.Compare` has no such form. Adding one extends the store contract: every backend and
    the contract suite. That is too much for a bug fix.
  - A record-revision key that every writer bumps. It would need the storage controller's writers to change too
    (resize, snapshot and type), which is out of the D2 boundary.
- Consequence: a concurrent controller write to `type`, `replica_*`, `size` or `last_snapshot` makes the attach retry
  in the next cycle. Those keys change rarely (on a resize, a snapshot or a DSL change), so starvation is not a
  practical risk.

### 2. Placement entitlement in the same transaction

The attach transaction also carries `placementGuard(nodeID, instanceInfo)`, the revision of
`placement/node/{self}/{id}` that the agent's scan read. A move deletes that key (M267 R2-1). An agent whose
placement read is older than the move therefore cannot commit, whatever the order of the two commits.

With a placement revision of 0 there is no proof of placement. The attach is then refused: it is not committed
without a guard. Production scans always set the revision (agent/agent.go:740, placement_guard.go:95). This choice
affects only tests that build `placedInstanceInfo` by hand; they set the revision.

Two instances legitimately placed on two nodes, both claiming one exclusive volume, can only happen with an exclusive
volume on a service with more than one replica. There the first commit wins and the other agent waits, as today.
Decision 3 limits commit order to records where no node holds data.

### 3. The node-local data node

A shared pure function in `types` returns the node that holds a node-local volume's data: the home node, else the
recorded `node`, else `migration_source`, else none.

- The recorded node comes before the migration source. An older agent deletes the migration source after its record
  write and only logs a failure, so a record can hold both, and the node is the later attach.
- The agent, the storage controller and the scheduler all call this function, so the three cannot disagree.

The agent's exclusive attach decision, in order (network volumes skip step 2):

| # | Record read | Agent does |
|---|---|---|
| 1 | read fails | not ready; the reason names the read error; nothing written |
| 2 | node-local, data node is another node | wait; the reason is "volume {v} holds its data on node {n}" |
| 3 | `attached`, node = self, host path recorded | ready; restore a missing home node and locality (decision 7) |
| 4 | `attached`, node = another node | wait (unchanged) |
| 5 | `attached`, node = self, no host path | attach (M316 repair, now one transaction) |
| 6 | `attached`, no node | attach (M320 recovery) |
| 7 | `available` or `migrating` | attach |
| 8 | anything else | wait |

"Attach" means the provider's `CreateVolume` and `AttachVolume`, then the transaction of decisions 1 and 2. For a
node-local volume, it puts `home_node` = self when the home node was absent; the absence is already among the
compares.

### 4. The locality fact

Writing `observed/volume/{name}/locality` uses a typed enum, `VolumeLocality`, with the values `node` and `network`.
The attach transaction writes it from `provider.NodeLocal()`, and so does the repair. The storage controller and the
scheduler read it; the agent decides from its own provider.

- A record without locality was written before this change. The controller and the scheduler treat it as
  node-local: unknown counts as the unsafe case.
- Alternatives considered:
  - Deriving locality from `type`. Rejected: `type` is empty when the agent's default backend is used, and since
    M316 that default can be local-path (`--storage-backend`).
  - Recording a home node for network volumes. Rejected: a network volume has no home, and the pin would stop
    `cca storage-demo`'s migration.
- The cleanup (`reconcileVolumeCleanup`) deletes `locality` with the other keys. Any key left under a volume makes
  `collectObservedVolumes` see the volume again.

### 5. The storage-controller safeguard (D2)

`collectObservedVolumes` reads `home_node` and `locality`. `reconcileVolumeMigration` skips an exclusive `attached`
volume when all of these hold:
- it names a node;
- it has no home node;
- its locality is not `network`.

The volume stays `attached` to its node. Its instance is handled by the scheduler pin (decision 6). Migration of a
volume with a home node, and of a network volume, is unchanged.

### 6. The scheduler's fallback pin

`applyVolumeHomeNodeConstraints` collects a home node for each volume:
- the recorded home node, as today;
- else, for a volume that is not shared and whose locality is not `network`, the data node of decision 3.

The existing pin, its filter and the unplaced reason `volume_home_node_unavailable` then apply unchanged. A volume
with neither a node nor a migration source (a new volume) is not pinned.

### 7. Restoring a missing home node and locality

One agent helper restores the missing values with a conditional transaction:
- compares: `home_node` absent; `locality` at its read revision (or absent); `state` and `node` at the revisions read,
  with `node` = self; and the placement guard;
- ops: put `home_node` = self (node-local only), and put `locality` when it is absent.

The helper is called from:
- step 3 of the attach decision, on the start path;
- the running branch of `executeReconciliationCycle`, next to `warnRunningInstanceWithoutStorage`, for each declared
  exclusive volume of a running instance when the agent has a storage backend.

The running-branch check runs once per instance per agent process. It is marked done only when the record needs
nothing, is attached elsewhere, or the repair committed. A read error or a refused transaction is retried in the next
cycle. The mark is dropped with the other per-instance volume state, in `cleanupStaleVolumeGateState`.

### 8. A refused claim undoes the provider attach

When the store refuses the transaction (no error, not committed), the agent calls the provider's `DetachVolume`,
which is idempotent, as a best effort, and logs a failure. Otherwise the simulator would keep the volume bound to the
losing node and refuse the winner's `AttachVolume`.

After a transaction *error* the outcome is unknown, so the agent does not undo the attach. The next cycle rereads the
record: if the transaction committed, the record is attached here; if not, the agent attaches again, which is
idempotent on the same node.

### 9. The detach and `WriteObservedVolume`

`types.WriteObservedVolume` writes its keys in one transaction without compares. Its only production caller after
this change is the detach (state `available`, size), and its keys and unconditional meaning are unchanged (D1). The
36 test call sites keep their meaning.

The attach no longer calls it. A `types` builder returns the attach's compares and ops from the record read and the
new values, and the agent commits them.

### 10. The write-guard allow-list

`TestAgentInstanceWritesAreGuarded` changes:
- `Agent.recordVolumeHomeNode` is removed; it is folded into the attach transaction.
- The attach commit is added, with the reason "not an instance key: the volume record, record-wide compare and
  placementGuard".
- The home and locality repair is added, with the reason "not an instance key: create-only home_node and locality,
  with node, state and placementGuard".
- `WriteObservedVolume` stays the only allowed `types` writer. Every new transaction is in agent code, so the closed
  world still holds.

## Flow text (goes into runtime-invariant-flows.md first)

Flow 26 gets these additions:

```
observed/volume/{name}/locality = node | network  ← agent, in the attach transaction (or the repair);
                                                    absent = written before M320, treated as node
data node (node-local) = home_node, else node, else migration_source, else none

agent, exclusive volume (one record read):
  → node-local and data node is another node → wait, reason names it
  → attach = provider attach, then ONE transaction:
      compares: every record key at its read revision (absent = 0) + placement/node/{self}/{id}
      ops: state, node, instance, mount_path, usage, locality, home_node (if absent), DEL migration_source
      refused → nothing saved, provider DetachVolume, retry next cycle; error → retry next cycle
  → attached here, home_node or locality missing → conditional repair (start path, and running instances
    once per agent process)

storage controller: exclusive, attached, node set, no home_node, locality ≠ network → never migrated
scheduler: no home_node, not shared, locality ≠ network → pin to the data node (unplaced if down)
```

Flow 40's bullet "Interrupted attach (M316 2.5)" becomes: "the attach saves the record in one transaction
(Flow 26), so it is whole or absent. A record left by an older agent is repaired: 'attached here, no host path'
(M316) and 'attached, no node' (M320) are attached again under the record-wide compare and the placement guard."

## Store keys read or written

| Key (`observed/volume/{v}/…`) | This change | Other writers | Fencing |
|---|---|---|---|
| root, `state`, `node`, `instance`, `mount_path` | attach txn (put) | detach (root, state; unconditional); controller migration (state; deletes node, instance, mount_path); controller create (root, state); controller cleanup (delete) | attach: record-wide compare + placement guard; controller: runner compares each changed key's scanned revision (runner.go:622); detach unfenced (M326) |
| `size` | attach txn (put, value read) | controller create; resize completion (direct Put, storage.go:579); detach | attach compare; the resize Put is unfenced (unchanged) |
| `used_bytes`, `capacity_bytes` | attach txn | controller cleanup | attach compare |
| `home_node` | attach txn (create, node-local); repair (create) | controller cleanup; an operator moving data | absent-compare in both transactions |
| `locality` (new) | attach txn; repair (create) | controller cleanup | attach compare; repair absent-compare |
| `migration_source` | attach txn (delete) | controller migration (put); cleanup | attach compare; runner compare |
| `type`, `access`, `last_snapshot`, `replica_count`, `replica_state` | read and compared only | controller (type, replica_*, last_snapshot direct Put) | attach fails and retries on change |
| `placement/node/{self}/{id}` | compared only | scheduler, instance controller | placement guard |

## Worst-case output per cycle

| Writer | Change | Bound |
|---|---|---|
| Agent attach | one transaction per attached volume | 17 compares (16 record keys + placement), at most 10 puts + 1 delete: 28 ops, under etcd's 128 |
| Agent repair | one transaction per volume | 5 compares + 2 puts |
| Agent detach | one transaction | 3 puts |
| Storage controller | the safeguard only drops migration changes | output never grows |
| Storage controller | the cleanup gains one delete (`locality`) | 18 changes per removed volume instead of 17, plus attachments; the runner's 60-change cap and truncation apply as today |

Store writes go down: an attach was up to 8 Puts, a transaction and a Delete; it is now one transaction, which the
write rate limiter counts once. The running-branch repair reads each record once per instance per agent process.

## Failure cases

| Case | What happens |
|---|---|
| Attach transaction fails with an error | Nothing saved, or committed with an unknown outcome. Not ready, reason "waiting for volumes: …". The next cycle rereads the record and either finds it attached here or attaches again. |
| Attach transaction refused (record changed, or placement moved) | Nothing saved, provider attach undone, not ready. The next cycle acts on the new record. |
| Record read fails | Not ready, reason names the error, no write. A failed read is never "no node". |
| Agent dies before the commit | The record is as before; the restarted agent attaches. |
| Agent dies after the commit, before the start | The record is attached here with a host path; the restarted agent starts (step 3). |
| Two agents recover one record | Only the placed node's commit can succeed; the other is refused by the placement guard or the record compare. |
| Legacy node-local volume, no home node, its node unreachable | The controller does not migrate it, and the scheduler keeps the instance unplaced (`volume_home_node_unavailable`). When the node returns, the instance is placed there, attached (step 3) and the home node restored. |
| Legacy node-local record that names node X; the instance is already placed on Y from before the upgrade | Y waits with a reason naming X and never starts on an empty directory. The scheduler does not move an already-placed instance. Same remedy as Flow 26: an operator action, or the instance being replaced. |
| The data node was removed from the cluster for good | The instance stays unplaced, as Flow 26 does for a home node. Moving the data is an operator action (Flow 26). |
| Repair refused or failing | Retried next cycle. Until it succeeds, the safeguard and the pin hold. |
| Detach transaction fails | Nothing saved, the record stays attached here. The current error handling is unchanged (M326 territory). |

## Test plan

The first task group writes the tests named in the specs and records each one failing on the base commit (d1bf705f
or the then-current master). The four D4 tests:

1. `TestAgentRecoversLegacyRecordAttachedToNoNode`, plus the kept `TestAgentRepairsHalfWrittenExclusiveAttachment`.
   Each plants the persisted state an older agent leaves, through direct Puts in the test. Each test's doc comment
   says that it plants the persisted state and does not reproduce the interruption.
2. `TestAgentAttachTransactionFailureSavesNoPartialRecord`. `volumeFaultStore` gains a Transaction fault. The test
   snapshots the record before and after: no key changed, none added; no runtime start; the instance starts once
   after the fault clears. It replaces `TestAgentRetriesExclusiveAttachAfterHostPathWriteFailure` and
   `TestAgentAttachReturnsVolumeRecordWriteError` (D3).
3. `TestAgentConcurrentRecoveryOnlyPlacedNodeClaims`. Two agents share one store, and each has its own local-path
   provider in its own temp directory.
   - Agent B's placement read is from before the move to A. Both read the record; a barrier then lets both commit,
     in each order and together.
   - The test asserts the record names A, A's instance and host path, and home A; that B committed nothing; and that
     B started no container.
   - It runs on the memory store and, behind the `etcd_integration` tag, on etcd (`store/etcdtest`).
4. `TestAgentRestoresMissingHomeNodeOfRunningInstance`, `TestAgentHomeNodeRepairIsConditional` and
   `TestStorageControllerKeepsVolumeWithoutHomeNodeOnUnreachableNode`.

The existing migration tests (`controllers/storage_test.go`: `ForceDetachOnUnreachableNode`, `MigrationIdempotent`,
`MigrationCompletesOnReattach`, `SnapshotBeforeMigration`, `SimultaneousResizeAndMigration`) describe network volumes.
Their seed records gain `locality = network`, which states their precondition and does not weaken them. The new
safeguard test checks that the same records without locality do not migrate. The integration tests
(`integration/storage_test.go`) use the simulator through real agents, which now record `network`; they run
unchanged.

The deploy cluster has no case that plants a legacy record: that would mean writing raw store keys, which we don't
do. Its `deploy-run:volume-survives-recreation` exercises the new transaction on real etcd with local-path.

## Risks / Trade-offs

- [A legacy network volume without locality is not migrated until its agent repairs it] → The running-branch repair
  writes `network` on the agent's first cycle after the upgrade. `cca storage-demo` creates fresh volumes.
- [A record-wide compare retries on unrelated controller writes] → Those keys change rarely, and the retry costs one
  cycle.
- [The fallback pin can hold an instance on a node that is gone for good] → This is the intended Flow 26 behaviour
  (D2 principle). The unplaced reason says why.
- [A mixed-version cluster during an upgrade: an old storage controller can still migrate a legacy volume without a
  home node before a new agent repairs it] → The migration plan upgrades the control plane first. The window exists
  only for legacy records whose node is unreachable during the upgrade.

## Migration Plan

- Upgrade the control plane (server, controllers and scheduler) first, then the agents. With new controllers and old
  agents:
  - the controller treats the old agents' records, which have no locality, as node-local, and does not migrate an
    attached one without a home node;
  - old agents still write their home node separately, as before.
- New agents repair existing records on their first cycle. The upgrade needs no store migration step.
- Rollback: older code ignores `locality`. An older storage controller's cleanup leaves `locality` behind when a
  volume is removed, so the volume stays visible to that controller until the key is deleted. This is cosmetic and
  needs no manual action before rolling forward again.

## Recorded during apply

None of these entries changes a requirement. They correct design text that the implementation showed to be
inaccurate or incomplete. Each was recorded by the main session on 2026-12-17, in the verification after the
hand-back (tasks 7.1).

User decision 2026-12-17, at the stop after review round 1: the four entries are confirmed, based on the main
session's verification and the reviewer's assessment. They are implementation clarifications and do not weaken the
requirements. These guarantees must still hold:
- Attachment metadata is committed atomically, including the home node.
- Concurrent recovery cannot let a second agent overwrite the legitimate owner. The compare covers the complete
  record, including absent keys.
- An incomplete legacy record cannot cause a migration to an arbitrary node or a start against an empty directory.
- Detach becomes atomic without taking on M326's conditional-detach semantics.

- **Test plan: six migration tests describe network volumes, not five.** `TestStorageControllerNoSnapshotWithoutProvider`
  also migrates a volume that has no home node. It gets the same `locality = network` seed as the other five.
  - With the seed, it passes against the pre-implementation controller (cc23eb09). The seed states the test's
    precondition and does not weaken it.
  - Without the seed, the decision 5 safeguard keeps the volume, as it should.
- **Decision 3: the storage controller does not call the data-node function.** The bullet "the agent, the storage
  controller and the scheduler all call this function" holds for the agent and the scheduler only.
  - The safeguard of decision 5 runs only when the recorded node is set. The data node would then be that node, so
    the rule "no home node and locality ≠ network" says the same thing without the function.
- **Decision 7: the repair compares `home_node` at its read revision, not "absent".** The ops are unchanged: the
  repair puts `home_node` only when it is missing, and `locality` only when it is missing.
  - Under the literal compare, a record that has a home node but no locality would be refused every time. A record
    written before M320 by a node-local agent is exactly that.
  - The running-branch repair would then never mark the instance done. It would retry every cycle, with one record
    read and one refused transaction per instance.
  - The compare at the read revision is just as strict when the home node is absent (revision 0), and it still
    refuses any change made since the read.
- **The gate publishes the wait reason only when the start must wait.** The reason is `waiting for volumes: ` followed
  by the cause, which is the wait reason of the decision table or the error text of row 1.
  - Before M320, a bare `waiting for volumes` was published every cycle, before the attach, even when the volumes
    turned out to be ready.

## Noticed, not in scope

`reconcileVolumeCleanup` does not delete `observed/volume/{v}/type`. Any leftover key makes `collectObservedVolumes`
see the volume again, so cleanup may repeat for a removed volume. This is not verified. Reported to the user; it is not
part of M320.
