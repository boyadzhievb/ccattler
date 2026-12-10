// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

//go:build etcd_integration

// Package etcdtest starts a real single-member etcd for tests. Every file
// carries the etcd_integration build tag and only tests import it (M304 D3):
// production builds never compile it.
package etcdtest

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"testing"
	"time"

	clientv3 "go.etcd.io/etcd/client/v3"
)

// etcdBinaryEnvironmentVariable names the etcd binary a test run uses; etcd
// on PATH is the fallback.
const etcdBinaryEnvironmentVariable = "ETCD_BIN"

// etcdBinaryName is the binary looked up on PATH without ETCD_BIN.
const etcdBinaryName = "etcd"

// loopbackHost is the address every test etcd listens on.
const loopbackHost = "127.0.0.1"

// defaultMemberName names the etcd member when no WithName option is given.
const defaultMemberName = "etcdtest"

// etcdStartTimeout bounds how long a test etcd may take to answer.
const etcdStartTimeout = 30 * time.Second

// etcdDialTimeout bounds one client connection attempt to the test etcd.
const etcdDialTimeout = 3 * time.Second

// etcdReadinessPollInterval is the wait between readiness probes.
const etcdReadinessPollInterval = 100 * time.Millisecond

// etcdStartAttempts is how often Start tries: a port taken between choosing it
// and etcd binding it allows one retry with new ports (M304 design, failure cases).
const etcdStartAttempts = 2

// readinessProbeKey is the key the readiness probe reads.
const readinessProbeKey = "etcdtest-readiness-probe"

// TLSFiles are the files a TLS test etcd serves and trusts.
type TLSFiles struct {
	ServingCertificatePath string // the certificate etcd serves to clients
	ServingKeyPath         string // the private key of the serving certificate
	TrustedCAPath          string // the only CA etcd accepts client certificates from
}

// serverSettings collects what the options choose.
type serverSettings struct {
	memberName      string      // the etcd member name
	tlsFiles        *TLSFiles   // nil serves plain HTTP; else HTTPS with client certificate auth
	clientTLSConfig *tls.Config // the client configuration for readiness and Client, with TLS
}

// Option changes how Start runs etcd.
type Option func(settings *serverSettings)

// WithName sets the etcd member name.
func WithName(memberName string) Option {
	return func(settings *serverSettings) { settings.memberName = memberName }
}

// WithTLS serves the client URL over HTTPS with client certificate auth
// against files.TrustedCAPath. clientTLSConfig is what the readiness probe and
// Client use to connect.
func WithTLS(files TLSFiles, clientTLSConfig *tls.Config) Option {
	return func(settings *serverSettings) {
		settings.tlsFiles = &files
		settings.clientTLSConfig = clientTLSConfig
	}
}

// Server is one running test etcd. The test's cleanup closes its client and
// kills the process, then waits until it has exited.
type Server struct {
	clientURL   string           // the URL clients connect to
	client      *clientv3.Client // a client connected to clientURL
	etcdCommand *exec.Cmd        // the etcd process
}

// ClientURL returns the URL clients connect to.
func (server *Server) ClientURL() string {
	return server.clientURL
}

// Client returns a client connected to the server; the cleanup closes it.
func (server *Server) Client() *clientv3.Client {
	return server.client
}

// lockedBuffer collects etcd's stderr; exec writes it from its own goroutine.
type lockedBuffer struct {
	mutex  sync.Mutex   // guards output
	output bytes.Buffer // everything etcd wrote to stderr
}

// Write appends to the buffer under the lock.
func (buffer *lockedBuffer) Write(data []byte) (int, error) {
	buffer.mutex.Lock()
	defer buffer.mutex.Unlock()
	return buffer.output.Write(data)
}

// String returns everything written so far.
func (buffer *lockedBuffer) String() string {
	buffer.mutex.Lock()
	defer buffer.mutex.Unlock()
	return buffer.output.String()
}

// resolveEtcdBinary returns ETCD_BIN, else etcd found on PATH, else an error
// naming ETCD_BIN. The lookups are parameters so the missing case is testable.
func resolveEtcdBinary(lookupEnvironment func(string) string, lookPath func(string) (string, error)) (string, error) {
	if configuredBinary := lookupEnvironment(etcdBinaryEnvironmentVariable); configuredBinary != "" {
		return configuredBinary, nil
	}
	foundBinary, lookupError := lookPath(etcdBinaryName)
	if lookupError != nil {
		return "", fmt.Errorf("etcd_integration needs an etcd binary: set %s or put %s on PATH (%v)",
			etcdBinaryEnvironmentVariable, etcdBinaryName, lookupError)
	}
	return foundBinary, nil
}

// Start starts a single-member etcd on loopback ports with a temporary data
// directory and returns it once it answers. A missing binary fails the test;
// it never skips. A failed start is retried once with new ports.
func Start(tb testing.TB, options ...Option) *Server {
	tb.Helper()
	settings := serverSettings{memberName: defaultMemberName}
	for _, option := range options {
		option(&settings)
	}
	etcdBinary, resolveError := resolveEtcdBinary(os.Getenv, exec.LookPath)
	if resolveError != nil {
		tb.Fatalf("%v", resolveError)
	}
	var lastStartError error
	for attempt := 1; attempt <= etcdStartAttempts; attempt++ {
		server, startError := startEtcdProcess(tb, etcdBinary, settings)
		if startError == nil {
			return server
		}
		lastStartError = startError
		tb.Logf("etcd start attempt %d of %d failed: %v", attempt, etcdStartAttempts, startError)
	}
	tb.Fatalf("etcd did not start: %v", lastStartError)
	return nil
}

// startEtcdProcess runs etcd once on freshly chosen ports and waits until it
// answers. On failure the process is killed and its stderr is in the error.
func startEtcdProcess(tb testing.TB, etcdBinary string, settings serverSettings) (*Server, error) {
	clientScheme := "http"
	if settings.tlsFiles != nil {
		clientScheme = "https"
	}
	clientPort, clientPortError := freeLoopbackPort()
	peerPort, peerPortError := freeLoopbackPort()
	if portError := errors.Join(clientPortError, peerPortError); portError != nil {
		return nil, portError
	}
	clientURL := clientScheme + "://" + net.JoinHostPort(loopbackHost, clientPort)
	peerURL := "http://" + net.JoinHostPort(loopbackHost, peerPort)
	etcdArguments := []string{
		"--name", settings.memberName, "--data-dir", tb.TempDir(), "--log-level", "error",
		"--listen-client-urls", clientURL, "--advertise-client-urls", clientURL,
		"--listen-peer-urls", peerURL, "--initial-advertise-peer-urls", peerURL,
		"--initial-cluster", settings.memberName + "=" + peerURL,
	}
	if settings.tlsFiles != nil {
		etcdArguments = append(etcdArguments, "--cert-file", settings.tlsFiles.ServingCertificatePath,
			"--key-file", settings.tlsFiles.ServingKeyPath, "--trusted-ca-file", settings.tlsFiles.TrustedCAPath,
			"--client-cert-auth")
	}
	etcdCommand := exec.Command(etcdBinary, etcdArguments...) //nolint:gosec // test etcd binary chosen by the operator
	stderrOutput := &lockedBuffer{}
	etcdCommand.Stderr = stderrOutput
	if startError := etcdCommand.Start(); startError != nil {
		return nil, fmt.Errorf("start %s: %w", etcdBinary, startError)
	}
	processExited := make(chan struct{})
	go func() {
		_ = etcdCommand.Wait()
		close(processExited)
	}()
	stopProcess := func() {
		_ = etcdCommand.Process.Kill()
		<-processExited
	}
	etcdClient, readinessError := waitUntilEtcdAnswers(clientURL, settings.clientTLSConfig, processExited)
	if readinessError != nil {
		stopProcess()
		return nil, fmt.Errorf("etcd at %s: %w; stderr: %s", clientURL, readinessError, stderrOutput.String())
	}
	tb.Cleanup(stopProcess)
	tb.Cleanup(func() { _ = etcdClient.Close() })
	return &Server{clientURL: clientURL, client: etcdClient, etcdCommand: etcdCommand}, nil
}

// waitUntilEtcdAnswers polls until a client read succeeds, the process exits,
// or etcdStartTimeout passes, and returns the connected client.
func waitUntilEtcdAnswers(clientURL string, clientTLSConfig *tls.Config, processExited <-chan struct{}) (*clientv3.Client, error) {
	startDeadline := time.NewTimer(etcdStartTimeout)
	defer startDeadline.Stop()
	pollTicker := time.NewTicker(etcdReadinessPollInterval)
	defer pollTicker.Stop()
	var lastProbeError error
	for {
		etcdClient, probeError := probeEtcd(clientURL, clientTLSConfig)
		if probeError == nil {
			return etcdClient, nil
		}
		lastProbeError = probeError
		select {
		case <-processExited:
			return nil, fmt.Errorf("the etcd process exited before it answered (last probe: %w)", lastProbeError)
		case <-startDeadline.C:
			return nil, fmt.Errorf("no answer within %s (last probe: %w)", etcdStartTimeout, lastProbeError)
		case <-pollTicker.C:
		}
	}
}

// probeEtcd connects a client and reads one key; on success the client stays
// open for the caller, on failure it is closed.
func probeEtcd(clientURL string, clientTLSConfig *tls.Config) (*clientv3.Client, error) {
	etcdClient, clientError := clientv3.New(clientv3.Config{
		Endpoints: []string{clientURL}, DialTimeout: etcdDialTimeout, TLS: clientTLSConfig,
	})
	if clientError != nil {
		return nil, clientError
	}
	probeContext, cancelProbe := context.WithTimeout(context.Background(), etcdDialTimeout)
	defer cancelProbe()
	if _, getError := etcdClient.Get(probeContext, readinessProbeKey); getError != nil {
		_ = etcdClient.Close()
		return nil, getError
	}
	return etcdClient, nil
}

// freeLoopbackPort returns a loopback TCP port that was free a moment ago.
func freeLoopbackPort() (string, error) {
	listener, listenError := net.Listen("tcp", net.JoinHostPort(loopbackHost, "0"))
	if listenError != nil {
		return "", listenError
	}
	defer func() { _ = listener.Close() }()
	tcpAddress, isTCPAddress := listener.Addr().(*net.TCPAddr)
	if !isTCPAddress {
		return "", fmt.Errorf("listener address %v is not TCP", listener.Addr())
	}
	return strconv.Itoa(tcpAddress.Port), nil
}
