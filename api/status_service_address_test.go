// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/boyadzhievb/ccattler/types"
)

// TestStatusShowsServiceWithoutAddress: the owning team and the cluster reader
// see a service without an address with its reason; another team does not.
func TestStatusShowsServiceWithoutAddress(t *testing.T) {
	const serviceName = "billing"
	const reason = "the service address pool 10.0.0.0/30 has no free address"
	fixture := newTeamVisibilityServer(t)
	putFacts(t, fixture.rawStore, map[string]string{
		types.KeyDesiredService(serviceName):            "",
		types.KeyDesiredServiceOwner(serviceName):       "payments",
		types.KeyDesiredServiceExpose(serviceName, 80):  "",
		"network/vip/unassigned/service/" + serviceName: reason,
	})
	for _, readerCase := range []struct {
		reader string // reader is the user asking
		sees   bool   // sees is whether the entry is listed for them
	}{{clusterReader, true}, {paymentsReader, true}, {frontendReader, false}} {
		response := serveAsUser(fixture.apiServer, readerCase.reader, http.MethodGet, "/api/status", "")
		var status struct {
			Networking []struct {
				Service string `json:"service"`
				VIP     string `json:"vip"`
				Reason  string `json:"reason"`
			} `json:"networking"`
		}
		if response.Code != http.StatusOK {
			t.Fatalf("%s: HTTP %d %s", readerCase.reader, response.Code, response.Body.String())
		}
		if decodeError := json.Unmarshal(response.Body.Bytes(), &status); decodeError != nil {
			t.Fatal(decodeError)
		}
		listed := false
		for _, entry := range status.Networking {
			if entry.Service == serviceName {
				listed = true
				if entry.VIP != "" || entry.Reason != reason {
					t.Errorf("%s: entry %+v, want no address and the reason", readerCase.reader, entry)
				}
			}
		}
		if listed != readerCase.sees {
			t.Errorf("%s: billing listed %v, want %v", readerCase.reader, listed, readerCase.sees)
		}
	}
}
