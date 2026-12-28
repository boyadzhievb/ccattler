// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// start_mark.go keeps the durable "not started yet" mark of a container and the lock that keeps a start and the
// cleanup of a leftover apart (M374 D2). The kernel drops the lock when its process dies.
package runtime

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const (
	// startLockFile is the lock that all starts of the machine share and a cleanup of a leftover needs alone.
	startLockFile = "container-start.lock"

	// instanceLockPrefix starts the name of an instance's lock: its start holds it alone, its stops share it.
	instanceLockPrefix = "instance-start-"

	// startMarkDirectory holds one mark for each container that is created and not started.
	startMarkDirectory = "/var/lib/ccattler/starts"

	// startMarkSuffix ends a mark's file name, after the instance ID.
	startMarkSuffix = ".json"

	// startAttemptBytes is the size of the random number of one start.
	startAttemptBytes = 16
)

// startAttemptPattern is the form of an attempt number.
var startAttemptPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// startMark says that this agent created the container and has never asked for its workload (M374 D2).
type startMark struct {
	InstanceID    string   `json:"instance_id"`          // InstanceID is the owner, also the file's name.
	ContainerName string   `json:"container_name"`       // ContainerName is the container it speaks for.
	Attempt       string   `json:"attempt"`              // Attempt is the number the container carries.
	HostPaths     []string `json:"host_paths,omitempty"` // HostPaths are the volume directories it mounts.
}

// newStartMark returns the mark of one start of the spec, with a number of its own.
func newStartMark(spec Spec) (startMark, error) {
	number := make([]byte, startAttemptBytes)
	if _, randomError := rand.Read(number); randomError != nil {
		return startMark{}, fmt.Errorf("start attempt number: %w", randomError)
	}
	mark := startMark{InstanceID: spec.ID, ContainerName: buildContainerName(spec.ServiceName, spec.ID),
		Attempt: hex.EncodeToString(number)}
	for hostPath := range spec.VolumeMounts {
		mark.HostPaths = append(mark.HostPaths, hostPath)
	}
	slices.Sort(mark.HostPaths)
	return mark, nil
}

// markPath is the mark's file of the instance.
func (containerdRuntime *ContainerdRuntime) markPath(instanceID string) string {
	return filepath.Join(containerdRuntime.host.startDirectory, instanceID+startMarkSuffix)
}

// readStartMark returns the instance's mark; false only when there is no file. A file that cannot be read, or
// does not name this instance's container and a number, is an error: it proves nothing.
func (containerdRuntime *ContainerdRuntime) readStartMark(instanceID string) (startMark, bool, error) {
	var mark startMark
	path := containerdRuntime.markPath(instanceID)
	content, readError := os.ReadFile(path) // #nosec G304 — the mark directory and a validated ID
	if errors.Is(readError, fs.ErrNotExist) {
		return mark, false, nil
	}
	if readError != nil {
		return mark, false, fmt.Errorf("read the start mark: %w", readError)
	}
	if json.Unmarshal(content, &mark) != nil || mark.InstanceID != instanceID || !startAttemptPattern.MatchString(mark.Attempt) ||
		(mark.ContainerName != buildContainerName("", instanceID) && !strings.HasSuffix(mark.ContainerName, "-"+instanceID)) {
		return startMark{}, false, fmt.Errorf("the start mark %s cannot be understood; it is kept", path)
	}
	return mark, true, nil
}

// writeStartMark writes the mark durably, in a directory that only this user can write.
func (containerdRuntime *ContainerdRuntime) writeStartMark(mark startMark) error {
	if directoryError := prepareLockDirectory(containerdRuntime.host.startDirectory); directoryError != nil {
		return fmt.Errorf("start mark: %w", directoryError)
	}
	content, encodeError := json.Marshal(mark)
	if encodeError != nil {
		return fmt.Errorf("start mark of %s: %w", mark.InstanceID, encodeError)
	}
	if writeError := containerdRuntime.host.writeMark(containerdRuntime.markPath(mark.InstanceID), content); writeError != nil {
		return fmt.Errorf("start mark of %s: %w", mark.InstanceID, writeError)
	}
	return nil
}

// withdrawStartMark removes the mark durably. The caller asks for no workload when it fails.
func (containerdRuntime *ContainerdRuntime) withdrawStartMark(instanceID string) error {
	if removeError := removeFile(containerdRuntime.markPath(instanceID)); removeError != nil {
		return fmt.Errorf("withdraw the start mark of %s: %w", instanceID, removeError)
	}
	syncError := containerdRuntime.host.syncDirectory(containerdRuntime.host.startDirectory)
	if errors.Is(syncError, fs.ErrNotExist) {
		return nil // no mark was ever written
	}
	if syncError != nil {
		return fmt.Errorf("withdraw the start mark of %s: %w", instanceID, syncError)
	}
	return nil
}

// markedInstances returns the instances that have a mark file, sorted.
func (containerdRuntime *ContainerdRuntime) markedInstances() ([]string, error) {
	names, listError := listNames(containerdRuntime.host.startDirectory)
	if listError != nil {
		return nil, fmt.Errorf("list the start marks: %w", listError)
	}
	var marked []string
	for _, name := range names {
		if instanceID, isMark := strings.CutSuffix(name, startMarkSuffix); isMark && InstanceIDPattern.MatchString(instanceID) {
			marked = append(marked, instanceID)
		}
	}
	slices.Sort(marked)
	return marked, nil
}
