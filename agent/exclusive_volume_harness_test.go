// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/scheduler"
	"github.com/boyadzhievb/ccattler/storage"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
	"github.com/boyadzhievb/ccattler/types/volumetest"
)

const (
	// exclusiveService is the service of the exclusive-volume tests; it mounts the volume at exclusiveMountPath.
	exclusiveService = volumeGateServiceName

	// exclusiveMountPath is where every test service mounts the volume, so it names the volume in the intervals.
	exclusiveMountPath = attachRepairContainerPath

	// exclusiveImage and exclusiveNewImage are the images a rollout moves between.
	exclusiveImage    = "postgres:16"
	exclusiveNewImage = "postgres:17"

	// exclusiveBrokenImage is an image whose process exits as soon as it has started.
	exclusiveBrokenImage = "postgres:broken"

	// exclusiveSettleSteps is how many steps (controllers, then agents) a change gets to take effect.
	exclusiveSettleSteps = 12

	// exclusiveControllerLead is how many controller passes run before the agents see a change.
	exclusiveControllerLead = 3
)

// containerInterval is one container that had the volume mounted, from its start to its confirmed end.
type containerInterval struct {
	instanceID string // instanceID is the instance of the container.
	nodeID     string // nodeID is the node it ran on.
	volume     string // volume is the container path it mounted, which names the volume.
	started    int    // started is the logical time of the start.
	ended      int    // ended is the logical time of the confirmed end; 0 while it runs.
}

// describe prints the interval for a failing test.
func (interval *containerInterval) describe() string {
	end := "still running"
	if interval.ended != 0 {
		end = strconv.Itoa(interval.ended)
	}
	return fmt.Sprintf("%s on %s with %s [%d, %s)", interval.instanceID, interval.nodeID, interval.volume, interval.started, end)
}

// overlaps reports whether both containers had the same volume mounted at the same time.
func (interval *containerInterval) overlaps(other *containerInterval) bool {
	return interval.volume == other.volume &&
		(other.ended == 0 || interval.started < other.ended) && (interval.ended == 0 || other.started < interval.ended)
}

// intervalRecorder keeps the intervals of every container of every node, on one logical clock.
type intervalRecorder struct {
	mutex     sync.Mutex           // mutex guards the fields below.
	clock     int                  // clock advances at every recorded start and end.
	intervals []*containerInterval // intervals lists every container, in start order.
}

// recordStart opens one interval per mounted volume: every start the runtime accepted is a container.
func (recorder *intervalRecorder) recordStart(nodeID string, spec runtime.Spec) {
	recorder.mutex.Lock()
	defer recorder.mutex.Unlock()
	recorder.clock++
	for _, containerPath := range spec.VolumeMounts {
		recorder.intervals = append(recorder.intervals,
			&containerInterval{instanceID: spec.ID, nodeID: nodeID, volume: containerPath, started: recorder.clock})
	}
}

// recordEnd closes the open intervals of the instance on the node: the runtime confirmed the end.
func (recorder *intervalRecorder) recordEnd(nodeID string, instanceID string) {
	recorder.mutex.Lock()
	defer recorder.mutex.Unlock()
	recorder.clock++
	for _, interval := range recorder.intervals {
		if interval.ended == 0 && interval.nodeID == nodeID && interval.instanceID == instanceID {
			interval.ended = recorder.clock
		}
	}
}

// snapshot returns a copy of the intervals.
func (recorder *intervalRecorder) snapshot() []containerInterval {
	recorder.mutex.Lock()
	defer recorder.mutex.Unlock()
	copied := make([]containerInterval, 0, len(recorder.intervals))
	for _, interval := range recorder.intervals {
		copied = append(copied, *interval)
	}
	return copied
}

// assertNoOverlap fails once for every pair of containers that had one volume mounted at the same time.
func (recorder *intervalRecorder) assertNoOverlap(t *testing.T) {
	t.Helper()
	intervals := recorder.snapshot()
	for firstIndex := range intervals {
		for secondIndex := firstIndex + 1; secondIndex < len(intervals); secondIndex++ {
			first, second := &intervals[firstIndex], &intervals[secondIndex]
			if first.overlaps(second) {
				t.Errorf("two containers had the volume at the same time: %s and %s", first.describe(), second.describe())
			}
		}
	}
}

// running returns the intervals that are still open.
func (recorder *intervalRecorder) running() []containerInterval {
	var open []containerInterval
	for _, interval := range recorder.snapshot() {
		if interval.ended == 0 {
			open = append(open, interval)
		}
	}
	return open
}

// intervalRuntime is one node's runtime that records every container's start and confirmed end. A test can
// fail a stop, or make it report success while the container stays.
type intervalRuntime struct {
	*ownershipRuntime                            // ownershipRuntime counts calls and can fail a stop.
	nodeID            string                     // nodeID is the node of the runtime.
	recorder          *intervalRecorder          // recorder is shared by all nodes of a test.
	mutex             sync.Mutex                 // mutex guards the fields below.
	falseSuccess      map[string]bool            // falseSuccess lists the instances whose stop returns nil and stops nothing.
	gracePeriods      map[string][]time.Duration // gracePeriods lists the periods of every graceful stop per instance.
	plainStops        map[string]int             // plainStops counts the stops without a grace period per instance.
	failingStarts     int                        // failingStarts is how many of the next starts fail.
	paused            map[string]bool            // paused lists the containers reported as paused.
	mountsError       error                      // mountsError, when set, is what the mount report returns.
	stateUnknown      map[string]bool            // stateUnknown lists the containers whose process state cannot be read.
	shutdownNeeds     map[string]time.Duration   // shutdownNeeds is how long a container takes to end after its stop signal.
	killed            []string                   // killed lists the containers stopped with less time than they need.
	resizeUnsupported bool                       // resizeUnsupported makes a live resize impossible.
}

// newIntervalRuntime returns a runtime of nodeID that records into recorder.
func newIntervalRuntime(nodeID string, recorder *intervalRecorder, events *ownershipEventLog) *intervalRuntime {
	return &intervalRuntime{ownershipRuntime: newOwnershipRuntime(events), nodeID: nodeID, recorder: recorder,
		falseSuccess: make(map[string]bool), gracePeriods: make(map[string][]time.Duration), plainStops: make(map[string]int),
		paused: make(map[string]bool), stateUnknown: make(map[string]bool), shutdownNeeds: make(map[string]time.Duration)}
}

// Start starts the workload and records it; a broken image's process exits at once.
func (recording *intervalRuntime) Start(ctx context.Context, spec runtime.Spec) error {
	recording.mutex.Lock()
	failing := recording.failingStarts > 0
	recording.failingStarts--
	recording.mutex.Unlock()
	if failing {
		return &runtime.StartError{ID: spec.ID, Reason: "injected start failure"}
	}
	if startError := recording.ownershipRuntime.Start(ctx, spec); startError != nil {
		return startError
	}
	recording.recorder.recordStart(recording.nodeID, spec)
	if spec.Image == exclusiveBrokenImage {
		recording.exit(spec.ID)
	}
	return nil
}

// PullImage records the pull in the event log, then pulls.
func (recording *intervalRuntime) PullImage(ctx context.Context, imageReference string, credentials string) error {
	pullError := recording.SimulatorRuntime.PullImage(ctx, imageReference, credentials)
	recording.events.add("pull " + imageReference)
	return pullError
}

// failNextStarts makes the next starts fail.
func (recording *intervalRuntime) failNextStarts(count int) {
	recording.mutex.Lock()
	defer recording.mutex.Unlock()
	recording.failingStarts = count
}

// exit ends the instance's process by itself, which frees the volume.
func (recording *intervalRuntime) exit(instanceID string) {
	recording.KillWorkload(instanceID, 1, "exited")
	recording.recorder.recordEnd(recording.nodeID, instanceID)
}

// setFalseSuccess makes the stop of the instance report success without stopping it.
func (recording *intervalRuntime) setFalseSuccess(instanceID string, enabled bool) {
	recording.mutex.Lock()
	defer recording.mutex.Unlock()
	recording.falseSuccess[instanceID] = enabled
}

// Stop is a stop without a grace period.
func (recording *intervalRuntime) Stop(ctx context.Context, instanceID string) error {
	recording.mutex.Lock()
	recording.plainStops[instanceID]++
	if recording.shutdownNeeds[instanceID] > 0 {
		recording.killed = append(recording.killed, instanceID)
	}
	recording.mutex.Unlock()
	return recording.stopRecorded(ctx, instanceID)
}

// StopWithGracePeriod records the period, then stops.
func (recording *intervalRuntime) StopWithGracePeriod(ctx context.Context, instanceID string, gracePeriod time.Duration) error {
	recording.mutex.Lock()
	recording.gracePeriods[instanceID] = append(recording.gracePeriods[instanceID], gracePeriod)
	need := recording.shutdownNeeds[instanceID]
	if need > gracePeriod {
		recording.killed, need = append(recording.killed, instanceID), gracePeriod
	}
	recording.mutex.Unlock()
	select { // the container ends by itself after the time it needs
	case <-time.After(need):
	case <-ctx.Done():
		return ctx.Err()
	}
	return recording.stopRecorded(ctx, instanceID)
}

// stopRecorded stops the workload and records its end only when the stop really removed it.
func (recording *intervalRuntime) stopRecorded(ctx context.Context, instanceID string) error {
	recording.mutex.Lock()
	falseSuccess := recording.falseSuccess[instanceID]
	recording.mutex.Unlock()
	if falseSuccess {
		return nil
	}
	if stopError := recording.ownershipRuntime.Stop(ctx, instanceID); stopError != nil {
		return stopError
	}
	recording.recorder.recordEnd(recording.nodeID, instanceID)
	return nil
}

// stopsOf returns the grace periods of the graceful stops and the number of plain stops of the instance.
func (recording *intervalRuntime) stopsOf(instanceID string) ([]time.Duration, int) {
	recording.mutex.Lock()
	defer recording.mutex.Unlock()
	return recording.gracePeriods[instanceID], recording.plainStops[instanceID]
}

// exclusiveNode is one agent and its runtime.
type exclusiveNode struct {
	runtime   *intervalRuntime // runtime keeps the node's containers.
	nodeAgent *Agent           // nodeAgent is the agent under test.
	down      bool             // down means the agent runs no cycles and sends no heartbeat.
}

// exclusiveCluster runs the real controllers and agents on one memory store, one step at a time.
type exclusiveCluster struct {
	store         *store.MemoryStore        // store is the shared fact store.
	recorder      *intervalRecorder         // recorder has every container of every node.
	events        *ownershipEventLog        // events lists stops and provider calls in order.
	nodes         map[string]*exclusiveNode // nodes maps node IDs to their agent.
	nodeIDs       []string                  // nodeIDs lists the nodes in the order their agents run.
	controllers   []controllers.Controller  // controllers are run once per step, in order.
	rollout       *controllers.RolloutController
	clockOffset   time.Duration // clockOffset moves the clock of the controllers forward.
	nodeDirectory string        // nodeDirectory is the local-path root; empty for the simulator provider.
}

// newExclusiveCluster returns a cluster of the nodes with the service's volume declared and available. With
// localPath the volume is node-local, else a network-backed exclusive one (the simulator provider).
func newExclusiveCluster(t *testing.T, localPath bool, nodeIDs ...string) *exclusiveCluster {
	t.Helper()
	cluster := &exclusiveCluster{store: store.NewMemoryStore(), recorder: &intervalRecorder{}, events: &ownershipEventLog{},
		nodes: make(map[string]*exclusiveNode), nodeIDs: nodeIDs}
	t.Cleanup(func() { _ = cluster.store.Close() })
	if localPath {
		cluster.nodeDirectory = t.TempDir()
	}
	cluster.buildControllers()
	cluster.seedService(t)
	for _, nodeID := range nodeIDs {
		cluster.addNode(t, nodeID)
	}
	return cluster
}

// buildControllers creates the controllers with no drain or placement delay and a clock the test can move.
func (cluster *exclusiveCluster) buildControllers() {
	now := func() time.Time { return time.Now().Add(cluster.clockOffset) }
	placement := scheduler.NewScheduler()
	placement.SetPlacementGracePeriod(0)
	failure := controllers.NewFailureController()
	failure.DrainGracePeriod = 0
	failure.NowFunc = now
	nodeFailure := controllers.NewNodeFailureController()
	nodeFailure.Now = now
	cluster.rollout = controllers.NewRolloutController()
	cluster.rollout.Now = now
	cluster.controllers = []controllers.Controller{nodeFailure, controllers.NewInstanceController(), placement, failure,
		cluster.rollout, controllers.NewStorageController(cluster.store)}
}

// seedService stores the one-instance service with its volume.
func (cluster *exclusiveCluster) seedService(t *testing.T) {
	t.Helper()
	cluster.put(t, types.KeyDesiredServiceImage(exclusiveService), exclusiveImage)
	cluster.put(t, types.KeyDesiredServiceVolume(exclusiveService, attachRepairVolumeName), exclusiveMountPath)
	cluster.put(t, types.KeyDesiredServiceUpdateMinHealthyTime(exclusiveService), "0s")
	cluster.put(t, types.KeyEffectiveServiceInstances(exclusiveService), "1")
	if writeError := types.WriteDesiredVolume(context.Background(), cluster.store, attachRepairVolumeName, "1Gi", true); writeError != nil {
		t.Fatal(writeError)
	}
	if writeError := volumetest.WriteObservedVolume(context.Background(), cluster.store,
		types.Volume{Name: attachRepairVolumeName, Size: "1Gi", State: types.VolumeAvailable}); writeError != nil {
		t.Fatal(writeError)
	}
}

// addNode registers an alive node and creates its agent with its own provider.
func (cluster *exclusiveCluster) addNode(t *testing.T, nodeID string) {
	t.Helper()
	if writeError := types.WriteNode(context.Background(), cluster.store, types.Node{ID: nodeID, State: types.NodeAlive,
		CapacityCPU: 4000, CapacityMemory: 8192, AvailableCPU: 4000, AvailableMemory: 8192}); writeError != nil {
		t.Fatal(writeError)
	}
	node := &exclusiveNode{runtime: newIntervalRuntime(nodeID, cluster.recorder, cluster.events)}
	node.nodeAgent = New(nodeID, cluster.store, node.runtime)
	node.nodeAgent.stopRetryBaseDelay = 0 // the harness runs cycles back to back: a failed stop is due again at once
	var provider storage.StorageProvider = storage.NewSimulatorStorageProvider()
	if cluster.nodeDirectory != "" {
		localProvider, providerError := storage.NewLocalPathStorageProvider(cluster.nodeDirectory)
		if providerError != nil {
			t.Fatal(providerError)
		}
		provider = localProvider
	}
	node.nodeAgent.SetStorageProvider(provider)
	cluster.nodes[nodeID] = node
}

// put writes one fact.
func (cluster *exclusiveCluster) put(t *testing.T, key string, value string) {
	t.Helper()
	if _, putError := cluster.store.Put(context.Background(), key, []byte(value)); putError != nil {
		t.Fatal(putError)
	}
}

// value returns the fact's value, "" when it does not exist.
func (cluster *exclusiveCluster) value(key string) string {
	return readFactValue(context.Background(), cluster.store, key)
}

// reconcileControllers sends the heartbeat of every node that is up, then runs every controller once.
func (cluster *exclusiveCluster) reconcileControllers(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	for _, nodeID := range cluster.nodeIDs {
		if !cluster.nodes[nodeID].down {
			cluster.put(t, types.KeyLeaseNode(nodeID), strconv.FormatInt(time.Now().Add(cluster.clockOffset).UnixMilli(), 10))
		}
	}
	for _, controller := range cluster.controllers {
		facts, scanError := cluster.store.Scan(ctx, "")
		if scanError != nil {
			t.Fatal(scanError)
		}
		changes, reconcileError := controller.Reconcile(ctx, facts)
		if reconcileError != nil {
			t.Fatalf("%s controller: %v", controller.Name(), reconcileError)
		}
		cluster.apply(t, changes)
	}
}

// apply writes a controller's changes.
func (cluster *exclusiveCluster) apply(t *testing.T, changes []controllers.Change) {
	t.Helper()
	for _, change := range changes {
		if change.Type != store.OpDelete {
			cluster.put(t, change.Key, string(change.Value))
			continue
		}
		if deleteError := cluster.store.Delete(context.Background(), change.Key); deleteError != nil && !errors.Is(deleteError, store.ErrKeyNotFound) {
			t.Fatal(deleteError)
		}
	}
}

// step runs the controllers once, then one cycle of every agent that is up.
func (cluster *exclusiveCluster) step(t *testing.T) {
	t.Helper()
	cluster.reconcileControllers(t)
	for _, nodeID := range cluster.nodeIDs {
		if !cluster.nodes[nodeID].down {
			runVolumeGateCycles(t, cluster.nodes[nodeID].nodeAgent, 1)
		}
	}
}

// outpaceAgents runs the controllers several times before an agent acts, as they do on a cluster, where a
// reconciliation takes milliseconds and an agent cycle seconds.
func (cluster *exclusiveCluster) outpaceAgents(t *testing.T) {
	t.Helper()
	for passIndex := 0; passIndex < exclusiveControllerLead; passIndex++ {
		cluster.reconcileControllers(t)
	}
}

// settle runs exclusiveSettleSteps steps.
func (cluster *exclusiveCluster) settle(t *testing.T) {
	t.Helper()
	for stepIndex := 0; stepIndex < exclusiveSettleSteps; stepIndex++ {
		cluster.step(t)
	}
}

// startFirstInstance settles and returns the one running instance and its node.
func (cluster *exclusiveCluster) startFirstInstance(t *testing.T) (string, *exclusiveNode) {
	t.Helper()
	cluster.settle(t)
	open := cluster.recorder.running()
	if len(open) != 1 {
		t.Fatalf("setup: %d containers run with the volume, want 1", len(open))
	}
	return open[0].instanceID, cluster.nodes[open[0].nodeID]
}

// assertOneRunsWithImage fails unless exactly one container has the volume and its instance runs image.
func (cluster *exclusiveCluster) assertOneRunsWithImage(t *testing.T, image string) {
	t.Helper()
	open := cluster.recorder.running()
	if len(open) != 1 {
		descriptions := make([]string, 0, len(open))
		for _, interval := range open {
			descriptions = append(descriptions, interval.describe())
		}
		t.Errorf("at the end %d containers run with the volume, want 1: %s", len(open), strings.Join(descriptions, "; "))
		return
	}
	if got := cluster.value(types.KeyObservedInstanceImage(open[0].instanceID)); got != image {
		t.Errorf("at the end %s runs image %q, want %q", open[0].instanceID, got, image)
	}
}

// pause makes the runtime report the container as not running and not exited, as for a paused one.
func (recording *intervalRuntime) pause(instanceID string) {
	recording.mutex.Lock()
	defer recording.mutex.Unlock()
	recording.paused[instanceID] = true
}

// setMountsError makes the mount report fail, or work again with nil.
func (recording *intervalRuntime) setMountsError(mountsError error) {
	recording.mutex.Lock()
	defer recording.mutex.Unlock()
	recording.mountsError = mountsError
}

// Status reports a paused container as not running.
func (recording *intervalRuntime) Status(ctx context.Context, instanceID string) (runtime.Status, error) {
	status, statusError := recording.SimulatorRuntime.Status(ctx, instanceID)
	recording.mutex.Lock()
	defer recording.mutex.Unlock()
	if recording.paused[instanceID] {
		status.Running = false
	}
	if recording.stateUnknown[instanceID] {
		status.Running, status.StateUnknown = false, true
	}
	return status, statusError
}

// List reports the unreadable states as Status does.
func (recording *intervalRuntime) List(ctx context.Context) ([]runtime.Status, error) {
	statuses, listError := recording.SimulatorRuntime.List(ctx)
	recording.mutex.Lock()
	defer recording.mutex.Unlock()
	for index := range statuses {
		if recording.stateUnknown[statuses[index].ID] {
			statuses[index].Running, statuses[index].StateUnknown = false, true
		}
	}
	return statuses, listError
}

// setStateUnknown makes the process state of the container unreadable.
func (recording *intervalRuntime) setStateUnknown(instanceID string) {
	recording.mutex.Lock()
	defer recording.mutex.Unlock()
	recording.stateUnknown[instanceID] = true
}

// ContainerMounts reports the injected error, or the simulator's mounts with paused containers alive.
func (recording *intervalRuntime) ContainerMounts(ctx context.Context) ([]runtime.ContainerMounts, error) {
	reports, reportError := recording.SimulatorRuntime.ContainerMounts(ctx)
	recording.mutex.Lock()
	defer recording.mutex.Unlock()
	if recording.mountsError != nil {
		return nil, recording.mountsError
	}
	for index := range reports {
		if recording.paused[reports[index].InstanceID] {
			reports[index].ProcessGone = false
		}
	}
	return reports, reportError
}

// place adds a pending instance of the service and places it on the node, without the controllers.
func (cluster *exclusiveCluster) place(t *testing.T, instanceID string, service string) {
	t.Helper()
	seedOwnershipInstance(t, cluster.store, instanceID, service, volumeGateNodeID)
}

// cycles runs cycles of the first node's agent only.
func (cluster *exclusiveCluster) cycles(t *testing.T) *exclusiveNode {
	t.Helper()
	node := cluster.nodes[volumeGateNodeID]
	runVolumeGateCycles(t, node.nodeAgent, releaseCycleCount)
	return node
}

// hostPath is the volume's directory on a node with a node-local provider.
func (cluster *exclusiveCluster) hostPath() string {
	return filepath.Join(cluster.nodeDirectory, attachRepairVolumeName)
}

// assertNeverStarted fails when the runtime was asked to start the instance, and unless its status reason
// names every text.
func (cluster *exclusiveCluster) assertNeverStarted(t *testing.T, instanceID string, reasonTexts ...string) {
	t.Helper()
	if starts := cluster.nodes[volumeGateNodeID].runtime.startCount(instanceID); starts != 0 {
		t.Errorf("instance %s was started %d times while another container had the volume", instanceID, starts)
	}
	if !reasonNames(cluster.store, instanceID, reasonTexts...) {
		t.Errorf("the reason of %s is %q, want it to name %v", instanceID,
			cluster.value(types.KeyObservedInstanceStatusReason(instanceID)), reasonTexts)
	}
}

// startContainerDirectly starts a container with the volume in the node's runtime, as one that is there
// without the agent having started it now.
func (node *exclusiveNode) startContainerDirectly(t *testing.T, instanceID string, hostPath string) {
	t.Helper()
	spec := runtime.Spec{ID: instanceID, Image: exclusiveImage, VolumeMounts: map[string]string{hostPath: exclusiveMountPath}}
	if startError := node.runtime.Start(context.Background(), spec); startError != nil {
		t.Fatal(startError)
	}
}

// Resize refuses a live resize when resizeUnsupported is set, so that the agent stops the container instead.
func (recording *intervalRuntime) Resize(ctx context.Context, instanceID string, cpuMillicores int64, memoryBytes int64) error {
	recording.mutex.Lock()
	unsupported := recording.resizeUnsupported
	recording.mutex.Unlock()
	if unsupported {
		return runtime.ErrResizeUnsupported
	}
	return recording.SimulatorRuntime.Resize(ctx, instanceID, cpuMillicores, memoryBytes)
}

// restartAgent replaces the node's agent by a new process: the runtime and its containers stay.
func (cluster *exclusiveCluster) restartAgent(t *testing.T, nodeID string) *exclusiveNode {
	t.Helper()
	node := cluster.nodes[nodeID]
	provider := node.nodeAgent.storageProvider
	if cluster.nodeDirectory != "" {
		localProvider, providerError := storage.NewLocalPathStorageProvider(cluster.nodeDirectory)
		if providerError != nil {
			t.Fatal(providerError)
		}
		provider = localProvider
	}
	node.nodeAgent = New(nodeID, cluster.store, node.runtime)
	node.nodeAgent.stopRetryBaseDelay = 0 // the harness runs cycles back to back: a failed stop is due again at once
	node.nodeAgent.SetStorageProvider(provider)
	return node
}
