# Proposal: M310 — API Watch Streams Hide Missed Events

## Why

Since M305, every store watch delivers its `EventOverflow` marker without waiting for another write. But three of
the four API streams built on store watches still hide a lost event from the client. A user running `cca watch`,
`cca events --follow` or `cca audit --follow` is never told that the output has a gap. The fourth, the team
`/api/watch`, already ends with a close frame (M296 D5); that frame is what this change reuses.

- **The API watch multiplexer** (`api/watch_multiplexer.go:171`, `deliverEvent`) keeps its own copy of the old
  "marker only with the next event" rule.
  - A subscriber whose 64-slot buffer filled learns of the drop only when another event arrives under the prefix,
    so on an idle prefix it never does.
  - When the shared store watch ends by itself (etcd compaction or cancellation), `fanOutEvents` (:191) returns,
    but the shared watcher stays registered. Its subscribers wait forever, and later subscribers to that prefix join
    a dead watch.
- **The stream handlers ignore the signal:**
  - cluster-scope `/api/watch` skips it (`admitWatchEvent`, `api/server.go:951`);
  - `/api/events/stream` (`cca events --follow`, :1667) and `/api/audit?follow` (`cca audit --follow`, :1495) fail
    to decode the marker as an entry and skip it;
  - all three end like a normal end of stream when their channel closes.

  Only the team `/api/watch` ends with the close frame "events may have been missed; reconnect".

The user ordered M310 right after M305, before bug bundle 3, as the API layer's own fix, not another store fix
(2026-12-11). M311 follows.

## What Changes

- **A multiplexer subscriber that falls behind gets one `EventOverflow` and then nothing more** (design D1).
  - The marker goes in after the events the subscriber already holds, without waiting for a later write.
  - After it, the subscriber gets no further events: every consumer of the multiplexer ends its stream on the
    marker. This is Kubernetes' "close the slow watcher".
  - Other subscribers of the same prefix are not affected.
  - The third copy of the marker rule (`deliverEvent`) is removed. No retry timer is needed.
- **When the shared store watch ends by itself, every subscriber gets `EventOverflow`** (D1). The shared watcher is
  then unregistered, so the next subscriber opens a fresh store watch.
- **A multiplexer subscriber holds 256 events, like a store watch** (D2). So one transaction at the operation limit
  (128) still reaches a caught-up cluster `cca watch` whole. Without this, every `cca apply` of more than 64
  changes under a watched prefix would end every cluster-scope `cca watch` once the handlers end on the marker.
- **The three streams end with the existing close frame** "events may have been missed; reconnect" (D3), on:
  - an `EventOverflow` or `EventCompacted` marker;
  - their watch channel closing while the request is still open.

  This covers cluster-scope `/api/watch`, `/api/events/stream` and `/api/audit?follow`. One shared SSE loop replaces
  their three copies.
- **The CLI is unchanged for the close frame** (D4). `cca watch`, `cca events --follow` and `cca audit --follow`
  already print the server's reason and exit 1 (`streamCloseTracker`, M216 and M296). No automatic resync is
  proposed in the CLI.
  - **Proposed, for the user's decision:** a stream that ends without any close frame (connection lost, server
    stopped) also exits 1, with "stream ended without a close frame", instead of exit 0. After this change the
    server never ends one of these streams silently, so exit 0 would only ever mean a lost connection.
  - This reverses a recorded M216 decision: `TestStreamCommandsReportServerClose` asserts that "a stream that just
    ends exits 0 as before". Its sub-case would change with the user's approval, and the change would be recorded.
- **`/api/audit?follow` is in scope** (D5; listed as a candidate when M310 was filed). It reads the audit store's
  watch directly. Since M305 that watch delivers its marker on an idle store, so the handler change is enough. An
  auditor following the log is a security-relevant reader that must not miss entries silently.
- **The watch consumer inventory no longer allows a deferred API stream** (D6).
  - The four M310 rows (`handleWatch`, `handleEventStream`, `handleAuditFollow`,
    `WatchMultiplexer.createSharedWatcher`) get behavioural tests.
  - `TestEveryProductionWatchConsumerIsClassified` then requires a test for every API stream row, and the
    "Watch consumers" table in `CALL_GRAPH.md` is updated with them.

Out of scope:
- The team `/api/watch` (`tenant.OpenTeamFactStream`): it already ends on the marker (M296, M305). Its tests stay as
  they are.
- A gap-free resume for `/api/audit?follow` from the last delivered sequence. Audit entries are sequential and
  immutable, so the server could rescan and continue. That is a feature for later; this change only makes sure the
  gap is reported.
- An automatic resync in `cca watch` (re-list, then continue). It would mix a snapshot into a change stream, which
  scripts cannot tell apart.
- Store changes: the store side was done in M305.
- `cca exec` and `cca logs` at team scope: M311.

Comparison with other systems:
- **Kubernetes API server:** a watcher whose buffer fills is closed ("forcing watcher close due to
  unresponsiveness"). A watch from a compacted revision gets `410 Gone`. Either way, the client relists; `kubectl get
  -w` ends rather than resuming silently.
- **etcd:** a watch whose revision was compacted is cancelled with `ErrCompacted`, and the client must re-read.
- **Consul:** blocking queries carry an index, so nothing is pushed and nothing is dropped. A client that sees the
  index jump re-reads.

CCattler follows Kubernetes: bounded buffers, a lagging stream is ended with an explicit reason, and the client
reconnects. Unlike a dropped TCP connection, the client always learns why.

How it is proven done:
- multiplexer tests on an idle store:
  - a stalled subscriber reads its held events and then one `EventOverflow`, within 2 seconds and with no further
    write;
  - it receives nothing after that, also under later writes;
  - another subscriber of the same prefix keeps receiving every event;
- when the shared store watch ends, every subscriber gets `EventOverflow`, and a new subscriber gets events from a
  fresh store watch;
- one handler test per stream (cluster `/api/watch`, `/api/events/stream`, `/api/audit?follow`), each on an idle
  store:
  - a stalled HTTP reader that missed events gets the close frame "events may have been missed; reconnect" within
    2 seconds of reading what was held, with no further write;
  - under later writes, it gets no event after the gap;
- a caught-up cluster `/api/watch` receives one transaction of 128 changes whole and stays open;
- `TestEveryProductionWatchConsumerIsClassified` passes with no deferred API stream left;
- every new test recorded failing on the base commit first;
- lint and the unit tests; a correctness and a patterns review;
- a full Deploy Testbed run closes the milestone.

## Capabilities

### New Capabilities
- `api-watch-streams`: what an API event stream (`/api/watch`, `/api/events/stream`, `/api/audit?follow`) does
  when events for it may have been lost, and what the multiplexer that serves the cluster-scope ones guarantees.

### Modified Capabilities
- `fact-store-watches`: "Every production watch consumer is classified and tested" no longer allows a deferred API
  stream without a behavioural test.

## Impact

- `api/watch_multiplexer.go`: subscriber end after a drop, end on a closed store watch, unregistering a dead shared
  watcher, buffer size.
- `api/server.go`: one shared SSE loop for the three streams; cluster `/api/watch`, `/api/events/stream` and
  `/api/audit?follow` end with the close frame.
- `store`: the watch channel capacity constant is exported for the multiplexer (no behaviour change).
- `cmd/cca/stream_close.go`: only if the user accepts the "no close frame exits 1" proposal (D4).
- Tests in `api/` (and `cmd/cca/` for D4); `store/watch_consumer_inventory_test.go`.
- Docs: Flow 39 in `design/runtime-invariant-flows.md` (its "Not covered here: M310" line); `CALL_GRAPH.md` "Watch
  consumers"; `AUTHZ_GRAPH.md` (`streamWatchEventsAsSSE`); `AUDIT_GRAPH.md` (follow mode); `OBSERVABILITY_GRAPH.md`.
- No API shape change: the close frame and its reason already exist. Clients that reconnect on it keep working.
