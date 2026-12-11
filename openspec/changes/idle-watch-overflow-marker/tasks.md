# Tasks

Milestone M305. Design: [design.md](design.md). Spec deltas:
- [specs/fact-store-contract/spec.md](specs/fact-store-contract/spec.md)
- [specs/service-ownership/spec.md](specs/service-ownership/spec.md)

Every tagged run uses `ETCD_BIN` (etcd v3.5.16, as pinned in CI). Base commit: the commit that records this
proposal's approval.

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
- [ ] 1.3 The new contract case `OverflowMarkerReachesIdleWatcherAgain` (spec: "A second gap on the same watch").
  - Do a first gap: fill, read the held changes and the marker. A later write may trigger the first marker on the
    base, so the case reaches the second gap.
  - Then do a second gap of `cap + 1` changes with nothing written afterwards, and expect a second `EventOverflow`
    within `overflowIdleBound`.
  - Stay under etcd's write burst (D3). Record it failing on both backends on the base.
- [ ] 1.4 The new contract case `TransactionAtLimitReachesCaughtUpWatcher` (spec: "One transaction's changes reach
  a caught-up watcher whole").
  - Open a prefix watch on `/t/`, commit one transaction of `TransactionOperationLimit` puts, then read.
  - Expect all puts in revision order and no `EventOverflow`.
  - Record on the base: it fails on etcd (a 64-slot channel) and passes on memory (256).
- [ ] 1.5 `api/TestTeamWatchEndsOnIdleStoreAfterMissedEvents` (spec `service-ownership`).
  - Set up a memory store with a small watch channel (`SetWatchChannelBufferSize`), and a `team/payments` stream on
    `desired/service/` opened through `tenant.OpenTeamFactStream`, the production path.
  - The reader stalls while more of `checkout`'s facts are committed than the channel holds; nothing is written after
    them.
  - Expect the close frame "events may have been missed; reconnect" within 2 s after the held facts.
  - Record it failing on the base: the stream stays open.
- [ ] 1.6 Run the whole suite on the base with the new cases:
  `go test -race -count=1 -tags etcd_integration ./store/ ./api/`.
  - Record which cases fail; they must be exactly the ones listed in 1.1–1.5.
  - Any other failure stops the work and goes to the user.

## 2. Implementation

- [ ] 2.1 Add Flow 39, "A watch consumer learns of lost events (M305)", to `design/runtime-invariant-flows.md`, as
  in design.md "Flow". Link it from the C8 line of Flow 38. Verify: `TestDocCrossCheck*` passes.
- [ ] 2.2 The shared marker-only helper in `store/watch_delivery.go` (D1): `sendOwedOverflowMarker(sender) bool`,
  next to `deliverWatchEvent`.
  - Verify: a unit test in `store/watch_delivery_test.go`: the marker is sent when there is room and reported unsent
    when the channel is full, and the channel never holds two markers for one gap.
- [ ] 2.3 Memory store retry loop (D1).
  - Start it under `eventMutex` when a drop makes a watcher owe the marker and no loop is running.
  - Each `overflowMarkerRetryInterval` (100 ms, a named constant) it sends owed markers through the helper. It exits
    when nothing is owed or the store is closed.
  - It takes only `eventMutex`. Write the lock order in the comment.
  - Verify:
    - 1.1 and 1.3 pass on `memory`;
    - a unit test shows the loop stops after the owed watcher's context is cancelled and after `Close`, with no send on
      a closed channel;
    - `go test -race -count=50 ./store/ -run 'TestStoreContract/memory/OverflowMarker'` passes.
- [ ] 2.4 etcd forwarder (D1): while a marker is owed, `forwardEtcdWatchEvents` also offers it in its `select`, on a
  channel that is nil unless the marker is owed.
  - Verify: 1.1 and 1.3 pass on `etcd`. `-count=20 -race` of the overflow cases on `etcd` passes.
- [ ] 2.5 One capacity (D2): `defaultWatchChannelCapacity` = 256 in package store replaces `defaultEtcdWatchBuffer`
  and `defaultWatchChannelBufferSize`. Its comment states why 256: at least twice `TransactionOperationLimit`.
  - Verify: 1.4 passes on both backends.
- [ ] 2.6 Remove both `OverflowMarkerReachesIdleWatcher` entries from `store/contract_gaps_test.go` (D3), with an
  empty-list check if the runner needs one.
  - Verify:
    - `TestStoreContract` passes on both backends with no known gap;
    - `TestStoreContractKnownGapsAreStrict` passes;
    - 1.2 passes `-count=20` on each backend, with and without `-race`.
- [ ] 2.7 Doc comments: `store/store.go` (`EventOverflow`, `Watch`), `factWatcher.overflowDetected` and
  `deliverWatchEvent` say that the marker arrives without a later write. Verify by reading the diff.
- [ ] 2.8 Docs:
  - `design/graphs/CALL_GRAPH.md`: the memory store watch section gets the retry loop and the constant; the etcd
    forwarder gets the `select`.
  - `design/TESTING.md` "Contract suites": no known gaps left.
  - The M305 references in the store contract comments.
  - Verify: graph line numbers match the code, and `TestDocCrossCheck*` passes.
- [ ] 2.9 1.5 passes. If it does not, stop and report; D4 says no team-watch code change is needed.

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
  - Not `security-audit`: no auth, secrets, enrollment or network-facing change.
  - The reviewer runs the new tests on the base commit and confirms they fail there.
  - Record each finding as fixed or rejected with one line of reasoning. Stop after each round for the user; at most
    2 rounds.
- [ ] 3.5 The full Deploy Testbed run that closes the milestone, dispatched by the user. Its job summary says `full
  run`, with no check group skipped and every replay case run. Record the run ID and result.

## Workflow follow-up

- Release with `scripts/release.sh M305 <tag>` after 3.5.
- Archive the change. Sync the specs (`fact-store-contract`, `service-ownership`), validate all specs strictly, and
  move Phase 305 and its row to `milestones-archive.md`.
- If the user decides so, file the API multiplexer and cluster-stream bug as its own milestone (proposal, "Out of
  scope").
