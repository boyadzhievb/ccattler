// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// factReader reads one fact's value and reports whether it exists.
type factReader func(key string) (string, bool)

// storeFactReader reads facts from the store; an unreadable one counts as absent.
func storeFactReader(ctx context.Context, factStore store.StateStore) factReader {
	return func(key string) (string, bool) {
		fact, readError := factStore.Get(ctx, key)
		if readError != nil {
			return "", false
		}
		return string(fact.Value), true
	}
}

// describeFactPrefixes are the fact families cca describe reads about the instances it lists.
var describeFactPrefixes = []string{types.ScanObservedInstances, types.ScanDerivedInstances, types.ScanPlacements,
	types.ScanObservedNodes, types.ScanEffectiveServices}

// scannedFactReader reads facts from one scan of each describe family, so that listing instances costs no
// read per instance (M356). A family that cannot be scanned counts as absent.
func scannedFactReader(ctx context.Context, factStore store.StateStore) factReader {
	values := make(map[string]string)
	for _, prefix := range describeFactPrefixes {
		facts, _ := factStore.Scan(ctx, prefix)
		for _, fact := range facts {
			values[fact.Key] = string(fact.Value)
		}
	}
	return func(key string) (string, bool) {
		value, exists := values[key]
		return value, exists
	}
}

// instanceStatusReason returns the reason shown for an instance and the unreachable node it waits for, if
// any (M356; computed, its agent cannot write). Else the reason its agent recorded.
func instanceStatusReason(readFact factReader, instance types.Instance) (reason string, waitingForNode string) {
	recorded, _ := readFact(types.KeyObservedInstanceStatusReason(instance.ID))
	nodeID, placed := readFact(types.KeyPlacementInstance(instance.ID))
	if !placed || instance.State == types.InstanceStopped {
		return recorded, ""
	}
	ordinal, _ := readFact(types.KeyObservedInstanceOrdinal(instance.ID))
	nodeFailure, _ := readFact(types.KeyDerivedInstanceNodeFailure(instance.ID))
	stateful, _ := readFact(types.KeyEffectiveServiceStateful(instance.Service))
	nodeState, _ := readFact(types.KeyObservedNodeState(nodeID))
	fields := map[string]string{"ordinal": ordinal, "node_failure": nodeFailure}
	if !types.StatefulInstanceAwaitsNode(stateful == "true", fields, types.NodeState(nodeState)) {
		return recorded, ""
	}
	return "waiting for node " + nodeID + ", which is unreachable and may still run it: " +
		"not replaced or moved until that node is back", nodeID
}
