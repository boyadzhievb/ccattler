# CCattler Audit & Event Projection Call Graph

Machine-readable function-level index. Purpose: trace audit logging, event
projection, and query flows without re-reading source files.

## Subsystem 1: Authorization Audit Log (security/audit.go)

### StoreBackedAuditLog — persistent audit entries

#### NewStoreBackedAuditLog → initialization
```
NewStoreBackedAuditLog(stateStore, maxEntries)                 :112
├── entries = make([]AuditEntry, 0, maxEntries)
└── resumeSequenceFromStore()                                  :164
    ├── stateStore.Scan("audit/")
    ├── for each fact: parse key → int64 sequence
    ├── find highest sequence
    └── sequenceNum.Store(highestSequence)                     [resume after restart]
```

#### StoreBackedAuditLog.Log → record + persist
```
StoreBackedAuditLog.Log(entry)                                 :124
├── entry.Timestamp = time.Now()                               [set at log time]
├── mutex.Lock
│   ├── if len(entries) >= maxEntries:
│   │   └── copy(entries, entries[1:])                         [ring buffer shift]
│   └── entries = append(entries, entry)
├── mutex.Unlock
└── go persistEntry(entry)                                     :149 [async goroutine]
    ├── sequenceNum.Add(1)                                     [monotonic counter]
    ├── key = fmt.Sprintf("audit/%020d", sequenceNumber)
    ├── json.Marshal(entry) → entryJSON
    └── stateStore.Put(key, entryJSON)                         [async, never blocks auth]
```

#### StoreBackedAuditLog.Entries → query in-memory copy
```
StoreBackedAuditLog.Entries()                                  :139
├── mutex.Lock
└── copy(entriesCopy, entries) → return copy
```

### InMemoryAuditLog — test/single-node

```
NewInMemoryAuditLog(maxEntries)                                :61
InMemoryAuditLog.Log(entry)                                    :69
├── mutex.Lock
├── entry.Timestamp = time.Now()
├── ring buffer shift if full
└── append entry

InMemoryAuditLog.Entries()                                     :83
└── mutex.Lock → copy + return
```

### AuditLogger interface (security/audit.go:43)
```go
type AuditLogger interface {
    Log(entry AuditEntry)
    Entries() []AuditEntry
}
```

### AuditEntry schema (security/audit.go:32)
| Field      | Type      | Description                              |
|------------|-----------|------------------------------------------|
| Timestamp  | time.Time | set at Log() time, not caller time       |
| Principal  | string    | sanitized "kind:name"                    |
| Action     | string    | get, put, delete, scan, watch, transaction |
| Target     | string    | fact key or prefix (secrets redacted)    |
| Decision   | string    | "allow" or "deny"                        |
| AuthMethod | string    | mtls, oidc, local-token, webhook         |
| Policy     | string    | policy name on condition failures        |

---

## Audit Entry Production (security/authorized_store.go)

### AuthorizedStore → every operation produces audit entries
```
AuthorizedStore.Get(ctx, key)                                  :76
├── PrincipalFromContext(ctx)                                   :40
├── authorizer.Authorize(principal, PermissionRead, key)
│   ├── error → logDenied(ctx, principal, "get", key)          :220
│   └── nil → logAllowed(ctx, principal, "get", key)           :207
└── inner.Get(ctx, key)

AuthorizedStore.Put(ctx, key, value)                           :87
├── authorizer.Authorize(principal, PermissionWrite, key)
│   ├── error → logDenied(ctx, principal, "put", key)
│   └── nil → logAllowed(ctx, principal, "put", key)
└── inner.Put(ctx, key, value)

AuthorizedStore.Delete(ctx, key)                               :98
├── authorizer.Authorize(principal, PermissionDelete, key)
│   ├── error → logDenied(ctx, principal, "delete", key)
│   └── nil → logAllowed(ctx, principal, "delete", key)
└── inner.Delete(ctx, key)

AuthorizedStore.Scan(ctx, prefix)                              :109
├── authorizer.Authorize(principal, PermissionRead, prefix)
│   ├── error → logDenied(ctx, principal, "scan", prefix)
│   └── nil → logAllowed(ctx, principal, "scan", prefix)
└── inner.Scan(ctx, prefix)

AuthorizedStore.ScanPrefixesAtOneRevision(ctx, prefixes)       :164  (M265)
├── authorizingPrincipal(ctx) → PrincipalFromContext(ctx)
├── for each prefix: authorizer.Authorize(principal, PermissionRead, prefix)
│   └── first error → logDenied(ctx, principal, "scan", prefix); return, nothing read
├── for each prefix: logAllowed(ctx, principal, "scan", prefix)
└── inner.ScanPrefixesAtOneRevision(ctx, prefixes)             one read, one revision

AuthorizedStore.Watch(ctx, key, opts)                          :131
├── authorizer.Authorize(principal, PermissionWatch, key)
│   ├── error → logDenied(ctx, principal, "watch", key)
│   └── nil → logAllowed(ctx, principal, "watch", key)
└── inner.Watch(ctx, key, opts)

AuthorizedStore.Transaction(ctx, compares, onSuccess, onFailure) :143
├── for each compare: Authorize(PermissionRead, compare.Key)
│   └── error → logDenied(ctx, principal, "transaction-compare", key)
├── for each onSuccess op: Authorize(Write or Delete, op.Key)
│   └── error → logDenied(ctx, principal, "transaction-op", key)
├── for each onFailure op: Authorize(Write or Delete, op.Key)
│   └── error → logDenied(ctx, principal, "transaction-op", key)
├── logAllowed(ctx, principal, "transaction", "{N} ops")
└── inner.Transaction(ctx, compares, onSuccess, onFailure)
```

The API server's owner lookups for visibility (every `ServiceOwnerMemo`: state key, state scan, watch, audit
query, audit follow) read `Server.serviceOwnerStore`, the raw store (`SetServiceOwnerStore`, M230 group 13), so
they write no entry: through this store each owner read wrote an entry about the same service, which the audit
follow stream filtered again, without end. The reader's own request is still audited here.

### logAllowed / logDenied → sanitize + emit
```
logAllowed(ctx, principal, action, target)                     :207
├── sanitizeForAudit(principal)                                :21
│   ├── replace \n → \\n, \r → \\r, \t → \\t                 [log injection prevention]
│   └── regex: /secret/.* → /secret/[REDACTED]                [sensitive data redaction]
├── sanitizeForAudit(action)
├── sanitizeForAudit(target)
└── auditLog.Log(AuditEntry{
        Principal:  sanitized, Action: sanitized,
        Target:     sanitized, Decision: "allow",
        AuthMethod: AuthMethodFromContext(ctx)                  :52
    })

logDenied(ctx, principal, action, target)                      :220
└── auditLog.Log(AuditEntry{Decision: "deny", ...})           [same sanitization]
```

### APIAuthorizer condition failure audit
```
APIAuthorizer.logConditionFailure(principal, capability, scope, policy) :136
└── auditLog.Log(AuditEntry{
        Principal: principal.String(),
        Action:    string(capability),
        Target:    scope.String(),
        Decision:  "deny",
        Policy:    policyName + ":condition_failed"
    })
```

---

## Subsystem 2: Event Projection (controllers/event_projector.go)

### EventProjector.Run → entry point
```
EventProjector.Run(ctx)                                        :51
├── watchPrefixes = [
│   "observed/instance/",                                      [state transitions, probes]
│   "derived/instance/",                                       [node_failure, controller_stop]
│   "observed/node/",                                          [node state changes]
│   "placement/instance/",                                     [scheduling decisions]
│   "effective/service/"                                       [scaling events]
│   ]
├── mergedChannel = make(chan store.Event, 64)                  [defaultMergedEventBuffer]
├── for each prefix:
│   └── go watchPrefixWithReconnect(ctx, prefix, mergedChannel) [goroutine per prefix]
└── select loop:
    ├── <-ctx.Done → return
    └── watchEvent <-mergedChannel → projectEvent(ctx, watchEvent)
```

### watchPrefixWithReconnect → watch with auto-reconnect
```
watchPrefixWithReconnect(ctx, prefix, mergedChannel)           :81
└── for (retry loop):
    ├── watchContext = child of ctx, one per watch (M298 D5)
    ├── factStore.Watch(watchContext, prefix, {Prefix: true, StartRevision: lastRev+1})
    │   └── error → cancel watchContext → sleep watchReconnectBackoff (2s) → retry
    ├── forwardWatchUntilBroken: for watchEvent in watchChannel     :124
    │   ├── channel closed:
    │   │   └── log warn → stop reading
    │   ├── EventCompacted or EventOverflow (also as a replay's first event, M298 D4):
    │   │   └── log warn → stop reading, resync required
    │   └── normal event: update lastProcessedRevision, mergedChannel <- watchEvent
    ├── cancel watchContext (the store releases the watch it no longer reads)
    ├── resync required:
    │   └── resyncFromScan(ctx, prefix, lastProcessedRevision)  :157
    │           ├── factStore.ScanWithRevision(ctx, prefix)
    │           ├── eventLog.Emit("projector.resync",
    │           │   "projector/{prefix}",
    │           │   "event history gap for prefix {prefix}: last processed revision {N}, resumed at {M}",
    │           │   "event-projector")
    │           └── return scanResult.Revision → lastProcessedRevision
    ├── sleep watchReconnectBackoff (2s) → retry
    └── ctx cancelled → return
```

### projectEvent → classify + enrich + emit
```
projectEvent(ctx, watchEvent)                                  :177
├── classifyWatchEventAsSemanticEvent(watchEvent)              :232
│   └── [see classification table below]
├── if eventKind == "" → return (not noteworthy)
├── enrichInstanceEventWithServiceName(ctx, target, detail)    :191
│   ├── if !strings.HasPrefix(target, "instance/") → pass through
│   ├── factStore.Get("observed/instance/{id}/service")
│   └── replace "instance/{id}" with "instance/{svc}-{id}"
└── eventLog.Emit(ctx, kind, target, detail, "event-projector")
```

### classifyWatchEventAsSemanticEvent → watch event → semantic event
```
classifyWatchEventAsSemanticEvent(watchEvent)                  :232
├── factValue == previousValue → return "", "", ""             [no actual change]
│
├── observed/instance/{id}/state:
│   ├── "running"  → "instance.running"
│   ├── "failed"   → "instance.failed"
│   ├── "pending" (prev="")  → "instance.created"
│   ├── "pending" (prev!="") → "instance.pending"
│   ├── "starting" → "instance.starting"
│   └── "stopped"  → "instance.stopped"
│
├── observed/instance/{id}/probe/{type}:
│   ├── "startup_failed"     → "probe.failed"
│   ├── "startup_succeeded"  → "probe.succeeded"
│   ├── "liveness_unhealthy" → "probe.unhealthy"
│   ├── "readiness_not_ready" → "probe.not_ready"
│   ├── healthy (prev=unhealthy) → "probe.recovered"
│   └── ready (prev=not_ready) → "probe.recovered"
│
├── derived/instance/{id}/node_failure:
│   └── any → "instance.failed" (detail: "node unreachable")
│
├── derived/instance/{id}/controller_stopped:
│   └── any → "instance.stopped" (detail: "stopped by controller")
│
├── placement/instance/{id} (EventPut):
│   └── → "instance.placed" (detail: "placed on {nodeID}")
│
├── observed/node/{nodeID}/state:
│   └── any → "node.{value}" (detail: "node {id} is now {value}")
│
└── effective/service/{svc}/instances:
    └── any → "service.scaled" (detail: "service {svc} scaled to {N} instances")
```

---

## Subsystem 3: EventLog (types/eventlog.go)

### EventLog.Emit → create + persist + trim
```
EventLog.Emit(ctx, kind, target, detail, source)              :64
├── now = TimeFunc()
├── sequence = sequence.Add(1)
├── eventID = "{unixnano}-{seq04d}-{kind}"                    [globally unique, time-ordered]
├── event = SystemEvent{ID, Timestamp, Kind, Target, Detail, Source}
├── json.Marshal(event) → eventJSON
├── factStore.Put("event/{eventID}", eventJSON)
└── if maxEvents > 0:
    └── trimOldEvents(ctx)                                     :184
        ├── factStore.Scan("event/")
        ├── excess = len(allFacts) - maxEvents
        └── for i := 0; i < excess: factStore.Delete(allFacts[i].Key) [oldest first]
```

### EventLog query methods
```
EventLog.Query(ctx, kind, limit)                               :98
├── factStore.Scan("event/")
├── filter by kind (empty = all)
└── return newest `limit` events

EventLog.Since(ctx, after, limit)                              :125
├── factStore.Scan("event/")
├── filter: event.Timestamp.After(after)
└── return newest `limit` events

EventLog.ForTarget(ctx, target, limit)                         :150
├── factStore.Scan("event/")
├── filter: strings.Contains(event.Target, target)             [substring match]
└── return newest `limit` events

EventLog.Count(ctx)                                            :175
└── factStore.Scan("event/") → len(allFacts)
```

### SystemEvent schema (types/eventlog.go:22)
| Field     | Type      | Description                              |
|-----------|-----------|------------------------------------------|
| ID        | string    | "{unixnano}-{seq04d}-{kind}" — unique    |
| Timestamp | time.Time | set at Emit time                         |
| Kind      | string    | e.g. "instance.running", "node.alive"    |
| Target    | string    | e.g. "instance/web-abc123", "node/node-1"|
| Detail    | string    | human-readable description               |
| Source    | string    | always "event-projector" for projected   |

---

## Subsystem 4: Audit Log Garbage Collection (controllers/audit_gc.go)

### AuditLogGCController.Reconcile → time-based cleanup
```
AuditLogGCController.Reconcile(ctx, facts)                     :66
├── now = NowFunc()
├── for each fact under "audit/":
│   ├── json.Unmarshal(fact.Value, &entry)
│   ├── if entry.Timestamp.IsZero() → skip
│   └── if now - entry.Timestamp > RetentionPeriod → expiredKeys
├── sort.Strings(expiredKeys)                                  [oldest first]
├── if len > MaxDeletionsPerCycle:
│   └── expiredKeys = expiredKeys[:MaxDeletionsPerCycle]       [cap batch size]
└── return []Change{Delete} for each expired key

Watch: "audit/"                                                :60
Name: "audit-log-gc"                                           :56
```

---

## CLI: cca audit (cmd/cca/command_audit.go)

### Query mode
```
executeAuditCommand(args)                                      :32
├── parse flags: --principal, --action, --since, --limit, --follow
├── if --follow → follow mode
└── query mode:
    GET /api/audit?principal=&action=&since=&limit=&denied=true
    │
    ▼
    handleAudit()                                              api/server.go:1277
    ├── Scan "audit/" prefix from store
    ├── json.Unmarshal each → AuditEntry
    ├── apply filters:
    │   ├── principal match
    │   ├── action match
    │   ├── since (timestamp)
    │   ├── denied-only flag
    │   └── tenant scope (non-platform principals)             resolveAuditTenantFilter :1412
    │       └── newAuditTenantFilter(tenant, NewServiceOwnerMemo(serviceOwnerStore))   api/audit_tenant_filter.go:28
    │           └── matchesAuditFilter :1429 → auditTenantFilter.allowsEntry :39
    │               ├── auditPrincipalHasTenantSegment :67  tenant is a whole "/" segment of the name after the kind → shown
    │               ├── auditTargetService(target) :54  only a desired/service/ key or "service/{name}" (types.AuditServiceTarget, written by handleScale and the policy gate's quota and security denials); a bare name never
    │               ├── service target → ServiceOwnerMemo.OwnerOf == tenant (M230 D12; read error → hidden)
    │               └── other target   → tenant is a whole path segment of the target
    └── return JSON array
```

### Follow mode
```
GET /api/audit?follow=true&...
    │
    ▼
    handleAuditFollow()                                        api/server.go:1353
    ├── auditStore.Watch("audit/", Prefix)                     :1371  [own watch, not the multiplexer]
    └── streamWatchEventsAsSSE (api/fact_stream_sse.go:57, kind "audit follow"; AUTHZ_GRAPH.md)
        ├── EventOverflow / EventCompacted, or the watch closing while the request is open (M310 D3, D5)
        │   → close frame "events may have been missed; reconnect"; Info "api event stream ended"
        └── writeEvent per entry:
            ├── delete, or json.Unmarshal → AuditEntry fails → skipped
            ├── matchesAuditFilter (tenant filter with a stream memo on serviceOwnerStore: no owner events,
            │   each owner read from the raw store, so it writes no audit entry)
            └── writeSSEDataLine :141: "data: {json}\n\n"
    client (cca audit --follow): reads line-by-line → formatted rows; close frame → reason, exit 1; a remote end
    without one → "stream ended unexpectedly without a close frame; reconnect", exit 1 (exitOnStreamEnd, M310 D4)
```

---

## Server Startup Wiring (cmd/cca/command_server.go)

### startCCattlerServer → audit + event subsystem initialization
```
startCCattlerServer()                                          :334
├── initializeAuthorizationLayer(factStore)                    :334
│   ├── NewRBACAuthorizer()
│   ├── NewStoreBackedAuditLog(factStore, 1000)                [DefaultEventLogMaxEvents]
│   │   └── resumeSequenceFromStore()                          [scan audit/ for max seq]
│   └── NewAuthorizedStore(factStore, rbacAuthorizer, auditLog)
│       └── every Get/Put/Delete/Scan/Watch/Transaction → logAllowed/logDenied
│
├── NewEventLog(factStore, 1000)                               :338
│
├── startControllersWithLeaderElection(factStore, eventLog, config) :341
│   └── HARunner.SetEventLog(eventLog)                         :398
│   └── go RunControllersAfterResourceMigration → HARunner.Run only after the M243 startup migration succeeds
│       (retried with back-off; see CONTROLLER_DATA_FLOW_GRAPH "Startup migration")
│       └── on leader acquire:
│           └── Runner.SetEventLog(eventLog)
│               └── Runner.Run():
│                   └── go EventProjector.Run()                [runner.go:219]
│
├── coreControllers() includes:
│   └── NewAuditLogGCController()                              [helpers.go:312]
│
└── configureAndStartAPIServer(factStore, authorizedStore,
        rbacAuthorizer, auditLog, eventLog, config)            :345
    ├── server.SetServiceOwnerStore(factStore)                 :653  raw store for owner lookups, before serving
    ├── server.SetEventLog(eventLog)                           :655
    └── server.SetAuditStore(factStore)                        :656
```

---

## Resync & Gap Handling (Best-Effort Contract)

### Gap causes
| Cause | Detection | Recovery |
|---|---|---|
| etcd compaction | EventCompacted on watch channel | resyncFromScan → gap marker |
| Watch overflow | EventOverflow on watch channel | resyncFromScan → gap marker |
| Watch channel close | channel closed by store | reconnect with lastRev + 1 |
| Projector restart | no watch active | start fresh watch (rev 0 = current) |

### resyncFromScan flow
```
resyncFromScan(ctx, prefix, lastProcessedRevision)             :157
├── factStore.ScanWithRevision(ctx, prefix) → scanResult
├── eventLog.Emit("projector.resync",
│   "projector/{prefix}",
│   "event history gap for prefix {prefix}: last processed revision {N}, resumed at {M}",
│   "event-projector")
└── return scanResult.Revision → next watch starts from here
```

### Watch reconnect flow
```
watchPrefixWithReconnect (reconnect path)                      :81
├── watch channel closed
├── log warn: prefix + last_revision
├── sleep watchReconnectBackoff (2s)
└── re-establish watch:
    ├── if lastProcessedRevision > 0:
    │   └── StartRevision = lastProcessedRevision + 1          [no gap]
    └── if lastProcessedRevision == 0:
        └── StartRevision = 0                                  [from current, may miss events]
```

### Guarantees
| Property | Guarantee |
|---|---|
| Ordering | Events within a prefix ordered by etcd revision |
| Completeness | Best-effort — gaps signaled with projector.resync marker |
| Deduplication | Not guaranteed — duplicates possible on reconnect |
| Latency | Near-real-time (watch-based, not polling) |
| Audit persistence | Auth decisions survive restarts (etcd audit/ prefix) |
| Event persistence | System events survive restarts (etcd event/ prefix) |

---

## Store Key Patterns

### Reads
| Key Pattern | Where Read |
|---|---|
| `audit/{sequence}` | resumeSequenceFromStore, handleAudit, handleAuditFollow, AuditLogGCController.Reconcile |
| `event/{id}` | EventLog.Query, EventLog.Since, EventLog.ForTarget, EventLog.Count, trimOldEvents |
| `observed/instance/{id}/service` | enrichInstanceEventWithServiceName |
| `observed/instance/{id}/state` | classifyWatchEventAsSemanticEvent (via watch) |
| `observed/instance/{id}/probe/{type}` | classifyWatchEventAsSemanticEvent (via watch) |
| `derived/instance/{id}/node_failure` | classifyWatchEventAsSemanticEvent (via watch) |
| `derived/instance/{id}/controller_stopped` | classifyWatchEventAsSemanticEvent (via watch) |
| `placement/instance/{id}` | classifyWatchEventAsSemanticEvent (via watch) |
| `observed/node/{nodeID}/state` | classifyWatchEventAsSemanticEvent (via watch) |
| `effective/service/{svc}/instances` | classifyWatchEventAsSemanticEvent (via watch) |

### Writes
| Key Pattern | Where Written |
|---|---|
| `audit/{020d sequence}` | StoreBackedAuditLog.persistEntry |
| `event/{unixnano}-{seq04d}-{kind}` | EventLog.Emit |

### Deletes
| Key Pattern | Where Deleted |
|---|---|
| `audit/{sequence}` | AuditLogGCController.Reconcile (expired entries) |
| `event/{id}` | EventLog.trimOldEvents (excess entries) |

---

## Reverse Index (who calls this function?)

| Function | Called By |
|---|---|
| `StoreBackedAuditLog.Log` | AuthorizedStore.logAllowed, AuthorizedStore.logDenied, APIAuthorizer.logConditionFailure |
| `StoreBackedAuditLog.Entries` | API handler (handleAudit query) |
| `persistEntry` | StoreBackedAuditLog.Log (goroutine) |
| `resumeSequenceFromStore` | NewStoreBackedAuditLog |
| `logAllowed` | AuthorizedStore.Get, Put, Delete, Scan, ScanWithRevision, ScanPrefixesAtOneRevision, Watch, Transaction |
| `logDenied` | AuthorizedStore.Get, Put, Delete, Scan, ScanWithRevision, ScanPrefixesAtOneRevision, Watch, Transaction |
| `sanitizeForAudit` | logAllowed, logDenied |
| `PrincipalFromContext` | AuthorizedStore.Get, Put, Delete, Scan, ScanWithRevision, ScanPrefixesAtOneRevision, Watch, Transaction |
| `AuthMethodFromContext` | logAllowed, logDenied |
| `EventProjector.Run` | Runner.Run (goroutine, runner.go:219) |
| `watchPrefixWithReconnect` | EventProjector.Run (goroutine per prefix) |
| `resyncFromScan` | watchPrefixWithReconnect (on compaction/overflow) |
| `forwardWatchUntilBroken` | watchPrefixWithReconnect (per watch, M298 D5) |
| `projectEvent` | EventProjector.Run (select loop) |
| `classifyWatchEventAsSemanticEvent` | projectEvent |
| `enrichInstanceEventWithServiceName` | projectEvent |
| `splitInstanceSubPath` | classifyWatchEventAsSemanticEvent |
| `EventLog.Emit` | projectEvent, resyncFromScan |
| `EventLog.Query` | API handler (GET /api/events) |
| `EventLog.Since` | API handler (GET /api/events?since=) |
| `EventLog.ForTarget` | API handler (GET /api/events?target=) |
| `EventLog.Count` | API handler |
| `trimOldEvents` | EventLog.Emit (if maxEvents > 0) |
| `AuditLogGCController.Reconcile` | Runner.runControllerLoop (on audit/ watch) |
| `NewAuditLogGCController` | coreControllers (helpers.go:312) |
| `handleAudit` | API server (GET /api/audit) |
| `handleAuditFollow` | API server (GET /api/audit?follow=true) |

---

## Constants

| Constant | Value | File:Line |
|---|---|---|
| DefaultAuditQueryLimit | 100 | security/audit.go:29 |
| AuditDecisionAllow | "allow" | security/audit.go:22 |
| AuditDecisionDeny | "deny" | security/audit.go:25 |
| DefaultEventLogMaxEvents | 1000 | types/defaults.go:22 |
| defaultAuditRetentionPeriod | 7 days | controllers/audit_gc.go:22 |
| defaultMaxAuditGCDeletionsPerCycle | 50 | controllers/audit_gc.go:26 |
| defaultMergedEventBuffer | 64 | controllers/event_projector.go:20 |
| watchReconnectBackoff | 2s | controllers/event_projector.go:45 |

---

## File Index

| File | Purpose |
|---|---|
| security/audit.go:112 | StoreBackedAuditLog — persistent audit with async store writes |
| security/audit.go:53 | InMemoryAuditLog — ring buffer for tests |
| security/audit.go:32 | AuditEntry struct |
| security/audit.go:43 | AuditLogger interface |
| security/authorized_store.go:67 | AuthorizedStore — per-op auth + audit emission |
| security/authorized_store.go:21 | sanitizeForAudit — log injection + secret redaction |
| security/authorized_store.go:34 | WithPrincipal — context propagation |
| controllers/event_projector.go:51 | EventProjector.Run — watch-based state-to-event projection |
| controllers/event_projector.go:81 | watchPrefixWithReconnect — auto-reconnect + resync, one context per watch (M298 D5) |
| controllers/event_projector.go:232 | classifyWatchEventAsSemanticEvent — event classification |
| controllers/event_projector.go:191 | enrichInstanceEventWithServiceName — service name lookup |
| controllers/event_projector.go:157 | resyncFromScan — gap handling |
| controllers/audit_gc.go:46 | NewAuditLogGCController — 7-day retention, 50/cycle |
| controllers/audit_gc.go:66 | AuditLogGCController.Reconcile — time-based cleanup |
| types/eventlog.go:54 | NewEventLog — event stream with count-based trim |
| types/eventlog.go:64 | EventLog.Emit — create + persist + trim |
| types/eventlog.go:98 | EventLog.Query — filter by kind |
| types/eventlog.go:125 | EventLog.Since — filter by timestamp |
| types/eventlog.go:150 | EventLog.ForTarget — filter by target substring |
| types/eventlog.go:184 | trimOldEvents — delete oldest beyond maxEvents |
| types/keys.go:65 | PrefixEvent ("event") |
| types/keys.go:82 | PrefixAudit ("audit") |
| cmd/cca/command_audit.go:33 | CLI: cca audit query/follow |
| cmd/cca/command_server.go:334 | Wiring: audit log + event log + projector + API |
| cmd/cca/helpers.go:312 | AuditLogGCController registration in coreControllers |
| api/server.go:1277 | handleAudit — query endpoint |
| api/server.go:1353 | handleAuditFollow — SSE streaming endpoint (ends with the close frame on a gap, M310) |
| api/server.go:1412 | Tenant scoping for non-platform principals |
