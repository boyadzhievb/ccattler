# Design

## Context

See proposal.md (Why) and the two delta specs for the required behaviour. The end-to-end chain is a new Flow 32 in `design/runtime-invariant-flows.md` ("Service Names and Fact Keys"), written as task 1.1; this document explains the choices behind it.

Revised 2026-12-02 (user decision: restart on master from this design, reusing the 2026-11-16 branch
`m230-hierarchical-service-names` only as reference; D8-D10 added for the items moved from M175).

Current state, verified in code (2026-11-16; constructor count and files rechecked on master 2026-12-02):

- 116 `Key*Service*` constructors, split by M275 across `types/keys_*.go` (keys_service.go, keys_service_scale.go, keys_rollout.go, keys_placement.go, keys_probe.go, keys_network.go, …); their first field segments form the roots (about 34 on 2026-11-16, recounted in task 1.2).
- Four splitting rules for service keys:
  - `tenant/scoped_query.go` `extractServiceNameFromPath`: 19 hand-listed fields, searched from the end.
  - `tenant/fair_scheduler.go` `extractServiceNameAndField`: 19 hand-listed suffixes, searched from the start.
  - `controllers/helpers.go` `splitFactKeyIntoEntityAndSuffix`: first `/`. Used through `collect*ValuesBySuffix` by the intent resolver, so hierarchical services never get counts.
  - `controllers/helpers.go` `splitServiceFactKey`: iterates a map of known names and takes the first prefix match, so `payments` vs `payments/checkout` depends on Go's map order.
- Ad-hoc `strings` parsing in 31 non-test files that read service prefixes (`scheduler/scheduler.go` 41 operations, `api/status.go` 19, `controllers/autoscale.go` 15, `cmd/cca/command_server.go` 11, …). Not all of them split service keys; task 2.1 classifies each.
- `controllers/intent.go` `collectDeclaredServiceKeys` counts any key under `desired/service/` as a declaration (M217), not only empty-valued markers.
- `lang.WriteCompiledFacts` writes facts one by one in compile order; a service's marker comes first.

## Goals / Non-Goals

**Goals:**
- After this change no new write can create a key that two services claim, and every reader agrees which service a key belongs to.
- Hierarchical services work end to end, counts included.
- Damage already in a store is visible and cannot get worse.

**Non-Goals:**
- Repairing or removing damaged services (M206, see Follow-ups).
- Changing the key layout (option B).

## Decisions

### D1. Field roots are registered once, in `types`, and a test reads the constructors
`types` gets one set of service field roots (the first field segment of every service key). A test parses every non-test file of package `types` (since M275 the constructors are split across `types/keys_*.go`) with `go/parser`, finds every `Key*Service*` constructor, takes the literal format string after `service/%s/`, and fails when its first segment is not registered. Dynamic suffixes (`expose/%d`, `tag/%s`, `volume/%s`, `placement/…`) are covered because only the literal root before the first `%` matters.
Alternative: a hand-kept list only — rejected, it is how the current three lists went stale (they miss `command`, `connection`, `probe`, `rollout`, …).

### D2. One splitter, left to right, first segment exempt
`types.SplitServiceFactKey(key, prefix) (serviceName, fieldPath string, isServiceKey bool)`: strip the prefix; the first segment always belongs to the name; scan the following segments left to right; the first one that is a registered root starts the field path; no root means the key is the declaration marker (empty field path). Valid names never contain a root after the first segment (D3), so the first root found is always the start of the field.
The generic first-slash splitter stays for non-service entities (nodes, instances, volumes, routes) and is renamed so it cannot be used for service prefixes by accident; `collect*ValuesBySuffix` gets a service variant.
Alternative: keep the search from the end (`scoped_query.go`) — rejected: a dynamic field path (`config/env/image`) would be cut at the wrong place.

### D3. The name rule lives in `types` and every write path calls it
`types.ValidateServiceName(name)` refuses a name whose segment after the first is a registered root, naming that segment. Callers: `lang.Compile` (covers apply through the policy gate and direct, `cca apply --simulate`, `cca run`), `cca lint`, `handleScale` (which already refuses `/` through `ValidateResourceName`; the new check runs as well so the rule does not depend on that). The first segment is exempt, so a flat service named `image` stays valid (its keys are `desired/service/image/image`, which D2 splits correctly).

### D4. A declaration is an empty-valued marker
`collectDeclaredServiceKeys` and any other "is it declared" check accept `desired/service/{name}` only with an empty value. Order cases, both tested: `web` then `web/image` leaves `desired/service/web/image = ""` (marker wins, `web`'s image is damaged); `web/image` then `web` leaves it `"nginx:1.28"` (`web/image` is not declared any more). In both cases no field fact declares a service.

### D5. Stored invalid names are found through their image fact
Markers can be overwritten (D4), so the startup scan does not rely on them: every compiled service has an image fact, `desired/service/{name}/image`. The scan takes every key under `desired/service/` that ends in `/image`, treats the part before it as a candidate name, and reports the candidates that break D3, with the colliding key (`desired/service/{prefix}/{root}`) and the service `{prefix}` it may have damaged. Reported at `cca server` startup through the logger; the server keeps running (user decision).

### D6. Applies cannot deepen stored damage
On both apply paths (the M217 `AdmissionCheck` hook on the policy gate, and the direct path), the server runs the D5 scan once per apply and refuses when a compiled key equals a stored invalid name's colliding key or lies under its subtree. `cca apply --simulate` uses its own empty store and is unaffected.
Alternative: refuse the whole cluster's applies while any invalid name exists — rejected: unrelated services must stay manageable.

### D7. Migrate readers by package, behind the round-trip test
Every reader classified in task 2.1 as splitting a service key moves to D2. The round-trip test (flat, 2- and 3-segment names, markers, every root, nested and dynamic paths, every prefix family) and a cross-reader test with overlapping names (`payments`, `payments/checkout`) guard the migration. The intent resolver's count collection moves too, which turns on counts for hierarchical services (spec service-scaling).

### D8. Name segments are DNS labels; `port` is reserved too
`ValidateServiceName` also requires every segment to match a DNS label (`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`, the
same per-label form as node IDs, types/validate.go:41), so a nested name maps to exactly one DNS name (D9). The
reserved set is the field roots plus the per-service sub-keys of the other key spaces keyed by service name: today
only `port` (`network/vip/service/{name}/port`). A test lists every constructor whose path holds a service name
(endpoint, VIP, DNS) and fails when its suffix after the name is not reserved or split from the end. Checked
2026-12-02: every service name in the repository's `.cca` files, docs and tests already fits.
Alternative: escape `/` in the network keys. Rejected: a second naming scheme for the same service.

### D9. Nested services get their ports, VIP and DNS through the splitter
`extractServiceExposedPorts` uses `SplitServiceFactKey`, so `payments/checkout/expose/8080` belongs to
`payments/checkout`. The VIP keys already take the full name. The DNS server maps a query name under the cluster
domain to a service name by reversing its labels (`checkout.payments` → `payments/checkout`), then resolves the VIP
as today (network/resolver.go:84). Hostname records keep their lookup after the VIP miss (NETWORK_GRAPH §4).
Alternative: same order (`payments.checkout.cca.local`). Rejected: DNS puts the most specific label first, and
Kubernetes' `svc.namespace` reads the same way.

### D10. `network/dns/{service}` is removed, not moved
No reader resolves through it (only the network controller writes it and scans it for stale entries,
controllers/network.go:76, :184). Moving it to `network/dns/service/` would keep a fact nobody reads, against the
no-dead-code rule. The network controller stops writing it and deletes every `network/dns/{x}` that is not under
`hostname/` or `instance/` (the existing stale-delete loop, now deleting all of them); after one cycle on an
upgraded cluster none is left. `KeyNetworkDNS`, `ScanNetworkDNS` and `isControllerOwnedDNSKey` go once nothing uses
them; the topological-sort ownership entry (controllers/topological_sort.go:94) narrows to what the network
controller still writes. Writers of `network/dns/`: the network controller (service, removed here), the
hostname-DNS and stateful-DNS controllers (their own sub-namespaces, one writer each).
Alternative: the milestone's move to `network/dns/service/{name}`. Rejected for the reason above; recorded for the
user's decision in the proposal.

## Store keys, writers and change budget

| Key | Writers | Fencing |
|---|---|---|
| `desired/service/{name}/…` | `cca apply` (compiled facts) | apply is one writer per configuration; the name rule and D6 refuse colliding keys |
| `network/vip/service/{name}`, `…/port` | network controller | single writer (leader) |
| `network/dns/{name}` (removed) | network controller only deletes | single writer; other controllers' sub-namespaces are skipped |
| `endpoint/service/{name}/…` | endpoint controller | single writer |

The network controller's output per cycle grows by at most one delete per old service DNS fact, once; the runner's
change budget and the etcd transaction limit are checked in task 2.2 against a store with 500 services.

## Risks / Trade-offs

- [A cluster with a service named e.g. `team/scale` stops accepting that configuration] → reported by name at startup and in the apply error; the user renames. Expected rare in a beta; the startup report on the deploy testbed shows whether any exist.
- [Migrating ~30 readers can change behaviour in places the tests do not cover] → each package task names its tests; the cross-reader test runs every migrated reader on the same overlapping names; a Deploy Testbed run before release.
- [Hierarchical services suddenly get autoscaling and quota] → intended (spec), but listed as a behaviour change in the changelog row.
- [D5 misses a service without an image fact] → the compiler refuses a service without an image, so only hand-written facts could lack one; acceptable.
- [The D6 scan adds a `desired/service/` scan per apply] → one prefix scan, small next to compile; measured in task 4.2.
- [A stored name with a dot or capital letter (a quoted DSL name) stops applying] → the startup report (D5) lists it
  like a reserved-segment name; none exists in the repository's examples.
- [Removing `network/dns/{service}` breaks an external reader] → none in the repository (checked 2026-12-02:
  scripts, Ansible, docs only describe it); design/networking.md is updated.

## Migration Plan

No data migration. On upgrade the startup report lists any invalid stored names; applies touching them are refused until M206 provides removal. The network controller deletes the old `network/dns/{service}` facts on its first cycle (D10). Rollback: the previous binary resumes the old splitting rules and rewrites its DNS facts on its first cycle; no other facts were rewritten.

## Follow-ups

- M206 must deliver removal of an invalid legacy service that restores or keeps the surviving service's facts in either declaration order, shown explicitly in `cca diff` (requirement added to M206 in task 6.3).
- `/api/scale` refuses hierarchical names (`ValidateResourceName`); allowing them is a separate decision.
- Option B (a separate key level for fields) if the root list proves too restrictive.

## Decisions recorded during apply

- 2026-12-02 (lead-developer, task 1.2; to be confirmed by the user): the D8 constructor check also covers
  `observed/metric/service/{name}/{metric}` (`KeyObservedMetric`), a service-keyed family D8 did not list. Its name is
  followed by exactly one dynamic segment, so it is split from the end like the endpoint keys (spec: "Keys with a
  fixed number of segments after the name SHALL be split from the end"); no segment is added to the reserved set.
  Confirmed by the main session 2026-12-02: within the approved spec text, no user decision needed.
- 2026-12-02, main session (applying D8's approved rule; the D8 list "today only `port`" was incomplete):
  `allow` and `uses` are reserved too. `export/{service}` (marker) and `export/{service}/allow/{tenant}`, and
  `import/{consumer}/uses/{service}` (types/keys_tenant.go:104-128) are keyed by service name, so a service named
  `payments/allow/t1` has the export marker `export/payments/allow/t1`, the key of `payments` allowing tenant `t1`.
  The registration test covers every family whose path holds a service name, not only `service/%s` paths.
- 2026-12-02, main session: `TestDNSControllersConvergeWithoutDeletingEachOther` (controllers/network_test.go)
  expects `network/dns/worker`; task 4b.3 changes its expectation to D10 (no service DNS fact; the hostname and
  instance records still converge). This follows the approved service-discovery requirement, not a weakened check.
- 2026-12-02 (lead-developer, run 2; to be confirmed by the user): the cloud load balancer keys are keyed by
  service name too. `observed/cloud/loadbalancer/{name}/address|state` is split from the end (one trailing segment)
  rather than reserving `address` and `state`, common words in team names; `derived/cloud/loadbalancer/{name}/
  pending_operation[/{port}]` and `…/applied_hash[/{port}]` need nothing: their sub-keys are not DNS labels, so no
  valid name holds them. The registration test accepts a segment after a name that is reserved, not a DNS label, or
  in a family listed as split from the end.
- 2026-12-02 (lead-developer, task 2.2; to be confirmed by the user): `quota` is a field root (33 roots, not 32).
  `desired/service/{name}/quota/instances` has no key constructor, so D8's constructor scan did not find it, but the
  intent resolver (`extractQuotaCeilings`) and the tenant fair scheduler read it. Without the root, a nested name's
  `…/quota/instances` would be read as a service named `…/quota`.
- 2026-12-02 (lead-developer, tasks 2.2-2.4; behaviour change to be confirmed by the user): migrating readers fixed
  three defects of the first-slash or text-prefix readers, beyond hierarchical names:
  (a) the cloud load balancer split endpoint keys at the first `/`, so a backend's instance ID held `{id}/{port}`
  and its node was never found; backends now get their node. (b) Every by-name endpoint scan
  (`endpoint/service/{name}/`: agent data plane, network resolver, `cca describe service`, tenant garbage collector)
  also returned a nested service's endpoints as the parent's; they now keep only the service's own keys.
  (c) The tenant garbage collector's `Scan({prefix}{name})` without a trailing `/` also collected services that only
  share a text prefix (`payments/web` took `payments/webapp`'s effective facts); it now keeps only the service's own.
- 2026-12-02 (lead-developer, task 2.4): `security/fact_authorizer.RequiredCapabilityForFactWrite` is not migrated.
  It matches `/secret/`, `/cloud_identity/` and `/image_pull_secret` anywhere in a `desired/service/` key, needs no
  name, and is stricter (fail-closed) than a split would be; a split would only lower requirements for keys no valid
  name can produce.
- 2026-12-02, main session: the four lead-developer records above (metric and load-balancer keys split from the end,
  `quota` as a root, the three defects fixed by the migration, the fact authorizer left as is) apply the approved
  spec ("every reader SHALL split a service-keyed fact the same way, through one shared function") and are
  confirmed without a new user decision. The defect fixes (a) and (b) still need red evidence: a test on realistic
  keys that fails on the pre-migration code (tasks 2.2/2.3 notes).
- 2026-12-02 (lead-developer, task 3.1; confirmed by the main session 2026-12-02): the policy gate answers a configuration it
  cannot parse or compile (stages `syntax`, `schema`) with 400 instead of 403, as the direct path already did.
  `api/TestApplyRefusesServiceNameWithFieldRoot` requires the same 400 on both apply paths; other gate denials
  (authorization, quota, security policy) stay 403.
- 2026-12-02 (lead-developer, task 3.1; to be confirmed by the user): two M217 security-audit tests declared
  `big/instances` and `web/instances` to prove a shadowed count is still seen; the name is now refused at compile.
  `lang/TestServiceInstanceCountsSeeShadowedCounts` keeps its assertion on the facts the name compiled to before
  (built by hand, both orders) and also asserts compile refuses the name. In
  `api/TestApplyAboveLimitNeedsApproval` the case "count shadowed by web/instances" still requires 400 naming web and
  nothing written, but the refusal names `web/instances` instead of the count 700: the name check runs before the
  limit check. The bypass stays closed, earlier.
  Main session 2026-12-02: count check kept with a valid name. The `web/instances` case stays as an extra
  assertion, and the new case "count next to nested web/checkout" (`web` at 700 beside `web/checkout` at 1) requires
  400 naming web and 700 with nothing written on both apply paths, so the M217 count rule is still proven on the api path.
- 2026-12-02 (lead-developer, task 4.1; confirmed by the main session 2026-12-02): the D5 scan also requires the candidate's
  declaration key `desired/service/{candidate}` to exist, with any value (D4: its value may be overwritten, the key
  never is). Without it, valid field paths ending in `/image` (a tag or config file named `image`:
  `desired/service/web/tag/image`) would be reported as invalid services `web/tag`, and D6 would then refuse every
  apply of `web`. Covered by `types/TestFindStoredServiceNameCollisions`.
- **2026-12-02, user decision ("yes"): nested container hostnames in M230; per-ordinal stateful DNS split out.**
  The runtime names a container `{service}-{id prefix}` (runtime/runtime.go:185), so `payments/db` gets the
  hostname `payments/db-abc1234567`, and its hostname DNS record cannot be queried. In 4b, a nested service's
  container hostname and its `network/dns/hostname/` record use D9's reversed form, `db-abc1234567.payments`
  (runtime and `buildContainerHostname`, controllers/hostname_dns.go:57, stay in step); flat names are unchanged.
  Per-ordinal stateful DNS (`network/dns/instance/`, `db-0.cca.local`) is written but never read, for flat services
  too: it becomes its own bug milestone, M295, which also defines its nested form.
