# CCattler Service Key Reader Graph

Function-level index of every non-test reader that parses a key holding a service
name (M230, Flow 32 in [runtime-invariant-flows.md](../runtime-invariant-flows.md),
key rules in [etcd-schema.md](../etcd-schema.md) "Service names and field roots").
Names may be hierarchical (`payments/checkout`), so no reader may split such a key
at the first `/`. Load this file before touching a service-keyed prefix.

Line numbers are the function's `func` line at M230 task 2.1 (2026-12-02).

---

## 1. The splitters (types/service_names.go)

```
splitServiceKeyAtFirstBoundary(key, prefix, isBoundary)          [internal]
├── SplitServiceFactKey(key, prefix)                     :95   boundary = later segment that is a field root
│   ├── SplitServiceResourceKey (types/resource_kind.go) :95   field == spec.RequestKeySuffix
│   │   └── CollectEffectiveFirstResourceValues          :120
│   └── splitServiceFieldKey (controllers/helpers.go)    :34   markers and non-service keys → false
│       ├── collectServiceStringValuesByField            :45
│       └── collectServiceIntValuesByField               :57
└── SplitServiceKeyAtSubKey(key, prefix)                 :183  boundary = reserved or not a DNS label
SplitServiceKeyFromEnd(key, prefix, trailingSegments)    :138  name = everything before the last N segments
├── SplitServiceVIPKey(key)                              :155  network/vip/service/{name}[/port]
└── SplitServiceEndpointKey(key)                         :171  endpoint/service/{name}/{instance}/{port}
```

Which splitter for which family:

| Key family | Splitter | Why |
|---|---|---|
| `{desired,effective,derived,observed,intent/user,intent/autoscaler}/service/{name}/{field}` | `SplitServiceFactKey` (controllers: `splitServiceFieldKey`, `collectService*ValuesByField`; scheduler: `splitDesiredServiceFieldKey`) | field starts at the first later field root |
| `network/vip/service/{name}`, `…/port` | `SplitServiceVIPKey` | `port` reserved; split from the end |
| `network/vip/unassigned/service/{name}` | `SplitServiceVIPUnassignedKey` | whole rest is the name |
| `endpoint/service/{name}/{instance}/{port}` | `SplitServiceEndpointKey` | 2 trailing segments |
| `observed/cloud/loadbalancer/service/{name}/{address,state}` | `SplitServiceKeyFromEnd(…, 1)` | 1 trailing segment |
| `derived/cloud/loadbalancer/service/{name}/{applied_hash,pending_operation}/…`, `export/{name}[/allow/{tenant}]` | `SplitServiceKeyAtSubKey` | sub-key segment is reserved (`allow`) or not a DNS label |
| `import/{consumer}/uses/{exported}` | built and scanned by name (`ScanImportsForService`); never split | `uses` reserved |

Never for service keys: `splitEntityFactKeyAtFirstSlash` and `collectStringValuesBySuffix`
(controllers/helpers.go :21, :81; nodes, instances, volumes, subnets only). Enforced by
`controllers/TestEntitySplittersNeverReadServiceKeys`; attribution by
`controllers/TestServiceKeyReadersAgreeOnOverlappingNames`.

---

## 2. Service-key splitters (readers)

Field column: the field path read, or "marker" for the declaration (empty field and
empty value, D4), or "any" when the reader only needs the name.

### controllers/

| Function | Line | Prefix | Splitter | Field | Callers |
|---|---|---|---|---|---|
| extractServiceExposedPorts (helpers.go) | 186 | desired | splitServiceFieldKey | expose/{port} | NetworkController.Reconcile, others |
| extractStabilizationWindows (autoscale.go) | 600 | desired | splitServiceFieldKey | scale/horizontal/stabilization/* | AutoscaleController.Reconcile |
| extractScalePolicies (autoscale.go) | 641 | desired | splitServiceFieldKey | scale/horizontal/* | AutoscaleController.Reconcile |
| extractEventTargets (autoscale.go) | 692 | desired | splitServiceFieldKey | scale/horizontal/event/* | AutoscaleController.Reconcile |
| extractScheduleRules (autoscale.go) | 733 | desired | splitServiceFieldKey | scale/horizontal/schedule/* | AutoscaleController.Reconcile |
| extractVerticalBoundsByResource (autoscale.go) | 841 | desired | splitServiceFieldKey | scale/vertical/* | Reconcile, planUnitlessResourceRewrites |
| extractExternalServicePorts (cloud_loadbalancer.go) | 286 | desired | splitServiceFieldKey | expose/{port}/external | CloudLoadBalancerController.Reconcile |
| extractServiceEndpointBackends (cloud_loadbalancer.go) | 320 | endpoint | SplitServiceEndpointKey | — | executeEnsureLoadBalancer |
| extractExistingLoadBalancers (cloud_loadbalancer.go) | 383 | observed LB | SplitServiceKeyFromEnd(1) | address | CloudLoadBalancerController.Reconcile |
| deletePerPortAppliedHashes (cloud_loadbalancer.go) | 419 | derived LB | SplitServiceKeyAtSubKey | applied_hash/* | executeDeleteLoadBalancer |
| collectPerPortAppliedConfigHashes (cloud_loadbalancer.go) | 442 | derived LB | SplitServiceKeyAtSubKey | applied_hash/* | CloudLoadBalancerController.Reconcile |
| extractEndpointAddressesPerService (cloud_loadbalancer.go) | 474 | endpoint | SplitServiceEndpointKey | — | Reconcile, executeEnsureLoadBalancer |
| parseServiceCloudBindings (credential_broker.go) | 283 | desired | splitServiceFieldKey | cloud_identity/{id} | CredentialBrokerController.Reconcile |
| parseDisruptionBudgets (drain.go) | 224 | desired | splitServiceFieldKey | disruption/{min_available,max_unavailable} | DrainController.Reconcile |
| parseDesiredInstanceCounts (drain.go) | 279 | desired | collectServiceIntValuesByField | instances | DrainController.Reconcile |
| detectServicesWithReadinessProbe (endpoint.go) | 71 | desired | splitServiceFieldKey | probe/readiness/* | EndpointController.Reconcile |
| classifyWatchEventAsSemanticEvent (event_projector.go) | 232 | effective | splitServiceFieldKey | instances | projectEvent |
| extractServiceQoSClasses (eviction.go) | 361 | derived | collectServiceStringValuesByField | qos_class | EvictionController.Reconcile |
| extractServicePrioritiesFromFacts (eviction.go) | 416 | effective | collectServiceStringValuesByField | priority | EvictionController.Reconcile |
| countDesiredInitSteps (init.go) | 80 | desired | splitServiceFieldKey | init/* | InitController.Reconcile |
| parseEffectiveServiceFacts (instance.go) | 317 | effective | splitServiceFieldKey | instances, stateful, placement_mode | InstanceController.Reconcile |
| extractSurgeAllowances (instance.go) | 361 | derived | splitServiceFieldKey | rollout/surge_allowance | InstanceController.Reconcile |
| collectDeclaredServiceKeys (intent.go) | 98 | desired | SplitServiceFactKey | marker | IntentResolver.Reconcile |
| extractIntentCounts (intent.go) | 249 | intent/user, intent/autoscaler | collectServiceIntValuesByField | instances | IntentResolver.Reconcile |
| extractPolicyBounds (intent.go) | 262 | desired | splitServiceFieldKey | scale/horizontal/min, max | IntentResolver.Reconcile |
| extractEffectiveCounts (intent.go) | 295 | effective | collectServiceIntValuesByField | instances | IntentResolver.Reconcile |
| extractQuotaCeilings (intent.go) | 300 | desired | collectServiceIntValuesByField | quota/instances | IntentResolver.Reconcile |
| collectServiceResourceValues (intent.go) | 320 | any service prefix | SplitServiceResourceKey | resources/{cpu,memory} | extractEffectiveResources, extractAutoscalerRecommendations |
| extractDesiredPlacementModes (intent.go) | 332 | desired | splitServiceFieldKey | placement/mode | IntentResolver.Reconcile |
| extractEffectivePlacementModes (intent.go) | 346 | effective | splitServiceFieldKey | placement_mode | IntentResolver.Reconcile |
| collectExistingVIPAllocations (network.go) | 77 | network/vip | SplitServiceVIPKey | — | NetworkController.Reconcile |
| collectDefinedServiceNamesFromFacts (network.go) | 139 | desired | SplitServiceFactKey | any | NetworkController.Reconcile |
| collectUnassignedServiceReasons (service_address_assignment.go) | 126 | network/vip/unassigned | SplitServiceVIPUnassignedKey | — | NetworkController.Reconcile |
| parseEndpointFact (network_policy.go) | 153 | endpoint | SplitServiceEndpointKey | — | buildServiceEndpointMapFromFacts |
| collectRecommendedResources (resource_migration.go) | 92 | intent/autoscaler | SplitServiceResourceKey | resources/* | planUnitlessResourceRewrites |
| planLayerRewrites (resource_migration.go) | 115 | intent/autoscaler, effective | SplitServiceResourceKey | resources/* | planUnitlessResourceRewrites |
| extractRolloutClusterFacts (rollout_facts.go) | 162 | effective | collectServiceIntValuesByField | instances | RolloutController.Reconcile |
| extractDesiredImages (rollout_facts.go) | 220 | desired | collectServiceStringValuesByField | image | extractRolloutClusterFacts, Reconcile |
| extractUpdatePolicies (rollout_facts.go) | 241 | desired | splitServiceFieldKey | update/* | extractRolloutClusterFacts |
| extractReadinessProbedServices (rollout_facts.go) | 341 | desired | splitServiceFieldKey | probe/readiness/* | extractRolloutClusterFacts |
| extractRolloutDisruptionBudgets (rollout_facts.go) | 362 | desired | splitServiceFieldKey | disruption/* | extractRolloutClusterFacts |
| extractDesiredInstanceCounts (rollout_facts.go) | 395 | desired | collectServiceIntValuesByField | instances | extractRolloutClusterFacts |
| extractRolloutFields (rollout_facts.go) | 401 | derived | splitServiceFieldKey | rollout/* | extractRolloutClusterFacts |
| extractWorkloadKinds (rollout_facts.go) | 424 | effective | collectServiceStringValuesByField | stateful, placement_mode | extractRolloutClusterFacts |
| extractRolloutPausedServices (rollout_facts.go) | 437 | desired | splitServiceFieldKey | rollout/paused | extractRolloutClusterFacts |
| collectServiceBackendsFromEndpoints (route.go) | 117 | endpoint | SplitServiceEndpointKey | — | RouteController.Reconcile |
| parseServiceVolumeMountsWithPaths (stateful_volume.go) | 84 | desired | splitServiceFieldKey | volume/{volume} | StatefulVolumeController.Reconcile |
| extractWarmZeroConfigs (warmzero.go) | 120 | desired | splitServiceFieldKey | scale/horizontal/{min,idle_timeout,activation_timeout} | WarmZeroController.Reconcile |
| extractActivationStates (warmzero.go) | 156 | derived | collectServiceStringValuesByField | activation/state | WarmZeroController.Reconcile |
| countEndpointsPerService (warmzero.go) | 190 | endpoint | SplitServiceEndpointKey | — | WarmZeroController.Reconcile |
| extractLastRequestTimes (warmzero.go) | 200 | observed | splitServiceFieldKey | last_request_time | WarmZeroController.Reconcile |

Read only through the helpers above (no own splitter): instance_gc.go, clusterscale.go,
stateful_dns.go, rollout.go, failure.go (scan-prefix lists).

### scheduler/, api/, cmd/cca/, agent/, network/, types/

| Function | Line | Prefix | Splitter | Field | Callers |
|---|---|---|---|---|---|
| splitDesiredServiceFieldKey (scheduler.go) | 234 | desired | SplitServiceFactKey | — | the scheduler readers below |
| extractServicePriorities (scheduler.go) | 241 | desired | splitDesiredServiceFieldKey | priority | Scheduler.Reconcile |
| extractStatefulServices (scheduler.go) | 477 | desired | splitDesiredServiceFieldKey | stateful | Scheduler.Reconcile |
| extractServicesWithStartupProbe (scheduler.go) | 498 | desired | splitDesiredServiceFieldKey | probe/startup/method | Scheduler.Reconcile |
| types.SplitServiceVolumeKey (types/volume_declarations.go) | 22 | desired | types.SplitServiceFactKey | volume/{volume} | types.ExclusiveVolumesByService, applyVolumeHomeNodeConstraints |
| extractRebalancePinnedServices (scheduler.go) | 539 | desired | types.SplitServiceVolumeKey | volume/{volume} | Scheduler.Reconcile |
| extractPlacementConstraints (scheduler.go) | 1809 | desired | splitDesiredServiceFieldKey | placement/* | Scheduler.Reconcile |
| applyVolumeHomeNodeConstraints (scheduler.go) | 1936 | desired | types.SplitServiceVolumeKey | volume/{volume} | Scheduler.Reconcile |
| collectRolledBackImageWarnings (api/apply_rollback_warning.go) | 21 | desired (compiled) | SplitServiceFactKey | image | inspect (apply) |
| buildServiceDescribe (api/describe.go) | 205 | endpoint | SplitServiceEndpointKey | — | handleDescribe |
| parseGCEffectiveServiceCounts (api/handler_gc.go) | 175 | effective | SplitServiceFactKey | instances | executeInstanceGarbageCollection |
| discoverSortedServiceNames (api/status.go) | 299 | desired | SplitServiceFactKey | marker | buildStatusFromStore |
| collectNetworkingStatus (api/status.go) | 454 | network/vip | SplitServiceVIPKey, SplitServiceVIPUnassignedKey | — | buildStatusFromStore |
| collectCloudIdentityStatus (api/status.go) | 583 | desired | SplitServiceFactKey | cloud_identity/{id} | buildStatusFromStore |
| collectEndpointStatus (api/status.go) | 618 | endpoint | SplitServiceEndpointKey | — | buildStatusFromStore |
| auditTargetService (api/audit_tenant_filter.go) | 54 | desired (audit target; or "service/{name}") | SplitServiceFactKey | any | auditTenantFilter.allowsEntry |
| collectServiceStatusEntries (cmd/cca/command_server.go) | 1287 | desired | SplitServiceFactKey | any | buildClusterStatusJSON |
| collectNetworkingStatusEntries (cmd/cca/command_server.go) | 1356 | network/vip | SplitServiceVIPKey | — | buildClusterStatusJSON |
| buildServiceVIPConfigs (agent/dataplane.go) | 93 | network/vip | SplitServiceVIPKey | — | DataPlaneReconciler.Reconcile |
| scanServiceEndpoints (agent/dataplane.go) | 404 | endpoint (by name) | SplitServiceEndpointKey, name filter | — | resolveServiceBackends, withoutStaleBackends |
| ResolveEndpoints (network/resolver.go) | 50 | endpoint (by name) | SplitServiceEndpointKey, name filter | — | RouteRequest, ServeHTTP, handleColdActivation |
| ServiceFromFacts (types/codec.go) | 85 | desired (by name) | SplitServiceFactKey, name filter | image, command, instances, resources/*, expose/* | ReadService, collectServiceStatus |
| CollectEffectiveFirstResourceValues (types/resource_kind.go) | 120 | effective, desired | SplitServiceResourceKey | resources/* | collectResourceQuantities, extractCurrentResources, extractServiceResourcesFromFacts |

### tenant/

| Function | Line | Prefix | Splitter | Field | Callers |
|---|---|---|---|---|---|
| classifyFactKey (fact_attribution.go) | 137 | desired, effective, observed, derived, intent/user, intent/autoscaler (service/); endpoint; network/vip, network/vip/unassigned | SplitServiceFactKey, SplitServiceEndpointKey, SplitServiceVIPKey, SplitServiceVIPUnassignedKey (per family in attributableKeyFamilies) | any | IsFactVisibleToTeams (M296 D1) |
| IsFactVisibleToTeams (scoped_query.go) | 98 | every attributed family (through classifyFactKey) | — | any (owner through ServiceOwnerMemo, D12; instance service through InstanceAttributionMemo, M296) | ScanVisibleToTeams, workloadVisibility.allowsFactKey, TeamStreamFilter.AdmitEvent |
| ownersInScannedFacts (service_owner_scan.go) | 68 | desired | SplitServiceFactKey | owner, any | RecordScannedFacts (ScanVisibleToTeams, NewStreamServiceOwnerMemo), scanServiceOwners |
| scanServiceOwners (service_owner_scan.go) | 28 | desired | SplitServiceFactKey | any (keys by service) | discoverDirectChildren, DeleteTenant, countActiveTenantInstances, sumTenantServiceCPU |
| ObserveEvent (owner_memo.go) | 74 | desired | SplitServiceFactKey | owner | TeamStreamFilter.AdmitEvent |
| collectServiceFactKeys (garbage_collector.go) | 193 | effective, intent/*, derived, observed (by name) | SplitServiceFactKey, name filter | any | discoverDirectChildren |
| discoverDirectChildren (garbage_collector.go) | 207 | desired (through scanServiceOwners) | — | any | CollectTenantResources |
| discoverLeafResources (garbage_collector.go) | 250 | endpoint (by name) | SplitServiceEndpointKey, name filter | — | CollectTenantResources |
| deleteOwnedServices (lifecycle.go) | 186 | desired (through scanServiceOwners) | — | any | DeleteTenant |
| deleteExports (lifecycle.go) | 250 | export | SplitServiceKeyAtSubKey | marker, allow/{tenant} | DeleteTenant |
| sumTenantServiceCPU (quota.go) | 239 | desired (through scanServiceOwners) | SplitServiceFactKey | resources/cpu, instances | UpdateUsageFacts, ComputeFairShares |
| ListExportedServices (shared_service.go) | 151 | export | SplitServiceKeyAtSubKey | marker | (no production caller, pre-existing) |
| ListServicesForTenant (tenant.go) | 169 | desired | SplitServiceFactKey | any | DeriveFirewallRules |

---

## 3. Neither (prefix lists, key builders, name-scoped field scans)

| File | What it does with a service prefix |
|---|---|
| agent/agent.go :1488, :1515, :1520, :1882 | scans `desired/service/{name}/{expose,config/env,config/file,volume}/` by name; the field root is reserved, so no nested service matches |
| agent/probes.go :605, :675 | scans `desired/service/{name}/expose/` by name (as above) |
| api/describe.go :333, :357–:379 | scans by name plus instance or `placement/{require,prefer,accept}/` |
| api/state_access.go, api/status_snapshot.go | prefix lists only |
| api/handler_scale.go | builds `service/{name}` audit targets |
| controllers/topological_sort.go, failure.go, rollout.go, instance_gc.go, clusterscale.go, stateful_dns.go | scan-prefix lists; readers go through the helpers in section 2 |
| controllers/autoscale.go extractObservedMetrics :895, controllers/endpoint.go parseExistingEndpoints :91 | keep `{service}/{metric}` and `{service}/{instance}/{port}` whole as map keys that the caller builds the same way; never split |
| lang/compiler.go | builds keys (writer, group 3) |
| security/fact_authorizer.go :61 | matches `/secret/`, `/cloud_identity/`, `/image_pull_secret` anywhere in a `desired/service/` key; needs no name and is stricter (fail-closed) than a split |
| security/rbac.go, security/secret_delivery.go | prefix grants only |
| security/scope.go, tenant/audit_view.go, tenant/network_isolation.go | build or compare names, never split keys |
| types/keys*.go | key constructors; checked by `types/TestEveryServiceKeyConstructorUsesARegisteredRoot` |

Verification (task 2.1): `grep -nE 'strings\.(Split|SplitN|Index|Cut|TrimPrefix|HasPrefix|LastIndex)'`
over these files finds no service-key split outside `types/service_names.go`; every remaining
match parses node, instance, volume, tenant, cloud identity or DNS keys, or a field path
already returned by a splitter.

---

## 4. Stored invalid names (D5', D6; types/stored_service_names.go)

New names are one DNS label (`types.ValidateServiceName`, D3'), so only names stored before M230 have `/`. The
splitters above stay for them: reads split their keys as before, and nothing deletes, renames or reinterprets them.

```
types.FindStoredInvalidServiceNames(desiredServiceFacts)            scan of desired/service/
├── candidate = desired/service/{candidate}/image whose key desired/service/{candidate} exists (any value, D4)
│   and ValidateServiceName(candidate) fails (every stored name with "/")
└── describeStoredInvalidServiceName(candidate)                      first reserved segment after the first
    ├── field root R    → colliding key desired/service/{damaged}/{R}
    ├── port/allow/uses → network/vip/service/{damaged}/port, export/{damaged}/allow, import/{damaged}/uses
    └── none            → no collision (payments/checkout): CollidingKey and DamagedService empty
StoredInvalidServiceName.Collides()                                  CollidingKey != ""
StoredInvalidServiceName.Covers(factKey)                             Collides() and the colliding key or a key under it

cca server startup (executeServerCommand, after the store connects)
└── reportStoredInvalidServiceNames (cmd/cca/stored_service_names.go)
    ├── colliding → logger.Warn: service, reserved_segment, colliding_key, possibly_damaged_service;
    │               message: the key's original owner cannot be determined
    └── other     → logger.Warn: service; message: no longer valid, keeps its facts
    server keeps running

apply, both paths (applyViaPolicyGate via EvaluateAndCommit hook, applyDirect)
└── applyInstanceLimitCheck.inspect (api/handler_scale.go)
    └── Server.refuseStoredNameCollisions (api/stored_service_names.go)   one Scan(ScanDesiredServices) per apply
        ├── keeps only names that Collide()
        └── any compiled key Covered → 400 naming the stored name, colliding key and damaged service; scan error → 500
```
