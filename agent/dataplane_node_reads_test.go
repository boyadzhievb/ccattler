// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/network"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// largeServiceSize needs more than one snapshot read.
const largeServiceSize = 300

// cycleReadStore counts a cycle's reads of instance node facts and fails a chosen one.
type cycleReadStore struct {
	store.StateStore
	reads      int             // reads counts Get calls and snapshot reads of node facts
	failRead   int             // failRead fails the read with this number; 0 none
	failedKeys map[string]bool // failedKeys are the keys of the failed read
}

// observeRead counts one read of the keys and fails it when chosen.
func (counting *cycleReadStore) observeRead(keys []string) error {
	if !strings.HasPrefix(keys[0], types.ScanObservedInstances) || !strings.HasSuffix(keys[0], "/node") {
		return nil
	}
	counting.reads++
	if counting.reads != counting.failRead {
		return nil
	}
	for _, key := range keys {
		counting.failedKeys[key] = true
	}
	return errors.New("store unavailable")
}

// Get reads through observeRead.
func (counting *cycleReadStore) Get(ctx context.Context, key string) (*store.Fact, error) {
	if readError := counting.observeRead([]string{key}); readError != nil {
		return nil, readError
	}
	return counting.StateStore.Get(ctx, key)
}

// ScanPrefixesAtOneRevision reads through observeRead.
func (counting *cycleReadStore) ScanPrefixesAtOneRevision(ctx context.Context, prefixes []string) (*store.ScanResult, error) {
	if readError := counting.observeRead(prefixes); readError != nil {
		return nil, readError
	}
	return counting.StateStore.ScanPrefixesAtOneRevision(ctx, prefixes)
}

// largeDataPlane is node-1's data plane over one large service on four nodes.
type largeDataPlane struct {
	t         *testing.T
	facts     *store.MemoryStore          // facts holds the facts
	counting  *cycleReadStore             // counting is what the agent reads through
	dataPlane *network.SimulatorDataPlane // dataPlane records the result
	nodeAgent *Agent                      // nodeAgent runs the cycle
	addresses []string                    // addresses are the endpoint addresses by instance number
}

// newLargeDataPlane seeds the service and the routes.
func newLargeDataPlane(t *testing.T, routeCount int) *largeDataPlane {
	t.Helper()
	large := &largeDataPlane{t: t, facts: store.NewMemoryStore(), dataPlane: network.NewSimulatorDataPlane()}
	t.Cleanup(func() { _ = large.facts.Close() })
	large.counting = &cycleReadStore{StateStore: large.facts, failedKeys: map[string]bool{}}
	large.nodeAgent = New("node-1", large.counting, runtime.NewSimulatorRuntime())
	large.nodeAgent.SetDataPlaneProvider(large.dataPlane)
	if _, writeError := types.WriteServiceVIP(context.Background(), large.facts,
		types.ServiceVIP{Service: "db", VIP: "10.200.0.1", Port: 80}); writeError != nil {
		t.Fatal(writeError)
	}
	for number := range largeServiceSize {
		large.instance(number)
	}
	for route := range routeCount {
		routeName := "gate-" + strconv.Itoa(route)
		large.put("desired/route/"+routeName+"/service", "db")
		large.put("desired/route/"+routeName+"/sticky", "cookie")
		large.put(types.KeyDerivedRouteBackends(routeName), strings.Join(large.addresses, ",")+",10.9.9.9:80")
	}
	for nodeNumber := 1; nodeNumber <= 4; nodeNumber++ {
		nodeID := "node-" + strconv.Itoa(nodeNumber)
		large.put(types.KeyObservedNodeAddress(nodeID), "192.168.0."+strconv.Itoa(nodeNumber))
		large.heartbeat(nodeID, 0)
	}
	return large
}

// instance seeds one instance. Every 17th has no node fact, every 11th is placed elsewhere than it is
// observed, every 13th shares its neighbour's address, and each has a key that begins with its node key.
func (large *largeDataPlane) instance(number int) {
	instanceID := "db-" + strconv.Itoa(number)
	address := fmt.Sprintf("10.0.%d.%d:80", number/200, number%200)
	if number%13 == 0 && number > 0 {
		address = large.addresses[number-1]
	}
	large.addresses = append(large.addresses, address)
	large.put(types.KeyEndpoint("db", instanceID, 80), address)
	large.put(types.KeyObservedInstanceNode(instanceID)+"-previous", "node-2")
	if number%11 == 0 {
		large.put(types.KeyPlacementInstance(instanceID), "node-2")
	}
	if number%17 != 0 {
		large.put(types.KeyObservedInstanceNode(instanceID), "node-"+strconv.Itoa(1+number%4))
	}
	if number%2 == 0 {
		large.put(types.KeyObservedInstanceIP(instanceID), fmt.Sprintf("10.100.%d.%d", number/200, number%200))
	} else {
		large.put(types.KeyObservedInstanceHostPortForPort(instanceID, 80), strconv.Itoa(20000+number))
	}
}

// put writes one fact.
func (large *largeDataPlane) put(key string, value string) {
	large.t.Helper()
	if _, putError := large.facts.Put(context.Background(), key, []byte(value)); putError != nil {
		large.t.Fatal(putError)
	}
}

// heartbeat records that the node's last heartbeat is age old.
func (large *largeDataPlane) heartbeat(nodeID string, age time.Duration) {
	large.put(types.KeyLeaseNode(nodeID), strconv.FormatInt(time.Now().Add(-age).UnixMilli(), 10))
}

// nodeOneByOne is the oracle's single read of an instance's node, failing as the cycle's read failed.
func (large *largeDataPlane) nodeOneByOne(instanceID string) (string, bool) {
	key := types.KeyObservedInstanceNode(instanceID)
	nodeFact, getError := large.facts.Get(context.Background(), key)
	if getError != nil || large.counting.failedKeys[key] {
		return "", false
	}
	return string(nodeFact.Value), true
}

// oneByOne is the oracle: the service address's and a route's backends with each node read on its own.
func (large *largeDataPlane) oneByOne(staleNodes map[string]bool) (serviceBackends []string, routeBackends []string) {
	ctx := context.Background()
	reconciler := NewDataPlaneReconciler("node-1", large.facts, large.dataPlane, "")
	endpointFacts, scanError := large.facts.Scan(ctx, types.ScanEndpoints+"db/")
	if scanError != nil {
		large.t.Fatal(scanError)
	}
	staleAddresses, liveAddresses := map[string]bool{}, map[string]bool{}
	for _, endpointFact := range endpointFacts {
		_, instanceID, _, _ := types.SplitServiceEndpointKey(endpointFact.Key)
		address := string(endpointFact.Value)
		nodeID, known := large.nodeOneByOne(instanceID)
		if known && staleNodes[nodeID] {
			staleAddresses[address] = true
			continue
		}
		liveAddresses[address] = true
		backend := parseBackendAddressList([]string{address})[0]
		if known && nodeID == "node-1" {
			backend = reconciler.resolveLocalBackend(ctx, instanceID, 80, backend.Address, backend.Port)
		} else if known {
			backend = reconciler.resolveRemoteBackend(ctx, instanceID, nodeID, 80)
		}
		if backend.Port > 0 {
			serviceBackends = append(serviceBackends, backend.Address+":"+strconv.Itoa(backend.Port))
		}
	}
	for _, address := range append(slices.Clone(large.addresses), "10.9.9.9:80") {
		if !staleAddresses[address] || liveAddresses[address] {
			routeBackends = append(routeBackends, address)
		}
	}
	return serviceBackends, routeBackends
}

// TestDataPlaneNodeReadsGrowByBatchOnly: a cycle reads the nodes of a large service in batches, however
// many routes it has (M356, P3).
func TestDataPlaneNodeReadsGrowByBatchOnly(t *testing.T) {
	want := (largeServiceSize + store.MaxPrefixesPerSnapshotRead - 1) / store.MaxPrefixesPerSnapshotRead
	for _, routeCount := range []int{0, 5} {
		t.Run(strconv.Itoa(routeCount)+" routes", func(t *testing.T) {
			large := newLargeDataPlane(t, routeCount)
			large.heartbeat("node-2", time.Hour)
			for range 2 {
				large.counting.reads = 0
				large.nodeAgent.dataPlaneReconciler.Reconcile(context.Background())
				if large.counting.reads != want {
					t.Errorf("%d node reads for %d instances, want %d", large.counting.reads, largeServiceSize, want)
				}
			}
		})
	}
}

// TestDataPlaneLargeServiceMatchesOneByOne: batched reads give exactly the backends single reads did, for
// the service address and the routes, as nodes fall silent and return, also with a failed read (M356, P3).
func TestDataPlaneLargeServiceMatchesOneByOne(t *testing.T) {
	for _, failRead := range []int{0, 1, 2} {
		t.Run("failed read "+strconv.Itoa(failRead), func(t *testing.T) {
			large := newLargeDataPlane(t, 2)
			for _, silent := range [][]string{{"node-2"}, {"node-2", "node-3"}, {}, {"node-1", "node-4"}, {"node-2", "node-3", "node-4"}} {
				staleNodes := map[string]bool{}
				for _, nodeID := range []string{"node-1", "node-2", "node-3", "node-4"} {
					age := time.Duration(0)
					if slices.Contains(silent, nodeID) {
						age = time.Hour
						staleNodes[nodeID] = nodeID != "node-1"
					}
					large.heartbeat(nodeID, age)
				}
				large.counting.reads, large.counting.failRead = 0, failRead
				clear(large.counting.failedKeys)
				routes := routeBackendsSeenBy(large.nodeAgent.dataPlaneReconciler, large.dataPlane)
				var got []string
				for _, backend := range large.dataPlane.LastReconciled()[0].Backends {
					got = append(got, backend.Address+":"+strconv.Itoa(backend.Port))
				}
				wantService, wantRoute := large.oneByOne(staleNodes)
				if !slices.Equal(got, wantService) {
					t.Errorf("silent %v: service address has %d backends, want %d", silent, len(got), len(wantService))
				}
				for _, routeName := range []string{"gate-0", "gate-1"} {
					if !slices.Equal(routes[routeName], wantRoute) {
						t.Errorf("silent %v: %s has %d backends, want %d", silent, routeName, len(routes[routeName]), len(wantRoute))
					}
				}
			}
		})
	}
}
