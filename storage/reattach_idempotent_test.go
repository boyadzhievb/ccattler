// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package storage

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

const (
	// reattachVolumeName is the volume the re-attach guard tests create.
	reattachVolumeName = "data"

	// reattachNodeID is the node that attaches the volume twice.
	reattachNodeID = "node-1"

	// reattachMarkerContent is the data written between the two attaches.
	reattachMarkerContent = "kept across a repeated attach"
)

// assertRepeatedAttachKeepsData creates and attaches the volume twice for the
// same node with a file written in between: same path, no error, file kept.
// M316 2.5 repeats the attach of an interrupted exclusive attach and relies on this.
func assertRepeatedAttachKeepsData(t *testing.T, storageProvider StorageProvider) {
	t.Helper()
	ctx := context.Background()
	if createError := storageProvider.CreateVolume(ctx, reattachVolumeName, 0); createError != nil {
		t.Fatal(createError)
	}
	firstPath, firstError := storageProvider.AttachVolume(ctx, reattachVolumeName, reattachNodeID)
	if firstError != nil {
		t.Fatal(firstError)
	}
	markerPath := filepath.Join(firstPath, "marker.txt")
	if writeError := os.WriteFile(markerPath, []byte(reattachMarkerContent), 0600); writeError != nil {
		t.Fatal(writeError)
	}

	if createError := storageProvider.CreateVolume(ctx, reattachVolumeName, 0); createError != nil {
		t.Fatalf("second CreateVolume: %v", createError)
	}
	secondPath, secondError := storageProvider.AttachVolume(ctx, reattachVolumeName, reattachNodeID)

	if secondError != nil || secondPath != firstPath {
		t.Errorf("second AttachVolume = %q, %v, want %q and no error", secondPath, secondError, firstPath)
	}
	if marker, readError := os.ReadFile(markerPath); /* #nosec G304 -- test temp path */ readError != nil || string(marker) != reattachMarkerContent {
		t.Errorf("marker file after the second attach = %q, %v, want %q", marker, readError, reattachMarkerContent)
	}
}

// TestLocalPathProviderRepeatedAttachKeepsData: the local-path provider is idempotent for the same node and still refuses another node.
func TestLocalPathProviderRepeatedAttachKeepsData(t *testing.T) {
	localProvider, providerError := NewLocalPathStorageProvider(t.TempDir())
	if providerError != nil {
		t.Fatal(providerError)
	}

	assertRepeatedAttachKeepsData(t, localProvider)

	if _, otherNodeError := localProvider.AttachVolume(context.Background(), reattachVolumeName, "node-2"); otherNodeError == nil {
		t.Error("attach from another node succeeded, want an error (exclusive volume)")
	}
}

// TestNFSProviderRepeatedAttachKeepsData: the NFS provider is idempotent for the same node.
func TestNFSProviderRepeatedAttachKeepsData(t *testing.T) {
	nfsProvider, providerError := NewNFSStorageProvider(t.TempDir())
	if providerError != nil {
		t.Fatal(providerError)
	}

	assertRepeatedAttachKeepsData(t, nfsProvider)
}
