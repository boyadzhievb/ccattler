# Tasks

Milestone M375. **Approved for implementation by the user on 2026-12-29**; the user's decisions of 2026-12-29 are recorded at the end of design.md.

## 1. Tests first

- [x] 1.1 Flow 7 altered: the tunnel address, its order with the routes and with nerdctl's network. Verify: read against design D1 to D4; `TestDocCrossCheck*`.
  - Evidence (2026-12-29): Flow 7 has the address, the order in a pass and the nerdctl order, read against D1 to D4; `go test ./integration/ -run TestDocCrossCheck` ok.
- [x] 1.2 The Go tests of the spec, with two nodes in network namespaces and the real tools where the scenario is about answers. Verify: each test of new behaviour recorded failing on the base commit for its reason;
  `TestTunnelAddressIsLeftAlone` and the case without an extra address catch one broken version each. Where no unprivileged namespace exists they are skipped, and the closing note says so.
  - Evidence (2026-12-29), base a3468910 without any change to product code, `go test -v ./agent/ -run 'TestOverlay|TestTunnelAddress|TestContainerNetwork|TestLeftTunnel' -count=1`, exit 1:
    - `TestOverlayAnswersWithExtraAddress/{loopback,earlier_card}/{nftables,iptables}`: all four connections `no answer`; `peer_without_address/*`: `to the node with the version before: no answer`.
    - `TestOverlaySourceIsTunnelAddress/*`: `the container saw "192.168.50.1", want 10.100.1.0`.
    - `TestTunnelAddressIsRestored` and `FollowsSubnet`: `want only inet 10.100.1.0/32`; `FailureIsFailedSetup`: `error = <nil>, want the failure to set the address`.
    - `TestContainerNetworkExistsBeforeTunnelAddress`: `timed out waiting for: the network, the tunnel address and the running instance`; `IsRetried...`: `error = <nil>, want nerdctl's`; `TestLeftTunnelAddress...`: `the network was not created`; `...HangDoesNotHoldThePass`: `error = <nil>`.
    - Passed on the base, as expected: `TestOverlayAnswersWithExtraAddress/none/*`, `TestTunnelAddressIsLeftAlone`.
  - Broken versions, each restored afterwards: address rewritten on every pass -> `a pass with nothing to do ran: ip addr replace ...`; `10.100.0.0/32` as the address -> `none`: `no answer`; old address removed first -> `FollowsSubnet`: `routes were lost on the way` (`routes 0`).
  - Changed after the base run, none weaker: the test runtime's `EnsureContainerNetwork` calls the method directly (it went through an inline interface only to compile on the base); two `//nolint:gosec` comments. `runInPrivateNetwork` (existing helper) now accepts subtest names.
  - After the implementation: all pass, `-count=3`, no skip on this workstation. Where no unprivileged namespace or a tool is missing they skip; Ubuntu 24.04, as on GitHub's runners, restricts such namespaces by default.
- [x] 1.3 The testbed check `deploy-run:extra-node-address` with its self-test. Verify: it FAILS on cca-iso with v1.121.3-beta, and leaves no address behind in either result.
  - Written (2026-12-29): `test/e2e/extra_address_checks.sh`, Step 5.11d of `cluster_test.sh`, removal also in its exit handler. `extra_address_checks_selftest.sh`: 20 PASS; without the exit handler the interrupted case fails. `shellcheck` on the check: clean. Rehearsal on two simulated nodes (real `ip`, `nft`, `curl`): without the tunnel address FAILED with all four `no answer`, with it PASS, no address left either time.
  - Main session, 2026-12-29, cca-iso, one data plane per node: v1.121.3-beta FAILED on nftables, iptables and eBPF, all four connections `no answer`; this build PASS on all three. `lo` had only `127.0.0.1/8` after every run. Scripts and output: `~/ccattler-handoff/m375-2026-12-29/cca-iso/`.

## 2. Implementation

- [x] 2.1 D1 to D3. Verify: `TestOverlay*`, `TestTunnelAddress*`; the existing tests of the network pass unchanged.
  - Evidence (2026-12-29): `agent/vxlan_address.go`, `agent/vxlan.go`; `go test ./...` exit 0, `go test -race -count=1 ./agent/ ./runtime/ ./network/` ok, existing tests of the network pass unchanged.
- [x] 2.2 D4. Verify: `TestContainerNetwork*`, `TestLeftTunnelAddressDoesNotBlockContainerNetwork`.
  - Evidence (2026-12-29): `runtime.ContainerNetworkCreator`, implemented by the nerdctl runtime only, wired in `Agent.SetVXLANReconciler`; the three tests named pass, and `TestContainerNetworkHangDoesNotHoldThePass`. Real nerdctl not run (3.3).
- [x] 2.3 `NETWORK_GRAPH.md` (section 7 and the packet matrix), `CALL_GRAPH.md`; `design/networking.md` corrected where it names the interface's address, the gateway and who allocates subnets; `design/TESTING.md`;
  `website/operations/upgrading.md` and `troubleshooting.md`; the changelog text in the milestone's row. Verify: `TestDocCrossCheck*`, read against the code.
  - Evidence (2026-12-29): the documents named, read against the code; `go test ./integration/ -run 'TestDocCrossCheck|TestE2E'` ok; `golangci-lint run` 0 issues; `go vet ./...` and `gofmt` clean; `openspec validate overlay-source-address --strict` valid.

## 3. Verification and closing (main session)

- [x] 3.1 Lint, `-race` for agent, runtime and network, integration; every requirement read against the code; reachable cases the spec missed. Verify: commands and results here.
  - 2026-12-29, on the working tree over a3468910, run by the main session: `go test -count=1 ./...` exit 0; `-race` agent, runtime, network ok; `golangci-lint run` 0 issues; `gofmt`, `go vet` clean; self-test all passed; the new Go tests 0 skips on this workstation.
  - Every requirement read against the code: no deviation. Checked beyond the spec: compiled network policies match container addresses only; the eBPF source rewriting works on the physical card, `detectPhysicalInterfaceForNodeIP` looks for the node address; the subnet is known before the first pass and passes do not overlap.
  - Known limits: "No container SHALL be given that address" rests on host-local and nerdctl, no test; while nerdctl hangs and its network does not exist yet, each network pass takes up to 10 s; the testbed check does not fit nerdctl nodes.
- [x] 3.2 cca-iso, old and new build, with nftables, iptables and eBPF: extra address on `lo` and on an earlier card, the four connections; ufw active on one node; an upgrade node by node and one `kill -9` under
  constant requests between nodes. Verify: answers, client addresses and interruptions of each run.
  - 2026-12-29, cca-iso. Extra address on `lo`: task 1.3. Another card registered before the node's own, `cca0` made after it as at a boot: v1.121.3-beta no answer on all four, this build four answers, client `10.71.223.0` (nftables only; iptables by the Go test). A first attempt with the old `cca0` still in front proved nothing and was repeated.
  - ufw active with the rules `setup.sh` prints: check PASS, a container on that node answers another node. A first attempt failed because its remote container was being removed by the nerdctl test at that moment; repeated alone.
  - Upgrade node by node under constant requests: gaps per restart 3.2 to 6.4 s, in the old-to-old restart 4.3 to 6.3 s (the instances restart with the agent); clients change from the node's to the tunnel address; mixed versions answer.
  - `kill -9` of each agent: 0 failed direct requests, 0 broken open connections. The service address on the eBPF node failed for 6.4 s, the same 6.4 s with v1.121.3-beta: older than this change.
- [x] 3.3 cca-iso, a node with the nerdctl runtime and without its network: the first instance starts; the same without D4 fails, so that the check is known to catch it. Verify: output here.
  - 2026-12-29, worker-1 with nerdctl 2.4.5, no `cca-net`, no bridge. Without D4 (this build less its wiring): `creating nerdctl network cca-net` fails, 0 containers. With D4: network created, address set, 7 containers up. Address left by a killed agent and the network removed: the same, 7 up.
- [x] 3.4 `code-reviewer` (correctness with one Codex run, then patterns with data structures and algorithms) and `security-audit`. At most two rounds, stopping after each for the user. Verify: every finding
  recorded here as fixed or rejected.
  - **Round 1 (2026-12-29), working tree over a3468910: no finding admitted.** `code-reviewer` correctness: APPROVE; on the base 9 of the 10 new tests fail for the recorded reasons, `TestTunnelAddressIsLeftAlone` passes as expected.
    `security-audit`: no findings; a container can no longer send into the overlay with the node's `.0` as its source (3 of 3 packets before, 0 of 3 now). Patterns, GoF, data structures and algorithms: APPROVE.
  - Codex (High): a `Start` beside the first pass can meet the leftover address before it is removed. **Reviewed and rejected** by the reviewer and the main session, confirmed by the user on 2026-12-29: such a start fails and is retried,
    and the network pass, which runs every second, removes the address and creates the network itself, whoever comes first. Evidence: `runtime/container.go` (`ensureNetworkExists`), and real nerdctl on cca-iso recovered
    from exactly this state, 7 containers up (3.3).
  - `startOverlayNamespace` nearly copies `startInNamespace`, about 22 lines of test setup: **accepted by the user on 2026-12-29** as a narrow exception, recorded in M375's section of `milestones.md`.
  - No second round (user, 2026-12-29): three approvals and nothing to fix.
- [x] 3.5 Pushed by the user; the Test workflow passes. Verify: run ID.
  - ecdded5c: Test 52538242804 and E2E 52538242619 passed, E2E with `PASS (deploy-run:extra-node-address)` on nftables. Repeated on the commit with 3.7.
  - **9c6fc400: Test 52557262337 passed**; E2E 52557262334 passed with `PASS (deploy-run:extra-node-address)` on nftables; CodeQL 52557262289, Trivy 52557262221, Pages 52557262329 passed.
- [x] 3.6 Full Deploy Testbed run on the same commit, started by the user. Verify: run ID and `full run` in its summary.
  - ecdded5c: run 52538289649 (eBPF) **failed** on `deploy-run:extra-node-address`, `container, direct: no answer; container, service address: no answer`; replay skipped, so it is no full run. Classified as a bug of the check: 3.7.
  - **9c6fc400: full run 52557333862 passed** (`run_kind=full`, eBPF, default workloads, no check group skipped, replay 51 passed, 0 failed, 0 skipped), with `PASS (deploy-run:extra-node-address)`.
- [x] 3.7 The testbed check asks from a container that exists (approved by the user on 2026-12-29; no product code changed). Verify: the self-test case fails with the check of ecdded5c; both versions on cca-iso in the state of the failed run.
  - Cause: the check took the first instance that the status calls `running`. `deploy-run:network-before-init` before it had restarted worker-1's agent, whose 75 s init step held up the other starts, so `c4fa9a9377` had no container until 14:21:21; the check ran at 14:20:28. From an existing container both connections were answered on the same machines (without the extra address).
  - Now the node is asked which instance has a network namespace with its address; none is `not proven`, a failure. Self-test: the three new cases fail with the check of ecdded5c (`got '0', want 'a'`), all 23 pass now; `shellcheck` clean.
  - cca-iso, worker-1 with eBPF, agent restarted while an init step ran: the check of ecdded5c FAILED with the message of the testbed run, the fixed one PASS from an existing container, in the same state; no address left. Two earlier attempts did not produce the state (completed init steps are not run again after a restart) and prove nothing. Output: `~/ccattler-handoff/m375-2026-12-29/check-fix/`.
  - The outdated status itself is a product bug outside this change: M379.

Known limits at the closing (2026-12-29):

- The client address that containers see changed from the node's own to its tunnel address (accepted by the user; changelog and upgrade guide).
- The service address on an eBPF node fails for about 6 s after its agent is killed, the same with v1.121.3-beta. Not filed.
- The testbed check does not cover nerdctl nodes; nerdctl was tested by hand on cca-iso (3.3).
- That no container is given the tunnel address rests on host-local and nerdctl; no test holds it.
- While nerdctl hangs and its network does not exist yet, each network pass takes up to 10 s.
- Where no unprivileged namespace exists, the two-node Go tests are skipped; whether GitHub's runners skip them is not visible in the log.
