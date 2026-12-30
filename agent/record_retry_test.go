// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// record_retry_test.go checks that a record which fails after an agent start is made good before anything is
// started, within a bound (M379 D5).
package agent

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// storeFault says what a faultyStore does with a call.
type storeFault int

const (
	answer storeFault = iota // answer passes the call on.
	refuse                   // refuse fails it at once.
	hang                     // hang answers nothing until the context ends.
)

// faultyStore fails or hangs chosen reads and transactions.
type faultyStore struct {
	store.StateStore
	mutex *sync.Mutex                             // mutex guards calls.
	calls map[string]int                          // calls counts them per "operation key".
	fault func(call string, count int) storeFault // fault decides for the count-th such call.
}

// apply counts the call and fails or hangs it.
func (faulty faultyStore) apply(ctx context.Context, call string) error {
	faulty.mutex.Lock()
	faulty.calls[call]++
	fault := faulty.fault(call, faulty.calls[call])
	faulty.mutex.Unlock()
	switch fault {
	case refuse:
		return errors.New("store failed")
	case hang:
		<-ctx.Done()
		return ctx.Err()
	}
	return nil
}

// Get reads unless the fault says otherwise.
func (faulty faultyStore) Get(ctx context.Context, key string) (*store.Fact, error) {
	if faultError := faulty.apply(ctx, "get "+key); faultError != nil {
		return nil, faultError
	}
	return faulty.StateStore.Get(ctx, key)
}

// Transaction commits unless the fault says otherwise; it is named after each key it puts.
func (faulty faultyStore) Transaction(ctx context.Context, compares []store.Compare, onSuccess []store.Op, onFailure []store.Op) (bool, error) {
	for _, operation := range onSuccess {
		if faultError := faulty.apply(ctx, "put "+operation.Key); faultError != nil {
			return false, faultError
		}
	}
	return faulty.StateStore.Transaction(ctx, compares, onSuccess, onFailure)
}

// restartedWithoutContainers is a node whose agent starts anew with its containers gone, two instances of a
// service with an init step among them; the victim is recorded after the one that is started first.
type restartedWithoutContainers struct {
	cluster   *exclusiveCluster // cluster is the whole cluster.
	node      *exclusiveNode    // node is the restarted node-1.
	victim    string            // victim is the instance whose record fails.
	firstStep time.Duration     // firstStep is when the first init step or start began, from began.
	steps     int               // steps counts them.
	began     time.Time         // began is when the node was set up.
}

// restartWithFault sets the node up; fault says which store calls of the agent fail, given the victim.
func restartWithFault(t *testing.T, fault func(run *restartedWithoutContainers, call string, count int) storeFault) *restartedWithoutContainers {
	t.Helper()
	cluster := restartCluster(t, "4", false, true)
	ids := instancesOn(t, cluster, "node-1")
	cluster.put(t, types.KeyDesiredServiceInitStep(exclusiveService, 0), "")
	cluster.put(t, types.KeyDesiredServiceInitStepExec(exclusiveService, 0), "true")
	removeContainers(t, cluster.nodes["node-1"], ids)
	run := &restartedWithoutContainers{cluster: cluster, node: cluster.restartAgent(t, "node-1"), victim: ids[1]}
	faulty := faultyStore{StateStore: cluster.store, mutex: &sync.Mutex{}, calls: map[string]int{},
		fault: func(call string, count int) storeFault { return fault(run, call, count) }}
	run.node.nodeAgent.store = faulty
	run.node.nodeAgent.instanceFacts.factStore = faulty
	run.node.nodeAgent.runtime = startHookRuntime{intervalRuntime: run.node.runtime, hook: func(string) {
		if run.steps++; run.steps == 1 {
			run.firstStep = time.Since(run.began)
		}
	}}
	run.began = time.Now()
	return run
}

// assertVictimPending fails unless the victim is pending with the after-start reason and has no endpoint.
func (run *restartedWithoutContainers) assertVictimPending(t *testing.T, moment string) {
	t.Helper()
	assertPending(t, run.cluster, []string{run.victim}, wantStartReason, moment)
	run.cluster.publishNetwork(t)
	if left := endpointedOf(run.cluster.store, []string{run.victim}); len(left) != 0 {
		t.Errorf("%s: %v still has an endpoint", moment, left)
	}
}

// TestFailedRecordIsRetriedBeforeAnyStart: spec service-traffic, "Another instance's init step runs": also when
// a read or write of the record fails once, the instance is pending before the first step begins.
func TestFailedRecordIsRetriedBeforeAnyStart(t *testing.T) {
	for name, testCase := range map[string]struct {
		call  func(victim string) string // call is what fails.
		fails []int                      // fails lists which of those calls fail.
	}{
		"both_incarnation_reads": {fails: []int{1, 2}, call: func(id string) string { return "get " + types.KeyDerivedInstanceIncarnation(id) }},
		"recording_incarnation":  {fails: []int{2}, call: func(id string) string { return "get " + types.KeyDerivedInstanceIncarnation(id) }},
		"state_reads":            {fails: []int{1, 2}, call: func(id string) string { return "get " + types.KeyObservedInstanceState(id) }},
		"placement_read":         {fails: []int{1}, call: func(id string) string { return "get " + types.KeyPlacementNodeInstance("node-1", id) }},
		"transaction":            {fails: []int{1}, call: func(id string) string { return "put " + types.KeyObservedInstanceState(id) }},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				run := restartWithFault(t, func(run *restartedWithoutContainers, call string, count int) storeFault {
					if call == testCase.call(run.victim) && slices.Contains(testCase.fails, count) {
						return refuse
					}
					return answer
				})
				checked := false
				hooked := run.node.nodeAgent.runtime.(startHookRuntime)
				run.node.nodeAgent.runtime = startHookRuntime{intervalRuntime: run.node.runtime, hook: func(step string) {
					hooked.hook(step)
					if !checked {
						checked = true
						run.assertVictimPending(t, step)
					}
				}}

				runVolumeGateCycles(t, run.node.nodeAgent, 1)

				if !checked || !run.node.nodeAgent.containerlessRecorded {
					t.Errorf("a step began %v, first pass complete %v, want both", checked, run.node.nodeAgent.containerlessRecorded)
				}
			})
		})
	}
}

// TestFailedRecordHoldsStartsNoLongerThanTheLimit: while the store keeps failing or hanging for one instance,
// the others start after the limit, the pass stays open and a later cycle records the instance.
func TestFailedRecordHoldsStartsNoLongerThanTheLimit(t *testing.T) {
	for name, fault := range map[string]storeFault{"failing": refuse, "hanging": hang} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var logged bytes.Buffer
				previous := logging.Default()
				logging.SetDefault(logging.New(&logged, logging.LevelWarn, logging.FormatHuman))
				defer logging.SetDefault(previous)
				broken := true
				run := restartWithFault(t, func(run *restartedWithoutContainers, call string, count int) storeFault {
					switch {
					case !broken || call != "get "+types.KeyDerivedInstanceIncarnation(run.victim):
						return answer
					case count <= 2: // the scan's and the first record's fail at once; a retry may hang
						return refuse
					}
					return fault
				})

				runVolumeGateCycles(t, run.node.nodeAgent, 1)

				if run.steps == 0 || run.firstStep < 5*time.Second || run.firstStep > 5500*time.Millisecond {
					t.Errorf("%d steps, the first after %s, want after 5 s", run.steps, run.firstStep)
				}
				if run.node.nodeAgent.containerlessRecorded ||
					run.cluster.value(types.KeyObservedInstanceState(run.victim)) != string(types.InstanceRunning) {
					t.Error("want the pass open and the instance untouched")
				}
				if got := strings.Count(logged.String(), "could not be recorded as pending"); got != 1 ||
					!strings.Contains(logged.String(), "instances=1") {
					t.Errorf("%d warnings in %q, want one naming 1 instance", got, logged.String())
				}
				broken = false
				written := []string{}
				run.node.nodeAgent.store = writeRecordingStore{StateStore: run.cluster.store, written: &written}
				run.node.nodeAgent.instanceFacts.factStore = run.node.nodeAgent.store
				runVolumeGateCycles(t, run.node.nodeAgent, 1)
				if want := types.KeyObservedInstanceStatusReason(run.victim) + "=" + wantStartReason; !slices.Contains(written, want) ||
					!run.node.nodeAgent.containerlessRecorded {
					t.Errorf("later cycle: written %v, want %s and the pass complete", written, want)
				}
			})
		})
	}
}

// TestRetryEndsWithTheAgent: the agent's context ending while a retry hangs ends the retries at once.
func TestRetryEndsWithTheAgent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var logged bytes.Buffer
		previous := logging.Default()
		logging.SetDefault(logging.New(&logged, logging.LevelWarn, logging.FormatHuman))
		defer logging.SetDefault(previous)
		run := restartWithFault(t, func(run *restartedWithoutContainers, call string, count int) storeFault {
			if call != "get "+types.KeyDerivedInstanceIncarnation(run.victim) {
				return answer
			}
			if count <= 2 {
				return refuse
			}
			return hang
		})
		ctx, stopAgent := context.WithCancel(context.Background())
		defer stopAgent()
		time.AfterFunc(time.Second, stopAgent)

		_ = run.node.nodeAgent.executeReconciliationCycle(ctx)

		if elapsed := time.Since(run.began); elapsed != time.Second {
			t.Errorf("the cycle took %s, want it to end with the agent after 1 s", elapsed)
		}
		if strings.Contains(logged.String(), "could not be recorded as pending") {
			t.Errorf("logged %q, want no give-up warning at a stop", logged.String())
		}
	})
}

// TestPlacementGoneIsNoFailure: an instance whose placement is deleted between the scan and its record is not
// retried and does not keep the first pass open.
func TestPlacementGoneIsNoFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := restartWithFault(t, func(run *restartedWithoutContainers, call string, count int) storeFault {
			if call == "get "+types.KeyPlacementNodeInstance("node-1", run.victim) && count == 1 {
				if deleteError := types.DeletePlacement(context.Background(), run.cluster.store, "node-1", run.victim); deleteError != nil {
					t.Error(deleteError)
				}
			}
			return answer
		})

		runVolumeGateCycles(t, run.node.nodeAgent, 1)

		if run.steps == 0 || run.firstStep != 0 || !run.node.nodeAgent.containerlessRecorded {
			t.Errorf("%d steps, the first after %s, pass complete %v, want no delay and complete",
				run.steps, run.firstStep, run.node.nodeAgent.containerlessRecorded)
		}
	})
}
