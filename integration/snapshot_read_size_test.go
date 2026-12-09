// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

//go:build etcd_integration

package integration

import (
	"context"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/agent"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/scheduler"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
	clientv3 "go.etcd.io/etcd/client/v3"
	"google.golang.org/protobuf/proto"
)

// Scale of the M265 D6 measurement: a simulated cluster of measuredNodeCount
// nodes running measuredServiceCount services of measuredInstancesPerService
// instances is copied measuredClusterCopies times into etcd (100 nodes,
// 10,000 instances). The response must stay within a tenth of the smaller of
// the client's and server's message limits (both math.MaxInt32).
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

// measurementEtcdEndpoint returns ETCD_ENDPOINT, or localhost:2379.
func measurementEtcdEndpoint() string {
	if endpoint := os.Getenv("ETCD_ENDPOINT"); endpoint != "" {
		return endpoint
	}
	return "localhost:2379"
}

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

// clusterCopyReplacer returns a replacer that renames every node and instance
// ID in facts with the copy's suffix, longest IDs first so no ID is a prefix
// match of another.
func clusterCopyReplacer(facts []store.Fact, copyIndex int) *strings.Replacer {
	identifiers := make(map[string]bool)
	for _, fact := range facts {
		for _, scanPrefix := range []string{types.ScanObservedNodes, types.ScanObservedInstances} {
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

// measureSnapshotTransaction issues the snapshot read's transaction on the
// test's client and returns its encoded protobuf size and the largest range,
// which is the RangeResponse a Get of that prefix alone returns.
func measureSnapshotTransaction(t *testing.T, etcdClient *clientv3.Client, namespace string, prefixes []string) (int, int) {
	t.Helper()
	rangeOperations := make([]clientv3.Op, 0, len(prefixes))
	for _, prefix := range prefixes {
		rangeOperations = append(rangeOperations, clientv3.OpGet(namespace+prefix,
			clientv3.WithPrefix(), clientv3.WithSort(clientv3.SortByKey, clientv3.SortAscend)))
	}
	transactionResponse, transactionError := etcdClient.Txn(context.Background()).Then(rangeOperations...).Commit()
	if transactionError != nil {
		t.Fatalf("measure transaction: %v", transactionError)
	}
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
// at 100 nodes and 10,000 instances on etcd (M265 D6): the response size, the
// read time and the largest single-prefix response, and fails when the
// response is over a tenth of math.MaxInt32.
func TestSchedulerSnapshotReadSizeAtScale(t *testing.T) {
	convergedFacts := convergeSimulatedClusterFacts(t)

	etcdClient, clientError := clientv3.New(clientv3.Config{
		Endpoints: []string{measurementEtcdEndpoint()}, DialTimeout: measuredEtcdDialTimeout,
	})
	if clientError != nil {
		t.Fatalf("etcd client: %v", clientError)
	}
	defer etcdClient.Close()
	namespace := fmt.Sprintf("/ccattler-test/SnapshotReadSize/%d/", time.Now().UnixNano())
	defer etcdClient.Delete(context.Background(), namespace, clientv3.WithPrefix())
	writeClusterCopiesToEtcd(t, etcdClient, namespace, convergedFacts)

	schedulerPrefixes := scheduler.NewScheduler().Watch()
	etcdStore := store.NewEtcdStoreFromClient(etcdClient, namespace)
	readStart := time.Now()
	snapshot, readError := etcdStore.ScanPrefixesAtOneRevision(context.Background(), schedulerPrefixes)
	readDuration := time.Since(readStart)
	if readError != nil {
		t.Fatalf("scheduler snapshot read: %v", readError)
	}
	responseBytes, largestRangeBytes := measureSnapshotTransaction(t, etcdClient, namespace, schedulerPrefixes)

	t.Logf("scheduler snapshot read at %d nodes, %d instances: %d facts (%d per copy), response %d bytes, "+
		"read time %s, largest single-prefix response %d bytes",
		measuredNodeCount*measuredClusterCopies, measuredServiceCount*measuredInstancesPerService*measuredClusterCopies,
		len(snapshot.Facts), len(convergedFacts), responseBytes, readDuration, largestRangeBytes)
	if acceptanceBytes := math.MaxInt32 / measuredResponseAcceptanceRatio; responseBytes > acceptanceBytes {
		t.Fatalf("response %d bytes is over the acceptance bound %d (a tenth of math.MaxInt32): stop and ask the user (D6)",
			responseBytes, acceptanceBytes)
	}
}
