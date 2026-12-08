// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package tenant

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// garbage_collector_instances.go holds the tenant garbage collector's
// instances: they are collected with their scanned facts and each is deleted
// in one transaction fenced on those revisions (M296 D7, decision A), so the
// job marker never goes without its mapping and a changed instance stays.

// discoverInstances finds all instances belonging to the given services,
// each with its scanned observed and derived facts.
func (garbageCollector *GarbageCollector) discoverInstances(ctx context.Context, serviceNames map[string]bool) []resourceNode {
	if len(serviceNames) == 0 {
		return nil
	}

	instanceFacts, _ := garbageCollector.factStore.Scan(ctx, types.ScanObservedInstances)
	instanceServices := make(map[string]string)
	factsByInstance := make(map[string][]store.Fact)

	for _, fact := range instanceFacts {
		relativePath := strings.TrimPrefix(fact.Key, types.ScanObservedInstances)
		parts := strings.SplitN(relativePath, "/", 2)
		instanceID := parts[0]
		factsByInstance[instanceID] = append(factsByInstance[instanceID], fact) // the root observed/instance/{id} too (M296 D12)
		if len(parts) == 2 && parts[1] == "service" {
			instanceServices[instanceID] = string(fact.Value)
		}
	}

	// Also collect derived instance facts.
	derivedInstanceFacts, _ := garbageCollector.factStore.Scan(ctx, types.ScanDerivedInstances)
	for _, fact := range derivedInstanceFacts {
		instanceID := strings.SplitN(strings.TrimPrefix(fact.Key, types.ScanDerivedInstances), "/", 2)[0]
		factsByInstance[instanceID] = append(factsByInstance[instanceID], fact)
	}

	var instances []resourceNode
	for instanceID, serviceName := range instanceServices {
		if serviceNames[serviceName] {
			instances = append(instances, resourceNode{
				resourceType: resourceTypeInstance,
				resourceName: instanceID,
				factKeys:     factKeysOf(factsByInstance[instanceID]),
				scannedFacts: factsByInstance[instanceID],
			})
		}
	}
	return instances
}

// factKeysOf returns the keys of facts, in order.
func factKeysOf(facts []store.Fact) []string {
	factKeys := make([]string, 0, len(facts))
	for _, fact := range facts {
		factKeys = append(factKeys, fact.Key)
	}
	return factKeys
}

// deleteInstanceAtomically deletes the keys types.SelectInstanceKeys selects
// from the instance's scanned facts and placement in one fenced transaction
// (types.DeleteInstanceFenced, shared with /api/gc, M296 D12). A conflict, an
// oversized instance or an error leaves it whole and counts nothing; a
// conflict is logged at Info, anything else at Error, the collector's level
// for a failed deletion before M296. It returns the scanned keys deleted; the
// unguarded allocation and node index are deleted with them but not counted.
func (garbageCollector *GarbageCollector) deleteInstanceAtomically(ctx context.Context, instance resourceNode, placementFacts []store.Fact) int {
	instanceKeys := types.SelectInstanceKeys(instance.resourceName, slices.Concat(instance.scannedFacts, placementFacts))
	deleteError := types.DeleteInstanceFenced(ctx, garbageCollector.factStore, instanceKeys)
	if errors.Is(deleteError, types.ErrInstanceChangedSinceScan) {
		logging.Default().Info("tenant gc: instance changed since the scan, skipped", "instance", instance.resourceName)
		return 0
	}
	if deleteError != nil {
		logging.Default().Error("tenant gc: instance left whole", "instance", instance.resourceName, "error", deleteError.Error())
		return 0
	}
	return len(instanceKeys.ScannedFacts)
}

// collectPlacementFactsByInstance returns the scanned placement facts of the
// collected placement leaves by instance ID; they are deleted with their
// instance, not on their own.
func collectPlacementFactsByInstance(resourceLevels [][]resourceNode) map[string][]store.Fact {
	placementFactsByInstance := make(map[string][]store.Fact)
	for _, resourceLevel := range resourceLevels {
		for _, resource := range resourceLevel {
			if resource.resourceType == resourceTypePlacement {
				placementFactsByInstance[resource.resourceName] = append(placementFactsByInstance[resource.resourceName], resource.scannedFacts...)
			}
		}
	}
	return placementFactsByInstance
}
