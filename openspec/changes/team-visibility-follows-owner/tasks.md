# Tasks

The `lead-developer` subagent implements groups 1-7. The by-hand check, the runs, the reviews and the release stay in
the main session (CLAUDE.md, "Who does what"). Before changing code, read `design/graphs/AUTHZ_GRAPH.md` (lines
74-115), `design/graphs/SERVICE_KEY_GRAPH.md` and the store graph.

## 1. Failing tests first

- [x] 1.1 Write every test the spec names. The api tests are wired like production (an audited `factStore`, the raw
  store for lookups, the watch multiplexer set), as in `api/TestAuditFollowOwnerLookupsWriteNoAuditEntries`:
  - `api/TestTeamReaderSeesEveryServiceFamilyByOwner`, `api/TestTeamReaderSeesInstanceFactsThroughTheirService`;
  - `api/TestJobInstanceNamedLikeAServiceIsHiddenFromTeams`, `api/TestInstanceWithoutReadableServiceIsHidden`;
  - `tenant/TestJobCreatedDuringAttributionIsNeverAServiceInstance`,
    `tenant/TestJobDeletedDuringAttributionIsNeverAServiceInstance`. A store hook commits the job's creation, or its
    deletion, after each store read of the attribution, on the single-key, scan and stream paths. One subtest per
    point; the subtest names say the path and the read the commit follows.
  - `api/TestManualGCRemovesEachInstanceInOneTransaction` (a failed transaction leaves the marker, the mapping and
    every other fact, and the response doesn't count the instance), `api/TestManualGCSkipsInstanceChangedSinceScan`,
    `api/TestManualGCCollectsOnlyTheExactInstancesKeys` (expected to pass on the base commit: the boundary already
    holds, so record it as a guard);
  - `api/TestWatchInstanceFactsFollowOwnerChange`;
  - `api/TestInstanceAttributionLookupsWriteNoAuditEntries`, `api/TestTeamWatchStartupHasNoGap` (a hook between the
    stream's snapshot and its subscription);
  - `api/TestTeamWatchFollowsOwnedInstanceUntilDeleted`, `api/TestTeamWatchEndsOnVisibilityLookupError`;
  - `api/TestForcedTeamWatchEndSendsCloseFrame`, `cmd/cca/TestWatchReportsForcedTeamStreamEnd`;
  - `api/TestUnattributedFamiliesAreHiddenFromTeamReaders`, `api/TestTeamStatusShowsOnlyOwnedServicesData`;
  - `api/TestTeamStatusNodeEntriesCarryOnlyAggregateHealth`.

  Run them on the base commit and record each one failing, with its failing assertion, here. A test that passes on
  the base commit is recorded with the reason, and its scenario is checked against the code before going on.

  Result (base 69b9a4f plus the new test files, 2026-12-08; full output in
  `handoff/m296/red_group1.txt`): 18 of 19 tests fail, 1 passes as the planned guard. The tenant tests reach the
  package API through `tenant/visibility_adapter_test.go` (the only file changed when the API changes). Two test
  bugs of my own were fixed before recording (a watch rewrote checkout's owner; gc was expected to delete telemetry,
  which instance GC does not either); the rerun is in the same file.
  - `TestJobCreatedDuringAttributionIsNeverAServiceInstance`: 8/8 subtests fail, "the payments reader got the job
    instance's placement" / "scan returned" / "stream admitted", and "the attribution made no read ...".
  - `TestJobDeletedDuringAttributionIsNeverAServiceInstance`: 9/9 subtests fail, same assertions.
  - `TestTeamReaderSeesEveryServiceFamilyByOwner`: "payments scan of effective/service/: ... want exactly
    checkout's"; "payments read of effective/service/web/instances: HTTP 200, want 404"; watch "delivered ... admin".
  - `TestTeamReaderSeesInstanceFactsThroughTheirService`: scan of observed/instance/ returns web-b2, j1, orphan;
    "payments read of observed/instance/web-b2: HTTP 200, want 404"; watch "delivered put observed/instance/web-b2".
  - `TestJobInstanceNamedLikeAServiceIsHiddenFromTeams`: "payments read of the job instance's ...: HTTP 200, want
    404"; scan and watch return checkout-j1.
  - `TestInstanceWithoutReadableServiceIsHidden`: "payments read of placement/instance/orphan-o1: HTTP 200, want
    404"; "payments read of placement/instance/checkout-e1: HTTP 200"; "scan with observed/instance/ failing: HTTP
    200"; "watch delivered put placement/instance/checkout-e2".
  - `TestManualGCRemovesEachInstanceInOneTransaction`: "gc reported checkout-j1 deleted although its deletion
    failed"; "3 of 9 keys of checkout-j1 remain"; "after gc web-s1 keys remain: [network/allocation/web-s1]" (the
    api-server store role may not delete `network/allocation/`, so today's key-by-key delete of it is refused).
  - `TestManualGCSkipsInstanceChangedSinceScan`: both subtests "gc reported checkout-s2 deleted although it changed
    after the scan".
  - `TestManualGCCollectsOnlyTheExactInstancesKeys`: PASSES on base, as planned: `collectInstanceFactKeys`
    (api/handler_gc.go:194, :199) already matches the exact ID or ID + "/". Recorded as a guard.
  - `TestWatchInstanceFactsFollowOwnerChange`: "payments watch got checkout-a1's put = after written after checkout
    moved to frontend".
  - `TestInstanceAttributionLookupsWriteNoAuditEntries`: "payments scan of placement/instance/: keys [... web-b2],
    want checkout-a1's and not web-b2's". Its audit assertions pass on base (base makes no attribution lookups);
    the content assertion is what fails.
  - `TestTeamWatchStartupHasNoGap`: "payments stream delivered web-c9's put"; "the stream read no mapping snapshot
    before it subscribed".
  - `TestTeamWatchFollowsOwnedInstanceUntilDeleted`: "payments stream delivered web-b2's put" (both prefixes).
  - `TestTeamWatchEndsOnVisibilityLookupError`: 3/3 subtests "delivered put observed/instance/checkout-e5/service
    although its lookup failed"; "did not end after the lookup failed".
  - `TestForcedTeamWatchEndSendsCloseFrame`: 2/2 subtests "the payments stream did not end".
  - `cmd/cca/TestWatchReportsForcedTeamStreamEnd`: "exit 0 stderr \"\", want 1 and the reason".
  - `TestUnattributedFamiliesAreHiddenFromTeamReaders`: for all 10 prefixes "payments scan of ...: keys [...], want
    none", "payments read of ...: HTTP 200, want 404", "payments watch of ... delivered".
  - `TestTeamStatusShowsOnlyOwnedServicesData`: "payments networking [admin checkout web]"; "payments instances
    [checkout-a1 checkout-j1]"; "payments got 1 volumes and 1 cloud identities"; "node counts map[node-1:2 ...]";
    "checkout running count 2, want 1".
  - `TestTeamStatusNodeEntriesCarryOnlyAggregateHealth`: "payments node node-1 counts 2 instances, want 1". Its
    field-set assertion passes on base (NodeStatus holds only aggregate fields today); the count fails.
- [x] 1.2 The four kept scenarios still pass on the base commit (`TestTeamReaderSeesServicesItsTenantOwns`,
  `TestPlatformOwnedServiceVisibleOnlyAtClusterScope`, `TestWatchFollowsOwnerChange`,
  `TestTeamWatchEndsWhenEventsAreMissed`). Record the command and result.
  - `go test ./api -count=1 -run 'TestTeamReaderSeesServicesItsTenantOwns|TestPlatformOwnedServiceVisibleOnlyAtClusterScope|TestWatchFollowsOwnerChange|TestTeamWatchEndsWhenEventsAreMissed' -v`
    on base: 4 PASS, `ok` (in `handoff/m296/red_group1.txt`).
- [x] 1.3 Add an instance-family case to `api/state_visibility_benchmark_test.go`: a team scan of
  `placement/instance/` over the existing 500 services with 2 instances each.
  - Record `go test ./api -run '^$' -bench StateScanAsTeamReader -benchmem -count=5` on the base commit, both cases,
    in a scratchpad file, and name the file here.
  - Added `BenchmarkStateScanAsTeamReaderInstanceFamily` (shared seeding helper). Base numbers in
    `handoff/m296/bench.txt`: desired/service/ ~105 ms/op, 1.93 MB/op, 24,345 allocs/op; placement/instance/
    ~7.9 ms/op, 459 KB/op, 2,047 allocs/op.

## 2. Classification (tenant)

- [x] 2.1 D1: one allowlist table of attributable key families (service-keyed with their splitter, instance-keyed
  with their ID position) and one classifier over it.
  - `tenant/TestClassifyFactKeyFamilies` covers every family in the spec, cloud load-balancer keys (unattributed)
    and a made-up `observed/newarea/x` (unattributed).
  - The guard test `tenant/TestEveryReadableKeyFamilyIsClassifiedOnPurpose` checks every key builder and scan prefix
    in `types/` under a readable root: each is in the table or on the explicit hidden list.
  - Result: `tenant/fact_attribution.go` (`attributableKeyFamilies`, `classifyFactKey`); both tests in
    `tenant/fact_attribution_test.go` pass. The guard parses `types/*.go` (constants, `+`, `fmt.Sprintf`), renders
    ≥300 keys, and its hidden list is `hiddenKeyFamilyPrefixes` in the test file.
- [x] 2.2 D2: the single-instance check.
  - Its steps are: `Get` the mapping; run a compare-only `Transaction` (mapping at its mod revision, marker absent);
    on failure `Get` the marker; at most 3 attempts; all on the raw store.
  - `tenant/TestCompareOnlyTransactionWritesNothing` covers the memory store: no revision change, no event. The
    etcd store gets the same check if the store tests reach etcd.
  - The group 1 interleaving tests pass for the single-key path.
  - Result: `resolveInstanceAtOneRevision` in `tenant/instance_attribution.go`; `TestCompareOnlyTransactionWritesNothing`
    passes (memory store only: the unit tests do not reach etcd); the single-key interleaving subtests pass.
- [x] 2.3 D3: the table from `ScanWithRevision` of the markers (R1), then of the mappings. A mapping with
  `CreateRevision` ≤ R1 is classified from it, and a later one goes through D2.
  - `tenant/TestInstanceTableClassifiesOnlyMappingsCreatedByMarkerScan` passes.
  - The group 1 interleaving tests pass for the scan path.
  - Result: `scanInstanceAttributions`/`classifyScannedInstances`; the test and the scan subtests pass.
- [x] 2.4 `IsFactVisibleToTeams` uses the classifier and D2/D3, and returns lookup errors to its caller (D5) instead
  of a bare false. Update its doc comment and remove the "M296" note. Record `go test ./tenant -count=1`.
  - Result: signature `(bool, error)` with an `*InstanceAttributionMemo`; note removed. `go test ./tenant -count=1`
    → ok (97 tests and subtests pass, all 17 interleaving subtests among them).

## 3. State and watch (api)

- [x] 3.1 `handleState`: a single key uses D2 and answers 404 when hidden; a scan builds the D3 table when its prefix
  overlaps an instance family, and answers 500 when that fails. Group 1's state tests pass; record them.
  - Result: `TestTeamReaderSeesEveryServiceFamilyByOwner`, `TestTeamReaderSeesInstanceFactsThroughTheirService`,
    `TestUnattributedFamiliesAreHiddenFromTeamReaders`, `TestInstanceWithoutReadableServiceIsHidden` pass. The state
    and watch parts of `TestJobInstanceNamedLikeAServiceIsHiddenFromTeams` pass; its status part waits for group 4.
- [x] 3.2 `handleWatch` for a team reader, D4:
  - take the snapshot (owners when followed, markers, mappings);
  - open a direct store watch with `StartRevision` = the first snapshot revision + 1, not through the multiplexer.
    Cluster-scope streams keep the multiplexer;
  - keep each attribution until the stream has processed the revision that deletes the instance's
    `observed/instance/{id}` key.

  `api/TestTeamWatchStartupHasNoGap`, `api/TestTeamWatchFollowsOwnedInstanceUntilDeleted` and the stream path of the
  interleaving tests pass.
  - Result: `tenant.OpenTeamFactStream` (snapshot, then a direct `Watch` from the first snapshot revision + 1);
    `Server.openWatchStream` keeps the multiplexer for cluster scope. The named tests and the stream subtests pass.
- [x] 3.3 D5: a team stream that misses an event, hits compaction or fails a lookup sends the close frame with the
  reason "events may have been missed; reconnect", through the M216 frame path. `cca watch` prints it and exits
  non-zero. `api/TestForcedTeamWatchEndSendsCloseFrame`, `cmd/cca/TestWatchReportsForcedTeamStreamEnd` and
  `api/TestTeamWatchEndsOnVisibilityLookupError` pass.
  - Result: `streamClosedEventsMayBeMissed` sent by `endTeamWatchStream` through the shared `writeSSECloseFrame`
    (also used by `streamResponseWriter.writeCloseFrame`); an unexpected watch-channel close ends the same way. The
    three tests pass.
- [x] 3.4 `api/TestInstanceAttributionLookupsWriteNoAuditEntries` and the M230 audit and watch tests pass. Record
  `go test ./api ./cmd/cca -count=1`.
  - Result: `go test ./cmd/cca -count=1` → ok. `go test ./api -count=1` → only the group 4/5 tests fail
    (`TestTeamStatus*`, `TestManualGC*` except the a1/a10 guard, and the status part of
    `TestJobInstanceNamedLikeAServiceIsHiddenFromTeams`); these files stay uncommitted until their groups pass.
  - Test fixes during group 3 (my test bugs, re-recorded red on a 69b9a4f worktree in `red_group1.txt`): the watch
    rewrites in `TestTeamReaderSeesInstanceFactsThroughTheirService` and `TestJobInstanceNamedLikeAServiceIsHiddenFromTeams`
    no longer rewrite instance mappings (a rewrite moves the instance to another service).

## 4. Status (api/status.go)

- [x] 4.1 D6, for a team reader:
  - instances are service instances of owned services, classified from the snapshot by the group 2 rule;
  - networking and endpoints are filtered by visible service names;
  - volumes and cloud identities are nil;
  - node entries carry only the aggregate health fields.

  `api/TestTeamStatusShowsOnlyOwnedServicesData` and `api/TestTeamStatusNodeEntriesCarryOnlyAggregateHealth` pass,
  and the cluster-scope status tests pass unchanged. Record them.
  - Result: `loadStatusFactSnapshot` reads `derived/instance/` first with `ScanWithRevision` (R1);
    `filterOwnedServiceInstances` uses `tenant.NewInstanceAttributionMemoFromSnapshot` (D2 fallbacks on the
    unaudited `serviceOwnerStore`, a new `buildStatusFromStore` parameter); `restrictStatusToTeamServices` filters
    networking/endpoints and drops volumes/identities. `NodeStatus` already held only aggregate fields; its count
    now comes from the filtered list. Both tests and the status part of
    `TestJobInstanceNamedLikeAServiceIsHiddenFromTeams` pass; `go test ./api -run 'Status|Gate|Metrics' -race` → ok.
    The cluster tests pass unchanged; `scanFailingStore` gained a `ScanWithRevision` override (same failure rule),
    since `derived/instance/` is now read that way.

## 5. Manual GC (api/handler_gc.go)

- [x] 5.1 D7: each instance's keys are deleted in one `Transaction` that compares every scanned key at its scanned
  revision, as the runner does. A failed transaction leaves the instance whole, is logged, and is not counted as
  deleted.
  - `api/TestManualGCRemovesEachInstanceInOneTransaction`, `api/TestManualGCSkipsInstanceChangedSinceScan` and
    `api/TestManualGCCollectsOnlyTheExactInstancesKeys` pass.
  - `controllers/TestJobMarkerIsDeletedOnlyWithItsMapping` covers instance GC and `/api/gc`. Its source guard fails
    on a delete of the `job_owner` key, or of keys taken from a `derived/instance/` scan, that is outside those two
    paths or lacks the mapping delete in the same transaction or change group, whether a direct `Delete` or a
    transaction or group op. This narrowing is the user's decision A of 2026-12-08, recorded in design D7.
  - `tenant/garbage_collector.go:DeleteTenantResources` (user decision A, 2026-12-08, design D7):
    - it deletes each instance's keys in its own transaction, fenced on the scanned revisions;
    - on a conflict or error it leaves that instance whole, with no fallback to single deletes;
    - the guard gets no exception, and the existing owner-read deletion tests still pass;
    - `tenant/TestTenantGCDeletesEachInstanceInOneTransaction` covers it.
  - Record `go test ./api ./controllers ./tenant -count=1`.
  - Result:
    - **`/api/gc`:** `deleteInstanceFactsAtomically` (`api/handler_gc.go`) compares every scanned observed,
      derived and placement key and deletes the allocation and the node index unguarded. The three api tests pass.
      The api-server role gained delete on `network/allocation/` (`security/rbac.go`, for security-audit in 8.5).
    - **Shared helper:** both `/api/gc` and the tenant collector build their transaction with the shared
      `store.BuildFencedDeletion` (`store/fenced_deletion.go`).
    - **Tenant collector:** each instance goes with its `placement/instance/{id}` in one transaction fenced on the
      scanned revisions (`tenant/garbage_collector_instances.go:deleteInstanceAtomically`). On a conflict or error it
      logs, keeps the instance whole, does not count its keys, and never falls back to single deletes. Other
      resources are still deleted key by key, now counting only deleted keys.
    - **File move:** `discoverInstances` moved into the new file with the deletion. As a result
      `garbage_collector.go` no longer scans `derived/instance/`, which is the guard's file-level signal.
    - **Owner-read tests:** `TestOwnerReadErrorDeletesNothing` and the existing collector tests pass unchanged.
    - **`tenant/TestTenantGCDeletesEachInstanceInOneTransaction`:** red on base_wt (69b9a4f) in
      `handoff/m296/red_group5_tenant_gc.txt`. There the failed job transaction left 1 of 5 keys, the count was off
      by 1, instance keys were deleted by single `Delete`s, and the stale instance was removed. It now passes.
    - **`controllers/TestJobMarkerIsDeletedOnlyWithItsMapping`:** it has instance GC, manual GC, tenant GC and
      source-guard subtests, and the guard has no exception.
      - Allowed delete paths: instance GC's group and `BuildFencedDeletion`.
      - `BuildFencedDeletion` callers form a closed list.
      - Unclassified references to the marker key fail the guard.
      - Two computed-key deletes are reviewed as unable to reach `derived/instance/`: endpoint.go and
        rollout_facts.go.
    - **Guard red runs:** on a 69b9a4f worktree (`red_group5_marker.txt`) the manual GC and tenant GC subtests and
      the guard fail. A temporary violating probe file, since removed, failed the guard on the fixed code.
    - **Gates:** `go test ./api ./controllers ./tenant ./store -count=1` → ok. Lint is clean with both tags.

## 6. Docs and graphs

- [x] 6.1 Update the docs:
  - `design/multi-tenancy.md`, "Multi-Tenant Visibility": a row per family as decided, linking the
    `service-ownership` spec.
  - Flow 25: what must hold, and what must not happen, for team visibility per family, the same-revision instance
    rule, the gap-free team watch and the close frame.
  - `design/graphs/AUTHZ_GRAPH.md`: the classifier, D2/D3, the team stream's snapshot and direct watch, and the
    close frame.
  - The store graph, if it names `/api/gc`'s deletes: the per-instance transaction.
  - Wherever `cca images` is documented for team readers: say it shows them nothing.

  `go test ./... -run 'TestDocCrossCheck' -count=1` passes; record it.
  - Result: `design/multi-tenancy.md` ("Fact families for a team reader", linking the spec), Flow 25 (the M296
    bullet with the same-revision rule, gap-free watch, close frame, status and `/api/gc`, plus three "must not"
    lines), `AUTHZ_GRAPH.md` (classifier, D2/D3, team stream snapshot and direct watch, close frame, `/api/gc`
    transaction: the node index `placement/node/{node}/{id}` is deleted unguarded like the allocation),
    `SERVICE_KEY_GRAPH.md` tenant and api rows, `cli-reference.md` (`cca images` shows a team reader nothing). No
    other graph names `/api/gc`'s deletes. `go test ./... -run 'TestDocCrossCheck' -count=1` → ok.
- [x] 6.2 Make the M296 row's changelog text in `milestones.md` match the delivered behaviour, with no claim beyond
  the spec.
  - Result: the M296 row describes the attribution rule, hidden families, the forced watch end, the team status
    and `cca gc instances` atomicity.

## 7. Replay case

- [x] 7.1 Add a case to `test/e2e/adversarial/cases.yml` for a team-scoped identity (check the `adv-reader` grants
  first; if it has none, add one):
  - it gets its own service's instance facts and none of another team's;
  - `/api/state?prefix=observed/node/` and `event/` return no facts;
  - `cca images` lists no images.

  Keep each key within 50 characters (M230's 12.5 lesson). Run it on the deploy cluster as `bojan` through
  `ssh bojan@localhost` and record the result.
  - Written, not run (the main session runs it): case `team-reader-sees-only-owned-facts`. `adv-reader` holds
    `api-reader` at cluster scope, so the case creates `adv-teamread` (team payments, `workload.read` at
    `team/payments`; added to `cleanup_identities` in run.sh). A `cca watch observed/instance/` stream across the
    apply must show `adv-tv-pay` and not `adv-tv-front`. A 20 s `cca watch event/` must deliver no `event/` key.
    `cca images list` must find no nodes (it reads `/api/state?prefix=observed/node/`), with the admin's
    `images list` as the positive control. `cca status` must list `adv-tv-pay` and not `adv-tv-front`. Cleanup
    applies `instances 0` and deletes the user. `run_selftest.sh` passes and `bash -n run.sh` is clean.
  - Event check, revised 2026-12-08 at the coordinator's request:
    - Three streams run over the same window, which includes the apply: the team reader's instance watch, the
      team reader's `watch event/`, and the cluster-scope admin's `watch event/`.
    - The admin's watch must deliver at least one `"key":"event/` line, otherwise the case fails. The team
      reader's watch must deliver none.
    - `run.sh` now starts every `stream:` entry at once and asserts each one; before, it ran only `stream[0]`. An
      `adv-admin` stream uses the local token.
    - A stubbed `vmherd` smoke run of the two functions passed. `run_selftest.sh` passes.
  - **Result:** the first testbed run failed on a test bug (vmherd's exit 1, see 8.6), fixed in bdeb222. Alone on
    the deploy cluster: 7 passed (`handoff/m296/replay_7_1_fixed_case.md`). In full run 48317212593 on 92ef56e:
    7 of 7 `team-reader-sees-only-owned-facts` checks passed.

## 8. Closing (main session, except 8.1-8.2)

- [x] 8.1 Run `gofmt -l .` (empty) and `golangci-lint run ./...` with the default and `cloudprovider` tags. Record
  both.
  - Main session, on e28dca3 (2026-12-08): `gofmt -l .` printed nothing; `golangci-lint run ./...` and
    `golangci-lint run --build-tags cloudprovider ./...` both reported 0 issues.
- [x] 8.2 Run `go test ./... -count=1` and record the result; M293's known timeout is recorded, not rerun. Repeat
  1.3's benchmark on the final commit, put it beside the base numbers in the same scratchpad file, and record the
  change here.
  - Main session, on e28dca3: `go test ./... -count=1` exit 0. 20 packages ok, 2 without tests (chaos, infra),
    none failed; M293 did not occur.
  - Benchmark, 5 runs each: `handoff/m296/bench.txt` (base 69b9a4f) and `handoff/m296/bench_final_e28dca3.txt`.
    - The `desired/service/` team scan is unchanged: about 105 ms, 1.9 MB and 24.3k allocs per op.
    - The `placement/instance/` team scan (500 services × 2 instances) went from 7.9 ms, 459 KB and 2.0k allocs
      to about 55 ms, 742 KB and 6.3k allocs. The base number didn't filter instance facts at all.
    - The cause is not profiled; it is left to review 8.5, which judges it against design.md's benchmark
      trade-off.
  - Push runs on c09bec9 (groups 1-4, 5.1 not yet fixed), all success: Test 48056685313, E2E 48056684880, Security
    48056684896, Authentication 48056684842, CodeQL 48056685010, Trivy 48056685105. These are iteration runs,
    not 8.4.
- [x] 8.3 By hand on the deploy cluster, with a `team/payments` reader token and a cluster-scope token:
  - every family in the spec through `/api/state` and `/api/watch`;
  - `/api/status`;
  - `cca images`, and `cca exec` into an owned instance;
  - a team watch across a server-side forced end, showing the close frame;
  - the etcd watcher count with three team streams open.

  The results go to a scratchpad file named here.
  - **Done 2026-12-09**, on the deploy cluster from run 48293284141 (same product code as bdeb222). Results:
    `handoff/m296/by_hand_8_3.md`, with the scripts and analyses beside it.
    - **State:** pass 1 had 48 team keys and pass 2 had 68, with 0 not attributable to payments and 0 payments keys
      missing. Pass 2 included the endpoint, VIP, telemetry and placement families. `event/` returned nothing to
      the team.
    - **Watch:** nine team watches across a scale change delivered 17 keys, all payments'. The `event/` watch got
      nothing. m296-front's new instance appeared only in the cluster reader's watch.
    - **Status:** only payments services and instances. Node entries have exactly D6's fields, with the team's own
      counts (0/1/0 against the cluster reader's 9/5/4).
    - **`cca images`:** the team gets "no nodes with debug API found"; the admin lists images.
    - **`cca exec`:** the team is refused at cluster scope (api/node_debug_proxy.go:67, pre-existing). The admin's
      exec into a running m296-pay instance exits 0.
    - **Forced end:** revoking the grant ended the raw stream with `event: closed` `{"reason":"access changed"}`
      and `cca watch` with "stream ended by the server: access changed", exit 1, 27 s after the revoke.
    - **etcd watchers:** 143 before, 146 with three team streams, 143 after.
    - **Limit:** no `network/allocation/` facts existed for the test instances.
- [x] 8.4 The push E2E run after the change passes. Record the run ID.
  - E2E Cluster Test 48293242714 on 8a49de3 (the last code change is bed40fa): success. Test, Security Tests, CodeQL
    and Trivy on 8a49de3 also succeeded.
- [x] 8.5 Independent review round 1: `code-reviewer` (with its Codex adversarial review), `security-audit` (an
  authorization change) and the patterns review against `design/Anti-pattern.md`.
  - The reviewers run group 1's tests on the base commit and confirm they fail there.
  - Each finding is verified in the code and recorded here as fixed or rejected, with one line of reasoning.
  - Stop for the user's go after the round (at most 2 rounds).
  - **Round 1 (2026-12-08, on de07c61).** Reports are `handoff/m296/review1_{code,security,patterns}.md`. Every
    finding below was checked in the code by the main session; the decision on each is pending the user's go.
    - **Correctness (code-reviewer), Medium: instance ID reuse.**
      - Stateful IDs are `{service}-{n}` (controllers/instance.go:460) and job IDs are `{job}-{n}`
        (controllers/job.go:139). This is M211's known bug.
      - An open team stream keeps its first attribution of `checkout-0` (tenant/instance_attribution.go:169-207).
        So after a job named `checkout` reuses the ID, the payments stream delivers the job's placement, allocation
        and telemetry. The probe showed it: scratchpad `probe_reuse_out.txt`.
      - This breaks the spec scenario "A job named like a service is not that service's instance" on
        `/api/watch`. It is my design error: the design Context assumed "Instance IDs are not reused".
    - **Security (security-audit), Medium: write budget.** The D2 compare-only `Transaction` is charged to the
      shared etcd write limiter (store/etcd.go:379; 500/s, burst 1000). Controllers write through the same store
      (cmd/cca/command_server.go:319, :653). So team watches or single-key reads can starve controller commits.
      The reviewer's overlay tests show it.
    - **Patterns F1, Medium: blind spots in the closed-world guard.**
      - It doesn't see the `controllers.DeleteChange(key)` helper (controllers/sdk.go:163, 3 production callers).
      - Its "scans `derived/instance/`" signal is per file, and `deleteResourceKeys` sits in a file without the
        scan since efe1197.
      - The probes passed the guard both ways. The code-reviewer saw the same and did not admit it, because no
        production path deletes the marker today.
    - **Patterns F2, Medium: an instance's key set is defined three times.** instance GC, `/api/gc` and the
      collector each define it, and they disagree: the collector also leaves `observed/instance/{id}` (verified at
      tenant/garbage_collector_instances.go:35). `/api/gc` and the collector also have near-copies of the
      fenced-deletion wrapper, which M296 introduced.
    - **Checked and not findings:**
      - D2, D3, D5 and D7 are implemented as designed. The mutation tests were caught.
      - Cluster readers and the multiplexer show no regression.
      - The unguarded node-index delete is harmless: the scheduler writes it in a group with the fenced
        placement.
      - The 55 ms benchmark is a memory-store trie artifact (store/trie.go:106).
      - The group 1 tests fail on 69b9a4f (the code-reviewer reran them in base_wt).
    - **Discarded:**
      - Two Codex findings: the startup gap (the watch replays from R1+1) and the unguarded allocation and node
        index (decided in D7).
      - An own instance deleted between the two startup scans: fail-closed, and a client can't tell it from a
        deletion before the stream started.
      - Error texts naming another tenant's instance ID: Low, suppressed.
    - **Outside the diff, both checked:**
      - The endpoint controller doesn't skip job instances (controllers/endpoint.go:107-150).
      - Secret delivery reads the mapping before the marker (security/secret_delivery.go:156-168), the order D2
        rejected.
      - Both are consequences of M211's bare-name workload identity.
    - **Fixed in groups 9-10** (d485aad, bd666a9, 7efc69a). Each round 1 finding has a test recorded red on
      6e07f0e and green on 7efc69a (handoff/m296/red_group9_10.txt).
  - **Round 2 (2026-12-08, on 7efc69a, scope 6e07f0e..7efc69a).** Reports are
    `handoff/m296/review2_{code,security,patterns}.md`.
    - **Correctness (code-reviewer + Codex): APPROVE, no findings.**
      - All four round 1 findings closed, with red then green rerun in `r2_red_wt` (6e07f0e):
        - the ID-reuse test fails there with close reason "";
        - the deleters test fails because the collector left 3 keys;
        - the limiter tests fail as rate-limited;
        - the guard tests don't build there.
      - The implementer's four deviations were judged acceptable. Changing web-b2's rewrite to "web" doesn't weaken
        the test: under D9 a moved mapping ends the stream.
    - **Security (security-audit): no Critical, High or Medium.**
      - The round 1 write-budget finding is closed (store/etcd.go:379-383).
      - Not admitted:
        - D9 doubles the per-put reads, measured at 2 extra Gets per instance put per stream: an existing per-event
          cost, doubled;
        - memo growth (186 B per instance ID). A long-lived stream needs an mTLS principal, which is always `node:<CN>`
          (security/authn_mtls.go:44, verified), so it needs an operator to grant a node team scope. OIDC streams
          end at token expiry, and local tokens are capped at 1 h.
      - D11 bypass, D12, and the 9.2/9.3 classification all checked sound.
    - **Patterns: REQUEST CHANGES, two Medium.** F1 and F2 from round 1 are closed.
      - **P1:** a team stream's `recheckedAtRevision` and `attributionByInstance` drop an entry only on the delete
        of `observed/instance/{id}` (tenant/instance_attribution.go:139,158-174). On other prefixes they grow for
        the stream's life. Verified; it is a resource-use rule, with no correctness effect, and the security audit
        did not admit its trigger.
      - **P2:** the job-marker key parsing is in 4 places (types/guarded_store.go:73-85,
        tenant/instance_attribution.go:35,101, and controllers/failure.go:178 and job.go:261 as raw strings).
        Verified.
      - **Lower items:**
        - the canary matrix doesn't fail when a classified route is removed, and its `event/` check has no positive
          assertion;
        - the wiring test doesn't exercise `executeServerCommand`'s call of `createGuardedServerStore`;
        - `ErrInstanceChangedSinceScan` and `ErrInstanceTooLargeToDelete` are exported but never checked, and the
          log levels changed;
        - the `TransactionOperationLimit` doc should say it counts compares too.
    - Decisions on P1, P2 and the lower items are pending the user's go. This was the last allowed round.
    - **Closed (user decisions 2026-12-08):** P1 fixed by D13 (A′), P2 by D14, and the lower items by D15 (group
      11). Then came the user-approved narrow review of that diff, with its M1 fix and the re-review (11.5-11.7).
- [x] 8.6 A full Deploy Testbed run on the final commit: the job summary says `full run`, and the replay includes
  7.1's case. Record the run ID.
  - **Run 48293284141 on 8a49de3: failed, a test bug in 7.1's case.**
    - The deploy and every check group passed. Only `team-reader-sees-only-owned-facts` failed: "expected exit 124,
      got 1" for all three streams.
    - Cause: each stream runs under `timeout` on the VM, and `vmherd ssh` reports the remote 124 as its own exit 1,
      printing "Error: exit status 124". The case was written without a run on the testbed (the selftest stubs
      vmherd). Because the exit check failed first, the streams' content checks never ran.
    - The case's steps passed: the team reader's `images list` found no nodes, the admin's listed nodes, and the
      team's `cca status` showed adv-tv-pay and not adv-tv-front.
    - Fix: each stream expects exit 1 plus "exit status 124", so a stream still has to live until the timeout. The
      run.sh comment now says this.
    - Run alone on the deploy cluster as bojan (`run.sh --env deploy --case team-reader-sees-only-owned-facts`):
      7 passed, 0 failed. Transcript: `handoff/m296/replay_7_1_fixed_case.md`.
    - A new full run is needed on the fixed commit.
  - **Run 48317212593 on 92ef56e (2026-12-09): success, the closing run.**
    - Summary inputs: `RUN_KIND: full`; workloads airflow, whoami, whoami-multiport and gate-tls; no skipped check
      group; replay of all cases. Deploy and replay outcomes: both success.
    - The deploy's checks passed ("All checks passed", stability 16/16 instances).
    - Replay: 44 passed, 0 failed, 0 skipped, including all 7 checks of `team-reader-sees-only-owned-facts`.
    - The last code change is bed40fa; later commits change only the replay case and the records.

## 9. Secrets in status, canary matrix, user-facing docs (user decisions 2026-12-08)

Added after review round 1 had started. These tasks are built together with the round 1 fixes and checked in
review round 2.

- [x] 9.1 Failing tests first: `api/TestTeamStatusListsOnlyOwnedServicesSecrets` and
  `api/TestTeamReaderCanaryMatrixOverEveryRoute` (design D8).
  - Record each red on the commit before 9.2, with its failing assertion. The matrix fails at least on the secret
    names in `/api/status`; record every route it catches.
  - Red on 6e07f0e (`handoff/m296/red_group9_10.txt`):
    - **Secrets test:** "payments secrets [front-key ops-token pay-db unused], want exactly pay-db granted to
      [checkout]".
    - **Matrix:** "GET /api/status answered 200 with canaries [cnry-front cnry-plat]", with the same for
      `/api/status?all=true`. Both leaks are only the secret names `cnry-front-secret` and `cnry-plat-secret`.
  - The matrix caught no other route. All 39 routes registered in server.go are classified:
    - team-visible: `/api/state`, `/api/watch`, `/api/status`;
    - cluster-only (401/403 for GET, POST, PUT and DELETE): 29 routes, `/api/audit` among them, since a
      team-scoped grant is refused there;
    - public, with the body checked: the 7 allowlisted routes.
  - **How the matrix runs:**
    - Every readable root is checked through `/api/state` and `/api/watch` while the fixtures change.
    - `/api/events/stream` and the audit follow are opened in the same window.
    - Payments canaries must appear on every team-visible read except `derived/` and `event/`.
  - **Two corrections to the new test**, made before the red was recorded:
    - `/api/gate-key` is PUT-only, so all four methods are probed.
    - A refused single key echoes the reader's own key in its 404, so that text is not counted as a leak.
  - **Wiring:** the matrix server reads the raw store, so the `secrets/` scan succeeds. In production the api-server
    role has no `secrets/` rule and the section is empty.
- [x] 9.2 `collectSecretStatus` for a team reader lists only secrets granted to a visible service, each with only
  its visible grantees (design D6). `api/TestTeamStatusListsOnlyOwnedServicesSecrets` passes.
  - Result: `restrictStatusToTeamServices` (api/status.go) drops a secret whose grantees, already only visible
    services, are empty. The test passes.
- [x] 9.3 The canary matrix passes. Any other route it catches is fixed here if it is a read of team-visible data.
  Otherwise it is recorded and goes to the user before anything changes.
  - Result: it passes after 9.2. It caught nothing else, so nothing goes to the user.
- [x] 9.4 User-facing docs:
  - the visibility table in `website/guides/multi-tenancy.md` and the summary table in `design/multi-tenancy.md`
    match the decided behaviour (volumes, network policies, events and node images hidden; secrets limited to the
    team's own services);
  - `website/guides/kubernetes-migration.md:228` no longer says tenants use `team/service` names.
  - Done in the main session, 2026-12-08:
    - Both tables now list, per kind of data, what a `team/<tenant>` reader and a cluster-scope reader get.
    - The secrets row says how it really works: `/api/secret` needs `secret.metadata.read` at cluster scope, and
      the status section is empty in production.
    - The audit row: a team-scoped grant is refused, and a non-admin in a team gets its team's entries.
    - The guide also mentions platform-owned services and the watch close frame.
  - `go test ./... -run TestDocCrossCheck -count=1` passes (api, integration); `openspec validate --strict` is
    valid.
- [x] 9.5 Repeat 8.1 and 8.2 (lint, `go test ./... -count=1`, the benchmark) on the final commit and record them
  beside the first results.
  - Result on bd666a9 (groups 9 and 10):
    - `gofmt -l .` empty; `golangci-lint run ./...` 0 issues, also with `--build-tags cloudprovider`.
    - `go test ./... -count=1` exit 0: 20 packages ok, none failed; output in `handoff/m296/full_tests_bd666a9.txt`.
    - Benchmark (3 runs, `handoff/m296/bench.txt`), roughly unchanged from e28dca3:
      - `desired/service/`: 102-112 ms/op, 1.91-1.94 MB/op, 24.3k allocs/op;
      - `placement/instance/`: 53-55 ms/op, 738-760 KB/op, 6.3k allocs/op.
    - D9's re-check runs only on stream puts, so the scan benchmark doesn't measure it.

## 10. Review round 1 fixes (user decision 2026-12-08: findings 1, 2, 3A, 4; design D9-D12)

Built together with group 9. Each finding is closed with a test recorded failing on 598067a (or on de07c61 for a
probe-based case) and passing after the fix. Round 2 checks this (user: "all four findings explicitly closed").

- [x] 10.1 Failing tests first, each recorded red with its failing assertion:
  - `api/TestTeamWatchHidesJobThatReusesAnInstanceID`: the exact order in D9, plus the case where the stateful
    instance was deleted first;
  - `store/TestCompareOnlyTransactionSkipsWriteLimiter` and `store/TestWriteTransactionsStayRateLimited`. The
    second may pass on base; record it as a guard;
  - `types/TestGuardedStoreRefusesMarkerDeleteWithoutMapping` and `cmd/cca/TestServerStoreIsGuarded`;
  - `integration/TestInstanceDeletersRemoveTheSameKeys`.
  - Red on 6e07f0e, whose code matches de07c61. Full output is in `handoff/m296/red_group9_10.txt`.
    - **Finding 1:** in both cases each of the placement, allocation and telemetry streams delivered the job's
      value, for example "stream placement/instance/ delivered the job instance's placement/instance/checkout-0=job-node".
      None ended with the frame: "ended with close reason "", want "visibility changed; reconnect"".
    - **Finding 2:** "compare-only transaction with an exhausted limiter: succeeded false, error store write rate
      limited, commits 0". `TestWriteTransactionsStayRateLimited` passes on base, as a guard.
      - The tests run `EtcdStore` over a client whose KV answers transactions in-process (`answeringKV`), so no
        etcd is needed.
    - **Finding 3A:** both tests fail to build on base: `undefined: ErrJobMarkerDeleteWithoutMapping` and
      `undefined: createGuardedServerStore`.
      - The original failure is shown by a probe on the de07c61 worktree, a temporary file since removed. The server
        store deleted a job marker alone, both by a direct `Delete` and in a transaction built with
        `controllers.DeleteChange` (the helper the source scan missed).
    - **Finding 4:** "tenant collector left a1 keys [network/allocation/a1 observed/instance/a1
      placement/node/node-1/a1]". On base, instance GC and `/api/gc` already selected the same keys.
- [x] 10.2 D9: a team stream re-runs D2 for an instance before forwarding a put, once per instance per revision.
  - A changed answer ends the stream with the close frame and the reason "visibility changed; reconnect"; nothing
    more is forwarded and the marker is never forwarded.
  - Deletes are judged from the cache.
  - `api/TestTeamWatchHidesJobThatReusesAnInstanceID` and the earlier watch tests pass.
  - Result:
    - **Re-check:** `TeamStreamFilter.AdmitEvent` calls `InstanceAttributionMemo.recheckInstance` before judging a
      put of an instance-keyed fact. A found answer that differs from the cache returns
      `ErrTeamStreamVisibilityChanged`. A missing mapping keeps the cached answer.
    - **Close frame:** `endTeamWatchStream` sends `streamClosedVisibilityChanged`. The marker is never forwarded
      (`types.JobMarkerInstanceID`).
    - **Earlier watch test, adjusted:** `TestTeamWatchFollowsOwnedInstanceUntilDeleted` rewrote web-b2's mapping
      to "changed", which moves the instance to another service. Under D9 that move rightly ends the stream. The
      rewrite now keeps the mapping's value "web"; every check stays.
    - The `api`, `tenant` and `cmd/cca` tests pass, and the watch, stream and interleaving tests pass with `-race`.
- [x] 10.3 D10: `EtcdStore.Transaction` skips the write limiter only when both branches are empty. The two store tests
  pass.
  - Result: store/etcd.go `Transaction`; both tests pass.
- [x] 10.4 D11: the guarded-store decorator, in `types` unless layering forbids it (record the reason if so).
  - Wire it at `cmd/cca/command_server.go:319` before any consumer gets the store.
  - Remove the AST source scan from `controllers/job_marker_deletion_test.go` and keep its behavioural subtests.
  - The decorator and wiring tests pass.
  - Result:
    - **Decorator:** `types.NewJobMarkerGuardedStore` (types/guarded_store.go) refuses with
      `ErrJobMarkerDeleteWithoutMapping`.
    - **Wiring:** `executeServerCommand` gets its only store from `createGuardedServerStore`. That covers every
      use of `factStore` downstream: controllers, the authorized store's inner store, the event log, the secret
      store, and `attachAPIServerLookupStores` (owner/attribution lookups, the audit store, the multiplexer).
    - **Wiring test:** `TestServerStoreIsGuarded` checks that the server store refuses a direct marker delete,
      and, by pointer identity, that the authorized store's inner store and the API server's `serviceOwnerStore`
      and `auditStore` are that guarded store.
    - **Behavioural subtests:** the source scan and its tables are gone. `/api/gc` and the collector now run over
      the guarded store.
- [x] 10.5 D12: one instance key selector for all three deleters, and one fenced deletion for `/api/gc` and the
  collector; an instance over the transaction limit is left whole.
  - `integration/TestInstanceDeletersRemoveTheSameKeys` and the GC tests pass.
  - Update M299's phase text: the collector's missing keys are fixed by M296, and only wire-or-remove remains.
  - Result:
    - **Selector:** `types.SelectInstanceKeys`. Instance GC (still one change group), `/api/gc` and
      `deleteInstanceAtomically` all use it; `types.DeleteInstanceFenced` is the shared fenced deletion.
    - **Oversize:** an instance over `store.TransactionOperationLimit` is refused before sending.
    - **Collector root key:** it now scans the `observed/instance/{id}` root.
    - **Dead code removed:** `parsePlacementFacts`, `collectInstanceFactKeys`, `gcInstanceKeys`,
      `deleteInstanceFactsAtomically` and `parseGCPlacementMap`. `TestGCInstanceKeysIncludeNetworkAllocation`
      and `TestGCDeletesNetworkAllocationWithInstance` call the new signatures.
    - **M299:** its phase text is updated.
- [x] 10.6 Graphs: update AUTHZ_GRAPH (D9, D11), the store graph (D10) and INSTANCE_LIFECYCLE_GRAPH (D12).
  - Result: AUTHZ_GRAPH covers the re-check, the close reasons, the guard and its wiring, and the GC selector. The
    store write limiter is in CALL_GRAPH (it has no separate store graph). INSTANCE_LIFECYCLE_GRAPH section 8 has
    the selector and the shared fenced deletion.

## 11. Review round 2 fixes (user decision 2026-12-08: P1 option A, P2, smaller items; design D13-D15)

Failing tests first wherever behaviour changes, each recorded red with its failing assertion on 7e6322a.

- [x] 11.1 D13 (A′, revision-consistent; user 2026-12-08): bound the team stream's instance caches. Failing tests
  first. A test that passes on 7e6322a is recorded as a guard and shown red against the variant it rules out:
  - **Bounded:** a `placement/` stream over thousands of short-lived instances, each deleted whole, keeps a bounded
    attribution cache and a re-check memo holding only the current revision. Red on 7e6322a.
  - **Scale-down:** on a "" stream, the agent's order is `state=stopped`, then the allocation delete, then the GC
    transaction. Every delete of the GC transaction reaches the team. This is a guard; show it red against A as
    first written.
  - **Revision backlog (required evidence):** with the stream's events held back, commit R1 (the allocation delete
    while the instance is alive) and then R2 (the whole tree, mapping included). Only then let the stream process
    R1 and R2. Every R2 delete reaches the team under the cached association. Show it red against a latest-state
    check.
  - **Mapping alone:** deleting only the mapping keeps the association, and the later deletion of the rest is
    delivered.
  - **After a drop:** the instance's next event goes through D2. For example, a job reusing the ID after the drop
    is hidden.
  - **Narrow prefix:** a `network/allocation/` stream keeps the entry after the allocation delete (the accepted
    residual).
  - Result: tenant/instance_attribution.go: `streamRevisionState` (re-check memo, deletion candidates and deleted
    mappings of the current revision only); `advanceStreamRevision` (called first by `AdmitEvent`) finishes R on the
    first event of a later revision: `queueDropsOfDeletedInstances` reads each cached candidate's exact mapping key
    with ScanWithRevision at S ≥ R (skipped when the stream saw the mapping deleted in R), keeps it when present,
    else queues the drop at S; `dropInstancesSettledBefore` applies it once every event ≤ S was processed; a read
    error ends the stream, nothing evicted. `observeInstanceKeyDeletion` replaces the root-only forget; the mapping
    alone is never a candidate. Tests in tenant/team_stream_cache_bound_test.go:
    Bounded (TestTeamStreamCacheStaysBoundedOverShortLivedInstances) red on 7e6322a: "the attribution cache grew to
    2000 entries over 2000 short-lived instances, want at most 3", "the re-check memo grew to 2000 instances".
    After a drop (TestTeamStreamResolvesInstanceAfterDropThroughD2) red on 7e6322a: "the stream ended: an
    instance's visibility changed: instance checkout-b1". Guards (pass on 7e6322a), each red against its variant by
    a reverted temporary edit: Scale-down (TestTeamStreamDeliversScaleDownGarbageCollection) and Narrow prefix
    (TestTeamStreamOnNarrowPrefixKeepsEntryAfterAllocationRelease) red against A as first written ("hid the delete
    of observed/instance/checkout-b1 ...", "the network/allocation/ stream dropped checkout-b1"); Revision backlog
    (TestTeamStreamDeliversDeletesOfARevisionBacklog) red against a latest-state drop at once (every R2 delete
    "hid"; also red against A); Mapping alone (TestTeamStreamKeepsAssociationAfterMappingDeleteAlone) red with the
    mapping delete made a candidate. `go test -race ./tenant ./api -count=1` ok; the stream and interleaving tests
    `-race -count=3` ok.
- [x] 11.2 D14: one job-marker parser in `types/keys_job.go`, used in all four places; `tenant`'s
  `jobMarkerFieldPath` and the raw `"job_owner"` literals are gone.
  Result: `types.JobOwnerField` and `types.JobMarkerInstanceID` moved to types/keys_job.go; used by the guarded
  store, tenant classifyScannedInstances (jobMarkerFieldPath deleted), the team stream filter, controllers/failure.go
  and controllers/job.go. No `"job_owner"` literal left in production Go (grep). No behaviour change: the existing
  tests pass unchanged (`go test -race ./api ./tenant ./types ./store ./controllers ./cmd/cca ./integration` ok).
  AUTHZ_GRAPH names the parser's location.
- [x] 11.3 D15: the canary matrix fails in both directions and has an `event/` positive control; the wiring test
  runs the production setup; the two exported errors are checked with `errors.Is` (established log levels) or
  unexported; the `TransactionOperationLimit` comment is corrected.
  Result: (a) canary matrix: assertEveryClassifiedRouteIsRegistered; red with a bogus classified route: "route
  /api/bogus-removed-route is classified in canaryRouteClassification but not registered in server.go" (removed).
  (b) event/ positive control: a cluster-scope workload.read reader sees the payments event through
  /api/state?prefix=event/, /api/watch?prefix=event/ and /api/events/stream; red with the event fixtures renamed
  ("... as the cluster reader answered 200 without event/cnry-pay-event", "stream /api/events/stream did not send
  the cluster reader the payments event"; reverted). (c) wiring: buildServerStoreComponents (store, authorization
  layer, audit log, event log) is called by executeServerCommand and the test; red with the guard skipped ("the
  server store deleted a job marker alone (error <nil>); it is not guarded") and with the event log on another
  store ("the event log does not hold the guarded server store"); both reverted. (d) ErrInstanceChangedSinceScan
  checked with errors.Is: Info "skipped" in /api/gc (deleteGCInstanceFenced, other failures Warn, as c09bec9) and
  the tenant collector (other failures Error, as 69b9a4f); errInstanceTooLargeToDelete unexported (no caller
  treats it apart from other failures). TestManualGCLogsEachFailureKindAtItsLevel red with the old single level
  ('logged at "WARN", want "INFO"'); TestTenantGCLogsEachFailureKindAtItsLevel red on d9beaf5 ('logged at
  "ERROR", want "INFO"'). (e) TransactionOperationLimit comment corrected. gofmt -l empty; golangci-lint 0 issues
  (default and cloudprovider).
- [x] 11.4 Update AUTHZ_GRAPH for D13 and D14; repeat 8.1 and 8.2 (lint with both tags, `go test ./... -count=1`) on
  the final commit.
  Result: AUTHZ_GRAPH's instance attribution and team stream sections show the D13 path (observeInstanceKeyDeletion,
  advanceStreamRevision → queueDropsOfDeletedInstances / queueInstanceDrop / dropInstancesSettledBefore, the
  accepted residual) and the moved line numbers; D14 was already there (98e2d21). On the 11.1 tree (the commit adds
  only this record): `gofmt -l .` empty; `golangci-lint run ./...` and `--build-tags cloudprovider` 0 issues;
  `go test ./... -count=1` exit 0, no FAIL.
- [x] 11.5 Narrow `code-reviewer` pass on the 11.x diff only (user exception to the round limit, 2026-12-08). Record
  its result here.
  - **Result (2026-12-09, 7e6322a..88e0e34, with Codex):** REQUEST CHANGES, one Medium. Full review:
    `handoff/m296/review_r2fix_narrow.md`.
  - **M1 (Medium, confirmed):** tenant/instance_attribution.go:285 `dropInstancesSettledBefore` stops at the first
    queued drop whose revision is not yet processed. Drops can be queued out of revision order, so a correct
    earlier drop waits behind a later one.
    - **The case:** a lagging stream finishes R1, X's readiness delete, after S. By S, X was deleted whole at R2,
      a job reused X's ID at T1, and `/api/gc` deleted the job at T2. So (X, S) is queued first and (X, R2) waits
      behind it.
    - **Impact:** X stays cached through T1..T2. D9 keeps the cached answer when a re-check finds no mapping, so
      the payments stream forwards the job's facts. 7e6322a dropped X after R2 and hid them.
    - **Reproduced:** the reviewer's `handoff/m296/review_r2fix_repro/zz_review_repro_test.go` fails on 88e0e34
      (both tests: "forwarded the job's puts [...]"). I ran it in a scratch worktree, since removed. It passes on
      7e6322a according to the reviewer.
    - **My earlier claim was wrong.** I answered the stop-time check by saying an out-of-order drop "only keeps an
      entry longer", which is safe. It is not safe, because of D9's rule.
  - **Not admitted, recorded:**
    - No test covers a failed mapping read in `queueDropsOfDeletedInstances`. The behaviour is correct (reviewer's
      scratch test), but a mutation that swallows the error passes ./tenant and ./api.
    - Under the same lag, 7e6322a already leaked a reusing job's facts on narrow prefixes (`placement/`) and on a
      live-ID collision. That comes from D9's rule and M211, outside this diff.
  - **Confirmed OK:**
    - D13 apart from M1: drops only after S, a mapping delete alone is never a candidate, deterministic order.
    - D14: one parser, no literal left.
    - D15 in full.
    - The red records on 7e6322a and the variant records match.
  - Waiting for the user's go on the fix.
  - **User decision 2026-12-09:** fix M1, then one short re-review by the same reviewer, limited to the queue-order
    fix and its tests (11.6, 11.7). No third full round; nothing approved earlier is reopened. The two pre-existing
    cases go to M211's checklist.
- [x] 11.6 M1 fix (design D13 "Drop order"): examine every queued drop and apply each settled one. Each instance is
  dropped at the earliest revision at which its mapping is confirmed absent. A failed lookup drops nothing and ends
  the stream with its reason. The drop is applied before any event of a later revision is judged. Tests:
  - the reviewer's two repro tests as regression tests (red on 88e0e34, green after);
  - a failed mapping read ends the stream, drops nothing and reports the reason (shown red with the error swallowed);
  - the six D13 tests and the api team-watch tests still pass.

  Repeat lint with both tags and `go test ./... -count=1`.
  Result: tenant/instance_attribution.go: the FIFO queue and its supersede map are replaced by one map,
  `dropRevisionByInstance` (instance → earliest confirmed-absent revision: its own seen mapping delete or a read's
  S). `queueInstanceDrop` keeps the minimum; `dropInstancesSettledBefore` examines every entry and applies each
  below the revision of the event about to be judged (O(queued drops), one entry per instance, outcome independent
  of map order). It still runs first in `AdmitEvent` (via advanceStreamRevision); a failed read still returns its
  error before anything is dropped. Tests in tenant/team_stream_cache_bound_test.go:
  TestLaggingStreamDropsInstanceAtItsOwnSeenMappingDelete and TestLaggingStreamDropIsNotHeldBehindAnotherInstance
  (the reviewer's repros) red on 88e0e34: "the payments stream forwarded the job's puts [put
  observed/instance/checkout-b1 put observed/instance/checkout-b1/service put observed/instance/checkout-b1/state]",
  green after. TestTeamStreamEndsOnFailedMappingReadAndDropsNothing (guard, passes on 88e0e34) red with the error
  swallowed: "the stream ended with <nil>, want the failed mapping read injected mapping read failure" (reverted).
  The six D13 tests pass; `go test -race ./tenant -run 'TestTeamStream|TestLaggingStream|Interleaving|Attribution'
  -count=3` ok; `go test -race ./api -count=1` ok. AUTHZ_GRAPH lines updated. `gofmt -l .` empty; golangci-lint 0
  issues (default and cloudprovider); `go test ./... -count=1` exit 0, no FAIL.
- [x] 11.7 Short re-review by the same reviewer of the 11.6 diff only. Record its result here.
  - **Result (2026-12-09, 4a03eb1..bed40fa, with Codex):** APPROVE, no findings from either. It is appended to
    `handoff/m296/review_r2fix_narrow.md` under "Re-review of the M1 fix".
    - All four conditions hold.
    - The result doesn't depend on map order, and an applied drop is removed at once.
    - An instance cached again between being queued and being dropped goes through D2 or ends the stream. The
      lagging case that remains is the one already recorded in M211.
  - **Tests the reviewer ran:**
    - On 88e0e34, both lagging-stream tests fail with "forwarded the job's puts". The failed-read test passes there,
      as recorded for a guard.
    - On bed40fa, all nine tests pass with `-race`. The failed-read guard fails when the error is swallowed, and
      `TestLaggingStreamDropsInstanceAtItsOwnSeenMappingDelete` fails when the latest revision is kept instead of the
      earliest.
  - My check on bed40fa: `gofmt -l .` empty; golangci-lint 0 issues with the default and `cloudprovider` tags;
    `go test ./... -count=1` exit 0; `-race` passes for the tenant stream tests (3 runs) and the api team-watch tests.

## Workflow follow-up

- Release with `scripts/release.sh M296 <version>` after 8.6, then archive this change (syncing `service-ownership`
  into `openspec/specs/`, then `openspec validate --specs --strict`), and move the milestone's checklist and row to
  milestones-archive.md.
