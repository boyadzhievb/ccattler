# Proposal: M305 — An Idle Store Never Reports Lost Watch Events

## Why

When a watch consumer falls behind and events are dropped, it is told so by an `EventOverflow` marker. Both stores
send that marker only together with the next event: the memory store in its live delivery, and etcd in its watch
forwarder, which carries live events and replay. If the dropped event was the last one and nothing is written
afterwards, the consumer never learns that it missed anything.

M304's store contract suite shows this on both stores: `OverflowMarkerReachesIdleWatcher` is a strict known gap on
`memory` and `etcd`. M304 also found that etcd's forwarder drops part of any burst larger than its 64-slot channel,
even while the consumer keeps reading. That is why M304's compaction-resync case had to limit its writer (user
decision 2026-12-10).

Who is exposed:
- Controllers are covered by the runner's forced full reconcile every 30 s.
- A team watch (`tenant.OpenTeamFactStream`, reading the store directly) is not covered: it stays silently stale
  until the next write under its prefix, instead of ending with its "events may have been missed" close frame.

The user ordered it right after M304 and before bug bundle 3 (2026-12-10).

## What Changes

- **The owed marker is delivered without a later write, on both stores.** As soon as the consumer has room, the
  marker goes in after the events it already holds and before any later event. Each gap gets its own marker, also
  for a consumer that keeps reading the same channel after a marker, as the runner and the agent do.
  - The two stores keep sharing one delivery rule (`deliverWatchEvent`).
- **A team watch that misses events on an idle store ends** with its close frame, through the store fix.
- **One transaction fits a caught-up watch on both stores.**
  - Both stores use one watch channel capacity of 256: the memory store's current default, while etcd's watch
    channel holds 64 today.
  - So a transaction at the operation limit (128) reaches a watcher that had read everything, whole and without
    `EventOverflow`, on both stores.
  - Today an etcd watch can overflow on a single transaction of more than 64 changes under its prefix.
  - This covers one transaction reaching a caught-up watcher only. Concurrent writes or a slow consumer can still
    overflow a watch, and the marker then tells the consumer.
- **The two M305 known-gap entries are removed.** M304's compaction-resync case writes without a limit and must
  converge on both stores.
- **The consumer contract names two kinds of consumer** (the user's M298 clarification, design D5).
  - An incremental consumer, which applies event contents to state it holds, drops the stream and resyncs (M298).
  - A trigger-only consumer, which reads the full state in every cycle (the runner, the agent, the keyring codec and
    the gate key syncer), runs a full cycle on every marker and may keep the stream.
  - `store/store.go` states both rules instead of one rule for every consumer, and each trigger-only consumer gets a
    test.
- **The gate key syncer reacts to the marker** (found while checking the contract; approved 2026-12-11). Today it
  ignores it, because it looks only at TLS fact keys, and a marker has no key; its 5-minute fallback fetch bounds
  the delay. With the fix, a marker triggers a full key sync from the current store state.
- **Every production watch consumer is classified by a test** (design D6, approved 2026-12-11).
  - One inventory names each acquisition point, direct or through a helper, with its kind, owning milestone and
    behavioural test.
  - A Go AST test fails on any unlisted consumer.
  - A "Watch consumers" table in `design/graphs/CALL_GRAPH.md` is checked against the inventory, so it cannot
    drift.
- **Not changed:** delivery stays non-blocking and every buffer stays bounded. A consumer that falls further behind
  than its channel still gets `EventOverflow` and resyncs; this change makes sure it is told. No new event type.

Out of scope:
- **The API watch streams: M310**, filed on 2026-12-11 as its own bug, right after M305.
  - The API watch multiplexer (`api/watch_multiplexer.go`, `deliverEvent`) has its own copy of the "marker with the
    next event" rule.
  - Its consumers ignore the signal anyway. A cluster-scope `/api/watch` skips missed-event signals by design
    (`admitWatchEvent`, api/server.go:951), and `/api/events?follow` does not check for them. So a cluster-scope
    `cca watch` never learns of missed events, idle or not.
  - `/api/audit?follow` (api/server.go:1458) reads the store directly and skips the marker too. It is listed in M310
    as a candidate.
- etcd progress notifications or Kubernetes-style bookmarks: periodic revision events to every watcher (see the
  design for why).
- A bounded queue in etcd's forwarder for bursts larger than one transaction.
- The runner's 30 s forced reconcile.
- M270's system-level tests.
- M306–M309.

Comparison with other systems:
- **etcd server:** a slow watcher is moved to an "unsynced" group and caught up from the MVCC history. It never
  drops, because the server holds the history. Its Go client then buffers without a bound.
- **Kubernetes watch cache:** a watcher whose buffer fills is closed ("forcing watcher close due to
  unresponsiveness"), and the client relists. Bookmarks only carry revision progress.
- **Consul:** blocking queries carry an index, so nothing is pushed and nothing can be dropped.

CCattler keeps Kubernetes' model (bounded buffers, a slow consumer resyncs). It closes the gap Kubernetes avoids by
closing the watch: the signal must reach the consumer even when no further event comes.

How it is proven done:
- the contract case `OverflowMarkerReachesIdleWatcher` passes on both backends with its gap entries removed;
- `ResyncAfterCompactionConverges` passes with an unlimited writer on both backends;
- the new cases `OverflowMarkerReachesIdleWatcherAgain` (two gaps with an idle interval between them),
  `OverflowMarkerSentOncePerGap` and `TransactionAtLimitReachesCaughtUpWatcher` pass on both backends;
- the new API test `TestTeamWatchEndsOnIdleStoreAfterMissedEvents` passes: a team watch that missed events on an
  idle store ends with its close frame;
- one test per trigger-only consumer shows a full cycle after every marker;
- the tagged `-race` CI run passes;
- a full Deploy Testbed run closes the milestone.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `fact-store-contract`:
  - "A watcher that falls behind learns of it before any later event" gains the bound without a later write; its
    idle scenario is no longer a known gap.
  - "Compaction ends a watch, and a rescan recovers" now needs an unlimited writer.
  - New: one transaction's changes reach a caught-up watcher whole.
  - "A known gap is explicit and strict": its "gap still open" scenario no longer uses the M305 entry as its
    example.
- `fact-store-watches`: new requirement "A trigger-only consumer runs a full cycle on every overflow marker".
- `service-ownership`: "A forced end of a team watch is reported to the client" also covers a missed event on an
  idle store.

## Impact

- **Code:**
  - `store/watch_delivery.go`: the shared rule gains the marker-only retry;
  - `store/memory.go`: retrying owed markers, and the capacity constant;
  - `store/etcd.go`: `forwardEtcdWatchEvents` and the capacity;
  - `store/store.go`: the `EventOverflow` and `Watch` comments state the two consumer rules;
  - `agent/gate_key_syncer.go`: `forwardGateTLSEvents` signals on a marker (if the user confirms).
- **Tests:**
  - `store/contract_watch_test.go`: the resync writer's limit is removed, and the three new cases are added;
  - `store/contract_gaps_test.go`: the entries are removed;
  - a new team-watch test in `api/`;
  - trigger-only consumer tests in `controllers/`, `agent/` and `security/`.
- **Docs:**
  - a new flow in `design/runtime-invariant-flows.md` for watch loss;
  - `design/graphs/CALL_GRAPH.md` (the memory store watch section, and the etcd store section if it lists the
    forwarder);
  - `design/TESTING.md` (Contract suites: no known gaps left).
- **Behaviour:**
  - the memory store runs one extra goroutine, and only while some watcher owes a marker;
  - each etcd watch holds up to 256 buffered events instead of 64;
  - no store keys, API shapes or flags change.
