// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"context"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/agent"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// TestAgentStartKeepsAdministrativeState: spec node-administration, "Agent restart". The start of
// "cca agent" writes no decision, and no state over a recorded one.
func TestAgentStartKeepsAdministrativeState(t *testing.T) {
	for _, testCase := range []struct {
		name     string                        // name of the node's history.
		liveness types.NodeState               // liveness is what is recorded before the start, "" for a new node.
		decision types.NodeAdministrativeState // decision is the administrator's, "" for none.
		want     types.NodeState               // want is what the node reports after the start.
	}{
		{name: "new_node", want: types.NodeAlive},
		{name: "disabled", liveness: types.NodeAlive, decision: types.NodeAdministrativeDisabled, want: types.NodeAlive},
		{name: "draining", liveness: types.NodeAlive, decision: types.NodeAdministrativeDraining, want: types.NodeAlive},
		{name: "unreachable", liveness: types.NodeUnreachable, want: types.NodeUnreachable},
		{name: "unreachable_disabled", liveness: types.NodeUnreachable, decision: types.NodeAdministrativeDisabled, want: types.NodeUnreachable},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			factStore := store.NewMemoryStore()
			defer func() { _ = factStore.Close() }()
			for key, value := range map[string]string{
				types.KeyObservedNodeState("node-1"):              string(testCase.liveness),
				types.KeyDesiredNodeAdministrativeState("node-1"): string(testCase.decision),
			} {
				if value == "" {
					continue
				}
				if _, putError := factStore.Put(t.Context(), key, []byte(value)); putError != nil {
					t.Fatal(putError)
				}
			}

			runAgentStart(t, factStore)

			for key, want := range map[string]string{
				types.KeyObservedNodeState("node-1"):              string(testCase.want),
				types.KeyDesiredNodeAdministrativeState("node-1"): string(testCase.decision),
			} {
				got := ""
				if fact, getError := factStore.Get(t.Context(), key); getError == nil {
					got = string(fact.Value)
				}
				if got != want {
					t.Errorf("%s = %q, want %q", key, got, want)
				}
			}
		})
	}
}

// runAgentStart runs the start of "cca agent" for node-1 until its first heartbeat.
func runAgentStart(t *testing.T, factStore store.StateStore) {
	t.Helper()
	registerAgentNode(t.Context(), factStore, "node-1")
	nodeAgent := agent.New("node-1", factStore, runtime.NewSimulatorRuntime())
	ctx, cancel := context.WithCancel(t.Context())
	finished := make(chan error, 1)
	go func() { finished <- nodeAgent.Run(ctx) }()
	deadline := time.After(10 * time.Second)
	poll := time.NewTicker(time.Millisecond)
	defer poll.Stop()
	for {
		if _, getError := factStore.Get(t.Context(), types.KeyLeaseNode("node-1")); getError == nil {
			break
		}
		select {
		case <-poll.C:
		case <-deadline:
			t.Fatal("the agent sent no heartbeat")
		}
	}
	cancel()
	<-finished
}
