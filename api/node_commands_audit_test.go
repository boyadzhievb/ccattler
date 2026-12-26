// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// TestNodeCommandsAreAudited: the persistent audit log says who did what to which node, one entry per
// command, allowed when carried out and denied with the status when refused or failed (M370).
func TestNodeCommandsAreAudited(t *testing.T) {
	for _, testCase := range []struct {
		name     string // name of the request.
		command  string // command is drain, disable or enable.
		body     string // body is the request body.
		broken   bool   // broken makes every write fail.
		target   string // target is the audited node.
		decision string // decision is the audited decision.
		outcome  string // outcome is the audited status of a refusal.
	}{
		{name: "drain", command: "drain", body: `{"node_id":"node-1"}`, target: "node-1", decision: security.AuditDecisionAllow},
		{name: "disable", command: "disable", body: `{"node_id":"node-1"}`, target: "node-1", decision: security.AuditDecisionAllow},
		{name: "enable", command: "enable", body: `{"node_id":"node-1"}`, target: "node-1", decision: security.AuditDecisionAllow},
		{name: "unknown_node", command: "drain", body: `{"node_id":"node-9"}`, target: "node-9",
			decision: security.AuditDecisionDeny, outcome: "http_404"},
		{name: "no_node", command: "disable", body: `{}`, decision: security.AuditDecisionDeny, outcome: "http_400"},
		{name: "failed_write", command: "disable", body: `{"node_id":"node-1"}`, broken: true, target: "node-1",
			decision: security.AuditDecisionDeny, outcome: "http_500"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			factStore := newNodeCommandStore(t, types.NodeAlive, "")
			// The log persists in the background; the store says when each entry is in.
			auditStore := signallingStore{StateStore: factStore, written: make(chan struct{}, 8)}
			auditLog := security.NewStoreBackedAuditLog(auditStore, types.DefaultEventLogMaxEvents)
			apiServer := NewServer(&hookedNodeStore{StateStore: factStore, failWrites: testCase.broken})
			configureTestAuth(apiServer)
			apiServer.apiAuthorizer.SetAuditLogger(auditLog)
			testServer := httptest.NewServer(apiServer.Handler())
			defer testServer.Close()

			response, postError := http.Post(testServer.URL+"/api/node/"+testCase.command, "application/json", strings.NewReader(testCase.body))
			if postError != nil {
				t.Fatal(postError)
			}
			_ = response.Body.Close()

			// One entry per command: the in-memory log is filled at once, the store after it.
			for range auditLog.Entries() {
				select {
				case <-auditStore.written:
				case <-time.After(5 * time.Second):
					t.Fatal("an audit entry was not persisted")
				}
			}
			entries := persistedNodeAudit(t, factStore)
			if len(entries) != 1 {
				t.Fatalf("entries %+v, want one", entries)
			}
			entry := entries[0]
			if entry.Principal != "user:test-admin" || entry.Action != "node-"+testCase.command || entry.Target != testCase.target ||
				entry.Decision != testCase.decision || entry.Policy != testCase.outcome {
				t.Errorf("entry %+v", entry)
			}
		})
	}
}

// signallingStore reports every finished write on written.
type signallingStore struct {
	store.StateStore
	written chan struct{} // written gets one value per Put.
}

// Put writes, then signals.
func (signalling signallingStore) Put(ctx context.Context, key string, value []byte) (int64, error) {
	revision, putError := signalling.StateStore.Put(ctx, key, value)
	signalling.written <- struct{}{}
	return revision, putError
}

// persistedNodeAudit returns the stored audit entries of node commands.
func persistedNodeAudit(t *testing.T, factStore store.StateStore) []security.AuditEntry {
	t.Helper()
	facts, scanError := factStore.Scan(t.Context(), types.PrefixAudit+"/")
	if scanError != nil {
		t.Fatal(scanError)
	}
	var entries []security.AuditEntry
	for _, fact := range facts {
		var entry security.AuditEntry
		if json.Unmarshal(fact.Value, &entry) == nil && strings.HasPrefix(entry.Action, "node-") {
			entries = append(entries, entry)
		}
	}
	return entries
}
