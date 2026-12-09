// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package tenant

import (
	"context"
	"errors"
	"fmt"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// team_fact_stream.go opens a team reader's watch stream without a gap (M296
// D4): it reads what decides visibility as a snapshot at known revisions,
// then watches from the first snapshot revision + 1, so every later event is
// judged against state that was exact when the stream started.

// ErrTeamStreamMissedEvents is returned for a watch event that says events
// were dropped or compacted: the stream's view may be stale and it must end.
var ErrTeamStreamMissedEvents = errors.New("the stream may have missed events")

// TeamStreamFilter decides each event of one team stream. It owns the
// stream's owner memo and instance attributions; one goroutine uses it.
type TeamStreamFilter struct {
	teamNames    []string                 // teamNames are the reader's teams
	ownerMemo    *ServiceOwnerMemo        // ownerMemo follows the owners under the watch prefix
	instanceMemo *InstanceAttributionMemo // instanceMemo holds the stream's instance attributions
}

// NewTeamStreamFilter returns the filter of a team stream over the given
// owner memo and instance attributions.
func NewTeamStreamFilter(teamNames []string, ownerMemo *ServiceOwnerMemo, instanceMemo *InstanceAttributionMemo) *TeamStreamFilter {
	return &TeamStreamFilter{teamNames: teamNames, ownerMemo: ownerMemo, instanceMemo: instanceMemo}
}

// AdmitEvent reports whether event may be delivered to the team reader. A
// missed-event signal returns ErrTeamStreamMissedEvents, a changed instance
// attribution ErrTeamStreamVisibilityChanged and a failed lookup its error:
// each ends the stream (D5, D9). Every event updates the owners. A put of an
// instance fact first re-checks the instance (D9); a delete is judged from
// the cache, which drops an instance only once its mapping is gone at a
// revision the stream has fully processed (D13). The job marker never passes.
func (streamFilter *TeamStreamFilter) AdmitEvent(ctx context.Context, event store.Event) (bool, error) {
	if event.Type == store.EventOverflow || event.Type == store.EventCompacted {
		return false, ErrTeamStreamMissedEvents
	}
	if advanceError := streamFilter.instanceMemo.advanceStreamRevision(ctx, event.Fact.Revision); advanceError != nil {
		return false, advanceError
	}
	streamFilter.ownerMemo.ObserveEvent(event)
	if attribution := classifyFactKey(event.Fact.Key); attribution.kind == factInstanceKeyed && event.Type == store.EventPut {
		if recheckError := streamFilter.instanceMemo.recheckInstance(ctx, attribution.instanceID); recheckError != nil {
			return false, recheckError
		}
	}
	visible, lookupError := IsFactVisibleToTeams(ctx, event.Fact.Key, streamFilter.teamNames, streamFilter.ownerMemo, streamFilter.instanceMemo)
	streamFilter.instanceMemo.observeInstanceKeyDeletion(event)
	if _, isJobMarker := types.JobMarkerInstanceID(event.Fact.Key); isJobMarker {
		return false, lookupError // a job fact: never forwarded, whatever the cache says
	}
	return visible, lookupError
}

// OpenTeamFactStream takes the stream's snapshot on attributionStore (the
// owners it follows at R0, then, when the prefix can hold instance facts,
// the job markers at R1 and the mappings) and opens a direct store watch
// from the first snapshot revision + 1. A failed read or watch is returned.
func OpenTeamFactStream(ctx context.Context, attributionStore store.StateStore, watchPrefix string, teamNames []string) (<-chan store.Event, *TeamStreamFilter, error) {
	ownerMemo, ownerError := NewStreamServiceOwnerMemo(ctx, attributionStore, watchPrefix)
	if ownerError != nil {
		return nil, nil, ownerError
	}
	instanceMemo := NewInstanceAttributionMemo(attributionStore)
	snapshotRevision := ownerMemo.snapshotRevision
	if prefixOverlapsInstanceFamily(watchPrefix) {
		markerScanRevision, tableError := instanceMemo.loadSnapshotTable(ctx)
		if tableError != nil {
			return nil, nil, fmt.Errorf("reading instance attributions for the stream: %w", tableError)
		}
		if snapshotRevision == 0 {
			snapshotRevision = markerScanRevision
		}
	}
	if snapshotRevision == 0 {
		currentRevision, revisionError := attributionStore.Revision(ctx)
		if revisionError != nil {
			return nil, nil, fmt.Errorf("reading the stream's start revision: %w", revisionError)
		}
		snapshotRevision = currentRevision
	}
	eventChannel, watchError := attributionStore.Watch(ctx, watchPrefix, store.WatchOption{Prefix: true, StartRevision: snapshotRevision + 1})
	if watchError != nil {
		return nil, nil, fmt.Errorf("watching %s: %w", watchPrefix, watchError)
	}
	return eventChannel, NewTeamStreamFilter(teamNames, ownerMemo, instanceMemo), nil
}
