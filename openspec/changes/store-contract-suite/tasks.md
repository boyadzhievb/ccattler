# Tasks

Milestone M304. Design: [design.md](design.md). Spec deltas:
[specs/fact-store-contract/spec.md](specs/fact-store-contract/spec.md),
[specs/fact-store-writes/spec.md](specs/fact-store-writes/spec.md).

These tasks follow the user's decisions of 2026-12-10 (design.md, "Decisions with the user"):
- D3: the tagged harness package, approved with conditions.
- D7: the memory store reports that it has no leases, and the keyring reporter handles that. No memory lease
  implementation, and no M310.

## 1. Tests first (record each result on the base commit before section 2)

- [x] 1.1 Read the etcd version on the deploy cluster's control-plane VM (`etcd --version`, as bojan through
  vmherd), then take that release's `linux-amd64` tarball and its SHA-256 from etcd's GitHub release. Unpack it into
  the scratchpad and use it as `ETCD_BIN` for every tagged run below. Record the version, URL and hash here.
  Result (2026-12-10, main session):
  - `cca-deploy-ctrl`: Ubuntu 26.04.1 LTS, package `etcd-server` `3.5.16-10`, `etcd Version: 3.5.16`, x86_64.
  - Pin: v3.5.16, `https://github.com/etcd-io/etcd/releases/download/v3.5.16/etcd-v3.5.16-linux-amd64.tar.gz`,
    SHA-256 `b414b27a5ad05f7cb01395c447c85d3227e3fb1c176e51757a283b817f645ccc`. It matches the release's
    `SHA256SUMS` (`sha256sum -c`: OK).
  - Unpacked `etcd` reports 3.5.16 (Git SHA f20bbad). It serves as the local `ETCD_BIN` for this change's tagged
    runs.
- [x] 1.2 `store/etcdtest` (D3; every file `//go:build etcd_integration`):
  - Write `TestEtcdHarnessRefusesMissingBinary` and `TestEtcdHarnessStartsAndStops` first, and record them failing
    on the base commit (the package does not exist).
  - Then the harness: `Start`, the TLS and name options, `resolveEtcdBinary`, readiness wait and cleanup.
  - Verify: both tests pass with `-tags etcd_integration`, and `go build ./...` without the tag does not compile the
    package (`go list -tags '' ./store/etcdtest` reports no Go files).
  Result (2026-12-10, lead-developer):
  - Base fe20385 plus only `store/etcdtest/etcdtest_test.go`: `go test -count=1 -tags etcd_integration
    ./store/etcdtest/` → `[build failed]`, `undefined: Start`, `undefined: resolveEtcdBinary`, `undefined: Server`,
    `undefined: WithName`.
  - Harness `store/etcdtest/etcdtest.go`: `Start(tb, ...Option)`, `WithName`, `WithTLS(TLSFiles, *tls.Config)`,
    `resolveEtcdBinary(lookupEnvironment, lookPath)`, readiness poll (30 s, stops early when the process exits), one
    retry with new ports, stderr in the failure message; cleanup closes the client, kills etcd and waits for exit.
  - With `ETCD_BIN` (3.5.16): `go test -count=1 -race -tags etcd_integration ./store/etcdtest/` → `ok` (2.0 s); the
    start test serves in 1.03 s. Without `ETCD_BIN` and no etcd on PATH, `TestEtcdHarnessStartsAndStops` fails with
    `set ETCD_BIN or put etcd on PATH` (no skip).
  - `go list -tags '' ./store/etcdtest` → `build constraints exclude all Go files`; `go build ./...` OK.
    `golangci-lint run --build-tags etcd_integration ./store/...` → 0 issues.
- [x] 1.3 `store/contract_test.go` (untagged) with the memory harness, and `store/contract_etcd_test.go` (tagged)
  with the etcd harness: `contractT`, the case table, and every case the `fact-store-contract` spec names. Run them
  on the base commit and record the result per case and backend:
  - memory: `go test -count=1 ./store/ -run TestStoreContract`
  - etcd: the same with `-tags etcd_integration` and `ETCD_BIN`

  A case can fail for one of two reasons. Either it needs D1, which does not exist yet: record "does not compile",
  name the symbol, and stub nothing. Or the backend does not meet the contract: record the case, the backend and the
  observed behaviour.
  Result (2026-12-10, lead-developer; base fe20385 plus the test files only, no product code):
  - Files: `store/contract_test.go` (framework, memory harness, read/write/transaction cases),
    `store/contract_watch_test.go` and `store/contract_lease_test.go` (untagged, watch/compaction and lease/close
    cases), `store/contract_etcd_test.go` (tagged etcd harness). 30 cases; no case needs D1, so all compile.
  - memory: `go test -count=1 ./store/ -run TestStoreContract` → 27 cases, 22 pass, 5 fail.
  - etcd: `ETCD_BIN=… go test -count=1 -race -tags etcd_integration ./store/ -run TestStoreContract -v` → 29
    cases, 27 pass, 2 fail. Wall time 47 s and 46 s (etcd 42 s: about 1 s etcd start per case).
  - Failing, expected: `OverflowMarkerReachesIdleWatcher` on memory and etcd (M305); memory
    `LeaseSupportMatchesDeclaration` and `NoLeaseSupportIsReported` (grant returns 1 or 2 and moves the revision;
    D7 point 1); memory `UngrantedLeaseIsRefused` (RenewLease returns TTL 900, PutWithLease writes the key).
  - Failing, new:
    - memory `WatchOrdersConcurrentWriters`, intermittent (4/50 runs, 16/50 with `-race`): events out of revision
      order (`event 29 at revision 14 after one at 32`). `Put`, `Delete` and `Transaction` release `dataMutex`
      before `broadcastEvent` (`store/memory.go:216/218`, `:281/:283`, `:489/:492`). etcd passes it 8/8.
    - etcd `TransactionOperationLimit`: 129 puts return `etcdserver: too many operations in txn request`, not
      `ErrTransactionTooLarge` (`EtcdStore.Transaction`, `store/etcd.go:410`, has no pre-check); nothing written,
      128 succeed. Probe (not a case): etcd limits each list separately, memory the total.
  - Stability: tagged run three times, same result; etcd concurrency, watch and lease cases `-count=8 -race` all
    pass. Per-case table: scratchpad `m304-contract-results.md` (reported in 1.7).
- [x] 1.4 The known-gap runner and recorder (D6) and `TestStoreContractKnownGapsAreStrict`, sub-cases `open gap
  passes`, `closed gap fails` and `malformed entry fails`. Record them failing on the base commit.
  Result (2026-12-10, lead-developer):
  - `store/contract_gaps_strict_test.go` first: `go test -count=1 ./store/ -run TestStoreContractKnownGapsAreStrict`
    → `[build failed]`, `undefined: storeContractKnownGap`, `undefined: checkKnownGapStillOpen`,
    `undefined: validateKnownGaps`.
  - Then `store/contract_gaps_test.go`: `storeContractKnownGap`, `storeContractKnownGaps` (empty; entries are task
    2.4), `knownGapsByKey` (struct key), `validateKnownGaps`, `knownGapRecorder` (a `contractT`; `Fatalf` ends the
    case goroutine through `runtime.Goexit`) and `checkKnownGapStillOpen`; `TestStoreContract` validates the entries
    and runs a listed case through the recorder.
  - `go test -count=1 -race ./store/ -run TestStoreContractKnownGapsAreStrict -v` → all three sub-cases pass; the
    open gap logs `known gap (M999): synthetic; observed: …`. `TestStoreContract` on memory unchanged (4 failures,
    the intermittent ordering case aside). Lint 0 issues with and without the tag.
  - Note for 2.2/2.4: `TestStoreContract` validates gap backends against the harness names. An `etcd` entry would be
    "unknown" in an untagged run, so at 2.4 the caller must pass the names from `store.Backends()` (D1).
- [x] 1.5 `TestStoreContractCoversEveryBackend`, sub-cases `backend without harness` and `harness without backend`
  (tagged). Record it on the base commit, where it does not compile because `store.Backends` is missing.
  Result (2026-12-10, lead-developer): `store/contract_coverage_test.go` (tagged) with
  `checkContractHarnessCoverage(backendNames, harnessNames)` and the test. `ETCD_BIN=… go test -count=1 -tags
  etcd_integration ./store/ -run TestStoreContractCoversEveryBackend` → `[build failed]`, `contract_coverage_test.go:39:26:
  undefined: Backends`. From this commit until 2.2 the tagged `store` test build does not compile (as planned); the
  untagged build, `go vet ./store/` and `golangci-lint run` are unaffected (0 issues).
- [x] 1.6 `TestDaemonsRefuseUnknownStoreBackend`: `cca server --store sqlite` and `cca agent --store sqlite` exit 1,
  with a message naming `sqlite` and listing `memory, etcd`. Record it failing on the base commit; the base message
  does not list the accepted backends.
  Result (2026-12-10, lead-developer): test in `cmd/cca/daemon_flags_test.go` (runs the built binary through
  `runCCABinaryFromPackageMain`). `go test -count=1 ./cmd/cca/ -run TestDaemonsRefuseUnknownStoreBackend -v` → FAIL
  for both daemons: exit 1, stderr `error: unknown store backend "sqlite" (must be "memory" or "etcd")`. The base
  already exits 1 and names both backends, as two hand-written literals; it fails on the `memory, etcd` list that
  `ParseBackend` builds from `Backends()` (D1).
- [x] 1.7 **Stop point (D8):** report the per-case results from 1.3 on both backends to the user.
  - Classify each failure as a test bug or a product mismatch.
  - Expected:
    - `OverflowMarkerReachesIdleWatcher` fails on both backends (M305).
    - `NoLeaseSupportIsReported` and `LeaseSupportMatchesDeclaration` fail on `memory`: they are D7 point 1, decided.
    - `UngrantedLeaseIsRefused` fails on `memory`: the user decides (D7, "Added by me").
  - Any other mismatch: record the case, backend and evidence here.
  - Wait for the user's decision on every undecided mismatch before section 2.
  Report (2026-12-10, lead-developer; evidence in 1.3, full table in scratchpad `m304-contract-results.md`). Every
  failure is a product mismatch; no test bug found. Each new one passes on the other backend.
  - Expected, as listed above: idle overflow marker on both (M305, `store/watch_delivery.go:29` sends the owed marker
    only with a later event); memory `LeaseSupportMatchesDeclaration` and `NoLeaseSupportIsReported`
    (`store/memory.go:577`); memory `UngrantedLeaseIsRefused` (`store/memory.go:583`, `:588`), undecided.
  - New, undecided:
    1. memory `WatchOrdersConcurrentWriters` (intermittent, 8% plain, 32% with `-race`): a watch receives
       concurrent writers' events out of revision order. Expected strictly ascending revisions; observed e.g.
       `event 29 at revision 14 after one at 32`. Cause: the revision is taken and applied under `dataMutex`, which is
       released before `broadcastEvent` takes `eventMutex` (`store/memory.go:216/218` Put, `:281/:283` Delete,
       `:489/:492` Transaction). The history ring is appended in the same order.
    2. etcd `TransactionOperationLimit`: over the limit, `EtcdStore.Transaction` (`store/etcd.go:410`) returns
       etcd's `etcdserver: too many operations in txn request`, not `ErrTransactionTooLarge`; nothing is written,
       and 128 operations succeed. The two stores also count differently (probe, not a case): etcd limits compares,
       success and failure operations to 128 each, while memory limits their total (`store/memory.go:465`).
  - Waiting for the user's decision on `UngrantedLeaseIsRefused` and on new mismatches 1 and 2 before section 2.

  Main session verification (2026-12-10):
  - Both causes confirmed in the code.
  - Mismatch 1 reproduced: `go test -race -count=30 ./store/ -run
    'TestStoreContract/memory/WatchOrdersConcurrentWriters$'` failed 7 of 30 (`event 351 at revision 339 after one
    at 352`).
  - Mismatch 2: no production code checks `ErrTransactionTooLarge`. Every caller caps itself at 128 operations in
    total (`controllers/runner.go:667`, `types/instance_keys.go:77`, `controllers/resource_migration.go:198`).
  - Mismatch 1 fails only intermittently, so it cannot be a strict known gap.

  **User decision 2026-12-10 ("In m304"): all three are fixed in M304**, as tasks 2.3 (ungranted lease IDs), 2.10
  (memory event order) and 2.11 (etcd operation limit). No known-gap entry and no milestone for them.
- [x] 1.8 The keyring reporter tests (spec `secret-keyring`).
  - `TestKeyringReplicaReportWithoutLeaseSupport` (memory store, recording wrapper, three ticks). Record it failing
    on the base commit: the base grants a synthetic lease and renews it on the second tick.
  - `TestKeyringReplicaReportIsLeasedOnEtcd` (tagged, harness). Record its result on the base commit; it is expected
    to pass as a regression guard.
  Result (2026-12-10, lead-developer): `security/keyring_replica_lease_test.go` (recording wrapper
  `leaseRecordingStore`, three calls of `publishKeyringReplicaReport` as three ticks) and
  `security/keyring_replica_lease_etcd_test.go` (tagged, `etcdtest.Start`). Run on product code identical to fe20385
  (`git diff fe20385 -- . ':!*_test.go' ':!openspec' ':!store/etcdtest'` shows only milestones.md):
  - `go test -count=1 ./security/ -run TestKeyringReplicaReportWithoutLeaseSupport` → FAIL: `RenewLease called with
    [2 2], want never`; `PutWithLease named lease 2, which the store did not grant` (three times).
  - `ETCD_BIN=… go test -count=1 -tags etcd_integration ./security/ -run TestKeyringReplicaReportIsLeasedOnEtcd` →
    PASS (1.02 s): one grant, the second tick renews it, etcd's `TimeToLive` knows the lease.

## 2. Implementation

- [x] 2.1 The test mapping (D5): list every test in `store/conformance_test.go`, `store/memory_test.go`,
  `store/etcd_test.go` and `store/memory_unchanged_put_test.go` as either moved (to which contract case) or staying
  (and why). Record the table here; the reviewer checks it in 3.4.
  Result (2026-12-10, lead-developer). Rule: a test moves only when contract cases check everything it checked; the
  assertions marked "+" are added to the case in 2.5 so that holds. Absolute revision numbers (a fresh memory store
  starts at 0) are memory-specific, so the tests that assert them stay.

  | Test | Verdict | Contract case (or reason it stays) |
  |---|---|---|
  | conformance `TestWatchFromRevisionCapturesGap` | moved | `WatchFromRevisionReplaysTheGap` (+ a write outside the prefix in the gap) |
  | conformance `TestWatchFromRevisionZeroSkipsReplay` | stays | StartRevision 0 means no replay: not a spec scenario |
  | conformance `TestWatchFromRevisionExactKey` | moved | `WatchFromRevisionReplaysTheGap` (+ an exact-key watch from the same revision) |
  | conformance `TestWatchFromCompactedRevisionEmitsEvent` | moved | `WatchFromCompactedRevisionIsCompacted` |
  | conformance `TestWatchOverflowThenResyncConverges` | moved | `OverflowMarkerPrecedesLaterChanges` (marker), `ResyncAfterCompactionConverges` (consumer rescans on overflow or compaction and converges) |
  | conformance `TestWatchFromRevisionMonotonicallyIncreasing` | moved | `WatchFromRevisionReplaysTheGap` (events in order) |
  | conformance `TestWatchFromRevisionIncludesDeletes` | moved | `WatchFromRevisionReplaysTheGap` (replayed delete) |
  | conformance `TestEventHistoryBufferWraparound` | stays | memory history ring internals |
  | conformance `TestEventHistoryBufferEmpty` | stays | memory history ring internals |
  | conformance `TestWatchFromFutureRevisionReturnsEmpty` | stays | memory-specific: a start revision far ahead still delivers the next write; etcd waits for that revision; not a spec scenario |
  | conformance `TestScanThenWatchNoGap` | moved | `WatchFromRevisionReplaysTheGap` (scan, gap writes, watch, live write) |
  | conformance `TestWatchFromRevisionWithTransaction` | stays | replay of a transaction's events from the memory history ring |
  | conformance `TestEventTypeStringCoverage` | stays | enum values, not store behaviour |
  | conformance `TestWatchFromRevisionPrefixFiltering` | moved | `WatchFromRevisionReplaysTheGap` (+ write outside the prefix) |
  | memory `TestPutAndGet` | stays | absolute revisions (1) |
  | memory `TestGetNotFound` | moved | `MissingKeyIsNotFound` |
  | memory `TestPutOverwrite` | stays | absolute revisions (2, create 1) |
  | memory `TestDelete` | moved | `MissingKeyIsNotFound` (+ Get after Delete of an existing key) |
  | memory `TestDeleteNotFound` | moved | `MissingKeyIsNotFound` |
  | memory `TestScan` | moved | `ScanReturnsPrefixSortedByKey` |
  | memory `TestScanEmpty` | moved | `ScanReturnsPrefixSortedByKey` (+ scan of an empty prefix) |
  | memory `TestRevision` | stays | absolute revisions (0, 2) |
  | memory `TestTransactionSuccess` | moved | `TransactionAppliesSuccessOps` |
  | memory `TestTransactionConflict` | moved | `TransactionAppliesFailureOps`, `FailedCompareWritesNothing` |
  | memory `TestTransactionCreateIfNotExists` | moved | `TransactionCreateIfAbsent` (+ a later create fails, value kept) |
  | memory `TestTransactionOnFailureOps` | moved | `TransactionAppliesFailureOps` |
  | memory `TestTransactionDelete` | moved | `TransactionSharesOneRevision` (+ compare on the deleted key, Get is ErrKeyNotFound) |
  | memory `TestWatchExactKey` | moved | `WatchMatchesKeyOrPrefix` |
  | memory `TestWatchPrefix` | moved | `WatchMatchesKeyOrPrefix` |
  | memory `TestWatchPutWithPrev` | moved | `WatchCarriesPreviousValueAndDeletes` |
  | memory `TestWatchDelete` | moved | `WatchCarriesPreviousValueAndDeletes` (+ delete event's previous value) |
  | memory `TestCloseStopsWatchers` | moved | `ClosedStoreRefusesWork` |
  | memory `TestValueIsolation` | moved | `ValuesAreCopies` |
  | memory `TestWatchContextCancellationUnregisters` | stays | checks the memory watcher list (`activeWatchers`) |
  | memory `TestGetValueDeepCopy` | moved | `ValuesAreCopies` |
  | memory `TestTransactionSingleRevision` | moved | `TransactionSharesOneRevision` (+ store revision moves by exactly 1) |
  | memory `TestIdempotentPut` | moved | `UnchangedPlainPutIsSkipped` (+ store revision unchanged, a changed value gets a new revision) |
  | memory `TestOperationsAfterCloseReturnError` | moved | `ClosedStoreRefusesWork` (+ Revision) |
  | memory `TestConcurrentPutGetSafety` | stays | concurrent Put/Get smoke test of the memory locks; not a spec scenario |
  | memory `TestConcurrentTransactionConflict` | moved | `ConcurrentCompareAndSwapLosesNoUpdate` |
  | memory `TestWatchEventOrdering` | moved | `WatchOrdersConcurrentWriters` |
  | memory `TestWatchOverflowAndRecovery` | moved | `OverflowMarkerPrecedesLaterChanges` |
  | memory `TestScanWithRevisionConsistency` | moved | `SnapshotReadSeesOneRevision` (+ ScanWithRevision under the writer) |
  | memory `TestConcurrentWatchersAndWrites` | stays | several watchers under contention, memory watcher list; not a spec scenario |
  | memory `TestScanValueDeepCopy` | moved | `ValuesAreCopies` |
  | memory `TestTransactionTooLargeIsRejected` | moved | `TransactionOperationLimit` (+ compares and operations counted together) |
  | memory `TestTransactionAtLimitSucceeds` | moved | `TransactionOperationLimit` (+ 64 compares + 64 puts succeed) |
  | etcd `TestEtcdPutAndGet` | moved | `UnchangedPlainPutIsSkipped` (+ Get returns key, value, revision and create revision) |
  | etcd `TestEtcdGetKeyNotFound` | moved | `MissingKeyIsNotFound` |
  | etcd `TestEtcdPutOverwrite` | moved | `UnchangedPlainPutIsSkipped` (+ changed value gets a higher revision) |
  | etcd `TestEtcdIdempotentPut` | moved | `UnchangedPlainPutIsSkipped` (+ store revision unchanged) |
  | etcd `TestEtcdDelete` | moved | `MissingKeyIsNotFound` (+) |
  | etcd `TestEtcdDeleteKeyNotFound` | moved | `MissingKeyIsNotFound` |
  | etcd `TestEtcdScan` | moved | `ScanReturnsPrefixSortedByKey` |
  | etcd `TestEtcdScanEmpty` | moved | `ScanReturnsPrefixSortedByKey` (+) |
  | etcd `TestEtcdRevision` | moved | `ScanReturnsPrefixSortedByKey` (+ Revision equals the last put's) |
  | etcd `TestEtcdTransactionSuccess` | moved | `TransactionAppliesSuccessOps` |
  | etcd `TestEtcdTransactionConflict` | moved | `TransactionAppliesFailureOps` |
  | etcd `TestEtcdTransactionCreateIfNotExists` | moved | `TransactionCreateIfAbsent` (+) |
  | etcd `TestEtcdTransactionWithDelete` | moved | `TransactionSharesOneRevision` (+) |
  | etcd `TestEtcdTransactionOnFailureOps` | moved | `TransactionAppliesFailureOps` |
  | etcd `TestEtcdWatchExactKey` | moved | `WatchMatchesKeyOrPrefix` |
  | etcd `TestEtcdWatchPrefix` | moved | `WatchMatchesKeyOrPrefix` |
  | etcd `TestEtcdWatchDelete` | moved | `WatchCarriesPreviousValueAndDeletes` |
  | etcd `TestEtcdWatchContextCancellation` | moved | `WatchClosesOnCancel` |
  | etcd `TestEtcdOperationsAfterClose` | moved | `ClosedStoreRefusesWork` (+ Revision) |
  | etcd `TestEtcdKeyPrefixIsolation` | stays | etcd key-prefix namespacing; moves onto the harness |
  | `TestMemoryStoreTransactionUnchangedPutBumpsRevision` | moved | `TransactionUnchangedPutIsWritten` (+ create revision kept), `UnchangedPlainPutIsSkipped` (spec delta `fact-store-writes`) |
- [x] 2.2 `store/backends.go` (D1): `Backend`, `BackendMemory`, `BackendEtcd`, `Backends()`, `ParseBackend`.
  - Wire it into `cmd/cca`: the server and agent flag checks call `ParseBackend`, the `--store` help text is built
    from `Backends()`, `createStateStoreFromServerConfig` switches on `Backend` and errors on anything else, and
    `daemon_flags.go`, `store_config.go` and `server_secret_keys.go` use the constants.
  - Verify: 1.5 and 1.6 pass, `go test ./cmd/cca/` passes, and `grep -n '"memory"\|"etcd"' cmd/cca/*.go` (non-test)
    finds only flag text and messages, never a comparison.
  Result (2026-12-10, lead-developer):
  - `store/backends.go`: the four D1 symbols plus `BackendNames()` ("memory, etcd"), which the help text and the
    `ParseBackend` error share. The `storeBackend` fields of the server, agent and store defaults are now
    `store.Backend`; `--store` is a `flag.Func` with help `state store backend: memory, etcd (default etcd)`.
    `createStateStoreFromServerConfig` switches on the backend (its etcd branch moved unchanged into
    `createEtcdStateStore`) and returns `ParseBackend`'s error for any other value.
  - `go test -count=1 ./cmd/cca/` → ok; `TestDaemonsRefuseUnknownStoreBackend` passes (`error: unknown store backend
    "sqlite" (accepted: memory, etcd)`, exit 1). `ETCD_BIN=… go test -tags etcd_integration ./store/ -run
    TestStoreContractCoversEveryBackend` → both sub-cases pass; the tagged build compiles again.
  - `grep -n '"memory"\|"etcd"' cmd/cca/*.go` (non-test) → no match. `golangci-lint run` with and without the tag:
    0 issues.
- [x] 2.3 The memory store reports that it has no leases (D7 point 1): `MemoryStore.GrantLease` returns 0 without
  advancing the revision, and the doc comments of the four lease methods say the store has no leases. Then the keyring
  reporter (D7 point 3): on a 0 grant it writes the report as a plain fact, never calls `RenewLease` with an ungranted
  ID, and logs once.
  - Verify: `NoLeaseSupportIsReported` and `LeaseSupportMatchesDeclaration` pass on `memory`; the lease cases pass on
    `etcd`; both 1.8 tests pass; `go test ./security/` passes.
  - `TestKeyringReplicaReportExpiresWithLease` is renamed or merged into the 1.8 test, with the reason recorded; its
    comment wrongly says the memory store grants lease 0 today.
  - Ungranted lease IDs (decided at 1.7). `MemoryStore.RenewLease` and `PutWithLease` with a lease ID other than 0
    return an error naming the ID, because this store grants none; `PutWithLease` with 0 stays a plain put. Verify
    that `UngrantedLeaseIsRefused` passes on both backends.
  Result (2026-12-10, lead-developer):
  - `store/memory.go`: `GrantLease` returns 0 (no revision change); `PutWithLease` with a lease other than 0 and
    `RenewLease` return `lease N was not granted: the memory store has no leases`; `RevokeLease` stays a no-op. The
    four doc comments say the store has no leases.
  - `security/envelope_codec.go`: on a 0 grant the reporter logs once (`sync.Once` field `noLeaseSupportLogged`) and
    `writeKeyringReplicaReport` writes the report with a plain `Put`; `RenewLease` is only called with a granted
    lease (unchanged guard). No other production code calls the lease methods (grep; only the two forwarding
    decorators).
  - `TestKeyringReplicaReportExpiresWithLease` renamed `TestKeyringReplicaReporterWritesReport` with a corrected
    comment: it checks the reporter loop writes the report, not expiry; the lease handling is in the 1.8 tests.
  - `go test -count=1 ./store/ -run TestStoreContract/memory -v`: `LeaseSupportMatchesDeclaration`,
    `NoLeaseSupportIsReported` and `UngrantedLeaseIsRefused` pass. With the tag, the etcd lease cases and
    `UngrantedLeaseIsRefused` pass. `go test -race ./security/` ok; both 1.8 tests pass (tagged and untagged).
  - New finding while verifying (recorded, not fixed; it needs the user): etcd `ResyncAfterCompactionConverges` fails
    intermittently without `-race` (4 of 10: `consumer at revision 290 did not reach the writer's last revision
    300`). An instrumented run showed one resync, then `etcd watch event dropped (channel buffer full)` on the
    consumer's live watch, 64 + 1 events applied and the channel empty for 10 s. Cause: `forwardEtcdWatchEvents`
    (`store/etcd.go:344`) sends each event of a batched watch response non-blocking into a 64-slot channel, so the
    catch-up after `Watch(StartRevision)` drops events even while the consumer reads; then the owed `EventOverflow`
    waits for a later write (M305, `store/watch_delivery.go:29`), and the writer has stopped. Not a test bug; not
    deterministic, so not a strict known gap. Evidence: scratchpad `m304-contract-results.md`.
- [x] 2.10 (do before 2.4; numbered after 2.9 to keep the existing numbers) Memory event order, decided at 1.7:
  events reach watchers and the history ring in revision order under concurrent writers.
  - A write keeps the event lock from taking its revision until its event is in the history ring and delivered, in
    `Put`, `Delete` and `Transaction`.
  - Use one lock order everywhere (`dataMutex`, then `eventMutex`), and check every path that takes `eventMutex`
    (`Watch` registration and replay, `removeWatcher`, `Close`) for an opposite order. Write the order in a comment.
  - Verify: `go test -race -count=200 ./store/ -run 'TestStoreContract/memory/WatchOrdersConcurrentWriters$'`
    passes 200 of 200 (record the run). `go test -race ./store/` and `go test -race -short ./...` pass with no
    deadlock or timeout.
  - Update the MemoryStore part of the graph in 2.9.
  Result (2026-12-10, lead-developer):
  - Lock paths checked first: `Watch` (registration and replay), `removeWatcher` and `broadcastEvent` take only
    `eventMutex`; `Close` takes `closeMutex` then `eventMutex`; no path takes `eventMutex` and then `dataMutex`, so
    the order dataMutex → eventMutex has no inversion. The change stays inside `store/memory.go`.
  - `Put`, `Delete` and `Transaction` now end with `releaseDataLockAndDeliver(events)`: it takes `eventMutex` before
    releasing `dataMutex`, then appends to the history ring and delivers (`broadcastEventLocked`, the old
    `broadcastEvent` body). The lock order is written in the `eventMutex` field comment.
  - Test bug found and fixed in `WatchOrdersConcurrentWriters` while verifying: with the fix, 4 of 200 `-race` runs
    still failed (`watch received 372 events, want 400`; an event dropped because the test's consumer fell behind,
    then the owed marker never came, M305). The case did not make sure its consumer could keep up, which the
    guarantee assumes. Now the writers keep at most half the channel in flight (a slot per change, freed by the
    consumer), and the consumer reads without a timer per event. Still four concurrent writers, 400 changes,
    the same assertions. Checked that it still catches the bug: with the old `store/memory.go` (stashed),
    `go test -race -count=100 … WatchOrdersConcurrentWriters$` fails 12 of 100 (`event 13 at revision 7 after one
    at 14`).
  - `go test -race -count=200 ./store/ -run 'TestStoreContract/memory/WatchOrdersConcurrentWriters$'` → `ok`, 200 of
    200 (log: scratchpad `m304-order-200.txt`).
  - `go test -race -count=1 ./store/` → only `OverflowMarkerReachesIdleWatcher` fails (M305, entry in 2.4);
    `go test -race -short -count=1 ./...` (49 s) → only that same case fails; no deadlock or timeout.
- [x] 2.11 (do before 2.4) The etcd operation limit, decided at 1.7: `EtcdStore.Transaction` refuses a transaction
  whose compares and operations together exceed `TransactionOperationLimit`, before sending it, with an error
  wrapping `ErrTransactionTooLarge`. That is the memory store's rule, and every caller's own count. Verify that
  `TransactionOperationLimit` passes on both backends with the tag, and that nothing is written.
  Result (2026-12-10, lead-developer):
  - `checkTransactionOperationCount` in `store/store.go` (next to `checkSnapshotPrefixCount`) holds the rule once;
    `MemoryStore.Transaction` and `EtcdStore.Transaction` both call it before writing (etcd: after the closed check,
    before the write limiter and before sending).
  - The case gained the mixed count from the moved memory tests (2.1): 65 compares + 64 puts refused with nothing
    written, 64 + 64 succeed. With the old `store/etcd.go` (stashed) it fails three ways: `etcdserver: too many
    operations in txn request`, `65 compares + 64 puts: <nil>`, and the revision moved.
  - `ETCD_BIN=… go test -count=1 -tags etcd_integration ./store/ -run 'TestStoreContract/.*/TransactionOperationLimit'`
    → passes on `memory` and `etcd`.
- [x] 2.4 Known-gap entries (D6):
  - `OverflowMarkerReachesIdleWatcher` on `memory` and `etcd` (M305).
  - No other entry: the user decided at 1.7 to fix the other mismatches here (2.3, 2.10, 2.11).

  Verify: `TestStoreContract` passes on both backends, its output names every open gap with its milestone, and 1.4
  passes.
  Result (2026-12-10, lead-developer): the two M305 entries only. Gap backends are now validated against the names
  of `store.Backends()` (`productionBackendNames`, also used by the coverage test), so the `etcd` entry is valid in
  the untagged run.
  - `go test -count=1 ./store/ -run TestStoreContract -v` → ok; logs `known gap (M305): the owed EventOverflow is
    sent only with a later change, so an idle store never delivers it; observed: idle store: no EventOverflow within
    2s after the 256 held events`. `TestStoreContractKnownGapsAreStrict` passes.
  - `ETCD_BIN=… go test -count=1 -race -tags etcd_integration ./store/ -run TestStoreContract -v` → ok (46 s), both
    gaps logged (64 and 256 held events).
  - Open: etcd `ResyncAfterCompactionConverges` still fails intermittently without `-race` (finding in 2.3); it
    is not a gap entry, because it is not deterministic.
- [x] 2.5 Move the store tests per 2.1: delete each moved copy, and put the staying etcd tests in
  `store/etcd_test.go` and `store/etcd_snapshot_read_test.go` on the harness. Verify that `go test ./store/` and
  `go test -tags etcd_integration ./store/` pass, and that no test in `store/` still reads `ETCD_ENDPOINT`.
  Result (2026-12-10, lead-developer):
  - Every "+" assertion of the 2.1 table is added to its case (empty-prefix scan and Revision; Get after Delete;
    Get fields, unchanged store revision and changed value with kept create revision; later create fails; compare
    on the deleted key, Get not found, revision +1 exactly; delete event's previous value; Revision after Close;
    ScanWithRevision revisions; mixed compare count (2.11); write outside the prefix and an exact-key watch in the
    gap; create revision kept in the transactional unchanged put). All pass on both backends.
  - Deleted the moved tests: 8 from `conformance_test.go`, 27 from `memory_test.go`, 22 from `etcd_test.go`, and
    `memory_unchanged_put_test.go`. Stay: the 6 conformance and 6 memory tests of the table (`drainEvents` kept,
    still used), `TestEtcdKeyPrefixIsolation` and the 3 snapshot-read tests, now each on its own
    `etcdtest.Start` etcd (`createTestEtcdStore(t, server, prefix)`; `testEtcdEndpoint` and
    `cleanupTestEtcdStore` are gone).
  - `go test -race -count=1 ./store/` → ok; `ETCD_BIN=… go test -race -count=1 -tags etcd_integration ./store/...`
    → ok (store 53 s, etcdtest 2 s). `grep -rn ETCD_ENDPOINT store/` → nothing. gofmt and both lint runs clean.
- [x] 2.6 Move the other etcd tests onto the harness and delete their own start-up and port helpers:
  - `security/token_signing_key_etcd_test.go`
  - `cmd/cca/cluster_pki_etcd_test.go` (TLS options)
  - `integration/snapshot_read_size_test.go`

  Verify: each package passes with `-tags etcd_integration`, and
  `grep -rn 'ETCD_ENDPOINT\|localhost:2379\|exec.Command(etcdBinary' --include=*_test.go .` finds nothing.
  Result (2026-12-10, lead-developer):
  - `security`: `startTokenSigningTestEtcd` calls `etcdtest.Start`; the port helper, binary lookup and readiness
    poll are gone (`openTokenSigningTestEtcdStore` only connects a client per replica).
  - `cmd/cca`: `startTLSEtcd(t, etcdtest.TLSFiles, serverCAPEM, acceptedClient)` uses `etcdtest.WithTLS`, whose
    readiness probe presents the accepted client certificate; `freeLoopbackPort`, `etcdTLSServerFiles` and
    `waitForEtcdToAccept` are gone. The refusal checks are unchanged.
  - `integration`: `TestSchedulerSnapshotReadSizeAtScale` uses its own `etcdtest.Start` etcd;
    `measurementEtcdEndpoint` is gone. Measured: 120000 facts, response 14566288 bytes, read 255 ms, 19 s.
  - `ETCD_BIN=… go test -count=1 -tags etcd_integration` on `./security/` (ok, 4 s), `./cmd/cca/` (ok, 28 s; the three
    PKI tests pass) and `./integration/ -run TestSchedulerSnapshotReadSizeAtScale` (ok).
  - The grep finds two lines, both outside the etcd tests and left unchanged: `cmd/cca/command_run_memory_test.go:41`
    and `cmd/cca/command_token_api_test.go:125` pass `--endpoints localhost:2379` only to check that the removed flag
    is refused; nothing dials it. Changing the value only to satisfy the grep would hide nothing and is out of scope.
- [x] 2.7 CI (D4): `.github/workflows/test.yml`.
  - `test` job: an etcd install step (pinned version, `sha256sum -c`, `ETCD_BIN` exported), then
    `go test -race -short -count=1 -timeout=10m -tags etcd_integration ./...`.
  - `lint` job: add `golangci-lint run --build-tags etcd_integration`.

  Verify locally: `golangci-lint run --build-tags etcd_integration` reports 0 issues and the tagged `go test` command
  passes with the local `ETCD_BIN`. The push run is checked in 3.3.
  Result (2026-12-10, lead-developer): implemented, verification open (not ticked; needs the user).
  - `test` job: step "Install etcd" (v3.5.16, URL as 1.1, `sha256sum -c` against the pinned hash, `ETCD_BIN` into
    `GITHUB_ENV`), then `go test -race -short -count=1 -timeout=10m -tags etcd_integration ./...`. `lint` job: a
    second step `golangci-lint run --build-tags etcd_integration`. The install script, run locally with
    `RUNNER_TEMP`/`GITHUB_ENV` in the scratchpad, prints `OK` and the binary reports `etcd Version: 3.5.16`.
  - `golangci-lint run --build-tags etcd_integration` → 0 issues.
  - The tagged `go test` command fails locally (350 s): every package passes except
    `TestSchedulerSnapshotReadSizeAtScale` (`integration`), `timed out waiting for: 100 running instances` after
    309 s. It fails the same way alone with `-race` (309 s), and on base fe20385 with `-race` (306 s; worktree in the
    scratchpad, since removed). Without `-race` it passes in 19 s (2.6). The timeout is in
    `convergeSimulatedClusterFacts`, on the memory store before etcd is used, so this is not caused by M304: the
    measurement has never converged under `-race`, and it never ran in CI before (no tagged run). D4 makes CI run
    it with `-race -short`, so pushing this workflow makes the `test` job fail until the user decides, for
    example: skip it under `testing.Short()` (as other heavy `integration` tests do), skip it under the race
    detector, or keep it and fix the convergence time. Not changed here: the change would go beyond the task.
    Log: scratchpad `m304-2.7-tagged-full.txt`.
  Rework after the user's decision (2026-12-10, commit 4c814a5): `integration/snapshot_read_size_test.go` is built
  `etcd_integration && !race`, with a comment giving the reason (it holds only that one test; `go list -race` no
  longer lists the file). `test` job: a new step "Scheduler snapshot read size at scale (etcd tier, without -race)"
  runs `go test -count=1 -timeout=5m -tags etcd_integration -run '^TestSchedulerSnapshotReadSizeAtScale$'
  ./integration/`. TESTING.md and CI_GRAPH mention the step. With `ETCD_BIN`, the race step's command passes
  (exit 0, 67 s) and so does the scale step's (exit 0, 19 s; 120000 facts, response 14566989 bytes, read 249 ms).
  Logs: scratchpad `m304-rework-tagged.txt`, `m304-rework-scale.txt`.
- [x] 2.8 Store documentation in code: `store/store.go`'s `StateStore` comment drops the SQLite claim (there is no
  SQLite store) and points to the contract suite. Verify `go vet ./store/` passes and the comment is at most 4
  lines.
  Result (2026-12-10, lead-developer): 4 lines; names `MemoryStore` and `EtcdStore` as the `Backends()` and points
  to `TestStoreContract` (`store/contract_test.go`, spec `fact-store-contract`). `go vet ./store/` passes.
- [x] 2.9 Docs:
  - CLAUDE.md: the rule, one bullet under Independent Review, next to "What must always hold gets a test".
  - `design/Anti-pattern.md`: the D3 exception for tagged test-harness packages.
  - `design/TESTING.md`: a "Contract suites" section (the rule, the store suite, known gaps, running the etcd tier
    locally with `ETCD_BIN`), and the Test Layers row for `test.yml` with the tag.
  - `design/graphs/CI_GRAPH.md`: the `test` job and the etcd step.
  - `design/graphs/EXTENSIBILITY_GRAPH.md`: the State Store section, with `store/backends.go` and the contract suite.
  - `design/graphs/SECRETS_GRAPH.md`: the replica reporter's lease handling, if the graph lists it.

  Verify: `go test -short ./integration/ -run DocCrossCheck` passes, and `openspec validate store-contract-suite
  --strict` passes.
  Result (2026-12-10, lead-developer):
  - CLAUDE.md: one bullet after "What must always hold gets a test" (the rule, production wiring, observable
    guarantees, strict gaps, link to TESTING.md).
  - `design/Anti-pattern.md`: the exception under "No Dead Code" with the user's four D3 conditions, each a bullet.
  - `design/TESTING.md`: "Contract suites" section (rule, store suite, known gaps, running the etcd tier with
    `ETCD_BIN`); a Test Layers row for the tagged `test.yml` run; the Known Gaps row "Store: watch ordering under
    concurrent writers" removed, now covered by `WatchOrdersConcurrentWriters`.
  - Graphs: CI_GRAPH (`test.yml` row: etcd step, tagged test, tagged lint); EXTENSIBILITY_GRAPH (interface lines
    refreshed, memory leases, backend list `store/backends.go`, store selection, contract suite, constants and
    `checkTransactionOperationCount`); CALL_GRAPH "Memory Store Transactions and Watch Replay" (the graph with the
    MemoryStore locking: `releaseDataLockAndDeliver`, lock order, lease methods, line numbers); SECRETS_GRAPH (the
    reporter's 0-grant path); AUTHZ_GRAPH and a `watch_delivery_test.go` comment renamed `broadcastEvent` to
    `broadcastEventLocked`.
  - `go test -count=1 -short ./integration/ -run DocCrossCheck` → ok; `openspec validate store-contract-suite
    --strict` → valid.

## 3. Checks and review

- [x] 3.1 `gofmt -l .` is empty; `golangci-lint run` and `golangci-lint run --build-tags etcd_integration` report 0
  issues each.
  Result (2026-12-10, lead-developer, at 7603023): `gofmt -l .` empty; both lint runs `0 issues.`
- [x] 3.2 `go test -race -short -count=1 ./...` passes, and so does the same run with `-tags etcd_integration` and the
  local `ETCD_BIN`. Record both wall times and the number of `TestStoreContract` sub-tests per backend.
  Result (2026-12-10, lead-developer, at 7603023): untagged passes, tagged does not (not ticked).
  - `go test -race -short -count=1 ./...` → exit 0, 43 s.
  - `ETCD_BIN=… go test -race -short -count=1 -timeout=10m -tags etcd_integration ./...` → exit 1, 351 s. Every
    package passes except `integration`: `TestSchedulerSnapshotReadSizeAtScale` (the 2.7 finding: never converges
    under `-race`, also on base) and `TestStatefulServiceThreeInstancesOrderedStartup` (`timed out waiting for:
    postgres-0 created`, 25 s). The second passed in the untagged run on the same commit and in the first tagged
    run (2.7), so it fails and passes without a code change: a test bug by the CLAUDE.md rule, recorded and not
    rerun. It ran while the scale measurement loaded the CPU for 5 minutes. `store` 54 s, `store/etcdtest` 2 s.
  - `TestStoreContract` (tagged, `-race -v`, 47 s): `memory` 27 sub-tests, `etcd` 29, all pass; the two M305 gaps
    are logged. Logs: scratchpad `m304-3.2-untagged.txt`, `m304-3.2-tagged.txt`, `m304-3.2-contract-v.txt`.
  Rework (2026-12-10, user decision in 4c814a5):
  - `ResyncAfterCompactionConverges` test change. The case was recorded passing on the base (1.3) but later failed
    3 to 4 of 10 runs on etcd without `-race` (finding in 2.3). Cause: the etcd forwarder drops events from a
    burst, and then the M305 gap leaves the owed marker undelivered. Now its writer takes a slot in a 16-slot
    channel per change (`resyncWriterInFlightLimit`). The consumer frees a slot per applied event, and all of them
    after a resync's scan. A delete of a missing key gives its slot back. So at most 32 changes are in flight,
    below the smallest watch channel (etcd, 64). The case now tests compaction recovery alone; the idle-overflow
    path stays covered by the M305 gap case `OverflowMarkerReachesIdleWatcher`. Every assertion is kept.
  - `go test -count=50 -tags etcd_integration ./store/ -run
    'TestStoreContract/(memory|etcd)/ResyncAfterCompactionConverges$'`: without `-race` 50/50 memory, 50/50 etcd
    (60 s); with `-race` 50/50 memory, 50/50 etcd (70 s).
  - The CI command `go test -race -short -count=1 -timeout=10m -tags etcd_integration ./...` → exit 0, **67 s**
    (`TestStatefulServiceThreeInstancesOrderedStartup` passed). The scale step's command → exit 0, **19 s**.
    `go test -race -short -count=1 ./...` rerun after the rework → exit 0, **34 s**. The store contract counts are
    unchanged (memory 27, etcd 29).
- [x] 3.3 Push runs on the user's push:
  - The `test` job log shows the etcd install step and every `TestStoreContract/etcd/...` and
    `TestStoreContract/memory/...` case run. Record the job's duration against the previous push's.
  - The E2E push run passes.

  Result (2026-12-11, main session), push of 0957730: all seven push runs succeeded.
  - Test 48649405538, job `test` 149520369838:
    - The log shows `etcd-v3.5.16-linux-amd64.tar.gz: OK` (the SHA-256 check).
    - The log shows `go test -race -short -count=1 -timeout=10m -tags etcd_integration ./...`, with
      `ok store 52.344s`, `ok integration 28.741s`, `ok security 5.410s` and `ok cmd/cca 62.015s`.
    - The log shows the step `go test -count=1 -timeout=5m -tags etcd_integration -run
      '^TestSchedulerSnapshotReadSizeAtScale$' ./integration/`, with `ok integration 13.102s`.
  - The job does not run `-v`, so its log does not name each case. That every case ran rests on two facts:
    - Nothing in `store/contract*_test.go` or `store/etcdtest` calls `Skip`; the harness fails when etcd is missing.
    - The tagged coverage test (`store/contract_coverage_test.go`) passes only when every `store.Backends()` entry
      has a harness.

    So `ok store` means every case on both backends ran. The local `-v` run gave the per-case counts (memory 27,
    etcd 29, 3.2).
  - Job `test` duration: 3 min 2 s (21:16:09–21:19:11 UTC). The previous push's Test run 48602702993 on cc5e3ce
    took 2 min 17 s, so the job is 45 s longer.
  - E2E 48649405480: step "Run e2e cluster test" = success. CodeQL 48649405439, Security 48649405504, Auth
    48649405451, Pages 48649405448 and Trivy 48649405567 all succeeded.
  - Not M304: the nightly Cluster Health Check 48762520295 (2026-12-11 10:51 UTC) failed.
    - m4800 had just rebooted (`uptime` 1 h 7 min at 13:58 local), and the deploy VMs were still booting. Check 1
      lost ctrl at 12:51:57, and the same VM answered check 8 at 12:52:18.
    - It is a testbed event. At 13:58, `vmherd ssh` (runner Herdfile) showed all three VMs up, with server, agent
      and etcd active on ctrl. `cca status` showed every service at its desired count.
- [x] 3.4 Independent review (CLAUDE.md).
  - `code-reviewer` (correctness, with the Codex adversarial review, or Codex recorded as unavailable while its
    usage limit applies).
  - A separate patterns review against `design/Anti-pattern.md` and its references. It covers the D3 exception's
    conditions, the 2.1 mapping (no moved test checks less than before), and D1's alternatives.
  - The reviewer runs the new tests on the base commit and confirms they fail there.
  - Record each finding as fixed or rejected with one line of reasoning. Stop after each round for the user; at most
    2 rounds.

  **Round 1 (2026-12-11, on fe20385..1fb9c54).** Opus high. Reports are in
  `~/.claude/projects/-home-bozhan-REPOS-ccattler/handoff/m304/review1_{correctness,security,patterns}.md`.
  - **Security audit:** pass, with no findings.
    - On etcd, the keyring reporter is unchanged.
    - On the memory store, a replica report cannot outlive its replica: the store is in-process and starts empty.
    - An unknown or empty `--store` is refused in all three places.
    - CI checks the etcd checksum before extracting it.
    - `store/etcdtest` never reaches production builds.
  - **Correctness:** request changes, with one Medium in the tests and no product defect.
    - Lock order is clean, and `WatchOrdersConcurrentWriters` passed 200 of 200 runs under `-race` at HEAD.
    - All 32 production `Transaction` call sites stay at 128 operations or fewer.
    - Codex was unavailable because of its usage limit; it was tried once.
    - Red on base confirmed: every new test fails on fe20385 as recorded in 1.3–1.8. Memory
      `WatchOrdersConcurrentWriters` failed 48 of 100 runs under `-race`, raised by a load the reviewer ran at the same
      time.
  - **Patterns:** request changes. All four D3 conditions hold, D1 is the single list, and CALL_GRAPH and CI_GRAPH
    match the code.

  Findings, each verified in the code by the main session. The proposed action awaits the user's go.
  - **C1 (Medium):** `receiveWithin` (store/contract_watch_test.go:167) returns `open == false` on a timeout as well
    as on a close.
    - `ClosedStoreRefusesWork` (contract_lease_test.go:193) and `WatchFromCompactedRevisionIsCompacted`
      (contract_watch_test.go:363) therefore pass when a channel never closes. The reviewer showed this by removing
      both `close` calls in `MemoryStore`; the cases still passed.
    - The base `TestCloseStopsWatchers` and the base compacted-watch conformance test both used a blocking receive.
      This breaks D5.
    - Proposed: fix, using a helper that tells closed from timed out and fails on a timeout.
  - **P-M1 (must):** the two refused-transaction calls (contract_test.go:638, :668) ignore `succeeded`. The base
    `TestTransactionTooLargeIsRejected` asserted `!succeeded`. This breaks D5. Proposed: fix.
  - **P-O6:** `SnapshotReadSeesOneRevision` runs 1 transactional writer on 2 keys. The moved
    `TestScanWithRevisionConsistency` ran 5 writers creating keys, so the case has less contention. This breaks D5.
    Proposed: fix by restoring the old writer load.
  - **P-O7:** no contract case replays an overwrite. The moved `TestWatchFromRevisionCapturesGap` and
    `TestScanThenWatchNoGap` replayed overwrites of existing keys. This breaks D5. Proposed: fix, by adding the
    overwrite to `WatchFromRevisionReplaysTheGap`.
  - **P-S1:** the `ErrTransactionTooLarge` and `TransactionOperationLimit` comments (store/memory.go:25-36) still say
    only MemoryStore enforces the limit. Both stores now use them. Proposed: fix, moving them to store/store.go next to
    `checkTransactionOperationCount` and updating EXTENSIBILITY_GRAPH:434.
  - **P-S2:** EXTENSIBILITY_GRAPH:403 places `createStateStoreFromServerConfig` in `store_config.go`; it is in
    `cmd/cca/helpers.go:160`. Proposed: fix.
  - **P-S3:** SECRETS_GRAPH line numbers are off. `SealEnvelopeForKey` :111→:112 moved in this diff;
    `RunKeyringWatch` :163→:172 was already stale before (base :171). Proposed: fix both.
  - **P-S4:** contract_watch_test.go:80-85 is an inline copy of `releaseInFlightSlot`. Proposed: fix.
  - **P-S5:** `collectEventsUntil` (contract_watch_test.go:146) nearly duplicates `drainEvents`
    (conformance_test.go:218), about 17 lines against the 10-line rule. Proposed: fix with one helper.
  - **P-S6:** `openEtcdContractStore` repeats `createTestEtcdStore` (etcd_test.go:21). Proposed: fix by reusing it.
  - **P-S7:** the resync writer treats any Delete error as "missing key" (contract_watch_test.go:421). Proposed: fix:
    `ErrKeyNotFound` releases the slot, and any other error returns.
  - **P-O2:** `createStateStoreFromServerConfig`'s default branch (cmd/cca/helpers.go:167) would return `(nil, nil)`
    for a backend added to `Backends()` without a case. That is not reachable today. Proposed: fix with an explicit
    "no constructor for backend" error, so it fails closed.
  - Proposed rejections:
    - **P-O1** raw harness keys: a recorded decision (fe20385).
    - **P-O3** `ParseBackend` runs 3 times: D1 asked for both flag checks, and the constructor is the last guard.
    - **P-O4** `productionBackendNames` and **P-O5** the in-flight slot: 2 copies each, below the 3-copy rule.
    - **P-O8** `controllers/runner.go:43` duplicates the 128 limit: it predates M304 and is not in the diff.

  **User go 2026-12-11 ("yes"):** the rework is to be done as proposed above.
  - Fix C1, P-M1, P-O6, P-O7, P-S1–P-S7 and P-O2; reject P-O1, P-O3, P-O4, P-O5 and P-O8.
  - Each of the four weakened cases (C1, P-M1, P-O6, P-O7) must be shown failing against deliberately broken store
    code, in a throwaway worktree that is never committed, and passing on the real code.
  - Round 2 is the last: one `code-reviewer` on the rework diff only.

  **Rework (2026-12-11, lead-developer, commit 56b21d1).**
  - **C1, fixed:** `expectChannelClosed` (contract_watch_test.go) tells a close from an event and from a timeout, and
    fails on either. It is used in `ClosedStoreRefusesWork`, `WatchFromCompactedRevisionIsCompacted` and
    `WatchClosesOnCancel`. `receiveWithin` stays only where a timeout is the expected outcome (lease expiry, idle
    marker).
  - **P-M1, fixed:** both refused transactions assert `!succeeded` as well as `ErrTransactionTooLarge`.
  - **P-O6, fixed:** `SnapshotReadSeesOneRevision` adds the old load: 5 writers creating keys under `/snap/created/`
    (`snapshotKeyCreators`) while the reads run. `checkOneScanWithRevision` scans `/snap/`, so it covers their keys.
    The transactional writer retries `ErrWriteRateLimited`. Assertions unchanged.
  - **P-O7, fixed:** `WatchFromRevisionReplaysTheGap` overwrites `/s/kept`, written before the scan revision, in the
    gap. It expects the replayed put with value `overwritten`. The old tests checked only the value, not `Prev`.
  - **P-S1, fixed:** `ErrTransactionTooLarge` and `TransactionOperationLimit` moved to store/store.go:193/:198, next
    to `checkTransactionOperationCount`, with comments saying both stores refuse more than 128 compares plus
    operations. EXTENSIBILITY_GRAPH updated.
  - **P-S2, fixed:** EXTENSIBILITY_GRAPH points to cmd/cca/helpers.go:160.
  - **P-S3, fixed:** SECRETS_GRAPH: `SealEnvelopeForKey` :112, `SealEnvelopeV2ForKey` :126, `OpenEnvelopeForKey`
    :134, `RunKeyringWatch` :172. These are all the envelope_codec.go references in that file. Lines 14–23 point
    into key_provider.go and were not touched.
  - **P-S4, fixed:** `WatchOrdersConcurrentWriters` calls `releaseInFlightSlot`.
  - **P-S5, fixed:** `drainEvents` is deleted. Its 3 callers in conformance_test.go use `collectEventsUntil(…, nil)`
    (`onEvent` may be nil). `drainEvents` skipped markers; the new helper counts them, so each caller also asserts
    its events are puts. The old checks are kept.
  - **P-S6, fixed:** `openEtcdContractStore` calls `createTestEtcdStore`.
  - **P-S7, fixed:** in the resync writer, `ErrKeyNotFound` releases the slot and any other Delete error returns it.
  - **P-O2, fixed:** `createStateStoreFromServerConfig`'s default branch returns
    `store backend %q has no constructor` once `ParseBackend` accepts the name, so it can never return `(nil, nil)`.
  - Graph line numbers moved by removing 12 lines from memory.go were refreshed in CALL_GRAPH (memory section),
    EXTENSIBILITY_GRAPH and CONTROLLER_DATA_FLOW_GRAPH (`ScanPrefixesAtOneRevision` :305).
  - **Proof for the four cases.** Throwaway worktree `wt-m304-proof` at 56b21d1, removed afterwards with
    `git worktree remove`. Script: scratchpad `m304-mutation-proofs.sh`; results in `m304-mutation-proofs.txt` and
    `m304-mutation-*.txt`. Each mutation was applied to store/memory.go, the memory case was run with `go test -count=N ./store/
    -run 'TestStoreContract/memory/<case>$'`, then the file was restored.
    - C1, no `close` in `MemoryStore.Close`: `ClosedStoreRefusesWork` 1/1 fail ("open watch after Close: the channel
      did not close within 10s").
    - C1, no `close` on the compacted path: `WatchFromCompactedRevisionIsCompacted` 1/1 fail (both start revisions:
      "the channel did not close within 10s").
    - P-M1, the oversized transaction returns `true, countError`: `TransactionOperationLimit` 1/1 fail (contract_test.go
      :668 and :681, "succeeded true").
    - P-O6, `ScanWithRevision` releases and retakes the read lock between the revision and the facts:
      `SnapshotReadSeesOneRevision` 20/20 fail (6155 failed assertions, e.g. "returned /snap/created/0-199 at 218"
      at revision 217). With the creators switched off it still fails 20/20 (2330 failed assertions): the restored load
      makes the race show more often; it is not the only thing that catches it.
    - P-O7, replay skips puts that have a `Prev` (overwrites): `WatchFromRevisionReplaysTheGap` 1/1 fail ("got put
      /s/a, want a put of /s/kept = overwritten").
    - Real code: `ETCD_BIN=… go test -race -count=1 -tags etcd_integration ./store/...` → ok (53 s). All four cases
      pass on `memory` and `etcd`.
  - **Verification:** `gofmt -l .` is empty; `golangci-lint run` and `golangci-lint run --build-tags etcd_integration`
    both report 0 issues.
    - `go test -race -short -count=1 -timeout=10m -tags etcd_integration ./...` → exit 1, **81 s**. Every package
      passes except `integration`: `TestControlPlaneRestart_NoDataLoss` (`ha_resilience_test.go:236: running instances
      during outage: got 6, want 9`). This is the known flaky test (milestones.md:1122); recorded and not rerun.
    - The scale step's command → exit 0, **19 s**. Logs: scratchpad `m304-r1-tagged.txt`, `m304-r1-scale.txt`.
  - **Main session check (2026-12-11):**
    - In the code: `expectChannelClosed` fails on a timeout, both refused transactions check `succeeded`, and the
      P-O2 default branch returns "has no constructor".
    - `go test -race -count=1 -tags etcd_integration ./store/... ./cmd/cca/ ./security/` → ok (55 s).
    - The flaky test's occurrence is recorded in milestones.md:1122 (a782810).

  **Round 2, the last (2026-12-11):** one `code-reviewer`, Opus high, on the rework diff 3c9ba4e..56b21d1.
  Report: `handoff/m304/review2_correctness.md`. **APPROVE**, with no Critical, High or Medium finding.
  - C1, P-M1, P-O6, P-O7, P-S1–P-S7 and P-O2 are closed.
    - The only remaining `receiveWithin` calls fail unless an event arrives.
    - P-O6's retry repeats only `ErrWriteRateLimited`.
    - The moved constants keep their values.
  - P-S5 weakened nothing.
    - The 3 former `drainEvents` callers keep their counts and now also require puts.
    - None of their watches can get a marker: there is a 256-slot channel and 4096 events of history.
    - 20 runs under `-race` passed.
  - Every graph reference the rework changed matches the code.
  - The reviewer reran two mutation proofs (no close in `Close`; an oversized transaction returning `true`): both fail
    on the mutated code, and the real code passes.
  - Codex: unavailable (usage limit until 2026-12-18), tried once.
  - The review is complete: the round 1 rework is done, round 2 approved, and no finding is open.
- [x] 3.5 The full Deploy Testbed run that closes the milestone, dispatched by the user. Its job summary says
  `full run`, and every daemon starts with `--store etcd`. Record the run ID and result.

  Result (2026-12-11, main session): **Deploy Testbed 48785625897 on 2ae1953, success.**
  - The run summary has `RUN_KIND: full`.
    - Workloads were the defaults: `airflow,whoami,whoami-multiport,gate-tls`.
    - `SKIP_CHECKS` was empty, and both check passes logged "skipped check groups: none".
    - The adversarial replay covered all cases: `Results: 44 passed, 0 failed, 0 skipped`.
    - Stability check: 16/16 instances still running. Deploy and replay outcomes were both success.
    - The only skipped steps were "Clear existing workloads" and the two failure-only steps.
  - **Store backend:** checked on the deployed cluster afterwards, with `vmherd ssh` from the runner's Herdfile.
    - The units pass no `--store` flag; the daemons take the daemon default, which is always etcd
      (`resolveStoreDefaultsForDaemon`, cmd/cca/store_config.go:91, used by `cca server` and `cca agent`).
    - The `cca` processes on ctrl hold established connections to etcd :2379.
    - The agents on worker-1 and worker-2 each hold one, to 192.168.124.10:2379.
    - So every daemon runs on the etcd backend. The task's "starts with `--store etcd`" holds as "runs on the etcd
      backend": the flag itself is not used in the units.
  - **Push runs on 2ae1953, all success:**
    - Test 48785498616 (job `test` 3 min 31 s; the flaky NoDataLoss test did not fail here);
    - E2E 48785498384;
    - CodeQL 48785498471;
    - Trivy 48785498348;
    - Pages 48785498598.

## Workflow follow-up

- Release with `scripts/release.sh M304 <tag>` after 3.5.
- Archive the change. Sync the specs: `fact-store-contract` is new, and `fact-store-writes` loses its memory-only
  requirement. Validate all specs strictly.
- Move Phase 304 and its row to `milestones-archive.md`.
- M305 then writes its idle-marker fix against `OverflowMarkerReachesIdleWatcher`, and removes the two gap entries.
