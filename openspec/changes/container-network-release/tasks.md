# Tasks

Milestone M360. Requirements: `specs/`. Decisions: design.md D1 to D11. Implementation approved by the user on 2026-12-25, local commits only. The `lead-developer` does groups 1 to 3, the main session groups 0 and 4.

## 0. Before the start (main session)

- [x] 0.1 The user's answers recorded with date. Result: design.md "Decisions of the user", 2026-12-25.
- [x] 0.2 The user's go for the implementation recorded (the same place). M356 does not start before this change is verified.

## 1. Tests first

- [x] 1.1 The new flow in design/runtime-invariant-flows.md. Verify: `go test ./integration/ -run TestDocCrossCheck`.
  Result: Flow 45 added; `go test ./integration/ -run TestDocCrossCheck` passed.
- [x] 1.2 A fake network plugin that keeps reservations, attachments and rules as the real one does, with the four answers of proposal.md, and a fake for namespaces and processes. Verify: a contract test runs the same cases against the
  fake and, as root on cca-iso, against the real plugins 1.9.1.
  Result: 2026-12-25, main session, as root on cca-iso-worker-2, plugins 1.9.1: all 5 /real cases pass
- [x] 1.3 `TestContainerRestartsUnderSameIDAfterAgentCrash`, `TestStartReleasesLeftovers`, `TestStatefulNameSurvivesAgentCrash`, `TestStopReleasesNetworkOfEarlierAgent`. Verify: recorded failing on the base commit; `same_agent` passes there.
  Result: base = edc66a3c plus test seams and no-op sweep: all fail, `same_agent` passes (its helper no longer requires the new record). All pass now.
- [x] 1.4 The other tests of the spec. Verify: each recorded as failing on the base commit, or as a guard that fails with a named broken version (without ownership proof, without absence proof, without the lock, with one reading only).
  Result: fail on the base, or guard with a broken version that fails it: no ownership proof, no absence proof, no lock, one reading, no release after a failed start. `TestNATChainNameIsThePlugins` and the api test cover new functions. The `another_process` cases were vacuous at first and were made stricter.

## 2. Runtime

- [x] 2.1 D1: the record, written and synced before the resources. Verify: `TestAgentDeathDuringStartLeavesNoNetwork`.
  Result: `TestAgentDeathDuringStartLeavesNoNetwork` passes (6 steps).
- [x] 2.2 D3 and D4: the two proofs; M358's reading extended by the network namespace path. Verify: `TestSweepKeepsResourcesWithoutRecord`, `TestSweepKeepsNetworkOfExistingContainers`, `TestSweepKeepsNamespaceWithProcess`.
  Result: the three tests pass; each proof removed makes them fail.
- [x] 2.3 D5 and D7: the release, judged by what is left, under the lock. Verify: `TestReleaseIsJudgedByWhatIsLeft`, `TestSweepDuringConcurrentStart`, `-race`.
  Result: tests pass, `go test -race ./runtime/` clean; without the lock `TestSweepDuringConcurrentStart` fails.
- [x] 2.4 D10: exact removal of surviving NAT rules. Verify: `TestReleaseRemovesSurvivingNATRules`, `TestPartialReleaseKeepsItsProof`; the names equal the real plugin's.
  Result: tests pass; `TestNATChainNameIsThePlugins` compares with the real plugin's example. Real rules not yet run (1.2).
- [x] 2.5 D6: stop, start and failed start use it; `containerCNIStates` is no longer needed for a release. Verify: tests of 1.3, `TestFailedStartsLeaveNoNetwork`, `TestFailedReleaseIsRetriedAndDoesNotHoldTheStop`.
  Result: tests pass; `containerCNIStates` replaced by the address map only.

## 3. Agent, documentation, testbed check

- [x] 3.1 The waiting start with its reason. Verify: `TestStartWaitsWhenAbsenceIsUnknown`, `TestStartWaitsWhenOwnershipIsUnproven`; no `failed` is ever written in them.
  Result: both tests pass, no `failed` written.
- [x] 3.2 D8: the sweep. Verify: `TestSweepReleasesLeftoversOfEarlierVersion`.
  Result: passes, with 29 leftovers beside 7 running containers.
- [x] 3.3 D11: limits, pauses, the fact and its display. Verify: `TestSweepIsBounded`; the parsers of `observed/node/` keys ignore the new key.
  Result: `TestSweepIsBounded` (with `recovers`) and `TestDescribeNodeShowsNetworkLeftovers` pass; `observed/node/` parsers read by attribute name.
- [x] 3.4 Graphs, design/etcd-schema.md, design/networking.md, the troubleshooting page (a start that waits for its network). Verify: `TestDocCrossCheck`.
  Result: three graphs, etcd-schema, networking, TESTING, troubleshooting page; `TestDocCrossCheck` passed.
- [x] 3.5 `deploy-run:same-id-after-agent-crash` in `test/e2e/`: kills the agent on one node, then the process of a stateless and of a stateful container; both keep their ID, and the node's namespaces and addresses equal its containers. The namespaces that
  `cluster_test.sh` deletes between runs must not hide a leak within the run. Verify: fails on cca-iso with today's program, passes with the new one.
  2026-12-25, main session, on cca-iso with a harness, not inside `cluster_test.sh`: fails with the agent of M358 (`create netns file:
  operation not permitted`, both IDs), passes with M360. Its first run failed on a reservation destroyed by a power cut; the check
  now names such a file and does not fail on it (two self-test cases added).

## 4. Verification (main session)

- [x] 4.1 lint, unit and integration tests, `-race` on agent and runtime, darwin build.
  Result, main session, 2026-12-25: `-race` on agent and runtime clean, lint 0, darwin build passes, every other package passes except
  `TestE2EAirflowDagLoadJudgementReadsTheEvidence`: failed once in the full run, passed 3 of 3 alone without a change. It reads the
  shell's second counter: a test bug older than M360, recorded, not fixed here.
- [x] 4.2 Main-session check of the implementation against every requirement (CLAUDE.md); findings recorded here.
  Finding V1 (2026-12-25, in rework): releases made by starts and stops ignore the retry pause and share no limit, so a hanging
  plugin costs every waiting instance up to 15 s in every cycle. Fixed: a failed removal waits out its pause, and failing releases
  share 10 s per cycle; seen on a real node under 4.3.
  Checked, no defect: containers left by init steps have no network of their own, so they cannot keep an instance's network. That
  they are left behind (5 on cca-iso-worker-1, made before M360) is an older leak, out of scope.
- [x] 4.3 cca-iso: the five cases of proposal.md; the upgrade with the leftovers kept on cca-iso-ctrl (32 beside 4 containers on 2026-12-25) while a client's connection to a running container stays open; 20 agent kills; containerd stopped during a start and during the sweep; a foreign namespace, a foreign
  network and a container of another containerd namespace untouched; the reading's time with 200 containers. Verify: IDs, counts and times recorded here.
  Results so far, 2026-12-25, build c0cc680659ed (before the rework for V1; the start, stop and sweep cases are repeated after it):
  - Upgrade on cca-iso-ctrl: 32 leftovers beside 4 containers released within 95 s; IDs and addresses unchanged; one client connection
    answered 100 requests in 100 s. Kept and reported: two foreign namespaces, a reservation of another network, NAT rules without a record.
  - Agent killed, then the process of a stateless container killed and a stateful one restarted: both run again under their ID in 6 s.
  - Record and attachment removed by hand: the start waits as `pending` with its reason; it runs after the namespace and reservation are removed by hand.
  - 20 agent kills with a container process killed each time (cca-iso-worker-1): 7 containers, 7 namespaces, addresses, NAT rules and records.
  - Power cut of cca-iso-worker-2: all 7 instances run again under their IDs 13 s after the cut. One reservation file was destroyed (14 bytes
    without a readable holder); it is kept and reported, so its address stays taken until an administrator removes it.
  - Agent of M358 (83b215b18a61) leaked 2 networks; after the M360 agent's start they were gone at the first look, 77 s later.
  Final build 47aab2309ea4, 2026-12-25:
  - Repeated with the same result: stateless process kill and stateful restart, unproven namespace, 20 agent kills, real plugin contract.
  - A recorded namespace used by a container of containerd namespace `default` stayed; one without a container was swept.
  - One reading of 206 containers in 2 containerd namespaces: 0.28 to 0.38 s (5 readings).
  - containerd killed 10 s after the agent's start and down for 64 s, across the due second reading: nothing removed. 3 s after its
    return the same containers ran and the proven leftover was released. The unit requires containerd: the agent does not start without it.
  - Plugin delete hanging for 80 s with 4 dead instances: 5 plugin calls in all; two new instances on the node ran after 11 s and 27 s;
    the 4 ran 23 s after the plugin worked again.
  Not run on a node: an unrelated start during the sweep itself (only `TestSweepDuringConcurrentStart`).
- [ ] 4.4 Independent reviews: correctness, security (files on the machine, removal of network resources), patterns with data structures and algorithms. Each finding recorded as fixed or rejected.
  Round 1, 2026-12-25, commit b0c130d6. Four findings, all confirmed by the main session; none fixed yet, waiting for the user:
  - R1 High (correctness review; also seen on cca-iso-ctrl): a namespace created on the agent's main thread keeps that thread, so the
    process check finds the agent itself and the network is not released until the agent restarts. 13 of 40 agent starts in the reviewer's runs.
    The creation code is older; M360's check makes it block an instance.
  - R2 High (correctness review): every release reads the NAT rules with `iptables`; on a node without it (website/installation.md installs
    only nftables) no release completes and no exited container starts again. The CNI plugin uses nftables rules there. Touches D10: user decision.
  - R3 Medium (security review): `web-0`'s container is named `web-web-0`, the instance ID of service `web-web`: that instance cannot start beside it.
  - R4 Medium (patterns review): entries of `network_leftovers` kept without proof are not removed when the cause is gone, until the agent restarts.
  Rejected: Codex's finding that a failed container delete makes the start wait forever; the next cycle lists the container and removes it.
- [ ] 4.4a Rework after round 1 (design D10, D12 to D15). Tests first, each recorded failing on 1ab2a0cf. Verify: the tests the spec names.
- [ ] 4.4b Installation documents: which firewall tools a node needs. Verify: `TestDocCrossCheck`.
- [ ] 4.4c Main-session check of the rework; findings recorded here.
- [ ] 4.4d cca-iso on the final build: agent crash, power loss, upgrade with real leftovers, a node without `iptables`, repeated agent starts, same ID **and same IP**, reports that disappear. IDs, counts and times recorded here.
- [ ] 4.4e Review round 2 (last), limited to R1 to R4, D12 and their interaction with ownership and cleanup. Then stop and report.
- [ ] 4.5 The closing full Deploy Testbed run, started by the user. Verify: run ID and `full run` in its summary.
