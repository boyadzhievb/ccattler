# Tasks

Milestones M342 and M343. See proposal.md. Requirements: specs/service-discovery/spec.md. Decisions: design.md D1–D3.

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
    Out of this change's approved scope: waiting for the user's decision. No code changed.
- [x] 4.2 Patterns review against design/Anti-pattern.md and its references, including data structures and algorithms.
  - 2026-12-23, `code-reviewer` on 7e92290f: approve. Checked against design/Anti-pattern.md, GoF patterns, and the data
    structures and algorithms checklist (struct map key O(1), linear parsing, bounded eviction). The linked reference
    sites were not opened.
- [ ] 4.3 Full Deploy Testbed run (`full run` in its job summary); it may be shared with M336 and M341. Record the run
  ID.
