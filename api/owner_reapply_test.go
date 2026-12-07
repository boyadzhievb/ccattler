// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/tenant"
	"github.com/boyadzhievb/ccattler/types"
)

// reapplyQuotaInstances is payments' instance quota in the re-apply test.
const reapplyQuotaInstances = 10

// TestReapplyWithoutOwnerRemovesStoredOwner: spec service-ownership, "Owner
// removed on re-apply". checkout is stored with owner payments and 4 running
// instances; a configuration without owner and with 50 instances deletes the
// owner fact on both apply paths, so checkout is platform-owned everywhere and
// payments' usage no longer counts it.
func TestReapplyWithoutOwnerRemovesStoredOwner(t *testing.T) {
	ctx := context.Background()
	for applyPath, testServer := range newApplyLimitTestServers(t) {
		factStore := testServer.factStore
		_, _ = factStore.Put(ctx, types.KeyDesiredTenant("payments"), []byte(""))
		_, _ = factStore.Put(ctx, types.KeyDesiredTenantQuotaInstances("payments"), []byte(strconv.Itoa(reapplyQuotaInstances)))
		ownedConfiguration := "service checkout {\n  image nginx:1.28\n  instances 4\n  owner payments\n}\n"
		if statusCode, body := applyAsUser(testServer.apiServer, "admin", ownedConfiguration, 0); statusCode != http.StatusOK {
			t.Fatalf("%s: first apply: HTTP %d %s", applyPath, statusCode, body)
		}
		for instanceIndex := range 4 {
			instanceID := "checkout-" + strconv.Itoa(instanceIndex)
			_, _ = factStore.Put(ctx, types.KeyObservedInstanceService(instanceID), []byte("checkout"))
			_, _ = factStore.Put(ctx, types.KeyObservedInstanceState(instanceID), []byte(types.InstanceRunning))
		}
		registry := tenant.NewTenantRegistry(factStore)
		admission := tenant.NewQuotaAdmission(factStore, registry)
		if before, _ := admission.CheckInstanceAdmission(ctx, "payments", 1); before == nil || before.Usage != 4 {
			t.Fatalf("%s: payments' usage before the re-apply %+v, want 4", applyPath, before)
		}

		platformConfiguration := "service checkout {\n  image nginx:1.28\n  instances 50\n}\n"
		if statusCode, body := applyAsUser(testServer.apiServer, "admin", platformConfiguration, 0); statusCode != http.StatusOK {
			t.Fatalf("%s: re-apply without owner: HTTP %d %s, want 200 (platform-owned, no tenant quota)", applyPath, statusCode, body)
		}
		if ownerFact, getError := factStore.Get(ctx, types.KeyDesiredServiceOwner("checkout")); !errors.Is(getError, store.ErrKeyNotFound) {
			t.Errorf("%s: re-apply without owner kept the owner fact %v (error %v)", applyPath, ownerFact, getError)
		}
		if ownerTenant, resolveError := registry.ResolveTenantForService(ctx, "checkout"); ownerTenant != "" || resolveError != nil {
			t.Errorf("%s: checkout resolves to %q (error %v), want platform-owned", applyPath, ownerTenant, resolveError)
		}
		if after, afterError := admission.CheckInstanceAdmission(ctx, "payments", 1); afterError != nil || after.Usage != 0 {
			t.Errorf("%s: payments' usage after the re-apply %+v (error %v), want 0", applyPath, after, afterError)
		}
	}
}
