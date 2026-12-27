// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package tenant

import (
	"sort"
	"strings"

	"github.com/boyadzhievb/ccattler/types"
)

// fact_attribution.go is the allowlist of key families a team reader may be
// shown, each attributed to a service directly or through an instance (M296
// D1, spec service-ownership). A key outside the table is unattributed and
// hidden from team readers, so a store area added later stays hidden until
// it is attributed on purpose.

// factAttributionKind says how a fact key is attributed to a service.
type factAttributionKind string

const (
	// factUnattributed keys belong to no service: hidden from team readers.
	factUnattributed factAttributionKind = "unattributed"
	// factServiceKeyed keys name their service.
	factServiceKeyed factAttributionKind = "service"
	// factInstanceKeyed keys name an instance, whose service decides.
	factInstanceKeyed factAttributionKind = "instance"
)

// factAttribution is the classification of one fact key.
type factAttribution struct {
	kind        factAttributionKind // kind says how the key is attributed
	serviceName string              // serviceName is set for a service-keyed key
	instanceID  string              // instanceID is set for an instance-keyed key
}

// attributableKeyFamily is one row of the allowlist: a key prefix and how
// a key under it names its service or instance.
type attributableKeyFamily struct {
	prefix            string                              // prefix is the family's key prefix, ending in "/"
	kind              factAttributionKind                 // kind is factServiceKeyed or factInstanceKeyed
	splitServiceName  func(factKey string) (string, bool) // splitServiceName returns a service-keyed key's service
	instanceIDSegment int                                 // instanceIDSegment is the instance ID's segment index after prefix
}

// serviceFactFamily is a {layer}/service/{name}/{field} family, split by
// types.SplitServiceFactKey at the first field root.
func serviceFactFamily(prefix string) attributableKeyFamily {
	return attributableKeyFamily{prefix: prefix, kind: factServiceKeyed, splitServiceName: func(factKey string) (string, bool) {
		serviceName, _, isServiceKey := types.SplitServiceFactKey(factKey, prefix)
		return serviceName, isServiceKey
	}}
}

// instanceFamily is a family whose keys hold an instance ID at idSegment.
func instanceFamily(prefix string, idSegment int) attributableKeyFamily {
	return attributableKeyFamily{prefix: prefix, kind: factInstanceKeyed, instanceIDSegment: idSegment}
}

// attributableKeyFamilies is the allowlist (D1). Cloud load-balancer keys are
// service-keyed but deliberately absent (user decision 2026-12-08).
var attributableKeyFamilies = []attributableKeyFamily{
	serviceFactFamily(types.ScanDesiredServices),
	serviceFactFamily(types.ScanEffectiveServices),
	serviceFactFamily(types.ScanObservedServices),
	serviceFactFamily(types.ScanDerivedServices),
	serviceFactFamily(types.ScanIntentUserServices),
	serviceFactFamily(types.ScanIntentAutoscalerServices),
	{prefix: types.ScanEndpoints, kind: factServiceKeyed, splitServiceName: func(factKey string) (string, bool) {
		serviceName, _, _, isEndpointKey := types.SplitServiceEndpointKey(factKey)
		return serviceName, isEndpointKey
	}},
	{prefix: types.ScanNetworkVIPs, kind: factServiceKeyed, splitServiceName: func(factKey string) (string, bool) {
		serviceName, _, isVIPKey := types.SplitServiceVIPKey(factKey)
		return serviceName, isVIPKey
	}},
	{prefix: types.ScanNetworkVIPUnassigned, kind: factServiceKeyed, splitServiceName: types.SplitServiceVIPUnassignedKey},
	instanceFamily(types.ScanObservedInstances, 0),
	instanceFamily(types.ScanDerivedInstances, 0),
	instanceFamily(types.ScanPlacements, 0),
	instanceFamily(types.PrefixPlacement+"/node/", 1), // placement/node/{node}/{instance}
	instanceFamily(types.ScanNetworkAllocations, 0),
	instanceFamily(types.ScanObservedTelemetryInstances, 0),
}

// familyByPrefix indexes attributableKeyFamilies by prefix for an O(1)
// lookup of a key's leading segments.
var familyByPrefix = indexKeyFamiliesByPrefix(attributableKeyFamilies)

// familyPrefixSegmentCounts are the segment counts of the family prefixes,
// longest first, so the longest matching prefix wins.
var familyPrefixSegmentCounts = collectFamilyPrefixSegmentCounts(attributableKeyFamilies)

// sortedInstanceFamilyPrefixes are the instance-keyed family prefixes, sorted.
var sortedInstanceFamilyPrefixes = collectInstanceFamilyPrefixes(attributableKeyFamilies)

// indexKeyFamiliesByPrefix maps each family's prefix to the family.
func indexKeyFamiliesByPrefix(families []attributableKeyFamily) map[string]attributableKeyFamily {
	index := make(map[string]attributableKeyFamily, len(families))
	for _, family := range families {
		index[family.prefix] = family
	}
	return index
}

// collectFamilyPrefixSegmentCounts returns the distinct segment counts of
// the family prefixes, largest first.
func collectFamilyPrefixSegmentCounts(families []attributableKeyFamily) []int {
	countSet := make(map[int]bool)
	for _, family := range families {
		countSet[strings.Count(family.prefix, "/")] = true
	}
	segmentCounts := make([]int, 0, len(countSet))
	for segmentCount := range countSet {
		segmentCounts = append(segmentCounts, segmentCount)
	}
	sort.Sort(sort.Reverse(sort.IntSlice(segmentCounts)))
	return segmentCounts
}

// collectInstanceFamilyPrefixes returns the instance-keyed prefixes, sorted.
func collectInstanceFamilyPrefixes(families []attributableKeyFamily) []string {
	var instancePrefixes []string
	for _, family := range families {
		if family.kind == factInstanceKeyed {
			instancePrefixes = append(instancePrefixes, family.prefix)
		}
	}
	sort.Strings(instancePrefixes)
	return instancePrefixes
}

// classifyFactKey attributes a fact key through the allowlist: the family
// with the longest matching prefix names the service or the instance; any
// other key, or a key its family cannot split, is unattributed.
func classifyFactKey(factKey string) factAttribution {
	family, found := lookupKeyFamily(factKey)
	if !found {
		return factAttribution{kind: factUnattributed}
	}
	if family.kind == factServiceKeyed {
		if serviceName, isServiceKey := family.splitServiceName(factKey); isServiceKey && serviceName != "" {
			return factAttribution{kind: factServiceKeyed, serviceName: serviceName}
		}
		return factAttribution{kind: factUnattributed}
	}
	keySegments := strings.Split(strings.TrimPrefix(factKey, family.prefix), "/")
	if len(keySegments) <= family.instanceIDSegment || keySegments[family.instanceIDSegment] == "" {
		return factAttribution{kind: factUnattributed}
	}
	return factAttribution{kind: factInstanceKeyed, instanceID: keySegments[family.instanceIDSegment]}
}

// lookupKeyFamily returns the family whose prefix is the longest leading
// segment run of factKey.
func lookupKeyFamily(factKey string) (attributableKeyFamily, bool) {
	for _, segmentCount := range familyPrefixSegmentCounts {
		if candidatePrefix, hasSegments := leadingSegments(factKey, segmentCount); hasSegments {
			if family, found := familyByPrefix[candidatePrefix]; found {
				return family, true
			}
		}
	}
	return attributableKeyFamily{}, false
}

// leadingSegments returns the first segmentCount segments of factKey with
// their trailing "/", and false when the key has fewer.
func leadingSegments(factKey string, segmentCount int) (string, bool) {
	endIndex := 0
	for range segmentCount {
		slashIndex := strings.IndexByte(factKey[endIndex:], '/')
		if slashIndex < 0 {
			return "", false
		}
		endIndex += slashIndex + 1
	}
	return factKey[:endIndex], true
}

// prefixOverlapsInstanceFamily reports whether a scan or watch prefix can
// return instance-keyed facts: it lies inside an instance family or holds one.
func prefixOverlapsInstanceFamily(prefix string) bool {
	for _, instancePrefix := range sortedInstanceFamilyPrefixes {
		if strings.HasPrefix(instancePrefix, prefix) || strings.HasPrefix(prefix, instancePrefix) {
			return true
		}
	}
	return false
}
