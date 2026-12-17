// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types

import (
	"context"
	"errors"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
)

// failingScanStore fails every one-revision scan, as a store outage would.
type failingScanStore struct {
	store.StateStore // StateStore serves every other call.
}

// ScanPrefixesAtOneRevision always fails.
func (failingScanStore) ScanPrefixesAtOneRevision(context.Context, []string) (*store.ScanResult, error) {
	return nil, errors.New("store unavailable")
}

// attachedRecordForRelease plants an exclusive record attached to node-1 naming aaa and reads it.
func attachedRecordForRelease(t *testing.T) (*store.MemoryStore, *ExclusiveVolumeRecord) {
	t.Helper()
	memoryStore := store.NewMemoryStore()
	t.Cleanup(func() { _ = memoryStore.Close() })
	plantRecordKeys(t, memoryStore, map[string]string{
		KeyObservedVolume("data"): "", KeyObservedVolumeState("data"): string(VolumeAttached),
		KeyObservedVolumeNode("data"): "node-1", KeyObservedVolumeInstance("data"): "aaa",
		KeyObservedVolumeMountPath("data"): "/v/data", KeyObservedVolumeHomeNode("data"): "node-1",
	})
	record, readError := ReadExclusiveVolumeRecord(context.Background(), memoryStore, "data")
	if readError != nil {
		t.Fatal(readError)
	}
	return memoryStore, record
}

// assertComparesEveryRecordKey fails unless the first compares are exactly the record keys at their revisions.
func assertComparesEveryRecordKey(t *testing.T, record *ExclusiveVolumeRecord, compares []store.Compare) {
	t.Helper()
	recordKeys := ExclusiveVolumeRecordKeys("data")
	if len(compares) < len(recordKeys) {
		t.Fatalf("%d compares, want at least one per record key (%d)", len(compares), len(recordKeys))
	}
	for index, key := range recordKeys {
		if compares[index].Key != key || compares[index].Revision != record.revision(key) {
			t.Errorf("compare %d = %v, want %s at revision %d (0 when absent)", index, compares[index], key, record.revision(key))
		}
	}
}

// operationLabels returns "put key=value" and "delete key" for each operation, for an exact comparison.
func operationLabels(operations []store.Op) []string {
	labels := make([]string, 0, len(operations))
	for _, operation := range operations {
		if operation.Type == store.OpDelete {
			labels = append(labels, "delete "+operation.Key)
		} else {
			labels = append(labels, "put "+operation.Key+"="+string(operation.Value))
		}
	}
	return labels
}

// assertOperations fails unless the operations are exactly the wanted ones.
func assertOperations(t *testing.T, operations []store.Op, wanted ...string) {
	t.Helper()
	got := operationLabels(operations)
	if len(got) != len(wanted) {
		t.Fatalf("operations = %v, want %v", got, wanted)
	}
	for index := range wanted {
		if got[index] != wanted[index] {
			t.Errorf("operation %d = %q, want %q", index, got[index], wanted[index])
		}
	}
}

// TestBuildVolumeReleaseTransaction: one compare per record key, one put of detaching, under the operation
// limit; a record changed after the read refuses it.
func TestBuildVolumeReleaseTransaction(t *testing.T) {
	memoryStore, record := attachedRecordForRelease(t)

	compares, operations := BuildVolumeReleaseTransaction(record)

	assertComparesEveryRecordKey(t, record, compares)
	if len(compares) != len(ExclusiveVolumeRecordKeys("data")) {
		t.Errorf("%d compares, want exactly the %d record keys", len(compares), len(ExclusiveVolumeRecordKeys("data")))
	}
	assertOperations(t, operations, "put "+KeyObservedVolumeState("data")+"=detaching")
	if total := len(compares) + len(operations); total > 20 {
		t.Errorf("%d operations, want at most 20", total)
	}
	plantRecordKeys(t, memoryStore, map[string]string{KeyObservedVolumeUsedBytes("data"): "1"})
	if committed, transactionError := memoryStore.Transaction(context.Background(), compares, operations, nil); transactionError != nil || committed {
		t.Errorf("after a change: committed %v, error %v, want a refusal", committed, transactionError)
	}
}

// TestBuildVolumeReleaseFinalizeTransaction: one compare per record key, available put and the instance
// deleted, nothing else; a record changed after the read refuses it.
func TestBuildVolumeReleaseFinalizeTransaction(t *testing.T) {
	memoryStore, record := attachedRecordForRelease(t)

	compares, operations := BuildVolumeReleaseFinalizeTransaction(record)

	assertComparesEveryRecordKey(t, record, compares)
	assertOperations(t, operations, "put "+KeyObservedVolumeState("data")+"=available", "delete "+KeyObservedVolumeInstance("data"))
	if total := len(compares) + len(operations); total > 20 {
		t.Errorf("%d operations, want at most 20", total)
	}
	plantRecordKeys(t, memoryStore, map[string]string{KeyObservedVolumeInstance("data"): "bbb"})
	if committed, transactionError := memoryStore.Transaction(context.Background(), compares, operations, nil); transactionError != nil || committed {
		t.Errorf("after a change: committed %v, error %v, want a refusal", committed, transactionError)
	}
}

// TestBuildVolumeHandOverTransaction: the record compares plus the target's placement and declaration, a put
// of attached and of the target instance; a revision of 0 builds nothing; a moved target or a deleted
// declaration refuses it.
func TestBuildVolumeHandOverTransaction(t *testing.T) {
	declarationKey := KeyDesiredServiceVolume("web", "data")
	placementKey := KeyPlacementNodeInstance("node-1", "ccc")
	memoryStore, record := attachedRecordForRelease(t)
	plantRecordKeys(t, memoryStore, map[string]string{placementKey: "", declarationKey: "/data"})
	placementFact, _ := memoryStore.Get(context.Background(), placementKey)
	declarationFact, _ := memoryStore.Get(context.Background(), declarationKey)

	compares, operations, built := BuildVolumeHandOverTransaction(record, "node-1", "ccc", placementFact.Revision, declarationKey, declarationFact.Revision)

	if !built {
		t.Fatal("no hand-over built for a target with known revisions")
	}
	assertComparesEveryRecordKey(t, record, compares)
	recordKeyCount := len(ExclusiveVolumeRecordKeys("data"))
	if len(compares) != recordKeyCount+2 || compares[recordKeyCount] != (store.Compare{Key: placementKey, Revision: placementFact.Revision}) ||
		compares[recordKeyCount+1] != (store.Compare{Key: declarationKey, Revision: declarationFact.Revision}) {
		t.Errorf("compares after the record keys = %v, want the placement and the declaration", compares[recordKeyCount:])
	}
	assertOperations(t, operations, "put "+KeyObservedVolumeState("data")+"=attached", "put "+KeyObservedVolumeInstance("data")+"=ccc")
	if total := len(compares) + len(operations); total > 20 {
		t.Errorf("%d operations, want at most 20", total)
	}
	for _, zeroRevisions := range [][2]int64{{0, declarationFact.Revision}, {placementFact.Revision, 0}} {
		if _, _, builtWithZero := BuildVolumeHandOverTransaction(record, "node-1", "ccc", zeroRevisions[0], declarationKey, zeroRevisions[1]); builtWithZero {
			t.Errorf("a hand-over was built with revisions %v, want it refused by construction", zeroRevisions)
		}
	}
	for _, changedKey := range []string{placementKey, declarationKey} {
		plantRecordKeys(t, memoryStore, map[string]string{changedKey: "changed"})
		if committed, transactionError := memoryStore.Transaction(context.Background(), compares, operations, nil); transactionError != nil || committed {
			t.Errorf("after a change of %s: committed %v, error %v, want a refusal", changedKey, committed, transactionError)
		}
	}
}

// TestReadVolumeRecords: every volume's record in name order from one scan, shared attachment keys included;
// a failed read is an error, never an empty list.
func TestReadVolumeRecords(t *testing.T) {
	memoryStore := store.NewMemoryStore()
	defer memoryStore.Close()
	plantRecordKeys(t, memoryStore, map[string]string{
		KeyObservedVolume("beta"): "", KeyObservedVolumeState("beta"): "attached", KeyObservedVolumeNode("beta"): "node-1",
		KeyObservedVolume("alpha"):                            "",
		KeyObservedVolumeState("alpha"):                       "available",
		KeyObservedVolumeAttachment("alpha", "node-1", "aaa"): "/v/alpha",
		KeyObservedVolume("alpha-two"):                        "",
		KeyObservedVolumeInstance("alpha-two"):                "bbb",
	})

	records, readError := ReadVolumeRecords(context.Background(), memoryStore)

	if readError != nil {
		t.Fatal(readError)
	}
	var names []string
	for _, record := range records {
		names = append(names, record.VolumeName)
	}
	if len(names) != 3 || names[0] != "alpha" || names[1] != "alpha-two" || names[2] != "beta" {
		t.Fatalf("volume names = %v, want [alpha alpha-two beta]", names)
	}
	if attachments := records[0].AttachmentInstancesOnNode("node-1"); records[0].State() != VolumeAvailable || len(attachments) != 1 || attachments[0] != "aaa" ||
		len(records[0].AttachmentInstancesOnNode("node-2")) != 0 {
		t.Errorf("record alpha = state %q, attachments on node-1 %v", records[0].State(), attachments)
	}
	if records[1].Instance() != "bbb" || records[1].State() != "" {
		t.Errorf("record alpha-two instance %q state %q: it must not take the facts of alpha", records[1].Instance(), records[1].State())
	}
	if records[2].Node() != "node-1" || records[2].State() != VolumeAttached {
		t.Errorf("record beta = node %q state %q", records[2].Node(), records[2].State())
	}
	if _, failedError := ReadVolumeRecords(context.Background(), failingScanStore{memoryStore}); failedError == nil {
		t.Error("a failed scan returned no error")
	}
}
