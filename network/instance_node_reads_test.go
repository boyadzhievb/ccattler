// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package network

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// largeServiceSize needs more than one snapshot read.
const largeServiceSize = 300

// testDeadline fails a test that would otherwise hang.
const testDeadline = 10 * time.Second

// isInstanceNodeKey tells whether key is the node fact of an instance.
func isInstanceNodeKey(key string) bool {
	return strings.HasPrefix(key, types.ScanObservedInstances) && strings.HasSuffix(key, "/node")
}

// instanceNodeStore counts the reads of instance node facts and fails or holds chosen ones.
type instanceNodeStore struct {
	store.StateStore
	mutex        sync.Mutex                            // mutex guards the fields below
	reads        int                                   // reads counts Get calls and snapshot reads of node facts
	failRead     int                                   // failRead fails the read with this number; 0 none
	failedKeys   map[string]bool                       // failedKeys are the keys of the failed read
	beforeAnswer func(ctx context.Context, key string) // beforeAnswer, when set, may hold a read
}

// observeRead counts one read of the keys and fails it when chosen.
func (counting *instanceNodeStore) observeRead(ctx context.Context, keys []string) error {
	counting.mutex.Lock()
	counting.reads++
	failed := counting.reads == counting.failRead
	if failed {
		for _, key := range keys {
			counting.failedKeys[key] = true
		}
	}
	hold := counting.beforeAnswer
	counting.mutex.Unlock()
	if hold != nil {
		hold(ctx, keys[0])
	}
	if failed {
		return errors.New("store unavailable")
	}
	return nil
}

// Get reads through observeRead.
func (counting *instanceNodeStore) Get(ctx context.Context, key string) (*store.Fact, error) {
	if isInstanceNodeKey(key) {
		if readError := counting.observeRead(ctx, []string{key}); readError != nil {
			return nil, readError
		}
	}
	return counting.StateStore.Get(ctx, key)
}

// ScanPrefixesAtOneRevision reads through observeRead.
func (counting *instanceNodeStore) ScanPrefixesAtOneRevision(ctx context.Context, prefixes []string) (*store.ScanResult, error) {
	if len(prefixes) > 0 && isInstanceNodeKey(prefixes[0]) {
		if readError := counting.observeRead(ctx, prefixes); readError != nil {
			return nil, readError
		}
	}
	return counting.StateStore.ScanPrefixesAtOneRevision(ctx, prefixes)
}

// largeFixture is a filter on node-1 over services of many instances on four nodes.
type largeFixture struct {
	t           *testing.T
	memoryStore *store.MemoryStore // memoryStore holds the facts
	counting    *instanceNodeStore // counting is what is read through
	currentTime time.Time          // currentTime is the clock
}

// newLargeFixture makes an empty store with four heartbeating nodes.
func newLargeFixture(t *testing.T) *largeFixture {
	t.Helper()
	fixture := &largeFixture{t: t, memoryStore: store.NewMemoryStore(), currentTime: time.Now()}
	t.Cleanup(func() { _ = fixture.memoryStore.Close() })
	fixture.counting = &instanceNodeStore{StateStore: fixture.memoryStore, failedKeys: map[string]bool{}}
	for nodeNumber := 1; nodeNumber <= 4; nodeNumber++ {
		fixture.heartbeat("node-"+strconv.Itoa(nodeNumber), 0)
	}
	return fixture
}

// put writes one fact.
func (fixture *largeFixture) put(key string, value string) {
	fixture.t.Helper()
	if _, putError := fixture.memoryStore.Put(context.Background(), key, []byte(value)); putError != nil {
		fixture.t.Fatal(putError)
	}
}

// heartbeat records that the node's last heartbeat is age old.
func (fixture *largeFixture) heartbeat(nodeID string, age time.Duration) {
	fixture.put(types.KeyLeaseNode(nodeID), strconv.FormatInt(fixture.currentTime.Add(-age).UnixMilli(), 10))
}

// service seeds the service's instances. Every 17th has no node fact, every 11th is placed elsewhere
// than it is observed, and each has a key that begins with its node key.
func (fixture *largeFixture) service(serviceName string, size int) []types.Endpoint {
	endpoints := make([]types.Endpoint, 0, size)
	for number := range size {
		instanceID := fmt.Sprintf("%s-%d", serviceName, number)
		endpoints = append(endpoints, types.Endpoint{Service: serviceName, InstanceID: instanceID, IP: "10.0.0.1", Port: 1000 + number})
		fixture.put(types.KeyObservedInstanceNode(instanceID)+"-previous", "node-2")
		if number%11 == 0 {
			fixture.put(types.KeyPlacementInstance(instanceID), "node-2")
		}
		if number%17 != 0 {
			fixture.put(types.KeyObservedInstanceNode(instanceID), "node-"+strconv.Itoa(1+number%4))
		}
	}
	return endpoints
}

// oneByOne is the oracle: each instance's node read on its own, a failed read keeping the endpoint.
func (fixture *largeFixture) oneByOne(endpoints []types.Endpoint) []types.Endpoint {
	fixture.t.Helper()
	staleNodes, readError := StaleNodes(context.Background(), fixture.memoryStore, "node-1", fixture.currentTime)
	if readError != nil {
		fixture.t.Fatal(readError)
	}
	var reachable []types.Endpoint
	for _, endpoint := range endpoints {
		key := types.KeyObservedInstanceNode(endpoint.InstanceID)
		nodeID := ""
		if nodeFact, getError := fixture.memoryStore.Get(context.Background(), key); getError == nil && !fixture.counting.failedKeys[key] {
			nodeID = string(nodeFact.Value)
		}
		if _, stale := staleNodes[nodeID]; !stale {
			reachable = append(reachable, endpoint)
		}
	}
	return reachable
}

// TestGateNodeReadsGrowByBatchOnly: a gate request reads the nodes of a large service in batches (M356, P3).
func TestGateNodeReadsGrowByBatchOnly(t *testing.T) {
	fixture := newLargeFixture(t)
	endpoints := fixture.service("db", largeServiceSize)
	fixture.heartbeat("node-2", time.Hour)
	filter := &staleBackendFilter{}
	for range 3 {
		filter.reachableEndpoints(context.Background(), fixture.counting, "node-1", fixture.currentTime, endpoints)
	}
	want := (largeServiceSize + store.MaxPrefixesPerSnapshotRead - 1) / store.MaxPrefixesPerSnapshotRead
	if fixture.counting.reads != want {
		t.Errorf("%d node reads for %d instances, want %d", fixture.counting.reads, largeServiceSize, want)
	}
}

// TestGateLargeServiceMatchesOneByOne: batched reads leave out exactly the backends single reads did, in
// the same order, as nodes fall silent and return, also with a failed read (M356, P3).
func TestGateLargeServiceMatchesOneByOne(t *testing.T) {
	for _, failRead := range []int{0, 1, 2} {
		t.Run("failed read "+strconv.Itoa(failRead), func(t *testing.T) {
			fixture := newLargeFixture(t)
			endpoints := fixture.service("db", largeServiceSize)
			filter := &staleBackendFilter{}
			for _, silent := range [][]string{{"node-2"}, {"node-2", "node-3"}, {}, {"node-1", "node-4"}, {"node-2", "node-3", "node-4"}} {
				fixture.currentTime = fixture.currentTime.Add(2 * staleBackendCacheTTL)
				for _, nodeID := range []string{"node-1", "node-2", "node-3", "node-4"} {
					age := time.Duration(0)
					if slices.Contains(silent, nodeID) {
						age = time.Hour
					}
					fixture.heartbeat(nodeID, age)
				}
				fixture.counting.reads, fixture.counting.failRead = 0, failRead
				clear(fixture.counting.failedKeys)
				got := filter.reachableEndpoints(context.Background(), fixture.counting, "node-1", fixture.currentTime, endpoints)
				if want := fixture.oneByOne(endpoints); !slices.Equal(got, want) {
					t.Errorf("silent %v: %d backends, want %d", silent, len(got), len(want))
				}
			}
		})
	}
}

// TestGateOtherServiceNotHeldUp: a request waits for one read per batch of another service's instances, not
// one per instance. The large service may read once per batch; a further read blocks (M356, P3).
func TestGateOtherServiceNotHeldUp(t *testing.T) {
	fixture := newLargeFixture(t)
	large, small := fixture.service("big", largeServiceSize), fixture.service("small", 3)
	fixture.heartbeat("node-2", time.Hour)
	allowed := (largeServiceSize + store.MaxPrefixesPerSnapshotRead - 1) / store.MaxPrefixesPerSnapshotRead
	started, release := make(chan struct{}), make(chan struct{})
	var startOnce sync.Once
	var largeReads int
	var readMutex sync.Mutex
	fixture.counting.beforeAnswer = func(_ context.Context, key string) {
		if !strings.Contains(key, "/big-") {
			return
		}
		readMutex.Lock()
		largeReads++
		over := largeReads > allowed
		readMutex.Unlock()
		startOnce.Do(func() { close(started) })
		if over {
			<-release
		}
	}
	filter := &staleBackendFilter{}
	var waitGroup sync.WaitGroup
	defer waitGroup.Wait()
	defer close(release)
	answered := make(chan struct{})
	waitGroup.Add(2)
	go func() {
		defer waitGroup.Done()
		filter.reachableEndpoints(context.Background(), fixture.counting, "node-1", fixture.currentTime, large)
	}()
	<-started
	go func() {
		defer waitGroup.Done()
		filter.reachableEndpoints(context.Background(), fixture.counting, "node-1", fixture.currentTime, small)
		close(answered)
	}()
	select {
	case <-answered:
	case <-time.After(testDeadline):
		t.Error("the small service waits for single reads of the large one")
	}
}

// TestGateReadTimeoutStartsAfterTheLock: waiting for another request's read does not use up the read
// timeout (M356, P3).
func TestGateReadTimeoutStartsAfterTheLock(t *testing.T) {
	fixture := newLargeFixture(t)
	endpoints := fixture.service("db", 3)
	fixture.heartbeat("node-2", time.Hour)
	var deadline time.Time
	fixture.counting.beforeAnswer = func(ctx context.Context, _ string) { deadline, _ = ctx.Deadline() }
	filter := &staleBackendFilter{}
	filter.mutex.Lock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		filter.reachableEndpoints(context.Background(), fixture.counting, "node-1", fixture.currentTime, endpoints)
	}()
	giveUp := time.Now().Add(testDeadline)
	for stacks := make([]byte, 1<<20); ; runtime.Gosched() {
		dump := string(stacks[:runtime.Stack(stacks, true)])
		if strings.Contains(dump, "sync.(*Mutex).Lock") && strings.Contains(dump, "(*staleBackendFilter).reachableEndpoints") {
			break
		}
		if time.Now().After(giveUp) {
			t.Fatal("the request never waited for the lock")
		}
	}
	unlocked := time.Now()
	filter.mutex.Unlock()
	<-done
	if deadline.Before(unlocked.Add(staleBackendReadTimeout)) {
		t.Errorf("read deadline is %v after the lock was free, want %v", deadline.Sub(unlocked), staleBackendReadTimeout)
	}
}

// TestGateConcurrentRequestsToSeveralServices: concurrent requests to several services share the filter (M356, P3).
func TestGateConcurrentRequestsToSeveralServices(t *testing.T) {
	fixture := newLargeFixture(t)
	backend := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(backend.Close)
	host, port := parseHostPort(backend.URL)
	resolver := &mockResolver{endpoints: map[string][]types.Endpoint{}}
	serviceNames := []string{"api", "db", "web"}
	for _, serviceName := range serviceNames {
		endpoints := fixture.service(serviceName, largeServiceSize)
		for index := range endpoints {
			endpoints[index].IP, endpoints[index].Port = host, port
		}
		resolver.endpoints[serviceName] = endpoints
	}
	fixture.heartbeat("node-2", time.Hour)
	proxy := NewUserSpaceProxy(resolver, ":0", fixture.counting)
	proxy.SetLocalNodeID("node-1")
	var waitGroup sync.WaitGroup
	for number := range 60 {
		waitGroup.Add(1)
		go func() {
			defer waitGroup.Done()
			request := httptest.NewRequest(http.MethodGet, "/", nil)
			request.Host = serviceNames[number%len(serviceNames)]
			recorder := httptest.NewRecorder()
			proxy.ServeHTTP(recorder, request)
			if recorder.Code != http.StatusOK {
				t.Errorf("%s: status %d", request.Host, recorder.Code)
			}
		}()
	}
	waitGroup.Wait()
}

// TestObservedInstanceNodesReadsEachInstanceOnce: a repeated ID costs no further read (M356, P3).
func TestObservedInstanceNodesReadsEachInstanceOnce(t *testing.T) {
	fixture := newLargeFixture(t)
	fixture.put(types.KeyObservedInstanceNode("db-0"), "node-2")
	instanceIDs := slices.Repeat([]string{"db-0", "db-1"}, store.MaxPrefixesPerSnapshotRead)
	instanceNodes, readError := ObservedInstanceNodes(context.Background(), fixture.counting, instanceIDs)
	if readError != nil || fixture.counting.reads != 1 || len(instanceNodes) != 1 || instanceNodes["db-0"] != "node-2" {
		t.Errorf("nodes %v, %d reads, error %v; want db-0 on node-2 in one read", instanceNodes, fixture.counting.reads, readError)
	}
}
