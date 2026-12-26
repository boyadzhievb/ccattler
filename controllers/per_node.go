// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// perNodeView is what decides the nodes of per-node services. The intent
// resolver counts them and the instance controller stops the rest, so both read this.
type perNodeView struct {
	availabilities  map[string]types.NodeAvailability // availabilities are both facts of each node.
	placements      map[string]string                 // placements maps an instance to its node.
	activeInstances map[string][]string               // activeInstances are each service's non-stopped instance IDs.
}

// perNodeViewPrefixes are the facts a perNodeView is read from, beside the services.
func perNodeViewPrefixes() []string {
	return []string{types.ScanObservedNodes, types.ScanDesiredNodes, types.ScanPlacements}
}

// readPerNodeView reads the view; activeInstances are the caller's, from the same facts.
func readPerNodeView(facts []store.Fact, activeInstances map[string][]string) perNodeView {
	return perNodeView{availabilities: types.ParseNodeAvailability(facts), placements: parsePlacements(facts), activeInstances: activeInstances}
}

// countedNodes returns the nodes the service is to run on: those that may get instances, and
// disabled nodes that are alive and have one, which is neither moved nor stopped (M370 D7).
func (view perNodeView) countedNodes(serviceName string) map[string]bool {
	countedNodes := make(map[string]bool)
	for nodeID, availability := range view.availabilities {
		if availability.MayGetInstances() {
			countedNodes[nodeID] = true
		}
	}
	for _, instanceID := range view.activeInstances[serviceName] {
		nodeID := view.placements[instanceID]
		availability := view.availabilities[nodeID]
		if availability.Liveness == types.NodeAlive && availability.AdministrativeState == types.NodeAdministrativeDisabled {
			countedNodes[nodeID] = true
		}
	}
	return countedNodes
}
