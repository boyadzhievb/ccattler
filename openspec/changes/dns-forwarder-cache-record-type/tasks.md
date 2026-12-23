# Tasks

Milestones M342 and M343. See proposal.md. Requirements: specs/service-discovery/spec.md. Decisions: design.md D1–D3.

Who does what (CLAUDE.md): the `lead-developer` subagent implements groups 1 and 2; the main session does groups 0, 3
and 4; the user pushes and dispatches the Deploy Testbed run. Each ticked task records its evidence.

## 0. Records (main session)

- [x] 0.1 The user approves the proposal, spec and design. Record the date and the user's words here.
  - 2026-12-23: "I approve implementing M342 and M343 now, including deployment to cca-iso." The deployment sequence and
    the no-push condition are in design.md, "Decisions recorded during apply".

## 1. Tests first, recorded failing (lead-developer)

- [ ] 1.1 Add the five Go tests named in the spec to `network/dns_forwarder_test.go`, with an upstream that answers by
  record type; the service AAAA test uses the real `DNSServer` as upstream. Verify on the base commit:
  `go test ./network -run 'TestDNSForwarder_' -count=1 -v`. ServiceAAAAAfterAHasNoAnswer,
  CachesEachRecordTypeSeparately, ConcurrentRecordTypes and IgnoresIncompleteQuestion fail for the reason the spec
  gives; CacheIgnoresLetterCase and the existing tests pass (they guard unchanged behaviour). Record the output.
- [ ] 1.2 Add `TestDNSServerIgnoresIncompleteQuestion` (M343). Verify on the base commit, run alone because the panic
  ends the test binary: `go test ./network -run 'TestDNSServerIgnoresIncompleteQuestion$' -count=1 -v` panics with
  `slice bounds out of range` in `handleDNSQuery`. Record the output.

## 2. Fix (lead-developer)

- [ ] 2.1 `network/dns_forwarder.go` and `network/dns.go`: D1 and D2, and correct the comments that say "keyed
  by query name". Verify: the 1.1 and 1.2 commands pass, and `go test -race ./network -run 'TestDNSForwarder_|TestDNSServer' -count=1` passes.
- [ ] 2.2 `design/graphs/NETWORK_GRAPH.md` sections 4 and 5: the new helper, the key and the line numbers. Verify: every
  line number in both sections matches the source.
- [ ] 2.3 `gofmt -l`, `golangci-lint run ./network/...` and `go test ./... -short -count=1` are clean.

## 3. Verification (main session)

- [ ] 3.1 Rerun 1.1 on the base commit and on the fix, read the code against each requirement, look for missed
  reachable cases, and record the findings.
- [ ] 3.2 Live check on cca-iso: record the old binary's checksum and keep a copy; install the fixed `cca`, restart
  `cca server` on the control node and then the agents, one node at a time, away from the
  nodes' upgrade timers, in the user's order (design.md). Verify: 16/16 instances run; in the worker and scheduler containers, ten lookups each of `metadata-db` and `redis` for A and AAAA together take under 1 s each and
  return the VIP; one DAG run records the new slot time per task (about 133 s before). Then send one
  cut-off query to the control plane's DNS port and one through a node's forwarder: `cca server` keeps the same process
  ID and still answers.

## 4. Reviews and closing

- [ ] 4.1 `code-reviewer` and `security-audit` on the diff (network-facing), at most two rounds, stopping after each
  for the user. Findings recorded as fixed or rejected with a reason.
- [ ] 4.2 Patterns review against design/Anti-pattern.md and its references, including data structures and algorithms.
- [ ] 4.3 Full Deploy Testbed run (`full run` in its job summary); it may be shared with M336 and M341. Record the run
  ID.
