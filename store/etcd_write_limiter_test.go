// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package store

import (
	"context"
	"errors"
	"testing"
	"time"

	clientv3 "go.etcd.io/etcd/client/v3"
)

// answeringKV is an etcd KV whose transactions all succeed without a server,
// so the tests reach EtcdStore.Transaction's limiter decision and past it.
type answeringKV struct {
	clientv3.KV           // KV is nil: only Txn is used
	committedTxnCount int // committedTxnCount counts transactions sent to "etcd"
}

// Txn returns a transaction that commits as succeeded.
func (kv *answeringKV) Txn(context.Context) clientv3.Txn {
	return &answeringTxn{kv: kv}
}

// answeringTxn is a transaction that records its commit and succeeds.
type answeringTxn struct {
	kv *answeringKV // kv counts the commit
}

// If ignores the compares.
func (txn *answeringTxn) If(...clientv3.Cmp) clientv3.Txn { return txn }

// Then ignores the success ops.
func (txn *answeringTxn) Then(...clientv3.Op) clientv3.Txn { return txn }

// Else ignores the failure ops.
func (txn *answeringTxn) Else(...clientv3.Op) clientv3.Txn { return txn }

// Commit counts the transaction and reports success.
func (txn *answeringTxn) Commit() (*clientv3.TxnResponse, error) {
	txn.kv.committedTxnCount++
	return &clientv3.TxnResponse{Succeeded: true}, nil
}

// newExhaustedLimiterEtcdStore returns an EtcdStore over answeringKV whose
// write limiter has no token left and a frozen clock.
func newExhaustedLimiterEtcdStore(t *testing.T) (*EtcdStore, *answeringKV) {
	t.Helper()
	etcdClient := clientv3.NewCtxClient(context.Background())
	kv := &answeringKV{}
	etcdClient.KV = kv
	etcdStore := NewEtcdStoreFromClient(etcdClient, "/test/")
	frozenTime := time.Now()
	etcdStore.writeLimiter.timeNow = func() time.Time { return frozenTime }
	etcdStore.writeLimiter.tokensAvailable = 0
	etcdStore.writeLimiter.lastRefillTime = frozenTime
	return etcdStore, kv
}

// TestCompareOnlyTransactionSkipsWriteLimiter: spec service-ownership,
// "Visibility lookups do not use the write budget" (design D10). With the
// write limiter exhausted, a transaction with compares and no operation in
// either branch is still answered.
func TestCompareOnlyTransactionSkipsWriteLimiter(t *testing.T) {
	etcdStore, kv := newExhaustedLimiterEtcdStore(t)
	succeeded, transactionError := etcdStore.Transaction(context.Background(),
		[]Compare{{Key: "observed/instance/a1/service", Revision: 7}, {Key: "derived/instance/a1/job_owner", Revision: 0}}, nil, nil)
	if transactionError != nil || !succeeded || kv.committedTxnCount != 1 {
		t.Errorf("compare-only transaction with an exhausted limiter: succeeded %v, error %v, commits %d; want answered",
			succeeded, transactionError, kv.committedTxnCount)
	}
}

// TestWriteTransactionsStayRateLimited: a transaction with a put or a delete
// in either branch is refused as rate-limited when the limiter is exhausted
// (design D10: only both branches empty skip the limiter).
func TestWriteTransactionsStayRateLimited(t *testing.T) {
	writeOperations := map[string][2][]Op{
		"put on success":    {{{Type: OpPut, Key: "a", Value: []byte("1")}}, nil},
		"delete on success": {{{Type: OpDelete, Key: "a"}}, nil},
		"put on failure":    {nil, {{Type: OpPut, Key: "a", Value: []byte("1")}}},
		"delete on failure": {nil, {{Type: OpDelete, Key: "a"}}},
	}
	for caseName, branches := range writeOperations {
		etcdStore, kv := newExhaustedLimiterEtcdStore(t)
		_, transactionError := etcdStore.Transaction(context.Background(), []Compare{{Key: "a", Revision: 0}}, branches[0], branches[1])
		if !errors.Is(transactionError, ErrWriteRateLimited) || kv.committedTxnCount != 0 {
			t.Errorf("%s with an exhausted limiter: error %v, commits %d; want ErrWriteRateLimited and no commit",
				caseName, transactionError, kv.committedTxnCount)
		}
	}
}
