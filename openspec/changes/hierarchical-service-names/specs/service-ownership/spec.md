# Spec Delta

## Purpose

Defines where a service's tenant comes from, what an omitted owner means, and that every component that acts on
ownership resolves it the same way, so that a service's name never decides who sees or accounts for it.

## ADDED Requirements

### Requirement: A service's tenant comes only from its owner
A service SHALL be tenant-owned exactly when its configuration names `owner <tenant>`, stored as
`desired/service/{name}/owner`. Without it the service SHALL be platform-owned: it has no tenant. Nothing SHALL derive
a tenant from the service's name, and platform scope SHALL NOT mean a tenant named `platform` or the `platform` user
group.

#### Scenario: Explicit owner
- **WHEN** a configuration declares `checkout` with `owner payments`
- **THEN** `desired/service/checkout/owner` is `payments`, and every component treats `checkout` as owned by `payments`
- Test: `lang/TestCompileWritesOwnerOnlyWhenGiven`, `tenant/TestOwnershipResolvedTheSameEverywhere`

#### Scenario: Omitted owner
- **WHEN** a configuration declares `web` without `owner`
- **THEN** no owner fact is written, and every component treats `web` as platform-owned
- Test: `lang/TestCompileWritesOwnerOnlyWhenGiven`, `tenant/TestOwnershipResolvedTheSameEverywhere`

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
A reader with `workload.read` at `team/{tenant}` SHALL see a service's desired facts and status entry exactly when
the service's owner is that tenant; a platform-owned service only at cluster scope, never at `team/platform`. Who may
read `/api/audit` stays as M216 set it; for an audit reader limited to a team, an entry about a service SHALL match by
the service's owner, never by its name. (Other fact families: M296.)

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

#### Scenario: A team-scoped grant cannot read the audit log
- **GIVEN** a reader whose only grant is `workload.read` at `team/payments`
- **WHEN** it reads `/api/audit`, with and without `follow`
- **THEN** the server answers 403 and returns no entry
- Test: `api/TestTeamScopedGrantCannotReadAuditLog`

#### Scenario: Audit entries about a service follow its owner
- **GIVEN** audit entries about `checkout` (owner `payments`) and `web` (no owner); audit readers with cluster-scope `workload.read` and team `payments`, `frontend` or `platform`, and a `cluster.admin` reader
- **WHEN** each reads `/api/audit`
- **THEN** the payments reader gets `checkout`'s entries and not `web`'s; the frontend and platform readers get neither; the `cluster.admin` reader gets both
- Test: `api/TestTeamReaderSeesServicesItsTenantOwns`, `api/TestPlatformOwnedServiceVisibleOnlyAtClusterScope`

#### Scenario: Audit entries not about a service keep the segment match
- **GIVEN** an audit entry whose target is not a service
- **WHEN** an audit reader limited to team `payments` reads `/api/audit`
- **THEN** it gets the entry exactly when `payments` is a whole path segment of the entry's target or principal, as before M230
- Test: `api/TestAuditTenantFilterFailsClosedAndMatchesWholeSegments`

#### Scenario: The owner changes during a watch
- **GIVEN** a watch at `team/payments` open while `checkout` is owned by `payments`
- **WHEN** `checkout`'s owner changes to `frontend` and later `checkout` facts change
- **THEN** the payments stream gets no `checkout` fact written after the owner change
- Test: `api/TestWatchFollowsOwnerChange`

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
