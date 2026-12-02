// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"maps"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// TestCollectResourceQuantitiesReadEffectiveFirst checks the controllers'
// request readers (M243 D6): effective wins over desired, CPU and memory each
// use their own parser, and an unreadable effective value is reported, never
// replaced by the desired one or read as 0.
func TestCollectResourceQuantitiesReadEffectiveFirst(t *testing.T) {
	facts := []store.Fact{
		{Key: types.KeyDesiredServiceResourcesCPU("web"), Value: []byte("250m")},
		{Key: types.KeyEffectiveServiceResourcesCPU("web"), Value: []byte("1.5")},
		{Key: types.KeyDesiredServiceResourcesCPU("api"), Value: []byte("2")},
		{Key: types.KeyDesiredServiceResourcesCPU("db"), Value: []byte("500m")},
		{Key: types.KeyEffectiveServiceResourcesCPU("db"), Value: []byte("lots")},
		{Key: types.KeyDesiredServiceResourcesMemory("web"), Value: []byte("1G")},
		{Key: types.KeyDesiredServiceResourcesMemory("api"), Value: []byte("512MB")},
	}
	store.SortFacts(facts)

	testReader := resourceQuantityReader{readerName: "test", consequence: "skipped"}
	cpuMillicores := collectResourceQuantities(facts, types.ResourceKindCPU, testReader)
	if cpuMillicores["web"] != 1500 || cpuMillicores["api"] != 2000 {
		t.Errorf("cpu = %v, want web 1500 (effective) and api 2000 (bare cores)", cpuMillicores)
	}
	if _, hasDB := cpuMillicores["db"]; hasDB {
		t.Errorf("db's unreadable effective cpu read as %d, want it left out (no fallback to desired)", cpuMillicores["db"])
	}

	memoryBytes := collectResourceQuantities(facts, types.ResourceKindMemory, testReader)
	if memoryBytes["web"] != 1000000000 || len(memoryBytes) != 1 {
		t.Errorf("memory = %v, want only web 1000000000 (api's 512MB left out)", memoryBytes)
	}

	webOnlyReader := resourceQuantityReader{readerName: "test", consequence: "skipped",
		includeService: func(serviceName string) bool { return serviceName == "web" }}
	if selectedCPU := collectResourceQuantities(facts, types.ResourceKindCPU, webOnlyReader); len(selectedCPU) != 1 || selectedCPU["web"] != 1500 {
		t.Errorf("cpu with a web-only filter = %v, want only web 1500", selectedCPU)
	}
}

// TestCollectServiceValuesByFieldHierarchical: the service variants of the
// value collectors split by types.SplitServiceFactKey (M230 D2), so a nested
// service's field is never read as a field of its parent.
func TestCollectServiceValuesByFieldHierarchical(t *testing.T) {
	facts := []store.Fact{
		{Key: types.KeyDesiredService("payments"), Value: []byte("")},
		{Key: types.KeyDesiredServiceInstances("payments"), Value: []byte("2")},
		{Key: types.KeyDesiredServiceImage("payments"), Value: []byte("pay:1")},
		{Key: types.KeyDesiredService("payments/checkout"), Value: []byte("")},
		{Key: types.KeyDesiredServiceInstances("payments/checkout"), Value: []byte("3")},
		{Key: types.KeyDesiredServiceImage("payments/checkout"), Value: []byte("checkout:1")},
		{Key: types.KeyDesiredServiceInstances("payments/checkout/api"), Value: []byte("4")},
	}
	store.SortFacts(facts)
	instanceCounts := collectServiceIntValuesByField(facts, types.ScanDesiredServices, "instances")
	wantCounts := map[string]int{"payments": 2, "payments/checkout": 3, "payments/checkout/api": 4}
	if !maps.Equal(instanceCounts, wantCounts) {
		t.Errorf("instance counts = %v, want %v", instanceCounts, wantCounts)
	}
	images := collectServiceStringValuesByField(facts, types.ScanDesiredServices, "image")
	if wantImages := map[string]string{"payments": "pay:1", "payments/checkout": "checkout:1"}; !maps.Equal(images, wantImages) {
		t.Errorf("images = %v, want %v", images, wantImages)
	}
}
