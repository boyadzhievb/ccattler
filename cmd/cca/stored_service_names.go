// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"context"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// storedCollidingServiceNameMessage is logged once per stored invalid name
// whose keys collide with another service's (D5').
const storedCollidingServiceNameMessage = "stored service name is not valid and shares a key with another service; " +
	"the key's original owner cannot be determined (either declaration order leaves one value), it is read only as the " +
	"possibly damaged service's field, and applies writing it are refused until the name is removed (M206)"

// storedNestedServiceNameMessage is logged once per stored invalid name that
// collides with nothing (D5').
const storedNestedServiceNameMessage = "stored service name is no longer valid (a service name is one DNS label); " +
	"it shares no key with another service and keeps its facts; apply it under a flat name with owner, and remove it with M206"

// reportStoredInvalidServiceNames logs every stored service name that breaks
// the service name rule and never stops the server (spec service-naming,
// design D5'): colliding names with their shared key and the service it may
// have damaged, other names as no longer valid.
func reportStoredInvalidServiceNames(ctx context.Context, factStore store.StateStore, logger *logging.Logger) {
	desiredServiceFacts, scanError := factStore.Scan(ctx, types.ScanDesiredServices)
	if scanError != nil {
		logger.Warn("stored service names not checked", "error", scanError.Error())
		return
	}
	for _, invalidName := range types.FindStoredInvalidServiceNames(desiredServiceFacts) {
		if !invalidName.Collides() {
			logger.Warn(storedNestedServiceNameMessage, "service", invalidName.ServiceName)
			continue
		}
		logger.Warn(storedCollidingServiceNameMessage, "service", invalidName.ServiceName,
			"reserved_segment", invalidName.ReservedSegment, "colliding_key", invalidName.CollidingKey,
			"possibly_damaged_service", invalidName.DamagedService)
	}
}
