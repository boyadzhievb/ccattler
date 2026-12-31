// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// node_fact.go keeps a fact about this node that only this agent writes: written when it changes, deleted when
// there is nothing to say (M360, M376).
package agent

import (
	"bytes"
	"errors"

	"github.com/boyadzhievb/ccattler/store"
)

// ownedFact is this process's copy of such a fact. Only this agent writes it, so the copy is the current one.
type ownedFact struct {
	stored []byte // stored is the value in the store, nil without one.
	read   bool   // read is set once the fact has been read from the store.
}

// load reads the fact once and reports whether the copy can be used.
func (fact *ownedFact) load(get func() (*store.Fact, error)) bool {
	if fact.read {
		return true
	}
	found, readError := get()
	if readError != nil && !errors.Is(readError, store.ErrKeyNotFound) {
		return false
	}
	fact.read = true
	if readError == nil {
		fact.stored = found.Value
	}
	return true
}

// converge writes wanted, or removes the fact when it is nil, and only when the store has something else. A
// failed write leaves the copy, so the next call repeats it.
func (fact *ownedFact) converge(wanted []byte, put func(value []byte) error, remove func() error) error {
	if bytes.Equal(wanted, fact.stored) {
		return nil
	}
	var writeError error
	if wanted == nil {
		writeError = remove()
	} else {
		writeError = put(wanted)
	}
	if writeError != nil && !errors.Is(writeError, store.ErrKeyNotFound) {
		return writeError
	}
	fact.stored = wanted
	return nil
}
