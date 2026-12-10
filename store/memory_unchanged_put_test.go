// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package store

import (
	"testing"
)

// unchangedPutKey is the key the unchanged-put tests write twice.
const unchangedPutKey = "derived/x/a"

// TestMemoryStoreTransactionUnchangedPutBumpsRevision: spec fact-store-writes,
// "Unchanged put in a transaction" and "Unchanged plain put" (M266 D3). A
// transaction that puts the stored value gets a new revision and a put event,
// as in etcd; a plain Put of the stored value keeps the revision, no event.
func TestMemoryStoreTransactionUnchangedPutBumpsRevision(t *testing.T) {
	t.Run("transaction put writes", func(t *testing.T) {
		memoryStore := NewMemoryStore()
		defer memoryStore.Close()
		ctx := t.Context()
		storedRevision, _ := memoryStore.Put(ctx, unchangedPutKey, []byte("1"))
		eventChannel, watchError := memoryStore.Watch(ctx, unchangedPutKey, WatchOption{})
		if watchError != nil {
			t.Fatal(watchError)
		}
		if _, transactionError := memoryStore.Transaction(ctx, nil,
			[]Op{{Type: OpPut, Key: unchangedPutKey, Value: []byte("1")}}, nil); transactionError != nil {
			t.Fatal(transactionError)
		}
		storedFact, _ := memoryStore.Get(ctx, unchangedPutKey)
		if storedFact.Revision <= storedRevision {
			t.Errorf("revision after the unchanged transactional put = %d, want greater than %d", storedFact.Revision, storedRevision)
		}
		if storedFact.CreateRevision != storedRevision {
			t.Errorf("create revision = %d, want %d kept", storedFact.CreateRevision, storedRevision)
		}
		select {
		case putEvent := <-eventChannel:
			if putEvent.Type != EventPut || putEvent.Fact.Key != unchangedPutKey {
				t.Errorf("event = type %d key %q, want a put of %s", putEvent.Type, putEvent.Fact.Key, unchangedPutKey)
			}
		default:
			t.Errorf("no watch event for the unchanged transactional put of %s", unchangedPutKey)
		}
	})
	t.Run("plain put skips", func(t *testing.T) {
		memoryStore := NewMemoryStore()
		defer memoryStore.Close()
		ctx := t.Context()
		storedRevision, _ := memoryStore.Put(ctx, unchangedPutKey, []byte("1"))
		eventChannel, watchError := memoryStore.Watch(ctx, unchangedPutKey, WatchOption{})
		if watchError != nil {
			t.Fatal(watchError)
		}
		if putRevision, _ := memoryStore.Put(ctx, unchangedPutKey, []byte("1")); putRevision != storedRevision {
			t.Errorf("unchanged Put returned revision %d, want %d", putRevision, storedRevision)
		}
		storedFact, _ := memoryStore.Get(ctx, unchangedPutKey)
		if storedFact.Revision != storedRevision {
			t.Errorf("revision after the unchanged Put = %d, want %d", storedFact.Revision, storedRevision)
		}
		select {
		case unexpectedEvent := <-eventChannel:
			t.Errorf("unchanged Put delivered an event: %+v", unexpectedEvent)
		default:
		}
	})
}
