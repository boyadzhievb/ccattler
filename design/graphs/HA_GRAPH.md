# CCattler HA Call Graph Reference

Machine-readable function call index for the HA control plane: leader election,
HARunner, controller lifecycle, and failover. Purpose: avoid re-reading source
files to trace HA flow. Load this file instead.

## Leader Election (controllers/leader.go)

### LeaderElection.Run → entry point
```
LeaderElection.Run                                  [controllers/leader.go:131]
├── tryAcquireOrRenew                               [immediate, first tick]
└── FOR EACH ticker.C (every renewInterval=5s):
    ├── tryAcquireOrRenew                           [on tick]
    └── ON ctx.Done:
        ├── handOverLeadership                      [server stop, Flow 49]
        └── return ErrControllersStillRunning (lease kept), else ctx.Err()
```

### tryAcquireOrRenew → acquire or renew lease
```
tryAcquireOrRenew                                   [controllers/leader.go:168]
├── mutex.Lock
├── now = time.Now()                                [before the transaction: written into the lease]
├── IF isLeader:
│   └── renewLeaseWithCAS(now)                      [renew path]
│
├── mayTakeLeadership                               [older servers, M370 D12]
├── store.Get("leader/controlplane")
│   ├── IF err (no lease):
│   │   └── acquireLease(now)                       [fresh acquisition]
│   │
│   └── IF lease found:
│       ├── parseLeaseTimestamp(leaseFact.Value)
│       ├── leaseAge = now - leaseTimestamp
│       └── IF leaseAge > leaseDuration:
│           ├── store.Transaction                   [CAS: expired lease takeover]
│           │   ├── Compare: leaderLeaseKey.revision == leaseFact.Revision
│           │   └── Then: Put(leaseKey, now) + Put(holderKey, nodeID)
│           └── IF ok: becomeLeader(now)
└── mutex.Unlock
```

### acquireLease → first-time lease creation
```
acquireLease(now)                                   [controllers/leader.go:248]
├── store.Transaction                               [CAS: revision==0, key must not exist]
│   ├── Compare: leaderLeaseKey.revision == 0
│   └── Then: Put(leaseKey, now) + Put(holderKey, nodeID)
├── IF err → log WARN, return
└── IF ok: becomeLeader(now)

becomeLeader(writtenAt)                             [controllers/leader.go:238]
├── isLeader = true
├── lastSuccessfulRenewal = writtenAt
└── onAcquired()                                    [→ HARunner.startControllers]
```

### renewLeaseWithCAS → leader renews lease
```
renewLeaseWithCAS(writtenAt)                        [controllers/leader.go:272]
├── store.Get("leader/controlplane/holder")
│   └── IF err → handleTransientRenewalFailure(ctx, "holder read failed")
├── IF holderFact.Value != nodeID:
│   └── relinquishLeadership("holder changed")
├── store.Transaction                               [CAS: holder revision matches]
│   ├── Compare: holderKey.revision == holderFact.Revision
│   └── Then: Put(leaseKey, writtenAt)
├── IF txnErr → handleTransientRenewalFailure(ctx, "CAS transaction error")
├── IF !renewed → relinquishLeadership("CAS failed")
└── ELSE → lastSuccessfulRenewal = writtenAt
```

### handleTransientRenewalFailure → tolerates brief etcd hiccups
```
handleTransientRenewalFailure(ctx, reason)          [controllers/leader.go:301]
├── IF ctx.Err() → return                           [server stop: handOverLeadership decides, Flow 49]
├── sinceLast = time.Since(lastSuccessfulRenewal)
├── IF sinceLast > leaseDuration:
│   └── relinquishLeadership(reason + " exceeded lease duration")
└── ELSE:
    └── log WARN "transient renewal failure, retaining leadership"
```

### relinquishLeadership → give up leader role
```
relinquishLeadership(reason)                        [controllers/leader.go:317]
├── isLeader = false
├── log WARN "lost leadership during renewal"
└── onLost()                                        [→ HARunner.stopControllers]
```

### handOverLeadership → server stop (Flow 49)
```
handOverLeadership(ctx)                             [controllers/leader.go:327]
├── mutex.Lock
├── IF !isLeader → return nil
├── endLeaderWork                                   [controllers/leader.go:344]
│   ├── onStopping(controllerStopWait())            [→ HARunner.stopControllersWithin]
│   │     controllerStopWait [:356] = max(0, min(10s, lastSuccessfulRenewal + leaseDuration - now - 2s))
│   └── (onStopping nil: onLost, counts as ended)
├── IF not ended → LOG ERROR, return ErrControllersStillRunning   [no release; isLeader stays]
├── releaseLease(ctx)                               [controllers/leader.go:364]
│   ├── context.WithTimeout(context.WithoutCancel(ctx), 5s)
│   ├── store.Get("leader/controlplane/holder")     [missing → WARN; error → ERROR; other holder → WARN, named]
│   └── deleteLease(holderRevision)                 [controllers/leader.go:383]
│       ├── store.Transaction: Compare holderKey.revision; Delete(leaseKey) + Delete(holderKey)
│       └── error → ERROR; compare failed → WARN with holder; else INFO "released leadership"
└── isLeader = false
```

## HARunner (controllers/ha_runner.go)

### NewHARunner → constructor
```
NewHARunner(factStore, nodeID, metrics, leadershipPrecondition, controllers...) [controllers/ha_runner.go:67]
├── leadershipPrecondition.Check == nil → panic (required: a wiring error, R5-I1; cmd/cca passes
│   controllers.LeadershipConversionsPrecondition, tests an explicit no-op)
├── create HARunner{factStore, controllers, metrics, leadershipPrecondition, preconditionBackoff (1s doubling to 1min)}
└── NewLeaderElection(factStore, LeaderElectionConfig{
        NodeID:     nodeID,
        OnAcquired: haRunner.startControllers,
        OnLost:     haRunner.stopControllers,
        OnStopping: haRunner.stopControllersWithin,
    })
```

### HARunner.Run → entry point
```
HARunner.Run(ctx)                                   [controllers/ha_runner.go:100]
├── awaitPendingOperation()                         [mutex.Lock/Unlock, blocks until start/stop done]
└── election.Run(ctx)                               [blocks until ctx cancelled; passes its error on]
```

### startControllers → called by OnAcquired callback
```
startControllers()                                  [controllers/ha_runner.go:125]
├── mutex.Lock (released on return: never held across the precondition retry)
├── IF cancelRunner != nil → return                 [already running, guard]
├── controllerCtx = context.WithCancel(context.Background())   [cancelled by stopControllersWithin]
├── NewRunner(factStore, controllers...)
├── runner.SetMetricsCollector(metrics)             [runner records per-controller metrics]
├── IF eventLog != nil:
│   └── runner.SetEventLog(eventLog)
├── runnerDone = make(chan struct{})
└── go func (returns at once, so the election loop keeps renewing the lease):   [goroutine]
    ├── defer close(runnerDone)
    └── runAfterPreconditionSucceeds(controllerCtx, leadershipPrecondition, preconditionBackoff, start)
        │                            [controllers/precondition_gate.go:64; failures logged under precondition.Name, R5-N7]
        ├── precondition retried with back-off until it succeeds or controllerCtx ends
        │   (leadership lost → no controllers start; the server's precondition is the M243 D9
        │   migration, so bare values an older leader wrote are migrated first)
        └── on success: start() → log "controllers started (leader)"; runner.Run(controllerCtx)
```

### stopControllers / stopControllersWithin → end the controllers
```
stopControllers()                                   [controllers/ha_runner.go:160]  (OnLost)
└── stopControllersWithin(10s)

stopControllersWithin(stopWait) bool                [controllers/ha_runner.go:166]  (OnStopping)
├── mutex.Lock
├── IF cancelRunner == nil → return true
├── cancelRunner()                                  [cancels the precondition retry or the controllers]
├── select:
│   ├── <-runnerDone → log "controllers stopped", ended = true
│   └── <-time.After(stopWait) → log ERROR "controllers did not stop in time", ended = false
├── cancelRunner = runner = runnerDone = nil
└── return ended
```

### Runner metrics recording (replaces removed metricsWrappedController)
```
Runner.computeReconciliationChanges(ctx, ...)       [controllers/runner.go:533]
├── startTime = time.Now()
├── invokeControllerReconcile(ctx, ...)             [delta path or full Reconcile]
└── IF metricsCollector != nil:
    └── metrics.RecordReconciliation(name, duration, len(changes), err)
```
The wrapper was removed because it hid the optional PostCommitController and
DeltaController interfaces from the runner's type assertions, so post-commit
operations never executed under HARunner (production server mode).

## Controller Runner (controllers/runner.go)

### Runner.Run → starts all controllers
```
Runner.Run(ctx)                                     [controllers/runner.go:207]
├── context.WithCancel(ctx)
├── IF eventLog != nil:
│   ├── NewEventProjector(store, eventLog)
│   └── go eventProjector.Run(childCtx)             [goroutine]
├── FOR EACH controller:
│   └── go runSingleController(childCtx, controller) [goroutine]
├── select:
│   ├── <-ctx.Done → firstError = ctx.Err()
│   └── err from controllerErrors channel
├── cancelChildren()
└── waitGroup.Wait()
```

### runSingleController → retry with backoff
```
runSingleController(ctx, controller)                [controllers/runner.go:249]
└── FOR attempt 0..∞:
    ├── runControllerLoop(ctx, controller)
    ├── IF ctx.Err() → return
    ├── delay = backoff[attempt]                    [100ms, 500ms, 1s, 2s, 5s, 30s]
    ├── log WARN "controller failed, retrying"
    └── time.After(delay)
```

### runControllerLoop → watch + reconcile
```
runControllerLoop(ctx, controller)                  [controllers/runner.go:285]
├── setupControllerWatches(watchCtx, controller, trigger, watchLost, deltaBuffer)
│   └── FOR EACH prefix in controller.Watch():
│       ├── store.Watch(prefix, {Prefix: true})
│       └── go forwardWatchEvents(...)              [goroutine]
├── executeReconciliationCycle(ctx, controller, nil) [initial]
└── runReconcileSelectLoop(ctx, controller, trigger, watchLost, deltaBuffer)
    └── select:
        ├── reconcileTrigger → debounce(50ms) → executeReconciliationCycle
        ├── resyncTicker(30s) → executeReconciliationCycle
        └── watchLost → return error → restart controller
```

### executeReconciliationCycle → optimistic concurrency retries
```
executeReconciliationCycle(ctx, controller, deltaEvents) [controllers/runner.go:420]
└── FOR attempt 0..4:
    ├── attemptSingleReconciliation(ctx, controller, events)
    │   ├── scanFactsForController → allFacts[]
    │   ├── computeReconciliationChanges → changes[]
    │   │   ├── IF deltaEvents + DeltaController:
    │   │   │   └── ReconcileDelta(ctx, facts, events)
    │   │   └── ELSE:
    │   │       └── controller.Reconcile(ctx, facts)
    │   ├── enforceWriteDomain(controllerName, changes)
    │   ├── dropUnchangedPuts(changes, allFacts)  [byte-equal scanned puts dropped; none left →
    │   │   post-commit operations, no transaction; M266 D2]
    │   ├── validateAndCapChanges(controllerName, changes)
    │   └── store.Transaction(compares, operations, nil)
    ├── IF !conflictDetected → return nil
    └── ELSE → backoff (10ms–500ms + jitter), retry
```

## Server Startup (cmd/cca/command_server.go)

### startControllersWithLeaderElection → production HA path
```
startControllersWithLeaderElection(ctx, factStore, eventLog, config) <-chan struct{} [cmd/cca/command_server.go:447]
├── IF cloudProviderName != "": createCloudProvider(ctx, name, region)   (nil: no cloud controllers)
├── serverControllers(leaderElectedRunner, deps)    [cmd/cca/server_controllers.go:41, M265 P1]
│     (also the source of startAPIAuthorizationSync's runner: serverControllers(apiAuthorizationSyncRunner,
│      {apiAuthorizer}) → [NewAuthController(apiAuthorizer)], command_server.go:1001; and of
│      TestEveryServerControllerWatchFitsOneSnapshotRead)
├── coreControllers()                               [cmd/cca/helpers.go:293]
│   ├── NewInstanceController()
│   ├── NewScheduler()
│   ├── NewEndpointController()
│   ├── NewFailureController()
│   ├── NewAutoscaleController()
│   ├── NewIntentResolverController()
│   ├── NewRolloutController()
│   ├── NewInitController()
│   ├── NewStatefulDNSController()
│   ├── NewStatefulVolumeController()
│   ├── NewRouteController()
│   ├── NewEvictionController()
│   ├── NewJobController()
│   ├── NewCronController()
│   ├── NewInstanceGCController()
│   └── NewAuditLogGCController()
├── append HA-only controllers:
│   ├── NewNodeFailureController()
│   ├── NewDrainController()
│   ├── NewNetworkController() or NewNetworkControllerWithPool(vipCIDR)
│   ├── NewNetworkPolicyController()
│   ├── NewWarmZeroController()
│   ├── NewStorageController(factStore)
│   ├── NewGateKeyMigrationController(keyringCodec)
│   ├── NewKeyringMigrationController(keyringCodec)
│   └── NewKeyringRotationController(keyringCodec, keyringRetireGrace)
├── IF buildRouteTLSController(...) != nil: the RouteTLSController
├── IF cloudProvider != nil:
│   ├── NewNodeLifecycleController(cloudProvider)
│   ├── NewCloudLoadBalancerController(cloudProvider, factStore)
│   └── NewCloudRouteController(cloudProvider, factStore)
├── NewHARunner(factStore, nodeID, metricsCollector,
│       controllers.LeadershipConversionsPrecondition(factStore), controllerList...)  [:472, R5-I1]
├── haRunner.SetEventLog(eventLog)                                        [:474]
└── return runElectionInBackground(ctx, factStore, haRunner.Run, os.Exit)   [:489; returns at once]
    └── go: controllers.RunControllersAfterResourceMigration(ctx, factStore, start), then close(electionEnded)
        └── runControllersAfterResourceMigration    [controllers/resource_migration.go]
            → runAfterPreconditionSucceeds(ctx, ResourceMigrationPrecondition(store), …)
              [controllers/precondition_gate.go:64]
            ├── MigrateUnitlessResourceRecommendations, retried with back-off (1s doubling to 1min) until it
            │   succeeds or ctx ends (M243 D9, C2); the API server is not blocked
            └── on success: start() → haRunner.Run(ctx)
                ├── election: a standby takes no leadership while security.OlderServers names one (M370 D12)
                ├── each leadership acquisition → startControllers runs the precondition (the migration) before
                │   the runner starts (see startControllers above; D9, review finding 3)
                └── ErrControllersStillRunning → exitProcess(0) at once: no release, no store close (Flow 49)
```

### executeServerCommand → server stop (Flow 49)
```
executeServerCommand                                [cmd/cca/command_server.go:361]
├── signal.NotifyContext + context.AfterFunc(ctx, stop)   [second signal ends the process]
├── printStartupBannerAndAwaitShutdown              [:797, blocks until the signal]
└── closeStoreAfterHandover(store, electionEnded, 20s)    [:511; nil channel without controllers]
    └── store.Close()
```

## Node Failure Detection (controllers/nodefailure.go)

### NodeFailureController.Reconcile
```
NodeFailureController.Reconcile(ctx, facts)         [controllers/nodefailure.go:92]
├── parseNodeLeaseTimestamps(facts)                 [lease/node/* → map[nodeID]int64]
├── parseCurrentNodeStates(facts)                   [observed/node/*/state → map[nodeID]string]
├── identifyUnreachableNodes(currentTime, timestamps, states)
│   ├── FOR EACH node with heartbeat:
│   │   ├── IF unreachable + heartbeat fresh → recovered → Change: state=alive
│   │   ├── IF unreachable + heartbeat stale → add to unreachableNodeSet
│   │   └── IF alive + heartbeat stale → add to unreachableNodeSet
│   └── FOR newly unreachable nodes → Change: state=unreachable
│       [capped at MaxNodeStateChangesPerCycle=12]
├── markInstancesOnUnreachableNodesAsFailed(facts, unreachableNodeSet, budget)
│   ├── parse placement → instanceID→nodeID
│   ├── FOR instances on unreachable nodes (running/pending/starting):
│   │   └── Change: Put derived/instance/{id}/node_failure = "true"
│   └── [capped at remainingBudget]
└── cleanupStaleNodeFailureMarkers(facts, unreachableNodeSet, budget)
    └── Delete derived/instance/{id}/node_failure for instances on recovered nodes
```

## EventProjector (controllers/event_projector.go)

### EventProjector.Run → watch committed state transitions
```
EventProjector.Run(ctx)                             [controllers/event_projector.go:51]
├── watch prefixes:
│   ├── observed/instance/
│   ├── derived/instance/
│   ├── observed/node/
│   ├── placement/instance/
│   └── effective/service/
├── mergedChannel = make(chan Event, 64)
├── FOR EACH prefix:
│   └── go watchAndForward(ctx, prefix, mergedChannel) [goroutine per prefix]
└── processEvents(ctx, mergedChannel)               [blocks, emits semantic events]
```

## Store Key Patterns (HA subsystem reads/writes)

### Leader Election Keys
| Key Pattern | Read By | Written By |
|---|---|---|
| `leader/controlplane` | `tryAcquireOrRenew` | `acquireLease`, `renewLeaseWithCAS` |
| `leader/controlplane/holder` | `renewLeaseWithCAS`, `releaseLease`, `CurrentLeader` | `acquireLease`, `tryAcquireOrRenew` (CAS) |

### Node Failure Keys
| Key Pattern | Read By | Written By |
|---|---|---|
| `lease/node/{nodeID}` | `NodeFailureController.parseNodeLeaseTimestamps` | Agent (heartbeatLoop) |
| `observed/node/{nodeID}/state` | `NodeFailureController.parseCurrentNodeStates` | `identifyUnreachableNodes`, Agent |
| `derived/instance/{id}/node_failure` | Agent (`isInstanceMarkedForSkip`) | `markInstancesOnUnreachableNodesAsFailed` |

## Reverse Index (who calls this function?)

| Function | Called By |
|---|---|
| `LeaderElection.Run` | `HARunner.Run` |
| `tryAcquireOrRenew` | `LeaderElection.Run` (initial + every renewInterval tick) |
| `acquireLease` | `tryAcquireOrRenew` (when no lease exists) |
| `renewLeaseWithCAS` | `tryAcquireOrRenew` (when isLeader) |
| `handleTransientRenewalFailure` | `renewLeaseWithCAS` (on Get error or CAS error) |
| `relinquishLeadership` | `renewLeaseWithCAS` (holder changed/CAS failed), `handleTransientRenewalFailure` (exceeded lease) |
| `handOverLeadership` | `LeaderElection.Run` (on ctx.Done) |
| `endLeaderWork`, `releaseLease` | `handOverLeadership` |
| `controllerStopWait` | `endLeaderWork` |
| `deleteLease` | `releaseLease` |
| `becomeLeader` | `tryAcquireOrRenew` (expired lease), `acquireLease` |
| `runElectionInBackground` | `startControllersWithLeaderElection` |
| `closeStoreAfterHandover` | `executeServerCommand` |
| `parseLeaseTimestamp` | `tryAcquireOrRenew` |
| `HARunner.Run` | the start callback of `controllers.RunControllersAfterResourceMigration` (goroutine from `startControllersWithLeaderElection`), after the startup migration succeeds |
| `startControllers` | `LeaderElection.onAcquired` callback |
| `runControllersAfterResourceMigration` | `RunControllersAfterResourceMigration` (server start) |
| `runAfterPreconditionSucceeds` | `runControllersAfterResourceMigration` (server start), `startControllers` goroutine (each leadership acquisition, M243 D9) |
| `LeadershipConversionsPrecondition` | `startControllersWithLeaderElection` → `NewHARunner` (required argument, R5-I1) |
| `ResourceMigrationPrecondition` | `runControllersAfterResourceMigration`, `LeadershipConversionsPrecondition` |
| `security.OlderServers` | `LeaderElection.mayTakeLeadership` (wired by `NewHARunner`), `Server.refuseBesideOlderServers` |
| `stopControllers` | `LeaderElection.onLost` callback (cancels a pending precondition retry too) |
| `stopControllersWithin` | `stopControllers`, `LeaderElection.onStopping` callback |
| `awaitPendingOperation` | `HARunner.Run` (before election start) |
| `Runner.SetMetricsCollector` | `startControllers` (HARunner) |
| `invokeControllerReconcile` | `computeReconciliationChanges` |
| `Runner.Run` | `startControllers` (goroutine, after the leadership precondition), `startControllerRunner` (non-HA path) |
| `runSingleController` | `Runner.Run` (goroutine per controller) |
| `runControllerLoop` | `runSingleController` |
| `setupControllerWatches` | `runControllerLoop` |
| `forwardWatchEvents` | `setupControllerWatches` (goroutine per prefix) |
| `runReconcileSelectLoop` | `runControllerLoop` |
| `executeReconciliationCycle` (server) | `runControllerLoop` (initial), `runReconcileSelectLoop` (on trigger) |
| `attemptSingleReconciliation` | `executeReconciliationCycle` (up to 5 retries) |
| `scanFactsForController` | `attemptSingleReconciliation` |
| `computeReconciliationChanges` | `attemptSingleReconciliation` |
| `enforceWriteDomain` | `attemptSingleReconciliation` |
| `dropUnchangedPuts` | `attemptSingleReconciliation` (M266 D2) |
| `validateAndCapChanges` | `attemptSingleReconciliation` |
| `buildReconciliationTransaction` | `attemptSingleReconciliation` |
| `coreControllers` | `serverControllers` (leader-elected runner), `startControllerRunner` |
| `serverControllers` | `startControllersWithLeaderElection`, `startAPIAuthorizationSync` (M265 P1) |
| `startControllersWithLeaderElection` | `executeServerCommand` (if runControllers=true) |
| `NewEventProjector` | `Runner.Run` (if eventLog != nil) |
| `EventProjector.Run` | `Runner.Run` (goroutine) |
| `NodeFailureController.Reconcile` | `Runner` via `attemptSingleReconciliation` |
| `identifyUnreachableNodes` | `NodeFailureController.Reconcile` |
| `markInstancesOnUnreachableNodesAsFailed` | `NodeFailureController.Reconcile` |
| `cleanupStaleNodeFailureMarkers` | `NodeFailureController.Reconcile` |
| `parseNodeLeaseTimestamps` | `NodeFailureController.Reconcile` |
| `parseCurrentNodeStates` | `NodeFailureController.Reconcile` |

## Error Propagation Paths

### Leader election errors
```
LeaderElection.Run
├── tryAcquireOrRenew
│   ├── store.Get fails → acquireLease (treats missing key as fresh)
│   ├── acquireLease → store.Transaction fails
│   │   └── LOG WARN "leader election transaction failed", return (retry next tick)
│   ├── CAS for expired lease → txnErr
│   │   └── return (retry next tick, another node may have taken it)
│   └── renewLeaseWithCAS
│       ├── store.Get(holder) fails
│       │   └── handleTransientRenewalFailure
│       │       ├── sinceLast < leaseDuration → LOG WARN, retain
│       │       └── sinceLast > leaseDuration → relinquishLeadership → onLost
│       ├── holder changed (another node)
│       │   └── relinquishLeadership → onLost
│       └── CAS txn error or failed
│           └── handleTransientRenewalFailure / relinquishLeadership → onLost
│
└── handOverLeadership (ctx.Done)
    ├── controllers did not end → ERROR, ErrControllersStillRunning, lease kept
    ├── store.Get(holder) fails → ERROR "failed to release leader lease"
    ├── holder missing or another node → WARN, nothing deleted
    └── delete fails → ERROR; compare fails → WARN
```

### Controller runner errors
```
Runner.Run
├── EventProjector.Run fails → error on controllerErrors channel → cancelChildren
└── runSingleController
    └── runControllerLoop
        ├── setupControllerWatches → store.Watch fails
        │   └── return error → backoff retry (100ms, 500ms, 1s, 2s, 5s, 30s)
        ├── executeReconciliationCycle → scanFactsForController fails
        │   └── return error → restart controller with backoff
        └── runReconcileSelectLoop
            ├── watchLost (channel closed)
            │   └── return error → restart controller with backoff
            └── executeReconciliationCycle → reconcile error
                └── LOG ERROR, continue (non-fatal)
```

### HARunner stop timeout
```
stopControllersWithin
└── cancelRunner() + select:
    ├── <-runnerDone (normal) → true
    └── <-time.After(stopWait) → LOG ERROR "controllers did not stop in time", false
        ├── on a server stop: lease kept, process exits before the lease can expire
        └── on lost leadership: the process stays; controllers may still run beside the new leader (M180)
```

## Implicit Ordering Constraints

### 1. stopControllers completes BEFORE new leader starts controllers
```
Old leader loses leadership:
  stopControllers() → cancelRunner() → wait runnerDone (max 10s)
  Only AFTER stopControllers returns does the mutex unlock.

Old leader's server stops:
  controllers end first, then the lease is released; if they do not end, the lease is kept and
  the process exits at least 2s before the lease can expire (Flow 49).

New leader acquires via CAS:
  startControllers() → mutex.Lock → creates fresh Runner → goroutine: resource unit
  leadership precondition = the migration (retried with back-off), then Runner.Run (M243 D9)
  The new leader's CAS on etcd ensures the old lease is stale.
  The precondition retry never holds the mutex, so a stopControllers during it cancels it
  and returns at once.
```
**Why it matters:** If old leader's controllers overlap with new leader's
controllers, both write to the same keys → CAS conflicts escalate → convergence stalls.

### 2. Leader lease must be renewed before leaseDuration expires
```
Leader renews every renewInterval (5s):
  renewLeaseWithCAS writes new timestamp to leader/controlplane

Standby checks every renewInterval (5s):
  tryAcquireOrRenew reads leader/controlplane
  IF leaseAge > leaseDuration (15s) → CAS takeover
```
**Failover window:** 15–20 seconds (leaseDuration + up to renewInterval worst case).

### 3. Normal stop: controllers end, then the lease is deleted → quick failover
```
handOverLeadership() stops the controllers, then CAS-deletes leader/controlplane + holder
  with a context of its own (the signal cancelled the election's)
  → next standby tick: no lease exists → acquireLease (revision==0)
  → failover in ≤ renewInterval (5s), not leaseDuration (15s)
```

## Constants Reference

| Constant | Value | Location | Purpose |
|---|---|---|---|
| `defaultLeaderLeaseDuration` | 15s | controllers/leader.go:89 | Lease validity window |
| `defaultLeaderLeaseRenewInterval` | 5s | controllers/leader.go:93 | Renewal tick frequency |
| `leaseReleaseTimeout` | 5s | controllers/leader.go:96 | Bound of the release at a server stop |
| `leaseExpirySafetyMargin` | 2s | controllers/leader.go:100 | Stop wait ends this long before the lease can expire |
| `controllerHandoverTimeout` | 20s | cmd/cca/command_server.go:356 | Longest the process waits for the election |
| `stopControllersTimeout` | 10s | controllers/ha_runner.go:19 | Max wait for controller shutdown |
| `defaultControllerDebounceInterval` | 50ms | controllers/runner.go:27 | Quiet period between reconcile cycles |
| `defaultControllerResyncInterval` | 30s | controllers/runner.go:31 | Forced full reconciliation period |
| `reconcileRetryBaseDelayMs` | 10ms | controllers/runner.go:35 | CAS retry base backoff |
| `reconcileRetryMaxDelayMs` | 500ms | controllers/runner.go:39 | CAS retry max backoff |
| `defaultMaxReconciliationAttempts` | 5 | controllers/runner.go:413 | Max CAS retries per cycle |
| `MaxTransactionChanges` | 60 | controllers/runner.go:56 | Max changes per etcd transaction |
| `etcdTransactionOperationLimit` | 128 | controllers/runner.go:43 | etcd hard limit |
| `types.DefaultNodeLeaseTimeout` | 30s | types/node_state_conversion.go | Heartbeat expiry for node failure |
| `defaultMaxTotalChangesPerCycle` | 58 | controllers/nodefailure.go:29 | NodeFailure change budget |
| `defaultMaxNodeStateChangesPerCycle` | 12 | controllers/nodefailure.go:35 | Node state changes per cycle |
| `defaultEtcdDialTimeout` | 5s | store/etcd.go:23 | etcd connection timeout |
| `WatchChannelCapacity` | 256 | store/watch_delivery.go:10 | Watch event channel buffer, both stores (M305) |
| `defaultWriteRatePerSecond` | 500 | store/write_rate_limiter.go:17 | Sustained etcd write rate |
| `controllerRestartBackoffDelays` | 100ms→30s | controllers/runner.go:62 | Controller restart backoff sequence |

## File Reference

| File | Purpose |
|---|---|
| `controllers/leader.go` | LeaderElection: lease acquire/renew/release with CAS |
| `controllers/leader_test.go` | 6 tests: acquire, contention, failover, release, stale holder, safe release |
| `controllers/leader_shutdown_test.go` | Server stop: lease, controllers, log (M377); etcd tier in `leader_shutdown_etcd_test.go` |
| `controllers/ha_runner.go` | HARunner: leader-aware controller runner, start/stop lifecycle |
| `controllers/runner.go` | Inner Runner: watch, debounce, reconcile loop, optimistic concurrency |
| `controllers/nodefailure.go` | NodeFailureController: heartbeat monitoring, node→unreachable, instance→failed |
| `controllers/event_projector.go` | EventProjector: watch-based semantic event log |
| `store/etcd.go` | EtcdStore: connect, CRUD, watch, transactions, write rate limiter |
| `store/store.go` | StateStore interface: Get/Put/Delete/Scan/Watch/Transaction/Lease |
| `store/write_rate_limiter.go` | Token-bucket write rate limiter (500 writes/s, burst 1000) |
| `cmd/cca/command_server.go` | Server startup: startControllersWithLeaderElection |
| `cmd/cca/helpers.go:294` | coreControllers(): 16 built-in controllers |
| `security/enrollment.go` | Node enrollment: join tokens, re-enrollment after CA loss |
| `security/rotator.go` | CertificateRotator: auto-renewal before expiry |
