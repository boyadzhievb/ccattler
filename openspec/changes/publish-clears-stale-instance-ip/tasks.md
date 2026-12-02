# Tasks

Milestone M278. See proposal.md; requirement in specs/instance-rebalancing/spec.md; decisions in design.md.
Each ticked task records its evidence (command and result, commit, or run ID) under its checkbox.

## 1. Tests that fail first

- [x] 1.1 In `agent/instance_write_audit_test.go`, add the scenario `move target, no IP` to the publish sweep: the
  source (node-1) left `ip` and `network/allocation` at its IP; on node-2 the network provider's `AllocateIP` fails.
  `checkPublishRule` fails when `web-1` is `running` with node = node-2 and `ip` or `network/allocation` holds
  node-1's IP. Commit the test alone and record it **failing** on today's code
  (`go test ./agent/ -run TestPublishRuleHoldsWhenAnyWriteFails -count=1`); the `move target` scenario still passes.
  - Done: scenario `move target, no IP` (`failingAllocationNetworkProvider`, `prepareMoveTargetWithSourceIP`); the rule
    is `checkPublishedIPIsOwn` (ip and network/allocation = the publishing node's resolved IP, absent when none), and
    `checkStartingPublish` expects deletes when no IP. **FAILING on 60b8504** (today's code):
    `go test ./agent/ -run TestPublishRuleHoldsWhenAnyWriteFails -count=1` →
    `--- FAIL: .../move_target,_no_IP,_2_host_ports` and `..._130_host_ports`, e.g.
    `instance_write_audit_test.go:731: running on node-2 with observed/instance/web-1/ip = "10.100.1.2" (present true),
    want "" (absent when empty); move source IP is 10.100.1.2` (same for `network/allocation/web-1`; the 130-port fault
    cases also report `after the starting publish: ip="10.100.1.2" allocation="10.100.1.2", want ""`). `start path`,
    `running path` and `move target` (2 and 130 host ports) PASS.
- [x] 1.2 Add `TestPublishWithoutIPWritesNoIPKeys` (process-style runtime, no IP, no `ip` and no
  `network/allocation` stored): a repeated `running` publish writes no put or delete of either key. Record its
  result on today's code (it passes today; it guards D1 against extra writes).
  - Done: `TestPublishWithoutIPWritesNoIPKeys` (agent/instance_write_audit_test.go; simulator runtime, which reports
    no IP, and no network provider). On 60b8504: `go test ./agent/ -run TestPublishWithoutIPWritesNoIPKeys -count=1`
    → `ok` (passes today, as expected).

## 2. Implementation

- [x] 2.1 `agent/agent.go` `instanceIdentityChanges`: delete `observed/instance/{id}/ip` when no IP resolved, and
  delete `network/allocation/{id}` when the IP did not come from the network provider (D1). 1.1 and 1.2 pass.
  - Done: agent/agent.go:2241-2259 always returns 4 ops (marker, service, ip put/delete, allocation put/delete);
    `dropNoOpChanges` drops the deletes of missing keys. `go test ./agent/ -run
    'TestPublishRuleHoldsWhenAnyWriteFails|TestPublishWithoutIPWritesNoIPKeys' -count=1 -v` → both PASS (every
    subtest). Fixture update: `TestAgentReportsHealthy`/`Unhealthy` (agent/agent_test.go) pre-set an `ip` the agent
    never resolved, which the publish now deletes (timed out waiting for health; both pass on b4aaa2a); they now give
    the agent `staticNetworkProvider{127.0.0.1}` so it resolves that IP itself. Assertions unchanged.
    `go test ./agent/ -count=1 -race` → ok.
- [x] 2.2 Docs: Flow 35 in design/runtime-invariant-flows.md and design/graphs/INSTANCE_LIFECYCLE_GRAPH.md (the
  publish's identity facts: put or delete); CALL_GRAPH.md's `instanceIdentityChanges` row if its wording changes.
  - Done: Flow 35 chain (DELETE ip / network/allocation without an IP, M278), the guard rule's "Known limit: …
    M278" replaced by the rule, the sweep description (new scenario, own-IP check); INSTANCE_LIFECYCLE_GRAPH.md
    publish tree and reverse-index row; CALL_GRAPH.md `instanceIdentityChanges` row.

## 3. Checks

- [x] 3.1 `gofmt -l agent/` (empty), `golangci-lint run ./agent/...` (0 issues), `go test ./... -count=1` (ok),
  `openspec validate publish-clears-stale-instance-ip --strict` (valid).
  - First pass (684f7e9), one check failed: `gofmt -l agent/` → empty; `golangci-lint run ./agent/...` → `0 issues.`;
    `go vet ./agent/` → ok; `openspec validate publish-clears-stale-instance-ip --strict` → valid.
    `go test ./... -count=1` → 19 packages ok, **FAIL integration**: `--- FAIL: TestNetworkPartition_EndpointStaleness`
    `ha_resilience_test.go:463: timed out waiting for: endpoints created`. Not rerun to green. Cause (from the code):
    the test Puts `ip` for each running instance itself (ha_resilience_test.go:456-460); the resilience agents have
    no network provider and the simulator reports no IP, so since 2.1 each agent cycle (50 ms, `publishRunningInstance`)
    deletes that IP and the endpoints appear only if the endpoint controller runs in between: a race caused by M278.
    Before M278 the injected IPs persisted. One classification run each, alone: passes on b4aaa2a and on the change.
    Production has no other `ip` writer (`types.WriteInstance` is test-only). Fixture fix not made: it is in another
    package (`helperSetupResilienceCluster`, 12 callers); waiting for the main session's decision.
  - Decision (main session, 2026-12-02): the fixture injected an IP the agent never resolves; option (b), only this
    test changes. `helperSetupResilienceClusterWithNetworkProvider` (integration/resilience_test.go; the old helper
    calls it with nil, so the other 11 callers are unchanged) gives this test's agents a shared
    `SimulatorNetworkProvider`; the test's own `ip` Puts are removed. Assertions unchanged (none compares IPs).
  - Second pass: `go test ./integration/ -run TestNetworkPartition_EndpointStaleness -count=1` → ok (once);
    `go test ./... -count=1` → 20 packages ok, no FAIL; `gofmt -l integration/ agent/` → empty;
    `golangci-lint run ./integration/... ./agent/...` → `0 issues.`;
    `openspec validate publish-clears-stale-instance-ip --strict` → valid.
- [x] 3.2 Independent review: `code-reviewer` (correctness and a patterns review against design/Anti-pattern.md,
  each finding recorded as fixed or rejected). At most two rounds; the main session stops after each round and waits
  for the user's go. LOW findings are recorded, not fixed.
  - Closed after two rounds (sections "Review round 1" and "Review round 2" below). Round 1's HIGH fixed by rework 1
    (option A); round 2's HIGH fixed by rework 2 (9111cdb red, 725748e fix) on the user's go, without a third
    round. Main-session check on 725748e: `go test ./agent/ -run
    'TestPublishRuleHoldsWhenAnyWriteFails|TestAdoptedInstanceWithUnknownIPKeepsPublishedIP' -count=1` → ok. LOWs
    stay recorded.
- [x] 3.3 The push E2E run after the change passes. Record the run ID.
  - Push run 46951182215 on 0a45220 (2026-12-02 19:23-19:27 UTC): **success**. "Run e2e cluster test" ran and
    ended `All checks passed` / `TEST PASSED` (cross-node VIP path, backend churn, node failure); PLAY RECAP
    `failed=0 unreachable=0` on all three VMs. Test, CodeQL, Trivy and Pages on 0a45220 passed too.
- [x] 3.4 A full Deploy Testbed run on the final commit (job summary says `full run`). Record the run ID.
  - Deploy Testbed run 46952723215 (workflow_dispatch, 2026-12-02 19:30-19:41 UTC) on 0a45220, the last code
    commit: **success**, a full run. The summary step resolved `RUN_KIND: full`, workloads
    airflow,whoami,whoami-multiport,gate-tls, `SKIP_CHECKS` empty, adversarial replay on with all cases, deploy and
    replay outcomes `success`. Deploy step: `All checks passed` / `TEST PASSED`. Replay: `32 passed, 0 failed, 0
    skipped`.

## Review round 1 (2026-12-02, on 48f1503)

code-reviewer: **CHANGES REQUESTED** (one HIGH; Codex found the same one independently). Stopped for the user's
decision.
- Red confirmed on b4aaa2a: only `move_target,_no_IP` (2 and 130 ports) fails; on 48f1503 the agent tests, the
  sweep and `TestNetworkPartition_EndpointStaleness` pass. No test was weakened. Op budget (deletes counted at
  agent/agent.go:1047, still at most 4 identity ops), `dropNoOpChanges`, concurrent writers, docs and patterns: fine.
- **HIGH 1, checked in the code by the main session.** "No IP" also means "IP not known": the production agent runs
  containerd (cmd/cca/command_agent.go:68) with no network provider (only `cca run` sets one,
  cmd/cca/command_run.go:173, :417). `ContainerdRuntime` keeps a container's IP only in memory
  (`containerCNIStates`, filled by `Start`, runtime/containerd.go:462); after an unclean agent restart `List` adopts
  the running containers with an empty IP (:207). The next running publish now deletes their still-valid `ip`:
  probes stop (agent/probes.go:145, :549), endpoints fall back to host ports or vanish, DNAT falls back. Before M278
  the IP stayed. The e2e agent-restart check stops containers gracefully, so no run covers it. The proposal's
  "rare in production (nerdctl…)" and the design's failure table missed this.
- **LOW, recorded and not fixed:**
  - L1: the spec scenario "The target resolves its own IP" never stores the source's `network/allocation`.
  - L2: the sweep's source IP (`moveSourceIP`, 10.100.1.2) equals what a fresh provider on node-2 allocates.
  - L3: non-running publishes (pulling, backoff, failed, pending, waiting for secrets) also delete `ip`; correct,
    but not in the design's failure table.
  - L4: receiver `failingProvider` doesn't match its type `failingAllocationNetworkProvider`
    (agent/instance_write_audit_test.go:91).

- **User decision 2026-12-02 ("yes"): option A** (design.md "Decisions recorded during apply"). Rework 1 below.

## Rework 1 (option A)

- [x] R1.1 Add `TestAdoptedInstanceWithUnknownIPKeepsPublishedIP` (spec scenario "An adopted container whose IP
  the agent does not know") and record it **failing** on ea3cc7c.
  - Done (agent/instance_write_audit_test.go): a simulator container already running before the agent exists (the
    adopted one, no IP, no network provider), `ip` and `network/allocation` = 10.100.1.7, state running on node-1;
    one `executeReconciliationCycle`. It checks state stays running and no `started_at` (running path, not a
    restart), then both keys keep 10.100.1.7. **FAILING on 0b5a459** (agent code as on ea3cc7c/48f1503):
    `go test ./agent/ -run TestAdoptedInstanceWithUnknownIPKeepsPublishedIP -count=1` →
    `instance_write_audit_test.go:838: observed/instance/web-1/ip = "" after the adopted container's publish, want
    10.100.1.7 kept (the IP is unknown, not gone)` and the same for `network/allocation/web-1`.
- [x] R1.2 Only the publish right after this agent started the container deletes `ip` and `network/allocation`
  without an IP; every other publish only puts a resolved IP. R1.1, the sweep (including `move target, no IP`) and
  `TestPublishWithoutIPWritesNoIPKeys` pass. Update Flow 35, INSTANCE_LIFECYCLE_GRAPH.md and CALL_GRAPH.md.
  - Done (agent/agent.go): typed enum `unresolvedIPHandling` (`keepUnresolvedIP`, `clearUnresolvedIP`);
    `publishInstanceStateWithIPHandling` is the publish; `publishInstanceStateToStore` keeps its signature and passes
    `keepUnresolvedIP` (its 7 other callers unchanged); only `startInstanceAndPublishState` calls
    `publishInstanceStateWithIPHandling(..., clearUnresolvedIP, ...)`. The intermediate `starting` publish carries the
    same identity facts, so it follows the start path's handling. `instanceIdentityChanges` emits a delete only under
    `clearUnresolvedIP`. `go test ./agent/ -run 'TestAdoptedInstanceWithUnknownIPKeepsPublishedIP|
    TestPublishRuleHoldsWhenAnyWriteFails|TestPublishWithoutIPWritesNoIPKeys|TestAgentReports' -count=1 -v` → all
    PASS (every sweep subtest, `move target, no IP` included). Docs: Flow 35 (start-path delete, other publishes
    never delete, the accepted gap), INSTANCE_LIFECYCLE_GRAPH.md (start-path call, running path, reverse index),
    CALL_GRAPH.md (start tree, key writers, new `publishInstanceStateWithIPHandling` row, callers moved).
- [x] R1.3 Recheck the fixture changes of 48f1503 (agent_test.go, the resilience helper): keep them only if still
  needed, and record which. gofmt, golangci-lint, `go test ./... -count=1`, `openspec validate --strict`.
  - agent/agent_test.go `staticNetworkProvider` (684f7e9): **kept, still needed.** Those tests write `ip` before
    the agent starts the container; the start path now clears an IP it did not resolve. Checked by reverting the
    hunk once: `TestAgentReportsHealthy`/`Unhealthy` time out (agent_test.go:320, :353); restored.
  - integration resilience fixture (48f1503): **reverted, no longer needed.** The test writes `ip` after its
    instances run, so only running-path publishes (`keepUnresolvedIP`) touch it. With the files back as in
    684f7e9: `go test ./integration/ -run TestNetworkPartition_EndpointStaleness -count=1` → ok (once). Removing it
    also drops `helperSetupResilienceClusterWithNetworkProvider` (it would otherwise have only one caller) and the
    shared provider of the Codex stop note.
  - Checks: `gofmt -l agent/ integration/` → empty; `golangci-lint run ./agent/... ./integration/...` →
    `0 issues.`; `go test ./... -count=1` → 20 packages ok, no FAIL; `go test ./agent/ -count=1 -race` → ok;
    `openspec validate publish-clears-stale-instance-ip --strict` → valid.

## Review round 2 (2026-12-02, on 81f35df, the last round)

code-reviewer: **CHANGES REQUESTED** (one HIGH; Codex found the same one). Stopped for the user's decision.
- Round 1's HIGH is closed: `keepUnresolvedIP` behaves as before M278 (checked against 60b8504); `clearUnresolvedIP`
  is passed only at agent/agent.go:979; every restart goes through `runtime.Start` (:946). R1.1 fails on 0b5a459
  and passes on 81f35df; `move target, no IP` passes; no test removed or weakened; integration/ equals 684f7e9 and
  `TestNetworkPartition_EndpointStaleness` passes. Patterns clean.
- **HIGH 1 (round 2), checked in the code by the main session.** A start publish that does not commit keeps only
  its start facts (`uncommittedStartFacts`, agent/agent.go:982); the retry runs `publishRunningInstance` (:2296),
  which always keeps an unknown IP. A move target with no IP whose start publish hits one store error or a lost
  compare (e.g. the source's `markMovedInstancePending` landing between the target's Get and Txn) then publishes
  `running` on node-2 beside node-1's `ip` and `network/allocation`. The reviewer reproduced it on a copy of
  81f35df ("fail write 1", "lose compare of write 1", "fail state read 2"). The sweep runs one cycle, so it misses
  it. This is the Codex stop note below. Suggested fix (reviewer and Codex): while `uncommittedStartFacts[id]`
  exists (only when this process started the container), the running publish uses `clearUnresolvedIP`; plus a
  second-cycle retry case in the sweep.
- **LOW, recorded and not fixed:**
  - R2-L1: no test shows the start path drops a delete of a missing `ip`/`network/allocation`;
    `TestPublishWithoutIPWritesNoIPKeys` runs through the keep path (the reviewer made the start path always append
    both deletes and `go test ./agent/` still passed).
  - R2-L2: stale docs: design.md failure row "invalid IP → ip deleted" (only on the start path now);
    `publishInstanceStateToStore` named where it is now `publishInstanceStateWithIPHandling`: agent/agent.go:472,
    CALL_GRAPH.md:309, :486, DATA_PLANE_GRAPH.md:396-397.
  - R2-L3 (untested): a transient empty IP from containerd `Status` right after a start deletes the IP for one
    cycle; the next running publish puts it back.

- **User decision 2026-12-02 ("go"):** apply the suggested fix without a third review round; evidence is the new
  test failing first, `go test ./...`, the push E2E run and the full Deploy Testbed run. Rework 2 below.

## Rework 2 (retry after an uncommitted start publish)

- [x] R2.1 Add a sweep case (or a test) where the move target's start publish does not commit (each single-write
  fault) and a second cycle's running publish follows; it fails when `web-1` is `running` on node-2 beside node-1's
  `ip` or `network/allocation`. Record it **failing** on 2095f22.
  - Done: every fault case of `TestPublishRuleHoldsWhenAnyWriteFails` now also runs the next cycle's running
    publish (`checkNextCycleRunningPublish`, the fault spent) and applies `checkPublishedIPIsOwn` again when `web-1`
    is running on the scenario's node. **FAILING on b30c9c4** (agent code as on 2095f22/81f35df):
    `go test ./agent/ -run TestPublishRuleHoldsWhenAnyWriteFails -count=1` → `--- FAIL:
    .../move_target,_no_IP,_2_host_ports/fail_write_1`, `.../lose_compare_of_write_1`, `.../fail_state_read_2`
    and the same three for `_130_host_ports`, each `instance_write_audit_test.go:752: running on node-2 with
    observed/instance/web-1/ip = "10.100.1.2" (present true), want "" (absent when empty); move source IP is
    10.100.1.2` (and the same for `network/allocation/web-1`). Every other scenario and fault case passes.
- [x] R2.2 While `uncommittedStartFacts[id]` exists, the running publish uses `clearUnresolvedIP`. R2.1, R1.1 and
  every agent test pass. Docs: Flow 35, INSTANCE_LIFECYCLE_GRAPH.md, design.md (decision record).
  - Done: `publishRunningInstance` (agent/agent.go:2292-2310) reads the entry's presence (`startNotPublished`)
    and calls `publishInstanceStateWithIPHandling` with `clearUnresolvedIP` while it exists, else
    `keepUnresolvedIP`; the comment says why (the entry exists only if this process started the container and
    its start publish did not commit). `go test ./agent/ -run 'TestPublishRuleHoldsWhenAnyWriteFails|
    TestAdoptedInstanceWithUnknownIPKeepsPublishedIP|TestPublishWithoutIPWritesNoIPKeys' -count=1` → ok; all of
    `go test ./agent/` → ok. Docs: Flow 35 (chain and rule, sweep text), INSTANCE_LIFECYCLE_GRAPH.md (start tree,
    running path, reverse index), CALL_GRAPH.md (running path tree, rows), design.md decision record.
- [x] R2.3 gofmt, golangci-lint, `go test ./... -count=1`, `go test ./agent/ -race`, `openspec validate --strict`.
  - `gofmt -l agent/ integration/` → empty; `golangci-lint run ./agent/... ./integration/...` → `0 issues.`;
    `go test ./... -count=1` → 20 packages ok, no FAIL; `go test ./agent/ -count=1 -race` → ok;
    `openspec validate publish-clears-stale-instance-ip --strict` → valid.

## Review notes

- 2026-12-02, Codex stop-time check, recorded only (stop-hook findings never trigger work): "the integration
  fixture shares one network provider across all agents, so moved instances may keep the source node's IP"
  (`helperSetupResilienceClusterWithNetworkProvider`, test-only). Not verified; review round 1 is running.
  Moot since rework 1: that helper was removed (the fixture is back to 684f7e9).
- 2026-12-02, Codex stop-time check after rework 1, recorded only: "a failed start publish loses the clear-IP
  policy on retry" (a start publish that does not commit is retried by the running path, which keeps an unknown
  IP). Not verified by the main session; review round 2 is running.

## Workflow follow-up

- Release with `scripts/release.sh M278 <version>`, archive the change (syncing the instance-rebalancing spec, then
  `openspec validate --specs --strict`), and move the milestone's checklist and row to milestones-archive.md.
