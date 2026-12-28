// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// server_shutdown_test.go checks how the server process waits for the leadership handover (M377).
package main

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
)

// serverProcessDeadline bounds every wait for a server process or its handover.
const serverProcessDeadline = 30 * time.Second

// closeRecordingStore remembers that it was closed.
type closeRecordingStore struct {
	store.StateStore
	closed atomic.Bool // closed is set by Close.
}

// Close records the call and closes the store.
func (recording *closeRecordingStore) Close() error {
	recording.closed.Store(true)
	return recording.StateStore.Close()
}

// lockedOutput collects what a server process prints.
type lockedOutput struct {
	mutex sync.Mutex      // mutex guards text.
	text  strings.Builder // text is what was printed.
}

// Write appends output of the process.
func (output *lockedOutput) Write(data []byte) (int, error) {
	output.mutex.Lock()
	defer output.mutex.Unlock()
	return output.text.Write(data)
}

// String returns what was printed.
func (output *lockedOutput) String() string {
	output.mutex.Lock()
	defer output.mutex.Unlock()
	return output.text.String()
}

// serverProcess is one running "cca server".
type serverProcess struct {
	command *exec.Cmd     // command is the process.
	output  *lockedOutput // output is its stdout and stderr.
	exited  chan struct{} // exited is closed when the process has ended.
}

// newServerTLSArguments issues a server certificate into a temporary directory and returns its
// flags, so the server writes nothing under /etc/ccattler.
func newServerTLSArguments(t *testing.T) []string {
	t.Helper()
	certificateAuthority, caError := security.NewCertificateAuthority(security.ClusterIdentityCertificateAuthority, time.Hour)
	if caError != nil {
		t.Fatal(caError)
	}
	issued, issueError := certificateAuthority.IssueCertificate(security.IssueCertificateRequest{CommonName: "ccattler-server",
		Usage: security.UsageServer, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, TTL: time.Hour})
	if issueError != nil {
		t.Fatal(issueError)
	}
	directory := t.TempDir()
	return []string{
		"--cert", writeClusterPKITestFile(t, directory, "server.pem", issued.CertificatePEM),
		"--key", writeClusterPKITestFile(t, directory, "server-key.pem", issued.PrivateKeyPEM),
		"--ca", writeClusterPKITestFile(t, directory, "ca.pem", certificateAuthority.CACertificatePEM()),
	}
}

// startServerProcess runs "cca server" with a home directory of its own; the test's cleanup
// kills it if it still runs.
func startServerProcess(t *testing.T, arguments ...string) *serverProcess {
	t.Helper()
	binaryPath := os.Getenv(ccaTestBinaryEnvironmentVariable)
	if binaryPath == "" {
		t.Fatal("the cca binary TestMain builds is not set (" + ccaTestBinaryEnvironmentVariable + ")")
	}
	server := &serverProcess{output: &lockedOutput{}, exited: make(chan struct{})}
	server.command = exec.Command(binaryPath, append([]string{"server"}, arguments...)...) //nolint:gosec // test binary
	server.command.Env = append(os.Environ(), "HOME="+t.TempDir())
	server.command.Stdout, server.command.Stderr = server.output, server.output
	if startError := server.command.Start(); startError != nil {
		t.Fatal(startError)
	}
	go func() { _ = server.command.Wait(); close(server.exited) }()
	t.Cleanup(func() {
		_ = server.command.Process.Kill()
		<-server.exited
	})
	return server
}

// waitFor polls condition until it holds, and fails when the process ends or time runs out.
func (server *serverProcess) waitFor(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := time.After(serverProcessDeadline)
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for !condition() {
		select {
		case <-server.exited:
			if condition() { // all output is in once the process was waited for
				return
			}
			t.Fatalf("the server ended while waiting for %s:\n%s", what, server.output.String())
		case <-deadline:
			t.Fatalf("timed out waiting for %s:\n%s", what, server.output.String())
		case <-ticker.C:
		}
	}
}

// waitForOutput waits until the process has printed text.
func (server *serverProcess) waitForOutput(t *testing.T, text string) {
	t.Helper()
	server.waitFor(t, "\""+text+"\"", func() bool { return strings.Contains(server.output.String(), text) })
}

// signalTerminate sends SIGTERM.
func (server *serverProcess) signalTerminate(t *testing.T) {
	t.Helper()
	if signalError := server.command.Process.Signal(syscall.SIGTERM); signalError != nil {
		t.Fatalf("signal the server: %v\n%s", signalError, server.output.String())
	}
}

// waitExit waits for the process to end within limit and returns its wait status.
func (server *serverProcess) waitExit(t *testing.T, limit time.Duration) syscall.WaitStatus {
	t.Helper()
	select {
	case <-server.exited:
	case <-time.After(limit):
		t.Fatalf("the server did not end within %s:\n%s", limit, server.output.String())
	}
	status, isWaitStatus := server.command.ProcessState.Sys().(syscall.WaitStatus)
	if !isWaitStatus {
		t.Fatal("no wait status")
	}
	return status
}

// TestServerExitsAtOnceWhenControllersHang: spec leader-election, "Process exit".
func TestServerExitsAtOnceWhenControllersHang(t *testing.T) {
	recording := &closeRecordingStore{StateStore: store.NewMemoryStore()}
	exits := make(chan int, 1)
	var closedAtExit atomic.Bool

	electionEnded := runElectionInBackground(context.Background(), recording,
		func(context.Context) error { return controllers.ErrControllersStillRunning },
		func(status int) {
			closedAtExit.Store(recording.closed.Load())
			exits <- status
		})

	select {
	case status := <-exits:
		if status != 0 {
			t.Errorf("exit status = %d, want 0: the stop was asked for", status)
		}
	case <-time.After(serverProcessDeadline):
		t.Fatal("the process did not exit")
	}
	if closedAtExit.Load() {
		t.Error("the store was closed before the exit")
	}
	<-electionEnded // the fake exit returns, the real one does not
}

// TestServerDoesNotExitAtOnceAfterNormalElectionEnd: only controllers that still run end the process early.
func TestServerDoesNotExitAtOnceAfterNormalElectionEnd(t *testing.T) {
	for name, electionError := range map[string]error{"cancelled": context.Canceled, "other": errors.New("broken"), "none": nil} {
		t.Run(name, func(t *testing.T) {
			memoryStore := store.NewMemoryStore()
			defer func() { _ = memoryStore.Close() }()
			electionEnded := runElectionInBackground(context.Background(), memoryStore,
				func(context.Context) error { return electionError },
				func(status int) { t.Errorf("exit(%d) was called", status) })
			select {
			case <-electionEnded:
			case <-time.After(serverProcessDeadline):
				t.Fatal("the end of the election was not reported")
			}
		})
	}
}

// failingScanStore is a store whose scans fail, so the startup migration keeps retrying.
type failingScanStore struct {
	store.StateStore
	scanned chan struct{} // scanned receives each attempt that fits.
}

// Scan fails.
func (failing failingScanStore) Scan(context.Context, string) ([]store.Fact, error) {
	select {
	case failing.scanned <- struct{}{}:
	default:
	}
	return nil, errors.New("injected scan error")
}

// TestServerStopsWhileStartupMigrationRetries: design D4, a signal before the election ever ran.
func TestServerStopsWhileStartupMigrationRetries(t *testing.T) {
	memoryStore := store.NewMemoryStore()
	defer func() { _ = memoryStore.Close() }()
	failing := failingScanStore{StateStore: memoryStore, scanned: make(chan struct{}, 1)}
	ctx, cancel := context.WithCancel(context.Background())
	electionEnded := runElectionInBackground(ctx, failing,
		func(context.Context) error { t.Error("the election ran"); return nil },
		func(status int) { t.Errorf("exit(%d) was called", status) })
	<-failing.scanned

	cancel()

	select {
	case <-electionEnded:
	case <-time.After(serverProcessDeadline):
		t.Fatal("the end of the election was not reported")
	}
}

// TestStoreIsClosedAfterHandover: spec leader-election, the process waits for the handover, with a limit.
func TestStoreIsClosedAfterHandover(t *testing.T) {
	t.Run("handover ends", func(t *testing.T) {
		recording := &closeRecordingStore{StateStore: store.NewMemoryStore()}
		electionEnded, returned := make(chan struct{}), make(chan struct{})
		go func() {
			closeStoreAfterHandover(recording, electionEnded, serverProcessDeadline)
			close(returned)
		}()
		select {
		case <-returned:
			t.Fatal("did not wait for the handover")
		case <-time.After(100 * time.Millisecond):
		}
		if recording.closed.Load() {
			t.Error("the store was closed during the handover")
		}
		close(electionEnded)
		<-returned
		if !recording.closed.Load() {
			t.Error("the store was not closed")
		}
	})
	t.Run("limit", func(t *testing.T) {
		recording := &closeRecordingStore{StateStore: store.NewMemoryStore()}
		started := time.Now()
		closeStoreAfterHandover(recording, make(chan struct{}), 50*time.Millisecond)
		if time.Since(started) < 50*time.Millisecond || !recording.closed.Load() {
			t.Errorf("returned after %s, closed %v", time.Since(started), recording.closed.Load())
		}
	})
}

// TestAPIOnlyServerStopsWithoutHandover: spec leader-election, "Server without controllers".
func TestAPIOnlyServerStopsWithoutHandover(t *testing.T) {
	recording := &closeRecordingStore{StateStore: store.NewMemoryStore()}
	closeStoreAfterHandover(recording, nil, time.Hour) // returns only if nothing is waited for
	if !recording.closed.Load() {
		t.Error("the store was not closed")
	}

	arguments := []string{"--store", "memory", "--api-only", "--listen", "127.0.0.1:0"}
	server := startServerProcess(t, append(arguments, newServerTLSArguments(t)...)...)
	server.waitForOutput(t, "Server running")
	server.signalTerminate(t)
	if status := server.waitExit(t, 5*time.Second); !status.Exited() || status.ExitStatus() != 0 {
		t.Errorf("wait status = %v:\n%s", status, server.output.String())
	}
}
