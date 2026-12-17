// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/storage"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

const (
	// attachmentOtherNodeID is the second node the M320 attachment tests use.
	attachmentOtherNodeID = "node-2"

	// attachmentBarrierTimeout bounds how long a held commit or a waiting test goroutine waits; it only
	// ends a test that would otherwise hang, it never orders events.
	attachmentBarrierTimeout = 10 * time.Second

	// attachmentCycleLimit bounds the cycles a test runs while it waits for an event.
	attachmentCycleLimit = 10
)

// volumeRecordEntry is one key of a volume record as a snapshot holds it.
type volumeRecordEntry struct {
	value    string // value is the stored value.
	revision int64  // revision is the store revision of the last write of the key.
}

// snapshotVolumeRecord returns every key of the volume record, root and keys
// below it, with value and revision, so a test can compare it key by key.
func snapshotVolumeRecord(t *testing.T, factStore store.StateStore, volumeName string) map[string]volumeRecordEntry {
	t.Helper()
	snapshot := make(map[string]volumeRecordEntry)
	rootKey := types.KeyObservedVolume(volumeName)
	if rootFact, getError := factStore.Get(context.Background(), rootKey); getError == nil {
		snapshot[rootKey] = volumeRecordEntry{value: string(rootFact.Value), revision: rootFact.Revision}
	} else if !errors.Is(getError, store.ErrKeyNotFound) {
		t.Fatal(getError)
	}
	facts, scanError := factStore.Scan(context.Background(), rootKey+"/")
	if scanError != nil {
		t.Fatal(scanError)
	}
	for _, fact := range facts {
		snapshot[fact.Key] = volumeRecordEntry{value: string(fact.Value), revision: fact.Revision}
	}
	return snapshot
}

// assertVolumeRecordUnchanged fails for every key whose value or revision differs between the snapshots,
// for every key added and every key removed.
func assertVolumeRecordUnchanged(t *testing.T, before map[string]volumeRecordEntry, after map[string]volumeRecordEntry) {
	t.Helper()
	for key, beforeEntry := range before {
		afterEntry, stillThere := after[key]
		switch {
		case !stillThere:
			t.Errorf("record key %s was removed (was %q)", key, beforeEntry.value)
		case afterEntry != beforeEntry:
			t.Errorf("record key %s changed: before %q at revision %d, after %q at revision %d",
				key, beforeEntry.value, beforeEntry.revision, afterEntry.value, afterEntry.revision)
		}
	}
	for key, afterEntry := range after {
		if _, wasThere := before[key]; !wasThere {
			t.Errorf("record key %s was added with %q", key, afterEntry.value)
		}
	}
}

// plantVolumeRecord stores the given keys (full store keys) as they are: the
// persisted state an older agent leaves. It does not reproduce how that state
// came about (M320 D4).
func plantVolumeRecord(t *testing.T, factStore store.StateStore, values map[string]string) {
	t.Helper()
	for key, value := range values {
		if _, putError := factStore.Put(context.Background(), key, []byte(value)); putError != nil {
			t.Fatal(putError)
		}
	}
}

// deleteVolumeKeys removes the given keys, as the state before M320 lacks them.
func deleteVolumeKeys(t *testing.T, factStore store.StateStore, keys ...string) {
	t.Helper()
	for _, key := range keys {
		if deleteError := factStore.Delete(context.Background(), key); deleteError != nil && !errors.Is(deleteError, store.ErrKeyNotFound) {
			t.Fatal(deleteError)
		}
	}
}

// newLocalPathAgentOnNode returns an agent of nodeID with the real local-path
// provider on a temp directory, and the volume directory its attach must record.
func newLocalPathAgentOnNode(t *testing.T, nodeID string, factStore store.StateStore, runtimeAdapter runtime.Runtime) (*Agent, string) {
	t.Helper()
	baseDirectory := t.TempDir()
	storageProvider, providerError := storage.NewLocalPathStorageProvider(baseDirectory)
	if providerError != nil {
		t.Fatal(providerError)
	}
	nodeAgent := New(nodeID, factStore, runtimeAdapter)
	nodeAgent.SetStorageProvider(storageProvider)
	return nodeAgent, filepath.Join(baseDirectory, attachRepairVolumeName)
}

// movePlacementTo moves the seeded instance's placement from its current node to nodeID and
// returns the revision of placement/node/{nodeID}/{instance}, as a scan would read it.
func movePlacementTo(t *testing.T, factStore store.StateStore, fromNodeID string, nodeID string) int64 {
	t.Helper()
	if deleteError := types.DeletePlacement(context.Background(), factStore, fromNodeID, volumeGateInstanceID); deleteError != nil {
		t.Fatal(deleteError)
	}
	if _, writeError := types.WritePlacement(context.Background(), factStore,
		types.Placement{InstanceID: volumeGateInstanceID, NodeID: nodeID}); writeError != nil {
		t.Fatal(writeError)
	}
	placementFact, readError := factStore.Get(context.Background(), types.KeyPlacementNodeInstance(nodeID, volumeGateInstanceID))
	if readError != nil {
		t.Fatal(readError)
	}
	return placementFact.Revision
}

// isAttachCommit reports whether the operations are the attachment of the volume: a put of
// state "attached". After M320 that is the one transaction of the attach.
func isAttachCommit(volumeName string) func([]store.Compare, []store.Op) bool {
	return func(_ []store.Compare, onSuccess []store.Op) bool {
		for _, operation := range onSuccess {
			if operation.Type == store.OpPut && operation.Key == types.KeyObservedVolumeState(volumeName) &&
				string(operation.Value) == string(types.VolumeAttached) {
				return true
			}
		}
		return false
	}
}

// isDetachCommit reports whether the operations put the volume's state "available".
func isDetachCommit(volumeName string) func([]store.Compare, []store.Op) bool {
	return func(_ []store.Compare, onSuccess []store.Op) bool {
		for _, operation := range onSuccess {
			if operation.Type == store.OpPut && operation.Key == types.KeyObservedVolumeState(volumeName) &&
				string(operation.Value) == string(types.VolumeAvailable) {
				return true
			}
		}
		return false
	}
}

// isHomeNodeCommit reports whether the operations put the volume's home node.
func isHomeNodeCommit(volumeName string) func([]store.Compare, []store.Op) bool {
	return func(_ []store.Compare, onSuccess []store.Op) bool {
		for _, operation := range onSuccess {
			if operation.Type == store.OpPut && operation.Key == types.KeyObservedVolumeHomeNode(volumeName) {
				return true
			}
		}
		return false
	}
}

// commitInterceptor runs a function before the first transaction that matches, once, and
// counts how often it matched. The function's error is the transaction's error.
type commitInterceptor struct {
	matches   func([]store.Compare, []store.Op) bool // matches selects the transactions to intercept.
	intercept func() error                           // intercept runs before the first matching transaction.
	fired     chan struct{}                          // fired is closed when the first matching transaction arrived.
	armed     bool                                   // armed is true until the first match.
}

// newCommitInterceptor returns an interceptor armed for the first transaction matching matches.
func newCommitInterceptor(matches func([]store.Compare, []store.Op) bool, intercept func() error) *commitInterceptor {
	return &commitInterceptor{matches: matches, intercept: intercept, fired: make(chan struct{}), armed: true}
}

// hook is the volumeFaultStore beforeTransaction hook of the interceptor.
func (interceptor *commitInterceptor) hook(compares []store.Compare, onSuccess []store.Op) error {
	if !interceptor.armed || !interceptor.matches(compares, onSuccess) {
		return nil
	}
	interceptor.armed = false
	close(interceptor.fired)
	return interceptor.intercept()
}

// hasFired reports whether a matching transaction reached the store.
func (interceptor *commitInterceptor) hasFired() bool {
	select {
	case <-interceptor.fired:
		return true
	default:
		return false
	}
}

// commitBarrier holds the first matching transaction of one agent until the test releases it.
type commitBarrier struct {
	matches func([]store.Compare, []store.Op) bool // matches selects the transaction to hold.
	arrived chan struct{}                          // arrived receives one value when the transaction is held.
	release chan struct{}                          // release is closed by the test to let the held transaction run.
	held    bool                                   // held is true once a transaction was held.
}

// newCommitBarrier returns a barrier for the first transaction matching matches.
func newCommitBarrier(matches func([]store.Compare, []store.Op) bool) *commitBarrier {
	return &commitBarrier{matches: matches, arrived: make(chan struct{}, 1), release: make(chan struct{})}
}

// hook holds the first matching transaction until release is closed. A hold that
// outlasts attachmentBarrierTimeout fails the transaction, so a broken test ends.
func (barrier *commitBarrier) hook(compares []store.Compare, onSuccess []store.Op) error {
	if barrier.held || !barrier.matches(compares, onSuccess) {
		return nil
	}
	barrier.held = true
	barrier.arrived <- struct{}{}
	select {
	case <-barrier.release:
		return nil
	case <-time.After(attachmentBarrierTimeout):
		return errors.New("commit barrier timed out")
	}
}

// runCyclesUntil runs reconciliation cycles one at a time until done reports true, at most
// attachmentCycleLimit; it returns whether done became true.
func runCyclesUntil(t *testing.T, nodeAgent *Agent, done func() bool) bool {
	t.Helper()
	for cycleIndex := 0; cycleIndex < attachmentCycleLimit; cycleIndex++ {
		runVolumeGateCycles(t, nodeAgent, 1)
		if done() {
			return true
		}
	}
	return false
}

// assertNoRuntimeStart fails when the runtime was asked to start the seeded instance.
func assertNoRuntimeStart(t *testing.T, gateRuntime *volumeGateRuntime) {
	t.Helper()
	if starts := gateRuntime.startCount(volumeGateInstanceID); starts != 0 {
		t.Errorf("runtime Start called %d times, want 0", starts)
	}
}

// statusReasonOfSeededInstance returns the status reason the agent published.
func statusReasonOfSeededInstance(factStore store.StateStore) string {
	return readFactValue(context.Background(), factStore, types.KeyObservedInstanceStatusReason(volumeGateInstanceID))
}

// assertSingleRecordTransaction fails unless the logged writes that touch the volume are exactly one
// transaction (no Put, no Delete, no second transaction).
func assertSingleRecordTransaction(t *testing.T, faultStore *volumeFaultStore) loggedStoreWrite {
	t.Helper()
	writes := faultStore.writesTouchingVolume(attachRepairVolumeName)
	if len(writes) != 1 || writes[0].kind != "transaction" {
		var described []string
		for _, write := range writes {
			described = append(described, write.kind+" "+strings.Join(write.keys, ","))
		}
		t.Fatalf("writes to the volume record = %d %v, want exactly one transaction", len(writes), described)
	}
	return writes[0]
}

// assertRecordValues fails for every key whose stored value is not the wanted one; an empty
// wanted value means the key must be absent.
func assertRecordValues(t *testing.T, factStore store.StateStore, wanted map[string]string) {
	t.Helper()
	for key, wantedValue := range wanted {
		fact, getError := factStore.Get(context.Background(), key)
		switch {
		case wantedValue == "" && getError == nil:
			t.Errorf("%s = %q, want it absent", key, fact.Value)
		case wantedValue != "" && getError != nil:
			t.Errorf("%s: %v, want %q", key, getError, wantedValue)
		case wantedValue != "" && string(fact.Value) != wantedValue:
			t.Errorf("%s = %q, want %q", key, fact.Value, wantedValue)
		}
	}
}
