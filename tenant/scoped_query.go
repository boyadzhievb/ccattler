// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package tenant

import (
	"context"
	"slices"

	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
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

// ScanVisibleToTeams scans the prefix on factStore (the reader's own,
// audited request) and keeps only the facts visible to one of the teams.
// Owners come from the memo filled with the scanned owner facts (D12); a
// prefix that can hold instance facts first loads the D3 table into
// instanceMemo. Any lookup error fails the whole scan (Flow 25).
func ScanVisibleToTeams(ctx context.Context, factStore store.StateStore, ownerMemo *ServiceOwnerMemo, instanceMemo *InstanceAttributionMemo, prefix string, teamNames []string) ([]store.Fact, error) {
	if len(teamNames) == 0 {
		return nil, nil
	}
	facts, err := factStore.Scan(ctx, prefix)
	if err != nil {
		return nil, err
	}
	ownerMemo.RecordScannedFacts(prefix, facts)
	if prefixOverlapsInstanceFamily(prefix) {
		if _, tableError := instanceMemo.loadSnapshotTable(ctx); tableError != nil {
			return nil, tableError
		}
	}
	var visibleFacts []store.Fact
	for _, fact := range facts {
		visible, lookupError := IsFactVisibleToTeams(ctx, fact.Key, teamNames, ownerMemo, instanceMemo)
		if lookupError != nil {
			return nil, lookupError
		}
		if visible {
			visibleFacts = append(visibleFacts, fact)
		}
	}
	return visibleFacts, nil
}

// IsFactVisibleToTeams reports whether a fact key is visible to any of the
// given teams (M296 D1): the key is classified by the allowlist; a
// service-keyed fact follows its service's owner, an instance-keyed fact the
// owner of the service it is a service instance of (D2, D3); any other key,
// a job or unmapped instance, and no teams see nothing. A lookup error is
// returned with false, for the caller to fail closed (D5).
func IsFactVisibleToTeams(ctx context.Context, factKey string, teamNames []string, ownerMemo *ServiceOwnerMemo, instanceMemo *InstanceAttributionMemo) (bool, error) {
	if len(teamNames) == 0 {
		return false, nil
	}
	attribution := classifyFactKey(factKey)
	serviceName := attribution.serviceName
	switch attribution.kind {
	case factUnattributed:
		return false, nil
	case factInstanceKeyed:
		instanceServiceName, isServiceInstance, lookupError := instanceMemo.ServiceOf(ctx, attribution.instanceID)
		if lookupError != nil || !isServiceInstance {
			return false, lookupError
		}
		serviceName = instanceServiceName
	}
	ownerTenant, ownerError := ownerMemo.OwnerOf(ctx, serviceName)
	if ownerError != nil {
		return false, ownerError
	}
	return isOwnerOneOfTeams(ownerTenant, teamNames), nil
}
