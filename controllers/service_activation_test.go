// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers_test

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/lang"
	"github.com/boyadzhievb/ccattler/scheduler"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// maxActivationCycles bounds the reconcile rounds a test runs until converged.
const maxActivationCycles = 40

// writeObservingStore calls afterWrite after every successful write, and can
// refuse every write of one key.
type writeObservingStore struct {
	store.StateStore
	afterWrite func() // afterWrite runs after each successful write.
	refusedKey string // refusedKey makes writes of this key fail when set.
}

// Put refuses the refused key, else writes and reports the write.
func (observingStore *writeObservingStore) Put(ctx context.Context, key string, value []byte) (int64, error) {
	if key == observingStore.refusedKey {
		return 0, errors.New("injected store failure")
	}
	revision, putError := observingStore.StateStore.Put(ctx, key, value)
	if putError == nil {
		observingStore.afterWrite()
	}
	return revision, putError
}

// Delete deletes and reports the write.
func (observingStore *writeObservingStore) Delete(ctx context.Context, key string) error {
	deleteError := observingStore.StateStore.Delete(ctx, key)
	if deleteError == nil {
		observingStore.afterWrite()
	}
	return deleteError
}

// Transaction refuses a transaction holding the refused key, else commits and
// reports the write.
func (observingStore *writeObservingStore) Transaction(ctx context.Context, compares []store.Compare, onSuccess []store.Op, onFailure []store.Op) (bool, error) {
	for _, operation := range onSuccess {
		if operation.Key == observingStore.refusedKey {
			return false, errors.New("injected store failure")
		}
	}
	committed, transactionError := observingStore.StateStore.Transaction(ctx, compares, onSuccess, onFailure)
	if transactionError == nil {
		observingStore.afterWrite()
	}
	return committed, transactionError
}

// activationCluster runs real controllers, one cycle at a time, on a memory store.
type activationCluster struct {
	t                  *testing.T
	ctx                context.Context
	factStore          *store.MemoryStore   // factStore is read and written by the controllers.
	applyStore         *writeObservingStore // applyStore is what apply writes through.
	runner             *controllers.Runner
	instanceController controllers.Controller
	intentResolver     controllers.Controller
	placementScheduler controllers.Controller
	seenInstanceIDs    map[string]map[string]bool // seenInstanceIDs maps service to every instance ID ever stored.
}

// newActivationCluster returns a cluster with the given alive nodes, whose
// controllers reconcile after every single write of an apply.
func newActivationCluster(t *testing.T, nodeIDs ...string) *activationCluster {
	t.Helper()
	factStore := store.NewMemoryStore()
	t.Cleanup(func() { _ = factStore.Close() })
	placementScheduler := scheduler.NewScheduler()
	placementScheduler.SetPlacementGracePeriod(0)
	cluster := &activationCluster{
		t: t, ctx: context.Background(), factStore: factStore,
		runner:             controllers.NewRunner(factStore),
		instanceController: controllers.NewInstanceController(),
		intentResolver:     controllers.NewIntentResolverController(),
		placementScheduler: placementScheduler,
		seenInstanceIDs:    make(map[string]map[string]bool),
	}
	cluster.applyStore = &writeObservingStore{StateStore: factStore, afterWrite: func() {
		cluster.reconcile(cluster.instanceController, cluster.intentResolver, cluster.instanceController)
	}}
	for _, nodeID := range nodeIDs {
		if writeError := types.WriteNode(cluster.ctx, factStore, types.Node{
			ID: nodeID, State: types.NodeAlive,
			CapacityCPU: 64000, CapacityMemory: 131072, AvailableCPU: 64000, AvailableMemory: 131072,
		}); writeError != nil {
			t.Fatal(writeError)
		}
	}
	return cluster
}

// reconcile runs one cycle of each controller in order, recording instances.
func (cluster *activationCluster) reconcile(cycleControllers ...controllers.Controller) {
	cluster.t.Helper()
	for _, controller := range cycleControllers {
		if cycleError := cluster.runner.ExecuteCycleForTest(cluster.ctx, controller); cycleError != nil {
			cluster.t.Fatalf("%s: %v", controller.Name(), cycleError)
		}
		cluster.recordInstances()
	}
}

// settle reconciles the resolver, instance controller and scheduler until a
// round writes nothing.
func (cluster *activationCluster) settle() {
	cluster.t.Helper()
	for range maxActivationCycles {
		revisionBefore, revisionError := cluster.factStore.Revision(cluster.ctx)
		if revisionError != nil {
			cluster.t.Fatal(revisionError)
		}
		cluster.reconcile(cluster.intentResolver, cluster.instanceController, cluster.placementScheduler)
		if revisionAfter, _ := cluster.factStore.Revision(cluster.ctx); revisionAfter == revisionBefore {
			return
		}
	}
	cluster.t.Fatalf("not converged after %d rounds", maxActivationCycles)
}

// recordInstances remembers the service of every stored instance.
func (cluster *activationCluster) recordInstances() {
	cluster.t.Helper()
	facts, scanError := cluster.factStore.Scan(cluster.ctx, types.ScanObservedInstances)
	if scanError != nil {
		cluster.t.Fatal(scanError)
	}
	for _, fact := range facts {
		instanceID, isServiceFact := strings.CutSuffix(strings.TrimPrefix(fact.Key, types.ScanObservedInstances), "/service")
		if !isServiceFact {
			continue
		}
		serviceName := string(fact.Value)
		if cluster.seenInstanceIDs[serviceName] == nil {
			cluster.seenInstanceIDs[serviceName] = make(map[string]bool)
		}
		cluster.seenInstanceIDs[serviceName][instanceID] = true
	}
}

// createdIDs returns every instance ID ever created for the service, sorted.
func (cluster *activationCluster) createdIDs(serviceName string) []string {
	instanceIDs := make([]string, 0, len(cluster.seenInstanceIDs[serviceName]))
	for instanceID := range cluster.seenInstanceIDs[serviceName] {
		instanceIDs = append(instanceIDs, instanceID)
	}
	sort.Strings(instanceIDs)
	return instanceIDs
}

// requireCreatedIDs fails unless exactly want were ever created for the service.
func (cluster *activationCluster) requireCreatedIDs(serviceName string, want ...string) {
	cluster.t.Helper()
	if got := cluster.createdIDs(serviceName); strings.Join(got, ",") != strings.Join(want, ",") {
		cluster.t.Fatalf("instances created for %s: %v, want %v", serviceName, got, want)
	}
}

// apply applies input through the observing store and requires success.
func (cluster *activationCluster) apply(input string) {
	cluster.t.Helper()
	if applyError := lang.Apply(cluster.ctx, cluster.applyStore, input); applyError != nil {
		cluster.t.Fatalf("apply: %v", applyError)
	}
}

// put stores values directly, without reconciling.
func (cluster *activationCluster) put(key string, value string) {
	cluster.t.Helper()
	if _, putError := cluster.factStore.Put(cluster.ctx, key, []byte(value)); putError != nil {
		cluster.t.Fatal(putError)
	}
}

// read returns the stored value of key, or "" when absent.
func (cluster *activationCluster) read(key string) string {
	return store.ReadValueOrEmpty(cluster.ctx, cluster.factStore, key)
}

// statefulSource is a configuration with one stateful service.
func statefulSource(image string, instances int) string {
	return fmt.Sprintf("service redis {\n    image %s\n    instances %d\n    stateful\n}\n", image, instances)
}

// TestStatefulFirstApplyAlwaysCreatesOrdinalInstance: M313, controllers that
// reconcile after every stored fact only ever create redis-0.
func TestStatefulFirstApplyAlwaysCreatesOrdinalInstance(t *testing.T) {
	cluster := newActivationCluster(t)
	cluster.apply(statefulSource("redis:7", 1))
	cluster.settle()
	cluster.requireCreatedIDs("redis", "redis-0")
}

// TestStatefulThreeInstancesFirstApplyStartsWithOrdinalZero: M293's failure as
// M313's defect, a cycle between the count and the flag of three instances.
func TestStatefulThreeInstancesFirstApplyStartsWithOrdinalZero(t *testing.T) {
	cluster := newActivationCluster(t)
	cluster.apply(statefulSource("postgres:16", 3))
	cluster.settle()
	cluster.requireCreatedIDs("redis", "redis-0")
}

// TestStatefulReapplyAfterDeletionCreatesOrdinalInstance: M313, counts left by
// an earlier declaration do not start instances before the kind is stored.
func TestStatefulReapplyAfterDeletionCreatesOrdinalInstance(t *testing.T) {
	cluster := newActivationCluster(t)
	cluster.put(types.KeyDesiredServiceInstances("redis"), "1")
	cluster.put(types.KeyIntentUserServiceInstances("redis"), "1")
	cluster.put(types.KeyEffectiveServiceInstances("redis"), "1")
	cluster.reconcile(cluster.intentResolver) // undeclared: the resolver sets the count to 0
	cluster.apply(statefulSource("redis:7", 1))
	cluster.settle()
	cluster.requireCreatedIDs("redis", "redis-0")
}

// TestInstanceCountNeverVisibleWithoutServiceKind: M313, both writers of the
// effective count show it only together with the service's kind.
func TestInstanceCountNeverVisibleWithoutServiceKind(t *testing.T) {
	t.Run("apply writes a stateful service's count", testApplyCountCarriesStatefulKind)
	t.Run("intent resolver writes a per-node service's count", testResolverCountCarriesPlacementMode)
}

// testApplyCountCarriesStatefulKind checks every revision of a stateful apply.
func testApplyCountCarriesStatefulKind(t *testing.T) {
	cluster := newActivationCluster(t)
	reconcileAfterWrite := cluster.applyStore.afterWrite
	cluster.applyStore.afterWrite = func() {
		for _, countKey := range []string{
			types.KeyEffectiveServiceInstances("redis"), types.KeyIntentUserServiceInstances("redis"),
		} {
			if cluster.read(countKey) != "" && cluster.read(types.KeyEffectiveServiceStateful("redis")) != "true" {
				t.Errorf("%s is visible without the stateful flag", countKey)
			}
		}
		reconcileAfterWrite()
	}
	cluster.apply(statefulSource("redis:7", 1))
	cluster.settle()
	cluster.requireCreatedIDs("redis", "redis-0")
}

// testResolverCountCarriesPlacementMode makes the resolver's output exceed the
// runner's transaction budget, so ungrouped pairs would be split.
func testResolverCountCarriesPlacementMode(t *testing.T) {
	cluster := newActivationCluster(t, "node-1", "node-2")
	// One service needs only its count written, which puts every later pair on
	// an odd position of the resolver's output.
	serviceNames := []string{"aaa"}
	for serviceIndex := range controllers.MaxTransactionChanges / 2 {
		serviceNames = append(serviceNames, fmt.Sprintf("svc%02d", serviceIndex))
	}
	var source strings.Builder
	for _, serviceName := range serviceNames {
		fmt.Fprintf(&source, "service %s {\n    image agent:1\n    instances 1\n    placement {\n        mode per-node\n    }\n}\n", serviceName)
	}
	if applyError := lang.Apply(cluster.ctx, cluster.factStore, source.String()); applyError != nil {
		t.Fatal(applyError)
	}
	cluster.put(types.KeyEffectiveServicePlacementMode("aaa"), string(types.PlacementModePerNode))

	for range 3 {
		cluster.reconcile(cluster.intentResolver)
		for _, serviceName := range serviceNames {
			if cluster.read(types.KeyEffectiveServiceInstances(serviceName)) != "" &&
				cluster.read(types.KeyEffectiveServicePlacementMode(serviceName)) != string(types.PlacementModePerNode) {
				t.Fatalf("%s has a count without its placement mode", serviceName)
			}
		}
		cluster.reconcile(cluster.instanceController)
	}
	cluster.settle()
	for _, serviceName := range serviceNames {
		requirePerNodeInstances(cluster, serviceName, 2)
	}
}

// requirePerNodeInstances fails unless the service has nodeCount instances with
// generated IDs, each on its own node.
func requirePerNodeInstances(cluster *activationCluster, serviceName string, nodeCount int) {
	cluster.t.Helper()
	instanceIDs := cluster.createdIDs(serviceName)
	placedNodes := make(map[string]bool)
	for _, instanceID := range instanceIDs {
		if strings.HasPrefix(instanceID, serviceName+"-") {
			cluster.t.Fatalf("per-node %s got an ordinal ID: %s", serviceName, instanceID)
		}
		placedNodes[cluster.read(types.KeyPlacementInstance(instanceID))] = true
	}
	if len(instanceIDs) != nodeCount || len(placedNodes) != nodeCount || placedNodes[""] {
		cluster.t.Fatalf("%s: instances %v on nodes %v, want one on each of %d", serviceName, instanceIDs, placedNodes, nodeCount)
	}
}

// TestStatefulUpdateKeepsOrdinalInstances: M313, scaling a running stateful
// service with a new image adds the next ordinals and keeps {service}-0.
func TestStatefulUpdateKeepsOrdinalInstances(t *testing.T) {
	cluster := newActivationCluster(t)
	// Stored without cycles in between, so redis-0 exists as after a good first apply.
	if applyError := lang.Apply(cluster.ctx, cluster.factStore, statefulSource("redis:7", 1)); applyError != nil {
		t.Fatal(applyError)
	}
	cluster.settle()
	cluster.put(types.KeyObservedInstanceState("redis-0"), string(types.InstanceRunning))

	cluster.apply(statefulSource("redis:8", 3))
	for _, instanceID := range []string{"redis-1", "redis-2"} {
		cluster.settle()
		if image := cluster.read(types.KeyDerivedInstanceImage(instanceID)); image != "redis:8" {
			t.Fatalf("%s image: %q, want redis:8", instanceID, image)
		}
		cluster.put(types.KeyObservedInstanceState(instanceID), string(types.InstanceRunning))
	}
	cluster.requireCreatedIDs("redis", "redis-0", "redis-1", "redis-2")
	if stopped := cluster.read(types.KeyDerivedInstanceControllerStopped("redis-0")); stopped != "" {
		t.Fatalf("redis-0 was stopped: %q", stopped)
	}
}

// TestFailedApplyStartsNoInstance: M313, a first apply whose last facts are
// refused reports the error and starts nothing; the next one completes it.
func TestFailedApplyStartsNoInstance(t *testing.T) {
	cluster := newActivationCluster(t)
	cluster.applyStore.refusedKey = types.KeyEffectiveServiceStateful("redis")
	if applyError := lang.Apply(cluster.ctx, cluster.applyStore, statefulSource("redis:7", 1)); applyError == nil {
		t.Fatal("apply succeeded although the store refused a fact")
	}
	cluster.settle()
	cluster.requireCreatedIDs("redis")

	cluster.applyStore.refusedKey = ""
	cluster.apply(statefulSource("redis:7", 1))
	cluster.settle()
	cluster.requireCreatedIDs("redis", "redis-0")
}

// TestReapplyKeepsExistingStatefulInstance: M313, an instance with a random ID
// from an earlier version is neither stopped nor replaced by a re-apply.
func TestReapplyKeepsExistingStatefulInstance(t *testing.T) {
	const randomID = "redis-87f8c99db7"
	cluster := newActivationCluster(t)
	if applyError := lang.Apply(cluster.ctx, cluster.factStore, statefulSource("redis:7", 1)); applyError != nil {
		t.Fatal(applyError)
	}
	cluster.put(types.KeyObservedInstance(randomID), "")
	cluster.put(types.KeyObservedInstanceService(randomID), "redis")
	cluster.put(types.KeyObservedInstanceState(randomID), string(types.InstanceRunning))

	cluster.apply(statefulSource("redis:7", 1))
	cluster.settle()
	cluster.requireCreatedIDs("redis", randomID)
	if stopped := cluster.read(types.KeyDerivedInstanceControllerStopped(randomID)); stopped != "" {
		t.Fatalf("the existing instance was stopped: %q", stopped)
	}
}
