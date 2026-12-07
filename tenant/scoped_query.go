// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package tenant

import (
	"context"
	"slices"

	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// IsPlatformPrincipal returns true if the principal should see all resources.
// System principals (controllers, scheduler) and node principals (agents,
// server) have unrestricted visibility — they are infrastructure, not tenants.
// User principals with the "platform" group also get full visibility.
func IsPlatformPrincipal(principal security.Principal) bool {
	if principal.Kind == security.PrincipalKindSystem {
		return true
	}
	if principal.Kind == security.PrincipalKindNode {
		return true
	}
	return principal.HasGroup("platform")
}

// ResolvePrincipalTenant extracts the tenant name for a principal from their
// "team" attribute. Returns empty string if the principal has no team attribute,
// which should be treated as "no tenant visibility" (deny by default).
func ResolvePrincipalTenant(principal security.Principal) string {
	for _, attribute := range principal.Attributes {
		if attribute.Key == "team" {
			return attribute.Value
		}
	}
	return ""
}

// FilterServiceNamesByTeams returns only the service names whose owner
// (ownerByService, from desired/service/{name}/owner) is one of the given
// teams. A service without an owner is platform-owned and visible to no team;
// no teams returns no services (deny by default, D11).
func FilterServiceNamesByTeams(serviceNames []string, teamNames []string, ownerByService map[string]string) []string {
	var visibleServiceNames []string
	for _, serviceName := range serviceNames {
		if isOwnerOneOfTeams(ownerByService[serviceName], teamNames) {
			visibleServiceNames = append(visibleServiceNames, serviceName)
		}
	}
	return visibleServiceNames
}

// isOwnerOneOfTeams reports whether a non-empty owner is one of the teams; a
// platform-owned service ("") belongs to no team, the one named platform included.
func isOwnerOneOfTeams(ownerTenant string, teamNames []string) bool {
	return ownerTenant != "" && slices.Contains(teamNames, ownerTenant)
}

// ScanVisibleToTeams scans the prefix and keeps only the facts visible to one
// of the given teams (IsFactVisibleToTeams), with the caller's one-read owner
// memo filled from the scanned owner facts (D12). The caller decides the teams
// and the memo's store (the API server's unaudited owner store, M230 group 13).
func ScanVisibleToTeams(ctx context.Context, factStore store.StateStore, ownerMemo *ServiceOwnerMemo, prefix string, teamNames []string) ([]store.Fact, error) {
	facts, err := factStore.Scan(ctx, prefix)
	if err != nil {
		return nil, err
	}
	ownerMemo.RecordScannedFacts(prefix, facts)
	var visibleFacts []store.Fact
	for _, fact := range facts {
		if IsFactVisibleToTeams(ctx, fact.Key, teamNames, ownerMemo) {
			visibleFacts = append(visibleFacts, fact)
		}
	}
	return visibleFacts, nil
}

// IsFactVisibleToTeams reports whether a fact key is visible to any of the
// given teams. A desired/service/ fact is visible when its service's owner is
// one of the teams; an owner read error hides it (fail closed). Other prefixes
// are visible to every team (their per-service filtering is M296). No teams
// sees nothing.
func IsFactVisibleToTeams(ctx context.Context, factKey string, teamNames []string, ownerMemo *ServiceOwnerMemo) bool {
	if len(teamNames) == 0 {
		return false
	}
	serviceName, _, isServiceKey := types.SplitServiceFactKey(factKey, types.ScanDesiredServices)
	if !isServiceKey {
		return true
	}
	ownerTenant, ownerError := ownerMemo.OwnerOf(ctx, serviceName)
	return ownerError == nil && isOwnerOneOfTeams(ownerTenant, teamNames)
}
