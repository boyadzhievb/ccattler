# Tasks

Milestone M339. Requirements: specs/instance-restart/spec.md. Decisions: design.md D1-D4. The `lead-developer` does groups 1
and 2, the main session groups 0, 3 and 4.

## 0. Records (main session)

- [x] 0.1 The user's approval recorded in design.md (2026-12-24).

## 1. Tests first

- [ ] 1.1 The flow "A re-created instance ID gets a new container" in design/runtime-invariant-flows.md.
- [ ] 1.2 The Go tests named in the spec, recorded failing on the base commit. Expected to pass there already:
  `TestAgentKeepsContainerWithoutIncarnation`, `TestInPlaceRestartKeepsIncarnation` and
  `TestIncarnationSurvivesAgentAndControllerRestart`; verify those with a broken version instead.

## 2. Implementation

- [ ] 2.1 D1: the counter in the instance controller, and both keys. Verify: controller tests.
- [ ] 2.2 D2 and D3: the agent records the number and replaces the container. Verify: the replacement tests, and the M241
  tests for another image unchanged.
- [ ] 2.3 D4: the guard on every agent write. Verify: the publish tests, and M267's test that every agent write is guarded.
- [ ] 2.4 Limits: the largest change group and agent transaction with one more entry each; store reads per cycle before and
  after.
- [ ] 2.5 etcd-schema.md, INSTANCE_LIFECYCLE_GRAPH.md, CALL_GRAPH.md. gofmt, `golangci-lint run ./...`, `go test ./...`.

## 3. Verification and reviews (main session)

- [ ] 3.1 Code read against each requirement, tests rerun, broken versions fail their tests.
- [ ] 3.2 cca-iso: `cca server`, then the agents one at a time. Restart Redis with both commands and check the five acceptance
  points of M339 in milestones.md. Restart the Airflow database once, with Airflow healthy afterwards.
- [ ] 3.3 `code-reviewer` (correctness, then patterns with data structures and algorithms): at most two rounds, stopping after
  each for the user.

## 4. Closing

- [ ] 4.1 Push CI: no failure besides the two M336 tests, unless M336 is done by then. The user pushes.
- [ ] 4.2 One full Deploy Testbed run, started by the user. If it fails only on M336's webserver startup, stop and ask the user.
