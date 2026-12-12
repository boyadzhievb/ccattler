# Tasks

Milestone M310. Design: [design.md](design.md). Spec deltas:
- [specs/api-watch-streams/spec.md](specs/api-watch-streams/spec.md)
- [specs/fact-store-watches/spec.md](specs/fact-store-watches/spec.md)

The user approved M310 on 2026-12-11 (option A: D1–D6 with D4 and its conditions), recorded in design.md "Decisions
with the user". Implementation is approved only after the stop point (1.12). Base commit: the commit that records
the approval. Every tagged run uses `ETCD_BIN` (etcd v3.5.16, as pinned
in CI). Stream tests stall an HTTP reader the way `api/TestTeamWatchEndsOnIdleStoreAfterMissedEvents` does. Every
"within 2 seconds" uses one named constant, measured from the moment the reader has taken the held events.

## 1. Tests first (record each result on the base commit before section 2)

- [x] 1.1 Write `api/TestClusterWatchEndsOnIdleStoreAfterMissedEvents`: a cluster-scope `/api/watch` through the
  multiplexer, a stalled reader, more than a subscriber holds, then no write. Verify on the base: it fails, with no
  close frame (the cluster stream skips the marker, and the multiplexer's marker waits for a later event).
  Result (2026-12-11, lead-developer; base a33164f): `go test -race -count=1 -run
  '^TestClusterWatchEndsOnIdleStoreAfterMissedEvents$' ./api/ -v` → FAIL (2.01 s): `idle store:
  /api/watch?prefix=desired/service/ stayed open 2s after the 64 held events, with no close frame`. Same with
  `-race -count=3` (3 of 3; all nine api tests together: 27 of 27 runs FAIL in 108 s, each within its 2 s bound,
  no hang, no race; handoff/m310/section1_results.md).
- [x] 1.2 Write `api/TestEventStreamEndsOnIdleStoreAfterMissedEvents` (`/api/events/stream`). Verify on the base:
  it fails, with no close frame.
  Result (2026-12-11, lead-developer; base a33164f): `go test -race -count=1 -run
  '^TestEventStreamEndsOnIdleStoreAfterMissedEvents$' ./api/ -v` → FAIL (2.01 s): `idle store: /api/events/stream
  stayed open 2s after the 64 held events, with no close frame`. `-race -count=3`: 3 of 3 FAIL.
- [x] 1.3 Write `api/TestAuditFollowEndsOnIdleStoreAfterMissedEvents` (`/api/audit?follow=true` on its own store
  watch). Verify on the base: it fails (the marker does not decode and is skipped).
  Result (2026-12-11, lead-developer; base a33164f): `go test -race -count=1 -run
  '^TestAuditFollowEndsOnIdleStoreAfterMissedEvents$' ./api/ -v` → FAIL (2.00 s): `idle store:
  /api/audit?follow=true stayed open 2s after the 4 held events, with no close frame` (the audit store's watch
  channel is set to 4 slots). `-race -count=3`: 3 of 3 FAIL.
- [x] 1.4 Write `api/TestEventStreamsSendNothingAfterMissedEvents` (sub-cases `watch`, `events`, `audit`) with
  numbered facts and a writer that keeps going. Verify on the base: each sub-case fails, with a fact after the gap
  delivered or no close frame.
  Result (2026-12-11, lead-developer; base a33164f): `go test -race -count=1 -run
  '^TestEventStreamsSendNothingAfterMissedEvents$' ./api/ -v` → FAIL, every sub-case for both causes. `watch` and
  `events`: `delivered fact 67, committed after the first missed fact 64` and `stayed open 2s after the held facts,
  with no close frame`. `audit`: `delivered fact 7, committed after the first missed fact 4`, and no close frame.
  `-race -count=3`: 9 of 9 sub-cases FAIL.
- [x] 1.5 Write `api/TestEventStreamsEndOnStoreMarker` (per stream: `EventOverflow` and `EventCompacted` from the
  store watch). Verify on the base: the cluster watch, events and audit sub-cases fail.
  Result (2026-12-11, lead-developer; base a33164f): `go test -race -count=1 -run '^TestEventStreamsEndOnStoreMarker$'
  ./api/ -v` → FAIL in all six sub-cases (`watch|events|audit` × `overflow|compaction`): `stayed open 2s after the
  store's <marker> marker, with no close frame` and `delivered facts [0 1], want only fact 0 (fact 1 came after the
  marker)`. `-race -count=3`: 18 of 18 FAIL.
  Harness race, fixed (2026-12-12, lead-developer; the user's decision in design.md "Decisions with the user"):
  - Race: on a correct implementation (b5ed8ab) the sub-cases failed at random with "the store watch did not take
    injected event type 0" (the inject of fact 1 after the marker; 1 of 6 in one `-race` api run).
  - Cause: ending on the marker cancels the stream's store watch (multiplexer retirement, or the audit handler's
    deferred cancel), so `controlledWatch.forwardEvents` returns and the next `inject` waited for the test timeout.
  - Fix (test-only, `api/api_stream_harness_test.go`): `forwardEvents` closes `forwarderDone` in a defer, so on every
    exit (context cancelled, end requested, inner channel closed). `injectUnlessEnded` waits for the forwarder to
    take the event or for `forwarderDone`, and reports `false` on completion, never a delivery; `inject` (fact 0,
    the marker, 1.6) still requires the event to be taken. Only the post-marker fact 1 uses `injectUnlessEnded`.
    The assertions ("delivered facts …, want only fact 0", the close frame) are unchanged.
  - Still fails on the base: worktree of 3172875 (a33164f's production code, no production file differs) with the
    fixed harness applied: `go test -race -count=1 -run '^TestEventStreamsEndOnStoreMarker$' ./api/ -v` → FAIL in
    all 6 sub-cases, each with "delivered facts [0 1], want only fact 0 (fact 1 came after the marker)"
    (api_stream_missed_events_test.go:159) and "stayed open 2s after the store's <marker> marker, with no close
    frame" (:153). Worktree removed afterwards.
- [x] 1.6 Write `api/TestEventStreamsEndWhenTheirWatchCloses` (sub-cases `watch`, `events`, `audit`). Verify on the
  base: each ends without a close frame and fails.
  Result (2026-12-11, lead-developer; base a33164f): `go test -race -count=1 -run
  '^TestEventStreamsEndWhenTheirWatchCloses$' ./api/ -v` → FAIL in each sub-case, none with a close frame. `audit`
  ends at once, a bare end of stream (`ended without the close frame (a bare end of stream)`). `watch` and `events`
  never end (`stayed open 2s after its store watch closed, with no close frame`): on the base the multiplexer's
  fan-out returns when the store channel closes, but the subscriber channels stay open until the request ends. For
  these two the base cause is "never ends", not "ends without a frame" as the task says. `-race -count=3`: 9 of 9.
- [x] 1.7 Write `api/TestClusterWatchesRecoverWhenTheSharedWatchEnds`, with a store wrapper whose shared watch
  channel the test closes. Verify on the base: the earlier streams get no close frame, and the third stream gets
  no event (it joins the dead watcher).
  Result (2026-12-11, lead-developer; base a33164f): `go test -race -count=1 -run
  '^TestClusterWatchesRecoverWhenTheSharedWatchEnds$' ./api/ -v` → FAIL (4.00 s): `stream 1` and `stream 2 stayed
  open 2s after the shared watch ended, with no close frame`; `the third stream received no event within 2s of
  fact 1 (store watches opened for it: 0; 0 means it joined the ended shared watch)`. `-race -count=3`: 3 of 3.
- [x] 1.8 Write `api/TestClusterWatchLaggingReaderDoesNotAffectOthers`. Verify on the base: it fails because the
  stalled stream never ends, while the other stream receives every fact. Record that the second half passes.
  Result (2026-12-11, lead-developer; base a33164f): `go test -race -count=1 -run
  '^TestClusterWatchLaggingReaderDoesNotAffectOthers$' ./api/ -v` → FAIL (2.01 s) with exactly one error: `the
  stalled stream stayed open 2s after its 64 held facts, with no close frame`. The second half passes: the reading
  stream's checks (all 68 facts in revision order, not ended, no close frame) report nothing. `-race -count=3`: 3
  of 3, the same single error.
- [x] 1.9 Write `api/TestClusterWatchReceivesTransactionAtLimitWhole` (one 128-operation transaction to a caught-up
  cluster stream). Verify on the base: it fails with fewer than 128 puts, because the 64-slot subscriber buffer
  overflows.
  Result (2026-12-11, lead-developer; base a33164f): `go test -race -count=1 -run
  '^TestClusterWatchReceivesTransactionAtLimitWhole$' ./api/ -v` → FAIL (2.01 s): `the stream delivered 65 of the
  transaction's 128 puts: [1 … 65]` (64 buffered plus the one the handler held; the fan-out logged `watch
  subscriber channel full, dropping event`). `-race -count=3`: 3 of 3.
- [x] 1.10 Write `cmd/cca/TestStreamCommandsReportEndWithoutCloseFrame` (sub-cases `watch`, `events --follow`,
  `audit --follow`): a stream that sends one event, then ends with no frame.
  - It asserts: the event is printed on stdout; stderr has "stream ended unexpectedly without a close frame;
    reconnect"; the exit code is 1.
  - Verify on the base: exit 0 with no message, so each sub-case fails.
  - Record the approved change to `TestStreamCommandsReportServerClose`'s exit-0 sub-case; change it in 2.5, not here.
  Result (2026-12-11, lead-developer; base a33164f): `go test -count=1 -run
  '^TestStreamCommandsReportEndWithoutCloseFrame$' ./cmd/cca/ -v` → FAIL in `watch`, `events_--follow` and
  `audit_--follow`, each with `stderr "", want "stream ended unexpectedly without a close frame; reconnect"` and
  `exit 0, want 1`; the stdout check (the event `web` printed) passes. `-count=3`: 9 of 9. Approved change recorded,
  not made: the plain-end check of `TestStreamCommandsReportServerClose` (`want 0`) becomes exit 1 with the new
  message in 2.5. It is unchanged here and passes on the base (`go test -count=1 -run
  '^(TestStreamCommandsReportServerClose|TestWatchReportsForcedTeamStreamEnd)$' ./cmd/cca/` → ok).
- [x] 1.11 Add the sub-case `API stream without test fails` to
  `store/TestEveryProductionWatchConsumerIsClassified`. Verify on the base: it fails, because an `API stream` entry
  without a test is accepted today.
  Result (2026-12-11, lead-developer; base a33164f): `go test -count=1 -run
  '^TestEveryProductionWatchConsumerIsClassified$' ./store/ -v` → FAIL only in `API_stream_without_test_fails`:
  `violations [], want ["entry sample/direct.go consumeDirectly names no behavioural test"]`; the other five
  sub-cases pass. `-race -count=3`: 3 of 3.
- [x] 1.12 Stop point and implementation gate: report every result of section 1, with commands and output, to the
  main session. The main session reruns them on the base and shows them to the user. Section 2 starts only on the
  user's go.
  Main-session check (2026-12-11, HEAD 3172875 = base a33164f plus tests only: no production file differs):
  - Script: `scratchpad/m310/verify-section1.sh`. Each test was run once, the api tests with `-race`.
  - All 11 fail for the cause their task names, matching the subagent's results: 1.1–1.3 "stayed open 2s after the
    held events, with no close frame"; 1.4 "delivered fact 67, committed after the first missed fact 64"; 1.5
    "delivered facts [0 1], want only fact 0"; 1.6 watch and events stay open and audit ends bare; 1.7 "store watches
    opened for it: 0"; 1.8 only the stalled stream fails; 1.9 "65 of the transaction's 128 puts"; 1.10 "exit 0, want
    1"; 1.11 "violations [], want [...names no behavioural test]".
  - `TestStreamCommandsReportServerClose` passes unchanged.
  - 1.6 differs from its task text: on the base, watch and events never end, because the multiplexer never closes
    subscriber channels. The test is right for the spec; the difference is recorded.
  - The audit cases use a real memory store with a 4-slot watch channel (`SetWatchChannelBufferSize`), so the
    store's own M305 marker produces the overflow.
  - Waiting for the user's go before section 2.
  - The user's go: 2026-12-12 ("go"). The user deferred the start of section 2 until the weekly usage limit resets
    (2026-12-12, "weekly"). It runs in a fresh session, and the subagent commits after each task.

## 2. Implementation (each task ends with its tests passing)

- [x] 2.1 D2: export `store.WatchChannelCapacity` (256) in place of `defaultWatchChannelCapacity`; the memory and etcd
  stores use it unchanged. Verify: `go test -race -count=1 ./store/`, and the tagged `TestStoreContract` on both
  backends, pass.
  Result (2026-12-12, lead-developer): renamed in `store/watch_delivery.go`, `memory.go`, `etcd.go` and the graph
  constant tables (BACKUP, HA, EXTENSIBILITY, CALL) and Flow 39; value unchanged. `ETCD_BIN=… go test -race -count=1
  -tags etcd_integration -run '^TestStoreContract$' ./store/ -v` → ok (63.5 s), `TestStoreContract/etcd` and
  `/memory` PASS, 65 PASS, 0 FAIL. `go test -race -count=1 ./store/` → one failure only, the section 1 test
  `TestEveryProductionWatchConsumerIsClassified/API_stream_without_test_fails` (1.11, still failing for its stated
  cause until 2.6); every other store test passes. Lint (gofmt, vet, golangci-lint untagged and tagged): 0 issues.
- [x] 2.2 D1, the lagging subscriber:
  - The multiplexer's subscriber buffer becomes `store.WatchChannelCapacity`.
  - The fan-out ends a subscriber at its first missed event (ended flag, `lagged` closed, never offered another
    event). The subscriber's goroutine sends one `EventOverflow` with a blocking send that selects on the context.
  - `deliverEvent` and the multiplexer's own marker rule are removed.
  - Verify: multiplexer unit tests with `-race` pass:
    - held events, then one marker, then nothing, also under later writes;
    - a context cancelled while the marker waits ends the goroutine and closes the channel, with no leak
      (goroutine count back to the start);
    - another subscriber of the same prefix gets every event.
  - Then 1.8 and 1.9 pass.
  Result (2026-12-12, lead-developer): `api/watch_multiplexer.go`: subscriber buffer `store.WatchChannelCapacity`;
  `watchSubscriber{ended, laggedSignal}`, `offerEvent`, `endSubscription`; `awaitSubscriptionEnd` in the Subscribe
  goroutine (one blocking EventOverflow send that also selects on ctx, then waits for ctx); `deliverEvent`,
  `missedEventsSignal` and `defaultWatchSubscriberBuffer` removed. Rename, not a weakening: the test harness
  `multiplexedStreamHeldEvents`, `streamCaptureWriter`, `team_visibility_fixture_test.go` and
  `TestTeamWatchEndsWhenEventsAreMissed` use `store.WatchChannelCapacity` in place of `defaultWatchSubscriberBuffer`.
  New `api/watch_multiplexer_lagging_test.go`: `TestWatchMultiplexerEndsLaggingSubscriberAfterHeldEvents` (256 held
  in order, one EventOverflow on an idle store, nothing under 8 later writes, the reading subscriber gets every event
  strictly in order) and `TestWatchMultiplexerCancelWhileMarkerWaitsClosesChannel` (channel closes after the held
  events, goroutine count back to the start). `go test -race -count=1 -run '^TestWatchMultiplexer' ./api/ -v` → 6
  PASS. Mutation: dropping the `ended` skip in `fanOutEvents` → the first test fails ("received … lagging-264 after
  its marker"). 1.9 `TestClusterWatchReceivesTransactionAtLimitWhole` passes. `go test -race -count=1 ./api/` → only
  section 1 tests 1.1–1.8 fail; every other api test (TeamWatch*, Stream*, audit) passes. Deviation from the task
  text, recorded: 1.8 still fails here, with only its stalled-stream check ("stayed open 2s after its 256 held facts,
  with no close frame"): the multiplexer now delivers the marker, but the cluster handler skips it until 2.4 (D3);
  the reading-stream half passes. The `watch`/`events` sub-cases of 1.4 no longer deliver a fact after the gap; they
  fail only for the missing close frame (2.4).
- [x] 2.3 D1, retirement:
  - A store `EventOverflow` or `EventCompacted`, or a closed store channel, retires the shared watcher: it is
    removed from the map only if the map still holds it, every subscriber is ended, and the store watch is
    cancelled.
  - Subscriber cleanup deletes the prefix entry only when the map still holds its own watcher.
  - Verify: 1.7 passes. A `-race` unit test runs `Subscribe` concurrently with a retirement 1000 times: every
    subscriber is either ended or receives a later event from the fresh watcher, and the fresh watcher stays
    registered after the old one's last subscriber leaves.
  Result (2026-12-12, lead-developer): `api/watch_multiplexer.go`: `runSharedWatcher` (fan-out, then
  `retireSharedWatcher`); `fanOutEvents` returns on the store's EventOverflow/EventCompacted or a closed channel;
  `retireSharedWatcher` takes multiplexer.mutex → shared.mutex (`endEverySubscription`), unregisters only if the
  map still holds this watcher (`unregisterSharedWatcherLocked`, also used by the new `removeSubscription`), then
  cancels the store watch. The subscriber goroutine now unregisters before it closes its channel. New
  `api/watch_multiplexer_retirement_test.go`: `TestWatchMultiplexerSubscribeRacesRetirement` (1000 iterations, the
  retirement cause rotating closed channel / EventOverflow / EventCompacted). `go test -race -count=1 -run
  '^TestWatchMultiplexer' ./api/ -v` → 7 PASS; the race test logged "296 of 1000 racing subscribers joined a fresh
  watcher, the rest were ended with the old one". Mutations: an unconditional delete → "after the old watcher's
  last subscriber left: 0 registered watchers"; no retirement → "old subscriber: no event within the bound".
  1.7 `TestClusterWatchesRecoverWhenTheSharedWatchEnds`: the third stream now receives the fact (its "store watches
  opened for it: 0" error is gone); it still fails, only with "stream 1/2 stayed open 2s after the shared watch
  ended, with no close frame", which is the cluster handler's job in 2.4 (D3), as with 1.8 after 2.2. `go test
  -race -count=1 ./api/` → only section 1 tests 1.1–1.8 fail. Found for 2.4 (recorded, not changed here): 1.5's
  `watch`/`events` sub-cases now also report "the store watch did not take injected event type 0": the retirement
  cancels the store watch, so the controlled watch's forwarder stops reading and the test's third `inject` blocks
  until the test context ends. Lint: 0 issues.
- [x] 2.4 D3: one SSE loop (`streamWatchEventsAsSSE` generalised) for the cluster watch, the team watch,
  `/api/events/stream` and `/api/audit?follow`. A marker or a closed channel while the request is open ends with the
  close frame, every stream end is logged at Info, and an entry that does not decode is still skipped.
  - Verify: 1.1–1.6 pass. The existing tests still pass: `api/TestTeamWatch*`, `api/TestStream*`,
    `api/TestForcedTeamWatchEndSendsCloseFrame`, the audit tests and `api/TestWatchMultiplexer*`.
  Result (2026-12-12, lead-developer; NOT ticked, stopped): new `api/fact_stream_sse.go`: `streamWatchEventsAsSSE`
  is the one loop (marker → `errStreamMissedEvents`, closed channel while the request is open →
  `errStreamWatchChannelClosed`, both → `endEventStream` → close frame; Info "api event stream ended" with stream
  kind and reason at every end, "request ended" included); `factEventStream{kind, writeEvent}`,
  `newWatchEventStream` (cluster / team writer), `writeSSEDataLine`. `handleEventStream` and `handleAuditFollow`
  pass their own writer (a delete or an undecodable entry is still skipped). Removed from `api/server.go`:
  `admitWatchEvent`, `endTeamWatchStream`, `errTeamWatchChannelClosed` (moved/renamed into the new file). The two
  team-stream test call sites pass `newWatchEventStream(writer, writer, streamFilter)` (signature change only).
  `go test -race -count=1 -v -run '^(1.1|1.2|1.3|1.4|1.6|1.7|1.8|1.9 names)$' ./api/` → 8 PASS. `go test -race
  -count=1 ./api/` → every test passes except 1.5 `TestEventStreamsEndOnStoreMarker/events_compaction` (5.00 s):
  "the store watch did not take injected event type 0" (api_stream_missed_events_test.go:149, the inject of fact 1
  after the marker). Stop condition: a test-harness conflict, not changed. The stream now ends on the marker as
  designed, so its store watch is cancelled (multiplexer retirement, D1, or the audit handler's deferred
  cancelWatch), and `controlledWatch.forwardEvents` returns on its context; the test's next `inject` then blocks
  until the test context ends. Whether it fails depends on whether the forwarder takes fact 1 before it sees the
  cancel, so on a correct implementation the sub-cases fail at random (here 1 of 6). Proposed test fix for the main
  session to decide: `inject` also returns when the forwarder has exited (an event offered to an ended watch is
  never delivered, as with a cancelled store watch); an implementation that does not end on the marker keeps the
  watch open, takes fact 1 and fails the "delivered facts [0 1]" check, so the test keeps its power. Lint: 0
  issues.
  Result after the harness fix (2026-12-12, lead-developer): harness fix committed alone (d282c65, recorded under
  1.5). `go test -race -count=1 -run '^TestEventStreamsEndOnStoreMarker$' ./api/ -v` → PASS, 6 of 6 sub-cases (run
  once). `go test -race -count=1 ./api/ -v` → ok, 299 PASS, 0 FAIL (run once). 1.1–1.9 all pass.
  Review item (the user, 2026-12-12), `TeamStreamFilter.AdmitEvent`'s marker branch: dead, removed.
  - Callers: the only production caller is the team writer in `newWatchEventStream` (`api/fact_stream_sse.go`), which
    the shared loop calls only for an event that is not a marker (D3 puts the marker rule in the loop for every
    stream, the team watch included). Graph: AUTHZ_GRAPH `streamWatchEventsAsSSE` → `AdmitEvent` was the only path.
    Tests: no tenant test passes a marker to `AdmitEvent` or names `ErrTeamStreamMissedEvents` (grep).
  - Removed: the branch and `ErrTeamStreamMissedEvents` (no other user); `AdmitEvent`'s comment says markers never
    reach it. The same close reason ("events may have been missed; reconnect") now comes from the loop.
  - The team stream still ends on a marker through the shared loop: `api/TestTeamWatchEndsWhenEventsAreMissed`
    (sub-cases `dropped by the multiplexer`, `store overflow`, `store compaction`),
    `TestTeamWatchEndsWhenReplayOverflows`, `TestTeamWatchEndsOnIdleStoreAfterMissedEvents`, kept unchanged.
    Mutation: the loop ignores markers (`if open && false`) → all five fail; reverted (`git diff` clean).
  - `go test -race -count=1 ./api/ ./tenant/` → ok, ok. Lint: 0 issues.
- [x] 2.5 D4: when the stream ends remotely and no close frame came, `streamCloseTracker` prints "stream ended
  unexpectedly without a close frame; reconnect" on stderr after the events received, and exits 1.
  - A scanner error from `bufio.ErrTooLong` is reported as the local error it is, never as a remote end.
  - A close frame keeps its output, "stream ended by the server: <reason>".
  - `TestStreamCommandsReportServerClose`'s exit-0 sub-case changes as the user approved (design.md, 2026-12-11).
  - Verify: 1.10 passes, `cmd/cca/TestStreamCommandsReportServerClose` passes, and so does
    `cmd/cca/TestWatchReportsForcedTeamStreamEnd`.
  Result (2026-12-12, lead-developer): `cmd/cca/stream_close.go`: `exitIfClosedByServer` became
  `exitOnStreamEnd(scanError)`, called after the read loop by `cca watch`, `events --follow` and `audit --follow`
  (no longer deferred; the events loop's own "event stream error" exit is folded in). It always exits 1: the
  server's reason ("stream ended by the server: <reason>", unchanged), `bufio.ErrTooLong` → "stream line longer
  than 4 MiB" (local), otherwise "stream ended unexpectedly without a close frame; reconnect"
  (`remoteStreamEndWithoutCloseFrame`). `TestStreamCommandsReportServerClose`'s plain-end check changed as approved
  (design.md 2026-12-11): exit 1 with the new message instead of exit 0; its comment says so. New
  `cmd/cca/TestStreamCommandsReportOverlongLineAsLocalError` (3 sub-cases: a 4 MiB + 1 data line → exit 1, the local
  message, never the remote-end message); mutation: the ErrTooLong case disabled → it fails ("…without a close
  frame; reconnect", want "stream line longer than 4 MiB"), reverted. `go test -count=1 -race -run
  '^(TestStreamCommandsReportEndWithoutCloseFrame|TestStreamCommandsReportServerClose|TestWatchReportsForcedTeamStreamEnd)$'
  ./cmd/cca/ -v` → 3 PASS (1.10: 3 of 3 sub-cases). `go test -race -count=1 ./cmd/cca/` → ok. The e2e
  adversarial cases (test/e2e/adversarial/cases.yml) expect exit 1 with a close frame: unchanged. Lint: 0 issues.
- [x] 2.6 D6:
  - The inventory's exception for a deferred API stream is removed.
  - The four M310 rows get the tests in design.md D6.
  - The "Watch consumers" table in `CALL_GRAPH.md` is updated in the same commit.
  - Verify: `store/TestEveryProductionWatchConsumerIsClassified` passes, including 1.11.
  Result (2026-12-12, lead-developer): `store/watch_consumer_inventory_test.go`: the `API stream` exception in
  `validateWatchConsumerEntry` is removed (no kind may be listed without a test); the four M310 rows name the
  design.md D6 tests. CALL_GRAPH "Watch consumers" table updated in the same commit (tests, overflow response "ends
  the stream with the close frame" / "ends the lagging subscriber; retires on a store gap", line references:
  handleAuditFollow:1371, handleEventStream:1539, handleWatch:851, createSharedWatcher:144, Subscribe:44). `go test
  -race -count=1 -run '^TestEveryProductionWatchConsumerIsClassified$' ./store/ -v` → PASS, 6 of 6 sub-cases,
  `API_stream_without_test_fails` (1.11) included. `go test -race -count=1 ./store/` → ok. Lint: 0 issues.
- [x] 2.7 Docs:
  - Flow 39 in `design/runtime-invariant-flows.md`: the API-stream branch replaces "Not covered here: M310".
  - `AUTHZ_GRAPH.md` (`handleWatch`, `streamWatchEventsAsSSE`, `admitWatchEvent`), `AUDIT_GRAPH.md` (follow mode),
    `OBSERVABILITY_GRAPH.md`, and the multiplexer in `CALL_GRAPH.md`, with line references.
  - Verify: `go test -count=1 -run TestDocCrossCheck ./...` passes, and each changed function's graph line matches
    the source.

  Result (2026-12-12, lead-developer): Flow 39 (`design/runtime-invariant-flows.md`): the API-stream branch (D1–D4)
  in the chain block and an "API streams (M310)" bullet replace "Not covered here: M310". CALL_GRAPH: new section
  "API Watch Multiplexer" (Subscribe :44, removeSubscription :74, unregisterSharedWatcherLocked :86,
  runSharedWatcher :94, retireSharedWatcher :103, awaitSubscriptionEnd :118, createSharedWatcher :141,
  endEverySubscription :204, offerEvent :236, endSubscription :248, fanOutEvents :261; lock order, senders), and the
  team row's line (OpenTeamFactStream:82). AUTHZ_GRAPH: handleWatch; `streamWatchEventsAsSSE` (fact_stream_sse.go:57),
  isMissedEventsSignal :49, endEventStream :88, newWatchEventStream :100, writeWatchEventAsSSE :122,
  writeSSEDataLine :141; `admitWatchEvent` and `endTeamWatchStream` gone; AdmitEvent :37 without the marker branch;
  OpenTeamFactStream :59; the forced-end note. AUDIT_GRAPH follow mode (handleAuditFollow :1353, Watch :1371, the
  shared loop, the CLI's exit) and its stale line refs (handleAudit :1277, resolveAuditTenantFilter :1412,
  matchesAuditFilter :1429, executeAuditCommand :32). OBSERVABILITY_GRAPH: route lines (handleWatch :830,
  handleEventStream :1508, name fixed), the stream-end and multiplexer Info logs, activeWatches callers. Each
  line reference checked against `grep -n '^func '` of the source. `go test -count=1 -run TestDocCrossCheck ./...`
  → no FAIL (api, integration ok); `TestEveryProductionWatchConsumerIsClassified` → ok. Lint: 0 issues.

## 3. Close

- [x] 3.1 Lint: gofmt; `go vet` and golangci-lint with and without `--build-tags etcd_integration`. Verify: 0
  issues.
  Result (2026-12-12, lead-developer; HEAD b03ca60): `gofmt -l` on every tracked and new Go file → none; `go vet
  ./...` and `go vet -tags etcd_integration ./...` → ok; `golangci-lint run ./...` and `golangci-lint run
  --build-tags etcd_integration ./...` → 0 issues each. Also run before every section 2 commit.
- [x] 3.2 Unit tests: `go test -race -short -count=1 -tags etcd_integration ./...` with `ETCD_BIN`. Verify: every
  package ok. A failure of a known flaky test (`TestControlPlaneRestart_NoDataLoss`) is recorded and never rerun
  until green.
  Result (2026-12-12, lead-developer; HEAD b03ca60): `ETCD_BIN=…/etcd-v3.5.16-linux-amd64/etcd go test -race -short
  -count=1 -tags etcd_integration ./...` → exit 0, 21 packages ok, 0 FAIL (run once; no flaky failure, so
  `TestControlPlaneRestart_NoDataLoss` needed no record). Log: scratchpad/m310/t32_full.log.
- [x] 3.3 Main-session check: every section 1 test is run on the base (fails) and on HEAD (passes), with the commands
  and results recorded. CI push runs on the last commit are green.
  Push runs on 634c644 (the user's push, 2026-12-12), all success: Test 48969411764, E2E Cluster Test 48969411753,
  Authentication Tests 48969411751, Security Tests 48969411735, CodeQL 48969411766, Trivy 48969411759, Pages
  48969411929.
  Main-session check (2026-12-12, HEAD 06b2761; the push runs follow on the user's push):
  - **On HEAD:** the section 1 script (handoff `m310/verify-section1.sh`, run as a copy writing to this session's
    scratchpad) gives all 12 exit 0 with 0 FAIL lines: the 11 section 1 tests and
    `TestStreamCommandsReportServerClose`.
  - **Full suite:** `go test -race -short -count=1 -timeout=15m -tags etcd_integration ./...` with ETCD_BIN (etcd
    3.5.16, SHA-256 checked) gives exit 0, 21 packages ok, no FAIL.
  - **On the base:** the 11 tests' failures were checked at 1.12. Only 1.5 changed since, by the harness fix d282c65.
    Script `scratchpad/m310/check-1.5-base.sh` makes a temporary worktree at 3172875 (0 production files differing
    from a33164f), applies only d282c65's api diff, and runs `TestEventStreamsEndOnStoreMarker -race`. Every sub-case
    shown fails with "stayed open 2s after the store's … marker, with no close frame" and "delivered facts [0 1], want
    only fact 0" (api_stream_missed_events_test.go:153, :159). The worktree is removed afterwards.
  - Removed symbols are gone: no `ErrTeamStreamMissedEvents`, `deliverEvent` or `admitWatchEvent` in the Go
    sources.
- [x] 3.4 Independent review (CLAUDE.md):
  - `code-reviewer` for correctness against this design: D1's single-sender rule and lock order, retirement, no
    goroutine leak, every stream's end.
  - A patterns review of the diff against `design/Anti-pattern.md`.
  - `security-audit` (kept by the user, 2026-12-11): network-facing stream lifecycle, isolation between readers,
    buffering and cleanup. It checks for leaks, interference between readers and failure to end.
  - Every finding is recorded as fixed or rejected, with one line of reasoning. Stop after each round for the user.
  Round 1 (2026-12-12, diff a33164f..b06b012; reports in the handoff folder `m310/review1_*.md`):
  - **Correctness** (`code-reviewer`, effort high): APPROVE, no admitted finding.
    - Checked: D1 single sender, lock order, retirement with identity checks, leaks, every stream's close frame,
      CLI D4, the D6 inventory.
    - All 11 section 1 tests fail on the base (worktree 3172875 plus d282c65's api diff) and pass on HEAD.
    - Codex unavailable (usage limit until 2026-12-18).
  - **Security** (`security-audit`, effort high): PASS, no admitted finding.
    - A stress probe outside the repo: 150 rounds × 12 subscribers, a third stalled, bursts and random overflows,
      `-race -count=3`. No race, no event after a marker, and no watch or goroutine left.
  - **Patterns** (`code-reviewer`, effort high): APPROVE with four Low findings, each verified in the code by the
    main session:
    - P-1: doc comments over 4 lines: `Subscribe` (watch_multiplexer.go:38, 6 lines), `fanOutEvents` (:256, 5
      lines), `TestStreamCommandsReportServerClose` (command_stream_close_test.go:64, 5 lines).
    - P-2: embedded fields without an inline comment: api_stream_harness_test.go:188, :392.
    - P-3: near-duplicate test helpers: `putAndExpectNextEvent` (watch_multiplexer_lagging_test.go:42) and
      `putAndAwaitFanOut` (team_watch_missed_events_test.go:78). One requires the next event, the other skips to
      the key.
    - P-4: raw int selector `retireStoreWatch(cause int)` and a hand-kept `retirementCauses = 3`
      (watch_multiplexer_retirement_test.go:22, :50).
    - Not counted: OBSERVABILITY_GRAPH rows for `handleStatus`, `handleLogs`, `handleMetric` and `handleDescribe`
      were already stale at a33164f, outside this diff.
  - Handling: the user decided on 2026-12-12 to fix P-1 to P-4 in one commit by the same subagent.
    - Only those four, with no opportunistic graph or production changes, and named retirement causes kept
      test-only.
    - No new full review round: a focused check of the four fixes is enough.
    - Codex's unavailability until 2026-12-18 is recorded, not treated as a failed review.
  - Main-session focused check (2026-12-12, 3aaf4b9):
    - 7 files changed, all named by the findings. In api/watch_multiplexer.go only comment lines changed.
    - The moved graph references match the source: `Subscribe` :42, `createSharedWatcher` :139, and its store
      `Watch` call :142 in the "Watch consumers" row.
    - `go test -race -run 'TestWatchMultiplexer|TestTeamWatch|TestClusterWatch' ./api/` ok.
      `TestStreamCommandsReportServerClose` ok. `TestEveryProductionWatchConsumerIsClassified` ok. gofmt clean.
  Round 1 handling (2026-12-12, lead-developer; commit 3aaf4b9; the user approved fixing P-1 to P-4 only):
  - P-1 fixed: `Subscribe`, `fanOutEvents` and `TestStreamCommandsReportServerClose` docs cut to 4 lines, same
    meaning; the CALL_GRAPH multiplexer line references they moved (Subscribe :42 … fanOutEvents :258, the two
    "Watch consumers" rows) fixed, nothing else in the graphs.
  - P-2 fixed: inline comments on the embedded `*streamCaptureWriter` and `store.StateStore` fields.
  - P-3 fixed: one helper, `putAndAwaitFanOut(…, expectation)` with the typed `fanOutProbeExpectation`
    (`probeSkipsToKey`, `probeRequiresNextEvent`); `putAndExpectNextEvent` removed. The lagging tests pass
    `probeRequiresNextEvent` (the very next event must be their put, else Fatal); the other callers pass
    `probeSkipsToKey`, unchanged.
  - P-4 fixed: a test-only table `storeWatchRetirements` of named causes (closed channel, EventOverflow,
    EventCompacted), indexed by `iteration % len(...)`; `retireStoreWatch` and `retirementCauses` removed; a failed
    iteration logs "retirement cause: <name>".
  - Verify: `go test -race -count=1 -run '^TestWatchMultiplexer' ./api/ -v` → 7 PASS; `-race -count=3 -run
    '^TestWatchMultiplexerSubscribeRacesRetirement$'` → 3 PASS (280, 296, 321 of 1000 joined a fresh watcher);
    `-race -run '^TestTeamWatch' ./api/` → PASS; `-race -run '^TestStreamCommandsReportServerClose$' ./cmd/cca/` →
    PASS; `TestEveryProductionWatchConsumerIsClassified` → ok; `go test -race -count=1 ./api/` → ok. gofmt clean;
    vet and golangci-lint with and without `--build-tags etcd_integration`: 0 issues.
- [x] 3.5 The full Deploy Testbed run that closes the milestone, dispatched by the user. Its job summary says `full
  run`, with no check group skipped and every replay case run. Record the run ID and result.
  Deploy Testbed Cluster 48975071754 on 8e96d3b (workflow_dispatch, 2026-12-12): success.
  - The summary says "This is a **full run** and it passed: it can close a milestone".
  - run_kind=full; workloads airflow,whoami,whoami-multiport,gate-tls; skipped check groups: none.
  - The adversarial replay ran with all cases; deploy and replay outcomes both success.
  - Push runs on 8e96d3b, all success: Test 48971527130, E2E Cluster Test 48971526993, CodeQL 48971527128, Trivy
    48971527063, Pages 48971527076.

## Workflow follow-up

- Release with `scripts/release.sh M310 <tag>`; archive this change, syncing `api-watch-streams` (new) and
  `fact-store-watches`; move Phase 310 to `milestones-archive.md`.
