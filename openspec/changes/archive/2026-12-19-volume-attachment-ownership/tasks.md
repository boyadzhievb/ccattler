# Tasks

Milestone M326. See proposal.md.
- **Requirements:** specs/volume-attachment/spec.md and specs/persistent-volumes/spec.md.
- **Decisions:** design.md, including the user's D1–D6 and the review of 2026-12-17.
- **Base commit:** 14c693be (v1.118.0-beta plus its release records).
- **Evidence:** each ticked task records its evidence under its checkbox: command and result, commit, or run ID.

Who does what (CLAUDE.md):
- **The `lead-developer` subagent** (Sonnet, effort medium) implements groups 1–7 with `openspec-apply-change`.
- **The main session:**
  - writes the records (group 0);
  - verifies after each hand-back (tasks 1.9 and 8.1);
  - runs the deploy-check trial (7.2) and the closing checks (group 9);
  - handles the reviews and the release.
- **The user** pushes and dispatches the Deploy Testbed run.

Rules for every test:
- **No start:** where an instance must not start, the test counts the runtime's `Start` calls for it and asserts
  zero.
- **Refused write:** where a write must be refused, the test compares every key of the record before and after.
- **Planted state:** a test that plants a record says, in its name or doc comment, that it plants the persisted state
  a crash or an older agent leaves. It does not reproduce the interruption.
- **Ownership by the store:** tests that need the store to keep a volume on one node give each agent its own
  simulator provider, as in production.

## 0. Records (main session, before apply)

- [x] 0.1 milestones.md, Phase 326:
  - Link `openspec/changes/volume-attachment-ownership/`.
  - Record D1–D6 (2026-12-17) and the four review decisions, one line each.
  - Order: after M320, whose record transaction it builds on, and before M329. The rest of the queue is unchanged.
  - Status: proposal in review, not approved for implementation.
  - Verify: `grep -n "volume-attachment-ownership" milestones.md` finds the link, and
    `grep "^| M326 " milestones.md | awk -F'|' '{print NF}'` prints `5`.
  - Evidence (main session, 2026-12-17): the link is at milestones.md:307, followed by status, order, D1–D6, the
    supersession and the four review decisions. The awk check prints `5`. `openspec validate
    volume-attachment-ownership --strict` → "Change 'volume-attachment-ownership' is valid".
- [x] 0.2 The user approves the change for implementation. Record the date and the user's words. Apply starts only
  after this.
  - Evidence: user, 2026-12-17: "Approved. You can proceed with M326 implementation as proposed. I don't require
    changes to the OpenSpec artifacts before starting." The six review conditions are recorded in design.md, "User
    decisions", "Implementation approval", and checked in 8.1 and 9.2. Not covered: pushing, release. The main
    session brings the hand-back and its verification to the user before 9.2.

## 1. Tests first, recorded failing (lead-developer)

- [x] 1.1 Scaffolding without behaviour, so the group 1 tests compile on the base:
  - in `types`, the constant `VolumeDetaching` and the accessor `ExclusiveVolumeRecord.Instance()`;
  - in `agent` test helpers:
    - a runtime fake whose `Status` and `Remove` results a test sets;
    - a provider wrapper whose `DetachVolume` and `AttachVolume` can fail, counting both calls per volume;
    - `volumeFaultStore`'s hold and fault hooks for the scan of `observed/volume/` and for each transaction.
  - Verify: `go build ./... && go vet ./agent/ ./types/` passes, and no production function calls the new constant
    or accessor yet.
  - Evidence (lead-developer, commit 6b3de2ec): `go build ./... && go vet ./...` pass; the constant and the accessor
    appear outside `_test.go` files only at their definitions (types/state.go, types/volume_record.go). Deviations,
    for the main session's check:
    - The `Runtime` interface has no `Remove`; the container removal is `Stop`. `ownershipRuntime`
      (agent/volume_ownership_helpers_test.go) can make the `Stop` of an instance fail and leave the container
      running (`failStopOf`), and reports each stop (`setOnStop`, event log). A `Status` override is not built: no
      spec test needs it, since the failing stop already leaves `Status` running.
    - `ownershipProvider` fails `DetachVolume` and `AttachVolume` and counts both per volume. `volumeFaultStore`
      gains `setBeforeOneRevisionScan` (fault or hold; used as a fault by `TestAgentVolumeReadFailureStopsTeardown`)
      and the `puts` of every logged write. No group 1 test holds a scan; the transaction hold is the existing
      `commitBarrier`.
    - `failReadsUnder("observed/volume/")` is not used for the read-failure test: on the base it makes the old
      `detachVolumesForInstance` dereference a nil fact (agent/agent.go:2023), a panic instead of an assertion. The
      scan hook fails only the one-revision scans, which is what the new teardown reads with.
- [x] 1.2 Release and hand-over tests, from the five spec requirements on stopping, release, hand-over and discovery:
  - `TestAgentStoppedInstanceCannotReleaseOthersAttachment` (`other_instance`, `other_node`, `no_instance`)
  - `TestAgentReleaseDetachesAfterContainerStops`
  - `TestAgentReleaseRetriedAfterProviderDetachFails`
  - `TestAgentFinishesInterruptedReleaseAfterRestart` (`before_provider_detach`, `after_provider_detach`,
    `consumer_running`)
  - `TestAgentKeepsDetachingWhileContainerRuns`
  - `TestAgentReleaseRefusedWhenRecordChanged` (`before_detaching`, `before_available`)
  - `TestAgentReleaseTransactionFailureStopsTeardown`
  - `TestAgentHandsOverAttachmentToInstanceOnSameNode`
  - `TestAgentHandOverRefusedWhenTargetChanged` (`placement_moved`, `declaration_removed`)
  - `TestAgentReleaseFindsVolumesWithoutInstanceServiceKey`
  - `TestAgentVolumeReadFailureStopsTeardown`

  The restart cases start a new agent on the same store and a fresh provider, as a restarted process would. Another
  node's agent, reconciling meanwhile, asserts zero `Start` calls and an unchanged record.

  Verify: run on the base. Each fails on an assertion, not on compilation or a panic. Record the failure lines.
  Exception (user decision 2026-12-17, design.md "Recorded during apply" 2): `TestAgentVolumeReadFailureStopsTeardown`
  fails every read under `observed/volume/`. It runs alone on the base, where it panics on a nil fact
  (agent/agent.go:2023 at 14c693be). Record that panic as the base behaviour.

  Evidence (commit 6b3de2ec; agent/volume_release_test.go, agent/volume_ownership_helpers_test.go). The base is a
  worktree of 14c693be plus only the group 1 test files and the two types scaffolding files (production code
  untouched). Command: `go test -count=1 -run '<the group 1 agent test names>' ./agent/` there
  (`/home/bozhan/ccattler-handoff/m326/group1/base-agent-command.txt`). Output: `base-agent-plain.log`; the first
  failing assertion of every test: `base-first-failing-assertions.txt`, same directory. All 11 tests and every
  subtest fail on an assertion, none on a panic:
  - `TestAgentStoppedInstanceCannotReleaseOthersAttachment/{other_instance,other_node,no_instance}`: the record
    is changed by the unconditional `available` write (volume_release_test.go:79).
  - `TestAgentReleaseDetachesAfterContainerStops`: :111, the detach comes before the stop.
  - `TestAgentReleaseRetriedAfterProviderDetachFails`: :173, state `available`, want `detaching`.
  - `TestAgentFinishesInterruptedReleaseAfterRestart/{before_provider_detach,after_provider_detach}`: :199, the
    reason on node-2 does not name node-1 (the base says `no usable state ("detaching")`); the later assertions of
    the same subtests fail too (record still `detaching`, no provider detach, node-2 never starts).
    `consumer_running`: :241, state `detaching`, want `attached`.
  - `TestAgentKeepsDetachingWhileContainerRuns`: :284, state `available`, want `detaching`.
  - `TestAgentReleaseRefusedWhenRecordChanged/before_detaching`: :328, the release never wrote `detaching`.
    `before_available`: :332, the other writer's values were overwritten.
  - `TestAgentReleaseTransactionFailureStopsTeardown`: :351, Stop called once in the first cycle, want 0.
  - `TestAgentHandsOverAttachmentToInstanceOnSameNode`: :387, instance `gate-1`, want `gate-3`.
  - `TestAgentHandOverRefusedWhenTargetChanged/{placement_moved,declaration_removed}`: :431, no hand-over attempted.
  - `TestAgentReleaseFindsVolumesWithoutInstanceServiceKey`: :490, state `attached`, want `available`.
  - `TestAgentVolumeReadFailureStopsTeardown`: :517, Stop called once while the records cannot be read, want 0.

  Notes: a restart case builds a new agent with a fresh provider on the same store (`startAgentProcess`).
  `before_provider_detach` makes that provider still hold the volume attached to node-1, `after_provider_detach`
  holds it unattached. Node-2's agent runs while node-1 is down and asserts an unchanged record, zero Start and a
  reason naming node-1. The compare of the state key by the final write is asserted from the write log. The
  restart and `consumer_running` records are planted, and the doc comments say so.
  Evidence, rework (lead-developer, logs in `/home/bozhan/ccattler-handoff/m326/group1-rework/`; same base worktree recipe as above, now with the reworked test files):
  - `TestAgentVolumeReadFailureStopsTeardown` now fails every read under `observed/volume/` with
    `failReadsUnder(types.ScanObservedVolumes)` (the scan hook is removed) and also asserts that Start does not
    change. Run alone on the base, `go test -count=1 -v -run '^TestAgentVolumeReadFailureStopsTeardown$' ./agent/`
    (`base-readfailure-alone.log`): `panic: runtime error: invalid memory address or nil pointer dereference` in
    `(*Agent).detachVolumesForInstance` at agent/agent.go:2023 of 14c693be (`sizeFact.Value`, with `sizeFact` nil
    after the failed `Get` at :2021). The earlier notes say :2016; the dereference is at :2023. That panic is the
    base behaviour, per the exception. The other base runs skip this test
    (`-skip '^TestAgentVolumeReadFailureStopsTeardown$'`, `base-agent-all-but-readfailure.log`).
  - `putsStateAvailable` now counts a plain put and a transaction whose outcome is committed or error, not a
    refused one. `assertFinalizeComparesRecord` now requires every key of `types.ExclusiveVolumeRecordKeys` in the
    compare of the finalize, and fails when `available` was saved by anything but a committed transaction. Tests
    that use them, on the base (`base-agent-all-but-readfailure.log`), each still fail on an assertion, none on a
    panic: `FinishesInterruptedReleaseAfterRestart/before_provider_detach` and `/after_provider_detach` (volume_release_test.go:213
    state `detaching`, want `available`; :220 no committed transaction saved available), `/consumer_running` (:240 state
    `detaching`, want `attached`), `KeepsDetachingWhileContainerRuns` (:291 state `available`, want `detaching`; :293
    `available` was saved), `StartClaimsDetachingRecordOnSameNode` (volume_claim_test.go:115 never started).
  R1 (main-session finding, fixed by the lead-developer): `assertFinalizeComparesRecord` checked only the first
  write that puts `available`. It now checks every such write: a plain put fails, every transaction among them,
  whatever its outcome, must compare all keys of `types.ExclusiveVolumeRecordKeys`, and at least one must have
  committed ("no committed transaction saved available" is kept). The doc comment of
  `TestAgentVolumeReadFailureStopsTeardown` now cites agent/agent.go:2023. Base worktree (14c693be plus test files
  and scaffolding), `go test -count=1 -v -run '^TestAgentFinishesInterruptedReleaseAfterRestart$' ./agent/`
  (`/home/bozhan/ccattler-handoff/m326/group1-rework/r1-base.log`, `r1-command.txt`): `before_provider_detach` and
  `after_provider_detach` still fail on assertions (volume_release_test.go:213 state `detaching`, want `available`;
  :220 no committed transaction saved available), `consumer_running` fails at :240. No panic.
- [x] 1.3 Start and claim tests:
  - `TestAgentReplacementClaimsAttachmentBeforeOldStops`;
  - `TestAgentClaimRetriesAfterConflict`;
  - `TestAgentStartClaimsDetachingRecordOnSameNode`;
  - `TestAgentCreatesVolumeDirectoryOnlyOnFirstProvisioning` (`first_provisioning`, `missing`, `different_path`),
    on the local provider with a temporary volume root;
  - `TestAgentWaitsOnUnknownVolumeState` (`unknown`, `detaching_other_node`), with literal state values only.

  `detaching_released_agent_own_node` goes into `base-compat/volume_unknown_state_base_test.go.txt` in the change
  directory, as design.md "Test plan" says. It is not committed to `agent/`.

  Verify:
  - The claim and directory tests fail on the base on an assertion, except `first_provisioning`. That one passes on
    the base, which already creates a missing directory. Record it as passing.
  - `TestAgentWaitsOnUnknownVolumeState/{unknown,detaching_other_node}` pass on the base.
  - The base-compat subtest is copied into a worktree of 14c693be (`git worktree add`) and run there. It passes:
    the record is unchanged and `Start` is called zero times.
  - Record all three results with their commands.
  - Evidence (commit 6b3de2ec; agent/volume_claim_test.go; base worktree and logs as in 1.2):
    - Fail on the base, on an assertion: `TestAgentReplacementClaimsAttachmentBeforeOldStops`
      (volume_claim_test.go:48, no write to the record, want one transaction); `TestAgentClaimRetriesAfterConflict`
      (:84, the replacement started without a claim); `TestAgentStartClaimsDetachingRecordOnSameNode` (:115, never
      started); `TestAgentCreatesVolumeDirectoryOnlyOnFirstProvisioning/missing` (:155, the directory was created)
      and `/different_path` (:173, the record was rewritten with the new path).
    - Pass on the base, as the task says: `.../first_provisioning`, and `TestAgentWaitsOnUnknownVolumeState/unknown`
      and `/detaching_other_node` (literal state values only).
    - Base-compat fixture, run on a pure worktree of 14c693be (`git worktree add <scratchpad>/m326-base-pure
      14c693be`, the `.go.txt` copied to `agent/volume_unknown_state_base_test.go`, nothing else changed):
      `go test -count=1 -v -run 'TestAgentWaitsOnUnknownVolumeState/detaching_released_agent_own_node' ./agent/`
      printed `--- PASS: TestAgentWaitsOnUnknownVolumeState/detaching_released_agent_own_node` and `ok
      github.com/boyadzhievb/ccattler/agent 0.010s`; the agent's log shows the reason `volume data has no usable
      state ("detaching")`. Log `base-compat-run.log` and command `base-compat-command.txt` in
      `/home/bozhan/ccattler-handoff/m326/group1/`.
- [x] 1.4 Reclaim tests:
  - `TestAgentReclaimsLegacyRecordOfRunningInstance` (`available_naming_stopped`, `attached_naming_unplaced`);
  - `TestAgentNeverReclaimsRecordOfAnotherNode`;
  - `TestAgentConcurrentReclaimOneWins`. It runs on every store backend in M320's recovery-test pattern: the
    memory store in the plain run, and memory and etcd under `etcd_integration`. Node A's running-instance reclaim
    and node B's attach both read before either commits. They are released A first, B first, and together (scenario
    changed by the user decision of 2026-12-17, design.md "Recorded during apply" 1).

  Verify:
  - On the base, the reclaim test fails on an assertion. The concurrent test's A-first order fails in the plain and
    the tagged run, because the base never reclaims. Its B-first and together orders may pass there; record them.
  - `TestAgentNeverReclaimsRecordOfAnotherNode` passes on the base. Record that as the guard it is.
  - `-race` on the plain run reports no data race.
  - Evidence, first hand-back (commit 6b3de2ec; agent/volume_reclaim_test.go): the original scenario was M320's start
    race and passed on the base; superseded by the user decision of 2026-12-17 (see the rework evidence below).
  - Evidence, rework (lead-developer, rework commit, logs in `/home/bozhan/ccattler-handoff/m326/group1-rework/`):
    - `TestAgentConcurrentReclaimOneWins` is rewritten to the new scenario (volume_reclaim_test.go): R = gate-1
      running on node-1 and started first, then the legacy record planted (`available`, node-1, host path, home
      node, naming gate-0), then a fresh agent process; S = gate-3 of service web on node-2. A is driven through
      `executeReconciliationCycle` (the running branch), B through `reconcileDesiredInstance`. Each commit is held
      by a predicate on what it puts (`attached` + R for A, `attached` + S for B). Orders `first`, `second`,
      `together`; backends: memory (plain), memory and etcd (`etcd_integration`).
    - Base (worktree of 14c693be plus test files and scaffolding, 12 changed files in `base-worktree-status.txt`),
      plain `go test -count=1 -v -run TestAgentConcurrentReclaimOneWins ./agent/` (`base-concurrent-plain.log`) and
      with `-tags etcd_integration` (`base-concurrent-etcd.log`, ETCD_BIN as given): all orders and backends FAIL on
      an assertion, none hangs: "A's reclaim never reached its commit" (volume_reclaim_test.go:214) in every
      subtest, and for `first` also "B won although A's commit was released first" (:241). `second` and `together`
      fail only on the first of those, because the harness asserts that A reaches its commit; B wins there, as the
      scenario allows, so they are not guard passes.
    - The doc comment states the qualification: the B-wins case shows only record arbitration, not that R gave up
      its mount nor that two nodes may mount; a simulator-only limitation.
    - `TestAgentReclaimsLegacyRecordOfRunningInstance/{available_naming_stopped,attached_naming_unplaced}` fail on
      the base on an assertion (volume_reclaim_test.go:204: state `available`, want `attached`; instance `gate-0`,
      want `gate-1`).
    - `TestAgentNeverReclaimsRecordOfAnotherNode` passes on the base: a guard (the base reason names node-2).
    - `go test -count=1 -race ./agent/ -skip '^TestAgentVolumeReadFailureStopsTeardown$'` on the rework commit: no
      `DATA RACE` report; the only failures are the tests recorded failing in 1.2 to 1.4.
- [x] 1.5 Persistent-volumes tests:
  - `TestAgentTwoInstancesOnOneNodeMountExclusiveVolume`;
  - `TestAgentExclusiveVolumeAttachesOnOneNodeOnly`, on the simulator provider, one provider per agent, in both
    orders and concurrently.

  Verify: run on the base. Record which fail and which pass. The base already allows two instances on one node and
  keeps a second node out through M320's transaction, so a pass there is expected and recorded as a guard.
  - Evidence (commit 6b3de2ec; agent/volume_exclusive_node_test.go; base worktree as in 1.2): both pass on the
    base, as expected: guards. `TestAgentTwoInstancesOnOneNodeMountExclusiveVolume` (local-path, two services) and
    `TestAgentExclusiveVolumeAttachesOnOneNodeOnly/{first,second,together}` (simulator provider, one per agent;
    `together` holds both attach commits at a barrier until both agents have read, then releases both). They run
    under `-race` without a report.
- [x] 1.6 Storage controller: `TestStorageControllerMigratesDetachingLikeAttached` (`network`, `no_home_node`).
  Verify: `network` fails on the base (no migration of `detaching`), and `no_home_node` passes there (M320's
  safeguard). Record both.
  - Evidence (commit 6b3de2ec; controllers/storage_detaching_test.go): on the base worktree, `go test -count=1 -run
    TestStorageControllerMigratesDetachingLikeAttached ./controllers/` (log `base-controllers.log`): `network`
    FAILS on an assertion (storage_detaching_test.go:34, state change "", want "migrating"); `no_home_node` PASSES
    (M320's safeguard).
- [x] 1.7 CLI: `TestVolumeStatusShowsReleasedAndDetachingVolumes` in `cmd/cca`. Verify: run on the base and record
  the result.
  - The text renderer already prints `-` for an empty instance, so this may pass on the base. If it does, record it
    as a guard.
  - Evidence (commit 6b3de2ec; cmd/cca/volume_released_status_test.go): on the base worktree, `go test -count=1 -v
    -run TestVolumeStatusShowsReleasedAndDetachingVolumes ./cmd/cca/` PASSES (log `base-cli.log`): a guard. The
    text renderer prints `instance=-` and the JSON entry omits an empty instance. Task 6.2 needs no renderer
    change.
- [x] 1.8 Changed existing tests:
  - `TestAgentNodeLocalAttachFollowsDataNode/data_here` creates the volume's directory in its setup (MODIFIED
    requirement).
  - `TestAgentDetachSavesRecordInOneTransaction` is deleted, with its REMOVED requirement (user decision D2). This
    is a replacement, not a weakening.

  Verify: `go test -count=1 -run TestAgentNodeLocalAttachFollowsDataNode ./agent/` passes on the base, and
  `grep -rn TestAgentDetachSavesRecordInOneTransaction --include=*.go .` finds nothing.
  - Evidence (commit 6b3de2ec): the command passes on the base worktree (with the changed test) and on the
    hand-back commit; the grep finds nothing. `isDetachCommit`, a helper only that test used, was removed with it.
- [x] 1.9 Main-session check of group 1 (verification after a hand-back):
  - a scratchpad script reruns every group 1 test on the base and on the hand-back commit;
  - each test's GIVEN, WHEN and THEN is compared with its spec scenario;
  - every test where an instance must not start counts `Start`.

  Record the findings, with fixed or rejected and one line of reasoning each.

  Evidence (main session, 2026-12-17, hand-back commit 6b3de2ec). NOT ticked: the four findings below are open.
  The user decided them on 2026-12-17 (B for concurrent recovery, A for read failures, both fixes approved; design.md
  "Recorded during apply"). They went to the lead developer as one rework round, and the main session checks the
  rework before group 2.
  - **Rerun.** `/tmp/claude-1000/s/081069637853/scratchpad/m326-1.9-rerun.sh 6b3de2ec`:
    - It builds a worktree of 14c693be with only the hand-back's test files and the two `types` scaffolding files.
      `git status` there shows 7 new test files and 5 changed files, none of them production code.
    - It runs every group 1 test there and on the hand-back commit: plain runs, and the concurrent test under
      `etcd_integration`.
    - The pass/fail lists of the two trees are identical, as expected: group 1 changes no production code.
    - Every result recorded in 1.2–1.8 is reproduced. No panic and no `DATA RACE` in any log.
    - The base-compat fixture, on a pure worktree of 14c693be, prints `--- PASS:
      TestAgentWaitsOnUnknownVolumeState/detaching_released_agent_own_node`.
    - Outputs are in `/tmp/claude-1000/s/081069637853/scratchpad/m326-1.9/`.
  - **Rules that hold:**
    - **No start:** every no-start case counts `Start` for its instance: the waiting node in
      `ReleaseRetriedAfterProviderDetachFails` and `FinishesInterruptedReleaseAfterRestart` (`assertWaitsNamingNode`),
      `ClaimRetriesAfterConflict`, `CreatesVolumeDirectory…/{missing,different_path}`, `WaitsOnUnknownVolumeState`,
      `NeverReclaimsRecordOfAnotherNode`, and the losers of both races.
    - **Refused write:** every refusal compares all keys of the record (`assertVolumeRecordUnchanged`).
    - **Planted state:** every planting test says so in its doc comment.
    - **Ownership by the store:** each agent gets its own provider (`networkOwnershipNodes`), and a restarted
      process gets a fresh one (`startAgentProcess`).
  - **GIVEN/WHEN/THEN** match their scenarios in every test except the two findings below that concern the spec.
  - **The user's implementation conditions in the tests:**
    - Condition 1 (claim and hand-over):
      - `ClaimRetriesAfterConflict` is refused on a change of `used_bytes` alone, so the claim must compare more
        than the ownership keys.
      - `HandOverRefusedWhenTargetChanged` moves the target's placement, or deletes its declaration, between the read
        and the commit.
      - After a conflict, the next cycle decides again from fresh reads.
    - Condition 2 (crash and finalize): `FinishesInterruptedReleaseAfterRestart` plants `detaching`, which the task
      rules allow. Node-2 waits and the record does not change. The restarted agent repeats the provider detach.
      The previous release waits on `detaching` (base-compat fixture and `detaching_other_node` on the base).
    - Condition 3 (fixture): run on the base worktree, as above.
    - Condition 5 (one-node exclusivity): guards `TwoInstancesOnOneNodeMountExclusiveVolume` and
      `ExclusiveVolumeAttachesOnOneNodeOnly`.
  - **Findings:**
    - OPEN, user decision. `TestAgentConcurrentReclaimOneWins` passes on the base, plain and etcd (see 1.4).
      The scenario is M320's start race, and decision 9 lets only the record's node reclaim, so the new reclaim
      never runs concurrently.
    - OPEN, rework. `putsStateAvailable` (agent/volume_ownership_helpers_test.go:357) counts only committed
      transactions: a plain `Put` has an empty outcome, so a release that saved `available` with `Put` passes
      `KeepsDetachingWhileContainerRuns`, `StartClaimsDetachingRecordOnSameNode` and `consumer_running`. Its doc
      comment says "transaction or put". Fix: count puts too.
    - OPEN, rework. `assertFinalizeComparesRecord` (agent/volume_release_test.go:256) checks only the state key,
      but decision 6 says the finalize compares the 16 record keys. A finalize comparing only `state` passes every
      group 1 test. Fix: require every key of `types.ExclusiveVolumeRecordKeys`, as
      volume_attachment_test.go:96 does for the attach.
    - OPEN, user decision. `TestAgentVolumeReadFailureStopsTeardown` fails only the one-revision scan. The
      scenario says "fails every read under `observed/volume/`". This follows 1.2's rule "no panic on the base",
      but the base dereferences a nil fact when a `Get` there fails (agent/agent.go:2023 at 14c693be). The two
      artifacts disagree.
    - Rejected: a finalize-error test (design.md "Failure cases"). Condition 2 is shown by the planted restart
      state, and no scenario names that case.

  Rework check (main session, 2026-12-17, hand-back commit 025ed3e5). R1 below was open here; fixed in e11c31b3,
  see "R1 check".
  - **Rerun.** `/tmp/claude-1000/s/081069637853/scratchpad/m326-1.9b-rerun.sh 025ed3e5`, outputs in
    `/tmp/claude-1000/s/081069637853/scratchpad/m326-1.9b/`:
    - The base worktree differs from 14c693be only in test files and the two `types` scaffolding files.
    - The pass/fail lists of the base and the hand-back are identical. Every changed test fails on the base on an
      assertion; the guards still pass, `ExclusiveVolumeAttachesOnOneNodeOnly` with its new harness included.
    - The read-failure test, run alone on the base, panics at agent/agent.go:2023 (`base-readfailure-alone.log`).
      It panics at the same line on the hand-back, since group 1 changes no production code. It runs last in the
      package, so the other results are complete.
    - The concurrent test fails in every order and on every backend (plain: memory; `etcd_integration`: memory
      and etcd). Each fails on "A's reclaim never reached its commit", and `first` also on "B won although A's
      commit was released first". The log reports both at volume_reclaim_test.go:184, the caller of the helpers;
      the source lines are :214 and :241.
    - `go test -race -count=3` of the six reworked tests, the read-failure test left out: no `DATA RACE`.
  - **Read against the scenarios.** The concurrent test matches the rewritten scenario:
    - A's reclaim runs through `executeReconciliationCycle` after `startAgentProcess`.
    - Both commits are held only after both agents have read the record.
    - Exactly one committed transaction is counted.
    - When A wins: B made no write to the record, undid its provider attach, started nothing, and later waits
      naming node-1.
    - When B wins: A made no write to the record, and later cycles write nothing. Nothing is asserted about R's
      mount.

    The read-failure test fails every read under `observed/volume/` and counts `Start` of the only instance on
    the node.
  - **Findings of the first check:**
    - Concurrent recovery: fixed, per the user's option B.
    - `putsStateAvailable`: fixed, a plain put counts.
    - `assertFinalizeComparesRecord`: fixed, all 16 keys.
    - Read failures: fixed, per the user's option A.
  - **Citations:** agent/agent.go:2016 corrected to :2023 here, in 1.1, 1.2 and design.md "Recorded during apply"
    2. The test's doc comment (volume_release_test.go) still says :2016.
  - **New finding R1, OPEN, rework.** `assertFinalizeComparesRecord` (agent/volume_release_test.go:256) checks
    only the first write that saves `available`, then returns.
    - An implementation that finalizes correctly and later saves `available` again with a plain `Put`, or with a
      partial compare, passes both `FinishesInterruptedReleaseAfterRestart` cases.
    - Its doc comment says a plain put fails it, and points 3 and 4 of "Recorded during apply" say the tests fail
      on such a bypass.
    - Fix: check every write that puts `available`. A plain put fails. Every transaction must compare all 16
      keys, and at least one must have committed.
    - Also fix the :2016 doc comment. Then rerun both cases on the base.

  R1 check (main session, 2026-12-17, hand-back commit e11c31b3). Ticked: every finding is fixed.
  - **R1: fixed.** The helper now:
    - checks every write that puts `available`;
    - fails on a plain put;
    - requires all 16 keys in every such transaction, whatever its outcome;
    - requires one of them to have committed.

    The doc comment of the read-failure test now cites :2023.
  - **Rerun.** `/tmp/claude-1000/s/081069637853/scratchpad/m326-1.9b-rerun.sh e11c31b3`, outputs in
    `/tmp/claude-1000/s/081069637853/scratchpad/m326-1.9b/`. The 025ed3e5 outputs are kept in `m326-1.9b-025ed3e5/`.
    - The base and hand-back pass/fail lists are identical, and the same as for 025ed3e5.
    - On the base, `before_provider_detach` and `after_provider_detach` still fail at volume_release_test.go:213
      and :220. `consumer_running` still fails at :240.
    - The read-failure test, alone on the base, still panics at agent/agent.go:2023.
    - No `DATA RACE` in any log.
  - Durable copy of both scripts and all outputs: `/home/bozhan/ccattler-handoff/m326/main-1.9/`.

## 2. Flows and schema before the code (lead-developer)

- [x] 2.1 `design/runtime-invariant-flows.md`: add design.md "Flow text" as Flow 41, and add the notes to Flows 14,
  26 and 40. Verify:
  - `grep -n "^## Flow 41\|detaching" design/runtime-invariant-flows.md` finds Flow 41 and the three notes;
  - Flow 40 no longer says the detach is unconditional.
  - Evidence (lead-developer): Flow 41 is the design.md "Flow text"; Flow 14's exclusive stop line now points to Flow 41
    (it said `DetachVolume, write state=available`); notes added to Flows 14, 26 and 40. `grep -n "^## Flow 41\|detaching"
    design/runtime-invariant-flows.md` finds Flow 41 and the notes; `grep -n -i unconditional` finds only the Flow 14 line
    that says it is never unconditional.
- [x] 2.2 `design/etcd-schema.md` and `design/storage.md`:
  - the volume state values include `detaching`, with its only writer, the agent of the record's node;
  - `instance` is absent after a release.

  Verify by grep.
  - Evidence (lead-developer): `grep -n detaching design/etcd-schema.md design/storage.md` finds the state value line
    (etcd-schema.md, "written only by the agent of the record's node") and the exclusive-volume paragraph of storage.md;
    both say `instance` is absent after a release.

## 3. The record in `types` (lead-developer; design.md decisions 1, 5, 6)

- [x] 3.1 Add the builders `BuildVolumeHandOverTransaction`, `BuildVolumeReleaseTransaction` and
  `BuildVolumeReleaseFinalizeTransaction`, and `ReadVolumeRecords`, a one-revision scan of `observed/volume/` that
  returns its error. Write `TestBuildVolumeHandOverTransaction`, `TestBuildVolumeReleaseTransaction`,
  `TestBuildVolumeReleaseFinalizeTransaction` and `TestReadVolumeRecords` with them. Verify:
  - each builder emits one compare per record key (absent = 0) plus the guards design.md "Transaction flows" lists,
    and exactly the ops listed there;
  - each stays at most 20 operations, far below 128;
  - a hand-over with a placement or declaration revision of 0 is refused by construction;
  - `go test ./types/ -count=1` passes.
  - Evidence (lead-developer): types/volume_record.go (builders, `ReadVolumeRecords`, `HasAttachment`, shared
    `recordCompares` now also used by `BuildVolumeAttachTransaction`) and types/volume_release_record_test.go.
    `go test ./types/ -count=1` passes. Each builder's test checks one compare per record key at its revision
    (release and finalize exactly 16; hand-over 16 + placement + declaration), the exact operations, at most 20
    operations in all, and that a changed record (or placement, or declaration) refuses the transaction in the
    memory store. `BuildVolumeHandOverTransaction` returns a third result, false for a revision of 0 (refused by
    construction; design.md lists no return values, so this is how "by construction" is expressed).

## 4. Agent (lead-developer; design.md decisions 2–10, 13, 14)

- [x] 4.1 The start path (decisions 2, 3):
  - the decision table with `detaching`;
  - the claim through `attachExclusiveVolumeForInstance`;
  - the no-create rule, and the host-path equality check with its undo.

  Verify: the 1.3 tests pass, including `first_provisioning`. The M320 attach tests still pass.
  - Evidence (lead-developer, commit M326 group 4): agent/volume_attach.go (`decideExclusiveAttach` with the claim and
    `detaching`, `attachExclusiveVolumeForInstance`, `attachAtProvider`, `providerHoldsVolumeHere`, `undoProviderAttach`).
    `go test -count=1 -v ./agent/` (`/home/bozhan/ccattler-handoff/m326/groups2-7/g4-agent-full-v.log`) passes: the 1.3 tests incl.
    `first_provisioning`, `unknown`, `detaching_other_node`, and every M320 attach test. Deviation from design.md decision
    2/3: the undo of a refused claim detaches at the provider only when the provider did not already hold the volume on
    this node (`providerHoldsVolumeHere`); otherwise a refused claim of a second instance would detach the volume under
    the running first one. The path-equality and no-create checks apply when `record.DataNode()` is this node.
- [x] 4.2 The teardown (decisions 4–7):
  - volume step A after the moved check, with the cycle view (placement result and runtime list) passed in;
  - the hand-over and the release;
  - the container-removal closure returns its error;
  - step B: container check, fresh read, provider detach, finalize;
  - the shared attachments.

  Remove `detachVolumesForInstance` and `detachSharedVolumeForInstance`. Verify: the 1.2 tests, except the restart
  cases, and `TestAgentSharedVolumePerInstanceAttachments` pass.
  - Evidence: agent/volume_release.go (`planVolumeReleases`, `releaseOrHandOverVolume`, `handOverVolume`,
    `selectVolumeConsumer`, `finishVolumeReleases`, `finishExclusiveRelease`, `deleteSharedAttachment`, `cycleView`);
    agent/agent.go (`teardownStaleInstance` and the two cleanup functions take the cycle view and their removal closure
    returns its error; `detachVolumesForInstance` and `detachSharedVolumeForInstance` are removed). All 1.2 tests and
    `TestAgentSharedVolumePerInstanceAttachments` pass (same log). Deviation: the consumer's declaration is read with a
    `Get` of `desired/service/{svc}/volume/{v}` (one read per candidate, gives the revision the hand-over compares)
    instead of `lookupServiceVolumeMountsFromStore`, which has no revisions. Test-harness fix, own commit: see the report
    (`startedWithSecondConsumer` ran no cycle between the second consumer's start and the plant, so the decision-9 check
    claimed the record in the teardown cycle; on the base the two hand-over tests still fail as recorded in 1.2).
- [x] 4.3 The pending set and the sweep (decision 8): on the first cycle of a process and while pending, dropped as
  design.md says. Verify:
  - `TestAgentFinishesInterruptedReleaseAfterRestart` (all three subtests) and
    `TestAgentReleaseRetriedAfterProviderDetachFails` pass;
  - a test counts the sweep's scans: one on the first cycle, then none while nothing is pending.
  - Evidence: agent/volume_sweep.go (`finishPendingVolumeReleases`, `sweepVolumeRecord`, `isVolumeSweepDue`),
    `pendingVolumeReleases` (volume to the cycle it went pending in; the sweep skips an entry of the current cycle so a
    failing call is not repeated in the same cycle). `TestAgentFinishesInterruptedReleaseAfterRestart` (3 subtests) and
    `TestAgentReleaseRetriedAfterProviderDetachFails` pass; the new `TestAgentVolumeSweepReadsOnlyWhenDue`
    (agent/volume_sweep_test.go) counts `observed/volume/` scans: 1 in the first cycle, 0 more in five quiet cycles, one
    per cycle while the release is pending, 0 after it finished.
- [x] 4.4 The running reclaim (decision 9), in `repairRunningVolumeFacts`. Verify: the 1.4 tests pass, plain and with
  `-tags etcd_integration`.
  - Evidence: `repairRunningInstanceVolumeFacts`/`repairRunningVolumeFacts`/`isReclaimableByRunningInstance` in
    agent/volume_attach.go. The 1.4 tests pass plain (`g4-agent-full-v.log`) and with `-tags etcd_integration`
    (`/home/bozhan/ccattler-handoff/m326/groups2-7/g4-tagged-reclaim.log`, ETCD_BIN as given: `TestAgentConcurrentReclaimOneWins` memory and etcd, all orders, incl.
    the B-wins case).
- [x] 4.5 The write guard (decision 14):
  - `transactionWriters` gains the release, hand-over and finalize commit functions, with their reasons;
  - `WriteObservedVolume` leaves `nonInstanceTypesWriters`.

  Verify: `go test ./agent/ -count=1` passes, including `TestAgentInstanceWritesAreGuarded` and the audit tests.
  - Evidence: agent/instance_write_guard_test.go gets `releaseOrHandOverVolume`, `handOverVolume` and
    `finishExclusiveRelease` (one Transaction each, with their reasons); `nonInstanceTypesWriters` is empty. `go test
    ./agent/ -count=1` passes (`g4-agent-full-v.log`), including `TestAgentInstanceWritesAreGuarded` and the audit tests.
- [x] 4.6 The two-node and two-instance tests. Verify: the 1.5 tests pass, plain and with `-race`.
  - Evidence: `TestAgentTwoInstancesOnOneNodeMountExclusiveVolume` and `TestAgentExclusiveVolumeAttachesOnOneNodeOnly`
    pass plain and with `go test -race -count=3` (`/home/bozhan/ccattler-handoff/m326/groups2-7/g4-race-count3.log`, with the 1.4 tests).
- [x] 4.7 Graphs (decision "Planned graph changes"): CALL_GRAPH.md (start path, running branch, teardown block, sweep,
  reverse index) and INSTANCE_LIFECYCLE_GRAPH.md (teardown, running branch). Verify:
  - every function the diff adds, removes or renames in `agent/` appears in or leaves the reverse index;
  - `grep -n "detachVolumesForInstance" design/graphs/*.md` finds nothing.
  - Evidence: CALL_GRAPH.md (teardown block with steps A and B, sweep, start path, running branch, reverse index) and
    INSTANCE_LIFECYCLE_GRAPH.md (teardown, running branch) updated; a script check found every function added in
    `agent/` (21) in the CALL_GRAPH.md reverse index; `grep -n detachVolumesForInstance design/graphs/*.md` finds nothing.
    (BACKUP_GRAPH.md and CONTROLLER_DATA_FLOW_GRAPH.md: task 6.1.)

## 5. `WriteObservedVolume` moves to test support (lead-developer; design.md decision 12)

- [x] 5.1 Move the function unchanged into the new package `types/volumetest`. Its package comment says only tests
  import it.
  - Move its test `TestWriteObservedVolumeFailedTransactionLeavesNoKey` with it.
  - Move the `types` tests that call it to `package types_test` files.
  - Switch the test callers in `agent` and `controllers` to it.

  Verify:
  - `go list -deps ./cmd/... | grep types/volumetest` prints nothing;
  - `grep -rn "WriteObservedVolume" --include=*.go . | grep -v "_test.go" | grep -v "^./types/volumetest/"` prints
    nothing;
  - `go vet ./...` reports no import cycle;
  - `TestObservedVolumeRoundTrip` passes, reading through `types.ReadObservedVolume` what the helper wrote;
  - `go test ./types/... ./agent/ ./controllers/ -count=1` passes.
  - Evidence (lead-developer): types/volumetest/volumetest.go (the function, unchanged, with `types.` qualifiers) and
    volumetest_test.go (`TestWriteObservedVolumeFailedTransactionLeavesNoKey`); types/observed_volume_test.go
    (`package types_test`: `TestObservedVolumeRoundTrip`, `TestListObservedVolumes`,
    `TestDeleteObservedVolumeRemovesAllFacts`, `TestSharedVolumeAttachmentsRoundTrip`, all through the helper and the
    production reader). `go list -deps ./cmd/... | grep types/volumetest` prints nothing; the non-test grep finds only the
    helper itself; `go vet ./...` reports no import cycle; `go test ./types/... ./agent/` pass. `./controllers/` passes except
    `TestStorageControllerMigratesDetachingLikeAttached/network`, which is task 6.1.

## 6. Storage controller and CLI (lead-developer; design.md decisions 10, 11)

- [x] 6.1 `reconcileVolumeMigration` accepts `detaching` like `attached`. Update BACKUP_GRAPH.md (migration line,
  `DetachVolume` note, shared-attach paragraph) and CONTROLLER_DATA_FLOW_GRAPH.md (storage read row, instance-gc
  entry). Verify:
  - `go test ./controllers/ ./integration/ -count=1` passes;
  - the 1.6 test passes, both subtests;
  - `TestVolumeForceDetachOnUnreachableNode` passes unchanged.
  - Evidence (lead-developer): controllers/storage.go `reconcileVolumeMigration` accepts `detaching` like `attached`
    (the home-node safeguard is unchanged). `go test ./controllers/ ./integration/ -count=1` passes;
    `TestStorageControllerMigratesDetachingLikeAttached` (`network` and `no_home_node`) and
    `TestVolumeForceDetachOnUnreachableNode` pass unchanged. BACKUP_GRAPH.md (migration line, `DetachVolume` nil-for-unheld
    note, shared-attach paragraph) and CONTROLLER_DATA_FLOW_GRAPH.md (storage row, instance-gc: never writes
    `observed/volume/`) updated.
- [x] 6.2 `TestVolumeStatusShowsReleasedAndDetachingVolumes` passes. Change the renderer only if 1.7 failed on the
  base. Verify: `go test ./cmd/cca/ -count=1 -run TestVolumeStatus` passes.
  - Evidence: 1.7 recorded the test passing on the base, so the renderer is unchanged. `go test ./cmd/cca/ -count=1 -run
    TestVolumeStatus` passes.

## 7. Deploy check strict again (lead-developer, trial by the main session)

- [x] 7.1 In `test/e2e/volume_recreation_checks.sh`:
  - for an exclusive volume, `volume_check_attachment` also returns `state` and `instance`;
  - `volume_check_assert_mount` requires `attached` and the checked instance, before and after the restart;
  - the bind-mount and marker checks are kept unchanged;
  - the M326 comment at line 44 is updated;
  - design/TESTING.md's paragraph on `deploy-run:volume-survives-recreation` says what the check proves now.

  Verify: `bash -n` and `shellcheck` pass on the script.
  - Evidence (lead-developer): `bash -n test/e2e/volume_recreation_checks.sh` and `shellcheck` print nothing (rc 0).
    `volume_check_attachment` now prints `<node> <host path> <state> <instance>` (`-` for no instance);
    `volume_check_assert_mount` fails unless the state is `attached` and the instance is the checked one, before and
    after the restart. The jq expression was run on sample JSON: an exclusive entry (`n1 /p attached redis-ab`), a
    released entry (`n1 /p available -`), a shared entry's attachment (`n2 /s attached redis-ab`) and an empty list
    (no output). Bind-mount and marker checks are untouched; design/TESTING.md says what the check proves now. Not run on
    the deploy VMs (task 7.2 is the main session's).
- [x] 7.2 Main session: run the changed check on the deploy VMs before it is committed, with M316's harness
  (`/home/bozhan/ccattler-handoff/m316/run_volume_check_on_deploy.sh`). The cluster runs the released build.
  - Record the result. On the released build the strict assertion is expected to fail on `redisdata` before the
    restart, because its record says `available` or names a replaced instance. That failure is the bug, and it shows
    the check now sees it.
  - Record the record's keys as read before the run.
  - A harness or script defect goes back to the lead developer and is recorded.

  Evidence (main session, 2026-12-17, as bojan via `ssh bojan@localhost`, from `/home/bojan/m326-volume-check`):
  - **Scripts.** The check and `local_admin_access.sh` were copied from de73963d, and their sha256 sums match the
    commit. The lead developer committed 7.1 before this run, which reverses the task's order. Nothing changed after
    the run, so the committed script is the one run here.
  - **Build.** Both VMs run `cca` built from 9a3367ac (`vcs.modified=false`). 9a3367ac..14c693be changes nothing
    under `agent/`, `controllers/`, `types/`, `cmd/` or `storage/`, so this is the released code.
  - **Record before the run** (probe mode, read only; log
    `/home/bozhan/ccattler-handoff/m326/volume-check-7.2-probe.log`):
    - running instance `ae8671c811` (redis) on `cca-deploy-worker-1`; its container binds
      `/var/lib/cca/volumes/redisdata`;
    - `redisdata`: state `available`, node `cca-deploy-worker-1`, instance `980a6508c1`,
      mount_path `/var/lib/cca/volumes/redisdata`, access `exclusive`, size `1Gi`.
  - **Run** (run mode; log `/home/bozhan/ccattler-handoff/m326/volume-check-7.2-run1.log`): exit 1, as expected.
    The failure reads "before restart: redisdata is recorded available naming 980a6508c1, want attached naming
    ae8671c811". The check stopped before the marker and the restart.
  - **Afterwards:** the record is unchanged, the same instance runs, and no marker is left in the host path.
  - No harness or script defect.

## 8. Main-session verification after each hand-back (CLAUDE.md, user decision 2026-12-13)

- [x] 8.1 The main session itself:
  - runs the tests and lint checks, including the etcd tier and `-race` on `./agent/`;
  - reads the implementation against every requirement in both spec deltas and against design.md decisions 1–14;
  - checks the failure table row by row;
  - looks for reachable cases the specs or tests missed, at least these:
    - a teardown entered again while its record is `detaching`;
    - two stale instances of one volume torn down in one cycle;
    - a consumer whose container exited but which is still placed;
    - a shared and an exclusive volume on one instance;
    - an agent restart while the pending set is not empty;
    - a storage-controller migration racing the finalize;
    - an older agent's unconditional detach during the upgrade.
  - checks the six implementation-approval conditions in design.md "User decisions", naming the test that holds
    each invariant. The base-only fixture counts only with its recorded run on the base worktree.
  - records its findings here, fixed or rejected, with one line of reasoning each.
  - Then it stops and brings the hand-back and this verification to the user. 9.2 starts only after the user's go.

  Evidence (main session, 2026-12-17, hand-back 43666c62..de73963d, checked at de73963d). NOT ticked: F1 and G1
  wait for the user, and deviations 1–7 are not yet in design.md "Recorded during apply".
  Ticked 2026-12-19 (user go): the user settled F1, G1 and deviations 1–7 on 2026-12-17 (below, and design.md
  "Recorded during apply"); 8.2 did the rework and 8.3 checked it.
  - **Scripts and logs.** `/tmp/claude-1000/s/081069637853/scratchpad/m326-8.1-tests.sh`, `m326-8.1-harness.sh`
    and `m326-8.1-spec-tests.sh`. Durable copy of the scripts and every output:
    `/home/bozhan/ccattler-handoff/m326/main-8.1/`.
  - **Tests and lint**, all exit 0:
    - `go test ./... -count=1`: 21 packages ok.
    - `go test -tags etcd_integration -short -count=1` on agent (41 s), store, store/etcdtest, controllers, types,
      types/volumetest and integration: ok.
    - `go test -race ./agent/`: ok, no `DATA RACE`.
    - `gofmt -l`, `go vet`, `golangci-lint run ./...` (also with `--build-tags etcd_integration`): nothing reported.
    - `openspec validate volume-attachment-ownership --strict`: valid.
  - **Harness fix b8ee3f51.** It runs two cycles of the owning node before the record is planted. On a base tree
    (14c693be plus fdb49e7e's test and scaffolding files and b8ee3f51's test file), both hand-over tests fail on
    their assertions, not on the harness:
    - volume_release_test.go:399, "state = available, want attached" and "instance = gate-1, want gate-3";
    - :403, "provider DetachVolume called 1 times, want 0";
    - :443, "the release never attempted the hand-over", for `placement_moved` and `declaration_removed`.

    The fix is legitimate and the tests are not inert.
  - **Tests named by the specs.** All 44 names (31 top-level) were extracted from both spec deltas and run with
    `-tags etcd_integration`. All pass except two, and both are absent by design:
    - `TestAgentDetachSavesRecordInOneTransaction` was deleted with its REMOVED requirement (D2);
    - `TestAgentWaitsOnUnknownVolumeState/detaching_released_agent_own_node` is the base-only fixture. Its run on
      the base worktree is recorded in 1.3.

    No FAIL, SKIP or panic. The group 1 tests on de73963d: 52 PASS. The concurrent test under etcd (`first`,
    `second`, `together`), 4 controller tests and the CLI test pass.
  - **`WriteObservedVolume`.** `go list -deps ./cmd/...` does not include `types/volumetest`, the function exists
    only in types/volumetest/volumetest.go:23, and only test files import the package.
  - **The six approval conditions:**
    1. The release compares only the record. Held by `TestBuildVolumeAttachTransaction`,
       `TestAgentAttachSavesWholeRecordInOneTransaction` (16 keys), `TestBuildVolumeHandOverTransaction`,
       `TestAgentHandOverRefusedWhenTargetChanged`, `TestAgentClaimRetriesAfterConflict`,
       `TestAgentReleaseRefusedWhenRecordChanged`, `TestAgentConcurrentReclaimOneWins` and the claim tests. F1
       below is a gap in its "a conflict leads to fresh reads and a new decision".
    2. `detaching` and crash recovery. Held by `TestAgentFinishesInterruptedReleaseAfterRestart` (before and after
       the provider detach, `consumer_running`, with `assertFinalizeComparesRecord`),
       `TestAgentWaitsOnUnknownVolumeState/detaching_other_node` and
       `TestVolumeStatusShowsReleasedAndDetachingVolumes`. The status reason reads "volume V is being detached from
       node N".
    3. The base-only fixture counts with its recorded run on the base worktree (1.3).
    4. A legacy stale record with no consumer is left alone. Partial, see G1.
    5. One-node exclusivity. Held by `TestAgentTwoInstancesOnOneNodeMountExclusiveVolume` and
       `TestAgentExclusiveVolumeAttachesOnOneNodeOnly`.
    6. The deploy check is not weakened: 7.1 requires `attached` naming the instance, and keeps the node, bind and
       marker checks. Run on the released build in 7.2; the closing evidence comes from 9.7.
  - **Reachable cases**, all handled by the code:
    - Teardown entered again while `detaching`: the release transaction is skipped and the hand-over runs from
      `detaching` (`TestAgentKeepsDetachingWhileContainerRuns`).
    - Two stale instances of one volume in one cycle: only the named owner releases, and the other leaves the record
      alone. By reading; no dedicated test.
    - A consumer whose container exited but which is still placed is a hand-over target (decision 4). Its restart
      finds the volume ready.
    - A shared and an exclusive volume on one instance: `TestAgentReleaseFindsVolumesWithoutInstanceServiceKey`.
    - Restart while pending: the set is lost. The running reclaim, earlier in the same cycle, and the first-cycle
      sweep recover (`TestAgentFinishesInterruptedReleaseAfterRestart`). A refused sweep hand-over is covered by
      the running reclaim or by the consumer's own start.
    - A storage-controller migration racing the finalize: the finalize is refused and the release ends correctly.
    - An older agent's unconditional detach during the upgrade: the Migration Plan gap. The reclaim repairs it after
      the upgrade (`TestAgentReclaimsLegacyRecordOfRunningInstance`).
    - A placed instance is never torn down in the stale loop, so a hand-over target cannot be torn down in the same
      cycle.
  - **Findings:**
    - **F1, OPEN, user decision (the design contradicts itself).** A refused finalize clears the pending entry
      (agent/volume_release.go:250–253).
      - Effect: the record stays `detaching`, naming a gone instance, until the agent restarts (first-cycle sweep)
        or a consumer on the node claims it.
      - Trigger: a key outside ownership changes between step 4's read and the finalize:
        - the size Put after a resize (controllers/storage.go:591);
        - the `last_snapshot` Put after a snapshot (:597);
        - a type or size change from `cca apply` (:234, :281).
      - The failure table's row "Finalize refused" (design.md:541) names only the migration and an operator. That
        premise is incomplete, and the row contradicts decision 6 ("on refusal: no retry, since step 4 of the next
        attempt reads the new owner", :276) and condition 1.
      - Impact with the production backends (local, NFS): `cca get volumes` shows `detaching` until the agent
        restarts, and a consumer on the same node claims it normally. With `cca run`'s simulator, other nodes wait
        until the restart.
      - Recommendation: keep the entry pending on a refusal, so the sweep's fresh read either ends the release for
        a new owner or finishes it. Add a subcase to `TestAgentReleaseRefusedWhenRecordChanged` where the other
        writer changes only `size`, expecting `available` with the new size. Change the table row as a recorded
        decision.
    - **G1, OPEN, user decision (test gap, condition 4).** No test plants a legacy record on the agent's own node
      with no consumer, restarts the agent and asserts that nothing is written. Two such records: `available` naming
      a stopped instance, or `attached` naming an unplaced one.
      - By reading, nothing writes it: the sweep acts only on `detaching`; the reclaim acts only for a running
        instance that declares the volume; the start acts only for a placed declaring instance; the teardown acts
        only on records naming the torn-down instance.
      - Partial evidence: `TestAgentNeverReclaimsRecordOfAnotherNode` and
        `TestAgentStoppedInstanceCannotReleaseOthersAttachment/{no_instance,other_node}`.
      - Recommendation: a guard test and a spec scenario.
    - **F2, rejected.** The reclaim path skips the data-node wait, but node = self with `home_node` ≠ self is not
      reachable. `home_node` is written only by the attach transaction, when absent, after that wait; network
      records get none; and no command sets it.
    - **F3 (deviation 7), recommended for acceptance.** The hand-over from `detaching` ignores the path returned by
      `AttachVolume`, so decision 5's "under decision 3's rules" path check is missing. The hand-over writes no path,
      and the consumer's container already mounts the recorded path. The check would only turn a working hand-over
      into a stuck `detaching`.
    - **Deviations 1–6 of the lead developer, for design.md "Recorded during apply" (user decision).** The lead
      developer did not record them. Each matches the decisions' intent:
      1. The provider attach is undone only if the provider did not hold the volume before, so an old running
         instance is never detached under. An `IsAttached` error counts as "not held"; the local provider never
         errors.
      2. The target's declaration is read with a Get of `KeyDesiredServiceVolume`, for its revision, not through
         `lookupServiceVolumeMountsFromStore`.
      3. `BuildVolumeHandOverTransaction` also returns a bool, false when a revision is ≤ 0.
      4. The pending set is a map dated by cycle, so the sweep skips a retry in the same cycle.
      5. A `cycleView` parameter, with 8 test call sites updated.
      6. The path and no-create rules apply only when the data node is this node, the correct reading of
         decision 3.
    - **Nit, rejected for now:** CALL_GRAPH.md:414 still says "moves" (plan tense). It is fixed with the next
      rework if there is one.
    - **Unreachable, no finding:** a failed shared-volume `DetachVolume` clears the pending entry without retrying
      the provider, but NFS `DetachVolume` (storage/nfs.go:129) never returns an error.
  - **User decisions, 2026-12-17:** F1, G1 and all seven choices approved, with two precision requirements, as one
    rework round with the CALL_GRAPH fix; then review 9.2. F2 rejected. Recorded in design.md "Recorded during apply",
    "Hand-back check (task 8.1)", and in decisions 5, 6 and 8, the transaction table and the failure table.
- [x] 8.2 Rework round (lead developer), test-first. Each new test or subcase runs before its fix and is recorded
  failing, unless it is a guard; a guard is recorded passing on the base 14c693be and on de73963d.
  - **F1 test.** A subcase of `TestAgentReleaseRefusedWhenRecordChanged`: another writer changes only `size` just
    before the `available` write. It asserts:
    - the first finalize is refused;
    - no other write of `available` happens in the cycle of the refusal;
    - a later cycle commits a finalize that compares all 16 keys, `size` at its revision after the change;
    - the record ends `available` with no instance, its node, host path, home node and locality unchanged, and the
      new size;
    - the provider no longer holds the volume.

    `before_available` also asserts that the provider's `DetachVolume` is not called after the refusal. A spec
    scenario names the subcase.
  - **F1 fix.** A refused finalize keeps the volume pending, dated by the cycle (decision 6, step 6). Nothing else
    in the release changes.
  - **G1 guard test and spec scenario** (condition 4; design.md, 8.1 decision 2). Node-local records on node N, in
    turn `available` naming a stopped instance and `attached` naming an instance not placed on N. No instance on N
    declares the volume, and an instance on node M declares it. N's agent starts a new process and runs several
    cycles, and M's agent reconciles. It asserts:
    - every record key keeps its value, and no write touches the record;
    - N's provider `DetachVolume` is called zero times;
    - M's start is called zero times, and its reason names N.
  - **Undo safeguard** (design.md, 8.1 decision 3.1). `IsAttached` failing counts as held. A test covers a refused
    hand-over from `detaching` in three cases:
    - the provider held the volume before: it still holds it;
    - it did not: the attach is undone;
    - `IsAttached` fails: nothing is undone.

    Spec: the hand-over requirement's refusal scenario names it.
  - **Path safeguard** (design.md, 8.1 decision 3.7). A subcase of `TestAgentHandOverRefusedWhenTargetChanged`: only
    `mount_path` changes between the read and the commit. The hand-over is refused and the record keeps the other
    writer's values.
  - **Documentation.**
    - CALL_GRAPH.md:414 is written in the present tense.
    - CALL_GRAPH.md says what a refused finalize and the undo now do.
    - The comments, Flow 41 and design/storage.md agree with the code.
  - **Verify.** Lint, `go test ./...`, the etcd tier, `-race` on `./agent/`, and
    `openspec validate --strict`. Evidence goes to `/home/bozhan/ccattler-handoff/m326/rework-8.2/`.
  - Evidence (lead-developer; tests commit 5ef3d1ee, fix and docs after it; logs in `/home/bozhan/ccattler-handoff/m326/rework-8.2/`). NOT ticked.
    - **Before the fix** (`prefix-new-tests.log`, HEAD e5238716 plus the new tests): `TestAgentReleaseRefusedWhenRecordChanged/size_before_available`
      FAILS on an assertion (volume_release_test.go:356, only the refused finalize exists, no later committed one);
      `TestAgentRefusedHandOverUndoesOnlyItsOwnAttach/is_attached_fails` FAILS (:674 DetachVolume called 1 time, want 0; :677
      provider not holding the volume). Guards, passing before: `held_before`, `not_held_before`,
      `TestAgentHandOverRefusedWhenTargetChanged/mount_path_changed` (refused, record keeps the other writer's values, the
      target neither stopped nor restarted), `before_detaching`, `before_available` (now also: no write and no DetachVolume
      after the refusal).
    - **G1 guard** `TestAgentLeavesStaleRecordWithoutConsumer` (both subcases, node-local data on node-1, planted records,
      node-2's instance waits naming node-1) passes on base 14c693be (worktree with the test files and scaffolding only;
      `g1-base-command.txt`, `g1-base-14c693be.log`) and on de73963d (`g1-de73963d.log`); worktrees removed with `git worktree remove`.
    - **Fix:** agent/volume_release.go `finishExclusiveRelease`: a refused finalize calls `markReleasePending` and returns
      (not clearing); the sweep of a later cycle rereads the record. agent/volume_attach.go `providerHoldsVolumeHere`: an
      `IsAttached` error counts as held. Comments, CALL_GRAPH.md (refused finalize, undo, "moves" now "lives"), Flow 41 and
      design/storage.md match. Specs: scenario "A key outside the ownership changes before the release is saved", an AND on
      "The other instance stops qualifying before the commit" naming `TestAgentRefusedHandOverUndoesOnlyItsOwnAttach`, the
      scenario "A stale record with no consumer on its node is left alone" and its SHALL sentence (the requirement text was
      shortened to stay under the 500-character warning of `--strict`; meaning kept).
    - **After the fix:** the new tests pass. `gofmt -l .` empty; `golangci-lint run ./...` and with `--build-tags etcd_integration`:
      0 issues; `go test ./... -count=1`: 21 ok, 0 FAIL (`go-test-all.log`); `go test -tags etcd_integration -short` on agent, types,
      controllers, store, integration: ok (`etcd-tier.log`); `go test -race ./agent/`: ok, 0 DATA RACE (`race-agent.log`);
      `openspec validate volume-attachment-ownership --strict`: valid.
- [x] 8.3 Main-session check of the 8.2 rework, the same way as 8.1:
  - rerun the tests;
  - read the code against design.md "Recorded during apply" (8.1 decisions 1–3, both precision requirements);
  - confirm that each new test fails without its fix, or that each guard passes on the base;
  - record the findings here.

  Then review 9.2 begins (user's go of 2026-12-17).

  Evidence (main session, 2026-12-17). Commits 5ef3d1ee (tests) and cd9a9461 (fix, specs, docs), plus the
  requirement text restored below. Logs are in `/home/bozhan/ccattler-handoff/m326/main-8.3/`.
  - **Rerun on cd9a9461** (`summary.txt`, all exit 0):
    - `gofmt -l .` prints nothing;
    - `golangci-lint run ./...` and with `--build-tags etcd_integration`: 0 issues;
    - `go test ./... -count=1`: 21 packages ok;
    - `go test -tags etcd_integration -short` on agent, types, controllers, store and integration: ok;
      `TestAgentConcurrentReclaimOneWins` with `-v` shows the etcd subtests `first`, `second` and `together` running, not
      skipped (`concurrent-etcd.log`);
    - `go test -race ./agent/`: ok;
    - `openspec validate --strict`: valid;
    - the four new and extended tests, verbose: every subcase passes (`new-tests-head.log`).
  - **Before the fixes**, on 5ef3d1ee (`new-tests-prefix-5ef3d1ee.log`):
    - `size_before_available` fails at volume_release_test.go:356: only the refused finalize exists;
    - `is_attached_fails` fails at :674 (DetachVolume called once, want 0) and :677 (the volume is no longer held);
    - every other subcase passes, including `held_before`, `not_held_before`, `mount_path_changed` and both G1 subcases.
  - **The G1 guard on the base.** Both subcases pass on 14c693be (`g1-base-14c693be.log`) and on de73963d with the
    5ef3d1ee test files (`g1-de73963d.log`). The base tree is built like this (`g1-base-tree-production.txt`):
    - the agent's production code of 14c693be;
    - the additive `types/state.go`, `types/volume_record.go` and `types/volumetest`. The only existing function they
      change, `BuildVolumeAttachTransaction`, moves to `recordCompares`, which compares the same keys;
    - the agent test files of 5ef3d1ee. Five unrelated test files that call post-base functions (the three
      `move_gap*` files, `moved_instance_test.go` and `secret_api_test.go`) are kept at the base, and
      `volume_release_test.go` comes from de73963d (the undo test calls `markReleasePending`, which the base lacks).
  - **The guards are not inert** (mutations in a scratch worktree only, since removed):
    - G1 with the consumer kept on node-1 fails on the claim write (:349 record changed, :351 one write)
      (`g1-mutation-consumer-kept.log`);
    - a hand-over that skips the `mount_path` compare fails `mount_path_changed`: :522, the record handed over; :524,
      the old instance stopped (`path-mutation-no-mount-path-compare.log`).
  - **Precision 1, undo only what this operation acquired.** Every undo goes through `undoProviderAttach` with
    `providerHeldBefore` read before `AttachVolume`: claim and reclaim at volume_attach.go:121/138/161, the
    hand-over at volume_release.go:176/186. From `attached` the hand-over sets it to true, so nothing is undone. An
    `IsAttached` error counts as held (volume_attach.go:170).
  - **Precision 2, the hand-over path.** The hand-over compares the 16 record keys, `mount_path` included
    (`recordCompares`, types/volume_record.go:279), and writes only `state` and `instance` (:283–284). The container's
    bind source is the recorded `mount_path` (`lookupVolumeHostMountPath`, agent/agent.go:1997).
  - **F1.** A refused finalize calls `markReleasePending` and returns (volume_release.go:252–258). The sweep of a
    later cycle rereads the record, and the test shows a finalize that compares all 16 keys at their current
    revisions. A second provider `DetachVolume` on the retry is harmless: the local provider's detach is idempotent
    (storage/local.go:128).
  - **Fixed in the main session: spec text outside the approval.** To stay under the 500-character warning, cd9a9461
    rewrote the approved requirement "An old record is reclaimed by the instance placed with its data":
    - "SHALL do this once per agent process" became "does this";
    - "SHALL NOT claim a record `attached` or `detaching` on another node" became "a record on another node". That
      contradicts the scenario "Two agents attempt the recovery", where node B attaches a network-backed record that
      is `available` on node A.

    The text is restored verbatim from e5238716. The user approved a scenario for G1, not a requirement change, so
    the added sentence is dropped and the scenario carries the behaviour. `validate --strict` passes. The 8.2 evidence
    note above still describes the dropped sentence.
  - **Nits, left for the review rework (comments and spec wording only):**
    - the `onlyPath` field comment says "the next cycle hands over from a fresh read", but the subcase stops after the
      refused cycle;
    - the doc comment of `TestAgentHandOverRefusedWhenTargetChanged` still names two changes and "the next cycle
      releases the volume";
    - the last AND of the F1 scenario cites `before_available`, but its test line names only `size_before_available`.
    - **Fixed** in ac19dea9 by `lead-developer` (user's go 2026-12-17). It changed comments and spec wording only,
      with no production file. The main session confirmed that the new comments match the test's assertions, then
      reran the checks (`/home/bozhan/ccattler-handoff/m326/main-nits/`):
      - `gofmt` is clean and `golangci-lint` on agent reports 0 issues;
      - both tests pass with all six subtests;
      - `openspec validate --strict` is valid.
  - **Observation, not a finding.** `handOverVolume` also undoes its own attach when the transaction returns an
    error, whose outcome is unknown; the claim keeps the attach on an error. This is within precision 1, since only
    the hand-over's own attach is undone. With the local provider, the only production provider of exclusive volumes,
    the undo clears an in-memory marker and never touches data. It predates this rework (groups 4.x).

## 9. Closing checks

- [x] 9.1 Lint and unit tests:
  - `gofmt -l agent/ types/ controllers/ cmd/` prints nothing;
  - `golangci-lint run ./...` and `golangci-lint run --build-tags etcd_integration ./...` report 0 issues;
  - `go test ./... -count=1` and `go test -tags etcd_integration -short ./... -count=1` pass;
  - `openspec validate volume-attachment-ownership --strict` passes.

  Record the commit and the results.
  - Done 2026-12-17 by the main session on c571522e, with a clean tree. The code is the same as 56ee73cb; the later
    commits change only tasks.md. Script: `/tmp/claude-1000/s/633193911877/scratchpad/m326-9.1-checks.sh`. Logs:
    `/home/bozhan/ccattler-handoff/m326/main-9.1/`. Every command exited 0:
    - gofmt printed nothing;
    - golangci-lint reported 0 issues, plain and with `etcd_integration`;
    - `go test ./...`: 21 packages ok, 0 FAIL;
    - the etcd tier over all packages: 22 ok, 0 FAIL (etcd v3.5.16);
    - `openspec validate --strict`: valid.
- [x] 9.2 Independent review: `code-reviewer` (Opus, effort high) on the milestone diff, against the specs, the design
  and this checklist.
  - It runs the group 1 tests on the base commit and confirms that the ones recorded failing fail there.
  - `security-audit` is not required: there is no auth, secrets, enrollment or network-facing change.
  - At most two rounds. After each round, the main session stops and waits for the user's go. Each finding is
    recorded as fixed or rejected, with one line of reasoning.
  - Round 1, 2026-12-17: `code-reviewer` (Opus, effort high) on 14c693be..0c6dcb4f. Verdict APPROVE, with no
    Critical, High or Medium finding. Logs are in `/home/bozhan/ccattler-handoff/m326/review-9.2/`.
    - **Codex did not run.** The adversarial review stopped on a usage limit ("try again at Dec 18th, 2026 10:18
      PM", `codex.log`), so the round covers the reviewer's own pass only. Not ticked: the user decides whether
      Codex runs later.
    - **User decision, 2026-12-17:** "Codex is not accessible". It is not rerun (the scheduled rerun was
      cancelled), and it stays recorded as unavailable, not as a failed review. 9.2 closes on the reviewer's own
      passes: round 1 and its follow-up, both APPROVE.
    - **Suspicions the reviewer traced and dropped**, each failing an admission criterion:
      - a failed attach during a hand-over after a restart (simulator only);
      - an instance that claims a volume but never gets a container (predates the diff);
      - storage cleanup and a `detaching` record;
      - a shared detach that fails and is never retried;
      - an instance that moves away and comes back (safe: `cleanupStaleVolumeGateState` clears
        `volumeRepairsChecked`, agent/volume_gate.go:121).
    - **Group 1 on base 14c693be.** The reviewer built its own base tree: base production code, the HEAD tests, and
      a test-only no-op `markReleasePending` shim for the undo test. Results (`base-group1-agent.log`,
      `base-first-failing-assertions.txt`):
      - every test recorded as failing on the base fails there on an assertion, with no build error;
      - the read-failure test panics at agent/agent.go:2023, the approved exception;
      - every recorded guard passes;
      - the base-compat fixture passes on an unmodified base worktree;
      - two results expected for the base: `mount_path_changed` fails (:520, the base has no hand-over) and
        `size_before_available` fails (:351).
    - **At 0c6dcb4f**, all ok, no data race (`head-unit.log`, `head-etcd-tier.log`, `head-race-agent.log`):
      - unit tests on agent, types, controllers and cmd/cca;
      - the etcd tier on agent, types, controllers, store and integration;
      - `-race` on agent.
    - **Main-session check of the report.** The logs exist and match the report. The tree is clean on 0c6dcb4f,
      with only the master worktree left.
  - Round 1 follow-up, 2026-12-17 (user's request): the same `code-reviewer` reviewed 0c6dcb4f..0d9c3c2c, the nits
    fix ac19dea9 and the tasks.md records. It is counted inside round 1, because the nits came from the
    main-session check and not from a review finding. Verdict APPROVE, no Critical, High or Medium finding. Codex
    was not run, by request. Logs are in `/home/bozhan/ccattler-handoff/m326/review-9.2/nits/`.
    - Only test comments, one spec Test line and tasks.md changed; no production file.
    - The new comments match the assertions.
    - All 47 tests named in the spec exist (`spec-test-missing.txt` is empty). 46 pass in the etcd tier at 0d9c3c2c.
      The 47th, `detaching_released_agent_own_node`, is marked "on the base commit only" and passed in round 1's
      base-compat run.
    - The approved requirement text is byte-identical to e5238716 (sha256 c070d6b3…).
    - Lint and `openspec validate --strict` are clean.
    - The main session checked these logs against the report.
- [x] 9.3 Patterns review: a separate `code-reviewer` run on the diff, against design/Anti-pattern.md and its
  references. Record each finding as fixed or rejected.
  - Round 1, 2026-12-17: a fresh `code-reviewer` (Opus, effort high) on 14c693be..7e294666, run on the user's go.
    Verdict REQUEST CHANGES: one Medium finding, one finding for the user to decide and one Low. Report:
    `/home/bozhan/ccattler-handoff/m326/m326-patterns.md`; logs in `/home/bozhan/ccattler-handoff/m326/patterns-9.3/`.
    - **Codex** was tried once and hit its usage limit (until 2026-12-18 22:18); 0 Codex findings were discarded.
    - **Commands, all clean:**
      - `go build ./...`;
      - `go vet` and `golangci-lint` (plain and with `etcd_integration`) on agent, types and controllers;
      - `gofmt`.
    - **Finding 1 (Medium): a pending shared-volume entry is never pruned. Confirmed by the main session; open,
      waiting for the user's go on a rework.**
      - Code: `sweepVolumeRecord` (agent/volume_sweep.go:62–64) sets `open` for every attachment of this node,
        before it skips the placed or running ones. The prune at :50–53 therefore keeps the entry while another
        instance of the node holds the volume.
      - Trigger: `deleteSharedAttachment` deletes instance X's attachment, then its scan of the node's remaining
        attachments fails (agent/volume_release.go:271–274) and marks the volume pending. Instance Y on the same
        node still uses the volume.
      - Impact: decision 8 runs the sweep "on every cycle while the set is not empty", so every cycle reads all of
        `observed/volume/` for as long as Y runs. It clears only when Y's own attachment is released. No data
        impact: X's attachment is gone, and with Y left no detach is due.
      - Attribution: the pending set and the sweep are new in M326.
      - Evidence: the reviewer's probe test (`probe_test.go.txt`, `probe-pending.log`) fails after 20 cycles with
        the entry still pending, 20 full scans, and X's attachment deleted. The main session read the probe: it
        uses the production functions, and its only fault is the read under the node-attachment prefix.
    - **Finding 2: `types/volumetest` does not meet the tagged test-harness exception. Confirmed; goes to the user.**
      - The exception is in design/Anti-pattern.md "No Dead Code" (M304 D3). The package has no test-only build
        tag (condition 1), and `go build ./...` compiles it (condition 3).
      - Condition 2 holds: only test files import it (agent and controllers tests, `types/observed_volume_test.go`).
      - `go list -deps ./cmd/...` excludes it, but no test or CI step enforces that.
      - Decision 12, which the user approved, chose this package with `store/etcdtest` as its precedent, but did not
        address the four conditions: a conflict between an approved decision and a project rule.
      - Tagging it would also tag its importers, among them agent/agent_test.go (2598 lines). Their unrelated tests
        would leave the plain `go test ./...` tier.
    - **Low (recorded only): a call-order slip in the graph.** CALL_GRAPH.md:80 still lists "instance data" in the
      removal step before volume step B. The code runs `finishVolumeReleases` before
      `removeInstanceDataIfSupported` (agent/agent.go:1135–1138). M326 moved the volumes out of that line and left
      "instance data" in it.
    - **Checked with no finding:**
      - the four transaction builders share `recordCompares` and `ExclusiveVolumeRecordKeys`;
      - the moved code is deleted, not wrapped;
      - every added function has a caller, no magic number or lock was added, and iteration is sorted;
      - `executeReconciliationCycle` is 120 lines, but it was already 117 at the base.
  - User decisions 2026-12-17: one consolidated rework of all three, with option (a) for finding 2. Recorded in
    design.md "Patterns review 9.3, user decisions". Tasks 9.4–9.6.
- [x] 9.4 Patterns rework round (lead developer), test-first. Each new test runs before its fix and is recorded
  failing; the specs do not change.
  - **Finding 1:**
    - A regression test from the reviewer's 20-cycle probe (`patterns-9.3/probe_test.go.txt`), following the
      sequence in design.md. It asserts:
      - the entry clears;
      - the second instance's attachment stays;
      - the provider detaches the volume zero times;
      - after the store heals, there is at most one full read of `observed/volume/`.
    - Then the sweep fix, decision 8 as amended.
  - **Finding 2:** a guard test that fails when:
    - a production Go file imports `types/volumetest`; or
    - a release executable's dependency graph contains it. The release executables are every `go build` target and
      tag set in release.yml, and the test also fails when release.yml has one it does not check.

    The test is shown to fail on a planted violation, which is then removed. The exception is documented in
    design/Anti-pattern.md and design/TESTING.md.
  - **Low:** the CALL_GRAPH.md teardown order, graph only.
  - Verify: gofmt; golangci-lint plain and with `etcd_integration`; `go test ./...`; the etcd tier on the changed
    packages; `-race` on agent; `openspec validate --strict`.
  - Evidence (lead-developer; logs in `/home/bozhan/ccattler-handoff/m326/rework-9.4/`):
    - **Finding 1.** Test `TestAgentSharedVolumePendingEntryClearsWhileAnotherInstanceUsesIt` (agent/volume_sweep_test.go),
      committed alone as 2846ee62. It drives X's removal through real cycles (NFS provider wrapped for DetachVolume counts;
      a fault on the node's attachment scan only, cleared after the cycle). Failing before the fix
      (`finding1-before-fix.log`): "the volume is still pending after 20 healthy cycles" (volume_sweep_test.go:99) and
      "full reads of observed/volume/ after the heal = 20, want at most 1" (:108). Fix in agent/volume_sweep.go
      `sweepVolumeRecord`: an attachment of a placed or running instance no longer sets `open`; only an attachment the sweep
      deletes or defers in this cycle does. Passes after (`finding1-after-fix.log`): entry cleared, Y's attachment kept,
      DetachVolume 0 times, at most one full read. The exclusive path and the pending state are unchanged; Flow 41,
      storage.md and the graph already described the prune compatibly (CALL_GRAPH.md gets one added sentence).
    - **Finding 2.** types/volumetest/volumetest_guard_test.go (plain tier): `TestNoProductionFileImportsVolumetest`
      (go/parser ImportsOnly over every non-test file outside the package), `TestNoReleaseExecutableDependsOnVolumetest`
      (`go list -deps [-tags T] <target>` for each `go build` line of release.yml: ./cmd/cca plain, cloudprovider, ebpf, and
      ./cmd/k8s-to-cca) and `TestParseReleaseBuildTargetsRejectsWhatItCannotRead` (an unreadable build line or none fails).
      Planted violations, never committed and removed: a blank import in a scratch package fails the first test
      (`planted-1-only-production-import.log`); one in controllers/zz_plant.go fails the first test and the second for
      ./cmd/cca with no tag, cloudprovider and ebpf (`planted-2-release-dependency.log`). Documented in
      design/Anti-pattern.md "No Dead Code" (exception, three conditions, guard names, package list), design/TESTING.md (new
      row) and the volumetest package comment.
    - **Low.** CALL_GRAPH.md removal line no longer lists instance data; `removeInstanceDataIfSupported` follows volume
      step B. INSTANCE_LIFECYCLE_GRAPH.md already had that order.
    - **Checks.** gofmt clean; `golangci-lint run ./...` and with `--build-tags etcd_integration`: 0 issues;
      `go test ./... -count=1`: 21 ok, 0 FAIL; `-tags etcd_integration -short` on agent and types: ok; `go test -race ./agent/`:
      ok, 0 DATA RACE; `openspec validate volume-attachment-ownership --strict`: valid.
- [x] 9.5 Main-session check of the 9.4 rework, the same way as 8.3:
  - the regression test fails on the commit before the fix and passes after it;
  - the second instance's attachment is preserved, and the provider never detaches it;
  - the dependency guard catches a production import and a release dependency, each planted in a scratch worktree;
  - the reruns of the 9.4 checks;
  - findings recorded here.
  - Done 2026-12-17 on 56ee73cb. Script `/tmp/claude-1000/s/633193911877/scratchpad/m326-9.5-checks.sh`; logs in
    `/home/bozhan/ccattler-handoff/m326/main-9.5/`. Scratch worktrees were removed, and only the master worktree is
    left.
    - **Before and after.**
      - On 2846ee62, the test-only commit, the regression test fails at volume_sweep_test.go:99 (still pending
        after 20 healthy cycles) and :108 (20 full reads, want at most 1).
      - At 56ee73cb it passes 5 times out of 5 (`-count=5`).
    - **The surviving attachment, by mutation in scratch worktrees.**
      - Deleting every attachment of the node in the sweep fails the test's setup at :84, since the first-cycle sweep
        removes an attachment of a placed instance.
      - Deleting them only while an entry is pending gets past the setup and fails at :102 ("the surviving
        instance's attachment was deleted") and :105 (DetachVolume called 1 time, want 0). Both assertions bite.
    - **Reading the fix (agent/volume_sweep.go:63–71).**
      - An attachment of a placed or running instance is skipped before `open` is set. The exclusive `detaching`
        branch is unchanged.
      - Reachable cases, all handled:
        - X's attachment delete failed: X is neither placed nor running, so the next sweep deletes it and clears the
          entry.
        - X placed here again: its attachment belongs to a placed instance, so the entry is dropped and X's start
          owns it.
        - Y leaves later: Y's own teardown deletes its attachment and detaches when none is left.
      - No teardown work is dropped. A pending entry left by a failed provider detach with no attachment left was
        already dropped before the fix (`open` false); round 1 of 9.2 discarded it.
    - **The guard, with plants in scratch worktrees:**
      - an untagged import in agent fails the import test and the release test for ./cmd/cca with no tag,
        `cloudprovider` and `ebpf`;
      - an `ebpf`-tagged import in agent fails the import test, and the release test for the `ebpf` build only, so
        the release test follows the tags;
      - an import in a new package nothing imports fails the import test only; the release test passes.
    - **Reruns at 56ee73cb, all exit 0:**
      - gofmt; `go vet ./...`;
      - `golangci-lint`, plain and with `etcd_integration`;
      - `go test ./...` (0 FAIL);
      - the etcd tier on agent, types (volumetest included), controllers, store and integration;
      - `-race` on agent (0 DATA RACE);
      - `openspec validate --strict`.
    - **The 9.4 evidence note matches its logs and commits.** The docs were read: the Anti-pattern.md exception
      states the three conditions, the guard names and the package list; TESTING.md has one row; the volumetest
      package comment names the guard.
    - **Findings: none.** The test's setup does not assert that X's attachment is gone after the cycle. The fault
      fails reads only, so the delete cannot fail and the pending entry can only come from the scan; not a gap.
- [x] 9.6 Targeted patterns re-review: `code-reviewer` rechecks the three 9.3 findings and their fixes on the 9.4
  diff. This is round 2 of 9.3, the last one allowed. The main session stops after it and reports.
  - Round 2, 2026-12-17: the 9.3 `code-reviewer` (Opus, effort high) was resumed on 55cfe121..56ee73cb.
    - Verdict APPROVE: all three 9.3 findings are resolved and no new finding was admitted.
    - Report: `/home/bozhan/ccattler-handoff/m326/patterns-9.6/report.md`; logs are in the same folder.
  - **Finding 1: resolved** (agent/volume_sweep.go:64–71).
    - The reviewer ran the regression test on 2846ee62: it fails at :99 and :108 (`regression-on-2846ee62.log`).
    - On HEAD, the sweep, release, hand-over and shared tests pass with `-count=3` (`agent-head.log`).
    - The reviewer found no lost teardown work:
      - a failed delete of X's attachment stays open and is retried;
      - a stale X with a surviving container is marked pending again by its own teardown.
  - **Finding 2: resolved, option (a).**
    - The guard covers all 4 `go build` lines of release.yml with their tags, and an unreadable line or a missing
      one fails it.
    - All three main-session plants fail it as recorded in 9.5.
    - The four guard tests pass (`guard-head.log`).
    - The exception text, the TESTING.md row and the package comment match the guard.
  - **Low: resolved.** CALL_GRAPH.md:80–87 now matches agent.go.
  - **Codex:** tried once, hit the usage limit again (until 2026-12-18 22:18; `codex-start.log`). It is recorded as
    unavailable, not as failed, and 0 Codex findings were discarded.
  - **Main-session verification of the report:**
    - The cited logs exist and show what the report says: the regression fails before the fix; agent and guard
      tests are ok at HEAD; gofmt is clean; lint, plain and etcd, reports 0 issues.
    - volume_sweep.go:60–72 and CALL_GRAPH.md:80–87 match the report.
    - The tree is clean, and only the master worktree is left.
    - No finding to fix or reject.
  - 9.3 stayed unticked for the same reason as 9.2 until the user decided, 2026-12-17: "Codex is not accessible".
    Codex stays recorded as unavailable, not as a failed review. 9.3 closes on round 1 and this round 2, which
    approved.
- [x] 9.7 Closing run: a full Deploy Testbed run (M231 rule) on the final commit. Its job summary says `full run`, no
  check group is skipped, and every replay case runs. Record:
  - the run ID;
  - that the volume instances (airflow's local-path `redisdata` and `pgdata`, whoami's NFS volume) reach `running`;
  - that `deploy-run:volume-survives-recreation` passed with the strict assertion, before and after the restart;
  - `redisdata`'s record before and after the run. After the upgrade it is `attached` and names the running redis
    instance, which shows the D4 reclaim without a manual store edit;
  - that no agent log line shows a refused release, hand-over or finalize that the run did not provoke.

  Evidence (main session, 2026-12-19; logs under `/home/bozhan/ccattler-handoff/m326/closing-9.7/`):
  - **Run 50463160531** on baa76f4c, workflow_dispatch, attempt 1. Run summary inputs: `RUN_KIND: full`, workloads
    `airflow,whoami,whoami-multiport,gate-tls` (the default), `SKIP_CHECKS` empty, replay of all cases. The deploy
    and replay steps passed, so the summary reads "This is a **full run** and it passed". **Passed.**
  - **Volume instances running** (final cluster status in the run log): redis `17ec770717` on worker-1
    (`redisdata`, `attached`), metadata-db `d531dc1c0b` on ctrl (`pgdata`, `attached`), whoami `a6f02938fa` on
    worker-1 and `bb114c5c8f` on ctrl (`persistent-nfs-volume`, shared, `attached` with both attachments).
    **Passed.**
  - **`deploy-run:volume-survives-recreation`**, strict assertion: "before restart: redisdata is attached naming
    909b100a2c"; "after restart: redisdata is attached naming 17ec770717", both binding
    `/var/lib/cca/volumes/redisdata` at `/data` on worker-1, and the marker survived. **Passed.**
  - **Agent logs:** the cca-agent journals of all three VMs since 08:04 UTC contain no volume line except the
    startup "storage enabled" lines, so no refused release, hand-over or finalize and no reclaim retry. The
    WARN/ERROR lines are startup probes, agent restarts (`context canceled`) and the replay's `dummy://nginx` image.
    **Passed.**
  - **`redisdata`'s record before and after: D4 not shown, pending real-node verification.** The item assumed an
    in-place upgrade. `cluster_test.sh` cleans state first (it deletes `/var/lib/etcd`, every container and the
    node-local volume data), so the 7.2 record (`available`, naming `980a6508c1`) was erased and redis `1c0220ef01`
    created a new record at 08:07:21. User decision 2026-12-19 (design.md "Closing run 9.7"): D4 is shown by a
    manual in-place upgrade on the deploy VMs; 9.7 closes when that succeeds. Its evidence goes below.
  - **D4 on preserved real storage: manual in-place upgrade v1.118.0-beta → baa76f4c, 2026-12-19 09:10–09:18 UTC.
    Passed.** Logs `d4-1` … `d4-9` in the same directory; driver
    `/tmp/claude-1000/s/659468145127/scratchpad/m326_d4_upgrade.sh` (phases run as bojan).
    - Binaries: old `cca-ebpf` from the v1.118.0-beta release tarball (sha256 checked; build info `-tags=ebpf`,
      `vcs.revision=f86fec0b`; prints `cca v1.118.0-beta`); new built from a clean clone at baa76f4c
      (`-tags=ebpf`, `vcs.modified=false`; prints `cca dev`).
    - Old deploy: `cluster_test.sh --env deploy --skip-build --workload airflow --dataplane ebpf --skip-checks
      node-failure,multiport,warmzero,gate-tls` on v1.118.0-beta passed (exit 0; its volume check passed, the bug
      depends on timing). Probe: redis `597660547c` on worker-1, record `attached` naming it.
    - Legacy record made on the old build: one `cca restart 597660547c` → replacement `8c640ef50d` on worker-1 and
      the record `available`, node worker-1, `instance` `597660547c` (stopped), `/var/lib/cca/volumes/redisdata`
      (the M326 bug, as in 7.2).
    - Before the upgrade (09:17:30): that record; `8c640ef50d` running, binding `/var/lib/cca/volumes/redisdata` at
      `/data`; host directory on worker-1 inode 251182, born 09:12:28; marker `d4-marker-21452` =
      `d4-8c640ef50d-911413293`, written through `cca exec` and read on the host and in the container. No
      `redisdata` directory and no redis task on ctrl or worker-2. (The check's own marker is removed by the check,
      `volume_recreation_checks.sh:180`.)
    - Upgrade (Step 7 mirror, etcd, containers and volume data kept): agents stopped 09:17:43, server stopped,
      binary installed on all three VMs, server started, agents started 09:17:51.
    - After (09:17:53, the first poll): record `attached`, node worker-1, `instance` `8c640ef50d`, same host path,
      `nodes` `[cca-deploy-worker-1]` only. Redis `8c640ef50d` running with the bind source
      `/var/lib/cca/volumes/redisdata`; same directory (inode 251182, birth 09:12:28 unchanged, not recreated); the
      marker reads `d4-8c640ef50d-911413293` on the host and in the container. Agent journals: no volume line
      but the startup "storage enabled" lines on any node, no WARN about a reclaim, no other node names
      `redisdata`.
    - **Which path claimed: the start path (D1/D4 for a placed instance).** On a graceful stop the agent stops its
      containers (`performAgentShutdownCleanup` → `containerdRuntime.StopAll`, `cmd/cca/command_agent.go:560`): no
      redis task while the agents were stopped, the task PID went from 77354 to 79537, and the new agent logged
      "starting instance instance=8c640ef50d service=redis" at 09:17:51.854. The once-per-process running reclaim
      (`repairRunningInstanceVolumeFacts`) is reached only when containers outlive the agent (a non-graceful exit).
      An ordinary upgrade does not reach it, and this run does not show it; it is covered by
      `agent/volume_reclaim_test.go`.

## Workflow follow-up

- Release with `scripts/release.sh M326 <version>`. Then archive the change, syncing its specs into
  `openspec/specs/volume-attachment/` and `openspec/specs/persistent-volumes/`.
- Then M329.
