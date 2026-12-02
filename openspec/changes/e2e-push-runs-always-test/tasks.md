# Tasks

Milestone M292. See proposal.md; requirement in specs/deploy-test-runs/spec.md; decisions in design.md.
Each ticked task records its evidence (command and result, commit, or run ID) under its checkbox.

## 1. Test that fails first

- [ ] 1.1 Add `TestE2EWorkflowAlwaysRunsClusterTest` in `integration/` (design.md D2). Commit it alone and record
  it **failing** on today's `e2e.yml` (`go test ./integration/ -run TestE2EWorkflowAlwaysRunsClusterTest -count=1`).

## 2. Implementation

- [ ] 2.1 `e2e.yml`: remove the "Skip next to the HA VM set" step and every `steps.ha_guard` condition; the clear
  step keeps only `inputs.clear_first == true`. Update the header comment: every run runs the cluster test. 1.1
  passes; the YAML parses.
- [ ] 2.2 Docs: design/graphs/CI_GRAPH.md §2 (`e2e.yml` row: "yes, code changes only") and §3 (drop "skipped
  while the HA set is up"); design/TESTING.md, the push-run paragraph (drop the skip sentence). Check: `grep -n
  "skipped while\|push run skipped" design/ .github/workflows/e2e.yml` finds nothing.

## 3. Checks

- [ ] 3.1 `gofmt -l integration/` (empty), `golangci-lint run ./integration/...` (0 issues), `go test ./... -count=1`
  (ok), `openspec validate e2e-push-runs-always-test --strict` (valid).
- [ ] 3.2 Independent review: `code-reviewer` (correctness, and a patterns review against design/Anti-pattern.md).
  At most two rounds; the main session stops after each round and waits for the user's go. LOW findings are
  recorded, not fixed.
- [ ] 3.3 The first code push after the change: its `e2e.yml` run executes "Run e2e cluster test" (not skipped).
  Record the run ID and the step result.
- [ ] 3.4 A full Deploy Testbed run on the final commit (job summary says `full run`). Record the run ID.

## Proposal review notes

- 2026-12-02, Codex stop-time check, recorded only (stop-hook findings never trigger work): the D2 guard doesn't
  catch `continue-on-error: true` on the cluster-test step, which would let a failing test end green. Not yet
  checked or applied. It is for the user's go.

## Workflow follow-up

- Release with `scripts/release.sh M292 <version>`, archive the change (syncing the deploy-test-runs spec, then
  `openspec validate --specs --strict`), and move the milestone's checklist and row to milestones-archive.md.
