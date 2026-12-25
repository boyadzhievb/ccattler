// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/types"
)

// TestVolumeDirectoryUnderAnotherPath: with real directories, a source that leads to the volume's directory,
// to one above it or into it uses the volume, whatever its text says (M358).
func TestVolumeDirectoryUnderAnotherPath(t *testing.T) {
	root := t.TempDir()
	volume := filepath.Join(root, "volumes", "data")
	links := filepath.Join(root, "links")
	link := func(name string, target string) string {
		path := filepath.Join(links, name)
		if linkError := os.Symlink(target, path); linkError != nil {
			t.Fatal(linkError)
		}
		return path
	}
	for _, directory := range []string{filepath.Join(volume, "child"), links, filepath.Join(root, "other")} {
		if makeError := os.MkdirAll(directory, 0o700); makeError != nil {
			t.Fatal(makeError)
		}
	}
	equal := link("equal", volume)
	for source, used := range map[string]bool{
		equal:                                true,
		link("parent", filepath.Dir(volume)): true,
		link("child", filepath.Join(volume, "child")):   true,
		link("chain", equal):                            true,
		filepath.Join(link("above", root), "volumes"):   true,
		link("unrelated", filepath.Join(root, "other")): false,
		link("dangling", filepath.Join(root, "absent")): false,
		filepath.Join(root, "absent"):                   false,
		filepath.Join(equal, "child"):                   true,
	} {
		reports := []runtime.ContainerMounts{{ContainerName: "bystander", HostPaths: []string{source}}}
		matched, matchError := newPathResolver().matchDirectory(context.Background(), reports, volume)
		if matchError != nil {
			t.Fatal(matchError)
		}
		if found := len(containersMounting(matched, volume)) == 1; found != used {
			t.Errorf("source %s: uses the volume = %t, want %t", source, found, used)
		}
		if !slices.Equal(reports[0].HostPaths, []string{source}) {
			t.Errorf("the reading was changed: %v", reports[0].HostPaths)
		}
	}
}

// TestSecondBindMountIsTheSameDirectory: a bind mount cannot be made without root, so the identities are given:
// another path to the same file, to a parent or to a child of the volume's directory shares it (M358).
func TestSecondBindMountIsTheSameDirectory(t *testing.T) {
	identity := func(inodes ...uint64) pathIdentity {
		found := pathIdentity{self: directoryIdentity{1, inodes[0]}, chain: map[directoryIdentity]bool{}}
		for _, inode := range inodes {
			found.chain[directoryIdentity{1, inode}] = true
		}
		return found
	}
	volume := identity(30, 20, 2) // the directory, its parent, the root
	for name, testCase := range map[string]struct {
		source pathIdentity // source is what the other mount point leads to.
		shared bool         // shared is whether it uses the volume.
	}{
		"equal":     {identity(30, 90, 2), true},
		"parent":    {identity(20, 90, 2), true},
		"child":     {identity(40, 30, 90, 2), true},
		"unrelated": {identity(50, 90, 3), false},
		"absent":    {pathIdentity{}, false},
	} {
		if shared := sharesDirectory(testCase.source, volume); shared != testCase.shared {
			t.Errorf("%s: shared = %t", name, shared)
		}
	}
}

// TestHangingDirectoryClosesTheVolume: a directory that does not answer, or fails, counts as unreadable within
// the limit, and a hanging one is not asked again until it returned (M358).
func TestHangingDirectoryClosesTheVolume(t *testing.T) {
	release := make(chan struct{})
	var asked atomic.Int32
	resolver := newPathResolver()
	resolver.limit = 50 * time.Millisecond
	resolver.lookup = func(path string) (pathIdentity, error) {
		switch path {
		case "/hangs":
			asked.Add(1)
			<-release
		case "/denied":
			return pathIdentity{}, os.ErrPermission
		}
		return pathIdentity{}, nil
	}
	for _, source := range []string{"/hangs", "/hangs", "/denied"} {
		reports := []runtime.ContainerMounts{{ContainerName: "bystander", HostPaths: []string{source}}}
		started := time.Now()
		matched, matchError := resolver.matchDirectory(context.Background(), reports, "/volumes/data")
		unreadable := unreadableContainers(matched)
		if matchError != nil || len(unreadable) != 1 || !strings.Contains(unreadable[0], source) ||
			len(containersUsing(matched, "/volumes/data")) != 0 || time.Since(started) > 5*time.Second {
			t.Errorf("source %s: unreadable %v, error %v", source, unreadable, matchError)
		}
	}
	if count := asked.Load(); count != 1 {
		t.Errorf("the hanging path was asked %d times", count)
	}
	if _, volumeError := resolver.matchDirectory(context.Background(), nil, "/hangs"); volumeError == nil {
		t.Error("a hanging volume directory must be an error")
	}
	close(release)
	deadline := time.After(5 * time.Second)
	for {
		if _, volumeError := resolver.matchDirectory(context.Background(), nil, "/hangs"); volumeError == nil {
			return
		}
		select {
		case <-deadline:
			t.Fatal("the answered path is still closed")
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// TestHangingSourceThroughTheAgent: a container with a mount that does not answer keeps the exclusive volume
// closed and is named with its path; the instance without volumes runs (M358).
func TestHangingSourceThroughTheAgent(t *testing.T) {
	node := newNerdctlNode(t)
	node.fake.add(t, fakeContainer{name: "bystander", mounts: []string{"/hangs"}})
	release := make(chan struct{})
	defer close(release)
	node.agent.hostPaths.limit = 50 * time.Millisecond
	node.agent.hostPaths.lookup = func(path string) (pathIdentity, error) {
		if path == "/hangs" {
			<-release
			return pathIdentity{}, errors.New("released")
		}
		return lookupPathIdentity(path)
	}
	node.place(t, "db-aaaa", exclusiveService)
	node.place(t, "web-aaaa", plainService)
	node.cycles(t)
	reason := node.cluster.value(types.KeyObservedInstanceStatusReason("db-aaaa"))
	if node.state("db-aaaa") != types.InstancePending || !strings.Contains(reason, "bystander") || !strings.Contains(reason, "/hangs") {
		t.Errorf("db-aaaa is %q with reason %q", node.state("db-aaaa"), reason)
	}
	if node.state("web-aaaa") != types.InstanceRunning {
		t.Errorf("web-aaaa is %q, want running", node.state("web-aaaa"))
	}
}

// TestExitedContainerWithDeadMount: an exited container with a mount path that does not answer does not keep
// a start waiting, but keeps the volume from being released (M358).
func TestExitedContainerWithDeadMount(t *testing.T) {
	node := newNerdctlNode(t)
	containerID := node.fake.add(t, fakeContainer{name: "old-job", mounts: []string{"/mnt/nfs/export"}})
	node.fake.exit(t, containerID)
	node.agent.hostPaths.lookup = func(path string) (pathIdentity, error) {
		if strings.HasPrefix(path, "/mnt/nfs") {
			return pathIdentity{}, errors.New("stale NFS file handle")
		}
		return lookupPathIdentity(path)
	}
	node.place(t, "db-aaaa", exclusiveService)
	node.cycles(t)
	if node.state("db-aaaa") != types.InstanceRunning {
		t.Fatalf("db-aaaa %q: %q", node.state("db-aaaa"), node.cluster.value(types.KeyObservedInstanceStatusReason("db-aaaa")))
	}
	node.unplace(t, "db-aaaa")
	node.cycles(t)
	if state := node.cluster.value(types.KeyObservedVolumeState(attachRepairVolumeName)); state == string(types.VolumeAvailable) {
		t.Errorf("the volume was released: %q", state)
	}
	node.place(t, "db-bbbb", exclusiveService)
	node.cycles(t)
	if node.state("db-bbbb") != types.InstanceRunning {
		t.Errorf("the next instance %q: %q", node.state("db-bbbb"), node.cluster.value(types.KeyObservedInstanceStatusReason("db-bbbb")))
	}
	node.unplace(t, "db-bbbb")
	node.fake.remove(t, containerID)
	node.cycles(t)
	if state := node.cluster.value(types.KeyObservedVolumeState(attachRepairVolumeName)); state != string(types.VolumeAvailable) {
		t.Errorf("once the container is gone the volume is %q", state)
	}
}
