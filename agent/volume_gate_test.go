// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/storage"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
	"github.com/boyadzhievb/ccattler/types/volumetest"
)

const (
	// volumeGateCycleCount is how many reconciliation cycles the gate tests run to show a refusal is stable.
	volumeGateCycleCount = 10

	// volumeGateNodeID is the node the gate tests place their instances on.
	volumeGateNodeID = "node-1"

	// volumeGateServiceName is the service of the instances the gate tests place.
	volumeGateServiceName = "db"

	// volumeGateInstanceID is the instance the gate tests place.
	volumeGateInstanceID = "gate-1"

	// volumeGateFlagStorageBackend and volumeGateFlagStorageDirectory are the flags a no-backend reason names.
	volumeGateFlagStorageBackend   = "--storage-backend"
	volumeGateFlagStorageDirectory = "--storage-dir"
)

// volumeGateRuntime wraps the simulator and counts Start and Stop calls per
// instance ID. It keeps every started spec, so a test can assert both that the
// runtime was never asked to start a refused instance and what a start mounted.
type volumeGateRuntime struct {
	*runtime.SimulatorRuntime                           // SimulatorRuntime runs the workloads.
	mutex                     sync.Mutex                // mutex guards the fields below.
	startedSpecs              map[string][]runtime.Spec // startedSpecs lists the spec of every Start call per instance ID.
	stopCounts                map[string]int            // stopCounts counts Stop and StopWithGracePeriod calls per instance ID.
}

// newVolumeGateRuntime returns a counting wrapper around a new simulator.
func newVolumeGateRuntime() *volumeGateRuntime {
	return &volumeGateRuntime{
		SimulatorRuntime: runtime.NewSimulatorRuntime(),
		startedSpecs:     make(map[string][]runtime.Spec),
		stopCounts:       make(map[string]int),
	}
}

// Start records the spec, then starts the workload.
func (gateRuntime *volumeGateRuntime) Start(ctx context.Context, spec runtime.Spec) error {
	gateRuntime.mutex.Lock()
	gateRuntime.startedSpecs[spec.ID] = append(gateRuntime.startedSpecs[spec.ID], spec)
	gateRuntime.mutex.Unlock()
	return gateRuntime.SimulatorRuntime.Start(ctx, spec)
}

// Stop counts the call, then stops the workload.
func (gateRuntime *volumeGateRuntime) Stop(ctx context.Context, instanceID string) error {
	gateRuntime.mutex.Lock()
	gateRuntime.stopCounts[instanceID]++
	gateRuntime.mutex.Unlock()
	return gateRuntime.SimulatorRuntime.Stop(ctx, instanceID)
}

// StopWithGracePeriod counts the call, then stops the workload.
func (gateRuntime *volumeGateRuntime) StopWithGracePeriod(ctx context.Context, instanceID string, _ time.Duration) error {
	return gateRuntime.Stop(ctx, instanceID)
}

// startCount returns how often the runtime was asked to start instanceID.
func (gateRuntime *volumeGateRuntime) startCount(instanceID string) int {
	gateRuntime.mutex.Lock()
	defer gateRuntime.mutex.Unlock()
	return len(gateRuntime.startedSpecs[instanceID])
}

// stopCount returns how often the runtime was asked to stop instanceID.
func (gateRuntime *volumeGateRuntime) stopCount(instanceID string) int {
	gateRuntime.mutex.Lock()
	defer gateRuntime.mutex.Unlock()
	return gateRuntime.stopCounts[instanceID]
}

// lastStartedVolumeMounts returns the VolumeMounts of the last spec started for instanceID.
func (gateRuntime *volumeGateRuntime) lastStartedVolumeMounts(instanceID string) map[string]string {
	gateRuntime.mutex.Lock()
	defer gateRuntime.mutex.Unlock()
	startedSpecs := gateRuntime.startedSpecs[instanceID]
	if len(startedSpecs) == 0 {
		return nil
	}
	return startedSpecs[len(startedSpecs)-1].VolumeMounts
}

// volumeFaultStore fails or hides chosen reads and counts the writes of one
// key, as a store blip during a reconcile would. The faults can be switched off.
type volumeFaultStore struct {
	store.StateStore            // StateStore serves every other call.
	mutex            sync.Mutex // mutex guards the fields below.
	failedScanPrefix string     // failedScanPrefix makes every Scan under it fail; empty means none.
	failedGetKey     string     // failedGetKey makes every Get of it fail; empty means none.
	hiddenGetKey     string     // hiddenGetKey makes every Get of it report the key as missing; empty means none.
	countedWriteKey  string     // countedWriteKey is the key whose put operations are counted.
	countedWrites    int        // countedWrites counts the put operations on countedWriteKey.
	stopBeforeWrite  string     // stopBeforeWrite is a state key; once, just before the first transaction that puts it, "stopped" is stored there (another component's stop).

	failedReadPrefix  string                                                     // failedReadPrefix makes every Get, Scan and one-revision scan under it fail; empty means none (M320).
	beforeTransaction func(compares []store.Compare, onSuccess []store.Op) error // beforeTransaction runs, without the lock, before every Transaction; a non-nil error is returned as the transaction's error (M320: faults, barriers, concurrent writers).
	writeLog          []loggedStoreWrite                                         // writeLog lists every Put, Delete and Transaction attempt in order (M320).
	oneRevisionScans  []string                                                   // oneRevisionScans lists every prefix passed to ScanPrefixesAtOneRevision (M320).
}

// loggedStoreWrite is one write the volumeFaultStore saw: its kind and the keys it touched.
type loggedStoreWrite struct {
	kind             string            // kind is "put", "delete" or "transaction".
	keys             []string          // keys are the keys written (the success operations of a transaction).
	compareKeys      []string          // compareKeys are the keys a transaction compared.
	outcome          string            // outcome of a transaction: "committed", "refused" or "error"; empty for other writes and before it ran.
	compareRevisions map[string]int64  // compareRevisions maps every compared key of a transaction to the revision it expected (M326 8.2).
	puts             map[string]string // puts maps every put key of the write to its value (M326), so a test can tell what a write saved.
}

// failsRead reports whether a read of key (or prefix) is armed to fail.
func (faultStore *volumeFaultStore) failsRead(keyOrPrefix string) bool {
	faultStore.mutex.Lock()
	defer faultStore.mutex.Unlock()
	return faultStore.failedReadPrefix != "" && strings.HasPrefix(keyOrPrefix, faultStore.failedReadPrefix)
}

// failReadsUnder makes every read under prefix fail; an empty prefix switches it off.
func (faultStore *volumeFaultStore) failReadsUnder(prefix string) {
	faultStore.mutex.Lock()
	defer faultStore.mutex.Unlock()
	faultStore.failedReadPrefix = prefix
}

// setBeforeTransaction installs the hook that runs before each Transaction.
func (faultStore *volumeFaultStore) setBeforeTransaction(hook func(compares []store.Compare, onSuccess []store.Op) error) {
	faultStore.mutex.Lock()
	defer faultStore.mutex.Unlock()
	faultStore.beforeTransaction = hook
}

// logWrite appends one write to the log and returns its index.
func (faultStore *volumeFaultStore) logWrite(entry loggedStoreWrite) int {
	faultStore.mutex.Lock()
	defer faultStore.mutex.Unlock()
	faultStore.writeLog = append(faultStore.writeLog, entry)
	return len(faultStore.writeLog) - 1
}

// recordOutcome sets the outcome of the logged transaction at index; a log reset in between drops it.
func (faultStore *volumeFaultStore) recordOutcome(index int, outcome string) {
	faultStore.mutex.Lock()
	defer faultStore.mutex.Unlock()
	if index < len(faultStore.writeLog) {
		faultStore.writeLog[index].outcome = outcome
	}
}

// resetWriteLog empties the write log and the one-revision scan log.
func (faultStore *volumeFaultStore) resetWriteLog() {
	faultStore.mutex.Lock()
	defer faultStore.mutex.Unlock()
	faultStore.writeLog, faultStore.oneRevisionScans = nil, nil
}

// writesTouchingVolume returns the logged writes that touch a key of the volume's record.
func (faultStore *volumeFaultStore) writesTouchingVolume(volumeName string) []loggedStoreWrite {
	faultStore.mutex.Lock()
	defer faultStore.mutex.Unlock()
	rootKey := types.KeyObservedVolume(volumeName)
	var touching []loggedStoreWrite
	for _, entry := range faultStore.writeLog {
		for _, key := range entry.keys {
			if key == rootKey || strings.HasPrefix(key, rootKey+"/") {
				touching = append(touching, entry)
				break
			}
		}
	}
	return touching
}

// recordScanCount returns how many one-revision scans read the volume's record since the log was reset.
func (faultStore *volumeFaultStore) recordScanCount(volumeName string) int {
	faultStore.mutex.Lock()
	defer faultStore.mutex.Unlock()
	scanCount := 0
	for _, prefix := range faultStore.oneRevisionScans {
		if strings.HasPrefix(prefix, types.KeyObservedVolume(volumeName)) {
			scanCount++
		}
	}
	return scanCount
}

// allRecordsScanCount returns how many one-revision scans read the whole observed/volume/ prefix since the log
// was reset (M326: the teardown and the sweep read every volume record at once).
func (faultStore *volumeFaultStore) allRecordsScanCount() int {
	faultStore.mutex.Lock()
	defer faultStore.mutex.Unlock()
	scanCount := 0
	for _, prefix := range faultStore.oneRevisionScans {
		if prefix == types.ScanObservedVolumes {
			scanCount++
		}
	}
	return scanCount
}

// Delete logs the delete, then removes the key.
func (faultStore *volumeFaultStore) Delete(ctx context.Context, key string) error {
	faultStore.logWrite(loggedStoreWrite{kind: "delete", keys: []string{key}})
	return faultStore.StateStore.Delete(ctx, key)
}

// ScanPrefixesAtOneRevision fails reads under failedReadPrefix and logs the prefixes it reads.
func (faultStore *volumeFaultStore) ScanPrefixesAtOneRevision(ctx context.Context, prefixes []string) (*store.ScanResult, error) {
	faultStore.mutex.Lock()
	faultStore.oneRevisionScans = append(faultStore.oneRevisionScans, prefixes...)
	faultStore.mutex.Unlock()
	for _, prefix := range prefixes {
		if faultStore.failsRead(prefix) {
			return nil, errors.New("store unavailable")
		}
	}
	return faultStore.StateStore.ScanPrefixesAtOneRevision(ctx, prefixes)
}

// resetWriteCount sets the count of countedWriteKey puts back to zero.
func (faultStore *volumeFaultStore) resetWriteCount() {
	faultStore.mutex.Lock()
	defer faultStore.mutex.Unlock()
	faultStore.countedWrites = 0
}

// Put logs the write, then stores the value.
func (faultStore *volumeFaultStore) Put(ctx context.Context, key string, value []byte) (int64, error) {
	faultStore.logWrite(loggedStoreWrite{kind: "put", keys: []string{key}, puts: map[string]string{key: string(value)}})
	return faultStore.StateStore.Put(ctx, key, value)
}

// setFaults sets the read faults; empty values switch a fault off.
func (faultStore *volumeFaultStore) setFaults(failedScanPrefix string, failedGetKey string, hiddenGetKey string) {
	faultStore.mutex.Lock()
	defer faultStore.mutex.Unlock()
	faultStore.failedScanPrefix, faultStore.failedGetKey, faultStore.hiddenGetKey = failedScanPrefix, failedGetKey, hiddenGetKey
}

// writeCount returns how often countedWriteKey was put.
func (faultStore *volumeFaultStore) writeCount() int {
	faultStore.mutex.Lock()
	defer faultStore.mutex.Unlock()
	return faultStore.countedWrites
}

// Scan fails scans under failedScanPrefix.
func (faultStore *volumeFaultStore) Scan(ctx context.Context, prefix string) ([]store.Fact, error) {
	faultStore.mutex.Lock()
	failed := faultStore.failedScanPrefix != "" && strings.HasPrefix(prefix, faultStore.failedScanPrefix)
	faultStore.mutex.Unlock()
	if failed || faultStore.failsRead(prefix) {
		return nil, errors.New("store unavailable")
	}
	return faultStore.StateStore.Scan(ctx, prefix)
}

// Get fails reads of failedGetKey and reports hiddenGetKey as missing.
func (faultStore *volumeFaultStore) Get(ctx context.Context, key string) (*store.Fact, error) {
	faultStore.mutex.Lock()
	failed := faultStore.failedGetKey != "" && key == faultStore.failedGetKey
	hidden := faultStore.hiddenGetKey != "" && key == faultStore.hiddenGetKey
	faultStore.mutex.Unlock()
	if failed || faultStore.failsRead(key) {
		return nil, errors.New("store unavailable")
	}
	if hidden {
		return nil, store.ErrKeyNotFound
	}
	return faultStore.StateStore.Get(ctx, key)
}

// Transaction logs the attempt, runs the beforeTransaction hook (its error is
// the transaction's error), counts the put operations on countedWriteKey,
// stores the concurrent stop once when armed, then runs the transaction.
func (faultStore *volumeFaultStore) Transaction(ctx context.Context, compares []store.Compare, onSuccess []store.Op, onFailure []store.Op) (bool, error) {
	entry := loggedStoreWrite{kind: "transaction", puts: make(map[string]string)}
	for _, operation := range onSuccess {
		entry.keys = append(entry.keys, operation.Key)
		if operation.Type == store.OpPut {
			entry.puts[operation.Key] = string(operation.Value)
		}
	}
	entry.compareRevisions = make(map[string]int64, len(compares))
	for _, compare := range compares {
		entry.compareKeys = append(entry.compareKeys, compare.Key)
		entry.compareRevisions[compare.Key] = compare.Revision
	}
	logIndex := faultStore.logWrite(entry)
	faultStore.mutex.Lock()
	hook := faultStore.beforeTransaction
	faultStore.mutex.Unlock()
	if hook != nil {
		if hookError := hook(compares, onSuccess); hookError != nil {
			faultStore.recordOutcome(logIndex, "error")
			return false, hookError
		}
	}
	faultStore.mutex.Lock()
	injectStop := false
	for _, operation := range onSuccess {
		if operation.Type == store.OpPut && operation.Key == faultStore.countedWriteKey {
			faultStore.countedWrites++
		}
		if operation.Type == store.OpPut && faultStore.stopBeforeWrite != "" && operation.Key == faultStore.stopBeforeWrite {
			injectStop = true
		}
	}
	stopKey := faultStore.stopBeforeWrite
	if injectStop {
		faultStore.stopBeforeWrite = ""
	}
	faultStore.mutex.Unlock()
	if injectStop {
		_, _ = faultStore.Put(ctx, stopKey, []byte(types.InstanceStopped))
	}
	committed, transactionError := faultStore.StateStore.Transaction(ctx, compares, onSuccess, onFailure)
	switch {
	case transactionError != nil:
		faultStore.recordOutcome(logIndex, "error")
	case committed:
		faultStore.recordOutcome(logIndex, "committed")
	default:
		faultStore.recordOutcome(logIndex, "refused")
	}
	return committed, transactionError
}

// captureVolumeGateLog redirects the default logger into a buffer until the test ends.
func captureVolumeGateLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logBuffer bytes.Buffer
	previousLogger := logging.Default()
	logging.SetDefault(logging.New(&logBuffer, logging.LevelDebug, logging.FormatHuman))
	t.Cleanup(func() { logging.SetDefault(previousLogger) })
	return &logBuffer
}

// countWarningsNaming counts the warning lines of logOutput that contain every given text.
func countWarningsNaming(logOutput string, requiredTexts ...string) int {
	warningCount := 0
	for _, logLine := range strings.Split(logOutput, "\n") {
		if !strings.Contains(logLine, "WARN") {
			continue
		}
		namesAll := true
		for _, requiredText := range requiredTexts {
			namesAll = namesAll && strings.Contains(logLine, requiredText)
		}
		if namesAll {
			warningCount++
		}
	}
	return warningCount
}

// seedVolumeGateInstance writes a pending instance of volumeGateServiceName
// placed on this node, whose service declares the given volumes (each mounted
// at /data/<name>) that are available in the store.
func seedVolumeGateInstance(t *testing.T, factStore store.StateStore, volumeNames ...string) {
	t.Helper()
	ctx := context.Background()
	if _, putError := factStore.Put(ctx, types.KeyDesiredServiceImage(volumeGateServiceName), []byte("postgres:16")); putError != nil {
		t.Fatal(putError)
	}
	for _, volumeName := range volumeNames {
		if _, putError := factStore.Put(ctx, types.KeyDesiredServiceVolume(volumeGateServiceName, volumeName), []byte("/data/"+volumeName)); putError != nil {
			t.Fatal(putError)
		}
		if writeError := volumetest.WriteObservedVolume(ctx, factStore, types.Volume{Name: volumeName, Size: "1Gi", State: types.VolumeAvailable}); writeError != nil {
			t.Fatal(writeError)
		}
	}
	if writeError := types.WriteInstance(ctx, factStore, types.Instance{ID: volumeGateInstanceID, Service: volumeGateServiceName, State: types.InstancePending}); writeError != nil {
		t.Fatal(writeError)
	}
	if _, writeError := types.WritePlacement(ctx, factStore, types.Placement{InstanceID: volumeGateInstanceID, NodeID: volumeGateNodeID}); writeError != nil {
		t.Fatal(writeError)
	}
}

// newVolumeGateAgent returns an agent on this node with, or without, a simulator storage backend.
func newVolumeGateAgent(factStore store.StateStore, runtimeAdapter runtime.Runtime, withStorageBackend bool) *Agent {
	nodeAgent := New(volumeGateNodeID, factStore, runtimeAdapter)
	if withStorageBackend {
		nodeAgent.SetStorageProvider(storage.NewSimulatorStorageProvider())
	}
	return nodeAgent
}

// runVolumeGateCycles runs cycleCount reconciliation cycles in the test's goroutine.
func runVolumeGateCycles(t *testing.T, nodeAgent *Agent, cycleCount int) {
	t.Helper()
	for cycleIndex := 0; cycleIndex < cycleCount; cycleIndex++ {
		if cycleError := nodeAgent.executeReconciliationCycle(context.Background()); cycleError != nil {
			t.Fatalf("cycle %d: %v", cycleIndex, cycleError)
		}
	}
}

// startVolumeInstanceOnPreviousAgent starts the seeded instance on an agent
// with a storage backend, as an agent from before the upgrade would, and
// checks that it is running after one start.
func startVolumeInstanceOnPreviousAgent(t *testing.T, factStore store.StateStore, gateRuntime *volumeGateRuntime) {
	t.Helper()
	runVolumeGateCycles(t, newVolumeGateAgent(factStore, gateRuntime, true), 2)
	if gateRuntime.startCount(volumeGateInstanceID) != 1 ||
		readFactValue(context.Background(), factStore, types.KeyObservedInstanceState(volumeGateInstanceID)) != string(types.InstanceRunning) {
		t.Fatalf("setup: the previous agent did not start the instance once (starts %d)", gateRuntime.startCount(volumeGateInstanceID))
	}
}

// assertNoStartAndStatePending fails when the runtime was asked to start the instance or its state moved.
func assertNoStartAndStatePending(t *testing.T, factStore store.StateStore, gateRuntime *volumeGateRuntime) {
	t.Helper()
	assertNoStartAndState(t, factStore, gateRuntime, types.InstancePending)
}

// assertNoStartAndState fails when the runtime was asked to start the instance
// or its state is not exactly wantState (a refusal keeps the state it found).
func assertNoStartAndState(t *testing.T, factStore store.StateStore, gateRuntime *volumeGateRuntime, wantState types.InstanceState) {
	t.Helper()
	if starts := gateRuntime.startCount(volumeGateInstanceID); starts != 0 {
		t.Errorf("runtime Start called %d times for a refused instance, want 0", starts)
	}
	if state := readFactValue(context.Background(), factStore, types.KeyObservedInstanceState(volumeGateInstanceID)); state != string(wantState) {
		t.Errorf("state = %q, want %q (a refusal keeps the state)", state, wantState)
	}
}

// TestAgentRefusesVolumeInstanceWithoutStorageBackend: spec persistent-volumes,
// "Agent without a storage backend". The runtime is never asked to start it.
func TestAgentRefusesVolumeInstanceWithoutStorageBackend(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	gateRuntime := newVolumeGateRuntime()
	seedVolumeGateInstance(t, factStore, "data")

	runVolumeGateCycles(t, newVolumeGateAgent(factStore, gateRuntime, false), volumeGateCycleCount)

	assertNoStartAndStatePending(t, factStore, gateRuntime)
	if _, statusError := gateRuntime.Status(context.Background(), volumeGateInstanceID); !errors.Is(statusError, runtime.ErrNotFound) {
		t.Errorf("runtime holds a workload for the refused instance (status error %v)", statusError)
	}
}

// TestAgentRefusesStartWhenVolumeDeclarationReadFails: spec persistent-volumes,
// "The volume declarations cannot be read" and its subcase without volumes.
func TestAgentRefusesStartWhenVolumeDeclarationReadFails(t *testing.T) {
	for _, testCase := range []struct {
		name       string   // name of the subcase
		volumes    []string // volumes the service declares
		wantMounts int      // wantMounts is the number of mounts the start must carry
	}{
		{name: "with a volume", volumes: []string{"data"}, wantMounts: 1},
		{name: "without volumes", volumes: nil, wantMounts: 0},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			memoryStore := store.NewMemoryStore()
			defer memoryStore.Close()
			faultStore := &volumeFaultStore{StateStore: memoryStore}
			gateRuntime := newVolumeGateRuntime()
			seedVolumeGateInstance(t, memoryStore, testCase.volumes...)
			faultStore.setFaults(types.PrefixDesired+"/service/"+volumeGateServiceName+"/volume/", "", "")
			nodeAgent := newVolumeGateAgent(faultStore, gateRuntime, true)

			runVolumeGateCycles(t, nodeAgent, volumeGateCycleCount)
			assertNoStartAndStatePending(t, memoryStore, gateRuntime)
			reason := readFactValue(context.Background(), memoryStore, types.KeyObservedInstanceStatusReason(volumeGateInstanceID))
			if !strings.Contains(reason, "cannot read the service's volume declarations") {
				t.Errorf("status reason = %q, want it to say the declarations cannot be read", reason)
			}

			faultStore.setFaults("", "", "")
			runVolumeGateCycles(t, nodeAgent, 2)
			if starts := gateRuntime.startCount(volumeGateInstanceID); starts != 1 {
				t.Fatalf("runtime Start called %d times after the reads recovered, want 1", starts)
			}
			if mounts := gateRuntime.lastStartedVolumeMounts(volumeGateInstanceID); len(mounts) != testCase.wantMounts {
				t.Errorf("started with mounts %v, want %d", mounts, testCase.wantMounts)
			}
		})
	}
}

// TestAgentRefusesStartWhenVolumeMountPathUnresolved: spec persistent-volumes,
// "A declared volume's host path is not recorded or cannot be read". No
// container starts with only the other volume.
func TestAgentRefusesStartWhenVolumeMountPathUnresolved(t *testing.T) {
	for _, testCase := range []struct {
		name string // name of the subcase
		hide bool   // hide makes the path read report a missing key; otherwise the read fails
	}{
		{name: "path missing", hide: true},
		{name: "read error", hide: false},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			memoryStore := store.NewMemoryStore()
			defer memoryStore.Close()
			faultStore := &volumeFaultStore{StateStore: memoryStore}
			gateRuntime := newVolumeGateRuntime()
			seedVolumeGateInstance(t, memoryStore, "data", "logs")
			unresolvedPathKey := types.KeyObservedVolumeMountPath("logs")
			if testCase.hide {
				faultStore.setFaults("", "", unresolvedPathKey)
			} else {
				faultStore.setFaults("", unresolvedPathKey, "")
			}

			runVolumeGateCycles(t, newVolumeGateAgent(faultStore, gateRuntime, true), volumeGateCycleCount)

			// The host path is known only after attach, which follows the image pull: the state is already pulling (user decision B, design.md).
			assertNoStartAndState(t, memoryStore, gateRuntime, types.InstancePulling)
			if reason := readFactValue(context.Background(), memoryStore, types.KeyObservedInstanceStatusReason(volumeGateInstanceID)); !strings.Contains(reason, "logs") {
				t.Errorf("status reason = %q, want it to name volume logs", reason)
			}
		})
	}
}

// TestAgentRefusedVolumeRestartIsNotCounted: spec persistent-volumes, "The
// restart of an exited container is refused". The restart count stays as it was.
func TestAgentRefusedVolumeRestartIsNotCounted(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	gateRuntime := newVolumeGateRuntime()
	seedVolumeGateInstance(t, factStore, "data")
	startVolumeInstanceOnPreviousAgent(t, factStore, gateRuntime)
	restartsBefore := readFactValue(context.Background(), factStore, types.KeyObservedInstanceRestarts(volumeGateInstanceID))
	startsBefore := gateRuntime.startCount(volumeGateInstanceID)

	gateRuntime.KillWorkload(volumeGateInstanceID, 1, "")
	nodeAgent := newVolumeGateAgent(factStore, gateRuntime, false)
	nodeAgent.crashLoopBaseDelay = time.Nanosecond // the back-off is over at once
	runVolumeGateCycles(t, nodeAgent, volumeGateCycleCount)

	if starts := gateRuntime.startCount(volumeGateInstanceID) - startsBefore; starts != 0 {
		t.Errorf("runtime Start called %d times for the exited volume instance, want 0", starts)
	}
	if restartsAfter := readFactValue(context.Background(), factStore, types.KeyObservedInstanceRestarts(volumeGateInstanceID)); restartsAfter != restartsBefore {
		t.Errorf("restarts = %q, want %q unchanged", restartsAfter, restartsBefore)
	}
}

// TestAgentVolumeRefusalReasonWrittenOnce: spec persistent-volumes, "Reason,
// log and writes over many cycles".
func TestAgentVolumeRefusalReasonWrittenOnce(t *testing.T) {
	memoryStore := store.NewMemoryStore()
	defer memoryStore.Close()
	reasonKey := types.KeyObservedInstanceStatusReason(volumeGateInstanceID)
	faultStore := &volumeFaultStore{StateStore: memoryStore, countedWriteKey: reasonKey}
	gateRuntime := newVolumeGateRuntime()
	logBuffer := captureVolumeGateLog(t)
	seedVolumeGateInstance(t, memoryStore, "data")

	runVolumeGateCycles(t, newVolumeGateAgent(faultStore, gateRuntime, false), volumeGateCycleCount)

	assertNoStartAndStatePending(t, memoryStore, gateRuntime)
	reason := readFactValue(context.Background(), memoryStore, reasonKey)
	if !strings.Contains(reason, volumeGateFlagStorageBackend) || !strings.Contains(reason, volumeGateFlagStorageDirectory) {
		t.Errorf("status reason = %q, want it to name %s and %s", reason, volumeGateFlagStorageBackend, volumeGateFlagStorageDirectory)
	}
	if writes := faultStore.writeCount(); writes != 1 {
		t.Errorf("status reason written %d times over %d cycles, want 1", writes, volumeGateCycleCount)
	}
	if warnings := countWarningsNaming(logBuffer.String(), volumeGateInstanceID, volumeGateServiceName, "data"); warnings != 1 {
		t.Errorf("%d warnings naming the instance, service and volume, want 1:\n%s", warnings, logBuffer.String())
	}
}

// TestAgentStartsRefusedVolumeInstanceAfterBackendConfigured: spec
// persistent-volumes, "The cause goes away".
func TestAgentStartsRefusedVolumeInstanceAfterBackendConfigured(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	gateRuntime := newVolumeGateRuntime()
	seedVolumeGateInstance(t, factStore, "data")

	runVolumeGateCycles(t, newVolumeGateAgent(factStore, gateRuntime, false), volumeGateCycleCount)
	assertNoStartAndStatePending(t, factStore, gateRuntime)

	runVolumeGateCycles(t, newVolumeGateAgent(factStore, gateRuntime, true), 2)

	if starts := gateRuntime.startCount(volumeGateInstanceID); starts != 1 {
		t.Fatalf("runtime Start called %d times after the backend was configured, want 1", starts)
	}
	hostPath := readFactValue(context.Background(), factStore, types.KeyObservedVolumeMountPath("data"))
	if mounts := gateRuntime.lastStartedVolumeMounts(volumeGateInstanceID); hostPath == "" || mounts[hostPath] != "/data/data" {
		t.Errorf("started with mounts %v, want host path %q at /data/data", mounts, hostPath)
	}
	if reason := readFactValue(context.Background(), factStore, types.KeyObservedInstanceStatusReason(volumeGateInstanceID)); strings.Contains(reason, volumeGateFlagStorageBackend) {
		t.Errorf("status reason %q still names the missing backend", reason)
	}
}

// TestAgentStartsServiceWithoutVolumesWhenVolumeFactsFail: spec
// persistent-volumes, "Volume state reads fail, no volumes declared".
func TestAgentStartsServiceWithoutVolumesWhenVolumeFactsFail(t *testing.T) {
	memoryStore := store.NewMemoryStore()
	defer memoryStore.Close()
	faultStore := &volumeFaultStore{StateStore: memoryStore}
	gateRuntime := newVolumeGateRuntime()
	seedVolumeGateInstance(t, memoryStore)
	faultStore.setFaults(types.PrefixObserved+"/volume/", "", "")

	runVolumeGateCycles(t, newVolumeGateAgent(faultStore, gateRuntime, true), 2)

	if starts := gateRuntime.startCount(volumeGateInstanceID); starts != 1 {
		t.Errorf("runtime Start called %d times for a service without volumes, want 1", starts)
	}
}

// TestAgentWarnsOnceForRunningVolumeInstanceWithoutBackend: spec
// persistent-volumes, "A running instance on an agent without a backend".
func TestAgentWarnsOnceForRunningVolumeInstanceWithoutBackend(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	gateRuntime := newVolumeGateRuntime()
	seedVolumeGateInstance(t, factStore, "data")
	startVolumeInstanceOnPreviousAgent(t, factStore, gateRuntime)
	logBuffer := captureVolumeGateLog(t)

	runVolumeGateCycles(t, newVolumeGateAgent(factStore, gateRuntime, false), volumeGateCycleCount)

	if stops := gateRuntime.stopCount(volumeGateInstanceID); stops != 0 {
		t.Errorf("runtime Stop called %d times for the running instance, want 0", stops)
	}
	if state := readFactValue(context.Background(), factStore, types.KeyObservedInstanceState(volumeGateInstanceID)); state != string(types.InstanceRunning) {
		t.Errorf("state = %q, want running", state)
	}
	if warnings := countWarningsNaming(logBuffer.String(), volumeGateInstanceID, volumeGateServiceName, "data"); warnings != 1 {
		t.Errorf("%d warnings naming the instance, service and volume, want 1:\n%s", warnings, logBuffer.String())
	}
}

// TestAgentRefusalTurnsRecordedRunningIntoPending: spec persistent-volumes,
// scenario "Agent restarted without a backend after its containers were
// stopped". A recorded running or starting state has no container, so the
// refusal sets it to pending, once, in the write of the reason.
func TestAgentRefusalTurnsRecordedRunningIntoPending(t *testing.T) {
	for _, recordedState := range []types.InstanceState{types.InstanceRunning, types.InstanceStarting} {
		t.Run(string(recordedState), func(t *testing.T) {
			memoryStore := store.NewMemoryStore()
			defer memoryStore.Close()
			stateKey := types.KeyObservedInstanceState(volumeGateInstanceID)
			faultStore := &volumeFaultStore{StateStore: memoryStore, countedWriteKey: stateKey}
			gateRuntime := newVolumeGateRuntime()
			seedVolumeGateInstance(t, memoryStore, "data")
			if _, putError := memoryStore.Put(context.Background(), stateKey, []byte(recordedState)); putError != nil {
				t.Fatal(putError)
			}

			runVolumeGateCycles(t, newVolumeGateAgent(faultStore, gateRuntime, false), volumeGateCycleCount)

			assertNoStartAndStatePending(t, memoryStore, gateRuntime)
			reason := readFactValue(context.Background(), memoryStore, types.KeyObservedInstanceStatusReason(volumeGateInstanceID))
			if !strings.Contains(reason, volumeGateFlagStorageBackend) || !strings.Contains(reason, volumeGateFlagStorageDirectory) {
				t.Errorf("status reason = %q, want it to name %s and %s", reason, volumeGateFlagStorageBackend, volumeGateFlagStorageDirectory)
			}
			if writes := faultStore.writeCount(); writes != 1 {
				t.Errorf("state written %d times over %d cycles, want 1", writes, volumeGateCycleCount)
			}
		})
	}
}

// TestAgentMountRefusalAfterPullKeepsPulling: spec persistent-volumes, "A refused
// start never shows the instance as running", scenario "A pull earlier in the
// same cycle". The recorded running becomes pulling in the cycle's pull, and
// the mount refusal that follows keeps it.
func TestAgentMountRefusalAfterPullKeepsPulling(t *testing.T) {
	memoryStore := store.NewMemoryStore()
	defer memoryStore.Close()
	faultStore := &volumeFaultStore{StateStore: memoryStore}
	gateRuntime := newVolumeGateRuntime()
	seedVolumeGateInstance(t, memoryStore, "data")
	stateKey := types.KeyObservedInstanceState(volumeGateInstanceID)
	if _, putError := memoryStore.Put(context.Background(), stateKey, []byte(types.InstanceRunning)); putError != nil {
		t.Fatal(putError)
	}
	faultStore.setFaults("", "", types.KeyObservedVolumeMountPath("data"))

	runVolumeGateCycles(t, newVolumeGateAgent(faultStore, gateRuntime, true), 3)

	assertNoStartAndState(t, memoryStore, gateRuntime, types.InstancePulling)
}

// TestAgentRefusalNeverOverwritesConcurrentStop: spec service-rollout (M241
// 2i.1) for the refusal of M316 task 2.4. A stopped landing between the
// refusal's read of running and its write stays, as the write compares the
// state revision.
func TestAgentRefusalNeverOverwritesConcurrentStop(t *testing.T) {
	memoryStore := store.NewMemoryStore()
	defer memoryStore.Close()
	stateKey := types.KeyObservedInstanceState(volumeGateInstanceID)
	faultStore := &volumeFaultStore{StateStore: memoryStore, stopBeforeWrite: stateKey}
	gateRuntime := newVolumeGateRuntime()
	seedVolumeGateInstance(t, memoryStore, "data")
	if _, putError := memoryStore.Put(context.Background(), stateKey, []byte(types.InstanceRunning)); putError != nil {
		t.Fatal(putError)
	}

	runVolumeGateCycles(t, newVolumeGateAgent(faultStore, gateRuntime, false), 3)

	if starts := gateRuntime.startCount(volumeGateInstanceID); starts != 0 {
		t.Errorf("runtime Start called %d times for a refused instance, want 0", starts)
	}
	if state := readFactValue(context.Background(), memoryStore, stateKey); state != string(types.InstanceStopped) {
		t.Errorf("state = %q, want %q: the refusal overwrote another component's stop", state, types.InstanceStopped)
	}
}
