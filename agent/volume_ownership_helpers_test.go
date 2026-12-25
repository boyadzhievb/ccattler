// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/storage"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

const (
	// ownershipFirstInstanceID is the seeded instance, the old instance of a replacement (service "db").
	ownershipFirstInstanceID = volumeGateInstanceID

	// ownershipReplacementInstanceID is the replacement of the seeded instance (service "db").
	ownershipReplacementInstanceID = "gate-2"

	// ownershipOtherConsumerID is a second consumer of the volume (service "web"); it sorts after the seeded instance.
	ownershipOtherConsumerID = "gate-3"

	// ownershipStoppedInstanceID names an instance that has no placement and no container: the old claimant of a record.
	ownershipStoppedInstanceID = "gate-0"

	// ownershipOtherService is the service of ownershipOtherConsumerID and of instances on other nodes.
	ownershipOtherService = "web"

	// ownershipSimulatorMountPath is the host path the simulator storage provider records for the volume.
	ownershipSimulatorMountPath = "/mnt/volumes/" + attachRepairVolumeName
)

// ownershipEventLog is the ordered list of events the fakes of one test record, so a test can assert the
// order of the container stop, the provider detach and the record writes.
type ownershipEventLog struct {
	mutex  sync.Mutex // mutex guards events.
	events []string   // events lists what happened, in order.
}

// add appends one event.
func (eventLog *ownershipEventLog) add(event string) {
	eventLog.mutex.Lock()
	defer eventLog.mutex.Unlock()
	eventLog.events = append(eventLog.events, event)
}

// indexOf returns the position of the first event, -1 when it never happened.
func (eventLog *ownershipEventLog) indexOf(event string) int {
	eventLog.mutex.Lock()
	defer eventLog.mutex.Unlock()
	for index, recorded := range eventLog.events {
		if recorded == event {
			return index
		}
	}
	return -1
}

// ownershipRuntime wraps the counting runtime. A test can make the stop of an instance fail, which leaves its
// container running (a runtime that cannot remove it), and can watch every stop.
type ownershipRuntime struct {
	*volumeGateRuntime                         // volumeGateRuntime counts the starts and stops and runs the workloads.
	events             *ownershipEventLog      // events receives "stop {instance}" at every stop call.
	mutex              sync.Mutex              // mutex guards the fields below.
	stopErrors         map[string]error        // stopErrors makes the stop of an instance fail without stopping it.
	onStop             func(instanceID string) // onStop runs at the start of every stop call; nil means none.
}

// newOwnershipRuntime returns a runtime that records its stops in events.
func newOwnershipRuntime(events *ownershipEventLog) *ownershipRuntime {
	return &ownershipRuntime{volumeGateRuntime: newVolumeGateRuntime(), events: events, stopErrors: make(map[string]error)}
}

// failStopOf makes every stop of the instance fail with stopError; nil switches the failure off.
func (ownedRuntime *ownershipRuntime) failStopOf(instanceID string, stopError error) {
	ownedRuntime.mutex.Lock()
	defer ownedRuntime.mutex.Unlock()
	if stopError == nil {
		delete(ownedRuntime.stopErrors, instanceID)
		return
	}
	ownedRuntime.stopErrors[instanceID] = stopError
}

// setOnStop installs the function that runs at the start of every stop call.
func (ownedRuntime *ownershipRuntime) setOnStop(onStop func(instanceID string)) {
	ownedRuntime.mutex.Lock()
	defer ownedRuntime.mutex.Unlock()
	ownedRuntime.onStop = onStop
}

// Stop records the event, runs the onStop function and either fails, leaving the container running, or stops it.
func (ownedRuntime *ownershipRuntime) Stop(ctx context.Context, instanceID string) error {
	ownedRuntime.events.add("stop " + instanceID)
	ownedRuntime.mutex.Lock()
	onStop, stopError := ownedRuntime.onStop, ownedRuntime.stopErrors[instanceID]
	ownedRuntime.mutex.Unlock()
	if onStop != nil {
		onStop(instanceID)
	}
	if stopError != nil {
		return stopError
	}
	return ownedRuntime.volumeGateRuntime.Stop(ctx, instanceID)
}

// StopWithGracePeriod is the same stop: the simulator has no grace period.
func (ownedRuntime *ownershipRuntime) StopWithGracePeriod(ctx context.Context, instanceID string, _ time.Duration) error {
	return ownedRuntime.Stop(ctx, instanceID)
}

// isRunning reports whether the runtime holds a running container of the instance.
func (ownedRuntime *ownershipRuntime) isRunning(instanceID string) bool {
	runtimeStatus, statusError := ownedRuntime.Status(context.Background(), instanceID)
	return statusError == nil && runtimeStatus.Running
}

// ownershipProvider wraps a storage provider: its attach and detach can fail, and both calls are counted per
// volume and recorded in the event log. Each agent gets its own, as in production.
type ownershipProvider struct {
	storage.StorageProvider                     // StorageProvider serves everything else.
	events                  *ownershipEventLog  // events receives "attach {volume}" and "detach {volume}".
	mutex                   sync.Mutex          // mutex guards the fields below.
	attachError             error               // attachError, when set, is returned by every AttachVolume.
	detachError             error               // detachError, when set, is returned by every DetachVolume.
	attachCalls             map[string]int      // attachCalls counts AttachVolume calls per volume.
	detachCalls             map[string]int      // detachCalls counts DetachVolume calls per volume.
	onDetach                func(volume string) // onDetach runs at the start of every DetachVolume; nil means none.
	isAttachedError         error               // isAttachedError, when set, is returned by every IsAttached (a provider that cannot answer).
}

// newOwnershipProvider wraps underlying.
func newOwnershipProvider(underlying storage.StorageProvider, events *ownershipEventLog) *ownershipProvider {
	return &ownershipProvider{StorageProvider: underlying, events: events,
		attachCalls: make(map[string]int), detachCalls: make(map[string]int)}
}

// failDetach makes every DetachVolume return detachError; nil switches the failure off.
func (ownedProvider *ownershipProvider) failDetach(detachError error) {
	ownedProvider.mutex.Lock()
	defer ownedProvider.mutex.Unlock()
	ownedProvider.detachError = detachError
}

// AttachVolume counts the call and fails when armed.
func (ownedProvider *ownershipProvider) AttachVolume(ctx context.Context, volumeName string, nodeID string) (string, error) {
	ownedProvider.mutex.Lock()
	ownedProvider.attachCalls[volumeName]++
	attachError := ownedProvider.attachError
	ownedProvider.mutex.Unlock()
	ownedProvider.events.add("attach " + volumeName)
	if attachError != nil {
		return "", attachError
	}
	return ownedProvider.StorageProvider.AttachVolume(ctx, volumeName, nodeID)
}

// DetachVolume counts the call and fails when armed; a failed detach leaves the volume attached.
func (ownedProvider *ownershipProvider) DetachVolume(ctx context.Context, volumeName string, nodeID string) error {
	ownedProvider.mutex.Lock()
	ownedProvider.detachCalls[volumeName]++
	detachError, onDetach := ownedProvider.detachError, ownedProvider.onDetach
	ownedProvider.mutex.Unlock()
	ownedProvider.events.add("detach " + volumeName)
	if onDetach != nil {
		onDetach(volumeName)
	}
	if detachError != nil {
		return detachError
	}
	return ownedProvider.StorageProvider.DetachVolume(ctx, volumeName, nodeID)
}

// failIsAttached makes every IsAttached return checkError; nil switches the failure off.
func (ownedProvider *ownershipProvider) failIsAttached(checkError error) {
	ownedProvider.mutex.Lock()
	defer ownedProvider.mutex.Unlock()
	ownedProvider.isAttachedError = checkError
}

// IsAttached fails when armed, else asks the wrapped provider.
func (ownedProvider *ownershipProvider) IsAttached(ctx context.Context, volumeName string) (bool, string, error) {
	ownedProvider.mutex.Lock()
	checkError := ownedProvider.isAttachedError
	ownedProvider.mutex.Unlock()
	if checkError != nil {
		return false, "", checkError
	}
	return ownedProvider.StorageProvider.IsAttached(ctx, volumeName)
}

// detachCount returns how often DetachVolume was called for the volume.
func (ownedProvider *ownershipProvider) detachCount(volumeName string) int {
	ownedProvider.mutex.Lock()
	defer ownedProvider.mutex.Unlock()
	return ownedProvider.detachCalls[volumeName]
}

// isAttachedToNode reports whether the provider still holds the volume attached to nodeID.
func (ownedProvider *ownershipProvider) isAttachedToNode(volumeName string, nodeID string) bool {
	attached, attachedNodeID, _ := ownedProvider.StorageProvider.IsAttached(context.Background(), volumeName)
	return attached && attachedNodeID == nodeID
}

// ownershipNode is one agent process on a shared store: its own logging store view, runtime and provider.
type ownershipNode struct {
	nodeID        string             // nodeID is the node of the agent.
	faultStore    *volumeFaultStore  // faultStore is the agent's view of the shared store; it logs the writes.
	ownedRuntime  *ownershipRuntime  // ownedRuntime is the agent's runtime; its containers survive a restart of the agent.
	ownedProvider *ownershipProvider // ownedProvider is the agent's own provider, as in production.
	nodeAgent     *Agent             // nodeAgent is the agent under test.
	baseDirectory string             // baseDirectory is the local-path root; empty for a simulator provider.
	events        *ownershipEventLog // events is the log the node's fakes write to.
}

// newOwnershipNode returns an agent of nodeID on sharedStore with a local-path provider on a new temporary
// directory (localPath) or with the simulator provider.
func newOwnershipNode(t *testing.T, nodeID string, sharedStore store.StateStore, events *ownershipEventLog, localPath bool) *ownershipNode {
	t.Helper()
	ownedNode := &ownershipNode{nodeID: nodeID, events: events, ownedRuntime: newOwnershipRuntime(events),
		faultStore: &volumeFaultStore{StateStore: sharedStore}}
	if localPath {
		ownedNode.baseDirectory = t.TempDir()
	}
	ownedNode.startAgentProcess(t)
	return ownedNode
}

// startAgentProcess creates the agent and a fresh provider, as a process start does: the provider holds no
// attachment, the runtime keeps its containers.
func (ownedNode *ownershipNode) startAgentProcess(t *testing.T) {
	t.Helper()
	var underlying storage.StorageProvider = storage.NewSimulatorStorageProvider()
	if ownedNode.baseDirectory != "" {
		localProvider, providerError := storage.NewLocalPathStorageProvider(ownedNode.baseDirectory)
		if providerError != nil {
			t.Fatal(providerError)
		}
		underlying = localProvider
	}
	ownedNode.ownedProvider = newOwnershipProvider(underlying, ownedNode.events)
	ownedNode.nodeAgent = New(ownedNode.nodeID, ownedNode.faultStore, ownedNode.ownedRuntime)
	ownedNode.nodeAgent.stopRetryBaseDelay = 0 // cycles run back to back: a failed stop is due again at once
	ownedNode.nodeAgent.SetStorageProvider(ownedNode.ownedProvider)
}

// directory returns the host path the node's local-path provider records for the volume.
func (ownedNode *ownershipNode) directory() string {
	return filepath.Join(ownedNode.baseDirectory, attachRepairVolumeName)
}

// runCycles runs reconciliation cycles of the node's agent.
func (ownedNode *ownershipNode) runCycles(t *testing.T, cycleCount int) {
	t.Helper()
	runVolumeGateCycles(t, ownedNode.nodeAgent, cycleCount)
}

// startInstance runs cycles until the runtime has started the instance, and fails the test when it never does.
func (ownedNode *ownershipNode) startInstance(t *testing.T, instanceID string) {
	t.Helper()
	if !runCyclesUntil(t, ownedNode.nodeAgent, func() bool { return ownedNode.ownedRuntime.startCount(instanceID) > 0 }) {
		t.Fatalf("setup: instance %s was not started on %s", instanceID, ownedNode.nodeID)
	}
}

// ownershipFixture is a shared memory store with the seeded instance gate-1 (service db) placed on node-1,
// declaring the volume "data", which is available.
type ownershipFixture struct {
	memoryStore *store.MemoryStore // memoryStore is the shared store.
	events      *ownershipEventLog // events is the log the fakes write to.
}

// newOwnershipFixture seeds the store.
func newOwnershipFixture(t *testing.T) *ownershipFixture {
	t.Helper()
	memoryStore := store.NewMemoryStore()
	t.Cleanup(func() { _ = memoryStore.Close() })
	seedVolumeGateInstance(t, memoryStore, attachRepairVolumeName)
	return &ownershipFixture{memoryStore: memoryStore, events: &ownershipEventLog{}}
}

// seedOwnershipInstance adds a pending instance of service placed on nodeID. A service not seen before gets
// its image and its declaration of the volume; every service mounts it at /data/data.
func seedOwnershipInstance(t *testing.T, factStore store.StateStore, instanceID string, service string, nodeID string) {
	t.Helper()
	ctx := context.Background()
	if _, putError := factStore.Put(ctx, types.KeyDesiredServiceImage(service), []byte("postgres:16")); putError != nil {
		t.Fatal(putError)
	}
	declarationKey := types.KeyDesiredServiceVolume(service, attachRepairVolumeName)
	if _, getError := factStore.Get(ctx, declarationKey); getError != nil {
		if _, putError := factStore.Put(ctx, declarationKey, []byte("/data/"+attachRepairVolumeName)); putError != nil {
			t.Fatal(putError)
		}
	}
	if writeError := types.WriteInstance(ctx, factStore, types.Instance{ID: instanceID, Service: service, State: types.InstancePending}); writeError != nil {
		t.Fatal(writeError)
	}
	if _, writeError := types.WritePlacement(ctx, factStore, types.Placement{InstanceID: instanceID, NodeID: nodeID}); writeError != nil {
		t.Fatal(writeError)
	}
}

// removePlacementOf removes the placement of an instance from its node: the scheduler's removal that makes
// the instance stale on that node.
func removePlacementOf(t *testing.T, factStore store.StateStore, nodeID string, instanceID string) {
	t.Helper()
	if deleteError := types.DeletePlacement(context.Background(), factStore, nodeID, instanceID); deleteError != nil {
		t.Fatal(deleteError)
	}
}

// placedInfoOf returns the placement an agent of nodeID reads for the instance, as a scan would.
func placedInfoOf(t *testing.T, factStore store.StateStore, nodeID string, instanceID string, service string) placedInstanceInfo {
	t.Helper()
	placementFact, readError := factStore.Get(context.Background(), types.KeyPlacementNodeInstance(nodeID, instanceID))
	if readError != nil {
		t.Fatal(readError)
	}
	return placedInstanceInfo{id: instanceID, service: service, placementRevision: placementFact.Revision}
}

// plantRecordClaimedBy plants the persisted state a crash or an older agent leaves: the volume's record with the
// given state on node-1, naming instanceID (empty: no instance), with hostPath, home node and locality.
func plantRecordClaimedBy(t *testing.T, factStore store.StateStore, state types.VolumeState, nodeID string, instanceID string, hostPath string, locality types.VolumeLocality) {
	t.Helper()
	values := map[string]string{
		types.KeyObservedVolumeState(attachRepairVolumeName):     string(state),
		types.KeyObservedVolumeNode(attachRepairVolumeName):      nodeID,
		types.KeyObservedVolumeMountPath(attachRepairVolumeName): hostPath,
		types.KeyObservedVolumeLocality(attachRepairVolumeName):  string(locality),
	}
	if locality == types.VolumeLocalityNode {
		values[types.KeyObservedVolumeHomeNode(attachRepairVolumeName)] = nodeID
	}
	if instanceID != "" {
		values[types.KeyObservedVolumeInstance(attachRepairVolumeName)] = instanceID
	}
	plantVolumeRecord(t, factStore, values)
}

// isCommitPuttingState reports transactions that put the volume's state to wantState and, when wantInstance is
// not empty, its instance to wantInstance.
func isCommitPuttingState(volumeName string, wantState types.VolumeState, wantInstance string) func([]store.Compare, []store.Op) bool {
	return func(_ []store.Compare, onSuccess []store.Op) bool {
		statePut, instancePut := false, wantInstance == ""
		for _, operation := range onSuccess {
			if operation.Type != store.OpPut {
				continue
			}
			statePut = statePut || (operation.Key == types.KeyObservedVolumeState(volumeName) && string(operation.Value) == string(wantState))
			instancePut = instancePut || (operation.Key == types.KeyObservedVolumeInstance(volumeName) && string(operation.Value) == wantInstance)
		}
		return statePut && instancePut
	}
}

// assertRecordIs fails unless the record has the state, node and instance (empty: absent) and the host path.
func assertRecordIs(t *testing.T, factStore store.StateStore, state types.VolumeState, nodeID string, instanceID string, hostPath string) {
	t.Helper()
	assertRecordValues(t, factStore, map[string]string{
		types.KeyObservedVolumeState(attachRepairVolumeName):     string(state),
		types.KeyObservedVolumeNode(attachRepairVolumeName):      nodeID,
		types.KeyObservedVolumeInstance(attachRepairVolumeName):  instanceID,
		types.KeyObservedVolumeMountPath(attachRepairVolumeName): hostPath,
	})
}

// putsStateAvailable reports whether the volume's write log holds any write that may have saved "available":
// a plain put, or a transaction that committed or ended in an error (its outcome is unknown). A refused
// transaction saved nothing and does not count.
func putsStateAvailable(faultStore *volumeFaultStore, volumeName string) bool {
	for _, write := range faultStore.writesTouchingVolume(volumeName) {
		if write.puts[types.KeyObservedVolumeState(volumeName)] != string(types.VolumeAvailable) {
			continue
		}
		if write.kind == "put" || write.outcome == "committed" || write.outcome == "error" {
			return true
		}
	}
	return false
}

// ensureDirectory creates the directory of a node-local volume, as the first provisioning did.
func ensureDirectory(t *testing.T, directory string) {
	t.Helper()
	if mkdirError := os.MkdirAll(directory, 0750); mkdirError != nil {
		t.Fatal(mkdirError)
	}
}

// reasonNames reports whether the instance's published status reason contains every text.
func reasonNames(factStore store.StateStore, instanceID string, texts ...string) bool {
	reason := readFactValue(context.Background(), factStore, types.KeyObservedInstanceStatusReason(instanceID))
	for _, text := range texts {
		if !strings.Contains(reason, text) {
			return false
		}
	}
	return true
}

// plantRunningContainer starts a container of the instance on the volume's directory directly in the runtime,
// past the agent: what an earlier version, which let two instances share an exclusive volume, left running.
func (ownedNode *ownershipNode) plantRunningContainer(t *testing.T, instanceID string) {
	t.Helper()
	spec := runtime.Spec{ID: instanceID, Image: "postgres:16", VolumeMounts: map[string]string{ownedNode.directory(): attachRepairContainerPath}}
	if startError := ownedNode.ownedRuntime.Start(context.Background(), spec); startError != nil {
		t.Fatal(startError)
	}
}
