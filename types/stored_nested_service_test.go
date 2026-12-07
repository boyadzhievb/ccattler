// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types

import (
	"context"
	"slices"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
)

// TestServiceFromFactsIgnoresStoredNestedService: spec service-naming, "A
// stored nested name is never read as its parent's fields". payments' spec
// read through ReadService is the same with and without the facts of a stored
// payments/checkout (marker, image, count, command, resources, exposed port).
func TestServiceFromFactsIgnoresStoredNestedService(t *testing.T) {
	ctx := context.Background()
	readParentSpec := func(withNestedService bool) *Service {
		factStore := store.NewMemoryStore()
		defer factStore.Close()
		serviceNames := []string{"payments"}
		if withNestedService {
			serviceNames = append(serviceNames, "payments/checkout")
		}
		for serviceIndex, serviceName := range serviceNames {
			for factKey, factValue := range map[string]string{
				KeyDesiredService(serviceName): "", KeyDesiredServiceImage(serviceName): serviceName + ":1",
				KeyDesiredServiceInstances(serviceName):                               []string{"2", "3"}[serviceIndex],
				KeyDesiredServiceCommand(serviceName):                                 serviceName + "-run",
				KeyDesiredServiceResourcesCPU(serviceName):                            []string{"100m", "900m"}[serviceIndex],
				KeyDesiredServiceExpose(serviceName, []int{8080, 9090}[serviceIndex]): "",
			} {
				if _, putError := factStore.Put(ctx, factKey, []byte(factValue)); putError != nil {
					t.Fatal(putError)
				}
			}
		}
		parentSpec, readError := ReadService(ctx, factStore, "payments")
		if readError != nil {
			t.Fatalf("ReadService(payments), nested stored %v: %v", withNestedService, readError)
		}
		return parentSpec
	}
	parentOnly, withNested := readParentSpec(false), readParentSpec(true)
	if withNested.Image != parentOnly.Image || withNested.Instances != parentOnly.Instances ||
		withNested.Command != parentOnly.Command || withNested.CPU != parentOnly.CPU || !slices.Equal(withNested.Ports, parentOnly.Ports) {
		t.Errorf("payments' spec with a stored payments/checkout = %+v, want %+v", withNested, parentOnly)
	}
}
