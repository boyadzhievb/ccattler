# Proposal

Implements **M296 — Team Readers See Every Service's Non-Desired Facts** (Phase 296 in `milestones.md`), a bug found
on 2026-12-07 while revising M230. The user moved it right after M230 (2026-12-07) and decided its scope on
2026-12-08: option A, deny by default, covering `/api/state`, `/api/watch` and `/api/status`.

## Why

A reader with `workload.read` at `team/{tenant}` is meant to see only what its tenant owns (design/multi-tenancy.md,
"Multi-Tenant Visibility": services, volumes and network policies "Own", node health "Aggregated"). Only part of
that holds:

- **`/api/state` and `/api/watch`** filter a team reader only on `desired/service/` keys: `IsFactVisibleToTeams`
  returns true for every other key (tenant/scoped_query.go:99). The readable roots (api/state_access.go:19) also
  hold every service's effective, observed, endpoint, intent, VIP and derived facts, every instance's observed,
  placement, derived, allocation and telemetry facts, and facts that belong to no service: nodes (with each node's
  image list), events, routes, volumes, jobs, tenants, cloud, scheduler and subnets. A payments reader gets all of
  them, for other tenants and for platform-owned services.
- **Events** need a cluster-scope grant on `/api/events/stream`, `/api/logs` and `/api/describe`, but the same event
  facts reach team readers through `/api/state?prefix=event/`.
- **`/api/status`** filters services, instances, gates and config by owner, but returns every service's
  networking (VIP and DNS) and endpoints, every volume and every cloud identity unfiltered (api/status.go:203-210).
  Its secrets section lists every secret it can read and filters only each secret's `granted_to` list
  (api/status.go:505-519).
  - In production nothing leaks: the status scan of `secrets/` is optional (api/status_snapshot.go:45), and the
    api-server role has no `secrets/` rule, so the section is empty for every reader.
  - But any status store that can read `secrets/` would give a team reader every tenant's secret names.
  - The first version of this proposal said secrets were filtered by owner. That was wrong; it was found on
    2026-12-08 while checking the docs, and the production effect was corrected the same day by the patterns review.
  Its instance filter matches the instance's service name only, so the instance of a job named like a team's
  service is shown to that team (api/status.go:239-251).

So the tenant boundary M230 gave to desired facts does not hold for the rest of a service's data, nor for
infrastructure and other tenants' activity.

## What Changes

- **One visibility rule for team readers on all three read surfaces:** a fact is visible to a team reader only when
  it can be attributed to a service owned by one of the reader's teams. Cluster-scope readers keep today's view.
  - **Service-keyed facts** (desired, effective, observed, endpoint, intent, VIP and derived service facts): the
    service's owner, through M230's resolver (D11).
  - **Instance-keyed facts** (observed, placement, derived, network allocation and telemetry instance facts): the
    instance's service from `observed/instance/{id}/service`, then that service's owner. An instance with
    `derived/instance/{id}/job_owner` is a job instance and belongs to no service, whatever its name. Both keys are
    judged at one store revision, so a job created or deleted between two reads is never taken for a service
    instance.
  - **Everything else is hidden from team readers:** nodes and their image lists, events, routes, volumes, jobs,
    tenants, cloud, scheduler, subnets and DNS records. A new store area stays hidden until it is attributed on
    purpose.
  - A missing owner, a missing or unreadable instance mapping, or any lookup error hides the fact (fail closed).
- **`/api/status` for a team reader:** networking and endpoints follow the owner like services; job instances are
  never shown as service instances; volumes and cloud identities are left out. Node entries carry aggregate health
  only (state, capacity, availability, utilization and the count of the team's own placed instances), never per-node
  inventory such as images.
- **Team watches start from a snapshot without a gap:** the stream reads what decides visibility at a known revision
  and watches from the next one, so nothing committed during startup is lost or misjudged. A team watch that may
  have missed an event, or could not decide one, ends with a close frame and a reason, which `cca watch` reports
  with a non-zero exit. Today it ends silently.
- **Secrets in status (user decision 2026-12-08):** a team reader sees only secrets granted to services its tenant
  owns.
- **A canary matrix test (user decision 2026-12-08):**
  - Fixtures: two tenants and platform services, with unique names.
  - A team reader calls every registered API route; no response or stream may contain another tenant's or a
    platform name, and routes that need cluster scope refuse it.
  - A route added later fails the test until it is classified.
- **`/api/gc` deletes each instance in one transaction,** as the instance GC controller does. Today it deletes key by
  key and goes on after a failure, which can leave a job instance's service mapping without its job marker.
- The lookups that decide visibility read the API server's unaudited owner store, as M230 group 13 settled, so they
  write no audit entries.
- **BREAKING (team readers only, intended):** `cca images` shows a team reader no images, because it reads node
  facts; `cca watch event/` and `/api/state?prefix=observed/node/` return nothing to a team reader. A service-scoped
  image view would be a separate capability (user decision 2026-12-08).

**Out of scope:** who may read the audit log and how it is filtered (M230, unchanged); a team-level view of volumes,
routes, jobs or events by their own ownership (none of them has an owner model like services yet; volumes and
secrets still use name prefixes, M179/M209); a service-scoped image view; store-layer access for nodes (M181).

**How others solve it:** Kubernetes shows a namespaced reader only its namespace's objects (events and endpoints
are namespaced) and needs a cluster-wide grant for nodes. Consul filters catalog results by `service:read` and needs
a separate `node:read`. Vault policies and AWS IAM deny anything a grant does not name. All deny by default; this
change does the same, with ownership as the only team-level path in.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `service-ownership`: the requirement "Team readers see only what their tenant owns" now covers every fact family
  on `/api/state`, `/api/watch` and `/api/status`. New requirements:
  - instance facts follow their service's owner, judged at one revision, never through a job instance;
  - a team watch starts from its snapshot without a gap;
  - a forced end of a team watch is reported to the client;
  - every family that can't be attributed to an owned service is hidden;
  - a team's status holds only its owned services' data and aggregate node health.

## Impact

- **Code:**
  - `tenant/scoped_query.go` (`IsFactVisibleToTeams`, `ScanVisibleToTeams`), and `tenant/owner_memo.go` or an
    instance-attribution memo beside it;
  - `api/server.go` (`handleState`, `handleWatch`, `setupWatchStream`, `streamWatchEventsAsSSE`),
    `api/stream_reauthorization.go` (the close frame), `api/visibility.go`;
  - `api/status.go` (`buildStatusFromStore`, `filterInstancesByServiceNames`), `api/handler_gc.go` (one transaction
    per instance).

  No store interface change: the existing compare-only `Transaction`, `ScanWithRevision` and
  `WatchOption.StartRevision` suffice.
- **APIs:** `/api/state`, `/api/watch` and `/api/status` return less to team-scoped readers. Team watches use their
  own store watch instead of the shared multiplexer, and a forced end now sends a close frame. Nothing changes for
  cluster-scope readers. No store key and no CLI flag changes; the one write-path change is `/api/gc`'s
  per-instance transaction.
- **Docs:** design/multi-tenancy.md ("Multi-Tenant Visibility"), Flow 25 in design/runtime-invariant-flows.md,
  `design/graphs/AUTHZ_GRAPH.md`.
- **Proven done by:** the spec scenarios' tests, written first and recorded failing on master; the existing
  ownership, audit and watch tests still passing; `BenchmarkStateScanAsTeamReader` before and after; a by-hand check
  on the deploy cluster with a team reader against every family and `/api/status`; the push E2E run; and a full
  Deploy Testbed run on the final commit (job summary `full run`).
