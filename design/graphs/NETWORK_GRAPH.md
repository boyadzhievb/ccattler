# CCattler Network Function Call Graph

Machine-readable function-level index for the networking subsystem. Purpose:
trace exact call chains, store key patterns, and data flows without reading
source files. Load this file instead.

---

## 1. NetworkController (controllers/network.go)

Pool: `ParseServiceAddressPool` (service_address_pool.go:28) parses `--vip-cidr`; `cca server` and `cca init`
call it through `parseServiceAddressPoolFlag` (cmd/cca/server_controllers.go) and refuse an unusable value.
`NewNetworkController` :28 uses `network.DefaultVIPCIDR`, `NewNetworkControllerWithPool` :34 a parsed pool.

### NetworkController.Reconcile :61

```
NetworkController.Reconcile(ctx, facts)
├── collectDefinedServiceNamesFromFacts(facts)                 :139
├── collectExistingVIPAllocations(facts)                       :77
├── buildServiceAddressChanges(serviceAddressFacts, defined)   service_address_assignment.go:50
│   │   (facts: extractServiceExposedPorts, addresses, collectUnassignedServiceReasons :126)
│   ├── newServiceAddressAllocator(pool, addresses)            service_address_pool.go:74
│   │   └── used set + highest used, usable pool addresses only
│   ├── servicesNeedingAddress                                 :33 (sorted: port without address,
│   │                                                             or declared with a non-IPv4 value)
│   ├── FOR EACH: takeFreeAddress (pool.go:98; after highest, else lowest free)
│   │   ├── free → buildAddressAssignmentChanges :66, group "vip-create/{svc}":
│   │   │         PUT vip/service/{name}, PUT …/port (if exposed), DELETE vip/unassigned/service/{name}
│   │   └── full → buildUnassignedServiceChanges :86, same group:
│   │             DELETE unusable address and port; PUT the reason if changed
│   └── buildObsoleteReasonRemovals :110 (address, deleted or no port)
├── buildStaleVIPRemovalChanges(existingVIPs, defined)         :153
│   └── group "vip-remove/{svc}": DELETE vip/service/{name} and …/port
└── buildLegacyServiceDNSDeletions(facts)                      :121
    └── network/dns/{svc} of releases before M230 (D10), ≤ 30 per cycle, not hostname/ or instance/
```

### Store keys (NetworkController)

| Key Pattern | Op | Purpose |
|---|---|---|
| `network/vip/service/{name}` | Write | VIP address for service; DNS resolves it directly |
| `network/vip/service/{name}/port` | Write | Exposed port for VIP |
| `network/vip/unassigned/service/{name}` | Write | Why the service has no address (M213) |
| `network/dns/{name}` | Delete | Pre-M230 service DNS fact, deleted (D10) |
| `network/dns/hostname/{hostname}` | — | Container hostname → overlay IP (HostnameDNSController; never touched here) |
| `desired/service/{name}/*` | Read | Detect defined services, exposed ports |

---

## 2. EndpointController (controllers/endpoint.go)

### EndpointController.Reconcile :54
```
EndpointController.Reconcile(ctx, facts)
├── parseInstanceFieldsFromFacts(facts)                        [shared helper]
│   └── returns map[instanceID]map[field]value
├── extractServiceExposedPorts(facts)                          [shared helper]
├── detectServicesWithReadinessProbe(facts)                    :71
│   └── reads desired/service/{name}/probe/readiness/method
│       └── returns map[serviceName]bool
├── parseNodeAdvertiseAddresses(facts)                         :85
│   └── collectStringValuesBySuffix(facts, ScanObservedNodes, "address")
│       └── returns map[nodeID]advertiseAddress
├── parseExistingEndpoints(facts)                              :92
│   └── store.FactsWithPrefix(facts, ScanEndpoints)
│       └── returns map["{svc}/{id}/{port}"]value
│
├── buildDesiredEndpoints(instanceFields, servicePorts,        :108
│   serviceHasReadinessProbe, nodeAddresses)
│   ├── FOR EACH instance (sorted by ID):
│   │   ├── skip if state != running
│   │   ├── skip if no overlay IP AND no host port+node address
│   │   ├── skip if no exposed ports for service
│   │   ├── skip if drain_readiness = not_ready
│   │   ├── skip if service has readiness probe AND probe != ready
│   │   └── FOR EACH exposed port:
│   │       ├── IF hasOverlayAddress:
│   │       │   └── endpoint = "{containerIP}:{containerPort}"
│   │       └── ELSE (host port):
│   │           └── endpoint = "{nodeAddress}:{hostPort}"
│   └── returns map["{svc}/{id}/{port}"]endpoint
│
└── computeEndpointDiffChanges(desired, existing)              :174
    ├── PUT endpoint/service/{svc}/{id}/{port} for new/changed
    └── DELETE endpoint/service/{svc}/{id}/{port} for stale
```

### Store keys (EndpointController)

| Key Pattern | Op | Purpose |
|---|---|---|
| `endpoint/service/{svc}/{id}/{port}` | Write | Backend endpoint address |
| `observed/instance/{id}/state` | Read | Instance must be running |
| `observed/instance/{id}/ip` | Read | Container overlay IP |
| `observed/instance/{id}/node` | Read | Node hosting instance |
| `observed/instance/{id}/hostport/{port}` | Read | Per-port host mapping |
| `observed/node/{nodeID}/address` | Read | Node advertise address |
| `desired/service/{name}/ports` | Read | Exposed ports |
| `desired/service/{name}/probe/readiness/method` | Read | Readiness probe config |
| `derived/instance/{id}/drain/readiness` | Read | Drain readiness state |

---

## 3. NetworkPolicyController (controllers/network_policy.go)

### NetworkPolicyController.Reconcile :78
```
NetworkPolicyController.Reconcile(ctx, facts)
├── parseIdentityPolicyRulesFromFacts(facts)                   :95
│   └── FOR EACH policy/network/{name} fact:
│       └── parseIdentityPolicyRuleValue(name, value)          :110
│           └── splits "source:target:port:action"
│           └── returns identityPolicyRule{name, sourceService, targetService, port, action}
│
├── buildServiceEndpointMapFromFacts(facts)                    :131
│   └── FOR EACH endpoint/service/{svc}/{id}/{port} fact:
│       └── parseEndpointFact(fact)                            :153
│           ├── extracts serviceName, instanceID
│           └── extractIPFromEndpointValue(value)              :167
│       └── returns map[serviceName][]serviceEndpointEntry{instanceID, ipAddress}
│
├── parsePlacements(facts)                                     [helpers.go]
│   └── FOR EACH placement/instance/{id} fact:
│       └── returns map[instanceID]nodeID
│
├── compileIdentityRulesToIPRulesPerNode(rules, endpoints, nodeMap)  :190
│   ├── FOR EACH identity rule:
│   │   ├── resolveServiceToIPAddresses(sourceService, endpoints)    :210
│   │   │   └── returns []string of IPs (or ["*"] for wildcard)
│   │   ├── resolveServiceToTargetNodeEntries(targetService, endpoints, nodeMap)  :227
│   │   │   └── joins endpoints with placements → []targetNodeEntry{ipAddress, nodeID}
│   │   └── appendCompiledRulesForPolicyRule(rulesPerNode, sourceIPs, targets, rule)  :248
│   │       └── FOR EACH target × source:
│   │           └── formatCompiledFirewallRule → "sourceIP:targetIP:port:action"
│   │           └── appended to rulesPerNode[target.nodeID]
│   └── sortCompiledRulesPerNode(rulesPerNode)                 :272
│
├── collectExistingDerivedNetworkRules(facts)                  :280
│   └── parseDerivedNetworkRuleKey(factKey)                    :297
│       └── returns map[nodeID]map[ruleIndex]value
│
└── diffDerivedNetworkRules(desired, existing)                 :312
    ├── diffDesiredNodeRules(desired, existing)                :324
    │   ├── PUT derived/network/rule/{nodeID}/{index} for new/changed
    │   └── removeExcessRulesForNode(nodeID, count, existing)  :349
    │       └── DELETE derived/network/rule/{nodeID}/{index} for excess
    └── removeStaleNodeRules(desired, existing)                :366
        └── DELETE all rules for nodes not in desired set
```

### Store keys (NetworkPolicyController)

| Key Pattern | Op | Purpose |
|---|---|---|
| `derived/network/rule/{nodeID}/{index}` | Write | Compiled IP-based firewall rule |
| `policy/network/{name}` | Read | Identity-based policy rules |
| `endpoint/service/{svc}/{id}/{port}` | Read | Service → IP resolution |
| `placement/instance/{id}` | Read | Instance → node mapping |

---

## 4. DNS Server (network/dns.go)

### DNSServer.Start :87
```
DNSServer.Start(ctx)                                           [blocks; one goroutine per admitted query]
├── net.ResolveUDPAddr("udp", listenAddress)
├── net.ListenUDP("udp", udpAddress)
├── goroutine: <-ctx.Done() → close connection
└── loop: ReadFromUDP
    ├── isDNSQueryMessage(packet)                              (network/dns.go:232)  [too short or an answer → drop]
    ├── dnsClientAddress(addr)                                 (network/dns_limiter.go:55)
    ├── limiter.acquire(client)                                :63  [512 per client, 2048 total; over → drop]
    └── goroutine: handleDNSQuery with a 3s context (dnsServerQueryTimeout) → limiter.release(client) :80

DNSServer.handleDNSQuery(ctx, conn, addr, packet)             :149
├── parseDNSQuestion(packet)                                   :239  [name, type, class, end offset]
│   ├── parseDNSQuestionName(packet, 12)                       :287
│   │   └── extracts dotted domain name from DNS wire format
│   ├── false: short header, empty name, or cut off before type and class → drop (M343)
│   └── foldDNSWireName(wire name)                             :261  [labels only, per label lowercaseASCII :274]
├── IF type != A:
│   └── sendEmptyResponse(conn, addr, txid, question)          :218  [NOERROR, no records]
├── lowercaseASCII(queryName)                                  :274  [ASCII only]
├── strip ".{domain}" suffix → nameBelowDomain
├── IF not in domain:
│   └── sendNXDomainResponse(conn, addr, txid, question)       :203
├── IF nameBelowDomain is one label (no ".", M230 D14):
│   └── resolver.ResolveVIP(ctx, nameBelowDomain)               [checkout → network/vip/service/checkout; never a nested name]
│       └── StoreBackedResolver.ResolveVIP                     [see §6]
├── IF more than one label, or VIP not found:
│   ├── resolver.ResolveHostname(ctx, nameBelowDomain)         [as queried: web-abc1234567]
│   │   └── StoreBackedResolver.ResolveHostname                [per-instance hostname DNS]
│   └── IF hostname not found:
│       ├── IF ctx ended (store did not answer in time): no reply
│       └── sendNXDomainResponse
└── buildDNSARecordResponse(txid, question, ipv4)              :310
    └── constructs A record: name pointer, type A, TTL=30s, 4-byte IP
    └── sendDNSReply(conn, addr, response)

sendDNSReply(conn, addr, packet)                               (network/dns_reply.go:16)  [every reply, both processes]
├── dnsSocketAddress(addr, ipv4Socket)                         :37  [IPv4-mapped on a dual-stack socket]
│   └── dnsZoneIndex(zone)                                     :51
└── RawConn.Write → syscall.Sendto(MSG_DONTWAIT)               [never waits; a full buffer drops the reply]
```

---

## 5. DNS Forwarder (network/dns_forwarder.go)

### DNSForwarder.Start :147
```
DNSForwarder.Start(ctx)                                        [blocks]
├── net.ListenUDP("udp", listenAddress)
└── loop: ReadFromUDP → serveDNSPacket                         [in the loop, on the read buffer]

DNSForwarder.serveDNSPacket(ctx, conn, addr, packet)           :199
├── isDNSQueryMessage(packet)                                  (network/dns.go:232)  [too short or an answer → drop]
├── parseDNSQuestion(packet)                                   (network/dns.go:239)
│   └── false → drop: not answered, forwarded or cached (M343)
├── newDNSCacheKey(packet, question)                           :303  [all but the ID; name folded]
├── cache.get(cacheKey)                                        :506
│   └── IF hit: relayDNSResponse → return                      [no goroutine, no slot]
└── forwardUncachedQuery(ctx, conn, addr, packet, question, cacheKey)   :227
    ├── upstreamFor(queryName)                                 :217  [address and limiter]
    │   ├── IF *.cca.local → ccaUpstream (control plane :15353), ccaLimiter
    │   └── ELSE → systemUpstream (host DNS), systemLimiter
    ├── limiter.acquire(client)                                (network/dns_limiter.go:63)  [128 per client; 512 / 4096 total; over → drop]
    ├── pending.join(cacheKey, {addr, ID}, cache)              (network/dns_pending.go:35)  [notes when it asked]
    │   └── no query in progress: cache.get again, under the pending mutex
    ├── IF cached meanwhile: relayDNSResponse → limiter.release
    ├── IF a query is in progress: return                      [the client is on its list]
    └── goroutine (first client only, on a copy of the packet): runSharedQuery   :251
        └── LOOP:
            ├── askUpstream(ctx, upstream, packet, question, cacheKey)      :270
            │   ├── pending.deadline(cacheKey, 3s)          (network/dns_pending.go:63)  [3s after the first asked]
            │   ├── forwardToUpstream(..., deadline, markSent)          :332
            │   │   ├── copy of the query with a random ID (crypto/rand) → DialUDP
            │   │   └── exchangeWithResend(conn, query, question, deadline, markSent)   :354
            │   │       ├── per send: pending.markSent(cacheKey) → Write    (network/dns_pending.go:52)
            │   │       ├── sent again after 1s without a reply, same bytes and socket, if the deadline leaves time
            │   │       └── readMatchingDNSResponse(conn, id, question)     :380  [loop until match or wait ends]
            │   │           ├── waitForDNSPacket(rawConn)                   :401  [one-byte MSG_PEEK, no buffer]
            │   │           └── readDNSPacket(conn, id, question)           :422  [65535-byte pooled buffer]
            │   │               └── answersDNSQuery(packet, id, question)   :444  [ID, QR, question; else skip]
            │   ├── extractTTLFromDNSResponse(response)                     :459  [capped at dnsCacheMaxTTL]
            │   ├── isCacheableDNSResponse(response)                        :325  [no TC, ≤ 4096 bytes]
            │   └── cache.put(cacheKey, response, ttl)                      :519
            ├── IF out of time and not shutting down:
            │   ├── pending.expire(cacheKey, 3s)            (network/dns_pending.go:76)
            │   ├── limiter.release for those the query asked for           [no reply]
            │   └── later ones remain → next round (new socket and ID), else return
            └── ELSE answerWaitingClients(conn, limiter, cacheKey, response) :291
                ├── pending.take(cacheKey)                     (network/dns_pending.go:97)  [after cache.put]
                └── per client: relayDNSResponse (if a reply), then limiter.release

relayDNSResponse(conn, addr, id, response)                     :316  [client's ID on a copy] → sendDNSReply

dnsLimiter.acquire, over a limit                               (network/dns_limiter.go:63)
└── dnsDropLog.record → count(now)                             :105 :113  [one line per 10s, logged with no lock held]

ParseSystemResolvers(resolvConfPath, excludeAddress)           :550
└── reads /etc/resolv.conf → first nameserver != excludeAddress
```

### Constants (DNS)

| Constant | Value | File | Purpose |
|---|---|---|---|
| `DefaultDNSDomain` | `"cca.local"` | `network/dns.go:20` | Service discovery DNS suffix |
| `dnsReadBufferSize` | `512` | `network/dns.go:25` | UDP read buffer (RFC 1035) |
| `dnsHeaderLength` | `12` | `network/dns.go:36` | DNS message header size |
| `dnsTypeAndClassLength` | `4` | `network/dns.go:40` | QTYPE + QCLASS after the name |
| `dnsRecordTypeA` | `1` | `network/dns.go:43` | The only type the control plane answers with records |
| `dnsCacheMaxTTL` | `30s` | `network/dns_forwarder.go:26` | Max cache TTL |
| `dnsForwarderReadTimeout` | `3s` | `network/dns_forwarder.go:30` | One deadline for the matching upstream reply |
| `dnsUpstreamResendDelay` | `1s` | `network/dns_forwarder.go:34` | Unanswered packet is sent again |
| `dnsForwarderMaxCacheEntries` | `1000` | `network/dns_forwarder.go:38` | Cache size limit |
| `dnsUpstreamReadBufferSize` | `65535` | `network/dns_forwarder.go:42` | Upstream replies are read whole |
| `dnsReplyBufferPool` (var) | buffers of 65535 bytes | `network/dns_forwarder.go:46` | Held only while a packet is read |
| `dnsMaxCachedResponseSize` | `4096` | `network/dns_forwarder.go:52` | Larger replies are relayed, not cached |
| `dnsTransactionIDLength` | `2` | `network/dns_forwarder.go:55` | Bytes of the message ID |
| `dnsFlagResponse`, `dnsFlagTruncated` | `0x80`, `0x02` | `network/dns_forwarder.go:58` | QR and TC bits of header byte 2 |
| `dnsServerQueryTimeout` | `3s` | `network/dns.go:29` | Handling of one query in `cca server` |
| `dnsForwarderClientLimit` | `128` | `network/dns_limiter.go:18` | Per client and upstream |
| `dnsForwarderClusterTotalLimit`, `dnsForwarderExternalTotalLimit` | `512`, `4096` | `network/dns_limiter.go:18` | All clients, per upstream |
| `dnsServerClientLimit`, `dnsServerTotalLimit` | `512`, `2048` | `network/dns_limiter.go:26` | `cca server` |
| `dnsDropLogInterval` | `10s` | `network/dns_limiter.go:32` | At most one line about drops |

---

## 6. StoreBackedResolver (network/resolver.go)

### StoreBackedResolver.ResolveVIP :80
```
StoreBackedResolver.ResolveVIP(ctx, serviceName)
└── factStore.Get(ctx, KeyNetworkVIPService(serviceName))
    └── key: network/vip/service/{name}
    └── returns VIP address string
```

### StoreBackedResolver.ResolveEndpoints :46
```
StoreBackedResolver.ResolveEndpoints(ctx, serviceName)
├── factStore.Scan(ctx, "endpoint/service/{name}/")
└── FOR EACH endpoint fact:
    └── parse "ip:port" → types.Endpoint{Service, InstanceID, IP, Port}
```

---

## 7. VXLAN Overlay (agent/vxlan.go)

### VXLANReconciler.Reconcile :84
```
VXLANReconciler.Reconcile(ctx)                                 [from executeNetworkPass: at once, then every 1s; returns error, M372]
├── IF not initialized:
│   └── ensureVXLANInterfaceExists(ctx)                        :218
│       ├── interfaceAlreadyExists(ctx, "cca-vxlan0")          :610  [exists → ensureInterfaceUpWithMTU]
│       ├── detectPhysicalInterfaceForAddress(advertiseAddress) :618
│       │   └── scans net.Interfaces() → finds NIC with agent's IP
│       ├── executeVXLANCreate(ctx, physicalInterface, localAddress)  :667
│       │   └── ip link add cca-vxlan0 type vxlan id 42 dstport 4789 dev {nic} local {ip}
│       ├── deriveVXLANMACAddress(nodeID)                      :644
│       │   └── FNV32a hash → 02:{4 bytes}:{xor byte}
│       ├── executeIPLinkSetAddress(ctx, "cca-vxlan0", mac)    :657
│       ├── executeIPLinkSetUp(ctx, "cca-vxlan0")              :682
│       ├── executeIPLinkSetMTU(ctx, "cca-vxlan0", 1450)       :691
│       └── disableReversePathFilter(ctx, "cca-vxlan0")        :774
│           └── sysctl net.ipv4.conf.{iface}.rp_filter=0 AND net.ipv4.conf.all.rp_filter=0
│
├── disableReversePathFilter(ctx, "cca-vxlan0")                [re-apply every pass]
│
├── interfaceAlreadyExists(ctx, "cca-vxlan0")                  [missing → initialized=false, recreate next pass;
│                                                               ctx ended → return, nothing changed, M372]
│
├── ensureCorrectMACAddress(ctx)                               [re-check every pass]
│   ├── readInterfaceMACAddress("cca-vxlan0")
│   │   └── net.InterfaceByName → HardwareAddr.String()
│   ├── deriveVXLANMACAddress(nodeID)
│   └── IF mismatch: executeIPLinkSetAddress(ctx, "cca-vxlan0", expectedMAC)
│
├── ensureInterfaceUpWithMTU(ctx)                              [re-check every pass]
│   ├── net.InterfaceByName("cca-vxlan0") → vxlanInterfaceRepairs(flags, mtu)
│   ├── IF MTU != 1450: executeIPLinkSetMTU
│   └── IF not up: executeIPLinkSetUp   [agent stopped between "ip link add" and "set up", run 41662762813]
│
├── ensureTunnelSetUp(ctx) error                           vxlan_address.go (M375; before the routes, which are
│   │                                                        programmed also when this fails; the pass then fails)
│   ├── IF runtime is a ContainerNetworkCreator (nerdctl) and it has not succeeded yet, within
│   │   containerNetworkTimeout (10s):
│   │   └── ContainerRuntime.EnsureContainerNetwork(ctx, removeLeft)     runtime/container.go
│   │       └── ensureNetworkExists(ctx, beforeCreate)        [also from Start, with nil]
│   │           ├── networkInspects → ready
│   │           ├── prepareMissingNetwork → nerdctl network ls (not named) → removeOtherAddresses(keep none)
│   │           └── nerdctl network create; failed → networkInspects (a second caller may have created it)
│   │       error → the address is not set
│   └── ensureTunnelAddress(ctx)                             [no command when the address is right]
│       ├── tunnelAddressOfSubnet(nodeSubnet) → {subnet}.0/32    [subnet unknown → error]
│       ├── tunnelInterfaceAddresses() → net.InterfaceByName → Addrs, IPv4 only
│       ├── IF missing: executeIPAddress "add"               ip addr add {subnet}.0/32 dev cca-vxlan0
│       └── removeOtherAddresses(ctx, wanted)                ip addr del, only after the wanted one is there
│
├── discoverPeerNodes(ctx)                                     :333
│   ├── factStore.Scan(ctx, ScanObservedNodes)
│   │   └── buildNodeAddressMap(facts)                         :373
│   │       └── map[nodeID]advertiseAddress from observed/node/{id}/address
│   ├── factStore.Scan(ctx, ScanNetworkNodeSubnets)
│   │   └── buildNodeSubnetMap(facts)                          :386
│   │       └── map[nodeID]subnetCIDR from network/node/{id}/subnet
│   └── exclude self → sort → return []peerNodeInfo
│
├── programPeerRoutes(ctx, peerNodes) error                    :400
│   └── FOR EACH usable peer (unusable or not IPv4: skipped, no failure; own address not IPv4 with peers: failure) → programPeer:
│       ├── deriveVXLANMACAddress(peer.nodeID)
│       ├── executeIPNeighReplace(ctx, gateway, peerMAC)       :726
│       │   └── ip neigh replace {subnet.0} dev cca-vxlan0 lladdr {mac} nud permanent
│       ├── executeIPRouteReplaceOnlink(ctx, subnet, gateway)  :713
│       │   └── ip route replace {subnet} via {gateway} dev cca-vxlan0 onlink
│       ├── executeBridgeFDBAppend(ctx, peerAddress)           :789
│       │   └── bridge fdb append 00:00:00:00:00:00 dev cca-vxlan0 dst {peerIP}
│       └── executeBridgeFDBReplaceUnicast(ctx, peerMAC, peerAddress)  :805
│           └── bridge fdb replace {mac} dev cca-vxlan0 dst {peerIP}
│
└── removeStaleRoutes(ctx, peerNodes)                          [its failures do not count]
    ├── listVXLANRouteSubnets(ctx)                             :828
    │   └── ip route show dev cca-vxlan0 → []subnet
    └── FOR EACH installed subnet not in active peers:
        ├── executeIPRouteDelete(ctx, subnet)                  :758
        └── executeIPNeighDelete(ctx, subnetBaseAddress)       :736
```

### VXLANReconciler.Cleanup (agent/vxlan.go)
```
performAgentShutdownCleanup → Cleanup(ctx)   [after Run returned, so after the network loop ended]
└── initialized OR interfaceAlreadyExists → executeIPLinkDelete   [a cut-off pass may not have recorded it, M372]
```

### VXLANReconciler.EnsureSubnetPublished (agent/vxlan.go)
```
executeAgentCommand → AwaitSubnet(ctx, pause)                 retries until known; only ctx ends it
Agent.SetVXLANReconciler            → containerNetwork = runtime, if it is a ContainerNetworkCreator (M375)
Agent.Run           → EnsureSubnetPublished(ctx)              error → logged
EnsureSubnetPublished → allocateNextFreeSubnet(ctx), then nodeSubnet = subnet if still empty (M375 D3)
    └── RETRY up to 10 times:
        ├── publishedSubnet → Get(KeyNetworkNodeSubnet)       value → done; other error or unparsable → error
        ├── parseClusterCIDRBaseOctets(clusterCIDR)
        ├── factStore.ScanWithRevision(ctx, ScanNetworkNodeSubnets)
        ├── collectOccupiedThirdOctets, findNextFreeThirdOctetForNode
        └── factStore.Transaction(CAS: revision 0, or of the empty value)
            └── PUT network/node/{nodeID}/subnet = "{cidr}"
```

### Container bridge cca0 (runtime/containerd.go, runtime/cni_bridge.go, M222)
```
ContainerdRuntime.ensureCNIInitialized()                       [once, before the first container start]
├── ensureBridgeAddressMatchesSubnet("cca0", networkCIDR)      [networkCIDR = node subnet from AwaitSubnet]
│   ├── net.InterfaceByName("cca0")                            [missing → nothing to do, CNI creates it]
│   ├── staleBridgeAddresses(addresses, networkCIDR)           [every IPv4 address except firstHostAddress/prefix]
│   └── FOR EACH stale: deleteBridgeAddress → ip addr del {addr} dev cca0
└── newContainerdCNINetwork(buildCNIConflist(networkName, networkCIDR))  [bridge plugin, isGateway → assigns {subnet}.1, hairpinMode (M384)]
    └── gocni.New(WithPluginDir(cniPluginDirectories))         [/opt/cni/bin, /usr/libexec/cni, /usr/lib/cni; first hit wins, M279]
```
cca0 holds only the gateway of the node subnet; VIPs are on `cca-vip0`. A redeploy with a new `cluster_cidr` gives the node a new subnet, so the old gateway must go or the bridge plugin refuses every container (Flow 7).

### Release of a container's network (runtime/network_*.go, containerd_start.go, M360, Flow 45)
```
ContainerdRuntime.Start(spec)                                  containerd_start.go
├── [tracked] removeExitedContainer → Status; running, or Unended (M374) → no Stop; exited → Stop
├── isUnsettled / ctx ended                                    → StartError (M374)
├── creator.findImage
├── clearBeforeStart                                           leftover_cleanup.go (M374, below)
├── prepareNetwork → ensureCNIInitialized, releaseNetwork,     error → StartError{PreviousNetworkNotReleased}
│       allocationBlocked → readRecord, addressConflict, sweeper.admitAllocation (network_schedule.go)
├── prepareRunLog
└── startMarked   [lockForStart]                               containerd_start.go, start_mark.go (M374)
    │   (instance-start-{id}.lock exclusive, then container-start.lock shared; host.lockStart = lockMachineFile)
    ├── newStartMark, writeStartMark
    ├── outliveStop(ctx, startSettleLimit)
    ├── launch ── createWithNamespace, attachNetwork, runTask (below)
    ├── success → trackStarted
    ├── stopped and not settled → leaveUnsettled (keeps the lock, closes startGivenUp, one warning)
    └── failure → discardFailedStart: container.Delete, releaseOrLog, sweeper.charge,
        readLeftoverState, withdrawMarkAndSnapshot (withdrawStartMark when the creation found the snapshot
        key taken: launched.ownSnapshot)

launch
├── createWithNamespace   [lockNetwork shared]
│   ├── writeNetworkRecord → writeFileDurably                  network_record.go
│   ├── createNamespaceWithin → runNamespaceCreation → host.createNamespace     network_namespace.go
│   │       (createNetworkNamespace → createOnLockedThread → unshareAndMount
│   │        → bringUpLoopback (lo up, before the bind mount, M384) containerd_netns_linux.go)
│   └── creator.createContainer (annotation io.ccattler.start-attempt)
├── attachNetwork → setUpNetwork (the answer's wait ends with the agent's stop)
└── runTask: NewTask → withdrawBeforeStart → task.Start
        withdrawBeforeStart: withdrawNeverRan, withdrawStartMark; network_record.go, start_mark.go
        (refused → killUnstartedTask: task.Delete WithProcessKill; full extent while never_ran)

Leftover of an interrupted start (leftover*.go, M374)
clearBeforeStart → leftoverSuspected (readStartMark, taskedContainers, readLeftoverState, forgottenOf),
│   leftoverPauses.admitRelease → cleanUpLeftover
cleanUpLeftover → leftoverSuspected (no → confirmUnmounted, finish)
├── host.lockStart(startLockFile) exclusive, one try; then cleanup.first (stop: marked tasked containers)
├── removeProvenLeftovers   [lockNetwork exclusive]: readStartMark, forgottenOf, unendedContainers,
│   readLeftoverState → proveNeverStarted (readRecord, proveNoOtherContainer → proveAttempt,
│   proveOnlyRuntimeInit, proveRuntimeState) → removeLeftover (removeContainer for containerd's created task,
│   else runc delete --force; read again); else keptLeftover
│   ownContainers → findInstanceContainers, readContainerTask (unendedContainers, taskedContainers); a
│   look-up without an answer fails the reading
├── confirmUnmounted → exclusiveAmong → exclusivePaths (agent); mountedAmong → host.leftovers.mountedElsewhere
├── finish (a stop: containerd record removed and confirmed)
└── withdrawMarkAndSnapshot → readStartMark, removeMarkedSnapshot, withdrawStartMark
removeMarkedSnapshot (leftover_snapshot.go) → snapshotInUse (listContainers, container.Info) →
        creator.removeSnapshot → creator.hasSnapshot (snapshotService: namespace's snapshotter)
forgottenOf → findUnlisted → forgottenCandidates (runc states, marks) → listContainers → examineEach
examineEach → examineForgotten per candidate → judgeByMounts (once: exclusiveAmong, mountedAmong)
ContainerMounts → keepLeftoverUse per container (returns a mountCheck) → findForgotten → examineEach, which
        judges those checks and the forgotten ones from the same one reading
RemoveUnstarted (agent volume check) → clearBeforeStart → unendedContainers (none may be left)
machine: newMachineLeftoverHost (leftover_linux.go: cgroup, /proc, mountinfo; leftover_runc.go: runc state)

setUpNetwork(id, netns) → allocateAddress, confirmReachable (only after a reclaim), sweeper.noteAllocation
confirmReachable → host.deleteNeighbour (deleteBridgeNeighbour, cni_bridge.go: ip neigh del),     network_reachability.go
│   host.dialContainer (dialContainerAddress, TCP port 1) → addressAnswered; no answer →
│   networkWaitError(unansweredAddressError) → StartError{PreviousNetworkNotReleased, UnansweredAddress}
allocateAddress   [lockAddresses]                              network_address.go
├── restoreReservations → createFileDurably / writeFileDurably
├── readRecord
├── address in range  → giveBackAddress → usableHardwareAddress, reclaimAddress →
│                       cniNetwork.Setup(IgnoreUnknown, IP, MAC) → hardwareAddressFromCNIResult
├── address outside   → readdress → cniNetwork.Setup, warning
├── no address        → firstAllocation → cniNetwork.Setup (record never_ran; failed: rememberLeftAllocation)
└── rememberAddress → writeNetworkRecord, syncPath

releaseNetwork(id) → releaseExtentOf(id, releaseNetworkOnly)   network_release.go
├── creationPending
├── readNetworkResources → attributeDestroyed                  network_resources.go; nothing of id → done
├── with a record (owned()), before any lock: otherVariantHolds                 network_variant.go:97, M376
│   │   logs only: no admitRelease, no error, no charge; outside the release's time
│   ├── otherPause.running → logOtherVariantSkipped            (1 min after a timeout, all IDs)
│   ├── readOtherVariant (limit 1s): runFirewall(iptables --version) → placeOfVersion; other = iptables-nft, or
│   │       iptables-legacy when legacyNATTableExists → readNATTable(tool) → ownIptablesEntries
│   └── failure → noteOtherVariantFailure → otherPause.begin (its own command timed out) | logOtherVariantFailure
├── [network extent] settled → keptOnly, readOwnNATEntries     nothing to do in the variant in use
├── [network extent] settled and something found: clearReleasedUnderLock :129
│       → withReleaseProof (lock wait 1s) → clearOtherVariant; error → logOtherVariantFailure
├── sweeper.admitRelease(id), network_schedule.go
├── releaseUnderLock → withReleaseProof (network_release.go:129) [lockNetwork exclusive, lockAddresses;
│   │       both waited for at most releaseTimeout]
│   ├── readNetworkResources; nothing of id → done; damaged record → damagedRecordError
│   ├── proveAbsence → readEveryContainer → readContainerdMounts, holderNames; readStartMark +
│   │       readLeftoverState (marked state left → not absent, M374); host.namespaceHasProcess
│   ├── owned()                                                else unprovenNetworkError
│   └── releaseProven
│       ├── keepProof → writeNetworkRecord (takes over an earlier version's address)
│       ├── [full extent, no never_ran] stillFinished → judge  network_judgement.go; else errStillNeeded
│       ├── removeResources → deleteThroughPlugin, host.removeNamespace, removeSurvivingNATRules
│       │   (network_nat.go: readFirewalls → readNATTable, readNftRules; removeIptablesEntries; deleteNftRule,
│       │   network_nft.go), restoreReservations (network extent), confirmReleased
│       └── after success, only if found before the locks: clearOtherVariant :115 → otherVariantHolds (read
│               again, pause checked again), removeIptablesEntries (limit 1s) → noteOtherVariantFailure  M376
├── sweeper.startOver (errStillNeeded), sweeper.charge (time of a failed release)
└── sweeper.note(id, outcome)                                  network_sweep.go

Stop → stopInstance → holdOffStarts (isUnsettled → ErrStartNotSettled; instance lock shared, ≤ 10 s;
    cancelWhenUnsettled → watchUnsettled ends the wait when the start is given up)
    → mayHaveLeftover (hasNoTask: no answer is an error) → removeAndConfirm, or stopWithLeftover (sortByTask, tasked containers, cleanUpLeftover,
      task-less ones; with a mark and a stop period, mayHaveRun leaves out the tasked containers proveNeverStarted
      accepts, and removeProvenLeftovers kills them at once, M381 D8)
    → releaseNetworkOrLog                                      after the removal is confirmed
Status (no container) → statusWithoutContainer → forgottenOf; List → appendLeftovers (Status.Leftover)

agent handleInstanceStartError → waitsForPreviousContainer → waitForContainerNetwork   agent/instance_stop.go
    (pending; "the network is not released: " only without UnansweredAddress)
sweeper.admitAllocation keeps an unanswered address as the reason while the pause or a turn holds it back

agent.executeReconciliationCycle
└── sweepNetworkLeftovers                                      agent/network_leftovers.go
    ├── NetworkSweeper.SweepNetworkLeftovers(judgeInstance)    network_sweep.go
    │   │   judgeInstance → judgeReturn → judgeStatefulReturn → readFact
    │   ├── advanceSweepReadings → forgetFinished, readStaleNetworks, compareReadings   every minute
    │   │   └── readNetworkResources, readExistingHolders, judgeWithin, readOtherNetworks, natRuleHolders,
    │   │       unrecordedRules
    │   ├── due (max 5, by rank) → sweepExtent → releaseExtentOf; endCycle
    │   └── waitingLeftovers → waitingReleases; report
    └── publishNetworkLeftovers                                PUT / DELETE observed/node/{node}/network_leftovers
agent.New → NodeNamed.SetNodeName
api buildNodeDescribe → readNodeNetworkLeftovers → cca describe node (printNodeNetworkLeftovers)
```
Judge reads: `placement/node/{node}/{id}`, `derived/instance/{id}/incarnation`, `.../controller_stopped`, `observed/instance/{id}/ordinal`, `.../service`, `effective/service/{svc}/instances`, `desired/service/{svc}/image`.
Files: record `/var/lib/ccattler/network/{id}.json` (`address`, `hardware_address`), locks `/run/ccattler/container-network.lock` and `container-address.lock`, reservations `/var/lib/cni/networks/{network}/{IP}`, `/var/lib/cni/results/cca-net-{id}-eth0`, `/var/run/netns/cca-{id}`.

### Egress rule (M376, agent/container_egress.go, runtime/egress*.go)

```
ContainerdRuntime / ContainerRuntime.SetNetwork → NewEgressKeeper(cca-net, /proc/net/ip_tables_names, subnet),
    existingHolders = the runtime's readExistingHolders
Agent.Run → startEgressLoop → keepContainerEgress (every 1s)          agent/container_egress.go
├── EgressKeeper.Ensure                                               runtime/egress.go   (one limit of 5s)
│   ├── readChosenPlace → listEgressTable(iptables) → iptablesRuleIsRight
│   │                     └── without iptables: nftRuleIsRight → nftTableListed, listNft → nftListingIsRight
│   ├── restore (only when not right)
│   │   ├── describePlace (iptables --version)
│   │   ├── checkEvidence → containerRulesIn → readNftRules | listEgressTable(iptables-nft / -legacy,
│   │   │                   legacyTableExists first) → masqueradeHolders
│   │     └── existingOf (only with holders) → existingHolders: containerd readExistingHolders |
│   │         nerdctl readExistingHolders → listEveryNamespace      [removed containers do not count; unread: refuse]
│   │   ├── writeNftRule (nft -f -, nftTransaction) | writeIptablesRule (iptables-restore --noflush, natTransaction)
│   │   └── readChosenPlace                                            [again]
│   ├── clearOtherPlaces → removeFrom                                  [once per process and change, D5]
│   └── foreignEgressJumps                                             [reported, left alone]
├── noteEgressReason                                                   [log on change]
└── publishEgressProblem                                               PUT / DELETE observed/node/{node}/container_egress
StopAllWorkloads → removeContainerEgress → EgressKeeper.Remove → removeIptablesRule, removeFrom → removeNftRule
publishNetworkLeftovers, publishEgressProblem → ownedFact.load, ownedFact.converge      agent/node_fact.go
api buildNodeDescribe → readNodeContainerEgress → cca describe node (printNodeContainerEgress)
removeSurvivingNATRules, natRuleHolders → readFirewalls → parseRuleListing, readNftRules, masqueradeHolders

Reverse index (release, M376)
readNATTable            ← readFirewalls (iptables), readOtherVariant (the variant not in use)
ownIptablesEntries      ← readOwnNATEntries, readOtherVariant
removeIptablesEntries   ← removeSurvivingNATRules, clearOtherVariant
withReleaseProof        ← releaseUnderLock, clearReleasedUnderLock
otherVariantHolds       ← releaseExtentOf (before the locks), clearOtherVariant (under them)
clearOtherVariant       ← releaseProven, clearReleasedUnderLock
otherPause              ← otherVariantHolds, noteOtherVariantFailure
placeOfVersion          ← describePlace, readOtherVariant
legacyNATTableExists    ← EgressKeeper.legacyTableExists, readOtherVariant
```

### Store keys (VXLAN)

| Key Pattern | Op | Purpose |
|---|---|---|
| `network/node/{nodeID}/subnet` | Write/Read | Node's /24 container subnet |
| `observed/node/{nodeID}/address` | Read | Peer node advertise address |
| `observed/node/{nodeID}/container_egress` | Write/Delete | Why the egress rule is not right (M376) |

### Constants (VXLAN)

| Constant | Value | File | Purpose |
|---|---|---|---|
| `vxlanInterfaceName` | `"cca-vxlan0"` | `agent/vxlan.go:21` | Tunnel interface name |
| `vxlanVNI` | `42` | `agent/vxlan.go:24` | VXLAN Network Identifier |
| `vxlanDestinationPort` | `4789` | `agent/vxlan.go:27` | UDP encapsulation port |
| `vxlanBridgeMTU` | `1450` | `agent/vxlan.go:31` | MTU (1500 - 50 overhead) |
| `containerNetworkTimeout` | `10s` | `agent/vxlan_address.go` | Limit for creating the container network in a pass |
| `maxSubnetAllocationAttempts` | `10` | `agent/vxlan.go:35` | CAS retry limit |

---

## 8. DataPlaneProvider Interface (network/dataplane.go)

### Interface hierarchy
```
DataPlaneProvider                                              :20
├── ReconcileVIPDataPlane(ctx, []ServiceVIPConfig) error        :25
├── ReconcileRouteDataPlane(ctx, []RouteDataPlaneConfig) error  :30
└── Cleanup(ctx) error                                         :35

DataPlaneInitializer                                           :100
└── Initialize(ctx) error

DataPlaneNodeRegistrar                                         :106
└── RegisterNode(ctx, nodeIP, podCIDR) error

DataPlaneBridgeRetrier                                         :112
└── RetryBridgeAttachment(ctx, podCIDR) error

EndpointIdentityRegistrar                                      :118
└── RegisterEndpointIdentity(ctx, containerIP, hostIP, service, port) error

DataPlanePolicyReconciler                                      :125
└── ReconcilePolicies(ctx) error
```

### Implementations

| Type | File | Mode |
|---|---|---|
| `NftablesDataPlane` | `network/nftables_dataplane.go:72` | Production: verdict map O(1) |
| `IptablesDataPlane` | `network/iptables_dataplane.go:81` | Production: linear chain walk |
| `EbpfDataPlane` | `network/ebpf_dataplane.go` | Production: BPF maps + TC programs |
| `ShadowDataPlane` | `network/shadow_dataplane.go:26` | Validation: iptables active + nftables shadow |
| `SimulatorDataPlane` | `network/simulator_dataplane.go:15` | Testing: records calls, no-op |

---

## 9. NftablesDataPlane (network/nftables_dataplane.go)

### NftablesDataPlane.ReconcileVIPDataPlane :109
```
NftablesDataPlane.ReconcileVIPDataPlane(ctx, serviceConfigs)
├── ensureDummyInterface()                                     :575
│   ├── ip link add cca-vip0 type dummy
│   └── ip link set cca-vip0 up
├── buildDesiredRuleset()  [lastServiceConfigs, lastRouteConfigs; also ReconcileRouteDataPlane, which
│   applies only when the wanted table differs from appliedRuleset]                :133
│   ├── buildRouteChains(lastRouteConfigs)                          :218
│   │   ├── source-ip: writeSourceIPStickyChain(&builder, config, chain)  :560
│   │   │   └── one rule per instance, jhash ip saddr mod N seed 0xcca
│   │   ├── cookie: cookieProxy.requiredListenPort → writeCookieProxyChain  :570
│   │   │   └── no proxy: no chain and no dispatch entry; the route pass returns the gate's name
│   │   └── map["{vip}:{port}"] → a chain that was written
│   ├── buildTable(configs, desiredChains, desiredVIPs, routeChains)  :483
│   │   └── writeServiceChains (sorted)                             :501
│   │       ├── chain svc_{hash} { randomDNATRules → dnatRules }       :553, :539
│   │       │   └── numgen random mod {left} 0 dnat to {ip}:{port} per instance, the last unconditional
│   │       └── dispatch[{vip, proto, port}] → chain
│   └── replacementText (delete + recreate; chains: prerouting, output, postrouting, container_isolation
│       drop cca0 → etcd 2379-2380, svc_, rt_; map vip_dispatch with elements)        :386
├── applyDesiredRuleset(ruleset, table)                          :166
│   ├── checkDistinctAddresses: two services on one address, protocol, port → error, no nft   :145
│   ├── initialized: applyNftablesRuleset(table.updateText(active chains and entries))  :405
│   │   └── declare → flush chains → rules → delete/add elements → delete unwanted chains; table and map stay
│   ├── first pass or refused update: applyNftablesRuleset(ruleset), the whole table   :612
│   └── write temp file → nft -f {tempFile} (one transaction); a failure is returned, the addresses still follow
├── FOR EACH service: ensureVIPAddress(vip)                    :586
│   └── ip addr add {vip}/32 dev cca-vip0
└── removeStaleVIPAddresses(desired)                           :599
    └── ip addr del {staleVip}/32 dev cca-vip0
```

---

## 10. IptablesDataPlane (network/iptables_dataplane.go)

### IptablesDataPlane.ReconcileVIPDataPlane :132
```
IptablesDataPlane.ReconcileVIPDataPlane(ctx, serviceConfigs)
├── ensureGlobalChainAndJumpRules()                            :307  [checks on every pass]
│   ├── FOR EACH sharedIptablesRules() :339  [main chain, PREROUTING and OUTPUT jumps, masquerade,
│   │       LOG and DROP for cca0 → 2379,2380]
│   │   └── ensureIptablesRule(check, add) :369  [adds only on exit 1; other failures are returned]
│   │       (every iptables command of this plane is made by iptablesCommand: -w 5, iptables-legacy's lock, M376)
│   └── one log line when something was restored; initialized only without any failure
├── ensureDummyInterface()                                     :387
├── FOR EACH service:
│   ├── ensureVIPAddress(vip)                                  :400
│   └── reconcileServiceChain(config, chainName)               :453
│       ├── FOR EACH backend: dnatDestination :420; rule -p proto [randomShareMatch :410] -j DNAT
│       ├── replaceChain(CCA-S-{hash}, rules) :434  [one iptables-restore --noflush, all or nothing]
│       └── ensureJumpFromMainToService(vip, port, proto, chain)  :538
│           └── ensureIptablesRule: -C CCA_SERVICES, then -A ... -d {vip}/32 -p {proto} --dport {port} -j {chain}
├── removeLegacyChains(legacyServiceChains, "CCA_SVC_", unreplaced)  :483  [before M372's names]
├── removeStaleChains(activeServiceChains, desired)            :498  [failed chain stays active]
│   ├── removeJumpRuleFromMainChain(chain)                     :548  [exact jump target]
│   └── flushAndDeleteChain(chain)                             :603
└── removeStaleVIPAddresses(desired)                           :520
```

### IptablesDataPlane.ReconcileRouteDataPlane :174
```
IptablesDataPlane.ReconcileRouteDataPlane(ctx, routeConfigs)
├── IF NOT initialized: ensureGlobalChainAndJumpRules()        [the service part has just checked]
├── cookieProxy.ReconcileRoutes(routeConfigs)                  [see §12]
├── FOR EACH route:
│   ├── "source-ip": reconcileSourceIPStickyChain(config, chain)  :220
│   │   ├── list per instance: hash(gate + "\x00" + address:port)
│   │   ├── rules: --rcheck --seconds 1800 per list, then random --set per list
│   │   └── replaceChain(chain, rules), then the jump
│   └── "cookie": reconcileCookieStickyChain(config, chain)    :255
│       └── replaceChain(chain, DNAT --to-destination 127.0.0.1:{proxyPort}), then the jump
├── removeLegacyChains(legacyRouteChains, "CCA_RT_", unreplaced)     :483
└── removeStaleChains(activeRouteChains, desired)              :498
```

---

## 11. ShadowDataPlane (network/shadow_dataplane.go)

### ShadowDataPlane.ReconcileVIPDataPlane :50
```
ShadowDataPlane.ReconcileVIPDataPlane(ctx, serviceConfigs)
├── activeProvider.ReconcileVIPDataPlane(ctx, serviceConfigs)   [iptables — real traffic]
└── compareVIPRulesets(serviceConfigs)                          [nftables — shadow only, log divergences]
    └── compareShadowServices: "chain " + hashedFirewallName("svc_", service) + " {"
```

---

## 12. CookieStickyProxy (network/cookie_proxy.go)

Plain-HTTP cookie-sticky gates only (VIP:port dispatch override). Gate TLS is
NOT handled here since M170 — see §16 gate proxy.

### CookieStickyProxy.ReconcileRoutes :65
```
CookieStickyProxy.ReconcileRoutes(routeConfigs)
├── filter: only routes with StickyMethod="cookie" + CookieConfig
├── FOR EACH desired cookie route:
│   ├── IF already running: updateBackends(backends, cookieConf)  :168
│   └── IF new: startRouteProxy(routeName, routeConfig)        :119
│       ├── net.Listen("tcp", "127.0.0.1:0") → allocate port
│       ├── create cookieRouteProxy{routeName, serviceName, port, backends, cookieConf}
│       └── goroutine: server.Serve(listener)
│           └── cookieRouteProxy.ServeHTTP(w, r)               :182
│               ├── stickyCookieName(conf, serviceName)        :249  → conf.Name or "__CCA_STICKY_{service}"
│               ├── selectBackendFromCookie(r, backends, cookieName)  :221
│               │   ├── stickyCookieBackend(r, cookieName)     :258  → cookie value "ip:port"
│               │   └── fallback: round-robin (nextIndex % len)
│               └── httputil.ReverseProxy.ServeHTTP
│                   └── ModifyResponse: buildStickyCookie(cookieName, conf, value)  :268
└── stop proxies for routes no longer desired
```

Shared sticky helpers (`stickyCookieName`, `stickyCookieBackend`,
`buildStickyCookie`) are also used by the gate proxy (§16). Reading and
writing use the same name, fixing the pre-M170 mismatch
(`__CCA_STICKY_<route>` read vs `__CCA_STICKY` written).

---

## 13. NetworkProvider Interface (network/network.go)

### Interface
```
NetworkProvider                                                :26
├── AllocateIP(ctx, nodeID, instanceID) (string, error)
├── ReleaseIP(ctx, nodeID, instanceID) error
└── NodeSubnet(nodeID) string
```

### SimulatorNetworkProvider (network/simulator.go)

```
SimulatorNetworkProvider.AllocateIP(ctx, nodeID, instanceID)   :60
├── IF already allocated: return existing IP
├── ensureNodeSubnetAssigned(nodeID)                           :116
│   └── assign next third-octet, init fourthOctet=2
└── allocate {first}.{second}.{thirdOctet}.{fourthOctet}
    └── increment fourthOctet for node

SimulatorNetworkProvider.ReleaseIP(ctx, nodeID, instanceID)    :95
└── delete(instanceAllocations, instanceID)

SimulatorNetworkProvider.NodeSubnet(nodeID)                    :105
└── ensureNodeSubnetAssigned → format "{first}.{second}.{thirdOctet}.0/24"
```

---

## 14. Load Balancer (network/load_balancer.go)

### LeastConnectionsBalancer
```
LeastConnectionsBalancer.SelectBackend(candidates)             :68
├── ensure all candidates in heap (lazy init)
├── scan heap for candidate with fewest active connections
├── increment activeConnections
└── heap.Fix → re-heapify

LeastConnectionsBalancer.ReleaseBackend(address)               :110
└── decrement activeConnections → heap.Fix
```

---

## 15. CircuitBreaker (network/circuit_breaker.go)

### CircuitBreaker
```
CircuitBreaker.AllowRequest(backendAddress)                    :84
├── IF closed: allow
├── IF open: check if cooldown expired → half-open (allow one)
└── IF half-open: reject (one probe in flight)

CircuitBreaker.RecordSuccess(backendAddress)                   :117
└── reset to closed, clear failure count

CircuitBreaker.RecordFailure(backendAddress)                   :144
├── increment failure count
└── IF failures >= threshold: transition to open, set cooldown timer
```

---

## 16. ServiceProxy (network/proxy.go)

### SimulatorProxy.RouteRequest :58
```
SimulatorProxy.RouteRequest(ctx, serviceName)
├── resolver.ResolveEndpoints(ctx, serviceName)
├── getOrCreateCounter(serviceName)                            :93
│   └── lazy init atomic.Uint64 per service
├── round-robin: endpoints[counter % len]
└── record in routingDecisions[serviceName]
```

### UserSpaceProxy — agent gate proxy (network/userspace_proxy.go, network/gate_proxy.go)

Started by `startAgentHTTPProxy` (cmd/cca/command_agent.go) when the agent runs
with `--proxy`: plain HTTP on `--proxy-listen` (`Start` :148) and gate HTTPS on
`--proxy-tls-listen`, default port 443 (`StartTLS` gate_proxy.go:152). Both
listeners share `ServeHTTP`. Gate TLS terminates only here, never on a VIP
(Flow 13).

```
UserSpaceProxy.ServeHTTP(w, r)                                 :176
├── lookupGateHost(ctx, hostWithoutPort(r.Host))               :540
│   ├── cache hit, not expired → entry (or nil; misses are cached too)
│   └── expired → refreshGateHosts(ctx)                         :568
│       ├── store.Scan(desired/route/)                          (no key facts read since M176)
│       └── buildGateHostEntries(desired)                       gate_proxy.go:61
│           ├── groupRouteFactAttributes → route → attribute → value
│           ├── skip routes without host or service
│           ├── buildGateCookieConfig   → *RouteCookieConfig if sticky=cookie
│           └── tlsEnabled = tls/mode set (certificate is not part of the entry)
├── handleGateRequestPolicy(w, r, gateEntry)                   gate_proxy.go
│   ├── plain HTTP + gateCertificate(entry) != nil → 308 https://{gate host}{path}?{query}
│   └── HTTPS + Host's gate ≠ SNI's gate (or no gate) → 421
├── serviceName = gateEntry.serviceName, else extractServiceName(r.Host)  :620
│   └── ValidateResourceName fails → 400
├── resolver.ResolveEndpoints(ctx, serviceName)  → error → 502
├── no endpoints: warm-zero → handleColdActivation :251, else 502
└── forwardToBackend(w, r, serviceName, endpoints)             (HTTP and HTTPS, activation too)
    ├── staleBackends.reachableEndpoints   stale_backend_filter.go   (M356; 1s cache, one reader at a time)
    │   ├── StaleNodes(store, localNodeID, now)   node_staleness.go  store.Scan(lease/node/)
    │   ├── readMissingNodes, only with a stale node: all instances of the request not read yet, at once
    │   │   └── ObservedInstanceNodes          instance_nodes.go  store.ScanPrefixesAtOneRevision(exact
    │   │       observed/instance/{id}/node keys), MaxPrefixesPerSnapshotRead each, only the exact key counts
    │   ├── read timeout (2s) starts after the filter's lock is taken
    │   └── unknown node or read error → kept; none left → 503 "without a heartbeat", nothing written
    ├── recordLastRequestTime(ctx, serviceName)
    ├── circuitBreaker.AllowRequest → healthy candidates (none → 503)
    ├── selectGateBackend(r, gateEntry, candidates)            :589
    │   ├── sticky cookie gate + cookie backend healthy → SelectBackend([sticky])
    │   └── else LeastConnectionsBalancer.SelectBackend(candidates)
    └── httputil.ReverseProxy
        └── ModifyResponse: addGateStickyCookie (Secure forced over HTTPS)

TLS handshake (StartTLS listener):
tls.Config.GetCertificate = getGateCertificate(clientHello)    gate_proxy.go:139
├── lookupGateHost(ctx, clientHello.ServerName)
├── gateCertificate(entry)                                     gate_proxy.go:129
│   └── tlsEnabled ∧ source set → GateCertificateSource.GateCertificate(gate name)
│       (agent.GateKeyCache; set by SetGateCertificateSource :124 in startAgentHTTPProxy)
└── no gate / no delivered pair → errNoGateCertificate (handshake fails; no default cert)
```

### Gate-key delivery to agents (Flow 28, M176)
```
cca agent start (cmd/cca/command_agent.go)
├── go agent.PublishGateProxyCapabilityUntilDone(nodeID, proxyEnabled)   [retries 2s…30s until written]
│   → PUT observed/node/{id}/gate_proxy = enabled|disabled, observed/node/{id}/gate_key_delivery = v1
└── proxy enabled → startAgentGateKeySync
    ├── NewGateKeyCache(/run/ccattler/gate-keys).RequireMemoryFilesystem(); Load() before the proxy starts
    ├── NewHTTPGateKeyClient(resolveAgentAPIServerAddress, node mTLS)   [nil without cert/API address]
    └── go GateKeySyncer.Run(ctx)                              agent/gate_key_syncer.go
        ├── no fetcher → gate_keys = waiting(not_configured), return
        ├── go watchGateTLSFacts → Watch(desired/route/, derived/route/), key contains "/tls/" or EventOverflow → signal
        │   (forwardGateTLSEvents; trigger-only, M305 D5: a marker runs a full key sync, the watches stay open)
        └── loop: timer (0 at start; 5 min fallback; 2s…30s backoff on failure or pending gates; 1s debounce on change)
            └── syncOnce
                ├── HTTPGateKeyClient.FetchGateKeys → POST /api/node/gate-keys  [403 → refused, other → unreachable]
                ├── GateKeyCache.Apply(delivery)
                │   ├── installPair: X509KeyPair check, staging dir + rename ({gate}/certificate.pem 0444, private-key.pem 0400, dirs 0700)
                │   ├── pending gates keep their cached pair
                │   └── gates in neither list → removeGate
                └── publishStatus → PUT observed/node/{id}/gate_keys {state, reason, pending} (when changed, or every 30 min)

Server.handleNodeGateKeyDelivery  POST /api/node/gate-keys   api/node_gate_key_delivery.go
├── requireNodeMTLSCaller                                      [node principal, mtls, TLS; else 403]
└── GateKeyDeliveryService.DeliverGateKeys(ctx, nodeID)       security/gate_key_delivery.go
    ├── authorizeGateProxyNode → checkDeliveryNode (enrolled, administrative state missing or draining) + gate_proxy == enabled
    ├── scanGateAttributes(desired/route/), scanGateAttributes(derived/route/)
    ├── per gate with tls/mode and host: resolveGatePair
    │   ├── cert: manual → desired tls/cert, auto → derived tls/cert
    │   ├── key: GateKeySecretName(gate, tls/mode, tls/key_secret) → secrets/{key_secret} when
    │   │        types.GateUsesKeySecret (manual, not route/), else secrets/route/{gate}/tls/key
    │   └── X509KeyPair mismatch / missing → pending
    └── audit gate-key.deliver (gate names only; refusals rate-limited by refusalAuditLimiter)
```

### RouteTLSController (controllers/route_tls.go) — auto gate certificates
```
RouteTLSController.Reconcile(ctx, facts)                       :66
├── Watch: desired/route/, derived/route/, secrets/route/ (sealed keys: renewal put gets a revision guard)
├── parseAutoTLSRoutes(facts)                                  :136  → routes with tls/mode=auto and a host
├── parseExistingDerivedTLSFacts(facts)                        :171
├── FOR EACH auto route:
│   └── needsCertificateIssuance(not-after) (missing or within 30 days) ∨ sealed key missing with no plaintext key
│       ∨ gateCertificateNeedsReissue(route, stored cert)        :199  (M280 D3: unparsable, ClientAuth, or not IsIssuerOf the issuer)
│       └── issueSealedGateCertificate(ctx, route, host)       :166
│           ├── gateCertificateIssuer.IssueCertificate(Usage=UsageServer, OU="gate HTTPS", DNSNames=[host], TTL=90d)
│           ├── security.SealSecretValue(keyProviderSource.CurrentKeyProvider(), key PEM)  (envelope, base64)
│           └── one change group "route-tls-issue/{name}":
│               PUT derived/route/{name}/tls/{cert,not-after}, PUT secrets/route/{name}/tls/key
│               (no derived tls/key; a pre-M176 one is kept while the gate is auto, Flow 28 step 7)
├── cleanupStaleDerivedTLSFacts                                (gates no longer auto)
└── cleanupUnneededSealedGateKeys(facts, parseSystemKeyGateNames(facts))
    → DELETE secrets/route/{gate}/tls/key unless the gate exists with tls auto,
      or manual without tls/key_secret (same rule as GateKeySecretName)
Wired in cmd/cca/command_server.go (startControllersWithLeaderElection) with resolveGateCertificateIssuer
(cmd/cca/server_cluster_cas.go): the gate HTTPS CA from --gate-ca-cert/--gate-ca-key, else the cluster CA (clusters
before M280); see [PKI_GRAPH.md](PKI_GRAPH.md); key provider from loadSecretKeyProvider (cmd/cca/server_secret_keys.go:25), shared with the secret store.
```

### GateKeyMigrationController (controllers/gate_key_migration.go) — plaintext key cutover (Flow 28 step 7)
```
GateKeyMigrationController.Reconcile(ctx, facts)
├── Watch: desired/route/, derived/route/, secrets/route/, observed/node/, enrollment/node/, observed/gate-keys/migration
├── collectPlaintextGateKeys        → gate → desired|derived tls/key facts (desired PEM wins)
├── parseSystemKeyGateNames (route_tls.go), collectSealedGateKeyNames
├── collectNodesWithoutGateKeyDelivery → enrolled ∪ registered, not disabled, gate_key_delivery != v1
├── system-key gate, no sealed key → PUT secrets/route/{gate}/tls/key = SealSecretValue(current provider, plaintext)
├── no pending nodes ∧ (sealed in an earlier cycle ∨ gate needs no system key) → DELETE plaintext facts
└── migrationStatusChange → PUT observed/gate-keys/migration {state, plaintext_count, pending_nodes} only when changed
Wired in startControllersWithLeaderElection (cmd/cca/command_server.go) with the server's SecretStore as KeyProviderSource.
Write domains (controllers/topological_sort.go): route-tls {derived/route/, secrets/route/}; gate-key-migration {desired/route/, derived/route/, secrets/route/, observed/gate-keys/}.
```

### Store keys (gate proxy / gate TLS)
| Key | Writer | Reader |
|---|---|---|
| `desired/route/{name}/host`, `/service`, `/sticky`, `/cookie/*` | compiler | gate proxy |
| `desired/route/{name}/tls/mode` | compiler | RouteTLSController, gate proxy |
| `desired/route/{name}/tls/cert` (manual) | compiler | GateKeyDeliveryService, `StoreInlineGateKey` |
| `desired/route/{name}/tls/key_secret` (manual, `key secret "n"`) | compiler | GateKeyDeliveryService (`GateKeySecretName`) |
| `desired/route/{name}/tls/key` (pre-M176 plaintext) | none since M176; `cca apply` deletes it (`collectRemovedGateFacts`) | pre-M176 agents only |
| `secrets/route/{name}/tls/key` (manual inline, sealed) | `PUT /api/gate-key` → `StoreInlineGateKey` (cca apply: `lang.ReadClientReferencedFiles` → `POST /api/apply` → `sendInlineGateKeys` → `apiGateKeyWriter`) | GateKeyDeliveryService |
| `derived/route/{name}/tls/cert`, `/tls/not-after` (auto) | RouteTLSController | gate proxy, `cca get gates` |
| `derived/route/{name}/tls/key` (auto, pre-M176 plaintext) | none since M176; deleted by GateKeyMigrationController | pre-M176 agents only; sealed by GateKeyMigrationController |
| `secrets/route/{name}/tls/key` (auto, sealed envelope) | RouteTLSController | GateKeyDeliveryService |
| `observed/node/{id}/gate_proxy`, `/gate_key_delivery` | agent at start (`PublishGateProxyCapability`) | GateKeyDeliveryService; gate-key migration |
| `observed/node/{id}/gate_keys` | agent `GateKeySyncer` | operators |
| `observed/gate-keys/migration` | GateKeyMigrationController | operators |
| `derived/route/{name}/backends` | RouteController (staleness check limited to `/backends` keys, so it never deletes `tls/*`) | agent `parseRouteFactsForDataPlane` (cookie proxy) |

---

## 17. DataPlane Registry (network/dataplane_registry.go)

```
RegisterDataPlaneFactory(name, factory)                        :19
└── dataPlaneFactories[name] = factory  (called from init() in build-tagged files)

LookupDataPlaneFactory(name)                                   :28
└── return dataPlaneFactories[name]
```

---

## Packet Flow Matrix (eBPF dataplane)

All source→destination combinations and which hooks fire on the path.
Use this to verify that no hook breaks an unexpected traffic pattern.

| Source | Destination | Egress NIC | cgroup connect4 | tc SNAT | nftables MASQ | Notes |
|---|---|---|---|---|---|---|
| Container → external host | enp2s0 | N/A | SNAT (original) | MASQ (NEW) | Both fire on outgoing; nftables creates conntrack entry first |
| Container → overlay container | cca-vxlan0 | N/A | skipped | MASQ to `{subnet}.0` (plugin) | Never hits enp2s0 — goes through VXLAN tunnel |
| Container → local container | cca0 (bridge) | N/A | skipped | N/A | Bridged locally, never leaves the node |
| Container reply → remote host-ns | enp2s0 | N/A | **skipped (REPLY)** | skipped (REPLY) | Conntrack marks reply; tc SNAT checks direction |
| Host-ns → remote container (VIP) | cca-vxlan0 | rewrites VIP→backend | skipped | N/A | Agent init probes use this path |
| Host-ns → remote container (direct) | cca-vxlan0 | N/A | skipped | N/A | VXLAN route for overlay CIDR; source `{subnet}.0` |
| Host-ns → external host | enp2s0 | N/A | skipped | N/A | Physical source IP, not overlay — no SNAT |

Source address into the overlay (M375, VXLAN mode): whatever the node sends through `cca-vxlan0`, for itself, masqueraded
for service addresses (our rule) or for its containers (bridge plugin, `ipMasq`), has the interface's address
`{subnet}.0`. The remote container sees that address as the client; the answer returns through the tunnel.

Key invariant: tc SNAT must NEVER rewrite reply-direction packets. The remote
TCP stack expects the source IP from the original SYN-ACK to match the address
it connected to. The `bpf_skb_ct_lookup` direction check enforces this.

---

## Reverse Index

| Function | Called By |
|---|---|
| `NetworkController.Reconcile` | `controllers.Runner` via watch loop |
| `EndpointController.Reconcile` | `controllers.Runner` via watch loop |
| `NetworkPolicyController.Reconcile` | `controllers.Runner` via watch loop |
| `DNSServer.Start` | `cmd/server.go` (control plane startup) |
| `DNSForwarder.Start` | `Agent.Run` (goroutine) |
| `StoreBackedResolver.ResolveVIP` | `DNSServer.handleDNSQuery` |
| `isDNSQueryMessage` | `DNSServer.Start`, `DNSForwarder.serveDNSPacket` |
| `parseDNSQuestion` | `DNSServer.handleDNSQuery`, `DNSForwarder.serveDNSPacket`, `answersDNSQuery` |
| `newDNSCacheKey` | `DNSForwarder.serveDNSPacket` |
| `relayDNSResponse` | `serveDNSPacket`, `forwardUncachedQuery`, `answerWaitingClients` |
| `isCacheableDNSResponse` | `DNSForwarder.askUpstream` |
| `sendDNSReply` | `relayDNSResponse`, `DNSServer.handleDNSQuery`, `sendEmptyResponse`, `sendNXDomainResponse` |
| `dnsLimiter.acquire`, `release` | `DNSServer.Start`, `DNSForwarder.forwardUncachedQuery`, `answerWaitingClients` |
| `dnsPendingQueries.join`, `take` | `forwardUncachedQuery`, `answerWaitingClients` |
| `dnsPendingQueries.deadline`, `markSent`, `expire` | `askUpstream`, `runSharedQuery` |
| `runSharedQuery` | `forwardUncachedQuery` |
| `exchangeWithResend` | `DNSForwarder.forwardToUpstream` |
| `readMatchingDNSResponse` | `exchangeWithResend` |
| `waitForDNSPacket`, `readDNSPacket` | `readMatchingDNSResponse` |
| `answersDNSQuery` | `readDNSPacket` |
| `StoreBackedResolver.ResolveEndpoints` | `SimulatorProxy.RouteRequest`, `UserSpaceProxy` |
| `VXLANReconciler.Reconcile` | `Agent.executeNetworkPass` (`dataPlaneLoop`) |
| `EgressKeeper.Ensure` | `Agent.keepContainerEgress` (`startEgressLoop`) |
| `EgressKeeper.Remove` | `Agent.removeContainerEgress` (`StopAllWorkloads`) |
| `VXLANReconciler.EnsureSubnetPublished` | `Agent.Run` (startup), `AwaitSubnet` (`executeAgentCommand`) |
| `NftablesDataPlane.ReconcileVIPDataPlane` | `Agent.dataPlaneLoop` via `DataPlaneProvider` |
| `IptablesDataPlane.ReconcileVIPDataPlane` | `Agent.dataPlaneLoop` via `DataPlaneProvider` |
| `ShadowDataPlane.ReconcileVIPDataPlane` | `Agent.dataPlaneLoop` via `DataPlaneProvider` |
| `CookieStickyProxy.ReconcileRoutes` | `IptablesDataPlane.ReconcileRouteDataPlane`, `NftablesDataPlane.ReconcileRouteDataPlane` |
| `SimulatorNetworkProvider.AllocateIP` | `Agent.reconcileDesiredInstance` → `networkProvider.AllocateIP` |
| `LeastConnectionsBalancer.SelectBackend` | `UserSpaceProxy` request handler |
| `CircuitBreaker.AllowRequest` | `UserSpaceProxy` request handler |
| `collectServicesWithEndpointsFromFacts` | `NetworkController.Reconcile` |
| `buildDesiredEndpoints` | `EndpointController.Reconcile` |
| `compileIdentityRulesToIPRulesPerNode` | `NetworkPolicyController.Reconcile` |
| `deriveVXLANMACAddress` | `ensureVXLANInterfaceExists`, `programPeerRoutes` |
| `buildStickyCookie` | `cookieRouteProxy.ServeHTTP`, `addGateStickyCookie` |
| `stickyCookieName` | `cookieRouteProxy.ServeHTTP`, `selectGateBackend`, `addGateStickyCookie` |
| `lookupGateHost` | `UserSpaceProxy.ServeHTTP`, `forwardToBackend`, `getGateCertificate`, `handleGateRequestPolicy` |
| `buildGateHostEntries` | `refreshGateHosts` |
| `UserSpaceProxy.StartTLS` | `startAgentHTTPProxy` (cmd/cca/command_agent.go) |
| `RouteTLSController.Reconcile` | `controllers.Runner` via watch loop |
| `ParseSystemResolvers` | `Agent.Run` (DNS forwarder setup) |

---

## Store Key Summary (all network-related)

| Prefix | Writer | Reader | Purpose |
|---|---|---|---|
| `network/vip/service/{name}` | NetworkController | DataPlaneReconciler, DNSServer, StoreBackedResolver | Service VIP address |
| `network/vip/service/{name}/port` | NetworkController | DataPlaneReconciler | VIP exposed port |
| `network/dns/{name}` | none (NetworkController deletes pre-M230 ones, D10) | — | Removed: DNS resolves `network/vip/service/{name}` |
| `network/dns/hostname/{hostname}` | HostnameDNSController (`types.ContainerHostname`: `{service}-{id prefix}`) | DNSServer (after the VIP miss) | Container hostname → IP |
| `network/dns/instance/{id}` | StatefulDNSController | none: no DNS path reads it (M295) | Per-instance DNS |
| `network/node/{nodeID}/subnet` | VXLANReconciler | VXLANReconciler (peers) | Node /24 subnet |
| `endpoint/service/{svc}/{id}/{port}` | EndpointController | NetworkController, DataPlaneReconciler, NetworkPolicyController, StoreBackedResolver | Backend endpoint |
| `policy/network/{name}` | Compiler | NetworkPolicyController | Identity policy rules |
| `derived/network/rule/{nodeID}/{index}` | NetworkPolicyController | DataPlanePolicyReconciler (eBPF) | Compiled IP firewall rules |
| `observed/instance/{id}/ip` | Agent | EndpointController, StatefulDNSController | Container IP |
| `observed/instance/{id}/host_port/{port}` | Agent | EndpointController, DataPlaneReconciler | Host port mapping |
| `observed/node/{nodeID}/address` | Agent | EndpointController, VXLANReconciler | Node LAN address |
