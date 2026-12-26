// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types

import (
	"strings"

	"github.com/boyadzhievb/ccattler/store"
)

const (
	// nodeLivenessField is the field of observed/node/{id}/ that says whether the node reports.
	nodeLivenessField = "state"

	// nodeAdministrativeStateField is the field of desired/node/{id}/ that holds the administrator's decision.
	nodeAdministrativeStateField = "administrative_state"
)

// NodeAvailability is the two facts that decide whether a node may get instances (M370 D4).
type NodeAvailability struct {
	Liveness               NodeState               // Liveness is what the node reports (observed/node/{id}/state).
	AdministrativeState    NodeAdministrativeState // AdministrativeState is the administrator's decision, if recorded.
	HasAdministrativeState bool                    // HasAdministrativeState is whether a decision is recorded, known or not.
}

// MayGetInstances is the one rule for choosing a node: it reports as alive and
// the administrator recorded no decision that takes it out of use.
func (availability NodeAvailability) MayGetInstances() bool {
	return availability.Liveness == NodeAlive && !availability.HasAdministrativeState
}

// ParseNodeAvailability returns both facts of every node that has one of them,
// by node ID. The facts must be sorted by key.
func ParseNodeAvailability(facts []store.Fact) map[string]NodeAvailability {
	availabilities := make(map[string]NodeAvailability)
	for _, fact := range store.FactsWithPrefix(facts, ScanObservedNodes) {
		if nodeID, field, _ := strings.Cut(strings.TrimPrefix(fact.Key, ScanObservedNodes), "/"); field == nodeLivenessField {
			availability := availabilities[nodeID]
			availability.Liveness = NodeState(fact.Value)
			availabilities[nodeID] = availability
		}
	}
	for _, fact := range store.FactsWithPrefix(facts, ScanDesiredNodes) {
		if nodeID, field, _ := strings.Cut(strings.TrimPrefix(fact.Key, ScanDesiredNodes), "/"); field == nodeAdministrativeStateField {
			availability := availabilities[nodeID]
			availability.AdministrativeState = NodeAdministrativeState(fact.Value)
			availability.HasAdministrativeState = true
			availabilities[nodeID] = availability
		}
	}
	return availabilities
}

// DescribeNodeState is how both facts of a node are printed: what it reports, then what the
// administrator decided, such as "alive, disabled" (M370 D11).
func DescribeNodeState(liveness string, administrativeState string) string {
	if administrativeState == "" {
		return liveness
	}
	return liveness + ", " + administrativeState
}
