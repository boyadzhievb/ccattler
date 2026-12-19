# Proposal: The storage demo shows the volume failover again (M329)

## Why

Milestone **M329 — The Storage Demo Exits Before Postgres Is Placed** (milestones.md, Phase 329).

`cca demo-storage` is the documented way to see a persistent volume survive a node failure (website
getting-started and examples, design/TESTING.md). Since M135 (3326154d) it prints "Could not determine which node
runs postgres. Exiting." and stops with exit status 0, so the failover it should show never runs and nothing
notices. Reproduced on 0ee1e996 on 2026-12-19; its parent commit 3326154d^ still got past discovery.

Two defects in the demo cause it:
- **The demo wires the simulated cluster autoscaler.** While the scheduler holds the first placement for its
  initial grace period, the autoscaler adds an agentless `auto-node-N` for every held instance. When the grace
  period ends, all four instances are placed on those nodes and never run. The demo does not need cluster
  autoscaling to show a volume failover. Why the autoscaler sees demand at all is a product defect, filed
  separately as M330.
- **The demo looks for postgres once, 2 s after the apply.** On current code placement starts 10–30 s after the
  apply, so a single early look can never succeed.

With the autoscaler removed and discovery that keeps polling, master completes the failover in a scratch
experiment: postgres runs on `node-1`, the kill marks `node-1` `unreachable` after the 30 s lease, `pgdata` is
attached on `node-2`, and the new postgres instance runs there. So the remaining storage and placement path works,
and the change stays inside the demo.

## What Changes

- The storage demo no longer runs the simulated cluster autoscaler (user decision 2026-12-19). Its cluster is the
  three nodes it registers, each with an agent.
- Discovery waits for a running postgres instance up to a named deadline that covers the scheduler's grace period
  and the runner's resync, instead of one look after 2 s.
- After the kill, the demo watches for the failover's observable steps (node `unreachable`, `pgdata` attached on
  another demo node, a new postgres instance `running` there) up to a second named deadline, and prints one line
  saying the failover completed, naming the volume and the old and new nodes. It then keeps printing status until
  Ctrl+C, as today.
- When postgres never runs, or the failover does not complete in time, the demo prints which step did not happen
  and exits with a non-zero status. It never exits 0 after a failure.
- Automated tests run the demo flow: the full failover, its two failure paths, and the shipped `cca demo-storage`
  binary with its real timings.
- The kill delay stops borrowing `types.DefaultEtcdDialTimeout` and gets its own named constant.

Nothing is breaking. The demo's config, nodes and output stay as they are, apart from the added completion or
failure line and the exit status.

**Out of scope:**
- **M330:** the scheduler recording instances held by the initial grace period as `insufficient_capacity`, the
  autoscaler counting that as demand, and the grace period ending only at the next resync. M329 does not depend on
  it, and its tests stay correct when M330 lands.
- The other demos (`cca demo`, `demo-distributed`, `demo-network`) and the in-memory `cca apply`, which keep the
  simulated autoscaler. `demo-distributed` shows the same agentless nodes; that symptom goes away with M330.
- Simulated nodes that start their own agent (option (c) of 2026-12-19, not chosen).
- Any change to the storage controller, the agent's volume handling or the scheduler.

No comparison with Kubernetes, Vault, Consul or AWS: the change is not architectural. It fixes a demo command's
wiring and its success criteria.

## Capabilities

### New Capabilities
- `demo-commands`: what the `cca demo*` commands must show and how they report success or failure. This change
  adds the storage demo's requirements; the other demos can move in later.

### Modified Capabilities
None. `persistent-volumes` and `volume-attachment` keep their requirements; the demo only uses them.

## Impact

- **Code:** `cmd/cca/command_run.go` (`executeStorageDemoCommand`, `simulateStorageNodeFailureAndWatchRecovery`,
  `startStorageDemoAgentsWithNodeContexts`), `cmd/cca/command_chaos.go` (`findNodeRunningService`, shared with
  chaos), `cmd/cca/main.go` (the exit status), `cmd/cca/helpers.go` (`runDemoStatusLoop`, unchanged).
- **Tests:** new in-package tests of the demo flow with short timings, and one `main_test` test that runs the
  built `cca demo-storage` with its real timings (about 90 s, skipped with `-short`).
- **Docs:** design/TESTING.md (the demo table and its test), website examples (what the demo prints at the end).
  The call graph gets a storage demo entry.
- **No store keys, APIs or flags change.** The demo uses an in-memory store.

**How it is proven done:**
- The new tests fail on the base commit (the binary test and the full-failover test report the missing failover),
  and pass after the change.
- `go test ./cmd/cca/...` with `-race`, gofmt and golangci-lint pass.
- A manual run of `cca demo-storage` on the dev host, recorded with its output, shows the completion line.
- The independent review from CLAUDE.md (correctness, then patterns).
- A full Deploy Testbed run closes the milestone (M231), as for every milestone. The demo does not run on the
  deploy cluster, so that run shows the change breaks nothing.
