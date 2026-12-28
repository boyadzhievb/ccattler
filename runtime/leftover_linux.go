// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

//go:build linux

package runtime

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

const (
	// cgroupRoot is where the cgroup file systems are mounted.
	cgroupRoot = "/sys/fs/cgroup"

	// cgroupProcessesFile lists the processes of a cgroup.
	cgroupProcessesFile = "cgroup.procs"

	// runcInitCommandLine is the command line of runc's process that waits for the workload's start.
	runcInitCommandLine = "runc\x00init\x00"

	// runcClonePrefix starts the link of a runc that re-executed itself from a sealed memory file.
	runcClonePrefix = "/memfd:runc_cloned"

	// machineProcess is the process whose mount namespace is the machine's own.
	machineProcess = "1"
)

// newMachineLeftoverHost returns where leftovers live on this machine.
func newMachineLeftoverHost() leftoverHost {
	states := runcStates{directory: runcStateDirectory}
	return leftoverHost{
		listRuntimeRecords:  states.list,
		readRuntimeRecord:   states.read,
		removeRuntimeRecord: states.remove,
		cgroupProcesses:     containerCgroupProcesses,
		namespaceProcesses:  processesOfNamespace,
		isRuntimeInit:       isRuncInit,
		mountedElsewhere:    mountedOutsideTheMachine,
	}
}

// processEnded reports whether reading a process failed because it has ended.
func processEnded(readError error) bool {
	return errors.Is(readError, fs.ErrNotExist) || errors.Is(readError, syscall.ESRCH) ||
		errors.Is(readError, syscall.EINVAL)
}

// containerCgroupProcesses lists the processes of the cgroup /{namespace}/{name}, and of those inside it, in
// every hierarchy; false when there is no such cgroup.
func containerCgroupProcesses(containerName string) ([]int, bool, error) {
	relative := filepath.Join(containerdNamespace, containerName)
	directories := []string{filepath.Join(cgroupRoot, relative)}
	perController, globError := filepath.Glob(filepath.Join(cgroupRoot, "*", relative)) // cgroup v1
	if globError != nil {
		return nil, false, globError
	}
	var processes []int
	exists := false
	for _, directory := range append(directories, perController...) {
		walkError := filepath.WalkDir(directory, func(path string, entry fs.DirEntry, entryError error) error {
			if entryError != nil || !entry.IsDir() {
				return entryError
			}
			exists = true
			content, readError := os.ReadFile(filepath.Join(path, cgroupProcessesFile)) // #nosec G304
			for _, field := range strings.Fields(string(content)) {
				process, parseError := strconv.Atoi(field)
				if parseError != nil {
					return parseError
				}
				processes = append(processes, process)
			}
			return readError
		})
		if walkError != nil && !errors.Is(walkError, fs.ErrNotExist) {
			return nil, false, walkError
		}
	}
	slices.Sort(processes)
	return slices.Compact(processes), exists, nil
}

// isRuncInit reports whether the process is runc's own waiting one: its command line and program are runc's.
func isRuncInit(process int) (bool, error) {
	directory := filepath.Join(processDirectoryRoot, strconv.Itoa(process))
	commandLine, commandError := os.ReadFile(filepath.Join(directory, "cmdline")) // #nosec G304
	if processEnded(commandError) {
		return false, nil
	}
	if commandError != nil {
		return false, commandError
	}
	program, linkError := os.Readlink(filepath.Join(directory, "exe"))
	if processEnded(linkError) {
		return false, nil
	}
	if linkError != nil {
		return false, linkError
	}
	isRunc := filepath.Base(strings.TrimSuffix(program, " (deleted)")) == "runc" || strings.HasPrefix(program, runcClonePrefix)
	return isRunc && string(commandLine) == runcInitCommandLine, nil
}

// mountedOutsideTheMachine returns those directories that a mount namespace other than the machine's own has
// mounted.
func mountedOutsideTheMachine(ctx context.Context, directories []string) ([]string, error) {
	own, ownError := readMountTable(machineProcess)
	if ownError != nil {
		return nil, ownError
	}
	others, otherError := readOtherMountTables(ctx)
	if otherError != nil {
		return nil, otherError
	}
	var mounted []string
	for _, directory := range directories {
		resolved, resolveError := filepath.EvalSymlinks(directory)
		if errors.Is(resolveError, fs.ErrNotExist) {
			resolved = directory
		} else if resolveError != nil {
			return nil, resolveError
		}
		device, root, known := directoryInFileSystem(own, resolved)
		if !known {
			return nil, fmt.Errorf("no mount serves %s", directory)
		}
		if slices.ContainsFunc(others, func(table []mountEntry) bool { return mountsDirectory(own, table, device, root) }) {
			mounted = append(mounted, directory)
		}
	}
	return mounted, nil
}

// readOtherMountTables reads one mount table of every mount namespace besides the machine's own.
func readOtherMountTables(ctx context.Context) ([][]mountEntry, error) {
	machineNamespace, namespaceError := os.Readlink(filepath.Join(processDirectoryRoot, machineProcess, "ns", "mnt"))
	if namespaceError != nil {
		return nil, namespaceError
	}
	entries, listError := os.ReadDir(processDirectoryRoot)
	if listError != nil {
		return nil, listError
	}
	seen := map[string]bool{machineNamespace: true}
	var tables [][]mountEntry
	for _, entry := range entries {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if _, parseError := strconv.Atoi(entry.Name()); parseError != nil {
			continue
		}
		namespace, linkError := os.Readlink(filepath.Join(processDirectoryRoot, entry.Name(), "ns", "mnt"))
		if processEnded(linkError) || (linkError == nil && seen[namespace]) {
			continue
		}
		if linkError != nil {
			return nil, linkError
		}
		table, tableError := readMountTable(entry.Name())
		if processEnded(tableError) {
			continue // another process of the namespace shows it
		}
		if tableError != nil {
			return nil, tableError
		}
		seen[namespace] = true
		tables = append(tables, table)
	}
	return tables, nil
}

// readMountTable reads the mount table of one process.
func readMountTable(process string) ([]mountEntry, error) {
	content, readError := os.ReadFile(filepath.Join(processDirectoryRoot, process, "mountinfo")) // #nosec G304
	if readError != nil {
		return nil, readError
	}
	return parseMountInfo(string(content)), nil
}
