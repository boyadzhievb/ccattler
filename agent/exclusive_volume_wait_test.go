// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/types"
)

const (
	// waitOldID and waitNewID are the old instance and its replacement in the waiting tests.
	waitOldID = "db-aaaa"
	waitNewID = "db-bbbb"

	// waitThirdID is a further instance of the service.
	waitThirdID = "db-cccc"

	// waitForeignID names a container the store knows nothing about.
	waitForeignID = "ghost-1"
)

// errStopRefused is the error of a runtime that cannot remove a container.
var errStopRefused = errors.New("stop refused")

// runningOldInstance returns a one-node cluster where the old instance runs with the node-local volume.
func runningOldInstance(t *testing.T) (*exclusiveCluster, *exclusiveNode) {
	t.Helper()
	cluster := newExclusiveCluster(t, true, volumeGateNodeID)
	cluster.place(t, waitOldID, exclusiveService)
	node := cluster.cycles(t)
	if !node.runtime.isRunning(waitOldID) {
		t.Fatal("setup: the old instance does not run")
	}
	return cluster, node
}

// replaceOldInstance removes the old instance's placement and places the replacement.
func replaceOldInstance(t *testing.T, cluster *exclusiveCluster) {
	t.Helper()
	removePlacementOf(t, cluster.store, volumeGateNodeID, waitOldID)
	cluster.place(t, waitNewID, exclusiveService)
}

// TestAgentSecondInstanceWaitsForExclusiveVolume: spec persistent-volumes, "Two instances that both belong
// on the node".
func TestAgentSecondInstanceWaitsForExclusiveVolume(t *testing.T) {
	cluster, node := runningOldInstance(t)
	cluster.place(t, waitNewID, exclusiveService)
	cluster.cycles(t)

	cluster.assertNeverStarted(t, waitNewID, attachRepairVolumeName, waitOldID)
	cluster.recorder.assertNoOverlap(t)
	if !node.runtime.isRunning(waitOldID) {
		t.Error("the first instance does not keep running")
	}
}

// TestAgentReplacementClaimsAttachmentAfterOldStops: spec volume-attachment, "The replacement claims after
// the old instance stopped".
func TestAgentReplacementClaimsAttachmentAfterOldStops(t *testing.T) {
	cluster, node := runningOldInstance(t)
	node.runtime.failStopOf(waitOldID, errStopRefused)
	recordBefore := snapshotVolumeRecord(t, cluster.store, attachRepairVolumeName)
	replaceOldInstance(t, cluster)
	cluster.cycles(t)

	cluster.assertNeverStarted(t, waitNewID, attachRepairVolumeName, waitOldID)
	if claimant := cluster.value(types.KeyObservedVolumeInstance(attachRepairVolumeName)); claimant == waitNewID {
		t.Error("the record names the replacement while the old container runs")
	}

	node.runtime.failStopOf(waitOldID, nil)
	cluster.cycles(t)
	assertRecordIs(t, cluster.store, types.VolumeAttached, volumeGateNodeID, waitNewID, cluster.hostPath())
	assertRecordKeysUnchangedExcept(t, recordBefore, snapshotVolumeRecord(t, cluster.store, attachRepairVolumeName),
		types.KeyObservedVolumeInstance(attachRepairVolumeName))
	if mounts := node.runtime.lastStartedVolumeMounts(waitNewID); mounts[cluster.hostPath()] != exclusiveMountPath {
		t.Errorf("the replacement started with mounts %v, want %s", mounts, cluster.hostPath())
	}
	cluster.recorder.assertNoOverlap(t)
}

// TestAgentWaitsForVolumeUntilOldContainerIsGone: spec persistent-volumes, "The old container cannot be
// stopped", "The stop reports success, but the container is still there" and "Containers the store does not
// know" and "The runtime cannot be asked".
func TestAgentWaitsForVolumeUntilOldContainerIsGone(t *testing.T) {
	for _, testCase := range []struct {
		name    string                                                                    // name of the case
		arrange func(t *testing.T, cluster *exclusiveCluster, node *exclusiveNode) string // arrange returns the blocking instance
		release func(t *testing.T, cluster *exclusiveCluster, node *exclusiveNode)        // release ends the blocking container
	}{
		{name: "stop_fails",
			arrange: func(t *testing.T, cluster *exclusiveCluster, node *exclusiveNode) string {
				node.runtime.failStopOf(waitOldID, errStopRefused)
				replaceOldInstance(t, cluster)
				return waitOldID
			},
			release: func(_ *testing.T, _ *exclusiveCluster, node *exclusiveNode) { node.runtime.failStopOf(waitOldID, nil) }},
		{name: "false_success",
			arrange: func(t *testing.T, cluster *exclusiveCluster, node *exclusiveNode) string {
				node.runtime.setFalseSuccess(waitOldID, true)
				replaceOldInstance(t, cluster)
				return waitOldID
			},
			release: func(_ *testing.T, _ *exclusiveCluster, node *exclusiveNode) {
				node.runtime.setFalseSuccess(waitOldID, false)
			}},
		{name: "no_store_facts",
			arrange: func(t *testing.T, cluster *exclusiveCluster, node *exclusiveNode) string {
				removePlacementOf(t, cluster.store, volumeGateNodeID, waitOldID)
				node.runtime.exit(waitOldID)
				cluster.cycles(t)
				node.runtime.failStopOf(waitForeignID, errStopRefused)
				node.startContainerDirectly(t, waitForeignID, cluster.hostPath())
				cluster.place(t, waitNewID, exclusiveService)
				return waitForeignID
			},
			release: func(_ *testing.T, _ *exclusiveCluster, node *exclusiveNode) {
				node.runtime.failStopOf(waitForeignID, nil)
			}},
		{name: "other_service",
			arrange: func(t *testing.T, cluster *exclusiveCluster, _ *exclusiveNode) string {
				removePlacementOf(t, cluster.store, volumeGateNodeID, waitOldID)
				cluster.cycles(t)
				cluster.place(t, "web-1111", ownershipOtherService)
				cluster.cycles(t)
				cluster.place(t, waitNewID, exclusiveService)
				return "web-1111"
			},
			release: func(t *testing.T, cluster *exclusiveCluster, _ *exclusiveNode) {
				removePlacementOf(t, cluster.store, volumeGateNodeID, "web-1111")
			}},
		{name: "undeclared_mount",
			arrange: func(t *testing.T, cluster *exclusiveCluster, _ *exclusiveNode) string {
				removePlacementOf(t, cluster.store, volumeGateNodeID, waitOldID)
				cluster.cycles(t)
				cluster.place(t, "web-1111", ownershipOtherService)
				cluster.cycles(t)
				declarationKey := types.KeyDesiredServiceVolume(ownershipOtherService, attachRepairVolumeName)
				if deleteError := cluster.store.Delete(context.Background(), declarationKey); deleteError != nil {
					t.Fatal(deleteError)
				}
				cluster.place(t, waitNewID, exclusiveService)
				return "web-1111"
			},
			release: func(t *testing.T, cluster *exclusiveCluster, _ *exclusiveNode) {
				removePlacementOf(t, cluster.store, volumeGateNodeID, "web-1111")
			}},
		{name: "paused",
			arrange: func(t *testing.T, cluster *exclusiveCluster, node *exclusiveNode) string {
				node.runtime.failStopOf(waitOldID, errStopRefused)
				node.runtime.pause(waitOldID)
				replaceOldInstance(t, cluster)
				return waitOldID
			},
			release: func(_ *testing.T, _ *exclusiveCluster, node *exclusiveNode) { node.runtime.failStopOf(waitOldID, nil) }},
		{name: "mounts_unreadable",
			arrange: func(t *testing.T, cluster *exclusiveCluster, node *exclusiveNode) string {
				removePlacementOf(t, cluster.store, volumeGateNodeID, waitOldID)
				cluster.cycles(t)
				node.runtime.setMountsError(errors.New("runtime does not answer"))
				cluster.place(t, waitNewID, exclusiveService)
				return ""
			},
			release: func(_ *testing.T, _ *exclusiveCluster, node *exclusiveNode) { node.runtime.setMountsError(nil) }},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			cluster, node := runningOldInstance(t)
			blockingID := testCase.arrange(t, cluster, node)
			cluster.cycles(t)

			cluster.assertNeverStarted(t, waitNewID, attachRepairVolumeName, blockingID)
			cluster.recorder.assertNoOverlap(t)

			testCase.release(t, cluster, node)
			cluster.cycles(t)
			if !node.runtime.isRunning(waitNewID) {
				t.Error("the replacement does not start once the blocking container is gone")
			}
			cluster.recorder.assertNoOverlap(t)
		})
	}
}

// TestReplacementNeverBypassesVolumeOwnership: spec persistent-volumes, "Replacement decided, volume still in
// use". The case after a confirmed node loss needs M356's confirmation and is added with it.
func TestReplacementNeverBypassesVolumeOwnership(t *testing.T) {
	t.Run("failure_replacement", func(t *testing.T) {
		cluster, node := runningOldInstance(t)
		cluster.put(t, types.KeyObservedInstanceState(waitOldID), string(types.InstanceFailed))
		node.runtime.failStopOf(waitOldID, errStopRefused)
		cluster.place(t, waitNewID, exclusiveService)
		cluster.cycles(t)

		cluster.assertNeverStarted(t, waitNewID, attachRepairVolumeName, waitOldID)
		cluster.recorder.assertNoOverlap(t)
		node.runtime.failStopOf(waitOldID, nil)
		cluster.cycles(t)
		if !node.runtime.isRunning(waitNewID) {
			t.Error("the replacement does not start once the volume is free")
		}
	})
	t.Run("ordinal_takeover", func(t *testing.T) {
		cluster := newExclusiveCluster(t, true, volumeGateNodeID)
		ensureDirectory(t, cluster.hostPath())
		node := cluster.nodes[volumeGateNodeID]
		node.runtime.failStopOf(waitForeignID, errStopRefused)
		node.startContainerDirectly(t, waitForeignID, cluster.hostPath())
		cluster.place(t, "db-0", exclusiveService)
		cluster.cycles(t)

		cluster.assertNeverStarted(t, "db-0", attachRepairVolumeName, waitForeignID)
		cluster.recorder.assertNoOverlap(t)
		node.runtime.failStopOf(waitForeignID, nil)
		cluster.cycles(t)
		if !node.runtime.isRunning("db-0") {
			t.Error("the ordinal does not start once the volume is free")
		}
	})
	t.Run("claimed_by_another_node", func(t *testing.T) {
		cluster := newExclusiveCluster(t, false, volumeGateNodeID)
		plantRecordClaimedBy(t, cluster.store, types.VolumeAttached, attachmentOtherNodeID, waitOldID,
			ownershipSimulatorMountPath, types.VolumeLocalityNetwork)
		cluster.place(t, waitNewID, exclusiveService)
		cluster.cycles(t)

		cluster.assertNeverStarted(t, waitNewID, attachRepairVolumeName, attachmentOtherNodeID)
	})
}

// overlappingPair returns a one-node cluster with two placed instances whose containers both already have the
// volume, as an earlier version left them, and a record that names the first.
func overlappingPair(t *testing.T) (*exclusiveCluster, *exclusiveNode) {
	t.Helper()
	cluster := newExclusiveCluster(t, true, volumeGateNodeID)
	ensureDirectory(t, cluster.hostPath())
	node := cluster.nodes[volumeGateNodeID]
	for _, instanceID := range []string{waitOldID, waitNewID} {
		cluster.place(t, instanceID, exclusiveService)
		node.startContainerDirectly(t, instanceID, cluster.hostPath())
	}
	plantRecordClaimedBy(t, cluster.store, types.VolumeAttached, volumeGateNodeID, waitOldID, cluster.hostPath(),
		types.VolumeLocalityNode)
	return cluster, node
}

// TestExistingOverlapIsReportedAndKept: spec persistent-volumes, "Two containers outlive the agent" and "One
// of the two ends by itself". The display in "cca get volumes" is TestVolumeListNamesContendedExclusiveVolumes.
func TestExistingOverlapIsReportedAndKept(t *testing.T) {
	assertBothKept := func(t *testing.T, node *exclusiveNode) {
		t.Helper()
		for _, instanceID := range []string{waitOldID, waitNewID} {
			if _, plainStops := node.runtime.stopsOf(instanceID); !node.runtime.isRunning(instanceID) || plainStops != 0 {
				t.Errorf("instance %s of the existing overlap was stopped", instanceID)
			}
		}
	}
	t.Run("kept", func(t *testing.T) {
		cluster, node := overlappingPair(t)
		cluster.cycles(t)
		assertBothKept(t, node)
		assertConflictNames(t, cluster, false, waitOldID, waitNewID)
	})
	t.Run("third_waits", func(t *testing.T) {
		cluster, node := overlappingPair(t)
		cluster.cycles(t)
		cluster.place(t, waitThirdID, exclusiveService)
		cluster.cycles(t)

		assertBothKept(t, node)
		cluster.assertNeverStarted(t, waitThirdID, attachRepairVolumeName)
	})
	t.Run("exited_one_waits", func(t *testing.T) {
		cluster, node := overlappingPair(t)
		cluster.cycles(t)
		node.runtime.exit(waitOldID)
		cluster.cycles(t)

		if starts := node.runtime.startCount(waitOldID); starts != 1 {
			t.Errorf("the exited instance was started again: %d starts, want the 1 of the setup", starts)
		}
		if !reasonNames(cluster.store, waitOldID, waitNewID) {
			t.Errorf("the reason of the exited instance is %q, want it to name %s",
				cluster.value(types.KeyObservedInstanceStatusReason(waitOldID)), waitNewID)
		}
	})
}

// TestUpgradeStartsOnlyRecordedVolumeOwner: spec persistent-volumes, "The documented upgrade" and "No
// recorded owner".
func TestUpgradeStartsOnlyRecordedVolumeOwner(t *testing.T) {
	t.Run("named", func(t *testing.T) {
		cluster := newExclusiveCluster(t, true, volumeGateNodeID)
		ensureDirectory(t, cluster.hostPath())
		cluster.place(t, waitOldID, exclusiveService)
		cluster.place(t, waitNewID, exclusiveService)
		// The owner is deliberately not the lowest ID.
		plantRecordClaimedBy(t, cluster.store, types.VolumeAttached, volumeGateNodeID, waitNewID, cluster.hostPath(),
			types.VolumeLocalityNode)
		node := cluster.cycles(t)

		if !node.runtime.isRunning(waitNewID) {
			t.Error("the recorded owner does not run")
		}
		cluster.assertNeverStarted(t, waitOldID, attachRepairVolumeName, waitNewID)
		cluster.recorder.assertNoOverlap(t)
	})
	t.Run("no_owner", testUpgradeWithoutRecordedOwner)
}

// TestReplacementFetchesImageBeforeStoppingPredecessor: spec persistent-volumes, "A slow and a failing
// download".
func TestReplacementFetchesImageBeforeStoppingPredecessor(t *testing.T) {
	replace := func(t *testing.T, cluster *exclusiveCluster) {
		t.Helper()
		cluster.put(t, types.KeyDerivedInstanceImage(waitNewID), exclusiveNewImage)
		replaceOldInstance(t, cluster)
	}
	t.Run("slow", func(t *testing.T) {
		cluster, node := runningOldInstance(t)
		replace(t, cluster)
		cluster.cycles(t)

		pulled, stopped := cluster.events.indexOf("pull "+exclusiveNewImage), cluster.events.indexOf("stop "+waitOldID)
		if pulled < 0 || stopped < 0 || stopped < pulled {
			t.Errorf("the stop (event %d) must follow the download (event %d)", stopped, pulled)
		}
		if !node.runtime.isRunning(waitNewID) {
			t.Error("the replacement does not run")
		}
	})
	t.Run("fails", func(t *testing.T) {
		cluster, node := runningOldInstance(t)
		node.runtime.PullFailures = map[string]string{exclusiveNewImage: "no such image"}
		replace(t, cluster)
		cluster.cycles(t)

		if node.runtime.isRunning(waitOldID) {
			t.Error("the old container is not removed although it is no longer wanted")
		}
		cluster.assertNeverStarted(t, waitNewID, "no such image")
	})
}

// TestAgentRetriesUnconfirmedStop: spec instance-stop, "The process survives the kill".
func TestAgentRetriesUnconfirmedStop(t *testing.T) {
	cluster, node := runningOldInstance(t)
	node.runtime.failStopOf(waitOldID, errStopRefused)
	removePlacementOf(t, cluster.store, volumeGateNodeID, waitOldID)
	cluster.cycles(t)

	gracePeriods, plainStops := node.runtime.stopsOf(waitOldID)
	if stops := len(gracePeriods) + plainStops; stops != releaseCycleCount {
		t.Errorf("the unconfirmed stop was tried %d times in %d cycles", stops, releaseCycleCount)
	}
	node.runtime.failStopOf(waitOldID, nil)
	cluster.cycles(t)
	if node.runtime.isRunning(waitOldID) {
		t.Error("the container is still there after the stop succeeded")
	}
}

// TestGracefulStopWithExclusiveVolume: spec instance-stop, "A container with an exclusive volume is shut down
// gracefully", the agent's part: which stop it asks the runtime for. The signal is the runtime's part
// (TestContainerdGracefulStopUsesImageSignal).
func TestGracefulStopWithExclusiveVolume(t *testing.T) {
	for _, testCase := range []struct {
		name       string        // name of the case
		configured string        // configured is the service's termination_grace_period, "" for none
		want       time.Duration // want is the grace period the runtime must be given
	}{
		{name: "image_signal", want: 30 * time.Second},
		{name: "ignored", want: 30 * time.Second},
		{name: "configured_period", configured: "5s", want: 5 * time.Second},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			cluster, node := runningOldInstance(t)
			if testCase.configured != "" {
				cluster.put(t, types.KeyDesiredServiceTerminationGracePeriod(exclusiveService), testCase.configured)
			}
			removePlacementOf(t, cluster.store, volumeGateNodeID, waitOldID)
			cluster.cycles(t)

			gracePeriods, plainStops := node.runtime.stopsOf(waitOldID)
			if len(gracePeriods) != 1 || gracePeriods[0] != testCase.want || plainStops != 0 {
				t.Errorf("graceful stops %v and %d immediate stops, want one graceful stop of %s", gracePeriods, plainStops, testCase.want)
			}
		})
	}
	t.Run("no_volume_unchanged", func(t *testing.T) {
		cluster := newExclusiveCluster(t, true, volumeGateNodeID)
		cluster.put(t, types.KeyDesiredServiceImage("plain"), exclusiveImage)
		cluster.put(t, types.KeyObservedInstance("plain-1"), "")
		cluster.put(t, types.KeyObservedInstanceService("plain-1"), "plain")
		cluster.put(t, types.KeyObservedInstanceState("plain-1"), string(types.InstancePending))
		if _, writeError := types.WritePlacement(context.Background(), cluster.store,
			types.Placement{InstanceID: "plain-1", NodeID: volumeGateNodeID}); writeError != nil {
			t.Fatal(writeError)
		}
		node := cluster.cycles(t)
		removePlacementOf(t, cluster.store, volumeGateNodeID, "plain-1")
		cluster.cycles(t)

		if gracePeriods, plainStops := node.runtime.stopsOf("plain-1"); len(gracePeriods) != 0 || plainStops != 1 {
			t.Errorf("graceful stops %v and %d immediate stops, want one immediate stop", gracePeriods, plainStops)
		}
	})
}

// testUpgradeWithoutRecordedOwner is the "no_owner" case above. Nothing picks an instance by its ID: the one left after scaling the lowest away starts.
func testUpgradeWithoutRecordedOwner(t *testing.T) {
	for _, state := range []types.VolumeState{types.VolumeAttached, types.VolumeDetaching} {
		t.Run(string(state), func(t *testing.T) {
			cluster := newExclusiveCluster(t, true, volumeGateNodeID)
			ensureDirectory(t, cluster.hostPath())
			cluster.place(t, waitOldID, exclusiveService)
			cluster.place(t, waitNewID, exclusiveService)
			plantRecordClaimedBy(t, cluster.store, state, volumeGateNodeID, "", cluster.hostPath(), types.VolumeLocalityNode)
			cluster.cycles(t)
			node := cluster.restartAgent(t, volumeGateNodeID)
			cluster.cycles(t)

			for _, instanceID := range []string{waitOldID, waitNewID} {
				cluster.assertNeverStarted(t, instanceID, attachRepairVolumeName, waitOldID, waitNewID)
			}
			assertConflictNames(t, cluster, true, waitOldID, waitNewID)

			removePlacementOf(t, cluster.store, volumeGateNodeID, waitOldID)
			cluster.cycles(t)
			if !node.runtime.isRunning(waitNewID) {
				t.Error("the remaining instance does not start after the explicit resolution")
			}
			if conflict, found := storedConflict(cluster); found {
				t.Errorf("the conflict is still there: %+v", conflict)
			}
		})
	}
}
