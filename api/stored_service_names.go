// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"fmt"
	"net/http"
	"slices"

	"github.com/boyadzhievb/ccattler/lang"
	"github.com/boyadzhievb/ccattler/types"
)

// refuseStoredNameCollisions refuses an apply that would write a key colliding
// with a stored invalid service name (M230 D6, D5'): one scan of
// desired/service/ per apply, run by the admission hook of both apply paths.
// Names that collide with nothing refuse nothing. Returns the HTTP status and
// the refusal, or 0 and nil; a failed scan refuses (fail-closed).
func (apiServer *Server) refuseStoredNameCollisions(requestContext context.Context, facts []lang.Fact) (int, error) {
	desiredServiceFacts, scanError := apiServer.factStore.Scan(requestContext, types.ScanDesiredServices)
	if scanError != nil {
		return http.StatusInternalServerError, fmt.Errorf("checking stored service names: %w", scanError)
	}
	collisions := slices.DeleteFunc(types.FindStoredInvalidServiceNames(desiredServiceFacts),
		func(invalidName types.StoredInvalidServiceName) bool { return !invalidName.Collides() })
	if len(collisions) == 0 {
		return 0, nil
	}
	for _, compiledFact := range facts {
		for _, collision := range collisions {
			if collision.Covers(compiledFact.Key) {
				return http.StatusBadRequest, fmt.Errorf(
					"%s would be written over the stored service %q, whose name holds the reserved segment %q and shares the key %s with service %q; "+
						"the apply is refused until %q is removed (M206)",
					compiledFact.Key, collision.ServiceName, collision.ReservedSegment, collision.CollidingKey,
					collision.DamagedService, collision.ServiceName)
			}
		}
	}
	return 0, nil
}
