// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"slices"
	"strconv"
	"strings"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// splitEntityFactKeyAtFirstSlash strips a known prefix from a fact key and
// splits the remainder at the first "/" into the entity name (node ID,
// instance ID, volume name) and the remaining suffix. Never for service-keyed
// prefixes: names hold "/" (M230, splitServiceFieldKey). Returns ("", "",
// false) when the key has no "/" after the prefix (a root-level key).
func splitEntityFactKeyAtFirstSlash(factKey string, prefix string) (string, string, bool) {
	relativePath := strings.TrimPrefix(factKey, prefix)
	pathParts := strings.SplitN(relativePath, "/", 2)
	if len(pathParts) != 2 {
		return "", "", false
	}
	return pathParts[0], pathParts[1], true
}

// splitServiceFieldKey splits a key under a service fact prefix into service
// name and field path through types.SplitServiceFactKey (Flow 32). Returns
// ("", "", false) for the declaration marker and for keys that are not
// service fact keys, like splitEntityFactKeyAtFirstSlash for a root-level key.
func splitServiceFieldKey(factKey string, servicePrefix string) (string, string, bool) {
	serviceName, fieldPath, isServiceKey := types.SplitServiceFactKey(factKey, servicePrefix)
	if !isServiceKey || fieldPath == "" {
		return "", "", false
	}
	return serviceName, fieldPath, true
}

// collectServiceStringValuesByField returns, by service name, the value of
// every fact under servicePrefix whose field path is exactly fieldPath; the
// service variant of collectStringValuesBySuffix (hierarchical names, M230).
func collectServiceStringValuesByField(facts []store.Fact, servicePrefix string, fieldPath string) map[string]string {
	collectedValues := make(map[string]string)
	for _, fact := range store.FactsWithPrefix(facts, servicePrefix) {
		if serviceName, factFieldPath, hasField := splitServiceFieldKey(fact.Key, servicePrefix); hasField && factFieldPath == fieldPath {
			collectedValues[serviceName] = string(fact.Value)
		}
	}
	return collectedValues
}

// collectServiceIntValuesByField is collectServiceStringValuesByField with the
// values parsed as integers; unparsable values are logged and stored as zero.
func collectServiceIntValuesByField(facts []store.Fact, servicePrefix string, fieldPath string) map[string]int {
	collectedValues := make(map[string]int)
	for serviceName, rawValue := range collectServiceStringValuesByField(facts, servicePrefix, fieldPath) {
		collectedValues[serviceName] = parseIntegerFactValue(servicePrefix+serviceName+"/"+fieldPath, rawValue)
	}
	return collectedValues
}

// parseIntegerFactValue parses an integer fact value; an unparsable one is
// logged as corrupt and read as zero.
func parseIntegerFactValue(factKey string, rawValue string) int {
	parsedValue, parseError := strconv.Atoi(rawValue)
	if parseError != nil {
		logging.Default().Warn("corrupt integer fact", "key", factKey, "value", rawValue)
	}
	return parsedValue
}

// collectStringValuesBySuffix scans all facts under the given prefix, splits
// each key into entity name and suffix via splitEntityFactKeyAtFirstSlash,
// and collects the string value for entries whose suffix matches exactly.
// Returns a map from entity name to the fact's string value. This replaces
// the common pattern of iterating a prefix, TrimPrefix, SplitN, and checking
// a specific suffix to build a map[string]string.
func collectStringValuesBySuffix(facts []store.Fact, prefix string, matchSuffix string) map[string]string {
	collectedValues := make(map[string]string)
	for _, fact := range store.FactsWithPrefix(facts, prefix) {
		entityName, suffix, hasSuffix := splitEntityFactKeyAtFirstSlash(fact.Key, prefix)
		if hasSuffix && suffix == matchSuffix {
			collectedValues[entityName] = string(fact.Value)
		}
	}
	return collectedValues
}

// resourceQuantityReader names who reads a resource value, for the
// once-per-value warning, and which services it reads.
type resourceQuantityReader struct {
	readerName     string                        // readerName is logged with an unreadable value, e.g. "eviction"
	consequence    string                        // consequence is what the reader does about an unreadable value
	includeService func(serviceName string) bool // includeService selects the services read; nil reads all
}

// collectResourceQuantities parses each selected service's request of kind,
// effective-first (types.CollectEffectiveFirstResourceValues: an unreadable
// effective value does not fall back to desired). Unreadable values are left
// out and logged once (M243 D6). The kind picks suffix and parser together.
func collectResourceQuantities(facts []store.Fact, kind types.ResourceKind, reader resourceQuantityReader) map[string]int64 {
	return parseChosenResourceQuantities(types.CollectEffectiveFirstResourceValues(facts), kind, reader)
}

// parseChosenResourceQuantities is collectResourceQuantities on an
// already-built effective-first map, so a reader of several kinds builds it
// once per cycle (R5-N5).
func parseChosenResourceQuantities(
	chosenValues map[types.ServiceResourceKey]types.StoredResourceValue,
	kind types.ResourceKind,
	reader resourceQuantityReader,
) map[string]int64 {
	kindSpec := types.LookupResourceKindSpec(kind)
	parsedQuantities := make(map[string]int64)
	for resourceKey, storedValue := range chosenValues {
		if resourceKey.Kind != kind || (reader.includeService != nil && !reader.includeService(resourceKey.ServiceName)) {
			continue
		}
		parsedQuantity, parseError := kindSpec.Parse(storedValue.FactValue)
		if parseError != nil {
			types.WarnUnreadableResourceOnce(reader.readerName, storedValue.FactKey, storedValue.FactValue, parseError, reader.consequence)
			continue
		}
		parsedQuantities[resourceKey.ServiceName] = parsedQuantity
	}
	return parsedQuantities
}

// parseInstanceFieldsFromFacts scans observed and derived instance facts and
// returns a nested map keyed by instance ID, where each inner map holds field
// name to value pairs (e.g. "state" -> "running", "service" -> "web",
// "drain_since" -> "1726704000000").
func parseInstanceFieldsFromFacts(facts []store.Fact) map[string]map[string]string {
	instanceFields := make(map[string]map[string]string)
	instancePrefixes := []string{
		types.ScanObservedInstances,
		types.ScanDerivedInstances,
	}
	for _, instancePrefix := range instancePrefixes {
		for _, fact := range store.FactsWithPrefix(facts, instancePrefix) {
			relativePath := strings.TrimPrefix(fact.Key, instancePrefix)
			pathParts := strings.SplitN(relativePath, "/", 2)
			if len(pathParts) != 2 {
				continue
			}
			instanceID := pathParts[0]
			if instanceFields[instanceID] == nil {
				instanceFields[instanceID] = make(map[string]string)
			}
			instanceFields[instanceID][pathParts[1]] = string(fact.Value)
		}
	}
	return instanceFields
}

// parsePlacements maps every placed instance ID to its node ID.
func parsePlacements(facts []store.Fact) map[string]string {
	placements := make(map[string]string)
	for _, fact := range store.FactsWithPrefix(facts, types.ScanPlacements) {
		placements[strings.TrimPrefix(fact.Key, types.ScanPlacements)] = string(fact.Value)
	}
	return placements
}

// stateWithControllerStop returns the observed state, or stopped under the
// controller_stopped marker; node_failure (a scheduling signal) is ignored.
// Used by endpoints and, via isInstanceWaitingForPlacement, by cluster-scaling
// demand and rollout waiting reasons: a change here affects all three.
func stateWithControllerStop(instanceFields map[string]string) types.InstanceState {
	if instanceFields["controller_stopped"] == "true" {
		return types.InstanceStopped
	}
	return types.InstanceState(instanceFields["state"])
}

// effectiveInstanceState merges observed state with derived markers.
// controller_stopped takes priority: once replaced, the instance is stopped
// even if a node_failure marker also exists.
func effectiveInstanceState(instanceFields map[string]string) types.InstanceState {
	if instanceFields["controller_stopped"] == "true" {
		return types.InstanceStopped
	}
	if instanceFields["node_failure"] == "true" {
		return types.InstanceFailed
	}
	return types.InstanceState(instanceFields["state"])
}

// extractServiceExposedPorts scans desired service facts and returns a map from
// service name to all exposed port numbers. Services without an expose
// declaration are omitted from the result.
func extractServiceExposedPorts(facts []store.Fact) map[string][]int {
	servicePorts := make(map[string][]int)
	for _, fact := range store.FactsWithPrefix(facts, types.ScanDesiredServices) {
		serviceName, fieldPath, hasField := splitServiceFieldKey(fact.Key, types.ScanDesiredServices)
		fieldParts := strings.Split(fieldPath, "/")
		if !hasField || len(fieldParts) < 2 || fieldParts[0] != "expose" || fieldParts[len(fieldParts)-1] == "external" {
			continue
		}
		portNumber, _ := strconv.Atoi(fieldParts[1])
		if portNumber > 0 && !slices.Contains(servicePorts[serviceName], portNumber) {
			servicePorts[serviceName] = append(servicePorts[serviceName], portNumber)
		}
	}
	return servicePorts
}

// isActiveInstanceState returns true if the instance state represents a
// workload that is still active (not yet stopped or failed), including one
// waiting to restart in place (crash-loop-backoff, M233).
func isActiveInstanceState(instanceState types.InstanceState) bool {
	return instanceState == types.InstanceRunning ||
		instanceState == types.InstancePending ||
		instanceState == types.InstanceStarting ||
		instanceState == types.InstanceCrashLoopBackoff
}
