# Tasks

Milestone M292. See proposal.md; requirement in specs/deploy-test-runs/spec.md; decisions in design.md.
Each ticked task records its evidence (command and result, commit, or run ID) under its checkbox.

## 1. Test that fails first

- [x] 1.1 Add `TestE2EWorkflowAlwaysRunsClusterTest` in `integration/` (design.md D2). Commit it alone and record
  it **failing** on today's `e2e.yml` (`go test ./integration/ -run TestE2EWorkflowAlwaysRunsClusterTest -count=1`).
  - Evidence: integration/e2e_workflow_test.go, commit 0c2e0b0 (test alone). On the e2e.yml of 2b80e62 it FAILS:
    `step "Run e2e cluster test" has an if: "${{ steps.ha_guard.outputs.skip != 'true' }}"; it must always run`
    and `step Skip next to the HA VM set writes a skip output: echo "skip=true" >> "$GITHUB_OUTPUT"`; `FAIL`.

## 2. Implementation

- [x] 2.1 `e2e.yml`: remove the "Skip next to the HA VM set" step and every `steps.ha_guard` condition; the clear
  step keeps only `inputs.clear_first == true`. Update the header comment: every run runs the cluster test. 1.1
  passes; the YAML parses.
  - Evidence: step and all four `ha_guard` conditions removed (`grep -n ha_guard .github/workflows/e2e.yml`: no
    hits); header comment updated. The YAML parses (the test unmarshals it) and 1.1 passes: `ok
    github.com/boyadzhievb/ccattler/integration`.
- [x] 2.2 Docs: design/graphs/CI_GRAPH.md §2 (`e2e.yml` row: "yes, code changes only") and §3 (drop "skipped
  while the HA set is up"); design/TESTING.md, the push-run paragraph (drop the skip sentence). Check: `grep -n
  "skipped while\|push run skipped" design/ .github/workflows/e2e.yml` finds nothing.
  - Evidence: CI_GRAPH.md §2 row and §3 flow edited. TESTING.md: the push-run paragraph ("HA cluster on
    testbed-100.77") drops the skip sentence, which also held the manual-run refusal that the removed step did;
    the E2E "Run:" line (it matched the grep) now says every run runs the cluster test. `grep -rn` (recursive, as
    `design/` is a directory) with the task's pattern: no hits (exit 1).

## 3. Checks

- [x] 3.1 `gofmt -l integration/` (empty), `golangci-lint run ./integration/...` (0 issues), `go test ./... -count=1`
  (ok), `openspec validate e2e-push-runs-always-test --strict` (valid).
  - Evidence (2026-12-02, working tree on 0c2e0b0 + 2.1/2.2): `gofmt -l integration/` empty; golangci-lint `0
    issues.`; `go test ./... -count=1` exit 0 (20 packages ok, no FAIL); openspec `Change
    'e2e-push-runs-always-test' is valid`.
- [x] 3.2 Independent review: `code-reviewer` (correctness, and a patterns review against design/Anti-pattern.md).
  At most two rounds; the main session stops after each round and waits for the user's go. LOW findings are
  recorded, not fixed.

  Round 1 (2026-12-02, on f1e82b1): **CHANGES REQUESTED**, no bugs in the workflow change. Stopped for the user's go.
  - Red confirmed on 0c2e0b0 (exported with `git archive`): the step "has an if: … ha_guard …" and the skip
    step "writes a skip output". gofmt, lint and `go test ./integration/` are clean. The patterns review is clean.
  - Codex: one finding merged into CR-L2. One rejected: docs-only pushes don't run E2E, as the spec's "Docs-only
    push" scenario says.
  - **CR-M1 (MEDIUM), rejected by user decision.** Checked: test/e2e/cluster_test.sh:505 runs `vmherd up -q`
    unconditionally, so a push run now starts the LAN VMs whatever else runs on the host. The suggested refusal
    step would bring HA back into e2e.yml, which the user's decision of 2026-12-02 ("remove HA!") excludes.
  - **CR-M2 (MEDIUM), checked, to fix after the user's go.** The guard misses two ways to skip the test: a job-level
    `if:`, and an `exit 0` inside the cluster-test step's own `run:`. The reviewer's mutations: both pass the test
    (scratchpad m292-review-round1.txt). Checked: the test reads only the step's `if:` and the steps before it
    (integration/e2e_workflow_test.go).
    - **Fixed in f111ddd** (user go 2026-12-02, apply decision in design.md). The shared checker
      `findClusterTestSkipProblems` now also refuses a job-level `if:` and an `exit 0` in the step's own `run:`.
      `go test ./integration/ -run TestE2EWorkflow -count=1 -v`: `TestE2EWorkflowAlwaysRunsClusterTest` PASS and
      `TestE2EWorkflowGuardCatchesSkips` PASS (5 cases: e2e.yml shape passes; job-level if, in-step exit 0, step
      if, renamed step each refused). The reviewer's mutate.sh on the f111ddd test: job-if and in-step-exit0 now
      caught; step-if, step-if-false, step-renamed, earlier-exit0 still caught; baseline-green passes;
      continue-on-error not caught (CR-L2, recorded only). Results: scratchpad m292-crm2-mutations.txt. Checks:
      gofmt empty, golangci-lint 0 issues, `go test ./integration/` ok, `go test ./... -count=1` exit 0 (20 ok),
      openspec validate --strict valid.
  - **LOW, recorded and not fixed:**
    - CR-L1: an `exit 0` in an earlier step doesn't skip later steps in GitHub Actions. That check guards nothing
      and could wrongly fail a harmless step.
    - CR-L2 (also the Codex stop-hook note): `continue-on-error: true` on the step, or a step keeping the name but
      not calling cluster_test.sh, passes the guard.

  Round 2 (2026-12-02, on d77665d, the last round): **APPROVE, no HIGH or MEDIUM.** Stopped for the user's go.
  - CR-M2 fixed. On a `git archive` export, the round-1 mutations job-if, in-step exit 0, step if, `if: false`,
    renamed step and earlier exit 0 are all caught. The real e2e.yml passes. continue-on-error is still not caught
    (CR-L2, recorded).
  - Removing each check from `findClusterTestSkipProblems` one at a time fails exactly one subtest of
    `TestE2EWorkflowGuardCatchesSkips`. Job ids are sorted, so the result is deterministic.
  - The patterns review is clean. gofmt, lint, `go test ./integration/` and `go test ./...` are ok (scratchpad
    m292-review-round2.txt).
  - **LOW, recorded and not fixed:** CR2-L1 (Codex, confirmed). `findClusterTestStep`
    (integration/e2e_workflow_test.go:60-64) takes the first step named "Run e2e cluster test", so an earlier decoy
    step of that name hides a conditional real one. Checked: the loop returns on the first name match. It was
    already there in bbc3f96. Same class as CR-L2: the guard knows the step only by its name.
  - The Codex stop-time check during round 2 repeated CR-L2; recorded only.
  - User go after round 2 (2026-12-02, "go"): the review is closed. The LOWs stay recorded.
- [x] 3.3 The first code push after the change: its `e2e.yml` run executes "Run e2e cluster test" (not skipped).
  Record the run ID and the step result.
  - Run 46857414173 on 3ce3331 (push, 2026-12-02, 11 minutes): "Run e2e cluster test" **executed** and failed, and
    the run is red. The M292 requirement holds: the run tested and didn't report success.
  - **The failure is a testbed fault, not M292 or the product.** "FAIL: No convergence progress for 120s — stuck at
    0/2". Both workers couldn't pull `192.168.100.77:5000/whoami:latest`: "dial tcp 192.168.100.77:5000: connect:
    no route to host".
  - The E2E host doesn't answer at .77 at all: from m4800, `ping` loses 100% and `ip neigh` shows
    `192.168.100.77 FAILED`.
  - The VMs .50–.52 were deployed and reached each other. To be fixed in the infrastructure (the host's LAN
    address); the user has the host.
  - Cause, from the host's journal (provided by the user):
    - On 2026-11-22 at 19:44 NetworkManager restarted DHCP on `br1`, and the router gave out 192.168.100.102.
    - The renewals changed from every 30 seconds to hourly at the same moment.
    - .77 was not reserved or static.
  - Fixed 2026-12-02 by the user: .77 is back. From m4800: ping OK, the same MAC (4a:c6:0a:52:49:33), and
    `http://192.168.100.77:5000/v2/` answers 200.
- [x] 3.4 A full Deploy Testbed run on the final commit (job summary says `full run`). Record the run ID.
  - Run 46871984163 on d28e802 (2026-12-02), success in 11 minutes.
    - `run_kind=full`: workloads airflow, whoami, whoami-multiport and gate-tls; "skipped check groups: none";
      the replay ran every case. The deploy and replay steps succeeded.
  - Unit tests: Test run 46857414252 on 3ce3331 (all M292 code) passed. Test run 46867919549 on d28e802 (only a
    tasks.md change since then) failed on an unrelated test bug, recorded as M293.

## Proposal review notes

- 2026-12-02, Codex stop-time check, recorded only (stop-hook findings never trigger work): the D2 guard doesn't
  catch `continue-on-error: true` on the cluster-test step, which would let a failing test end green. Not yet
  checked or applied. It is for the user's go.

## Workflow follow-up

- Release with `scripts/release.sh M292 <version>`, archive the change (syncing the deploy-test-runs spec, then
  `openspec validate --specs --strict`), and move the milestone's checklist and row to milestones-archive.md.
