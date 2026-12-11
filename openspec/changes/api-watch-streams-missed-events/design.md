# Design: M310 — API Watch Streams Hide Missed Events

## Context

See proposal.md "Why". The current shape (graphs: `AUTHZ_GRAPH.md` "handleWatch", `AUDIT_GRAPH.md` "Follow mode",
`CALL_GRAPH.md` "Watch consumers"):

```
cluster /api/watch, /api/events/stream ─→ WatchMultiplexer.Subscribe(prefix) ─→ sharedPrefixWatcher (one store watch
                                                                               per prefix, 256-slot store channel)
   fanOutEvents: for each store event, for each subscriber: deliverEvent (non-blocking into a 64-slot channel;
                 after a drop, the marker only before the next event); returns when the store channel closes
team /api/watch ─→ tenant.OpenTeamFactStream (own store watch; ends on the marker, M296 D5, M305)
/api/audit?follow ─→ auditStore.Watch("audit/") directly
handlers: cluster watch skips markers (admitWatchEvent); events and audit skip what does not decode;
          all three return silently when the channel closes
CLI: streamCloseTracker: close frame → print the reason, exit 1; no close frame → exit 0
```

Constraints:
- Every multiplexer consumer is an API stream, and after this change each one ends on the marker. No consumer keeps
  reading a multiplexer channel after a marker.
- The close frame "events may have been missed; reconnect" (`streamClosedEventsMayBeMissed`) and the CLI's handling
  of it already exist (M216, M296 D5).
- Each API replica has its own multiplexer, and no state is shared between replicas.

## Goals / Non-Goals

**Goals:**
- One rule for every API stream: a possible gap ends the stream with the close frame, after the events held and
  before any later one.
- The multiplexer has no copy of the store's marker rule, and no timer.

**Non-Goals:**
- Changing the store watch contract (M305), or the team stream's filter.
- Resuming a stream across a gap on the server.

## Decisions

### D1: A lagging subscriber is ended, not resumed (the Kubernetes "close the slow watcher")

The first event the fan-out cannot hand to a subscriber ends that subscription:
- The fan-out goroutine marks the subscriber ended and closes its `lagged` signal. From then on it skips it: no
  later event is ever offered to it.
- The subscriber's own goroutine (the one in `Subscribe` that already owns closing the channel) waits for its request
  context or for `lagged`.
  - On `lagged`, it sends one `EventOverflow` with a blocking send that also selects on the request context.
  - The marker therefore goes in right after the events the subscriber holds, as soon as the reader frees one slot,
    with no later write and no timer.
  - Then it waits for the context, removes the subscriber and closes the channel, as today.
- Only the fan-out goroutine sends before `lagged` is closed, and only the subscriber's goroutine sends after. That
  goroutine closes the channel only after its own send has returned, so no send can race a close.
- One marker per subscription, so "once per gap" holds by construction.

**Why not the store's rule (an owed marker retried until it fits)?**
- It exists for consumers that keep reading after a marker: the runner and the agent (M305 D5).
- No multiplexer consumer does that. Keeping a subscription alive after its gap would only feed the client events it
  must discard.
- The retry rule would need a timer in the fan-out and a third copy of the marker rule, which M310 removes instead.

**Why not export `deliverWatchEvent` from `store`?** It would keep the subscriber alive past the gap, which is what
this decision removes.

**The shared store watch retires on any sign of a gap.** When it delivers `EventOverflow` or `EventCompacted`, or its
channel closes while subscribers remain, the fan-out goroutine:
1. takes the multiplexer's mutex and removes the shared watcher from the prefix map, but only if the map still holds
   this watcher;
2. marks every current subscriber ended, with the same `lagged` path;
3. cancels the store watch.

So a shared watcher with a gap is never reused. Lock order is always the multiplexer mutex, then the shared
watcher's mutex, the same as `Subscribe`. A `Subscribe` that races a retirement therefore either joins before it and
is ended, or comes after it and opens a fresh store watch.

The subscriber goroutine's cleanup deletes the prefix entry only when the map still holds its own shared watcher.
Today it deletes unconditionally, and that would drop a newer watcher's entry after a retirement.

### D2: A subscriber holds as many events as a store watch

`store`'s `defaultWatchChannelCapacity` (256, `2 * TransactionOperationLimit`, M305 D2) is exported as
`store.WatchChannelCapacity`, with the same value and stores unchanged. The multiplexer's subscriber buffer uses it
instead of its own 64.
- One transaction at the operation limit then reaches a caught-up cluster stream whole.
- Without this, D1 and D3 would end every cluster `cca watch` on any `cca apply` of more than 64 changes under its
  prefix.

Memory cost: one 256-slot channel of `store.Event` per open cluster stream. Streams are capped at 1000 per replica
and 32 per principal (M225).

### D3: One SSE loop for every fact stream

The three handlers share one loop, which `streamWatchEventsAsSSE` becomes. Today the cluster watch, the event
stream and audit follow each have their own copy, three places in all (CLAUDE.md no-duplication rule). The loop:
- returns silently when the request context ends (the client is gone, and there is nobody to tell);
- for `EventOverflow` or `EventCompacted`, ends with the close frame "events may have been missed; reconnect";
- when the channel closes while the request is open, ends with the same close frame;
- otherwise hands the event to the stream's own writer.
  - Cluster watch: a readable-key check, then a JSON event.
  - Team watch: `TeamStreamFilter.AdmitEvent`, whose error ends the stream with its own reason, as today.
  - Event stream: decode, then the service filter.
  - Audit follow: decode, then the audit and tenant filters.
  - An entry that does not decode is still skipped. Only markers end the stream.

Every stream end the loop causes is logged at Info, with the stream kind and the reason.

### D4 (for the user's decision): the CLI reports a stream that ends without a close frame

`streamCloseTracker` would exit 1 with "stream ended without a close frame" when the stream ends and no close frame
came. This applies to `cca watch`, `cca events --follow` and `cca audit --follow`.
- After D3, the server never ends these streams without a frame while the client is reading. So a bare end means a
  lost connection or a stopped server, which is also a possible gap.
- This reverses M216's recorded choice, "a stream that just ends exits 0 as before". The sub-case of
  `TestStreamCommandsReportServerClose` that asserts exit 0 would change, recorded with the user's decision.
- If the user declines, the CLI requirement keeps only its "close frame" scenario, and the
  `cmd/cca/TestStreamCommandsReportEndWithoutCloseFrame` task is dropped.

### D5: `/api/audit?follow` is in scope, with the same end

It keeps its own store watch on the audit store. Since M305 that watch delivers its marker on an idle store, so D3
alone fixes it. A resume from the last delivered sequence is a non-goal.

### D6: The inventory no longer allows a deferred API stream

`TestEveryProductionWatchConsumerIsClassified` drops its exception for an `API stream` entry without a behavioural
test, and gains the sub-case `API stream without test fails`. The four M310 rows get their tests:

| Row | Behavioural tests |
|---|---|
| `Server.handleWatch` | `api/TestClusterWatchEndsOnIdleStoreAfterMissedEvents` |
| `Server.handleEventStream` | `api/TestEventStreamEndsOnIdleStoreAfterMissedEvents` |
| `Server.handleAuditFollow` | `api/TestAuditFollowEndsOnIdleStoreAfterMissedEvents` |
| `WatchMultiplexer.createSharedWatcher` | `api/TestClusterWatchLaggingReaderDoesNotAffectOthers`, `api/TestClusterWatchesRecoverWhenTheSharedWatchEnds` |

Their overflow response in the `CALL_GRAPH.md` table becomes "ends the stream with the close frame" (the
multiplexer's: "ends the lagging subscriber; retires on a store gap"). The table and the inventory change together.

## Flow

This change alters Flow 39 in `design/runtime-invariant-flows.md`, "A watch consumer learns of lost events (M305)".
Its "Not covered here: M310" line becomes an API-stream branch:

```
multiplexer fan-out: subscriber full → subscriber ended (no later event) → its goroutine: held events, then one
                     EventOverflow (blocking send, request context) → handler
                     store EventOverflow / EventCompacted / closed channel → shared watcher retired, every
                     subscriber ended the same way; next Subscribe opens a fresh store watch
handler (cluster watch, team watch, events, audit): marker or closed channel → close frame "events may have been
         missed; reconnect" → CLI prints the reason, exits 1
```

## Failure cases

| Case | What happens |
|---|---|
| Reader stalls, store then idle | Held events, then `EventOverflow` once a slot frees, then the close frame. The client exits 1. |
| Reader stalls, writes continue | The fan-out never offers the subscriber another event after the first drop. The stream ends after the held events. |
| Client disconnects while the marker waits | The subscriber goroutine's send also selects on the request context, so it returns, cleans up and closes the channel. No goroutine leak. |
| The shared store watch overflows, is compacted or closes | The shared watcher is retired, and every subscriber's stream ends with the close frame. The next stream opens a fresh store watch. |
| `Subscribe` races a retirement | Lock order (multiplexer, then shared watcher): the subscriber is either ended with the others, or joins a fresh watcher. |
| The last subscriber of a retired watcher leaves | Cleanup deletes the prefix entry only when it still holds that watcher, so the fresh watcher stays registered. |
| Opening the fresh store watch fails | `Subscribe` returns the error, and the handler answers 500 as today. |
| Server shutdown closes the store | Open streams end with the close frame. Clients exit 1 and reconnect to another replica or after the restart. |
| Connection lost (no close frame) | With D4: the CLI exits 1, "stream ended without a close frame". Without D4: exit 0, as today. |
| An event that does not decode (events, audit) | Skipped, as today. Only markers and a closed channel end a stream. |

## Store keys

The change writes nothing. It reads through watches:
- the client's readable prefix (`/api/watch`), written by controllers, agents and `cca apply` paths;
- `event/`, written by the event projector;
- `audit/`, written by the audit logger.

No write is added, so there is no new fencing and no per-cycle output budget.

## Risks / Trade-offs

- [A slow client's stream now ends instead of silently skipping events] → That is the fix. The 256-slot buffer (D2)
  keeps ordinary bursts and one maximal transaction from ending a caught-up stream.
- [A store-level gap on a shared watch ends every cluster stream on that prefix at once] → Those streams all missed
  the same events, so each must reconnect. The shared store channel only fills if the non-blocking fan-out falls
  256 events behind, which needs a stalled goroutine rather than a slow client.
- [D4 turns a lost connection into exit 1] → A follow stream has no normal end, so exit 0 only hid the gap. This is
  for the user to decide.

## Migration Plan

None. The close frame and its CLI handling are already deployed (M216, M296), so older CLIs handle the new ends.
Rollback is a revert.

## Decisions with the user

Pending: D1–D6 are proposed. Nothing is approved yet.
