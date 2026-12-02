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

- [ ] 2.1 `agent/agent.go` `instanceIdentityChanges`: delete `observed/instance/{id}/ip` when no IP resolved, and
  delete `network/allocation/{id}` when the IP did not come from the network provider (D1). 1.1 and 1.2 pass.
- [ ] 2.2 Docs: Flow 35 in design/runtime-invariant-flows.md and design/graphs/INSTANCE_LIFECYCLE_GRAPH.md (the
  publish's identity facts: put or delete); CALL_GRAPH.md's `instanceIdentityChanges` row if its wording changes.

## 3. Checks

- [ ] 3.1 `gofmt -l agent/` (empty), `golangci-lint run ./agent/...` (0 issues), `go test ./... -count=1` (ok),
  `openspec validate publish-clears-stale-instance-ip --strict` (valid).
- [ ] 3.2 Independent review: `code-reviewer` (correctness and a patterns review against design/Anti-pattern.md,
  each finding recorded as fixed or rejected). At most two rounds; the main session stops after each round and waits
  for the user's go. LOW findings are recorded, not fixed.
- [ ] 3.3 The push E2E run after the change passes. Record the run ID.
- [ ] 3.4 A full Deploy Testbed run on the final commit (job summary says `full run`). Record the run ID.

## Workflow follow-up

- Release with `scripts/release.sh M278 <version>`, archive the change (syncing the instance-rebalancing spec, then
  `openspec validate --specs --strict`), and move the milestone's checklist and row to milestones-archive.md.
