// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"context"
	"sort"
	"strconv"
	"strings"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// DrainController watches for nodes in the NodeDraining state and gracefully
// evicts instances placed on those nodes. It rate-limits evictions to at most
// one instance per service per reconciliation cycle, preventing a thundering
// herd of replacements. When zero active instances remain on a draining node,
// it writes a drain-complete marker fact. Once a node is alive it removes them.
type DrainController struct{}

// NewDrainController returns a DrainController ready for use with the
// controller runner.
func NewDrainController() *DrainController {
	return &DrainController{}
}

// Name returns "drain", identifying this controller in logs and runner
// bookkeeping.
func (drainController *DrainController) Name() string { return "drain" }

// Watch returns the fact prefixes this controller needs: observed node states,
// scheduler placements, observed instance states, desired services, and
// derived node drain metadata.
func (drainController *DrainController) Watch() []string {
	return []string{
		types.ScanObservedNodes,
		types.ScanPlacements,
		types.ScanObservedInstances,
		types.ScanDerivedInstances,
		types.ScanDesiredServices,
		types.ScanDerivedNodes,
	}
}

// Reconcile evicts from draining nodes, then removes the drain facts of alive
// nodes (M368) with what the evictions left of the transaction's room.
func (drainController *DrainController) Reconcile(_ context.Context, facts []store.Fact) ([]Change, error) {
	aliveNodeSet := parseNodesInState(facts, types.NodeAlive)
	proposedChanges := drainController.evictFromDrainingNodes(facts, aliveNodeSet)
	removals := removeEndedDrainFacts(facts, aliveNodeSet, MaxTransactionChanges-len(proposedChanges))
	return append(proposedChanges, removals...), nil
}

// evictFromDrainingNodes proposes this cycle's eviction marks and the
// drain-complete markers of the draining nodes without an active instance.
func (drainController *DrainController) evictFromDrainingNodes(facts []store.Fact, aliveNodeSet map[string]bool) []Change {
	drainingNodeSet := parseNodesInState(facts, types.NodeDraining)
	if len(drainingNodeSet) == 0 {
		return nil
	}
	instancePlacementNode := parsePlacements(facts)
	instanceStates := parseInstanceStates(facts)
	instanceServices := parseInstanceServices(facts)
	drainCompleteMarkers := parseDrainCompleteMarkers(facts)
	disruptionBudgets := parseDisruptionBudgets(facts)
	desiredInstanceCounts := parseDesiredInstanceCounts(facts)
	existingEvictions := parseDrainEvictionMarkers(facts, aliveNodeSet)
	globalActiveCountByService := countGlobalActiveInstancesByService(instanceStates, instanceServices, existingEvictions)

	var proposedChanges []Change

	for _, drainingNodeID := range sortedKeys(drainingNodeSet) {
		evictedPerService, activeCount := drainController.evictInstancesFromNode(
			drainingNodeID, instancePlacementNode, instanceStates,
			instanceServices, disruptionBudgets, desiredInstanceCounts,
			globalActiveCountByService, existingEvictions,
		)
		proposedChanges = append(proposedChanges, evictedPerService...)

		if activeCount == 0 && !drainCompleteMarkers[drainingNodeID] {
			logging.Default().Info("node drain complete, all instances evicted",
				"node", drainingNodeID)
			proposedChanges = append(proposedChanges, Change{
				Type:  store.OpPut,
				Key:   types.KeyDerivedNodeDrainComplete(drainingNodeID),
				Value: []byte("true"),
			})
		}
	}

	return proposedChanges
}

// removeEndedDrainFacts deletes, in key order and at most room of them, the facts
// below derived/node/{node}/drain/ of alive nodes: their drain is over (M368).
func removeEndedDrainFacts(facts []store.Fact, aliveNodeSet map[string]bool, room int) []Change {
	var removals []Change
	for _, factEntry := range store.FactsWithPrefix(facts, types.ScanDerivedNodes) {
		if len(removals) >= room {
			break
		}
		nodeID, suffix, hasSuffix := splitEntityFactKeyAtFirstSlash(factEntry.Key, types.ScanDerivedNodes)
		if hasSuffix && aliveNodeSet[nodeID] && strings.HasPrefix(suffix, "drain/") {
			removals = append(removals, Change{Type: store.OpDelete, Key: factEntry.Key})
		}
	}
	return removals
}

// evictInstancesFromNode finds all active instances on the given draining node
// and evicts at most one per service per call, respecting disruption budgets.
// It writes eviction markers to derived/ rather than observed/ to avoid racing
// with agent state writes. Returns the proposed changes and the count of
// non-evicted active instances that remain.
func (drainController *DrainController) evictInstancesFromNode(
	drainingNodeID string,
	instancePlacementNode map[string]string,
	instanceStates map[string]string,
	instanceServices map[string]string,
	disruptionBudgets map[string]disruptionBudget,
	desiredInstanceCounts map[string]int,
	globalActiveCountByService map[string]int,
	existingEvictions map[string]bool,
) ([]Change, int) {
	// Collect active instances on this node grouped by service, skipping
	// instances that already have eviction markers.
	activeInstancesByService := make(map[string][]string)
	totalActiveCount := 0

	sortedInstanceIDs := sortedKeys(instancePlacementNode)
	for _, instanceID := range sortedInstanceIDs {
		placedNodeID := instancePlacementNode[instanceID]
		if placedNodeID != drainingNodeID {
			continue
		}
		if existingEvictions[instanceID] {
			continue
		}
		instanceState := types.InstanceState(instanceStates[instanceID])
		if !isActiveInstanceState(instanceState) {
			continue
		}
		totalActiveCount++
		serviceName := instanceServices[instanceID]
		activeInstancesByService[serviceName] = append(activeInstancesByService[serviceName], instanceID)
	}

	// Evict at most one instance per service (rate-limiting), respecting
	// disruption budgets.
	var evictionChanges []Change
	sortedServiceNames := sortedKeys(activeInstancesByService)
	for _, serviceName := range sortedServiceNames {
		instanceIDs := activeInstancesByService[serviceName]
		if len(instanceIDs) == 0 {
			continue
		}
		if !canEvictUnderDisruptionBudget(serviceName, disruptionBudgets, desiredInstanceCounts, globalActiveCountByService) {
			logging.Default().Info("drain eviction blocked by disruption budget",
				"node", drainingNodeID, "service", serviceName,
				"instance", instanceIDs[0])
			continue
		}
		logging.Default().Info("evicting instance from draining node",
			"node", drainingNodeID, "instance", instanceIDs[0],
			"service", serviceName)
		evictionChanges = append(evictionChanges, Change{
			Type:  store.OpPut,
			Key:   types.KeyDerivedNodeDrainEvict(drainingNodeID, instanceIDs[0]),
			Value: []byte("true"),
		})
		globalActiveCountByService[serviceName]--
	}

	return evictionChanges, totalActiveCount
}

// parseNodesInState scans observed node facts and returns a set of the node IDs
// that are exactly in the given state.
func parseNodesInState(facts []store.Fact, state types.NodeState) map[string]bool {
	nodeSet := make(map[string]bool)
	for _, factEntry := range store.FactsWithPrefix(facts, types.ScanObservedNodes) {
		nodeID, suffix, hasSuffix := splitEntityFactKeyAtFirstSlash(factEntry.Key, types.ScanObservedNodes)
		if hasSuffix && suffix == "state" {
			if string(factEntry.Value) == string(state) {
				nodeSet[nodeID] = true
			}
		}
	}
	return nodeSet
}

// parseInstanceStates returns a map from instance ID to effective state string,
// merging observed state with derived markers.
func parseInstanceStates(facts []store.Fact) map[string]string {
	instanceFields := parseInstanceFieldsFromFacts(facts)
	statesByID := make(map[string]string, len(instanceFields))
	for instanceID, fields := range instanceFields {
		statesByID[instanceID] = string(effectiveInstanceState(fields))
	}
	return statesByID
}

// parseInstanceServices scans observed instance facts and returns a map from
// instance ID to the service name it belongs to.
func parseInstanceServices(facts []store.Fact) map[string]string {
	return collectStringValuesBySuffix(facts, types.ScanObservedInstances, "service")
}

// parseDrainCompleteMarkers scans derived node facts and returns a set of node
// IDs that have a drain-complete marker already written.
func parseDrainCompleteMarkers(facts []store.Fact) map[string]bool {
	completeMarkers := make(map[string]bool)
	for _, factEntry := range store.FactsWithPrefix(facts, types.ScanDerivedNodes) {
		relativePath := strings.TrimPrefix(factEntry.Key, types.ScanDerivedNodes)
		pathParts := strings.SplitN(relativePath, "/", 3)
		if len(pathParts) == 3 && pathParts[1] == "drain" && pathParts[2] == "complete" {
			completeMarkers[pathParts[0]] = true
		}
	}
	return completeMarkers
}

// disruptionBudget holds the parsed disruption budget for a single service.
// Only one of the two fields will be non-zero.
type disruptionBudget struct {
	minAvailable   int // minimum instances that must remain running
	maxUnavailable int // maximum instances that may be simultaneously unavailable
}

// parseDisruptionBudgets scans desired service facts and returns disruption
// budgets keyed by service name.
func parseDisruptionBudgets(facts []store.Fact) map[string]disruptionBudget {
	budgetsByService := make(map[string]disruptionBudget)
	for _, factEntry := range store.FactsWithPrefix(facts, types.ScanDesiredServices) {
		serviceName, suffix, hasSuffix := splitServiceFieldKey(factEntry.Key, types.ScanDesiredServices)
		if !hasSuffix {
			continue
		}
		budget := budgetsByService[serviceName]
		switch suffix {
		case "disruption/min_available":
			parsedMinAvailable, parseErr := strconv.Atoi(string(factEntry.Value))
			if parseErr != nil {
				logging.Default().Warn("corrupt disruption min_available fact", "service", serviceName, "value", string(factEntry.Value))
			}
			budget.minAvailable = parsedMinAvailable
		case "disruption/max_unavailable":
			parsedMaxUnavailable, parseErr := strconv.Atoi(string(factEntry.Value))
			if parseErr != nil {
				logging.Default().Warn("corrupt disruption max_unavailable fact", "service", serviceName, "value", string(factEntry.Value))
			}
			budget.maxUnavailable = parsedMaxUnavailable
		default:
			continue
		}
		budgetsByService[serviceName] = budget
	}
	return budgetsByService
}

// countGlobalActiveInstancesByService counts all active instances per service
// across all nodes in the cluster, using observed instance states and service
// membership. Instances with existing eviction markers are excluded since they
// are being drained and will be stopped by the agent.
func countGlobalActiveInstancesByService(
	instanceStates map[string]string,
	instanceServices map[string]string,
	evictedInstances map[string]bool,
) map[string]int {
	activeCountByService := make(map[string]int)
	for instanceID, stateValue := range instanceStates {
		if evictedInstances[instanceID] {
			continue
		}
		if isActiveInstanceState(types.InstanceState(stateValue)) {
			serviceName := instanceServices[instanceID]
			if serviceName != "" {
				activeCountByService[serviceName]++
			}
		}
	}
	return activeCountByService
}

// parseDesiredInstanceCounts scans desired service facts and returns the
// desired instance count for each service.
func parseDesiredInstanceCounts(facts []store.Fact) map[string]int {
	return collectServiceIntValuesByField(facts, types.ScanDesiredServices, "instances")
}

// canEvictUnderDisruptionBudget checks whether evicting one more instance of
// the given service is permitted by its disruption budget. If no budget is
// configured, eviction is always allowed.
func canEvictUnderDisruptionBudget(
	serviceName string,
	disruptionBudgets map[string]disruptionBudget,
	desiredInstanceCounts map[string]int,
	globalActiveCountByService map[string]int,
) bool {
	budget, hasBudget := disruptionBudgets[serviceName]
	if !hasBudget {
		return true
	}
	currentActiveCount := globalActiveCountByService[serviceName]
	if budget.minAvailable > 0 {
		return currentActiveCount-1 >= budget.minAvailable
	}
	if budget.maxUnavailable > 0 {
		desiredCount := desiredInstanceCounts[serviceName]
		if desiredCount == 0 {
			return true
		}
		currentlyUnavailable := desiredCount - currentActiveCount
		return currentlyUnavailable+1 <= budget.maxUnavailable
	}
	return true
}

// parseDrainEvictionMarkers scans derived node facts and returns a set of
// instance IDs marked for eviction. A mark of an alive node is being removed and
// does not count: it must not hide an instance that now drains elsewhere.
func parseDrainEvictionMarkers(facts []store.Fact, aliveNodeSet map[string]bool) map[string]bool {
	evictedInstances := make(map[string]bool)
	for _, factEntry := range store.FactsWithPrefix(facts, types.ScanDerivedNodes) {
		relativePath := strings.TrimPrefix(factEntry.Key, types.ScanDerivedNodes)
		pathParts := strings.SplitN(relativePath, "/", 4)
		if len(pathParts) == 4 && !aliveNodeSet[pathParts[0]] && pathParts[1] == "drain" && pathParts[2] == "evict" {
			evictedInstances[pathParts[3]] = true
		}
	}
	return evictedInstances
}

// sortedKeys returns the keys of a map[string]T sorted alphabetically. This
// ensures deterministic iteration order for controllers.
func sortedKeys[T any](inputMap map[string]T) []string {
	keys := make([]string, 0, len(inputMap))
	for key := range inputMap {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
