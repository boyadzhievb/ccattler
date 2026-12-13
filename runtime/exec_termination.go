// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// exec_termination.go ends the processes of one debug exec at its output
// limit (M311 D6): it reads the host's /proc, builds the exec's termination set
// from verified associations only, and signals it through a signaller.
package runtime

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	// procDirectory is where the host lists the processes of every container.
	procDirectory = "/proc"
	// processTreeFreezePasses bounds how often the termination set is re-read while it is frozen.
	processTreeFreezePasses = 8
	// execCleanupDeadline bounds how long a stopped exec may take to reach EOF and lose its processes.
	execCleanupDeadline = 5 * time.Second
	// execCleanupPollInterval is the step at which the cleanup re-reads /proc while it waits.
	execCleanupPollInterval = 20 * time.Millisecond
	// execMarkerVariable names the environment variable that carries an exec's marker.
	execMarkerVariable = "CCA_EXEC_ID"
	// execMarkerRandomBytes is the size of an exec's random marker (128 bits).
	execMarkerRandomBytes = 16
	// procClockTicksPerSecond is USER_HZ, the unit of the start time in /proc/<pid>/stat.
	procClockTicksPerSecond = 100
	// procStatStateIndex is the index of the state in the stat fields after the command name.
	procStatStateIndex = 0
	// procStatParentIndex is the index of the parent process ID in those fields.
	procStatParentIndex = 1
	// procStatSessionIndex is the index of the session ID in those fields.
	procStatSessionIndex = 3
	// procStatStartTimeIndex is the index of the start time (field 22 of stat) in those fields.
	procStatStartTimeIndex = 19
	// fdAccessModeMask selects the access mode (read, write, both) in the flags of /proc/<pid>/fdinfo/<fd>.
	fdAccessModeMask = 0o3
	// fdinfoFlagsPrefix starts the flags line of an fdinfo file.
	fdinfoFlagsPrefix = "flags:"
	// processStateZombie and processStateDead are the stat states of a process that no longer runs.
	processStateZombie = 'Z'
	processStateDead   = 'X'
)

// anonymousPipeLinkPrefix starts the link text of an anonymous pipe in /proc/<pid>/fd; only such a descriptor is stat-ed.
const anonymousPipeLinkPrefix = "pipe:["

// descriptorReadLink reads the link text of a /proc descriptor. Reading the link never touches the open file,
// so a file on a hung filesystem cannot block it. Tests replace it.
var descriptorReadLink = os.Readlink

// descriptorStat stats a /proc descriptor path, which follows the link to the open file. It is called only for
// descriptors whose link names an anonymous pipe. Tests replace it.
var descriptorStat = syscall.Stat

// errExecProcessInspectionFailed means the host's /proc could not give the facts a termination needs.
var errExecProcessInspectionFailed = errors.New("exec process inspection failed")

// execTerminationIdentity is what the runtime knows of one exec and its container.
type execTerminationIdentity struct {
	Marker                   string // Marker is the exec's random CCA_EXEC_ID value
	RuntimeProcessID         int    // RuntimeProcessID is the exec's first process as the runtime reports it; 0 when it does not
	RuntimeProcessStartTicks uint64 // RuntimeProcessStartTicks is that process's start time, read right after it started
	ExecStartTicks           uint64 // ExecStartTicks is the boot-clock time recorded before the exec started
	ContainerInitProcessID   int    // ContainerInitProcessID is the container's init process; it is never signalled
	ShimProcessID            int    // ShimProcessID is the container's shim (the init's parent); it reads every exec pipe
}

// execProcessSignaller sends one signal to one process after proving it is still the process the termination read.
type execProcessSignaller interface {
	// signalProcess signals processID when it still has expectedStartTicks; a process that is gone is not an error.
	signalProcess(processID int, expectedStartTicks uint64, signal syscall.Signal) error
}

// execTerminationOutcome is what terminating the set could not do.
type execTerminationOutcome struct {
	CleanupIncomplete bool // CleanupIncomplete is true when the init holds an exec pipe or a signal failed
}

// fileKey identifies a file by device and inode, as stat of a /proc link reports it.
type fileKey struct {
	device uint64 // device is the device number
	inode  uint64 // inode is the inode number on that device
}

// execProcess is one live process of the container's PID namespace as /proc shows it.
type execProcess struct {
	processID    int       // processID is the PID in the host's /proc
	parentID     int       // parentID is the parent process ID the kernel reports now
	sessionID    int       // sessionID is the process's session
	startTicks   uint64    // startTicks is the boot-clock start time
	marked       bool      // marked is true when the environment holds this exec's marker
	writtenPipes []fileKey // writtenPipes are the shim-read pipes the process holds for writing
}

// execProcessSnapshot is one read of the container's processes.
type execProcessSnapshot struct {
	processes   map[int]*execProcess // processes holds every live process in the container's namespace
	pipeWriters map[fileKey][]int    // pipeWriters maps a shim-read pipe to its writers in the namespace, ascending
	childrenOf  map[int][]int        // childrenOf maps a process to its children in the namespace, ascending
	uncertain   bool                 // uncertain is true when a process or descriptor could not be read; the cleanup is then incomplete
}

// newExecMarker returns a fresh random marker for one exec.
func newExecMarker() (string, error) {
	randomBytes := make([]byte, execMarkerRandomBytes)
	if _, readError := rand.Read(randomBytes); readError != nil {
		return "", fmt.Errorf("exec marker: %w", readError)
	}
	return hex.EncodeToString(randomBytes), nil
}

// readBootClockTicks returns the time since boot in the unit of /proc/<pid>/stat start times, or 0 when
// unreadable. /proc/uptime prints seconds with two decimals, which is one tick.
func readBootClockTicks(procRoot string) uint64 {
	uptimeContent, readError := os.ReadFile(procRoot + "/uptime") //nolint:gosec // the host's /proc
	uptimeFields := bytes.Fields(uptimeContent)
	if readError != nil || len(uptimeFields) == 0 {
		return 0
	}
	secondsText, fractionText, _ := bytes.Cut(uptimeFields[0], []byte("."))
	seconds, secondsError := strconv.ParseUint(string(secondsText), 10, 64)
	if secondsError != nil {
		return 0
	}
	fractionTicks := uint64(0)
	if len(fractionText) >= 2 {
		fractionTicks, _ = strconv.ParseUint(string(fractionText[:2]), 10, 64)
	}
	return seconds*procClockTicksPerSecond + fractionTicks
}

// processPath joins the /proc directory of a process with a relative path.
func processPath(procRoot string, processID int, relativePath string) string {
	return procRoot + "/" + strconv.Itoa(processID) + "/" + relativePath
}

// readFileKey returns the device and inode a path leads to, following links as stat does.
func readFileKey(path string) (fileKey, error) {
	var statBuffer syscall.Stat_t
	if statError := syscall.Stat(path, &statBuffer); statError != nil {
		return fileKey{}, statError
	}
	return fileKey{device: uint64(statBuffer.Dev), inode: uint64(statBuffer.Ino)}, nil //nolint:unconvert // Dev is int32 on darwin
}

// procStatFields holds the fields of /proc/<pid>/stat the termination uses.
type procStatFields struct {
	state      byte   // state is the one-letter process state
	parentID   int    // parentID is the parent process ID
	sessionID  int    // sessionID is the session ID
	startTicks uint64 // startTicks is the start time since boot
}

// readProcessStat parses /proc/<pid>/stat; its command name may hold spaces and parentheses, so the
// fields are read after the last closing parenthesis.
func readProcessStat(procRoot string, processID int) (procStatFields, error) {
	statContent, readError := os.ReadFile(processPath(procRoot, processID, "stat")) //nolint:gosec // the host's /proc
	if readError != nil {
		return procStatFields{}, readError
	}
	closeParenthesis := bytes.LastIndexByte(statContent, ')')
	if closeParenthesis < 0 {
		return procStatFields{}, errExecProcessInspectionFailed
	}
	fields := bytes.Fields(statContent[closeParenthesis+1:])
	if len(fields) <= procStatStartTimeIndex || len(fields[procStatStateIndex]) == 0 {
		return procStatFields{}, errExecProcessInspectionFailed
	}
	parentID, parentError := strconv.Atoi(string(fields[procStatParentIndex]))
	sessionID, sessionError := strconv.Atoi(string(fields[procStatSessionIndex]))
	startTicks, startError := strconv.ParseUint(string(fields[procStatStartTimeIndex]), 10, 64)
	if parentError != nil || sessionError != nil || startError != nil {
		return procStatFields{}, errExecProcessInspectionFailed
	}
	return procStatFields{state: fields[procStatStateIndex][0], parentID: parentID, sessionID: sessionID, startTicks: startTicks}, nil
}

// processHasMarker reports whether the environment of processID holds exactly this exec's marker entry.
// Only that one entry is compared; no other variable is kept or logged.
func processHasMarker(procRoot string, processID int, marker string) bool {
	environment, readError := os.ReadFile(processPath(procRoot, processID, "environ")) //nolint:gosec // the host's /proc
	if readError != nil {
		return false
	}
	markerEntry := []byte(execMarkerVariable + "=" + marker)
	for _, entry := range bytes.Split(environment, []byte{0}) {
		if bytes.Equal(entry, markerEntry) {
			return true
		}
	}
	return false
}

// processVanished reports whether err means the process or descriptor ended while it was being read.
func processVanished(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH)
}

// readDescriptorAccess returns the flags of /proc/<pid>/fdinfo/<fd>. A descriptor that vanished reports
// vanished; an unreadable or malformed file reports an error, so the access cannot be established.
func readDescriptorAccess(procRoot string, processID int, descriptor string) (flags uint64, readError error) {
	infoContent, infoError := os.ReadFile(processPath(procRoot, processID, "fdinfo/"+descriptor)) //nolint:gosec // the host's /proc
	if infoError != nil {
		return 0, infoError
	}
	for _, infoLine := range bytes.Split(infoContent, []byte{'\n'}) {
		if valueText, isFlags := bytes.CutPrefix(infoLine, []byte(fdinfoFlagsPrefix)); isFlags {
			return strconv.ParseUint(string(bytes.TrimSpace(valueText)), 8, 64)
		}
	}
	return 0, errExecProcessInspectionFailed
}

// readFIFOKey returns the device and inode a descriptor path leads to and whether it is a FIFO, as stat of the
// /proc link reports it. Only a FIFO can be an exec pipe: anonymous descriptors (epoll, eventfd, inotify)
// share one device and inode, and regular files and devices are never pipes. The link text only filters which
// descriptors are stat-ed; the identity always comes from this stat.
func readFIFOKey(path string) (key fileKey, isFIFO bool, statError error) {
	var statBuffer syscall.Stat_t
	if statError = descriptorStat(path, &statBuffer); statError != nil {
		return fileKey{}, false, statError
	}
	return fileKey{device: uint64(statBuffer.Dev), inode: uint64(statBuffer.Ino)}, //nolint:unconvert // Dev is int32 on darwin
		statBuffer.Mode&syscall.S_IFMT == syscall.S_IFIFO, nil
}

// listDescriptorKeys returns the keys of the anonymous-pipe descriptors of processID with the wanted access
// (write when wantWrite). Only a `pipe:[...]` link is stat-ed, so a hung filesystem is never touched; the stat
// then decides FIFO type and identity, fdinfo the access. A vanished process or descriptor holds nothing; one
// that cannot be read is never returned and sets uncertain, so the cleanup is incomplete.
func listDescriptorKeys(procRoot string, processID int, wantWrite bool) (keys []fileKey, uncertain bool, listError error) {
	descriptorEntries, readError := os.ReadDir(processPath(procRoot, processID, "fd"))
	if readError != nil {
		if processVanished(readError) {
			return nil, false, nil
		}
		return nil, false, readError
	}
	for _, descriptorEntry := range descriptorEntries {
		descriptor := descriptorEntry.Name()
		descriptorPath := processPath(procRoot, processID, "fd/"+descriptor)
		linkText, linkError := descriptorReadLink(descriptorPath)
		if linkError != nil {
			uncertain = uncertain || !processVanished(linkError)
			continue
		}
		if !strings.HasPrefix(linkText, anonymousPipeLinkPrefix) {
			continue
		}
		key, isFIFO, keyError := readFIFOKey(descriptorPath)
		if keyError != nil {
			uncertain = uncertain || !processVanished(keyError)
			continue
		}
		if !isFIFO {
			continue
		}
		flags, flagsError := readDescriptorAccess(procRoot, processID, descriptor)
		if flagsError != nil {
			uncertain = uncertain || !processVanished(flagsError)
			continue
		}
		if (flags&fdAccessModeMask != 0) == wantWrite {
			keys = append(keys, key)
		}
	}
	return keys, uncertain, nil
}

// listProcessIDs returns the numeric entries of procRoot in ascending order.
func listProcessIDs(procRoot string) ([]int, error) {
	entries, readError := os.ReadDir(procRoot)
	if readError != nil {
		return nil, readError
	}
	var processIDs []int
	for _, entry := range entries {
		if processID, parseError := strconv.Atoi(entry.Name()); parseError == nil && processID > 0 {
			processIDs = append(processIDs, processID)
		}
	}
	sort.Ints(processIDs)
	return processIDs, nil
}

// readExecProcessSnapshot reads the live processes of the container's PID namespace, the pipes the shim
// reads, and who holds them for writing. A process outside the namespace is never read further.
func readExecProcessSnapshot(procRoot string, identity execTerminationIdentity) (*execProcessSnapshot, error) {
	if identity.ContainerInitProcessID <= 0 || identity.ShimProcessID <= 0 || identity.Marker == "" {
		return nil, errExecProcessInspectionFailed
	}
	containerNamespace, namespaceError := readFileKey(processPath(procRoot, identity.ContainerInitProcessID, "ns/pid"))
	if namespaceError != nil {
		return nil, fmt.Errorf("container namespace: %w", namespaceError)
	}
	shimPipeKeys, shimUncertain, shimError := listDescriptorKeys(procRoot, identity.ShimProcessID, false)
	if shimError != nil {
		return nil, fmt.Errorf("shim pipes: %w", shimError)
	}
	shimPipes := make(map[fileKey]bool, len(shimPipeKeys))
	for _, shimPipeKey := range shimPipeKeys {
		shimPipes[shimPipeKey] = true
	}
	processIDs, listError := listProcessIDs(procRoot)
	if listError != nil {
		return nil, fmt.Errorf("process list: %w", listError)
	}
	snapshot := &execProcessSnapshot{processes: map[int]*execProcess{}, pipeWriters: map[fileKey][]int{}, childrenOf: map[int][]int{},
		uncertain: shimUncertain}
	for _, processID := range processIDs {
		processNamespace, processNamespaceError := readFileKey(processPath(procRoot, processID, "ns/pid"))
		if processNamespaceError != nil {
			snapshot.uncertain = snapshot.uncertain || !processVanished(processNamespaceError)
			continue
		}
		if processNamespace != containerNamespace {
			continue
		}
		statFields, statError := readProcessStat(procRoot, processID)
		if statError != nil {
			snapshot.uncertain = snapshot.uncertain || !processVanished(statError)
			continue
		}
		if statFields.state == processStateZombie || statFields.state == processStateDead {
			continue
		}
		process := &execProcess{processID: processID, parentID: statFields.parentID, sessionID: statFields.sessionID,
			startTicks: statFields.startTicks, marked: processHasMarker(procRoot, processID, identity.Marker)}
		writtenKeys, writtenUncertain, writtenError := listDescriptorKeys(procRoot, processID, true)
		snapshot.uncertain = snapshot.uncertain || writtenUncertain || writtenError != nil
		for _, writtenKey := range writtenKeys {
			if shimPipes[writtenKey] {
				process.writtenPipes = append(process.writtenPipes, writtenKey)
				snapshot.pipeWriters[writtenKey] = append(snapshot.pipeWriters[writtenKey], processID)
			}
		}
		snapshot.processes[processID] = process
		snapshot.childrenOf[statFields.parentID] = append(snapshot.childrenOf[statFields.parentID], processID)
	}
	return snapshot, nil
}

// findFirstExecProcess returns the exec's first process: the runtime's PID while it still has the recorded
// start time, otherwise (no PID reported) the marked process whose parent is the shim. 0 means none.
func (snapshot *execProcessSnapshot) findFirstExecProcess(identity execTerminationIdentity) int {
	if identity.RuntimeProcessID > 0 {
		runtimeProcess := snapshot.processes[identity.RuntimeProcessID]
		if runtimeProcess != nil && runtimeProcess.startTicks == identity.RuntimeProcessStartTicks {
			return runtimeProcess.processID
		}
		return 0
	}
	for _, childID := range snapshot.childrenOf[identity.ShimProcessID] {
		if child := snapshot.processes[childID]; child.marked && child.startTicks >= identity.ExecStartTicks {
			return childID
		}
	}
	return 0
}

// anchoredSessionIDs returns the sessions the exec owns: the first process's while it lives, and that of
// every marked process that is not its own session leader. A live member anchors a session against PID reuse.
// The container init's session is never one of them.
func (snapshot *execProcessSnapshot) anchoredSessionIDs(firstProcessID int, initProcessID int) map[int]bool {
	sessionIDs := map[int]bool{}
	if firstProcess := snapshot.processes[firstProcessID]; firstProcess != nil {
		sessionIDs[firstProcess.sessionID] = true
	}
	for _, process := range snapshot.processes {
		if process.marked && process.sessionID != process.processID {
			sessionIDs[process.sessionID] = true
		}
	}
	if initProcess := snapshot.processes[initProcessID]; initProcess != nil {
		delete(sessionIDs, initProcess.sessionID)
	}
	return sessionIDs
}

// selectExecTerminationSet returns the processes to terminate, ascending, and whether the container's init
// holds an exec pipe. Members are the anchored sessions' processes, every writer of a pipe an associated
// process writes (unless an older process or the init writes it too), and their descendants.
func selectExecTerminationSet(snapshot *execProcessSnapshot, identity execTerminationIdentity) ([]int, bool) {
	firstProcessID := snapshot.findFirstExecProcess(identity)
	sessionIDs := snapshot.anchoredSessionIDs(firstProcessID, identity.ContainerInitProcessID)
	members := map[int]bool{}
	candidatePipes := map[fileKey]bool{}
	for _, process := range snapshot.processes {
		if process.processID == firstProcessID || sessionIDs[process.sessionID] {
			members[process.processID] = true
		}
		if process.marked || members[process.processID] {
			for _, writtenPipe := range process.writtenPipes {
				candidatePipes[writtenPipe] = true
			}
		}
	}
	initHoldsPipe := false
	for candidatePipe := range candidatePipes {
		if keepsPipe, holdsInit := snapshot.pipeBelongsToExec(candidatePipe, identity); holdsInit {
			initHoldsPipe = true
		} else if keepsPipe {
			for _, writerID := range snapshot.pipeWriters[candidatePipe] {
				members[writerID] = true
			}
		}
	}
	snapshot.addDescendants(members)
	delete(members, identity.ContainerInitProcessID)
	delete(members, identity.ShimProcessID)
	memberIDs := make([]int, 0, len(members))
	for memberID := range members {
		memberIDs = append(memberIDs, memberID)
	}
	sort.Ints(memberIDs)
	return memberIDs, initHoldsPipe
}

// pipeBelongsToExec decides one candidate pipe. A pipe the container's init writes is the container's, never
// the exec's (holdsInit); a pipe a process older than the exec also writes is dropped (keeps is false).
func (snapshot *execProcessSnapshot) pipeBelongsToExec(pipe fileKey, identity execTerminationIdentity) (keeps bool, holdsInit bool) {
	keeps = true
	for _, writerID := range snapshot.pipeWriters[pipe] {
		if writerID == identity.ContainerInitProcessID {
			return false, true
		}
		if snapshot.processes[writerID].startTicks < identity.ExecStartTicks {
			keeps = false
		}
	}
	return keeps, false
}

// addDescendants adds every process below a member, through parent links that exist now, to members.
func (snapshot *execProcessSnapshot) addDescendants(members map[int]bool) {
	pending := make([]int, 0, len(members))
	for memberID := range members {
		pending = append(pending, memberID)
	}
	for len(pending) > 0 {
		parentID := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		for _, childID := range snapshot.childrenOf[parentID] {
			if !members[childID] {
				members[childID] = true
				pending = append(pending, childID)
			}
		}
	}
}

// terminateExecProcessSet stops the exec's termination set: SIGSTOP pass by pass until the set stops
// growing (at most processTreeFreezePasses), then SIGKILL. A process is signalled only with the start
// time this read saw, so a reused PID is left alone.
func terminateExecProcessSet(procRoot string, identity execTerminationIdentity, signaller execProcessSignaller) (execTerminationOutcome, error) {
	return runExecProcessSweep(procRoot, identity, signaller, newExecSweepControl())
}

// runExecProcessSweep is terminateExecProcessSet under a control the stop sequence can abandon it with: once
// abandoned the sweep sends no further signal and records nothing.
func runExecProcessSweep(procRoot string, identity execTerminationIdentity, signaller execProcessSignaller,
	control *execSweepControl) (execTerminationOutcome, error) {
	var outcome execTerminationOutcome
	var readError error
	for pass := 0; pass < processTreeFreezePasses && !control.isAbandoned(); pass++ {
		snapshot, snapshotError := readExecProcessSnapshot(procRoot, identity)
		if snapshotError != nil {
			readError = snapshotError
			break
		}
		memberIDs, initHoldsPipe := selectExecTerminationSet(snapshot, identity)
		outcome.CleanupIncomplete = outcome.CleanupIncomplete || initHoldsPipe || snapshot.uncertain
		grew := false
		for _, memberID := range memberIDs {
			if !control.hasStopped(memberID) {
				grew = true
				outcome.CleanupIncomplete = control.signal(signaller, memberID, snapshot.processes[memberID].startTicks, syscall.SIGSTOP) ||
					outcome.CleanupIncomplete
			}
		}
		if !grew {
			break
		}
	}
	outcome.CleanupIncomplete = control.killStopped(signaller) || outcome.CleanupIncomplete
	return outcome, readError
}

// execProcessesRemain reports whether any process of the termination set still runs; /proc that cannot
// be read counts as remaining, so cleanup is never reported complete without looking.
func execProcessesRemain(procRoot string, identity execTerminationIdentity) bool {
	snapshot, snapshotError := readExecProcessSnapshot(procRoot, identity)
	if snapshotError != nil {
		return true
	}
	memberIDs, _ := selectExecTerminationSet(snapshot, identity)
	return len(memberIDs) > 0
}
