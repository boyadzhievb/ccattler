// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/tenant"
	"github.com/boyadzhievb/ccattler/types"
)

// auditScaleTargetPrefix starts the audit target of a scale request,
// "service/{name}" (handler_scale.go).
const auditScaleTargetPrefix = "service/"

// auditTenantFilter decides which audit entries a reader limited to one
// tenant sees (M216, M230 D12): an entry about a service by that service's
// owner, any other entry by a whole path segment of its target or principal.
type auditTenantFilter struct {
	tenantName string                   // tenantName is the reader's tenant (never "")
	factStore  store.StateStore         // factStore holds the service declarations
	ownerMemo  *tenant.ServiceOwnerMemo // ownerMemo resolves service owners for this query or stream
}

// newAuditTenantFilter returns the filter for tenantName, or nil (every entry)
// when tenantName is "". ownerMemo is per query; a follow stream passes a memo
// that sees no owner events and so reads each owner from the store.
func newAuditTenantFilter(factStore store.StateStore, tenantName string, ownerMemo *tenant.ServiceOwnerMemo) *auditTenantFilter {
	if tenantName == "" {
		return nil
	}
	return &auditTenantFilter{tenantName: tenantName, factStore: factStore, ownerMemo: ownerMemo}
}

// allowsEntry reports whether the entry is in the filter's tenant. A service
// target is in it exactly when the service's owner is the tenant; a failed
// read hides the entry (fail closed). Other targets keep the segment match.
func (filter *auditTenantFilter) allowsEntry(ctx context.Context, entry security.AuditEntry) bool {
	serviceName, isServiceTarget, lookupError := filter.auditTargetService(ctx, entry.Target)
	if lookupError != nil {
		return false
	}
	if !isServiceTarget {
		return auditEntryHasTenantSegment(entry, filter.tenantName)
	}
	ownerTenant, ownerError := filter.ownerMemo.OwnerOf(ctx, serviceName)
	return ownerError == nil && ownerTenant != "" && ownerTenant == filter.tenantName
}

// auditTargetService returns the service an audit target is about: a
// desired/service/ fact key, a scale target "service/{name}", or a declared
// service name (desired/service/{name} exists). Returns false for other targets.
func (filter *auditTenantFilter) auditTargetService(ctx context.Context, auditTarget string) (string, bool, error) {
	if serviceName, _, isServiceKey := types.SplitServiceFactKey(auditTarget, types.ScanDesiredServices); isServiceKey {
		return serviceName, true, nil
	}
	if serviceName, isScaleTarget := strings.CutPrefix(auditTarget, auditScaleTargetPrefix); isScaleTarget && serviceName != "" {
		return serviceName, true, nil
	}
	if types.ValidateServiceName(auditTarget) != nil {
		return "", false, nil
	}
	_, getError := filter.factStore.Get(ctx, types.KeyDesiredService(auditTarget))
	if errors.Is(getError, store.ErrKeyNotFound) {
		return "", false, nil
	}
	if getError != nil {
		return "", false, getError
	}
	return auditTarget, true, nil
}

// auditEntryHasTenantSegment reports whether the entry's target or the name
// part of its principal has tenantName as a whole path segment ("pay" never
// matches "paynter" or "payments"); for targets that are not services.
func auditEntryHasTenantSegment(entry security.AuditEntry, tenantName string) bool {
	principalName := entry.Principal
	if _, nameAfterKind, hasKind := strings.Cut(principalName, ":"); hasKind {
		principalName = nameAfterKind
	}
	return slices.Contains(strings.Split(entry.Target, "/"), tenantName) || slices.Contains(strings.Split(principalName, "/"), tenantName)
}
