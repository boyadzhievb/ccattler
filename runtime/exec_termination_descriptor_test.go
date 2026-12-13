// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package runtime

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// guardPipeStandIns names the pipes of the recorded /proc tree; they are made as FIFOs at run time because
// git cannot store a FIFO.
var guardPipeStandIns = []string{"P1", "P2", "P4", "P5", "P6", "P7", "PO", "PI"}

// useFixtureDescriptorLinks makes the descriptor reader report a link that leads to a FIFO as an anonymous
// pipe (`pipe:[<inode>]`), as the kernel shows a live pipe, because the recorded trees can only hold links to
// named FIFOs. Every other link keeps its text. The reader is restored when the test ends.
func useFixtureDescriptorLinks(t *testing.T) {
	t.Helper()
	originalReadLink := descriptorReadLink
	t.Cleanup(func() { descriptorReadLink = originalReadLink })
	descriptorReadLink = func(path string) (string, error) {
		linkText, linkError := os.Readlink(path)
		if linkError != nil {
			return "", linkError
		}
		var statBuffer syscall.Stat_t
		if syscall.Stat(path, &statBuffer) == nil && statBuffer.Mode&syscall.S_IFMT == syscall.S_IFIFO {
			return fmt.Sprintf("%s%d]", anonymousPipeLinkPrefix, statBuffer.Ino), nil
		}
		return linkText, nil
	}
}

// buildGuardProcFixture copies the recorded /proc tree into a temporary directory and makes its pipe
// stand-ins real FIFOs, so the same links lead to files of the same type a live pipe has.
func buildGuardProcFixture(t *testing.T) string {
	t.Helper()
	useFixtureDescriptorLinks(t)
	copyRoot := filepath.Join(t.TempDir(), "proc")
	walkError := filepath.WalkDir(guardProcFixtureRoot, func(sourcePath string, entry fs.DirEntry, walkError error) error {
		if walkError != nil {
			return walkError
		}
		relativePath, _ := filepath.Rel(guardProcFixtureRoot, sourcePath)
		targetPath := filepath.Join(copyRoot, relativePath)
		switch {
		case entry.IsDir():
			return os.MkdirAll(targetPath, 0o750)
		case entry.Type()&fs.ModeSymlink != 0:
			linkTarget, linkError := os.Readlink(sourcePath)
			if linkError != nil {
				return linkError
			}
			return os.Symlink(linkTarget, targetPath) //nolint:gosec // copies the test's own fixture into a temporary directory
		default:
			content, readError := os.ReadFile(sourcePath) //nolint:gosec // test reads its own fixture
			if readError != nil {
				return readError
			}
			return os.WriteFile(targetPath, content, 0o600) //nolint:gosec // copies the test's own fixture into a temporary directory
		}
	})
	if walkError != nil {
		t.Fatalf("copy the recorded /proc tree: %v", walkError)
	}
	for _, pipeName := range guardPipeStandIns {
		if mkfifoError := unix.Mkfifo(filepath.Join(copyRoot, ".fixture", "pipe-"+pipeName), 0o600); mkfifoError != nil {
			t.Fatalf("mkfifo %s: %v", pipeName, mkfifoError)
		}
	}
	return copyRoot
}

// Identity of the exec every descriptor test below terminates.
const (
	descriptorTestMarker      = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" // descriptorTestMarker is the exec's marker
	descriptorTestExecTicks   = 4900                               // descriptorTestExecTicks is the exec's recorded start
	descriptorTestFirstTicks  = 5000                               // descriptorTestFirstTicks is the first process's start
	descriptorTestNewerTicks  = 5100                               // descriptorTestNewerTicks is a process newer than the exec
	descriptorReadOnlyFlags   = "0100000"                          // descriptorReadOnlyFlags is O_RDONLY in an fdinfo file
	descriptorReadWriteFlags  = "0100002"                          // descriptorReadWriteFlags is O_RDWR in an fdinfo file
	descriptorWriteOnlyFlags  = "0100001"                          // descriptorWriteOnlyFlags is O_WRONLY in an fdinfo file
	descriptorFirstProcessID  = 300                                // descriptorFirstProcessID is the exec's first process
	descriptorInitProcessID   = 200                                // descriptorInitProcessID is the container's init
	descriptorShimProcessID   = 100                                // descriptorShimProcessID is the container's shim
	descriptorNewerProcessID  = 310                                // descriptorNewerProcessID is a bystander newer than the exec
	descriptorControlProcess  = 320                                // descriptorControlProcess holds the exec's real pipe and must be killed
	descriptorSecondProcessID = 330                                // descriptorSecondProcessID is a second newer process
)

// descriptorTestIdentity is the identity of the exec in the trees built by procTreeBuilder.
func descriptorTestIdentity() execTerminationIdentity {
	return execTerminationIdentity{Marker: descriptorTestMarker, RuntimeProcessID: descriptorFirstProcessID,
		RuntimeProcessStartTicks: descriptorTestFirstTicks, ExecStartTicks: descriptorTestExecTicks,
		ContainerInitProcessID: descriptorInitProcessID, ShimProcessID: descriptorShimProcessID}
}

// procTreeBuilder writes a small recorded /proc tree in a temporary directory.
type procTreeBuilder struct {
	t    *testing.T // t fails the test on a write error
	root string     // root is the tree's directory
}

// newProcTreeBuilder returns a tree with the shim (host namespace), the init and the exec's first process.
func newProcTreeBuilder(t *testing.T) *procTreeBuilder {
	t.Helper()
	useFixtureDescriptorLinks(t)
	builder := &procTreeBuilder{t: t, root: filepath.Join(t.TempDir(), "proc")}
	for _, namespaceName := range []string{"ns-container", "ns-host"} {
		builder.write(filepath.Join(".fixture", namespaceName), "")
	}
	builder.addProcess(descriptorShimProcessID, "containerd-shim", 1, descriptorShimProcessID, 900, "ns-host", "")
	builder.addProcess(descriptorInitProcessID, "sleep", descriptorShimProcessID, descriptorInitProcessID, 1000, "ns-container", "")
	builder.addProcess(descriptorFirstProcessID, "sh", descriptorShimProcessID, descriptorFirstProcessID, descriptorTestFirstTicks,
		"ns-container", descriptorTestMarker)
	return builder
}

// write creates a file below the tree's root.
func (builder *procTreeBuilder) write(relativePath string, content string) {
	builder.t.Helper()
	targetPath := filepath.Join(builder.root, relativePath)
	if mkdirError := os.MkdirAll(filepath.Dir(targetPath), 0o750); mkdirError != nil {
		builder.t.Fatal(mkdirError)
	}
	if writeError := os.WriteFile(targetPath, []byte(content), 0o600); writeError != nil {
		builder.t.Fatal(writeError)
	}
}

// addProcess adds one live process in namespaceName with an optional exec marker.
func (builder *procTreeBuilder) addProcess(processID int, command string, parentID int, sessionID int, startTicks int,
	namespaceName string, marker string) {
	builder.t.Helper()
	prefix := strconv.Itoa(processID)
	builder.write(filepath.Join(prefix, "stat"), fmt.Sprintf("%d (%s) S %d %d %d 0 -1 4194560 0 0 0 0 0 0 0 0 20 0 1 0 %d 0 0\n",
		processID, command, parentID, processID, sessionID, startTicks))
	environment := "PATH=/usr/bin\x00"
	if marker != "" {
		environment += execMarkerVariable + "=" + marker + "\x00"
	}
	builder.write(filepath.Join(prefix, "environ"), environment)
	if mkdirError := os.MkdirAll(filepath.Join(builder.root, prefix, "ns"), 0o750); mkdirError != nil {
		builder.t.Fatal(mkdirError)
	}
	if linkError := os.Symlink(filepath.Join(builder.root, ".fixture", namespaceName), filepath.Join(builder.root, prefix, "ns", "pid")); linkError != nil {
		builder.t.Fatal(linkError)
	}
}

// hold gives processID a descriptor that leads to target, with the given fdinfo flags text ("" writes no fdinfo).
func (builder *procTreeBuilder) hold(processID int, descriptor int, target string, flags string) {
	builder.t.Helper()
	prefix := strconv.Itoa(processID)
	if mkdirError := os.MkdirAll(filepath.Join(builder.root, prefix, "fd"), 0o750); mkdirError != nil {
		builder.t.Fatal(mkdirError)
	}
	if linkError := os.Symlink(target, filepath.Join(builder.root, prefix, "fd", strconv.Itoa(descriptor))); linkError != nil {
		builder.t.Fatal(linkError)
	}
	if flags != "" {
		builder.write(filepath.Join(prefix, "fdinfo", strconv.Itoa(descriptor)), "pos:\t0\nflags:\t"+flags+"\nmnt_id:\t1\n")
	}
}

// makeFIFO creates a named pipe in the test's temporary directory and returns its path.
func makeFIFO(t *testing.T, name string) string {
	t.Helper()
	fifoPath := filepath.Join(t.TempDir(), name)
	if mkfifoError := unix.Mkfifo(fifoPath, 0o600); mkfifoError != nil {
		t.Fatalf("mkfifo %s: %v", name, mkfifoError)
	}
	return fifoPath
}

// addControlProcess adds the newer process that holds the exec's real FIFO for writing next to the first
// process, so a routine that signals nothing fails every descriptor case. It returns the FIFO's path.
func addControlProcess(t *testing.T, builder *procTreeBuilder) string {
	t.Helper()
	execPipe := makeFIFO(t, "exec-pipe")
	builder.hold(descriptorShimProcessID, 10, execPipe, descriptorReadOnlyFlags)
	builder.hold(descriptorFirstProcessID, 1, execPipe, descriptorWriteOnlyFlags)
	builder.addProcess(descriptorControlProcess, "yes", descriptorInitProcessID, descriptorControlProcess, descriptorTestNewerTicks+100,
		"ns-container", "")
	builder.hold(descriptorControlProcess, 1, execPipe, descriptorWriteOnlyFlags)
	return execPipe
}

// requireSignalledSet fails unless exactly the wanted processes were signalled and the incompleteness matches.
func requireSignalledSet(t *testing.T, builder *procTreeBuilder, wantSignalled []int, wantIncomplete bool) {
	t.Helper()
	recordingSignaller := &recordingExecSignaller{}
	outcome, terminateError := terminateExecProcessSet(builder.root, descriptorTestIdentity(), recordingSignaller)
	if terminateError != nil {
		t.Fatalf("terminateExecProcessSet: %v", terminateError)
	}
	signalled := map[int]bool{}
	for _, record := range recordingSignaller.records {
		signalled[record.processID] = true
	}
	var gotSignalled []int
	for processID := range signalled {
		gotSignalled = append(gotSignalled, processID)
	}
	sort.Ints(gotSignalled)
	sort.Ints(wantSignalled)
	if fmt.Sprint(gotSignalled) != fmt.Sprint(wantSignalled) {
		t.Errorf("signalled processes %v, want %v", gotSignalled, wantSignalled)
	}
	if outcome.CleanupIncomplete != wantIncomplete {
		t.Errorf("CleanupIncomplete=%v, want %v", outcome.CleanupIncomplete, wantIncomplete)
	}
}

// openAnonymousDescriptors opens a real inotify and a real epoll descriptor and returns their /proc/self/fd
// links. It fails the test unless both share device and inode, so the collision is real, never a stand-in.
func openAnonymousDescriptors(t *testing.T) (inotifyLink string, epollLink string) {
	t.Helper()
	inotifyDescriptor, inotifyError := unix.InotifyInit1(unix.IN_CLOEXEC)
	if inotifyError != nil {
		t.Skipf("inotify unavailable: %v", inotifyError)
	}
	t.Cleanup(func() { _ = unix.Close(inotifyDescriptor) })
	epollDescriptor, epollError := unix.EpollCreate1(unix.EPOLL_CLOEXEC)
	if epollError != nil {
		t.Skipf("epoll unavailable: %v", epollError)
	}
	t.Cleanup(func() { _ = unix.Close(epollDescriptor) })
	inotifyLink = "/proc/self/fd/" + strconv.Itoa(inotifyDescriptor)
	epollLink = "/proc/self/fd/" + strconv.Itoa(epollDescriptor)
	inotifyKey, _, inotifyKeyError := readFIFOKey(inotifyLink)
	epollKey, _, epollKeyError := readFIFOKey(epollLink)
	if inotifyKeyError != nil || epollKeyError != nil || inotifyKey != epollKey {
		t.Fatalf("inotify %+v (%v) and epoll %+v (%v) do not share device and inode: the collision cannot be tested here",
			inotifyKey, inotifyKeyError, epollKey, epollKeyError)
	}
	return inotifyLink, epollLink
}

// TestExecTerminationAnonymousDescriptorsAreNotPipes: spec exec-output-capture, "Another exec and the
// container are not touched". The shim's read-only inotify descriptor and a read-write epoll descriptor share
// one device and inode. Neither a newer process nor the container's init holding that identity is a pipe
// writer: the newer process gets no signal and the init causes no false incomplete.
func TestExecTerminationAnonymousDescriptorsAreNotPipes(t *testing.T) {
	inotifyLink, epollLink := openAnonymousDescriptors(t)
	t.Run("newer process", func(t *testing.T) {
		builder := newProcTreeBuilder(t)
		addControlProcess(t, builder)
		builder.hold(descriptorShimProcessID, 11, inotifyLink, descriptorReadOnlyFlags)
		builder.hold(descriptorFirstProcessID, 3, epollLink, descriptorReadWriteFlags)
		builder.addProcess(descriptorNewerProcessID, "epoll-user", descriptorInitProcessID, descriptorNewerProcessID,
			descriptorTestNewerTicks, "ns-container", "")
		builder.hold(descriptorNewerProcessID, 3, epollLink, descriptorReadWriteFlags)
		requireSignalledSet(t, builder, []int{descriptorFirstProcessID, descriptorControlProcess}, false)
	})
	t.Run("init holds the identity", func(t *testing.T) {
		builder := newProcTreeBuilder(t)
		addControlProcess(t, builder)
		builder.hold(descriptorShimProcessID, 11, inotifyLink, descriptorReadOnlyFlags)
		builder.hold(descriptorFirstProcessID, 3, epollLink, descriptorReadWriteFlags)
		builder.hold(descriptorInitProcessID, 3, epollLink, descriptorReadWriteFlags)
		requireSignalledSet(t, builder, []int{descriptorFirstProcessID, descriptorControlProcess}, false)
	})
}

// TestExecTerminationRegularFileIsNotAPipe: spec exec-output-capture, "Another exec and the container are not
// touched". A regular file the shim holds read-only and the first process and a newer process hold for writing
// is never a pipe: only the exec's real FIFO writer is signalled in addition to the first process.
func TestExecTerminationRegularFileIsNotAPipe(t *testing.T) {
	builder := newProcTreeBuilder(t)
	addControlProcess(t, builder)
	regularFile := filepath.Join(t.TempDir(), "shared.log")
	if writeError := os.WriteFile(regularFile, nil, 0o600); writeError != nil {
		t.Fatal(writeError)
	}
	builder.hold(descriptorShimProcessID, 11, regularFile, descriptorReadOnlyFlags)
	builder.hold(descriptorFirstProcessID, 3, regularFile, descriptorWriteOnlyFlags)
	builder.addProcess(descriptorNewerProcessID, "logger", descriptorInitProcessID, descriptorNewerProcessID, descriptorTestNewerTicks,
		"ns-container", "")
	builder.hold(descriptorNewerProcessID, 3, regularFile, descriptorWriteOnlyFlags)
	requireSignalledSet(t, builder, []int{descriptorFirstProcessID, descriptorControlProcess}, false)
}

// TestExecTerminationUncertainDescriptorNeverWidensTheSet: spec exec-output-capture, "Cleanup that cannot
// finish is reported, bounded". A FIFO descriptor of a newer process whose access cannot be established adds
// that process to nothing and makes the cleanup incomplete; a descriptor that vanished holds nothing and does not.
func TestExecTerminationUncertainDescriptorNeverWidensTheSet(t *testing.T) {
	testCases := []struct {
		name           string
		breakFdinfo    func(builder *procTreeBuilder, fdinfoPath string) // breakFdinfo replaces the second process's fdinfo
		vanishedLink   bool                                              // vanishedLink points the second process's descriptor at nothing
		wantIncomplete bool                                              // wantIncomplete is the expected CleanupIncomplete
	}{
		{name: "malformed flags", wantIncomplete: true, breakFdinfo: func(builder *procTreeBuilder, fdinfoPath string) {
			builder.write(fdinfoPath, "pos:\t0\nflags:\tzz\n")
		}},
		{name: "no flags line", wantIncomplete: true, breakFdinfo: func(builder *procTreeBuilder, fdinfoPath string) {
			builder.write(fdinfoPath, "pos:\t0\n")
		}},
		{name: "unreadable fdinfo", wantIncomplete: true, breakFdinfo: func(builder *procTreeBuilder, fdinfoPath string) {
			if removeError := os.Remove(filepath.Join(builder.root, fdinfoPath)); removeError != nil {
				builder.t.Fatal(removeError)
			}
			if mkdirError := os.Mkdir(filepath.Join(builder.root, fdinfoPath), 0o750); mkdirError != nil {
				builder.t.Fatal(mkdirError)
			}
		}},
		{name: "vanished descriptor", vanishedLink: true},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			builder := newProcTreeBuilder(t)
			addControlProcess(t, builder)
			secondPipe := makeFIFO(t, "second-pipe")
			builder.hold(descriptorShimProcessID, 11, secondPipe, descriptorReadOnlyFlags)
			builder.hold(descriptorFirstProcessID, 3, secondPipe, descriptorWriteOnlyFlags)
			builder.addProcess(descriptorSecondProcessID, "yes", descriptorInitProcessID, descriptorSecondProcessID, descriptorTestNewerTicks,
				"ns-container", "")
			target := secondPipe
			if testCase.vanishedLink {
				target = filepath.Join(t.TempDir(), "gone")
			}
			builder.hold(descriptorSecondProcessID, 3, target, descriptorWriteOnlyFlags)
			if testCase.breakFdinfo != nil {
				testCase.breakFdinfo(builder, filepath.Join(strconv.Itoa(descriptorSecondProcessID), "fdinfo", "3"))
			}
			requireSignalledSet(t, builder, []int{descriptorFirstProcessID, descriptorControlProcess}, testCase.wantIncomplete)
		})
	}
}
