// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// command_demo_storage_observe.go reads the facts the storage demo waits on
// and turns a missing step into an error that names it.
package main

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// storageDemoStep names a step of the demo that was not observed; its text is
// printed in the failure line.
type storageDemoStep string

// Failover steps, in the order the demo checks them; each names the step that did not happen.
const (
	storageDemoStepPostgresNotRunning     storageDemoStep = "postgres not running"
	storageDemoStepNodeNotUnreachable     storageDemoStep = "node not unreachable"
	storageDemoStepPostgresNotRescheduled storageDemoStep = "postgres not rescheduled"
	storageDemoStepVolumeNotMoved         storageDemoStep = "volume not moved"
)

// storageDemoNodeIDs are the nodes the demo registers, in agent start order.
var storageDemoNodeIDs = []string{"node-1", "node-2", "node-3"}

// storageDemoNodeSet answers "is this one of the demo's nodes" in O(1).
var storageDemoNodeSet = buildStorageDemoNodeSet(storageDemoNodeIDs)

// buildStorageDemoNodeSet returns the set of the given node IDs.
func buildStorageDemoNodeSet(nodeIDs []string) map[string]bool {
	nodeSet := make(map[string]bool, len(nodeIDs))
	for _, nodeID := range nodeIDs {
		nodeSet[nodeID] = true
	}
	return nodeSet
}

// storageDemoStepError says which step of the demo was not observed and what
// was seen instead.
type storageDemoStepError struct {
	// step is one of the storageDemoStep* names.
	step storageDemoStep
	// observed describes the facts seen at the deadline.
	observed string
}

// Error renders the failure line the demo prints.
func (stepError *storageDemoStepError) Error() string {
	return fmt.Sprintf("Storage demo failed: %s: %s", stepError.step, stepError.observed)
}

// storageDemoPostgresInstance is one postgres instance and where it is placed.
type storageDemoPostgresInstance struct {
	// id is the instance ID.
	id string
	// state is the instance's observed state.
	state types.InstanceState
	// placementNodeID is the node the scheduler placed it on; empty when unplaced.
	placementNodeID string
}

// storageDemoObservation is the facts the demo reads in one poll.
type storageDemoObservation struct {
	// postgresInstances are the postgres instances, sorted by ID.
	postgresInstances []storageDemoPostgresInstance
	// nodeStates maps each node ID to its observed state.
	nodeStates map[string]types.NodeState
	// volume is the observed pgdata volume; nil when it has no facts yet.
	volume *types.Volume
}

// observeStorageDemoState reads the postgres instances with their placements,
// the nodes and the pgdata volume. A store error is returned, never read as
// "not running".
func observeStorageDemoState(ctx context.Context, factStore store.StateStore) (storageDemoObservation, error) {
	allInstances, listError := types.ListInstances(ctx, factStore)
	if listError != nil {
		return storageDemoObservation{}, fmt.Errorf("list instances: %w", listError)
	}
	observation := storageDemoObservation{nodeStates: map[string]types.NodeState{}}
	for _, instance := range allInstances {
		if instance.Service != storageDemoServiceName {
			continue
		}
		placementNodeID := ""
		placementFact, placementError := factStore.Get(ctx, types.KeyPlacementInstance(instance.ID))
		switch {
		case placementError == nil:
			placementNodeID = string(placementFact.Value)
		case !errors.Is(placementError, store.ErrKeyNotFound):
			return storageDemoObservation{}, fmt.Errorf("read placement of %s: %w", instance.ID, placementError)
		}
		observation.postgresInstances = append(observation.postgresInstances,
			storageDemoPostgresInstance{id: instance.ID, state: instance.State, placementNodeID: placementNodeID})
	}
	sort.Slice(observation.postgresInstances, func(left, right int) bool {
		return observation.postgresInstances[left].id < observation.postgresInstances[right].id
	})

	allNodes, nodeError := types.ListNodes(ctx, factStore)
	if nodeError != nil {
		return storageDemoObservation{}, fmt.Errorf("list nodes: %w", nodeError)
	}
	for _, node := range allNodes {
		observation.nodeStates[node.ID] = node.State
	}

	volume, volumeError := types.ReadObservedVolume(ctx, factStore, storageDemoVolumeName)
	switch {
	case volumeError == nil:
		observation.volume = volume
	case !errors.Is(volumeError, store.ErrKeyNotFound):
		return storageDemoObservation{}, fmt.Errorf("read volume %s: %w", storageDemoVolumeName, volumeError)
	}
	return observation, nil
}

// describePostgresInstances lists the postgres instances with state and placement.
func (observation storageDemoObservation) describePostgresInstances() string {
	if len(observation.postgresInstances) == 0 {
		return "no postgres instance"
	}
	descriptions := make([]string, 0, len(observation.postgresInstances))
	for _, instance := range observation.postgresInstances {
		placement := instance.placementNodeID
		if placement == "" {
			placement = "none"
		}
		descriptions = append(descriptions, fmt.Sprintf("%s state=%s placement=%s", instance.id, instance.state, placement))
	}
	return strings.Join(descriptions, ", ")
}

// describeVolume renders the volume's state, node and instance.
func (observation storageDemoObservation) describeVolume() string {
	if observation.volume == nil {
		return storageDemoVolumeName + " has no facts"
	}
	return fmt.Sprintf("%s state=%s node=%q instance=%q", storageDemoVolumeName,
		observation.volume.State, observation.volume.Node, observation.volume.Instance)
}

// runningPostgresOnDemoNode returns the first running postgres instance, other
// than excludedInstanceID, that is placed on a demo node other than
// excludedNodeID; ok is false when there is none.
func (observation storageDemoObservation) runningPostgresOnDemoNode(excludedInstanceID, excludedNodeID string) (storageDemoPostgresInstance, bool) {
	for _, instance := range observation.postgresInstances {
		if instance.state == types.InstanceRunning && instance.id != excludedInstanceID &&
			instance.placementNodeID != excludedNodeID && storageDemoNodeSet[instance.placementNodeID] {
			return instance, true
		}
	}
	return storageDemoPostgresInstance{}, false
}

// volumeAttachedTo reports whether pgdata names exactly this node and instance.
func (observation storageDemoObservation) volumeAttachedTo(instance storageDemoPostgresInstance) bool {
	return observation.volume != nil && observation.volume.Node == instance.placementNodeID &&
		observation.volume.Instance == instance.id
}

// checkStorageDemoDiscovery returns the running postgres instance with pgdata
// attached to it, or the step error naming what is missing.
func checkStorageDemoDiscovery(observation storageDemoObservation) (storageDemoPostgresInstance, *storageDemoStepError) {
	instance, found := observation.runningPostgresOnDemoNode("", "")
	if !found {
		return storageDemoPostgresInstance{}, &storageDemoStepError{step: storageDemoStepPostgresNotRunning, observed: observation.describePostgresInstances()}
	}
	if !observation.volumeAttachedTo(instance) {
		return storageDemoPostgresInstance{}, &storageDemoStepError{step: storageDemoStepPostgresNotRunning,
			observed: observation.describePostgresInstances() + "; " + observation.describeVolume()}
	}
	return instance, nil
}

// checkStorageDemoFailover returns the replacement instance once the failed
// node is unreachable, a new postgres instance runs on another demo node and
// pgdata is attached to it; otherwise the first step not observed.
func checkStorageDemoFailover(observation storageDemoObservation, failedInstance storageDemoPostgresInstance) (storageDemoPostgresInstance, *storageDemoStepError) {
	failedNodeID := failedInstance.placementNodeID
	if observation.nodeStates[failedNodeID] != types.NodeUnreachable {
		return storageDemoPostgresInstance{}, &storageDemoStepError{step: storageDemoStepNodeNotUnreachable,
			observed: fmt.Sprintf("%s state=%s", failedNodeID, observation.nodeStates[failedNodeID])}
	}
	replacement, found := observation.runningPostgresOnDemoNode(failedInstance.id, failedNodeID)
	if !found {
		return storageDemoPostgresInstance{}, &storageDemoStepError{step: storageDemoStepPostgresNotRescheduled, observed: observation.describePostgresInstances()}
	}
	if !observation.volumeAttachedTo(replacement) {
		return storageDemoPostgresInstance{}, &storageDemoStepError{step: storageDemoStepVolumeNotMoved, observed: observation.describeVolume()}
	}
	return replacement, nil
}

// pollStorageDemoUntil calls check every interval until it returns no step
// error (nil result), the deadline passes (the last step error, or the last
// read error under the step) or ctx ends (ctx's error).
func pollStorageDemoUntil(ctx context.Context, interval, deadline time.Duration, step storageDemoStep, check func(context.Context) (*storageDemoStepError, error)) error {
	deadlineTimer := time.NewTimer(deadline)
	defer deadlineTimer.Stop()
	pollTicker := time.NewTicker(interval)
	defer pollTicker.Stop()
	var lastFailure error
	for {
		stepError, readError := check(ctx)
		switch {
		case readError != nil:
			lastFailure = &storageDemoStepError{step: step, observed: readError.Error()}
		case stepError != nil:
			lastFailure = stepError
		default:
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadlineTimer.C:
			return lastFailure
		case <-pollTicker.C:
		}
	}
}
