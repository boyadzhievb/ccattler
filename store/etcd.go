// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package store

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"sync"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/tracing"
	clientv3 "go.etcd.io/etcd/client/v3"
)

// defaultEtcdDialTimeout is the timeout for establishing a connection to an
// etcd server when no explicit timeout is configured. Mirrors
// types.DefaultEtcdDialTimeout but defined locally to avoid an import cycle
// (types imports store).
const defaultEtcdDialTimeout = 5 * time.Second

// EtcdStore is a distributed implementation of StateStore backed by an etcd cluster.
// It provides strongly consistent reads, prefix-based watches, optimistic-concurrency
// transactions, and global revision tracking — all mapped from the StateStore interface
// onto the etcd v3 client API. The optional keyPrefix is prepended to every key so
// multiple CCattler clusters can share a single etcd instance.
type EtcdStore struct {
	// etcdClient is the underlying etcd v3 client used for all operations.
	etcdClient *clientv3.Client
	// keyPrefix is prepended to all keys to namespace this store within a shared etcd cluster.
	keyPrefix string
	// isClosed tracks whether Close has been called, preventing operations on a closed store.
	isClosed bool
	// closeMutex guards the isClosed flag for concurrent access.
	closeMutex sync.RWMutex
	// writeLimiter enforces a global write rate to protect etcd from flood attacks.
	writeLimiter *writeRateLimiter
}

// EtcdStoreConfig holds the configuration required to create a new EtcdStore connection.
type EtcdStoreConfig struct {
	// Endpoints is the list of etcd server addresses to connect to (e.g., ["localhost:2379"]).
	Endpoints []string
	// KeyPrefix is the optional string prepended to all keys to namespace the store.
	KeyPrefix string
	// DialTimeout is the maximum time to wait when establishing the initial connection.
	DialTimeout time.Duration
	// Username is the optional etcd authentication username.
	Username string
	// Password is the optional etcd authentication password.
	Password string
	// TLSConfig is the optional TLS configuration for encrypted etcd connections.
	TLSConfig *tls.Config
}

// NewEtcdStore creates a new EtcdStore connected to the specified etcd cluster. The
// keyPrefix is prepended to every key operation, allowing multiple CCattler instances
// to coexist within a single etcd cluster.
func NewEtcdStore(config EtcdStoreConfig) (*EtcdStore, error) {
	dialTimeout := config.DialTimeout
	if dialTimeout == 0 {
		dialTimeout = defaultEtcdDialTimeout
	}

	etcdClient, connectionError := clientv3.New(clientv3.Config{
		Endpoints:   config.Endpoints,
		DialTimeout: dialTimeout,
		Username:    config.Username,
		Password:    config.Password,
		TLS:         config.TLSConfig,
	})
	if connectionError != nil {
		return nil, connectionError
	}

	connectivityCtx, cancelConnectivityCheck := context.WithTimeout(context.Background(), dialTimeout)
	defer cancelConnectivityCheck()
	_, connectivityError := etcdClient.Status(connectivityCtx, config.Endpoints[0])
	if connectivityError != nil {
		_ = etcdClient.Close()
		return nil, fmt.Errorf("cannot reach etcd at %v: %w\n  Is etcd running? Check: systemctl status etcd", config.Endpoints, connectivityError)
	}

	return &EtcdStore{
		etcdClient:   etcdClient,
		keyPrefix:    config.KeyPrefix,
		writeLimiter: newWriteRateLimiter(),
	}, nil
}

// NewEtcdStoreFromClient creates a new EtcdStore wrapping an existing etcd client.
// This is primarily useful for testing with embedded etcd servers.
func NewEtcdStoreFromClient(etcdClient *clientv3.Client, keyPrefix string) *EtcdStore {
	return &EtcdStore{
		etcdClient:   etcdClient,
		keyPrefix:    keyPrefix,
		writeLimiter: newWriteRateLimiter(),
	}
}

// prefixedKey returns the key with the store's namespace prefix prepended.
func (etcdStore *EtcdStore) prefixedKey(key string) string {
	return etcdStore.keyPrefix + key
}

// unprefixedKey strips the store's namespace prefix from a key returned by etcd.
func (etcdStore *EtcdStore) unprefixedKey(prefixedKey string) string {
	if len(etcdStore.keyPrefix) > 0 && len(prefixedKey) >= len(etcdStore.keyPrefix) {
		return prefixedKey[len(etcdStore.keyPrefix):]
	}
	return prefixedKey
}

// checkClosed returns ErrStoreClosed if the store has been shut down.
func (etcdStore *EtcdStore) checkClosed() error {
	etcdStore.closeMutex.RLock()
	defer etcdStore.closeMutex.RUnlock()
	if etcdStore.isClosed {
		return ErrStoreClosed
	}
	return nil
}

// Get retrieves a single fact by its exact key from etcd. Returns ErrKeyNotFound if
// the key does not exist. The returned fact includes revision metadata from etcd's
// MVCC storage.
func (etcdStore *EtcdStore) Get(ctx context.Context, key string) (*Fact, error) {
	if closedError := etcdStore.checkClosed(); closedError != nil {
		return nil, closedError
	}

	getResponse, getError := etcdStore.etcdClient.Get(ctx, etcdStore.prefixedKey(key))
	if getError != nil {
		return nil, getError
	}

	if len(getResponse.Kvs) == 0 {
		return nil, ErrKeyNotFound
	}

	keyValue := getResponse.Kvs[0]
	return &Fact{
		Key:            etcdStore.unprefixedKey(string(keyValue.Key)),
		Value:          keyValue.Value,
		Revision:       keyValue.ModRevision,
		CreateRevision: keyValue.CreateRevision,
		LeaseID:        int64(keyValue.Lease),
	}, nil
}

// Put creates or updates the fact at the given key unconditionally. For idempotency,
// it first reads the current value and skips the write if the value is unchanged —
// matching the MemoryStore behavior that prevents unnecessary revision bumps and watch
// events. Put is unconditional (last-writer-wins); use Transaction for conditional writes.
// Returns the store-global revision after the operation.
func (etcdStore *EtcdStore) Put(ctx context.Context, key string, value []byte) (int64, error) {
	if closedError := etcdStore.checkClosed(); closedError != nil {
		return 0, closedError
	}
	if !etcdStore.writeLimiter.allowWrite() {
		return 0, ErrWriteRateLimited
	}

	prefixedKey := etcdStore.prefixedKey(key)

	// Idempotent check: read current value and skip if unchanged.
	getResponse, getError := etcdStore.etcdClient.Get(ctx, prefixedKey)
	if getError != nil {
		return 0, getError
	}
	if len(getResponse.Kvs) > 0 && bytes.Equal(getResponse.Kvs[0].Value, value) {
		return getResponse.Kvs[0].ModRevision, nil
	}

	putResponse, putError := etcdStore.etcdClient.Put(ctx, prefixedKey, string(value))
	if putError != nil {
		return 0, putError
	}

	return putResponse.Header.Revision, nil
}

// Delete removes the fact at the given key from etcd. Returns ErrKeyNotFound if no
// key was deleted (i.e., the key did not exist).
func (etcdStore *EtcdStore) Delete(ctx context.Context, key string) error {
	if closedError := etcdStore.checkClosed(); closedError != nil {
		return closedError
	}
	if !etcdStore.writeLimiter.allowWrite() {
		return ErrWriteRateLimited
	}

	deleteResponse, deleteError := etcdStore.etcdClient.Delete(ctx, etcdStore.prefixedKey(key))
	if deleteError != nil {
		return deleteError
	}

	if deleteResponse.Deleted == 0 {
		return ErrKeyNotFound
	}

	return nil
}

// Scan returns all facts whose keys begin with the given prefix, sorted by key.
// Maps directly to etcd's range query with prefix option and ascending sort.
func (etcdStore *EtcdStore) Scan(ctx context.Context, prefix string) ([]Fact, error) {
	if closedError := etcdStore.checkClosed(); closedError != nil {
		return nil, closedError
	}

	getResponse, getError := etcdStore.etcdClient.Get(ctx, etcdStore.prefixedKey(prefix),
		clientv3.WithPrefix(),
		clientv3.WithSort(clientv3.SortByKey, clientv3.SortAscend),
	)
	if getError != nil {
		return nil, getError
	}

	return etcdStore.factsFromGetResponse(getResponse), nil
}

// ScanWithRevision returns all facts matching the prefix along with the
// cluster-global revision from the etcd response header, guaranteeing the
// revision is consistent with the returned facts.
func (etcdStore *EtcdStore) ScanWithRevision(ctx context.Context, prefix string) (*ScanResult, error) {
	if closedError := etcdStore.checkClosed(); closedError != nil {
		return nil, closedError
	}

	getResponse, getError := etcdStore.etcdClient.Get(ctx, etcdStore.prefixedKey(prefix),
		clientv3.WithPrefix(),
		clientv3.WithSort(clientv3.SortByKey, clientv3.SortAscend),
	)
	if getError != nil {
		return nil, getError
	}

	return &ScanResult{
		Facts:    etcdStore.factsFromGetResponse(getResponse),
		Revision: getResponse.Header.Revision,
	}, nil
}

// ScanPrefixesAtOneRevision reads every prefix in one read-only transaction
// (one sorted range each), at the revision of the transaction header. Any
// failure, even a response over the receive limit, returns no facts and is
// never retried as one read per prefix (M265 D2, D6).
func (etcdStore *EtcdStore) ScanPrefixesAtOneRevision(ctx context.Context, prefixes []string) (*ScanResult, error) {
	if closedError := etcdStore.checkClosed(); closedError != nil {
		return nil, closedError
	}
	if countError := checkSnapshotPrefixCount(prefixes); countError != nil {
		return nil, countError
	}

	rangeOperations := make([]clientv3.Op, 0, len(prefixes))
	for _, prefix := range prefixes {
		rangeOperations = append(rangeOperations, clientv3.OpGet(etcdStore.prefixedKey(prefix),
			clientv3.WithPrefix(),
			clientv3.WithSort(clientv3.SortByKey, clientv3.SortAscend),
		))
	}
	transactionResponse, transactionError := etcdStore.etcdClient.Txn(ctx).Then(rangeOperations...).Commit()
	if transactionError != nil {
		return nil, transactionError
	}
	if len(transactionResponse.Responses) != len(prefixes) {
		return nil, fmt.Errorf("snapshot read of %d prefixes returned %d ranges", len(prefixes), len(transactionResponse.Responses))
	}

	var snapshotFacts []Fact
	for responseIndex, responseOperation := range transactionResponse.Responses {
		rangeResponse := responseOperation.GetResponseRange()
		if rangeResponse == nil {
			return nil, fmt.Errorf("snapshot read: response %d for prefix %q is not a range", responseIndex, prefixes[responseIndex])
		}
		snapshotFacts = append(snapshotFacts, etcdStore.factsFromGetResponse((*clientv3.GetResponse)(rangeResponse))...)
	}
	return &ScanResult{
		Facts:    snapshotFacts,
		Revision: transactionResponse.Header.Revision,
	}, nil
}

// factsFromGetResponse converts a range response's key-values into facts with
// the store's namespace prefix stripped, in the response's order.
func (etcdStore *EtcdStore) factsFromGetResponse(getResponse *clientv3.GetResponse) []Fact {
	matchingFacts := make([]Fact, 0, len(getResponse.Kvs))
	for _, keyValue := range getResponse.Kvs {
		matchingFacts = append(matchingFacts, Fact{
			Key:            etcdStore.unprefixedKey(string(keyValue.Key)),
			Value:          keyValue.Value,
			Revision:       keyValue.ModRevision,
			CreateRevision: keyValue.CreateRevision,
			LeaseID:        int64(keyValue.Lease),
		})
	}
	return matchingFacts
}

// Watch creates a subscription that receives events for changes to the specified key
// (or key prefix, if opts.Prefix is true). Events from etcd's watch stream are
// translated to CCattler Event types and forwarded to the returned channel. The
// channel is closed when the context is cancelled or the store is closed.
// When opts.StartRevision is non-zero, the watch starts from that revision,
// delivering all events from that point onward. If the revision has been compacted,
// an EventCompacted event is emitted and the channel is closed.
func (etcdStore *EtcdStore) Watch(ctx context.Context, key string, opts WatchOption) (<-chan Event, error) {
	if closedError := etcdStore.checkClosed(); closedError != nil {
		return nil, closedError
	}

	eventChannel := make(chan Event, defaultWatchChannelCapacity)

	var watchOptions []clientv3.OpOption
	if opts.Prefix {
		watchOptions = append(watchOptions, clientv3.WithPrefix())
	}
	watchOptions = append(watchOptions, clientv3.WithPrevKV())
	if opts.StartRevision > 0 {
		watchOptions = append(watchOptions, clientv3.WithRev(opts.StartRevision))
	}

	etcdWatchChannel := etcdStore.etcdClient.Watch(ctx, etcdStore.prefixedKey(key), watchOptions...)

	go etcdStore.forwardEtcdWatchEvents(etcdWatchChannel, eventChannel)

	return eventChannel, nil
}

// forwardEtcdWatchEvents translates the etcd watch's events into CCattler Events
// on the output channel, closed when the etcd channel closes (context cancelled,
// store closed) or after EventCompacted. While a marker is owed, one select also
// offers it, so it goes in as soon as the consumer frees a slot (M305 D1).
func (etcdStore *EtcdStore) forwardEtcdWatchEvents(etcdWatchChannel clientv3.WatchChan, outputChannel chan Event) {
	defer close(outputChannel)
	overflowOwed := false
	for {
		var owedMarkerChannel chan Event // nil, so never chosen, unless a marker is owed
		if overflowOwed {
			owedMarkerChannel = outputChannel
		}
		select {
		case watchResponse, open := <-etcdWatchChannel:
			if !open {
				return
			}
			var watchEnded bool
			overflowOwed, watchEnded = etcdStore.forwardEtcdWatchResponse(watchResponse, outputChannel, overflowOwed)
			if watchEnded {
				return
			}
		case owedMarkerChannel <- Event{Type: EventOverflow}:
			overflowOwed = false // the gap is closed; the next drop starts a new one
		}
	}
}

// forwardEtcdWatchResponse delivers one etcd watch response through
// deliverWatchEvent and returns whether a marker is still owed and whether
// the watch ended: compaction (after a blocking EventCompacted) or cancellation.
func (etcdStore *EtcdStore) forwardEtcdWatchResponse(watchResponse clientv3.WatchResponse, outputChannel chan Event, overflowOwed bool) (stillOwed bool, watchEnded bool) {
	if watchResponse.CompactRevision > 0 {
		outputChannel <- Event{Type: EventCompacted}
		return overflowOwed, true
	}
	if watchResponse.Canceled {
		if watchResponse.Err() != nil {
			logging.Default().Warn("etcd watch cancelled with error", "error", watchResponse.Err().Error())
		}
		return overflowOwed, true
	}
	for _, etcdEvent := range watchResponse.Events {
		event := etcdStore.eventFromEtcdEvent(etcdEvent)
		overflowWasOwed := overflowOwed
		var eventDropped bool
		overflowOwed, eventDropped = deliverWatchEvent(bufferedWatchChannel(outputChannel), event, overflowWasOwed)
		if eventDropped && !overflowWasOwed {
			logging.Default().Warn("etcd watch event dropped (channel buffer full)", "key", event.Fact.Key)
		}
	}
	return overflowOwed, false
}

// eventFromEtcdEvent translates one etcd watch event into a CCattler Event,
// with the store's namespace prefix stripped from the current and previous keys.
func (etcdStore *EtcdStore) eventFromEtcdEvent(etcdEvent *clientv3.Event) Event {
	eventType := EventDelete
	if etcdEvent.IsCreate() || etcdEvent.IsModify() {
		eventType = EventPut
	}
	var currentFact Fact
	if etcdEvent.Kv != nil {
		currentFact = Fact{
			Key:            etcdStore.unprefixedKey(string(etcdEvent.Kv.Key)),
			Value:          etcdEvent.Kv.Value,
			Revision:       etcdEvent.Kv.ModRevision,
			CreateRevision: etcdEvent.Kv.CreateRevision,
			LeaseID:        int64(etcdEvent.Kv.Lease),
		}
	}
	var previousFact *Fact
	if etcdEvent.PrevKv != nil {
		previousFact = &Fact{
			Key:            etcdStore.unprefixedKey(string(etcdEvent.PrevKv.Key)),
			Value:          etcdEvent.PrevKv.Value,
			Revision:       etcdEvent.PrevKv.ModRevision,
			CreateRevision: etcdEvent.PrevKv.CreateRevision,
			LeaseID:        int64(etcdEvent.PrevKv.Lease),
		}
	}
	return Event{Type: eventType, Fact: currentFact, Prev: previousFact}
}

// Transaction atomically evaluates the compare preconditions and executes the
// corresponding operations. CCattler's Compare with Revision == 0 maps to an etcd
// CreateRevision == 0 check (key must not exist). Any other revision maps to a
// ModRevision equality check. Returns true if all preconditions were satisfied.
func (etcdStore *EtcdStore) Transaction(ctx context.Context, compares []Compare, onSuccess []Op, onFailure []Op) (bool, error) {
	if closedError := etcdStore.checkClosed(); closedError != nil {
		return false, closedError
	}
	// etcd limits each list to --max-txn-ops; the store limits their total, as
	// the memory store and every caller count, and refuses before sending.
	if countError := checkTransactionOperationCount(compares, onSuccess, onFailure); countError != nil {
		return false, countError
	}
	// A compare-only transaction (a visibility lookup, M296 D10) writes
	// nothing, so it is not charged to the write budget; any operation is.
	if (len(onSuccess) > 0 || len(onFailure) > 0) && !etcdStore.writeLimiter.allowWrite() {
		return false, ErrWriteRateLimited
	}

	etcdCompares := make([]clientv3.Cmp, 0, len(compares))
	for _, comparison := range compares {
		prefixedKey := etcdStore.prefixedKey(comparison.Key)
		if comparison.Revision == 0 {
			etcdCompares = append(etcdCompares, clientv3.Compare(clientv3.CreateRevision(prefixedKey), "=", 0))
		} else {
			etcdCompares = append(etcdCompares, clientv3.Compare(clientv3.ModRevision(prefixedKey), "=", comparison.Revision))
		}
	}

	etcdSuccessOps := etcdStore.translateOperationsToEtcdOps(onSuccess)
	etcdFailureOps := etcdStore.translateOperationsToEtcdOps(onFailure)

	transactionResponse, transactionError := etcdStore.etcdClient.Txn(ctx).
		If(etcdCompares...).
		Then(etcdSuccessOps...).
		Else(etcdFailureOps...).
		Commit()

	if transactionError != nil {
		traceContext := tracing.TraceFromContext(ctx)
		if traceContext.TraceID != "" {
			logging.Default().Error("etcd transaction failed",
				"trace_id", traceContext.TraceID,
				"compares", fmt.Sprintf("%d", len(compares)),
				"ops", fmt.Sprintf("%d", len(onSuccess)),
				"error", transactionError.Error())
		}
		return false, transactionError
	}

	return transactionResponse.Succeeded, nil
}

// translateOperationsToEtcdOps converts CCattler transaction operations into etcd Op types.
func (etcdStore *EtcdStore) translateOperationsToEtcdOps(operations []Op) []clientv3.Op {
	etcdOps := make([]clientv3.Op, 0, len(operations))
	for _, operation := range operations {
		switch operation.Type {
		case OpPut:
			etcdOps = append(etcdOps, clientv3.OpPut(etcdStore.prefixedKey(operation.Key), string(operation.Value)))
		case OpDelete:
			etcdOps = append(etcdOps, clientv3.OpDelete(etcdStore.prefixedKey(operation.Key)))
		}
	}
	return etcdOps
}

// Revision returns the current store-global revision from etcd. This is obtained
// from the response header of a lightweight status query, which gives the cluster's
// current revision without transferring key data.
func (etcdStore *EtcdStore) Revision(ctx context.Context) (int64, error) {
	if closedError := etcdStore.checkClosed(); closedError != nil {
		return 0, closedError
	}

	// Use a Get with limit 0 to obtain the cluster revision from the response header
	// without transferring any key-value data.
	getResponse, getError := etcdStore.etcdClient.Get(ctx, etcdStore.prefixedKey(""),
		clientv3.WithPrefix(),
		clientv3.WithLimit(1),
		clientv3.WithKeysOnly(),
	)
	if getError != nil {
		return 0, getError
	}

	return getResponse.Header.Revision, nil
}

// GrantLease creates a new etcd lease with the given TTL. The returned lease
// ID can be passed to PutWithLease to attach keys to the lease.
func (etcdStore *EtcdStore) GrantLease(ctx context.Context, ttlSeconds int64) (int64, error) {
	if closedError := etcdStore.checkClosed(); closedError != nil {
		return 0, closedError
	}
	grantResponse, grantError := etcdStore.etcdClient.Grant(ctx, ttlSeconds)
	if grantError != nil {
		return 0, grantError
	}
	return int64(grantResponse.ID), nil
}

// PutWithLease creates or updates the fact at the given key with the value
// attached to the specified etcd lease. When the lease expires (or is revoked)
// the key is automatically deleted by etcd.
func (etcdStore *EtcdStore) PutWithLease(ctx context.Context, key string, value []byte, leaseID int64) (int64, error) {
	if closedError := etcdStore.checkClosed(); closedError != nil {
		return 0, closedError
	}
	if !etcdStore.writeLimiter.allowWrite() {
		return 0, ErrWriteRateLimited
	}
	putResponse, putError := etcdStore.etcdClient.Put(ctx,
		etcdStore.prefixedKey(key), string(value),
		clientv3.WithLease(clientv3.LeaseID(leaseID)))
	if putError != nil {
		return 0, putError
	}
	return putResponse.Header.Revision, nil
}

// RenewLease sends a keep-alive for the given lease, extending its TTL.
// Returns the remaining TTL in seconds after renewal.
func (etcdStore *EtcdStore) RenewLease(ctx context.Context, leaseID int64) (int64, error) {
	if closedError := etcdStore.checkClosed(); closedError != nil {
		return 0, closedError
	}
	keepAliveResponse, keepAliveError := etcdStore.etcdClient.KeepAliveOnce(ctx, clientv3.LeaseID(leaseID))
	if keepAliveError != nil {
		return 0, keepAliveError
	}
	return keepAliveResponse.TTL, nil
}

// RevokeLease immediately expires the given lease, deleting all keys attached
// to it. This is a best-effort operation — the keys may briefly remain visible.
func (etcdStore *EtcdStore) RevokeLease(ctx context.Context, leaseID int64) error {
	if closedError := etcdStore.checkClosed(); closedError != nil {
		return closedError
	}
	_, revokeError := etcdStore.etcdClient.Revoke(ctx, clientv3.LeaseID(leaseID))
	return revokeError
}

// Close shuts down the etcd client connection and marks the store as closed.
// Subsequent operations will return ErrStoreClosed.
func (etcdStore *EtcdStore) Close() error {
	etcdStore.closeMutex.Lock()
	defer etcdStore.closeMutex.Unlock()

	if etcdStore.isClosed {
		return nil
	}
	etcdStore.isClosed = true

	return etcdStore.etcdClient.Close()
}
