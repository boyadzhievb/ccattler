# Tasks

Milestone M358. Requirements: `specs/`. Decisions: design.md D1-D10. Implementation approved 2026-12-25. The `lead-developer` does groups 1
to 4, the main session groups 0 and 5.

## 0. Before the start (main session)

- [x] 0.1 The user's decisions on D5 to D8 recorded. Result: design.md "Decisions of the user", 2026-12-25.
- [x] 0.2 The user's go for the implementation. Result: design.md "Decisions of the user", 2026-12-25; local commits only.

## 1. Tests first

- [ ] 1.1 Flow 41 rewritten and Flows 34 and 40 adjusted in design/runtime-invariant-flows.md. Verify: `go test ./integration/ -run TestDocCrossCheck`.
- [ ] 1.2 `TestExclusiveVolumeNeverHasTwoRunningContainers` and `TestExclusiveVolumeAcrossNodeLoss`, with a runtime that records start and confirmed
  end. This is the missing direct proof of the overlap. Verify: the ID-changing cases fail on the base commit with both intervals in the
  message; the same-ID restart is expected to pass there and must fail with a broken version.
- [ ] 1.3 The other Go tests of the specs. Verify: recorded per test as failing on the base commit, or as a guard with a broken version.
- [ ] 1.4 Tests that required the old behaviour, each with its reason: `TestAgentReplacementClaimsAttachmentBeforeOldStops`,
  `TestAgentTwoInstancesOnOneNodeMountExclusiveVolume`, `TestStorageControllerForceDetachOnUnreachableNode`, `TestVolumeForceDetachOnUnreachableNode`,
  `TestVolumeReattachAfterForceDetach`, `TestStorageControllerMigratesDetachingLikeAttached`. Verify: no other test is changed for this.
- [ ] 1.5 `deploy-run:exclusive-volume-no-overlap` and `deploy-run:database-clean-shutdown` in the volume checks of `test/e2e/`, reading end and start
  times from containerd. Verify: on cca-iso with the old program the first fails.

## 2. Runtime

- [ ] 2.1 D3: confirmed stop in every runtime of the production wiring, and a status that separates "not found" from an error. Verify:
  `TestContainerdStopConfirmsRemoval`, one shared contract test over all runtimes.
- [ ] 2.2 D1: the runtime reports each container's mounted host paths, for containers of earlier versions too. Verify: contract test, and on cca-iso
  for a container the old program started.
- [ ] 2.3 D5: the image's stop signal and the grace period. Verify: `TestGracefulStopWithExclusiveVolume`.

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
