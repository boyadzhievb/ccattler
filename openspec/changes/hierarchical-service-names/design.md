# Design

## Context

See proposal.md (Why) and the three delta specs (service-naming, service-discovery, service-ownership) for the required behaviour. The end-to-end chain is a new Flow 32 in `design/runtime-invariant-flows.md` ("Service Names and Fact Keys"), written as task 1.1; this document explains the choices behind it.

Revised 2026-12-02 (user decision: restart on master from this design, reusing the 2026-11-16 branch
`m230-hierarchical-service-names` only as reference; D8-D10 added for the items moved from M175).

**Revised 2026-12-07 (user decisions, see "Revision 2026-12-07" below): service names are one DNS label, the tenant
comes only from `owner`, an omitted owner means platform scope, and the splitter and reserved-segment list stay for
names stored by earlier releases.** D3, D5 and D8 change, D9 is withdrawn, D11-D14 are added; the other decisions
stand.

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
- A service name is one DNS label everywhere it is used (keys, VIP, DNS, hostnames, container names).
- A service's tenant comes only from its `owner`, the same way in every component.
- Damage already in a store is visible and cannot get worse; stored services are never stopped or reinterpreted.

**Non-Goals:**
- Repairing, renaming or removing stored invalid services (M206, see Follow-ups).
- Changing the key layout (option B).
- Making a stored nested service's container name valid: on containerd and nerdctl it cannot create containers, as
  in every earlier release (runtime/container.go:987, runtime/containerd.go:822).
- The visibility of non-desired service facts and instance facts to team readers (M296).

## Decisions

### D1. Field roots are registered once, in `types`, and a test reads the constructors
`types` gets one set of service field roots (the first field segment of every service key). A test parses every non-test file of package `types` (since M275 the constructors are split across `types/keys_*.go`) with `go/parser`, finds every `Key*Service*` constructor, takes the literal format string after `service/%s/`, and fails when its first segment is not registered. Dynamic suffixes (`expose/%d`, `tag/%s`, `volume/%s`, `placement/…`) are covered because only the literal root before the first `%` matters.
Alternative: a hand-kept list only — rejected, it is how the current three lists went stale (they miss `command`, `connection`, `probe`, `rollout`, …).

### D2. One splitter, left to right, first segment exempt
`types.SplitServiceFactKey(key, prefix) (serviceName, fieldPath string, isServiceKey bool)`: strip the prefix; the first segment always belongs to the name; scan the following segments left to right; the first one that is a registered root starts the field path; no root means the key is the declaration marker (empty field path). Valid names never contain a root after the first segment (D3), so the first root found is always the start of the field.
The generic first-slash splitter stays for non-service entities (nodes, instances, volumes, routes) and is renamed so it cannot be used for service prefixes by accident; `collect*ValuesBySuffix` gets a service variant.
Alternative: keep the search from the end (`scoped_query.go`) — rejected: a dynamic field path (`config/env/image`) would be cut at the wrong place.

### D3. The name rule lives in `types` and every write path calls it
*Changed 2026-12-07: the rule is now one DNS label (Revision 2026-12-07, D3'). The callers below stay.*
`types.ValidateServiceName(name)` refuses a name whose segment after the first is a registered root, naming that segment. Callers: `lang.Compile` (covers apply through the policy gate and direct, `cca apply --simulate`, `cca run`), `cca lint`, `handleScale` (which already refuses `/` through `ValidateResourceName`; the new check runs as well so the rule does not depend on that). The first segment is exempt, so a flat service named `image` stays valid (its keys are `desired/service/image/image`, which D2 splits correctly).

### D4. A declaration is an empty-valued marker
`collectDeclaredServiceKeys` and any other "is it declared" check accept `desired/service/{name}` only with an empty value. Order cases, both tested: `web` then `web/image` leaves `desired/service/web/image = ""` (marker wins, `web`'s image is damaged); `web/image` then `web` leaves it `"nginx:1.28"` (`web/image` is not declared any more). In both cases no field fact declares a service.

### D5. Stored invalid names are found through their image fact
*Extended 2026-12-07: every stored name with `/` is reported, colliding or not (Revision 2026-12-07, D5').*
Markers can be overwritten (D4), so the startup scan does not rely on them: every compiled service has an image fact, `desired/service/{name}/image`. The scan takes every key under `desired/service/` that ends in `/image`, treats the part before it as a candidate name, and reports the candidates that break D3, with the colliding key (`desired/service/{prefix}/{root}`) and the service `{prefix}` it may have damaged. Reported at `cca server` startup through the logger; the server keeps running (user decision).

### D6. Applies cannot deepen stored damage
On both apply paths (the M217 `AdmissionCheck` hook on the policy gate, and the direct path), the server runs the D5 scan once per apply and refuses when a compiled key equals a stored invalid name's colliding key or lies under its subtree. `cca apply --simulate` uses its own empty store and is unaffected.
Alternative: refuse the whole cluster's applies while any invalid name exists — rejected: unrelated services must stay manageable.

### D7. Migrate readers by package, behind the round-trip test
Every reader classified in task 2.1 as splitting a service key moves to D2. The round-trip test (flat, 2- and 3-segment names, markers, every root, nested and dynamic paths, every prefix family) and a cross-reader test with overlapping names (`payments`, `payments/checkout`) guard the migration. The intent resolver's count collection moves too, which turns on counts for hierarchical services (since the 2026-12-07 revision: for stored nested services only, spec service-naming "A stored nested service keeps its counts").

### D8. Name segments are DNS labels; `port` is reserved too
*Narrowed 2026-12-07: the DNS-label form stays for the one-label name; the reserved set no longer belongs to the
name rule and serves only the stored-collision check (D5, D6) and the constructor registration test.*
`ValidateServiceName` also requires every segment to match a DNS label (`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`, the
same per-label form as node IDs, types/validate.go:41), so a nested name maps to exactly one DNS name (D9). The
reserved set is the field roots plus the per-service sub-keys of the other key spaces keyed by service name: today
only `port` (`network/vip/service/{name}/port`). A test lists every constructor whose path holds a service name
(endpoint, VIP, DNS) and fails when its suffix after the name is not reserved or split from the end. Checked
2026-12-02: every service name in the repository's `.cca` files, docs and tests already fits.
Alternative: escape `/` in the network keys. Rejected: a second naming scheme for the same service.

### D9. Nested services get their ports, VIP and DNS through the splitter
*Withdrawn 2026-12-07 except the splitter use in `extractServiceExposedPorts` (Revision 2026-12-07, D14).*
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

## Revision 2026-12-07

User decisions (2026-12-07, after the container-name finding of task 4b.2): flat names; ownership only from
`owner`; an omitted owner means platform scope; keep the splitter and the reserved-segment list for stored names
("Approved. Proceed with the plan-file revision."). Flow 32 in `design/runtime-invariant-flows.md` changes with it
(task 9.3).

| Decision | Status after the revision |
|---|---|
| D1 roots, D2 splitter, D7 reader migration | Stand. For valid flat names the split equals a first-segment split; the splitter keeps stored nested names apart from their parent (spec service-naming). |
| D3 name rule | Changed: D3'. |
| D4 marker, D6 apply refusal, D10 no service DNS fact | Stand. D6 refuses only keys that collide. |
| D5 startup scan | Extended: D5'. |
| D8 DNS labels, reserved set | Narrowed (see D8). |
| D9 nested VIP and DNS | Withdrawn, except the splitter in `extractServiceExposedPorts` (D14). |

### D3'. A service name is one DNS label
`types.ValidateServiceName` accepts exactly one DNS label (the shared `dnsLabelExpression`, at most 63 characters)
and refuses a name with `/` with a message that names the service and suggests a flat name with `owner <tenant>`.
Callers are unchanged (D3): `lang.Compile` (apply through gate and direct, `--simulate`, `cca run`), `cca lint`,
`handleScale`; D13 adds the references.

### D5'. Every stored name with `/` is reported; collisions are told apart
The D5 scan (image fact plus declaration key) reports every stored candidate that breaks D3'. A candidate with a
reserved segment after its first is a collision: the report names the shared key, the possibly damaged service and
that the key's original owner cannot be determined (either declaration order leaves one value, D4), and D6 refuses
applies writing that key. A candidate without one (`payments/checkout`) collides with nothing: the report names it
as no longer valid, D6 does not refuse applies of `payments`, and its facts stay readable as its own (D2).

### D11. One ownership resolver
`TenantRegistry.ResolveTenantForService` becomes the only source of a service's tenant: a non-empty owner fact gives
the tenant; `store.ErrKeyNotFound` or an empty value gives platform-owned (no tenant, no error); any other read error
is returned and never read as platform-owned. The name fallback goes, and so do the other name-derived tenants:
`lang/compiler.go:367` (no owner fact when `owner` is omitted), `tenant/scoped_query.go:64`, `:101`,
`tenant/policy_gate.go:183` (declared owner only), `tenant/lifecycle.go:274` (export cleanup by the exported
service's owner), `api/server.go:1451` (D12), `tenant/network_isolation.go:46` (`SPIFFEIdentity` no longer strips a
name prefix). `ExtractTenantFromName` stays only for secret and volume names (tenant/secret_isolation.go:62,
tenant/quota.go:199), renamed so that it cannot be taken for services.
What callers do without a tenant is unchanged: quota not enforced, fair share and tenant GC skip it, network
isolation falls back to the base policy engine, a consumer without a tenant cannot use another tenant's export. On a
read error: quota admission and the policy gate refuse with the error, visibility hides the service, tenant GC and
lifecycle skip it this cycle (nothing deleted), network isolation denies.
Alternative: a default tenant for unowned services. Rejected by the user: it invents ownership nobody wrote down.

### D12. Visibility looks up owners, per request and per watch
`tenant.IsFactVisibleToTeams` and `ScanVisibleToTeams` take an owner lookup instead of reading the tenant from the
name. `/api/state`: one memo per request, filled first from owner facts in the scanned result, then by one `Get` per
missing service. `/api/watch`: one memo per stream; an event on `desired/service/{name}/owner` (seen by the handler
before filtering, whether or not delivered) updates the memo before later events are filtered; a deleted owner makes
the service platform-owned. `/api/status`: `collectServiceOwners` already reads owners; `FilterServiceNamesByTeams`
drops the name fallback. `/api/audit`: an entry is in a tenant when its target is a service (a `desired/service/`
fact key or `service/{name}`) owned by the tenant, or the tenant is a whole segment of the acting principal's name;
other targets keep the segment match (rule as revised after review round 1, below). A team watch ends when it may
have missed an event (dropped, overflow, compaction).
Who may read `/api/audit` does not change (M216: cluster-scope `workload.read`, filtered by the reader's team; user
decision 2026-12-07, below).
The cost is measured on 500 services (task 8.4).
Alternative: one full `desired/service/` scan per request. Rejected: most requests are narrow, and the owner is
usually in the scanned result.

### D13. Service references follow the name rule
`lang` checks every service reference with `types.ValidateServiceName`: both sides of network `allow` and `deny`
rules. A reference with `/` could never match a service, so compiling it would hide a dead rule. (The first text also
named `export` and `uses`; the DSL has neither, user decision 2026-12-07 below.)

### D14. Nested DNS and nested hostnames go
The DNS server strips the cluster domain and looks up a VIP only when one label remains; the hostname record lookup
as queried is unchanged. `types.ServiceDNSName` and `ServiceNameFromDNSName` go. `types.ContainerHostname` stays as
the one shared function (runtime and hostname-DNS controller), without its nested branch. Tests whose requirement
the user withdrew are deleted, each recorded in tasks.md with that reason: `network/TestDNSServerResolvesNestedServiceName`
(replaced by `TestDNSServerResolvesFlatServiceNamesOnly`), `runtime/TestBuildRunArgumentsNestedServiceHostname`,
`controllers/TestHostnameDNSNestedServiceUsesReversedHostname`, `types/TestServiceDNSNamesRoundTrip`.
`controllers/TestNetworkControllerAssignsVIPToNestedService` and `TestIntentResolverHierarchicalServiceCounts` stay:
they now prove that a stored nested service keeps its own VIP and counts and leaves its parent's alone.

### Failure cases (revision)

| Case | What the system does |
|---|---|
| Owner fact read fails (not "not found") | Visibility hides the service; quota admission and the policy gate refuse with the error; tenant GC and lifecycle skip it this cycle; network isolation denies. |
| Owner changes during a watch | The owner event updates the stream's memo before later events are filtered. |
| Stored nested service, no owner fact | Platform-owned: team readers no longer see it (they did by name); named in the startup report. |
| Stored nested service on containerd or nerdctl | Its containers cannot be created (`/` in the container name), as in every earlier release; its facts stay its own. |
| Stored colliding name (`payments/image`) | Reported, the shared key keeps its value and is read only as `payments`' field, applies writing it are refused. |

## Store keys, writers and change budget

| Key | Writers | Fencing |
|---|---|---|
| `desired/service/{name}/…` | `cca apply` (compiled facts) | apply is one writer per configuration; the name rule and D6 refuse colliding keys |
| `network/vip/service/{name}`, `…/port` | network controller | single writer (leader) |
| `network/dns/{name}` (removed) | network controller only deletes | single writer; other controllers' sub-namespaces are skipped |
| `endpoint/service/{name}/…` | endpoint controller | single writer |
| `desired/service/{name}/owner` (read by D11, D12) | `cca apply` only (compiled from `owner`; older releases also wrote it from the name) | one writer per configuration; readers only read |

The network controller's output per cycle grows by at most one delete per old service DNS fact, at most 30 per cycle
(D10, tested on 500 services in task 4b.3). The revision adds no controller writes: tenant GC and lifecycle choose
services by owner instead of by name and keep their per-cycle limits; visibility is read-only.

## Risks / Trade-offs

- [A cluster with a service named e.g. `team/scale` stops accepting that configuration] → reported by name at startup and in the apply error; the user renames. Expected rare in a beta; the startup report on the deploy testbed shows whether any exist.
- [Migrating ~30 readers can change behaviour in places the tests do not cover] → each package task names its tests; the cross-reader test runs every migrated reader on the same overlapping names; a Deploy Testbed run before release.
- [D5 misses a service without an image fact] → the compiler refuses a service without an image, so only hand-written facts could lack one; acceptable.
- [The D6 scan adds a `desired/service/` scan per apply] → one prefix scan, small next to compile; measured in task 4.2.
- [A stored name with a dot or capital letter (a quoted DSL name) stops applying] → the startup report (D5) lists it
  like a reserved-segment name; none exists in the repository's examples.
- [Removing `network/dns/{service}` breaks an external reader] → none in the repository (checked 2026-12-02:
  scripts, Ansible, docs only describe it); design/networking.md is updated.
- [A user relies on nested names] → refused with a hint to use `owner`; every service name in the repository's
  configurations is flat (task 5.2); the nested references in examples/reference.cca, README.md and the docs change
  (task 9.1).
- [Team readers lose sight of a stored nested service without an owner fact] → intended (platform-owned); the startup
  report names it.
- [Owner lookups slow state and watch] → memo per request and per stream; measured in task 8.4.
- [Hierarchical services suddenly get autoscaling and quota] → no longer a risk for new services (names are flat); a
  stored nested service keeps the counts the splitter gives it.

## Migration Plan

No data migration. On upgrade the startup report lists every stored name with `/`; applies writing a colliding key
are refused until M206 provides removal. To rename, an operator applies the service under a flat name with
`owner`. Owner facts written by older compilers from the name stay as they are. The network controller deletes the
old `network/dns/{service}` facts, at most 30 per cycle (D10). Rollback: the previous binary resumes the old
splitting rules, name-derived tenants and its DNS facts; no other facts were rewritten.

## Follow-ups

- M206 must deliver removal of an invalid legacy service (nested or colliding) that restores or keeps the surviving service's facts in either declaration order, shown explicitly in `cca diff` (requirement added to M206 in task 6.3).
- M296: team readers get every service's non-desired facts through `/api/state` and `/api/watch` (tenant/scoped_query.go:104).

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
- **2026-12-07, user decision (option A): audit access stays as M216 set it.** The lead-developer found (task 7.3)
  that `/api/audit` needs cluster-scope `workload.read` and filters by the reader's team (api/server.go:1317), so a
  reader with `workload.read` only at `team/payments`, as the first spec text assumed, gets 403. Decided: M230 does
  not change who may read the audit log. Service-related entries are matched to a team by the explicit owner, not
  the service name; entries not about a service keep M216's segment match; the spec no longer promises audit access
  to team-scoped grants, and tests prove both the 403 and the owner match (task 8.7). A team-level audit view, with
  its own scope and security review, is a separate change and not part of M230.
- 2026-12-07 (lead-developer, task 8.4; checked by the main session, for review): an owner key outside a watch's
  prefix (a watch on `desired/service/checkout/image`) gets no owner events, so the stream memo reads that owner from
  the store at each event: the current owner, which can be newer than the event. The `/api/audit` follow stream
  does the same. Five choices within D11, (a)-(e), are listed in tasks.md 8.4.
- 2026-12-07 (lead-developer, task 8.2): the DSL has no `export` or `uses` declaration (`cca lint`: `unknown
  declaration "export"`), so the `export` and `uses` cases of the service-naming scenario "Nested references" cannot
  be written; `design/dsl-reference.md:127` documents an `export` block the parser rejects. **User decision
  2026-12-07:** both are removed from the scenario, the requirement and D13, and the unsupported `export` block is
  removed from `design/dsl-reference.md` (task 11.7).
- **2026-12-07, user decisions after review round 1** (findings verified in the code by the main session; tasks 11.x):
  - **Audit view (restores the principal match):** an audit reader limited to team X gets an entry when its target is
    a service owned by X, or X is a whole path segment of the acting principal's name (its canonical name after the
    kind, split on `/`: `frontend` never matches `frontend-admin` or `notfrontend`; no substring match, the M216
    bug); other targets keep M216's segment match. A target is a service only as a `desired/service/` fact key or
    `service/{name}`, never because it equals a service's name (`dsl`, `cluster`); the policy gate's quota and
    security denials log `service/{name}`.
  - **Omitted owner (HIGH):** configuration is authoritative. An apply that declares a service without `owner`
    deletes a stored owner fact, on both apply paths, so the quota gate and every component agree it is
    platform-owned. Before, the stored owner stayed while the gate treated the service as platform-owned (a quota
    bypass found by the correctness review and the security audit).
  - **Missed watch events (HIGH):** a team watch keeps owners for the stream, so a dropped owner event (the watch
    multiplexer drops when a reader's buffer is full; the stores send overflow or compaction) could keep a moved
    service visible to its old tenant. A dropped event, an overflow or a compaction ends the affected team stream;
    a new stream reads the owners before it delivers facts.
  - **Ownership before deletion:** tenant deletion, garbage collection and quota resolve each service's owner once,
    through one shared helper, and gather every owner they need successfully before deleting anything; a read error
    deletes nothing in that run.
  - Approved as described: the merged tenant CPU sum, typed policy-gate stage names, the renamed DNS hostname test.
    The 14 LOW findings stay recorded (tasks.md 10.2) and are not part of this rework.
- **2026-12-07, user decision (option A) after the 10.3 check: owner lookups for visibility write no audit
  entries; fixed inside M230.** Found by the main session on the deploy cluster: the API server builds every
  `ServiceOwnerMemo` on `apiServer.factStore`, the `AuthorizedStore` that audits each Get and Scan. On the audit
  follow stream (whose memo keeps no owner) each entry about a service reads that service's owner, the read writes an
  entry about the same service, and the stream filters that entry in turn: one seed read gave 785 owner-read entries
  in 7 s, until the stream closed (scratchpad `m230_audit_follow_loop.md`). One-shot reads write one such entry per
  service per request. Decided: the owner lookups that decide what a reader sees (the five memos in api/server.go:
  state key, state scan, watch, audit query, audit follow) read the server's raw store, as the watch multiplexer and
  the audit query already do; they are the server's own authorization metadata, not data returned to the reader.
  `AuthorizedStore` gets no skip-audit flag
  (no bypass path in the security layer). The reader's own request is audited as before. A regression test proves
  that following the audit log writes nothing. The user approved one `code-reviewer` pass on this fix only (beyond
  the two-round limit); tasks group 13.
