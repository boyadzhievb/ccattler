# Tasks

Milestone M367. Approved by the user on 2026-12-26: "preserve network identity, but don't treat a successful restart command as proof of reachability … A failed or inconclusive reachability check must not trigger unsafe reallocation or falsely report success." Before D9 of M356; local commits only.

## 1. Tests first

- [ ] 1.1 The tests of the spec with M360's fakes of containerd and the plugin. Verify: recorded failing on the base commit.

## 2. Implementation

- [ ] 2.1 D1. Verify: `TestInstanceKeepsHardwareAddress/*`.
- [ ] 2.2 D2 to D5. Verify: `TestStartNeedsReachableAddress/*`, `TestUnreachableRestartIsNotReplaced`, `TestStaleNeighbourEntryIsRemoved`, all tests of M360 unchanged.
- [ ] 2.3 The reachability step in the testbed check that kills a container, with its self-test. Verify: it fails on cca-iso with the build before this change.
- [ ] 2.4 Flow, call graphs, design/networking.md, website/operations/troubleshooting.md (the waiting reason and what to do) and upgrading.md. Verify: `TestDocCrossCheck*`, read against the code.

## 3. Verification and closing (main session)

- [ ] 3.1 Lint, `-race` tests, every requirement read against the code, broken versions fail their tests. Verify: output and findings here.
- [ ] 3.2 cca-iso: the cases of "Proven done by" in proposal.md. Verify: times, IP and MAC addresses here.
- [ ] 3.3 `code-reviewer` (correctness, then patterns with data structures and algorithms). At most two rounds, stopping after each for the user. Verify: each finding fixed or rejected here.
- [ ] 3.4 Full Deploy Testbed run, started by the user. Verify: run ID and `full run`.
