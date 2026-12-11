# Design: M305 — An Idle Store Never Reports Lost Watch Events

## Context

Both stores deliver watch events without blocking. When a consumer's channel is full, the event is dropped and an
`EventOverflow` marker becomes owed. The shared rule is `deliverWatchEvent` (store/watch_delivery.go): while the
marker is owed, every later event is dropped too, and the marker is sent just before the next event that fits (M230).
Nothing ever retries the marker by itself.

- **Memory store** (`broadcastEventLocked`, store/memory.go):
  - Delivery runs in the writer's goroutine, under `eventMutex`. The owed state is `factWatcher.overflowDetected`.
  - The only lock order is `dataMutex → eventMutex` (M304 2.10). `Close` takes `closeMutex → eventMutex`.
  - There is no goroutine per watcher, apart from the one waiting for the watch context.
- **etcd store** (`forwardEtcdWatchEvents`, store/etcd.go):
  - One goroutine per watch ranges over the clientv3 watch channel and calls `deliverWatchEvent` for each event.
  - It holds the owed state in a local variable, and its channel holds `defaultEtcdWatchBuffer` = 64.
  - A clientv3 response can carry many events, such as a catch-up after `WithRev`, or one transaction's changes. The
    loop pushes them faster than any consumer reads, so a response with more than 64 events drops the rest at once.
- **Consumers come in two kinds** (checked in the code on 2026-12-11):
  - **Trigger-only:** the runner (`forwardWatchEvents`, controllers/runner.go:324) and the agent (`runWatchLoop`,
    agent/agent.go:371).
    - Neither reads an event's contents. Every event, a marker included, only wakes a cycle, and every cycle reads
      the full current state from the store: the runner through one snapshot read (M265), the agent through its
      placements.
    - On a marker the runner marks its delta buffer overflowed. `drain` then discards every buffered event and forces
      a full cycle (controllers/delta_buffer.go:45). No controller implements `DeltaController` today.
    - Both keep reading the same channel.
  - **Incremental:** the event projector and the team watch apply event contents to state they hold. On a marker
    they drop the stream: the projector rescans and rewatches, and the team watch ends with the close frame
    (tenant/team_fact_stream.go:46, api/server.go).
  - The `Watch` comment in store/store.go:151-155 states only the incremental rule ("stop using it and cancel its
    context"), for every consumer. The `EventOverflow` comment calls the marker only "a hint". D5 settles both.
  - So every gap needs its own marker, and a marker must never be sent twice for one gap.
- **The contract suite** (M304) already runs `OverflowMarkerReachesIdleWatcher` on both backends as a strict gap
  (store/contract_gaps_test.go:43-44). `ResyncAfterCompactionConverges` limits its writer to 16 changes in flight
  (`resyncWriterInFlightLimit`).

## Goals / Non-Goals

**Goals:**
- An owed marker reaches the consumer as soon as it has room, without a later write, on both stores.
- It keeps its place in the stream: after the events the channel already holds, and before any later event.
- One marker per gap, also for consumers that keep reading after a marker.
- A caught-up watcher receives one transaction at the operation limit whole, on both stores.
- No known gap left in the store contract suite.

**Non-Goals:**
- Blocking delivery, or larger buffers to avoid overflow in general.
- A new event type, or a change to how consumers react to the marker.
- The API watch multiplexer, and cluster-scope streams that skip the signal: proposed separately (see the
  proposal).
- Progress notifications or bookmarks.

## Decisions

### D1: The owed marker is retried by itself, in each store's own delivery context

- **Memory store:**
  - When a drop makes a watcher owe the marker and no retry loop is running, the store starts one goroutine (the
    retry loop) under `eventMutex`.
  - Every `overflowMarkerRetryInterval` (100 ms) the loop takes `eventMutex`. For each active watcher that owes a
    marker, it tries to send `EventOverflow`. When the send succeeds, that watcher's owed state is cleared.
  - It exits when no watcher owes a marker or the store is closed. A watcher removed by its context or by `Close` is
    no longer in `activeWatchers`, so it is not retried.
  - The loop takes only `eventMutex`, which keeps the lock order `dataMutex → eventMutex`.
  - The marker goes in under the same lock as live delivery, so no event can slip in between the held events and the
    marker. Once it is sent the gap is closed, and the next drop starts a new gap.
- **etcd store:**
  - While a marker is owed, the forwarder goroutine waits on two things in one `select`: the next clientv3 response,
    and a send of `EventOverflow` on the output channel. The send is enabled only while the marker is owed (a nil
    channel otherwise).
  - The marker therefore goes in as soon as the consumer frees one slot. Responses that arrive meanwhile go through
    `deliverWatchEvent` as today: dropped while owed, or marker first.
  - The goroutine is the only sender on that channel, so ordering and one marker per gap hold without a lock.
  - It ends, as today, when clientv3 closes its channel: context cancelled, compaction or store close.
- **Shared code:** `deliverWatchEvent` stays the single rule for "event while owed". A second helper,
  `sendOwedOverflowMarker(sender) bool`, sends the marker only. The memory loop uses it, so the "try the marker"
  logic exists once.
- **Bound:** at most 100 ms after the consumer frees a slot on memory, and at once on etcd. The spec allows 2 s, the
  contract suite's `overflowIdleBound`.
- **Required properties** (the user, 2026-12-11), each checked by a test or by review against the code:
  1. The memory loop never blocks normal writes. It holds `eventMutex` only for one pass of non-blocking `trySend`
     attempts, never across a wait, and never sleeps holding the lock.
  2. The loop exits when no marker is owed, and exits cleanly when the store closes, with no send on a closed
     channel. Unit test: task 2.3.
  3. While retrying the marker, the etcd forwarder keeps observing cancellation (clientv3 closes its channel) and
     compaction (`CompactRevision` → `EventCompacted`, then return). The marker send is one case of the same
     `select` as the next response.
  4. A marker is never sent twice for one gap. It is never skipped because a later event arrived first: the later
     event takes the owed marker in front of it (`deliverWatchEvent`) and clears the owed state, so the retry finds
     nothing owed. Contract case `OverflowMarkerSentOncePerGap`: the consumer frees two slots, so the marker and the
     later change both fit whichever goes first.
     - With only one free slot, the marker takes it and the later change is dropped. That is a new gap with its own
       marker, so the consumer may read two markers in a row. This is correct, not a duplicate: the second gap began
       after the first marker went in. The test does not use that case.
  5. Tests check the order across two distinct gaps on the same watch, with an idle interval between them: held
     changes, marker 1, idle, held changes, marker 2, then a later change. Contract case
     `OverflowMarkerReachesIdleWatcherAgain`.
- **Alternatives:**
  - **Reserve one channel slot for the marker,** so it goes in at the moment of the first drop. No goroutine is
    needed, but the channel would hold one change fewer than its capacity, while the contract suite's helpers and
    M298's replay requirement read "the channel holds `cap` changes". Rejected: it changes an observable capacity and
    recorded tests.
  - **etcd `WithProgressNotify`, or Kubernetes-style bookmarks:** periodic revision events to every watcher. They
    report progress, not loss: consumers would still need the marker, and every consumer would handle a new event
    type. Rejected.
  - **Blocking delivery:** no drops, but a stuck consumer stalls the writer (memory) or makes clientv3's client-side
    buffer grow without bound (etcd). Rejected; buffers stay bounded.
  - **A goroutine per watcher in the memory store,** blocking on the marker send: it needs a second lock handshake to
    clear the owed state, with a window in which a new drop could go unmarked. Rejected for the single loop under
    `eventMutex`.

### D2: One watch channel capacity, 256, for both stores

- `defaultEtcdWatchBuffer` (64) and the memory store's `defaultWatchChannelBufferSize` (256) become one constant,
  `defaultWatchChannelCapacity` = 256, in package store. `MemoryStore.SetWatchChannelBufferSize` stays for tests.
- **Why 256:** it is at least twice `TransactionOperationLimit` (128). A watcher that has read everything then always
  receives one transaction's changes whole, on both stores.
- Today one runner transaction, one instance GC transaction or one resource-migration transaction (up to 128
  operations) can overflow an etcd watch under a single prefix. With D1 that would be a resync, not a loss, but a
  needless one.
- **Cost:** up to 192 more buffered events per etcd watch. A server holds one store watch per controller prefix and
  per open team stream, so a few dozen watches.
- Tested by the new case `TransactionAtLimitReachesCaughtUpWatcher`. It fails on etcd today, and the base results
  must record that.
  - The watcher is brought fully up to date first, then exactly one transaction of 128 operations under its prefix is
    committed, and all 128 events must arrive in order, with no overflow.
- **Scope of the guarantee** (the user, 2026-12-11): it covers a caught-up watcher and one transaction of the maximum
  size, nothing more. It does not promise that concurrent traffic or a slow consumer never overflows; that remains
  the marker's job (D1). The spec says so.
- **Alternative:** a bounded queue inside the etcd forwarder for any burst. It is more code, and it moves the overflow
  threshold away from `cap(channel)`, which the contract suite's fill helpers rely on. Not needed for convergence once
  D1 holds. Rejected for M305.

### D3: The contract suite closes its M305 gaps

- The two `OverflowMarkerReachesIdleWatcher` entries are removed in the same commit as the fix. The suite is strict,
  so it fails while they are still listed.
- `ResyncAfterCompactionConverges` loses its in-flight limit: `resyncWriterInFlightLimit`, the slot channel and
  `releaseInFlightSlot` where only that case used them. The writer commits as fast as it can.
  - This changes a test recorded passing in M304, as the user decided on 2026-12-10 (the M305 phase note).
  - The base result is recorded first: expected to fail intermittently on etcd, about 3 in 10 runs as in M304.
- The new case `OverflowMarkerReachesIdleWatcherAgain` covers a second gap after a first marker on the same channel:
  the runner and agent pattern.
- **etcd write limiter:** `defaultWriteBurstSize` is 1000. With a 256-slot channel, one fill (`2 × cap` = 512 puts)
  fits. The "again" case must stay under the burst with `cap + 1` puts for its second gap (512 + 1 + 257 = 770), or
  retry on `ErrWriteRateLimited` as `SnapshotReadSeesOneRevision` does.

### D4: The team watch needs no code change

`tenant.OpenTeamFactStream` reads the store watch directly. On `EventOverflow`, the stream already ends with the
close frame (`isMissedEventsSignal`, then `endTeamWatchStream`). With D1 the marker arrives on an idle store, so the
stream ends. The new test `api/TestTeamWatchEndsOnIdleStoreAfterMissedEvents` proves it on the memory store, with a
small watch channel.

### D5: The consumer contract names both kinds of consumer (the M298 clarification)

The user asked on 2026-12-11 to resolve the contradiction: M298's contract says every consumer drops the stream,
while the runner and agent keep reading.
- **Where it is:** the spec requirement "Consumers of a watch from a past revision resync on an overflow marker"
  covers only watches with a `StartRevision`, and the runner and agent open theirs without one. The contradiction is
  in the `Watch` comment in store/store.go, which states the drop-the-stream rule for every consumer, and in the
  `EventOverflow` comment, which calls the marker only "a hint".
- Both kinds of consumer stay, each with its own rule. The rules are stated once in store/store.go (`EventOverflow`
  and `Watch`) and in the spec `fact-store-watches`: M298's requirement stays as it is for incremental consumers,
  and a new requirement covers trigger-only ones.
- **Incremental consumer** (applies event contents to state it holds): on `EventOverflow` it drops the stream and
  cancels its context, discards that state, resyncs from a fresh snapshot and opens a new watch. This is M298's rule,
  unchanged.
- **Trigger-only consumer** (uses events only as wake-ups, and reads the full current state from the store in every
  cycle):
  - On every `EventOverflow` it runs a full cycle from a fresh read and may keep reading the same stream.
  - It keeps no state built from event contents. Anything it buffered from events before the marker is discarded, so
    no later event's contents are ever applied to state from before the marker.
- **Why in-place recovery is safe for a trigger-only consumer:** the store drops a change only after committing it,
  and sends the marker after the drop. So a read that starts after the consumer received the marker includes every
  dropped change. The runner's trigger channel holds one pending wake-up, so a marker that arrives during a cycle
  still causes one more cycle after it.
- **Condition** (the user, 2026-12-11): this holds only if the cycle the marker triggers reads fresh state. It must
  not reuse a cache or a snapshot pinned before the missed commit. Each trigger-only test proves it:
  - the change is committed before the marker, with no event for it;
  - every other trigger (resync ticker, agent interval, fallback fetch) is set far beyond the test's wait, so the
    cycle that sees the change is the marker's;
  - the consumer's own read path is used, caches included.

**Every production watch consumer** (checked in the code on 2026-12-11):

| Consumer | Kind | On `EventOverflow` today | M305 |
|---|---|---|---|
| Runner, `forwardWatchEvents` (controllers/runner.go:324) | trigger-only | marks the delta buffer overflowed, wakes a cycle; no production `DeltaController` | test |
| Agent, `runWatchLoop` (agent/agent.go:371) | trigger-only | runs a cycle that scans its placements | test |
| Keyring codec, `RunKeyringWatch` (security/envelope_codec.go:183) | trigger-only | ignores the event's contents, refreshes the keyring | test |
| Gate key syncer, `forwardGateTLSEvents` (agent/gate_key_syncer.go:306) | trigger-only | **ignored**: it signals only when the key contains the TLS marker, and a marker has no key. The 5-minute fallback fetch bounds the delay | fix and test |
| Event projector (controllers/event_projector.go:99) | incremental | rescans and rewatches (M298) | none |
| Team watch (tenant/team_fact_stream.go:93) | incremental | ends with the close frame (M296, M298) | idle test (D4) |
| Cluster `/api/watch`, `/api/events?follow` (multiplexer) | forwards to a client | skipped or ignored | M310 |
| `/api/audit?follow` (api/server.go:1458, store watch) | forwards to a client | ignored: the marker fails to decode as an audit entry and is skipped | M310 (found here) |
| `store.ChangeStream` (store/change_stream.go:72) | incremental | skipped | none: no production caller |

- **The gate key syncer fix** (confirmed by the user on 2026-12-11): a trigger-only consumer. On `EventOverflow` it
  runs a full key sync from the current store state, as on a TLS fact event, and infers nothing from the marker. It
  keeps its watches.
- **Tests that make it explicit**, one per trigger-only consumer:
  - `controllers/TestRunnerRunsFullCycleOnEveryOverflowMarker`;
  - `agent/TestAgentRunsFullCycleOnEveryOverflowMarker`;
  - `agent/TestGateKeySyncerSyncsOnOverflowMarker`: a TLS fact change missed in an overflow is in the delivery of the
    sync the marker triggers, within seconds, not after the 5-minute fallback;
  - `security/TestKeyringWatchRefreshesOnOverflowMarker`.
  - Each test feeds the consumer a watch channel it controls, over a real memory store. A change is committed to
    the store with no event for it, then the channel delivers a marker; this is done twice, with an idle interval
    between. After each marker the consumer runs a cycle (or signals) whose read includes the change, and it opens
    no new watch.
- **Rejected:** make the trigger-only consumers drop and reopen their watches on every marker. That brings no
  correctness gain, because their cycles read the full state anyway, and it adds churn at the moment the store is
  busiest.
- **Prior art:** this is Kubernetes' split. Controller-runtime reconcilers are level-triggered: an event only queues
  work, and Reconcile reads the current state (trigger-only). Informer caches build state from events, and relist and
  replace it when their watch breaks (incremental).

### D6: Every production watch consumer is classified by a test, and indexed in the call graph

- **Why** (the user, 2026-12-11): the gate key syncer (M176) ignored the marker for a month, because the rule lived
  only in a store.go comment and M298's audit covered only watches from a past revision. CLAUDE.md: "what must always
  hold gets a test, not only a rule" (as M267's `agent/instance_write_guard_test.go`).
- **The inventory** is one list in the test package: one entry per acquisition point, with file and function, kind
  (`incremental`, `trigger-only` or `API stream`), owning milestone, and the behavioural test (absent only while the
  owner milestone defers the handling: the API streams, M310, with `/api/audit?follow` among them).
- **The test,** `store/TestEveryProductionWatchConsumerIsClassified` (Go AST, `go/parser` and `go/ast`, no new
  dependency; it mirrors `agent/instance_write_guard_test.go`):
  - It finds every direct store watch: a `.Watch(` call whose third argument is a `WatchOption` literal, or a name
    that holds one (a parameter, a variable, or a name assigned a literal). That leaves out `Controller.Watch()` and
    the etcd client's own `Watch`. The name case was added on 2026-12-11 (user decision): the event projector passes
    a variable, and a literal-only rule missed it.
  - It follows helpers (the user's condition): any production function that returns a `<-chan store.Event` (in
    package store, `<-chan Event`) hands out a watch. Examples: `subscribeKeyringWatch`, `tenant.OpenTeamFactStream`,
    `WatchMultiplexer.Subscribe`, `Server.openWatchStream`, and the `StateStore.Watch` wrappers (`AuthorizedStore`,
    `PartitionedStore`). Every call to such a helper is an acquisition point too, so the consumer behind the helper
    is listed, not only the helper.
  - Helpers and the store implementations are listed separately as pass-through, with no kind of their own. The
    consumers behind them carry the classification.
  - It fails on an unlisted acquisition point (naming file, function and line), on a behavioural test that does not
    exist in the named package, and on an entry that matches no code.
  - Entries match by file and function, not line, so edits elsewhere in a file do not break it.
  - The inventory is a guard; it does not replace the behavioural tests.
- **The index:** `design/graphs/CALL_GRAPH.md` gets a "Watch consumers" table. Each row gives the acquisition point
  (file:function and line), classification, overflow response, behavioural test, and owner milestone. The same test
  parses the table and fails if a row is missing or extra, or if its classification, test or owner differs from the
  inventory. So there is one list, and the graph cannot drift from it. Line numbers and the response text are kept
  by the graph update rule, not by the test.
- **Expected unknown:** `store.ChangeStream` (store/change_stream.go:61) acquires a watch, skips markers, and has
  no production caller. It is reported at the section 1 stop point for the user to decide, not classified silently.
  Decided on 2026-12-11: it is deleted (below).
- **A point that serves two kinds** (found at the section 1 stop point): `Server.handleWatch` gets its watch through
  `openWatchStream`, which opens the team watch (incremental) or the cluster-scope `/api/watch` (API stream). One
  entry cannot carry both. The team watch is classified where it opens its store watch, inside
  `tenant.OpenTeamFactStream`: incremental, owned by M296/M298, with its existing tests. `handleWatch` is an API
  stream owned by M310.

## Flow

Task 2.1 adds **Flow 39, "A watch consumer learns of lost events (M305)"**, to `design/runtime-invariant-flows.md`:

```
write → delivery (memory: writer goroutine under eventMutex; etcd: forwarder goroutine)
  channel has room, nothing owed → event
  channel full → drop, marker owed; later events dropped while owed
  marker owed + room → marker (memory: next event or retry loop ≤ 100 ms; etcd: next response or select send)
consumer: EventOverflow → trigger-only (runner, agent): discard event-built buffers, full cycle from a fresh
          read, keep reading (D5); incremental (projector): rescan and rewatch;
          team watch: close frame "events may have been missed; reconnect"
```

- **What must hold:** a consumer never reads a change committed after a dropped one without first reading
  `EventOverflow`, and it reads that marker without a further write.
- **What must NOT happen:** a team stream that stays open and silently stale after a drop (the M298 "known limit").

Calls: `design/graphs/CALL_GRAPH.md`, "Memory Store Transactions and Watch Replay", plus the etcd forwarder.

## Failure cases

- **A consumer that never reads again:**
  - memory: the retry loop keeps trying every 100 ms until the watch's context is cancelled or the store closes. The
    cost is one `trySend` per owed watcher per tick.
  - etcd: the forwarder keeps draining clientv3 and dropping, and waits in `select`, until the watch ends.
- **Watch cancelled while a marker is owed:** memory: `removeWatcher` removes it, and the loop exits when no other
  watcher owes a marker. etcd: clientv3 closes its channel and the forwarder returns. Nothing leaks.
- **Store closed while the loop runs:** the loop sees the closed store at its next tick and exits. `Close` closes the
  watcher channels under `eventMutex`, so the loop never sends on a closed channel.
- **Compaction while a marker is owed (etcd):** clientv3 reports `CompactRevision`. The forwarder sends
  `EventCompacted` with a blocking send, as today, and returns. The consumer resyncs on either signal.
- **Many watchers overflow at once (memory):** one loop serves them all.
- **A drop during a retry tick (memory):** delivery and the loop share `eventMutex`, so the drop happens either
  before the tick, and the tick may send the marker, or after it, which starts a new gap with its own marker.

## Store keys

None: the change reads and writes no store key. No controller output changes, so the runner's change budget and the
etcd transaction limit are not affected.

## Risks / Trade-offs

- **An extra goroutine and ticker in the memory store while a marker is owed.** It is bounded to one per store and
  stops when nothing is owed. `go test -race` and the contract cases cover it.
- **Memory per etcd watch rises by 192 buffered events.** It stays bounded.
- **Test timing:** the idle cases wait up to 2 s; the memory retry is 100 ms, so the margin is wide. The etcd write
  burst limits fill sizes (D3).
- **A test that relied on "no marker without a write":** any such test found during apply is a recorded decision.
  Stop and report; do not change it silently.

## Decisions with the user

- 2026-12-10 (user, M304): M305 removes the gap entries, and the compaction-resync case with an unlimited writer must
  converge on both stores.
- **2026-12-11, the user approved M305** with D1 and D2, "with the M298 contract clarification". The user's
  conditions are recorded above:
  - D1 "Required properties" 1–5;
  - D2 "Scope of the guarantee" and the boundary test;
  - D5, the consumer contract with tests.
- The correctness and patterns reviews are enough; no security audit is needed.
- The API watch multiplexer, with cluster-scope `/api/watch` and `/api/events?follow`, is filed as its own bug
  milestone, M310, right after M305 in the bug queue. M310 is an API-layer fix, not a store-level one.
  `/api/audit?follow`, found while checking D5, is listed in M310 as a candidate; its scope is decided at M310's
  proposal, and it does not expand M305.
- **2026-12-11, final approval (the user):**
  - Task 2.10 is in M305. The gate key syncer is a trigger-only consumer: on `EventOverflow` it runs a full key sync
    from the current store state and may keep its watch. Its test proves that a TLS change missed in an overflow is
    picked up by the sync the marker triggers, without waiting for the fallback.
  - D6 (the classification test and the consumer index) is in M305, with the user's conditions: three kinds, an
    owning milestone and a behavioural test per entry, Go AST that follows helpers, and one inventory that the graph
    index is checked against. `/api/audit?follow` appears as an API-stream entry owned by M310.
  - Every trigger-only consumer's test proves that the marker-triggered cycle reads fresh state (D5 "Condition").
- **2026-12-11, at the section 1 stop point (the user, "Yes" to all four):**
  1. `store.ChangeStream` and its test are deleted in M305. It was added in M37, never had a production caller
     (CLAUDE.md "No dead code"), and skipped the marker.
  2. The team watch is classified at `tenant.OpenTeamFactStream`'s store watch (incremental), and `handleWatch` as an
     API stream owned by M310 (D6, "A point that serves two kinds").
  3. The D6 detection rule also matches a name holding a `WatchOption`.
  4. CI gets a step that runs `TestStoreContract/etcd/ResyncAfterCompactionConverges` without `-race`, 10 times.
     - On the base it failed on etcd in 7 of 20 runs without `-race`, and never with it. CI's tagged tier runs only
       with `-race`, so it could not catch a regression of the etcd burst fix.
     - 10 runs miss a 7-in-20 failure rate with a probability of about 1.3%.
- **2026-12-11, after the push runs (the user, "yes"):** the race in M230's test
  `api/TestTeamWatchEndsWhenEventsAreMissed/dropped_by_the_multiplexer` (tasks.md 3.3) is fixed in M305, as a
  test-only change (task 2.15).
  - The test waits until the multiplexer has offered every write to the stalled subscriber, and only then starts its
    reader. Its assertion stays the same.
  - The product fix for the multiplexer stays in M310.
  - Review round 1 starts after this fix is pushed, so the round covers it.
  - Two adjacent markers can be two distinct gaps, when the first marker took the only freed slot; that is not
    duplicate delivery (D1 property 4).
  - Implementation starts with the `lead-developer` subagent.
- **2026-12-11, at the archive (the user, "a"):** the overflow requirement in `fact-store-contract` was 538
  characters, over the 500 that `openspec validate --specs --strict` allows. The change itself validated, since the
  length is not checked on a modified requirement.
  - The requirement text is shortened to 389 characters with the same meaning, in the delta and the main spec.
  - The scenarios and their tests are unchanged.
