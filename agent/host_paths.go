// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// host_paths.go finds a volume's directory mounted under another path (M358): through a symlink or a second
// bind mount. Directories are compared by device and inode, within a time limit: a network mount can hang.
package agent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/boyadzhievb/ccattler/runtime"
)

// hostPathLookupLimit is how long the directories of one question may take to answer.
const hostPathLookupLimit = 2 * time.Second

// directoryIdentity names a file whatever path leads to it.
type directoryIdentity struct {
	device uint64 // device is the file system's device number.
	inode  uint64 // inode is the file's number on it.
}

// pathIdentity is what a host path leads to. The zero value is a path that does not exist on this host.
type pathIdentity struct {
	self  directoryIdentity          // self is the file the path leads to.
	chain map[directoryIdentity]bool // chain holds self and every directory above it, symlinks resolved.
}

// sharesDirectory reports whether one of the two is the other, or lies inside it.
func sharesDirectory(left pathIdentity, right pathIdentity) bool {
	return left.chain != nil && right.chain != nil && (left.chain[right.self] || right.chain[left.self])
}

// lookupPathIdentity reads the identity of the path and of the directories above it. A path that does not
// exist has none and is no error; any other failure is one.
func lookupPathIdentity(path string) (pathIdentity, error) {
	resolved, resolveError := filepath.EvalSymlinks(path)
	if errors.Is(resolveError, fs.ErrNotExist) || errors.Is(resolveError, syscall.ENOTDIR) {
		return pathIdentity{}, nil
	}
	if resolveError != nil {
		return pathIdentity{}, resolveError
	}
	identity := pathIdentity{chain: make(map[directoryIdentity]bool)}
	for current := resolved; ; current = filepath.Dir(current) {
		information, statError := os.Stat(current)
		if statError != nil {
			return pathIdentity{}, statError
		}
		status, known := information.Sys().(*syscall.Stat_t)
		if !known {
			return pathIdentity{}, fmt.Errorf("no inode for %s", current)
		}
		found := directoryIdentity{device: uint64(status.Dev), inode: uint64(status.Ino)} //nolint:unconvert // Dev is 32 bits on darwin
		if current == resolved {
			identity.self = found
		}
		identity.chain[found] = true
		if current == filepath.Dir(current) {
			return identity, nil
		}
	}
}

// pathLookup is one outstanding or finished lookup.
type pathLookup struct {
	started  time.Time     // started is when it was asked.
	done     chan struct{} // done is closed once identity and failure are set.
	identity pathIdentity  // identity is the answer.
	failure  error         // failure is why there is none.
}

// pathResolver looks paths up with a time limit and at most one outstanding lookup per path.
type pathResolver struct {
	lookup      func(path string) (pathIdentity, error) // lookup reads one path; it may block for ever.
	limit       time.Duration                           // limit is how long an answer is waited for.
	mutex       sync.Mutex                              // mutex guards outstanding.
	outstanding map[string]*pathLookup                  // outstanding maps a path to its unanswered lookup.
}

// newPathResolver returns a resolver that asks the host's file system.
func newPathResolver() *pathResolver {
	return &pathResolver{lookup: lookupPathIdentity, limit: hostPathLookupLimit, outstanding: make(map[string]*pathLookup)}
}

// ask returns the path's outstanding lookup, starting one when there is none.
func (resolver *pathResolver) ask(path string) *pathLookup {
	resolver.mutex.Lock()
	defer resolver.mutex.Unlock()
	if asked := resolver.outstanding[path]; asked != nil {
		return asked
	}
	asked := &pathLookup{started: time.Now(), done: make(chan struct{})}
	resolver.outstanding[path] = asked
	go func() {
		asked.identity, asked.failure = resolver.lookup(path)
		resolver.mutex.Lock()
		delete(resolver.outstanding, path)
		resolver.mutex.Unlock()
		close(asked.done)
	}()
	return asked
}

// resolve looks every path up, all within one limit. A lookup already older than the limit is not waited for.
func (resolver *pathResolver) resolve(ctx context.Context, paths []string) map[string]*pathLookup {
	asked := make(map[string]*pathLookup, len(paths))
	for _, path := range paths {
		asked[path] = resolver.ask(path)
	}
	waitContext, cancelWait := context.WithTimeout(ctx, resolver.limit)
	defer cancelWait()
	answers := make(map[string]*pathLookup, len(asked))
	for path, lookup := range asked {
		if time.Since(lookup.started) < resolver.limit {
			select {
			case <-lookup.done:
			case <-waitContext.Done():
			}
		}
		select {
		case <-lookup.done:
			answers[path] = lookup
		default:
			answers[path] = &pathLookup{failure: fmt.Errorf("no answer within %s", resolver.limit)}
		}
	}
	return answers
}

// matchDirectory returns the reports with the volume's directory added to those that mount it under another
// path; one with a path that cannot be looked up is marked unreadable, or UnansweredMount without a process.
// An error means the volume's own directory cannot be looked up. The reports passed in are not changed.
func (resolver *pathResolver) matchDirectory(ctx context.Context, reports []runtime.ContainerMounts,
	volumeDirectory string) ([]runtime.ContainerMounts, error) {
	if volumeDirectory == "" {
		return reports, nil
	}
	paths := []string{volumeDirectory}
	for _, report := range reports {
		if !report.Unreadable && !mountsPath(report, volumeDirectory) {
			paths = append(paths, report.HostPaths...)
		}
	}
	slices.Sort(paths)
	answers := resolver.resolve(ctx, slices.Compact(paths))
	volume := answers[volumeDirectory]
	if volume.failure != nil {
		return nil, fmt.Errorf("volume directory %s: %w", volumeDirectory, volume.failure)
	}
	matched := slices.Clone(reports)
	for index, report := range reports {
		if !report.Unreadable && !mountsPath(report, volumeDirectory) {
			matched[index] = matchMounts(report, volumeDirectory, volume.identity, answers)
		}
	}
	return matched, nil
}

// matchMounts is matchDirectory for one container.
func matchMounts(report runtime.ContainerMounts, volumeDirectory string, volume pathIdentity,
	answers map[string]*pathLookup) runtime.ContainerMounts {
	for _, mounted := range report.HostPaths {
		if answer := answers[mounted]; answer.failure == nil && sharesDirectory(answer.identity, volume) {
			report.HostPaths = append(slices.Clone(report.HostPaths), volumeDirectory)
			return report
		}
	}
	for _, mounted := range report.HostPaths {
		if failure := answers[mounted].failure; failure != nil {
			if report.ProcessGone {
				report.UnansweredMount = true
			} else {
				report.Unreadable = true
			}
			report.ContainerName = fmt.Sprintf("%s (mount %s: %v)", report.ContainerName, mounted, failure)
			break
		}
	}
	return report
}

// readVolumeMounts is the mount report as it concerns one volume's directory, under any path.
func (nodeAgent *Agent) readVolumeMounts(ctx context.Context, volumeDirectory string) ([]runtime.ContainerMounts, error) {
	reports, readError := nodeAgent.readContainerMounts(ctx)
	if readError != nil {
		return nil, readError
	}
	return nodeAgent.hostPaths.matchDirectory(ctx, reports, volumeDirectory)
}
