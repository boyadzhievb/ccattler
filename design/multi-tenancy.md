# Multi-Tenancy

No namespaces. Tenancy is built from **ownership, identity, and policy** as separate concerns.

## Tenants & Ownership

```
tenant payments
tenant frontend
tenant platform
```

Every resource carries an owner: `owner(service:checkout, payments)`. Ownership drives authorization, quotas, and cleanup.

## Hierarchical Naming

Filesystem-style paths instead of namespace prefixes:

```
/frontend/web
/payments/checkout
/payments/database
/platform/dns
```

Tenant owns its subtree — `/payments/*` is naturally isolated.

### The name rule (M230)

A service name is stored in its fact keys (`desired/service/payments/checkout/image`), so a segment of the name may
not look like a key segment. Every segment is a DNS label, and no segment after the first may be a reserved segment:
a service field root (`image`, `instances`, `config`, …) or a per-service sub-key (`port`, `allow`, `uses`). So
`payments/checkout/api` and `payments/cpu` are valid, while `web/image` is refused, because its keys would be the keys
of `web`. The first segment is never checked, so a flat service named `image` stays valid. Apply (both paths),
`cca apply --simulate`, `cca lint` and the scale API all refuse such a name. Rules and tests:
[service-naming spec](../openspec/changes/hierarchical-service-names/specs/service-naming/spec.md) (moves to
`openspec/specs/service-naming/` when M230 is archived); how keys are split: Flow 32 in
[runtime-invariant-flows.md](runtime-invariant-flows.md) and [SERVICE_KEY_GRAPH.md](graphs/SERVICE_KEY_GRAPH.md).

**Names stored before the rule.** A store may still hold such a name from an older release (for example `web` and
`web/image`, which share `desired/service/web/image`, whichever was applied last wins its value). The server does not
reinterpret those facts. Instead:

- At startup, `cca server` logs a warning per invalid name, with fields `service` (`web/image`), `reserved_segment`
  (`image`), `colliding_key` (`desired/service/web/image`) and `possibly_damaged_service` (`web`), and keeps running.
- An apply that would write the colliding key, or a key under it, is refused with the same details (HTTP 400), so
  the damage cannot grow; applies of unrelated services go on as before.
- Removing the invalid service comes with M206 (Apply Ownership & Prune: pruning removes it and keeps or restores the
  surviving service's facts); until then an operator sees the warning at every start and the refusal for the
  affected service.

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
    allow frontend/web -> payments/checkout port 443
    allow payments/checkout -> payments/database port 5432
    deny frontend/web -> payments/database
}
```

When instances move, policies don't change — only derived firewall rules change.

## Service Identity

Every instance gets a SPIFFE identity: `spiffe://ccattler/payments/database`. mTLS between services is automatic — no shared secrets.

## Secret Isolation

Secrets belong to tenants. Only explicitly granted services receive them. Scheduler and network controller never see plaintext. Envelope encryption with master key rotation.

## Shared Services

Cross-tenant infrastructure via exports:

```
export platform/dns {
    allow frontend
    allow payments
}
```

Consumers declare `uses platform/dns`.

## Tenant Lifecycle

Creating a tenant automatically creates: identity scope, quota, network boundary, secret space, audit stream. Deleting a tenant triggers ownership-driven garbage collection of all resources.

## Policy Gates (Admission)

Every change passes through a pipeline (borrowed from K8s admission controllers):

```
APPLY → syntax validation → schema validation → RBAC/ABAC → quota check → security policy → mutation → commit
```

## Multi-Tenant Visibility

| Component | Tenant sees | Platform sees |
|-----------|-------------|---------------|
| Services | Own | All |
| Secrets | Own | Metadata only |
| Volumes | Own | All |
| Network policies | Own | All |
| Audit logs | Own | All |
| Node health | Aggregated | Full |
