// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"context"
	"sort"
	"strconv"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// defaultGCRetentionPeriod is the minimum time a stopped instance must have
// existed before it becomes eligible for garbage collection. This gives
// operators a window to inspect post-mortem state.
const defaultGCRetentionPeriod = 10 * time.Minute

// defaultMaxGCDeletionsPerCycle caps how many instance fact trees the GC
// controller removes in a single reconciliation cycle. Each instance tree
// contains ~15 facts, so 4 trees = ~60 deletes — near the transaction budget.
const defaultMaxGCDeletionsPerCycle = 4

// InstanceGCController garbage-collects fact trees of stopped instances once
// the owning service is fully converged and the retention period has elapsed.
// Without this controller, every failure replacement leaves the old instance's
// observed/, derived/, and placement/ facts in etcd indefinitely.
type InstanceGCController struct {
	// RetentionPeriod is the minimum age (since creation) of a stopped instance
	// before it becomes eligible for garbage collection.
	RetentionPeriod time.Duration

	// MaxDeletionsPerCycle limits how many instance trees are deleted per
	// reconciliation cycle to stay within the transaction budget.
	MaxDeletionsPerCycle int

	// NowFunc returns the current time. Replaced in tests for determinism.
	NowFunc func() time.Time
}

// NewInstanceGCController returns a controller with default retention and
// deletion limits.
func NewInstanceGCController() *InstanceGCController {
	return &InstanceGCController{
		RetentionPeriod:      defaultGCRetentionPeriod,
		MaxDeletionsPerCycle: defaultMaxGCDeletionsPerCycle,
		NowFunc:              time.Now,
	}
}

// Name returns "instance-gc", identifying this controller in logs and runner
// bookkeeping.
func (instanceGCController *InstanceGCController) Name() string { return "instance-gc" }

// Watch returns the fact prefixes needed to identify stopped instances, their
// owning services, desired counts, placement facts to clean up, and node
// states: a stateful instance of an unreachable node is kept (M356).
func (instanceGCController *InstanceGCController) Watch() []string {
	return []string{
		types.ScanObservedInstances,
		types.ScanDerivedInstances,
		types.ScanEffectiveServices,
		types.ScanPlacements,
		types.ScanObservedNodes,
	}
}

// Reconcile scans for stopped instances whose owning service has enough running
// replacements and whose creation timestamp exceeds the retention period. For
// each eligible instance, it emits Delete changes for every fact in the
// instance's tree (observed, derived, and placement prefixes).
func (instanceGCController *InstanceGCController) Reconcile(_ context.Context, facts []store.Fact) ([]Change, error) {
	fieldsByInstanceID := parseInstanceFieldsFromFacts(facts)
	stateByInstanceID, serviceByInstanceID := buildInstanceMapsFromFields(fieldsByInstanceID)
	desiredCounts, statefulServices, _ := parseEffectiveServiceFacts(facts)
	placements, nodeStates := parsePlacements(facts), collectNodeStates(facts)

	runningCountByService := countRunningInstancesByService(serviceByInstanceID, stateByInstanceID)

	now := instanceGCController.NowFunc()
	var candidates []gcCandidate
	for instanceID, state := range stateByInstanceID {
		serviceName := serviceByInstanceID[instanceID]
		if serviceName == "" {
			// Orphaned instance with no service field — always eligible for GC.
			candidates = append(candidates, gcCandidate{
				instanceID:  instanceID,
				serviceName: "",
			})
			continue
		}
		if state != types.InstanceStopped && state != types.InstanceFailed {
			continue
		}
		// Without its facts and placement the ordinal could be created elsewhere while the node runs it (M356).
		if types.StatefulInstanceAwaitsNode(statefulServices[serviceName], fieldsByInstanceID[instanceID], nodeStates[placements[instanceID]]) {
			continue
		}
		desiredCount, hasDesired := desiredCounts[serviceName]
		if !hasDesired {
			// Service deleted — all its instances are eligible for GC.
			desiredCount = 0
		}
		runningCount := runningCountByService[serviceName]
		if runningCount < desiredCount {
			continue
		}
		createdAtString := fieldsByInstanceID[instanceID]["created-at"]
		if createdAtString != "" {
			createdAt, parseError := time.Parse(time.RFC3339, createdAtString)
			if parseError == nil && now.Sub(createdAt) < instanceGCController.RetentionPeriod {
				continue
			}
		}
		candidates = append(candidates, gcCandidate{
			instanceID:  instanceID,
			serviceName: serviceName,
		})
	}

	sort.Slice(candidates, func(indexA, indexB int) bool {
		return candidates[indexA].instanceID < candidates[indexB].instanceID
	})

	var changes []Change
	deletedCount := 0
	for _, candidate := range candidates {
		if deletedCount >= instanceGCController.MaxDeletionsPerCycle {
			break
		}
		instanceChanges := buildInstanceDeletionChanges(candidate.instanceID, facts)
		changes = append(changes, instanceChanges...)
		deletedCount++
	}

	if deletedCount > 0 {
		orphanedCount := 0
		for _, candidate := range candidates[:deletedCount] {
			if candidate.serviceName == "" {
				orphanedCount++
			}
		}
		logging.Default().Info("instance-gc collecting instances",
			"count", strconv.Itoa(deletedCount),
			"orphaned", strconv.Itoa(orphanedCount),
			"remaining", strconv.Itoa(len(candidates)-deletedCount))
	}

	return changes, nil
}

// gcCandidate holds a stopped instance eligible for garbage collection.
type gcCandidate struct {
	instanceID  string
	serviceName string
}

// countRunningInstancesByService counts instances in the running state per
// service.
func countRunningInstancesByService(
	serviceByInstanceID map[string]string,
	stateByInstanceID map[string]types.InstanceState,
) map[string]int {
	counts := make(map[string]int)
	for instanceID, serviceName := range serviceByInstanceID {
		if stateByInstanceID[instanceID] == types.InstanceRunning {
			counts[serviceName]++
		}
	}
	return counts
}

// buildInstanceDeletionChanges proposes one change group deleting every key
// types.SelectInstanceKeys selects for the instance (the one selector M296 D12
// shares with /api/gc and the tenant collector); the runner fences the group
// on the scanned revisions. The allocation is included: an agent leaves it
// while the instance is placed elsewhere (M267 3f B3).
func buildInstanceDeletionChanges(instanceID string, facts []store.Fact) []Change {
	var changes []Change
	for _, instanceKey := range types.SelectInstanceKeys(instanceID, facts).AllKeys() {
		changes = append(changes, Change{Type: store.OpDelete, Key: instanceKey})
	}
	return groupedChanges("gc-"+instanceID, changes...)
}
