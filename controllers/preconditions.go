// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/boyadzhievb/ccattler/store"
)

// compareAndOperationPerChange is what one change costs in a transaction: its
// operation and at most one revision compare of its own key.
const compareAndOperationPerChange = 2

// errContradictingPreconditions means a cycle named two revisions for one key,
// which could never commit.
var errContradictingPreconditions = errors.New("contradicting preconditions")

// preconditionOwner is what preconditions belong to: a group, or one ungrouped change.
type preconditionOwner struct {
	group string // group is the change's group, "" when ungrouped.
	key   string // key is the ungrouped change's key, "" when grouped.
}

// changePreconditions holds the preconditions of one cycle by their owner.
type changePreconditions map[preconditionOwner][]store.Compare

// ownerOfChange returns the owner of the change's preconditions.
func ownerOfChange(change Change) preconditionOwner {
	if change.Group != "" {
		return preconditionOwner{group: change.Group}
	}
	return preconditionOwner{key: change.Key}
}

// collectPreconditions gathers the preconditions of all changes by owner and
// refuses two different revisions for one key.
func collectPreconditions(changes []Change) (changePreconditions, error) {
	preconditions := make(changePreconditions)
	revisions := make(map[string]int64)
	for _, change := range changes {
		for _, precondition := range change.Preconditions {
			if revision, named := revisions[precondition.Key]; named && revision != precondition.Revision {
				return nil, fmt.Errorf("%w: key %s at revisions %d and %d",
					errContradictingPreconditions, precondition.Key, revision, precondition.Revision)
			}
			revisions[precondition.Key] = precondition.Revision
			owner := ownerOfChange(change)
			preconditions[owner] = append(preconditions[owner], precondition)
		}
	}
	return preconditions, nil
}

// mergedFor returns the revision by key that the changes' owners require.
func (preconditions changePreconditions) mergedFor(changes []Change) map[string]int64 {
	merged := make(map[string]int64)
	if len(preconditions) == 0 {
		return merged
	}
	for _, change := range changes {
		for _, precondition := range preconditions[ownerOfChange(change)] {
			merged[precondition.Key] = precondition.Revision
		}
	}
	return merged
}

// fitsTransaction reports whether changeCount changes are within changeLimit
// and, with one compare per precondition key, within the transaction limit.
func fitsTransaction(changeCount int, preconditionCount int, changeLimit int) bool {
	return changeCount <= changeLimit &&
		changeCount*compareAndOperationPerChange+preconditionCount <= etcdTransactionOperationLimit
}

// appendPreconditions adds one compare per required key, in key order, and
// marks the key guarded. A key already compared must require the same revision.
func appendPreconditions(compares []store.Compare, required map[string]int64, guardedKeys map[string]bool) ([]store.Compare, error) {
	compared := make(map[string]int64, len(compares))
	for _, comparison := range compares {
		compared[comparison.Key] = comparison.Revision
	}
	for _, key := range slices.Sorted(maps.Keys(required)) {
		if revision, already := compared[key]; already {
			if revision != required[key] {
				return nil, fmt.Errorf("%w: key %s is written at revision %d and required at %d",
					errContradictingPreconditions, key, revision, required[key])
			}
			continue
		}
		compares = append(compares, store.Compare{Key: key, Revision: required[key]})
		guardedKeys[key] = true
	}
	return compares, nil
}
