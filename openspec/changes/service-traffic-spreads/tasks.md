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
- [ ] 2b.1 The tests of the added scenarios first, recorded failing on 81690c1b's code or named as guards
- [ ] 2b.2 One-step replacement of every service and gate chain; client lists named after gate and instance (D6)
- [ ] 2b.3 Linux-only test files named `_linux_test.go`; `GOOS=darwin go vet ./network` passes
- [ ] 2b.4 Docs and graphs; the limit of remembered clients per instance measured and documented
- [ ] 2b.5 3.1 again on the result; main-session check; cca-iso with both firewalls again, sticky gate and UDP included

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
- [ ] 3.4 Independent review: correctness, and patterns against `design/Anti-pattern.md` with data structures and algorithms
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
- [ ] 3.5 E2E run in which `deploy-run:network-before-init` passes, and a full Deploy Testbed run (user starts both); only then can M372 close
