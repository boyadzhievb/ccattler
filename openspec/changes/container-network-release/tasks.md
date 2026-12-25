# Tasks

Milestone M360. Requirements: `specs/`. Decisions: design.md D1 to D11. Implementation approved by the user on 2026-12-25, local commits only. The `lead-developer` does groups 1 to 3, the main session groups 0 and 4.

## 0. Before the start (main session)

- [x] 0.1 The user's answers recorded with date. Result: design.md "Decisions of the user", 2026-12-25.
- [x] 0.2 The user's go for the implementation recorded (the same place). M356 does not start before this change is verified.

## 1. Tests first

- [ ] 1.1 The new flow in design/runtime-invariant-flows.md. Verify: `go test ./integration/ -run TestDocCrossCheck`.
- [ ] 1.2 A fake network plugin that keeps reservations, attachments and rules as the real one does, with the four answers of proposal.md, and a fake for namespaces and processes. Verify: a contract test runs the same cases against the
  fake and, as root on cca-iso, against the real plugins 1.9.1.
- [ ] 1.3 `TestContainerRestartsUnderSameIDAfterAgentCrash`, `TestStartReleasesLeftovers`, `TestStatefulNameSurvivesAgentCrash`, `TestStopReleasesNetworkOfEarlierAgent`. Verify: recorded failing on the base commit; `same_agent` passes there.
- [ ] 1.4 The other tests of the spec. Verify: each recorded as failing on the base commit, or as a guard that fails with a named broken version (without ownership proof, without absence proof, without the lock, with one reading only).

## 2. Runtime

- [ ] 2.1 D1: the record, written and synced before the resources. Verify: `TestAgentDeathDuringStartLeavesNoNetwork`.
- [ ] 2.2 D3 and D4: the two proofs; M358's reading extended by the network namespace path. Verify: `TestSweepKeepsResourcesWithoutRecord`, `TestSweepKeepsNetworkOfExistingContainers`, `TestSweepKeepsNamespaceWithProcess`.
- [ ] 2.3 D5 and D7: the release, judged by what is left, under the lock. Verify: `TestReleaseIsJudgedByWhatIsLeft`, `TestSweepDuringConcurrentStart`, `-race`.
- [ ] 2.4 D10: exact removal of surviving NAT rules. Verify: `TestReleaseRemovesSurvivingNATRules`, `TestPartialReleaseKeepsItsProof`; the names equal the real plugin's.
- [ ] 2.5 D6: stop, start and failed start use it; `containerCNIStates` is no longer needed for a release. Verify: tests of 1.3, `TestFailedStartsLeaveNoNetwork`, `TestFailedReleaseIsRetriedAndDoesNotHoldTheStop`.

## 3. Agent, documentation, testbed check

- [ ] 3.1 The waiting start with its reason. Verify: `TestStartWaitsWhenAbsenceIsUnknown`, `TestStartWaitsWhenOwnershipIsUnproven`; no `failed` is ever written in them.
- [ ] 3.2 D8: the sweep. Verify: `TestSweepReleasesLeftoversOfEarlierVersion`.
- [ ] 3.3 D11: limits, pauses, the fact and its display. Verify: `TestSweepIsBounded`; the parsers of `observed/node/` keys ignore the new key.
- [ ] 3.4 Graphs, design/etcd-schema.md, design/networking.md, the troubleshooting page (a start that waits for its network). Verify: `TestDocCrossCheck`.
- [ ] 3.5 `deploy-run:same-id-after-agent-crash` in `test/e2e/`: kills the agent on one node, then the process of a stateless and of a stateful container; both keep their ID, and the node's namespaces and addresses equal its containers. The namespaces that
  `cluster_test.sh` deletes between runs must not hide a leak within the run. Verify: fails on cca-iso with today's program, passes with the new one.

## 4. Verification (main session)

- [ ] 4.1 lint, unit and integration tests, `-race` on agent and runtime, darwin build.
- [ ] 4.2 Main-session check of the implementation against every requirement (CLAUDE.md); findings recorded here.
- [ ] 4.3 cca-iso: the five cases of proposal.md; the upgrade with the leftovers kept on cca-iso-ctrl (32 beside 4 containers on 2026-12-25) while a client's connection to a running container stays open; 20 agent kills; containerd stopped during a start and during the sweep; a foreign namespace, a foreign
  network and a container of another containerd namespace untouched; the reading's time with 200 containers. Verify: IDs, counts and times recorded here.
- [ ] 4.4 Independent reviews: correctness, security (files on the machine, removal of network resources), patterns with data structures and algorithms. Each finding recorded as fixed or rejected.
- [ ] 4.5 The closing full Deploy Testbed run, started by the user. Verify: run ID and `full run` in its summary.
