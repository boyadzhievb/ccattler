// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types

import (
	"fmt"
	"regexp"
	"strings"
)

// Service names and the fact keys built from them (M230, Flow 32 in
// design/runtime-invariant-flows.md). A name may be hierarchical
// (payments/checkout); a reserved segment never appears in it after the first
// segment, so the first field root in a key always starts the field path.

// serviceFieldRoots is the set of first field segments of service fact keys,
// {prefix}service/{name}/{root}/... (desired, effective, observed, derived and
// both intent layers). TestEveryServiceKeyConstructorUsesARegisteredRoot keeps
// it complete against every key constructor in package types.
var serviceFieldRoots = map[string]bool{
	"activation": true, "cloud_identity": true, "command": true, "config": true,
	"connection": true, "disruption": true, "expose": true, "health": true,
	"image": true, "image_pull_secret": true, "init": true, "instances": true,
	"last_request_time": true, "legacy_secret_api": true, "lifecycle": true,
	"logging": true, "owner": true, "placement": true, "placement_mode": true,
	"priority": true, "probe": true, "pull_policy": true, "qos_class": true,
	"resources": true, "rollout": true, "scale": true, "secret": true,
	"stateful": true, "tag": true, "termination_grace_period": true,
	"update": true, "volume": true,
}

// Per-service sub-keys of the other key spaces keyed by service name (D8 and
// its 2026-12-02 decision): a service name may not hold them after its first
// segment, or its keys would be another service's sub-keys.
const (
	serviceVIPPortSegment     = "port"  // network/vip/service/{name}/port
	serviceExportAllowSegment = "allow" // export/{name}/allow/{tenant}
	serviceImportUsesSegment  = "uses"  // import/{consumer}/uses/{name}
)

// reservedServiceNameSegments is every segment a service name may not hold
// after its first: the field roots plus the per-service sub-keys above.
var reservedServiceNameSegments = buildReservedServiceNameSegments()

// serviceNameSeparator separates the segments of a hierarchical service name.
const serviceNameSeparator = "/"

// serviceNameSegmentPattern matches one segment of a service name: a DNS label,
// so a nested name maps to exactly one DNS name (D8, D9).
var serviceNameSegmentPattern = regexp.MustCompile(`^` + dnsLabelExpression + `$`)

// buildReservedServiceNameSegments returns the field roots plus the
// per-service sub-key segments as one set.
func buildReservedServiceNameSegments() map[string]bool {
	subKeySegments := []string{serviceVIPPortSegment, serviceExportAllowSegment, serviceImportUsesSegment}
	reservedSegments := make(map[string]bool, len(serviceFieldRoots)+len(subKeySegments))
	for rootName := range serviceFieldRoots {
		reservedSegments[rootName] = true
	}
	for _, subKeySegment := range subKeySegments {
		reservedSegments[subKeySegment] = true
	}
	return reservedSegments
}

// ValidateServiceName refuses a service name with a segment that is not a DNS
// label, or with a reserved segment after its first (web/image would be web's
// image key). The first segment is never checked against the reserved set, so
// a flat service may be named image (spec service-naming, D3, D8).
func ValidateServiceName(serviceName string) error {
	nameSegments := strings.Split(serviceName, serviceNameSeparator)
	for segmentIndex, nameSegment := range nameSegments {
		if !serviceNameSegmentPattern.MatchString(nameSegment) {
			return fmt.Errorf("service name %q: segment %q is not a DNS label (lowercase letters, digits and '-', at most 63 characters)",
				serviceName, nameSegment)
		}
		if segmentIndex > 0 && reservedServiceNameSegments[nameSegment] {
			parentName := strings.Join(nameSegments[:segmentIndex], serviceNameSeparator)
			return fmt.Errorf("service name %q: segment %q is reserved (a service field or per-service key), so the name would collide with the keys of service %q; choose another name",
				serviceName, nameSegment, parentName)
		}
	}
	return nil
}

// SplitServiceFactKey splits a key under a service fact prefix (ScanDesiredServices,
// ScanIntentUserServices, …) into service name and field path, left to right:
// the first segment is always the name's, the first later field root starts the
// field; no root means the declaration marker (empty field path). isServiceKey
// is false outside the prefix or when a name segment is empty (D2).
func SplitServiceFactKey(factKey string, servicePrefix string) (serviceName string, fieldPath string, isServiceKey bool) {
	relativePath, hasPrefix := strings.CutPrefix(factKey, servicePrefix)
	if !hasPrefix || relativePath == "" {
		return "", "", false
	}
	keySegments := strings.Split(relativePath, serviceNameSeparator)
	nameSegmentCount := len(keySegments)
	for segmentIndex := 1; segmentIndex < len(keySegments); segmentIndex++ {
		if serviceFieldRoots[keySegments[segmentIndex]] {
			nameSegmentCount = segmentIndex
			break
		}
	}
	if !allSegmentsNonEmpty(keySegments[:nameSegmentCount]) {
		return "", "", false
	}
	return strings.Join(keySegments[:nameSegmentCount], serviceNameSeparator),
		strings.Join(keySegments[nameSegmentCount:], serviceNameSeparator), true
}

// SplitServiceKeyFromEnd splits a key whose service name is followed by a fixed
// number of segments (endpoint/service/{name}/{instance}/{port} has two) into
// the name and those trailing segments. isServiceKey is false outside the
// prefix, with too few segments, or when any segment is empty.
func SplitServiceKeyFromEnd(factKey string, servicePrefix string, trailingSegmentCount int) (serviceName string, trailingSegments []string, isServiceKey bool) {
	relativePath, hasPrefix := strings.CutPrefix(factKey, servicePrefix)
	if !hasPrefix {
		return "", nil, false
	}
	keySegments := strings.Split(relativePath, serviceNameSeparator)
	nameSegmentCount := len(keySegments) - trailingSegmentCount
	if nameSegmentCount < 1 || !allSegmentsNonEmpty(keySegments) {
		return "", nil, false
	}
	return strings.Join(keySegments[:nameSegmentCount], serviceNameSeparator), keySegments[nameSegmentCount:], true
}

// SplitServiceVIPKey splits a key under ScanNetworkVIPs into the service name
// and whether it is the VIP port key ({name}/port) rather than the VIP address
// ({name}). A flat service named port keeps its address key; port is reserved
// only after the first segment, so the split is unambiguous (D8).
func SplitServiceVIPKey(factKey string) (serviceName string, isPortKey bool, isServiceKey bool) {
	serviceName, trailingSegments, isServiceKey := SplitServiceKeyFromEnd(factKey, ScanNetworkVIPs, 1)
	if isServiceKey && trailingSegments[0] == serviceVIPPortSegment {
		return serviceName, true, true
	}
	serviceName, _, isServiceKey = SplitServiceKeyFromEnd(factKey, ScanNetworkVIPs, 0)
	return serviceName, false, isServiceKey
}

// allSegmentsNonEmpty reports whether no segment of a split key is empty.
func allSegmentsNonEmpty(keySegments []string) bool {
	for _, keySegment := range keySegments {
		if keySegment == "" {
			return false
		}
	}
	return true
}
