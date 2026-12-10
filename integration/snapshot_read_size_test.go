// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

//go:build etcd_integration && !race

// Not built with the race detector: the simulated cluster never converged
// under -race (timed out at 305 s, also on the base before M304); without it
// the measurement takes about 19 s. CI runs it in its own step without -race
// (test.yml, user decision 2026-12-10).

package integration

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/agent"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/scheduler"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/store/etcdtest"
	"github.com/boyadzhievb/ccattler/types"
	clientv3 "go.etcd.io/etcd/client/v3"
	"google.golang.org/protobuf/proto"
)

// Scale of the M265 D6 measurement: a simulated cluster of measuredNodeCount
// nodes running measuredServiceCount services of measuredInstancesPerService
// instances is copied measuredClusterCopies times into etcd (1,000 nodes,
// 1,000 services, 10,000 instances). The response must stay within a tenth
// of the smaller of the client's and server's message limits (math.MaxInt32).
const (
	measuredNodeCount               = 10
	measuredServiceCount            = 10
	measuredInstancesPerService     = 10
	measuredClusterCopies           = 100
	measuredResponseAcceptanceRatio = 10
	measuredConvergenceTimeout      = 60 * time.Second
	measuredEtcdDialTimeout         = 5 * time.Second
	measuredNodeCapacityCPU         = 16000
	measuredNodeCapacityMemory      = 65536
	protobufFieldTagBytes           = 1
	protobufSucceededFieldBytes     = 2
)

// convergeSimulatedClusterFacts runs the core controllers and one simulated
// agent per node on a memory store until every instance runs, stops them,
// and returns the facts under the scheduler's watched prefixes.
func convergeSimulatedClusterFacts(t *testing.T) []store.Fact {
	t.Helper()
	memoryStore := store.NewMemoryStore()
	defer memoryStore.Close()
	clusterContext, clusterCancel := context.WithCancel(context.Background())
	defer clusterCancel()

	for nodeIndex := 1; nodeIndex <= measuredNodeCount; nodeIndex++ {
		nodeID := fmt.Sprintf("node-%02d", nodeIndex)
		types.WriteNode(clusterContext, memoryStore, types.Node{
			ID: nodeID, State: types.NodeAlive,
			CapacityCPU: measuredNodeCapacityCPU, CapacityMemory: measuredNodeCapacityMemory,
			AvailableCPU: measuredNodeCapacityCPU, AvailableMemory: measuredNodeCapacityMemory,
		})
		nodeAgent := agent.New(nodeID, memoryStore, runtime.NewSimulatorRuntime())
		nodeAgent.SetInterval(50 * time.Millisecond)
		nodeAgent.SetHeartbeatInterval(100 * time.Millisecond)
		go nodeAgent.Run(clusterContext)
	}
	runnerDone := helperStartControllers(memoryStore, clusterContext)
	for serviceIndex := 1; serviceIndex <= measuredServiceCount; serviceIndex++ {
		helperDeployService(clusterContext, memoryStore, fmt.Sprintf("svc-%02d", serviceIndex),
			"nginx:1.28", fmt.Sprintf("%d", measuredInstancesPerService))
	}

	expectedRunning := measuredServiceCount * measuredInstancesPerService
	waitFor(t, measuredConvergenceTimeout, fmt.Sprintf("%d running instances", expectedRunning), func() bool {
		runningCount := 0
		for serviceIndex := 1; serviceIndex <= measuredServiceCount; serviceIndex++ {
			runningCount += helperCountRunningInstances(clusterContext, memoryStore, fmt.Sprintf("svc-%02d", serviceIndex))
		}
		return runningCount == expectedRunning
	})
	clusterCancel()
	<-runnerDone

	snapshot, scanError := memoryStore.ScanPrefixesAtOneRevision(context.Background(), scheduler.NewScheduler().Watch())
	if scanError != nil {
		t.Fatalf("read converged facts: %v", scanError)
	}
	return snapshot.Facts
}

// clusterCopyReplacer returns a replacer that renames every node, instance and
// service name in facts with the copy's suffix, so each copy is a whole
// cluster; longest names first so no name is a prefix match of another.
func clusterCopyReplacer(facts []store.Fact, copyIndex int) *strings.Replacer {
	identifiers := make(map[string]bool)
	for _, fact := range facts {
		for _, scanPrefix := range []string{types.ScanObservedNodes, types.ScanObservedInstances, types.ScanDesiredServices} {
			if relativeKey, isUnder := strings.CutPrefix(fact.Key, scanPrefix); isUnder {
				identifiers[strings.SplitN(relativeKey, "/", 2)[0]] = true
			}
		}
	}
	sortedIdentifiers := make([]string, 0, len(identifiers))
	for identifier := range identifiers {
		sortedIdentifiers = append(sortedIdentifiers, identifier)
	}
	sort.Slice(sortedIdentifiers, func(left, right int) bool {
		if len(sortedIdentifiers[left]) != len(sortedIdentifiers[right]) {
			return len(sortedIdentifiers[left]) > len(sortedIdentifiers[right])
		}
		return sortedIdentifiers[left] < sortedIdentifiers[right]
	})
	replacements := make([]string, 0, 2*len(sortedIdentifiers))
	for _, identifier := range sortedIdentifiers {
		replacements = append(replacements, identifier, fmt.Sprintf("%s-c%03d", identifier, copyIndex))
	}
	return strings.NewReplacer(replacements...)
}

// writeClusterCopiesToEtcd writes measuredClusterCopies renamed copies of the
// facts under namespace, in transactions of at most TransactionOperationLimit puts.
func writeClusterCopiesToEtcd(t *testing.T, etcdClient *clientv3.Client, namespace string, facts []store.Fact) {
	t.Helper()
	var pendingPuts []clientv3.Op
	flushPuts := func() {
		if len(pendingPuts) == 0 {
			return
		}
		if _, commitError := etcdClient.Txn(context.Background()).Then(pendingPuts...).Commit(); commitError != nil {
			t.Fatalf("write cluster copy: %v", commitError)
		}
		pendingPuts = pendingPuts[:0]
	}
	for copyIndex := 0; copyIndex < measuredClusterCopies; copyIndex++ {
		copyReplacer := clusterCopyReplacer(facts, copyIndex)
		for _, fact := range facts {
			pendingPuts = append(pendingPuts, clientv3.OpPut(
				namespace+copyReplacer.Replace(fact.Key), copyReplacer.Replace(string(fact.Value))))
			if len(pendingPuts) == store.TransactionOperationLimit {
				flushPuts()
			}
		}
	}
	flushPuts()
}

// lengthDelimitedFieldBytes is the encoded size of a protobuf message field
// whose body is bodyBytes long: tag, varint length, body.
func lengthDelimitedFieldBytes(bodyBytes int) int {
	varintBytes := 1
	for remaining := bodyBytes >> 7; remaining > 0; remaining >>= 7 {
		varintBytes++
	}
	return protobufFieldTagBytes + varintBytes + bodyBytes
}

// responseCapturingKV wraps an etcd client's KV and keeps the response of
// every committed transaction, so the test measures the response of the real
// EtcdStore read rather than a transaction it built itself.
type responseCapturingKV struct {
	clientv3.KV
	// capturedResponses holds each committed transaction's response, in order.
	capturedResponses []*clientv3.TxnResponse
}

// Txn returns a transaction whose Commit records its response.
func (capturingKV *responseCapturingKV) Txn(ctx context.Context) clientv3.Txn {
	return &responseCapturingTxn{Txn: capturingKV.KV.Txn(ctx), capturingKV: capturingKV}
}

// responseCapturingTxn keeps itself in the If/Then/Else chain so its Commit
// is the one called, and hands the response to its KV.
type responseCapturingTxn struct {
	clientv3.Txn
	// capturingKV receives the committed response.
	capturingKV *responseCapturingKV
}

// If adds compares and keeps the capturing transaction in the chain.
func (capturingTxn *responseCapturingTxn) If(compares ...clientv3.Cmp) clientv3.Txn {
	capturingTxn.Txn = capturingTxn.Txn.If(compares...)
	return capturingTxn
}

// Then adds the success operations and keeps the capturing transaction in the chain.
func (capturingTxn *responseCapturingTxn) Then(operations ...clientv3.Op) clientv3.Txn {
	capturingTxn.Txn = capturingTxn.Txn.Then(operations...)
	return capturingTxn
}

// Else adds the failure operations and keeps the capturing transaction in the chain.
func (capturingTxn *responseCapturingTxn) Else(operations ...clientv3.Op) clientv3.Txn {
	capturingTxn.Txn = capturingTxn.Txn.Else(operations...)
	return capturingTxn
}

// Commit commits and records the response when there is one.
func (capturingTxn *responseCapturingTxn) Commit() (*clientv3.TxnResponse, error) {
	transactionResponse, commitError := capturingTxn.Txn.Commit()
	if transactionResponse != nil {
		capturingTxn.capturingKV.capturedResponses = append(capturingTxn.capturingKV.capturedResponses, transactionResponse)
	}
	return transactionResponse, commitError
}

// measureTransactionResponse returns a captured transaction response's encoded
// protobuf size and its largest range, which is the RangeResponse a Get of
// that prefix alone returns.
func measureTransactionResponse(transactionResponse *clientv3.TxnResponse) (int, int) {
	responseBytes := lengthDelimitedFieldBytes(proto.Size(transactionResponse.Header))
	if transactionResponse.Succeeded {
		responseBytes += protobufSucceededFieldBytes
	}
	largestRangeBytes := 0
	for _, responseOperation := range transactionResponse.Responses {
		responseBytes += lengthDelimitedFieldBytes(proto.Size(responseOperation))
		largestRangeBytes = max(largestRangeBytes, proto.Size(responseOperation.GetResponseRange()))
	}
	return responseBytes, largestRangeBytes
}

// TestSchedulerSnapshotReadSizeAtScale measures the scheduler's snapshot read
// at 1,000 nodes and 10,000 instances on etcd (M265 D6): the response size, the
// read time and the largest single-prefix response, and fails when the
// response is over a tenth of math.MaxInt32.
func TestSchedulerSnapshotReadSizeAtScale(t *testing.T) {
	convergedFacts := convergeSimulatedClusterFacts(t)

	etcdServer := etcdtest.Start(t, etcdtest.WithName("snapshot-read-size"))
	etcdClient, clientError := clientv3.New(clientv3.Config{
		Endpoints: []string{etcdServer.ClientURL()}, DialTimeout: measuredEtcdDialTimeout,
	})
	if clientError != nil {
		t.Fatalf("etcd client: %v", clientError)
	}
	defer etcdClient.Close()
	namespace := fmt.Sprintf("/ccattler-test/SnapshotReadSize/%d/", time.Now().UnixNano())
	defer etcdClient.Delete(context.Background(), namespace, clientv3.WithPrefix())
	writeClusterCopiesToEtcd(t, etcdClient, namespace, convergedFacts)

	capturingKV := &responseCapturingKV{KV: etcdClient.KV}
	etcdClient.KV = capturingKV
	etcdStore := store.NewEtcdStoreFromClient(etcdClient, namespace)
	readStart := time.Now()
	snapshot, readError := etcdStore.ScanPrefixesAtOneRevision(context.Background(), scheduler.NewScheduler().Watch())
	readDuration := time.Since(readStart)
	if readError != nil {
		t.Fatalf("scheduler snapshot read: %v", readError)
	}
	if len(capturingKV.capturedResponses) != 1 {
		t.Fatalf("expected the snapshot read to commit one transaction, captured %d", len(capturingKV.capturedResponses))
	}
	responseBytes, largestRangeBytes := measureTransactionResponse(capturingKV.capturedResponses[0])

	t.Logf("scheduler snapshot read at %d nodes, %d services, %d instances: %d facts (%d per copy), "+
		"response %d bytes, read time %s, largest single-prefix response %d bytes",
		measuredNodeCount*measuredClusterCopies, measuredServiceCount*measuredClusterCopies,
		measuredServiceCount*measuredInstancesPerService*measuredClusterCopies,
		len(snapshot.Facts), len(convergedFacts), responseBytes, readDuration, largestRangeBytes)
	if acceptanceBytes := math.MaxInt32 / measuredResponseAcceptanceRatio; responseBytes > acceptanceBytes {
		t.Fatalf("response %d bytes is over the acceptance bound %d (a tenth of math.MaxInt32): stop and ask the user (D6)",
			responseBytes, acceptanceBytes)
	}
}
