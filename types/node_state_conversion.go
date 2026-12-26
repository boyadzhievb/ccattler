// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// node_state_conversion.go converts one node an earlier version left `disabled` or `draining` in
// its observed state. The server's start and every node command use it (M370 D9).
package types

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/store"
)

// DefaultNodeLeaseTimeout is how long after its last heartbeat a node counts as unreachable. It
// tolerates image pulls, network configuration and cgroup setup that take tens of seconds.
const DefaultNodeLeaseTimeout = 30 * time.Second

// ErrNodeChangedDuringConversion means a node changed between the read and the write of its
// conversion; the caller reads it again.
var ErrNodeChangedDuringConversion = errors.New("the node changed during the conversion")

// ConvertOldNodeState moves the old value of an observed/node/{id}/state fact into the node's
// administrative state, in one transaction guarded by the revisions read: the old decision unless
// one is recorded already, and what the node reports by its heartbeat. False: nothing old there.
func ConvertOldNodeState(ctx context.Context, factStore store.StateStore, oldState store.Fact) (bool, error) {
	nodeID, field, _ := strings.Cut(strings.TrimPrefix(oldState.Key, ScanObservedNodes), "/")
	decision := NodeAdministrativeState(oldState.Value)
	if field != nodeLivenessField || (decision != NodeAdministrativeDisabled && decision != NodeAdministrativeDraining) {
		return false, nil
	}
	decisionKey := KeyDesiredNodeAdministrativeState(nodeID)
	compares := []store.Compare{{Key: oldState.Key, Revision: oldState.Revision}}
	var operations []store.Op
	recorded, getError := factStore.Get(ctx, decisionKey)
	switch {
	case errors.Is(getError, store.ErrKeyNotFound):
		compares = append(compares, store.Compare{Key: decisionKey})
		operations = append(operations, store.Op{Type: store.OpPut, Key: decisionKey, Value: oldState.Value})
	case getError != nil:
		return false, getError
	default:
		compares = append(compares, store.Compare{Key: decisionKey, Revision: recorded.Revision})
	}
	liveness, livenessError := livenessByHeartbeat(ctx, factStore, nodeID)
	if livenessError != nil {
		return false, livenessError
	}
	operations = append(operations, store.Op{Type: store.OpPut, Key: oldState.Key, Value: []byte(liveness)})
	committed, transactionError := factStore.Transaction(ctx, compares, operations, nil)
	if transactionError != nil {
		return false, transactionError
	}
	if !committed {
		return false, ErrNodeChangedDuringConversion
	}
	logging.Default().Info("node state converted", "node", nodeID, "administrative_state", string(decision))
	return true, nil
}

// livenessByHeartbeat is `alive` for a heartbeat within the lease timeout, else `unreachable`.
func livenessByHeartbeat(ctx context.Context, factStore store.StateStore, nodeID string) (NodeState, error) {
	heartbeat, getError := factStore.Get(ctx, KeyLeaseNode(nodeID))
	if errors.Is(getError, store.ErrKeyNotFound) {
		return NodeUnreachable, nil
	}
	if getError != nil {
		return "", getError
	}
	heartbeatMillis, parseError := strconv.ParseInt(string(heartbeat.Value), 10, 64)
	if parseError != nil || time.Since(time.UnixMilli(heartbeatMillis)) > DefaultNodeLeaseTimeout {
		return NodeUnreachable, nil
	}
	return NodeAlive, nil
}
