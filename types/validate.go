// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// validResourceNamePattern matches service, node, and instance names: lowercase
// alphanumeric with hyphens allowed, 1-253 characters (same constraint as DNS
// labels). Prevents path traversal and store key injection.
var validResourceNamePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,251}[a-z0-9])?$`)

// MaxResourceNameLength is the maximum allowed length for a resource name.
const MaxResourceNameLength = 253

// ValidateResourceName checks that a name is safe to use as a component of a
// store key path. Returns nil if valid, an error describing the problem
// otherwise. Use this at API boundaries before constructing store keys from
// user-supplied names.
func ValidateResourceName(resourceName string) error {
	if resourceName == "" {
		return fmt.Errorf("resource name must not be empty")
	}
	if len(resourceName) > MaxResourceNameLength {
		return fmt.Errorf("resource name %q exceeds maximum length %d", resourceName, MaxResourceNameLength)
	}
	if !validResourceNamePattern.MatchString(resourceName) {
		return fmt.Errorf("resource name %q is invalid: must be lowercase alphanumeric with hyphens, cannot start or end with hyphen", resourceName)
	}
	return nil
}

// dnsLabelExpression matches one lowercase DNS label (RFC 1123): letters,
// digits and '-', at most 63 characters, no '-' at either end. Shared by node
// IDs and service name segments (M230 D8).
const dnsLabelExpression = `[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?`

// validNodeIDPattern matches node IDs: a lowercase DNS name of one or more
// labels separated by dots. Node IDs become store key segments and the mTLS
// principal "node:<id>", so slashes and other separators are rejected.
var validNodeIDPattern = regexp.MustCompile(`^` + dnsLabelExpression + `(\.` + dnsLabelExpression + `)*$`)

// ValidateNodeID checks that a node ID is a lowercase DNS name of at most
// MaxResourceNameLength characters. Use this before issuing a node identity
// or constructing store keys from a node-supplied ID.
func ValidateNodeID(nodeID string) error {
	if nodeID == "" {
		return fmt.Errorf("node ID must not be empty")
	}
	if len(nodeID) > MaxResourceNameLength {
		return fmt.Errorf("node ID %q exceeds maximum length %d", nodeID, MaxResourceNameLength)
	}
	if !validNodeIDPattern.MatchString(nodeID) {
		return fmt.Errorf("node ID %q is invalid: must be a lowercase DNS name (letters, digits, hyphens, dots)", nodeID)
	}
	return nil
}

// validSecretNamePattern matches hierarchical secret names: one or more
// path segments separated by dots or slashes, where each segment is
// lowercase alphanumeric with hyphens. Prevents path traversal and
// store key injection.
var validSecretNamePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,251}[a-z0-9])?([./][a-z0-9]([a-z0-9-]{0,251}[a-z0-9])?)*$`)

// ValidateSecretName checks that a secret name is safe to use in a store key
// path. Secret names may contain dots or slashes for hierarchical scoping
// (e.g. "airflow.db-password", "payments/db-password") but each segment
// must be a valid resource name.
func ValidateSecretName(secretName string) error {
	if secretName == "" {
		return fmt.Errorf("secret name must not be empty")
	}
	if len(secretName) > MaxResourceNameLength {
		return fmt.Errorf("secret name %q exceeds maximum length %d", secretName, MaxResourceNameLength)
	}
	if strings.Contains(secretName, "..") {
		return fmt.Errorf("secret name %q contains path traversal", secretName)
	}
	if !validSecretNamePattern.MatchString(secretName) {
		return fmt.Errorf("secret name %q is invalid: segments must be lowercase alphanumeric with hyphens, separated by dots or slashes", secretName)
	}
	return nil
}

// ParseDurationSeconds parses a human-friendly duration string like "60s" or
// "5m" into whole seconds. Falls back to plain integer parsing. Returns 0 if
// the string cannot be parsed.
func ParseDurationSeconds(durationString string) int {
	durationString = strings.TrimSpace(durationString)
	if strings.HasSuffix(durationString, "s") {
		seconds, _ := strconv.Atoi(strings.TrimSuffix(durationString, "s"))
		return seconds
	}
	if strings.HasSuffix(durationString, "m") {
		minutes, _ := strconv.Atoi(strings.TrimSuffix(durationString, "m"))
		return minutes * 60
	}
	seconds, _ := strconv.Atoi(durationString)
	return seconds
}

// IsSystemOwnedSecretName reports whether a secret name (relative to
// secrets/) is system-owned (gate TLS keys under route/): users cannot read,
// write, delete or reference it, and it is hidden from secret listings.
func IsSystemOwnedSecretName(secretName string) bool {
	return strings.HasPrefix(secretName, SecretNameRouteTLSKeyPrefix)
}

// GateUsesKeySecret reports whether a gate's private key is the user secret
// named by tls/key_secret: only in manual mode, and never a system-owned name.
// Otherwise a TLS gate uses its system key (secrets/route/{gate}/tls/key).
// Delivery, RouteTLSController and the gate-key migration share this rule.
func GateUsesKeySecret(tlsMode RouteTLSMode, keySecretName string) bool {
	return tlsMode == RouteTLSModeManual && keySecretName != "" && !IsSystemOwnedSecretName(keySecretName)
}
