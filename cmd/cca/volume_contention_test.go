// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package main_test

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/api"
	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// volumeListOutput runs `cca get volumes` against an API server on factStore.
func volumeListOutput(t *testing.T, factStore store.StateStore) string {
	t.Helper()
	apiServer := api.NewServer(factStore)
	apiServer.SetAuthenticatorChain(security.NewAuthenticatorChain(&bearerNameTestAuthenticator{}))
	apiServer.SetRequirePrincipal(true)
	apiAuthorizer := security.NewAPIAuthorizer()
	apiAuthorizer.Grant("user:operator", security.CapabilityWorkloadRead, security.Scope("cluster"))
	apiServer.SetAPIAuthorizer(apiAuthorizer)
	apiTestServer := httptest.NewServer(apiServer.Handler())
	t.Cleanup(apiTestServer.Close)

	output, errorOutput, exitCode := runCCAWithEnv(t,
		[]string{"CCA_API=" + apiTestServer.URL, "CCA_TOKEN=operator", "HOME=" + t.TempDir()}, "get", "volumes")
	if exitCode != 0 {
		t.Fatalf("get volumes: exit %d: %s", exitCode, errorOutput)
	}
	return output
}

// TestVolumeListNamesContendedExclusiveVolumes: spec persistent-volumes, "Volume wanted by several instances,
// before the agents are upgraded" and the display of a recorded conflict.
func TestVolumeListNamesContendedExclusiveVolumes(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	ctx := context.Background()
	for key, value := range map[string]string{
		types.KeyObservedVolume("data"): "", types.KeyObservedVolumeSize("data"): "1Gi",
		types.KeyObservedVolumeState("data"): string(types.VolumeAttached), types.KeyObservedVolumeNode("data"): "node-1",
		types.KeyObservedVolumeInstance("data"): "aaa", types.KeyDesiredService("db"): "", types.KeyDesiredServiceVolume("db", "data"): "/data",
	} {
		if _, putError := factStore.Put(ctx, key, []byte(value)); putError != nil {
			t.Fatal(putError)
		}
	}
	for _, instanceID := range []string{"aaa", "bbb"} {
		if writeError := types.WriteInstance(ctx, factStore, types.Instance{ID: instanceID, Service: "db", State: types.InstanceRunning}); writeError != nil {
			t.Fatal(writeError)
		}
		if _, writeError := types.WritePlacement(ctx, factStore, types.Placement{InstanceID: instanceID, NodeID: "node-1"}); writeError != nil {
			t.Fatal(writeError)
		}
	}

	contended := volumeListOutput(t, factStore)
	for _, wanted := range []string{"volume data", "aaa, bbb", "only one of them will run"} {
		if !strings.Contains(contended, wanted) {
			t.Errorf("list of a contended volume misses %q:\n%s", wanted, contended)
		}
	}

	conflict := types.VolumeConflict{HostPath: "/mnt/volumes/data", Instances: []string{"aaa", "bbb"}}
	if _, putError := factStore.Put(ctx, types.KeyObservedNodeVolumeConflict("node-1", "data"), conflict.Encode()); putError != nil {
		t.Fatal(putError)
	}
	conflicted := volumeListOutput(t, factStore)
	for _, wanted := range []string{"conflict", "aaa,bbb", "is in conflict between aaa, bbb"} {
		if !strings.Contains(conflicted, wanted) {
			t.Errorf("list of a conflicted volume misses %q:\n%s", wanted, conflicted)
		}
	}
	if strings.Contains(conflicted, "exclusive ") {
		t.Errorf("a conflicted volume is shown as exclusively owned:\n%s", conflicted)
	}
}
