// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"context"
	"fmt"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// ConvertNodeStates moves `disabled` and `draining` from a node's observed state, where earlier
// versions kept them, into its administrative state (M370 D9). Running it again changes nothing.
// Returns how many nodes it converted.
func ConvertNodeStates(ctx context.Context, factStore store.StateStore) (int, error) {
	nodeFacts, scanError := factStore.Scan(ctx, types.ScanObservedNodes)
	if scanError != nil {
		return 0, fmt.Errorf("scan %s: %w", types.ScanObservedNodes, scanError)
	}
	convertedCount := 0
	for _, fact := range nodeFacts {
		converted, conversionError := types.ConvertOldNodeState(ctx, factStore, fact)
		if conversionError != nil {
			return convertedCount, fmt.Errorf("convert the node state %s: %w", fact.Key, conversionError)
		}
		if converted {
			convertedCount++
		}
	}
	return convertedCount, nil
}
