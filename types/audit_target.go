// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types

// AuditServiceTargetPrefix starts the audit target that names a service,
// "service/{name}"; the team audit view reads it back as a service (M230).
const AuditServiceTargetPrefix = "service/"

// AuditServiceTarget returns the audit target of an action on a service as a
// whole (a scale request, a policy-gate quota or security denial).
func AuditServiceTarget(serviceName string) string {
	return AuditServiceTargetPrefix + serviceName
}
