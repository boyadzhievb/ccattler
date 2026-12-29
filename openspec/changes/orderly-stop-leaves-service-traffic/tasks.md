# Tasks

Milestone M379. **Proposal approved by the user on 2026-12-29, implementation not authorized yet**; the decisions are at the end of design.md.

## 1. Tests first

- [ ] 1.1 Flows 41 and 47 altered: order of the stop, the correction at the beginning of a cycle, the evicted instance that was started. Verify: read against design D1 to D7; `TestDocCrossCheck*`.
- [ ] 1.2 The Go tests of the three specs, and one for each reader in design D8 that has none. Verify: each test of new behaviour recorded failing on the base commit for its reason; those that describe today's behaviour
  (`never_started`, `TestAdoptedContainersStayInService`, `TestUnreadableContainersChangeNoState`, `TestWarmZeroStillBecomesInactive`, `TestInstancesOfAStoppedAgentAreReplaced`) catch one broken version each.
- [ ] 1.3 The testbed check `deploy-run:agent-restart-traffic` with its self-test. Verify: it FAILS on cca-iso with v1.121.4-beta, leaves nothing behind in either result, and says "not proven" when its situation did not arise.

## 2. Implementation

- [ ] 2.1 D5 and D6: the correction at the beginning of a cycle, evicted instances. Verify: their tests; the tests of M368, M374 and Flow 33 pass unchanged.
- [ ] 2.2 D1 to D4: the stop. Verify: their tests; `TestAgentStopBudgetFitsServiceManager` and `TestShutdownLongerThanTheLeaseIsNotAMachineLoss` pass unchanged.
- [ ] 2.3 D7: warm-zero. Verify: its tests.
- [ ] 2.4 D10: the reason in the events. Verify: its test; the existing tests of the event projector pass unchanged.
- [ ] 2.5 `CALL_GRAPH.md`, `INSTANCE_LIFECYCLE_GRAPH.md`, `design/TESTING.md`, `website/operations/upgrading.md`, the changelog text in the milestone's row. Verify: `TestDocCrossCheck*`, read against the code.

## 3. Verification and closing (main session)

- [ ] 3.1 Lint, `-race` for agent, controllers and cmd/cca, integration; every requirement read against the code; reachable cases the specs missed. Verify: commands and results here.
- [ ] 3.2 cca-iso, old and new build, with the measurement of M379: nftables, iptables, eBPF; restart with and without a running init step; reboot; power loss; `kill -9`; upgrade node by node; a drain during a restart;
  duration of the stop with 100 instances on a node. Verify: failed connections and durations of each run.
  - **Open validation item (user, 2026-12-29):** are 2 s after the endpoints are gone enough for the other nodes? Measured for nftables, iptables and eBPF separately: the time from the last endpoint's removal to the last
    new connection that reached the old container. A data plane that needs longer is reported to the user before anything is changed.
- [ ] 3.3 `code-reviewer` (correctness with one Codex run, then patterns with data structures and algorithms) and `security-audit`. At most two rounds, stopping after each for the user. Verify: every finding recorded here
  as fixed or rejected.
- [ ] 3.4 Pushed by the user; the Test workflow passes. Verify: run ID.
- [ ] 3.5 Full Deploy Testbed run on the same commit, started by the user. Verify: run ID and `full run` in its summary.
