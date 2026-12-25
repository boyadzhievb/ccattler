// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"testing"

	"github.com/boyadzhievb/ccattler/types"
)

// TestDebugNodeIDIgnoresVolumeConflicts: a volume named "debug_address" does not become a node.
func TestDebugNodeIDIgnoresVolumeConflicts(t *testing.T) {
	if nodeID := extractNodeIDFromDebugKey(types.KeyObservedNodeVolumeConflict("node-1", "debug_address")); nodeID != "" {
		t.Errorf("node ID = %q for a volume conflict key, want none", nodeID)
	}
	if nodeID := extractNodeIDFromDebugKey(types.KeyObservedNodeDebugAddress("node-1")); nodeID != "node-1" {
		t.Errorf("node ID = %q, want node-1", nodeID)
	}
}
