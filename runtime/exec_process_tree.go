// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// exec_process_tree.go ends a containerd exec process together with every
// descendant it started, which the exec API's single-process kill does not.
package runtime

import (
	"bytes"
	"context"
	"os"
	"strconv"
	"syscall"
	"time"

	containerd "github.com/containerd/containerd/v2/client"
)

const (
	// procDirectory is where the host lists the processes of every container.
	procDirectory = "/proc"
	// processTreeFreezePasses bounds how often the tree is re-read while it is frozen.
	processTreeFreezePasses = 8
	// execKillTimeout bounds the containerd kill request of the exec process.
	execKillTimeout = 5 * time.Second
)

// terminateExecProcessTree stops the exec process and all its descendants. The
// tree is frozen with SIGSTOP pass by pass until it stops growing, so a
// forking child cannot escape, then killed; containerd's own kill follows
// for a process the host's /proc does not show.
func terminateExecProcessTree(ctx context.Context, execProcess containerd.Process) {
	statusContext, cancelStatus := context.WithTimeout(ctx, execKillTimeout)
	execStatus, statusError := execProcess.Status(statusContext)
	cancelStatus()
	if statusError != nil || execStatus.Status != containerd.Running {
		return // already exited: its process ID may belong to another process now
	}
	rootProcessID := int(execProcess.Pid())
	if rootProcessID > 0 {
		frozenProcessIDs := map[int]bool{rootProcessID: true}
		_ = syscall.Kill(rootProcessID, syscall.SIGSTOP)
		for pass := 0; pass < processTreeFreezePasses; pass++ {
			grew := false
			for _, descendantID := range listDescendantProcessIDs(rootProcessID) {
				if !frozenProcessIDs[descendantID] {
					frozenProcessIDs[descendantID] = true
					_ = syscall.Kill(descendantID, syscall.SIGSTOP)
					grew = true
				}
			}
			if !grew {
				break
			}
		}
		for processID := range frozenProcessIDs {
			_ = syscall.Kill(processID, syscall.SIGKILL)
		}
	}
	killContext, cancelKill := context.WithTimeout(ctx, execKillTimeout)
	defer cancelKill()
	_ = execProcess.Kill(killContext, syscall.SIGKILL)
}

// listDescendantProcessIDs returns every process below rootProcessID, read
// from one scan of /proc into a parent-to-children map.
func listDescendantProcessIDs(rootProcessID int) []int {
	entries, readError := os.ReadDir(procDirectory)
	if readError != nil {
		return nil
	}
	childrenByParent := make(map[int][]int)
	for _, entry := range entries {
		processID, parseError := strconv.Atoi(entry.Name())
		if parseError != nil {
			continue
		}
		if parentID, found := readParentProcessID(processID); found {
			childrenByParent[parentID] = append(childrenByParent[parentID], processID)
		}
	}
	var descendants []int
	pending := []int{rootProcessID}
	for len(pending) > 0 {
		parentID := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		for _, childID := range childrenByParent[parentID] {
			descendants = append(descendants, childID)
			pending = append(pending, childID)
		}
	}
	return descendants
}

// readParentProcessID returns the parent of processID from /proc/<pid>/stat,
// whose command name field may contain spaces and parentheses.
func readParentProcessID(processID int) (int, bool) {
	statContent, readError := os.ReadFile(procDirectory + "/" + strconv.Itoa(processID) + "/stat")
	if readError != nil {
		return 0, false
	}
	closeParenthesis := bytes.LastIndexByte(statContent, ')')
	if closeParenthesis < 0 {
		return 0, false
	}
	// After the command: state, then the parent process ID.
	fields := bytes.Fields(statContent[closeParenthesis+1:])
	if len(fields) < 2 {
		return 0, false
	}
	parentID, parseError := strconv.Atoi(string(fields[1]))
	return parentID, parseError == nil
}
