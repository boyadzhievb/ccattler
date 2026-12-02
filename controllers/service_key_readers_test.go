// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// overlappingServiceNames are a service and a service nested under it; every
// service-key reader must keep their facts apart (M230 task 2.5).
var overlappingServiceNames = []string{"payments", "payments/checkout"}

// buildOverlappingServiceFacts writes, for each overlapping service, one fact
// of every family a migrated controller reader parses.
func buildOverlappingServiceFacts() []store.Fact {
	var facts []store.Fact
	addFact := func(factKey string, factValue string) {
		facts = append(facts, store.Fact{Key: factKey, Value: []byte(factValue)})
	}
	for _, serviceName := range overlappingServiceNames {
		addFact(types.KeyDesiredService(serviceName), "")
		addFact(types.KeyDesiredServiceImage(serviceName), "nginx:1")
		addFact(types.KeyDesiredServiceExpose(serviceName, 8080), "")
		addFact(types.KeyDesiredServiceExposeExternal(serviceName, 8080), "tcp")
		addFact(types.KeyDesiredServiceCloudIdentity(serviceName, "reader"), "")
		addFact(types.KeyDesiredServiceVolume(serviceName, "data"), "/data")
		addFact(types.KeyDesiredServiceScaleStabilizationUp(serviceName), "60s")
		addFact(types.KeyDesiredServiceScaleIdleTimeout(serviceName), "300s")
		addFact(types.KeyDerivedServiceQoSClass(serviceName), "burstable")
		addFact(types.KeyEffectiveServicePriority(serviceName), "100")
		addFact(types.KeyNetworkVIPService(serviceName), "10.200.0.10")
		addFact(types.KeyNetworkVIPServicePort(serviceName), "8080")
		addFact(types.KeyEndpoint(serviceName, "inst-1", 8080), "10.100.1.5:8080")
	}
	slices.SortFunc(facts, func(left store.Fact, right store.Fact) int { return strings.Compare(left.Key, right.Key) })
	return facts // sorted by key, as store.FactsWithPrefix requires
}

// TestServiceKeyReadersAgreeOnOverlappingNames runs every migrated controller
// reader on a store holding payments and payments/checkout and requires each
// to attribute its facts to exactly those two services (spec: service key
// readers agree; recorded failing with a first-slash splitter in tasks.md 2.5).
func TestServiceKeyReadersAgreeOnOverlappingNames(t *testing.T) {
	facts := buildOverlappingServiceFacts()
	existingVIPs, existingVIPPorts := collectExistingVIPAllocations(facts)
	readerCases := []struct {
		readerName   string   // readerName names the reader under test
		serviceNames []string // serviceNames are the services the reader attributed facts to
	}{
		{"collectDefinedServiceNamesFromFacts", slices.Sorted(maps.Keys(collectDefinedServiceNamesFromFacts(facts)))},
		{"extractServiceExposedPorts", slices.Sorted(maps.Keys(extractServiceExposedPorts(facts)))},
		{"extractExternalServicePorts", slices.Sorted(maps.Keys(extractExternalServicePorts(facts)))},
		{"parseServiceCloudBindings", slices.Sorted(maps.Keys(parseServiceCloudBindings(facts)))},
		{"parseServiceVolumeMountsWithPaths", slices.Sorted(maps.Keys(parseServiceVolumeMountsWithPaths(facts)))},
		{"extractStabilizationWindows", slices.Sorted(maps.Keys(extractStabilizationWindows(facts)))},
		{"extractWarmZeroConfigs", slices.Sorted(maps.Keys(extractWarmZeroConfigs(facts)))},
		{"extractServiceQoSClasses", slices.Sorted(maps.Keys(extractServiceQoSClasses(facts)))},
		{"extractServicePrioritiesFromFacts", slices.Sorted(maps.Keys(extractServicePrioritiesFromFacts(facts)))},
		{"collectExistingVIPAllocations (VIPs)", slices.Sorted(maps.Keys(existingVIPs))},
		{"collectExistingVIPAllocations (ports)", slices.Sorted(maps.Keys(existingVIPPorts))},
		{"countEndpointsPerService", slices.Sorted(maps.Keys(countEndpointsPerService(facts)))},
		{"extractServiceEndpointBackends", slices.Sorted(maps.Keys(extractServiceEndpointBackends(facts)))},
	}
	declaredServiceNames := make([]string, 0, len(overlappingServiceNames))
	for declaredKey := range collectDeclaredServiceKeys(facts) {
		serviceName, _, _ := types.SplitServiceFactKey(declaredKey, types.ScanDesiredServices)
		declaredServiceNames = append(declaredServiceNames, serviceName)
	}
	slices.Sort(declaredServiceNames)
	readerCases = append(readerCases, struct {
		readerName   string
		serviceNames []string
	}{"collectDeclaredServiceKeys", declaredServiceNames})

	for _, readerCase := range readerCases {
		if !slices.Equal(readerCase.serviceNames, overlappingServiceNames) {
			t.Errorf("%s attributes facts to %q, want %q", readerCase.readerName, readerCase.serviceNames, overlappingServiceNames)
		}
	}
}

// serviceKeyedPrefixArgument matches a call of a first-slash entity splitter
// given a prefix whose keys hold a (possibly hierarchical) service name.
var serviceKeyedPrefixArgument = regexp.MustCompile(
	`(splitEntityFactKeyAtFirstSlash|collectStringValuesBySuffix)\([^)]*types\.(Scan\w*Services|ScanEndpoints|ScanNetworkVIPs|PrefixExport|PrefixImport)\b`)

// TestEntitySplittersNeverReadServiceKeys scans the controller sources so a
// first-slash splitter is never handed a service-keyed prefix again (M230 2.5).
func TestEntitySplittersNeverReadServiceKeys(t *testing.T) {
	sourcePaths, globError := filepath.Glob("*.go")
	if globError != nil {
		t.Fatalf("glob: %v", globError)
	}
	for _, sourcePath := range sourcePaths {
		if strings.HasSuffix(sourcePath, "_test.go") {
			continue
		}
		sourceBytes, readError := os.ReadFile(sourcePath) //nolint:gosec // G304: the package's own sources from filepath.Glob
		if readError != nil {
			t.Fatalf("read %s: %v", sourcePath, readError)
		}
		for _, misuse := range serviceKeyedPrefixArgument.FindAllString(string(sourceBytes), -1) {
			t.Errorf("%s: %s splits a service key at the first slash; use splitServiceFieldKey or the types splitters", sourcePath, misuse)
		}
	}
}
