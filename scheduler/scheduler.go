// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// Package scheduler implements the CCattler placement scheduler. It assigns
// pending service instances to alive nodes using a least-loaded, resource-aware
// scoring strategy. The scheduler is a pure function of facts: given the current
// set of nodes, instances, placements, and service resource requirements, it
// produces placement changes without side effects.
package scheduler

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

const (
	// initialPlacementGracePeriod lets agents register before first placement.
	initialPlacementGracePeriod = 10 * time.Second

	// maxRebalanceMovesPerCycle caps migrations per cycle to prevent oscillation.
	maxRebalanceMovesPerCycle = 2

	// rebalanceLoadImbalanceThreshold is the min max-min difference to trigger rebalancing.
	rebalanceLoadImbalanceThreshold = 2

	// rebalanceMoveCooldown is how long a moved instance is not moved again,
	// so it cannot flap between nodes (M267 D4).
	rebalanceMoveCooldown = 10 * time.Minute

	// nodeAllocationPressurePercent triggers a warning when allocation exceeds this ratio.
	nodeAllocationPressurePercent = 80

	// maxSchedulerBookkeepingChangesPerCycle caps the scheduler's own facts of
	// one cycle together: unplaced-demand puts and deletes (whole instances, 2
	// changes each), then deletes of gone instances' move times (M267 R2-2).
	// Of the runner's 60 (controllers.MaxTransactionChanges), preemptions and
	// moves take at most 3 + 8 = 11 changes, so 9 stay for placements (M262 D4).
	maxSchedulerBookkeepingChangesPerCycle = 40

	// unplacedFactsPerInstance is the reason and requirements fact of one
	// unplaced instance: the cost of deleting its facts.
	unplacedFactsPerInstance = 2
)

// Scheduler is the placement controller that assigns pending instances to
// alive nodes. It also rebalances load and detects resource pressure.
type Scheduler struct {
	// schedulerMutex protects mutable state accessed during Reconcile.
	schedulerMutex sync.Mutex
	// nextReconcileDeadline is the end of the active initial placement hold,
	// computed by the last Reconcile from facts; zero when no hold is active.
	nextReconcileDeadline time.Time
	// heldInPreviousCycle is whether the last Reconcile held the first
	// placement. It only decides when the expiry is logged; no decision reads it.
	heldInPreviousCycle bool
	// placementGracePeriod is the wait time before initial placement.
	placementGracePeriod time.Duration
	// currentTime returns the time the grace hold and the rebalance cooldown
	// are measured against; nil means time.Now (tests inject a fixed clock).
	currentTime func() time.Time
}

// NewScheduler creates a Scheduler with the default grace period.
func NewScheduler() *Scheduler {
	return &Scheduler{placementGracePeriod: initialPlacementGracePeriod}
}

// SetPlacementGracePeriod overrides the initial placement grace period.
func (placementScheduler *Scheduler) SetPlacementGracePeriod(duration time.Duration) {
	placementScheduler.placementGracePeriod = duration
}

// Name returns the controller identifier used for logging and registration.
func (placementScheduler *Scheduler) Name() string { return "scheduler" }

// Watch returns the fact-store key prefixes that the scheduler observes.
// Any change under these prefixes triggers a new reconciliation cycle.
func (placementScheduler *Scheduler) Watch() []string {
	return []string{
		types.ScanPlacements,
		types.ScanObservedNodes,
		types.ScanObservedInstances,
		types.ScanDesiredServices,
		types.ScanDesiredGroups,
		types.ScanDerivedSchedulerUnplaced,
		types.ScanObservedVolumes,
		types.ScanDerivedInstances,                        // controller_stopped: a surplus or replaced instance is stopped (M241 2i.2)
		types.ScanEffectiveServices,                       // effective resources from the vertical autoscaler win over desired (M243 D4)
		types.ScanDerivedSchedulerInvalidResourceRequests, // own invalid-request facts, deleted once fixed (M243 D5)
		types.ScanDerivedNodes,                            // eviction's pressure marker: no rebalance move onto such a node (M267 D1)
		types.ScanDerivedSchedulerRebalanced,              // own move times: the anti-flap cooldown, deleted with the instance (M267 D4)
		types.ScanDerivedSchedulerInitialPlacementGrace,   // own persisted start of the initial placement hold (M330 D3)
	}
}

// currentSchedulerTime returns the time the grace hold and the rebalance
// cooldown are measured against: the injected clock, else time.Now.
func (placementScheduler *Scheduler) currentSchedulerTime() time.Time {
	if placementScheduler.currentTime != nil {
		return placementScheduler.currentTime()
	}
	return time.Now()
}

// NextReconcileDeadline returns the time the scheduler asks the runner to
// reconcile it next, independent of store changes: the end of the initial
// placement grace period while a hold is active. The zero time means none.
func (placementScheduler *Scheduler) NextReconcileDeadline() time.Time {
	placementScheduler.schedulerMutex.Lock()
	defer placementScheduler.schedulerMutex.Unlock()
	return placementScheduler.nextReconcileDeadline
}

// Reconcile examines the current facts to find pending instances that lack a
// placement, then assigns each one to the alive node with the lowest load and
// sufficient available resources. Placement constraints (architecture, zone
// spread) are applied as filters before selecting the least-loaded node.
// Service group members are co-scheduled onto the same node. Instances that
// cannot be placed emit unplaced-demand facts for the cluster autoscaler.
//
// After initial placement, the scheduler checks for load imbalance across
// alive nodes and migrates instances from overloaded nodes to underloaded
// ones (up to maxRebalanceMovesPerCycle per cycle). It also detects and logs
// resource allocation pressure on individual nodes.
func (placementScheduler *Scheduler) Reconcile(_ context.Context, facts []store.Fact) ([]controllers.Change, error) {
	placementScheduler.schedulerMutex.Lock()
	defer placementScheduler.schedulerMutex.Unlock()

	nodes := extractNodeInfoFromFacts(facts)
	instances := extractInstanceInfoFromFacts(facts)
	placements := extractPlacementsFromFacts(facts)
	serviceResources, invalidResourceRequests := extractServiceResourcesFromFacts(facts)
	placementConstraints := extractPlacementConstraints(facts)
	applyVolumeHomeNodeConstraints(placementConstraints, facts)
	serviceToGroup := extractServiceGroupMemberships(facts)
	servicePriorities := extractServicePriorities(facts)
	statefulServices := extractStatefulServices(facts)
	markInstancesStillStarting(instances, extractServicesWithStartupProbe(facts))

	unplaced := findUnplacedPendingInstances(instances, placements)
	placeableUnplaced := excludeInvalidRequestInstances(unplaced, instances, invalidResourceRequests)
	currentTime := placementScheduler.currentSchedulerTime()
	hold := placementScheduler.decideInitialPlacementHold(facts, placements, placeableUnplaced, nodes, currentTime)
	placementScheduler.nextReconcileDeadline = hold.deadline
	// The grace change comes first in the bookkeeping budget (M330 D3).
	bookkeepingBudget := maxSchedulerBookkeepingChangesPerCycle - len(hold.changes)
	changes := hold.changes
	changes = append(changes, buildInvalidResourceRequestChanges(facts, invalidResourceRequests)...)

	if hold.holding {
		// Grace period active — skip placement but still emit unplaced demand facts
	} else if len(placeableUnplaced) > 0 {
		changes = append(changes, attemptPlacements(
			placeableUnplaced, nodes, instances, placements, serviceResources,
			placementConstraints, serviceToGroup,
		)...)
	}

	placedInThisCycle := collectPlacedInstanceIDs(changes)

	preemptionChanges, preemptions := attemptPreemptions(
		placeableUnplaced, placedInThisCycle, nodes, changes,
		preemptionInputs{
			instances: instances, placements: placements, serviceResources: serviceResources,
			placementConstraints: placementConstraints, servicePriorities: servicePriorities,
			statefulServices: statefulServices, invalidResourceRequests: invalidResourceRequests,
		},
	)
	changes = append(changes, preemptionChanges...)

	waitingInstanceIDs := selectInstancesWaitingForPlacement(unplaced, placedInThisCycle)
	unplacedChanges := emitUnplacedDemandFacts(
		waitingInstanceIDs, nodes, instances,
		serviceResources, placementConstraints, invalidResourceRequests,
		extractStoredUnplacedValues(facts), hold.holding, bookkeepingBudget,
	)
	changes = append(changes, unplacedChanges...)
	unplacedCleanupChanges := cleanupStaleUnplacedFacts(
		facts, waitingInstanceIDs, bookkeepingBudget-len(unplacedChanges))
	changes = append(changes, unplacedCleanupChanges...)

	rebalanceMoveTimes := extractRebalanceMoveTimes(facts)
	rebalanceChanges := rebalancePlacedInstances(nodes, rebalanceInputs{
		placements: placements, instances: instances, serviceResources: serviceResources,
		placementConstraints: placementConstraints, serviceToGroup: serviceToGroup,
		placedInThisCycle: placedInThisCycle, thisCycleChanges: changes, preemptions: preemptions,
		pinnedServices:     extractRebalancePinnedServices(facts, statefulServices, invalidResourceRequests),
		nodesUnderPressure: extractNodesUnderPressure(facts, nodes),
		recentlyMoved:      findInstancesInRebalanceCooldown(rebalanceMoveTimes, currentTime),
		moveTimestamp:      currentTime.UTC().Format(time.RFC3339),
	})
	changes = append(changes, rebalanceChanges...)
	changes = append(changes, cleanupGoneInstanceRebalanceFacts(rebalanceMoveTimes, instances,
		bookkeepingBudget-len(unplacedChanges)-len(unplacedCleanupChanges))...)

	detectAndLogNodePressure(nodes, placements, instances, serviceResources)

	return changes, nil
}

// initialPlacementHold is the scheduler's decision about holding the first
// placement of a cluster for one cycle.
type initialPlacementHold struct {
	// holding is whether placement waits for the grace period to pass.
	holding bool
	// deadline is the end of the hold; zero when not holding.
	deadline time.Time
	// changes is the put or delete of the persisted grace start, if any.
	changes []controllers.Change
}

// decideInitialPlacementHold decides whether the first placement waits for
// agents to register, from the persisted grace start (M330 D3): no hold once
// placements exist, no placeable instance waits or the grace period is zero;
// else a hold until start + grace period, the start written as now when it is
// missing, unreadable or in the future. See design/scheduler-rebalancing.md.
func (placementScheduler *Scheduler) decideInitialPlacementHold(
	facts []store.Fact,
	existingPlacements map[string]string,
	placeableUnplaced []string,
	nodes map[string]*schedulerNodeInfo,
	currentTime time.Time,
) initialPlacementHold {
	startedAtKey := types.KeyDerivedSchedulerInitialPlacementGraceStartedAt()
	storedStart, startStored := findStoredFactValue(facts, startedAtKey)
	if len(existingPlacements) > 0 || len(placeableUnplaced) == 0 || placementScheduler.placementGracePeriod <= 0 {
		placementScheduler.heldInPreviousCycle = false
		if !startStored {
			return initialPlacementHold{}
		}
		return initialPlacementHold{changes: []controllers.Change{{Type: store.OpDelete, Key: startedAtKey}}}
	}

	startedAtMillis, parseError := strconv.ParseInt(storedStart, 10, 64)
	if !startStored || parseError != nil || startedAtMillis > currentTime.UnixMilli() {
		placementScheduler.heldInPreviousCycle = true
		logging.Default().Warn("scheduler: initial placement grace period started",
			"duration", placementScheduler.placementGracePeriod.String(),
			"pending_instances", strconv.Itoa(len(placeableUnplaced)),
			"alive_nodes", strconv.Itoa(countAliveNodes(nodes)),
			"stored_start", storedStart)
		return initialPlacementHold{
			holding:  true,
			deadline: currentTime.Add(placementScheduler.placementGracePeriod),
			changes: []controllers.Change{{
				Type: store.OpPut, Key: startedAtKey, Value: []byte(strconv.FormatInt(currentTime.UnixMilli(), 10)),
			}},
		}
	}

	deadline := time.UnixMilli(startedAtMillis).Add(placementScheduler.placementGracePeriod)
	if currentTime.Before(deadline) {
		placementScheduler.heldInPreviousCycle = true
		return initialPlacementHold{holding: true, deadline: deadline}
	}
	if placementScheduler.heldInPreviousCycle {
		logging.Default().Info("scheduler: grace period expired, proceeding with placement",
			"pending_instances", strconv.Itoa(len(placeableUnplaced)),
			"alive_nodes", strconv.Itoa(countAliveNodes(nodes)))
		placementScheduler.heldInPreviousCycle = false
	}
	return initialPlacementHold{}
}

// findStoredFactValue returns the value of the fact stored under key and
// whether it exists.
func findStoredFactValue(facts []store.Fact, key string) (string, bool) {
	for _, fact := range store.FactsWithPrefix(facts, key) {
		if fact.Key == key {
			return string(fact.Value), true
		}
	}
	return "", false
}

// maxPreemptionsPerCycle limits how many instances the scheduler preempts in a
// single reconciliation cycle to avoid mass churn.
const maxPreemptionsPerCycle = 3

// splitDesiredServiceFieldKey splits a desired/service/ key into service name
// and field path through types.SplitServiceFactKey (Flow 32); hasField is
// false for declaration markers and keys that are not service keys.
func splitDesiredServiceFieldKey(factKey string) (serviceName string, fieldPath string, hasField bool) {
	serviceName, fieldPath, isServiceKey := types.SplitServiceFactKey(factKey, types.ScanDesiredServices)
	return serviceName, fieldPath, isServiceKey && fieldPath != ""
}

// extractServicePriorities reads desired/service/{name}/priority facts and
// returns a map of service name → priority integer (0–1000).
func extractServicePriorities(facts []store.Fact) map[string]int {
	priorities := make(map[string]int)
	for _, fact := range store.FactsWithPrefix(facts, types.ScanDesiredServices) {
		serviceName, fieldPath, _ := splitDesiredServiceFieldKey(fact.Key)
		if fieldPath != "priority" {
			continue
		}
		parsedValue, parseError := strconv.Atoi(string(fact.Value))
		if parseError != nil {
			continue
		}
		priorities[serviceName] = parsedValue
	}
	return priorities
}

// preemptionInputs holds the read-only values attemptPreemptions and
// findPreemptionVictim use: the cycle's facts and the request map placement
// uses (M243 D12). The mutable state is in preemptionReservations.
type preemptionInputs struct {
	instances               map[string]*schedulerInstanceInfo      // instances are all known instances by ID
	placements              map[string]string                      // placements map placed instance IDs to node IDs (from the store)
	serviceResources        map[string]serviceResourceRequirements // serviceResources are the requests (millicores, whole MiB)
	placementConstraints    map[string]*servicePlacementConstraint // placementConstraints are the services' placement rules
	servicePriorities       map[string]int                         // servicePriorities are the declared priorities (0-1000)
	statefulServices        map[string]bool                        // statefulServices are never victims (volume affinity)
	invalidResourceRequests map[string]string                      // invalidResourceRequests are never victims (size unknown, B4)
}

// preemptionReservations is the state one cycle's preemptions change, so a
// later requester in the cycle sees the earlier ones' reservations. Built by
// newPreemptionReservations; only reserve writes it (P-N3).
type preemptionReservations struct {
	aliveNodes         []candidateNode   // aliveNodes carry remaining capacity; a preemption adds the victim's and takes the requester's
	aliveNodeIndex     map[string]int    // aliveNodeIndex maps a node ID to its index in aliveNodes (read-only)
	cyclePlacements    map[string]string // cyclePlacements are stored plus this cycle's placements; a preemption adds requester → node
	preemptedInstances map[string]bool   // preemptedInstances are this cycle's victims, never chosen twice
}

// attemptPreemptions preempts, for each still-unplaced instance of a
// priority > 0 service (highest first), one strictly lower-priority victim
// whose stop makes room for it (D12). Only when such a requester exists does it
// merge this cycle's placement changes and compute node usage (P-N1); it then
// also returns its reservations for rebalancing (M267 B1), else nil.
func attemptPreemptions(
	unplaced []string,
	placedInThisCycle map[string]bool,
	nodes map[string]*schedulerNodeInfo,
	thisCycleChanges []controllers.Change,
	inputs preemptionInputs,
) ([]controllers.Change, *preemptionReservations) {
	var requesters []string
	for _, instanceID := range unplaced {
		if instanceInfo := inputs.instances[instanceID]; !placedInThisCycle[instanceID] && instanceInfo != nil &&
			inputs.servicePriorities[instanceInfo.service] > 0 {
			requesters = append(requesters, instanceID)
		}
	}
	if len(requesters) == 0 {
		return nil, nil
	}
	sort.Slice(requesters, func(i, j int) bool {
		priorityI := inputs.servicePriorities[inputs.instances[requesters[i]].service]
		priorityJ := inputs.servicePriorities[inputs.instances[requesters[j]].service]
		if priorityI != priorityJ {
			return priorityI > priorityJ
		}
		return requesters[i] < requesters[j]
	})
	reservations := newPreemptionReservations(nodes, mergeThisCyclePlacements(inputs.placements, thisCycleChanges), inputs)

	var changes []controllers.Change
	preemptionCount := 0
	for _, instanceID := range requesters {
		if preemptionCount >= maxPreemptionsPerCycle {
			break
		}
		requesterService := inputs.instances[instanceID].service
		victimID, victimNode := findPreemptionVictim(requesterService, inputs, reservations)
		if victimID == "" {
			continue
		}
		reservations.reserve(instanceID, victimID, victimNode, inputs)
		preemptionCount++
		logging.Default().Info("scheduler: preempting instance",
			"victim", victimID,
			"victim_service", inputs.instances[victimID].service,
			"victim_priority", strconv.Itoa(inputs.servicePriorities[inputs.instances[victimID].service]),
			"requester", instanceID,
			"requester_service", requesterService,
			"requester_priority", strconv.Itoa(inputs.servicePriorities[requesterService]),
			"node", victimNode,
		)
		changes = append(changes, controllers.Change{
			Type:  store.OpPut,
			Key:   types.KeyDerivedInstanceControllerStopped(victimID),
			Value: []byte("true"),
		})
	}
	return changes, reservations
}

// isPreempted reports whether instanceID is a victim of this cycle's
// preemptions; nil reservations (no requester this cycle) have none.
func (reservations *preemptionReservations) isPreempted(instanceID string) bool {
	return reservations != nil && reservations.preemptedInstances[instanceID]
}

// newPreemptionReservations builds the cycle's mutable preemption state: each
// alive node's remaining capacity after cyclePlacements (stored plus this
// cycle's placements), as placement computes it.
func newPreemptionReservations(nodes map[string]*schedulerNodeInfo, cyclePlacements map[string]string, inputs preemptionInputs) *preemptionReservations {
	_, usedCPU, usedMemory := computeNodeLoadAndResourceUsage(cyclePlacements, inputs.instances, inputs.serviceResources)
	reservations := &preemptionReservations{
		aliveNodes: buildAliveCandidateNodes(nodes, usedCPU, usedMemory), cyclePlacements: cyclePlacements,
		preemptedInstances: make(map[string]bool),
	}
	reservations.aliveNodeIndex = buildNodeIndexMap(reservations.aliveNodes)
	return reservations
}

// reserve records a chosen preemption, the only writer of reservations
// (P-N3): the node gains the victim's requests and loses the requester's (it
// takes the room next cycle), the victim is never chosen again, and the
// requester counts as placed there for a later per-node requester.
func (reservations *preemptionReservations) reserve(requesterInstanceID string, victimID string, nodeID string, inputs preemptionInputs) {
	freed := inputs.serviceResources[inputs.instances[victimID].service]
	requested := inputs.serviceResources[inputs.instances[requesterInstanceID].service]
	node := &reservations.aliveNodes[reservations.aliveNodeIndex[nodeID]]
	node.availCPU += freed.cpu - requested.cpu
	node.availMemory += freed.memory - requested.memory
	reservations.preemptedInstances[victimID] = true
	reservations.cyclePlacements[requesterInstanceID] = nodeID
}

// findPreemptionVictim returns the lowest-priority (then node ID, then
// instance ID) running instance on a node placement would use for the
// requester, whose stop makes room: node remaining + victim requests cover the
// requester's (D12). Only finds; reserve records it. Returns "" if none.
func findPreemptionVictim(requesterService string, inputs preemptionInputs, reservations *preemptionReservations) (string, string) {
	type victimCandidate struct {
		instanceID string // instanceID is the running instance that would be stopped
		nodeID     string // nodeID is its node
		priority   int    // priority is its service's priority, the first sort key
	}
	requesterPriority := inputs.servicePriorities[requesterService]
	allowedNodes := make(map[string]*candidateNode)
	for _, allowedNode := range allowedPreemptionNodes(requesterService, inputs, reservations) {
		allowedNodes[allowedNode.id] = &reservations.aliveNodes[reservations.aliveNodeIndex[allowedNode.id]]
	}
	requested := inputs.serviceResources[requesterService]
	var candidates []victimCandidate
	for instanceID, nodeID := range inputs.placements {
		instanceInfo := inputs.instances[instanceID]
		victimNode := allowedNodes[nodeID]
		if reservations.preemptedInstances[instanceID] || instanceInfo == nil || instanceInfo.state != types.InstanceRunning || victimNode == nil {
			continue
		}
		victimService := instanceInfo.service
		victimPriority := inputs.servicePriorities[victimService]
		if victimService == requesterService || victimPriority >= requesterPriority || !isPreemptibleService(victimService, inputs) {
			continue
		}
		if !stopMakesRoom(victimNode, inputs.serviceResources[victimService], requested) {
			continue // stopping it would not let the requester fit (D12)
		}
		candidates = append(candidates, victimCandidate{instanceID: instanceID, nodeID: nodeID, priority: victimPriority})
	}
	if len(candidates) == 0 {
		return "", ""
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].priority != candidates[j].priority {
			return candidates[i].priority < candidates[j].priority
		}
		if candidates[i].nodeID != candidates[j].nodeID {
			return candidates[i].nodeID < candidates[j].nodeID
		}
		return candidates[i].instanceID < candidates[j].instanceID
	})
	return candidates[0].instanceID, candidates[0].nodeID
}

// allowedPreemptionNodes returns the alive nodes placement would consider for
// the requester: its constraints, and for a per-node service only nodes not
// already hosting it, counting stored, this cycle's and reserved placements
// (review round 2 I1). A victim elsewhere would free room it never uses.
func allowedPreemptionNodes(requesterService string, inputs preemptionInputs, reservations *preemptionReservations) []candidateNode {
	candidates := filterByConstraints(reservations.aliveNodes, requesterService, inputs.placementConstraints)
	if constraint := inputs.placementConstraints[requesterService]; constraint != nil && constraint.mode == types.PlacementModePerNode {
		candidates = filterOutNodesAlreadyHostingService(candidates, requesterService, reservations.cyclePlacements, inputs.instances)
	}
	return candidates
}

// isPreemptibleService reports whether a service's instances may be victims:
// never per-node, stateful (volume affinity) or with an unreadable request
// (stopping one frees an unknown amount, M243 B4).
func isPreemptibleService(victimService string, inputs preemptionInputs) bool {
	if constraint := inputs.placementConstraints[victimService]; constraint != nil && constraint.mode == types.PlacementModePerNode {
		return false
	}
	return !inputs.statefulServices[victimService] && inputs.invalidResourceRequests[victimService] == ""
}

// stopMakesRoom reports whether the node's remaining capacity plus the
// victim's freed requests cover the requested CPU and memory, checked as
// placement checks them (candidateFitsRequests).
func stopMakesRoom(node *candidateNode, freed serviceResourceRequirements, requested serviceResourceRequirements) bool {
	nodeWithFreedRoom := *node
	nodeWithFreedRoom.availCPU += freed.cpu
	nodeWithFreedRoom.availMemory += freed.memory
	return candidateFitsRequests(nodeWithFreedRoom, requested)
}

// mergeThisCyclePlacements returns the stored placements plus the placement
// puts in changes, so preemption and rebalancing count this cycle's placements
// against node capacity.
func mergeThisCyclePlacements(placements map[string]string, changes []controllers.Change) map[string]string {
	merged := make(map[string]string, len(placements))
	for instanceID, nodeID := range placements {
		merged[instanceID] = nodeID
	}
	for _, change := range changes {
		if change.Type != store.OpPut || !strings.HasPrefix(change.Key, types.ScanPlacements) {
			continue
		}
		if instanceID := strings.TrimPrefix(change.Key, types.ScanPlacements); !strings.Contains(instanceID, "/") {
			merged[instanceID] = string(change.Value)
		}
	}
	return merged
}

// extractStatefulServices reads desired/service/{name}/stateful facts and
// returns a set of service names that are stateful.
func extractStatefulServices(facts []store.Fact) map[string]bool {
	stateful := make(map[string]bool)
	for _, fact := range store.FactsWithPrefix(facts, types.ScanDesiredServices) {
		serviceName, fieldPath, _ := splitDesiredServiceFieldKey(fact.Key)
		if fieldPath == "stateful" && string(fact.Value) == "true" {
			stateful[serviceName] = true
		}
	}
	return stateful
}

// startupProbeStateKeySuffix is the path of observed/instance/{id}/probe/startup
// relative to the instance.
const startupProbeStateKeySuffix = "probe/" + string(types.ProbeStartup)

// startupProbeMethodKeySuffix is the path of desired/service/{name}/probe/startup/method
// relative to the service; its presence means the service declares a startup probe.
const startupProbeMethodKeySuffix = "probe/" + string(types.ProbeStartup) + "/method"

// extractServicesWithStartupProbe returns the services that declare a startup
// probe (desired/service/{name}/probe/startup/method present).
func extractServicesWithStartupProbe(facts []store.Fact) map[string]bool {
	servicesWithStartupProbe := make(map[string]bool)
	for _, fact := range store.FactsWithPrefix(facts, types.ScanDesiredServices) {
		if serviceName, fieldPath, _ := splitDesiredServiceFieldKey(fact.Key); fieldPath == startupProbeMethodKeySuffix {
			servicesWithStartupProbe[serviceName] = true
		}
	}
	return servicesWithStartupProbe
}

// markInstancesStillStarting flags instances of services with a startup probe
// whose startup probe has not succeeded, including before the first result
// is recorded (during initial_delay).
func markInstancesStillStarting(instances map[string]*schedulerInstanceInfo, servicesWithStartupProbe map[string]bool) {
	for _, instanceInfo := range instances {
		instanceInfo.stillStarting = servicesWithStartupProbe[instanceInfo.service] &&
			instanceInfo.startupProbeState != types.StartupProbeSucceeded
	}
}

// serviceVolumeKeySegment is the path segment of desired/service/{name}/volume/{volume}.
const serviceVolumeKeySegment = "volume"

// splitServiceVolumeKey returns the service and volume of a
// desired/service/{name}/volume/{volume} key; false for any other key.
func splitServiceVolumeKey(factKey string) (serviceName string, volumeName string, mountsVolume bool) {
	serviceName, fieldPath, _ := splitDesiredServiceFieldKey(factKey)
	fieldRoot, volumeName, hasVolumeName := strings.Cut(fieldPath, "/")
	if fieldRoot != serviceVolumeKeySegment || !hasVolumeName || volumeName == "" || strings.Contains(volumeName, "/") {
		return "", "", false
	}
	return serviceName, volumeName, true
}

// volumeAccessKeySegment is the path segment of observed/volume/{name}/access.
const volumeAccessKeySegment = "access"

// extractRebalancePinnedServices returns the services the rebalancer must not
// move: stateful services, services with an unreadable resource request (their
// size is unknown, M243 D5) and services that mount any volume not observed as
// shared. A volume without a recorded access mode counts as exclusive.
func extractRebalancePinnedServices(facts []store.Fact, statefulServices map[string]bool, invalidResourceRequests map[string]string) map[string]bool {
	sharedVolumeNames := extractSharedVolumeNames(facts)
	pinnedServices := make(map[string]bool, len(statefulServices)+len(invalidResourceRequests))
	for serviceName := range statefulServices {
		pinnedServices[serviceName] = true
	}
	for serviceName := range invalidResourceRequests {
		pinnedServices[serviceName] = true
	}
	for _, fact := range store.FactsWithPrefix(facts, types.ScanDesiredServices) {
		serviceName, volumeName, mountsVolume := splitServiceVolumeKey(fact.Key)
		if mountsVolume && !sharedVolumeNames[volumeName] {
			pinnedServices[serviceName] = true
		}
	}
	return pinnedServices
}

// extractSharedVolumeNames reads observed/volume/{name}/access facts and
// returns the set of volume names whose access mode is shared.
func extractSharedVolumeNames(facts []store.Fact) map[string]bool {
	sharedVolumeNames := make(map[string]bool)
	for _, fact := range store.FactsWithPrefix(facts, types.ScanObservedVolumes) {
		relativePath := strings.TrimPrefix(fact.Key, types.ScanObservedVolumes)
		parts := strings.SplitN(relativePath, "/", 2)
		if len(parts) != 2 || parts[1] != volumeAccessKeySegment {
			continue
		}
		if types.VolumeAccessMode(fact.Value) == types.VolumeAccessShared {
			sharedVolumeNames[parts[0]] = true
		}
	}
	return sharedVolumeNames
}

// rebalanceInputs carries the facts one rebalance pass reads. The pass changes
// only its own bookkeeping (node loads, remaining capacity), never these.
type rebalanceInputs struct {
	placements           map[string]string                      // placements maps instance ID to its node.
	instances            map[string]*schedulerInstanceInfo      // instances holds each instance's service and state.
	serviceResources     map[string]serviceResourceRequirements // serviceResources holds each service's CPU and memory requests.
	placementConstraints map[string]*servicePlacementConstraint // placementConstraints holds each service's placement rules and rebalance opt-in.
	serviceToGroup       map[string]string                      // serviceToGroup maps a service to its group; grouped services never move.
	placedInThisCycle    map[string]bool                        // placedInThisCycle holds instances placed by this cycle; they never move in it.
	thisCycleChanges     []controllers.Change                   // thisCycleChanges are the cycle's changes so far; their placements take room (M267 B1).
	preemptions          *preemptionReservations                // preemptions are this cycle's reservations (nil if none); read only, never moved.
	pinnedServices       map[string]bool                        // pinnedServices holds stateful, volume-bound or unreadable-request services.
	nodesUnderPressure   map[string]bool                        // nodesUnderPressure holds nodes with eviction's derived/node/{id}/pressure marker.
	recentlyMoved        map[string]bool                        // recentlyMoved holds instances moved within rebalanceMoveCooldown; they stay (M267 D4).
	moveTimestamp        string                                 // moveTimestamp is this cycle's RFC3339 time, recorded for each move.
}

// extractRebalanceMoveTimes returns the stored rebalance move time per
// instance ID (derived/scheduler/rebalanced/{id}); an unreadable time is the
// zero time, so its instance is out of the cooldown.
func extractRebalanceMoveTimes(facts []store.Fact) map[string]time.Time {
	moveTimes := make(map[string]time.Time)
	for _, fact := range store.FactsWithPrefix(facts, types.ScanDerivedSchedulerRebalanced) {
		movedAt, _ := time.Parse(time.RFC3339, string(fact.Value))
		moveTimes[strings.TrimPrefix(fact.Key, types.ScanDerivedSchedulerRebalanced)] = movedAt
	}
	return moveTimes
}

// findInstancesInRebalanceCooldown returns the instances moved less than
// rebalanceMoveCooldown before now: they are not moved again (M267 D4).
func findInstancesInRebalanceCooldown(moveTimes map[string]time.Time, now time.Time) map[string]bool {
	recentlyMoved := make(map[string]bool)
	for instanceID, movedAt := range moveTimes {
		if now.Sub(movedAt) < rebalanceMoveCooldown {
			recentlyMoved[instanceID] = true
		}
	}
	return recentlyMoved
}

// cleanupGoneInstanceRebalanceFacts deletes the move time of instances that no
// longer exist, in sorted order, within changeBudget: what the unplaced facts
// left of their shared budget (M262 D4, M267 R2-2). A live instance keeps its
// fact; its next move overwrites it, so the two never meet in one cycle.
func cleanupGoneInstanceRebalanceFacts(moveTimes map[string]time.Time, instances map[string]*schedulerInstanceInfo, changeBudget int) []controllers.Change {
	var goneInstanceIDs []string
	for instanceID := range moveTimes {
		if instances[instanceID] == nil {
			goneInstanceIDs = append(goneInstanceIDs, instanceID)
		}
	}
	sort.Strings(goneInstanceIDs)
	if len(goneInstanceIDs) > max(changeBudget, 0) {
		goneInstanceIDs = goneInstanceIDs[:max(changeBudget, 0)] // the rest are deleted in later cycles
	}
	changes := make([]controllers.Change, 0, len(goneInstanceIDs))
	for _, instanceID := range goneInstanceIDs {
		changes = append(changes, controllers.Change{Type: store.OpDelete, Key: types.KeyDerivedSchedulerRebalanced(instanceID)})
	}
	return changes
}

// extractNodesUnderPressure returns the known nodes that carry eviction's
// derived/node/{id}/pressure marker; a rebalance move never targets them
// (M267 D1). The marker keys are matched exactly, never parsed.
func extractNodesUnderPressure(facts []store.Fact, nodes map[string]*schedulerNodeInfo) map[string]bool {
	derivedNodeKeys := make(map[string]bool)
	for _, fact := range store.FactsWithPrefix(facts, types.ScanDerivedNodes) {
		derivedNodeKeys[fact.Key] = true
	}
	nodesUnderPressure := make(map[string]bool)
	for nodeID := range nodes {
		if derivedNodeKeys[types.KeyDerivedNodePressure(nodeID)] {
			nodesUnderPressure[nodeID] = true
		}
	}
	return nodesUnderPressure
}

// rebalancePlacedInstances detects load imbalance across alive nodes and
// migrates instances from overloaded to underloaded nodes that fit them.
func rebalancePlacedInstances(nodes map[string]*schedulerNodeInfo, inputs rebalanceInputs) []controllers.Change {
	aliveNodeIDs := collectAliveNodeIDs(nodes)
	if len(aliveNodeIDs) < 2 {
		return nil
	}

	nodeLoad := computeRunningLoadPerNode(inputs.placements, inputs.instances, aliveNodeIDs)
	maxLoad, minLoad := computeMaxMinLoad(nodeLoad, aliveNodeIDs)
	if maxLoad-minLoad <= rebalanceLoadImbalanceThreshold {
		return nil
	}

	totalLoad := sumNodeLoad(nodeLoad)
	idealLoad := totalLoad / len(aliveNodeIDs)

	logging.Default().Warn("scheduler: load imbalance detected, rebalancing",
		"max_load", strconv.Itoa(maxLoad), "min_load", strconv.Itoa(minLoad),
		"ideal_load", strconv.Itoa(idealLoad), "alive_nodes", strconv.Itoa(len(aliveNodeIDs)))

	aliveCandidates := buildRebalanceCandidateNodes(nodes, inputs)
	overloadedNodes := findOverloadedNodes(nodeLoad, aliveNodeIDs, idealLoad)

	return executeRebalanceMoves(overloadedNodes, nodeLoad, aliveCandidates, inputs)
}

// buildRebalanceCandidateNodes returns each alive node's remaining capacity
// after this cycle's placements and preemptions (victims freed, requesters
// taken, as the next cycle sees them), so a move never takes room this cycle
// already gave away (M267 B1). A copy: rebalancing never writes reservations.
func buildRebalanceCandidateNodes(nodes map[string]*schedulerNodeInfo, inputs rebalanceInputs) []candidateNode {
	if inputs.preemptions != nil {
		return slices.Clone(inputs.preemptions.aliveNodes)
	}
	cyclePlacements := mergeThisCyclePlacements(inputs.placements, inputs.thisCycleChanges)
	_, usedCPU, usedMemory := computeNodeLoadAndResourceUsage(cyclePlacements, inputs.instances, inputs.serviceResources)
	return buildAliveCandidateNodes(nodes, usedCPU, usedMemory)
}

// executeRebalanceMoves migrates movable instances from overloaded to
// underloaded nodes that fit them, capped at maxRebalanceMovesPerCycle. Each
// move updates the loads and the source's and target's remaining capacity, so
// later moves in the cycle see the room already taken (M267 D1).
func executeRebalanceMoves(
	overloadedNodes []string,
	nodeLoad map[string]int,
	aliveCandidates []candidateNode,
	inputs rebalanceInputs,
) []controllers.Change {
	var changes []controllers.Change
	moveCount := 0
	serviceInstancesPerNode := countServiceInstancesPerNode(inputs.placements, inputs.instances)
	candidateIndexByNode := buildNodeIndexMap(aliveCandidates)

	for _, sourceNodeID := range overloadedNodes {
		if moveCount >= maxRebalanceMovesPerCycle {
			break
		}
		movable := findMovableInstances(sourceNodeID, inputs)
		for _, instanceID := range movable {
			if moveCount >= maxRebalanceMovesPerCycle {
				break
			}
			instanceInfo := inputs.instances[instanceID]
			if instanceInfo == nil {
				continue
			}
			targetNodeID := selectRebalanceTarget(
				instanceInfo.service, sourceNodeID,
				aliveCandidates, nodeLoad, serviceInstancesPerNode[instanceInfo.service], inputs,
			)
			if targetNodeID == "" || nodeLoad[targetNodeID] >= nodeLoad[sourceNodeID]-1 {
				continue
			}
			logging.Default().Warn("scheduler: rebalancing instance",
				"instance", instanceID, "service", instanceInfo.service,
				"from", sourceNodeID, "to", targetNodeID)
			changes = append(changes, buildRebalanceMoveChanges(instanceID, sourceNodeID, targetNodeID, inputs.moveTimestamp)...)
			nodeLoad[sourceNodeID]--
			nodeLoad[targetNodeID]++
			serviceInstancesPerNode[instanceInfo.service][sourceNodeID]--
			serviceInstancesPerNode[instanceInfo.service][targetNodeID]++
			transferRemainingCapacity(aliveCandidates, candidateIndexByNode, sourceNodeID, targetNodeID,
				inputs.serviceResources[instanceInfo.service])
			moveCount++
		}
	}
	return changes
}

// transferRemainingCapacity moves an instance's requests from the target's
// remaining capacity to the source's after a rebalance move, so the next
// target selection in the same cycle sees the room the move took (M267 D1).
func transferRemainingCapacity(
	aliveCandidates []candidateNode,
	candidateIndexByNode map[string]int,
	sourceNodeID, targetNodeID string,
	requested serviceResourceRequirements,
) {
	if targetIndex, isCandidate := candidateIndexByNode[targetNodeID]; isCandidate {
		aliveCandidates[targetIndex].availCPU -= requested.cpu
		aliveCandidates[targetIndex].availMemory -= requested.memory
	}
	if sourceIndex, isCandidate := candidateIndexByNode[sourceNodeID]; isCandidate {
		aliveCandidates[sourceIndex].availCPU += requested.cpu
		aliveCandidates[sourceIndex].availMemory += requested.memory
	}
}

// collectAliveNodeIDs returns a sorted list of node IDs in the alive state.
func collectAliveNodeIDs(nodes map[string]*schedulerNodeInfo) []string {
	var alive []string
	for _, node := range nodes {
		if node.state == types.NodeAlive {
			alive = append(alive, node.id)
		}
	}
	sort.Strings(alive)
	return alive
}

// computeRunningLoadPerNode counts placed running or pending instances per
// alive node. All alive nodes appear in the result even with zero load.
func computeRunningLoadPerNode(
	placements map[string]string,
	instances map[string]*schedulerInstanceInfo,
	aliveNodeIDs []string,
) map[string]int {
	nodeLoad := make(map[string]int, len(aliveNodeIDs))
	for _, nodeID := range aliveNodeIDs {
		nodeLoad[nodeID] = 0
	}
	for instanceID, nodeID := range placements {
		if instanceInfo := instances[instanceID]; instanceInfo != nil {
			if instanceInfo.state == types.InstanceRunning || instanceInfo.state == types.InstancePending || instanceInfo.state == types.InstanceCrashLoopBackoff {
				nodeLoad[nodeID]++
			}
		}
	}
	return nodeLoad
}

// computeMaxMinLoad returns the maximum and minimum instance counts among the
// given alive nodes.
func computeMaxMinLoad(nodeLoad map[string]int, aliveNodeIDs []string) (int, int) {
	maxLoad := 0
	minLoad := math.MaxInt
	for _, nodeID := range aliveNodeIDs {
		load := nodeLoad[nodeID]
		if load > maxLoad {
			maxLoad = load
		}
		if load < minLoad {
			minLoad = load
		}
	}
	return maxLoad, minLoad
}

// sumNodeLoad returns the total instance count across all nodes.
func sumNodeLoad(nodeLoad map[string]int) int {
	total := 0
	for _, count := range nodeLoad {
		total += count
	}
	return total
}

// findOverloadedNodes returns node IDs sorted by load descending where the
// load exceeds idealLoad + 1.
func findOverloadedNodes(nodeLoad map[string]int, aliveNodeIDs []string, idealLoad int) []string {
	var overloaded []string
	for _, nodeID := range aliveNodeIDs {
		if nodeLoad[nodeID] > idealLoad+1 {
			overloaded = append(overloaded, nodeID)
		}
	}
	sort.Slice(overloaded, func(i, j int) bool {
		return nodeLoad[overloaded[i]] > nodeLoad[overloaded[j]]
	})
	return overloaded
}

// findMovableInstances returns running, non-grouped instances on sourceNodeID
// that were not freshly placed in the current cycle, are no victim of this
// cycle's preemption (moving one would only churn, M267 B1) and were not moved
// within rebalanceMoveCooldown (M267 D4).
func findMovableInstances(sourceNodeID string, inputs rebalanceInputs) []string {
	var movable []string
	for instanceID, nodeID := range inputs.placements {
		if nodeID != sourceNodeID {
			continue
		}
		if inputs.placedInThisCycle[instanceID] || inputs.preemptions.isPreempted(instanceID) || inputs.recentlyMoved[instanceID] {
			continue
		}
		instanceInfo := inputs.instances[instanceID]
		if instanceInfo == nil || instanceInfo.state != types.InstanceRunning {
			continue
		}
		if _, inGroup := inputs.serviceToGroup[instanceInfo.service]; inGroup {
			continue
		}
		if inputs.pinnedServices[instanceInfo.service] {
			continue
		}
		if instanceInfo.stillStarting {
			continue
		}
		constraint := inputs.placementConstraints[instanceInfo.service]
		if constraint == nil || !constraint.rebalance {
			continue
		}
		if constraint.mode == types.PlacementModePerNode || len(constraint.colocate) > 0 || len(constraint.separate) > 0 {
			continue
		}
		movable = append(movable, instanceID)
	}
	sort.Strings(movable)
	return movable
}

// selectRebalanceTarget finds the least-loaded constraint-compatible node
// that is not the source, hosts fewer instances of the service than the
// source (a move never worsens the service's spread), has room for the
// service's requests and no pressure marker (M267 D1). Returns "" if none.
func selectRebalanceTarget(
	serviceName string,
	sourceNodeID string,
	aliveCandidates []candidateNode,
	nodeLoad map[string]int,
	serviceInstancesOnNode map[string]int,
	inputs rebalanceInputs,
) string {
	candidates := filterByConstraints(aliveCandidates, serviceName, inputs.placementConstraints)
	requested := inputs.serviceResources[serviceName]
	bestNode := ""
	bestLoad := math.MaxInt
	for _, candidate := range candidates {
		if candidate.id == sourceNodeID || inputs.nodesUnderPressure[candidate.id] {
			continue
		}
		if serviceInstancesOnNode[candidate.id] >= serviceInstancesOnNode[sourceNodeID] {
			continue
		}
		if !candidateFitsRequests(candidate, requested) {
			continue
		}
		load := nodeLoad[candidate.id]
		if load < bestLoad {
			bestLoad = load
			bestNode = candidate.id
		}
	}
	return bestNode
}

// buildRebalanceMoveChanges generates store changes to migrate an instance
// from sourceNodeID to targetNodeID, with its move time for the anti-flap
// cooldown in the same group (M267 D4).
func buildRebalanceMoveChanges(instanceID, sourceNodeID, targetNodeID string, moveTimestamp string) []controllers.Change {
	groupID := "rebalance/" + instanceID
	return []controllers.Change{
		{Type: store.OpPut, Key: types.KeyDerivedSchedulerRebalanced(instanceID), Value: []byte(moveTimestamp), Group: groupID},
		{Type: store.OpPut, Key: types.KeyPlacementInstance(instanceID), Value: []byte(targetNodeID), Group: groupID},
		{Type: store.OpDelete, Key: types.KeyPlacementNodeInstance(sourceNodeID, instanceID), Group: groupID},
		{Type: store.OpPut, Key: types.KeyPlacementNodeInstance(targetNodeID, instanceID), Value: []byte(""), Group: groupID},
	}
}

// detectAndLogNodePressure emits a warning when a node's resource allocation
// exceeds nodeAllocationPressurePercent.
func detectAndLogNodePressure(
	nodes map[string]*schedulerNodeInfo,
	placements map[string]string,
	instances map[string]*schedulerInstanceInfo,
	serviceResources map[string]serviceResourceRequirements,
) {
	_, usedCPU, usedMemory := computeNodeLoadAndResourceUsage(placements, instances, serviceResources)
	for _, node := range nodes {
		if node.state != types.NodeAlive || node.availCPU <= 0 {
			continue
		}
		cpuPercent := (usedCPU[node.id] * 100) / node.availCPU
		memoryPercent := int64(0)
		if node.availMemory > 0 {
			memoryPercent = (usedMemory[node.id] * 100) / node.availMemory
		}
		if cpuPercent >= nodeAllocationPressurePercent || memoryPercent >= nodeAllocationPressurePercent {
			logging.Default().Warn("scheduler: node under allocation pressure",
				"node", node.id,
				"cpu_allocation_percent", strconv.FormatInt(cpuPercent, 10),
				"memory_allocation_percent", strconv.FormatInt(memoryPercent, 10),
				"threshold_percent", strconv.Itoa(nodeAllocationPressurePercent))
		}
	}
}

// attemptPlacements runs the full placement pipeline for unplaced instances.
func attemptPlacements(
	unplaced []string,
	nodes map[string]*schedulerNodeInfo,
	instances map[string]*schedulerInstanceInfo,
	placements map[string]string,
	serviceResources map[string]serviceResourceRequirements,
	placementConstraints map[string]*servicePlacementConstraint,
	serviceToGroup map[string]string,
) []controllers.Change {
	loadPerNode, usedCPU, usedMemory := computeNodeLoadAndResourceUsage(placements, instances, serviceResources)
	alive := buildAliveCandidateNodes(nodes, usedCPU, usedMemory)
	if len(alive) == 0 {
		return nil
	}

	nodeIndexMap := buildNodeIndexMap(alive)
	nodeZoneMap := buildNodeZoneMap(alive)
	serviceZoneCounts := computeServiceZonePlacements(placements, instances, nodeZoneMap)
	nodeServicesMap := buildNodeServicesMap(placements, instances)
	schedulingState := &placementState{
		alive: alive, loadPerNode: loadPerNode,
		serviceZoneCounts: serviceZoneCounts, serviceResources: serviceResources,
		placementConstraints: placementConstraints, instances: instances, placements: placements,
		serviceToGroup: serviceToGroup, nodeIndexMap: nodeIndexMap,
		nodeServicesMap:         nodeServicesMap,
		serviceInstancesPerNode: countServiceInstancesPerNode(placements, instances),
	}

	groupedUnplaced, ungroupedUnplaced := partitionUnplacedByGroup(unplaced, instances, serviceToGroup)
	var changes []controllers.Change
	changes = append(changes, placeGroupedInstances(groupedUnplaced, schedulingState)...)
	changes = append(changes, placeUngroupedInstances(ungroupedUnplaced, schedulingState)...)
	return changes
}

// unplacedDemandRequirements is the JSON-serializable structure written to
// the scheduler unplaced-demand requirements fact.
type unplacedDemandRequirements struct {
	Service      string `json:"service"`
	CPU          int64  `json:"cpu"`
	Memory       int64  `json:"memory"`
	Architecture string `json:"architecture"`
}

// collectPlacedInstanceIDs extracts the set of instance IDs that received a
// placement in the current reconciliation cycle from the emitted changes.
func collectPlacedInstanceIDs(changes []controllers.Change) map[string]bool {
	placed := make(map[string]bool)
	for _, change := range changes {
		if change.Type == store.OpPut && strings.HasPrefix(change.Key, types.ScanPlacements) {
			instanceID := strings.TrimPrefix(change.Key, types.ScanPlacements)
			if !strings.Contains(instanceID, "/") {
				placed[instanceID] = true
			}
		}
	}
	return placed
}

// selectInstancesWaitingForPlacement returns the unplaced pending instances
// not placed in this cycle, in unplaced's sorted order: the only instances
// whose unplaced-demand facts may exist after this cycle (M262 D1).
func selectInstancesWaitingForPlacement(unplaced []string, placedInThisCycle map[string]bool) []string {
	waitingInstanceIDs := make([]string, 0, len(unplaced))
	for _, instanceID := range unplaced {
		if !placedInThisCycle[instanceID] {
			waitingInstanceIDs = append(waitingInstanceIDs, instanceID)
		}
	}
	return waitingInstanceIDs
}

// emitUnplacedDemandFacts produces unplaced-demand facts for the instances
// still waiting for a placement, categorizing each by why placement failed.
// A fact whose stored value is already the same is not written again: the
// scheduler watches that prefix, so a re-put would wake it forever (3g.1, F1).
func emitUnplacedDemandFacts(
	waitingInstanceIDs []string,
	nodes map[string]*schedulerNodeInfo,
	instances map[string]*schedulerInstanceInfo,
	serviceResources map[string]serviceResourceRequirements,
	placementConstraints map[string]*servicePlacementConstraint,
	invalidResourceRequests map[string]string,
	storedUnplacedValues map[string]string,
	holding bool,
	changeBudget int,
) []controllers.Change {
	aliveCount := countAliveNodes(nodes)
	var changes []controllers.Change
	for _, instanceID := range waitingInstanceIDs {
		instanceInfo := instances[instanceID]
		reason := classifyUnplacedReason(instanceInfo, aliveCount, nodes, placementConstraints, invalidResourceRequests, holding)
		var instanceChanges []controllers.Change
		for _, change := range buildUnplacedFactChanges(instanceID, instanceInfo, reason, serviceResources, placementConstraints) {
			if storedValue, stored := storedUnplacedValues[change.Key]; stored && storedValue == string(change.Value) {
				continue // unchanged: compare before update, as Kubernetes controllers do
			}
			instanceChanges = append(instanceChanges, change)
		}
		if len(changes)+len(instanceChanges) > changeBudget {
			break // whole instances only; the rest are written in later cycles (D4)
		}
		changes = append(changes, instanceChanges...)
	}
	return changes
}

// extractStoredUnplacedValues returns the stored derived/scheduler/unplaced/
// facts (reason and requirements per instance) by key, the scheduler's own
// last writes, read from its watched input.
func extractStoredUnplacedValues(facts []store.Fact) map[string]string {
	storedValues := make(map[string]string)
	for _, fact := range store.FactsWithPrefix(facts, types.ScanDerivedSchedulerUnplaced) {
		storedValues[fact.Key] = string(fact.Value)
	}
	return storedValues
}

// countAliveNodes returns the number of nodes in alive state.
func countAliveNodes(nodes map[string]*schedulerNodeInfo) int {
	count := 0
	for _, node := range nodes {
		if node.state == types.NodeAlive {
			count++
		}
	}
	return count
}

// classifyUnplacedReason determines why an instance could not be placed. An
// unreadable resource request is checked first, so it never reads as no_nodes,
// which cluster scaling counts as demand for a node (M243 D5). While the
// initial placement hold is active the reason is the hold, whether or not a
// node is alive, so cluster scaling does not count the instance (M330 D1).
func classifyUnplacedReason(
	instanceInfo *schedulerInstanceInfo,
	aliveCount int,
	nodes map[string]*schedulerNodeInfo,
	placementConstraints map[string]*servicePlacementConstraint,
	invalidResourceRequests map[string]string,
	holding bool,
) types.UnplacedReason {
	if instanceInfo != nil && invalidResourceRequests[instanceInfo.service] != "" {
		return types.UnplacedInvalidResourceRequest
	}
	if holding {
		return types.UnplacedInitialPlacementGracePeriod
	}
	if aliveCount == 0 {
		return types.UnplacedNoNodes
	}
	if instanceInfo == nil {
		return types.UnplacedInsufficientCapacity
	}
	serviceName := instanceInfo.service
	constraint := placementConstraints[serviceName]
	if constraint == nil {
		return types.UnplacedInsufficientCapacity
	}
	matchCount := countConstraintMatchingNodes(nodes, constraint)
	if matchCount == 0 && len(constraint.volumeHomeNodes) > 0 {
		return types.UnplacedVolumeHomeNodeUnavailable
	}
	if matchCount == 0 {
		return types.UnplacedUnsatisfiableConstraint
	}
	return types.UnplacedInsufficientCapacity
}

// countConstraintMatchingNodes counts alive nodes that match a service's
// architecture, require, and restrict/accept constraints.
func countConstraintMatchingNodes(
	nodes map[string]*schedulerNodeInfo,
	constraint *servicePlacementConstraint,
) int {
	matchCount := 0
	for _, node := range nodes {
		if node.state != types.NodeAlive {
			continue
		}
		if constraint.architecture != "" && node.architecture != "" && node.architecture != constraint.architecture {
			continue
		}
		if !satisfiesRequireLabelsForNode(node, constraint.require) {
			continue
		}
		if !toleratesRestrictionsForNode(node, constraint.accept) {
			continue
		}
		if len(constraint.volumeHomeNodes) > 0 && !isHomeOfAllVolumes(node.id, constraint.volumeHomeNodes) {
			continue
		}
		matchCount++
	}
	return matchCount
}

// satisfiesRequireLabelsForNode checks if a node has all required labels.
func satisfiesRequireLabelsForNode(node *schedulerNodeInfo, requireLabels map[string]string) bool {
	for label, requiredValue := range requireLabels {
		nodeValue, hasLabel := node.labels[label]
		if !hasLabel || nodeValue != requiredValue {
			return false
		}
	}
	return true
}

// toleratesRestrictionsForNode checks if a service accepts all of a node's
// restrictions.
func toleratesRestrictionsForNode(node *schedulerNodeInfo, acceptLabels map[string]bool) bool {
	for restrictLabel := range node.restrictions {
		if !acceptLabels[restrictLabel] {
			return false
		}
	}
	return true
}

// buildUnplacedFactChanges creates the store changes for a single unplaced
// instance's reason and requirements facts. The requirements JSON comes from
// encoding/json on a struct (fields in declaration order), so the same
// requirements always give the same bytes and compare equal.
func buildUnplacedFactChanges(
	instanceID string,
	instanceInfo *schedulerInstanceInfo,
	reason types.UnplacedReason,
	serviceResources map[string]serviceResourceRequirements,
	placementConstraints map[string]*servicePlacementConstraint,
) []controllers.Change {
	requirements := buildUnplacedRequirements(instanceInfo, serviceResources, placementConstraints)
	requirementsJSON, marshalError := json.Marshal(requirements)
	if marshalError != nil {
		logging.Default().Error("failed to marshal unplaced requirements", "instance", instanceID, "error", marshalError.Error())
		requirementsJSON = []byte("{}")
	}
	return []controllers.Change{
		{Type: store.OpPut, Key: types.KeyDerivedSchedulerUnplacedReason(instanceID), Value: []byte(string(reason))},
		{Type: store.OpPut, Key: types.KeyDerivedSchedulerUnplacedRequirements(instanceID), Value: requirementsJSON},
	}
}

// buildUnplacedRequirements constructs the requirements struct for an unplaced
// instance from its service's resource and constraint declarations.
func buildUnplacedRequirements(
	instanceInfo *schedulerInstanceInfo,
	serviceResources map[string]serviceResourceRequirements,
	placementConstraints map[string]*servicePlacementConstraint,
) unplacedDemandRequirements {
	if instanceInfo == nil {
		return unplacedDemandRequirements{}
	}
	serviceName := instanceInfo.service
	requirements := unplacedDemandRequirements{Service: serviceName}
	if resource, hasResource := serviceResources[serviceName]; hasResource {
		requirements.CPU = resource.cpu
		requirements.Memory = resource.memory
	}
	if constraint, hasConstraint := placementConstraints[serviceName]; hasConstraint {
		requirements.Architecture = constraint.architecture
	}
	return requirements
}

// cleanupStaleUnplacedFacts deletes the unplaced-demand facts of stored
// instance IDs outside this cycle's waiting set (placed, stopped, any other
// state, or gone; M262 D1), whole instances in sorted order within changeBudget
// (D4). The sets are complementary, so no key this cycle writes is deleted.
func cleanupStaleUnplacedFacts(facts []store.Fact, waitingInstanceIDs []string, changeBudget int) []controllers.Change {
	waitingForPlacement := make(map[string]bool, len(waitingInstanceIDs))
	for _, instanceID := range waitingInstanceIDs {
		waitingForPlacement[instanceID] = true
	}
	var changes []controllers.Change
	for _, instanceID := range extractExistingUnplacedInstanceIDs(facts) {
		if waitingForPlacement[instanceID] {
			continue
		}
		if len(changes)+unplacedFactsPerInstance > changeBudget {
			break // the rest are deleted in later cycles (D4)
		}
		changes = append(changes,
			controllers.Change{Type: store.OpDelete, Key: types.KeyDerivedSchedulerUnplacedReason(instanceID)},
			controllers.Change{Type: store.OpDelete, Key: types.KeyDerivedSchedulerUnplacedRequirements(instanceID)},
		)
	}
	return changes
}

// extractExistingUnplacedInstanceIDs returns the deduplicated sorted list of
// instance IDs that currently have unplaced-demand facts in the store.
func extractExistingUnplacedInstanceIDs(facts []store.Fact) []string {
	seen := make(map[string]bool)
	for _, fact := range store.FactsWithPrefix(facts, types.ScanDerivedSchedulerUnplaced) {
		relativePath := strings.TrimPrefix(fact.Key, types.ScanDerivedSchedulerUnplaced)
		parts := strings.SplitN(relativePath, "/", 2)
		if len(parts) > 0 && parts[0] != "" {
			seen[parts[0]] = true
		}
	}
	instanceIDs := make([]string, 0, len(seen))
	for instanceID := range seen {
		instanceIDs = append(instanceIDs, instanceID)
	}
	sort.Strings(instanceIDs)
	return instanceIDs
}

// placementState bundles the mutable scheduling state passed between the
// group and ungrouped placement functions within a single reconciliation.
type placementState struct {
	alive                []candidateNode
	loadPerNode          map[string]int
	serviceZoneCounts    map[string]map[string]int
	serviceResources     map[string]serviceResourceRequirements
	placementConstraints map[string]*servicePlacementConstraint
	instances            map[string]*schedulerInstanceInfo
	placements           map[string]string
	serviceToGroup       map[string]string
	// nodeIndexMap maps node ID to its index in the alive slice for O(1) lookup.
	nodeIndexMap map[string]int
	// nodeServicesMap maps node ID to the set of services with running/pending instances on that node.
	nodeServicesMap map[string]map[string]bool
	// serviceInstancesPerNode maps service name to node ID to placed instance count (soft spread).
	serviceInstancesPerNode map[string]map[string]int
}

// placeUngroupedInstances groups unplaced instances by service, then places
// each service batch using a shared NodeCapacityCache. This builds the
// filter/rank/heap pipeline once per service instead of once per instance.
func placeUngroupedInstances(unplaced []string, state *placementState) []controllers.Change {
	serviceBatches := groupInstancesByService(unplaced, state.instances)
	var changes []controllers.Change
	for _, serviceName := range sortedServiceNames(serviceBatches) {
		batchChanges := placeBatchedInstances(serviceName, serviceBatches[serviceName], state)
		changes = append(changes, batchChanges...)
	}
	return changes
}

// groupInstancesByService partitions instance IDs by their service name.
func groupInstancesByService(instanceIDs []string, instances map[string]*schedulerInstanceInfo) map[string][]string {
	batches := make(map[string][]string)
	for _, instanceID := range instanceIDs {
		serviceName := ""
		if info := instances[instanceID]; info != nil {
			serviceName = info.service
		}
		batches[serviceName] = append(batches[serviceName], instanceID)
	}
	return batches
}

// sortedServiceNames returns service names in deterministic order.
func sortedServiceNames(batches map[string][]string) []string {
	names := make([]string, 0, len(batches))
	for name := range batches {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// placeBatchedInstances places all unplaced instances of a single service
// using a shared NodeCapacityCache. The filter and rank pipeline runs once,
// and the cache is updated incrementally via RecordPlacement after each
// placement — O(log n) per placement instead of O(n) for a full heap rebuild.
func placeBatchedInstances(serviceName string, instanceIDs []string, state *placementState) []controllers.Change {
	resource := state.serviceResources[serviceName]
	reqCPU := resource.cpu
	reqMemory := resource.memory

	candidates := filterByConstraints(state.alive, serviceName, state.placementConstraints)
	constraint := state.placementConstraints[serviceName]

	if constraint != nil && constraint.mode == types.PlacementModePerNode {
		candidates = filterOutNodesAlreadyHostingService(candidates, serviceName, state.placements, state.instances)
	}

	if constraint != nil && len(constraint.prefer) > 0 {
		candidates = rankByPreferences(candidates, constraint.prefer)
	}

	if constraint != nil && (len(constraint.colocate) > 0 || len(constraint.separate) > 0) {
		candidates = rankByAffinityHints(candidates, constraint.colocate, constraint.separate, state.nodeServicesMap)
	}

	useZoneSpread := constraint != nil && constraint.zonePolicy == "spread"
	zoneMaxSkew := 1
	if constraint != nil && constraint.zoneMaxSkew > 0 {
		zoneMaxSkew = constraint.zoneMaxSkew
	}
	serviceInstancesPerNode := state.serviceInstancesPerNode[serviceName]
	if serviceInstancesPerNode == nil {
		serviceInstancesPerNode = make(map[string]int)
		state.serviceInstancesPerNode[serviceName] = serviceInstancesPerNode
	}
	cache := NewNodeCapacityCache(candidates, state.loadPerNode, serviceInstancesPerNode, reqCPU, reqMemory)

	var changes []controllers.Change
	for _, instanceID := range instanceIDs {
		if cache.Len() == 0 {
			break
		}

		var bestNode string
		if useZoneSpread {
			acceptableZones := findMinZones(candidates, serviceName, state.serviceZoneCounts, zoneMaxSkew)
			bestNode = cache.BestNodeInZones(acceptableZones)
		} else {
			bestNode = cache.BestNode()
		}

		if bestNode == "" {
			break
		}

		state.loadPerNode[bestNode]++
		serviceInstancesPerNode[bestNode]++
		cache.RecordPlacement(bestNode, reqCPU, reqMemory)
		if constraint != nil && constraint.mode == types.PlacementModePerNode {
			cache.RemoveNode(bestNode)
		}
		updateNodeResourcesAfterPlacement(state.alive, bestNode, reqCPU, reqMemory, serviceName, state.serviceZoneCounts, state.nodeIndexMap)

		groupID := "placement/" + instanceID
		changes = append(changes,
			controllers.Change{Type: store.OpPut, Key: types.KeyPlacementInstance(instanceID), Value: []byte(bestNode), Group: groupID},
			controllers.Change{Type: store.OpPut, Key: types.KeyPlacementNodeInstance(bestNode, instanceID), Value: []byte(""), Group: groupID},
		)
	}
	return changes
}

// findMinZones returns the set of zones eligible for placement. A zone is
// eligible when its instance count is less than minCount + maxSkew.
// maxSkew=1 gives strict spread (only minimum-count zones); higher values
// allow controlled imbalance across zones.
func findMinZones(candidates []candidateNode, serviceName string, serviceZoneCounts map[string]map[string]int, maxSkew int) map[string]bool {
	if maxSkew < 1 {
		maxSkew = 1
	}
	zoneCounts := serviceZoneCounts[serviceName]
	if zoneCounts == nil {
		zoneCounts = make(map[string]int)
	}

	minCount := math.MaxInt
	for _, candidate := range candidates {
		zone := candidate.zone
		if zone == "" {
			zone = "_default"
		}
		if zoneCounts[zone] < minCount {
			minCount = zoneCounts[zone]
		}
	}

	acceptableZones := make(map[string]bool)
	threshold := minCount + maxSkew
	for _, candidate := range candidates {
		zone := candidate.zone
		if zone == "" {
			zone = "_default"
		}
		if zoneCounts[zone] < threshold {
			acceptableZones[zone] = true
		}
	}
	return acceptableZones
}

// resolveInstanceResourceNeeds extracts the service name and resource
// requirements for an instance.
func resolveInstanceResourceNeeds(
	instanceInfo *schedulerInstanceInfo,
	serviceResources map[string]serviceResourceRequirements,
) (string, int64, int64) {
	if instanceInfo == nil {
		return "", 0, 0
	}
	serviceName := instanceInfo.service
	if resource, ok := serviceResources[serviceName]; ok {
		return serviceName, resource.cpu, resource.memory
	}
	return serviceName, 0, 0
}

// findUnplacedPendingInstances returns the sorted list of instance IDs that are
// in the pending state and have no existing placement assignment.
func findUnplacedPendingInstances(instances map[string]*schedulerInstanceInfo, placements map[string]string) []string {
	var unplaced []string
	for instanceID, instanceInfo := range instances {
		if instanceInfo.state == types.InstancePending && placements[instanceID] == "" {
			unplaced = append(unplaced, instanceID)
		}
	}
	sort.Strings(unplaced)
	return unplaced
}

// countServiceInstancesPerNode returns, per service, how many placed instances
// each node hosts. Like loadPerNode it skips stopped instances, whose placement
// stays until GC, so spread and load agree and a replacement is not pushed off
// its predecessor's node (M241 2h.1).
func countServiceInstancesPerNode(placements map[string]string, instances map[string]*schedulerInstanceInfo) map[string]map[string]int {
	serviceInstancesPerNode := make(map[string]map[string]int)
	for instanceID, nodeID := range placements {
		instanceInfo := instances[instanceID]
		if instanceInfo == nil || instanceInfo.state == types.InstanceStopped {
			continue
		}
		if serviceInstancesPerNode[instanceInfo.service] == nil {
			serviceInstancesPerNode[instanceInfo.service] = make(map[string]int)
		}
		serviceInstancesPerNode[instanceInfo.service][nodeID]++
	}
	return serviceInstancesPerNode
}

// computeNodeLoadAndResourceUsage computes the instance count, accounted CPU and
// accounted memory per node from the placements of instances that are not
// stopped; these give each node's remaining capacity during scheduling.
func computeNodeLoadAndResourceUsage(
	placements map[string]string,
	instances map[string]*schedulerInstanceInfo,
	serviceResources map[string]serviceResourceRequirements,
) (map[string]int, map[string]int64, map[string]int64) {
	loadPerNode := make(map[string]int)
	usedCPU := make(map[string]int64)
	usedMemory := make(map[string]int64)
	for instanceID, nodeID := range placements {
		instanceInfo := instances[instanceID]
		if instanceInfo != nil && instanceInfo.state == types.InstanceStopped {
			continue // requests no longer counted from the stop request on; the container may still run (M241 2g.1, M246)
		}
		loadPerNode[nodeID]++
		if instanceInfo != nil {
			if resource, ok := serviceResources[instanceInfo.service]; ok {
				usedCPU[nodeID] += resource.cpu
				usedMemory[nodeID] += resource.memory
			}
		}
	}
	return loadPerNode, usedCPU, usedMemory
}

// buildAliveCandidateNodes filters the node map to only alive nodes and computes
// each node's remaining CPU and memory after subtracting already-consumed
// resources. The result is sorted by node ID for deterministic scheduling.
func buildAliveCandidateNodes(nodes map[string]*schedulerNodeInfo, usedCPU map[string]int64, usedMemory map[string]int64) []candidateNode {
	var alive []candidateNode
	for _, node := range nodes {
		if node.state != types.NodeAlive {
			continue
		}
		alive = append(alive, candidateNode{
			id:           node.id,
			availCPU:     node.availCPU - usedCPU[node.id],
			availMemory:  node.availMemory - usedMemory[node.id],
			architecture: node.architecture,
			zone:         node.zone,
			labels:       node.labels,
			restrictions: node.restrictions,
		})
	}
	sort.Slice(alive, func(i, j int) bool {
		return alive[i].id < alive[j].id
	})
	return alive
}

// buildNodeIndexMap creates a map from node ID to its index in the alive slice,
// enabling O(1) lookup when updating node resources after placement.
func buildNodeIndexMap(alive []candidateNode) map[string]int {
	indexMap := make(map[string]int, len(alive))
	for index := range alive {
		indexMap[alive[index].id] = index
	}
	return indexMap
}

// buildNodeZoneMap creates a map from node ID to its zone string, enabling
// O(1) zone lookup in computeServiceZonePlacements.
func buildNodeZoneMap(alive []candidateNode) map[string]string {
	zoneMap := make(map[string]string, len(alive))
	for _, node := range alive {
		if node.zone != "" {
			zoneMap[node.id] = node.zone
		}
	}
	return zoneMap
}

// computeServiceZonePlacements counts the number of existing placements per
// zone for each service. This information is used by the zone-spread placement
// strategy to prefer zones with fewer instances. Uses a node lookup map to
// avoid O(p*n) nested iteration over placements and alive nodes.
func computeServiceZonePlacements(
	placements map[string]string,
	instances map[string]*schedulerInstanceInfo,
	nodeZoneMap map[string]string,
) map[string]map[string]int {
	serviceZoneCounts := make(map[string]map[string]int)
	for instanceID, nodeID := range placements {
		instanceInfo := instances[instanceID]
		if instanceInfo == nil || instanceInfo.state == types.InstanceStopped {
			continue
		}
		zone := nodeZoneMap[nodeID]
		if zone == "" {
			continue
		}
		if serviceZoneCounts[instanceInfo.service] == nil {
			serviceZoneCounts[instanceInfo.service] = make(map[string]int)
		}
		serviceZoneCounts[instanceInfo.service][zone]++
	}
	return serviceZoneCounts
}

// updateNodeResourcesAfterPlacement adjusts the available resources of the
// selected node after a placement decision, and increments the zone count for
// the placed service. Uses the nodeIndexMap for O(1) lookup instead of linear
// scan.
func updateNodeResourcesAfterPlacement(
	aliveNodes []candidateNode,
	selectedNodeID string,
	requiredCPU int64,
	requiredMemory int64,
	serviceName string,
	serviceZoneCounts map[string]map[string]int,
	nodeIndexMap map[string]int,
) {
	nodeIndex, exists := nodeIndexMap[selectedNodeID]
	if !exists {
		return
	}
	aliveNodes[nodeIndex].availCPU -= requiredCPU
	aliveNodes[nodeIndex].availMemory -= requiredMemory
	if aliveNodes[nodeIndex].zone != "" && serviceName != "" {
		if serviceZoneCounts[serviceName] == nil {
			serviceZoneCounts[serviceName] = make(map[string]int)
		}
		serviceZoneCounts[serviceName][aliveNodes[nodeIndex].zone]++
	}
}

// candidateNode represents a node that is eligible for instance placement,
// carrying the remaining resource capacity after accounting for existing
// placements.
type candidateNode struct {
	// id is the unique identifier of the node (e.g. "node-1").
	id string
	// availCPU is the remaining CPU capacity in millicores after subtracting
	// resources consumed by already-placed instances.
	availCPU int64
	// availMemory is the remaining memory capacity in MiB after subtracting
	// resources consumed by already-placed instances.
	availMemory int64
	// architecture is the CPU architecture of the node (e.g. "amd64", "arm64").
	architecture string
	// zone is the availability zone the node resides in.
	zone string
	// labels holds key-value pairs assigned to the node for placement matching.
	labels map[string]string
	// restrictions holds labels that prevent scheduling unless the service accepts them.
	restrictions map[string]string
}

// selectLeastLoadedNode picks the alive node with sufficient resources and the
// lowest current instance count (load). Uses a min-heap for O(log n) selection
// instead of linear scan.
func selectLeastLoadedNode(alive []candidateNode, load map[string]int, reqCPU, reqMemory int64) string {
	heapData, _ := buildNodeHeap(alive, load, nil, reqCPU, reqMemory)
	return selectFromHeap(&heapData)
}

// serviceResourceRequirements holds the CPU and memory a service requests per
// instance, from its effective request or else its desired one (M243 D4), in
// the units of the node capacity facts.
type serviceResourceRequirements struct {
	// cpu is the CPU requirement in millicores (e.g. 500 for 500m, 2000 for 2).
	cpu int64
	// memory is the memory requirement in whole MiB, rounded up (e.g. 512 for 512Mi).
	memory int64
}

// schedulerInstanceInfo captures the service affiliation and lifecycle state
// of an observed instance. It is used internally by the scheduler to decide
// which instances need placement.
type schedulerInstanceInfo struct {
	// service is the name of the service this instance belongs to.
	service string
	// state is the current lifecycle state (e.g. pending, running, failed).
	state types.InstanceState
	// startupProbeState is observed/instance/{id}/probe/startup; empty until
	// the first startup probe result (or when the service has none).
	startupProbeState types.StartupProbeState
	// stillStarting is true when the service declares a startup probe and this
	// instance has not recorded a succeeded result yet.
	stillStarting bool
}

// schedulerNodeInfo captures the identity, health state, and available resource
// capacity of an observed node. It is used internally by the scheduler to
// filter alive nodes and compute resource fit.
type schedulerNodeInfo struct {
	// id is the unique identifier of this node.
	id string
	// state is the node's health state (e.g. alive, unreachable).
	state types.NodeState
	// availCPU is the total available CPU in millicores as reported by the node.
	availCPU int64
	// availMemory is the total available memory in MiB as reported by the node.
	availMemory int64
	// architecture is the CPU architecture of this node (e.g. "amd64", "arm64").
	architecture string
	// zone is the availability zone this node resides in.
	zone string
	// labels holds key-value pairs assigned to the node for placement matching.
	labels map[string]string
	// restrictions holds labels that prevent scheduling unless the service accepts them.
	restrictions map[string]string
}

// extractInstanceInfoFromFacts returns each instance's service and lifecycle
// state from the observed facts; derived/instance/{id}/controller_stopped=true
// makes it stopped, so a surplus or replaced instance is never placed and holds
// no slot, load, resources or spread (M241 2i.2).
func extractInstanceInfoFromFacts(facts []store.Fact) map[string]*schedulerInstanceInfo {
	instances := make(map[string]*schedulerInstanceInfo)
	for _, fact := range store.FactsWithPrefix(facts, types.ScanObservedInstances) {
		relativePath := strings.TrimPrefix(fact.Key, types.ScanObservedInstances)
		parts := strings.SplitN(relativePath, "/", 2)
		if len(parts) != 2 {
			continue
		}
		instanceID := parts[0]
		if instances[instanceID] == nil {
			instances[instanceID] = &schedulerInstanceInfo{}
		}
		switch parts[1] {
		case "service":
			instances[instanceID].service = string(fact.Value)
		case "state":
			instances[instanceID].state = types.InstanceState(fact.Value)
		case startupProbeStateKeySuffix:
			instances[instanceID].startupProbeState = types.StartupProbeState(fact.Value)
		}
	}
	for _, fact := range store.FactsWithPrefix(facts, types.ScanDerivedInstances) {
		instanceID, isStopMarker := strings.CutSuffix(strings.TrimPrefix(fact.Key, types.ScanDerivedInstances), "/controller_stopped")
		if instanceInfo := instances[instanceID]; isStopMarker && instanceInfo != nil && string(fact.Value) == "true" {
			instanceInfo.state = types.InstanceStopped
		}
	}
	return instances
}

// extractNodeInfoFromFacts parses the flat list of store facts and returns a
// map of node ID to schedulerNodeInfo, extracting each node's state and
// available CPU/memory from the observed-nodes key prefix. Uses pointer values
// to avoid copying the struct back into the map on every fact iteration.
func extractNodeInfoFromFacts(facts []store.Fact) map[string]*schedulerNodeInfo {
	nodes := make(map[string]*schedulerNodeInfo)
	for _, fact := range store.FactsWithPrefix(facts, types.ScanObservedNodes) {
		relativePath := strings.TrimPrefix(fact.Key, types.ScanObservedNodes)
		parts := strings.SplitN(relativePath, "/", 2)
		if len(parts) == 0 {
			continue
		}
		nodeID := parts[0]
		node := nodes[nodeID]
		if node == nil {
			node = &schedulerNodeInfo{id: nodeID}
			nodes[nodeID] = node
		}
		if len(parts) == 2 {
			fieldValue := string(fact.Value)
			switch {
			case parts[1] == "state":
				node.state = types.NodeState(fieldValue)
			case parts[1] == "available/cpu":
				parsedCPU, parseError := strconv.ParseInt(fieldValue, 10, 64)
				if parseError != nil {
					logging.Default().Warn("corrupt node available/cpu fact", "node", nodeID, "value", fieldValue)
					continue
				}
				node.availCPU = parsedCPU
			case parts[1] == "available/memory":
				parsedMemory, parseError := strconv.ParseInt(fieldValue, 10, 64)
				if parseError != nil {
					logging.Default().Warn("corrupt node available/memory fact", "node", nodeID, "value", fieldValue)
					continue
				}
				node.availMemory = parsedMemory
			case parts[1] == "architecture":
				node.architecture = fieldValue
			case parts[1] == "zone":
				node.zone = fieldValue
			case strings.HasPrefix(parts[1], "label/"):
				labelName := strings.TrimPrefix(parts[1], "label/")
				if node.labels == nil {
					node.labels = make(map[string]string)
				}
				node.labels[labelName] = fieldValue
			case strings.HasPrefix(parts[1], "restrict/"):
				restrictLabel := strings.TrimPrefix(parts[1], "restrict/")
				if node.restrictions == nil {
					node.restrictions = make(map[string]string)
				}
				node.restrictions[restrictLabel] = fieldValue
			}
		}
	}
	return nodes
}

// extractPlacementsFromFacts parses the flat list of store facts and returns a
// map of instance ID to the node ID where it is currently placed, using the
// placements key prefix.
func extractPlacementsFromFacts(facts []store.Fact) map[string]string {
	placements := make(map[string]string)
	for _, fact := range store.FactsWithPrefix(facts, types.ScanPlacements) {
		relativePath := strings.TrimPrefix(fact.Key, types.ScanPlacements)
		if relativePath != "" && !strings.Contains(relativePath, "/") {
			placements[relativePath] = string(fact.Value)
		}
	}
	return placements
}

// servicePlacementConstraint holds parsed placement constraints for a service.
type servicePlacementConstraint struct {
	// mode is the placement mode: "" (default) or "per-node" (one instance per alive node).
	mode types.PlacementMode
	// architecture is the required CPU architecture (empty means any).
	architecture string
	// zonePolicy is "spread" for zone-aware distribution, or a specific zone name.
	zonePolicy string
	// zoneMaxSkew is the maximum allowed difference between zone counts (default 0 means use 1).
	zoneMaxSkew int
	// require holds hard node label requirements — the node must have each label with the specified value.
	require map[string]string
	// prefer holds soft node label preferences — matching nodes get a scoring bonus.
	prefer map[string]string
	// accept holds node restriction labels this service tolerates — allowing placement on restricted nodes.
	accept map[string]bool
	// colocate holds service names this service prefers to be placed alongside (soft hint).
	colocate []string
	// separate holds service names this service prefers to be placed away from (soft hint).
	separate []string
	// rebalance is the opt-in that lets the rebalancer move running instances.
	rebalance bool
	// volumeHomeNodes holds the home nodes of node-local volumes the service
	// mounts (Flow 26). Hard: the instance may run only on a node that is the
	// home of every such volume, so two different home nodes allow none.
	volumeHomeNodes map[string]bool
}

// extractPlacementConstraints parses placement constraint facts per service.
func extractPlacementConstraints(facts []store.Fact) map[string]*servicePlacementConstraint {
	constraints := make(map[string]*servicePlacementConstraint)
	for _, fact := range store.FactsWithPrefix(facts, types.ScanDesiredServices) {
		serviceName, suffix, hasField := splitDesiredServiceFieldKey(fact.Key)
		if !hasField {
			continue
		}

		if constraints[serviceName] == nil {
			constraints[serviceName] = &servicePlacementConstraint{}
		}
		constraint := constraints[serviceName]
		switch {
		case suffix == "placement/mode":
			constraint.mode = types.PlacementMode(fact.Value)
		case suffix == "placement/rebalance":
			constraint.rebalance = string(fact.Value) == "true"
		case suffix == "placement/architecture":
			constraint.architecture = string(fact.Value)
		case suffix == "placement/zone":
			constraint.zonePolicy = string(fact.Value)
		case suffix == "placement/zone/maxSkew":
			parsedMaxSkew, parseErr := strconv.Atoi(string(fact.Value))
			if parseErr == nil && parsedMaxSkew >= 1 {
				constraint.zoneMaxSkew = parsedMaxSkew
			}
		case strings.HasPrefix(suffix, "placement/require/"):
			labelName := strings.TrimPrefix(suffix, "placement/require/")
			if constraint.require == nil {
				constraint.require = make(map[string]string)
			}
			constraint.require[labelName] = string(fact.Value)
		case strings.HasPrefix(suffix, "placement/prefer/"):
			labelName := strings.TrimPrefix(suffix, "placement/prefer/")
			if constraint.prefer == nil {
				constraint.prefer = make(map[string]string)
			}
			constraint.prefer[labelName] = string(fact.Value)
		case strings.HasPrefix(suffix, "placement/accept/"):
			labelName := strings.TrimPrefix(suffix, "placement/accept/")
			if constraint.accept == nil {
				constraint.accept = make(map[string]bool)
			}
			constraint.accept[labelName] = true
		case strings.HasPrefix(suffix, "placement/colocate/"):
			targetService := strings.TrimPrefix(suffix, "placement/colocate/")
			constraint.colocate = append(constraint.colocate, targetService)
		case strings.HasPrefix(suffix, "placement/separate/"):
			targetService := strings.TrimPrefix(suffix, "placement/separate/")
			constraint.separate = append(constraint.separate, targetService)
		}
	}
	return constraints
}

// filterOutNodesAlreadyHostingService removes candidate nodes hosting a placed,
// not stopped instance of the service (per-node: one instance per node). A
// stopped one keeps its placement until GC, which waits for its replacement, so
// counting it would block a per-node rollout (M241 2e.2).
func filterOutNodesAlreadyHostingService(
	candidates []candidateNode,
	serviceName string,
	placements map[string]string,
	instances map[string]*schedulerInstanceInfo,
) []candidateNode {
	occupiedNodes := make(map[string]bool)
	for instanceID, nodeID := range placements {
		instanceInfo := instances[instanceID]
		if instanceInfo != nil && instanceInfo.service == serviceName && instanceInfo.state != types.InstanceStopped {
			occupiedNodes[nodeID] = true
		}
	}
	var filtered []candidateNode
	for _, candidate := range candidates {
		if !occupiedNodes[candidate.id] {
			filtered = append(filtered, candidate)
		}
	}
	return filtered
}

// filterByConstraints returns only the candidate nodes that satisfy the
// placement constraints for the given service. This enforces architecture,
// zone, require (hard label match), and restrict/accept (node restriction
// tolerance) constraints.
func filterByConstraints(candidates []candidateNode, serviceName string, constraints map[string]*servicePlacementConstraint) []candidateNode {
	constraint := constraints[serviceName]
	if constraint == nil {
		return filterByRestrictions(candidates, nil)
	}
	if len(constraint.volumeHomeNodes) > 0 {
		candidates = filterByVolumeHomeNodes(candidates, constraint.volumeHomeNodes)
		if len(candidates) == 0 {
			return nil
		}
	}

	var filtered []candidateNode
	for _, candidate := range candidates {
		if constraint.architecture != "" && candidate.architecture != "" && candidate.architecture != constraint.architecture {
			continue
		}
		if constraint.zonePolicy != "" && constraint.zonePolicy != "spread" && candidate.zone != "" && candidate.zone != constraint.zonePolicy {
			continue
		}
		if !satisfiesRequireLabels(candidate, constraint.require) {
			continue
		}
		if !toleratesRestrictions(candidate, constraint.accept) {
			continue
		}
		filtered = append(filtered, candidate)
	}

	if len(filtered) == 0 {
		return candidates
	}
	return filtered
}

// volumeFactSuffixes are the observed/volume/{name}/ keys the placement pin reads.
const (
	volumeHomeNodeKeySuffix        = "home_node"
	volumeNodeKeySuffix            = "node"
	volumeMigrationSourceKeySuffix = "migration_source"
	volumeLocalityKeySuffix        = "locality"
	volumeAccessKeySuffix          = "access"
)

// volumePlacementFacts are the facts of one observed volume that decide where its instances may run.
type volumePlacementFacts struct {
	homeNode        string               // homeNode is the recorded home node; empty when none.
	attachmentNode  string               // attachmentNode is the node the volume was last recorded attached to.
	migrationSource string               // migrationSource is the node the volume was force-detached from.
	locality        types.VolumeLocality // locality is the recorded locality; empty = written before M320, counts as node-local.
	shared          bool                 // shared is true for ReadWriteMany volumes.
}

// pinnedNode returns the node that holds the volume's data and so the only node
// its instances may run on: the home node, else for an exclusive volume that is not
// on the network the data node of types.VolumeDataNode (M320 decision 6). Empty
// when the volume is not pinned.
func (volumeFacts volumePlacementFacts) pinnedNode() string {
	if volumeFacts.homeNode != "" {
		return volumeFacts.homeNode
	}
	if volumeFacts.shared || types.IsNetworkLocality(volumeFacts.locality) {
		return ""
	}
	return types.VolumeDataNode("", volumeFacts.attachmentNode, volumeFacts.migrationSource)
}

// collectVolumePlacementFacts reads the placement-relevant facts of every observed volume.
func collectVolumePlacementFacts(facts []store.Fact) map[string]*volumePlacementFacts {
	volumes := make(map[string]*volumePlacementFacts)
	for _, fact := range store.FactsWithPrefix(facts, types.ScanObservedVolumes) {
		parts := strings.SplitN(strings.TrimPrefix(fact.Key, types.ScanObservedVolumes), "/", 2)
		if len(parts) != 2 {
			continue
		}
		volumeFacts := volumes[parts[0]]
		if volumeFacts == nil {
			volumeFacts = &volumePlacementFacts{}
			volumes[parts[0]] = volumeFacts
		}
		switch parts[1] {
		case volumeHomeNodeKeySuffix:
			volumeFacts.homeNode = string(fact.Value)
		case volumeNodeKeySuffix:
			volumeFacts.attachmentNode = string(fact.Value)
		case volumeMigrationSourceKeySuffix:
			volumeFacts.migrationSource = string(fact.Value)
		case volumeLocalityKeySuffix:
			volumeFacts.locality = types.VolumeLocality(fact.Value)
		case volumeAccessKeySuffix:
			volumeFacts.shared = types.VolumeAccessMode(fact.Value) == types.VolumeAccessShared
		}
	}
	return volumes
}

// applyVolumeHomeNodeConstraints adds the node that holds the data of every
// node-local volume a service mounts to that service's placement constraint,
// creating the constraint when needed (Flow 26). The node is the recorded home
// node, else the volume's attachment node or migration source (M320).
func applyVolumeHomeNodeConstraints(constraints map[string]*servicePlacementConstraint, facts []store.Fact) {
	volumes := collectVolumePlacementFacts(facts)
	if len(volumes) == 0 {
		return
	}
	for _, fact := range store.FactsWithPrefix(facts, types.ScanDesiredServices) {
		serviceName, volumeName, mountsVolume := splitServiceVolumeKey(fact.Key)
		if !mountsVolume || volumes[volumeName] == nil {
			continue
		}
		homeNode := volumes[volumeName].pinnedNode()
		if homeNode == "" {
			continue
		}
		constraint := constraints[serviceName]
		if constraint == nil {
			constraint = &servicePlacementConstraint{}
			constraints[serviceName] = constraint
		}
		if constraint.volumeHomeNodes == nil {
			constraint.volumeHomeNodes = make(map[string]bool)
		}
		constraint.volumeHomeNodes[homeNode] = true
	}
}

// isHomeOfAllVolumes reports whether nodeID is the home node of every
// node-local volume; false when the volumes have different home nodes.
func isHomeOfAllVolumes(nodeID string, volumeHomeNodes map[string]bool) bool {
	return len(volumeHomeNodes) == 1 && volumeHomeNodes[nodeID]
}

// filterByVolumeHomeNodes keeps only candidates that are the home node of
// every node-local volume the service mounts.
func filterByVolumeHomeNodes(candidates []candidateNode, volumeHomeNodes map[string]bool) []candidateNode {
	var filtered []candidateNode
	for _, candidate := range candidates {
		if isHomeOfAllVolumes(candidate.id, volumeHomeNodes) {
			filtered = append(filtered, candidate)
		}
	}
	return filtered
}

// collectGroupVolumeHomeNodes returns the union of volume home nodes over the
// services of a group's instances.
func collectGroupVolumeHomeNodes(instanceIDs []string, state *placementState) map[string]bool {
	groupHomeNodes := make(map[string]bool)
	for _, instanceID := range instanceIDs {
		instanceInfo := state.instances[instanceID]
		if instanceInfo == nil {
			continue
		}
		if constraint := state.placementConstraints[instanceInfo.service]; constraint != nil {
			for homeNode := range constraint.volumeHomeNodes {
				groupHomeNodes[homeNode] = true
			}
		}
	}
	return groupHomeNodes
}

// selectGroupVolumeHomeNode returns the single home node of a group's volumes
// when it is alive, or "" when it is down or the volumes disagree.
func selectGroupVolumeHomeNode(groupHomeNodes map[string]bool, state *placementState) string {
	for homeNode := range groupHomeNodes {
		if _, isAlive := state.nodeIndexMap[homeNode]; isAlive && isHomeOfAllVolumes(homeNode, groupHomeNodes) {
			return homeNode
		}
	}
	return ""
}

// satisfiesRequireLabels checks whether a candidate node has all the required
// label key-value pairs. Returns true if all requirements are met.
func satisfiesRequireLabels(candidate candidateNode, requireLabels map[string]string) bool {
	for label, requiredValue := range requireLabels {
		nodeValue, hasLabel := candidate.labels[label]
		if !hasLabel || nodeValue != requiredValue {
			return false
		}
	}
	return true
}

// toleratesRestrictions checks whether a service accepts all restrictions on a
// candidate node. A node with restrictions can only host services that explicitly
// accept each restriction label. Returns true if the node has no restrictions
// or if the service accepts all of them.
func toleratesRestrictions(candidate candidateNode, acceptLabels map[string]bool) bool {
	for restrictLabel := range candidate.restrictions {
		if !acceptLabels[restrictLabel] {
			return false
		}
	}
	return true
}

// filterByRestrictions removes restricted nodes from candidates when the service
// has no accept declarations. Used when there are no placement constraints at all.
func filterByRestrictions(candidates []candidateNode, acceptLabels map[string]bool) []candidateNode {
	var filtered []candidateNode
	for _, candidate := range candidates {
		if toleratesRestrictions(candidate, acceptLabels) {
			filtered = append(filtered, candidate)
		}
	}
	if len(filtered) == 0 {
		return candidates
	}
	return filtered
}

// rankByPreferences reorders candidates so that nodes matching more prefer
// labels appear first. Among nodes with equal preference scores, the original
// order (which feeds into least-loaded selection) is preserved. This is a soft
// constraint — non-matching nodes remain eligible, they just rank lower.
func rankByPreferences(candidates []candidateNode, preferLabels map[string]string) []candidateNode {
	type scoredCandidate struct {
		candidate     candidateNode
		preferScore   int
		originalIndex int
	}

	scored := make([]scoredCandidate, len(candidates))
	for index, candidate := range candidates {
		preferScore := 0
		for label, preferredValue := range preferLabels {
			if candidate.labels[label] == preferredValue {
				preferScore++
			}
		}
		scored[index] = scoredCandidate{
			candidate:     candidate,
			preferScore:   preferScore,
			originalIndex: index,
		}
	}

	sort.SliceStable(scored, func(i, j int) bool {
		return scored[i].preferScore > scored[j].preferScore
	})

	reordered := make([]candidateNode, len(candidates))
	for index, entry := range scored {
		reordered[index] = entry.candidate
	}
	return reordered
}

// buildNodeServicesMap returns a map from node ID to the set of service names
// with running or pending instances on that node.
func buildNodeServicesMap(placements map[string]string, instances map[string]*schedulerInstanceInfo) map[string]map[string]bool {
	nodeServices := make(map[string]map[string]bool)
	for instanceID, nodeID := range placements {
		instanceInfo := instances[instanceID]
		if instanceInfo == nil {
			continue
		}
		if instanceInfo.state != types.InstanceRunning && instanceInfo.state != types.InstancePending && instanceInfo.state != types.InstanceCrashLoopBackoff {
			continue
		}
		if nodeServices[nodeID] == nil {
			nodeServices[nodeID] = make(map[string]bool)
		}
		nodeServices[nodeID][instanceInfo.service] = true
	}
	return nodeServices
}

// rankByAffinityHints reorders candidates so that nodes satisfying colocate
// hints rank higher and nodes violating separate hints rank lower. This is a
// soft constraint — all candidates survive, only the order changes. The score
// per node is: +1 per colocate target present, -1 per separate target present.
func rankByAffinityHints(candidates []candidateNode, colocateTargets, separateTargets []string, nodeServicesMap map[string]map[string]bool) []candidateNode {
	if len(colocateTargets) == 0 && len(separateTargets) == 0 {
		return candidates
	}

	type scoredCandidate struct {
		candidate     candidateNode
		affinityScore int
		originalIndex int
	}

	scored := make([]scoredCandidate, len(candidates))
	for index, candidate := range candidates {
		affinityScore := 0
		nodeServices := nodeServicesMap[candidate.id]
		for _, targetService := range colocateTargets {
			if nodeServices[targetService] {
				affinityScore++
			}
		}
		for _, targetService := range separateTargets {
			if nodeServices[targetService] {
				affinityScore--
			}
		}
		scored[index] = scoredCandidate{
			candidate:     candidate,
			affinityScore: affinityScore,
			originalIndex: index,
		}
	}

	sort.SliceStable(scored, func(i, j int) bool {
		return scored[i].affinityScore > scored[j].affinityScore
	})

	reordered := make([]candidateNode, len(candidates))
	for index, entry := range scored {
		reordered[index] = entry.candidate
	}
	return reordered
}

// extractServiceGroupMemberships parses desired/group/ facts and returns a map
// from service name to the group name it belongs to. A service can only belong
// to one group.
func extractServiceGroupMemberships(facts []store.Fact) map[string]string {
	serviceToGroup := make(map[string]string)
	for _, fact := range store.FactsWithPrefix(facts, types.ScanDesiredGroups) {
		relativePath := strings.TrimPrefix(fact.Key, types.ScanDesiredGroups)
		// relativePath = "{groupName}/process/{serviceName}"
		parts := strings.SplitN(relativePath, "/", 3)
		if len(parts) != 3 || parts[1] != "process" {
			continue
		}
		groupName := parts[0]
		serviceName := parts[2]
		serviceToGroup[serviceName] = groupName
	}
	return serviceToGroup
}

// partitionUnplacedByGroup splits unplaced instance IDs into two collections:
// grouped (keyed by group name) and ungrouped (plain list). Deterministic
// ordering is preserved within each group.
func partitionUnplacedByGroup(
	unplaced []string,
	instances map[string]*schedulerInstanceInfo,
	serviceToGroup map[string]string,
) (map[string][]string, []string) {
	groupedUnplaced := make(map[string][]string)
	var ungroupedUnplaced []string
	for _, instanceID := range unplaced {
		instanceInfo := instances[instanceID]
		if instanceInfo == nil {
			ungroupedUnplaced = append(ungroupedUnplaced, instanceID)
			continue
		}
		groupName, inGroup := serviceToGroup[instanceInfo.service]
		if inGroup {
			groupedUnplaced[groupName] = append(groupedUnplaced[groupName], instanceID)
		} else {
			ungroupedUnplaced = append(ungroupedUnplaced, instanceID)
		}
	}
	return groupedUnplaced, ungroupedUnplaced
}

// placeGroupedInstances co-schedules all instances belonging to the same service
// group onto the same node. If any group member is already placed, the remaining
// members join it. Otherwise the node with the most remaining resources that
// fits the combined group requirements is selected.
func placeGroupedInstances(
	groupedUnplaced map[string][]string,
	state *placementState,
) []controllers.Change {
	sortedGroupNames := make([]string, 0, len(groupedUnplaced))
	for groupName := range groupedUnplaced {
		sortedGroupNames = append(sortedGroupNames, groupName)
	}
	sort.Strings(sortedGroupNames)

	var changes []controllers.Change
	for _, groupName := range sortedGroupNames {
		instanceIDs := groupedUnplaced[groupName]
		groupChanges := placeOneGroup(groupName, instanceIDs, state)
		changes = append(changes, groupChanges...)
	}
	return changes
}

// placeOneGroup places all unplaced instances of a single service group onto
// the same node. It first checks if any group member is already placed and
// reuses that node; otherwise it picks the node that fits the combined resource
// requirements of all unplaced members.
func placeOneGroup(
	groupName string,
	instanceIDs []string,
	state *placementState,
) []controllers.Change {
	targetNode := findExistingGroupNode(groupName, state)
	groupHomeNodes := collectGroupVolumeHomeNodes(instanceIDs, state)

	if targetNode == "" && len(groupHomeNodes) > 0 {
		targetNode = selectGroupVolumeHomeNode(groupHomeNodes, state)
	}
	if targetNode == "" {
		totalCPU, totalMemory := computeGroupResourceTotal(instanceIDs, state)
		targetNode = selectLeastLoadedNode(state.alive, state.loadPerNode, totalCPU, totalMemory)
	}
	if targetNode == "" || (len(groupHomeNodes) > 0 && !isHomeOfAllVolumes(targetNode, groupHomeNodes)) {
		return nil
	}

	var changes []controllers.Change
	for _, instanceID := range instanceIDs {
		instanceInfo := state.instances[instanceID]
		_, reqCPU, reqMemory := resolveInstanceResourceNeeds(instanceInfo, state.serviceResources)
		state.loadPerNode[targetNode]++
		serviceName := ""
		if instanceInfo != nil {
			serviceName = instanceInfo.service
		}
		updateNodeResourcesAfterPlacement(state.alive, targetNode, reqCPU, reqMemory, serviceName, state.serviceZoneCounts, state.nodeIndexMap)
		groupID := "placement/" + instanceID
		changes = append(changes,
			controllers.Change{Type: store.OpPut, Key: types.KeyPlacementInstance(instanceID), Value: []byte(targetNode), Group: groupID},
			controllers.Change{Type: store.OpPut, Key: types.KeyPlacementNodeInstance(targetNode, instanceID), Value: []byte(""), Group: groupID},
		)
	}
	return changes
}

// findExistingGroupNode looks through already-placed instances to see if any
// instance whose service belongs to the given group is already placed on a node.
// Returns the node ID or empty string if no group member is placed yet. When
// multiple nodes host group members (split state), the first node in sorted
// order is returned for determinism.
func findExistingGroupNode(groupName string, state *placementState) string {
	var candidateNodeIDs []string
	for instanceID, nodeID := range state.placements {
		instanceInfo := state.instances[instanceID]
		if instanceInfo == nil {
			continue
		}
		if state.serviceToGroup[instanceInfo.service] == groupName {
			candidateNodeIDs = append(candidateNodeIDs, nodeID)
		}
	}
	if len(candidateNodeIDs) == 0 {
		return ""
	}
	sort.Strings(candidateNodeIDs)
	return candidateNodeIDs[0]
}

// computeGroupResourceTotal sums the CPU and memory requirements across all
// instances in a group, used for selecting a node with sufficient capacity.
func computeGroupResourceTotal(instanceIDs []string, state *placementState) (int64, int64) {
	var totalCPU, totalMemory int64
	for _, instanceID := range instanceIDs {
		instanceInfo := state.instances[instanceID]
		_, reqCPU, reqMemory := resolveInstanceResourceNeeds(instanceInfo, state.serviceResources)
		totalCPU += reqCPU
		totalMemory += reqMemory
	}
	return totalCPU, totalMemory
}
