// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// node_commands_old_state_test.go checks node commands on a node an earlier version left `disabled` or
// `draining` in its observed state, before or during the startup conversion (M370 D9).
package api

import (
	"context"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// seedOldStateNode leaves node-1 as an earlier version did, with a fresh heartbeat.
func seedOldStateNode(t *testing.T, factStore store.StateStore, oldState string) store.StateStore {
	t.Helper()
	putNodeFact(t, factStore, types.KeyObservedNodeState("node-1"), oldState)
	putNodeFact(t, factStore, types.KeyLeaseNode("node-1"), strconv.FormatInt(time.Now().UnixMilli(), 10))
	return factStore
}

// assertCommandResultStays runs the startup conversion and fails unless node-1 is alive with the decision.
func assertCommandResultStays(t *testing.T, factStore store.StateStore, decision types.NodeAdministrativeState) {
	t.Helper()
	if _, conversionError := controllers.ConvertNodeStates(context.Background(), factStore); conversionError != nil {
		t.Fatal(conversionError)
	}
	gotState := nodeFactValue(factStore, types.KeyObservedNodeState("node-1"))
	gotDecision := nodeFactValue(factStore, types.KeyDesiredNodeAdministrativeState("node-1"))
	if gotState != string(types.NodeAlive) || gotDecision != string(decision) {
		t.Errorf("node-1 is %q, %q; want alive, %q", gotState, gotDecision, decision)
	}
}

// commandDecisions is the decision each command leaves.
var commandDecisions = map[string]types.NodeAdministrativeState{
	"enable": "", "disable": types.NodeAdministrativeDisabled, "drain": types.NodeAdministrativeDraining,
}

// TestNodeCommandBeforeConversion: a command converts its node first, so the conversion keeps its result.
func TestNodeCommandBeforeConversion(t *testing.T) {
	for _, oldState := range []string{"disabled", "draining"} {
		for command, decision := range commandDecisions {
			t.Run(command+"_on_"+oldState, func(t *testing.T) {
				factStore := seedOldStateNode(t, newMemoryNodeStore(t), oldState)

				if status, body := sendNodeCommand(t, factStore, command); status != http.StatusOK {
					t.Fatalf("answer %d %s", status, body)
				}

				assertCommandResultStays(t, factStore, decision)
			})
		}
	}
}

// TestNodeCommandDuringConversion: enable-node and the startup conversion commit in either order.
func TestNodeCommandDuringConversion(t *testing.T) {
	testNodeCommandDuringConversion(t, func(t *testing.T) store.StateStore { return newMemoryNodeStore(t) })
}

// testNodeCommandDuringConversion runs both orders on the stores newStore returns, each empty.
func testNodeCommandDuringConversion(t *testing.T, newStore func(t *testing.T) store.StateStore) {
	t.Run("enable_commits_first", func(t *testing.T) {
		factStore := seedOldStateNode(t, newStore(t), "disabled")
		conversion := &hookedNodeStore{StateStore: factStore}
		conversion.beforeTransaction = func() {
			conversion.beforeTransaction = nil
			sendNodeCommand(t, factStore, "enable")
		}

		// The older snapshot loses; the server tries the conversion again.
		if _, conversionError := controllers.ConvertNodeStates(context.Background(), conversion); conversionError == nil {
			t.Error("the conversion with the older snapshot committed")
		}

		assertCommandResultStays(t, factStore, "")
	})

	t.Run("conversion_commits_first", func(t *testing.T) {
		factStore := seedOldStateNode(t, newStore(t), "disabled")
		command := &hookedNodeStore{StateStore: factStore}
		command.beforeTransaction = func() {
			command.beforeTransaction = nil
			if _, conversionError := controllers.ConvertNodeStates(context.Background(), factStore); conversionError != nil {
				t.Error(conversionError)
			}
		}

		if status, body := sendNodeCommand(t, command, "enable"); status != http.StatusOK {
			t.Fatalf("answer %d %s", status, body)
		}

		assertCommandResultStays(t, factStore, "")
	})
}

// TestNodeCommandConversionFailures: a lost compare is one of the three tries, a store error the command's.
func TestNodeCommandConversionFailures(t *testing.T) {
	t.Run("changed_every_time", func(t *testing.T) {
		factStore := seedOldStateNode(t, newMemoryNodeStore(t), "disabled")
		attempts := 0
		hooked := &hookedNodeStore{StateStore: factStore, beforeTransaction: func() {
			attempts++
			putNodeFact(t, factStore, types.KeyObservedNodeState("node-1"), []string{"disabled", "draining"}[attempts%2])
		}}

		status, body := sendNodeCommand(t, hooked, "enable")

		if status != http.StatusConflict || attempts != nodeCommandAttempts {
			t.Errorf("answer %d %s after %d attempts, want a conflict after %d", status, body, attempts, nodeCommandAttempts)
		}
	})

	t.Run("write_error", func(t *testing.T) {
		factStore := seedOldStateNode(t, newMemoryNodeStore(t), "disabled")

		status, body := sendNodeCommand(t, &hookedNodeStore{StateStore: factStore, failWrites: true}, "enable")

		if status != http.StatusInternalServerError {
			t.Errorf("answer %d %s, want the store's error", status, body)
		}
	})
}
