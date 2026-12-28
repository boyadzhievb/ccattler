# CCattler Extensibility Call Graph Reference

Machine-readable function call index for all pluggable extension points:
Runtime, CloudProvider, DataPlaneProvider, StateStore, Controller interfaces,
registration patterns, and the controller SDK. Load this file instead of
reading source.

## Runtime Interface (runtime/runtime.go)

### Interface methods (runtime/runtime.go:61–103)

| Method | Signature | Line |
|---|---|---|
| `Start` | `(ctx, spec Spec) error` | `:64` |
| `Stop` | `(ctx, id string) error` | `:68` |
| `Status` | `(ctx, id string) (Status, error)` | `:72` |
| `List` | `(ctx) ([]Status, error)` | `:75` |
| `Exec` | `(ctx, id string, execSpec ExecSpec) error` | `:103` |
| `ExecInit` | `(ctx, image string, execSpec ExecSpec) error` | `:98` |
| `Stats` | `(ctx, id string) (ResourceStats, error)` | `:103` |
| `Logs` | `(ctx, id string, options LogsOptions) (io.ReadCloser, error)` | `:107` |
| `Resize` | `(ctx, id string, cpuMillicores int64, memoryBytes int64) error` | `:113` |

| `ContainerMounts` | `(ctx) ([]ContainerMounts, error)` | `:86` |

### Stop, status and mount reports (M358)

`Stop` succeeds only when the runtime confirms the workload gone; `Status` returns `ErrNotFound` only on the runtime's own answer. `Backends()`
(runtime/backends.go) lists what `cca agent --runtime` accepts; `TestRuntimeStopAndMountContract` runs against each and the simulator.
`ContainerMounts` has no production caller until M358 task 3.1.

```
containerd (runtime/containerd_stop.go)
Stop :93 / StopWithGracePeriod :99 → stopInstance :106
├── findInstanceContainers                    one label-filtered list, kept: establishedInstance; a failed list or labels is an error
├── removeContainer :133                      container.Task (only "not found" = no task)
│   ├── endTask → Wait → [grace > 0: imageStopSignal → signalAndAwaitExit] → signalAndAwaitExit(SIGKILL, 10 s)
│   ├── task.Delete
│   └── container.Delete(WithSnapshotCleanup)
├── findInstanceContainers                    looks again; still there = failed stop
└── releaseNetworkOrLog (NETWORK_GRAPH) + removeContainerResources   only after confirmation; a failed release is no failed stop
Status (containerd.go:143) → findInstanceContainers → readContainerTask → statusOf
List (containerd.go:177) → containerStore.Containers → readContainerTask (a failed query stays listed, with Error)
Start (containerd_start.go) → removeExitedContainer → Status → Stop; either fails → previousContainerStartError (not looked up / not removed); a paused one is kept (StartMustWait, M374)
    → releaseNetwork; fails → StartError{PreviousNetworkNotReleased}: the instance waits (NETWORK_GRAPH)
ContainerMounts (containerd_mounts.go) → NamespaceService().List → per namespace: Containers → readContainerdMounts (Spec bind sources, network namespace path, label, task state); unreadable = Unreadable entry

nerdctl (runtime/container_stop.go, container_recovery.go, container_inspect.go, container_owner.go)
Stop / StopWithGracePeriod → containerID (tracked, else recoverOwnContainers) → removeContainerConfirmed (by ID) → forgetLocked
Status → containerID → containerStatus → inspectContainer (on failure ps -a: only an unlisted ID is ErrNotFound)
List → recoverOwnContainers → containerStatus per tracked (bounded parallel; unanswered = StateUnknown)
Start → ensureNoStoppedContainer → runContainer (--cidfile) → discardFailedRun on failure
ContainerMounts → listEveryNamespace (ps; namespace ls -q; --namespace NS ps) → inspectAll (one inspect --mode native per namespace, then the unanswered alone) → mountsOfInspection (failed = Unreadable)

process: Stop / StopWithGracePeriod → stopProcess → signalAndAwaitExit(SIGTERM, grace) → (SIGKILL, 10 s); forgets on success
ContainerMounts (process, simulator): from the tracked specs
```

### Optional interfaces

| Interface | Methods | File:Line | Implementors |
|---|---|---|---|
| `GracefulStopper` | `StopWithGracePeriod(ctx, id, duration) error` | `:120` | Containerd, Container, Process, Simulator |
| `HostPortProvider` | `HostPortsForInstance(id) map[int]int` | `:127` | Containerd, Container |
| `ImageLister` | `ListImages(ctx) ([]ImageInfo, error)` | `:169` | Containerd, Container |
| `ImagePuller` | `PullImage(ctx, ref, creds) error` / `IsImageCached(ctx, ref) bool` | `:184` | Containerd, Container |
| `ExecCapturer` | `ExecCapture(ctx, id, ExecSpec, ExecCapturePolicy) (ExecCaptureResult, error)` | `:177` | Containerd, Container, Simulator |

Capture policies (runtime/exec_capture.go, M311): every `ExecCapture` call names `StopAtLimitPolicy(n)` (debug exec: keep the first n bytes, stop the
exec, `Truncated` and `Cleanup`) or `KeepTailPolicy(n)` (probes: keep the last n, drain the rest, never stop for output); a zero policy is
refused (`ErrExecCapturePolicyMissing`). One writer, `execOutputCapture` (`newExecOutputCapture`, `Write`, `setCleanup`, `result`, `stoppedByLimit`),
serves `ContainerdRuntime.ExecCapture` (:896), `ContainerRuntime.ExecCapture` (runtime/container.go:377) and `SimulatorRuntime.ExecCapture`. Stop (M311 D6):
- `Write` at the limit calls the stop function, which only starts the stop sequence (`execStopSequence.start`, runtime/exec_cleanup.go) so the copy keeps draining.
- containerd: `execInContainer` (:921; `execProcessSpec` :907 adds `CCA_EXEC_ID`) → `containerdExecTerminator.requestStop` on the limit and on a
  cancelled context (`context.AfterFunc`) → `run` (runtime/containerd_exec_termination.go): `startProcessSweep` (identity, `newExecProcessSweep`,
  `execProcessSweep.start`, runtime/exec_sweep.go) → `completeStop`: `awaitTerminated(deadline)`, `abandon` when the sweep did not finish (SIGKILL to what it
  stopped), containerd Kill (`execRuntimeKillTimeout`), `finishCleanup` → `awaitExecCleanup` (EOF and `processesRemain`, an atomic the sweep's poll sets;
  at most `execCleanupDeadline`) → `execOutputWatcher.release` when EOF did not come → `classifyExecCleanup` → `setCleanup`. The sweep goroutine runs
  `runExecProcessSweep` (runtime/exec_termination.go: `readExecProcessSnapshot` → `listDescriptorKeys` (stats only `pipe:[…]` links, `descriptorReadLink` /
  `descriptorStat`, FIFO type; an unreadable one sets `uncertain` → cleanup incomplete) → `selectExecTerminationSet`, SIGSTOP passes through
  `execSweepControl.signal`, `killStopped`), signals through `pidfdExecSignaller` (runtime/exec_termination_linux.go; the pidfd verified for a SIGSTOP is
  kept for the SIGKILL), then polls `execProcessesRemain`. `awaitExecExit` (:987) → `awaitOutputEnd` replaces the 2 s copy grace and, while a sequence
  runs, neither releases nor records; the exec is deleted afterwards under `execDeleteTimeout`.
- nerdctl: `ExecCapture` adds `-e CCA_EXEC_ID=<marker>` → `containerExecTerminator.requestStop` on the limit only → `run` (runtime/container_exec_termination.go):
  `readInitProcessID` (`nerdctl inspect`), `startProcessSweep` (the same sweep, abandoned at the deadline) and `awaitExecCleanup` while the client drains, `stopClient` (kills the client's process group)
  only when the client did not end by the deadline; under `lima` (`limaContainerCommand`) or off Linux `stopClient` at once, cleanup `unsupported`.
  A cancelled context stops only the client, as before.

### Implementations

| Runtime | File | Flag | Backend |
|---|---|---|---|
| `ContainerdRuntime` | `runtime/containerd.go:76` | `--runtime containerd` (default) | containerd gRPC |
| `ContainerRuntime` | `runtime/container.go:43` | `--runtime container` | nerdctl/lima CLI |
| `ProcessRuntime` | `runtime/process.go:28` | `--runtime process` | OS exec |
| `SimulatorRuntime` | (in-memory, tests) | `cca run` / `cca run-container` | Simulated |

### Runtime selection → createAgentRuntimeAdapter
```
createAgentRuntimeAdapter(runtimeBackend, advertiseAddr, clusterCIDR)
                                               (cmd/cca/command_agent.go:363)
├── "containerd":
│   ├── NewContainerdRuntime("")                (runtime/containerd.go:76)
│   ├── .SetNetwork("cca-net")
│   └── .SetDNS(advertiseAddress)
├── "container":
│   ├── NewContainerRuntime()                   (runtime/container.go:43)
│   ├── .SetNetwork("cca-net")
│   └── .SetDNS(advertiseAddress)
└── "process":
    └── NewProcessRuntime()                     (runtime/process.go:28)
```

### Agent → Runtime call paths
```
Agent.executeReconciliationCycle
├── runtime.List() → runningByID map
│
├── FOR EACH desired instance (not running):
│   └── reconcileDesiredInstance
│       ├── ensureImageAvailable
│       │   ├── ImagePuller.IsImageCached(ctx, ref)     [if implements]
│       │   └── ImagePuller.PullImage(ctx, ref, creds)  [5min timeout]
│       ├── runtime.ExecInit(image, initSpec)            [init steps]
│       └── startInstanceAndPublishState
│           ├── runtime.Start(spec)                      [main start]
│           └── runtime.Status(ctx, id) → get IP
│
├── FOR EACH running instance:
│   ├── detectConfigChange → runtime.Stop + restart
│   ├── reconcileResourceChanges
│   │   └── runtime.Resize(ctx, id, cpu, mem)
│   │       └── IF ErrResizeUnsupported → stop+restart
│   └── observeInstanceState
│       └── runtime.Status(ctx, id)
│
├── cleanupUndesiredInstance
│   └── runtime.Stop(ctx, id)
│   └── GracefulStopper.StopWithGracePeriod      [if configured]
│
└── telemetry (1s tick):
    └── CollectAndReportTelemetry
        ├── runtime.List(ctx)
        └── runtime.Stats(ctx, id) → ResourceStats
```

### Key types (runtime/runtime.go)

| Type | Line | Purpose |
|---|---|---|
| `Spec` | `:33` | ID, ServiceName, Image, Command, Env, ConfigFiles, Ports, CPUm, MemoryB, IP, LogMaxSize |
| `Status` | `:49` | ID, Running, PID, ExitCode, Error, IP |
| `ResourceStats` | `:129` | CPUMillicores, MemoryBytes, MemoryLimitBytes, OOMKillCount |
| `ExecSpec` | `:182` | Command, Env, ConfigFiles |
| `LogsOptions` | `:120` | Follow, TailLines, Since, Timestamps |
| `ImageInfo` | `:137` | Repository, Tag, ImageID, SizeBytes |

### Sentinel errors

| Error | Meaning |
|---|---|
| `ErrNotFound` | Workload never started by this runtime |
| `ErrResizeUnsupported` | Runtime cannot resize in place → stop+restart |

---

## Cloud Provider Interface (cloud/cloud.go)

### Interface methods (cloud/cloud.go:15–56)

| Method | Signature | Line |
|---|---|---|
| `ProviderName` | `() string` | `:17` |
| `ListInstances` | `(ctx) ([]CloudInstance, error)` | `:22` |
| `CreateInstance` | `(ctx, InstanceConfig) (string, error)` | `:26` |
| `TerminateInstance` | `(ctx, providerInstanceID string) error` | `:30` |
| `EnsureLoadBalancer` | `(ctx, LoadBalancerConfig) (string, error)` | `:37` |
| `DeleteLoadBalancer` | `(ctx, serviceName string) error` | `:40` |
| `ListLoadBalancers` | `(ctx) ([]LoadBalancerStatus, error)` | `:43` |
| `EnsureRoute` | `(ctx, RouteConfig) error` | `:49` |
| `DeleteRoute` | `(ctx, destinationCIDR string) error` | `:52` |
| `ListRoutes` | `(ctx) ([]RouteEntry, error)` | `:55` |

### Registry pattern (cloud/registry.go)
```
CloudProviderFactory = func(ctx, projectID, region string) (CloudProvider, error)
                                                    (cloud/registry.go:12)

cloudProviderFactories = map[string]CloudProviderFactory{}  (:16)

RegisterCloudProviderFactory(name, factory)         (:20)  [called from init()]
└── panic on duplicate name

LookupCloudProviderFactory(name) → factory          (:29)  [called at startup]
```

### Implementations

| Provider | File | Build Tag | Status |
|---|---|---|---|
| `AWSCloudProvider` | `cloud/aws.go:50` | `cloudprovider` | Production |
| `GCPCloudProvider` | `cloud/gcp.go:45` | `cloudprovider` | Production |
| `AzureCloudProvider` | `cloud/azure.go:15` | (none) | Stub |
| `SimulatorCloudProvider` | `cloud/simulator.go:16` | (none) | Test |

### AWS implementation (cloud/aws.go)
```
AWSCloudProvider
├── ec2Client        → EC2 API
│   ├── RunInstances       [CreateInstance]
│   ├── TerminateInstances [TerminateInstance]
│   └── DescribeInstances  [ListInstances]
├── elbv2Client      → ELBv2 API
│   ├── CreateLoadBalancer + CreateTargetGroup + CreateListener  [EnsureLoadBalancer]
│   ├── DeleteLoadBalancer + DeleteTargetGroup                   [DeleteLoadBalancer]
│   └── DescribeLoadBalancers                                    [ListLoadBalancers]
└── vpcRouteTableID  → VPC route table
    ├── CreateRoute / ReplaceRoute  [EnsureRoute]
    ├── DeleteRoute                  [DeleteRoute]
    └── DescribeRouteTables          [ListRoutes]

Tag scheme:
    ccattler:managed = "true"
    ccattler:service = <serviceName>
    ccattler:node-id = <nodeID>
Resource name: "cca-<sanitized>" (max 32 chars)
Credentials: default AWS credential chain
```

### GCP implementation (cloud/gcp.go)
```
GCPCloudProvider
├── instancesClient       → GCE instances
│   ├── Insert                [CreateInstance]
│   ├── Delete                [TerminateInstance]
│   └── AggregatedList        [ListInstances]
├── forwardingRulesClient → forwarding rules (LB entry)
├── targetPoolsClient     → target pools (LB backends)
│   ├── Insert/Get/RemoveInstance  [EnsureLoadBalancer, DeleteLoadBalancer]
│   └── List                       [ListLoadBalancers]
└── routesClient          → VPC routes
    ├── Insert  [EnsureRoute]
    ├── Delete  [DeleteRoute]
    └── List    [ListRoutes]

Label scheme:
    ccattler-managed = "true"
    ccattler-service = <serviceName>
    ccattler-node-id = <nodeID>
Resource name: "cca-<sanitized>" (max 63 chars)
Credentials: Application Default Credentials
```

### Cloud controllers → CloudProvider call paths
```
cmd/cca/command_server.go (:384):
IF parsedConfig.cloudProviderName != "":
  ├── LookupCloudProviderFactory(name)
  ├── factory(ctx, projectID, region) → cloudProviderInstance
  └── controllerList = append(controllerList,
      ├── NewNodeLifecycleController(cloudProvider)
      ├── NewCloudLoadBalancerController(cloudProvider, factStore)
      └── NewCloudRouteController(cloudProvider, factStore)
      )
```

### NodeLifecycleController.Reconcile
```
NodeLifecycleController.Reconcile(ctx, facts)
                                (controllers/cloud_node_lifecycle.go)
├── cloudProvider.ListInstances(ctx)
├── build nodeID→providerID map from facts
├── FOR EACH cloud instance:
│   └── IF terminated AND node is alive: (the administrative state is not written, M370 D10)
│       └── PUT observed/node/{id}/state = "unreachable"
└── changes[]
```

### CloudLoadBalancerController.Reconcile
```
CloudLoadBalancerController.Reconcile(ctx, facts)
                                (controllers/cloud_loadbalancer.go)
├── scan desired/route/ for services needing external LBs
├── cloudProvider.ListLoadBalancers(ctx)
├── FOR EACH desired LB:
│   ├── resolve backends from endpoints
│   └── cloudProvider.EnsureLoadBalancer(ctx, config) → externalAddr
│       └── PUT derived/loadbalancer/{svc}/address = externalAddr
├── FOR EACH stale LB:
│   └── cloudProvider.DeleteLoadBalancer(ctx, serviceName)
└── changes[]
```

### CloudRouteController.Reconcile
```
CloudRouteController.Reconcile(ctx, facts)
                                (controllers/cloud_routes.go)
├── scan observed/node/ for node CIDRs
├── cloudProvider.ListRoutes(ctx)
├── FOR EACH node CIDR:
│   └── IF no matching route:
│       └── cloudProvider.EnsureRoute(ctx, RouteConfig{CIDR, nodeID, instanceID})
├── FOR EACH stale route:
│   └── cloudProvider.DeleteRoute(ctx, destinationCIDR)
└── changes[]
```

### Key types (cloud/cloud.go)

| Type | Line | Purpose |
|---|---|---|
| `CloudInstance` | `:59` | ProviderInstanceID, NodeID, State, Region, InstanceType |
| `InstanceState` | `:73` | running, pending, terminated, stopped |
| `InstanceConfig` | `:98` | InstanceType, Region, Zone, ImageID, Labels |
| `LoadBalancerConfig` | `:101` | ServiceName, Port, TargetPort, Protocol, Backends |
| `LoadBalancerBackend` | `:114` | NodeID, Address, Port |
| `LoadBalancerStatus` | `:124` | ServiceName, ExternalAddress, State |
| `LoadBalancerState` | `:135` | active, provisioning, deleting |
| `RouteConfig` | `:169` | DestinationCIDR, TargetNodeID, TargetInstanceID |
| `RouteEntry` | `:157` | DestinationCIDR, TargetNodeID, TargetInstanceID |

---

## Data Plane Provider Interface (network/dataplane.go)

### Interface methods (network/dataplane.go:20–36)

| Method | Signature | Line |
|---|---|---|
| `ReconcileVIPDataPlane` | `(ctx, serviceConfigs []ServiceVIPConfig) error` | `:25` |
| `ReconcileRouteDataPlane` | `(ctx, routeConfigs []RouteDataPlaneConfig) error` | `:30` |
| `Cleanup` | `(ctx) error` | `:35` |

### Optional interfaces (network/dataplane.go:100–127)

| Interface | Methods | Line | Purpose |
|---|---|---|---|
| `DataPlaneInitializer` | `Initialize(ctx) error` | `:100` | One-time init before first reconcile |
| `DataPlaneNodeRegistrar` | `RegisterNode(ctx, nodeIP, podCIDR) error` | `:106` | Register node metadata on startup |
| `DataPlaneBridgeRetrier` | `RetryBridgeAttachment(ctx, podCIDR) error` | `:112` | Defer bridge attach until CNI creates it |
| `EndpointIdentityRegistrar` | `RegisterEndpointIdentity(ctx, containerIP, hostIP, svcName, port) error` | `:118` | IP→identity for policy enforcement |
| `DataPlanePolicyReconciler` | `ReconcilePolicies(ctx) error` | `:125` | Translate network policy rules |

### Registry pattern (network/dataplane_registry.go)
```
DataPlaneFactory = func(factStore StateStore, clusterName, nodeID string) DataPlaneProvider
                                                    (network/dataplane_registry.go:11)

dataPlaneFactories = map[string]DataPlaneFactory{}   (:15)

RegisterDataPlaneFactory(name, factory)              (:19)  [called from init()]
└── panic on duplicate name

LookupDataPlaneFactory(name) → factory               (:28)  [called at agent startup]
```

### Implementations

| Data Plane | File | Build Tag | Mechanism |
|---|---|---|---|
| `NftablesDataPlane` | `network/nftables_dataplane.go:72` | (none) | `nft -f` atomic ruleset |
| `IptablesDataPlane` | `network/iptables_dataplane.go:81` | (none) | iptables nat chains |
| `EbpfDataPlane` | `network/ebpf_dataplane.go:83` | `ebpf` | XDP/TC BPF programs |
| `ShadowDataPlane` | `network/shadow_dataplane.go` | (none) | Dual-write canary compare |
| `SimulatorDataPlane` | `network/simulator_dataplane.go` | (none) | In-memory recording |

### Agent → DataPlaneProvider call paths
```
Agent.Run(ctx)                                       (agent/agent.go:291)
├── initializeDataPlaneIfSupported(ctx)              (:397)
│   ├── DataPlaneInitializer.Initialize(ctx)         [if supported]
│   │   └── eBPF: loadEbpfPrograms, extractTCPrograms,
│   │            ensurePinDirectory, extractAndPinMaps,
│   │            attachCgroupPrograms, scanExistingServiceIDs
│   └── DataPlaneNodeRegistrar.RegisterNode(ctx, nodeIP, podCIDR) [if supported]
│       └── eBPF: program node map, attach TC to bridge
│
└── startNetworkLoop(ctx) → go dataPlaneLoop(ctx)    [before the first cycle, M372; first pass at once, then 1s]
    └── executeNetworkPass → DataPlaneReconciler.Reconcile(ctx) error
        ├── buildServiceVIPConfigs                   [from store facts]
        │   └── → []ServiceVIPConfig
        ├── DataPlaneProvider.ReconcileVIPDataPlane(serviceConfigs)
        ├── buildRouteDataPlaneConfigs               [from store facts]
        │   └── → []RouteDataPlaneConfig
        └── DataPlaneProvider.ReconcileRouteDataPlane(routeConfigs)
        (the returned error decides whether init steps may run, M372)
```

### Key types (network/dataplane.go)

| Type | Line | Purpose |
|---|---|---|
| `ServiceVIPConfig` | `:41` | ServiceName, VirtualIP, Port, Protocol, Backends |
| `DataPlaneBackend` | `:67` | Address, Port |
| `RouteDataPlaneConfig` | `:80` | RouteName, ServiceName, VirtualIP, Port, Backends, StickyMethod, CookieConfig |
| `RouteCookieConfig` | `:130` | Name, Secure, HTTPOnly, SameSite |

### nftables constants (network/nftables_dataplane.go)

| Constant | Value | Line |
|---|---|---|
| `nftablesTableName` | `"cca"` | `:23` |
| `nftablesVIPDispatchMap` | `"vip_dispatch"` | `:27` |
| `nftablesServiceChainPrefix` | `"svc_"` | `:30` |
| `nftablesRouteChainPrefix` | `"rt_"` | `:33` |
| `ContainerBridgeInterface` | `"cca0"` | `:38` |
| `nftablesStickyHashSeed` | `0xcca` | `:48` |
| `etcdClientPort` | `2379` | `:41` |

### iptables constants (network/iptables_dataplane.go)

| Constant | Value | Line |
|---|---|---|
| `iptablesMainChain` | `"CCA_SERVICES"` | `:24` |
| `iptablesServiceChainPrefix` | `"CCA-S-"` | `:27` |
| `iptablesRouteChainPrefix` | `"CCA-R-"` | `:68` |
| `recentListPrefix` | `"cca_rt_"` | `:34` |
| `legacyServiceChainPrefix` | `"CCA_SVC_"` | `:39` |
| `legacyRouteChainPrefix` | `"CCA_RT_"` | `:40` |
| `vipDummyInterface` | `"cca-vip0"` | `:45` |
| `maxJumpRuleRemovalAttempts` | `20` | `:44` |

---

## State Store Interface (store/store.go)

### Interface methods (store/store.go:126–189)

| Method | Signature | Line |
|---|---|---|
| `Get` | `(ctx, key string) (*Fact, error)` | `:129` |
| `Put` | `(ctx, key string, value []byte) (int64, error)` | `:132` |
| `Delete` | `(ctx, key string) error` | `:135` |
| `Scan` | `(ctx, prefix string) ([]Fact, error)` | `:138` |
| `ScanWithRevision` | `(ctx, prefix string) (*ScanResult, error)` | `:143` |
| `ScanPrefixesAtOneRevision` | `(ctx, prefixes []string) (*ScanResult, error)`: all prefixes at one revision, at most `MaxPrefixesPerSnapshotRead` (`:195`), M265 | `:149` |
| `Watch` | `(ctx, key string, opts WatchOption) (<-chan Event, error)` | `:164` |
| `GrantLease` | `(ctx, ttlSeconds int64) (int64, error)` | `:169` |
| `PutWithLease` | `(ctx, key string, value []byte, leaseID int64) (int64, error)` | `:172` |
| `RenewLease` | `(ctx, leaseID int64) (int64, error)` | `:175` |
| `RevokeLease` | `(ctx, leaseID int64) error` | `:177` |
| `Transaction` | `(ctx, []Compare, []Op, []Op) (bool, error)` | `:182` |
| `Revision` | `(ctx) (int64, error)` | `:185` |
| `Close` | `() error` | `:188` |

### Implementations

| Store | File | Use Case | Watch | Leases |
|---|---|---|---|---|
| `MemoryStore` | `store/memory.go:122` | Tests, `cca run`, `--store memory` | Ring buffer (4096 events) | None: `GrantLease` returns 0, a lease ID ≠ 0 is refused (M304 D7) |
| `EtcdStore` | `store/etcd.go` | Production clusters, `--store etcd` | etcd watch API | Real TTL |

### Backend list (store/backends.go, M304 D1)

| Symbol | Line | Purpose |
|---|---|---|
| `Backend` | `:14` | Typed `--store` value |
| `BackendMemory`, `BackendEtcd` | `:18`, `:20` | The accepted values |
| `Backends()` | `:24` | Every selectable backend; read by the contract suite's coverage test |
| `BackendNames()` | `:30` | "memory, etcd" for flag help and errors |
| `ParseBackend(name)` | `:40` | Flag validation in `cca server` / `cca agent`; unknown → error listing `BackendNames()` |

Store selection: `createStateStoreFromServerConfig` (cmd/cca/helpers.go:160) switches on `store.Backend`
(etcd → `createEtcdStateStore`, memory → `NewMemoryStore`, else `ParseBackend`'s error, or "has no constructor"
for a listed backend without a case).

### Contract suite (store/contract_test.go, M304)

`TestStoreContract` runs every case of `storeContractCases` against every harness in `storeContractHarnesses`:
`memory` (untagged) and `etcd` (`contract_etcd_test.go`, tag `etcd_integration`, one etcd per case from
`store/etcdtest`). Cases: `contract_test.go` (reads, writes, transactions, snapshot reads), `contract_watch_test.go`
(watches, overflow, compaction, resync), `contract_lease_test.go` (leases, close). Known gaps:
`contract_gaps_test.go` (strict, validated against `Backends()`). Coverage: `TestStoreContractCoversEveryBackend`
(`contract_coverage_test.go`, tagged) compares `Backends()` with the harnesses. Rule and how to run:
[TESTING.md](../TESTING.md) "Contract suites".

### Key abstractions (store/store.go)

| Type | Line | Purpose |
|---|---|---|
| `Fact` | `:14` | Key, Value, Revision, CreateRevision, LeaseID |
| `Event` | `:30` | Type (Put/Delete/Overflow/Compacted), Fact, Prev |
| `EventType` | `:40` | EventPut=0, EventDelete=1, EventOverflow=2, EventCompacted=3 |
| `Compare` | `:61` | Key, Revision (0 = must not exist) |
| `Op` | `:69` | Type (OpPut/OpDelete), Key, Value |
| `ScanResult` | `:108` | Facts, Revision |
| `WatchOption` | `:89` | Prefix, StartRevision |

### MemoryStore constants

| Constant | Value | File:Line |
|---|---|---|
| `defaultEventHistoryCapacity` | `4096` | `store/memory.go:48` |
| `WatchChannelCapacity` | `256` (both stores' watch channels, `2 × TransactionOperationLimit`, M305) | `store/watch_delivery.go:10` |
| `overflowMarkerRetryInterval` | `100ms` (memory store's owed-marker retry, M305) | `store/memory.go:665` |
| `TransactionOperationLimit` | `128` (compares + operations; both stores refuse more with `ErrTransactionTooLarge` (`:200`) via `checkTransactionOperationCount`, `store/store.go:210`) | `store/store.go:205` |

MemoryStore locking (lock order dataMutex → eventMutex): [CALL_GRAPH.md](CALL_GRAPH.md) "Memory Store Transactions
and Watch Replay".

---

## Controller Interface (controllers/controller.go)

### Core interface (controllers/controller.go:50–63)

| Method | Signature | Line |
|---|---|---|
| `Name` | `() string` | `:52` |
| `Watch` | `() []string` | `:57` |
| `Reconcile` | `(ctx, facts []store.Fact) ([]Change, error)` | `:62` |

### Extended interfaces

| Interface | Extra Method | Line | Purpose |
|---|---|---|---|
| `DeltaController` | `ReconcileDelta(ctx, allFacts, changedEvents) ([]Change, error)` | `:70` | Incremental reconciliation |
| `PostCommitController` | `ExecutePostCommitOperations(ctx) error` | `:88` | Side effects after CAS commit |

### Change type (controllers/controller.go:25–36)

| Field | Type | Purpose |
|---|---|---|
| `Type` | `store.OpType` | Put or Delete |
| `Key` | `string` | Fact store key |
| `Value` | `[]byte` | New value (puts only) |
| `Group` | `string` | Atomic group (non-empty = must not split) |

---

## Controller SDK (controllers/sdk.go)

### CustomController → user-provided reconciliation function
```
NewCustomController(name, prefixes, reconcileFn)     (controllers/sdk.go:121)
├── controllerName = name
├── watchPrefixes = prefixes
├── reconcileFunc = reconcileFn
└── primaryPrefix = prefixes[0]

CustomController.Reconcile(ctx, facts)               (:152)
├── NewFactMap(facts, primaryPrefix)                  (:27)
│   └── FOR EACH fact with prefix:
│       └── split key → entityName + fieldName
│           → entities[entityName][fieldName] = value
└── reconcileFunc(ctx, factMap) → []Change
```

### FactMap API (controllers/sdk.go:16–94)

| Method | Signature | Line | Purpose |
|---|---|---|---|
| `NewFactMap` | `(facts, prefix) *FactMap` | `:27` | Organize flat facts into entities |
| `Entities` | `() []string` | `:53` | List all entity names |
| `GetField` | `(entity, field) string` | `:63` | Get entity field value |
| `HasEntity` | `(entity) bool` | `:72` | Check entity existence |
| `EntityFields` | `(entity) map[string]string` | `:79` | Get all fields for entity |
| `Raw` | `() []store.Fact` | `:103` | Get original fact list |

### Convenience constructors (controllers/sdk.go:158–165)

| Function | Line | Purpose |
|---|---|---|
| `PutChange(key, value)` | `:158` | Create a put Change |
| `DeleteChange(key)` | `:163` | Create a delete Change |

---

## Controller Runner (controllers/runner.go)

### Runner.Run → start controllers
```
Runner.Run(ctx)                                      (controllers/runner.go:207)
├── EventProjector.Run(ctx)                          [goroutine, if eventLog set]
└── FOR EACH controller:
    └── go runSingleController(ctx, controller)      (:249) [goroutine]
        └── retry loop with backoff [100ms → 500ms → 1s → 2s → 5s → 30s]
            └── runControllerLoop(ctx, controller)   (:285)
                ├── setupControllerWatches           (:311)
                │   └── FOR EACH prefix in Watch():
                │       ├── store.Watch(prefix, {Prefix: true})
                │       └── go forwardWatchEvents    (:324) [goroutine]
                ├── executeReconciliationCycle        [initial]
                └── runReconcileSelectLoop            (:363)
                    └── select:
                        ├── reconcileTrigger → debounce(50ms) → executeReconciliationCycle
                        ├── resyncTicker(30s) → executeReconciliationCycle
                        └── watchLost → return error → restart controller
```

### executeReconciliationCycle → single reconcile pass
```
executeReconciliationCycle(ctx, controller, deltaEvents)
                                                     (controllers/runner.go:420)
└── FOR attempt 0..maxAttempts:
    └── attemptSingleReconciliation                  (:480)
        ├── scanFactsForController(ctx, controller)  (:609)
        │   └── FOR EACH prefix: store.Scan(prefix) → merge all facts
        ├── computeReconciliationChanges             (:533)
        │   ├── invokeControllerReconcile            (:544)
        │   │   ├── IF deltaEvents AND controller is DeltaController:
        │   │   │   └── controller.ReconcileDelta(ctx, allFacts, deltaEvents)
        │   │   │       └── IF ErrDeltaFallback → fall through
        │   │   └── controller.Reconcile(ctx, allFacts) → changes[]
        │   └── metricsCollector.RecordReconciliation(...) [if collector set]
        ├── enforceWriteDomain, then dropUnchangedPuts(changes, allFacts) (:722)
        │   └── byte-equal scanned puts dropped; none left → post-commit operations, no transaction (M266 D2)
        ├── validateAndCapChanges(name, changes)     (:563)
        │   └── cap to MaxTransactionChanges (60)
        ├── buildReconciliationTransaction           (:622)
        │   ├── Compare: input key revisions [guard]
        │   ├── Then: put/delete change keys
        │   └── appendInputKeyGuards                 (:660)
        ├── store.Transaction(ctx, compares, onSuccess, nil)
        │   └── IF false → conflictDetected, retry
        ├── metricsCollector.RecordReconciliation(...)
        ├── reconciliationDuration.ObserveSince(...)
        ├── reconciliationTotal.Inc(controller, "success"/"error")
        └── executePendingPostCommitOperations       (:594)
            └── IF controller is PostCommitController:
                └── controller.ExecutePostCommitOperations(ctx)
```

### HARunner → leader-election wrapper
```
HARunner.Run(ctx)                                    (controllers/ha_runner.go:96)
└── haRunner.election.Run(ctx)
    ├── OnAcquired → startControllers               (:101)
    │   └── NewRunner(factStore, controllers...)
    │       └── runner.Run(ctx)                      [goroutine]
    └── OnLost → stopControllers                     (:140)
        └── cancelRunner() → wait for runner done
```

### Runner constants (controllers/runner.go:24–57)

| Constant | Value | Line |
|---|---|---|
| `defaultControllerDebounceInterval` | `50ms` | `:27` |
| `defaultControllerResyncInterval` | `30s` | `:31` |
| `reconcileRetryBaseDelayMs` | `10` | `:35` |
| `reconcileRetryMaxDelayMs` | `500` | `:39` |
| `etcdTransactionOperationLimit` | `128` | `:43` |
| `MaxTransactionChanges` | `60` | `:56` |

---

## Controller Registration (cmd/cca/helpers.go, cmd/cca/command_server.go)

### Core controllers — always registered (cmd/cca/helpers.go:294)
```
coreControllers():
  1.  instance              controllers/instance.go
  2.  scheduler             scheduler/scheduler.go
  3.  endpoint              controllers/endpoint.go
  4.  failure               controllers/failure.go
  5.  autoscale             controllers/autoscale.go
  6.  intent-resolver        controllers/intent.go
  7.  rollout               controllers/rollout.go
  8.  init                   controllers/init.go
  9.  stateful-dns           controllers/stateful_dns.go
  10. stateful-volume        controllers/stateful_volume.go
  11. route                  controllers/route.go
  12. eviction               controllers/eviction.go
  13. job                    controllers/job.go
  14. cron                   controllers/cronjob.go
  15. instance-gc            controllers/instance_gc.go
  16. audit-log-gc           controllers/audit_gc.go
```

### Leader-election controllers (cmd/cca/server_controllers.go:41, serverControllers)
```
startControllersWithLeaderElection() → serverControllers(leaderElectedRunner, deps):
  (HARunner.Run is started by controllers.RunControllersAfterResourceMigration once the startup
   migration succeeded; see CONTROLLER_DATA_FLOW_GRAPH "Startup migration")
  17. node-failure           controllers/nodefailure.go
  18. drain                  controllers/drain.go
  19. network                controllers/network.go
  20. network-policy         controllers/network_policy.go
  21. warm-zero              controllers/warmzero.go
  then storage, gate-key-migration, keyring-migration, keyring-rotation, and route TLS when a gate issuer exists
startAPIAuthorizationSync() → serverControllers(apiAuthorizationSyncRunner, {apiAuthorizer}):
  auth (controllers/auth.go), in every API process's own runner
```

### Conditional cloud controllers (serverControllers, cloudProvider != nil)
```
IF --cloud-provider set:
  22. cloud-node-lifecycle   controllers/cloud_node_lifecycle.go
  23. cloud-loadbalancer     controllers/cloud_loadbalancer.go
  24. cloud-routes           controllers/cloud_routes.go
```

### Non-controller components on same runner
```
  - EventProjector           controllers/event_projector.go
  - AuthController           controllers/auth.go
  - MetricsCollector         controllers/metrics.go
  - Bulkhead                 controllers/bulkhead.go
```

---

## Build Tags

| Tag | Effect | Files |
|---|---|---|
| `cloudprovider` | AWS + GCP providers, links AWS/GCP SDKs | `cloud/aws.go`, `cloud/gcp.go` |
| `ebpf` | eBPF data plane, links BPF libraries | `network/ebpf_*.go` |
| (none) | Default: containerd + nftables + iptables + simulator | all other files |

---

## Reverse Index

| Function | Called By |
|---|---|
| `Runtime.Start` | `startInstanceAndPublishState` (agent) |
| `Runtime.Stop` | `cleanupUndesiredInstance`, `detectConfigChange` (agent) |
| `Runtime.Status` | `startInstanceAndPublishState`, `observeInstanceState` (agent) |
| `Runtime.List` | `executeReconciliationCycle` (agent), `CollectAndReportTelemetry` |
| `Runtime.Exec` | `runExecProbe` (exec probes, runtimes without ExecCapturer) |
| `ExecCapturer.ExecCapture` | `runExecProbe` (exec probes; `KeepTailPolicy(maxProbeOutputLogBytes)`, tail logged on failure, not stored) |
| `Runtime.ExecInit` | `runInitCommand` (init steps) |
| `Runtime.Stats` | `reportWorkloadTelemetry` |
| `Runtime.Resize` | `reconcileResourceChanges` |
| `Runtime.Logs` | `handleLogs` (api/server.go) |
| `GracefulStopper.StopWithGracePeriod` | `cleanupUndesiredInstance` (if grace period configured) |
| `HostPortProvider.HostPortsForInstance` | `hostPortChangesIfSupported` (start and running-path publishes) |
| `ImagePuller.PullImage` | `ensureImageAvailable` |
| `ImagePuller.IsImageCached` | `ensureImageAvailable` |
| `ImageLister.ListImages` | `handleImagesList` (api) |
| `ExecCapturer.ExecCapture` | `handleDebugExec` (agent/debug_api.go; `StopAtLimitPolicy(MaxDebugExecOutputBytes)`, 4 MiB, truncation in `types.DebugExecResponse`) |
| `createAgentRuntimeAdapter` | `cmd/cca/command_agent.go` (agent startup) |
| `CloudProvider.ListInstances` | `NodeLifecycleController.Reconcile` |
| `CloudProvider.EnsureLoadBalancer` | `CloudLoadBalancerController.Reconcile` |
| `CloudProvider.DeleteLoadBalancer` | `CloudLoadBalancerController.Reconcile` |
| `CloudProvider.ListLoadBalancers` | `CloudLoadBalancerController.Reconcile` |
| `CloudProvider.EnsureRoute` | `CloudRouteController.Reconcile` |
| `CloudProvider.DeleteRoute` | `CloudRouteController.Reconcile` |
| `CloudProvider.ListRoutes` | `CloudRouteController.Reconcile` |
| `RegisterCloudProviderFactory` | `init()` in `cloud/aws.go`, `cloud/gcp.go` |
| `LookupCloudProviderFactory` | `cmd/cca/command_server.go` (server startup) |
| `DataPlaneProvider.ReconcileVIPDataPlane` | `DataPlaneReconciler.Reconcile` |
| `DataPlaneProvider.ReconcileRouteDataPlane` | `DataPlaneReconciler.Reconcile` |
| `DataPlaneProvider.Cleanup` | Agent shutdown |
| `DataPlaneInitializer.Initialize` | `initializeDataPlaneIfSupported` |
| `DataPlaneNodeRegistrar.RegisterNode` | `initializeDataPlaneIfSupported` |
| `DataPlaneBridgeRetrier.RetryBridgeAttachment` | `retryBridgeAttachmentIfNeeded` |
| `EndpointIdentityRegistrar.RegisterEndpointIdentity` | `startInstanceAndPublishState` |
| `DataPlanePolicyReconciler.ReconcilePolicies` | `dataPlaneLoop` |
| `RegisterDataPlaneFactory` | `init()` in `network/ebpf_dataplane.go` |
| `LookupDataPlaneFactory` | `cmd/cca/command_agent.go` (agent startup) |
| `StateStore.Get` | Agent (many), controllers (via facts), API handlers |
| `StateStore.Put` | Agent (state writes), runner (transaction path) |
| `StateStore.Scan` | Runner (`scanFactsForController`), API handlers |
| `StateStore.Watch` | Runner (`setupControllerWatches`), EventProjector |
| `StateStore.Transaction` | Runner (`attemptSingleReconciliation`) |
| `Controller.Reconcile` | Runner (`computeReconciliationChanges`) |
| `DeltaController.ReconcileDelta` | Runner (first attempt if delta events) |
| `PostCommitController.ExecutePostCommitOperations` | Runner (after successful commit) |
| `NewCustomController` | Plugin authors via SDK |
| `NewFactMap` | `CustomController.Reconcile` |
| `Runner.Run` | `HARunner.startControllers`, `cca run` (single-node) |
| `HARunner.Run` | `cmd/cca/command_server.go` (server startup, via `controllers.RunControllersAfterResourceMigration`) |

---

## Extension Pattern Summary

All pluggable subsystems follow the same four-step pattern:

```
1. Interface in standalone file     (cloud.go, dataplane.go, runtime.go, store.go)
2. Factory function type            (CloudProviderFactory, DataPlaneFactory)
3. Package-level registry map       (cloudProviderFactories, dataPlaneFactories)
4. Registration via init()          (build-tagged source files)
   └── Lookup at startup via CLI flag → LookupFactory(name)
```

New providers: implement the interface, register in `init()`, optionally
gate with a build tag. No component hard-codes which provider is active.
Simulators record calls for test assertions.
