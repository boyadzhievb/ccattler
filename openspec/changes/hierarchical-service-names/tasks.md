# Tasks

M230. Every group lands its own tests and docs. Failing tests are recorded (command and failure line) before the code that fixes them. Design decisions D1–D10 are in `design.md`. The branch `m230-hierarchical-service-names` (2026-11-16, 4 commits) is reference only: reuse its tests, `types/service_names.go` and key inventory by hand on master; never rebase or merge it (user decision 2026-12-02).

## 0. Failing tests first

- [x] 0.1 `lang/TestCompileRefusesServiceNamesWithFieldRoots` (valid: `payments/checkout`, `frontend/web`, `payments/checkout/api`, `payments/cpu`, flat `image`; invalid: `web/image`, `web/instances`, `payments/checkout/image`) and `api/TestApplyRefusesServiceNameWithFieldRoot` (both apply paths). Record the failures
  - 2026-12-02, red on master dbd2d27: `lang/service_names_test.go`, `api/service_names_test.go`. Also refused: `payments/port`, `payments/check.out`, `Payments/checkout`, `payments/check_out` (spec "Name segment that is not a DNS label"; a service declaration takes bare identifiers only, so the space case is in `types/TestValidateServiceNameFieldRoots`). The valid names already compile.
  - `go test -count=1 ./lang -run TestCompileRefusesServiceNamesWithFieldRoots`: `name web/image (segment "image") compiled`, the same for `web/instances`, `payments/checkout/image`, `payments/port`, `payments/check.out`, `Payments/checkout`, `payments/check_out`.
  - `go test -count=1 ./api -run TestApplyRefusesServiceNameWithFieldRoot`: on both `policy-gate` and `direct`, `apply of web/image: HTTP 200 {"ok":true,"facts_set":11}, want 400 naming it` and `refused apply wrote desired/service/web/image = ""` (web's image blanked); `apply of payments/port: HTTP 200 {"ok":true,"facts_set":6}` and `refused apply wrote desired/service/payments/port = ""`.
  - 2026-12-02 (run 2, after the decision to reserve `allow` and `uses`; the compile check is not in yet): `payments/allow/t1` and `web/uses` added, red on 7916486 + the test edit: `name payments/allow/t1 (segment "allow") compiled`, `name web/uses (segment "uses") compiled`.
- [x] 0.2 `controllers/TestIntentResolverMarkerMustBeEmptyValued` and `controllers/TestIntentResolverHierarchicalServiceCounts` (spec service-scaling: `payments/checkout` count 3 reaches the effective count; `payments` and `payments/checkout` side by side). Record the failures
  - 2026-12-02, red on master dbd2d27: `controllers/intent_hierarchical_test.go`, `go test -count=1 ./controllers -run 'TestIntentResolver(MarkerMustBeEmptyValued|HierarchicalServiceCounts)'`.
  - `payments/checkout effective instances "", want "3" (changes map[effective/service/payments/instances:2])`: the hierarchical intent is dropped.
  - `web's image fact desired/service/web/image = "nginx:1.28" declared service web/image (declared map[web:2 web/image:5])`. Through `Reconcile` alone the test passed on the 2026-11-16 branch (no candidate name with a root after its first segment reaches the declaration check), so it also asserts the check itself, `keepDeclaredServices(…, collectDeclaredServiceKeys(facts))`, which counts any key as a declaration (D4).
- [x] 0.3 `api/TestApplyRefusedOverStoredNameCollision` and `cmd/cca/TestServerReportsStoredInvalidServiceNames`, each for both declaration orders of `web` and `web/image`. Record the failures
  - 2026-12-02, red on master dbd2d27: `api/service_names_test.go`, `cmd/cca/stored_service_names_test.go`.
  - `go test -count=1 ./api -run TestApplyRefusedOverStoredNameCollision`, both paths and both orders: `apply of web: HTTP 200 {"ok":true,"facts_set":5}, want 400 naming web/image and desired/service/web/image`; `refused apply changed facts (shared key "" → "nginx:1.28", web instances "2")` (web first) and `(shared key "nginx:1.28" → "nginx:1.28", web instances "2")` (web/image first).
  - `go test -count=1 ./cmd/cca -run TestServerReportsStoredInvalidServiceNames`, both orders: `no log line names web/image, desired/service/web/image and the damaged service web; log:` (empty). The scan function does not exist on master, so the test calls a minimal stub, `reportStoredInvalidServiceNames` in `cmd/cca/stored_service_names.go`, whose body is empty and which is not yet called by `cca server` (task 4.1 implements and wires it). The test passes a JSON logger and looks for one line whose field values include `web/image`, the key and `web`.
- [x] 0.4 `controllers/TestNetworkControllerAssignsVIPToNestedService`, `network/TestDNSServerResolvesNestedServiceName` and `controllers/TestNetworkControllerRemovesServiceDNSFacts` (spec service-discovery). Record the failures
  - 2026-12-02, red on master dbd2d27: `controllers/network_nested_service_test.go`, `network/dns_nested_service_test.go`.
  - `go test -count=1 ./controllers -run TestNetworkControllerAssignsVIPToNestedService`: `payments/checkout has no VIP (changes []): key not found`.
  - `go test -count=1 ./controllers -run TestNetworkControllerRemovesServiceDNSFacts`: `legacy service DNS fact network/dns/web = "10.200.0.1" not deleted`. The legacy key is built from `types.ScanNetworkDNS` so the test survives the removal of `KeyNetworkDNS` (4b.3).
  - `go test -count=1 ./network -run TestDNSServerResolvesNestedServiceName`: `checkout.payments.cca.local answered "", want VIP 10.200.0.2`.

## 1. Rule, roots and splitter

- [x] 1.1 Flow 32 "Service Names and Fact Keys" in `design/runtime-invariant-flows.md` (name rule, splitter, declaration marker, stored-damage report and refusal), and the key layout section of `design/etcd-schema.md` (hierarchical names, the roots, the rule; link, do not copy the list)
  - 2026-12-02: Flow 32 placed between Flow 31 and the checklist; it also covers D8-D10 (DNS-label segments, `port`, the from-the-end families, the reversed DNS name, no service DNS fact). `design/etcd-schema.md` §3 "Service names and field roots (M230)" states the rule and links Flow 32 and `types/service_names.go` instead of copying the root list.
- [x] 1.2 Field roots in `types` and `types/TestEveryServiceKeyConstructorUsesARegisteredRoot` (D1, parses every non-test file of `types`; the reserved set adds `port`, D8). Verify by adding a throwaway constructor with an unregistered root: the test fails naming it
  - 2026-12-02: `types/service_names.go` (`serviceFieldRoots`, 32 roots, recounted on master: the same 32 as on 2026-11-16; `reservedServiceNameSegments` = roots + `port`). The test parses every non-test `types/*.go` with `go/parser` and checks every Sprintf format holding `service/%s`: 121 formats on master. Service fact families must start with a registered root, a VIP sub-key must be reserved, endpoint (2 trailing segments) and `observed/metric/service/{name}/{metric}` (1) are split from the end, and any other family fails as unclassified.
  - Throwaway check (`KeyDesiredServiceThrowaway` with `throwaway/x`, `KeyShadowServiceThrowaway` with `%s/shadow/service/%s/x` appended to `types/keys_service.go`, then restored): `go test -count=1 ./types -run TestEveryServiceKeyConstructorUsesARegisteredRoot` → `KeyDesiredServiceThrowaway builds "%s/service/%s/throwaway/x" (prefix PrefixDesired): field root "throwaway" is not in serviceFieldRoots` and `KeyShadowServiceThrowaway builds "%s/shadow/service/%s/x" (prefix PrefixNetwork): service-keyed family is neither split by root, a VIP key, nor listed in splitFromEndFamilies`; passes again after the restore.
  - 2026-12-02 (run 2, decisions in design.md): the reserved set adds `allow` and `uses`; the test now covers every key format in `types` whose arguments hold a service name (parameters `serviceName`, `service`, `consumerService`, `exportedService`, `targetService`, or `name` in a `*Service*` function; a `service/%s` format without one fails), 135 formats: export, import, endpoint, VIP, metric, cloud load balancer, crash-loop, group process, DNS. The segment after a name must be a root (service fact families), reserved, impossible in a name (not a DNS label: `pending_operation`, `applied_hash`), or the family is split from the end (endpoint 2, metric 1, `observed/cloud/loadbalancer/{name}/{address|state}` 1); a name as the last segment is fine.
  - Throwaway checks on the extended test, each restored: with `allow`/`uses` not reserved and the load balancer family not listed → `KeyExportServiceAllowTenant builds "%s%s/allow/%s": segment "allow" after the name is neither reserved nor impossible in a name` (also `ScanExportServiceAllowTenants`, `KeyImportService`, `ScanImportsForService`, `KeyObservedCloudLoadBalancerAddress`, `…State`); with throwaway constructors → `KeyDesiredServiceThrowaway builds "%s/service/%s/throwaway/x": field root "throwaway" is not in serviceFieldRoots` and `KeyShadowServiceThrowaway builds "%s/shadow/%s/%s": a dynamic segment follows the name; list the family in splitFromEndTrailingSegments`.
- [x] 1.3 `types.SplitServiceFactKey` (D2) and `types/TestSplitServiceFactKeyRoundTrip` (flat, 2- and 3-segment names, markers, every root, nested and dynamic field paths, every service prefix family). Verify `go test ./types`
  - 2026-12-02: names `web`, `image`, `port`, `payments`, `payments/checkout`, `payments/checkout/api`, `payments/cpu` × all six service fact prefixes × the marker, every root and nested/dynamic paths (`config/env/image`, `config/file//etc/app.conf`, `init/0/exec`, `rollout/history/3`, …); keys built by constructors split back to `payments/checkout`; malformed keys (empty name segment, other entity) are refused. `go test -count=1 -race ./types` → `ok`.
- [x] 1.4 `types.ValidateServiceName` (D3, D8: DNS-label segments, reserved segments) with `types/TestValidateServiceNameFieldRoots`; the from-the-end split for endpoint and VIP keys with its round-trip cases
  - 2026-12-02: `ValidateServiceName` (DNS label per segment, shared `dnsLabelExpression` now also builds `validNodeIDPattern`; reserved segments after the first); errors name the service and the segment. `SplitServiceKeyFromEnd` and `SplitServiceVIPKey`, with `types/TestSplitServiceKeyFromEndRoundTrip` (endpoint, metric, VIP address and port keys of every round-trip name, flat `port` included). `go test -count=1 ./types` → `ok`; `golangci-lint run ./types/...` → 0 issues. Full `go test -count=1 ./...`: only the nine group-0 tests fail (expected red), nothing else.

## 2. Readers

- [ ] 2.1 Inventory: classify every non-test reader of a service prefix (31 files) as service-key splitter, generic entity splitter, or neither; write the result as a new section in a call graph (`design/graphs/SERVICE_KEY_GRAPH.md`): function and line, prefix parsed, splitter used, callers, marker or field fact. Verify by grepping `strings.(Split|SplitN|Index|Cut|TrimPrefix|HasPrefix|LastIndex)` in those files against the classification
- [ ] 2.2 `controllers/`: helpers (service variant of `collect*ValuesBySuffix`, `splitServiceFactKey` removed, generic splitter renamed), intent (marker detection D4, counts), autoscale, drain, warmzero, rollout, eviction, network, cloud_*, credential_broker, stateful_*, instance, endpoint, clusterscale, init, instance_gc as classified. Verify 0.2 passes and `go test ./controllers`
- [ ] 2.3 `scheduler/scheduler.go`, `api/status.go`, `api/handler_gc.go`, `cmd/cca/command_server.go` as classified. Verify `go test ./scheduler ./api ./cmd/cca`
- [ ] 2.4 `tenant/` (scoped_query, fair_scheduler, quota, garbage_collector, lifecycle, tenant) and `security/` (fact_authorizer, secret_delivery) as classified; the two hand-written field lists removed. Verify `go test ./tenant ./security`
- [ ] 2.5 `controllers/TestServiceKeyReadersAgreeOnOverlappingNames`: every migrated reader, on a store with `payments` and `payments/checkout`, attributes each key to the same service. Verify it passes, and that it fails with `splitServiceFactKey` restored

## 3. Write paths

- [ ] 3.1 `lang.Compile` calls `ValidateServiceName` (covers apply through gate and direct, `--simulate`, `cca run`). Verify 0.1 passes
- [ ] 3.2 `cca lint` and `cca apply --simulate`: `cmd/cca/TestLintAndSimulateRefuseServiceNameWithFieldRoot`
- [ ] 3.3 Scale API: `api/TestScaleRefusesServiceNameWithFieldRoot`

## 4. Stored damage

- [ ] 4.1 Startup scan (D5) in `cca server`: log each invalid stored name with the colliding key and the possibly damaged service, keep running. Verify `TestServerReportsStoredInvalidServiceNames` passes for both orders
- [ ] 4.2 Apply refusal over stored collisions (D6) on both paths. Verify `TestApplyRefusedOverStoredNameCollision` passes for both orders; measure the extra scan on a store with 100 services
- [ ] 4.3 `design/multi-tenancy.md`: the name rule next to the hierarchical naming section; what an operator sees for a stored invalid name and that removal comes with M206

## 4b. Service discovery (D9, D10)

- [ ] 4b.1 `extractServiceExposedPorts` through the splitter; the network controller assigns nested services a VIP. Verify `TestNetworkControllerAssignsVIPToNestedService`
- [ ] 4b.2 DNS server maps reversed labels to the service name (D9). Verify `TestDNSServerResolvesNestedServiceName`
- [ ] 4b.3 The network controller stops writing `network/dns/{service}` and deletes the old ones; `KeyNetworkDNS`, `ScanNetworkDNS`, `isControllerOwnedDNSKey` removed when unused; ownership entry narrowed. Verify `TestNetworkControllerRemovesServiceDNSFacts`; change budget on 500 services
- [ ] 4b.4 Docs: `design/networking.md` (VIP and DNS for nested names, no service DNS fact), NETWORK_GRAPH.md, design/key-ownership-matrix.md

## 5. Verification and review

- [ ] 5.1 `gofmt`, `golangci-lint run ./...` (default and `cloudprovider` tags), `go test ./... -count=1`
- [ ] 5.2 M214 replay case: `apply` of a configuration with `web/image` is refused naming the reserved segment; check `test/e2e/` workloads for names with a reserved segment
- [ ] 5.3 Independent review: `code-reviewer` (correctness and a patterns review against design/Anti-pattern.md) and `security-audit`. At most two rounds; the main session stops after each round and waits for the user's go. Every finding recorded as fixed or rejected with one line; LOW findings recorded, not fixed
- [ ] 5.4 By hand on the deploy cluster: a nested service with an exposed port gets a VIP and `checkout.payments.cca.local` resolves to it from a container; no `network/dns/{service}` fact is left
- [ ] 5.5 The push E2E run after the change passes. Record the run ID
- [ ] 5.6 A full Deploy Testbed run on the final commit (job summary says `full run`); its server log shows the startup scan found no invalid names. Record the run ID

## 6. Roadmap

- [ ] 6.1 `milestones.md` Phase 230 links this change
- [ ] 6.2 Changelog row for M230 names the behaviour changes (names with a reserved segment refused; hierarchical services get counts)
- [ ] 6.3 M206 requirement in `milestones.md`: pruning removes an invalid legacy service while restoring or keeping the surviving service's facts, in either declaration order, with atomicity, idempotency and ownership tests, and an explicit removal in `cca diff`

## Workflow follow-up

- Release with `scripts/release.sh M230 <version>` after 5.6, then archive this change (syncing `service-naming`, `service-discovery` and the `service-scaling` addition into `openspec/specs/`, then `openspec validate --specs --strict`), and move the milestone's checklist and row to milestones-archive.md.
