# CCattler Call Graph Reference

Machine-readable function call index. Purpose: avoid re-reading source files
to trace flow. Load this file instead.

## Agent Side (agent/agent.go, agent/init.go)

### Agent.Run → entry point
```
Agent.Run
├── startEgressLoop                             [first of all; runtime.ContainerEgressProvider only; Run returns only
│   │                                        after it has ended, M376]
│   └── keepContainerEgress                     [goroutine; at once, then every egressCheckInterval, 1s; not part
│                                            of the readiness; see NETWORK_GRAPH "Egress rule"]
├── nodeReporter.RegisterNode
├── nodeReporter.PublishAliveState
├── nodeReporter.WriteHeartbeat
├── nodeReporter.PublishAdvertiseAddress
├── vxlanReconciler.EnsureSubnetPublished
├── initializeDataPlaneIfSupported
├── dnsForwarder.Start                          [goroutine]
├── heartbeatLoop                               [goroutine, 5s; before the first cycle, which may block in a stop, M358]
├── startNetworkLoop                            [before the first cycle, M372; Run returns only after it has ended]
│   ├── newNetworkReadiness                     [only with a data plane provider or VXLAN]
│   └── dataPlaneLoop                           [goroutine; first pass at once, then every 1s]
│       └── executeNetworkPass → dataPlaneReconciler.Reconcile, vxlanReconciler.Reconcile
│           └── networkSetup.record(error)      [latched by the first success; a cut-off pass records nothing]
├── networkSetup.awaitFirstSuccess              [at most firstNetworkWaitTimeout, 10s; permits no init step]
├── executeReconciliationCycle                  [initial]
├── probeScheduler.Run                          [goroutine]
└── runWatchLoop                                [retry loop]
    └── executeAndLogCycle → executeReconciliationCycle [on 1s ticker, watch event, or stopEnded (a stop beside
                                                 the loop has ended, M381 D4)]
on return, first of the deferred: endStops        [cancel the stops beside the loop, wait ≤ 3 s (M381 D7)]
```

### executeReconciliationCycle → the core loop
```
executeReconciliationCycle
├── scanPlacementsForThisNode                   [findInstancesPlacedOnThisNode (probes) returns its instances only]
│   ├── store.Scan(placement/node/{nodeID}/)       [each key's revision → placedInstanceInfo.placementRevision, M267 R2-1]
│   ├── instanceFactWriter.readRecordedIncarnation [derived/instance/{id}/incarnation, number + revision, BEFORE the
│   │                                               state read and runtime.List, M339]
│   ├── store.Get(observed/instance/{id}/state)     [skip if stopped/failed; a state read as neither running nor
│   │                                               starting, or absent, is returned as settled, M379 D5]
│   ├── isInstanceMarkedForSkip
│   │   ├── store.Get(derived/instance/{id}/node_failure)
│   │   ├── isControllerStopped → store.Get(derived/instance/{id}/controller_stopped) == "true" → skip
│   │   └── marked node_failure only: isKnownStateless → skip   (M356; a stateful one keeps running)
│   │       ├── readOptionalFact(observed/instance/{id}/ordinal)
│   │       ├── readPlacedServiceName, readOptionalFact(effective/service/{svc}/stateful)
│   │       └── types.IsStatefulInstance; an unreadable fact → not skipped
│   ├── store.Get(derived/node/{nodeID}/drain/evict/{id}) [skip if drain; ID returned as evicted]
│   └── readPlacedServiceName                       [observed/instance/{id}/service, else from the ID]
│
├── runtime.List() → runningByID map
├── publishStoppedWithoutContainer              (agent/evicted_instance.go, M368 D7)
│   └── evicted ∧ not listed ∧ state running, or isKnownStateless ∧ state not stopped/failed
│       └── isInstanceMovedToAnotherNode → publishRemovedInstanceState → PUT observed/instance/{id}/state = stopped
│       (mayNeverHaveStarted, M379 D6: not running, not stateless, and pending without observed/instance/{id}/started_at
│        or in another state → left as it is)
│
├── recordMissingContainers                     (agent/outdated_state.go, M379 D5; before any start)
│   └── per placed instance in ID order, not evicted, not in cycleView.settledStates: not listed, or (first pass, not in crash-loop wait,
│       isEndedContainer) → recordPendingConcurrently (first pass 50 at a time, later 1) → recordPendingWithReason → publishInstanceStateUnlessStopped(pending, status_reason,
│       only over running|starting); reason "no container found[ after agent start]" (types/pending_reason.go).
│       containerlessRecorded set once a pass had no read or write failure (an unreadable incarnation is one; a placement
│       gone, readCurrentPlacement → store.ErrKeyNotFound, is none)
│       └── first pass: retryFailedRecords (the failed IDs only, every 500 ms, ≤ 5 s under its own deadline) →
│           recordPendingConcurrently; before any start
│
├── sort(desired): no-init-step services first
├── awaitStopsTogether                          [shared wait of 1 s; the passes begin stops without waiting, M381 D3]
│
├── FOR EACH desired instance:
│   ├── IF runningStops[id] (before every other case): followRunningStop   [agent/running_stops.go, M381 D5]
│   │       under way → publishBeingStopped (pending, "being stopped before its restart, killed at the latest at T")
│   │       ended → removeBeforeRestart (takes the result up)
│   ├── IF incarnation unreadable: nothing this cycle   [M339]
│   ├── IF not running:
│   │   └── reconcileInstanceWithoutRunningContainer  [M233: missing → start; exited → back-off wait,
│   │       │                                           publish crash-loop-backoff, then restart in place]
│   │       └── reconcileDesiredInstance         [full startup, see below]
│   │
│   └── IF running: reconcileRunningInstance
│       ├── repairRunningInstanceVolumeFacts     [M320, M326]
│       ├── replaceOutdatedContainer             [earlier incarnation (M339) or observed image ≠ recorded (M241 2e.1)
│       │                                           → pre_stop, stop, next cycle starts anew; nothing below runs]
│       ├── warnRunningInstanceWithoutStorage    [M316 D4, agent/volume_gate.go; only without a storageProvider; one Warn per instance with volumes, no write]
│       ├── detectConfigChange                   [if changed → stop+restart]
│       ├── reconcileResourceChanges
│       └── publishRunningInstance               [M267 3e, 3f, 3g]
│           ├── observeInstanceState             [running | starting, never failed (M238); false on a failed query: publishRunningInstance writes nothing (M358)]
│           └── publishInstanceStateWithIPHandling(state, ip, clear while uncommittedStartFacts[id] exists else keep
│               (M278 R2.2), host ports, uncommittedStartFacts[id] + DELETE exit-reason)
│               [one guarded transaction with the host ports (an overflow first, after a `starting` publish:
│                preparePublishChangesWithHostPorts, 3g R6-1, 3h R7-1); committed → uncommittedStartFacts entry dropped, 3f B2]
│
├── cleanUpStaleInstances: containers not in desired set, and entries of runningStops whose container is gone;
│   │                      in ID order → cleanUpStaleInstance
│   ├── running → cleanupUndesiredInstance       [pre_stop hook, graceful stop]
│   ├── exited  → cleanupStoppedStaleInstance    [no hook, container already dead]
│   └── both → teardownStaleInstance(id, cycleView, removeContainer func() error), M267 D2/D4, M326:
│       (removalIncarnation: the scan's, else read now and refused if the container is of an earlier one;
│        unreadable → return untouched; guards the pull-status, allocation, stopped and pending writes, M339)
│       ├── FIRST deferredStopError(id)  [agent/stop_retry.go: an unconfirmed stop not yet due → return]
│       ├── FIRST runningStops[id] under way → return (M381)
│       ├── FIRST isInstanceMovedToAnotherNode (→ isControllerStopped)
│       │   read error → return untouched (WARN); the next cycle retries the whole cleanup
│       ├── volume step A (M326, only with a storageProvider): planVolumeReleases  (agent/volume_release.go)
│       │   ├── types.ReadVolumeRecords  [ONE ScanPrefixesAtOneRevision of observed/volume/; error → return, container untouched]
│       │   ├── per record: shared → plan.sharedVolumes when attachment/{self}/{id} exists (types.AttachmentInstancesOnNode)
│       │   └── per exclusive record on this node naming id, attached|detaching, name order → releaseOrHandOverVolume
│       │       ├── selectSuccession  [M358: consumersOf (cycleView: placed, has a container, GET desired/service/{svc}/volume/{v}
│       │       │   revision) + readContainerMounts; read error → return, container untouched; several users or consumers →
│       │       │   recordVolumeConflict(unknown owner), kept: keptVolumeClaimants + markReleasePending; never chooses]
│       │       ├── consumer found → handOverVolume: types.BuildVolumeHandOverTransaction → ONE Transaction (16 record keys +
│       │       │   placement/node/{self}/{T} + declaration revision; put state attached, instance T); from detaching the provider
│       │       │   AttachVolume first (error → markReleasePending); refused/error → undoProviderAttach (only an attach this hand-over acquired; an IsAttached error counts as held, nothing undone), return (container kept)
│       │       ├── none, state attached → types.BuildVolumeReleaseTransaction → ONE Transaction (put state detaching);
│       │       │   refused/error → return (container kept)
│       │       └── none, state detaching → nothing (a teardown entered again)
│       ├── instanceFactWriter.deleteUnlessPlacedElsewhere(pull-status)  (kept while placed on another node: keyed by ID, B2)
│       ├── then remove (token, removeContainer = hook/stop, returns its error)
│       ├── removeContainer() → errStopUnderWay: RETURN; the cycle that takes the result up enters here again (M381 D2)
│       ├── removalOutcome(id, stopError)  [agent/instance_stop.go, M358 D3: only runtime Status ErrNotFound = gone]
│       │   └── noteStopOutcome: failedStops[id], retries 5 s doubling to 30 s; a retry gets the time left of the deadline set by the first attempt that was not StopNotAttempted (failed lookups, nerdctl not run); no pre_stop on retries
│       ├── volume step B (finishVolumeReleases, after the removal): gone? (else markReleasePending) → exclusive: finishExclusiveRelease = fresh
│       │   types.ReadExclusiveVolumeRecord (still detaching, this node, id) → isStillMounted (containersMounting: any container; fresh mount report; also before
│       │   the detach of deleteSharedAttachment, via isLastAttachmentInUse, and of undoProviderAttach) → provider DetachVolume → types.BuildVolumeReleaseFinalizeTransaction
│       │   → ONE Transaction (16 record keys; put state available, DEL instance); refused → pending (dated by the cycle, not retried in it; a later sweep rereads the whole record and builds a new
│       │   transaction, or ends with no write when the owner or state changed); error/other failure → pending; shared → deleteSharedAttachment
│       │   (DEL attachment/{self}/{id}; provider DetachVolume when none left)
│       ├── removeInstanceDataIfSupported  (after volume step B, agent.go)
│       ├── publishRemovedInstanceState: moved (placement/instance/{id} names another
│       │   node, no controller_stopped = true) → markMovedInstancePending (TXN on node +
│       │   state revisions: state = pending, readiness deleted, only while node = this
│       │   node); otherwise stopped, in a TXN on the placement/instance/{id} revision
│       │   the move check read (a move during pre_stop/grace → no stopped, 3f P2; it
│       │   checks the move again and marks a moved instance pending, 3g R6-3)
│       └── releaseStaleInstanceNetwork: ReleaseIP; instanceFactWriter.deleteUnlessPlacedElsewhere(network/allocation/{id})
│
├── takeUpShortStops                            [M381 D3: awaitStops for the stops this cycle began, then the ended ones
│       through the same paths: followRunningStop or cleanUpStaleInstance]
├── instancesToKeep                             [placed here or in runningStops; the sweeps below read it. They and
│                                               forgetUnlistedStops leave an instance with a stop alone, M381 D2]
│
├── finishPendingVolumeReleases(cycleView)      [M326 decision 8, agent/volume_sweep.go; only with a storageProvider; due on the first cycle of a
│   │                                            process and while a release from an earlier cycle is pending (pendingVolumeReleases)]
│   ├── types.ReadVolumeRecords                  [ONE ScanPrefixesAtOneRevision of observed/volume/; error → retry next cycle]
│   └── per record: isLeftForSweep (detaching, or attached naming an unplaced Y and kept or network) and Y without a
│       container → releaseOrHandOverVolume → finishExclusiveRelease; shared attachment/{self}/{Y} with Y neither placed nor with a container → deleteSharedAttachment
│       pending entry pruned (earlier cycle) unless the sweep deleted or deferred an attachment or a detaching release of this node in this
│       cycle; an attachment of a placed or running instance is no pending work (M326 9.3 decision 1)
│
├── sweepSecretMaterial                          [M174: remove tmpfs material of instances neither placed nor running]
│
├── cleanup: imagePullBackoffs for unplaced
│   └── clearPullStatusFromStore
│
└── cleanup: initStepBackoffs for unplaced
```

### reconcileDesiredInstance → full instance startup sequence
```
reconcileDesiredInstance(instanceInfo)
├── lookupInstanceImageFromStore                 [M241 D1: derived/instance/{id}/image; missing → lookupServiceImageFromStore (logged once); other read error → "" (B5); BAIL if empty]
├── checkVolumeStartGate                         [M316, Flow 40; agent/volume_gate.go:32; after the config hash, before secrets]
│   ├── lookupServiceVolumeMountsFromStore  :1892 → (map, error)   [Scan desired/service/{svc}/volume/, read once]
│   ├── read error → refuseVolumeStart :47 ("waiting for volumes: cannot read the service's volume declarations: …") → BAIL
│   ├── volumes declared + storageProvider == nil → refuseVolumeStart (noStorageBackendReason) → BAIL
│   │   └── refuseVolumeStart: Warn once per changed reason (volumeStartRefusals), publishRefusalReason :64 (M316 2.4; one store.Get of the state: recorded running/starting → publishInstanceStateUnlessStopped(pending, reason): CAS on the state revision, never over a concurrent stopped; any other state, e.g. a pulling of this cycle, stays → publishStatusReason alone)
│   └── returns declaredVolumes for the attach and mount steps
│
├── prepareInstanceSecretMaterial                [M174, Flow 27; BAIL → waiting-for-secrets]
│   ├── loadServiceSecretRequirements            [desired grants, connection secrets (collectConnectionSecretNames), image_pull_secret; never secrets/; store error → BAIL, retry]
│   ├── SecretMaterialStore.ReadInstanceSecrets  [material from this boot → reuse if materialMatchesRequirements]
│   ├── secretDeliveryWaits retryAfter           [unreachable 2s…30s; refused 5min unless requirements changed]
│   ├── secretDeliveryClient.FetchInstanceSecrets [POST /api/node/secrets over node mTLS]
│   ├── SecretMaterialStore.WriteInstanceSecrets [/run/ccattler/secrets/{id}/values/, staging + rename]
│   ├── while waiting: requirements changed, or administrativeStateChanged (not_authorized only) → readOwnAdministrativeState
│   │       (Get desired/node/{id}/administrative_state) → ask at once (M370)
│   └── recordSecretDeliveryWait (remembers that state) / clearSecretDeliveryWait [observed/instance/{id}/secret-wait]
├── resolveImagePullCredentials(secretValues)    [from delivered material]
├── ensureImageAvailable                         [BAIL if false]
│   ├── lookupServicePullPolicyFromStore
│   ├── IsImageCached                            [return true if cached]
│   ├── PullImage                                [5min timeout]
│   └── recordImagePullFailure                   [backoff 10s–5min]
│
├── registerLegacySecretAPIToken                 [only desired/service/{svc}/legacy_secret_api = true]
│   └── RegisterInstanceToken
│
├── IF hasInitSteps:
│   ├── executeInitializationSteps               [BAIL if false, revoke token]
│   │   ├── loadInitStepDefinitions
│   │   │   └── store.Scan(desired/service/{name}/init/)
│   │   ├── readCurrentInitPhase                 [skip if already complete]
│   │   ├── FOR EACH step (sequential):
│   │   │   ├── readInitStepState                [skip if succeeded]
│   │   │   ├── networkSetup.waitingReason       [non-empty → publishNetworkWait (pending + reason; init_progress and a running/failed step record cleared), BAIL, M372]
│   │   │   └── executeInitStep
│   │   │       ├── check backoff (attemptCount, nextRetryAt)
│   │   │       ├── publishInitProgress
│   │   │       ├── IF connection type:
│   │   │       │   └── runConnectionProbe
│   │   │       │       ├── assembleConnectionURL(readDeliveredSecretValues)
│   │   │       │       ├── parseConnectionJSON
│   │   │       │       ├── buildCCattlerResolver
│   │   │       │       │   ├── IF advertiseAddress set:
│   │   │       │       │   │   └── custom resolver → advertiseAddress:53
│   │   │       │       │   └── ELSE:
│   │   │       │       │       └── net.DefaultResolver (SYSTEM DNS!)
│   │   │       │       └── net.Dialer{Timeout: 10s}.DialContext("tcp", host:port)
│   │   │       └── IF exec type:
│   │   │           └── runInitCommand
│   │   │               ├── materializeInitConfigFiles → buildInstanceSecretMounts [same mounts as main]
│   │   │               └── runtime.ExecInit(image, initSpec)
│   │   └── clearInitProgress                    [all passed]
│
├── IF len(declaredVolumes) > 0:
│   └── ensureVolumesReadyForStart  (volume_gate.go) [BAIL if false, revoke token; publishes "waiting for volumes: <reason>" only when not ready]
│       └── ensureVolumesAttachedForInstance(ctx, instanceInfo, declaredVolumes)  (volume_attach.go) → (notReadyReason, error), per volume in name order
│           ├── checkVolumesFree  [agent/volume_ownership.go, M358 D1/D2: every exclusive volume, before any claim:
│           │   unconfirmedStopReason (a holder in runningStops or failedStops), decideExclusiveAttach wait, then exclusiveOwnershipReason]
│           │   ├── loadVolumeConflicts  [Scan observed/node/{self}/volume_conflict/ once per process]
│           │   ├── volumeHolderReason → readContainerMounts → containersUsing(path)  [2+ users → recordVolumeConflict;
│           │   │   own container: Status.Unended → removeUnstartedContainer → runtime.UnstartedRemover
│           │   │   (kept: wait, no stop); else not running → stopAheadOfStart → ensureStopBegun, awaitStops, stopAndConfirm]
│           │   └── stored conflict, then recordedOwnerReason → volumeCandidates  [no owner + several → unknown-owner conflict]
│           └── ensureVolumeAttached  [exclusiveOwnershipReason again before ready or claim]
│               ├── types.ReadExclusiveVolumeRecord   [ScanPrefixesAtOneRevision over observed/volume/{name}; read error → error, never "no node"]
│               ├── no recorded state → wait (reason)
│               ├── storageProviderForVolume          [route local vs NFS by type fact]
│               ├── provider shared (Flow 14) → attachSharedVolumeForInstance
│               │   ├── provider.CreateVolume + AttachVolume(this node) → mountPath
│               │   ├── PUT observed/volume/{name}/access = shared
│               │   └── PUT observed/volume/{name}/attachment/{node}/{instance} = mountPath
│               │       (never writes state — StorageController derives it)
│               └── provider exclusive: decideExclusiveAttach  [M320 decision table, typed exclusiveAttachDecision]
│                   ├── node-local and data node (home, else node, else migration_source) is another node → wait, reason "holds its data on node N"
│                   ├── attached here with host path, naming this instance → ready; restoreMissingVolumeFacts (best effort)
│                   ├── attached here with host path naming another instance or none / detaching here → claim = attachExclusiveVolumeForInstance (M326)
│                   ├── attached to another node → wait "is attached to node M"; detaching on another node → wait "is being detached from node M"
│                   ├── detaching with no node → wait
│                   ├── attached (here without path, or no node) / available / migrating → attachExclusiveVolumeForInstance
│                   │   ├── placementGuard revision 0 → wait (no claim)
│                   │   ├── attachAtProvider [M326 decision 3]: node-local provider and the record names this node as data node →
│                   │   │   no CreateVolume (missing directory → wait naming the path); else provider.CreateVolume; AttachVolume;
│                   │   │   recorded path ≠ provider path (data node here) → undoProviderAttach, wait naming both paths
│                   │   ├── VolumeUsage
│                   │   ├── types.BuildVolumeAttachTransaction → ONE Transaction: compares = 16 record keys at the read revision
│                   │   │   (absent = 0) + placement/node/{self}/{id}; ops = record keys, locality, home_node (if absent), DEL migration_source
│                   │   ├── error → return error (outcome unknown, no undo; next cycle rereads)
│                   │   └── refused → undoProviderAttach (DetachVolume unless the provider already held it here; an IsAttached error counts as held), wait; retried next cycle
│                   └── other state → wait, reason names the state
│
├── (running branch of executeReconciliationCycle) repairRunningInstanceVolumeFacts(cycleView)  [M320, M326 decision 9; once per instance per process, volumeRepairsChecked]
│   └── repairRunningVolumeFacts: record of another node or shared → done
│       ├── attached here naming this instance → restoreMissingVolumeFacts: types.BuildVolumeRepairTransaction → ONE Transaction
│       │   (compares home_node, locality, state, node + placementGuard; puts home_node (node-local) and locality when absent)
│       └── isReclaimableByRunningInstance (node = this node, host path set; available | detaching | attached naming none or an
│           instance not placed here this cycle) → attachExclusiveVolumeForInstance (the claim, with this instance's placementGuard)
│
├── publishStatusReason("starting")
├── buildRuntimeSpecForInstance
├── resolveVolumeMountsForSpec(…, declaredVolumes, &spec) :2075  [→ Spec.VolumeMounts; returns error]
│   ├── lookupVolumeHostMountPath :2096 → (string, error)  [own attachment/{node}/{instance}, else mount_path;
│   │   not found → "no host path recorded for volume X on this node"; read error → "cannot read the host path of volume X: …"]
│   └── error → revoke token, refuseVolumeStart("waiting for volumes: " + error) → BAIL (no start)
├── delete volumeStartRefusals[id]
│   ├── resolveServiceConfigEnvVars
│   ├── resolveServiceConfigFiles
│   ├── lookupServiceExposedPortsFromStore
│   ├── lookupServiceResourcesFromStore
│   ├── lookupServiceCommandFromStore
│   └── networkProvider.AllocateIP
├── buildInstanceSecretMounts                    [→ Spec.SecretMounts, read-only binds from tmpfs; sorted names; resolveExplicitSecretMountPath; error → BAIL]
│   └── addConnectionFileMounts → assembleConnectionURL → WriteConnectionFile
├── addSecretHelperIfMounted                     [cca-secret helper script in ConfigFiles]
├── IF secretAPIToken:
│   └── injectSecretAPIIntoSpec
└── startInstanceAndPublishState
    ├── runtime.Start(spec)                      [BAIL on error → publish failed]
    ├── retryBridgeAttachmentIfNeeded
    ├── executePostStartHook → runLifecycleHook
    ├── runtime.Status → get IP
    └── publishInstanceStateWithIPHandling(state, ip, clearUnresolvedIP, host ports, start facts) — ONE guarded transaction (M267 3e; no resolved IP → DELETE ip, allocation, M278):
        host ports (hostPortChangesIfSupported; overflow beyond the limit first, after publishing starting, else no
        publish, 3g R6-1, 3h R7-1),
        started_at (M241 D10), DELETE probe/readiness (M241 B4), image, config-hash, status "running"
        (if running); not committed → uncommittedStartFacts[id], carried by publishRunningInstance (3f B2),
        dropped by cleanupStaleUncommittedStartFacts once not placed here (3g R6-4)
```

## Server Side (controllers/runner.go)

### Runner.Run → entry point
```
Runner.Run
├── EventProjector.Run                           [goroutine]
└── FOR EACH controller:
    └── runSingleController                      [goroutine, retry with exp backoff]
        └── runControllerLoop
            ├── setupControllerWatches
            │   └── FOR EACH prefix in controller.Watch():
            │       ├── store.Watch(prefix)
            │       └── forwardWatchEvents       [goroutine]
            ├── executeReconciliationCycle        [initial]
            └── runReconcileSelectLoop
                └── select:
                    ├── reconcileTrigger → debounce(50ms) → executeReconciliationCycle
                    ├── resyncTicker(30s) → executeReconciliationCycle
                    └── watchLost → return error → restart controller
```

### executeReconciliationCycle → single pass with optimistic concurrency
```
executeReconciliationCycle(controller, deltaEvents)
└── FOR attempt 0..4:
    └── attemptSingleReconciliation
        ├── store.Scan(controller prefixes) → facts[]
        ├── controller.Reconcile(ctx, facts) → changes[]
        │   (OR controller.ReconcileDelta on first attempt if delta)
        └── store.Transaction
            ├── Compare: input key revisions (guard)
            ├── Then: put/delete change keys
            └── Else: nil → retry on conflict
```

## Storage Demo (cmd/cca/command_demo_storage.go, command_demo_storage_observe.go, M329)

### cca demo-storage → scenario, kill, failover watch
```
main → executeStorageDemoCommand → runStorageDemoCommand → [exit code 0 or 1]
├── runStorageDemoScenario
│   ├── storage.NewSimulatorStorageProvider / CreateVolume(pgdata)
│   ├── registerStorageDemoNodes                 [node-1..3, in-memory store]
│   ├── coreControllers + node-failure, drain, storage   [no cluster autoscaler]
│   ├── applyStorageDemoControllerTimings        [grace period, lease; only non-zero]
│   ├── startControllerRunnerWithResync
│   ├── startStorageDemoAgentsWithNodeContexts   [one agent per node, own cancel]
│   ├── launchStatusAPIServer                    [only with a listen address]
│   ├── lang.Apply
│   └── watchStorageDemoFailover
│       ├── pollStorageDemoUntil(discovery deadline) → observeStorageDemoState → checkStorageDemoDiscovery
│       ├── killStorageDemoNode                  [kill delay, cancel agent, ForceDetach(pgdata)]
│       ├── pollStorageDemoUntil(failover deadline) → observeStorageDemoState → checkStorageDemoFailover
│       └── prints "Failover complete: volume pgdata moved from X to Y ..."
├── on *storageDemoStepError: prints "Storage demo failed: <step>: <observed>", returns 1
├── on context ended: returns 0, prints neither line
└── runDemoStatusLoop                            [until Ctrl+C]
```
Reads only (no writes by the demo beyond lang.Apply and node registration):
`observed/instance/{id}/*`, `derived/instance/{id}/*`, `placement/instance/{id}`, `observed/node/{id}/*`,
`observed/volume/pgdata/{state,node,instance}`. Steps named in failures: `postgres not running`,
`node not unreachable`, `postgres not rescheduled`, `volume not moved`. Tests: command_run_storage_demo_test.go,
command_demo_storage_test.go.

## Store Key Patterns (what the agent reads/writes)

### Reads (agent)
| Key Pattern | Where Read |
|---|---|
| `placement/node/{nodeID}/{instanceID}` | findInstancesPlacedOnThisNode |
| `derived/instance/{id}/incarnation` | readRecordedIncarnation: scanPlacementsForThisNode, readCurrentPlacement, removalIncarnation, clearLeftSecretDeliveryWait (M339) |
| `observed/instance/{id}/incarnation` | startedIncarnation (when not started by this process), isObservedOnRecordedIncarnation: probes, telemetry (M339) |
| `derived/instance/{id}/node_failure` | isInstanceMarkedForSkip |
| `derived/instance/{id}/controller_stopped` | isControllerStopped (isInstanceMarkedForSkip, isInstanceMovedToAnotherNode) |
| `observed/instance/{id}/state` | findInstancesPlacedOnThisNode |
| `observed/instance/{id}/service` | findInstancesPlacedOnThisNode |
| `derived/drain/{nodeID}/{instanceID}` | findInstancesPlacedOnThisNode |
| `derived/instance/{id}/image` | lookupInstanceImageFromStore (M241) |
| `desired/service/{name}/image` | lookupServiceImageFromStore (fallback of lookupInstanceImageFromStore) |
| `desired/service/{name}/pull_policy` | lookupServicePullPolicyFromStore |
| `desired/service/{name}/image_pull_secret` | loadServiceSecretRequirements, resolveImagePullCredentials |
| `observed/instance/{id}/secret-wait` | recordSecretDeliveryWait (write), clearSecretDeliveryWait (delete) |
| `observed/node/{id}/secret_delivery`, `legacy_key_file` | publishSecretDeliveryCapability (agent start) |
| `desired/service/{name}/legacy_secret_api` | registerLegacySecretAPIToken |
| `desired/service/{name}/init/{step}/*` | loadInitStepDefinitions |
| `desired/connection/{name}` | runConnectionProbe |
| `derived/instance/{id}/init_phase` | readCurrentInitPhase |
| `observed/instance/{id}/init/{step}/state` | readInitStepState |
| `desired/service/{name}/config/*` | resolveServiceConfigEnvVars |
| `desired/service/{name}/ports` | lookupServiceExposedPortsFromStore |
| `desired/service/{name}/resources/*` | lookupServiceResourcesFromStore |
| `desired/service/{name}/command` | lookupServiceCommandFromStore |

### Writes (agent)

**Rule (M267 3e, 3g):** every agent write or delete under `observed/instance/{id}/` goes through
`instanceFactWriter.writeGuarded` (placement_guard.go: placementGuard on the scanned `placement/node/{self}/{id}`
and `derived/instance/{id}/incarnation` revisions, no-op changes dropped) or the guarded publish transaction (`publishInstanceStateToStore`'s
sameCycleFacts). Exceptions: `publishRemovedInstanceState` (stopped, on the `placement/instance/{id}` revision the move check read, 3f P2),
`markMovedInstancePending` (guarded by observed node + state revisions), `instanceFactWriter.deleteUnlessPlacedElsewhere`
(cleanup of an instance that left the desired set). All of them compare the incarnation too; the audit checks it
on every committed instance write (M339). `TestAgentInstanceWritesAreGuarded` checks the closed world
(3f T1): every store Transaction in agent production code is on its list with a reason (instance writers and the
non-instance vxlan, alive-state and volume-home transactions), every Put/Delete/PutWithLease key is a direct
non-per-instance `types.Key*` call (`KeyNetworkAllocation` counts as per-instance), no store method is taken as a
value, no other `types` writer is called; allow-listed writers are keyed by receiver and name with their
Transaction count, and `types` is resolved through the imports (3g R6-2). The audit decorator
(`auditedInstanceStore`, agent tests, 3g.0) checks the committed writes themselves.

| Key Pattern | Where Written |
|---|---|
| `observed/instance/{id}/state` | publishInstanceStateToStore (by CAS via publishInstanceStateUnlessStopped, M241 2i.1; only when the read value differs, M266 D1; also `pending` with the reason by publishRefusalReason when a refused start finds running/starting, M316 2.4); `stopped` by publishRemovedInstanceState, `pending` by markMovedInstancePending; `pending` with a types.PendingReason by recordPendingWithReason (M379: agent stop and start of a cycle, only over running/starting) |
| `observed/instance/{id}/service`, `/ip`, marker | publishInstanceStateWithIPHandling (guarded publish transaction, when changed, M267 3c.6; `ip` DELETE only right after a start without an IP, M278) |
| `observed/instance/{id}/node` | publishInstanceStateUnlessStopped (same transaction as the state, M267 D4; only when the stored node differs, M266 D1); read by markMovedInstancePending |
| `observed/instance/{id}/created-at` | createInstanceCreatedAtOnce (create-only, placementGuard) |
| `network/allocation/{id}` | publishInstanceStateWithIPHandling (with a network provider; guarded publish transaction; DELETE right after a start without a provider IP, M278); DELETE by releaseStaleInstanceNetwork → instanceFactWriter.deleteUnlessPlacedElsewhere |
| `observed/instance/{id}/incarnation` | recordStartedIncarnation: start publish, failed publish or writeGuarded (process start failure); only when a number is recorded (M339) |
| `observed/instance/{id}/image`, `/config-hash` | instanceImageChange / instanceConfigHashChange in the start publish (startInstanceAndPublishState), the failed publish, or instanceFacts.writeGuarded (process start failure) |
| `observed/instance/{id}/started_at` | start publish of startInstanceAndPublishState (every start; read by the rollout controller, M241 D10) |
| `observed/instance/{id}/hostport/{port}` | hostPortChanges in the start publish and the running-path publish (same transaction; beyond the limit, preparePublishChangesWithHostPorts writes them first after a `starting` publish, 3g R6-1, 3h R7-1) |
| `observed/instance/{id}/probe/readiness` | DELETE in the start publish (M241 B4) and by markMovedInstancePending (M267 D4); PUT by the probe scheduler through writeInstanceFact (guarded, M267 R3-S1) |
| `observed/instance/{id}/last_exit`, `/exit-reason` | crash-loop publish of beginCrashLoopWait (exitReasonChanges / exitReasonChange); exit-reason DELETE in the running-path publish |
| `observed/instance/{id}/restarts` | incrementRestartCountInStore → instanceFacts.writeGuarded |
| `observed/instance/{id}/status_reason` | statusReasonChange in the publishes; publishStatusReason → instanceFacts.writeGuarded ("waiting for volumes", "starting"); publishRefusalReason (M316) in the same CAS transaction as the pending state, when the refusal changes it; recordPendingWithReason (M379) likewise; clearResolvedStatusReason puts "running" back |
| `observed/instance/{id}/pull_status` | pull-backoff publish of recordImagePullFailure; DELETE clearPullStatusFromStore (guarded) or instanceFactWriter.deleteUnlessPlacedElsewhere (cleanup) |
| `observed/instance/{id}/secret-wait` | waiting-for-secrets publish of recordSecretDeliveryWait; DELETE clearSecretDeliveryWait (guarded) / clearLeftSecretDeliveryWait (cleanup) |
| `observed/instance/{id}/init/{step}/state`, `/reason`, `init_progress` | executeInitStep, executeInitializationSteps, publishInitProgress, clearInitProgress → instanceFacts.writeGuarded |
| `observed/instance/{id}/cpu`, `/memory`, `/oom_kills` | reportWorkloadTelemetry → instanceFactWriter.currentPlacement + instanceFactWriter.writeGuarded |
| `observed/node/{nodeID}/heartbeat` | WriteHeartbeat |
| `observed/node/{nodeID}/state` | PublishAliveState (creates `alive` only when missing), types.ConvertOldNodeState |

## Reverse Index (who calls this function?)

| Function | Called By |
|---|---|
| `findInstancesPlacedOnThisNode` | `executeReconciliationCycle` (agent) |
| `isInstanceMarkedForSkip` | `findInstancesPlacedOnThisNode` |
| `reconcileDesiredInstance` | `reconcileInstanceWithoutRunningContainer` (agent, M233; was executeReconciliationCycle) |
| `reconcileInstanceWithoutRunningContainer` | `executeReconciliationCycle` (agent, if instance not running) |
| `ensureImageAvailable` | `reconcileDesiredInstance` |
| `executeInitializationSteps` | `reconcileDesiredInstance` (if hasInitSteps) |
| `executeInitStep` | `executeInitializationSteps` (for each step, sequential) |
| `publishNetworkWait` | `executeInitializationSteps` (network not set up yet, M372) |
| `runConnectionProbe` | `executeInitStep` (if connection type) |
| `resolveConnectionAddress` | `runConnectionProbe` |
| `buildCCattlerResolver` | `resolveConnectionAddress` |
| `runInitCommand` | `executeInitStep` (if exec type) |
| `buildRuntimeSpecForInstance` | `reconcileDesiredInstance` |
| `startInstanceAndPublishState` | `reconcileDesiredInstance` |
| `publishInstanceStateToStore` | (keepUnresolvedIP → publishInstanceStateWithIPHandling, M278) `handleInstanceStartError`, `beginCrashLoopWait`, `recordSecretDeliveryWait`, pull paths; returns true when committed, and the status reason, last exit and secret-wait status follow only then (M267 R3-S2) |
| `publishInstanceStateWithIPHandling` | `publishInstanceStateToStore` (keepUnresolvedIP), `startInstanceAndPublishState` (clearUnresolvedIP: just started here, so no resolved IP deletes ip and allocation, M278), `publishRunningInstance` from `executeReconciliationCycle` (if running; clearUnresolvedIP while `uncommittedStartFacts[id]` exists, else keepUnresolvedIP, M278 R2.2) |
| `publishInstanceStateUnlessStopped` | `publishInstanceStateWithIPHandling`, `publishRefusalReason` (M316 2.4), `recordPendingWithReason` (M379; passes the states it may replace) (CAS on the state and on the scanned `placement/node/{self}/{id}` revision, node in the same transaction; never over another component's stopped, M241 2i.1, M267 D4, R2-1; state and node only when changed, no transaction when nothing differs, M266 D1) |
| `resolvePublishedContainerIP` | `publishInstanceStateWithIPHandling` (before any write, M267 3c.6) |
| `scanPlacementsForThisNode` | `executeReconciliationCycle`, `findInstancesPlacedOnThisNode` |
| `reconcileRunningInstance` | `executeReconciliationCycle` (if running) |
| `placementGuard` | `publishInstanceStateUnlessStopped`, `instanceFactWriter.writeGuarded`, `createInstanceCreatedAtOnce` (placement_guard.go; M267 R2-1, R3-S1, 3e) |
| `instanceFactWriter.writeGuarded` | every agent write of observed/instance/{id}/* outside a publish: `Agent.instanceFacts`, `ProbeScheduler.instanceFacts` (probe states, health, progress put and delete), `NodeReporter.instanceFacts` (telemetry); split into transactions of at most `maxInstanceFactChangesPerTransaction` (100); `preparePublishChangesWithHostPorts` (host ports beyond the publish's room, 3g R6-1); returns whether every chunk committed |
| `preparePublishChangesWithHostPorts` | `publishInstanceStateWithIPHandling` (M267 3g R6-1; `starting` first with marker, service, ip, allocation and readiness deleted, 3h R7-1, 3i R8-1; the final publish leaves out what that committed, 3j S1) |
| `instanceIdentityChanges` | `publishInstanceStateWithIPHandling` (marker, service, ip, allocation: put; without an IP deleted only under clearUnresolvedIP; M267 3i, M278) |
| `cleanupStaleUncommittedStartFacts` | `executeReconciliationCycle` (agent, after cleanupStaleCrashLoopBackoffs; M267 3g R6-4) |
| `dropNoOpChanges` | `publishInstanceStateWithIPHandling`, `instanceFactWriter.writeGuarded`, `instanceFactWriter.deleteUnlessPlacedElsewhere` (unchanged puts and missing deletes dropped, M266) |
| `instanceFactWriter.deleteUnlessPlacedElsewhere` | `teardownStaleInstance` (pull status), `releaseStaleInstanceNetwork` (allocation), pull-backoff sweep in `executeReconciliationCycle`, `clearLeftSecretDeliveryWait` (M267 3e) |
| `instanceFactWriter.currentPlacement` | `reportWorkloadTelemetry` (M267 3e) |
| `instanceFactWriter.readCurrentPlacement` | `currentPlacement`, `recordPendingWithReason` (M379) |
| `createInstanceCreatedAtOnce` | `publishInstanceStateToStore` (after a commit) |
| `exitReasonChanges` / `exitReasonChange` | `recordInstanceExit` / `recordInstanceStartFailure` (into the crash-loop publish, M267 3e) |
| `handleInstanceStartError` | `startInstanceAndPublishState` (runtime.Start error) |
| `replaceOutdatedContainer` | `reconcileRunningInstance` (M241 2e.1, M339) |
| `forgetOldIncarnationBackoff` | `reconcileInstanceWithoutRunningContainer` (exited / start-failed container that is outdated, M241 2f, M339) |
| `findOutdatedContainer` | `replaceOutdatedContainer`, `forgetOldIncarnationBackoff` |
| `isContainerOfEarlierIncarnation` | `findOutdatedContainer`, `removalIncarnation` (also adopts a recorded number that fell back) |
| `incarnationChange` | `recordStartedIncarnation`, `publishRunningInstance` (put, or delete for none) |
| `recordStartedIncarnation` | `startInstanceAndPublishState`, `handleInstanceStartError` |
| `detectConfigChange` | `executeReconciliationCycle` (if running) |
| `hasConfigChangedSinceStart` | `detectConfigChange`, `isExitedInstanceDueForRestart` (M233) |
| `cleanupUndesiredInstance` | `executeReconciliationCycle` (stale instances) |
| `cleanupStoppedStaleInstance` | `executeReconciliationCycle` (stale exited containers) |
| `teardownStaleInstance` | `cleanupUndesiredInstance`, `cleanupStoppedStaleInstance` (each passes its container stop; M267 S1) |
| `isInstanceMovedToAnotherNode` | `teardownStaleInstance` (first, before any removal; reads `placement/instance/{id}`, then `isControllerStopped`; M267 D2) |
| `isControllerStopped` | `isInstanceMovedToAnotherNode`, `isInstanceMarkedForSkip` (value "true"; M267 S3) |
| `publishRemovedInstanceState` | `teardownStaleInstance` (after the removal, with the placement revision `isInstanceMovedToAnotherNode` read; M267 D2, 3f P2) |
| `markMovedInstancePending` | `publishRemovedInstanceState` (moved; M267 D4) |
| `releaseStaleInstanceNetwork` | `teardownStaleInstance` (M267 B2) |
| `clearPullStatusFromStore` | `executeReconciliationCycle` (unplaced backoffs), `teardownStaleInstance` (not moved) |
| `prepareInstanceSecretMaterial` | `reconcileDesiredInstance` (before image pull) |
| `buildInstanceSecretMounts` | `reconcileDesiredInstance`, `materializeInitConfigFiles` |
| `sweepSecretMaterial` | `executeReconciliationCycle` (after stale cleanup) |
| `lookupInstanceImageFromStore` | `reconcileDesiredInstance` (M241) |
| `lookupServiceImageFromStore` | `lookupInstanceImageFromStore` (fallback) |
| `cleanupStaleImageFallbackLogs` | `executeReconciliationCycle` (agent, after cleanupStaleCrashLoopBackoffs) |
| `resolveImagePullCredentials` | `reconcileDesiredInstance` |
| `hasInitSteps` | `reconcileDesiredInstance` |
| `publishStatusReason` | `reconcileDesiredInstance` (multiple points) |
| `checkVolumeStartGate` | `reconcileDesiredInstance` (M316; after the config hash) |
| `refuseVolumeStart` | `checkVolumeStartGate`, `reconcileDesiredInstance` (mount path unresolved) |
| `ensureVolumesReadyForStart` | `reconcileDesiredInstance` (if declaredVolumes) |
| `warnRunningInstanceWithoutStorage` | `executeReconciliationCycle` running branch (no backend; once per instance, volumeWarningsChecked) |
| `cleanupStaleVolumeGateState` | `executeReconciliationCycle` (cleanup of volumeStartRefusals, volumeWarningsChecked) |
| `lookupServiceVolumeMountsFromStore` | `checkVolumeStartGate`, `warnRunningInstanceWithoutStorage`, `repairRunningInstanceVolumeFacts` (returns an error since M316; a read error is no longer "no volumes") |
| `ensureVolumesAttachedForInstance` | `ensureVolumesReadyForStart` (volume_attach.go; returns reason, error) |
| `ensureVolumeAttached` | `ensureVolumesAttachedForInstance` |
| `checkVolumesFree` | `areVolumesFreeBeforeSetup`, `ensureVolumesAttachedForInstance` |
| `exclusiveOwnershipReason` | `checkVolumesFree`, `ensureVolumeAttached` |
| `volumeHolderReason` | `exclusiveOwnershipReason`, `attachExclusiveVolumeForInstance` (provider's path, before the claim), `repairRunningVolumeFacts` |
| `readContainerMounts`, `invalidateContainerMounts` | holder, conflict and release checks; a reading is dropped at each cycle, start and stop. Not due after a slow scan: `errMountScanNotDue` (no older reading; callers wait, without a log or a new reason) |
| `scanForOwnership` → `scanContainerMounts`, `mountScanPace.finished` | `readContainerMounts`; `scanAgainForRelease` (`isStillMounted` → `isMountedInReading`, `isSharedPathMounted`, only when the reading does not say mounted, in a cycle that scanned already) |
| `scanContainerMounts` → `ContainerMounts` | `scanForOwnership`; `currentReadings` (grace periods: never paced, leaves the pace as it is) |
| `mountScanPace.due` / `allowNow` (`agent/mount_scan_pace.go`) | `readContainerMounts`, `attachExclusiveVolumeForInstance` / `removalOutcome`, teardown with exclusive volumes, `startInstanceAndPublishState` |
| `lookupStorageProvider` | ownership checks, `storageProviderForVolume` (a type read error is never taken as shared) |
| `reconcileVolumeConflicts` | `executeReconciliationCycle` (before the start loop) → `reconcileVolumeConflict` → `recordVolumeConflict`, `publishConflictReasons`, `clearConflictReasons` |
| `stopAndConfirm` | `removeForRestart`, `stopAheadOfStart` |
| `removeForRestart` → `ensureStopBegun`, `publishBeingStopped`, `stopAndConfirm`, `onRemoved` | `removeBeforeRestart`, `replaceOutdatedContainer`, `detectConfigChange`, `reconcileResourceChanges` (M381) |
| `ensureStopBegun` → `stopGracePeriod`, `go carryOutStop` (→ `runLifecycleHook`, `stopContainer`; writes its entry only) | `removeForRestart`, `stopAheadOfStart`, `stopInstanceWithGracePeriod` |
| `takeUpStop`, `awaitStops` | `stopInstanceWithGracePeriod`; `awaitStops` also `stopAheadOfStart`, `takeUpShortStops` |
| `preStopHookCommand` | `cleanupUndesiredInstance`, `replaceOutdatedContainer`, `detectConfigChange`, `reconcileResourceChanges` |
| `isBeingStopped` | `mayHaveContainer`, `recordMissingContainers`, `forgetUnlistedStops` (M381) |
| `mayHaveContainer` | `publishStoppedWithoutContainer`, `sweepVolumeRecord` |
| `instancesToKeep` | `executeReconciliationCycle` (the set its later sweeps leave alone) |
| `types.KillDeadlinePhrase` | `stopUnderWayError.Error`, `unconfirmedStopReason`, `types.BeingStoppedReason` (← `publishBeingStopped`) |
| `stoppingInstances` | `sweepNetworkLeftovers` (its judge answers unknown for them; a copy, read from any goroutine) |
| `removeBeforeRestart` → `removeForRestart` (→ `waitForPreviousContainer` → `publishRefusalReason` (pending) on failure) | `executeReconciliationCycle` (unconfirmed removal), `followRunningStop` |
| `stopInstanceWithGracePeriod` | `stopAndConfirm`, `cleanupUndesiredInstance`, `cleanupStoppedStaleInstance` (begins or takes up the stop; `errStopUnderWay` without a result, M381; `stopGracePeriod` → `usesExclusiveVolume`; `stopReadings` = mount report and volume records) |
| `deferredStopError`, `noteStopOutcome` | `stopAndConfirm`, `teardownStaleInstance` (deferred); `removalOutcome` (note) |
| `ClaimContainerOwner` → `ensureContainerOwnerID` (observed/node/{node}/container_owner) → `ContainerRuntime.ClaimOwner` → `lockOwner` | `cca agent` at start (held: exit), `executeReconciliationCycle` (first; error ends the cycle) |
| `ContainerRuntime.recoverOwnContainers` → `listContainers` (owner label), `reportUnownedContainers`, `inspectAll`, `ownInstance`, `trackRecovered`; returns the instances it could not establish | `List` (lists them as state unknown), `containerID` (untracked `Status`, `StopWithGracePeriod`, `ensureNoStoppedContainer` of `Start`) |
| `requireSupportedNerdctl` → `ContainerRuntime.CheckVersion` → `versionAtLeast` | `executeAgentCommand` (runtime container), `executeLiveContainerCommand` |
| `lockOwner` → `prepareLockDirectory`; `defaultOwnerLockDirectory` | `ContainerRuntime.ClaimOwner`; `NewContainerRuntime` |
| `reportUnreadableContainer` (state unknown), `clearResolvedStatusReason` (running; also a types.PendingReason, M379) → `hasUnreadableContainerReason` | `executeReconciliationCycle` |
| `establishedInstance` → `buildContainerName` | `findInstanceContainers` (Status, Stop), `readListedContainer` (List), `readContainerdMounts` |
| `containersUsing` (foreign as `container/NAMESPACE/NAME`, `ContainerMounts.DisplayName`), `otherUsers` | `volumeHolderReason`, `selectSuccession`, `unconfirmedStopReason`, conflict checks |
| `ContainerRuntime.ContainerMounts` → `listEveryNamespace` (→ `listContainers` own, `listNamespaces`, `listContainers` per namespace → `decodeContainerList`), `inspectAll` (per namespace `inspectNamespace` → `inspectBatch`, after a failure `listContainers` and one more batch; the rest `inspectNative` → `containerExists`), `mountsOfInspection` | agent mount readings |
| `ContainerdRuntime.ContainerMounts` → `readContainerdMounts` (→ `listNamespaces`, per namespace `readNamespaceMounts` → `listContainers`, `queryEachContainer(readOneContainerMounts)`, `unreadableWarnings.update`), `keepLeftoverUse`, `findForgotten` → `examineEach` → `judgeByMounts` (one reading per report; M374, NETWORK_GRAPH) | agent mount readings (read only, every namespace) |
| `Agent.exclusiveVolumePaths` (`volume_ownership.go`, set by `New` through `runtime.ExclusiveVolumeAware`) → `types.ReadVolumeRecords`, `lookupStorageProvider` | runtime's mount check of a leftover (M374) |
| `restoreExitReason` → `hasUnreadableContainerReason`, `describeCrashLoopWait` (also `beginCrashLoopWait`) | `isExitedInstanceDueForRestart` (back-off not over) |
| `readVolumeMounts` → `readContainerMounts`, `pathResolver.matchDirectory` (→ `resolve` → `ask` → `lookupPathIdentity`; `matchMounts` → `sharesDirectory`) | `volumeHolderReason`, `isStillMounted`, `selectSuccession`, `unconfirmedStopReason`, `reconcileVolumeConflicts`; `usesExclusiveVolume` calls `matchDirectory` → `mayMount` |
| `isSharedPathMounted` (text only) | `isLastAttachmentInUse` |
| `ContainerRuntime.containerStatus` → `inspectContainer` (exact ID line), `isListedAsCreated` (empty status only), `outOfMemoryReason` | `Status`, `List`, `removeExitedContainer` |
| `removeContainerConfirmed` → `containerExists` before stop (failure = `MarkStopNotAttempted`) and before rm, `confirmRemoval` | stops and removals (nerdctl) |
| `existingContainerID` → `containerExists` | nerdctl `Exec`, `ExecCapture` |
| `unansweredContainers` | `selectSuccession` |
| `ContainerRuntime.removeExitedContainer` → `containerStatus`; `ContainerdRuntime.removeExitedContainer` → `Status` → `statusOf` | `Start` (both); a state unknown (also an unknown process status) removes nothing; nor does `Status.Unended` (paused; containerd also created) (M374) |
| `removeUnstartedContainer` → `UnstartedRemover.RemoveUnstarted` (`ContainerdRuntime`), `invalidateContainerMounts` | `volumeHolderReason` |
| `decideImagePull`, `isImagePullDeferred`, `pullInstanceImage` | `ensureImageAvailable`, `isReplacementImageReady` |
| `publishRefusalReason` | `refuseVolumeStart`, `reportVolumeWait` (waiting: running/starting → pending) |
| `ContainerdRuntime.endTask` → `signalAndAwaitExit` | graceful signal, then SIGKILL; also after a failed graceful attempt |
| `forgetUnlistedStops` | `executeReconciliationCycle` (after `List`) |
| `isReplacementImageReady` | `replaceOutdatedContainer` (image before the stop) |
| `StopAllWorkloads` | `performAgentShutdownCleanup` (cmd/cca, after `Run` returned; holds KeepHeartbeats over it and Close) → one limit of 80 s: `planStopsAhead` (`List`, `readMountsAhead`, `planAgentStop`, beside the next two) → `withdrawFromService` (`agent/service_withdrawal.go`, 5 s: `ScanPlacementsForNode`, `endpointedInstances`, `endpointedFirst` → `recordPendingConcurrently` (50 workers, `recordPendingWithReason` per instance) beside `awaitEndpointRemoval` + 4 s, returns after both) → `removeNodeNetwork` (data plane and VXLAN Cleanup, waited for 5 s) → `stopInParallel` (M379 D2, D4) → `removeContainerEgress` (`List`; with no container left `EgressKeeper.Remove`, M376 D7) |
| `recordPendingWithReason` | `recordPendingConcurrently` |
| `recordPendingConcurrently` | `withdrawFromService`, `recordMissingContainers` (first pass 50 workers, later ones 1), `retryFailedRecords`; returns the failed IDs |
| `retryFailedRecords` | `recordMissingContainers` (first pass only) |
| `isEndedContainer` | `recordMissingContainers` |
| `recordMissingContainers` | `executeReconciliationCycle` |
| `decideExclusiveAttach` | `ensureVolumeAttached` (M326 table with the claim and `detaching`) |
| `restoreMissingVolumeFacts` | `ensureVolumeAttached` (attached here), `repairRunningVolumeFacts` |
| `repairRunningInstanceVolumeFacts` | `executeReconciliationCycle` running branch (once per instance per process; takes the cycleView) |
| `repairRunningVolumeFacts` | `repairRunningInstanceVolumeFacts` |
| `isReclaimableByRunningInstance` | `repairRunningVolumeFacts` (M326 decision 9) |
| `attachSharedVolumeForInstance` | `ensureVolumesAttachedForInstance` (provider supports shared attach) |
| `attachExclusiveVolumeForInstance` | `ensureVolumeAttached` (decision attach or claim), `repairRunningVolumeFacts` (reclaim): one Transaction with the record-wide compare and placementGuard |
| `attachAtProvider`, `providerHoldsVolumeHere`, `undoProviderAttach` | `attachExclusiveVolumeForInstance` (M326 decision 3; the hand-over from detaching uses the last two) |
| `newCycleView`, `cycleView.isPlaced`, `cycleView.hasContainer` | `executeReconciliationCycle` builds the view (placement result + runtime list of the cycle); the release, sweep and reclaim functions read it |
| `planVolumeReleases` | `teardownStaleInstance` (volume step A) |
| `releaseOrHandOverVolume` | `planVolumeReleases` (release Transaction or hand-over) |
| `selectSuccession`, `consumersOf`, `hasUnresolvedOwner` | `releaseOrHandOverVolume` |
| `isLeftForSweep` | `sweepVolumeRecord` |
| `areVolumesFreeBeforeSetup` | `reconcileDesiredInstance` (before init steps) |
| `handOverVolume` | `releaseOrHandOverVolume` (hand-over Transaction) |
| `finishVolumeReleases` | `teardownStaleInstance` (volume step B, after the removal) |
| `finishExclusiveRelease` | `finishVolumeReleases`, `sweepVolumeRecord` (fresh read, provider detach, finalize Transaction; a refused finalize stays pending) |
| `deleteSharedAttachment` | `finishVolumeReleases`, `sweepVolumeRecord` |
| `finishPendingVolumeReleases` | `executeReconciliationCycle` (after the stale loop; volume_sweep.go) |
| `sweepVolumeRecord` | `finishPendingVolumeReleases` |
| `isVolumeSweepDue`, `releasedThisCycle` | `finishPendingVolumeReleases`, `sweepVolumeRecord` |
| `markReleasePending`, `clearReleasePending` | the release functions and the sweep (pendingVolumeReleases) |
| `types.BuildVolumeReleaseTransaction`, `types.BuildVolumeHandOverTransaction`, `types.BuildVolumeReleaseFinalizeTransaction` | `releaseOrHandOverVolume`, `handOverVolume`, `finishExclusiveRelease` |
| `types.ReadVolumeRecords`, `types.ExclusiveVolumeRecord.AttachmentInstancesOnNode` | `planVolumeReleases`, `finishPendingVolumeReleases`, `sweepVolumeRecord` |
| `types.WriteObservedVolume` | tests only: it lives in `types/volumetest` (M326 task 5.1); no production caller |
| `resolveVolumeMountsForSpec` | `reconcileDesiredInstance` (after buildRuntimeSpec; returns an error since M316) |
| `lookupVolumeHostMountPath` | `resolveVolumeMountsForSpec` |
| `runSingleController` | `Runner.Run` (goroutine per controller) |
| `runControllerLoop` | `runSingleController` |
| `setupControllerWatches` | `runControllerLoop` |
| `runReconcileSelectLoop` | `runControllerLoop` |
| `executeReconciliationCycle` (server) | `runControllerLoop` (initial), `runReconcileSelectLoop` (on trigger) |
| `attemptSingleReconciliation` | `executeReconciliationCycle` (server, up to 5 retries) |

## Store Key Data Flow (controller writes → agent reads)

Shows which controller writes a key that the agent later reads. This is the
implicit coupling between server-side controllers and node agents.

| Key Pattern | Written By (Controller) | Read By (Agent) |
|---|---|---|
| `placement/node/{nodeID}/{id}` | **Scheduler**.Reconcile | `findInstancesPlacedOnThisNode` |
| `derived/instance/{id}/incarnation` | **InstanceController**.Reconcile (re-creation, M339) | `readRecordedIncarnation` |
| `placement/instance/{id}` | **Scheduler**.Reconcile | (not directly, but placement/node is the agent view) |
| `observed/instance/{id}/state` | **InstanceController**.Reconcile (→ pending) | `findInstancesPlacedOnThisNode` (skip if stopped/failed) |
| `observed/instance/{id}/service` | **InstanceController**.Reconcile | `findInstancesPlacedOnThisNode` (get service name) |
| `derived/instance/{id}/node_failure` | **NodeFailureController**.Reconcile | `isInstanceMarkedForSkip` |
| `derived/instance/{id}/controller_stopped` | **FailureController**.Reconcile | `isInstanceMarkedForSkip` |
| `derived/node/{nodeID}/drain/evict/{id}` | **DrainController**.Reconcile (deleted by it once the node is `alive`, M368) | `findInstancesPlacedOnThisNode` (skip if drain) |
| `derived/instance/{id}/init_phase` | **InitController**.Reconcile | `readCurrentInitPhase` |
| `desired/service/{name}/*` | User via `cca apply` | multiple agent functions |
| `desired/connection/{name}` | User via `cca apply` | `runConnectionProbe` |

### Data flow chain (fresh deploy)
```
User (cca apply)
  → desired/service/{name}/* written
    → InstanceController reads desired/, writes observed/instance/{id}/state=pending
      → Scheduler reads observed/instance/, writes placement/node/{nodeID}/{id}
        → Agent reads placement/node/, starts reconcile
          → Agent reads observed/instance/{id}/service to find service name
          → Agent reads desired/service/{name}/init/* for init steps
          → Agent reads desired/connection/{name} for connection probes
          → Agent writes observed/instance/{id}/state=running when done
```

## Store Write Rate Limiter (store/write_rate_limiter.go)

Defense-in-depth: global token-bucket rate limiter on `EtcdStore.Put()`,
`Delete()`, `PutWithLease()`, and `Transaction()`. Protects etcd from
write floods caused by controller bugs, runaway reconciliation, or
compromised agents.

```
EtcdStore.Put / Delete / PutWithLease / Transaction
├── checkClosed
├── Transaction with onSuccess and onFailure both empty (compare-only, a visibility
│   lookup, M296 D10) → skips the limiter; any put or delete in either branch is charged
├── writeLimiter.allowWrite()        ← token bucket check
│   ├── refill tokens (elapsed × ratePerSecond, capped at burstSize)
│   ├── if tokens < 1 → ErrWriteRateLimited, log periodically
│   └── consume 1 token → proceed
└── (actual etcd operation)
```

| Parameter | Default | Rationale |
|---|---|---|
| `defaultWriteRatePerSecond` | 500 | Sustained write budget, well above normal (~50-100 writes/s) |
| `defaultWriteBurstSize` | 1000 | Absorbs reconciliation bursts without throttling normal operation |
| `writeRateLimitLogInterval` | 10s | Avoids journal flooding when limiter is actively dropping |

## Memory Store Transactions and Watch Replay (store/memory.go)

The test and single-process store follows etcd where a write loop could hide (M266 D3, M298 D4):

```
MemoryStore.Put(key, value)                                   :194   [dataMutex]
├── value unchanged → return the stored revision, no event (as EtcdStore.Put)
└── applyPut → releaseDataLockAndDeliver([event])
MemoryStore.Delete(key)                                       :251   [dataMutex] → releaseDataLockAndDeliver([event])
MemoryStore.Transaction(compares, onSuccess, onFailure)       :448
├── checkTransactionOperationCount (store/store.go:210): compares + ops > 128 → ErrTransactionTooLarge
├── [dataMutex] transactionWouldMutateState: any put (unchanged too), a delete of an existing key
├── executeTransactionOperations → applyPut per put: new mod revision, same create revision, put event
└── releaseDataLockAndDeliver(events)
releaseDataLockAndDeliver(events)                             :622   (M304 2.10: events in revision order)
├── take eventMutex, then release dataMutex   lock order: dataMutex → eventMutex, never the reverse
└── broadcastEventLocked per event                            :633   history append → deliverWatchEvent per watcher
    └── watcher still owes the marker → ensureOverflowMarkerRetryLocked :669 (starts the loop if not running)
retryOwedOverflowMarkers                                      :681   [goroutine, one per store, M305 D1]
└── every overflowMarkerRetryInterval (100 ms, :665), waiting without a lock:
    sendOwedOverflowMarkersOnce                               :695   [eventMutex only, one non-blocking pass]
    ├── store closed → no send (Close already closed the channels under eventMutex)
    ├── per watcher owing a marker: sendOwedOverflowMarker (store/watch_delivery.go:35) → sent clears it
    └── nothing owed → overflowMarkerRetryRunning = false, loop exits (the next drop starts a new one)
MemoryStore.Watch(ctx, key, opts)                             :365   [under eventMutex]
├── channel of watchChannelBufferSize (WatchChannelCapacity = 256, store/watch_delivery.go:10)
├── StartRevision older than eventHistory → EventCompacted, channel closed
├── queueWatchReplay(eventChannel, history, key, prefix)      :406
│   ├── matching events ≤ cap(eventChannel) → all of them, in order
│   └── more → one EventOverflow, no replay event (in the channel before Watch returns)
└── register the watcher; live events via broadcastEventLocked → deliverWatchEvent
removeWatcher :433 [eventMutex]; Close :589 [closeMutex → eventMutex]
GrantLease :557 → 0 (no leases, M304 D7); PutWithLease :563 lease ≠ 0 and RenewLease :572 →
    ungrantedMemoryLeaseError :583; RevokeLease :578 no-op
SetWatchChannelBufferSize(n)                                  :170   n < 1 → 1 (minimumWatchChannelBufferSize)
```

## etcd Store Watch Forwarder (store/etcd.go)

```
EtcdStore.Watch(ctx, key, opts)                               :312
├── channel of WatchChannelCapacity (256, store/watch_delivery.go:10; M305 D2)
├── clientv3 Watch(prefixed key, WithPrefix?, WithPrevKV, WithRev(StartRevision)?)
└── go forwardEtcdWatchEvents                                 :339   [one goroutine per watch, the only sender]
    └── loop: select (M305 D1)
        ├── next clientv3 response (closed → return, channel closed)
        │   └── forwardEtcdWatchResponse                      :366
        │       ├── CompactRevision > 0 → EventCompacted (blocking send) → return
        │       ├── Canceled → return
        │       └── per event: eventFromEtcdEvent :391 → deliverWatchEvent (store/watch_delivery.go:43)
        └── marker owed → send EventOverflow (a nil channel otherwise) → owed cleared, the gap is closed
```

## API Watch Multiplexer (api/watch_multiplexer.go, M310 D1/D2)

One store watch per prefix, shared by the cluster-scope `/api/watch` and `/api/events/stream` subscribers of one API
replica. Lock order everywhere: `multiplexer.mutex` → `shared.mutex`.
```
WatchMultiplexer.Subscribe(ctx, prefix)                       :42   [multiplexer.mutex]
├── no registered watcher → createSharedWatcher(prefix)       :139  store Watch (Prefix) → go runSharedWatcher :92
├── channel of store.WatchChannelCapacity (256) → shared.addSubscriber :177 (ID, laggedSignal)
└── go: awaitSubscriptionEnd(ctx, channel, laggedSignal)      :116
        ctx done → return; laggedSignal closed → one EventOverflow (blocking send, also on ctx), then wait for ctx
        → removeSubscription :72 → removeSubscriber; last one → stop + unregisterSharedWatcherLocked :84
          (deletes the prefix entry only while the map still holds this watcher) → close(channel)
runSharedWatcher :92 → fanOutEvents :258 → retireSharedWatcher :101
fanOutEvents: per store event [shared.mutex read]
├── EventOverflow / EventCompacted, or the store channel closes → return
└── per subscriber not ended: offerEvent :234 (non-blocking); full → endSubscription :246 (ended, close
    laggedSignal; never offered another event), Info "watch subscriber fell behind, ending its stream"
retireSharedWatcher: [multiplexer.mutex] unregisterSharedWatcherLocked → endEverySubscription :202 [shared.mutex]
    → unlock → stop (cancel the store watch); Info "shared watch ended, ending its subscribers' streams"
Senders: the fan-out goroutine until laggedSignal closes, the subscriber goroutine after; it closes the channel only
after its own send returned.
Consumers: streamWatchEventsAsSSE (api/fact_stream_sse.go:57; AUTHZ_GRAPH.md) ends the stream on the marker.
Tests: api/TestWatchMultiplexer* (watch_multiplexer_lagging_test.go, watch_multiplexer_retirement_test.go).
```

## Watch consumers

Every production point that acquires a store watch, directly or through a helper returning `<-chan store.Event`
(M305 D6). The authority is the inventory in `store/watch_consumer_inventory_test.go`
(`TestEveryProductionWatchConsumerIsClassified`), which fails when a row is missing or extra, or differs in
classification, tests or owner. Line numbers and the overflow response are kept by the graph update rule. How each kind
reacts to `EventOverflow`: the `StateStore.Watch` comment (store/store.go) and Flow 39.

| Acquisition point | Classification | Overflow response | Behavioural test | Owner |
|---|---|---|---|---|
| `agent/agent.go:Agent.runWatchLoop:375` | trigger-only | runs a cycle that scans its placements, keeps the watch | `agent/TestAgentRunsFullCycleOnEveryOverflowMarker` | M305 |
| `agent/gate_key_syncer.go:GateKeySyncer.watchGateTLSFacts:276` | trigger-only | `forwardGateTLSEvents` signals a full key sync, keeps the watches | `agent/TestGateKeySyncerSyncsOnOverflowMarker` | M305 |
| `controllers/runner.go:Runner.setupControllerWatches:313` | trigger-only | `forwardWatchEvents` marks the delta buffer overflowed, wakes a full cycle | `controllers/TestRunnerRunsFullCycleOnEveryOverflowMarker` | M305 |
| `security/envelope_codec.go:KeyringEnvelopeCodec.RunKeyringWatch:173` | trigger-only | refreshes the keyring from the store | `security/TestKeyringWatchRefreshesOnOverflowMarker` | M305 |
| `controllers/event_projector.go:EventProjector.watchPrefixWithReconnect:99` | incremental | cancels the watch, rescans and rewatches | `controllers/TestEventProjectorResyncsWhenReplayOverflows` | M298 |
| `tenant/team_fact_stream.go:OpenTeamFactStream:82` | incremental | the team stream ends with the close frame "events may have been missed; reconnect" | `api/TestTeamWatchEndsWhenEventsAreMissed`, `api/TestTeamWatchEndsWhenReplayOverflows`, `api/TestTeamWatchEndsOnIdleStoreAfterMissedEvents` | M296/M298 |
| `api/server.go:Server.handleAuditFollow:1371` | API stream | ends the stream with the close frame (`streamWatchEventsAsSSE`, api/fact_stream_sse.go) | `api/TestAuditFollowEndsOnIdleStoreAfterMissedEvents` | M310 |
| `api/server.go:Server.handleEventStream:1539` | API stream | ends the stream with the close frame (`streamWatchEventsAsSSE`) | `api/TestEventStreamEndsOnIdleStoreAfterMissedEvents` | M310 |
| `api/server.go:Server.handleWatch:851` | API stream | cluster scope: ends the stream with the close frame (`streamWatchEventsAsSSE`); the team watch is `OpenTeamFactStream`'s row | `api/TestClusterWatchEndsOnIdleStoreAfterMissedEvents` | M310 |
| `api/watch_multiplexer.go:WatchMultiplexer.createSharedWatcher:142` | API stream | ends the lagging subscriber (one `EventOverflow`, then nothing); retires on a store gap (`retireSharedWatcher`) | `api/TestClusterWatchLaggingReaderDoesNotAffectOthers`, `api/TestClusterWatchesRecoverWhenTheSharedWatchEnds` | M310 |
| `api/server.go:Server.openWatchStream:895` | pass-through | hands the watch to `handleWatch` | — | — |
| `api/watch_multiplexer.go:WatchMultiplexer.Subscribe:42` | pass-through | hands a subscriber channel on | — | — |
| `security/envelope_codec.go:KeyringEnvelopeCodec.subscribeKeyringWatch:217` | pass-through | hands the watch to `RunKeyringWatch` | — | — |
| `security/authorized_store.go:AuthorizedStore.Watch:186` | pass-through | store wrapper | — | — |
| `chaos/partitioned_store.go:PartitionedStore.Watch:126` | pass-through | store wrapper | — | — |
| `store/memory.go:MemoryStore.Watch:365` | pass-through | store implementation | — | — |
| `store/etcd.go:EtcdStore.Watch:312` | pass-through | store implementation | — | — |

## Error Propagation Paths

Shows how errors propagate through the agent call chain. Critical for debugging
why deployment isn't converging: find where the error is generated, trace up to
see what happens (BAIL = stops instance startup, BACKOFF = retries later,
LOG = swallowed and continues).

### reconcileDesiredInstance error paths
```
reconcileDesiredInstance
├── lookupInstanceImageFromStore → returns "" (no recorded image and no service image, or the recorded image cannot be read: M241 B5)
│   └── BAIL: silent return (no image yet, controller hasn't written it)
│
├── ensureImageAvailable → returns false
│   ├── pull policy check → LOG error, return false
│   ├── PullImage fails → recordImagePullFailure (BACKOFF 10s–5min), return false
│   └── BAIL: skips this instance, next reconcile retries
│
├── executeInitializationSteps → returns false
│   ├── executeInitStep fails:
│   │   ├── runConnectionProbe → error
│   │   │   ├── resolveConnectionAddress → DNS lookup failed
│   │   │   │   └── BACKOFF: increment attempt, schedule retry (10s–5min)
│   │   │   └── DialContext → TCP dial failed
│   │   │       └── BACKOFF: increment attempt, schedule retry (10s–5min)
│   │   ├── runInitCommand → error
│   │   │   └── BACKOFF: increment attempt, schedule retry (10s–5min)
│   │   └── max retries exceeded
│   │       └── PERMANENT FAIL: writes InitStepFailed, returns false
│   └── BAIL: revokes secret token, skips startup
│
├── ensureVolumesReadyForStart → returns false
│   └── BAIL: revokes secret token, skips startup
│
└── startInstanceAndPublishState
    └── runtime.Start → error → handleInstanceStartError
        ├── waitsForPreviousContainer: not removed → waitForPreviousContainer (unconfirmed removal); not looked up → publishRefusalReason
        ├── StartError.ProcessFailed → recordInstanceStartFailure (crash-loop-backoff in place, M238)
        └── otherwise → BAIL: publishes state=failed, returns
```

### executeReconciliationCycle error paths (running instances)
```
executeReconciliationCycle (for running instance)
├── detectConfigChange → changed
│   └── ACTION: stop instance, restart via reconcileDesiredInstance
│
├── reconcileResourceChanges → error
│   └── LOG: continues (non-fatal)
│
├── observeInstanceState → exited (between List and Status)
│   └── publishInstanceStateToStore(starting), never failed (M238 D4)
│       └── next reconcile: reconcileInstanceWithoutRunningContainer records the exit (Flow 33)
│
└── cleanupUndesiredInstance → error
    └── LOG: continues (best-effort cleanup)
```

## Implicit Ordering Constraints

These are ordering dependencies that are NOT enforced by explicit code, but
are required for convergence. The agent sort (`no-init-step services first`)
is the only enforcement mechanism.

### 1. Infrastructure-before-dependents (sort order)
```
Agent sort: services WITHOUT init steps start FIRST
  → metadata-db (no init steps) starts → gets IP → DNS registers it
  → redis (no init steps) starts → gets IP → DNS registers it
  → THEN worker (has init steps: connection:airflow-db) tries probe
    → needs metadata-db to be running and DNS-resolvable
```
**Why it matters:** If the sort were reversed, workers would try connection
probes before metadata-db exists, hitting backoff loops unnecessarily.

**Where enforced:** `executeReconciliationCycle` sorts `desired` slice at
agent/agent.go — `sort.SliceStable` with `hasInitSteps(a) && !hasInitSteps(b)`.

### 2. DNS registration before connection probes
```
Container starts → runtime.Start returns IP
  → publishInstanceStateToStore(running) writes observed/instance/{id}/ip
  → StatefulDNSController reads observed/instance/{id}/ip
  → StatefulDNSController writes network/dns/instance/{id} record (ordinal-based)
  → HostnameDNSController reads observed/instance/{id}/{ip,service,state}
  → HostnameDNSController writes network/dns/hostname/{hostname} = IP
  → DNS server resolves VIP first, falls back to hostname lookup
  → DNS forwarder serves the record
  → Connection probe on ANOTHER node can now resolve the hostname
```
**Latency:** This chain crosses two reconcile cycles (agent → controller → DNS).
Connection probes may fail during this window even if the target service is
running. The backoff retry handles this naturally.

### 3. InstanceController before Scheduler before Agent
```
InstanceController must write observed/instance/{id}/state=pending
  BEFORE Scheduler can see and place the instance
    BEFORE Agent can see it in placement/node/{nodeID}/
```
**Where enforced:** Controller watch prefixes. Scheduler watches
`observed/instance/`, Agent watches `placement/node/{nodeID}/`. Each reacts
only to keys written by the previous stage.

### 4. Image pull before init steps before start
```
ensureImageAvailable MUST succeed
  BEFORE executeInitializationSteps can run
    BEFORE startInstanceAndPublishState can run
```
**Where enforced:** Sequential returns in `reconcileDesiredInstance` —
each step returns false/nil to BAIL before the next step runs.

## Known Bug: DNS Resolver Fallback (FIXED in M150)

`resolveConnectionAddress()` at agent/init.go now resolves hostnames
explicitly via `LookupHost` using `buildCCattlerResolver()` before dialing,
bypassing Go's `net.Dialer.Resolver` which CGo can silently override with
system DNS (127.0.0.1:53).

Previous behavior: `net.Dialer{Resolver: buildCCattlerResolver()}` passed
the resolver to Go's dialer, but CGo-linked binaries ignore `PreferGo: true`
and use the system resolver instead.

## Data Plane Side (agent/dataplane.go, network/*_dataplane.go)

### DataPlaneReconciler.Reconcile → called by executeNetworkPass (dataPlaneLoop, every 1s)
```
DataPlaneReconciler.Reconcile
├── identifyStaleNodes → network.StaleNodes   [once per build, for VIPs and routes, M356]
├── buildServiceVIPConfigs
│   ├── store.Scan(derived/vip/)              [VIP allocations]
│   ├── store.Scan(desired/service/*/ports)   [exposed ports]
│   ├── store.Scan(desired/service/*/expose/)
│   ├── resolveServiceBackends               [for each service, skips stale nodes]
│   │   ├── scanServiceEndpoints → store.Scan(endpoint/service/{svc}/)
│   │   ├── readInstanceNodes                [once per instance and cycle]
│   │   │   └── network.ObservedInstanceNodes → store.ScanPrefixesAtOneRevision(observed/instance/{id}/node ...)
│   │   ├── resolveLocalBackend              [if instance on this node]
│   │   │   └── resolveHostPort
│   │   │       └── store.Get(observed/instance/{id}/host_port/{port})
│   │   └── resolveRemoteBackend             [if instance on another node]
│   │       └── store.Get(observed/node/{nodeID}/address)
│   └── → []ServiceVIPConfig
│
├── DataPlaneProvider.ReconcileVIPDataPlane(serviceConfigs)
│   [dispatches to one of: nftables, iptables, eBPF, simulator]
│
└── reconcileRoutes                          [builds and programs the routes]
    ├── buildRouteDataPlaneConfigs
    │   ├── store.Scan(desired/route/)
    │   ├── store.Scan(derived/route/)
    │   ├── parseRouteFactsForDataPlane
    │   ├── withoutStaleBackends                  [M356; only with a stale node]
    │   │   ├── scanServiceEndpoints → store.Scan(endpoint/service/{svc}/)
    │   │   └── readInstanceNodes (cycle's reading); shared with a live instance or unknown → stays
    │   ├── buildRouteConfigFromEntry
    │   │   └── parseBackendAddressList
    │   └── → []RouteDataPlaneConfig
    │
    └── DataPlaneProvider.ReconcileRouteDataPlane(routeConfigs)
```

### Agent startup: registerAgentNode (node capacity)
```
registerAgentNode(ctx, factStore, nodeID)            [cmd/cca/command_agent.go]
├── agent.DetectNodeCapacity()                       [agent/capacity.go]
│   ├── runtime.NumCPU() × 1000 → CPU millicores
│   ├── parseMemTotalMiB(/proc/meminfo)
│   ├── allocatableMemoryMiB(total)                  [total − max(768Mi, total/10)]
│   └── no /proc/meminfo → simulated 4000m / 8192Mi (logged as such)
└── types.WriteNode(capacity = available = detected)
```
run/demo modes keep registerLocalNode (simulated capacity).

### Agent startup: initializeDataPlaneIfSupported
```
initializeDataPlaneIfSupported
├── DataPlaneInitializer.Initialize           [if provider supports it]
│   ├── eBPF: loadEbpfPrograms, extractTCPrograms, ensurePinDirectory,
│   │         extractAndPinMaps, attachCgroupPrograms, scanExistingServiceIDs
│   └── iptables/nftables: no-op (don't implement DataPlaneInitializer)
│
└── DataPlaneNodeRegistrar.RegisterNode       [if provider supports it]
    └── eBPF: program node map, attach TC to bridge
```

### NftablesDataPlane.ReconcileVIPDataPlane → the nftables path
```
NftablesDataPlane.ReconcileVIPDataPlane(serviceConfigs)
├── ensureDummyInterface                      [creates cca-vip0 dummy]
│   └── ip link add cca-vip0 type dummy
│   └── ip link set cca-vip0 up
│
├── FOR EACH service VIP:
│   ├── ensureVIPAddress(virtualIP)
│   │   └── ip addr add {vip}/32 dev cca-vip0
│   └── track active VIPs
│
├── removeStaleVIPAddresses(desiredAddresses)
│   └── ip addr del {stale_vip}/32 dev cca-vip0
│
├── buildDesiredRuleset
│   ├── buildRouteChains                          [sticky gate chains, before the dispatch map]
│   ├── buildTable
│   │   └── writeServiceChains → randomDNATRules  [one rule per instance, no map]
│   └── replacementText                           [prerouting, output, masquerade, cca0→etcd 2379-2380 drop,
│                                                  chains, verdict map]
│
└── applyDesiredRuleset
    ├── updateText → nft -f                       [later passes: table and map kept, one transaction]
    └── replacement → nft -f                      [first pass, or the update refused]
```

### IptablesDataPlane.ReconcileVIPDataPlane → the iptables path
```
IptablesDataPlane.ReconcileVIPDataPlane(serviceConfigs)
├── ensureDummyInterface                      [creates cca-vip0 dummy]
├── ensureGlobalChainAndJumpRules
│   └── FOR EACH sharedIptablesRules → ensureIptablesRule  [every pass; adds only what a check says is missing]
│       ├── main chain, PREROUTING and OUTPUT jumps, masquerade
│       └── INPUT: LOG --limit 1/min ("cca:etcd-blocked:") and DROP for cca0 → etcd 2379/2380
│
├── FOR EACH service VIP:
│   ├── ensureVIPAddress(virtualIP)
│   ├── hashedFirewallName → CCA-S-{hash of the service name}
│   ├── reconcileServiceChain                 [DNAT rules per backend]
│   └── ensureJumpFromMainToService           [CCA_SERVICES → chain]
│
├── removeLegacyChains                        [CCA_SVC_* jumped to from CCA_SERVICES]
│
├── removeStaleChains(activeServiceChains, desired)
│   ├── removeJumpRuleFromMainChain           [exact jump target]
│   └── flushAndDeleteChain
│
└── removeStaleVIPAddresses(desiredAddresses)
    └── removeVIPAddressFromInterface
```

### EbpfDataPlane.ReconcileVIPDataPlane → the eBPF path
```
EbpfDataPlane.ReconcileVIPDataPlane(serviceConfigs)
├── buildDesiredVIPState(serviceConfigs)
│   ├── buildServiceEntries
│   └── assignOrLookupServiceID
│
├── applyDesiredServiceEntries                [update BPF service map]
├── applyDesiredBackendEntries                [update BPF backend map]
├── removeStaleServiceEntries                 [delete old entries]
└── removeStaleBackendEntries                 [delete old entries]
```

### Known Bug: VIP dummy interface name collision (FIXED in M150)

`vipDummyInterface` was `"cca0"` in network/iptables_dataplane.go, same
name as `cniBridgeName` in runtime/containerd.go. Data plane creates dummy
first (agent startup), then CNI bridge plugin fails with:
`"cca0" already exists but is not a bridge`.

Fix: renamed to `"cca-vip0"`. CNI bridge stays `"cca0"`.

## VXLAN Overlay Side (agent/vxlan.go)

### VXLANReconciler.Reconcile → called by executeNetworkPass (dataPlaneLoop, every 1s)
```
VXLANReconciler.Reconcile
├── ensureVXLANInterfaceExists                [one-shot, guarded by `initialized` flag]
│   ├── interfaceAlreadyExists("cca-vxlan0")  [exists → ensureInterfaceUpWithMTU, not trusted as complete]
│   ├── detectPhysicalInterfaceForAddress
│   ├── deriveVXLANMACAddress(nodeID)
│   ├── executeVXLANCreate                    [ip link add cca-vxlan0 type vxlan]
│   ├── executeIPLinkSetAddress               [set MAC]
│   ├── executeIPLinkSetMTU(1450)
│   └── executeIPLinkSetUp("cca-vxlan0")
│
├── interfaceAlreadyExists                    [every pass; missing → initialized=false, recreate next pass]
├── ensureCorrectMACAddress                   [every pass — fixes drift from agent restart races]
│   ├── readInterfaceMACAddress("cca-vxlan0")
│   ├── deriveVXLANMACAddress(nodeID)
│   └── executeIPLinkSetAddress               [only if mismatch]
├── ensureInterfaceUpWithMTU                  [every pass — a stopped agent can leave cca-vxlan0 down]
│   ├── net.InterfaceByName → vxlanInterfaceRepairs(flags, mtu)
│   ├── executeIPLinkSetMTU(1450)             [only if MTU differs]
│   └── executeIPLinkSetUp                    [only if not up]
│
├── ensureTunnelSetUp                         [every pass, M375; vxlan_address.go]
│   ├── runtime.EnsureContainerNetwork        [nerdctl, until it succeeded once; a left address is removed
│   │                                          only when the network is missing]
│   └── ensureTunnelAddress                   [{subnet}.0/32: add when missing, then remove other IPv4]
│
├── discoverPeerNodes
│   ├── store.Scan(observed/node/*/address)
│   ├── store.Scan(observed/node/*/subnet)
│   ├── buildNodeAddressMap
│   └── buildNodeSubnetMap
│
├── programPeerRoutes                         [each IPv4 peer; others skipped]
│   ├── bridge fdb append                     [VTEP → peer address]
│   └── ip route replace                      [peer subnet → vxlan0; also when the address failed]
│
└── removeStaleRoutes                         [for peers that disappeared]
    ├── ip route delete
    └── bridge fdb del
```

### VXLANReconciler.EnsureSubnetPublished → agent startup (AwaitSubnet, then Agent.Run)
```
EnsureSubnetPublished
└── allocateNextFreeSubnet
    ├── publishedSubnet                       [only a missing or empty key allocates]
    └── (scan, pick, CAS transaction)
```

## DNS Side (network/dns.go, network/dns_forwarder.go)

### DNSServer (control plane, port 15353)
```
DNSServer.Start(ctx)
├── net.ListenUDP("udp", listenAddress)
└── FOR EACH incoming packet:
    ├── isDNSQueryMessage                     [too short or marked as an answer → drop]
    ├── limiter.acquire(client)               [over a limit → drop]
    └── goroutine: handleDNSQuery (3s context) → limiter.release
        ├── parseDNSQuestion
        ├── StoreBackedResolver.ResolveVIP / ResolveHostname
        └── buildDNSARecordResponse | sendNXDomainResponse | sendEmptyResponse → sendDNSReply
```

### DNSForwarder (agent side, per-node, port 53)
```
DNSForwarder.Start(ctx)
├── net.ListenUDP("udp", listenAddress)
└── FOR EACH incoming packet: serveDNSPacket  [too short or marked as an answer → drop]
    ├── parseDNSQuestion
    ├── dnsCache.get(cacheKey)                [hit → relayDNSResponse]
    └── forwardUncachedQuery
        ├── limiter.acquire(client)           [per upstream; over a limit → drop]
        ├── dnsPendingQueries.join            [one upstream query per question]
        └── goroutine: runSharedQuery
            ├── askUpstream → forwardToUpstream   [*.cca.local → control plane :15353, else host DNS]
            │   └── exchangeWithResend        [same packet again after 1s; 3s limit]
            ├── dnsCache.put
            └── answerWaitingClients, or dnsPendingQueries.expire (later clients get a new query)
```

### ParseSystemResolvers — called at agent startup
```
ParseSystemResolvers(resolvConfPath, excludeAddress)
└── reads /etc/resolv.conf, returns first nameserver != excludeAddress
```

## Network Provider Side (network/network.go)

### NetworkProvider interface
```
NetworkProvider
├── AllocateIP(ctx, nodeID, instanceID) → IP
│   [called by buildRuntimeSpecForInstance]
├── ReleaseIP(ctx, nodeID, instanceID)
│   [called by cleanupUndesiredInstance]
└── NodeSubnet(nodeID) → CIDR
    [called by VXLANReconciler, DataPlaneReconciler]
```

### EndpointController (controllers/endpoint.go)
```
EndpointController.Reconcile(ctx, facts)
├── parseInstanceFieldsFromFacts(facts)          [observed/instance/*]
├── extractServiceExposedPorts(facts)             [desired/service/*/expose/*]
├── detectServicesWithReadinessProbe(facts)        [desired/service/*/probe/readiness/method]
├── parseNodeAdvertiseAddresses(facts)             [observed/node/*/address]
├── parseExistingEndpoints(facts)                  [endpoint/service/*]
│
├── buildDesiredEndpoints(instanceFields, servicePorts, readiness, nodeAddresses)
│   ├── FOR each running instance with exposed port:
│   │   ├── skip if readiness probe exists and state != ready
│   │   ├── skip if drain_readiness == not-ready
│   │   ├── IF overlay IP exists → use containerIP:exposedPort     (preferred)
│   │   └── ELSE IF hostPort + nodeAddress → use nodeAddress:hostPort (fallback)
│   └── → map[endpointKey]address
│
└── computeEndpointDiffChanges(desired, existing)
    ├── PUT endpoint/service/{svc}/{id}/{port} for new/changed
    └── DELETE endpoint/service/{svc}/{id}/{port} for stale
```

### StoreBackedResolver (network/resolver.go)
```
StoreBackedResolver.ResolveEndpoints(ctx, serviceName)
├── store.Scan(endpoint/service/{serviceName}/)
└── → []Endpoint{IP, Port, InstanceID}

StoreBackedResolver.ResolveVIP(ctx, serviceName)
├── store.Get(derived/vip/{serviceName})
└── → VIP string
```

### UserSpaceProxy — agent gate proxy (network/userspace_proxy.go, network/gate_proxy.go)

Full tree incl. HTTPS listener, SNI certificates, 308/421 policy, sticky
cookies, and RouteTLSController: NETWORK_GRAPH.md §16.
```
UserSpaceProxy.ServeHTTP(responseWriter, incomingRequest)      :176
├── lookupGateHost(ctx, hostWithoutPort(Host))   [gate table, 5s TTL; desired+derived route facts]
│   (e.g. "airflow.home.arpa" → gate "airflow" → service "webserver")
├── handleGateRequestPolicy  [308 to https for TLS gates on plain port; 421 on SNI/Host mismatch]
├── serviceName = gate's service, else extractServiceName(Host)  [strip port, ".cca.local"]
│   └── ValidateResourceName fails → 400 "invalid service name in Host header"
│
├── resolver.ResolveEndpoints(ctx, serviceName)
│   └── → []Endpoint (or error → 502)
│
├── IF no endpoints + warm-zero enabled → handleColdActivation
│   ├── cap concurrent waiters at 100/service (DoS protection)
│   ├── poll for endpoints every 500ms up to 30s
│   └── timeout → 503
│
└── forwardToBackend(responseWriter, incomingRequest, serviceName, endpoints)
    ├── staleBackends.reachableEndpoints → drops instances on nodes without a heartbeat (M356, 1s cache);
    │   all dropped → 503, nothing written. StaleNodes (network/node_staleness.go) is shared with the data plane
    ├── recordLastRequestTime → store.Put(observed/service/{name}/last_request_time)
    ├── circuitBreaker.AllowRequest(backend) → healthy candidates
    ├── selectGateBackend → sticky cookie backend, else least-connections pick
    └── httputil.ReverseProxy.ServeHTTP → forward to backend (+ sticky Set-Cookie)
```

### caddy-sync (scripts/caddy-sync.sh)

External process on the testbed host that reconciles Caddyfile from CCattler route facts.

```
caddy-sync loop (every ~40s)
├── query_api /api/state?prefix=desired/route/
│   └── extracts per-route: host, service, port, sticky, cookie
│
├── query_api /api/state?prefix=derived/route/
│   └── extracts per-route: derived/route/{name}/backends
│       (comma-separated host:port list, e.g. "192.168.124.20:8080")
│
├── build_caddyfile
│   ├── FOR each route with host + service + backends:
│   │   ├── {host} { tls internal { on_demand } }
│   │   └── reverse_proxy {backend1} {backend2} ...
│   └── skip routes with no backends resolved
│
├── IF Caddyfile changed:
│   ├── write /etc/caddy/Caddyfile
│   └── caddy reload --config /etc/caddy/Caddyfile
│
└── NOTE: backends are host-mapped addresses (VM IP:hostPort),
    so traffic flows: Caddy → UserSpaceProxy → container
    The proxy resolves external hostnames via route host facts.
```

## CLI Side (cmd/cca/command_status.go)

### cca events → event stream display
```
executeEventsCommand / executeEventsFollowMode
├── fetch /api/events or SSE /api/events/stream
├── stripEventTargetPrefix(event.Target)
│   └── remove "instance/", "node/", "service/" prefix
│       → bare target for display (e.g. "scheduler-eb7509a28e")
└── Printf("%-24s  %-22s  %-30s  %s", timestamp, kind, target, detail)
```

Event target assembly (server side):
```
classifyWatchEventAsSemanticEvent(watchEvent)
├── splitPendingReason: observed/instance/{id}/status_reason holding a types.PendingReason
│   → kind instance.pending, "is pending: {reason}" (M379 D10; other status reasons make no event)
├── parse fact key → instanceID + subPath via splitInstanceSubPath
│   e.g. "eb7509a28e/init/step/1" → id="eb7509a28e", sub="init/step/1"
├── build target: "instance/" + instanceID (bare ID only)
├── build detail: state message + " (subPath)" if sub-resource
└── enrichInstanceEventWithServiceName
    ├── lookup observed/instance/{id}/service
    └── prepend serviceName to instanceID in target
        → "instance/scheduler-eb7509a28e"
```

### cca logs → container log streaming
```
executeLogsCommand(config)
├── parseContainerName(arg) → serviceName, instanceID
│   e.g. "worker-43a2115efd" → service="worker", id="43a2115efd"
├── IF instanceID set:
│   └── streamContainerLogs(serviceName, instanceID, config)
├── ELSE:
│   ├── resolveServiceNamesForLogs (by name or --tag)
│   ├── fetchObservedInstanceFacts
│   ├── findInstanceIDsForService (running instances only)
│   └── streamContainerLogs for each instance
│
streamContainerLogs(serviceName, instanceID, config)
├── discoverInstancePlacement(instanceID)
│   └── GET /api/state?prefix=placement/instance/{id}
│       → nodeID
├── nodeDebugProxyURL(nodeID, "logs")
├── GET /api/node/debug/{nodeID}/logs?instance={id}&tail=...&follow=...   [API proxy, Flow 24]
├── IF 404 (workload not found):
│   ├── lookupInstanceState(instanceID) → check if in init/pulling
│   └── print hint with current instance state
└── stream response body to stdout; a read error after the 200 (cut stream, M311 D3)
    → "log stream ended unexpectedly; reconnect", false (exit 1)
```

### Agent debug API through the API server proxy (Flow 24)
```
CLI: executeNodeInspectCommand / executeExecCommand / executeImages{List,Pull}Command / streamContainerLogs
├── queryNodeDebugEndpoint(nodeID, endpoint)          [GET, cmd/cca/command_node_inspect.go]
├── postNodeDebugEndpoint(nodeID, endpoint, body)     [POST]
└── → {GET|POST} /api/node/debug/{nodeID}/{endpoint}  [user token or client cert]
exec answer: agent handleDebugExec (agent/debug_api.go:355) → ExecCapture(StopAtLimitPolicy(MaxDebugExecOutputBytes)) → types.DebugExecResponse{Truncated, Cleanup}
  (Cleanup copied only when Truncated); the proxy relays it unchanged; executeExecCommand (cmd/cca/command_exec.go:37) prints the output, then on
  Truncated the stderr note of the cleanup state (execOutputTruncatedNote :26: complete / incomplete / unsupported) and exits 1
stop at the limit (M311 D6, EXTENSIBILITY_GRAPH.md "Capture policies"): execOutputCapture.Write → containerdExecTerminator / containerExecTerminator
  .requestStop → run: startProcessSweep → execProcessSweep.start (own goroutine: runExecProcessSweep SIGSTOP the set until stable, SIGKILL through pidfd,
  then poll) → awaitTerminated(execCleanupDeadline), abandon if not finished → runtime kill → awaitExecCleanup (EOF, set gone) → release the stream ends
  if EOF did not come → setCleanup(complete | incomplete | unsupported)

route: withStreamReauthorization(instanceLogStreamAccess, streamEndsByCut, handleNodeDebugProxy)   [api/server.go:437]
├── isStreamRequest → isLogFollowRequest (api/instance_debug_access.go:214; GET logs with follow=true only; everything else straight to the handler)
├── at open: instanceLogStreamAccess (api/instance_debug_access.go:224) → parseLogsInstance + decideInstanceDebugAccess (workload.read)
│   refusal → writeStreamOpenRefusal (api/stream_reauthorization.go:141): the D1 403 body or 503 unchanged
├── every 30 s ±20 %: re-authenticate + instanceLogStreamAccess; refused or fingerprint changed
│   ("cluster" ↔ "team:<owner>") → end(): stream.close audit (deny), cancel the stream context
└── the end: on an established follow the reverse proxy aborts the response itself (its copy panics http.ErrAbortHandler once the stream context is cancelled);
    endReauthorizedStream (api/stream_reauthorization.go:126) → streamEndsByCut panics the same way when the handler returns normally, close frame otherwise; no SSE frame on logs

Server.handleNodeDebugProxy(w, r)                     [api/node_debug_proxy.go:75]
├── parseNodeDebugPath → nodeID, endpoint
├── nodeDebugEndpointRules[endpoint] → method, capability, authorization   [unknown → 404]
├── requireNodeDebugEndpointAccess :115
│   ├── containers, images, stats, images/pull → requireCapability(capability, cluster)
│   └── exec, logs → requireInstanceDebugAccess (api/instance_debug_access.go:144)   [M311]
│       ├── bindInstanceDebugRequest :142 (D2)
│       │   ├── exec → bindExecRequestBody :158: decode types.DebugExecRequest once (64 KiB limit),
│       │   │         instance_id + args required, runtime.InstanceIDPattern, body re-encoded (ContentLength)
│       │   └── logs → parseLogsInstance :184: exactly one instance, InstanceIDPattern; RawQuery re-encoded
│       └── decideInstanceDebugAccess :113
│           ├── bind refused → 400 if the capability is held at cluster or a team, else 403
│           └── authorizeInstanceDebug :73 (D1)
│               ├── AuthorizeAPI(capability, cluster) → "cluster", no lookup
│               ├── resolveCapabilityTeams(capability) (api/visibility.go:47); empty → 403
│               ├── InstanceAttributionMemo.ServiceOf on serviceOwnerStore; job/unmapped/unknown → 403
│               ├── ServiceOwnerMemo.OwnerOf; "" or not a granted team → 403
│               │   403 body: "forbidden: <capability> is not granted for instance <id>"
│               ├── lookup error → 503 "instance ownership could not be checked"
│               └── → "team:<owner>"
├── types.ValidateNodeID(nodeID)
├── factStore.Get("observed/node/{nodeID}/debug_address")
├── resolveAgentDebugTarget(nodeID, address)
│   ├── https → buildNodePinnedTLSConfig(agentDebugClientTLS, nodeID)
│   │   └── VerifyConnection → verifyNodeCertificate(leaf ClientAuth, chain → cluster CA for ClientAuth, CN == nodeID)
│   └── http  → loopback hosts only
└── buildNodeDebugReverseProxy → /debug/{endpoint}    [Authorization/Cookie stripped, FlushInterval -1]

cca agent: startAgentDebugServer(ctx, factStore, runtime, config, agentTLSConfig)   [cmd/cca/command_agent.go]
├── agent.NewDebugServer(nodeID, listen, runtime, logDir)
├── IF TLS credentials: SetMutualTLS(tlsConfig, NewClusterAdminGrantChecker(factStore))
│   └── requireAuthorizedClient: factStore.Get("auth/grant/node/{clientCN}/role/cluster-admin")
├── CheckListenSecurity → exit on plain non-loopback listen (Start re-checks)
├── go DebugServer.Start
└── factStore.Put("observed/node/{nodeID}/debug_address", buildPublishedDebugURL(...))   [https://… or http://127.0.0.1:…]

cca server: SetAgentDebugClientTLS(buildAgentDebugClientTLSConfig(serverTLSConfig))
```

### cca agent debug → local runtime inspection
```
executeAgentDebugCommand()
├── TRY: runtime.NewContainerdRuntime("")       [connect to containerd socket]
│   └── IF success → use containerd client API (no nerdctl needed)
├── FALLBACK: runtime.NewContainerRuntime()     [shells out to nerdctl/docker]
│
├── displayDiscoveredContainers(inspector)
│   └── inspector.DiscoverAllContainers(ctx)
│       ├── containerd: client.Containers() + task.Status()
│       └── nerdctl: "nerdctl ps -a --format ..."
│
├── displayDiscoveredStats(inspector)
│   └── inspector.DiscoverAllContainerStats(ctx)
│       ├── containerd: cgroup v2 metrics per task
│       └── nerdctl: "nerdctl stats --no-stream --format ..."
│
└── displayDiscoveredImages(inspector)
    └── inspector.ListImages(ctx)
        ├── containerd: client.ListImages()
        └── nerdctl: "nerdctl images --format ..."
```

## Node commands and conversion (M370, Flow 48)

```
api/node_commands.go
handleNodeDrain / handleNodeDisable / handleNodeEnable
├── decodeNodeCommand → requireCapability(node.manage), nodeExists (Get observed/node/{id}/state); refusals: failNodeCommand
├── commitNodeCommand(ctx, nodeID, drainNodePlan | disableNodePlan | enableNodePlan), 3 tries
│   ├── refuseBesideOlderServers → security.OlderServers(ctx, store, serverNodeID) (409, once before the tries)
│   ├── convertOldNode: Get observed/node/{id}/state → types.ConvertOldNodeState (a lost compare is a try)
│   ├── Get desired/node/{id}/administrative_state
│   └── Transaction(compare its revision): drain also PUT drain/started, drain/initiator, DELETE drain/complete
├── enableNote (node unreachable)
└── answerNodeCommand (409 after 3 conflicts or beside an older server, 500 on a store error)
    └── recordOperationAudit(node-drain | node-disable | node-enable, nodeID, allow | deny http_N)  [api/server.go,
        shared with join tokens]

controllers/node_state_conversion.go
LeaderElection.tryAcquireOrRenew (not leader) → mayTakeLeadership → security.OlderServers (scan
    observed/keyring/replica/; wired in NewHARunner)
LeadershipConversionsPrecondition (leaders only) → ResourceMigrationPrecondition, ConvertNodeStates(ctx, store)
└── per observed node fact: types.ConvertOldNodeState(ctx, store, fact)  [types/node_state_conversion.go]
    ├── only state disabled|draining
    ├── Get desired/node/{id}/administrative_state, livenessByHeartbeat (lease/node/{id}, types.DefaultNodeLeaseTimeout)
    └── Transaction(both revisions): PUT administrative state when missing, PUT observed state alive|unreachable
```
