// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/types"
)

// TestApplyRefusesTooLongGateNameAndStoresNothing: on both apply paths a gate name over 252 bytes, new or
// already stored, is refused before any of the configuration's changes is stored (F5).
func TestApplyRefusesTooLongGateNameAndStoresNothing(t *testing.T) {
	gateName := strings.Repeat("g", 253)
	configuration := gateParityServiceBlock + "gate " + gateName + " {\n    service web port 8080\n}\n"
	for _, withPolicyGate := range []bool{false, true} {
		for _, alreadyStored := range []bool{false, true} {
			apiServer, rawStore := newApplyPathServer(t, withPolicyGate)
			if alreadyStored {
				if _, putError := rawStore.Put(context.Background(), types.KeyDesiredRouteService(gateName), []byte("web")); putError != nil {
					t.Fatal(putError)
				}
			}
			before, _ := rawStore.Scan(context.Background(), "desired/")
			response := postConfigurationAsAdmin(apiServer, "/api/apply", map[string]any{"config": configuration})
			body := response.Body.String()
			if response.Code != http.StatusBadRequest || !strings.Contains(body, "253 bytes") || !strings.Contains(body, "rename") {
				t.Errorf("policy gate %v, stored %v: HTTP %d %s", withPolicyGate, alreadyStored, response.Code, body)
			}
			if after, _ := rawStore.Scan(context.Background(), "desired/"); len(after) != len(before) {
				t.Errorf("policy gate %v, stored %v: %d desired facts, before %d", withPolicyGate, alreadyStored, len(after), len(before))
			}
		}
	}
}
