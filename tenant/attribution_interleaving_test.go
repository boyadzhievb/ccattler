// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package tenant

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// interleavingTestTimeout bounds how long a stream subtest waits for its
// stop event.
const interleavingTestTimeout = 5 * time.Second

// The instances of the interleaving tests: a service instance of checkout
// (owned by payments) and the instance of a job also named checkout.
const (
	interleavingServiceInstanceID = "checkout-a1"
	interleavingJobInstanceID     = "checkout-j1"
	interleavingStopValue         = "stop"
)

// interleavingTeams are the teams of the reader in every interleaving test.
var interleavingTeams = []string{"payments"}

// attributionReadKind is the kind of one store read an attribution makes.
type attributionReadKind string

const (
	attributionReadGet     attributionReadKind = "get"     // a single-key Get
	attributionReadCompare attributionReadKind = "compare" // a compare-only Transaction
	attributionReadScan    attributionReadKind = "scan"    // a Scan or ScanWithRevision
)

// attributionRead names one store read: its kind and its key or prefix
// ("" for a compare-only transaction).
type attributionRead struct {
	kind   attributionReadKind // kind is the read operation
	target string              // target is the key or prefix read
}

// interleavingStore commits a chosen transaction right after a chosen read,
// once, so a test can land a commit between any two reads of an attribution.
type interleavingStore struct {
	store.StateStore                  // StateStore is the memory store reads and the commit go to
	mutex            sync.Mutex       // mutex guards the fields below across the stream goroutine
	commitAfter      *attributionRead // commitAfter is the read the commit follows; nil commits nothing
	commitOperations []store.Op       // commitOperations is the transaction committed after commitAfter
	committed        bool             // committed is set once the commit ran
}

// afterRead runs the commit when read is the chosen one and it has not run.
func (interleaving *interleavingStore) afterRead(ctx context.Context, read attributionRead) {
	interleaving.mutex.Lock()
	shouldCommit := !interleaving.committed && interleaving.commitAfter != nil && *interleaving.commitAfter == read
	if shouldCommit {
		interleaving.committed = true
	}
	interleaving.mutex.Unlock()
	if shouldCommit {
		_, _ = interleaving.StateStore.Transaction(ctx, nil, interleaving.commitOperations, nil)
	}
}

// hasCommitted reports whether the chosen read happened and the commit ran.
func (interleaving *interleavingStore) hasCommitted() bool {
	interleaving.mutex.Lock()
	defer interleaving.mutex.Unlock()
	return interleaving.committed
}

// Get reads the key, then commits when the Get of key is the chosen read.
func (interleaving *interleavingStore) Get(ctx context.Context, key string) (*store.Fact, error) {
	fact, getError := interleaving.StateStore.Get(ctx, key)
	interleaving.afterRead(ctx, attributionRead{kind: attributionReadGet, target: key})
	return fact, getError
}

// Scan reads the prefix, then commits when a scan of prefix is the chosen read.
func (interleaving *interleavingStore) Scan(ctx context.Context, prefix string) ([]store.Fact, error) {
	facts, scanError := interleaving.StateStore.Scan(ctx, prefix)
	interleaving.afterRead(ctx, attributionRead{kind: attributionReadScan, target: prefix})
	return facts, scanError
}

// ScanWithRevision reads the prefix, then commits when a scan of prefix is
// the chosen read.
func (interleaving *interleavingStore) ScanWithRevision(ctx context.Context, prefix string) (*store.ScanResult, error) {
	scanResult, scanError := interleaving.StateStore.ScanWithRevision(ctx, prefix)
	interleaving.afterRead(ctx, attributionRead{kind: attributionReadScan, target: prefix})
	return scanResult, scanError
}

// Transaction runs the transaction; a compare-only one is a read and may be
// followed by the commit.
func (interleaving *interleavingStore) Transaction(ctx context.Context, compares []store.Compare, onSuccess []store.Op, onFailure []store.Op) (bool, error) {
	held, transactionError := interleaving.StateStore.Transaction(ctx, compares, onSuccess, onFailure)
	if len(onSuccess) == 0 && len(onFailure) == 0 {
		interleaving.afterRead(ctx, attributionRead{kind: attributionReadCompare})
	}
	return held, transactionError
}

// jobCreationOperations is the job controller's creation transaction for the
// job instance: its service mapping and its job marker together.
func jobCreationOperations() []store.Op {
	return []store.Op{
		{Type: store.OpPut, Key: types.KeyObservedInstanceService(interleavingJobInstanceID), Value: []byte("checkout")},
		{Type: store.OpPut, Key: types.KeyDerivedJobInstanceOwner(interleavingJobInstanceID), Value: []byte("checkout")},
	}
}

// jobDeletionOperations deletes every key of the job instance in one
// transaction, as instance GC does.
func jobDeletionOperations() []store.Op {
	var deletions []store.Op
	for _, instanceKey := range []string{
		types.KeyObservedInstance(interleavingJobInstanceID), types.KeyObservedInstanceService(interleavingJobInstanceID),
		types.KeyObservedInstanceState(interleavingJobInstanceID), types.KeyDerivedJobInstanceOwner(interleavingJobInstanceID),
		types.KeyPlacementInstance(interleavingJobInstanceID),
	} {
		deletions = append(deletions, store.Op{Type: store.OpDelete, Key: instanceKey})
	}
	return deletions
}

// interleavingScenario is the job change one test commits between reads.
type interleavingScenario struct {
	jobExistsBefore  bool       // jobExistsBefore seeds the job's mapping and marker before the read
	commitOperations []store.Op // commitOperations is the job's creation or deletion
}

// newInterleavingStore returns a store holding checkout (owner payments), its
// service instance, and the job instance's placement and state; with
// jobExistsBefore also the job's mapping and marker.
func newInterleavingStore(t *testing.T, scenario interleavingScenario, commitAfter *attributionRead) *interleavingStore {
	t.Helper()
	memoryStore := store.NewMemoryStore()
	t.Cleanup(func() { memoryStore.Close() })
	ctx := context.Background()
	seedFacts := map[string]string{
		types.KeyDesiredService("checkout"): "", types.KeyDesiredServiceOwner("checkout"): "payments",
		types.KeyObservedInstance(interleavingServiceInstanceID):        "",
		types.KeyObservedInstanceService(interleavingServiceInstanceID): "checkout",
		types.KeyPlacementInstance(interleavingServiceInstanceID):       "node-1",
		types.KeyObservedInstance(interleavingJobInstanceID):            "",
		types.KeyObservedInstanceState(interleavingJobInstanceID):       "running",
		types.KeyPlacementInstance(interleavingJobInstanceID):           "node-1",
	}
	for factKey, factValue := range seedFacts {
		if _, putError := memoryStore.Put(ctx, factKey, []byte(factValue)); putError != nil {
			t.Fatal(putError)
		}
	}
	if scenario.jobExistsBefore {
		if _, creationError := memoryStore.Transaction(ctx, nil, jobCreationOperations(), nil); creationError != nil {
			t.Fatal(creationError)
		}
	}
	return &interleavingStore{StateStore: memoryStore, commitAfter: commitAfter, commitOperations: scenario.commitOperations}
}

// interleavingPoint is one read a commit follows; a nil read commits before
// the first read.
type interleavingPoint struct {
	name string           // name says the read the commit follows
	read *attributionRead // read is the read; nil = before the first read
}

// Reads of the job instance's attribution, by path.
var (
	readJobMappingGet = &attributionRead{kind: attributionReadGet, target: types.KeyObservedInstanceService(interleavingJobInstanceID)}
	readJobMarkerGet  = &attributionRead{kind: attributionReadGet, target: types.KeyDerivedJobInstanceOwner(interleavingJobInstanceID)}
	readCompare       = &attributionRead{kind: attributionReadCompare}
	readFactsScan     = &attributionRead{kind: attributionReadScan, target: types.ScanPlacements}
	readMarkerScan    = &attributionRead{kind: attributionReadScan, target: types.ScanDerivedInstances}
	readMappingScan   = &attributionRead{kind: attributionReadScan, target: types.ScanObservedInstances}
)

// TestJobCreatedDuringAttributionIsNeverAServiceInstance: spec
// service-ownership, "A job created during attribution is never a service
// instance". The job's creation (mapping and marker in one transaction)
// commits after each store read of the attribution, on the single-key, scan
// and stream paths; the payments reader never gets the job instance's facts.
func TestJobCreatedDuringAttributionIsNeverAServiceInstance(t *testing.T) {
	creation := interleavingScenario{jobExistsBefore: false, commitOperations: jobCreationOperations()}
	runInterleavingPaths(t, creation,
		[]interleavingPoint{{"before the first read", nil}, {"after the mapping Get", readJobMappingGet}},
		[]interleavingPoint{{"after the facts scan", readFactsScan}, {"after the marker scan", readMarkerScan}, {"after the mapping scan", readMappingScan}},
		[]interleavingPoint{{"after the marker scan", readMarkerScan}, {"after the mapping scan", readMappingScan}, {"after the event's mapping Get", readJobMappingGet}})
}

// TestJobDeletedDuringAttributionIsNeverAServiceInstance: spec
// service-ownership, "A job deleted during attribution is never a service
// instance". The job instance's deletion (every key in one transaction)
// commits after each store read of the attribution, on the single-key, scan
// and stream paths; the payments reader never gets the job instance's facts.
func TestJobDeletedDuringAttributionIsNeverAServiceInstance(t *testing.T) {
	deletion := interleavingScenario{jobExistsBefore: true, commitOperations: jobDeletionOperations()}
	runInterleavingPaths(t, deletion,
		[]interleavingPoint{{"after the mapping Get", readJobMappingGet}, {"after the compare transaction", readCompare}, {"after the marker Get", readJobMarkerGet}},
		[]interleavingPoint{{"after the facts scan", readFactsScan}, {"after the marker scan", readMarkerScan}, {"after the mapping scan", readMappingScan}},
		[]interleavingPoint{{"after the marker scan", readMarkerScan}, {"after the mapping scan", readMappingScan}, {"after the event's mapping Get", readJobMappingGet}})
}

// runInterleavingPaths runs one subtest per point and path.
func runInterleavingPaths(t *testing.T, scenario interleavingScenario, singleKeyPoints, scanPoints, streamPoints []interleavingPoint) {
	for _, point := range singleKeyPoints {
		t.Run("single key/"+point.name, func(t *testing.T) { assertSingleKeyHidesJob(t, scenario, point) })
	}
	for _, point := range scanPoints {
		t.Run("scan/"+point.name, func(t *testing.T) { assertScanHidesJob(t, scenario, point) })
	}
	for _, point := range streamPoints {
		t.Run("stream/"+point.name, func(t *testing.T) { assertStreamHidesJob(t, scenario, point) })
	}
}

// commitBeforeFirstRead runs the commit at once for a point without a read.
func commitBeforeFirstRead(t *testing.T, interleaving *interleavingStore, point interleavingPoint) {
	t.Helper()
	if point.read != nil {
		return
	}
	if _, commitError := interleaving.StateStore.Transaction(context.Background(), nil, interleaving.commitOperations, nil); commitError != nil {
		t.Fatal(commitError)
	}
	interleaving.committed = true
}

// assertSingleKeyHidesJob reads the job instance's placement as one key.
func assertSingleKeyHidesJob(t *testing.T, scenario interleavingScenario, point interleavingPoint) {
	interleaving := newInterleavingStore(t, scenario, point.read)
	commitBeforeFirstRead(t, interleaving, point)
	visible, lookupError := isKeyVisibleForTeams(context.Background(), interleaving, types.KeyPlacementInstance(interleavingJobInstanceID), interleavingTeams)
	if lookupError == nil && visible {
		t.Errorf("the payments reader got the job instance's placement %s", types.KeyPlacementInstance(interleavingJobInstanceID))
	}
	if !interleaving.hasCommitted() {
		t.Errorf("the attribution made no read %+v: the commit point was never reached", *point.read)
	}
	if serviceVisible, serviceError := isKeyVisibleForTeams(context.Background(), interleaving,
		types.KeyPlacementInstance(interleavingServiceInstanceID), interleavingTeams); serviceError != nil || !serviceVisible {
		t.Errorf("the payments reader lost checkout's own instance %s (error %v)", interleavingServiceInstanceID, serviceError)
	}
}

// assertScanHidesJob scans placement/instance/ as the payments reader.
func assertScanHidesJob(t *testing.T, scenario interleavingScenario, point interleavingPoint) {
	interleaving := newInterleavingStore(t, scenario, point.read)
	visibleFacts, scanError := scanVisibleForTeams(context.Background(), interleaving, types.ScanPlacements, interleavingTeams)
	if scanError != nil {
		t.Fatalf("scan: %v", scanError)
	}
	sawServiceInstance := false
	for _, fact := range visibleFacts {
		if fact.Key == types.KeyPlacementInstance(interleavingJobInstanceID) {
			t.Errorf("the payments scan returned the job instance's placement %s", fact.Key)
		}
		sawServiceInstance = sawServiceInstance || fact.Key == types.KeyPlacementInstance(interleavingServiceInstanceID)
	}
	if !sawServiceInstance {
		t.Errorf("the payments scan lost checkout's own instance %s", interleavingServiceInstanceID)
	}
	if !interleaving.hasCommitted() {
		t.Errorf("the scan made no read %+v: the commit point was never reached", *point.read)
	}
}

// assertStreamHidesJob opens a payments stream on placement/instance/, makes
// the job instance change, then sends the stop event on checkout's own
// instance; no job instance event may be admitted before it.
func assertStreamHidesJob(t *testing.T, scenario interleavingScenario, point interleavingPoint) {
	ctx, cancel := context.WithTimeout(context.Background(), interleavingTestTimeout)
	defer cancel()
	isEventPoint := point.read == readJobMappingGet
	streamScenario := scenario
	if isEventPoint && scenario.jobExistsBefore {
		streamScenario.jobExistsBefore = false // the job is created after the snapshot, so the event resolves it
	}
	interleaving := newInterleavingStore(t, streamScenario, point.read)
	eventChannel, admitEvent, openError := openTeamStreamForTest(ctx, interleaving, types.ScanPlacements, interleavingTeams)
	if openError != nil {
		t.Fatalf("open stream: %v", openError)
	}
	writeJobStreamEvents(t, interleaving, scenario, isEventPoint)
	admittedJobEvent, sawStop := readTeamStreamUntilStop(t, ctx, eventChannel, admitEvent)
	if admittedJobEvent != "" {
		t.Errorf("the payments stream admitted the job instance's event %s", admittedJobEvent)
	}
	if !sawStop {
		t.Errorf("the payments stream did not admit checkout's own stop event within %s", interleavingTestTimeout)
	}
	if !interleaving.hasCommitted() {
		t.Errorf("the stream made no read %+v: the commit point was never reached", *point.read)
	}
}

// writeJobStreamEvents makes the job instance change after the stream opened
// (for an event point of a deletion, the job is created first so its event
// is resolved by the attribution), then writes the stop event.
func writeJobStreamEvents(t *testing.T, interleaving *interleavingStore, scenario interleavingScenario, isEventPoint bool) {
	t.Helper()
	ctx := context.Background()
	jobPlacementKey := types.KeyPlacementInstance(interleavingJobInstanceID)
	if isEventPoint && scenario.jobExistsBefore {
		creation := append(jobCreationOperations(), store.Op{Type: store.OpPut, Key: jobPlacementKey, Value: []byte("node-2")})
		if _, creationError := interleaving.StateStore.Transaction(ctx, nil, creation, nil); creationError != nil {
			t.Fatal(creationError)
		}
	} else {
		_, _ = interleaving.Put(ctx, jobPlacementKey, []byte("node-2"))
	}
	_, _ = interleaving.Put(ctx, jobPlacementKey, []byte("node-3"))
	_, _ = interleaving.Put(ctx, types.KeyPlacementInstance(interleavingServiceInstanceID), []byte(interleavingStopValue))
}

// readTeamStreamUntilStop decides each event until checkout's stop event and
// returns the first admitted job instance event key ("" if none).
func readTeamStreamUntilStop(t *testing.T, ctx context.Context, eventChannel <-chan store.Event, admitEvent admitTeamStreamEvent) (string, bool) {
	t.Helper()
	admittedJobEvent := ""
	for {
		select {
		case <-ctx.Done():
			return admittedJobEvent, false
		case event, open := <-eventChannel:
			if !open {
				return admittedJobEvent, false
			}
			admitted, admitError := admitEvent(ctx, event)
			if admitError != nil {
				t.Fatalf("stream lookup failed on %s: %v", event.Fact.Key, admitError)
			}
			if admitted && event.Fact.Key == types.KeyPlacementInstance(interleavingJobInstanceID) && admittedJobEvent == "" {
				admittedJobEvent = event.Fact.Key
			}
			if admitted && event.Fact.Key == types.KeyPlacementInstance(interleavingServiceInstanceID) && string(event.Fact.Value) == interleavingStopValue {
				return admittedJobEvent, true
			}
		}
	}
}
