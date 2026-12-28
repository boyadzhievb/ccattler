// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// network_agent_test.go drives the containerd runtime on a fake machine through the agent and the controllers
// (M360): instances keep their IDs after crashes, and wait when a network cannot be released safely.
package runtime_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/agent"
	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/scheduler"
	"github.com/boyadzhievb/ccattler/storage"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// The node of these tests and where its leftovers are published.
const (
	networkNodeID       = "node-1"
	networkLeftoversKey = "observed/node/node-1/network_leftovers"
)

// networkRuntime is the real ContainerdRuntime on a fake machine, with the image questions answered, and each
// cycle of its agent held until the test lets it go.
type networkRuntime struct {
	*runtime.ContainerdRuntime
	listed  chan struct{} // listed reports that a cycle begins.
	proceed chan struct{} // proceed lets it go on.
}

// List waits for the test before the cycle goes on.
func (stepped networkRuntime) List(ctx context.Context) ([]runtime.Status, error) {
	select {
	case stepped.listed <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	select {
	case <-stepped.proceed:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return stepped.ContainerdRuntime.List(ctx)
}

// PullImage does nothing: every image is present.
func (networkRuntime) PullImage(context.Context, string, string) error { return nil }

// IsImageCached reports every image as present.
func (networkRuntime) IsImageCached(context.Context, string) bool { return true }

// Stats reports nothing.
func (networkRuntime) Stats(context.Context, string) (runtime.ResourceStats, error) {
	return runtime.ResourceStats{}, nil
}

// ListImages reports no images.
func (networkRuntime) ListImages(context.Context) ([]runtime.ImageInfo, error) { return nil, nil }

// networkCluster is one node with its controllers.
type networkCluster struct {
	store       *store.MemoryStore       // store holds the facts.
	machine     *runtime.FakeMachine     // machine is the node.
	controllers []controllers.Controller // controllers run before every agent cycle.
	stepped     networkRuntime           // stepped is the current agent process's runtime.
	volumes     storage.StorageProvider  // volumes provides local-path volumes.
	stop        func()                   // stop kills the current agent process.
	cancel      context.CancelFunc       // cancel asks the current agent process to stop, without waiting.
	failed      []string                 // failed lists the instances ever seen failed.
}

// newNetworkCluster seeds nothing but the node's controllers and a running agent.
func newNetworkCluster(t *testing.T) *networkCluster {
	t.Helper()
	placement := scheduler.NewScheduler()
	placement.SetPlacementGracePeriod(0)
	volumes, providerError := storage.NewLocalPathStorageProvider(t.TempDir())
	if providerError != nil {
		t.Fatal(providerError)
	}
	cluster := &networkCluster{store: store.NewMemoryStore(), machine: runtime.NewFakeMachine(t), volumes: volumes,
		controllers: []controllers.Controller{controllers.NewInstanceController(), placement, controllers.NewFailureController()}}
	cluster.startAgent(t)
	t.Cleanup(func() {
		cluster.stop()
		_ = cluster.store.Close()
	})
	return cluster
}

// startAgent runs a new agent process, held before its first cycle.
func (cluster *networkCluster) startAgent(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	stepped := networkRuntime{ContainerdRuntime: cluster.machine.NewRuntime(), listed: make(chan struct{}), proceed: make(chan struct{})}
	cluster.stepped = stepped
	nodeAgent := agent.New(networkNodeID, cluster.store, stepped)
	nodeAgent.SetStorageProvider(cluster.volumes)
	nodeAgent.SetInterval(time.Millisecond)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		_ = nodeAgent.Run(ctx)
	}()
	cluster.cancel = cancel
	cluster.stop = func() {
		cancel()
		<-finished
	}
	cluster.awaitCycle(t)
}

// restartAgent kills the agent process and starts a new one.
func (cluster *networkCluster) restartAgent(t *testing.T) {
	t.Helper()
	cluster.stop()
	cluster.startAgent(t)
}

// awaitCycle waits until the agent begins a cycle.
func (cluster *networkCluster) awaitCycle(t *testing.T) {
	t.Helper()
	select {
	case <-cluster.stepped.listed:
	case <-time.After(30 * time.Second):
		t.Fatal("the agent's loop does not go on")
	}
}

// step runs every controller once, then one agent cycle.
func (cluster *networkCluster) step(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	for _, controller := range cluster.controllers {
		facts, scanError := cluster.store.Scan(ctx, "")
		if scanError != nil {
			t.Fatal(scanError)
		}
		changes, reconcileError := controller.Reconcile(ctx, facts)
		if reconcileError != nil {
			t.Fatal(reconcileError)
		}
		for _, change := range changes {
			if change.Type != store.OpDelete {
				cluster.put(t, change.Key, string(change.Value))
			} else if deleteError := cluster.store.Delete(ctx, change.Key); deleteError != nil && !errors.Is(deleteError, store.ErrKeyNotFound) {
				t.Fatal(deleteError)
			}
		}
	}
	cluster.stepped.proceed <- struct{}{}
	cluster.awaitCycle(t)
	cluster.noteFailed(t)
}

// noteFailed records every instance that is failed now.
func (cluster *networkCluster) noteFailed(t *testing.T) {
	t.Helper()
	facts, scanError := cluster.store.Scan(context.Background(), "observed/instance/")
	if scanError != nil {
		t.Fatal(scanError)
	}
	for _, fact := range facts {
		if strings.HasSuffix(fact.Key, "/state") && string(fact.Value) == string(types.InstanceFailed) {
			cluster.failed = append(cluster.failed, fact.Key)
		}
	}
}

// steps runs a few whole steps.
func (cluster *networkCluster) steps(t *testing.T) {
	t.Helper()
	for range 8 {
		cluster.step(t)
	}
}

// until steps until the condition holds, for at most 30 seconds (the back-off after an exit is 10).
func (cluster *networkCluster) until(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := time.After(30 * time.Second)
	for !condition() {
		select {
		case <-deadline:
			t.Fatalf("timed out waiting until %s; instances %v", what, cluster.instances(t))
		case <-time.After(5 * time.Millisecond):
		}
		cluster.step(t)
	}
}

// put writes one fact.
func (cluster *networkCluster) put(t *testing.T, key string, value string) {
	t.Helper()
	if _, putError := cluster.store.Put(context.Background(), key, []byte(value)); putError != nil {
		t.Fatal(putError)
	}
}

// value reads one fact, "" without it.
func (cluster *networkCluster) value(key string) string {
	fact, readError := cluster.store.Get(context.Background(), key)
	if readError != nil {
		return ""
	}
	return string(fact.Value)
}

// deploy declares a service with a number of instances.
func (cluster *networkCluster) deploy(t *testing.T, service string, count string, stateful bool) {
	t.Helper()
	cluster.put(t, types.KeyDesiredServiceImage(service), service+":1")
	cluster.put(t, types.KeyEffectiveServiceInstances(service), count)
	if stateful {
		cluster.put(t, types.KeyEffectiveServiceStateful(service), "true")
	}
}

// instances returns the IDs of every instance with a state, sorted.
func (cluster *networkCluster) instances(t *testing.T) []string {
	t.Helper()
	facts, scanError := cluster.store.Scan(context.Background(), "observed/instance/")
	if scanError != nil {
		t.Fatal(scanError)
	}
	var instanceIDs []string
	for _, fact := range facts {
		if instanceID, isState := strings.CutSuffix(strings.TrimPrefix(fact.Key, "observed/instance/"), "/state"); isState {
			instanceIDs = append(instanceIDs, instanceID+"="+string(fact.Value))
		}
	}
	return instanceIDs
}

// running reports whether the instance is recorded running and holds what a working network has.
func (cluster *networkCluster) running(instanceID string) bool {
	held := slices.DeleteFunc(cluster.machine.Holds(instanceID), func(resource string) bool { return resource == "record" })
	return cluster.value(types.KeyObservedInstanceState(instanceID)) == string(types.InstanceRunning) &&
		slices.Equal(held, []string{"namespace", "reservation", "rules", "attachment"})
}

// runOne deploys one instance of web and returns its ID once it runs.
func (cluster *networkCluster) runOne(t *testing.T) string {
	t.Helper()
	cluster.deploy(t, "web", "1", false)
	var instanceID string
	cluster.until(t, "the instance runs", func() bool {
		instances := cluster.instances(t)
		if len(instances) != 1 {
			return false
		}
		instanceID, _, _ = strings.Cut(instances[0], "=")
		return cluster.running(instanceID)
	})
	return instanceID
}

// assertSameInstances fails unless these are the only instances ever, and none was failed.
func (cluster *networkCluster) assertSameInstances(t *testing.T, instanceIDs ...string) {
	t.Helper()
	var want []string
	for _, instanceID := range instanceIDs {
		want = append(want, instanceID+"="+string(types.InstanceRunning))
	}
	slices.Sort(want)
	if instances := cluster.instances(t); !slices.Equal(instances, want) || len(cluster.failed) > 0 {
		t.Errorf("instances %v, want %v; ever failed: %v", instances, want, cluster.failed)
	}
}

// restarts returns the instance's restart count.
func (cluster *networkCluster) restarts(instanceID string) string {
	return cluster.value(types.KeyObservedInstanceRestarts(instanceID))
}

// TestContainerRestartsUnderSameIDAfterAgentCrash: after an agent crash and a process exit, or a power loss, the
// instance runs again under its ID; the restart of a container of the same agent is unchanged.
func TestContainerRestartsUnderSameIDAfterAgentCrash(t *testing.T) {
	for name, crash := range map[string]func(t *testing.T, cluster *networkCluster, instanceID string){
		"process_exit": func(t *testing.T, cluster *networkCluster, instanceID string) {
			cluster.restartAgent(t)
			cluster.steps(t)
			cluster.machine.Exit(instanceID)
		},
		"power_loss": func(t *testing.T, cluster *networkCluster, _ string) {
			cluster.stop()
			cluster.machine.PowerOff()
			cluster.startAgent(t)
		},
		"same_agent": func(_ *testing.T, cluster *networkCluster, instanceID string) { cluster.machine.Exit(instanceID) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cluster := newNetworkCluster(t)
			instanceID := cluster.runOne(t)
			cluster.machine.Leftover("web-bystander")
			crash(t, cluster, instanceID)
			cluster.until(t, "it runs again", func() bool { return cluster.restarts(instanceID) == "1" && cluster.running(instanceID) })
			cluster.assertSameInstances(t, instanceID)
			if name == "same_agent" && len(cluster.machine.Holds("web-bystander")) == 0 {
				t.Error("a restart released another ID's resources before the sweep was due")
			}
		})
	}
}

// TestStatefulNameSurvivesAgentCrash: "cca restart db-0" after an agent crash gives db-0 a new container, and
// db-1 keeps its own.
func TestStatefulNameSurvivesAgentCrash(t *testing.T) {
	cluster := newNetworkCluster(t)
	cluster.deploy(t, "db", "2", true)
	cluster.until(t, "both run", func() bool { return cluster.running("db-0") && cluster.running("db-1") })
	cluster.restartAgent(t)
	cluster.steps(t)
	firstAddress, otherAddress := cluster.machine.Address("db-0"), cluster.machine.Address("db-1")
	cluster.put(t, types.KeyObservedInstanceState("db-0"), string(types.InstanceStopped)) // what cca restart writes
	adds := cluster.machine.Adds("db-0")
	cluster.until(t, "db-0 runs again in a new container", func() bool {
		return cluster.machine.Adds("db-0") > adds && cluster.running("db-0")
	})
	if !slices.Equal(cluster.machine.Address("db-0"), firstAddress) {
		t.Errorf("db-0 has %v, was %v", cluster.machine.Address("db-0"), firstAddress)
	}
	cluster.steps(t)
	cluster.assertSameInstances(t, "db-0", "db-1")
	if !slices.Equal(cluster.machine.Address("db-1"), otherAddress) {
		t.Errorf("db-1 got another container: %v, was %v", cluster.machine.Address("db-1"), otherAddress)
	}
}

// assertStillPending runs more steps and fails unless the instance stays pending and was never failed.
func (cluster *networkCluster) assertStillPending(t *testing.T, instanceID string) {
	t.Helper()
	cluster.steps(t)
	state := cluster.value(types.KeyObservedInstanceState(instanceID))
	if (state != "" && state != string(types.InstancePending)) || len(cluster.failed) > 0 {
		t.Errorf("%s is %q, ever failed %v; want pending", instanceID, state, cluster.failed)
	}
}

// waitingReason steps until the instance's reason says that its network is not released, and returns it.
func (cluster *networkCluster) waitingReason(t *testing.T, instanceID string) string {
	t.Helper()
	var reason string
	cluster.until(t, instanceID+" says why it waits", func() bool {
		reason = cluster.value(types.KeyObservedInstanceStatusReason(instanceID))
		return strings.Contains(reason, "the network is not released")
	})
	return reason
}

// placeWaiting places a stateful instance whose ID has leftovers.
func (cluster *networkCluster) placeWaiting(t *testing.T) {
	t.Helper()
	cluster.deploy(t, "db", "1", true)
}

// TestStartWaitsWhenAbsenceIsUnknown: while containerd does not show everything, nothing is released or started;
// once it does, the instance starts under its ID.
func TestStartWaitsWhenAbsenceIsUnknown(t *testing.T) {
	for name, breakView := range map[string]func(containerd *runtime.FakeContainerd, broken bool){
		"containerd does not answer": func(containerd *runtime.FakeContainerd, broken bool) { containerd.FailNamespaces(broken) },
		"one namespace cannot be listed": func(containerd *runtime.FakeContainerd, broken bool) {
			containerd.FailListOf("k8s.io", broken)
		},
		"one container cannot be read": func(containerd *runtime.FakeContainerd, broken bool) {
			if !broken {
				containerd.RemoveIn("k8s.io", "bystander")
				return
			}
			containerd.BreakIn("k8s.io", "bystander")
		},
	} {
		t.Run(name, func(t *testing.T) {
			cluster := newNetworkCluster(t)
			cluster.machine.Containerd().PutIn("k8s.io", "bystander", nil)
			cluster.machine.Leftover("db-0")
			breakView(cluster.machine.Containerd(), true)
			cluster.placeWaiting(t)
			cluster.waitingReason(t, "db-0")
			cluster.assertStillPending(t, "db-0")
			held := cluster.machine.Holds("db-0")
			if !slices.Equal(held, []string{"namespace", "reservation", "rules", "attachment"}) {
				t.Errorf("released or started while unknown: %v", held)
			}
			breakView(cluster.machine.Containerd(), false)
			cluster.until(t, "it runs", func() bool { return cluster.running("db-0") })
			cluster.assertSameInstances(t, "db-0")
		})
	}
}

// TestStartWaitsWhenOwnershipIsUnproven: a namespace with the ID's name that no record names stays, and the
// instance waits with the path; it starts once an administrator has removed it.
func TestStartWaitsWhenOwnershipIsUnproven(t *testing.T) {
	cluster := newNetworkCluster(t)
	path := cluster.machine.Stranger("db-0")
	cluster.placeWaiting(t)
	if reason := cluster.waitingReason(t, "db-0"); !strings.Contains(reason, path) || !strings.Contains(reason, "no record") {
		t.Errorf("reason %q, want the path and that no record names it", reason)
	}
	cluster.assertStillPending(t, "db-0")
	if !slices.Equal(cluster.machine.Holds("db-0"), []string{"namespace"}) {
		t.Errorf("holds %v", cluster.machine.Holds("db-0"))
	}
	cluster.machine.Unstranger("db-0")
	cluster.until(t, "it runs", func() bool { return cluster.running("db-0") })
	cluster.assertSameInstances(t, "db-0")
}

// TestFailedReleaseIsRetriedAndDoesNotHoldTheStop: a removed container's volume is free although its network is
// not released; a later cycle releases it.
func TestFailedReleaseIsRetriedAndDoesNotHoldTheStop(t *testing.T) {
	cluster := newNetworkCluster(t)
	cluster.put(t, types.KeyDesiredServiceVolume("web", "data"), "/data")
	cluster.put(t, "desired/volume/data/size", "1Gi")
	cluster.put(t, "observed/volume/data/state", string(types.VolumeAvailable))
	instanceID := cluster.runOne(t)
	cluster.machine.FailPlugin(instanceID, true)
	cluster.deploy(t, "web", "0", false)
	cluster.until(t, "it is stopped", func() bool {
		return cluster.value(types.KeyObservedInstanceState(instanceID)) == string(types.InstanceStopped) &&
			cluster.value("observed/volume/data/instance") == ""
	})
	if held := cluster.machine.Holds(instanceID); !slices.Contains(held, "reservation") || !slices.Contains(held, "record") {
		t.Fatalf("holds %v, want the unreleased network", held)
	}
	cluster.until(t, "the failure is published", func() bool {
		return strings.Contains(cluster.value(networkLeftoversKey), instanceID)
	})
	cluster.machine.FailPlugin(instanceID, false)
	cluster.until(t, "the network is released", func() bool {
		cluster.machine.Advance(time.Minute)
		held := cluster.machine.Holds(instanceID)
		return slices.Equal(held, []string{"reservation", "record"}) && cluster.value(networkLeftoversKey) == ""
	})
}

// TestSweepIsBounded: a release that never returns holds up neither the other releases nor a start, is named in
// the fact, and the fact goes once the retry succeeds.
func TestSweepIsBounded(t *testing.T) {
	cluster := newNetworkCluster(t)
	leftovers := []string{"old-a", "old-b", "old-c", "old-d", "old-e", "old-f"}
	cluster.stop()
	for _, instanceID := range leftovers {
		cluster.machine.Leftover(instanceID)
	}
	cluster.machine.BreakPlugin("old-a", true)
	cluster.startAgent(t)
	cluster.steps(t)
	cluster.machine.Advance(time.Minute + time.Second)
	cluster.deploy(t, "db", "1", true)
	cluster.until(t, "the others are released and the instance runs", func() bool {
		cluster.machine.Advance(time.Second)
		released := !slices.ContainsFunc(leftovers[1:], func(instanceID string) bool { return len(cluster.machine.Holds(instanceID)) > 0 })
		return released && cluster.running("db-0")
	})
	fact, decoded := types.DecodeNetworkLeftovers([]byte(cluster.value(networkLeftoversKey)))
	if !decoded || fact.Failed != 1 || len(fact.Entries) != 1 || fact.Entries[0].Name != "old-a" || fact.Entries[0].Reason == "" {
		t.Errorf("fact %q, want old-a with its reason", cluster.value(networkLeftoversKey))
	}
	t.Run("recovers", func(t *testing.T) {
		cluster.machine.BreakPlugin("old-a", false)
		cluster.until(t, "the fact is deleted", func() bool {
			cluster.machine.Advance(time.Minute)
			return len(cluster.machine.Holds("old-a")) == 0 && cluster.value(networkLeftoversKey) == ""
		})
	})
}

// hangingDatabases is a cluster whose agent starts six stateful services over leftovers that the plugin
// never finishes deleting.
func hangingDatabases(t *testing.T) (*networkCluster, []string) {
	t.Helper()
	cluster := newNetworkCluster(t)
	databases := []string{"dba-0", "dbb-0", "dbc-0", "dbd-0", "dbe-0", "dbf-0"}
	cluster.stop()
	for _, instanceID := range databases {
		cluster.machine.Leftover(instanceID)
		cluster.machine.BreakPlugin(instanceID, true)
		cluster.deploy(t, strings.TrimSuffix(instanceID, "-0"), "1", true)
	}
	cluster.deploy(t, "web", "1", false)
	cluster.startAgent(t)
	return cluster, databases
}

// deletes adds up the plugin's delete calls for the instances.
func (cluster *networkCluster) deletes(instanceIDs []string) int {
	total := 0
	for _, instanceID := range instanceIDs {
		total += cluster.machine.Deletes(instanceID)
	}
	return total
}

// TestFailingReleasesAreBoundedAcrossInstances: many waiting starts whose release hangs cost a cycle at most one
// attempt, are not tried again before their pause ends, hold up nothing else, and all start once it works.
func TestFailingReleasesAreBoundedAcrossInstances(t *testing.T) {
	cluster, databases := hangingDatabases(t)
	for range 24 {
		before := cluster.deletes(databases)
		cluster.step(t)
		if attempts := cluster.deletes(databases) - before; attempts > 1 {
			t.Fatalf("%d releases that hang in one cycle", attempts)
		}
	}
	if total := cluster.deletes(databases); total != len(databases) {
		t.Errorf("%d attempts within the first pause, want one per instance", total)
	}
	cluster.until(t, "the unrelated instance runs", func() bool {
		return slices.ContainsFunc(cluster.instances(t), func(instance string) bool {
			instanceID, _, _ := strings.Cut(instance, "=")
			return !slices.Contains(databases, instanceID) && cluster.running(instanceID)
		})
	})
	for _, instanceID := range databases {
		cluster.assertStillPending(t, instanceID)
		cluster.machine.BreakPlugin(instanceID, false)
	}
	cluster.until(t, "every database runs", func() bool {
		cluster.machine.Advance(time.Minute)
		return !slices.ContainsFunc(databases, func(instanceID string) bool { return !cluster.running(instanceID) })
	})
}

// TestFailedProofHasNoPause: a start that waited because containerd did not answer goes on in the first cycle
// with a complete reading, however often it failed.
func TestFailedProofHasNoPause(t *testing.T) {
	cluster := newNetworkCluster(t)
	cluster.stop()
	cluster.machine.Leftover("db-0")
	cluster.machine.Containerd().FailNamespaces(true)
	cluster.deploy(t, "db", "1", true)
	cluster.startAgent(t)
	cluster.steps(t)
	cluster.steps(t)
	cluster.machine.Containerd().FailNamespaces(false)
	cluster.step(t) // the fake clock has not moved: no pause can have ended
	cluster.step(t)
	if !cluster.running("db-0") {
		t.Errorf("db-0 does not run after the reading is complete: %v", cluster.instances(t))
	}
}
