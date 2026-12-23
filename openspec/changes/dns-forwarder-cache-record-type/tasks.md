# Tasks

Milestones M342, M343 and M346. See proposal.md. Requirements: specs/service-discovery/spec.md. Decisions: design.md D1–D6.

Who does what (CLAUDE.md): the `lead-developer` subagent implements groups 1 and 2; the main session does groups 0, 3
and 4; the user pushes and dispatches the Deploy Testbed run. Each ticked task records its evidence.

## 0. Records (main session)

- [x] 0.1 The user approves the proposal, spec and design. Record the date and the user's words here.
  - 2026-12-23: "I approve implementing M342 and M343 now, including deployment to cca-iso." The deployment sequence and
    the no-push condition are in design.md, "Decisions recorded during apply".

## 1. Tests first, recorded failing (lead-developer)

- [x] 1.1 Add the five Go tests named in the spec to `network/dns_forwarder_test.go`, with an upstream that answers by
  record type; the service AAAA test uses the real `DNSServer` as upstream. Verify on the base commit:
  `go test ./network -run 'TestDNSForwarder_' -count=1 -v`. ServiceAAAAAfterAHasNoAnswer,
  CachesEachRecordTypeSeparately, ConcurrentRecordTypes and IgnoresIncompleteQuestion fail for the reason the spec
  gives; CacheIgnoresLetterCase and the existing tests pass (they guard unchanged behaviour). Record the output.
  - 2026-12-23, unfixed code (HEAD 1a2a7f50), command above: exit 1. FAIL ServiceAAAAAfterAHasNoAnswer ("reply question
    type = 1, want 28"), CachesEachRecordTypeSeparately (both orders get the first type's reply), ConcurrentRecordTypes
    (20 AAAA queries got A), IgnoresIncompleteQuestion ("incomplete queries reached the upstream: 4"). PASS
    CacheIgnoresLetterCase, RouteCCALocalToUpstream, RouteNonCCAToSystemUpstream, CacheHit, CacheExpiry.
- [x] 1.2 Add `TestDNSServerIgnoresIncompleteQuestion` (M343). Verify on the base commit, run alone because the panic
  ends the test binary: `go test ./network -run 'TestDNSServerIgnoresIncompleteQuestion$' -count=1 -v` panics with
  `slice bounds out of range` in `handleDNSQuery`. Record the output.
  - 2026-12-23, unfixed code, command above: exit 1, `panic: runtime error: slice bounds out of range [:20] with capacity
    16` in `(*DNSServer).handleDNSQuery` (network/dns.go). The test is in `network/dns_test.go`.
  - 2026-12-23, rework (look-alike names), before the change to the key: `go test ./network -run
    'TestDNSForwarder_LookAlikeNamesDoNotShareReplies|TestDNSServerMatchesNamesInASCIIOnly' -count=1 -v` exit 1. All three
    look-alike cases fail (the second query gets the first one's question back); the server answers the Kelvin-sign name
    with the VIP of `kafka`.

## 2. Fix (lead-developer)

- [x] 2.1 `network/dns_forwarder.go` and `network/dns.go`: D1 and D2, and correct the comments that say "keyed
  by query name". Verify: the 1.1 and 1.2 commands pass, and `go test -race ./network -run 'TestDNSForwarder_|TestDNSServer' -count=1` passes.
  - 2026-12-23: the 1.1 command passes (all 10 tests), the 1.2 command passes, the `-race` command passes (also with
    `-count=20`). `startTestDNSServer` now polls `ListenPort()` instead of sleeping 50 ms.
  - 2026-12-23, rework: the key holds the wire-form name with ASCII letters in labels lowercased; both processes use
    `lowercaseASCII`. The package passes plain and with `-race`, lint 0 issues, gofmt clean. Short suite: only the three
    known `integration` tests fail. Graph updated.
- [x] 2.2 `design/graphs/NETWORK_GRAPH.md` sections 4 and 5: the new helper, the key and the line numbers. Verify: every
  line number in both sections matches the source.
  - 2026-12-23: sections 4 and 5, the DNS constants table and the reverse index updated; each cited line printed with
    `sed -n <line>p` and compared with the source.
- [x] 2.3 `gofmt -l`, `golangci-lint run ./network/...` and `go test ./... -short -count=1` are clean.
  - 2026-12-23 (clean except for three tests that are red on purpose for M336/M341; accepted by the main session, which
    saw the same three fail on the base commit 1a2a7f50): `gofmt -l .` prints nothing and `golangci-lint run ./network/...` reports 0 issues, but
    `go test ./... -short -count=1` fails in `integration` only: StartupWindowHoldsApplicationAttempts,
    DefaultWorkloadsFitNodeCPUAfterPlatformReserve and AirflowWorkerMemoryCoversDeclaredConcurrency (TestE2E...). The
    same three fail on a clean export of HEAD (M336/M341 recorded red).

## 3. Verification (main session)

- [x] 3.1 Rerun 1.1 on the base commit and on the fix, read the code against each requirement, look for missed
  reachable cases, and record the findings.
  - Evidence (main session, 2026-12-23): on the base commit, four of the five 1.1 tests fail and CacheIgnoresLetterCase
    passes; the 1.2 test panics. On the fix, all `TestDNS*` tests pass, `go test -race ./network` ok, `golangci-lint` 0
    issues.
  - Finding V1 (fixed, one rework): the first version keyed the cache by the dotted, Unicode-lowercased name, so two
    look-alike queries (a dot inside a label; the Kelvin sign) put their reply under the normal service name. The
    lead-developer had noted the first case, the main session reproduced both. Fixed as recorded in design.md; the
    reproduction passes on the rework.
  - Noted, no action: a cached reply repeats the first asker's letter case (as before; resolvers compare without case).
- [x] 3.2 Live check on cca-iso: record the old binary's checksum and keep a copy; install the fixed `cca`, restart
  `cca server` on the control node and then the agents, one node at a time, away from the
  nodes' upgrade timers, in the user's order (design.md). Verify: 16/16 instances run; in the worker and scheduler containers, ten lookups each of `metadata-db` and `redis` for A and AAAA together take under 1 s each and
  return the VIP; one DAG run records the new slot time per task (about 133 s before). Then send one
  cut-off query to the control plane's DNS port and one through a node's forwarder: `cca server` keeps the same process
  ID and still answers.
  - Evidence so far (main session, 2026-12-23 13:46-13:58, build of 7e92290f, sha256 eeb57971...; scripts and output in
    `~/ccattler-handoff/m342/`), in the user's order:
    - Rollback copies of the old binary (sha256 333f30da...), units and `/etc/ccattler` in `/root/m342-rollback` on each
      node. The product Go code differs from the old build only in `network/dns.go` and `network/dns_forwarder.go`.
    - Server first: active, `/healthz` 200, all DNS probes pass, 27 cut-off queries ignored, containers untouched.
    - Agents one at a time (worker-2, worker-1, ctrl): alive for more than the 30 s lease, same instances, DNS probes
      pass, cut-off queries through each forwarder ignored. `cca server` kept its process ID throughout.
    - Lookups for IPv4 and IPv6 together, 10 each, slowest one, before and after: `metadata-db` 15.07 s and 0.007 s;
      `redis` 5.07 s and 0.065 s, in the scheduler and both workers. AAAA and TXT replies failed on all three forwarders
      before and pass after.
    - A cut-off query sent from inside a container is ignored, and the next complete one is answered.
    - 16/16 running; whoami, whoami-multiport (80), tls-auto, tls-manual, tls-sticky and the webserver answer 200 through
      their VIPs from all three nodes, and by name from two containers. Port 8081 of whoami-multiport refuses
      connections: nothing listens on it (known gap, M191).
  - Two observations, both on the old build too (2026-12-21), not caused by this change:
    - An agent restart restarts every container on its node; website/operations/upgrading.md says workloads keep running.
    - The Airflow webserver was then replaced after five failed liveness probes: the stored startup-probe result stays
      `succeeded` when the container is restarted (agent/probes.go, `executeStartupProbe`), so it got no startup time.
  - Airflow task time in M341's repeated 15-minute load (13:59-14:22, same settings as 2026-12-22): median 40.8 s before,
    2.7 s after; 5 passes of the DAG set instead of 2.

## 4. Reviews and closing

- [ ] 4.1 `code-reviewer` and `security-audit` on the diff (network-facing), at most two rounds, stopping after each
  for the user. Findings recorded as fixed or rejected with a reason.
  - Round 1 (2026-12-23, on 7e92290f). `code-reviewer`: approve, no Critical/High/Medium. Codex was not run on purpose:
    the diff shows an unpublished crash and must not leave this machine. `security-audit`: no finding introduced by the
    diff, both requirements hold (about 4 million packets, no panic on any query). It reported three problems that
    existed before, all in `network/dns_forwarder.go`; the main session reproduced each in a local test:
    - S1 (Medium): an upstream reply shorter than 2 bytes panics the agent (`patchedResponse[0:2]`).
    - S2 (reported High): an upstream reply is relayed and cached for up to 30 s without checking its transaction ID or
      question. Containers have CAP_NET_RAW and rp_filter is off or loose on cca-iso, so a forged reply is conceivable;
      forging one on a cluster was not tried.
    - S3 (Medium): a reply is cut at 512 bytes without the TC flag, and a reply to an EDNS query is cached for clients
      without EDNS, so a name with a large reply can fail on the node for up to 30 s.
    Decided 2026-12-23 (user: "Go"): fixed in this change as M346, group 5.
- [x] 4.2 Patterns review against design/Anti-pattern.md and its references, including data structures and algorithms.
  - 2026-12-23, `code-reviewer` on 7e92290f: approve. Checked against design/Anti-pattern.md, GoF patterns, and the data
    structures and algorithms checklist (struct map key O(1), linear parsing, bounded eviction). The linked reference
    sites were not opened.
- [ ] 4.3 Full Deploy Testbed run (`full run` in its job summary); it may be shared with M336 and M341. Record the run
  ID.

## 5. M346: upstream replies (design.md D4-D6; closed together with group 4)

- [x] 5.1 (lead-developer) Tests first: the six new `TestDNSForwarder_*` tests named in the spec, over real UDP sockets.
  Verify on 7e92290f's `network/dns_forwarder.go`: each fails for the reason the spec gives (the short-reply case
  panics, so run it alone). Record the output.
  - 2026-12-23, `network/dns_forwarder.go` as in 7e92290f (`git diff --stat 7e92290f -- network` empty before the tests):
    `go test ./network -run 'TestDNSForwarder_(QueryOptions|IgnoresReplies|UsesItsOwn|RelaysLarge|DoesNotCache)' -count=1 -v`
    exit 1, all five fail: replies cut at 512 bytes, one upstream query where two are wanted, the other-ID reply relayed,
    one upstream ID in 20 queries. `-run 'TestDNSForwarder_SurvivesOnlyWrongReplies$'` alone: exit 1,
    `panic: runtime error: slice bounds out of range [:2] with capacity 1` in `handleForwardedQuery`.
- [x] 5.2 (lead-developer) Fix `network/dns_forwarder.go` (D4-D6). All `TestDNS*` tests pass, also with `-race` and with
  `-count=20`; `gofmt -l .` and `golangci-lint run ./network/...` are clean; `go test ./... -short -count=1` fails only
  in the three `integration` tests that are red on purpose. Update NETWORK_GRAPH.md section 5, the constants table and
  the line numbers.
  - 2026-12-23: `go test ./network -run TestDNS -count=1` ok, with `-race` ok, with `-count=20` ok; `gofmt -l .` empty;
    `golangci-lint run ./network/...` 0 issues; `go test ./... -short -count=1` fails only in the three red-on-purpose
    `integration` tests (StartupWindow..., DefaultWorkloadsFit..., AirflowWorkerMemory...). NETWORK_GRAPH.md section 5,
    constants table and reverse index updated. No existing mock upstream or assertion was changed.
  - 2026-12-23, rework V2 (a waiting query holds no reply buffer). `TestDNSForwarder_WaitingQueriesHoldNoReplyBuffer`
    against the first version's read loop (`go test -overlay`): fails, 132091 bytes per waiting query, limit 16383; on
    the rework about 1-9 KB (the buffer had been on the stack, so the test counts stacks too). `TestDNS*` ok plain,
    `-race` and `-count=20`; the package ok three times with `-race`; `gofmt -l .` empty; lint 0 issues;
    `GOOS=darwin go build ./cmd/cca` ok; short suite fails only in `integration` (StartupWindow..., DefaultWorkloads...;
    AirflowWorkerMemory... passes since 88a21e13).
- [x] 5.3 (main session) Verify as in 3.1, with the three reproductions of review round 1.
  - Main session, 2026-12-23, first version: all six 5.1 tests fail on the old code and pass on the new; `-race` and
    `-count=20` ok; lint clean; S1 and S2 no longer reproduce. The round 1 reproduction of S3 could not tell a shared
    reply from a cut one (its mock padded both); `TestDNSForwarder_QueryOptionsDoNotShareReplies` does, and fails on the
    old code.
  - Finding V2 (one rework): memory under a flood of queries to a silent upstream, 394 MB against 47 MB before
    (`TestFloodMemory`, scratchpad, 8 s). Fixed as recorded in design.md.
  - V2 fixed, checked by the main session: the same flood now ends at 41 MB. `-race`, the forwarder tests 10 times, lint,
    `gofmt` and `GOOS=darwin go build` ok; the short suite fails only in two M336 tests that are red on purpose
    (`TestE2EWorkloadStartupWindow...`, `TestE2EDefaultWorkloadsFit...`). Not changed: the number of waiting queries is
    unlimited, as before; a client that puts a random option in every query (`dig` by default) is never answered from the
    cache.
- [x] 5.4 (main session) Agents on cca-iso, one node at a time, rollback copy first; the 3.2 checks repeated, plus an
  external name and a reply over 512 bytes from inside a container. The server binary changes only with the agents' and
  its restart is not needed for M346.
  - 2026-12-23 17:53-17:56, build of e487ebed (sha256 df87ce24...), rollback copies in `/root/m346-rollback`, output in
    `~/ccattler-handoff/m346/`. Order: worker-2, worker-1, ctrl; each alive with 16/16 ready before the next. `cca server`
    was not restarted and kept its process ID. All DNS probes pass on the three forwarders; service lookups take at most
    0.009 s in the scheduler and both workers.
  - `google.com` TXT from inside the three containers: before, 512 bytes without a cut mark for every client; after, 1029
    bytes with EDNS, and without EDNS the upstream's own cut reply with its mark (TC), as the upstream sent it.
  - Not caused by this change: the webserver was replaced after five failed liveness probes (M347), and the scheduler
    then moved one `whoami` instance to make room. Each agent's one ERROR line is the old process stopping.
  - Noted: the forwarder listens on UDP only. A client without EDNS that gets a cut reply cannot ask again over TCP. It
    was so before this change; no milestone filed.
- [x] 5.5 (main session) Review round 2 (the last one): `code-reviewer` with patterns, and `security-audit`.
  - 2026-12-23, on e487ebed, the last round. `code-reviewer`: correctness and patterns (Anti-pattern.md, GoF, data
    structures and algorithms) approved, no finding; 72,000 lookups with wrong packets mixed in, none wrong or lost.
    Codex not run (unreleased security fix). `security-audit`: approved, the three M346 problems are closed (480,000 bad
    packets, 6 million parser cases) and the diff adds no finding.
  - `security-audit` also reported two problems older than this change, reproduced by the main session. Not fixed here;
    waiting for the user's decision. Their details are kept outside the repository until they are fixed.
