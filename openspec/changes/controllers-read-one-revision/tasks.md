# Tasks

The `lead-developer` subagent implements groups 1-4. The etcd test run (5.3), the runs, the reviews and the release
stay in the main session (CLAUDE.md, "Who does what"). Before changing code, read
`design/graphs/CONTROLLER_DATA_FLOW_GRAPH.md` §1 (the runner) and the authorized store's entries in
`design/graphs/AUDIT_GRAPH.md` (lines 494-497).

## 1. Failing tests first

- [x] 1.1 Write every test the spec names:
  - `controllers/TestReconcileNeverSeesHalfOfAnAtomicChange`:
    - a test controller watches `alpha/` and `beta/`;
    - a store double commits `alpha/item` and `beta/item` together in one transaction at each point of the
      runner's read (before the first prefix, between prefixes, after the last);
    - the controller records every fact set it is given.
    - On the base commit the "between prefixes" point must show a mixed pair.
  - `integration/TestSchedulerNeverActsOnInstanceRemovedDuringItsRead`: the real scheduler under the real runner,
    with a stopped instance and its `controller_stopped` marker. A store hook commits instance GC's one-transaction
    deletion between the scheduler's reads of `observed/instance/` and `derived/instance/` (the M262 case). Assert
    no `derived/scheduler/unplaced/{id}/` key and no placement for the instance, inside `waitFor`.
  - `store/TestScanPrefixesSeesOneRevisionUnderConcurrentWriter` (memory store) and
    `store/TestEtcdScanPrefixesSeesOneRevisionUnderConcurrentWriter` (`//go:build etcd_integration`, in
    store/etcd_test.go's style):
    - the writer sets `alpha/counter` and `beta/counter` to the same new value in one transaction, many times, and
      records each commit's revision;
    - every read must show equal counters (all old or all new, never mixed), and the counter must equal the value
      of the writer's last commit at or before the read's reported revision.
  - `store/TestScanPrefixesRefusesMoreThanTheOperationLimit` and `store/TestEtcdScanPrefixesRefusesMoreThanTheOperationLimit`
    (129 prefixes, and an empty list), `controllers/TestReconcileCommitsNothingWhenSnapshotReadFails`.
  - `store/TestEtcdScanPrefixesFailsWholeWhenResponseTooLarge` (`etcd_integration`):
    - an etcd client built with a small `MaxCallRecvMsgSize`, wrapped with `NewEtcdStoreFromClient`;
    - two prefixes, each under that size alone and over it together;
    - the read returns an error and no facts. A wrapping counter on the client's KV shows no further read was made.
  - `security/TestAuthorizedStoreScanPrefixesChecksEveryPrefix` (both reads, and the audit entries).
  - `cmd/cca/TestEveryServerControllerWatchFitsOneSnapshotRead`: walks `coreControllers()` plus the optional
    controllers command_server.go adds (route TLS at :454, the cloud controllers at :462).

  Run them on the base commit and record each one here with its failing assertion. Tests that call the new store
  method don't compile there; record that. `TestReconcileCommitsNothingWhenSnapshotReadFails` may pass on the base
  commit, since it guards today's behaviour: record it as a guard, with the reason. Never weaken a test recorded
  failing.

  **Done (lead-developer, 2026-12-09).** Files: controllers/snapshot_read_test.go, integration/snapshot_read_test.go,
  store/snapshot_read_test.go, store/etcd_snapshot_read_test.go (`etcd_integration`), security/snapshot_read_test.go,
  cmd/cca/snapshot_read_limit_test.go. Extra: `store/TestScanPrefixesReturnsPrefixesInOrder` (D2 order and overlap).
  Each interleaving double counts its injected commit and the test asserts it happened inside the read call. Base
  commit c75d263 results:
  - Doesn't compile on c75d263 (`go vet`): store (`undefined: MaxPrefixesPerSnapshotRead`; so all store tests, both
    tags), security (`authorizedStore.ScanPrefixesAtOneRevision undefined`), cmd/cca
    (`undefined: store.MaxPrefixesPerSnapshotRead`), controllers and integration (the doubles' new-read overrides
    call `StateStore.ScanPrefixesAtOneRevision`).
  - Behaviour on c75d263, with only the doubles' `ScanPrefixesAtOneRevision` overrides stripped (the base runner
    never calls them; the per-prefix injection and every assertion unchanged; script
    /tmp/claude-1000/s/117735332628/scratchpad/m265-base-run.sh, a worktree of c75d263):
    - `TestReconcileNeverSeesHalfOfAnAtomicChange/between_prefixes` **FAIL**: `reconcile 0 saw half of an atomic
      change: alpha/item=1 beta/item=2`; the before/after points pass (as expected: the read sees all-new/all-old).
    - `TestSchedulerNeverActsOnInstanceRemovedDuringItsRead` **FAIL**: `scheduler acted on instance web-stopped-1
      removed during its read: wrote [derived/scheduler/unplaced/web-stopped-1/reason
      derived/scheduler/unplaced/web-stopped-1/requirements]` (the M262 case reproduced).
    - `TestReconcileCommitsNothingWhenSnapshotReadFails` **passes (guard)**: today a failed per-prefix scan already
      aborts the attempt before Reconcile; the test keeps that true for the one read.

## 2. The store read (design D2, D3)

- [x] 2.1 Add `ScanPrefixesAtOneRevision(ctx, prefixes []string) (*ScanResult, error)` to `store.StateStore`, and
  `MaxPrefixesPerSnapshotRead = TransactionOperationLimit` with a doc comment.
  - `MemoryStore`: all prefixes and the revision under one read lock; copies made outside it.
  - `EtcdStore`: one read-only `Txn` with an `OpGet(prefix, WithPrefix, WithSort(key, ascend))` per prefix. The
    revision is the top-level `TxnResponse.Header.Revision`, not a range response's header. No write limiter.
  - Both refuse more than the limit before reading, with an error that names the count and the limit.
  - Any error returns no facts, never a partial result (design D2 "All or nothing"). There is no per-prefix
    fall-back anywhere (D6).
  - An empty list returns no facts.

  Verify: the store tests from 1.1 pass (`go test ./store -run 'ScanPrefixes' -count=1`).

  **Done.** store/store.go (method, constant, `checkSnapshotPrefixCount` shared by both stores), store/memory.go,
  store/etcd.go (`factsFromGetResponse` now shared by `Scan`, `ScanWithRevision` and the new read; revision =
  `transactionResponse.Header.Revision`; a range count mismatch or a non-range response also fails whole).
  `go test ./store -run ScanPrefixes -count=1`: ok (3 memory tests pass). Mutation check: releasing the read lock
  between prefixes makes `TestScanPrefixesSeesOneRevisionUnderConcurrentWriter` fail (`read 0 at revision 101 saw a
  mixed state: alpha=0 beta=2`); reverted. etcd variants compile (`go vet -tags etcd_integration ./store` clean);
  run in 5.3.
- [x] 2.2 The measurement test from design D6: `integration/TestSchedulerSnapshotReadSizeAtScale`, with
  `//go:build etcd_integration`.
  - Converge a simulated cluster on the memory store with 10 nodes and 100 instances.
  - Copy the facts under `scheduler.Watch()` into etcd 100 times, with node and instance IDs rewritten: 100 nodes
    and 10,000 instances.
  - Run one `ScanPrefixesAtOneRevision` over `scheduler.Watch()`. Log three numbers:
    - the transaction response's protobuf size (the same transaction issued on the test's client);
    - the read time;
    - the largest single-prefix `Get` response, for comparison.
  - Fail when the response is over a tenth of `math.MaxInt32`, the smaller of the client and server limits.

  Verify: it compiles with the tag (`go vet -tags etcd_integration ./integration`). The main session runs it in 5.3.

  **Done.** integration/snapshot_read_size_test.go. Convergence uses the core controllers (`helperStartControllers`)
  and 10 simulated agents, 10 services x 10 instances. The protobuf size is computed exactly from `proto.Size` of
  the header and each `ResponseOp` plus the field envelopes (etcd 3.7's `clientv3.TxnResponse` is a defined type
  with no proto methods; importing `etcdserverpb` would make an indirect module direct). The largest single-prefix
  response is the largest `RangeResponse` of the same transaction, the message a `Get` of that prefix returns.
  `go vet -tags etcd_integration ./store ./integration`: clean. The convergence half was run once without etcd
  (temporary test, deleted): 1,200 facts under the scheduler's prefixes per copy in 17.5 s.

## 3. Wrappers, test doubles, runner (design D4, D5)

- [x] 3.1 `security.AuthorizedStore.ScanPrefixesAtOneRevision` authorizes and audits each prefix as
  `ScanWithRevision` does, and refuses the whole read on the first denied prefix. `chaos.PartitionedStore` checks
  the partition, then delegates. Give the field-by-field test doubles the method: `agent/agent_test.go`
  `watchClosingStore`, `integration/ha_resilience_test.go` `slowStore` (with the same delay as its other reads).
  Verify: `go build ./... && go vet ./...` clean; `security/TestAuthorizedStoreScanPrefixesChecksEveryPrefix` passes.

  **Done.** Allowed reads audit one `scan` entry per prefix before the read; a denied prefix audits only the denial
  (nothing was read). `go build ./... && go vet ./...`: clean (no other `StateStore` implementation needed the
  method). `go test ./security -run TestAuthorizedStoreScanPrefixesChecksEveryPrefix -count=1`: ok.
- [x] 3.2 `scanFactsForController` makes one `ScanPrefixesAtOneRevision(ctx, controller.Watch())` call; nothing else
  in the runner changes. Verify: the controllers, integration and cmd/cca tests from 1.1 pass, and
  `go test ./controllers ./scheduler ./integration -count=1` passes.

  **Done.** The 1.1 tests pass: `TestReconcileNeverSeesHalfOfAnAtomicChange` (all 3 points),
  `TestReconcileCommitsNothingWhenSnapshotReadFails`, `TestSchedulerNeverActsOnInstanceRemovedDuringItsRead`,
  `TestEveryServerControllerWatchFitsOneSnapshotRead`. `go test ./controllers ./scheduler ./integration ./store
  ./security ./agent ./cmd/cca -count=1`: all ok.

## 4. Docs and graphs

- [x] 4.1 CONTROLLER_DATA_FLOW_GRAPH §1: `scanFactsForController` → one `ScanPrefixesAtOneRevision` call, with the
  moved line numbers. In AUDIT_GRAPH (lines 494-497), add `ScanPrefixesAtOneRevision` to the authorized store
  methods that call `logAllowed`, `logDenied` and `PrincipalFromContext`. Verify: every name and line number in the
  changed graph lines matches the code (grep).

  **Done.** §1 now shows the one read (etcd.go:258, memory.go:313) and every runner line number in §1 matches
  runner.go (grep of each `func`; the stale :300/:313/:352/:620/:658/:695/:731/:747/:785 were corrected too).
  AUDIT_GRAPH: rows 494, 495, 497 plus a call tree for `AuthorizedStore.ScanPrefixesAtOneRevision` (:164). The
  interface listings the new method shifts were updated too: EXTENSIBILITY_GRAPH "State Store Interface" (method
  and type lines re-grepped) and BACKUP_GRAPH's `StateStore` list.
- [x] 4.2 design/plans/reconciliation-consistency-contract.md: C1 "Today" becomes **Yes (M265)**, and its mechanism
  becomes the one read-only transaction (D1). milestones.md Phase 180: tick "Multi-prefix controller scans read at
  one pinned revision" with M265 and the commit. Verify: grep both lines.

  **Done.** Contract line 48: mechanism = one read-only transaction (D1), Today **Yes (M265)**. milestones.md:1055
  ticked with M265 and the runner commit 36725fe.
- [x] 4.3 design/runtime-invariant-flows.md: add **Flow 38: A reconcile reads one snapshot (M265)** as in design.md
  "Flow": the chain, what must hold, and the links to C2-C8 as not yet guaranteed. Verify: the flow names only
  functions that exist (grep).

  **Done.** Flow 38 appended. Every function and constant it names was grepped in controllers/ and store/
  (`executeReconciliationCycle`, `attemptSingleReconciliation`, `scanFactsForController`,
  `ScanPrefixesAtOneRevision`, `SortFacts`, `computeReconciliationChanges`, `enforceWriteDomain`,
  `validateAndCapChanges`, `buildReconciliationTransaction`, `MaxPrefixesPerSnapshotRead`,
  `TransactionOperationLimit`). C2-C8 are linked to their owners in the contract (M269, M180, M266/M298, M270).

## 5. Verification

- [x] 5.1 `gofmt -l .` is empty. `golangci-lint run ./...` and `golangci-lint run --build-tags cloudprovider ./...`
  report 0 issues. Record the output.

  **Done (611fd9b).** `gofmt -l .`: empty. `golangci-lint run ./...`: 0 issues. `golangci-lint run --build-tags
  cloudprovider ./...`: 0 issues. Also `golangci-lint run --build-tags etcd_integration ./store ./integration`: 0
  issues, and `go vet -tags etcd_integration ./store ./integration`: clean.
- [x] 5.2 `go test ./... -count=1` passes, and `go test -race -count=1 ./store ./controllers ./integration ./security`
  passes. Record the results. A known flaky test (M293, M297) is recorded, not rerun.

  **Done (611fd9b).** `go test ./... -count=1`: exit 0, every package ok, no flaky failure. `go test -race -count=1
  ./store ./controllers ./integration ./security`: exit 0 (store 4.7 s, controllers 14.4 s, integration 20.1 s,
  security 6.6 s). Each command ran once.
- [x] 5.3 (main session) Run the etcd tests against a local etcd:
  - an etcd binary in the scratchpad, its SHA-256 checked against the release, and `ETCD_ENDPOINT` set;
  - `go test -tags etcd_integration -run 'ScanPrefixes' -count=1 ./store`;
  - `go test -tags etcd_integration -run TestSchedulerSnapshotReadSizeAtScale -count=1 -v ./integration`.

  Record the etcd version, the output, and the three measured numbers in design.md D6. A response over the
  acceptance bound stops the work and goes to the user (D6); it is never worked around.

  **Done (main session, 2026-12-09, on 1588c3c).**
  - etcd 3.5.16, the version Debian 13's `etcd-server` package ships. The release tarball's SHA-256 matched the
    release's SHA256SUMS (`sha256sum -c`: OK). It ran on 127.0.0.1:23790.
  - `-run 'ScanPrefixes' ./store`: all 6 pass (3 etcd, 3 memory). The whole etcd store suite, which covers the
    refactored `Scan` and `ScanWithRevision`, also passes: `go test -tags etcd_integration -count=1 ./store`, ok.
  - The measurement passes at 1,000 nodes and 10,000 instances: 118,020 facts, a 14,336,436-byte response, a 315 ms
    read, and a largest single-prefix response of 11,209,209 bytes. The bound is 214,748,364 bytes.
  - One extra run with service names rewritten as well (a temporary local edit, reverted): 1,000 services, 120,000
    facts, 14,600,582 bytes, 300 ms, largest prefix 11,259,409 bytes.
  - Numbers and the scale correction are in design.md D6. Output:
    /tmp/claude-1000/s/117735332628/scratchpad/m265-5.3-store.txt,
    /tmp/claude-1000/s/117735332628/scratchpad/m265-5.3-measure.txt and
    /tmp/claude-1000/s/117735332628/scratchpad/m265-5.3-measure-with-services.txt.
  - Checked by the main session on 1588c3c: `go build ./...`, and the five non-etcd spec tests (controllers ×2,
    integration, security, cmd/cca) pass. The integration test's `waitFor` completes only after a scheduler read
    that follows the injected deletion, so it can't pass without the scheduler reconciling.
- [x] 5.4 The push E2E run after the change passes. Record the run ID.

  **Done:** E2E Cluster Test 48386386816 on 412fff0 (the pushed implementation, round 1 rework included): success,
  attempt 1. The other push runs on 412fff0 also succeeded: Test 48386386810, Security Tests 48386386862,
  Authentication Tests 48386387156, CodeQL 48386386851, Trivy 48386387291, Pages 48386386695.
- [x] 5.5 Independent review round 1:
  - `code-reviewer` with its Codex adversarial review;
  - `security-audit` (the authorized store gets a new read path);
  - the patterns review of the diff against design/Anti-pattern.md.

  The reviewers run the 1.1 tests on the base commit. Each finding is checked in the code and recorded here as
  fixed or rejected, with one line of reasoning. Stop for the user's go after the round (at most 2 rounds).

  **Round 1 (2026-12-09, on c75d263..e51de9c):**
  - **code-reviewer: APPROVE, no admitted finding. Its Codex review (job review-mxgeoi2y-vrse1n): approve, no
    findings.**
    - In its own worktree of c75d263 it confirmed the 1.1 base results: both interleaving tests fail there with the
      recorded assertions, the read-failure guard passes, and the rest don't compile.
    - On HEAD, all the new tests pass with `-race`, and the etcd tests pass on 3.5.16.
  - **security-audit: no admitted finding.**
    - The only production caller is the runner, and it gets the guarded raw store. The authorized store's method
      exists only because the interface requires it (main session confirmed with grep).
    - Low, suppressed: a refused read audits only its first denied prefix.
  - **Patterns review: 4 findings, all checked in the code and accepted, to be fixed by the lead-developer after the
    user's go:**
    - P1, cmd/cca/snapshot_read_limit_test.go:18-34: the controller list is copied by hand and misses
      `AuthController`, which the server runs in its own runner (command_server.go:1017). The test doesn't meet its
      spec scenario ("every controller the server runs"). Fix: one production function returns the server's
      controllers (the leader-elected set and the API authorization sync); the server and the test both use it.
      `ClusterAutoscaleController` runs only in `cca run`/`cca apply`, outside that scenario: not added.
    - P2, integration/snapshot_read_size_test.go:169-176: the test rebuilds the production transaction by hand, so
      a change to the range options would measure a request production no longer sends. Fix: capture the response
      of the real `ScanPrefixesAtOneRevision` call through a KV wrapper. Also rewrite service names, so each copy is
      a whole cluster (main-session note from 5.3), and fix the "100 nodes" comments at :29 and :193. The main
      session then re-runs 5.3's measurement.
    - P3, store/snapshot_read_test.go:184-207 and store/etcd_snapshot_read_test.go:115-138: about 20 duplicated
      lines (the over-limit and empty-list checks). Fix: one shared helper in the untagged file.
    - P4, store/etcd.go:253-257: a doc comment of 5 lines, over the 4-line rule. Fix: shorten it.
  - **Round 1 rework (lead-developer, 2026-12-09, user's go):**
    - P1 **fixed** (7232871): new `serverControllers(runner, dependencies)` (cmd/cca/server_controllers.go) builds
      both the leader-elected set and the API authorization sync's `AuthController`. Both server runners use it,
      and the test walks both runners with route TLS and a simulator cloud provider enabled. It also asserts that
      the scheduler, `AuthController`, route TLS and cloud routes are present. HA, AUTHZ and EXTENSIBILITY graphs
      updated.
    - P2 **fixed** (c920654): a `responseCapturingKV` and `responseCapturingTxn` wrapper on the test's client records
      the `TxnResponse` of the real `EtcdStore.ScanPrefixesAtOneRevision`. The test asserts exactly one transaction
      and measures that response. `clusterCopyReplacer` also renames `desired/service/` names (1,000 services), and
      the comments now say 1,000 nodes. Checked without etcd: a renamed copy shows `.../service = svc-06-c007`. The
      etcd re-run is the main session's.
    - P3 **fixed** (8410bef): `assertOverLimitSnapshotReadRefused` and `assertEmptySnapshotReadReturnsNoFacts` in
      store/snapshot_read_test.go keep every assertion. The etcd test keeps its zero-etcd-calls check between the
      two helper calls.
    - P4 **fixed** (8410bef): the comment is 4 lines and keeps the header revision, all or nothing, and no per-prefix
      fall-back.
    - Checks on 7232871 (each run once):
      - `gofmt -l .` is empty.
      - `golangci-lint` reports 0 issues for `./...`, for `--build-tags cloudprovider ./...`, and for
        `--build-tags etcd_integration ./store ./integration`.
      - `go vet -tags etcd_integration ./store ./integration` is clean.
      - `go test ./... -count=1` passes (exit 0).
      - `go test -race -count=1 ./store ./controllers ./integration ./security ./cmd/cca` passes for store,
        controllers, security and cmd/cca. Integration FAILED in `TestControlPlaneRestart_NoDataLoss`
        (`running instances during outage: got 6, want 9`, ha_resilience_test.go:236). That is the known flaky test
        recorded in milestones.md:1066 (same message, rebalancing during the test, fixed 200 ms sleep). It is
        recorded here and not rerun. The diff touches only `slowStore`'s new method there.
    - **Main session's check of the rework (on 58f3c22):**
      - P1: in `serverControllers`, controller order and the nil checks are unchanged. `buildRouteTLSController`
        returns a pointer and `createCloudProvider` an interface, the same as the old checks.
      - etcd 3.5.16: the whole etcd store suite passes, and so do the 6 `ScanPrefixes` tests.
      - The measurement was re-run on the captured real response: 1,000 nodes, 1,000 services and 10,000 instances,
        120,000 facts, a 14,600,482 B response, a 389 ms read, and a largest single prefix of 11,259,309 B.
        Accepted (design D6). Output: /tmp/claude-1000/s/117735332628/scratchpad/m265-5.3-measure-r1.txt.
      - `TestEveryServerControllerWatchFitsOneSnapshotRead` passes.
  - **Checked and not admitted (HA, so it goes to M180):** code-reviewer's suspicion is confirmed in clientv3
    v3.7.2 retry.go: `Get` uses the repeatable retry policy, retried on `Unavailable`; `Txn` uses the
    non-repeatable one.
    - With multi-member etcd, a leader change during the snapshot read fails that reconcile attempt instead of being
      retried by the client. The runner retries after its back-off, and nothing commits.
    - Single-member etcd (E2E, deploy cluster) is unaffected; the reviewer's etcd restart test survived both read
      kinds.

  **Round 2 (2026-12-09, user's "run codex reviewer"; on the rework 4fb68b7..58f3c22; the last allowed round):**
  - **code-reviewer: APPROVE, no admitted finding. Its Codex review (job review-mxgiy051-yxiq80): approve, no
    material findings.**
  - P1: `serverControllers` gives `cca server` the same controllers in the same order with the same dependencies
    as 4fb68b7: with and without `--vip-cidr`, route TLS on and off, with and without a cloud provider (nil
    included), and the auth sync on every API replica.
    - The only moved side effect is `createCloudProvider` now running before the gate-certificate issuer is
      resolved. That changes only the order of startup log lines; with a bad `--gate-ca` the process exits anyway.
      Not admitted.
  - P2: the measurement reads through the real call and asserts exactly one transaction. P3: no assertion lost.
    P4: comment only.
  - The graph lines the rework changed match the code. `go build ./...`, `go test ./cmd/cca ./store`, the limit test
    and `go vet -tags etcd_integration` all pass on HEAD.
  - Review complete: 2 rounds, nothing open.
- [x] 5.6 A full Deploy Testbed run on the final commit: the job summary says `full run`. Record the run ID.

  **Done:** Deploy Testbed 48387688181 on 8271062 (the final code; later commits only record results), attempt 1,
  success (19:35-19:48 UTC, VMs reused).
  - The job summary says `RUN_KIND: full`.
  - Workloads `airflow,whoami,whoami-multiport,gate-tls` (the default), dataplane `ebpf`, `SKIP_CHECKS` empty.
  - `DEPLOY_OUTCOME: success`, `REPLAY_OUTCOME: success`; replay "Results: 44 passed, 0 failed, 0 skipped".
  - The only SKIPs are the two standing M281 deferrals (caddy-sync/Caddy on the testbed host, and the external
    route path).
  - Log: /tmp/claude-1000/s/117735332628/scratchpad/m265-deploy-48387688181.log.

## Workflow follow-up

- Release with `scripts/release.sh M265 <next minor>`; the user pushes with `--tags`.
- Archive the change (it syncs the new `reconciliation-consistency` spec) and run `openspec validate --specs --strict`.
- Move Phase 265 and its row to milestones-archive.md.
