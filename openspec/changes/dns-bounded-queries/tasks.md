# Tasks

Milestone M348. Requirements: specs/service-discovery/spec.md. Decisions: design.md D1-D5. The `lead-developer` does groups
1 and 2, the main session groups 0, 3 and 4. Committed on 2026-12-24, after both
problems were fixed and verified.

## 0. Records (main session)

- [x] 0.1 User approval, 2026-12-23 (design.md, "Decisions recorded during apply").

## 1. Problem A: bounded work (D1-D3, D5)

- [x] 1.1 Tests first: `TestDNSForwarder_CachedFloodStaysBounded`, `TestDNSServerFloodStaysBounded`,
  `TestDNSForwarder_ClientLimitProtectsOthers`, `TestDNSForwarder_UpstreamsHaveSeparateLimits`,
  `TestDNSForwarder_ReleasesSlots`, `TestDNSLimiter`. Verify on the base commit: both flood tests fail because the
  goroutines grow past the limit (the tests stop by themselves far below the crash). Record the output.
  - Red on d0e25118, `go test ./network/ -run 'FloodStaysBounded|ClientLimitProtectsOthers|UpstreamsHaveSeparateLimits'`:
    goroutines +3264 (forwarder) and +3465 (server, 2802 in work); external resolver got 131 (want 130) and 514 (want
    513). `TestDNSLimiter`, `TestDNSForwarder_ReleasesSlots`: build failure, `undefined: dnsLimiter`.
- [x] 1.2 The limiter and its use in both processes. Verify: the 1.1 tests pass, also with `-race` and `-count=10`.
  - The 1.1 tests pass with `-count=10` and with `-race -count=10`; `golangci-lint run ./network/...` 0 issues;
    `GOOS=darwin go build ./cmd/cca` ok. `go test ./network/`: one failure, the M346 test named under 2.3.

- [x] 1.3 D5's time limit and D6: `TestDNSServerHangingStoreReturnsSlots` and `TestDNSReplyNeverWaits` first, recorded
  failing on the 1.2 code, then the fix.
  - Red on 1.2: `TestDNSReplyNeverWaits` (ran, not skipped) "448 replies, longest 3.07s";
    `TestDNSServerHangingStoreReturnsSlots` "hanging lookups = 2048, want 0 after 4s". Green after `dns_reply.go` and
    `dnsServerQueryTimeout` (`go test ./network/`). A query given up gets no reply, not NXDOMAIN.

## 2. Problem B: one upstream query per question (D4)

- [x] 2.1 Tests first: `TestDNSForwarder_IdenticalQueriesShareOneUpstreamQuery`, `TestDNSForwarder_DifferentQueriesDoNotShare`,
  `TestDNSForwarder_SharedQueryFailureIsNotKept`. Verify on the base commit: the first fails with 100 upstream queries.
  - Red on d0e25118 (copy of the commit plus the two test files) and on the 1.3 code: 100 upstream queries in all four
    reply kinds; different queries 4 (want 3); failed shared query 4 (want 2).
- [x] 2.2 The shared query. Verify: as in 1.2.
  - `go test ./network/ -run DNS -count=10` and `-race -count=10` ok, nothing skipped.
  - Test bugs found on the way, both in the new flood test and fixed without changing a bound: (1) on go1.26.12
    `runtime.NumGoroutine` counted 2708 with about 2 alive while the GC ran after many had ended (seen as "grew by
    2645"), so new highs are confirmed with a stack dump; (2) "another client got no reply" once under `-race`: it
    resent every 100 ms and only 10-18% of attempts are answered during the flood, now every 10 ms.
- [x] 2.3 All `TestDNS*` tests of M342, M343 and M346 pass (record types, incomplete and cut messages), unchanged except for
  the one named in design.md, "Decisions recorded during apply". `gofmt`,
  `golangci-lint run ./network/...`, `GOOS=darwin go build ./cmd/cca`, the short suite (only the two M336 tests are red).
  NETWORK_GRAPH.md sections 4-5, constants, line numbers.
  - `go test -short ./...`: only `integration` fails, with `TestE2EWorkloadStartupWindowHoldsApplicationAttempts` and
    `TestE2EDefaultWorkloadsFitNodeCPUAfterPlatformReserve` (M336). `gofmt` clean, `golangci-lint run ./network/...` 0
    issues, `GOOS=darwin go build ./cmd/cca` and `go vet ./network/` ok. NETWORK_GRAPH.md sections 4-5 updated.

## 2b. After review round 1 (D7, D8; user, 2026-12-23)

- [x] 2.4 Tests first, recorded failing on the round-1 code: `TestDNSForwarder_LostPacketIsSentAgain`,
  `TestDNSForwarder_LateClientsGetTheirOwnQuery`, `TestDNSServicesIgnoreAnswers`.
  - Red on the round-1 code: no reply after a lost packet and no second packet (both D7 tests); both services replied to
    messages marked as answers, looked them up and asked for slots.
- [x] 2.5 D7 and D8. `TestDNSForwarder_SurvivesOnlyWrongReplies` and `TestDNSForwarder_SharedQueryFailureIsNotKept` count the
  second packet exactly, and check that it is the same packet; nothing else in them changes. All `TestDNS*` tests pass, also
  with `-race` and `-count=10`; lint, darwin build, short suite; NETWORK_GRAPH.md, and CALL_GRAPH.md's DNS lines.
  - `-test.run DNS -test.count=10`, plain and `-race` binaries, each in its own network namespace: PASS, nothing skipped.
    `golangci-lint run ./network/...` 0 issues, gofmt clean, darwin build and vet ok. `go test -short ./...`: only the two
    M336 tests are red. No other existing test needed a change. Go 1.26.12 from the cache, `GOPROXY=off`.
  - Rework: the M348 tests with a silent or holding upstream count distinct queries (sender and bytes). Overlay with a
    20 ms resend: they pass (20 repeats); the old counting fails; sharing off and raised limits still fail.
  - That overlay showed a D7 fault: the resend time also limited the send, so a sender stalled past it sent nothing.
    `TestDNSForwarder_SendsAfterAStall` red ("writing to upstream: ... i/o timeout"), then only the read gets that time.
    `-run DNS -count=5`, plain and `-race`, PASS; lint 0 issues; darwin build ok.

## 2c. After review round 2 (user, 2026-12-24)

- [x] 2.6 External total 4096, control plane total unchanged at 512. The per-client limit still holds: a test in which one
  client meets its 128 while the external total has room, and `TestDNSForwarder_UpstreamsHaveSeparateLimits` at the new total.
  - The new total test was red at 512 ("upstream received 513 queries, want 545"), green at 4096 (0.6 s, 1.6 s with
    `-race`). `TestDNSForwarder_ClientLimitCountsEveryPort`: four ports of one address stop at 128, another is served.
    Both use an unexported `upstreamTimeout` (always `dnsForwarderReadTimeout` in production) set to 1 min, so a slow
    runner cannot lose slots while filling; held queries are answered at the end.
- [x] 2.7 `TestDNSPendingTracksAskedClients`: which clients a packet was sent for, over the first packet, the packet sent
  again, a timeout, the new query for late clients, and completion. It fails when `markSent` is never called, called only for
  the first packet, or called after the send.
  - Passes 5 times plain and with `-race`. Overlays, each failing: `markSent` never ("record = {0 0}, want {1 1}"), first
    packet only ("{0 0}, want {2 2}"), after the write ("packets sent when each send was recorded = [1 2], want [0 1]"),
    `expire` ignoring `askedCount` ("upstream received 5 packets, want 4").
  - After 2.6 and 2.7: `-run DNS -count=10` plain and `-race`, each in its own network namespace, PASS without skips;
    whole `network` package ok; lint 0 issues; gofmt clean; darwin build and vet ok; short suite: only the M336 tests.
- [x] 2.8 (main session) Memory, goroutines, sockets and ports at 4096 waiting lookups; full DNS suite; own checks, which
  are not a review.
  - 2026-12-24, main session's own checks, not a review: whole network package and all `TestDNS*` tests with `-race` pass, lint 0
    issues, darwin build ok, short suite: only the two M336 tests are red. Three broken versions each fail the test made for
    them: `markSent` without effect, `expire` ignoring it, and no per-client limit.
  - 4096 waiting lookups in a test process: one goroutine and one socket each, 49-86 MB more memory (the most with the
    longest names), 0.3-0.6 of a CPU core; all of it returned when the load ended.
  - On a node (4.6): 51-55 MB more memory, 4118 open files of 524287, up to 28,155 of 65,536 connection-tracking entries, which
    stay for 30 s. Every failed lookup writes a log line, about 1,000 per second at the limit; journald then dropped some
    of the agent's lines once. Follow-up: M350 (user, 2026-12-24).

## 3. Verification (main session)

- [x] 3.1 Read the code against each requirement, look for missed cases, rerun the tests on the base and on the fix, and
  repeat the runs of M346's review.
  - 2026-12-23: code read against every requirement; no defect found. `go test -race ./network` ok, lint 0 issues, darwin
    build ok, short suite: only the two M336 tests are red.
  - The runs of M346's review were repeated: memory and goroutines stay flat, and there is one upstream query per question.
    Under overload the kernel still drops packets at the shared socket, so DNS on that node is degraded while it lasts.
    Figures and scripts are kept outside the repository until the release.
  - Seven of the new tests failed while one of those runs shared the loopback with them; they pass alone, with all CPUs busy,
    and with that run in its own network namespace. An error of that check, not of the tests or the fix.

## 4. Isolated deployment and reviews (main session)

- [x] 4.1 cca-iso: rollback copies of binary and configuration on each node; install and restart `cca server`, check DNS;
  then the agents one at a time with reconnection and health after each.
  - 2026-12-23 20:37-20:41, binary sha256 9375953b (scripts and output in `~/ccattler-handoff/m348/`): rollback copies in
    `/root/m348-rollback` on each node; `cca server` restarted, its DNS checks pass, no container changed; then the agents of
    worker-2, worker-1 and ctrl, each alive again with 16 of 16 instances ready before the next one. 30 DNS checks, 0 failed.
- [x] 4.2 Workloads, service discovery, record types, cut-off queries and large replies as in M342 and M346; the client
  address the forwarder sees for a container is the container's own.
  - 2026-12-23: 40 of 40 DNS checks (A, AAAA, TXT, upper case, unknown name, 27 cut-off queries) on the three nodes and the
    control plane; google.com TXT with EDNS 1029 bytes whole and marked as cut without; lookups in the containers at most
    0.047 s. Every node sees a container's own address, and no rule translates traffic to the node itself.
  - All services answer by VIP from every node and by name from the containers, except port 8081 of `whoami-multiport`:
    refused with M346's binary in the same check too, a known gap (M191, one VIP port per service); the program listens on port 80 only. The webserver was
    refused from one node at first; it was still starting after the agent restart (M347) and answers now.
  - No flood was sent on cca-iso; the evidence for both problems is 3.1's.
- [x] 4.3 `code-reviewer` (with patterns) and `security-audit`, at most two rounds, stopping after each for the user.
  - Round 1, 2026-12-23: patterns APPROVE, security APPROVE, correctness CHANGES REQUESTED with one Medium, confirmed by the
    main session: a retry joins a shared query whose upstream packet was lost and fails with it (base: 3 of 3 resolved after
    2.5 s; fix: 0 of 3). Fixed by D7. CALL_GRAPH.md:955 still names `handleForwardedQuery`.
  - Round 2 (last), 2026-12-24: correctness APPROVE, patterns APPROVE; round 1's Medium is closed. Security: D7 and D8 APPROVE,
    one Medium about D2's totals, confirmed by the main session; details outside the repository.
  - User, 2026-12-24: the Medium is contained by 2.6 and fixed by M349, not by this change. Both rounds are used; 2.6 to 2.8 were
    checked by the main session only, which is not a review and not a reviewer's approval.
- [x] 4.5 The binary with D7 and D8 on the three nodes as in 4.1 and 4.2, with the two new behaviours checked there too.
  - 2026-12-23 23:44-23:52, binary sha256 fac6e976, the rollback copies of 4.1 kept: `cca server`, then the agents of worker-2,
    worker-1 and ctrl. After the restarts 40 of 40 DNS checks pass; no container changed name except the webserver, replaced
    once after ctrl's agent restart by its startup check (M347).
  - On each node: messages marked as answers get no reply and are dropped by the node itself; with one packet lost a lookup is
    answered after 1.00 s, with two lost a client that asked after the second one is answered after 1.00-1.01 s. The round-1
    agent failed the same three checks, and the round-1 `cca server` the first.
  - The rollout stopped once at worker-2 for an error of the check: it dropped the packets where they leave the node, which
    returns an error to the sender. They are now lost where they arrive.
  - Services by VIP and name as in 4.2; port 8081 of `whoami-multiport` stays the known gap M191.
- [x] 4.6 The binary of 2.6 on the three nodes as in 4.5, with 40 client addresses at once, service lookups and workloads.
  - 2026-12-24 00:41-00:52, binary sha256 1eddfc60, rollback copies of 4.1 kept: `cca server`, then the agents of worker-2, worker-1
    and ctrl, each with the checks of 4.5. 40 of 40 DNS checks pass at the end.
  - Lookups of another client answered while N addresses fill the external limit (one try of 0.5 s each):

    | | 512 (worker-2) | 4096 (worker-2 / worker-1 / ctrl) |
    |---|---|---|
    | New external names, 4 addresses | 25 % | 100 / 100 / 100 % |
    | New external names, 40 addresses | 23 % | 88 / 93 / 85 % |
    | Service names | 100 % | 100 / 100 / 100 % |
    | A cached name | 100 % | 99-100 % |

    The limit contains the load; it does not share it fairly (design.md D2, M349).
  - 16 of 16 instances running. The webserver was replaced after ctrl's agent restart (M347) and answers again; every
    service answers by VIP and name except port 8081 of `whoami-multiport` (M191).
- [x] 4.4 Full Deploy Testbed run: 51556275246 on the release branch (6b339aaf), 2026-12-24, passed. Released as v1.121.1-beta.
