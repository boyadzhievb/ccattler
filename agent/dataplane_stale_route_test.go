// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/network"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// staleRouteService is a nested service name, as tenants use (M230).
const staleRouteService = "team/db"

// routeBackendsSeenBy reconciles the data plane of node-1 and returns the addresses of each route's backends.
func routeBackendsSeenBy(dataPlaneReconciler *DataPlaneReconciler, dataPlane *network.SimulatorDataPlane) map[string][]string {
	dataPlaneReconciler.Reconcile(context.Background())
	backends := make(map[string][]string)
	for _, route := range dataPlane.LastReconciledRoutes() {
		backends[route.RouteName] = []string{}
		for _, backend := range route.Backends {
			backends[route.RouteName] = append(backends[route.RouteName], backend.Address+":"+strconv.Itoa(backend.Port))
		}
	}
	return backends
}

// TestStickyRouteLeavesOutStaleNodes: a sticky gate has no backend on a node without a heartbeat, as the
// service address has none (M356, correctness finding C1).
func TestStickyRouteLeavesOutStaleNodes(t *testing.T) {
	const lost, live, unknown = "10.0.2.2:80", "10.0.3.2:80", "10.0.9.9:80"
	ctx := context.Background()
	factStore := store.NewMemoryStore()
	defer func() { _ = factStore.Close() }()
	put := func(key string, value string) {
		if _, putError := factStore.Put(ctx, key, []byte(value)); putError != nil {
			t.Fatal(putError)
		}
	}
	heartbeat := func(nodeID string, age time.Duration) {
		put(types.KeyLeaseNode(nodeID), strconv.FormatInt(time.Now().Add(-age).UnixMilli(), 10))
	}
	if _, writeError := types.WriteServiceVIP(ctx, factStore, types.ServiceVIP{Service: staleRouteService, VIP: "10.200.0.1", Port: 80}); writeError != nil {
		t.Fatal(writeError)
	}
	for _, sticky := range []string{"cookie", "source-ip"} {
		put("desired/route/"+sticky+"/service", staleRouteService)
		put("desired/route/"+sticky+"/sticky", sticky)
		put(types.KeyDerivedRouteBackends(sticky), lost+","+live+","+unknown)
	}
	put(types.KeyEndpoint(staleRouteService, "db-0", 80), lost)
	put(types.KeyObservedInstanceNode("db-0"), "node-2")
	put(types.KeyEndpoint(staleRouteService, "db-1", 80), live)
	put(types.KeyObservedInstanceNode("db-1"), "node-3")

	dataPlane := network.NewSimulatorDataPlane()
	nodeAgent := New("node-1", factStore, runtime.NewSimulatorRuntime())
	nodeAgent.SetDataPlaneProvider(dataPlane)
	assertRoutes := func(step string, want ...string) {
		t.Helper()
		got := routeBackendsSeenBy(nodeAgent.dataPlaneReconciler, dataPlane)
		for _, sticky := range []string{"cookie", "source-ip"} {
			if !slices.Equal(got[sticky], want) {
				t.Errorf("%s, %s route: backends %v, want %v", step, sticky, got[sticky], want)
			}
		}
	}

	heartbeat("node-2", time.Hour)
	heartbeat("node-3", 0)
	assertRoutes("node-2 silent", live, unknown)
	heartbeat("node-2", 0)
	assertRoutes("node-2 back", lost, live, unknown)

	heartbeat("node-2", time.Hour)
	put(types.KeyEndpoint(staleRouteService, "db-2", 80), lost) // the address is reused by an instance elsewhere
	put(types.KeyObservedInstanceNode("db-2"), "node-3")
	assertRoutes("address also used by a live instance", lost, live, unknown)

	put(types.KeyObservedInstanceNode("db-2"), "node-2")
	heartbeat("node-3", time.Hour)
	put(types.KeyDerivedRouteBackends("cookie"), lost+","+live)
	put(types.KeyDerivedRouteBackends("source-ip"), lost+","+live)
	assertRoutes("every node silent")
}

// TestStickyRouteOfWaitingStatefulInstance: leaving the backend out changes no fact of the instance and makes
// no second one (M356, C1).
func TestStickyRouteOfWaitingStatefulInstance(t *testing.T) {
	cluster := newStatefulCluster(t, "1", "node-1", "node-2")
	cluster.settle(t)
	instanceID := statefulInstanceID("0")
	lostNodeID := cluster.value(types.KeyPlacementInstance(instanceID))
	survivor := "node-1"
	if lostNodeID == survivor {
		survivor = "node-2"
	}
	const address = "10.0.2.2:5432"
	if _, writeError := types.WriteServiceVIP(context.Background(), cluster.store,
		types.ServiceVIP{Service: exclusiveService, VIP: "10.200.0.1", Port: 5432}); writeError != nil {
		t.Fatal(writeError)
	}
	cluster.put(t, "desired/route/gate/service", exclusiveService)
	cluster.put(t, "desired/route/gate/sticky", "cookie")
	cluster.put(t, types.KeyDerivedRouteBackends("gate"), address)
	cluster.put(t, types.KeyEndpoint(exclusiveService, instanceID, 5432), address)

	cluster.nodes[lostNodeID].down = true
	cluster.clockOffset += lossAdvance
	cluster.settle(t)
	cluster.put(t, types.KeyLeaseNode(lostNodeID), "1")
	dataPlane := network.NewSimulatorDataPlane()
	cluster.nodes[survivor].nodeAgent.SetDataPlaneProvider(dataPlane)
	if got := routeBackendsSeenBy(cluster.nodes[survivor].nodeAgent.dataPlaneReconciler, dataPlane); len(got["gate"]) != 0 {
		t.Errorf("backends %v, want none", got["gate"])
	}
	cluster.settle(t)

	if got := instanceIDs(t, cluster); !slices.Equal(got, []string{instanceID}) {
		t.Errorf("instances are %v, want only %s", got, instanceID)
	}
	if got := cluster.value(types.KeyEndpoint(exclusiveService, instanceID, 5432)); got != address {
		t.Errorf("endpoint fact %q, want it unchanged", got)
	}
}
