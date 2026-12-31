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
// container of, unless it may never have been started and is stateful: nothing else would, so it would never go
// on. A job's instance is left alone, as stopped would count as succeeded (D9).
func (nodeAgent *Agent) publishStoppedWithoutContainer(ctx context.Context, evictedIDs []string, view cycleView) {
	for _, instanceID := range evictedIDs {
		if nodeAgent.mayHaveContainer(view, instanceID) {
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
		if state == types.InstanceStopped || state == types.InstanceFailed || nodeAgent.mayNeverHaveStarted(ctx, instanceID, state) {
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

// mayNeverHaveStarted reports whether an evicted instance without a container has to wait on its node: it is
// stateful or unreadable, not shown running, and not pending after a start, as after an agent restart (M379 D6).
func (nodeAgent *Agent) mayNeverHaveStarted(ctx context.Context, instanceID string, state types.InstanceState) bool {
	if state == types.InstanceRunning || nodeAgent.isKnownStateless(ctx, instanceID) {
		return false
	}
	startedAt, readError := nodeAgent.readOptionalFact(ctx, types.KeyObservedInstanceStartedAt(instanceID))
	return state != types.InstancePending || readError != nil || startedAt == ""
}
