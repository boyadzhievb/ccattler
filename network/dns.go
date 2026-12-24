// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package network

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
)

// DefaultDNSDomain is the DNS suffix used for service discovery. Queries for
// "<service>.cca.local" are resolved to the service's VIP.
const DefaultDNSDomain = "cca.local"

// dnsReadBufferSize is the byte size of the UDP read buffer for incoming DNS
// queries. 512 bytes is the standard maximum size for DNS messages over UDP
// (RFC 1035 Section 2.3.4).
const dnsReadBufferSize = 512

// dnsServerQueryTimeout bounds the handling of one query in the control plane's
// server; a forwarder has given up after that time.
const dnsServerQueryTimeout = 3 * time.Second

// dnsLabelSeparator separates the labels of a DNS name; a service name is
// one label (M230 D14).
const dnsLabelSeparator = "."

// dnsHeaderLength is the byte size of a DNS message header (RFC 1035 4.1.1).
const dnsHeaderLength = 12

// dnsTypeAndClassLength is the byte size of QTYPE plus QCLASS, which follow the
// name in a question (RFC 1035 4.1.2).
const dnsTypeAndClassLength = 4

// dnsRecordTypeA is the record type of an IPv4 address record.
const dnsRecordTypeA uint16 = 1

// dnsQuestion is the first question of a DNS query.
type dnsQuestion struct {
	queryName  string // dotted name, in the letter case as queried
	wireName   string // name in wire form, length bytes included, ASCII lowercased
	queryType  uint16 // QTYPE, e.g. 1 for A, 28 for AAAA
	queryClass uint16 // QCLASS, 1 for IN
	endOffset  int    // offset just past QCLASS; never beyond the packet
}

// DNSServer is a lightweight UDP DNS server that resolves service names to
// their virtual IP addresses by reading VIP facts from the state store via
// a ServiceResolver. It handles only A-record queries for the
// *.cca.local domain; all other queries receive NXDOMAIN.
type DNSServer struct {
	// resolver is used to look up VIP addresses for service names.
	resolver ServiceResolver
	// listenAddress is the UDP address the server binds to (e.g. ":15353").
	listenAddress string
	// domain is the DNS suffix to match (default "cca.local").
	domain string
	// limiter bounds the queries handled at once.
	limiter *dnsLimiter
	// mutex protects the connection during concurrent access and shutdown.
	mutex sync.Mutex
	// udpConnection is the active UDP listener, set after Start is called.
	udpConnection *net.UDPConn
}

// NewDNSServer creates a DNS server that resolves service names using the
// provided resolver. It listens on the given address (e.g. ":15353").
func NewDNSServer(resolver ServiceResolver, listenAddress string) *DNSServer {
	return &DNSServer{
		resolver:      resolver,
		listenAddress: listenAddress,
		domain:        DefaultDNSDomain,
		limiter:       newDNSLimiter(dnsServerClientLimit, dnsServerTotalLimit, newDNSDropLog("DNS server")),
	}
}

// Start begins listening for DNS queries on the configured UDP address. It
// blocks until the provided context is cancelled. Each query within the limits
// is handled in its own goroutine; one over a limit is dropped.
func (dnsServer *DNSServer) Start(ctx context.Context) error {
	udpAddress, err := net.ResolveUDPAddr("udp", dnsServer.listenAddress)
	if err != nil {
		return fmt.Errorf("resolving DNS listen address: %w", err)
	}

	udpConnection, err := net.ListenUDP("udp", udpAddress)
	if err != nil {
		return fmt.Errorf("starting DNS listener: %w", err)
	}

	dnsServer.mutex.Lock()
	dnsServer.udpConnection = udpConnection
	dnsServer.mutex.Unlock()

	go func() {
		<-ctx.Done()
		_ = udpConnection.Close()
	}()

	packetBuffer := make([]byte, dnsReadBufferSize)
	for {
		bytesRead, remoteAddress, err := udpConnection.ReadFromUDP(packetBuffer)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			continue
		}
		if !isDNSQueryMessage(packetBuffer[:bytesRead]) {
			continue
		}
		clientAddress := dnsClientAddress(remoteAddress)
		if !dnsServer.limiter.acquire(clientAddress) {
			continue
		}
		packetCopy := make([]byte, bytesRead)
		copy(packetCopy, packetBuffer[:bytesRead])
		go func() {
			defer dnsServer.limiter.release(clientAddress)
			queryContext, cancelQuery := context.WithTimeout(ctx, dnsServerQueryTimeout)
			defer cancelQuery()
			dnsServer.handleDNSQuery(queryContext, udpConnection, remoteAddress, packetCopy)
		}()
	}
}

// ListenPort returns the actual port the DNS server is listening on. This is
// useful in tests where port 0 is used for automatic assignment.
func (dnsServer *DNSServer) ListenPort() int {
	dnsServer.mutex.Lock()
	defer dnsServer.mutex.Unlock()
	if dnsServer.udpConnection == nil {
		return 0
	}
	localAddress, _ := dnsServer.udpConnection.LocalAddr().(*net.UDPAddr)
	return localAddress.Port
}

// handleDNSQuery processes a single DNS query packet. It extracts the query
// name, checks if it matches a service in the cca.local domain, resolves
// the VIP, and sends back a DNS response with an A record.
func (dnsServer *DNSServer) handleDNSQuery(ctx context.Context, connection *net.UDPConn, remoteAddress *net.UDPAddr, queryPacket []byte) {
	question, complete := parseDNSQuestion(queryPacket)
	if !complete {
		return
	}
	transactionID := binary.BigEndian.Uint16(queryPacket[0:2])
	questionSection := queryPacket[dnsHeaderLength:question.endOffset]

	// Only handle A record queries. For AAAA and other types, return an empty
	// NOERROR response so resolvers don't see a question/answer mismatch.
	if question.queryType != dnsRecordTypeA {
		dnsServer.sendEmptyResponse(connection, remoteAddress, transactionID, questionSection)
		return
	}

	// Extract the service name by stripping the domain suffix.
	queryNameLower := lowercaseASCII(question.queryName)
	domainSuffix := "." + dnsServer.domain
	if !strings.HasSuffix(queryNameLower, domainSuffix) {
		dnsServer.sendNXDomainResponse(connection, remoteAddress, transactionID, questionSection)
		return
	}
	nameBelowDomain := queryNameLower[:len(queryNameLower)-len(domainSuffix)]
	// Only one label names a service (M230 D14); any other name, or a VIP
	// miss, falls back to the container hostname record as queried.
	serviceName := nameBelowDomain
	var virtualIP string
	var err error
	if !strings.Contains(nameBelowDomain, dnsLabelSeparator) {
		virtualIP, err = dnsServer.resolver.ResolveVIP(ctx, serviceName)
	}
	if err != nil || virtualIP == "" {
		virtualIP, err = dnsServer.resolver.ResolveHostname(ctx, nameBelowDomain)
		if err != nil || virtualIP == "" {
			// A store that did not answer in time does not say the name is unknown.
			if ctx.Err() != nil {
				return
			}
			dnsServer.sendNXDomainResponse(connection, remoteAddress, transactionID, questionSection)
			return
		}
	}

	parsedIP := net.ParseIP(virtualIP).To4()
	if parsedIP == nil {
		logging.Default().Warn("invalid IP resolved for DNS query", "name", serviceName, "ip", virtualIP)
		return
	}

	responsePacket := buildDNSARecordResponse(transactionID, questionSection, parsedIP)
	sendDNSReply(connection, remoteAddress, responsePacket)
}

// sendNXDomainResponse sends a DNS NXDOMAIN (name not found) response.
func (dnsServer *DNSServer) sendNXDomainResponse(connection *net.UDPConn, remoteAddress *net.UDPAddr, transactionID uint16, questionSection []byte) {
	responseHeader := make([]byte, dnsHeaderLength)
	binary.BigEndian.PutUint16(responseHeader[0:2], transactionID)
	// Flags: response (0x8000) | authoritative (0x0400) | NXDOMAIN rcode (0x0003)
	binary.BigEndian.PutUint16(responseHeader[2:4], 0x8403)
	binary.BigEndian.PutUint16(responseHeader[4:6], 1) // QDCOUNT = 1
	binary.BigEndian.PutUint16(responseHeader[6:8], 0) // ANCOUNT = 0

	responseHeader = append(responseHeader, questionSection...)
	sendDNSReply(connection, remoteAddress, responseHeader)
}

// sendEmptyResponse sends a DNS response with no answer records and NOERROR
// status. Used for query types we don't support (e.g. AAAA) so the resolver
// falls back to A records cleanly instead of seeing a question/answer mismatch.
func (dnsServer *DNSServer) sendEmptyResponse(connection *net.UDPConn, remoteAddress *net.UDPAddr, transactionID uint16, questionSection []byte) {
	responseHeader := make([]byte, dnsHeaderLength)
	binary.BigEndian.PutUint16(responseHeader[0:2], transactionID)
	// Flags: response (0x8000) | authoritative (0x0400) | no error (0x0000)
	binary.BigEndian.PutUint16(responseHeader[2:4], 0x8400)
	binary.BigEndian.PutUint16(responseHeader[4:6], 1) // QDCOUNT = 1
	binary.BigEndian.PutUint16(responseHeader[6:8], 0) // ANCOUNT = 0

	responseHeader = append(responseHeader, questionSection...)
	sendDNSReply(connection, remoteAddress, responseHeader)
}

// isDNSQueryMessage reports whether a packet can be a question: long enough for
// a header and not marked as an answer (RFC 1035 4.1.1).
func isDNSQueryMessage(packet []byte) bool {
	return len(packet) >= dnsHeaderLength && packet[2]&dnsFlagResponse == 0
}

// parseDNSQuestion reads the first question of a query. It returns false when
// the packet is shorter than a header, the name is empty, or the packet ends
// before the type and class; such a query must be dropped.
func parseDNSQuestion(queryPacket []byte) (dnsQuestion, bool) {
	if len(queryPacket) < dnsHeaderLength {
		return dnsQuestion{}, false
	}
	queryName, nameEndOffset := parseDNSQuestionName(queryPacket, dnsHeaderLength)
	endOffset := nameEndOffset + dnsTypeAndClassLength
	if queryName == "" || endOffset > len(queryPacket) {
		return dnsQuestion{}, false
	}
	typeAndClass := queryPacket[nameEndOffset:endOffset]
	return dnsQuestion{
		queryName:  queryName,
		wireName:   foldDNSWireName(queryPacket[dnsHeaderLength:nameEndOffset]),
		queryType:  binary.BigEndian.Uint16(typeAndClass[0:2]),
		queryClass: binary.BigEndian.Uint16(typeAndClass[2:4]),
		endOffset:  endOffset,
	}, true
}

// foldDNSWireName lowercases the ASCII letters inside the labels of a complete
// wire-form name. Length bytes are copied as they are, so names that differ in
// their labels never fold to the same string.
func foldDNSWireName(wireName []byte) string {
	foldedName := make([]byte, 0, len(wireName))
	for offset := 0; offset < len(wireName); {
		labelEndOffset := offset + 1 + int(wireName[offset])
		foldedName = append(foldedName, wireName[offset])
		foldedName = append(foldedName, lowercaseASCII(string(wireName[offset+1:labelEndOffset]))...)
		offset = labelEndOffset
	}
	return string(foldedName)
}

// lowercaseASCII lowercases A-Z and leaves every other byte unchanged, as DNS
// name matching requires (RFC 4343); strings.ToLower also folds Unicode.
func lowercaseASCII(text string) string {
	loweredText := []byte(text)
	for index, character := range loweredText {
		if character >= 'A' && character <= 'Z' {
			loweredText[index] = character + ('a' - 'A')
		}
	}
	return string(loweredText)
}

// parseDNSQuestionName extracts the domain name from a DNS question section
// starting at the given offset. Returns the name as a dotted string and the
// offset past the last label byte (before QTYPE/QCLASS).
func parseDNSQuestionName(packet []byte, startOffset int) (string, int) {
	var nameLabels []string
	currentOffset := startOffset

	for currentOffset < len(packet) {
		labelLength := int(packet[currentOffset])
		if labelLength == 0 {
			currentOffset++
			break
		}
		currentOffset++
		if currentOffset+labelLength > len(packet) {
			return "", 0
		}
		nameLabels = append(nameLabels, string(packet[currentOffset:currentOffset+labelLength]))
		currentOffset += labelLength
	}

	return strings.Join(nameLabels, "."), currentOffset
}

// buildDNSARecordResponse constructs a complete DNS response packet with a
// single A record pointing to the given IPv4 address.
func buildDNSARecordResponse(transactionID uint16, questionSection []byte, ipv4Address net.IP) []byte {
	responseHeader := make([]byte, dnsHeaderLength)
	binary.BigEndian.PutUint16(responseHeader[0:2], transactionID)
	// Flags: response (0x8000) | authoritative (0x0400) | no error (0x0000)
	binary.BigEndian.PutUint16(responseHeader[2:4], 0x8400)
	binary.BigEndian.PutUint16(responseHeader[4:6], 1) // QDCOUNT = 1
	binary.BigEndian.PutUint16(responseHeader[6:8], 1) // ANCOUNT = 1

	// Answer section: pointer to name in question (0xC00C), type A (1),
	// class IN (1), TTL 30s, data length 4, IPv4 address.
	answerRecord := make([]byte, 16)
	binary.BigEndian.PutUint16(answerRecord[0:2], 0xC00C) // name pointer to offset 12
	binary.BigEndian.PutUint16(answerRecord[2:4], 1)      // type A
	binary.BigEndian.PutUint16(answerRecord[4:6], 1)      // class IN
	binary.BigEndian.PutUint32(answerRecord[6:10], 30)    // TTL 30 seconds
	binary.BigEndian.PutUint16(answerRecord[10:12], 4)    // RDLENGTH = 4
	copy(answerRecord[12:16], ipv4Address)                // RDATA = IPv4 address

	responseHeader = append(responseHeader, questionSection...)
	responseHeader = append(responseHeader, answerRecord...)
	return responseHeader
}
