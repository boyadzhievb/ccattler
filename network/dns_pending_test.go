// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package network

import (
	"context"
	"net"
	"testing"
	"time"
)

// Waits of the record test. Its steps fit between the packets of real queries
// (sent at 0 and 1 s, ended at 3 s) with about a second to spare.
const (
	testSecondClientPause = 900 * time.Millisecond // moves the late client's limit
	testArrivalWait       = 50 * time.Millisecond  // a sent packet has arrived by then
)

// askedRecord is what the forwarder holds for one upstream query.
type askedRecord struct {
	waiting int // clients on the list
	asked   int // of them, those the last packet was sent for
}

// recordOf returns the record of the query in progress for cacheKey.
func recordOf(forwarder *DNSForwarder, cacheKey dnsCacheKey) askedRecord {
	forwarder.pending.mutex.Lock()
	defer forwarder.pending.mutex.Unlock()
	query := forwarder.pending.queriesByKey[cacheKey]
	return askedRecord{waiting: len(query.waitingClients), asked: query.askedCount}
}

// waitForRecord waits until the query's record is want.
func waitForRecord(t *testing.T, step string, forwarder *DNSForwarder, cacheKey dnsCacheKey, want askedRecord) {
	t.Helper()
	deadline := time.After(testLookupLimit + time.Second)
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for recordOf(forwarder, cacheKey) != want {
		select {
		case <-deadline:
			t.Fatalf("%s: record = %+v, want %+v", step, recordOf(forwarder, cacheKey), want)
		case <-ticker.C:
		}
	}
}

// startHeldRecordingUpstream records every packet; the channel delivers for each
// one a function that replies to it.
func startHeldRecordingUpstream(t *testing.T) (*recordingDNSUpstream, chan func()) {
	t.Helper()
	held := make(chan func(), 16)
	upstream := serveRecordedDNS(t, func(_ int, _ bool, query []byte, send func([]byte)) {
		held <- func() { send(matchingDNSReply(query, net.IPv4(192, 0, 2, 75))) }
	})
	return upstream, held
}

// askFrom sends the question under transactionID from a new client socket.
func askFrom(t *testing.T, localIP string, address string, transactionID uint16) *net.UDPConn {
	t.Helper()
	client := dialDNSClientFrom(t, localIP, address)
	if _, writeError := client.Write(buildDNSARecordQuery(transactionID, "record.example.com")); writeError != nil {
		t.Fatalf("write query: %v", writeError)
	}
	return client
}

// checkPacketCount fails unless the upstream has received exactly want packets.
func checkPacketCount(t *testing.T, step string, upstream *recordingDNSUpstream, want int) {
	t.Helper()
	if packets := len(upstream.received()); packets != want {
		t.Fatalf("%s: upstream received %d packets, want %d", step, packets, want)
	}
}

func TestDNSPendingTracksAskedClients(t *testing.T) {
	t.Parallel()
	question := buildDNSARecordQuery(0, "record.example.com")

	// First packet, packet sent again, time out, the late client's query, reply.
	t.Run("through the forwarder", func(t *testing.T) {
		t.Parallel()
		upstream, held := startHeldRecordingUpstream(t)
		forwarder, address := startLimitedDNSForwarder(t, upstream.address)
		cacheKey := newTestDNSCacheKey(t, question)

		first := askFrom(t, "127.0.0.2", address, 1)
		upstream.waitForPackets(t, 1)
		waitForRecord(t, "first packet", forwarder, cacheKey, askedRecord{waiting: 1, asked: 1})
		second := askFrom(t, "127.0.0.3", address, 2)
		waitForRecord(t, "joined after the first packet", forwarder, cacheKey, askedRecord{waiting: 2, asked: 1})
		upstream.waitForPackets(t, 2)
		waitForRecord(t, "packet sent again", forwarder, cacheKey, askedRecord{waiting: 2, asked: 2})

		if reply := readDNSReply(first, testSecondClientPause); reply != nil {
			t.Fatalf("reply while the upstream holds back: %x", reply)
		}
		late := askFrom(t, "127.0.0.4", address, 3)
		waitForRecord(t, "joined after the last packet", forwarder, cacheKey, askedRecord{waiting: 3, asked: 2})
		checkPacketCount(t, "before the time limit", upstream, 2)

		upstream.waitForPackets(t, 3)
		waitForRecord(t, "new query", forwarder, cacheKey, askedRecord{waiting: 1, asked: 1})
		later := askFrom(t, "127.0.0.5", address, 4)
		waitForRecord(t, "joined the new query", forwarder, cacheKey, askedRecord{waiting: 2, asked: 1})
		upstream.waitForPackets(t, 4)
		waitForRecord(t, "new query's packet sent again", forwarder, cacheKey, askedRecord{waiting: 2, asked: 2})
		last := askFrom(t, "127.0.0.6", address, 5)
		waitForRecord(t, "joined before the reply", forwarder, cacheKey, askedRecord{waiting: 3, asked: 2})

		for len(held) > 1 {
			<-held // earlier packets get no reply
		}
		(<-held)()
		for index, client := range []*net.UDPConn{late, later, last} {
			if reply := readDNSReply(client, testListenWait); reply == nil {
				t.Errorf("client %d of the new query got no reply", index)
			}
		}
		waitForRecord(t, "completion", forwarder, cacheKey, askedRecord{})
		waitForNoQueriesInWork(t, forwarder.systemLimiter)
		for _, client := range []*net.UDPConn{first, second} {
			if reply := readDNSReply(client, testNoReplyWait); reply != nil {
				t.Errorf("reply to a client whose query ran out of time: %x", reply)
			}
		}
		checkPacketCount(t, "after completion", upstream, 4)
	})

	// A silent upstream: two packets for each query and nothing more.
	t.Run("silent upstream", func(t *testing.T) {
		t.Parallel()
		upstream, _ := startHeldRecordingUpstream(t)
		forwarder, address := startLimitedDNSForwarder(t, upstream.address)
		cacheKey := newTestDNSCacheKey(t, question)

		first := askFrom(t, "127.0.0.2", address, 1)
		upstream.waitForPackets(t, 2)
		if reply := readDNSReply(first, testSecondClientPause); reply != nil {
			t.Fatalf("reply from a silent upstream: %x", reply)
		}
		askFrom(t, "127.0.0.3", address, 2)
		upstream.waitForPackets(t, 4)
		waitForRecord(t, "everything ran out", forwarder, cacheKey, askedRecord{})
		waitForNoQueriesInWork(t, forwarder.systemLimiter)
		if reply := readDNSReply(first, testResendDelay); reply != nil {
			t.Errorf("reply from a silent upstream: %x", reply)
		}
		checkPacketCount(t, "silent upstream", upstream, 4)
	})

	// The record is made before the packet leaves, so that a client that joins
	// while it is sent is not counted.
	t.Run("recorded before the send", func(t *testing.T) {
		t.Parallel()
		upstream := startRecordingDNSUpstream(t, func(int, []byte) []byte { return nil })
		remoteAddress, resolveError := net.ResolveUDPAddr("udp", upstream.address)
		if resolveError != nil {
			t.Fatalf("resolve: %v", resolveError)
		}
		connection, dialError := net.DialUDP("udp", nil, remoteAddress)
		if dialError != nil {
			t.Fatalf("dial: %v", dialError)
		}
		t.Cleanup(func() { _ = connection.Close() })
		parsed, _ := parseDNSQuestion(question)

		var packetsAtRecord []int
		record := func() {
			// A packet that had already left would arrive during this wait.
			ctx, cancel := context.WithTimeout(context.Background(), testArrivalWait)
			defer cancel()
			<-ctx.Done()
			packetsAtRecord = append(packetsAtRecord, len(upstream.received()))
		}
		_, _ = exchangeWithResend(connection, question, parsed, time.Now().Add(testResendDelay+testArrivalWait*4), record)
		if len(packetsAtRecord) != 2 || packetsAtRecord[0] != 0 || packetsAtRecord[1] != 1 {
			t.Errorf("packets sent when each send was recorded = %v, want [0 1]", packetsAtRecord)
		}
	})
}
