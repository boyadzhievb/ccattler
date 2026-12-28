// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// leftover_runc.go reads and removes runc's state of a container, with the runc program and the state directory
// containerd's runc shim uses by default (M374 D3).
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	// runcStateDirectory is where containerd's runc shim keeps runc's states of the namespace.
	runcStateDirectory = "/run/containerd/runc/" + containerdNamespace

	// runcStateFileName is the file runc keeps in a container's state directory.
	runcStateFileName = "state.json"

	// runcBindDevice is the device runc records for a bind mount.
	runcBindDevice = "bind"

	// runcNetworkNamespaceType is runc's name of the network namespace.
	runcNetworkNamespaceType = "NEWNET"
)

// runcStateFile is the part of runc's state.json that "runc state" does not print.
type runcStateFile struct {
	Config struct {
		Mounts []struct {
			Source string `json:"source"` // Source is the host path.
			Device string `json:"device"` // Device is "bind" for a bind mount.
		} `json:"mounts"` // Mounts are the container's.
		Namespaces []struct {
			Type string `json:"type"` // Type is runc's name of the namespace.
			Path string `json:"path"` // Path is the one it joins, "" for a new one.
		} `json:"namespaces"` // Namespaces are the container's.
	} `json:"config"` // Config is the container's configuration.
}

// runcStateOutput is what "runc state" prints.
type runcStateOutput struct {
	Status      runtimeStatusName `json:"status"`      // Status is the container's state.
	PID         int               `json:"pid"`         // PID is its first process, 0 without one.
	Created     time.Time         `json:"created"`     // Created is when it was created.
	Annotations map[string]string `json:"annotations"` // Annotations are the specification's.
}

// runcStates is runc with one state directory.
type runcStates struct {
	directory string // directory holds one directory for each container.
}

// list names the containers runc has a state of; none when there is no state directory.
func (states runcStates) list() ([]string, error) {
	entries, listError := os.ReadDir(states.directory)
	if errors.Is(listError, fs.ErrNotExist) {
		return nil, nil
	}
	if listError != nil {
		return nil, listError
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() && InstanceIDPattern.MatchString(entry.Name()) {
			names = append(names, entry.Name())
		}
	}
	return names, nil
}

// read returns runc's state of the container; false only when there is no state file.
func (states runcStates) read(ctx context.Context, containerName string) (runtimeRecord, bool, error) {
	content, readError := os.ReadFile(filepath.Join(states.directory, containerName, runcStateFileName)) // #nosec G304
	if errors.Is(readError, fs.ErrNotExist) {
		return runtimeRecord{}, false, nil
	}
	if readError != nil {
		return runtimeRecord{}, false, readError
	}
	output, runError := states.run(ctx, "state", containerName)
	if runError != nil {
		return runtimeRecord{}, false, runError
	}
	record, parseError := parseRuncState(content, output)
	return record, parseError == nil, parseError
}

// remove is "runc delete --force": it ends the waiting process and removes the state and the cgroup.
func (states runcStates) remove(ctx context.Context, containerName string) error {
	_, runError := states.run(ctx, "delete", "--force", containerName)
	return runError
}

// run runs runc on the state directory, within the time one containerd call has.
func (states runcStates) run(ctx context.Context, arguments ...string) ([]byte, error) {
	limited, cancel := context.WithTimeout(ctx, containerdCallTimeout)
	defer cancel()
	arguments = append([]string{"--root", states.directory}, arguments...)
	command := exec.CommandContext(limited, "runc", arguments...) // #nosec G204 — a fixed program and checked names
	var errorOutput strings.Builder
	command.Stderr = &errorOutput
	output, runError := command.Output()
	if runError != nil {
		return nil, fmt.Errorf("runc %s: %w: %s", strings.Join(arguments, " "), runError,
			strings.TrimSpace(errorOutput.String()))
	}
	return output, nil
}

// parseRuncState makes the record from runc's state file and what "runc state" printed.
func parseRuncState(stateFile []byte, stateOutput []byte) (runtimeRecord, error) {
	var file runcStateFile
	if decodeError := json.Unmarshal(stateFile, &file); decodeError != nil {
		return runtimeRecord{}, fmt.Errorf("decode runc's state file: %w", decodeError)
	}
	var printed runcStateOutput
	if decodeError := json.Unmarshal(stateOutput, &printed); decodeError != nil {
		return runtimeRecord{}, fmt.Errorf("decode runc state: %w", decodeError)
	}
	record := runtimeRecord{status: printed.Status, pid: printed.PID, created: printed.Created,
		attempt: printed.Annotations[startAttemptAnnotation]}
	for _, namespace := range file.Config.Namespaces {
		if namespace.Type == runcNetworkNamespaceType {
			record.netnsPath = namespace.Path
		}
	}
	for _, mount := range file.Config.Mounts {
		if mount.Device == runcBindDevice {
			record.hostPaths = append(record.hostPaths, mount.Source)
		}
	}
	slices.Sort(record.hostPaths)
	return record, nil
}
