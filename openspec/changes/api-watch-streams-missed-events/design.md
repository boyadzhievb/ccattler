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

### D4 (approved 2026-12-11, option A): the CLI reports a stream that ends without a close frame

`streamCloseTracker` exits 1 with "stream ended unexpectedly without a close frame; reconnect" when the stream ends
remotely and no close frame came. This applies to `cca watch`, `cca events --follow` and `cca audit --follow`.
- After D3, the server never ends these streams without a frame while the client is reading. So a bare end means a
  lost connection or a stopped server, which is also a possible gap.
- Every event received before the end is printed first, as today. The message goes to stderr, then the command
  exits 1.
- A server close frame keeps its current output: "stream ended by the server: <reason>", exit 1.
- **Remote versus local end.** The three commands set no client timeout and install no signal handler. So Ctrl-C
  ends the process through the default signal action, and no Go code runs that could report a remote end. The read
  loop therefore ends only:
  - on a remote EOF or a connection error, which gets the new message;
  - on the scanner's own limit, a line over `sseMaxLineBytes` (`bufio.ErrTooLong`), which is a local error. It is
    reported as such ("stream line longer than 4 MiB"), exit 1, and never as a remote end.

  If one of the commands ever adds local cancellation, that path must exit without this message.
- This reverses M216's recorded choice, "a stream that just ends exits 0 as before". The sub-case of
  `TestStreamCommandsReportServerClose` that asserts exit 0 changes, as the user approved.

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
| Connection lost (no close frame) | The CLI prints what it received, then "stream ended unexpectedly without a close frame; reconnect", and exits 1 (D4). |
| An SSE line over 4 MiB (local scanner limit) | The CLI reports the local error and exits 1. It is never reported as a remote end. |
| Ctrl-C | The process ends through the default signal action, with no stream-end message. |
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
- [D4 turns a lost connection into exit 1] → A follow stream has no normal end, so exit 0 only hid the gap (approved
  by the user).

## Migration Plan

None. The close frame and its CLI handling are already deployed (M216, M296), so older CLIs handle the new ends.
Rollback is a revert.

## Decisions with the user

- **2026-12-11, the user approved M310, option A:** D1–D6 as described, including D4.
  - **D4 conditions:**
    - the message is "stream ended unexpectedly without a close frame; reconnect";
    - it applies only to a remote end while the client is still connected, never to a local cancellation or
      Ctrl-C;
    - all three commands are tested, and events received before the end are still printed before the non-zero exit;
    - a server close frame keeps its current behaviour and reason.
  - The user approved reversing M216's exit-0 sub-case of `TestStreamCommandsReportServerClose`. It was
    compatibility behaviour, not a guarantee that an interrupted stream completed.
  - **Retirement of a dead shared watcher is required:** a closed store watch must not stay registered as usable,
    and its readers must be told that their stream ended.
  - **The security audit stays.** Authorization is unchanged, but the change alters a network-facing stream
    lifecycle, isolation between readers, buffering and cleanup. The audit checks for leaks, interference between
    readers and failure to end.
  - **Implementation is not yet approved.** Section 1 runs first. Implementation starts only after its tests are
    shown failing on the base commit at the stop point (task 1.12).
- **2026-12-12, the user's go for section 2** (task 1.12), after section 1 was shown failing on the base.
- **2026-12-12, a test-harness race in 1.5, fixed (the user):** `TestEventStreamsEndOnStoreMarker` failed at random
  on a correct implementation ("the store watch did not take injected event type 0").
  - Cause: ending on the marker cancels the stream's store watch, so `controlledWatch.forwardEvents` exits and the
    test's next `inject` waits for the test's timeout. The test was measuring the harness's lifetime, not the
    product's behaviour.
  - Fix, with the user's three requirements:
    1. The forwarder exposes a reliable completion signal on every exit (cancellation, end request, inner channel
       closed).
    2. `inject` waits for delivery or for that signal. The signal stops the wait promptly and is never reported as
       a delivery.
    3. The assertion "only fact 0 was delivered" stays. The test must still fail on the base, where the watch stays
       open and the later fact reaches the stream.
  - No product assertion or expected stream behaviour changes.
- **2026-12-12, review item (the user):** `TeamStreamFilter.AdmitEvent`'s marker branch is no longer reached from
  `handleWatch`, because the shared SSE loop handles markers first. Establish whether it is dead code or a required
  path that was disconnected, and do not leave it unexplained.
- Section 2 commits are implementation progress, not approval of the milestone. The correctness, patterns and
  security reviews (3.4) stay.
