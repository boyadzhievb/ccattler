// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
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

	nodeFacts, nodeError := apiServer.factStore.Scan(ctx, types.ScanObservedNodes)
	if nodeError != nil {
		return nil, fmt.Errorf("scan observed nodes: %w", nodeError)
	}

	factValues := make(map[string]string)
	for _, fact := range slices.Concat(effectiveFacts, placementFacts, nodeFacts) {
		factValues[fact.Key] = string(fact.Value)
	}
	instanceFields := parseGCInstanceFields(observedFacts, derivedFacts)
	desiredCounts := parseGCEffectiveServiceCounts(effectiveFacts)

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
		// Kept with its placement while its node may run it, so that its ID is not created elsewhere (M356).
		nodeState := types.NodeState(factValues[types.KeyObservedNodeState(factValues[types.KeyPlacementInstance(instanceID)])])
		if types.StatefulInstanceAwaitsNode(factValues[types.KeyEffectiveServiceStateful(serviceName)] == "true",
			instanceFields[instanceID], nodeState) {
			continue
		}

		// One transaction per instance, fenced on the scanned revisions (M296 D7,
		// D12); a conflict, an oversized instance or an error leaves it whole.
		instanceKeys := types.SelectInstanceKeys(instanceID, slices.Concat(observedFacts, derivedFacts, placementFacts))
		if apiServer.deleteGCInstanceFenced(ctx, instanceID, instanceKeys) {
			deletedInstanceIDs = append(deletedInstanceIDs, instanceID)
		}
	}

	return deletedInstanceIDs, nil
}

// deleteGCInstanceFenced deletes one instance in its fenced transaction and
// reports whether it was deleted. An instance changed since the scan is
// skipped at Info; any other failure is logged at Warn, as /api/gc logged
// them before M296.
func (apiServer *Server) deleteGCInstanceFenced(ctx context.Context, instanceID string, instanceKeys types.InstanceKeys) bool {
	deleteError := types.DeleteInstanceFenced(ctx, apiServer.factStore, instanceKeys)
	switch {
	case deleteError == nil:
		return true
	case errors.Is(deleteError, types.ErrInstanceChangedSinceScan):
		logging.Default().Info("gc: instance changed since the scan, skipped", "instance", instanceID)
	default:
		logging.Default().Warn("gc: instance deletion failed", "instance", instanceID, "error", deleteError.Error())
	}
	return false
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

// gcEffectiveState returns the effective state of an instance, considering
// the controller_stopped marker.
func gcEffectiveState(fields map[string]string) string {
	if fields["controller_stopped"] == "true" {
		return "stopped"
	}
	return fields["state"]
}
