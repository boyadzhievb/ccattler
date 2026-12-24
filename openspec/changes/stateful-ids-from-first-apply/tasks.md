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
- [ ] 1.1 Flow 44 in design/runtime-invariant-flows.md.
- [ ] 1.2 The spec's tests, recorded failing on the base commit. `TestReapplyKeepsExistingStatefulInstance` should pass there already.
- [ ] 1.3 If 0.3 proved it: M293's failure as a deterministic regression test, failing on the base commit.

## 2. Implementation
- [ ] 2.1 D1 in `WriteCompiledFacts` and D3 in the intent resolver, after checking every reader of the declaration fact and every
  controller path that creates or re-creates an instance.
- [ ] 2.2 If 0.3 proved it: the M293 test stores the count last. Its waits stay as they are.
- [ ] 2.3 Graphs and etcd-schema.md; the remedy for an existing random ID in the operations documentation. gofmt, lint, full tests.

## 3. Verification and reviews (main session)
- [ ] 3.1 Code read against each requirement, tests rerun, a broken version of D1 fails its tests.
- [ ] 3.2 cca-iso: 20 first applies of a small stateful service, each with an ordinal ID; the random IDs of running services unchanged.
- [ ] 3.3 `code-reviewer`: correctness, then patterns. At most 2 rounds, stopping for the user after each.

## 4. Closing
- [ ] 4.1 Push CI (user pushes).
- [ ] 4.2 The full Deploy Testbed run shared with M339, M336, M335, M341 and M317 (user starts it).
