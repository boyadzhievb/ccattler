# Tasks

Milestone M385. Base commit: the last commit before the implementation starts. Implementation by `lead-developer`, checks and reviews as in CLAUDE.md.

## 1. Before any code

- [ ] 1.1 Prove the place (D1) on a clean GitHub machine, in a branch the user pushes: containerd, nerdctl 2.4.5, `br_netfilter`, nftables, Docker's rules; one `cca agent` per runtime gets an instance to `running`, and its service address answers from the machine. No fallback. Verify: run ID and the findings here. If it does not work, stop and ask the user. Nothing below starts before this.
- [ ] 1.2 The list of tests that the `test` job skips today (D11), with reasons. Verify: the list here. It answers whether M384's tests run in CI.

## 2. Tests first

- [ ] 2.1 The accounting and its judgement, with no cluster: `TestRuntimeContractCoversEveryBackend`, `TestContractReport`, `TestContractParametersHaveOneSource`, `TestContractParametersAreNotDefaults`, `TestContractSuiteChangesNoNetwork`, `TestContractSuiteNeverSkips`, `TestContractJobNeedsEveryRuntime`, `TestInstalledNerdctlIsSupported`, `TestSkipListReadsTheTestOutput`. Verify: each sub-case recorded failing first.
- [ ] 2.2 `TestFixturesDoNotRepairTheProduct` with an empty inventory. Verify: it fails and names every function that sets `lo` up today.
- [ ] 2.3 `TestRuntimeContract` with both faults. Verify: run on 7aa9d36b39fd896ab63185e9f21fc43d1e6113f4 (before M384, one time) it fails for containerd on `loopback`, `own_address` and `own_service`, each for its own reason; the nerdctl result is recorded as it is.
- [ ] 2.4 The self-test of `service_reaches_itself_checks.sh` for a second service and for the restart. Verify: recorded failing first.

## 3. Implementation

- [ ] 3.1 The contract's program and its image (D3). Verify: its own tests; the image loads with both runtimes.
- [ ] 3.2 The suite: cluster start, moments, contracts, faults, report (D2, D4, D6, D7, D8). Verify: `TestRuntimeContract` for both runtimes, 24 results passed, both faults noticed.
- [ ] 3.3 The inventory of hand-made test networks with reasons (D10). Verify: `TestFixturesDoNotRepairTheProduct`.
- [ ] 3.4 The job `runtime-contract`, the skip list of the `test` job and the strict run of M384's tests (D1, D7, D11). Verify: run ID of a green run; a run with nerdctl left out is red and says blocked.
- [ ] 3.5 The testbed check after a container restart and with a second service. Verify: its self-test; one run by hand on cca-iso.
- [ ] 3.6 Documents: `design/TESTING.md` ("Contract suites": this suite, how to run it, the rule for regressions), `design/graphs/CI_GRAPH.md`. Verify: `TestDocCrossCheck*`.
- [ ] 3.7 The Lima setup (D15): version, file name, version check. Verify: `TestInstalledNerdctlIsSupported`; the nerdctl tasks run on a test VM, first with 2.0.3 installed.
- [ ] 3.8 Each product fault that the suite finds: recorded and filed as its own milestone with the user (D9). Verify: the list here, also when it is empty.

## 4. Close

- [ ] 4.1 golangci-lint (also with the suite's build tag), `go test ./...`, `shellcheck`. Verify: commands and results.
- [ ] 4.2 Main-session check of the diff against every requirement, and the tests run again. Verify: findings here.
- [ ] 4.3 Independent reviews: correctness (`code-reviewer`), security (`security-audit`: the job runs as root and downloads programs), patterns (design/Anti-pattern.md, data structures and algorithms). Stop after the round for the user's go. Verify: each finding as fixed or rejected.
- [ ] 4.4 Pushed by the user; Test with `runtime-contract` and E2E pass. Verify: run IDs.
- [ ] 4.5 Full Deploy Testbed run. Verify: run ID, `full run` in its summary, `deploy-run:service-reaches-itself` passed for both services and after the restart.

- [ ] 4.6 The user adds `runtime-contract` to the required checks of `master`. Verify: the list read from GitHub.
