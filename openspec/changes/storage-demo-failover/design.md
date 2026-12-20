# Design: The storage demo shows the volume failover again (M329)

## Context

See proposal.md, "Why", for the defect and the reproduction. Current shape of the demo (cmd/cca/command_run.go):

- `executeStorageDemoCommand` (:558) builds an in-memory store, registers `node-1..3`, starts the core controllers
  plus node-failure, drain, storage and the simulated cluster autoscaler, starts one simulator agent per node
  (`startStorageDemoAgentsWithNodeContexts`, :508), applies the demo config, sleeps
  `types.DefaultPostStartupSettleTime` (2 s), prints status and calls
  `simulateStorageNodeFailureAndWatchRecovery` (:529).
- That function looks once with `findNodeRunningService` (cmd/cca/command_chaos.go:148, no other caller), which
  returns `""` on a store error as well as on "not running". It then sleeps `types.DefaultEtcdDialTimeout` (a 5 s
  constant borrowed for the kill delay), stops the node's agent, calls the simulated provider's `ForceDetach` for
  `pgdata`, and loops on status until Ctrl+C. Nothing checks that the failover happened, and the process exits 0
  either way.

Timings that decide how long the demo must wait on current code:
- the scheduler's initial placement grace period, 10 s (scheduler/scheduler.go:30), whose end is acted on at the
  scheduler's next cycle; on the demo's quiet cluster that is the runner's 30 s resync (controllers/runner.go:31,
  M330 for the product side);
- the node lease timeout, 30 s (controllers/nodefailure.go:22), with a 5 s agent heartbeat (agent/agent.go:45);
- after the node is `unreachable`, rescheduling and the volume move take a few controller and agent cycles, plus at
  most one more resync.

Flows the demo shows (unchanged by this change): node failure recovery, section 13 of
design/runtime-invariant-flows.md, and exclusive volume ownership, Flow 41 (M326), with the attach path of Flow 26
(node-local home node) not used because the simulated provider's volume is network-attached. This change adds and
alters no flow.

## Goals / Non-Goals

**Goals:**
- One function runs the whole demo scenario and returns an error that names the step that did not happen; the
  command and the tests both call it.
- The timings that make a run slow can be shortened by a test without any test-only flag or environment variable
  in the shipped command.

**Non-Goals:**
- No change to the scheduler, the storage controller, the agent or the node-failure controller, their constants or
  their defaults. The demo only passes shorter values through setters that exist today, in tests.
- No change to `runDemoStatusLoop` or to the other demos.

## Decisions

### D1. The storage demo drops the simulated cluster autoscaler
User decision 2026-12-19 ("remove the autoscaler from the storage demo"). Its controller list becomes the core
controllers plus node-failure, drain and storage. Alternatives considered and not chosen with the user: rely on
M330 to stop the spurious demand (the demo would stay broken until M330 ships), or give simulated nodes their own
agent (larger change, touches `demo-distributed`).

### D2. A scenario function with a timings value
`runStorageDemoScenario(ctx, timings storageDemoTimings, output io.Writer) (storageDemoOutcome, error)` does what
`executeStorageDemoCommand` and `simulateStorageNodeFailureAndWatchRecovery` do today, up to the completion line.
`storageDemoTimings` holds:

| Field | Shipped value | Why the test shortens it |
|---|---|---|
| discovery deadline | `storageDemoDiscoveryDeadline` = 60 s (10 s grace + 30 s resync + margin) | run time |
| failover deadline | `storageDemoFailoverDeadline` = 90 s (30 s lease + 30 s resync + margin) | run time |
| kill delay | `storageDemoKillDelay` = 5 s (replaces the borrowed `DefaultEtcdDialTimeout`) | run time |
| observation poll interval | `storageDemoPollInterval` = 1 s | run time |
| scheduler grace period | not set: the scheduler keeps its default | set to about 1 s, never 0, so the test still crosses a grace period |
| node lease timeout, agent heartbeat | not set: controller and agent defaults | set to about 2 s and 200 ms |
| runner resync interval | not set: runner default | set to about 1 s |

"Not set" is the zero value, and the scenario calls the existing setters (`SetPlacementGracePeriod`,
`NodeFailureController.LeaseTimeout`, `SetHeartbeatInterval`, `SetResyncInterval`) only for a non-zero value. A
zero grace period cannot be asked for through this value; no caller needs it, and a test must not skip the grace
period. The shipped command builds `defaultStorageDemoTimings()`. The runner is started through a small variant of
`startControllerRunner` that applies a non-zero resync; the existing helper and its other callers stay as they are.

Clarification, user decision 2026-12-20 (not a design change): `storageDemoTimings` also carries `factStore` and
`statusAPIListenAddress`, test hooks that do not change the shipped command's behaviour; an empty status API address
starts no status API, so tests never bind 127.0.0.1:9770.

### D3. Observation reads facts, not a single lookup
`observeStorageDemoState(ctx, factStore) (storageDemoObservation, error)` reads, in one pass each poll:
instances (`types.ListInstances`), their placements (`placement/instance/{id}`), the nodes and their states, and
`pgdata`'s observed state, node and instance (`observed/volume/pgdata/{state,node,instance}`). A store error is
returned, not read as "not running". Discovery succeeds when a postgres instance is `running`, placed on a demo
node, and `pgdata` names that node and instance. The failover succeeds when the killed node is `unreachable`, and a
postgres instance other than the first is `running` on another demo node, and `pgdata` names that node and
instance. It replaces `findNodeRunningService`, which is deleted (no other caller).

Alternative considered: keep `findNodeRunningService` and add separate checks. Rejected: it hides store errors
behind `""`, and the failure line has to name the state that was seen.

### D4. Failure is an error that names its step; the exit status is set in one place
The scenario returns a `storageDemoStepError` with the step (`postgres not running`, `node not unreachable`,
`postgres not rescheduled`, `volume not moved`) and what was last observed (instance state and placement, node
state, volume state, node and instance). On a store read error during polling, the scenario keeps polling until the
deadline and reports the last error with the step, so a passing read later still succeeds.

`executeStorageDemoCommand` becomes `runStorageDemoCommand(ctx, timings, output) int`: it prints
`Storage demo failed: <step>: <observed>` and returns `storageDemoFailureExitCode` (1) on error, runs the existing
status loop and returns 0 on success, and returns 0 when interrupted. `main.go` passes the code to `os.Exit` after
the function's deferred cleanup has run. An interrupt (context cancelled) before the end returns
`context.Canceled`, which prints neither line.

### D5. Tests at two levels
- In-package (`package main`, `cmd/cca/command_run_storage_demo_test.go`): the full failover, the own-nodes check,
  and the failure paths, with shortened timings (each run in a few seconds). The own-nodes check records every node
  key it sees on each poll, so a node added and removed in between would still be caught on the next poll; polls
  are every 100 ms in the test.
- Postgres never runs: the test registers the demo nodes with capacity below postgres's 1000m request, through the
  same scenario with a node-capacity override field that only the test sets (zero means the shipped
  `registerSimulatedNodes` capacity). Alternative considered: stop all agents, which would leave postgres placed
  but `pending`; both are kept as sub-cases if the first proves flaky, since the spec only requires that it never
  runs.
- Binary (`package main_test`, `cmd/cca/command_demo_storage_test.go`): runs the built `cca demo-storage` with its
  shipped timings, waits for the completion line within the sum of the shipped deadlines plus a margin, sends
  SIGINT and expects exit 0. About 70–90 s; skipped with `-short`, like the other process tests.

## Failure cases

| Case | What the demo does |
|---|---|
| Postgres never placed or never `running` before the discovery deadline | failure line naming the instance state and placement; exit 1 |
| Killed node stays `alive` past the failover deadline | failure line `node not unreachable`; exit 1 |
| Node `unreachable` but no new postgres `running` | failure line `postgres not rescheduled`, with the new instance's state and placement; exit 1 |
| New postgres `running` but `pgdata` still names the old node or instance | failure line `volume not moved`, with the volume's state, node and instance; exit 1 |
| Store read error on every poll until a deadline | failure line with the step and the last read error; exit 1 |
| `ForceDetach` on the simulated provider fails | logged as today; the failover check then reports what it sees |
| Ctrl+C at any point | stops, prints neither line; exit 0 as today |

## Store keys, writers and per-cycle output

The demo writes no store keys itself beyond `lang.Apply` and node registration, which exist today. It reads:
- `observed/instance/{id}/*` and `derived/instance/{id}/*` (agents, instance and failure controllers);
- `placement/instance/{id}` (scheduler);
- `observed/node/{id}/*` (node registration, node-failure controller);
- `observed/volume/pgdata/*` (agent attach in one write since M320, storage controller).

Reads only, so no fencing is needed; a poll can see facts from different revisions, which the deadline absorbs (the
next poll sees the later state). No controller or agent is added or changed, so the per-cycle output and the
runner's change budget are unchanged; removing the cluster autoscaler only removes its writes.

## Risks / Trade-offs

- [A future product change slows placement or failover past the deadlines] → the demo then fails visibly with the
  step, which is the purpose; the deadlines are named constants with their arithmetic in a comment.
- [The binary test adds about 90 s to `go test ./cmd/cca/`] → it runs in parallel with the package's other process
  tests and is skipped with `-short`. Without it, nothing executes the shipped timings.
- [M330 changes the grace period's end from the next resync to its deadline] → the demo only gets faster; the
  deadlines and tests stay valid.
- [Timing flakiness in the in-package tests] → shortened timings keep their ratios (heartbeat well below lease,
  poll below everything); deadlines in tests are generous multiples. A test that fails and passes without a code
  change is recorded as a test bug, never rerun until green.

## Migration Plan

None. The demo runs on an in-memory store; no data, flag or API changes. Rollback is reverting the commits.
