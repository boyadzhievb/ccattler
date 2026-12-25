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
	"time"

	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/network"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/types"
)

// publishNetwork runs the controllers that decide where traffic goes.
func (cluster *exclusiveCluster) publishNetwork(t *testing.T) {
	t.Helper()
	for _, controller := range []controllers.Controller{controllers.NewEndpointController(), controllers.NewHostnameDNSController()} {
		facts, scanError := cluster.store.Scan(context.Background(), "")
		if scanError != nil {
			t.Fatal(scanError)
		}
		changes, reconcileError := controller.Reconcile(context.Background(), facts)
		if reconcileError != nil {
			t.Fatal(reconcileError)
		}
		cluster.apply(t, changes)
	}
}

// TestWaitingInstanceGetsNoTraffic: an instance recorded running, as after a reboot, that now waits for its
// volume becomes pending in the agent's first cycle and leaves the endpoints and names.
func TestWaitingInstanceGetsNoTraffic(t *testing.T) {
	for _, testCase := range []struct {
		name    string                                              // name of the case.
		arrange func(*testing.T, *exclusiveCluster, *exclusiveNode) // arrange makes the volume wait.
	}{
		{name: "another container has the volume", arrange: func(t *testing.T, cluster *exclusiveCluster, node *exclusiveNode) {
			node.startContainerDirectly(t, "intruder", cluster.hostPath())
		}},
		{name: "the mounts cannot be read", arrange: func(_ *testing.T, _ *exclusiveCluster, node *exclusiveNode) {
			node.runtime.setMountsError(errors.New("runtime does not answer"))
		}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			ctx := context.Background()
			cluster := newExclusiveCluster(t, true, volumeGateNodeID)
			node := cluster.nodes[volumeGateNodeID]
			cluster.put(t, types.KeyDesiredServiceExpose(exclusiveService, 5432), "")
			cluster.place(t, "db-aaaa", exclusiveService)
			cluster.cycles(t)
			cluster.put(t, types.KeyObservedInstanceIP("db-aaaa"), "10.100.1.5")
			cluster.publishNetwork(t)
			resolver := network.NewStoreBackedResolver(cluster.store)
			if endpoints, _ := resolver.ResolveEndpoints(ctx, exclusiveService); len(endpoints) != 1 {
				t.Fatalf("setup: %d endpoints of the running instance, want 1", len(endpoints))
			}
			if stopError := node.runtime.SimulatorRuntime.Stop(ctx, "db-aaaa"); stopError != nil {
				t.Fatal(stopError)
			}
			testCase.arrange(t, cluster, node)
			node = cluster.restartAgent(t, volumeGateNodeID)
			runVolumeGateCycles(t, node.nodeAgent, 1)
			cluster.publishNetwork(t)

			if got := cluster.value(types.KeyObservedInstanceState("db-aaaa")); got != string(types.InstancePending) {
				t.Errorf("the waiting instance is %q, want pending", got)
			}
			if endpoints, _ := resolver.ResolveEndpoints(ctx, exclusiveService); len(endpoints) != 0 {
				t.Errorf("the waiting instance still gets traffic: %v", endpoints)
			}
			if address, resolveError := resolver.ResolveHostname(ctx, types.ContainerHostname(exclusiveService, "db-aaaa")); resolveError == nil && address != "" {
				t.Errorf("the waiting instance's name still resolves to %s", address)
			}
		})
	}
}

// TestStoredInvalidGracePeriodNeverReachesTheRuntime: a negative or unreadable period already in the store
// counts as unset, with one warning.
func TestStoredInvalidGracePeriodNeverReachesTheRuntime(t *testing.T) {
	for _, stored := range []string{"-5s", "30"} {
		t.Run(stored, func(t *testing.T) {
			var logged bytes.Buffer
			previous := logging.Default()
			logging.SetDefault(logging.New(&logged, logging.LevelInfo, logging.FormatHuman))
			t.Cleanup(func() { logging.SetDefault(previous) })
			cluster := newExclusiveCluster(t, true, volumeGateNodeID)
			node := cluster.nodes[volumeGateNodeID]
			cluster.put(t, types.KeyDesiredServiceTerminationGracePeriod(exclusiveService), stored)
			cluster.place(t, "db-aaaa", exclusiveService)
			cluster.cycles(t)
			node.runtime.failStopOf("db-aaaa", errors.New("stop refused"))
			removePlacementOf(t, cluster.store, volumeGateNodeID, "db-aaaa")
			runVolumeGateCycles(t, node.nodeAgent, 1)
			node.runtime.failStopOf("db-aaaa", nil)
			if periods, _ := node.runtime.stopsOf("db-aaaa"); !slices.Equal(periods, []time.Duration{exclusiveStopGracePeriod}) {
				t.Errorf("grace periods = %v, want the default %s", periods, exclusiveStopGracePeriod)
			}
			node.nodeAgent.configuredGracePeriod(context.Background(), exclusiveService)
			if warnings := strings.Count(logged.String(), "termination_grace_period"); warnings != 1 {
				t.Errorf("%d warnings about the value, want 1:\n%s", warnings, logged.String())
			}
		})
	}
}

// TestContainerWithoutAProcessKeepsTheVolumeClaimed: an exited container that still has the volume mounted
// keeps the claim and the attachment until it is gone; a new instance on the same node can start meanwhile.
func TestContainerWithoutAProcessKeepsTheVolumeClaimed(t *testing.T) {
	for _, localPath := range []bool{true, false} {
		for _, successor := range []bool{false, true} {
			name := map[bool]string{true: "local", false: "network"}[localPath] + map[bool]string{true: "/successor", false: ""}[successor]
			t.Run(name, func(t *testing.T) {
				var logged bytes.Buffer
				previous := logging.Default()
				logging.SetDefault(logging.New(&logged, logging.LevelInfo, logging.FormatHuman))
				t.Cleanup(func() { logging.SetDefault(previous) })
				cluster := newExclusiveCluster(t, localPath, volumeGateNodeID)
				node := cluster.nodes[volumeGateNodeID]
				cluster.place(t, "db-aaaa", exclusiveService)
				cluster.cycles(t)
				hostPath := cluster.value(types.KeyObservedVolumeMountPath(attachRepairVolumeName))
				// A container the agent does not manage, such as one of another tool, ended with the volume mounted.
				hidden := &hiddenContainerRuntime{intervalRuntime: node.runtime, mounts: []runtime.ContainerMounts{
					{ContainerName: "foreign-backup", ProcessGone: true, HostPaths: []string{hostPath}}}}
				node.nodeAgent.runtime = hidden
				removePlacementOf(t, cluster.store, volumeGateNodeID, "db-aaaa")
				cluster.cycles(t)

				if state := cluster.value(types.KeyObservedVolumeState(attachRepairVolumeName)); state != string(types.VolumeDetaching) {
					t.Errorf("the volume is %q while a container has it mounted, want detaching", state)
				}
				if !strings.Contains(logged.String(), "foreign-backup") {
					t.Errorf("the log does not name the container:\n%s", logged.String())
				}
				if successor {
					cluster.place(t, "db-bbbb", exclusiveService)
					cluster.cycles(t)
					if !node.runtime.isRunning("db-bbbb") {
						t.Fatalf("the new instance does not start: %q", cluster.value(types.KeyObservedInstanceStatusReason("db-bbbb")))
					}
					removePlacementOf(t, cluster.store, volumeGateNodeID, "db-bbbb")
					cluster.cycles(t)
				}
				hidden.mounts = nil
				runVolumeGateCycles(t, node.nodeAgent, releaseCycleCount)
				if state := cluster.value(types.KeyObservedVolumeState(attachRepairVolumeName)); state != string(types.VolumeAvailable) {
					t.Errorf("the volume is %q after the container is gone, want available", state)
				}
			})
		}
	}
}

// hiddenContainerRuntime reports containers in the mounts that the agent's list does not have.
type hiddenContainerRuntime struct {
	*intervalRuntime
	mounts []runtime.ContainerMounts // mounts are the extra reports.
}

// ContainerMounts adds the hidden containers.
func (hidden *hiddenContainerRuntime) ContainerMounts(ctx context.Context) ([]runtime.ContainerMounts, error) {
	reports, reportError := hidden.intervalRuntime.ContainerMounts(ctx)
	return append(reports, hidden.mounts...), reportError
}

// TestExitedContainersOfStaleInstancesAreReleased: the exited containers a reboot leaves, the owner's own
// among them, are removed by their teardowns and the release then finishes.
func TestExitedContainersOfStaleInstancesAreReleased(t *testing.T) {
	for _, localPath := range []bool{true, false} {
		t.Run(map[bool]string{true: "local", false: "network"}[localPath], func(t *testing.T) {
			cluster := newExclusiveCluster(t, localPath, volumeGateNodeID)
			node := cluster.nodes[volumeGateNodeID]
			cluster.place(t, "db-aaaa", exclusiveService)
			cluster.cycles(t)
			hostPath := cluster.value(types.KeyObservedVolumeMountPath(attachRepairVolumeName))
			node.runtime.exit("db-aaaa")
			node.startContainerDirectly(t, "db-old", hostPath)
			node.runtime.exit("db-old")
			removePlacementOf(t, cluster.store, volumeGateNodeID, "db-aaaa")
			runVolumeGateCycles(t, node.nodeAgent, releaseCycleCount)
			if reports, _ := node.runtime.ContainerMounts(context.Background()); len(reports) != 0 {
				t.Errorf("containers left: %+v", reports)
			}
			if state := cluster.value(types.KeyObservedVolumeState(attachRepairVolumeName)); state != string(types.VolumeAvailable) {
				t.Errorf("the volume is %q, want available", state)
			}
		})
	}
}

// TestKilledAgentsNerdctlContainersAreRecovered: a new nerdctl agent stops the container a killed agent left
// before the new instance of the exclusive volume starts, adopts one still wanted without restarting it, and
// leaves every other container alone, also one of an earlier version without the owner label.
func TestKilledAgentsNerdctlContainersAreRecovered(t *testing.T) {
	for _, testCase := range []struct {
		name   string // name of the case.
		legacy bool   // legacy is a container of an agent version that set only the instance label.
		wanted bool   // wanted keeps the old instance placed.
	}{
		{name: "no_longer_wanted"}, {name: "no_longer_wanted_older_version", legacy: true},
		{name: "still_wanted", wanted: true}, {name: "still_wanted_older_version", legacy: true, wanted: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			node := newNerdctlNode(t)
			node.place(t, "db-aaaa", exclusiveService)
			node.cycles(t)
			oldName := exclusiveService + "-db-aaaa"
			if testCase.legacy {
				hostPath := node.cluster.value(types.KeyObservedVolumeMountPath(attachRepairVolumeName))
				node.fake.remove(t, node.fake.idOf(oldName))
				node.fake.add(t, fakeContainer{name: oldName, labels: []string{"ccattler.instance.id=db-aaaa"},
					mounts: []string{hostPath}})
			}
			// Not this agent's: a copied label under another name, and the same kind of name without the label.
			node.fake.add(t, fakeContainer{name: "copy-of-db-aaaa",
				labels: []string{"ccattler.instance.id=db-aaaa", "ccattler.service.name=" + exclusiveService}})
			node.fake.add(t, fakeContainer{name: exclusiveService + "-db-zzzz"})
			before := len(node.fake.log())

			node.newProcess(t)
			if !testCase.wanted {
				node.unplace(t, "db-aaaa")
				node.place(t, "db-bbbb", exclusiveService)
			}
			node.cycles(t)
			node.cycles(t)

			want := []string{"stop " + oldName, "rm " + oldName, "run " + exclusiveService + "-db-bbbb"}
			wantNames := []string{"copy-of-db-aaaa", exclusiveService + "-db-bbbb", exclusiveService + "-db-zzzz"}
			if testCase.wanted || testCase.legacy {
				want, wantNames = nil, []string{"copy-of-db-aaaa", oldName, exclusiveService + "-db-zzzz"}
			}
			if events := node.fake.log()[before:]; !slices.Equal(events, want) {
				t.Errorf("the new agent ran %v, want %v", events, want)
			}
			slices.Sort(wantNames)
			if got := node.fake.names(); !slices.Equal(got, wantNames) {
				t.Errorf("containers %v, want %v", got, wantNames)
			}
		})
	}
}

// TestAvailableVolumeIsClaimedOnce: two agents with one instance each race for an available volume; exactly
// one claim is saved, on every store of the build.
func TestAvailableVolumeIsClaimedOnce(t *testing.T) {
	for _, backend := range concurrentRecoveryBackends() {
		for _, order := range []string{"first", "second", "together"} {
			t.Run(backend.name+"/"+order, func(t *testing.T) {
				sharedStore := backend.openStore(t)
				events := &ownershipEventLog{}
				seedOwnershipInstance(t, sharedStore, ownershipFirstInstanceID, volumeGateServiceName, volumeGateNodeID)
				seedOwnershipInstance(t, sharedStore, ownershipOtherConsumerID, ownershipOtherService, attachmentOtherNodeID)
				plantVolumeRecord(t, sharedStore, map[string]string{
					types.KeyObservedVolumeState(attachRepairVolumeName): string(types.VolumeAvailable),
					types.KeyDesiredVolumeSize(attachRepairVolumeName):   "1Gi"})
				nodeA := newOwnershipNode(t, volumeGateNodeID, sharedStore, events, false)
				nodeB := newOwnershipNode(t, attachmentOtherNodeID, sharedStore, events, false)
				race := startAttachRace(t, []raceContender{
					reconcileContender(nodeA, placedInfoOf(t, sharedStore, volumeGateNodeID, ownershipFirstInstanceID, volumeGateServiceName)),
					reconcileContender(nodeB, placedInfoOf(t, sharedStore, attachmentOtherNodeID, ownershipOtherConsumerID, ownershipOtherService)),
				})
				race.release(t, order)
				if committed := countCommittedRecordTransactions(nodeA, nodeB); committed != 1 {
					t.Errorf("%d claims saved, want exactly 1", committed)
				}
				starts := nodeA.ownedRuntime.startCount(ownershipFirstInstanceID) + nodeB.ownedRuntime.startCount(ownershipOtherConsumerID)
				if starts != 1 {
					t.Errorf("%d instances started, want exactly 1", starts)
				}
			})
		}
	}
}

// TestInstanceWaitingForItsRemovalGetsNoTraffic: whatever asked for the stop, an instance whose old container
// cannot be removed is pending, in the first cycle and in the deferred ones (M358).
func TestInstanceWaitingForItsRemovalGetsNoTraffic(t *testing.T) {
	configChange := func(t *testing.T, cluster *exclusiveCluster, _ *exclusiveNode) {
		cluster.put(t, types.KeyDesiredServiceConfigEnv(exclusiveService, "MODE"), "new")
	}
	for _, testCase := range []struct {
		name    string                                              // name of the case.
		trigger func(*testing.T, *exclusiveCluster, *exclusiveNode) // trigger asks for the stop.
		exited  bool                                                // exited ends the process after the first failed stop.
	}{
		{name: "config change", trigger: configChange},
		{name: "process ended, removal unconfirmed", trigger: configChange, exited: true},
		{name: "another image", trigger: func(t *testing.T, cluster *exclusiveCluster, _ *exclusiveNode) {
			cluster.put(t, types.KeyDerivedInstanceImage("db-aaaa"), "postgres:next")
		}},
		{name: "resize needs a restart", trigger: func(t *testing.T, cluster *exclusiveCluster, node *exclusiveNode) {
			node.runtime.resizeUnsupported = true
			cluster.put(t, types.KeyDesiredServiceResourcesCPU(exclusiveService), "500")
		}},
	} {
		for _, deferred := range []bool{false, true} {
			t.Run(testCase.name+map[bool]string{true: "/deferred retry", false: ""}[deferred], func(t *testing.T) {
				cluster := newExclusiveCluster(t, true, volumeGateNodeID)
				node := cluster.nodes[volumeGateNodeID]
				if deferred {
					node.nodeAgent.stopRetryBaseDelay = time.Hour
				}
				cluster.place(t, "db-aaaa", exclusiveService)
				cluster.cycles(t)
				node.runtime.failStopOf("db-aaaa", errors.New("stop refused"))
				testCase.trigger(t, cluster, node)
				runVolumeGateCycles(t, node.nodeAgent, 1)
				if testCase.exited {
					node.runtime.exit("db-aaaa")
				}
				for cycle := range releaseCycleCount {
					if got := cluster.value(types.KeyObservedInstanceState("db-aaaa")); got != string(types.InstancePending) {
						t.Fatalf("after cycle %d the waiting instance is %q, want pending", cycle, got)
					}
					runVolumeGateCycles(t, node.nodeAgent, 1)
				}
			})
		}
	}
}

// TestStoredTooLongGracePeriodIsCut: a period above 24 h already in the store is used as 24 h, with one warning.
func TestStoredTooLongGracePeriodIsCut(t *testing.T) {
	var logged bytes.Buffer
	previous := logging.Default()
	logging.SetDefault(logging.New(&logged, logging.LevelInfo, logging.FormatHuman))
	t.Cleanup(func() { logging.SetDefault(previous) })
	cluster := newExclusiveCluster(t, true, volumeGateNodeID)
	node := cluster.nodes[volumeGateNodeID]
	cluster.put(t, types.KeyDesiredServiceTerminationGracePeriod(exclusiveService), "1000h")
	for range 2 {
		if period, set := node.nodeAgent.configuredGracePeriod(context.Background(), exclusiveService); !set || period != 24*time.Hour {
			t.Errorf("period %s, set %v, want 24h", period, set)
		}
	}
	if warnings := strings.Count(logged.String(), "termination_grace_period"); warnings != 1 {
		t.Errorf("%d warnings about the value, want 1:\n%s", warnings, logged.String())
	}
}

// TestAgentStopReadsTheVolumeRecordsOnce: the stop of the agent reads the records once for all its containers.
func TestAgentStopReadsTheVolumeRecordsOnce(t *testing.T) {
	cluster := newExclusiveCluster(t, true, volumeGateNodeID)
	node := cluster.nodes[volumeGateNodeID]
	for _, instanceID := range []string{"web-aaaa", "web-bbbb", "web-cccc"} {
		placePlainInstance(t, cluster, instanceID)
	}
	cluster.cycles(t)
	counting := &volumeFaultStore{StateStore: cluster.store}
	node.nodeAgent.store = counting
	node.nodeAgent.StopAllWorkloads(context.Background())
	if scans := counting.allRecordsScanCount(); scans != 1 {
		t.Errorf("the volume records were read %d times, want once", scans)
	}
}
