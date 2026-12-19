# Proposal: The initial placement grace period is a real deadline, reported as itself (M330)

## Why

Milestone **M330 — Instances Held by the Initial Placement Grace Period Read as a Capacity Shortage**
(milestones.md, Phase 330). Found on 2026-12-19 while reproducing M329.

On a cluster with no placements, the scheduler holds the first placement for `initialPlacementGracePeriod` (10 s,
since M135) so that agents can register first. That hold has three defects:
- **The wrong reason.** While it holds, the scheduler writes `derived/scheduler/unplaced/{id}/reason` =
  `insufficient_capacity`, or `no_nodes` before any node is alive, for every held instance. The cluster autoscaler
  counts both as demand and asks for one node per held instance. In the local simulation modes, which run the
  autoscaler today, it adds an agentless `auto-node-N` for each. When the hold ends, the instances are placed on
  those nodes and stay `pending` forever (`cca demo-storage`, `cca demo-distributed`). On every cluster, operators
  see a capacity shortage that does not exist.
- **No deadline.** The scheduler checks the deadline only when it reconciles, and nothing wakes it at the deadline.
  Node heartbeats go to `lease/`, which it does not watch. If nothing the scheduler watches changes, the next cycle
  is the runner's 30 s resync, so the hold lasts up to about 40 s. The demo showed 30 s. On the deploy cluster on
  2026-12-19 the hold ended after 10.016 s, because some watched fact happened to change 16 ms after the deadline.
  That run shows the hold can end on time, not that it always does.
- **The start lives only in memory.** The grace start is a field of the scheduler. A server restart or a leader
  change starts the hold again from zero. When the hold ends with no node alive, the next cycle starts a new hold,
  so the reason flips between the hold and `no_nodes` every 10 s, and the autoscaler sees the demand only now and
  then.

## What Changes

User decisions of 2026-12-19: D1 A, also with no alive nodes; D2 A.
- **A new unplaced reason, `initial_placement_grace_period`.** While the hold is active, every held instance gets
  this reason, also when no node is alive, because the scheduler has not yet tried to place it. An instance whose
  service has an unreadable resource request keeps `invalid_resource_request`. The cluster autoscaler does not
  count the new reason as demand. When the hold ends, the scheduler places normally and writes the reason placement
  finds, `no_nodes` included, so autoscaling can react.
- **A controller can ask the runner for a cycle at a time it names.** A controller that implements a new optional
  interface reports its earliest outstanding deadline after every cycle, and the runner wakes it then, without a
  store change and without waiting for the resync. A watched change still wakes the controller at once. Each
  controller has one registered deadline, with its own timer. The controller's next report replaces it, and no
  report or a zero time clears it. One controller's report never changes another's, so the earliest registered
  deadline across all controllers is the first wake, and a deadline wake runs only its own controller. Shutdown
  stops the timers. An overdue deadline is throttled: it gets a cycle no sooner than a short minimum delay after
  the previous cycle, and a controller never has more than one pending wake.
  Controllers that do not implement the interface run exactly as today.
- **The scheduler uses it for the grace deadline only.** While it holds, it reports the grace end, and no deadline
  otherwise.
- **The grace start is a persisted fact,** `derived/scheduler/initial_placement_grace/started_at` (Unix
  milliseconds). The scheduler writes it when a hold starts and computes the deadline from it in every cycle. A
  restarted server or a new leader continues the same hold rather than starting a new one. The fact is deleted
  once placements exist or no instance waits, so a later fresh start gets a new hold. A hold that ended with no node
  alive does not start again: the reason stays what placement finds.
- **Tests and docs:** tests for every scenario in the specs, including an integration test of the real runner and
  scheduler on an unchanged store. Updates to the scheduling and controller graphs, design/scheduler-rebalancing.md,
  design/etcd-schema.md and the unplaced-reason lists.

## Out of scope

- **Other time-based waits that also rely on the 30 s resync,** such as a rollout's `min_healthy_time`
  (CONTROLLER_DATA_FLOW_GRAPH.md). They could use the new deadline later; each needs its own milestone.
- **The length of the grace period** (10 s) and when a hold applies (only with no placements) stay as they are.
- **M329, the storage demo.** It drops the autoscaler and waits with its own deadlines, so it does not depend on
  this change.
- **`cca server` running the cluster autoscaler** (M260 decided it does not), and any change to cloud providers.

## Comparison

- **Kubernetes:** controller-runtime lets `Reconcile` return `Result{RequeueAfter: d}`. The work queue then requeues
  the object at that time, and a watch event requeues it sooner. The scheduler marks unschedulable pods with the
  `PodScheduled=False` condition and a reason, and the cluster autoscaler only acts on pods the scheduler has
  actually tried and found unschedulable. That matches D1: no demand before the first attempt.
- **Consul and Vault:** periodic work runs on timers per subsystem, such as anti-entropy and lease expiry, which
  start from times kept in the persisted state, so a leader change continues them rather than starting over.
- **Here:** we keep facts as the source of truth. A controller only reports when it next needs to look, computed
  from facts, and the runner owns the timer. A timer that is lost on restart costs nothing, because the next
  leader recomputes the deadline from `started_at`.

## Capabilities

### New Capabilities
- `initial-placement`: when the scheduler holds the first placement, how long the hold lasts, measured from a
  persisted start; the reason held instances report; and that cluster scaling does not count them.
- `controller-runner`: when the runner runs a controller beyond watch events and the resync, namely at a deadline
  the controller reports, and how such deadlines behave on replacement, in the past and at shutdown.

### Modified Capabilities
- None. `resource-requests` keeps its unplaced-fact and cluster-scaling requirements unchanged, and the new reason
  is one more value under them.

## Impact

- **Code:** `controllers/runner.go` (optional interface, per-controller timer in the select loop),
  `scheduler/scheduler.go` (hold from the persisted start, new reason, deadline report, injected clock for the
  hold), `types/state.go` (new reason), `types/keys*.go` (new key and scan prefix). `controllers/clusterscale.go`
  counts only `insufficient_capacity` and `no_nodes`, so it needs no change. A test confirms it.
- **Store:** one new scheduler-owned key, added to the scheduler's watched prefixes. At most one put when a hold
  starts and one delete after it ends.
- **Risk:** the runner runs every controller. The interface is optional and the timer lives in each controller's
  own loop, so controllers that don't implement it keep today's code path. Tests check that a deadline cycle is an
  ordinary full reconcile and that no repeated cycles follow the deadline.

## How done is proven

- The new tests are recorded failing on the base commit (or passing, recorded as guards), then pass. This includes
  the integration test in which the real runner places an instance within the grace period plus a small margin,
  with the resync set to an hour and nothing else changing.
- `go test -race` on the changed packages, the full `go test ./...` with and without `etcd_integration`, gofmt and
  golangci-lint.
- `cca demo-distributed` creates no `auto-node-N`, recorded from a manual run.
- On the deploy cluster: the closing run's server journal shows the hold ending within 1 s of its 10 s deadline.
- `code-reviewer` (Opus, high), with the patterns review. A `security-audit` is not needed: nothing in this change
  touches auth, secrets, enrollment or the network.
- A full Deploy Testbed run (`full run`) on the closing commit.
