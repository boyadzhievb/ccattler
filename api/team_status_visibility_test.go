// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/boyadzhievb/ccattler/types"
)

// secondNodeID is the node web-b2 runs on in the status tests.
const secondNodeID = "node-2"

// teamStatusNodeFields are the JSON fields a team reader's node entry may
// hold: aggregate health only (spec service-ownership, D6).
var teamStatusNodeFields = []string{
	"id", "state", "instances", "available_cpu", "capacity_cpu", "available_memory", "capacity_memory",
	"utilization_cpu", "utilization_memory",
}

// newTeamStatusFixture adds two nodes, a volume and a cloud identity bound
// to checkout to the M296 fixture, with web-b2 on the second node.
func newTeamStatusFixture(t *testing.T) *teamVisibilityServer {
	t.Helper()
	fixture := newTeamVisibilityServer(t)
	statusFacts := map[string]string{
		types.KeyPlacementInstance(webInstanceID):                      secondNodeID,
		types.KeyObservedVolumeState("data"):                           "attached",
		types.KeyDesiredCloudIdentityProvider("aws-reader"):            "aws",
		types.KeyDesiredServiceCloudIdentity("checkout", "aws-reader"): "",
	}
	for _, nodeID := range []string{fixtureNodeID, secondNodeID} {
		statusFacts[types.KeyObservedNodeState(nodeID)] = "ready"
		statusFacts[types.KeyObservedNodeCapacityCPU(nodeID)] = "4000"
		statusFacts[types.KeyObservedNodeCapacityMemory(nodeID)] = "8000000000"
		statusFacts[types.KeyObservedNode(nodeID)+"/images"] = "nginx:1.28"
	}
	putFacts(t, fixture.rawStore, statusFacts)
	return fixture
}

// readStatus reads /api/status as readerName and decodes it.
func readStatus(t *testing.T, apiServer *Server, readerName string) (ClusterStatus, string) {
	t.Helper()
	response := serveAsUser(apiServer, readerName, http.MethodGet, "/api/status", "")
	if response.Code != http.StatusOK {
		t.Fatalf("%s status: HTTP %d %s", readerName, response.Code, response.Body.String())
	}
	var status ClusterStatus
	if decodeError := json.Unmarshal(response.Body.Bytes(), &status); decodeError != nil {
		t.Fatal(decodeError)
	}
	return status, response.Body.String()
}

// statusSummary is what the status tests compare per reader.
type statusSummary struct {
	networkServices  []string       // networkServices are the services with a networking entry
	endpointServices []string       // endpointServices are the services with an endpoint entry
	instanceIDs      []string       // instanceIDs are the listed instances
	volumeCount      int            // volumeCount is the number of volume entries
	identityCount    int            // identityCount is the number of cloud identity entries
	placedByNode     map[string]int // placedByNode is each node entry's placed instance count
	checkoutRunning  int            // checkoutRunning is checkout's running count
}

// summarizeStatus extracts the compared fields from a status.
func summarizeStatus(status ClusterStatus) statusSummary {
	summary := statusSummary{volumeCount: len(status.Volumes), identityCount: len(status.CloudIdentities), placedByNode: make(map[string]int)}
	for _, networkEntry := range status.Networking {
		summary.networkServices = append(summary.networkServices, networkEntry.ServiceName)
	}
	for _, endpointEntry := range status.Endpoints {
		if !slices.Contains(summary.endpointServices, endpointEntry.Service) {
			summary.endpointServices = append(summary.endpointServices, endpointEntry.Service)
		}
	}
	for _, instanceEntry := range status.Instances {
		summary.instanceIDs = append(summary.instanceIDs, instanceEntry.ID)
	}
	for _, nodeEntry := range status.Nodes {
		summary.placedByNode[nodeEntry.ID] = nodeEntry.PlacedInstances
	}
	for _, serviceEntry := range status.Services {
		if serviceEntry.Name == "checkout" {
			summary.checkoutRunning = serviceEntry.RunningCount
		}
	}
	return summary
}

// TestTeamStatusShowsOnlyOwnedServicesData: spec service-ownership, "Status
// for a team reader". The payments reader gets checkout's networking and
// endpoints only, no job instance, no volumes, no cloud identities, and both
// nodes counting only checkout-a1; the cluster reader gets everything.
func TestTeamStatusShowsOnlyOwnedServicesData(t *testing.T) {
	fixture := newTeamStatusFixture(t)
	paymentsStatus, paymentsBody := readStatus(t, fixture.apiServer, paymentsReader)
	payments := summarizeStatus(paymentsStatus)
	if !slices.Equal(payments.networkServices, []string{"checkout"}) || !slices.Equal(payments.endpointServices, []string{"checkout"}) {
		t.Errorf("payments networking %v endpoints %v, want only checkout's", payments.networkServices, payments.endpointServices)
	}
	if !slices.Equal(payments.instanceIDs, []string{checkoutInstanceID}) {
		t.Errorf("payments instances %v, want only %s", payments.instanceIDs, checkoutInstanceID)
	}
	if payments.volumeCount != 0 || payments.identityCount != 0 {
		t.Errorf("payments got %d volumes and %d cloud identities, want none: %s", payments.volumeCount, payments.identityCount, paymentsBody)
	}
	if payments.placedByNode[fixtureNodeID] != 1 || payments.placedByNode[secondNodeID] != 0 || len(payments.placedByNode) != 2 {
		t.Errorf("payments node counts %v, want %s=1 (checkout-a1 only) and %s=0", payments.placedByNode, fixtureNodeID, secondNodeID)
	}
	if payments.checkoutRunning != 1 {
		t.Errorf("payments checkout running count %d, want 1 (the job instance is not checkout's)", payments.checkoutRunning)
	}

	clusterStatus, _ := readStatus(t, fixture.apiServer, clusterReader)
	cluster := summarizeStatus(clusterStatus)
	if len(cluster.networkServices) != 3 || len(cluster.endpointServices) != 3 || cluster.volumeCount != 1 || cluster.identityCount != 1 {
		t.Errorf("cluster networking %v endpoints %v volumes %d identities %d, want 3, 3, 1, 1",
			cluster.networkServices, cluster.endpointServices, cluster.volumeCount, cluster.identityCount)
	}
	if !slices.Contains(cluster.instanceIDs, jobInstanceID) || !slices.Contains(cluster.instanceIDs, webInstanceID) {
		t.Errorf("cluster instances %v, want the job instance and web-b2 too", cluster.instanceIDs)
	}
	if cluster.placedByNode[fixtureNodeID] != 3 || cluster.placedByNode[secondNodeID] != 1 {
		t.Errorf("cluster node counts %v, want %s=3 and %s=1", cluster.placedByNode, fixtureNodeID, secondNodeID)
	}
}

// TestTeamStatusNodeEntriesCarryOnlyAggregateHealth: spec service-ownership,
// "A team reader's node entries hold only aggregate health". Every JSON
// field of the payments reader's node entries is on the aggregate list (a
// field added to NodeStatus later fails here until it is classified), and
// the placed count holds only the team's own instances.
func TestTeamStatusNodeEntriesCarryOnlyAggregateHealth(t *testing.T) {
	fixture := newTeamStatusFixture(t)
	response := serveAsUser(fixture.apiServer, paymentsReader, http.MethodGet, "/api/status", "")
	var rawStatus struct {
		Nodes []map[string]json.RawMessage `json:"nodes"` // Nodes are the node entries as raw JSON fields
	}
	if decodeError := json.Unmarshal(response.Body.Bytes(), &rawStatus); decodeError != nil || len(rawStatus.Nodes) != 2 {
		t.Fatalf("payments status: HTTP %d nodes %d (%v): %s", response.Code, len(rawStatus.Nodes), decodeError, response.Body.String())
	}
	for _, nodeEntry := range rawStatus.Nodes {
		for fieldName := range nodeEntry {
			if !slices.Contains(teamStatusNodeFields, fieldName) {
				t.Errorf("payments node entry holds %q, which is not aggregate health", fieldName)
			}
		}
		if string(nodeEntry["id"]) == `"`+fixtureNodeID+`"` && string(nodeEntry["instances"]) != "1" {
			t.Errorf("payments node %s counts %s instances, want 1 (its own checkout-a1)", fixtureNodeID, nodeEntry["instances"])
		}
	}
}
