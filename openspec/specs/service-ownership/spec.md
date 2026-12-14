# service-ownership Specification

## Purpose
Defines where a service's tenant comes from, what an omitted owner means, and that every component that acts on
ownership resolves it the same way, so that a service's name never decides who sees or accounts for it.

## Requirements

### Requirement: A service's tenant comes only from its owner
A service SHALL be tenant-owned exactly when its configuration names `owner <tenant>`, stored as
`desired/service/{name}/owner`. Without it the service SHALL be platform-owned: it has no tenant, and an apply SHALL
delete a stored owner fact. Nothing SHALL derive a tenant from the service's name, and platform scope SHALL NOT mean
a tenant named `platform` or the `platform` user group. Owners SHALL be read for every affected service before
anything is deleted.

#### Scenario: Explicit owner
- **WHEN** a configuration declares `checkout` with `owner payments`
- **THEN** `desired/service/checkout/owner` is `payments`, and every component treats `checkout` as owned by `payments`
- Test: `lang/TestCompileWritesOwnerOnlyWhenGiven`, `tenant/TestOwnershipResolvedTheSameEverywhere`

#### Scenario: Omitted owner
- **WHEN** a configuration declares `web` without `owner`
- **THEN** no owner fact is written, and every component treats `web` as platform-owned
- Test: `lang/TestCompileWritesOwnerOnlyWhenGiven`, `tenant/TestOwnershipResolvedTheSameEverywhere`

#### Scenario: Owner removed on re-apply
- **GIVEN** `checkout` stored with `owner payments` and 4 instances, and `payments` with an instance quota of 10
- **WHEN** a configuration declares `checkout` without `owner` and with 50 instances, through either apply path
- **THEN** `desired/service/checkout/owner` is deleted, every component treats `checkout` as platform-owned, and `payments`' quota usage no longer counts it
- Test: `api/TestReapplyWithoutOwnerRemovesStoredOwner`

#### Scenario: An owner read error deletes nothing
- **GIVEN** tenant `payments` being deleted, `checkout` and `orders` owned by `payments`, and the owner read of `orders` failing
- **WHEN** tenant deletion or its garbage collection runs
- **THEN** that run deletes no fact and reports the error; once the read works, both services are removed whole
- Test: `tenant/TestOwnerReadErrorDeletesNothing`

#### Scenario: Stored nested name without an owner fact
- **GIVEN** a stored `payments/db` with no `desired/service/payments/db/owner` fact
- **WHEN** any component resolves its owner
- **THEN** it is platform-owned, not owned by `payments`
- Test: `tenant/TestOwnershipResolvedTheSameEverywhere`

#### Scenario: The owner fact cannot be read
- **GIVEN** a store whose read of `desired/service/checkout/owner` fails with an error other than not found
- **WHEN** visibility, quota admission or the policy gate resolves `checkout`'s owner
- **THEN** visibility hides `checkout` from team readers and admission refuses with an error; nothing treats it as platform-owned
- Test: `tenant/TestOwnerReadErrorIsNotPlatformOwned`

### Requirement: Team readers see only what their tenant owns
A reader with `workload.read` at `team/{tenant}` SHALL see a service's facts of every family on `/api/state`,
`/api/watch` and `/api/status` exactly when the service's owner is that tenant; a platform-owned service only at
cluster scope, never at `team/platform`. A team watch that may have missed an event (dropped, overflow, compaction)
or could not read what decides an event's visibility SHALL end, and a new watch SHALL read the owners before it
delivers facts.

#### Scenario: An owned flat service is visible to its team
- **GIVEN** `checkout` with `owner payments`, and readers with `workload.read` at `team/payments` and `team/frontend`
- **WHEN** both read `/api/state` and `/api/watch` for `desired/service/`, and `/api/status`
- **THEN** the payments reader gets `checkout`'s desired facts and its status entry; the frontend reader gets neither
- Test: `api/TestTeamReaderSeesServicesItsTenantOwns`

#### Scenario: A platform-owned service is visible only at cluster scope
- **GIVEN** `web` without an owner, and readers at `team/payments`, `team/platform` and cluster scope
- **WHEN** each reads state, watch and status
- **THEN** only the cluster-scope reader gets `web`'s desired facts and status entry
- Test: `api/TestPlatformOwnedServiceVisibleOnlyAtClusterScope`

#### Scenario: The owner changes during a watch
- **GIVEN** a watch at `team/payments` open while `checkout` is owned by `payments`
- **WHEN** `checkout`'s owner changes to `frontend` and later `checkout` facts change
- **THEN** the payments stream gets no `checkout` fact written after the owner change
- Test: `api/TestWatchFollowsOwnerChange`

#### Scenario: A team watch that misses an event ends
- **GIVEN** a watch at `team/payments` open while `checkout` is owned by `payments`
- **WHEN** an event for the stream is dropped because the reader is slow, or the store reports overflow or compaction
- **THEN** the stream ends; a watch opened after `checkout`'s owner changed to `frontend` delivers no `checkout` fact
- Test: `api/TestTeamWatchEndsWhenEventsAreMissed`

#### Scenario: A lookup error ends a team watch
- **GIVEN** a watch at `team/payments` on `observed/instance/` while `checkout` is owned by `payments`
- **WHEN** the owner, service mapping or job marker read for a `checkout-a1` event fails with a store error
- **THEN** the stream ends without delivering that event; a watch opened once the store answers delivers `checkout-a1`'s later facts
- Test: `api/TestTeamWatchEndsOnVisibilityLookupError`

#### Scenario: Every service-keyed family follows the owner
- **GIVEN** `checkout` owned by `payments`, `web` owned by `frontend` and `admin` without an owner, each with effective, observed, endpoint, intent (user and autoscaler), VIP and derived service facts
- **WHEN** a `team/payments` reader reads each family's prefix and single keys through `/api/state`, and watches each prefix while those facts change
- **THEN** it gets exactly `checkout`'s facts; a single-key read of a `web` or `admin` fact answers 404 like a missing key; a cluster-scope reader gets all three services' facts
- Test: `api/TestTeamReaderSeesEveryServiceFamilyByOwner`

### Requirement: A team's audit view follows owners and its own principals
Who may read `/api/audit` SHALL stay as M216 set it. For an audit reader limited to team X, an entry SHALL match
when its target is a service owned by X, or X is a whole path segment of the acting principal's name; other targets
keep M216's whole-segment match. Only a `desired/service/` fact key or `service/{name}` SHALL count as a service
target, never a target that merely equals a service's name.

#### Scenario: A team-scoped grant cannot read the audit log
- **GIVEN** a reader whose only grant is `workload.read` at `team/payments`
- **WHEN** it reads `/api/audit`, with and without `follow`
- **THEN** the server answers 403 and returns no entry
- Test: `api/TestTeamScopedGrantCannotReadAuditLog`

#### Scenario: Audit entries about a service follow its owner
- **GIVEN** audit entries by `user:alice` about `checkout` (owner `payments`) and `web` (no owner); audit readers with cluster-scope `workload.read` and team `payments`, `frontend` or `platform`, and a `cluster.admin` reader
- **WHEN** each reads `/api/audit`
- **THEN** the payments reader gets `checkout`'s entries and not `web`'s; the frontend and platform readers get neither; the `cluster.admin` reader gets both
- Test: `api/TestTeamReaderSeesServicesItsTenantOwns`, `api/TestPlatformOwnedServiceVisibleOnlyAtClusterScope`

#### Scenario: A team sees its own principals' actions on other services
- **GIVEN** `web` owned by `payments`, and entries on `desired/service/web/image` by `service:frontend/ci`, `service:frontend-admin/ci` and `user:notfrontend`
- **WHEN** the frontend and payments audit readers read `/api/audit`
- **THEN** the frontend reader gets only the `service:frontend/ci` entry; the payments reader gets all three
- Test: `api/TestAuditMatchesOwnPrincipalsByWholeSegment`

#### Scenario: Fixed audit targets are never services
- **GIVEN** services `dsl` and `cluster` owned by `payments`, and entries by `user:frontend/bob` with targets `dsl` (an apply) and `cluster` (a scope check)
- **WHEN** the payments and frontend audit readers read `/api/audit`
- **THEN** the payments reader gets neither entry and the frontend reader gets both; the policy gate's quota and security denials name `service/{name}`
- Test: `api/TestAuditFixedTargetsAreNeverServices`

#### Scenario: Audit entries not about a service keep the segment match
- **GIVEN** an audit entry whose target is not a service
- **WHEN** an audit reader limited to team `payments` reads `/api/audit`
- **THEN** it gets the entry exactly when `payments` is a whole path segment of the entry's target or principal, as before M230
- Test: `api/TestAuditTenantFilterFailsClosedAndMatchesWholeSegments`

#### Scenario: Following the audit log writes no audit entries
- **GIVEN** an audit reader limited to team `payments` following `/api/audit?follow=true`, and service `checkout` owned by `payments`
- **WHEN** another principal reads a `checkout` key once
- **THEN** the reader gets that read's entry, and the owner lookups made to filter the stream, and those of state, watch and audit reads, write no audit entry
- Test: `api/TestAuditFollowOwnerLookupsWriteNoAuditEntries`

### Requirement: Platform-owned services are outside tenant accounting
A platform-owned service SHALL count toward no tenant's quota or fair share. Tenant deletion, tenant garbage
collection and the export cleanup of a deleted tenant SHALL never delete or change a platform-owned service's facts
or exports.

#### Scenario: Quota and fair share
- **GIVEN** tenant `payments` with an instance quota of 10, `checkout` (owner `payments`, 4 instances) and `web` (no owner, 50 instances)
- **WHEN** `payments` applies a service needing 5 more instances, and the fair scheduler computes tenant usage
- **THEN** admission counts 4 used (allows 5, refuses 7), and `payments`' usage excludes `web`
- Test: `tenant/TestPlatformOwnedServiceOutsideTenantAccounting`

#### Scenario: Tenant deletion
- **GIVEN** `checkout` (owner `payments`, exported) and `web` (no owner, exported)
- **WHEN** tenant `payments` is deleted and its garbage collection runs
- **THEN** `checkout`'s facts and export are removed; `web`'s facts and export are unchanged
- Test: `tenant/TestTenantDeletionNeverTakesPlatformOwnedServices`

### Requirement: Every component resolves ownership the same way
Visibility (state, watch, status, audit), the policy gate, quota admission, fair scheduling, tenant lifecycle and
garbage collection, export cleanup, network isolation, SPIFFE identities, shared-service access and secret delivery
SHALL take a service's tenant from one resolver over the owner fact, and SHALL agree on it for every service.

#### Scenario: All components agree
- **GIVEN** `checkout` (owner `payments`), `web` (no owner), a stored `payments/db` with owner fact `frontend` and a stored `payments/x` without one
- **WHEN** each component listed above decides the tenant of each service
- **THEN** all give `payments`, none, `frontend` and none; `checkout`'s SPIFFE identity is `spiffe://ccattler/payments/checkout`
- Test: `tenant/TestOwnershipResolvedTheSameEverywhere`

#### Scenario: A deleting tenant does not block platform-owned services
- **GIVEN** tenant `payments` in state deleting
- **WHEN** a configuration declares `checkout` with `owner payments`, and another declares `web` without an owner
- **THEN** the first is refused at the security gate; the second is applied
- Test: `tenant/TestOwnershipResolvedTheSameEverywhere`

### Requirement: Instance facts follow their service's owner
For a team reader, a fact keyed by instance (observed, placement, derived, network allocation and telemetry instance
facts) SHALL be visible exactly when the instance is a service instance of a service the tenant owns. An instance is
a service instance only when, at one store revision, `observed/instance/{id}/service` names the service and
`derived/instance/{id}/job_owner` is absent. Anything else, or a failed read, SHALL hide the fact. The lookups SHALL
write no audit entry.

#### Scenario: An owned service's instances are visible to its team
- **GIVEN** instance `checkout-a1` of `checkout` (owner `payments`) and `web-b2` of `web` (owner `frontend`), each with observed, placement, derived, `network/allocation/` and telemetry facts
- **WHEN** a `team/payments` reader scans each instance family, reads single keys, and watches `observed/instance/` and `placement/instance/` while both instances change
- **THEN** it gets exactly `checkout-a1`'s facts; `web-b2`'s single keys answer 404; a cluster-scope reader gets both
- Test: `api/TestTeamReaderSeesInstanceFactsThroughTheirService`

#### Scenario: A job named like a service is not that service's instance
- **GIVEN** a job named `checkout` whose instance has `observed/instance/{id}/service = checkout` and `derived/instance/{id}/job_owner = checkout`, and service `checkout` owned by `payments`
- **WHEN** a `team/payments` reader reads the instance's facts through `/api/state` and `/api/watch`, and reads `/api/status`
- **THEN** it gets none of the job instance's facts and no status entry for it; it still gets the service's own instances
- Test: `api/TestJobInstanceNamedLikeAServiceIsHiddenFromTeams`

#### Scenario: A job created during attribution is never a service instance
- **GIVEN** service `checkout` owned by `payments`, and a store that commits the creation transaction of a job instance named `checkout` (marker and mapping together) at a chosen point
- **WHEN** that commit lands between any two store reads of the instance's attribution, for a single-key read, a scan and a stream
- **THEN** the payments reader never gets the job instance's facts
- Test: `tenant/TestJobCreatedDuringAttributionIsNeverAServiceInstance`

#### Scenario: A job deleted during attribution is never a service instance
- **GIVEN** a job instance named `checkout` and service `checkout` owned by `payments`, and a store that commits the instance's deletion at a chosen point
- **WHEN** that commit lands between any two store reads of the instance's attribution, for a single-key read, a scan and a stream
- **THEN** the payments reader never gets the job instance's facts
- Test: `tenant/TestJobDeletedDuringAttributionIsNeverAServiceInstance`

#### Scenario: Manual GC never leaves a job's mapping without its marker
- **GIVEN** a stopped job instance named `checkout`, service `checkout` owned by `payments`, and a store that fails one of the instance's deletes
- **WHEN** `cca gc instances` removes stopped instances
- **THEN** the job instance's keys are either all still present or all gone, never a mapping without its marker, and the payments reader never gets its facts
- Test: `api/TestManualGCRemovesEachInstanceInOneTransaction`

#### Scenario: A stale manual GC scan deletes nothing that changed
- **GIVEN** a stopped instance that `cca gc instances` has scanned as a candidate
- **WHEN** any of the instance's scanned keys changes before the deletion commits (its state moves on, or its mapping is re-written)
- **THEN** the instance is left whole and not reported as deleted
- Test: `api/TestManualGCSkipsInstanceChangedSinceScan`

#### Scenario: Manual GC collects only the exact instance's keys
- **GIVEN** stopped instance `a1` and running instance `a10`, both with observed and derived facts
- **WHEN** `cca gc instances` removes `a1`
- **THEN** every `a10` key is still present
- Test: `api/TestManualGCCollectsOnlyTheExactInstancesKeys`

#### Scenario: A job that reuses an instance ID is never shown through a watch
- **GIVEN** stateful service `checkout` (owner `payments`) with visible instance `checkout-0`, and a `team/payments` watch on `placement/instance/` that has already delivered `checkout-0`
- **WHEN** a job named `checkout` commits its creation transaction for ID `checkout-0` (marker written, mapping overwritten without being re-created), then the job instance's placement, `network/allocation/` and telemetry are written; and in a second case the stateful instance is deleted before the job reuses the ID
- **THEN** the stream delivers none of the job instance's facts and ends with a close frame whose reason says visibility changed
- Test: `api/TestTeamWatchHidesJobThatReusesAnInstanceID`

#### Scenario: Visibility lookups do not use the write budget
- **GIVEN** an etcd store whose write limiter is exhausted
- **WHEN** a compare-only transaction runs (a visibility lookup), and then a transaction with a put or delete runs
- **THEN** the compare-only transaction is answered; the one with an operation is refused as rate-limited
- Test: `store/TestCompareOnlyTransactionSkipsWriteLimiter`, `store/TestWriteTransactionsStayRateLimited`

#### Scenario: The store refuses a job marker delete without its mapping
- **GIVEN** the guarded store the production server uses
- **WHEN** a caller deletes `derived/instance/{id}/job_owner` directly, or in a transaction branch (success or failure) without deleting `observed/instance/{id}/service` in the same branch; and when a branch deletes both
- **THEN** the first two are refused and write nothing; the last is accepted; the production server and the API server's raw owner store use the guarded store
- Test: `types/TestGuardedStoreRefusesMarkerDeleteWithoutMapping`, `cmd/cca/TestServerStoreIsGuarded`

#### Scenario: Every instance deleter removes the same keys
- **GIVEN** an instance with its `observed/instance/{id}` root, observed and derived fields (the job marker included), `network/allocation/{id}`, `placement/instance/{id}` and `placement/node/{node}/{id}`, and a neighbour `{id}0`
- **WHEN** instance GC, `cca gc instances` and the tenant collector each select its keys
- **THEN** all three select exactly those keys and none of the neighbour's; an instance too large for one transaction is left whole, never split
- Test: `integration/TestInstanceDeletersRemoveTheSameKeys`

#### Scenario: An instance without a readable service mapping is hidden
- **GIVEN** an instance whose `observed/instance/{id}/service` fact is missing, and another whose mapping or job marker read fails with a store error
- **WHEN** a `team/payments` reader reads their facts through state and watch
- **THEN** it gets none of them, and no error turns into a wider view; a cluster-scope reader gets both instances' facts
- Test: `api/TestInstanceWithoutReadableServiceIsHidden`

#### Scenario: Instance facts follow an owner change during a watch
- **GIVEN** a `team/payments` watch on `observed/instance/` while `checkout` is owned by `payments`
- **WHEN** `checkout`'s owner changes to `frontend` and later `checkout-a1`'s state changes
- **THEN** the payments stream gets no `checkout-a1` fact written after the owner change
- Test: `api/TestWatchInstanceFactsFollowOwnerChange`

#### Scenario: Instance lookups write no audit entries
- **GIVEN** the API server wired as in production (an audited store, the raw store for owner lookups)
- **WHEN** a `team/payments` reader scans `placement/instance/`, reads one instance key, and follows a watch on it while the instance changes
- **THEN** the audit log gains only the reader's own request entries, none for `observed/instance/{id}/service`, `derived/instance/{id}/job_owner` or owner keys
- Test: `api/TestInstanceAttributionLookupsWriteNoAuditEntries`

### Requirement: A team watch starts from its snapshot without a gap
A team watch SHALL read what decides visibility (the owners it follows and the instance attributions) as a snapshot
at a known store revision, and SHALL then deliver every visible event committed after that revision. An instance's
attribution SHALL be kept until the stream has processed the transaction that deletes the instance, even when the
mapping's own delete arrives earlier.

#### Scenario: Changes between snapshot and subscription are delivered
- **GIVEN** `checkout-a1` of `checkout` (owner `payments`), and a `team/payments` watch on `placement/instance/` being opened
- **WHEN** after the stream's snapshot and before its subscription, `checkout-a1`'s mapping is deleted, then the instance is deleted, and `checkout-b2` is placed
- **THEN** the stream delivers `checkout-a1`'s placement delete and `checkout-b2`'s placement put, and nothing of another tenant
- Test: `api/TestTeamWatchStartupHasNoGap`

#### Scenario: A team watch follows its instance until it is deleted
- **GIVEN** a `team/payments` watch on `placement/instance/` opened before `checkout-a1` is created
- **WHEN** `checkout-a1` is placed and later removed, with all its instance facts, the service mapping included, deleted in one transaction
- **THEN** the stream delivers the placement put and its delete; it delivers no event for `web-b2`
- Test: `api/TestTeamWatchFollowsOwnedInstanceUntilDeleted`

### Requirement: A forced end of a team watch is reported to the client
When a team watch ends because it may have missed an event, could not read what decides an event's visibility, or
found that an instance it delivered now belongs elsewhere, the server SHALL send a close frame with a reason before
closing, and `cca watch` SHALL print the reason and exit non-zero. Such an end SHALL never look like a normal end. A
missed event SHALL end the stream also when nothing is written after it.

#### Scenario: The server reports why a team watch ended
- **GIVEN** a `team/payments` watch on `observed/instance/`
- **WHEN** the stream ends because an event was missed, and in a second case because a visibility lookup failed
- **THEN** each response ends with an `event: closed` frame whose reason says events may have been missed and the client should reconnect
- Test: `api/TestForcedTeamWatchEndSendsCloseFrame`

#### Scenario: A team watch that missed events on an idle store ends
- **GIVEN** a `team/payments` watch on `desired/service/` whose reader stalls while more of `checkout`'s facts are
  committed than the stream's store watch holds, and nothing is written after them
- **WHEN** the reader resumes
- **THEN** after the facts the store watch held, the response ends with the `event: closed` frame saying events may
  have been missed, within 2 seconds and with no further write to the store
- Test: `api/TestTeamWatchEndsOnIdleStoreAfterMissedEvents`

#### Scenario: cca watch exits non-zero on a forced end
- **GIVEN** `cca watch` reading a stream that ends with that close frame
- **WHEN** the stream closes
- **THEN** `cca watch` prints the reason and exits non-zero
- Test: `cmd/cca/TestWatchReportsForcedTeamStreamEnd`

### Requirement: Facts no owned service accounts for are hidden from team readers
A team reader SHALL get from `/api/state` and `/api/watch` no fact that cannot be attributed to a service its tenant
owns: nodes and their image lists, events, routes, volumes, jobs, tenants, cloud (load-balancer facts keyed by a
service name included), scheduler, subnets and DNS records, and any store area added later until it is attributed on
purpose. A cluster-scope reader SHALL keep getting them.

#### Scenario: Infrastructure and other activity are hidden
- **GIVEN** facts under `observed/node/` (with images), `event/`, `desired/route/`, `desired/volume/`, `desired/job/`, `desired/tenant/`, `observed/cloud/` (including `observed/cloud/loadbalancer/service/checkout/address` for an owned `checkout`), `derived/scheduler/`, `network/node/` and `network/dns/`
- **WHEN** a `team/payments` reader scans each prefix, reads single keys, and watches each prefix while facts change
- **THEN** every scan returns no fact, every single-key read answers 404, and no stream delivers an event; a cluster-scope reader gets them all
- Test: `api/TestUnattributedFamiliesAreHiddenFromTeamReaders`

### Requirement: A team's status shows only its owned services' data
For a team reader, `/api/status` SHALL list networking, endpoints and secrets only of services the tenant owns (a
secret only when granted to one), never show a job instance, and leave out volumes and cloud identities. Each node
entry SHALL carry only aggregate health: ID, state, CPU and memory capacity, availability, utilization and the
team's own placed instance count; never images. A cluster-scope reader SHALL get the full status.

#### Scenario: Status for a team reader
- **GIVEN** `checkout` (owner `payments`) and `web` (owner `frontend`) with VIPs and endpoints, a job instance named `checkout`, a volume, a cloud identity, and two nodes with cached images running instances of both services
- **WHEN** a `team/payments` reader and a cluster-scope reader read `/api/status`
- **THEN** the payments reader gets `checkout`'s networking and endpoints only, no job instance, no volumes, no cloud identities, and both nodes with only `checkout`'s placed instances counted; the cluster-scope reader gets everything
- Test: `api/TestTeamStatusShowsOnlyOwnedServicesData`

#### Scenario: A team reader's node entries hold only aggregate health
- **GIVEN** the status node entry type, and any field added to it later
- **WHEN** a `team/payments` reader reads `/api/status`
- **THEN** each node entry's JSON holds only the aggregate health fields named above; a field outside that list fails the test until it is classified on purpose
- Test: `api/TestTeamStatusNodeEntriesCarryOnlyAggregateHealth`

#### Scenario: A team reader sees only its own services' secrets
- **GIVEN** secret `pay-db` granted to `checkout` (owner `payments`), `front-key` granted to `web` (owner `frontend`), `ops-token` granted to platform-owned `admin`, and `unused` granted to no service
- **WHEN** a `team/payments` reader and a cluster-scope reader read `/api/status`
- **THEN** the payments reader's secrets list is exactly `pay-db`, granted to `checkout`; the cluster-scope reader gets all four
- Test: `api/TestTeamStatusListsOnlyOwnedServicesSecrets`

### Requirement: No read route crosses the tenant boundary
Every registered API route, and each endpoint of the agent debug proxy, SHALL be classified for a team reader: it
either refuses a principal without a cluster-scope grant, or returns only data of services the reader's tenant owns.
No response body or stream event for a `team/{tenant}` reader SHALL contain another tenant's or a platform service's
names. A route or debug endpoint added later SHALL fail the test until it is classified.

#### Scenario: A canary matrix over every route
- **GIVEN** tenants `payments` and `frontend` and platform-owned services, each with unique canary names on services, instances, jobs, secrets, volumes, gates, events and nodes' images, and a reader with `workload.read` at `team/payments`
- **WHEN** the reader calls every registered route and every debug endpoint, for every canary instance (opening each stream briefly while the fixtures change)
- **THEN** no answer contains a `frontend` or platform canary; each cluster-only route and endpoint answers 401 or 403; the logs endpoint answers for `payments` instances only; a route or debug endpoint missing from the classification fails the test
- Test: `api/TestTeamReaderCanaryMatrixOverEveryRoute`

### Requirement: Exec and logs follow the instance's owner
A caller without the capability at cluster scope SHALL reach an instance's exec (`workload.exec`) or logs
(`workload.read`) only when the instance is a service instance of a service owned by a team where the caller holds
that capability at exactly `team/<owner>`. Every other case SHALL get one and the same 403, and a failed lookup a
503, before anything reaches the agent. A caller with the capability at cluster scope SHALL be served as before.

#### Scenario: A team member debugs its own instance
- **GIVEN** service `checkout` (owner `payments`) with instance `checkout-a1` placed on `worker-1`, and a user with `workload.read` and `workload.exec` at `team/payments`
- **WHEN** the user sends exec, logs, logs with `follow=true` and logs with `previous=true` for `checkout-a1` to `worker-1`'s debug proxy
- **THEN** each request reaches the agent with instance `checkout-a1` and the agent's answer comes back
- Test: `api/TestTeamMemberExecsAndReadsLogsOfOwnInstance`

#### Scenario: Instances the team does not own are refused alike
- **GIVEN** the same user; instance `web-b2` of `web` (owner `frontend`); `plat-c3` of a platform-owned service; a job instance whose job is named `checkout`; an instance with no `observed/instance/{id}/service` fact; and an ID nothing knows
- **WHEN** the user sends exec and logs for each of them
- **THEN** every answer is 403 with the same body, which does not say whether the instance exists, and the agent receives no request
- Test: `api/TestTeamMemberRefusedForInstancesItsTeamDoesNotOwn`

#### Scenario: Only an exact team grant counts
- **GIVEN** `checkout-a1` of `checkout` (owner `payments`), and users who hold `workload.exec` only at `team/payments/sub`, only at `node/worker-1`, or not at all while being members of team `payments`
- **WHEN** each sends exec for `checkout-a1`
- **THEN** each answer is 403 and the agent receives no request
- Test: `api/TestOnlyAnExactTeamGrantAllowsInstanceDebug`

#### Scenario: A failed lookup is refused
- **GIVEN** a payments member, and a store whose read of `checkout-a1`'s service mapping, or of `checkout`'s owner fact, fails with an error other than not found
- **WHEN** the member sends exec and logs for `checkout-a1`
- **THEN** each answer is 503 and the agent receives no request
- Test: `api/TestInstanceDebugLookupFailureIsRefused`

#### Scenario: Cluster scope is unchanged
- **GIVEN** a user with `workload.read` and `workload.exec` at cluster scope, a platform-owned instance, an instance with no service mapping, and a store whose mapping reads fail
- **WHEN** the user sends exec and logs for each instance
- **THEN** each request reaches the agent as before
- Test: `api/TestClusterScopeInstanceDebugIsUnchanged`

#### Scenario: Node-level endpoints refuse team scope
- **GIVEN** a user with `node.read`, `node.manage`, `workload.read` and `workload.exec`, all at `team/payments`
- **WHEN** the user calls `containers`, `images`, `stats` and `images/pull` on `worker-1`
- **THEN** each answer is 403 and the agent receives no request
- Test: `api/TestNodeDebugEndpointsRefuseTeamScope`

#### Scenario: A team member debugs its own instance on a real cluster
- **GIVEN** the deploy cluster with services `adv-tdx-pay` (owner `payments`) and `adv-tdx-front` (owner `frontend`), each with one running instance whose container name the admin has only discovered, a user with `workload.read` and `workload.exec` at `team/payments`, and a user with only `workload.exec` there
- **WHEN** the first user runs `cca logs adv-tdx-pay`, `cca exec` with `echo ok` in the payments container, and `cca exec` with `echo ok` in the frontend container, and the second user runs `cca exec` with `echo ok` in the payments container, each with its own credentials
- **THEN** the logs and the first exec exit 0 and the exec prints `ok`; the frontend exec and the second user's exec exit 1 and print no `ok`
- Test: replay case `team-member-debugs-own-instance`

### Requirement: The instance checked is the instance the agent receives
For one exec or logs request, the agent SHALL act only on the instance the proxy authorized. An exec body SHALL
reach the agent as the request that was checked, with one `instance_id`. A logs request SHALL carry exactly one
`instance` parameter, otherwise 400. An invalid instance ID SHALL return 400 for every caller that holds the
capability at cluster scope or at a team scope, before any lookup.

#### Scenario: Duplicate and case-variant exec keys
- **GIVEN** a payments member, `checkout-a1` (owner `payments`) and `web-b2` (owner `frontend`)
- **WHEN** the member sends exec bodies naming both instances, as two `instance_id` keys in either order, and as `instance_id` with `INSTANCE_ID` in either order
- **THEN** each request is either refused, or reaches the agent with exactly one `instance_id`, `checkout-a1`; `web-b2` never reaches the agent
- Test: `api/TestProxyForwardsTheInstanceItChecked`

#### Scenario: A repeated logs parameter
- **GIVEN** a payments member
- **WHEN** the member requests logs with `instance=checkout-a1&instance=web-b2`
- **THEN** the answer is 400 and the agent receives no request
- Test: `api/TestProxyForwardsTheInstanceItChecked`

#### Scenario: An invalid instance ID
- **GIVEN** a payments member and a cluster-scope user
- **WHEN** each sends exec and logs with an empty ID, `../x`, `a/b` and `-x`
- **THEN** each answer is 400 and the agent receives no request
- Test: `api/TestProxyForwardsTheInstanceItChecked`

#### Scenario: An invalid instance ID is refused before any lookup
- **GIVEN** a payments member and a cluster-scope user, and a store whose every instance mapping and service owner read fails
- **WHEN** each sends exec and logs with an empty ID, `../x`, `a/b` and `-x`
- **THEN** each answer is 400, not 503, and the agent receives no request
- Test: `api/TestInvalidInstanceIDIsCheckedAfterAuthorizationAndBeforeLookup`

#### Scenario: An invalid instance ID from a caller without the capability
- **GIVEN** a user with no grant, and a user with only `node.read` at cluster scope
- **WHEN** each sends exec and logs with an empty ID, `../x`, `a/b` and `-x`
- **THEN** each answer is 403 and the agent receives no request
- Test: `api/TestInvalidInstanceIDIsCheckedAfterAuthorizationAndBeforeLookup`

### Requirement: A log stream ends when access to its instance ends
An open logs stream with `follow=true` SHALL be re-authorized at the interval of the other API streams. It SHALL
end when any of these happens: the caller's credential is refused; the caller may no longer read the instance's
logs, or now reads them through another scope; the credential's deadline passes; or a credential without expiry
reaches the stream lifetime. The end SHALL leave a `stream.close` audit entry, and `cca logs` SHALL then exit
non-zero.

#### Scenario: Grant revoked during a follow
- **GIVEN** a payments member following `checkout-a1`'s logs
- **WHEN** the member's `workload.read` at `team/payments` is revoked
- **THEN** within one re-authorization interval the stream ends without any further log bytes or SSE frame, and the audit log holds a `stream.close` deny entry for the member
- Test: `api/TestLogStreamEndsWhenInstanceAccessEnds`

#### Scenario: The owner moves during a follow
- **GIVEN** a payments member following `checkout-a1`'s logs
- **WHEN** `checkout`'s owner fact changes to `frontend`
- **THEN** within one re-authorization interval the stream ends, with a `stream.close` deny entry
- Test: `api/TestLogStreamEndsWhenInstanceAccessEnds`

#### Scenario: Unchanged access keeps the stream open
- **GIVEN** a payments member following `checkout-a1`'s logs
- **WHEN** several re-authorization intervals pass with no change to grants or owners
- **THEN** the stream stays open and keeps delivering the agent's log lines
- Test: `api/TestLogStreamEndsWhenInstanceAccessEnds`

#### Scenario: The CLI reports a cut stream
- **GIVEN** `cca logs -f` reading a log stream
- **WHEN** the server cuts the stream, and in a second run the stream ends cleanly
- **THEN** the first run prints "log stream ended unexpectedly; reconnect" and exits 1; the second exits 0
- Test: `cmd/cca/TestLogsReportsAStreamCutByTheServer`
