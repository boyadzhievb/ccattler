# Tasks

## 1. Tests first
- [x] 1.1 Write the Go tests the spec names; record each failing on the old code, or say why it guards old behaviour
  - `network/service_traffic_test.go`, harness `service_traffic_net_test.go`. Run on the rules of b3dc8f9b with real
    `ip`, `nft` and `iptables` in unprivileged namespaces (none skipped).
  - Failed: `TestConnectionsSpreadWhilePassesRun/nftables`, `/iptables` (a 300, b 0, c 0);
    `TestRemoteInstanceAnswersAfterRestart/nftables`, `/iptables` (15 answers, all from the local instance);
    `TestRemovedServiceRulesComeBack/nftables`, `/iptables` (60 connections after the rules came back: all to a);
    `TestServiceRulesChooseAtRandom/{nftables,iptables}-{2,3,7}` (`numgen inc`, `--mode nth`);
    `TestStickyFirstChoiceIsRandom` (`--mode nth`).
  - Passed, guarding existing behaviour: `TestOpenConnectionSurvivesPasses/nftables`, `/iptables` (connection tracking
    already keeps connections), `TestServiceRulesChooseAtRandom/{nftables,iptables}-1` (one instance already had a
    direct rule). The open-connection and foreign-rule parts of `TestRemovedServiceRulesComeBack` also held before.
  - After the change all pass; spread samples a 99 b 113 c 88 (nftables) and a 97 b 102 c 101 (iptables).
- [x] 1.2 Record E2E run 52145267728 as the failing run of `deploy-run:network-before-init`, the cause strongly supported, not directly proven
  - E2E run 52145267728 (a628071a, nftables) failed at `deploy-run:network-before-init`: the other node's container
    answered by its own address, never through the service address. Cause strongly supported, not directly proven (no
    copy of the rules was kept).

## 2. Implementation
- [x] 2.1 Random choice in the nftables and iptables service rules, and in the iptables sticky first choice (D1)
  - `numgen random mod N`; `--mode random --probability` with ten decimals (`randomShareMatch`, used by both iptables chains).
- [x] 2.2 `shadow_dataplane.go` compares with the new rule text; existing tests that name `numgen inc` updated, reason recorded
  - Changed in `nftables_dataplane_test.go` (two checks, `mod 2` and `mod 3`) and `benchmark_test.go` (one): they named
    the rule text `numgen inc`, which D1 replaces with `numgen random`. What each checks (the modulus) is unchanged.
- [x] 2.3 The E2E check makes up to five connections per round under one shared deadline, then the slow sample (D4); saves rules and answers on failure; its self-tests extended; limit unchanged
  - The old loop let a late answer pass (shown with the b3dc8f9b script: 1 s limit, answer after 2.2 s, "reached").
    The time is now read after the answers, in milliseconds. While the init step runs, the rounds keep their own 15 s
    from when the step is seen to run, as before, and a late answer fails there too.
  - Self-test and `shellcheck -x` pass, as do all `test/e2e/*selftest.sh`. Not run on a cluster yet.
- [x] 2.4 Docs: `design/dsl-reference.md`, `design/TESTING.md`, network graph, website networking and upgrade pages
  - Also `design/graphs/DATA_PLANE_GRAPH.md`.

## 2b. After review round 1 (user, 2026-12-27)
- [x] 2b.1 The tests of the added scenarios first, recorded failing on 81690c1b's code or named as guards
  - On 81690c1b's code, real tools, nothing skipped. Failed: `TestStickyClientsStayThroughPasses/nftables` and
    `/iptables` (a client moved at round 1); `TestStickyClientsStayWhenInstancesChange` (clients of remaining instances
    moved); `TestUDPSocketsSpreadAndStay/iptables` (a datagram refused); `TestNoConnectionFailsDuringRewrites/iptables`
    (20665 of 23228); `TestRefusedChainKeepsItsRules` stand-in and real (the chain changed);
    `TestStickyFirstChoiceIsRandom` (the new list names). Passed, guards: `TestUDPSocketsSpreadAndStay/nftables`,
    `TestNoConnectionFailsDuringRewrites/nftables` (in that run; see below).
  - `TestStickyFirstChoiceIsRandom` changed: the list names it expects are now hash of gate and instance (D6), not the
    hash of the gate and a position.
  - Added beyond the spec: `TestIptablesRestoreTakesOnlyCheckedValues` (no stored value adds a line to the input).
- [x] 2b.2 One-step replacement of every service and gate chain; client lists named after gate and instance (D6)
  - `replaceChain`, `iptables-restore --noflush --wait=5`: the legacy variant waits for the xtables lock (seen: 1.7 s,
    then success; a command without `-w` fails at once), the nft variant has no lock. Only checked IPv4, port and
    `tcp`/`udp` and generated names reach the input. Jump-first removal already held; unchanged.
  - iptables tests of the traffic file also pass with `iptables-legacy` through `PATH` links.
- [x] 2b.3 Linux-only test files named `_linux_test.go`; `GOOS=darwin go vet ./network` passes
- [x] 2b.4 Docs and graphs; the limit of remembered clients per instance measured and documented
  - Three runs, 400 clients, three instances: each list ends at no more than 100 entries; with 99 others on its
    instance a client is still remembered, after 100 it is out of the list and placed anew at random. The 30 minutes
    from the first connection are read from the rule (`--rcheck` does not renew), not timed.
- [x] 2b.5 3.1 again on the result; main-session check; cca-iso with both firewalls again, sticky gate and UDP included
  - **Open, two nftables scenarios of the spec are not met; nftables is not changed (not approved; D1 and D6 leave it).**
    Both predate M373: its nftables change is only the random choice of a service's instance.
    1. `TestStickyClientsStayThroughPasses/nftables` fails every run. D1 says nftables keeps a sticky client by a hash;
       the `jhash` rule has no seed, so the kernel draws a new one with every rule and each pass moves clients.
       Experiment (reverted): `jhash ip saddr mod N seed 0xcca` passes 3 of 3 runs. For the user.
    2. `TestNoConnectionFailsDuringRewrites/nftables` fails in some runs: 30 runs, 10 of 193094 connections refused,
       9 runs affected (iptables: 0 of 210093). Experiment (reverted) with `flush table` in place of `delete table`:
       2 of 195952. The cause is not established. For the user.
  - lead-developer, 3.1 on this result: gofmt, golangci-lint, vet with `ebpf`, darwin vet of `./network`, doc tests,
    E2E self-tests, `openspec validate --strict` pass; `-race` passes for `./agent ./cmd/cca ./api` and fails in
    `./network` only on 1 above (2 did not occur in that run).
  - `./integration` alone failed once in `TestE2EAirflowDagLoadJudgementReadsTheEvidence` ("expected 3@60", got
    `3@59`), a self-test this change does not touch; it passed in the self-test loop right after. **Possible test flake, not a
    confirmed test bug** (user 2026-12-27): separate from M373 unless it comes again and an investigation shows a connection.

## 2c. nftables keeps its table and map (D8; user decision 2026-12-27)
Local commit approved by the user on 2026-12-28; no push.
- [x] 2c.1 The tests of the added scenarios first, recorded failing on the present code or named as guards
  - lead-developer, 2026-12-27. New: `network/nftables_lifecycle_linux_test.go`, `network/nftables_update_test.go`.
    10 runs on the old `nftables_dataplane.go` (`go test -overlay`, HEAD ba86f843), runs failed:
    `TestServiceChangesUnderTraffic/nftables` 5 (1 to 3 refused each), `TestInstanceChangesUnderTraffic/nftables` 7
    (refused), `TestStickyClientsStayThroughPasses/nftables` 10, `TestNoConnectionFailsDuringRewrites/nftables` 3.
    `TestRepeatedPassKeepsTableAndMap` fails. So the traffic tests fail on the old code only by chance, not every run.
  - **Guards** (pass on the old code too): `TestAddressMovesToAnotherTarget`, `TestDeletedPartsComeBack/*` (8 cases),
    `TestFirstPassReplacesAnOlderTable`, `TestInstanceChangesUnderTraffic/iptables`.
    (Corrected in review round 2: `TestInstanceChangesUnderTraffic/iptables` is no guard. It fails every run on HEAD's
    iptables file; the first runs replaced only the nftables file.)
- [x] 2c.2 Fixed seed, one plain rule per instance, table and main map kept, exact removal of old entries and chains,
  whole replacement at the first pass and after a refused transaction; no set in the isolation rules
  - With the change, 10 runs of each test above: all pass, no refused connection, no client moved. gofmt,
    golangci-lint 0 issues, `go vet -tags ebpf ./...`, `GOOS=darwin go vet ./network`, doc tests, 11 E2E self-tests,
    `openspec validate --strict`, `-race` network/agent/cmd/cca/api, `./integration` alone: pass. nft 1.1.3 only;
    nft 1.0.2 not tried.
  - Existing tests changed, rule text only: `nftables_dataplane_test.go` isolation ports `{ 2379, 2380 }` ->
    `2379-2380`, and twice `jhash ip saddr mod 2` -> `jhash ip saddr mod 2 seed 0xcca`;
    `TestServiceRulesChooseAtRandom/nftables-N` wanted `numgen random mod N map {` (or the direct rule), now the
    whole chain, one `numgen random mod <left> 0` rule per instance. `shadow_dataplane.go` and `benchmark_test.go`
    need no change. Harness only: `connectTo`, `trafficNode.instances`, the `nft` stand-in keeps the rulesets it is given.
  - F1 (main-session check), fixed: two services with instances on one address, protocol and port fail the pass, naming
    both, and nft gets nothing, as nft's refusal did before 2c. `TestDuplicateAddressFailsThePass` failed before the fix.
- [x] 2c.3 Graphs, `design/networking.md` where it shows the rules, website pages
  - DATA_PLANE, NETWORK, EXTENSIBILITY, CALL graphs; `design/networking.md` (it showed no rules, a paragraph added),
    `design/TESTING.md`, website networking and upgrading.
- [x] 2c.4 Main-session check: every scenario, the tests run again, lifecycle probes of its own
  - Main session, 2026-12-27: all code and tests read against D8 and the scenarios. Own runs: `-race` network, agent,
    cmd/cca, api, golangci-lint, vet with `ebpf`, darwin vet: pass, nothing skipped. That was before F1's fix; the fix was
    read, and `-race ./network` after it run by the lead-developer.
  - Found F1 (two services on one address, see 2c.2), fixed. One more effect: with a sticky gate on the shared address
    nft used to accept the rules; now that pass fails too.
  - Own probe: 150 services added and removed at once, 160 passes, 15714 connections beside them: none failed, 20 open
    ones kept.
  - nft 1.0.2 (Ubuntu 22.04's package, unpacked beside) accepts replacement, update, seeded hash and entry removal.
  - One write as root on a VM (nft 1.1.6), 1000 / 3000 services with three instances: before 332 / 2964 ms, now 200 /
    542 ms. Accepted also with `wmem_max` 212992. Without root in the first namespace nft refuses 400 services (before:
    600); the agent runs as root.
- [x] 2c.5 cca-iso with nftables and iptables: E2E check, sticky gate, UDP, services and instances changed under traffic
  - 2026-12-27, build 9a376b0bf4ee (the working tree after F1), kernel and tools of Ubuntu "resolute". The data plane
    tests, also UDP and the lifecycle ones, run on worker-2 as root: pass. The configuration language has no UDP service
    and the agent never sets the protocol, so UDP cannot be tested through the product.
  - The product on worker-1, a minute of traffic while another service went 1-3-1-0-2 instances. nftables, two runs: 0 of
    1184 and 0 of 987 new connections failed; iptables: 0 of 849. 12 open connections: none broken, each time. 20 sticky clients: none
    moved, nftables 41 rounds (gate on port 80), iptables 24 rounds (gate on the second port, as in S1).
  - Deleted by hand, back after: nftables entry 66 and 190 ms, rules 787 and 834 ms, table 951 and 1162 ms; iptables rules 1805 ms,
    jump 1275 ms. A foreign table stayed.
  - The E2E check passes: nftables 14.8 s after the restart, iptables 10.9 s (limit 15 s). The time varies with stopping the agent, which stops its
    containers first: 6 restarts each of this build and of 3d1f06bed779 show no difference, and with each one of them took
    31 s to stop. Likely an Airflow worker using its 30 s; not examined. Then the strict check cannot pass on that node.
  - A first nftables run failed by the test's own fault, proven: its client addresses were on `lo`, and the kernel took one as the source for
    other nodes (`ip route get`: `src 10.9.9.1`; none answered). With them on the network card all passed. It shows an older weakness: the
    routes to other nodes name no source address, so a node with an extra address on `lo` loses its overlay. Filed as M375.

## 2d. After review round 2 (D10, D11; user decision 2026-12-27)
Local commit approved by the user on 2026-12-28; no push. No further review round, unless the main session's checks find a new concern.
- [x] 2d.1 The tests first, recorded failing on the present code or named as guards
  - lead-developer, 2026-12-27. New: `network/iptables_shared_rules_test.go` (stand-in, never skipped) and
    `iptables_shared_rules_linux_test.go` (real tools). Failed before the fix: `TestFlushedFirewallComesBack/iptables`
    (service refused, etcd reachable, no shared rule), all 6 `TestMissingSharedRuleIsRestored/*`, 12 of 14
    `TestSharedRuleFailureFailsThePass/*`, `TestCountIptablesVIPCommandsMatchesAPass` and the two benchmark count tests.
  - Guards (passed before too): `TestFlushedFirewallComesBack/nftables`, "main chain cannot be checked" (the listing of
    that chain already failed the pass), "a service's jump is refused".
- [x] 2d.2 D10: shared iptables rules checked and restored on every pass
  - Exit codes of `iptables` 1.8.11, nft and legacy alike: missing rule `-C` 1, also in a missing chain; `-C` of a jump
    to a missing chain 2; `-S` of a missing chain 1; `-N` of an existing chain 1. Held lock: legacy `-C` 4, nft takes no
    lock (1). Only 1 adds; the main chain is checked with `-S` and added with `-N`.
  - An idle pass runs 6 more `iptables` commands than before (10 services, no gate: 22 before, 28 now).
  - On iptables-legacy a lock held by another program at a check fails that pass; the next one checks again.
- [x] 2d.3 D11: `CountIptablesVIPCommands` and its tests; 21 for ten services with three instances
  - Existing assertions changed: `TestCountIptablesVIPCommandsScaling` 64 and 604 -> 21 and 201;
    `TestCountIptablesVIPCommandsEmptyBackends` 4 -> 1. The printed line now says "exec calls per pass for the services".
    Harness only: the stand-in has a "locked" file that makes a command end with 4.
- [x] 2d.4 Graphs and docs
  - DATA_PLANE, NETWORK, CALL, EXTENSIBILITY graphs; website networking (shared rules) and troubleshooting (the message
    `adding etcd isolation rule` is now `setting up global chain`). Upgrading page unchanged: nothing there became untrue.
  - Passed: gofmt, golangci-lint 0, `go vet -tags ebpf ./...`, darwin vet of network, doc tests, `openspec validate
    --strict`, `-race` network, agent, cmd/cca, the network tests with iptables-legacy, `./integration` alone.
- [x] 2d.5 Main-session check of both fixes; full flush and recovery on cca-iso with iptables and nftables
  - Main session, 2026-12-27: code and tests read against D10, D11 and the three scenarios, no new correctness or security concern, so no
    further review. Own runs: `-race` network, agent, cmd/cca, golangci-lint, vet with `ebpf`, darwin vet: pass, nothing skipped in network.
    `cca benchmark dataplane` prints 21 for 10 services with three instances.
  - cca-iso, build 2c2ae7ca2535, worker-1, `iptables -t nat -F` and `iptables -F`, then on nftables `nft flush ruleset`: right after the flush a
    container reached 2379 and 2380 of the node; the service address answered three times in a row 1.8 s (iptables) and 2.0 s (nftables) after the
    flush, both ports were blocked again, the agent was not restarted. iptables: each shared rule once, one log line.
  - Same build with iptables: 1241 new connections while another service changed, 0 failed; 12 open ones kept; 20 sticky clients, none
    moved; the E2E check passes, 9.4 s after the restart. The nftables code is that of build 9a376b0bf4ee (2c.5).
  - **Not healed by a pass, older, both firewalls, not a shared rule of D10:** the masquerade rules the container network plugin writes per container
    (`CNI-...`). After a full flush running containers reach other nodes' containers and services, but no machine outside the cluster network. Filed as M376.

## 3. Verification
- [x] 3.1 gofmt, golangci-lint, vet with `ebpf`, unit tests with `-race`, integration package alone, doc tests
  - All passed: gofmt clean, golangci-lint 0 issues, `go vet -tags ebpf ./...`, `go test -race -count=1` for
    `./network ./agent ./cmd/cca ./api`, `TestDocCrossCheck*`, `openspec validate --strict`, `./integration` alone.
- [x] 3.2 Main-session check of the code against every requirement; findings recorded here; the iptables rewrite gap measured
  - Main session, 2026-12-27: all code and tests read; run again: `-race` network, cmd/cca, api, all E2E self-tests,
    golangci-lint, vet with `ebpf`, shellcheck: pass, no test skipped in network. No assertion weakened, no code change needed.
  - Per connection: NAT rules, connection tracking; `TestOpenConnectionSurvivesPasses`. Sticky: remembered clients come first, as before.
  - For the user: the rounds while the init step runs share 15 s from when the step is seen, not from the restart, as
    before M373: the step may begin later than 15 s after the restart.
  - CI runs on ubuntu-latest, where the namespace tests may be skipped; the rule-text tests and, for nftables, the slow
    sample in E2E always run.
  - **Gap measured, real (lead-developer, 2026-12-27; not fixed, for the user).** Real iptables (nf_tables) in a
    namespace, three instances on `lo`, one new connection every 3 ms, a pass about 43 ms long:
    - one pass per second: 156 of 5000 and 606 of 20000 connections failed (3.0 to 3.1%);
    - passes back to back: 3838 of 5000 failed (77%);
    - no passes: 0 of 5000. nftables: 0 failed in all three cases (30000 connections).
    A connection that finds the chain empty or half filled is not translated; here nothing listened on the service
    address, so it was refused. Where a process on the node listens on that port on every address it would get the
    connection (read in the code, not measured). The flush and refill are older than this change.
- [x] 3.3 cca-iso with nftables and with iptables: connections one or more seconds apart reach every instance
  - 2026-12-27, the E2E check script itself, whoami on worker-1 and worker-2, worker-1's agent restarted. Old build
    8587f35036f8 (a628071a), nftables: the old check **passed**, because the instance the counter always chose was the
    remote one; the new check **failed** at the slow sample, all 14 requests to the service address answered by one
    instance, `numgen inc` in the rules it printed. So the fault is seen on a real cluster and the old check caught it only when
    the local instance came first. The link to E2E run 52145267728 stays strongly supported, not proven.
  - Build 3d1f06bed779 (this change): passes with nftables (answers 10.6 s after the restart) and with iptables (10.5 s);
    the slow sample reached both instances each time. The times include about 0.5 s per request through `vmherd ssh`.
- [x] 3.4 Independent review: correctness, and patterns against `design/Anti-pattern.md` with data structures and algorithms
  - **Round 1 (81690c1b), 2026-12-27.** Correctness: approve, no findings; Codex tried once and ended by the reviewer's
    time limit, so **no Codex result**. Patterns with the data structures and algorithms list: approve. Security: one
    Medium finding, everything else clean. Checked in the code and with real tools by the main session; **decided by
    the user the same day: S1 and the gap fixed with one-step writes (D6), P1 fixed, P2 accepted (D7)**:
  - S1 (Medium, confirmed): on iptables a source-ip sticky gate forgets its clients at every pass. The flush removes the
    last rules that use the `xt_recent` lists, and the kernel drops the lists. Two clients, a pass before each round:
    `abababab`/`babababa` before M373, `bbbbacba`/`bccacbac` with it; without passes both stay. Older, but a lone client
    always began again at the first instance, which hid it; the random choice shows it. Reached when the service's own
    jump does not cover the gate's port (two `expose` ports, the gate on the second). The spec's "a remembered one is
    kept" is not met; `TestStickyFirstChoiceIsRandom` reads only the rules.
  - Option for S1 and the gap of 3.2 together: write each chain in one step (`iptables-restore --noflush`). Prototype
    with real iptables: 5000 connections during 400 replacements back to back, none failed, the client stayed every time.
  - P1 (Low, confirmed): `service_traffic_net_test.go` uses a Linux-only constant without a `_linux` file name, so the
    package's tests do not compile on macOS. To fix by renaming both test files.
  - P2 (for the user): `runInPrivateNetwork` exists in `network` and `agent`, about 17 equal lines. A shared package needs
    an entry in the exception list of `design/Anti-pattern.md`.
  - Noted, no finding: no committed test for UDP; the reviewer's own (1, 3, 40 instances) passed.
  - **Round 2, the last (working tree on ba86f843), 2026-12-27.** Correctness: approve. Security: pass, S1 closed, sticky
    gates and UDP tested on nftables, iptables-nft and iptables-legacy. Patterns with the data structures and algorithms
    list: one Medium. Codex completed; its one finding (`iptables-restore --noflush` appends to a chain) is wrong: real
    restores left one rule. Checked by the main session, **both to be fixed here (user, same day: D10, D11)**:
  - P3 (Medium, confirmed): `CountIptablesVIPCommands` (`network/benchmark.go`) counts N+3 commands per service, the way before
    D6. `cca benchmark dataplane` prints 64 for 10 services with three instances; a pass now runs 21. Output only.
  - C1 (confirmed, older than M373): on iptables, `ensureGlobalChainAndJumpRules` returns at once after the first pass. After
    `iptables -t nat -F` and `iptables -F` service addresses are refused, three passes report success, until the agent restarts; the
    masquerade and etcd isolation rules do not come back either (read in the code). nftables heals at the next pass.
    The spec's "removed rules come back" is not met for these shared rules; the test removes only a service's own.
  - Noted: nftables does not check stored addresses as iptables now does (needs a direct store write, M181); `iptables -S`
    waits for no lock on iptables-legacy, the pass fails and says so. Both older.
  - Main session after the round: `-race ./network` passes with F1's fix.
  - **Timing risks for 3.5** (user: record them): on cca-iso the strict check answered 14.8 s after the restart with nftables (10.9 s with
    iptables), limit 15 s; stopping the agent usually takes 3 to 4 s, but took 31 s twice, once with each build. A failure at the
    limit is diagnosed; it is not put down to M373, and the limit is not relaxed, without evidence.
- [x] 3.5 E2E run in which `deploy-run:network-before-init` passes, and a full Deploy Testbed run (user starts both); only then can M372 close
  - E2E run 52182505054 on 627ec52f (2026-12-28, nftables) passed: the other node's container answered directly and through the
    service address 6.5 s after the restart (limit 15 s), again while the init step ran, and 12 slow connections reached 2 instances.
  - Full Deploy Testbed run 52187944306 on 627ec52f (2026-12-28) passed: run kind `full`, default workloads, no check group skipped, replay 22
    cases, 51 passed, 0 failed, 0 skipped. `deploy-run:network-before-init`: 3.0 s after the restart, 12 slow connections reached 2 instances.
    This cluster uses eBPF, so it does not exercise the changed rules: nftables is covered by the E2E run and cca-iso, iptables by cca-iso only.
