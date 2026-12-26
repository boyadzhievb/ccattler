// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package security

import (
	"sort"
	"strings"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// NodesNotReporting returns the sorted registered, non-disabled nodes (with an observed state)
// whose observed/node/{id}/{attributeName} is not expectedValue. Enrolled nodes that never ran an
// agent do not count. facts must be sorted and cover observed/node/ and desired/node/.
func NodesNotReporting(facts []store.Fact, attributeName string, expectedValue string) []string {
	knownNodes := make(map[string]bool)
	reportingNodes := make(map[string]bool)
	for _, fact := range store.FactsWithPrefix(facts, types.ScanObservedNodes) {
		nodeID, attributePath, hasAttribute := strings.Cut(strings.TrimPrefix(fact.Key, types.ScanObservedNodes), "/")
		switch {
		case !hasAttribute:
		case attributePath == "state":
			knownNodes[nodeID] = true
		case attributePath == attributeName:
			reportingNodes[nodeID] = string(fact.Value) == expectedValue
		}
	}
	availabilities := types.ParseNodeAvailability(facts)
	pendingNodes := make([]string, 0)
	for nodeID := range knownNodes {
		if availabilities[nodeID].AdministrativeState != types.NodeAdministrativeDisabled && !reportingNodes[nodeID] {
			pendingNodes = append(pendingNodes, nodeID)
		}
	}
	sort.Strings(pendingNodes)
	return pendingNodes
}
