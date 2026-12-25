// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

//go:build linux

package runtime

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

// processDirectoryRoot lists the processes of the machine.
const processDirectoryRoot = "/proc"

// createNetworkNamespace creates an isolated network namespace at netnsPath
// using unshare + bind-mount.
func createNetworkNamespace(netnsPath string) error {
	if mkdirError := os.MkdirAll(filepath.Dir(netnsPath), 0750); mkdirError != nil {
		return fmt.Errorf("create netns dir: %w", mkdirError)
	}

	netnsFile, createError := os.Create(netnsPath) // #nosec G304 — path is constructed from constant base + sanitized instance ID
	if createError != nil {
		return fmt.Errorf("create netns file: %w", createError)
	}
	_ = netnsFile.Close()

	errChan := make(chan error, 1)
	go func() {
		// LockOSThread without UnlockOSThread — the thread has been moved into
		// a new network namespace and must be terminated, not returned to the pool.
		goruntime.LockOSThread()

		if unshareError := unix.Unshare(unix.CLONE_NEWNET); unshareError != nil {
			errChan <- fmt.Errorf("unshare CLONE_NEWNET: %w", unshareError)
			return
		}

		threadNetnsPath := fmt.Sprintf("/proc/%d/task/%d/ns/net", os.Getpid(), unix.Gettid())
		if mountError := unix.Mount(threadNetnsPath, netnsPath, "", unix.MS_BIND, ""); mountError != nil {
			errChan <- fmt.Errorf("bind mount netns: %w", mountError)
			return
		}
		errChan <- nil
	}()

	if bindError := <-errChan; bindError != nil {
		_ = os.Remove(netnsPath)
		return bindError
	}
	return nil
}

// deleteNetworkNamespace unmounts and removes a named network namespace. One that is not mounted or does not
// exist is no error.
func deleteNetworkNamespace(netnsPath string) error {
	unmountError := unix.Unmount(netnsPath, unix.MNT_DETACH)
	if removeError := os.Remove(netnsPath); removeError != nil && !errors.Is(removeError, fs.ErrNotExist) {
		return fmt.Errorf("remove netns %s: %w (unmount: %v)", netnsPath, removeError, unmountError)
	}
	return nil
}

// namespaceHasProcess reports whether a process lives in the network namespace at netnsPath. A process that
// cannot be read, other than one that has ended, is an error: the answer is unknown (M360 D4).
func namespaceHasProcess(netnsPath string) (bool, error) {
	wanted, wantedError := os.Stat(netnsPath)
	if wantedError != nil {
		return false, fmt.Errorf("read namespace %s: %w", netnsPath, wantedError)
	}
	entries, listError := os.ReadDir(processDirectoryRoot)
	if listError != nil {
		return false, fmt.Errorf("list processes: %w", listError)
	}
	for _, entry := range entries {
		if _, parseError := strconv.Atoi(entry.Name()); parseError != nil {
			continue
		}
		found, statError := os.Stat(filepath.Join(processDirectoryRoot, entry.Name(), "ns", "net"))
		if errors.Is(statError, fs.ErrNotExist) || errors.Is(statError, syscall.ESRCH) {
			continue // the process has ended
		}
		if statError != nil {
			return false, fmt.Errorf("read the namespace of process %s: %w", entry.Name(), statError)
		}
		if os.SameFile(wanted, found) {
			return true, nil
		}
	}
	return false, nil
}
