// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/types"
)

// node_debug_invalid_instance_test.go: spec service-ownership, "An invalid
// instance ID is refused before any lookup" and "An invalid instance ID from
// a caller without the capability" (M311 task 2.9, user decision 2026-12-12:
// authorization before input validation, validation before any lookup).

// invalidDebugInstanceID is one ID outside runtime.InstanceIDPattern the tests send.
type invalidDebugInstanceID struct {
	label      string // label names the sub-case.
	instanceID string // instanceID is the invalid ID.
}

// invalidDebugInstanceIDs are the invalid IDs of the tests, in a fixed order.
var invalidDebugInstanceIDs = []invalidDebugInstanceID{{"empty", ""}, {"dot-dot", "../x"}, {"slash", "a/b"}, {"leading dash", "-x"}}

// failEveryInstanceDebugLookup makes every instance mapping and service owner
// read on the fixture's lookup store fail: the mapping key of each invalid ID
// and of each seeded instance, each seeded service's owner key, and scans of
// both families. A lookup would then answer 503.
func failEveryInstanceDebugLookup(fixture *teamDebugFixture) {
	fixture.lookupStore.failPrefix(types.PrefixObserved+"/instance/", true)
	fixture.lookupStore.failPrefix(types.ScanDesiredServices, true)
	instanceIDs := []string{checkoutInstanceID, webInstanceID, jobInstanceID, orphanInstanceID, platformInstanceID, unknownInstanceID}
	for _, invalidID := range invalidDebugInstanceIDs {
		instanceIDs = append(instanceIDs, invalidID.instanceID)
	}
	for _, instanceID := range instanceIDs {
		fixture.lookupStore.failKey(types.KeyObservedInstanceService(instanceID), true)
	}
	for _, serviceName := range []string{"checkout", "web", "admin"} {
		fixture.lookupStore.failKey(types.KeyDesiredServiceOwner(serviceName), true)
	}
}

// TestInvalidInstanceIDIsCheckedAfterAuthorizationAndBeforeLookup: an
// invalid ID in exec or logs is 400 (not 503) for a caller holding the
// capability at team or cluster scope while every lookup fails, and 403 for
// a caller without it (no grant, or node.read only); no request reaches the agent.
func TestInvalidInstanceIDIsCheckedAfterAuthorizationAndBeforeLookup(t *testing.T) {
	fixture := newTeamDebugFixture(t)
	failEveryInstanceDebugLookup(fixture)
	fixture.apiAuthorizer.Grant("user:node-reader", security.CapabilityNodeRead, security.ScopeCluster)
	callers := []struct {
		principal  security.Principal // principal sends the requests.
		wantStatus int                // wantStatus is the answer to every invalid ID.
	}{
		{debugUser(teamDebugMember, "payments"), http.StatusBadRequest},
		{debugUser(clusterDebugUser, ""), http.StatusBadRequest},
		{debugUser("no-grant", ""), http.StatusForbidden},
		{debugUser("node-reader", ""), http.StatusForbidden},
	}
	for _, caller := range callers {
		for _, invalidID := range invalidDebugInstanceIDs {
			for _, debugRequest := range execAndLogsRequests(invalidID.instanceID) {
				t.Run(fmt.Sprintf("%s by %s, invalid ID %s", debugRequest.name, caller.principal.Name, invalidID.label), func(t *testing.T) {
					recorder, agentRequests := fixture.send(caller.principal, debugRequest)
					requireStatusWithoutAgentRequest(t, debugRequest, recorder, agentRequests, caller.wantStatus)
				})
			}
		}
	}
}
