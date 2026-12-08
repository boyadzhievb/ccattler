// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"slices"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// TestGCInstanceKeysIncludeNetworkAllocation: M267 review round 5 B3. The
// on-demand GC deletes network/allocation/{id} with the instance tree; since
// M296 D12 it selects keys with the shared types.SelectInstanceKeys.
func TestGCInstanceKeysIncludeNetworkAllocation(t *testing.T) {
	instanceKeys := types.SelectInstanceKeys("old-abc", []store.Fact{{Key: types.KeyPlacementInstance("old-abc"), Value: []byte("node02")}})
	if !slices.Contains(instanceKeys.UnguardedKeys, types.KeyNetworkAllocation("old-abc")) {
		t.Errorf("the selected keys %v lack %s", instanceKeys.UnguardedKeys, types.KeyNetworkAllocation("old-abc"))
	}
}
