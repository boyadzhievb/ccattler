# Tasks

Milestones M266 and M298 (bug bundle 2). Design: [design.md](design.md). Spec deltas:
[specs/fact-store-writes/spec.md](specs/fact-store-writes/spec.md),
[specs/fact-store-watches/spec.md](specs/fact-store-watches/spec.md).

## 1. Tests first (record each failing before section 2)

- [x] 1.1 `TestMemoryStoreTransactionUnchangedPutBumpsRevision` (store): unchanged put in a transaction → new
  revision and a put event; sub-case `plain put skips` → `Put` of the same value keeps the revision, no event.
  Record the failure of the first part.
  Recorded failing on 6139448 (`go test -count=1 ./store/ -run TestMemoryStoreTransactionUnchangedPutBumpsRevision`):
  `transaction_put_writes`: "revision after the unchanged transactional put = 1, want greater than 1" and "no watch
  event for the unchanged transactional put of derived/x/a"; `plain put skips` passes.
  (`store/memory_unchanged_put_test.go`)
- [x] 1.2 `TestAgentDoesNotRewriteUnchangedInstanceState` (agent), through a wrapper that counts `Transaction` calls
  and the puts in them (the memory store hides unchanged transactional puts until 2.3): five cycles of a running
  instance with nothing changing → no put of `state` or `node` and no publish transaction; sub-case `changed state is
  written` (stored `starting`, observed running → one state put, no node put); sub-case `only the changed fact is
  written` (stored IP differs → only the IP is put, with the state revision compare and the placement guard). Record
  the failures.
  Recorded failing on 6139448 (`go test -count=1 ./agent/ -run TestAgentDoesNotRewriteUnchangedInstanceState`,
  `agent/unchanged_state_publish_test.go`, wrapper `transactionCountingStore`, cycles through
  `executeReconciliationCycle` after one settling cycle): "5 quiet cycles put the state 5 times and the node 5 times,
  want 0", "5 quiet cycles sent 5 publish transactions, want 0"; `changed state is written`: "the node was put 1
  times, want 0"; `only the changed fact is written`: "publish put [observed/instance/web-1/state
  observed/instance/web-1/node observed/instance/web-1/ip], want only observed/instance/web-1/ip".
- [x] 1.3 `TestRunnerDropsUnchangedPuts` (controllers): a test controller proposes an unchanged and a new put → only
  the new key is written and no event for the unchanged key; sub-case `nothing left` → no transaction is sent (count
  `Transaction` calls on a wrapper) and the controller's pending post-commit operation runs (the test controller
  implements `PostCommitController`). Record the failures.
  Recorded failing on 6139448 (`go test -count=1 ./controllers/ -run TestRunnerDropsUnchangedPuts`,
  `controllers/runner_unchanged_puts_test.go`, wrapper `operationRecordingStore`): "transaction 0 sent a put of the
  unchanged derived/x/a"; `nothing left`: "1 transactions sent for only unchanged puts, want 0: [[{0 derived/x/a
  [49]}]]". (The post-commit count already passes there, through the commit path.)
- [x] 1.4 `agent/instance_write_audit_test.go`: remove the state-and-node exemption from `checkNoUnchangedPuts`, so
  `TestPublishRuleHoldsWhenAnyWriteFails` checks every committed put. Record its failure (unchanged state and node
  puts). This tightens an existing test; it is never loosened again.
  Recorded failing on 6139448 (`go test -count=1 ./agent/ -run TestPublishRuleHoldsWhenAnyWriteFails`): 37
  "unchanged values" errors, first key `observed/instance/web-1/node` (20) or `observed/instance/web-1/state` (17),
  e.g. "running_path,_2_host_ports: write 1 put 1 unchanged values, first observed/instance/web-1/node".
- [x] 1.5 `TestWatchReplayLongerThanBufferSignalsOverflow` (store, memory store with a small channel set through
  `SetWatchChannelBufferSize`): sub-cases `below capacity` (every event, in order, no marker) and `exactly capacity`
  (all N, in order, no marker); main case, N + 1 writes and an idle store → the first event is `EventOverflow`,
  received within a timeout with no further write, and no replay event; sub-case `live events follow the marker` →
  marker, then the new write. Record the failures (main case and live sub-case).
  Recorded failing on 6139448 (`go test -count=1 ./store/ -run TestWatchReplayLongerThanBufferSignalsOverflow`,
  `store/memory_watch_replay_test.go`, channel of 4): `longer than capacity, idle store` and `live events follow the
  marker`: "first event = type 0 key "p/0", want EventOverflow"; `below capacity` and `exactly capacity` pass. Added
  for D4's minimum: `TestSetWatchChannelBufferSizeKeepsRoomForTheMarker`, failing "buffer size 0: channel capacity
  0, want 1".
- [x] 1.6 `TestEventProjectorResyncsWhenReplayOverflows` (controllers) and `TestTeamWatchEndsWhenReplayOverflows`
  (api), as in the `fact-store-watches` consumer scenarios, each on a memory store with a small channel; the cancelled
  old watch is observed through a store wrapper that records each watch's context. Record the failures.
  Recorded failing on 6139448: `go test -count=1 ./controllers/ -run TestEventProjectorResyncsWhenReplayOverflows`
  (`controllers/event_projector_replay_overflow_test.go`, wrapper `watchGateStore`): "timed out after 6s waiting for
  the projector's resync after the overflowed replay"; `go test -count=1 ./api/ -run
  TestTeamWatchEndsWhenReplayOverflows` (`api/team_watch_replay_overflow_test.go`, `scriptedStore.watchContexts`):
  "payments stream delivered 4 replay events before its end, want none" and "payments stream did not end with the
  close frame "events may have been missed; reconnect"" (the fifth change was lost without a marker).

## 2. Implementation

- [x] 2.1 D1: `publishInstanceStateUnlessStopped` leaves out the state put when its read's value equals the observed
  state, and the node put when the stored node already names this node (`dropNoOpChanges`); with nothing left it
  returns true without a transaction; otherwise one transaction as today (state revision compare, placement guard).
  Doc comment updated (≤ 4 lines).
  Done in `agent/agent.go` (`publishInstanceStateUnlessStopped`). `go test -count=1 ./agent/ -run
  'TestAgentDoesNotRewriteUnchangedInstanceState|TestPublishRuleHoldsWhenAnyWriteFails|TestAgentNeverOverwritesConcurrentStop'`
  → ok (after the 2.4 adjustments of the sweep's publish identification).
- [x] 2.2 D2: `dropUnchangedPuts(changes, allFacts)` in `controllers/runner.go`, called after `enforceWriteDomain` and
  before `validateAndCapChanges`; scanned values looked up in a map; when nothing is left, return as for a reconcile
  with no changes (post-commit operations run). Before wiring it, grep every controller's `store.OpPut` changes for
  values that are timestamps or counters meant to bump a revision; record the result here.
  Grep (`time.Now|Unix|RFC3339|touch|bump|heartbeat|generation|.Revision` over `controllers/`, `scheduler/`, non-test):
  the timestamp puts (rollout progress/started/rolled-back at, cronjob last-scheduled, keyring retiring-since and
  completed, credential issued/expires at, route TLS not-after, scheduler move timestamp) carry a time the controller
  reads back as a value; an equal value is the same fact, so dropping it loses nothing. No controller puts a counter
  or touches a key to bump its revision; node leases and leader leases are written outside the runner
  (`agent/telemetry.go`, `controllers/leader.go`); `resource_migration.go` uses its own revision compares, not a
  re-put. Wired in `attemptSingleReconciliation`; `go test -count=1 ./controllers/ -run TestRunnerDropsUnchangedPuts`
  → ok.
- [x] 2.3 D3: `MemoryStore` transactions treat an unchanged put as a write (new mod revision, same create revision, a
  put event; `transactionWouldMutateState` true). `MemoryStore.Put` unchanged. Remove `etcdLikeStore` from
  `scheduler/unplaced_facts_test.go` and run its test on the plain memory store.
  `store/memory.go`: a transactional put goes through `applyPut` (the duplicate `executePutOperation` removed);
  `transactionWouldMutateState` is true for any put. `etcdLikeStore` removed;
  `TestSchedulerDoesNotRetriggerItselfWithAnUnplacedInstance` runs on `store.NewMemoryStore()` → ok;
  `TestMemoryStoreTransactionUnchangedPutBumpsRevision` → ok.
- [x] 2.4 Run `go test -count=1 ./...`. For every test that now fails, record here: test, cause, **loop fixed** or
  **test adjusted**, one line each. Stop and report to the main session if more than about ten tests fail or the
  causes reach unrelated subsystems.
  `go test -count=1 ./...` after 2.1-2.3: every package ok except the D4/D5 tests still waiting for 2.5/2.6
  (`TestWatchReplayLongerThanBufferSignalsOverflow`, `TestSetWatchChannelBufferSizeKeepsRoomForTheMarker`,
  `TestEventProjectorResyncsWhenReplayOverflows`, `TestTeamWatchEndsWhenReplayOverflows`). No test failed from D3
  (no hidden write loop on the memory store). Three agent tests fell out of D1, all **test adjusted**: each told a
  state publish by its state or node put, which a publish now leaves out when unchanged; they now tell it by its
  compare on the state revision (and node-1's placement), checks unchanged:
  - `TestPublishRuleHoldsWhenAnyWriteFails` (`committedStatePublishes`, `startingPublishWriteNumber`, new helper
    `isStatePublishWrite`): the running path's starting publish puts no state (already `starting`) → was not found.
  - `TestStartingPublishIdentifiedByItsTransaction`: its fake publish had no state compare; given the compare, plus a
    case "unchanged state, followed by the overflow".
  - `TestSourcePublishNeverOverwritesTargetIP` (`moveAfterSourceStateStore`): its hook waited for a put of node =
    node-1, which the source no longer re-puts → "the move was never injected".
- [x] 2.5 D4: `MemoryStore.Watch` collects the matching replay under `eventMutex`; it sends all of it when it fits
  the channel, else one `EventOverflow` and no replay event; then registers the watcher as today.
  `SetWatchChannelBufferSize` raises a value below 1 to 1. The `Watch` and `WatchOption.StartRevision` doc comments in
  `store/store.go` state the rule and the consumer's duty (drop the stream, resync from a fresh snapshot, open a new
  watch).
  `store/memory.go`: new `queueWatchReplay` (counts the matching events, then all of them or one marker; blocking
  sends into the new, empty channel), `minimumWatchChannelBufferSize` = 1 in `SetWatchChannelBufferSize`;
  `store/store.go` doc comments updated. `go test -count=1 ./store/` → ok (`TestWatchReplayLongerThanBufferSignalsOverflow`
  and `TestSetWatchChannelBufferSizeKeepsRoomForTheMarker` pass); `TestTeamWatchEndsWhenReplayOverflows` passes with
  D4 alone.
- [x] 2.6 D5: `EventProjector.watchPrefixWithReconnect` opens each watch on a child context and cancels it when it
  stops reading that watch (marker, closed channel).
  `controllers/event_projector.go`: each watch on `context.WithCancel(ctx)`, the read loop moved to
  `forwardWatchUntilBroken` (returns the last revision and whether a resync is required); the watch is cancelled
  before the resync scan and the reconnect. `go test -count=1 ./controllers/ -run
  'EventProjector|WatchPrefixWithReconnect|ResyncFromScan'` → ok.
- [x] 2.7 Consumer audit (D5): grep every `StartRevision` use outside `store/` and every production `Watch` wrapper.
  Today: `tenant/team_fact_stream.go:93` (team watch) and `controllers/event_projector.go:96` (projector);
  `security.AuthorizedStore` and `chaos.PartitionedStore` return the inner channel unchanged. For each consumer
  record: it treats `EventOverflow` as its first event as a broken stream (its 1.6 test), it resyncs from a fresh
  snapshot and opens a new watch, it releases the old watch (for the team watch: confirm that ending the stream
  cancels the store watch's context). A consumer or wrapper that fails one of these and needs more than the D5-sized
  change: stop and report to the main session.
  Grep `StartRevision` outside `store/` (non-test): `tenant/team_fact_stream.go:93` and
  `controllers/event_projector.go:95`, nothing else. Production `Watch` implementations: `EtcdStore`, `MemoryStore`,
  and the wrappers `security.AuthorizedStore.Watch` (authorizes, then returns `inner.Watch`) and
  `chaos.PartitionedStore.Watch` (partition check, then the underlying channel): both pass the channel and the context
  through unchanged, so the marker reaches the consumer as the store sent it.
  - Team watch: `TeamStreamFilter.AdmitEvent` turns `EventOverflow` (also the first event) into
    `ErrTeamStreamMissedEvents`; the stream ends with the close frame and the client resyncs and opens a new stream
    (`cca watch` exits non-zero, Flow 25); `handleWatch`'s `defer cancelWatch()` cancels the store watch's context
    when `streamWatchEventsAsSSE` returns. Proven by `TestTeamWatchEndsWhenReplayOverflows` (close frame, no replay
    event, store watch context cancelled). No code change needed.
  - Event projector: resyncs from a scan and opens a new watch from the resync revision + 1; releases the old watch
    since 2.6. Proven by `TestEventProjectorResyncsWhenReplayOverflows`. Change: the D5 child context only.
- [x] 2.8 Docs: graphs (CALL_GRAPH and INSTANCE_LIFECYCLE_GRAPH for the agent and `MemoryStore.Watch`;
  CONTROLLER_DATA_FLOW_GRAPH, HA_GRAPH and EXTENSIBILITY_GRAPH for the runner and the event projector; AUTHZ_GRAPH for
  the team watch, where they describe the changed behaviour); runtime-invariant-flows Flow 34 "Agent state publish"
  line (only what changed), Flow 35 audit text (state and node no longer excepted), Flow 25 close frame (a replay that
  does not fit).
  INSTANCE_LIFECYCLE_GRAPH (publish block: state and node only when changed, no transaction when nothing differs);
  CALL_GRAPH (state and node key rows, reverse index of `publishInstanceStateUnlessStopped`, new section "Memory Store
  Transactions and Watch Replay"); CONTROLLER_DATA_FLOW_GRAPH (`dropUnchangedPuts` in the runner tree, projector
  watch per context and `forwardWatchUntilBroken`, reverse index, line numbers); HA_GRAPH and EXTENSIBILITY_GRAPH
  (runner tree and reverse index); AUTHZ_GRAPH (team watch replay overflow, context cancelled); AUDIT_GRAPH and
  OBSERVABILITY_GRAPH also describe `watchPrefixWithReconnect`, updated the same way (EXTENSIBILITY_GRAPH has no
  projector). runtime-invariant-flows: Flow 34 "Agent state publish" (only what changed, M266 D1), Flow 35 audit
  sentence (state and node included), Flow 25 close frame (a replay that does not fit, M298 D4).
- [x] 2.9 D6 (added by the user on 2026-12-10): `go get golang.org/x/net@v0.64.0`, the `go` line in `go.mod` to
  1.26.12, `go mod tidy`; record every module version that changed (`git diff go.mod`). No CCattler code change; if
  the upgrade needs one, stop and report. Then `go mod verify`, gofmt, golangci-lint (0 issues), `go build ./...`,
  `go test -count=1 ./...`, `govulncheck ./...`; record commands and results here.
  `go get golang.org/x/net@v0.64.0 && go mod edit -go=1.26.12 && go mod tidy` (GOTOOLCHAIN=auto downloaded
  go1.26.12; `go version` afterwards → go1.26.12 linux/amd64, which ran every check below). `git diff go.mod`: `go`
  1.26.11 → 1.26.12; `golang.org/x/net` v0.62.0 → v0.64.0; `golang.org/x/crypto` v0.59.0 → v0.60.0 (both
  indirect); nothing else changed. No CCattler code change.
  Checks: `go mod verify` → all modules verified; `gofmt -l` on every tracked Go file → none; `golangci-lint run
  ./...` (v2.14.0, itself built with go1.26.11) → 0 issues; `go build ./...` → ok; `go test -count=1 ./...` → exit 0,
  20 packages ok; `govulncheck ./...` (v1.8.0, Go go1.26.12, DB https://vuln.go.dev updated 2026-12-04 21:12:45 UTC)
  → "No vulnerabilities found". Note: that DB predates the 2026-12-09 alerts #29 and #30, so govulncheck does not
  prove them closed; the Trivy push run on this commit does (task 3.3b).

## 3. Checks

- [x] 3.1 gofmt, golangci-lint, `go test -count=1 ./...`, `-race` on `store`, `agent`, `controllers`, `scheduler`,
  `api`, `tenant`.
  On 6c1bd8c: `gofmt -l` on every tracked Go file → none; `golangci-lint run ./...` → 0 issues; `go vet ./...` →
  clean; `go test -count=1 ./...` → exit 0, every package with tests ok (20); `go test -count=1 -race ./store/
  ./agent/ ./controllers/ ./scheduler/ ./api/ ./tenant/` → all ok, no data race. No known flaky test failed.
- [x] 3.2 Deploy cluster by hand, `deploy-run:unchanged-state-writes`, on the cluster a push run leaves:
  `cca watch observed/instance/` for 20 s with nothing applied → no `state` or `node` key put more than once; then
  `cca watch derived/` for 20 s → no key put more than once without a visible cause. Record commands and output here.
  Main session, 2026-12-10, as bojan on m4800: scratchpad m266check/driver.sh copies remote_watch.sh to
  cca-deploy-ctrl (`vmherd`) and runs `sudo cca get instances`, then `timeout 20 cca watch observed/instance/`
  and `timeout 20 cca watch derived/` one after the other; analyze.sh counts puts per key with jq.
  - Cluster of Deploy Testbed 48533935997 (4be880c), 11:33:17-11:33:57 UTC: 16 instances running;
    `observed/instance/`: 0 puts; `derived/`: 0 puts, 6 deletes, all in one transaction at revision 6214
    (`controller_stopped` and `image` of 04f9902007, 6dedaff1e8 and cfec667754, instances no longer listed: GC).
  - Cluster of Deploy Testbed 48537796957 (ac34d66), repeated: 16 instances running; 0 puts under both prefixes.
    Before M266 the same watch counted 20 state puts per running instance in 20 s (M262 check), so about 320 here.
  - Positive control (remote_control.sh, 13:02:30-13:03:15 UTC): `cca watch observed/instance/` for 45 s, `cca
    scale whoami 3` at +5 s, then back to 2. The watch delivered the new instance 40f15c8095's facts: `state` put
    twice (`pending` at revision 27531, `running` at 27543), `node` once, `status-reason` three times with three
    different values ("waiting for volumes", "starting", "running"), every other key once, over about 35 s of
    running (before M266: state and node about once a second). whoami back at 2 instances afterwards. The watch
    API refuses `lease/` (not readable), and `observed/node/` had no puts in 15 s, so neither served as a control.
- [x] 3.3 Push E2E run on the implementation commit. Record the run ID and result.
  E2E Cluster Test 48526221925 on dbcb04b (push, 2026-12-10): success. Same push: Test 48526221982, CodeQL
  48526221907, Trivy 48526222546, Pages 48526222206, all success. Trivy's two open alerts (#29 CVE-2026-97044, #30
  CVE-2026-97047, `golang.org/x/net` v0.62.0, fixed in 0.64.0) were first raised 2026-12-09, before this change;
  this change does not touch go.mod.
- [x] 3.4 Independent review (CLAUDE.md): `code-reviewer` (Opus, effort high) on the milestone diff against this
  design and both spec deltas, with its Codex adversarial review; then the patterns review of the diff against
  `design/Anti-pattern.md` and its references. No `security-audit`: no auth, secrets, enrollment or network-facing
  change. Record each finding as fixed or rejected, with one line of reasoning; stop after each round for the user's
  go (at most two rounds).
  **Round 1 (2026-12-10, diff 6139448..a08d04f).** Main session first checked the code (D1-D5 as designed, the three
  2.4 test adjustments not loosened) and ran gofmt (clean), golangci-lint (0 issues), `go test -count=1 ./...`
  (exit 0) on a08d04f.
  - `code-reviewer` (Opus, high): **APPROVE, no admitted finding.** Base-commit check: the 8 new or tightened tests
    copied into a 6139448 worktree all fail for the intended reason and pass on a08d04f with `-race`
    (scratchpad base-tests.txt: 8 `--- FAIL`; head-tests.txt: 0). Focus points judged, none admitted: D2 dropped-put
    guard (every group keeps a changing member with its guard; the dropped key held the wanted value at the scan
    revision and any later change wakes the controller), D1 no-write `true` (only start and running paths use it;
    the start path always writes `started_at`; later writes keep their own guards), D4/D5 (no blocking send under
    `eventMutex`; projector loop unchanged apart from the per-watch cancel), the 2.4 tests (not weakened).
  - Codex adversarial review (job review-mxhc3q7y-bvsjdx): 1 finding, **rejected**: "a no-op publish skips the
    placement guard before `registerEndpointIdentityIfSupported`". Not reachable: nothing implements
    `network.EndpointIdentityRegistrar` (grep of non-test code by the main session; DATA_PLANE_GRAPH.md:43 "not yet
    implemented").
  - Patterns review (`code-reviewer`, Opus, high): **REQUEST CHANGES**, details in scratchpad
    m266-review1-patterns.md.
    - P1 (must-fix, confirmed by the main session): about 25 graph line citations made stale by this diff (new import
      and `dropUnchangedPuts` in `controllers/runner.go`, new constant in `store/memory.go`): e.g.
      CONTROLLER_DATA_FLOW_GRAPH `attemptSingleReconciliation` :479 (code :480), `scanFactsForController` :604
      (:609), `executePendingPostCommitOperations` :589 (:594), `store/memory.go:313` (:318); also
      EXTENSIBILITY_GRAPH 485-512 and HA_GRAPH 166-222. Open.
    - P2 (CLAUDE.md "same pattern 3+ places → shared helper", confirmed): "this transaction compares key K" written
      out in five agent test sites (`instance_write_audit_test.go:608`, `unchanged_state_publish_test.go:64` and
      :163, `move_gap_test.go:168` and :326-331). Open.
    - P3a (near-duplicate > 10 lines): `operationRecordingStore` (`controllers/runner_unchanged_puts_test.go:24-43`)
      has the shape of `transactionRecordingStore` (`controllers/job_marker_deletion_test.go:83-102`). Open.
    - P3b: `agent/unchanged_state_publish_test.go:29-56` repeats part of what `auditedInstanceStore` records.
      **Rejected (user decision 2026-12-10):** the audit store carries fault injection that the recording store does
      not; merging them would blur two test responsibilities without useful reuse.
    - Pre-existing (not this diff): wrong event-projector and `takeWholeGroups` line numbers in AUDIT_GRAPH (432,
      443), OBSERVABILITY_GRAPH (500), INSTANCE_LIFECYCLE_GRAPH (494). Fixed in the same rework (user decision).
  Stopped for the user's go. **User go 2026-12-10:** `lead-developer` fixes P1, P2, P3a and the pre-existing graph
  references (docs and test code only, no production change); then a short patterns-only round 2 limited to the
  rework diff (no correctness or security re-review: correctness approved and no production code changes); then
  push, 3.3 and 3.5.
  **Round 1 rework (`lead-developer`, commit a0ddcc2, test code and docs only):**
  - P1 **fixed**: every runner.go and memory.go citation the diff shifted, each checked with `grep -n` against the
    code: CONTROLLER_DATA_FLOW_GRAPH (Run :207 … executePendingPostCommitOperations :594, memory.go :318, constants
    table +1), EXTENSIBILITY_GRAPH 485-531 (also its pre-existing setupControllerWatches/forwardWatchEvents/
    runReconcileSelectLoop numbers, now :311/:324/:363), HA_GRAPH 166-222 and constants table; also the same +1
    shift in OBSERVABILITY_GRAPH (runner.go:26/:30 → 27/31) and BACKUP_GRAPH (runner.go:30 → 31). A scratchpad
    script (check_runner_refs.sh) lists no remaining mismatch in the three graphs (4 hits, all other files' lines).
  - Pre-existing references **fixed**: AUDIT_GRAPH event projector (Run :51, projectEvent :177, classify :232, enrich
    :191, resyncFromScan :157, reconnect :81, watchReconnectBackoff :45, runner.go:219 for the projector start),
    OBSERVABILITY_GRAPH (Run :51, resync :157, projectEvent :177, classify :232, enrich :191, backoff :45, runner
    metrics 71-103, runSingleController :249, RecordReconciliation in computeReconciliationChanges :537),
    INSTANCE_LIFECYCLE_GRAPH takeWholeGroups runner.go:768. Not touched (same kind, outside the list):
    EXTENSIBILITY_GRAPH 390/409/410/411 store/memory.go numbers (unchanged by this diff).
  - P2 **fixed**: `comparesKey(compares, key)` in `agent/instance_write_audit_test.go`, used by
    `isStatePublishWrite`, `publishTransactionsOf`, the placement-guard check of
    `TestAgentDoesNotRewriteUnchangedInstanceState`, `targetPublishingStore` and `moveAfterSourceStateStore`; same
    predicates, no assertion changed.
  - P3a **fixed**: one `TransactionRecordingStore` (`controllers/transaction_recording_store_test.go`, package
    controllers, exported only to the test binary as in Go's export_test pattern, because
    `job_marker_deletion_test.go` is package `controllers_test`) records each transaction's success branch and each
    direct Delete; `TestRunnerDropsUnchangedPuts` uses `SentTransactions`, `assertMarkerDeletedWithMapping` derives
    the deleted keys per transaction (`deletedKeysOf`) and uses `DirectDeletes`; same checks.
  - Evidence on a0ddcc2: gofmt clean, `go vet` clean, `golangci-lint run ./...` 0 issues; `go test -count=1 ./agent/
    ./controllers/` ok; `-race` on both ok; `go test -count=1 ./...` exit 0 (20 packages ok). The touched tests
    (`TestRunnerDropsUnchangedPuts`, `TestJobMarkerIsDeletedOnlyWithItsMapping`, `TestAgentDoesNotRewriteUnchangedInstanceState`,
    `TestSourcePublishNeverOverwritesTargetIP`, `TestSourceAgentMarksMovedInstancePending`,
    `TestStartingPublishIdentifiedByItsTransaction`) PASS in `-v` runs.
  Main session check of the rework: no non-test Go file changed (`git diff --name-only a625e83..0874bcc`); the shared
  `TransactionRecordingStore` records the same data both old stores did; gofmt clean, golangci-lint 0 issues on
  agent and controllers, `go test -count=1 ./agent/ ./controllers/` ok.
  **Round 2 (2026-12-10, patterns only, rework diff a625e83..0874bcc; the last round allowed).** `code-reviewer`
  (Opus, high): **REQUEST CHANGES**, details in scratchpad m266-review2-patterns.md. P2 and P3a confirmed correct
  (same predicates, no assertion loosened; exporting the store from a `_test.go` file judged acceptable: Go's
  export_test pattern, never compiled into production). Every citation the rework added is correct.
  - R2-1 (must-fix, P1 incomplete, confirmed by the main session): EXTENSIBILITY_GRAPH "Runner constants"
    (:547-556) still cites the pre-diff lines (header 23–56 → 24–56; rows :26 :30 :34 :38 :42 :55 → 27 31 35 39 43
    56; code: `defaultControllerResyncInterval` :31, `MaxTransactionChanges` :56). Open.
  - R2-2 (must-fix, confirmed): OBSERVABILITY_GRAPH runner metrics rows (:81-86) one line off: duration :71→72,
    total :77→78, changes :87→88, write-domain violations :92→93, rejections :97→98 (code :88, :93, :98). Open.
  - R2-3 (optional, pre-existing, confirmed for the first): OBSERVABILITY_GRAPH :97-98 `(:409)` → 420,
    `(:469)` → 480; CONTROLLER_DATA_FLOW_GRAPH :571-586 event projector tree (Run :49→51, projectEvent :175→177,
    classify :226→232, splitInstanceSubPath :215→221, enrich :189→191); HA_GRAPH :323 `event_projector.go:49` → 51.
    Open.
  Stopped for the user's go (no round 3). **User go 2026-12-10:** the main session fixes R2-1, R2-2 and R2-3 itself,
  each verified with `grep -n`; no round 3.
  **R2 fixes (main session, 2026-12-10), fixed.** EXTENSIBILITY_GRAPH runner constants (header 24–57: `const (` at
  :24, `)` at :57, so the review's "24–56" was off by one; rows 27 31 35 39 43 56); OBSERVABILITY_GRAPH metric rows
  (72 78 83 88 93 98) and call chain (`executeReconciliationCycle` :420, `attemptSingleReconciliation` :480);
  CONTROLLER_DATA_FLOW_GRAPH projector tree (Run :51, projectEvent :177, classify :232, splitInstanceSubPath :221,
  enrich :191); HA_GRAPH `event_projector.go:51`. Evidence: scratchpad check_r2_refs.sh greps each symbol in
  `controllers/runner.go` and `controllers/event_projector.go` and compares it with the cited line: 21 OK,
  0 mismatches; `grep -n "event_projector.go:49"` over design/graphs finds nothing. Review complete (3.4).
- [x] 3.3b Push runs on the D6 upgrade commit (E2E, Test, Trivy, CodeQL): record the run IDs and results, and that
  Trivy alerts #29 and #30 are closed (`gh api .../code-scanning/alerts?state=open`).
  Push of 4be880c (2026-12-10): E2E Cluster Test 48529287143, Test 48529287316, Trivy 48529287061, CodeQL
  48529286968, AWS Emulator Tests 48529287042, Pages 48529287102, all success. Code scanning afterwards: no open
  alert; #29 and #30 `state: fixed`, `fixed_at` 2026-12-10T10:51:22Z (last seen on dbcb04b).
- [x] 3.5 Closing full Deploy Testbed run (job summary says `full run`), on the D6 upgrade commit or later. Record
  the run ID.
  **Closing run: Deploy Testbed 48537796957 on ac34d66** (master HEAD; code identical to 4be880c, ac34d66 changes
  only tasks.md), dispatched 2026-12-10 11:40 UTC: success; log `RUN_KIND: full`, `WORKLOAD_INPUT:
  airflow,whoami,whoami-multiport,gate-tls`, `skipped check groups: none`, adversarial replay `Results: 44 passed,
  0 failed, 0 skipped`; checkout `ac34d6617dd8`. Earlier the same day Deploy Testbed 48533935997 on 4be880c was also
  full and passed (same defaults, no skipped groups, replay 44/0/0).
- [x] 3.6 Update the milestones.md M266 and M298 rows to the final scope (the M266 row also names the D6 upgrade),
  link this change from Phases 266 and 298,
  release with `scripts/release.sh`, archive (syncing `fact-store-writes` and `fact-store-watches`), move both phases
  to milestones-archive.md.
  Result: rows updated a819ffe (M266 names node, the runner change and D6; M298 says only the marker is delivered);
  Phases 266 and 298 link this change. Released with M303 (user decision 2026-12-10, change
  `release-several-milestones`): `scripts/release.sh M266,M298,M303 v1.111.0-beta` → bookkeeping commit d10cf59,
  annotated tag v1.111.0-beta, one changelog entry with a bullet for each milestone. Archived with both specs synced
  and both phases moved in the archive commit that follows.
