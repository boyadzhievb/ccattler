# Proposal

Implements **M230 — Hierarchical Service Names Overwrite Other Services** (Phase 230 in `milestones.md`), a bug
found by the M217 security audit (2026-11-16). Option A was decided with the user on 2026-11-16 (cleanup of
existing damage is M206's job, option 2). Revised on 2026-12-02 (user: "yes", restart on master from the 2026-11-16
proposal): it also covered nested services' VIP and DNS and the service DNS keys, moved here from M175.

**Revised on 2026-12-07 (user decisions): service names are flat, ownership is explicit.** While implementing, the
nested form kept leaking into other name spaces (fact keys, VIP, DNS, container hostnames, and container names, which
containerd refuses with a `/`). The user decided: a service name is one DNS label; the tenant comes only from
`owner`; an omitted owner means platform scope; the shared key splitter and the reserved-segment list stay, to read
names stored by earlier releases correctly. The work done before the revision stays (groups 0-4, tasks.md); nested
VIP/DNS and nested hostnames are withdrawn.

## Why

Service facts live at `desired/service/{name}/{field}`, and a service name may contain `/` (`payments/checkout`,
the team is the first segment). So the declaration of `web/image` is the same key as service `web`'s image:
applying both leaves `web`'s image empty (verified: the compiled facts write `desired/service/web/image` twice,
`"good:1"` then `""`). Any `workload.create` holder can damage a service that shares the prefix. The code that reads
keys back used four different rules to split name from field, so the same key meant different services to
different controllers (fixed in groups 1-2).

A name with `/` also breaks every other place that uses the name: a DNS label can't hold it, the VIP and export keys
collide the same way (`payments/port`, `payments/allow/t1`), and the runtimes name containers `{service}-{id}`
(runtime/container.go:987, runtime/containerd.go:822), which containerd and nerdctl refuse. Each place would need its
own escaping. And the name carries the tenant: when `owner` is omitted, the first segment is taken as the tenant
(lang/compiler.go:367, tenant/tenant.go:59, tenant/policy_gate.go:183, tenant/lifecycle.go:274), while the per-fact
visibility check (tenant/scoped_query.go:101) and the audit filter (api/server.go:1451) look only at the name. So the
desired facts of a flat service with `owner payments` are invisible to the payments team's state and watch views
today.

## What Changes

- **Name rule.** A service name is one DNS label (lowercase letters, digits and `-`, at most 63 characters). A name
  with `/` is refused at every write boundary: configuration apply (policy gate and direct), `cca apply --simulate`,
  `cca lint`, the scale API. A service reference that is not a valid name (either side of a network `allow`/`deny`
  rule) is refused at compile, since it could never match a service. The DSL has no `export` or `uses` declaration.
- **Ownership is explicit.** `owner <tenant>` makes a service tenant-owned. An omitted owner means **platform
  scope**: no tenant, not a tenant named `platform`, and not the `platform` user group. Only cluster-scope grants see
  a platform-owned service; it uses no tenant quota or fair share; tenant deletion and tenant garbage collection never
  take it. No component derives a tenant from a service name any more. Every component resolves ownership through
  one resolver: visibility (state, watch, status, audit), the policy gate, quota, fair scheduling, lifecycle and
  exports, network isolation and SPIFFE identities, shared services, secrets delivery.
- **Readers keep the shared splitter.** Every reader of service-keyed facts splits through `types.SplitServiceFactKey`
  (done in groups 1-2): the first segment belongs to the name, the first registered field root starts the field.
  For valid flat names this equals a first-segment split. It stays so that a name stored by an earlier release
  (`payments/checkout`) is never read as fields of its parent (`payments`).
- **Stored names from earlier releases** (any stored name with `/`) are reported by `cca server` at startup and never
  deleted, renamed, reinterpreted or stopped by this change. A name whose keys collide with another service's
  (`web/image`, `payments/image`) is reported with the shared key, which service may be damaged, and that the key's
  original owner cannot be reconstructed; applies that would write that key are refused. A name that collides with
  nothing (`payments/checkout`) only gets the report; applies of `payments` go on. To rename, an operator applies the
  service under a flat name with `owner`; removing the old one is M206's job.
- **Container names are unchanged.** Keeping the splitter keeps a stored nested service's facts attributed correctly;
  it does not make its container name valid. On the containerd and nerdctl runtimes such a service cannot create its
  containers, as in every earlier release.
- **Declaration markers.** A service counts as declared only by its empty-valued root marker (done).
- **`network/dns/{service}` is removed** (done): nothing reads it. The network controller deletes the old ones, at
  most 30 per cycle; `hostname/` and `instance/` records stay with their controllers.
- **Withdrawn:** nested VIP/DNS (`checkout.payments.cca.local`), the reversed DNS-name mapping, nested container
  hostnames (`db-{id}.payments`), and hierarchical service counts as a feature (the service-scaling delta).
- **Docs and examples** use flat names with `owner`: design/multi-tenancy.md, design/dsl-reference.md,
  design/networking.md, design/network-policy-identity.md, README.md, examples/reference.cca, website guides and
  reference, Flow 32, design/etcd-schema.md, SERVICE_KEY_GRAPH.md, AUTHZ_GRAPH.md, NETWORK_GRAPH.md.

**Out of scope:**
- Removing or renaming an existing invalid service (M206).
- **M296** (filed with this revision): team readers get every service's effective, observed, endpoint, intent,
  network and derived facts through `/api/state` and `/api/watch`, because the per-fact filter checks only
  `desired/service/` keys (tenant/scoped_query.go:104). M230's visibility rule covers what is filtered today:
  desired facts, the status service list and audit entries.
- Secret and volume names that carry a tenant prefix (tenant/secret_isolation.go:62, tenant/quota.go:199; open
  changes `tenant-scoped-secrets`, `secret-name-migration`).
- Who may manage a service: applies and scaling are authorized at cluster scope only
  (security/fact_authorizer.go:35); team grants only read. Unchanged.
- Who may read the audit log (user decision 2026-12-07, option A): `/api/audit` keeps M216's access, cluster-scope
  `workload.read` filtered by the reader's team, so a team-scoped grant gets 403. M230 changes only how an entry
  about a service is matched to a team (by owner). A team-level audit view needs its own change and security review.
- Option B, a separate key level for fields (`desired/service/{name}/spec/{field}`) with a store migration.

## Comparison

| System | Names | Tenancy |
|---|---|---|
| Kubernetes | Service names are DNS labels; uniqueness per namespace. | The namespace is part of the key; RBAC binds to it. |
| Consul | Service names are DNS labels. | Namespaces and admin partitions (Enterprise) are separate from the name. |
| AWS | Resource names are flat. | Ownership comes from the account and tags, never from the name. |
| CCattler (this change) | One DNS label, unique across the cluster (no namespaces). | An explicit `owner` fact; none means platform scope. |

## Capabilities

### New Capabilities

- `service-naming`: valid service names, how a service-keyed fact is split into name and field, what declares a
  service, and how names stored before the rule are reported and protected.
- `service-discovery`: service DNS resolves through the VIP fact, with no separate service DNS fact.
- `service-ownership`: a service's tenant comes only from `owner`, an omitted owner means platform scope, and every
  component resolves ownership the same way.

### Modified Capabilities

None. (The 2026-12-02 `service-scaling` addition, counts for hierarchical services, is withdrawn.)

## Impact

- `types` (name rule), `lang` (compile check of names and references, no owner from the name), `cmd/cca`
  (`cca lint`, startup report), `api` (visibility and audit by owner, apply refusal), `tenant` (one ownership
  resolver, no name fallback), `network` and `types` (flat DNS names only), `runtime`/`types` (container hostname
  without the nested form).
- Users: a configuration with `payments/checkout` is refused with a hint to use `checkout` with `owner payments`; a
  service without `owner` is visible to cluster-scope readers only (as flat services without an owner are today).
  Clusters that hold a stored nested name get a startup report. Service names in the repository's configurations
  are all flat already; the nested references in examples/reference.cca, README.md and the docs change.

## Proof

- Failing tests first, for each requirement (named in the specs), recorded red on master.
- `go test ./...`, lint, the M214 replay case (an apply with a nested name is refused), the push E2E run, and a full
  Deploy Testbed run whose server log shows the startup scan found no invalid names.
- A by-hand check on the deploy cluster: a flat service with `owner payments` is visible to a `team/payments` reader
  and not to another team; a platform-owned one only to a cluster-scope reader; `payments/checkout` is refused; the
  service resolves as `{name}.cca.local`.
- Review: `code-reviewer` and `security-audit` (ownership decides visibility). At most two rounds.
