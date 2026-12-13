// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// debug_agent_recorder_test.go holds the fake agent debug API of the M311
// tests: it records every request the proxy forwards and answers with the
// instance the real agent would act on, so a test asserts on what the agent
// received, not on the proxy's status alone.

// recordingAgentLineInterval is how often a followed log stream of the fake
// agent writes a line.
const recordingAgentLineInterval = 10 * time.Millisecond

// recordedAgentRequest is one request the fake agent received.
type recordedAgentRequest struct {
	path     string // path is the request path at the agent.
	rawQuery string // rawQuery is the query string at the agent.
	body     string // body is the request body at the agent.
	instance string // instance is the instance the real agent would parse from the request.
}

// recordingDebugAgent records every request and answers it with the parsed
// instance; with streamFollowedLogs set, logs?follow=true streams numbered
// lines until the request ends or the lines are paused.
type recordingDebugAgent struct {
	mutex              sync.Mutex             // mutex guards the fields below and every streamed line write.
	requests           []recordedAgentRequest // requests lists every request received, in order.
	streamFollowedLogs bool                   // streamFollowedLogs makes logs?follow=true stream lines.
	linesPaused        bool                   // linesPaused stops further stream lines (the connection stays open).
	linesWritten       int                    // linesWritten counts the stream lines written so far.
	execResponseBody   string                 // execResponseBody, when set, is the answer to /debug/exec instead of the instance JSON.
}

// ServeHTTP records the request and answers it: a streamed log for a
// followed logs request when enabled, otherwise JSON naming the instance.
func (debugAgent *recordingDebugAgent) ServeHTTP(responseWriter http.ResponseWriter, request *http.Request) {
	requestBody, _ := io.ReadAll(request.Body)
	instanceID := agentParsedInstance(request, requestBody)
	debugAgent.mutex.Lock()
	debugAgent.requests = append(debugAgent.requests, recordedAgentRequest{path: request.URL.Path,
		rawQuery: request.URL.RawQuery, body: string(requestBody), instance: instanceID})
	execAnswer := debugAgent.execResponseBody
	streamLines := debugAgent.streamFollowedLogs && request.URL.Path == "/debug/logs" && request.URL.Query().Get("follow") == "true"
	debugAgent.mutex.Unlock()
	if streamLines {
		debugAgent.streamLogLines(responseWriter, request, instanceID)
		return
	}
	responseWriter.Header().Set("Content-Type", "application/json")
	if execAnswer != "" && request.URL.Path == "/debug/exec" {
		_, _ = io.WriteString(responseWriter, execAnswer)
		return
	}
	_ = json.NewEncoder(responseWriter).Encode(map[string]string{"node_id": "worker-1", "instance": instanceID})
}

// agentParsedInstance returns the instance the real agent acts on: exec
// decodes instance_id from the body with encoding/json, logs reads the first
// instance parameter (agent/debug_api.go).
func agentParsedInstance(request *http.Request, requestBody []byte) string {
	if request.URL.Path == "/debug/exec" {
		var execRequest struct {
			InstanceID string `json:"instance_id"` // InstanceID is the agent's field.
		}
		_ = json.Unmarshal(requestBody, &execRequest)
		return execRequest.InstanceID
	}
	return request.URL.Query().Get("instance")
}

// streamLogLines writes "<instance> log line N" every interval, flushed,
// until the request context ends; paused lines are skipped.
func (debugAgent *recordingDebugAgent) streamLogLines(responseWriter http.ResponseWriter, request *http.Request, instanceID string) {
	responseWriter.Header().Set("Content-Type", "text/plain; charset=utf-8")
	responseWriter.WriteHeader(http.StatusOK)
	lineTicker := time.NewTicker(recordingAgentLineInterval)
	defer lineTicker.Stop()
	for {
		select {
		case <-request.Context().Done():
			return
		case <-lineTicker.C:
			debugAgent.mutex.Lock()
			if !debugAgent.linesPaused {
				debugAgent.linesWritten++
				_, _ = fmt.Fprintf(responseWriter, "%s log line %d\n", instanceID, debugAgent.linesWritten)
				_ = http.NewResponseController(responseWriter).Flush() // a closed client ends the loop through the context
			}
			debugAgent.mutex.Unlock()
		}
	}
}

// pauseLogLines stops further stream lines and returns the number of the
// last line written; no line is written after it returns.
func (debugAgent *recordingDebugAgent) pauseLogLines() int {
	debugAgent.mutex.Lock()
	defer debugAgent.mutex.Unlock()
	debugAgent.linesPaused = true
	return debugAgent.linesWritten
}

// recordedRequests returns a copy of every request received so far.
func (debugAgent *recordingDebugAgent) recordedRequests() []recordedAgentRequest {
	debugAgent.mutex.Lock()
	defer debugAgent.mutex.Unlock()
	return append([]recordedAgentRequest(nil), debugAgent.requests...)
}

// startLoopbackDebugAgent serves debugAgent over plain HTTP on 127.0.0.1 (the
// dev-mode address the proxy accepts) and publishes it as nodeID's debug
// address in factStore.
func startLoopbackDebugAgent(t *testing.T, factStore store.StateStore, nodeID string, debugAgent *recordingDebugAgent) {
	t.Helper()
	agentServer := httptest.NewServer(debugAgent)
	t.Cleanup(agentServer.Close)
	putFacts(t, factStore, map[string]string{types.KeyObservedNodeDebugAddress(nodeID): agentServer.URL})
}
