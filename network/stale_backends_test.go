// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package network

import (
	"context"
	"crypto/tls"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// gateHostName is the external host of the test gate.
const gateHostName = "db.home.arpa"

// nodeReadStore counts the reads of node facts and fails those under failPrefix.
type nodeReadStore struct {
	store.StateStore
	reads      atomic.Int64 // reads counts read calls on lease/ and observed/instance/
	failPrefix string       // failPrefix fails such reads; "" fails none
}

// observe counts a read of a node fact and returns the failure asked for.
func (counting *nodeReadStore) observe(key string) error {
	if strings.HasPrefix(key, types.ScanLeaseNodes) || strings.HasPrefix(key, types.ScanObservedInstances) {
		counting.reads.Add(1)
	}
	if counting.failPrefix != "" && strings.HasPrefix(key, counting.failPrefix) {
		return errors.New("store unavailable")
	}
	return nil
}

// Get reads through observe.
func (counting *nodeReadStore) Get(ctx context.Context, key string) (*store.Fact, error) {
	if readError := counting.observe(key); readError != nil {
		return nil, readError
	}
	return counting.StateStore.Get(ctx, key)
}

// Scan reads through observe.
func (counting *nodeReadStore) Scan(ctx context.Context, prefix string) ([]store.Fact, error) {
	if readError := counting.observe(prefix); readError != nil {
		return nil, readError
	}
	return counting.StateStore.Scan(ctx, prefix)
}

// ScanPrefixesAtOneRevision reads through observe, one read for all its prefixes.
func (counting *nodeReadStore) ScanPrefixesAtOneRevision(ctx context.Context, prefixes []string) (*store.ScanResult, error) {
	if readError := counting.observe(prefixes[0]); readError != nil {
		return nil, readError
	}
	return counting.StateStore.ScanPrefixesAtOneRevision(ctx, prefixes)
}

// silentFixture is a proxy on node-1 with a cookie-sticky gate and two backends: db-0 on node-2, db-1 on node-3.
type silentFixture struct {
	t           *testing.T
	memoryStore *store.MemoryStore // memoryStore holds the facts
	counting    *nodeReadStore     // counting is what the proxy reads through
	proxy       *UserSpaceProxy    // proxy is under test
	currentTime time.Time          // currentTime is the proxy's clock
	addresses   map[string]string  // addresses maps instance ID to its backend's address
}

// newSilentFixture starts the backends and seeds the facts, with every node heartbeating.
func newSilentFixture(t *testing.T) *silentFixture {
	t.Helper()
	fixture := &silentFixture{t: t, memoryStore: store.NewMemoryStore(), currentTime: time.Now(), addresses: map[string]string{}}
	t.Cleanup(func() { _ = fixture.memoryStore.Close() })
	resolver := &mockResolver{endpoints: map[string][]types.Endpoint{}}
	for instanceID, nodeID := range map[string]string{"db-0": "node-2", "db-1": "node-3"} {
		backend := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
			_, _ = writer.Write([]byte(instanceID))
		}))
		t.Cleanup(backend.Close)
		host, port := parseHostPort(backend.URL)
		fixture.addresses[instanceID] = host + ":" + strconv.Itoa(port)
		resolver.endpoints["db"] = append(resolver.endpoints["db"], types.Endpoint{Service: "db", InstanceID: instanceID, IP: host, Port: port})
		fixture.put(types.KeyObservedInstanceNode(instanceID), nodeID)
		fixture.heartbeat(nodeID, 0)
	}
	fixture.put(types.KeyDesiredRouteHost("gate"), gateHostName)
	fixture.put(types.KeyDesiredRouteService("gate"), "db")
	fixture.put("desired/route/gate/sticky", "cookie")
	fixture.counting = &nodeReadStore{StateStore: fixture.memoryStore}
	fixture.proxy = NewUserSpaceProxy(resolver, ":0", fixture.counting)
	fixture.proxy.timeNow = func() time.Time { return fixture.currentTime }
	fixture.proxy.SetLocalNodeID("node-1")
	return fixture
}

// put writes one fact.
func (fixture *silentFixture) put(key string, value string) {
	fixture.t.Helper()
	if _, putError := fixture.memoryStore.Put(context.Background(), key, []byte(value)); putError != nil {
		fixture.t.Fatal(putError)
	}
}

// heartbeat records that the node's last heartbeat is age old.
func (fixture *silentFixture) heartbeat(nodeID string, age time.Duration) {
	fixture.put(types.KeyLeaseNode(nodeID), strconv.FormatInt(fixture.currentTime.Add(-age).UnixMilli(), 10))
}

// request sends one request with a sticky cookie for the instance ("" none), over HTTPS when secure.
func (fixture *silentFixture) request(stickyInstance string, secure bool) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Host = gateHostName
	if secure {
		request.TLS = &tls.ConnectionState{ServerName: gateHostName}
	}
	if stickyInstance != "" {
		request.Header.Set("Cookie", stickyCookiePrefix+"db="+fixture.addresses[stickyInstance])
	}
	recorder := httptest.NewRecorder()
	fixture.proxy.ServeHTTP(recorder, request)
	return recorder
}

// TestGateProxyLeavesOutSilentNodes: the gate listener sends no request to an instance on a node without a
// heartbeat, over HTTP and over HTTPS, with or without a sticky cookie (M356, correctness finding C1).
func TestGateProxyLeavesOutSilentNodes(t *testing.T) {
	for name, secure := range map[string]bool{"http": false, "https": true} {
		t.Run(name, func(t *testing.T) {
			fixture := newSilentFixture(t)
			fixture.heartbeat("node-2", time.Hour)

			first := fixture.request("db-0", secure)
			if first.Body.String() != "db-1" {
				t.Fatalf("pinned to the silent node's instance: %d %q, want db-1", first.Code, first.Body.String())
			}
			cookies := first.Result().Cookies()
			if len(cookies) != 1 || cookies[0].Value != fixture.addresses["db-1"] {
				t.Errorf("new cookie %v, want %s", cookies, fixture.addresses["db-1"])
			}
			for range 4 {
				if got := fixture.request("", secure).Body.String(); got != "db-1" {
					t.Errorf("without a cookie: %q, want db-1", got)
				}
			}

			fixture.currentTime = fixture.currentTime.Add(2 * time.Second)
			fixture.heartbeat("node-2", 0)
			if got := fixture.request("db-0", secure).Body.String(); got != "db-0" {
				t.Errorf("node back: %q, want db-0", got)
			}
		})
	}
}

// TestGateProxyKeepsBackends: a node that cannot be told silent keeps its backend (M356, C1).
func TestGateProxyKeepsBackends(t *testing.T) {
	for _, testCase := range []struct {
		name    string                       // name of the case
		arrange func(fixture *silentFixture) // arrange prepares the facts
	}{
		{name: "local node", arrange: func(fixture *silentFixture) {
			fixture.put(types.KeyObservedInstanceNode("db-0"), "node-1")
			fixture.heartbeat("node-1", time.Hour)
		}},
		{name: "instance with no known node", arrange: func(fixture *silentFixture) {
			_ = fixture.memoryStore.Delete(context.Background(), types.KeyObservedInstanceNode("db-0"))
			fixture.heartbeat("node-2", time.Hour)
		}},
		{name: "node with no heartbeat fact", arrange: func(fixture *silentFixture) {
			_ = fixture.memoryStore.Delete(context.Background(), types.KeyLeaseNode("node-2"))
		}},
		{name: "heartbeats unreadable", arrange: func(fixture *silentFixture) {
			fixture.heartbeat("node-2", time.Hour)
			fixture.counting.failPrefix = types.ScanLeaseNodes
		}},
		{name: "instance node unreadable", arrange: func(fixture *silentFixture) {
			fixture.heartbeat("node-2", time.Hour)
			fixture.counting.failPrefix = types.ScanObservedInstances
		}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newSilentFixture(t)
			testCase.arrange(fixture)
			if got := fixture.request("db-0", false).Body.String(); got != "db-0" {
				t.Errorf("got %q, want db-0", got)
			}
		})
	}
}

// TestGateProxyAllBackendsSilent: with every backend on a silent node the answer is 503 at once; a service
// with warm-zero is not activated and nothing is written (M356, C1).
func TestGateProxyAllBackendsSilent(t *testing.T) {
	fixture := newSilentFixture(t)
	fixture.put(types.KeyDesiredServiceScaleIdleTimeout("db"), "60s")
	fixture.heartbeat("node-2", time.Hour)
	fixture.heartbeat("node-3", time.Hour)
	revisionBefore, scanError := fixture.memoryStore.ScanWithRevision(context.Background(), "")
	if scanError != nil {
		t.Fatal(scanError)
	}

	response := fixture.request("db-0", false)

	if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), "without a heartbeat") {
		t.Errorf("got %d %q", response.Code, response.Body.String())
	}
	after, scanError := fixture.memoryStore.ScanWithRevision(context.Background(), "")
	if scanError != nil {
		t.Fatal(scanError)
	}
	if after.Revision != revisionBefore.Revision {
		t.Errorf("a fact was written: revision %d, was %d", after.Revision, revisionBefore.Revision)
	}
}

// TestGateProxyReadsNodeFactsOncePerSecond: concurrent requests share one reading of the node facts (M356, C1).
func TestGateProxyReadsNodeFactsOncePerSecond(t *testing.T) {
	fixture := newSilentFixture(t)
	fixture.heartbeat("node-2", time.Hour)
	var waitGroup sync.WaitGroup
	for range 100 {
		waitGroup.Add(1)
		go func() {
			defer waitGroup.Done()
			if got := fixture.request("db-0", false).Body.String(); got != "db-1" {
				t.Errorf("got %q, want db-1", got)
			}
		}()
	}
	waitGroup.Wait()
	// One scan of the heartbeats and one read of the nodes of the two instances.
	if reads := fixture.counting.reads.Load(); reads != 2 {
		t.Errorf("%d reads for 100 requests, want 2", reads)
	}
}
