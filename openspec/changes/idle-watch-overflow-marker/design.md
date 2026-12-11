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
- **Consumers:**
  - The runner (controllers/runner.go:338) and the agent (agent/agent.go:399) keep reading the same channel after a
    marker and trigger a full reconcile.
  - The event projector and the team watch resync or end. The team watch ends with the close frame
    (tenant/team_fact_stream.go:46, api/server.go).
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

## Flow

Task 2.1 adds **Flow 39, "A watch consumer learns of lost events (M305)"**, to `design/runtime-invariant-flows.md`:

```
write → delivery (memory: writer goroutine under eventMutex; etcd: forwarder goroutine)
  channel has room, nothing owed → event
  channel full → drop, marker owed; later events dropped while owed
  marker owed + room → marker (memory: next event or retry loop ≤ 100 ms; etcd: next response or select send)
consumer: EventOverflow → runner and agent: full reconcile, keep reading; projector: rescan and rewatch;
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
- Waiting for the user's approval of this proposal: D1–D4, and the API multiplexer kept out of scope, to be proposed
  as its own bug milestone.
