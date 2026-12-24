// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"errors"
	"maps"
	"strconv"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// A re-created instance ID has a higher incarnation (M339). The agent replaces
// a container of an earlier one, and every write about an instance compares the
// incarnation it was observed on (placementGuard), so the store refuses it
// once the instance was re-created.

// unmatchableRevision is a compare revision no key ever has: a write guarded by
// it is always refused.
const unmatchableRevision int64 = -1

// instanceIncarnation is derived/instance/{id}/incarnation as one read saw it.
type instanceIncarnation struct {
	number     int64 // number counts the re-creations of the ID; 0: none recorded.
	revision   int64 // revision is the key's revision; 0: it must still not exist.
	unreadable bool  // unreadable is true when the read failed: the instance is left alone.
	superseded bool  // superseded is true when the container being removed is of an earlier incarnation.
}

// guard returns the compare that refuses a write once the incarnation changed
// after this read.
func (incarnation instanceIncarnation) guard(instanceID string) store.Compare {
	compare := store.Compare{Key: types.KeyDerivedInstanceIncarnation(instanceID), Revision: incarnation.revision}
	if incarnation.unreadable || incarnation.superseded {
		compare.Revision = unmatchableRevision
	}
	return compare
}

// readIncarnationNumber returns the number stored under key and its revision, 0
// and 0 for a missing key; a read error is returned, a corrupt value logged as 0.
func (instanceFactWriter instanceFactWriter) readIncarnationNumber(ctx context.Context, key string) (int64, int64, error) {
	fact, readError := instanceFactWriter.factStore.Get(ctx, key)
	if errors.Is(readError, store.ErrKeyNotFound) {
		return 0, 0, nil
	}
	if readError != nil {
		return 0, 0, readError
	}
	number, parseError := strconv.ParseInt(string(fact.Value), 10, 64)
	if parseError != nil {
		logging.Default().Error("corrupt incarnation", "key", key, "value", string(fact.Value), "error", parseError.Error())
		return 0, fact.Revision, nil
	}
	return number, fact.Revision, nil
}

// readRecordedIncarnation reads the incarnation the instance controller
// recorded for the instance.
func (instanceFactWriter instanceFactWriter) readRecordedIncarnation(ctx context.Context, instanceID string) instanceIncarnation {
	number, revision, readError := instanceFactWriter.readIncarnationNumber(ctx, types.KeyDerivedInstanceIncarnation(instanceID))
	if readError != nil {
		logging.Default().Warn("cannot read the instance's incarnation, leaving it until the next cycle",
			"agent", instanceFactWriter.nodeID, "instance", instanceID, "error", readError.Error())
		return instanceIncarnation{unreadable: true}
	}
	return instanceIncarnation{number: number, revision: revision}
}

// isObservedOnRecordedIncarnation reports whether the published incarnation is
// the recorded one, so probes and telemetry may report on the container. It
// reads the store only, for callers outside the reconcile loop.
func (instanceFactWriter instanceFactWriter) isObservedOnRecordedIncarnation(ctx context.Context, instanceInfo placedInstanceInfo) bool {
	if instanceInfo.incarnation.unreadable {
		return false
	}
	if instanceInfo.incarnation.number == 0 {
		return true
	}
	number, _, readError := instanceFactWriter.readIncarnationNumber(ctx, types.KeyObservedInstanceIncarnation(instanceInfo.id))
	return readError == nil && number == instanceInfo.incarnation.number
}

// startedIncarnation returns the incarnation the instance's container was
// started on: what this process started, else the observed fact (0: none).
// False when the fact cannot be read.
func (nodeAgent *Agent) startedIncarnation(ctx context.Context, instanceID string) (int64, bool) {
	if number, startedHere := nodeAgent.startedIncarnations[instanceID]; startedHere {
		return number, true
	}
	number, _, readError := nodeAgent.instanceFacts.readIncarnationNumber(ctx, types.KeyObservedInstanceIncarnation(instanceID))
	return number, readError == nil
}

// isContainerOfEarlierIncarnation reports whether the instance was re-created
// after its container was started. Unreadable or unrecorded numbers are not.
func (nodeAgent *Agent) isContainerOfEarlierIncarnation(ctx context.Context, instanceID string, recorded instanceIncarnation) bool {
	if recorded.unreadable || recorded.number == 0 {
		return false
	}
	startedNumber, known := nodeAgent.startedIncarnation(ctx, instanceID)
	return known && startedNumber < recorded.number
}

// recordStartedIncarnation remembers the incarnation a start (or a failed one)
// belongs to, and returns the put that publishes it; none without a number.
func (nodeAgent *Agent) recordStartedIncarnation(instanceInfo placedInstanceInfo) []store.Op {
	nodeAgent.startedIncarnations[instanceInfo.id] = instanceInfo.incarnation.number
	if instanceInfo.incarnation.number == 0 {
		return nil
	}
	return []store.Op{{Type: store.OpPut, Key: types.KeyObservedInstanceIncarnation(instanceInfo.id),
		Value: []byte(strconv.FormatInt(instanceInfo.incarnation.number, 10))}}
}

// removalIncarnation returns the incarnation the cleanup of an instance is
// guarded by: the one the cycle read with its placement, else a read now, marked
// superseded when the removed container is of an earlier one.
func (nodeAgent *Agent) removalIncarnation(ctx context.Context, instanceID string, view cycleView) instanceIncarnation {
	if incarnation, readWithPlacement := view.incarnations[instanceID]; readWithPlacement {
		return incarnation
	}
	incarnation := nodeAgent.instanceFacts.readRecordedIncarnation(ctx, instanceID)
	if nodeAgent.isContainerOfEarlierIncarnation(ctx, instanceID, incarnation) {
		incarnation.superseded = true
	}
	return incarnation
}

// cleanupStaleStartedIncarnations forgets the started incarnations of instances
// no longer placed on this node; the observed fact still says what ran.
func (nodeAgent *Agent) cleanupStaleStartedIncarnations(desiredByID map[string]bool) {
	maps.DeleteFunc(nodeAgent.startedIncarnations, func(instanceID string, _ int64) bool { return !desiredByID[instanceID] })
}
