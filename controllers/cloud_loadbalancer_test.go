// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/cloud"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// helperReconcileCloudLB builds the fact list from the store and runs Reconcile.
func helperReconcileCloudLB(testHandle *testing.T, loadBalancerController *CloudLoadBalancerController, factStore store.StateStore) []Change {
	testHandle.Helper()
	ctx := context.Background()
	var allFacts []store.Fact
	for _, prefix := range loadBalancerController.Watch() {
		facts, scanError := factStore.Scan(ctx, prefix)
		if scanError != nil {
			testHandle.Fatal(scanError)
		}
		allFacts = append(allFacts, facts...)
	}
	store.SortFacts(allFacts)
	changes, reconcileError := loadBalancerController.Reconcile(ctx, allFacts)
	if reconcileError != nil {
		testHandle.Fatalf("Reconcile failed: %v", reconcileError)
	}
	return changes
}

// TestCloudLBEmitsEnsureForExistingLoadBalancer verifies that an existing
// load balancer still receives an "ensure" operation so backend changes
// propagate to the cloud provider.
func TestCloudLBEmitsEnsureForExistingLoadBalancer(testHandle *testing.T) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	ctx := context.Background()
	simulatorProvider := cloud.NewSimulatorCloudProvider()
	loadBalancerController := NewCloudLoadBalancerController(simulatorProvider, factStore)

	factStore.Put(ctx, types.KeyDesiredServiceExposeExternal("web", 443), []byte("http"))
	factStore.Put(ctx, types.KeyObservedCloudLoadBalancerAddress("web"), []byte("1.2.3.4"))

	changes := helperReconcileCloudLB(testHandle, loadBalancerController, factStore)

	foundEnsure := false
	for _, change := range changes {
		if change.Key == types.KeyDerivedCloudLBPendingOperationForPort("web", 443) && change.Type == store.OpPut {
			var pendingOp pendingCloudLBOperation
			if unmarshalErr := json.Unmarshal(change.Value, &pendingOp); unmarshalErr != nil {
				testHandle.Fatalf("failed to unmarshal pending op: %v", unmarshalErr)
			}
			if pendingOp.Kind == "ensure" {
				foundEnsure = true
			}
		}
	}
	if !foundEnsure {
		testHandle.Fatal("expected ensure operation for existing LB to update backends")
	}
}

// TestCloudLBSkipsEnsureWhenConfigUnchanged verifies that Reconcile does not
// emit an ensure operation when the applied config hash matches the current
// configuration, breaking the feedback loop of unnecessary cloud API calls.
func TestCloudLBSkipsEnsureWhenConfigUnchanged(testHandle *testing.T) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	ctx := context.Background()
	simulatorProvider := cloud.NewSimulatorCloudProvider()
	loadBalancerController := NewCloudLoadBalancerController(simulatorProvider, factStore)

	// Set up desired external service and observed LB.
	factStore.Put(ctx, types.KeyDesiredServiceExposeExternal("web", 443), []byte("http"))
	factStore.Put(ctx, types.KeyObservedCloudLoadBalancerAddress("web"), []byte("1.2.3.4"))

	// Set up an endpoint for the service.
	factStore.Put(ctx, types.KeyEndpoint("web", "inst-1", 8080), []byte("10.0.0.1:8080"))

	// Compute and store the per-port applied hash matching the current configuration.
	configHash := computeLoadBalancerConfigHash("web", 443, "http", []string{"10.0.0.1:8080"})
	factStore.Put(ctx, types.KeyDerivedCloudLBAppliedHashForPort("web", 443), []byte(configHash))

	changes := helperReconcileCloudLB(testHandle, loadBalancerController, factStore)

	for _, change := range changes {
		if change.Type != store.OpPut {
			continue
		}
		var pendingOp pendingCloudLBOperation
		if unmarshalErr := json.Unmarshal(change.Value, &pendingOp); unmarshalErr != nil {
			continue
		}
		if pendingOp.Kind == "ensure" && pendingOp.ServiceName == "web" && pendingOp.Port == 443 {
			testHandle.Fatal("expected no ensure operation when per-port config hash is unchanged")
		}
	}
}

// TestCloudLBCancelsPendingEnsureWhenServiceDeleted verifies that an orphaned
// pending "ensure" operation is deleted when the service is no longer external.
func TestCloudLBCancelsPendingEnsureWhenServiceDeleted(testHandle *testing.T) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	ctx := context.Background()
	simulatorProvider := cloud.NewSimulatorCloudProvider()
	loadBalancerController := NewCloudLoadBalancerController(simulatorProvider, factStore)

	pendingOp := pendingCloudLBOperation{
		Kind:        "ensure",
		ServiceName: "web",
		Port:        443,
		TargetPort:  443,
		Protocol:    "http",
	}
	pendingJSON, _ := json.Marshal(pendingOp)
	factStore.Put(ctx, types.KeyDerivedCloudLBPendingOperation("web"), pendingJSON)

	changes := helperReconcileCloudLB(testHandle, loadBalancerController, factStore)

	foundDelete := false
	for _, change := range changes {
		if change.Key == types.KeyDerivedCloudLBPendingOperation("web") && change.Type == store.OpDelete {
			foundDelete = true
		}
	}
	if !foundDelete {
		testHandle.Fatal("expected delete of orphaned pending ensure for removed service")
	}
}

// TestCloudLBPostCommitUpdatesBackends verifies that EnsureLoadBalancer is
// called with current backends when the post-commit executor runs.
func TestCloudLBPostCommitUpdatesBackends(testHandle *testing.T) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	ctx := context.Background()
	simulatorProvider := cloud.NewSimulatorCloudProvider()
	loadBalancerController := NewCloudLoadBalancerController(simulatorProvider, factStore)

	pendingOp := pendingCloudLBOperation{
		Kind:        "ensure",
		ServiceName: "web",
		Port:        443,
		TargetPort:  443,
		Protocol:    "http",
	}
	pendingJSON, _ := json.Marshal(pendingOp)
	factStore.Put(ctx, types.KeyDerivedCloudLBPendingOperation("web"), pendingJSON)

	factStore.Put(ctx, types.KeyEndpoint("web", "inst-1", 8080), []byte("10.0.0.1:8080"))
	factStore.Put(ctx, strings.TrimSuffix(types.ScanObservedInstances, "/")+"/inst-1/node", []byte("node-1"))
	factStore.Put(ctx, strings.TrimSuffix(types.ScanObservedNodes, "/")+"/node-1/address", []byte("192.168.1.10"))

	executeError := loadBalancerController.ExecutePostCommitOperations(ctx)
	if executeError != nil {
		testHandle.Fatalf("ExecutePostCommitOperations failed: %v", executeError)
	}

	if len(simulatorProvider.EnsureLoadBalancerCalls) != 1 {
		testHandle.Fatalf("expected 1 EnsureLoadBalancer call, got %d", len(simulatorProvider.EnsureLoadBalancerCalls))
	}

	callConfig := simulatorProvider.EnsureLoadBalancerCalls[0]
	if len(callConfig.Backends) == 0 {
		testHandle.Fatal("expected at least one backend in EnsureLoadBalancer call")
	}
}

// TestCloudLBMultiPortServiceEmitsPerPortEnsure verifies that a service
// exposing multiple external ports produces one ensure operation per port.
func TestCloudLBMultiPortServiceEmitsPerPortEnsure(testHandle *testing.T) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	ctx := context.Background()
	simulatorProvider := cloud.NewSimulatorCloudProvider()
	loadBalancerController := NewCloudLoadBalancerController(simulatorProvider, factStore)

	factStore.Put(ctx, types.KeyDesiredServiceExposeExternal("web", 80), []byte("http"))
	factStore.Put(ctx, types.KeyDesiredServiceExposeExternal("web", 443), []byte("http"))

	changes := helperReconcileCloudLB(testHandle, loadBalancerController, factStore)

	ensurePorts := make(map[int]bool)
	for _, change := range changes {
		if change.Type != store.OpPut {
			continue
		}
		var pendingOp pendingCloudLBOperation
		if unmarshalErr := json.Unmarshal(change.Value, &pendingOp); unmarshalErr != nil {
			continue
		}
		if pendingOp.Kind == "ensure" {
			ensurePorts[pendingOp.Port] = true
		}
	}

	if !ensurePorts[80] {
		testHandle.Error("expected ensure operation for port 80")
	}
	if !ensurePorts[443] {
		testHandle.Error("expected ensure operation for port 443")
	}
}

// TestCloudLBMultiPortSkipsMatchedPortOnly verifies that per-port hash
// comparison skips only the port whose hash matches and still emits an
// ensure for the port whose hash is missing or stale.
func TestCloudLBMultiPortSkipsMatchedPortOnly(testHandle *testing.T) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	ctx := context.Background()
	simulatorProvider := cloud.NewSimulatorCloudProvider()
	loadBalancerController := NewCloudLoadBalancerController(simulatorProvider, factStore)

	factStore.Put(ctx, types.KeyDesiredServiceExposeExternal("web", 80), []byte("http"))
	factStore.Put(ctx, types.KeyDesiredServiceExposeExternal("web", 443), []byte("http"))
	factStore.Put(ctx, types.KeyEndpoint("web", "inst-1", 8080), []byte("10.0.0.1:8080"))

	// Store a matching per-port hash for port 80 only.
	hashForPort80 := computeLoadBalancerConfigHash("web", 80, "http", []string{"10.0.0.1:8080"})
	factStore.Put(ctx, types.KeyDerivedCloudLBAppliedHashForPort("web", 80), []byte(hashForPort80))

	changes := helperReconcileCloudLB(testHandle, loadBalancerController, factStore)

	ensurePorts := make(map[int]bool)
	for _, change := range changes {
		if change.Type != store.OpPut {
			continue
		}
		var pendingOp pendingCloudLBOperation
		if unmarshalErr := json.Unmarshal(change.Value, &pendingOp); unmarshalErr != nil {
			continue
		}
		if pendingOp.Kind == "ensure" {
			ensurePorts[pendingOp.Port] = true
		}
	}

	if ensurePorts[80] {
		testHandle.Error("expected port 80 to be skipped (hash matches)")
	}
	if !ensurePorts[443] {
		testHandle.Error("expected ensure operation for port 443 (no hash)")
	}
}

// TestCloudLBPostCommitWritesPerPortHash verifies that executing an ensure
// operation stores the applied config hash under the per-port key, not the
// legacy per-service key.
func TestCloudLBPostCommitWritesPerPortHash(testHandle *testing.T) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	ctx := context.Background()
	simulatorProvider := cloud.NewSimulatorCloudProvider()
	loadBalancerController := NewCloudLoadBalancerController(simulatorProvider, factStore)

	pendingOp := pendingCloudLBOperation{
		Kind:        "ensure",
		ServiceName: "web",
		Port:        443,
		TargetPort:  443,
		Protocol:    "http",
	}
	pendingJSON, _ := json.Marshal(pendingOp)
	factStore.Put(ctx, types.KeyDerivedCloudLBPendingOperationForPort("web", 443), pendingJSON)
	factStore.Put(ctx, types.KeyEndpoint("web", "inst-1", 8080), []byte("10.0.0.1:8080"))

	executeError := loadBalancerController.ExecutePostCommitOperations(ctx)
	if executeError != nil {
		testHandle.Fatalf("ExecutePostCommitOperations failed: %v", executeError)
	}

	// Per-port hash key should exist.
	perPortHashFact, getErr := factStore.Get(ctx, types.KeyDerivedCloudLBAppliedHashForPort("web", 443))
	if getErr != nil {
		testHandle.Fatalf("expected per-port applied hash to be written, got error: %v", getErr)
	}
	if len(perPortHashFact.Value) == 0 {
		testHandle.Fatal("expected non-empty per-port applied hash value")
	}

	// Legacy per-service key should NOT exist.
	_, legacyErr := factStore.Get(ctx, types.KeyDerivedCloudLBAppliedHash("web"))
	if legacyErr == nil {
		testHandle.Fatal("expected legacy per-service applied hash to NOT be written")
	}
}

// TestCloudLBEndpointBackendsFindTheirNode checks that a backend parsed from
// a real endpoint key (endpoint/service/{name}/{instance}/{port}) gets its
// instance's node, for a flat and a nested service (M230 task 2.2).
func TestCloudLBEndpointBackendsFindTheirNode(testHandle *testing.T) {
	facts := []store.Fact{
		{Key: types.KeyEndpoint("payments", "inst-1", 8080), Value: []byte("10.0.0.1:8080")},
		{Key: types.KeyEndpoint("payments/checkout", "inst-2", 8080), Value: []byte("10.0.0.2:8080")},
		{Key: types.KeyObservedInstanceNode("inst-1"), Value: []byte("node-1")},
		{Key: types.KeyObservedInstanceNode("inst-2"), Value: []byte("node-2")},
	}
	slices.SortFunc(facts, func(left store.Fact, right store.Fact) int { return strings.Compare(left.Key, right.Key) })

	backendsByService := extractServiceEndpointBackends(facts)
	for serviceName, wantNodeID := range map[string]string{"payments": "node-1", "payments/checkout": "node-2"} {
		backends := backendsByService[serviceName]
		if len(backends) != 1 || backends[0].nodeID != wantNodeID {
			testHandle.Errorf("service %s backends = %+v, want one backend on %s", serviceName, backends, wantNodeID)
		}
	}
}
