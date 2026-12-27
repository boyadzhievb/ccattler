# Tasks

Milestone M372. **Approved by the user on 2026-12-27** with two decisions (design, "Decisions of the user"). Kept separate from M370. Local commits only, no push, no D9.

## 1. Tests first

- [ ] 1.1 The Go tests of the spec, in `agent/`. Verify: each test of new behaviour is recorded failing on the base commit for its stated reason. Tests of behaviour that already holds (`TestNetworkPassWritesNoFacts`, `TestNetworkPassesNeverOverlap`, `TestEarlyNetworkKeepsVolumeOwnership`) are named as such, and each is shown to catch one deliberately broken version.
- [ ] 1.2 The testbed check `deploy-run:network-before-init` in the node-failure group, with its self-test. Verify: it FAILS on cca-iso with the build before this change.

## 2. Implementation

- [ ] 2.1 D1 and D2. Verify: `TestServiceAddressesWhileInitStepIsHeld`, `TestServiceAddressesFollowChangesWhileInitStepIsHeld/*`.
- [ ] 2.1b D3. Verify: `TestInitStepWaitsForNetworkSetup`, `TestSlowNetworkHoldsOnlyInitSteps/*`, `TestInitStepRunsOnceNetworkIsReady`, `TestFinishedInitStepsNeedNoNetwork`, `TestUnusablePeerDoesNotHoldInitSteps/*`, `TestLaterNetworkFailureHoldsNothing`.
- [ ] 2.2 D4. Verify: `TestNoNetworkPassAfterStop/*` with `-race`.
- [ ] 2.3 Flow 13, `CALL_GRAPH.md`, `NETWORK_GRAPH.md`, `DATA_PLANE_GRAPH.md` and `EXTENSIBILITY_GRAPH.md` (start order), `design/TESTING.md` (the new check), and for users `website/operations/troubleshooting.md` (the waiting reason and what to do; the limit of D5) and `upgrading.md` (changed behaviour). Verify: `TestDocCrossCheck*`, read against the code.

## 3. Verification and closing (main session)

- [ ] 3.1 Lint, `-race` for agent, network, runtime and cmd, all tests of M358, M360, M367 and M370 unchanged, every requirement read against the code.
- [ ] 3.2 cca-iso, old build and new build with the same script and a held init step: agent restart, `kill -9` of the agent, full reboot of one node; and a network setup that is kept failing for longer than 10 s, then repaired. Measured each time: when the VXLAN interface, the first service address and a container on another node answer. Also compared: IDs, IP and MAC addresses, volume claims.
- [ ] 3.3 `code-reviewer` (correctness, then patterns with data structures and algorithms) and `security-audit`. At most two rounds, stopping after each for the user.
- [ ] 3.4 Full Deploy Testbed run, started by the user, with the adversarial replay. Verify: run ID and `full run`. Run 52096075868 (2026-12-27) is **incomplete** and closes nothing; passing CI and E2E runs do not replace it.
