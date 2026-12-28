# Tasks

Milestone M367. Approved by the user on 2026-12-26: "preserve network identity, but don't treat a successful restart command as proof of reachability … A failed or inconclusive reachability check must not trigger unsafe reallocation or falsely report success." Before D9 of M356; local commits only.

## 1. Tests first

- [x] 1.1 The tests of the spec with M360's fakes of containerd and the plugin. Verify: recorded failing on the base commit. Result 2026-12-26: failing with only empty field stubs added (the bare base does not compile them); 21 broken versions of the change are each caught.

## 2. Implementation

- [x] 2.1 D1. Verify: `TestInstanceKeepsHardwareAddress/*`.
- [x] 2.2 D2 to D5. Verify: `TestStartNeedsReachableAddress/*`, `TestUnreachableRestartIsNotReplaced`, `TestStaleNeighbourEntryIsRemoved`, all tests of M360 unchanged.
- [x] 2.3 The reachability step in the testbed check that kills a container, with its self-test. Verify: it fails on cca-iso with the build before this change. Result 2026-12-26: build 80c2814b9e5a FAILS ("m356-new-0 at 10.71.223.249 does not answer cca-iso-worker-2 within 10s"), build 3838fc713f37 PASSES.
- [x] 2.4 Flow, call graphs, design/networking.md, website/operations/troubleshooting.md (the waiting reason and what to do) and upgrading.md. Verify: `TestDocCrossCheck*`, read against the code.

## 3. Verification and closing (main session)

- [x] 3.1 Lint, `-race` tests, every requirement read against the code, broken versions fail their tests. Result 2026-12-26: `-race` for runtime and agent, lint (whole repository), DocCross and the self-test pass; the text of a real `ip neigh del` without an entry is the one the code expects (iproute2 6.19); no requirement missed.
- [x] 3.2a Baseline without this change, 2026-12-26, cca-iso-worker-2, `m356/reach.sh m356-new-m356-new-0 cca-iso-worker-2` (build 80c2814b9e5a, process killed): new process after 14.3 s; its node reached it at 40.4 s, so 26 s later; another container there did not in the 60 s measured; MAC changed (7a:80:3a:4b:0a:57 to be:af:ec:50:f5:ca), IP kept; the healthy new container was replaced once more (process 567294, then 568002).
- [x] 3.2 cca-iso, build 3838fc713f37, 2026-12-26 (scripts in `m356/` and `m360/` of the VM host):

  | Question of the user | Without (3.2a) | With this change, same script, instance and node |
  |---|---|---|
  | its own node reaches it | 26.2 s after the new process | **0.2 s** |
  | another container there reaches it | not in 60 s | **0.2 s** |
  | healthy replacement replaced again | yes | no; same process 33 s later |
  | IP and MAC | IP kept, MAC changed | both kept (10.71.223.249, 06:6a:de:9a:2b:d0) |
  | check without an answer | no check | waits, see below |

  - Upgrade (record without a MAC): both looked-at containers answered on the first try, their MAC was recorded.
  - Check blocked by a firewall rule of its own for 41 s: `pending`, no process and no container of it, IP, MAC and reservation kept, no other ID; it ran by itself 19 s after the rule was gone (growing pause). `blocked.sh`.
  - Liveness failure of the stateful `m356-new-1` (N1 of M356): one replacement, same ID, IP and node; before this change three in a row.
  - Hard restart of the machine (sysrq, no shutdown): all 8 containers back with the same ID, IP and MAC. `reboot.sh`.
  - Testbed check with a killed agent and two killed containers: PASS (2.3).
  - **Seen, not fixed (for the user):** `cca get instances` shows how the previous container ended (`exit(137)`) while a `pending` instance waits; the true reason is in `cca describe instance`. The same for the waiting reasons of M358 and M360. The troubleshooting page says so.
  - Seen, as M360: during a pause the agent logs the refused start in every cycle, at level ERROR.
- [x] 3.3 `code-reviewer`, round 1 of 95d5f67c, 2026-12-26: **both reviews approve, no Critical, High or Medium finding.** Nothing was changed after them.
  - Correctness: the new tests fail on the base for the stated reasons; `-race` for runtime and agent; the production connect and `ip neigh del` on a real kernel bridge; agent killed during the check and at the task's creation; 12 instances without an answer at once: all get their turn, a new instance is not held up. Codex ran once, its one finding was discarded in the code.
  - Patterns, with data structures and algorithms: no finding.
  - Known limit: starts are serial, a container without an answer costs up to 3 s of the 10 s that failing networks may take per cycle.
- [x] 3.4 Full Deploy Testbed run, started by the user. Verify: run ID and `full run`.
  run `52286042235` on abc7c256 (2026-12-28), run kind `full`, eBPF, no check group skipped, replay 51 passed, 0 failed, 0 skipped.
  `deploy-run:same-id-after-agent-crash` passed: both containers have their MAC address again and answer their node and another container there within its 10 s limit.
  **Not exercised by it:** a check without an answer and a record without a MAC address (cca-iso, 3.2, and unit tests).
  Closed by the user on 2026-12-28 with these limits.
