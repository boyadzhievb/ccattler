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

- [ ] 1.1 Record the existing gap case on the base commit.
  - Command: `go test -count=1 -tags etcd_integration ./store/ -run
    'TestStoreContract/(memory|etcd)/OverflowMarkerReachesIdleWatcher$' -v`.
  - Verify: it fails on both backends ("no EventOverflow within 2s"), and the known-gap runner reports both entries
    as open gaps (M305).
- [ ] 1.2 `ResyncAfterCompactionConverges` with an unlimited writer (D3).
  - Remove `resyncWriterInFlightLimit` and the case's slot channel, and remove `releaseInFlightSlot` only if no other
    case uses it. Keep every assertion.
  - Record on the base: `-count=20` on each backend, without `-race` and with it, giving runs and failures.
  - Verify: etcd fails in some runs, as M304 measured (about 3 in 10). If both backends pass 20 of 20, record that
    and report it before section 2: the case would then not prove the fix.
- [ ] 1.3 The new contract case `OverflowMarkerReachesIdleWatcherAgain` (spec: "Two gaps on the same watch, with
  an idle interval between them"; D1 property 5).
  - First gap: stall, commit `cap + 1` changes with nothing afterwards, then read the held changes and the marker.
  - Idle interval of at least 1 s: nothing arrives.
  - Second gap: stall again, commit `cap + 1` changes with nothing afterwards, then read the held changes and expect
    the second marker within `overflowIdleBound`. Then commit one change and expect it last.
  - Check the whole order as the spec lists it, with exactly one marker per gap.
  - Stay under etcd's write burst (D3). Record it failing on both backends on the base: on the idle store the first
    marker never arrives.
- [ ] 1.4 The new contract case `OverflowMarkerSentOncePerGap` (spec: "A later change arriving while the marker is
  owed"; D1 property 4).
  - Each round: stall, commit `cap + 1` changes, read two held changes, commit one more change, then read
    everything. Expect the rest of the held changes, exactly one marker, then the later change, and nothing else
    within 2 s.
  - Several rounds, as many as etcd's write limiter allows (retry on `ErrWriteRateLimited`).
  - Record on the base: expected to pass on both backends, because the later write carries the marker today. It
    guards against the retry and the later event both sending a marker.
- [ ] 1.5 The new contract case `TransactionAtLimitReachesCaughtUpWatcher` (spec: "Transaction at the operation
  limit"; D2).
  - Open a prefix watch on `/t/`, write one change and read it, so the watcher is caught up. Then commit exactly one
    transaction of `TransactionOperationLimit` (128) puts, and read.
  - Expect all 128 puts in revision order and no `EventOverflow`.
  - Record on the base: it fails on etcd (a 64-slot channel) and passes on memory (256).
- [ ] 1.6 `api/TestTeamWatchEndsOnIdleStoreAfterMissedEvents` (spec `service-ownership`).
  - Set up a memory store with a small watch channel (`SetWatchChannelBufferSize`), and a `team/payments` stream on
    `desired/service/` opened through `tenant.OpenTeamFactStream`, the production path.
  - The reader stalls while more of `checkout`'s facts are committed than the channel holds; nothing is written after
    them.
  - Expect the close frame "events may have been missed; reconnect" within 2 s after the held facts.
  - Record it failing on the base: the stream stays open.
- [ ] 1.7 Trigger-only consumer tests (spec `fact-store-watches`, "A trigger-only consumer runs a full cycle on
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
- [ ] 1.8 `store/TestEveryProductionWatchConsumerIsClassified` (spec `fact-store-watches`, "Every production watch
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
- [ ] 1.9 Run the whole suite on the base with the new tests:
  `go test -race -count=1 -tags etcd_integration ./store/ ./api/ ./controllers/ ./agent/ ./security/`.
  - Record which tests fail; they must be exactly the ones listed in 1.1–1.8 as failing.
  - Any other failure stops the work and goes to the user.
- [ ] 1.10 Stop point: commit section 1 (tests and recorded results) and report to the main session. Section 2
  starts only after the main session has checked the base results.

## 2. Implementation

- [ ] 2.1 Add Flow 39, "A watch consumer learns of lost events (M305)", to `design/runtime-invariant-flows.md`, as
  in design.md "Flow". Link it from the C8 line of Flow 38. Verify: `TestDocCrossCheck*` passes.
- [ ] 2.2 The shared marker-only helper in `store/watch_delivery.go` (D1): `sendOwedOverflowMarker(sender) bool`,
  next to `deliverWatchEvent`.
  - Verify: a unit test in `store/watch_delivery_test.go`: the marker is sent when there is room and reported unsent
    when the channel is full, and the channel never holds two markers for one gap.
- [ ] 2.3 Memory store retry loop (D1, required properties 1, 2 and 4).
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
- [ ] 2.4 etcd forwarder (D1, required properties 3 and 4): while a marker is owed, `forwardEtcdWatchEvents` also
  offers it in its `select`, on a channel that is nil unless the marker is owed. Responses, cancellation and
  compaction are handled in the same `select` as today.
  - Verify:
    - 1.1, 1.3 and 1.4 pass on `etcd`;
    - `-count=20 -race` of the overflow cases on `etcd` passes;
    - `WatchFromCompactedRevisionIsCompacted` still passes;
    - a tagged test cancels a watch that owes a marker to a consumer that never reads, and the forwarder returns (the
      goroutine count is back).
- [ ] 2.5 One capacity (D2): `defaultWatchChannelCapacity` = 256 in package store replaces `defaultEtcdWatchBuffer`
  and `defaultWatchChannelBufferSize`. Its comment states why 256 (at least twice `TransactionOperationLimit`) and
  that it covers one transaction reaching a caught-up watcher, not concurrent writes or a slow consumer.
  - Verify: 1.5 passes on both backends.
- [ ] 2.6 Remove both `OverflowMarkerReachesIdleWatcher` entries from `store/contract_gaps_test.go` (D3), with an
  empty-list check if the runner needs one.
  - Verify:
    - `TestStoreContract` passes on both backends with no known gap;
    - `TestStoreContractKnownGapsAreStrict` passes;
    - 1.2 passes `-count=20` on each backend, with and without `-race`.
- [ ] 2.7 Doc comments:
  - `store/store.go` `EventOverflow` and `Watch` state the D5 contract: an incremental consumer drops the stream and
    resyncs (M298); a trigger-only consumer runs a full cycle from a fresh read on every marker and may keep the
    stream. Remove "a hint" and the drop-the-stream rule stated for every consumer.
  - `factWatcher.overflowDetected` and `deliverWatchEvent` say that the marker arrives without a later write.
  - Verify by reading the diff: no comment still states one rule for every consumer.
- [ ] 2.8 Docs:
  - `design/graphs/CALL_GRAPH.md`: the memory store watch section gets the retry loop and the constant; the etcd
    forwarder gets the `select`.
  - `design/graphs/CALL_GRAPH.md`: a new "Watch consumers" table (D6). Each row gives the acquisition point
    (file:function and line), classification, overflow response, behavioural test and owner milestone, linking
    1.8's inventory as the authority. Verify: 1.8's `graph index matches inventory` passes.
  - `design/TESTING.md` "Contract suites": no known gaps left; name the classification test.
  - The M305 references in the store contract comments.
  - Verify: graph line numbers match the code, and `TestDocCrossCheck*` passes.
- [ ] 2.9 1.6 passes. If it does not, stop and report; D4 says no team-watch code change is needed.
- [ ] 2.10 Gate key syncer (D5, confirmed by the user on 2026-12-11): `forwardGateTLSEvents` signals a change on
  `EventOverflow` as on a TLS fact event, so the syncer runs a full key sync from the current store state. It infers
  nothing from the marker and keeps its watches.
  - Verify: `agent/TestGateKeySyncerSyncsOnOverflowMarker` passes. `design/graphs/NETWORK_GRAPH.md:665` reads "key
    contains /tls/ or EventOverflow → signal".
- [ ] 2.11 After section 2, 1.7's four trigger-only tests and 1.8's whole classification test pass.

## 3. Verification and review

- [ ] 3.1 gofmt, plus golangci-lint with and without `--build-tags etcd_integration`: 0 issues.
- [ ] 3.2 Full runs:
  - `go test -race -short -count=1 -timeout=10m -tags etcd_integration ./...` and the CI scale step's command, with
    wall times. Record the per-backend `TestStoreContract` counts from a `-v` run of `./store/`.
  - A known flaky test (`TestControlPlaneRestart_NoDataLoss`, milestones.md Runner hardening; M293) is recorded and
    not rerun.
- [ ] 3.3 Push runs on the user's push:
  - the `test` job passes with the etcd tier;
  - the E2E push run passes.
- [ ] 3.4 Independent review (CLAUDE.md):
  - `code-reviewer` on correctness, with the Codex adversarial review, or Codex recorded as unavailable;
  - a separate patterns review against `design/Anti-pattern.md`.
  - Not `security-audit`: no auth, secrets, enrollment or network-facing change (the user agreed on 2026-12-11).
    Task 2.10 touches the gate TLS key path but only adds a wake-up for the existing authorized fetch; the user
    approved it without an audit.
  - The reviewer runs the new tests on the base commit and confirms that the ones recorded failing in section 1 fail
    there.
  - Record each finding as fixed or rejected with one line of reasoning. Stop after each round for the user; at most
    2 rounds.
- [ ] 3.5 The full Deploy Testbed run that closes the milestone, dispatched by the user. Its job summary says `full
  run`, with no check group skipped and every replay case run. Record the run ID and result.

## Workflow follow-up

- Release with `scripts/release.sh M305 <tag>` after 3.5.
- Archive the change. Sync the specs (`fact-store-contract`, `fact-store-watches`, `service-ownership`), validate
  all specs strictly, and move Phase 305 and its row to `milestones-archive.md`.
- M310 (API watch streams that hide missed events) is next in the bug queue, filed on 2026-12-11.
