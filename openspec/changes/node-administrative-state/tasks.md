# Tasks

Approved by the user on 2026-12-26 with all four proposals (design, "Decisions of the user"). Starts after B2 of M368.

## 1. Tests first

- [x] 1.1 The tests of the spec: all 20 named tests exist. Recorded failing on the commit before, per report (`red-before.txt`, `red-part2.txt`, `red-fixes.txt`, `red-d.txt`). Not run there: conversion, terminated machine, autoscaler and group leftovers, the first three because they use new functions. Guards that pass there: agent start of a disabled, draining or new node through `PublishAliveState`, clean-up by the usual rules, per-node instance that fails or whose node dies, the agent's role.
- [x] 1.2 Baseline on cca-iso, 2026-12-26 (build 566d7625b18d; `m356/m370.sh`, logs `m370-*.log`): disabled and rebooted: `alive`. Drained, agent restarted: `alive`, both evicted instances run again, a new one was placed there. Disabled, agent frozen for 45 s: still `disabled`, its instances shown as running. The first reboot run overlapped with another script and was repeated alone.
- [x] 1.3 The check `deploy-run:disabled-node-after-agent-restart`. On cca-iso, with the service name replaced (`m356/m370check.sh`, `m370-check.log`): **fails** with the program before (eb3765d1ca48: no administrative state), passes with this change (5bc2cf81086b). In `cluster_test.sh` it has not run yet.

## 2. Implementation

- [x] 2.1 The new fact, the one rule in `types`, the test that finds other comparisons (D1, D4).
- [x] 2.2 Preconditions in the controller runner; used by the placements (D5). Checked by the main session, 2026-12-26: diff read; `-race` controllers, scheduler, types, store, tenant; the refusal for a first placement, a group, a move and a preemption on real etcd; lint: pass. Per report: 12 refusal cases fail on the base, 14 protections broken one at a time and caught. Open: stopped members of a group, with part 2.
- [x] 2.3 Commands in the API (D6); agent start (D2).
- [x] 2.4 Node-failure, drain, per-node count, storage, cloud and autoscale controllers (D3, D4, D7, D10).
- [x] 2.5 Secret delivery and node reports (D8); output (D11).
- [x] 2.6 Conversion before the controllers start (D9).
- [x] 2.7 Docs: flows, call graphs, etcd-schema, controllers, security-model, config-secrets, cli-reference; website: troubleshooting, upgrading (servers first), reference.

## 3. Verification

- [x] 3.1 Main session, 2026-12-26: part 2 read against every requirement; `-race` controllers, scheduler, types, api, security, cmd, agent; integration, store, tenant, network, cloud; real etcd for conversion, commands and refusals; lint 0: pass. Per report every protection was broken once and caught. Sent back and fixed: group leftovers, commands before the conversion, audit entries, secrets after enabling.
- [x] 3.2 cca-iso, 2026-12-26 (f068b1585472, the secret case after the fix 5bc2cf81086b; scripts and logs `m356/m370*`):

  | Case | Seen |
  |---|---|
  | upgrade with worker-1 disabled, worker-2 drained | both converted and kept, same 10 instances run, nothing new there |
  | agents of both restarted, service scaled up meanwhile | same; new instances only on the control node |
  | both agents frozen for 42 s | `unreachable, disabled` and `unreachable, draining`; stateless replaced elsewhere, stateful waited and came back with the same IP; then `alive, disabled` and `alive, draining` |
  | both machines rebooted | same states, same stateful instances with the same IPs, nothing new |
  | both enabled | drained stateful instances run again; the database on a local volume has its row, IP and MAC |
  | disabled and rebooted, instance with a secret | waits, "node is disabled"; enabled: delivered within about 2 s |
  | disabled, only the agent restarted, instance with a secret | starts again with the secret still in memory on the machine (open question in the design) |
  | per-node service, control node disabled, worker-1 drained | the other nodes' instances never change |
- [ ] 3.3 `code-reviewer` (correctness, then patterns with data structures and algorithms) and `security-audit`. At most two rounds, stopping after each for the user.
- [ ] 3.4 Full Deploy Testbed run, started by the user. Verify: run ID and `full run`.
