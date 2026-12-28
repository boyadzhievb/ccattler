# Tasks

Milestone M374. The plan is approved (2026-12-28), **the implementation is not.** The boundaries are confirmed (2026-12-28). No task starts before the user's go is recorded in design.md, "Decisions of the user".

## 1. Tests first

- [ ] 1.1 Flow 45 altered: the stop during a start, the mark, the start lock, the leftover's proofs and D4; Flow 41 for the claimed volume. Verify: read against design D1 to D4; `TestDocCrossCheck*`.
- [ ] 1.2 The fakes can leave a process, a cgroup and a runc state behind when a task's creation is cancelled, as seen on cca-iso. Verify: with today's code a second start fails in the fake as it did there.
- [ ] 1.3 The Go tests named in both specs. Verify: recorded failing on the base commit; tests that pass there (`TestSlowStartIsNotCutOff`, `TestSweepKeepsNamespaceWithProcess`, cases of `TestUnprovenLeftoverIsKept`)
  fail with a broken version.
- [ ] 1.4 A test with real runc as root: a container created and not started is recognised and removed; a running one, one that ran and ended, and one with another attempt number, are not; `runc state` reports the annotation. Verify: run on a VM of cca-iso, output recorded here; skipped without root, and
  that is said in the closing note.

## 2. Implementation

- [ ] 2.1 D1. Verify: the tests of `instance-stop`; the existing start and stop tests unchanged.
- [ ] 2.2 The mark, the attempt number and the start lock (D2), with the cost per start measured. Verify: `TestMarkIsGoneBeforeWorkloadStarts`, `TestStartNeedsMarkWithdrawn`, `TestCleanupNeverActsOnStaleMark`; time of a start before and after recorded here.
- [ ] 2.3 The removal (D2, D3). Verify: the tests of `container-network`; each proof taken out once makes a test fail.
- [ ] 2.4 D4. Verify: `TestLeftoverKeepsVolumeClaimed`; the mount tables read on a real machine as root; M358's stop and volume tests unchanged.
- [ ] 2.5 `CALL_GRAPH.md`, `NETWORK_GRAPH.md`, `INSTANCE_LIFECYCLE_GRAPH.md`, `website/operations/troubleshooting.md` (the reason "a process still lives in"). Verify: `TestDocCrossCheck*`.

## 3. Verification and closing (main session)

- [ ] 3.1 Lint, `go test -race` for runtime and agent, integration; every requirement read against the code; reachable cases the spec missed. Verify: commands and results here.
- [ ] 3.2 cca-iso with the old and the new build: at least 30 orderly stops and 30 kills during container starts, with a stateful instance and an exclusive volume among them. Verify: leftovers, IDs, addresses and
  volume users of every round; the old build leaves some; with the new one every instance runs again under its ID, except a leftover without proof, which is counted and named.
  Also a leftover made by the old build, met by the new one: kept and reported.
- [ ] 3.3 `code-reviewer` (correctness with one Codex run, then patterns with data structures and algorithms) and `security-audit`. At most two rounds, stopping after each for the user. Verify: every finding
  recorded here as fixed or rejected.
- [ ] 3.4 Pushed by the user; the Test workflow passes. Verify: run ID.
- [ ] 3.5 Full Deploy Testbed run on the same commit, started by the user. Verify: run ID and `full run` in its summary.
