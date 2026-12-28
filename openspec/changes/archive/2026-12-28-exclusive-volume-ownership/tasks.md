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
- [x] 1.3 The other Go tests of the specs. Verify: recorded per test as failing on the base commit, or as a guard with a broken version.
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
  Stage 2 (2026-12-25): written and passing: `TestVolumeConflictIsNotClearedSilently` (no time case: the agent uses no clock for a
  conflict), `TestVolumeConflictResolvedExplicitly`, `TestVolumeListNamesContendedExclusiveVolumes`, `.../no_owner`,
  `TestAgentStopIsGracefulForExclusiveVolumes`. Guards, broken versions run: shared treated as exclusive fails
  `TestSharedVolumeKeepsSeveralRunningContainers` and `.../nfs`; stopping one of an overlap fails `TestExistingOverlapIsReportedAndKept`.
  Stage 3b (2026-12-25): every `Test:` of the change's specs exists except the removed two, the `deploy-run:` checks (1.5) and the
  subcases that need M356's confirmation. `TestRolloutWithSharedVolumeStillSurges` fails when shared is treated as exclusive (strengthened: it did not before).
  Added: `TestAgentNeverReleasesVolumeInUse`, `TestAgentKeepsClaimWhenMountsUnreadableAfterRemoval`, and today's behaviour in
  `TestTwoInstancesOnLocalVolumeCannotRollOut`, `TestScaleToOneThenUpdateCompletes`, `TestScaleDownStoppingTheRunningOneWaitsForItsEnd`.
- [x] 1.4 Tests that required the old behaviour, each with its reason: `TestAgentReplacementClaimsAttachmentBeforeOldStops`,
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
  Stage 2 (2026-12-25), agent tests changed because a second consumer is never started now:
  `TestAgentReplacementClaimsAttachmentBeforeOldStops` removed (`...AfterOldStops` has its record assertions);
  `TestAgentTwoInstancesOnOneNodeMountExclusiveVolume` removed (`TestAgentSecondInstanceWaitsForExclusiveVolume`);
  `startedWithSecondConsumer` (used by `TestAgentHandsOverAttachmentToInstanceOnSameNode`, `TestAgentHandOverRefusedWhenTargetChanged`)
  and `TestAgentStoppedInstanceCannotReleaseOthersAttachment/other_instance` plant the second container in the runtime,
  all assertions kept; `TestAgentClaimRetriesAfterConflict` releases the volume before the second instance exists, all
  assertions kept. Open: the controller tests (group 4).
  Stage 3 (2026-12-25), assertions unchanged, a confirmation added: `helperCollectStorageControllerChanges` (so every test using
  it runs with a confirmed loss), `TestStorageControllerSnapshotBeforeMigration` and `...SimultaneousResizeAndMigration`,
  `TestVolumeForceDetachOnUnreachableNode`, `TestVolumeReattachAfterForceDetach` and `TestVolumeSurvivesNodeFailure` (the last
  one and the two controller ones beyond the list above). New: `TestStorageControllerKeepsVolumeUntilLossConfirmed`.
  Full list of tests changed for the new requirement (stage 3b): the six in the task line; `startedWithSecondConsumer` and
  `TestAgentStoppedInstanceCannotReleaseOthersAttachment/other_instance`; `TestAgentClaimRetriesAfterConflict`;
  `helperCollectStorageControllerChanges`, `TestStorageControllerSnapshotBeforeMigration`,
  `TestStorageControllerSimultaneousResizeAndMigration`, `TestVolumeSurvivesNodeFailure`,
  `TestExclusiveVolumeAcrossNodeLoss` (stage 2's own test).
  Result (2026-12-25, design.md "No release under a running container"): `TestAgentHandOverRefusedWhenTargetChanged/declaration_removed`
  and `TestAgentRefusedHandOverUndoesOnlyItsOwnAttach/not_held_before` now assert that the claim and the provider attach stay while
  the target's container has the volume mounted, then their original release and detach once it is gone. Reason: M326 released or
  detached under a running container, so another machine could claim a network volume.
- [x] 1.5 `deploy-run:exclusive-volume-no-overlap` and `deploy-run:database-clean-shutdown` in the volume checks of `test/e2e/`, reading end and start
  times from containerd. Verify: on cca-iso with the old program the first fails.
  Result (2026-12-25, main session): `exclusive_volume_checks.sh`, `exclusive_volume_watch.py`, Steps 3.7 and 5.20 of `cluster_test.sh`. The same functions run on cca-iso:

  | Program | Overlap check | Shutdown check |
  |---|---|---|
  | final M358 code (585e3596, sha256 83b215b1) | passes: 6 runs on the test volume, none together | passes: clean after restart, rollout, rollback, and for `metadata-db` with its clients |
  | before M358 (sha256 70f66ef3) | **fails**: 5 overlaps, 0.9 s to 60 s | **fails**: unclean after every planned replacement |

  Two earlier attempts with the final program failed because of wrong assumptions in the check, not in the program: a failing `health` block never restarts a
  container, and a liveness probe that fails after `min_healthy_time` does not stop a rollout from completing. Both are documented rollout rules; the check now uses a
  readiness probe with `progress_deadline`. Not run yet as part of `cluster_test.sh`: that is the Deploy Testbed run (5.4).

## 2. Runtime

- [x] 2.1 D3: confirmed stop in every runtime of the production wiring, and a status that separates "not found" from an error. Verify:
  `TestContainerdStopConfirmsRemoval`, one shared contract test over all runtimes.
  Result (2026-12-25): containerd, nerdctl, process and simulator; `TestContainerdStopConfirmsRemoval` (9 cases) and
  `TestRuntimeStopAndMountContract` (simulator and every `runtime.Backends()` entry; containerd over a fake client, nerdctl over a fake
  script) pass. Not run against a real containerd (the root tests skip) or nerdctl. Known limits of `process`: it tracks neither
  processes of an earlier agent run nor children of the process it started.
- [x] 2.2 D1: the runtime reports each container's mounted host paths, for containers of earlier versions too. Verify: contract test, and on cca-iso
  for a container the old program started.
  Built (2026-12-25): `Runtime.ContainerMounts`, first production caller in 3.1; contract and state tests pass. Open: the cca-iso
  check with a container the old program started; the nerdctl inspect format is unverified against a real nerdctl.
  Closed (2026-12-25): on cca-iso the new agent took over two containers the old one had started and showed their overlap (5.2); the format is checked with nerdctl 2.4.5 (5.3).
- [x] 2.3 D5: the image's stop signal and the grace period. Verify: `TestGracefulStopWithExclusiveVolume`.
  Built (2026-12-25): containerd sends the image's stop signal (SIGTERM if none, or if it cannot be read, logged), then SIGKILL;
  `TestContainerdGracefulStopUsesImageSignal` passes; nerdctl leaves the signal to `nerdctl stop` (unverified). Open until group 3:
  `TestGracefulStopWithExclusiveVolume/image_signal`, `/ignored`.
  Stage 2 (2026-12-25): all cases pass.

- Main session on groups 1 and 2 (2026-12-25): runtime diff read against D1, D3 and D5; tests and lint rerun, the same 12 red tests, 0 lint issues. For group 3:
  (a) a container whose process containerd confirms as absent ("not found", e.g. after a machine reboot) uses no volume; today it counts as in use and could block
  every candidate for good; (b) after a failed stop the teardown still deletes logs, releases the IP and publishes the removal; (c) an undesired container whose task
  cannot be read is stopped without its grace period.

## 3. Agent

- [x] 3.1 D1 and D2: the check before the claim, the reason, and the image fetched before the stop. Verify: the `persistent-volumes` and
  `volume-attachment` tests.
  Built (2026-12-25), `agent/volume_ownership.go`; the waiting, replacement and upgrade tests pass with `-race -count=10`; removing
  the mount check fails them. Open: `TestExclusiveVolumeNeverHasTwoRunningContainers` (rollout; rollback fails 13 of 20 runs,
  it depends on the random instance IDs until group 4), `TestRolloutWithExclusiveVolumeReplacesInPlace`, node-loss cases (group 4).
  Unresolved: with several remaining containers the hand-over still names the lowest ID, as the `volume-attachment` spec requires;
  D1 says a half-created container counts, a container without a task counts as not using the volume (coordinator, 2026-12-25).
  Stage 3 (2026-12-25): hand-over only with exactly one other container (`TestAgentHandOverNeverChoosesAmongSeveral`,
  `TestUnknownOwnerStaysUnknown`), no init step while waiting (`TestAgentWaitingInstanceRunsNoInitSteps`); both failed before.
  The `persistent-volumes` and `volume-attachment` tests that exist pass.
- [x] 3.2 D5: the agent's own stop. Verify: `TestAgentStopIsGracefulForExclusiveVolumes`.
  Result (2026-12-25): passes; parallel stops, periods above 70 s cut and logged, plan reads bounded to 5 s. Real containerd not run.
- [x] 3.3 D7: the conflict fact, its display in `cca get volumes` and on the instances, and the server's list of contended volumes. Verify:
  `TestExistingOverlapIsReportedAndKept`, `TestVolumeConflictIsNotClearedSilently`, `TestVolumeConflictResolvedExplicitly`,
  `TestVolumeListNamesContendedExclusiveVolumes`, `TestUpgradeStartsOnlyRecordedVolumeOwner`.
  Result (2026-12-25): all five pass with `-race -count=10`; choosing the lowest ID fails `.../no_owner`, clearing on restart fails
  `TestVolumeConflictIsNotClearedSilently`. The agent connects to the store directly, so no RBAC rule changed (`node-agent` has no
  delete on `observed/node/`, as on `observed/volume/`). No production path removes a volume's or node's observed facts.
- [x] 3.4 Cost: runtime and store calls per cycle before and after, and the longest time the loop is blocked by a stop. Verify: numbers here.
  Measured (2026-12-25, simulator, fake store, base 33ecc905 against this tree), per steady cycle, 1 and 50 instances: List 1/1,
  Status 1/50, store reads 25/1323, mount reads 0, writes 0: unchanged, with and without volumes. First cycle of a process: +1
  mount read and +1 store read; a cycle that starts 50 instances with exclusive volumes reads the mounts 50 times (one per start).
  A stop blocks the loop for up to the grace period (30 s unset, configured otherwise) plus the runtime's wait after the kill;
  before, 0 s grace unless configured.
  Found on cca-iso (frozen containerd-shim, 2026-12-25): the loop hung in the stop. Fixed: every containerd call of stop, status,
  list, mounts and statistics has a 5 s limit (nerdctl stop and rm: grace + 20 s), a container with an unreadable task state counts
  as live in the mount report, unconfirmed stops are retried after 5 to 30 s, the waiting replacement names them, the agent's stop
  has 80 s in all. A stuck container costs a cycle about 10 s (list, mounts), about 25 s when its retry is due. Unit tests only.

- Main session on group 3 (2026-12-25): code read against D1 to D3, D5, D7; tests and lint rerun (0 issues; red only the group 4 and M356 cases). To fix with group 4:
  (a) the hand-over among several (design.md, decisions during apply); (b) a waiting instance runs its init steps again every cycle, e.g. a database migration: ask for the
  volume before them and again before the start; (c) the first cycle runs before the heartbeat loop starts, so one 30 s stop there reaches the 30 s lease and the node is taken
  as failed; (d) at the agent's stop 5 s + 5 s + 70 s + 10 s leave nothing of systemd's 90 s: the limit becomes 60 s; (e) a volume named `address` or `debug_address` with a
  conflict is misread as a node address by suffix readers of `observed/node/`.

## 4. Controllers and docs

- [x] 4.1 D4: rollouts in place by access mode. Verify: the `service-rollout` tests, and M241's tests unchanged for other services.
  Result (2026-12-25): `TestRolloutWithExclusiveVolumeReplacesInPlace` and `TestRolloutWithSharedVolumeStillSurges` pass; M241's
  tests unchanged and passing; describe shows the same pace (`TestDescribeExclusiveVolumeShowsInPlacePacing`). `NeverHasTwo`
  30 of 30 runs pass. Cause of the earlier 13 of 20 `rollback` failures: with a surge, the waiting instance (state `pulling`)
  and the running one were both surplus after the rollback, and scale-down picks among all that are not `pending` by ID; when it
  picked the waiting one, no new container ran. Product behaviour, not a test bug; the selection itself stays with M356.
- [x] 4.2 D8: no move from an unreachable node. `cca demo-storage` shows the confirmation once M356 has it. Verify: `TestUnreachableNodeKeepsExclusiveVolume`
  and the demo's tests.
  Result (2026-12-25): the storage controller asks `isLossConfirmed` (M356's fact belongs there); both pass. Without a command,
  `cca demo-storage` confirms the node it stopped itself (`SetNodeLossConfirmation`) and prints that: to be confirmed. A network
  volume's attached record naming an instance not placed here is now released by the returning agent's first sweep.
  `AcrossNodeLoss/containers_stopped` now restarts that agent (its containers were stopped by the agent's stop).
- [x] 4.3 The compatibility change in the changelog row of milestones.md and in `website/operations/upgrading.md`: who is affected, how to see it before the upgrade.
  Verify: both texts.
  Result (2026-12-25): both written; upgrading.md no longer says containers keep running during an agent restart.
- [x] 4.4 Docs: volume meaning in the DSL reference, `examples/` that share a local volume or promise automatic failover, etcd-schema.md, the call graphs.
  Verify: `TestDocCrossCheck*`, and each example applied in a test.
  Result (2026-12-25): DSL references, README, website, disaster recovery, storage.md, Flow 41, call graphs, examples
  (comments only). etcd-schema.md already had the conflict key. `TestDocCrossCheck*` and the examples test pass;
  `examples/templates/airflow.cca` has no test, rendered with `cca render` (exit 0).
- [x] 4.5 gofmt, `golangci-lint run ./...`, `go test ./...`. Verify: output here.
  Result (2026-12-25): gofmt clean, lint 0 issues, `go vet` clean, darwin build ok, `go test ./...` all packages ok,
  `-race` on runtime, agent, controllers, types, api ok, `openspec validate --strict` valid.

## 5. Verification and closing (main session)

- [x] 5.1 Every requirement read against the code, tests rerun, broken versions fail their tests. Verify: findings here.
- [x] 5.2 cca-iso: replacement under a new ID, same-ID restart, rollout and rollback, a stop that does not finish, a machine lost and back, a
  graceful agent stop, an upgrade with two instances on one volume. Record for each the old container's end, the new one's start, and how long the service was unavailable. Verify: script output.
  Result (2026-12-25, cca-iso, 3 VMs, containerd's own start and exit events; test PostgreSQL on a local volume; UTC as on the VMs). Old version: restart with a new
  ID: two containers for 0.6 s; rollout: two PostgreSQL servers on one data directory for 36.2 s, the new one accepted connections meanwhile. New version (builds of
  b226f41e's code, then f533524e), 0 overlaps in every case, time without a container: restart 1.3 s; rollout 1.9 s; image that exits, with rollback: 85 s until the old image ran again;
  orderly agent stop 1.6 s; every planned replacement found "database system was shut down", not "interrupted".
  Existing overlap, old agent killed: both containers kept, conflict shown, third instance waits with the reason, conflict survives a second agent kill, ends after the
  scale to 1 (which stopped the two running ones and started the waiting one: selection is M356).
  Stop that cannot finish (frozen containerd-shim): first the agent hung for 88 s without a word (defect, fixed in f533524e); repeated: reason shown, retries after 5, 10, 20 s,
  the new container started 9.0 s after the confirmed end.
  worker-1 cut off for 4 minutes with Redis running: volume kept, replacement pending, started 2.6 s after the old one ended on the machine's return, no overlap on any node.
  Still open for M356: the new name (`redis-0` became `a5db3cfdb9`), and the pending instance showed no reason in `cca get instances` while the machine was away.
  Stateful `pgs-0` restarted under its own name: 1.9 s without a container, 0 overlaps. Two instances wanting one volume over an orderly agent stop and start: only the
  recorded owner started again (1.4 s), the other waited with the reason. Found meanwhile, not M358: M359 and one more case of M354.
- [x] 5.3 `code-reviewer` (correctness, then patterns with data structures and algorithms) and `security-audit`: at most two rounds, stopping after
  each for the user. Verify: each finding fixed or rejected here.
  Round 1 (2026-12-25, on dcafc7b6): `code-reviewer` REQUEST CHANGES, `security-audit` NOT CLEAN, Codex approve without findings. No path found that starts a second container on
  an exclusive volume. All five findings checked in the code by the main session and real; none fixed yet, waiting for the user's go:
  C1 High: a waiting instance recorded `running` keeps that state and its endpoint (volume_gate.go, reportVolumeWait). C2 Medium: heartbeats end before the agent's graceful stop,
  which can outlast the 30 s lease (command_agent.go). C3 Medium: nerdctl's List does not know containers of an earlier agent process, ContainerMounts does (container_stop.go).
  S1 High: a stop signal that cannot be sent prevents the kill (containerd_stop.go). S2 Medium: a negative termination_grace_period prevents nerdctl's stop (container_stop.go).
  Fixed (2026-12-25, user approval), each red first on the unfixed code (scratchpad m358-rework/red_*.log): C1 the wait turns running or
  starting into pending; C2 heartbeats cover the whole shutdown; C3 the nerdctl agent takes up earlier containers by label and exact name;
  S1 invalid signal = SIGTERM, a failed graceful attempt is killed in the same attempt, a retry kills once a signal was sent or tried; S2 refused by the compiler,
  a stored one counts as unset; release and detach wait for every mount, also without a process. `TestE2EAirflowDagLoadJudgementReadsTheEvidence`
  failed again in a full run (slice at 59 s instead of 60) and passed 5 of 5 later: timing-dependent, not touched.
  Main-session check of the fixes (2026-12-25): two corrections sent back and done: a retry after a failure before any signal gives the grace period again; heartbeats also cover
  the data plane cleanup and the runtime's close. Setup containers mount no service volume, so one left behind holds no claim. `TestAvailableVolumeIsClaimedOnce` also run on a real
  etcd 3.5.16: one claim in every order. nerdctl 2.4.5 with its containerd 2.2.2 on a cca-iso VM: earlier containers listed (one exited), foreign ones with a copied label or a similar name untouched,
  stops confirmed. Full `go test ./...` and lint clean. A second timing-dependent test, not touched: `TestCLIServerDependentCommands/get_nodes` failed once under parallel -race, then 5 of 5.
  cca-iso after the fixes (2026-12-25, build of 58b94a69, sha256 014501c2, against the build of f533524e, same script; PostgreSQL on a local volume):
  shutdown of 46 s with a client connected, `termination_grace_period 45s`: before, node `unreachable` after 32 s and all 7 instances replaced; after, node `alive` throughout, none replaced, same ID again after 2.8 s.
  Image with stop signal 999: before, 4 attempts over 45 s, never stopped; after, SIGTERM, 10 s grace period, killed, replacement 2.1 s later.
  Waiting instance recorded running while a foreign container has the volume: before, `running 1/1` with its endpoint; after, `pending 0/1` with the reason, no endpoint.
  Ended foreign container still there, service scaled to 0: before, `available`; after, `detaching` with the container named in the log, `available` once it was removed. 0 overlaps in all cases.
  Two disturbances of these runs are not M358: M359 (the waiting instance started only after another one's setup steps) and M360 (new, filed: replaced instances after a killed agent).
  Round 2, the last (2026-12-25, on 6063ab5a): `code-reviewer` REQUEST CHANGES, `security-audit` NOT CLEAN, Codex approve without findings, patterns REQUEST CHANGES. Again no path to a second container on
  an exclusive volume; S1 closed, S2 closed for negative values. None fixed yet, waiting for the user:
  R2-1 High and R2-2 Medium (nerdctl runtime only, both from the C3 fix, confirmed by the main session): the recognition of earlier containers is not strict enough (container_stop.go, trackEarlierContainers); it
  also takes up containers of another live CCattler process on the same machine. R2-3 Medium (nerdctl before 2.4.0): one unreadable container fails the whole list and mount report.
  R2-4 Medium (all runtimes, reproduced): an instance waiting for the removal of its own previous container stays `running` with its endpoint (instance_stop.go, retryUnconfirmedRemoval).
  R2-5 Low: a grace period near the largest duration overflows in the nerdctl stop.
  Patterns, must-fix: P1 wrong "exclusive" note for an NFS volume never attached (api/status_volume.go); P2 runtime/nerdctltest is a test package in production code; P3 image download logic twice
  (volume_ownership.go, agent.go). Optional: volume records read once per container at the agent's stop, unconfirmedRemovals beside failedStops, contenders per status call, one inspect per container, function lengths.
  The patterns review follows the fixes. One failure in the reviewer's loaded run, `TestE2EAirflowDagLoadJudgementReadsTheEvidence` (off by one second), passed 5 of 5
  alone; not touched by this change, recorded as a timing-dependent test.
  Fixed (2026-12-25, user approval), red first (scratchpad m358-rework2/red_*.log). R2-1, R2-2: random owner ID per node as a label, a lock per process, and every stop, removal and exec by container
  ID from the own start or a recovery in which owner, instance label, ID and name agree. R2-3: mounts from the container's specification, an unreadable container is unknown and blocks only
  exclusive volumes, recovery from nerdctl 2.4.0. R2-4: `pending` in every path that waits for the own old container, also a start that cannot remove it, both runtimes. R2-5: 0 to 24 h.
  P1 to P3 and one read of the volume records at the agent's stop done.
  Main-session check: eight points sent back and done, among them: names in the list are read as JSON (a container made outside nerdctl could still forge a line), `pending` instead of `failed`
  for a start that cannot remove the previous container, no ready-made removal command in logs, and, found only with the real nerdctl, a container with a broken specification makes the
  unfiltered `nerdctl ps` fail: questions about one container now ask by ID.
  Real nerdctl 1.7.7 and 2.4.5 on a cca-iso VM with real agent processes: agent killed and started again keeps the wanted container and removes the unwanted one; a second process with
  the same owner refuses to run; an agent of another store and five crafted containers: nothing touched; broken specification: exclusive start and release wait, others start and stop.
  cca-iso, containerd, container that cannot die (frozen disk) after a config change: before `running 1/1` with its endpoint for the whole time, after `pending` without endpoint once the
  first stop attempt has failed (about 15 s; until then it is still published running), 0 overlaps.
  Known limits: an own container with a broken specification still fails the node's list; with an old nerdctl an instance waits until its leftover container is removed by hand; containerd reports a frozen shim's
  task as "unknown", which is shown as an exit (older behaviour, no overlap). Timing-dependent, not touched: `TestDistributedSpreadAcrossNodes` failed once under load, then 5 of 5;
  `TestCLIServerDependentCommands/get_nodes` failed again under parallel -race.
  cca-iso, containerd, build of 05ac7e7a's code (sha256 85fcf9d8), 0 overlaps in each: waiting for a foreign container; ended container keeps the claim; stop signal 999 (killed after 10 s, next one 1.7 s later); shutdown of 46 s
  (node `alive`, none replaced, same ID after 3.1 s). A first run of the last one replaced 3 instances: M360, after a killed agent; after the frozen disk 68 s without a container: M359.
  Limited extra review (2026-12-25, on 05ac7e7a, by the user's decision): `code-reviewer` REQUEST CHANGES, `security-audit` NOT CLEAN, Codex approve. No way found to stop or delete another owner's container with nerdctl.
  R2-1, R2-2 and R2-5 closed, R2-4 closed on the cluster, R2-3 partly. Four findings, each confirmed by the main session, none fixed, waiting for the user:
  R3-1 (reviewer Medium, main session High, older than the diff, both runtimes): a foreign container whose name equals the ID of a stateful instance counts as that instance's own in containersUsing
  (volume_ownership.go): two running containers had the volume, on nerdctl 2.1.6 and 2.4.5 and on containerd (pgs-0); with another name the instance waits. This breaks the invariant.
  R3-2 Medium (nerdctl before 2.4.0): an own container that nerdctl cannot list still fails the node's list; confirmed on 2.1.6, not on 2.4.5. Worse than the limit recorded above.
  R3-3 Medium (nerdctl, from the fix of R2-4): an own container that could not be looked up is treated as one that must be removed (agent.go, waitForPreviousContainer): a healthy one can be restarted.
  R3-4 Low (nerdctl, agents without root): the lock directory depends on XDG_RUNTIME_DIR, so two processes of one owner can miss each other.
  Patterns: constant pullIfNotPresent unused (must go, no dead code); optional: grace period of volume-less stops beside an unreadable container, repeated policy in planAgentStop, a second fake script.
  Outside this change, code-read only: with containerd two CCattler processes on one machine share a namespace without an owner check (e.g. `cca run-container --runtime containerd` beside an agent).
  R3-1 to R3-4 and the unused constant fixed in 12eb28b8 (2026-12-25), checked on cca-iso with that code (cca sha256 2986aefa): containerd, stateful pgs-0, foreign container in namespace `ccattler` named like the instance, with one or both labels
  copied, with the labels of another service and the fitting ID: never two running containers on the volume (the last one counted as own and was stopped: M362). nerdctl 2.4.5: the same and a container with the full name; the instance waits,
  an unrelated one starts. Look-ups failing for 10 s after a killed agent: both containers kept, reason shown and cleared, an unwanted one stopped only once readable. containerd frozen for 15 s: nothing replaced. nerdctl 1.7.7 and 2.1.6 refused by
  `cca agent` and `cca run-container`. A second process of the same user is refused in another environment (root and a normal user); root is not blocked by the user's lock.
  Tests: full suite, lint, vet, -race on agent and runtime pass. In the developer's parallel run three integration tests failed, all pass alone, cause not diagnosed: TestInstancesGetUniqueIPsFromNodeSubnet, TestNodeFailureUpdatesNetworking (new names),
  TestDistributedSpreadAcrossNodes (recorded before).
  Review of 12eb28b8 (one `code-reviewer`, 2026-12-25): REQUEST CHANGES, no patterns finding, Codex 1 finding discarded. Three findings, each confirmed by the main session, none fixed, waiting for the user:
  R4-1 High, older than 12eb28b8, whose refusal message now advises the switch that leads to it: the mount report sees only the runtime's own containerd namespace (`ccattler` for containerd, `default` for nerdctl; the second is from the code).
  A container of the other namespace is no user of the volume. On cca-iso: container in `default` on the volume, restart of pgs-0: two running containers. Reached by a switch from the nerdctl to the containerd runtime while an old container
  runs, and by a plain `nerdctl run -v` by hand beside a containerd agent. **The invariant does not hold on containerd.** The containerd checks above did not cover it: their foreign containers were in `ccattler`.
  R4-2 Medium, rest of R3-3, older than 12eb28b8: volumeHolderReason (volume_ownership.go) takes any Status error for "not running" and stops a running container; needs a record left `detaching` and one failed look-up.
  R4-3 Medium, new in 12eb28b8: the reason "its container cannot be read" stays for the rest of a crash-loop wait although the container is readable again, and hides the exit.
  Found by the way, not filed yet: a node whose agent ended before its first heartbeat stays `alive`, and instances placed on it stay `pending`, also after `cca drain` (node `x` on cca-iso, made by a check of the main session, left as evidence).
  R4-1 to R4-3 and the version message fixed in d6642dd0 (2026-12-25), also a mount of the volume's directory through a symlink or a second bind mount, found by the main session on cca-iso (two containers ran; old build).
  Checked on cca-iso with that code (cca sha256 e0502580): containerd, stateful pgs-0, foreign containers in `default` and `moby`, with the instance's own container name or another, and paths through a symlink, a symlink to the parent and
  a second bind mount: pgs-0 waits, names `container/NAMESPACE/NAME`, starts after the removal; an unrelated path does not block. nerdctl 2.4.5: the same with foreign containers in `ccattler` and another namespace; web-1 runs meanwhile.
  List of namespaces fails for 6 s: db-0 waits, web-1 starts, db-0 starts afterwards. One failed query at position 1 to 8 with the record `detaching`: container kept in all; the build of 12eb28b8 replaced it at 4 to 8. Exit reason back
  with the rest of the wait after 4 s unreadable. Task supervisor frozen for 10 s: reason shown, container kept. containerd frozen for 15 s: nothing replaced.
  Tests: full suite, lint, vet, -race on agent and runtime pass. In the reviewer's first parallel run under load `agent` failed once, the test's name was not kept; it then passed 5 times. Open, not diagnosed.
  Review of d6642dd0 (one `code-reviewer`, 2026-12-25): the invariant holds on both runtimes within the machine's containerd (by code and fakes; on cca-iso by the checks above); REQUEST CHANGES for four findings, Codex 2 discarded, no
  patterns finding. None fixed, waiting for the user:
  R5-1 High, nerdctl with containerd 2.3 or newer, older than this diff: when a container's supervisor does not answer, nerdctl prints an empty status with exit code 0, and the agent takes it for an exit: a serving instance goes to back-off,
  after an agent restart its container is removed and started again. Shown by the reviewer with nerdctl 2.4.0 and a proxy; the main session confirmed the code and the test, but on cca-iso (containerd 2.2.2, status "unknown") the agent waits.
  R5-2 Medium, nerdctl, new: an ID that is the beginning of another (`etcd`, `etcd-backup`) makes the container unreadable, all exclusive volumes of the machine stay closed. Confirmed on cca-iso.
  R5-3 Medium, both runtimes, new: an exited container with a mount path that does not answer blocks starts, against the decision that a container without a process blocks none. Confirmed by test and code.
  R5-4 Medium, both runtimes, older: a state "unknown" between the list and the status question publishes a serving instance as `starting`, its endpoint is dropped. Confirmed by test and code.
  Measured by the reviewer: one nerdctl mount report over 203 containers took 4 to 6 s on a loaded machine, repeated in each cycle while an instance waits (the agent's loop is held up, see M359).
  R5-1 to R5-4 fixed in 9266a077 (2026-12-25), the reviewer's reproductions kept as `TestEmptyStatusIsNotAnExit`, the ID tests in nerdctl_lookup_test.go, `TestExitedContainerWithDeadMount`, `TestUnknownObservationKeepsTheServingState`.
  R5-1 concerns containerd 2.3.0 to 2.3.7 and 2.4.0 to 2.4.2 only (sources of all tags; 2.3.8 and 2.4.3 answer "unknown" again). Checked with nerdctl 2.4.5 on a temporary containerd 2.4.2 with its own socket and directories on
  cca-iso-worker-2 (cluster runtime 2.2.2 untouched), a supervisor frozen for about 20 s: d6642dd0 set the healthy instance to pending and tried to remove its container; 9266a077 keeps it running with a reason, also after an agent restart,
  container kept, an unrelated instance starts meanwhile. On cca-iso (cca sha256 77260fe9): R5-2 `etcd` and `etcd-backup`: starts (before: closed); R5-3 with a mount answering ESTALE on containerd: starts (before: pending), release by tests
  only; R5-4: its window was not hit in 13 freezes on the build before, tests only. Repeated: foreign containers in `moby`, symlink, one failed query at 8 positions, supervisor frozen on containerd: as before.
  Tests: full suite, lint, vet, -race on agent and runtime pass.
  **Slow nerdctl scan, from the namespace fix, open:** 200 more containers in another namespace on a VM with 2 CPUs: one mount report takes about 23 s, repeated while an instance waits; an unrelated instance did not start within 24 s
  (12eb28b8: 3 s; without the 200 containers: 2 s). 9266a077 does not change it. One nerdctl call for all 200: 6 s. The containerd runtime reads the same 200 in 0.2 to 0.3 s.
  Limited review of 9266a077 (same reviewer, only the four, no Codex): all four closed, the invariant holds. One new finding, confirmed by the main session with the reviewer's test, not fixed, waiting for the user:
  R6-1 Medium, nerdctl, from the fix of R5-2: when the new question before `nerdctl stop` fails (container_stop.go, notAttempted), the stop counts as attempted although no signal was sent, and the retry kills without the grace period.
  R6-1 and the slow nerdctl scan fixed in 585e3596 (2026-12-25; cca sha256 83b215b1 on cca-iso, nerdctl 2.4.5 on a temporary containerd 2.4.2 on cca-iso-worker-2, the cluster's 2.2.2 untouched). Compared with 30e7da64:
  Grace period, real postgres on an exclusive volume, 30 s: one failed question before the stop: before killed without a signal, `in production`; now 30 s, `shut down`. Stop command cut off after 3 s and the next question failed: before killed
  about 11 s after the signal; now the retry got the 21 s left, `shut down`. Healthy stop and pgs-0 on containerd: clean.
  Scan with 200 more containers, a foreign holder removed after 20 s: 13 to 14 s in 201 inspect calls, back to back -> 3.1 to 3.6 s in 2 calls, about 15 s between them. Unrelated web-1 starting after 27.6 s -> 4.1 s. Freed volume taken after 22 s -> 20 s
  (6 s in a run before the last correction; it depends on when the next scan is due). A broken specification does not fail the call.
  Repeated: foreign containers in `default`, `ccattler`, another namespace, symlink: the instance waits, unrelated ones start; one failed query at 8 positions: container kept (at 3 of them the record was repaired only after the run's 4 s; repeated with 14 s: repaired);
  supervisor frozen under a restarted agent (2.4.2) and under a serving instance (2.2.2): containers and endpoints kept.
  Tests: full suite, lint, vet, darwin build, integration, -race on agent and runtime pass.
  Limited review of 585e3596 (same reviewer, only these two, no Codex): APPROVE, both confirmed, the invariant holds, no finding. Added during the work, judged sound by the reviewer: a release that looks free scans once more in the same cycle.
  **Still open for M358's final report:** (1) a second mount of only a directory inside the volume is not detected; (2) evidence: waiting of a release beside an exited container with a dead mount, by tests only; (3) the short window of an unknown state (R5-4)
  was never hit on the cluster, by tests only; (4) decided earlier: when the graceful stop command fails and the next question is answered, the kill follows in the same attempt, so a containerd restart during a shutdown can shorten the grace period;
  (5) nerdctl: every stop of a container scans once for its grace period where exclusive volumes are recorded, and a scan still holds the loop for its duration (M359, M364); an instance can wait up to 60 s plus a scan for a volume freed from outside.
  Closed by the user on 2026-12-25 with these five limits accepted; summary: [implementation-report.md](implementation-report.md).
- [x] 5.4 Push CI, then one full Deploy Testbed run together with M356's naming part, both started by the user. The result is reported with the
  container times and M357's recovery delays, not only with `ready`. Verify: run ID and `full run` in its summary.
  - Test run 52286006940 and full Deploy Testbed run 52286042235 on abc7c256 (2026-12-28) passed: run kind `full`, eBPF, no check group skipped, replay
    51 passed, 0 failed, 0 skipped. `deploy-run:exclusive-volume-no-overlap` (all 3 nodes watched, the overlap made on purpose was seen),
    `deploy-run:database-clean-shutdown` and `deploy-run:stateful-identity-after-node-loss` passed. That log has no container or client times.
  - Times: cca-iso, the published v1.121.2-beta, 2026-12-28, PostgreSQL on local volumes: `pgs` (stateful, same ID) and `m358final` (stateless),
    replaced at the same moment. Container times from containerd's events, UTC. In every round three clients (another node, a container on another node, the
    database's own node) began an attempt every 0.25 s without a time limit of their own, and one more tried again and again with 1 s per attempt.

    | Data plane, action | Database | Old stopped | New started | None | Attempts begun meanwhile | Retrying client succeeds after the stop |
    |---|---|---|---|---|---|---|
    | nftables, restart | `pgs` | 12:54:51.040 | 12:54:54.087 | 3.0 s | refused at once | 4.0 to 4.3 s |
    | | `m358final` | 12:54:48.444 | 12:54:51.001 | 2.6 s | refused at once | 3.5 to 4.1 s |
    | nftables, rollout | `pgs` | 12:55:59.332 | 12:56:03.127 | 3.8 s | end within 4.2 s | 4.2 to 4.7 s |
    | | `m358final` | 12:56:00.041 | 12:56:03.420 | 3.4 s | end within 3.1 s | 3.7 to 3.8 s |
    | eBPF, restart | `pgs` | 12:58:12.370 | 12:58:17.939 | 5.6 s | all hang 132 to 136 s, then fail | 7.0 to 8.0 s |
    | | `m358final` | 12:58:08.393 | 12:58:13.833 | 5.4 s | all hang 132 to 136 s, then fail | 6.6 to 7.7 s |
    | eBPF, rollout | `pgs` | 13:01:25.402 | 13:01:29.326 | 3.9 s | end within 4.1 s | 4.5 to 4.7 s |
    | | `m358final` | 13:01:27.954 | 13:01:31.115 | 3.2 s | end within 4.2 s | 3.5 to 4.4 s |

  - **8 replacements, 0 overlaps; every database found its last shutdown clean.** From a retrying client's last success to its next one: 3.7 to 13.3 s.
  - **The 132 to 136 s with eBPF are M357, not a failure of this change's volume safety.** M357 stays open.
  - **Observed, cause not established:** the time without a container after a restart is longer with eBPF (5.4 to 5.6 s) than on 2026-12-25 (1.3 to 3.1 s for ordinary
    replacements, 5.2 and 5.3).
  - **Excluded:** the first round. `m358final` was still initialising its data directory, and the clients overloaded `pgs` at its limit of 50m CPU. Afterwards both had
    500m, and a round began only when both answered.
  - Evidence: `~/ccattler-handoff/m358-m368-final-2026-12-28/`. Closed by the user on 2026-12-28, with the five limits accepted on 2026-12-25.
