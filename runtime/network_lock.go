// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// network_lock.go keeps starts and releases of container networks apart, also between CCattler processes
// (M360 D7). The kernel drops the lock when its process dies.
package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const (
	// networkLockFile is the lock's name in the lock directory.
	networkLockFile = "container-network.lock"

	// networkLockPollInterval is how often a held lock is tried again.
	networkLockPollInterval = 10 * time.Millisecond
)

// lockNetwork takes the machine's network lock, shared for a start and exclusive for a release, waiting until
// the context ends at the latest. The returned function releases it.
func lockNetwork(ctx context.Context, directory string, exclusive bool) (func(), error) {
	return lockMachineFile(ctx, directory, networkLockFile, exclusive)
}

// lockMachineFile takes a lock file of the directory, waiting until the context ends at the latest.
func lockMachineFile(ctx context.Context, directory string, name string, exclusive bool) (func(), error) {
	if directoryError := prepareLockDirectory(directory); directoryError != nil {
		return nil, fmt.Errorf("network lock: %w", directoryError)
	}
	lockPath := filepath.Join(directory, name)
	lockFile, openError := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600) //nolint:gosec // fixed name
	if openError != nil {
		return nil, fmt.Errorf("network lock: %w", openError)
	}
	mode := syscall.LOCK_SH
	if exclusive {
		mode = syscall.LOCK_EX
	}
	for {
		lockError := syscall.Flock(int(lockFile.Fd()), mode|syscall.LOCK_NB)
		if lockError == nil {
			return func() { _ = lockFile.Close() }, nil
		}
		if !errors.Is(lockError, syscall.EWOULDBLOCK) {
			_ = lockFile.Close()
			return nil, fmt.Errorf("network lock %s: %w", lockPath, lockError)
		}
		select {
		case <-ctx.Done():
			_ = lockFile.Close()
			return nil, fmt.Errorf("network lock %s is held: %w", lockPath, ctx.Err())
		case <-time.After(networkLockPollInterval):
		}
	}
}
