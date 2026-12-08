// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// gcResponseBody is the JSON response for POST /api/gc.
type gcResponseBody struct {
	Deleted     int      `json:"deleted"`
	InstanceIDs []string `json:"instance_ids"`
}

// handleGC processes POST /api/gc to manually garbage-collect stopped instance
// facts from the store. Returns the count and IDs of deleted instances.
func (apiServer *Server) handleGC(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		http.Error(responseWriter, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// GC deletes facts: cluster.admin only (M216; any authenticated user
	// could run it before, found in M214 run 1).
	if !apiServer.requireCapability(responseWriter, request, security.CapabilityClusterAdmin, security.ScopeCluster) {
		return
	}

	ctx := request.Context()
	deletedInstanceIDs, deleteError := apiServer.executeInstanceGarbageCollection(ctx)
	if deleteError != nil {
		http.Error(responseWriter, deleteError.Error(), http.StatusInternalServerError)
		return
	}

	responseWriter.Header().Set("Content-Type", "application/json")
	responseBody := gcResponseBody{
		Deleted:     len(deletedInstanceIDs),
		InstanceIDs: deletedInstanceIDs,
	}
	_ = json.NewEncoder(responseWriter).Encode(responseBody)
}

// executeInstanceGarbageCollection scans the store for stopped instances whose
// owning service is fully converged, then deletes all their facts. Returns the
// IDs of deleted instances.
func (apiServer *Server) executeInstanceGarbageCollection(ctx context.Context) ([]string, error) {
	observedFacts, observedError := apiServer.factStore.Scan(ctx, types.ScanObservedInstances)
	if observedError != nil {
		return nil, fmt.Errorf("scan observed instances: %w", observedError)
	}
	derivedFacts, derivedError := apiServer.factStore.Scan(ctx, types.ScanDerivedInstances)
	if derivedError != nil {
		return nil, fmt.Errorf("scan derived instances: %w", derivedError)
	}
	effectiveFacts, effectiveError := apiServer.factStore.Scan(ctx, types.ScanEffectiveServices)
	if effectiveError != nil {
		return nil, fmt.Errorf("scan effective services: %w", effectiveError)
	}
	placementFacts, placementError := apiServer.factStore.Scan(ctx, types.ScanPlacements)
	if placementError != nil {
		return nil, fmt.Errorf("scan placements: %w", placementError)
	}

	instanceFields := parseGCInstanceFields(observedFacts, derivedFacts)
	desiredCounts := parseGCEffectiveServiceCounts(effectiveFacts)
	placementMap := parseGCPlacementMap(placementFacts)

	runningCounts := make(map[string]int)
	serviceByInstance := make(map[string]string)
	stateByInstance := make(map[string]string)

	for instanceID, fields := range instanceFields {
		serviceName := fields["service"]
		serviceByInstance[instanceID] = serviceName
		effectiveState := gcEffectiveState(fields)
		stateByInstance[instanceID] = effectiveState
		if effectiveState == "running" {
			runningCounts[serviceName]++
		}
	}

	var deletedInstanceIDs []string
	sortedInstanceIDs := make([]string, 0, len(instanceFields))
	for instanceID := range instanceFields {
		sortedInstanceIDs = append(sortedInstanceIDs, instanceID)
	}
	sort.Strings(sortedInstanceIDs)

	for _, instanceID := range sortedInstanceIDs {
		state := stateByInstance[instanceID]
		if state != "stopped" && state != "failed" {
			continue
		}
		serviceName := serviceByInstance[instanceID]
		desiredCount := desiredCounts[serviceName]
		if runningCounts[serviceName] < desiredCount {
			continue
		}

		instanceKeys := collectInstanceFactKeys(instanceID, observedFacts, derivedFacts, placementFacts, placementMap)
		if apiServer.deleteInstanceFactsAtomically(ctx, instanceID, instanceKeys) {
			deletedInstanceIDs = append(deletedInstanceIDs, instanceID)
		}
	}

	return deletedInstanceIDs, nil
}

// deleteInstanceFactsAtomically deletes all of an instance's keys in one
// transaction guarded by every scanned key's revision (M296 D7, as the
// controller runner fences): a change since the scan, a refusal or an error
// leaves the instance whole, is logged, and returns false.
func (apiServer *Server) deleteInstanceFactsAtomically(ctx context.Context, instanceID string, instanceKeys gcInstanceKeys) bool {
	compares := make([]store.Compare, 0, len(instanceKeys.guardedFacts))
	deletes := make([]store.Op, 0, len(instanceKeys.guardedFacts)+len(instanceKeys.unguardedKeys))
	for _, scannedFact := range instanceKeys.guardedFacts {
		compares = append(compares, store.Compare{Key: scannedFact.Key, Revision: scannedFact.Revision})
		deletes = append(deletes, store.Op{Type: store.OpDelete, Key: scannedFact.Key})
	}
	for _, unguardedKey := range instanceKeys.unguardedKeys {
		deletes = append(deletes, store.Op{Type: store.OpDelete, Key: unguardedKey})
	}
	succeeded, transactionError := apiServer.factStore.Transaction(ctx, compares, deletes, nil)
	if transactionError != nil {
		logging.Default().Warn("gc: instance deletion failed", "instance", instanceID, "error", transactionError.Error())
		return false
	}
	if !succeeded {
		logging.Default().Info("gc: instance changed since the scan, skipped", "instance", instanceID)
	}
	return succeeded
}

// parseGCInstanceFields builds a map of instanceID → field → value from
// observed and derived instance facts.
func parseGCInstanceFields(observedFacts []store.Fact, derivedFacts []store.Fact) map[string]map[string]string {
	fields := make(map[string]map[string]string)
	for _, fact := range observedFacts {
		relativePath := strings.TrimPrefix(fact.Key, types.ScanObservedInstances)
		parts := strings.SplitN(relativePath, "/", 2)
		instanceID := parts[0]
		if fields[instanceID] == nil {
			fields[instanceID] = make(map[string]string)
		}
		if len(parts) == 2 {
			fields[instanceID][parts[1]] = string(fact.Value)
		}
	}
	for _, fact := range derivedFacts {
		relativePath := strings.TrimPrefix(fact.Key, types.ScanDerivedInstances)
		parts := strings.SplitN(relativePath, "/", 2)
		instanceID := parts[0]
		if fields[instanceID] == nil {
			fields[instanceID] = make(map[string]string)
		}
		if len(parts) == 2 {
			fields[instanceID][parts[1]] = string(fact.Value)
		}
	}
	return fields
}

// parseGCEffectiveServiceCounts extracts desired instance counts per service.
func parseGCEffectiveServiceCounts(facts []store.Fact) map[string]int {
	counts := make(map[string]int)
	for _, fact := range facts {
		if serviceName, fieldPath, _ := types.SplitServiceFactKey(fact.Key, types.ScanEffectiveServices); fieldPath == "instances" {
			parsedCount := 0
			_, _ = fmt.Sscanf(string(fact.Value), "%d", &parsedCount)
			counts[serviceName] = parsedCount
		}
	}
	return counts
}

// parseGCPlacementMap extracts placement/instance/{id} → nodeID.
func parseGCPlacementMap(facts []store.Fact) map[string]string {
	placements := make(map[string]string)
	for _, fact := range facts {
		instanceID := strings.TrimPrefix(fact.Key, types.ScanPlacements)
		if instanceID != "" && !strings.Contains(instanceID, "/") {
			placements[instanceID] = string(fact.Value)
		}
	}
	return placements
}

// gcEffectiveState returns the effective state of an instance, considering
// the controller_stopped marker.
func gcEffectiveState(fields map[string]string) string {
	if fields["controller_stopped"] == "true" {
		return "stopped"
	}
	return fields["state"]
}

// gcInstanceKeys are an instance's keys for its one deletion transaction.
type gcInstanceKeys struct {
	guardedFacts  []store.Fact // guardedFacts are the scanned observed, derived and placement facts, compared at their scanned revision
	unguardedKeys []string     // unguardedKeys are deleted without a guard: the allocation and the node placement index
}

// collectInstanceFactKeys returns all store keys belonging to the given
// instance across observed, derived, network allocation and placement
// prefixes: its exact prefix or that prefix followed by "/" (a1 is not a10).
func collectInstanceFactKeys(instanceID string, observedFacts []store.Fact, derivedFacts []store.Fact, placementFacts []store.Fact,
	placementMap map[string]string) gcInstanceKeys {
	var instanceKeys gcInstanceKeys
	for _, scannedFacts := range []struct {
		instancePrefix string       // instancePrefix is the instance's key prefix in this family
		facts          []store.Fact // facts are the family's scanned facts
	}{
		{types.ScanObservedInstances + instanceID, observedFacts},
		{types.ScanDerivedInstances + instanceID, derivedFacts},
		{types.KeyPlacementInstance(instanceID), placementFacts},
	} {
		for _, fact := range scannedFacts.facts {
			if fact.Key == scannedFacts.instancePrefix || strings.HasPrefix(fact.Key, scannedFacts.instancePrefix+"/") {
				instanceKeys.guardedFacts = append(instanceKeys.guardedFacts, fact)
			}
		}
	}

	instanceKeys.unguardedKeys = append(instanceKeys.unguardedKeys, types.KeyNetworkAllocation(instanceID)) // left by agents while placed elsewhere (M267 3f B3)
	if nodeID, hasPlacement := placementMap[instanceID]; hasPlacement && nodeID != "" {
		instanceKeys.unguardedKeys = append(instanceKeys.unguardedKeys, types.KeyPlacementNodeInstance(nodeID, instanceID))
	}
	return instanceKeys
}
