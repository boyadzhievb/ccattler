// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

//go:build etcd_integration

package etcdtest

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"runtime"
	"strings"
	"testing"
)

// harnessProbeKey is the key the start-and-stop test writes and reads back.
const harnessProbeKey = "etcdtest-probe"

// harnessProbeValue is the value the start-and-stop test writes.
const harnessProbeValue = "answered"

// recordingTB is a testing.TB that records Fatal, Error and Skip calls instead
// of failing the real test. Fatal and Skip end the calling goroutine through
// runtime.Goexit, as testing does, so Start must run in its own goroutine.
type recordingTB struct {
	testing.TB
	failureMessages []string // messages from Error, Errorf, Fatal and Fatalf
	skipped         bool     // whether any Skip method was called
}

// Errorf records a failure message.
func (recorder *recordingTB) Errorf(format string, arguments ...any) {
	recorder.failureMessages = append(recorder.failureMessages, fmt.Sprintf(format, arguments...))
}

// Error records a failure message.
func (recorder *recordingTB) Error(arguments ...any) {
	recorder.failureMessages = append(recorder.failureMessages, fmt.Sprint(arguments...))
}

// Fatalf records a failure message and ends the calling goroutine.
func (recorder *recordingTB) Fatalf(format string, arguments ...any) {
	recorder.Errorf(format, arguments...)
	runtime.Goexit()
}

// Fatal records a failure message and ends the calling goroutine.
func (recorder *recordingTB) Fatal(arguments ...any) {
	recorder.Error(arguments...)
	runtime.Goexit()
}

// Skip records a skip and ends the calling goroutine.
func (recorder *recordingTB) Skip(...any) {
	recorder.skipped = true
	runtime.Goexit()
}

// Skipf records a skip and ends the calling goroutine.
func (recorder *recordingTB) Skipf(string, ...any) {
	recorder.skipped = true
	runtime.Goexit()
}

// SkipNow records a skip and ends the calling goroutine.
func (recorder *recordingTB) SkipNow() {
	recorder.skipped = true
	runtime.Goexit()
}

// runStartWithRecorder calls Start with a recorder in its own goroutine and
// waits for it to return or end through Goexit.
func runStartWithRecorder(t *testing.T) *recordingTB {
	recorder := &recordingTB{TB: t}
	startDone := make(chan struct{})
	go func() {
		defer close(startDone)
		Start(recorder)
	}()
	<-startDone
	return recorder
}

// TestEtcdHarnessRefusesMissingBinary: with no ETCD_BIN and no etcd on PATH,
// the harness fails the test with a message naming ETCD_BIN and never skips
// (spec fact-store-contract, scenario "No etcd binary").
func TestEtcdHarnessRefusesMissingBinary(t *testing.T) {
	t.Run("resolve", func(t *testing.T) {
		emptyEnvironment := func(string) string { return "" }
		nothingOnPath := func(string) (string, error) { return "", errors.New("not found") }
		_, resolveError := resolveEtcdBinary(emptyEnvironment, nothingOnPath)
		if resolveError == nil || !strings.Contains(resolveError.Error(), etcdBinaryEnvironmentVariable) {
			t.Fatalf("resolveEtcdBinary without a binary: %v, want an error naming %s", resolveError, etcdBinaryEnvironmentVariable)
		}
	})
	t.Run("start", func(t *testing.T) {
		t.Setenv(etcdBinaryEnvironmentVariable, "")
		t.Setenv("PATH", t.TempDir())
		recorder := runStartWithRecorder(t)
		if recorder.skipped {
			t.Fatal("Start skipped the test, want a failure")
		}
		if len(recorder.failureMessages) == 0 || !strings.Contains(recorder.failureMessages[0], etcdBinaryEnvironmentVariable) {
			t.Fatalf("Start without a binary: failures %q, want one naming %s", recorder.failureMessages, etcdBinaryEnvironmentVariable)
		}
	})
}

// TestEtcdHarnessStartsAndStops: Start serves a working etcd on loopback, and
// the test's cleanup stops the process, which then no longer answers.
func TestEtcdHarnessStartsAndStops(t *testing.T) {
	var startedServer *Server
	t.Run("serve", func(t *testing.T) {
		startedServer = Start(t, WithName("harness-self-test"))
		ctx := context.Background()
		if _, putError := startedServer.Client().Put(ctx, harnessProbeKey, harnessProbeValue); putError != nil {
			t.Fatalf("put on the harness etcd: %v", putError)
		}
		getResponse, getError := startedServer.Client().Get(ctx, harnessProbeKey)
		if getError != nil || len(getResponse.Kvs) != 1 || string(getResponse.Kvs[0].Value) != harnessProbeValue {
			t.Fatalf("get on the harness etcd: %v %v, want %q", getResponse, getError, harnessProbeValue)
		}
		clientURL, parseError := url.Parse(startedServer.ClientURL())
		if parseError != nil || clientURL.Hostname() != loopbackHost {
			t.Fatalf("client URL %q is not on loopback (%v)", startedServer.ClientURL(), parseError)
		}
	})
	if startedServer == nil {
		t.Fatal("Start returned no server")
	}
	if startedServer.etcdCommand.ProcessState == nil {
		t.Fatal("the etcd process has not exited after the test's cleanup")
	}
	clientURL, _ := url.Parse(startedServer.ClientURL())
	if connection, dialError := net.Dial("tcp", clientURL.Host); dialError == nil {
		_ = connection.Close()
		t.Fatalf("etcd still answers at %s after the test's cleanup", clientURL.Host)
	}
}
