# Design

## Context

See proposal.md (Why). The workflow is `.github/workflows/e2e.yml` (design/graphs/CI_GRAPH.md §2-§3). Its first
step sets `skip=true`, and the checkout, setup-go, clear and cluster-test steps are all conditional on it. No product
code, flow in design/runtime-invariant-flows.md or store key is involved.

## Decisions

### D1: Remove the skip, add no fallback

The skip step and every `steps.ha_guard` condition go. The cluster-test step runs unconditionally (the clear step
keeps only its `inputs.clear_first` condition).

Alternatives:
- **Move the run to m4800 when y510p is busy:** rejected, because m4800 serves manual runs only (user decision
  2026-11-30).
- **Report a skip as "skipped" (grey):** rejected, because E2E still would not run.

### D2: A Go test guards the rule

`TestE2EWorkflowAlwaysRunsClusterTest` (integration/, next to the doc cross-checks, using `gopkg.in/yaml.v3`, which is
already in go.mod) parses `e2e.yml` and fails when either holds:
- the step named "Run e2e cluster test" is missing or has an `if:`;
- a step before it writes a `skip` output or runs `exit 0`.

## Failure cases

| Case | What happens |
|---|---|
| The LAN VMs can't start (no room, libvirt error) | `cluster_test.sh` fails; the run is red |
| A check fails | red, as today |
| Docs-only push | no run, as today (`paths-ignore`) |
| Someone adds a skip again | `TestE2EWorkflowAlwaysRunsClusterTest` fails in `go test ./...` |

## Migration Plan

None. The next code push after the change runs the cluster test.

## Decisions recorded during apply

- **2026-12-02, user go on review finding CR-M2** ("go for CR-M2"): the D2 guard also refuses a job-level `if:` on
  the job that holds the cluster-test step and an `exit 0` inside the cluster-test step's own `run:`.
  `TestE2EWorkflowGuardCatchesSkips` runs the same checker over in-memory workflows to prove each case.
