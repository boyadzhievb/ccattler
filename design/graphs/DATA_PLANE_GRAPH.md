# CCattler Data Plane Call Graph

Machine-readable function-level index for the data plane reconciler and all
three providers (nftables, iptables, eBPF). Purpose: trace VIP fact → DNAT
rule flow without reading source files. Load this file instead.

For eBPF-specific BPF program details, see EBPF_GRAPH.md.

## Source File Index

| File | Line Count | Purpose |
|---|---|---|
| `agent/dataplane.go` | 524 | DataPlaneReconciler: reads facts, builds configs, calls provider |
| `network/dataplane.go` | 140 | DataPlaneProvider interface + extension interfaces |
| `network/dataplane_registry.go` | 31 | RegisterDataPlaneFactory / LookupDataPlaneFactory |
| `network/nftables_dataplane.go` | 667 | nftables provider: table kept, content rewritten in one transaction |
| `network/iptables_dataplane.go` | 683 | iptables provider: one-step replacement of each chain |
| `network/ebpf_dataplane.go` | 840 | eBPF provider: BPF map operations (see EBPF_GRAPH) |
| `network/simulator_dataplane.go` | 121 | Test-only provider: records calls, no real rules |
| `network/shadow_dataplane.go` | 141 | Shadow mode: iptables active + nftables comparison |

## Interface Hierarchy

```
DataPlaneProvider                                    [network/dataplane.go:20]
├── ReconcileVIPDataPlane(ctx, []ServiceVIPConfig) error
├── ReconcileRouteDataPlane(ctx, []RouteDataPlaneConfig) error
└── Cleanup(ctx) error

DataPlaneInitializer                                 [network/dataplane.go:100]
└── Initialize(ctx) error                            [eBPF only]

DataPlaneNodeRegistrar                               [network/dataplane.go:106]
└── RegisterNode(ctx, nodeIP, podCIDR) error         [eBPF only]

DataPlaneBridgeRetrier                               [network/dataplane.go:112]
└── RetryBridgeAttachment(ctx, podCIDR) error        [eBPF only]

DataPlanePolicyReconciler                            [network/dataplane.go:125]
└── ReconcilePolicies(ctx) error                     [not yet implemented]

EndpointIdentityRegistrar                            [network/dataplane.go:118]
└── RegisterEndpointIdentity(ctx, ...) error         [not yet implemented]
```

## Provider Registry

```
network/dataplane_registry.go:15
  var dataPlaneFactories = map[string]DataPlaneFactory{}

RegisterDataPlaneFactory(name, factory)              [dataplane_registry.go:19]
└── panics on duplicate name

LookupDataPlaneFactory(name) → DataPlaneFactory      [dataplane_registry.go:28]
└── returns nil if not registered

Registered providers:
  "nftables" → NewNftablesDataPlane()                [built-in, no tag]
  "iptables" → NewIptablesDataPlane()                [built-in, no tag]
  "ebpf"     → NewEbpfDataPlane()                    [//go:build ebpf]
  "simulator" → NewSimulatorDataPlane()              [test code]
  "shadow"   → NewShadowDataPlane()                  [iptables active + nftables compare]
```

## DataPlaneReconciler (agent/dataplane.go)

### DataPlaneReconciler.Reconcile → entry point

```
DataPlaneReconciler.Reconcile(ctx) error             [agent/dataplane.go:53]
├── identifyStaleNodes(ctx) → network.StaleNodes     [once, passed to both builders, M356]
├── reading := &instanceNodeReading{}                [node of each instance, kept for this cycle only]
├── buildServiceVIPConfigs(ctx, staleNodeSet, reading)
│   └── → []ServiceVIPConfig (see below)
├── dataPlaneProvider.ReconcileVIPDataPlane(ctx, serviceVIPConfigs)
│   └── dispatches to nftables/iptables/eBPF provider
├── reconcileRoutes(ctx, serviceVIPConfigs, staleNodeSet, reading)
│   ├── buildRouteDataPlaneConfigs                   [withoutStaleBackends per route, M356]
│   │   └── → []RouteDataPlaneConfig (see below)
│   ├── dataPlaneProvider.ReconcileRouteDataPlane(ctx, routeConfigs)
│   │                                                [always, also with an empty list,
│   │                                                 so the last deleted route is cleared]
│   └── IF provider implements DataPlanePolicyReconciler:
│       └── policyReconciler.ReconcilePolicies(ctx)
└── → errors.Join(VIP, routes, policies, reading.failure())
      [every read or programming failure counts; a port fact that is no number does not, M372]
```

### buildServiceVIPConfigs → fact scan + backend resolution

```
buildServiceVIPConfigs(ctx, staleNodeSet, reading)   [agent/dataplane.go]
├── factStore.Scan(ScanNetworkVIPs)                  [derived/vip/]
│   └── types.SplitServiceVIPKey → serviceName, port key or VIP address (M230)
│   └── factStore.Get(KeyNetworkVIPServicePort(name))
│       └── parse: port number
├── (staleNodeSet from identifyStaleNodes → network.StaleNodes, network/node_staleness.go)
│   ├── factStore.Scan(ScanLeaseNodes)               [lease/node/]
│   ├── skip self (nodeID == local)
│   └── IF now - heartbeat > 30s → staleNodeSet[nodeID] = true
├── sort serviceNames                                [deterministic order]
└── FOR EACH service:
    └── resolveServiceBackends(ctx, name, vipPort, staleNodeSet, reading)
        ├── scanServiceEndpoints → factStore.Scan(ScanEndpoints + name + "/")
        │   └── types.SplitServiceEndpointKey → skip other (nested) services; instanceID, containerPort (M230)
        ├── drop containerPort != vipPort and addresses without ":"  [multi-port: VIP = first exposed port]
        ├── readInstanceNodes(ctx, reading, ids)     [only instances not asked this cycle]
        │   └── network.ObservedInstanceNodes        [network/instance_nodes.go]
        │       └── factStore.ScanPrefixesAtOneRevision(exact node keys), MaxPrefixesPerSnapshotRead each
        ├── FOR EACH endpoint:
        │   ├── IF node unknown (no fact or failed read) → keep endpoint address
        │   ├── IF staleNodeSet[nodeID] → SKIP
        │   ├── IF nodeID == local:
        │   │   └── resolveLocalBackend(ctx, id, containerPort, ...)
        │   │                                        [agent/dataplane.go:451]
        │   │       ├── factStore.Get(KeyObservedInstanceIP(id))
        │   │       │   └── → container bridge IP
        │   │       └── → DataPlaneBackend{containerIP, containerPort}
        │   └── IF nodeID != local:
        │       └── resolveRemoteBackend(ctx, id, nodeID, containerPort)
        │                                            [agent/dataplane.go:472]
        │           ├── factStore.Get(KeyObservedInstanceIP(id))
        │           │   └── IF overlay IP available → use it (VXLAN routable)
        │           ├── factStore.Get(KeyObservedNodeAddress(nodeID))
        │           │   └── → node advertise address
        │           ├── resolveHostPort(ctx, factStore, id, containerPort)
        │           │                                [agent/dataplane.go:423]
        │           │   ├── factStore.Get(KeyObservedInstanceHostPortForPort(id, port))
        │           │   └── FALLBACK: factStore.Get(KeyObservedInstanceHostPort(id))
        │           └── → DataPlaneBackend{nodeIP, hostPort}
        └── → []DataPlaneBackend
```

### buildRouteDataPlaneConfigs → route fact parsing

```
buildRouteDataPlaneConfigs(ctx, serviceVIPConfigs, staleNodeSet, reading)
├── factStore.Scan(ScanDesiredRoutes)                [desired/route/]
├── factStore.Scan(ScanDerivedRoutes)                [derived/route/]
├── build serviceVIPLookup map
├── parseRouteFactsForDataPlane(desiredFacts, derivedFacts)
│                                                    [agent/dataplane.go:290]
│   ├── FOR EACH desired fact:
│   │   ├── parse: routeName, fieldPath
│   │   └── switch fieldPath:
│   │       ├── "service" → entry.serviceName
│   │       ├── "port" → entry.servicePort
│   │       ├── "sticky" → entry.stickyMethod
│   │       ├── "cookie/name" → entry.cookieName
│   │       ├── "cookie/secure" → entry.cookieSecure
│   │       ├── "cookie/httponly" → entry.cookieHTTPOnly
│   │       └── "cookie/samesite" → entry.cookieSameSite
│   └── FOR EACH derived fact:
│       └── "backends" → split by comma → entry.backendAddresses
└── FOR EACH parsedRoute:
    └── buildRouteConfigFromEntry(parsedRoute, vipConfig)
                                                     [agent/dataplane.go:226]
        ├── resolve port (route port or VIP port fallback)
        ├── parseBackendAddressList(backendAddresses)
        │                                            [agent/dataplane.go:255]
        │   └── split "host:port" → DataPlaneBackend
        └── IF stickyMethod == "cookie":
            └── routeConfig.CookieConfig = {Name, Secure, HTTPOnly, SameSite}
```

### PublishAdvertiseAddress / hostPortChanges

```
PublishAdvertiseAddress(ctx)                          [agent/dataplane.go:500]
└── factStore.Put(KeyObservedNodeAddress(nodeID), advertiseAddress)

hostPortChanges(id, portMappings) → []store.Op       [agent/dataplane.go:514]
└── FOR EACH containerPort (sorted, hostPort > 0):
    └── PUT KeyObservedInstanceHostPortForPort(id, port) = hostPort
    written in the agent's guarded publish transaction (start and running path, M267 3e)
```

## Provider 1: NftablesDataPlane (network/nftables_dataplane.go)

### ReconcileVIPDataPlane → one transaction

```
NftablesDataPlane.ReconcileVIPDataPlane(ctx, serviceConfigs)
                                                     [nftables_dataplane.go:109]
├── ensureDummyInterface()                           [nftables_dataplane.go:575]
│   ├── runCommandIdempotent("ip", "link", "add", "cca-vip0", "type", "dummy")
│   └── runCommandStrict("ip", "link", "set", "cca-vip0", "up")
├── lastServiceConfigs = serviceConfigs
├── buildDesiredRuleset()                            [nftables_dataplane.go:133]
│   ├── buildRouteChains(lastRouteConfigs)           [nftables_dataplane.go:218]
│   │   └── FOR EACH sticky route with backends (by name), before the dispatch map:
│   │       ├── "source-ip" → writeSourceIPStickyChain   [nftables_dataplane.go:560]
│   │       │   └── dnatRules: "jhash ip saddr mod N seed 0xcca I dnat to ..." per instance, the last without condition
│   │       ├── "cookie" → cookieProxy.requiredListenPort → writeCookieProxyChain [:545]
│   │       │   └── no proxy: no chain, no dispatch entry, missingProxy names the gate
│   │       └── dispatch[VIP:port] = "rt_<hash>"     [only for a chain that was written]
│   ├── buildTable(configs, desiredChains, desiredVIPs, routeChains)
│   │   │                                            [nftables_dataplane.go:483]
│   │   └── writeServiceChains(services, routeChains.dispatch)  [nftables_dataplane.go:501]
│   │       └── FOR EACH service with backends (sorted by name):
│   │           ├── dispatch[{VIP, proto, port}] = "svc_<hash>" (or its route chain)
│   │           └── writeChain(randomDNATRules(backends, proto))  [:528]
│   │               └── dnatRules [:514]: "numgen random mod <left> 0 dnat to ...", the last "dnat to ..."
│   └── table.replacementText()                      [nftables_dataplane.go:386]  [the canonical text: appliedRuleset]
│       ├── "table ip cca {}\n delete table ip cca\n table ip cca {"
│       ├── writeAllChains: map declaration, nftablesBaseChains [:311]
│       │   (prerouting/output vmap @vip_dispatch, postrouting masquerade, container_isolation 2379-2380),
│       │   service and route chains
│       └── map vip_dispatch { elements = ... }
├── applyDesiredRuleset(ruleset, table)              [nftables_dataplane.go:166]
│   ├── checkDistinctAddresses(lastServiceConfigs) [:145]: two services with instances on one address,
│   │       protocol and port → error, nft is given nothing (the route pass does not skip then)
│   ├── IF initialized: applyNftablesRuleset(table.updateText(active...))   [:380]
│   │   ├── writeEmptiedChains: declare table, map, chains; flush every chain   [:394]
│   │   ├── writeAllChains: the rules                [:343]
│   │   ├── writeEntryChanges: delete gone or retargeted entries, add all wanted  [:416]
│   │   └── writeChainRemovals: flush and delete unwanted chains             [:435]
│   ├── first pass, or the update refused (logged): applyNftablesRuleset(ruleset)  [whole replacement]
│   ├── applyNftablesRuleset                         [nftables_dataplane.go:612]
│   │   ├── os.CreateTemp() → write ruleset
│   │   ├── exec.Command("nft", "-f", tempFile)      ← one transaction
│   │   └── on failure: nftablesMessage(output, tempFile) → short error
│   └── on success: recordAppliedTable [:170] (appliedRuleset, chains, entries); else the old
│       rules stay, the failure is returned and the rest still runs
├── FOR EACH service: ensureVIPAddress(VIP)          [nftables_dataplane.go:586]
│   └── runCommandIdempotent("ip", "addr", "add", VIP+"/32", "dev", "cca-vip0")
└── removeStaleVIPAddresses(desiredVIPs)             [nftables_dataplane.go:599]
    └── removeVIPAddressFromInterface(staleVIP)
```

### ReconcileRouteDataPlane

```
NftablesDataPlane.ReconcileRouteDataPlane(ctx, routeConfigs)
                                                     [nftables_dataplane.go:257]
├── cookieProxy.ReconcileRoutes(routeConfigs)
├── lastRouteConfigs = routeConfigs
├── buildDesiredRuleset()                            [the one builder, as in the VIP pass]
├── IF ruleset != appliedRuleset: applyDesiredRuleset [same pass; a failed apply is returned and retried]
└── → errors.Join(routeChains.missingProxy, apply)   [a gate without a proxy fails every pass]
```

### Cleanup

```
NftablesDataPlane.Cleanup(ctx)                       [nftables_dataplane.go:275]
├── runNft("delete", "table", "ip", "cca")
├── FOR EACH activeVIPAddress: removeVIPAddressFromInterface
├── deleteDummyInterface()                           [iptables_dataplane.go:616]
│   └── exec.Command("ip", "link", "del", "cca-vip0")
└── cookieProxy.Cleanup()                            [and the memory is reset: the next pass replaces the table]
```

## Provider 2: IptablesDataPlane (network/iptables_dataplane.go)

### ReconcileVIPDataPlane → per-chain rebuild

```
IptablesDataPlane.ReconcileVIPDataPlane(ctx, serviceConfigs)
                                                     [iptables_dataplane.go:132]
├── ensureGlobalChainAndJumpRules()                  [iptables_dataplane.go:307]  [every pass]
│   ├── sharedIptablesRules()                        [iptables_dataplane.go:339]
│   │   main chain (-S / -N), PREROUTING and OUTPUT jumps (-C / -I 1), masquerade (-C / -A, masqueradeRuleArgs),
│   │   etcd LOG rate 1/min (-C / -I) and DROP cca0 → 2379,2380 (-C / -A)
│   ├── FOR EACH: ensureIptablesRule(check, add)     [iptables_dataplane.go:369]
│   │   └── add only when the check exits 1 (missing); any other status is an error and adds nothing
│   ├── every iptables command: iptablesCommand (-w iptablesLockWaitSeconds = 5, the xtables lock, M376)
│   └── restored after the first setup → one log line
│   (every rule is tried; initialized only when all are in place; errors returned, the pass goes on)
├── ensureDummyInterface()                           [iptables_dataplane.go:387]
│   ├── runCommandIdempotent("ip", "link", "add", "cca-vip0", "type", "dummy")
│   └── runCommandStrict("ip", "link", "set", "cca-vip0", "up")
├── FOR EACH service:
│   ├── ensureVIPAddress(VIP)                        [iptables_dataplane.go:400]
│   │   └── runCommandIdempotent("ip", "addr", "add", VIP+"/32", "dev", "cca-vip0")
│   └── reconcileServiceChain(config, chainName)     [iptables_dataplane.go:453]
│       ├── dnatDestination(backend)                [IPv4 and port checked]
│       ├── replaceChain(CCA-S-<hash>, rules)       [one iptables-restore --noflush --wait=5:
│       │                                             ":chain - [0:0]", all rules, COMMIT]
│       ├── FOR EACH backend (except last):
│       │   └── iptables -t nat -A CCA-S-<hash> -p tcp
│       │       -m statistic --mode random --probability <1/remaining>   (randomShareMatch)
│       │       -j DNAT --to-destination <addr:port>
│       ├── last backend:
│       │   └── iptables -t nat -A CCA-S-<hash> -p tcp
│       │       -j DNAT --to-destination <addr:port>
│       └── ensureJumpFromMainToService(VIP, port, proto, chain)
│                                                    [iptables_dataplane.go:538]
│           ├── iptables -t nat -C CCA_SERVICES -d VIP/32 -p tcp --dport PORT -j chain
│           └── iptables -t nat -A CCA_SERVICES ... [if absent]
├── removeLegacyChains(legacyServiceChains, "CCA_SVC_", unreplaced)   [iptables_dataplane.go:483]
│   ├── listMainChainRules → jumpTarget with the prefix joins the pending set  [:572, :582]
│   └── removeStaleChains(pending, unreplaced)       [a service that failed keeps its earlier chain]
├── removeStaleChains(activeServiceChains, desired)  [iptables_dataplane.go:498]
│   └── FOR EACH stale chain (by name; a failed removal is returned and the chain stays active):
│       ├── removeJumpRuleFromMainChain(chain)       [iptables_dataplane.go:548]
│       │   └── up to 20 times: listMainChainRules → iptables -D of the rule whose jumpTarget is the chain
│       └── flushAndDeleteChain(chain)               [iptables_dataplane.go:603]
│           └── iptables -t nat -F chain; iptables -t nat -X chain
└── removeStaleVIPAddresses(desiredVIPs)             [iptables_dataplane.go:520]
    └── removeVIPAddressFromInterface(staleVIP)
```

### ReconcileRouteDataPlane

```
IptablesDataPlane.ReconcileRouteDataPlane(ctx, routeConfigs)
                                                     [iptables_dataplane.go:174]
├── IF NOT initialized: ensureGlobalChainAndJumpRules()   [the service part has just checked]
├── cookieProxy.ReconcileRoutes(routeConfigs)        [first, so a new proxy has its port in this pass]
├── FOR EACH route:
│   ├── "source-ip" → reconcileSourceIPStickyChain(config, chain)
│   │                                                [iptables_dataplane.go:220]
│   │   ├── dnatDestination(backend); list = hash(gate + "\x00" + address:port)
│   │   ├── FOR EACH backend: --rcheck rules (xt_recent)
│   │   ├── FOR EACH backend: --set rules, random first choice (randomShareMatch)
│   │   ├── replaceChain(CCA-R-<hash>, rules)
│   │   └── ensureJumpFromMainToService
│   └── "cookie" → reconcileCookieStickyChain(config, chain)
│                                                    [iptables_dataplane.go:255]
│       ├── replaceChain(CCA-R-<hash>, DNAT --to 127.0.0.1:proxyPort)
│       └── ensureJumpFromMainToService
├── removeLegacyChains(legacyRouteChains, "CCA_RT_", unreplaced)      [iptables_dataplane.go:483]
└── removeStaleChains(activeRouteChains, desired)    [iptables_dataplane.go:498]
```

Names (both providers): `hashedFirewallName(prefix, fullName)` [network/firewall_names.go:17] is the prefix and
the first 22 characters of the base32 text of the name's SHA-256: `CCA-S-`, `CCA-R-`, `svc_`, `rt_`, and the
xt_recent lists `cca_rt_<hash>_<backend index>`.

### Cleanup

```
IptablesDataPlane.Cleanup(ctx)                       [iptables_dataplane.go:276]
├── cookieProxy.Cleanup()
├── removeStaleChains(activeRouteChains, nil)        [errors ignored]
├── removeStaleChains(activeServiceChains, nil)      [errors ignored]
├── removeLegacyChains (routes, then services)       [errors ignored; before CCA_SERVICES goes]
├── removeJumpFromBuiltinChain("PREROUTING", "CCA_SERVICES")
├── removeJumpFromBuiltinChain("OUTPUT", "CCA_SERVICES")
├── flushAndDeleteChain("CCA_SERVICES")
├── removeMasqueradeForDNAT()                        [iptables_dataplane.go:532]
├── FOR EACH activeVIPAddress: removeVIPAddressFromInterface
└── deleteDummyInterface()
```

## Provider 3: SimulatorDataPlane (network/simulator_dataplane.go)

```
SimulatorDataPlane.ReconcileVIPDataPlane(ctx, configs)
                                                     [simulator_dataplane.go:40]
├── copy(configsCopy, configs)
├── lastReconciled = configsCopy
└── reconcileCallCount++

SimulatorDataPlane.ReconcileRouteDataPlane(ctx, configs)
                                                     [simulator_dataplane.go:53]
├── copy(configsCopy, configs)
├── lastReconciledRoutes = configsCopy
└── routeReconcileCallCount++

Test accessors:
  LastReconciled() → []ServiceVIPConfig              [simulator_dataplane.go:75]
  LastReconciledRoutes() → []RouteDataPlaneConfig    [simulator_dataplane.go:96]
  ReconcileCallCount() → int                         [simulator_dataplane.go:88]
  RouteReconcileCallCount() → int                    [simulator_dataplane.go:109]
  IsCleanedUp() → bool                              [simulator_dataplane.go:116]
```

## Provider 4: ShadowDataPlane (network/shadow_dataplane.go)

```
ShadowDataPlane.ReconcileVIPDataPlane(ctx, configs)  [shadow_dataplane.go:50]
├── activeProvider.ReconcileVIPDataPlane(ctx, configs) [iptables — real]
├── totalReconciliations++
└── compareVIPRulesets(configs)                       [shadow_dataplane.go:64]
    ├── shadowProvider.GenerateVIPRuleset(configs)    [nftables — shadow]
    └── compareShadowServices(configs, ruleset)       [shadow_dataplane.go:89]
        └── check each service has chain + "numgen random mod N"
```

## Store Key Patterns (what the reconciler reads)

### Reads (DataPlaneReconciler)

| Key Pattern | Where Read |
|---|---|
| `derived/vip/{service}` | `buildServiceVIPConfigs` (VIP address) |
| `derived/vip/{service}/port` | `buildServiceVIPConfigs` (VIP port) |
| `derived/endpoint/service/{service}/{instance}/{port}` | `scanServiceEndpoints` (endpoint IP:port) |
| `observed/instance/{id}/node` | `network.ObservedInstanceNodes` (which node; data plane and gate proxy) |
| `observed/instance/{id}/ip` | `resolveLocalBackend`, `resolveRemoteBackend` (container IP) |
| `observed/instance/{id}/host_port/{port}` | `resolveHostPort` (per-port mapping) |
| `observed/instance/{id}/host_port` | `resolveHostPort` (legacy fallback) |
| `observed/node/{nodeID}/address` | `resolveRemoteBackend` (node advertise IP) |
| `lease/node/{nodeID}` | `identifyStaleNodes` (heartbeat timestamp) |
| `desired/route/{name}/*` | `parseRouteFactsForDataPlane` (route definitions) |
| `derived/route/{name}/backends` | `parseRouteFactsForDataPlane` (route backends) |

### Writes (DataPlaneReconciler)

| Key Pattern | Where Written |
|---|---|
| `observed/node/{nodeID}/address` | `PublishAdvertiseAddress` (node LAN IP) |
| `observed/instance/{id}/hostport/{port}` | `hostPortChanges` in the agent's guarded publish (port mapping, M267 3e; overflow beyond the limit first, 3g) |

## Store Key Data Flow (controller/user writes → reconciler reads)

| Key Pattern | Written By | Read By |
|---|---|---|
| `derived/vip/{service}` | **VIPController**.Reconcile | `buildServiceVIPConfigs` |
| `derived/vip/{service}/port` | **VIPController**.Reconcile | `buildServiceVIPConfigs` |
| `derived/endpoint/service/{svc}/{id}/{port}` | **EndpointController**.Reconcile | `scanServiceEndpoints` |
| `observed/instance/{id}/node` | Agent `publishInstanceStateToStore` | `network.ObservedInstanceNodes` |
| `observed/instance/{id}/ip` | Agent `publishInstanceStateToStore` | `resolveLocalBackend`, `resolveRemoteBackend` |
| `observed/node/{nodeID}/address` | Agent `PublishAdvertiseAddress` | `resolveRemoteBackend` (other nodes) |
| `lease/node/{nodeID}` | Agent heartbeat loop | `identifyStaleNodes` |
| `desired/route/{name}/*` | User via `cca apply` | `parseRouteFactsForDataPlane` |
| `derived/route/{name}/backends` | **RouteController**.Reconcile | `parseRouteFactsForDataPlane` |

## Reverse Index (who calls this function?)

| Function | Called By |
|---|---|
| `DataPlaneReconciler.Reconcile` | Agent `dataPlaneLoop` (every 1s) |
| `NewDataPlaneReconciler` | Agent startup [agent/agent.go] |
| `buildServiceVIPConfigs` | `Reconcile` |
| `identifyStaleNodes` | `buildServiceVIPConfigs` |
| `resolveServiceBackends` | `buildServiceVIPConfigs` (for each service) |
| `scanServiceEndpoints` | `resolveServiceBackends`, `withoutStaleBackends` |
| `endpointInstanceIDs` | `resolveServiceBackends`, `withoutStaleBackends` |
| `readInstanceNodes` | `resolveServiceBackends`, `withoutStaleBackends` |
| `network.ObservedInstanceNodes` | `readInstanceNodes`, `staleBackendFilter.readMissingNodes` |
| `resolveLocalBackend` | `resolveServiceBackends` (if nodeID == local) |
| `resolveRemoteBackend` | `resolveServiceBackends` (if nodeID != local) |
| `resolveHostPort` | `resolveRemoteBackend` |
| `buildRouteDataPlaneConfigs` | `Reconcile` |
| `parseRouteFactsForDataPlane` | `buildRouteDataPlaneConfigs` |
| `buildRouteConfigFromEntry` | `buildRouteDataPlaneConfigs` (for each route) |
| `parseBackendAddressList` | `buildRouteConfigFromEntry` |
| `PublishAdvertiseAddress` | Agent startup [agent/agent.go] |
| `hostPortChanges` | `Agent.hostPortChangesIfSupported` (start publish, running-path publish) |
| `RegisterDataPlaneFactory` | `init()` in each provider's registration file |
| `LookupDataPlaneFactory` | Agent startup (select provider) |
| `NewNftablesDataPlane` | Factory via `RegisterDataPlaneFactory` |
| `NewIptablesDataPlane` | Factory via `RegisterDataPlaneFactory` |
| `NewEbpfDataPlane` | Factory via `RegisterDataPlaneFactory` [ebpf_register.go:15] |
| `NewSimulatorDataPlane` | Test setup |
| `NewShadowDataPlane` | Factory via `RegisterDataPlaneFactory` |
| `buildDesiredRuleset` | `NftablesDataPlane.ReconcileVIPDataPlane`, `ReconcileRouteDataPlane` |
| `applyDesiredRuleset` | `NftablesDataPlane.ReconcileVIPDataPlane`, `ReconcileRouteDataPlane` |
| `buildTable` | `buildDesiredRuleset`, `buildVIPRuleset` |
| `buildVIPRuleset` | `GenerateVIPRuleset` |
| `replacementText` | `buildDesiredRuleset`, `buildVIPRuleset` |
| `updateText` | `applyDesiredRuleset` |
| `recordAppliedTable` | `applyDesiredRuleset` |
| `buildRouteChains` | `buildDesiredRuleset` |
| `checkDistinctAddresses` | `applyDesiredRuleset`, `ReconcileRouteDataPlane` |
| `writeServiceChains` | `buildTable` |
| `applyNftablesRuleset` | `applyDesiredRuleset` |
| `nftablesMessage` | `applyNftablesRuleset` |
| `randomDNATRules` | `writeServiceChains` (for each service) |
| `dnatRules` | `randomDNATRules`, `writeSourceIPStickyChain` |
| `nftablesBaseChains` | `writeAllChains`, `writeEmptiedChains` |
| `writeChain` | `writeServiceChains`, `writeSourceIPStickyChain`, `writeCookieProxyChain`, `writeAllChains`, `writeEmptiedChains` |
| `writeTableStart` | `writeAllChains`, `writeEmptiedChains` |
| `writeSourceIPStickyChain` | `buildRouteChains` |
| `writeCookieProxyChain` | `buildRouteChains` |
| `hashedFirewallName` | `writeServiceChains`, `buildRouteChains`, both iptables reconciles, `reconcileSourceIPStickyChain`, `compareShadowServices` |
| `CookieStickyProxy.requiredListenPort` | `buildRouteChains`, `reconcileCookieStickyChain` |
| `CheckNftablesAvailable` | `resolveRuleBasedDataPlaneBackend` via `hostDataPlaneToolProbes` (agent startup, cmd/cca/command_agent.go) |
| `CheckIptablesAvailable` | `resolveRuleBasedDataPlaneBackend` via `hostDataPlaneToolProbes` (agent startup; auto with neither nft nor iptables, or a forced backend whose tool is missing, exits with an error) |
| `ensureGlobalChainAndJumpRules` | `IptablesDataPlane.ReconcileVIPDataPlane`, `ReconcileRouteDataPlane` |
| `sharedIptablesRules` | `ensureGlobalChainAndJumpRules` |
| `masqueradeRuleArgs` | `sharedIptablesRules`, `removeMasqueradeForDNAT` |
| `ensureIptablesRule` | `ensureGlobalChainAndJumpRules`, `ensureJumpFromMainToService` |
| `reconcileServiceChain` | `IptablesDataPlane.ReconcileVIPDataPlane` (for each service) |
| `randomShareMatch` | `reconcileServiceChain`, `reconcileSourceIPStickyChain` |
| `dnatDestination` | `reconcileServiceChain`, `reconcileSourceIPStickyChain` |
| `iptablesCommand` | `CheckIptablesAvailable`, `ensureIptablesRule`, `listMainChainRules`, `runIptables`, `runIptablesStrict` |
| `replaceChain` | `reconcileServiceChain`, `reconcileSourceIPStickyChain`, `reconcileCookieStickyChain` |
| `ensureJumpFromMainToService` | `reconcileServiceChain`, `reconcileSourceIPStickyChain`, `reconcileCookieStickyChain` |
| `reconcileSourceIPStickyChain` | `IptablesDataPlane.ReconcileRouteDataPlane` |
| `reconcileCookieStickyChain` | `IptablesDataPlane.ReconcileRouteDataPlane` |
| `removeStaleChains` | `IptablesDataPlane.ReconcileVIPDataPlane`, `ReconcileRouteDataPlane`, `Cleanup`, `removeLegacyChains` |
| `removeLegacyChains` | `IptablesDataPlane.ReconcileVIPDataPlane`, `ReconcileRouteDataPlane`, `Cleanup` |
| `listMainChainRules` | `removeLegacyChains`, `removeJumpRuleFromMainChain` |
| `jumpTarget` | `removeLegacyChains`, `removeJumpRuleFromMainChain` |
| `removeStaleVIPAddresses` | `ReconcileVIPDataPlane` (both nftables and iptables) |
| `removeJumpRuleFromMainChain` | `removeStaleChains` |
| `flushAndDeleteChain` | `removeStaleChains`, `Cleanup` |
| `ignoreMissingChain` | `listMainChainRules`, `flushAndDeleteChain` |
| `removeVIPAddressFromInterface` | `removeStaleVIPAddresses`, `Cleanup` |
| `deleteDummyInterface` | `Cleanup` (nftables, iptables) |
| `sanitizeChainName` | legacy chain names in both iptables reconciles |
| `compareShadowServices` | `compareVIPRulesets` (shadow mode) |

## Provider Comparison

| Aspect | nftables | iptables | eBPF |
|---|---|---|---|
| VIP lookup | O(1) verdict map | O(N) chain walk | O(1) hash map |
| Backend selection | `numgen random mod N` | `statistic --mode random` | `bpf_get_prandom_u32() % N` |
| Atomicity | One `nft -f` transaction; table and map kept after the first pass | Each chain replaced in one `iptables-restore` | Per-entry map put/delete |
| Session affinity | `jhash ip saddr` | `xt_recent` module | `cca_affinity` LRU map |
| SNAT | `ct status dnat masquerade` | `--ctstate DNAT -j MASQUERADE` | `cca_tc_snat` on NIC egress |
| Hook point | netfilter (prerouting, output, postrouting) | same | cgroup + tc |
| Kernel requirement | nftables 5.x+ | iptables 2.6+ | 6.6+ (TCX, ct kfuncs) |
| Cleanup | `delete table ip cca` | flush+delete each chain | detach programs, unpin maps |
| Build tag | (default) | (default) | `-tags ebpf` |

## Constants Reference

| Constant | Value | File:Line | Used By |
|---|---|---|---|
| `NodeStalenessThreshold` | `30s` | `network/node_staleness.go` | `StaleNodes` (data plane, gate proxy) |
| `nftablesTableName` | `"cca"` | `nftables_dataplane.go:23` | all nftables functions |
| `nftablesVIPDispatchMap` | `"vip_dispatch"` | `nftables_dataplane.go:27` | `writeTableStart`, `writeEntryChanges` |
| `nftablesServiceChainPrefix` | `"svc_"` | `nftables_dataplane.go:30` | `writeServiceChains` |
| `nftablesRouteChainPrefix` | `"rt_"` | `nftables_dataplane.go:33` | `buildRouteChains` |
| `ContainerBridgeInterface` | `"cca0"` | `nftables_dataplane.go:38` | `nftablesBaseChains` |
| `etcdClientPort` | `2379` | `nftables_dataplane.go:41` | container isolation |
| `nftablesStickyHashSeed` | `0xcca` | `nftables_dataplane.go:48` | `writeSourceIPStickyChain` |
| `etcdPeerPort` | `2380` | `nftables_dataplane.go:44` | container isolation |
| `iptablesMainChain` | `"CCA_SERVICES"` | `iptables_dataplane.go:24` | all iptables VIP functions |
| `iptablesServiceChainPrefix` | `"CCA-S-"` | `iptables_dataplane.go:27` | `ReconcileVIPDataPlane` |
| `iptablesRouteChainPrefix` | `"CCA-R-"` | `iptables_dataplane.go:68` | `ReconcileRouteDataPlane` |
| `recentListPrefix` | `"cca_rt_"` | `iptables_dataplane.go:34` | xt_recent list names |
| `firewallNameHashCharacters` | `22` | `firewall_names.go:13` | `hashedFirewallName` |
| `legacyServiceChainPrefix` | `"CCA_SVC_"` | `iptables_dataplane.go:39` | removal of earlier chains |
| `legacyRouteChainPrefix` | `"CCA_RT_"` | `iptables_dataplane.go:40` | removal of earlier chains |
| `vipDummyInterface` | `"cca-vip0"` | `iptables_dataplane.go:45` | VIP address management |
| `maxJumpRuleRemovalAttempts` | `20` | `iptables_dataplane.go:51` | `removeJumpRuleFromMainChain` |
| `shadowDataPlaneMaxLoggedDivergences` | `10` | `shadow_dataplane.go:19` | `compareVIPRulesets` |

The node's egress rule (M376) is not part of any data plane: a loop of its own in the agent keeps it beside them, see NETWORK_GRAPH "Egress rule".
