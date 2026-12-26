// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// putFactValues writes the facts.
func putFactValues(t *testing.T, factStore store.StateStore, values map[string]string) {
	t.Helper()
	for key, value := range values {
		if _, putError := factStore.Put(context.Background(), key, []byte(value)); putError != nil {
			t.Fatal(putError)
		}
	}
}

// seedOldNode stores a node as an earlier version left it, with a heartbeat of the age, none for a negative one.
func seedOldNode(t *testing.T, factStore store.StateStore, nodeID string, state string, heartbeatAge time.Duration) {
	t.Helper()
	putFactValues(t, factStore, map[string]string{types.KeyObservedNodeState(nodeID): state})
	if heartbeatAge >= 0 {
		putFactValues(t, factStore, map[string]string{
			types.KeyLeaseNode(nodeID): strconv.FormatInt(time.Now().Add(-heartbeatAge).UnixMilli(), 10)})
	}
}

// assertNodeFacts fails unless the node has the two values.
func assertNodeFacts(t *testing.T, factStore store.StateStore, nodeID string, state string, decision string) {
	t.Helper()
	gotState := readValue(factStore, types.KeyObservedNodeState(nodeID))
	gotDecision := readValue(factStore, types.KeyDesiredNodeAdministrativeState(nodeID))
	if decision == "" {
		decision = "<absent>"
	}
	if gotState != state || gotDecision != decision {
		t.Errorf("%s is %q, %q; want %q, %q", nodeID, gotState, gotDecision, state, decision)
	}
}

// betweenReadAndWriteStore runs a hook before each transaction and can fail them.
type betweenReadAndWriteStore struct {
	store.StateStore
	hook func() // hook runs before the transaction.
	fail error  // fail, when set, is returned instead of writing.
}

// Transaction runs the hook, then fails or delegates.
func (between *betweenReadAndWriteStore) Transaction(ctx context.Context, compares []store.Compare, onSuccess []store.Op, onFailure []store.Op) (bool, error) {
	if between.hook != nil {
		between.hook()
	}
	if between.fail != nil {
		return false, between.fail
	}
	return between.StateStore.Transaction(ctx, compares, onSuccess, onFailure)
}

// TestNodeStateConversion: spec node-administration, "Old states".
func TestNodeStateConversion(t *testing.T) {
	t.Run("reporting_and_silent_nodes", func(t *testing.T) {
		factStore := store.NewMemoryStore()
		defer func() { _ = factStore.Close() }()
		testConvertOldStates(t, factStore)
	})
	// A newer decision than the old value stays.
	t.Run("recorded_decision_stays", func(t *testing.T) {
		factStore := store.NewMemoryStore()
		defer func() { _ = factStore.Close() }()
		seedOldNode(t, factStore, "node-1", "draining", 0)
		putFactValues(t, factStore, map[string]string{types.KeyDesiredNodeAdministrativeState("node-1"): "disabled"})

		if _, conversionError := ConvertNodeStates(context.Background(), factStore); conversionError != nil {
			t.Fatal(conversionError)
		}
		assertNodeFacts(t, factStore, "node-1", "alive", "disabled")
	})

	// An enable-node of the earlier version writes the observed state between the read and the write.
	t.Run("old_enable_in_between", func(t *testing.T) {
		memory := store.NewMemoryStore()
		defer func() { _ = memory.Close() }()
		seedOldNode(t, memory, "node-1", "disabled", 0)
		factStore := &betweenReadAndWriteStore{StateStore: memory, hook: func() {
			putFactValues(t, memory, map[string]string{types.KeyObservedNodeState("node-1"): "alive"})
		}}

		if _, conversionError := ConvertNodeStates(context.Background(), factStore); !errors.Is(conversionError, types.ErrNodeChangedDuringConversion) {
			t.Fatalf("got %v, want a conflict", conversionError)
		}
		factStore.hook = nil
		if _, conversionError := ConvertNodeStates(context.Background(), factStore); conversionError != nil {
			t.Fatal(conversionError)
		}
		assertNodeFacts(t, memory, "node-1", "alive", "")
	})

	t.Run("command_in_between", func(t *testing.T) {
		memory := store.NewMemoryStore()
		defer func() { _ = memory.Close() }()
		seedOldNode(t, memory, "node-1", "disabled", 0)
		factStore := &betweenReadAndWriteStore{StateStore: memory, hook: func() {
			putFactValues(t, memory, map[string]string{types.KeyDesiredNodeAdministrativeState("node-1"): "draining"})
		}}

		if _, conversionError := ConvertNodeStates(context.Background(), factStore); !errors.Is(conversionError, types.ErrNodeChangedDuringConversion) {
			t.Fatalf("got %v, want a conflict", conversionError)
		}
		assertNodeFacts(t, memory, "node-1", "disabled", "draining")
	})

	t.Run("store_error", func(t *testing.T) {
		memory := store.NewMemoryStore()
		defer func() { _ = memory.Close() }()
		seedOldNode(t, memory, "node-1", "disabled", 0)
		broken := errors.New("store is broken")

		_, conversionError := ConvertNodeStates(context.Background(), &betweenReadAndWriteStore{StateStore: memory, fail: broken})

		if !errors.Is(conversionError, broken) {
			t.Fatalf("got %v, want the store's error", conversionError)
		}
		assertNodeFacts(t, memory, "node-1", "disabled", "")
	})
}

// TestControllersWaitForNodeStateConversion: spec node-administration, "Conversion fails".
func TestControllersWaitForNodeStateConversion(t *testing.T) {
	memory := store.NewMemoryStore()
	defer func() { _ = memory.Close() }()
	seedOldNode(t, memory, "node-1", "disabled", 0)
	failures := 3
	factStore := &betweenReadAndWriteStore{StateStore: memory}
	factStore.hook = func() {
		factStore.fail = nil
		if failures > 0 {
			failures--
			factStore.fail = errors.New("store is broken")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), migrationTestTimeout)
	defer cancel()
	stateAtStart := ""

	started := runAfterPreconditionSucceeds(ctx, LeadershipConversionsPrecondition(factStore), preconditionRetryBackoff{
		initialDelay: time.Millisecond, maximumDelay: 4 * time.Millisecond,
	}, func() { stateAtStart = readValue(memory, types.KeyDesiredNodeAdministrativeState("node-1")) })

	if !started || failures != 0 || stateAtStart != "disabled" {
		t.Errorf("started=%v after %d more failures with %q; want a start with the converted state", started, failures, stateAtStart)
	}
}

// testConvertOldStates converts reporting and silent nodes in both old states, twice.
func testConvertOldStates(t *testing.T, factStore store.StateStore) {
	t.Helper()
	seedOldNode(t, factStore, "disabled-reporting", "disabled", 0)
	seedOldNode(t, factStore, "disabled-silent", "disabled", time.Hour)
	seedOldNode(t, factStore, "draining-reporting", "draining", 0)
	seedOldNode(t, factStore, "draining-never", "draining", -1)
	seedOldNode(t, factStore, "available", "alive", 0)
	seedOldNode(t, factStore, "lost", "unreachable", time.Hour)

	converted, conversionError := ConvertNodeStates(context.Background(), factStore)

	if conversionError != nil || converted != 4 {
		t.Fatalf("converted %d, %v; want 4", converted, conversionError)
	}
	assertNodeFacts(t, factStore, "disabled-reporting", "alive", "disabled")
	assertNodeFacts(t, factStore, "disabled-silent", "unreachable", "disabled")
	assertNodeFacts(t, factStore, "draining-reporting", "alive", "draining")
	assertNodeFacts(t, factStore, "draining-never", "unreachable", "draining")
	assertNodeFacts(t, factStore, "available", "alive", "")
	assertNodeFacts(t, factStore, "lost", "unreachable", "")
	revision, _ := factStore.Revision(context.Background())
	if converted, conversionError = ConvertNodeStates(context.Background(), factStore); conversionError != nil || converted != 0 {
		t.Errorf("second run converted %d, %v", converted, conversionError)
	}
	if after, _ := factStore.Revision(context.Background()); after != revision {
		t.Error("the second run wrote something")
	}
}
