// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"context"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// storedInvalidServiceNameMessage is logged once per stored invalid name.
const storedInvalidServiceNameMessage = "stored service name breaks the service name rule; " +
	"its keys collide with another service's, and applies touching the colliding key are refused until it is removed (M206)"

// reportStoredInvalidServiceNames logs every stored service name that breaks
// the service name rule, with its colliding key and the service it may have
// damaged, and never stops the server (spec service-naming, design D5).
func reportStoredInvalidServiceNames(ctx context.Context, factStore store.StateStore, logger *logging.Logger) {
	desiredServiceFacts, scanError := factStore.Scan(ctx, types.ScanDesiredServices)
	if scanError != nil {
		logger.Warn("stored service names not checked", "error", scanError.Error())
		return
	}
	for _, collision := range types.FindStoredServiceNameCollisions(desiredServiceFacts) {
		logger.Warn(storedInvalidServiceNameMessage, "service", collision.ServiceName,
			"reserved_segment", collision.ReservedSegment, "colliding_key", collision.CollidingKey,
			"possibly_damaged_service", collision.DamagedService)
	}
}
