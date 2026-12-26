// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// dead_node_waiting_test.go drives the death of a node whose instance waits for something, through the
// real controllers, scheduler and agents (M370).
package agent

import (
	"path/filepath"
	"testing"

	"github.com/boyadzhievb/ccattler/types"
)

// giveSecretDelivery gives every node's agent a delivery client of its own that delivers.
func giveSecretDelivery(t *testing.T, cluster *exclusiveCluster) map[string]*fakeSecretDeliveryClient {
	t.Helper()
	clients := make(map[string]*fakeSecretDeliveryClient)
	for _, nodeID := range cluster.nodeIDs {
		clients[nodeID] = &fakeSecretDeliveryClient{secretValues: map[string][]byte{deliveryTestSecretName: []byte("s3cret")}}
		cluster.nodes[nodeID].nodeAgent.SetSecretDelivery(clients[nodeID], NewSecretMaterialStore(filepath.Join(t.TempDir(), "secrets")))
	}
	return clients
}

// rebootIntoSecretWait disables the node and reboots it: its new agent is refused the secrets.
func rebootIntoSecretWait(t *testing.T, cluster *exclusiveCluster, nodeID string, instanceID string) *fakeSecretDeliveryClient {
	t.Helper()
	nodeCommand(t, cluster, "disable", nodeID)
	rebootNode(t, cluster, nodeID)
	client := &fakeSecretDeliveryClient{secretValues: map[string][]byte{deliveryTestSecretName: []byte("s3cret")}}
	client.setDeliveryError(&SecretDeliveryError{Reason: SecretWaitNotAuthorized, Detail: "node is disabled"})
	cluster.nodes[nodeID].nodeAgent.SetSecretDelivery(client, NewSecretMaterialStore(filepath.Join(t.TempDir(), "secrets")))
	// A real agent has its client from the start: forget the wait of the harness's short start without one.
	clear(cluster.nodes[nodeID].nodeAgent.secretDeliveryWaits)
	cluster.settle(t)
	if client.fetches() == 0 {
		t.Fatal("setup: the rebooted agent did not ask for the secrets")
	}
	if state := cluster.value(types.KeyObservedInstanceState(instanceID)); state != string(types.InstanceWaitingForSecrets) {
		t.Fatalf("setup: %s is %q, want waiting-for-secrets", instanceID, state)
	}
	return client
}

// grantSecret makes the service need a secret.
func grantSecret(t *testing.T, cluster *exclusiveCluster) {
	t.Helper()
	cluster.put(t, types.KeyDesiredServiceSecret(exclusiveService, deliveryTestSecretName), "")
}

// instanceOf returns the service's one instance that is not stopped.
func instanceOf(t *testing.T, cluster *exclusiveCluster, service string) string {
	t.Helper()
	var found []string
	for _, instanceID := range instanceIDs(t, cluster) {
		if cluster.value(types.KeyObservedInstanceService(instanceID)) == service &&
			cluster.value(types.KeyDerivedInstanceControllerStopped(instanceID)) != "true" {
			found = append(found, instanceID)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%s has the instances %v, want one", service, found)
	}
	return found[0]
}

// otherNode is the second of the two nodes.
func otherNode(nodeID string) string {
	return map[string]string{"node-1": "node-2", "node-2": "node-1"}[nodeID]
}

// TestWaitingInstanceOnDeadNodeIsReplaced: spec node-administration, "Instance waiting for its secret
// on a disabled node that dies", and the other states an instance waits in.
func TestWaitingInstanceOnDeadNodeIsReplaced(t *testing.T) {
	t.Run("secret/stateless", func(t *testing.T) {
		cluster := newReplicatedCluster(t, "1", "node-1", "node-2")
		giveSecretDelivery(t, cluster)
		grantSecret(t, cluster)
		cluster.settle(t)
		instanceID := instanceOf(t, cluster, exclusiveService)
		lost := cluster.value(types.KeyPlacementInstance(instanceID))
		rebootIntoSecretWait(t, cluster, lost, instanceID)

		silenceNode(t, cluster, lost)
		cluster.settle(t)

		replacement := instanceOf(t, cluster, exclusiveService)
		if replacement == instanceID || containersOn(t, cluster, otherNode(lost)) != 1 {
			t.Errorf("%s was not replaced: %s runs %d containers", instanceID, otherNode(lost), containersOn(t, cluster, otherNode(lost)))
		}
	})

	t.Run("secret/group", func(t *testing.T) {
		cluster := newGroupCluster(t)
		giveSecretDelivery(t, cluster)
		grantSecret(t, cluster)
		cluster.settle(t)
		lost := groupNode(t, cluster)
		if lost == "" {
			t.Fatal("setup: the group does not run together")
		}
		rebootIntoSecretWait(t, cluster, lost, instanceOf(t, cluster, exclusiveService))

		silenceNode(t, cluster, lost)
		cluster.settle(t)

		if running := containersOn(t, cluster, otherNode(lost)); running != 2 {
			t.Errorf("%d containers run on %s, want both members", running, otherNode(lost))
		}
	})

	t.Run("secret/stateful", testStatefulSecretWaitOnDeadNode)

	for _, state := range []types.InstanceState{types.InstancePulling, types.InstanceImagePullBackoff} {
		t.Run(string(state), func(t *testing.T) {
			cluster := newReplicatedCluster(t, "1", "node-1", "node-2")
			cluster.settle(t)
			instanceID := instanceOf(t, cluster, exclusiveService)
			lost := cluster.value(types.KeyPlacementInstance(instanceID))
			cluster.nodes[lost].down = true
			cluster.put(t, types.KeyObservedInstanceState(instanceID), string(state))

			silenceNode(t, cluster, lost)
			cluster.settle(t)

			if replacement := instanceOf(t, cluster, exclusiveService); replacement == instanceID ||
				containersOn(t, cluster, otherNode(lost)) != 1 {
				t.Errorf("%s in %s was not replaced", instanceID, state)
			}
		})
	}
}

// testStatefulSecretWaitOnDeadNode: a stateful instance waits for its node with name and address, and
// runs there once the node is back and enabled.
func testStatefulSecretWaitOnDeadNode(t *testing.T) {
	cluster := newStatefulCluster(t, "1", "node-1", "node-2")
	giveSecretDelivery(t, cluster)
	grantSecret(t, cluster)
	cluster.settle(t)
	instanceID := statefulInstanceID("0")
	lost := cluster.value(types.KeyPlacementInstance(instanceID))
	client := rebootIntoSecretWait(t, cluster, lost, instanceID)
	before := identityOf(cluster, instanceID)

	silenceNode(t, cluster, lost)
	cluster.settle(t)

	assertWaitsFor(t, cluster, instanceID, before)
	if cluster.value(types.KeyDerivedInstanceNodeFailure(instanceID)) != "true" {
		t.Errorf("%s on the dead node is not marked failed", instanceID)
	}
	if after := identityOf(cluster, instanceID); after.address != before.address {
		t.Errorf("address %q, was %q", after.address, before.address)
	}
	cluster.nodes[lost].down = false
	cluster.settle(t)
	if containersOn(t, cluster, lost) != 0 {
		t.Error("the instance runs on a disabled node without its secret")
	}
	client.setDeliveryError(nil)
	nodeCommand(t, cluster, "enable", lost)
	cluster.settle(t)
	assertRuns(t, cluster, instanceID)
	if after := identityOf(cluster, instanceID); after.node != before.node || after.incarnation != before.incarnation {
		t.Errorf("after enable-node %+v, was %+v", after, before)
	}
}
