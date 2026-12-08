// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/types"
)

// serviceFamilyPrefixes are the scan and watch prefixes of the service-keyed
// families (spec service-ownership, "Every service-keyed family follows the owner").
var serviceFamilyPrefixes = []string{
	types.ScanDesiredServices, types.ScanEffectiveServices, types.ScanObservedServices, types.ScanEndpoints,
	types.ScanIntentUserServices, types.ScanIntentAutoscalerServices, types.ScanNetworkVIPs, types.ScanDerivedServices,
}

// instanceFamilyPrefixes are the scan prefixes of the instance-keyed families.
var instanceFamilyPrefixes = []string{
	types.ScanObservedInstances, types.ScanPlacements, types.PrefixPlacement + "/node/", types.ScanDerivedInstances,
	types.ScanNetworkAllocations, types.ScanObservedTelemetryInstances,
}

// allServiceFamilyKeys returns every seeded service-keyed key of serviceName,
// its marker and owner included.
func allServiceFamilyKeys(serviceName string) []string {
	serviceKeys := append([]string{types.KeyDesiredService(serviceName)}, serviceFamilyKeys(serviceName)...)
	if fixtureServiceOwners[serviceName] != "" {
		serviceKeys = append(serviceKeys, types.KeyDesiredServiceOwner(serviceName))
	}
	return serviceKeys
}

// TestTeamReaderSeesEveryServiceFamilyByOwner: spec service-ownership, "Every
// service-keyed family follows the owner". checkout (payments), web
// (frontend) and admin (no owner) each have a fact in every service-keyed
// family. The payments reader's scans, single keys and watches give exactly
// checkout's facts; web's and admin's single keys answer 404; the cluster
// reader's scans give all three.
func TestTeamReaderSeesEveryServiceFamilyByOwner(t *testing.T) {
	fixture := newTeamVisibilityServer(t)
	checkoutKeys, webKeys, adminKeys := allServiceFamilyKeys("checkout"), allServiceFamilyKeys("web"), allServiceFamilyKeys("admin")
	for _, familyPrefix := range serviceFamilyPrefixes {
		if code, gotKeys := readStateKeys(t, fixture.apiServer, paymentsReader, familyPrefix); code != http.StatusOK || !slices.Equal(gotKeys, keysUnder(familyPrefix, checkoutKeys)) {
			t.Errorf("payments scan of %s: HTTP %d keys %v, want 200 and exactly checkout's %v", familyPrefix, code, gotKeys, keysUnder(familyPrefix, checkoutKeys))
		}
		if _, gotKeys := readStateKeys(t, fixture.apiServer, clusterReader, familyPrefix); !slices.Equal(gotKeys, keysUnder(familyPrefix, checkoutKeys, webKeys, adminKeys)) {
			t.Errorf("cluster scan of %s: keys %v, want all three services' %v", familyPrefix, gotKeys, keysUnder(familyPrefix, checkoutKeys, webKeys, adminKeys))
		}
	}
	for _, otherKey := range append(slices.Clone(webKeys), adminKeys...) {
		if code := readStateKeyCode(fixture.apiServer, paymentsReader, otherKey); code != http.StatusNotFound {
			t.Errorf("payments read of %s: HTTP %d, want 404", otherKey, code)
		}
	}
	for _, checkoutKey := range checkoutKeys {
		if code := readStateKeyCode(fixture.apiServer, paymentsReader, checkoutKey); code != http.StatusOK {
			t.Errorf("payments read of its own %s: HTTP %d, want 200", checkoutKey, code)
		}
	}
	// The owner facts are not rewritten: a rewrite would move the service.
	isNotOwnerKey := func(factKey string) bool { return !strings.HasSuffix(factKey, "/owner") }
	for _, familyPrefix := range serviceFamilyPrefixes {
		otherKeys := slices.DeleteFunc(keysUnder(familyPrefix, webKeys, adminKeys), func(factKey string) bool { return !isNotOwnerKey(factKey) })
		ownKeys := slices.DeleteFunc(keysUnder(familyPrefix, checkoutKeys), func(factKey string) bool { return !isNotOwnerKey(factKey) })
		assertWatchDeliversOnlyCheckout(t, fixture, familyPrefix, otherKeys, ownKeys)
	}
}

// assertWatchDeliversOnlyCheckout watches familyPrefix as the payments
// reader, rewrites otherKeys, then checkout's keys (the last one as the stop
// event), and checks that only checkout's keys arrive.
func assertWatchDeliversOnlyCheckout(t *testing.T, fixture *teamVisibilityServer, familyPrefix string, otherKeys []string, checkoutKeys []string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), ownershipWatchTimeout)
	defer cancel()
	code, events := openWatchStream(t, ctx, fixture.apiServer, paymentsReader, familyPrefix)
	if code != http.StatusOK {
		t.Fatalf("payments watch of %s: HTTP %d", familyPrefix, code)
	}
	for _, otherKey := range otherKeys {
		_, _ = fixture.rawStore.Put(ctx, otherKey, []byte("changed"))
	}
	for _, checkoutKey := range checkoutKeys {
		_, _ = fixture.rawStore.Put(ctx, checkoutKey, []byte("stop"))
	}
	collected, reachedStop := collectUntil(ctx, events, isStopEvent(checkoutKeys[len(checkoutKeys)-1], "stop"))
	for _, event := range collected {
		if slices.Contains(otherKeys, event.Key) {
			t.Errorf("payments watch of %s delivered %s %s", familyPrefix, event.Type, event.Key)
		}
	}
	if !reachedStop {
		t.Errorf("payments watch of %s did not deliver checkout's facts: %v", familyPrefix, eventKeys(collected))
	}
}

// TestTeamReaderSeesInstanceFactsThroughTheirService: spec service-ownership,
// "An owned service's instances are visible to its team". checkout-a1
// (checkout, payments) and web-b2 (web, frontend) have a fact in every
// instance-keyed family. The payments reader's scans give exactly
// checkout-a1's facts, web-b2's single keys answer 404, and its watches of
// observed/instance/ and placement/instance/ deliver only checkout-a1; the
// cluster reader gets both.
func TestTeamReaderSeesInstanceFactsThroughTheirService(t *testing.T) {
	fixture := newTeamVisibilityServer(t)
	checkoutKeys, webKeys := instanceFamilyKeys(checkoutInstanceID), instanceFamilyKeys(webInstanceID)
	for _, familyPrefix := range instanceFamilyPrefixes {
		if code, gotKeys := readStateKeys(t, fixture.apiServer, paymentsReader, familyPrefix); code != http.StatusOK || !slices.Equal(gotKeys, keysUnder(familyPrefix, checkoutKeys)) {
			t.Errorf("payments scan of %s: HTTP %d keys %v, want 200 and exactly checkout-a1's %v", familyPrefix, code, gotKeys, keysUnder(familyPrefix, checkoutKeys))
		}
		_, clusterKeys := readStateKeys(t, fixture.apiServer, clusterReader, familyPrefix)
		for _, wantKey := range keysUnder(familyPrefix, checkoutKeys, webKeys) {
			if !slices.Contains(clusterKeys, wantKey) {
				t.Errorf("cluster scan of %s is missing %s: %v", familyPrefix, wantKey, clusterKeys)
			}
		}
	}
	for _, webKey := range webKeys {
		if code := readStateKeyCode(fixture.apiServer, paymentsReader, webKey); code != http.StatusNotFound {
			t.Errorf("payments read of %s: HTTP %d, want 404", webKey, code)
		}
		if code := readStateKeyCode(fixture.apiServer, clusterReader, webKey); code != http.StatusOK {
			t.Errorf("cluster read of %s: HTTP %d, want 200", webKey, code)
		}
	}
	for _, checkoutKey := range checkoutKeys {
		if code := readStateKeyCode(fixture.apiServer, paymentsReader, checkoutKey); code != http.StatusOK {
			t.Errorf("payments read of %s: HTTP %d, want 200", checkoutKey, code)
		}
	}
	// The mappings are not rewritten: a rewrite would move the instance.
	isMappingKey := func(factKey string) bool { return strings.HasSuffix(factKey, "/service") }
	for _, watchPrefix := range []string{types.ScanObservedInstances, types.ScanPlacements} {
		assertWatchDeliversOnlyCheckout(t, fixture, watchPrefix, slices.DeleteFunc(keysUnder(watchPrefix, webKeys), isMappingKey),
			slices.DeleteFunc(keysUnder(watchPrefix, checkoutKeys), isMappingKey))
	}
}
