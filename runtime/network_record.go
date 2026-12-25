// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// network_record.go keeps CCattler's durable record of what it creates in the network for one instance, written
// before the resources and removed after them (M360 D1).
package runtime

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// networkRecordSuffix ends a record's file name, after the instance ID.
const networkRecordSuffix = ".json"

// networkRecord is the content of one record.
type networkRecord struct {
	InstanceID    string    `json:"instance_id"`    // InstanceID is the owner, also the file's name.
	Network       string    `json:"network"`        // Network is the CNI network's name.
	NamespacePath string    `json:"namespace_path"` // NamespacePath is where its network namespace is.
	Written       time.Time `json:"written"`        // Written is when the record was made.
}

// recordPath is the record file of the instance.
func (containerdRuntime *ContainerdRuntime) recordPath(instanceID string) string {
	return filepath.Join(containerdRuntime.host.recordDirectory, instanceID+networkRecordSuffix)
}

// writeNetworkRecord writes the instance's record durably: a synced file, renamed into place, in a directory
// that only this user can write, itself synced.
func (containerdRuntime *ContainerdRuntime) writeNetworkRecord(instanceID string) error {
	directory := containerdRuntime.host.recordDirectory
	if directoryError := prepareLockDirectory(directory); directoryError != nil {
		return fmt.Errorf("network record: %w", directoryError)
	}
	content, encodeError := json.Marshal(networkRecord{InstanceID: instanceID, Network: containerdRuntime.networkName,
		NamespacePath: containerdRuntime.namespacePath(instanceID), Written: containerdRuntime.host.now().UTC()})
	if encodeError != nil {
		return fmt.Errorf("network record of %s: %w", instanceID, encodeError)
	}
	if writeError := writeFileDurably(containerdRuntime.recordPath(instanceID), content); writeError != nil {
		return fmt.Errorf("network record of %s: %w", instanceID, writeError)
	}
	return nil
}

// writeFileDurably replaces the file atomically with content that has reached the disk, mode 0600.
func writeFileDurably(path string, content []byte) error {
	temporary, createError := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if createError != nil {
		return createError
	}
	defer func() { _ = os.Remove(temporary.Name()) }() // gone already after the rename
	_, writeError := temporary.Write(content)
	syncError := temporary.Sync()
	closeError := temporary.Close()
	if joined := errors.Join(writeError, syncError, closeError); joined != nil {
		return joined
	}
	if renameError := os.Rename(temporary.Name(), path); renameError != nil {
		return renameError
	}
	// The parent too: the directory itself may be new.
	return errors.Join(syncDirectory(filepath.Dir(path)), syncDirectory(filepath.Dir(filepath.Dir(path))))
}

// syncDirectory makes the directory's entries reach the disk.
func syncDirectory(directory string) error {
	handle, openError := os.Open(directory) // #nosec G304 — the record directory and its parent
	if openError != nil {
		return openError
	}
	return errors.Join(handle.Sync(), handle.Close())
}

// removeFile removes a file that may be gone already.
func removeFile(path string) error {
	if removeError := os.Remove(path); removeError != nil && !errors.Is(removeError, fs.ErrNotExist) {
		return removeError
	}
	return nil
}
