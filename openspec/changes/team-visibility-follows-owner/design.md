# Design

## Context

See proposal.md (Why). The current call trees are in `design/graphs/AUTHZ_GRAPH.md` (visibility and ownership,
lines 74-115):
- `handleState` and `handleWatch` call `requireWorkloadVisibility`, then `ScanVisibleToTeams` or
  `workloadVisibility.allowsFactKey`, which calls `tenant.IsFactVisibleToTeams`.
- `handleStatus` calls `buildStatusFromStore`, which calls `FilterServiceNamesByTeams`.
- Owners come from `ServiceOwnerMemo` (tenant/owner_memo.go) on the unaudited `Server.serviceOwnerStore` (M230 D12,
  group 13).

Flows: Flow 25 (API authorization) and Flow 32 (service names and fact keys) in
`design/runtime-invariant-flows.md`. Flow 25 gets the rules below.

Constraints from the code:

- **Store reads.** A store read gives one key (`Get`) or one prefix (`Scan`, `ScanWithRevision`). Each fact carries
  `Revision` (last modified) and `CreateRevision`.
  - `Transaction` evaluates its compares at one revision: key at a mod revision, or 0 for "absent".
  - With no operations it changes nothing and advances no revision (memory store: `transactionWouldMutateState`;
    etcd: a read-only txn). The authorized store checks read permission on compared keys.
  - `Watch` can start at a revision (`WatchOption.StartRevision`), replaying from there (store/store.go:90).
- **Instance mapping and job marker.**
  - An instance's service is `observed/instance/{id}/service`. A job instance also has
    `derived/instance/{id}/job_owner`.
  - The job controller writes both in one group, which the runner commits in one transaction
    (controllers/job.go:175).
  - Instance GC deletes every key of an instance in one group (controllers/instance_gc.go:187). The manual
    `/api/gc` does not: it deletes key by key, logs a failed delete and goes on (api/handler_gc.go:112).
  - Agents can only read `derived/instance/` (security/rbac.go:160), so only the job controller writes the marker,
    and only GC deletes it.
- **Watches.** `/api/watch` subscribes through the shared `WatchMultiplexer` in production
  (cmd/cca/command_server.go:657), whose `Subscribe(prefix)` can't start at a revision. A team stream that ends for
  missed events returns with no close frame (api/server.go:931), so the client sees a silent end. Flow 25 forbids
  that.
- **Status.** `/api/status` loads one snapshot of every family it shows (`loadStatusFactSnapshot`); `types.Instance`
  does not carry the job marker.

## Goals / Non-Goals

**Goals:**
- One attribution rule, used by all three surfaces, so state, watch and status can never disagree.
- Deny by default: a key family not listed as service- or instance-keyed is hidden from team readers.
- Classification that can't be fooled by a commit landing between two reads.
- No change for cluster-scope readers; a bounded, benchmarked cost for team readers.

**Non-Goals:**
- Changing the readable roots, the unreadable secret keys, or anything a cluster-scope reader gets.
- Attributing cloud load-balancer facts (`observed/cloud/loadbalancer/service/{name}/…`). They are service-keyed but
  stay hidden with the cloud family (user decision 2026-12-08): a service-looking key is not enough to make platform
  cloud state visible to a tenant.
- Changing who writes `observed/instance/{id}/service` (agent-writable until M181).

## Decisions

**D1. One classifier with an allowlist table.**
- `tenant` gets a table mapping each attributable key family to its splitter:
  - service-keyed: the `desired`, `effective`, `observed`, `derived`, `intent/user` and `intent/autoscaler` service
    facts via `SplitServiceFactKey`; `endpoint/service/` via `SplitServiceEndpointKey`; `network/vip/service/` via
    `SplitServiceVIPKey`;
  - instance-keyed: `observed/instance/{id}`, `derived/instance/{id}`, `placement/instance/{id}`,
    `placement/node/{node}/{id}`, `network/allocation/{id}` and `observed/telemetry/instance/{id}`.
- Every other key is unattributed and hidden from team readers.
- `IsFactVisibleToTeams` becomes: classify, find the service (directly, or through the instance by D2 or D3), check
  the owner.
- A guard test fails when a key family under a readable root is neither in the table nor on the explicit hidden list.

*Rejected:* a denylist of infrastructure families. It leaks any family added later, which is the defect this
milestone fixes.

**D2. Classify an instance from both keys at one revision (user decision 2026-12-08: a same-revision read, not read
order).** For one instance:
1. `Get` the mapping. Absent: the instance is unattributed and its fact hidden. Present: note its value S and mod
   revision R.
2. Run a compare-only `Transaction` that holds when the mapping is still at R and the marker is absent. If it holds,
   then at that one revision the mapping names S and there is no marker, so the instance is a service instance of S.
3. If it fails, `Get` the marker. Present: a job instance (only the job controller writes a marker). Absent: the
   mapping changed between steps 1 and 2 (an agent re-publish or a deletion), so start again from step 1. After 3
   attempts in all, the lookup has failed (D5).

How it handles the two orders the user named:
- **Job creation.** A creation committed before step 1 puts the marker at step 2's revision, so step 3 finds a job.
  A creation committed between steps 1 and 2 leaves step 1 without a mapping, so the fact is hidden.
- **Deletion.** A deletion committed before step 2 makes the compare fail and the retry finds no mapping.
- **Deterministic tests.** A store hook commits the creation, or the deletion, at each point between reads, on the
  single-key, scan and stream paths.

The rule needs one invariant: a marker is removed only in the same transaction as its mapping. D7 makes that hold
everywhere and a test enforces it.

*Rejected:*
- Read order alone (marker first or mapping first). Each order has an interleaving that shows a job instance (user
  review, 2026-12-08).
- A new authoritative classification fact per instance. The user named it as the fallback if the store can't read
  both keys at one revision, and it can. It would also add writes to three creation paths and a backfill for
  existing instances.

**D3. Scans classify instances from two scans tied to one revision.**
- A team scan whose prefix overlaps an instance family first scans the facts.
- Then it runs `ScanWithRevision("derived/instance/")` at revision R1, then `ScanWithRevision("observed/instance/")`
  at revision R2, with R2 ≥ R1. It keeps only marker and mapping keys.
- A mapping whose `CreateRevision` ≤ R1 has existed without a break from its creation to R2. A delete ends a key's
  incarnation, and re-creating it gives a new `CreateRevision`. So the mapping existed at R1.
- The marker scan says whether the marker existed at that same revision. Both keys are therefore known at R1: marker
  present means a job; marker absent means a service instance of the name in the mapping.
- An instance whose mapping was created after R1 goes through D2 if one of its facts is in the result.
- The kind is fixed at R1. The name is the mapping value as read, which only an agent could change (M181).
- A failed scan answers 500 (Flow 25: a store error is never an empty answer).
- A single-key read uses D2 directly.

*Rejected:*
- D2 for every instance in a scan: 2N round trips, 1,200 at the 600-instance limit.
- Batched compare transactions: they hit the 128-operation transaction limit, and a failed batch doesn't say which
  instance changed.

**D4. A team stream snapshots first, then watches from the next revision (user condition 2026-12-08).**
- **Snapshot.** In this order:
  1. the owners it follows, when the prefix covers owner keys (M230's `followedOwnerScanPrefix`), at R0;
  2. the markers at R1;
  3. the mappings at R2 (D3 classification).
- **Subscription.** A direct store watch with `StartRevision` = the first snapshot's revision + 1 (R0 + 1, or R1 + 1
  when no owners are followed). The multiplexer can't start at a revision, so team streams don't use it; cluster
  streams still do.
- **Replay.** Events replayed between that revision and R2 can't mislead the filter:
  - owner events apply in revision order to a memo that was exact at R0;
  - a table entry holds for an instance created by R1, whatever happens after;
  - an instance created after R1 is resolved by D2 at its first event and kept.
  - *Superseded in part by D9 (review round 1):* "whatever happens after" and "kept" assumed instance IDs are
    never reused, which M211's ID collision breaks. Every put is now checked again.

  Owners outside the prefix are read at each lookup, as in M230. For team streams this replaces M230 D12's order
  (scan after subscribing).
- **Retention.** An instance's attribution stays until the stream has processed every event of the revision that
  deletes the instance's `observed/instance/{id}` key: the instance itself, which GC deletes with all its keys. The
  mapping's own delete never drops it. On a prefix that doesn't carry that key, the entry stays for the stream's
  life, bounded by the M216 lifetime cap and token expiry.
- **Compaction.** A start revision that was compacted ends the stream (D5).

*Rejected:*
- Subscribing through the multiplexer and scanning afterwards (M230's order). An instance deleted between the two is
  missing from the table, so its own delete would be hidden.
- Replay inside the multiplexer: a per-subscriber history buffer in a shared component, for one caller.

**D5. A forced end of a team stream is reported.**
- A team stream ends when it may have missed an event (dropped, overflow, compaction) or when a lookup fails (D2
  out of attempts, or an owner, marker, mapping or scan read error).
- Before closing it sends the M216 close frame (`event: closed`, api/stream_reauthorization.go:265) with the reason
  "events may have been missed; reconnect". `cca watch` already reads close frames (cmd/cca/command_status.go:2080),
  prints the reason and exits non-zero.
- This also gives M230's missed-event end the frame it lacks.
- In a single read a lookup error hides the fact (a key answers 404), as in M230; a failed scan answers 500 (D3).

**D6. Status reuses its snapshot.** For a team reader, `buildStatusFromStore` filters with the D1 rule over the
snapshot it already has. A snapshot is one consistent read, so D3's argument applies to it.
- Instances: service instances of owned services only.
- Networking and endpoints: by visible service names.
- Secrets (user decision 2026-12-08): only secrets granted to a visible service, each with only its visible
  grantees. Today `collectSecretStatus` lists every secret and filters only `granted_to` (api/status.go:505-519).
- Volumes and cloud identities: nil.
- Node entries: aggregate health only (ID, state, CPU and memory capacity, availability and utilization, and the
  count of the team's own placed instances, which comes from the filtered list).
  - A test pins that JSON field set for team readers, so a field added to `NodeStatus` later can't reach them
    unclassified.
  - Images and other per-node inventory are never in it.

**D7. `/api/gc` deletes each instance in one transaction (D3 and D7 confirmed by the user 2026-12-08, with the test
details below).** It deletes all of an instance's keys in one `Transaction`, as instance GC's group does.
- **All or nothing.** A failed or refused transaction leaves the marker, the mapping and every other instance fact
  untouched. It is logged, and the instance is not reported as deleted.
- **Stale-scan fencing**, as the runner does it (controllers/runner.go:620-686):
  - each scanned key of the instance (observed, derived and placement) is compared at its scanned mod revision, so
    a change after the scan (a new state, a re-written mapping) makes the transaction fail and the instance is
    skipped;
  - `network/allocation/{id}` is deleted unguarded, as instance GC does.
  - About 15 to 30 keys mean at most about 60 compares and deletes, within the 128-operation limit.
- **Exact key boundaries.** An instance's keys are its exact prefix or that prefix followed by `/`. The current
  `collectInstanceFactKeys` already does this for both observed and derived facts (api/handler_gc.go:194, :199); a
  test (`a1` next to `a10`) keeps it so.
- *Superseded by D11 (review round 1):* the source scan below proved bypassable. The rule is now enforced at the
  store boundary, and only the behavioural subtests stay.
- **Closed-world test.** `controllers/TestJobMarkerIsDeletedOnlyWithItsMapping` exercises instance GC and `/api/gc`.
  Its source guard covers every path that can delete the job marker: a delete of the `job_owner` key, or a delete of
  keys taken from a `derived/instance/` scan, which can include the marker. Such a delete fails the guard when it is
  outside those two paths, or when the same transaction or change group does not also delete the mapping. It covers
  both a direct `Delete` and a delete inside a transaction or change group.
  - *Decision 2026-12-08 (user, option A):* the guard was first worded for any `derived/instance/` delete. That
    wording fails on existing correct single-key deletes of other derived keys (controllers/failure.go:401-402,
    controllers/instance.go:472, :477, controllers/nodefailure.go:300), so it was narrowed to the marker, which is
    what the invariant protects.
  - *Decision 2026-12-08 (user, option A):* the guard found a third marker-deleting path, the tenant garbage
    collector's `DeleteTenantResources` (tenant/garbage_collector.go:92), which deletes key by key. It has no
    production caller, but it gets no exception. It deletes each instance's keys (marker, mapping and the rest) in
    its own transaction, fenced on the scanned revisions like `/api/gc`. On a conflict or error it leaves that
    instance whole and never falls back to single deletes. The owner-read deletion behaviour and its tests stay,
    and so does `CollectTenantResources`. Whether to wire the collector in or remove it is M299, not M296.
- **Grant (2026-12-08, the user did not object).** The api-server role gets delete on `network/allocation/`
  (security/rbac.go:272); before, it could only read `network`, so `/api/gc`'s allocation delete was always refused.
  `security-audit` reviews the grant in 8.5.

**D8. A canary matrix over every route (user decision 2026-12-08).** The secret-name leak got through because
isolation was tested surface by surface. CLAUDE.md asks for a test, not only a rule, when an invariant keeps
breaking, so one in-process test, `api/TestTeamReaderCanaryMatrixOverEveryRoute`, enforces the boundary for every
route.
- **Fixtures:**
  - two tenants and platform-owned services;
  - every name unique and recognisable (for example `cnry-front-…`, `cnry-plat-…`): services, instances, a job, a
    secret, a volume, a gate, an event and node images.
- **The route list:**
  - The test takes it from the server's route registry, the same source as the route-authorization test.
  - Each route is classified as cluster-only (it must answer 401 or 403) or team-visible (its body must hold no
    `frontend` or platform canary).
  - A route missing from the classification fails the test.
- **Streams** (`/api/watch`, `/api/events/stream`, `/api/audit?follow=true`) are opened briefly while the fixtures
  change, and every event is checked.
- **Payments canaries** must appear on the team-visible routes, so the test can't pass on empty answers.

*Rejected:* more per-surface tests. The leak this decision answers came through exactly that gap.

### Review round 1 decisions (user, 2026-12-08)

Round 1 found four Medium defects (tasks.md 8.5). The user approved these fixes on 2026-12-08, with the refinements
below. D2, D3, D5 and D7's transaction are not reopened.

**D9. A team stream re-checks an instance on every put; a changed answer ends the stream (finding 1).**
- **The defect:** stateful IDs are `{service}-{n}` and job IDs are `{job}-{n}` (M211), so a job can take over a live
  or deleted stateful instance's ID.
  - The job's creation transaction overwrites the existing mapping. Its `CreateRevision` doesn't change, and
    neither does the value when the names match.
  - D4 kept the first answer for the stream's life, so the payments stream forwarded the job's placement,
    allocation and telemetry.
  - Watching for later-created facts or a changed mapping `CreateRevision` is not enough: an overwrite changes
    neither.
- **The rule:**
  - Before a put event of an instance-keyed fact is forwarded, the stream re-runs D2 for that instance, once per
    instance per store revision. A job marker's creation is such a put. D2 always sees the marker, whether or not
    the stream's prefix carries `derived/instance/`.
  - If D2's answer matches the cached one (same service, still not a job), the event is judged as before.
  - If it differs (service to job, or one service to another), the stream forwards nothing more. It ends with the
    D5 close frame, reason "visibility changed; reconnect".
    - A client that keeps a view (`cca watch`, a dashboard) must list again, so a stale instance entry can't
      survive on the client.
    - The marker event itself is never forwarded: it is a job fact.
  - A delete event is judged from the cache, so a team still gets its own instance's deletes after GC removed the
    mapping (D4 retention). It carries a key and no value.
  - The startup table (D3) is the first cached answer. It holds for scans, because every scanned fact was read at
    or before R1.
- **Test:** `api/TestTeamWatchHidesJobThatReusesAnInstanceID`, in the exact order:
  1. a real stateful instance `checkout-0` (owner `payments`) is visible, and the stream caches it;
  2. a job named `checkout` commits its creation transaction for ID `checkout-0`, writing the marker and
     overwriting the mapping without re-creating it;
  3. the job's placement, IP (`network/allocation/`) and telemetry are written.

  Pass: the stream delivers none of them and ends with the "visibility changed" close frame. A second case with the
  stateful instance GC'd first shows the same.
- **Cost:** one compare-only transaction and up to two `Get`s per instance put per team stream. D10 keeps these off
  the write budget. Rejected: re-checking only on later-created facts, which misses an overwrite (the user's
  refinement).

**D10. A transaction with no operations is not charged to the write limiter (finding 2).**
- `EtcdStore.Transaction` (store/etcd.go:379) skips `writeLimiter.allowWrite()` only when `onSuccess` and
  `onFailure` are both empty.
- Any transaction with a put or delete is still charged.
- Tests:
  - `store/TestCompareOnlyTransactionSkipsWriteLimiter`: an exhausted limiter still answers compare-only
    transactions;
  - `store/TestWriteTransactionsStayRateLimited`: a transaction with any operation is refused when the limiter is
    exhausted.

**D11. The job-marker invariant is enforced at the store boundary (finding 3; replaces D7's source scan).**
- A `StateStore` decorator enforces it. It lives above `store` (for example in `types`, which already imports
  `store`), so `store` gains no domain knowledge. It refuses:
  - a direct `Delete` of `derived/instance/{id}/job_owner`;
  - any transaction whose success or failure branch deletes a marker without deleting
    `observed/instance/{id}/service` in the same branch. Both branches are inspected separately.

  A refusal is an error naming the instance, and nothing is written.
- **Wiring:** `cmd/cca/command_server.go` wraps the store right where it is created (`createStateStoreFromServerConfig`,
  :319), before any consumer gets it: controllers, the API server (with its raw owner store), the event and audit
  logs, and the tenant collector. No production component keeps the unwrapped store.
- **Tests:**
  - behavioural tests for refused and accepted operations;
  - a wiring test showing the production server's store (and the API server's raw owner store) is the guarded one;
  - the behavioural subtests of `controllers/TestJobMarkerIsDeletedOnlyWithItsMapping` stay. Its AST source scan
    is removed.

  Agents are unaffected: they can't write `derived/instance/` (security/rbac.go:160).

**D12. One instance key selector and one fenced deletion (finding 4).**
- **The selector:** one pure function returns an instance's keys from scanned facts. They are:
  - the `observed/instance/{id}` root and every `observed/instance/{id}/…` key;
  - every `derived/instance/{id}/…` key, the job marker included;
  - `network/allocation/{id}`, `placement/instance/{id}` and `placement/node/{node}/{id}`.

  It matches exact boundaries (the ID itself, or the ID followed by `/`).
- **Who uses it:** `InstanceGCController`, `/api/gc` and `DeleteTenantResources`.
  - `/api/gc` and the collector also share one fenced deletion: build the transaction (`store.BuildFencedDeletion`),
    run it, and report. Each instance is one transaction.
  - On a conflict, a size over the 128-operation limit, or an error, that instance is left whole and reported.
    It is never split, and never deleted key by key.
  - The controller keeps returning one change group (architectural rule 5: controllers return proposed changes),
    and the runner fences it. It uses the same selector.
- **Result:** the collector now deletes the root key, the allocation and the node index too. M299 keeps only the
  wire-or-remove decision.
- **Tests:**
  - the three deleters produce the same key set for the same instance;
  - an `a1`/`a10` boundary case;
  - an instance too large for one transaction is left whole.

### Review round 2 decisions (user, 2026-12-08)

Round 2 (tasks.md 8.5): correctness approved, security had no findings, patterns found P1 and P2 (Medium) and five
smaller items. The user approved the fixes below on 2026-12-08. Correctness and security are not reopened without a
concrete regression or a new finding; D2, D3, D5 and D7 stay as they are. A team stream has no fixed lifetime cap: it
still ends at credential expiry or after one hour for a credential without expiry, as before.

**D13. The team stream's instance caches are bounded (P1).** The user's conditions:
1. An instance's cached association is dropped only after the stream has processed the whole store revision that
   deleted one of that instance's keys other than its service mapping.
2. A delete of the service mapping alone never drops the association, so the instance's later deletion is still
   attributed.
3. After the drop, the instance's next event goes through D2 before anything is forwarded. The D9 re-check memo keeps
   only the current store revision.

The mechanism, A′ (user, 2026-12-08, chosen over A as first written):
- **Why not A as written:** A dropped the entry after any delete of a key other than the mapping. Normal teardown
  deletes such keys while the instance is alive. On a scale-down the agent writes `state=stopped` and then releases
  `network/allocation/{id}`; instance GC deletes the whole tree, mapping included, about ten minutes later. With the
  entry already gone, D2 finds no mapping, so every delete of the GC transaction would be hidden from the team.
  Deleting an allocation, a readiness key or a pull-status key does not prove the instance is gone.
- **The rule:** a revision that deletes one of an instance's keys other than its mapping makes the instance a
  candidate. The entry is dropped only once its mapping is also gone at a revision the stream has fully processed.
- **Revision-consistent check:** absence observed by a latest-state read is not enough. A delayed stream may still be
  finalizing R1 (an allocation delete) after R2 (the GC transaction) committed. A latest-state read then sees no
  mapping, and dropping the entry at once would hide R2's deletes. The store has no read pinned to a past revision,
  so the check is ordered by revision instead:
  - When the stream finishes revision R, it reads each candidate's mapping with `ScanWithRevision` on the exact key.
    The read's store revision is S, and S ≥ R.
  - If the mapping is present, the instance is alive and the entry stays.
  - If it is absent, the mapping was deleted at some revision D ≤ S. The entry is dropped only after the stream has
    processed every event up to S. If D lies between R and S, the stream reaches D's deletes first and judges them
    from the entry.
  - When the stream itself processed the mapping's delete at or before R, it already knows the answer and may skip
    the read.
- **The root delete:** a delete of `observed/instance/{id}` is a candidate like any other key, with no special case.
- **What it bounds, and what it doesn't:** A′ bounds the cache for streams that observe an instance's deletion:
  every prefix that holds one of the instance's keys when GC deletes the tree, including "" and
  `observed/instance/`. It does not bound cache growth for every possible prefix.
  - A stream whose prefix holds none of the instance's keys by then keeps the entry, about 186 bytes, until the stream
    ends. For example, `network/allocation/` loses its key when the agent releases it before GC.
  - The user accepted this residual on 2026-12-08: retaining an entry is better than hiding a deletion. There is no
    stream lifetime cap for it.
  - The D3 table loaded at stream start also holds every instance alive then. That is bounded by the snapshot and
    does not grow.
- **Drop order (narrow review M1; user, 2026-12-09):** store revisions define the order of drops, not the order in
  which they were queued.
  1. Every queued drop is examined, not only the head of the queue. Each drop whose revision the stream has fully
     processed is applied.
  2. Each instance is dropped at the earliest revision at which its mapping is confirmed absent: its own seen
     mapping delete, or a read's S. No drop waits behind another instance's drop.
  3. A failed or incomplete mapping lookup never drops anything. The error ends the stream with its reason (D5).
  4. A drop is applied before the stream judges any event of a later revision. So the association is gone before
     a later reuse of the ID is judged, and that reuse goes through D2.

  Earlier, the drop loop stopped at the first queued entry not yet settled. A lagging stream could then keep a
  deleted instance cached while a job reused its ID, and forward the job's facts (D9 keeps the cached answer when a
  re-check finds no mapping). The narrow-prefix and live-ID cases under the same lag existed before this change.
  They are workload-identity limits recorded in M211, not M296 fixes.

**D14. One parser for the job-marker key (P2).** The `job_owner` field name and the parser that returns a marker
key's instance ID live once in `types/keys_job.go`. The guarded store, the attribution table, the team stream filter,
the failure controller and the job controller use them; no other copy of the key shape remains.

**D15. Smaller items from round 2.**
- The canary matrix fails when a route it classifies is no longer registered, not only when a registered route is
  unclassified.
- The `event/` checks get a positive control: an identity that may read events sees the canary's event, so the
  team reader's empty result means hidden, not absent.
- The wiring test runs the production code that builds the server's store and hands it to the components, not a
  copy of that wiring.
- `types.ErrInstanceChangedSinceScan` and `types.ErrInstanceTooLargeToDelete` are used with `errors.Is` to keep the
  established log levels (a conflict skipped at Info, as `/api/gc` logged it before; other failures at the level each
  caller used before M296), or they are unexported.
- The `store.TransactionOperationLimit` comment says that compares count toward the limit, and that counting
  compares and operations together is stricter than etcd, which checks each list separately.

**Review of these fixes.** One `code-reviewer` pass limited to the fix diff (D13-D15), an exception to the
two-round limit approved by the user on 2026-12-08. It is not another full review of M296.

**Keys read, their writers and fencing.**
- `desired/service/{name}/owner` is written only by apply (the compiler, D11) and deleted when a re-apply omits it.
- `observed/instance/{id}/service` is written by:
  - the instance controller (controllers/instance.go:464, :512);
  - the job controller (controllers/job.go:180, grouped with the marker);
  - the failure controller (controllers/failure.go:415, for a new ID);
  - the agent (agent/agent.go:2271), which re-publishes the same value and is trusted until M181.

  It is deleted by instance GC (one transaction) and `/api/gc` (one transaction after D7).
- `derived/instance/{id}/job_owner` is written only by the job controller, in the creation transaction, and deleted
  only with the mapping.

The only write this change makes is D7's. Its fencing is the transaction: an instance is deleted whole or not at
all.

**Worst case per cycle.** No controller output changes, so the change budget is untouched. The per-request cost for
a team reader:
- an instance-family scan: two extra prefix scans;
- a single instance key: one `Get` and one compare-only transaction (at most 3 attempts, each with one more `Get`),
  plus one owner `Get`;
- a stream open: up to three scans and its own store watch;
- a stream event: one owner `Get` when owners aren't followed; for an instance put, a D2 re-check once per instance
  per revision (D9), with no charge to the write budget (D10).

`/api/gc` goes from one round trip per key to one per instance.

## Risks / Trade-offs

- **[Risk]** Until M181, an agent can rewrite `observed/instance/{id}/service` for an instance on its node, or create
  a mapping for an instance ID that doesn't exist, and so put agent-written facts into a team's view. It can't touch
  the marker (`derived/instance/` is read-only for agents).
  → The same agent can already write any observed fact; M181 closes the store-layer path. The security review
  checks that M296 adds no other path.
- **[Risk]** Each team stream holds its own store watch instead of sharing the multiplexer's.
  → The concurrent watch limit caps them; the by-hand check (7.3) records the etcd watcher count with a few team
  streams open.
- **[Risk]** A stream's instance table grows by one entry per instance it sees (an ID and a service name, about 100
  bytes).
  → Entries go when the instance's deletion is processed (D4). The M216 lifetime cap and token expiry bound the
  rest.
- **[Trade-off]** A team scan of an instance family reads the whole `derived/instance/` and `observed/instance/`
  areas.
  → `BenchmarkStateScanAsTeamReader` gets an instance-family case, recorded before and after. If it costs more than
  the status read of the same cluster, that is a review finding, not a reason to weaken D2 or D3.
- **[Trade-off]** Team readers lose `cca images` and node and event reads.
  → Intended (user decision 2026-12-08); `cca images` gets no special case.

## Migration Plan

None: no stored data changes. After the upgrade team-scoped readers get less, and their watches end with a close
frame where they used to end silently. Cluster-scope readers see no difference. Rollback is the previous binary.
