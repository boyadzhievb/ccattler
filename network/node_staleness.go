// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package network

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// NodeStalenessThreshold is how long after a node's last heartbeat it is stale, and the data plane and the
// gate proxy send nothing to it. Longer than a heartbeat interval so that jitter and leader elections do not
// count, shorter than the node-failure lease timeout so that traffic moves before rescheduling.
const NodeStalenessThreshold = 30 * time.Second

// StaleNodes returns how long each stale node has been without a heartbeat. The local node is never stale,
// nor is one whose heartbeat cannot be parsed. An error means the heartbeats could not be read.
func StaleNodes(ctx context.Context, factStore store.StateStore, localNodeID string, now time.Time) (map[string]time.Duration, error) {
	leaseFacts, scanError := factStore.Scan(ctx, types.ScanLeaseNodes)
	if scanError != nil {
		return nil, fmt.Errorf("scanning node heartbeats: %w", scanError)
	}
	staleNodes := make(map[string]time.Duration)
	for _, leaseFact := range leaseFacts {
		nodeID := strings.TrimPrefix(leaseFact.Key, types.ScanLeaseNodes)
		heartbeatMillis, parseError := strconv.ParseInt(string(leaseFact.Value), 10, 64)
		if nodeID == localNodeID || parseError != nil {
			continue
		}
		if silence := now.Sub(time.UnixMilli(heartbeatMillis)); silence > NodeStalenessThreshold {
			staleNodes[nodeID] = silence
		}
	}
	return staleNodes, nil
}
