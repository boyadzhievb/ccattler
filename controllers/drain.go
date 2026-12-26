// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"context"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// DrainController watches for nodes in the draining administrative state and gracefully
// evicts instances placed on those nodes. It rate-limits evictions to at most
// one instance per service per reconciliation cycle, preventing a thundering
// herd of replacements. When zero active instances remain on a draining node,
// it writes a drain-complete marker fact. Once a node is available again it removes them.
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
		types.ScanDesiredNodes, // which nodes are drained or disabled (M370)
		types.ScanPlacements,
		types.ScanObservedInstances,
		types.ScanDerivedInstances,
		types.ScanDesiredServices,
		types.ScanDerivedNodes,
	}
}

// Reconcile evicts from draining nodes, then removes the drain facts of the
// nodes that are available again: alive, not drained and not disabled (M368, M370).
func (drainController *DrainController) Reconcile(_ context.Context, facts []store.Fact) ([]Change, error) {
	availableNodeSet, drainingNodeSet := parseDrainNodeSets(facts)
	proposedChanges := drainController.evictFromDrainingNodes(facts, availableNodeSet, drainingNodeSet)
	removals := removeEndedDrainFacts(facts, availableNodeSet, MaxTransactionChanges-len(proposedChanges))
	return append(proposedChanges, removals...), nil
}

// evictFromDrainingNodes proposes this cycle's eviction marks and the
// drain-complete markers of the draining nodes without an active instance.
func (drainController *DrainController) evictFromDrainingNodes(facts []store.Fact, availableNodeSet, drainingNodeSet map[string]bool) []Change {
	if len(drainingNodeSet) == 0 {
		return nil
	}
	view := readDrainView(facts, availableNodeSet)
	drainCompleteMarkers := parseDrainCompleteMarkers(facts)

	var proposedChanges []Change

	for _, drainingNodeID := range sortedKeys(drainingNodeSet) {
		evictedPerService, activeCount := view.evictInstancesFromNode(drainingNodeID)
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

// drainView is what one cycle reads from the facts to choose its evictions.
type drainView struct {
	placements         map[string]string           // placements maps an instance to its node.
	states             map[string]string           // states maps an instance to its effective state.
	services           map[string]string           // services maps an instance to its service.
	budgets            map[string]disruptionBudget // budgets are the services' disruption budgets.
	desiredCounts      map[string]int              // desiredCounts are the services' desired instance counts.
	evicted            map[string]bool             // evicted are marked on a node that is not available (D5).
	marked             map[string]bool             // marked are named by any mark: not available (D6).
	availableByService map[string]int              // availableByService goes down as available ones are evicted.
}

// readDrainView reads the view and counts each service's available instances.
func readDrainView(facts []store.Fact, availableNodeSet map[string]bool) *drainView {
	view := &drainView{
		placements:         parsePlacements(facts),
		states:             parseInstanceStates(facts),
		services:           parseInstanceServices(facts),
		budgets:            parseDisruptionBudgets(facts),
		desiredCounts:      parseDesiredInstanceCounts(facts),
		evicted:            parseDrainEvictionMarkers(facts, availableNodeSet),
		marked:             parseDrainEvictionMarkers(facts, nil),
		availableByService: make(map[string]int),
	}
	for instanceID := range view.states {
		if view.isAvailable(instanceID) {
			view.availableByService[view.services[instanceID]]++
		}
	}
	return view
}

// isRunning reports whether the instance's effective state is running.
func (view *drainView) isRunning(instanceID string) bool {
	return types.InstanceState(view.states[instanceID]) == types.InstanceRunning
}

// isAvailable reports whether the instance counts for a budget: running, and no
// mark names it, as its agent may be stopping a marked one (M368 D6).
func (view *drainView) isAvailable(instanceID string) bool {
	return view.isRunning(instanceID) && !view.marked[instanceID]
}

// removeEndedDrainFacts deletes, in key order and at most room of them, the facts
// below derived/node/{node}/drain/ of available nodes (M368). The mark of an instance
// running on that node stays until it stopped: it may still be stopping (D8).
func removeEndedDrainFacts(facts []store.Fact, availableNodeSet map[string]bool, room int) []Change {
	var removals []Change
	instancePlacementNode, instanceStates := parsePlacements(facts), parseInstanceStates(facts)
	for _, factEntry := range store.FactsWithPrefix(facts, types.ScanDerivedNodes) {
		if len(removals) >= room {
			break
		}
		nodeID, suffix, hasSuffix := splitEntityFactKeyAtFirstSlash(factEntry.Key, types.ScanDerivedNodes)
		if hasSuffix && availableNodeSet[nodeID] && strings.HasPrefix(suffix, "drain/") {
			instanceID, isMark := strings.CutPrefix(suffix, "drain/evict/")
			if isMark && instancePlacementNode[instanceID] == nodeID &&
				types.InstanceState(instanceStates[instanceID]) == types.InstanceRunning {
				continue
			}
			removals = append(removals, Change{Type: store.OpDelete, Key: factEntry.Key})
		}
	}
	return removals
}

// evictInstancesFromNode marks at most one active instance per service on the
// draining node; a running one only within its budget. It returns the marks and
// how many active instances without a mark are on the node.
func (view *drainView) evictInstancesFromNode(drainingNodeID string) ([]Change, int) {
	activeInstancesByService := make(map[string][]string)
	totalActiveCount := 0
	for _, instanceID := range sortedKeys(view.placements) {
		if view.placements[instanceID] != drainingNodeID || view.evicted[instanceID] ||
			!isActiveInstanceState(types.InstanceState(view.states[instanceID])) {
			continue
		}
		totalActiveCount++
		serviceName := view.services[instanceID]
		activeInstancesByService[serviceName] = append(activeInstancesByService[serviceName], instanceID)
	}

	// Markers go to derived/, not observed/, to not race the agent's state writes.
	var evictionChanges []Change
	for _, serviceName := range sortedKeys(activeInstancesByService) {
		instanceID := view.chooseEviction(activeInstancesByService[serviceName])
		if view.isRunning(instanceID) && !canEvictUnderDisruptionBudget(serviceName, view.budgets, view.desiredCounts, view.availableByService) {
			logging.Default().Info("drain eviction blocked by disruption budget",
				"node", drainingNodeID, "service", serviceName,
				"instance", instanceID)
			continue
		}
		logging.Default().Info("evicting instance from draining node",
			"node", drainingNodeID, "instance", instanceID,
			"service", serviceName)
		evictionChanges = append(evictionChanges, Change{
			Type:  store.OpPut,
			Key:   types.KeyDerivedNodeDrainEvict(drainingNodeID, instanceID),
			Value: []byte("true"),
		})
		if view.isAvailable(instanceID) {
			view.availableByService[serviceName]--
		}
	}

	return evictionChanges, totalActiveCount
}

// chooseEviction returns the first instance that does not run, which needs no
// budget, else the first one. The IDs are sorted and not empty.
func (view *drainView) chooseEviction(instanceIDs []string) string {
	notRunning := slices.IndexFunc(instanceIDs, func(instanceID string) bool { return !view.isRunning(instanceID) })
	return instanceIDs[max(notRunning, 0)]
}

// parseDrainNodeSets returns the nodes that may get instances, whose drain facts
// have ended, and the nodes the administrator drains, whether they report or not.
func parseDrainNodeSets(facts []store.Fact) (map[string]bool, map[string]bool) {
	availableNodes, drainingNodes := make(map[string]bool), make(map[string]bool)
	for nodeID, availability := range types.ParseNodeAvailability(facts) {
		if availability.MayGetInstances() {
			availableNodes[nodeID] = true
		}
		if availability.HasAdministrativeState && availability.AdministrativeState == types.NodeAdministrativeDraining {
			drainingNodes[nodeID] = true
		}
	}
	return availableNodes, drainingNodes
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
	availableCountByService map[string]int,
) bool {
	budget, hasBudget := disruptionBudgets[serviceName]
	if !hasBudget {
		return true
	}
	availableCount := availableCountByService[serviceName]
	if budget.minAvailable > 0 {
		return availableCount-1 >= budget.minAvailable
	}
	if budget.maxUnavailable > 0 {
		desiredCount := desiredInstanceCounts[serviceName]
		if desiredCount == 0 {
			return true
		}
		currentlyUnavailable := desiredCount - availableCount
		return currentlyUnavailable+1 <= budget.maxUnavailable
	}
	return true
}

// parseDrainEvictionMarkers returns the instance IDs marked on a node outside
// ignoredNodes. Alive nodes are ignored for eviction and completion: their marks
// are being removed and must not hide an instance that drains elsewhere (D5).
func parseDrainEvictionMarkers(facts []store.Fact, ignoredNodes map[string]bool) map[string]bool {
	evictedInstances := make(map[string]bool)
	for _, factEntry := range store.FactsWithPrefix(facts, types.ScanDerivedNodes) {
		relativePath := strings.TrimPrefix(factEntry.Key, types.ScanDerivedNodes)
		pathParts := strings.SplitN(relativePath, "/", 4)
		if len(pathParts) == 4 && !ignoredNodes[pathParts[0]] && pathParts[1] == "drain" && pathParts[2] == "evict" {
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
