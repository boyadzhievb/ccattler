// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"encoding/json"
	"testing"

	"github.com/boyadzhievb/ccattler/security"
)

// truncatedExecAnswer is what an agent answers when the output passed its
// capture limit: the kept output, the flag, how its cleanup ended, exit code 1.
const truncatedExecAnswer = `{"node_id":"worker-1","instance_id":"checkout-a1","exit_code":1,"output":"first 4 MiB",` +
	`"truncated":true,"cleanup":"incomplete"}`

// TestNodeDebugExecKeepsTruncatedFlag: spec exec-output-capture, "The
// truncation reaches the client". The proxy delivers the agent's exec answer
// unchanged to a team member and to a cluster-scope caller.
func TestNodeDebugExecKeepsTruncatedFlag(t *testing.T) {
	callers := []struct {
		name      string
		principal security.Principal
	}{
		{"team member", debugUser(teamDebugMember, "payments")},
		{"cluster scope", debugUser(clusterDebugUser, "")},
	}
	for _, caller := range callers {
		t.Run(caller.name, func(t *testing.T) {
			fixture := newTeamDebugFixture(t)
			fixture.debugAgent.mutex.Lock()
			fixture.debugAgent.execResponseBody = truncatedExecAnswer
			fixture.debugAgent.mutex.Unlock()
			debugRequest := execDebugRequest(checkoutInstanceID)
			recorder, _ := fixture.send(caller.principal, debugRequest)
			if recorder.Code != 200 {
				t.Fatalf("HTTP %d %s, want 200", recorder.Code, recorder.Body.String())
			}
			var answer map[string]any
			if decodeError := json.Unmarshal(recorder.Body.Bytes(), &answer); decodeError != nil {
				t.Fatalf("answer is not JSON: %v: %s", decodeError, recorder.Body.String())
			}
			if answer["truncated"] != true || answer["output"] != "first 4 MiB" || answer["exit_code"] != float64(1) ||
				answer["cleanup"] != "incomplete" {
				t.Errorf("the proxy changed the agent's answer: %s", recorder.Body.String())
			}
		})
	}
}
