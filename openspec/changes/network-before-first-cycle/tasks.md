# Tasks

Milestone M372. **Approved by the user on 2026-12-27** with two decisions (design, "Decisions of the user"). Kept separate from M370. Local commits only, no push, no D9.

## 1. Tests first

- [x] 1.1 The Go tests of the spec, in `agent/`. Verify: each test of new behaviour is recorded failing on the base commit for its stated reason. Tests of behaviour that already holds (`TestNetworkPassWritesNoFacts`, `TestNetworkPassesNeverOverlap`, `TestEarlyNetworkKeepsVolumeOwnership`) are named as such, and each is shown to catch one deliberately broken version.
  - 2026-12-27: every test of new behaviour fails on the base commit for its reason. `TestNetworkPassesNeverOverlap` fails there too, because no pass runs during a held cycle. Six broken versions were each caught. A race in one new test (a reason read before the first failure was recorded) was reproduced under CPU load and fixed; 36 rounds under the same load pass.
- [x] 1.2 The testbed check `deploy-run:network-before-init` in the node-failure group, with its self-test. Verify: it FAILS on cca-iso with the build before this change.
  - cca-iso, build from before M372 (0240d873e104): fails; the answers come only after the init step has ended.

## 2. Implementation

- [x] 2.1 D1 and D2. Verify: `TestServiceAddressesWhileInitStepIsHeld`, `TestServiceAddressesFollowChangesWhileInitStepIsHeld/*`.
  - tests pass with `-race`.
- [x] 2.1b D3. Verify: `TestInitStepWaitsForNetworkSetup`, `TestSlowNetworkHoldsOnlyInitSteps/*`, `TestInitStepRunsOnceNetworkIsReady`, `TestFinishedInitStepsNeedNoNetwork`, `TestUnusablePeerDoesNotHoldInitSteps/*`, `TestLaterNetworkFailureHoldsNothing`.
  - tests pass with `-race`. Main-session finding, fixed: facts from before the restart (`init_progress`, step state) hid the network reason in `cca get instances`; they are now cleared once.
- [x] 2.1c Decision 3: firewall failures of both backends count. Verify: `TestFirewallFailureIsFailedSetup/*`, `TestUnselectedFirewallBackendIsNoFailure/*`; the first fails before the change, the second guards behaviour that already held; on cca-iso with nftables and with iptables, a failing command holds the init step, and it runs after the repair.
  - the provider tests fail on the old providers. Of the two agent cases only nftables does (by its reason text); that iptables failure was returned before too. cca-iso, build 68b32b73604b, real commands failing for 20 s: nftables and iptables each hold the init step, another instance keeps running, the step starts 2 to 3 s after the repair.
- [x] 2.1d Decision 4: the testbed check. Verify: it fails with the old build and passes with the new one on cca-iso.
  - cca-iso: fails with the old build, passes with 68b32b73604b (network after 8 s, again while the step ran). A timeout during a running init step fails the check, also when the network answers later (user decision 2026-12-27: strict 15 s, never turned into a pass), because the old build would pass otherwise.
- [x] 2.2 D4. Verify: `TestNoNetworkPassAfterStop/*` with `-race`.
  - tests pass with `-race`; also an interrupted pass no longer leaves the VXLAN interface behind.
- [x] 2.3 Flow 13, `CALL_GRAPH.md`, `NETWORK_GRAPH.md`, `DATA_PLANE_GRAPH.md` and `EXTENSIBILITY_GRAPH.md` (start order), `design/TESTING.md` (the new check), and for users `website/operations/troubleshooting.md` (the waiting reason and what to do; the limit of D5) and `upgrading.md` (changed behaviour). Verify: `TestDocCrossCheck*`, read against the code.
  - `TestDocCrossCheck*` pass.

## 3. Verification and closing (main session)

- [x] 3.1 Lint, `-race` for agent, network, runtime and cmd, all tests of M358, M360, M367 and M370 unchanged, every requirement read against the code.
  - 2026-12-27, final code: `go test -race -count=1` of agent, network, runtime and cmd, and the whole integration package pass; lint, gofmt and `go vet -tags ebpf` clean. controllers, api, types, store and security passed with `-race` before decision 3, which does not touch them. An earlier full run had two failures, both test bugs (milestones.md, unscheduled). Main-session findings, all fixed: leftover init facts hid the reason; an interrupted pass left the VXLAN interface; three firewall failures a plain "return the error" would have missed (decision 3).
- [x] 3.2 cca-iso, old build and new build with the same script and a held init step: agent restart, `kill -9` of the agent, full reboot of one node; and a network setup that is kept failing for longer than 10 s, then repaired. Measured each time: when the VXLAN interface, the first service address and a container on another node answer. Also compared: IDs, IP and MAC addresses, volume claims.
  - 2026-12-27, one init step held on worker-1, time without the network. Old build: agent restart 34 s (nftables), 33 s (eBPF); hard reboot at least 36 s after boot; `kill -9` no outage. M372: restart 2 to 4 s (nftables), under 3 s (eBPF); hard reboot about 2 s (both); `kill -9` no outage. Setup failing for 20 s: the old build ran the init step, M372 did not. IDs, IP and MAC addresses and volumes the same before and after. The eBPF and `kill -9` runs used e643de380685, from before decision 3, which changes neither the eBPF provider nor the start order. Two kernel crashes of the VM are recorded apart (`design/plans/kernel-crashes-cca-iso.md`); runs on a crashed machine were repeated. An Airflow init step hung meanwhile: M355, not touched here.
- [ ] 3.3 `code-reviewer` (correctness, then patterns with data structures and algorithms) and `security-audit`. At most two rounds, stopping after each for the user.
  - **Round 1, 2026-12-27, on 5698df19.** Patterns (anti-patterns, design patterns, data structures and algorithms): approved, no finding. Correctness (with one Codex run, its one finding discarded) and security: changes requested. Every finding was reproduced by the main session with real tools in a network namespace. User decision 2026-12-27: F1, F3 and F4 are fixed here (old chains cleaned up without touching unrelated rules; exact chain names with tests for `shop`, `shop-01`, `shop-02` and 20 services; peers without an IPv4 address skipped); F2 is fixed first in M213, not by skipping addresses; the readiness rule stays strict.
  - F1 (High, correctness and security): the iptables chain name `CCA_SVC_` + service name may have 28 characters, a service name 63. A service with a name from 21 characters on, or a sticky gate route from 22 on, fails every pass, so no init step runs on that node after an agent start. iptables and shadow backends only. Before M372 only that service's address was missing.
  - F2 (High, security, same effect): the address allocator (M213, open) counts up without a bound; from the 256th on `ip addr add` refuses the address and every pass fails, with nftables and with iptables.
  - F3 (Medium, correctness): `removeJumpRuleFromMainChain` matches part of a name, so removing `shop` also removes the jump rules of `shop-01`, ... Older bug, but the next pass repaired it; since decision 3 a chain that is not removed is tried again, so with 20 or more such services their addresses stay away.
  - F4 (Medium, correctness): a peer with an IPv6 advertise address passes `net.ParseIP` and fails the `bridge fdb` commands on all other nodes in every pass, against the scenario "One known node cannot be used".
  - Documentation, no finding: outdated line numbers and callers in `NETWORK_GRAPH.md`, `DATA_PLANE_GRAPH.md`, `CALL_GRAPH.md`.
  - **Fixes of round 1, 2026-12-27** (tests written first; each failed on 67961fec for its stated reason):
    - F1: `TestIptablesLongAndSimilarNames` (flushing the over-long chain fails), `TestIptablesUpgradeReplacesEarlierChains` (old chains and jumps stay), `TestIptablesUpgradeKeepsAnEarlierChainWithoutReplacement`, `TestIptablesReferencedEarlierChain`, `TestIptablesCleanupRemovesEarlierChains` (old chains stay, passes report no failure), `TestLongNameAndIPv6PeerDoNotHoldInitSteps` (real ip, bridge and iptables in a namespace: `chain name ... too long`, the instance waits; skipped where no unprivileged namespace exists). `TestNftablesLongNames` passed before: nftables was not affected.
    - F3: `TestIptablesJumpRemovalMatchesTheExactChain` (all three jumps removed), `TestIptablesRemovedServiceKeepsTheOthers/*` (shop-01 and shop-02 lose their jumps; with 20 others also `remain after 20 removals`).
    - F4: `TestUnusablePeerWithoutIPv4IsSkipped` (commands run for the IPv6 peer), `TestUnusableOwnAddressStaysAFailure`; in the namespace test `Address family not supported by protocol`.
    - F2: fixed by M213 (change `vip-pool-allocation`).
- [ ] 3.4 Full Deploy Testbed run, started by the user, with the adversarial replay. Verify: run ID and `full run`. Run 52096075868 (2026-12-27) is **incomplete** and closes nothing; passing CI and E2E runs do not replace it.
