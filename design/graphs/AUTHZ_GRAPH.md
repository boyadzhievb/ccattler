# CCattler Authorization Call Graph (AUTHZ)

What an authenticated principal may do: store-layer RBAC/ABAC, API capabilities
and scopes, the auth controller, network policy and audit.
Authentication is in [AUTHN_GRAPH.md](AUTHN_GRAPH.md); secret encryption and key
providers are in [SECRETS_GRAPH.md](SECRETS_GRAPH.md).

## Store-Layer Authorization

### RBACAuthorizer (security/rbac.go)

#### RBACAuthorizer.Authorize → main decision
```
RBACAuthorizer.Authorize(principal, operation, key)            [:107]
├── mutex.RLock
├── resolveRoleNames(principal)                                [:88]
│   ├── bindings[principal] → exact match roles
│   └── for boundPrincipal with "*" suffix:                    [wildcard]
│       └── if principal hasPrefix wildcardPrefix → add roles
├── for each roleName:
│   └── for each rule in role:
│       └── if key hasPrefix rule.KeyPrefix
│           AND operation in rule.Operations → return nil      [ALLOW]
└── return error "denied"                                      [DENY]
```

#### Role management
```
RBACAuthorizer.AddRole(role)                                   [:66]
RBACAuthorizer.BindRole(binding)                               [:73]
RBACAuthorizer.RemoveBinding(principal)                        [:80]
BuiltinRoles() → []Role                                       [:141]
```

#### Builtin Roles (security/rbac.go:141)

| Role             | Key Prefixes             | Permissions              |
|------------------|--------------------------|--------------------------|
| cluster-admin    | "" (everything)          | read, write, delete, watch |
| node-agent       | observed/instance/, observed/node/, observed/volume/, lease/node/, desired/, effective/, placement/, observed/credential/, derived/instance/, derived/credential/ | mixed |
| scheduler        | placement/, observed/, desired/, effective/ | mixed |
| controller       | desired/, effective/, observed/, derived/, intent/, placement/, endpoint/, network/ | mixed |
| credential-broker| desired/cloud_identity/, desired/service/, desired/credential_broker/, observed/instance/, observed/credential/, derived/credential/, credentials/ | mixed |
| cloud-controller | desired/cloud/, desired/service/, observed/node/, observed/cloud/, observed/instance/, endpoint/, network/node/ | mixed |
| api-reader       | "" (everything)          | read, watch              |
| api-writer       | desired/, intent/user/, observed/metric/, "" | mixed |
| api-server       | read/watch: orchestration roots, auth, leader, lease, policy; write: desired/, effective/, intent/, policy/network/, derived/service/, derived/node/, observed/node/, observed/metric/; write+delete: auth/, observed/instance/, derived/instance/, placement/; nothing on secrets/, credentials/, enrollment/, bootstrap/, audit/ | mixed (bound to `service:api-server`) |
| secret-delivery  | read only: secrets/, desired/service/, desired/connection/, placement/instance/, observed/instance/, observed/node/, enrollment/node/ | read (bound to `service:secret-delivery`, M174) |

### ABACAuthorizer (security/abac.go)

#### ABACAuthorizer.Authorize → attribute-based decision
```
ABACAuthorizer.Authorize(principal, operation, key)            [:78]
├── mutex.RLock
├── principalAttrs = principalAttributes[principal]
├── for each policy:
│   ├── if key NOT hasPrefix policy.TargetKeyPrefix → skip
│   ├── attributesMatch(principalAttrs, policy.RequiredAttributes) [:106]
│   │   └── for each required: ALL must match (AND)
│   └── if operation in AllowedOperations → return nil         [ALLOW]
└── return error "denied"                                      [DENY]
```

### CombinedAuthorizer (security/abac.go:138)
```
CombinedAuthorizer.Authorize(principal, operation, key)        [:138]
├── rbacAuthorizer.Authorize(...) → nil → ALLOW                [RBAC first]
├── abacAuthorizer.Authorize(...) → nil → ALLOW                [ABAC second]
└── both error → DENY (OR semantics: either allows)
```

### AuthorizedStore (security/authorized_store.go)

#### AuthorizedStore wraps every StateStore operation
Principal: `authorizingPrincipal(ctx)` — the service principal when `SetServicePrincipal` was called (the API server uses `service:api-server`, Flow 25), otherwise `PrincipalFromContext(ctx)`. Audit entries then carry the context principal in `on_behalf_of`.

Workload visibility (state, watch, status): `requireWorkloadVisibility` → `resolveCapabilityTeams(authorizer, principal, workload.read)` (api/visibility.go:47; the instance debug check calls it with its endpoint's capability, M311) → `APIAuthorizer.GrantedScopes(principal, capability)`: `cluster` → all teams; exact `team/<name>` → that team; then `tenant.ScanVisibleToTeams` / `tenant.IsFactVisibleToTeams` / `tenant.FilterServiceNamesByTeams` (api/visibility.go, tenant/scoped_query.go).

Service ownership (M230 D11, D12): a service's tenant comes only from `desired/service/{name}/owner`; no owner → platform-owned (visible only to cluster scope, no quota or fair share, never cleaned up by tenant deletion).
```
TenantRegistry.ResolveTenantForService(ctx, name)              tenant/tenant.go:58
├── factStore.Get(desired/service/{name}/owner)
├── ErrKeyNotFound → "" (platform-owned), nil
└── other error → returned (visibility hides, quota gate refuses, network isolation denies)

TenantRegistry.scanServiceOwners(ctx)                          tenant/service_owner_scan.go:28
├── factStore.Scan(desired/service/) once; error → returned (callers delete or count nothing)
├── ownersInScannedFacts :68                                   shared with ServiceOwnerMemo.RecordScannedFacts
├── scannedServiceOwners.isOwnedBy :48                        owner == tenant and not "" (deleteExports, countActiveTenantInstances, sumTenantServiceCPU)
├── scannedServiceOwners.servicesOwnedBy :54                  the tenant's services, sorted (discoverDirectChildren, deleteOwnedServices)
└── callers: GarbageCollector.discoverDirectChildren :178 (error ends CollectTenantResources before any delete),
    TenantLifecycle.DeleteTenant :129 (reads first, then deleteExports :250 / deleteOwnedServices :186),
    countActiveTenantInstances (quota.go:150), sumTenantServiceCPU (quota.go:239; quota usage and fair share)

lang.WriteCompiledFacts → collectRemovedDeclaredFacts → collectStaleOwnerFacts: a service declared without owner
has its stored desired/service/{name}/owner deleted (both apply paths; removal authorized like a pruned gate fact)
lang.WriteCompiledFacts order (M313, Flow 44): other facts → removals → per service one transaction of its
declaration, instance counts and kind (storeServiceActivations, lang/service_activation.go)

ServiceOwnerMemo (tenant/owner_memo.go)                        one per request or stream; not shared
    the API server builds every memo on Server.serviceOwnerStore (raw store, SetServiceOwnerStore at wiring;
    M230 group 13): owner lookups for visibility write no audit entry; the reader's own request is audited
├── NewServiceOwnerMemo                                        state request (key, scan), audit query
├── NewStreamServiceOwnerMemo(ctx, store, watchPrefix)         after subscribe, before headers; scans owners under the prefix
├── RecordScannedFacts(prefix, facts) :64                      ownersInScannedFacts: owner facts; services without one under the prefix → ""
├── ObserveEvent(event)                                        owner put/delete under the prefix → memo updated
└── OwnerOf(ctx, name)                                         memo, else ResolveTenantForService (kept only if followed)

Fact attribution (M296 D1, tenant/fact_attribution.go): one allowlist `attributableKeyFamilies` :63
classifyFactKey(key) :137 → lookupKeyFamily :157 (familyByPrefix map, longest prefix first via leadingSegments :170)
├── service-keyed family ({desired,effective,observed,derived}/service/, intent/user|autoscaler/service/,
│   endpoint/service/, network/vip/service/, network/vip/unassigned/service/) → splitter → service name
├── instance-keyed family (observed/instance/, derived/instance/, placement/instance/, placement/node/{node}/,
│   network/allocation/, observed/telemetry/instance/) → instance ID at its segment
└── anything else → unattributed (hidden from team readers)
prefixOverlapsInstanceFamily(prefix) :183                      a scan or watch that can hold instance facts loads the D3 table

Instance attribution (M296 D2/D3, tenant/instance_attribution.go; every read on Server.serviceOwnerStore, unaudited)
├── resolveInstanceAtOneRevision(ctx, store, id) :47            D2, ≤ instanceAttributionMaxAttempts (3)
│   ├── Get(observed/instance/{id}/service)                    absent → unattributed
│   ├── Transaction(compares: mapping @ its ModRevision, derived/instance/{id}/job_owner @ 0; no ops)
│   │   held → service instance; else Get(job_owner): present → job instance; absent → mapping moved, retry
│   └── 3 failed attempts → errInstanceAttributionUnsettled
├── scanInstanceAttributions(ctx, store) :79                   D3: ScanWithRevision(derived/instance/) = R1,
│   │                                                          then ScanWithRevision(observed/instance/)
│   └── classifyScannedInstances(R1, markers, mappings) :96    mapping CreateRevision ≤ R1 → classified; later → D2
│                                                              (markers parsed by types.JobMarkerInstanceID)
└── InstanceAttributionMemo                                    one per request, status build or stream
    ├── NewInstanceAttributionMemo :155 / NewInstanceAttributionMemoFromSnapshot :187 (status snapshot's R1 table)
    ├── loadSnapshotTable(ctx) :195                            scanInstanceAttributions into the memo
    ├── ServiceOf(ctx, id) :207                                table, else D2 (kept once the mapping was found)
    └── streams only (D13, bounded cache; streamRevisionState :125 holds one revision's sets)
        ├── observeInstanceKeyDeletion(event) :290             delete of an instance-keyed fact other than the mapping
        │                                                      → deletion candidate of the current revision R
        │                                                      (the root observed/instance/{id} too); a mapping
        │                                                      delete alone → deletedMappings only, never a candidate
        └── advanceStreamRevision(ctx, revision) :224          first event of a later revision finishes R:
            ├── queueDropsOfDeletedInstances(ctx) :239         per cached candidate (sorted): mapping deleted in R
            │   │                                              → absent at R; else ScanWithRevision(exact mapping
            │   │                                              key) at S ≥ R: present → keep; absent → drop at S;
            │   │                                              a read error ends the stream, nothing evicted
            │   └── queueInstanceDrop(id, R or S) :266         dropRevisionByInstance keeps each instance's EARLIEST
            │                                                  confirmed-absent revision (drop order, review M1)
            ├── reset: re-check memo and candidate sets hold only the new revision
            └── dropInstancesSettledBefore(revision) :277      examines every queued drop, applies each < revision
                                                               (no drop waits behind another), before the event
                                                               is judged: the next event of the ID goes through D2
            residual (accepted 2026-12-08): a prefix holding none of the instance's keys at GC (e.g.
            network/allocation/ after release) keeps the entry until the stream ends

Instance debug access (M311 D1, api/instance_debug_access.go; exec and logs of the debug proxy, CALL_GRAPH.md Flow 24)
authorizeInstanceDebug(ctx, principal, capability, instanceID) :87 → ("cluster" | "team:<owner>", refusal); no authorizer → 500 (newAuthorizationNotConfigured, also for decideInstanceDebugAccess)
├── resolveInstanceDebugGrants :78 (shared with decideInstanceDebugAccess): AuthorizeAPI(capability, cluster) → "cluster" (no lookup)
│   and resolveCapabilityTeams(capability): only exact team/<name> grants; membership and ABAC policies add nothing
├── NewInstanceAttributionMemo(serviceOwnerStore).ServiceOf: not a service instance → 403
├── NewServiceOwnerMemo(serviceOwnerStore).OwnerOf; workloadVisibility.allowsOwner (api/visibility.go:34, tenant.IsOwnerOneOfTeams): "" or outside the teams → 403
└── a lookup error → 503; every 403 has the one body "forbidden: <capability> is not granted for instance <id>"

IsFactVisibleToTeams(ctx, key, teams, ownerMemo, instanceMemo) (tenant/scoped_query.go:98) → (bool, error)
    classifyFactKey → service-keyed: OwnerOf; instance-keyed: ServiceOf (job or no mapping → hidden) → OwnerOf
ScanVisibleToTeams(ctx, factStore, ownerMemo, instanceMemo, prefix, teams) :65
    no teams → nothing; prefixOverlapsInstanceFamily → loadSnapshotTable; Scan(factStore, audited);
    RecordScannedFacts; IsFactVisibleToTeams per fact; any lookup error fails the scan

handleState → single key: allowsFactKey (api/visibility.go) → IsFactVisibleToTeams; hidden or lookup error → 404
            → scan: ScanVisibleToTeams; error → 500
handleWatch :830 → validateWatchRequest :871 → openWatchStream :893
├── cluster scope → WatchMultiplexer.Subscribe (or factStore.Watch); streamFilter nil (multiplexer: CALL_GRAPH.md
│   "API Watch Multiplexer": a lagging subscriber gets one EventOverflow, a store gap retires the shared watch)
└── team → tenant.OpenTeamFactStream(ctx, serviceOwnerStore, prefix, teams) (tenant/team_fact_stream.go:59)
    ├── NewStreamServiceOwnerMemo: followed owners via ScanWithRevision → R0
    ├── prefix overlaps an instance family → loadSnapshotTable → R1
    ├── first snapshot revision (R0, else R1, else Revision())
    └── serviceOwnerStore.Watch(prefix, StartRevision = snapshot + 1)   direct, not the multiplexer (D4)
        memory store: a replay that does not fit the channel arrives as one EventOverflow, no replay
        event (M298 D4) → the stream ends with the close frame; handleWatch's deferred cancelWatch
        cancels the store watch's context
streamWatchEventsAsSSE (api/fact_stream_sse.go:57; M310 D3: the one SSE loop of /api/watch, /api/events/stream and
/api/audit?follow, called with a factEventStream{kind, writeEvent})
├── request context done → return, Info "api event stream ended" reason "request ended" (no frame)
├── isMissedEventsSignal :49 (EventOverflow / EventCompacted) → errStreamMissedEvents
├── channel closed while the request is open → errStreamWatchChannelClosed
├── otherwise writeEvent(event); an error ends the stream
└── end → endEventStream :88 → Info "api event stream ended" (stream kind, reason, detail) → writeSSECloseFrame
      ErrTeamStreamVisibilityChanged → "visibility changed; reconnect"; anything else → "events may have been missed;
      reconnect" (streamClosedEventsMayBeMissed)
newWatchEventStream :100 (handleWatch's writer)
├── cluster: readable keys → writeWatchEventAsSSE :122 → writeSSEDataLine :141
└── team: TeamStreamFilter.AdmitEvent (team_fact_stream.go:37; markers never reach it, the loop ends on them)
    ├── InstanceAttributionMemo.advanceStreamRevision(event revision) (D13; error ends the stream) → ownerMemo.ObserveEvent
    ├── put of an instance-keyed fact → InstanceAttributionMemo.recheckInstance(id) (instance_attribution.go:165)
    │   D9: once per instance in the current revision, re-runs D2 (resolveInstanceAtOneRevision); a found answer
    │   that differs from the cached one (service → job, or another service) → ErrTeamStreamVisibilityChanged;
    │   no mapping → the cached answer stands; a delete is judged from the cache only
    ├── IsFactVisibleToTeams → observeInstanceKeyDeletion (D13 candidates)
    ├── the job marker derived/instance/{id}/job_owner is never forwarded
    │   (types.JobMarkerInstanceID, types/keys_job.go:97: the one marker-key parser, with types.JobOwnerField, D14;
    │   also used by the guarded store, classifyScannedInstances and the failure and job controllers)
    └── error → the loop's endEventStream
    the stores send their own EventOverflow before any later event (store.deliverWatchEvent, used by
    MemoryStore.broadcastEventLocked and EtcdStore.forwardEtcdWatchEvents: while the marker is owed and cannot be
    sent, the event is dropped too), and also on an idle store, without a later write (M305: the memory retry loop,
    the etcd forwarder's select), so a team watch that missed events ends with the close frame
handleStatus → buildStatusFromStore(factStore, serviceOwnerStore, …) (api/status.go:185)
├── loadStatusFactSnapshot: ScanWithRevision(derived/instance/) = R1 first, then the other scans concurrently
├── collectServiceOwners → FilterServiceNamesByTeams (owner "" never matches a team)
├── filterOwnedServiceInstances :252                           NewInstanceAttributionMemoFromSnapshot → ServiceOf
└── restrictStatusToTeamServices :274                          networking/endpoints by visible names; volumes, identities nil

handleGC → executeInstanceGarbageCollection (api/handler_gc.go:59) → per stopped instance
(not a stateful one of an unreachable node: types.StatefulInstanceAwaitsNode, M356):
types.SelectInstanceKeys → deleteGCInstanceFenced :127 → types.DeleteInstanceFenced (types/instance_keys.go:40, :75;
M296 D12): one Transaction
├── compares: every scanned observed/instance/{id}[/…], derived/instance/{id}/…, placement/instance/{id} @ scanned revision
├── deletes: those keys + network/allocation/{id} and placement/node/{node}/{id} (both unguarded)
└── instance left whole and not reported: failed compare (errors.Is types.ErrInstanceChangedSinceScan) → Info
    "gc: instance changed since the scan, skipped"; over 128 operations / error / RBAC refusal → Warn (D15)
    the api-server role has delete on network/allocation/ for this (security/rbac.go:273)

Tenant garbage collector (tenant/garbage_collector.go; no production caller, M299) DeleteTenantResources :104
├── CollectTenantResources → … → discoverInstances (garbage_collector_instances.go:23): scanned root, observed and derived facts
├── reverse BFS: placement leaves skipped (collectPlacementFactsByInstance, deleted with their instance)
├── instance → deleteInstanceAtomically :80 → the same SelectInstanceKeys + DeleteInstanceFenced: one transaction per
│   instance; conflict → Info, size or error → Error (D15); instance whole, keys not counted, never single deletes
└── other resources → deleteResourceKeys :134: Delete key by key, only deleted keys counted
Selection and fencing for instance GC, /api/gc and the collector: INSTANCE_LIFECYCLE_GRAPH section 8.

Job-marker guard (M296 D11, types/guarded_store.go): the server's one store
cmd/cca executeServerCommand → buildServerStoreComponents (command_server.go:325; D15: the test runs this function)
├── createGuardedServerStore :302 → createStateStoreFromServerConfig → types.NewJobMarkerGuardedStore (guarded_store.go:28)
├── initializeAuthorizationLayer (the AuthorizedStore's inner store, the audit log) and types.NewEventLog on it
└── serverStoreComponents; executeServerCommand hands its factStore to every other component: controllers, the
    secret store, and attachAPIServerLookupStores (:344: owner/attribution lookups, persisted audit entries, the
    watch multiplexer)
    ├── Delete(derived/instance/{id}/job_owner) → ErrJobMarkerDeleteWithoutMapping, nothing written
    └── Transaction: each branch (success, failure) on its own: a marker delete without the same branch deleting
        observed/instance/{id}/service → ErrJobMarkerDeleteWithoutMapping before anything is written
Tests: types/TestGuardedStoreRefusesMarkerDeleteWithoutMapping, cmd/cca/TestServerStoreIsGuarded; the deleters' behaviour:
controllers/TestJobMarkerIsDeletedOnlyWithItsMapping (its source scan was removed in favour of this guard).
handleAudit / handleAuditFollow → auditTenantFilter.allowsEntry (AUDIT_GRAPH.md)
PolicyGate.evaluateQuotaGate → QuotaAdmission.CheckInstanceAdmission(ctx, declared owner, n); error → refused;
    denial audited as PolicyGateStageQuota on types.AuditServiceTarget(name) = "service/{name}"
PolicyGate.evaluateSecurityPolicyGate → declared owner only; denial audited as PolicyGateStageSecurity on "service/{name}"
api.policyGateDenialStatus(tenant.PolicyGateStage): syntax/schema → 400, other stages → 403
```

Apply authorization: `PolicyGate.evaluateAuthorizationGate` uses `CapabilityFactAuthorizer.Authorize` (security/fact_authorizer.go) → `RequiredCapabilityForFactWrite(key)` → `APIAuthorizer.AuthorizeAPI`; the direct apply path uses `Server.authorizeCompiledFacts` with the same mapping.
```
AuthorizedStore.Get(ctx, key)                                  [:76]
├── PrincipalFromContext(ctx)
├── authorizer.Authorize(principal, PermissionRead, key)
│   ├── error → logDenied(ctx, principal, "get", key)          [:220]
│   └── nil → logAllowed(ctx, principal, "get", key)           [:207]
└── inner.Get(ctx, key)

AuthorizedStore.Put(ctx, key, value)                           [:87]
├── authorizer.Authorize(principal, PermissionWrite, key)
└── inner.Put(ctx, key, value)

AuthorizedStore.Delete(ctx, key)                               [:98]
├── authorizer.Authorize(principal, PermissionDelete, key)
└── inner.Delete(ctx, key)

AuthorizedStore.Scan(ctx, prefix)                              [:109]
├── authorizer.Authorize(principal, PermissionRead, prefix)
└── inner.Scan(ctx, prefix)

AuthorizedStore.Watch(ctx, key, opts)                          [:131]
├── authorizer.Authorize(principal, PermissionWatch, key)
└── inner.Watch(ctx, key, opts)

AuthorizedStore.Transaction(ctx, compares, onSuccess, onFailure) [:143]
├── for each compare: Authorize(PermissionRead, compare.Key)
├── for each onSuccess op: Authorize(Write or Delete)
├── for each onFailure op: Authorize(Write or Delete)
├── logAllowed(ctx, principal, "transaction", "{N} ops")
└── inner.Transaction(ctx, compares, onSuccess, onFailure)
```

#### logAllowed / logDenied
```
logAllowed(ctx, principal, action, target)                     [:207]
├── sanitizeForAudit(principal)                                [:21]
│   ├── replace \n → \\n, \r → \\r, \t → \\t
│   └── regex: /secret/.* → /secret/[REDACTED]
└── auditLog.Log(AuditEntry{Decision: "allow"})

logDenied(ctx, principal, action, target)                      [:220]
└── auditLog.Log(AuditEntry{Decision: "deny"})
```

---

## API-Layer Authorization

### APIAuthorizer (security/api_authorizer.go)

#### APIAuthorizer.AuthorizeAPI → main API decision
```
APIAuthorizer.AuthorizeAPI(principal, capability, scope, resourceContext) [:96]
├── principal.Name == "" → error "incomplete principal"
├── mutex.RLock
├── resolveGrants(principalKey)                                [:151]
│   ├── grants[principal] → direct grants
│   └── for boundPrincipal with '*' suffix:                    [wildcard]
│       └── if principal hasPrefix wildcardPrefix → add grants
├── for each grant:
│   ├── if grant.Capability == CapabilityClusterAdmin
│   │   AND grant.Scope.Contains(requiredScope) → ALLOW
│   └── if grant.Capability == requiredCapability
│       AND grant.Scope.Contains(requiredScope) → ALLOW
├── for each conditionalPolicy:                                [ABAC policies]
│   ├── if policy.Capability matches capability
│   ├── EvaluateConditions(conditions, principal, resourceContext) [security/condition.go:48]
│   │   └── evaluateSingleCondition for each (AND semantics)   [:59]
│   │       ├── resolveField(field, principal, resourceContext) [:142]
│   │       │   ├── "subject.name" → principal.Name            [:164]
│   │       │   ├── "subject.groups" → principal.Groups        [multi-value]
│   │       │   ├── "subject.<key>" → principal.Attributes     [ABAC]
│   │       │   ├── "resource.team" → resourceContext.Team     [:187]
│   │       │   └── "resource.name" → resourceContext.Name
│   │       ├── isFieldReference(value)                        [:214]
│   │       └── operator dispatch: ==, !=, in, not_in
│   ├── true → ALLOW
│   └── false → logConditionFailure(...)                       [:136]
│       └── auditLog.Log({Decision: "deny", Policy: "name:condition_failed"})
└── return error "denied"                                      [DENY]
```

#### APIAuthorizer state management
```
APIAuthorizer.ReplaceGrants(newGrants)                         [atomic swap of store-derived grants]
APIAuthorizer.ReplacePolicies(newPolicies)                     [atomic swap]
APIAuthorizer.GrantRole(principal, roleName)                   [bootstrap grant: kept across ReplaceGrants]
└── BuiltinRoleCapabilities(roleName)
    ├── "cluster-admin" → [{cluster.admin, cluster}]
    ├── "api-reader" → [workload.read, node.read, placement.read, scaling.read, secret.metadata.read]
    ├── "api-writer" → [workload.read/create/update, scaling.read/write, ...]
    └── "node-agent" → [workload.read, node.read, placement.read]
```

### Scope (security/scope.go)

```
Scope.Contains(child)                                          [:42]
├── scope == ScopeCluster → true                               [root contains everything]
├── scope == child → true                                      [self-match]
└── child hasPrefix scope+"/" → true                           [hierarchical containment]

TeamScope(teamName) → "team/" + teamName                       [:26]
NodeScope(nodeID) → "node/" + nodeID                           [:30]
ServiceScope(serviceName) → "service/" + serviceName           [:35]
```

### Capabilities (security/capability.go)

| Capability           | Domain                                    |
|----------------------|-------------------------------------------|
| workload.read        | Read services, instances, placements      |
| workload.create      | Create services via apply                 |
| workload.update      | Modify services (image, config)           |
| workload.delete      | Remove services                           |
| workload.exec        | Run commands in containers (debug proxy)  |
| secret.metadata.read | List secret names and grants              |
| secret.read          | Retrieve plaintext secret values          |
| secret.use           | Mount secrets into workloads              |
| secret.write         | Create, update, delete secrets            |
| node.read            | Read node state                           |
| node.manage          | Drain, cordon, label nodes                |
| placement.read       | Read placement decisions                  |
| placement.write      | Manual scheduling overrides               |
| scaling.read         | Read autoscaler state                     |
| scaling.write        | Change instance counts / policies         |
| cluster.admin        | Superuser — grants all capabilities       |

---

## API Route Authorization (M219)

Every route registered on `api.Server` (api/server.go). The CLI reaches cluster state only through these routes;
the root key commands are the one local exception (Flow 30). "visibility" = `requireWorkloadVisibility`:
`workload.read` at `cluster` sees every team, at `team/<name>` only that team. Public routes are the reviewed
allowlist of `api/TestEveryRouteRefusesPrincipalWithoutGrants`. Built from the handlers on 2026-11-14.

| Route | Methods | Capability | Scope | CLI command / caller |
|---|---|---|---|---|
| `/api/enroll` | POST | none (one-time join token) | — | `cca join` |
| `/.well-known/openid-configuration` | GET | none (public) | — | OIDC clients |
| `/oidc/jwks` | GET | none (public) | — | token verifiers |
| `/api/state` | GET | `workload.read` (visibility) | cluster or team | `cca exec`, `cca images`, `cca get instance` lookups |
| `/api/apply` | POST | `workload.create` + per-fact `RequiredCapabilityForFactWrite` | cluster | none yet (M219 4.2: `cca apply`) |
| `/api/watch` | GET (stream) | `workload.read` (visibility); re-checked while open (stream re-authorization) | cluster or team | `cca watch` |
| `/api/scale` | POST | `scaling.write` (+ `cluster.admin` to approve a count above 600, M217) | cluster | `cca scale` |
| `/api/restart` | POST | `workload.update` | cluster | `cca restart` |
| `/api/rollout/restart` | POST | `workload.update` | cluster | `cca rollout restart` |
| `/api/status` | GET | `workload.read` (visibility) | cluster or team | `cca get`, `cca top` (M219 3.2: `cca status`) |
| `/api/logs` | GET | `workload.read` | cluster | `cca events` |
| `/api/describe` | GET | `workload.read` | cluster | `cca describe` |
| `/api/events/stream` | GET (stream) | `workload.read`; re-checked while open | cluster | `cca events --follow` |
| `/api/diff` | POST | `workload.read` | cluster | `cca diff` (remote path) |
| `/api/metric` | POST | `workload.update` | cluster | `cca metric set` |
| `/api/activate` | POST | `workload.update` | cluster | none (no caller in the code) |
| `/api/secret/rotate` | POST | `secret.write` | cluster | `cca secret rotate` |
| `/api/secret/migrate-keys` | POST | `cluster.admin` | cluster | `cca secret migrate-keys` |
| `/api/secret/retire-legacy-key` | POST | `cluster.admin` | cluster | `cca secret retire-legacy-key` |
| `/api/secret` | GET, POST, DELETE | GET: `secret.metadata.read` (list) / `secret.read` (value); POST, DELETE: `secret.write` | cluster | `cca secret list/get/set/delete` |
| `/api/node/drain` | POST | `node.manage` | cluster | `cca drain` |
| `/api/node/disable` | POST | `node.manage` | cluster | `cca disable-node` |
| `/api/node/enable` | POST | `node.manage` | cluster | `cca enable-node` |
| `/api/node/secrets` | POST | mTLS `node:` principal; placement and grants checked (Flow 27) | node | agent `secret_delivery_client` |
| `/api/node/gate-keys` | POST | mTLS `node:` principal reporting `gate_proxy = enabled` (Flow 28) | node | agent `gate_key_syncer` |
| `/api/gate-key` | PUT | `secret.write` | cluster | `cca apply` inline gate key (`gate_key_writer`) |
| `/api/node/join-token` | POST, GET, DELETE | `cluster.admin`; audited `join-token.{create,list,revoke}` with the 8-char id, never the value | cluster | `cca token create/list/revoke` |
| `/api/node/debug/` | per endpoint | `node.read` (containers, images, stats), `node.manage` (images/pull): cluster; `workload.read` (logs), `workload.exec` (exec): per instance (D1 below); `logs?follow=true` re-checked while open, cut without a frame | cluster; logs and exec cluster or the instance's team | `cca node-inspect`, `cca logs`, `cca exec`, `cca images` |
| `/api/user` | GET, POST, DELETE | `cluster.admin` | cluster | `cca user list/create/delete` |
| `/api/user/token` | POST | `cluster.admin` | cluster | `cca user token` |
| `/api/role` | GET, POST, DELETE | `cluster.admin` | cluster | `cca role list/grant/revoke` |
| `/api/role/check` | POST | `cluster.admin` | cluster | `cca role check` |
| `/api/gc` | POST | `cluster.admin` | cluster | `cca gc instances` |
| `/api/audit` | GET (+ follow stream) | `workload.read`; tenant filter, teamless non-admin 403; follow re-checked while open, shares the stream cap | cluster | `cca audit` |
| `/api/streams` | GET | `cluster.admin` | cluster | `cca streams` |
| `/api/auth/whoami` | GET | none (any authenticated caller) | — | `cca login` |
| `/api/auth/oidc-config` | GET | none (public) | — | `cca login` |
| `/healthz` | any | none (public) | — | `cca health`, load balancers |
| `/metrics` | any | none (open M182 item) | — | Prometheus |

CLI paths that do not use these routes: none (M219). `cca token` uses `/api/node/join-token` (5.2). `cca status`
moved to `/api/status` (3.2); `cca apply` / `cca diff` use `/api/apply` and `/api/diff` only (4.2),
except `--simulate`, which never leaves the process.

### Stream re-authorization (api/stream_reauthorization.go, M216)
```
withStreamReauthorization(accessCheck, endStyle, handler)   [/api/watch, /api/events/stream, /api/audit: streamEndsWithCloseFrame;
                                                 /api/node/debug/: streamEndsByCut (M311 D3)]
├── no chain (never in production: demo mode installs one), or not isStreamRequest :151 → handler
│   (/api/audit without follow=true; a debug request other than GET logs?follow=true)
├── authenticationResultFromContext(ctx)        [the middleware's result, no second Authenticate; nil → 401]
├── accessCheck(principal)                      [error → writeStreamOpenRefusal :139: an instanceDebugRefusal
│                                                unchanged (D1 403 or 503), else 403 "access denied: …";
│                                                never runs the handler unguarded]
├── go streamReauthorizer.watch(streamContext)
│   ├── deadline: ExpiresAt for oidc/mtls, else now + Server.streamMaximumLifetime (1 h)
│   └── every streamReauthorizationInterval (30 s ±20 %): recheck()
│       ├── Authenticate(request + security.WithFreshAuthentication)   [webhook skips its cache;
│       │                                         ErrAuthenticationUnavailable: tolerated 2×, closes on the 3rd]
│       ├── principal unchanged
│       └── accessCheck(principal) unchanged
│           ├── watchStreamAccess    → resolveCapabilityTeams(workload.read) (teams:* or teams:a,b)
│           ├── eventStreamAccess    → AuthorizeAPI(workload.read, cluster)
│           ├── auditFollowAccess    → eventStreamAccess + resolveAuditTenantFilter
│           └── instanceLogStreamAccess (api/instance_debug_access.go:224) → decideInstanceDebugAccess
│                                      (workload.read): "cluster" or "team:<owner>", re-resolved each time
│       on refusal/change → end(): log, audit stream.close (deny), cancel streamContext
├── handler(streamResponseWriter{write deadline Server.streamWriteTimeout 30 s}, request.WithContext(streamContext))
│   [a write that misses the deadline breaks the connection; net/http cancels the request, the slot is freed]
└── ended by the re-check → endReauthorizedStream :126
    ├── streamEndsWithCloseFrame → writeCloseFrame → writeSSECloseFrame: "event: closed / data: {json reason}"
    └── streamEndsByCut → panic(http.ErrAbortHandler): the response is aborted, no frame (plain-text log stream);
        on an established log follow the reverse proxy's own copy panics the same way first
```
A forced end of an API event stream (team watch M296 D5; cluster watch, events and audit follow M310 D3) uses the same `writeSSECloseFrame` with `streamClosedEventsMayBeMissed` (`endEventStream`, api/fact_stream_sse.go:88).
CLI: `streamCloseTracker` (cmd/cca/stream_close.go) in `cca watch`, `events --follow`, `audit --follow` prints the reason and exits 1. `ErrAuthenticationUnavailable` is returned by `LocalUserRecordAuthenticator` (store read) and the webhook (unreachable, 5xx/other non-200, undecodable); a webhook 4xx is a refusal.

### Stream slots (api/stream_slots.go, M225)
```
handleWatch / handleEventStream / handleAuditFollow           [inside withStreamReauthorization]
└── reserveStreamSlot(responseWriter, request)                [then defer releaseStreamSlot()]
    ├── PrincipalStructFromContext(ctx).Name == "" → 401
    └── streamSlotRegistry.reserve("kind:name")               [one mutex: totalOpen + openByPrincipal]
        ├── totalOpen ≥ maxConcurrentWatchConnections (1000) → 503 "too many concurrent watch connections"
        ├── openByPrincipal ≥ maxStreamsPerPrincipal (32)    → logCapRefusal (≤ 1/min/principal), 429
        └── reserved → release func (sync.Once): decrement, delete the entry at 0
handleStreams (GET /api/streams, cluster.admin) → streamSlotRegistry.snapshot() → `cca streams`
```
Counts are per API server (each HA replica counts its own). Shared identities (`user:local-admin`) share one allowance.

---

## Auth Controller (controllers/auth.go)

### AuthController.Reconcile → rebuild APIAuthorizer from facts
```
AuthController.Reconcile(ctx, facts)                           [:49]
├── parseRoleCapabilitiesFromFacts(facts)                      [:65]
│   └── auth/role/{name}/capability/{cap} → map[roleName][]Capability
├── parseRoleScopesFromFacts(facts)                            [:80]
│   └── auth/role/{name}/scope/{path} → map[roleName][]Scope
├── parseGroupMembersFromFacts(facts)                          [:95]
│   └── auth/group/{name}/member/{id} → map[groupName][]string
├── parsePrincipalRolesFromFacts(facts, groupMembers)          [:112]
│   └── auth/grant/{kind}/{name}/role/{role} → map[principal][]roleName
│       └── kind=="group" → expand each member as "user:{member}"
├── buildCapabilityGrants(principalRoles, roleCapabilities, roleScopes) [:140]
│   └── for principal → role → capability × scope → CapabilityGrant
│       ├── no scope → default to ScopeCluster
│       └── no capability facts → security.BuiltinRoleCapabilities(role)
├── apiAuthorizer.ReplaceGrants(newGrants)                     [atomic swap]
├── parseConditionalPoliciesFromFacts(facts)                   [:192]   [policies without conditions skipped, fail closed]
│   ├── collectPolicyConditionComponentsFromFacts(facts)       [:218]
│   │   └── auth/policy/{name}/capability → capability string
│   │       auth/policy/{name}/condition/{i}/field → field
│   │       auth/policy/{name}/condition/{i}/operator → operator
│   │       auth/policy/{name}/condition/{i}/value → value
│   └── assembleConditionsForPolicy(policyName, components)    [:279]
└── apiAuthorizer.ReplacePolicies(conditionalPolicies)         [atomic swap]

Watch prefixes: auth/role/, auth/grant/, auth/group/, auth/policy/
Returns: nil changes (side effect only — rebuilds in-memory authorizer)
```

---


## Network Policy (security/network_policy.go)

```
NetworkPolicyEngine.Evaluate(ctx, source, target, port)        [:83]
├── ListRules(ctx)                                             [:62]
│   └── factStore.Scan("policy/network/")
│       └── parseNetworkPolicyRule(name, value)                [:119]
│           └── split "source:target:port:action"
├── for each deny rule: matchesRule → DENY                     [:105]
├── for each allow rule: matchesRule → ALLOW
└── default → DENY

NetworkPolicyEngine.DetectPolicyCycles(ctx)                    [security/policy_cycle_detection.go:18]
├── ListRules(ctx) → filter allow rules (skip wildcards)
├── build adjacency list (source → target)
└── DFS with three-color marking:                              [:53]
    ├── colorWhite → unvisited
    ├── colorGray → in current path (back edge = cycle)
    ├── colorBlack → fully explored
    └── extractCyclePath(parentPath, end, start)               [:83]
```

---

## Audit Logging (security/audit.go)

### StoreBackedAuditLog
```
NewStoreBackedAuditLog(stateStore, maxEntries)                 [:112]
└── resumeSequenceFromStore()                                  [:164]
    └── scan audit/ → find highest sequence → sequenceNum.Store

StoreBackedAuditLog.Log(entry)                                 [:124]
├── entry.Timestamp = time.Now()
├── mutex.Lock → ring buffer append (shift if full)
└── go persistEntry(entry)                                     [:149, async goroutine]
    ├── sequenceNum.Add(1) → monotonic
    ├── key = "audit/{020d sequence}"
    └── stateStore.Put(key, JSON(entry))

StoreBackedAuditLog.Entries()                                  [:139]
└── mutex.Lock → copy entries slice
```

### InMemoryAuditLog
```
NewInMemoryAuditLog(maxEntries)                                [:61]
InMemoryAuditLog.Log(entry)                                    [:69]
└── mutex.Lock → ring buffer append (shift if full)
InMemoryAuditLog.Entries()                                     [:83]
```

---

## Store Key Patterns

### Reads (security layer)
| Key Pattern | Where Read |
|---|---|
| `policy/network/{name}` | NetworkPolicyEngine.ListRules |
| `audit/{sequence}` | resumeSequenceFromStore |

### Writes (security layer)
| Key Pattern | Where Written |
|---|---|
| `policy/network/{name}` | NetworkPolicyEngine.AddRule |
| `audit/{sequence}` | StoreBackedAuditLog.persistEntry |

### Reads (auth controller)
| Key Pattern | Where Read |
|---|---|
| `auth/role/{name}/capability/{cap}` | parseRoleCapabilitiesFromFacts |
| `auth/role/{name}/scope/{path}` | parseRoleScopesFromFacts |
| `auth/group/{name}/member/{id}` | parseGroupMembersFromFacts |
| `auth/grant/{kind}/{name}/role/{role}` | parsePrincipalRolesFromFacts |
| `auth/policy/{name}/capability` | collectPolicyConditionComponentsFromFacts |
| `auth/policy/{name}/condition/{i}/*` | collectPolicyConditionComponentsFromFacts |

---

## Reverse Index (who calls this function?)

| Function | Called By |
|---|---|
| `RBACAuthorizer.Authorize` | AuthorizedStore (all ops), CombinedAuthorizer |
| `ABACAuthorizer.Authorize` | CombinedAuthorizer |
| `resolveRoleNames` | RBACAuthorizer.Authorize |
| `attributesMatch` | ABACAuthorizer.Authorize |
| `CombinedAuthorizer.Authorize` | AuthorizedStore (when combined auth) |
| `APIAuthorizer.AuthorizeAPI` | API handlers (cca get, apply, scale, etc.) |
| `resolveGrants` | APIAuthorizer.AuthorizeAPI |
| `BuiltinRoleCapabilities` | APIAuthorizer.GrantRole, buildCapabilityGrants |
| `EvaluateConditions` | APIAuthorizer.AuthorizeAPI (ABAC policies) |
| `evaluateSingleCondition` | EvaluateConditions |
| `resolveField` | evaluateSingleCondition |
| `resolveSubjectField` | resolveField (objectName=="subject") |
| `resolveResourceField` | resolveField (objectName=="resource") |
| `AuthController.Reconcile` | Runner started by `startAPIAuthorizationSync` in every API process, its controller list from `serverControllers(apiAuthorizationSyncRunner, …)` (cmd/cca/command_server.go, cmd/cca/server_controllers.go; M173, M265) |
| `parseRoleCapabilitiesFromFacts` | AuthController.Reconcile |
| `parseRoleScopesFromFacts` | AuthController.Reconcile |
| `parseGroupMembersFromFacts` | AuthController.Reconcile |
| `parsePrincipalRolesFromFacts` | AuthController.Reconcile |
| `buildCapabilityGrants` | AuthController.Reconcile |
| `parseConditionalPoliciesFromFacts` | AuthController.Reconcile |
| `collectPolicyConditionComponentsFromFacts` | parseConditionalPoliciesFromFacts |
| `assembleConditionsForPolicy` | parseConditionalPoliciesFromFacts |
| `logAllowed` | AuthorizedStore.Get/Put/Delete/Scan/Watch/Transaction |
| `logDenied` | AuthorizedStore.Get/Put/Delete/Scan/Watch/Transaction |
| `sanitizeForAudit` | logAllowed, logDenied |
| `StoreBackedAuditLog.Log` | logAllowed, logDenied, APIAuthorizer.logConditionFailure |
| `persistEntry` | StoreBackedAuditLog.Log (goroutine) |
| `resumeSequenceFromStore` | NewStoreBackedAuditLog |
| `NetworkPolicyEngine.Evaluate` | data plane nftables rules |
| `DetectPolicyCycles` | lint / validation |
| `matchesRule` | Evaluate (deny loop, allow loop) |
| `FetchAndCacheKeys` | startup, PublicKeyByID (on stale) |

---

## File Index

| File | Purpose |
|---|---|
| security/capability.go:12 | Capability constants (workload.read, etc.) |
| security/scope.go:17 | Hierarchical scope type + Contains |
| security/rbac.go:107 | RBACAuthorizer.Authorize — key-prefix RBAC |
| security/abac.go:78 | ABACAuthorizer.Authorize — attribute-based ABAC |
| security/abac.go:138 | CombinedAuthorizer — RBAC OR ABAC |
| security/api_authorizer.go:96 | APIAuthorizer.AuthorizeAPI — capability + scope + ABAC |
| security/condition.go:48 | EvaluateConditions — ABAC condition engine |
| security/authorizer.go:9 | Authorizer interface |
| security/authorized_store.go:67 | AuthorizedStore — per-op authorization wrapper |
| security/audit.go:112 | StoreBackedAuditLog — persistent audit entries |
| security/network_policy.go:83 | NetworkPolicyEngine.Evaluate |
| security/policy_cycle_detection.go:18 | DetectPolicyCycles — DFS cycle detection |
| controllers/auth.go:49 | AuthController.Reconcile — fact → APIAuthorizer rebuild |
