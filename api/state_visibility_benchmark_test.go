// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/boyadzhievb/ccattler/lang"
	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// stateBenchmarkServiceCount is the store size the D12 owner lookups are
// measured on (task 8.4): every second service is owned by payments.
const stateBenchmarkServiceCount = 500

// stateBenchmarkInstancesPerService is the number of instances per service
// of the instance-family case (M296 task 1.3).
const stateBenchmarkInstancesPerService = 2

// seedStateBenchmarkServices compiles and writes the 500 benchmark services.
func seedStateBenchmarkServices(benchmark *testing.B, factStore store.StateStore) {
	benchmark.Helper()
	ctx := context.Background()
	for serviceIndex := range stateBenchmarkServiceCount {
		ownerLine := ""
		if serviceIndex%2 == 0 {
			ownerLine = "  owner payments\n"
		}
		parsedFile, parseError := lang.Parse(fmt.Sprintf(
			"service svc%d {\n  image nginx:1.28\n  instances 2\n  expose 8080\n%s  resources {\n    cpu 100m\n    memory 128Mi\n  }\n}\n",
			serviceIndex, ownerLine))
		if parseError != nil {
			benchmark.Fatal(parseError)
		}
		compiledFacts, compileError := lang.Compile(parsedFile)
		if compileError != nil {
			benchmark.Fatal(compileError)
		}
		for _, compiledFact := range compiledFacts {
			_, _ = factStore.Put(ctx, compiledFact.Key, []byte(compiledFact.Value))
		}
	}
}

// runStateScanBenchmark serves GET /api/state?prefix=scanPrefix as the
// team/payments reader in the benchmark loop.
func runStateScanBenchmark(benchmark *testing.B, factStore store.StateStore, scanPrefix string) {
	benchmark.Helper()
	apiServer := NewServer(factStore)
	apiAuthorizer := security.NewAPIAuthorizer()
	apiAuthorizer.Grant("user:pat", security.CapabilityWorkloadRead, security.TeamScope("payments"))
	apiServer.SetAPIAuthorizer(apiAuthorizer)
	readerContext := security.WithPrincipalStruct(context.Background(), security.Principal{Kind: security.PrincipalKindUser, Name: "pat"})
	benchmark.ResetTimer()
	for benchmark.Loop() {
		recorder := httptest.NewRecorder()
		apiServer.handleState(recorder, httptest.NewRequest(http.MethodGet, "/api/state?prefix="+scanPrefix, nil).WithContext(readerContext))
		if recorder.Code != http.StatusOK {
			benchmark.Fatalf("HTTP %d %s", recorder.Code, recorder.Body.String())
		}
	}
}

// BenchmarkStateScanAsTeamReader measures GET /api/state for desired/service/
// by a reader with workload.read at team/payments over 500 compiled services
// (M230 D12, task 8.4; run before and after the owner lookup).
func BenchmarkStateScanAsTeamReader(benchmark *testing.B) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	seedStateBenchmarkServices(benchmark, factStore)
	runStateScanBenchmark(benchmark, factStore, types.ScanDesiredServices)
}

// BenchmarkStateScanAsTeamReaderInstanceFamily measures a team/payments scan
// of placement/instance/ over the same 500 services with 2 instances each
// (M296 task 1.3: the instance attribution's cost).
func BenchmarkStateScanAsTeamReaderInstanceFamily(benchmark *testing.B) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	seedStateBenchmarkServices(benchmark, factStore)
	ctx := context.Background()
	for serviceIndex := range stateBenchmarkServiceCount {
		for instanceIndex := range stateBenchmarkInstancesPerService {
			instanceID := fmt.Sprintf("svc%d-i%d", serviceIndex, instanceIndex)
			_, _ = factStore.Put(ctx, types.KeyObservedInstanceService(instanceID), []byte(fmt.Sprintf("svc%d", serviceIndex)))
			_, _ = factStore.Put(ctx, types.KeyPlacementInstance(instanceID), []byte("node-1"))
		}
	}
	runStateScanBenchmark(benchmark, factStore, types.ScanPlacements)
}
