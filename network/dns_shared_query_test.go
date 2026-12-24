// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package network

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Shape of the identical-queries test (spec: 100 queries from 4 clients).
const (
	testSharingClients   = 4       // clients that ask the same question
	testQueriesPerClient = 25      // queries of each
	testClientReadBuffer = 1 << 20 // holds every reply until it is read
)

// startHeldDNSUpstream answers "ready.example.com" at once and holds every other
// query: the channel delivers one function per query that sends its reply.
func startHeldDNSUpstream(t *testing.T, reply func(query []byte) []byte) (*recordingDNSUpstream, chan func()) {
	t.Helper()
	held := make(chan func(), 4*testSharingClients*testQueriesPerClient)
	upstream := startDistinctDNSUpstream(t, func(query []byte, send func([]byte)) {
		if name, _ := parseDNSQuestionName(query, 12); name == "ready.example.com" {
			send(matchingDNSReply(query, net.IPv4(192, 0, 2, 1)))
			return
		}
		held <- func() { send(reply(query)) }
	})
	return upstream, held
}

// waitUntilRead returns when the forwarder has read every packet sent so far: it
// handles one more, a cached name, in order.
func waitUntilRead(t *testing.T, forwarderAddress string) {
	t.Helper()
	askDNS(t, forwarderAddress, buildDNSARecordQuery(1, "ready.example.com"))
}

// releaseHeldReplies waits for count upstream queries, gives further ones time
// to arrive, sends every held reply and returns how many there were.
func releaseHeldReplies(t *testing.T, held chan func(), count int) int {
	t.Helper()
	var replies []func()
	for quiet := time.After(testListenWait); ; {
		select {
		case send := <-held:
			replies = append(replies, send)
			if len(replies) >= count {
				quiet = time.After(testNoReplyWait)
			}
		case <-quiet:
			for _, send := range replies {
				send()
			}
			return len(replies)
		}
	}
}

func TestDNSForwarder_IdenticalQueriesShareOneUpstreamQuery(t *testing.T) {
	t.Parallel()
	address := net.IPv4(192, 0, 2, 33)
	for name, reply := range map[string]func(query []byte) []byte{
		"cacheable": func(query []byte) []byte { return matchingDNSReply(query, address) },
		"no answers": func(query []byte) []byte {
			empty := append([]byte(nil), query...)
			binary.BigEndian.PutUint16(empty[2:4], 0x8183) // response, NXDOMAIN
			return empty
		},
		"cut": func(query []byte) []byte {
			cut := matchingDNSReply(query, address)
			cut[2] |= dnsFlagTruncated
			return cut
		},
		"too large to cache": func(query []byte) []byte { return sizedDNSReply(query, dnsMaxCachedResponseSize+100) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			upstream, held := startHeldDNSUpstream(t, reply)
			forwarderAddress := startTestDNSForwarder(t, upstream.address, upstream.address)
			waitUntilRead(t, forwarderAddress) // fills the cache

			clients := make([]*net.UDPConn, testSharingClients)
			for client := range clients {
				clients[client] = dialDNSClientFrom(t, fmt.Sprintf("127.0.0.%d", 2+client), forwarderAddress)
				_ = clients[client].SetReadBuffer(testClientReadBuffer)
				for index := 0; index < testQueriesPerClient; index++ {
					transactionID := uint16(client*100 + index) //nolint:gosec // small
					_, _ = clients[client].Write(buildDNSARecordQuery(transactionID, "shared.example.com"))
				}
				waitUntilRead(t, forwarderAddress)
			}
			if asked := releaseHeldReplies(t, held, 1); asked != 1 {
				t.Errorf("upstream received %d queries, want 1", asked)
			}

			want := reply(buildDNSARecordQuery(0, "shared.example.com"))
			for client, connection := range clients {
				received := make(map[uint16]bool)
				for index := 0; index < testQueriesPerClient; index++ {
					got := readDNSReply(connection, testListenWait)
					if got == nil || !bytes.Equal(got[2:], want[2:]) {
						t.Fatalf("client %d reply %d = %d bytes, want the upstream's reply", client, index, len(got))
					}
					received[binary.BigEndian.Uint16(got)] = true
				}
				for index := 0; index < testQueriesPerClient; index++ {
					if !received[uint16(client*100+index)] { //nolint:gosec // small
						t.Errorf("client %d got no reply with its ID %d", client, client*100+index)
					}
				}
			}
		})
	}
}

func TestDNSForwarder_DifferentQueriesDoNotShare(t *testing.T) {
	t.Parallel()
	plain, withOptions := net.IPv4(192, 0, 2, 41), net.IPv4(192, 0, 2, 42)
	upstream, held := startHeldDNSUpstream(t, func(query []byte) []byte {
		_, nameEndOffset := parseDNSQuestionName(query, 12)
		switch {
		case binary.BigEndian.Uint16(query[nameEndOffset:]) == testRecordTypeAAAA:
			return buildTypedDNSResponse(query, testRecordTypeAAAA)
		case binary.BigEndian.Uint16(query[10:12]) > 0:
			return matchingDNSReply(query, withOptions)
		default:
			return matchingDNSReply(query, plain)
		}
	})
	forwarderAddress := startTestDNSForwarder(t, upstream.address, upstream.address)
	waitUntilRead(t, forwarderAddress)

	cases := []struct {
		query   []byte // what one client asks
		type_   uint16 // record type of its reply
		address net.IP // address of its A reply; nil for AAAA
	}{
		{query: buildDNSARecordQuery(11, "shared.example.com"), type_: testRecordTypeA, address: plain},
		{query: buildDNSARecordQuery(12, "SHARED.Example.COM"), type_: testRecordTypeA, address: plain},
		{query: buildDNSQuery(13, "shared.example.com", testRecordTypeAAAA), type_: testRecordTypeAAAA},
		{query: ednsDNSQuery(14, "shared.example.com"), type_: testRecordTypeA, address: withOptions},
	}
	clients := make([]*net.UDPConn, len(cases))
	for index, testCase := range cases {
		clients[index] = dialDNSClientFrom(t, fmt.Sprintf("127.0.0.%d", 2+index), forwarderAddress)
		_, _ = clients[index].Write(testCase.query)
	}
	waitUntilRead(t, forwarderAddress)
	if asked := releaseHeldReplies(t, held, 3); asked != 3 {
		t.Errorf("upstream received %d queries, want 3 (A, AAAA, A with options)", asked)
	}

	for index, testCase := range cases {
		reply := readDNSReply(clients[index], testListenWait)
		if reply == nil || !bytes.Equal(reply[:2], testCase.query[:2]) {
			t.Fatalf("client %d: reply %x, want its own ID", index, reply)
		}
		if checkError := checkDNSReplyType(reply, testCase.type_, 1); checkError != nil {
			t.Errorf("client %d: %v", index, checkError)
		}
		if testCase.address != nil && !bytes.Equal(reply[len(reply)-4:], testCase.address.To4()) {
			t.Errorf("client %d: reply %x, want address %v", index, reply, testCase.address)
		}
	}
}

func TestDNSForwarder_SharedQueryFailureIsNotKept(t *testing.T) {
	t.Parallel()
	var answering atomic.Bool
	upstream := startScriptedDNSUpstream(t, func(_ int, query []byte, send func([]byte)) {
		name, _ := parseDNSQuestionName(query, 12)
		if answering.Load() || name == "ready.example.com" {
			send(matchingDNSReply(query, net.IPv4(192, 0, 2, 50)))
		}
	})
	forwarderAddress := startTestDNSForwarder(t, upstream.address, upstream.address)
	waitUntilRead(t, forwarderAddress)

	var clients []*net.UDPConn
	for index := 0; index < 3; index++ {
		client := dialDNSClientFrom(t, fmt.Sprintf("127.0.0.%d", 2+index), forwarderAddress)
		_, _ = client.Write(buildDNSARecordQuery(uint16(60+index), "shared.example.com")) //nolint:gosec // small
		clients = append(clients, client)
	}
	waitUntilRead(t, forwarderAddress)

	if reply := readDNSReply(clients[0], dnsForwarderReadTimeout+testNoReplyWait); reply != nil {
		t.Fatalf("reply from a silent upstream: %x", reply)
	}
	for _, client := range clients[1:] {
		if reply := readDNSReply(client, testNoReplyWait); reply != nil {
			t.Fatalf("reply from a silent upstream: %x", reply)
		}
	}
	if received := len(upstream.received()); received != 3 { // ready and the shared one, sent twice
		t.Errorf("upstream received %d queries, want 3", received)
	} else if packets := upstream.received(); !bytes.Equal(packets[2], packets[1]) {
		t.Errorf("second packet %x, want the first one again %x", packets[2], packets[1])
	}

	answering.Store(true)
	before := len(upstream.received())
	reply := askDNSWithRetry(t, clients[1], buildDNSARecordQuery(70, "shared.example.com"))
	if binary.BigEndian.Uint16(reply) != 70 || len(upstream.received()) == before {
		t.Errorf("query after the failure: reply %x, upstream queries %d", reply, len(upstream.received())-before)
	}
}

// Queries that arrive while a shared query completes are all answered, also
// when its reply cannot be cached.
func TestDNSForwarder_JoinDuringCompletionIsAnswered(t *testing.T) {
	t.Parallel()
	upstream := startScriptedDNSUpstream(t, func(_ int, query []byte, send func([]byte)) {
		reply := matchingDNSReply(query, net.IPv4(192, 0, 2, 60))
		reply[2] |= dnsFlagTruncated
		send(reply)
	})
	forwarderAddress := startTestDNSForwarder(t, upstream.address, upstream.address)

	var askers sync.WaitGroup
	for index := 0; index < testSharingClients; index++ {
		client := dialDNSClientFrom(t, fmt.Sprintf("127.0.0.%d", 2+index), forwarderAddress)
		askers.Add(1)
		go func() {
			defer askers.Done()
			for attempt := uint16(0); attempt < 300; attempt++ {
				_, _ = client.Write(buildDNSARecordQuery(attempt, "shared.example.com"))
				reply := readDNSReply(client, testListenWait)
				if reply == nil || binary.BigEndian.Uint16(reply) != attempt {
					t.Errorf("client %d query %d: reply %x", index, attempt, reply)
					return
				}
			}
		}()
	}
	askers.Wait()
}
