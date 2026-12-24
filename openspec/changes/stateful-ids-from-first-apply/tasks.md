# Tasks

Milestone M313. Requirements: specs/service-scaling/spec.md. Decisions: design.md. The `lead-developer` does groups 1 and 2, the main
session groups 0, 3 and 4.

## 0. Records (main session)
- [ ] 0.1 The user's approval recorded in design.md.

## 1. Tests first
- [ ] 1.1 Flow 44 in design/runtime-invariant-flows.md.
- [ ] 1.2 The spec's tests, recorded failing on the base commit. `TestReapplyKeepsExistingStatefulInstance` should pass there already.
- [ ] 1.3 M293: a controller cycle forced between the count and the flag in `TestStatefulServiceThreeInstancesOrderedStartup` gives its known
  failure ("postgres-0 created" times out). If it does not, M293 stays open and is not touched.

## 2. Implementation
- [ ] 2.1 D1 in `WriteCompiledFacts`, after checking every reader of the declaration fact.
- [ ] 2.2 If 1.3 proved it: the M293 test stores the count last. Its waits stay as they are.
- [ ] 2.3 Graphs and etcd-schema.md; the remedy for an existing random ID in the operations documentation. gofmt, lint, full tests.

## 3. Verification and reviews (main session)
- [ ] 3.1 Code read against each requirement, tests rerun, a broken version of D1 fails its tests.
- [ ] 3.2 cca-iso: 20 first applies of a small stateful service, each with an ordinal ID; the random IDs of running services unchanged.
- [ ] 3.3 `code-reviewer`: correctness, then patterns. At most 2 rounds, stopping for the user after each.

## 4. Closing
- [ ] 4.1 Push CI (user pushes).
- [ ] 4.2 The full Deploy Testbed run shared with M339, M336, M335, M341 and M317 (user starts it).
