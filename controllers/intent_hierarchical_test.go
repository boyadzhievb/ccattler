// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"context"
	"testing"

	"github.com/boyadzhievb/ccattler/types"
)

// reconcileIntentChanges runs the intent resolver once over the given facts
// and returns the proposed values by key.
func reconcileIntentChanges(t *testing.T, facts ...struct{ k, v string }) map[string]string {
	t.Helper()
	changes, reconcileError := NewIntentResolverController().Reconcile(context.Background(), buildFacts(facts...))
	if reconcileError != nil {
		t.Fatal(reconcileError)
	}
	changedValues := make(map[string]string)
	for _, change := range changes {
		changedValues[change.Key] = string(change.Value)
	}
	return changedValues
}

// TestIntentResolverHierarchicalServiceCounts: spec service-scaling,
// "Count of payments/checkout reaches the effective count" and "Flat and
// hierarchical services side by side" (M230, M217 regression).
func TestIntentResolverHierarchicalServiceCounts(t *testing.T) {
	changedValues := reconcileIntentChanges(t,
		kv(types.KeyDesiredService("payments/checkout"), ""),
		kv(types.KeyDesiredServiceImage("payments/checkout"), "nginx:1.28"),
		kv(types.KeyIntentUserServiceInstances("payments/checkout"), "3"),
		kv(types.KeyDesiredService("payments"), ""),
		kv(types.KeyDesiredServiceImage("payments"), "nginx:1.28"),
		kv(types.KeyIntentUserServiceInstances("payments"), "2"),
	)
	if checkoutCount := changedValues[types.KeyEffectiveServiceInstances("payments/checkout")]; checkoutCount != "3" {
		t.Errorf("payments/checkout effective instances %q, want \"3\" (changes %v)", checkoutCount, changedValues)
	}
	if paymentsCount := changedValues[types.KeyEffectiveServiceInstances("payments")]; paymentsCount != "2" {
		t.Errorf("payments effective instances %q, want \"2\" (changes %v)", paymentsCount, changedValues)
	}
}

// TestIntentResolverMarkerMustBeEmptyValued: spec service-naming, "A field
// fact is not a declaration". web's image fact sits where a web/image marker
// would be; it must not declare web/image, and web keeps its count. The
// declaration check is asserted directly as well as through Reconcile.
func TestIntentResolverMarkerMustBeEmptyValued(t *testing.T) {
	collidingFacts := []struct{ k, v string }{
		kv(types.KeyDesiredService("web"), ""),
		kv(types.KeyDesiredServiceImage("web"), "nginx:1.28"),
		kv(types.KeyIntentUserServiceInstances("web"), "2"),
		kv(types.KeyIntentUserServiceInstances("web/image"), "5"),
	}
	changedValues := reconcileIntentChanges(t, collidingFacts...)
	if webCount := changedValues[types.KeyEffectiveServiceInstances("web")]; webCount != "2" {
		t.Errorf("web effective instances %q, want \"2\" (changes %v)", webCount, changedValues)
	}
	if strayCount, written := changedValues[types.KeyEffectiveServiceInstances("web/image")]; written && strayCount != "0" {
		t.Errorf("web/image got effective instances %q from web's image fact; want none or 0", strayCount)
	}
	declaredCounts := keepDeclaredServices(map[string]int{"web": 2, "web/image": 5},
		collectDeclaredServiceKeys(buildFacts(collidingFacts...)))
	if _, declared := declaredCounts["web/image"]; declared {
		t.Errorf("web's image fact %s = \"nginx:1.28\" declared service web/image (declared %v)",
			types.KeyDesiredServiceImage("web"), declaredCounts)
	}
	if declaredCounts["web"] != 2 {
		t.Errorf("web not declared by its empty marker (declared %v)", declaredCounts)
	}
}
