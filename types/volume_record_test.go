// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types

import (
	"context"
	"errors"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
)

// maxTransactionOperationsForTest is the operation limit of one store transaction (etcd's default).
const maxTransactionOperationsForTest = 128

// failingTransactionStore fails every Transaction, as a store outage would.
type failingTransactionStore struct {
	store.StateStore // StateStore serves every other call.
}

// Transaction always fails.
func (failingTransactionStore) Transaction(context.Context, []store.Compare, []store.Op, []store.Op) (bool, error) {
	return false, errors.New("store unavailable")
}

// TestWriteObservedVolumeFailedTransactionLeavesNoKey: a failed write saves no key of the record (M320 decision 9).
func TestWriteObservedVolumeFailedTransactionLeavesNoKey(t *testing.T) {
	memoryStore := store.NewMemoryStore()
	defer memoryStore.Close()

	writeError := WriteObservedVolume(context.Background(), failingTransactionStore{memoryStore},
		Volume{Name: "data", Size: "1Gi", State: VolumeAvailable})

	if writeError == nil {
		t.Fatal("WriteObservedVolume returned no error for a failing transaction")
	}
	if facts, scanError := memoryStore.Scan(context.Background(), KeyObservedVolume("data")); scanError != nil || len(facts) != 0 {
		t.Errorf("keys left behind = %v, %v, want none", facts, scanError)
	}
}

// plantRecordKeys stores the given keys of volume "data".
func plantRecordKeys(t *testing.T, stateStore store.StateStore, values map[string]string) {
	t.Helper()
	for key, value := range values {
		if _, putError := stateStore.Put(context.Background(), key, []byte(value)); putError != nil {
			t.Fatal(putError)
		}
	}
}

// TestBuildVolumeAttachTransaction: one compare per record key plus the guard, at the revision read
// (0 for an absent key), under the operation limit, with the home node only where it is absent.
func TestBuildVolumeAttachTransaction(t *testing.T) {
	guard := store.Compare{Key: "placement/node/node-1/aaa", Revision: 7}
	for _, testCase := range []struct {
		name         string         // name of the subcase
		locality     VolumeLocality // locality is the attaching provider's locality
		planted      map[string]string
		wantHomePut  bool // wantHomePut says the transaction puts home_node
		wantSourceOp bool // wantSourceOp says the transaction deletes the migration source
	}{
		{name: "node_local_new", locality: VolumeLocalityNode, planted: map[string]string{KeyObservedVolume("data"): "", KeyObservedVolumeState("data"): "available"}, wantHomePut: true},
		{name: "network", locality: VolumeLocalityNetwork, planted: map[string]string{KeyObservedVolume("data"): ""}},
		{name: "home_recorded", locality: VolumeLocalityNode, planted: map[string]string{KeyObservedVolumeHomeNode("data"): "node-1"}},
		{name: "migration_source", locality: VolumeLocalityNode, planted: map[string]string{KeyObservedVolumeMigrationSource("data"): "node-2"}, wantHomePut: true, wantSourceOp: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			memoryStore := store.NewMemoryStore()
			defer memoryStore.Close()
			plantRecordKeys(t, memoryStore, testCase.planted)
			record, readError := ReadExclusiveVolumeRecord(context.Background(), memoryStore, "data")
			if readError != nil {
				t.Fatal(readError)
			}

			compares, operations := BuildVolumeAttachTransaction(record, ExclusiveVolumeAttachment{
				NodeID: "node-1", InstanceID: "aaa", MountPath: "/v/data", Locality: testCase.locality, UsedBytes: 5, CapacityBytes: 9,
			}, []store.Compare{guard})

			recordKeys := ExclusiveVolumeRecordKeys("data")
			if len(compares) != len(recordKeys)+1 || compares[len(compares)-1] != guard {
				t.Fatalf("compares = %v, want one per record key (%d) plus the guard", compares, len(recordKeys))
			}
			for index, key := range recordKeys {
				if compares[index].Key != key || compares[index].Revision != record.Revision(key) {
					t.Errorf("compare %d = %v, want %s at revision %d", index, compares[index], key, record.Revision(key))
				}
			}
			if total := len(compares) + len(operations); total >= maxTransactionOperationsForTest {
				t.Errorf("%d operations, want under %d", total, maxTransactionOperationsForTest)
			}
			putKeys := make(map[string]bool)
			deletesSource := false
			for _, operation := range operations {
				putKeys[operation.Key] = operation.Type == store.OpPut
				deletesSource = deletesSource || (operation.Type == store.OpDelete && operation.Key == KeyObservedVolumeMigrationSource("data"))
			}
			if homePut := putKeys[KeyObservedVolumeHomeNode("data")]; homePut != testCase.wantHomePut {
				t.Errorf("home_node put = %v, want %v", homePut, testCase.wantHomePut)
			}
			if deletesSource != testCase.wantSourceOp {
				t.Errorf("migration source delete = %v, want %v", deletesSource, testCase.wantSourceOp)
			}
		})
	}
}

// TestBuildVolumeAttachTransactionRefusedAfterChange: a key written after the read, a new key included, refuses the transaction.
func TestBuildVolumeAttachTransactionRefusedAfterChange(t *testing.T) {
	for _, changedKey := range []string{KeyObservedVolumeState("data"), KeyObservedVolumeHomeNode("data"), KeyObservedVolumeType("data")} {
		memoryStore := store.NewMemoryStore()
		plantRecordKeys(t, memoryStore, map[string]string{KeyObservedVolume("data"): "", KeyObservedVolumeState("data"): "attached"})
		record, _ := ReadExclusiveVolumeRecord(context.Background(), memoryStore, "data")
		compares, operations := BuildVolumeAttachTransaction(record, ExclusiveVolumeAttachment{NodeID: "node-1", Locality: VolumeLocalityNode}, nil)
		plantRecordKeys(t, memoryStore, map[string]string{changedKey: "other"})

		committed, transactionError := memoryStore.Transaction(context.Background(), compares, operations, nil)

		if transactionError != nil || committed {
			t.Errorf("change of %s: committed %v, error %v, want a refusal", changedKey, committed, transactionError)
		}
		memoryStore.Close()
	}
}

// TestBuildVolumeRepairTransaction: the repair puts what is missing and compares what it read.
func TestBuildVolumeRepairTransaction(t *testing.T) {
	for _, testCase := range []struct {
		name       string         // name of the subcase
		locality   VolumeLocality // locality is the provider's locality
		planted    map[string]string
		wantNeeded bool
		wantPuts   int
	}{
		{name: "node_local_missing_both", locality: VolumeLocalityNode, planted: map[string]string{KeyObservedVolumeNode("data"): "node-1"}, wantNeeded: true, wantPuts: 2},
		{name: "network_missing_locality", locality: VolumeLocalityNetwork, planted: map[string]string{KeyObservedVolumeNode("data"): "node-1"}, wantNeeded: true, wantPuts: 1},
		{name: "complete", locality: VolumeLocalityNode, planted: map[string]string{KeyObservedVolumeHomeNode("data"): "node-1", KeyObservedVolumeLocality("data"): "node"}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			memoryStore := store.NewMemoryStore()
			defer memoryStore.Close()
			plantRecordKeys(t, memoryStore, testCase.planted)
			record, _ := ReadExclusiveVolumeRecord(context.Background(), memoryStore, "data")

			compares, operations, needed := BuildVolumeRepairTransaction(record, "node-1", testCase.locality, nil)

			if needed != testCase.wantNeeded || len(operations) != testCase.wantPuts {
				t.Fatalf("needed %v with %d operations, want %v with %d", needed, len(operations), testCase.wantNeeded, testCase.wantPuts)
			}
			if needed && len(compares) != 4 {
				t.Errorf("compares = %v, want home_node, locality, state and node", compares)
			}
		})
	}
}

// TestVolumeDataNodeOrder: the home node comes first, then the attachment node, then the migration source.
func TestVolumeDataNodeOrder(t *testing.T) {
	for _, testCase := range []struct {
		name                                   string // name of the subcase
		homeNode, attachmentNode, source, want string // the facts and the node that holds the data
	}{
		{"all_three", "h", "n", "s", "h"},
		{"node_and_source", "", "n", "s", "n"},
		{"source_only", "", "", "s", "s"},
		{"none", "", "", "", ""},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if got := VolumeDataNode(testCase.homeNode, testCase.attachmentNode, testCase.source); got != testCase.want {
				t.Errorf("VolumeDataNode = %q, want %q", got, testCase.want)
			}
		})
	}
}
