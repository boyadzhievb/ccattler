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

// instanceStatusReason returns the reason shown for an instance: that it waits for its unreachable node
// when it does (M356; computed, its agent cannot write), else what its agent recorded.
func instanceStatusReason(readFact factReader, instance types.Instance) string {
	recorded, _ := readFact(types.KeyObservedInstanceStatusReason(instance.ID))
	nodeID, placed := readFact(types.KeyPlacementInstance(instance.ID))
	if !placed || instance.State == types.InstanceStopped {
		return recorded
	}
	ordinal, _ := readFact(types.KeyObservedInstanceOrdinal(instance.ID))
	nodeFailure, _ := readFact(types.KeyDerivedInstanceNodeFailure(instance.ID))
	stateful, _ := readFact(types.KeyEffectiveServiceStateful(instance.Service))
	nodeState, _ := readFact(types.KeyObservedNodeState(nodeID))
	fields := map[string]string{"ordinal": ordinal, "node_failure": nodeFailure}
	if !types.StatefulInstanceAwaitsNode(stateful == "true", fields, types.NodeState(nodeState)) {
		return recorded
	}
	return "waiting for node " + nodeID + ", which is unreachable and may still run it: " +
		"not replaced or moved until that node is back"
}
