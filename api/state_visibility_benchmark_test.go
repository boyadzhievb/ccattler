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
)

// stateBenchmarkServiceCount is the store size the D12 owner lookups are
// measured on (task 8.4): every second service is owned by payments.
const stateBenchmarkServiceCount = 500

// BenchmarkStateScanAsTeamReader measures GET /api/state for desired/service/
// by a reader with workload.read at team/payments over 500 compiled services
// (M230 D12, task 8.4; run before and after the owner lookup).
func BenchmarkStateScanAsTeamReader(benchmark *testing.B) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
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
	apiServer := NewServer(factStore)
	apiAuthorizer := security.NewAPIAuthorizer()
	apiAuthorizer.Grant("user:pat", security.CapabilityWorkloadRead, security.TeamScope("payments"))
	apiServer.SetAPIAuthorizer(apiAuthorizer)
	readerContext := security.WithPrincipalStruct(ctx, security.Principal{Kind: security.PrincipalKindUser, Name: "pat"})
	benchmark.ResetTimer()
	for benchmark.Loop() {
		recorder := httptest.NewRecorder()
		apiServer.handleState(recorder, httptest.NewRequest(http.MethodGet, "/api/state?prefix=desired/service/", nil).WithContext(readerContext))
		if recorder.Code != http.StatusOK {
			benchmark.Fatalf("HTTP %d %s", recorder.Code, recorder.Body.String())
		}
	}
}
