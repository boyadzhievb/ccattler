// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/storage"
	"github.com/boyadzhievb/ccattler/types"
)

// sharedSimulatorProvider is a storage backend that states it supports concurrent use, as NFS does.
type sharedSimulatorProvider struct {
	storage.StorageProvider // StorageProvider serves everything else.
}

// SupportsSharedAttach states that several containers may use a volume.
func (sharedSimulatorProvider) SupportsSharedAttach() bool { return true }

// NodeLocal states that the volume is reachable from every node.
func (sharedSimulatorProvider) NodeLocal() bool { return false }

// newSharedProvider returns a provider that supports concurrent use.
func newSharedProvider() storage.StorageProvider {
	return sharedSimulatorProvider{StorageProvider: storage.NewSimulatorStorageProvider()}
}

// TestSharedVolumeKeepsSeveralRunningContainers: spec persistent-volumes, "Shared storage".
func TestSharedVolumeKeepsSeveralRunningContainers(t *testing.T) {
	cluster := newExclusiveCluster(t, false, volumeGateNodeID)
	node := cluster.nodes[volumeGateNodeID]
	node.nodeAgent.SetStorageProvider(newSharedProvider())
	cluster.place(t, waitOldID, exclusiveService)
	cluster.place(t, waitNewID, exclusiveService)
	cluster.cycles(t)

	for _, instanceID := range []string{waitOldID, waitNewID} {
		if !node.runtime.isRunning(instanceID) || len(node.runtime.lastStartedVolumeMounts(instanceID)) != 1 {
			t.Errorf("instance %s does not run with the shared volume mounted", instanceID)
		}
	}
}

// TestOnlyDeclaredSharedStorageIsShared: spec persistent-volumes, "Each backend".
func TestOnlyDeclaredSharedStorageIsShared(t *testing.T) {
	for _, testCase := range []struct {
		name       string // name of the backend
		volumeType string // volumeType is the recorded type of the volume, "" for none
		shared     bool   // shared means the default provider supports concurrent use
		wantSecond bool   // wantSecond means the second instance starts
	}{
		{name: "local", volumeType: "local", shared: true},
		{name: "nfs", volumeType: "nfs", shared: true, wantSecond: true},
		{name: "simulator"},
		{name: "access_mode_not_recorded"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			cluster := newExclusiveCluster(t, false, volumeGateNodeID)
			node := cluster.nodes[volumeGateNodeID]
			if testCase.shared {
				node.nodeAgent.SetStorageProvider(newSharedProvider())
			}
			localProvider, providerError := storage.NewLocalPathStorageProvider(t.TempDir())
			if providerError != nil {
				t.Fatal(providerError)
			}
			node.nodeAgent.SetLocalStorageProvider(localProvider)
			if testCase.volumeType != "" {
				cluster.put(t, types.KeyObservedVolumeType(attachRepairVolumeName), testCase.volumeType)
			}
			cluster.place(t, waitOldID, exclusiveService)
			cluster.cycles(t)
			cluster.place(t, waitNewID, exclusiveService)
			cluster.cycles(t)

			if !node.runtime.isRunning(waitOldID) {
				t.Fatal("setup: the first instance does not run")
			}
			if got := node.runtime.isRunning(waitNewID); got != testCase.wantSecond {
				t.Errorf("the second instance runs = %v, want %v", got, testCase.wantSecond)
			}
		})
	}
}

// rolloutCluster returns a cluster where the one instance of the service runs on the old image.
func rolloutCluster(t *testing.T) *exclusiveCluster {
	t.Helper()
	cluster := newExclusiveCluster(t, true, volumeGateNodeID)
	cluster.startFirstInstance(t)
	return cluster
}

// rolloutStateOf returns the service's recorded rollout state.
func rolloutStateOf(cluster *exclusiveCluster) types.RolloutState {
	return types.RolloutState(cluster.value(types.KeyDerivedServiceRolloutState(exclusiveService)))
}

// TestRolloutWithExclusiveVolumeReplacesInPlace: spec service-rollout, "A stateless database", "The new image
// does not work" and "No interruption allowed".
func TestRolloutWithExclusiveVolumeReplacesInPlace(t *testing.T) {
	t.Run("completes", func(t *testing.T) {
		cluster := rolloutCluster(t)
		cluster.put(t, types.KeyDesiredServiceImage(exclusiveService), exclusiveNewImage)
		cluster.outpaceAgents(t)
		cluster.settle(t)

		cluster.recorder.assertNoOverlap(t)
		cluster.assertOneRunsWithImage(t, exclusiveNewImage)
		if state := rolloutStateOf(cluster); state != types.RolloutComplete {
			t.Errorf("rollout state %q, want %q", state, types.RolloutComplete)
		}
	})
	t.Run("rolls_back", func(t *testing.T) {
		cluster := rolloutCluster(t)
		cluster.put(t, types.KeyDesiredServiceImage(exclusiveService), exclusiveBrokenImage)
		cluster.outpaceAgents(t)
		cluster.settle(t)
		cluster.clockOffset += lossAdvance // past the progress deadline
		cluster.settle(t)

		cluster.recorder.assertNoOverlap(t)
		cluster.assertOneRunsWithImage(t, exclusiveImage)
		if state := rolloutStateOf(cluster); state != types.RolloutRolledBack {
			t.Errorf("rollout state %q, want %q", state, types.RolloutRolledBack)
		}
	})
	t.Run("max_unavailable_zero", func(t *testing.T) {
		cluster := rolloutCluster(t)
		cluster.put(t, types.KeyDesiredServiceUpdateMaxUnavailable(exclusiveService), "0")
		cluster.put(t, types.KeyDesiredServiceImage(exclusiveService), exclusiveNewImage)
		cluster.outpaceAgents(t)
		cluster.settle(t)

		cluster.recorder.assertNoOverlap(t)
		cluster.assertOneRunsWithImage(t, exclusiveImage)
		reason := cluster.value(types.KeyDerivedServiceRolloutReason(exclusiveService))
		if !strings.Contains(reason, "exclusive volume") {
			t.Errorf("rollout reason %q, want it to name the exclusive volume", reason)
		}
	})
}

// TestRolloutWithSharedVolumeStillSurges: spec service-rollout, "Shared storage keeps its extra instance".
func TestRolloutWithSharedVolumeStillSurges(t *testing.T) {
	cluster := newExclusiveCluster(t, false, volumeGateNodeID)
	cluster.nodes[volumeGateNodeID].nodeAgent.SetStorageProvider(newSharedProvider())
	cluster.put(t, types.KeyDesiredVolumeType(attachRepairVolumeName), "nfs")
	oldID, _ := cluster.startFirstInstance(t)
	cluster.put(t, types.KeyDesiredServiceImage(exclusiveService), exclusiveNewImage)
	cluster.outpaceAgents(t)
	// The overlap alone proves nothing: an agent starts before it tears down. A surge keeps the old one wanted.
	if state := cluster.value(types.KeyObservedInstanceState(oldID)); state != string(types.InstanceRunning) {
		t.Errorf("the old instance is %q before the new one ran, want it kept running", state)
	}
	cluster.settle(t)

	intervals := cluster.recorder.snapshot()
	if len(intervals) != 2 || !intervals[0].overlaps(&intervals[1]) {
		t.Errorf("containers %v: want the new one running before the old one is stopped", intervals)
	}
	cluster.assertOneRunsWithImage(t, exclusiveNewImage)
}
