// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"slices"
	"testing"

	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// TestTeamStatusListsOnlyOwnedServicesSecrets: spec service-ownership, "A team
// reader sees only its own services' secrets" (design D6). pay-db is granted
// to checkout (payments), front-key to web (frontend), ops-token to the
// platform-owned admin, and unused to nobody. The payments reader's list is
// exactly pay-db granted to checkout; the cluster reader gets all four.
func TestTeamStatusListsOnlyOwnedServicesSecrets(t *testing.T) {
	ctx := context.Background()
	memoryStore := store.NewMemoryStore()
	defer memoryStore.Close()
	seedFacts := map[string]string{
		types.KeyDesiredService("checkout"):                 "",
		types.KeyDesiredServiceOwner("checkout"):            "payments",
		types.KeyDesiredService("web"):                      "",
		types.KeyDesiredServiceOwner("web"):                 "frontend",
		types.KeyDesiredService("admin"):                    "",
		types.KeyDesiredServiceSecret("checkout", "pay-db"): "",
		types.KeyDesiredServiceSecret("web", "front-key"):   "",
		types.KeyDesiredServiceSecret("admin", "ops-token"): "",
		types.KeyDesiredServiceSecret("web", "pay-db"):      "",
	}
	for _, secretName := range []string{"pay-db", "front-key", "ops-token", "unused"} {
		seedFacts[security.SecretStorePrefix+secretName] = "sealed"
	}
	for factKey, factValue := range seedFacts {
		if _, putError := memoryStore.Put(ctx, factKey, []byte(factValue)); putError != nil {
			t.Fatal(putError)
		}
	}

	paymentsStatus, buildError := buildStatusFromStore(ctx, memoryStore, memoryStore, &workloadVisibility{teams: []string{"payments"}}, false)
	if buildError != nil {
		t.Fatal(buildError)
	}
	if len(paymentsStatus.Secrets) != 1 || paymentsStatus.Secrets[0].Name != "pay-db" ||
		!slices.Equal(paymentsStatus.Secrets[0].GrantedTo, []string{"checkout"}) {
		t.Errorf("payments secrets %+v, want exactly pay-db granted to [checkout]", paymentsStatus.Secrets)
	}

	clusterStatus, buildError := buildStatusFromStore(ctx, memoryStore, memoryStore, nil, false)
	if buildError != nil {
		t.Fatal(buildError)
	}
	var clusterSecretNames []string
	for _, secretEntry := range clusterStatus.Secrets {
		clusterSecretNames = append(clusterSecretNames, secretEntry.Name)
	}
	if !slices.Equal(clusterSecretNames, []string{"front-key", "ops-token", "pay-db", "unused"}) {
		t.Errorf("cluster secrets %v, want all four", clusterSecretNames)
	}
}
