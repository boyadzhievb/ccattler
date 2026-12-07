// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"slices"
	"strings"

	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/tenant"
	"github.com/boyadzhievb/ccattler/types"
)

// auditTenantFilter decides which audit entries a reader limited to one
// tenant sees (M216, M230 D12): an entry by one of the tenant's principals
// (auditPrincipalHasTenantSegment); else an entry about a service by that
// service's owner, and any other entry by a whole path segment of its target.
type auditTenantFilter struct {
	tenantName string                   // tenantName is the reader's tenant (never "")
	ownerMemo  *tenant.ServiceOwnerMemo // ownerMemo resolves service owners for this query or stream
}

// newAuditTenantFilter returns the filter for tenantName, or nil (every entry)
// when tenantName is "". ownerMemo is per query; a follow stream passes a memo
// that sees no owner events and so reads each owner from the store.
func newAuditTenantFilter(tenantName string, ownerMemo *tenant.ServiceOwnerMemo) *auditTenantFilter {
	if tenantName == "" {
		return nil
	}
	return &auditTenantFilter{tenantName: tenantName, ownerMemo: ownerMemo}
}

// allowsEntry reports whether the entry is in the filter's tenant: its
// principal is the tenant's, or its service target is owned by the tenant (a
// failed owner read hides it, fail closed), or another target has the tenant
// as a whole path segment.
func (filter *auditTenantFilter) allowsEntry(ctx context.Context, entry security.AuditEntry) bool {
	if auditPrincipalHasTenantSegment(entry.Principal, filter.tenantName) {
		return true
	}
	serviceName, isServiceTarget := auditTargetService(entry.Target)
	if !isServiceTarget {
		return slices.Contains(strings.Split(entry.Target, "/"), filter.tenantName)
	}
	ownerTenant, ownerError := filter.ownerMemo.OwnerOf(ctx, serviceName)
	return ownerError == nil && ownerTenant != "" && ownerTenant == filter.tenantName
}

// auditTargetService returns the service an audit target is about: only a
// desired/service/ fact key or "service/{name}" (scale and policy-gate
// targets). A bare name such as "dsl" or "cluster" is never a service.
func auditTargetService(auditTarget string) (string, bool) {
	if serviceName, _, isServiceKey := types.SplitServiceFactKey(auditTarget, types.ScanDesiredServices); isServiceKey {
		return serviceName, true
	}
	if serviceName, isServiceTarget := strings.CutPrefix(auditTarget, types.AuditServiceTargetPrefix); isServiceTarget && serviceName != "" {
		return serviceName, true
	}
	return "", false
}

// auditPrincipalHasTenantSegment reports whether tenantName is a whole "/"
// segment of the principal's name after its kind: "service:frontend/ci"
// matches frontend, "service:frontend-admin/ci" and "user:notfrontend" do not.
func auditPrincipalHasTenantSegment(principal string, tenantName string) bool {
	principalName := principal
	if _, nameAfterKind, hasKind := strings.Cut(principal, ":"); hasKind {
		principalName = nameAfterKind
	}
	return slices.Contains(strings.Split(principalName, "/"), tenantName)
}
