// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// service_withdrawal.go takes a stopping agent's instances out of service before their network and containers
// are removed (M379 D2, D3).
package agent

import (
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/types"
)

const (
	// agentStopWithdrawalLimit bounds the withdrawal at the agent's stop: the writes and the wait together.
	agentStopWithdrawalLimit = 5 * time.Second

	// endpointRemovalSettleTime is waited after the endpoints are gone, for other nodes' rules, which a node cannot
	// see. Covers the longest delay measured on an overloaded eBPF node, about 3.6 s; not enough for iptables with
	// many services (M380). The withdrawal limit shortens it when the endpoints take longer than about 1 s to go.
	endpointRemovalSettleTime = 4 * time.Second

	// endpointRemovalPollInterval is the pause between two looks for the endpoints.
	endpointRemovalPollInterval = 100 * time.Millisecond

	// pendingRecordWorkers is how many instances are recorded as pending at a time. One record takes five store
	// calls: one after another, a slow store or a full node used up the withdrawal limit; 50 does 100 in 2 rounds,
	// so that the full settle time fits into the limit.
	pendingRecordWorkers = 50
)

// withdrawFromService records the node's running and starting instances as pending, those with an endpoint
// first, and waits until none has one and the other nodes had time to follow. At most agentStopWithdrawalLimit.
func (nodeAgent *Agent) withdrawFromService(ctx context.Context) {
	ctx, cancelWithdrawal := context.WithTimeout(ctx, agentStopWithdrawalLimit)
	defer cancelWithdrawal()
	scanPrefix := types.ScanPlacementsForNode(nodeAgent.nodeID)
	placements, scanError := nodeAgent.store.Scan(ctx, scanPrefix)
	if scanError != nil {
		logging.Default().Error("cannot read the placements, instances stay in service",
			"agent", nodeAgent.nodeID, "error", scanError.Error())
		return
	}
	placed := make(map[string]bool, len(placements))
	for _, placementFact := range placements {
		placed[strings.TrimPrefix(placementFact.Key, scanPrefix)] = true
	}
	endpointed, endpointsRead := nodeAgent.endpointedInstances(ctx, placed) // before the writes remove them
	recorded := make(chan struct{})
	go func() {
		defer close(recorded)
		nodeAgent.recordPendingConcurrently(ctx, endpointedFirst(placed, endpointed),
			types.PendingReasonAgentStopping, pendingRecordWorkers)
	}()
	// The wait runs beside the writes: an instance without an endpoint does not hold it up.
	if !endpointsRead || len(endpointed) > 0 {
		nodeAgent.awaitEndpointRemoval(ctx, placed)
	}
	<-recorded
}

// endpointedFirst orders the instances for recording: those with an endpoint, then the others, each by ID.
func endpointedFirst(instanceIDs map[string]bool, endpointed map[string]bool) []string {
	ordered := slices.Sorted(maps.Keys(instanceIDs))
	slices.SortStableFunc(ordered, func(first, second string) int {
		switch {
		case endpointed[first] == endpointed[second]:
			return 0
		case endpointed[first]:
			return -1
		}
		return 1
	})
	return ordered
}

// recordPendingConcurrently records the instances, workers at a time, taking them in the given order, and
// returns when every write has returned: the sorted IDs of those that could not be read or written.
func (nodeAgent *Agent) recordPendingConcurrently(ctx context.Context, instanceIDs []string, reason types.PendingReason,
	workers int) []string {
	queue := make(chan string, len(instanceIDs))
	for _, instanceID := range instanceIDs {
		queue <- instanceID
	}
	close(queue)
	failures := make(chan string, len(instanceIDs))
	var recording sync.WaitGroup
	for range min(workers, len(instanceIDs)) {
		recording.Go(func() {
			for instanceID := range queue {
				if !nodeAgent.recordPendingWithReason(ctx, instanceID, reason) {
					failures <- instanceID
				}
			}
		})
	}
	recording.Wait()
	close(failures)
	var failed []string
	for instanceID := range failures {
		failed = append(failed, instanceID)
	}
	slices.Sort(failed)
	return failed
}

// endpointedInstances returns those of the instances that have an endpoint; false when that cannot be read.
func (nodeAgent *Agent) endpointedInstances(ctx context.Context, instanceIDs map[string]bool) (map[string]bool, bool) {
	endpoints, scanError := nodeAgent.store.Scan(ctx, types.ScanEndpoints)
	if scanError != nil {
		return nil, false
	}
	endpointed := make(map[string]bool)
	for _, endpoint := range endpoints {
		if _, instanceID, _, isEndpoint := types.SplitServiceEndpointKey(endpoint.Key); isEndpoint && instanceIDs[instanceID] {
			endpointed[instanceID] = true
		}
	}
	return endpointed, true
}

// mayHaveEndpoint reports whether one of the instances has an endpoint; yes when that cannot be read.
func (nodeAgent *Agent) mayHaveEndpoint(ctx context.Context, instanceIDs map[string]bool) bool {
	endpointed, endpointsRead := nodeAgent.endpointedInstances(ctx, instanceIDs)
	return !endpointsRead || len(endpointed) > 0
}

// awaitEndpointRemoval returns endpointRemovalSettleTime after the last endpoint of the instances is gone, or
// when the context ends.
func (nodeAgent *Agent) awaitEndpointRemoval(ctx context.Context, instanceIDs map[string]bool) {
	pollTicker := time.NewTicker(endpointRemovalPollInterval)
	defer pollTicker.Stop()
	for nodeAgent.mayHaveEndpoint(ctx, instanceIDs) {
		select {
		case <-ctx.Done():
			logging.Default().Warn("endpoints of this node's instances are still there, stopping anyway", "agent", nodeAgent.nodeID)
			return
		case <-pollTicker.C:
		}
	}
	select {
	case <-ctx.Done():
		logging.Default().Warn("endpoints are gone but the settle time cut short, other nodes may still send connections",
			"agent", nodeAgent.nodeID)
	case <-time.After(endpointRemovalSettleTime):
	}
}
