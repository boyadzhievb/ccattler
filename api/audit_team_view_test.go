// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/tenant"
	"github.com/boyadzhievb/ccattler/types"
)

// newAuditViewServer returns an API server whose audit store holds the given
// entries and whose fact store holds the given facts.
func newAuditViewServer(t *testing.T, facts map[string]string, entries []security.AuditEntry) (*Server, *security.APIAuthorizer) {
	t.Helper()
	apiServer, apiAuthorizer, rawStore := newServicePrincipalServer(t, false)
	for factKey, factValue := range facts {
		if _, putError := rawStore.Put(context.Background(), factKey, []byte(factValue)); putError != nil {
			t.Fatal(putError)
		}
	}
	for entryIndex, entry := range entries {
		entryJSON, _ := json.Marshal(entry)
		if _, putError := rawStore.Put(context.Background(), fmt.Sprintf("%s/%020d", types.PrefixAudit, entryIndex+1), entryJSON); putError != nil {
			t.Fatal(putError)
		}
	}
	apiServer.SetAuditStore(rawStore)
	return apiServer, apiAuthorizer
}

// auditEntriesForTeam reads /api/audit as an audit reader of teamName
// (cluster-scope workload.read, team attribute) and returns "principal target"
// per entry, sorted.
func auditEntriesForTeam(t *testing.T, apiServer *Server, apiAuthorizer *security.APIAuthorizer, teamName string) []string {
	t.Helper()
	readerName := teamName + "-auditor"
	apiAuthorizer.Grant("user:"+readerName, security.CapabilityWorkloadRead, security.ScopeCluster)
	auditReader := security.Principal{Kind: security.PrincipalKindUser, Name: readerName,
		Attributes: []security.Attribute{{Key: "team", Value: teamName}}}
	request := httptest.NewRequest(http.MethodGet, "/api/audit", nil)
	recorder := httptest.NewRecorder()
	apiServer.handleAudit(recorder, request.WithContext(security.WithPrincipalStruct(request.Context(), auditReader)))
	if recorder.Code != http.StatusOK {
		t.Fatalf("audit as team %s: HTTP %d %s", teamName, recorder.Code, recorder.Body.String())
	}
	var entries []security.AuditEntry
	_ = json.Unmarshal(recorder.Body.Bytes(), &entries)
	var entryLines []string
	for _, entry := range entries {
		entryLines = append(entryLines, entry.Principal+" "+entry.Target)
	}
	slices.Sort(entryLines)
	return entryLines
}

// TestAuditMatchesOwnPrincipalsByWholeSegment: spec service-ownership, "A
// team sees its own principals' actions on other services". web is owned by
// payments; frontend's audit reader gets only service:frontend/ci's entry,
// never frontend-admin's or notfrontend's; payments' gets all three.
func TestAuditMatchesOwnPrincipalsByWholeSegment(t *testing.T) {
	webImageKey := types.KeyDesiredServiceImage("web")
	var entries []security.AuditEntry
	for _, principalName := range []string{"service:frontend/ci", "service:frontend-admin/ci", "user:notfrontend"} {
		entries = append(entries, security.AuditEntry{Principal: principalName, Action: "apply", Target: webImageKey, Decision: "DENY"})
	}
	apiServer, apiAuthorizer := newAuditViewServer(t, map[string]string{
		types.KeyDesiredService("web"): "", types.KeyDesiredServiceOwner("web"): "payments",
	}, entries)
	if frontendEntries := auditEntriesForTeam(t, apiServer, apiAuthorizer, "frontend"); !slices.Equal(frontendEntries, []string{"service:frontend/ci " + webImageKey}) {
		t.Errorf("frontend audit reader got %v, want only service:frontend/ci's entry", frontendEntries)
	}
	if paymentsEntries := auditEntriesForTeam(t, apiServer, apiAuthorizer, "payments"); len(paymentsEntries) != 3 {
		t.Errorf("payments audit reader got %v, want all three entries about its web", paymentsEntries)
	}
}

// TestAuditFixedTargetsAreNeverServices: spec service-ownership, "Fixed audit
// targets are never services". Services dsl and cluster are owned by
// payments; user:frontend/bob's entries with targets dsl and cluster go to
// frontend's audit reader, not payments'. The policy gate's quota and
// security denials name service/{name}.
func TestAuditFixedTargetsAreNeverServices(t *testing.T) {
	apiServer, apiAuthorizer := newAuditViewServer(t, map[string]string{
		types.KeyDesiredService("dsl"): "", types.KeyDesiredServiceOwner("dsl"): "payments",
		types.KeyDesiredService("cluster"): "", types.KeyDesiredServiceOwner("cluster"): "payments",
	}, []security.AuditEntry{
		{Principal: "user:frontend/bob", Action: "apply", Target: "dsl", Decision: "DENY"},
		{Principal: "user:frontend/bob", Action: "workload.read", Target: "cluster", Decision: "DENY"},
	})
	if paymentsEntries := auditEntriesForTeam(t, apiServer, apiAuthorizer, "payments"); len(paymentsEntries) != 0 {
		t.Errorf("payments audit reader got %v; dsl and cluster targets are not its services", paymentsEntries)
	}
	if frontendEntries := auditEntriesForTeam(t, apiServer, apiAuthorizer, "frontend"); len(frontendEntries) != 2 {
		t.Errorf("frontend audit reader got %v, want both of frontend/bob's entries", frontendEntries)
	}

	ctx := context.Background()
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	_, _ = factStore.Put(ctx, types.KeyDesiredTenant("payments"), []byte(""))
	_, _ = factStore.Put(ctx, types.KeyDesiredTenantQuotaInstances("payments"), []byte("1"))
	_, _ = factStore.Put(ctx, types.KeyDesiredTenant("leaving"), []byte(""))
	_, _ = factStore.Put(ctx, types.KeyDesiredTenantState("leaving"), []byte(string(tenant.TenantDeleting)))
	registry := tenant.NewTenantRegistry(factStore)
	auditLog := security.NewInMemoryAuditLog(10)
	gate := tenant.NewPolicyGate(factStore, registry, tenant.NewQuotaAdmission(factStore, registry), nil, auditLog)
	for serviceName, configuration := range map[string]string{
		"checkout": "service checkout {\n  image nginx:1.28\n  instances 5\n  owner payments\n}\n",
		"web":      "service web {\n  image nginx:1.28\n  instances 1\n  owner leaving\n}\n",
	} {
		if gateResult, gateError := gate.Evaluate(ctx, "user:alice", configuration, nil); gateError != nil || gateResult.Allowed {
			t.Fatalf("%s: gate %+v (error %v), want a denial", serviceName, gateResult, gateError)
		}
	}
	var deniedTargets []string
	for _, entry := range auditLog.Entries() {
		if entry.Decision == "DENY" {
			deniedTargets = append(deniedTargets, entry.Target)
		}
	}
	slices.Sort(deniedTargets)
	if !slices.Equal(deniedTargets, []string{"service/checkout", "service/web"}) {
		t.Errorf("gate denial targets %v, want [service/checkout service/web]", deniedTargets)
	}
}
