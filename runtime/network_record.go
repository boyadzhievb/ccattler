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

	"github.com/boyadzhievb/ccattler/types"
)

// networkRecordSuffix ends a record's file name, after the instance ID.
const networkRecordSuffix = ".json"

// networkRecord is the content of one record.
type networkRecord struct {
	InstanceID    string    `json:"instance_id"`    // InstanceID is the owner, also the file's name.
	Network       string    `json:"network"`        // Network is the CNI network's name.
	NamespacePath string    `json:"namespace_path"` // NamespacePath is where its network namespace is.
	Written       time.Time `json:"written"`        // Written is when the record was made.
	recordedAddress
}

// recordedAddress is the address part of a record (D12).
type recordedAddress struct {
	Address         string `json:"address,omitempty"`          // Address is the instance's, kept while it is placed here.
	AddressRange    string `json:"address_range,omitempty"`    // AddressRange is the node's range it came from.
	PreviousAddress string `json:"previous_address,omitempty"` // PreviousAddress is the one a changed range ended.
	ReaddressReason string `json:"readdress_reason,omitempty"` // ReaddressReason says why it ended.
	NeverRan        bool   `json:"never_ran,omitempty"`        // NeverRan proves that no container ever had Address (D16).
	HardwareAddress string `json:"hardware_address,omitempty"` // HardwareAddress is the MAC that goes with Address.
}

// recordPath is the record file of the instance.
func (containerdRuntime *ContainerdRuntime) recordPath(instanceID string) string {
	return filepath.Join(containerdRuntime.host.recordDirectory, instanceID+networkRecordSuffix)
}

// damagedRecordError is a record that exists and cannot be understood: it is kept, never replaced.
type damagedRecordError struct {
	path string // path is the record's file.
}

// Error names the file.
func (damaged *damagedRecordError) Error() string {
	return "the network record " + damaged.path + " cannot be understood; it is kept"
}

// leftover describes the record for the report.
func (damaged *damagedRecordError) leftover(instanceID string) types.NetworkLeftover {
	return types.NetworkLeftover{Name: instanceID, Path: damaged.path, Reason: "the network record cannot be understood"}
}

// readRecord returns the instance's record; false only when there is no file. A file that cannot be read is an
// error, one that is damaged or names something else a damagedRecordError.
func (containerdRuntime *ContainerdRuntime) readRecord(instanceID string) (networkRecord, bool, error) {
	var record networkRecord
	path := containerdRuntime.recordPath(instanceID)
	content, readError := os.ReadFile(path) // #nosec G304 — the record directory and a validated ID
	if errors.Is(readError, fs.ErrNotExist) {
		return record, false, nil
	}
	if readError != nil {
		return record, false, fmt.Errorf("read the network record: %w", readError)
	}
	if json.Unmarshal(content, &record) != nil || record.InstanceID != instanceID ||
		record.Network != containerdRuntime.networkName || !containerdRuntime.isNamespaceOf(record.NamespacePath, instanceID) {
		return networkRecord{}, false, &damagedRecordError{path: path}
	}
	return record, true, nil
}

// writeNetworkRecord writes the instance's record durably, in a directory that only this user can write, itself
// synced. Without an address it keeps what the record has.
func (containerdRuntime *ContainerdRuntime) writeNetworkRecord(instanceID string, addressing recordedAddress) error {
	directory := containerdRuntime.host.recordDirectory
	if directoryError := prepareLockDirectory(directory); directoryError != nil {
		return fmt.Errorf("network record: %w", directoryError)
	}
	earlier, valid, readError := containerdRuntime.readRecord(instanceID)
	if readError != nil {
		return readError
	}
	if valid && addressing.Address == "" {
		addressing = earlier.recordedAddress
	}
	content, encodeError := json.Marshal(networkRecord{InstanceID: instanceID, Network: containerdRuntime.networkName,
		NamespacePath: containerdRuntime.namespacePath(instanceID), Written: containerdRuntime.host.now().UTC(), recordedAddress: addressing})
	if encodeError != nil {
		return fmt.Errorf("network record of %s: %w", instanceID, encodeError)
	}
	if writeError := writeFileDurably(containerdRuntime.recordPath(instanceID), content); writeError != nil {
		return fmt.Errorf("network record of %s: %w", instanceID, writeError)
	}
	return nil
}

// withdrawNeverRan removes the proof that no container had the address, durably. The caller starts no task
// when it fails.
func (containerdRuntime *ContainerdRuntime) withdrawNeverRan(instanceID string) error {
	record, recorded, readError := containerdRuntime.readRecord(instanceID)
	if readError != nil || !recorded || !record.NeverRan {
		return readError
	}
	addressing := record.recordedAddress
	addressing.NeverRan = false
	return containerdRuntime.writeNetworkRecord(instanceID, addressing)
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
	return errors.Join(syncPath(filepath.Dir(path)), syncPath(filepath.Dir(filepath.Dir(path))))
}

// createFileDurably creates the file with the content unless it exists, so that it has reached the disk.
func createFileDurably(path string, content []byte) error {
	if directoryError := os.MkdirAll(filepath.Dir(path), 0o750); directoryError != nil {
		return directoryError
	}
	file, createError := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) // #nosec G304 — an address file
	if errors.Is(createError, fs.ErrExist) {
		return nil
	}
	if createError != nil {
		return createError
	}
	_, writeError := file.Write(content)
	return errors.Join(writeError, file.Sync(), file.Close(), syncPath(filepath.Dir(path)))
}

// syncPath makes a file, or a directory's entries, reach the disk.
func syncPath(path string) error {
	handle, openError := os.Open(path) // #nosec G304 — the record and reservation directories and files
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
