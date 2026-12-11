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

- [ ] 1.1 Write `api/TestClusterWatchEndsOnIdleStoreAfterMissedEvents`: a cluster-scope `/api/watch` through the
  multiplexer, a stalled reader, more than a subscriber holds, then no write. Verify on the base: it fails, with no
  close frame (the cluster stream skips the marker, and the multiplexer's marker waits for a later event).
- [ ] 1.2 Write `api/TestEventStreamEndsOnIdleStoreAfterMissedEvents` (`/api/events/stream`). Verify on the base:
  it fails, with no close frame.
- [ ] 1.3 Write `api/TestAuditFollowEndsOnIdleStoreAfterMissedEvents` (`/api/audit?follow=true` on its own store
  watch). Verify on the base: it fails (the marker does not decode and is skipped).
- [ ] 1.4 Write `api/TestEventStreamsSendNothingAfterMissedEvents` (sub-cases `watch`, `events`, `audit`) with
  numbered facts and a writer that keeps going. Verify on the base: each sub-case fails, with a fact after the gap
  delivered or no close frame.
- [ ] 1.5 Write `api/TestEventStreamsEndOnStoreMarker` (per stream: `EventOverflow` and `EventCompacted` from the
  store watch). Verify on the base: the cluster watch, events and audit sub-cases fail.
- [ ] 1.6 Write `api/TestEventStreamsEndWhenTheirWatchCloses` (sub-cases `watch`, `events`, `audit`). Verify on the
  base: each ends without a close frame and fails.
- [ ] 1.7 Write `api/TestClusterWatchesRecoverWhenTheSharedWatchEnds`, with a store wrapper whose shared watch
  channel the test closes. Verify on the base: the earlier streams get no close frame, and the third stream gets
  no event (it joins the dead watcher).
- [ ] 1.8 Write `api/TestClusterWatchLaggingReaderDoesNotAffectOthers`. Verify on the base: it fails because the
  stalled stream never ends, while the other stream receives every fact. Record that the second half passes.
- [ ] 1.9 Write `api/TestClusterWatchReceivesTransactionAtLimitWhole` (one 128-operation transaction to a caught-up
  cluster stream). Verify on the base: it fails with fewer than 128 puts, because the 64-slot subscriber buffer
  overflows.
- [ ] 1.10 Write `cmd/cca/TestStreamCommandsReportEndWithoutCloseFrame` (sub-cases `watch`, `events --follow`,
  `audit --follow`): a stream that sends one event, then ends with no frame.
  - It asserts: the event is printed on stdout; stderr has "stream ended unexpectedly without a close frame;
    reconnect"; the exit code is 1.
  - Verify on the base: exit 0 with no message, so each sub-case fails.
  - Record the approved change to `TestStreamCommandsReportServerClose`'s exit-0 sub-case; change it in 2.5, not here.
- [ ] 1.11 Add the sub-case `API stream without test fails` to
  `store/TestEveryProductionWatchConsumerIsClassified`. Verify on the base: it fails, because an `API stream` entry
  without a test is accepted today.
- [ ] 1.12 Stop point and implementation gate: report every result of section 1, with commands and output, to the
  main session. The main session reruns them on the base and shows them to the user. Section 2 starts only on the
  user's go.

## 2. Implementation (each task ends with its tests passing)

- [ ] 2.1 D2: export `store.WatchChannelCapacity` (256) in place of `defaultWatchChannelCapacity`; the memory and etcd
  stores use it unchanged. Verify: `go test -race -count=1 ./store/`, and the tagged `TestStoreContract` on both
  backends, pass.
- [ ] 2.2 D1, the lagging subscriber:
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
- [ ] 2.3 D1, retirement:
  - A store `EventOverflow` or `EventCompacted`, or a closed store channel, retires the shared watcher: it is
    removed from the map only if the map still holds it, every subscriber is ended, and the store watch is
    cancelled.
  - Subscriber cleanup deletes the prefix entry only when the map still holds its own watcher.
  - Verify: 1.7 passes. A `-race` unit test runs `Subscribe` concurrently with a retirement 1000 times: every
    subscriber is either ended or receives a later event from the fresh watcher, and the fresh watcher stays
    registered after the old one's last subscriber leaves.
- [ ] 2.4 D3: one SSE loop (`streamWatchEventsAsSSE` generalised) for the cluster watch, the team watch,
  `/api/events/stream` and `/api/audit?follow`. A marker or a closed channel while the request is open ends with the
  close frame, every stream end is logged at Info, and an entry that does not decode is still skipped.
  - Verify: 1.1–1.6 pass. The existing tests still pass: `api/TestTeamWatch*`, `api/TestStream*`,
    `api/TestForcedTeamWatchEndSendsCloseFrame`, the audit tests and `api/TestWatchMultiplexer*`.
- [ ] 2.5 D4: when the stream ends remotely and no close frame came, `streamCloseTracker` prints "stream ended
  unexpectedly without a close frame; reconnect" on stderr after the events received, and exits 1.
  - A scanner error from `bufio.ErrTooLong` is reported as the local error it is, never as a remote end.
  - A close frame keeps its output, "stream ended by the server: <reason>".
  - `TestStreamCommandsReportServerClose`'s exit-0 sub-case changes as the user approved (design.md, 2026-12-11).
  - Verify: 1.10 passes, `cmd/cca/TestStreamCommandsReportServerClose` passes, and so does
    `cmd/cca/TestWatchReportsForcedTeamStreamEnd`.
- [ ] 2.6 D6:
  - The inventory's exception for a deferred API stream is removed.
  - The four M310 rows get the tests in design.md D6.
  - The "Watch consumers" table in `CALL_GRAPH.md` is updated in the same commit.
  - Verify: `store/TestEveryProductionWatchConsumerIsClassified` passes, including 1.11.
- [ ] 2.7 Docs:
  - Flow 39 in `design/runtime-invariant-flows.md`: the API-stream branch replaces "Not covered here: M310".
  - `AUTHZ_GRAPH.md` (`handleWatch`, `streamWatchEventsAsSSE`, `admitWatchEvent`), `AUDIT_GRAPH.md` (follow mode),
    `OBSERVABILITY_GRAPH.md`, and the multiplexer in `CALL_GRAPH.md`, with line references.
  - Verify: `go test -count=1 -run TestDocCrossCheck ./...` passes, and each changed function's graph line matches
    the source.

## 3. Close

- [ ] 3.1 Lint: gofmt; `go vet` and golangci-lint with and without `--build-tags etcd_integration`. Verify: 0
  issues.
- [ ] 3.2 Unit tests: `go test -race -short -count=1 -tags etcd_integration ./...` with `ETCD_BIN`. Verify: every
  package ok. A failure of a known flaky test (`TestControlPlaneRestart_NoDataLoss`) is recorded and never rerun
  until green.
- [ ] 3.3 Main-session check: every section 1 test is run on the base (fails) and on HEAD (passes), with the commands
  and results recorded. CI push runs on the last commit are green.
- [ ] 3.4 Independent review (CLAUDE.md):
  - `code-reviewer` for correctness against this design: D1's single-sender rule and lock order, retirement, no
    goroutine leak, every stream's end.
  - A patterns review of the diff against `design/Anti-pattern.md`.
  - `security-audit` (kept by the user, 2026-12-11): network-facing stream lifecycle, isolation between readers,
    buffering and cleanup. It checks for leaks, interference between readers and failure to end.
  - Every finding is recorded as fixed or rejected, with one line of reasoning. Stop after each round for the user.
- [ ] 3.5 The full Deploy Testbed run that closes the milestone, dispatched by the user. Its job summary says `full
  run`, with no check group skipped and every replay case run. Record the run ID and result.

## Workflow follow-up

- Release with `scripts/release.sh M310 <tag>`; archive this change, syncing `api-watch-streams` (new) and
  `fact-store-watches`; move Phase 310 to `milestones-archive.md`.
