// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// node_debug_log_stream_test.go: spec service-ownership, "A log stream ends
// when access to its instance ends" (M311 D3). A real HTTP server with user
// tokens and the shortened re-check interval of the M216 harness; the
// recording agent streams numbered log lines for checkout-a1.

const (
	// logStreamEndMargin is the time on top of one jittered re-check interval
	// that a cut may take to reach the client.
	logStreamEndMargin = 2 * time.Second
	// logStreamLinesWait bounds waiting for log lines the agent has written.
	logStreamLinesWait = 3 * time.Second
	// logStreamAuditCapacity is the in-memory audit log size of the tests.
	logStreamAuditCapacity = 1000
	// logStreamReadsCapacity is the buffer of the channel that carries the client's reads.
	logStreamReadsCapacity = 1000
	// logStreamReadBufferBytes is the client's read buffer.
	logStreamReadBufferBytes = 4096
)

// logStreamHarness is the M216 stream harness with the M296 facts, a
// recording agent on worker-1 and an in-memory audit log.
type logStreamHarness struct {
	*streamTestHarness                            // streamTestHarness is the server with user tokens.
	factStore          store.StateStore           // factStore is the server's fact and owner store.
	debugAgent         *recordingDebugAgent       // debugAgent streams checkout-a1's log lines.
	auditLog           *security.InMemoryAuditLog // auditLog records the stream.close entries.
}

// newLogStreamHarness builds the harness: facts seeded, checkout-a1 on
// worker-1, the streaming agent published there, audit entries recorded.
func newLogStreamHarness(t *testing.T) *logStreamHarness {
	t.Helper()
	harness := newStreamTestHarness(t)
	factStore := harness.flakyStore.StateStore
	seedTeamVisibilityFacts(t, factStore)
	putFacts(t, factStore, map[string]string{types.KeyPlacementInstance(checkoutInstanceID): debugNodeID})
	debugAgent := &recordingDebugAgent{streamFollowedLogs: true}
	startLoopbackDebugAgent(t, factStore, debugNodeID, debugAgent)
	auditLog := security.NewInMemoryAuditLog(logStreamAuditCapacity)
	harness.apiAuthorizer.SetAuditLogger(auditLog)
	return &logStreamHarness{streamTestHarness: harness, factStore: factStore, debugAgent: debugAgent, auditLog: auditLog}
}

// createLogStreamUser creates userName in team payments, grants it
// workload.read at scope and returns a one-hour user token.
func (harness *logStreamHarness) createLogStreamUser(userName string, scope security.Scope) string {
	harness.t.Helper()
	harness.adminRequest(http.MethodPost, "/api/user?name="+userName, `{"team":"payments"}`)
	harness.apiAuthorizer.Grant("user:"+userName, security.CapabilityWorkloadRead, scope)
	var minted struct {
		Token string `json:"token"` // Token is the user JWT.
	}
	_ = json.Unmarshal(harness.adminRequest(http.MethodPost, "/api/user/token", `{"username":"`+userName+`","ttl":"1h"}`), &minted)
	if minted.Token == "" {
		harness.t.Fatalf("no token minted for %s", userName)
	}
	return minted.Token
}

// streamRead is one result of the client's body reader: data, or the read
// error that ended the body (io.EOF on a clean end).
type streamRead struct {
	data    []byte // data is the bytes of one read.
	readErr error  // readErr ends the body when not nil.
}

// followedLogStream is an open logs?follow=true response read in the background.
type followedLogStream struct {
	reads chan streamRead // reads receives every read, in order, the final error last.
	text  strings.Builder // text holds every byte received so far.
}

// openLogFollow opens checkout-a1's followed logs with token and fails the
// test unless the server answers 200.
func (harness *logStreamHarness) openLogFollow(token string) *followedLogStream {
	harness.t.Helper()
	streamContext, cancelStream := context.WithCancel(context.Background())
	harness.t.Cleanup(cancelStream)
	request, _ := http.NewRequestWithContext(streamContext, http.MethodGet,
		harness.httpServer.URL+logsDebugRequest(checkoutInstanceID, "follow").requestPath, nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response, sendError := http.DefaultClient.Do(request)
	if sendError != nil {
		harness.t.Fatal(sendError)
	}
	harness.t.Cleanup(func() { _ = response.Body.Close() })
	if response.StatusCode != http.StatusOK {
		responseBody, _ := io.ReadAll(response.Body)
		harness.t.Fatalf("open logs follow: HTTP %d %s, want 200", response.StatusCode, responseBody)
	}
	stream := &followedLogStream{reads: make(chan streamRead, logStreamReadsCapacity)}
	go func() {
		readBuffer := make([]byte, logStreamReadBufferBytes)
		for {
			readCount, readErr := response.Body.Read(readBuffer)
			if readCount > 0 {
				stream.reads <- streamRead{data: append([]byte(nil), readBuffer[:readCount]...)}
			}
			if readErr != nil {
				stream.reads <- streamRead{readErr: readErr}
				return
			}
		}
	}()
	return stream
}

// readUntilText reads until the received text contains wantText; returns
// false when the body ends or within passes first.
func (stream *followedLogStream) readUntilText(within time.Duration, wantText string) bool {
	deadline := time.After(within)
	for !strings.Contains(stream.text.String(), wantText) {
		select {
		case read := <-stream.reads:
			if read.readErr != nil {
				return false
			}
			stream.text.Write(read.data)
		case <-deadline:
			return false
		}
	}
	return true
}

// waitEnded reads until the body ends or within passes, and returns the
// bytes received meanwhile, whether it ended and the error that ended it.
func (stream *followedLogStream) waitEnded(within time.Duration) (string, bool, error) {
	receivedBefore := stream.text.Len()
	deadline := time.After(within)
	for {
		select {
		case read := <-stream.reads:
			if read.readErr != nil {
				return stream.text.String()[receivedBefore:], true, read.readErr
			}
			stream.text.Write(read.data)
		case <-deadline:
			return stream.text.String()[receivedBefore:], false, nil
		}
	}
}

// logLineText is the text of the agent's line lineNumber for checkout-a1.
func logLineText(lineNumber int) string {
	return fmt.Sprintf("%s log line %d\n", checkoutInstanceID, lineNumber)
}

// requireLogStreamCutAfter proves the stream live, stops the agent's lines,
// applies change, and fails unless the body read fails within one interval
// plus margin, with no byte or SSE frame after the change, and a
// stream.close deny entry names principalName.
func (harness *logStreamHarness) requireLogStreamCutAfter(t *testing.T, stream *followedLogStream, principalName string, change func()) {
	t.Helper()
	if !stream.readUntilText(logStreamLinesWait, logLineText(2)) {
		t.Fatalf("the followed stream delivered no log lines; received %q", stream.text.String())
	}
	lastLineNumber := harness.debugAgent.pauseLogLines()
	if !stream.readUntilText(logStreamLinesWait, logLineText(lastLineNumber)) {
		t.Fatalf("the agent's last line %d never arrived; received %q", lastLineNumber, stream.text.String())
	}
	change()
	endWithin := time.Duration(float64(streamTestInterval)*(1+streamReauthorizationJitterFraction)) + logStreamEndMargin
	receivedAfterChange, ended, endError := stream.waitEnded(endWithin)
	if !ended {
		t.Fatalf("log stream still open %s after the change", endWithin)
	}
	if endError == nil || errors.Is(endError, io.EOF) {
		t.Errorf("the body ended cleanly (%v); a cut stream must fail the client's read", endError)
	}
	if receivedAfterChange != "" {
		t.Errorf("bytes arrived after the change: %q", receivedAfterChange)
	}
	if strings.Contains(stream.text.String(), "event: closed") {
		t.Errorf("an SSE close frame was sent on a log stream: %q", stream.text.String())
	}
	harness.requireStreamCloseAudited(t, principalName)
}

// requireStreamCloseAudited fails unless a stream.close deny entry names
// principalName.
func (harness *logStreamHarness) requireStreamCloseAudited(t *testing.T, principalName string) {
	t.Helper()
	for _, auditEntry := range harness.auditLog.Entries() {
		if auditEntry.Action == streamCloseAuditAction && auditEntry.Decision == security.AuditDecisionDeny && auditEntry.Principal == principalName {
			return
		}
	}
	t.Errorf("no %s deny audit entry for %s", streamCloseAuditAction, principalName)
}

// TestLogStreamEndsWhenInstanceAccessEnds: spec "Grant revoked during a
// follow", "The owner moves during a follow" and "Unchanged access keeps the
// stream open"; a cluster-scope follower's stream ends on revocation too.
func TestLogStreamEndsWhenInstanceAccessEnds(t *testing.T) {
	t.Run("grant revoked", func(t *testing.T) {
		harness := newLogStreamHarness(t)
		stream := harness.openLogFollow(harness.createLogStreamUser(teamDebugMember, security.TeamScope("payments")))
		harness.requireLogStreamCutAfter(t, stream, "user:"+teamDebugMember, func() {
			harness.apiAuthorizer.ReplaceGrants(map[string][]security.CapabilityGrant{})
		})
	})
	t.Run("owner moved", func(t *testing.T) {
		harness := newLogStreamHarness(t)
		stream := harness.openLogFollow(harness.createLogStreamUser(teamDebugMember, security.TeamScope("payments")))
		harness.requireLogStreamCutAfter(t, stream, "user:"+teamDebugMember, func() {
			putFacts(t, harness.factStore, map[string]string{types.KeyDesiredServiceOwner("checkout"): "frontend"})
		})
	})
	t.Run("unchanged", func(t *testing.T) {
		harness := newLogStreamHarness(t)
		stream := harness.openLogFollow(harness.createLogStreamUser(teamDebugMember, security.TeamScope("payments")))
		if !stream.readUntilText(logStreamLinesWait, logLineText(2)) {
			t.Fatalf("the followed stream delivered no log lines; received %q", stream.text.String())
		}
		receivedWhileOpen, ended, endError := stream.waitEnded(streamTestStayOpen)
		if ended {
			t.Fatalf("log stream ended (%v) although nothing changed; received %q", endError, stream.text.String())
		}
		if !strings.Contains(receivedWhileOpen, " log line ") || strings.Contains(receivedWhileOpen, "event: closed") {
			t.Errorf("the open stream stopped delivering log lines over %s: %q", streamTestStayOpen, receivedWhileOpen)
		}
	})
	t.Run("cluster grant revoked", func(t *testing.T) {
		harness := newLogStreamHarness(t)
		stream := harness.openLogFollow(harness.createLogStreamUser(clusterDebugUser, security.ScopeCluster))
		harness.requireLogStreamCutAfter(t, stream, "user:"+clusterDebugUser, func() {
			harness.apiAuthorizer.ReplaceGrants(map[string][]security.CapabilityGrant{})
		})
	})
}
