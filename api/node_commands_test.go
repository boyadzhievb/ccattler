// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// node_commands_test.go checks what drain, disable-node and enable-node write, also when another
// command or a store error comes in between (M370).
package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// errNodeStoreBroken is the injected store error.
var errNodeStoreBroken = errors.New("store is broken")

// hookedNodeStore runs a hook before each transaction and can fail reads of one key and all writes.
type hookedNodeStore struct {
	store.StateStore
	beforeTransaction func()
	failedReadKey     string
	failWrites        bool
}

// Get fails for the failed key.
func (hooked *hookedNodeStore) Get(ctx context.Context, key string) (*store.Fact, error) {
	if key == hooked.failedReadKey {
		return nil, errNodeStoreBroken
	}
	return hooked.StateStore.Get(ctx, key)
}

// Transaction runs the hook, then fails or delegates.
func (hooked *hookedNodeStore) Transaction(ctx context.Context, compares []store.Compare, onSuccess []store.Op, onFailure []store.Op) (bool, error) {
	if hooked.beforeTransaction != nil {
		hooked.beforeTransaction()
	}
	if hooked.failWrites {
		return false, errNodeStoreBroken
	}
	return hooked.StateStore.Transaction(ctx, compares, onSuccess, onFailure)
}

// sendNodeCommand serves one node command for node-1 and returns the status and body.
func sendNodeCommand(t *testing.T, factStore store.StateStore, command string) (int, string) {
	t.Helper()
	apiServer := NewServer(factStore)
	configureTestAuth(apiServer)
	testServer := httptest.NewServer(apiServer.Handler())
	defer testServer.Close()
	response, postError := http.Post(testServer.URL+"/api/node/"+command, "application/json", strings.NewReader(`{"node_id":"node-1"}`))
	if postError != nil {
		t.Fatal(postError)
	}
	defer func() { _ = response.Body.Close() }()
	body, _ := io.ReadAll(response.Body)
	return response.StatusCode, string(body)
}

// newMemoryNodeStore returns an empty memory store that the test closes.
func newMemoryNodeStore(t *testing.T) *store.MemoryStore {
	t.Helper()
	factStore := store.NewMemoryStore()
	t.Cleanup(func() { _ = factStore.Close() })
	return factStore
}

// newNodeCommandStore returns a memory store with node-1 as seedNodeCommandStore leaves it.
func newNodeCommandStore(t *testing.T, liveness types.NodeState, decision types.NodeAdministrativeState) store.StateStore {
	t.Helper()
	return seedNodeCommandStore(t, newMemoryNodeStore(t), liveness, decision)
}

// seedNodeCommandStore puts node-1 in the liveness and administrative state, "" for none.
func seedNodeCommandStore(t *testing.T, factStore store.StateStore, liveness types.NodeState, decision types.NodeAdministrativeState) store.StateStore {
	t.Helper()
	putNodeFact(t, factStore, types.KeyObservedNodeState("node-1"), string(liveness))
	if decision != "" {
		putNodeFact(t, factStore, types.KeyDesiredNodeAdministrativeState("node-1"), string(decision))
	}
	return factStore
}

// putNodeFact writes one fact.
func putNodeFact(t *testing.T, factStore store.StateStore, key string, value string) {
	t.Helper()
	if _, putError := factStore.Put(context.Background(), key, []byte(value)); putError != nil {
		t.Fatal(putError)
	}
}

// nodeFactValue returns the fact's value, "" without one.
func nodeFactValue(factStore store.StateStore, key string) string {
	fact, getError := factStore.Get(context.Background(), key)
	if getError != nil {
		return ""
	}
	return string(fact.Value)
}

// TestEnableDoesNotMakeNodeAlive: spec node-administration, "Enabling an unreachable node".
func TestEnableDoesNotMakeNodeAlive(t *testing.T) {
	factStore := newNodeCommandStore(t, types.NodeUnreachable, types.NodeAdministrativeDisabled)

	status, body := sendNodeCommand(t, factStore, "enable")

	if status != http.StatusOK || !strings.Contains(body, "unreachable") {
		t.Errorf("answer %d %s, want ok with a note that the node is unreachable", status, body)
	}
	if got := nodeFactValue(factStore, types.KeyObservedNodeState("node-1")); got != string(types.NodeUnreachable) {
		t.Errorf("the node reports %q, want unreachable", got)
	}
	if got := nodeFactValue(factStore, types.KeyDesiredNodeAdministrativeState("node-1")); got != "" {
		t.Errorf("the decision %q is left", got)
	}
	revision, _ := factStore.Revision(context.Background())
	if status, body = sendNodeCommand(t, factStore, "enable"); status != http.StatusOK {
		t.Errorf("enabling an available node: %d %s", status, body)
	}
	if after, _ := factStore.Revision(context.Background()); after != revision {
		t.Error("enabling an available node wrote something")
	}
}

// TestConcurrentNodeCommands: spec node-administration, "Two commands at the same moment". The other
// command commits between the read and the write of the first, which reads again.
func TestConcurrentNodeCommands(t *testing.T) {
	testConcurrentNodeCommands(t, func(t *testing.T) store.StateStore { return newMemoryNodeStore(t) })
}

// testConcurrentNodeCommands runs the orders on the stores newStore returns, each empty.
func testConcurrentNodeCommands(t *testing.T, newStore func(t *testing.T) store.StateStore) {
	for _, testCase := range []struct {
		name   string                        // name of the order.
		first  string                        // first reads first and writes last.
		second string                        // second commits in between.
		want   types.NodeAdministrativeState // want is the decision left.
	}{
		{name: "enable_during_drain", first: "drain", second: "enable", want: types.NodeAdministrativeDraining},
		{name: "drain_during_enable", first: "enable", second: "drain", want: ""},
		{name: "drain_during_disable", first: "disable", second: "drain", want: types.NodeAdministrativeDisabled},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			factStore := seedNodeCommandStore(t, newStore(t), types.NodeAlive, types.NodeAdministrativeDisabled)
			interrupted := false
			hooked := &hookedNodeStore{StateStore: factStore, beforeTransaction: func() {
				if !interrupted {
					interrupted = true
					sendNodeCommand(t, factStore, testCase.second)
				}
			}}

			if status, body := sendNodeCommand(t, hooked, testCase.first); status != http.StatusOK {
				t.Fatalf("answer %d %s", status, body)
			}

			if got := nodeFactValue(factStore, types.KeyDesiredNodeAdministrativeState("node-1")); got != string(testCase.want) {
				t.Errorf("the decision is %q, want %q", got, testCase.want)
			}
		})
	}
	t.Run("changed_every_time", func(t *testing.T) {
		factStore := seedNodeCommandStore(t, newStore(t), types.NodeAlive, "")
		attempts := 0
		hooked := &hookedNodeStore{StateStore: factStore, beforeTransaction: func() {
			attempts++
			putNodeFact(t, factStore, types.KeyDesiredNodeAdministrativeState("node-1"), "changed-"+strconv.Itoa(attempts))
		}}

		status, body := sendNodeCommand(t, hooked, "drain")

		if status != http.StatusConflict || attempts != nodeCommandAttempts {
			t.Errorf("answer %d %s after %d attempts, want a conflict after %d", status, body, attempts, nodeCommandAttempts)
		}
		if got := nodeFactValue(factStore, types.KeyDerivedNodeDrainStarted("node-1")); got != "" {
			t.Errorf("a drain that was not written left its start %q", got)
		}
	})
}

// TestNodeCommandReportsFailedWrite: spec node-administration, "Store error".
func TestNodeCommandReportsFailedWrite(t *testing.T) {
	for _, command := range []string{"drain", "disable", "enable"} {
		for name, broken := range map[string]hookedNodeStore{
			"write": {failWrites: true},
			"read":  {failedReadKey: types.KeyDesiredNodeAdministrativeState("node-1")},
		} {
			t.Run(command+"/"+name, func(t *testing.T) {
				factStore := newNodeCommandStore(t, types.NodeAlive, types.NodeAdministrativeDisabled)
				revision, _ := factStore.Revision(context.Background())
				broken.StateStore = factStore

				status, body := sendNodeCommand(t, &broken, command)

				if status != http.StatusInternalServerError || !strings.Contains(body, errNodeStoreBroken.Error()) {
					t.Errorf("answer %d %s, want the store's error", status, body)
				}
				if after, _ := factStore.Revision(context.Background()); after != revision {
					t.Error("something was written")
				}
			})
		}
	}
}

// TestDrainRemovesAnEarlierCompletion: drain records its start and initiator and removes the old mark.
func TestDrainRemovesAnEarlierCompletion(t *testing.T) {
	factStore := newNodeCommandStore(t, types.NodeAlive, "")
	putNodeFact(t, factStore, types.KeyDerivedNodeDrainComplete("node-1"), "true")

	if status, body := sendNodeCommand(t, factStore, "drain"); status != http.StatusOK {
		t.Fatalf("answer %d %s", status, body)
	}

	if nodeFactValue(factStore, types.KeyDerivedNodeDrainComplete("node-1")) != "" ||
		nodeFactValue(factStore, types.KeyDerivedNodeDrainStarted("node-1")) == "" ||
		nodeFactValue(factStore, types.KeyDerivedNodeDrainInitiator("node-1")) == "" {
		t.Error("want a start and an initiator, and no completion")
	}
	if got := nodeFactValue(factStore, types.KeyObservedNodeState("node-1")); got != string(types.NodeAlive) {
		t.Errorf("drain wrote the observed state %q", got)
	}
}

// apiServerRoleStore is factStore as the API server reads and writes it in production.
func apiServerRoleStore(factStore store.StateStore) store.StateStore {
	authorizer := security.NewRBACAuthorizer()
	for _, builtinRole := range security.BuiltinRoles() {
		authorizer.AddRole(builtinRole)
	}
	authorizer.BindRole(security.RoleBinding{Principal: security.APIServerPrincipal, RoleName: "api-server"})
	authorizedStore := security.NewAuthorizedStore(factStore, authorizer, nil)
	authorizedStore.SetServicePrincipal(security.APIServerPrincipal)
	return authorizedStore
}

// TestNodeCommandsRunUnderTheAPIServerRole: the commands write through the api-server store role, as
// "cca server" wires it, and status and describe show both facts (M370 D11).
func TestNodeCommandsRunUnderTheAPIServerRole(t *testing.T) {
	factStore := newMemoryNodeStore(t)
	putNodeFact(t, factStore, types.KeyObservedNode("node-1"), "")
	seedNodeCommandStore(t, factStore, types.NodeUnreachable, "")
	authorizedStore := apiServerRoleStore(factStore)

	for _, command := range []string{"drain", "enable", "disable"} {
		if status, body := sendNodeCommand(t, authorizedStore, command); status != http.StatusOK {
			t.Fatalf("%s: %d %s", command, status, body)
		}
	}

	status, statusError := buildStatusFromStore(context.Background(), authorizedStore, authorizedStore, nil, false)
	if statusError != nil || len(status.Nodes) != 1 {
		t.Fatalf("status: %+v, %v", status, statusError)
	}
	describe, describeError := buildNodeDescribe(context.Background(), authorizedStore, nil, "node-1")
	if describeError != nil {
		t.Fatal(describeError)
	}
	for place, got := range map[string]string{
		"status":   types.DescribeNodeState(status.Nodes[0].State, status.Nodes[0].AdministrativeState),
		"describe": types.DescribeNodeState(describe.State, describe.AdministrativeState),
	} {
		if got != "unreachable, disabled" {
			t.Errorf("%s shows %q, want \"unreachable, disabled\"", place, got)
		}
	}
}
