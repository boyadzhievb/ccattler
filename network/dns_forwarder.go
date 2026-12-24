// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package network

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
)

// dnsCacheMaxTTL is the maximum TTL for cached DNS responses. Matches the
// 30-second TTL used by the control plane DNSServer's A records.
const dnsCacheMaxTTL = 30 * time.Second

// dnsForwarderReadTimeout is the deadline for reading a response from an
// upstream DNS server.
const dnsForwarderReadTimeout = 3 * time.Second

// dnsForwarderMaxCacheEntries prevents unbounded memory growth from diverse
// query patterns.
const dnsForwarderMaxCacheEntries = 1000

// dnsUpstreamReadBufferSize holds the largest UDP payload, so that an upstream
// reply is never cut while it is read.
const dnsUpstreamReadBufferSize = 65535

// dnsReplyBufferPool lends read buffers (*[]byte) for upstream replies. One is
// held only while a packet is read, never while a query waits.
var dnsReplyBufferPool = sync.Pool{New: func() any {
	responseBuffer := make([]byte, dnsUpstreamReadBufferSize)
	return &responseBuffer
}}

// dnsMaxCachedResponseSize bounds a cached reply; larger ones are only relayed.
const dnsMaxCachedResponseSize = 4096

// dnsTransactionIDLength is the byte size of the ID that starts a DNS message.
const dnsTransactionIDLength = 2

// Bits of the third header byte (RFC 1035 4.1.1).
const (
	dnsFlagResponse  byte = 0x80 // QR: the message is a response
	dnsFlagTruncated byte = 0x02 // TC: the message was cut
)

// DNSForwarder is a caching DNS forwarder that runs on each agent node. It
// listens on the agent's advertise address, port 53 (UDP), and serves as
// the single DNS endpoint for containers and connection probes.
//
// Queries for *.cca.local are forwarded to the control plane DNS server.
// All other queries are forwarded to the system DNS resolver. Responses
// are cached with TTL-based expiry.
type DNSForwarder struct {
	// listenAddress is the UDP address to bind (e.g. "192.168.124.20:53").
	listenAddress string
	// ccaUpstream is the control plane DNS address (e.g. "192.168.124.10:15353").
	ccaUpstream string
	// systemUpstream is the fallback DNS address for non-cca.local queries.
	systemUpstream string
	// domain is the DNS suffix to match (default "cca.local").
	domain string
	// cache stores recent DNS responses keyed by the query they answer.
	cache *dnsCache
	// mutex protects the UDP connection during concurrent access.
	mutex sync.Mutex
	// udpConnection is the active UDP listener.
	udpConnection *net.UDPConn
}

// dnsCacheKey identifies the query a cached response answers: everything in it
// that can change the reply, which is all but the transaction ID.
type dnsCacheKey struct {
	headerAfterID string // flags and section counts
	wireName      string // wire-form name, ASCII lowercased (dnsQuestion.wireName)
	queryType     uint16 // QTYPE of the question
	queryClass    uint16 // QCLASS of the question
	afterQuestion string // bytes after the question, e.g. EDNS options
}

// dnsCacheEntry holds a single cached DNS response with its expiry time.
type dnsCacheEntry struct {
	// responsePacket is the raw DNS response (txid will be patched per query).
	responsePacket []byte
	// expiresAt is when this cache entry becomes stale.
	expiresAt time.Time
}

// dnsCache is a simple TTL-based cache for DNS responses. Entries expire
// based on the TTL extracted from the DNS response.
type dnsCache struct {
	// mutex protects concurrent cache access.
	mutex sync.RWMutex
	// entries maps each query to its cached response.
	entries map[dnsCacheKey]*dnsCacheEntry
}

// NewDNSForwarder creates a caching DNS forwarder. The listenAddress is the
// local UDP address to bind (e.g. "10.0.0.5:53"). The ccaUpstream is the
// control plane DNS for *.cca.local queries. The systemUpstream is used for
// all other queries.
func NewDNSForwarder(listenAddress string, ccaUpstream string, systemUpstream string) *DNSForwarder {
	return &DNSForwarder{
		listenAddress:  listenAddress,
		ccaUpstream:    ccaUpstream,
		systemUpstream: systemUpstream,
		domain:         DefaultDNSDomain,
		cache: &dnsCache{
			entries: make(map[dnsCacheKey]*dnsCacheEntry),
		},
	}
}

// Start begins listening for DNS queries on the configured UDP address. It
// blocks until the provided context is cancelled. Each incoming query is
// handled in its own goroutine.
func (dnsForwarder *DNSForwarder) Start(ctx context.Context) error {
	udpAddress, resolveError := net.ResolveUDPAddr("udp", dnsForwarder.listenAddress)
	if resolveError != nil {
		return fmt.Errorf("resolving DNS forwarder listen address: %w", resolveError)
	}

	udpConnection, listenError := net.ListenUDP("udp", udpAddress)
	if listenError != nil {
		return fmt.Errorf("starting DNS forwarder listener: %w", listenError)
	}

	dnsForwarder.mutex.Lock()
	dnsForwarder.udpConnection = udpConnection
	dnsForwarder.mutex.Unlock()

	logging.Default().Info("DNS forwarder listening",
		"address", dnsForwarder.listenAddress,
		"cca_upstream", dnsForwarder.ccaUpstream,
		"system_upstream", dnsForwarder.systemUpstream)

	go func() {
		<-ctx.Done()
		_ = udpConnection.Close()
	}()

	packetBuffer := make([]byte, dnsReadBufferSize)
	for {
		bytesRead, remoteAddress, readError := udpConnection.ReadFromUDP(packetBuffer)
		if readError != nil {
			if ctx.Err() != nil {
				return nil
			}
			continue
		}
		queryPacket := make([]byte, bytesRead)
		copy(queryPacket, packetBuffer[:bytesRead])
		go dnsForwarder.handleForwardedQuery(ctx, udpConnection, remoteAddress, queryPacket)
	}
}

// ListenPort returns the actual port the DNS forwarder is listening on. This
// is useful in tests where port 0 is used for automatic assignment.
func (dnsForwarder *DNSForwarder) ListenPort() int {
	dnsForwarder.mutex.Lock()
	defer dnsForwarder.mutex.Unlock()
	if dnsForwarder.udpConnection == nil {
		return 0
	}
	localAddress, _ := dnsForwarder.udpConnection.LocalAddr().(*net.UDPAddr)
	return localAddress.Port
}

// handleForwardedQuery processes a single DNS query by checking the cache,
// determining the upstream server, forwarding the query, caching the
// response, and relaying it back to the client.
func (dnsForwarder *DNSForwarder) handleForwardedQuery(ctx context.Context, connection *net.UDPConn, remoteAddress *net.UDPAddr, queryPacket []byte) {
	question, complete := parseDNSQuestion(queryPacket)
	if !complete {
		return
	}
	queryNameLower := lowercaseASCII(question.queryName)
	cacheKey := newDNSCacheKey(queryPacket, question)

	if cachedResponse := dnsForwarder.cache.get(cacheKey); cachedResponse != nil {
		relayDNSResponse(connection, remoteAddress, queryPacket, cachedResponse)
		return
	}

	upstreamAddress := dnsForwarder.systemUpstream
	if strings.HasSuffix(queryNameLower, "."+dnsForwarder.domain) {
		upstreamAddress = dnsForwarder.ccaUpstream
	}

	responsePacket, forwardError := dnsForwarder.forwardToUpstream(ctx, upstreamAddress, queryPacket, question)
	if forwardError != nil {
		logging.Default().Warn("DNS forwarder: upstream failed",
			"query", queryNameLower,
			"upstream", upstreamAddress,
			"error", forwardError.Error())
		return
	}

	responseTTL := extractTTLFromDNSResponse(responsePacket)
	if responseTTL > 0 && isCacheableDNSResponse(responsePacket) {
		dnsForwarder.cache.put(cacheKey, responsePacket, responseTTL)
	}

	relayDNSResponse(connection, remoteAddress, queryPacket, responsePacket)
}

// newDNSCacheKey builds the cache key of a complete query.
func newDNSCacheKey(queryPacket []byte, question dnsQuestion) dnsCacheKey {
	return dnsCacheKey{
		headerAfterID: string(queryPacket[dnsTransactionIDLength:dnsHeaderLength]),
		wireName:      question.wireName,
		queryType:     question.queryType,
		queryClass:    question.queryClass,
		afterQuestion: string(queryPacket[question.endOffset:]),
	}
}

// relayDNSResponse sends a copy of the response, carrying the client's
// transaction ID, so that a cached packet is never modified.
func relayDNSResponse(connection *net.UDPConn, remoteAddress *net.UDPAddr, queryPacket []byte, responsePacket []byte) {
	patchedResponse := make([]byte, len(responsePacket))
	copy(patchedResponse, responsePacket)
	copy(patchedResponse[:dnsTransactionIDLength], queryPacket[:dnsTransactionIDLength])
	_, _ = connection.WriteToUDP(patchedResponse, remoteAddress)
}

// isCacheableDNSResponse reports whether an accepted reply may be cached: not
// one marked as cut, nor one larger than dnsMaxCachedResponseSize.
func isCacheableDNSResponse(responsePacket []byte) bool {
	return len(responsePacket) <= dnsMaxCachedResponseSize && responsePacket[2]&dnsFlagTruncated == 0
}

// forwardToUpstream sends the query under a random transaction ID and returns
// the reply that matches it. Other packets are skipped until the one deadline.
// The given query is not modified; the reply carries the upstream ID.
func (dnsForwarder *DNSForwarder) forwardToUpstream(ctx context.Context, upstreamAddress string, queryPacket []byte, question dnsQuestion) ([]byte, error) {
	upstreamQuery := append([]byte(nil), queryPacket...)
	if _, randomError := rand.Read(upstreamQuery[:dnsTransactionIDLength]); randomError != nil {
		return nil, fmt.Errorf("choosing a transaction ID: %w", randomError)
	}

	upstreamUDP, resolveError := net.ResolveUDPAddr("udp", upstreamAddress)
	if resolveError != nil {
		return nil, fmt.Errorf("resolving upstream %s: %w", upstreamAddress, resolveError)
	}

	upstreamConnection, dialError := net.DialUDP("udp", nil, upstreamUDP)
	if dialError != nil {
		return nil, fmt.Errorf("dialing upstream %s: %w", upstreamAddress, dialError)
	}
	defer func() { _ = upstreamConnection.Close() }()

	_ = upstreamConnection.SetDeadline(time.Now().Add(dnsForwarderReadTimeout))

	if _, writeError := upstreamConnection.Write(upstreamQuery); writeError != nil {
		return nil, fmt.Errorf("writing to upstream: %w", writeError)
	}

	return readMatchingDNSResponse(upstreamConnection, upstreamQuery[:dnsTransactionIDLength], question)
}

// readMatchingDNSResponse reads until a packet answers the query or the
// connection's deadline passes. Returns a copy of exactly the reply's size.
func readMatchingDNSResponse(upstreamConnection *net.UDPConn, transactionID []byte, question dnsQuestion) ([]byte, error) {
	rawConnection, rawError := upstreamConnection.SyscallConn()
	if rawError != nil {
		return nil, fmt.Errorf("accessing the upstream socket: %w", rawError)
	}
	for {
		if waitError := waitForDNSPacket(rawConnection); waitError != nil {
			return nil, fmt.Errorf("reading from upstream: %w", waitError)
		}
		response, readError := readDNSPacket(upstreamConnection, transactionID, question)
		if readError != nil {
			return nil, fmt.Errorf("reading from upstream: %w", readError)
		}
		if response != nil {
			return response, nil
		}
	}
}

// waitForDNSPacket blocks, holding no reply buffer, until the socket has a
// packet (also an empty one). It returns socket errors and the deadline.
func waitForDNSPacket(rawConnection syscall.RawConn) error {
	var peekError error
	waitError := rawConnection.Read(func(fileDescriptor uintptr) bool {
		var firstByte [1]byte
		for {
			_, _, peekError = syscall.Recvfrom(int(fileDescriptor), firstByte[:], syscall.MSG_PEEK) //nolint:gosec // a descriptor fits
			if !errors.Is(peekError, syscall.EINTR) {
				break
			}
		}
		// EWOULDBLOCK is the same value as EAGAIN on linux and darwin.
		return !errors.Is(peekError, syscall.EAGAIN)
	})
	if waitError != nil {
		return waitError
	}
	return os.NewSyscallError("recvfrom", peekError)
}

// readDNSPacket consumes the waiting packet in a pooled buffer. It returns a
// copy if the packet answers the query, and nil for a packet to be skipped.
func readDNSPacket(upstreamConnection *net.UDPConn, transactionID []byte, question dnsQuestion) ([]byte, error) {
	pooledBuffer, isBuffer := dnsReplyBufferPool.Get().(*[]byte)
	if !isBuffer {
		return nil, errors.New("reply buffer pool holds another type")
	}
	defer dnsReplyBufferPool.Put(pooledBuffer)

	bytesRead, readError := upstreamConnection.Read(*pooledBuffer)
	if readError != nil {
		return nil, readError
	}
	packet := (*pooledBuffer)[:bytesRead]
	if !answersDNSQuery(packet, transactionID, question) {
		return nil, nil
	}
	response := make([]byte, bytesRead)
	copy(response, packet)
	return response, nil
}

// answersDNSQuery reports whether a packet is a response that carries the given
// transaction ID and repeats the question (names without letter case).
func answersDNSQuery(responsePacket []byte, transactionID []byte, question dnsQuestion) bool {
	if len(responsePacket) < dnsHeaderLength ||
		!bytes.Equal(responsePacket[:dnsTransactionIDLength], transactionID) ||
		responsePacket[2]&dnsFlagResponse == 0 ||
		binary.BigEndian.Uint16(responsePacket[4:6]) == 0 { // QDCOUNT
		return false
	}
	repeated, complete := parseDNSQuestion(responsePacket)
	return complete && repeated.wireName == question.wireName &&
		repeated.queryType == question.queryType && repeated.queryClass == question.queryClass
}

// extractTTLFromDNSResponse reads the TTL from the first answer record in a
// DNS response packet. Returns 0 if the response has no answer section or
// cannot be parsed. Caps at dnsCacheMaxTTL.
func extractTTLFromDNSResponse(responsePacket []byte) time.Duration {
	if len(responsePacket) < dnsHeaderLength {
		return 0
	}

	answerCount := binary.BigEndian.Uint16(responsePacket[6:8])
	if answerCount == 0 {
		return 0
	}

	// Skip the question section to find the first answer record.
	currentOffset := dnsHeaderLength
	_, questionEndOffset := parseDNSQuestionName(responsePacket, currentOffset)
	if questionEndOffset == 0 {
		return 0
	}
	currentOffset = questionEndOffset + dnsTypeAndClassLength // skip QTYPE and QCLASS

	// Parse the answer record name (may be a pointer).
	if currentOffset >= len(responsePacket) {
		return 0
	}
	if responsePacket[currentOffset]&0xC0 == 0xC0 {
		currentOffset += 2 // name pointer (2 bytes)
	} else {
		_, nameEnd := parseDNSQuestionName(responsePacket, currentOffset)
		if nameEnd == 0 {
			return 0
		}
		currentOffset = nameEnd
	}

	// TYPE (2) + CLASS (2) + TTL (4) = need at least 8 bytes after name.
	if currentOffset+8 > len(responsePacket) {
		return 0
	}

	ttlSeconds := binary.BigEndian.Uint32(responsePacket[currentOffset+4 : currentOffset+8])
	ttlDuration := time.Duration(ttlSeconds) * time.Second
	if ttlDuration > dnsCacheMaxTTL {
		ttlDuration = dnsCacheMaxTTL
	}
	return ttlDuration
}

// get returns a cached DNS response packet for the given query, or nil if
// the entry is missing or expired.
func (dnsCache *dnsCache) get(cacheKey dnsCacheKey) []byte {
	dnsCache.mutex.RLock()
	defer dnsCache.mutex.RUnlock()

	entry, exists := dnsCache.entries[cacheKey]
	if !exists || time.Now().After(entry.expiresAt) {
		return nil
	}
	return entry.responsePacket
}

// put stores a DNS response packet in the cache with the given TTL. Evicts
// expired entries when the cache exceeds dnsForwarderMaxCacheEntries.
func (dnsCache *dnsCache) put(cacheKey dnsCacheKey, responsePacket []byte, ttlDuration time.Duration) {
	dnsCache.mutex.Lock()
	defer dnsCache.mutex.Unlock()

	if len(dnsCache.entries) >= dnsForwarderMaxCacheEntries {
		currentTime := time.Now()
		for entryKey, entry := range dnsCache.entries {
			if currentTime.After(entry.expiresAt) {
				delete(dnsCache.entries, entryKey)
			}
		}
		if len(dnsCache.entries) >= dnsForwarderMaxCacheEntries {
			for entryKey := range dnsCache.entries {
				delete(dnsCache.entries, entryKey)
				break
			}
		}
	}

	storedPacket := make([]byte, len(responsePacket))
	copy(storedPacket, responsePacket)
	dnsCache.entries[cacheKey] = &dnsCacheEntry{
		responsePacket: storedPacket,
		expiresAt:      time.Now().Add(ttlDuration),
	}
}

// ParseSystemResolvers reads /etc/resolv.conf and returns the first
// nameserver that is not the given excludeAddress. This prevents a
// forwarding loop when the host's resolv.conf points to the forwarder's
// own address.
func ParseSystemResolvers(resolvConfPath string, excludeAddress string) string {
	resolvFile, openError := os.Open(resolvConfPath) // #nosec G304 — path is a well-known system config file
	if openError != nil {
		return "127.0.0.1:53"
	}
	defer func() { _ = resolvFile.Close() }()

	scanner := bufio.NewScanner(resolvFile)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "nameserver") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		nameserverAddress := fields[1]
		if nameserverAddress == excludeAddress {
			continue
		}
		if !strings.Contains(nameserverAddress, ":") {
			nameserverAddress = net.JoinHostPort(nameserverAddress, "53")
		}
		return nameserverAddress
	}

	return "127.0.0.1:53"
}
