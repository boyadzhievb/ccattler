// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// secret_delivery_node_state_test.go checks that a refused delivery is asked for again as soon as
// the node's administrative state changes, and that the shown reason carries the refusal (M370).
package agent

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// failingGetStore fails every read of one key.
type failingGetStore struct {
	store.StateStore
	failedKey string // failedKey cannot be read.
}

// Get fails for failedKey.
func (failing failingGetStore) Get(ctx context.Context, key string) (*store.Fact, error) {
	if key == failing.failedKey {
		return nil, errors.New("injected read error")
	}
	return failing.StateStore.Get(ctx, key)
}

// TestRefusedDeliveryAndNodeState: a changed administrative state asks at once; nothing else does.
func TestRefusedDeliveryAndNodeState(t *testing.T) {
	for _, testCase := range []struct {
		name       string // name of the case.
		before     string // before is the state at the refusal.
		after      string // after is the state at the next cycle.
		unreadable bool   // unreadable fails the read of the state at the next cycle.
		delivered  bool   // delivered is whether the next cycle asks, gets the secrets and starts.
	}{
		{name: "enabled", before: "disabled", after: "", delivered: true},
		{name: "disabled_to_draining", before: "disabled", after: "draining", delivered: true},
		{name: "unchanged_disabled", before: "disabled", after: "disabled"},
		{name: "unchanged_none", before: "", after: ""},
		{name: "unreadable", before: "disabled", after: "", unreadable: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			nodeAgent, deliveryClient, recordingRuntime, memoryStore, _ := newDeliveryTestAgent(t)
			stateKey := types.KeyDesiredNodeAdministrativeState(nodeAgent.nodeID)
			setState := func(state string) {
				var writeError error
				if state == "" {
					writeError = memoryStore.Delete(t.Context(), stateKey)
				} else {
					_, writeError = memoryStore.Put(t.Context(), stateKey, []byte(state))
				}
				if writeError != nil && !errors.Is(writeError, store.ErrKeyNotFound) {
					t.Fatal(writeError)
				}
			}
			setState(testCase.before)
			deliveryClient.setDeliveryError(&SecretDeliveryError{Reason: SecretWaitNotAuthorized, Detail: "refused"})
			instance := placedInstanceInfo{id: "inst-1", service: "web"}
			nodeAgent.reconcileDesiredInstance(t.Context(), instance)

			setState(testCase.after)
			deliveryClient.setDeliveryError(nil)
			if testCase.unreadable {
				nodeAgent.store = failingGetStore{StateStore: nodeAgent.store, failedKey: stateKey}
			}
			nodeAgent.reconcileDesiredInstance(t.Context(), instance)

			wantFetches := 1
			if testCase.delivered {
				wantFetches = 2
			}
			_, started := recordingRuntime.startedSpec("inst-1")
			if deliveryClient.fetches() != wantFetches || started != testCase.delivered {
				t.Errorf("fetches = %d, started = %v; want %d, %v", deliveryClient.fetches(), started, wantFetches, testCase.delivered)
			}
		})
	}
}

// TestRefusalReasonIsShownOnce: the instance's reason names the refusal's detail, without repeating
// the reason or the secret names the server's text already has.
func TestRefusalReasonIsShownOnce(t *testing.T) {
	for _, testCase := range []struct {
		name  string // name of the case.
		body  string // body is the server's 403.
		shown string // shown is the instance's status reason.
	}{
		{name: "disabled_node", body: `{"error":"not_authorized: node is disabled","reason":"not_authorized"}`,
			shown: "waiting for secrets: not_authorized: node is disabled"},
		{name: "secrets_named", body: `{"error":"not_authorized: no grant (db-password)","reason":"not_authorized","secrets":["db-password"]}`,
			shown: "waiting for secrets: not_authorized: no grant (db-password)"},
		{name: "no_text", body: `{"reason":"not_authorized"}`, shown: "waiting for secrets: not_authorized"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			nodeAgent, deliveryClient, _, memoryStore, _ := newDeliveryTestAgent(t)
			_, refusal := decodeSecretDeliveryResponse(http.StatusForbidden, []byte(testCase.body))
			deliveryClient.setDeliveryError(refusal)

			nodeAgent.reconcileDesiredInstance(t.Context(), placedInstanceInfo{id: "inst-1", service: "web"})

			shown, getError := memoryStore.Get(t.Context(), types.KeyObservedInstanceStatusReason("inst-1"))
			if getError != nil || string(shown.Value) != testCase.shown {
				t.Errorf("status reason = %v %v, want %q", shown, getError, testCase.shown)
			}
		})
	}
}
