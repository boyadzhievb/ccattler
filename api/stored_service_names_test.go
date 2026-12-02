// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"fmt"
	"testing"

	"github.com/boyadzhievb/ccattler/lang"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// benchmarkStoredServiceCount is the store size task 4.2 measures the D6 scan on.
const benchmarkStoredServiceCount = 100

// BenchmarkRefuseStoredNameCollisions measures the extra desired/service/
// scan each apply runs (M230 D6, task 4.2) on a store with 100 compiled
// services and one stored invalid name.
func BenchmarkRefuseStoredNameCollisions(benchmark *testing.B) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	ctx := context.Background()
	for serviceIndex := 0; serviceIndex < benchmarkStoredServiceCount; serviceIndex++ {
		parsedFile, parseError := lang.Parse(fmt.Sprintf(
			"service team%d/svc%d {\n  image nginx:1.28\n  instances 2\n  expose 8080\n  resources {\n    cpu 100m\n    memory 128Mi\n  }\n}\n", serviceIndex, serviceIndex))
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
	_, _ = factStore.Put(ctx, types.KeyDesiredService("web/image"), nil)
	_, _ = factStore.Put(ctx, types.KeyDesiredServiceImage("web/image"), []byte("evil:1"))
	apiServer := NewServer(factStore)
	appliedFacts := []lang.Fact{{Key: types.KeyDesiredServiceImage("other"), Value: "nginx:1.28"}}
	benchmark.ResetTimer()
	for benchmark.Loop() {
		if refusalStatus, _ := apiServer.refuseStoredNameCollisions(ctx, appliedFacts); refusalStatus != 0 {
			benchmark.Fatalf("unrelated apply refused with %d", refusalStatus)
		}
	}
}

// BenchmarkFindStoredServiceNameCollisions measures the D5 scan alone on the
// facts of 100 compiled services, without the store read (task 4.2).
func BenchmarkFindStoredServiceNameCollisions(benchmark *testing.B) {
	var desiredServiceFacts []store.Fact
	for serviceIndex := 0; serviceIndex < benchmarkStoredServiceCount; serviceIndex++ {
		serviceName := fmt.Sprintf("team%d/svc%d", serviceIndex, serviceIndex)
		for _, factKey := range []string{types.KeyDesiredService(serviceName), types.KeyDesiredServiceImage(serviceName),
			types.KeyDesiredServiceInstances(serviceName), types.KeyDesiredServiceExpose(serviceName, 8080),
			types.KeyDesiredServiceResourcesCPU(serviceName), types.KeyDesiredServiceResourcesMemory(serviceName)} {
			desiredServiceFacts = append(desiredServiceFacts, store.Fact{Key: factKey})
		}
	}
	for benchmark.Loop() {
		types.FindStoredServiceNameCollisions(desiredServiceFacts)
	}
}
