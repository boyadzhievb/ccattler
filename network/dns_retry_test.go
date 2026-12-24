// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package network

import (
	"bytes"
	"context"
	"encoding/binary"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/types"
)

// Times of the lost packet tests (design.md D7), written out to pin them.
const (
	testResendDelay  = time.Second            // after this the packet is sent again
	testLookupLimit  = 3 * time.Second        // no client waits longer
	testTimingSlack  = 300 * time.Millisecond // scheduling allowance
	testEarlyAllowed = 100 * time.Millisecond // how much before the delay is accepted
)

// recordedDNSPacket is one packet a mock upstream received.
type recordedDNSPacket struct {
	data       []byte    // the packet
	source     string    // address and port it came from
	receivedAt time.Time // arrival time
}

// recordingDNSUpstream records every packet with its sender.
type recordingDNSUpstream struct {
	mutex   sync.Mutex          // protects packets
	packets []recordedDNSPacket // in arrival order
	address string              // UDP address the mock listens on
	queries atomic.Int64        // distinct queries received
}

// received returns a copy of the list of packets.
func (upstream *recordingDNSUpstream) received() []recordedDNSPacket {
	upstream.mutex.Lock()
	defer upstream.mutex.Unlock()
	return append([]recordedDNSPacket(nil), upstream.packets...)
}

// startRecordingDNSUpstream answers a packet with what reply returns for it and
// its number (from 0); nil means the packet or its reply is lost.
func startRecordingDNSUpstream(t *testing.T, reply func(index int, query []byte) []byte) *recordingDNSUpstream {
	t.Helper()
	return serveRecordedDNS(t, func(index int, _ bool, query []byte, send func([]byte)) {
		if packet := reply(index, query); packet != nil {
			send(packet)
		}
	})
}

// startDistinctDNSUpstream calls respond once for each upstream query: the same
// packet from the same port again is the same query, sent once more.
func startDistinctDNSUpstream(t *testing.T, respond func(query []byte, send func([]byte))) *recordingDNSUpstream {
	t.Helper()
	return serveRecordedDNS(t, func(_ int, repeat bool, query []byte, send func([]byte)) {
		if !repeat {
			respond(query, send)
		}
	})
}

// distinct returns the upstream queries received: each sender and packet once.
func (upstream *recordingDNSUpstream) distinct() [][]byte {
	seen := make(map[recordedDNSQuery]bool)
	var queries [][]byte
	for _, packet := range upstream.received() {
		if key := (recordedDNSQuery{packet.source, string(packet.data)}); !seen[key] {
			seen[key] = true
			queries = append(queries, packet.data)
		}
	}
	return queries
}

// recordedDNSQuery identifies an upstream query across its packets.
type recordedDNSQuery struct {
	source string // address and port of the sender
	data   string // packet bytes
}

// serveRecordedDNS records every packet and calls handle with its number,
// whether it was received before, and a function that replies to its sender.
func serveRecordedDNS(t *testing.T, handle func(index int, repeat bool, query []byte, send func([]byte))) *recordingDNSUpstream {
	t.Helper()
	connection, listenError := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if listenError != nil {
		t.Fatalf("mock upstream listen: %v", listenError)
	}
	t.Cleanup(func() { _ = connection.Close() })
	upstream := &recordingDNSUpstream{address: connection.LocalAddr().String()}
	_ = connection.SetReadBuffer(testClientReadBuffer) // packets sent again arrive between new ones
	go func() {
		seen := make(map[recordedDNSQuery]bool)
		buffer := make([]byte, testMaxDatagramSize)
		for {
			bytesRead, source, readError := connection.ReadFromUDP(buffer)
			if readError != nil {
				return
			}
			query := append([]byte(nil), buffer[:bytesRead]...)
			key := recordedDNSQuery{source.String(), string(query)}
			upstream.mutex.Lock()
			index := len(upstream.packets)
			upstream.packets = append(upstream.packets, recordedDNSPacket{query, key.source, time.Now()})
			upstream.mutex.Unlock()
			if !seen[key] {
				upstream.queries.Add(1)
			}
			handle(index, seen[key], query, func(packet []byte) { _, _ = connection.WriteToUDP(packet, source) })
			seen[key] = true
		}
	}()
	return upstream
}

// waitForPackets waits until the mock has received count packets.
func (upstream *recordingDNSUpstream) waitForPackets(t *testing.T, count int) {
	t.Helper()
	waitForCount(t, "upstream packets at least reached", func() int64 {
		return int64(min(len(upstream.received()), count))
	}, int64(count), testLookupLimit+time.Second)
}

// checkSentAgain fails unless second repeats first from the same port, after the delay.
func checkSentAgain(t *testing.T, first recordedDNSPacket, second recordedDNSPacket) {
	t.Helper()
	if !bytes.Equal(first.data, second.data) || first.source != second.source {
		t.Errorf("second packet %x from %s, want %x from %s", second.data, second.source, first.data, first.source)
	}
	if delay := second.receivedAt.Sub(first.receivedAt); delay < testResendDelay-testEarlyAllowed ||
		delay > testResendDelay+testTimingSlack {
		t.Errorf("sent again after %v, want %v", delay, testResendDelay)
	}
}

// A lost query and a lost reply look the same to the sender: no reply comes.
func TestDNSForwarder_LostPacketIsSentAgain(t *testing.T) {
	t.Parallel()
	upstream := startRecordingDNSUpstream(t, func(index int, query []byte) []byte {
		if index == 0 {
			return nil
		}
		return matchingDNSReply(query, net.IPv4(192, 0, 2, 70))
	})
	forwarderAddress := startTestDNSForwarder(t, upstream.address, upstream.address)

	clients := make([]*net.UDPConn, 3)
	for index, localIP := range []string{"127.0.0.2", "127.0.0.3", "127.0.0.4"} {
		clients[index] = dialDNSClientFrom(t, localIP, forwarderAddress)
		_, _ = clients[index].Write(buildDNSARecordQuery(uint16(80+index), "lost.example.com")) //nolint:gosec // small
	}
	upstream.waitForPackets(t, 1)
	// The first client asks again while the query runs.
	_, _ = clients[0].Write(buildDNSARecordQuery(90, "lost.example.com"))

	for index, wantIDs := range [][]uint16{{80, 90}, {81}, {82}} {
		received := map[uint16]bool{}
		for range wantIDs {
			reply := readDNSReply(clients[index], testLookupLimit)
			if reply == nil {
				t.Fatalf("client %d got %d replies, want %d", index, len(received), len(wantIDs))
			}
			received[binary.BigEndian.Uint16(reply)] = true
		}
		for _, wantID := range wantIDs {
			if !received[wantID] {
				t.Errorf("client %d got no reply with ID %d", index, wantID)
			}
		}
	}
	time.Sleep(testNoReplyWait)
	packets := upstream.received()
	if len(packets) != 2 {
		t.Fatalf("upstream received %d packets, want 2", len(packets))
	}
	checkSentAgain(t, packets[0], packets[1])
}

// askLate has one client ask, and another after the first one's second packet.
func askLate(t *testing.T, upstream *recordingDNSUpstream, forwarderAddress string, pause time.Duration) (early *net.UDPConn, late *net.UDPConn, lateAskedAt time.Time) {
	t.Helper()
	early = dialDNSClientFrom(t, "127.0.0.2", forwarderAddress)
	_, _ = early.Write(buildDNSARecordQuery(100, "late.example.com"))
	upstream.waitForPackets(t, 2)
	if reply := readDNSReply(early, pause); reply != nil {
		t.Fatalf("reply while the upstream is silent: %x", reply)
	}
	late = dialDNSClientFrom(t, "127.0.0.3", forwarderAddress)
	lateAskedAt = time.Now()
	_, _ = late.Write(buildDNSARecordQuery(101, "late.example.com"))
	return early, late, lateAskedAt
}

func TestDNSForwarder_LateClientsGetTheirOwnQuery(t *testing.T) {
	t.Parallel()

	t.Run("upstream answers again", func(t *testing.T) {
		t.Parallel()
		upstream := startRecordingDNSUpstream(t, func(index int, query []byte) []byte {
			if index < 2 {
				return nil
			}
			return matchingDNSReply(query, net.IPv4(192, 0, 2, 71))
		})
		early, late, lateAskedAt := askLate(t, upstream, startTestDNSForwarder(t, upstream.address, upstream.address),
			testNoReplyWait)

		reply := readDNSReply(late, testLookupLimit+testTimingSlack)
		if reply == nil || binary.BigEndian.Uint16(reply) != 101 {
			t.Fatalf("late client's reply = %x after %v, want ID 101", reply, time.Since(lateAskedAt))
		}
		if reply := readDNSReply(early, testNoReplyWait); reply != nil {
			t.Errorf("early client got a reply: %x", reply)
		}
		packets := upstream.received()
		if len(packets) != 3 {
			t.Fatalf("upstream received %d packets, want 3", len(packets))
		}
		if bytes.Equal(packets[2].data[:2], packets[0].data[:2]) {
			t.Error("the new query has the transaction ID of the old one")
		}
	})

	t.Run("upstream stays silent", func(t *testing.T) {
		t.Parallel()
		upstream := startRecordingDNSUpstream(t, func(int, []byte) []byte { return nil })
		forwarder, address := startLimitedDNSForwarder(t, upstream.address)
		// Late enough that the new query has time for its second packet.
		early, late, lateAskedAt := askLate(t, upstream, address, testResendDelay-testEarlyAllowed)

		waitForNoQueriesInWork(t, forwarder.systemLimiter)
		if waited := time.Since(lateAskedAt); waited > testLookupLimit+testTimingSlack {
			t.Errorf("the late client's slot was held %v, want at most %v", waited, testLookupLimit)
		}
		for _, client := range []*net.UDPConn{early, late} {
			if reply := readDNSReply(client, testNoReplyWait); reply != nil {
				t.Errorf("reply from a silent upstream: %x", reply)
			}
		}
		time.Sleep(testResendDelay)
		packets := upstream.received()
		if len(packets) != 4 {
			t.Fatalf("upstream received %d packets, want 4 (two queries, each sent twice)", len(packets))
		}
		checkSentAgain(t, packets[0], packets[1])
		checkSentAgain(t, packets[2], packets[3])
	})
}

// countingDNSResolver answers web with an address and counts the lookups.
type countingDNSResolver struct {
	lookups atomic.Int64 // store lookups made
}

// ResolveVIP knows the service web.
func (resolver *countingDNSResolver) ResolveVIP(_ context.Context, serviceName string) (string, error) {
	resolver.lookups.Add(1)
	if serviceName == "web" {
		return "10.200.0.1", nil
	}
	return "", nil
}

// ResolveHostname knows no hostname.
func (resolver *countingDNSResolver) ResolveHostname(context.Context, string) (string, error) {
	resolver.lookups.Add(1)
	return "", nil
}

// ResolveEndpoints knows no endpoint.
func (resolver *countingDNSResolver) ResolveEndpoints(context.Context, string) ([]types.Endpoint, error) {
	return nil, nil
}

// checkAnswersIgnored sends messages marked as answers, then a question: only
// the question gets a reply.
func checkAnswersIgnored(t *testing.T, address string, answers [][]byte) {
	t.Helper()
	client := dialDNSClientFrom(t, "127.0.0.3", address)
	for _, answer := range answers {
		if answer[2]&0x80 == 0 {
			t.Fatalf("not marked as an answer: %x", answer)
		}
		_, _ = client.Write(answer)
	}
	if reply := readDNSReply(client, testNoReplyWait); reply != nil {
		t.Errorf("reply to a message marked as an answer: %x", reply)
	}
	reply := askDNSWithRetry(t, client, buildDNSARecordQuery(200, "web.cca.local"))
	if binary.BigEndian.Uint16(reply) != 200 {
		t.Errorf("reply to the next question = %x, want ID 200", reply)
	}
}

// checkNoSlotTaken runs a service whose limiter has no slot: of the messages
// and one question, only the question may be turned away.
func checkNoSlotTaken(t *testing.T, dropLog *dnsDropLog, address string, answers [][]byte) {
	t.Helper()
	client := dialDNSClientFrom(t, "127.0.0.4", address)
	for _, answer := range answers {
		_, _ = client.Write(answer)
	}
	_, _ = client.Write(buildDNSARecordQuery(201, "unknown.example.com"))
	waitForCount(t, "a query turned away", func() int64 {
		dropLog.mutex.Lock()
		defer dropLog.mutex.Unlock()
		if dropLog.reportedAt.IsZero() {
			return 0
		}
		return 1
	}, 1, testListenWait)
	time.Sleep(testNoReplyWait)
	dropLog.mutex.Lock()
	defer dropLog.mutex.Unlock()
	if dropLog.dropped != 0 {
		t.Errorf("%d further messages asked for a slot, want none", dropLog.dropped)
	}
}

func TestDNSServicesIgnoreAnswers(t *testing.T) {
	t.Parallel()

	t.Run("node", func(t *testing.T) {
		t.Parallel()
		upstream := startRecordingDNSUpstream(t, func(_ int, query []byte) []byte {
			reply := matchingDNSReply(query, net.IPv4(192, 0, 2, 72))
			if name, _ := parseDNSQuestionName(query, 12); name == "uncached.example.com" {
				reply[2] |= dnsFlagTruncated // relayed, not cached
			}
			return reply
		})
		address := startTestDNSForwarder(t, upstream.address, upstream.address)
		asker := dialDNSClientFrom(t, "127.0.0.2", address)
		answers := [][]byte{
			// Built: a cached and an uncached name.
			matchingDNSReply(buildDNSARecordQuery(1, "web.cca.local"), net.IPv4(192, 0, 2, 73)),
			matchingDNSReply(buildDNSARecordQuery(2, "other.example.com"), net.IPv4(192, 0, 2, 73)),
		}
		// Sent by the service itself: a cached and an uncached name.
		for index, name := range []string{"web.cca.local", "uncached.example.com"} {
			answers = append(answers, askDNSWithRetry(t, asker, buildDNSARecordQuery(uint16(10+index), name))) //nolint:gosec // small
		}
		checkAnswersIgnored(t, address, answers)
		if packets := len(upstream.received()); packets != 2 {
			t.Errorf("upstream received %d packets, want 2 (the two questions)", packets)
		}

		unstarted := NewDNSForwarder("127.0.0.1:0", upstream.address, upstream.address)
		dropLog := newDNSDropLog("test")
		unstarted.ccaLimiter = newDNSLimiter(0, 0, dropLog)
		unstarted.systemLimiter = newDNSLimiter(0, 0, dropLog)
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		go func() { _ = unstarted.Start(ctx) }()
		checkNoSlotTaken(t, dropLog, waitForListenPort(t, unstarted.ListenPort), answers)
	})

	t.Run("control plane", func(t *testing.T) {
		t.Parallel()
		resolver := &countingDNSResolver{}
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		dnsServer := NewDNSServer(resolver, "127.0.0.1:0")
		go func() { _ = dnsServer.Start(ctx) }()
		address := waitForListenPort(t, dnsServer.ListenPort)
		asker := dialDNSClientFrom(t, "127.0.0.2", address)
		answers := [][]byte{
			matchingDNSReply(buildDNSARecordQuery(1, "web.cca.local"), net.IPv4(192, 0, 2, 73)),
		}
		// Sent by the service itself: an address, an unknown name, another domain.
		for index, name := range []string{"web.cca.local", "none.cca.local", "example.com"} {
			answers = append(answers, askDNSWithRetry(t, asker, buildDNSARecordQuery(uint16(10+index), name))) //nolint:gosec // small
		}
		lookupsBefore := resolver.lookups.Load()
		checkAnswersIgnored(t, address, answers)
		if made := resolver.lookups.Load() - lookupsBefore; made != 1 {
			t.Errorf("store lookups = %d, want 1 (the next question)", made)
		}

		limited := NewDNSServer(resolver, "127.0.0.1:0")
		dropLog := newDNSDropLog("test")
		limited.limiter = newDNSLimiter(0, 0, dropLog)
		go func() { _ = limited.Start(ctx) }()
		checkNoSlotTaken(t, dropLog, waitForListenPort(t, limited.ListenPort), answers)
	})
}

// A sender that stalls past the resend time still sends its packet: that time
// limits the wait for a reply, not the send.
func TestDNSForwarder_SendsAfterAStall(t *testing.T) {
	t.Parallel()
	upstream := startRecordingDNSUpstream(t, func(_ int, query []byte) []byte {
		return matchingDNSReply(query, net.IPv4(192, 0, 2, 74))
	})
	remoteAddress, resolveError := net.ResolveUDPAddr("udp", upstream.address)
	if resolveError != nil {
		t.Fatalf("resolve: %v", resolveError)
	}
	connection, dialError := net.DialUDP("udp", nil, remoteAddress)
	if dialError != nil {
		t.Fatalf("dial: %v", dialError)
	}
	t.Cleanup(func() { _ = connection.Close() })

	query := buildDNSARecordQuery(3, "stalled.example.com")
	question, _ := parseDNSQuestion(query)
	sends := 0
	stall := func() {
		if sends++; sends == 1 {
			<-time.After(testResendDelay + testEarlyAllowed)
		}
	}
	reply, exchangeError := exchangeWithResend(connection, query, question, time.Now().Add(testLookupLimit), stall)
	if exchangeError != nil || reply == nil {
		t.Fatalf("exchange after a stall: reply %x, error %v", reply, exchangeError)
	}
}
