//go:build linux

// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package runtime

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"testing"

	"github.com/boyadzhievb/ccattler/runtime/egresstest"
	"golang.org/x/sys/unix"
)

// mainThreadEnvironment tells a re-executed test binary to create a namespace at the path from its main thread.
const mainThreadEnvironment = "CCATTLER_TEST_NAMESPACE_FROM_MAIN_THREAD"

// init holds the main goroutine on the main thread in the re-executed binary; only init can.
func init() {
	if os.Getenv(mainThreadEnvironment) != "" {
		goruntime.LockOSThread()
	}
}

// TestMain runs the tests, or in the re-executed binary the creation from the main thread.
func TestMain(testRunner *testing.M) {
	if address := os.Getenv(selfDatagramVariable); address != "" {
		sendDatagramsToItself(address)
		os.Exit(0)
	}
	egresstest.ServeRole()
	if path := os.Getenv(mainThreadEnvironment); path != "" {
		if problem := createFromMainThread(path); problem != "" {
			fmt.Println(problem)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(testRunner.Run())
}

// createFromMainThread runs the locked creation on the main thread and returns what is wrong afterwards.
func createFromMainThread(path string) string {
	if unix.Gettid() != os.Getpid() {
		return "not on the main thread"
	}
	before, readError := os.Readlink("/proc/self/ns/net")
	if readError != nil {
		return readError.Error()
	}
	if writeError := os.WriteFile(path, nil, 0o600); writeError != nil { //nolint:gosec // test path
		return writeError.Error()
	}
	result := make(chan error, 1)
	createOnLockedThread(path, result)
	if createError := <-result; createError != nil {
		return createError.Error()
	}
	defer func() { _ = deleteNetworkNamespace(path) }()
	after, readError := os.Readlink("/proc/self/ns/net")
	if readError != nil || after != before {
		return fmt.Sprintf("the main thread is in %s, was in %s (%v)", after, before, readError)
	}
	inUse, processError := namespaceHasProcess(path)
	if processError != nil || inUse {
		return fmt.Sprintf("a process is in the new namespace: %v %v", inUse, processError)
	}
	return ""
}

// TestNamespaceIsNeverCreatedOnMainThread: a creation that runs on the main thread leaves that thread where it
// was, and no process in the new namespace.
func TestNamespaceIsNeverCreatedOnMainThread(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("creating a network namespace needs root")
	}
	executable, executableError := os.Executable()
	if executableError != nil {
		t.Fatal(executableError)
	}
	command := exec.Command(executable) // #nosec G204 — this test binary
	command.Env = append(os.Environ(), mainThreadEnvironment+"="+filepath.Join(t.TempDir(), "namespace"))
	if output, runError := command.CombinedOutput(); runError != nil {
		t.Errorf("%v: %s", runError, output)
	}
}
