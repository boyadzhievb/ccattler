// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types

import (
	"slices"
	"strings"

	"github.com/boyadzhievb/ccattler/store"
)

// StoredServiceNameCollision is a service stored before the M230 name rule
// whose name holds a reserved segment, so its keys are another service's keys.
type StoredServiceNameCollision struct {
	ServiceName     string // ServiceName is the invalid stored name, e.g. web/image.
	ReservedSegment string // ReservedSegment is its first reserved segment after the first, e.g. image.
	CollidingKey    string // CollidingKey is the key it shares with DamagedService, e.g. desired/service/web/image.
	DamagedService  string // DamagedService is the valid service whose key it shares, e.g. web.
}

// Covers reports whether writing factKey would touch the collision: the
// colliding key itself or a key under it (the invalid service's subtree, D6).
func (collision StoredServiceNameCollision) Covers(factKey string) bool {
	return factKey == collision.CollidingKey || strings.HasPrefix(factKey, collision.CollidingKey+serviceNameSeparator)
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

// FindStoredServiceNameCollisions finds stored invalid names through their
// image fact (D5): every desired/service/{name}/image key whose name holds a
// reserved segment and whose declaration key desired/service/{name} exists
// (with any value: a marker may be overwritten, D4). Sorted by name.
func FindStoredServiceNameCollisions(desiredServiceFacts []store.Fact) []StoredServiceNameCollision {
	storedKeys := make(map[string]bool, len(desiredServiceFacts))
	for _, fact := range desiredServiceFacts {
		storedKeys[fact.Key] = true
	}
	var collisions []StoredServiceNameCollision
	for _, fact := range desiredServiceFacts {
		candidateName, isImageKey := strings.CutSuffix(strings.TrimPrefix(fact.Key, ScanDesiredServices), serviceNameSeparator+"image")
		if !isImageKey || !strings.HasPrefix(fact.Key, ScanDesiredServices) || !storedKeys[KeyDesiredService(candidateName)] {
			continue
		}
		if collision, collides := describeServiceNameCollision(candidateName); collides {
			collisions = append(collisions, collision)
		}
	}
	slices.SortFunc(collisions, func(left StoredServiceNameCollision, right StoredServiceNameCollision) int {
		return strings.Compare(left.ServiceName, right.ServiceName)
	})
	return collisions
}

// describeServiceNameCollision returns the collision of a name holding a
// reserved segment after its first, or false for a name without one.
func describeServiceNameCollision(serviceName string) (StoredServiceNameCollision, bool) {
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
		return StoredServiceNameCollision{ServiceName: serviceName, ReservedSegment: reservedSegment,
			CollidingKey: collidingKey, DamagedService: damagedService}, true
	}
	return StoredServiceNameCollision{}, false
}
