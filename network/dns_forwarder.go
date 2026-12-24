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

// dnsUpstreamResendDelay is how long an upstream query waits for its reply
// before the same packet is sent once more.
const dnsUpstreamResendDelay = time.Second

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
	// ccaLimiter bounds the queries waiting for the control plane.
	ccaLimiter *dnsLimiter
	// systemLimiter bounds the queries waiting for the external resolver.
	systemLimiter *dnsLimiter
	// upstreamTimeout is how long a client waits for an upstream reply; always
	// dnsForwarderReadTimeout, except in tests that must not run out of time.
	upstreamTimeout time.Duration
	// pending lists the clients waiting for each upstream query in progress.
	pending *dnsPendingQueries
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
	dropLog := newDNSDropLog("DNS forwarder")
	return &DNSForwarder{
		listenAddress:  listenAddress,
		ccaUpstream:    ccaUpstream,
		systemUpstream: systemUpstream,
		domain:         DefaultDNSDomain,
		cache: &dnsCache{
			entries: make(map[dnsCacheKey]*dnsCacheEntry),
		},
		ccaLimiter:      newDNSLimiter(dnsForwarderClientLimit, dnsForwarderClusterTotalLimit, dropLog),
		systemLimiter:   newDNSLimiter(dnsForwarderClientLimit, dnsForwarderExternalTotalLimit, dropLog),
		upstreamTimeout: dnsForwarderReadTimeout,
		pending:         &dnsPendingQueries{queriesByKey: make(map[dnsCacheKey]dnsSharedQuery)},
	}
}

// Start begins listening for DNS queries on the configured UDP address. It
// blocks until the provided context is cancelled. Cached replies are sent from
// the read loop; only the first admitted query of a question gets a goroutine.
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
		dnsForwarder.serveDNSPacket(ctx, udpConnection, remoteAddress, packetBuffer[:bytesRead])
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

// serveDNSPacket answers one packet from the cache, or hands it on to an
// upstream. queryPacket is the read buffer: it must not be kept.
func (dnsForwarder *DNSForwarder) serveDNSPacket(ctx context.Context, connection *net.UDPConn, remoteAddress *net.UDPAddr, queryPacket []byte) {
	if !isDNSQueryMessage(queryPacket) {
		return
	}
	question, complete := parseDNSQuestion(queryPacket)
	if !complete {
		return
	}
	cacheKey := newDNSCacheKey(queryPacket, question)

	if cachedResponse := dnsForwarder.cache.get(cacheKey); cachedResponse != nil {
		relayDNSResponse(connection, remoteAddress, queryPacket, cachedResponse)
		return
	}
	dnsForwarder.forwardUncachedQuery(ctx, connection, remoteAddress, queryPacket, question, cacheKey)
}

// upstreamFor returns the upstream that answers a name and its limiter.
func (dnsForwarder *DNSForwarder) upstreamFor(queryName string) (string, *dnsLimiter) {
	if strings.HasSuffix(lowercaseASCII(queryName), "."+dnsForwarder.domain) {
		return dnsForwarder.ccaUpstream, dnsForwarder.ccaLimiter
	}
	return dnsForwarder.systemUpstream, dnsForwarder.systemLimiter
}

// forwardUncachedQuery takes a slot of the name's upstream and joins the query
// in progress for the question, or starts one; over the limit the query is
// dropped. It keeps a copy of the packet only when it starts one.
func (dnsForwarder *DNSForwarder) forwardUncachedQuery(ctx context.Context, connection *net.UDPConn, remoteAddress *net.UDPAddr, queryPacket []byte, question dnsQuestion, cacheKey dnsCacheKey) {
	upstreamAddress, limiter := dnsForwarder.upstreamFor(question.queryName)
	clientAddress := dnsClientAddress(remoteAddress)
	if !limiter.acquire(clientAddress) {
		return
	}
	client := dnsWaitingClient{remoteAddress: remoteAddress}
	copy(client.transactionID[:], queryPacket)

	cachedResponse, isFirst := dnsForwarder.pending.join(cacheKey, client, dnsForwarder.cache)
	if cachedResponse != nil {
		relayDNSResponse(connection, remoteAddress, client.transactionID[:], cachedResponse)
		limiter.release(clientAddress)
		return
	}
	if !isFirst {
		return
	}
	ownedPacket := append([]byte(nil), queryPacket...)
	go dnsForwarder.runSharedQuery(ctx, connection, limiter, upstreamAddress, ownedPacket, question, cacheKey)
}

// runSharedQuery asks the upstream for everybody on the list of cacheKey. After
// a query that ran out of time, clients it did not ask for get a new one (D7).
func (dnsForwarder *DNSForwarder) runSharedQuery(ctx context.Context, connection *net.UDPConn, limiter *dnsLimiter, upstreamAddress string, queryPacket []byte, question dnsQuestion, cacheKey dnsCacheKey) {
	for {
		responsePacket, askError := dnsForwarder.askUpstream(ctx, upstreamAddress, queryPacket, question, cacheKey)
		if !errors.Is(askError, os.ErrDeadlineExceeded) || ctx.Err() != nil {
			dnsForwarder.answerWaitingClients(connection, limiter, cacheKey, responsePacket)
			return
		}
		expiredClients, remain := dnsForwarder.pending.expire(cacheKey, dnsForwarder.upstreamTimeout)
		for _, client := range expiredClients {
			limiter.release(dnsClientAddress(client.remoteAddress))
		}
		if !remain {
			return
		}
	}
}

// askUpstream asks the upstream and caches its reply. The query ends by the
// time the first client on the list has waited the upstream time limit.
func (dnsForwarder *DNSForwarder) askUpstream(ctx context.Context, upstreamAddress string, queryPacket []byte, question dnsQuestion, cacheKey dnsCacheKey) ([]byte, error) {
	deadline := dnsForwarder.pending.deadline(cacheKey, dnsForwarder.upstreamTimeout)
	markSent := func() { dnsForwarder.pending.markSent(cacheKey) }
	responsePacket, forwardError := dnsForwarder.forwardToUpstream(ctx, upstreamAddress, queryPacket, question, deadline, markSent)
	if forwardError != nil {
		logging.Default().Warn("DNS forwarder: upstream failed",
			"query", lowercaseASCII(question.queryName),
			"upstream", upstreamAddress,
			"error", forwardError.Error())
		return nil, forwardError
	}

	responseTTL := extractTTLFromDNSResponse(responsePacket)
	if responseTTL > 0 && isCacheableDNSResponse(responsePacket) {
		dnsForwarder.cache.put(cacheKey, responsePacket, responseTTL)
	}
	return responsePacket, nil
}

// answerWaitingClients ends the query in progress: each client that waited gets
// the reply, unless there is none, and then gives back its slot.
func (dnsForwarder *DNSForwarder) answerWaitingClients(connection *net.UDPConn, limiter *dnsLimiter, cacheKey dnsCacheKey, responsePacket []byte) {
	// The reply is cached before this, so a later query finds one or the other.
	for _, client := range dnsForwarder.pending.take(cacheKey) {
		if responsePacket != nil {
			relayDNSResponse(connection, client.remoteAddress, client.transactionID[:], responsePacket)
		}
		// Only after the send: a goroutine that still sends holds a slot.
		limiter.release(dnsClientAddress(client.remoteAddress))
	}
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
// transaction ID, so that a cached packet is never modified. transactionID is
// the client's ID or its whole query, which starts with it.
func relayDNSResponse(connection *net.UDPConn, remoteAddress *net.UDPAddr, transactionID []byte, responsePacket []byte) {
	patchedResponse := make([]byte, len(responsePacket))
	copy(patchedResponse, responsePacket)
	copy(patchedResponse[:dnsTransactionIDLength], transactionID[:dnsTransactionIDLength])
	sendDNSReply(connection, remoteAddress, patchedResponse)
}

// isCacheableDNSResponse reports whether an accepted reply may be cached: not
// one marked as cut, nor one larger than dnsMaxCachedResponseSize.
func isCacheableDNSResponse(responsePacket []byte) bool {
	return len(responsePacket) <= dnsMaxCachedResponseSize && responsePacket[2]&dnsFlagTruncated == 0
}

// forwardToUpstream sends the query under a random transaction ID and returns
// the reply that matches it, or an error at the deadline. markSent is called
// before each send. The given query is not modified.
func (dnsForwarder *DNSForwarder) forwardToUpstream(ctx context.Context, upstreamAddress string, queryPacket []byte, question dnsQuestion, deadline time.Time, markSent func()) ([]byte, error) {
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

	return exchangeWithResend(upstreamConnection, upstreamQuery, question, deadline, markSent)
}

// exchangeWithResend sends the query and, after dnsUpstreamResendDelay without a
// reply, the same bytes once more if the deadline leaves time (design.md D7).
func exchangeWithResend(upstreamConnection *net.UDPConn, upstreamQuery []byte, question dnsQuestion, deadline time.Time, markSent func()) ([]byte, error) {
	waitEnds := []time.Time{deadline}
	if resendAt := time.Now().Add(dnsUpstreamResendDelay); resendAt.Before(deadline) {
		waitEnds = []time.Time{resendAt, deadline}
	}
	var exchangeError error
	// A send has the whole query's time: a stalled sender must not skip its packet.
	_ = upstreamConnection.SetWriteDeadline(deadline)
	for _, waitEnd := range waitEnds {
		_ = upstreamConnection.SetReadDeadline(waitEnd)
		markSent()
		if _, writeError := upstreamConnection.Write(upstreamQuery); writeError != nil {
			return nil, fmt.Errorf("writing to upstream: %w", writeError)
		}
		var response []byte
		response, exchangeError = readMatchingDNSResponse(upstreamConnection, upstreamQuery[:dnsTransactionIDLength], question)
		// Only a wait that ran out leads to another packet.
		if !errors.Is(exchangeError, os.ErrDeadlineExceeded) {
			return response, exchangeError
		}
	}
	return nil, exchangeError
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
