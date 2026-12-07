// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// seedStoredNameCollision writes what applying web and web/image left in a
// store before M230, in the given order: the later service's facts win the
// shared key desired/service/web/image.
func seedStoredNameCollision(t *testing.T, factStore store.StateStore, invalidServiceFirst bool) {
	t.Helper()
	webFacts := map[string]string{
		types.KeyDesiredService("web"): "", types.KeyDesiredServiceImage("web"): "nginx:1.28",
		types.KeyDesiredServiceInstances("web"): "1",
	}
	invalidServiceFacts := map[string]string{
		types.KeyDesiredService("web/image"): "", types.KeyDesiredServiceImage("web/image"): "evil:1",
		types.KeyDesiredServiceInstances("web/image"): "1",
	}
	writeOrder := []map[string]string{webFacts, invalidServiceFacts}
	if invalidServiceFirst {
		writeOrder = []map[string]string{invalidServiceFacts, webFacts}
	}
	for _, serviceFacts := range writeOrder {
		for factKey, factValue := range serviceFacts {
			if _, putError := factStore.Put(context.Background(), factKey, []byte(factValue)); putError != nil {
				t.Fatal(putError)
			}
		}
	}
}

// TestApplyRefusedOverStoredNameCollision: spec service-naming, "Apply over a
// stored collision". With web/image already stored (either order), applying
// web must be refused naming web/image and the shared key, and change nothing.
func TestApplyRefusedOverStoredNameCollision(t *testing.T) {
	sharedKey := types.KeyDesiredServiceImage("web")
	for _, invalidServiceFirst := range []bool{false, true} {
		for applyPath, testServer := range newApplyLimitTestServers(t) {
			seedStoredNameCollision(t, testServer.factStore, invalidServiceFirst)
			sharedKeyBefore, _ := testServer.factStore.Get(context.Background(), sharedKey)
			statusCode, body := applyAsUser(testServer.apiServer, "admin", serviceConfiguration("web", 2), 0)
			if statusCode != http.StatusBadRequest || !strings.Contains(body, "web/image") || !strings.Contains(body, sharedKey) {
				t.Errorf("%s, web/image first=%v: apply of web: HTTP %d %s, want 400 naming web/image and %s",
					applyPath, invalidServiceFirst, statusCode, body, sharedKey)
			}
			sharedKeyAfter, _ := testServer.factStore.Get(context.Background(), sharedKey)
			webCount, _ := testServer.factStore.Get(context.Background(), types.KeyDesiredServiceInstances("web"))
			if string(sharedKeyAfter.Value) != string(sharedKeyBefore.Value) || string(webCount.Value) != "1" {
				t.Errorf("%s, web/image first=%v: refused apply changed facts (shared key %q → %q, web instances %q)",
					applyPath, invalidServiceFirst, sharedKeyBefore.Value, sharedKeyAfter.Value, webCount.Value)
			}
		}
	}
}

// TestApplyNotRefusedNextToStoredNestedName: spec service-naming, "Apply next
// to a stored nested name". A stored payments/checkout shares no key with
// payments, so applying payments succeeds on both paths and every
// payments/checkout fact keeps its value.
func TestApplyNotRefusedNextToStoredNestedName(t *testing.T) {
	nestedFacts := map[string]string{
		types.KeyDesiredService("payments/checkout"): "", types.KeyDesiredServiceImage("payments/checkout"): "checkout:1",
		types.KeyDesiredServiceInstances("payments/checkout"):         "3",
		types.KeyIntentUserServiceInstances("payments/checkout"):      "3",
		types.KeyDesiredServiceConfigEnv("payments/checkout", "MODE"): "nested",
	}
	for applyPath, testServer := range newApplyLimitTestServers(t) {
		for factKey, factValue := range nestedFacts {
			if _, putError := testServer.factStore.Put(context.Background(), factKey, []byte(factValue)); putError != nil {
				t.Fatal(putError)
			}
		}
		statusCode, body := applyAsUser(testServer.apiServer, "admin", serviceConfiguration("payments", 2), 0)
		if statusCode != http.StatusOK {
			t.Errorf("%s: apply of payments next to a stored payments/checkout: HTTP %d %s, want 200", applyPath, statusCode, body)
		}
		for factKey, factValue := range nestedFacts {
			if storedFact, getError := testServer.factStore.Get(context.Background(), factKey); getError != nil || string(storedFact.Value) != factValue {
				t.Errorf("%s: %s after the apply: %v (error %v), want %q", applyPath, factKey, storedFact, getError, factValue)
			}
		}
	}
}

// TestApplyRefusesServiceNameWithFieldRoot: spec service-naming, "Name with a
// reserved segment" (M230). Applying web next to web/image, or payments/port
// alone, must be refused on both apply paths and write nothing.
func TestApplyRefusesServiceNameWithFieldRoot(t *testing.T) {
	refusedConfigurations := []struct {
		configuration string // configuration text sent to /api/apply
		refusedName   string // the service name the refusal must name
		untouchedKey  string // a key the refused apply must not write
	}{
		{serviceConfiguration("web", 1) + serviceConfiguration("web/image", 1), "web/image", types.KeyDesiredServiceImage("web")},
		{serviceConfiguration("payments/port", 1), "payments/port", types.KeyDesiredService("payments/port")},
	}
	for _, refusedConfiguration := range refusedConfigurations {
		for applyPath, testServer := range newApplyLimitTestServers(t) {
			statusCode, body := applyAsUser(testServer.apiServer, "admin", refusedConfiguration.configuration, 0)
			if statusCode != http.StatusBadRequest || !strings.Contains(body, refusedConfiguration.refusedName) {
				t.Errorf("%s: apply of %s: HTTP %d %s, want 400 naming it",
					applyPath, refusedConfiguration.refusedName, statusCode, body)
			}
			if untouchedFact, _ := testServer.factStore.Get(context.Background(), refusedConfiguration.untouchedKey); untouchedFact != nil {
				t.Errorf("%s: refused apply wrote %s = %q", applyPath, refusedConfiguration.untouchedKey, untouchedFact.Value)
			}
		}
	}
}

// TestScaleRefusesServiceNameWithFieldRoot: spec service-naming, "Scale API".
// Scaling a stored legacy service named web/image is refused with 400 naming
// it with the D3' message (one DNS label, use owner), and writes no count.
func TestScaleRefusesServiceNameWithFieldRoot(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	seedStoredNameCollision(t, factStore, true)
	desiredBefore, intentBefore := storedInstanceCounts(t, factStore, "web/image")
	apiServer, _ := newScaleTestServer(t, factStore)

	response, body := scaleAsUser(apiServer, "scaler", scaleRequestBody("web/image", 2, 0))
	assertScaleAnswer(t, response, body, http.StatusBadRequest, "web/image", "one DNS label", "owner")
	if desiredCount, intentCount := storedInstanceCounts(t, factStore, "web/image"); desiredCount != desiredBefore || intentCount != intentBefore {
		t.Errorf("refused scale changed counts: desired %q → %q, intent %q → %q", desiredBefore, desiredCount, intentBefore, intentCount)
	}
}
