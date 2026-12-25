// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/types"
)

// storedConflict returns the node's conflict fact of the volume, false when there is none.
func storedConflict(cluster *exclusiveCluster) (types.VolumeConflict, bool) {
	fact, readError := cluster.store.Get(context.Background(), types.KeyObservedNodeVolumeConflict(volumeGateNodeID, attachRepairVolumeName))
	if readError != nil {
		return types.VolumeConflict{}, false
	}
	return types.DecodeVolumeConflict(fact.Value), true
}

// assertConflictNames fails unless the conflict exists and names exactly the instances.
func assertConflictNames(t *testing.T, cluster *exclusiveCluster, unknownOwner bool, instanceIDs ...string) {
	t.Helper()
	conflict, found := storedConflict(cluster)
	slices.Sort(instanceIDs)
	if !found || !slices.Equal(conflict.Instances, instanceIDs) || conflict.UnknownOwner != unknownOwner {
		t.Errorf("conflict = %+v (stored %v), want one naming %v with unknown owner %v", conflict, found, instanceIDs, unknownOwner)
	}
}

// captureAgentLog collects the log until the test ends.
func captureAgentLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buffer bytes.Buffer
	previousLogger := logging.Default()
	logging.SetDefault(logging.New(&buffer, logging.LevelInfo, logging.FormatHuman))
	t.Cleanup(func() { logging.SetDefault(previousLogger) })
	return &buffer
}

// conflictedPair returns an overlapping pair whose conflict the agent has recorded.
func conflictedPair(t *testing.T) (*exclusiveCluster, *exclusiveNode) {
	t.Helper()
	cluster, node := overlappingPair(t)
	cluster.cycles(t)
	assertConflictNames(t, cluster, false, waitOldID, waitNewID)
	for _, instanceID := range []string{waitOldID, waitNewID} {
		if !reasonNames(cluster.store, instanceID, "conflict", attachRepairVolumeName, waitOldID, waitNewID) {
			t.Errorf("the reason of %s is %q, want the conflict", instanceID, cluster.value(types.KeyObservedInstanceStatusReason(instanceID)))
		}
	}
	return cluster, node
}

// TestVolumeConflictIsNotClearedSilently: spec persistent-volumes, "Not resolved". The agent has no time
// limit to test: nothing in the conflict depends on a clock.
func TestVolumeConflictIsNotClearedSilently(t *testing.T) {
	cluster, _ := conflictedPair(t)
	node := cluster.restartAgent(t, volumeGateNodeID)
	node.runtime.setMountsError(errors.New("runtime does not answer"))
	cluster.cycles(t)
	assertConflictNames(t, cluster, false, waitOldID, waitNewID)

	node.runtime.setMountsError(nil)
	node.runtime.pause(waitOldID) // a paused container still has the volume
	cluster.restartAgent(t, volumeGateNodeID)
	cluster.cycles(t)
	assertConflictNames(t, cluster, false, waitOldID, waitNewID)
}

// TestVolumeConflictResolvedExplicitly: spec persistent-volumes, the administrator's three ways. The kept
// instance is never stopped, and the other never has the volume again while the first has it.
func TestVolumeConflictResolvedExplicitly(t *testing.T) {
	for _, testCase := range []struct {
		name    string                                                             // name of the case
		resolve func(t *testing.T, cluster *exclusiveCluster, node *exclusiveNode) // resolve is the administrator's act
		restart bool                                                               // restart replaces the agent before the act
		second  string                                                             // second is the service of the second instance
	}{
		{name: "scaled_down", second: exclusiveService,
			resolve: func(t *testing.T, cluster *exclusiveCluster, _ *exclusiveNode) {
				removePlacementOf(t, cluster.store, volumeGateNodeID, waitNewID)
			}},
		{name: "volume_removed", second: ownershipOtherService,
			resolve: func(t *testing.T, cluster *exclusiveCluster, node *exclusiveNode) {
				declarationKey := types.KeyDesiredServiceVolume(ownershipOtherService, attachRepairVolumeName)
				if deleteError := cluster.store.Delete(context.Background(), declarationKey); deleteError != nil {
					t.Fatal(deleteError)
				}
				node.runtime.exit(waitNewID)
			}},
		{name: "only_restarted", second: exclusiveService,
			resolve: func(_ *testing.T, _ *exclusiveCluster, node *exclusiveNode) { node.runtime.exit(waitNewID) }},
		{name: "one_ends_after_agent_restart", second: exclusiveService, restart: true,
			resolve: func(_ *testing.T, _ *exclusiveCluster, node *exclusiveNode) { node.runtime.exit(waitNewID) }},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			cluster := newExclusiveCluster(t, true, volumeGateNodeID)
			ensureDirectory(t, cluster.hostPath())
			node := cluster.nodes[volumeGateNodeID]
			for instanceID, service := range map[string]string{waitOldID: exclusiveService, waitNewID: testCase.second} {
				cluster.place(t, instanceID, service)
				node.startContainerDirectly(t, instanceID, cluster.hostPath())
			}
			plantRecordClaimedBy(t, cluster.store, types.VolumeAttached, volumeGateNodeID, waitOldID, cluster.hostPath(), types.VolumeLocalityNode)
			cluster.cycles(t)
			assertConflictNames(t, cluster, false, waitOldID, waitNewID)
			if testCase.restart {
				node = cluster.restartAgent(t, volumeGateNodeID)
				cluster.cycles(t)
			}
			logged := captureAgentLog(t)

			testCase.resolve(t, cluster, node)
			cluster.cycles(t)

			if conflict, found := storedConflict(cluster); found {
				t.Errorf("the conflict is still there: %+v", conflict)
			}
			if !strings.Contains(logged.String(), "volume conflict ended") || !strings.Contains(logged.String(), "at most one container") {
				t.Error("the end of the conflict is not logged with its cause")
			}
			if _, plainStops := node.runtime.stopsOf(waitOldID); !node.runtime.isRunning(waitOldID) || plainStops != 0 {
				t.Error("the kept instance was interrupted")
			}
			if testCase.second == exclusiveService && node.runtime.startCount(waitNewID) != 1 {
				t.Error("the other instance got the volume again")
			}
			if reasonNames(cluster.store, waitOldID, "conflict") {
				t.Errorf("the kept instance still shows %q", cluster.value(types.KeyObservedInstanceStatusReason(waitOldID)))
			}
		})
	}
}

// TestThirdContainerNeverStartsDuringConflict: by restart of an ended one, by scale-up and by rollout, with
// the real controllers and an agent restart. No container starts while another has the volume.
func TestThirdContainerNeverStartsDuringConflict(t *testing.T) {
	for _, testCase := range []struct {
		name   string                                                             // name of the case
		change func(t *testing.T, cluster *exclusiveCluster, node *exclusiveNode) // change asks for a further container
	}{
		{name: "restart", change: func(_ *testing.T, _ *exclusiveCluster, node *exclusiveNode) { node.runtime.exit(waitOldID) }},
		{name: "scale_up", change: func(t *testing.T, cluster *exclusiveCluster, _ *exclusiveNode) {
			cluster.put(t, types.KeyEffectiveServiceInstances(exclusiveService), "3")
			cluster.place(t, waitThirdID, exclusiveService)
		}},
		{name: "rollout", change: func(t *testing.T, cluster *exclusiveCluster, _ *exclusiveNode) {
			cluster.put(t, types.KeyDesiredServiceImage(exclusiveService), exclusiveNewImage)
		}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			cluster, node := conflictedPair(t)
			cluster.put(t, types.KeyEffectiveServiceInstances(exclusiveService), "2")
			testCase.change(t, cluster, node)
			cluster.settle(t)
			cluster.restartAgent(t, volumeGateNodeID)
			cluster.settle(t)

			intervals := cluster.recorder.snapshot()
			for laterIndex := 2; laterIndex < len(intervals); laterIndex++ {
				for earlierIndex := range laterIndex {
					if intervals[laterIndex].overlaps(&intervals[earlierIndex]) {
						t.Errorf("%s started while %s had the volume", intervals[laterIndex].describe(), intervals[earlierIndex].describe())
					}
				}
			}
		})
	}
}

// TestTwoCandidatesInOneCycle: two instances placed at once on a released volume. The first claim wins by the
// ordinary transaction and the other waits.
func TestTwoCandidatesInOneCycle(t *testing.T) {
	cluster := newExclusiveCluster(t, true, volumeGateNodeID)
	cluster.place(t, waitOldID, exclusiveService)
	cluster.place(t, waitNewID, exclusiveService)
	cluster.cycles(t)

	if open := cluster.recorder.running(); len(open) != 1 {
		t.Errorf("%d containers run with the volume, want 1", len(open))
	}
	cluster.recorder.assertNoOverlap(t)
}

// TestRebootStartsRecordedOwner: after a machine reboot no container has a process, so none uses the volume
// and only the recorded owner starts.
func TestRebootStartsRecordedOwner(t *testing.T) {
	cluster, node := overlappingPair(t)
	node.runtime.exit(waitOldID)
	node.runtime.exit(waitNewID)
	plantRecordClaimedBy(t, cluster.store, types.VolumeAttached, volumeGateNodeID, waitNewID, cluster.hostPath(), types.VolumeLocalityNode)
	cluster.restartAgent(t, volumeGateNodeID)
	cluster.cycles(t)

	if !node.runtime.isRunning(waitNewID) || node.runtime.isRunning(waitOldID) {
		t.Errorf("owner running %v, other running %v; want only the owner", node.runtime.isRunning(waitNewID), node.runtime.isRunning(waitOldID))
	}
	if reason := cluster.value(types.KeyObservedInstanceStatusReason(waitOldID)); !strings.Contains(reason, waitNewID) {
		t.Errorf("the other instance's reason is %q, want it to name the owner", reason)
	}
}

// TestUnconfirmedTeardownKeepsEverything: a stale container whose removal fails or is only claimed keeps its
// claim and its state; the stop is tried again each cycle.
func TestUnconfirmedTeardownKeepsEverything(t *testing.T) {
	for _, falseSuccess := range []bool{false, true} {
		t.Run(map[bool]string{false: "stop_fails", true: "false_success"}[falseSuccess], func(t *testing.T) {
			cluster, node := runningOldInstance(t)
			if falseSuccess {
				node.runtime.setFalseSuccess(waitOldID, true)
			} else {
				node.runtime.failStopOf(waitOldID, errStopRefused)
			}
			stateBefore := cluster.value(types.KeyObservedInstanceState(waitOldID))
			removePlacementOf(t, cluster.store, volumeGateNodeID, waitOldID)
			cluster.cycles(t)

			if state := cluster.value(types.KeyObservedInstanceState(waitOldID)); state != stateBefore {
				t.Errorf("state %q was published for a container that is still there, want %q kept", state, stateBefore)
			}
			assertRecordIs(t, cluster.store, types.VolumeDetaching, volumeGateNodeID, waitOldID, cluster.hostPath())
			gracePeriods, _ := node.runtime.stopsOf(waitOldID)
			if len(gracePeriods) < 2 {
				t.Errorf("%d stops, want one per cycle", len(gracePeriods))
			}
			node.runtime.setFalseSuccess(waitOldID, false)
			node.runtime.failStopOf(waitOldID, nil)
			cluster.cycles(t)
			assertReleasedRecord(t, cluster.store, cluster.hostPath())
		})
	}
}

// TestUnconfirmedRestartStopStartsNothing: the stop of a replacement, a config reload and a resize. Until the
// removal is confirmed nothing starts, also when the stop only claims success.
func TestUnconfirmedRestartStopStartsNothing(t *testing.T) {
	paths := map[string]func(t *testing.T, cluster *exclusiveCluster, node *exclusiveNode){
		"new_image": func(t *testing.T, cluster *exclusiveCluster, _ *exclusiveNode) {
			cluster.put(t, types.KeyDerivedInstanceImage(waitOldID), exclusiveNewImage)
		},
		"config_change": func(t *testing.T, cluster *exclusiveCluster, _ *exclusiveNode) {
			cluster.put(t, types.KeyDesiredServiceConfigEnv(exclusiveService, "MODE"), "other")
		},
		"resize": func(t *testing.T, cluster *exclusiveCluster, node *exclusiveNode) {
			node.runtime.resizeUnsupported = true
			cluster.put(t, types.KeyDesiredServiceResourcesCPU(exclusiveService), "200m")
			cluster.cycles(t)
			cluster.put(t, types.KeyDesiredServiceResourcesCPU(exclusiveService), "300m")
		},
	}
	for name, change := range paths {
		t.Run(name, func(t *testing.T) {
			cluster, node := runningOldInstance(t)
			node.runtime.setFalseSuccess(waitOldID, true)
			change(t, cluster, node)
			cluster.cycles(t)

			if starts := node.runtime.startCount(waitOldID); starts != 1 || !node.runtime.isRunning(waitOldID) {
				t.Errorf("starts %d, running %v: want the old container untouched", starts, node.runtime.isRunning(waitOldID))
			}
			if gracePeriods, _ := node.runtime.stopsOf(waitOldID); len(gracePeriods) == 0 {
				t.Error("no stop was tried")
			}
			node.runtime.setFalseSuccess(waitOldID, false)
			cluster.cycles(t)
			if starts := node.runtime.startCount(waitOldID); starts != 2 {
				t.Errorf("starts %d after the stop worked, want 2", starts)
			}
			cluster.recorder.assertNoOverlap(t)
		})
	}
}

// TestUnreadableStateKeepsGracePeriod: an unwanted container whose process state cannot be read is stopped
// like a running one.
func TestUnreadableStateKeepsGracePeriod(t *testing.T) {
	cluster, node := runningOldInstance(t)
	node.runtime.setStateUnknown(waitOldID)
	removePlacementOf(t, cluster.store, volumeGateNodeID, waitOldID)
	cluster.cycles(t)

	gracePeriods, plainStops := node.runtime.stopsOf(waitOldID)
	if len(gracePeriods) != 1 || gracePeriods[0] != exclusiveStopGracePeriod || plainStops != 0 {
		t.Errorf("graceful stops %v and %d immediate stops, want one of %s", gracePeriods, plainStops, exclusiveStopGracePeriod)
	}
}

// TestClaimRefusedWhenInstanceReplacedDuringCycle: the server replaces the instance between the mount check
// and the claim. The claim is refused and the replaced instance does not start.
func TestClaimRefusedWhenInstanceReplacedDuringCycle(t *testing.T) {
	fixture := newOwnershipFixture(t)
	ownedNode := newOwnershipNode(t, volumeGateNodeID, fixture.memoryStore, fixture.events, true)
	interceptor := newCommitInterceptor(isCommitPuttingState(attachRepairVolumeName, types.VolumeAttached, ownershipFirstInstanceID), func() error {
		removePlacementOf(t, fixture.memoryStore, volumeGateNodeID, ownershipFirstInstanceID)
		seedOwnershipInstance(t, fixture.memoryStore, ownershipReplacementInstanceID, volumeGateServiceName, volumeGateNodeID)
		return nil
	})
	ownedNode.faultStore.setBeforeTransaction(interceptor.hook)

	ownedNode.startInstance(t, ownershipReplacementInstanceID)

	if !interceptor.hasFired() || ownedNode.ownedRuntime.startCount(ownershipFirstInstanceID) != 0 {
		t.Errorf("interceptor fired %v, replaced instance started %d times, want true and 0",
			interceptor.hasFired(), ownedNode.ownedRuntime.startCount(ownershipFirstInstanceID))
	}
}
