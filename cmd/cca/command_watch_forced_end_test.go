// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package main_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/api"
	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
)

// missedEventWatchStore is a memory store whose every watch reports at once
// that events were missed, as a store overflow does.
type missedEventWatchStore struct {
	store.StateStore // StateStore serves every other call
}

// Watch returns a channel holding only an overflow signal.
func (missedEventStore missedEventWatchStore) Watch(context.Context, string, store.WatchOption) (<-chan store.Event, error) {
	eventChannel := make(chan store.Event, 1)
	eventChannel <- store.Event{Type: store.EventOverflow}
	return eventChannel, nil
}

// TestWatchReportsForcedTeamStreamEnd: spec service-ownership, "cca watch
// exits non-zero on a forced end". A real API server streams a team/payments
// watch whose store reports missed events; cca watch prints the server's
// reason and exits 1 instead of ending as if the stream were complete.
func TestWatchReportsForcedTeamStreamEnd(t *testing.T) {
	memoryStore := store.NewMemoryStore()
	defer memoryStore.Close()
	apiServer := api.NewServer(missedEventWatchStore{StateStore: memoryStore})
	apiAuthorizer := security.NewAPIAuthorizer()
	apiAuthorizer.Grant("user:pat", security.CapabilityWorkloadRead, security.TeamScope("payments"))
	apiServer.SetAPIAuthorizer(apiAuthorizer)
	teamReader := security.Principal{Kind: security.PrincipalKindUser, Name: "pat"}
	testServer := httptest.NewServer(http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		readerContext := security.WithPrincipal(security.WithPrincipalStruct(request.Context(), teamReader), "user:pat")
		apiServer.Handler().ServeHTTP(responseWriter, request.WithContext(readerContext))
	}))
	defer testServer.Close()

	environment := []string{"CCA_API=" + testServer.URL, "CCA_TOKEN=test-token", "HOME=" + t.TempDir()}
	_, stderrContent, exitCode := runCCAWithEnv(t, environment, "watch", "observed/instance/")
	if exitCode != 1 || !strings.Contains(stderrContent, "stream ended by the server: events may have been missed; reconnect") {
		t.Errorf("cca watch on a forced team stream end: exit %d stderr %q, want 1 and the reason", exitCode, stderrContent)
	}
}
