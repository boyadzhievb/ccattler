// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// node_admin_state_test.go checks what the administrator's decision about a node means for secret
// delivery, and that an agent cannot change it (M370).
package security

import (
	"context"
	"errors"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// errDecisionUnreadable is the injected read error.
var errDecisionUnreadable = errors.New("cannot read the decision")

// unreadableDecisionStore fails every read of a node's administrative state.
type unreadableDecisionStore struct{ store.StateStore }

// Get fails for the administrative state.
func (unreadable unreadableDecisionStore) Get(ctx context.Context, key string) (*store.Fact, error) {
	if key == types.KeyDesiredNodeAdministrativeState("node-1") {
		return nil, errDecisionUnreadable
	}
	return unreadable.StateStore.Get(ctx, key)
}

// TestDisabledNodeGetsNoSecrets: spec node-administration, "Instance with secrets after a reboot".
// What an agent's start writes changes nothing; only enabling does. Gate keys follow the same rule.
func TestDisabledNodeGetsNoSecrets(t *testing.T) {
	fixture, gateKeyService := newGateKeyDeliveryTestFixture(t)
	decisionKey := types.KeyDesiredNodeAdministrativeState("node-1")
	assertDelivery := func(step string, delivered bool) {
		t.Helper()
		_, instanceError := fixture.deliveryService.DeliverInstanceSecrets(context.Background(), "node-1", "inst-1")
		_, gateError := gateKeyService.DeliverGateKeys(context.Background(), "node-1")
		for kind, deliveryError := range map[string]error{"secrets": instanceError, "gate keys": gateError} {
			var refusal *SecretDeliveryRefusal
			switch {
			case delivered && deliveryError != nil:
				t.Errorf("%s: %s refused: %v", step, kind, deliveryError)
			case !delivered && (!errors.As(deliveryError, &refusal) || refusal.Detail != "node is disabled"):
				t.Errorf("%s: %s: %v, want the refusal of a disabled node", step, kind, deliveryError)
			}
		}
	}

	assertDelivery("available", true)
	putTestFact(t, fixture.rawStore, decisionKey, string(types.NodeAdministrativeDisabled))
	assertDelivery("disabled", false)
	if writeError := types.WriteNode(context.Background(), fixture.rawStore, types.Node{ID: "node-1"}); writeError != nil {
		t.Fatal(writeError)
	}
	assertDelivery("after the agent's start", false)
	putTestFact(t, fixture.rawStore, types.KeyObservedNodeState("node-1"), string(types.NodeUnreachable))
	putTestFact(t, fixture.rawStore, types.KeyObservedNodeState("node-1"), string(types.NodeAlive))
	assertDelivery("after silence", false)
	putTestFact(t, fixture.rawStore, decisionKey, "not-known-here")
	assertDelivery("unknown decision", false)
	putTestFact(t, fixture.rawStore, decisionKey, string(types.NodeAdministrativeDraining))
	assertDelivery("draining", true)
	if deleteError := fixture.rawStore.Delete(context.Background(), decisionKey); deleteError != nil {
		t.Fatal(deleteError)
	}
	assertDelivery("enabled", true)

	readError := checkDeliveryNode(context.Background(), unreadableDecisionStore{fixture.deliveryStore}, "node-1")
	var refusal *SecretDeliveryRefusal
	if !errors.Is(readError, errDecisionUnreadable) || errors.As(readError, &refusal) {
		t.Errorf("unreadable decision: %v, want the store's error and no delivery", readError)
	}
}

// TestAgentRoleCannotChangeAdministrativeState: spec node-administration, "Agent tries to write it".
func TestAgentRoleCannotChangeAdministrativeState(t *testing.T) {
	authorizer := NewRBACAuthorizer()
	for _, builtinRole := range BuiltinRoles() {
		authorizer.AddRole(builtinRole)
	}
	authorizer.BindRole(RoleBinding{Principal: "node:node-1", RoleName: "node-agent"})
	key := types.KeyDesiredNodeAdministrativeState("node-1")
	for _, permission := range []Permission{PermissionWrite, PermissionDelete} {
		if authorizer.Authorize("node:node-1", permission, key) == nil {
			t.Errorf("a node agent may %v %s", permission, key)
		}
	}
}

// TestOldDisabledValueGetsNoSecrets: spec node-administration, "Secrets during the upgrade". A node an
// older server disabled, not converted yet, gets neither secrets nor gate keys; a drained one does.
func TestOldDisabledValueGetsNoSecrets(t *testing.T) {
	for oldState, delivered := range map[string]bool{"disabled": false, "draining": true} {
		fixture, gateKeyService := newGateKeyDeliveryTestFixture(t)
		putTestFact(t, fixture.rawStore, types.KeyObservedNodeState("node-1"), oldState)

		_, instanceError := fixture.deliveryService.DeliverInstanceSecrets(context.Background(), "node-1", "inst-1")
		_, gateError := gateKeyService.DeliverGateKeys(context.Background(), "node-1")

		for kind, deliveryError := range map[string]error{"secrets": instanceError, "gate keys": gateError} {
			var refusal *SecretDeliveryRefusal
			switch {
			case delivered && deliveryError != nil:
				t.Errorf("%s: %s refused: %v", oldState, kind, deliveryError)
			case !delivered && (!errors.As(deliveryError, &refusal) || refusal.Detail != "node is disabled"):
				t.Errorf("%s: %s: %v, want the refusal of a disabled node", oldState, kind, deliveryError)
			}
		}
	}
}

// TestAPIAndControllerRolesReadServerReports: both may ask which servers are older (M370 D12).
func TestAPIAndControllerRolesReadServerReports(t *testing.T) {
	rawStore := store.NewMemoryStore()
	defer func() { _ = rawStore.Close() }()
	putTestFact(t, rawStore, types.KeyObservedKeyringReplica("cp-old"), "{}")
	authorizer := NewRBACAuthorizer()
	for _, builtinRole := range BuiltinRoles() {
		authorizer.AddRole(builtinRole)
	}
	for principal, role := range map[string]string{APIServerPrincipal: "api-server", "service:controllers": "controller"} {
		authorizer.BindRole(RoleBinding{Principal: principal, RoleName: role})
		authorizedStore := NewAuthorizedStore(rawStore, authorizer, nil)
		authorizedStore.SetServicePrincipal(principal)

		older, readError := OlderServers(context.Background(), authorizedStore, "cp-new")

		if readError != nil || len(older) != 1 || older[0] != "cp-old" {
			t.Errorf("%s: %v, %v; want cp-old", role, older, readError)
		}
	}
}

// TestOwnReportIsNotOlder: the report a running server publishes holds no server back (M370 D12).
func TestOwnReportIsNotOlder(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer func() { _ = factStore.Close() }()
	keyringCodec, codecError := NewKeyringEnvelopeCodec(context.Background(), factStore, newTestKeyProvider(t), nil)
	if codecError != nil {
		t.Fatal(codecError)
	}
	keyringCodec.publishKeyringReplicaReport(context.Background(), "cp-1", "v-test", 0)

	older, readError := OlderServers(context.Background(), factStore, "cp-2")

	if readError != nil || len(older) != 0 {
		t.Errorf("older servers %v, %v; want none", older, readError)
	}
}
