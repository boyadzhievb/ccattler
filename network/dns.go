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

	"github.com/boyadzhievb/ccattler/logging"
)

// DefaultDNSDomain is the DNS suffix used for service discovery. Queries for
// "<service>.cca.local" are resolved to the service's VIP.
const DefaultDNSDomain = "cca.local"

// dnsReadBufferSize is the byte size of the UDP read buffer for incoming DNS
// queries. 512 bytes is the standard maximum size for DNS messages over UDP
// (RFC 1035 Section 2.3.4).
const dnsReadBufferSize = 512

// dnsLabelSeparator separates the labels of a DNS name; a service name is
// one label (M230 D14).
const dnsLabelSeparator = "."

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
	}
}

// Start begins listening for DNS queries on the configured UDP address. It
// blocks until the provided context is cancelled. Each incoming query is
// handled in its own goroutine.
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
		packetCopy := make([]byte, bytesRead)
		copy(packetCopy, packetBuffer[:bytesRead])
		go dnsServer.handleDNSQuery(ctx, udpConnection, remoteAddress, packetCopy)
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
	if len(queryPacket) < 12 {
		return
	}

	transactionID := binary.BigEndian.Uint16(queryPacket[0:2])
	queryName, queryNameEndOffset := parseDNSQuestionName(queryPacket, 12)
	if queryName == "" {
		return
	}

	// Only handle A record queries (type 1). For AAAA and other types, return
	// an empty NOERROR response so resolvers don't see a question/answer mismatch.
	if queryNameEndOffset+4 <= len(queryPacket) {
		queryType := binary.BigEndian.Uint16(queryPacket[queryNameEndOffset : queryNameEndOffset+2])
		if queryType != 1 {
			dnsServer.sendEmptyResponse(connection, remoteAddress, transactionID, queryPacket[12:queryNameEndOffset+4])
			return
		}
	}

	// Extract the service name by stripping the domain suffix.
	queryNameLower := strings.ToLower(queryName)
	domainSuffix := "." + dnsServer.domain
	if !strings.HasSuffix(queryNameLower, domainSuffix) {
		dnsServer.sendNXDomainResponse(connection, remoteAddress, transactionID, queryPacket[12:queryNameEndOffset+4])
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
			dnsServer.sendNXDomainResponse(connection, remoteAddress, transactionID, queryPacket[12:queryNameEndOffset+4])
			return
		}
	}

	parsedIP := net.ParseIP(virtualIP).To4()
	if parsedIP == nil {
		logging.Default().Warn("invalid IP resolved for DNS query", "name", serviceName, "ip", virtualIP)
		return
	}

	responsePacket := buildDNSARecordResponse(transactionID, queryPacket[12:queryNameEndOffset+4], parsedIP)
	_, _ = connection.WriteToUDP(responsePacket, remoteAddress)
}

// sendNXDomainResponse sends a DNS NXDOMAIN (name not found) response.
func (dnsServer *DNSServer) sendNXDomainResponse(connection *net.UDPConn, remoteAddress *net.UDPAddr, transactionID uint16, questionSection []byte) {
	responseHeader := make([]byte, 12)
	binary.BigEndian.PutUint16(responseHeader[0:2], transactionID)
	// Flags: response (0x8000) | authoritative (0x0400) | NXDOMAIN rcode (0x0003)
	binary.BigEndian.PutUint16(responseHeader[2:4], 0x8403)
	binary.BigEndian.PutUint16(responseHeader[4:6], 1) // QDCOUNT = 1
	binary.BigEndian.PutUint16(responseHeader[6:8], 0) // ANCOUNT = 0

	responseHeader = append(responseHeader, questionSection...)
	_, _ = connection.WriteToUDP(responseHeader, remoteAddress)
}

// sendEmptyResponse sends a DNS response with no answer records and NOERROR
// status. Used for query types we don't support (e.g. AAAA) so the resolver
// falls back to A records cleanly instead of seeing a question/answer mismatch.
func (dnsServer *DNSServer) sendEmptyResponse(connection *net.UDPConn, remoteAddress *net.UDPAddr, transactionID uint16, questionSection []byte) {
	responseHeader := make([]byte, 12)
	binary.BigEndian.PutUint16(responseHeader[0:2], transactionID)
	// Flags: response (0x8000) | authoritative (0x0400) | no error (0x0000)
	binary.BigEndian.PutUint16(responseHeader[2:4], 0x8400)
	binary.BigEndian.PutUint16(responseHeader[4:6], 1) // QDCOUNT = 1
	binary.BigEndian.PutUint16(responseHeader[6:8], 0) // ANCOUNT = 0

	responseHeader = append(responseHeader, questionSection...)
	_, _ = connection.WriteToUDP(responseHeader, remoteAddress)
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
	responseHeader := make([]byte, 12)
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
