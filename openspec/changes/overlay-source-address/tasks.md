# Tasks

Milestone M375. **Not approved for implementation**; the user's decisions of 2026-12-29 are recorded at the end of design.md.

## 1. Tests first

- [ ] 1.1 Flow 7 altered: the tunnel address, its order with the routes and with nerdctl's network. Verify: read against design D1 to D4; `TestDocCrossCheck*`.
- [ ] 1.2 The Go tests of the spec, with two nodes in network namespaces and the real tools where the scenario is about answers. Verify: each test of new behaviour recorded failing on the base commit for its reason;
  `TestTunnelAddressIsLeftAlone` and the case without an extra address catch one broken version each. Where no unprivileged namespace exists they are skipped, and the closing note says so.
- [ ] 1.3 The testbed check `deploy-run:extra-node-address` with its self-test. Verify: it FAILS on cca-iso with v1.121.3-beta, and leaves no address behind in either result.

## 2. Implementation

- [ ] 2.1 D1 to D3. Verify: `TestOverlay*`, `TestTunnelAddress*`; the existing tests of the network pass unchanged.
- [ ] 2.2 D4. Verify: `TestContainerNetwork*`, `TestLeftTunnelAddressDoesNotBlockContainerNetwork`.
- [ ] 2.3 `NETWORK_GRAPH.md` (section 7 and the packet matrix), `CALL_GRAPH.md`; `design/networking.md` corrected where it names the interface's address, the gateway and who allocates subnets; `design/TESTING.md`;
  `website/operations/upgrading.md` and `troubleshooting.md`; the changelog text in the milestone's row. Verify: `TestDocCrossCheck*`, read against the code.

## 3. Verification and closing (main session)

- [ ] 3.1 Lint, `-race` for agent, runtime and network, integration; every requirement read against the code; reachable cases the spec missed. Verify: commands and results here.
- [ ] 3.2 cca-iso, old and new build, with nftables, iptables and eBPF: extra address on `lo` and on an earlier card, the four connections; ufw active on one node; an upgrade node by node and one `kill -9` under
  constant requests between nodes. Verify: answers, client addresses and interruptions of each run.
- [ ] 3.3 cca-iso, a node with the nerdctl runtime and without its network: the first instance starts; the same without D4 fails, so that the check is known to catch it. Verify: output here.
- [ ] 3.4 `code-reviewer` (correctness with one Codex run, then patterns with data structures and algorithms) and `security-audit`. At most two rounds, stopping after each for the user. Verify: every finding
  recorded here as fixed or rejected.
- [ ] 3.5 Pushed by the user; the Test workflow passes. Verify: run ID.
- [ ] 3.6 Full Deploy Testbed run on the same commit, started by the user. Verify: run ID and `full run` in its summary.
