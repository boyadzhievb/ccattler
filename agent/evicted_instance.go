// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// evicted_instance.go ends an evicted instance that has no container (M368 D7 to D9).
package agent

import (
	"context"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/types"
)

// publishStoppedWithoutContainer writes stopped for each evicted instance the cycle's listing showed no
// container of, if it is stateless or still shown running: nothing else would, so it would never go on.
// A job's instance is left alone, as stopped would count as succeeded (D9).
func (nodeAgent *Agent) publishStoppedWithoutContainer(ctx context.Context, evictedIDs []string, view cycleView) {
	for _, instanceID := range evictedIDs {
		if view.hasContainer(instanceID) {
			continue
		}
		jobName, jobError := nodeAgent.readOptionalFact(ctx, types.KeyDerivedJobInstanceOwner(instanceID))
		if jobError != nil || jobName != "" {
			continue
		}
		incarnation := nodeAgent.removalIncarnation(ctx, instanceID, view)
		stateFact, stateError := nodeAgent.store.Get(ctx, types.KeyObservedInstanceState(instanceID))
		if incarnation.unreadable || stateError != nil {
			continue // the next cycle reads again
		}
		state := types.InstanceState(stateFact.Value)
		if state == types.InstanceStopped || state == types.InstanceFailed ||
			(state != types.InstanceRunning && !nodeAgent.isKnownStateless(ctx, instanceID)) {
			continue // a stateful one that was never started keeps waiting on its node
		}
		movedElsewhere, placementRevision, placementError := nodeAgent.isInstanceMovedToAnotherNode(ctx, instanceID)
		if placementError != nil {
			logging.Default().Warn("cannot read where the evicted instance is placed, leaving its state",
				"agent", nodeAgent.nodeID, "instance", instanceID, "error", placementError.Error())
			continue
		}
		nodeAgent.publishRemovedInstanceState(ctx, instanceID, incarnation, movedElsewhere, placementRevision)
	}
}
