// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package store

import (
	"context"
	"fmt"
)

// Fact represents a single key-value entry in the state store.
// Each fact tracks its current revision and the revision at which it was first created,
// enabling optimistic concurrency control via compare-and-swap transactions.
type Fact struct {
	// Key is the hierarchical path identifying this fact (e.g., "/service/web/image").
	Key string
	// Value is the raw byte payload of the fact.
	Value []byte
	// Revision is the store-global revision at which this fact was last modified.
	Revision int64
	// CreateRevision is the store-global revision at which this fact was first created.
	CreateRevision int64
	// LeaseID is the optional lease binding this fact to a time-to-live expiration.
	LeaseID int64
}

// Event represents a change notification emitted by the store's watch mechanism.
// Watchers receive events whenever facts matching their watch criteria are created,
// modified, or deleted.
type Event struct {
	// Type indicates whether the fact was put (created/updated) or deleted.
	Type EventType
	// Fact is the current state of the fact after the change.
	Fact Fact
	// Prev is the previous state of the fact before the change, or nil for new facts.
	Prev *Fact
}

// EventType distinguishes between put and delete operations in watch events.
type EventType int

const (
	// EventPut indicates a fact was created or updated.
	EventPut EventType = iota
	// EventDelete indicates a fact was removed from the store.
	EventDelete
	// EventOverflow indicates that watch events were dropped because the
	// channel buffer was full. It arrives once per gap, before any later
	// event and also without a later write. How each kind of consumer must
	// react is stated on StateStore.Watch (M298, M305 D5).
	EventOverflow
	// EventCompacted indicates that the watch's start revision has been
	// compacted by the store backend. The consumer must perform a full
	// resync via Scan/ScanWithRevision and restart the watch from the new
	// revision. After this event, the watch channel is closed.
	EventCompacted
)

// Compare represents a precondition for a transactional operation.
// A Revision of 0 asserts the key must not exist; any other value asserts the
// key must exist with exactly that revision.
type Compare struct {
	// Key is the fact key to check.
	Key string
	// Revision is the expected revision of the fact. Zero means the key must not exist.
	Revision int64
}

// Op represents a single operation within a transaction's success or failure branch.
type Op struct {
	// Type indicates whether this operation is a put or a delete.
	Type OpType
	// Key is the fact key to operate on.
	Key string
	// Value is the payload to store (only meaningful for OpPut).
	Value []byte
}

// OpType distinguishes between put and delete operations in transactions.
type OpType int

const (
	// OpPut writes a key-value pair into the store.
	OpPut OpType = iota
	// OpDelete removes a key from the store.
	OpDelete
)

// WatchOption configures the behavior of a watch subscription.
type WatchOption struct {
	// Prefix, when true, causes the watch to match all keys sharing the
	// watched key as a prefix rather than requiring an exact key match.
	Prefix bool
	// StartRevision, when non-zero, causes the watch to replay all events
	// from this revision onward before streaming live events. This closes
	// the gap between a Scan (which returns a point-in-time snapshot at a
	// known revision) and a Watch (which only delivers future events).
	// Use ScanWithRevision to obtain the revision, then Watch with
	// StartRevision = scanResult.Revision + 1 to guarantee no events are
	// missed. If the requested revision has been compacted (etcd) or
	// evicted from the history buffer (MemoryStore), an EventCompacted
	// event is emitted and the channel is closed. MemoryStore delivers the
	// whole replay when it fits the watch's channel, otherwise only one
	// EventOverflow, already in the channel when Watch returns, and no
	// replay event (M298 D4). On EventOverflow, also as the first event, an
	// incremental consumer must drop the stream and release its watch, discard
	// its incremental state, resync from a fresh snapshot and open a new watch;
	// StateStore.Watch states the trigger-only consumer's rule.
	StartRevision int64
}

// ScanResult bundles the facts returned by a prefix scan with the store-global
// revision at which the scan was performed. This enables optimistic concurrency:
// the caller can detect whether the store changed between scan and write.
type ScanResult struct {
	// Facts is the list of facts matching the scan prefix, sorted by key.
	Facts []Fact
	// Revision is the store-global revision at the time the scan was executed.
	Revision int64
}

// StateStore is CCattler's fact store; all components communicate only through it.
// Implementations: MemoryStore (tests, single process) and EtcdStore (clusters), the
// backends of Backends(). Every implementation passes the contract suite
// (TestStoreContract, store/contract_test.go; spec fact-store-contract).
type StateStore interface {
	// Get retrieves a single fact by its exact key.
	// Returns ErrKeyNotFound if the key does not exist.
	Get(ctx context.Context, key string) (*Fact, error)
	// Put creates or updates the fact at the given key with the provided value,
	// returning the new store-global revision.
	Put(ctx context.Context, key string, value []byte) (int64, error)
	// Delete removes the fact at the given key.
	// Returns ErrKeyNotFound if the key does not exist.
	Delete(ctx context.Context, key string) error

	// Scan returns all facts whose keys begin with the given prefix, sorted by key.
	Scan(ctx context.Context, prefix string) ([]Fact, error)
	// ScanWithRevision returns all facts whose keys begin with the given prefix,
	// along with the store-global revision at the time of the scan. This enables
	// optimistic concurrency control: the caller can verify the store has not
	// changed between the scan and a subsequent transaction.
	ScanWithRevision(ctx context.Context, prefix string) (*ScanResult, error)
	// ScanPrefixesAtOneRevision returns the facts of every prefix as they were
	// at one store revision, reported in ScanResult.Revision: prefix by prefix
	// in the order given, each sorted by key, overlapping facts once per prefix.
	// More than MaxPrefixesPerSnapshotRead prefixes are refused before reading.
	// Any failure returns an error and no facts; the read is never split.
	ScanPrefixesAtOneRevision(ctx context.Context, prefixes []string) (*ScanResult, error)
	// Watch creates a subscription that receives events for changes to the specified
	// key (or key prefix, if opts.Prefix is true). The returned channel is closed
	// when the store is closed. If the internal buffer fills, events may be dropped
	// and one EventOverflow per gap is sent before any later event, and also
	// without a later write once the consumer frees a slot. A replay from
	// opts.StartRevision is whole or replaced by one EventOverflow, never partial
	// (see WatchOption.StartRevision). On EventOverflow, also as the first event,
	// a consumer MUST react by its kind, so dropped events never cause drift:
	//   - incremental (applies event contents to state it holds): drop the stream
	//     and cancel its context, discard that state, resync from a fresh snapshot
	//     and open a new watch (M298);
	//   - trigger-only (uses events only as wake-ups): discard anything buffered
	//     from events, run a full cycle from a fresh read (no cache or snapshot
	//     taken before the marker), and it may keep reading the stream (M305 D5).
	Watch(ctx context.Context, key string, opts WatchOption) (<-chan Event, error)

	// GrantLease creates a new lease with the given time-to-live in seconds.
	// Returns a lease ID that can be passed to PutWithLease. The lease expires
	// if not renewed within the TTL. Returns 0 for stores that do not support leases.
	GrantLease(ctx context.Context, ttlSeconds int64) (int64, error)
	// PutWithLease creates or updates the fact at the given key, attaching it to
	// the specified lease. When the lease expires the key is automatically deleted.
	PutWithLease(ctx context.Context, key string, value []byte, leaseID int64) (int64, error)
	// RenewLease extends the TTL of an existing lease. Must be called periodically
	// before the lease expires. Returns the new TTL in seconds.
	RenewLease(ctx context.Context, leaseID int64) (int64, error)
	// RevokeLease immediately expires a lease and deletes all keys attached to it.
	RevokeLease(ctx context.Context, leaseID int64) error

	// Transaction atomically evaluates the compare preconditions and, if all pass,
	// executes the onSuccess operations; otherwise executes the onFailure operations.
	// Returns true if all preconditions were satisfied.
	Transaction(ctx context.Context, compares []Compare, onSuccess []Op, onFailure []Op) (bool, error)

	// Revision returns the current store-global revision counter.
	Revision(ctx context.Context) (int64, error)

	// Close shuts down the store, closing all active watch channels and releasing resources.
	Close() error
}

// MaxPrefixesPerSnapshotRead is the most prefixes ScanPrefixesAtOneRevision
// reads together. etcd serves them as one read-only transaction with one range
// per prefix, and a transaction holds at most --max-txn-ops operations, so the
// read shares TransactionOperationLimit (M265 D3).
const MaxPrefixesPerSnapshotRead = TransactionOperationLimit

// ErrTransactionTooLarge is returned, before anything is written, by every
// store for a transaction whose compares plus operations exceed
// TransactionOperationLimit.
var ErrTransactionTooLarge = fmt.Errorf("transaction too large")

// TransactionOperationLimit, 128, is etcd's default --max-txn-ops. Both stores
// refuse a transaction whose compares plus both branches' operations exceed it
// (checkTransactionOperationCount), stricter than etcd's per-list check.
const TransactionOperationLimit = 128

// checkTransactionOperationCount refuses a transaction whose compares and
// operations together exceed TransactionOperationLimit, wrapping
// ErrTransactionTooLarge. Every store checks before writing (M304 task 2.11).
func checkTransactionOperationCount(compares []Compare, onSuccess []Op, onFailure []Op) error {
	totalOperations := len(compares) + len(onSuccess) + len(onFailure)
	if totalOperations > TransactionOperationLimit {
		return fmt.Errorf("%w: %d operations exceeds limit of %d",
			ErrTransactionTooLarge, totalOperations, TransactionOperationLimit)
	}
	return nil
}

// checkSnapshotPrefixCount refuses a snapshot read over more prefixes than
// one etcd transaction serves, naming the count and the limit. Every store
// checks before reading, because a split read is not one snapshot.
func checkSnapshotPrefixCount(prefixes []string) error {
	if len(prefixes) > MaxPrefixesPerSnapshotRead {
		return fmt.Errorf("snapshot read of %d prefixes refused: one read serves at most %d",
			len(prefixes), MaxPrefixesPerSnapshotRead)
	}
	return nil
}

// ReadValueOrEmpty returns the value stored at key, or "" when it is missing
// or cannot be read: for display and warnings, where an absent fact and an
// unreadable one both mean "nothing to show".
func ReadValueOrEmpty(ctx context.Context, stateStore StateStore, key string) string {
	fact, getError := stateStore.Get(ctx, key)
	if getError != nil {
		return ""
	}
	return string(fact.Value)
}
