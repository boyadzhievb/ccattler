// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package scheduler

import (
	"strings"

	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

const (
	// controllerStoppedKeySuffix ends derived/instance/{id}/controller_stopped, a preemption's change.
	controllerStoppedKeySuffix = "/controller_stopped"

	// nodeFailureKeySuffix ends derived/instance/{id}/node_failure.
	nodeFailureKeySuffix = "/node_failure"
)

// placedInstanceOfChange returns the instance a change places, false for any other change.
func placedInstanceOfChange(change controllers.Change) (string, bool) {
	instanceID, isPlacement := strings.CutPrefix(change.Key, types.ScanPlacements)
	return instanceID, change.Type == store.OpPut && isPlacement && !strings.Contains(instanceID, "/")
}

// targetNodeOfChange returns the node a change chooses, "" for none: where a
// placement or move goes, and whose room a preemption makes by stopping a victim.
func targetNodeOfChange(change controllers.Change, placements map[string]string) string {
	if _, isPlacement := placedInstanceOfChange(change); isPlacement {
		return string(change.Value)
	}
	stopped, isInstanceFact := strings.CutPrefix(change.Key, types.ScanDerivedInstances)
	victimID, isStop := strings.CutSuffix(stopped, controllerStoppedKeySuffix)
	if change.Type == store.OpPut && isInstanceFact && isStop {
		return placements[victimID]
	}
	return ""
}

// requireAvailableTargetNodes makes every change that chooses a node require,
// at commit, that no decision about that node is recorded: a drain or disable
// committed first refuses the whole group (M370 D5).
func requireAvailableTargetNodes(changes []controllers.Change, placements map[string]string) {
	for index, change := range changes {
		if nodeID := targetNodeOfChange(change, placements); nodeID != "" {
			changes[index].Preconditions = []store.Compare{{Key: types.KeyDesiredNodeAdministrativeState(nodeID)}}
		}
	}
}
