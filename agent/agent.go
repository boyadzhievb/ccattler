// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/boyadzhievb/ccattler/backoff"
	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/network"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/storage"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/tracing"
	"github.com/boyadzhievb/ccattler/types"
)

// defaultAgentReconcileInterval is the period between periodic reconciliation
// cycles when no explicit interval is set via SetInterval.
const defaultAgentReconcileInterval = 1 * time.Second

// watchReconnectDelay is the pause before re-establishing a watch after the
// watch channel closes (e.g. due to etcd compaction or store shutdown).
const watchReconnectDelay = 2 * time.Second

// heartbeatInterval is the period between independent heartbeat writes. The
// heartbeat goroutine is decoupled from the main reconciliation ticker so
// that long reconciliation cycles (e.g. slow container operations) cannot
// delay heartbeats and cause false node-failure detection.
const heartbeatInterval = 5 * time.Second

// dataPlaneReconcileInterval is the period between independent data plane
// reconciliation cycles. The data plane goroutine is decoupled from the main
// reconciliation ticker so that slow etcd calls in the main loop cannot stall
// VIP rule programming and stale-node eviction — the fast-path traffic shift.
const dataPlaneReconcileInterval = 1 * time.Second

// imagePullBaseDelay is the initial backoff delay after a failed image pull.
const imagePullBaseDelay = 10 * time.Second

// imagePullMaxDelay is the maximum backoff delay between image pull retries.
const imagePullMaxDelay = 5 * time.Minute

// imagePullTimeout is the context deadline for a single image pull attempt.
const imagePullTimeout = 5 * time.Minute

// lifecycleHookTimeout is the context deadline for a single lifecycle hook execution.
const lifecycleHookTimeout = 30 * time.Second

// imagePullBackoffEntry tracks retry state for a single instance's image pull.
type imagePullBackoffEntry struct {
	attempts   int       // attempts is the number of consecutive failed pull attempts.
	retryAfter time.Time // retryAfter is the earliest time the next pull attempt should start.
	lastError  string    // lastError is the error message from the most recent failure.
}

// imagePullStatus is the JSON-serialized pull progress written to the store.
type imagePullStatus struct {
	Error      string `json:"error,omitempty"`       // Error is the reason for the most recent failure.
	Attempts   int    `json:"attempts"`              // Attempts is the number of consecutive failures.
	RetryAfter string `json:"retry_after,omitempty"` // RetryAfter is the RFC3339 time of the next retry.
	Image      string `json:"image"`                 // Image is the reference being pulled.
}

// ccaSecretHelperPath is the container path where the cca-secret helper script
// is bind-mounted. Containers use this to fetch secrets from the agent's API.
const ccaSecretHelperPath = "/usr/local/bin/cca-secret" //nolint:gosec // G101: not a credential, this is a filesystem path

// ccaSecretHelperScript reads the named secret from the materialized directory.
// No curl or network tools needed — the agent bind-mounts decrypted secret
// files at /run/cca-secrets/{name} before starting the container.
const ccaSecretHelperScript = "#!/bin/sh\ncat \"/run/cca-secrets/$1\"\n" //nolint:gosec // G101: script template, not a credential

// ccaSecretMountPrefix is the container directory where all granted secrets are
// materialized as individual files named by their secret key.
const ccaSecretMountPrefix = "/run/cca-secrets/" //nolint:gosec // G101: not a credential, this is a filesystem path

// localVolumeType is the volume type served by the local-path provider.
const localVolumeType = "local"

// stoppedContainerWarningThreshold is the number of non-running containers in
// the runtime that triggers a warning log during reconciliation. A high count
// suggests crash loops or a GC problem.
const stoppedContainerWarningThreshold = 10

// Agent is the node agent. It runs on each machine and bridges store <-> runtime.
//
// Delegates to four independent goroutines plus the main reconciliation loop:
//   - ProbeScheduler: health checks and probe execution on an independent timer
//   - HeartbeatLoop: writes heartbeat timestamps, decoupled from reconciliation
//   - DataPlaneLoop: VIP DNAT rules and VXLAN tunnels, decoupled from reconciliation
//   - NodeReporter: telemetry collection and node registration (inline in main loop)
type Agent struct {
	nodeID                   string                               // nodeID is the unique identifier for the node this agent manages.
	store                    store.StateStore                     // store is the fact store used to read desired state and write observed state.
	instanceFacts            instanceFactWriter                   // instanceFacts is the only writer of observed/instance/{id}/* outside the publish (M267 3e).
	runtime                  runtime.Runtime                      // runtime is the pluggable container/process runtime adapter.
	networkProvider          network.NetworkProvider              // networkProvider allocates IPs for instances; nil means legacy 127.0.0.1 behavior.
	storageProvider          storage.StorageProvider              // storageProvider manages volume attach/detach; nil means no volume support.
	localStorageProvider     storage.StorageProvider              // localStorageProvider handles volumes with type=local; nil when no local path configured.
	secretDeliveryClient     SecretDeliveryClient                 // secretDeliveryClient requests instance secrets from the control plane (Flow 27); nil means delivery is not configured.
	secretMaterialStore      *SecretMaterialStore                 // secretMaterialStore keeps delivered secrets on tmpfs; nil means no secret support.
	secretDeliveryWaits      map[string]*secretDeliveryWaitEntry  // secretDeliveryWaits tracks per-instance waiting-for-secrets retry state.
	volumeStartRefusals      map[string]string                    // volumeStartRefusals maps an instance to the volume refusal reason last logged for it (M316 D2).
	volumeWarningsChecked    map[string]bool                      // volumeWarningsChecked marks running instances already checked for volumes without a storage backend (M316 D4).
	volumeRepairsChecked     map[string]bool                      // volumeRepairsChecked marks running instances whose volume records need no home node or locality repair (M320 decision 7).
	pendingVolumeReleases    map[string]uint64                    // pendingVolumeReleases maps a volume whose release did not finish to the cycle it went pending in (M326 decision 8).
	keptVolumeClaimants      map[string]string                    // keptVolumeClaimants maps a volume to the leaving instance its record still names, nobody to follow (M358).
	volumeSweepDone          bool                                 // volumeSweepDone is set once the first sweep of the volume records ran in this agent process (M326 decision 8).
	reconcileCycleCount      uint64                               // reconcileCycleCount counts the reconciliation cycles of this agent process; it dates pending releases.
	legacyKeyFilePath        string                               // legacyKeyFilePath is the old master key file whose presence is reported.
	advertiseAddress         string                               // advertiseAddress is this node's LAN-routable IP for cross-host data plane.
	interval                 time.Duration                        // interval is the period between periodic reconciliation cycles.
	heartbeatFrequency       time.Duration                        // heartbeatFrequency is the period between independent heartbeat writes.
	heartbeatSlot            chan struct{}                        // heartbeatSlot is held by the one running heartbeat loop.
	warnedGracePeriods       sync.Map                             // warnedGracePeriods maps a service to the invalid grace period warned about.
	containerOwnerClaimed    bool                                 // containerOwnerClaimed is set once the runtime holds the node's owner ID (M358).
	appliedInstanceResources map[string]appliedResourceAllocation // appliedInstanceResources tracks the resources last applied to each running instance for resize detection.
	probeScheduler           *ProbeScheduler                      // probeScheduler runs health checks and probes independently of reconciliation.
	nodeReporter             *NodeReporter                        // nodeReporter collects telemetry and publishes node state to the store.
	dataPlaneReconciler      *DataPlaneReconciler                 // dataPlaneReconciler programs VIP DNAT rules via the data plane provider.
	secretAPIServer          *SecretAPIServer                     // secretAPIServer serves per-instance secret retrieval over HTTP; nil means secrets use file materialization.
	vxlanReconciler          *VXLANReconciler                     // vxlanReconciler manages VXLAN tunnel mesh between nodes; nil means overlay networking is disabled.
	dnsForwarder             *network.DNSForwarder                // dnsForwarder is the per-node caching DNS forwarder; nil means DNS forwarding is disabled.
	nodeSubnet               string                               // nodeSubnet is the pod CIDR allocated to this node (e.g. "10.100.1.0/24"), used for data plane node registration.
	imagePullBackoffs        map[string]*imagePullBackoffEntry    // imagePullBackoffs tracks per-instance image pull retry state.
	crashLoopBackoffs        map[string]*crashLoopBackoffEntry    // crashLoopBackoffs tracks per-instance in-place restart back-off (M233).
	uncommittedStartFacts    map[string][]store.Op                // uncommittedStartFacts are start facts a store error kept out, carried until committed (M267 3f B2).
	startedIncarnations      map[string]int64                     // startedIncarnations is the incarnation this process last started per instance (M339).
	crashLoopBaseDelay       time.Duration                        // crashLoopBaseDelay is the wait after the first exit; tests set a short value.
	crashLoopMaxDelay        time.Duration                        // crashLoopMaxDelay caps the wait between restarts; tests set a short value.
	crashLoopResetPeriod     time.Duration                        // crashLoopResetPeriod is the run time after which the back-off starts over; tests set a short value.
	initStepBackoffs         map[string]*initStepBackoffEntry     // initStepBackoffs tracks per-instance init step retry state across reconcile cycles so the reconcile loop never blocks on retries.
	imageFallbackLogged      map[string]bool                      // imageFallbackLogged marks instances without a recorded image whose fallback to the service image was logged (M241 D1).
	incarnationLoggedImage   map[string]string                    // incarnationLoggedImage maps an instance to the recorded image whose new incarnation was last logged (M241 2g.4).
	bridgeRetryAttempted     bool                                 // bridgeRetryAttempted is true after the first deferred bridge attachment attempt, preventing repeated retries on every container start.
	mountReading             []runtime.ContainerMounts            // mountReading is the runtime's mount report while mountReadingValid (M358).
	hostPaths                *pathResolver                        // hostPaths compares mounted directories with a volume's (M358).
	mountPace                *mountScanPace                       // mountPace spaces slow scans of the mounts (M358).
	mountReadingValid        bool                                 // mountReadingValid is false after a start, a stop or a new cycle.
	placedThisCycle          []placedInstanceInfo                 // placedThisCycle are the instances that should run here, as this cycle read them.
	volumeConflicts          map[string]types.VolumeConflict      // volumeConflicts are this node's conflicts by volume; nil until read (M358 D7).
	volumeOverlapChecked     bool                                 // volumeOverlapChecked is set once this process has looked for an existing overlap.
	unconfirmedRemovals      map[string]bool                      // unconfirmedRemovals marks instances that stay here and whose container removal is not confirmed.
	failedStops              map[string]*failedStop               // failedStops holds the containers whose stop is not confirmed, by instance (M358).
	runningStops             map[string]*runningStop              // runningStops are the stops beside the loop not taken up yet, by instance (M381).
	stopEnded                chan struct{}                        // stopEnded wakes the loop when a stop beside it has ended.
	stopWaitLeft             time.Duration                        // stopWaitLeft is what remains of the cycle's shared wait for its stops.
	stopsAwaitedTogether     bool                                 // stopsAwaitedTogether is set in a cycle's passes, which wait at their end; unset only in tests' direct calls.
	stopRetryBaseDelay       time.Duration                        // stopRetryBaseDelay is the wait before the second attempt of such a stop.
	containerlessRecorded    bool                                 // containerlessRecorded is set once a cycle recorded the instances without a container (M379).
	leftoversFact            ownedFact                            // leftoversFact is this node's network_leftovers fact (M360).
	egressFact               ownedFact                            // egressFact is this node's container_egress fact (M376).
	egressProblem            types.ContainerEgressProblem         // egressProblem is why the egress rule is not right, empty when it is.
	egressCheckInterval      time.Duration                        // egressCheckInterval is the time between two checks of the egress rule.
	networkSetup             *networkReadiness                    // networkSetup is latched by the first successful network pass; nil when nothing waits (M372).
	firstNetworkWait         time.Duration                        // firstNetworkWait bounds the first cycle's wait for the network.
	networkPassInterval      time.Duration                        // networkPassInterval is the time between two network passes.
	testHookChannel          chan func()                          // testHookChannel lets tests inject closures that execute inside the agent goroutine, avoiding data races on agent-internal state.
}

// New creates a new Agent for the given node, wired to the provided state store
// and runtime adapter. The default reconciliation interval is 1 second. The
// network provider is nil by default, meaning instances get 127.0.0.1 as their
// IP. Use SetNetworkProvider to enable real IP allocation.
func New(nodeID string, stateStore store.StateStore, runtimeAdapter runtime.Runtime) *Agent {
	nodeAgent := &Agent{
		nodeID:                   nodeID,
		store:                    stateStore,
		hostPaths:                newPathResolver(),
		mountPace:                newMountScanPace(),
		instanceFacts:            instanceFactWriter{factStore: stateStore, nodeID: nodeID},
		runtime:                  runtimeAdapter,
		interval:                 defaultAgentReconcileInterval,
		heartbeatFrequency:       heartbeatInterval,
		heartbeatSlot:            make(chan struct{}, 1),
		firstNetworkWait:         firstNetworkWaitTimeout,
		networkPassInterval:      dataPlaneReconcileInterval,
		egressCheckInterval:      egressCheckInterval,
		appliedInstanceResources: make(map[string]appliedResourceAllocation),
		imagePullBackoffs:        make(map[string]*imagePullBackoffEntry),
		crashLoopBackoffs:        make(map[string]*crashLoopBackoffEntry),
		uncommittedStartFacts:    make(map[string][]store.Op),
		startedIncarnations:      make(map[string]int64),
		crashLoopBaseDelay:       crashLoopBaseDelay,
		crashLoopMaxDelay:        crashLoopMaxDelay,
		crashLoopResetPeriod:     crashLoopResetPeriod,
		initStepBackoffs:         make(map[string]*initStepBackoffEntry),
		imageFallbackLogged:      make(map[string]bool),
		incarnationLoggedImage:   make(map[string]string),
		secretDeliveryWaits:      make(map[string]*secretDeliveryWaitEntry),
		volumeStartRefusals:      make(map[string]string),
		volumeWarningsChecked:    make(map[string]bool),
		volumeRepairsChecked:     make(map[string]bool),
		pendingVolumeReleases:    make(map[string]uint64),
		keptVolumeClaimants:      make(map[string]string),
		unconfirmedRemovals:      make(map[string]bool),
		failedStops:              make(map[string]*failedStop),
		runningStops:             make(map[string]*runningStop),
		stopEnded:                make(chan struct{}, 1),
		stopWaitLeft:             sharedStopWaitLimit,
		stopRetryBaseDelay:       failedStopBaseDelay,
		legacyKeyFilePath:        LegacySecretMasterKeyPath,
		probeScheduler:           NewProbeScheduler(nodeID, stateStore, runtimeAdapter, defaultAgentReconcileInterval),
		nodeReporter:             NewNodeReporter(nodeID, stateStore, runtimeAdapter, ""),
		dataPlaneReconciler:      NewDataPlaneReconciler(nodeID, stateStore, nil, ""),
	}
	if named, ok := runtimeAdapter.(runtime.NodeNamed); ok {
		named.SetNodeName(nodeID)
	}
	if aware, ok := runtimeAdapter.(runtime.ExclusiveVolumeAware); ok {
		aware.SetExclusivePathFilter(nodeAgent.exclusiveVolumePaths)
	}
	return nodeAgent
}

// SetNetworkProvider configures the agent to use the given network provider for
// instance IP allocation. When set, instances receive unique IPs from the
// node's subnet instead of the default 127.0.0.1.
func (nodeAgent *Agent) SetNetworkProvider(networkProvider network.NetworkProvider) {
	nodeAgent.networkProvider = networkProvider
}

// SetStorageProvider configures the agent to use the given storage provider
// for volume attach/detach operations. When set, the agent attaches volumes
// required by a service before starting its instances.
func (nodeAgent *Agent) SetStorageProvider(storageProvider storage.StorageProvider) {
	nodeAgent.storageProvider = storageProvider
}

// SetLocalStorageProvider configures a secondary local-path storage provider
// for volumes declared with type=local. Used alongside an NFS primary provider
// so databases can use local disk while shared data uses NFS.
func (nodeAgent *Agent) SetLocalStorageProvider(localProvider storage.StorageProvider) {
	nodeAgent.localStorageProvider = localProvider
}

// SetSecretAPIServer configures the agent to use an HTTP-based secret API
// instead of file materialization. When set, the agent injects CCA_SECRET_URL
// and CCA_SECRET_TOKEN env vars into containers and skips file-based secrets.
func (nodeAgent *Agent) SetSecretAPIServer(secretAPIServer *SecretAPIServer) {
	nodeAgent.secretAPIServer = secretAPIServer
}

// SetDataPlaneProvider configures the agent to program VIP DNAT forwarding
// rules on each reconciliation cycle. When set, the agent reads VIP and
// endpoint facts from the store and calls the provider to ensure iptables
// rules match the desired state.
func (nodeAgent *Agent) SetDataPlaneProvider(dataPlaneProvider network.DataPlaneProvider) {
	nodeAgent.dataPlaneReconciler = NewDataPlaneReconciler(nodeAgent.nodeID, nodeAgent.store, dataPlaneProvider, nodeAgent.advertiseAddress)
}

// SetAdvertiseAddress configures the LAN-routable IP address for this node.
// This address is published to the store so other nodes' data plane
// providers can build cross-host DNAT targets.
func (nodeAgent *Agent) SetAdvertiseAddress(advertiseAddress string) {
	nodeAgent.advertiseAddress = advertiseAddress
	nodeAgent.nodeReporter.advertiseAddress = advertiseAddress
	nodeAgent.dataPlaneReconciler.advertiseAddress = advertiseAddress
}

// SetVXLANReconciler configures the agent to manage VXLAN overlay tunnels
// for cross-node container networking. When set, the agent creates a VXLAN
// interface, publishes its subnet, and programs routes to peer nodes.
func (nodeAgent *Agent) SetVXLANReconciler(vxlanReconciler *VXLANReconciler) {
	nodeAgent.vxlanReconciler = vxlanReconciler
	if creator, needsNetworkFirst := nodeAgent.runtime.(runtime.ContainerNetworkCreator); needsNetworkFirst {
		vxlanReconciler.containerNetwork = creator
	}
}

// SetDNSForwarder configures the per-node caching DNS forwarder. When set,
// the forwarder is started in Run() and connection probes use it for resolution.
func (nodeAgent *Agent) SetDNSForwarder(dnsForwarder *network.DNSForwarder) {
	nodeAgent.dnsForwarder = dnsForwarder
}

// SetNodeSubnet configures the pod CIDR allocated to this node (e.g.
// "10.100.1.0/24"). Used by data plane providers that need node subnet
// information for registration (e.g. eBPF node entries).
func (nodeAgent *Agent) SetNodeSubnet(nodeSubnet string) {
	nodeAgent.nodeSubnet = nodeSubnet
}

// SetInterval overrides the default periodic reconciliation interval.
// This is typically used in tests to speed up convergence. Zero or
// negative values are replaced with the default to avoid a panic in
// time.NewTicker.
func (nodeAgent *Agent) SetInterval(reconciliationInterval time.Duration) {
	if reconciliationInterval <= 0 {
		reconciliationInterval = defaultAgentReconcileInterval
	}
	nodeAgent.interval = reconciliationInterval
}

// SetHeartbeatInterval overrides the default heartbeat interval. The heartbeat
// runs in its own goroutine, independent of the reconciliation ticker. Must be
// called before Run. For integration tests with short lease timeouts, set this
// proportionally shorter. Zero or negative values are replaced with the default
// to avoid a panic in time.NewTicker.
func (nodeAgent *Agent) SetHeartbeatInterval(heartbeatFrequency time.Duration) {
	if heartbeatFrequency <= 0 {
		heartbeatFrequency = heartbeatInterval
	}
	nodeAgent.heartbeatFrequency = heartbeatFrequency
}

// EnableTestHooks activates the test hook channel so RunInAgentLoop can inject
// closures into the agent goroutine. Must be called before Run.
func (nodeAgent *Agent) EnableTestHooks() {
	nodeAgent.testHookChannel = make(chan func())
}

// RunInAgentLoop sends a closure to the agent goroutine and blocks until it
// executes. The closure runs inside the reconciliation loop, so it can safely
// access agent-internal state (imagePullBackoffs, etc.) without races.
func (nodeAgent *Agent) RunInAgentLoop(hookFunction func()) {
	done := make(chan struct{})
	nodeAgent.testHookChannel <- func() {
		hookFunction()
		close(done)
	}
	<-done
}

// drainTestHooks executes all pending test closures queued via RunInAgentLoop.
// No-op when testHookChannel is nil (production).
func (nodeAgent *Agent) drainTestHooks() {
	if nodeAgent.testHookChannel == nil {
		return
	}
	for {
		select {
		case hookFunction := <-nodeAgent.testHookChannel:
			hookFunction()
		default:
			return
		}
	}
}

// Run starts the agent loop. It blocks until ctx is cancelled.
//
// On startup it registers the node in the store, performs an initial
// reconciliation, then enters a loop that reconciles on every tick of the
// interval timer and on every placement-key change observed via the store watch.
func (nodeAgent *Agent) Run(ctx context.Context) error {
	// The egress rule is kept from the start: it waits for neither the store nor the data plane (M376).
	// Run returns only after the loop has ended, so that it never meets the removal of the rule.
	egressLoopEnded := nodeAgent.startEgressLoop(ctx)
	defer func() { <-egressLoopEnded }()

	// Register this node and write initial heartbeat. No fact about the
	// administrator's decision is written here (M370 D2).
	nodeAgent.nodeReporter.RegisterNode(ctx)
	nodeAgent.nodeReporter.PublishAliveState(ctx)
	nodeAgent.nodeReporter.WriteHeartbeat(ctx)
	nodeAgent.nodeReporter.PublishAdvertiseAddress(ctx)
	nodeAgent.publishSecretDeliveryCapability(ctx)

	if nodeAgent.vxlanReconciler != nil {
		if _, subnetError := nodeAgent.vxlanReconciler.EnsureSubnetPublished(ctx); subnetError != nil {
			logging.Default().Warn("vxlan: this node's subnet is not published",
				"agent", nodeAgent.nodeID, "error", subnetError.Error())
		}
	}

	nodeAgent.initializeDataPlaneIfSupported(ctx)

	if nodeAgent.dnsForwarder != nil {
		go func() {
			if dnsError := nodeAgent.dnsForwarder.Start(ctx); dnsError != nil && ctx.Err() == nil {
				logging.Default().Error("DNS forwarder error", "agent", nodeAgent.nodeID, "error", dnsError.Error())
			}
		}()
	}

	// Heartbeats start before the first cycle: a stop there can take as long as the node's lease (M358).
	go nodeAgent.heartbeatLoop(ctx)

	// The network is set up beside the first cycle, not after it: an init step there may need it (M372).
	// Run returns only after the loop has ended, so that no pass meets the removal of the network.
	networkLoopEnded := nodeAgent.startNetworkLoop(ctx)
	defer func() { <-networkLoopEnded }()
	defer nodeAgent.endStops() // first of all: the stops beside the loop end with it (M381 D7)
	nodeAgent.networkSetup.awaitFirstSuccess(ctx, nodeAgent.firstNetworkWait)

	// Initial reconcile.
	if err := nodeAgent.executeReconciliationCycle(ctx); err != nil {
		logging.Default().Error("initial reconcile error", "agent", nodeAgent.nodeID, "error", err.Error())
	}

	// Start the independent probe scheduler goroutine.
	go nodeAgent.probeScheduler.Run(ctx, nodeAgent.findInstancesPlacedOnThisNode)

	// Retry loop: re-establish watch on channel closure.
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		watchLoopError := nodeAgent.runWatchLoop(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		logging.Default().Warn("watch loop exited, reconnecting",
			"agent", nodeAgent.nodeID, "error", watchLoopError.Error())
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(watchReconnectDelay):
		}
	}
}

// runWatchLoop establishes a placement watch and runs the reconciliation
// select loop. Returns an error when the watch channel closes, allowing
// the caller to reconnect.
func (nodeAgent *Agent) runWatchLoop(ctx context.Context) error {
	ticker := time.NewTicker(nodeAgent.interval)
	defer ticker.Stop()

	placementCh, err := nodeAgent.store.Watch(ctx, types.ScanPlacementsForNode(nodeAgent.nodeID), store.WatchOption{Prefix: true})
	if err != nil {
		return err
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-nodeAgent.stopEnded: // what waited for the container starts now, not at the next tick (M381 D4)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			nodeAgent.executeAndLogCycle(ctx)
		case <-ticker.C:
			if ctx.Err() != nil {
				return ctx.Err()
			}
			nodeAgent.executeAndLogCycle(ctx)
			nodeAgent.nodeReporter.CollectAndReportTelemetry(ctx)
		case watchEvent, ok := <-placementCh:
			if !ok {
				return fmt.Errorf("watch channel closed (compaction or store shutdown)")
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if watchEvent.Type == store.EventOverflow {
				logging.Default().Warn("watch events dropped, triggering full resync", "agent", nodeAgent.nodeID)
			}
			if watchEvent.Type == store.EventCompacted {
				logging.Default().Warn("watch revision compacted, triggering full resync", "agent", nodeAgent.nodeID)
			}
			nodeAgent.executeAndLogCycle(ctx)
		}
	}
}

// executeAndLogCycle runs one reconciliation cycle of the loop and logs why it failed.
func (nodeAgent *Agent) executeAndLogCycle(ctx context.Context) {
	if reconcileError := nodeAgent.executeReconciliationCycle(ctx); reconcileError != nil {
		logging.Default().Error("reconcile error", "agent", nodeAgent.nodeID, "error", reconcileError.Error())
	}
}

// initializeDataPlaneIfSupported checks whether the data plane provider
// implements the optional DataPlaneInitializer and DataPlaneNodeRegistrar
// interfaces. If so, it calls Initialize (e.g. to scan existing identities and
// create leases) and RegisterNode (to publish this node's address and subnet
// for tunnel discovery). Called once at agent startup before the first reconcile.
func (nodeAgent *Agent) initializeDataPlaneIfSupported(ctx context.Context) {
	dataPlaneProvider := nodeAgent.dataPlaneReconciler.dataPlaneProvider
	if dataPlaneProvider == nil {
		return
	}

	if initializer, supportsInit := dataPlaneProvider.(network.DataPlaneInitializer); supportsInit {
		if initError := initializer.Initialize(ctx); initError != nil {
			logging.Default().Error("data plane initialization failed", "agent", nodeAgent.nodeID, "error", initError.Error())
			return
		}
		logging.Default().Info("data plane initialized", "agent", nodeAgent.nodeID)
	}

	if registrar, supportsNodeReg := dataPlaneProvider.(network.DataPlaneNodeRegistrar); supportsNodeReg {
		if nodeAgent.advertiseAddress != "" && nodeAgent.nodeSubnet != "" {
			if regError := registrar.RegisterNode(ctx, nodeAgent.advertiseAddress, nodeAgent.nodeSubnet); regError != nil {
				logging.Default().Error("data plane node registration failed", "agent", nodeAgent.nodeID, "error", regError.Error())
			} else {
				logging.Default().Info("data plane node registered", "agent", nodeAgent.nodeID, "ip", nodeAgent.advertiseAddress, "subnet", nodeAgent.nodeSubnet)
			}
		}
	}
}

// retryBridgeAttachmentIfNeeded attempts deferred eBPF tc bridge attachment
// after the first container start creates the CNI bridge interface. Called once
// per agent lifetime — subsequent container starts skip the retry because the
// bridge is already attached or the provider does not support deferred retry.
func (nodeAgent *Agent) retryBridgeAttachmentIfNeeded(ctx context.Context) {
	if nodeAgent.bridgeRetryAttempted {
		return
	}
	nodeAgent.bridgeRetryAttempted = true

	dataPlaneProvider := nodeAgent.dataPlaneReconciler.dataPlaneProvider
	if dataPlaneProvider == nil {
		return
	}
	bridgeRetrier, supportsBridgeRetry := dataPlaneProvider.(network.DataPlaneBridgeRetrier)
	if !supportsBridgeRetry {
		return
	}
	if nodeAgent.nodeSubnet == "" {
		return
	}
	if retryError := bridgeRetrier.RetryBridgeAttachment(ctx, nodeAgent.nodeSubnet); retryError != nil {
		logging.Default().Error("deferred bridge attachment failed", "agent", nodeAgent.nodeID, "error", retryError.Error())
	} else {
		logging.Default().Info("deferred bridge attachment succeeded", "agent", nodeAgent.nodeID, "subnet", nodeAgent.nodeSubnet)
	}
}

// registerEndpointIdentityIfSupported checks if the data plane provider
// implements EndpointIdentityRegistrar and writes an IP-to-identity mapping
// for a newly started container. Called from publishInstanceStateToStore after
// the container IP is known. Skipped if the IP is empty or the provider
// does not support identity registration.
func (nodeAgent *Agent) registerEndpointIdentityIfSupported(ctx context.Context, containerIP string, serviceName string) {
	if containerIP == "" {
		return
	}
	dataPlaneProvider := nodeAgent.dataPlaneReconciler.dataPlaneProvider
	if dataPlaneProvider == nil {
		return
	}
	registrar, supportsIdentityReg := dataPlaneProvider.(network.EndpointIdentityRegistrar)
	if !supportsIdentityReg {
		return
	}

	exposedPorts := nodeAgent.lookupServiceExposedPortsFromStore(ctx, serviceName)
	containerPort := 0
	if len(exposedPorts) > 0 {
		containerPort = exposedPorts[0]
	}

	if regError := registrar.RegisterEndpointIdentity(ctx, containerIP, nodeAgent.advertiseAddress, serviceName, containerPort); regError != nil {
		logging.Default().Error("endpoint identity registration failed",
			"agent", nodeAgent.nodeID, "ip", containerIP, "service", serviceName, "error", regError.Error())
	}
}

// heartbeatLoop runs independently of the main reconciliation ticker, writing
// heartbeat timestamps at a fixed interval. This ensures heartbeats are not
// delayed by long reconciliation cycles (e.g. slow container operations).
// Only the heartbeat timestamp is written here — the NodeFailureController
// owns all node state transitions (unreachable→alive recovery included).
func (nodeAgent *Agent) heartbeatLoop(ctx context.Context) {
	select {
	case nodeAgent.heartbeatSlot <- struct{}{}:
	case <-ctx.Done():
		return
	}
	defer func() { <-nodeAgent.heartbeatSlot }()

	ticker := time.NewTicker(nodeAgent.heartbeatFrequency)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			nodeAgent.nodeReporter.WriteHeartbeat(ctx)
		}
	}
}

// startNetworkLoop starts the one network loop and returns the channel that is closed when it has ended.
// Init steps wait for its first success only when there is something to set up (M372).
func (nodeAgent *Agent) startNetworkLoop(ctx context.Context) <-chan struct{} {
	if nodeAgent.dataPlaneReconciler.dataPlaneProvider != nil || nodeAgent.vxlanReconciler != nil {
		nodeAgent.networkSetup = newNetworkReadiness()
	}
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		nodeAgent.dataPlaneLoop(ctx)
	}()
	return ended
}

// dataPlaneLoop runs independently of the main reconciliation ticker,
// programming VIP DNAT rules and VXLAN tunnels, at once and then at a fixed
// interval. The fast-path data plane must detect stale nodes and shift traffic
// within seconds, even if the main loop is blocked on a slow call.
func (nodeAgent *Agent) dataPlaneLoop(ctx context.Context) {
	ticker := time.NewTicker(nodeAgent.networkPassInterval)
	defer ticker.Stop()

	for ctx.Err() == nil {
		nodeAgent.executeNetworkPass(ctx)
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
}

// executeNetworkPass programs the data plane and the tunnels once. A pass cut off by ctx proves nothing,
// neither success nor failure (M372).
func (nodeAgent *Agent) executeNetworkPass(ctx context.Context) {
	passError := nodeAgent.dataPlaneReconciler.Reconcile(ctx)
	if nodeAgent.vxlanReconciler != nil {
		passError = errors.Join(passError, nodeAgent.vxlanReconciler.Reconcile(ctx))
	}
	if ctx.Err() == nil {
		nodeAgent.networkSetup.record(passError)
	}
}

// executeReconciliationCycle performs a single reconciliation pass: it compares
// the set of instances placed on this node (desired) with what the runtime
// reports as actually running, starts missing instances, stops stale ones,
// and reports health for every desired instance that has a health probe.
func (nodeAgent *Agent) executeReconciliationCycle(ctx context.Context) error {
	nodeAgent.drainTestHooks()
	nodeAgent.reconcileCycleCount++
	reconcileTrace := tracing.NewTraceContext()
	ctx = tracing.ContextWithTrace(ctx, reconcileTrace)

	if claimError := nodeAgent.ClaimContainerOwner(ctx); claimError != nil {
		return claimError // without it no container is started, stopped or recovered
	}
	// Find instances placed on this node.
	desired, evictedIDs, incarnations, settledStates, err := nodeAgent.scanPlacementsForThisNode(ctx)
	if err != nil {
		return err
	}

	nodeAgent.invalidateContainerMounts()
	nodeAgent.placedThisCycle = slices.Clone(desired)

	// Get current runtime state.
	running, err := nodeAgent.runtime.List(ctx)
	if err != nil {
		return err
	}
	runningByID := make(map[string]runtime.Status)
	for _, runtimeStatus := range running {
		runningByID[runtimeStatus.ID] = runtimeStatus
	}
	nodeAgent.forgetUnlistedStops(running)

	logging.Default().Debug("reconcile cycle",
		"agent", nodeAgent.nodeID,
		"desired", strconv.Itoa(len(desired)),
		"running", strconv.Itoa(len(running)))

	desiredByID := make(map[string]bool, len(desired))
	for _, instanceInfo := range desired {
		desiredByID[instanceInfo.id] = true
	}
	cycleVolumeView := newCycleView(desired, running)
	cycleVolumeView.incarnations, cycleVolumeView.settledStates = incarnations, settledStates
	nodeAgent.publishStoppedWithoutContainer(ctx, evictedIDs, cycleVolumeView)
	nodeAgent.recordMissingContainers(ctx, cycleVolumeView, evictedIDs) // before any start (M379 D5)

	// Sort instances: services without init steps first, so infrastructure
	// services (databases, caches) start before dependent services that need
	// init connection checks. Without this ordering, a dependent service can
	// block the reconcile loop retrying init while the service it depends on
	// has not been started yet.
	sort.SliceStable(desired, func(leftIndex, rightIndex int) bool {
		leftHasInit := nodeAgent.hasInitSteps(ctx, desired[leftIndex].service)
		rightHasInit := nodeAgent.hasInitSteps(ctx, desired[rightIndex].service)
		if leftHasInit != rightHasInit {
			return !leftHasInit
		}
		return false
	})

	nodeAgent.reconcileVolumeConflicts(ctx) // before any start: an existing overlap blocks claims (M358)

	defer nodeAgent.awaitStopsTogether()() // both passes begin their stops, then wait for them once (M381 D3)

	// Reconcile each desired instance: start missing, observe running, resize if needed.
	for _, instanceInfo := range desired {
		runtimeStatus, exists := runningByID[instanceInfo.id]
		delete(runningByID, instanceInfo.id)
		switch {
		case nodeAgent.runningStops[instanceInfo.id] != nil:
			// Before every other case: neither started nor reported as running (M381 D5).
			nodeAgent.followRunningStop(ctx, instanceInfo, nodeAgent.runningStops[instanceInfo.id])
		case instanceInfo.incarnation.unreadable:
			// Nothing is stopped, started or published without it (M339).
		case runtimeStatus.StateUnknown:
			// The container may exist: nothing is started, stopped or recorded until its state can be read (M358).
			nodeAgent.reportUnreadableContainer(ctx, instanceInfo, runtimeStatus.Error)
		case nodeAgent.unconfirmedRemovals[instanceInfo.id] && !runtimeStatus.Running:
			nodeAgent.removeBeforeRestart(ctx, instanceInfo)
		case !exists || !runtimeStatus.Running:
			nodeAgent.reconcileInstanceWithoutRunningContainer(ctx, instanceInfo, runtimeStatus, exists)
		default:
			nodeAgent.clearResolvedStatusReason(ctx, instanceInfo)
			nodeAgent.reconcileRunningInstance(ctx, instanceInfo, runtimeStatus, cycleVolumeView)
		}
	}

	nodeAgent.cleanUpStaleInstances(ctx, runningByID, desiredByID, cycleVolumeView)
	nodeAgent.takeUpShortStops(ctx, desired, desiredByID, runningByID, cycleVolumeView)
	keptByID := nodeAgent.instancesToKeep(desiredByID) // what the sweeps below leave alone
	nodeAgent.finishPendingVolumeReleases(ctx, cycleVolumeView)
	nodeAgent.sweepNetworkLeftovers(ctx) // after the starts: it delays none of them (M360)

	nodeAgent.sweepSecretMaterial(ctx, keptByID, running)

	// Clean up pull-backoff state for instances no longer placed on this node.
	for backoffInstanceID := range nodeAgent.imagePullBackoffs {
		if !keptByID[backoffInstanceID] {
			delete(nodeAgent.imagePullBackoffs, backoffInstanceID)
			nodeAgent.instanceFacts.deleteUnlessPlacedElsewhere(ctx, backoffInstanceID,
				nodeAgent.removalIncarnation(ctx, backoffInstanceID, cycleVolumeView), types.KeyObservedInstancePullStatus(backoffInstanceID))
		}
	}

	nodeAgent.cleanupStaleCrashLoopBackoffs(keptByID)
	nodeAgent.cleanupStaleVolumeGateState(keptByID)
	nodeAgent.cleanupStaleUncommittedStartFacts(keptByID)
	nodeAgent.cleanupStaleStartedIncarnations(keptByID)
	maps.DeleteFunc(nodeAgent.unconfirmedRemovals, func(instanceID string, _ bool) bool { return !keptByID[instanceID] })
	nodeAgent.cleanupStaleImageFallbackLogs(keptByID)
	nodeAgent.sweepInstanceData(ctx, keptByID, running)

	// Clean up init-step backoff state for instances no longer placed on this node.
	for backoffKey := range nodeAgent.initStepBackoffs {
		separatorIndex := strings.Index(backoffKey, "/")
		if separatorIndex < 0 {
			continue
		}
		instanceID := backoffKey[:separatorIndex]
		if !keptByID[instanceID] {
			delete(nodeAgent.initStepBackoffs, backoffKey)
		}
	}

	// Warn if many non-running containers remain in the runtime after cleanup.
	var stoppedContainerCount int
	for _, runtimeStatus := range running {
		if !runtimeStatus.Running {
			stoppedContainerCount++
		}
	}
	if stoppedContainerCount > stoppedContainerWarningThreshold {
		logging.Default().Warn("high number of stopped containers in runtime",
			"agent", nodeAgent.nodeID,
			"stopped_count", strconv.Itoa(stoppedContainerCount),
			"threshold", strconv.Itoa(stoppedContainerWarningThreshold))
	}

	return nil
}

// cleanUpStaleInstances cleans up the containers no longer placed on this node, running and stopped ones (a
// stopped one of a replaced ID would never be restarted and would leak), and the instances whose container a
// stop beside the loop has removed since (M381 D2). In the order of their IDs.
func (nodeAgent *Agent) cleanUpStaleInstances(ctx context.Context, staleByID map[string]runtime.Status,
	desiredByID map[string]bool, view cycleView) {
	for instanceID := range nodeAgent.runningStops {
		if !desiredByID[instanceID] && !view.hasContainer(instanceID) {
			staleByID[instanceID] = runtime.Status{ID: instanceID}
		}
	}
	for _, instanceID := range slices.Sorted(maps.Keys(staleByID)) {
		delete(nodeAgent.unconfirmedRemovals, instanceID)
		nodeAgent.cleanUpStaleInstance(ctx, staleByID[instanceID], view)
	}
}

// cleanUpStaleInstance picks the teardown by whether the container runs.
func (nodeAgent *Agent) cleanUpStaleInstance(ctx context.Context, runtimeStatus runtime.Status, view cycleView) {
	if runtimeStatus.Running || runtimeStatus.StateUnknown {
		nodeAgent.cleanupUndesiredInstance(ctx, runtimeStatus.ID, view)
	} else {
		nodeAgent.cleanupStoppedStaleInstance(ctx, runtimeStatus.ID, view)
	}
}

// takeUpShortStops waits, within the shared wait, for the stops this cycle began and finishes what follows
// those that ended, through the same paths (M381 D3).
func (nodeAgent *Agent) takeUpShortStops(ctx context.Context, placed []placedInstanceInfo, desiredByID map[string]bool,
	staleByID map[string]runtime.Status, view cycleView) {
	var begun []string
	for _, instanceID := range slices.Sorted(maps.Keys(nodeAgent.runningStops)) {
		if nodeAgent.runningStops[instanceID].begunCycle == nodeAgent.reconcileCycleCount {
			begun = append(begun, instanceID)
		}
	}
	if len(begun) == 0 {
		return
	}
	for _, instanceID := range begun {
		nodeAgent.awaitStops(ctx, nodeAgent.runningStops[instanceID])
	}
	nodeAgent.invalidateContainerMounts()
	placedByID := make(map[string]placedInstanceInfo, len(placed))
	for _, instanceInfo := range placed {
		placedByID[instanceInfo.id] = instanceInfo
	}
	for _, instanceID := range begun {
		stop := nodeAgent.runningStops[instanceID]
		switch {
		case stop == nil || !stop.hasEnded():
		case desiredByID[instanceID]:
			nodeAgent.followRunningStop(ctx, placedByID[instanceID], stop)
		default:
			nodeAgent.cleanUpStaleInstance(ctx, staleByID[instanceID], view)
		}
	}
}

// reconcileRunningInstance handles a desired instance whose container runs: an
// outdated container is replaced before anything is reported about it (M339),
// then a config change restarts it, else it is resized and published.
func (nodeAgent *Agent) reconcileRunningInstance(ctx context.Context, instanceInfo placedInstanceInfo,
	runtimeStatus runtime.Status, view cycleView) {
	nodeAgent.repairRunningInstanceVolumeFacts(ctx, instanceInfo, view)
	if nodeAgent.replaceOutdatedContainer(ctx, instanceInfo) {
		return
	}
	nodeAgent.warnRunningInstanceWithoutStorage(ctx, instanceInfo)
	if nodeAgent.detectConfigChange(ctx, instanceInfo) {
		return
	}
	if nodeAgent.reconcileResourceChanges(ctx, instanceInfo) {
		return // the container was to be removed: it is not published as running
	}
	nodeAgent.publishRunningInstance(ctx, instanceInfo, runtimeStatus.IP)
}

// placedInstanceInfo holds the identity of an instance that the scheduler has
// placed on this node. It is used internally during reconciliation to pair
// each instance with its owning service.
type placedInstanceInfo struct {
	id                string // id is the unique instance identifier (e.g. "aaa").
	service           string // service is the name of the service this instance belongs to (e.g. "web").
	placementRevision int64  // placementRevision is placement/node/{self}/{id}'s revision at the scan; 0 = unknown, no guard (M267 R2-1).
	// incarnation is derived/instance/{id}/incarnation at the scan, read before the instance's state (M339).
	incarnation instanceIncarnation
}

// appliedResourceAllocation tracks the CPU and memory resources that were
// last applied to a running instance. The agent uses this to detect when
// effective resources change (e.g. from vertical autoscaling) and trigger
// a live resize or stop-and-restart.
type appliedResourceAllocation struct {
	cpuMillicores int64 // cpuMillicores is the CPU allocation in millicores last applied to this instance.
	memoryBytes   int64 // memoryBytes is the memory allocation in bytes last applied to this instance.
}

// findInstancesPlacedOnThisNode returns the instances placed on this node that
// should run (scanPlacementsForThisNode's first result).
func (nodeAgent *Agent) findInstancesPlacedOnThisNode(ctx context.Context) ([]placedInstanceInfo, error) {
	placedInstances, _, _, _, scanError := nodeAgent.scanPlacementsForThisNode(ctx)
	return placedInstances, scanError
}

// scanPlacementsForThisNode scans the per-node placement index, returning the
// instances to run (not stopped, failed or evicted), the evicted IDs, the
// incarnation of every placed one, each read before the instance's state (M339),
// and those read as neither running nor starting (M379 D5).
func (nodeAgent *Agent) scanPlacementsForThisNode(ctx context.Context) ([]placedInstanceInfo, []string,
	map[string]instanceIncarnation, map[string]bool, error) {
	scanPrefix := types.ScanPlacementsForNode(nodeAgent.nodeID)
	placements, err := nodeAgent.store.Scan(ctx, scanPrefix)
	if err != nil {
		return nil, nil, nil, nil, err
	}

	var result []placedInstanceInfo
	var evictedIDs []string
	incarnations := make(map[string]instanceIncarnation, len(placements))
	settledStates := make(map[string]bool, len(placements))
	for _, placementFact := range placements {
		instanceID := strings.TrimPrefix(placementFact.Key, scanPrefix)
		incarnations[instanceID] = nodeAgent.instanceFacts.readRecordedIncarnation(ctx, instanceID)

		// An unread state may be running or starting: it is not settled.
		stateFact, stateError := nodeAgent.store.Get(ctx, types.KeyObservedInstanceState(instanceID))
		var instanceState types.InstanceState // "" without a read fact
		if stateError == nil {
			instanceState = types.InstanceState(stateFact.Value)
		}
		if (stateError == nil || errors.Is(stateError, store.ErrKeyNotFound)) &&
			instanceState != types.InstanceRunning && instanceState != types.InstanceStarting {
			settledStates[instanceID] = true
		}

		// Skip stopped and failed instances, and those marked by controllers via derived/ markers.
		if instanceState == types.InstanceStopped || instanceState == types.InstanceFailed ||
			nodeAgent.isInstanceMarkedForSkip(ctx, instanceID) {
			continue
		}

		// Check for drain eviction marker written by the DrainController.
		evictKey := types.KeyDerivedNodeDrainEvict(nodeAgent.nodeID, instanceID)
		if _, evictError := nodeAgent.store.Get(ctx, evictKey); evictError == nil {
			evictedIDs = append(evictedIDs, instanceID)
			continue
		}

		// Get the service name from observed state, or derive it from the
		// instance ID (<service>-<hash>) when no observed fact exists yet.
		// On fresh deployments the agent hasn't published any observed state,
		// so relying solely on KeyObservedInstanceService would silently skip
		// every newly placed instance.
		serviceName, _ := nodeAgent.readPlacedServiceName(ctx, instanceID)
		if serviceName == "" {
			continue
		}

		result = append(result, placedInstanceInfo{
			id:                instanceID,
			service:           serviceName,
			placementRevision: placementFact.Revision,
			incarnation:       incarnations[instanceID],
		})
	}
	return result, evictedIDs, incarnations, settledStates, nil
}

// reconcileDesiredInstance brings up a single instance that should be running
// but isn't. Secrets are delivered first (waiting-for-secrets, Flow 27), then
// the image is pulled with the delivered credentials, then init steps, volumes,
// spec with read-only secret mounts, and start. Any unmet prerequisite skips
// the instance for this cycle. Only services with legacy_secret_api get a
// secret API token. Returns true when the start counts as an attempt (Flow 33).
func (nodeAgent *Agent) reconcileDesiredInstance(ctx context.Context, instanceInfo placedInstanceInfo) bool {
	image := nodeAgent.lookupInstanceImageFromStore(ctx, instanceInfo)
	if image == "" {
		return false
	}
	// Hash before anything the container is built from is read (Flow 16, M235):
	// a fact written during the build or pull is then never in the stored hash,
	// so detectConfigChange restarts the instance with it.
	configHashBeforeBuild, hashError := nodeAgent.computeServiceConfigHash(ctx, instanceInfo.service)
	if hashError != nil {
		logging.Default().Warn("cannot read config, retrying next cycle", "agent", nodeAgent.nodeID, "instance", instanceInfo.id, "error", hashError.Error())
		return false
	}
	nodeAgent.dropSecretMaterialIfConfigChanged(ctx, instanceInfo.id, configHashBeforeBuild)

	declaredVolumes, volumeGatePassed := nodeAgent.checkVolumeStartGate(ctx, instanceInfo)
	if !volumeGatePassed {
		return false
	}

	secretValues, secretsReady := nodeAgent.prepareInstanceSecretMaterial(ctx, instanceInfo)
	if !secretsReady {
		return false
	}
	credentials := nodeAgent.resolveImagePullCredentials(ctx, instanceInfo.service, secretValues)

	if !nodeAgent.ensureImageAvailable(ctx, instanceInfo, image, credentials) {
		return false
	}

	if len(declaredVolumes) > 0 && !nodeAgent.areVolumesFreeBeforeSetup(ctx, instanceInfo, declaredVolumes) {
		return false
	}

	secretAPIToken, secretAPIBaseURL := nodeAgent.registerLegacySecretAPIToken(ctx, instanceInfo)

	if nodeAgent.hasInitSteps(ctx, instanceInfo.service) {
		initSucceeded := nodeAgent.executeInitializationSteps(ctx, instanceInfo, image)
		if !initSucceeded {
			logging.Default().Warn("init failed, skipping workload start", "agent", nodeAgent.nodeID, "instance", instanceInfo.id)
			if secretAPIToken != "" {
				nodeAgent.secretAPIServer.RevokeInstanceToken(instanceInfo.id)
			}
			return false
		}
	}

	if len(declaredVolumes) > 0 && !nodeAgent.ensureVolumesReadyForStart(ctx, instanceInfo, declaredVolumes) {
		if secretAPIToken != "" {
			nodeAgent.secretAPIServer.RevokeInstanceToken(instanceInfo.id)
		}
		return false
	}

	nodeAgent.publishStatusReason(ctx, instanceInfo, "starting")
	runtimeSpec := nodeAgent.buildRuntimeSpecForInstance(ctx, instanceInfo, image)
	secretMounts, mountError := nodeAgent.buildInstanceSecretMounts(ctx, instanceInfo, secretValues)
	if mountError != nil {
		logging.Default().Warn("cannot build secret mounts, retrying next cycle", "agent", nodeAgent.nodeID, "instance", instanceInfo.id, "error", mountError.Error())
		if secretAPIToken != "" {
			nodeAgent.secretAPIServer.RevokeInstanceToken(instanceInfo.id)
		}
		return false
	}
	runtimeSpec.SecretMounts = secretMounts
	runtimeSpec.ConfigFiles = addSecretHelperIfMounted(runtimeSpec.SecretMounts, runtimeSpec.ConfigFiles)
	if resolveError := nodeAgent.resolveVolumeMountsForSpec(ctx, instanceInfo, declaredVolumes, &runtimeSpec); resolveError != nil {
		if secretAPIToken != "" {
			nodeAgent.secretAPIServer.RevokeInstanceToken(instanceInfo.id)
		}
		return nodeAgent.refuseVolumeStart(ctx, instanceInfo, declaredVolumes, volumeWaitReasonPrefix+resolveError.Error())
	}
	delete(nodeAgent.volumeStartRefusals, instanceInfo.id)
	if secretAPIToken != "" {
		nodeAgent.injectSecretAPIIntoSpec(secretAPIToken, secretAPIBaseURL, &runtimeSpec)
	}
	return nodeAgent.startInstanceAndPublishState(ctx, instanceInfo, image, configHashBeforeBuild, runtimeSpec)
}

// ensureImageAvailable checks that the container image is locally cached,
// pulling it if necessary. Returns true when the image is ready. Returns
// false when the runtime does not support pulling, the image is being
// pulled, or the pull is in backoff — the caller should skip this instance.
// Respects the service's pull_policy fact: "never" skips pulling, "always"
// re-pulls even when cached, "if_not_present" or empty uses cache-first.
// When credentials is non-empty, it is passed as user:pass to the runtime.
func (nodeAgent *Agent) ensureImageAvailable(ctx context.Context, instanceInfo placedInstanceInfo, image string, credentials string) bool {
	imagePuller, supportsPull := nodeAgent.runtime.(runtime.ImagePuller)
	if !supportsPull {
		return true
	}

	switch nodeAgent.decideImagePull(ctx, imagePuller, instanceInfo.service, image) {
	case imagePullForbidden:
		return true
	case imagePullNotNeeded:
		delete(nodeAgent.imagePullBackoffs, instanceInfo.id)
		nodeAgent.clearPullStatusFromStore(ctx, instanceInfo)
		return true
	}
	if nodeAgent.isImagePullDeferred(instanceInfo.id) {
		return false
	}

	nodeAgent.publishInstanceStateToStore(ctx, instanceInfo, types.InstancePulling, "", nil)
	logging.Default().Info("pulling image", "agent", nodeAgent.nodeID, "instance", instanceInfo.id, "image", image)

	if pullError := nodeAgent.pullInstanceImage(ctx, imagePuller, instanceInfo.id, image, credentials); pullError != nil {
		nodeAgent.recordImagePullFailure(ctx, instanceInfo, image, pullError.Error())
		return false
	}

	nodeAgent.clearPullStatusFromStore(ctx, instanceInfo)
	logging.Default().Info("image pulled", "agent", nodeAgent.nodeID, "instance", instanceInfo.id, "image", image)
	return true
}

// recordImagePullFailure increments the backoff counter for an instance and
// writes the pull status to the store so it's visible via cca get instances.
func (nodeAgent *Agent) recordImagePullFailure(ctx context.Context, instanceInfo placedInstanceInfo, image string, errorMessage string) {
	backoffEntry := nodeAgent.countImagePullFailure(instanceInfo.id, errorMessage)

	logging.Default().Warn("image pull failed",
		"agent", nodeAgent.nodeID, "instance", instanceInfo.id, "image", image,
		"attempt", strconv.Itoa(backoffEntry.attempts), "retry_after", backoffEntry.retryAfter.Format(time.RFC3339),
		"error", errorMessage)

	pullStatusJSON, _ := json.Marshal(imagePullStatus{
		Error:      errorMessage,
		Attempts:   backoffEntry.attempts,
		RetryAfter: backoffEntry.retryAfter.Format(time.RFC3339),
		Image:      image,
	})
	statusReason := fmt.Sprintf("pulling image %s (attempt %d): %s", image, backoffEntry.attempts, errorMessage)
	nodeAgent.publishInstanceStateToStore(ctx, instanceInfo, types.InstanceImagePullBackoff, "", nil,
		store.Op{Type: store.OpPut, Key: types.KeyObservedInstancePullStatus(instanceInfo.id), Value: pullStatusJSON},
		statusReasonChange(instanceInfo.id, statusReason))
}

// countImagePullFailure counts a failed pull and sets when the next one may start.
func (nodeAgent *Agent) countImagePullFailure(instanceID string, errorMessage string) *imagePullBackoffEntry {
	backoffEntry, exists := nodeAgent.imagePullBackoffs[instanceID]
	if !exists {
		backoffEntry = &imagePullBackoffEntry{}
		nodeAgent.imagePullBackoffs[instanceID] = backoffEntry
	}
	backoffEntry.attempts++
	backoffEntry.lastError = errorMessage
	backoffEntry.retryAfter = time.Now().Add(backoff.Delay(imagePullBaseDelay, imagePullMaxDelay, backoffEntry.attempts))
	return backoffEntry
}

// publishStatusReason writes a human-readable status reason (guarded) so the
// CLI and API can show why an instance is in its current state.
// It returns whether the write was applied or was not needed.
func (nodeAgent *Agent) publishStatusReason(ctx context.Context, instanceInfo placedInstanceInfo, reason string) bool {
	return nodeAgent.instanceFacts.writeGuarded(ctx, instanceInfo, statusReasonChange(instanceInfo.id, reason))
}

// clearPullStatusFromStore removes the pull-status fact (guarded) after a
// successful or unneeded pull.
func (nodeAgent *Agent) clearPullStatusFromStore(ctx context.Context, instanceInfo placedInstanceInfo) {
	nodeAgent.instanceFacts.writeGuarded(ctx, instanceInfo, store.Op{Type: store.OpDelete, Key: types.KeyObservedInstancePullStatus(instanceInfo.id)})
}

// buildRuntimeSpecForInstance resolves the complete runtime specification for an
// instance by reading config env vars, config files, exposed ports, resource
// limits, and allocating a network IP address from the configured provider.
func (nodeAgent *Agent) buildRuntimeSpecForInstance(ctx context.Context, instanceInfo placedInstanceInfo, image string) runtime.Spec {
	envVars := nodeAgent.resolveServiceConfigEnvVars(ctx, instanceInfo.service)
	configFiles := nodeAgent.resolveServiceConfigFiles(ctx, instanceInfo.service)
	exposedPorts := nodeAgent.lookupServiceExposedPortsFromStore(ctx, instanceInfo.service)
	cpuMillicores, memoryBytes := nodeAgent.nodeReporter.lookupServiceResourcesFromStore(ctx, instanceInfo.service)
	commandArgs := nodeAgent.lookupServiceCommandFromStore(ctx, instanceInfo.service)

	allocatedIP := ""
	if nodeAgent.networkProvider != nil {
		networkIP, allocateError := nodeAgent.networkProvider.AllocateIP(ctx, nodeAgent.nodeID, instanceInfo.id)
		if allocateError != nil {
			logging.Default().Error("failed to allocate IP", "agent", nodeAgent.nodeID, "instance", instanceInfo.id, "error", allocateError.Error())
		} else {
			allocatedIP = networkIP
		}
	}

	return runtime.Spec{
		ID:          instanceInfo.id,
		ServiceName: instanceInfo.service,
		Image:       image,
		Command:     commandArgs,
		Env:         envVars,
		ConfigFiles: configFiles,
		Ports:       exposedPorts,
		IP:          allocatedIP,
		CPUm:        cpuMillicores,
		MemoryB:     memoryBytes,
	}
}

// startInstanceAndPublishState starts an instance, records its resources, host
// ports, observed state, image and configHashBeforeBuild (Flow 16) and the start
// (Flow 33); an instant exit publishes starting. Returns true when the start
// counts as an attempt (handleInstanceStartError for a failed start).
func (nodeAgent *Agent) startInstanceAndPublishState(ctx context.Context, instanceInfo placedInstanceInfo, image string, configHashBeforeBuild string, runtimeSpec runtime.Spec) bool {
	startError := nodeAgent.runtime.Start(ctx, runtimeSpec)
	nodeAgent.invalidateContainerMounts()
	if nodeAgent.declaresExclusiveVolume(ctx, instanceInfo.service) {
		nodeAgent.mountPace.allowNow() // there is a new user to see
	}
	if startError != nil {
		return nodeAgent.handleInstanceStartError(ctx, instanceInfo, image, configHashBeforeBuild, startError)
	}

	nodeAgent.appliedInstanceResources[instanceInfo.id] = appliedResourceAllocation{
		cpuMillicores: runtimeSpec.CPUm,
		memoryBytes:   runtimeSpec.MemoryB,
	}

	nodeAgent.retryBridgeAttachmentIfNeeded(ctx)

	nodeAgent.executePostStartHook(ctx, instanceInfo.id, instanceInfo.service)

	runtimeIP := ""
	if runtimeStatus, statusErr := nodeAgent.runtime.Status(ctx, instanceInfo.id); statusErr == nil && runtimeStatus.IP != "" {
		runtimeIP = runtimeStatus.IP
	}

	// One guarded transaction with the state and host ports (only ports beyond
	// the limit are written first, M267 3g R6-1): started_at (a controller that
	// sees running also sees when this start happened, M241 D10), the readiness
	// reset (review B4), image, config hash (M267 3e) and incarnation (M339). Start
	// facts a store error kept out are carried by the next running publish (3f B2).
	observedState, _ := nodeAgent.observeInstanceState(ctx, instanceInfo.id) // unanswered after a start: starting
	startFacts := []store.Op{
		{Type: store.OpPut, Key: types.KeyObservedInstanceStartedAt(instanceInfo.id), Value: []byte(time.Now().UTC().Format(time.RFC3339Nano))},
		{Type: store.OpDelete, Key: types.KeyObservedInstanceProbeState(instanceInfo.id, types.ProbeReadiness)},
		instanceImageChange(instanceInfo.id, image), instanceConfigHashChange(instanceInfo.id, configHashBeforeBuild),
	}
	startFacts = append(startFacts, nodeAgent.recordStartedIncarnation(instanceInfo)...)
	if observedState == types.InstanceRunning {
		startFacts = append(startFacts, statusReasonChange(instanceInfo.id, "running"))
	}
	// Just started here: no resolved IP means none, so a move's source IP is cleared (M278).
	if nodeAgent.publishInstanceStateWithIPHandling(ctx, instanceInfo, observedState, runtimeIP, clearUnresolvedIP,
		nodeAgent.hostPortChangesIfSupported(instanceInfo.id), startFacts...) {
		delete(nodeAgent.uncommittedStartFacts, instanceInfo.id)
	} else {
		nodeAgent.uncommittedStartFacts[instanceInfo.id] = startFacts
	}
	nodeAgent.recordInstanceStarted(instanceInfo.id)
	return true
}

// handleInstanceStartError revokes the secret API token and records a failed
// start. A process that could not start is an exit with back-off, an attempt
// with the config it was built from (Flow 33, M238); any other start error is
// published failed, for the failure controller to replace the instance.
func (nodeAgent *Agent) handleInstanceStartError(ctx context.Context, instanceInfo placedInstanceInfo, image string, configHashBeforeBuild string, startError error) bool {
	logging.Default().Error("failed to start instance", "agent", nodeAgent.nodeID, "instance", instanceInfo.id, "error", startError.Error())
	if nodeAgent.secretAPIServer != nil {
		nodeAgent.secretAPIServer.RevokeInstanceToken(instanceInfo.id)
	}
	if ctx.Err() != nil {
		return false // the agent is stopping: that is no failure of the instance (M374)
	}
	var runtimeStartError *runtime.StartError
	if errors.As(startError, &runtimeStartError) && nodeAgent.waitsForPreviousContainer(ctx, instanceInfo, runtimeStartError) {
		return false // nothing was started: no start is recorded
	}
	// The failed start belongs to this incarnation: it is not replaced again.
	startFacts := append(nodeAgent.recordStartedIncarnation(instanceInfo), instanceImageChange(instanceInfo.id, image))
	if runtimeStartError != nil && runtimeStartError.ProcessFailed {
		// The stored hash is what a config change during the wait is compared with.
		nodeAgent.instanceFacts.writeGuarded(ctx, instanceInfo,
			append(startFacts, instanceConfigHashChange(instanceInfo.id, configHashBeforeBuild))...)
		processError := runtimeStartError.ProcessError
		if processError == "" {
			processError = runtimeStartError.Reason
		}
		nodeAgent.recordInstanceStartFailure(ctx, instanceInfo, processError)
		return true
	}
	nodeAgent.publishInstanceStateToStore(ctx, instanceInfo, types.InstanceFailed, "", nil,
		append(startFacts, statusReasonChange(instanceInfo.id, "start failed: "+startError.Error()))...)
	return false
}

// instanceConfigHashChange returns the put of observed/instance/{id}/config-hash,
// the hash of the config the instance was last started (or tried) with (Flow 16).
func instanceConfigHashChange(instanceID string, configHash string) store.Op {
	return store.Op{Type: store.OpPut, Key: types.KeyObservedInstanceConfigHash(instanceID), Value: []byte(configHash)}
}

// instanceImageChange returns the put of observed/instance/{id}/image, the
// image the agent last tried to start the instance from.
func instanceImageChange(instanceID string, image string) store.Op {
	return store.Op{Type: store.OpPut, Key: types.KeyObservedInstanceImage(instanceID), Value: []byte(image)}
}

// hostPortChangesIfSupported returns the puts of the instance's host ports
// when the runtime maps them (hostPortChanges), else none.
func (nodeAgent *Agent) hostPortChangesIfSupported(instanceID string) []store.Op {
	hostPortRuntime, hasHostPorts := nodeAgent.runtime.(runtime.HostPortProvider)
	if !hasHostPorts {
		return nil
	}
	return hostPortChanges(instanceID, hostPortRuntime.HostPortsForInstance(instanceID))
}

// publishStateAndNodeChangeCount is how many changes (state and node)
// publishInstanceStateUnlessStopped adds to a state publish.
const publishStateAndNodeChangeCount = 2

// preparePublishChangesWithHostPorts returns the state publish's changes: the
// facts and the host ports that fit (all of them without an overflow). Ports
// beyond the limit it writes first, after a starting publish of identityFacts
// (3h, 3i), then drops what that committed (3j S1); false: no publish.
func (nodeAgent *Agent) preparePublishChangesWithHostPorts(ctx context.Context, instanceInfo placedInstanceInfo, hostPortChanges []store.Op,
	identityFacts []store.Op, otherFacts []store.Op) ([]store.Op, bool) {
	publishFacts := append(slices.Clone(identityFacts), otherFacts...)
	effectiveHostPortChanges := dropNoOpChanges(ctx, nodeAgent.store, hostPortChanges)
	inlineCount := min(len(effectiveHostPortChanges), max(0, maxInstanceFactChangesPerTransaction-publishStateAndNodeChangeCount-len(publishFacts)))
	overflowChanges := effectiveHostPortChanges[inlineCount:]
	if len(overflowChanges) == 0 {
		return append(publishFacts, effectiveHostPortChanges...), true
	}
	// At most 4 identity changes and the readiness delete: far under the limit, no host ports in it.
	startingFacts := append(slices.Clone(identityFacts), dropNoOpChanges(ctx, nodeAgent.store,
		[]store.Op{{Type: store.OpDelete, Key: types.KeyObservedInstanceProbeState(instanceInfo.id, types.ProbeReadiness)}})...)
	if !nodeAgent.publishInstanceStateUnlessStopped(ctx, instanceInfo, types.InstanceStarting, startingFacts) {
		logging.Default().Info("starting publish before the host-port overflow did not commit, not publishing the instance state",
			"agent", nodeAgent.nodeID, "instance", instanceInfo.id)
		return nil, false
	}
	if !nodeAgent.instanceFacts.writeGuarded(ctx, instanceInfo, overflowChanges...) {
		logging.Default().Info("host-port overflow not all written, instance left starting", "agent", nodeAgent.nodeID, "instance", instanceInfo.id)
		return nil, false
	}
	return append(dropNoOpChanges(ctx, nodeAgent.store, publishFacts), effectiveHostPortChanges[:inlineCount]...), true
}

// cleanupStoppedStaleInstance removes a container that has already exited and
// whose instance ID is no longer in the desired set. Unlike cleanupUndesiredInstance,
// it skips lifecycle hooks and graceful stop since the process is already dead.
// The shared teardown (teardownStaleInstance) reads first whether it moved.
func (nodeAgent *Agent) cleanupStoppedStaleInstance(ctx context.Context, instanceID string, view cycleView) {
	nodeAgent.teardownStaleInstance(ctx, instanceID, view, func() error {
		logging.Default().Info("cleaning up stopped stale container", "agent", nodeAgent.nodeID, "instance", instanceID)
		// "Not running" includes paused: the same stop as for a running one (M358).
		stopError := nodeAgent.stopInstanceWithGracePeriod(ctx, instanceID, nodeAgent.lookupServiceNameForInstance(ctx, instanceID), "")
		if stopError != nil && !errors.Is(stopError, errStopUnderWay) {
			logging.Default().Error("failed to remove stopped container", "instance", instanceID, "error", stopError.Error())
		}
		return stopError
	})
}

// teardownStaleInstance is the cleanup of a container no longer desired on
// this node; removeContainer is the caller's stop step and returns its error.
// It first reads whether the instance moved (M267 D2): on a read error it
// touches nothing and the next cycle retries; after a move it keeps the facts
// keyed by instance ID only. The volumes it holds are released before the
// container is touched and finished after it is gone (M326 decisions 4 to 7);
// a failed volume step or incarnation read stops the teardown, container kept.
func (nodeAgent *Agent) teardownStaleInstance(ctx context.Context, instanceID string, view cycleView, removeContainer func() error) {
	if nodeAgent.deferredStopError(instanceID) != nil {
		return // the last stop was not confirmed and the next attempt is not due yet (M358)
	}
	if stop := nodeAgent.runningStops[instanceID]; stop != nil && !stop.hasEnded() {
		return // nothing follows before the container is gone (M381)
	}
	movedElsewhere, checkedPlacementRevision, readError := nodeAgent.isInstanceMovedToAnotherNode(ctx, instanceID)
	if readError != nil {
		logging.Default().Warn("cannot read where the stale instance is placed, leaving its container until the next cycle",
			"agent", nodeAgent.nodeID, "instance", instanceID, "error", readError.Error())
		return
	}
	incarnation := nodeAgent.removalIncarnation(ctx, instanceID, view)
	if incarnation.unreadable {
		return // the container keeps running until the incarnation can be read (M339)
	}
	var releasePlan volumeReleasePlan
	if nodeAgent.storageProvider != nil {
		var proceed bool
		if releasePlan, proceed = nodeAgent.planVolumeReleases(ctx, instanceID, view); !proceed {
			return
		}
	}
	stopError := removeContainer()
	if errors.Is(stopError, errStopUnderWay) {
		return // the cycle that takes the result up goes on from here, with fresh reads (M381 D2)
	}
	removalError := nodeAgent.removalOutcome(ctx, instanceID, stopError) // a success alone is not enough (M358 D3)
	if nodeAgent.storageProvider != nil {
		if removalError == nil && len(releasePlan.exclusiveVolumes) > 0 {
			nodeAgent.mountPace.allowNow()       // the release asks the mounts
			defer nodeAgent.mountPace.allowNow() // and so does the start that waits for it
		}
		nodeAgent.finishVolumeReleases(ctx, instanceID, releasePlan, removalError)
	}
	if removalError != nil {
		// The container may run: its logs, IP, token and state stay, and the next cycle tries again.
		logging.Default().Warn("the stale container is not confirmed gone, keeping what it needs",
			"agent", nodeAgent.nodeID, "instance", instanceID, "error", removalError.Error())
		return
	}
	delete(nodeAgent.appliedInstanceResources, instanceID)
	delete(nodeAgent.imagePullBackoffs, instanceID)
	delete(nodeAgent.uncommittedStartFacts, instanceID)
	// Keyed by ID only: kept while placed on another node, maybe the target's (M267 B2).
	nodeAgent.instanceFacts.deleteUnlessPlacedElsewhere(ctx, instanceID, incarnation, types.KeyObservedInstancePullStatus(instanceID))
	if nodeAgent.secretAPIServer != nil {
		nodeAgent.secretAPIServer.RevokeInstanceToken(instanceID)
	}
	nodeAgent.removeInstanceDataIfSupported(ctx, instanceID)
	nodeAgent.publishRemovedInstanceState(ctx, instanceID, incarnation, movedElsewhere, checkedPlacementRevision)
	nodeAgent.probeScheduler.CleanupInstance(instanceID)
	nodeAgent.releaseStaleInstanceNetwork(ctx, instanceID, incarnation)
}

// releaseStaleInstanceNetwork returns the instance's IP to this node's pool
// and deletes network/allocation/{id} unless the instance is placed on another
// node (M267 B2): keyed by instance ID only, it may already be the target's.
func (nodeAgent *Agent) releaseStaleInstanceNetwork(ctx context.Context, instanceID string, incarnation instanceIncarnation) {
	if nodeAgent.networkProvider == nil {
		return
	}
	if releaseError := nodeAgent.networkProvider.ReleaseIP(ctx, nodeAgent.nodeID, instanceID); releaseError != nil {
		logging.Default().Error("failed to release IP for stale instance", "instance", instanceID, "error", releaseError.Error())
	}
	nodeAgent.instanceFacts.deleteUnlessPlacedElsewhere(ctx, instanceID, incarnation, types.KeyNetworkAllocation(instanceID))
}

// publishRemovedInstanceState writes stopped for an instance whose container
// this agent removed, only while placement/instance/{id} has the revision the
// move check read (3f P2) and it was not re-created (M339). A moved
// instance, before or during the stop (3g R6-3), is marked pending instead:
// stopped is final (M267 D2, D4).
func (nodeAgent *Agent) publishRemovedInstanceState(ctx context.Context, instanceID string, incarnation instanceIncarnation,
	movedElsewhere bool, checkedPlacementRevision int64) {
	if movedElsewhere {
		nodeAgent.markMovedInstancePending(ctx, instanceID, incarnation)
		return
	}
	swapped, transactionError := nodeAgent.store.Transaction(ctx,
		[]store.Compare{{Key: types.KeyPlacementInstance(instanceID), Revision: checkedPlacementRevision}, incarnation.guard(instanceID)},
		[]store.Op{{Type: store.OpPut, Key: types.KeyObservedInstanceState(instanceID), Value: []byte(string(types.InstanceStopped))}}, nil)
	switch {
	case transactionError != nil:
		logging.Default().Error("failed to publish stopped state", "instance", instanceID, "error", transactionError.Error())
	case !swapped:
		logging.Default().Info("placement or incarnation changed during the removal, not publishing stopped", "agent", nodeAgent.nodeID, "instance", instanceID)
		// Moved during pre_stop or grace: the removed container must not stay running and ready (3g R6-3).
		movedDuringStop, _, readError := nodeAgent.isInstanceMovedToAnotherNode(ctx, instanceID)
		switch {
		case readError != nil:
			logging.Default().Warn("cannot read where the removed instance is placed, leaving its state", "agent", nodeAgent.nodeID,
				"instance", instanceID, "error", readError.Error())
		case movedDuringStop:
			nodeAgent.markMovedInstancePending(ctx, instanceID, incarnation)
		}
	}
}

// markMovedInstancePending sets a moved instance, whose container this agent
// removed, to pending and deletes its readiness, so it leaves the endpoints
// until the target publishes it (M267 D4). One transaction on the revisions of
// node (still this node), state and incarnation: a target publish always wins.
func (nodeAgent *Agent) markMovedInstancePending(ctx context.Context, instanceID string, incarnation instanceIncarnation) {
	nodeKey := types.KeyObservedInstanceNode(instanceID)
	nodeFact, nodeReadError := nodeAgent.store.Get(ctx, nodeKey)
	switch {
	case errors.Is(nodeReadError, store.ErrKeyNotFound), nodeReadError == nil && string(nodeFact.Value) != nodeAgent.nodeID:
		logging.Default().Info("moved instance not published by this node, leaving its state", "agent", nodeAgent.nodeID, "instance", instanceID)
		return
	case nodeReadError != nil:
		logging.Default().Error("cannot read moved instance's node, leaving its state", "agent", nodeAgent.nodeID, "instance", instanceID, "error", nodeReadError.Error())
		return
	}
	stateKey := types.KeyObservedInstanceState(instanceID)
	var stateRevision int64 // 0: the state must still not exist
	stateFact, stateReadError := nodeAgent.store.Get(ctx, stateKey)
	switch {
	case stateReadError == nil && types.InstanceState(stateFact.Value) == types.InstanceStopped:
		return // a stop is final (M241 2i.1)
	case stateReadError == nil:
		stateRevision = stateFact.Revision
	case !errors.Is(stateReadError, store.ErrKeyNotFound):
		logging.Default().Error("cannot read moved instance's state, leaving it", "agent", nodeAgent.nodeID, "instance", instanceID, "error", stateReadError.Error())
		return
	}
	swapped, transactionError := nodeAgent.store.Transaction(ctx,
		[]store.Compare{{Key: nodeKey, Revision: nodeFact.Revision}, {Key: stateKey, Revision: stateRevision}, incarnation.guard(instanceID)},
		[]store.Op{
			{Type: store.OpPut, Key: stateKey, Value: []byte(string(types.InstancePending))},
			{Type: store.OpDelete, Key: types.KeyObservedInstanceProbeState(instanceID, types.ProbeReadiness)},
		}, nil)
	if transactionError != nil {
		logging.Default().Error("failed to mark moved instance pending", "agent", nodeAgent.nodeID, "instance", instanceID,
			"error", transactionError.Error())
		return
	}
	if !swapped {
		logging.Default().Info("moved instance changed meanwhile (the target published it), leaving its state",
			"agent", nodeAgent.nodeID, "instance", instanceID)
		return
	}
	logging.Default().Info("removed moved instance, marked pending until the target publishes it",
		"agent", nodeAgent.nodeID, "instance", instanceID)
}

// isInstanceMovedToAnotherNode reports whether placement/instance/{id} names
// another node and no controller stopped the instance (a rebalance move), and
// the placement's revision it read (0: absent). No placement, a placement on
// this node or a controller stop are not a move.
func (nodeAgent *Agent) isInstanceMovedToAnotherNode(ctx context.Context, instanceID string) (bool, int64, error) {
	placementFact, placementError := nodeAgent.store.Get(ctx, types.KeyPlacementInstance(instanceID))
	if errors.Is(placementError, store.ErrKeyNotFound) {
		return false, 0, nil
	}
	if placementError != nil {
		return false, 0, placementError
	}
	if string(placementFact.Value) == nodeAgent.nodeID {
		return false, placementFact.Revision, nil
	}
	controllerStopped, stopMarkerError := nodeAgent.isControllerStopped(ctx, instanceID)
	if stopMarkerError != nil {
		return false, 0, stopMarkerError
	}
	return !controllerStopped, placementFact.Revision, nil
}

// isControllerStopped reports whether derived/instance/{id}/controller_stopped
// is "true", as the scheduler and the API read it (every writer writes "true").
// A missing marker is false with no error; any other read error is returned.
func (nodeAgent *Agent) isControllerStopped(ctx context.Context, instanceID string) (bool, error) {
	stopMarkerFact, stopMarkerError := nodeAgent.store.Get(ctx, types.KeyDerivedInstanceControllerStopped(instanceID))
	if errors.Is(stopMarkerError, store.ErrKeyNotFound) {
		return false, nil
	}
	if stopMarkerError != nil {
		return false, stopMarkerError
	}
	return string(stopMarkerFact.Value) == "true", nil
}

// removeInstanceDataIfSupported deletes what the runtime keeps for an instance
// beyond its container (current and previous run logs) once the instance has
// left the node (M234). Runtimes without such data do not implement it.
func (nodeAgent *Agent) removeInstanceDataIfSupported(ctx context.Context, instanceID string) {
	dataRemover, keepsInstanceData := nodeAgent.runtime.(runtime.InstanceDataRemover)
	if !keepsInstanceData {
		return
	}
	if removeError := dataRemover.RemoveInstanceData(ctx, instanceID); removeError != nil {
		logging.Default().Error("failed to remove instance data", "instance", instanceID, "error", removeError.Error())
	}
}

// sweepInstanceData removes runtime data (logs) of instances that are neither
// placed on this node nor known to the runtime, exited containers included:
// left behind by a graceful agent stop (StopAll) or a removal while the agent
// was down. Mirrors sweepSecretMaterial (M234 review).
func (nodeAgent *Agent) sweepInstanceData(ctx context.Context, desiredByID map[string]bool, runtimeStatuses []runtime.Status) {
	dataRemover, keepsInstanceData := nodeAgent.runtime.(runtime.InstanceDataRemover)
	if !keepsInstanceData {
		return
	}
	knownToRuntime := make(map[string]bool, len(runtimeStatuses))
	for _, runtimeStatus := range runtimeStatuses {
		knownToRuntime[runtimeStatus.ID] = true
	}
	instanceIDs, listError := dataRemover.ListInstanceDataIDs(ctx)
	if listError != nil {
		logging.Default().Warn("cannot list instance data", "agent", nodeAgent.nodeID, "error", listError.Error())
		return
	}
	for _, instanceID := range instanceIDs {
		if desiredByID[instanceID] || knownToRuntime[instanceID] {
			continue
		}
		if removeError := dataRemover.RemoveInstanceData(ctx, instanceID); removeError != nil {
			logging.Default().Error("failed to remove orphaned instance data", "instance", instanceID, "error", removeError.Error())
			continue
		}
		logging.Default().Info("removed orphaned instance data", "agent", nodeAgent.nodeID, "instance", instanceID)
	}
}

// cleanupUndesiredInstance tears down a running instance that is no longer
// placed on this node through teardownStaleInstance (secrets, volumes, probe
// state, network, stopped state); its stop step runs the pre_stop hook and
// stops the container with the service's grace period.
func (nodeAgent *Agent) cleanupUndesiredInstance(ctx context.Context, instanceID string, view cycleView) {
	nodeAgent.teardownStaleInstance(ctx, instanceID, view, func() error {
		serviceName := nodeAgent.lookupServiceNameForInstance(ctx, instanceID)
		hookCommand := nodeAgent.preStopHookCommand(ctx, instanceID, serviceName)
		stopError := nodeAgent.stopInstanceWithGracePeriod(ctx, instanceID, serviceName, hookCommand)
		if stopError != nil && !errors.Is(stopError, errStopUnderWay) {
			logging.Default().Error("failed to stop instance", "instance", instanceID, "error", stopError.Error())
		}
		return stopError
	})
}

// lookupInstanceImageFromStore returns the image recorded for the instance when
// it was created, so starts and in-place restarts never move it to another image
// (M241 D1). Only an instance without a recorded image (created before images
// were recorded) falls back to the service's desired image, logged once per
// instance; any other read error returns "", skipping the start (review B5).
func (nodeAgent *Agent) lookupInstanceImageFromStore(ctx context.Context, instanceInfo placedInstanceInfo) string {
	recordedImageFact, getError := nodeAgent.store.Get(ctx, types.KeyDerivedInstanceImage(instanceInfo.id))
	if getError == nil && len(recordedImageFact.Value) > 0 {
		return string(recordedImageFact.Value)
	}
	if getError != nil && !errors.Is(getError, store.ErrKeyNotFound) {
		logging.Default().Warn("cannot read the instance's recorded image, retrying next cycle",
			"agent", nodeAgent.nodeID, "instance", instanceInfo.id, "error", getError.Error())
		return ""
	}
	serviceImage := nodeAgent.lookupServiceImageFromStore(ctx, instanceInfo.service)
	if !nodeAgent.imageFallbackLogged[instanceInfo.id] {
		nodeAgent.imageFallbackLogged[instanceInfo.id] = true
		logging.Default().Info("instance has no recorded image, using the service image",
			"agent", nodeAgent.nodeID, "instance", instanceInfo.id, "image", serviceImage)
	}
	return serviceImage
}

// outdatedContainer is what differs between an instance's container and what
// is recorded for it: the image (M241) or the incarnation (M339).
type outdatedContainer struct {
	startedImage  string // startedImage is the image the agent last started (observed).
	recordedImage string // recordedImage is the image recorded for the instance.
	incarnation   int64  // incarnation is the recorded incarnation.
}

// replaceOutdatedContainer ensures a running container belongs to the recorded
// incarnation and image: an outdated one is stopped and the next cycle starts
// anew. Returns true when the container is outdated, also if the stop failed.
func (nodeAgent *Agent) replaceOutdatedContainer(ctx context.Context, instanceInfo placedInstanceInfo) bool {
	outdated, isOutdated := nodeAgent.findOutdatedContainer(ctx, instanceInfo)
	if !isOutdated {
		return false
	}
	logging.Default().Info("container is of an earlier incarnation or another image, replacing it",
		"agent", nodeAgent.nodeID, "instance", instanceInfo.id, "incarnation", strconv.FormatInt(outdated.incarnation, 10),
		"running_image", outdated.startedImage, "recorded_image", outdated.recordedImage)
	if !nodeAgent.isReplacementImageReady(ctx, instanceInfo) {
		return true // the old container keeps running until the new image is here (M358)
	}
	hookCommand := nodeAgent.preStopHookCommand(ctx, instanceInfo.id, instanceInfo.service)
	nodeAgent.removeForRestart(ctx, instanceInfo, hookCommand, func() {
		delete(nodeAgent.crashLoopBackoffs, instanceInfo.id) // a new incarnation starts without the old one's back-off
	})
	return true
}

// findOutdatedContainer reports whether the instance's container is of an
// earlier incarnation or runs another image than recorded: it owns none of the
// new one's exits, back-off or restarts (M241 2e.1, 2f; M339). A missing image
// fact or a read error is no difference.
func (nodeAgent *Agent) findOutdatedContainer(ctx context.Context, instanceInfo placedInstanceInfo) (outdatedContainer, bool) {
	outdated := outdatedContainer{incarnation: instanceInfo.incarnation.number}
	recordedImageFact, recordedError := nodeAgent.store.Get(ctx, types.KeyDerivedInstanceImage(instanceInfo.id))
	startedImageFact, startedError := nodeAgent.store.Get(ctx, types.KeyObservedInstanceImage(instanceInfo.id))
	if recordedError == nil && startedError == nil {
		outdated.recordedImage, outdated.startedImage = string(recordedImageFact.Value), string(startedImageFact.Value)
	}
	onAnotherImage := outdated.recordedImage != "" && outdated.startedImage != "" && outdated.recordedImage != outdated.startedImage
	// Compared on every call: it also adopts a number that fell back.
	ofEarlierIncarnation := nodeAgent.isContainerOfEarlierIncarnation(ctx, instanceInfo.id, instanceInfo.incarnation)
	return outdated, onAnotherImage || ofEarlierIncarnation
}

// cleanupStaleImageFallbackLogs forgets the logged image fallbacks and new
// incarnations of instances no longer placed on this node.
func (nodeAgent *Agent) cleanupStaleImageFallbackLogs(desiredByID map[string]bool) {
	for loggedInstanceID := range nodeAgent.imageFallbackLogged {
		if !desiredByID[loggedInstanceID] {
			delete(nodeAgent.imageFallbackLogged, loggedInstanceID)
		}
	}
	for loggedInstanceID := range nodeAgent.incarnationLoggedImage {
		if !desiredByID[loggedInstanceID] {
			delete(nodeAgent.incarnationLoggedImage, loggedInstanceID)
		}
	}
}

// lookupServiceImageFromStore retrieves the container image reference for the
// given service from the desired-state section of the store. Returns an empty
// string if the image fact is missing.
func (nodeAgent *Agent) lookupServiceImageFromStore(ctx context.Context, service string) string {
	factEntry, err := nodeAgent.store.Get(ctx, types.KeyDesiredServiceImage(service))
	if err != nil {
		return ""
	}
	return string(factEntry.Value)
}

// lookupServicePullPolicyFromStore retrieves the image pull policy for the given
// service. Returns empty string (cache first) when no policy is set.
func (nodeAgent *Agent) lookupServicePullPolicyFromStore(ctx context.Context, service string) imagePullPolicy {
	factEntry, err := nodeAgent.store.Get(ctx, types.KeyDesiredServicePullPolicy(service))
	if err != nil {
		return ""
	}
	return imagePullPolicy(factEntry.Value)
}

// imagePullPolicy is a service's pull_policy; empty and "if_not_present" pull an image that is not cached.
type imagePullPolicy string

// The pull policies.
const (
	pullAlways imagePullPolicy = "always" // pullAlways pulls also a cached image.
	pullNever  imagePullPolicy = "never"  // pullNever never pulls.
)

// imagePullDecision is what the policy and the cache say about a pull.
type imagePullDecision int

// The pull decisions.
const (
	imagePullNeeded    imagePullDecision = iota // imagePullNeeded means the image must be pulled.
	imagePullNotNeeded                          // imagePullNotNeeded means the cached image serves.
	imagePullForbidden                          // imagePullForbidden means the policy never pulls.
)

// decideImagePull applies the service's pull policy to the image.
func (nodeAgent *Agent) decideImagePull(ctx context.Context, imagePuller runtime.ImagePuller, service string,
	image string) imagePullDecision {
	switch policy := nodeAgent.lookupServicePullPolicyFromStore(ctx, service); {
	case policy == pullNever:
		return imagePullForbidden
	case policy != pullAlways && imagePuller.IsImageCached(ctx, image):
		return imagePullNotNeeded
	}
	return imagePullNeeded
}

// isImagePullDeferred reports whether the instance's next pull is not due after a failed one.
func (nodeAgent *Agent) isImagePullDeferred(instanceID string) bool {
	backoffEntry, failedBefore := nodeAgent.imagePullBackoffs[instanceID]
	return failedBefore && time.Now().Before(backoffEntry.retryAfter)
}

// pullInstanceImage pulls within the time limit; a success ends the instance's back-off.
func (nodeAgent *Agent) pullInstanceImage(ctx context.Context, imagePuller runtime.ImagePuller, instanceID string,
	image string, credentials string) error {
	pullContext, cancelPull := context.WithTimeout(ctx, imagePullTimeout)
	defer cancelPull()
	pullError := imagePuller.PullImage(pullContext, image, credentials)
	if pullError == nil {
		delete(nodeAgent.imagePullBackoffs, instanceID)
	}
	return pullError
}

// lookupImagePullSecretFromStore retrieves the image pull secret name for the
// given service. Returns empty string when no secret is configured.
func (nodeAgent *Agent) lookupImagePullSecretFromStore(ctx context.Context, service string) string {
	factEntry, err := nodeAgent.store.Get(ctx, types.KeyDesiredServiceImagePullSecret(service))
	if err != nil {
		return ""
	}
	return string(factEntry.Value)
}

// resolveImagePullCredentials returns "user:pass" for the runtime from the
// delivered image pull secret (Flow 22 after M174). Returns empty string if no
// secret is configured or the delivered value is not valid credentials JSON.
func (nodeAgent *Agent) resolveImagePullCredentials(ctx context.Context, service string, secretValues map[string][]byte) string {
	secretName := nodeAgent.lookupImagePullSecretFromStore(ctx, service)
	if secretName == "" {
		return ""
	}
	plaintext, delivered := secretValues[secretName]
	if !delivered {
		logging.Default().Error("image pull secret was not delivered", "agent", nodeAgent.nodeID, "service", service, "secret", secretName)
		return ""
	}
	var registryCredentials struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if parseError := json.Unmarshal(plaintext, &registryCredentials); parseError != nil {
		logging.Default().Error("invalid image pull secret JSON", "agent", nodeAgent.nodeID, "service", service, "secret", secretName, "error", parseError.Error())
		return ""
	}
	if registryCredentials.Username == "" || registryCredentials.Password == "" {
		logging.Default().Error("image pull secret missing username or password", "agent", nodeAgent.nodeID, "service", service, "secret", secretName)
		return ""
	}
	return registryCredentials.Username + ":" + registryCredentials.Password
}

// lookupServiceCommandFromStore retrieves the container command override for the
// given service from the desired-state section of the store. Returns nil if no
// command is set (the image default CMD will be used). When the command string
// contains shell metacharacters (pipes, redirects, variables, compound
// statements), it is wrapped in "sh -c" for evaluation. Simple commands are
// split into tokens and passed directly so they work with container images that
// have custom entrypoints (e.g. Airflow checks $1 before delegating).
func (nodeAgent *Agent) lookupServiceCommandFromStore(ctx context.Context, service string) []string {
	factEntry, lookupError := nodeAgent.store.Get(ctx, types.KeyDesiredServiceCommand(service))
	if lookupError != nil || string(factEntry.Value) == "" {
		return nil
	}
	commandString := string(factEntry.Value)
	if commandRequiresShell(commandString) {
		return []string{"sh", "-c", commandString}
	}
	return splitSimpleCommand(commandString)
}

// commandRequiresShell returns true when the command string contains shell
// metacharacters that need interpretation by a shell (pipes, redirects,
// variable expansion, compound statements, subshells, globbing).
func commandRequiresShell(commandString string) bool {
	return strings.ContainsAny(commandString, "|&;<>$`(){}*?!~")
}

// splitSimpleCommand splits a shell-style command string into tokens, respecting
// single and double quotes. This handles commands like: airflow webserver,
// bash -c 'long command', and redis-server --save "60 1000".
func splitSimpleCommand(commandString string) []string {
	var tokens []string
	var currentToken strings.Builder
	inSingleQuote := false
	inDoubleQuote := false

	for index := 0; index < len(commandString); index++ {
		currentChar := commandString[index]
		switch {
		case currentChar == '\'' && !inDoubleQuote:
			inSingleQuote = !inSingleQuote
		case currentChar == '"' && !inSingleQuote:
			inDoubleQuote = !inDoubleQuote
		case currentChar == ' ' && !inSingleQuote && !inDoubleQuote:
			if currentToken.Len() > 0 {
				tokens = append(tokens, currentToken.String())
				currentToken.Reset()
			}
		default:
			currentToken.WriteByte(currentChar)
		}
	}
	if currentToken.Len() > 0 {
		tokens = append(tokens, currentToken.String())
	}
	return tokens
}

// lookupServiceExposedPortsFromStore reads all exposed port declarations for
// the given service and returns them as a slice of port numbers.
func (nodeAgent *Agent) lookupServiceExposedPortsFromStore(ctx context.Context, service string) []int {
	exposeFacts, err := nodeAgent.store.Scan(ctx, fmt.Sprintf("%s/service/%s/expose/", types.PrefixDesired, service))
	if err != nil || len(exposeFacts) == 0 {
		return nil
	}

	ports := make([]int, 0, len(exposeFacts))
	for _, fact := range exposeFacts {
		portStr := fact.Key[strings.LastIndex(fact.Key, "/")+1:]
		if parsedPort, err := strconv.Atoi(portStr); err == nil {
			ports = append(ports, parsedPort)
		}
	}
	return ports
}

// resolveServiceConfigEnvVars reads the desired config env vars for a service
// from the store and returns them as a map for the runtime spec.
func (nodeAgent *Agent) resolveServiceConfigEnvVars(ctx context.Context, serviceName string) map[string]string {
	facts, err := nodeAgent.store.Scan(ctx, types.ScanDesiredServiceConfig(serviceName))
	if err != nil || len(facts) == 0 {
		return nil
	}
	return configFactsUnderPrefix(facts, serviceConfigEnvPrefix(serviceName))
}

// serviceConfigEnvPrefix is the key prefix of a service's env var facts.
func serviceConfigEnvPrefix(serviceName string) string {
	return fmt.Sprintf("%s/service/%s/config/env/", types.PrefixDesired, serviceName)
}

// serviceConfigFilePrefix is the key prefix of a service's config file facts.
func serviceConfigFilePrefix(serviceName string) string {
	return fmt.Sprintf("%s/service/%s/config/file/", types.PrefixDesired, serviceName)
}

// configFactsUnderPrefix maps the name after keyPrefix to the value for every
// fact under keyPrefix (env var names, config file paths).
func configFactsUnderPrefix(facts []store.Fact, keyPrefix string) map[string]string {
	entries := make(map[string]string)
	for _, fact := range facts {
		if strings.HasPrefix(fact.Key, keyPrefix) {
			entries[strings.TrimPrefix(fact.Key, keyPrefix)] = string(fact.Value)
		}
	}
	return entries
}

// resolveServiceConfigFiles reads the desired config file mount definitions for
// a service from the store and returns them as a map from container-absolute
// file path to file content string.
func (nodeAgent *Agent) resolveServiceConfigFiles(ctx context.Context, serviceName string) map[string]string {
	facts, err := nodeAgent.store.Scan(ctx, types.ScanDesiredServiceConfig(serviceName))
	if err != nil || len(facts) == 0 {
		return nil
	}
	return configFactsUnderPrefix(facts, serviceConfigFilePrefix(serviceName))
}

// hasConfigChangedSinceStart reports whether the service's config hash differs
// from the one stored when the instance was last started. A read error is not
// a config change: nothing is ever stopped on it.
func (nodeAgent *Agent) hasConfigChangedSinceStart(ctx context.Context, instanceInfo placedInstanceInfo) bool {
	storedHashFact, getError := nodeAgent.store.Get(ctx, types.KeyObservedInstanceConfigHash(instanceInfo.id))
	if getError != nil {
		return false
	}
	currentHash, hashError := nodeAgent.computeServiceConfigHash(ctx, instanceInfo.service)
	return hashError == nil && currentHash != string(storedHashFact.Value)
}

// dropSecretMaterialIfConfigChanged removes the instance's tmpfs secret
// material when its stored config hash differs from currentHash, so a restart
// of a stopped or crash-looping instance re-fetches current values (M236).
func (nodeAgent *Agent) dropSecretMaterialIfConfigChanged(ctx context.Context, instanceID string, currentHash string) {
	if nodeAgent.secretMaterialStore == nil {
		return
	}
	storedHashFact, getError := nodeAgent.store.Get(ctx, types.KeyObservedInstanceConfigHash(instanceID))
	if getError == nil && string(storedHashFact.Value) != currentHash {
		nodeAgent.secretMaterialStore.RemoveInstance(instanceID)
	}
}

// detectConfigChange checks whether the config hash for a running instance has
// changed since it was started. If so, stops the container so the next cycle
// restarts it with the new config. Returns true if the instance was stopped.
func (nodeAgent *Agent) detectConfigChange(ctx context.Context, instanceInfo placedInstanceInfo) bool {
	if !nodeAgent.hasConfigChangedSinceStart(ctx, instanceInfo) {
		return false
	}
	logging.Default().Info("config changed, restarting instance",
		"agent", nodeAgent.nodeID, "instance", instanceInfo.id,
		"service", instanceInfo.service)
	hookCommand := nodeAgent.preStopHookCommand(ctx, instanceInfo.id, instanceInfo.service)
	// The container needs its secret material until it is gone.
	nodeAgent.removeForRestart(ctx, instanceInfo, hookCommand, func() {
		if nodeAgent.secretMaterialStore != nil {
			nodeAgent.secretMaterialStore.RemoveInstance(instanceInfo.id) // config restart re-fetches current secret values
		}
	})
	return true
}

// preStopHookCommand returns the pre_stop command to run before the instance's stop, "" when there is none.
func (nodeAgent *Agent) preStopHookCommand(ctx context.Context, instanceID string, serviceName string) string {
	if serviceName == "" || nodeAgent.failedStops[instanceID] != nil {
		return "" // the hook already ran before the first attempt (M358)
	}
	hookFact, getError := nodeAgent.store.Get(ctx, types.KeyDesiredServiceLifecyclePreStop(serviceName))
	if getError != nil {
		return ""
	}
	return string(hookFact.Value)
}

// executePostStartHook runs the service's post_start command inside the started instance.
func (nodeAgent *Agent) executePostStartHook(ctx context.Context, instanceID string, serviceName string) {
	hookFact, getError := nodeAgent.store.Get(ctx, types.KeyDesiredServiceLifecyclePostStart(serviceName))
	if getError != nil || len(hookFact.Value) == 0 {
		return
	}
	runLifecycleHook(ctx, nodeAgent.runtime, nodeAgent.nodeID, instanceID, postStartHook, string(hookFact.Value))
}

// runLifecycleHook runs a hook command inside a running instance. Hooks are best-effort: failures are logged
// but do not block the stop or start.
func runLifecycleHook(ctx context.Context, runtimeAdapter runtime.Runtime, nodeID, instanceID, hookType, hookCommand string) {
	hookContext, cancelHook := context.WithTimeout(ctx, lifecycleHookTimeout)
	defer cancelHook()

	logging.Default().Info("executing lifecycle hook",
		"agent", nodeID, "instance", instanceID,
		"hook", hookType, "command", hookCommand)

	if execError := runtimeAdapter.Exec(hookContext, instanceID, runtime.ExecSpec{Command: hookCommand}); execError != nil {
		logging.Default().Warn("lifecycle hook failed",
			"agent", nodeID, "instance", instanceID,
			"hook", hookType, "error", execError.Error())
	}
}

// lookupServiceNameForInstance reads the observed service name for an instance
// from the store. Returns empty string if not found.
func (nodeAgent *Agent) lookupServiceNameForInstance(ctx context.Context, instanceID string) string {
	serviceFact, getError := nodeAgent.store.Get(ctx, types.KeyObservedInstanceService(instanceID))
	if getError != nil {
		return ""
	}
	return string(serviceFact.Value)
}

// computeServiceConfigHash hashes a service's config inputs: env vars, files,
// grants, connections, pull secret, secret value generations (M236); none
// hash as the empty input (M235). A failed store read returns an error, never
// a hash of what could be read, so a store blip is not mistaken for a change.
func (nodeAgent *Agent) computeServiceConfigHash(ctx context.Context, serviceName string) (string, error) {
	configFacts, configScanError := nodeAgent.store.Scan(ctx, types.ScanDesiredServiceConfig(serviceName))
	if configScanError != nil {
		return "", fmt.Errorf("read config of service %s: %w", serviceName, configScanError)
	}
	secretFacts, secretScanError := nodeAgent.store.Scan(ctx, types.ScanDesiredServiceSecrets(serviceName))
	if secretScanError != nil {
		return "", fmt.Errorf("read secret grants of service %s: %w", serviceName, secretScanError)
	}
	hasher := sha256.New()
	writeSortedConfigEntries(hasher, "env:", configFactsUnderPrefix(configFacts, serviceConfigEnvPrefix(serviceName)))
	writeSortedConfigEntries(hasher, "file:", configFactsUnderPrefix(configFacts, serviceConfigFilePrefix(serviceName)))
	for _, secretFact := range secretFacts {
		hasher.Write([]byte("secret:" + secretFact.Key + "=" + string(secretFact.Value) + "\n"))
	}
	if referenceError := nodeAgent.writeSecretReferenceEntries(ctx, hasher, serviceName); referenceError != nil {
		return "", referenceError
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

// writeSecretReferenceEntries appends the M236 hash inputs (design D2):
// connections (name@mount path = definition), the pull secret and the generation
// (> 1 only) of every secret the service uses. A service with none of them
// writes nothing, so its hash is unchanged.
func (nodeAgent *Agent) writeSecretReferenceEntries(ctx context.Context, hasher io.Writer, serviceName string) error {
	requirements, requirementsError := nodeAgent.loadServiceSecretRequirements(ctx, serviceName)
	if requirementsError != nil {
		return requirementsError
	}
	connectionEntries := make(map[string]string, len(requirements.connectionDefinitions))
	for connectionName, connectionDefinition := range requirements.connectionDefinitions {
		connectionEntries[connectionName+"@"+requirements.connectionMountPaths[connectionName]] = connectionDefinition
	}
	writeSortedConfigEntries(hasher, "connection:", connectionEntries)
	if requirements.pullSecretName != "" {
		_, _ = hasher.Write([]byte("pull_secret=" + requirements.pullSecretName + "\n"))
	}
	changedGenerations := make(map[string]string)
	usedSecretNames := make(map[string]bool, len(requirements.grantMountPaths)+len(requirements.referencedSecretNames))
	for secretName := range requirements.grantMountPaths {
		usedSecretNames[secretName] = true
	}
	for secretName := range requirements.referencedSecretNames {
		usedSecretNames[secretName] = true
	}
	for secretName := range usedSecretNames {
		generationFact, getError := nodeAgent.store.Get(ctx, types.KeyDesiredSecretGeneration(secretName))
		if errors.Is(getError, store.ErrKeyNotFound) {
			continue
		}
		if getError != nil {
			return fmt.Errorf("read value generation of secret %s: %w", secretName, getError)
		}
		if generationValue := string(generationFact.Value); generationValue != strconv.FormatInt(types.InitialSecretGeneration, 10) {
			changedGenerations[secretName] = generationValue
		}
	}
	writeSortedConfigEntries(hasher, "generation:", changedGenerations)
	return nil
}

// writeSortedConfigEntries writes "<label><name>=<value>\n" for each entry in
// name order: the format every stored config hash was built with.
func writeSortedConfigEntries(hasher io.Writer, label string, entries map[string]string) {
	sortedNames := make([]string, 0, len(entries))
	for entryName := range entries {
		sortedNames = append(sortedNames, entryName)
	}
	sort.Strings(sortedNames)
	for _, entryName := range sortedNames {
		_, _ = hasher.Write([]byte(label + entryName + "=" + entries[entryName] + "\n"))
	}
}

// resolveSecretAPIBaseURL computes the HTTP base URL for the secret API server,
// using the advertise address when configured so containers on the network can
// reach the agent's API.
func (nodeAgent *Agent) resolveSecretAPIBaseURL() string {
	secretAPIAddress := nodeAgent.secretAPIServer.httpServer.Addr
	if nodeAgent.advertiseAddress != "" {
		_, port, splitError := net.SplitHostPort(secretAPIAddress)
		if splitError == nil {
			secretAPIAddress = net.JoinHostPort(nodeAgent.advertiseAddress, port)
		}
	}
	return "http://" + secretAPIAddress
}

// injectSecretAPIIntoSpec adds CCA_SECRET_URL, CCA_SECRET_TOKEN, and the
// cca-secret helper script to a runtime spec. The token must already be
// registered via SecretAPIServer.RegisterInstanceToken before calling this.
func (nodeAgent *Agent) injectSecretAPIIntoSpec(secretAPIToken string, secretAPIBaseURL string, runtimeSpec *runtime.Spec) {
	if runtimeSpec.Env == nil {
		runtimeSpec.Env = make(map[string]string)
	}
	runtimeSpec.Env["CCA_SECRET_URL"] = secretAPIBaseURL
	runtimeSpec.Env["CCA_SECRET_TOKEN"] = secretAPIToken

	if runtimeSpec.ConfigFiles == nil {
		runtimeSpec.ConfigFiles = make(map[string]string)
	}
	runtimeSpec.ConfigFiles[ccaSecretHelperPath] = ccaSecretHelperScript
}

// assembleConnectionURL reads a connection definition from the store, takes
// the password from the delivered secret values, and builds a standard
// connection URL: driver://user:password@host:port/database
func (nodeAgent *Agent) assembleConnectionURL(ctx context.Context, connectionName string, secretValues map[string][]byte) string {
	connectionFact, getError := nodeAgent.store.Get(ctx, types.KeyDesiredConnection(connectionName))
	if getError != nil {
		logging.Default().Error("connection definition not found",
			"agent", nodeAgent.nodeID, "connection", connectionName)
		return ""
	}
	connectionDef := parseConnectionJSON(string(connectionFact.Value))
	if connectionDef.driver == "" || connectionDef.host == "" {
		logging.Default().Error("connection definition missing driver or host",
			"agent", nodeAgent.nodeID, "connection", connectionName)
		return ""
	}

	password := ""
	if connectionDef.secret != "" {
		deliveredPassword, delivered := secretValues[connectionDef.secret]
		if !delivered {
			logging.Default().Error("connection secret was not delivered",
				"agent", nodeAgent.nodeID, "connection", connectionName, "secret", connectionDef.secret)
			return ""
		}
		password = string(deliveredPassword)
	}

	return buildConnectionURL(connectionDef, password)
}

// connectionDefinition holds the parsed fields from a connection fact's JSON value.
type connectionDefinition struct {
	driver   string // driver/protocol prefix (e.g. "postgresql+psycopg2")
	user     string // username for authentication
	secret   string // secret name for the password
	host     string // hostname to connect to
	port     int    // port number (0 = omit from URL)
	database string // database name
}

// parseConnectionJSON extracts connection fields from the JSON value stored in
// the fact store. Uses simple string parsing to avoid a JSON library dependency.
func parseConnectionJSON(jsonValue string) connectionDefinition {
	var connectionDef connectionDefinition
	connectionDef.driver = extractJSONStringField(jsonValue, "driver")
	connectionDef.user = extractJSONStringField(jsonValue, "user")
	connectionDef.secret = extractJSONStringField(jsonValue, "secret")
	connectionDef.host = extractJSONStringField(jsonValue, "host")
	connectionDef.database = extractJSONStringField(jsonValue, "database")
	connectionDef.port = extractJSONIntField(jsonValue, "port")
	return connectionDef
}

// extractJSONStringField extracts a quoted string value for a given key from a
// flat JSON object. Returns empty string if not found.
func extractJSONStringField(jsonValue string, fieldName string) string {
	searchKey := fmt.Sprintf(`"%s":"`, fieldName)
	keyIndex := strings.Index(jsonValue, searchKey)
	if keyIndex < 0 {
		return ""
	}
	valueStart := keyIndex + len(searchKey)
	valueEnd := strings.Index(jsonValue[valueStart:], `"`)
	if valueEnd < 0 {
		return ""
	}
	return jsonValue[valueStart : valueStart+valueEnd]
}

// extractJSONIntField extracts an integer value for a given key from a flat
// JSON object. Returns 0 if not found or not parseable.
func extractJSONIntField(jsonValue string, fieldName string) int {
	searchKey := fmt.Sprintf(`"%s":`, fieldName)
	keyIndex := strings.Index(jsonValue, searchKey)
	if keyIndex < 0 {
		return 0
	}
	valueStart := keyIndex + len(searchKey)
	remaining := jsonValue[valueStart:]
	endIndex := strings.IndexAny(remaining, ",}")
	if endIndex < 0 {
		return 0
	}
	parsedValue, parseError := strconv.Atoi(strings.TrimSpace(remaining[:endIndex]))
	if parseError != nil {
		return 0
	}
	return parsedValue
}

// buildConnectionURL assembles a standard connection URL from the definition
// fields and decrypted password: driver://user:password@host:port/database.
// Credentials are percent-encoded via net/url so special characters (@:/?#)
// produce valid URLs.
func buildConnectionURL(connectionDef connectionDefinition, password string) string {
	connectionURL := &url.URL{
		Scheme: connectionDef.driver,
		Host:   connectionDef.host,
	}
	if connectionDef.port > 0 {
		connectionURL.Host = net.JoinHostPort(connectionDef.host, strconv.Itoa(connectionDef.port))
	}
	if connectionDef.user != "" {
		if password != "" {
			connectionURL.User = url.UserPassword(connectionDef.user, password)
		} else {
			connectionURL.User = url.User(connectionDef.user)
		}
	}
	if connectionDef.database != "" {
		connectionURL.Path = "/" + connectionDef.database
	}
	return connectionURL.String()
}

// lookupServiceVolumeMountsFromStore reads the desired volume mounts for a
// service. Returns a map from volume name to mount path, nil when the service
// declares none. A failed read is an error, never "no volumes" (M316 D3).
func (nodeAgent *Agent) lookupServiceVolumeMountsFromStore(ctx context.Context, serviceName string) (map[string]string, error) {
	prefix := fmt.Sprintf("%s/service/%s/volume/", types.PrefixDesired, serviceName)
	facts, err := nodeAgent.store.Scan(ctx, prefix)
	if err != nil {
		return nil, err
	}
	if len(facts) == 0 {
		return nil, nil
	}

	volumeMounts := make(map[string]string)
	for _, fact := range facts {
		volumeName := strings.TrimPrefix(fact.Key, prefix)
		mountPath := string(fact.Value)
		volumeMounts[volumeName] = mountPath
	}
	return volumeMounts, nil
}

// storageProviderForVolume returns the appropriate storage provider for a
// volume based on its declared type. Volumes with type=local use the local
// provider; all others use the primary provider.
func (nodeAgent *Agent) storageProviderForVolume(ctx context.Context, volumeName string) storage.StorageProvider {
	if volumeProvider, readError := nodeAgent.lookupStorageProvider(ctx, volumeName); readError == nil {
		return volumeProvider
	}
	return nodeAgent.storageProvider
}

// readVolumeType returns the volume's recorded type, "" when none is recorded or desired.
func (nodeAgent *Agent) readVolumeType(ctx context.Context, volumeName string) (string, error) {
	typeFact, readError := nodeAgent.store.Get(ctx, types.KeyObservedVolumeType(volumeName))
	if errors.Is(readError, store.ErrKeyNotFound) {
		// Not recorded yet (volume created before its type fact was applied):
		// the desired type decides, never the default backend.
		typeFact, readError = nodeAgent.store.Get(ctx, types.KeyDesiredVolumeType(volumeName))
	}
	if errors.Is(readError, store.ErrKeyNotFound) {
		return "", nil
	}
	if readError != nil {
		return "", readError
	}
	return string(typeFact.Value), nil
}

// attachSharedVolumeForInstance attaches a ReadWriteMany volume on this node
// and records this instance's own attachment fact. It never writes the
// volume state; StorageController derives it from the attachments.
func (nodeAgent *Agent) attachSharedVolumeForInstance(ctx context.Context, volumeProvider storage.StorageProvider, volumeName string, instanceID string) error {
	if createError := volumeProvider.CreateVolume(ctx, volumeName, 0); createError != nil {
		return fmt.Errorf("creating shared volume %s: %w", volumeName, createError)
	}
	mountPath, attachError := volumeProvider.AttachVolume(ctx, volumeName, nodeAgent.nodeID)
	if attachError != nil {
		return fmt.Errorf("attaching shared volume %s: %w", volumeName, attachError)
	}
	if _, putError := nodeAgent.store.Put(ctx, types.KeyObservedVolumeAccess(volumeName), []byte(types.VolumeAccessShared)); putError != nil {
		return fmt.Errorf("recording shared access for volume %s: %w", volumeName, putError)
	}
	if _, putError := nodeAgent.store.Put(ctx, types.KeyObservedVolumeAttachment(volumeName, nodeAgent.nodeID, instanceID), []byte(mountPath)); putError != nil {
		return fmt.Errorf("recording attachment for volume %s: %w", volumeName, putError)
	}
	return nil
}

// resolveVolumeMountsForSpec fills the spec's VolumeMounts (host path to
// container path) from the store. The first volume without a readable host
// path is an error, so no container starts with only some volumes (M316 D3).
func (nodeAgent *Agent) resolveVolumeMountsForSpec(ctx context.Context, instanceInfo placedInstanceInfo, declaredVolumes map[string]string, runtimeSpec *runtime.Spec) error {
	if len(declaredVolumes) == 0 {
		return nil
	}

	resolvedMounts := make(map[string]string, len(declaredVolumes))
	for _, volumeName := range sortedVolumeNames(declaredVolumes) {
		hostMountPath, lookupError := nodeAgent.lookupVolumeHostMountPath(ctx, volumeName, instanceInfo.id)
		if lookupError != nil {
			return lookupError
		}
		resolvedMounts[hostMountPath] = declaredVolumes[volumeName]
	}
	runtimeSpec.VolumeMounts = resolvedMounts
	return nil
}

// lookupVolumeHostMountPath returns the host path for a volume: this
// instance's shared attachment fact if present, otherwise the exclusive
// volume's mount_path fact. A missing path and any read error are errors that
// name the volume (M316 D3).
func (nodeAgent *Agent) lookupVolumeHostMountPath(ctx context.Context, volumeName string, instanceID string) (string, error) {
	attachmentFact, attachmentError := nodeAgent.store.Get(ctx, types.KeyObservedVolumeAttachment(volumeName, nodeAgent.nodeID, instanceID))
	if attachmentError == nil && len(attachmentFact.Value) > 0 {
		return string(attachmentFact.Value), nil
	}
	if attachmentError != nil && !errors.Is(attachmentError, store.ErrKeyNotFound) {
		return "", fmt.Errorf("cannot read the host path of volume %s: %w", volumeName, attachmentError)
	}
	mountPathFact, mountPathError := nodeAgent.store.Get(ctx, types.KeyObservedVolumeMountPath(volumeName))
	if mountPathError != nil && !errors.Is(mountPathError, store.ErrKeyNotFound) {
		return "", fmt.Errorf("cannot read the host path of volume %s: %w", volumeName, mountPathError)
	}
	if mountPathError != nil || len(mountPathFact.Value) == 0 {
		return "", fmt.Errorf("no host path recorded for volume %s on this node", volumeName)
	}
	return string(mountPathFact.Value), nil
}

// isInstanceMarkedForSkip reports whether controllers marked the placed instance as not to run:
// controller_stopped, or node_failure on a stateless one. A failed read of a marker is no marker, as before.
func (nodeAgent *Agent) isInstanceMarkedForSkip(ctx context.Context, instanceID string) bool {
	_, markError := nodeAgent.store.Get(ctx, types.KeyDerivedInstanceNodeFailure(instanceID))
	if controllerStopped, _ := nodeAgent.isControllerStopped(ctx, instanceID); controllerStopped {
		return true
	}
	return markError == nil && nodeAgent.isKnownStateless(ctx, instanceID)
}

// isKnownStateless reports whether the store says the instance is not stateful. A stateful instance keeps
// running where it is placed, marked or not; an unreadable fact stops no container (M356).
func (nodeAgent *Agent) isKnownStateless(ctx context.Context, instanceID string) bool {
	ordinal, ordinalError := nodeAgent.readOptionalFact(ctx, types.KeyObservedInstanceOrdinal(instanceID))
	serviceName, serviceError := nodeAgent.readPlacedServiceName(ctx, instanceID)
	stateful, statefulError := nodeAgent.readOptionalFact(ctx, types.KeyEffectiveServiceStateful(serviceName))
	if errors.Join(ordinalError, serviceError, statefulError) != nil {
		return false
	}
	return !types.IsStatefulInstance(stateful == "true", ordinal)
}

// readOptionalFact returns the fact's value, "" without one, and an error when it cannot be read.
func (nodeAgent *Agent) readOptionalFact(ctx context.Context, key string) (string, error) {
	fact, readError := nodeAgent.store.Get(ctx, key)
	if errors.Is(readError, store.ErrKeyNotFound) {
		return "", nil
	}
	if readError != nil {
		return "", readError
	}
	return string(fact.Value), nil
}

// readPlacedServiceName returns a placed instance's service: the observed fact, else derived from the ID
// (<service>-<suffix>), which a new instance has nothing but. The error says that the fact was unreadable.
func (nodeAgent *Agent) readPlacedServiceName(ctx context.Context, instanceID string) (string, error) {
	serviceName, readError := nodeAgent.readOptionalFact(ctx, types.KeyObservedInstanceService(instanceID))
	if serviceName == "" {
		if lastDash := strings.LastIndex(instanceID, "-"); lastDash > 0 {
			serviceName = instanceID[:lastDash]
		}
	}
	return serviceName, readError
}

// observeInstanceState queries the runtime for the current state of an instance
// it has just started or listed as running: running, or starting otherwise. An
// exited container is never failed here; the next cycle sees it exited and
// records the exit in place (Flow 33, M238). False when there is no answer (M358).
func (nodeAgent *Agent) observeInstanceState(ctx context.Context, instanceID string) (types.InstanceState, bool) {
	observedStatus, statusError := nodeAgent.runtime.Status(ctx, instanceID)
	if statusError == nil && observedStatus.Running {
		return types.InstanceRunning, true
	}
	if statusError == nil && observedStatus.StateUnknown {
		return types.InstanceStarting, false
	}
	return types.InstanceStarting, statusError == nil || errors.Is(statusError, runtime.ErrNotFound)
}

// publishInstanceStateUnlessStopped writes state, node and instanceFacts in one transaction comparing the state
// revision read (never over stopped, M241 2i.1) and placementGuard (M267 R2-1), only what differs (M266 D1).
// With replacedStates, only such a state is replaced (M379). False when something was to be written and was not.
func (nodeAgent *Agent) publishInstanceStateUnlessStopped(ctx context.Context, instanceInfo placedInstanceInfo, state types.InstanceState,
	instanceFacts []store.Op, replacedStates ...types.InstanceState) bool {
	instanceID := instanceInfo.id
	stateKey := types.KeyObservedInstanceState(instanceID)
	var expectedRevision int64 // 0: the key must not exist yet
	var publishChanges []store.Op
	currentStateFact, getError := nodeAgent.store.Get(ctx, stateKey)
	if len(replacedStates) > 0 && (errors.Is(getError, store.ErrKeyNotFound) ||
		getError == nil && !slices.Contains(replacedStates, types.InstanceState(currentStateFact.Value))) {
		return true // nothing to replace
	}
	switch {
	case getError == nil && types.InstanceState(currentStateFact.Value) == types.InstanceStopped:
		logging.Default().Info("instance stopped meanwhile, not publishing its state",
			"agent", nodeAgent.nodeID, "instance", instanceID, "state", string(state))
		return false
	case getError == nil:
		expectedRevision = currentStateFact.Revision
	case !errors.Is(getError, store.ErrKeyNotFound):
		logging.Default().Error("failed to read instance state, publishing next cycle", "instance", instanceID, "error", getError.Error())
		return false
	}
	if getError != nil || types.InstanceState(currentStateFact.Value) != state {
		publishChanges = append(publishChanges, store.Op{Type: store.OpPut, Key: stateKey, Value: []byte(string(state))})
	}
	publishChanges = append(publishChanges, dropNoOpChanges(ctx, nodeAgent.store,
		[]store.Op{{Type: store.OpPut, Key: types.KeyObservedInstanceNode(instanceID), Value: []byte(nodeAgent.nodeID)}})...)
	publishChanges = append(publishChanges, instanceFacts...)
	if len(publishChanges) == 0 {
		return true // the store already holds everything this publish would write
	}
	compares := append([]store.Compare{{Key: stateKey, Revision: expectedRevision}}, placementGuard(nodeAgent.nodeID, instanceInfo)...)
	swapped, transactionError := nodeAgent.store.Transaction(ctx, compares, publishChanges, nil)
	if transactionError != nil {
		logging.Default().Error("failed to publish instance state, publishing next cycle", "instance", instanceID, "error", transactionError.Error())
		return false
	}
	if !swapped {
		logging.Default().Info("instance state or placement changed meanwhile, publishing next cycle", "agent", nodeAgent.nodeID, "instance", instanceID)
		return false
	}
	return true
}

// unresolvedIPHandling is what a state publish that resolved no IP does with
// observed/instance/{id}/ip and network/allocation/{id} (M278, option A).
type unresolvedIPHandling int

const (
	// keepUnresolvedIP leaves both keys: the IP may only be unknown (an adopted
	// container after an agent restart), so it is never deleted.
	keepUnresolvedIP unresolvedIPHandling = iota
	// clearUnresolvedIP deletes them: this agent has just started the container,
	// so no resolved IP means it has none (a move's source IP must not stay).
	clearUnresolvedIP
)

// publishInstanceStateToStore publishes with keepUnresolvedIP: every publish
// except the one right after this agent started the container (M278).
func (nodeAgent *Agent) publishInstanceStateToStore(ctx context.Context, instanceInfo placedInstanceInfo, state types.InstanceState, runtimeIP string,
	hostPortChanges []store.Op, sameCycleFacts ...store.Op) bool {
	return nodeAgent.publishInstanceStateWithIPHandling(ctx, instanceInfo, state, runtimeIP, keepUnresolvedIP, hostPortChanges, sameCycleFacts...)
}

// publishInstanceStateWithIPHandling writes marker, service, state, node, IP
// (no IP: per ipHandling), network allocation, hostPortChanges and sameCycleFacts
// in one transaction guarded by the stop and the scanned placement (M267 R2-1,
// 3c.6, 3e, 3g); created-at is create-only. Returns true when committed.
func (nodeAgent *Agent) publishInstanceStateWithIPHandling(ctx context.Context, instanceInfo placedInstanceInfo, state types.InstanceState, runtimeIP string,
	ipHandling unresolvedIPHandling, hostPortChanges []store.Op, sameCycleFacts ...store.Op) bool {
	publishedContainerIP, ipFromNetworkProvider := nodeAgent.resolvePublishedContainerIP(ctx, instanceInfo.id, runtimeIP)
	identityFacts := dropNoOpChanges(ctx, nodeAgent.store, instanceIdentityChanges(instanceInfo, publishedContainerIP, ipFromNetworkProvider, ipHandling))
	publishChanges, hostPortsWritten := nodeAgent.preparePublishChangesWithHostPorts(ctx, instanceInfo, hostPortChanges, identityFacts,
		dropNoOpChanges(ctx, nodeAgent.store, sameCycleFacts))
	if !hostPortsWritten {
		return false
	}
	if !nodeAgent.publishInstanceStateUnlessStopped(ctx, instanceInfo, state, publishChanges) {
		return false
	}
	nodeAgent.createInstanceCreatedAtOnce(ctx, instanceInfo)
	nodeAgent.registerEndpointIdentityIfSupported(ctx, publishedContainerIP, instanceInfo.service)
	return true
}

// instanceIdentityChanges returns what every state publish (the intermediate
// starting one too) carries: marker and service puts, the IP put and
// network/allocation/{id} put with a provider IP; without one, each is deleted
// only under clearUnresolvedIP (3c.6, 3i, M278).
func instanceIdentityChanges(instanceInfo placedInstanceInfo, publishedContainerIP string, ipFromNetworkProvider bool,
	ipHandling unresolvedIPHandling) []store.Op {
	identityChanges := []store.Op{
		{Type: store.OpPut, Key: types.KeyObservedInstance(instanceInfo.id), Value: []byte("")},
		{Type: store.OpPut, Key: types.KeyObservedInstanceService(instanceInfo.id), Value: []byte(instanceInfo.service)},
	}
	ipKey, allocationKey := types.KeyObservedInstanceIP(instanceInfo.id), types.KeyNetworkAllocation(instanceInfo.id)
	switch {
	case publishedContainerIP != "":
		identityChanges = append(identityChanges, store.Op{Type: store.OpPut, Key: ipKey, Value: []byte(publishedContainerIP)})
	case ipHandling == clearUnresolvedIP:
		identityChanges = append(identityChanges, store.Op{Type: store.OpDelete, Key: ipKey})
	}
	switch {
	case ipFromNetworkProvider:
		identityChanges = append(identityChanges, store.Op{Type: store.OpPut, Key: allocationKey, Value: []byte(publishedContainerIP)})
	case ipHandling == clearUnresolvedIP:
		identityChanges = append(identityChanges, store.Op{Type: store.OpDelete, Key: allocationKey})
	}
	return identityChanges
}

// publishRunningInstance publishes a running container's state with its host
// ports (endpoints and remote DNAT need them, same transaction, 3g R6-1), the
// exit reason deleted (Flow 33) and any start facts a store error kept out (3f B2).
func (nodeAgent *Agent) publishRunningInstance(ctx context.Context, instanceInfo placedInstanceInfo, runtimeIP string) {
	observedState, answered := nodeAgent.observeInstanceState(ctx, instanceInfo.id)
	if !answered {
		return // a serving container keeps its recorded state; the next cycle asks again
	}
	uncommittedStartFacts, startNotPublished := nodeAgent.uncommittedStartFacts[instanceInfo.id]
	runningFacts := append(slices.Clone(uncommittedStartFacts),
		store.Op{Type: store.OpDelete, Key: types.KeyObservedInstanceExitReason(instanceInfo.id)})
	// The entry exists only if this process started the container and that start
	// publish did not commit: the retry is still the start's publish, so an
	// unresolved IP means none and a move's source IP is cleared (M278 R2.2).
	ipHandling := keepUnresolvedIP
	number, remembered := nodeAgent.startedIncarnations[instanceInfo.id]
	switch {
	case startNotPublished:
		ipHandling = clearUnresolvedIP
	case remembered && number == instanceInfo.incarnation.number:
		// The published copy follows also after a restore or a failed write (M339).
		runningFacts = append(runningFacts, incarnationChange(instanceInfo.id, number))
	}
	if nodeAgent.publishInstanceStateWithIPHandling(ctx, instanceInfo, observedState, runtimeIP, ipHandling,
		nodeAgent.hostPortChangesIfSupported(instanceInfo.id), runningFacts...) {
		delete(nodeAgent.uncommittedStartFacts, instanceInfo.id)
	}
}

// cleanupStaleUncommittedStartFacts drops the carried start facts of instances
// no longer placed on this node, also when their container was gone before a
// teardown could drop them (M267 3g R6-4).
func (nodeAgent *Agent) cleanupStaleUncommittedStartFacts(desiredByID map[string]bool) {
	maps.DeleteFunc(nodeAgent.uncommittedStartFacts, func(instanceID string, _ []store.Op) bool { return !desiredByID[instanceID] })
}

// createInstanceCreatedAtOnce writes observed/instance/{id}/created-at only if
// it does not exist yet, guarded by placementGuard like every instance write.
func (nodeAgent *Agent) createInstanceCreatedAtOnce(ctx context.Context, instanceInfo placedInstanceInfo) {
	createdAtKey := types.KeyObservedInstanceCreatedAt(instanceInfo.id)
	createdTimestamp := time.Now().UTC().Format(time.RFC3339)
	if _, txnError := nodeAgent.store.Transaction(ctx,
		append([]store.Compare{{Key: createdAtKey, Revision: 0}}, placementGuard(nodeAgent.nodeID, instanceInfo)...),
		[]store.Op{{Type: store.OpPut, Key: createdAtKey, Value: []byte(createdTimestamp)}},
		nil); txnError != nil {
		logging.Default().Error("failed to set created_at", "instance", instanceInfo.id, "error", txnError.Error())
	}
}

// resolvePublishedContainerIP returns the IP to publish before anything is
// written: the network provider's allocation for this node (ipFromNetworkProvider,
// also written as network/allocation/{id}), else a valid runtime IP, else "".
func (nodeAgent *Agent) resolvePublishedContainerIP(ctx context.Context, instanceID string, runtimeIP string) (containerIP string, ipFromNetworkProvider bool) {
	if nodeAgent.networkProvider != nil {
		allocatedIP, allocateError := nodeAgent.networkProvider.AllocateIP(ctx, nodeAgent.nodeID, instanceID)
		if allocateError != nil {
			logging.Default().Error("failed to allocate IP", "agent", nodeAgent.nodeID, "instance", instanceID, "error", allocateError.Error())
			return "", false
		}
		return allocatedIP, true
	}
	if runtimeIP != "" && net.ParseIP(runtimeIP) == nil {
		logging.Default().Warn("invalid container IP from runtime", "instance", instanceID, "ip", runtimeIP)
		return "", false
	}
	return runtimeIP, false
}

// reconcileResourceChanges compares the effective resource allocation for an
// instance's service against the resources that were last applied to the
// instance. If they differ (e.g. vertical autoscaler changed effective CPU or
// memory), the agent attempts a live resize via the runtime. If the runtime
// does not support live resize, the instance is stopped so the next
// reconciliation cycle restarts it with the updated resources.
func (nodeAgent *Agent) reconcileResourceChanges(ctx context.Context, instanceInfo placedInstanceInfo) (stopRequested bool) {
	effectiveCPU, effectiveMemory := nodeAgent.nodeReporter.lookupServiceResourcesFromStore(ctx, instanceInfo.service)
	if effectiveCPU == 0 && effectiveMemory == 0 {
		return false
	}

	applied, tracked := nodeAgent.appliedInstanceResources[instanceInfo.id]
	if !tracked {
		nodeAgent.appliedInstanceResources[instanceInfo.id] = appliedResourceAllocation{
			cpuMillicores: effectiveCPU,
			memoryBytes:   effectiveMemory,
		}
		return false
	}

	if applied.cpuMillicores == effectiveCPU && applied.memoryBytes == effectiveMemory {
		return false
	}

	logging.Default().Info("resource change detected",
		"agent", nodeAgent.nodeID,
		"instance", instanceInfo.id,
		"service", instanceInfo.service,
		"old_cpu_m", strconv.FormatInt(applied.cpuMillicores, 10),
		"new_cpu_m", strconv.FormatInt(effectiveCPU, 10),
		"old_memory_b", strconv.FormatInt(applied.memoryBytes, 10),
		"new_memory_b", strconv.FormatInt(effectiveMemory, 10),
	)

	resizeError := nodeAgent.runtime.Resize(ctx, instanceInfo.id, effectiveCPU, effectiveMemory)
	if resizeError == nil {
		nodeAgent.appliedInstanceResources[instanceInfo.id] = appliedResourceAllocation{
			cpuMillicores: effectiveCPU,
			memoryBytes:   effectiveMemory,
		}
		return false
	}

	if errors.Is(resizeError, runtime.ErrResizeUnsupported) {
		logging.Default().Info("live resize unsupported, stopping instance for restart",
			"agent", nodeAgent.nodeID,
			"instance", instanceInfo.id,
		)
		hookCommand := nodeAgent.preStopHookCommand(ctx, instanceInfo.id, instanceInfo.service)
		nodeAgent.removeForRestart(ctx, instanceInfo, hookCommand, func() {
			delete(nodeAgent.appliedInstanceResources, instanceInfo.id)
		})
		return true
	}

	logging.Default().Error("resize failed",
		"agent", nodeAgent.nodeID,
		"instance", instanceInfo.id,
		"error", resizeError.Error(),
	)
	return false
}
