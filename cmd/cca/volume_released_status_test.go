// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// plantStatusVolume stores the keys of one exclusive volume record, as a release leaves them.
func plantStatusVolume(t *testing.T, factStore store.StateStore, volumeName string, state types.VolumeState, nodeID string, instanceID string) {
	t.Helper()
	values := map[string]string{
		types.KeyObservedVolume(volumeName):          "",
		types.KeyObservedVolumeSize(volumeName):      "1Gi",
		types.KeyObservedVolumeState(volumeName):     string(state),
		types.KeyObservedVolumeNode(volumeName):      nodeID,
		types.KeyObservedVolumeMountPath(volumeName): "/mnt/volumes/" + volumeName,
	}
	if instanceID != "" {
		values[types.KeyObservedVolumeInstance(volumeName)] = instanceID
	}
	for key, value := range values {
		if _, putError := factStore.Put(context.Background(), key, []byte(value)); putError != nil {
			t.Fatal(putError)
		}
	}
}

// TestVolumeStatusShowsReleasedAndDetachingVolumes: spec volume-attachment, "A released volume is shown with
// its node and without an instance". A volume available on node-1 with no instance, and one detaching on
// node-1 naming instance aaa, render as text and as JSON.
func TestVolumeStatusShowsReleasedAndDetachingVolumes(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	plantStatusVolume(t, factStore, "released", types.VolumeAvailable, "node-1", "")
	plantStatusVolume(t, factStore, "releasing", types.VolumeDetaching, "node-1", "aaa")

	textOutput := buildStatusTextOutput(context.Background(), factStore)

	lineOf := func(volumeName string) string {
		for _, line := range strings.Split(textOutput, "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), volumeName+" ") {
				return line
			}
		}
		t.Fatalf("no line for volume %s in:\n%s", volumeName, textOutput)
		return ""
	}
	for volumeName, wanted := range map[string][]string{
		"released":  {"state=available", "node=node-1", "instance=-"},
		"releasing": {"state=detaching", "node=node-1", "instance=aaa"},
	} {
		for _, wantedField := range wanted {
			if line := lineOf(volumeName); !strings.Contains(line, wantedField) {
				t.Errorf("the line of %s is %q, want it to contain %q", volumeName, line, wantedField)
			}
		}
	}
	jsonOutput, marshalError := json.Marshal(collectVolumeStatusEntries(context.Background(), factStore))
	if marshalError != nil {
		t.Fatal(marshalError)
	}
	var entries []map[string]any
	if unmarshalError := json.Unmarshal(jsonOutput, &entries); unmarshalError != nil {
		t.Fatal(unmarshalError)
	}
	for _, entry := range entries {
		if entry["name"] == "released" && entry["instance"] != nil && entry["instance"] != "" {
			t.Errorf("the JSON entry of the released volume has instance %v, want it empty or missing", entry["instance"])
		}
	}
}
