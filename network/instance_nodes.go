// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package network

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// ObservedInstanceNodes returns the observed node of each instance that has one, in as few snapshot reads
// as the store allows. A failed read leaves only its own instances out and is reported in the error.
func ObservedInstanceNodes(ctx context.Context, factStore store.StateStore, instanceIDs []string) (map[string]string, error) {
	uniqueIDs := slices.Compact(slices.Sorted(slices.Values(instanceIDs)))
	instanceNodes := make(map[string]string, len(uniqueIDs))
	var readErrors []error
	for batchIDs := range slices.Chunk(uniqueIDs, store.MaxPrefixesPerSnapshotRead) {
		nodeKeys := make([]string, 0, len(batchIDs))
		instanceByKey := make(map[string]string, len(batchIDs))
		for _, instanceID := range batchIDs {
			nodeKey := types.KeyObservedInstanceNode(instanceID)
			nodeKeys = append(nodeKeys, nodeKey)
			instanceByKey[nodeKey] = instanceID
		}
		scanResult, scanError := factStore.ScanPrefixesAtOneRevision(ctx, nodeKeys)
		if scanError != nil {
			readErrors = append(readErrors, fmt.Errorf("reading the nodes of %d instances: %w", len(batchIDs), scanError))
			continue
		}
		for _, nodeFact := range scanResult.Facts {
			// A prefix also returns longer keys; only the exact key is the instance's node.
			if instanceID, isNodeKey := instanceByKey[nodeFact.Key]; isNodeKey {
				instanceNodes[instanceID] = string(nodeFact.Value)
			}
		}
	}
	return instanceNodes, errors.Join(readErrors...)
}
