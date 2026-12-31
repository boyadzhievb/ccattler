# Instance Lifecycle Graph Reference

Machine-readable function call index for the full lifecycle of a single
CCattler instance — from creation to garbage collection. Purpose: trace
why an instance is stuck in any state without reading source.

## 1. Instance Creation (controllers/instance.go)

### InstanceController.Reconcile → entry point
```
InstanceController.Reconcile(ctx, facts)                     :80
├── parseEffectiveServiceFacts(facts)                        :317
│   └── FOR EACH effective/service/{svc}/ fact:
│       ├── suffix "instances" → desiredCounts[svc]
│       ├── suffix "stateful"  → statefulServices[svc]
│       └── suffix "placement_mode" → perNodeServices[svc]
│
├── parseInstanceFieldsFromFacts(facts)                      [helpers.go:160]
│   └── scans observed/instance/ + derived/instance/
│       → map[instanceID]map[field]value
│
├── instanceCreationFacts{extractDesiredImages(facts), fields}  [M241 D1, D2]
│   └── reads desired/service/{svc}/image  [rollout_facts.go]
│
├── buildInstanceMapsFromFields(fieldsByInstanceID)           :380
│   ├── effectiveInstanceState(fields)                       [helpers.go:198]
│   │   ├── controller_stopped == "true" → InstanceStopped
│   │   ├── node_failure == "true"       → InstanceFailed
│   │   └── else                         → observed state
│   └── → stateByInstanceID, serviceByInstanceID
│
├── buildActiveInstanceIDsByService(...)                      :396
│   └── groups non-stopped IDs by service, sorted
│
├── extractSurgeAllowances(facts)                            :361
│   └── reads derived/service/{svc}/rollout/surge_allowance
│       → for a service that is neither stateful nor per-node:
│         desiredCounts[svc] += min(surgeCount, countOldImageInstances :349)
│         (old = active instance whose recorded, else observed, image differs
│          from the desired one; M241 D14, review round 3 M1)
│
├── reconcileScaleDowns(...)                                 :138
│   └── FOR EACH service where haveCount > wantCount:
│       ├── perNodeServices → markPerNodeExcessInstancesAsStopped  :567
│       │   └── priority: failedNode > pending > running
│       ├── statefulServices → stopHighestOrdinalInstances         :488
│       │   └── reverse ordinal order, writes controller_stopped
│       └── default → markExcessStatelessInstancesAsStopped        :540
│           └── selectInstancesForRemoval(pending first)           :609
│               → writes derived/instance/{id}/controller_stopped
│
├── computeServiceDeficits(...)                              :181
│   └── FOR EACH service where haveCount < wantCount:
│       ├── stateful → createNextStatefulInstance             :442
│       │   └── ordered startup: N+1 only after N is running
│       │       clears stale controller_stopped / node_failure and the previous
│       │       incarnation's restarts, created-at, started_at, last_exit, exit-reason, probe/*
│       └── stateless → deficit = wantCount - haveCount
│
└── allocateCreationsFairly(deficits, ...)                   :216
    ├── baseShare = budget / serviceCount, cap at deficit
    ├── remainder slots → largest unmet demand first
    ├── stateful → createNextStatefulInstance                 :442
    │   ├── writes observed/instance/{svc}-{ord}/*
    │   ├── buildIncarnationChanges                          :530  (same group)
    │   └── ID has facts → buildNextIncarnationChange [instance_incarnation.go]  (same group, M339):
    │       derived/instance/{id}/incarnation = scanned + 1; the commit's compares count it once
    └── stateless → createPendingInstances                   :505
        └── FOR EACH count:
            └── writes grouped (instance-create/{id}):
                ├── observed/instance/{id}        = ""
                ├── observed/instance/{id}/service = serviceName
                ├── observed/instance/{id}/state   = "pending"
                └── buildIncarnationChanges                   :530  [M241 D1, D2, D13, B4]
                    └── buildInstanceIncarnationChanges       [instance_incarnation.go:34]
                        ├── derived/instance/{id}/image = desired/service/{svc}/image (when set)
                        └── DELETE stale observed/instance/{id}/{restarts,created-at,started_at,
                            last_exit,exit-reason,probe/*} (sorted; only those present)

Both creation paths, and the failure controller's replacements (§5), record the
image through buildInstanceIncarnationChanges.

A recreated stateful ordinal keeps observed/instance/{id}/image (the image its
old container runs) and its placement: the agent compares the two images and
replaces the container (§4, replaceOutdatedContainer), and the rollout
counts the instance healthy only once they match (M241 2e.1). On an unchanged
image the higher incarnation makes the agent replace it (M339, Flow 43).
```

### Store Key Reads
| Key Pattern | Purpose |
|---|---|
| `effective/service/{svc}/instances` | Desired count |
| `effective/service/{svc}/stateful` | Ordinal ID mode |
| `effective/service/{svc}/placement_mode` | Per-node mode |
| `observed/instance/{id}/state` | Current instance state |
| `observed/instance/{id}/service` | Owning service |
| `derived/instance/{id}/controller_stopped` | Stop marker |
| `derived/instance/{id}/node_failure` | Node failure marker |
| `derived/service/{svc}/rollout/surge_allowance` | Rollout surge |
| `desired/service/{svc}/image` | Image recorded for a new instance (M241) |
| `observed/instance/{id}/{restarts,created-at,started_at,last_exit,exit-reason,probe/*}` | Stale facts of a re-created ID (M241 D2, D13, B4) |

### Store Key Writes
| Key Pattern | Value | Condition |
|---|---|---|
| `observed/instance/{id}` | `""` | Scale up |
| `observed/instance/{id}/service` | `serviceName` | Scale up |
| `observed/instance/{id}/state` | `"pending"` | Scale up |
| `observed/instance/{id}/ordinal` | `"N"` | Stateful scale up |
| `derived/instance/{id}/incarnation` | previous + 1 | Stateful re-creation of an ID that has facts (M339) |
| `derived/instance/{id}/controller_stopped` | `"true"` | Scale down |
| DELETE `derived/instance/{id}/controller_stopped` | — | Stateful re-create |
| DELETE `derived/instance/{id}/node_failure` | — | Stateful re-create |
| `derived/instance/{id}/image` | desired image | Every creation, when the service has an image (M241 D1) |
| DELETE `observed/instance/{id}/{restarts,created-at,started_at,last_exit,exit-reason,probe/*}` | — | Creation of an ID that has them from an earlier incarnation (M241 D2, D13, B4) |

### Constants
| Name | Value | File:Line |
|---|---|---|
| `defaultMaxInstanceCreationsPerCycle` | 14 (4 ops per creation since M241) | instance.go:23 |
| `maxInstanceControllerChangesPerCycle` | 58 | instance.go:29 |

---

## 2. Scheduling (scheduler/scheduler.go)

See SCHEDULING_GRAPH.md for full call tree. Summary of placement-relevant functions:

```
Scheduler.Reconcile
├── extractPlacementConstraints        → per-service constraint map
├── buildNodeServicesMap               → nodeID → {running services}
├── attemptPlacements
│   └── placeBatchedInstances
│       ├── per-node → filterOutNodesAlreadyHostingService
│       │   (a node hosting a placed, not stopped instance of the service is
│       │    skipped; a stopped one keeps its placement until GC but does not
│       │    occupy the node, so a per-node rollout's replacement is placed, M241 2e.2;
│       │    nor does it count in the node's used CPU and memory, 2g.1)
│       ├── buildCandidateNodes        → heap sorted by loadScore
│       ├── rankByPreferences          → prefer/require/accept
│       ├── rankByAffinityHints        → colocate/separate tiebreaker
│       └── heap.Pop → best candidate
└── writes:
    ├── placement/instance/{id}         = nodeID
    ├── placement/node/{nodeID}/{id}    = ""
    └── derived/scheduler/unplaced/{id}/reason (if unplaceable)
```

---

## 3. Agent Instance Startup (agent/agent.go, agent/init.go)

### reconcileDesiredInstance → full startup sequence
```
reconcileDesiredInstance(instanceInfo)                        :752
├── lookupInstanceImageFromStore(ctx, instanceInfo)          :1204  [M241 D1]
│   ├── store.Get(derived/instance/{id}/image)  → the image recorded at creation;
│   │   used for every start and in-place restart (Flow 33, Flow 34)
│   ├── read error other than ErrKeyNotFound → "" (no start this cycle, logged; review B5)
│   └── absent → lookupServiceImageFromStore(ctx, service)    :1236
│       ├── store.Get(desired/service/{svc}/image)  (instance created before M241)
│       └── logged once per instance (imageFallbackLogged; cleanupStaleImageFallbackLogs :1225)
│       → BAIL if empty (silent return, no state change)
│
├── computeServiceConfigHash(ctx, service)                   :744 (def :1490)  [configHashBeforeBuild, M235]
│   ├── Scan desired/service/{svc}/config/ + desired/service/{svc}/secret/
│   ├── writeSecretReferenceEntries                          :1455  [M236 D2]
│   │   ├── loadServiceSecretRequirements (connection refs + mount paths, desired/connection/{name}, pull secret)
│   │   └── Get desired/secret_generation/{secret} per used secret → line only if != InitialSecretGeneration
│   ├── taken BEFORE any input is read; stored after the start (Flow 16)
│   └── read error → BAIL this cycle ("cannot read config, retrying next cycle")
│
├── dropSecretMaterialIfConfigChanged(ctx, id, hash)         :1334  [M236 review]
│   └── stored observed/instance/{id}/config-hash != hash → secretMaterialStore.RemoveInstance (re-fetch)
│
├── checkVolumeStartGate(ctx, instanceInfo)                  agent/volume_gate.go:32  [M316, Flow 40]
│   ├── lookupServiceVolumeMountsFromStore                   :1892 → (declaredVolumes, error); Scan desired/service/{svc}/volume/
│   ├── error → refuseVolumeStart :47 "waiting for volumes: cannot read the service's volume declarations: …" → BAIL
│   ├── volumes declared, storageProvider == nil → refuseVolumeStart "waiting for storage: … --storage-backend … --storage-dir …" → BAIL
│   └── refuseVolumeStart: publishRefusalReason :64 (M316 2.4; 1 Get of the state): recorded running/starting → publishInstanceStateUnlessStopped(pending, reason) (CAS on the state revision, never over a concurrent stopped; identical value dropped); other states (pulling, pending, …) stay, reason alone through publishStatusReason; one Warn when the reason
│       differs from volumeStartRefusals[id]; false → no start, no restart counted (section 12)
│
├── prepareInstanceSecretMaterial(ctx, instanceInfo)          [agent/secret_delivery.go, M174]
│   ├── no grants / connection secrets / pull secret → proceed
│   ├── material in /run/ccattler/secrets/{id}/ with all grants → reuse (container restart)
│   ├── waiting and before retryAfter (and requirements unchanged) → BAIL
│   ├── POST /api/node/secrets {instance_id}  (node mTLS)
│   │   ├── OK → WriteInstanceSecrets (dir 0700, files 0444) → proceed
│   │   └── error → PUT observed/instance/{id}/state = "waiting-for-secrets"
│   │              PUT observed/instance/{id}/secret-wait = {reason, secrets, next_retry}
│   │              reasons: api_unreachable (2s…30s) | not_authorized | secret_missing (5min fallback)
│   │                       | delivery_not_configured → BAIL
│   └── never pulls or starts without material; not a failure (no replacement)
│
├── resolveImagePullCredentials(ctx, service, secretValues)
│   ├── lookupImagePullSecretFromStore(ctx, service)
│   │   └── store.Get(desired/service/{svc}/image_pull_secret)
│   └── secretValues[name] → "user:pass"                     [delivered material]
│
├── ensureImageAvailable(ctx, instanceInfo, image, creds)    :792
│   ├── lookupServicePullPolicyFromStore(ctx, service)       :1095
│   ├── runtime.IsImageCached(image)                         [return true → skip]
│   ├── publishStatusReason(ctx, id, "pulling")
│   ├── PUT observed/instance/{id}/state = "pulling"
│   ├── runtime.PullImage(image, creds) [5min timeout]
│   │   ├── SUCCESS → clearPullStatusFromStore               :883
│   │   └── FAILURE → recordImagePullFailure                 :835
│   │       ├── PUT observed/instance/{id}/state = "image-pull-backoff"
│   │       └── PUT observed/instance/{id}/pull-status = {JSON backoff}
│   └── → BAIL if false
│
├── IF secretAPIServer:
│   └── secretAPIServer.RegisterInstanceToken
│
├── IF hasInitSteps(ctx, service):                           [init.go:402]
│   ├── executeInitializationSteps(ctx, instanceInfo, image) [init.go:57]
│   │   ├── readCurrentInitPhase(ctx, instanceID)            [init.go:289]
│   │   │   └── store.Get(derived/instance/{id}/init/phase)
│   │   │       → "complete" → skip all steps
│   │   │
│   │   ├── loadInitStepDefinitions(ctx, service)            [init.go:232]
│   │   │   └── store.Scan(desired/service/{svc}/init/)
│   │   │       → ordered list of {exec|connection} steps
│   │   │
│   │   └── FOR EACH step (sequential, 0-indexed):
│   │       └── executeInitStep(ctx, ...)                    [init.go:96]
│   │           ├── readInitStepState(ctx, id, stepIndex)    [init.go:298]
│   │           │   ├── "succeeded" → skip to next
│   │           │   └── "running" → mark "failed" (agent restart)
│   │           │
│   │           ├── check backoff:
│   │           │   ├── attemptCount >= maxAttempts → PERMANENT FAIL
│   │           │   └── time.Now < nextRetryAt → BAIL
│   │           │
│   │           ├── publishInitProgress(ctx, ...)            [init.go:172]
│   │           │   └── PUT observed/instance/{id}/init-progress = {JSON}
│   │           │       PUT observed/instance/{id}/status-reason
│   │           │
│   │           ├── PUT observed/instance/{id}/init/step/{n}/state = "running"
│   │           │
│   │           ├── IF connection:
│   │           │   └── runConnectionProbe(ctx, step, svc)   [init.go:310]
│   │           │       ├── assembleConnectionURL(ctx, name)  [agent.go:1488]
│   │           │       ├── resolveConnectionAddress(ctx, host) [init.go:358]
│   │           │       │   ├── IF IP literal → use directly
│   │           │       │   └── ELSE:
│   │           │       │       ├── buildCCattlerResolver()   [init.go:388]
│   │           │       │       │   ├── IF advertiseAddress set:
│   │           │       │       │   │   └── custom resolver → UDP to addr:53
│   │           │       │       │   └── ELSE: net.DefaultResolver
│   │           │       │       └── resolver.LookupHost(hostname)
│   │           │       └── net.Dialer{Timeout: 10s}.DialContext("tcp", resolved:port)
│   │           │
│   │           ├── IF exec:
│   │           │   └── runInitCommand(ctx, image, svc, step) [init.go:209]
│   │           │       ├── materializeInitConfigFiles(ctx, svc, spec) [init.go:419]
│   │           │       └── runtime.ExecInit(image, ExecSpec)
│   │           │           └── [containerd] buildInitContainerSpecOptions → containerBaseSpecOptions (no /run tmpfs, M232)
│   │           │
│   │           ├── SUCCESS:
│   │           │   ├── PUT init/step/{n}/state = "succeeded"
│   │           │   ├── delete backoff entry
│   │           │   └── continue to next step
│   │           │
│   │           └── FAILURE:
│   │               ├── increment backoff counter
│   │               ├── publishInitProgress (with error)
│   │               └── → BAIL (retry next cycle)
│   │
│   └── on all steps passed → clearInitProgress(ctx, id)     [init.go:200]
│       └── DELETE observed/instance/{id}/init-progress
│
├── IF len(declaredVolumes) > 0:                             [M316; was: IF storageProvider]
│   └── ensureVolumesReadyForStart(ctx, instanceInfo, declaredVolumes)   volume_gate.go:77
│       └── ensureVolumesAttachedForInstance(…, declaredVolumes)   (volume_attach.go; → reason, error)
│       ├── READY → continue (no reason published; "starting" follows)
│       └── NOT READY → publishStatusReason("waiting for volumes: <cause>") (M320), revoke token, BAIL
│           (only an EXCLUSIVE volume attached to another node waits forever;
│            shared/NFS volumes attach on every node with a per-instance
│            attachment fact — Flow 14. State stays "pulling" with reason
│            "waiting for volumes: <cause>" while blocked)
│
├── publishStatusReason(ctx, id, "starting")                 :876
├── buildRuntimeSpecForInstance(ctx, instanceInfo, image)     :920
│   ├── lookupServiceCommandFromStore(ctx, service)          :1152
│   ├── lookupServiceExposedPortsFromStore(ctx, service)     :1204
│   ├── resolveServiceConfigEnvVars(ctx, service)            :1222
│   └── resolveServiceConfigFiles(ctx, service)              :1243
│
├── resolveVolumeMountsForSpec(ctx, instanceInfo, declaredVolumes, &spec) :2077  [M316: returns error]
│   ├── lookupVolumeHostMountPath :2098 → (path, error); missing path or read error names the volume
│   └── error → revoke token, refuseVolumeStart("waiting for volumes: …") → BAIL; success → delete volumeStartRefusals[id]
│
├── buildInstanceSecretMounts(ctx, instanceInfo, secretValues)  [Spec.SecretMounts: read-only binds from tmpfs]
│   └── addConnectionFileMounts → WriteConnectionFile         [connection URLs as files only]
├── addSecretHelperIfMounted                                 [cca-secret helper, not secret]
│
└── startInstanceAndPublishState(ctx, instanceInfo, image, configHashBeforeBuild, spec) → attempted bool
    ├── runtime.Start(spec)
    │   ├── agent stopping (ctx ended) → nothing is published; a start waits with StartMustWait → pending (M374)
    │   ├── [containerd] clearBeforeStart, start mark and lock, 5 s after a stop (M374, NETWORK_GRAPH);
    │   │   StopAllWorkloads skips runtime.ErrStartNotSettled silently; a Status.Leftover instance is no exit
    │   │   (reconcileInstanceWithoutRunningContainer). A stop waits for a start of the same instance
    │   │   (holdOffStarts, 10 s, ending when the start is given up); a start ends no unended task without its mark;
    │   │   a Status.Unended instance counts no exit either
    │   ├── [containerd] releaseNetwork before the namespace is created; fails → StartError{PreviousNetworkNotReleased}
    │   │   → handleInstanceStartError → waitsForPreviousContainer → waitForNetworkRelease: pending, "the network
    │   │   is not released: ...", never failed (M360, NETWORK_GRAPH)
    │   ├── [containerd] rotateInstanceRunLog: <id>-json.log → <id>-json.log.previous (M234)
    │   ├── [containerd] WithNewSpec(WithImageConfig, buildOCISpecOptions(spec, netns)...)
    │   │   └── containerBaseSpecOptions: WithoutRunMount (no tmpfs on /run, M232)
    │   ├── [containerd] NewTask / task.Start failed → cleanup (task, CNI, container),
    │   │   newContainerdTaskStartError("create task"|"start task", err)
    │   │   └── ProcessFailed, ProcessError = extractRuncProcessExecFailure(err)
    │   │       [runc "unable to start container process: " + optional "error during container init: "
    │   │        + `exec: "`; ProcessError = the `exec: "…": …` part (runc 1.1 / 1.4), M238]
    │   ├── START FAILED → handleInstanceStartError(ctx, instanceInfo, image, err)
    │   │   ├── revoke token
    │   │   ├── StartError.ProcessFailed (workload's process could not start, M238):
    │   │   │   ├── instanceFacts.writeGuarded(image, config-hash(configHashBeforeBuild))  [guarded; compared during the wait]
    │   │   │   └── recordInstanceStartFailure(ProcessError, else Reason) [section 12b] → return true (attempt counted)
    │   │   └── otherwise (image, CNI, netns, create container, cgroup/seccomp/shim):
    │   │       ├── publishInstanceStateToStore(failed, image, status "start failed: {err}")  [one guarded TXN]
    │   │       └── return false
    │   └── START OK: continue
    │
    ├── retryBridgeAttachmentIfNeeded(ctx)                   :438
    ├── executePostStartHook(ctx, id, svc) → runLifecycleHook
    ├── runtime.Status(id) → get IP
    ├── observeInstanceState(id) → running | starting   [exited → starting (instant exit, M238)]
    ├── start facts, all in the publish transaction below (M267 3e):
    │   PUT observed/instance/{id}/started_at = now (RFC 3339, fractions)  [every start; min_healthy_time, M241 D10]
    │   DELETE observed/instance/{id}/probe/readiness  [ready again only once the probe passes, review B4]
    │   PUT image, PUT config-hash = configHashBeforeBuild, PUT status_reason = "running" (running only)
    ├── publishInstanceStateWithIPHandling(ctx, instanceInfo, state, runtimeIP, clearUnresolvedIP,
    │   hostPortChangesIfSupported(id), start facts…)  [just started here: no resolved IP means none, M278;
    │   its retry in publishRunningInstance too (R2.2); every other publish keeps an unknown IP]
    │   not committed (store error, lost CAS, host-port overflow not written) → uncommittedStartFacts[id] =
    │   start facts, carried by publishRunningInstance until they commit; dropped in teardownStaleInstance
    │   and by cleanupStaleUncommittedStartFacts once not placed here (3f B2, 3g R6-4)
    │   ├── resolvePublishedContainerIP: networkProvider.AllocateIP (also → network/allocation)
    │   │   else a valid runtime IP, else none — resolved BEFORE anything is written (M267 3c.6)
    │   ├── dropNoOpChanges(instanceIdentityChanges: PUT marker, service; ip PUT if resolved, else DELETE
    │   │   under clearUnresolvedIP only; network/allocation PUT if from the provider, else DELETE under
    │   │   clearUnresolvedIP only, M278; keepUnresolvedIP never deletes) and (sameCycleFacts):
    │   │   Get each, keep the changed ones: unchanged puts and deletes of missing keys dropped (M266)
    │   ├── preparePublishChangesWithHostPorts(hostPortChanges, identity facts, other facts)  [M267 3g R6-1, 3h R7-1, 3i R8-1, 3j S1]
    │   │   dropNoOpChanges(host ports); those that fit beside the publish (100 − 2 state/node − facts)
    │   │   go into the publish TXN; an overflow first: publishInstanceStateUnlessStopped(starting,
    │   │   node = self, identity facts, DELETE readiness; not serving), then instanceFacts.writeGuarded
    │   │   (chunks of 100), then dropNoOpChanges(facts) again, so the final publish does not re-put
    │   │   what starting committed; a step not committed → return false, no publish (start facts kept;
    │   │   never running beside these ports)
    │   ├── publishInstanceStateUnlessStopped(…, those puts)  [M241 2i.1]
    │   │   Get state → stopped (written by another component) → write nothing, return;
    │   │   else TXN compare the state revision read and the revision of
    │   │   placement/node/{self}/{id} from the placement scan (placementRevision) and of
    │   │   derived/instance/{id}/incarnation (M339; 0 = must still not exist). No guard without a
    │   │   placement revision (test-built infos); a move deletes the key, so a source still
    │   │   in the cycle that scanned before the move never publishes, M267 R2-1) → PUT state
    │   │   = "running"|"starting" only if the read value differs, PUT observed/instance/{id}/node
    │   │   = nodeID only if the stored node differs (dropNoOpChanges, M266 D1) and the changed
    │   │   marker/service/ip/network-allocation/host ports/sameCycleFacts, all in ONE transaction (M267 D4, 3c.6, 3e, 3g: a
    │   │   move can never land between state and IP); nothing left to write → no transaction,
    │   │   return true (M266 D1); lost CAS → next cycle; store error → ERROR, next cycle
    │   ├── createInstanceCreatedAtOnce: create-only TXN with placementGuard
    │   └── registerEndpointIdentityIfSupported (after a successful commit)
    └── recordInstanceStarted(id)                   [section 12b] → return true
```

### observeInstanceState Decision Table
| runtime.Status() | Status.Running | Result |
|---|---|---|
| error | — | `InstanceStarting` |
| nil | true | `InstanceRunning` |
| nil | false (any exit code, any error) | `InstanceStarting` |

The agent never publishes `failed` from observing a container (M238). An exited container is handled by the next reconcile cycle, which finds it not running in `List` and records the exit through Flow 33 (section 12b: in place, back-off, `crash-loop-backoff`). This covers an instant exit right after `Start` (D1) and a container that exits between `List` and `Status` on the running path (D4).

---

## 4. Steady State (agent/agent.go, agent/probes.go)

### executeReconciliationCycle → running instance path
```
executeReconciliationCycle                                   :620
├── recordMissingContainers  [M379, before any start: placed, recorded running/starting, no container → pending
│                             "no container found"; running/starting as scanned, or unread; CALL_GRAPH]
│   └── first pass: retryFailedRecords (500 ms, ≤ 5 s) before any start
└── FOR EACH running instance without an entry in runningStops (with one: followRunningStop only, M381 D5):
    ├── clearResolvedStatusReason  [unreadable-container or M379 pending reason → "running"]
    ├── repairRunningInstanceVolumeFacts(ctx, info, cycleView)  [M320 decision 7, M326 decision 9; once per instance per agent
    │   process, with a storage provider]: per declared exclusive volume whose record is on this node: attached naming this
    │   instance → restore a missing home node/locality; available | detaching | attached naming none or an instance not placed
    │   here this cycle, with a host path → claim = attachExclusiveVolumeForInstance (ONE TXN, record-wide compare + this
    │   instance's placement guard); never a record of another node; a refusal or error is retried next cycle
    ├── replaceOutdatedContainer(ctx, instanceInfo)          [M241 2e.1, M339; before anything else is reported]
    │   ├── findOutdatedContainer
    │   │   ├── Get derived/instance/{id}/image (recorded) + observed/instance/{id}/image (last started):
    │   │   │   both set and different (ID recreated while the old container ran)
    │   │   └── isContainerOfEarlierIncarnation: recorded n > 0 and started < n, started = memory
    │   │       (startedIncarnations), else observed/instance/{id}/incarnation (read error → no change)
    │   └── outdated → isReplacementImageReady (exclusive volume: image first) → removeForRestart (pre_stop hook and stop beside the loop, M381)
    │       → confirmed: forget crash-loop back-off, next cycle starts anew (not counted as a restart);
    │         unconfirmed: nothing starts, retried (M358 D3)
    │
    ├── detectConfigChange(ctx, instanceInfo)                :1479
    │   ├── no stored hash → no compare (instance started by an older agent)
    │   ├── computeServiceConfigHash(ctx, service)           :1562  [empty input → hash of "", never ""; M236 inputs above]
    │   │   └── read error → no compare, instance keeps running (a blip is not a change)
    │   └── compare with observed/instance/{id}/config-hash
    │       → if changed: removeForRestart → restart (secret material removed only after the confirmed stop, in this
    │         cycle or the one that takes the result up, M381)
    │
    ├── reconcileResourceChanges(ctx, instanceInfo)
    │   └── live resize CPU/memory if supported
    │
    └── publishRunningInstance(ctx, info, ip)                [M267 3e, 3f, 3g]
        ├── observeInstanceState(id)
        │   ├── Running: true  → InstanceRunning
        │   └── otherwise      → InstanceStarting   [exited after List: next cycle records it, Flow 33, M238 D4]
        └── publishInstanceStateWithIPHandling(ctx, info, state, ip, ipHandling, hostPortChangesIfSupported(id),
                uncommittedStartFacts[id], DELETE exit-reason)
            [one guarded TXN with the host ports (endpoints/DNAT, overflow first: 3g R6-1), never over
             stopped: 2i.1; committed → uncommittedStartFacts entry dropped. ipHandling: clearUnresolvedIP
             while uncommittedStartFacts[id] exists (this process started it, the start publish did not
             commit, M278 R2.2), else keepUnresolvedIP: an adopted container's unknown IP (containerd
             after an agent restart) is never deleted, M278]
```

### ProbeScheduler.Run → independent goroutine (5s tick)
```
ProbeScheduler.Run(ctx, findInstances)                       [probes.go:99]
├── ExecuteProbePass(ctx, findInstances)                     [probes.go:115]
│   └── FOR EACH instance:  [skipped unless isObservedOnRecordedIncarnation; trackers reset on a new incarnation, M339]
│       ├── performHealthCheckAndReportResult(ctx, info)     [probes.go:534]
│       │   └── writeInstanceFact observed/instance/{id}/health = "healthy"|"unhealthy"
│       │
│       │   EVERY probe/health/progress PUT below goes through writeInstanceFact [probes.go:664]
│       │   → instanceFactWriter.writeGuarded [placement_guard.go]: unchanged → no write; else TXN
│       │     comparing the pass's placement/node/{self}/{id} revision (placementGuard), so
│       │     an in-flight source probe never writes ready/healthy after a move (M267 R3-S1)
│       └── executeProbesForInstance(ctx, info)              [probes.go:131]
│           ├── loadProbeConfig(ctx, service, type)          [probes.go:423]
│           ├── getOrCreateProbeState(instanceID)            [probes.go:500]
│           │
│           ├── executeStartupProbe(ctx, ...)                [probes.go:203]
│           │   ├── runProbeCheck(ctx, config, id, ip)       [probes.go:353]
│           │   ├── pass ≥ successThreshold → "succeeded"
│           │   └── fail ≥ failureThreshold → "failed"
│           │       → FailureController replaces
│           │
│           ├── IF startup succeeded:
│           │   ├── executeLivenessProbe(ctx, ...)           [probes.go:263]
│           │   │   ├── runProbeCheck(ctx, config, id, ip)
│           │   │   ├── pass → "healthy"
│           │   │   └── fail ≥ failureThreshold → "unhealthy"
│           │   │       → FailureController drain+replace
│           │   │
│           │   └── executeReadinessProbe(ctx, ...)          [probes.go:307]
│           │       ├── runProbeCheck(ctx, config, id, ip)
│           │       ├── pass → "ready" (included in endpoints)
│           │       └── fail ≥ failureThreshold → "not-ready"
│           │           → removed from endpoints (NOT restarted)
│           │
│           ├── updateSummaryHealthFromProbes(ctx, info, ...)  [probes.go:178]
│           │   ├── startup NOT complete → no update
│           │   ├── liveness unhealthy   → health = unhealthy
│           │   ├── readiness not-ready  → health = unhealthy
│           │   └── else                 → health = healthy
│           │
│           └── publishProbeProgress(ctx, info, ...)         [probes.go:620]
│               ├── IF any consecutiveFailures > 0:
│               │   └── PUT observed/instance/{id}/probe-progress = {JSON}
│               └── ELSE:
│                   └── DELETE observed/instance/{id}/probe-progress
```

---

## 5. Failure and Replacement (controllers/failure.go)

### FailureController.Reconcile → entry point
```
FailureController.Reconcile(ctx, facts)                      :163
├── parseInstanceFieldsFromFacts(facts)                      [helpers.go:160]
├── extractDesiredImages(facts) → counters.desiredImages     [rollout_facts.go]  (M241 B1)
├── parseEffectiveServiceFacts, parsePlacements, collectNodeStates   (M356)
├── parseCrashLoopCounters(facts)                            :428
│   └── reads derived/crash-loop/{svc} → {count, since}
│
├── FOR EACH instance (sorted):
│   └── processInstanceForRecovery(id, fields, now, ...)     :237
│       │
│       ├── IF types.StatefulInstanceAwaitsNode → nothing (M356: waits for its node)
│       ├── "stopAndReplace" below is replaceInstance(id, fields, counters):
│       │     stateful → PUT controller_stopped only; else stopAndReplace
│       │
│       ├── IF effectiveState == Failed:
│       │   ├── check crash-loop backoff (replacementHeldBack):
│       │   │   ├── count < threshold (10) → exponential backoff
│       │   │   │   └── calculateCrashLoopBackoff(count)     :422
│       │   │   │       → 10s * 2^(count-1), cap 5min
│       │   │   ├── count >= threshold → circuit breaker
│       │   │   │   ├── now < since + cooldown → BLOCKED
│       │   │   │   └── now >= since + cooldown → HALF-OPEN
│       │   │   └── no backoff → proceed
│       │   └── stopAndReplace(instanceID, serviceName, image) :409
│       │
│       ├── IF state == Running AND startup == "failed":
│       │   └── stopAndReplace(instanceID, serviceName, image) :409
│       │
│       ├── IF draining AND liveness recovered:
│       │   └── clearDrainState(instanceID)                  :399
│       │       └── DELETE drain_readiness, drain_since
│       │
│       └── IF liveness == "unhealthy":
│           └── handleUnhealthyLiveness(id, svc, ...)        :323
│               ├── IF no drain_since:
│               │   └── beginDrain(instanceID, now)          :382
│               │       ├── PUT drain_readiness = "not-ready"
│               │       └── PUT drain_since = now.UnixMilli
│               └── IF drain_since + grace period elapsed:
│                   └── stopAndReplace(instanceID, svc, image) :409
│
├── FOR EACH service with replacements this cycle:
│   └── PUT derived/crash-loop/{svc} = {count+N, since=now}
│
├── FOR EACH service with NO failed instances:
│   └── DELETE derived/crash-loop/{svc}
│
└── capOutputChanges(changes)                                :362
    └── takeWholeGroups(changes, 58)                         [runner.go:768]
```

### stopAndReplace (failure.go:409)
```
stopAndReplace(instanceID, serviceName, desiredImage)
└── grouped changes "replace/{id}":
    ├── PUT derived/instance/{id}/controller_stopped = "true"
    ├── PUT observed/instance/{replacementID}         = ""
    ├── PUT observed/instance/{replacementID}/service  = serviceName
    ├── PUT observed/instance/{replacementID}/state    = "pending"
    └── buildInstanceIncarnationChanges               [instance_incarnation.go:34]  (M241 B1)
        └── PUT derived/instance/{replacementID}/image = desired/service/{svc}/image (when set)
```

### Constants
| Name | Value | File:Line |
|---|---|---|
| `DefaultDrainGracePeriod` | 5s | failure.go:22 |
| `crashLoopBaseDelay` | 10s | failure.go:25 |
| `crashLoopMaxDelay` | 5min | failure.go:28 |
| `defaultCircuitBreakerThreshold` | 10 | failure.go:33 |
| `defaultCircuitBreakerCooldown` | 10min | failure.go:38 |
| `defaultMaxReplacementsPerCycle` | 11 (5 ops per replacement since M241) | failure.go:52 |
| `defaultMaxDrainsPerCycle` | 10 | failure.go:58 |
| `defaultMaxRecoveriesPerCycle` | 10 | failure.go:65 |
| `maxFailureControllerChangesPerCycle` | 58 | failure.go:71 |

---

## 6. Node Failure (controllers/nodefailure.go)

### NodeFailureController.Reconcile → entry point
```
NodeFailureController.Reconcile(ctx, facts)                  :92
├── parseNodeLeaseTimestamps(facts)                          :132
│   └── reads lease/node/{nodeID} → lastHeartbeatMillis
│
├── parseCurrentNodeStates(facts)                            :149
│   └── collectStringValuesBySuffix(facts, observed/node/, "state")
│
├── identifyUnreachableNodes(now, heartbeats, states)        :156
│   ├── FOR EACH node:
│   │   ├── unreachable + fresh heartbeat → RECOVERED
│   │   │   └── PUT observed/node/{id}/state = "alive"
│   │   ├── alive + stale heartbeat → UNREACHABLE
│   │   │   └── PUT observed/node/{id}/state = "unreachable"
│   │   └── already unreachable → add to set
│   └── cap node state changes to MaxNodeStateChangesPerCycle (12)
│
├── markInstancesOnUnreachableNodesAsFailed(facts, set, budget) :219
│   ├── reads placement/instance/{id} → nodeID
│   ├── FOR EACH running/pending/starting/crash-loop-backoff instance on unreachable node (isActiveInstanceState):
│   │   └── PUT derived/instance/{id}/node_failure = "true"
│   └── capped by remaining budget
│
└── cleanupStaleNodeFailureMarkers(facts, set, budget)       :270
    └── FOR EACH node_failure marker where node is alive:
        └── DELETE derived/instance/{id}/node_failure
```

### Constants
| Name | Value | File:Line |
|---|---|---|
| `types.DefaultNodeLeaseTimeout` | 30s | types/node_state_conversion.go |
| `defaultMaxTotalChangesPerCycle` | 58 | nodefailure.go:29 |
| `defaultMaxNodeStateChangesPerCycle` | 12 | nodefailure.go:35 |

---

## 7. Init Phase Derivation (controllers/init.go)

### InitController.Reconcile → entry point
```
InitController.Reconcile(ctx, facts)                         :46
├── countDesiredInitSteps(facts)                             :80
│   └── scans desired/service/{svc}/init/{n}
│       → map[service]stepCount
│
├── mapInstancesToServices(facts)                            :103
│   └── reads observed/instance/{id}/service
│       → map[instanceID]serviceName
│
├── collectObservedInitStepStates(facts)                     :120
│   └── reads observed/instance/{id}/init/step/{n}/state
│       → map["instanceID/stepIndex"]state
│
├── collectCurrentInitPhases(facts)                          :142
│   └── reads derived/instance/{id}/init/phase
│
└── FOR EACH instance with init steps:
    ├── deriveInitPhase(id, stepCount, stepStates)           :159
    │   ├── all "succeeded"  → InitPhaseComplete
    │   ├── any "failed"     → InitPhaseFailed
    │   ├── any "running"    → InitPhaseRunning
    │   └── no observations  → InitPhasePending
    │
    └── IF derivedPhase != currentPhase:
        └── PUT derived/instance/{id}/init_phase = phase
```

---

## 8. Garbage Collection (controllers/instance_gc.go)

### InstanceGCController.Reconcile → entry point
```
InstanceGCController.Reconcile(ctx, facts)                   :73
├── parseInstanceFieldsFromFacts(facts)
├── buildInstanceMapsFromFields(fieldsByInstanceID)
├── parseEffectiveServiceFacts(facts)
├── countRunningInstancesByService(serviceByID, stateByID)   :156
│
├── FOR EACH instance in stateByInstanceID:
│   ├── IF serviceName == "" (orphaned):
│   │   └── add to candidates unconditionally
│   ├── skip if state != stopped AND state != failed
│   ├── IF service has no desired count (deleted):
│   │   └── treat as desiredCount=0 → eligible
│   ├── skip if running < desired for service
│   ├── skip if created-at < retention (10min)
│   └── add to candidates
│
├── sort candidates by instanceID
│
└── FOR EACH candidate (max 4 per cycle):
    └── buildInstanceDeletionChanges(id, facts)              :174   one change group "gc-{id}", fenced by the runner
        └── types.SelectInstanceKeys(id, facts) (types/instance_keys.go:40)   the one selector (M296 D12)
            ├── observed/instance/{id} and observed/instance/{id}/…   (scanned, exact boundary: a1 is not a10)
            ├── derived/instance/{id}/…                               (scanned, the job marker included)
            ├── placement/instance/{id}                               (scanned; its value names the node)
            ├── network/allocation/{id}                               (unguarded; agents leave it, M267 3f B3)
            └── placement/node/{node}/{id}                            (unguarded)
```

### The same keys in /api/gc and the tenant collector (M296 D12)
```
/api/gc executeInstanceGarbageCollection → deleteGCInstanceFenced (api/handler_gc.go:59, :127)
DeleteTenantResources → deleteInstanceAtomically (tenant/garbage_collector_instances.go:80)
└── types.SelectInstanceKeys → types.DeleteInstanceFenced (types/instance_keys.go:75)
    ├── store.BuildFencedDeletion: each scanned key compared at its scanned revision, all keys deleted
    ├── compares + deletes > store.TransactionOperationLimit (128) → errInstanceTooLargeToDelete
    ├── compares fail → ErrInstanceChangedSinceScan (callers: errors.Is → Info, skipped)
    └── one transaction per instance; any error leaves the instance whole and is reported (logged, not
        counted; other failures at Warn in /api/gc, Error in the collector, D15); never split, never key by key
integration/TestInstanceDeletersRemoveTheSameKeys compares the three deleters.
```

### Constants
| Name | Value | File:Line |
|---|---|---|
| `defaultGCRetentionPeriod` | 10min | instance_gc.go:21 |
| `defaultMaxGCDeletionsPerCycle` | 4 | instance_gc.go:26 |

---

## 9. Instance State Values (types/state.go)

| State | Value | Written By |
|---|---|---|
| `InstancePending` | `"pending"` | InstanceController |
| `InstancePulling` | `"pulling"` | Agent (ensureImageAvailable) |
| `InstanceImagePullBackoff` | `"image-pull-backoff"` | Agent (recordImagePullFailure) |
| `InstanceWaitingForSecrets` | `"waiting-for-secrets"` | Agent (recordSecretDeliveryWait, M174) |
| `InstanceCrashLoopBackoff` | `"crash-loop-backoff"` | Agent (beginCrashLoopWait via recordInstanceExit / recordInstanceStartFailure, M233/M238) |
| `InstanceStarting` | `"starting"` | Agent (observeInstanceState) |
| `InstanceRunning` | `"running"` | Agent (observeInstanceState) |
| `InstanceFailed` | `"failed"` | Agent (handleInstanceStartError, start error without ProcessFailed); node failure controller |
| `InstanceStopped` | `"stopped"` | Derived (controller_stopped marker) |

### Effective State Resolution (helpers.go:198)
```
IF controller_stopped == "true" → InstanceStopped
IF node_failure == "true"       → InstanceFailed
ELSE                            → observed/instance/{id}/state value
```

---

## 10. Init Step Detail

### Init Step Types
| Type | Mechanism | Default Retries | Source |
|---|---|---|---|
| **exec** | `runtime.ExecInit(image, ExecSpec)` | 0 (no retries) | init.go:209 |
| **connection** | DNS resolve → TCP dial to host:port | 30 retries | init.go:310 |

### Init Step Backoff (init.go:22-32)
| Parameter | Value |
|---|---|
| Base delay | 1s (`initStepBackoffBaseDelay`) |
| Max delay | 30s (`initStepMaxBackoffDelay`) |
| Formula | `1s * 2^(attemptCount-1)`, capped at 30s |

### Init Phase Values (types/state.go)
| Phase | Meaning | Key |
|---|---|---|
| `"pending"` | Not started yet | `derived/instance/{id}/init_phase` |
| `"running"` | At least one step in progress | `derived/instance/{id}/init_phase` |
| `"complete"` | All steps succeeded | `derived/instance/{id}/init_phase` |
| `"failed"` | A step permanently failed | `derived/instance/{id}/init_phase` |

---

## 11. Probe Configuration Defaults (agent/probes.go:20-36)

| Parameter | Default | Store Key |
|---|---|---|
| interval | 10s | `desired/service/{svc}/probe/{type}/interval` |
| timeout | 2s | `desired/service/{svc}/probe/{type}/timeout` |
| failureThreshold | 3 | `desired/service/{svc}/probe/{type}/failure_threshold` |
| successThreshold | 1 | `desired/service/{svc}/probe/{type}/success_threshold` |
| initialDelay | 0s | `desired/service/{svc}/probe/{type}/initial_delay` |

### Probe Types
| Type | Gate | Failure Effect | Success Effect |
|---|---|---|---|
| **Startup** | Blocks liveness + readiness | FailureController replaces | Unlocks other probes |
| **Liveness** | Requires startup succeeded | Drain → replace | Healthy |
| **Readiness** | Requires startup succeeded | Removed from endpoints | Included in endpoints |

---

## 12. Image Pull Failure Backoff (agent/agent.go:50-57)

| Parameter | Value |
|---|---|
| Base delay | 10s (`imagePullBaseDelay`) |
| Max delay | 5m (`imagePullMaxDelay`) |
| Pull timeout | 5m per attempt (`imagePullTimeout`) |
| Formula | `backoff.Delay(10s, 5m, attempts)` = `10s * 2^(attempts-1)`, capped at 5m |

---

## 12b. In-Place Restart Back-off (agent/crash_loop_backoff.go, M233)

Flow 33 in design/runtime-invariant-flows.md. Called from `executeReconciliationCycle` when a desired instance has no running container.

```
reconcileInstanceWithoutRunningContainer(instanceInfo, runtimeStatus, containerExited)
├── retryAfterStartFailure = entry exists && entry.startFailed   [last attempt's process could not start, M238]
├── (containerExited || retryAfterStartFailure) && forgetOldIncarnationBackoff   [M241 2f]
│   └── findOutdatedContainer [agent.go]: earlier incarnation (M339) or observed image ≠ recorded
│       → the ID was re-created: drop the back-off entry, treat as a
│       missing container (start the recorded image at once, no exit recorded, no restart
│       counted). The config hash has no image input, so hasConfigChangedSinceStart never
│       ended this wait before (testbed: 1m20s, up to the 5 min cap)
├── containerExited || retryAfterStartFailure:
│   └── isExitedInstanceDueForRestart  [false → return]
│       ├── no crashLoopBackoffs entry → true (agent restarted: restart once)
│       ├── entry.waiting == false → recordInstanceExit → false
│       │   └── beginCrashLoopWait("exited with code N", exitReasonChanges(status))  [exit code != 0]
│       ├── now < retryAfter → hasConfigChangedSinceStart ? (drop entry → true) : false
│       └── now >= retryAfter → true
├── otherwise (container missing): entry.waiting = false (the next exit is a new one)
├── reconcileDesiredInstance → attempted bool       [section 3; false on any bail-out or a start error published failed]
│   ├── started (startInstanceAndPublishState) → recordInstanceStarted   [entry.waiting = false, startFailed = false, lastStartedAt = now]
│   ├── process could not start (handleInstanceStartError, StartError.ProcessFailed, M238)
│   │   ├── instanceFacts.writeGuarded(image, config-hash)              [so hasConfigChangedSinceStart compares with this attempt]
│   │   └── recordInstanceStartFailure(processError)          [runc `exec: "…": …`]
│   │       ├── ensureCrashLoopBackoffEntry
│   │       ├── beginCrashLoopWait(processError, exitReasonChange(processError))  [reset from the previous lastStartedAt]
│   │       └── entry.startFailed = true ; lastStartedAt = now
│   └── false → return: no count, entry stays waiting with its past retryAfter, so the next
│       cycle retries without recording a new exit; the bail-out's own state and reason
│       (image-pull-backoff, waiting-for-secrets, init, volumes) stay visible
└── attempted && (containerExited || retryAfterStartFailure)
    → incrementRestartCountInStore   [observed/instance/{id}/restarts, read +1, instanceFacts.writeGuarded (guarded)]

beginCrashLoopWait(instanceInfo, entry, exitDescription, exitFacts…)  [crash_loop_backoff.go:164]
├── now - lastStartedAt >= crashLoopResetPeriod → attempts = 0
├── attempts++ ; retryAfter = now + backoff.Delay(base, max, attempts) ; waiting = true
└── publishInstanceStateToStore(crash-loop-backoff, ONE guarded TXN with:  [M267 3e]
        status_reason "{exitDescription}; restarting in 40s",
        last_exit = exitDescription  [kept after the restart; rollback reason, M241],
        exitFacts (exit-reason))

cleanupStaleCrashLoopBackoffs(desiredByID)   [end of the cycle: drop entries of instances not placed here]
cleanupStaleUncommittedStartFacts(desiredByID)   [same, for carried start facts (M267 3g R6-4)]
cleanupStaleImageFallbackLogs(desiredByID)   [same, for the once-per-instance image fallback log (M241)]
```

| Parameter | Value |
|---|---|
| Base delay | 10s (`crashLoopBaseDelay`, agent field `crashLoopBaseDelay`) |
| Max delay | 5m (`crashLoopMaxDelay`) |
| Reset after clean run | 10m (`crashLoopResetPeriod`) |
| Formula | `backoff.Delay(base, max, attempt)`, shared with image pull and `calculateCrashLoopBackoff` |

---

## 13. Token Revocation Points

| Location | Trigger | Source |
|---|---|---|
| Init failure | Before BAIL | agent.go:732 |
| Volume attach failure | Before BAIL | agent.go:745 |
| Start failure | In handleInstanceStartError (both outcomes) | agent.go |
| Cleanup | In teardownStaleInstance (cleanupUndesiredInstance, cleanupStoppedStaleInstance) | agent.go:1084 |

Instance data removal (M234): `cleanupUndesiredInstance` and `cleanupStoppedStaleInstance` call `removeInstanceDataIfSupported` after the stop → `runtime.InstanceDataRemover.RemoveInstanceData` (containerd: deletes `/var/lib/ccattler/logs/<id>/`, current and previous run logs). `Stop` itself no longer deletes the log directory.

### Agent cleanup of a container that left the node (M267 D2, D4)
```
executeReconciliationCycle: container not in this node's desired set
├── running → cleanupUndesiredInstance(id, cycleView)       agent.go
│             removeContainer = stopInstanceWithGracePeriod with the pre_stop command (returns its error, M326)
│             the hook and the runtime's stop run in carryOutStop beside the loop; errStopUnderWay until they
│             ended, and the teardown returns. A later or the same cycle takes the result up (M381, Flow 50)
└── exited  → cleanupStoppedStaleInstance(id, cycleView)    agent.go
              removeContainer = stopInstanceWithGracePeriod (no hook; "not running" includes paused, M358)
    (a container whose state cannot be read takes the running path)
    unconfirmed removal → RETURN after volume step B: logs, IP, token, state and claim kept (M358 D3)
    both: teardownStaleInstance(id, cycleView, removeContainer)   agent.go
          cycleView = this cycle's placement result + runtime list (newCycleView, M326)
    ├── FIRST, before anything is removed:
    │   isInstanceMovedToAnotherNode(id) → (moved, rev, err) agent.go:1203
    │   ├── GET placement/instance/{id}: not found → false; error → error; this node → false
    │   └── isControllerStopped(id)                         agent.go:1224
    │       GET derived/instance/{id}/controller_stopped: not found → false; error → error;
    │       value "true" → true (controller stop → not a move); else moved
    ├── read error → RETURN: container, local state and store untouched, WARN "cannot read
    │                where the stale instance is placed, leaving its container until the next
    │                cycle"; the container is still stale next cycle, so the whole cleanup retries
    ├── volume step A (M326, with a storage provider): planVolumeReleases(id, cycleView)
    │   READ observed/volume/ at ONE revision (ReadVolumeRecords; error → RETURN, container untouched; independent of
    │   observed/instance/{id}/service, which the instance GC may have deleted); per exclusive record on this node naming id,
    │   attached|detaching: a consumer on this node (placed, has a container, declares the volume; lowest ID) →
    │   hand-over TXN (record + the consumer's placement and declaration), else attached → release TXN (state detaching);
    │   refused or error → RETURN, container kept, the next cycle decides again from fresh reads
    ├── drop local resource/backoff tracking and uncommittedStartFacts[id]; instanceFactWriter.deleteUnlessPlacedElsewhere(pull-status)
    │   (TXN on placement/instance/{id}'s revision; kept while placed on another node: keyed by ID, M267 B2, 3e)
    ├── revoke token, removeContainer() (error kept), volume step B finishVolumeReleases (container gone and removal
    │   error nil → fresh read, provider DetachVolume, finalize TXN: state available, DEL instance; any failure leaves
    │   `detaching` and the volume pending for the sweep; shared: DEL attachment/{node}/{id}), removeInstanceDataIfSupported
    ├── publishRemovedInstanceState(id, moved, rev)         agent.go:1127
    │   ├── moved     → markMovedInstancePending(id)        agent.go:1156
    │   │   GET observed/instance/{id}/node: missing or another node → nothing (the target
    │   │     published); GET state: stopped → nothing (final)
    │   │   TXN compare node revision + state revision → PUT state = pending,
    │   │     DELETE observed/instance/{id}/probe/readiness; lost → nothing (target won)
    │   │   (no backend during the gap; stopped is final since M241 and would make the
    │   │    instance controller replace a moved instance)
    │   └── not moved → TXN compare placement/instance/{id} revision the move check read
    │                   (0: absent) → PUT state = stopped (scale-down, controller stop, no
    │                   placement); lost (placed elsewhere during pre_stop/grace, 3f P2) →
    │                   isInstanceMovedToAnotherNode again: moved → markMovedInstancePending (3g R6-3);
    │                   read error → WARN, state left (3h R7-5)
    ├── probe cleanup
    └── releaseStaleInstanceNetwork(id)
        ReleaseIP (node-local); instanceFactWriter.deleteUnlessPlacedElsewhere(network/allocation/{id},
        kept while placed on another node: keyed by ID only, M267 B2, 3e)
```

---

## Reverse Index (who calls this function?)

| Function | Called By |
|---|---|
| `parseEffectiveServiceFacts` | InstanceController.Reconcile, InstanceGCController.Reconcile |
| `parseInstanceFieldsFromFacts` | InstanceController.Reconcile, FailureController.Reconcile, EndpointController.Reconcile, InstanceGCController.Reconcile, EvictionController.Reconcile, NodeFailureController (via markInstances) |
| `buildInstanceMapsFromFields` | InstanceController.Reconcile, InstanceGCController.Reconcile |
| `effectiveInstanceState` | buildInstanceMapsFromFields, processInstanceForRecovery, markInstancesOnUnreachableNodesAsFailed |
| `stateWithControllerStop` | buildDesiredEndpoints, isInstanceWaitingForPlacement (M262) |
| `stopAndReplace` | processInstanceForRecovery (failed, startup-probe-failed, drain-elapsed) |
| `calculateCrashLoopBackoff` | processInstanceForRecovery |
| `buildInstanceDeletionChanges` | InstanceGCController.Reconcile |
| `reconcileDesiredInstance` | executeReconciliationCycle (agent) |
| `executeInitializationSteps` | reconcileDesiredInstance |
| `runConnectionProbe` | executeInitStep (connection type) |
| `runInitCommand` | executeInitStep (exec type) |
| `resolveConnectionAddress` | runConnectionProbe |
| `observeInstanceState` | executeReconciliationCycle (running path), startInstanceAndPublishState |
| `reconcileInstanceWithoutRunningContainer` | executeReconciliationCycle (no running container) |
| `isExitedInstanceDueForRestart` | reconcileInstanceWithoutRunningContainer |
| `forgetOldIncarnationBackoff` | reconcileInstanceWithoutRunningContainer (exited or start-failed container, M241 2f) |
| `findOutdatedContainer` | replaceOutdatedContainer, forgetOldIncarnationBackoff |
| `recordInstanceExit` | isExitedInstanceDueForRestart |
| `recordInstanceStartFailure` | handleInstanceStartError (StartError.ProcessFailed, M238) |
| `beginCrashLoopWait` | recordInstanceExit, recordInstanceStartFailure |
| `recordInstanceStarted` | startInstanceAndPublishState |
| `ensureCrashLoopBackoffEntry` | recordInstanceStarted, recordInstanceStartFailure |
| `handleInstanceStartError` | startInstanceAndPublishState |
| `instanceConfigHashChange` / `instanceImageChange` | startInstanceAndPublishState (start publish), handleInstanceStartError (M267 3e) |
| `replaceOutdatedContainer` | reconcileRunningInstance (before detectConfigChange; M241 2e.1, M339) |
| `instanceFactWriter.writeGuarded` | every agent write of observed/instance/{id}/* outside a publish (Agent, ProbeScheduler, NodeReporter each hold an instanceFactWriter; M267 3e, 3f), and the host-port overflow (preparePublishChangesWithHostPorts, 3g); returns whether every chunk committed |
| `preparePublishChangesWithHostPorts` | publishInstanceStateWithIPHandling (the state publish's changes with the host ports that fit; host ports beyond the publish's room written first after a `starting` publish with the identity facts, which the final publish then leaves out; M267 3g R6-1, 3h R7-1, 3i R8-1, 3j S1) |
| `instanceIdentityChanges` | publishInstanceStateWithIPHandling (marker, service, ip, allocation: put; without an IP deleted only under clearUnresolvedIP, M278; also the starting publish, M267 3i) |
| `cleanupStaleUncommittedStartFacts` | executeReconciliationCycle (after cleanupStaleCrashLoopBackoffs; M267 3g R6-4) |
| `newContainerdTaskStartError` / `extractRuncProcessExecFailure` | ContainerdRuntime.Start (create task, start task) |
| `hasConfigChangedSinceStart` | isExitedInstanceDueForRestart, detectConfigChange |
| `incrementRestartCountInStore` | reconcileInstanceWithoutRunningContainer |
| `publishInstanceStateWithIPHandling` | publishInstanceStateToStore (keepUnresolvedIP), startInstanceAndPublishState (clearUnresolvedIP: just started here, M278), publishRunningInstance (running path; clearUnresolvedIP while uncommittedStartFacts[id] exists, else keepUnresolvedIP, M278 R2.2) |
| `publishInstanceStateToStore` | (keepUnresolvedIP → publishInstanceStateWithIPHandling, M278) handleInstanceStartError, beginCrashLoopWait, recordSecretDeliveryWait, recordImagePullFailure, ensureImageAvailable (pulling), prepareInstanceSecretMaterial (pending) — every caller passes the facts of the same publish as sameCycleFacts, and the start and running paths their host ports (others nil, 3g); returns true when committed (M267 3e) |
| `publishRunningInstance` | executeReconciliationCycle (running path, M267 3e) |
| `recordPendingWithReason` | recordPendingConcurrently, from retryFailedRecords, recordMissingContainers (start of a cycle) and withdrawFromService (agent stop, before any container stop; M379) |
| `recordMissingContainers` | executeReconciliationCycle |
| `initStepChanges` | executeInitializationSteps, executeInitStep (M267 3f S1) |

---

## Diagnostic: "Why Is My Instance Stuck?"

### Stuck in `pending`
1. InstanceController hasn't run — check `observed/instance/{id}/state` exists
2. Scheduler can't place — check `derived/scheduler/unplaced/{id}/reason`
3. Stuck in scheduler queue — scheduler watches observed/instance/

### Stuck in `pulling`
1. Image pull in progress — check status-reason
2. Registry unreachable — node can't reach registry
3. Auth failure — check image_pull_secret

### Stuck in `image-pull-backoff`
1. Check `observed/instance/{id}/pull-status` JSON
2. Bad image reference — typo or missing tag
3. Expired registry auth

### Stuck in `waiting-for-secrets`
1. Check `observed/instance/{id}/secret-wait` JSON (reason, secrets, next_retry)
2. `api_unreachable` — agent cannot reach `--api-server` (retry 2s…30s)
3. `not_authorized` — missing grant for a mounted, connection or pull secret; wrong node; node disabled or not enrolled
4. `secret_missing` — granted secret has no value (`cca secret set`)
5. `delivery_not_configured` — agent has no node certificate or API address

### Stuck in `crash-loop-backoff`
1. Check `observed/instance/{id}/status-reason` (exit code and wait) and `exit-reason`
2. `observed/instance/{id}/restarts` counts the in-place restarts
3. The wait is in agent memory only (section 12b); a config/secret change ends it
4. A restart that bails out (pull failure, secrets, init, volumes) shows that state instead; it is not counted as a restart or a new exit

### Stuck in `starting`
1. runtime.Status() returning error — container may be running
2. Container exited immediately — status sees no task
3. etcd timeout — publishInstanceStateToStore PUT failed silently

### Stuck in init step (status-reason shows `init:N/M`)
1. Connection probe failing — target not running or DNS not resolving
2. Exec step failing — init command returning non-zero
3. Backoff — 1s, 2s, 4s, 8s, 16s, 30s cap
4. Max retries exceeded — permanent failure

### Running but not `ready`
1. Startup probe pending — check probe/startup
2. Readiness probe failing — check probe-progress

### Running but `unhealthy`
1. Liveness probe failing — drain → replace after threshold
