// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// auditedServerMaxEntries is the in-memory size of the test audit log; far
// above what one test writes, so its length counts every entry written.
const auditedServerMaxEntries = 10000

// newProductionWiredAuditServer returns an API server wired like
// configureAndStartAPIServer: its fact store is an AuthorizedStore over a
// memory store with a store-backed audit log, and the audit store, watch
// multiplexer and owner lookups use the raw store. checkout is owned by payments.
func newProductionWiredAuditServer(t *testing.T) (*Server, *security.APIAuthorizer, *security.StoreBackedAuditLog) {
	t.Helper()
	rawStore := store.NewMemoryStore()
	t.Cleanup(func() { rawStore.Close() })
	ctx := context.Background()
	for factKey, factValue := range map[string]string{
		types.KeyDesiredService("checkout"): "", types.KeyDesiredServiceImage("checkout"): "checkout:v1",
		types.KeyDesiredServiceOwner("checkout"): "payments",
	} {
		if _, putError := rawStore.Put(ctx, factKey, []byte(factValue)); putError != nil {
			t.Fatal(putError)
		}
	}
	rbacAuthorizer := security.NewRBACAuthorizer()
	for _, builtinRole := range security.BuiltinRoles() {
		rbacAuthorizer.AddRole(builtinRole)
	}
	rbacAuthorizer.BindRole(security.RoleBinding{Principal: security.APIServerPrincipal, RoleName: "api-server"})
	auditLog := security.NewStoreBackedAuditLog(rawStore, auditedServerMaxEntries)
	authorizedStore := security.NewAuthorizedStore(rawStore, rbacAuthorizer, auditLog)
	authorizedStore.SetServicePrincipal(security.APIServerPrincipal)

	apiAuthorizer := security.NewAPIAuthorizer()
	apiServer := NewServer(authorizedStore)
	apiServer.SetAPIAuthorizer(apiAuthorizer)
	apiServer.SetServiceOwnerStore(rawStore)
	apiServer.SetAuditStore(rawStore)
	apiServer.SetWatchMultiplexer(NewWatchMultiplexer(rawStore))
	return apiServer, apiAuthorizer, auditLog
}

// principalHandler serves the API as the given principal, as the
// authenticator chain would after a successful login.
func principalHandler(apiServer *Server, principal security.Principal) http.Handler {
	return http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		principalContext := security.WithPrincipalStruct(request.Context(), principal)
		principalContext = security.WithPrincipal(principalContext, string(principal.Kind)+":"+principal.Name)
		apiServer.Handler().ServeHTTP(responseWriter, request.WithContext(principalContext))
	})
}

// auditEntriesSince returns "action target" for each audit entry logged after
// the first entriesBefore entries.
func auditEntriesSince(auditLog *security.StoreBackedAuditLog, entriesBefore int) []string {
	var entryLines []string
	for _, entry := range auditLog.Entries()[entriesBefore:] {
		entryLines = append(entryLines, entry.Action+" "+entry.Target)
	}
	return entryLines
}

// openAuditFollowStream opens /api/audit?follow=true on testServer and
// returns the targets of the delivered entries, one per entry, in order.
func openAuditFollowStream(t *testing.T, ctx context.Context, testServer *httptest.Server) <-chan string {
	t.Helper()
	followRequest, _ := http.NewRequestWithContext(ctx, http.MethodGet, testServer.URL+"/api/audit?follow=true", nil)
	followResponse, followError := http.DefaultClient.Do(followRequest)
	if followError != nil {
		t.Fatal(followError)
	}
	if followResponse.StatusCode != http.StatusOK {
		t.Fatalf("audit follow: HTTP %d", followResponse.StatusCode)
	}
	deliveredTargets := make(chan string, auditedServerMaxEntries)
	go func() {
		defer followResponse.Body.Close()
		defer close(deliveredTargets)
		eventScanner := bufio.NewScanner(followResponse.Body)
		for eventScanner.Scan() {
			eventData, isData := strings.CutPrefix(eventScanner.Text(), "data: ")
			if !isData {
				continue
			}
			var entry security.AuditEntry
			if json.Unmarshal([]byte(eventData), &entry) == nil {
				deliveredTargets <- entry.Target
			}
		}
	}()
	return deliveredTargets
}

// awaitDeliveredTarget reads the follow stream until wantTarget arrives and
// fails if the stream ends first (the request context bounds the wait).
func awaitDeliveredTarget(t *testing.T, deliveredTargets <-chan string, wantTarget string) {
	t.Helper()
	for deliveredTarget := range deliveredTargets {
		if deliveredTarget == wantTarget {
			return
		}
	}
	t.Fatalf("audit follow stream ended before delivering %s", wantTarget)
}

// TestAuditFollowOwnerLookupsWriteNoAuditEntries: spec service-ownership,
// "Following the audit log writes no audit entries". A payments audit reader
// follows the log; alice reads a checkout key and then a second one. Each
// read's entry is delivered and the log grows by exactly those two entries:
// filtering the stream reads checkout's owner without auditing it, so no
// owner-read entry is written and filtered in turn. One-shot audit, state
// and watch reads by team readers add only their own request's entries.
func TestAuditFollowOwnerLookupsWriteNoAuditEntries(t *testing.T) {
	apiServer, apiAuthorizer, auditLog := newProductionWiredAuditServer(t)
	apiAuthorizer.Grant("user:payments-auditor", security.CapabilityWorkloadRead, security.ScopeCluster)
	apiAuthorizer.Grant("user:alice", security.CapabilityWorkloadRead, security.ScopeCluster)
	apiAuthorizer.Grant("user:pat", security.CapabilityWorkloadRead, security.TeamScope("payments"))
	auditReader := security.Principal{Kind: security.PrincipalKindUser, Name: "payments-auditor",
		Attributes: []security.Attribute{{Key: "team", Value: "payments"}}}
	followServer := httptest.NewServer(principalHandler(apiServer, auditReader))
	defer followServer.Close()
	followContext, cancelFollow := context.WithTimeout(context.Background(), ownershipWatchTimeout)
	defer cancelFollow()

	deliveredTargets := openAuditFollowStream(t, followContext, followServer)
	entriesBeforeSeed := len(auditLog.Entries())
	imageKey, serviceKey := types.KeyDesiredServiceImage("checkout"), types.KeyDesiredService("checkout")
	for _, seedKey := range []string{imageKey, serviceKey} {
		if seedResponse := serveAsUser(apiServer, "alice", http.MethodGet, "/api/state?key="+seedKey, ""); seedResponse.Code != http.StatusOK {
			t.Fatalf("seed read of %s: HTTP %d %s", seedKey, seedResponse.Code, seedResponse.Body.String())
		}
		awaitDeliveredTarget(t, deliveredTargets, seedKey)
	}
	// Both entries were delivered, so the stream filtered both: every owner
	// read it made is in the in-memory log by now.
	if followEntries := auditEntriesSince(auditLog, entriesBeforeSeed); !slices.Equal(followEntries, []string{"get " + imageKey, "get " + serviceKey}) {
		t.Errorf("following the audit log: entries written %d, want exactly the two seed reads: %v", len(followEntries), followEntries)
	}
	cancelFollow()

	ownerKey := types.KeyDesiredServiceOwner("checkout")
	for _, readerRequest := range []struct {
		description string   // description names the request in failures
		readerName  string   // readerName is the user making the request
		path        string   // path is the request path
		wantEntries []string // wantEntries are the request's own entries ("action target")
	}{
		{"one-shot audit", "payments-auditor", "/api/audit", nil},
		{"state key read", "pat", "/api/state?key=" + imageKey, []string{"get " + imageKey}},
		{"state scan", "pat", "/api/state?prefix=" + imageKey, []string{"scan " + imageKey}},
	} {
		entriesBefore := len(auditLog.Entries())
		readerResponse := httptest.NewRecorder()
		readerPrincipal := security.Principal{Kind: security.PrincipalKindUser, Name: readerRequest.readerName,
			Attributes: []security.Attribute{{Key: "team", Value: "payments"}}}
		principalHandler(apiServer, readerPrincipal).ServeHTTP(readerResponse, httptest.NewRequest(http.MethodGet, readerRequest.path, nil))
		if readerResponse.Code != http.StatusOK || !strings.Contains(readerResponse.Body.String(), imageKey) {
			t.Errorf("%s: HTTP %d, want 200 with checkout's image: %s", readerRequest.description, readerResponse.Code, readerResponse.Body.String())
		}
		if newEntries := auditEntriesSince(auditLog, entriesBefore); !slices.Equal(newEntries, readerRequest.wantEntries) {
			t.Errorf("%s: entries written %v, want only %v (no read of %s)", readerRequest.description, newEntries, readerRequest.wantEntries, ownerKey)
		}
	}

	// A team watch reads the owners under its prefix before the stream opens;
	// the multiplexer subscription itself writes no entry.
	entriesBeforeWatch := len(auditLog.Entries())
	watchServer := httptest.NewServer(principalHandler(apiServer, security.Principal{Kind: security.PrincipalKindUser, Name: "pat"}))
	defer watchServer.Close()
	watchContext, cancelWatch := context.WithTimeout(context.Background(), ownershipWatchTimeout)
	defer cancelWatch()
	watchRequest, _ := http.NewRequestWithContext(watchContext, http.MethodGet, watchServer.URL+"/api/watch?prefix=desired/service/", nil)
	watchResponse, watchError := http.DefaultClient.Do(watchRequest)
	if watchError != nil {
		t.Fatal(watchError)
	}
	defer watchResponse.Body.Close()
	if watchResponse.StatusCode != http.StatusOK {
		t.Fatalf("team watch: HTTP %d", watchResponse.StatusCode)
	}
	if watchEntries := auditEntriesSince(auditLog, entriesBeforeWatch); len(watchEntries) != 0 {
		t.Errorf("team watch: entries written %v, want none", watchEntries)
	}
}
