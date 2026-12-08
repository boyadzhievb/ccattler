// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package store

// BuildFencedDeletion returns the compares and delete ops of one transaction
// that removes scannedFacts, each compared at its scanned revision so a change
// since the scan fails the whole transaction, and unguardedKeys without a
// compare. /api/gc and the tenant garbage collector delete an instance with it.
func BuildFencedDeletion(scannedFacts []Fact, unguardedKeys []string) ([]Compare, []Op) {
	compares := make([]Compare, 0, len(scannedFacts))
	deletes := make([]Op, 0, len(scannedFacts)+len(unguardedKeys))
	for _, scannedFact := range scannedFacts {
		compares = append(compares, Compare{Key: scannedFact.Key, Revision: scannedFact.Revision})
		deletes = append(deletes, Op{Type: OpDelete, Key: scannedFact.Key})
	}
	for _, unguardedKey := range unguardedKeys {
		deletes = append(deletes, Op{Type: OpDelete, Key: unguardedKey})
	}
	return compares, deletes
}
