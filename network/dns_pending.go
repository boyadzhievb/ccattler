// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package network

import (
	"net"
	"sync"
	"time"
)

// dnsWaitingClient is one query that waits for an upstream reply.
type dnsWaitingClient struct {
	remoteAddress *net.UDPAddr                 // where the reply goes
	transactionID [dnsTransactionIDLength]byte // the ID its reply carries
	askedAt       time.Time                    // when it joined; set by join
}

// dnsSharedQuery is the upstream query in progress for one question.
type dnsSharedQuery struct {
	waitingClients []dnsWaitingClient // in the order they asked
	askedCount     int                // how many had joined when the last packet was sent
}

// dnsPendingQueries holds, for each upstream query in progress, the clients that
// wait for its reply (design.md D4, D7).
type dnsPendingQueries struct {
	mutex        sync.Mutex                     // protects queriesByKey
	queriesByKey map[dnsCacheKey]dnsSharedQuery // no key without a query in progress
}

// join adds the client to the query in progress for cacheKey. With none, it
// returns a reply cached meanwhile, or starts one: then isFirst is true and
// the caller must run the query until the list is empty (take, expire).
func (pending *dnsPendingQueries) join(cacheKey dnsCacheKey, client dnsWaitingClient, cache *dnsCache) (cachedResponse []byte, isFirst bool) {
	pending.mutex.Lock()
	defer pending.mutex.Unlock()
	query, inProgress := pending.queriesByKey[cacheKey]
	if !inProgress {
		if cachedResponse = cache.get(cacheKey); cachedResponse != nil {
			return cachedResponse, false
		}
	}
	client.askedAt = time.Now()
	query.waitingClients = append(query.waitingClients, client)
	pending.queriesByKey[cacheKey] = query
	return nil, !inProgress
}

// markSent records, just before a packet is sent, that it asks for the clients
// on the list now. One that joins from here on counts as not asked for.
func (pending *dnsPendingQueries) markSent(cacheKey dnsCacheKey) {
	pending.mutex.Lock()
	defer pending.mutex.Unlock()
	if query, inProgress := pending.queriesByKey[cacheKey]; inProgress {
		query.askedCount = len(query.waitingClients)
		pending.queriesByKey[cacheKey] = query
	}
}

// deadline is when the next upstream query for cacheKey must have ended: limit
// after the first client on its list asked.
func (pending *dnsPendingQueries) deadline(cacheKey dnsCacheKey, limit time.Duration) time.Time {
	pending.mutex.Lock()
	defer pending.mutex.Unlock()
	query := pending.queriesByKey[cacheKey]
	if len(query.waitingClients) == 0 {
		return time.Time{}
	}
	return query.waitingClients[0].askedAt.Add(limit)
}

// expire ends a query that ran out of time. It returns the clients it asked for,
// or that waited for limit, and keeps the others for a new query: remain is
// true then, and the caller must run it.
func (pending *dnsPendingQueries) expire(cacheKey dnsCacheKey, limit time.Duration) (expired []dnsWaitingClient, remain bool) {
	pending.mutex.Lock()
	defer pending.mutex.Unlock()
	query := pending.queriesByKey[cacheKey]
	var lateClients []dnsWaitingClient
	for index, client := range query.waitingClients {
		if index < query.askedCount || time.Since(client.askedAt) >= limit {
			expired = append(expired, client)
		} else {
			lateClients = append(lateClients, client)
		}
	}
	if len(lateClients) == 0 {
		delete(pending.queriesByKey, cacheKey)
		return expired, false
	}
	pending.queriesByKey[cacheKey] = dnsSharedQuery{waitingClients: lateClients}
	return expired, true
}

// take ends the query in progress and returns the clients that waited for it.
func (pending *dnsPendingQueries) take(cacheKey dnsCacheKey) []dnsWaitingClient {
	pending.mutex.Lock()
	defer pending.mutex.Unlock()
	query := pending.queriesByKey[cacheKey]
	delete(pending.queriesByKey, cacheKey)
	return query.waitingClients
}
