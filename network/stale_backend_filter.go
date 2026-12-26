// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package network

import (
	"context"
	"sync"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// staleBackendCacheTTL is how long the gate proxy uses one reading of the node facts.
const staleBackendCacheTTL = time.Second

// staleBackendReadTimeout bounds a read of the node facts, which other requests wait for.
const staleBackendReadTimeout = 2 * time.Second

// staleBackendFilter leaves out endpoints of instances on stale nodes. It reads the node facts at most once
// per staleBackendCacheTTL, however many requests ask.
type staleBackendFilter struct {
	mutex         sync.Mutex               // mutex lets one request read while the others wait for its result
	expiresAt     time.Time                // expiresAt is when the reading is too old
	staleNodes    map[string]time.Duration // staleNodes are the nodes without a heartbeat
	instanceNodes map[string]string        // instanceNodes caches the node of each instance asked for, "" unknown
}

// reachableEndpoints returns the endpoints without those of instances known to be on a stale node. An
// instance with no known node, and any read error, keep the endpoint, as in the data plane (M356).
func (filter *staleBackendFilter) reachableEndpoints(ctx context.Context, factStore store.StateStore, localNodeID string,
	now time.Time, endpoints []types.Endpoint) []types.Endpoint {
	if factStore == nil {
		return endpoints
	}
	// The reading serves other requests too, so one that is cancelled must not spoil it.
	readContext, cancelRead := context.WithTimeout(context.WithoutCancel(ctx), staleBackendReadTimeout)
	defer cancelRead()

	filter.mutex.Lock()
	defer filter.mutex.Unlock()
	if !now.Before(filter.expiresAt) {
		staleNodes, readError := StaleNodes(readContext, factStore, localNodeID, now)
		if readError != nil {
			logging.Default().Warn("gate proxy: keeping every backend", "error", readError.Error())
		}
		filter.staleNodes, filter.instanceNodes = staleNodes, make(map[string]string)
		filter.expiresAt = now.Add(staleBackendCacheTTL)
	}
	if len(filter.staleNodes) == 0 {
		return endpoints
	}

	reachable := make([]types.Endpoint, 0, len(endpoints))
	for _, endpoint := range endpoints {
		nodeID, known := filter.instanceNodes[endpoint.InstanceID]
		if !known {
			if nodeFact, getError := factStore.Get(readContext, types.KeyObservedInstanceNode(endpoint.InstanceID)); getError == nil {
				nodeID = string(nodeFact.Value)
			}
			filter.instanceNodes[endpoint.InstanceID] = nodeID
		}
		if _, stale := filter.staleNodes[nodeID]; !stale {
			reachable = append(reachable, endpoint)
		}
	}
	return reachable
}
