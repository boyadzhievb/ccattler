# Tasks

Milestone M368. Approved by the user on 2026-12-26: "Enabling a node must remove the stale drain state safely, without bypassing M358 volume ownership or M360 network safeguards." Before D9 of M356; local commits only.

## 1. Tests first

- [x] 1.1 The tests of the spec with the real controllers, scheduler, agent and store. Verify: recorded failing on the base commit; the guards pass there and fail with a broken version.

## 2. Implementation

- [x] 2.1 D1 to D4. Verify: the tests of the spec.
- [x] 2.2 Flow, call graphs, etcd-schema.md, design/controllers.md, website (drain and enable a node; upgrading.md). Verify: `TestDocCrossCheck*`, read against the code.

## 3. Verification and closing (main session)

- [x] 3.1 Main session, 2026-12-26: `-race` controllers and agent, `-race` runtime (EnabledNode, Unreachable), lint of the whole repository, DocCross: pass. Every requirement read against the code, one deviation (D5 of the design). The developer's tests failed first (the guard `draining` passes there); 9 broken versions are each caught.
- [x] 3.2a Baseline without this change, 2026-12-26 (build 3838fc713f37): cca-iso-worker-2 drained and enabled. `m368-0` (stateful, local volume) and `m356-new-0` stay `pending` on the enabled node, without a reason in the list, still so minutes later. Left as they are: the new build has to release them.
- [x] 3.2 cca-iso, build 566d7625b18d, 2026-12-26 (`m356/m368.sh`, `m368guard.sh` of the VM host):
  - The two instances left stuck by 3.2a ran within 30 s of the installation, nobody ran a command.
  - Drain, then enable, stateful with a local volume: `pending` while drained; running within 5 s of `cca enable-node`, same ID, IP 10.71.223.2, MAC 16:72:48:0c:a1:2a and database row.
  - Network not confirmed (own firewall rule): `pending`, the agent tried the start (so the mark was gone) and did not run it; it ran 3 s after the rule was removed.
  - Volume claimed by another service during the drain: "waiting for volumes: volume m368data is in use by a4b19739c1", one user of the volume in all 5 looks.
  - Not valid and repeated: the first three runs. The agent was blocked by an Airflow init step (M359), so `m368-0` was never stopped before the node was enabled. The script now stops without a result in that case.
  - **Found, older than this change:** the start of `cca agent` records its node `alive` whatever it was; seen with a disabled node. So a reboot also ends a drain, and since this change its evicted instances then start again. Filed as M370.
- [ ] 3.3 `code-reviewer` (correctness, then patterns with data structures and algorithms). At most two rounds, stopping after each for the user. Verify: each finding fixed or rejected here.
  - Round 1, 2026-12-26, e8596674. **Patterns: approved, no finding. Correctness: one Medium finding, open; the removal of the marks itself is correct.** Codex ran once, its finding was discarded by the reviewer.
  - **B1 (Medium, confirmed by the main session with the reviewer's probe on both commits):** the disruption budget counts a `pending` instance as available. Node 1 enabled, node 2 drained before the stateful instance of node 1 runs again (seconds; without limit while it waits for its volume or network): with `min_available 2` of 3 only 1 runs. Before this change the permanent mark kept it out of the count (lowest 2). For a pending stateless replacement the same count is older (read in the code, not run).
  - Decided by the user, 2026-12-26: fix here, D6 of the design; round 2 looks at the budget's meaning and these regression cases.
- [ ] 3.3a B1 fixed as in D6, tests of the spec first and failing. Verify: main session's own run, reading and cca-iso (two drains one after the other, `min_available 2` of 3).
- [ ] 3.3b `code-reviewer`, round 2 and last, limited to B1. Verify: verdict here.
- [ ] 3.4 Full Deploy Testbed run, started by the user. Verify: run ID and `full run`.
