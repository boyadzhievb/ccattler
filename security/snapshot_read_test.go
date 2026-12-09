// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package security

import (
	"context"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
)

// countAuditEntries counts the audit entries with the given decision and target.
func countAuditEntries(entries []AuditEntry, decision, target string) int {
	matchingEntries := 0
	for _, entry := range entries {
		if entry.Decision == decision && entry.Action == "scan" && entry.Target == target {
			matchingEntries++
		}
	}
	return matchingEntries
}

// TestAuthorizedStoreScanPrefixesChecksEveryPrefix asserts the authorized
// snapshot read checks every prefix: one denied prefix refuses the whole read,
// returns no facts and audits the denial; an allowed read returns the facts
// and audits each prefix as allowed (M265).
func TestAuthorizedStoreScanPrefixesChecksEveryPrefix(t *testing.T) {
	ctx := context.Background()
	memoryStore := store.NewMemoryStore()
	defer memoryStore.Close()
	memoryStore.Put(ctx, "desired/service/web/image", []byte("nginx"))
	memoryStore.Put(ctx, "auth/user/alice", []byte("secret-hash"))

	authorizer := NewRBACAuthorizer()
	authorizer.AddRole(Role{Name: "desired-reader", Rules: []Rule{
		{KeyPrefix: "desired/", Operations: []Permission{PermissionRead}},
	}})
	authorizer.BindRole(RoleBinding{Principal: "controller:reader", RoleName: "desired-reader"})
	auditLog := NewInMemoryAuditLog(100)
	authorizedStore := NewAuthorizedStore(memoryStore, authorizer, auditLog)
	readerContext := WithPrincipal(ctx, "controller:reader")

	deniedResult, deniedError := authorizedStore.ScanPrefixesAtOneRevision(readerContext, []string{"desired/", "auth/"})
	if deniedError == nil {
		t.Fatalf("a read including a denied prefix must be refused, got %d facts", len(deniedResult.Facts))
	}
	if deniedResult != nil {
		t.Fatalf("a refused read returned a result: %+v", deniedResult)
	}
	if denials := countAuditEntries(auditLog.Entries(), AuditDecisionDeny, "auth/"); denials != 1 {
		t.Fatalf("expected the denied prefix audited once, got %d", denials)
	}

	allowedResult, allowedError := authorizedStore.ScanPrefixesAtOneRevision(readerContext, []string{"desired/"})
	if allowedError != nil {
		t.Fatalf("an allowed read failed: %v", allowedError)
	}
	if len(allowedResult.Facts) != 1 || allowedResult.Facts[0].Key != "desired/service/web/image" {
		t.Fatalf("expected the desired fact, got %+v", allowedResult.Facts)
	}
	if allowed := countAuditEntries(auditLog.Entries(), AuditDecisionAllow, "desired/"); allowed != 1 {
		t.Fatalf("expected the allowed read audited once, got %d", allowed)
	}
}
