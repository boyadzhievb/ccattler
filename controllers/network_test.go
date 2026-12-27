// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// helperApplyChangesToStore applies a list of controller changes to the store,
// simulating what the runner does. Used by network controller tests to verify
// the reconciliation output.
func helperApplyChangesToStore(ctx context.Context, factStore store.StateStore, changes []Change) {
	for _, change := range changes {
		switch change.Type {
		case store.OpPut:
			factStore.Put(ctx, change.Key, change.Value)
		case store.OpDelete:
			factStore.Delete(ctx, change.Key)
		}
	}
}

// helperSetupServiceWithEndpoints writes the desired service config and a set
// of endpoint facts to the store, simulating a service with running instances.
func helperSetupServiceWithEndpoints(ctx context.Context, factStore store.StateStore, serviceName string, port int, endpointCount int) {
	factStore.Put(ctx, types.KeyDesiredServiceExpose(serviceName, port), []byte(""))
	for endpointIndex := 0; endpointIndex < endpointCount; endpointIndex++ {
		instanceID := serviceName + "-" + strconv.Itoa(endpointIndex)
		ipAddress := "10.100.1." + strconv.Itoa(endpointIndex+2)
		factStore.Put(ctx, types.KeyEndpoint(serviceName, instanceID, port),
			[]byte(ipAddress+":"+strconv.Itoa(port)))
	}
}

// helperReconcileNetworkController runs a single reconciliation cycle of the
// network controller against the current store state and returns the changes.
func helperReconcileNetworkController(ctx context.Context, factStore store.StateStore, networkController *NetworkController) ([]Change, error) {
	var allFacts []store.Fact
	for _, prefix := range networkController.Watch() {
		scannedFacts, _ := factStore.Scan(ctx, prefix)
		allFacts = append(allFacts, scannedFacts...)
	}
	store.SortFacts(allFacts)
	return networkController.Reconcile(ctx, allFacts)
}

// TestNetworkControllerName verifies the controller identifies itself as "network".
func TestNetworkControllerName(t *testing.T) {
	networkController := NewNetworkController()
	if networkController.Name() != "network" {
		t.Errorf("Name() = %s, want network", networkController.Name())
	}
}

// TestNetworkControllerAllocatesVIPForServiceWithEndpoints verifies that a
// service with running endpoints and an exposed port gets a VIP allocated.
func TestNetworkControllerAllocatesVIPForServiceWithEndpoints(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	ctx := context.Background()

	helperSetupServiceWithEndpoints(ctx, factStore, "web", 8080, 3)

	networkController := NewNetworkController()
	changes, err := helperReconcileNetworkController(ctx, factStore, networkController)
	if err != nil {
		t.Fatal(err)
	}

	// Expect 2 changes: VIP address and VIP port (no service DNS fact, M230 D10).
	if len(changes) != 2 {
		t.Fatalf("expected 2 changes, got %d", len(changes))
	}

	helperApplyChangesToStore(ctx, factStore, changes)

	vipFact, err := factStore.Get(ctx, types.KeyNetworkVIPService("web"))
	if err != nil {
		t.Fatal("VIP should exist")
	}
	if !strings.HasPrefix(string(vipFact.Value), "10.200.0.") {
		t.Errorf("VIP = %s, want prefix 10.200.0.", vipFact.Value)
	}
}

// assertNoServiceDNSFact fails the test when network/dns/{service} exists:
// since M230 (D10) DNS resolves the VIP key and no service DNS fact is kept.
func assertNoServiceDNSFact(t *testing.T, factStore store.StateStore, serviceName string) {
	t.Helper()
	if dnsFact, _ := factStore.Get(context.Background(), legacyServiceDNSKey(serviceName)); dnsFact != nil {
		t.Errorf("service DNS fact %s = %q exists; DNS resolves the VIP key", legacyServiceDNSKey(serviceName), dnsFact.Value)
	}
}

// TestNetworkControllerServiceResolvesThroughVIPOnly verifies that a service
// gets the VIP its DNS name resolves to, and no separate DNS fact (D10).
func TestNetworkControllerServiceResolvesThroughVIPOnly(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	ctx := context.Background()

	helperSetupServiceWithEndpoints(ctx, factStore, "web", 8080, 2)

	networkController := NewNetworkController()
	changes, _ := helperReconcileNetworkController(ctx, factStore, networkController)
	helperApplyChangesToStore(ctx, factStore, changes)

	if _, err := factStore.Get(ctx, types.KeyNetworkVIPService("web")); err != nil {
		t.Fatal("VIP should exist")
	}
	assertNoServiceDNSFact(t, factStore, "web")
}

// TestNetworkControllerMultipleServicesGetDifferentVIPs verifies that each
// service gets its own unique VIP address.
func TestNetworkControllerMultipleServicesGetDifferentVIPs(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	ctx := context.Background()

	helperSetupServiceWithEndpoints(ctx, factStore, "web", 8080, 2)
	helperSetupServiceWithEndpoints(ctx, factStore, "api", 3000, 1)

	networkController := NewNetworkController()
	changes, _ := helperReconcileNetworkController(ctx, factStore, networkController)
	helperApplyChangesToStore(ctx, factStore, changes)

	webVIP, _ := factStore.Get(ctx, types.KeyNetworkVIPService("web"))
	apiVIP, _ := factStore.Get(ctx, types.KeyNetworkVIPService("api"))

	if string(webVIP.Value) == string(apiVIP.Value) {
		t.Errorf("services should have different VIPs, both got %s", webVIP.Value)
	}
}

// TestNetworkControllerAllocatesVIPFromDesiredState verifies that a service
// with an exposed port gets a VIP allocated from desired state alone, even
// before any containers are running. This ensures DNS resolves immediately
// so init containers can discover dependencies.
func TestNetworkControllerAllocatesVIPFromDesiredState(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	ctx := context.Background()

	factStore.Put(ctx, types.KeyDesiredServiceExpose("web", 8080), []byte(""))

	networkController := NewNetworkController()
	changes, _ := helperReconcileNetworkController(ctx, factStore, networkController)

	if len(changes) != 2 {
		t.Fatalf("expected 2 changes (VIP + port) for service with exposed port, got %d", len(changes))
	}

	helperApplyChangesToStore(ctx, factStore, changes)

	vipFact, err := factStore.Get(ctx, types.KeyNetworkVIPService("web"))
	if err != nil {
		t.Fatal("VIP should exist for service defined with exposed port, even without endpoints")
	}
	if !strings.HasPrefix(string(vipFact.Value), "10.200.0.") {
		t.Errorf("VIP = %s, want prefix 10.200.0.", vipFact.Value)
	}

	assertNoServiceDNSFact(t, factStore, "web")
}

// TestNetworkControllerNoVIPWithoutExposedPort verifies that a service with
// endpoints but no exposed port does not get a VIP.
func TestNetworkControllerNoVIPWithoutExposedPort(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	ctx := context.Background()

	// Endpoint exists but service has no expose config.
	factStore.Put(ctx, types.KeyEndpoint("web", "aaa", 8080), []byte("10.100.1.2:8080"))

	networkController := NewNetworkController()
	changes, _ := helperReconcileNetworkController(ctx, factStore, networkController)

	if len(changes) != 0 {
		t.Errorf("expected 0 changes for service without exposed port, got %d", len(changes))
	}
}

// TestNetworkControllerPreservesVIPWhenEndpointsDisappear verifies that when a
// service temporarily loses all endpoints (e.g. during node failure), the VIP
// and DNS facts are preserved as long as the service definition exists.
func TestNetworkControllerPreservesVIPWhenEndpointsDisappear(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	ctx := context.Background()

	helperSetupServiceWithEndpoints(ctx, factStore, "web", 8080, 2)
	networkController := NewNetworkController()
	changes, _ := helperReconcileNetworkController(ctx, factStore, networkController)
	helperApplyChangesToStore(ctx, factStore, changes)

	originalVIP, err := factStore.Get(ctx, types.KeyNetworkVIPService("web"))
	if err != nil {
		t.Fatal("VIP should exist before endpoint removal")
	}

	factStore.Delete(ctx, types.KeyEndpoint("web", "web-0", 8080))
	factStore.Delete(ctx, types.KeyEndpoint("web", "web-1", 8080))

	changes, _ = helperReconcileNetworkController(ctx, factStore, networkController)
	helperApplyChangesToStore(ctx, factStore, changes)

	currentVIP, err := factStore.Get(ctx, types.KeyNetworkVIPService("web"))
	if err != nil {
		t.Fatal("VIP should persist when endpoints disappear but service definition exists")
	}
	if string(currentVIP.Value) != string(originalVIP.Value) {
		t.Errorf("VIP address changed: %s -> %s", originalVIP.Value, currentVIP.Value)
	}
	assertNoServiceDNSFact(t, factStore, "web")
}

// TestNetworkControllerRemovesVIPWhenServiceDeleted verifies that VIP
// facts are cleaned up when the service definition itself is removed, not just
// when endpoints disappear.
func TestNetworkControllerRemovesVIPWhenServiceDeleted(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	ctx := context.Background()

	helperSetupServiceWithEndpoints(ctx, factStore, "web", 8080, 2)
	networkController := NewNetworkController()
	changes, _ := helperReconcileNetworkController(ctx, factStore, networkController)
	helperApplyChangesToStore(ctx, factStore, changes)

	_, err := factStore.Get(ctx, types.KeyNetworkVIPService("web"))
	if err != nil {
		t.Fatal("VIP should exist before service deletion")
	}

	factStore.Delete(ctx, types.KeyEndpoint("web", "web-0", 8080))
	factStore.Delete(ctx, types.KeyEndpoint("web", "web-1", 8080))
	factStore.Delete(ctx, types.KeyDesiredServiceExpose("web", 8080))

	changes, _ = helperReconcileNetworkController(ctx, factStore, networkController)
	helperApplyChangesToStore(ctx, factStore, changes)

	_, err = factStore.Get(ctx, types.KeyNetworkVIPService("web"))
	if err == nil {
		t.Error("VIP should be deleted after service definition removed")
	}
	assertNoServiceDNSFact(t, factStore, "web")
}

// TestNetworkControllerVIPIsStableAcrossReconciliations verifies that
// running reconciliation again with the same state does not change or
// re-allocate the VIP.
func TestNetworkControllerVIPIsStableAcrossReconciliations(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	ctx := context.Background()

	helperSetupServiceWithEndpoints(ctx, factStore, "web", 8080, 2)
	networkController := NewNetworkController()

	// First reconciliation creates VIP.
	firstChanges, _ := helperReconcileNetworkController(ctx, factStore, networkController)
	helperApplyChangesToStore(ctx, factStore, firstChanges)

	originalVIP, _ := factStore.Get(ctx, types.KeyNetworkVIPService("web"))

	// Second reconciliation should produce no changes.
	secondChanges, _ := helperReconcileNetworkController(ctx, factStore, networkController)
	if len(secondChanges) != 0 {
		t.Errorf("second reconciliation should produce 0 changes, got %d", len(secondChanges))
	}

	// VIP should be unchanged.
	currentVIP, _ := factStore.Get(ctx, types.KeyNetworkVIPService("web"))
	if string(currentVIP.Value) != string(originalVIP.Value) {
		t.Errorf("VIP changed: %s -> %s", originalVIP.Value, currentVIP.Value)
	}
}

// TestNetworkControllerVIPPortMatchesServicePort verifies that the VIP port
// matches the service's exposed port.
func TestNetworkControllerVIPPortMatchesServicePort(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	ctx := context.Background()

	helperSetupServiceWithEndpoints(ctx, factStore, "api", 3000, 1)
	networkController := NewNetworkController()
	changes, _ := helperReconcileNetworkController(ctx, factStore, networkController)
	helperApplyChangesToStore(ctx, factStore, changes)

	portFact, err := factStore.Get(ctx, types.KeyNetworkVIPServicePort("api"))
	if err != nil {
		t.Fatal("VIP port should exist")
	}
	if string(portFact.Value) != "3000" {
		t.Errorf("VIP port = %s, want 3000", portFact.Value)
	}
}

// TestNetworkControllerIdempotentNoDoubleChanges verifies that reconciling
// multiple times with the same facts never produces duplicate VIP allocations
// or spurious changes.
func TestNetworkControllerIdempotentNoDoubleChanges(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	ctx := context.Background()

	helperSetupServiceWithEndpoints(ctx, factStore, "web", 8080, 3)
	networkController := NewNetworkController()

	for reconcileIteration := 0; reconcileIteration < 5; reconcileIteration++ {
		changes, _ := helperReconcileNetworkController(ctx, factStore, networkController)
		helperApplyChangesToStore(ctx, factStore, changes)
	}

	// Should have exactly one VIP and no service DNS record (D10).
	vipFacts, _ := factStore.Scan(ctx, types.ScanNetworkVIPs)
	// VIP key + VIP port key = 2 facts
	if len(vipFacts) != 2 {
		t.Errorf("expected 2 VIP facts (address + port), got %d", len(vipFacts))
	}

	dnsFacts, _ := factStore.Scan(ctx, types.ScanNetworkDNS)
	if len(dnsFacts) != 0 {
		t.Errorf("expected no service DNS fact (D10), got %d", len(dnsFacts))
	}
}

// TestNetworkControllerNewServiceGetsNextVIP verifies that when a new
// service appears after others already have VIPs, it gets the next sequential
// VIP address.
func TestNetworkControllerNewServiceGetsNextVIP(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	ctx := context.Background()

	// First service gets a VIP.
	helperSetupServiceWithEndpoints(ctx, factStore, "web", 8080, 1)
	networkController := NewNetworkController()
	changes, _ := helperReconcileNetworkController(ctx, factStore, networkController)
	helperApplyChangesToStore(ctx, factStore, changes)

	webVIP, _ := factStore.Get(ctx, types.KeyNetworkVIPService("web"))

	// Second service appears later.
	helperSetupServiceWithEndpoints(ctx, factStore, "api", 3000, 1)
	changes, _ = helperReconcileNetworkController(ctx, factStore, networkController)
	helperApplyChangesToStore(ctx, factStore, changes)

	apiVIP, _ := factStore.Get(ctx, types.KeyNetworkVIPService("api"))

	// Extract fourth octets — api's should be web's + 1.
	webParts := strings.Split(string(webVIP.Value), ".")
	apiParts := strings.Split(string(apiVIP.Value), ".")
	webFourthOctet, _ := strconv.Atoi(webParts[3])
	apiFourthOctet, _ := strconv.Atoi(apiParts[3])

	if apiFourthOctet != webFourthOctet+1 {
		t.Errorf("api VIP fourth octet = %d, want %d (web=%s, api=%s)",
			apiFourthOctet, webFourthOctet+1, webVIP.Value, apiVIP.Value)
	}
}

// TestNetworkControllerWatchPrefixes verifies the controller watches the
// expected fact prefixes.
func TestNetworkControllerWatchPrefixes(t *testing.T) {
	networkController := NewNetworkController()
	watchPrefixes := networkController.Watch()

	expectedPrefixes := map[string]bool{
		types.ScanDesiredServices:      false,
		types.ScanNetworkVIPs:          false,
		types.ScanNetworkDNS:           false,
		types.ScanNetworkVIPUnassigned: false,
	}

	for _, prefix := range watchPrefixes {
		if _, expected := expectedPrefixes[prefix]; !expected {
			t.Errorf("unexpected watch prefix: %s", prefix)
		}
		expectedPrefixes[prefix] = true
	}

	for prefix, found := range expectedPrefixes {
		if !found {
			t.Errorf("missing expected watch prefix: %s", prefix)
		}
	}
}

// TestDNSControllersConvergeWithoutDeletingEachOther runs the network,
// hostname-dns and stateful-dns controllers against one store until no
// controller proposes a change. Before the fix the network controller deleted
// the hostname and stateful records as stale service DNS, and the owners
// re-created them forever (M175 write livelock).
func TestDNSControllersConvergeWithoutDeletingEachOther(t *testing.T) {
	ctx := context.Background()
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	helperSetupServiceWithEndpoints(ctx, factStore, "worker", 8080, 1)
	seedFacts := map[string]string{
		types.KeyObservedInstanceService("abcdef1234567890"): "worker",
		types.KeyObservedInstanceState("abcdef1234567890"):   string(types.InstanceRunning),
		types.KeyObservedInstanceIP("abcdef1234567890"):      "10.100.1.5",
		types.KeyEffectiveServiceStateful("postgres"):        "true",
		types.KeyObservedInstanceService("postgres-0"):       "postgres",
		types.KeyObservedInstanceState("postgres-0"):         string(types.InstanceRunning),
		types.KeyObservedInstanceIP("postgres-0"):            "10.100.1.9",
		types.KeyObservedInstanceOrdinal("postgres-0"):       "0",
	}
	for factKey, factValue := range seedFacts {
		if _, putError := factStore.Put(ctx, factKey, []byte(factValue)); putError != nil {
			t.Fatalf("seed %s: %v", factKey, putError)
		}
	}
	dnsControllers := []Controller{NewNetworkController(), NewHostnameDNSController(), NewStatefulDNSController()}

	const maximumConvergenceRounds = 5
	converged := false
	for round := 0; round < maximumConvergenceRounds && !converged; round++ {
		converged = true
		for _, dnsController := range dnsControllers {
			var watchedFacts []store.Fact
			for _, watchPrefix := range dnsController.Watch() {
				scannedFacts, scanError := factStore.Scan(ctx, watchPrefix)
				if scanError != nil {
					t.Fatalf("scan %s: %v", watchPrefix, scanError)
				}
				watchedFacts = append(watchedFacts, scannedFacts...)
			}
			store.SortFacts(watchedFacts)
			changes, reconcileError := dnsController.Reconcile(ctx, watchedFacts)
			if reconcileError != nil {
				t.Fatalf("%s reconcile: %v", dnsController.Name(), reconcileError)
			}
			if len(changes) > 0 {
				converged = false
				helperApplyChangesToStore(ctx, factStore, changes)
			}
		}
	}
	if !converged {
		t.Fatalf("DNS controllers still proposing changes after %d rounds (write livelock)", maximumConvergenceRounds)
	}
	assertNoServiceDNSFact(t, factStore, "worker") // M230 D10: worker.cca.local resolves the VIP key
	for _, expectedKey := range []string{
		types.KeyNetworkVIPService("worker"),
		types.KeyNetworkDNSHostname("worker-abcdef1234"),
		types.KeyNetworkDNSInstance("postgres-0"),
	} {
		if _, getError := factStore.Get(ctx, expectedKey); getError != nil {
			t.Errorf("DNS record %s missing after convergence: %v", expectedKey, getError)
		}
	}
}
