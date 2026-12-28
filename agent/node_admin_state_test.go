// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// node_admin_state_test.go drives drain, disable-node and enable-node through the API, the real
// controllers, scheduler and agents: restarts, silence, death and per-node services (M370).
package agent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/api"
	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/types"
)

// agentStartWait bounds how long a test waits for a started agent's first heartbeat.
const agentStartWait = 10 * time.Second

// nodeCommand serves "cca drain", "disable-node" or "enable-node" by the real API handler.
func nodeCommand(t *testing.T, cluster *exclusiveCluster, command string, nodeID string) {
	t.Helper()
	apiServer := api.NewServer(cluster.store)
	authorizer := security.NewAPIAuthorizer()
	authorizer.Grant("user:admin", security.CapabilityClusterAdmin, security.ScopeCluster)
	apiServer.SetAPIAuthorizer(authorizer)
	request := httptest.NewRequest(http.MethodPost, "/api/node/"+command, strings.NewReader(`{"node_id":"`+nodeID+`"}`))
	principal := security.Principal{Kind: security.PrincipalKindUser, Name: "admin"}
	request = request.WithContext(security.WithPrincipalStruct(request.Context(), principal))
	response := httptest.NewRecorder()
	apiServer.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("%s %s: %d %s", command, nodeID, response.Code, response.Body.String())
	}
}

// startAgentProcess does what "cca agent" does when it starts: it writes the node without a state
// and runs the agent until its first heartbeat.
func startAgentProcess(t *testing.T, cluster *exclusiveCluster, nodeID string) {
	t.Helper()
	node := cluster.restartAgent(t, nodeID)
	if writeError := types.WriteNode(t.Context(), cluster.store, types.Node{ID: nodeID,
		CapacityCPU: 4000, CapacityMemory: 8192, AvailableCPU: 4000, AvailableMemory: 8192}); writeError != nil {
		t.Fatal(writeError)
	}
	cluster.put(t, types.KeyLeaseNode(nodeID), "0")
	ctx, cancel := context.WithCancel(t.Context())
	finished := make(chan error, 1)
	go func() { finished <- node.nodeAgent.Run(ctx) }()
	deadline := time.After(agentStartWait)
	poll := time.NewTicker(time.Millisecond)
	defer poll.Stop()
	for cluster.value(types.KeyLeaseNode(nodeID)) == "0" {
		select {
		case <-poll.C:
		case <-deadline:
			t.Fatal("the agent sent no heartbeat")
		}
	}
	cancel()
	<-finished
}

// rebootNode ends every container of the node without a stop, as a machine reboot does, and starts
// its agent anew.
func rebootNode(t *testing.T, cluster *exclusiveCluster, nodeID string) {
	t.Helper()
	statuses, listError := cluster.nodes[nodeID].runtime.List(t.Context())
	if listError != nil {
		t.Fatal(listError)
	}
	for _, status := range statuses {
		if status.Running {
			cluster.nodes[nodeID].runtime.exit(status.ID)
		}
	}
	startAgentProcess(t, cluster, nodeID)
	cluster.nodes[nodeID].nodeAgent.crashLoopBaseDelay = time.Nanosecond
}

// silenceNode stops the node's heartbeat and agent for longer than the lease timeout.
func silenceNode(t *testing.T, cluster *exclusiveCluster, nodeID string) {
	t.Helper()
	cluster.nodes[nodeID].down = true
	cluster.clockOffset += lossAdvance
	cluster.settle(t)
}

// assertNodeState fails unless the node reports liveness and has the administrative state.
func assertNodeState(t *testing.T, cluster *exclusiveCluster, nodeID string, liveness types.NodeState, decision types.NodeAdministrativeState) {
	t.Helper()
	gotLiveness := cluster.value(types.KeyObservedNodeState(nodeID))
	gotDecision := cluster.value(types.KeyDesiredNodeAdministrativeState(nodeID))
	if gotLiveness != string(liveness) || gotDecision != string(decision) {
		t.Errorf("%s is %q, %q; want %q, %q", nodeID, gotLiveness, gotDecision, liveness, decision)
	}
}

// instancesPlacedOn returns the sorted non-stopped instances placed on the node.
func instancesPlacedOn(t *testing.T, cluster *exclusiveCluster, nodeID string) []string {
	t.Helper()
	var placed []string
	for _, instanceID := range instanceIDs(t, cluster) {
		if cluster.value(types.KeyPlacementInstance(instanceID)) == nodeID &&
			cluster.value(types.KeyDerivedInstanceControllerStopped(instanceID)) != "true" {
			placed = append(placed, instanceID)
		}
	}
	return placed
}

// commandsOutOfUse maps each command that takes a node out of use to the state it records.
var commandsOutOfUse = map[string]types.NodeAdministrativeState{
	"disable": types.NodeAdministrativeDisabled, "drain": types.NodeAdministrativeDraining,
}

// TestRebootedNodeStaysOutOfUse: spec node-administration, "Reboot of the machine".
func TestRebootedNodeStaysOutOfUse(t *testing.T) {
	for command, decision := range commandsOutOfUse {
		t.Run(command, func(t *testing.T) {
			cluster := newReplicatedCluster(t, "2", "node-1", "node-2")
			addDrainController(cluster)
			cluster.settle(t)
			nodeCommand(t, cluster, command, "node-1")
			cluster.settle(t)
			keptThere := instancesPlacedOn(t, cluster, "node-1")

			rebootNode(t, cluster, "node-1")
			cluster.settle(t)
			cluster.put(t, types.KeyEffectiveServiceInstances(exclusiveService), "4")
			cluster.settle(t)

			assertNodeState(t, cluster, "node-1", types.NodeAlive, decision)
			if got := instancesPlacedOn(t, cluster, "node-1"); !slices.Equal(got, keptThere) {
				t.Errorf("node-1 has %v, had %v before the reboot", got, keptThere)
			}
			if command == "drain" && containersOn(t, cluster, "node-1") != 0 {
				t.Errorf("a drained node runs %d containers", containersOn(t, cluster, "node-1"))
			}
		})
	}
}

// TestHeartbeatRecoveryKeepsAdministrativeState: spec node-administration, "Heartbeat lost and back".
func TestHeartbeatRecoveryKeepsAdministrativeState(t *testing.T) {
	for command, decision := range commandsOutOfUse {
		t.Run(command, func(t *testing.T) {
			cluster := newReplicatedCluster(t, "1", "node-1", "node-2")
			addDrainController(cluster)
			cluster.settle(t)
			nodeCommand(t, cluster, command, "node-1")
			silenceNode(t, cluster, "node-1")
			assertNodeState(t, cluster, "node-1", types.NodeUnreachable, decision)

			cluster.nodes["node-1"].down = false
			cluster.settle(t)
			assertNodeState(t, cluster, "node-1", types.NodeAlive, decision)
		})
	}
}

// TestDisabledNodeKeepsItsInstances: spec node-administration, "Reboot of a disabled node".
func TestDisabledNodeKeepsItsInstances(t *testing.T) {
	cluster := newExclusiveCluster(t, true, "node-1", "node-2")
	declareStateful(t, cluster)
	instanceID, node := cluster.startFirstInstance(t)
	cluster.settle(t)
	before := identityOf(cluster, instanceID)
	nodeID := node.runtime.nodeID
	nodeCommand(t, cluster, "disable", nodeID)
	cluster.settle(t)

	rebootNode(t, cluster, nodeID)
	cluster.settle(t)

	assertNodeState(t, cluster, nodeID, types.NodeAlive, types.NodeAdministrativeDisabled)
	assertRuns(t, cluster, instanceID)
	after := identityOf(cluster, instanceID)
	if after.node != before.node || after.incarnation != before.incarnation || after.address != before.address {
		t.Errorf("after the reboot %+v, was %+v", after, before)
	}
	if got := instanceIDs(t, cluster); !slices.Equal(got, []string{instanceID}) {
		t.Errorf("instances are %v, want only %s", got, instanceID)
	}
	cluster.recorder.assertNoOverlap(t)
}

// TestDisabledNodeCleansUpByTheUsualRules: spec node-administration, "Leftover container on a disabled
// node". The claim goes when the agent saw the container end, not because the node is disabled.
func TestDisabledNodeCleansUpByTheUsualRules(t *testing.T) {
	for name, stopFails := range map[string]bool{"container_removed": false, "container_stays": true} {
		t.Run(name, func(t *testing.T) {
			cluster := newExclusiveCluster(t, false, "node-1", "node-2")
			instanceID, node := cluster.startFirstInstance(t)
			cluster.settle(t)
			nodeCommand(t, cluster, "disable", node.runtime.nodeID)
			node.runtime.setFalseSuccess(instanceID, stopFails)

			cluster.put(t, types.KeyEffectiveServiceInstances(exclusiveService), "0")
			cluster.settle(t)

			running := containersOn(t, cluster, node.runtime.nodeID)
			claim := cluster.value(types.KeyObservedVolumeState(attachRepairVolumeName))
			if stopFails && (running != 1 || claim == string(types.VolumeAvailable)) {
				t.Errorf("%d containers, volume %q; want the running container to keep its claim", running, claim)
			}
			if !stopFails && (running != 0 || claim != string(types.VolumeAvailable)) {
				t.Errorf("%d containers, volume %q; want both released", running, claim)
			}
		})
	}
}

// newPerNodeCluster returns three nodes with the service declared to run one instance per node.
func newPerNodeCluster(t *testing.T) *exclusiveCluster {
	t.Helper()
	cluster := newReplicatedCluster(t, "3", "node-1", "node-2", "node-3")
	cluster.put(t, types.KeyDesiredService(exclusiveService), "")
	cluster.put(t, types.KeyDesiredServicePlacementMode(exclusiveService), string(types.PlacementModePerNode))
	cluster.controllers = append([]controllers.Controller{controllers.NewIntentResolverController()}, cluster.controllers...)
	addDrainController(cluster)
	cluster.settle(t)
	return cluster
}

// perNodeContainers returns the instance that runs on each node, "" for none; more than one fails.
func perNodeContainers(t *testing.T, cluster *exclusiveCluster) []string {
	t.Helper()
	running := make([]string, len(cluster.nodeIDs))
	for index, nodeID := range cluster.nodeIDs {
		statuses, listError := cluster.nodes[nodeID].runtime.List(t.Context())
		if listError != nil {
			t.Fatal(listError)
		}
		for _, status := range statuses {
			if status.Running && running[index] != "" {
				t.Fatalf("%s runs %s and %s", nodeID, running[index], status.ID)
			}
			if status.Running {
				running[index] = status.ID
			}
		}
	}
	return running
}

// assertOnlyNodeChanged fails unless every other node runs what it ran before and node-1 runs want.
func assertOnlyNodeChanged(t *testing.T, cluster *exclusiveCluster, before []string, want string, step string) {
	t.Helper()
	got := perNodeContainers(t, cluster)
	if !slices.Equal(got[1:], before[1:]) || got[0] != want {
		t.Errorf("%s: the nodes run %q, want %q then %q", step, got, want, before[1:])
	}
}

// TestDisableKeepsPerNodeInstances: spec node-administration, "Per-node service". No command and no
// death of one node stops an instance on another.
func TestDisableKeepsPerNodeInstances(t *testing.T) {
	cluster := newPerNodeCluster(t)
	before := perNodeContainers(t, cluster)
	if slices.Contains(before, "") {
		t.Fatalf("setup: the nodes run %q", before)
	}

	nodeCommand(t, cluster, "disable", "node-1")
	cluster.settle(t)
	assertOnlyNodeChanged(t, cluster, before, before[0], "disabled")

	nodeCommand(t, cluster, "enable", "node-1")
	cluster.settle(t)
	assertOnlyNodeChanged(t, cluster, before, before[0], "enabled")

	nodeCommand(t, cluster, "drain", "node-1")
	cluster.settle(t)
	assertOnlyNodeChanged(t, cluster, before, "", "drained")

	nodeCommand(t, cluster, "disable", "node-1")
	cluster.settle(t)
	assertOnlyNodeChanged(t, cluster, before, "", "disabled without an instance")

	nodeCommand(t, cluster, "enable", "node-1")
	cluster.settle(t)
	if got := perNodeContainers(t, cluster); !slices.Equal(got[1:], before[1:]) || got[0] == "" {
		t.Errorf("enabled again: the nodes run %q, had %q", got, before)
	}
}

// TestDisabledPerNodeInstanceThatFails: an instance that fails on a disabled node is not placed there
// again, and none elsewhere stops.
func TestDisabledPerNodeInstanceThatFails(t *testing.T) {
	cluster := newPerNodeCluster(t)
	before := perNodeContainers(t, cluster)
	nodeCommand(t, cluster, "disable", "node-1")
	cluster.settle(t)

	cluster.nodes["node-1"].runtime.exit(before[0])
	cluster.settle(t)
	cluster.settle(t)

	assertOnlyNodeChanged(t, cluster, before, "", "failed on the disabled node")
}

// TestDisabledPerNodeNodeThatDies: a disabled node that dies takes only its own instance with it.
func TestDisabledPerNodeNodeThatDies(t *testing.T) {
	cluster := newPerNodeCluster(t)
	before := perNodeContainers(t, cluster)
	nodeCommand(t, cluster, "disable", "node-1")
	silenceNode(t, cluster, "node-1")
	cluster.settle(t)

	got := perNodeContainers(t, cluster)
	if !slices.Equal(got[1:], before[1:]) {
		t.Errorf("the other nodes run %q, had %q", got[1:], before[1:])
	}
}

// TestDisabledNodeFailureIsSeen: spec node-administration, "Disabled node dies".
func TestDisabledNodeFailureIsSeen(t *testing.T) {
	for command, decision := range commandsOutOfUse {
		t.Run(command+"/stateless", func(t *testing.T) {
			cluster := newReplicatedCluster(t, "1", "node-1", "node-2")
			cluster.settle(t)
			lost := cluster.value(types.KeyPlacementInstance(instanceIDs(t, cluster)[0]))
			nodeCommand(t, cluster, command, lost)

			silenceNode(t, cluster, lost)
			cluster.settle(t)

			assertNodeState(t, cluster, lost, types.NodeUnreachable, decision)
			other := map[string]string{"node-1": "node-2", "node-2": "node-1"}[lost]
			if containersOn(t, cluster, other) != 1 {
				t.Errorf("%s runs %d containers, want the replacement", other, containersOn(t, cluster, other))
			}
		})
		t.Run(command+"/stateful", func(t *testing.T) {
			cluster := newStatefulCluster(t, "1", "node-1", "node-2")
			cluster.settle(t)
			instanceID := statefulInstanceID("0")
			before := identityOf(cluster, instanceID)
			nodeCommand(t, cluster, command, before.node)

			silenceNode(t, cluster, before.node)

			assertNodeState(t, cluster, before.node, types.NodeUnreachable, decision)
			assertWaitsFor(t, cluster, instanceID, before)
		})
	}
}

// TestDisablingDeadNodeKeepsFailure: spec node-administration, "Dead node is disabled".
func TestDisablingDeadNodeKeepsFailure(t *testing.T) {
	for command, decision := range commandsOutOfUse {
		t.Run(command, func(t *testing.T) {
			cluster := newStatefulCluster(t, "1", "node-1", "node-2")
			addDrainController(cluster)
			cluster.settle(t)
			instanceID := statefulInstanceID("0")
			before := identityOf(cluster, instanceID)
			silenceNode(t, cluster, before.node)

			nodeCommand(t, cluster, command, before.node)
			cluster.settle(t)

			assertNodeState(t, cluster, before.node, types.NodeUnreachable, decision)
			if cluster.value(types.KeyDerivedInstanceNodeFailure(instanceID)) != "true" {
				t.Error("the failure of the instance is gone")
			}
			assertWaitsFor(t, cluster, instanceID, before)
		})
	}
}

// replaceOnePerPass limits the failure controller to one replacement per pass, so the back-off of the
// first replacement holds the service's other failed instances back.
func replaceOnePerPass(cluster *exclusiveCluster) {
	for _, controller := range cluster.controllers {
		if failureController, isFailureController := controller.(*controllers.FailureController); isFailureController {
			failureController.MaxReplacementsPerCycle = 1
		}
	}
}

// heldBackOn returns the instances on the node that are marked failed and not replaced yet.
func heldBackOn(t *testing.T, cluster *exclusiveCluster, nodeID string) []string {
	t.Helper()
	return slices.DeleteFunc(instancesPlacedOn(t, cluster, nodeID), func(instanceID string) bool {
		return cluster.value(types.KeyDerivedInstanceNodeFailure(instanceID)) != "true"
	})
}

// TestDisablingDeadNodeReplacesStateless: spec node-administration, "Dead node is disabled". A stateless
// instance whose replacement is still held back when the command comes is replaced all the same (M366).
func TestDisablingDeadNodeReplacesStateless(t *testing.T) {
	for command, decision := range commandsOutOfUse {
		t.Run(command, func(t *testing.T) {
			cluster := newReplicatedCluster(t, "4", "node-1", "node-2")
			addDrainController(cluster)
			replaceOnePerPass(cluster)
			cluster.settle(t)
			if got := containersOn(t, cluster, "node-1"); got != 2 {
				t.Fatalf("node-1 runs %d containers, the test needs 2", got)
			}
			silenceNode(t, cluster, "node-1")
			heldBack := heldBackOn(t, cluster, "node-1")
			if len(heldBack) != 1 {
				t.Fatalf("held back before the command: %q, the test needs one", heldBack)
			}

			nodeCommand(t, cluster, command, "node-1")
			cluster.settle(t)

			assertNodeState(t, cluster, "node-1", types.NodeUnreachable, decision)
			if got := heldBackOn(t, cluster, "node-1"); !slices.Equal(got, heldBack) {
				t.Errorf("held back after the command: %q, want %q", got, heldBack)
			}
			cluster.clockOffset += lossAdvance // past the back-off
			cluster.settle(t)
			if got := containersOn(t, cluster, "node-2"); got != 4 {
				t.Errorf("node-2 runs %d containers, want all 4", got)
			}
		})
	}
}
