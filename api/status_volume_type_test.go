// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/boyadzhievb/ccattler/types"
)

// TestNeverAttachedVolumeIsNotCalledExclusiveOnAGuess: without a recorded access mode, /api/status names
// contenders only for a volume whose type says it is exclusive, not for NFS or an unknown type (M358).
func TestNeverAttachedVolumeIsNotCalledExclusiveOnAGuess(t *testing.T) {
	for volumeType, wantContenders := range map[string]int{"nfs": 0, "": 0, "local": 2} {
		t.Run("type="+volumeType, func(t *testing.T) {
			baseURL, factStore, cleanup := newTestServer(t)
			defer cleanup()
			facts := map[string]string{
				types.KeyObservedVolumeState("data"):         string(types.VolumeAvailable),
				types.KeyDesiredServiceVolume("web", "data"): "/data",
			}
			if volumeType != "" {
				facts[types.KeyDesiredVolumeType("data")] = volumeType
				facts[types.KeyObservedVolumeType("data")] = volumeType
			}
			for _, instanceID := range []string{"web-a", "web-b"} {
				facts[types.KeyObservedInstanceService(instanceID)] = "web"
				facts[types.KeyObservedInstanceState(instanceID)] = string(types.InstancePending)
				facts[types.KeyPlacementInstance(instanceID)] = "node-1"
			}
			for key, value := range facts {
				if _, putError := factStore.Put(context.Background(), key, []byte(value)); putError != nil {
					t.Fatal(putError)
				}
			}
			response, requestError := http.Get(baseURL + "/api/status")
			if requestError != nil {
				t.Fatal(requestError)
			}
			defer func() { _ = response.Body.Close() }()
			var status ClusterStatus
			if decodeError := json.NewDecoder(response.Body).Decode(&status); decodeError != nil {
				t.Fatal(decodeError)
			}
			if len(status.Volumes) != 1 || len(status.Volumes[0].Contenders) != wantContenders {
				t.Errorf("volumes %+v, want %d contenders", status.Volumes, wantContenders)
			}
		})
	}
}
