// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"net/http"
	"sort"
	"strings"

	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/tenant"
)

// workloadVisibility is the set of teams whose workloads a principal may read
// through state, watch and status (Flow 25), or debug (M311, for its
// capability). It comes only from the capability's grants: a cluster-scope
// grant covers every team, team/<name> grants those teams, and team
// membership or the platform group adds nothing.
type workloadVisibility struct {
	allTeams bool     // allTeams is true for a cluster-scope grant
	teams    []string // teams lists the sorted team names granted at team scope when allTeams is false
}

// isEmpty reports whether the principal may read no workloads at all.
func (visibility workloadVisibility) isEmpty() bool {
	return !visibility.allTeams && len(visibility.teams) == 0
}

// allowsOwner reports whether a service owned by ownerTenant is covered: a
// platform-owned service ("") by no grant, otherwise every owner for a
// cluster grant or the owners among the team grants.
func (visibility workloadVisibility) allowsOwner(ownerTenant string) bool {
	return ownerTenant != "" && (visibility.allTeams || tenant.IsOwnerOneOfTeams(ownerTenant, visibility.teams))
}

// allowsFactKey reports whether a fact key is visible: everything for a
// cluster-scope grant, otherwise the tenant package's per-key team filter,
// which reads owners through ownerMemo (D11, D12) and instance attributions
// through instanceMemo (M296 D2). A lookup error is returned with false.
func (visibility workloadVisibility) allowsFactKey(ctx context.Context, factKey string, ownerMemo *tenant.ServiceOwnerMemo,
	instanceMemo *tenant.InstanceAttributionMemo) (bool, error) {
	if visibility.allTeams {
		return true, nil
	}
	return tenant.IsFactVisibleToTeams(ctx, factKey, visibility.teams, ownerMemo, instanceMemo)
}

// resolveCapabilityTeams derives the teams a principal holds capability for:
// all teams for a cluster grant, else the exact team/<name> scopes; deeper,
// node and service scopes are ignored (fail closed). Visibility passes
// workload.read, the instance debug check its endpoint's capability (M311 D1).
func resolveCapabilityTeams(apiAuthorizer *security.APIAuthorizer, principal security.Principal, capability security.Capability) workloadVisibility {
	if apiAuthorizer == nil {
		return workloadVisibility{}
	}
	teamSet := make(map[string]bool)
	for _, grantedScope := range apiAuthorizer.GrantedScopes(principal, capability) {
		if grantedScope == security.ScopeCluster {
			return workloadVisibility{allTeams: true}
		}
		teamName, isTeamScope := strings.CutPrefix(string(grantedScope), "team/")
		if isTeamScope && teamName != "" && !strings.Contains(teamName, "/") {
			teamSet[teamName] = true
		}
	}
	teamNames := make([]string, 0, len(teamSet))
	for teamName := range teamSet {
		teamNames = append(teamNames, teamName)
	}
	sort.Strings(teamNames)
	return workloadVisibility{teams: teamNames}
}

// requireWorkloadVisibility resolves the caller's workload visibility and
// writes 403 when it has workload.read at no scope. Returns false when the
// request must stop.
func (apiServer *Server) requireWorkloadVisibility(responseWriter http.ResponseWriter, request *http.Request) (workloadVisibility, bool) {
	if apiServer.apiAuthorizer == nil {
		writeJSONError(responseWriter, authorizationNotConfiguredMessage, http.StatusInternalServerError)
		return workloadVisibility{}, false
	}
	visibility := resolveCapabilityTeams(apiServer.apiAuthorizer, security.PrincipalStructFromContext(request.Context()), security.CapabilityWorkloadRead)
	if visibility.isEmpty() {
		writeJSONError(responseWriter, "forbidden: no workload.read grant at any scope", http.StatusForbidden)
		return workloadVisibility{}, false
	}
	return visibility, true
}
