// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package tenant

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// instance_attribution.go decides whether an instance is a service instance
// (M296 D2, D3): only when, at one store revision, its mapping
// observed/instance/{id}/service names the service and its job marker
// derived/instance/{id}/job_owner is absent. Every read goes to the API
// server's unaudited lookup store.

// instanceAttributionMaxAttempts bounds the single-instance check (D2): a
// mapping that changes between the Get and the compare on every attempt
// fails the lookup.
const instanceAttributionMaxAttempts = 3

// errInstanceAttributionUnsettled is returned when the mapping changed
// between the Get and the compare on every attempt.
var errInstanceAttributionUnsettled = errors.New("instance service mapping changed during every attribution attempt")

// jobMarkerFieldPath and serviceMappingFieldPath are the field paths of an
// instance's job marker (under derived/instance/) and service mapping
// (under observed/instance/).
const (
	jobMarkerFieldPath      = "job_owner"
	serviceMappingFieldPath = "service"
)

// instanceAttribution is what an instance was found to be at one revision.
type instanceAttribution struct {
	serviceName       string // serviceName is the mapping's value
	isServiceInstance bool   // isServiceInstance is false for a job instance
}

// resolveInstanceAtOneRevision runs the single-instance check (D2): Get the
// mapping, then a compare-only transaction (mapping at its mod revision,
// marker absent); on failure Get the marker. found is false when there is no
// mapping (unattributed). At most instanceAttributionMaxAttempts attempts.
func resolveInstanceAtOneRevision(ctx context.Context, attributionStore store.StateStore, instanceID string) (attribution instanceAttribution, found bool, err error) {
	mappingKey, markerKey := types.KeyObservedInstanceService(instanceID), types.KeyDerivedJobInstanceOwner(instanceID)
	for range instanceAttributionMaxAttempts {
		mappingFact, mappingError := attributionStore.Get(ctx, mappingKey)
		if errors.Is(mappingError, store.ErrKeyNotFound) {
			return instanceAttribution{}, false, nil
		}
		if mappingError != nil {
			return instanceAttribution{}, false, fmt.Errorf("reading the service mapping of instance %s: %w", instanceID, mappingError)
		}
		bothHold, compareError := attributionStore.Transaction(ctx,
			[]store.Compare{{Key: mappingKey, Revision: mappingFact.Revision}, {Key: markerKey, Revision: 0}}, nil, nil)
		if compareError != nil {
			return instanceAttribution{}, false, fmt.Errorf("comparing the mapping and job marker of instance %s: %w", instanceID, compareError)
		}
		if bothHold {
			return instanceAttribution{serviceName: string(mappingFact.Value), isServiceInstance: true}, true, nil
		}
		_, markerError := attributionStore.Get(ctx, markerKey)
		if markerError == nil {
			return instanceAttribution{serviceName: string(mappingFact.Value)}, true, nil // only the job controller writes a marker
		}
		if !errors.Is(markerError, store.ErrKeyNotFound) {
			return instanceAttribution{}, false, fmt.Errorf("reading the job marker of instance %s: %w", instanceID, markerError)
		}
		// The mapping changed between the Get and the compare: start again.
	}
	return instanceAttribution{}, false, fmt.Errorf("instance %s: %w", instanceID, errInstanceAttributionUnsettled)
}

// scanInstanceAttributions builds the D3 table: the markers with
// ScanWithRevision at R1, then the mappings. It returns the table and R1.
func scanInstanceAttributions(ctx context.Context, attributionStore store.StateStore) (map[string]instanceAttribution, int64, error) {
	markerScan, markerError := attributionStore.ScanWithRevision(ctx, types.ScanDerivedInstances)
	if markerError != nil {
		return nil, 0, fmt.Errorf("scanning job markers: %w", markerError)
	}
	mappingScan, mappingError := attributionStore.ScanWithRevision(ctx, types.ScanObservedInstances)
	if mappingError != nil {
		return nil, 0, fmt.Errorf("scanning instance service mappings: %w", mappingError)
	}
	return classifyScannedInstances(markerScan.Revision, markerScan.Facts, mappingScan.Facts), markerScan.Revision, nil
}

// classifyScannedInstances classifies, from a marker scan at
// markerScanRevision and a later mapping scan, every instance whose mapping
// was created by markerScanRevision: such a mapping existed then without a
// break, so both keys are known at that one revision. Later mappings are left
// out for the single-instance check.
func classifyScannedInstances(markerScanRevision int64, markerFacts []store.Fact, mappingFacts []store.Fact) map[string]instanceAttribution {
	jobInstances := make(map[string]bool)
	for _, markerFact := range markerFacts {
		if instanceID, isMarker := instanceFieldKeyID(markerFact.Key, types.ScanDerivedInstances, jobMarkerFieldPath); isMarker {
			jobInstances[instanceID] = true
		}
	}
	attributionByInstance := make(map[string]instanceAttribution)
	for _, mappingFact := range mappingFacts {
		instanceID, isMapping := instanceFieldKeyID(mappingFact.Key, types.ScanObservedInstances, serviceMappingFieldPath)
		if !isMapping || mappingFact.CreateRevision > markerScanRevision {
			continue
		}
		attributionByInstance[instanceID] = instanceAttribution{serviceName: string(mappingFact.Value), isServiceInstance: !jobInstances[instanceID]}
	}
	return attributionByInstance
}

// instanceFieldKeyID returns the instance ID of a {prefix}{id}/{fieldPath} key.
func instanceFieldKeyID(factKey string, prefix string, fieldPath string) (string, bool) {
	instanceID, isFieldKey := strings.CutSuffix(strings.TrimPrefix(factKey, prefix), "/"+fieldPath)
	if !isFieldKey || !strings.HasPrefix(factKey, prefix) || instanceID == "" || strings.Contains(instanceID, "/") {
		return "", false
	}
	return instanceID, true
}

// pendingInstanceForget is an instance whose deletion a stream has seen, to
// be forgotten once every event of that revision has been processed.
type pendingInstanceForget struct {
	instanceID       string // instanceID is the deleted instance
	deletionRevision int64  // deletionRevision is the revision that deleted observed/instance/{id}
}

// InstanceAttributionMemo remembers instance attributions for one read or
// one stream: from a D3 table when one was loaded, otherwise from the D2
// check, kept once the mapping was found. Not safe for concurrent use.
type InstanceAttributionMemo struct {
	attributionStore      store.StateStore               // attributionStore is the unaudited store every lookup reads
	attributionByInstance map[string]instanceAttribution // attributionByInstance holds the known instances
	pendingForgets        []pendingInstanceForget        // pendingForgets queues deleted instances in revision order (streams)
	recheckedAtRevision   map[string]int64               // recheckedAtRevision is each instance's last D9 re-check revision (streams)
}

// ErrTeamStreamVisibilityChanged ends a team stream whose re-check found an
// instance's attribution changed (a job reusing a service instance's ID, or
// another service): the reader's view must be rebuilt (M296 D9).
var ErrTeamStreamVisibilityChanged = errors.New("an instance's visibility changed")

// NewInstanceAttributionMemo returns an empty memo reading attributionStore.
func NewInstanceAttributionMemo(attributionStore store.StateStore) *InstanceAttributionMemo {
	return &InstanceAttributionMemo{attributionStore: attributionStore, attributionByInstance: make(map[string]instanceAttribution),
		recheckedAtRevision: make(map[string]int64)}
}

// recheckInstance re-runs the D2 check for instanceID once per store
// revision, before a put of one of its facts is judged (M296 D9). A changed
// answer returns ErrTeamStreamVisibilityChanged; a found answer is cached; a
// missing mapping keeps the cached answer (deletes and late writes of a
// removed instance are judged from it); a lookup error is returned.
func (attributionMemo *InstanceAttributionMemo) recheckInstance(ctx context.Context, instanceID string, revision int64) error {
	if attributionMemo.recheckedAtRevision[instanceID] == revision {
		return nil
	}
	attribution, found, resolveError := resolveInstanceAtOneRevision(ctx, attributionMemo.attributionStore, instanceID)
	if resolveError != nil {
		return resolveError
	}
	attributionMemo.recheckedAtRevision[instanceID] = revision
	if !found {
		return nil
	}
	if cachedAttribution, known := attributionMemo.attributionByInstance[instanceID]; known && cachedAttribution != attribution {
		return fmt.Errorf("%w: instance %s", ErrTeamStreamVisibilityChanged, instanceID)
	}
	attributionMemo.attributionByInstance[instanceID] = attribution
	return nil
}

// NewInstanceAttributionMemoFromSnapshot returns a memo holding the D3 table
// of a snapshot that read the markers at markerScanRevision before the
// mappings (the status build); other instances use the D2 check.
func NewInstanceAttributionMemoFromSnapshot(attributionStore store.StateStore, markerScanRevision int64, markerFacts []store.Fact, mappingFacts []store.Fact) *InstanceAttributionMemo {
	attributionMemo := NewInstanceAttributionMemo(attributionStore)
	attributionMemo.attributionByInstance = classifyScannedInstances(markerScanRevision, markerFacts, mappingFacts)
	return attributionMemo
}

// loadSnapshotTable fills the memo with a fresh D3 table and returns its
// marker scan revision R1.
func (attributionMemo *InstanceAttributionMemo) loadSnapshotTable(ctx context.Context) (int64, error) {
	attributionByInstance, markerScanRevision, scanError := scanInstanceAttributions(ctx, attributionMemo.attributionStore)
	if scanError != nil {
		return 0, scanError
	}
	attributionMemo.attributionByInstance = attributionByInstance
	return markerScanRevision, nil
}

// ServiceOf returns the instance's service and whether it is a service
// instance (false for a job instance or an instance without mapping); a
// lookup error is returned and nothing is remembered.
func (attributionMemo *InstanceAttributionMemo) ServiceOf(ctx context.Context, instanceID string) (string, bool, error) {
	if attribution, known := attributionMemo.attributionByInstance[instanceID]; known {
		return attribution.serviceName, attribution.isServiceInstance, nil
	}
	attribution, found, resolveError := resolveInstanceAtOneRevision(ctx, attributionMemo.attributionStore, instanceID)
	if resolveError != nil || !found {
		return "", false, resolveError // an instance without mapping may get one later: not remembered
	}
	attributionMemo.attributionByInstance[instanceID] = attribution
	return attribution.serviceName, attribution.isServiceInstance, nil
}

// forgetInstancesDeletedBefore drops the instances whose deletion revision
// lies before revision: every event of that revision has been processed.
func (attributionMemo *InstanceAttributionMemo) forgetInstancesDeletedBefore(revision int64) {
	forgottenCount := 0
	for _, pendingForget := range attributionMemo.pendingForgets {
		if pendingForget.deletionRevision >= revision {
			break
		}
		delete(attributionMemo.attributionByInstance, pendingForget.instanceID)
		delete(attributionMemo.recheckedAtRevision, pendingForget.instanceID)
		forgottenCount++
	}
	attributionMemo.pendingForgets = attributionMemo.pendingForgets[forgottenCount:]
}

// observeInstanceDeletion queues the instance for forgetting when event
// deletes its observed/instance/{id} key; the mapping's own delete never does.
func (attributionMemo *InstanceAttributionMemo) observeInstanceDeletion(event store.Event) {
	if event.Type != store.EventDelete {
		return
	}
	instanceID, isInstanceKey := strings.CutPrefix(event.Fact.Key, types.ScanObservedInstances)
	if !isInstanceKey || instanceID == "" || strings.Contains(instanceID, "/") {
		return
	}
	attributionMemo.pendingForgets = append(attributionMemo.pendingForgets,
		pendingInstanceForget{instanceID: instanceID, deletionRevision: event.Fact.Revision})
}
