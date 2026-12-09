// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package tenant

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// team_stream_cache_bound_test.go covers M296 D13 (A′): a team stream drops
// an instance's cached association only once its mapping is gone at a
// revision the stream has fully processed. The memory store delivers watch
// events synchronously, so each test commits, then drains the buffered
// events: events are held back exactly as long as the test does not drain.

// Instances of the cache bound tests: checkout (owner payments) instances
// and a filler key whose put only moves the stream to a later revision.
const (
	boundTestInstanceID      = "checkout-b1"
	boundTestFillerKey       = "placement/instance/filler-1"
	boundTestAllocationKey   = "network/allocation/filler-2"
	boundTestShortLivedCount = 2000 // boundTestShortLivedCount is the number of instances created and deleted
	boundTestMaxAttributions = 3    // boundTestMaxAttributions is the largest attribution cache the bound allows
)

// boundTestTeams are the reader's teams in every cache bound test.
var boundTestTeams = []string{"payments"}

// streamCacheSizes is what a team stream holds per instance.
type streamCacheSizes struct {
	attributions int // attributions is the number of cached instance associations
	rechecks     int // rechecks is the number of instances in the D9 re-check memo
}

// teamStreamCacheSizes reads the sizes of the stream's instance caches.
func teamStreamCacheSizes(streamFilter *TeamStreamFilter) streamCacheSizes {
	return streamCacheSizes{
		attributions: len(streamFilter.instanceMemo.attributionByInstance),
		rechecks:     len(streamFilter.instanceMemo.streamRevision.recheckedInstances),
	}
}

// boundTestInstanceKeys are every key of one instance, the mapping included,
// as the instance controller and the agent write them.
func boundTestInstanceKeys(instanceID string) []string {
	return []string{
		types.KeyObservedInstance(instanceID), types.KeyObservedInstanceService(instanceID),
		types.KeyObservedInstanceState(instanceID), types.KeyPlacementInstance(instanceID),
		types.KeyNetworkAllocation(instanceID),
	}
}

// newBoundTestStore returns a memory store holding checkout (owner payments).
func newBoundTestStore(t *testing.T) *store.MemoryStore {
	t.Helper()
	memoryStore := store.NewMemoryStore()
	t.Cleanup(func() { memoryStore.Close() })
	putBoundTestFacts(t, memoryStore, map[string]string{types.KeyDesiredServiceOwner("checkout"): "payments"})
	return memoryStore
}

// putBoundTestFacts writes facts in one transaction.
func putBoundTestFacts(t *testing.T, memoryStore *store.MemoryStore, facts map[string]string) {
	t.Helper()
	var puts []store.Op
	for _, factKey := range slices.Sorted(mapKeysOf(facts)) {
		puts = append(puts, store.Op{Type: store.OpPut, Key: factKey, Value: []byte(facts[factKey])})
	}
	if _, putError := memoryStore.Transaction(context.Background(), nil, puts, nil); putError != nil {
		t.Fatal(putError)
	}
}

// deleteBoundTestKeys deletes keys in one transaction (one store revision).
func deleteBoundTestKeys(t *testing.T, memoryStore *store.MemoryStore, factKeys []string) {
	t.Helper()
	var deletes []store.Op
	for _, factKey := range factKeys {
		deletes = append(deletes, store.Op{Type: store.OpDelete, Key: factKey})
	}
	if _, deleteError := memoryStore.Transaction(context.Background(), nil, deletes, nil); deleteError != nil {
		t.Fatal(deleteError)
	}
}

// createBoundTestInstance writes every key of a checkout instance at once.
func createBoundTestInstance(t *testing.T, memoryStore *store.MemoryStore, instanceID string) {
	t.Helper()
	instanceFacts := make(map[string]string)
	for _, instanceKey := range boundTestInstanceKeys(instanceID) {
		instanceFacts[instanceKey] = "placed"
	}
	instanceFacts[types.KeyObservedInstanceService(instanceID)] = "checkout"
	putBoundTestFacts(t, memoryStore, instanceFacts)
}

// mapKeysOf returns the keys of a string map.
func mapKeysOf(facts map[string]string) func(yield func(string) bool) {
	return func(yield func(string) bool) {
		for factKey := range facts {
			if !yield(factKey) {
				return
			}
		}
	}
}

// boundTestStream is an open team stream and the events it admitted.
type boundTestStream struct {
	eventChannel   <-chan store.Event // eventChannel is the stream's store watch
	streamFilter   *TeamStreamFilter  // streamFilter decides each event
	admittedEvents []string           // admittedEvents are "put key" / "delete key" for each admitted event
}

// openBoundTestStream opens a payments stream on watchPrefix.
func openBoundTestStream(t *testing.T, memoryStore *store.MemoryStore, watchPrefix string) *boundTestStream {
	t.Helper()
	eventChannel, streamFilter, openError := OpenTeamFactStream(t.Context(), memoryStore, watchPrefix, boundTestTeams)
	if openError != nil {
		t.Fatalf("open stream on %q: %v", watchPrefix, openError)
	}
	return &boundTestStream{eventChannel: eventChannel, streamFilter: streamFilter}
}

// drainBufferedEvents decides every event already delivered to the stream
// and returns the first error (nil when every event was decided).
func (boundStream *boundTestStream) drainBufferedEvents(ctx context.Context) error {
	for {
		select {
		case event := <-boundStream.eventChannel:
			admitted, admitError := boundStream.streamFilter.AdmitEvent(ctx, event)
			if admitError != nil {
				return admitError
			}
			if admitted {
				boundStream.admittedEvents = append(boundStream.admittedEvents, describeBoundTestEvent(event))
			}
		default:
			return nil
		}
	}
}

// mustDrain drains the stream and fails the test on an error.
func (boundStream *boundTestStream) mustDrain(t *testing.T) {
	t.Helper()
	if drainError := boundStream.drainBufferedEvents(t.Context()); drainError != nil {
		t.Fatalf("the stream ended: %v", drainError)
	}
}

// describeBoundTestEvent renders an event as "put key" or "delete key".
func describeBoundTestEvent(event store.Event) string {
	if event.Type == store.EventDelete {
		return "delete " + event.Fact.Key
	}
	return "put " + event.Fact.Key
}

// assertDeletesAdmitted fails for every key whose delete the stream did not admit.
func assertDeletesAdmitted(t *testing.T, boundStream *boundTestStream, deletedKeys []string) {
	t.Helper()
	for _, deletedKey := range deletedKeys {
		if !slices.Contains(boundStream.admittedEvents, "delete "+deletedKey) {
			t.Errorf("the payments stream hid the delete of %s (admitted %v)", deletedKey, boundStream.admittedEvents)
		}
	}
}

// TestTeamStreamCacheStaysBoundedOverShortLivedInstances: D13 "bounded". A
// placement/ stream sees thousands of checkout instances created and then
// deleted whole (instance GC); its attribution cache stays bounded and its
// re-check memo holds only the current revision. Every placement delete
// reaches the team.
func TestTeamStreamCacheStaysBoundedOverShortLivedInstances(t *testing.T) {
	memoryStore := newBoundTestStore(t)
	boundStream := openBoundTestStream(t, memoryStore, types.ScanPlacements)
	largestSizes := streamCacheSizes{}
	for instanceIndex := range boundTestShortLivedCount {
		instanceID := fmt.Sprintf("checkout-s%d", instanceIndex)
		createBoundTestInstance(t, memoryStore, instanceID)
		boundStream.mustDrain(t)
		deleteBoundTestKeys(t, memoryStore, boundTestInstanceKeys(instanceID))
		boundStream.mustDrain(t)
		currentSizes := teamStreamCacheSizes(boundStream.streamFilter)
		largestSizes.attributions = max(largestSizes.attributions, currentSizes.attributions)
		largestSizes.rechecks = max(largestSizes.rechecks, currentSizes.rechecks)
	}
	if largestSizes.attributions > boundTestMaxAttributions {
		t.Errorf("the attribution cache grew to %d entries over %d short-lived instances, want at most %d",
			largestSizes.attributions, boundTestShortLivedCount, boundTestMaxAttributions)
	}
	if largestSizes.rechecks > 1 {
		t.Errorf("the re-check memo grew to %d instances, want only the current revision's (at most 1 here)", largestSizes.rechecks)
	}
	if deleteCount := countPrefixed(boundStream.admittedEvents, "delete "); deleteCount != boundTestShortLivedCount {
		t.Errorf("the stream admitted %d placement deletes, want %d", deleteCount, boundTestShortLivedCount)
	}
}

// countPrefixed counts the entries that start with prefix.
func countPrefixed(entries []string, prefix string) int {
	matching := 0
	for _, entry := range entries {
		if len(entry) >= len(prefix) && entry[:len(prefix)] == prefix {
			matching++
		}
	}
	return matching
}

// TestTeamStreamDeliversScaleDownGarbageCollection: D13 "scale-down". On a ""
// stream the agent writes state=stopped, then releases the allocation while
// the instance is alive; later revisions follow; instance GC then deletes
// the tree in one transaction. Every delete of the GC transaction reaches
// the team.
func TestTeamStreamDeliversScaleDownGarbageCollection(t *testing.T) {
	memoryStore := newBoundTestStore(t)
	createBoundTestInstance(t, memoryStore, boundTestInstanceID)
	boundStream := openBoundTestStream(t, memoryStore, "")
	putBoundTestFacts(t, memoryStore, map[string]string{types.KeyObservedInstanceState(boundTestInstanceID): string(types.InstanceStopped)})
	boundStream.mustDrain(t)
	deleteBoundTestKeys(t, memoryStore, []string{types.KeyNetworkAllocation(boundTestInstanceID)})
	boundStream.mustDrain(t)
	putBoundTestFacts(t, memoryStore, map[string]string{boundTestFillerKey: "later"})
	boundStream.mustDrain(t)
	collectedKeys := slices.DeleteFunc(boundTestInstanceKeys(boundTestInstanceID), func(instanceKey string) bool {
		return instanceKey == types.KeyNetworkAllocation(boundTestInstanceID)
	})
	deleteBoundTestKeys(t, memoryStore, collectedKeys)
	boundStream.mustDrain(t)
	assertDeletesAdmitted(t, boundStream, append(collectedKeys, types.KeyNetworkAllocation(boundTestInstanceID)))
}

// TestTeamStreamDeliversDeletesOfARevisionBacklog: D13 "revision backlog".
// With the stream's events held back, R1 deletes the allocation of a live
// instance and R2 deletes the whole tree, mapping included; only then does
// the stream process R1 and R2. Every R2 delete reaches the team under the
// cached association, although the mapping is already gone when R1 ends.
func TestTeamStreamDeliversDeletesOfARevisionBacklog(t *testing.T) {
	memoryStore := newBoundTestStore(t)
	createBoundTestInstance(t, memoryStore, boundTestInstanceID)
	boundStream := openBoundTestStream(t, memoryStore, "")
	putBoundTestFacts(t, memoryStore, map[string]string{types.KeyPlacementInstance(boundTestInstanceID): "moved"})
	boundStream.mustDrain(t)
	deleteBoundTestKeys(t, memoryStore, []string{types.KeyNetworkAllocation(boundTestInstanceID)})
	treeKeys := slices.DeleteFunc(boundTestInstanceKeys(boundTestInstanceID), func(instanceKey string) bool {
		return instanceKey == types.KeyNetworkAllocation(boundTestInstanceID)
	})
	deleteBoundTestKeys(t, memoryStore, treeKeys)
	boundStream.mustDrain(t)
	assertDeletesAdmitted(t, boundStream, treeKeys)
}

// TestTeamStreamKeepsAssociationAfterMappingDeleteAlone: D13 "mapping
// alone". Deleting only the mapping keeps the association, so the later
// deletion of the rest of the instance reaches the team.
func TestTeamStreamKeepsAssociationAfterMappingDeleteAlone(t *testing.T) {
	memoryStore := newBoundTestStore(t)
	createBoundTestInstance(t, memoryStore, boundTestInstanceID)
	boundStream := openBoundTestStream(t, memoryStore, "")
	deleteBoundTestKeys(t, memoryStore, []string{types.KeyObservedInstanceService(boundTestInstanceID)})
	boundStream.mustDrain(t)
	putBoundTestFacts(t, memoryStore, map[string]string{boundTestFillerKey: "later"})
	boundStream.mustDrain(t)
	remainingKeys := slices.DeleteFunc(boundTestInstanceKeys(boundTestInstanceID), func(instanceKey string) bool {
		return instanceKey == types.KeyObservedInstanceService(boundTestInstanceID)
	})
	deleteBoundTestKeys(t, memoryStore, remainingKeys)
	boundStream.mustDrain(t)
	assertDeletesAdmitted(t, boundStream, append(remainingKeys, types.KeyObservedInstanceService(boundTestInstanceID)))
}

// TestTeamStreamResolvesInstanceAfterDropThroughD2: D13 "after a drop". A
// placement/ stream delivered checkout-b1 and its deletion (GC); once the
// association is dropped, a job named checkout reusing the ID goes through
// D2: its placement is hidden and the stream goes on.
func TestTeamStreamResolvesInstanceAfterDropThroughD2(t *testing.T) {
	memoryStore := newBoundTestStore(t)
	boundStream := openBoundTestStream(t, memoryStore, types.ScanPlacements)
	createBoundTestInstance(t, memoryStore, boundTestInstanceID)
	boundStream.mustDrain(t)
	deleteBoundTestKeys(t, memoryStore, boundTestInstanceKeys(boundTestInstanceID))
	boundStream.mustDrain(t)
	putBoundTestFacts(t, memoryStore, map[string]string{boundTestFillerKey: "later"})
	boundStream.mustDrain(t)
	putBoundTestFacts(t, memoryStore, map[string]string{
		types.KeyObservedInstanceService(boundTestInstanceID): "checkout",
		types.KeyDerivedJobInstanceOwner(boundTestInstanceID): "checkout",
		types.KeyPlacementInstance(boundTestInstanceID):       "job-node",
	})
	boundStream.mustDrain(t)
	if putCount := countPrefixed(boundStream.admittedEvents, "put "+types.KeyPlacementInstance(boundTestInstanceID)); putCount != 1 {
		t.Errorf("the payments stream admitted %d placement puts of %s, want 1 (the service instance's, not the job's): %v",
			putCount, boundTestInstanceID, boundStream.admittedEvents)
	}
	assertDeletesAdmitted(t, boundStream, []string{types.KeyPlacementInstance(boundTestInstanceID)})
}

// TestTeamStreamOnNarrowPrefixKeepsEntryAfterAllocationRelease: D13 "narrow
// prefix", the accepted residual. A network/allocation/ stream sees the
// allocation delete of a live instance and nothing of its later deletion:
// the entry stays, and the allocation delete reaches the team.
func TestTeamStreamOnNarrowPrefixKeepsEntryAfterAllocationRelease(t *testing.T) {
	memoryStore := newBoundTestStore(t)
	boundStream := openBoundTestStream(t, memoryStore, types.ScanNetworkAllocations)
	createBoundTestInstance(t, memoryStore, boundTestInstanceID)
	boundStream.mustDrain(t)
	deleteBoundTestKeys(t, memoryStore, []string{types.KeyNetworkAllocation(boundTestInstanceID)})
	boundStream.mustDrain(t)
	putBoundTestFacts(t, memoryStore, map[string]string{boundTestAllocationKey: "10.100.1.9"})
	boundStream.mustDrain(t)
	if _, kept := boundStream.streamFilter.instanceMemo.attributionByInstance[boundTestInstanceID]; !kept {
		t.Errorf("the network/allocation/ stream dropped %s after its allocation was released while alive", boundTestInstanceID)
	}
	assertDeletesAdmitted(t, boundStream, []string{types.KeyNetworkAllocation(boundTestInstanceID)})
}

// laggingInstanceKeys are the bound-test keys of an instance plus its
// readiness probe key, which the agent deletes while the instance is alive.
func laggingInstanceKeys(instanceID string) []string {
	return append(boundTestInstanceKeys(instanceID), types.KeyObservedInstanceProbeState(instanceID, types.ProbeReadiness))
}

// createLaggingInstance writes every lagging-test key of a checkout instance.
func createLaggingInstance(t *testing.T, memoryStore *store.MemoryStore, instanceID string) {
	t.Helper()
	instanceFacts := make(map[string]string)
	for _, instanceKey := range laggingInstanceKeys(instanceID) {
		instanceFacts[instanceKey] = "placed"
	}
	instanceFacts[types.KeyObservedInstanceService(instanceID)] = "checkout"
	putBoundTestFacts(t, memoryStore, instanceFacts)
}

// reusingJobKeys are the keys a job named checkout writes when it reuses
// instanceID (its creation transaction, marker included) and /api/gc deletes.
func reusingJobKeys(instanceID string) []string {
	return []string{
		types.KeyObservedInstanceService(instanceID), types.KeyDerivedJobInstanceOwner(instanceID),
		types.KeyObservedInstance(instanceID), types.KeyObservedInstanceState(instanceID),
	}
}

// commitReusingJob creates a job named checkout on instanceID, then deletes it.
func commitReusingJob(t *testing.T, memoryStore *store.MemoryStore, instanceID string) {
	t.Helper()
	jobFacts := make(map[string]string)
	for _, jobKey := range reusingJobKeys(instanceID) {
		jobFacts[jobKey] = "job"
	}
	jobFacts[types.KeyObservedInstanceService(instanceID)] = "checkout"
	putBoundTestFacts(t, memoryStore, jobFacts)
	deleteBoundTestKeys(t, memoryStore, reusingJobKeys(instanceID))
}

// assertNoPutAdmitted fails when the stream admitted any put: after the
// instances were deleted, every put belongs to the reusing job.
func assertNoPutAdmitted(t *testing.T, boundStream *boundTestStream) {
	t.Helper()
	var admittedPuts []string
	for _, admittedEvent := range boundStream.admittedEvents {
		if strings.HasPrefix(admittedEvent, "put ") {
			admittedPuts = append(admittedPuts, admittedEvent)
		}
	}
	if len(admittedPuts) > 0 {
		t.Errorf("the payments stream forwarded the job's puts %v (admitted %v)", admittedPuts, boundStream.admittedEvents)
	}
}

// TestLaggingStreamDropsInstanceAtItsOwnSeenMappingDelete: D13 "drop order"
// (narrow review M1). With an observed/instance/ stream's events held back,
// checkout-b1 loses its readiness key (R1), is deleted whole (R2), and a job
// reuses its ID and is deleted again. R1's read finds the mapping absent at
// S after R2; the drop at R2, seen by the stream, must not wait for S, so
// the job's facts go through D2 and are hidden.
func TestLaggingStreamDropsInstanceAtItsOwnSeenMappingDelete(t *testing.T) {
	memoryStore := newBoundTestStore(t)
	createLaggingInstance(t, memoryStore, boundTestInstanceID)
	boundStream := openBoundTestStream(t, memoryStore, types.ScanObservedInstances)
	boundStream.mustDrain(t)
	readinessKey := types.KeyObservedInstanceProbeState(boundTestInstanceID, types.ProbeReadiness)
	deleteBoundTestKeys(t, memoryStore, []string{readinessKey})
	deleteBoundTestKeys(t, memoryStore, slices.DeleteFunc(laggingInstanceKeys(boundTestInstanceID),
		func(instanceKey string) bool { return instanceKey == readinessKey }))
	commitReusingJob(t, memoryStore, boundTestInstanceID)
	boundStream.mustDrain(t)
	assertNoPutAdmitted(t, boundStream)
}

// TestLaggingStreamDropIsNotHeldBehindAnotherInstance: D13 "drop order"
// (narrow review M1). With the stream's events held back, checkout-y1 loses
// its readiness key and is deleted (its drop queued at a read's S), then
// checkout-b1 is deleted whole (R2) and a job reuses its ID and is deleted.
// checkout-b1's drop at R2 must not wait behind checkout-y1's later drop.
func TestLaggingStreamDropIsNotHeldBehindAnotherInstance(t *testing.T) {
	memoryStore := newBoundTestStore(t)
	const otherInstanceID = "checkout-y1"
	createLaggingInstance(t, memoryStore, boundTestInstanceID)
	createLaggingInstance(t, memoryStore, otherInstanceID)
	boundStream := openBoundTestStream(t, memoryStore, types.ScanObservedInstances)
	boundStream.mustDrain(t)
	deleteBoundTestKeys(t, memoryStore, []string{types.KeyObservedInstanceProbeState(otherInstanceID, types.ProbeReadiness)})
	deleteBoundTestKeys(t, memoryStore, boundTestInstanceKeys(otherInstanceID))
	deleteBoundTestKeys(t, memoryStore, laggingInstanceKeys(boundTestInstanceID))
	commitReusingJob(t, memoryStore, boundTestInstanceID)
	boundStream.mustDrain(t)
	assertNoPutAdmitted(t, boundStream)
}

// errInjectedMappingRead is the error the failing store returns.
var errInjectedMappingRead = errors.New("injected mapping read failure")

// mappingReadFailingStore fails ScanWithRevision of one key once failKey is set.
type mappingReadFailingStore struct {
	*store.MemoryStore        // MemoryStore answers every other read
	failKey            string // failKey is the prefix whose ScanWithRevision fails ("" = none)
}

// ScanWithRevision fails for failKey and reads the memory store otherwise.
func (failingStore *mappingReadFailingStore) ScanWithRevision(ctx context.Context, prefix string) (*store.ScanResult, error) {
	if failingStore.failKey != "" && prefix == failingStore.failKey {
		return nil, errInjectedMappingRead
	}
	return failingStore.MemoryStore.ScanWithRevision(ctx, prefix)
}

// TestTeamStreamEndsOnFailedMappingReadAndDropsNothing: D13 "drop order"
// rule 3 (D5). A "" stream sees checkout-b1's allocation delete; the read of
// its mapping when the revision ends fails. AdmitEvent returns that error
// (the stream ends), the entry is kept and no drop is queued.
func TestTeamStreamEndsOnFailedMappingReadAndDropsNothing(t *testing.T) {
	memoryStore := newBoundTestStore(t)
	createBoundTestInstance(t, memoryStore, boundTestInstanceID)
	failingStore := &mappingReadFailingStore{MemoryStore: memoryStore}
	eventChannel, streamFilter, openError := OpenTeamFactStream(t.Context(), failingStore, "", boundTestTeams)
	if openError != nil {
		t.Fatalf("open stream: %v", openError)
	}
	boundStream := &boundTestStream{eventChannel: eventChannel, streamFilter: streamFilter}
	failingStore.failKey = types.KeyObservedInstanceService(boundTestInstanceID)
	deleteBoundTestKeys(t, memoryStore, []string{types.KeyNetworkAllocation(boundTestInstanceID)})
	putBoundTestFacts(t, memoryStore, map[string]string{boundTestFillerKey: "later"})
	if drainError := boundStream.drainBufferedEvents(t.Context()); !errors.Is(drainError, errInjectedMappingRead) {
		t.Errorf("the stream ended with %v, want the failed mapping read %v", drainError, errInjectedMappingRead)
	}
	if _, kept := streamFilter.instanceMemo.attributionByInstance[boundTestInstanceID]; !kept {
		t.Errorf("a failed mapping read dropped %s", boundTestInstanceID)
	}
	if queuedDrops := len(streamFilter.instanceMemo.dropRevisionByInstance); queuedDrops != 0 {
		t.Errorf("a failed mapping read queued %d drops, want none", queuedDrops)
	}
}
