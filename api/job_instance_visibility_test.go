// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/types"
)

// TestJobInstanceNamedLikeAServiceIsHiddenFromTeams: spec service-ownership,
// "A job named like a service is not that service's instance". checkout-j1
// is the instance of a job named checkout: its mapping says checkout and it
// has a job marker. The payments reader gets none of its facts from state,
// watch or status, and still gets checkout-a1.
func TestJobInstanceNamedLikeAServiceIsHiddenFromTeams(t *testing.T) {
	fixture := newTeamVisibilityServer(t)
	jobKeys := append(instanceFamilyKeys(jobInstanceID), types.KeyDerivedJobInstanceOwner(jobInstanceID))
	for _, jobKey := range jobKeys {
		if code := readStateKeyCode(fixture.apiServer, paymentsReader, jobKey); code != http.StatusNotFound {
			t.Errorf("payments read of the job instance's %s: HTTP %d, want 404", jobKey, code)
		}
	}
	for _, familyPrefix := range instanceFamilyPrefixes {
		_, gotKeys := readStateKeys(t, fixture.apiServer, paymentsReader, familyPrefix)
		for _, gotKey := range gotKeys {
			if slices.Contains(jobKeys, gotKey) {
				t.Errorf("payments scan of %s returned the job instance's %s", familyPrefix, gotKey)
			}
		}
		if len(keysUnder(familyPrefix, instanceFamilyKeys(checkoutInstanceID))) > 0 && !slices.Contains(gotKeys, keysUnder(familyPrefix, instanceFamilyKeys(checkoutInstanceID))[0]) {
			t.Errorf("payments scan of %s lost checkout-a1: %v", familyPrefix, gotKeys)
		}
	}
	// The job's mapping is not rewritten: the job must stay named checkout.
	rewrittenJobKeys := slices.DeleteFunc(keysUnder(types.ScanObservedInstances, jobKeys), func(jobKey string) bool {
		return jobKey == types.KeyObservedInstanceService(jobInstanceID)
	})
	assertWatchDeliversOnlyCheckout(t, fixture, types.ScanObservedInstances, rewrittenJobKeys, []string{types.KeyObservedInstanceState(checkoutInstanceID)})

	statusBody := serveAsUser(fixture.apiServer, paymentsReader, http.MethodGet, "/api/status", "").Body.String()
	if containsJSONString(statusBody, jobInstanceID) {
		t.Errorf("payments status lists the job instance %s: %s", jobInstanceID, statusBody)
	}
	if !containsJSONString(statusBody, checkoutInstanceID) {
		t.Errorf("payments status lost checkout-a1: %s", statusBody)
	}
}

// containsJSONString reports whether body holds value as a JSON string.
func containsJSONString(body string, value string) bool {
	return strings.Contains(body, `"`+value+`"`)
}
