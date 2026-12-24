// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package network

import (
	"context"
	"net"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Setup of the isolated network of TestDNSReplyNeverWaits.
const (
	testNamespaceEnvironment = "CCATTLER_DNS_NAMESPACE_TEST" // set in the child process
	testNamespaceSkipMarker  = "namespace unusable: "        // child output that means skip
	testNamespaceAddress     = "10.9.0.1"                    // the DNS listener's address
	testAbsentAddresses      = 200                           // destinations nobody has
	testReplyFloodDuration   = 4 * time.Second               // longer than address resolution takes
	testLongestReply         = 500 * time.Millisecond        // a send that waits takes about 3 s
)

// TestDNSReplyNeverWaits runs itself again in its own user and network
// namespace, where replies to absent addresses fill the send buffer.
func TestDNSReplyNeverWaits(t *testing.T) {
	if os.Getenv(testNamespaceEnvironment) != "" {
		checkDNSRepliesNeverWait(t)
		return
	}
	child := exec.Command(os.Args[0], "-test.run=^TestDNSReplyNeverWaits$", "-test.v", "-test.timeout=60s") //nolint:gosec // this binary
	child.Env = append(os.Environ(), testNamespaceEnvironment+"=1")
	child.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWNET,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}},
		Pdeathsig:   syscall.SIGKILL,
	}
	var output strings.Builder
	child.Stdout, child.Stderr = &output, &output
	if startError := child.Start(); startError != nil {
		t.Skipf("namespaces are not allowed here: %v", startError)
	}
	waitError := child.Wait()
	if _, reason, unusable := strings.Cut(output.String(), testNamespaceSkipMarker); unusable {
		t.Skip(testNamespaceSkipMarker + reason)
	}
	if waitError != nil {
		t.Fatalf("in the namespace: %v\n%s", waitError, output.String())
	}
}

// setUpTestLink gives the namespace a link with a /24 on which nobody answers.
func setUpTestLink(t *testing.T) {
	t.Helper()
	ipCommand, lookError := exec.LookPath("ip")
	if lookError != nil {
		ipCommand = "/usr/sbin/ip"
	}
	for _, arguments := range []string{
		"link add v0 type veth peer name v1", "addr add " + testNamespaceAddress + "/24 dev v0",
		"link set v0 up", "link set v1 up", "link set lo up",
	} {
		output, runError := exec.Command(ipCommand, strings.Fields(arguments)...).CombinedOutput() //nolint:gosec // fixed
		if runError != nil {
			t.Skipf("%sip %s: %v %s", testNamespaceSkipMarker, arguments, runError, output)
		}
	}
	waitForCount(t, "link running", func() int64 {
		link, linkError := net.InterfaceByName("v0")
		if linkError != nil || link.Flags&net.FlagRunning == 0 {
			return 0
		}
		return 1
	}, 1, testAnswerWait)
}

// checkDNSRepliesNeverWait sends every kind of reply to absent addresses and
// checks that none waits and that the forwarder still reads queries.
func checkDNSRepliesNeverWait(t *testing.T) {
	setUpTestLink(t)
	upstream := startSilentDNSUpstream(t)
	forwarder := NewDNSForwarder(testNamespaceAddress+":0", upstream.address, upstream.address)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = forwarder.Start(ctx) }()
	waitForCount(t, "forwarder listening", func() int64 { return int64(min(forwarder.ListenPort(), 1)) }, 1, testListenWait)

	cachedQuery := buildDNSARecordQuery(1, "cached.example.com")
	cachedReply := matchingDNSReply(cachedQuery, net.IPv4(192, 0, 2, 9))
	forwarder.cache.put(newTestDNSCacheKey(t, cachedQuery), cachedReply, time.Minute)
	forwarder.mutex.Lock()
	connection := forwarder.udpConnection
	forwarder.mutex.Unlock()

	resolver := &hangingDNSResolver{}
	resolver.recovered.Store(true)
	dnsServer := NewDNSServer(resolver, "")
	// Every way a reply is sent: relayed, A record, empty and NXDOMAIN.
	sendKinds := []func(destination *net.UDPAddr){
		func(destination *net.UDPAddr) { relayDNSResponse(connection, destination, cachedQuery, cachedReply) },
		func(destination *net.UDPAddr) {
			dnsServer.handleDNSQuery(ctx, connection, destination, buildDNSARecordQuery(2, "web.cca.local"))
		},
		func(destination *net.UDPAddr) {
			dnsServer.handleDNSQuery(ctx, connection, destination, buildDNSQuery(3, "web.cca.local", testRecordTypeAAAA))
		},
		func(destination *net.UDPAddr) {
			dnsServer.handleDNSQuery(ctx, connection, destination, buildDNSARecordQuery(4, "example.com"))
		},
	}
	var longest time.Duration
	sends := 0
	for start := time.Now(); time.Since(start) < testReplyFloodDuration; sends++ {
		destination := &net.UDPAddr{IP: net.IPv4(10, 9, 0, byte(2+sends%testAbsentAddresses)), Port: 1234}
		sendStart := time.Now()
		sendKinds[sends%len(sendKinds)](destination)
		longest = max(longest, time.Since(sendStart))
	}
	t.Logf("%d replies, longest %v", sends, longest)
	if longest > testLongestReply {
		t.Errorf("a reply waited %v, want none to wait", longest)
	}

	// The buffer is full now: an inline reply, then a query the loop must read.
	client := dialDNSClient(t, net.JoinHostPort(testNamespaceAddress, formatPort(forwarder.ListenPort())))
	for _, query := range [][]byte{cachedQuery, buildDNSARecordQuery(5, "uncached.example.com")} {
		if _, writeError := client.Write(query); writeError != nil {
			t.Fatalf("write query: %v", writeError)
		}
	}
	waitForCount(t, "queries the forwarder passed on",
		func() int64 { return int64(len(upstream.distinct())) }, 1, testLongestReply)

	// Proof that the flood did fill the buffer: an ordinary send has to wait.
	_ = connection.SetWriteDeadline(time.Now().Add(testLongestReply))
	var writeError error
	for attempt := 0; writeError == nil && attempt < 10*testAbsentAddresses; attempt++ {
		_, writeError = connection.WriteToUDP(cachedReply,
			&net.UDPAddr{IP: net.IPv4(10, 9, 0, byte(2+attempt%testAbsentAddresses)), Port: 1234})
	}
	if writeError == nil {
		t.Error("the send buffer never filled, so the test showed nothing")
	}
}
