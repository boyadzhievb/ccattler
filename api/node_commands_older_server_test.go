// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// reportScanFails fails every scan of the server reports.
type reportScanFails struct{ store.StateStore }

// Scan fails for the reports.
func (failing reportScanFails) Scan(ctx context.Context, prefix string) ([]store.Fact, error) {
	if prefix == types.ScanObservedKeyringReplicas {
		return nil, errors.New("injected scan error")
	}
	return failing.StateStore.Scan(ctx, prefix)
}

// postAsServer serves the command on a server named "cp-new" and returns status and body.
func postAsServer(t *testing.T, factStore store.StateStore, auditLog security.AuditLogger, command string) (int, string) {
	t.Helper()
	apiServer := NewServer(factStore)
	apiServer.SetServerNodeID("cp-new")
	configureTestAuth(apiServer)
	apiServer.apiAuthorizer.SetAuditLogger(auditLog)
	testServer := httptest.NewServer(apiServer.Handler())
	defer testServer.Close()
	served, postError := http.Post(testServer.URL+"/api/node/"+command, "application/json", strings.NewReader(`{"node_id":"node-1"}`))
	if postError != nil {
		t.Fatal(postError)
	}
	defer func() { _ = served.Body.Close() }()
	body, readError := io.ReadAll(served.Body)
	if readError != nil {
		t.Fatal(readError)
	}
	return served.StatusCode, string(body)
}

// TestNodeCommandRefusedBesideOlderServer: spec node-administration, "Node command during the upgrade".
func TestNodeCommandRefusedBesideOlderServer(t *testing.T) {
	const olderReport = `{"version":"1.121.1","active_kek_version":1,"legacy_key_state":"retired","root_check":"ok"}`
	for command := range commandDecisions {
		t.Run(command, func(t *testing.T) {
			factStore := seedOldStateNode(t, newMemoryNodeStore(t), "disabled")
			putNodeFact(t, factStore, types.KeyObservedKeyringReplica("cp-old"), olderReport)
			auditLog := security.NewInMemoryAuditLog(8)
			revision, _ := factStore.Revision(t.Context())

			status, body := postAsServer(t, apiServerRoleStore(factStore), auditLog, command)

			if status != http.StatusConflict || !strings.Contains(body, "cp-old") {
				t.Errorf("answer %d %s, want a conflict naming cp-old", status, body)
			}
			if after, _ := factStore.Revision(t.Context()); after != revision {
				t.Error("something was written")
			}
			assertLastAudit(t, auditLog, "node-"+command, security.AuditDecisionDeny, "http_409")
		})
	}
	t.Run("own_old_report", func(t *testing.T) {
		factStore := seedOldStateNode(t, newMemoryNodeStore(t), "disabled")
		putNodeFact(t, factStore, types.KeyObservedKeyringReplica("cp-new"), olderReport)
		if status, body := postAsServer(t, apiServerRoleStore(factStore), security.NewInMemoryAuditLog(8), "enable"); status != http.StatusOK {
			t.Errorf("answer %d %s", status, body)
		}
	})
	t.Run("reports_unreadable", func(t *testing.T) {
		factStore := seedOldStateNode(t, newMemoryNodeStore(t), "disabled")
		status, body := postAsServer(t, reportScanFails{factStore}, security.NewInMemoryAuditLog(8), "enable")
		if status != http.StatusInternalServerError || nodeFactValue(factStore, types.KeyObservedNodeState("node-1")) != "disabled" {
			t.Errorf("answer %d %s, want the store's error and nothing written", status, body)
		}
	})
}

// assertLastAudit fails unless the newest entry of the action has the decision and outcome.
func assertLastAudit(t *testing.T, auditLog *security.InMemoryAuditLog, action string, decision string, outcome string) {
	t.Helper()
	for _, entry := range auditLog.Entries() {
		if entry.Action == action && entry.Decision == decision && entry.Policy == outcome && entry.Target == "node-1" {
			return
		}
	}
	t.Errorf("no %s entry %s %s in %+v", action, decision, outcome, auditLog.Entries())
}
