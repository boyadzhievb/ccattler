// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types

import (
	"slices"
	"strings"

	"github.com/boyadzhievb/ccattler/store"
)

// StoredInvalidServiceName is a service stored before the M230 name rule
// whose name is not one DNS label (D5'). When it holds a reserved segment
// after its first, its keys collide with another service's: CollidingKey and
// DamagedService are set; a nested name without one (payments/checkout) has
// them empty and its facts stay its own.
type StoredInvalidServiceName struct {
	ServiceName     string // ServiceName is the invalid stored name, e.g. web/image.
	ReservedSegment string // ReservedSegment is its first reserved segment after the first, e.g. image ("" if none).
	CollidingKey    string // CollidingKey is the key it shares with DamagedService, e.g. desired/service/web/image ("" if none).
	DamagedService  string // DamagedService is the service whose key it shares, e.g. web ("" if none).
}

// Collides reports whether the stored name shares a key with another service.
func (invalidName StoredInvalidServiceName) Collides() bool {
	return invalidName.CollidingKey != ""
}

// Covers reports whether writing factKey would touch a collision: the
// colliding key itself or a key under it (the invalid service's subtree, D6).
// A name that collides with nothing covers no key.
func (invalidName StoredInvalidServiceName) Covers(factKey string) bool {
	return invalidName.Collides() && (factKey == invalidName.CollidingKey ||
		strings.HasPrefix(factKey, invalidName.CollidingKey+serviceNameSeparator))
}

// collidingKeyBuilders build, for a reserved segment that is not a field
// root, the key of the damaged service the name collides with.
var collidingKeyBuilders = map[string]func(damagedService string) string{
	serviceVIPPortSegment: KeyNetworkVIPServicePort,
	serviceExportAllowSegment: func(damagedService string) string {
		return strings.TrimSuffix(ScanExportServiceAllowTenants(damagedService), "/")
	},
	serviceImportUsesSegment: func(damagedService string) string {
		return strings.TrimSuffix(ScanImportsForService(damagedService), "/")
	},
}

// FindStoredInvalidServiceNames finds stored invalid names through their image
// fact (D5'): every desired/service/{name}/image key whose name breaks
// ValidateServiceName and whose declaration key desired/service/{name}
// exists (with any value: a marker may be overwritten, D4). Sorted by name.
func FindStoredInvalidServiceNames(desiredServiceFacts []store.Fact) []StoredInvalidServiceName {
	storedKeys := make(map[string]bool, len(desiredServiceFacts))
	for _, fact := range desiredServiceFacts {
		storedKeys[fact.Key] = true
	}
	var invalidNames []StoredInvalidServiceName
	for _, fact := range desiredServiceFacts {
		candidateName, isImageKey := strings.CutSuffix(strings.TrimPrefix(fact.Key, ScanDesiredServices), serviceNameSeparator+"image")
		if !isImageKey || !strings.HasPrefix(fact.Key, ScanDesiredServices) || !storedKeys[KeyDesiredService(candidateName)] ||
			ValidateServiceName(candidateName) == nil {
			continue
		}
		invalidNames = append(invalidNames, describeStoredInvalidServiceName(candidateName))
	}
	slices.SortFunc(invalidNames, func(left StoredInvalidServiceName, right StoredInvalidServiceName) int {
		return strings.Compare(left.ServiceName, right.ServiceName)
	})
	return invalidNames
}

// describeStoredInvalidServiceName returns the stored name with its collision:
// the first reserved segment after the first gives the colliding key and the
// damaged service; without one the name collides with nothing.
func describeStoredInvalidServiceName(serviceName string) StoredInvalidServiceName {
	nameSegments := strings.Split(serviceName, serviceNameSeparator)
	for segmentIndex := 1; segmentIndex < len(nameSegments); segmentIndex++ {
		reservedSegment := nameSegments[segmentIndex]
		if !reservedServiceNameSegments[reservedSegment] {
			continue
		}
		damagedService := strings.Join(nameSegments[:segmentIndex], serviceNameSeparator)
		collidingKey := KeyDesiredService(damagedService) + serviceNameSeparator + reservedSegment
		if buildCollidingKey, isSubKeySegment := collidingKeyBuilders[reservedSegment]; isSubKeySegment {
			collidingKey = buildCollidingKey(damagedService)
		}
		return StoredInvalidServiceName{ServiceName: serviceName, ReservedSegment: reservedSegment,
			CollidingKey: collidingKey, DamagedService: damagedService}
	}
	return StoredInvalidServiceName{ServiceName: serviceName}
}
