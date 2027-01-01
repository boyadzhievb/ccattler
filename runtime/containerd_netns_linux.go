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

const (
	processDirectoryRoot  = "/proc" // processDirectoryRoot lists the processes of the machine.
	loopbackInterfaceName = "lo"    // loopbackInterfaceName is the loopback interface of every namespace.
)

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
	go createOnLockedThread(netnsPath, errChan)

	if bindError := <-errChan; bindError != nil {
		_ = os.Remove(netnsPath)
		return bindError
	}
	return nil
}

// createOnLockedThread creates the namespace on the thread it locks, never on the main thread: that thread
// cannot end, and /proc shows its namespace as the agent's. On it, the work goes to another goroutine (D13).
func createOnLockedThread(netnsPath string, result chan<- error) {
	goruntime.LockOSThread()
	if unix.Gettid() == os.Getpid() {
		started := make(chan struct{})
		go func() {
			close(started)
			createOnLockedThread(netnsPath, result)
		}()
		<-started // the other goroutine runs on another thread: this one is held here
		goruntime.UnlockOSThread()
		return
	}
	result <- unshareAndMount(netnsPath)
}

// unshareAndMount moves the calling goroutine's thread into a new namespace, sets up its loopback interface
// and mounts it at netnsPath. The caller's goroutine has locked it and must end: the thread ends with it.
func unshareAndMount(netnsPath string) error {
	if unshareError := unix.Unshare(unix.CLONE_NEWNET); unshareError != nil {
		return fmt.Errorf("unshare CLONE_NEWNET: %w", unshareError)
	}
	// Before the mount: no namespace is seen with its loopback down, and a failure leaves none (M384 D1).
	if loopbackError := bringUpLoopback(); loopbackError != nil {
		return fmt.Errorf("set up loopback interface %s: %w", loopbackInterfaceName, loopbackError)
	}
	threadNetnsPath := fmt.Sprintf("/proc/%d/task/%d/ns/net", os.Getpid(), unix.Gettid())
	if mountError := unix.Mount(threadNetnsPath, netnsPath, "", unix.MS_BIND, ""); mountError != nil {
		return fmt.Errorf("bind mount netns: %w", mountError)
	}
	return nil
}

// bringUpLoopback sets the loopback interface of the calling thread's namespace up. The kernel gives it
// 127.0.0.1 and ::1 then.
func bringUpLoopback() error {
	socketDescriptor, socketError := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if socketError != nil {
		return fmt.Errorf("open socket: %w", socketError)
	}
	defer func() { _ = unix.Close(socketDescriptor) }()
	request, requestError := unix.NewIfreq(loopbackInterfaceName)
	if requestError != nil {
		return fmt.Errorf("build request: %w", requestError)
	}
	if readError := unix.IoctlIfreq(socketDescriptor, unix.SIOCGIFFLAGS, request); readError != nil {
		return fmt.Errorf("read flags: %w", readError)
	}
	request.SetUint16(request.Uint16() | unix.IFF_UP)
	if writeError := unix.IoctlIfreq(socketDescriptor, unix.SIOCSIFFLAGS, request); writeError != nil {
		return fmt.Errorf("write flags: %w", writeError)
	}
	return nil
}

// deleteNetworkNamespace unmounts and removes a named network namespace. One that is not mounted or does not
// exist is no error.
func deleteNetworkNamespace(netnsPath string) error {
	unmountError := unix.Unmount(netnsPath, unix.MNT_DETACH)
	if removeError := os.Remove(netnsPath); removeError != nil && !errors.Is(removeError, fs.ErrNotExist) { //nolint:gosec // built from a validated ID
		return fmt.Errorf("remove netns %s: %w (unmount: %v)", netnsPath, removeError, unmountError)
	}
	return nil
}

// namespaceHasProcess reports whether a process lives in the network namespace at netnsPath. A process that
// cannot be read, other than one that has ended, is an error: the answer is unknown (M360 D4).
func namespaceHasProcess(netnsPath string) (bool, error) {
	if _, statError := os.Stat(netnsPath); statError != nil { //nolint:gosec // built from a validated ID
		return false, fmt.Errorf("read namespace %s: %w", netnsPath, statError)
	}
	processes, readError := processesOfNamespace(netnsPath)
	return len(processes) > 0, readError
}

// processesOfNamespace lists the processes that live in the network namespace at netnsPath; none when there is
// no such namespace.
func processesOfNamespace(netnsPath string) ([]int, error) {
	wanted, wantedError := os.Stat(netnsPath) //nolint:gosec // built from a validated ID
	if errors.Is(wantedError, fs.ErrNotExist) {
		return nil, nil
	}
	if wantedError != nil {
		return nil, fmt.Errorf("read namespace %s: %w", netnsPath, wantedError)
	}
	entries, listError := os.ReadDir(processDirectoryRoot)
	if listError != nil {
		return nil, fmt.Errorf("list processes: %w", listError)
	}
	var processes []int
	for _, entry := range entries {
		process, parseError := strconv.Atoi(entry.Name())
		if parseError != nil {
			continue
		}
		found, statError := os.Stat(filepath.Join(processDirectoryRoot, entry.Name(), "ns", "net"))
		if errors.Is(statError, fs.ErrNotExist) || errors.Is(statError, syscall.ESRCH) {
			continue // the process has ended
		}
		if statError != nil {
			return nil, fmt.Errorf("read the namespace of process %s: %w", entry.Name(), statError)
		}
		if os.SameFile(wanted, found) {
			processes = append(processes, process)
		}
	}
	return processes, nil
}
