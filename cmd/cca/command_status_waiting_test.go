// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/api"
)

// TestInstanceReasonShowsWaitingFirst: cca get instances shows that an instance waits for its node, not the
// exit reason, init or probe progress it still carries (M356, finding N2).
func TestInstanceReasonShowsWaitingFirst(t *testing.T) {
	var instance api.InstanceStatus
	if decodeError := json.Unmarshal([]byte(`{"state":"failed","waiting_for_node":"node-1",
		"status_reason":"waiting for node node-1, which is unreachable","exit_reason":"exit code 1",
		"init_progress":"{}","probe_progress":"{}"}`), &instance); decodeError != nil {
		t.Fatal(decodeError)
	}
	if reason := formatInstanceReason(instance, false); !strings.HasPrefix(reason, "waiting for node node-1") {
		t.Errorf("reason = %q", reason)
	}
}
