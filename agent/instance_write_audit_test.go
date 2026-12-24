// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/boyadzhievb/ccattler/network"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// errInjectedWriteFailure is the store error auditedInstanceStore returns for
// the write it is told to fail (an etcd timeout as the agent sees it).
var errInjectedWriteFailure = errors.New("etcd: request timed out (injected)")

// errInjectedReadFailure is the store error auditedInstanceStore returns for
// the state read it is told to fail (3i.3: told apart from a write failure).
var errInjectedReadFailure = errors.New("etcd: read timed out (injected)")

// sweepFaultKind is the kind of the one fault a sweep case injects (3g.0, 3h.1).
type sweepFaultKind string

// The sweep's fault kinds: a store error on write N, a lost compare on
// transaction N, a store error on the Nth read of an instance state.
const (
	faultWriteError     sweepFaultKind = "fail write"
	faultLostCompare    sweepFaultKind = "lose compare of write"
	faultStateReadError sweepFaultKind = "fail state read"
)

// injectedFault is the fault of one sweep case: its kind and its 1-based number.
type injectedFault struct {
	kind   sweepFaultKind // kind is what goes wrong.
	number int            // number is the write or state read it hits (0: none).
}

// instanceKeyPrefixes are the prefixes of per-instance keys the audit checks:
// observed/instance/{id}[/...], its telemetry and network/allocation/{id}.
var instanceKeyPrefixes = []string{types.ScanObservedInstances, types.ScanObservedTelemetryInstances, types.ScanNetworkAllocations}

// placementRuleException is one D4 exception to "every per-instance write
// compares placement/node/{self}/{id}": the writes it allows and why.
type placementRuleException struct {
	reason string                                                                  // reason is the D4 bullet that allows it.
	allows func(change store.Op, compared map[string]bool, instanceID string) bool // allows reports whether the exception covers the change.
}

// placementRuleExceptions are the D4 exceptions, each matched on the change
// and on the compares of its transaction (not on which function wrote it).
var placementRuleExceptions = []placementRuleException{
	{
		reason: "stopped, on the placement/instance/{id} revision the move check read (3f P2)",
		allows: func(change store.Op, compared map[string]bool, instanceID string) bool {
			return compared[types.KeyPlacementInstance(instanceID)] && change.Type == store.OpPut &&
				change.Key == types.KeyObservedInstanceState(instanceID) && string(change.Value) == string(types.InstanceStopped)
		},
	},
	{
		reason: "cleanup of an instance that left the desired set: deletes of its pull status, network allocation and " +
			"secret wait on placement/instance/{id} (3e, B2; only these keys, 3h R7-4)",
		allows: func(change store.Op, compared map[string]bool, instanceID string) bool {
			cleanupKeys := []string{types.KeyObservedInstancePullStatus(instanceID), types.KeyNetworkAllocation(instanceID),
				types.KeyObservedInstanceSecretWait(instanceID)}
			return compared[types.KeyPlacementInstance(instanceID)] && change.Type == store.OpDelete && slices.Contains(cleanupKeys, change.Key)
		},
	},
	{
		reason: "the source's pending after a move, on the observed node and state revisions (D4)",
		allows: func(change store.Op, compared map[string]bool, instanceID string) bool {
			guarded := compared[types.KeyObservedInstanceNode(instanceID)] && compared[types.KeyObservedInstanceState(instanceID)]
			pendingState := change.Type == store.OpPut && change.Key == types.KeyObservedInstanceState(instanceID) &&
				string(change.Value) == string(types.InstancePending)
			readinessDelete := change.Type == store.OpDelete && change.Key == types.KeyObservedInstanceProbeState(instanceID, types.ProbeReadiness)
			return guarded && (pendingState || readinessDelete)
		},
	},
}

// committedInstanceWrite is one committed store write that changed instance keys.
type committedInstanceWrite struct {
	writeNumber      int             // writeNumber is the write's 1-based position among the store's writes.
	changes          []store.Op      // changes are the committed changes of instance keys.
	compares         []store.Compare // compares are the transaction's compares (none for a plain Put or Delete).
	unchangedPutKeys []string        // unchangedPutKeys are puts of the value already stored (extra etcd writes, 3j.1).
}

// auditedInstanceStore is the agent-test store decorator of M267 3g.0: it
// injects one fault (a failed write, a lost compare, a failed state read) and
// records every committed write of an instance key, so tests check the
// placement rule on real store operations, not on source syntax.
type auditedInstanceStore struct {
	store.StateStore                          // StateStore serves every call that is not failed.
	nodeID           string                   // nodeID is the agent's node, whose placement every write must compare.
	fault            injectedFault            // fault is the one fault to inject (number 0: none).
	mutex            sync.Mutex               // mutex guards the counters below (probes write concurrently).
	writeCount       int                      // writeCount counts Put, Delete, PutWithLease and Transaction calls.
	stateReadCount   int                      // stateReadCount counts Gets of observed/instance/{id}/state.
	committedWrites  []committedInstanceWrite // committedWrites are the committed writes of instance keys.
	attemptedKeys    map[int][]string         // attemptedKeys are the instance keys of every attempted transaction, by write number (3j.2).
}

// newAuditedInstanceStore wraps innerStore for nodeID's agent with fault
// injected; at the end of the test it fails for every committed instance write
// that breaks the rule.
func newAuditedInstanceStore(t *testing.T, innerStore store.StateStore, nodeID string, fault injectedFault) *auditedInstanceStore {
	t.Helper()
	auditedStore := &auditedInstanceStore{StateStore: innerStore, nodeID: nodeID, fault: fault}
	t.Cleanup(func() {
		for _, violation := range append(auditedStore.placementRuleViolations(), auditedStore.incarnationRuleViolations()...) {
			t.Errorf("audit (%s): %s", nodeID, violation)
		}
	})
	return auditedStore
}

// setupAuditedTestAgent is setupProbeTestAgent with the agent's writes
// audited (newAuditedInstanceStore); the memory store is closed by the test.
func setupAuditedTestAgent(t *testing.T, nodeID string) (*store.MemoryStore, *runtime.SimulatorRuntime, *Agent) {
	t.Helper()
	memoryStore, simulatorRuntime := store.NewMemoryStore(), runtime.NewSimulatorRuntime()
	t.Cleanup(func() { memoryStore.Close() })
	return memoryStore, simulatorRuntime, New(nodeID, newAuditedInstanceStore(t, memoryStore, nodeID, injectedFault{}), simulatorRuntime)
}

// startWrite counts a write and reports whether it is the one to fail.
func (auditedStore *auditedInstanceStore) startWrite() (int, bool) {
	auditedStore.mutex.Lock()
	defer auditedStore.mutex.Unlock()
	auditedStore.writeCount++
	return auditedStore.writeCount, auditedStore.fault.kind == faultWriteError && auditedStore.writeCount == auditedStore.fault.number
}

// Get fails the chosen read of an instance state (3h.1), else delegates.
func (auditedStore *auditedInstanceStore) Get(ctx context.Context, key string) (*store.Fact, error) {
	if instanceID, isInstanceKey := instanceIDOfKey(key); isInstanceKey && key == types.KeyObservedInstanceState(instanceID) {
		auditedStore.mutex.Lock()
		auditedStore.stateReadCount++
		mustFail := auditedStore.fault.kind == faultStateReadError && auditedStore.stateReadCount == auditedStore.fault.number
		auditedStore.mutex.Unlock()
		if mustFail {
			return nil, errInjectedReadFailure
		}
	}
	return auditedStore.StateStore.Get(ctx, key)
}

// instanceChangesOf returns the changes of per-instance keys among changes.
func instanceChangesOf(changes []store.Op) []store.Op {
	var instanceChanges []store.Op
	for _, change := range changes {
		if _, isInstanceKey := instanceIDOfKey(change.Key); isInstanceKey {
			instanceChanges = append(instanceChanges, change)
		}
	}
	return instanceChanges
}

// unchangedPutKeysOf returns the instance keys among changes whose put would
// store the value already stored, read before the write (3j.1).
func (auditedStore *auditedInstanceStore) unchangedPutKeysOf(ctx context.Context, changes []store.Op) []string {
	var unchangedPutKeys []string
	for _, change := range instanceChangesOf(changes) {
		storedFact, getError := auditedStore.StateStore.Get(ctx, change.Key)
		if change.Type == store.OpPut && getError == nil && string(storedFact.Value) == string(change.Value) {
			unchangedPutKeys = append(unchangedPutKeys, change.Key)
		}
	}
	return unchangedPutKeys
}

// recordCommitted keeps the instance-key changes of a committed write.
func (auditedStore *auditedInstanceStore) recordCommitted(writeNumber int, compares []store.Compare, changes []store.Op, unchangedPutKeys []string) {
	instanceChanges := instanceChangesOf(changes)
	if len(instanceChanges) == 0 {
		return
	}
	auditedStore.mutex.Lock()
	defer auditedStore.mutex.Unlock()
	auditedStore.committedWrites = append(auditedStore.committedWrites, committedInstanceWrite{
		writeNumber: writeNumber, changes: instanceChanges, compares: slices.Clone(compares), unchangedPutKeys: unchangedPutKeys})
}

// recordAttempted keeps the instance keys of an attempted transaction, failed
// or not, so the sweep can tell which write followed which (3j.2).
func (auditedStore *auditedInstanceStore) recordAttempted(writeNumber int, changes []store.Op) {
	auditedStore.mutex.Lock()
	defer auditedStore.mutex.Unlock()
	if auditedStore.attemptedKeys == nil {
		auditedStore.attemptedKeys = make(map[int][]string)
	}
	for _, change := range instanceChangesOf(changes) {
		auditedStore.attemptedKeys[writeNumber] = append(auditedStore.attemptedKeys[writeNumber], change.Key)
	}
}

// Put fails when it is the chosen write, else delegates and records.
func (auditedStore *auditedInstanceStore) Put(ctx context.Context, key string, value []byte) (int64, error) {
	writeNumber, mustFail := auditedStore.startWrite()
	if mustFail {
		return 0, errInjectedWriteFailure
	}
	putChange := []store.Op{{Type: store.OpPut, Key: key, Value: value}}
	unchangedPutKeys := auditedStore.unchangedPutKeysOf(ctx, putChange)
	revision, putError := auditedStore.StateStore.Put(ctx, key, value)
	if putError == nil {
		auditedStore.recordCommitted(writeNumber, nil, putChange, unchangedPutKeys)
	}
	return revision, putError
}

// PutWithLease fails when it is the chosen write, else delegates and records.
func (auditedStore *auditedInstanceStore) PutWithLease(ctx context.Context, key string, value []byte, leaseID int64) (int64, error) {
	writeNumber, mustFail := auditedStore.startWrite()
	if mustFail {
		return 0, errInjectedWriteFailure
	}
	putChange := []store.Op{{Type: store.OpPut, Key: key, Value: value}}
	unchangedPutKeys := auditedStore.unchangedPutKeysOf(ctx, putChange)
	revision, putError := auditedStore.StateStore.PutWithLease(ctx, key, value, leaseID)
	if putError == nil {
		auditedStore.recordCommitted(writeNumber, nil, putChange, unchangedPutKeys)
	}
	return revision, putError
}

// Delete fails when it is the chosen write, else delegates and records.
func (auditedStore *auditedInstanceStore) Delete(ctx context.Context, key string) error {
	writeNumber, mustFail := auditedStore.startWrite()
	if mustFail {
		return errInjectedWriteFailure
	}
	deleteError := auditedStore.StateStore.Delete(ctx, key)
	if deleteError == nil {
		auditedStore.recordCommitted(writeNumber, nil, []store.Op{{Type: store.OpDelete, Key: key}}, nil)
	}
	return deleteError
}

// Transaction fails when it is the chosen write, else delegates and records
// the branch that committed.
func (auditedStore *auditedInstanceStore) Transaction(ctx context.Context, compares []store.Compare, onSuccess []store.Op, onFailure []store.Op) (bool, error) {
	writeNumber, mustFail := auditedStore.startWrite()
	auditedStore.recordAttempted(writeNumber, onSuccess)
	if mustFail {
		return false, errInjectedWriteFailure
	}
	if auditedStore.fault.kind == faultLostCompare && writeNumber == auditedStore.fault.number {
		return false, nil // another writer changed a compared key first; nothing applied
	}
	unchangedSuccessKeys, unchangedFailureKeys := auditedStore.unchangedPutKeysOf(ctx, onSuccess), auditedStore.unchangedPutKeysOf(ctx, onFailure)
	swapped, transactionError := auditedStore.StateStore.Transaction(ctx, compares, onSuccess, onFailure)
	switch {
	case transactionError != nil:
	case swapped:
		auditedStore.recordCommitted(writeNumber, compares, onSuccess, unchangedSuccessKeys)
	default:
		auditedStore.recordCommitted(writeNumber, compares, onFailure, unchangedFailureKeys)
	}
	return swapped, transactionError
}

// writesCommitted returns how many writes the store saw and the committed
// instance writes, for the sweep.
func (auditedStore *auditedInstanceStore) writesCommitted() (int, []committedInstanceWrite) {
	auditedStore.mutex.Lock()
	defer auditedStore.mutex.Unlock()
	return auditedStore.writeCount, slices.Clone(auditedStore.committedWrites)
}

// faultCounts returns how many of each fault's targets a run without a fault
// saw: writes for a failed write or a lost compare, state reads for a read error.
func (auditedStore *auditedInstanceStore) faultCounts() map[sweepFaultKind]int {
	auditedStore.mutex.Lock()
	defer auditedStore.mutex.Unlock()
	return map[sweepFaultKind]int{faultWriteError: auditedStore.writeCount, faultLostCompare: auditedStore.writeCount,
		faultStateReadError: auditedStore.stateReadCount}
}

// placementRuleViolations returns one line per committed instance change whose
// write neither compared placement/node/{self}/{id} nor is a D4 exception.
func (auditedStore *auditedInstanceStore) placementRuleViolations() []string {
	_, committedWrites := auditedStore.writesCommitted()
	var violations []string
	for _, committedWrite := range committedWrites {
		compared := make(map[string]bool, len(committedWrite.compares))
		for _, compare := range committedWrite.compares {
			compared[compare.Key] = true
		}
		for _, change := range committedWrite.changes {
			instanceID, _ := instanceIDOfKey(change.Key)
			if compared[types.KeyPlacementNodeInstance(auditedStore.nodeID, instanceID)] ||
				slices.ContainsFunc(placementRuleExceptions, func(exception placementRuleException) bool {
					return exception.allows(change, compared, instanceID)
				}) {
				continue
			}
			changeKind := map[store.OpType]string{store.OpPut: "put", store.OpDelete: "delete"}[change.Type]
			violations = append(violations, fmt.Sprintf("write %d committed %s %s without comparing %s (compares %v)",
				committedWrite.writeNumber, changeKind, change.Key, types.KeyPlacementNodeInstance(auditedStore.nodeID, instanceID),
				slices.Sorted(maps.Keys(compared))))
		}
	}
	return violations
}

// incarnationRuleViolations returns one line per committed instance write that
// did not compare derived/instance/{id}/incarnation (M339): no exceptions.
func (auditedStore *auditedInstanceStore) incarnationRuleViolations() []string {
	_, committedWrites := auditedStore.writesCommitted()
	var violations []string
	for _, committedWrite := range committedWrites {
		for _, change := range committedWrite.changes {
			instanceID, _ := instanceIDOfKey(change.Key)
			if !comparesKey(committedWrite.compares, types.KeyDerivedInstanceIncarnation(instanceID)) {
				violations = append(violations, fmt.Sprintf("write %d committed %s without comparing the incarnation",
					committedWrite.writeNumber, change.Key))
			}
		}
	}
	return violations
}

// instanceIDOfKey returns the instance ID of a per-instance key
// (instanceKeyPrefixes), false for any other key.
func instanceIDOfKey(key string) (string, bool) {
	for _, prefix := range instanceKeyPrefixes {
		if rest, hasPrefix := strings.CutPrefix(key, prefix); hasPrefix && rest != "" {
			instanceID, _, _ := strings.Cut(rest, "/")
			return instanceID, true
		}
	}
	return "", false
}

// TestInstanceWriteAuditDetectsUnguardedWrite is the audit's control: a
// test-only unguarded Put, an unguarded transaction and a state delete under the
// cleanup compare (3h R7-4) are reported; a guarded write and a cleanup are not.
func TestInstanceWriteAuditDetectsUnguardedWrite(t *testing.T) {
	ctx := context.Background()
	memoryStore := store.NewMemoryStore()
	defer memoryStore.Close()
	auditedStore := &auditedInstanceStore{StateStore: memoryStore, nodeID: "node-1"}
	setupInstanceInStore(ctx, memoryStore, "web", "web-1", "node-1", "127.0.0.1")
	placementFact, getError := memoryStore.Get(ctx, types.KeyPlacementNodeInstance("node-1", "web-1"))
	if getError != nil {
		t.Fatal(getError)
	}

	_, _ = auditedStore.Put(ctx, types.KeyObservedInstanceState("web-1"), []byte("running"))
	_, _ = auditedStore.Transaction(ctx, nil, []store.Op{{Type: store.OpPut, Key: types.KeyNetworkAllocation("web-1"), Value: []byte("10.0.0.1")}}, nil)
	_, _ = auditedStore.Transaction(ctx, []store.Compare{{Key: types.KeyPlacementNodeInstance("node-1", "web-1"), Revision: placementFact.Revision}},
		[]store.Op{{Type: store.OpPut, Key: types.KeyObservedInstanceImage("web-1"), Value: []byte("nginx")}}, nil)
	_, _ = auditedStore.Put(ctx, types.KeyObservedNodeAddress("node-1"), []byte("127.0.0.1"))
	instancePlacementFact, getError := memoryStore.Get(ctx, types.KeyPlacementInstance("web-1"))
	if getError != nil {
		t.Fatal(getError)
	}
	cleanupCompare := []store.Compare{{Key: types.KeyPlacementInstance("web-1"), Revision: instancePlacementFact.Revision}}
	_, _ = memoryStore.Put(ctx, types.KeyObservedInstancePullStatus("web-1"), []byte("pulling"))
	_, _ = auditedStore.Transaction(ctx, cleanupCompare, []store.Op{{Type: store.OpDelete, Key: types.KeyObservedInstancePullStatus("web-1")}}, nil)
	_, _ = auditedStore.Transaction(ctx, cleanupCompare, []store.Op{{Type: store.OpDelete, Key: types.KeyObservedInstanceState("web-1")}}, nil)

	violations := auditedStore.placementRuleViolations()
	if len(violations) != 3 {
		t.Fatalf("audit reported %d violations, want 3 (the unguarded Put and transaction, the state delete under the cleanup compare): %v",
			len(violations), violations)
	}
}

// publishSweepScenario is one publish path the sweep fails write by write.
type publishSweepScenario struct {
	name      string                                                                                       // name is the path.
	nodeID    string                                                                                       // nodeID is the publishing agent's node.
	portCount int                                                                                          // portCount is how many host ports the runtime maps.
	prepare   func(ctx context.Context, memoryStore *store.MemoryStore, portRuntime *manyHostPortsRuntime) // prepare sets the facts before the path.
	run       func(ctx context.Context, nodeAgent *Agent, instanceInfo placedInstanceInfo)                 // run is the path under test.
	startPath bool                                                                                         // startPath: a failed publish must keep the start facts (3f B2).
	noIP      bool                                                                                         // noIP: the publishing node's IP allocation fails (M278).
}

// errInjectedAllocationFailure is the error failingAllocationNetworkProvider
// returns for every allocation (a full or broken IP pool on the target).
var errInjectedAllocationFailure = errors.New("no free IP in the node subnet (injected)")

// failingAllocationNetworkProvider is a simulator network provider whose
// AllocateIP always fails, so the publishing agent resolves no IP (M278).
type failingAllocationNetworkProvider struct {
	*network.SimulatorNetworkProvider // SimulatorNetworkProvider serves ReleaseIP and NodeSubnet.
}

// AllocateIP always fails with errInjectedAllocationFailure.
func (failingProvider failingAllocationNetworkProvider) AllocateIP(_ context.Context, _ string, _ string) (string, error) {
	return "", errInjectedAllocationFailure
}

// moveSourceIP returns node-1's IP for web-1 as the move source published it:
// the first allocation of a fresh simulator provider on node-1 ("" on error).
func moveSourceIP(ctx context.Context) string {
	sourceIP, _ := network.NewSimulatorNetworkProvider().AllocateIP(ctx, "node-1", "web-1")
	return sourceIP
}

// sweepStalePort is a host port left by an earlier incarnation (or the source
// node of a move); the sweep runtime never maps it.
const sweepStalePort = "41000"

// runStartPath runs the start path for web-1.
func runStartPath(ctx context.Context, nodeAgent *Agent, instanceInfo placedInstanceInfo) {
	nodeAgent.startInstanceAndPublishState(ctx, instanceInfo, "nginx:1.27", "config-hash",
		runtime.Spec{ID: instanceInfo.id, ServiceName: instanceInfo.service, Image: "nginx:1.27"})
}

// prepareStaleRunningPath starts web-1's container and stores it starting on
// this node with stale host ports, as before a running-path publish.
func prepareStaleRunningPath(nodeID string) func(context.Context, *store.MemoryStore, *manyHostPortsRuntime) {
	return func(ctx context.Context, memoryStore *store.MemoryStore, portRuntime *manyHostPortsRuntime) {
		_ = portRuntime.Start(ctx, runtime.Spec{ID: "web-1", ServiceName: "web", Image: "nginx:1.27"})
		_, _ = memoryStore.Put(ctx, types.KeyObservedInstanceState("web-1"), []byte(types.InstanceStarting))
		_, _ = memoryStore.Put(ctx, types.KeyObservedInstanceNode("web-1"), []byte(nodeID))
		_, _ = memoryStore.Put(ctx, types.KeyObservedInstanceHostPortForPort("web-1", fakeContainerPortBase), []byte(sweepStalePort))
		_, _ = memoryStore.Put(ctx, types.KeyObservedInstanceHostPortForPort("web-1", fakeContainerPortBase+portRuntime.portCount-1), []byte(sweepStalePort))
	}
}

// prepareMoveTarget stores web-1 as the source node-1 published it (running,
// ready, its own host port) before node-2, the target, starts it.
func prepareMoveTarget(ctx context.Context, memoryStore *store.MemoryStore, portRuntime *manyHostPortsRuntime) {
	_, _ = memoryStore.Put(ctx, types.KeyObservedInstanceState("web-1"), []byte(types.InstanceRunning))
	_, _ = memoryStore.Put(ctx, types.KeyObservedInstanceNode("web-1"), []byte("node-1"))
	_, _ = memoryStore.Put(ctx, types.KeyObservedInstanceProbeState("web-1", types.ProbeReadiness), []byte(types.ReadinessProbeReady))
	_, _ = memoryStore.Put(ctx, types.KeyObservedInstanceHostPortForPort("web-1", fakeContainerPortBase), []byte(sweepStalePort))
	_, _ = memoryStore.Put(ctx, types.KeyObservedInstanceHostPortForPort("web-1", fakeContainerPortBase+portRuntime.portCount-1), []byte(sweepStalePort))
}

// prepareMoveTargetWithSourceIP stores web-1 as prepareMoveTarget does, plus
// the ip and network/allocation node-1 published and left after the move (M278).
func prepareMoveTargetWithSourceIP(ctx context.Context, memoryStore *store.MemoryStore, portRuntime *manyHostPortsRuntime) {
	prepareMoveTarget(ctx, memoryStore, portRuntime)
	sourceIP := moveSourceIP(ctx)
	_, _ = memoryStore.Put(ctx, types.KeyObservedInstanceIP("web-1"), []byte(sourceIP))
	_, _ = memoryStore.Put(ctx, types.KeyNetworkAllocation("web-1"), []byte(sourceIP))
}

// publishSweepScenarios are the start path, the running path, a move target
// and a move target whose IP allocation fails (M278), each with few host
// ports and with more than one transaction holds.
func publishSweepScenarios() []publishSweepScenario {
	noFacts := func(context.Context, *store.MemoryStore, *manyHostPortsRuntime) {}
	runRunningPath := func(ctx context.Context, nodeAgent *Agent, instanceInfo placedInstanceInfo) {
		nodeAgent.publishRunningInstance(ctx, instanceInfo, "")
	}
	var scenarios []publishSweepScenario
	for _, portCount := range []int{2, manyHostPortsTestPortCount} {
		scenarios = append(scenarios,
			publishSweepScenario{name: "start path", nodeID: "node-1", portCount: portCount, prepare: noFacts, run: runStartPath, startPath: true},
			publishSweepScenario{name: "running path", nodeID: "node-1", portCount: portCount, prepare: prepareStaleRunningPath("node-1"), run: runRunningPath},
			publishSweepScenario{name: "move target", nodeID: "node-2", portCount: portCount, prepare: prepareMoveTarget, run: runStartPath, startPath: true},
			publishSweepScenario{name: "move target, no IP", nodeID: "node-2", portCount: portCount, prepare: prepareMoveTargetWithSourceIP,
				run: runStartPath, startPath: true, noIP: true},
		)
	}
	return scenarios
}

// runPublishSweepCase runs scenario with fault injected and returns the
// store, the agent, the audited store and the facts before the path.
func runPublishSweepCase(t *testing.T, scenario publishSweepScenario, fault injectedFault) (*store.MemoryStore, *Agent, *auditedInstanceStore, map[string]string) {
	t.Helper()
	ctx := context.Background()
	memoryStore := store.NewMemoryStore()
	t.Cleanup(func() { memoryStore.Close() })
	portRuntime := &manyHostPortsRuntime{SimulatorRuntime: runtime.NewSimulatorRuntime(), portCount: scenario.portCount}
	auditedStore := newAuditedInstanceStore(t, memoryStore, scenario.nodeID, fault)
	nodeAgent := New(scenario.nodeID, auditedStore, portRuntime)
	if scenario.noIP {
		nodeAgent.SetNetworkProvider(failingAllocationNetworkProvider{SimulatorNetworkProvider: network.NewSimulatorNetworkProvider()})
	} else {
		nodeAgent.SetNetworkProvider(network.NewSimulatorNetworkProvider())
	}
	setupInstanceInStore(ctx, memoryStore, "web", "web-1", scenario.nodeID, "127.0.0.1")
	scenario.prepare(ctx, memoryStore, portRuntime)
	instanceInfo := scannedInstanceInfo(t, ctx, nodeAgent, "web-1")
	factsBefore := snapshotInstanceFacts(t, ctx, memoryStore, "web-1")
	scenario.run(ctx, nodeAgent, instanceInfo)
	return memoryStore, nodeAgent, auditedStore, factsBefore
}

// checkPublishRule checks the rule after one sweep case: running on node N
// means every host port stored is N's (this node: the runtime's mapping,
// another node: unchanged, 3h.1); a final publish that did not commit left the
// facts as they were, apart from an intermediate starting publish (3i.2).
func checkPublishRule(t *testing.T, scenario publishSweepScenario, memoryStore *store.MemoryStore, nodeAgent *Agent,
	auditedStore *auditedInstanceStore, factsBefore map[string]string) {
	t.Helper()
	ctx := context.Background()
	factsAfter := snapshotInstanceFacts(t, ctx, memoryStore, "web-1")
	stateKey := types.KeyObservedInstanceState("web-1")
	if factsAfter[stateKey] == string(types.InstanceRunning) && factsAfter[types.KeyObservedInstanceNode("web-1")] == scenario.nodeID {
		var wrongHostPorts []string
		for portIndex := 0; portIndex < scenario.portCount; portIndex++ {
			containerPort := fakeContainerPortBase + portIndex
			hostPortKey := types.KeyObservedInstanceHostPortForPort("web-1", containerPort)
			if wantHostPort := strconv.Itoa(fakeHostPortFor(containerPort)); factsAfter[hostPortKey] != wantHostPort {
				wrongHostPorts = append(wrongHostPorts, fmt.Sprintf("%d=%q (want %s)", containerPort, factsAfter[hostPortKey], wantHostPort))
			}
		}
		if len(wrongHostPorts) > 0 {
			t.Errorf("running on %s with %d of %d host ports wrong, first %s", scenario.nodeID, len(wrongHostPorts), scenario.portCount, wrongHostPorts[0])
		}
		checkPublishedIPIsOwn(t, scenario, nodeAgent, factsAfter)
	}
	if publishedNode := factsAfter[types.KeyObservedInstanceNode("web-1")]; factsAfter[stateKey] == string(types.InstanceRunning) && publishedNode != scenario.nodeID {
		checkHostPortsUnchanged(t, publishedNode, factsBefore, factsAfter)
	}
	checkNoUnchangedPuts(t, auditedStore)
	finalPublished, startingWrite, startingChanges := committedStatePublishes(auditedStore)
	if finalPublished {
		return
	}
	if startingWrite != nil {
		checkStartingPublish(t, scenario, nodeAgent, startingWrite, factsAfter)
	}
	var changedFacts []string
	allKeys := maps.Clone(factsBefore)
	maps.Copy(allKeys, factsAfter)
	for _, key := range slices.Sorted(maps.Keys(allKeys)) {
		valueAfter, presentAfter := factsAfter[key]
		valueBefore, presentBefore := factsBefore[key]
		if (valueAfter != valueBefore || presentAfter != presentBefore) && !isAllowedChange(startingChanges, key, valueAfter, presentAfter) {
			changedFacts = append(changedFacts, fmt.Sprintf("%s %q (present %v) -> %q (present %v)", key, valueBefore, presentBefore, valueAfter, presentAfter))
		}
	}
	if len(changedFacts) > 0 {
		t.Errorf("final state publish did not commit, yet %d facts changed beyond the starting publish, first %s", len(changedFacts), changedFacts[0])
	}
	if scenario.startPath && len(nodeAgent.uncommittedStartFacts["web-1"]) == 0 {
		t.Errorf("final state publish did not commit and the start facts were not kept for the next cycle")
	}
}

// publishingNodeIP returns the IP the publishing agent resolves for web-1:
// its network provider's allocation, or "" when the scenario's allocation fails.
func publishingNodeIP(t *testing.T, scenario publishSweepScenario, nodeAgent *Agent) string {
	t.Helper()
	if scenario.noIP {
		return ""
	}
	nodeIP, allocateError := nodeAgent.networkProvider.AllocateIP(context.Background(), scenario.nodeID, "web-1")
	if allocateError != nil {
		t.Fatal(allocateError)
	}
	return nodeIP
}

// checkPublishedIPIsOwn fails when web-1, running on the publishing node, has
// an ip or network/allocation other than that node's resolved IP (absent when
// it resolved none): never another node's IP beside this node (M278).
func checkPublishedIPIsOwn(t *testing.T, scenario publishSweepScenario, nodeAgent *Agent, factsAfter map[string]string) {
	t.Helper()
	nodeIP := publishingNodeIP(t, scenario, nodeAgent)
	for _, identityKey := range []string{types.KeyObservedInstanceIP("web-1"), types.KeyNetworkAllocation("web-1")} {
		if storedIP, present := factsAfter[identityKey]; storedIP != nodeIP || (nodeIP == "" && present) {
			t.Errorf("running on %s with %s = %q (present %v), want %q (absent when empty); move source IP is %s",
				scenario.nodeID, identityKey, storedIP, present, nodeIP, moveSourceIP(context.Background()))
		}
	}
}

// checkNoUnchangedPuts fails for every committed put of a value already
// stored: D4's "etcd sees no extra writes", on the overflow path too (3j.1),
// state and node included (M266 D1: no exemption, never loosened again).
func checkNoUnchangedPuts(t *testing.T, auditedStore *auditedInstanceStore) {
	t.Helper()
	_, committedWrites := auditedStore.writesCommitted()
	for _, committedWrite := range committedWrites {
		if unchangedPutKeys := committedWrite.unchangedPutKeys; len(unchangedPutKeys) > 0 {
			t.Errorf("write %d put %d unchanged values, first %s", committedWrite.writeNumber, len(unchangedPutKeys), unchangedPutKeys[0])
		}
	}
}

// committedStatePublishes reports whether a final state publish committed and,
// if the intermediate starting publish of an overflow committed, that write and
// the changes it and the overflow after it committed (key to change, 3j.2).
func committedStatePublishes(auditedStore *auditedInstanceStore) (bool, *committedInstanceWrite, map[string]store.Op) {
	_, committedWrites := auditedStore.writesCommitted()
	startingWriteNumber := auditedStore.startingPublishWriteNumber(committedWrites)
	finalPublished := false
	var startingWrite *committedInstanceWrite
	var startingChanges map[string]store.Op
	for writeIndex, committedWrite := range committedWrites {
		switch {
		case committedWrite.writeNumber == startingWriteNumber:
			startingWrite = &committedWrites[writeIndex]
			startingChanges = make(map[string]store.Op)
			for _, change := range committedWrite.changes {
				startingChanges[change.Key] = change
			}
		case startingChanges != nil && allHostPortKeys(changeKeys(committedWrite.changes)):
			for _, change := range committedWrite.changes {
				startingChanges[change.Key] = change
			}
		case isStatePublishWrite(committedWrite):
			finalPublished = true
		}
	}
	return finalPublished, startingWrite, startingChanges
}

// isStatePublishWrite reports whether committedWrite is a state publish: it
// compares web-1's state revision. Since M266 D1 a publish puts the state only
// when it changed, so the compare, not a state put, identifies it.
func isStatePublishWrite(committedWrite committedInstanceWrite) bool {
	return comparesKey(committedWrite.compares, types.KeyObservedInstanceState("web-1"))
}

// comparesKey reports whether a transaction's compares include key: the
// agent tests' one way to tell a write by its guards (state publish,
// placement guard, node compare), not by what it puts.
func comparesKey(compares []store.Compare, key string) bool {
	return slices.ContainsFunc(compares, func(compare store.Compare) bool { return compare.Key == key })
}

// startingPublishWriteNumber returns the write number of the intermediate
// starting publish: the committed state publish putting starting or no state
// (M266 D1), whose next attempted write is the host-port overflow; 0 if none.
func (auditedStore *auditedInstanceStore) startingPublishWriteNumber(committedWrites []committedInstanceWrite) int {
	auditedStore.mutex.Lock()
	defer auditedStore.mutex.Unlock()
	for _, committedWrite := range committedWrites {
		startsInstance := isStatePublishWrite(committedWrite) && !slices.ContainsFunc(committedWrite.changes, func(change store.Op) bool {
			return change.Key == types.KeyObservedInstanceState("web-1") && string(change.Value) != string(types.InstanceStarting)
		})
		if startsInstance && allHostPortKeys(auditedStore.attemptedKeys[committedWrite.writeNumber+1]) {
			return committedWrite.writeNumber
		}
	}
	return 0
}

// changeKeys returns the keys of changes.
func changeKeys(changes []store.Op) []string {
	keys := make([]string, 0, len(changes))
	for _, change := range changes {
		keys = append(keys, change.Key)
	}
	return keys
}

// allHostPortKeys reports whether keys is not empty and holds only web-1's host-port keys.
func allHostPortKeys(keys []string) bool {
	hostPortPrefix := types.KeyObservedInstanceHostPort("web-1") + "/"
	return len(keys) > 0 && !slices.ContainsFunc(keys, func(key string) bool { return !strings.HasPrefix(key, hostPortPrefix) })
}

// isAllowedChange reports whether the fact's state after the run is exactly
// what the starting publish or the overflow after it committed for key, and a
// host port is this node's (fakeHostPortFor, 3k R10-1).
func isAllowedChange(startingChanges map[string]store.Op, key string, valueAfter string, presentAfter bool) bool {
	change, committed := startingChanges[key]
	switch {
	case !committed:
		return false
	case change.Type == store.OpDelete:
		return !presentAfter
	case !presentAfter || valueAfter != string(change.Value):
		return false
	}
	portText, isHostPort := strings.CutPrefix(key, types.KeyObservedInstanceHostPort("web-1")+"/")
	if !isHostPort {
		return true
	}
	containerPort, parseError := strconv.Atoi(portText)
	return parseError == nil && valueAfter == strconv.Itoa(fakeHostPortFor(containerPort))
}

// checkStartingPublish checks the intermediate starting publish whose final
// publish did not commit (3i.1, 3j.2): each change it committed is one it may
// make, with the value it must have, and the start facts are kept.
func checkStartingPublish(t *testing.T, scenario publishSweepScenario, nodeAgent *Agent, startingWrite *committedInstanceWrite, factsAfter map[string]string) {
	t.Helper()
	nodeIP := publishingNodeIP(t, scenario, nodeAgent)
	ipChange := store.Op{Type: store.OpPut, Value: []byte(nodeIP)}
	if nodeIP == "" {
		ipChange = store.Op{Type: store.OpDelete}
	}
	expectedChanges := map[string]store.Op{
		types.KeyObservedInstanceState("web-1"):                            {Type: store.OpPut, Value: []byte(types.InstanceStarting)},
		types.KeyObservedInstanceNode("web-1"):                             {Type: store.OpPut, Value: []byte(scenario.nodeID)},
		types.KeyObservedInstance("web-1"):                                 {Type: store.OpPut, Value: []byte("")},
		types.KeyObservedInstanceService("web-1"):                          {Type: store.OpPut, Value: []byte("web")},
		types.KeyObservedInstanceIP("web-1"):                               ipChange,
		types.KeyNetworkAllocation("web-1"):                                ipChange,
		types.KeyObservedInstanceProbeState("web-1", types.ProbeReadiness): {Type: store.OpDelete},
	}
	for _, change := range startingWrite.changes {
		expected, mayChange := expectedChanges[change.Key]
		if !mayChange || expected.Type != change.Type || string(expected.Value) != string(change.Value) {
			t.Errorf("the starting publish (write %d) wrote %s = %q (type %d), want only state, node and identity facts with this node's values",
				startingWrite.writeNumber, change.Key, change.Value, change.Type)
		}
	}
	if factsAfter[types.KeyObservedInstanceIP("web-1")] != nodeIP || factsAfter[types.KeyNetworkAllocation("web-1")] != nodeIP {
		t.Errorf("after the starting publish: ip=%q allocation=%q, want %q", factsAfter[types.KeyObservedInstanceIP("web-1")],
			factsAfter[types.KeyNetworkAllocation("web-1")], nodeIP)
	}
	if _, hasReadiness := factsAfter[types.KeyObservedInstanceProbeState("web-1", types.ProbeReadiness)]; hasReadiness {
		t.Errorf("after the starting publish: readiness still stored")
	}
	if scenario.startPath && len(nodeAgent.uncommittedStartFacts["web-1"]) == 0 {
		t.Errorf("only the starting publish committed and the start facts were not kept for the next cycle")
	}
}

// checkHostPortsUnchanged fails when a host port changed while the instance
// stays running on publishedNode, another node: those ports must stay its own.
func checkHostPortsUnchanged(t *testing.T, publishedNode string, factsBefore map[string]string, factsAfter map[string]string) {
	t.Helper()
	hostPortPrefix := types.KeyObservedInstanceHostPort("web-1") + "/"
	var changedHostPorts []string
	for _, key := range slices.Sorted(maps.Keys(factsAfter)) {
		if strings.HasPrefix(key, hostPortPrefix) && factsAfter[key] != factsBefore[key] {
			changedHostPorts = append(changedHostPorts, fmt.Sprintf("%s %q -> %q", key, factsBefore[key], factsAfter[key]))
		}
	}
	if len(changedHostPorts) > 0 {
		t.Errorf("running on %s, yet %d of its host ports changed, first %s", publishedNode, len(changedHostPorts), changedHostPorts[0])
	}
}

// checkNextCycleRunningPublish runs the next cycle's running publish after a
// fault case (the fault is spent) and checks the IP rule again: a retry of an
// uncommitted start publish must not keep another node's IP (M278 R2.1).
func checkNextCycleRunningPublish(t *testing.T, scenario publishSweepScenario, memoryStore *store.MemoryStore, nodeAgent *Agent) {
	t.Helper()
	ctx := context.Background()
	nodeAgent.publishRunningInstance(ctx, scannedInstanceInfo(t, ctx, nodeAgent, "web-1"), "")
	factsAfter := snapshotInstanceFacts(t, ctx, memoryStore, "web-1")
	if factsAfter[types.KeyObservedInstanceState("web-1")] == string(types.InstanceRunning) &&
		factsAfter[types.KeyObservedInstanceNode("web-1")] == scenario.nodeID {
		checkPublishedIPIsOwn(t, scenario, nodeAgent, factsAfter)
	}
}

// TestPublishRuleHoldsWhenAnyWriteFails: M267 3g.0, 3h.1, M278. Each publish
// path runs once per store write (failed, then compare lost) and per state read
// (failed); state, node, host ports and IP agree after it and after the next
// cycle's running publish; a failed publish changes nothing; every write guarded.
func TestPublishRuleHoldsWhenAnyWriteFails(t *testing.T) {
	for _, scenario := range publishSweepScenarios() {
		scenarioName := fmt.Sprintf("%s, %d host ports", scenario.name, scenario.portCount)
		t.Run(scenarioName, func(t *testing.T) {
			memoryStore, nodeAgent, auditedStore, factsBefore := runPublishSweepCase(t, scenario, injectedFault{})
			faultCounts := auditedStore.faultCounts()
			if gotState := readFactValue(context.Background(), memoryStore, types.KeyObservedInstanceState("web-1")); gotState != string(types.InstanceRunning) {
				t.Fatalf("without a failure the path published %q, want running; the sweep proves nothing", gotState)
			}
			checkPublishRule(t, scenario, memoryStore, nodeAgent, auditedStore, factsBefore)
			for _, faultKind := range []sweepFaultKind{faultWriteError, faultLostCompare, faultStateReadError} {
				for faultNumber := 1; faultNumber <= faultCounts[faultKind]; faultNumber++ {
					fault := injectedFault{kind: faultKind, number: faultNumber}
					t.Run(string(faultKind)+" "+strconv.Itoa(faultNumber), func(t *testing.T) {
						memoryStore, nodeAgent, auditedStore, factsBefore := runPublishSweepCase(t, scenario, fault)
						checkPublishRule(t, scenario, memoryStore, nodeAgent, auditedStore, factsBefore)
						checkNextCycleRunningPublish(t, scenario, memoryStore, nodeAgent)
					})
				}
			}
		})
	}
}

// TestStartingPublishIdentifiedByItsTransaction: review round 9 T2. A
// committed state publish (comparing the state revision) of starting counts
// as the intermediate publish only when the next attempted write is the
// host-port overflow; since M266 D1 also when it puts no state.
func TestStartingPublishIdentifiedByItsTransaction(t *testing.T) {
	ctx := context.Background()
	startingPut := store.Op{Type: store.OpPut, Key: types.KeyObservedInstanceState("web-1"), Value: []byte(types.InstanceStarting)}
	ipPut := store.Op{Type: store.OpPut, Key: types.KeyObservedInstanceIP("web-1"), Value: []byte("10.0.0.9")}
	for _, testCase := range []struct {
		name            string   // name is what follows the starting put.
		publishChange   store.Op // publishChange is what the state publish writes.
		nextKey         string   // nextKey is the key the next transaction writes.
		wantWriteNumber int      // wantWriteNumber is the expected starting publish (0: none).
	}{
		{name: "followed by the overflow", publishChange: startingPut, nextKey: types.KeyObservedInstanceHostPortForPort("web-1", fakeContainerPortBase), wantWriteNumber: 1},
		{name: "unchanged state, followed by the overflow", publishChange: ipPut, nextKey: types.KeyObservedInstanceHostPortForPort("web-1", fakeContainerPortBase), wantWriteNumber: 1},
		{name: "a final starting publish", publishChange: startingPut, nextKey: types.KeyObservedInstanceCreatedAt("web-1"), wantWriteNumber: 0},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			memoryStore := store.NewMemoryStore()
			defer memoryStore.Close()
			auditedStore := &auditedInstanceStore{StateStore: memoryStore, nodeID: "node-1"}
			_, _ = auditedStore.Transaction(ctx, []store.Compare{{Key: types.KeyObservedInstanceState("web-1"), Revision: 0}},
				[]store.Op{testCase.publishChange}, nil)
			_, _ = auditedStore.Transaction(ctx, nil, []store.Op{{Type: store.OpPut, Key: testCase.nextKey, Value: []byte("x")}}, nil)
			_, committedWrites := auditedStore.writesCommitted()
			if identifiedWriteNumber := auditedStore.startingPublishWriteNumber(committedWrites); identifiedWriteNumber != testCase.wantWriteNumber {
				t.Errorf("starting publish identified as write %d, want %d", identifiedWriteNumber, testCase.wantWriteNumber)
			}
		})
	}
}

// TestPublishWithoutIPWritesNoIPKeys: M278 D1. An instance whose runtime
// reports no IP (as the process runtime) and that never had ip or
// network/allocation is published running twice: no put or delete of either
// key is written, so the delete of a missing key adds no etcd write (M266).
func TestPublishWithoutIPWritesNoIPKeys(t *testing.T) {
	ctx := context.Background()
	memoryStore := store.NewMemoryStore()
	defer memoryStore.Close()
	auditedStore := newAuditedInstanceStore(t, memoryStore, "node-1", injectedFault{})
	simulatorRuntime := runtime.NewSimulatorRuntime()
	nodeAgent := New("node-1", auditedStore, simulatorRuntime)
	setupInstanceInStore(ctx, memoryStore, "web", "web-1", "node-1", "")
	_ = memoryStore.Delete(ctx, types.KeyObservedInstanceIP("web-1"))
	_ = simulatorRuntime.Start(ctx, runtime.Spec{ID: "web-1", ServiceName: "web", Image: "nginx:1.27"})
	_, _ = memoryStore.Put(ctx, types.KeyObservedInstanceState("web-1"), []byte(types.InstanceRunning))
	_, _ = memoryStore.Put(ctx, types.KeyObservedInstanceNode("web-1"), []byte("node-1"))
	instanceInfo := scannedInstanceInfo(t, ctx, nodeAgent, "web-1")

	for publishNumber := 1; publishNumber <= 2; publishNumber++ {
		nodeAgent.publishRunningInstance(ctx, instanceInfo, "")
	}

	ipKeys := []string{types.KeyObservedInstanceIP("web-1"), types.KeyNetworkAllocation("web-1")}
	_, committedWrites := auditedStore.writesCommitted()
	for _, committedWrite := range committedWrites {
		for _, change := range committedWrite.changes {
			if slices.Contains(ipKeys, change.Key) {
				t.Errorf("write %d changed %s (type %d) for an instance that never had an IP", committedWrite.writeNumber, change.Key, change.Type)
			}
		}
	}
	if gotState := readFactValue(ctx, memoryStore, types.KeyObservedInstanceState("web-1")); gotState != string(types.InstanceRunning) {
		t.Errorf("state = %q after the publishes, want running", gotState)
	}
}

// TestAdoptedInstanceWithUnknownIPKeepsPublishedIP: M278 review round 1 HIGH 1.
// After an unclean agent restart the runtime adopts web-1's running container
// and reports no IP (containerd keeps it only in memory); the agent's next
// cycle publishes it running and must keep its ip and network/allocation.
func TestAdoptedInstanceWithUnknownIPKeepsPublishedIP(t *testing.T) {
	ctx := context.Background()
	memoryStore := store.NewMemoryStore()
	defer memoryStore.Close()
	const publishedIP = "10.100.1.7" // publishedIP is the IP the agent published before its restart.
	simulatorRuntime := runtime.NewSimulatorRuntime()
	_ = simulatorRuntime.Start(ctx, runtime.Spec{ID: "web-1", ServiceName: "web", Image: "test-image:latest"})
	setupInstanceInStore(ctx, memoryStore, "web", "web-1", "node-1", publishedIP)
	_, _ = memoryStore.Put(ctx, types.KeyNetworkAllocation("web-1"), []byte(publishedIP))
	_, _ = memoryStore.Put(ctx, types.KeyObservedInstanceState("web-1"), []byte(types.InstanceRunning))
	_, _ = memoryStore.Put(ctx, types.KeyObservedInstanceNode("web-1"), []byte("node-1"))
	nodeAgent := New("node-1", newAuditedInstanceStore(t, memoryStore, "node-1", injectedFault{}), simulatorRuntime)

	if cycleError := nodeAgent.executeReconciliationCycle(ctx); cycleError != nil {
		t.Fatal(cycleError)
	}

	if gotState := readFactValue(ctx, memoryStore, types.KeyObservedInstanceState("web-1")); gotState != string(types.InstanceRunning) {
		t.Fatalf("state = %q after the cycle, want running (the adopted container published on the running path)", gotState)
	}
	if startedAt := readFactValue(ctx, memoryStore, types.KeyObservedInstanceStartedAt("web-1")); startedAt != "" {
		t.Fatalf("started_at = %q: the agent restarted the container instead of adopting it", startedAt)
	}
	for _, identityKey := range []string{types.KeyObservedInstanceIP("web-1"), types.KeyNetworkAllocation("web-1")} {
		if storedIP := readFactValue(ctx, memoryStore, identityKey); storedIP != publishedIP {
			t.Errorf("%s = %q after the adopted container's publish, want %s kept (the IP is unknown, not gone)", identityKey, storedIP, publishedIP)
		}
	}
}
