// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/boyadzhievb/ccattler/store"
)

// ErrJobMarkerDeleteWithoutMapping refuses a write that would delete an
// instance's job marker without its service mapping: the instance would then
// look like a service instance to team visibility (M296 D11).
var ErrJobMarkerDeleteWithoutMapping = errors.New("job marker delete without its service mapping")

// jobMarkerGuardedStore is a StateStore that refuses every write deleting a
// job marker derived/instance/{id}/job_owner unless the same write deletes
// observed/instance/{id}/service. The server wraps its store with it before
// any component gets the store (M296 D11).
type jobMarkerGuardedStore struct {
	store.StateStore // StateStore serves every read and every allowed write
}

// NewJobMarkerGuardedStore wraps innerStore with the job-marker guard.
func NewJobMarkerGuardedStore(innerStore store.StateStore) store.StateStore {
	return &jobMarkerGuardedStore{StateStore: innerStore}
}

// Delete refuses a direct delete of a job marker and deletes anything else.
func (guardedStore *jobMarkerGuardedStore) Delete(ctx context.Context, key string) error {
	if instanceID, isMarker := JobMarkerInstanceID(key); isMarker {
		return fmt.Errorf("%w: instance %s (a direct delete)", ErrJobMarkerDeleteWithoutMapping, instanceID)
	}
	return guardedStore.StateStore.Delete(ctx, key)
}

// Transaction refuses, before anything is written, a transaction whose
// success or failure branch deletes a job marker without deleting the same
// instance's mapping in that branch; each branch is checked on its own.
func (guardedStore *jobMarkerGuardedStore) Transaction(ctx context.Context, compares []store.Compare, onSuccess []store.Op, onFailure []store.Op) (bool, error) {
	for _, branch := range [][]store.Op{onSuccess, onFailure} {
		if branchError := checkMarkerDeletesHaveMappings(branch); branchError != nil {
			return false, branchError
		}
	}
	return guardedStore.StateStore.Transaction(ctx, compares, onSuccess, onFailure)
}

// checkMarkerDeletesHaveMappings returns an error naming the first instance
// whose marker the branch deletes without deleting its mapping.
func checkMarkerDeletesHaveMappings(branch []store.Op) error {
	deletedKeys := make(map[string]bool, len(branch))
	for _, operation := range branch {
		if operation.Type == store.OpDelete {
			deletedKeys[operation.Key] = true
		}
	}
	for _, operation := range branch {
		if operation.Type != store.OpDelete {
			continue
		}
		if instanceID, isMarker := JobMarkerInstanceID(operation.Key); isMarker && !deletedKeys[KeyObservedInstanceService(instanceID)] {
			return fmt.Errorf("%w: instance %s", ErrJobMarkerDeleteWithoutMapping, instanceID)
		}
	}
	return nil
}

// jobOwnerFieldPath is the job marker's field under derived/instance/{id}/.
const jobOwnerFieldPath = "job_owner"

// JobMarkerInstanceID returns the instance ID of a job marker key
// derived/instance/{id}/job_owner, and false for any other key.
func JobMarkerInstanceID(key string) (string, bool) {
	instancePath, isDerivedInstance := strings.CutPrefix(key, ScanDerivedInstances)
	if !isDerivedInstance {
		return "", false
	}
	instanceID, isMarker := strings.CutSuffix(instancePath, "/"+jobOwnerFieldPath)
	return instanceID, isMarker && instanceID != "" && !strings.Contains(instanceID, "/")
}
