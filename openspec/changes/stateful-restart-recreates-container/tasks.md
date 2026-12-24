# Tasks

Milestone M339. Requirements: specs/instance-restart/spec.md. Decisions: design.md D1-D4. The `lead-developer` does groups 1
and 2, the main session groups 0, 3 and 4.

## 0. Records (main session)

- [x] 0.1 The user's approval recorded in design.md (2026-12-24).

## 1. Tests first

- [x] 1.1 The flow "A re-created instance ID gets a new container" in design/runtime-invariant-flows.md.
  Result: Flow 43 added.
- [x] 1.2 The Go tests named in the spec, recorded failing on the base commit. Expected to pass there already:
  `TestAgentKeepsContainerWithoutIncarnation`, `TestInPlaceRestartKeepsIncarnation` and
  `TestIncarnationSurvivesAgentAndControllerRestart`; verify those with a broken version instead.
  Result: final tests run on a HEAD copy: the spec tests fail (53 of 53 delayed-write cases, both integration tests, 4 of 5 counter cases; `new ID` passes); the three expected ones pass there and each fails on its broken version.

## 2. Implementation

- [x] 2.1 D1: the counter in the instance controller, and both keys. Verify: controller tests.
  Result: `buildNextIncarnationChange`, two keys; `TestReCreationIsCountedOnce` green; `TestStatefulStoppedOrdinalsNotCounted` now expects the added change (4 to 5).
- [x] 2.2 D2 and D3: the agent records the number and replaces the container. Verify: the replacement tests, and the M241
  tests for another image unchanged.
  Result: `replaceOutdatedContainer`; replacement tests and the unchanged M241 tests green, `-race -count=10`.
- [x] 2.3 D4: the guard on every agent write. Verify: the publish tests, and M267's test that every agent write is guarded.
  Result: `placementGuard` and the other agent writes compare the incarnation; audit checks it on every committed write; M267 guard test green.
 Rework: telemetry read the incarnation after its sample; it now reads before `Stats` (new case in `TestAgentDoesNotPublishEarlierIncarnation`, red before the fix).
- [x] 2.4 Limits: the largest change group and agent transaction with one more entry each; store reads per cycle before and
  after.
  Result: largest creation group 16 of 58; agent transaction at most 100 changes + 3 compares (limit 128); steady cycle, one instance: 18 to 19 Gets.
- [x] 2.5 etcd-schema.md, INSTANCE_LIFECYCLE_GRAPH.md, CALL_GRAPH.md. gofmt, `golangci-lint run ./...`, `go test ./...`.
  Result: docs updated; gofmt, golangci-lint (0 issues), darwin build; `go test ./...` fails only the two known M336 tests.

## 3. Verification and reviews (main session)

- [x] 3.1 Code read against each requirement, tests rerun, broken versions fail their tests.
  Result (main session, 2026-12-24): the whole diff read against every requirement. Agent, controllers, types, api and
  integration packages with `-race` and etcd: only the two known M336 tests fail; golangci-lint 0 issues.
  - Finding 1, **fixed** by the lead-developer: telemetry sampled the container before it read the incarnation, so a slow sample
    of the old container landed on the new one (proved with a probe test, now a case of
    `TestAgentDoesNotPublishEarlierIncarnation`). The read now comes first; no other caller observes before it reads.
  - Checked, no finding: the controller's number wins over the agent's copy when merged; the failure controller always creates
    new IDs, so `createNextStatefulInstance` is the only re-creation of an ID.
  - Three broken versions fail their tests: no incarnation in `placementGuard` (51 failures), no compare while the key does not
    exist (29), a number for new IDs too (5).
- [x] 3.2 cca-iso: `cca server`, then the agents one at a time. Restart Redis with both commands and check the five acceptance
  points of M339 in milestones.md. Restart the Airflow database once, with Airflow healthy afterwards.
  Result (2026-12-24, build of ae8f8165; scripts and output in `~/ccattler-handoff/m339/`):
  - Old program: after `cca restart redis-0` and `cca rollout restart redis`, Redis is still the same process (PID 365949).
  - Upgrade, server then agents: the server restart changed no container; no agent replaced one for its incarnation.
  - New program: each command gave a new process (372911, 375635, 376587) with the same instance ID, node and volume; the marker
    file was kept; ready at most 25 s after the command.
  - `cca restart metadata-db-0`: new process, same node and volume, the 532 earlier DAG runs still there. Afterwards the webserver
    answers through its service address and DAG run `m339-1798110292` succeeded with tasks on both workers.
  - Not M339: both databases first had random IDs (M313) and were restarted once to get `-0`; the webserver is replaced after an
    agent restart, as after the three before it on the old program; whoami-multiport port 8081 does not answer, as on 2026-12-23.
- [x] 3.3 `code-reviewer` (correctness, then patterns with data structures and algorithms): at most two rounds, stopping after
  each for the user.
  Round 1 (2026-12-24, `code-reviewer` twice, on ae8f8165; Codex ran once, its finding discarded): request changes. Both found
  the same MEDIUM, reproduced by the main session; **open, waits for the user**:
  - The number the agent keeps in memory is not lowered when the recorded one falls back (etcd restored from an older snapshot,
    or the ID garbage-collected and re-created within one agent cycle). The next restart then keeps the old container, and its
    probes and telemetry stay off, so a service with a readiness probe stays out of its endpoints.
  - Two test gaps, not findings: no test fails without the fence in `deleteUnlessPlacedElsewhere`, or without the reset of the
    probe trackers.
  Round 1 rework: a recorded number lower than the started one is adopted in `isContainerOfEarlierIncarnation`; the running
  publish keeps the observed copy equal to it. New tests in `agent/incarnation_replacement_test.go` seen failing on HEAD or
  on a mutant; both test gaps covered; `-race` M339 `-count=10`, `./agent`, `./controllers` green; golangci-lint 0 issues.
  Main session on the rework (7949f084): code read; agent (with etcd), controllers, types and integration packages with `-race`
  fail only the two M336 tests; both reviewers' reproductions recover. cca-iso repeated with this build: 3.2's restarts of Redis
  (both commands) and the database each give a new process with the same ID, node and data; no agent replaced a container for
  its incarnation during the rollout.
  Round 2 (2026-12-24, `code-reviewer`, correctness and patterns, on 7949f084; Codex once): **approve, no findings**.

## 4. Closing

- [ ] 4.1 Push CI: no failure besides the two M336 tests, unless M336 is done by then. The user pushes.
- [ ] 4.2 One full Deploy Testbed run, started by the user. If it fails only on M336's webserver startup, stop and ask the user.
