# Tasks

The `lead-developer` subagent implements groups 1-7. The by-hand check, the runs, the reviews and the release stay in
the main session (CLAUDE.md, "Who does what"). Before changing code, read `design/graphs/AUTHZ_GRAPH.md` (lines
74-115), `design/graphs/SERVICE_KEY_GRAPH.md` and the store graph.

## 1. Failing tests first

- [ ] 1.1 Write every test the spec names. The api tests are wired like production (an audited `factStore`, the raw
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
- [ ] 1.2 The four kept scenarios still pass on the base commit (`TestTeamReaderSeesServicesItsTenantOwns`,
  `TestPlatformOwnedServiceVisibleOnlyAtClusterScope`, `TestWatchFollowsOwnerChange`,
  `TestTeamWatchEndsWhenEventsAreMissed`). Record the command and result.
- [ ] 1.3 Add an instance-family case to `api/state_visibility_benchmark_test.go`: a team scan of
  `placement/instance/` over the existing 500 services with 2 instances each.
  - Record `go test ./api -run '^$' -bench StateScanAsTeamReader -benchmem -count=5` on the base commit, both cases,
    in a scratchpad file, and name the file here.

## 2. Classification (tenant)

- [ ] 2.1 D1: one allowlist table of attributable key families (service-keyed with their splitter, instance-keyed
  with their ID position) and one classifier over it.
  - `tenant/TestClassifyFactKeyFamilies` covers every family in the spec, cloud load-balancer keys (unattributed)
    and a made-up `observed/newarea/x` (unattributed).
  - The guard test `tenant/TestEveryReadableKeyFamilyIsClassifiedOnPurpose` checks every key builder and scan prefix
    in `types/` under a readable root: each is in the table or on the explicit hidden list.
- [ ] 2.2 D2: the single-instance check.
  - Its steps are: `Get` the mapping; run a compare-only `Transaction` (mapping at its mod revision, marker absent);
    on failure `Get` the marker; at most 3 attempts; all on the raw store.
  - `tenant/TestCompareOnlyTransactionWritesNothing` covers the memory store: no revision change, no event. The
    etcd store gets the same check if the store tests reach etcd.
  - The group 1 interleaving tests pass for the single-key path.
- [ ] 2.3 D3: the table from `ScanWithRevision` of the markers (R1), then of the mappings. A mapping with
  `CreateRevision` ≤ R1 is classified from it, and a later one goes through D2.
  - `tenant/TestInstanceTableClassifiesOnlyMappingsCreatedByMarkerScan` passes.
  - The group 1 interleaving tests pass for the scan path.
- [ ] 2.4 `IsFactVisibleToTeams` uses the classifier and D2/D3, and returns lookup errors to its caller (D5) instead
  of a bare false. Update its doc comment and remove the "M296" note. Record `go test ./tenant -count=1`.

## 3. State and watch (api)

- [ ] 3.1 `handleState`: a single key uses D2 and answers 404 when hidden; a scan builds the D3 table when its prefix
  overlaps an instance family, and answers 500 when that fails. Group 1's state tests pass; record them.
- [ ] 3.2 `handleWatch` for a team reader, D4:
  - take the snapshot (owners when followed, markers, mappings);
  - open a direct store watch with `StartRevision` = the first snapshot revision + 1, not through the multiplexer.
    Cluster-scope streams keep the multiplexer;
  - keep each attribution until the stream has processed the revision that deletes the instance's
    `observed/instance/{id}` key.

  `api/TestTeamWatchStartupHasNoGap`, `api/TestTeamWatchFollowsOwnedInstanceUntilDeleted` and the stream path of the
  interleaving tests pass.
- [ ] 3.3 D5: a team stream that misses an event, hits compaction or fails a lookup sends the close frame with the
  reason "events may have been missed; reconnect", through the M216 frame path. `cca watch` prints it and exits
  non-zero. `api/TestForcedTeamWatchEndSendsCloseFrame`, `cmd/cca/TestWatchReportsForcedTeamStreamEnd` and
  `api/TestTeamWatchEndsOnVisibilityLookupError` pass.
- [ ] 3.4 `api/TestInstanceAttributionLookupsWriteNoAuditEntries` and the M230 audit and watch tests pass. Record
  `go test ./api ./cmd/cca -count=1`.

## 4. Status (api/status.go)

- [ ] 4.1 D6, for a team reader:
  - instances are service instances of owned services, classified from the snapshot by the group 2 rule;
  - networking and endpoints are filtered by visible service names;
  - volumes and cloud identities are nil;
  - node entries carry only the aggregate health fields.

  `api/TestTeamStatusShowsOnlyOwnedServicesData` and `api/TestTeamStatusNodeEntriesCarryOnlyAggregateHealth` pass,
  and the cluster-scope status tests pass unchanged. Record them.

## 5. Manual GC (api/handler_gc.go)

- [ ] 5.1 D7: each instance's keys are deleted in one `Transaction` that compares every scanned key at its scanned
  revision, as the runner does. A failed transaction leaves the instance whole, is logged, and is not counted as
  deleted.
  - `api/TestManualGCRemovesEachInstanceInOneTransaction`, `api/TestManualGCSkipsInstanceChangedSinceScan` and
    `api/TestManualGCCollectsOnlyTheExactInstancesKeys` pass.
  - `controllers/TestJobMarkerIsDeletedOnlyWithItsMapping` covers instance GC and `/api/gc`. Its source guard fails
    when code outside them deletes `derived/instance/` keys, as a direct `Delete` or in a transaction or change group
    without the mapping delete.
  - Record `go test ./api ./controllers -count=1`.

## 6. Docs and graphs

- [ ] 6.1 Update the docs:
  - `design/multi-tenancy.md`, "Multi-Tenant Visibility": a row per family as decided, linking the
    `service-ownership` spec.
  - Flow 25: what must hold, and what must not happen, for team visibility per family, the same-revision instance
    rule, the gap-free team watch and the close frame.
  - `design/graphs/AUTHZ_GRAPH.md`: the classifier, D2/D3, the team stream's snapshot and direct watch, and the
    close frame.
  - The store graph, if it names `/api/gc`'s deletes: the per-instance transaction.
  - Wherever `cca images` is documented for team readers: say it shows them nothing.

  `go test ./... -run 'TestDocCrossCheck' -count=1` passes; record it.
- [ ] 6.2 Make the M296 row's changelog text in `milestones.md` match the delivered behaviour, with no claim beyond
  the spec.

## 7. Replay case

- [ ] 7.1 Add a case to `test/e2e/adversarial/cases.yml` for a team-scoped identity (check the `adv-reader` grants
  first; if it has none, add one):
  - it gets its own service's instance facts and none of another team's;
  - `/api/state?prefix=observed/node/` and `event/` return no facts;
  - `cca images` lists no images.

  Keep each key within 50 characters (M230's 12.5 lesson). Run it on the deploy cluster as `bojan` through
  `ssh bojan@localhost` and record the result.

## 8. Closing (main session, except 8.1-8.2)

- [ ] 8.1 Run `gofmt -l .` (empty) and `golangci-lint run ./...` with the default and `cloudprovider` tags. Record
  both.
- [ ] 8.2 Run `go test ./... -count=1` and record the result; M293's known timeout is recorded, not rerun. Repeat
  1.3's benchmark on the final commit, put it beside the base numbers in the same scratchpad file, and record the
  change here.
- [ ] 8.3 By hand on the deploy cluster, with a `team/payments` reader token and a cluster-scope token:
  - every family in the spec through `/api/state` and `/api/watch`;
  - `/api/status`;
  - `cca images`, and `cca exec` into an owned instance;
  - a team watch across a server-side forced end, showing the close frame;
  - the etcd watcher count with three team streams open.

  The results go to a scratchpad file named here.
- [ ] 8.4 The push E2E run after the change passes. Record the run ID.
- [ ] 8.5 Independent review round 1: `code-reviewer` (with its Codex adversarial review), `security-audit` (an
  authorization change) and the patterns review against `design/Anti-pattern.md`.
  - The reviewers run group 1's tests on the base commit and confirm they fail there.
  - Each finding is verified in the code and recorded here as fixed or rejected, with one line of reasoning.
  - Stop for the user's go after the round (at most 2 rounds).
- [ ] 8.6 A full Deploy Testbed run on the final commit: the job summary says `full run`, and the replay includes
  7.1's case. Record the run ID.

## Workflow follow-up

- Release with `scripts/release.sh M296 <version>` after 8.6, then archive this change (syncing `service-ownership`
  into `openspec/specs/`, then `openspec validate --specs --strict`), and move the milestone's checklist and row to
  milestones-archive.md.
