// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// ownershipWatchTimeout bounds how long a watch test waits for its events.
const ownershipWatchTimeout = 5 * time.Second

// ownershipAuditTargets are the audit entries seeded for the ownership
// tests: service-keyed facts and scale or gate targets service/{name} (a bare
// name is not a service target, review round 1 decision, task 11.4).
var ownershipAuditTargets = []string{
	types.KeyDesiredServiceImage("checkout"), "service/checkout",
	types.KeyDesiredServiceImage("web"), "service/web",
}

// newOwnershipServer returns a service-principal API server holding checkout
// (owner payments) and web (no owner), each with audit entries, and its raw store.
func newOwnershipServer(t *testing.T) (*Server, *security.APIAuthorizer, store.StateStore) {
	t.Helper()
	apiServer, apiAuthorizer, rawStore := newServicePrincipalServer(t, false)
	ctx := context.Background()
	for factKey, factValue := range map[string]string{
		types.KeyDesiredService("checkout"): "", types.KeyDesiredServiceImage("checkout"): "checkout:v1",
		types.KeyDesiredServiceOwner("checkout"): "payments",
		types.KeyDesiredService("web"):           "", types.KeyDesiredServiceImage("web"): "web:v1",
	} {
		if _, putError := rawStore.Put(ctx, factKey, []byte(factValue)); putError != nil {
			t.Fatal(putError)
		}
	}
	for entryIndex, auditTarget := range ownershipAuditTargets {
		entryJSON, _ := json.Marshal(security.AuditEntry{Principal: "user:alice", Action: "apply", Target: auditTarget, Decision: "allow"})
		if _, putError := rawStore.Put(ctx, fmt.Sprintf("%s/%020d", types.PrefixAudit, entryIndex+1), entryJSON); putError != nil {
			t.Fatal(putError)
		}
	}
	apiServer.SetAuditStore(rawStore)
	return apiServer, apiAuthorizer, rawStore
}

// readerView is what one reader got from state, status and audit.
type readerView struct {
	stateBody    string   // stateBody is the /api/state answer for desired/service/
	statusBody   string   // statusBody is the /api/status answer
	auditTargets []string // auditTargets are the targets of the audit entries returned
}

// readAsReader reads state and status as user:<readerName>, and the audit log
// as user:<readerName>-audit: /api/audit takes cluster-scope workload.read and
// filters by the principal's team attribute (auditTeam; "" = cluster.admin).
func readAsReader(t *testing.T, apiServer *Server, apiAuthorizer *security.APIAuthorizer, readerName string, auditTeam string) readerView {
	t.Helper()
	stateResponse := serveAsUser(apiServer, readerName, http.MethodGet, "/api/state?prefix=desired/service/", "")
	statusResponse := serveAsUser(apiServer, readerName, http.MethodGet, "/api/status", "")
	if stateResponse.Code != http.StatusOK || statusResponse.Code != http.StatusOK {
		t.Fatalf("%s: state HTTP %d, status HTTP %d", readerName, stateResponse.Code, statusResponse.Code)
	}
	auditPrincipal := security.Principal{Kind: security.PrincipalKindUser, Name: readerName + "-audit"}
	apiAuthorizer.Grant("user:"+auditPrincipal.Name, security.CapabilityWorkloadRead, security.ScopeCluster)
	if auditTeam == "" {
		apiAuthorizer.Grant("user:"+auditPrincipal.Name, security.CapabilityClusterAdmin, security.ScopeCluster)
	} else {
		auditPrincipal.Attributes = []security.Attribute{{Key: "team", Value: auditTeam}}
	}
	auditRequest := httptest.NewRequest(http.MethodGet, "/api/audit", nil)
	auditRecorder := httptest.NewRecorder()
	apiServer.handleAudit(auditRecorder, auditRequest.WithContext(security.WithPrincipalStruct(auditRequest.Context(), auditPrincipal)))
	var auditEntries []security.AuditEntry
	_ = json.Unmarshal(auditRecorder.Body.Bytes(), &auditEntries)
	view := readerView{stateBody: stateResponse.Body.String(), statusBody: statusResponse.Body.String()}
	for _, auditEntry := range auditEntries {
		view.auditTargets = append(view.auditTargets, auditEntry.Target)
	}
	slices.Sort(view.auditTargets)
	return view
}

// assertServiceVisibility checks that a reader got serviceName's desired
// facts (image value), status entry and audit entries exactly when wantVisible.
func assertServiceVisibility(t *testing.T, readerName string, view readerView, serviceName string, imageValue string, wantVisible bool) {
	t.Helper()
	if strings.Contains(view.stateBody, imageValue) != wantVisible {
		t.Errorf("%s: state shows %s = %v, want %v: %s", readerName, serviceName, !wantVisible, wantVisible, view.stateBody)
	}
	if strings.Contains(view.statusBody, `"`+serviceName+`"`) != wantVisible {
		t.Errorf("%s: status lists %s = %v, want %v: %s", readerName, serviceName, !wantVisible, wantVisible, view.statusBody)
	}
	assertAuditEntriesAbout(t, readerName, view, serviceName, wantVisible)
}

// assertAuditEntriesAbout checks that a reader got serviceName's audit
// entries (its image fact key and service/{name}) exactly when wantVisible.
func assertAuditEntriesAbout(t *testing.T, readerName string, view readerView, serviceName string, wantVisible bool) {
	t.Helper()
	for _, auditTarget := range []string{types.KeyDesiredServiceImage(serviceName), "service/" + serviceName} {
		if slices.Contains(view.auditTargets, auditTarget) != wantVisible {
			t.Errorf("%s: audit entry %s returned = %v, want %v (got %v)", readerName, auditTarget, !wantVisible, wantVisible, view.auditTargets)
		}
	}
}

// watchFactsAsUser opens /api/watch?prefix=desired/service/ as user:<readerName>,
// runs writeFacts once the stream is open, and returns the keys and values
// delivered until a fact with the value stopValue arrives (or the timeout).
func watchFactsAsUser(t *testing.T, apiServer *Server, readerName string, stopValue string, writeFacts func()) []string {
	t.Helper()
	testServer := httptest.NewServer(http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		userContext := security.WithPrincipalStruct(request.Context(), security.Principal{Kind: security.PrincipalKindUser, Name: readerName})
		apiServer.Handler().ServeHTTP(responseWriter, request.WithContext(security.WithPrincipal(userContext, "user:"+readerName)))
	}))
	defer testServer.Close()
	ctx, cancel := context.WithTimeout(context.Background(), ownershipWatchTimeout)
	defer cancel()
	watchRequest, _ := http.NewRequestWithContext(ctx, http.MethodGet, testServer.URL+"/api/watch?prefix=desired/service/", nil)
	watchResponse, watchError := http.DefaultClient.Do(watchRequest)
	if watchError != nil {
		t.Fatal(watchError)
	}
	defer watchResponse.Body.Close()
	writeFacts() // the handler subscribed before it flushed the headers
	var deliveredFacts []string
	eventScanner := bufio.NewScanner(watchResponse.Body)
	for eventScanner.Scan() {
		eventData, isData := strings.CutPrefix(eventScanner.Text(), "data: ")
		if !isData {
			continue
		}
		var watchEvent struct {
			Key   string `json:"key"`   // the fact key
			Value string `json:"value"` // the fact value
		}
		_ = json.Unmarshal([]byte(eventData), &watchEvent)
		deliveredFacts = append(deliveredFacts, watchEvent.Key+"="+watchEvent.Value)
		if watchEvent.Value == stopValue {
			break
		}
	}
	return deliveredFacts
}

// TestTeamReaderSeesServicesItsTenantOwns: spec service-ownership, "An owned
// flat service is visible to its team" and "Audit entries about a service
// follow its owner". The payments reader gets checkout's desired facts,
// status entry and watch events, and its payments audit reader (cluster-scope
// workload.read, team payments) checkout's audit entries; the frontend
// readers get none of them.
func TestTeamReaderSeesServicesItsTenantOwns(t *testing.T) {
	apiServer, apiAuthorizer, rawStore := newOwnershipServer(t)
	for _, teamName := range []string{"payments", "frontend"} {
		apiAuthorizer.Grant("user:"+teamName+"-reader", security.CapabilityWorkloadRead, security.TeamScope(teamName))
		view := readAsReader(t, apiServer, apiAuthorizer, teamName+"-reader", teamName)
		assertServiceVisibility(t, teamName+"-reader", view, "checkout", "checkout:v1", teamName == "payments")
		assertAuditEntriesAbout(t, teamName+"-reader", view, "web", false) // web has no owner: no team gets its entries

		stopValue := "stop-" + teamName
		deliveredFacts := watchFactsAsUser(t, apiServer, teamName+"-reader", stopValue, func() {
			_, _ = rawStore.Put(context.Background(), types.KeyDesiredServiceImage("checkout"), []byte("checkout:"+teamName))
			_, _ = rawStore.Put(context.Background(), types.KeyDesiredServiceOwner("orders"), []byte(teamName))
			_, _ = rawStore.Put(context.Background(), types.KeyDesiredServiceImage("orders"), []byte(stopValue))
		})
		checkoutEvent := types.KeyDesiredServiceImage("checkout") + "=checkout:" + teamName
		if slices.Contains(deliveredFacts, checkoutEvent) != (teamName == "payments") {
			t.Errorf("%s-reader: watch delivered %v; want checkout's event only for payments", teamName, deliveredFacts)
		}
	}
	// The cluster.admin audit reader gets both services' entries.
	apiAuthorizer.Grant("user:admin-reader", security.CapabilityWorkloadRead, security.ScopeCluster)
	adminView := readAsReader(t, apiServer, apiAuthorizer, "admin-reader", "")
	assertAuditEntriesAbout(t, "admin-reader", adminView, "checkout", true)
	assertAuditEntriesAbout(t, "admin-reader", adminView, "web", true)
}

// TestPlatformOwnedServiceVisibleOnlyAtClusterScope: spec service-ownership,
// "A platform-owned service is visible only at cluster scope" and "Audit
// entries about a service follow its owner". web has no owner: readers at
// team/payments and team/platform get none of its desired facts, status
// entry or watch events, and audit readers of team payments or platform none
// of its audit entries; the cluster reader and cluster.admin get them.
func TestPlatformOwnedServiceVisibleOnlyAtClusterScope(t *testing.T) {
	apiServer, apiAuthorizer, rawStore := newOwnershipServer(t)
	readerScopes := map[string]security.Scope{
		"payments-reader": security.TeamScope("payments"), "platform-reader": security.TeamScope("platform"), "cluster-reader": security.ScopeCluster,
	}
	auditTeams := map[string]string{"payments-reader": "payments", "platform-reader": "platform", "cluster-reader": ""}
	for _, readerName := range slices.Sorted(func(yield func(string) bool) {
		for readerName := range readerScopes {
			if !yield(readerName) {
				return
			}
		}
	}) {
		apiAuthorizer.Grant("user:"+readerName, security.CapabilityWorkloadRead, readerScopes[readerName])
		view := readAsReader(t, apiServer, apiAuthorizer, readerName, auditTeams[readerName])
		assertServiceVisibility(t, readerName, view, "web", "web:v1", readerName == "cluster-reader")
		// checkout is owned by payments: its entries go to the payments audit
		// reader and cluster.admin, never to team platform.
		assertAuditEntriesAbout(t, readerName, view, "checkout", readerName != "platform-reader")

		stopValue := "stop-" + readerName
		deliveredFacts := watchFactsAsUser(t, apiServer, readerName, stopValue, func() {
			_, _ = rawStore.Put(context.Background(), types.KeyDesiredServiceImage("web"), []byte("web:"+readerName))
			_, _ = rawStore.Put(context.Background(), types.KeyDesiredServiceOwner("orders"), []byte(auditTeams[readerName]))
			_, _ = rawStore.Put(context.Background(), types.KeyDesiredServiceImage("orders"), []byte(stopValue))
		})
		webEvent := types.KeyDesiredServiceImage("web") + "=web:" + readerName
		if slices.Contains(deliveredFacts, webEvent) != (readerName == "cluster-reader") {
			t.Errorf("%s: watch delivered %v; want web's event only for the cluster reader", readerName, deliveredFacts)
		}
	}
}

// TestTeamScopedGrantCannotReadAuditLog: spec service-ownership, "A
// team-scoped grant cannot read the audit log" (decision A, task 8.7). A
// reader whose only grant is workload.read at team/payments, even with the
// team attribute payments, gets 403 and no entry, with and without follow.
func TestTeamScopedGrantCannotReadAuditLog(t *testing.T) {
	apiServer, apiAuthorizer, _ := newOwnershipServer(t)
	apiAuthorizer.Grant("user:pat", security.CapabilityWorkloadRead, security.TeamScope("payments"))
	teamReader := security.Principal{Kind: security.PrincipalKindUser, Name: "pat",
		Attributes: []security.Attribute{{Key: "team", Value: "payments"}}}
	for _, auditPath := range []string{"/api/audit", "/api/audit?follow=true"} {
		// The timeout ends a follow stream that a regression would open.
		requestContext, cancelRequest := context.WithTimeout(context.Background(), ownershipWatchTimeout)
		requestContext = security.WithPrincipal(security.WithPrincipalStruct(requestContext, teamReader), "user:pat")
		recorder := httptest.NewRecorder()
		apiServer.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, auditPath, nil).WithContext(requestContext))
		cancelRequest()
		if recorder.Code != http.StatusForbidden {
			t.Errorf("%s as team/payments reader: HTTP %d, want 403", auditPath, recorder.Code)
		}
		for _, auditTarget := range ownershipAuditTargets {
			if strings.Contains(recorder.Body.String(), auditTarget+`"`) {
				t.Errorf("%s as team/payments reader returned entry %s: %s", auditPath, auditTarget, recorder.Body.String())
			}
		}
	}
}

// TestWatchFollowsOwnerChange: spec service-ownership, "The owner changes
// during a watch". A payments watch gets checkout's facts while payments owns
// it, and none written after its owner changes to frontend.
func TestWatchFollowsOwnerChange(t *testing.T) {
	apiServer, apiAuthorizer, rawStore := newOwnershipServer(t)
	apiAuthorizer.Grant("user:pat", security.CapabilityWorkloadRead, security.TeamScope("payments"))
	ctx := context.Background()
	deliveredFacts := watchFactsAsUser(t, apiServer, "pat", "stop", func() {
		_, _ = rawStore.Put(ctx, types.KeyDesiredServiceImage("checkout"), []byte("checkout:before"))
		_, _ = rawStore.Put(ctx, types.KeyDesiredServiceOwner("checkout"), []byte("frontend"))
		_, _ = rawStore.Put(ctx, types.KeyDesiredServiceImage("checkout"), []byte("checkout:after"))
		_, _ = rawStore.Put(ctx, types.KeyDesiredServiceOwner("orders"), []byte("payments"))
		_, _ = rawStore.Put(ctx, types.KeyDesiredServiceImage("orders"), []byte("stop"))
	})
	if !slices.Contains(deliveredFacts, types.KeyDesiredServiceImage("checkout")+"=checkout:before") {
		t.Errorf("payments watch missed checkout's fact while payments owned it: %v", deliveredFacts)
	}
	if slices.Contains(deliveredFacts, types.KeyDesiredServiceImage("checkout")+"=checkout:after") {
		t.Errorf("payments watch got checkout's fact written after its owner changed to frontend: %v", deliveredFacts)
	}
	if !slices.Contains(deliveredFacts, types.KeyDesiredServiceImage("orders")+"=stop") {
		t.Errorf("payments watch ended before the last event (timeout %s): %v", ownershipWatchTimeout, deliveredFacts)
	}
}
