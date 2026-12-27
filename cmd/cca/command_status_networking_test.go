// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/api"
)

// TestNetworkingTableShowsServiceWithoutAddress: cca get networking lists a
// service without an address with its reason, decoded as the server sends it.
func TestNetworkingTableShowsServiceWithoutAddress(t *testing.T) {
	var entries []api.NetworkStatus
	if decodeError := json.Unmarshal([]byte(`[
		{"service":"web","vip":"10.200.0.1","port":80,"dns":"web.cca.local"},
		{"service":"billing","vip":"","port":0,"dns":"","reason":"the service address pool 10.0.0.0/30 has no free address"}]`),
		&entries); decodeError != nil {
		t.Fatal(decodeError)
	}
	output := captureTopOutput(t, func() { printNetworkingTableWithOptions(entries, getOutputOptions{}) })
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "billing") {
			if !strings.Contains(line, "the service address pool 10.0.0.0/30 has no free address") {
				t.Fatalf("billing line lacks the reason: %q", line)
			}
			return
		}
	}
	t.Fatalf("billing is not listed:\n%s", output)
}
