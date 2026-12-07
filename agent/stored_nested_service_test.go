// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"testing"

	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// TestServiceConfigHashIgnoresStoredNestedService: spec service-naming, "A
// stored nested name is never read as its parent's fields". payments' config
// hash is the same with and without the config, secret, connection and pull
// secret facts of a stored payments/checkout.
func TestServiceConfigHashIgnoresStoredNestedService(t *testing.T) {
	ctx := context.Background()
	parentConfigHash := func(withNestedService bool) string {
		factStore := store.NewMemoryStore()
		defer factStore.Close()
		serviceNames := []string{"payments"}
		if withNestedService {
			serviceNames = append(serviceNames, "payments/checkout")
		}
		for _, serviceName := range serviceNames {
			for factKey, factValue := range map[string]string{
				types.KeyDesiredService(serviceName):                          "",
				types.KeyDesiredServiceConfigEnv(serviceName, "MODE"):         serviceName + "-mode",
				types.KeyDesiredServiceConfigFile(serviceName, "/etc/a.conf"): serviceName + "-file",
				types.KeyDesiredServiceSecret(serviceName, "db-password"):     "/run/secrets/" + serviceName,
				types.KeyDesiredServiceConnection(serviceName, "orders-db"):   "/run/" + serviceName,
				types.KeyDesiredServiceImagePullSecret(serviceName):           serviceName + "-pull",
			} {
				if _, putError := factStore.Put(ctx, factKey, []byte(factValue)); putError != nil {
					t.Fatal(putError)
				}
			}
		}
		nodeAgent := New("node-1", factStore, runtime.NewSimulatorRuntime())
		configHash, hashError := nodeAgent.computeServiceConfigHash(ctx, "payments")
		if hashError != nil {
			t.Fatalf("config hash of payments, nested stored %v: %v", withNestedService, hashError)
		}
		return configHash
	}
	if parentOnly, withNested := parentConfigHash(false), parentConfigHash(true); parentOnly != withNested {
		t.Errorf("payments' config hash with a stored payments/checkout = %s, want %s", withNested, parentOnly)
	}
}
