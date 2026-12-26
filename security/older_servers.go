// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// older_servers.go answers which running servers are of a version without the node's administrative
// state. Leadership and the node commands wait for them (M370 D12).
package security

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// OlderServers returns, in order, the IDs of the other servers whose live report does not say that
// they know the administrative state, or cannot be decoded. ownNodeID's report is not looked at.
func OlderServers(ctx context.Context, factStore store.StateStore, ownNodeID string) ([]string, error) {
	reportFacts, scanError := factStore.Scan(ctx, types.ScanObservedKeyringReplicas)
	if scanError != nil {
		return nil, fmt.Errorf("read the server reports: %w", scanError)
	}
	var olderServerIDs []string
	for _, reportFact := range reportFacts {
		serverID := strings.TrimPrefix(reportFact.Key, types.ScanObservedKeyringReplicas)
		var report keyringReplicaReport
		if serverID != ownNodeID && (json.Unmarshal(reportFact.Value, &report) != nil || !report.NodeAdministrativeState) {
			olderServerIDs = append(olderServerIDs, serverID)
		}
	}
	return olderServerIDs, nil
}
