// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package tenant

import (
	"context"

	"github.com/boyadzhievb/ccattler/store"
)

// visibility_adapter_test.go maps the three read paths the M296 interleaving
// tests drive (single key, scan, stream) onto the package's visibility API,
// so the test bodies stay the same while the API changes (task 1.1).

// admitTeamStreamEvent decides one stream event for the team reader.
type admitTeamStreamEvent func(ctx context.Context, event store.Event) (bool, error)

// isKeyVisibleForTeams is the single-key path: one fact key, one read.
func isKeyVisibleForTeams(ctx context.Context, attributionStore store.StateStore, factKey string, teamNames []string) (bool, error) {
	return IsFactVisibleToTeams(ctx, factKey, teamNames, NewServiceOwnerMemo(attributionStore), NewInstanceAttributionMemo(attributionStore))
}

// scanVisibleForTeams is the scan path: one prefix scan, one read.
func scanVisibleForTeams(ctx context.Context, attributionStore store.StateStore, prefix string, teamNames []string) ([]store.Fact, error) {
	return ScanVisibleToTeams(ctx, attributionStore, NewServiceOwnerMemo(attributionStore), NewInstanceAttributionMemo(attributionStore), prefix, teamNames)
}

// openTeamStreamForTest is the stream path: it opens a team stream on
// watchPrefix and returns its events and the decision for each.
func openTeamStreamForTest(ctx context.Context, attributionStore store.StateStore, watchPrefix string, teamNames []string) (<-chan store.Event, admitTeamStreamEvent, error) {
	eventChannel, streamFilter, openError := OpenTeamFactStream(ctx, attributionStore, watchPrefix, teamNames)
	if openError != nil {
		return nil, nil, openError
	}
	return eventChannel, streamFilter.AdmitEvent, nil
}
