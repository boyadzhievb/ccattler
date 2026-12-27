// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// unassignedServiceKeyPrefix is the stored form of the reason facts (design D4).
const unassignedServiceKeyPrefix = "network/vip/unassigned/service/"

// addressConvergenceLimit bounds the reconcile cycles a test waits for.
const addressConvergenceLimit = 10

// newNetworkControllerForPool builds the controller for a --vip-cidr value.
func newNetworkControllerForPool(t *testing.T, cidr string) *NetworkController {
	t.Helper()
	addressPool, err := ParseServiceAddressPool(cidr)
	if err != nil {
		t.Fatal(err)
	}
	return NewNetworkControllerWithPool(addressPool)
}

// declareExposedService declares a service that exposes one port.
func declareExposedService(t *testing.T, factStore store.StateStore, serviceName string) {
	t.Helper()
	putTestFact(t, factStore, types.KeyDesiredServiceExpose(serviceName, 80), "")
}

// deleteExposedService removes the service's declaration.
func deleteExposedService(t *testing.T, factStore store.StateStore, serviceName string) {
	t.Helper()
	if err := factStore.Delete(context.Background(), types.KeyDesiredServiceExpose(serviceName, 80)); err != nil {
		t.Fatal(err)
	}
}

// putTestFact stores one fact and fails the test on error.
func putTestFact(t *testing.T, factStore store.StateStore, key string, value string) {
	t.Helper()
	if _, err := factStore.Put(context.Background(), key, []byte(value)); err != nil {
		t.Fatal(err)
	}
}

// lookupStoredFact returns the value at key, and false when the fact does not exist.
func lookupStoredFact(factStore store.StateStore, key string) (string, bool) {
	fact, err := factStore.Get(context.Background(), key)
	if err != nil || fact == nil {
		return "", false
	}
	return string(fact.Value), true
}

// reconcileNetworkOnce runs one cycle, applies its changes and returns them.
func reconcileNetworkOnce(t *testing.T, factStore store.StateStore, networkController *NetworkController) []Change {
	t.Helper()
	changes, err := helperReconcileNetworkController(context.Background(), factStore, networkController)
	if err != nil {
		t.Fatal(err)
	}
	helperApplyChangesToStore(context.Background(), factStore, changes)
	return changes
}

// reconcileNetworkUntilQuiet runs cycles until the controller proposes nothing,
// calling afterCycle after each one.
func reconcileNetworkUntilQuiet(t *testing.T, factStore store.StateStore, networkController *NetworkController, afterCycle func()) {
	t.Helper()
	for range addressConvergenceLimit {
		if len(reconcileNetworkOnce(t, factStore, networkController)) == 0 {
			return
		}
		if afterCycle != nil {
			afterCycle()
		}
	}
	t.Fatal("the network controller never stopped proposing changes")
}

// storedServiceAddresses returns service name to address for every stored address.
func storedServiceAddresses(t *testing.T, factStore store.StateStore) map[string]string {
	t.Helper()
	facts, err := factStore.Scan(context.Background(), types.ScanNetworkVIPs)
	if err != nil {
		t.Fatal(err)
	}
	addresses := make(map[string]string)
	for _, fact := range facts {
		if serviceName, isPortKey, isVIPKey := types.SplitServiceVIPKey(fact.Key); isVIPKey && !isPortKey {
			addresses[serviceName] = string(fact.Value)
		}
	}
	return addresses
}

// usableAddresses lists the pool's addresses without network and broadcast.
func usableAddresses(cidr string) []string {
	prefix := netip.MustParsePrefix(cidr).Masked()
	var addresses []string
	for address := prefix.Addr().Next(); prefix.Contains(address.Next()); address = address.Next() {
		addresses = append(addresses, address.String())
	}
	return addresses
}

// TestServiceAddressReuseAfterManyCycles: create and delete two services in turn
// 600 times in a /24; every address stored is usable and every service got one.
func TestServiceAddressReuseAfterManyCycles(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	networkController := newNetworkControllerForPool(t, "10.200.0.0/24")
	usable := usableAddresses("10.200.0.0/24")
	serviceNames := []string{"first", "second"}
	for cycle := range 600 {
		created := serviceNames[cycle%2]
		declareExposedService(t, factStore, created)
		reconcileNetworkUntilQuiet(t, factStore, networkController, nil)
		address := storedServiceAddresses(t, factStore)[created]
		if !slices.Contains(usable, address) {
			t.Fatalf("cycle %d: service %s got %q, not a usable address of the pool", cycle, created, address)
		}
		if cycle > 0 {
			deleteExposedService(t, factStore, serviceNames[(cycle+1)%2])
			reconcileNetworkUntilQuiet(t, factStore, networkController, nil)
		}
	}
}

// TestServiceAddressPoolBounds: services fill each pool; exactly the usable
// addresses are assigned, each once.
func TestServiceAddressPoolBounds(t *testing.T) {
	for _, cidr := range []string{"10.0.0.32/28", "10.0.0.0/30", "10.0.0.5/24", "10.0.0.0/22"} {
		t.Run(strings.ReplaceAll(cidr, "/", "_"), func(t *testing.T) {
			factStore := store.NewMemoryStore()
			defer factStore.Close()
			usable := usableAddresses(cidr)
			for serviceIndex := range len(usable) + 2 {
				declareExposedService(t, factStore, fmt.Sprintf("svc%05d", serviceIndex))
			}
			reconcileNetworkUntilQuiet(t, factStore, newNetworkControllerForPool(t, cidr), nil)
			var assigned []string
			for _, address := range storedServiceAddresses(t, factStore) {
				assigned = append(assigned, address)
			}
			slices.Sort(assigned)
			slices.Sort(usable)
			if !slices.Equal(assigned, usable) {
				t.Fatalf("assigned %d addresses %v, want exactly the %d usable ones", len(assigned), assigned, len(usable))
			}
		})
	}
}

// TestFullServiceAddressPoolKeepsExistingAddresses: a newcomer to a full pool
// changes no existing address fact over repeated cycles.
func TestFullServiceAddressPoolKeepsExistingAddresses(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	networkController := newNetworkControllerForPool(t, "10.0.0.0/30")
	declareExposedService(t, factStore, "a")
	declareExposedService(t, factStore, "b")
	reconcileNetworkUntilQuiet(t, factStore, networkController, nil)
	before := storedServiceAddresses(t, factStore)
	declareExposedService(t, factStore, "0-newcomer") // sorts before the holders
	for range 3 {
		for _, change := range reconcileNetworkOnce(t, factStore, networkController) {
			if strings.HasPrefix(change.Key, types.KeyNetworkVIPService("a")) || strings.HasPrefix(change.Key, types.KeyNetworkVIPService("b")) {
				t.Fatalf("a full pool changed an existing address fact: %s", change.Key)
			}
		}
	}
	after := storedServiceAddresses(t, factStore)
	if after["a"] != before["a"] || after["b"] != before["b"] {
		t.Fatalf("addresses changed: %v -> %v", before, after)
	}
}

// TestServiceAddressKeptWhenPoolChanges: services keep the former pool's
// addresses; a new service gets the first address of the new pool.
func TestServiceAddressKeptWhenPoolChanges(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	declareExposedService(t, factStore, "a")
	declareExposedService(t, factStore, "b")
	reconcileNetworkUntilQuiet(t, factStore, newNetworkControllerForPool(t, "10.200.0.0/24"), nil)
	before := storedServiceAddresses(t, factStore)
	declareExposedService(t, factStore, "c")
	reconcileNetworkUntilQuiet(t, factStore, newNetworkControllerForPool(t, "10.50.0.0/24"), nil)
	after := storedServiceAddresses(t, factStore)
	if after["a"] != before["a"] || after["b"] != before["b"] {
		t.Fatalf("addresses changed: %v -> %v", before, after)
	}
	if after["c"] != "10.50.0.1" {
		t.Fatalf("new service got %q, want 10.50.0.1 from the new pool", after["c"])
	}
}

// TestImpossibleStoredServiceAddressIsReplaced: a stored 10.200.0.256 is replaced
// by a usable address, or removed with the reason when the pool is full.
func TestImpossibleStoredServiceAddressIsReplaced(t *testing.T) {
	for _, testCase := range []struct {
		name    string // name of the subtest
		holders int    // holders is the number of services that already hold an address
	}{{name: "free address", holders: 1}, {name: "full pool", holders: 2}} {
		t.Run(testCase.name, func(t *testing.T) {
			factStore := store.NewMemoryStore()
			defer factStore.Close()
			networkController := newNetworkControllerForPool(t, "10.0.0.0/30")
			for holder := range testCase.holders {
				name := "holder" + strconv.Itoa(holder)
				declareExposedService(t, factStore, name)
				putTestFact(t, factStore, types.KeyNetworkVIPService(name), "10.0.0."+strconv.Itoa(holder+1))
			}
			declareExposedService(t, factStore, "web")
			putTestFact(t, factStore, types.KeyNetworkVIPService("web"), "10.200.0.256")
			putTestFact(t, factStore, types.KeyNetworkVIPServicePort("web"), "80")
			reconcileNetworkUntilQuiet(t, factStore, networkController, nil)
			address, hasAddress := lookupStoredFact(factStore, types.KeyNetworkVIPService("web"))
			reason, hasReason := lookupStoredFact(factStore, unassignedServiceKeyPrefix+"web")
			if testCase.holders == 1 {
				if address != "10.0.0.2" || hasReason {
					t.Fatalf("address %q reason %q, want 10.0.0.2 and no reason", address, reason)
				}
				return
			}
			_, hasPort := lookupStoredFact(factStore, types.KeyNetworkVIPServicePort("web"))
			if hasAddress || hasPort || !strings.Contains(reason, "10.0.0.0/30") {
				t.Fatalf("address %q port %v reason %q, want no address and the reason with the pool", address, hasPort, reason)
			}
		})
	}
}

// TestServiceAddressAllocationWritesOnlyItsOwnFacts: with instances, their
// reservations and a full pool, every proposed change is under the controller's keys.
func TestServiceAddressAllocationWritesOnlyItsOwnFacts(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	networkController := newNetworkControllerForPool(t, "10.0.0.0/30")
	for _, serviceName := range []string{"a", "b", "c"} {
		declareExposedService(t, factStore, serviceName)
	}
	putTestFact(t, factStore, types.KeyObservedInstance("i1")+"/ip", "10.100.1.2")
	putTestFact(t, factStore, types.KeyNetworkAllocation("i1"), "10.100.1.2")
	putTestFact(t, factStore, types.KeyNetworkVIPService("a"), "not an address")
	for range 3 {
		allFacts, err := factStore.Scan(context.Background(), "")
		if err != nil {
			t.Fatal(err)
		}
		changes, err := networkController.Reconcile(context.Background(), allFacts)
		if err != nil {
			t.Fatal(err)
		}
		for _, change := range changes {
			if !strings.HasPrefix(change.Key, types.ScanNetworkVIPs) && !strings.HasPrefix(change.Key, unassignedServiceKeyPrefix) {
				t.Fatalf("change outside the controller's keys: %s", change.Key)
			}
		}
		helperApplyChangesToStore(context.Background(), factStore, changes)
	}
}

// TestReleasedServiceAddressIsReusedAfterItsRemoval: delete and create at once
// in a full pool; no state has two holders of one address.
func TestReleasedServiceAddressIsReusedAfterItsRemoval(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	networkController := newNetworkControllerForPool(t, "10.0.0.0/30")
	declareExposedService(t, factStore, "a")
	declareExposedService(t, factStore, "b")
	reconcileNetworkUntilQuiet(t, factStore, networkController, nil)
	released := storedServiceAddresses(t, factStore)["a"]
	deleteExposedService(t, factStore, "a")
	declareExposedService(t, factStore, "c")
	reconcileNetworkUntilQuiet(t, factStore, networkController, func() {
		holders := make(map[string]string)
		for serviceName, address := range storedServiceAddresses(t, factStore) {
			if other, taken := holders[address]; taken {
				t.Fatalf("%s and %s both hold %s", other, serviceName, address)
			}
			holders[address] = serviceName
		}
	})
	if address := storedServiceAddresses(t, factStore)["c"]; address != released {
		t.Fatalf("c got %q, want the released %s", address, released)
	}
}

// TestFullServiceAddressPoolIsReported: the reason is stored once, goes when the
// service gets an address, is deleted or exposes no port.
func TestFullServiceAddressPoolIsReported(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	networkController := newNetworkControllerForPool(t, "10.0.0.0/30")
	for _, serviceName := range []string{"a", "b", "c"} {
		declareExposedService(t, factStore, serviceName)
	}
	reconcileNetworkOnce(t, factStore, networkController)
	reason, _ := lookupStoredFact(factStore, unassignedServiceKeyPrefix+"c")
	if _, has := storedServiceAddresses(t, factStore)["c"]; has || !strings.Contains(reason, "10.0.0.0/30") {
		t.Fatalf("c: stored addresses %v, reason %q; want no address and the reason with the pool", storedServiceAddresses(t, factStore), reason)
	}
	if again := reconcileNetworkOnce(t, factStore, networkController); len(again) != 0 {
		t.Fatalf("an unchanged full pool proposed %d changes", len(again))
	}
	deleteExposedService(t, factStore, "b")
	reconcileNetworkUntilQuiet(t, factStore, networkController, nil)
	if _, has := storedServiceAddresses(t, factStore)["c"]; !has {
		t.Fatal("c got no address after one became free")
	}
	if _, has := lookupStoredFact(factStore, unassignedServiceKeyPrefix+"c"); has {
		t.Fatal("the reason stayed after c got an address")
	}
	// Deleted while waiting, and no longer exposing a port while waiting.
	declareExposedService(t, factStore, "d")
	declareExposedService(t, factStore, "e")
	reconcileNetworkUntilQuiet(t, factStore, networkController, nil)
	deleteExposedService(t, factStore, "d")
	deleteExposedService(t, factStore, "e")
	putTestFact(t, factStore, types.KeyDesiredService("e"), "")
	reconcileNetworkUntilQuiet(t, factStore, networkController, nil)
	for _, serviceName := range []string{"d", "e"} {
		if _, has := lookupStoredFact(factStore, unassignedServiceKeyPrefix+serviceName); has {
			t.Errorf("the reason of %s stayed", serviceName)
		}
	}
}
