# Tasks

Milestone M329. See proposal.md.
- **Requirements:** specs/demo-commands/spec.md.
- **Decisions:** design.md D1–D5; D1 is the user's decision of 2026-12-19.
- **Base commit:** the commit that adds this change (0ee1e996 plus the M330 filing and this proposal).
- **Evidence:** each ticked task records its evidence under its checkbox: command and result, commit, or run ID.

Who does what (CLAUDE.md):
- **The `lead-developer` subagent** (Sonnet, effort medium) implements groups 1–3 with `openspec-apply-change`.
- **The main session:** writes the records (group 0), verifies after each hand-back (group 4), runs the closing
  checks (group 5), and handles the reviews and the release.
- **The user** pushes and dispatches the Deploy Testbed run.

Rules for every test:
- **Inside the wait:** every assertion on a fact that changes over time is inside the `waitFor` (or the scenario's
  own deadline) that checks that same fact (CLAUDE.md anti-pattern rules).
- **The grace period stays on:** no test sets the scheduler's grace period to zero (design.md D2).
- **No rerun until green:** a test that fails and passes without a code change is recorded as a test bug.

## 0. Records (main session, before apply)

- [x] 0.1 milestones.md, Phase 329: link `openspec/changes/storage-demo-failover/`, the status (proposal in review,
  not approved for implementation) and the order (after M330, user decision 2026-12-19). Verify:
  `grep -n "storage-demo-failover" milestones.md` finds the link, and
  `grep "^| M329 " milestones.md | awk -F'|' '{print NF}'` prints `5`; `openspec validate storage-demo-failover
  --strict` passes.
  - Evidence (main session, 2026-12-19): the link is at milestones.md:329 with status and order; the reproduction
    and the user's decisions are recorded above it in Phase 329; Phase 330 and the M330 table row are filed. The
    awk check prints `5` for M329 and M330. `openspec validate storage-demo-failover --strict` → "Change
    'storage-demo-failover' is valid".
  - User decision 2026-12-19: "commit both proposals locally. This approves recording the designs, not starting
    implementation or pushing to origin." M330 committed first (6ffbfba4), this change second. Conditions kept: M330's
    30 s resync on a real `cca server` stays to be verified; 0.2 stays open; M330 stays ahead of M329;
    `demo-distributed` and the other demos stay out of scope; the binary test with the shipped timings (1.3, 2.5)
    stays.
  - Condition "M330's 30 s resync on a real `cca server`", answered 2026-12-20 (wording from the user's decision of
    that day): Deploy Testbed Cluster 50521513059 (full run on 301dd7da, M330's closing run) verifies M330's
    placement grace deadline on a real server. It does not prove a 30 s periodic resync: M330's deadline ends the
    grace period by itself, so placement no longer waits for the resync. `cca-server` journal on cca-deploy-ctrl:
    "initial placement grace period started duration=10s" at 18:10:03.095654, "grace period expired, proceeding
    with placement" at 18:10:13.097191, so the expiry comes at start + 10.0015 s (tolerance 1 s); 0 `auto-node`
    lines. Source: openspec/changes/archive/2026-12-19-placement-grace-deadline/tasks.md 6.4.
- [x] 0.2 The user approves the change for implementation. Record the date and the user's words. Apply starts only
  after this.
  - Recheck on master with M330 (main session, 2026-12-20, e91c6ffb): `cca demo-storage` still prints "Could not
    determine which node runs postgres. Exiting." about 2 s after the apply, with postgres `pending` and `pgdata`
    `available`, and exits 0. So the defect remains and the scope still applies.
  - User decision 2026-12-20: "Approve all three decisions: M329 can proceed to implementation, D1 stays, and run
    50521513059 should be recorded as evidence." On D1: "This is a product-quality and demonstration-clarity
    decision, not a workaround for M330." Also: "Do not weaken the tests to accommodate the old behavior." and "No
    push or release approval is implied."

## 1. Tests first, recorded failing (lead-developer)

- [x] 1.1 Scaffolding without behaviour change, so the group 1 tests compile on the base: move the body of
  `executeStorageDemoCommand` and `simulateStorageNodeFailureAndWatchRecovery` into
  `runStorageDemoScenario(ctx, storageDemoTimings, io.Writer) (storageDemoOutcome, error)` and
  `runStorageDemoCommand(ctx, storageDemoTimings, io.Writer) int` (design.md D2, D4), with
  `defaultStorageDemoTimings()`. Keep, for now, the simulated cluster autoscaler, the 2 s settle, the single
  `findNodeRunningService` look and its "Could not determine …" line, which still returns no error and exit 0.
  Apply non-zero timing overrides only through the existing setters. Verify: `cca demo-storage` prints the same
  output as on the base (diff of two runs, apart from IDs and timestamps), and `go build ./cmd/cca/` passes.
  - Done: new file cmd/cca/command_demo_storage.go holds the demo (moved out of command_run.go);
    `executeStorageDemoCommand() int` creates the store and signal context, `main.go` exits with its code.
    The test knobs (store, status API address, node CPU) are fields of `storageDemoTimings`. `storageDemoKillDelay`
    (5 s) is already used for the kill delay: same value as `DefaultEtcdDialTimeout`, so the output is unchanged.
  - Evidence: base binary vs 1.1 binary, `timeout -s INT 12 cca demo-storage`, lines sorted with the time prefix
    and the 10-hex IDs removed: identical except a shutdown line "controller runner exited with error ... context
    canceled" that also appears in the base in 1 of 6 runs (scratchpad m329/base-run1.txt, new-run1.txt).
    `go build ./cmd/cca/`, gofmt and golangci-lint (0 issues) pass.
- [x] 1.2 In-package tests in `cmd/cca/command_run_storage_demo_test.go`, one per spec scenario, with shortened
  timings (grace about 1 s, lease about 2 s, heartbeat about 200 ms, resync about 1 s, poll 100 ms):
  `TestStorageDemoCompletesVolumeFailover`, `TestStorageDemoRegistersOnlyItsOwnNodes`,
  `TestStorageDemoFailsWhenPostgresNeverRuns`, `TestStorageDemoFailsWhenFailoverDoesNotComplete`,
  `TestStorageDemoInterruptedBeforeFailoverReportsNeither`. Record each on the 1.1 commit: fails on an assertion
  (no build error) and the first failing assertion, or passes and why (the interrupt test may pass on the base;
  then it is a guard, recorded as such). Verify: `go test ./cmd/cca/ -run TestStorageDemo -count=1 -v` output
  saved, path recorded.
  - Run on the 1.1 commit f615b6d0 (tests untracked, `go test ./cmd/cca/ -run 'TestStorageDemo(Completes|Registers|
    FailsWhen|Interrupted)' -count=1 -v`), output: /tmp/claude-1000/s/706682706998/scratchpad/m329/tests-1.2-on-1.1.txt
    - `TestStorageDemoCompletesVolumeFailover`: FAILS, 2.22 s, command_run_storage_demo_test.go:113 `no "Failover
      complete" line in the output` (the base kills the node and returns, nothing waits for the failover).
    - `TestStorageDemoRegistersOnlyItsOwnNodes`: PASSES on the base, a guard. With M330 the held instances no
      longer count as demand, so the simulated autoscaler adds no node on this cluster, which fits. D1 still stands
      (design.md D1); the test pins the requirement. The failing-capacity test below runs on nodes too small for postgres.
    - `TestStorageDemoFailsWhenPostgresNeverRuns`: FAILS, 2.02 s, :212 `exit code 0, want 1`.
    - `TestStorageDemoFailsWhenFailoverDoesNotComplete`: FAILS, 120 s (the base then runs its status loop until the
      test's 2 min context ends), :237 `exit code 0, want 1`.
    - `TestStorageDemoInterruptedBeforeFailoverReportsNeither`: PASSES on the base, a guard (the interrupted base
      prints neither line and exits 0).
- [x] 1.3 Binary test `TestStorageDemoCommandShowsVolumeFailover` in `cmd/cca/command_demo_storage_test.go`
  (`package main_test`, uses `ccaBinaryPath`, skipped with `-short`): waits for the completion line within the sum
  of the shipped deadlines plus a margin, sends SIGINT, expects exit 0. Record it failing on the base: the process
  exits by itself after "Could not determine …" without the completion line. Verify: the saved `-v` output.
  - On the 1.1 commit f615b6d0: FAILS in 2.02 s, command_demo_storage_test.go:81 `the demo ended without a
    "Failover complete" line`, the process printed "Could not determine which node runs postgres. Exiting." and
    exited by itself. Output: /tmp/claude-1000/s/706682706998/scratchpad/m329/test-1.3-on-1.1.txt

## 2. Implementation (lead-developer)

- [x] 2.1 D1: remove the simulated cluster autoscaler from the storage demo's controller list only. Verify:
  `TestStorageDemoRegistersOnlyItsOwnNodes` passes; `grep -n NewClusterAutoscaleController cmd/cca/command_run.go`
  still shows the other demos' lines.
  - Done: `NewClusterAutoscaleController` is gone from the storage demo's list (command_demo_storage.go);
    `TestStorageDemoRegistersOnlyItsOwnNodes` passes; the grep still shows command_run.go:269, :324, :411 (other demos).
- [x] 2.2 D3: `observeStorageDemoState` and discovery that polls until `storageDemoDiscoveryDeadline`; delete
  `findNodeRunningService` and the 2 s settle before discovery. Replace the borrowed `types.DefaultEtcdDialTimeout`
  with `storageDemoKillDelay`. Each new constant has a comment with its arithmetic (design.md D2). Verify: the
  discovery half of `TestStorageDemoCompletesVolumeFailover` and `TestStorageDemoFailsWhenPostgresNeverRuns` pass.
  - Done: command_demo_storage_observe.go (`observeStorageDemoState`, `checkStorageDemoDiscovery`,
    `pollStorageDemoUntil`); `findNodeRunningService` deleted from command_chaos.go (no other caller); the 2 s settle
    is gone; the kill delay uses `storageDemoKillDelay`. Constants carry their arithmetic. Discovery half passes in
    `TestStorageDemoCompletesVolumeFailover` and `TestStorageDemoFailsWhenPostgresNeverRuns`.
- [x] 2.3 The failover watch up to `storageDemoFailoverDeadline`, and the completion line naming `pgdata`, the failed
  node and the new node; then the existing status loop. Verify: `TestStorageDemoCompletesVolumeFailover` passes in
  full.
  - Done: `watchStorageDemoFailover` and `checkStorageDemoFailover`; the line is "Failover complete: volume pgdata
    moved from <old> to <new> (postgres instance <id> running there)". The replacement must be a different instance
    on another demo node with pgdata naming that node and instance. `TestStorageDemoCompletesVolumeFailover` passes (3.62 s).
- [x] 2.4 D4: `storageDemoStepError` for each step in design.md "Failure cases"; `runStorageDemoCommand` prints
  `Storage demo failed: <step>: <observed>` and returns `storageDemoFailureExitCode`; `main.go` exits with the
  returned code; an interrupt prints neither line. Verify: `TestStorageDemoFailsWhenFailoverDoesNotComplete`,
  `TestStorageDemoFailsWhenPostgresNeverRuns` (exit code and line) and
  `TestStorageDemoInterruptedBeforeFailoverReportsNeither` pass.
  - Done: `storageDemoStepError`, steps in command_demo_storage_observe.go; `runStorageDemoCommand` prints
    `Storage demo failed: <step>: <observed>` to its output and returns 1 (an interrupt, `ctx.Err() != nil`, returns 0
    with neither line); `executeStorageDemoCommand() int` and main.go's `os.Exit(code)` carry the code. The three tests
    pass. Not run as a process: the exit-1 path of the binary (the in-package tests call `runStorageDemoCommand`).
  - After the change: `go test ./cmd/cca/ -run 'TestStorageDemo(Completes|Registers|FailsWhen|Interrupted)' -v`
    all 5 PASS (18.7 s), output /tmp/claude-1000/s/706682706998/scratchpad/m329/tests-1.2-after.txt
- [x] 2.5 Verify the shipped command: `TestStorageDemoCommandShowsVolumeFailover` passes; record its run time.
  - `TestStorageDemoCommandShowsVolumeFailover` PASSES in 46.03 s (completion line, SIGINT, exit 0), output
    /tmp/claude-1000/s/706682706998/scratchpad/m329/test-1.3-after.txt

## 3. Documentation and call graph (lead-developer)

- [x] 3.1 design/graphs/CALL_GRAPH.md: a "Storage demo" entry with the scenario's call order (setup, apply,
  discovery, kill, failover watch, completion or failure) and the keys it reads (design.md "Store keys").
  Verify: every function named in the entry exists (`grep -n "func <name>" cmd/cca/*.go`).
  - Done: design/graphs/CALL_GRAPH.md "Storage Demo" section (before "Store Key Patterns"); a loop of `grep -q "^func <name>" cmd/cca/*.go`
    over the 13 functions named in it printed `ok` for every one.
- [x] 3.2 design/TESTING.md, demo table: the storage demo row names its tests, and says the demo exits non-zero
  when the failover is not shown. website/examples.md: one line on what the demo prints at the end. Verify:
  `bash scripts/build-website.sh` builds without error, if docs/ is committed output it is regenerated.
  - Done: design/TESTING.md demo row (tests, "Failover complete" or the failed step, non-zero exit); website/examples.md
    paragraph after the demo-storage command. `bash scripts/build-website.sh` built ("build complete in 9.08s"); docs/ is
    committed output and was regenerated (hashed asset files replaced).

## 4. Main-session verification after each hand-back (CLAUDE.md, user decision 2026-12-13)

- [x] 4.1 The main session itself:
  - runs `go test ./cmd/cca/ -count=1`, `go test -race ./cmd/cca/ -run TestStorageDemo -count=1`, gofmt and
    golangci-lint, instead of relying on the report;
  - reads the implementation against every requirement and scenario in specs/demo-commands/spec.md and against
    design.md D1–D5 and the failure table;
  - looks for reachable cases the spec or tests missed, at least: a store read error on every poll; postgres
    `running` on its original node again after the kill (a restarted agent, not a failover); `pgdata` naming the
    new node but the old instance;
  - records its findings here, each fixed or rejected with one line of reasoning.
  - First hand-back, main session 2026-12-20, on 1d286dea (task stays open until V1 and V2 are settled):
    - Runs: `gofmt -l cmd/` printed nothing; `golangci-lint run ./...` reported 0 issues; `go test ./cmd/cca/
      -count=1` → ok (76.4 s); `go test -race ./cmd/cca/ -run TestStorageDemo -count=1 -v` → all six pass, no data
      race, binary test 46.03 s. Output: scratchpad m329-main/{full,race}.txt.
    - Read against the spec and D1–D5: D1 controller list (core, node-failure, drain, storage) and no autoscaler;
      D2 timings with setters only for non-zero values and no zero grace path; D3 one-pass observation that
      returns store errors instead of reading them as "not running"; D4 step errors, failure line on the output and
      exit 1, interrupt → exit 0 with neither line; `main.go` exits with the returned code. All four requirements
      and their six scenarios have their named tests.
    - Cases checked: postgres `running` again on the killed node is excluded (`runningPostgresOnDemoNode` skips the
      failed node and the first instance ID); `pgdata` naming the new node but the old instance does not count
      (`volumeAttachedTo` compares node and instance); a store read error on every poll ends at the deadline with
      the step and the last read error.
    - V1 (to fix, rework): `TestStorageDemoCompletesVolumeFailover` checks on its own only the killed node's state
      and pgdata's node. That a new postgres instance, not the first one, runs on that node with pgdata attached to
      it is checked only by the code under test (`checkStorageDemoFailover`), so dropping the instance check there
      would still pass. The spec scenario requires it, so the test must read pgdata's instance and check it.
    - V1 rework: the test now reads pgdata's node and instance and checks from the store that the instance is a running postgres, differs from the first pgdata instance (seen by a watch started before the demo) and is placed on pgdata's node, a demo node other than the failed one. Mutation (dropped the instance-ID comparison in `runningPostgresOnDemoNode` and `volumeAttachedTo`): the test still PASSES, because with the real controllers the old instance sits on the unreachable node and pgdata is force-detached, so the node checks exclude it; the state is not reachable, so the assertions guard it but the mutation is not caught. Restored.
    - V1 fixed (main session check of 5373d592): the diff touches only the test file and tasks.md, and no
      assertion is weakened. gofmt is clean, golangci-lint reports 0 issues, and the five fast tests pass under
      `-race` with `-short`. The test now checks the spec scenario's "new instance with pgdata attached" from the
      store, apart from the code under test. The mutation gap is accepted: the state it would expose is not
      reachable with the real controllers.
    - V2 (user decision): f615b6d0 commits the 36 MB binary `cmd/cca/cca` (removed in 3943b691). `.gitignore` has
      only `/cca`. The binary must leave the history before any push.
    - V2 fixed (main session, 2026-12-20). User decision that day: "Approve rewriting the unpushed M329 commits after
      `732d1a91` to remove the 36 MB binary before starting independent reviews", with `/cmd/cca/cca` added to
      `.gitignore`. Done with `git filter-branch --index-filter 'git rm --cached --ignore-unmatch cmd/cca/cca' --
      732d1a91..master`. Commit messages are unchanged, so f59049b7's message still mentions removing the binary.
      Evidence recorded above with old hashes maps as follows:
      f615b6d0→789b13de (1.1 scaffolding, the base for the group 1 tests), 7bc4c3a6→bad3d20e, 3943b691→f59049b7,
      1d286dea→1c1829ab, 164cfb82→38b87c42, 5373d592→93a9ed3d, c4aaf007→8aa6c157.
      - Checks: 732d1a91 is the parent of the first new commit. The binary was only in f615b6d0 and 7bc4c3a6.
      - Checks: per commit, `git diff --name-only <old> <new>` names only `cmd/cca/cca` for those two and nothing
        for the other five, and the final trees are identical.
      - Checks: `git rev-list 732d1a91..master -- cmd/cca/cca` is empty.
      - The old commits stay only in the local backup branch `m329-before-rewrite` and in `refs/original/`; neither
        is pushed.
    - Rejected R1: with a read error on every poll, the failover watch labels it with its first step ("node not
      unreachable") even after a later step was reached. Not reachable: the demo runs on the in-memory store, whose
      reads fail only on a cancelled context, and that path returns the context error first.
    - Rejected R2: the `main.go` → `os.Exit(1)` path has no process test. It is a three-line pass-through of the
      tested `runStorageDemoCommand` result; the spec names no process-level failure scenario.
    - Noted N1: `storageDemoTimings` carries three fields beyond the D2 table (`factStore`,
      `statusAPIListenAddress`, `nodeCapacityCPU`). They are test seams that change no shipped behaviour
      (`nodeCapacityCPU` is needed by the "Postgres never runs" scenario; an empty status address keeps tests off
      127.0.0.1:9770). For the reviewers to check.

## 5. Closing checks

- [x] 5.1 Lint and unit tests: `gofmt -l cmd/` prints nothing; `golangci-lint run ./...` reports 0 issues;
  `go test ./... -count=1` and `go test -tags etcd_integration -short ./... -count=1` pass;
  `openspec validate storage-demo-failover --strict` passes. Record the commit and results.
  - Run 2026-12-20 on e99abcc8 (main session; logs in ~/ccattler-handoff/m329/, script run-5.1.sh, one step after
    another because of 127.0.0.1:9770):
    - `gofmt -l cmd/` printed nothing.
    - `golangci-lint run ./...` and `golangci-lint run --build-tags etcd_integration ./...`: 0 issues.
    - `openspec validate storage-demo-failover --strict`: valid.
    - `go test ./... -count=1`: 21 packages ok, 0 FAIL (test-all.txt).
  - **Open:** `go test -tags etcd_integration -short ./... -count=1` did not pass on this host. 16 tests in agent,
    cmd/cca, integration, security, store, store/etcdtest and scheduler failed, all with "etcd_integration needs an
    etcd binary: set ETCD_BIN or put etcd on PATH". The one other line, "Start returned no server" in etcdtest,
    follows from the same cause (test-etcd-short.txt).
    - This is a testbed fault, not a product defect, as in M330 6.1: there is no etcd binary on this machine.
    - It is left to CI `test.yml`, which provides `ETCD_BIN`, on the user's push. Its step "Test with race detector
      (with the etcd tier)" runs that tier.
    - 5.1 stays unticked until that job passes.
  - **Closed 2026-12-20:** CI Test run 50619750492 on a9f4711a, after the user's push, passed. Its step "Test with
    race detector (with the etcd tier)" ran `go test -race -short -count=1 -timeout=10m -tags etcd_integration
    ./...`:
    - 22 packages ok and 0 `--- FAIL`. That includes agent, cmd/cca, integration, scheduler, security, store and
      store/etcdtest, the packages that could not run here.
    - The govulncheck, audit, build and lint jobs (lint includes `--build-tags etcd_integration`) also passed.
    - Log: ~/ccattler-handoff/m329/test-50619750492.log.
- [x] 5.2 Manual run on the dev host: `cca demo-storage` built from the closing commit, interrupted after the
  completion line. Record the output path and the line.
  - Run 2026-12-20 on e99abcc8 (script run-5.2.sh: build with `-o` into the scratchpad, SIGINT 3 s after the line).
    The completion line came 46 s after the start: "Failover complete: volume pgdata moved from node-1 to node-2
    (postgres instance ff1eeb0bdf running there)". Exit status 0 after SIGINT, no "Storage demo failed" line and no
    `auto-node`. Output: ~/ccattler-handoff/m329/demo-storage-5.2.txt (demo-summary.txt).
- [x] 5.3 Independent review: `code-reviewer` (Opus, effort high) on the milestone diff against the spec, the
  design and this checklist; it runs the group 1 tests on the base commit and confirms that the ones recorded
  failing fail there. Then the patterns review against design/Anti-pattern.md and its references. `security-audit`
  is not required: no auth, secrets, enrollment or network-facing change. At most two rounds; after each round the
  main session stops and waits for the user's go. Each finding is recorded as fixed or rejected, with one line of
  reasoning.
  - Correctness review, round 1 (code-reviewer, Opus, effort high, 2026-12-20, on 732d1a91..b55f3d85, docs/
    skipped):
    - Verdict APPROVE, with no Critical, High or Medium finding. The Codex adversarial review (job
      review-mxvqjbr2-56qydp, base 732d1a91) returned "approve" with no material findings.
    - Base run: 789b13de with the test files from bad3d20e, in a temporary worktree that has since been removed.
      - Fail as recorded: CompletesVolumeFailover (:113), FailsWhenPostgresNeverRuns (:212),
        FailsWhenFailoverDoesNotComplete (:237, 120 s) and CommandShowsVolumeFailover (:81, exit 0 after "Could not
        determine…").
      - Pass as recorded guards: RegistersOnlyItsOwnNodes and InterruptedBeforeFailoverReportsNeither.
      - The strengthened test from 93a9ed3d does not compile on the base because it uses `storageDemoNodeSet`. Its
        new assertions come after the :113 check, so the recorded failure stands.
    - On b55f3d85: `go test ./cmd/cca/ -count=1` → ok (77.2 s). `go test -race ./cmd/cca/ -run TestStorageDemo
      -count=1` → 6/6 pass, no data race.
    - The reviewer agrees with rejecting R1 and R2. N1 is not a finding: `nodeCapacityCPU` is the override that
      design.md names under its test plan, and the other two fields don't change shipped behaviour. The reviewer
      suggests a decision note in design.md D2 for `factStore` and `statusAPIListenAddress` (the user decides,
      because design.md is frozen).
    - Main-session check 2026-12-20: the scratchpad outputs (m329-review1/{base-fast,base-binary,head-race,
      codex-result}.txt) match the report, and the worktree list and the tree are clean.
  - User decision 2026-12-20: go for the patterns review; D2 clarification added (d500b98e).
  - Patterns review (code-reviewer, Opus, effort high, 2026-12-20, on 732d1a91..d500b98e: cmd/, design/graphs/,
    .gitignore): REQUEST CHANGES, one Medium finding.
    - P1 (Medium, no dead code, confirmed by the main session with grep): `storageDemoOutcome.replacementNodeID`
      (cmd/cca/command_demo_storage.go:129, set at :292) is never read, neither in production nor in tests.
      Proposed fix: assert `outcome.replacementNodeID == newNodeID` in `TestStorageDemoCompletesVolumeFailover`, or
      delete the field. Status: fixed in e99abcc8 (see "P1 rework" below). User decision 2026-12-20: "fix P1 with
      the test assertion and type the step names".
    - Checked and passing:
      - every test-hook field is covered by D2, D5 and the D2 clarification;
      - the longest function is about 42 lines, and there are no magic numbers in logic;
      - iteration is deterministic, and `findNodeRunningService` is removed together with its only caller.
    - P1 rework (2026-12-20, user decision): `TestStorageDemoCompletesVolumeFailover` asserts `outcome.replacementNodeID == newNodeID` (pgdata's observed node); `storageDemoStep` is now a typed string for the step constants, `storageDemoStepError.step` and `pollStorageDemoUntil`'s step parameter, with the failure line text unchanged (`%s` of a string type).
    - P1 fixed (main-session check of e99abcc8): the diff is 3 test lines plus the typed step names, nothing else.
      The 5.1 run on e99abcc8 passed `go test ./... -count=1` and lint, including the failure-line tests.
      `replacementNodeID` now has a reader. That closes the two review passes (correctness round 1, patterns), with
      no finding left open.
    - Style notes, below the bar and not counted as findings:
      - the two poll closures are near-duplicates of 9 lines;
      - the `WriteNode` block nearly copies `registerLocalNode` (8 lines);
      - the `storageDemoStep*` constants are untyped strings;
      - the hard-coded "Registered 3 simulated nodes" line was already on the base;
      - the binary-test constants mirror the product deadlines;
      - errors that are not step errors go to `os.Stderr`;
      - the deadline comments still count a 30 s resync, which M330 made unnecessary (the values stay valid);
      - `startStorageDemoAgentsWithNodeContexts` stays in command_run.go;
      - several long lines.
- [x] 5.4 A full Deploy Testbed run (job summary says `full run`) on the closing commit, dispatched by the user.
  Record the run ID and its result.
  - **Closing run: Deploy Testbed Cluster 50619758882.** The user dispatched it 2026-12-20 11:34Z on a9f4711a. Log:
    ~/ccattler-handoff/m329/run-50619758882.log.
  - **Result:** success.
    - `run_kind=full`: workload `airflow,whoami,whoami-multiport,gate-tls` (the default), `skip_checks=` empty,
      `run_adversarial=true`, `adversarial_cases=` empty (every case).
    - The run summary reports RUN_KIND full, DEPLOY_OUTCOME success and REPLAY_OUTCOME success.
    - The adversarial replay reports "51 passed, 0 failed, 0 skipped". The only "FAIL" text in the log is the
      setting name `CHECK_NODE_FAILURE: true`.
  - **Other push CI on a9f4711a, all success:** Test 50619750492, E2E Cluster Test 50619750441, CodeQL 50619750490,
    Trivy 50619750425, Pages 50619750488.
  - The commits after a9f4711a only change tasks.md records.

## Workflow follow-up

- Release with `scripts/release.sh M329 <version>` (or as a bundle with M330, if the user decides so), then archive
  this change with its specs synced.
