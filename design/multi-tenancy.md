# Multi-Tenancy

No namespaces. Tenancy is built from **ownership, identity, and policy** as separate concerns.

## Tenants & Ownership

```
tenant payments
tenant frontend
tenant platform
```

A service's owner is written in its configuration and stored as `desired/service/{name}/owner`:

```
service checkout {
    image registry.example/checkout:1.4
    owner payments
}
```

The configuration is authoritative: an apply that declares a service without `owner` deletes a stored owner fact (on
both apply paths, `lang.WriteCompiledFacts`), so the service becomes platform-owned.

Ownership drives visibility, quotas, fair share and cleanup. It comes only from the owner fact, never from the name.
A service without `owner` is **platform-owned**: it has no tenant. That is not a tenant named `platform` and not the
`platform` user group. A platform-owned service is visible only to cluster-scope `workload.read` grants (a
`team/platform` grant does not see it), counts toward no tenant's quota or fair share, and is never removed by tenant
deletion, tenant garbage collection or export cleanup. Every component reads the same owner fact: one service at a
time through `TenantRegistry.ResolveTenantForService`, all services at once through `scanServiceOwners` (one scan, used
by garbage collection, tenant deletion with its export cleanup, the quota instance count and the tenant CPU sum).
When the owner fact cannot be read (an error other than not found), visibility hides the service, quota admission and
the policy gate refuse, and garbage collection and tenant deletion stop before deleting anything in that run, so
nothing treats it as platform-owned.

**Team views of streams and the audit log.** A team-filtered `/api/watch` stream ends when it may have missed an
event: the watch multiplexer's dropped-event signal (an overflow event sent before the subscriber's next event), or
the store's overflow or compaction. Its owners may be stale, so the client reconnects; a new stream reads the owners
before it delivers facts. An audit reader limited to one team sees an entry when one of the team's principals made
it (the team is a whole `/` segment of the principal's name after the kind: `service:frontend/ci` is frontend's,
`service:frontend-admin/ci` and `user:notfrontend` are not), when its target is a service the team owns (only a
`desired/service/` key or `service/{name}`, as scale requests and the policy gate's quota and security denials log
it), or when another target has the team as a whole segment. A bare name such as `dsl` or `cluster` is never a
service target.
Rules and tests: [service-ownership spec](../openspec/specs/service-ownership/spec.md).

## Service Names (M230)

A service name is exactly **one DNS label** (`checkout`, `payments-api`): lowercase letters, digits and `-`, at most
63 characters. A name with `/` (`payments/checkout`) is refused, with a hint to give the service a flat name and its
team as `owner`. The team goes in `owner`, not in the name, and names stay unique across the cluster. Apply (both
paths), `cca apply --simulate`, `cca lint`, the scale API, and service references in network `allow`/`deny` rules
(`any` and `*` excepted) all apply the rule. DNS answers `{service}.cca.local` for one label only. Rules and tests:
[service-naming spec](../openspec/specs/service-naming/spec.md). How stored keys are split: Flow 32 in
[runtime-invariant-flows.md](runtime-invariant-flows.md) and [SERVICE_KEY_GRAPH.md](graphs/SERVICE_KEY_GRAPH.md).

**Names stored before the rule.** A store may still hold a name with `/` from an older release. The server never
deletes, renames, reinterprets or stops it: reads keep splitting its keys as before, and it keeps its own facts, VIP
and instances. When it has a reserved segment after its first (a service field root such as `image` or `instances`,
or a sub-key `port`, `allow`, `uses`), its keys collide with another service's: `web` and `web/image` share
`desired/service/web/image`, which holds one value, and the key's original owner cannot be determined. Instead:

- At startup, `cca server` logs a warning per stored invalid name. A colliding one is logged with fields `service`
  (`web/image`), `reserved_segment` (`image`), `colliding_key` (`desired/service/web/image`) and
  `possibly_damaged_service` (`web`); any other one (`payments/checkout`) only with `service`, as no longer valid.
  The server keeps running.
- An apply that would write a colliding key, or a key under it, is refused with the same details (HTTP 400), so the
  damage cannot grow; applies of unrelated services, and next to names that collide with nothing, go on as before.
- Such a stored service is platform-owned unless it has an owner fact.
- Removing the invalid service comes with M206 (Apply Ownership & Prune); until then an operator sees the warning at
  every start, and the refusal for a colliding service.

## Resource Quotas

Attached to tenants, not namespaces:

```
tenant payments {
    quota {
        cpu 100
        memory 256Gi
        instances 500
        volumes 50
        storage 10Ti
    }
}
```

Stored as facts (`quota_cpu(payments, 100)`), usage is observed (`usage_cpu(payments, 74)`). Admission is arithmetic: `74 + 30 > 100 → DENY`.

## Fair Scheduling

Beyond quotas — weighted fairness prevents starvation:

| Tenant | Weight | Guaranteed CPU |
|--------|--------|----------------|
| platform | 5 | 50 |
| payments | 3 | 30 |
| frontend | 2 | 20 |

Unused guarantees become borrowable.

## Network Isolation (Identity-Based)

No label selectors. Policies reference service identities:

```
network {
    allow web -> checkout port 443
    allow checkout -> database port 5432
    deny web -> database
}
```

When instances move, policies don't change — only derived firewall rules change.

## Service Identity

Every instance gets a SPIFFE identity: `spiffe://ccattler/payments/database`. mTLS between services is automatic — no shared secrets.

## Secret Isolation

Secrets belong to tenants. Only explicitly granted services receive them. Scheduler and network controller never see plaintext. Envelope encryption with master key rotation.

## Shared Services

Cross-tenant exports are stored as `export/{service}` facts, which tenant deletion removes with the exporting
service's owner. The DSL has no `export` or `uses` declaration (`cca lint` refuses `export`), and no command writes
export facts yet.

## Tenant Lifecycle

Creating a tenant automatically creates: identity scope, quota, network boundary, secret space, audit stream. Deleting a tenant triggers ownership-driven garbage collection of all resources.

## Policy Gates (Admission)

Every change passes through a pipeline (borrowed from K8s admission controllers):

```
APPLY → syntax validation → schema validation → RBAC/ABAC → quota check → security policy → mutation → commit
```

## Multi-Tenant Visibility

| What | Team reader (`workload.read` at `team/<tenant>`) | Cluster-scope reader |
|------|------------------------------------------------|----------------------|
| Services, their instances, VIPs, DNS names and endpoints | Own (by `owner`) | All |
| Gates and config entries in status | Own services' | All |
| Secrets | None. `/api/secret` needs `secret.metadata.read` at cluster scope. The status secrets section is empty in production (the api-server role can't read `secrets/`), and for any store that can read it, M296 9.2 limits it to secrets granted to own services | Names and grants with `secret.metadata.read`, values with `secret.read` |
| Node health | Aggregate (status only) | Full |
| Node images, events, volumes, jobs, network policies, tenants, cloud, scheduler | None | All |
| Audit log | Not readable with a team-scoped grant | All; a non-admin reader in a team gets its team's entries ([service-ownership spec](../openspec/specs/service-ownership/spec.md)) |

Volumes and network policies have no owner model yet (M179, M209), so they stay hidden from team readers until
they get one.

### Fact families for a team reader (M296)

What a `workload.read` grant at `team/<name>` gets from `/api/state`, `/api/watch` and `/api/status`. The behaviour
and its tests are in the [service-ownership spec](../openspec/specs/service-ownership/spec.md); how it is built is
in [Flow 25](runtime-invariant-flows.md) and [AUTHZ_GRAPH](graphs/AUTHZ_GRAPH.md).

| Family | Attributed by | A team reader gets it when |
|--------|---------------|----------------------------|
| `{desired,effective,observed,derived}/service/{name}/…`, `intent/user/service/{name}/…`, `intent/autoscaler/service/{name}/…` | the service name in the key | its tenant owns the service |
| `endpoint/service/{name}/…`, `network/vip/service/{name}…` | the service name in the key | its tenant owns the service |
| `observed/instance/{id}/…`, `derived/instance/{id}/…`, `placement/instance/{id}`, `placement/node/{node}/{id}`, `network/allocation/{id}`, `observed/telemetry/instance/{id}/…` | the instance's service mapping, at one store revision with the job marker | the instance is a service instance (no job marker) of a service its tenant owns |
| Cloud load-balancer facts, nodes and node telemetry, events, routes, volumes, jobs, tenants, credentials, DNS, scheduler and any other family | nothing (unattributed) | never: hidden, so a family added later stays hidden until it is attributed on purpose |

In `/api/status` a team reader gets the owned services, their service instances, their networking and endpoint
entries, and node entries with aggregate health only (the instance count holds its own instances). Volumes and cloud
identities are empty. `cca images` finds its nodes through `observed/node/`, which is hidden from a team reader, so it
shows a team reader no images ("no nodes with debug API found"); with `--node` the debug proxy's `images` endpoint
still needs `node.read` at cluster scope, like the other node-level endpoints (`containers`, `stats`, `images/pull`,
Flow 24).

**Exec and logs of the team's own instances (M311).** `cca exec` (`workload.exec`) and `cca logs` (`workload.read`,
with `-f` and `--previous` too) work for a team member on an instance of a service its team owns, when it holds the
capability at exactly `team/<name>`: the same grants that decide visibility, so membership adds nothing. The API's
debug proxy resolves the instance's service and owner from the store at request time, never from the request.
Another team's, a platform-owned, a job, an unmapped or an unknown instance gets one 403 that does not say whether it
exists. An open `cca logs -f` is re-checked every 30 s and cut when the grant is revoked or the owner moves; the CLI
then exits 1. Behaviour and tests: [service-ownership spec](../openspec/specs/service-ownership/spec.md); flow:
[Flow 24](runtime-invariant-flows.md).
