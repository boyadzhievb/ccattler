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
- [x] 4.4 Independent reviews: correctness, security (files on the machine, removal of network resources), patterns with data structures and algorithms. Each finding recorded as fixed or rejected.
  Round 1, 2026-12-25, commit b0c130d6. Four findings, all confirmed by the main session; all fixed in 4.4a and closed by round 2 (4.4e), whose findings are closed too (4.4i):
  - R1 High (correctness review; also seen on cca-iso-ctrl): a namespace created on the agent's main thread keeps that thread, so the
    process check finds the agent itself and the network is not released until the agent restarts. 13 of 40 agent starts in the reviewer's runs.
    The creation code is older; M360's check makes it block an instance.
  - R2 High (correctness review): every release reads the NAT rules with `iptables`; on a node without it (website/installation.md installs
    only nftables) no release completes and no exited container starts again. The CNI plugin uses nftables rules there. Touches D10: user decision.
  - R3 Medium (security review): `web-0`'s container is named `web-web-0`, the instance ID of service `web-web`: that instance cannot start beside it.
  - R4 Medium (patterns review): entries of `network_leftovers` kept without proof are not removed when the cause is gone, until the agent restarts.
  Rejected: Codex's finding that a failed container delete makes the start wait forever; the next cycle lists the container and removes it.
- [x] 4.4a Rework after round 1 (design D10, D12 to D15). Tests first, each recorded failing on 1ab2a0cf. Verify: the tests the spec names. Result 2026-12-26: implemented, address-range decision included; runtime, agent, api, types pass with -race; real bridge and host-local contract passes with and without iptables (user namespace); each fix shown to fail its test in a copy with that fix broken (not run on 1ab2a0cf itself).
- [x] 4.4b Installation documents: which firewall tools a node needs. Verify: `TestDocCrossCheck`. Result: website/installation.md; TestDocCrossCheck passes.
- [x] 4.4c Main-session check of the rework; findings recorded here.
  2026-12-26, before the rework was committed: `-race` on runtime and agent clean, lint 0. Three findings, back to the implementer:
  - V2: a failed or hanging address allocation is retried every cycle without pause or shared limit, and creates and deletes a container each time.
  - V3: a record that cannot be read counts as no record, so that the start would silently take a new address.
  - V4: a reservation that cannot be read counts as destroyed and could be overwritten although it names another holder.
  - V5 (seen on cca-iso-ctrl): with 3 hanging and 4 healthy dead instances the hanging ones used the shared time in every cycle; the healthy
    ones did not start in 69 s. The same with a hanging delete.
  All fixed (network_schedule.go: unfailed first, then fewest attempts, then longest waiting). Final tree: `-race` runtime and agent, all other packages,
  lint 0, darwin build. One earlier full run failed only in the install.sh tests: they had linked the session's guard around `rm`; passed twice since.
  Known, not changed: `cca run-container` beside an agent on one containerd frees the other's address of an instance without a container; the two
  already remove each other's containers (M362).
- [x] 4.4d cca-iso on the final build: agent crash, power loss, upgrade with real leftovers, a node without `iptables`, repeated agent starts, same ID **and same IP**, reports that disappear. IDs, counts and times recorded here.
  Result, 2026-12-26. Build 1bf56575aa50 (before V5):
  - Upgrade from M358 (83b215b18a61) with 19 leftovers it had made: all released within 78 s; every ID and IP kept on 3 nodes; one connection answered 80 of 80 requests.
  - Node without `iptables` (cca-iso-worker-2): power cut, then agent and process kills: same IDs and IPs; nft rules equal the containers; a rule with a foreign comment and a foreign
    table stayed. After `iptables` came back: same IPs, no nft rule left. Contract as root on real plugins 1.9.1 with and without `iptables`, and the main-thread test: pass.
  - Reservation destroyed, and missing: own IP again. Taken by another holder: waits, reason names IP and holder, nothing created, runs once it is free. Planned agent stop: same IPs.
  - Store unreachable for 9 s at the agent's start: nothing started, then the same IPs. Range changed to 10.71.187.0/24 and back: new IPs, warning with the five facts, kept at the next restart.
  - containerd dead for 64 s across the due reading: nothing removed; same IDs and IPs 12 s after its return.
  - Reports cleared without an agent restart after their causes were removed: a namespace, NAT rules, a destroyed reservation.
  Final build dfa021f11445: agents replaced by a kill on 3 nodes, same IPs; 20 agent starts with all containers killed (10 on two nodes), 0 with another ID or IP, 0 with the main thread in a
  container's namespace (1bf56575aa50: 32 more, 0 and 0); power cut: 8 instances with the same IDs and IPs; `deploy-run:same-id-after-agent-crash` with IPs: pass.
  Plugin hanging for 3 instances: with ADD the 7 healthy ones ran after 65 s, with DEL the 5 healthy ones after 42 s, all with their IPs (1bf56575aa50: not in 68 s).
- [x] 4.4e Review round 2 (last), limited to R1 to R4, D12 and their interaction with ownership and cleanup. Then stop and report.
  Round 2, 2026-12-26, on 2ffc814c (correctness with one Codex run: approve; security; patterns). R1 to R4 closed. Three findings confirmed in the code, fixes approved the same day (4.4f):
  - S1 High (correctness and security, independently; caused by D12): an instance that was stopped and replaced for good keeps its address until instance-gc deletes its placement, never while its service
    has fewer running instances than desired. One service that keeps failing uses up the node's /24, and new instances of every service fail there. Real plugins in private namespaces: 253 of 253 in about
    5.5 minutes, no recovery 45 s after the configuration was corrected; 1ab2a0cf: 3 to 4 addresses. agent/network_leftovers.go:25, runtime/network_sweep.go:247.
  - S2 Medium (patterns): `due` ranks by release history only, `admit` also by allocation history; with 6 or more hanging allocations the release of an unplaced instance waits 10 minutes or longer
    (simulated clock) and is missing from the report meanwhile. runtime/network_schedule.go:225.
  - S3 test gap, no product defect: `TestInstanceKeepsAddress/reservation_missing` passes without `restoreReservations`.
  Seen beside it, older than M360: the crash-loop counter is deleted as soon as no instance is `failed`, which is right after each replacement, so the back-off does not grow (controllers/failure.go:210).
- [x] 4.4f Fix S1 (D16), S2 (D17), S3. Tests first, each recorded failing on 872190c8; S3 fails with `restoreReservations` removed. Verify: the tests the spec names. Result 2026-12-26: D16 and D17 implemented; runtime and agent pass with and without -race, other packages, lint and darwin build pass; 21 protections each broken once and caught.
- [x] 4.4g Main-session check of the fixes; findings recorded here.
  2026-12-26: read against D16, D17 and every scenario; -race runtime and agent, all other packages, lint 0, darwin build. Two findings, fixed with tests that failed before:
  - W1: the 60 s were counted from the start of a reading; a judgement made late in a slow one could be less than 60 s before the next. Now from its end.
  - W2: when `never_ran` could not be withdrawn, the created task and its container stayed, because containerd deletes a created task only when it is killed.
  And a log text (`%!w(<nil>)`), seen in 4.4h. Older than M360, not changed and not checked on real containerd: whether a task whose start failed is left `created`.
- [x] 4.4h cca-iso: a service that keeps failing beside a healthy one, `cca restart` and scale-down of a stateful service, agent crash and power loss inside the 60 s, a store that cannot be reached, 6 or more hanging allocations beside a removed instance, `deploy-run:same-id-after-agent-crash`.
  Address reuse, a premature release or a race: stop and investigate before the review.
  Result, 2026-12-26, build dd34c0ee85fa. A watch on every node compared running containers with reservations every 2 s: no shared address, no container on an address reserved for another, no ID with a second address.
  - Before (dfa021f11445): 3 failing instances and 6 with a failing startup probe: 27 to 119 addresses for 27 to 32 containers in about 5 minutes, then the circuit breaker stopped the replacements. After the upgrade all but one per container were free within 3 minutes.
  - One instance replaced every 3 to 4 s for over 10 minutes (container cannot be created): its address was free at once each time, at most 1 `never_ran` record at a look.
  - `cca restart` of a stateful instance, the server down for 135 s: address kept, the instance back with it. Scaled down for 30 s and up: same IDs and IPs.
  - Stopped for good, then: agent killed after 45 s: free 126 s after the kill; power cut after 40 s: free 75 s after the agent's start; store unreachable for 141 s: kept meanwhile, free 87 s after its return.
  - 7 hanging allocations beside 3 finished instances: free after 172 s, when each hanging one had had one turn; `cca describe node` named them as waiting; the 7 came back with their IPs.
  - Record directory made read-only when `never_ran` appeared: the task was not started, no task, container or address was left, and the instance ran afterwards.
  - 4 more agent starts with all containers killed: same IDs and IPs. `deploy-run:same-id-after-agent-crash`: pass. Its first run failed with my limit of 60 s: a replaced instance's address needs two new readings after each agent start (free 78 s after it); the check's own limit is 300 s.
  Seen beside it: M359 (a setup step held up cca-iso-worker-1 for over 5 minutes).
- [x] 4.4i One additional correctness review (user's exception), narrowly on 4.4f. Then stop and report.
  Result, 2026-12-26, on 6f2668c3: approve, no finding of Critical, High or Medium; the one Codex run approved too. S1, S2 and S3 closed; the two-reading rule judged authoritative and race-safe. 12 protections broken one at a time, each caught by a test. The reviewer ran no
  -race, full suite or cluster; those are 4.4g and 4.4h. Noted, no defect: with the last check removed, a test run hung, probably `TestStartAgainstAddressRelease`, which waits without a time limit.
- [x] 4.5 The closing full Deploy Testbed run, started by the user. Verify: run ID and `full run` in its summary.
  run `52286042235` on abc7c256 (2026-12-28), run kind `full`, eBPF, no check group skipped, replay 51 passed, 0 failed, 0 skipped.
  `deploy-run:same-id-after-agent-crash` passed: one agent kill on one node, a stateful and a stateless container back with ID and IP, no network left over.
  **Not covered by it:** power loss, a node without `iptables` and hanging plugins (cca-iso, 4.4d and 4.4h). CI skips the network tests that need root
  (`TestNetworkPluginContract/real`, `TestNamespaceIsNeverCreatedOnMainThread`); they last passed by hand on 2026-12-26.
  Closed by the user on 2026-12-28 with these limits.
