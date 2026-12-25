// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// TestDescribeExclusiveVolumeShowsInPlacePacing: describe shows the pace the rollout uses (M358 D4): no extra
// instance for an exclusive volume, the usual surge for a shared one.
func TestDescribeExclusiveVolumeShowsInPlacePacing(t *testing.T) {
	for _, testCase := range []struct {
		name         string // name describes the case.
		accessMode   string // accessMode is the volume's recorded access mode, "" for none.
		wantMaxExtra string // wantMaxExtra is the max_extra describe shows.
	}{{name: "unknown", wantMaxExtra: "0"}, {name: "shared", accessMode: string(types.VolumeAccessShared), wantMaxExtra: "1"}} {
		t.Run(testCase.name, func(t *testing.T) {
			ctx := context.Background()
			factStore := store.NewMemoryStore()
			t.Cleanup(func() { _ = factStore.Close() })
			serviceFacts := map[string]string{
				types.KeyDesiredService("db"):               "",
				types.KeyDesiredServiceImage("db"):          "postgres:17",
				types.KeyDesiredServiceInstances("db"):      "1",
				types.KeyDesiredServiceVolume("db", "data"): "/data",
			}
			if testCase.accessMode != "" {
				serviceFacts[types.KeyObservedVolumeAccess("data")] = testCase.accessMode
			}
			for factKey, factValue := range serviceFacts {
				if _, putError := factStore.Put(ctx, factKey, []byte(factValue)); putError != nil {
					t.Fatal(putError)
				}
			}
			serviceDescribe, describeError := buildServiceDescribe(ctx, factStore, nil, "db")
			if describeError != nil {
				t.Fatal(describeError)
			}
			if got := serviceDescribe.UpdateStrategy.MaxExtra; got != testCase.wantMaxExtra {
				t.Errorf("max_extra = %s, want %s", got, testCase.wantMaxExtra)
			}
		})
	}
}
