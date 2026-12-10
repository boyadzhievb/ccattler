# Proposal

Milestones (bug bundle 2, user decision 2026-12-09):
- **M266 — Agents Rewrite Unchanged Instance State Every Second** (milestones.md Phase 266, bug).
- **M298 — Memory Store Watch Replay Drops Events Silently** (milestones.md Phase 298, bug).

## Why

**M266.** On the deploy cluster, `cca watch observed/instance/` counted 20 puts of an unchanged
`observed/instance/{id}/state = running` per running instance in 20 seconds (M262 testbed check, 2026-11-23). Each
agent cycle (about once a second) publishes the state of every running instance through
`publishInstanceStateUnlessStopped` (`agent/agent.go`, M241 2i.1). It commits a guarded transaction that puts `state`
and, since M267, `node`, even when neither changed. etcd gives every committed put a new revision and a watch event,
so 1,000 running instances mean 2,000 etcd writes per second, and every controller watching `observed/instance/`
(scheduler, rollout, endpoints, cluster scaling, instance GC and more) is woken for nothing. M267 already drops
unchanged values from every other agent write of instance facts (`dropNoOpChanges`, `agent/placement_guard.go`); only
state and node are left.

The same class of bug has two more doors:
- **Controllers:** the runner commits a controller's changes in one transaction (`controllers/runner.go`), so a
  controller that proposes an unchanged put also writes and wakes everything watching that key, itself included.
  M243's testbed finding F1 (the scheduler re-putting unplaced facts, about 80 puts/s) was exactly that, fixed in the
  scheduler only.
- **Tests:** `EtcdStore.Put` skips unchanged values, but etcd transactions do not. `MemoryStore` skips unchanged puts
  in transactions too (`store/memory.go`, `executePutOperation`), so no unit test on the memory store can see this
  kind of write loop. M243 3g.1 needed a test-only `etcdLikeStore` wrapper to prove F1, and M267's write audit has to
  exempt state and node from its unchanged-put check (`checkNoUnchangedPuts`).

**M298.** `MemoryStore.Watch` with `StartRevision` copies the matching history into the new watch's channel with
non-blocking sends and silently drops whatever does not fit the channel (256 events by default; the history holds up
to 4,096) (`store/memory.go`, `Watch`). The store contract promises an `EventOverflow` marker to a consumer that
misses events (`store/store.go`, `Watch`). Two production consumers watch from a past revision: the team watch
(`tenant.OpenTeamFactStream`, called from `api/server.go`, M296) and the controllers' event projector when it opens a
watch again (`controllers/event_projector.go`, `watchPrefixWithReconnect`). On the memory store (tests and the
single-process modes) either can lose events without knowing.

How others solve it:
- **M266:** Kubernetes avoids it at both ends: the kubelet's status manager only sends a changed pod status, and the
  API server treats an update that changes nothing as a no-op (no new resourceVersion, no watch event).
- **M298:** a Kubernetes watch from a resourceVersion the server can no longer serve gets `410 Gone`, and a watcher
  that falls too far behind is closed. In both cases the client lists again and opens a new watch; it never continues
  on a partial stream. etcd ends a watch from a compacted revision with a compaction error. D4 follows the same rule:
  the whole replay or a resync signal.

## What Changes

- **Agent (M266):** the state publish leaves out `state` and `node` when the stored values already equal them, and
  sends no transaction when nothing is left to write. A changed value is written as before: one transaction that
  compares the state revision (never over `stopped`) and the placement guard.
- **Runner (M266):** after the write-domain check and before capping, the runner drops a proposed put whose value is
  byte-equal to the value of the same key in the facts it scanned for that reconcile (one snapshot read since M265),
  like the Kubernetes API server's no-op update. A put of a key that was not scanned is kept. When every change is
  dropped, no transaction is sent and pending post-commit operations still run, as for a reconcile with no changes.
- **Memory store transactions (M266):** a put of an unchanged value inside `Transaction` gets a new revision and a
  watch event, as in etcd. `MemoryStore.Put` keeps skipping unchanged values, as `EtcdStore.Put` does. The scheduler
  test's `etcdLikeStore` wrapper and the M267 audit's state-and-node exemption are removed.
- **Memory store watch replay (M298):** a watch from a past revision gets its whole replay, in order, when it fits the
  watch's channel; otherwise it gets only an `EventOverflow` marker, at once, and no replay event. Live events after
  the marker follow it.
- **Consumers (M298):** every consumer of a watch from a past revision is audited and tested: an `EventOverflow` as
  its very first event makes it drop the stream, resync from a fresh snapshot and open a new watch. The event
  projector also releases the watch it stops reading before it opens the next one (D5, found by the audit).
- **Milestones (done 2026-11-23, kept):** the M265 text was corrected: input-key guards exclude read-only prefixes
  such as `observed/instance/` by design (`appendInputKeyGuards`); they are not capped.
- **Dependency security upgrade (added by the user on 2026-12-10, design D6):** `golang.org/x/net` v0.62.0 →
  v0.64.0 and Go 1.26.11 → 1.26.12, closing Trivy alerts #29 (CVE-2026-97044) and #30 (CVE-2026-97047), both
  CPU-exhaustion issues raised before this change.

Out of scope:
- Reading all watched prefixes at one revision (M265, released in v1.110.0-beta).
- Write-rate metrics or alerts for etcd; the deploy check in tasks.md measures the rate by hand.
- Agent writes that already skip unchanged values (`dropNoOpChanges` in `writeGuarded` and in the publish's own
  facts, `Put`, create-only transactions such as `created-at`) and `PublishAliveState`, which runs only at agent start.
- `EtcdStore.Transaction` skipping unchanged puts (design.md Non-Goals).
- Live delivery on both stores and etcd's replay: a dropped event's marker is owed until the next event
  (`deliverWatchEvent`, M230), so an idle store can leave a consumer unaware of a drop. The replay rule here does not
  change that. Recorded as a known limit in design.md, to be filed as its own bug milestone.

## Capabilities

### New Capabilities
- `fact-store-writes`: when components write facts: an unchanged value is never rewritten by the agent or through the
  controller runner, and the test store treats unchanged puts in transactions as etcd does.
- `fact-store-watches`: what a watch from a past revision delivers (the whole replay or an immediate overflow marker,
  never part of it) and what its consumers do with the marker.

### Modified Capabilities

## Impact

- `agent/agent.go` (`publishInstanceStateUnlessStopped`), `controllers/runner.go` (new filter before
  `validateAndCapChanges`), `store/memory.go` (`executePutOperation`, `transactionWouldMutateState`, `Watch`),
  `controllers/event_projector.go` (`watchPrefixWithReconnect`).
- Tests across packages that use `MemoryStore` transactions may start to see events they did not see before; each
  such failure is either a real write loop (fixed in this change) or a test that assumed the old behaviour (adjusted).
  `agent/instance_write_audit_test.go` loses its state-and-node exemption.
- Graphs: CALL_GRAPH, INSTANCE_LIFECYCLE_GRAPH (agent), CONTROLLER_DATA_FLOW_GRAPH, HA_GRAPH, EXTENSIBILITY_GRAPH
  (runner, event projector), AUTHZ_GRAPH (team watch) where they describe the changed behaviour.
- `go.mod` and `go.sum` (D6): `golang.org/x/net`, `golang.org/x/crypto` and the `go` line, read by every CI workflow.
- No API, DSL or store-key change. No BREAKING change.

## How it is proven done

- The tests named in the two spec deltas, each recorded failing before its implementation task, then passing.
- `go test -count=1 ./...` and `-race` on the touched packages.
- The deploy-cluster check by hand, `deploy-run:unchanged-state-writes` (tasks.md 3.2).
- A push E2E run, the independent reviews (CLAUDE.md), and a closing full Deploy Testbed run whose job summary says
  `full run`.
- D6: `govulncheck ./...` and the push runs on the upgrade commit, with Trivy alerts #29 and #30 closed.
