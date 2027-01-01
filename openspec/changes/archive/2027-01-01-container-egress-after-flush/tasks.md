# Tasks

Milestone M376. **Proposal and implementation approved by the user on 2026-12-30**; the decisions are at the end of design.md. No commit or push is approved.

## 1. Tests first

- [x] 1.1 The altered flows: order of one network pass, and Flow 41 for the stop. Verify: read against design D4 and D7; `TestDocCrossCheck*` pass.
  Done: flows section 7 (step 5 and "The egress rule") and Flow 41 (step 5 of the stop). `go test -run 'TestDocCrossCheck|TestE2EEgress' ./integration`: ok.
- [x] 1.2 The Go tests named in the spec, with the real tools in private namespaces, for nft, iptables-nft and iptables-legacy. A variant that a machine lacks is reported as skipped by name. Verify: each test of new
  behaviour recorded failing on the base commit for its reason; those that hold today (`TestReleaseIgnoresEgressRule`) catch one broken version each.
  Done: `runtime/egress_linux_test.go`, `agent/container_egress_linux_test.go`, support in `runtime/egresstest` (added to the test-support guard). Base d6401ad1 plus no-op stubs of the new API, in a worktree: every egress test FAILED (no rule, no way out, nothing reported) except `TestReleaseIgnoresEgressRule`, which holds there; it fails when the release takes every POSTROUTING jump for the container's. nft, iptables-nft and iptables-legacy all ran; only `TestEgressIsKeptWithEveryDataPlane/ebpf` is skipped. The real bridge plugin 1.9.1 was compared through `CNI_PATH`.
- [x] 1.3 The testbed check `deploy-run:egress-after-flush` with its self-test: flush, and flush with a killed agent, on one worker; outside connection, address seen on another node and on the same node. It cleans up
  after either result and says "not proven" when the flush did not remove the plugin's rules. Verify: it FAILS on cca-iso with the build before this change.
  Written: `test/e2e/egress_after_flush_checks.sh`, step 5.11f of `cluster_test.sh`; self-test all passed, `shellcheck -x` clean. The script is deploy-cluster shaped (node names, registry on the gateway).
  Done (2026-12-31, cca-iso worker-1): with the build before (5d7532effd1a) it FAILS, "after a full flush ... the machine outside is not reached (status '000'); another node saw '10.71.186.190', want 10.71.186.0".
  The first run with the new build (e173a78d9974) found two bugs of the check, fixed by lead-developer: the second flush looked for the plugin's rules, which the first had removed; and a check that ended with
  the agent stopped only started it again, so the containers never got the plugin's rules back and the cleanup failed after 300 s. Its self-test fails on the version before. Then PASS with the new build, in 26 s with the cleanup.

## 2. Implementation

- [x] 2.1 D1, D2 and D4: the rule in both forms, reading, replacing in one transaction, reading again. Verify: `TestEgressSourceAddresses`, `TestEgressLeavesMulticastAlone`, `TestEgressWithSeveralSubnets`,
  `TestEgressRuleIsRepaired`, `TestEgressRuleFollowsSubnet`, `TestEgressReplacementLosesNoConnection`, `TestEgressRuleIsLeftAlone`, `TestEgressLeavesOtherRulesAlone`, `TestReleaseIgnoresEgressRule`.
  Done: `go test -run 'Egress|Firewall|Contradict|ReleaseIgnores' ./runtime`: ok, with all the named tests.
- [x] 2.2 D3 and D5: the choice of the interface and the check against the evidence. Verify: `TestEgressUsesThePluginsFirewall`, `TestUnknownFirewallIsReported`, `TestContradictingFirewallIsReported`; one test that
  reading creates no legacy table.
  Done: same run; `TestEgressReadingCreatesNoLegacyTable` passed (it watches the commands, the kernel list is not readable in a test).
- [x] 2.3 The step in the network pass, for the runtimes with the bridge plugin. Verify: `TestEgressComesBackAfterFlush`, `TestEgressComesBackWithNewAgent`, `TestEgressIsKeptWithEveryDataPlane`,
  `TestEgressFailureDoesNotHoldStarts`; the tests of M372, M373 and M375 pass unchanged.
  Done: `go test -run Egress ./agent`: ok. M372 and M375 tests (`-run 'Overlay|Tunnel|InitStep|Network|ServiceAddresses|...' ./agent`) and M373 tests (`-run 'Flushed|MissingShared|...' ./network`): ok, none changed. The position of the step changed afterwards, see 2.7.
- [x] 2.4 D6: log, fact and `cca describe node`. Verify: `TestEgressFailureIsReported`, `TestEgressDoesNotNeedTheStore`; the test that every agent write is guarded (M267) passes.
  Done: `TestEgressFailureIsReported`, `TestEgressDoesNotNeedTheStore` and `TestAgentInstanceWritesAreGuarded`: ok.
- [x] 2.7 Rework (user, 2026-12-30, design decision 7): the loop of its own instead of the 30 s limit. Verify: `TestEgressDoesNotWaitForTheDataPlane` recorded failing with the version before it; the other tests of 2.3 and 2.4 pass.
  Done: before the change it FAILED twice: with the 30 s limit "timed out waiting for: the container to reach the outside machine", with the 1 s test limit "the data plane pass was cut off". `startEgressLoop` replaces the limit; `executeNetworkPass` has no diff. After it, `go test -run 'Egress|StoppingAgent' ./agent`: ok (eBPF subtest skipped by name), `go test -count=1 ./...`: ok, `-race` on agent, runtime, api, cmd/cca, types: ok, golangci-lint: 0 issues.
  Found by the `-race` run and fixed in the test support: `TestEgressComesBackAfterFlush/iptables_legacy` failed once ("iptables -t nat -X: Too many links"), a test bug: the helper flushed and removed chains in two steps while the agent ran; it now empties each table in one step. The namespace clients of a `-race` binary waited 1 s at exit, which made `./runtime` take 667 s (CI limit 600 s); the helper turns that wait off, 266 s. After both: 15 repeats under `-race` and `./agent ./runtime`: ok.
- [x] 2.5 D7: the orderly stop, and the Ansible cleanup and reset roles. Verify: `TestStoppingAgentRemovesEgressLast`; M379's tests of the stop pass unchanged; the cleanup run on cca-iso leaves neither chain nor table.
  Written and tested: `TestStoppingAgentRemovesEgressLast` and the `TestStoppingAgent*` tests of M379: ok, unchanged. The cleanup role and the reset playbook remove the table (reset also the chain). Done (2026-12-31, cca-iso worker-1): after `kill -9` of the agent, with an nftables table `cca_egress` added by hand, the role's commands leave no `CCA_EGRESS` line and no table; the reset playbook's leave no `CCA_EGRESS` line either. The commands were run by hand, not through Ansible.
- [x] 2.6 `NETWORK_GRAPH.md`, `CALL_GRAPH.md`, `networking.md` (Firewall), `etcd-schema.md`, `cli-reference.md`, `TESTING.md`, and the changelog text in the milestone's row. Verify: `TestDocCrossCheck*`, read against the code.
  Done: the five design documents, both graphs named and DATA_PLANE_GRAPH, changelog text in the M376 row. `TestDocCrossCheck*`: ok.

- [x] 2.8 Remaining F2 correction (user, 2026-12-31, design decision 10): M360's release also clears the iptables variant not in use. Verify: the six tests of the `container-network` delta, those for missing behaviour recorded
  failing before the change; M360's tests pass unchanged; `networking.md`, `NETWORK_GRAPH.md` and the flows name it.
  Done (2026-12-31): `runtime/network_variant.go`, called from `network_release.go`. Before the change all cases for missing behaviour FAILED; the cases for the proof of absence FAIL (7 of 7) when `proveAbsence` is switched off on purpose.
  M360's assertions are unchanged; its fake machine learned to answer `iptables --version`. Defect found by the main session in the first version and fixed: a start removed rules of an ID that no record of CCattler names; the new case
  "no record" failed before the fix. Main session, working tree: golangci-lint 0 issues, gofmt clean, `go test -count=1 ./...` ok (21 packages), `-race` ok for runtime (265 s), network (281 s), agent (339 s). Only the wording of one log line changed afterwards.

- [x] 2.9 R1, R2 and R3 of review round 2 (user, 2026-12-31, design decision 11). Verify: the test with 12 parallel stops recorded failing before the fix and passing after it, all networks released within the existing limit; both callers tested
  through the shared helper; the agent's overlay and tunnel tests with `-race` in about 5 s, no assertion weakened, no case dropped.
  Done (2026-12-31). **R1:** `TestHangingOtherVariantHoldsUpNoParallelStop` run by the main session on the code before the fix FAILS, for a hanging reading and a hanging removal: 7 of 12 networks not released, stops 15.0 s, 12 starts 36 s. After the fix, with
  `-race`: 0 of 12, stops 1.2 s, starts 1.1 s. Found by the main session in the first version and fixed: a start with only old rules left waited up to 15 s for the network lock that another start holds; now 1 s
  (`TestOtherVariantCleanupDoesNotWaitForTheLock`, failed before with 15.0 s). **R2:** `withReleaseProof` serves the release and the cleanup; `TestReleaseProofBothCallers` tests both; M360's assertions unchanged. **R3:** server, client and command
  runner only in `egresstest`; the agent's overlay and tunnel tests with `-race` 69.7 s before, 5.2 s after; the 59 results there and the 427 of `./network` are the same as before (lead-developer's comparison); diffs read, no assertion changed.
- [x] 2.10 Main session: full suite with `-race`, lint; on cca-iso the iptables-legacy lock held during releases with nf_tables: every network of the variant in use released, the other variant skipped and logged, starts not held up, the cleanup
  back after the minute. Verify: results here.
  Done (2026-12-31, working tree, build b53887eac5e4 against 5d8aa260eb7b, the build before the fix; outputs in `~/ccattler-handoff/m376-2026-12-30/results/round3/`). golangci-lint 0 issues, gofmt, shellcheck and the check's self-test clean;
  `go test -race -count=1 ./...` with the real bridge plugin: ok, 21 packages, no data race; runtime, network, agent, types and integration also without `-race`: ok. As root on cca-iso-ctrl: `TestNetworkPluginContract/real` and `/real-without-iptables`,
  `TestNamespaceIsNeverCreatedOnMainThread`: PASS.

  | Legacy lock held by another program, orderly agent restart with nf_tables (worker-1 / worker-2) | before the fix | after |
  |---|---|---|
  | networks not released by the stop | 6 of 11 / 4 of 10 | 0 / 0 |
  | duration of the stop (lock free: 7 s) | 25.5 s / 25.6 s | 12.7 s / 12.7 s |
  | all containers run again after the start (lock free: 8 to 12 s) | 41 s / 35 s | 8.8 s / 7.1 s |

  The other variant is skipped for one minute and logged, per instance too. During the minute an instance starts again and its old rules stay; after it they are removed at its next start, on both workers. Of the longer stop, about 1 s is the
  one reading; 5 s is the agent's own egress rule being removed at the end (D7, limit 5 s, all networks are released by then). With the final build repeated: the switch of the variant on both workers, both directions, and `deploy-run:egress-after-flush`: PASS.
  Attempts that proved nothing, cause known, repeated: my script gave up during the normal restart back-off (worker-1), and the testbed check had no whoami instance on worker-1 after scaling down.
  **Known limit:** when the legacy lock is held exactly during the restart after a switch, the old rules stay until each instance starts again (its container runs, so M360 forbids their removal). Until then the node's own egress rule is
  refused after a flush, and the log and `cca describe node` say so.

## 3. Verification and closing (main session)

- [x] 3.1 Lint, all unit tests, `-race` for the changed packages, integration; every requirement read against the code; reachable cases that the spec missed. Verify: commands and results here.
  - Partly done (2026-12-30, main session, working tree over fdcb83ec): `golangci-lint run`, gofmt, shellcheck -x (run in `test/e2e`), the check's self-test, `openspec validate --strict`: clean. Code read: the loop is as decided
    (decision 7), `executeNetworkPass` has no diff, `Run` ends after the loop. The subagent shortened the limit for storing the report from 5 s to 1 s; kept, a hanging store would slow the checks down.
  - Done (2026-12-31, same tree, real bridge plugin through `CNI_PATH`): `go test -count=1 ./...`: ok, 21 packages; `go test -race -count=1 ./agent`: ok, 315 s; `./runtime`: ok, 243 s (CI limit 600 s). The tests read against
    every scenario of the spec: each has one that checks it; no reachable case found that is missing.
- [x] 3.2 cca-iso, build before and after. For eBPF, nftables and iptables each: full flush; full flush with `kill -9` and restart of the agent. Each time: outside connection, address seen on another node, on the same node,
  multicast; no container started again. Also once: iptables-legacy, a node without `iptables`, `iptables -t nat -F` only, an orderly restart, a UDP exchange that began while the rule was missing, and the cost per pass with
  47 service addresses. Verify: a table of the results; what could not be measured is named.
  Done (2026-12-31; outputs and scripts in `~/ccattler-handoff/m376-2026-12-30/results/`). "Out" = a new connection to 192.168.126.1 from the same running container.

  | Node, data plane | build | after a full flush | agent killed, flushed, started | seen outside / other node / same node / multicast |
  |---|---|---|---|---|
  | ctrl eBPF, worker-1 nftables, worker-2 iptables | before | no way out (12 s watched) | no way out (12 s) | - / own address (wrong) / own / own |
  | ctrl, eBPF | new | out after 1.2 s | out 1.2 s after the start | node / tunnel address / own / own |
  | worker-1, nftables | new | 1.1 s | 1.1 s | the same |
  | worker-2, iptables | new | 1.2 s | 1.2 s | the same |
  | ctrl with iptables-legacy | new | 1.2 s | 1.2 s | the same |
  | worker-1 without iptables (rule in nftables) | new | 0.03 s | 1.1 s | the same |

  In every row the same container process went on running. Before the flush every row showed the same addresses. `iptables -t nat -F` alone (worker-2): out after 1.1 s. Orderly stop: the rule is gone, in iptables, legacy
  and nftables. UDP from one port that began while the rule was missing (after a full flush, and after `iptables -t nat -F` alone): answered as soon as the rule was back, so the risk in design.md did not show.
  Cost: reading the `nat` table takes 4 ms with this cluster's 13 service addresses (75 lines), 8 ms with 277 lines.
  Not measured: 47 real service addresses (the 277 lines are filler rules, about what 47 give); the time of the two `nft` commands; a UDP exchange with packets much further apart or much closer than 0.5 s.
- [x] 3.3 Independent review: `code-reviewer` for correctness (with Codex), `code-reviewer` for patterns with the data structures and algorithms checklist, `security-audit` because it is network-facing. At most two rounds; stop for the user after
  each. Verify: every finding here as fixed or rejected with its reason.
  - **Round 1 (2026-12-31). The user decided on 2026-12-31: fix all three in M376 (F3 with the tests of M372, M373 and M375), then round 2.** `code-reviewer` correctness: request changes (Codex run once: approve, no findings). 23 of the 24 egress tests fail on the base, the other holds there as 1.2 says.
    `code-reviewer` patterns with the data structures and algorithms checklist: request changes, nothing in production code. `security-audit`: no findings.
    - F1 High, confirmed (reproduced by the main session: agent start with the check, network ready after 4 s instead of 40 ms in one of three runs with 5 services): with iptables-legacy and the iptables data plane, the check's
      `iptables -w -t nat -S` holds the xtables lock while the data plane's calls without `-w` (`network/iptables_dataplane.go:110, 370, 569, 640, 647`) fail at once. The reviewer measured 16 and 21 of 40 passes failed with 5 services, 38
      and 40 of 40 with 47, none without the check. D4's "its lock keeps them apart" is wrong there. iptables-nft has no such lock. Proposed: `-w` on these calls, and a test with both loops on iptables-legacy.
    - F2 Medium, confirmed (reproduced by the main session, both directions): the check against the evidence (`runtime/egress.go`, `checkEvidence`) counts rules of containers that are gone. When the node's iptables variant was
      switched while containers ran, their rules stay in the old variant after an orderly restart, and no egress rule is written any more; for legacy -> nft not even after `nft flush ruleset`. D3 and the spec say "running containers".
      Proposed: count only containers that still exist, and a test for switch, then restart.
    - F3 Medium, confirmed by reading (test support only): `runtime/egresstest/namespace_linux.go` is the third copy of the private-namespace helper and of the server start (`agent/vxlan_address_family_test.go:68`,
      `agent/vxlan_overlay_linux_test.go:145`, `network/service_traffic_net_linux_test.go:49, 151`). Proposed: one shared helper in `egresstest`. It changes tests of M372, M373 and M375.
    - **After the rework (2026-12-31).** F1 fixed: the five calls wait for the lock. Checked by the main session: 15 passes each with 5 and 47 services beside the egress check, 0 failed; network ready after 40 ms and 160 to 200 ms.
      F3 fixed: one helper in `egresstest`; diffs read, no assertion changed. F2 partly fixed: rules of removed containers no longer count. **Remaining F2 correction:** with containerd an orderly restart keeps the instance IDs,
      so after legacy -> nf_tables and a full flush the rule is still refused. It depends on M360's network release: see 2.8.
    - **cca-iso after the rework (2026-12-31,** build 5d8aa260eb7b against e173a78d9974, the build before it; outputs in `~/ccattler-handoff/m376-2026-12-30/results/round2/`). The variant is switched while containers run, then an orderly agent restart, then a
      flush of the variant in use; worker-1 (nftables data plane) and worker-2 (iptables data plane), both directions.

      | legacy -> nf_tables | build before | new build |
      |---|---|---|
      | after the restart: plugin rules left in legacy; node's own rule | 18 and 21; refused | 0; there |
      | after the flush: instance added after the restart | no way out in 10 s, on both nodes | out after 1.2 s and 1.1 s |
      | after the flush: restarted instance | out, but only through its old legacy rules | out through the node's own rule |

      nf_tables -> legacy: the rules left behind (15 and 27 lines before, 0 now) held the node's own rule back until the flush. Correction to round 1's F2: after legacy -> nf_tables the loss hits instances that were added after the switch.
      F1 on worker-2 with iptables-legacy: 9 "Can't lock /run/xtables.lock" errors with the build before, none with the new one. Repeated with the new build: full flush, and flush with a killed agent, on all three data planes and with
      iptables-legacy on worker-2: out after 1.1 to 1.2 s, all addresses as before, same containers. `deploy-run:egress-after-flush`: PASS. Two attempts that proved nothing were repeated for a known cause: the scheduler put no added instance on
      worker-2, and the testbed check began while the plugin's rules were missing from the run before it. Not tried on the cluster: a hanging or failing other variant (Go tests only).
  - **Round 2 (2026-12-31), the last one. The user decided on 2026-12-31: fix R1, R2 and R3 in M376, checked by the main session, no third round (tasks 2.9 and 2.10).** Correctness: request changes. Patterns with the data structures and algorithms checklist: request changes ("bounded work" fails, the rest passes or does not apply).
    Security: no way in found, one availability finding. F1 and F2 hold. **Codex's run is invalid evidence:** wrong options, it compared the empty diff HEAD..HEAD. It counts neither as an approval nor as a review without findings; not repeated. Outputs: `review2/` beside the results.
    - R1 Medium, found by all three, confirmed by reading the code and their outputs: `clearOtherVariant` (`runtime/network_release.go:160`, `network_variant.go`) waits up to 3 s per instance while it holds the machine-wide release locks. When iptables-legacy
      does not answer because another root program holds the xtables lock, parallel stops queue up and run into their 15 s limit: 7 of 12 networks not released (0 of 12 without the cleanup), 5 of 10 with the real tools. The next agent releases them, its starts take
      3 s longer each. Breaks decision 10 ("holds up neither the release nor a later start"). The test uses one instance only. Proposed: read the other variant before taking the locks, take them only when something was found; after a timeout skip the other variant
      for all instances for one minute, logged; a test with 12 parallel stops, first recorded failing.
    - R2 Medium, confirmed by reading: `clearReleasedUnderLock` repeats the locking, reading and record check of `releaseUnderLock`. Proposed: one helper for both, together with R1.
    - R3 Medium, test support only, confirmed by reading: F3 is only partly done. The server, the client and the command runner in `agent/vxlan_overlay_linux_test.go`, and `runTool` in `network/service_traffic_net_linux_test.go`, still repeat `egresstest`. The reviewer
      measured 69 s instead of 5 s for the agent's overlay and tunnel tests with `-race`, because `egresstest`'s setting against the wait at exit is missing there. Proposed: use `egresstest` there too, no assertion changed.
- [x] 3.4 Pushed by the user; the Test workflow passes. Verify: run ID. Done (2026-12-31, 3c4d15ce): Test 52979438539, E2E Cluster Test 52979438558, CodeQL 52979438462 and Trivy 52979438514 passed.
- [x] 3.5 Full Deploy Testbed run on M376's commit, started by the user. Verify: run ID, `full run` in its summary, `deploy-run:egress-after-flush` passed.
  **Run 53050112752 (fda52462, which contains M376; eBPF) PASSED:** `RUN_KIND: full`, no check group skipped, replay 51 of 51. `deploy-run:egress-after-flush` PASS: after a full flush, and flushed while the agent was dead, the machine outside is reached, another node sees the
  tunnel address, the same node the container's own. Every test the specs name passes (2027-01-01); `TestEgressIsKeptWithEveryDataPlane/ebpf` is skipped in Go, that case is covered by this run and by 3.2 on cca-iso. **Closed by the user's decision (2027-01-01)** on M376's own criteria; not released yet.
  Run 52979477254 (2026-12-31, 3c4d15ce, no check group skipped): `deploy-run:egress-after-flush` PASSED, the run FAILED, so it does not close M376. Classified as a **product defect, M381**, not caused by M376: at the end `worker-5e3a6af905` was
  still `pending` on worker-2. Its agent was stopping `worker-f29cfdb2d8` (Celery, `termination_grace_period 600s`, did not exit after its stop signal) from 14:24:35 and started nothing else meanwhile. Killed when the 600 s were over, the
  waiting instance started at 14:34:37 and ran. That worker failed its liveness probe from 14:21:11 on, after the node-failure check cut its connection to Redis (14:20:49): 4 of the 5 failures came before the egress check began (14:24:19), and the
  check only flushes worker-1. No network lock was held on worker-2 and no iptables command ran. Evidence: `~/ccattler-handoff/m376-2026-12-30/results/deploy-worker2-*.txt`.

## Workflow follow-up

- Release and archive with the user, specs synced.
