# Tasks

Milestone M384. **Proposal and implementation approved by the user on 2027-01-01**; the decisions are at the end of design.md. No push is approved.

## 1. Tests first

- [x] 1.1 The altered flow: `design/runtime-invariant-flows.md`, section 7. Verify: read against design D1 and D2; `TestDocCrossCheck*` pass.
  - 2027-01-01: section 7 says what every container namespace has (D1, D2). `go test -count=1 ./...` includes `TestDocCrossCheck*`: passed.
- [x] 1.2 The Go tests named in the specs. Verify: each recorded failing on the base commit for its reason. The cases of `TestInstanceReachesItselfThroughItsService` are run on a machine with `br_netfilter` loaded; a skip is not a result.
  - 2027-01-01, d5560, on ecc8c7dd code plus the tests only: `TestNewNamespaceHasLoopbackUp` failed (`lo: <LOOPBACK> ... state DOWN`, no 127.0.0.1); `TestLoopbackFailureFailsTheStart` failed (`start: <nil>`, the namespace file left and mounted); `TestContainerNetworkConfigurationHasHairpin` failed (`hairpinMode = <nil>`); `TestInstanceReachesItselfThroughItsService`: `/nftables`, `/iptables` failed (`call 1 ...: no answer`), `/nftables_udp`, `/iptables_udp` failed (`received 0 of the datagrams`). br_netfilter loaded.
  - The loopback failure is real, not a seam: a seccomp filter refuses `SIOCSIFFLAGS` in the test process.
  - Skips proven visible: with the setting path pointed at a missing file all four cases showed `--- SKIP` by name. This needed a fix in `runtime/egresstest` `RunInPrivateNetwork`, which counted a skipped subtest as passed.
  - Main session, as root on cca-iso-worker-2, base code ecc8c7dd with the new tests: `TestBridgePortsReturnTraffic` FAILED (`hairpin mode of port vethcb58599b is "0"`), and so did `TestNewNamespaceHasLoopbackUp` and all four cases of `TestInstanceReachesItselfThroughItsService` (`~/ccattler-handoff/m384-2027-01-01/iso-root-base.txt`).
- [x] 1.3 The testbed check `deploy-run:service-reaches-itself` with its self-test: an instance of a service with several instances calls the service address until all have answered, then `127.0.0.1` and its own IP. Verify: it FAILS on
  cca-iso with the build before this change, for eBPF, nftables and iptables each, and names which instance did not answer.
  - 2027-01-01: written: `test/e2e/service_reaches_itself_checks.sh`, its self-test (16 cases, passed), `TestE2EServiceReachesItselfJudgementReadsTheEvidence` (passed), Step 5.11d2 in `cluster_test.sh` (`node-failure`). `extra_address_check_local` takes an optional service name; its self-test passed.
  - Main session, cca-iso, build 4df2444c8c21 (before the change), service `m370pn`, one instance per node: FAILED on all three for the right reason, only the calling instance missing: eBPF 19, nftables 21, iptables 23 of 60 calls without an answer, and no answer on `127.0.0.1` and the own IP (`iso-check-old.txt`).
  - A first run is not counted (`iso-check-old-INVALID-wrong-address.txt`): the check took its instances from the named service but the address always from `whoami`. Found by the main session; fixed in the check by lead-developer.
- [x] 1.4 The nerdctl runtime: whether `lo` is up and hairpin mode is on in its containers today. Verify: the result here. If one is missing, stop and ask the user.
  - 2027-01-01, cca-iso-worker-1, nerdctl 2.4.5, a throwaway network and container: `lo` is up, hairpin mode is 1, `127.0.0.1` and the own IP answer. Nothing is missing, no change needed (`nerd384.out`).

## 2. Implementation

- [x] 2.1 D1: `lo` up while the namespace is made. Verify: `TestNewNamespaceHasLoopbackUp`, `TestLoopbackFailureFailsTheStart`; M360's and M374's namespace tests pass unchanged.
  - 2027-01-01: `bringUpLoopback` in `runtime/containerd_netns_linux.go`. Both tests pass; the other namespace and network tests pass unchanged in `go test ./runtime`. `TestNamespaceIsNeverCreatedOnMainThread` is skipped here (needs root). `network_netns_linux_test.go` got one new role in `TestMain`, no test changed.
- [x] 2.2 D2: `hairpinMode`. Verify: `TestContainerNetworkConfigurationHasHairpin`, `TestBridgePortsReturnTraffic`, `TestInstanceReachesItselfThroughItsService/*`; `TestNetworkPluginContract` passes with its own configuration brought in line.
  - 2027-01-01: `hairpinMode` set in `buildCNIConflist`; `TestContainerNetworkConfigurationHasHairpin`, the four `TestInstanceReachesItselfThroughItsService` cases and `TestNetworkPluginContract/fake*` pass. The contract test now derives its configuration from `buildCNIConflist` (bridge plugin only, on its own bridge).
  - Main session, as root on cca-iso-ctrl with the change: `TestBridgePortsReturnTraffic` (link-local address valid), `TestNetworkPluginContract/real`, `/real-without-iptables`, `TestNamespaceIsNeverCreatedOnMainThread`, `TestNewNamespaceHasLoopbackUp` and the four own-call cases PASS (`iso-root-new.txt`).
- [x] 2.3 `NETWORK_GRAPH.md`, `networking.md`, `TESTING.md` (the new check) and the changelog text in the milestone's row, which names `127.0.0.1`. Verify: `TestDocCrossCheck*`, read against the code.
  - 2027-01-01: `NETWORK_GRAPH.md`, `networking.md`, `TESTING.md` and the M384 index row in `milestones.md` updated. `TestDocCrossCheck*` passed.

## 3. Proof

- [x] 3.1 Lint, `go test -count=1 ./...` and `-race`. Verify: commands and results here.
  - 2027-01-01, d5560. `gofmt -l .`: nothing. `golangci-lint run ./...`: 0 issues. `shellcheck -x` (from test/e2e) on both new scripts and both extra-address scripts: clean; `cluster_test.sh` differs from the base only by one more SC1091 note for the new source line. `go vet -tags ebpf ./runtime ./network`, `GOOS=darwin go build ./runtime ./network`, `GOOS=darwin go vet ./network`: ok. `GOOS=darwin go vet ./runtime` fails on the base commit too (`exec_termination_descriptor_test.go`, Linux-only names).
  - `go test -count=1 ./...`: one failure, the known test bug `network` `TestServiceChangesUnderTraffic/nftables` (`cannot assign requested address`). All other packages ok.
  - `go test -race -count=1 ./runtime ./runtime/egresstest ./integration`: `runtime` ok; `integration` failed `TestNetworkPartition_EndpointStaleness` (`timed out waiting for: endpoints created`). The same command on an exported copy of ecc8c7dd failed the same test with the same message, and two more (`TestNodeFailureUpdatesNetworking`, `TestControlPlaneRestart_NoDataLoss`). Alone, `go test -race ./integration` passed on this tree and on the base. So: older than M384, a timing failure under load; not yet in `milestones.md`.
- [x] 3.2 On cca-iso, for eBPF, nftables and iptables each: the check passes; the source address seen on a call from itself; the same after a restart under the same ID; `deploy-run:extra-node-address` with a `whoami` instance as its client.
  Verify: outputs here.
  - 2027-01-01, build 31324a43582b on all three nodes (`iso-check-new.txt`, `iso-restart-new.txt`, `iso-extra-new.txt`; copies in `~/ccattler-handoff/m384-2027-01-01/`):
  - The check PASSES with eBPF, nftables and iptables. The instances kept their IDs and addresses; the orderly agent restart of the upgrade was enough to bring both settings (D4).
  - Source address of a call to itself: eBPF the container's own IP (15 of 15), nftables and iptables the bridge's address (10 of 10, 12 of 12), as D3 says.
  - After `kill -9` of each container's process, restarted under the same ID and address: the check PASSES on all three.
  - `deploy-run:extra-node-address` on worker-1 (nftables) with a `whoami` instance as its client, the case that failed E2E run 53050042878: PASS 5 of 5.
- [x] 3.3 Main-session verification, then the independent reviews: correctness (`code-reviewer`), security (`security-audit`, a change to the container network) and patterns. Verify: each finding recorded as fixed or rejected.
  - Main-session verification (2027-01-01): diff read against every requirement; lint 0 issues, self-tests and the `runtime` network tests run again: pass. One finding, in the testbed check, fixed (1.3).
  - Review round 1 (2027-01-01, working tree against ecc8c7dd; Codex not installed on d5560, recorded as unavailable):
    - Correctness (`code-reviewer`): **approve**, no finding. It ran the new tests on the base itself: all fail there for their reason. Noted: `TESTING.md` says that the check has not run on a cluster; it ran on cca-iso.
    - Security (`security-audit`): **pass**, no finding.
    - Patterns (`code-reviewer`): one **Medium**, confirmed by the main session, test code only: `runInPrivateNamespaces` nearly copies `egresstest.RunInPrivateNetwork`, the corrected reading of a skip included. **Fixed** (user's go, 2027-01-01): the shared helper gives private mounts too, the copy is deleted. Also noted and **fixed**: 3 of 12 mutations of the testbed check were not caught by its self-test (the service and state filters); each of them now fails it.
  - After the fixes (main session, d5560): `go test -count=1 -v ./runtime/... ./network ./agent`: 2441 passes, the same tests skipped as before the change of the shared helper, one failure, the known test bug `TestServiceChangesUnderTraffic/nftables`. golangci-lint 0 issues, `shellcheck -x` and both
    self-tests clean. No second review round: the product code did not change.
- [x] 3.4 Pushed by the user; the Test workflow and E2E pass. Verify: run IDs.
  - Pushed 2027-01-01 (`dcd6bf31`). Test 53144661998, CodeQL 53144661987, Trivy 53144662524: passed.
  - E2E 53144661914: **failed during the installation, before any check ran**. Testbed fault, not M384: `Install base packages` on `cca-lan-ctrl` did not get the lock of `/var/lib/apt/lists`, held by another `apt-get` (PID 1129). The steps that failed after it follow from that. Not rerun. Fixed in the infrastructure (user's go, 2027-01-01): every apt task in `deploy/ansible` waits up to 600 s for the lock (`lock_timeout`), checked by `TestAnsibleAptStepsWaitForTheLock`. Who ran that `apt-get` is not known; the system's own update after the boot is likely.
  - `98c3bd7f` (with the lock wait): Test 53147379412 passed. E2E 53147379461 (push): cancelled by hand before M384's checks; the installation had worked.
  - E2E 53149539469 (by hand, `whoami` only): **failed, check gap, not M384**: `extra-node-address` needs a container on worker-1, and the disabled-node check before it had moved the only ones there, `whoami`'s, to worker-2. `service-reaches-itself` comes after it and did not run.
  - **E2E 53150619856 (by hand, `whoami,wordpress`, `98c3bd7f`, nftables): passed**, no check group skipped; `extra-node-address` and `service-reaches-itself` passed.
- [x] 3.5 Full Deploy Testbed run on M384's commit. Verify: run ID, `full run` in its summary, `deploy-run:service-reaches-itself` passed.
  - **53151803333 on `0c6959b0` (product code of `dcd6bf31`), eBPF, 2027-01-01: passed, a full run** (default workloads, no check group skipped, replay 51 of 51). `service-reaches-itself` passed on cca-deploy-worker-1.
  - The Test workflow of the same push (53151803824; only Markdown changed since the green 53147379412) failed in `TestHangingOtherVariantHoldsUpNoParallelStop/hanging_removal`: a test bug (time limit), recorded in milestones.md, not rerun.

## Workflow follow-up

- Validated on 2027-01-01 with `openspec validate container-reaches-itself --strict` (CLI 2.0.0): valid. Repeat it after any change to the specs.
- Release and archive with the user, specs synced.
