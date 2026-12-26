// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/cloud"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// TestTerminatedMachineNodeStaysUnreachable: a heartbeat does not make a node alive whose own cloud
// machine is recorded terminated; another node's terminated machine does not count (M370 D10).
func TestTerminatedMachineNodeStaysUnreachable(t *testing.T) {
	heartbeat := strconv.FormatInt(time.Now().UnixMilli(), 10)
	facts := []store.Fact{
		{Key: types.KeyObservedCloudInstanceState("gone"), Value: []byte(cloud.InstanceStateTerminated)},
		{Key: types.KeyLeaseNode("node-1"), Value: []byte(heartbeat)},
		{Key: types.KeyLeaseNode("node-2"), Value: []byte(heartbeat)},
		{Key: types.KeyObservedNodeState("node-1"), Value: []byte(types.NodeUnreachable)},
		{Key: testKeyObservedNodeProviderInstanceID("node-1"), Value: []byte("gone")},
		{Key: types.KeyObservedNodeState("node-2"), Value: []byte(types.NodeUnreachable)},
		{Key: testKeyObservedNodeProviderInstanceID("node-2"), Value: []byte("running")},
	}
	store.SortFacts(facts)

	changes, reconcileError := NewNodeFailureController().Reconcile(context.Background(), facts)

	if reconcileError != nil || len(changes) != 1 || changes[0].Key != types.KeyObservedNodeState("node-2") {
		t.Errorf("changes %v, %v; want only node-2 alive again", changes, reconcileError)
	}
}
