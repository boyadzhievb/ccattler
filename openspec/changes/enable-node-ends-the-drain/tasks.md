# Tasks

Milestone M368. Approved by the user on 2026-12-26: "Enabling a node must remove the stale drain state safely, without bypassing M358 volume ownership or M360 network safeguards." Before D9 of M356; local commits only.

## 1. Tests first

- [ ] 1.1 The tests of the spec with the real controllers, scheduler, agent and store. Verify: recorded failing on the base commit; the guards pass there and fail with a broken version.

## 2. Implementation

- [ ] 2.1 D1 to D4. Verify: the tests of the spec.
- [ ] 2.2 Flow, call graphs, etcd-schema.md, design/controllers.md, website (drain and enable a node; upgrading.md). Verify: `TestDocCrossCheck*`, read against the code.

## 3. Verification and closing (main session)

- [ ] 3.1 Lint, `-race` tests, every requirement read against the code, broken versions fail their tests. Verify: output and findings here.
- [x] 3.2a Baseline without this change, 2026-12-26 (build 3838fc713f37): cca-iso-worker-2 drained and enabled. `m368-0` (stateful, local volume) and `m356-new-0` stay `pending` on the enabled node, without a reason in the list, still so minutes later. Left as they are: the new build has to release them.
- [ ] 3.2 cca-iso: drain and enable with a stateful instance on a local volume. Verify: ID, address and data here; the instance also waits when its volume is in use elsewhere or its network is not confirmed (M358, M360, M367), and the mark is gone all the same.
- [ ] 3.3 `code-reviewer` (correctness, then patterns with data structures and algorithms). At most two rounds, stopping after each for the user. Verify: each finding fixed or rejected here.
- [ ] 3.4 Full Deploy Testbed run, started by the user. Verify: run ID and `full run`.
