// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types

import (
	"fmt"
	"regexp"
	"strings"
)

// Service names and the fact keys built from them (M230, Flow 32 in
// design/runtime-invariant-flows.md). A valid name is one DNS label (D3'); the
// splitters below still read names with "/" that earlier releases stored
// (payments/checkout), so their keys are never read as another service's
// fields, and the reserved segments find stored names whose keys collide.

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
	// quota has no constructor: desired/service/{name}/quota/instances is read
	// by the intent resolver and the fair scheduler (M230 task 2.1 inventory).
	"quota": true,
}

// Per-service sub-keys of the other key spaces keyed by service name (D8 and
// its 2026-12-02 decision): a stored name holding one after its first segment
// has keys that are another service's sub-keys.
const (
	serviceVIPPortSegment     = "port"  // network/vip/service/{name}/port
	serviceExportAllowSegment = "allow" // export/{name}/allow/{tenant}
	serviceImportUsesSegment  = "uses"  // import/{consumer}/uses/{name}
)

// reservedServiceNameSegments is every segment that, after the first segment
// of a stored name, makes its keys collide: the field roots plus the
// per-service sub-keys above (D5', D8).
var reservedServiceNameSegments = buildReservedServiceNameSegments()

// serviceNameSeparator separates the segments of a name stored with "/".
const serviceNameSeparator = "/"

// serviceNameSegmentPattern matches a valid service name, one DNS label, and
// each segment of a stored name with "/" (D3', D8).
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

// ValidateServiceName refuses a service name that is not exactly one DNS
// label; a name with "/" is refused with a hint to use a flat name with owner.
// A flat name equal to a field root (image, port) is valid: its keys split
// unambiguously (spec service-naming, D3').
func ValidateServiceName(serviceName string) error {
	if strings.Contains(serviceName, serviceNameSeparator) {
		return fmt.Errorf("service name %q is not valid: a service name is one DNS label and cannot hold %q; "+
			"give the service a flat name and its team as owner, e.g. \"service checkout { owner payments }\"",
			serviceName, serviceNameSeparator)
	}
	if !serviceNameSegmentPattern.MatchString(serviceName) {
		return fmt.Errorf("service name %q is not a DNS label (lowercase letters, digits and '-', starting and ending with a letter or digit, at most 63 characters)",
			serviceName)
	}
	return nil
}

// SplitServiceFactKey splits a key under a service fact prefix (ScanDesiredServices,
// ScanIntentUserServices, …) into service name and field path, left to right:
// the first segment is always the name's, the first later field root starts the
// field; no root means the declaration marker (empty field path). isServiceKey
// is false outside the prefix or when a name segment is empty (D2).
func SplitServiceFactKey(factKey string, servicePrefix string) (serviceName string, fieldPath string, isServiceKey bool) {
	return splitServiceKeyAtFirstBoundary(factKey, servicePrefix, isServiceFieldRoot)
}

// isServiceFieldRoot reports whether a key segment is a service field root.
func isServiceFieldRoot(keySegment string) bool {
	return serviceFieldRoots[keySegment]
}

// isServiceSubKeySegment reports whether a key segment can never be part of a
// valid service name after its first segment: reserved, or not a DNS label.
func isServiceSubKeySegment(keySegment string) bool {
	return reservedServiceNameSegments[keySegment] || !serviceNameSegmentPattern.MatchString(keySegment)
}

// splitServiceKeyAtFirstBoundary strips servicePrefix and splits the rest at
// the first segment after the first for which isBoundary holds; the part
// before it is the name, the rest the field or sub-key path ("" without one).
// False outside the prefix or when a name segment is empty.
func splitServiceKeyAtFirstBoundary(factKey string, servicePrefix string, isBoundary func(string) bool) (string, string, bool) {
	relativePath, hasPrefix := strings.CutPrefix(factKey, servicePrefix)
	if !hasPrefix || relativePath == "" {
		return "", "", false
	}
	keySegments := strings.Split(relativePath, serviceNameSeparator)
	nameSegmentCount := len(keySegments)
	for segmentIndex := 1; segmentIndex < len(keySegments); segmentIndex++ {
		if isBoundary(keySegments[segmentIndex]) {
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

// SplitServiceVIPUnassignedKey returns the service name of a key under
// ScanNetworkVIPUnassigned, and false for any other key.
func SplitServiceVIPUnassignedKey(factKey string) (serviceName string, isServiceKey bool) {
	serviceName, _, isServiceKey = SplitServiceKeyFromEnd(factKey, ScanNetworkVIPUnassigned, 0)
	return serviceName, isServiceKey
}

// endpointTrailingSegmentCount is the number of segments after the service
// name in endpoint/service/{name}/{instance}/{port}.
const endpointTrailingSegmentCount = 2

// SplitServiceEndpointKey splits an endpoint key, endpoint/service/{name}/
// {instance}/{port}, from the end into service name, instance ID and port
// text; false for any other key.
func SplitServiceEndpointKey(factKey string) (serviceName string, instanceID string, portText string, isEndpointKey bool) {
	serviceName, trailingSegments, isEndpointKey := SplitServiceKeyFromEnd(factKey, ScanEndpoints, endpointTrailingSegmentCount)
	if !isEndpointKey {
		return "", "", "", false
	}
	return serviceName, trailingSegments[0], trailingSegments[1], true
}

// SplitServiceKeyAtSubKey splits a key of a family whose service name is
// followed by a per-service sub-key (export/{name}/allow/{tenant},
// import/{consumer}/uses/{name}, derived/cloud/loadbalancer/{name}/applied_hash):
// the first later segment that is reserved or not a DNS label starts the sub-key.
func SplitServiceKeyAtSubKey(factKey string, servicePrefix string) (serviceName string, subKeyPath string, isServiceKey bool) {
	return splitServiceKeyAtFirstBoundary(factKey, servicePrefix, isServiceSubKeySegment)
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
