// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"slices"
	"testing"

	"github.com/boyadzhievb/ccattler/types"
)

// TestGCInstanceKeysIncludeNetworkAllocation: M267 review round 5 B3. The
// on-demand GC deletes network/allocation/{id} with the instance tree.
func TestGCInstanceKeysIncludeNetworkAllocation(t *testing.T) {
	instanceKeys := collectInstanceFactKeys("old-abc", nil, nil, nil, map[string]string{"old-abc": "node02"})
	if !slices.Contains(instanceKeys.unguardedKeys, types.KeyNetworkAllocation("old-abc")) {
		t.Errorf("collectInstanceFactKeys %v lacks %s", instanceKeys.unguardedKeys, types.KeyNetworkAllocation("old-abc"))
	}
}
