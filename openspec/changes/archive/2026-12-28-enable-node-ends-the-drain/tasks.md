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
- [x] 3.3 `code-reviewer` (correctness, then patterns with data structures and algorithms). At most two rounds, stopping after each for the user. Verify: each finding fixed or rejected here.
  - Round 1, 2026-12-26, e8596674. **Patterns: approved, no finding. Correctness: one Medium finding (B1, fixed in 3.3a); the removal of the marks itself is correct.** Codex ran once, its finding was discarded by the reviewer.
  - **B1 (Medium, confirmed by the main session with the reviewer's probe on both commits):** the disruption budget counts a `pending` instance as available. Node 1 enabled, node 2 drained before the stateful instance of node 1 runs again (seconds; without limit while it waits for its volume or network): with `min_available 2` of 3 only 1 runs. Before this change the permanent mark kept it out of the count (lowest 2). For a pending stateless replacement the same count is older (read in the code, not run).
  - Decided by the user, 2026-12-26: fix here, D6 of the design; round 2 looks at the budget's meaning and these regression cases.
- [x] 3.3a B1 fixed (f18847e7; D6, and D7 and D8 which it needs), checked by the main session, 2026-12-26: `-race` controllers, network, agent; lint; DocCross, Disruption and Drain of the integration tests: pass. Code read against D6 to D8. The developer's tests failed first; every protection was broken once and caught; 47,250 combinations of states, marks and budgets against a simple oracle: no running instance is evicted that the old count would have protected.
  - cca-iso, 3 instances on 3 nodes, `min_available 2`, running containers counted twice a second on all nodes (`m356/b1.sh`, logs `b1-*.log`):

    | Case | Before (91d1bbc8c746) | After (eb3765d1ca48) |
    |---|---|---|
    | stateful, second node drained at once after enabling the first | **lowest 1**, for about 5 s | lowest 2 |
    | stateless, the same | 1 of 3 shown running after the second drain (the script's time ended before its count) | lowest 2 |
    | stateful, first drain cancelled while the instance stops | lowest 2 in this run; the window is short, shown by unit tests | lowest 2 |

  - Every drain ended. In the stateless run the replacement was evicted before its container existed and was replaced on another node (D7).
  - Found, not fixed: an instance in `pulling`, `image-pull-backoff` or `waiting-for-secrets` is not evicted, and the drain is reported complete with it on the node; it is evicted once it runs. Flow 19 says that node pressure respects the budget; no code does.
- [x] 3.3b `code-reviewer`, round 2 and last, 2026-12-26 (f18847e7): **the budget (B1: D6, D8) passes; one new Medium finding in D7, B2, fixed below.** Codex ran once, both its findings were discarded by the reviewer.
  - Budget: 40 random sequences of drains, enables and steps, containers counted after each: never below it, always complete again at the end, no mark left. No running instance is evicted that the old count would have protected.
  - **B2 (Medium, confirmed by the main session with the reviewer's probe on both commits):** a job's instance that is evicted before it ever ran becomes `stopped` by D7, and the job controller counts `stopped` as succeeded: the job is `complete` with 0 starts. Before D7 it stays `running`. Proposed: D7 writes nothing for an instance with `job_owner`, or when that cannot be read; the job waits as before.
  - Known: a drain that is cancelled before the agent saw the mark still stops that one instance once. The budget allowed that stop.
  - Older, by reading: a job that is evicted while it runs also counts as succeeded.
- [x] 3.3c B2 fixed (b17dedb4, D9), checked by the main session only, as the user approved, 2026-12-26: the diff read (one guard in `publishStoppedWithoutContainer`, nothing in the job controller); the new test in a worktree without the fix: fails in all four cases (`stopped`, "the job is complete, it never ran"), passes with it; the reviewer's probe: job stays `running`, 0 starts, instance `pending`; `-race` for the drain, job and stateful tests of agent and controllers, DocCross, lint: pass. Not repeated on cca-iso: jobs without a same-named service never start there yet (M212).
- [x] 3.4 Full Deploy Testbed run, started by the user. Verify: run ID and `full run`.
  - Run 52286042235 on abc7c256 (2026-12-28) passed: run kind `full`, eBPF, no check group skipped, replay 51 passed, 0 failed, 0 skipped. **It drains no node**, so it
    only shows that nothing else broke. The evidence for this change is 3.2, 3.3a and 3.5.
- [x] 3.5 The budget again on the released code (M370 changed `controllers/drain.go` after 3.3a). cca-iso, the published v1.121.2-beta, 2026-12-28: a stateful and a stateless
  service, 3 instances on 3 nodes, `min_available 2`. Running containers from containerd's events on all nodes, compared with every eviction the server logged.

  | Case | Lowest running | Seen |
  |---|---|---|
  | second node drained right after the first was enabled | 2 | running instances held back until a replacement really ran; a replacement that had no container yet was evicted without using budget |
  | first drain cancelled while its instances were stopping | 2 | stopping instances did not count as available |
  | an instance that cannot start, both nodes drained | 2 | it was evicted without using budget; the running one was held back 40 times, until the first ran again |

  - No extra voluntary stop: every container end followed an eviction that the budget allowed, except the one killed on purpose.
  - Airflow was scaled to 0 meanwhile, because its init steps hold up an agent (M359). Only `min_available` was used, not `max_unavailable`.
  - Evidence: `~/ccattler-handoff/m358-m368-final-2026-12-28/budget-*/report.txt`. Closed by the user on 2026-12-28.
