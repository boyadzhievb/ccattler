// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package runtime

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// lockChildDirectory makes a run of TestOwnerLockInAnotherProcess the child: it claims in this directory.
var lockChildDirectory = flag.String("lock-child-directory", "", "claim the owner lock here and report, as a child process")

// lockTestOwner is the owner ID of the lock tests.
var lockTestOwner = strings.Repeat("c", 32)

// TestOwnerLockInAnotherProcess: a second process of the same user with another environment finds the same
// default directory and is kept out by the first one's lock (M358).
func TestOwnerLockInAnotherProcess(t *testing.T) {
	if *lockChildDirectory != "" {
		subject := NewContainerRuntime()
		defaultDirectory := subject.OwnerLockDirectory
		subject.OwnerLockDirectory = *lockChildDirectory
		fmt.Printf("default=%s\nheld=%v\n", defaultDirectory, errors.Is(subject.ClaimOwner(lockTestOwner), ErrContainerOwnerHeld))
		return
	}
	subject := NewContainerRuntime()
	defaultDirectory := subject.OwnerLockDirectory
	subject.OwnerLockDirectory = t.TempDir() + "/locks"
	if claimError := subject.ClaimOwner(lockTestOwner); claimError != nil {
		t.Fatal(claimError)
	}
	defer func() { _ = subject.Close() }()
	child := exec.Command(os.Args[0], "-test.run=^TestOwnerLockInAnotherProcess$", //nolint:gosec // this test binary
		"-lock-child-directory="+subject.OwnerLockDirectory)
	child.Env = []string{"HOME=" + t.TempDir(), "TMPDIR=" + t.TempDir(), "XDG_RUNTIME_DIR=" + t.TempDir()}
	output, runError := child.CombinedOutput()
	if runError != nil {
		t.Fatalf("child: %v: %s", runError, output)
	}
	if !strings.Contains(string(output), "held=true") {
		t.Errorf("the second process was not kept out: %s", output)
	}
	if !strings.Contains(string(output), "default="+defaultDirectory+"\n") {
		t.Errorf("the default directory depends on the environment: %q here, child says %s", defaultDirectory, output)
	}
	want := rootLockDirectory
	if os.Geteuid() != 0 {
		account, lookupError := user.LookupId(strconv.Itoa(os.Geteuid()))
		if lookupError != nil {
			t.Fatal(lookupError)
		}
		want = filepath.Join(account.HomeDir, ".ccattler", "locks")
	}
	if defaultDirectory != want {
		t.Errorf("default directory %q, want %q", defaultDirectory, want)
	}
}

// TestOwnerLockDirectoryIsChecked: a symlink, a directory others can write or another user's directory is
// refused; a new one is created closed (M358).
func TestOwnerLockDirectoryIsChecked(t *testing.T) {
	base := t.TempDir()
	open := filepath.Join(base, "open")
	link := filepath.Join(base, "link")
	for _, setupError := range []error{os.Mkdir(open, 0o700), os.Chmod(open, 0o770), os.Symlink(base, link)} { //nolint:gosec // on purpose
		if setupError != nil {
			t.Fatal(setupError)
		}
	}
	refused := []string{open, link, ""}
	if os.Geteuid() != 0 {
		refused = append(refused, "/") // root's directory
	}
	for _, directory := range refused {
		subject := NewContainerRuntime()
		subject.OwnerLockDirectory = directory
		if claimError := subject.ClaimOwner(lockTestOwner); claimError == nil || errors.Is(claimError, ErrContainerOwnerHeld) {
			t.Errorf("directory %q: %v, want it refused", directory, claimError)
		}
		_ = subject.Close()
	}
	subject := NewContainerRuntime()
	subject.OwnerLockDirectory = filepath.Join(base, "new", "locks")
	if claimError := subject.ClaimOwner(lockTestOwner); claimError != nil {
		t.Fatal(claimError)
	}
	defer func() { _ = subject.Close() }()
	info, statError := os.Stat(subject.OwnerLockDirectory)
	if statError != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("new directory: %v %v", info.Mode(), statError)
	}
	lockInfo, lockStatError := os.Stat(filepath.Join(subject.OwnerLockDirectory, "ccattler-container-owner-"+lockTestOwner+".lock"))
	if lockStatError != nil || lockInfo.Mode().Perm() != 0o600 {
		t.Errorf("lock file: %v %v", lockInfo, lockStatError)
	}
}
