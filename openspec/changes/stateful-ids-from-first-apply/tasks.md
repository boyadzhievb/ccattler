# Tasks

Milestone M313. Requirements: specs/service-scaling/spec.md. Decisions: design.md. The `lead-developer` does groups 1 and 2, the main
session groups 0, 3 and 4.

## 0. Records (main session)
- [x] 0.1 The user's approval recorded in design.md (2026-12-24).
- [x] 0.2 Before any code: the option G trial finished, and the deploy cluster restored and verified.
  Result (2026-12-24): 3 nodes alive, 16/16 instances ready, webserver 200, the three volumes on the same instances as before.
- [x] 0.3 Before any code: M293 investigated. A controller cycle forced between the count and the flag in
  `TestStatefulServiceThreeInstancesOrderedStartup` gives its known failure ("postgres-0 created" times out), or it does not. If not, M293
  stays open and is not touched.
  Result (2026-12-24, copy of 8cdfc6a6): **the same defect.** With 200 ms between the count and the flag, the test fails 2 of 2 with
  "timed out waiting for: postgres-0 created", after three pending instances with random IDs were created. With the flag stored first and the
  same delay it passes 20 of 20. The logs of CI runs 49366563811 and 46867919549 could not be retrieved, so their random IDs are not confirmed.

## 1. Tests first
- [x] 1.1 Flow 44 in design/runtime-invariant-flows.md.
  Result: added, with the apply order, the per-node group and the restart remedy.
- [x] 1.2 The spec's tests, recorded failing on the base commit. `TestReapplyKeepsExistingStatefulInstance` should pass there already.
  Result (c77a1099 + the test files): 5 spec tests FAIL, `TestReapplyKeeps...` and `TestStatefulUpdate...` PASS (guards). Output:
  `FirstApply` "created for redis: [4c832bb276], want [redis-0]"; `ReapplyAfterDeletion` "[3e9588b57d], want [redis-0]";
  `CountNeverVisible` "count is visible without the stateful flag", "svc29 has a count without its placement mode";
  `FailedApply` "[f701a99de5], want []"; `ApplyStoresServiceStartFactsLast` "web: 1 of 4 activation facts visible".
- [x] 1.3 If 0.3 proved it: M293's failure as a deterministic regression test, failing on the base commit.
  Result: `TestStatefulThreeInstancesFirstApplyStartsWithOrdinalZero`; base: "created for redis: [three random IDs], want [redis-0]".

## 2. Implementation
- [x] 2.1 D1 in `WriteCompiledFacts` and D3 in the intent resolver, after checking every reader of the declaration fact and every
  controller path that creates or re-creates an instance.
  Result: no reader needs the declaration earlier. Creators: instance, failure (ignores the kind, not changed), job (no services).
- [x] 2.2 If 0.3 proved it: the M293 test stores the count last. Its waits stay as they are.
  Result: only the Put order changed; `-count=20` passes.
- [x] 2.3 Graphs and etcd-schema.md; the remedy for an existing random ID in the operations documentation. gofmt, lint, full tests.
  Result: gofmt, lint (also etcd tag) clean; `go test ./...`, `-race`, etcd tier: only M336's two, plus one Airflow selftest timing
  failure in one `-race` run (59 s vs 60 s; passed in the etcd-tier run, no code change). website/operations/troubleshooting.md.

## 3. Verification and reviews (main session)
- [x] 3.1 Code read against each requirement, tests rerun, a broken version of D1 fails its tests.
  Result (main session, 2026-12-24): the whole diff read. `-race` on lang, controllers, api and tenant passes, as do the related integration
  tests; lint 0 issues; the new tests pass 20 of 20. D1 broken (single writes): 6 tests fail. D3 broken (no group): its case fails.
  - Finding A, **outside this change, decision open:** the failure controller replaces a stateful instance with a random-ID one
    (controllers/failure.go, `stopAndReplace`), after a crash and after a node loss. Reproduced for both (node loss 3 of 3). It predates M313.
  - Test bug, not from this change: the DAG-load selftest expects `3@60` and once got `3@59` in a race run (M341's script).
  - design.md D1 writes `desired/.../placement_mode`; the stored key is `desired/service/{svc}/placement/mode`, as the code has it.
- [x] 3.2 cca-iso: 20 first applies of a small stateful service, each with an ordinal ID; the random IDs of running services unchanged.
  Result (2026-12-24, build of 95012057; scripts and output in `~/ccattler-handoff/m313/`):
  - First applies: old server (7949f084) 0 of 10 ordinal, new server 20 of 20.
  - Server upgraded: every container kept its process. Two instances with random IDs, made on the old server, kept ID, address and restart
    count through the upgrade and a re-apply. `cca restart` then gave each its ordinal ID. All 16 other instances ready, no server error.
  - Finding B, **outside this change, decision open:** a stateful instance with a random ID is never scaled down, because
    `stopHighestOrdinalInstances` only sees ordinals (10 of 10 kept running at desired 0). `cca restart` removes it. It predates M313.
- [x] 3.3 `code-reviewer`: correctness, then patterns. At most 2 rounds, stopping for the user after each.
  Result (round 1, 2026-12-24, 95012057): approved, no findings in either pass; Codex approves too. The new tests fail on the base (6; 3 guards
  pass) and pass with `-race -count=5`; a temporary test on a real etcd confirms one revision per service.
  Noted, accepted: a transaction writes unchanged values too (fact-store-contract), so an unchanged re-apply now writes 4 to 6 facts per service
  and wakes their watchers. design.md's "The set of facts stays the same" holds, the number of writes on a re-apply does not. A `cca scale`
  during a re-apply answers 409, as its spec says.

## 4. Closing
- [ ] 4.1 Push CI (user pushes).
- [ ] 4.2 The full Deploy Testbed run shared with M339, M336, M335, M341 and M317 (user starts it).
  - Preparation of a cluster carrying state from the older release (user approval, 2026-12-24/25), **not first-apply evidence**; that stays 3.2's
    20 of 20 on cca-iso. The deploy cluster ran v1.121.1-beta, whose `airflow.cca` had no `stateful`, so both databases had random IDs, which an
    apply keeps. Done with that release: the committed `airflow.cca` applied (8 facts added, 4 changed, 0 deleted), then each restarted alone.
    - Redis: `87f8c99db7` -> `redis-0`, same volume and directory, all 4 keys, a marker written before included.
    - Database: `5ad1be7e01` -> `metadata-db-0`, same volume, directory and system identifier. 45 of 50 tables identical; the other 5 lost no
      row and differ in what Airflow updates itself (heartbeat, parse times, 4 new log rows). Primary-key index reads match.
    - Dependent services needed 2 min 15 s (one worker) and 2 min 39 s (scheduler, all checks) to recover: M357.
    - **Open finding:** both restarts started the new container before the old one had stopped, on the same exclusive volume
      (M358). The documented remedy says the old one stops first. PostgreSQL also ran its crash recovery: a default stop is a SIGKILL.
    - **Closing run on hold (2026-12-25):** its node-failure test gives Redis a random ID again (M356), so its volume check would fail and
      take M358's unsafe path.
