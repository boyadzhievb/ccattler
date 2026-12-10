# Design

Approved by the user on 2026-12-10: the revised proposal for M266 + M298 (bug bundle 2), D1 to D5 as written here,
including D5 (found by the consumer audit) and the buffer minimum of 1 in D4.

## Context

Call graphs: [INSTANCE_LIFECYCLE_GRAPH.md](../../../design/graphs/INSTANCE_LIFECYCLE_GRAPH.md) and
[CALL_GRAPH.md](../../../design/graphs/CALL_GRAPH.md) (`publishInstanceStateWithIPHandling` →
`publishInstanceStateUnlessStopped`), [CONTROLLER_DATA_FLOW_GRAPH.md](../../../design/graphs/CONTROLLER_DATA_FLOW_GRAPH.md)
and [HA_GRAPH.md](../../../design/graphs/HA_GRAPH.md) (`attemptSingleReconciliation` →
`buildReconciliationTransaction`; the event projector's watches), [AUTHZ_GRAPH.md](../../../design/graphs/AUTHZ_GRAPH.md)
(team watch → `tenant.OpenTeamFactStream`).

Flows in [runtime-invariant-flows.md](../../../design/runtime-invariant-flows.md) that this change alters:
- Flow 34, "Agent state publish" (M241 2i.1, by CAS, never over a stop): adds "and only what changed".
- Flow 35, rule "every per-instance observed write is guarded by placement": its audit no longer exempts state and
  node from the unchanged-put check.
- Flow 25, team stream close frame: a replay that does not fit is one more way a team stream misses events.

Current state, verified in the code on 2026-12-10:
- **Agent.** For every placed instance, each cycle ends in `publishInstanceStateWithIPHandling`. It filters the
  identity facts and the same-cycle facts with `dropNoOpChanges` (M267; a failed read keeps the put) and calls
  `publishInstanceStateUnlessStopped` (`agent/agent.go:2189`). That reads the state, returns if it is `stopped`, and
  otherwise always commits `Transaction(compare state revision + placement guard, put state, put node, the filtered
  facts)`. So state and node are written every cycle; everything else is already written only when it changed.
- **etcd.** `EtcdStore.Put` reads first and skips an unchanged value (`store/etcd.go`). `EtcdStore.Transaction` sends
  the puts as they are, and etcd bumps the revision and emits an event for each.
- **Memory store transactions.** `transactionWouldMutateState` (`store/memory.go:498`) and `executePutOperation`
  (`:539`) skip unchanged puts (no revision, no event). So the memory store hides what etcd does.
- **Runner.** `attemptSingleReconciliation` (`controllers/runner.go:479`): one snapshot read of every watched prefix
  (`ScanPrefixesAtOneRevision`, M265) → reconcile → `enforceWriteDomain` → `validateAndCapChanges`
  (`MaxTransactionChanges` = 60) → `buildReconciliationTransaction` (a revision guard per changed key that was
  scanned, a create-only guard otherwise, plus input-key guards) → `Transaction` → post-commit operations. A
  reconcile with no changes also runs the post-commit operations; one whose changes all fall to the write-domain
  check does not.
- **Memory store watch replay.** `MemoryStore.Watch` (`store/memory.go:372`) holds `eventMutex`. Broadcasts take the
  same lock, so no live event lands between the replay and the watcher's registration. With `StartRevision` set and
  the history available, it sends each matching history event with a non-blocking send into a new channel of
  `watchChannelBufferSize` (default 256) and drops the rest without a marker (`:391-397`). History older than the ring
  buffer (4,096 events) gets `EventCompacted` and a closed channel.
- **Live delivery** on both stores goes through `deliverWatchEvent` (`store/watch_delivery.go`, M230): after a drop
  the marker is owed and is sent before the next event that fits.
- **Consumers of a watch from a past revision** (all `StartRevision` uses outside `store/`):
  - `tenant.OpenTeamFactStream` (`tenant/team_fact_stream.go:93`, called from `api/server.go:895`): watches from
    its snapshot revision + 1. `TeamStreamFilter.AdmitEvent` turns `EventOverflow` or `EventCompacted` into
    `ErrTeamStreamMissedEvents`; the stream ends with the close frame and `cca watch` exits non-zero (Flow 25).
  - `EventProjector.watchPrefixWithReconnect` (`controllers/event_projector.go:96`): opens the watch again from the
    last processed revision + 1. On `EventOverflow` or `EventCompacted` it resyncs from a scan and opens a new watch
    from the resync revision + 1. Every watch uses the projector's run context, so a watch it stops reading after a
    marker stays open until the projector stops.
- `PublishAliveState` (node state) runs only at agent start (`agent.go` `Run`), so it is not a per-cycle write.

Store keys this change reads or writes, their other writers and fencing:

| Key | This change | Other writers | Fencing |
|---|---|---|---|
| `observed/instance/{id}/state` | the agent's publish writes it only when it changed | agent: `publishRemovedInstanceState` (`stopped`), `markMovedInstancePending` (`pending`); controllers through the runner (failure: `failed`; instance, rollout, job: `stopped`); API stop and restart (plain `Put` of `stopped`) | the publish compares the state revision it read, so a write after the read fails it; a skipped publish writes nothing. Controllers: runner revision guards. API: unfenced `stopped`, which the agent never overwrites (the compare). |
| `observed/instance/{id}/node` | written only when it changed | source and target agents (publish; `markMovedInstancePending` compares it) | in the publish transaction: state revision compare and placement guard |
| any key a controller proposes | unchanged puts dropped before commit | as today | runner guards as today, built for the remaining changes |

Worst-case output per cycle: the agent's publish stays at most `maxInstanceFactChangesPerTransaction` (100) changes
plus its compares; this change only removes changes. In the runner, dropped puts do not count against the 60-change
budget, and fewer changes mean fewer guards, so the etcd limit of 128 operations is unaffected. The memory store and
the watches write no keys.

## Goals / Non-Goals

**Goals:**
- No per-cycle write of an unchanged instance state or node by the agent.
- No commit of an unchanged put proposed by any controller, whatever the controller does.
- Unit tests on the memory store see the writes etcd would see, so the next write loop fails a test.
- A watch from a past revision on the memory store never loses events without a marker, and the marker never waits
  for a later write.
- Every consumer of such a watch handles the marker as its first event by resyncing and opening a new watch.

**Non-Goals:**
- An etcd write-rate metric or alert.
- Changing `EtcdStore.Transaction` to skip unchanged puts: it cannot know the current value atomically without a
  per-key value compare and an else branch, which changes its semantics for every caller.
- Changing live delivery or etcd's watch forwarder (see Known limit).

## Decisions

### D1. The agent compares before it writes

`publishInstanceStateUnlessStopped` already reads the stored state for its revision compare. It leaves out the state
put when that read's value equals the observed state, and the node put when the stored node already names this node
(one more read, through `dropNoOpChanges`, so a failed read keeps the put). When neither put remains and the filtered
facts are empty, it returns true without a transaction: the store already holds what the publish would write. Otherwise
it commits the remaining puts in the same transaction as today: the state revision compare (also when the state put
was left out, so a concurrent stop still wins) and the placement guard. This is the kubelet status manager's rule
(send only a changed status). The M267 audit's exemption for state and node (`checkNoUnchangedPuts`) is removed, so the
audit now enforces it.

Alternative: a per-agent cache of the last published state. Rejected: another component may change the state in the
store (a controller stop, an API stop), and the read is already there.

### D2. The runner drops unchanged puts

In `attemptSingleReconciliation`, after `enforceWriteDomain` and before `validateAndCapChanges`, a new
`dropUnchangedPuts(changes, allFacts)` removes every put whose key is in the scanned facts with a byte-equal value.
Deletes, puts of unscanned keys and changed values pass. If nothing is left, no transaction is sent, and the pending
post-commit operations run as for a reconcile with no changes (a controller such as the cloud load balancer that
proposed only unchanged puts used to reach them through a commit). Dropped puts do not count against the 60-change
budget. A put outside the controller's write domain still fails, because the domain check runs first.

Why it is safe without a guard for the dropped key: the key was scanned, so it is under one of the controller's watched
prefixes, read at the reconcile's one revision (M265). If another writer changes it after the scan, that write wakes the
controller, which proposes its value again, now as a real change. A group (`Change.Group`) that loses an unchanged
member still commits the rest atomically; the dropped member already holds the wanted value.

Checked: no controller depends on a re-put to bump a revision (leases and heartbeats are written outside the runner:
`controllers/leader.go`, `agent/telemetry.go`). Task 2.2 repeats the check with a grep over every controller's
`store.OpPut` changes whose value is a timestamp or counter.

Alternative: rely on each controller to compare before it proposes (as the scheduler does since M243 3g.1). Rejected as
the only defence: it is the rule that failed in F1, and nothing enforces it. The controller-side checks stay; they also
save the work of building the change.

### D3. The memory store behaves like etcd for unchanged puts in transactions

`executePutOperation` writes an unchanged value like a changed one (new mod revision, same create revision, a put
event), and `transactionWouldMutateState` counts an unchanged put as a mutation. `MemoryStore.Put` keeps its skip. The
scheduler test's `etcdLikeStore` wrapper (M243 3g.1) becomes redundant and is removed (no dead code); its test keeps
working on the plain memory store.

Expected fallout: tests whose code under test commits unchanged puts through a transaction now see extra events or
revisions. Each such failure is classified: a real write loop is fixed in this change (bugs first); a test that only
assumed the old memory-store behaviour is adjusted, with one line in tasks.md per test. If the fallout exceeds about ten
tests or reaches into unrelated subsystems, stop and report before changing them.

### D4. A replay is delivered whole or replaced by one overflow marker

Approved by the user on 2026-12-10 ("all or overflow"). In `MemoryStore.Watch`, still under `eventMutex`, the replay
first collects the matching history events, then:

| Replay size | Delivered |
|---|---|
| Below the channel's capacity | every replay event, in order |
| Exactly the channel's capacity | every replay event, in order, with no overflow marker |
| Above the channel's capacity | one `EventOverflow` and no replay event: never a partial replay |

The channel is new and empty, so these sends cannot fail. The marker goes into it before `Watch` returns, so the
consumer gets it without any later store write. The watcher is then registered as today, and live events follow the
marker in the channel, so the live ordering contract holds: a marker comes before any event delivered after a loss. An
unavailable history keeps today's `EventCompacted` and closed channel. `SetWatchChannelBufferSize` raises a value below
1 to 1, so the marker always fits (every caller passes 256 or more).

The store contract (`store/store.go`: `Watch`, `WatchOption.StartRevision`) states the rule and what a consumer must do
with the marker: treat the stream as broken, discard its incremental state, resync from a fresh snapshot and open a new
watch, never carry on with events from the old stream.

Alternatives, rejected:
- The marker owed until the next event, as in live delivery: on an idle store the consumer never learns of the gap.
- A partial replay followed by the marker: the consumer must resync anyway, so the partial events are useless.
- A channel sized to the replay (up to the 4,096-event history): no marker ever, but each watch could hold 16 times its
  configured buffer, and the configured size would stop meaning anything.

### D5. Consumers resync on the marker and release the old watch

Audit of the two consumers above, against the rule in D4:
- **Team watch:** already ends the stream on the marker, so the client resyncs and opens a new stream. Task 2.7
  confirms that ending the stream cancels its store watch.
- **Event projector:** already resyncs from a scan and opens a new watch, but leaves the old one open. Found by this
  audit (2026-12-10): after D4 every replay that does not fit adds one such watch. Each watch it opens gets its own
  child context, cancelled when the projector stops reading it (marker, closed channel), so the store releases the
  watcher (memory store) or the watch stream and its forwarding goroutine (etcd).

Each consumer gets a test in which the first event of a watch from a past revision is the overflow marker (spec
`fact-store-watches`).

### D6. Dependency security upgrade (scope added by the user on 2026-12-10, "do B")

Decision recorded during apply, after review round 2 and the push runs on dbcb04b. Trivy code-scanning alerts #29
(CVE-2026-97044, IDNA conversion of a long invalid hostname uses excessive CPU) and #30 (CVE-2026-97047, a backend
returning very many trailers makes a reverse proxy use excessive CPU) flag `golang.org/x/net` v0.62.0, fixed in
v0.64.0. Both were first raised on 2026-12-09, before this change. Their texts name the standard library
(`net/http`, `net/http/httputil`), and Go 1.26.12 (2026-12-08) carries security fixes to `net/http`; CCattler's
service proxies (`network/userspace_proxy.go`, `network/cookie_proxy.go`) use the standard `httputil.ReverseProxy`
towards workload backends. Options put to the user: A, a separate milestone next; B, fold the upgrade into this
change. The user chose B.

The upgrade: `golang.org/x/net` to v0.64.0 (it raises `golang.org/x/crypto` to v0.60.0; nothing else unless `go mod
tidy` requires it) and the `go` line in `go.mod` to 1.26.12, which every CI workflow reads (`go-version-file`). No
CCattler code changes. Proven by executed checks, not by a review: `go mod verify`, gofmt and golangci-lint, `go test
-count=1 ./...`, `govulncheck ./...`, the push runs on the upgrade commit (E2E, Test, Trivy) with alerts #29 and #30
closed, and the closing full Deploy Testbed run on that commit. No third review round: the two rounds the rules allow
are used, and the upgrade changes no CCattler code (main session, under the CLAUDE.md round limit).

## Failure cases

| Case | What happens |
|---|---|
| A controller or the API stops the instance between the agent's read and its decision to skip | The skipped publish writes nothing; the stop stays; the next cycle sees `stopped` (M241 rule unchanged). |
| Stored state differs from the observed one | Compare-and-swap with the changed puts, as before; on conflict the agent retries next cycle. |
| State unchanged, but node or another publish fact changed | One transaction with only the changed puts, still comparing the state revision and the placement guard. |
| Nothing to write, and the instance moved off this node meanwhile | No write. The publish reports success because the stored values match; later writes this cycle go through `writeGuarded`, whose placement guard fails; the next cycle's placement scan sees the move. |
| Reading the stored node fails | The node put is kept (as `dropNoOpChanges` does); the transaction decides as today. |
| A key changes between the runner's scan and its commit, and the controller's put of the old value was dropped | The change wakes the controller; it proposes its value again as a real change and commits it. |
| A dropped put was the only change of an atomic group | Nothing to commit for that group; the stored value already equals it. |
| Every change of a controller with post-commit operations is dropped | No transaction; the post-commit operations run, as for a reconcile with no changes. |
| Code relied on the memory store hiding unchanged transactional puts | Its test now fails; classified per D3 (fix the loop, or adjust the test). |
| Replay below or exactly at the channel's capacity | Every event, in order, no marker. A live event that arrives before the consumer reads a full channel is a live overflow (marker owed, M230). |
| Replay above the channel's capacity | Only the marker, at once; later live events follow it. The consumer resyncs and opens a new watch from its new snapshot revision. |
| History no longer holds `StartRevision` | `EventCompacted` and a closed channel, as today. |
| Writes keep outpacing a consumer's resync | Each new watch may overflow again; each round resyncs; no event is lost without a marker. Benchmark and load tests set buffers of 4,096 or more. |
| The event projector leaves a watch after a marker | Its child context is cancelled and the store releases the watch (D5). |

## Known limit (not changed here)

Live delivery on both stores, and etcd's replay through the same forwarder, owe the marker until the next event
(`deliverWatchEvent`): if the dropped event was the last one and the store then stays idle, the consumer does not learn
of the drop until something else is written under its prefix. Controllers are bounded by the runner's forced full
reconcile every 30 s (`defaultControllerResyncInterval`); a team watch is not. This predates this change and is to be filed as its own bug milestone (bugs first).

## Risks / Trade-offs

- D3 can surface many test failures at once. The stop-and-report threshold in D3 keeps this change from growing into
  unrelated fixes; anything large becomes its own milestone.
- D2 adds one map lookup per proposed change (the scanned facts are already in memory). O(n) in the scanned facts per
  reconcile, which the runner already pays.
- D1 adds one read of the node key per publish. Today's publish already reads the state and, through
  `dropNoOpChanges`, every identity fact; the writes it saves are far more expensive in etcd.
- D4 can turn a replay that used to deliver its first 256 events into a resync. The resync was owed anyway: the old
  behaviour silently lost the rest.
