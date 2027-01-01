# Tasks

Milestone M384. **Proposal and implementation approved by the user on 2027-01-01**; the decisions are at the end of design.md. No push is approved.

## 1. Tests first

- [ ] 1.1 The altered flow: `design/runtime-invariant-flows.md`, section 7. Verify: read against design D1 and D2; `TestDocCrossCheck*` pass.
- [ ] 1.2 The Go tests named in the specs. Verify: each recorded failing on the base commit for its reason. The cases of `TestInstanceReachesItselfThroughItsService` are run on a machine with `br_netfilter` loaded; a skip is not a result.
- [ ] 1.3 The testbed check `deploy-run:service-reaches-itself` with its self-test: an instance of a service with several instances calls the service address until all have answered, then `127.0.0.1` and its own IP. Verify: it FAILS on
  cca-iso with the build before this change, for eBPF, nftables and iptables each, and names which instance did not answer.
- [ ] 1.4 The nerdctl runtime: whether `lo` is up and hairpin mode is on in its containers today. Verify: the result here. If one is missing, stop and ask the user.

## 2. Implementation

- [ ] 2.1 D1: `lo` up while the namespace is made. Verify: `TestNewNamespaceHasLoopbackUp`, `TestLoopbackFailureFailsTheStart`; M360's and M374's namespace tests pass unchanged.
- [ ] 2.2 D2: `hairpinMode`. Verify: `TestContainerNetworkConfigurationHasHairpin`, `TestBridgePortsReturnTraffic`, `TestInstanceReachesItselfThroughItsService/*`; `TestNetworkPluginContract` passes with its own configuration brought in line.
- [ ] 2.3 `NETWORK_GRAPH.md`, `networking.md`, `TESTING.md` (the new check) and the changelog text in the milestone's row, which names `127.0.0.1`. Verify: `TestDocCrossCheck*`, read against the code.

## 3. Proof

- [ ] 3.1 Lint, `go test -count=1 ./...` and `-race`. Verify: commands and results here.
- [ ] 3.2 On cca-iso, for eBPF, nftables and iptables each: the check passes; the source address seen on a call from itself; the same after a restart under the same ID; `deploy-run:extra-node-address` with a `whoami` instance as its client.
  Verify: outputs here.
- [ ] 3.3 Main-session verification, then the independent reviews: correctness (`code-reviewer`), security (`security-audit`, a change to the container network) and patterns. Verify: each finding recorded as fixed or rejected.
- [ ] 3.4 Pushed by the user; the Test workflow and E2E pass. Verify: run IDs.
- [ ] 3.5 Full Deploy Testbed run on M384's commit. Verify: run ID, `full run` in its summary, `deploy-run:service-reaches-itself` passed.

## Workflow follow-up

- Validated on 2027-01-01 with `openspec validate container-reaches-itself --strict` (CLI 2.0.0): valid. Repeat it after any change to the specs.
- Release and archive with the user, specs synced.
