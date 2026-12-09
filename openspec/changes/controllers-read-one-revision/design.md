# Design

## Context

- **The read today.** `attemptSingleReconciliation` (controllers/runner.go:479) calls `scanFactsForController` (:603).
  That makes one `StateStore.ScanWithRevision` call per prefix of the controller's `Watch()` list and drops each
  call's revision. The facts are then sorted and passed to `Reconcile`/`ReconcileDelta`.
- **The guards don't cover it.** `buildReconciliationTransaction` (:620) guards each changed key by its scanned
  revision, and `appendInputKeyGuards` (:658) guards scanned keys only inside the controller's write domain. A
  decision based on two read-only prefixes read at different revisions commits unchecked (call tree:
  CONTROLLER_DATA_FLOW_GRAPH §1).
- **The store interface** (store/store.go) has `Scan` and `ScanWithRevision` per prefix only.
  - Implementations: `EtcdStore` (store/etcd.go:245, one `Get` with `WithPrefix`), `MemoryStore`
    (store/memory.go:295, one read lock), `security.AuthorizedStore` (authorizes, audits, delegates) and
    `chaos.PartitionedStore` (refuses while partitioned).
  - `types.GuardedStore` embeds the interface, so it inherits any new read.
  - The production controllers get the guarded store, which wraps the etcd store (cmd/cca/command_server.go:316, :473).
- **Prefix counts:** the largest watch list is the scheduler's, 12 prefixes (scheduler/scheduler.go:86); the endpoint
  controller has 5.
- **No flow covers the runner** in design/runtime-invariant-flows.md yet; this change adds one (Flow 38, task 4.3).

## Goals / Non-Goals

**Goals:**
- Guarantee C1 of the consistency contract: every reconcile sees all its watched prefixes at one store revision.
- The same behaviour on the etcd and memory stores, so unit tests see what production does.
- No new failure mode: a failed read commits nothing, as today.

**Non-Goals:**
- **C2, read-set guards (M269):** read-only inputs that change after the read still don't fail the commit.
- **C3 absence guards and C6 leader fencing:** M180.
- **C4 unchanged writes:** bundle 2 (M266, M298).
- **Other multi-prefix readers:** `/api/status` (M175) and instance attribution are not moved to the new read.
- **Delta controllers' events** (`ReconcileDelta`) are unchanged: the events are collected before the read, so the
  read is at least as new as they are.

## Decisions

### D1: one read-only transaction per reconcile, not "first scan, then `WithRev`"

The milestone text (and the contract draft) suggested reading the first prefix, then the others with etcd `WithRev`
at its revision, and restarting the snapshot when that revision is compacted. This design reads all prefixes in
**one read-only etcd transaction**, one range operation per prefix, instead.
- **Why:** etcd executes a transaction's operations at one revision, and a transaction without writes is served
  through the linearizable read path like a plain `Get`, with no Raft proposal. So:
  - one round trip per reconcile instead of up to 12 (the scheduler);
  - no older revision is pinned, so no compaction can happen between two prefix reads, and no compaction-restart
    path or test is needed;
  - the memory store has no multi-version history (it keeps current facts and an event buffer), so it can't serve a
    `WithRev` read. Reading all prefixes under its one read lock gives the same guarantee without adding one.
- **Alternative A, `WithRev` after the first scan (the milestone text):** two or more round trips. It needs a
  compaction restart path, and the memory store would need multi-version reads or a fake that always reports
  compaction for an older revision. Not chosen.
- **Alternative B, scan a common parent prefix:** the watch lists span `desired/`, `observed/`, `derived/` and
  `placement/`, so this would read nearly the whole store each reconcile. Not chosen.
- **Decided (user, 2026-12-09, proposal review): D1 approved** over Alternative A, with these conditions, carried into
  D2, D6, the spec and tasks:
  - on etcd, the snapshot revision is the top-level transaction response's header revision, not a range response's
    header;
  - the memory store holds one read lock while it collects every prefix and records the revision;
  - if any range fails, the whole read fails; a partial snapshot is never returned;
  - the tests use a concurrent writer that changes facts in two watched prefixes atomically, and every read sees
    either the complete old state or the complete new state;
  - the combined response size is measured with representative maximum-scale data, and response limits never cause
    a silent fall-back to independent scans (D6).

### D2: the store method

`ScanPrefixesAtOneRevision(ctx, prefixes []string) (*ScanResult, error)` on `StateStore`.
- It returns the facts of each prefix in the order given, each prefix's facts sorted by key, with the one revision in
  `ScanResult.Revision`. That is the same shape `scanFactsForController` builds today, so the runner's later steps
  don't change.
- Overlapping prefixes return their shared facts once per prefix, exactly as the per-prefix scans did.
- An empty list returns no facts and the current revision.
- **etcd:** `Txn(ctx).Then(OpGet(prefix_i, WithPrefix, WithSort(key, ascend))…).Commit()`; each response's range is
  converted as `ScanWithRevision` converts its `Get`.
  - `ScanResult.Revision` is the top-level `TxnResponse.Header.Revision`, never a range response's own header.
  - It does not touch the write limiter (no write).
- **memory:** one `dataMutex.RLock()` around reading `currentRevision` and every prefix's `collectFactPointers`, then
  copies outside the lock, as `ScanWithRevision` does.
- **All or nothing:** any error fails the whole call and returns no facts, never a partial result. That covers the
  transaction itself, a response over the client's receive limit (D6), and converting any range's key-values.

### D3: the operation limit

- The limit is etcd's default `--max-txn-ops`, 128, which store/ already names `TransactionOperationLimit`
  (store/memory.go:32). A named constant `MaxPrefixesPerSnapshotRead = TransactionOperationLimit` documents why the
  read shares it; no second literal 128.
- More prefixes are refused before any read, with an error naming the count and the limit, on both stores. The read
  is never split, because a split read is exactly the bug.
- `cmd/cca/TestEveryServerControllerWatchFitsOneSnapshotRead` walks `coreControllers()` and the optional controllers
  the server adds (command_server.go:442-470), so a controller that grows past the limit fails in CI, not on a
  cluster.

### D4: wrappers and test doubles

- **`security.AuthorizedStore`:**
  - authorizes `PermissionRead` for every prefix before reading, with the same check and the same audit entry
    (`scan`, prefix) as `ScanWithRevision`;
  - a denied prefix refuses the whole read (fail-closed, nothing returned), and the denial is audited.
- **`chaos.PartitionedStore`:** `checkPartition` first, then delegates.
- **`types.GuardedStore`:** inherits through the embedded interface; reads are never guarded.
- **Test doubles** that implement `StateStore` field by field get the method:
  - `agent/agent_test.go` `watchClosingStore` delegates to its inner memory store;
  - `integration/ha_resilience_test.go` `slowStore` delays like its other reads, then delegates.
- Doubles that embed the interface inherit the method. Where a double intercepts `ScanWithRevision` to inject
  interleavings (the attribution tests), the runner is not under test, so nothing changes for them.

### D5: the runner

- `scanFactsForController` calls `ScanPrefixesAtOneRevision(ctx, controller.Watch())` once and returns its facts. A
  read error returns as today: the attempt fails before any change is computed, and the cycle's back-off applies.
- Guards, write-domain checks, budget and commit are unchanged.
- The snapshot's revision is not used further in M265. C2 (M269) may use it later.

### D6: response size, measured; no fall-back

- **What changes:** the per-prefix scans returned the same facts in up to 12 responses, so the largest single message
  was the largest prefix. The snapshot read returns them all in one gRPC message, so the largest message is now the
  sum.
- **The limits:**
  - the client's receive limit is clientv3's default, `math.MaxInt32` (store/etcd.go:73 sets none);
  - the etcd server's send limit is also `math.MaxInt32`;
  - etcd's `--max-request-bytes` (1.5 MiB) limits requests, not responses.
- **No fall-back:** a response over a limit fails the read whole (D2). The reconcile commits nothing and reports the
  error, as for any failed read. The store never retries as one read per prefix, because a split read is the bug this
  change fixes. Test: `store/TestEtcdScanPrefixesFailsWholeWhenResponseTooLarge`.
- **Measured (task 5.3):** the scheduler's read, the largest watch list (12 prefixes, including every node and
  instance fact it watches), at **100 nodes and 10,000 instances**.
  - Why that scale: the benchmark's large-cluster tier starts above 100 nodes (cmd/cca/command_benchmark.go), and
    design/dsl-reference.md calls instance counts in the tens of thousands untested. It is the edge of what CCattler
    claims.
  - The data: a simulated cluster converges on the memory store with 10 nodes and 100 instances. The facts under
    the scheduler's prefixes are copied into etcd 100 times, with node and instance IDs rewritten, so the shapes and
    the facts per instance are the real ones.
  - Recorded: the transaction response's protobuf size, the read time, and today's largest single-prefix response
    for comparison.
  - Acceptance: the response is at most a tenth of the smaller limit. Otherwise the work stops and goes to the user.
    A fall-back is not an option.
  - **Correction (main session, 2026-12-09, at the 5.3 run):** "100 nodes" above is an arithmetic slip. 100 copies
    of a 10-node cluster are 1,000 nodes, and the test measures 1,000 nodes and 10,000 instances. More nodes means
    more facts, so the measurement errs high. Services are not rewritten either, so the 100 copies share 10
    services; a separate run with service names rewritten as well measured the 1,000-service case (below).
  - **Measured (2026-12-09, etcd 3.5.16, on 1588c3c):**

    | Run | Facts | Response | Read time | Largest single prefix |
    |---|---|---|---|---|
    | The committed test (10 shared services) | 118,020 | 14,336,436 B (13.7 MiB) | 315 ms | 11,209,209 B |
    | Services rewritten as well (1,000 services) | 120,000 | 14,600,582 B (13.9 MiB) | 300 ms | 11,259,409 B |
    | After review P2 (58f3c22): the real call's response captured, services rewritten | 120,000 | 14,600,482 B (13.9 MiB) | 389 ms | 11,259,309 B |

    The bound is 214,748,364 B, so the response is about 1/15 of the bound and 1/147 of the limit. The largest
    single prefix is already about 77% of the combined response, so the per-prefix scans' largest message was of
    the same order: the one message is about 1.3 times the old largest one. Accepted.

## Flow

New **Flow 38: A reconcile reads one snapshot (M265)** in design/runtime-invariant-flows.md:
- the trigger (watch event, resync, initial);
- `attemptSingleReconciliation`;
- one `ScanPrefixesAtOneRevision` over `Watch()`;
- sort;
- `Reconcile`;
- the guards, then the commit.

**What must hold:** every fact a reconcile sees comes from one store revision; a failed read commits nothing. The
flow links C2-C8 to M269/M180 as not yet guaranteed.

## Failure cases

| Case | What happens |
|---|---|
| The store read fails (etcd unavailable, leader change, context cancelled) | The attempt returns the error before computing changes; nothing commits; the controller's retry back-off applies (unchanged) |
| An atomic transaction commits while the read is in flight | etcd serves all ranges at one revision, either before or after it; the memory store's read lock orders it before or after the whole read |
| More than 128 prefixes | Refused with an error before any read; the controller can't reconcile; the server test fails first in CI |
| Compaction | Not applicable: the read is at the current revision, nothing older is requested |
| Partitioned (chaos tests) | Refused like every other read |
| Authorized store, one prefix denied | Whole read refused, denial audited |
| A very large response | Same total size as the per-prefix scans today, now in one message. Over the client's receive or the server's send limit (`math.MaxInt32` each), the whole read fails, nothing commits, no per-prefix fall-back (D6); measured at 100 nodes and 10,000 instances |
| One range of the transaction fails | etcd fails the transaction as a whole; the call returns the error and no facts |

## Store keys

- **No key is added, removed or written by this change.** The runner reads the same prefixes it read before. Their
  writers, and how concurrent writes are fenced, are unchanged; the commit-time guards are as in Context.
- **Worst-case output per cycle is unchanged.** No controller's changes or the 60-change budget move, because only the
  read changes.

## Risks / Trade-offs

- **One larger etcd response instead of several smaller ones.** The scheduler's read (12 prefixes, including all
  instance and node facts) becomes one response of the same total size. The peak memory per read on the server and
  the client is the sum, not the largest prefix. D6 measures it at the scale CCattler claims; a cluster big enough to
  matter would already need M175-style bulk reads.
- **A slightly longer etcd read-index hold for one transaction** versus several short ranges. etcd serves read-only
  transactions concurrently, and the total work is the same.
- **Interface growth:** one more method on `StateStore`. Every implementation is listed in D4, and the compiler finds
  any missed one.
- **D1 departs from the milestone's suggested mechanism.** The user approved it on 2026-12-09; the guarantee is
  unchanged.
