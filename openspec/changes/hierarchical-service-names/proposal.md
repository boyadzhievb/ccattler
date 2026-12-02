# Proposal

Implements **M230 — Hierarchical Service Names Overwrite Other Services** (Phase 230 in `milestones.md`), a bug
found by the M217 security audit (2026-11-16). Option A was decided with the user on 2026-11-16 (cleanup of
existing damage is M206's job, option 2). Revised on 2026-12-02 (user: "yes", restart on master from the 2026-11-16
proposal, not a rebase of the old branch): it now also covers the two items moved here from M175 on 2026-12-01,
nested services' VIP and DNS, and the service DNS keys.

## Why

Service facts live at `desired/service/{name}/{field}`, and a service name may contain `/` (`payments/checkout`,
the team is the first segment). So the declaration of `web/image` is the same key as service `web`'s image:
applying both leaves `web`'s image empty (verified: the compiled facts write `desired/service/web/image` twice,
`"good:1"` then `""`). Any `workload.create` holder can damage a service that shares the prefix. The code that reads
keys back uses four different rules to split name from field, so the same key means different services to
different controllers.

The same flat layout hurts nested services in the network key spaces (verified on master 2026-12-02):
- **Nested services get no VIP and no DNS.** `extractServiceExposedPorts` (controllers/helpers.go:196) takes the
  first path segment as the name, so `desired/service/payments/checkout/expose/8080` is skipped.
- **The VIP keys collide the same way.** A service named `payments/port` would own
  `network/vip/service/payments/port`, which is service `payments`'s VIP port key (types/keys_network.go:29-36).
- **The DNS server can't name a nested service.** It strips `.cca.local` and looks up
  `network/vip/service/{name}` (network/resolver.go:84). A DNS label can't hold `/`, and a quoted DSL name may
  contain any character (lang/parser.go:2429), so no query reaches `payments/checkout`.
- **`network/dns/{service}` is written and never read.** Only the network controller writes it, and reads it back
  only to delete stale entries (controllers/network.go:184). Nothing resolves through it. A service named
  `hostname/x` or `instance/x` would also land in the other controllers' DNS records (masked today by
  `isControllerOwnedDNSKey`, controllers/network.go:163-177).

## What Changes

- **Name rule.** Every segment of a service name is a DNS label (lowercase letters, digits and `-`, no dots), and
  no segment after the first may equal a reserved segment: a service field root (`image`, `instances`, `scale`,
  `placement`, …) or a per-service sub-key of another key space keyed by service name (`port` in
  `network/vip/service/`). `payments/checkout`, `frontend/web`, `payments/checkout/api` stay valid; `web/image`,
  `web/instances`, `payments/port` are refused at every write boundary (configuration apply and `--simulate`,
  `cca lint`, the scale API).
- **One root list, one splitter** in `types`. Roots are the top-level attribute roots of every service key
  constructor (desired, effective, intent, derived, observed), not every final segment, so `payments/cpu` stays a
  valid name. Every reader of service-keyed facts splits through one function: left to right for service facts,
  and from the end for keys whose name is followed by a fixed number of segments (`endpoint/service/{name}/{id}/{port}`).
  The hand-written field lists, the search-from-the-end rule and the map-order-dependent `splitServiceFactKey` go.
- **Declaration markers.** A service counts as declared only by its empty-valued root marker.
- **Nested services get a VIP and DNS** like flat ones. The DNS name of `payments/checkout` is
  `checkout.payments.cca.local` (DNS order, most specific first, like Kubernetes' `svc.namespace`). The mapping is
  one to one because segments hold no dots.
- **`network/dns/{service}` is removed** (recommended over the milestone's "move to `network/dns/service/`"):
  nothing reads it, so moving it would keep a dead fact. The network controller stops writing it and deletes the
  existing ones once; `hostname/` and `instance/` records stay with their controllers.
- **Behaviour change:** hierarchical services now get their instance counts, autoscaling and scale policy through
  the intent resolver, which today splits at the first `/` and ignores them.
- **Existing collisions.** `cca server` reports at startup every stored service name that breaks the rule, with
  the colliding key and the service it may have damaged. Applies that would write such a colliding key are refused.
  No automatic cleanup.
- **M206 requirement** (roadmap only): pruning must remove an invalid legacy service while keeping or restoring the
  surviving service's facts, in either declaration order, shown explicitly in `cca diff`.
- **Docs and graphs:** Flow 32 in design/runtime-invariant-flows.md, `design/etcd-schema.md`, `design/networking.md`,
  `design/multi-tenancy.md`, NETWORK_GRAPH.md, and a service-key reader inventory graph.

**Out of scope:**
- Removing or renaming an existing invalid service (M206).
- Option B, a separate key level for fields (`desired/service/{name}/spec/{field}`) with a store migration.
- Other hierarchical entities (volumes, routes, secrets) keep their own splitters.
- `/api/scale` accepting hierarchical names (`ValidateResourceName` forbids `/`): a follow-up.

## Comparison

| System | How a name and its attributes are kept apart |
|---|---|
| Kubernetes | One object per key (`/registry/{resource}/{namespace}/{name}`); attributes live inside the object. Names are DNS labels; a service's DNS name is `svc.namespace.svc.cluster.local`. |
| Consul | One catalog entry per service; names are DNS labels; the KV store leaves layout to the user. |
| etcd convention | Keys are opaque; the application must make its layout unambiguous. |
| CCattler (this change) | Keeps the flat per-field layout and hierarchical names; a reserved segment can never appear inside a name, so the first one after the first segment always starts the field; segments are DNS labels, so a nested name has one DNS name. |

## Capabilities

### New Capabilities

- `service-naming`: valid service names, how a service-keyed fact is split into name and field, what declares a
  service, and how names stored before the rule are reported and protected.
- `service-discovery`: every declared service with exposed ports, flat or nested, gets a VIP and a DNS name.

### Modified Capabilities

- `service-scaling`: hierarchical services get their instance counts resolved like flat ones (added requirement).

## Impact

- `types` (roots, name validation, splitter), `lang` (compile-time check), `cmd/cca` (`cca lint`, `--simulate`,
  startup report), `api` (apply refusal), `controllers/network.go` and helpers (ports, VIP, DNS facts), `network/`
  (DNS name mapping), and every reader of service-keyed facts (36 non-test files reference a service prefix; task
  2.1 classifies them).
- Users: a configuration with a name like `web/image`, `payments/port` or a segment with a dot or capital letter is
  refused; clusters that already hold one get a startup report. Nested services become reachable by VIP and DNS.

## Proof

- Failing tests first, for each requirement (named in the specs), recorded red on master.
- `go test ./...`, lint, an M214 replay case (an apply with `web/image` is refused), the push E2E run, and a full
  Deploy Testbed run whose server log shows the startup scan found no invalid names.
- A by-hand check on the deploy cluster: a nested service gets a VIP and resolves as `checkout.payments.cca.local`.
- Review: `code-reviewer` and `security-audit` (any `workload.create` holder could damage another service). At most
  two rounds.
