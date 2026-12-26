// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// TestAutoscalerLeavesDisabledNodesAlone: a disabled or drained idle auto node is neither capacity nor
// removed as idle (M370 D4).
func TestAutoscalerLeavesDisabledNodesAlone(t *testing.T) {
	facts := []store.Fact{
		{Key: types.KeyDesiredNodeAdministrativeState("auto-node-1"), Value: []byte(types.NodeAdministrativeDisabled)},
		{Key: types.KeyDesiredNodeAdministrativeState("auto-node-2"), Value: []byte(types.NodeAdministrativeDraining)},
		{Key: types.KeyObservedNodeState("auto-node-1"), Value: []byte(types.NodeAlive)},
		{Key: types.KeyObservedNodeState("auto-node-2"), Value: []byte(types.NodeAlive)},
		{Key: types.KeyObservedNodeState("auto-node-3"), Value: []byte(types.NodeAlive)},
	}
	store.SortFacts(facts)

	available := parseAvailableNodes(facts)
	changes := emitScaleDownRequests(facts, available, nil, clusterAutoscaleConfig{minNodes: 1, maxNodes: 5})

	if countAutoNodes(available) != 1 || len(changes) != 0 {
		t.Errorf("counted %d nodes, removes %v; want one node and no removal", countAutoNodes(available), changes)
	}
}
