// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/boyadzhievb/ccattler/store"
)

// instance_keys.go is the one definition of an instance's keys, used by
// instance GC, /api/gc and the tenant garbage collector, and the one fenced
// deletion /api/gc and the collector share (M296 D12).

// InstanceKeys are the keys of one instance, split by how a deletion guards
// them.
type InstanceKeys struct {
	ScannedFacts  []store.Fact // ScannedFacts are the instance's scanned facts, compared at their scanned revision
	UnguardedKeys []string     // UnguardedKeys are deleted without a compare: the allocation and the node index (D7)
}

// AllKeys returns every key of the instance, scanned first.
func (instanceKeys InstanceKeys) AllKeys() []string {
	allKeys := make([]string, 0, len(instanceKeys.ScannedFacts)+len(instanceKeys.UnguardedKeys))
	for _, scannedFact := range instanceKeys.ScannedFacts {
		allKeys = append(allKeys, scannedFact.Key)
	}
	return append(allKeys, instanceKeys.UnguardedKeys...)
}

// SelectInstanceKeys selects instanceID's keys from scannedFacts: the root
// observed/instance/{id} and its observed/instance/{id}/… facts, every
// derived/instance/{id}/… fact (the job marker included) and
// placement/instance/{id}, all at exact boundaries; plus, unguarded,
// network/allocation/{id} and placement/node/{node}/{id} for its placement.
func SelectInstanceKeys(instanceID string, scannedFacts []store.Fact) InstanceKeys {
	observedRoot, derivedPrefix := KeyObservedInstance(instanceID), ScanDerivedInstances+instanceID+"/"
	placementKey := KeyPlacementInstance(instanceID)
	var instanceKeys InstanceKeys
	placedNodeID := ""
	for _, scannedFact := range scannedFacts {
		factKey := scannedFact.Key
		switch {
		case factKey == observedRoot, strings.HasPrefix(factKey, observedRoot+"/"), strings.HasPrefix(factKey, derivedPrefix):
			instanceKeys.ScannedFacts = append(instanceKeys.ScannedFacts, scannedFact)
		case factKey == placementKey:
			instanceKeys.ScannedFacts = append(instanceKeys.ScannedFacts, scannedFact)
			placedNodeID = string(scannedFact.Value)
		}
	}
	instanceKeys.UnguardedKeys = append(instanceKeys.UnguardedKeys, KeyNetworkAllocation(instanceID))
	if placedNodeID != "" {
		instanceKeys.UnguardedKeys = append(instanceKeys.UnguardedKeys, KeyPlacementNodeInstance(placedNodeID, instanceID))
	}
	return instanceKeys
}

// ErrInstanceChangedSinceScan reports a fenced deletion whose compares
// failed: a key changed after the scan, so the instance was left whole.
var ErrInstanceChangedSinceScan = errors.New("instance changed since the scan")

// errInstanceTooLargeToDelete reports an instance with more keys than one
// transaction holds: it is left whole, never split. Callers log it as any
// other failed deletion, so it is not exported (M296 D15).
var errInstanceTooLargeToDelete = errors.New("instance too large for one transaction")

// DeleteInstanceFenced deletes all of an instance's keys in one transaction,
// each scanned key compared at its scanned revision. A size over the
// transaction limit, a failed compare or a store error leaves the instance
// whole and is returned; it never splits the deletion or deletes key by key.
func DeleteInstanceFenced(ctx context.Context, factStore store.StateStore, instanceKeys InstanceKeys) error {
	compares, deletes := store.BuildFencedDeletion(instanceKeys.ScannedFacts, instanceKeys.UnguardedKeys)
	if operationCount := len(compares) + len(deletes); operationCount > store.TransactionOperationLimit {
		return fmt.Errorf("%w: %d operations, limit %d", errInstanceTooLargeToDelete, operationCount, store.TransactionOperationLimit)
	}
	succeeded, transactionError := factStore.Transaction(ctx, compares, deletes, nil)
	if transactionError != nil {
		return transactionError
	}
	if !succeeded {
		return ErrInstanceChangedSinceScan
	}
	return nil
}
