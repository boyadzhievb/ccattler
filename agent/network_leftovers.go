// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// network_leftovers.go runs the runtime's sweep of leftover container networks once per cycle and keeps
// observed/node/{node}/network_leftovers (M360 D11).
package agent

import (
	"bytes"
	"context"
	"errors"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// sweepNetworkLeftovers releases a few leftover networks and publishes what is left.
func (nodeAgent *Agent) sweepNetworkLeftovers(ctx context.Context, incarnations map[string]instanceIncarnation) {
	sweeper, sweeps := nodeAgent.runtime.(runtime.NetworkSweeper)
	if !sweeps {
		return
	}
	// The incarnations were read for every placement of this node, so they name all placed instances.
	placedInstances := make(map[string]bool, len(incarnations))
	for instanceID := range incarnations {
		placedInstances[instanceID] = true
	}
	leftovers, known := sweeper.SweepNetworkLeftovers(ctx, placedInstances)
	if known {
		nodeAgent.publishNetworkLeftovers(ctx, leftovers)
	}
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
