// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

//go:build etcd_integration

package main

import (
	"context"
	"io"
	"net"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/store/etcdtest"
)

// shutdownTestStorePrefix is the etcd prefix of the server processes under test.
const shutdownTestStorePrefix = "/shutdown-test/"

// openShutdownTestStore opens the test's own view of the servers' facts.
func openShutdownTestStore(t *testing.T, clientURL string) store.StateStore {
	t.Helper()
	factStore, openError := store.NewEtcdStore(store.EtcdStoreConfig{Endpoints: []string{clientURL}, KeyPrefix: shutdownTestStorePrefix})
	if openError != nil {
		t.Fatal(openError)
	}
	t.Cleanup(func() { _ = factStore.Close() })
	return factStore
}

// newRootKeyFile writes a secret root key for the servers of one test.
func newRootKeyFile(t *testing.T) string {
	t.Helper()
	rootKeyPath := filepath.Join(t.TempDir(), "secret-root.key")
	if generateError := security.GenerateSecretRootKeyFile(rootKeyPath); generateError != nil {
		t.Fatal(generateError)
	}
	return rootKeyPath
}

// startEtcdServerProcess runs a server on etcd and waits until its controllers started.
func startEtcdServerProcess(t *testing.T, endpoint, rootKeyPath, nodeID string) *serverProcess {
	t.Helper()
	arguments := []string{"--endpoints", endpoint, "--store-prefix", shutdownTestStorePrefix,
		"--secret-root-key", rootKeyPath, "--node-id", nodeID, "--listen", "127.0.0.1:0"}
	server := startServerProcess(t, append(arguments, newServerTLSArguments(t)...)...)
	server.waitForOutput(t, "Server running")
	return server
}

// leaseHolder returns the name in the holder key, "" when there is none.
func leaseHolder(factStore store.StateStore) string {
	holderFact, getError := factStore.Get(context.Background(), "leader/controlplane/holder")
	if getError != nil {
		return ""
	}
	return string(holderFact.Value)
}

// TestServerProcessReleasesLeadershipOnSIGTERM: spec leader-election, "Process stopped by its service manager".
func TestServerProcessReleasesLeadershipOnSIGTERM(t *testing.T) {
	etcdServer := etcdtest.Start(t)
	factStore := openShutdownTestStore(t, etcdServer.ClientURL())
	rootKeyPath := newRootKeyFile(t)
	first := startEtcdServerProcess(t, etcdServer.ClientURL(), rootKeyPath, "cp-first")
	first.waitForOutput(t, "controllers started (leader)")

	first.signalTerminate(t)
	status := first.waitExit(t, serverProcessDeadline)

	if !status.Exited() || status.ExitStatus() != 0 {
		t.Errorf("wait status = %v", status)
	}
	for _, key := range []string{"leader/controlplane", "leader/controlplane/holder"} {
		if fact, getError := factStore.Get(context.Background(), key); getError == nil {
			t.Errorf("%s = %q is left after the process exited:\n%s", key, fact.Value, first.output.String())
		}
	}
	second := startEtcdServerProcess(t, etcdServer.ClientURL(), rootKeyPath, "cp-second")
	started := time.Now()
	second.waitFor(t, "the second server to lead", func() bool { return leaseHolder(factStore) == "cp-second" })
	if waited := time.Since(started); waited > 4*time.Second {
		t.Errorf("the second server led only %s after it ran:\n%s", waited, second.output.String())
	}
}

// freezableProxy forwards connections to etcd until it is frozen; then no byte passes.
type freezableProxy struct {
	listener net.Listener  // listener accepts the server's connections.
	frozen   chan struct{} // frozen is closed to stop all forwarding.
	freeze   sync.Once     // freeze closes frozen once.
}

// startFreezableProxy listens on a loopback port and forwards to targetAddress.
func startFreezableProxy(t *testing.T, targetAddress string) *freezableProxy {
	t.Helper()
	listener, listenError := net.Listen("tcp", "127.0.0.1:0")
	if listenError != nil {
		t.Fatal(listenError)
	}
	proxy := &freezableProxy{listener: listener, frozen: make(chan struct{})}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			incoming, acceptError := listener.Accept()
			if acceptError != nil {
				return
			}
			outgoing, dialError := net.Dial("tcp", targetAddress)
			if dialError != nil {
				_ = incoming.Close()
				continue
			}
			t.Cleanup(func() { _ = incoming.Close(); _ = outgoing.Close() })
			go proxy.forward(outgoing, incoming)
			go proxy.forward(incoming, outgoing)
		}
	}()
	return proxy
}

// forward copies bytes until either side ends; once frozen it drops them.
func (proxy *freezableProxy) forward(destination io.Writer, source io.Reader) {
	buffer := make([]byte, 32*1024)
	for {
		count, readError := source.Read(buffer)
		select {
		case <-proxy.frozen:
		default:
			if _, writeError := destination.Write(buffer[:count]); writeError != nil {
				return
			}
		}
		if readError != nil {
			return
		}
	}
}

// TestSecondSignalEndsWaitingServer: spec leader-election, "Second signal".
func TestSecondSignalEndsWaitingServer(t *testing.T) {
	etcdServer := etcdtest.Start(t)
	etcdURL, parseError := url.Parse(etcdServer.ClientURL())
	if parseError != nil {
		t.Fatal(parseError)
	}
	proxy := startFreezableProxy(t, etcdURL.Host)
	server := startEtcdServerProcess(t, "http://"+proxy.listener.Addr().String(), newRootKeyFile(t), "cp-waiting")
	server.waitForOutput(t, "controllers started (leader)")
	proxy.freeze.Do(func() { close(proxy.frozen) })
	server.signalTerminate(t)
	server.waitForOutput(t, "Server shutting down")
	select {
	case <-server.exited:
		t.Fatalf("the server did not wait for the handover:\n%s", server.output.String())
	case <-time.After(500 * time.Millisecond):
	}

	server.signalTerminate(t)

	status := server.waitExit(t, 2*time.Second)
	if !status.Signaled() || status.Signal() != syscall.SIGTERM {
		t.Errorf("wait status = %v, want killed by the second SIGTERM:\n%s", status, server.output.String())
	}
	if strings.Contains(server.output.String(), "released leadership") {
		t.Error("the lease was released although etcd did not answer")
	}
}
