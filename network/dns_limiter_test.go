// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package network

import (
	"context"
	"net"
	"testing"
	"time"
)

// inWorkCounts returns the queries in work and the clients that have some.
func inWorkCounts(limiter *dnsLimiter) (total int, clients int) {
	limiter.mutex.Lock()
	defer limiter.mutex.Unlock()
	return limiter.inWorkTotal, len(limiter.inWorkByClient)
}

// waitForNoQueriesInWork waits until every slot of the limiter came back.
func waitForNoQueriesInWork(t *testing.T, limiter *dnsLimiter) {
	t.Helper()
	deadline := time.After(testAnswerWait)
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		total, clients := inWorkCounts(limiter)
		if total == 0 && clients == 0 {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("slots leaked: %d queries of %d clients still counted", total, clients)
		case <-ticker.C:
		}
	}
}

func TestDNSLimiter(t *testing.T) {
	t.Parallel()
	first := dnsClientAddress(&net.UDPAddr{IP: net.IPv4(10, 0, 0, 1), Port: 1000})
	firstOtherPort := dnsClientAddress(&net.UDPAddr{IP: net.IPv4(10, 0, 0, 1).To4(), Port: 2000})
	firstMapped := dnsClientAddress(&net.UDPAddr{IP: net.ParseIP("::ffff:10.0.0.1"), Port: 3000})
	second := dnsClientAddress(&net.UDPAddr{IP: net.IPv4(10, 0, 0, 2), Port: 1000})
	if first != firstOtherPort || first != firstMapped || first == second {
		t.Fatalf("client addresses: %v %v %v %v", first, firstOtherPort, firstMapped, second)
	}

	limiter := newDNSLimiter(2, 3, newDNSDropLog("test"))
	steps := []struct {
		name    string // what the step shows
		release bool   // release instead of acquire
		client  int    // index into the addresses below
		want    bool   // result of acquire
	}{
		{name: "first slot", client: 0, want: true},
		{name: "second slot", client: 0, want: true},
		{name: "over the client limit", client: 0, want: false},
		{name: "another client", client: 1, want: true},
		{name: "over the total limit", client: 2, want: false},
		{name: "one back", release: true, client: 0},
		{name: "accepted again", client: 2, want: true},
		{name: "release 0", release: true, client: 0},
		{name: "release 1", release: true, client: 1},
		{name: "release 2", release: true, client: 2},
	}
	addresses := []*net.UDPAddr{
		{IP: net.IPv4(10, 0, 0, 1)}, {IP: net.IPv4(10, 0, 0, 2)}, {IP: net.ParseIP("2001:db8::3")},
	}
	for _, step := range steps {
		client := dnsClientAddress(addresses[step.client])
		if step.release {
			limiter.release(client)
		} else if accepted := limiter.acquire(client); accepted != step.want {
			t.Errorf("%s: acquire = %v, want %v", step.name, accepted, step.want)
		}
	}
	if total, clients := inWorkCounts(limiter); total != 0 || clients != 0 {
		t.Errorf("after every release: %d queries, %d clients counted", total, clients)
	}
}

func TestDNSLimiterDropLog(t *testing.T) {
	t.Parallel()
	dropLog := newDNSDropLog("test")
	start := time.Now()
	for _, step := range []struct {
		after time.Duration // time of the drop, from start
		want  int           // number the line reports; 0 for no line
	}{
		{after: 0, want: 1},
		{after: time.Second, want: 0},
		{after: dnsDropLogInterval - time.Millisecond, want: 0},
		{after: dnsDropLogInterval, want: 3},
		{after: dnsDropLogInterval + time.Second, want: 0},
	} {
		if reported := dropLog.count(start.Add(step.after)); reported != step.want {
			t.Errorf("drop after %v: reported %d, want %d", step.after, reported, step.want)
		}
	}
}

// startLimitedDNSForwarder runs a forwarder the test can inspect.
func startLimitedDNSForwarder(t *testing.T, systemUpstream string) (*DNSForwarder, string) {
	t.Helper()
	forwarder := NewDNSForwarder("127.0.0.1:0", systemUpstream, systemUpstream)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = forwarder.Start(ctx) }()
	return forwarder, waitForListenPort(t, forwarder.ListenPort)
}

func TestDNSForwarder_ReleasesSlots(t *testing.T) {
	t.Parallel()

	t.Run("reply", func(t *testing.T) {
		t.Parallel()
		held := make(chan func(), 4*testForwarderClientLimit)
		upstream := startDistinctDNSUpstream(t, func(query []byte, send func([]byte)) {
			held <- func() { send(matchingDNSReply(query, net.IPv4(192, 0, 2, 9))) }
		})
		forwarder, address := startLimitedDNSForwarder(t, upstream.address)
		client := dialDNSClientFrom(t, "127.0.0.2", address)
		sendDistinctQueries(t, client, upstream, "reply", testForwarderClientLimit)
		for replied := 0; replied < testForwarderClientLimit; replied++ {
			(<-held)()
			if readDNSReply(client, testListenWait) == nil {
				t.Fatalf("no reply to query %d", replied)
			}
		}
		waitForNoQueriesInWork(t, forwarder.systemLimiter)
		sendDistinctQueries(t, client, upstream, "again", testForwarderClientLimit)
	})

	t.Run("timeout", func(t *testing.T) {
		t.Parallel()
		upstream := startSilentDNSUpstream(t)
		forwarder, address := startLimitedDNSForwarder(t, upstream.address)
		client := dialDNSClientFrom(t, "127.0.0.2", address)
		sendDistinctQueries(t, client, upstream, "silent", testForwarderClientLimit)
		waitForNoQueriesInWork(t, forwarder.systemLimiter)
		sendDistinctQueries(t, client, upstream, "after", 1)
	})

	// A refused and an unusable upstream end each query at once.
	for name, upstreamAddress := range map[string]string{
		"refused": closedDNSUpstreamAddress(t), "unresolvable": "127.0.0.1:99999",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			forwarder, address := startLimitedDNSForwarder(t, upstreamAddress)
			client := dialDNSClientFrom(t, "127.0.0.2", address)
			for index := 0; index < 3*testForwarderClientLimit; index++ {
				_, _ = client.Write(buildDNSARecordQuery(uint16(index), "failing.example.com")) //nolint:gosec // small
			}
			// The cached name is read after them, so they have all been decided.
			forwarder.cache.put(newTestDNSCacheKey(t, buildDNSARecordQuery(0, "cached.example.com")),
				matchingDNSReply(buildDNSARecordQuery(0, "cached.example.com"), net.IPv4(192, 0, 2, 9)), time.Minute)
			askDNSWithRetry(t, client, buildDNSARecordQuery(1, "cached.example.com"))
			waitForNoQueriesInWork(t, forwarder.systemLimiter)
		})
	}

	// Every client that joins a shared query holds a slot until it is answered.
	t.Run("joined", func(t *testing.T) {
		t.Parallel()
		upstream, held := startHeldDNSUpstream(t, func(query []byte) []byte {
			return matchingDNSReply(query, net.IPv4(192, 0, 2, 9))
		})
		forwarder, address := startLimitedDNSForwarder(t, upstream.address)
		waitUntilRead(t, address)
		client := dialDNSClientFrom(t, "127.0.0.2", address)
		_ = client.SetReadBuffer(testClientReadBuffer)
		for index := 0; index <= testForwarderClientLimit; index++ {
			_, _ = client.Write(buildDNSARecordQuery(uint16(index), "joined.example.com")) //nolint:gosec // small
			if index%testSendBatch == 0 {
				waitUntilRead(t, address)
			}
		}
		waitUntilRead(t, address)
		releaseHeldReplies(t, held, 1)
		replies := 0
		for readDNSReply(client, testNoReplyWait) != nil {
			replies++
		}
		if replies != testForwarderClientLimit {
			t.Errorf("replies = %d, want the client limit %d", replies, testForwarderClientLimit)
		}
		waitForNoQueriesInWork(t, forwarder.systemLimiter)
	})

	// The reply arrived between the read loop's cache lookup and the slot.
	t.Run("cached meanwhile", func(t *testing.T) {
		t.Parallel()
		upstream := startSilentDNSUpstream(t)
		forwarder, address := startLimitedDNSForwarder(t, upstream.address)
		client := dialDNSClientFrom(t, "127.0.0.2", address)
		query := buildDNSARecordQuery(0x4242, "cached.example.com")
		question, _ := parseDNSQuestion(query)
		forwarder.cache.put(newTestDNSCacheKey(t, query), matchingDNSReply(query, net.IPv4(192, 0, 2, 9)), time.Minute)
		clientAddress, ok := client.LocalAddr().(*net.UDPAddr)
		if !ok {
			t.Fatal("client has no UDP address")
		}
		forwarder.mutex.Lock()
		connection := forwarder.udpConnection
		forwarder.mutex.Unlock()
		forwarder.forwardUncachedQuery(context.Background(), connection, clientAddress, query, question,
			newDNSCacheKey(query, question))
		if reply := readDNSReply(client, testListenWait); reply == nil {
			t.Error("no reply from the cache")
		}
		if total, clients := inWorkCounts(forwarder.systemLimiter); total != 0 || clients != 0 {
			t.Errorf("slots leaked: %d queries of %d clients", total, clients)
		}
		if received := len(upstream.distinct()); received != 0 {
			t.Errorf("upstream received %d queries, want 0", received)
		}
	})
}

// newTestDNSCacheKey builds the cache key of a complete query.
func newTestDNSCacheKey(t *testing.T, query []byte) dnsCacheKey {
	t.Helper()
	question, complete := parseDNSQuestion(query)
	if !complete {
		t.Fatalf("incomplete query: %x", query)
	}
	return newDNSCacheKey(query, question)
}

// closedDNSUpstreamAddress returns a loopback address nothing listens on.
func closedDNSUpstreamAddress(t *testing.T) string {
	t.Helper()
	connection, listenError := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if listenError != nil {
		t.Fatalf("listen: %v", listenError)
	}
	address := connection.LocalAddr().String()
	_ = connection.Close()
	return address
}
