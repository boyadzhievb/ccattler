# Tasks

Approved by the user on 2026-12-26 with all four proposals (design, "Decisions of the user"). Starts after B2 of M368.

## 1. Tests first

- [ ] 1.1 The tests of the spec. Verify: recorded failing on the base commit; guards that pass there are listed.
- [x] 1.2 Baseline on cca-iso, 2026-12-26 (build 566d7625b18d; `m356/m370.sh`, logs `m370-*.log`): disabled and rebooted: `alive`. Drained, agent restarted: `alive`, both evicted instances run again, a new one was placed there. Disabled, agent frozen for 45 s: still `disabled`, its instances shown as running. The first reboot run overlapped with another script and was repeated alone.
- [ ] 1.3 The check `deploy-run:disabled-node-after-agent-restart`. Verify: it fails on cca-iso with the program before this change.

## 2. Implementation

- [ ] 2.1 The new fact, the one rule in `types`, the test that finds other comparisons (D1, D4).
- [x] 2.2 Preconditions in the controller runner; used by the placements (D5). Checked by the main session, 2026-12-26: diff read; `-race` controllers, scheduler, types, store, tenant; the refusal for a first placement, a group, a move and a preemption on real etcd; lint: pass. Per report: 12 refusal cases fail on the base, 14 protections broken one at a time and caught. Open: stopped members of a group, with part 2.
- [ ] 2.3 Commands in the API (D6); agent start (D2).
- [ ] 2.4 Node-failure, drain, per-node count, storage, cloud and autoscale controllers (D3, D4, D7, D10).
- [ ] 2.5 Secret delivery and node reports (D8); output (D11).
- [ ] 2.6 Conversion before the controllers start (D9).
- [ ] 2.7 Docs: flows, call graphs, etcd-schema, controllers, security-model, config-secrets, cli-reference; website: troubleshooting, upgrading (servers first), reference.

## 3. Verification

- [ ] 3.1 Main session: `-race` tests, lint, every requirement read against the code, broken versions fail their tests.
- [ ] 3.2 cca-iso: agent restart, 45 s of silence and full reboot, each disabled and drained, with a stateful instance on a local volume; upgrade with one disabled and one drained node.
- [ ] 3.3 `code-reviewer` (correctness, then patterns with data structures and algorithms) and `security-audit`. At most two rounds, stopping after each for the user.
- [ ] 3.4 Full Deploy Testbed run, started by the user. Verify: run ID and `full run`.
