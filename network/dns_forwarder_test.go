// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package network

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/types"
)

// Record types used by the record-type tests (RFC 1035, RFC 3596).
const (
	testRecordTypeA    uint16 = 1
	testRecordTypeAAAA uint16 = 28
)

// testNoReplyWait is how long a test listens before deciding no reply comes.
const testNoReplyWait = 200 * time.Millisecond

// testListenWait bounds the wait for a DNS listener to be bound.
const testListenWait = 2 * time.Second

// startMockDNSUpstream creates a UDP server that replies to every query with a
// single A record pointing to the given IP. Returns the listener address and a
// channel that receives every query name seen.
func startMockDNSUpstream(t *testing.T, responseIP net.IP, responseTTL uint32) (string, chan string) {
	t.Helper()
	udpAddress, _ := net.ResolveUDPAddr("udp", "127.0.0.1:0")
	connection, listenError := net.ListenUDP("udp", udpAddress)
	if listenError != nil {
		t.Fatalf("mock upstream listen: %v", listenError)
	}
	queriesReceived := make(chan string, 64)
	t.Cleanup(func() { connection.Close() })

	go func() {
		buffer := make([]byte, 512)
		for {
			bytesRead, remoteAddress, readError := connection.ReadFromUDP(buffer)
			if readError != nil {
				return
			}
			queryPacket := make([]byte, bytesRead)
			copy(queryPacket, buffer[:bytesRead])

			queryName, questionEndOffset := parseDNSQuestionName(queryPacket, 12)
			if queryName != "" {
				queriesReceived <- queryName
			}

			response := buildMockDNSResponse(queryPacket, questionEndOffset, responseIP, responseTTL)
			_, _ = connection.WriteToUDP(response, remoteAddress)
		}
	}()

	return connection.LocalAddr().String(), queriesReceived
}

// buildMockDNSResponse constructs a DNS response with one A record.
func buildMockDNSResponse(queryPacket []byte, questionEndOffset int, responseIP net.IP, ttlSeconds uint32) []byte {
	header := make([]byte, 12)
	copy(header[0:2], queryPacket[0:2])
	binary.BigEndian.PutUint16(header[2:4], 0x8180) // response, no error
	binary.BigEndian.PutUint16(header[4:6], 1)      // QDCOUNT
	binary.BigEndian.PutUint16(header[6:8], 1)      // ANCOUNT

	questionSection := queryPacket[12 : questionEndOffset+4]

	var answerSection []byte
	answerSection = append(answerSection, 0xC0, 0x0C) // pointer to question name
	answerSection = append(answerSection, 0, 1)       // TYPE A
	answerSection = append(answerSection, 0, 1)       // CLASS IN
	ttlBytes := make([]byte, 4)
	binary.BigEndian.PutUint32(ttlBytes, ttlSeconds)
	answerSection = append(answerSection, ttlBytes...)
	answerSection = append(answerSection, 0, 4) // RDLENGTH
	answerSection = append(answerSection, responseIP.To4()...)

	packet := make([]byte, 0, len(header)+len(questionSection)+len(answerSection))
	packet = append(packet, header...)
	packet = append(packet, questionSection...)
	packet = append(packet, answerSection...)
	return packet
}

func TestDNSForwarder_RouteCCALocalToUpstream(t *testing.T) {
	ccaUpstreamAddress, ccaQueries := startMockDNSUpstream(t, net.IPv4(10, 200, 0, 1), 30)
	systemUpstreamAddress, systemQueries := startMockDNSUpstream(t, net.IPv4(8, 8, 8, 8), 60)

	forwarder := NewDNSForwarder("127.0.0.1:0", ccaUpstreamAddress, systemUpstreamAddress)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go func() {
		_ = forwarder.Start(ctx)
	}()

	time.Sleep(50 * time.Millisecond)
	forwarderAddress := net.JoinHostPort("127.0.0.1", formatPort(forwarder.ListenPort()))

	queryPacket := buildDNSARecordQuery(0x1234, "metadata-db.cca.local")
	responsePacket := sendUDPQuery(t, forwarderAddress, queryPacket)

	if len(responsePacket) < 12 {
		t.Fatal("response too short")
	}

	select {
	case queryName := <-ccaQueries:
		if queryName != "metadata-db.cca.local" {
			t.Errorf("cca upstream received wrong query: %s", queryName)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cca upstream did not receive query")
	}

	select {
	case queryName := <-systemQueries:
		t.Errorf("system upstream should not receive cca.local queries, got: %s", queryName)
	default:
	}

	txid := binary.BigEndian.Uint16(responsePacket[0:2])
	if txid != 0x1234 {
		t.Errorf("response txid = %#04x, want 0x1234", txid)
	}
}

func TestDNSForwarder_RouteNonCCAToSystemUpstream(t *testing.T) {
	ccaUpstreamAddress, ccaQueries := startMockDNSUpstream(t, net.IPv4(10, 200, 0, 1), 30)
	systemUpstreamAddress, systemQueries := startMockDNSUpstream(t, net.IPv4(8, 8, 8, 8), 60)

	forwarder := NewDNSForwarder("127.0.0.1:0", ccaUpstreamAddress, systemUpstreamAddress)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go func() {
		_ = forwarder.Start(ctx)
	}()

	time.Sleep(50 * time.Millisecond)
	forwarderAddress := net.JoinHostPort("127.0.0.1", formatPort(forwarder.ListenPort()))

	queryPacket := buildDNSARecordQuery(0x5678, "example.com")
	sendUDPQuery(t, forwarderAddress, queryPacket)

	select {
	case queryName := <-systemQueries:
		if queryName != "example.com" {
			t.Errorf("system upstream received wrong query: %s", queryName)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("system upstream did not receive query")
	}

	select {
	case queryName := <-ccaQueries:
		t.Errorf("cca upstream should not receive non-cca queries, got: %s", queryName)
	default:
	}
}

func TestDNSForwarder_CacheHit(t *testing.T) {
	ccaUpstreamAddress, ccaQueries := startMockDNSUpstream(t, net.IPv4(10, 200, 0, 1), 30)
	systemUpstreamAddress, _ := startMockDNSUpstream(t, net.IPv4(8, 8, 8, 8), 60)

	forwarder := NewDNSForwarder("127.0.0.1:0", ccaUpstreamAddress, systemUpstreamAddress)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go func() {
		_ = forwarder.Start(ctx)
	}()

	time.Sleep(50 * time.Millisecond)
	forwarderAddress := net.JoinHostPort("127.0.0.1", formatPort(forwarder.ListenPort()))

	queryPacket1 := buildDNSARecordQuery(0x0001, "redis.cca.local")
	sendUDPQuery(t, forwarderAddress, queryPacket1)

	select {
	case <-ccaQueries:
	case <-time.After(2 * time.Second):
		t.Fatal("first query not forwarded")
	}

	queryPacket2 := buildDNSARecordQuery(0x0002, "redis.cca.local")
	responsePacket := sendUDPQuery(t, forwarderAddress, queryPacket2)

	txid := binary.BigEndian.Uint16(responsePacket[0:2])
	if txid != 0x0002 {
		t.Errorf("cached response txid = %#04x, want 0x0002 (txid should be patched)", txid)
	}

	select {
	case <-ccaQueries:
		t.Error("second query should have been served from cache, but upstream received it")
	case <-time.After(100 * time.Millisecond):
	}
}

func TestDNSForwarder_CacheExpiry(t *testing.T) {
	ccaUpstreamAddress, ccaQueries := startMockDNSUpstream(t, net.IPv4(10, 200, 0, 1), 1)
	systemUpstreamAddress, _ := startMockDNSUpstream(t, net.IPv4(8, 8, 8, 8), 60)

	forwarder := NewDNSForwarder("127.0.0.1:0", ccaUpstreamAddress, systemUpstreamAddress)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go func() {
		_ = forwarder.Start(ctx)
	}()

	time.Sleep(50 * time.Millisecond)
	forwarderAddress := net.JoinHostPort("127.0.0.1", formatPort(forwarder.ListenPort()))

	queryPacket := buildDNSARecordQuery(0x0010, "webserver.cca.local")
	sendUDPQuery(t, forwarderAddress, queryPacket)

	select {
	case <-ccaQueries:
	case <-time.After(2 * time.Second):
		t.Fatal("first query not forwarded")
	}

	time.Sleep(1100 * time.Millisecond)

	queryPacket2 := buildDNSARecordQuery(0x0011, "webserver.cca.local")
	sendUDPQuery(t, forwarderAddress, queryPacket2)

	select {
	case <-ccaQueries:
	case <-time.After(2 * time.Second):
		t.Fatal("second query should have been forwarded after cache expiry")
	}
}

func TestExtractTTLFromDNSResponse(t *testing.T) {
	queryPacket := buildDNSARecordQuery(0xABCD, "test.cca.local")
	_, questionEndOffset := parseDNSQuestionName(queryPacket, 12)
	response := buildMockDNSResponse(queryPacket, questionEndOffset, net.IPv4(10, 0, 0, 1), 15)

	ttlDuration := extractTTLFromDNSResponse(response)
	if ttlDuration != 15*time.Second {
		t.Errorf("TTL = %v, want 15s", ttlDuration)
	}
}

func TestExtractTTLFromDNSResponse_CapsAtMax(t *testing.T) {
	queryPacket := buildDNSARecordQuery(0xABCD, "test.cca.local")
	_, questionEndOffset := parseDNSQuestionName(queryPacket, 12)
	response := buildMockDNSResponse(queryPacket, questionEndOffset, net.IPv4(10, 0, 0, 1), 3600)

	ttlDuration := extractTTLFromDNSResponse(response)
	if ttlDuration != dnsCacheMaxTTL {
		t.Errorf("TTL = %v, want %v (capped)", ttlDuration, dnsCacheMaxTTL)
	}
}

func TestParseSystemResolvers_SkipsSelf(t *testing.T) {
	tempDir := t.TempDir()
	resolvPath := filepath.Join(tempDir, "resolv.conf")
	content := "nameserver 192.168.1.10\nnameserver 8.8.8.8\n"
	if writeError := os.WriteFile(resolvPath, []byte(content), 0600); writeError != nil {
		t.Fatal(writeError)
	}

	result := ParseSystemResolvers(resolvPath, "192.168.1.10")
	if result != "8.8.8.8:53" {
		t.Errorf("got %q, want %q", result, "8.8.8.8:53")
	}
}

func TestParseSystemResolvers_ReturnsFirstNonExcluded(t *testing.T) {
	tempDir := t.TempDir()
	resolvPath := filepath.Join(tempDir, "resolv.conf")
	content := "nameserver 10.0.0.1\nnameserver 8.8.4.4\n"
	if writeError := os.WriteFile(resolvPath, []byte(content), 0600); writeError != nil {
		t.Fatal(writeError)
	}

	result := ParseSystemResolvers(resolvPath, "192.168.1.99")
	if result != "10.0.0.1:53" {
		t.Errorf("got %q, want %q", result, "10.0.0.1:53")
	}
}

func TestParseSystemResolvers_FallbackOnMissing(t *testing.T) {
	result := ParseSystemResolvers("/nonexistent/resolv.conf", "")
	if result != "127.0.0.1:53" {
		t.Errorf("got %q, want %q", result, "127.0.0.1:53")
	}
}

// typedDNSUpstream is a mock upstream that answers by record type and records
// the record type of every packet it receives.
type typedDNSUpstream struct {
	mutex         sync.Mutex // protects receivedTypes
	receivedTypes []uint16   // one per packet; 0 for a packet without a complete question
	address       string     // UDP address the mock listens on
}

// receivedCount returns how many packets the mock upstream has received.
func (upstream *typedDNSUpstream) receivedCount() int {
	upstream.mutex.Lock()
	defer upstream.mutex.Unlock()
	return len(upstream.receivedTypes)
}

// startTypedDNSUpstream starts a mock that answers A with an A record and AAAA
// with an AAAA record. It does not answer a packet without a complete question.
func startTypedDNSUpstream(t *testing.T) *typedDNSUpstream {
	t.Helper()
	connection, listenError := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if listenError != nil {
		t.Fatalf("mock upstream listen: %v", listenError)
	}
	t.Cleanup(func() { _ = connection.Close() })
	upstream := &typedDNSUpstream{address: connection.LocalAddr().String()}

	go func() {
		buffer := make([]byte, 512)
		for {
			bytesRead, remoteAddress, readError := connection.ReadFromUDP(buffer)
			if readError != nil {
				return
			}
			queryPacket := append([]byte(nil), buffer[:bytesRead]...)
			queryName, nameEndOffset := parseDNSQuestionName(queryPacket, 12)
			var queryType uint16
			if queryName != "" && nameEndOffset+4 <= len(queryPacket) {
				queryType = binary.BigEndian.Uint16(queryPacket[nameEndOffset:])
			}
			upstream.mutex.Lock()
			upstream.receivedTypes = append(upstream.receivedTypes, queryType)
			upstream.mutex.Unlock()
			if queryType != 0 {
				_, _ = connection.WriteToUDP(buildTypedDNSResponse(queryPacket, queryType), remoteAddress)
			}
		}
	}()
	return upstream
}

// buildTypedDNSResponse answers a complete query with one record of its type.
func buildTypedDNSResponse(queryPacket []byte, queryType uint16) []byte {
	recordData := []byte(net.IPv4(192, 0, 2, 1).To4())
	if queryType == testRecordTypeAAAA {
		recordData = []byte(net.ParseIP("2001:db8::1"))
	}
	response := append([]byte(nil), queryPacket...)
	binary.BigEndian.PutUint16(response[2:4], 0x8180) // response, no error
	binary.BigEndian.PutUint16(response[6:8], 1)      // ANCOUNT
	response = append(response, 0xC0, 0x0C)           // pointer to question name
	response = binary.BigEndian.AppendUint16(response, queryType)
	response = binary.BigEndian.AppendUint16(response, 1)                       // class IN
	response = binary.BigEndian.AppendUint32(response, 30)                      // TTL
	response = binary.BigEndian.AppendUint16(response, uint16(len(recordData))) //nolint:gosec // 4 or 16
	return append(response, recordData...)
}

// waitForListenPort polls until the listener is bound and returns its address.
func waitForListenPort(t *testing.T, listenPort func() int) string {
	t.Helper()
	deadline := time.After(testListenWait)
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		if port := listenPort(); port != 0 {
			return net.JoinHostPort("127.0.0.1", formatPort(port))
		}
		select {
		case <-deadline:
			t.Fatal("DNS listener did not start")
		case <-ticker.C:
		}
	}
}

// startTestDNSForwarder runs a forwarder until the test ends; returns its address.
func startTestDNSForwarder(t *testing.T, ccaUpstream string, systemUpstream string) string {
	t.Helper()
	forwarder := NewDNSForwarder("127.0.0.1:0", ccaUpstream, systemUpstream)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = forwarder.Start(ctx) }()
	return waitForListenPort(t, forwarder.ListenPort)
}

// checkDNSReplyType returns an error unless the reply repeats a question of the
// wanted type and has exactly wantAnswers records, the first of that type.
func checkDNSReplyType(reply []byte, wantType uint16, wantAnswers uint16) error {
	_, nameEndOffset := parseDNSQuestionName(reply, 12)
	answerOffset := nameEndOffset + 4
	if nameEndOffset == 0 || answerOffset > len(reply) {
		return fmt.Errorf("reply has no complete question: %x", reply)
	}
	if questionType := binary.BigEndian.Uint16(reply[nameEndOffset:]); questionType != wantType {
		return fmt.Errorf("reply question type = %d, want %d", questionType, wantType)
	}
	if answerCount := binary.BigEndian.Uint16(reply[6:8]); answerCount != wantAnswers {
		return fmt.Errorf("reply ANCOUNT = %d, want %d", answerCount, wantAnswers)
	}
	if wantAnswers == 0 {
		return nil
	}
	if answerType := binary.BigEndian.Uint16(reply[answerOffset+2:]); answerType != wantType {
		return fmt.Errorf("answer record type = %d, want %d", answerType, wantType)
	}
	return nil
}

// expectNoDNSReply sends the packets from one socket and fails if any reply
// arrives within testNoReplyWait.
func expectNoDNSReply(t *testing.T, address string, packets [][]byte) {
	t.Helper()
	connection, dialError := net.Dial("udp", address)
	if dialError != nil {
		t.Fatalf("dial %s: %v", address, dialError)
	}
	defer func() { _ = connection.Close() }()
	for _, packet := range packets {
		if _, writeError := connection.Write(packet); writeError != nil {
			t.Fatalf("write query: %v", writeError)
		}
	}
	_ = connection.SetReadDeadline(time.Now().Add(testNoReplyWait))
	replyBuffer := make([]byte, 512)
	if bytesRead, readError := connection.Read(replyBuffer); readError == nil {
		t.Errorf("got a reply to an incomplete query: %x", replyBuffer[:bytesRead])
	}
}

func TestDNSForwarder_ServiceAAAAAfterAHasNoAnswer(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	controlPlaneAddress := startTestDNSServer(t, ctx, map[string]string{
		types.KeyNetworkVIPService("metadata-db"): "10.200.0.5",
	})
	forwarderAddress := startTestDNSForwarder(t, controlPlaneAddress, startTypedDNSUpstream(t).address)

	addressReply := sendUDPQuery(t, forwarderAddress, buildDNSQuery(1, "metadata-db.cca.local", testRecordTypeA))
	if checkError := checkDNSReplyType(addressReply, testRecordTypeA, 1); checkError != nil {
		t.Fatalf("A query: %v", checkError)
	}
	ipv6Query := buildDNSQuery(2, "metadata-db.cca.local", testRecordTypeAAAA)
	ipv6Reply := sendUDPQuery(t, forwarderAddress, ipv6Query)
	if checkError := checkDNSReplyType(ipv6Reply, testRecordTypeAAAA, 0); checkError != nil {
		t.Fatalf("AAAA query: %v", checkError)
	}
	if responseCode := binary.BigEndian.Uint16(ipv6Reply[2:4]) & 0x000F; responseCode != 0 {
		t.Errorf("AAAA RCODE = %d, want 0", responseCode)
	}
	if !strings.HasPrefix(string(ipv6Reply[12:]), string(ipv6Query[12:])) {
		t.Errorf("AAAA reply question = %x, want %x", ipv6Reply[12:], ipv6Query[12:])
	}
}

func TestDNSForwarder_CachesEachRecordTypeSeparately(t *testing.T) {
	orders := []struct {
		name        string
		recordTypes []uint16
	}{
		{"A first", []uint16{testRecordTypeA, testRecordTypeAAAA}},
		{"AAAA first", []uint16{testRecordTypeAAAA, testRecordTypeA}},
	}
	for _, order := range orders {
		t.Run(order.name, func(t *testing.T) {
			upstream := startTypedDNSUpstream(t)
			forwarderAddress := startTestDNSForwarder(t, upstream.address, upstream.address)
			firstReplies := make(map[uint16]string)
			for _, recordType := range order.recordTypes {
				reply := sendUDPQuery(t, forwarderAddress, buildDNSQuery(7, "example.com", recordType))
				if checkError := checkDNSReplyType(reply, recordType, 1); checkError != nil {
					t.Fatalf("first query, type %d: %v", recordType, checkError)
				}
				firstReplies[recordType] = string(reply)
			}
			for _, recordType := range order.recordTypes {
				reply := sendUDPQuery(t, forwarderAddress, buildDNSQuery(7, "example.com", recordType))
				if string(reply) != firstReplies[recordType] {
					t.Errorf("repeat of type %d = %x, want %x", recordType, reply, firstReplies[recordType])
				}
			}
			if upstream.receivedCount() != len(order.recordTypes) {
				t.Errorf("upstream queries = %d, want %d", upstream.receivedCount(), len(order.recordTypes))
			}
		})
	}
}

// Every client asks A and then AAAA, so the first AAAA query of the run always
// meets a cached A reply if the cache ignores the record type.
func TestDNSForwarder_ConcurrentRecordTypes(t *testing.T) {
	const clientCount = 20
	upstream := startTypedDNSUpstream(t)
	forwarderAddress := startTestDNSForwarder(t, upstream.address, upstream.address)

	var clients sync.WaitGroup
	for clientIndex := 0; clientIndex < clientCount; clientIndex++ {
		clients.Add(1)
		go func() {
			defer clients.Done()
			for _, recordType := range []uint16{testRecordTypeA, testRecordTypeAAAA} {
				query := buildDNSQuery(uint16(clientIndex), "example.com", recordType) //nolint:gosec // small index
				reply, queryError := sendDNSQueryAndReadResponse(forwarderAddress, query)
				if queryError == nil {
					queryError = checkDNSReplyType(reply, recordType, 1)
				}
				if queryError != nil {
					t.Errorf("client %d, type %d: %v", clientIndex, recordType, queryError)
				}
			}
		}()
	}
	clients.Wait()
}

func TestDNSForwarder_CacheIgnoresLetterCase(t *testing.T) {
	upstream := startTypedDNSUpstream(t)
	forwarderAddress := startTestDNSForwarder(t, upstream.address, upstream.address)

	sendUDPQuery(t, forwarderAddress, buildDNSQuery(1, "redis.cca.local", testRecordTypeA))
	reply := sendUDPQuery(t, forwarderAddress, buildDNSQuery(2, "Redis.CCA.local", testRecordTypeA))
	if checkError := checkDNSReplyType(reply, testRecordTypeA, 1); checkError != nil {
		t.Fatal(checkError)
	}
	if upstream.receivedCount() != 1 {
		t.Errorf("upstream queries = %d, want 1", upstream.receivedCount())
	}
}

func TestDNSForwarder_IgnoresIncompleteQuestion(t *testing.T) {
	upstream := startTypedDNSUpstream(t)
	forwarderAddress := startTestDNSForwarder(t, upstream.address, upstream.address)
	completeQuery := buildDNSQuery(3, "web.cca.local", testRecordTypeA)

	// From right after the name up to one byte short of complete.
	var cutOffQueries [][]byte
	for length := len(completeQuery) - 4; length < len(completeQuery); length++ {
		cutOffQueries = append(cutOffQueries, completeQuery[:length])
	}
	expectNoDNSReply(t, forwarderAddress, cutOffQueries)
	if upstream.receivedCount() != 0 {
		t.Errorf("incomplete queries reached the upstream: %d", upstream.receivedCount())
	}
	reply := sendUDPQuery(t, forwarderAddress, completeQuery)
	if checkError := checkDNSReplyType(reply, testRecordTypeA, 1); checkError != nil {
		t.Fatal(checkError)
	}
}

// Names that look alike as text but differ on the wire must not share a cached
// reply. Each case asks the odd name first, then the other one.
func TestDNSForwarder_LookAlikeNamesDoNotShareReplies(t *testing.T) {
	// wireQuery builds an A query whose name is given in wire form.
	wireQuery := func(wireName string) []byte {
		query := buildDNSQuery(1, "", testRecordTypeA)[:12]
		return append(query, wireName+"\x00\x00\x01\x00\x01"...)
	}
	const normalName = "\x05kafka\x03cca\x05local"
	cases := []struct {
		name, firstName, secondName string
	}{
		{"dot in label", "\x09kafka.cca\x05local", normalName},
		{"Kelvin sign", "\x07\u212Aafka\x03cca\x05local", normalName},
		{"invalid UTF-8 bytes", "\x05kafk\xff\x03cca\x05local", "\x05kafk\xfe\x03cca\x05local"},
	}
	for _, lookAlike := range cases {
		t.Run(lookAlike.name, func(t *testing.T) {
			upstream := startTypedDNSUpstream(t)
			forwarderAddress := startTestDNSForwarder(t, upstream.address, upstream.address)
			sendUDPQuery(t, forwarderAddress, wireQuery(lookAlike.firstName))
			secondQuery := wireQuery(lookAlike.secondName)
			reply := sendUDPQuery(t, forwarderAddress, secondQuery)
			if !strings.HasPrefix(string(reply[12:]), string(secondQuery[12:])) {
				t.Errorf("reply question = %q, want %q", reply[12:], secondQuery[12:])
			}
		})
	}
}

// Values used by the upstream-reply tests.
const (
	testRecordTypeOPT      uint16 = 41    // EDNS pseudo-record type (RFC 6891)
	testEDNSPayloadSize    uint16 = 65535 // reply size an EDNS test client accepts
	testMaxDatagramSize           = 65535 // read buffer that holds any UDP reply
	testLargestUDPPayload         = 65507 // largest payload a UDP datagram carries over IPv4
	testRepeatWrongReplyAt        = 500 * time.Millisecond
)

// scriptedDNSUpstream is a mock upstream whose replies the test decides.
type scriptedDNSUpstream struct {
	mutex   sync.Mutex // protects queries
	queries [][]byte   // every packet received, in order
	address string     // UDP address the mock listens on
}

// received returns a copy of the list of packets the mock has received.
func (upstream *scriptedDNSUpstream) received() [][]byte {
	upstream.mutex.Lock()
	defer upstream.mutex.Unlock()
	return append([][]byte(nil), upstream.queries...)
}

// startScriptedDNSUpstream calls respond for every query with its number
// (from 0) and a function that sends one packet back to the sender.
func startScriptedDNSUpstream(t *testing.T, respond func(queryIndex int, query []byte, send func([]byte))) *scriptedDNSUpstream {
	t.Helper()
	connection, listenError := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if listenError != nil {
		t.Fatalf("mock upstream listen: %v", listenError)
	}
	t.Cleanup(func() { _ = connection.Close() })
	upstream := &scriptedDNSUpstream{address: connection.LocalAddr().String()}

	go func() {
		buffer := make([]byte, testMaxDatagramSize)
		for {
			bytesRead, remoteAddress, readError := connection.ReadFromUDP(buffer)
			if readError != nil {
				return
			}
			query := append([]byte(nil), buffer[:bytesRead]...)
			upstream.mutex.Lock()
			queryIndex := len(upstream.queries)
			upstream.queries = append(upstream.queries, query)
			upstream.mutex.Unlock()
			respond(queryIndex, query, func(packet []byte) { _, _ = connection.WriteToUDP(packet, remoteAddress) })
		}
	}()
	return upstream
}

// matchingDNSReply answers a query with one A record for the given address.
func matchingDNSReply(query []byte, address net.IP) []byte {
	_, nameEndOffset := parseDNSQuestionName(query, 12)
	return buildMockDNSResponse(query, nameEndOffset, address, 30)
}

// sizedDNSReply answers a query with one record that pads the reply to size.
func sizedDNSReply(query []byte, size int) []byte {
	_, nameEndOffset := parseDNSQuestionName(query, 12)
	reply := append([]byte(nil), query[:nameEndOffset+4]...)
	binary.BigEndian.PutUint16(reply[2:4], 0x8180) // response, no error
	binary.BigEndian.PutUint16(reply[6:8], 1)      // ANCOUNT
	binary.BigEndian.PutUint16(reply[10:12], 0)    // ARCOUNT
	reply = append(reply, 0xC0, 0x0C, 0, 16, 0, 1) // name pointer, TXT, IN
	reply = binary.BigEndian.AppendUint32(reply, 30)
	dataLength := size - len(reply) - 2
	reply = binary.BigEndian.AppendUint16(reply, uint16(dataLength)) //nolint:gosec // below 65536
	for index := 0; index < dataLength; index++ {
		reply = append(reply, byte(index))
	}
	return reply
}

// ednsDNSQuery builds a query that carries an EDNS record allowing large replies.
func ednsDNSQuery(transactionID uint16, domainName string) []byte {
	query := buildDNSQuery(transactionID, domainName, testRecordTypeA)
	binary.BigEndian.PutUint16(query[10:12], 1) // ARCOUNT
	query = append(query, 0)                    // root name
	query = binary.BigEndian.AppendUint16(query, testRecordTypeOPT)
	query = binary.BigEndian.AppendUint16(query, testEDNSPayloadSize)
	return append(query, 0, 0, 0, 0, 0, 0) // extended flags, RDLENGTH
}

// wrongDNSReplies returns packets that must not be taken as the reply to query.
// Each well-formed one carries an address the matching reply does not have.
func wrongDNSReplies(query []byte) [][]byte {
	wrongAddress := net.IPv4(203, 0, 113, 66)
	otherID := matchingDNSReply(query, wrongAddress)
	otherID[1]++
	otherName := matchingDNSReply(query, wrongAddress)
	otherName[13] ^= 1
	_, nameEndOffset := parseDNSQuestionName(query, 12)
	otherType := matchingDNSReply(query, wrongAddress)
	binary.BigEndian.PutUint16(otherType[nameEndOffset:], testRecordTypeAAAA)
	otherClass := matchingDNSReply(query, wrongAddress)
	binary.BigEndian.PutUint16(otherClass[nameEndOffset+2:], 3)
	notResponse := matchingDNSReply(query, wrongAddress)
	notResponse[2] &^= 0x80
	noQuestion := matchingDNSReply(query, wrongAddress)
	binary.BigEndian.PutUint16(noQuestion[4:6], 0)
	full := matchingDNSReply(query, wrongAddress)
	return [][]byte{otherID, otherName, otherType, otherClass, notResponse, noQuestion,
		{}, full[:1], full[:11]}
}

// dialDNSClient opens a client socket to the forwarder, closed at test end.
func dialDNSClient(t *testing.T, address string) net.Conn {
	t.Helper()
	connection, dialError := net.Dial("udp", address)
	if dialError != nil {
		t.Fatalf("dial %s: %v", address, dialError)
	}
	t.Cleanup(func() { _ = connection.Close() })
	return connection
}

// exchangeDNS sends a query and reads one reply of any size within wait.
func exchangeDNS(t *testing.T, connection net.Conn, query []byte, wait time.Duration) ([]byte, error) {
	t.Helper()
	if _, writeError := connection.Write(query); writeError != nil {
		t.Fatalf("write query: %v", writeError)
	}
	_ = connection.SetReadDeadline(time.Now().Add(wait))
	buffer := make([]byte, testMaxDatagramSize)
	bytesRead, readError := connection.Read(buffer)
	if readError != nil {
		return nil, readError
	}
	return buffer[:bytesRead], nil
}

// askDNS sends a query from a new socket and returns the reply, failing if none comes.
func askDNS(t *testing.T, address string, query []byte) []byte {
	t.Helper()
	reply, exchangeError := exchangeDNS(t, dialDNSClient(t, address), query, testListenWait)
	if exchangeError != nil {
		t.Fatalf("read reply: %v", exchangeError)
	}
	return reply
}

func TestDNSForwarder_QueryOptionsDoNotShareReplies(t *testing.T) {
	t.Parallel()
	const largeSize = 1000
	plainAddress := net.IPv4(192, 0, 2, 7)
	upstream := startScriptedDNSUpstream(t, func(_ int, query []byte, send func([]byte)) {
		if binary.BigEndian.Uint16(query[10:12]) > 0 {
			send(sizedDNSReply(query, largeSize))
			return
		}
		send(matchingDNSReply(query, plainAddress))
	})
	forwarderAddress := startTestDNSForwarder(t, upstream.address, upstream.address)

	if reply := askDNS(t, forwarderAddress, ednsDNSQuery(1, "example.com")); len(reply) != largeSize {
		t.Errorf("EDNS reply length = %d, want %d", len(reply), largeSize)
	}
	plainQuery := buildDNSQuery(2, "example.com", testRecordTypeA)
	reply := askDNS(t, forwarderAddress, plainQuery)
	if want := matchingDNSReply(plainQuery, plainAddress); !bytes.Equal(reply, want) {
		t.Errorf("plain query got %d bytes, want the %d-byte reply made for it", len(reply), len(want))
	}
	if count := len(upstream.received()); count != 2 {
		t.Errorf("upstream queries = %d, want 2", count)
	}
}

func TestDNSForwarder_IgnoresRepliesThatDoNotMatch(t *testing.T) {
	t.Parallel()
	rightAddress := net.IPv4(192, 0, 2, 8)
	upstream := startScriptedDNSUpstream(t, func(_ int, query []byte, send func([]byte)) {
		for _, packet := range wrongDNSReplies(query) {
			send(packet)
		}
		// The matching reply repeats the name in another letter case.
		reply := matchingDNSReply(query, rightAddress)
		reply[13] -= 'a' - 'A'
		send(reply)
	})
	forwarderAddress := startTestDNSForwarder(t, upstream.address, upstream.address)

	query := buildDNSQuery(0x4242, "example.com", testRecordTypeA)
	want := matchingDNSReply(query, rightAddress)
	want[13] -= 'a' - 'A'
	client := dialDNSClient(t, forwarderAddress)
	for _, step := range []string{"forwarded", "cached"} {
		reply, exchangeError := exchangeDNS(t, client, query, testListenWait)
		if exchangeError != nil {
			t.Fatalf("%s query: %v", step, exchangeError)
		}
		if !bytes.Equal(reply, want) {
			t.Fatalf("%s reply = %x, want %x", step, reply, want)
		}
	}
	if count := len(upstream.received()); count != 1 {
		t.Errorf("upstream queries = %d, want 1", count)
	}
}

// The first query gets only wrong packets until after the time limit, then a
// matching reply that must be too late: wrong packets must not extend it.
func TestDNSForwarder_SurvivesOnlyWrongReplies(t *testing.T) {
	t.Parallel()
	rightAddress := net.IPv4(192, 0, 2, 9)
	upstream := startScriptedDNSUpstream(t, func(queryIndex int, query []byte, send func([]byte)) {
		if queryIndex == 1 {
			return // the first query's packet, sent again
		}
		if queryIndex > 1 {
			send(matchingDNSReply(query, rightAddress))
			return
		}
		full := matchingDNSReply(query, rightAddress)
		send(full[:1]) // first, so that a forwarder that relays it is shown to fail
		go func() {
			ticker := time.NewTicker(testRepeatWrongReplyAt)
			defer ticker.Stop()
			late := time.After(dnsForwarderReadTimeout + testRepeatWrongReplyAt)
			for {
				for _, packet := range wrongDNSReplies(query) {
					send(packet)
				}
				select {
				case <-late:
					send(full)
					return
				case <-ticker.C:
				}
			}
		}()
	})
	forwarderAddress := startTestDNSForwarder(t, upstream.address, upstream.address)

	query := buildDNSQuery(5, "example.com", testRecordTypeA)
	client := dialDNSClient(t, forwarderAddress)
	if reply, exchangeError := exchangeDNS(t, client, query, dnsForwarderReadTimeout+time.Second); exchangeError == nil {
		t.Fatalf("got a reply when only wrong ones arrived in time: %x", reply)
	}
	reply := askDNS(t, forwarderAddress, query)
	if want := matchingDNSReply(query, rightAddress); !bytes.Equal(reply, want) {
		t.Errorf("next reply = %x, want %x", reply, want)
	}
	if count := len(upstream.received()); count != 3 {
		t.Errorf("upstream queries = %d, want 3 (nothing cached)", count)
	} else if received := upstream.received(); !bytes.Equal(received[1], received[0]) {
		t.Errorf("second packet %x, want the first one again %x", received[1], received[0])
	}
}

func TestDNSForwarder_UsesItsOwnTransactionID(t *testing.T) {
	t.Parallel()
	const queryCount = 20
	const clientID uint16 = 0x1234
	// Two random 16-bit IDs may collide; three collisions in one run do not happen.
	const allowedCollisions = 2
	upstream := startScriptedDNSUpstream(t, func(_ int, query []byte, send func([]byte)) {
		send(matchingDNSReply(query, net.IPv4(192, 0, 2, 10)))
	})
	forwarderAddress := startTestDNSForwarder(t, upstream.address, upstream.address)

	for index := 0; index < queryCount; index++ {
		query := buildDNSQuery(clientID, "host"+formatPort(index)+".example.com", testRecordTypeA)
		if reply := askDNS(t, forwarderAddress, query); binary.BigEndian.Uint16(reply) != clientID {
			t.Fatalf("reply ID = %#04x, want %#04x", binary.BigEndian.Uint16(reply), clientID)
		}
	}
	seenIDs := make(map[uint16]bool)
	for _, query := range upstream.received() {
		seenIDs[binary.BigEndian.Uint16(query)] = true
	}
	if len(seenIDs) < queryCount-allowedCollisions {
		t.Errorf("distinct upstream IDs = %d of %d queries: %v", len(seenIDs), queryCount, seenIDs)
	}
}

func TestDNSForwarder_RelaysLargeRepliesWhole(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name        string
		size        int
		wantQueries int // upstream queries after asking twice
	}{
		{"1000 bytes", 1000, 1},
		{"4096 bytes", 4096, 1},
		{"4097 bytes", 4097, 2},
		{"5000 bytes", 5000, 2},
		{"largest UDP payload", testLargestUDPPayload, 2},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			upstream := startScriptedDNSUpstream(t, func(_ int, query []byte, send func([]byte)) {
				send(sizedDNSReply(query, testCase.size))
			})
			forwarderAddress := startTestDNSForwarder(t, upstream.address, upstream.address)
			for _, transactionID := range []uint16{11, 12} {
				query := ednsDNSQuery(transactionID, "example.com")
				reply := askDNS(t, forwarderAddress, query)
				if want := sizedDNSReply(query, testCase.size); !bytes.Equal(reply, want) {
					t.Fatalf("reply %d: %d bytes, want %d unchanged but for the ID", transactionID, len(reply), len(want))
				}
			}
			if count := len(upstream.received()); count != testCase.wantQueries {
				t.Errorf("upstream queries = %d, want %d", count, testCase.wantQueries)
			}
		})
	}
}

// Not parallel: it compares process memory before and while queries wait. Stacks
// count too, because a buffer below 64 KiB can be allocated on one.
func TestDNSForwarder_WaitingQueriesHoldNoReplyBuffer(t *testing.T) {
	const pendingQueryCount = 200
	// Far below the reply buffer, far above what a waiting query needs.
	const maxBytesPerQuery = dnsUpstreamReadBufferSize / 4
	arrived := make(chan struct{}, 1)
	upstream := startScriptedDNSUpstream(t, func(int, []byte, func([]byte)) { arrived <- struct{}{} })
	client := dialDNSClient(t, startTestDNSForwarder(t, upstream.address, upstream.address))

	// Two collections also empty sync.Pool.
	memoryInUse := func() int64 {
		runtime.GC()
		runtime.GC()
		var statistics runtime.MemStats
		runtime.ReadMemStats(&statistics)
		return int64(statistics.HeapAlloc + statistics.StackInuse) //nolint:gosec // far below the int64 limit
	}
	memoryBefore := memoryInUse()
	// One at a time, so that no query is dropped. All stay pending: the whole
	// loop and the measurement take far less than the forwarder's time limit.
	for index := 0; index < pendingQueryCount; index++ {
		// Half for each upstream: one client may not hold 200 slots of one.
		domain := ".example.com"
		if index < pendingQueryCount/2 {
			domain = ".cca.local"
		}
		query := buildDNSQuery(1, "host"+formatPort(index)+domain, testRecordTypeA)
		if _, writeError := client.Write(query); writeError != nil {
			t.Fatalf("write query: %v", writeError)
		}
		select {
		case <-arrived:
		case <-time.After(testListenWait):
			t.Fatalf("query %d did not reach the upstream", index)
		}
	}
	bytesPerQuery := (memoryInUse() - memoryBefore) / pendingQueryCount
	t.Logf("memory growth per waiting query: %d bytes", bytesPerQuery)
	if bytesPerQuery > maxBytesPerQuery {
		t.Errorf("memory growth per waiting query = %d bytes, want at most %d", bytesPerQuery, maxBytesPerQuery)
	}
}

func TestDNSForwarder_DoesNotCacheCutReplies(t *testing.T) {
	t.Parallel()
	upstream := startScriptedDNSUpstream(t, func(_ int, query []byte, send func([]byte)) {
		reply := matchingDNSReply(query, net.IPv4(192, 0, 2, 11))
		reply[2] |= 0x02 // TC
		send(reply)
	})
	forwarderAddress := startTestDNSForwarder(t, upstream.address, upstream.address)

	for _, transactionID := range []uint16{21, 22} {
		reply := askDNS(t, forwarderAddress, buildDNSQuery(transactionID, "example.com", testRecordTypeA))
		if reply[2]&0x02 == 0 {
			t.Errorf("reply %d lost the TC mark: %x", transactionID, reply)
		}
	}
	if count := len(upstream.received()); count != 2 {
		t.Errorf("upstream queries = %d, want 2", count)
	}
}

// sendUDPQuery sends a DNS query to the given address and reads the response.
func sendUDPQuery(t *testing.T, address string, queryPacket []byte) []byte {
	t.Helper()
	udpAddress, _ := net.ResolveUDPAddr("udp", address)
	connection, dialError := net.DialUDP("udp", nil, udpAddress)
	if dialError != nil {
		t.Fatalf("dial %s: %v", address, dialError)
	}
	defer connection.Close()

	_ = connection.SetDeadline(time.Now().Add(3 * time.Second))
	if _, writeError := connection.Write(queryPacket); writeError != nil {
		t.Fatalf("write query: %v", writeError)
	}

	responseBuffer := make([]byte, 512)
	bytesRead, readError := connection.Read(responseBuffer)
	if readError != nil {
		t.Fatalf("read response: %v", readError)
	}
	return responseBuffer[:bytesRead]
}

// formatPort converts an int port to a string for net.JoinHostPort.
func formatPort(port int) string {
	return strconv.Itoa(port)
}
