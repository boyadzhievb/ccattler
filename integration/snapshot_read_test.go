// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package integration

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// removedInstanceID is the stopped instance instance GC deletes during the
// scheduler's read in the M262 interleaving test.
const removedInstanceID = "web-stopped-1"

// instanceRemovalDuringReadStore wraps the store the scheduler's runner uses.
// Once, during the scheduler's read, it commits instance GC's one-transaction
// deletion of removedInstanceID (its observed facts and controller_stopped
// marker). It records every committed key that unplaces or places that
// instance, synchronously with the commit.
type instanceRemovalDuringReadStore struct {
	store.StateStore
	// armed is true until the deletion has been injected.
	armed atomic.Bool
	// deletionsDuringRead counts deletions committed inside a read call.
	deletionsDuringRead atomic.Int32
	// readsAfterDeletion counts read calls that started after the deletion.
	readsAfterDeletion atomic.Int32
	// forbiddenWriteMutex guards forbiddenWrites.
	forbiddenWriteMutex sync.Mutex
	// forbiddenWrites lists committed keys that unplace or place the removed instance.
	forbiddenWrites []string
}

// deleteStoppedInstanceOnce commits instance GC's deletion of the stopped
// instance in one transaction, the first time it is called.
func (removalStore *instanceRemovalDuringReadStore) deleteStoppedInstanceOnce(ctx context.Context) {
	if !removalStore.armed.CompareAndSwap(true, false) {
		return
	}
	committed, transactionError := removalStore.StateStore.Transaction(ctx, nil, []store.Op{
		{Type: store.OpDelete, Key: types.KeyObservedInstanceService(removedInstanceID)},
		{Type: store.OpDelete, Key: types.KeyObservedInstanceState(removedInstanceID)},
		{Type: store.OpDelete, Key: types.KeyDerivedInstanceControllerStopped(removedInstanceID)},
	}, nil)
	if transactionError == nil && committed {
		removalStore.deletionsDuringRead.Add(1)
	}
}

// countReadAfterDeletion records a read call that starts after the deletion.
func (removalStore *instanceRemovalDuringReadStore) countReadAfterDeletion() {
	if removalStore.deletionsDuringRead.Load() > 0 {
		removalStore.readsAfterDeletion.Add(1)
	}
}

// ScanWithRevision injects the deletion between the per-prefix reads of
// observed/instance/ and derived/instance/ (the M262 case, before M265).
func (removalStore *instanceRemovalDuringReadStore) ScanWithRevision(ctx context.Context, prefix string) (*store.ScanResult, error) {
	if prefix == types.ScanObservedInstances {
		removalStore.countReadAfterDeletion()
	}
	if prefix == types.ScanDerivedInstances {
		removalStore.deleteStoppedInstanceOnce(ctx)
	}
	return removalStore.StateStore.ScanWithRevision(ctx, prefix)
}

// ScanPrefixesAtOneRevision injects the deletion concurrently with the one
// snapshot read and waits for it before returning.
func (removalStore *instanceRemovalDuringReadStore) ScanPrefixesAtOneRevision(ctx context.Context, prefixes []string) (*store.ScanResult, error) {
	removalStore.countReadAfterDeletion()
	var concurrentDeletion sync.WaitGroup
	concurrentDeletion.Add(1)
	go func() {
		defer concurrentDeletion.Done()
		removalStore.deleteStoppedInstanceOnce(ctx)
	}()
	scanResult, scanError := removalStore.StateStore.ScanPrefixesAtOneRevision(ctx, prefixes)
	concurrentDeletion.Wait()
	return scanResult, scanError
}

// Transaction delegates and, when it commits, records any put that unplaces
// or places the removed instance.
func (removalStore *instanceRemovalDuringReadStore) Transaction(ctx context.Context, compares []store.Compare, onSuccess []store.Op, onFailure []store.Op) (bool, error) {
	committed, transactionError := removalStore.StateStore.Transaction(ctx, compares, onSuccess, onFailure)
	if transactionError != nil || !committed {
		return committed, transactionError
	}
	removalStore.forbiddenWriteMutex.Lock()
	defer removalStore.forbiddenWriteMutex.Unlock()
	for _, operation := range onSuccess {
		if operation.Type == store.OpPut && isRemovedInstanceSchedulingKey(operation.Key) {
			removalStore.forbiddenWrites = append(removalStore.forbiddenWrites, operation.Key)
		}
	}
	return committed, transactionError
}

// isRemovedInstanceSchedulingKey reports whether key unplaces or places
// removedInstanceID.
func isRemovedInstanceSchedulingKey(key string) bool {
	return strings.HasPrefix(key, types.ScanDerivedSchedulerUnplaced+removedInstanceID+"/") ||
		key == types.KeyPlacementInstance(removedInstanceID) ||
		(strings.HasPrefix(key, types.PrefixPlacement+"/node/") && strings.HasSuffix(key, "/"+removedInstanceID))
}

// TestSchedulerNeverActsOnInstanceRemovedDuringItsRead runs the real scheduler
// under the real runner while instance GC's deletion of a stopped instance and
// its controller_stopped marker commits during the scheduler's read (the M262
// testbed case). The scheduler must never unplace or place that instance.
func TestSchedulerNeverActsOnInstanceRemovedDuringItsRead(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	memoryStore := store.NewMemoryStore()
	memoryStore.Put(ctx, types.KeyEffectiveServiceInstances("web"), []byte("1"))
	memoryStore.Put(ctx, types.KeyObservedInstanceService(removedInstanceID), []byte("web"))
	memoryStore.Put(ctx, types.KeyObservedInstanceState(removedInstanceID), []byte(types.InstancePending))
	memoryStore.Put(ctx, types.KeyDerivedInstanceControllerStopped(removedInstanceID), []byte("true"))

	removalStore := &instanceRemovalDuringReadStore{StateStore: memoryStore}
	removalStore.armed.Store(true)
	controllerRunner := controllers.NewRunner(removalStore, newTestScheduler())
	controllerRunner.SetDebounce(10 * time.Millisecond)
	startRunner(t, memoryStore, ctx, cancel, controllerRunner)

	waitFor(t, 5*time.Second, "deletion injected during a read, a later scheduler read, and no unplaced or placement write", func() bool {
		if removalStore.deletionsDuringRead.Load() != 1 || removalStore.readsAfterDeletion.Load() == 0 {
			return false
		}
		removalStore.forbiddenWriteMutex.Lock()
		defer removalStore.forbiddenWriteMutex.Unlock()
		if len(removalStore.forbiddenWrites) > 0 {
			t.Errorf("scheduler acted on instance %s removed during its read: wrote %v",
				removedInstanceID, removalStore.forbiddenWrites)
		}
		return true
	})
}
