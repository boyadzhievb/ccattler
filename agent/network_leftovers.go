// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// network_leftovers.go runs the runtime's sweep of leftover container networks once per cycle and keeps
// observed/node/{node}/network_leftovers (M360 D11).
package agent

import (
	"bytes"
	"context"
	"errors"
	"strconv"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// sweepNetworkLeftovers releases a few leftover networks and publishes what is left.
func (nodeAgent *Agent) sweepNetworkLeftovers(ctx context.Context) {
	sweeper, sweeps := nodeAgent.runtime.(runtime.NetworkSweeper)
	if !sweeps {
		return
	}
	leftovers, known := sweeper.SweepNetworkLeftovers(ctx, nodeAgent.judgeInstance)
	if known {
		nodeAgent.publishNetworkLeftovers(ctx, leftovers)
	}
}

// judgeInstance says from the facts read now whether the instance may run on this node again (M360 D16). Any
// fact that cannot be read or understood makes it unknown.
func (nodeAgent *Agent) judgeInstance(ctx context.Context, instanceID string) runtime.InstanceJudgement {
	incarnationFact, _, readError := nodeAgent.readFact(ctx, types.KeyDerivedInstanceIncarnation(instanceID))
	if readError != nil {
		return runtime.InstanceJudgement{}
	}
	return runtime.InstanceJudgement{Verdict: nodeAgent.judgeReturn(ctx, instanceID), Incarnation: incarnationFact.Revision}
}

// judgeReturn is the verdict: not placed here, or marked by its controller and not one that returns under its ID.
func (nodeAgent *Agent) judgeReturn(ctx context.Context, instanceID string) runtime.InstanceVerdict {
	_, placed, placementError := nodeAgent.readFact(ctx, types.KeyPlacementNodeInstance(nodeAgent.nodeID, instanceID))
	switch {
	case placementError != nil:
		return runtime.InstanceUnknown
	case !placed:
		return runtime.InstanceFinished
	}
	mark, marked, markError := nodeAgent.readFact(ctx, types.KeyDerivedInstanceControllerStopped(instanceID))
	switch {
	case markError != nil:
		return runtime.InstanceUnknown
	case !marked || string(mark.Value) != "true": // an observed state alone proves nothing
		return runtime.InstanceMayRun
	}
	return nodeAgent.judgeStatefulReturn(ctx, instanceID)
}

// judgeStatefulReturn says whether a marked ID comes back: a stateful one does while its ordinal is below its
// service's effective instance count; only a missing service or a count not above the ordinal says otherwise.
func (nodeAgent *Agent) judgeStatefulReturn(ctx context.Context, instanceID string) runtime.InstanceVerdict {
	ordinalFact, stateful, ordinalError := nodeAgent.readFact(ctx, types.KeyObservedInstanceOrdinal(instanceID))
	if ordinalError != nil {
		return runtime.InstanceUnknown
	}
	if !stateful {
		return runtime.InstanceFinished
	}
	ordinal, ordinalError := strconv.Atoi(string(ordinalFact.Value))
	serviceFact, named, serviceError := nodeAgent.readFact(ctx, types.KeyObservedInstanceService(instanceID))
	if ordinalError != nil || serviceError != nil || !named {
		return runtime.InstanceUnknown
	}
	serviceName := string(serviceFact.Value)
	countFact, counted, countError := nodeAgent.readFact(ctx, types.KeyEffectiveServiceInstances(serviceName))
	if countError != nil {
		return runtime.InstanceUnknown
	}
	if !counted {
		_, declared, declaredError := nodeAgent.readFact(ctx, types.KeyDesiredServiceImage(serviceName))
		if declaredError != nil || declared {
			return runtime.InstanceUnknown
		}
		return runtime.InstanceFinished
	}
	count, countError := strconv.Atoi(string(countFact.Value))
	switch {
	case countError != nil:
		return runtime.InstanceUnknown
	case ordinal < count:
		return runtime.InstanceMayRun
	}
	return runtime.InstanceFinished
}

// readFact reads one fact; a missing one is not an error.
func (nodeAgent *Agent) readFact(ctx context.Context, key string) (store.Fact, bool, error) {
	fact, readError := nodeAgent.store.Get(ctx, key)
	if errors.Is(readError, store.ErrKeyNotFound) {
		return store.Fact{}, false, nil
	}
	if readError != nil {
		return store.Fact{}, false, readError
	}
	return *fact, true, nil
}

// publishNetworkLeftovers writes the fact when it changes and deletes it when nothing is left. Only this agent
// writes it, so its copy is the current one; a failed write is repeated next cycle.
func (nodeAgent *Agent) publishNetworkLeftovers(ctx context.Context, leftovers types.NetworkLeftovers) {
	if !nodeAgent.networkLeftoversRead {
		fact, readError := nodeAgent.store.Get(ctx, types.KeyObservedNodeNetworkLeftovers(nodeAgent.nodeID))
		if readError != nil && !errors.Is(readError, store.ErrKeyNotFound) {
			return
		}
		nodeAgent.networkLeftoversRead = true
		if readError == nil {
			nodeAgent.networkLeftoversStored = fact.Value
		}
	}
	var wanted []byte
	if !leftovers.Empty() {
		wanted = leftovers.Encode()
	}
	if bytes.Equal(wanted, nodeAgent.networkLeftoversStored) {
		return
	}
	var writeError error
	if wanted == nil {
		writeError = nodeAgent.store.Delete(ctx, types.KeyObservedNodeNetworkLeftovers(nodeAgent.nodeID))
	} else {
		_, writeError = nodeAgent.store.Put(ctx, types.KeyObservedNodeNetworkLeftovers(nodeAgent.nodeID), wanted)
	}
	if writeError != nil && !errors.Is(writeError, store.ErrKeyNotFound) {
		logging.Default().Error("failed to publish the leftover networks", "agent", nodeAgent.nodeID, "error", writeError.Error())
		return
	}
	nodeAgent.networkLeftoversStored = wanted
}
