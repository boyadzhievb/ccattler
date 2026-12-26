# Tasks

Milestone M356. Requirements: `specs/stateful-identity/spec.md`. Decisions: design.md D1-D7. Implementation of group 2 approved 2026-12-25, after M358; group 3 not. The `lead-developer` does groups
1 to 3, the main session groups 0 and 4. Group 2 is needed before the closing Deploy Testbed run, group 3 is not.

## 0. Before the start (main session)

- [x] 0.1 The user's decisions on D3, D4 and D5 recorded. Result: design.md "Decisions of the user", 2026-12-25.
- [x] 0.2 The user's go for the naming part. Result: design.md "Decisions of the user", 2026-12-25; group 3 has no go.

- [x] 0.3 The paths checked against M358 and M360 before the implementation (user, 2026-12-26). Result: design.md D8.

## 1. Tests first

- [x] 1.1 A new flow for losses of stateful instances in design/runtime-invariant-flows.md. Verify: `go test ./integration/ -run TestDocCrossCheck`.
- [x] 1.2 The naming tests with the real controllers, scheduler and agents. Verify: recorded failing on the base commit; the guards
  (`TestExitedStatefulContainerIsNotReplaced`, `TestStatelessReplacementUnchanged`) pass there and fail with a broken version.
- [x] 1.3 Result 2026-12-26: it resets after each replacement, found in M360 and filed as M365. How the back-off grows for a stateless service today. Verify: the times here; if it resets, a finding for the user.
- [ ] 1.4 (belongs to group 3, not approved) The scale-down tests, which create the random IDs directly. Verify: `only_random` and the `mixed` cases fail on the base
  commit, `only_ordinals` passes; how a missing or unreadable count behaves today is recorded.

## 2. Naming after a loss

- [x] 2.1 D1 and D2. Verify: `TestPermanentLossKeepsOrdinal`, `TestPermanentLossIsReplacedOnce`, `TestStatefulReplacementRespectsBackoff`.
- [x] 2.2 D3. Verify: `TestUnreachableNodeKeepsStatefulInstance`.
- [x] 2.3 D8.7: garbage collection keeps a stateful instance placed on an unreachable node. Verify: `TestUnreachableNodeKeepsStatefulInstance/not_collected`.
- [x] 2.4 `deploy-run:stateful-identity-after-node-loss` in the node-failure test. Verify: it fails on cca-iso with the old program. Shown on cca-iso; its first run in the Deploy Testbed is 4.4.
- [x] 2.4a User documentation of the naming part: a stateful service waits for its unreachable node, keeps its name, and why (website/operations/disaster-recovery.md, which says today that every instance is replaced; troubleshooting.md; concepts/controllers.md; concepts/facts.md; reference/etcd-schema.md; operations/upgrading.md: changed behaviour). Verify: read against the code by the main session.
- [x] 2.5 etcd-schema.md, CLI reference, the call graphs. Verify: `TestDocCrossCheck*`.

## 2b. Node loss (design D9, approved 2026-12-26; starts after the naming part is reviewed)

- [x] 2b.0 The design checked against the store, the runner, the controllers, the agent and `enable-node`. Result: design.md D9, 2026-12-26.
- [ ] 2b.1 Preconditions in change groups, never dropped by the transaction limit. Verify: a heartbeat between scan and commit refuses the write.
- [ ] 2b.2 The confirmation: key, route, command, audit. Verify: `TestConfirmNodeLostIsAuditedAndVisible`, `TestConfirmNodeLostRefusals`, the route-authorization tests.
- [ ] 2b.3 The `node-loss` controller, the scheduler's exclusion, the storage controller's rule. Verify: `TestConfirmedNodeLoss/*`, `TestReplacementNeverBypassesVolumeOwnership`, M358's `TestUnreachableNodeKeepsExclusiveVolume/local`, `/loss_confirmed`, `/returns_before_move`.
- [ ] 2b.4 The agent: heartbeat before placements, cleanup report. Verify: `TestReturningAgentReportsBeforeStarting`.
- [ ] 2b.5 `enable-node`, `disable-node` and `drain`. Verify: `TestEnableNodeAfterConfirmedLoss/*`.

- [ ] 2b.6 User documentation of the node loss: one procedure in website/operations/disaster-recovery.md from the dead node to its readmission, and reference/cli.md, troubleshooting.md, upgrading.md. It says in plain words: the confirmation is the administrator's statement and no proof, and what happens if the machine still runs; data on the lost machine
  is not moved; later instances wait for earlier ones; a returned node gets nothing until `cca enable-node`, and why that can be refused; what confirming does not do. Also the flow in design/runtime-invariant-flows.md, design/controllers.md, storage.md and the graphs. Verify: the procedure followed word for word on cca-iso.

## 3. Scale-down

- [ ] 3.1 D5. Verify: `TestStatefulScaleDownSelection`, `TestStatefulScaleDownIsDeterministic`, `TestStatefulScaleToZeroOnlyWhenRequested`, and the existing scale-down tests unchanged.

## 4. Verification and closing (main session)

- [ ] 4.1 gofmt, `golangci-lint run ./...`, `go test ./...`; every requirement read against the code; broken versions fail their tests. Verify: output and findings here.
- [ ] 4.2 cca-iso: a machine lost and returned, one lost and confirmed, each scale-down case. Verify: script output with IDs, incarnations and container times.
- [x] 4.1a Main-session check of the naming part, 2026-12-26. `-race` for controllers, agent, api, scheduler and types, lint 0, self-test of the testbed check: pass. Every naming requirement read against the code. Looked for ways around it:
  - The tenant garbage collector (tenant/garbage_collector_instances.go) deletes an instance with its placement without the new rule. It has no production caller (M299), so it is not reachable: **a condition for M299**, not changed.
  - A random-ID instance (made by an earlier version) on an unreachable node, its service scaled to 0 and up again: the ordinal is created elsewhere while the old one may run. An exclusive volume is protected by M358; without a volume two containers of the service may run. Needs an explicit scale-down, which is outside this part: recorded.
  - Eviction and preemption stop an instance and keep its placement; the rebalancer never moves stateful services: no way around.
- [x] 4.2a cca-iso, naming part, 2026-12-26 (build 2b68a3823014 of 75b0ee91, stateful service with 3 instances and a liveness probe; scripts in the session's scratchpad `m356-verify/`, copied to `~/m336-iso/m358/m356/`):
  - Old program (M360 build): the testbed check FAILS as it must: `m356-old-1` was replaced by `99dd4022b0` on another node.
  - New build, node silent for 45 s and back: agent stopped (which ends its containers there), and agent frozen (container keeps running): PASS, same IDs and nodes, `cca gc instances` collected nothing of them.
  - Permanent failure by the liveness probe: same ID and node, new incarnation, no other ID. But the new container was replaced again, 3 times each in 2 runs: finding N1.
  - **N1 (High, now M367, not caused by 75b0ee91 alone):** a container that comes back with the same address has a new MAC address, and the node keeps sending to the old one: the neighbour entry stayed REACHABLE with the old MAC for over 25 s, health answers timed out although the new process ran. A plain crash of `m356-new-2`, which M356 does not touch, was cut off in the same way and was then drained by its liveness probe.
    So a healthy replacement fails its liveness probe and is replaced again. Same address on the same node is M360's D12; M356 makes a stateful replacement reuse it too. M360's checks compared addresses and records, not whether the restarted container could be reached. Not tested: how a build before M360 behaves, other containers on the bridge, nerdctl.
  - **N2 (Medium, fixed, 4.3c):** `cca get instances` shows "waiting for node" only when the instance has no exit reason, init or probe progress: `formatInstanceReason` (cmd/cca/command_status.go) prefers those, so a waiting instance showed its old probe failure. The API and `cca describe instance` have the right reason.
- [x] 4.3a (P1, P2 fixed, 4.3c) Patterns review of the naming part, 2026-12-26: two Medium findings, both confirmed in the code. P1: `parsePlacements` (controllers/helpers.go) repeats `parsePlacementsByNode` (drain.go) and `buildInstanceNodeMapFromPlacements` (network_policy.go). P2: `cca describe service|node` reads 9 instead of 4 facts per instance, one by one (counted by the reviewer: 900 instead of 400 reads for 100 instances).
- [x] 4.3b (C1, C3 fixed, 4.3c; C2 is M368) Correctness review of the naming part (round 1), 2026-12-26: no way found to two containers of one ordinal, no loop while waiting. Codex ran once, its one finding was discarded by the reviewer. Three findings, each confirmed by the main session in the code and in the reviewer's probe output:
  - **C1 (High):** a waiting instance stays a backend of a gate with `sticky` for as long as its node is gone, so clients pinned to it fail. The VIP path leaves out nodes without a heartbeat (`resolveServiceBackends`), `buildRouteConfigFromEntry` (agent/dataplane.go) does not. Before, the replacement ended it. Fix where the VIP path does it: the endpoint facts keep such an instance on purpose (Flow 13).
  - **C2 (Medium, in M356 and older than it):** the drain controller writes `derived/node/{node}/drain/evict/{id}` and nothing deletes it, so an ordinal drained from a node stays pending with its placement there, also after `cca enable-node`. True for every healthy stateful instance before 75b0ee91 too; new is that one which fails on a draining node also ends there.
  - **C3 (Medium):** a returning agent usually reads the `node_failure` mark before the controller clears it (cycle every second, heartbeat every five) and stops the healthy container that waited; it then comes back as a new incarnation. Safe, but an avoidable restart of a database, against the design's failure table. `isInstanceMarkedForSkip` (agent/agent.go). `/container_kept` passes only because its harness runs the controllers first.
- [x] 4.3c The fixes of C1, C3, N2, P1, P2 checked by the main session, 2026-12-26 (build 29e3961422db): `-race` for agent, controllers, api, types, scheduler, cmd/cca, lint and DocCross pass; diff read against each finding. cca-iso, agent and container of `m356-new-2` frozen for 40 s, client on another node (`m356/sticky.sh`):
  - Old build: a client with the sticky cookie of the silent instance got three timeouts before the breaker opened; the source-ip rule kept the two silent backends for the whole outage.
  - New build: the source-ip rule keeps only the live backend and gets all three back; `cca get instances` names the node it waits for; no further ID.
  - **C1 was only half fixed:** the agent's gate listener (`network/userspace_proxy.go`) chooses its backends itself and still offered the silent one. Missed by the review and the first fix, found here. Fixed for every request of that listener (`network/stale_backend_filter.go`), with one rule for "silent node" shared with the data plane (`network/node_staleness.go`). A service whose
    instances are all on silent nodes answers 503 at once and is not activated.
  - Final build 80c2814b9e5a (`m356/sticky3.sh`): through the listener and through the service address, the client's first and every further request in the outage was answered by a live instance; afterwards by its own one again, whose process was still the same. `-race`, lint (whole repository) and DocCross pass.
  - C3 was not seen on cca-iso with the old build either (the order of two loops decides); it is shown by `TestReturningNodeKeepsItsStatefulContainer/agent_first`, which fails on 75b0ee91.
  - **Seen, older than M356, not fixed:** with the eBPF data plane a client pinned by `sticky source-ip` keeps its backend for up to 300 s without a look whether it still exists (`network/ebpf/cca_helpers.h`), also after a normal replacement. Read in the code, not reproduced: M369.
  - Not from this change: after its restart worker-1's agent was held up for 2 minutes by an Airflow init step and had no overlay interface until then, so no other node reached its containers (M359).
- [x] 4.3d Second and final review of the naming part, 2026-12-26 (7d96b91f, worktree at e8596674):
  - Patterns: P1 and P2 are fixed (describe: 7 scans, no single reads, whatever the number of instances). **One Medium finding, open, confirmed in the code by the main session: P3.** While a node is silent, the gate listener (`network/stale_backend_filter.go`) reads the node of each instance one by one, under a lock that requests of all services share, again every second; the data plane (`withoutStaleBackends`) does the same for each route in each cycle. Counted by the reviewer for 100 instances: 101 reads for a request; 305 per cycle without routes, 811 with five. With 1 ms per read (simulated) a request to another service waited 123 ms. No wrong backend; slower while a node fails.
  - Decided by the user, 2026-12-26: fix P3 here, checked by the main session alone (no further review round), narrow, routing and failover unchanged. How: design.md, "P3".
  - **P3 fixed, checked by the main session, 2026-12-26.** The diff was read branch by branch against the old code; `-race` for network and the data plane, lint and DocCross pass.
    - Same backends: the new comparison tests (300 instances, four nodes, one to three silent and back, moved placements, unknown nodes) were run on the **old** code too and pass there; only the read counts fail (300 for a gate request, 300 and 1800 per cycle with 0 and 5 routes; now 3).
    - Real etcd: 128, 129, 300 and 1000 instances, no wrong node; 1000 instances 31 ms instead of 443 ms.
    - cca-iso (build 91d1bbc8c746, `m356/p3.sh`, `p3b.sh`): 40 instances, agent of worker-2 frozen for 34 s: its 14 addresses are gone from the kernel rules, and none of 400 requests by the gate or the service address went there; no request failed in any phase; after its return it is used again.
    - Difference, accepted: a failed read now concerns up to 128 instances for one cycle (1 s) instead of one; they are kept, as before.
    - The reads of container addresses and host ports in the data plane are still one by one (older, not part of P3).
  - Correctness: **approved, the naming part passes.** C1, C3 and N2 are fixed on every path of round 1; no second container of one ordinal in ten down and return cycles, scaled down, moved, evicted, or with a new image; it holds together with M367 and M368. Codex ran once, its finding was discarded.
  - Known behaviour, older: when some backends of a `source-ip` gate go silent, nftables can also move clients of healthy backends.
  - Test bug, outside this change: `TestExitReasonReturnsAfterUnreadable` (`agent/failed_query_test.go:88`, M358) compares a countdown text and failed once under load ("59m59s" for "1h0m0s"); 15 of 15 alone. To be fixed in the test.
- [ ] 4.3 `code-reviewer` (correctness, then patterns with data structures and algorithms) and `security-audit` (new route): at most two rounds, stopping after each
  for the user. Verify: each finding fixed or rejected here.
- [ ] 4.4 Push CI, then one full Deploy Testbed run together with M358, both started by the user. Verify: run ID and `full run` in its summary.
