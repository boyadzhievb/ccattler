// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"testing"

	"github.com/boyadzhievb/ccattler/store"
)

// openMemoryRecoveryStore returns a memory store that is closed when the test ends.
func openMemoryRecoveryStore(t *testing.T) store.StateStore {
	t.Helper()
	memoryStore := store.NewMemoryStore()
	t.Cleanup(func() { _ = memoryStore.Close() })
	return memoryStore
}
