# Tasks

Milestone M358. Requirements: `specs/`. Decisions: design.md D1-D10. Implementation approved 2026-12-25. The `lead-developer` does groups 1
to 4, the main session groups 0 and 5.

## 0. Before the start (main session)

- [x] 0.1 The user's decisions on D5 to D8 recorded. Result: design.md "Decisions of the user", 2026-12-25.
- [x] 0.2 The user's go for the implementation. Result: design.md "Decisions of the user", 2026-12-25; local commits only.

## 1. Tests first

- [x] 1.1 Flow 41 rewritten and Flows 34 and 40 adjusted in design/runtime-invariant-flows.md. Verify: `go test ./integration/ -run TestDocCrossCheck`.
  Result (2026-12-25): Flow 41 rewritten (marked approved, partly built), Flows 34 and 40 adjusted; `TestDocCrossCheck` passes.
- [x] 1.2 `TestExclusiveVolumeNeverHasTwoRunningContainers` and `TestExclusiveVolumeAcrossNodeLoss`, with a runtime that records start and confirmed
  end. This is the missing direct proof of the overlap. Verify: the ID-changing cases fail on the base commit with both intervals in the
  message; the same-ID restart is expected to pass there and must fail with a broken version.
  Result (2026-12-25, agent code as in 312b4bd3): `NeverHasTwo` fails `restart_new_id`, `rollout`, `rollback`, `failed_startup_probe`,
  `failed_liveness_probe`, `scale_to_zero_and_back`, e.g. "41990c73a9 on node-1 with /data/data [1, 3) and 5fd15cefb1 on node-1 with
  /data/data [2, still running)" (logical ticks). `restart_same_id` passes and fails when the agent starts before it stops ("db-0 [1, 3)
  and db-0 [2, 3)"). `failed_start` passes (guard: no earlier container on that path). `AcrossNodeLoss/containers_kept` fails
  ("[1, still running) and [2, still running)"); `/containers_stopped` passes and fails only when both the skip of stopped instances
  and the record's node check are broken (either alone passes).
- [ ] 1.3 The other Go tests of the specs. Verify: recorded per test as failing on the base commit, or as a guard with a broken version.
  Result so far (2026-12-25, agent code as in 312b4bd3; the task stays open for the tests listed as not written).
  Fail, red until group 3: `TestAgentSecondInstanceWaitsForExclusiveVolume`, `TestAgentReplacementClaimsAttachmentAfterOldStops`,
  `TestAgentWaitsForVolumeUntilOldContainerIsGone` (`stop_fails`, `false_success`, `no_store_facts`, `other_service`,
  `undeclared_mount`, `paused`, `mounts_unreadable`), `TestReplacementNeverBypassesVolumeOwnership` (`failure_replacement`,
  `ordinal_takeover`), `TestExistingOverlapIsReportedAndKept` (`third_waits`, `exited_one_waits`),
  `TestUpgradeStartsOnlyRecordedVolumeOwner/named`, `TestOnlyDeclaredSharedStorageIsShared` (`local`, `simulator`,
  `access_mode_not_recorded`), `TestGracefulStopWithExclusiveVolume` (`image_signal`, `ignored`).
  Fail, red until group 4: `TestRolloutWithExclusiveVolumeReplacesInPlace` (`completes`, `rolls_back`, `max_unavailable_zero`),
  `TestUnreachableNodeKeepsExclusiveVolume/returns`, and from 1.2 the rollout, rollback and probe cases.
  Guards with a broken version that fails them: `TestAgentRetriesUnconfirmedStop` (a failed stop not repeated),
  `TestReplacementFetchesImageBeforeStoppingPredecessor` (`slow`: stale cleanup before the start; `fails`: no cleanup during a pull
  back-off), `.../claimed_by_another_node` (record of another node ignored), `TestGracefulStopWithExclusiveVolume/configured_period`
  (period doubled) and `/no_volume_unchanged` (every stop graceful).
  Guards whose broken version needs the check of group 3 or 4, still open: `TestSharedVolumeKeepsSeveralRunningContainers`,
  `TestOnlyDeclaredSharedStorageIsShared/nfs`, `TestRolloutWithSharedVolumeStillSurges`, `TestExistingOverlapIsReportedAndKept/kept`.
  Not written: `TestVolumeConflictIsNotClearedSilently`, `TestVolumeConflictResolvedExplicitly`,
  `TestVolumeListNamesContendedExclusiveVolumes`, `TestUpgradeStartsOnlyRecordedVolumeOwner/no_owner`,
  `TestAgentStopIsGracefulForExclusiveVolumes`, and the conflict-fact assertions of `TestExistingOverlapIsReportedAndKept` (group 3,
  API missing); the subcases after a confirmed loss of `TestUnreachableNodeKeepsExclusiveVolume` and
  `TestReplacementNeverBypassesVolumeOwnership` (need M356's confirmation).
- [ ] 1.4 Tests that required the old behaviour, each with its reason: `TestAgentReplacementClaimsAttachmentBeforeOldStops`,
  `TestAgentTwoInstancesOnOneNodeMountExclusiveVolume`, `TestStorageControllerForceDetachOnUnreachableNode`, `TestVolumeForceDetachOnUnreachableNode`,
  `TestVolumeReattachAfterForceDetach`, `TestStorageControllerMigratesDetachingLikeAttached`. Verify: no other test is changed for this.
  Not rewritten yet. What the new requirement changes:
  `...ClaimsAttachmentBeforeOldStops` -> `...AfterOldStops` (the claim follows the confirmed stop; new test written, old one unchanged);
  `TestAgentTwoInstancesOnOneNodeMountExclusiveVolume` -> replaced by `TestAgentSecondInstanceWaitsForExclusiveVolume` (one running
  container); `TestStorageControllerForceDetachOnUnreachableNode`, `TestVolumeForceDetachOnUnreachableNode` and
  `TestVolumeReattachAfterForceDetach` -> move only after a confirmed loss, not on unreachability;
  `TestStorageControllerMigratesDetachingLikeAttached` -> "confirmed lost" instead of unreachable.
  Also expected to go red in group 3 and not in this list (they start a second consumer while the first runs): the hand-over tests of
  `agent/volume_release_test.go` (`startedWithSecondConsumer` and its users, `TestAgentRefusedHandOverUndoesOnlyItsOwnAttach`,
  `TestAgentStoppedInstanceCannotReleaseOthersAttachment/other_instance`).
- [ ] 1.5 `deploy-run:exclusive-volume-no-overlap` and `deploy-run:database-clean-shutdown` in the volume checks of `test/e2e/`, reading end and start
  times from containerd. Verify: on cca-iso with the old program the first fails.

## 2. Runtime

- [x] 2.1 D3: confirmed stop in every runtime of the production wiring, and a status that separates "not found" from an error. Verify:
  `TestContainerdStopConfirmsRemoval`, one shared contract test over all runtimes.
  Result (2026-12-25): containerd, nerdctl, process and simulator; `TestContainerdStopConfirmsRemoval` (9 cases) and
  `TestRuntimeStopAndMountContract` (simulator and every `runtime.Backends()` entry; containerd over a fake client, nerdctl over a fake
  script) pass. Not run against a real containerd (the root tests skip) or nerdctl. Known limits of `process`: it tracks neither
  processes of an earlier agent run nor children of the process it started.
- [ ] 2.2 D1: the runtime reports each container's mounted host paths, for containers of earlier versions too. Verify: contract test, and on cca-iso
  for a container the old program started.
  Built (2026-12-25): `Runtime.ContainerMounts`, first production caller in 3.1; contract and state tests pass. Open: the cca-iso
  check with a container the old program started; the nerdctl inspect format is unverified against a real nerdctl.
- [ ] 2.3 D5: the image's stop signal and the grace period. Verify: `TestGracefulStopWithExclusiveVolume`.
  Built (2026-12-25): containerd sends the image's stop signal (SIGTERM if none, or if it cannot be read, logged), then SIGKILL;
  `TestContainerdGracefulStopUsesImageSignal` passes; nerdctl leaves the signal to `nerdctl stop` (unverified). Open until group 3:
  `TestGracefulStopWithExclusiveVolume/image_signal`, `/ignored`.

- Main session on groups 1 and 2 (2026-12-25): runtime diff read against D1, D3 and D5; tests and lint rerun, the same 12 red tests, 0 lint issues. For group 3:
  (a) a container whose process containerd confirms as absent ("not found", e.g. after a machine reboot) uses no volume; today it counts as in use and could block
  every candidate for good; (b) after a failed stop the teardown still deletes logs, releases the IP and publishes the removal; (c) an undesired container whose task
  cannot be read is stopped without its grace period.

## 3. Agent

- [ ] 3.1 D1 and D2: the check before the claim, the reason, and the image fetched before the stop. Verify: the `persistent-volumes` and
  `volume-attachment` tests.
- [ ] 3.2 D5: the agent's own stop. Verify: `TestAgentStopIsGracefulForExclusiveVolumes`.
- [ ] 3.3 D7: the conflict fact, its display in `cca get volumes` and on the instances, and the server's list of contended volumes. Verify:
  `TestExistingOverlapIsReportedAndKept`, `TestVolumeConflictIsNotClearedSilently`, `TestVolumeConflictResolvedExplicitly`,
  `TestVolumeListNamesContendedExclusiveVolumes`, `TestUpgradeStartsOnlyRecordedVolumeOwner`.
- [ ] 3.4 Cost: runtime and store calls per cycle before and after, and the longest time the loop is blocked by a stop. Verify: numbers here.

## 4. Controllers and docs

- [ ] 4.1 D4: rollouts in place by access mode. Verify: the `service-rollout` tests, and M241's tests unchanged for other services.
- [ ] 4.2 D8: no move from an unreachable node. `cca demo-storage` shows the confirmation once M356 has it. Verify: `TestUnreachableNodeKeepsExclusiveVolume`
  and the demo's tests.
- [ ] 4.3 The compatibility change in the changelog row of milestones.md and in `website/operations/upgrading.md`: who is affected, how to see it before the upgrade.
  Verify: both texts.
- [ ] 4.4 Docs: volume meaning in the DSL reference, `examples/` that share a local volume or promise automatic failover, etcd-schema.md, the call graphs.
  Verify: `TestDocCrossCheck*`, and each example applied in a test.
- [ ] 4.5 gofmt, `golangci-lint run ./...`, `go test ./...`. Verify: output here.

## 5. Verification and closing (main session)

- [ ] 5.1 Every requirement read against the code, tests rerun, broken versions fail their tests. Verify: findings here.
- [ ] 5.2 cca-iso: replacement under a new ID, same-ID restart, rollout and rollback, a stop that does not finish, a machine lost and back, a
  graceful agent stop, an upgrade with two instances on one volume. Record for each the old container's end, the new one's start, and how long the service was unavailable. Verify: script output.
- [ ] 5.3 `code-reviewer` (correctness, then patterns with data structures and algorithms) and `security-audit`: at most two rounds, stopping after
  each for the user. Verify: each finding fixed or rejected here.
- [ ] 5.4 Push CI, then one full Deploy Testbed run together with M356's naming part, both started by the user. The result is reported with the
  container times and M357's recovery delays, not only with `ready`. Verify: run ID and `full run` in its summary.
