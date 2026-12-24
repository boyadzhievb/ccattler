// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package network

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/types"
)

// Bounds of the hanging store test (design.md D5).
const (
	testStoreTimeLimit  = 3 * time.Second // time after which a query is given up
	testServerTotalSlot = 2048            // queries of all clients at once
)

// hangingDNSResolver hangs, like an unreachable store, until recovered is set.
type hangingDNSResolver struct {
	recovered atomic.Bool  // lookups answer from now on
	started   atomic.Int64 // lookups that began to hang
	hanging   atomic.Int64 // lookups hanging now
}

// ResolveVIP hangs until the query's context ends, unless the store recovered.
func (resolver *hangingDNSResolver) ResolveVIP(ctx context.Context, _ string) (string, error) {
	if resolver.recovered.Load() {
		return "10.200.0.1", nil
	}
	resolver.started.Add(1)
	resolver.hanging.Add(1)
	defer resolver.hanging.Add(-1)
	<-ctx.Done()
	return "", ctx.Err()
}

// ResolveHostname knows no hostname.
func (resolver *hangingDNSResolver) ResolveHostname(context.Context, string) (string, error) {
	return "", fmt.Errorf("no hostname")
}

// ResolveEndpoints knows no endpoint.
func (resolver *hangingDNSResolver) ResolveEndpoints(context.Context, string) ([]types.Endpoint, error) {
	return nil, nil
}

// waitForCount waits until count returns want.
func waitForCount(t *testing.T, what string, count func() int64, want int64, wait time.Duration) {
	t.Helper()
	deadline := time.After(wait)
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for count() != want {
		select {
		case <-deadline:
			t.Fatalf("%s = %d, want %d after %v", what, count(), want, wait)
		case <-ticker.C:
		}
	}
}

func TestDNSServerHangingStoreReturnsSlots(t *testing.T) {
	t.Parallel()
	resolver := &hangingDNSResolver{}
	dnsServer := NewDNSServer(resolver, "127.0.0.1:0")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = dnsServer.Start(ctx) }()
	serverAddress := waitForListenPort(t, dnsServer.ListenPort)

	// Four clients at their limit use every slot.
	var clients []*net.UDPConn
	sent := 0
	for client := 0; client < testServerTotalSlot/testServerClientLimit; client++ {
		connection := dialDNSClientFrom(t, fmt.Sprintf("127.0.0.%d", 2+client), serverAddress)
		clients = append(clients, connection)
		for index := 0; index < testServerClientLimit; index++ {
			_, _ = connection.Write(buildDNSARecordQuery(uint16(index), "web.cca.local")) //nolint:gosec // small
			if sent++; sent%testSendBatch == 0 {
				waitForCount(t, "lookups begun", resolver.started.Load, int64(sent), testListenWait)
			}
		}
	}
	waitForCount(t, "hanging lookups", resolver.hanging.Load, testServerTotalSlot, testListenWait)

	waitForCount(t, "hanging lookups", resolver.hanging.Load, 0, testStoreTimeLimit+time.Second)
	// A given-up query gets no answer: the store never said the name is unknown.
	if reply := readDNSReply(clients[0], testNoReplyWait); reply != nil {
		t.Errorf("reply to a query that was given up: %x", reply)
	}
	resolver.recovered.Store(true)
	for _, client := range clients {
		reply := askDNSWithRetry(t, client, buildDNSARecordQuery(9999, "web.cca.local"))
		if binary.BigEndian.Uint16(reply[6:8]) != 1 {
			t.Errorf("reply after the store recovered = %x, want one answer", reply)
		}
	}
}

// Replies reach the client whatever family the listening socket has: a wildcard
// "udp" listener is a dual-stack IPv6 socket, a specific IPv4 address is not.
func TestDNSReplyReachesEverySocketFamily(t *testing.T) {
	t.Parallel()
	for listenAddress, clientHosts := range map[string][]string{
		":0":          {"127.0.0.1", "::1"},
		"0.0.0.0:0":   {"127.0.0.1"},
		"127.0.0.1:0": {"127.0.0.1"},
		"[::]:0":      {"127.0.0.1", "::1"},
		"[::1]:0":     {"::1"},
	} {
		t.Run(listenAddress, func(t *testing.T) {
			t.Parallel()
			probe, probeError := net.ListenPacket("udp", listenAddress)
			if probeError != nil {
				t.Skipf("cannot listen on %s: %v", listenAddress, probeError)
			}
			_ = probe.Close()
			dnsServer := NewDNSServer(&hangingDNSResolver{}, listenAddress)
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			go func() { _ = dnsServer.Start(ctx) }()
			waitForListenPort(t, dnsServer.ListenPort)

			for _, host := range clientHosts {
				connection := dialDNSClient(t, net.JoinHostPort(host, formatPort(dnsServer.ListenPort())))
				// Another domain is answered without the store.
				reply, exchangeError := exchangeDNS(t, connection, buildDNSARecordQuery(5, "example.com"), testListenWait)
				if exchangeError != nil || binary.BigEndian.Uint16(reply) != 5 {
					t.Errorf("client %s: reply %x, error %v", host, reply, exchangeError)
				}
			}
		})
	}
}

func TestDNSSocketAddressKeepsZone(t *testing.T) {
	t.Parallel()
	client := &net.UDPAddr{IP: net.ParseIP("fe80::1"), Port: 5353, Zone: "7"}
	destination, isIPv6 := dnsSocketAddress(client, false).(*syscall.SockaddrInet6)
	if !isIPv6 || destination.ZoneId != 7 || destination.Port != 5353 {
		t.Errorf("destination = %+v, want zone 7 and port 5353", destination)
	}
}
