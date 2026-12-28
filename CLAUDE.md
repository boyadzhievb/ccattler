# CCattler — Fact-Based Container Orchestrator

## Current Status

**Latest release:** M213 — VIP Pool Allocation; M372 — A Slow Init Step Keeps a Restarted Node Off the Network; M373 — A Service With Little Traffic Uses Only One Instance; M377 — A Stopped Server Keeps the Leadership (v1.121.2-beta). Milestones ship in priority order, not number order; open ones are in milestones.md. Gates A–I resolved.

**In progress:** None. See milestones.md for upcoming work.

### Performance Optimization Principle

Optimize the architecture first, the algorithms second, Go code third, and assembly only for demonstrated hot paths. Establish benchmarks (`cca benchmark`) before optimizing.

---

## Code Style Rules

- **Comment every function.** Every exported and unexported function must have a doc comment (max 4 lines).
- **Use long descriptive variable names.** `factStore` not `s`, `instanceController` not `ic`, `serviceName` not `svc`.
- **Document variables.** Struct fields must have inline comments. Named constants/maps should have comments when role isn't obvious.
- **Descriptive function names.** `executeReconciliationCycle` not `reconcileOnce`, `buildClusterStatusJSON` not `buildStatusJSON`.
- **Receiver names match the type.** `nodeFailureController` not `ctrl`, `memStore` not `m`.

### Anti-Pattern Rules (enforced from Phase 50)

- **No dead code.** Every exported type/function/constant must have a production caller.
- **No magic numbers.** Timeouts, thresholds, intervals → package-level named constants.
- **Function length limit: 80 lines.** Break long functions into sub-functions. Excludes test functions.
- **No copy-paste duplication.** Same pattern 3+ places → shared helper. Near-duplicate blocks >10 lines → refactor.
- **Typed enums over raw strings.** Instance/node states, probe types → typed string constants.
- **Every exported type must be wired.** Show where it's instantiated in production.
- **Integration test assertions must be inside `waitFor`.** Never assert async facts after a `waitFor` that checked a different fact.

### Independent Review (from Phase 174)

- **The implementer never reviews its own work.** Before a milestone is marked complete or released, a separate subagent reviews the milestone diff adversarially against its design doc and checklist: `code-reviewer` always, plus `security-audit` for auth, secrets, enrollment or network-facing changes.
- **Who does what** (subagent trial, [design/plans/subagent-implementation-trial.md](design/plans/subagent-implementation-trial.md)): a milestone's implementation tasks go to the `lead-developer` subagent (Sonnet, effort medium, from 2026-12-13), which implements them with the `openspec-apply-change` skill; rework goes back to the same subagent; `code-reviewer` and `security-audit` run on Opus, effort high; proposals, decisions with the user, testbed runs and diagnosis, review handling and releases stay in the main session.
- **Main-session verification after every `lead-developer` hand-back** (user decision 2026-12-13, after both models missed the same cases in M311): before the change goes to the Opus reviewers, the main session itself (1) runs the relevant tests and lint checks instead of relying on the report, (2) reads the implementation against every approved requirement, (3) looks for reachable cases the spec or tests may have missed, and (4) records its findings in the milestone's checklist. It is a required stage and does not replace the correctness and security reviews.
- **Short subagent reports** (decided 2026-11-24, to save usage): a subagent's final report is at most about 30 lines: status or verdict, findings with file:line, evidence (commands, results, run IDs). Long output (diffs, logs, probe output) goes to a scratchpad file the report names.
- **Patterns review before a milestone closes:** a `code-reviewer` run checks the milestone diff against [design/Anti-pattern.md](design/Anti-pattern.md) and its references (anti-patterns, GoF patterns, data structures). It is separate from the correctness review. CI checks these rules only from M259.
- **Finding admission criteria** (user decision 2026-12-07): `code-reviewer`, `security-audit` and the Codex adversarial review that `code-reviewer` runs report a finding only with all five established: reachability from a real production entry point, a feasible trigger through supported paths, feasibility of the required state, a concrete impact, and attribution to the diff. Critical, High and Medium only; Low only when asked or for a security risk that would otherwise be missed. Each finding names its entry point, trigger, call path, impact and evidence; a suspicion that fails is discarded, not listed. Full text: "Finding Admission Criteria" in `.claude/agents/code-reviewer.md` and `.claude/agents/security-audit.md`. Mechanical style rules are not a correctness-review gate: the `code-quality` agent checks them (CI from M259).
- **Verify every finding in the code before acting.** Fix real ones; reject hypothetical or out-of-scope ones. Record each as fixed/rejected with one line of reasoning in the milestone's checklist. Subagent reports, pasted external reviews and stop-time checks are claims, not evidence, until checked in the code or in a run.
- **Tests are not only the implementer's.** The reviewer runs the new tests on the base commit and confirms they fail there; a test recorded failing is never weakened to pass.
- **Only executed things count.** Unit tests plus a deploy-cluster or e2e run; a review does not replace them. Every closing note names its evidence (commit, commands and results, run IDs).
- **Classify a failed check before fixing it:** a product defect is fixed (bugs first, its own milestone if out of scope); a check that fails and passes without a code change is a test bug, recorded and never rerun until green; a testbed or CI fault is fixed in the infrastructure and the run repeated; an ambiguous or contradictory requirement stops the work and goes to the user. Never weaken a check or a requirement to make it pass.
- **What must always hold gets a test, not only a rule.** When reviews keep finding the same broken invariant, add a test that enforces it (M267: every agent write is guarded) instead of fixing call sites one by one; the rework limit is in `openspec/config.yaml`.
- **Replaceable implementations share one contract suite** (M304). It runs against every implementation production can select (the list comes from the production wiring, e.g. `store.Backends()`), checks observable guarantees, not agreement between implementations, and records a known gap only as a strict entry naming its milestone. Store suite and how to run it: [design/TESTING.md](design/TESTING.md) "Contract suites".
- **A milestone closes on a full Deploy Testbed run** (M231): its job summary says `full run` (default workloads or more, no check group skipped, every replay case). Push runs and narrowed manual runs are for iterating and are never cited as the closing run. Check groups and flags: [design/TESTING.md](design/TESTING.md).

### Data Structures & Algorithms

- **Maps for O(1) lookups.** `map[string]T` for key-based lookups, never linear scans.
- **Slices for ordered iteration.** Sort deterministically when source is a map.
- **Deterministic iteration.** Controllers must produce same output for same input. Sort map keys before processing.
- **Prefix scan for fact store queries.** Design keys so related facts share a prefix (`Scan(prefix)`).
- **Optimistic concurrency.** CAS via store transactions, never lock-and-hold.
- **Time-windowed averaging for autoscaling.** Sliding window, asymmetric stabilization.
- **Topological sort for dependency ordering.** Detect cycles, fail explicitly.
- **Spread algorithms for placement.** Zone-aware bin packing, not random assignment.

### Authorization Architecture

- **Unix model: groups + direct capabilities.** No role hierarchies — roles are optional aliases for capability bundles, not a separate authorization layer.
- **Principals**: `User`, `ServiceIdentity` (includes `NodeIdentity`). Groups are auth-provided attributes.
- **Permissions**: Capability-based (`workload.read`, `secret.use`), not K8s API verbs.
- **Scopes**: Hierarchical paths (`cluster`, `team/payments`, `node/node01`).
- **Two-layer**: Store-layer prefix RBAC (internal), API-layer capability auth (users).
- **Deny-by-default, fail-closed.** No bypass path, even without `--tls`.
- **Do NOT implement** K8s Role/ClusterRole/RoleBinding pattern or any hierarchical role model.
- **Prefer direct capability grants** (`--capability workload.read`) over role aliases (`--role api-reader`). Roles are convenience shortcuts, not the primary mechanism.

---

## Overview

**CCattler** — Kubernetes-alternative container orchestrator built around **facts, rules, and reconciliation**.

**Core premise**: given desired behavior, continuously make a distributed machine satisfy it.

**Language**: Go. **Store**: etcd. **Runtime**: pluggable (Simulator → Process → Container).

### Architectural Rules

1. **No component may assume another performed an action.** React to state only.
2. **Desired state and observed state are always separate.** The diff is the work.
3. **Idempotency is the fundamental primitive.** `ensure_X()`, not `do_X()`.
4. **Store facts, not commands.** `desired(instance, running)` not `start(instance)`.
5. **Controllers return proposed changes.** `reconcile(facts) → []change`.
6. **Init containers must match main containers.** Same network, DNS, env vars.

### Architecture

```
USER → DSL (.cca files) → FACT STORE (etcd) → Controllers → NODE AGENTS → MACHINES
```

### Network CIDRs

- **`--cluster-cidr`** (default `10.100.0.0/16`): Container overlay IPs. Each node gets a /24 subnet.
- **`--vip-cidr`** (default `10.200.0.0/24`): Service VIP pool. nftables DNATs to container endpoints.

Both via `cca init`, `cca server`, `cca agent`. Must not overlap each other or physical network.

---

## Design Documents

See `design/` directory: security-model, multi-tenancy, controllers, config-secrets, node-agent, cloud-integration, dsl-reference, runtime-invariant-flows, threat-model, etcd-schema, networking, storage, TESTING.

**Call graphs:** `design/graphs/*_GRAPH.md` are function-level call indexes (call trees with line numbers, store keys, reverse index). Read the relevant graph before reading source; update it when a change adds/removes/renames functions, changes call order, or changes store keys.

## CLI

Command overview: [design/cli-reference.md](design/cli-reference.md) (kept in sync by `TestDocCrossCheckCLICommandsExist`). Full usage: `cca --help`.

---

## Release Process

Use `scripts/release.sh` for all releases. Never update changelog, CLAUDE.md status, or tags manually.

```bash
scripts/release.sh M89 v1.17.0-beta
git push origin master --tags
```

A bug bundle (several milestones, one release) names them comma-separated, in order:
`scripts/release.sh M266,M298 v1.111.0-beta`.

**Prerequisites:** clean working tree, milestone in `milestones.md`, tests passing.
**CI handles:** `release.yml`, `pages.yml`, `test.yml`, `codeql.yml`, `trivy.yml`.

---

## Test Infrastructure

- **E2E:** vmherd VMs bridged onto the LAN at `192.168.100.50/.51/.52` on testbed-100.77 (`cluster_test.sh --env lan`, GitHub runner label `e2e`).
- **Deploy cluster:** `vmherd` VMs on m4800 (192.168.100.71) at `192.168.124.x` (.10 ctrl, .20/.30 workers; runner label `deploy`). Host setup: [design/deploy-host.md](design/deploy-host.md).

Details in [design/TESTING.md](design/TESTING.md).

---

## Implementation Phases & Milestones

[milestones.md](milestones.md) holds the work order, the milestone index and each open milestone's checklist; its layout is in its "How this file is organized" section. Completed history is in `milestones-archive.md` (190 KB) — grep it, never read it whole.

### OpenSpec (from 2026-11-16)

- **Every milestone is an OpenSpec change**, bug fixes included: start with `openspec-propose`, implement with `openspec-apply-change`, and archive (syncing its specs) when the milestone is released. `openspec list` shows the open changes.
- **milestones.md stays the roadmap**: its Work order section alone orders the work and the milestone's index row holds the changelog text for `release.sh`; the phase section links to its change, and the change's `tasks.md` is the checklist.
- **Behaviour lives in `openspec/specs/`, architecture in `design/`.** A spec states what must be true, with scenarios that name their tests; `design/` explains how it is built (flows, graphs, schema). Link, never copy. Existing `design/` behaviour moves into specs capability by capability (M229).
- **Approved means decided with the user.** A proposal is implemented only after the user says go; during apply, proposal, specs and design are frozen, and any change is a recorded decision (date, who) in the change's `design.md`.
- Rules for each artifact are in `openspec/config.yaml` (stated there once, not repeated here). The CLI is the standalone binary (`~/.local/bin/openspec`); never run `openspec init` unless asked.
