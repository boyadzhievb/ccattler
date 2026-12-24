// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package network

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/types"
)

// The limits of the spec (design.md D2), written out so the tests pin the numbers.
const (
	testForwarderClientLimit = 128
	testExternalTotalLimit   = 4096 // the external resolver, all clients together
	testClusterTotalLimit    = 512  // the control plane, all clients together
	testServerClientLimit    = 512
)

// Bounds of the flood tests: they end by themselves far below a crash.
const (
	testFloodDuration       = 2 * time.Second        // how long a flood lasts
	testFloodSenders        = 4                      // goroutines that flood
	testFloodSampleInterval = 5 * time.Millisecond   // how often goroutines are counted
	testGoroutineStop       = 3000                   // growth that ends a flood at once
	testGoroutineSlack      = 100                    // growth a bounded process may show
	testRetryInterval       = 100 * time.Millisecond // resend time of a lookup
	testFloodRetryInterval  = 10 * time.Millisecond  // resend time of a lookup during a flood
	testAnswerWait          = 5 * time.Second        // bound for a retried lookup
	testSendBatch           = 32                     // queries sent before the mock catches up
	testStackDumpSize       = 16 << 20               // holds the stacks of the largest flood
)

// dialDNSClientFrom returns a UDP socket to address bound to the loopback
// address localIP. It skips where the host has no such address (Darwin).
func dialDNSClientFrom(t *testing.T, localIP string, address string) *net.UDPConn {
	t.Helper()
	remoteAddress, resolveError := net.ResolveUDPAddr("udp", address)
	if resolveError != nil {
		t.Fatalf("resolve %s: %v", address, resolveError)
	}
	connection, dialError := net.DialUDP("udp", &net.UDPAddr{IP: net.ParseIP(localIP)}, remoteAddress)
	if dialError != nil {
		t.Skipf("no loopback address %s on this host: %v", localIP, dialError)
	}
	t.Cleanup(func() { _ = connection.Close() })
	return connection
}

// readDNSReply reads one reply within wait; nil when none comes.
func readDNSReply(connection *net.UDPConn, wait time.Duration) []byte {
	_ = connection.SetReadDeadline(time.Now().Add(wait))
	buffer := make([]byte, testMaxDatagramSize)
	bytesRead, readError := connection.Read(buffer)
	if readError != nil {
		return nil
	}
	return buffer[:bytesRead]
}

// askDNSWithRetry resends a query until a reply comes, as a resolver does;
// a flooded socket drops packets.
func askDNSWithRetry(t *testing.T, connection *net.UDPConn, query []byte) []byte {
	t.Helper()
	deadline := time.Now().Add(testAnswerWait)
	for time.Now().Before(deadline) {
		if _, writeError := connection.Write(query); writeError != nil {
			t.Fatalf("write query: %v", writeError)
		}
		if reply := readDNSReply(connection, testRetryInterval); reply != nil {
			return reply
		}
	}
	t.Fatal("no reply to a resent query")
	return nil
}

// startDNSFlood repeats query from each client until stop is called; stop
// returns when the senders have ended.
func startDNSFlood(clients []*net.UDPConn, query []byte) (stop func()) {
	var senders sync.WaitGroup
	var stopped atomic.Bool
	for _, client := range clients {
		senders.Add(1)
		go func() {
			defer senders.Done()
			for !stopped.Load() {
				_, _ = client.Write(query)
			}
		}()
	}
	return func() {
		stopped.Store(true)
		senders.Wait()
	}
}

// liveGoroutines counts the goroutines that exist. runtime.NumGoroutine can add
// thousands of ended ones while the GC moves their list; a stack dump does not.
func liveGoroutines() int {
	stacks := make([]byte, testStackDumpSize)
	dump := stacks[:runtime.Stack(stacks, true)]
	return bytes.Count(dump, []byte("\n\ngoroutine ")) + 1
}

// watchGoroutines counts goroutines for the flood's duration and returns the
// highest count; it returns early when the count passes limit.
func watchGoroutines(limit int) int {
	highest := liveGoroutines()
	ticker := time.NewTicker(testFloodSampleInterval)
	defer ticker.Stop()
	end := time.After(testFloodDuration)
	for {
		select {
		case <-end:
			return highest
		case <-ticker.C:
			// The cheap count only says when a dump is worth taking.
			if runtime.NumGoroutine() > highest {
				highest = max(highest, liveGoroutines())
			}
			if highest > limit {
				return highest
			}
		}
	}
}

// floodClients dials the flooding sockets, all from one client address.
func floodClients(t *testing.T, address string) []*net.UDPConn {
	t.Helper()
	clients := make([]*net.UDPConn, testFloodSenders)
	for index := range clients {
		clients[index] = dialDNSClientFrom(t, "127.0.0.2", address)
	}
	return clients
}

// Not parallel: it counts the goroutines of the whole test process.
func TestDNSForwarder_CachedFloodStaysBounded(t *testing.T) {
	upstream := startTypedDNSUpstream(t)
	forwarderAddress := startTestDNSForwarder(t, upstream.address, upstream.address)
	askDNS(t, forwarderAddress, buildDNSARecordQuery(1, "web.cca.local")) // fills the cache

	clients := floodClients(t, forwarderAddress)
	other := dialDNSClientFrom(t, "127.0.0.3", forwarderAddress)
	baseline := liveGoroutines()
	stopFlood := startDNSFlood(clients, buildDNSARecordQuery(2, "web.cca.local"))
	defer stopFlood()

	// Another client's lookup runs during the flood.
	answered := make(chan []byte, 1)
	go func() {
		deadline := time.Now().Add(testFloodDuration)
		for time.Now().Before(deadline) {
			_, _ = other.Write(buildDNSARecordQuery(3, "web.cca.local"))
			// The kernel drops most packets of a flooded socket: ask often.
			if reply := readDNSReply(other, testFloodRetryInterval); reply != nil {
				answered <- reply
				return
			}
		}
		answered <- nil
	}()
	highest := watchGoroutines(baseline + testGoroutineStop)
	reply := <-answered
	stopFlood()

	if grown := highest - baseline - testFloodSenders - 1; grown > testGoroutineSlack {
		t.Errorf("goroutines grew by %d during the flood, want at most %d", grown, testGoroutineSlack)
	}
	if reply == nil {
		t.Error("another client got no reply for the cached name during the flood")
	} else if checkError := checkDNSReplyType(reply, testRecordTypeA, 1); checkError != nil {
		t.Error(checkError)
	}
}

// slowDNSResolver holds every lookup until release is closed and records how
// many were in work at once.
type slowDNSResolver struct {
	release <-chan struct{} // closed to let lookups return
	mutex   sync.Mutex      // protects inWork and highest
	inWork  int             // lookups in progress
	highest int             // most lookups in progress at once
}

// ResolveVIP waits for release and returns one address for every name.
func (resolver *slowDNSResolver) ResolveVIP(ctx context.Context, _ string) (string, error) {
	resolver.mutex.Lock()
	resolver.inWork++
	resolver.highest = max(resolver.highest, resolver.inWork)
	resolver.mutex.Unlock()
	defer func() {
		resolver.mutex.Lock()
		resolver.inWork--
		resolver.mutex.Unlock()
	}()
	select {
	case <-resolver.release:
		return "10.200.0.1", nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// ResolveHostname knows no hostname.
func (resolver *slowDNSResolver) ResolveHostname(context.Context, string) (string, error) {
	return "", fmt.Errorf("no hostname")
}

// ResolveEndpoints knows no endpoint.
func (resolver *slowDNSResolver) ResolveEndpoints(context.Context, string) ([]types.Endpoint, error) {
	return nil, nil
}

// highestInWork returns the most lookups that were in progress at once.
func (resolver *slowDNSResolver) highestInWork() int {
	resolver.mutex.Lock()
	defer resolver.mutex.Unlock()
	return resolver.highest
}

// Not parallel: it counts the goroutines of the whole test process.
func TestDNSServerFloodStaysBounded(t *testing.T) {
	release := make(chan struct{})
	resolver := &slowDNSResolver{release: release}
	dnsServer := NewDNSServer(resolver, "127.0.0.1:0")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = dnsServer.Start(ctx) }()
	serverAddress := waitForListenPort(t, dnsServer.ListenPort)

	clients := floodClients(t, serverAddress)
	baseline := liveGoroutines()
	stopFlood := startDNSFlood(clients, buildDNSARecordQuery(1, "web.cca.local"))
	highest := watchGoroutines(baseline + testGoroutineStop)
	stopFlood()

	if grown := highest - baseline - testFloodSenders; grown > testServerClientLimit+testGoroutineSlack {
		t.Errorf("goroutines grew by %d during the flood, want at most %d",
			grown, testServerClientLimit+testGoroutineSlack)
	}
	if inWork := resolver.highestInWork(); inWork != testServerClientLimit {
		t.Errorf("queries in work = %d, want the client limit %d", inWork, testServerClientLimit)
	}

	close(release)
	// The flooding client and another one are both answered again.
	for _, localIP := range []string{"127.0.0.2", "127.0.0.3"} {
		client := dialDNSClientFrom(t, localIP, serverAddress)
		reply := askDNSWithRetry(t, client, buildDNSARecordQuery(7, "web.cca.local"))
		if binary.BigEndian.Uint16(reply) != 7 || binary.BigEndian.Uint16(reply[6:8]) != 1 {
			t.Errorf("reply after the flood to %s = %x, want one answer with ID 7", localIP, reply)
		}
	}
}

// startSilentDNSUpstream records every query and answers none.
func startSilentDNSUpstream(t *testing.T) *recordingDNSUpstream {
	t.Helper()
	return startDistinctDNSUpstream(t, func([]byte, func([]byte)) {})
}

// waitForUpstreamQueries waits until the mock has received count queries.
func waitForUpstreamQueries(t *testing.T, upstream *recordingDNSUpstream, count int) {
	t.Helper()
	deadline := time.After(testListenWait)
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for upstream.queries.Load() < int64(count) {
		select {
		case <-deadline:
			t.Fatalf("upstream received %d queries, want %d", upstream.queries.Load(), count)
		case <-ticker.C:
		}
	}
}

// sendDistinctQueries asks count different names starting at prefix, in batches
// so the sockets drop none, until the upstream has seen them all.
func sendDistinctQueries(t *testing.T, client *net.UDPConn, upstream *recordingDNSUpstream, prefix string, count int) {
	t.Helper()
	before := int(upstream.queries.Load())
	for sent := 0; sent < count; {
		for batchEnd := min(sent+testSendBatch, count); sent < batchEnd; sent++ {
			query := buildDNSARecordQuery(uint16(sent), fmt.Sprintf("%s-%d.example.com", prefix, sent)) //nolint:gosec // small
			if _, writeError := client.Write(query); writeError != nil {
				t.Fatalf("write query: %v", writeError)
			}
		}
		waitForUpstreamQueries(t, upstream, before+sent)
	}
}

func TestDNSForwarder_ClientLimitProtectsOthers(t *testing.T) {
	t.Parallel()
	ccaUpstream := startTypedDNSUpstream(t)
	silent := startDistinctDNSUpstream(t, func(query []byte, send func([]byte)) {
		if name, _ := parseDNSQuestionName(query, 12); name == "cached.example.com" {
			send(matchingDNSReply(query, net.IPv4(192, 0, 2, 5)))
		}
	})
	forwarderAddress := startTestDNSForwarder(t, ccaUpstream.address, silent.address)
	askDNS(t, forwarderAddress, buildDNSARecordQuery(1, "cached.example.com"))

	greedy := dialDNSClientFrom(t, "127.0.0.2", forwarderAddress)
	sendDistinctQueries(t, greedy, silent, "greedy", testForwarderClientLimit)
	_, _ = greedy.Write(buildDNSARecordQuery(2, "greedy-over.example.com"))

	// The other client's query is read after the greedy one's, so once it is at
	// the upstream the one over the limit has been decided.
	other := dialDNSClientFrom(t, "127.0.0.3", forwarderAddress)
	_, _ = other.Write(buildDNSARecordQuery(3, "other.example.com"))
	wantQueries := 1 + testForwarderClientLimit + 1
	waitForUpstreamQueries(t, silent, wantQueries)

	for _, name := range []string{"web.cca.local", "cached.example.com"} {
		if reply := askDNSWithRetry(t, dialDNSClientFrom(t, "127.0.0.3", forwarderAddress),
			buildDNSARecordQuery(4, name)); binary.BigEndian.Uint16(reply[6:8]) != 1 {
			t.Errorf("reply for %s = %x, want one answer", name, reply)
		}
	}
	time.Sleep(testNoReplyWait)
	if received := len(silent.distinct()); received != wantQueries {
		t.Errorf("external resolver received %d queries, want %d (one client over its limit)", received, wantQueries)
	}
}

// testLongUpstreamTimeout keeps every slot taken however slowly a test runs.
const testLongUpstreamTimeout = time.Minute

// startHoldingDNSForwarder runs a forwarder whose queries do not run out of time
// during a test. The external upstream answers "cached.example.com" and holds
// every other query until the returned function is called.
func startHoldingDNSForwarder(t *testing.T) (forwarder *DNSForwarder, address string, external *recordingDNSUpstream, answerHeld func()) {
	t.Helper()
	held := make(chan func(), 2*testExternalTotalLimit)
	external = startDistinctDNSUpstream(t, func(query []byte, send func([]byte)) {
		reply := matchingDNSReply(query, net.IPv4(192, 0, 2, 5))
		if name, _ := parseDNSQuestionName(query, 12); name == "cached.example.com" {
			send(reply)
			return
		}
		held <- func() { send(reply) }
	})
	cluster := startTypedDNSUpstream(t)
	forwarder = NewDNSForwarder("127.0.0.1:0", cluster.address, external.address)
	forwarder.upstreamTimeout = testLongUpstreamTimeout
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = forwarder.Start(ctx) }()
	address = waitForListenPort(t, forwarder.ListenPort)
	answerHeld = func() {
		for len(held) > 0 {
			(<-held)()
		}
	}
	return forwarder, address, external, answerHeld
}

func TestDNSForwarder_UpstreamsHaveSeparateLimits(t *testing.T) {
	t.Parallel()
	forwarder, forwarderAddress, external, answerHeld := startHoldingDNSForwarder(t)
	askDNS(t, forwarderAddress, buildDNSARecordQuery(1, "cached.example.com"))

	for client := 0; client < testExternalTotalLimit/testForwarderClientLimit; client++ {
		greedy := dialDNSClientFrom(t, fmt.Sprintf("127.0.0.%d", 2+client), forwarderAddress)
		sendDistinctQueries(t, greedy, external, fmt.Sprintf("greedy%d", client), testForwarderClientLimit)
	}

	late := dialDNSClientFrom(t, "127.0.0.100", forwarderAddress)
	_, _ = late.Write(buildDNSARecordQuery(2, "late.example.com"))
	for _, name := range []string{"web.cca.local", "cached.example.com"} {
		if reply := askDNSWithRetry(t, late, buildDNSARecordQuery(4, name)); binary.BigEndian.Uint16(reply[6:8]) != 1 {
			t.Errorf("reply for %s = %x, want one answer", name, reply)
		}
	}
	time.Sleep(testNoReplyWait)
	wantQueries := 1 + testExternalTotalLimit
	if received := len(external.distinct()); received != wantQueries {
		t.Errorf("external resolver received %d queries, want %d (all its slots in use)", received, wantQueries)
	}
	answerHeld()
	waitForNoQueriesInWork(t, forwarder.systemLimiter)
}

// One client is stopped at its limit, whatever ports it uses, while the total
// has room, and another client is still served.
func TestDNSForwarder_ClientLimitCountsEveryPort(t *testing.T) {
	t.Parallel()
	forwarder, forwarderAddress, external, answerHeld := startHoldingDNSForwarder(t)
	if total := forwarder.ccaLimiter.totalLimit; total != testClusterTotalLimit {
		t.Errorf("control plane total = %d, want %d", total, testClusterTotalLimit)
	}

	const ports = 4
	sockets := make([]*net.UDPConn, ports)
	for port := range sockets {
		sockets[port] = dialDNSClientFrom(t, "127.0.0.2", forwarderAddress)
		sendDistinctQueries(t, sockets[port], external, fmt.Sprintf("port%d", port), testForwarderClientLimit/ports)
	}
	for port, socket := range sockets {
		_, _ = socket.Write(buildDNSARecordQuery(1, fmt.Sprintf("over%d.example.com", port)))
	}

	// Read after the queries over the limit, so those have been decided.
	other := dialDNSClientFrom(t, "127.0.0.3", forwarderAddress)
	_, _ = other.Write(buildDNSARecordQuery(77, "other.example.com"))
	waitForUpstreamQueries(t, external, testForwarderClientLimit+1)
	time.Sleep(testNoReplyWait)
	if received := len(external.distinct()); received != testForwarderClientLimit+1 {
		t.Errorf("external resolver received %d queries, want %d", received, testForwarderClientLimit+1)
	}
	answerHeld()
	if reply := readDNSReply(other, testListenWait); reply == nil || binary.BigEndian.Uint16(reply) != 77 {
		t.Errorf("the other client's reply = %x, want ID 77", reply)
	}
	waitForNoQueriesInWork(t, forwarder.systemLimiter)
}
