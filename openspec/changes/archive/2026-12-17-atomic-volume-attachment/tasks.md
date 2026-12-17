# Tasks

Milestone M320. See proposal.md. Requirements are in specs/volume-attachment/spec.md (new) and
specs/persistent-volumes/spec.md; decisions, including the user's D1–D4 of 2026-12-17, are in design.md. Each ticked
task records its evidence under its checkbox: command and result, commit, or run ID.

Who does what (CLAUDE.md):
- The `lead-developer` subagent (Sonnet, effort medium) implements groups 1–6 with `openspec-apply-change`.
- The main session:
  - writes the records (group 0) and verifies after each hand-back (group 7);
  - runs the closing checks (group 8);
  - handles the reviews and the release.
- The user pushes and dispatches the Deploy Testbed run.

The user's acceptance condition applies to every test where an instance must not start: the test counts the
runtime's `Start` calls for the instance and asserts zero. A `pending` state alone does not meet it.

D4's distinction applies to every test that plants a record: its name and doc comment say that it plants the
persisted state an older agent leaves, and does not reproduce the interruption.

## 0. Records (main session, before apply)

- [x] 0.1 milestones.md:
  - Phase 320 links `openspec/changes/atomic-volume-attachment/` and records D1–D4 (2026-12-17) in one line each.
  - The M320 table row's text covers the home-node gap too.
  - Verify: `grep -n "atomic-volume-attachment" milestones.md` finds the link, and
    `grep "^| M320 " milestones.md | awk -F'|' '{print NF}'` prints `5`.
  - Evidence (main session, 2026-12-17): the link is at milestones.md:291, followed by D1–D4. The row reads as
    above; the awk check prints `5`.

## 1. Tests first, recorded failing (lead-developer)

- [x] 1.1 Scaffolding so the tests compile on the base, with no behaviour: in `types`, add
  `KeyObservedVolumeLocality`, the typed enum `VolumeLocality` (`node`, `network`) and the exclusive record key list
  (design.md decision 1). In `agent/volume_gate_test.go`, `volumeFaultStore` gains a Transaction fault and a way to
  hold a transaction at a barrier. Verify: `go build ./... && go vet ./agent/ ./types/` passes.
  - Evidence (lead-developer, 2026-12-17): added `types.KeyObservedVolumeLocality`, `types.VolumeLocality`
    (`node`, `network`) and `types.ExclusiveVolumeRecordKeys` (16 keys); `volumeFaultStore` gained a
    `beforeTransaction` hook (fault, barrier, concurrent writer), a write log, read faults and a one-revision scan log.
    `go build ./... && go vet ./agent/ ./types/` passes. Test helpers: `agent/volume_attachment_helpers_test.go`.
- [x] 1.2 Agent tests for specs/volume-attachment:
  - `TestAgentAttachSavesWholeRecordInOneTransaction` (`node_local`, `network`);
  - `TestAgentAttachRefusedWhenRecordChangedAfterRead` (its three changes);
  - `TestAgentAttachRefusedAfterPlacementMoved`;
  - `TestAgentRecoversLegacyRecordAttachedToNoNode`;
  - `TestAgentRecordReadFailureIsNotMissingNode`;
  - `TestAgentNodeLocalAttachFollowsDataNode` (`data_elsewhere` with node `available`, node `attached` and migration
    source only; `data_here`);
  - `TestAgentRestoresMissingHomeNodeOfRunningInstance` (`node_local`, `network`);
  - `TestAgentHomeNodeRepairIsConditional`;
  - `TestAgentDetachSavesRecordInOneTransaction` (`committed`, `failed`).

  Every refusal test compares the whole record key by key before and after, and counts `Start` calls.
  Verify: each test is run on the base commit and fails on an assertion, not on compilation. Record the failure
  lines.
  - Evidence: `go test -count=1 -v -run '<names>' ./agent/` on the base; full output in
    `/tmp/claude-1000/s/181440488008/scratchpad/m320-group1.md`. Each fails on an assertion (no compile error, no panic):
    - `AttachSavesWholeRecordInOneTransaction/node_local`: "writes to the volume record = 8 [put … transaction home_node, delete migration_source], want exactly one transaction"; `/network`: 7 writes, same.
    - `AttachRefusedWhenRecordChangedAfterRead/{node_written,home_node_created,type_changed}`: "the attach never reached a commit transaction".
    - `AttachRefusedAfterPlacementMoved`: "the attach never reached a commit transaction".
    - `RecoversLegacyRecordAttachedToNoNode`: "the instance was not started: the record attached to no node was not recovered".
    - `RecordReadFailureIsNotMissingNode`: `status reason = "waiting for volumes", want it to name the read failure "store unavailable"`, then "the record was not recovered once reads succeeded".
    - `NodeLocalAttachFollowsDataNode/data_elsewhere/node_available`: node, state, home_node, instance, mount_path changed; "runtime Start called 1 times, want 0".
    - `…/data_elsewhere/node_attached`: `status reason = "waiting for volumes", want it to name node node-2` (record unchanged, no start).
    - `…/data_elsewhere/migration_source_only`: migration_source removed, state attached; "runtime Start called 1 times, want 0".
    - `…/data_here`: "writes to the volume record = 8 […], want exactly one transaction".
    - `RestoresMissingHomeNodeOfRunningInstance/node_local`: `home_node: key not found, want "node-1"`, `locality: key not found, want "node"`; `/network`: `locality: key not found, want "network"`.
    - `HomeNodeRepairIsConditional/{home_node_recorded_first,node_changed}`: "the agent never committed a home node repair".
    - `DetachSavesRecordInOneTransaction/committed`: "writes to the volume record = 3 [put root, put state, put size], want exactly one transaction"; `/failed`: "the detach never reached a commit transaction" and state changed attached to available.
  - Planted-record tests say so in their name or doc comment (D4); every test where an instance must not start asserts `Start` count 0.
- [x] 1.3 D4 test 3: `TestAgentConcurrentRecoveryOnlyPlacedNodeClaims` (design.md "Test plan" 3).
  - It runs on the memory store, plus an `etcd_integration`-tagged run on `store/etcdtest`.
  - It covers both commit orders and both commits released together. Agent B holds the placement read from before
    the move.
  - It asserts the winner is the placed node A, not just one of the two agents.
  - Verify: it fails on the base in both the plain and the tagged run (`go test -tags etcd_integration -run …`).
    Record the failure lines.
  - Evidence: `TestAgentConcurrentRecoveryOnlyPlacedNodeClaims` in `agent/volume_concurrent_recovery_test.go`; backends from
    `volume_recovery_backends_test.go` (memory) and, under `etcd_integration`, `volume_recovery_etcd_test.go` (memory and etcd).
    Subtests `<backend>/{placed_node_commits_first,stale_node_commits_first,commits_released_together}`.
    - Base, plain run (3 subtests) and `ETCD_BIN=…/etcd-v3.5.16… go test -count=1 -tags etcd_integration -run TestAgentConcurrentRecoveryOnlyPlacedNodeClaims ./agent/` (6 subtests, memory and etcd) all fail on assertions:
      `observed/volume/data/node: key not found, want "node-1"` (and instance, mount_path, home_node, locality) and
      `placed node node-1: runtime Start called 0 times, want 1`.
    - On the base nobody claims the record at all (the reported bug), so the base failure shows the winner is not A; the node-A winner assertion is exercised once group 4 lands.
    - `go test -race` on the plain run reports no data race.
- [x] 1.4 Persistent-volumes tests (D3):
  - add `TestAgentAttachTransactionFailureSavesNoPartialRecord`;
  - extend `TestAgentRepairsHalfWrittenExclusiveAttachment` with the whole-record assertion and the D4 doc comment;
  - delete `TestAgentRetriesExclusiveAttachAfterHostPathWriteFailure` and `TestAgentAttachReturnsVolumeRecordWriteError`.
    The spec's REMOVED entry records this as replacement by user decision D3, not as weakening.

  Verify: the new test and the extended assertion fail on the base. Record the failure lines.
  - Evidence: `TestAgentAttachTransactionFailureSavesNoPartialRecord` fails on the base with "the attach never reached a commit
    transaction"; `TestAgentRepairsHalfWrittenExclusiveAttachment` (extended; D4 doc comment) fails with "writes to the volume
    record = 9 […], want exactly one transaction". The two per-write tests are deleted, with `volumeFaultStore.failPuts` and its
    constant, which only they used (the lint `unused` check flagged them).
- [x] 1.5 Storage controller tests:
  - add `TestStorageControllerKeepsVolumeWithoutHomeNodeOnUnreachableNode`, with locality absent and `node`, over
    several cycles;
  - seed `locality = network` in the existing migration tests (design.md "Test plan").

  Verify: the new test fails on the base. The changed migration tests still pass on the base, which shows the seed
  only states their precondition.
  - Evidence: `TestStorageControllerKeepsVolumeWithoutHomeNodeOnUnreachableNode/{locality_absent,locality_node}` fail on the
    base: "cycle 0: the controller proposes a change to observed/volume/pgdata/state" (and migration_source, node, instance,
    mount_path), final state `migrating`. `seedNetworkLocality` is added to the five migration tests of design.md "Test plan"
    (`ForceDetachOnUnreachableNode`, `MigrationIdempotent`, `MigrationCompletesOnReattach`, `SnapshotBeforeMigration`,
    `SimultaneousResizeAndMigration`), and `go test -count=1 -run TestStorageController ./controllers/` shows each still passes on the base.
- [x] 1.6 Scheduler test: `TestSchedulerPinsToDataNodeWhenHomeNodeMissing` (`attachment_node`, `migration_source`,
  `not_pinned`). Verify: the first two subtests fail on the base; `not_pinned` passes there. Record which.
  - Evidence: `go test -count=1 -v -run TestSchedulerPinsToDataNodeWhenHomeNodeMissing ./scheduler/` on the base:
    `attachment_node` fails ("node-2 down: placed on "node-1", volume_home_node_unavailable reason false, want unplaced with that reason");
    `migration_source` fails ("placed on "node-1", want only the migration source node-2"); `not_pinned` passes
    (`network`, `shared`, `no_node_no_source`), as expected.
- [x] 1.7 Main-session check of group 1 (CLAUDE.md verification after a hand-back), and its rework.
  - Main session, 2026-12-17, on cc23eb09:
    - Only `types/keys_volume.go` and `types/state.go` change outside tests (the 1.1 scaffolding).
    - `/tmp/claude-1000/s/181440488008/scratchpad/m320-run-group1.sh` reruns every group 1 test. It gives the
      results recorded in 1.2–1.6, with no panic: the agent tests fail, the concurrent test fails 3/3 on memory and
      6/6 with the etcd tag, the controller test fails both subtests, the five seeded migration tests pass,
      `attachment_node` and `migration_source` fail, and `not_pinned` passes.
    - The spec wording matches what the tests fix: the reason names the read failure (spec line 89) and node X (line
      103), and later cycles make no further write (line 122).
    - Judgment calls of the hand-back, accepted:
      - all five migration tests seeded, as design.md "Test plan" names them;
      - the `failPuts` helpers that only the two removed tests used are deleted;
      - the message wording is the spec's;
      - agent B is driven through `reconcileDesiredInstance` with its stale placement revision.
  - Finding F1 (fix): in `TestAgentConcurrentRecoveryOnlyPlacedNodeClaims/*/placed_node_commits_first`, only B is
    held. B's record read can therefore come after A's commit, and then B never reaches a transaction. The spec's
    WHEN ("both agents read the record and then both commit") is not guaranteed in that order. The check "only a
    refused transaction" also passes when B made no transaction at all.
    - Rework: hold both agents at their commit in every order, so both reads come before either commit, then
      release them in the case's order. The write log records each transaction's outcome. The test asserts that B
      attempted the attach transaction, that it was refused, and that none of B's transactions committed.
    - Verify: the strengthened test still fails on the base, plain and with the etcd tag.
    - F1 rework evidence (lead-developer, 2026-12-17): both agents are held at their attach commit in every order and
      released in the case's order; the write log records each transaction's outcome (`committed`, `refused`, `error`).
      On the base the plain run (3 subtests) and the etcd-tag run (6 subtests) still fail on assertions, e.g. `placed node
      node-1: runtime Start called 0 times, want 1` and `stale node node-2 attempted no attach transaction that the
      store refused, want at least one`. `-race` on the plain run: no data race.
    - F1 checked by the main session, 2026-12-17: fixed.
      - `/tmp/claude-1000/s/181440488008/scratchpad/m320-f1-base.sh` runs the test files of 6385735a on cc23eb09
        (the group 1 tests and the scaffolding, no implementation). Plain: 3 of 3 subtests fail. With the etcd tag:
        6 of 6 fail. There is no panic. Every subtest reports both "attempted no attach transaction that the store
        refused" and "runtime Start called 0 times, want 1".
      - On 8ffe74a7, every group 1 test passes, plain and with the etcd tag.

## 2. Flows and schema before the code (lead-developer)

- [x] 2.1 `design/runtime-invariant-flows.md`: add design.md "Flow text" to Flow 26, and replace Flow 40's bullet
  "Interrupted attach (M316 2.5)". Verify: `grep -n "locality" design/runtime-invariant-flows.md` finds Flow 26, and
  Flow 40 no longer says "separate writes".
  - Evidence: `grep -n locality design/runtime-invariant-flows.md` finds Flow 26 (lines 1015–1025); `grep -c 'separate writes'` on the file prints 0 (Flow 40 bullet replaced).
- [x] 2.2 `design/etcd-schema.md`: the observed volume tree lists `home_node` and `locality`, with their writers.
  Verify: by grep.
  - Evidence: `grep -n 'home_node\|locality' design/etcd-schema.md` lists both keys under observed/volume (lines 75–76) with their writers.
## 3. The record in `types` (lead-developer; design.md decisions 1, 3, 9)

- [x] 3.1 `WriteObservedVolume` writes its keys in one transaction without compares. Verify: its existing tests pass,
  and a new types test shows that a failed transaction leaves no key behind.
  - Evidence: `WriteObservedVolume` now writes one transaction (types/codec.go). `go test ./types/ ./controllers/ ./integration/` pass its existing callers; new `TestWriteObservedVolumeFailedTransactionLeavesNoKey` passes.
- [x] 3.2 Add the attach transaction builder (compares over the record key list, absent = 0; ops from design.md
  decision 3) and the data-node function. Verify with types tests:
  - the builder emits one compare per listed key plus the guard it is given;
  - the total stays under 128 operations;
  - the data-node order is home node, then node, then migration source.
  - Evidence: types/volume_record.go (`ReadExclusiveVolumeRecord`, `BuildVolumeAttachTransaction`, `BuildVolumeRepairTransaction`, `VolumeDataNode`); `go test ./types/` passes `TestBuildVolumeAttachTransaction` (16 compares + guard, under 128, home node only when absent), `…RefusedAfterChange`, `TestBuildVolumeRepairTransaction`, `TestVolumeDataNodeOrder` (home, node, source).
## 4. Agent (lead-developer; design.md decisions 2, 3, 7, 8, 10)

- [x] 4.1 Replace the state-only read in `ensureVolumesAttachedForInstance` with the record read, then the decision
  table (design.md decision 3).
  - The attach commits through one transaction with the placement guard. A placement revision of 0 refuses the
    attach.
  - On a refusal the agent calls `DetachVolume`; on an error it does not.
  - Remove `recordVolumeHomeNode` and the separate `migration_source` Delete.
  - Verify: the 1.2–1.4 attach, recovery and data-node tests pass.
  - Evidence: agent/volume_attach.go (`ensureVolumeAttached`, `decideExclusiveAttach`, `attachExclusiveVolumeForInstance`); `recordVolumeHomeNode` and the migration-source Delete are gone from agent/agent.go. `go test -count=1 ./agent/` passes every 1.2–1.4 attach, recovery, data-node and concurrent test; `-tags etcd_integration -run 'TestAgentConcurrentRecovery|TestAgentAttach'` passes on etcd v3.5.16.
- [x] 4.2 The home node and locality repair: start-path step 3 and the running branch, once per instance per agent
  process, dropped in `cleanupStaleVolumeGateState`. Verify: the repair tests pass, and a running instance's record
  is read only once after a successful repair (counted in the test).
  - Evidence: `restoreMissingVolumeFacts`, `repairRunningInstanceVolumeFacts` (once per instance per process, `volumeRepairsChecked`, dropped in `cleanupStaleVolumeGateState`). `TestAgentRestoresMissingHomeNodeOfRunningInstance` and `TestAgentHomeNodeRepairIsConditional` pass; the first counts 0 record scans after the repair.
- [x] 4.3 The detach goes through the one-transaction `WriteObservedVolume`. Verify:
  `TestAgentDetachSavesRecordInOneTransaction` passes.
  - Evidence: the detach calls the one-transaction `types.WriteObservedVolume`; `TestAgentDetachSavesRecordInOneTransaction/{committed,failed}` pass.
- [x] 4.4 Update `TestAgentInstanceWritesAreGuarded`'s allow-list (design.md decision 10), and CALL_GRAPH's attach
  flow and reverse index. Verify: `go test ./agent/ -count=1` passes, including the guard test and the audit tests.
  - Evidence: `transactionWriters` now lists `Agent.attachExclusiveVolumeForInstance` and `Agent.restoreMissingVolumeFacts` (1 Transaction each) and no longer `recordVolumeHomeNode`; CALL_GRAPH attach flow and reverse index updated. `go test ./agent/ -count=1` passes, guard and audit tests included.
## 5. Storage controller (lead-developer; design.md decisions 4, 5)

- [x] 5.1 `collectObservedVolumes` reads `home_node` and `locality`. `reconcileVolumeMigration` applies the safeguard
  through the data-node function, and `reconcileVolumeCleanup` deletes `locality`. Update BACKUP_GRAPH's
  StorageController section and CONTROLLER_DATA_FLOW_GRAPH's volume keys. Verify:
  - `go test ./controllers/ ./integration/ -count=1` passes;
  - the 1.5 test passes;
  - `TestVolumeForceDetachOnUnreachableNode` (integration, simulator) passes unchanged.
  - Evidence: `collectObservedVolumes` reads `home_node` and `locality`; `reconcileVolumeMigration` skips a volume with a node, no home node and locality ≠ network; `reconcileVolumeCleanup` deletes `locality`. `go test -count=1 ./controllers/ ./integration/` pass: `TestStorageControllerKeepsVolumeWithoutHomeNodeOnUnreachableNode` and `TestVolumeForceDetachOnUnreachableNode` (unchanged). BACKUP_GRAPH and CONTROLLER_DATA_FLOW_GRAPH updated. Note: `TestStorageControllerNoSnapshotWithoutProvider`, a sixth existing migration test not in the design's list, also needed the one-line `seedNetworkLocality` seed (it describes a volume without a provider that migrates); see the report.
## 6. Scheduler (lead-developer; design.md decision 6)

- [x] 6.1 `applyVolumeHomeNodeConstraints` adds the fallback through the data-node function, skipping shared and
  `network` volumes. Update SCHEDULING_GRAPH. Verify: the 1.6 test and `go test ./scheduler/ -count=1` pass.
  - Evidence: `applyVolumeHomeNodeConstraints` now collects `volumePlacementFacts` and pins through `pinnedNode` (home node, else `types.VolumeDataNode` for a non-shared, non-network volume). `go test -count=1 ./scheduler/ ./integration/` pass, `TestSchedulerPinsToDataNodeWhenHomeNodeMissing` included (all subtests). SCHEDULING_GRAPH updated.
## 7. Main-session verification after each hand-back (CLAUDE.md, user decision 2026-12-13)

- [x] 7.1 The main session itself:
  - runs the tests and lint checks, the etcd tier included;
  - reads the implementation against every requirement in both spec deltas and against design.md decisions 1–10;
  - looks for reachable cases the specs or tests missed, at least: a mixed-version record (an old agent writing
    the home node separately); a record with both node and migration source; a shared volume; an agent without a
    backend;
  - records its findings here.
  - Main session, 2026-12-17, on 8ffe74a7 (the hand-back of F1 and groups 2–6):
    - Checks: `/tmp/claude-1000/s/181440488008/scratchpad/m320-full-checks.sh`.
      - `gofmt` prints nothing. `golangci-lint`, plain and with the etcd tag, reports 0 issues.
      - `go test -race ./...`: every package passes except agent, where only `TestAgentPostStartHookExecutedAfterStart`
        fails.
      - Etcd tier (`-race -short`): every package passes except integration, where only
        `TestClusterScaleCountsUnitRequestShortage` fails, on a timeout.
    - Both failures are classified as test bugs that predate M320 (CLAUDE.md). They are recorded here and not rerun
      until green.
      - `/tmp/claude-1000/s/181440488008/scratchpad/m320-flake-compare.sh` runs each test alone with `-race`, on the
        pre-M320 base bad80bc0 and on 8ffe74a7. The hook test passes 40 of 40 on both, and the scale test 8 of 8 on
        both.
      - The hook test asserts the exec calls after a `waitFor` that only checked "running". The CLAUDE.md
        integration rule forbids this. Its log shows the hook executing as the assertion ran. M320 changes nothing
        between `runtime.Start` and the hook (agent.go:960–971).
      - The scale test uses the memory store and no volumes. The plain race run of the same commit passed it. M320's
        scheduler change returns no pin for a service without volumes.
      - Both go to the user at the review stop, to decide where they are fixed.
    - The group 1 tests pass on 8ffe74a7, plain and with the etcd tag (1.7).
    - Read against the spec deltas and decisions 1–10:
      - decision 1, the attach transaction: record-wide compares, the placement guard, and no claim before any
        provider call when there is no guard;
      - decision 3, the decision table;
      - decision 5, the controller safeguard and the cleanup of `locality`;
      - decision 6, the scheduler pin;
      - decision 7, the repair on the start path and on the running branch, with its mark pruned in
        `cleanupStaleVolumeGateState`;
      - decision 8, the undo only after a refusal;
      - decision 9, `WriteObservedVolume` as one transaction, used by the detach;
      - decision 10, the allow-list.
      - Neither `recordVolumeHomeNode` nor a separate write of `migration_source` remains.
    - Reachable cases:
      - **Mixed-version record:** an old agent's separate write between the read and the commit changes a compared
        key, so the transaction is refused and the next cycle retries. This is no worse than before (design.md
        "Migration Plan").
      - **Node and migration source both set:** only an older agent's interrupted write leaves both. The data node
        is the node (decision 3). A new attach deletes `migration_source` in the same transaction, so a new record
        never has both.
      - **Shared volume:** the shared path runs first (`ensureVolumeAttached`), and the repair returns done for it.
        A shared volume with no state waits with "no recorded state". Before M320 it waited as well, silently,
        because the state read failed.
      - **Agent without a backend:** the M316 gate refuses before any attach. The repair returns when the provider
        is nil.
      - **Refused claim at row 5 (attached here, no path):** `DetachVolume` drops only the provider's in-memory
        binding on all three providers, never data. The next cycle rereads the record.
      - **Store error as the status reason:** row 1 of decision 3 says the reason names the error.
    - Deviations of the hand-back, accepted and recorded in design.md "Recorded during apply" for the user to confirm:
      - the sixth migration test seeded;
      - the controller safeguard without the data-node function;
      - the repair's `home_node` compare at its read revision;
      - the wait reason published only when the start waits.
      - The scheduler's `collectVolumePlacementFacts` refactor keeps the pin of a recorded home node unchanged
        (`TestSchedulerPinsToDataNodeWhenHomeNodeMissing` and the existing home-node tests pass).
    - Finding R1 (fix, docs from the diff):
      - Flow 26 ends "Moving a node-local volume's data to another node is an operator action (copy the directory,
        then clear `home_node`)". Since M320 that no longer moves the volume. With no home node, the data node is
        the recorded node, else the migration source. The scheduler pins the volume there, and the controller's
        safeguard never migrates it.
      - Flow 40's recovery bullet says the reason "becomes 'waiting for volumes', then 'starting'". Now
        `waiting for volumes: <cause>` appears only while the start waits.
      - Rework: correct both texts.
      - Evidence (lead-developer, 2026-12-17): traced the new Flow 26 procedure (old node N1 down, data copied to N2,
        `home_node` = N2): `reconcileVolumeMigration` no longer skips (home node set) and migrates an `attached`
        volume on the unreachable N1 to `migrating`; the scheduler's `pinnedNode` returns the home node first, so
        the instance is pinned to N2; on N2 `decideExclusiveAttach` takes the data node = home = N2, waits while the
        record still says attached to N1, then attaches once `migrating` or `available`. Both texts corrected in
        design/runtime-invariant-flows.md; INSTANCE_LIFECYCLE_GRAPH's "waiting for volumes" lines (ensureVolumesReadyForStart)
        corrected the same way. CALL_GRAPH and the specs needed no change.
      - R1 checked by the main session, 2026-12-17 (065031f8): fixed. The diff touches docs only.
        - Traced against the code: the trace above holds.
          - controllers/storage.go:332 skips only when the home node is absent.
          - The migration (storage.go:360–366) deletes `node` and records `migration_source`.
          - `BuildVolumeAttachTransaction` keeps the home node that is already there and deletes `migration_source`.

## 8. Closing checks

- [x] 8.1 Lint and unit tests:
  - `gofmt -l agent/ types/ controllers/ scheduler/` prints nothing;
  - `golangci-lint run ./...` and `golangci-lint run --build-tags etcd_integration ./...` report 0 issues;
  - `go test ./... -count=1` and `go test -tags etcd_integration -short ./... -count=1` pass;
  - `openspec validate atomic-volume-attachment --strict` passes.

  Record the commit and the results.
  - Main session, 2026-12-17, on 0bfb3e5e: `/tmp/claude-1000/s/181440488008/scratchpad/m320-81-checks.sh`.
    - `gofmt` prints nothing. Both `golangci-lint` runs report 0 issues.
    - `go test ./... -count=1` passes in all 20 packages. The etcd tier passes in all 21.
    - `openspec validate --strict` reports the change valid.
    - The two flaky tests of 7.1 passed in this run. They stay recorded as test bugs.
- [x] 8.2 Independent review: `code-reviewer` (Opus, effort high) on the milestone diff, against the specs, design
  and this checklist. It runs the group 1 tests on the base commit and confirms they fail there.
  - `security-audit` is not required: there is no auth, secrets, enrollment or network-facing change.
  - At most two rounds. After each round the main session stops and waits for the user's go. Each finding is
    recorded as fixed or rejected, with one line of reasoning.
  - Round 1, 2026-12-17, on bad80bc0..598ff611: **APPROVE**, with no Critical, High or Medium finding.
    - Codex was unavailable (usage limit until 2026-12-18), so the review ran without its second opinion.
    - On the base cc23eb09, the group 1 tests fail as recorded in 1.2–1.6, with no panic. That is 44 FAIL lines,
      covering the agent tests plain and with the etcd tag, the controller test and the scheduler's
      `attachment_node` and `migration_source`. On HEAD there are 53 PASS and 0 FAIL.
      - Outputs: /tmp/claude-1000/s/181440488008/scratchpad/m320-review-base-run.txt and
        /tmp/claude-1000/s/181440488008/scratchpad/m320-review-head-run.txt.
    - The integration volume tests (`-run Volume`, 10 simulator tests through real agents) pass.
    - The review confirms the four corrections in design.md "Recorded during apply".
    - Checked by the main session: the base and HEAD outputs, the etcd compare (store/etcd.go:441 maps revision 0
      to `CreateRevision = 0`), and the demo logs below.
    - Noticed, not caused by M320: `cca` storage demo exits with "Could not determine which node runs postgres". The
      pre-M320 build bad80bc0 exits the same way.
      - Logs: /tmp/claude-1000/s/181440488008/scratchpad/m320-storage-demo.txt and
        /tmp/claude-1000/s/181440488008/scratchpad/m320-storage-demo-base.txt.
      - It goes to the user (bugs first).
  - User decision 2026-12-17, accepting round 1 as complete:
    - Opus correctness review: passed. Independent verification: passed. Codex: unavailable because of usage
      limits. The Codex part is not rerun after 2026-12-18.
    - The four corrections in design.md "Recorded during apply" are confirmed, with the guarantees listed there.
    - The two test bugs from 7.1 go to bug bundle 10 as M327 (`TestAgentPostStartHookExecutedAfterStart`) and
      M328 (`TestClusterScaleCountsUnitRequestShortage`). The storage demo is M329, right after M326. None of
      them is attributed to M320.
- [x] 8.3 Patterns review: a separate `code-reviewer` run on the diff, against design/Anti-pattern.md and its
  references. Record each finding as fixed or rejected.
  - Run 2026-12-17 (code-reviewer, Opus high, range bad80bc0..251b984c): **APPROVE**, with no finding that meets
    the admission criteria. Report: `/home/bozhan/ccattler-handoff/m320/m320-patterns.md`.
    - Codex: `setup --json` said ready, but the review returned its usage limit (until 2026-12-18 22:18). The
      reviewer's own pass only, as accepted for round 1.
    - The reviewer ran `go build ./...`, `go vet` and `golangci-lint` (0 issues) on agent, types, scheduler and
      controllers, and checked that the code moved out of agent.go left nothing dead or only forwarding.
    - SCHEDULING_GRAPH line numbers: every wrong `scheduler.go:N` was already wrong at bad80bc0, by 5–12 lines. The
      diff shifts functions after line 1926 by about 52 more. The graph rule does not require line refreshes, so
      this is not a finding.
  - Checked by the main session (2026-12-17):
    - `types.ExclusiveVolumeRecordKeys` (types/keys_volume.go:203) is the one key list behind the record-wide
      compare (types/volume_record.go:131). The only `KeyObservedVolume*` function outside it is
      `KeyObservedVolumeAttachment`, the shared volumes' subtree that decision 1 excludes.
    - `VolumeLocality` (types/state.go:135) and `exclusiveAttachDecision` (agent/volume_attach.go:16) are typed.
    - `volumeRepairsChecked` is pruned with the other gate marks in `cleanupStaleVolumeGateState`
      (agent/volume_gate.go:121), called every cycle (agent/agent.go:635).
- [x] 8.4 Closing run: a full Deploy Testbed run (M231 rule) on the final commit. Its job summary says `full run`, no
  check group is skipped, and every replay case runs. Record:
  - the run ID;
  - that the volume instances (airflow's local-path `redisdata` and `pgdata`, whoami's NFS volume) reach `running`;
  - that `deploy-run:volume-survives-recreation` passed;
  - that no instance log line says "holds its data on node" or shows a refused volume claim.
  - Run 50039989783, 2026-12-17, dispatched by the user on 9a3367ac (the final commit): success, 11:15–11:28 UTC.
    Log: `/home/bozhan/ccattler-handoff/m320/run-50039989783.log`. Checked by the main session:
    - Scope: `run_kind=full`, workloads airflow, whoami, whoami-multiport and gate-tls, `SKIP_CHECKS` empty,
      adversarial replay with all cases. Deploy and replay outcomes are both `success`, so the summary step writes
      "full run … it can close a milestone". 80 PASS lines, no FAIL. The two SKIPs are the caddy-sync checks
      deferred to M281, as in every run.
    - Binary: all three VMs run a `cca` built in this run (agents started 11:16:53, worker-1 again at 11:23:30). Each
      binary contains "changed while it was being attached", a message that is not in bad80bc0.
    - Final cluster status: all 16 instances `running`, among them redis `ae8671c811` (`redisdata`), metadata-db
      `e64b7f5428` (`pgdata`, attached on ctrl) and whoami `4f08d8603f` and `aa69422c0a` (the shared NFS volume,
      attached on worker-1 and ctrl).
    - PASS (deploy-run:volume-survives-recreation): `redisdata` survived the recreation of `980a6508c1` as
      `ae8671c811` on cca-deploy-worker-1.
    - The cca-agent journals of all three VMs since 11:15 UTC (126, 352 and 188 lines): no "holds its data on node",
      "changed while it was being attached", "is not claimed", "refused claim", "waiting for volumes" or "failed
      to restore the home node" (script `/tmp/claude-1000/s/181440488008/scratchpad/m320-journal-check.sh`).
    - Seen, M326's and not M320's: after the restart the final status shows `redisdata` `available`, still naming
      the stopped `980a6508c1`. This is M326's symptom (Phase 326, M316 run 2). M320 keeps the attach skip for a
      record attached here with a host path, and detach stays unconditional by decision.

## Workflow follow-up

- Release with `scripts/release.sh M320 <version>`. Then archive the change, syncing its specs into
  `openspec/specs/volume-attachment/` (new) and `openspec/specs/persistent-volumes/`.
- Then M326 (detach overwrites the replacement's record), which builds on this record transaction.
