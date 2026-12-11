# Tasks

Milestone M305. Design: [design.md](design.md). Spec deltas:
- [specs/fact-store-contract/spec.md](specs/fact-store-contract/spec.md)
- [specs/fact-store-watches/spec.md](specs/fact-store-watches/spec.md)
- [specs/service-ownership/spec.md](specs/service-ownership/spec.md)

The user approved M305 on 2026-12-11, recorded in design.md "Decisions with the user":
- D1 required properties 1–5;
- the D2 scope and boundary test;
- the D5 consumer contract, with the gate key syncer fix (task 2.10);
- D6, the classification test and the consumer index.

Every tagged run uses `ETCD_BIN` (etcd v3.5.16, as pinned in CI). Base commit: the commit that records the user's
final approval.

## 1. Tests first (record each result on the base commit before section 2)

- [x] 1.1 Record the existing gap case on the base commit.
  - Command: `go test -count=1 -tags etcd_integration ./store/ -run
    'TestStoreContract/(memory|etcd)/OverflowMarkerReachesIdleWatcher$' -v`.
  - Verify: it fails on both backends ("no EventOverflow within 2s"), and the known-gap runner reports both entries
    as open gaps (M305).
  Result (2026-12-11, lead-developer; base a485c93, no code change): the command above → `ok` (5.09 s); both
  sub-tests PASS as open gaps: `known gap (M305): ...; observed: idle store: no EventOverflow within 2s after the 64
  held events` (etcd) and `... after the 256 held events` (memory).
- [x] 1.2 `ResyncAfterCompactionConverges` with an unlimited writer (D3).
  - Remove `resyncWriterInFlightLimit` and the case's slot channel, and remove `releaseInFlightSlot` only if no other
    case uses it. Keep every assertion.
  - Record on the base: `-count=20` on each backend, without `-race` and with it, giving runs and failures.
  - Verify: etcd fails in some runs, as M304 measured (about 3 in 10). If both backends pass 20 of 20, record that
    and report it before section 2: the case would then not prove the fix.
  Result (2026-12-11, lead-developer; base a485c93 plus the test change): `resyncWriterInFlightLimit`, the slot
  channel and its parameters of `writeResyncChanges` and `followPrefixUntil` removed; `releaseInFlightSlot` stays
  (`WatchOrdersConcurrentWriters` uses it); every assertion kept. Command per backend and flag:
  `go test [-race] -count=20 -timeout=30m -tags etcd_integration ./store/ -run
  'TestStoreContract/<backend>/ResyncAfterCompactionConverges$' -v`:
  - memory: 20 of 20 pass; memory `-race`: 20 of 20 pass;
  - etcd: 13 pass, 7 fail (`consumer at revision 107…140 did not reach the writer's last revision 300`);
  - etcd `-race`: 20 of 20 pass (the race detector slows the writer).
  - Not the stop condition: etcd fails without `-race`, so the case proves the fix there.
- [x] 1.3 The new contract case `OverflowMarkerReachesIdleWatcherAgain` (spec: "Two gaps on the same watch, with
  an idle interval between them"; D1 property 5).
  - First gap: stall, commit `cap + 1` changes with nothing afterwards, then read the held changes and the marker.
  - Idle interval of at least 1 s: nothing arrives.
  - Second gap: stall again, commit `cap + 1` changes with nothing afterwards, then read the held changes and expect
    the second marker within `overflowIdleBound`. Then commit one change and expect it last.
  - Check the whole order as the spec lists it, with exactly one marker per gap.
  - Stay under etcd's write burst (D3). Record it failing on both backends on the base: on the idle store the first
    marker never arrives.
  Result (2026-12-11, lead-developer; base a485c93 plus the test files): `checkOverflowMarkerReachesIdleWatcherAgain`
  with the shared `stallWatchPastItsChannel` (fill of `cap + 1`, puts retried on `ErrWriteRateLimited`; with a
  256-slot channel 257 + 1 + 257 + 1 + 1 = 517 writes). Command: `go test -count=1 -tags etcd_integration ./store/
  -run 'TestStoreContract/(memory|etcd)/(OverflowMarkerReachesIdleWatcherAgain|OverflowMarkerSentOncePerGap|
  TransactionAtLimitReachesCaughtUpWatcher|OverflowMarkerReachesIdleWatcher|OverflowMarkerPrecedesLaterChanges)$'
  -v` → FAIL on both, as expected: `idle store, gap 1: no EventOverflow within 2s after the 64 held events` (etcd),
  `... after the 256 held events` (memory).
- [x] 1.4 The new contract case `OverflowMarkerSentOncePerGap` (spec: "A later change arriving while the marker is
  owed"; D1 property 4).
  - Each round: stall, commit `cap + 1` changes, read two held changes, commit one more change, then read
    everything. Expect the rest of the held changes, exactly one marker, then the later change, and nothing else
    within 2 s.
  - Several rounds, as many as etcd's write limiter allows (retry on `ErrWriteRateLimited`).
  - Record on the base: expected to pass on both backends, because the later write carries the marker today. It
    guards against the retry and the later event both sending a marker.
  Result (2026-12-11, lead-developer; same command as 1.3): `checkOverflowMarkerSentOncePerGap`, 3 rounds on one
  watch (`overflowOncePerGapRounds`), 2 s quiet check per round; PASS on etcd (7.13 s) and memory (6.01 s), as
  expected.
- [x] 1.5 The new contract case `TransactionAtLimitReachesCaughtUpWatcher` (spec: "Transaction at the operation
  limit"; D2).
  - Open a prefix watch on `/t/`, write one change and read it, so the watcher is caught up. Then commit exactly one
    transaction of `TransactionOperationLimit` (128) puts, and read.
  - Expect all 128 puts in revision order and no `EventOverflow`.
  - Record on the base: it fails on etcd (a 64-slot channel) and passes on memory (256).
  Result (2026-12-11, lead-developer; same command as 1.3): `checkTransactionAtLimitReachesCaughtUpWatcher` waits
  until the channel holds min(128, cap) events and a sentinel arrived on another watch, then requires all 128 held,
  each a not yet received put of the transaction at a non-decreasing revision, and no event after them. etcd FAIL as
  expected: `the caught-up watch (channel capacity 64) holds 64 of the transaction's 128 puts`; memory PASS (0.30 s).
- [x] 1.6 `api/TestTeamWatchEndsOnIdleStoreAfterMissedEvents` (spec `service-ownership`).
  - Set up a memory store with a small watch channel (`SetWatchChannelBufferSize`), and a `team/payments` stream on
    `desired/service/` opened through `tenant.OpenTeamFactStream`, the production path.
  - The reader stalls while more of `checkout`'s facts are committed than the channel holds; nothing is written after
    them.
  - Expect the close frame "events may have been missed; reconnect" within 2 s after the held facts.
  - Record it failing on the base: the stream stays open.
  Result (2026-12-11, lead-developer; base a485c93 plus `api/team_watch_idle_overflow_test.go`): channel capacity 4,
  7 of checkout's env facts while no stream goroutine runs; the test waits for the 4 flushes, then 2 s for the end
  and requires the body to end with the `event: closed` frame. `go test -count=1 ./api/ -run
  'TestTeamWatchEndsOnIdleStoreAfterMissedEvents' -v` → FAIL as expected: `idle store: the team stream stayed open 2s
  after the held facts` (body: K0–K3 only). Control (temporary, reverted): one more put after the held facts → PASS,
  so the close-frame assertion matches the real frame.
- [x] 1.7 Trigger-only consumer tests (spec `fact-store-watches`, "A trigger-only consumer runs a full cycle on
  every overflow marker"; D5). Each one feeds the consumer a watch channel the test controls, over a real memory
  store, as the spec's scenarios state:
  - `controllers/TestRunnerRunsFullCycleOnEveryOverflowMarker`;
  - `agent/TestAgentRunsFullCycleOnEveryOverflowMarker`;
  - `security/TestKeyringWatchRefreshesOnOverflowMarker`;
  - `agent/TestGateKeySyncerSyncsOnOverflowMarker`: the syncer runs (`Run`) with a fetcher that answers from the
    memory store's current gate TLS facts. After its first sync, a TLS fact changes with no event and a marker
    arrives. The next delivery must contain the change within a few seconds (debounce included), far below
    `gateKeyFallbackFetchInterval`. Do it twice, with an idle interval between.
  - Fresh-read condition (D5, the user's): in every test the change is committed before the marker with no event,
    every other trigger (resync ticker, agent interval, fallback fetch) is set far beyond the wait, and the
    consumer's own read path is used, caches included. The assertion is that the marker's cycle sees the change.
  - Record on the base: the runner, agent and keyring tests are expected to pass, because they make today's
    behaviour explicit. The gate key syncer test is expected to fail, because it ignores the marker. If a cycle
    reads stale state (a cache or pinned snapshot), stop and report; it is a finding, not a test to adjust.
  - If a test needs a production seam to inject the channel, the seam must have a production caller (CLAUDE.md "No
    dead code"). Prefer wrapping the store's `Watch` in the test.
  Result (2026-12-11, lead-developer; base a485c93 plus the test files; no production seam): each test wraps the
  memory store in a test type whose `Watch` returns a test-controlled channel and counts calls; every other call,
  reads included, goes to the memory store through the consumer's own path. Per round: commit with no event, wait
  1 s and require no action (proves no other trigger), send `EventOverflow`, require the action; two rounds; then
  require one watch per watched prefix. Other triggers: runner resync 1 h, agent interval 1 h, keyring fallback 60 s
  (constant), gate fallback 5 min (constant). Command: `go test -race -count=1 ./controllers/ ./agent/ ./security/
  -run '<test>' -v`:
  - `controllers/TestRunnerRunsFullCycleOnEveryOverflowMarker` PASS (2.10 s): each marker's cycle read the fact.
  - `agent/TestAgentRunsFullCycleOnEveryOverflowMarker` PASS (2.03 s): each marker's cycle started the placement.
  - `security/TestKeyringWatchRefreshesOnOverflowMarker` PASS (2.03 s): each marker's refresh made the new KEK active
    (the test waits for the refresh after subscribing by counting reads of keyring/legacy).
  - `agent/TestGateKeySyncerSyncsOnOverflowMarker` FAIL as expected (7.02 s): `round 0: no sync within 6s after
    EventOverflow on desired/route/ (fallback fetch: 5m0s)`. Control (temporary, reverted with `git checkout`):
    `forwardGateTLSEvents` also signalling on `EventOverflow` → PASS (5.04 s).
  - No cycle read stale state: every marker cycle saw its change (no stop condition).
- [x] 1.8 `store/TestEveryProductionWatchConsumerIsClassified` (spec `fact-store-watches`, "Every production watch
  consumer is classified and tested"; D6).
  - `go/ast` over the non-test Go files, as `agent/instance_write_guard_test.go` does (design D6). A direct store
    watch is a `.Watch(` call whose third argument is a `WatchOption` literal. A helper is any production function
    returning `<-chan store.Event`; every call to it is an acquisition point too.
  - One inventory: per acquisition point, file, function, kind (`incremental`, `trigger-only`, `API stream`), owning
    milestone, and the behavioural test (from 1.6 and 1.7, or the existing M296/M298 tests for the projector and
    team watch). The API streams have only owner `M310`: cluster `/api/watch`, `/api/events?follow`,
    `/api/audit?follow`, and the multiplexer. Helpers and store implementations are listed as pass-through.
  - Sub-cases on synthetic sources: `unlisted call fails`, `unlisted helper call fails`, `missing test fails`. Sub-case
    `graph index matches inventory` parses the "Watch consumers" table in `design/graphs/CALL_GRAPH.md`.
  - Record on the base:
    - the real inventory passes;
    - the synthetic sub-cases pass;
    - `graph index matches inventory` fails, because the table does not exist yet (2.8 adds it);
    - removing one real entry fails (mutation proof: the command and the failure line).
  - `store.ChangeStream` (design D6, "Expected unknown"): do not classify it. Report it at 1.10.
  Result (2026-12-11, lead-developer; base a485c93 plus `store/watch_consumer_inventory_test.go`). Left unticked:
  two points await the user's decision (below).
  - Scan: `go/parser` and `go/ast` over every non-test `.go` file under the module root. One deviation from the
    literal rule, reported at 1.10: a direct watch is a `.Watch(` call with three arguments whose third is a
    `WatchOption` literal **or a name holding one** (a parameter or var of that type, or a name assigned a literal).
    `EventProjector.watchPrefixWithReconnect` passes a local `watchOptions` (controllers/event_projector.go:93–99),
    so the literal-only rule would miss the projector, a consumer D5 lists. The wider rule only finds more.
  - Inventory: 16 entries (4 trigger-only M305 with the 1.7 tests, the projector incremental M298 with
    `controllers/TestEventProjectorResyncsWhenReplayOverflows`, 3 API streams M310 (`Server.handleAuditFollow`,
    `Server.handleEventStream`, `WatchMultiplexer.createSharedWatcher`), 8 pass-through helpers and store
    implementations).
  - `go test -count=1 ./store/ -run 'TestEveryProductionWatchConsumerIsClassified' -v` → FAIL:
    - `real inventory` fails on exactly the two unlisted points:
      `api/server.go:851 Server.handleWatch (helper Server.openWatchStream)`: one point carries both the team watch
      (incremental, tests M296/M298/1.6) and the cluster `/api/watch` (API stream, M310), so it has no single
      classification; reported, not guessed. And `store/change_stream.go:61 ChangeStream.Start (direct store
      Watch)`: D6's expected unknown, not classified. No stale entry, no other unlisted point.
    - `unlisted call fails`, `unlisted helper call fails` (cross-package helper through an import alias),
      `missing test fails`: PASS.
    - `graph index matches inventory` fails as expected: `design/graphs/CALL_GRAPH.md has no "Watch consumers"
      table`.
  - Mutation proof (temporary, reverted): with the `Runner.setupControllerWatches` entry removed, `go test -count=1
    ./store/ -run 'TestEveryProductionWatchConsumerIsClassified/real_inventory' -v` adds `unlisted watch acquisition
    point controllers/runner.go:313 Runner.setupControllerWatches (direct store Watch)`.
  Main-session check (2026-12-11, d6e81f2): `git diff --name-only a485c93..d6e81f2` lists only `_test.go` files and
  this file. Re-ran 1.1, 1.3–1.8 (script `scratchpad/m305/verify-section1.sh`); every result matches the records
  above, including both unlisted points. The projector's `watchOptions` variable is confirmed at
  controllers/event_projector.go:93–99, and `ChangeStream` has no reference outside its own files. The user decided
  the three points on 2026-12-11 (design.md, "at the section 1 stop point"); tasks 2.12–2.14 carry them out, and 1.8
  is ticked when its real inventory passes (2.12).
  Result (2026-12-11, lead-developer; commit feeb232): with 2.12 and 2.13 done, `go test -count=1 ./store/ -run
  'TestEveryProductionWatchConsumerIsClassified' -v` → PASS: `real_inventory`, `unlisted_call_fails`,
  `unlisted_helper_call_fails`, `missing_test_fails`, `graph_index_matches_inventory`.
- [x] 1.9 Run the whole suite on the base with the new tests:
  `go test -race -count=1 -tags etcd_integration ./store/ ./api/ ./controllers/ ./agent/ ./security/`.
  - Record which tests fail; they must be exactly the ones listed in 1.1–1.8 as failing.
  - Any other failure stops the work and goes to the user.
  Result (2026-12-11, lead-developer; base a485c93 plus the section 1 tests): the command above with `-v` → exit 1;
  1298 top-level tests pass, 4 fail, 1 skips (`TestMaterialStoreRefusesDiskBackedDirectoryWhenRequired`, an existing
  skip); `controllers` and `security` ok. The failures are exactly the expected ones:
  - `TestStoreContract`: `etcd/OverflowMarkerReachesIdleWatcherAgain`, `etcd/TransactionAtLimitReachesCaughtUpWatcher`,
    `memory/OverflowMarkerReachesIdleWatcherAgain` (1.3, 1.5);
  - `TestEveryProductionWatchConsumerIsClassified`: `real_inventory` (the two points reported at 1.8) and
    `graph_index_matches_inventory` (1.8);
  - `api/TestTeamWatchEndsOnIdleStoreAfterMissedEvents` (1.6); `agent/TestGateKeySyncerSyncsOnOverflowMarker` (1.7).
  - `ResyncAfterCompactionConverges` passed on both backends in this `-race` run, matching 1.2's 20 of 20 with
    `-race` (its etcd failures show without `-race`).
- [x] 1.10 Stop point: commit section 1 (tests and recorded results) and report to the main session. Section 2
  starts only after the main session has checked the base results.
  Result (2026-12-11, lead-developer): section 1 committed (tests and these results only, no product code);
  `gofmt -l` clean, `golangci-lint run ./...` with and without `--build-tags etcd_integration`: 0 issues each; `go
  vet ./...` with and without the tag: ok. For the main session: `ChangeStream.Start` (D6 expected unknown),
  `Server.handleWatch` (team watch and cluster `/api/watch` in one point) and the wider direct-watch rule (1.8).

## 2. Implementation

- [x] 2.1 Add Flow 39, "A watch consumer learns of lost events (M305)", to `design/runtime-invariant-flows.md`, as
  in design.md "Flow". Link it from the C8 line of Flow 38. Verify: `TestDocCrossCheck*` passes.
  Result (2026-12-11, lead-developer): Flow 39 added after Flow 38 (chain, the design's block, what must hold, what
  must not happen, M310 out of scope, links to the specs and the CALL_GRAPH sections); Flow 38's C8 entry links it.
  `go test -count=1 ./integration/ ./api/ -run 'TestDocCrossCheck' -v` → 6 PASS, 0 FAIL.
- [x] 2.2 The shared marker-only helper in `store/watch_delivery.go` (D1): `sendOwedOverflowMarker(sender) bool`,
  next to `deliverWatchEvent`.
  - Verify: a unit test in `store/watch_delivery_test.go`: the marker is sent when there is room and reported unsent
    when the channel is full, and the channel never holds two markers for one gap.
  Result (2026-12-11, lead-developer): `sendOwedOverflowMarker` (store/watch_delivery.go:35); `deliverWatchEvent`
  sends its owed marker through it, so the marker send exists once. `TestSendOwedOverflowMarkerOncePerGap`: a 4-slot
  channel, refused while full, sent after two reads, a later event then goes in without a second marker; the channel
  reads k/0–k/3, one marker, k/later. `go test -count=1 ./store/ -run
  'TestSendOwedOverflowMarkerOncePerGap|TestWatchOverflowMarkerPrecedesLaterEvents'` → ok.
- [x] 2.3 Memory store retry loop (D1, required properties 1, 2 and 4).
  - Start it under `eventMutex` when a drop makes a watcher owe the marker and no loop is running.
  - Each `overflowMarkerRetryInterval` (100 ms, a named constant) it takes `eventMutex` for one pass of non-blocking
    sends of owed markers through the helper, and releases it before waiting. It exits when nothing is owed or the
    store is closed.
  - It takes only `eventMutex`. Write the lock order in the comment.
  - Verify:
    - 1.1, 1.3 and 1.4 pass on `memory`;
    - a unit test shows the loop stops when nothing is owed, after the owed watcher's context is cancelled, and after
      `Close`, with no send on a closed channel and no goroutine left (counted before and after);
    - a unit test shows a `Put` completes while a marker is owed to a consumer that never reads;
    - `go test -race -count=50 ./store/ -run 'TestStoreContract/memory/OverflowMarker'` passes.
  Result (2026-12-11, lead-developer; commit 0054529): `broadcastEventLocked` calls `ensureOverflowMarkerRetryLocked`
  (memory.go:669) for a watcher still owing the marker; `retryOwedOverflowMarkers` (:681) waits on a ticker of
  `overflowMarkerRetryInterval` (100 ms, :665) with no lock and runs `sendOwedOverflowMarkersOnce` (:695) under
  `eventMutex` only (one non-blocking pass through `sendOwedOverflowMarker`; nothing owed or store closed → clears
  `overflowMarkerRetryRunning` under the same lock and exits). Lock order written in its comment.
  - Contract (all cases, tagged, one run): `go test -count=1 -tags etcd_integration ./store/ -run 'TestStoreContract'
    -v` → ok; memory `OverflowMarkerReachesIdleWatcher` 0.10 s, `...Again` 1.50 s, `OverflowMarkerSentOncePerGap`
    6.01 s, all PASS.
  - Unit tests in `store/memory_overflow_retry_test.go`: `TestMemoryOverflowRetryStopsWhenNothingIsOwed`,
    `...StopsWhenTheWatchEnds`, `...StopsWhenTheStoreCloses` (channel closes holding only the 2 puts, no panic) each
    wait for the running flag to clear and `runtime.NumGoroutine()` to return to its count before the watch;
    `TestMemoryWritesCompleteWhileMarkerIsOwed`: 500 puts within 5 s to a never-reading consumer, loop still running.
    `go test -race -count=3 ./store/ -run 'TestMemoryOverflowRetry|TestMemoryWritesCompleteWhileMarkerIsOwed'` → ok.
  - `go test -race -count=50 ./store/ -run 'TestStoreContract/memory/OverflowMarker' -v` → exit 0, 200 PASS (4 cases
    × 50), 0 FAIL, 385 s.
- [x] 2.4 etcd forwarder (D1, required properties 3 and 4): while a marker is owed, `forwardEtcdWatchEvents` also
  offers it in its `select`, on a channel that is nil unless the marker is owed. Responses, cancellation and
  compaction are handled in the same `select` as today.
  - Verify:
    - 1.1, 1.3 and 1.4 pass on `etcd`;
    - `-count=20 -race` of the overflow cases on `etcd` passes;
    - `WatchFromCompactedRevisionIsCompacted` still passes;
    - a tagged test cancels a watch that owes a marker to a consumer that never reads, and the forwarder returns (the
      goroutine count is back).
  Result (2026-12-11, lead-developer; commit 0054529): `forwardEtcdWatchEvents` (etcd.go:339) loops on one `select`:
  the next clientv3 response (closed → return) or, only while owed (`owedMarkerChannel` nil otherwise), a send of
  `EventOverflow` that clears the owed state. Responses go through `forwardEtcdWatchResponse` (:366; compaction →
  blocking `EventCompacted` and return, cancellation → return, events → `deliverWatchEvent`), events built by
  `eventFromEtcdEvent` (:391), which keeps each function under 80 lines.
  - 1.1, 1.3, 1.4 on etcd: PASS in the full tagged contract run above (1.24 s, 2.67 s, 7.36 s).
  - `go test -race -count=20 -timeout=30m -tags etcd_integration ./store/ -run
    'TestStoreContract/etcd/(OverflowMarker|TransactionAtLimit)' -v` → exit 0, 100 PASS (5 cases × 20), 0 FAIL, 306 s.
  - `TestStoreContract/etcd/WatchFromCompactedRevisionIsCompacted` → PASS.
  - New tagged test `store/etcd_watch_forwarder_test.go` `TestEtcdForwarderReturnsWhenAWatchOwingAMarkerIsCancelled`:
    stalls a watch past its channel (shared `stallWatchPastItsChannel`, sentinel confirms the drop), cancels it, and
    waits until the goroutines whose stack runs `forwardEtcdWatchEvents` are back to the count before (the sentinel
    watch's remains); the channel then holds the 256 puts and no marker. `go test -race -count=3 -tags
    etcd_integration ./store/ -run TestEtcdForwarderReturnsWhenAWatchOwingAMarkerIsCancelled -v` → 3 PASS.
- [x] 2.5 One capacity (D2): `defaultWatchChannelCapacity` = 256 in package store replaces `defaultEtcdWatchBuffer`
  and `defaultWatchChannelBufferSize`. Its comment states why 256 (at least twice `TransactionOperationLimit`) and
  that it covers one transaction reaching a caught-up watcher, not concurrent writes or a slow consumer.
  - Verify: 1.5 passes on both backends.
  Result (2026-12-11, lead-developer; commit 0054529): `defaultWatchChannelCapacity = 2 * TransactionOperationLimit`
  (store/watch_delivery.go:10), used by `EtcdStore.Watch` and `NewMemoryStore`; both old constants removed (and their
  rows in HA_GRAPH, BACKUP_GRAPH, EXTENSIBILITY_GRAPH replaced). `TransactionAtLimitReachesCaughtUpWatcher` PASS on
  etcd (1.35 s) and memory (0.30 s) in the full tagged contract run.
- [x] 2.6 Remove both `OverflowMarkerReachesIdleWatcher` entries from `store/contract_gaps_test.go` (D3), with an
  empty-list check if the runner needs one.
  - Verify:
    - `TestStoreContract` passes on both backends with no known gap;
    - `TestStoreContractKnownGapsAreStrict` passes;
    - 1.2 passes `-count=20` on each backend, with and without `-race`.
  Result (2026-12-11, lead-developer; commit 0054529): `storeContractKnownGaps` is now a nil slice with its comment
  saying none is open; `idleOverflowGapReason` removed; the runner needs no empty-list check (a nil list validates and
  indexes to nothing). `go test -count=1 -tags etcd_integration ./store/ -run 'TestStoreContract' -v` → ok:
  `TestStoreContract` PASS (etcd 51.5 s, memory 9.1 s), no "known gap" log line, `TestStoreContractKnownGapsAreStrict`
  PASS (3 sub-cases). 1.2 (`go test [-race] -count=20 -timeout=30m -tags etcd_integration ./store/ -run
  'TestStoreContract/<backend>/ResyncAfterCompactionConverges$' -v`): memory 20/20, memory `-race` 20/20, etcd 20/20
  (24 s), etcd `-race` 20/20 (28 s); on the base etcd failed 7 of 20 without `-race`.
- [x] 2.7 Doc comments:
  - `store/store.go` `EventOverflow` and `Watch` state the D5 contract: an incremental consumer drops the stream and
    resyncs (M298); a trigger-only consumer runs a full cycle from a fresh read on every marker and may keep the
    stream. Remove "a hint" and the drop-the-stream rule stated for every consumer.
  - `factWatcher.overflowDetected` and `deliverWatchEvent` say that the marker arrives without a later write.
  - Verify by reading the diff: no comment still states one rule for every consumer.
  Result (2026-12-11, lead-developer; commit 0054529): `EventOverflow` says one marker per gap, before any later event
  and also without a later write, and points to `StateStore.Watch` ("a hint" removed). `Watch` states both rules:
  incremental drops the stream and resyncs (M298); trigger-only discards event-built buffers, runs a full cycle from a
  fresh read (no earlier cache or snapshot) and may keep the stream (M305 D5). `WatchOption.StartRevision` now states
  its drop-the-stream rule for an incremental consumer and refers to `Watch` for the trigger-only one.
  `factWatcher.overflowDetected` and `deliverWatchEvent` say the marker also arrives without a later write.
  `grep -rn -i "hint\|broken stream\|treat EventOverflow" store/*.go` (non-test) → nothing.
- [x] 2.8 Docs:
  - `design/graphs/CALL_GRAPH.md`: the memory store watch section gets the retry loop and the constant; the etcd
    forwarder gets the `select`.
  - `design/graphs/CALL_GRAPH.md`: a new "Watch consumers" table (D6). Each row gives the acquisition point
    (file:function and line), classification, overflow response, behavioural test and owner milestone, linking
    1.8's inventory as the authority. Verify: 1.8's `graph index matches inventory` passes.
  - `design/TESTING.md` "Contract suites": no known gaps left; name the classification test.
  - The M305 references in the store contract comments.
  - Verify: graph line numbers match the code, and `TestDocCrossCheck*` passes.
  Result (2026-12-11, lead-developer; commits 0054529, feeb232): CALL_GRAPH "Memory Store Transactions and Watch
  Replay" gains the retry loop, its constant and the capacity (line numbers refreshed); a new "etcd Store Watch
  Forwarder" section shows the `select`; a new "Watch consumers" table (17 rows, lines from the scan's own output)
  names the inventory as the authority. AUTHZ_GRAPH's team-watch note says the marker also arrives on an idle store.
  TESTING.md "Contract suites": no gap open, the classification test named. The idle case's comment in
  `store/contract_watch_test.go` names M305. `TestEveryProductionWatchConsumerIsClassified/graph_index_matches_inventory`
  PASS; `TestDocCrossCheck*` 6 PASS.
- [x] 2.9 1.6 passes. If it does not, stop and report; D4 says no team-watch code change is needed.
  Result (2026-12-11, lead-developer; no team-watch code change): `go test -race -count=1 ./api/ -run
  'TestTeamWatchEndsOnIdleStoreAfterMissedEvents' -v` → PASS (0.10 s).
- [x] 2.10 Gate key syncer (D5, confirmed by the user on 2026-12-11): `forwardGateTLSEvents` signals a change on
  `EventOverflow` as on a TLS fact event, so the syncer runs a full key sync from the current store state. It infers
  nothing from the marker and keeps its watches.
  - Verify: `agent/TestGateKeySyncerSyncsOnOverflowMarker` passes. `design/graphs/NETWORK_GRAPH.md:665` reads "key
    contains /tls/ or EventOverflow → signal".
  Result (2026-12-11, lead-developer; commit 0054529): `forwardGateTLSEvents` signals when `routeEvent.Type ==
  store.EventOverflow` or the key contains the TLS marker; its comment states the trigger-only rule. `go test -race
  -count=1 ./agent/ -run 'TestGateKeySyncer|TestAgentRunsFullCycleOnEveryOverflowMarker' -v` → all PASS,
  `TestGateKeySyncerSyncsOnOverflowMarker` 4.01 s (base: FAIL after 7.02 s). NETWORK_GRAPH.md:665 reads `key contains
  "/tls/" or EventOverflow → signal`, with a line naming M305 D5.
- [x] 2.11 After section 2, 1.7's four trigger-only tests and 1.8's whole classification test pass.
  Result (2026-12-11, lead-developer; commit 5ed0d1d): `go test -race -count=1 ./agent/ ./controllers/ ./security/
  ./store/ -run 'TestAgentRunsFullCycleOnEveryOverflowMarker|TestGateKeySyncerSyncsOnOverflowMarker|
  TestRunnerRunsFullCycleOnEveryOverflowMarker|TestKeyringWatchRefreshesOnOverflowMarker|
  TestEveryProductionWatchConsumerIsClassified' -v` → all 5 PASS (agent 2.03 s, gate key syncer 4.01 s, runner
  2.10 s, keyring 2.03 s, classification 1.52 s).
- [x] 2.12 Inventory, as the user decided on 2026-12-11 (design.md decisions 2 and 3):
  - classify the team watch at `tenant.OpenTeamFactStream`'s store watch: incremental, owners M296/M298, tests
    `api/TestTeamWatchEndsWhenEventsAreMissed`, `api/TestTeamWatchEndsWhenReplayOverflows` and
    `api/TestTeamWatchEndsOnIdleStoreAfterMissedEvents`;
  - list `Server.handleWatch` as an API stream owned by M310;
  - keep the wider detection rule, and make the test's doc comment state it.
  - Verify: `real inventory` passes once 2.13 is done, the mutation proof still fails as recorded, and 1.8 is ticked
    with its result.
  Result (2026-12-11, lead-developer; commit feeb232): the team watch entry is `tenant/team_fact_stream.go
  OpenTeamFactStream`, incremental, owner `M296/M298`, the three api tests; `api/server.go Server.handleWatch` is an
  API stream owned by M310; the file's doc comment states the wider direct-watch rule and the user decision. To carry
  three tests, an entry's and a graph row's test field became a list (`behaviouralTests`; the graph cell is
  comma-separated, compared in order); every test in the list must exist. `go test -count=1 ./store/ -run
  'TestEveryProductionWatchConsumerIsClassified' -v` → PASS, all 5 sub-cases. Mutation proofs (temporary, reverted with
  `git checkout`; output in the scratchpad `t2_12_mutation.txt`): the `Runner.setupControllerWatches` entry removed →
  `real_inventory` FAIL `unlisted watch acquisition point controllers/runner.go:313 Runner.setupControllerWatches
  (direct store Watch)` (as recorded at 1.8) and `graph_index_matches_inventory` FAIL (`... matches no inventory
  entry`); one test dropped from the team watch's graph cell → `graph_index_matches_inventory` FAIL naming the row.
- [x] 2.13 Delete `store/change_stream.go` and `store/change_stream_test.go` (design.md decision 1; M37 dead code that
  skipped the marker).
  - Verify: `go build ./...` and `go vet ./...` with and without the tag pass, and `grep -rn ChangeStream --include=*.go .`
    finds nothing. Remove any graph or doc mention found by `grep -rn "ChangeStream\|change_stream" design/`.
  Result (2026-12-11, lead-developer; commit feeb232): both files removed with `git rm`. `go build ./...`, `go vet
  ./...`, `go vet -tags etcd_integration ./...` → ok; `grep -rn ChangeStream --include=*.go .` → nothing; `grep -rn
  "ChangeStream\|change_stream" design/` → nothing, so no doc change was needed (only this change's own artifacts and
  the archive mention it).
- [x] 2.14 CI (design.md decision 4): in `.github/workflows/test.yml`, a step next to the scale step runs `go test
  -count=10 -timeout=5m -tags etcd_integration -run '^TestStoreContract$/^etcd$/^ResyncAfterCompactionConverges$'
  ./store/` without `-race`.
  - Verify: the command fails on the base commit a485c93, plus the 1.2 test change, in at least one of its 10 runs
    (record the count), and passes after section 2. Record wall time; it must fit the step's timeout.
  - Update `design/TESTING.md` "Contract suites" (or the CI section) to name the step and why it runs without
    `-race`.
  Result (2026-12-11, lead-developer; commit 0054529): step "Store resync after compaction, repeated (etcd tier,
  without -race)" right after the scale step, with a comment on why. Base: `git worktree add --detach
  <scratchpad>/m305/base-worktree d6e81f2` (d6e81f2 = a485c93 plus the section 1 test files only, the 1.2 change among
  them; `git diff --name-only a485c93 d6e81f2` lists only `_test.go` files and tasks.md), the command run there → exit
  1, 2 of 10 FAIL (`consumer at revision 115 did not reach the writer's last revision 300`), 8 PASS, 33 s wall with
  compilation; then `git worktree remove <scratchpad>/m305/base-worktree`. After section 2 (commit feeb232, binary
  built first) → exit 0, 10 of 10 PASS, 12.2 s wall (11.5 s test time), well inside the 5 min timeout. TESTING.md
  "Contract suites" names the step and why it runs without `-race`.

- [x] 2.15 Fix the race in M230's test `api/TestTeamWatchEndsWhenEventsAreMissed/dropped_by_the_multiplexer`
  (design.md, "after the push runs"; classified at 3.3). Test-only; the assertion stays the same.
  - Before starting the team stream, the test waits until the multiplexer has offered every write, the owner move
    included, to the stalled subscriber. For example: a second subscriber on the same prefix, drained continuously,
    receives the owner move. No sleep, and no reading of fields the fan-out goroutine owns (that would be a data
    race).
  - Verify:
    - `go test -race -count=50` of the subtest passes;
    - with a temporary 1 ms delay per event in `fanOutEvents`, which failed 5 of 5 before the fix, the subtest passes
      (command and result);
    - with a temporary change that stops `deliverEvent` sending the missed-events signal, the subtest fails, so it
      still proves the end of the stream;
    - both temporary changes are reverted and do not appear in `git diff`.
  Result (2026-12-11, lead-developer; base d76a344, test-only): a second multiplexer subscriber on the same prefix
  (`fanOutProbe`) is read by the test after every write (`putAndAwaitFanOut`), so it never fills. A probe holding the
  owner move does not yet prove the stalled reader was offered it (the fan-out visits subscribers in map order), so
  one more write, `desired/service/fanout-barrier/image`, follows the move; once the probe has it, the move's fan-out
  round is complete. The stalled reader misses the barrier like the move; assertions unchanged.
  - `go test -race -count=50 -run '^TestTeamWatchEndsWhenEventsAreMissed$' ./api/` → `ok` (1.33 s).
  - Temporary `time.Sleep(time.Millisecond)` at the top of the `fanOutEvents` loop body, `go test -race -count=5 -run
    '^TestTeamWatchEndsWhenEventsAreMissed$/dropped_by_the_multiplexer' -v ./api/` → 5 of 5 PASS; the HEAD test with
    the same delay → 5 of 5 FAIL ("did not end", 5.00 s each).
  - Temporary `if false && subscriber.missedEvents` in `deliverEvent`, same command with `-count=3` → 3 of 3 FAIL:
    "the team stream did not end after the multiplexer dropped an event for it" and the leaked AFTER_MOVE fact.
  - Both reverted from a copy of the original file; `git status --short` → only the test file and this tasks.md.
  - `go test -race ./api/` → `ok` (13.9 s); `go vet` and `golangci-lint run` on `./api/...` with and without
    `etcd_integration` → ok, 0 issues; `gofmt -l api/` → no file.
  Main-session check (2026-12-11, 940b7a0):
  - The added barrier write is accepted as keeping the scenario. `shared.subscribers` is a map, so the fan-out order
    is random, and only a later write proves that the owner move's pass over every subscriber finished. The barrier
    service is owned by no team, so the payments stream hides it anyway.
  - Script `scratchpad/m305/verify-2.15.sh`, run in a temporary worktree of 940b7a0:
    - `-race -count=50`: 50 of 50 pass;
    - with the 1 ms fan-out delay: 5 of 5 pass;
    - with the missed-events signal disabled: 3 of 3 fail.
  - gofmt clean; golangci-lint `./api/...` with and without the tag: 0 issues.

## 3. Verification and review

- [x] 3.1 gofmt, plus golangci-lint with and without `--build-tags etcd_integration`: 0 issues.
  Result (2026-12-11, lead-developer; commit 5ed0d1d): `gofmt -l .` → no file; `golangci-lint run ./...` and
  `golangci-lint run --build-tags etcd_integration ./...` → 0 issues each; `go vet ./...` and `go vet -tags
  etcd_integration ./...` → ok. Also run before each of the section 2 commits.
- [x] 3.2 Full runs:
  - `go test -race -short -count=1 -timeout=10m -tags etcd_integration ./...` and the CI scale step's command, with
    wall times. Record the per-backend `TestStoreContract` counts from a `-v` run of `./store/`.
  - A known flaky test (`TestControlPlaneRestart_NoDataLoss`, milestones.md Runner hardening; M293) is recorded and
    not rerun.
  Result (2026-12-11, lead-developer; tree of commit feeb232 plus a comment-only test edit, committed in 5ed0d1d;
  script `scratchpad/m305/scripts/full-3_2.sh`, ETCD_BIN as pinned):
  - the full tier → exit 0, 103 s: 21 packages ok, 2 without test files (chaos, infra), none failed;
    `TestControlPlaneRestart_NoDataLoss` did not fail, nothing rerun;
  - the CI scale step's command → exit 0, 17 s;
  - the new CI resync step's command → exit 0, 13 s (10 of 10);
  - `go test -race -short -count=1 -timeout=10m -tags etcd_integration ./store/ -v` → exit 0, 75 s: `TestStoreContract`
    memory 30 PASS, etcd 32 PASS, 0 FAIL, 0 SKIP, no known gap logged.
  Main-session check (2026-12-11, 2efd4a1): the product diff matches D1–D6.
  - Memory: one pass of non-blocking sends under `eventMutex`, no lock while waiting; it stops when nothing is owed
    or the store is closed.
  - etcd: the marker send is one case of the same `select` as the responses, so cancellation and compaction are
    still observed.
  - Gate key syncer: it signals on `EventOverflow`.
  - Inventory: every listed behavioural test is checked for existence, and an incremental or trigger-only entry still
    needs one.
  - Script `scratchpad/m305/verify-section2.sh`, all PASS: the contract watch cases with `-race` (26 s); the strict
    gaps, inventory and helper tests; the api team-watch tests; the four trigger-only tests with `-race`; the CI
    resync step 10 of 10 (13 s); gofmt; go vet and golangci-lint with and without the tag (0 issues).
- [x] 3.3 Push runs on the user's push:
  Result (2026-12-11, main session; push of ed4b8c0): 6 of 7 workflows passed (E2E Cluster Test 48820510079,
  Security Tests, Authentication Tests, Trivy, CodeQL, Pages). Test 48820509793 failed in the job `test`, step
  "Test with race detector (with the etcd tier)", on one subtest:
  `api/TestTeamWatchEndsWhenEventsAreMissed/dropped_by_the_multiplexer` (M230's test), "the team stream did not end
  after the multiplexer dropped an event for it". Nothing was rerun. The new non-race resync step was not reached.
  - **Classified as a test bug that predates M305, not an M305 defect:**
    - **Code:** `Put` returns once the event is in the multiplexer's store channel. `fanOutEvents` delivers to
      subscribers in its own goroutine. The test assumes the subscriber's 64-slot buffer is full, and the owner move
      dropped, before its reader starts, and nothing makes it wait for that.
    - **Proof** (`scratchpad/m305/slow-fanout-proof.sh`): on the base a485c93, with no M305 code, a 1 ms delay per
      event in `fanOutEvents` (in a temporary worktree) makes the subtest fail 5 of 5 times with the CI message.
    - **Without the delay** (`classify-multiplexer-test.sh`): 0 of 300 failures on the base and 0 of 300 on HEAD
      (`-race`, cpu 1, 2 and 4).
    - **CI history** (`ci-history.sh`): the same subtest failed on 2026-12-10, in run 48574493442 on e66b421, before
      M305. That failure was never recorded. It is one of only 2 Test failures in the last 60 runs.
    - **M305's diff** does not touch the multiplexer. The memory store's new code runs only after a store-level
      drop, and this test writes 81 facts into a 256-slot channel.
  - Where the fix goes is the user's decision (asked 2026-12-11). The user decided to fix it in M305 (task 2.15).
  Result (2026-12-11, main session; push of 37360b0, after 2.15): all 5 workflows the push triggered passed:
  - Test 48824950730: the race step with the etcd tier, the scale step, and the new step "Store resync after
    compaction, repeated (etcd tier, without -race)";
  - E2E Cluster Test 48824950896;
  - CodeQL, Trivy and Pages.
  Security Tests and Authentication Tests were not triggered by this push.
  - the `test` job passes with the etcd tier;
  - the E2E push run passes.
- [x] 3.4 Independent review (CLAUDE.md):
  - `code-reviewer` on correctness, with the Codex adversarial review, or Codex recorded as unavailable;
  - a separate patterns review against `design/Anti-pattern.md`.
  - Not `security-audit`: no auth, secrets, enrollment or network-facing change (the user agreed on 2026-12-11).
    Task 2.10 touches the gate TLS key path but only adds a wake-up for the existing authorized fetch; the user
    approved it without an audit.
  - The reviewer runs the new tests on the base commit and confirms that the ones recorded failing in section 1 fail
    there.
  - Record each finding as fixed or rejected with one line of reasoning. Stop after each round for the user; at most
    2 rounds.
  Round 1 (2026-12-11, diff a485c93..37360b0; full reviews in
  `~/.claude/projects/-home-bozhan-REPOS-ccattler/handoff/m305/review1_{correctness,patterns}.md`):
  - **Codex** adversarial review: unavailable for both, because its usage limit lasts until 2026-12-18.
  - **Correctness** (`code-reviewer`): APPROVE, no Critical, High or Medium finding.
    - It traced the memory retry loop, the etcd forwarder and the D5 fresh reads of all four trigger-only
      consumers.
    - Base vs HEAD: every test recorded failing in section 1 fails on a485c93 and passes on HEAD. The CI resync
      step failed 3 of 10 times on the base and passed 10 of 10 on HEAD.
    - Eight temporary code breaks were each caught by an assertion.
    - It noted the limits of the D6 detection rule (a field or function-call option, a two-way or named channel
      type, a helper called through a function value). No current consumer uses them, so they are not findings.
  - **Patterns** (`code-reviewer`): APPROVE, two Low findings, both confirmed in the code by the main session:
    - P-1, graph line references drifted by this diff:
      - EXTENSIBILITY_GRAPH.md:367 (store.go 124–182 → 126–189) and :390 (memory.go:121 → 122);
      - BACKUP_GRAPH.md:155 (etcd.go:67 → 62);
      - CONTROLLER_DATA_FLOW_GRAPH.md:41 (etcd.go:258 → 253) and :42 (memory.go:305 → 306).
      - Proposed: fix.
    - P-2, eight new test doc comments longer than 4 lines (CLAUDE.md "Comment every function ... (max 4 lines)"):
      store/watch_consumer_inventory_test.go:686, store/contract_watch_test.go:311 and :423,
      api/team_watch_idle_overflow_test.go:37, agent/agent_overflow_marker_test.go:91 and :195,
      controllers/runner_overflow_marker_test.go:81, security/keyring_overflow_marker_test.go:85. Proposed: fix.
  - Stopped for the user's decision (review-rounds rule).
  Round 1 fixes (2026-12-11, lead-developer; the user approved both, no second round):
  - P-1 fixed: the five references now match HEAD (store.go 126–189, memory.go:122, etcd.go:62, etcd.go:253,
    memory.go:306). The method rows under EXTENSIBILITY_GRAPH.md:367 (Get … Close, `MaxPrefixesPerSnapshotRead`)
    matched a485c93 and were shifted by this diff too, so they now match HEAD (:129 … :188, :195).
    BACKUP_GRAPH.md:133 and CONTROLLER_DATA_FLOW_GRAPH.md:319 left as they are (stale before M305).
  - P-2 fixed: the eight doc comments are at most 4 lines, each with its spec reference and claim; no test body
    changed.
  - Checks: gofmt clean; `go vet ./...` and with `-tags etcd_integration`: clean; golangci-lint with and without
    `--build-tags etcd_integration`: 0 issues; `go test -count=1 ./store/ ./api/ ./agent/ ./controllers/
    ./security/`: ok; `go test -count=1 -run TestDocCrossCheck ./...`: ok;
    `TestEveryProductionWatchConsumerIsClassified`: PASS.
  Main-session check (2026-12-11, 1164f32):
  - In the test files, only comment lines changed (`git show 1164f32 -- '*_test.go'` has no other +/- line).
  - Every updated line number was read against the source at HEAD: the 14 store.go method rows and :195,
    memory.go:122 and :306, etcd.go:62.
  - CONTROLLER_DATA_FLOW_GRAPH.md:41 names etcd.go:253, the same `checkClosed` statement that :258 named at a485c93.
  - The extra EXTENSIBILITY rows were shifted by this diff, so they belong to P-1; accepted.
  - Review complete: one round, both reviews APPROVE, P-1 and P-2 fixed. No second round (user decision,
    2026-12-11).
- [x] 3.5 The full Deploy Testbed run that closes the milestone, dispatched by the user. Its job summary says `full
  run`, with no check group skipped and every replay case run. Record the run ID and result.
  Result (2026-12-11, main session): Deploy Testbed Cluster 48833536309 on e3a0a5e (the final M305 commit),
  `workflow_dispatch`, job `deploy` = success.
  - `RUN_KIND: full`, `DEPLOY_OUTCOME: success`, `REPLAY_OUTCOME: success`, so the summary reads "This is a **full
    run** and it passed".
  - `skipped check groups: none` (`SKIP_CHECKS` empty).
  - Workloads `airflow,whoami,whoami-multiport,gate-tls`.
  - Adversarial replay `Results: 44 passed, 0 failed, 0 skipped`.
  - Skipped steps: only "Clear existing workloads" and the two on-failure steps.
  - Checked with `scratchpad/m305-3.5-check.sh 48833536309`.
  - An earlier dispatch on 37360b0 (48833362285) was cancelled by the user before the push of e3a0a5e and is not
    cited.

## Workflow follow-up

- Release with `scripts/release.sh M305 <tag>` after 3.5.
- Archive the change. Sync the specs (`fact-store-contract`, `fact-store-watches`, `service-ownership`), validate
  all specs strictly, and move Phase 305 and its row to `milestones-archive.md`.
- M310 (API watch streams that hide missed events) is next in the bug queue, filed on 2026-12-11.
