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
  - **Round 1, 2026-12-26 (616beac7).** Patterns, with data structures and algorithms: **approved**, no finding; cost measured on real etcd with 100 nodes and 1000 instances. Correctness: changes requested; Codex ran once, approved. Security: changes requested. Two findings, both Medium, both confirmed by the main session with the reviewers' probes. **Open, wait for the user.**
  - **F1 (correctness):** an instance in `waiting-for-secrets` on a disabled node is not marked when the node dies (`isActiveInstanceState`, `controllers/helpers.go`), so a stateless one is never replaced, and its whole group waits for the dead node. The filter is older; D8 makes the state permanent on a rebooted disabled node, and the group rule is new. Proposed: node failure marks every placed instance that is neither stopped nor failed. That includes `pulling` and `image-pull-backoff` on a dead node; what a drain does with them stays as it is.
  - **F2 (correctness and SEC-1, the same cause):** a new server converts the node states when it starts, also as a standby. An old server that still leads then sees `alive`: it places instances on the disabled node, ends drains, and old API servers deliver secrets. The other way round, a new server delivers to an old-form disabled node until it is converted. D9 says "each time a server becomes leader". Proposed: convert only on becoming leader; the delivery also refuses the old value `disabled`; the upgrade page says to upgrade the leader last and not to start an old server again. Clusters with one server are not concerned.
  - Not findings, proposed with the fixes: a test for "instances on nodes not counted stop first" (removing it was not caught by the agent tests); the reader test also finds a state passed as an argument, the text `"disabled"` and `HasAdministrativeState`; `security-model.md` says that until M181 etcd itself does not stop a node from writing the fact (older, accepted); refused commands without the right (403) are not in the audit log (older, all routes).
- [x] 3.3a F1, F2 (D12), the two test protections and the documentation fixed; checked by the main session, 2026-12-27: diff read, with the paths of leadership and conversion (older servers are asked before any lease is taken; only the leadership precondition and a node command convert); `-race` controllers, scheduler, types, api, security, cmd, agent; real etcd with real lease expiry; integration, store, tenant, network, cloud; lint: pass. Per report 20 protections broken once, all caught; the reviewers' probes before and after: secret wait on a dead node 0 -> 2 containers on the healthy node, standby beside an old leader changes nothing, the old `disabled` is refused.
  - cca-iso (803d6d20d8c8, `m356/m370r2.sh`): one server upgraded with a disabled node: its own old report does not hold it back, node converted after the leadership, then the controllers start. Disabled, rebooted, waiting for the secret, then silent for 42 s: the stateless instance is replaced on worker-2, the stateful one waits and runs again with its address after `enable-node`.
  - Several servers were tested with two servers on one real etcd in the tests, **not on a cluster** (HA only in its own sessions).
  - `TestScheduledScalingSetsMinimumDuringWindow` failed once at 23:59:19 in the developer's run: a test bug (its window ends at 23:59), filed under "Unscheduled work".
- [ ] 3.3b Round 2 and last, limited to 3.3a.
  - Security, 2026-12-27 (`b14fd04b..d2e0d9c9`): no Critical, High or Medium; round 1's SEC-1 closed for the documented order. **SEC-2, Low, confirmed by the main session in the code, OPEN, waits for the user:** `checkDeliveryNode` (`security/secret_delivery.go`) reads the administrative state before the observed one; a conversion committed between the two reads lets a disabled node get its secrets once. Fix: read the observed state first, with a test for the order.
  - Upgrade page, OPEN, waits for the user: an old server that was cut off for over 30 s and returns has to be stopped or upgraded at once; do not reboot disabled nodes or restart their agents until every server is upgraded; an `--api-only` and a `--controllers-only` server on one host need different `--node-id`s; "Rolling back" still says that state in etcd is not version-dependent.
  - Correctness, finished 2026-12-27 (first run stopped at the user's request, same round): **approve**, no Critical, High or Medium; Codex had approved too. On d2e0d9c9 the reviewer ran `go test -race` on controllers, security, types, scheduler, api, cmd/cca and agent, and the two conversion tests on real etcd 3.5.16 (`-count=3`): pass. On b14fd04b the F1 tests and `TestOldDisabledValueGetsNoSecrets` fail as intended; the older-server tests do not compile there and fail on behaviour with test-only shims; `TestAPIAndControllerRolesReadServerReports` can only be shown as a compile failure. The main session read the leadership, conversion and 409 paths again and agrees.
  - Limits: several servers were not tested on a cluster. `TestDisabledNodeReusesOnlyHeldSecrets` and `TestReaderCheckSeesEveryForm` pass on the base and were not mutation-checked.
- [ ] 3.4 Full Deploy Testbed run, started by the user. Verify: run ID and `full run`.
