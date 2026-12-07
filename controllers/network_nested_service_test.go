// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// legacyServiceDNSKey is the network/dns/{service} key written by releases
// before M230; built by hand so the test outlives the removed constructor.
func legacyServiceDNSKey(serviceName string) string {
	return types.ScanNetworkDNS + serviceName
}

// seedNetworkFacts writes the given facts to the store or fails the test.
func seedNetworkFacts(t *testing.T, factStore store.StateStore, seedFacts map[string]string) {
	t.Helper()
	for factKey, factValue := range seedFacts {
		if _, putError := factStore.Put(context.Background(), factKey, []byte(factValue)); putError != nil {
			t.Fatalf("seed %s: %v", factKey, putError)
		}
	}
}

// isOtherControllersDNSKey reports whether factKey is in the hostname-dns or
// stateful-dns sub-namespaces of network/dns/. Their roots without the slash
// (network/dns/hostname) are old service DNS facts of services so named.
func isOtherControllersDNSKey(factKey string) bool {
	for _, subNamespace := range []string{types.ScanNetworkDNSHostnames, types.ScanNetworkDNSInstances} {
		if strings.HasPrefix(factKey, subNamespace) {
			return true
		}
	}
	return false
}

// TestNetworkControllerAssignsVIPToNestedService: spec service-discovery, "A
// nested service gets a VIP" (M230 D9). payments/checkout gets its own VIP
// next to a flat payments whose VIP keys stay as they were.
func TestNetworkControllerAssignsVIPToNestedService(t *testing.T) {
	ctx := context.Background()
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	seedNetworkFacts(t, factStore, map[string]string{
		types.KeyDesiredService("payments"):                      "",
		types.KeyDesiredServiceExpose("payments", 8080):          "",
		types.KeyNetworkVIPService("payments"):                   "10.200.0.1",
		types.KeyNetworkVIPServicePort("payments"):               "8080",
		types.KeyDesiredService("payments/checkout"):             "",
		types.KeyDesiredServiceExpose("payments/checkout", 8080): "",
	})

	changes, reconcileError := helperReconcileNetworkController(ctx, factStore, NewNetworkController())
	if reconcileError != nil {
		t.Fatal(reconcileError)
	}
	helperApplyChangesToStore(ctx, factStore, changes)

	checkoutVIP, getError := factStore.Get(ctx, types.KeyNetworkVIPService("payments/checkout"))
	if getError != nil {
		t.Fatalf("payments/checkout has no VIP (changes %v): %v", changes, getError)
	}
	if !strings.HasPrefix(string(checkoutVIP.Value), "10.200.0.") || string(checkoutVIP.Value) == "10.200.0.1" {
		t.Errorf("payments/checkout VIP %q, want one from 10.200.0.0/24 other than payments' 10.200.0.1", checkoutVIP.Value)
	}
	for paymentsKey, expectedValue := range map[string]string{
		types.KeyNetworkVIPService("payments"):     "10.200.0.1",
		types.KeyNetworkVIPServicePort("payments"): "8080",
	} {
		if paymentsFact, _ := factStore.Get(ctx, paymentsKey); paymentsFact == nil || string(paymentsFact.Value) != expectedValue {
			t.Errorf("%s changed: got %v, want %q", paymentsKey, paymentsFact, expectedValue)
		}
	}
}

// TestNetworkControllerRemovesServiceDNSFacts: spec service-discovery, "Old
// service DNS facts are removed" and "A service named like a DNS
// sub-namespace" (M230 D10). Service DNS facts are deleted and never written;
// the hostname-dns and stateful-dns records are never touched.
func TestNetworkControllerRemovesServiceDNSFacts(t *testing.T) {
	ctx := context.Background()
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	otherControllersRecords := map[string]string{
		types.KeyNetworkDNSHostname("web-1"): "10.100.1.5",
		types.KeyNetworkDNSInstance("db-0"):  "10.100.1.6",
		types.KeyNetworkDNSHostname("x"):     "10.100.1.7",
		types.KeyNetworkDNSInstance("x"):     "10.100.1.8",
	}
	seedNetworkFacts(t, factStore, otherControllersRecords)
	seedNetworkFacts(t, factStore, map[string]string{
		types.KeyDesiredService("web"):                    "",
		types.KeyDesiredServiceExpose("web", 8080):        "",
		types.KeyNetworkVIPService("web"):                 "10.200.0.1",
		types.KeyNetworkVIPServicePort("web"):             "8080",
		legacyServiceDNSKey("web"):                        "10.200.0.1",
		types.KeyDesiredService("hostname/x"):             "",
		types.KeyDesiredServiceExpose("hostname/x", 8080): "",
		types.KeyDesiredService("instance/x"):             "",
		types.KeyDesiredServiceExpose("instance/x", 8080): "",
	})
	// Flat services named like the sub-namespaces, with their old DNS facts
	// at the sub-namespace roots (spec "A service named like a DNS sub-namespace").
	flatSubNamespaceServices := []string{"hostname", "instance"}
	for serviceIndex, serviceName := range flatSubNamespaceServices {
		serviceVIP := fmt.Sprintf("10.200.0.%d", serviceIndex+2)
		seedNetworkFacts(t, factStore, map[string]string{
			types.KeyDesiredService(serviceName):             "",
			types.KeyDesiredServiceExpose(serviceName, 8080): "",
			types.KeyNetworkVIPService(serviceName):          serviceVIP,
			types.KeyNetworkVIPServicePort(serviceName):      "8080",
			legacyServiceDNSKey(serviceName):                 serviceVIP,
		})
	}

	changes, reconcileError := helperReconcileNetworkController(ctx, factStore, NewNetworkController())
	if reconcileError != nil {
		t.Fatal(reconcileError)
	}
	for _, serviceName := range flatSubNamespaceServices {
		if !slices.ContainsFunc(changes, func(change Change) bool {
			return change.Type == store.OpDelete && change.Key == legacyServiceDNSKey(serviceName)
		}) {
			t.Errorf("old service DNS fact %s of flat service %s not deleted (changes %v)", legacyServiceDNSKey(serviceName), serviceName, changes)
		}
	}
	for _, change := range changes {
		if isOtherControllersDNSKey(change.Key) {
			t.Errorf("change %v %s touches another controller's DNS record", change.Type, change.Key)
		} else if change.Type == store.OpPut && strings.HasPrefix(change.Key, types.ScanNetworkDNS) {
			t.Errorf("change writes service DNS fact %s = %q; service DNS has no separate fact", change.Key, change.Value)
		}
	}
	helperApplyChangesToStore(ctx, factStore, changes)

	if legacyFact, _ := factStore.Get(ctx, legacyServiceDNSKey("web")); legacyFact != nil {
		t.Errorf("legacy service DNS fact %s = %q not deleted", legacyServiceDNSKey("web"), legacyFact.Value)
	}
	if webVIP, _ := factStore.Get(ctx, types.KeyNetworkVIPService("web")); webVIP == nil || string(webVIP.Value) != "10.200.0.1" {
		t.Errorf("web VIP changed or removed (%v); web.cca.local must still resolve", webVIP)
	}
	for recordKey, expectedValue := range otherControllersRecords {
		if recordFact, _ := factStore.Get(ctx, recordKey); recordFact == nil || string(recordFact.Value) != expectedValue {
			t.Errorf("%s changed: got %v, want %q", recordKey, recordFact, expectedValue)
		}
	}
}

// changeBudgetServiceCount is the store size the D10 cleanup is checked on.
const changeBudgetServiceCount = 500

// TestNetworkControllerLegacyDNSCleanupKeepsChangeBudget: an upgraded store
// with 500 services, each with a VIP and a pre-M230 service DNS fact. Every
// cycle stays within MaxTransactionChanges, the VIPs are untouched, and all
// service DNS facts are gone after ceil(500 / per-cycle cap) cycles (task 4b.3).
func TestNetworkControllerLegacyDNSCleanupKeepsChangeBudget(t *testing.T) {
	ctx := context.Background()
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	seedFacts := make(map[string]string, changeBudgetServiceCount*5)
	for serviceIndex := 0; serviceIndex < changeBudgetServiceCount; serviceIndex++ {
		serviceName := fmt.Sprintf("team%d/svc%d", serviceIndex%10, serviceIndex)
		vipAddress := fmt.Sprintf("10.200.%d.%d", serviceIndex/250, serviceIndex%250+1)
		seedFacts[types.KeyDesiredService(serviceName)] = ""
		seedFacts[types.KeyDesiredServiceExpose(serviceName, 8080)] = ""
		seedFacts[types.KeyNetworkVIPService(serviceName)] = vipAddress
		seedFacts[types.KeyNetworkVIPServicePort(serviceName)] = "8080"
		seedFacts[legacyServiceDNSKey(serviceName)] = vipAddress
	}
	seedNetworkFacts(t, factStore, seedFacts)

	maximumCycles := (changeBudgetServiceCount+legacyServiceDNSDeletesPerCycle-1)/legacyServiceDNSDeletesPerCycle + 1
	networkController := NewNetworkController()
	cycleCount := 0
	for ; cycleCount < maximumCycles; cycleCount++ {
		changes, reconcileError := helperReconcileNetworkController(ctx, factStore, networkController)
		if reconcileError != nil {
			t.Fatal(reconcileError)
		}
		if len(changes) > MaxTransactionChanges {
			t.Fatalf("cycle %d proposes %d changes, over MaxTransactionChanges %d", cycleCount, len(changes), MaxTransactionChanges)
		}
		for _, change := range changes {
			if change.Type != store.OpDelete || !strings.HasPrefix(change.Key, types.ScanNetworkDNS) {
				t.Fatalf("cycle %d proposes %v %s; only service DNS deletions expected", cycleCount, change.Type, change.Key)
			}
		}
		if len(changes) == 0 {
			break
		}
		helperApplyChangesToStore(ctx, factStore, changes)
	}
	if remainingDNSFacts, _ := factStore.Scan(ctx, types.ScanNetworkDNS); len(remainingDNSFacts) != 0 || cycleCount == maximumCycles {
		t.Errorf("after %d cycles %d service DNS facts remain (limit %d cycles)", cycleCount, len(remainingDNSFacts), maximumCycles)
	}
	if vipFacts, _ := factStore.Scan(ctx, types.ScanNetworkVIPs); len(vipFacts) != 2*changeBudgetServiceCount {
		t.Errorf("%d VIP facts after cleanup, want %d", len(vipFacts), 2*changeBudgetServiceCount)
	}
}
