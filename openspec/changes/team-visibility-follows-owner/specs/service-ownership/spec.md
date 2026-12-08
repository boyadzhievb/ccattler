## MODIFIED Requirements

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

## ADDED Requirements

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
closing, and `cca watch` SHALL print the reason and exit non-zero. Such an end SHALL never look like a normal end.

#### Scenario: The server reports why a team watch ended
- **GIVEN** a `team/payments` watch on `observed/instance/`
- **WHEN** the stream ends because an event was missed, and in a second case because a visibility lookup failed
- **THEN** each response ends with an `event: closed` frame whose reason says events may have been missed and the client should reconnect
- Test: `api/TestForcedTeamWatchEndSendsCloseFrame`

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
Every registered API route SHALL be classified for a team reader: it either refuses a principal without a
cluster-scope grant, or returns only data of services the reader's tenant owns. No response body or stream event
for a `team/{tenant}` reader SHALL contain another tenant's or a platform service's names. A route added later SHALL
fail the test until it is classified.

#### Scenario: A canary matrix over every route
- **GIVEN** tenants `payments` and `frontend` and platform-owned services, each with unique canary names on services, instances, jobs, secrets, volumes, gates, events and nodes' images, and a reader with `workload.read` at `team/payments`
- **WHEN** the reader calls every registered route (opening each stream briefly while the fixtures change)
- **THEN** no answer contains a `frontend` or platform canary; each cluster-only route answers 401 or 403; a route missing from the classification fails the test
- Test: `api/TestTeamReaderCanaryMatrixOverEveryRoute`
