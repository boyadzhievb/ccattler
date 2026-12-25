// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// container_owner.go gives the nerdctl runtime the node's owner ID, which labels its containers, and the lock
// that keeps a second process with the same ID from acting on them (M358).
package runtime

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
)

// containerLabelOwner is the label carrying the owner ID of a nerdctl container.
const containerLabelOwner = "ccattler.agent.owner"

// rootLockDirectory holds the owner lock files of agents that run as root.
const rootLockDirectory = "/run/ccattler"

// ownerIDPattern is the form of an owner ID: 128 bits in hex.
var ownerIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// ErrContainerOwnerHeld means that another process already manages the containers of this owner ID.
var ErrContainerOwnerHeld = errors.New("another process already manages this node's containers")

// ownerLockDirectory is where the owner's lock file is: /run/ccattler for root, else the user's runtime
// directory or the temporary directory.
func ownerLockDirectory() string {
	if os.Geteuid() == 0 {
		return rootLockDirectory
	}
	if runtimeDirectory := os.Getenv("XDG_RUNTIME_DIR"); runtimeDirectory != "" {
		return runtimeDirectory
	}
	return os.TempDir()
}

// lockOwner takes the owner's lock file, which is held until the file is closed or the process ends.
func lockOwner(ownerID string) (*os.File, error) {
	directory := ownerLockDirectory()
	if makeError := os.MkdirAll(directory, 0o700); makeError != nil {
		return nil, fmt.Errorf("container owner lock: %w", makeError)
	}
	lockPath := filepath.Join(directory, "ccattler-container-owner-"+ownerID+".lock")
	lockFile, openError := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600) //nolint:gosec // the ID is hex
	if openError != nil {
		return nil, fmt.Errorf("container owner lock: %w", openError)
	}
	lockError := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if lockError == nil {
		return lockFile, nil
	}
	_ = lockFile.Close()
	if errors.Is(lockError, syscall.EWOULDBLOCK) {
		return nil, fmt.Errorf("%w (lock %s is held)", ErrContainerOwnerHeld, lockPath)
	}
	return nil, fmt.Errorf("container owner lock %s: %w", lockPath, lockError)
}

// ClaimOwner sets the ID whose containers this runtime manages and locks it for the process. Until then
// nothing is recovered or started.
func (containerRuntime *ContainerRuntime) ClaimOwner(ownerID string) error {
	if !ownerIDPattern.MatchString(ownerID) {
		return fmt.Errorf("container owner ID %q is not 32 hex digits", ownerID)
	}
	containerRuntime.mutex.Lock()
	defer containerRuntime.mutex.Unlock()
	if containerRuntime.ownerID != "" {
		return nil
	}
	lockFile, lockError := lockOwner(ownerID)
	if lockError != nil {
		return lockError
	}
	containerRuntime.ownerID, containerRuntime.ownerLock = ownerID, lockFile
	return nil
}

// claimedOwner returns the owner ID, "" while none is claimed.
func (containerRuntime *ContainerRuntime) claimedOwner() string {
	containerRuntime.mutex.Lock()
	defer containerRuntime.mutex.Unlock()
	return containerRuntime.ownerID
}

// Close releases the owner lock; the runtime starts and recovers nothing after it.
func (containerRuntime *ContainerRuntime) Close() error {
	containerRuntime.mutex.Lock()
	defer containerRuntime.mutex.Unlock()
	if containerRuntime.ownerLock == nil {
		return nil
	}
	closeError := containerRuntime.ownerLock.Close()
	containerRuntime.ownerID, containerRuntime.ownerLock = "", nil
	return closeError
}
