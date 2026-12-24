// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package network

import (
	"net"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
)

// Queries a node's forwarder handles at once. The two upstreams are counted
// separately; the external total bounds the work and does not share it fairly.
const (
	dnsForwarderClientLimit        = 128  // for one client address, per upstream
	dnsForwarderClusterTotalLimit  = 512  // for all clients, to the control plane
	dnsForwarderExternalTotalLimit = 4096 // for all clients, to the external resolver
)

// Queries the control plane DNS server handles at once; its clients are mostly
// the nodes' forwarders.
const (
	dnsServerClientLimit = 512  // for one client address
	dnsServerTotalLimit  = 2048 // for all clients together
)

// dnsDropLogInterval is the shortest time between two lines about dropped queries.
const dnsDropLogInterval = 10 * time.Second

// dnsLimiter admits a bounded number of queries at once, in total and for each
// client address. Every successful acquire needs exactly one release.
type dnsLimiter struct {
	perClientLimit int                // most queries in work for one address
	totalLimit     int                // most queries in work together
	dropLog        *dnsDropLog        // reports the queries turned away
	mutex          sync.Mutex         // protects the two counts
	inWorkTotal    int                // queries in work
	inWorkByClient map[netip.Addr]int // queries in work per address; no zero entries
}

// newDNSLimiter creates a limiter with the given limits and drop log.
func newDNSLimiter(perClientLimit int, totalLimit int, dropLog *dnsDropLog) *dnsLimiter {
	return &dnsLimiter{
		perClientLimit: perClientLimit,
		totalLimit:     totalLimit,
		dropLog:        dropLog,
		inWorkByClient: make(map[netip.Addr]int),
	}
}

// dnsClientAddress is the address a client is counted under: without the port,
// and the same for an IPv4 address and its IPv6-mapped form.
func dnsClientAddress(remoteAddress *net.UDPAddr) netip.Addr {
	return remoteAddress.AddrPort().Addr().Unmap()
}

// acquire takes a slot for a query of the client. It returns false, and counts
// the query as dropped, when the client or the process is at its limit.
func (limiter *dnsLimiter) acquire(clientAddress netip.Addr) bool {
	limiter.mutex.Lock()
	accepted := limiter.inWorkTotal < limiter.totalLimit &&
		limiter.inWorkByClient[clientAddress] < limiter.perClientLimit
	if accepted {
		limiter.inWorkTotal++
		limiter.inWorkByClient[clientAddress]++
	}
	limiter.mutex.Unlock()

	if !accepted {
		limiter.dropLog.record()
	}
	return accepted
}

// release gives back the slot of one query of the client.
func (limiter *dnsLimiter) release(clientAddress netip.Addr) {
	limiter.mutex.Lock()
	defer limiter.mutex.Unlock()
	limiter.inWorkTotal--
	limiter.inWorkByClient[clientAddress]--
	if limiter.inWorkByClient[clientAddress] == 0 {
		delete(limiter.inWorkByClient, clientAddress)
	}
}

// dnsDropLog counts dropped queries and reports them at most once per
// dnsDropLogInterval, so that a flood cannot fill the log.
type dnsDropLog struct {
	processName string     // which DNS process drops
	mutex       sync.Mutex // protects dropped and reportedAt
	dropped     int        // drops since the last line
	reportedAt  time.Time  // time of the last line; zero before the first
}

// newDNSDropLog creates the drop log of one DNS process.
func newDNSDropLog(processName string) *dnsDropLog {
	return &dnsDropLog{processName: processName}
}

// record counts one dropped query and writes the line when one is due.
func (dropLog *dnsDropLog) record() {
	if dropped := dropLog.count(time.Now()); dropped > 0 {
		logging.Default().Warn(dropLog.processName+": queries dropped over the limit", "dropped", strconv.Itoa(dropped))
	}
}

// count adds a drop at currentTime. It returns the number to report, or 0 when
// the last line is too recent.
func (dropLog *dnsDropLog) count(currentTime time.Time) int {
	dropLog.mutex.Lock()
	defer dropLog.mutex.Unlock()
	dropLog.dropped++
	if currentTime.Sub(dropLog.reportedAt) < dnsDropLogInterval {
		return 0
	}
	dropped := dropLog.dropped
	dropLog.dropped = 0
	dropLog.reportedAt = currentTime
	return dropped
}
