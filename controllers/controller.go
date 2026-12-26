// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// Package controllers implements the reconciliation controllers for CCattler.
// Each controller watches a set of fact prefixes in the store, compares desired
// state against observed state, and produces a list of proposed changes that
// the runner applies transactionally.
package controllers

import (
	"context"
	"errors"
	"time"

	"github.com/boyadzhievb/ccattler/store"
)

// ErrDeltaFallback is returned by DeltaController.ReconcileDelta to signal
// that the delta is too large or complex and the runner should fall back to
// a full Reconcile call.
var ErrDeltaFallback = errors.New("delta fallback requested")

// Change represents a single proposed mutation to the fact store. Controllers
// return slices of Change from their Reconcile methods; the Runner applies
// them transactionally.
type Change struct {
	// Type indicates the operation: put (create/update) or delete.
	Type store.OpType
	// Key is the fact store key to modify (e.g. "/observed/instance/abc/state").
	Key string
	// Value is the new value for put operations; ignored for deletes.
	Value []byte
	// Group identifies a logical atomic operation. Changes sharing the same
	// non-empty Group value must be committed together — the runner will never
	// split a group during budget truncation. Empty means standalone.
	Group string
	// Preconditions are revisions that must still hold when the change, and with
	// it its whole group, is committed; revision 0 means the key is missing.
	// The runner never commits the group without them (M370 D5).
	Preconditions []store.Compare
}

// groupedChanges assigns the same group identifier to all provided changes,
// marking them as a single atomic operation that must not be split.
func groupedChanges(groupID string, changes ...Change) []Change {
	for changeIndex := range changes {
		changes[changeIndex].Group = groupID
	}
	return changes
}

// Controller is the interface that every reconciliation controller must
// implement. The Runner uses it to discover which fact prefixes to watch and
// to invoke reconciliation when those facts change.
type Controller interface {
	// Name returns a human-readable identifier for the controller, used in
	// log messages and error reporting (e.g. "instance", "endpoint").
	Name() string
	// Watch returns the fact-store key prefixes that this controller cares
	// about. The runner sets up watches on each prefix and triggers
	// reconciliation whenever any watched fact changes.
	Watch() []string
	// Reconcile examines the current facts and returns a list of proposed
	// changes that move the system toward the desired state. It must be
	// idempotent: calling it with the same facts must produce the same
	// (or convergent) changes.
	Reconcile(ctx context.Context, facts []store.Fact) ([]Change, error)
}

// DeltaController is an optional interface that controllers may implement to
// receive incremental change sets instead of re-scanning full prefixes. The
// runner accumulates watch events between cycles and passes them to
// ReconcileDelta on the first attempt. Full reconciliation via Reconcile is
// used for periodic resyncs, watch overflow/compaction, and CAS retries.
type DeltaController interface {
	Controller

	// ReconcileDelta processes incremental changes since the last successful
	// reconciliation. allFacts is the full fact snapshot (same as Reconcile
	// receives). changedEvents contains coalesced store events since the
	// last cycle. Prev values reflect the store state at event time and may
	// predate the most recent successful reconciliation. Return
	// ErrDeltaFallback to signal that the runner should fall back to a full
	// Reconcile call.
	ReconcileDelta(ctx context.Context, allFacts []store.Fact, changedEvents []store.Event) ([]Change, error)
}

// PostCommitController is an optional interface that controllers may implement
// to execute side effects after a successful transaction commit. This is used
// by controllers that need to call external systems (e.g. storage provider
// resize/snapshot) only after the store transaction succeeds, avoiding
// duplicate external calls on CAS retry.
type PostCommitController interface {
	ExecutePostCommitOperations(ctx context.Context) error
}

// DeadlineController is an optional interface for controllers whose decisions
// depend on the passage of time. After every reconciliation cycle the runner
// asks for the controller's next deadline and runs a full cycle of that
// controller at that time, without a store change (M330 D2). The zero time
// means no deadline, and each report replaces the controller's previous one.
type DeadlineController interface {
	Controller

	// NextReconcileDeadline returns the deadline computed by the controller's
	// last cycle, or the zero time when it has none. It must be safe to call
	// from the runner's goroutine after a cycle.
	NextReconcileDeadline() time.Time
}
