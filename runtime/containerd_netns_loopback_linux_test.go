//go:build linux

// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// The loopback interface of a new network namespace (M384, spec container-network). The tests run as an
// unprivileged user with namespaces of their own.

package runtime

import (
	"context"
	"os"
	goruntime "runtime"
	"strings"
	"testing"
	"unsafe"

	"github.com/boyadzhievb/ccattler/runtime/egresstest"
	"golang.org/x/sys/unix"
)

// loopbackProbe uses what these tests need of a private network: a mount, nsenter and the loopback interface.
const loopbackProbe = "mount -t tmpfs none /mnt && nsenter --version && ip link show lo"

// The places in the data a seccomp filter reads.
const (
	seccompSystemCallOffset     = 0  // seccompSystemCallOffset is the number of the system call.
	seccompSecondArgumentOffset = 24 // seccompSecondArgumentOffset is the low half of the second argument.
)

// TestNewNamespaceHasLoopbackUp: spec container-network, "A new namespace". The loopback interface is up and
// has its address as soon as the namespace exists, before anything runs there.
func TestNewNamespaceHasLoopbackUp(t *testing.T) {
	if !egresstest.RunInPrivateNetwork(t, loopbackProbe) {
		return
	}
	path := t.TempDir() + "/namespace"
	mustSucceed(t, createNetworkNamespace(path))
	defer func() { _ = deleteNetworkNamespace(path) }()

	link := egresstest.Run(t, "nsenter --net="+path+" ip -o link show dev lo")
	if !strings.Contains(link, "LOOPBACK,UP") {
		t.Errorf("the loopback interface of a new namespace is not up: %s", link)
	}
	addresses := egresstest.Run(t, "nsenter --net="+path+" ip -o addr show dev lo")
	if !strings.Contains(addresses, "inet 127.0.0.1/8 ") {
		t.Errorf("the loopback interface of a new namespace has no 127.0.0.1: %q", addresses)
	}
}

// refuseInterfaceFlagChanges makes every attempt of this process and its children to set the flags of an
// interface fail with "operation not permitted", as a machine that refuses to set up loopback would.
func refuseInterfaceFlagChanges(t *testing.T) {
	t.Helper()
	filter := []unix.SockFilter{
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: seccompSystemCallOffset},
		{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, Jf: 3, K: uint32(unix.SYS_IOCTL)},
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: seccompSecondArgumentOffset},
		{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, Jf: 1, K: unix.SIOCSIFFLAGS},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM)},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW},
	}
	program := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]} //nolint:gosec // six instructions
	goruntime.LockOSThread()                                                // the two calls below must come from one thread
	defer goruntime.UnlockOSThread()
	mustSucceed(t, unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0))
	_, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, unix.SECCOMP_FILTER_FLAG_TSYNC,
		uintptr(unsafe.Pointer(&program))) //nolint:gosec // the kernel reads the filter during the call
	if errno != 0 {
		t.Fatalf("install the system call filter: %v", errno)
	}
}

// TestLoopbackFailureFailsTheStart: spec container-network, "Loopback cannot be set up". The start fails with
// a reason that names the loopback interface, and no namespace is left, mounted or as a file.
func TestLoopbackFailureFailsTheStart(t *testing.T) {
	if !egresstest.RunInPrivateNetwork(t, loopbackProbe) {
		return
	}
	machine := newFakeMachine(t)
	containerdRuntime := machine.newRuntime()
	containerdRuntime.host.createNamespace = createNetworkNamespace
	path := containerdRuntime.namespacePath("web-a")
	refuseInterfaceFlagChanges(t)

	startError := containerdRuntime.Start(context.Background(), networkTestSpec("web-a"))

	if startError == nil || !strings.Contains(startError.Error(), "loopback interface") {
		t.Errorf("start: %v, want a failure that names the loopback interface", startError)
	}
	if _, statError := os.Stat(path); !os.IsNotExist(statError) {
		t.Errorf("the namespace file %s is left: %v", path, statError)
	}
	mounts, readError := os.ReadFile("/proc/self/mountinfo")
	mustSucceed(t, readError)
	if strings.Contains(string(mounts), path) {
		t.Errorf("a namespace is still mounted at %s", path)
	}
}
