// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"testing"

	"github.com/boyadzhievb/ccattler/types"
)

// TestPerNodeExcessStopsUncountedNodesFirst: the instance on a node that is not counted stops first,
// whatever its name and state, so nothing stops on another node (M370 D7).
func TestPerNodeExcessStopsUncountedNodesFirst(t *testing.T) {
	fields := map[string]map[string]string{
		"web-a": {"state": string(types.InstancePending)},
		"web-b": {"node_failure": "true"},
		"web-z": {"state": string(types.InstanceRunning)},
	}
	placements := map[string]string{"web-a": "node-1", "web-b": "node-2", "web-z": "node-3"}

	changes := markPerNodeExcessInstancesAsStopped([]string{"web-a", "web-b", "web-z"}, fields, 1, placements,
		map[string]bool{"node-1": true, "node-2": true})

	if len(changes) != 1 || changes[0].Key != types.KeyDerivedInstanceControllerStopped("web-z") {
		t.Errorf("stopped %+v, want web-z on the node that is not counted", changes)
	}
}
