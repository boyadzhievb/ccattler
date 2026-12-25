// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// TestDescribeNodeShowsNetworkLeftovers: cca describe node names what the node could not release (M360 D11).
func TestDescribeNodeShowsNetworkLeftovers(t *testing.T) {
	ctx := context.Background()
	factStore := store.NewMemoryStore()
	t.Cleanup(func() { _ = factStore.Close() })
	leftovers := types.NetworkLeftovers{Failed: 1, Entries: []types.NetworkLeftover{{Name: "old-a", Reason: "plugin hangs"}}}
	if writeError := types.WriteNode(ctx, factStore, types.Node{ID: "node-1", State: types.NodeAlive}); writeError != nil {
		t.Fatal(writeError)
	}
	if _, putError := factStore.Put(ctx, types.KeyObservedNodeNetworkLeftovers("node-1"), leftovers.Encode()); putError != nil {
		t.Fatal(putError)
	}
	describe, describeError := buildNodeDescribe(ctx, factStore, types.NewEventLog(factStore, 10), "node-1")
	if describeError != nil {
		t.Fatal(describeError)
	}
	shown := describe.NetworkLeftovers
	if shown == nil || shown.Failed != 1 || len(shown.Entries) != 1 || shown.Entries[0].Name != "old-a" {
		t.Errorf("leftovers %+v", shown)
	}
}
